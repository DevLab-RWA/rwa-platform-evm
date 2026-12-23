import { fireEvent, screen, waitFor } from "@testing-library/react";
import { decodeFunctionData } from "viem";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { disclosureAbi, supplyControllerAbi } from "../../lib/abis";
import { exportSafeBatch } from "../../lib/safeBatch";
import { sendGovernanceCall } from "../../lib/wallet";
import { installFakeWallet, renderWithWallet } from "../../test/walletHarness";
import { AuditorSection, DisclosureSection } from "./AuditorControls";

vi.mock("../../lib/safeBatch", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/safeBatch")>()),
  exportSafeBatch: vi.fn(() => "Saved batch."),
}));
vi.mock("../../lib/wallet", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/wallet")>()),
  sendGovernanceCall: vi.fn(async () => "0xhash"),
  waitForTxReceipt: vi.fn(async () => undefined),
}));

const ADMIN = "0x00000000000000000000000000000000000000Aa";
const OTHER = "0x00000000000000000000000000000000000000bb";
const AUDITOR = "0x0000000000000000000000000000000000000001";
const NEXT = "0x0000000000000000000000000000000000000002";
const CONTROLLER = "0x0000000000000000000000000000000000000003";
const TOKEN = "0x0000000000000000000000000000000000000004";

const PROJECT = {
  auditor: AUDITOR,
  auditorChangeDelay: 604_800,
  addresses: { supplyController: CONTROLLER, token: TOKEN },
  roles: { DEFAULT_ADMIN_ROLE: [ADMIN] },
};
const inSeconds = (s: number) => Math.floor(Date.now() / 1000) + s;

let wallet: ReturnType<typeof installFakeWallet>;
const onChanged = vi.fn();

function connect(account: string) {
  wallet = installFakeWallet({ account, chainId: 31337 });
}

function renderAuditor(patch: object = {}) {
  renderWithWallet(
    <AuditorSection
      project={{ ...PROJECT, ...patch }}
      chainId={31337}
      onChanged={onChanged}
    />,
    { connected: true },
  );
}

function renderDisclosure(disclosureUri?: string) {
  renderWithWallet(
    <DisclosureSection
      project={{ ...PROJECT, disclosureUri }}
      chainId={31337}
      onChanged={onChanged}
    />,
    { connected: true },
  );
}

const sentCall = () => vi.mocked(sendGovernanceCall).mock.calls[0][2];

beforeEach(() => vi.clearAllMocks());
afterEach(() => wallet.uninstall());

