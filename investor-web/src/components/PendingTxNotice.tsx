import { useSyncExternalStore } from "react";
import {
  getSlowTransactions,
  subscribeSlowTransactions,
} from "../lib/pendingTx";

/** Lists sent transactions that the network has not confirmed within a minute */
export function PendingTxNotice() {
  const hashes = useSyncExternalStore(
    subscribeSlowTransactions,
    getSlowTransactions,
  );
  return (
    <div role="status">
      {hashes.map((hash) => (
        <p key={hash} className="pending-tx">
          Transaction <span className="mono">{hash}</span> was sent but is not
          confirmed yet. Do not send it again: this page keeps waiting and shows
          the result. To speed it up, raise its fee in your wallet. If the
          wallet says it was dropped, reload the page.
        </p>
      ))}
    </div>
  );
}
