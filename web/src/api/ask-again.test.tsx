// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { QueryClientProvider, useQuery } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";

import { useAskAgain } from "@/api/ask-again";
import { createQueryClient } from "@/api/query-client";

function Probe({ ask }: { ask: () => Promise<string> }) {
  const query = useQuery({ queryKey: ["probe"], queryFn: ask });
  const askAgain = useAskAgain(query, ["probe"]);
  return (
    <>
      <p>{query.data ?? query.failureReason?.message ?? "loading"}</p>
      <button onClick={askAgain}>Try again</button>
    </>
  );
}

function open(ask: () => Promise<string>) {
  render(
    <QueryClientProvider client={createQueryClient()}>
      <Probe ask={ask} />
    </QueryClientProvider>,
  );
}

// The client waits a second before it retries by itself: less than that here
// means that it was the button.
const atOnce = { timeout: 500 };

it("asks at once, without waiting for the next automatic retry", async () => {
  const ask = vi
    .fn<() => Promise<string>>()
    .mockRejectedValueOnce(new Error("down"))
    .mockResolvedValue("up");
  open(ask);
  await screen.findByText("down");
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByText("up", undefined, atOnce);
  expect(ask).toHaveBeenCalledTimes(2);
});

it("keeps what it has while it asks again", async () => {
  const ask = vi
    .fn<() => Promise<string>>()
    .mockResolvedValueOnce("first")
    .mockResolvedValue("second");
  open(ask);
  await screen.findByText("first");
  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.queryByText("loading")).toBeNull();
  await waitFor(() => expect(screen.getByText("second")).toBeVisible(), atOnce);
});
