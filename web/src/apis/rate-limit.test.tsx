// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { LimitInTotal, LimitNote, SharedNote } from "@/apis/rate-limit";

const text = (requests: string, replicas?: number) =>
  render(<LimitInTotal requests={requests} unit="minute" replicas={replicas} />)
    .container.textContent;

describe("the limit in total", () => {
  it("does the sum for the replicas of the Gateway", () => {
    expect(text("500", 4)).toContain(
      "4 replicas × 500 = up to 2,000 requests per minute in total",
    );
    expect(text("500", 4)).toContain("divide it by 4");
  });

  it("says that with one replica the limit is the total", () => {
    expect(text("5", 1)).toContain(
      "1 replica × 5 = up to 5 requests per minute in total",
    );
    expect(text("5", 1)).toContain("the limit is also the total");
  });

  it("gives an example when the replicas are not known", () => {
    expect(text("5")).toContain("For example, 3 replicas × 5 = up to 15");
    expect(text("5")).toContain("Varco cannot tell how many replicas");
  });

  it("does no sum without a valid number", () => {
    for (const typed of ["", "0", "-1", "1.5", "many"]) {
      expect(text(typed, 4)).not.toContain("×");
      expect(text(typed, 4)).toContain("Each proxy replica counts on its own.");
    }
  });
});

it("tells the total of a deployed limit in one line", () => {
  const note = (replicas?: number) =>
    render(
      <LimitNote limit={{ requests: 5, unit: "second" }} replicas={replicas} />,
    ).container.textContent;
  expect(note(4)).toContain("up to 20 per second in total");
  expect(note(1)).toContain("this is also the total");
  expect(note()).toContain("more get through in total");
  expect(note()).toContain("Varco cannot tell how many this Gateway has. Why");
});

describe("a limit that is counted for all the replicas", () => {
  const shown = (counting?: boolean) =>
    render(<SharedNote counting={counting}>One each.</SharedNote>).container
      .textContent;

  it("is the total, unless the store is known not to answer", () => {
    expect(shown(true)).toBe("In total, for all the proxy replicas together.");
    expect(shown()).toBe("In total, for all the proxy replicas together.");
    expect(shown(false)).toBe(
      "The total is not guaranteed now: the store that counts the requests does not answer. One each.",
    );
  });
});
