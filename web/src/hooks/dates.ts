// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });
const hour = new Intl.DateTimeFormat("en", {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

const dayMs = 86_400_000;

/** "Jan 4, 2027", in the time zone of the person. */
export const onDay = (time: string) => day.format(new Date(time));

const utcDay = new Intl.DateTimeFormat("en", {
  dateStyle: "medium",
  timeZone: "UTC",
});

/** A day without an hour ("2027-01-04"), the same wherever the person is. */
export const plainDay = (date: string) => utcDay.format(new Date(date));

/** "Jan 4, 2027 at 23:59". */
export const atMoment = (time: string) =>
  `${onDay(time)} at ${hour.format(new Date(time))}`;

/** "14:02" today, and with the day otherwise. */
export function sinceWhen(time: string, now = Date.now()) {
  const date = new Date(time);
  return date.toDateString() === new Date(now).toDateString()
    ? hour.format(date)
    : atMoment(time);
}

/** "in 12 days", "in 5 hours": how long is left, never more than it is. */
export function timeLeft(time: string, now = Date.now()) {
  const left = Date.parse(time) - now;
  const say = (count: number, one: string) =>
    `in ${count} ${count === 1 ? one : `${one}s`}`;
  if (left < 3_600_000) {
    return left <= 0 ? "now" : "in less than an hour";
  }
  return left < 2 * dayMs
    ? say(Math.floor(left / 3_600_000), "hour")
    : say(Math.floor(left / dayMs), "day");
}
