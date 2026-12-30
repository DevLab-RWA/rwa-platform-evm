import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getSlowTransactions } from "./pendingTx";
import { waitForTxReceipt } from "./wallet";

const HASH = `0x${"ab".repeat(32)}` as const;
const OTHER = `0x${"cd".repeat(32)}` as const;
const FROM = `0x${"11".repeat(20)}`;
const TO = `0x${"22".repeat(20)}`;
const hex = (n: number) => `0x${n.toString(16)}`;

const pendingTx = {
  hash: HASH,
  blockHash: null,
  blockNumber: null,
  transactionIndex: null,
  from: FROM,
  to: TO,
  nonce: "0x1",
  gas: "0x5208",
  gasPrice: "0x1",
  input: "0x1234",
  value: "0x0",
  type: "0x0",
  v: "0x1b",
  r: "0x1",
  s: "0x1",
};

const receiptOf = (hash: string, block: number) => ({
  transactionHash: hash,
  blockNumber: hex(block),
  blockHash: `0x${"ee".repeat(32)}`,
  transactionIndex: "0x0",
  from: FROM,
  to: TO,
  contractAddress: null,
  cumulativeGasUsed: "0x0",
  gasUsed: "0x0",
  effectiveGasPrice: "0x1",
  logs: [],
  logsBloom: `0x${"0".repeat(512)}`,
  type: "0x0",
  status: "0x1",
});

// A network: mined is the transaction that used the nonce, and its block
interface Network {
  id: number;
  height: number;
  mined?: { tx: typeof pendingTx; block: number };
  keeps?: number; // blocks with known nonces
}

// The wallet answers for the network it shows
let home: Network;
let shown: Network;
let answers: "all" | "none" | "errors";
let requests: number;

beforeEach(() => {
  vi.useFakeTimers();
  home = shown = { id: 1, height: 1000 };
  answers = "all";
  requests = 0;
  window.ethereum = {
    request: async ({ method, params }) => {
      requests++;
      if (answers === "errors") throw new Error("the network is unreachable");
      if (answers === "none") return new Promise(() => {});
      const { id, height, mined, keeps = Infinity } = shown;
      const [first, second] = (params ?? []) as string[];
      switch (method) {
        case "eth_chainId":
          return hex(id);
        case "eth_blockNumber":
          return hex(height);
        case "eth_getTransactionReceipt":
          return mined?.tx.hash === first
            ? receiptOf(first, mined.block)
            : null;
        case "eth_getTransactionByHash":
          return shown === home && !mined ? pendingTx : null;
        case "eth_getTransactionCount":
          if (Number(second) <= height - keeps) throw new Error("no state");
          return mined && Number(second) >= mined.block ? "0x2" : "0x1";
        case "eth_getBlockByNumber":
          return {
            number: first,
            hash: `0x${"ee".repeat(32)}`,
            transactions:
              mined && Number(first) === mined.block ? [mined.tx] : [],
          };
        default:
          throw new Error(`unexpected method ${method}`);
      }
    },
  };
});

afterEach(() => {
  vi.useRealTimers();
  delete window.ethereum;
});

// Records the outcome without awaiting it
function start() {
  const state: { done?: "ok" | Error } = {};
  waitForTxReceipt(HASH).then(
    () => (state.done = "ok"),
    (err: Error) => (state.done = err),
  );
  return state;
}

const seconds = (n: number) => vi.advanceTimersByTimeAsync(n * 1_000);

function mine(network: Network, tx: Partial<typeof pendingTx> = {}) {
  network.height += 1;
  network.mined = { tx: { ...pendingTx, ...tx }, block: network.height };
}

