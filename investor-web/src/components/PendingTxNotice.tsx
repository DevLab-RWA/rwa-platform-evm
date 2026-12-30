import { useSyncExternalStore } from "react";
import {
  getSlowTransactions,
  subscribeSlowTransactions,
} from "../lib/pendingTx";

/** Lists sent transactions that the network has not confirmed within a minute */
export function PendingTxNotice() {
  const transactions = useSyncExternalStore(
    subscribeSlowTransactions,
    getSlowTransactions,
  );
  return (
    <div role="status">
      {transactions.map(({ hash, nonceUsed }) => (
        <p key={hash} className="pending-tx">
          Transaction <span className="mono">{hash}</span> was sent but is not
          confirmed yet. Do not send it again
          {nonceUsed
            ? " before you check it: a transaction with the same nonce was mined. See the activity in your wallet for the result, then reload the page."
            : ": this page keeps waiting and shows the result. To speed it up, raise its fee in your wallet. If the wallet says it was dropped, reload the page."}
        </p>
      ))}
    </div>
  );
}
