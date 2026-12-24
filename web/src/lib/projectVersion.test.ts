import { describe, expect, it } from "vitest";
import { hasIncomeDistributor, hasPurchaseOrders } from "./projectVersion";

describe("project version features", () => {
  it.each([
    [undefined, false, false],
    ["rwa-v2", false, false],
    ["rwa-v3", true, false],
    ["rwa-v4", true, true],
    ["rwa-v5", true, true],
    ["rwa-v6", false, false],
  ])("%s", (version, income, orders) => {
    expect(hasIncomeDistributor(version)).toBe(income);
    expect(hasPurchaseOrders(version)).toBe(orders);
  });
});
