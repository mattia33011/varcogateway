// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type KeyboardEvent } from "react";
import { cn } from "cn";

import type { Schemas } from "@/api/client";
import { topOf } from "@/apis/traffic-scale";

type Point = Schemas["TrafficPoint"];
type Period = Schemas["TrafficPeriod"];

const count = new Intl.NumberFormat("en", { maximumFractionDigits: 0 });
const compact = new Intl.NumberFormat("en", {
  notation: "compact",
  maximumFractionDigits: 1,
});

const clock = new Intl.DateTimeFormat("en", {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});
const dayAndClock = new Intl.DateTimeFormat("en", {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});
const justDay = new Intl.DateTimeFormat("en", {
  month: "short",
  day: "numeric",
});

/** The requests of the steps of a period, with the errors of the Backend apart. */
export function TrafficChart({
  points,
  period,
}: {
  points: Point[];
  period: Period;
}) {
  const id = useId();
  const [active, setActive] = useState<number>();
  const top = topOf(Math.max(...points.map(({ requests }) => requests)));
  const minutes =
    points.length > 1
      ? (Date.parse(points[1]!.time) - Date.parse(points[0]!.time)) / 60_000
      : 0;
  const span = (point: Point) => {
    const end = Date.parse(point.time);
    const format = period === "7d" ? dayAndClock : clock;
    return `${format.format(end - minutes * 60_000)} to ${clock.format(end)}`;
  };
  const tick = (point: Point) =>
    (period === "7d" ? justDay : clock).format(Date.parse(point.time));
  const say = (point: Point) =>
    `${span(point)}: ${count.format(point.requests)} requests, ${count.format(point.backendErrors)} errors of the Backend`;
  const shown = active === undefined ? undefined : points[active];

  function move(event: KeyboardEvent) {
    const last = points.length - 1;
    const from = active ?? last;
    const to = {
      ArrowLeft: Math.max(0, active === undefined ? last : from - 1),
      ArrowRight: Math.min(last, active === undefined ? last : from + 1),
      Home: 0,
      End: last,
    }[event.key];
    if (to !== undefined) {
      event.preventDefault();
      setActive(to);
    }
  }

  const height = (value: number) => `${(100 * value) / top}%`;
  const ticks = [0, Math.floor((points.length - 1) / 2), points.length - 1];

  return (
    <figure aria-labelledby={id} className="flex min-w-0 flex-col gap-3">
      <figcaption
        id={id}
        className="flex flex-wrap items-center gap-x-5 gap-y-1 text-[13px] text-text-2"
      >
        <span className="font-medium">
          Requests every{" "}
          {minutes < 60
            ? `${Math.round(minutes)} minutes`
            : `${Math.round(minutes / 60)} hours`}
        </span>
        <span className="flex items-center gap-1.5">
          <span aria-hidden className="size-2.5 rounded-[3px] bg-primary" />
          Other answers
        </span>
        <span className="flex items-center gap-1.5">
          <span aria-hidden className="size-2.5 rounded-[3px] bg-danger" />
          Errors of the Backend
        </span>
      </figcaption>
      <div className="flex gap-2">
        <div
          aria-hidden
          className="flex h-56 flex-col justify-between text-right text-xs text-text-3 tabular-nums"
        >
          {[top, top / 2, 0].map((value) => (
            <span key={value} className="-my-2 leading-4">
              {compact.format(value)}
            </span>
          ))}
        </div>
        <div className="relative h-56 min-w-0 flex-1">
          <div
            aria-hidden
            className="absolute inset-0 flex flex-col justify-between"
          >
            {[0, 1, 2].map((line) => (
              <span key={line} className="border-t" />
            ))}
          </div>
          <div
            role="slider"
            tabIndex={0}
            aria-label="Requests in time"
            aria-valuemin={1}
            aria-valuemax={points.length}
            aria-valuenow={(active ?? points.length - 1) + 1}
            aria-valuetext={say(shown ?? points.at(-1)!)}
            className="absolute inset-0 flex items-stretch rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-4 focus-visible:ring-offset-background"
            onKeyDown={move}
            onFocus={() => setActive((now) => now ?? points.length - 1)}
            onBlur={() => setActive(undefined)}
            onPointerLeave={() => setActive(undefined)}
          >
            {points.map((point, index) => {
              const errors = Math.min(point.backendErrors, point.requests);
              const rest = point.requests - errors;
              return (
                <div
                  key={point.time}
                  className="flex min-w-0 flex-1 flex-col items-center justify-end px-px"
                  onPointerEnter={() => setActive(index)}
                  onPointerDown={() => setActive(index)}
                >
                  {errors > 0 && (
                    <span
                      className={cn(
                        "min-h-[3px] w-full max-w-6 rounded-t-[3px] bg-danger",
                        rest > 0 && "mb-0.5",
                      )}
                      style={{ height: height(errors) }}
                    />
                  )}
                  {rest > 0 && (
                    <span
                      className={cn(
                        "min-h-px w-full max-w-6 bg-primary",
                        errors === 0 && "rounded-t-[3px]",
                        active !== undefined &&
                          active !== index &&
                          "opacity-60",
                      )}
                      style={{ height: height(rest) }}
                    />
                  )}
                </div>
              );
            })}
          </div>
          {shown && active !== undefined && (
            <div
              aria-hidden
              className="pointer-events-none absolute top-0 z-10 w-max max-w-56 rounded-md border bg-raised px-3 py-2 text-[13px] shadow-md"
              style={
                active < points.length / 2
                  ? { left: `${(100 * (active + 1)) / points.length}%` }
                  : {
                      right: `${(100 * (points.length - active)) / points.length}%`,
                    }
              }
            >
              <p className="text-xs text-text-3">{span(shown)}</p>
              <p>
                <strong className="font-semibold tabular-nums">
                  {count.format(shown.requests)}
                </strong>{" "}
                requests
              </p>
              <p className="flex items-center gap-1.5">
                <span aria-hidden className="h-0.5 w-3 bg-danger" />
                <strong className="font-semibold tabular-nums">
                  {count.format(shown.backendErrors)}
                </strong>{" "}
                errors
              </p>
            </div>
          )}
        </div>
      </div>
      <div
        aria-hidden
        className="flex justify-between pl-8 text-xs text-text-3 tabular-nums"
      >
        {ticks.map((index) => (
          <span key={index}>{tick(points[index]!)}</span>
        ))}
      </div>
      <details>
        <summary className="cursor-pointer py-1 text-[13px] text-muted-foreground">
          Show as a table
        </summary>
        <div
          role="region"
          aria-label="Requests in time, as a table"
          tabIndex={0}
          className="mt-1 max-h-72 overflow-auto rounded-lg border outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <table className="w-full text-left text-[13px] tabular-nums">
            <thead>
              <tr>
                {["Time", "Requests", "Errors of the Backend"].map((title) => (
                  <th key={title} className="px-4 py-2 font-medium">
                    {title}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {points.map((point) => (
                <tr key={point.time} className="border-t">
                  <td className="px-4 py-1.5">{span(point)}</td>
                  <td className="px-4 py-1.5">
                    {count.format(point.requests)}
                  </td>
                  <td className="px-4 py-1.5">
                    {count.format(point.backendErrors)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  );
}
