import { decodeFunctionData } from "viem";
import { expect, mockOnly, test } from "../fixtures/fixtures";
import { ADDRESSES } from "../fixtures/mock-api";
import { getMockSentTransactions } from "../fixtures/mock-wallet";
import { disclosureAbi, supplyControllerAbi } from "../../src/lib/abis";
import { sectionByHeading } from "../fixtures/helpers";

const NEXT = `0x${"12".repeat(20)}`;

test.describe("Security - rwa-v5", () => {
  mockOnly();

  test.beforeEach(({ api }) => {
    api.project.version = "rwa-v5";
    api.project.auditorChangeDelay = 604_800;
  });

  test("the admin wallet schedules an auditor change on the SupplyController", async ({
    page,
  }) => {
    await page.goto("/admin/security");
    await page.getByRole("button", { name: "Connect wallet" }).click();
    await page.getByRole("button", { name: "Disconnect" }).waitFor();

    const section = sectionByHeading(page, "Auditor");
    await section.getByLabel("New auditor address").fill(NEXT);
    await section.getByRole("button", { name: "Schedule auditor change" }).click();
    await expect(section.getByText("Auditor change scheduled.")).toBeVisible();

    const [tx] = await getMockSentTransactions(page);
    expect(tx.to?.toLowerCase()).toBe(ADDRESSES.supplyController.toLowerCase());
    expect(
      decodeFunctionData({ abi: supplyControllerAbi, data: tx.data as `0x${string}` }),
    ).toMatchObject({ functionName: "scheduleAuditorChange", args: [NEXT] });
  });

  test("a scheduled change shows its countdown and cannot be accepted early", async ({
    page,
    api,
  }) => {
    api.project.pendingAuditor = NEXT;
    api.project.pendingAuditorEffectiveAt = Math.floor(Date.now() / 1000) + 3 * 86_400 + 1800;
    await page.goto("/admin/security");
    await page.getByRole("button", { name: "Connect wallet" }).click();
    await page.getByRole("button", { name: "Disconnect" }).waitFor();

    const section = sectionByHeading(page, "Auditor");
    await expect(section.getByText(NEXT)).toBeVisible();
    await expect(section.getByText(/\(in 3d/)).toBeVisible();
    await expect(section.getByRole("button", { name: "Accept auditor change" })).toBeDisabled();
    await expect(section.getByRole("button", { name: "Cancel scheduled change" })).toBeEnabled();
  });

  test("the admin wallet sets the disclosure URI on the token", async ({ page, api }) => {
    api.project.disclosureUri = "javascript:alert(1)";
    await page.goto("/admin/security");
    await page.getByRole("button", { name: "Connect wallet" }).click();
    await page.getByRole("button", { name: "Disconnect" }).waitFor();

    const section = sectionByHeading(page, "Disclosure");
    await expect(section.getByText("javascript:alert(1)")).toBeVisible();
    await expect(section.getByRole("link")).toHaveCount(0);
    await section.getByLabel("New disclosure URI").fill("https://example.com/disclosure");
    await section.getByRole("button", { name: "Set disclosure URI" }).click();
    await expect(section.getByText("Disclosure URI updated.")).toBeVisible();

    const [tx] = await getMockSentTransactions(page);
    expect(tx.to?.toLowerCase()).toBe(ADDRESSES.token.toLowerCase());
    expect(
      decodeFunctionData({ abi: disclosureAbi, data: tx.data as `0x${string}` }),
    ).toMatchObject({ args: ["https://example.com/disclosure"] });
  });
});