describe("AuditorSection", () => {
  it("schedules a new auditor from the admin wallet", async () => {
    connect(ADMIN);
    renderAuditor();
    expect(screen.getByText("7d")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Accept auditor change" }),
    ).toBeNull();

    fireEvent.change(await screen.findByLabelText("New auditor address"), {
      target: { value: NEXT },
    });
    fireEvent.click(
      screen.getByRole("button", { name: "Schedule auditor change" }),
    );
    expect(
      await screen.findByText("Auditor change scheduled."),
    ).toBeInTheDocument();
    expect(sentCall().to).toBe(CONTROLLER);
    expect(
      decodeFunctionData({ abi: supplyControllerAbi, data: sentCall().data }),
    ).toEqual({ functionName: "scheduleAuditorChange", args: [NEXT] });
    expect(onChanged).toHaveBeenCalled();
  });

  it.each([
    ["nonsense", /nonzero address/],
    [`0x${"0".repeat(40)}`, /nonzero address/],
    [AUDITOR, /already the auditor/],
  ])("refuses %s without sending", async (value, message) => {
    connect(ADMIN);
    renderAuditor();
    fireEvent.change(await screen.findByLabelText("New auditor address"), {
      target: { value },
    });
    fireEvent.click(
      screen.getByRole("button", { name: "Schedule auditor change" }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(sendGovernanceCall).not.toHaveBeenCalled();
  });

  it("counts down and blocks acceptance until the delay has passed", async () => {
    connect(OTHER);
    renderAuditor({
      pendingAuditor: NEXT,
      pendingAuditorEffectiveAt: inSeconds(2 * 86_400 + 3 * 3600 + 60),
    });
    expect(screen.getByText(/\(in 2d 3h\)/)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Accept auditor change" }),
    ).toBeDisabled();
  });

  it("lets a wallet without the admin role accept a matured change", async () => {
    connect(OTHER);
    renderAuditor({
      pendingAuditor: NEXT,
      pendingAuditorEffectiveAt: inSeconds(-1),
    });
    const accept = screen.getByRole("button", {
      name: "Accept auditor change",
    });
    await waitFor(() => expect(accept).toBeEnabled());
    expect(
      screen.queryByRole("button", { name: "Cancel scheduled change" }),
    ).toBeNull();
    fireEvent.click(accept);
    expect(await screen.findByText("Auditor changed.")).toBeInTheDocument();
    expect(
      decodeFunctionData({ abi: supplyControllerAbi, data: sentCall().data })
        .functionName,
    ).toBe("acceptAuditorChange");
  });

  it("exports the cancellation as a batch when a Safe is the admin", async () => {
    connect(OTHER);
    renderAuditor({
      pendingAuditor: NEXT,
      pendingAuditorEffectiveAt: inSeconds(60),
    });
    fireEvent.change(screen.getByRole("combobox"), {
      target: { value: ADMIN },
    });
    fireEvent.click(
      screen.getByRole("button", { name: "Cancel scheduled change" }),
    );
    expect(await screen.findByText("Saved batch.")).toBeInTheDocument();
    const [chainId, safe, , calls] = vi.mocked(exportSafeBatch).mock.calls[0];
    expect([chainId, safe]).toEqual([31337, ADMIN]);
    expect(
      decodeFunctionData({ abi: supplyControllerAbi, data: calls[0].data })
        .functionName,
    ).toBe("cancelAuditorChange");
    expect(sendGovernanceCall).not.toHaveBeenCalled();
  });

  it("says so when the project has no delay", () => {
    connect(OTHER);
    renderAuditor({ auditorChangeDelay: 0 });
    expect(screen.getByText(/without notice/)).toBeInTheDocument();
  });
});

describe("DisclosureSection", () => {
  it("links only https URIs", () => {
    connect(OTHER);
    renderDisclosure("https://example.com/docs");
    expect(screen.getByRole("link")).toHaveAttribute(
      "href",
      "https://example.com/docs",
    );
  });

  it.each(["javascript:alert(1)", "ipfs://bafy", "http://example.com"])(
    "shows %s as text",
    (uri) => {
      connect(OTHER);
      renderDisclosure(uri);
      expect(screen.getByText(uri)).toBeInTheDocument();
      expect(screen.queryByRole("link")).toBeNull();
    },
  );

  it("sets a URI and withdraws it with an empty string", async () => {
    connect(ADMIN);
    renderDisclosure("ipfs://old");
    const input = await screen.findByLabelText("New disclosure URI");
    const set = screen.getByRole("button", { name: "Set disclosure URI" });

    fireEvent.change(input, { target: { value: "javascript:alert(1)" } });
    fireEvent.click(set);
    expect(await screen.findByRole("alert")).toHaveTextContent(/https/);
    expect(sendGovernanceCall).not.toHaveBeenCalled();

    fireEvent.change(input, { target: { value: "ipfs://new" } });
    fireEvent.click(set);
    await screen.findByText("Disclosure URI updated.");
    fireEvent.click(
      screen.getByRole("button", { name: "Withdraw disclosure URI" }),
    );
    await screen.findByText("Disclosure URI withdrawn.");
    const uris = vi
      .mocked(sendGovernanceCall)
      .mock.calls.map(
        ([, , call]) =>
          decodeFunctionData({ abi: disclosureAbi, data: call.data }).args[0],
      );
    expect(uris).toEqual(["ipfs://new", ""]);
  });
});
