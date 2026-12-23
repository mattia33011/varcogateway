// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";

import { meQuery } from "@/api/queries";

const day = 86_400_000;

/**
 * How long a Key lasts: `none`, a number of days from now, or a `date`, which
 * means the end of that day where the person is.
 */
export interface Lifetime {
  choice: string;
  date: string;
}

const usual = [30, 90, 365];

export const daysLabel = (days: number) =>
  days === 365 ? "1 year" : days === 1 ? "1 day" : `${days} days`;

/** The longest life of a Key that the configuration allows, if it has one. */
export function useMaxLifetime() {
  const { data } = useQuery({ ...meQuery, staleTime: Infinity });
  return data?.keyMaxLifetimeDays;
}

/** The numbers of days to choose from: the usual ones, that of an old Key and
 * the most allowed. */
export function dayChoices(maxDays: number | undefined, own?: number) {
  const all = [...usual, ...(own ? [own] : []), ...(maxDays ? [maxDays] : [])];
  return [...new Set(all)]
    .filter((days) => !maxDays || days <= maxDays)
    .sort((a, b) => a - b);
}

/** What is proposed: no expiry, unless the configuration asks for one. */
export const firstLifetime = (maxDays: number | undefined): Lifetime => ({
  choice: maxDays ? String(Math.min(30, maxDays)) : "none",
  date: "",
});

/** The days a Key was made to last, for the one that takes its place. */
export function lifetimeOf(item: { createdAt: string; expiresAt?: string }) {
  if (!item.expiresAt) {
    return undefined;
  }
  const days = Math.round(
    (Date.parse(item.expiresAt) - Date.parse(item.createdAt)) / day,
  );
  // A date is the end of its day: one of 30 days lasts a little more.
  return Math.max(1, usual.find((value) => Math.abs(value - days) < 2) ?? days);
}

/** The same life for the new Key, within what is allowed. */
export function proposedLifetime(
  item: { createdAt: string; expiresAt?: string },
  maxDays: number | undefined,
): Lifetime {
  const own = lifetimeOf(item);
  return own
    ? { choice: String(Math.min(own, maxDays ?? own)), date: "" }
    : firstLifetime(maxDays);
}

const inputDay = (time: number) => {
  const at = new Date(time);
  const two = (value: number) => String(value).padStart(2, "0");
  return `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}`;
};

const endOfDay = (date: string) => new Date(`${date}T23:59:59`).getTime();

/** The last day whose end is not after `limit`, for the date field. */
export function lastDay(limit: number) {
  const date = inputDay(limit);
  return endOfDay(date) <= limit ? date : inputDay(limit - day);
}

export const today = (now = Date.now()) => inputDay(now);

export const maxEnd = (maxDays: number | undefined, now = Date.now()) =>
  maxDays ? now + maxDays * day : undefined;

/** The exact moment a choice means, or why it means none. */
export function endOf(
  { choice, date }: Lifetime,
  latest?: number,
  now = Date.now(),
): { expiresAt?: string; problem?: string } {
  if (choice === "none") {
    return {};
  }
  if (choice !== "date") {
    return { expiresAt: new Date(now + Number(choice) * day).toISOString() };
  }
  const end = endOfDay(date);
  if (!date || Number.isNaN(end)) {
    return { problem: "Choose a date." };
  }
  if (end <= now) {
    return { problem: "Choose a day that has not passed." };
  }
  if (latest !== undefined && end > latest) {
    return { problem: `The latest day is ${lastDay(latest)}.` };
  }
  return { expiresAt: new Date(end).toISOString() };
}
