import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { PendingTxNotice } from "./PendingTxNotice";
import { waitMined } from "../lib/pendingTx";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

it("shows a slow transaction until it is confirmed", async () => {
  let receipt: object | null = null;
  const provider = {
    request: ({ method }: { method: string }) =>
      method === "eth_getTransactionReceipt"
        ? Promise.resolve(receipt)
        : Promise.reject(new Error("not found")),
  };
  render(<PendingTxNotice />);
  const wait = waitMined(provider, "0xabc");
  expect(screen.getByRole("status")).toBeEmptyDOMElement();

  await act(() => vi.advanceTimersByTimeAsync(61_000));
  expect(screen.getByRole("status")).toHaveTextContent(
    /0xabc was sent but is not confirmed yet\. Do not send it again/,
  );

  await act(async () => {
    receipt = { transactionHash: "0xabc", status: "0x1" };
    await vi.advanceTimersByTimeAsync(2_000);
    await wait;
  });
  expect(screen.getByRole("status")).toBeEmptyDOMElement();
});
