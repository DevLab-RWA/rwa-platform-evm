/** Whether a deployed project version ships an IncomeDistributor: rwa-v3 and later */
export function hasIncomeDistributor(version: string | undefined): boolean {
  return version === "rwa-v3" || hasPurchaseOrders(version);
}

/** Whether a deployed project version has forward purchase orders: rwa-v4 and later */
export function hasPurchaseOrders(version: string | undefined): boolean {
  return version === "rwa-v4" || version === "rwa-v5";
}
