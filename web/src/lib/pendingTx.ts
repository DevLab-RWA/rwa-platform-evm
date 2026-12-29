// Waits for sent transactions. Only a receipt decides success or failure: a slow network or a
// failed read never reports an error, which would invite sending the same transaction again.
import type {
  Hex,
  PublicClient,
  ReplacementReason,
  TransactionReceipt,
} from "viem";

// After this, PendingTxNotice shows the transaction; the wait goes on
const SLOW_MS = 60_000;
const RETRY_MS = 5_000;
const POLL_MS = 1_000;

type Listener = () => void;

let slow: readonly Hex[] = [];
const listeners = new Set<Listener>();

function setSlow(next: readonly Hex[]): void {
  slow = next;
  for (const listener of listeners) listener();
}

/** Transactions sent from this page that are not confirmed after a minute */
export function getSlowTransactions(): readonly Hex[] {
  return slow;
}

export function subscribeSlowTransactions(listener: Listener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * Resolves with the receipt of hash, or of the same call sent again with a higher fee. Rejects
 * when the wallet cancelled the transaction or used its nonce for another one.
 */
export async function waitMined(
  client: PublicClient,
  hash: Hex,
): Promise<TransactionReceipt> {
  const timer = setTimeout(() => setSlow([...slow, hash]), SLOW_MS);
  // Lets a repeated wait recognize a replacement after the node dropped the original
  const sent = client
    .getTransaction({ hash })
    .then(({ from, to, nonce, value, input }) => ({
      from,
      to,
      nonce,
      value,
      input,
    }))
    .catch(() => undefined);
  try {
    for (let replacement; ; replacement = await sent) {
      let reason: ReplacementReason | undefined;
      let receipt: TransactionReceipt;
      try {
        receipt = await client.waitForTransactionReceipt({
          hash,
          replacement,
          pollingInterval: POLL_MS,
          timeout: 0, // no limit
          onReplaced: (r) => {
            reason = r.reason;
          },
        });
      } catch {
        await new Promise((resolve) => setTimeout(resolve, RETRY_MS));
        continue;
      }
      if (reason === "cancelled" || reason === "replaced") {
        throw new Error(
          `Transaction ${hash} was ${reason} in the wallet and did not take effect.`,
        );
      }
      return receipt;
    }
  } finally {
    clearTimeout(timer);
    if (slow.includes(hash)) setSlow(slow.filter((h) => h !== hash));
  }
}
