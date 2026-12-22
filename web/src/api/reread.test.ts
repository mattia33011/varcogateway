// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { afterAWrite, rereadAfterWrite } from "@/api/reread";

describe("rereadAfterWrite", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("reads at once, then at about 1, 2 and 4 seconds, and then stops", async () => {
    const client = new QueryClient();
    const invalidate = vi.spyOn(client, "invalidateQueries");
    await rereadAfterWrite(client, [{ queryKey: ["a"] }, { queryKey: ["b"] }]);
    expect(invalidate).toHaveBeenCalledTimes(2);

    for (const [index] of afterAWrite.entries()) {
      await vi.advanceTimersByTimeAsync(
        afterAWrite[index]! - (afterAWrite[index - 1] ?? 0),
      );
      expect(invalidate).toHaveBeenCalledTimes(2 + 2 * (index + 1));
    }
    await vi.advanceTimersByTimeAsync(60_000);
    expect(invalidate).toHaveBeenCalledTimes(8);
    expect(afterAWrite).toEqual([1_000, 2_000, 4_000]);
  });

  it("can read less at once than later", async () => {
    const client = new QueryClient();
    const invalidate = vi.spyOn(client, "invalidateQueries");
    await rereadAfterWrite(
      client,
      [{ queryKey: ["a"] }, { queryKey: ["b"] }],
      [{ queryKey: ["a"] }],
    );
    expect(invalidate).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(invalidate).toHaveBeenCalledTimes(3);
  });
});
