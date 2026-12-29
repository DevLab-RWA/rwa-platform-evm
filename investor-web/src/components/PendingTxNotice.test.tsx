import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { PublicClient, TransactionReceipt } from "viem";
import { PendingTxNotice } from "./PendingTxNotice";
import { waitMined } from "../lib/pendingTx";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

it("shows a slow transaction until it is confirmed", async () => {
  let confirm: (r: TransactionReceipt) => void = () => {};
  const client = {
    getTransaction: () => Promise.reject(new Error("not found")),
    waitForTransactionReceipt: () =>
      new Promise((resolve) => {
        confirm = resolve;
      }),
  } as unknown as PublicClient;
  render(<PendingTxNotice />);
  const wait = waitMined(client, "0xabc");
  expect(screen.getByRole("status")).toBeEmptyDOMElement();

  await act(() => vi.advanceTimersByTimeAsync(61_000));
  expect(screen.getByRole("status")).toHaveTextContent(
    /0xabc was sent but is not confirmed yet\. Do not send it again/,
  );

  await act(async () => {
    confirm({ status: "success" } as TransactionReceipt);
    await wait;
  });
  expect(screen.getByRole("status")).toBeEmptyDOMElement();
});