describe("waiting for a slow transaction", () => {
  it("keeps waiting after a minute, lists the transaction and then reports success", async () => {
    const wait = start();
    await seconds(59);
    expect(getSlowTransactions()).toEqual([]);
    await seconds(3_600);
    expect(wait.done).toBeUndefined();
    expect(getSlowTransactions()).toEqual([{ hash: HASH, nonceUsed: false }]);

    mine(home);
    await seconds(5);
    expect(wait.done).toBe("ok");
    expect(getSlowTransactions()).toEqual([]);
  });

  it.each(["errors", "none"] as const)(
    "does not report a failed read as a failed transaction (%s)",
    async (failure) => {
      const wait = start();
      await seconds(2);
      answers = failure;
      await seconds(120);
      expect(wait.done).toBeUndefined();

      answers = "all";
      mine(home);
      await seconds(35);
      expect(wait.done).toBe("ok");
    },
  );

  const replacements = [
    ["repriced", { gasPrice: "0x2" }, "ok"],
    ["cancelled", { to: FROM, input: "0x" }, /was cancelled in the wallet/],
    ["replaced", { input: "0x5678" }, /was replaced in the wallet/],
  ] as const;

  it.each(replacements)("recognizes a %s transaction", async (_, tx, want) => {
    const wait = start();
    await seconds(2);
    mine(home, { ...tx, hash: OTHER });
    home.height += 300; // noticed only later, for example after the laptop slept
    await seconds(10);
    if (typeof want === "string") expect(wait.done).toBe(want);
    else expect((wait.done as Error).message).toMatch(want);
  });

  it("ignores another network, where the account used the same nonce", async () => {
    const wait = start();
    await seconds(12);
    const before = requests;
    shown = { id: 2, height: 400_000_000 };
    mine(shown, { hash: OTHER, input: "0x5678" });
    await seconds(60);
    expect(wait.done).toBeUndefined();
    // a jump of the block number must not cause a request per block
    expect(requests - before).toBeLessThan(200);

    shown = home;
    await seconds(10);
    expect(wait.done).toBeUndefined();
    mine(home);
    await seconds(2);
    expect(wait.done).toBe("ok");
  });

  it("ignores a network switch in the middle of a check", async () => {
    const provider = window.ethereum!;
    const answer = provider.request.bind(provider);
    const elsewhere: Network = { id: 2, height: 400_000_000 };
    mine(elsewhere, { hash: OTHER, input: "0x5678" });
    // each check starts at home and is answered elsewhere from the block number on
    let switching = true;
    provider.request = async (args) => {
      if (switching && args.method === "eth_blockNumber") shown = elsewhere;
      return answer(args);
    };
    const wait = start();
    for (let i = 0; i < 30; i++) {
      shown = home;
      await seconds(1);
    }
    expect(wait.done).toBeUndefined();

    switching = false;
    shown = home;
    mine(home, { hash: OTHER, gasPrice: "0x2" });
    await seconds(10);
    expect(wait.done).toBe("ok");
  });

  it("finds a replacement that a reorg put in a checked block", async () => {
    const wait = start();
    await seconds(12);
    mine(home, { hash: OTHER, gasPrice: "0x2" });
    home.mined!.block -= 1;
    await seconds(15);
    expect(wait.done).toBe("ok");
  });

  it("learns the network from the transaction, not from the first answer", async () => {
    shown = { id: 2, height: 5 };
    const wait = start();
    await seconds(7);
    shown = home;
    await seconds(10);
    mine(home, { hash: OTHER, gasPrice: "0x2" });
    await seconds(10);
    expect(wait.done).toBe("ok");
  });

  it("says that the nonce is used when the node cannot show by what", async () => {
    home.keeps = 128;
    const wait = start();
    await seconds(12);
    mine(home, { hash: OTHER, gasPrice: "0x2" });
    home.height += 300;
    await seconds(60);
    expect(wait.done).toBeUndefined();
    expect(getSlowTransactions()).toEqual([{ hash: HASH, nonceUsed: true }]);

    mine(home); // the original after all, so that the wait ends
    await seconds(5);
    expect(wait.done).toBe("ok");
    expect(getSlowTransactions()).toEqual([]);
  });
});
