import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getSlowTransactions } from "./pendingTx";
import { waitForTxReceipt } from "./wallet";

const HASH = `0x${"ab".repeat(32)}` as const;
const OTHER = `0x${"cd".repeat(32)}` as const;
const FROM = `0x${"11".repeat(20)}`;
const TO = `0x${"22".repeat(20)}`;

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

const receiptOf = (hash: string) => ({
  transactionHash: hash,
  blockNumber: "0x2",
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

// A node whose answers a test changes while the wait runs
const node = {
  offline: false,
  mined: undefined as string | undefined,
  replacement: undefined as object | undefined,
};

beforeEach(() => {
  vi.useFakeTimers();
  Object.assign(node, {
    offline: false,
    mined: undefined,
    replacement: undefined,
  });
  let block = 1;
  window.ethereum = {
    request: async ({ method, params }) => {
      if (node.offline) throw new Error("the network is unreachable");
      switch (method) {
        case "eth_blockNumber":
          return `0x${(block++).toString(16)}`;
        case "eth_getTransactionReceipt":
          return params?.[0] === node.mined ? receiptOf(node.mined!) : null;
        case "eth_getTransactionByHash":
          return node.replacement ? null : pendingTx;
        case "eth_getBlockByNumber":
          return {
            number: "0x2",
            hash: `0x${"ee".repeat(32)}`,
            transactions: node.replacement ? [node.replacement] : [],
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

describe("waiting for a slow transaction", () => {
  it("keeps waiting after a minute, lists the transaction and then reports success", async () => {
    const wait = start();
    await vi.advanceTimersByTimeAsync(59_000);
    expect(getSlowTransactions()).toEqual([]);
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(wait.done).toBeUndefined();
    expect(getSlowTransactions()).toEqual([HASH]);

    node.mined = HASH;
    await vi.advanceTimersByTimeAsync(5_000);
    expect(wait.done).toBe("ok");
    expect(getSlowTransactions()).toEqual([]);
  });

  it("does not report a failed read as a failed transaction", async () => {
    const wait = start();
    await vi.advanceTimersByTimeAsync(2_000);
    node.offline = true;
    await vi.advanceTimersByTimeAsync(120_000);
    expect(wait.done).toBeUndefined();

    node.offline = false;
    node.mined = HASH;
    await vi.advanceTimersByTimeAsync(20_000);
    expect(wait.done).toBe("ok");
  });

  it.each([
    ["repriced", { ...pendingTx, gasPrice: "0x2" }, "ok"],
    [
      "cancelled",
      { ...pendingTx, to: FROM, input: "0x" },
      /was cancelled in the wallet/,
    ],
    [
      "replaced",
      { ...pendingTx, input: "0x5678" },
      /was replaced in the wallet/,
    ],
  ])("recognizes a %s transaction", async (_, tx, want) => {
    const wait = start();
    await vi.advanceTimersByTimeAsync(2_000);
    node.replacement = { ...tx, hash: OTHER, blockNumber: "0x2" };
    node.mined = OTHER;
    await vi.advanceTimersByTimeAsync(5_000);
    if (typeof want === "string") expect(wait.done).toBe(want);
    else expect((wait.done as Error).message).toMatch(want);
  });
});
