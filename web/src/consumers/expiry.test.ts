// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import {
  dayChoices,
  endOf,
  firstLifetime,
  lastDay,
  lifetimeOf,
  proposedLifetime,
} from "@/consumers/expiry";
import { timeLeft } from "@/hooks/dates";

const now = new Date("2027-01-10T15:00:00").getTime();
const day = 86_400_000;
const after = (days: number) => new Date(now + days * day).toISOString();

describe("the end of a Key", () => {
  it("is none, a number of days from now, or the end of a day here", () => {
    expect(endOf({ choice: "none", date: "" }, undefined, now)).toEqual({});
    expect(endOf({ choice: "30", date: "" }, undefined, now)).toEqual({
      expiresAt: after(30),
    });
    expect(
      endOf({ choice: "date", date: "2027-02-01" }, undefined, now).expiresAt,
    ).toBe(new Date("2027-02-01T23:59:59").toISOString());
  });

  it("is today at the earliest, and within the limit", () => {
    const on = (date: string, limit?: number) =>
      endOf({ choice: "date", date }, limit, now);
    expect(on("").problem).toMatch(/Choose a date/);
    expect(on("2027-01-09").problem).toMatch(/not passed/);
    expect(on("2027-01-10").expiresAt).toBeDefined();
    const limit = now + 5 * day;
    expect(lastDay(limit)).toBe("2027-01-14");
    expect(on("2027-01-14", limit).expiresAt).toBeDefined();
    expect(on("2027-01-15", limit).problem).toMatch(/2027-01-14/);
  });
});

describe("what is offered", () => {
  it("stays within the maximum, which then needs a choice", () => {
    expect(dayChoices(undefined)).toEqual([30, 90, 365]);
    expect(dayChoices(60)).toEqual([30, 60]);
    expect(dayChoices(7)).toEqual([7]);
    expect(firstLifetime(undefined).choice).toBe("none");
    expect(firstLifetime(60).choice).toBe("30");
    expect(firstLifetime(7).choice).toBe("7");
  });

  it("proposes the life of the old Key for the new one", () => {
    const key = (days?: number) => ({
      createdAt: after(0),
      ...(days && { expiresAt: after(days) }),
    });
    expect(lifetimeOf(key())).toBeUndefined();
    // A date some hours after the thirtieth day.
    expect(lifetimeOf(key(30.4))).toBe(30);
    expect(lifetimeOf(key(45))).toBe(45);
    expect(proposedLifetime(key(90), undefined).choice).toBe("90");
    expect(proposedLifetime(key(90), 60).choice).toBe("60");
    expect(proposedLifetime(key(), undefined).choice).toBe("none");
  });
});

it("says how long is left without rounding it up", () => {
  expect(timeLeft(after(12.9), now)).toBe("in 12 days");
  expect(timeLeft(after(1.5), now)).toBe("in 36 hours");
  expect(timeLeft(after(0.01), now)).toBe("in less than an hour");
  expect(timeLeft(after(-1), now)).toBe("now");
});
