// Waits for sent transactions. Only a receipt decides success or failure: a slow network or a
// failed read never reports an error, which would invite sending the same transaction again.
import {
  createPublicClient,
  custom,
  type Hex,
  type PublicClient,
  type TransactionReceipt,
} from "viem";

// After this, PendingTxNotice shows the transaction; the wait goes on
const SLOW_MS = 60_000;
const POLL_MS = 1_000;
// Every fifth poll also asks whether another transaction took the nonce
const POLLS_PER_NONCE_CHECK = 5;
// A wallet can leave a request unanswered; a later poll asks again
const ANSWER_MS = 30_000;
// Nodes without an archive still know the nonces of this many blocks
const RECENT_BLOCKS = 128n;

type Listener = () => void;

export interface SlowTransaction {
  hash: Hex;
  /** Another transaction can have taken the nonce, but the node does not show which */
  nonceUsed: boolean;
}

let slow: readonly SlowTransaction[] = [];
const listeners = new Set<Listener>();

function setSlow(next: readonly SlowTransaction[]): void {
  slow = next;
  for (const listener of listeners) listener();
}

/** Transactions sent from this page that are not confirmed after a minute */
export function getSlowTransactions(): readonly SlowTransaction[] {
  return slow;
}

export function subscribeSlowTransactions(listener: Listener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

interface Provider {
  request(args: { method: string; params?: unknown[] }): Promise<unknown>;
}

// viem shares an unanswered request with later calls, so the limit applies to the request
function limited(provider: Provider) {
  const request = (args: Parameters<Provider["request"]>[0]) =>
    new Promise((resolve, reject) => {
      const timer = setTimeout(reject, ANSWER_MS, new Error("no answer"));
      provider
        .request(args)
        .then(resolve, reject)
        .finally(() => clearTimeout(timer));
    });
  return createPublicClient({
    transport: custom({ request }, { retryCount: 0 }),
  });
}

/**
 * Resolves with the receipt of hash, or of the same call sent again with a higher fee. Rejects
 * when the wallet cancelled the transaction or used its nonce for another one.
 */
export async function waitMined(
  provider: Provider,
  hash: Hex,
): Promise<TransactionReceipt> {
  const client = limited(provider);
  let entry: SlowTransaction = { hash, nonceUsed: false };
  const timer = setTimeout(() => setSlow([...slow, entry]), SLOW_MS);
  const findReplacement = replacementFinder(client, hash, (nonceUsed) => {
    if (nonceUsed === entry.nonceUsed) return;
    const old = entry;
    entry = { hash, nonceUsed };
    setSlow(slow.map((t) => (t === old ? entry : t)));
  });
  const look = async (poll: number) => {
    // The hash covers the chain id, so no other network has a receipt for it
    const receipt = await client
      .getTransactionReceipt({ hash })
      .catch(() => undefined);
    if (receipt) return { receipt };
    if (poll % POLLS_PER_NONCE_CHECK === 0) return findReplacement();
  };
  try {
    for (let poll = 0; ; poll++) {
      const found = await look(poll).catch(() => undefined);
      if (found?.receipt) return found.receipt;
      if (found) {
        throw new Error(
          `Transaction ${hash} was ${found.reason} in the wallet and did not take effect.`,
        );
      }
      await sleep(POLL_MS);
    }
  } finally {
    clearTimeout(timer);
    if (slow.includes(entry)) setSlow(slow.filter((t) => t !== entry));
  }
}

type Replacement =
  | { receipt: TransactionReceipt; reason?: undefined }
  | { receipt?: undefined; reason: "cancelled" | "replaced" };

/**
 * Returns a function that looks for a mined transaction with the nonce of hash. It ignores
 * everything the wallet says while it shows another network: the same account has other
 * transactions there.
 */
function replacementFinder(
  client: PublicClient,
  hash: Hex,
  onNonceUsed: (used: boolean) => void,
) {
  let chain: number | undefined;
  let tx: Awaited<ReturnType<typeof client.getTransaction>> | undefined;
  let free: bigint | undefined; // the last block seen with the nonce unused

  return async (): Promise<Replacement | undefined> => {
    const shown = await client.getChainId();
    const switched = async () => (await client.getChainId()) !== shown;
    if (!tx) {
      const sent = await client.getTransaction({ hash });
      if (await switched()) return;
      tx = sent;
      chain = shown;
    }
    if (shown !== chain) return;
    const { from, to, nonce, value, input } = tx;
    const used = async (blockNumber: bigint) =>
      (await client.getTransactionCount({ address: from, blockNumber })) >
      nonce;

    let last = await client.getBlockNumber({ cacheTime: 0 });
    if (!(await used(last))) {
      if (await switched()) return;
      free = last;
      onNonceUsed(false);
      return;
    }
    if (await switched()) return;
    onNonceUsed(true);
    let before = free ?? (last > RECENT_BLOCKS ? last - RECENT_BLOCKS : 0n);
    while (last - before > 1n) {
      const middle = (before + last) / 2n;
      if (await used(middle)) last = middle;
      else before = middle;
    }
    const block = await client.getBlock({
      blockNumber: last,
      includeTransactions: true,
    });
    const other = block.transactions.find(
      (t) => t.nonce === nonce && t.from.toLowerCase() === from.toLowerCase(),
    );
    if (await switched()) return;
    // A reorg can put the replacement in a block that was already checked
    if (!other) free = undefined;
    if (!other || other.hash === hash) return;
    if (
      other.to?.toLowerCase() === to?.toLowerCase() &&
      other.value === value &&
      other.input === input
    ) {
      return {
        receipt: await client.getTransactionReceipt({ hash: other.hash }),
      };
    }
    const cancelled =
      other.to?.toLowerCase() === from.toLowerCase() && other.value === 0n;
    return { reason: cancelled ? "cancelled" : "replaced" };
  };
}
