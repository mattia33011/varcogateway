// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type ReactNode } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { trafficQuery } from "@/api/queries";
import { TrafficChart } from "@/apis/traffic-chart";
import { Notice } from "@/components/box";
import { EmptyState } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

type Traffic = Schemas["Traffic"];
type Figures = Schemas["TrafficFigures"];
type Period = Schemas["TrafficPeriod"];

const periods: [Period, string][] = [
  ["1h", "Last hour"],
  ["24h", "24 hours"],
  ["7d", "7 days"],
];

const number = new Intl.NumberFormat("en");
const share = new Intl.NumberFormat("en", {
  style: "percent",
  maximumFractionDigits: 1,
});

const latency = (ms: number) =>
  ms < 1000
    ? `${ms < 10 ? ms : Math.round(ms)} ms`
    : `${(ms / 1000).toFixed(1)} s`;

/** Why there are no figures. Never a zero in place of "not known". */
const nothing: Record<
  Exclude<Traffic["state"], "ok">,
  { title: string; text: ReactNode }
> = {
  noRequests: {
    title: "No requests seen in this period",
    text: "Prometheus has the metrics of the Gateway, and none about this API.",
  },
  noMetrics: {
    title: "Prometheus has no metrics of this Gateway",
    text: "Check that it scrapes the pods of the Gateway, and that its targets are up. The documentation has a ready example.",
  },
  unreachable: {
    title: "Prometheus did not answer",
    text: "Check its address in the configuration of Varco, and the log of Varco. This page asks again by itself.",
  },
  notConfigured: {
    title: "No Prometheus is connected",
    text: (
      <>
        Varco works without one. To see the traffic here, set{" "}
        <code>prometheus.url</code> in the configuration of Varco.
      </>
    ),
  },
  unsupported: {
    title: "No metrics for this Gateway",
    text: "Its implementation has no metrics that Varco can read.",
  },
};

function Figure({
  label,
  value,
  children,
}: {
  label: string;
  value: string;
  children?: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-sm text-text-3">{label}</dt>
      <dd>
        <span className="block text-2xl font-semibold">{value}</span>
        {children && (
          <span className="block text-[13px] text-pretty text-text-3">
            {children}
          </span>
        )}
      </dd>
    </div>
  );
}

type Missing = Schemas["MissingFigure"];

const shown = (value: number | undefined) =>
  value === undefined ? "Not known" : number.format(value);

/** Why the Gateway has no such number, in the words of its driver. */
function Why({ missing, of }: { missing: Missing[]; of: Missing["figure"] }) {
  const found = missing.find(({ figure }) => figure === of);
  return found && <span className="block">{found.message}</span>;
}

function FigureList({
  figures,
  missing,
}: {
  figures: Figures;
  missing: Missing[];
}) {
  const { requests, backendErrors, refusedNoKey, refusedRateLimit } = figures;
  const { latencyP50Ms: median, latencyP95Ms: high } = figures;
  const refused = (refusedNoKey ?? 0) + (refusedRateLimit ?? 0);
  const partial = refusedNoKey === undefined || refusedRateLimit === undefined;
  return (
    <dl
      aria-label="Figures"
      className="grid gap-x-8 gap-y-6 sm:grid-cols-2 xl:grid-cols-4"
    >
      <Figure label="Requests" value={shown(requests)}>
        Without those refused for the Key.
        <Why missing={missing} of="requests" />
      </Figure>
      <Figure label="Errors of the Backend" value={shown(backendErrors)}>
        {requests !== undefined &&
          requests > 0 &&
          backendErrors !== undefined &&
          `${share.format(backendErrors / requests)}. `}
        Answers 5xx, or the Backend was not reached.
        <Why missing={missing} of="backendErrors" />
      </Figure>
      <Figure
        label="Refused by the Gateway"
        value={
          !partial
            ? number.format(refused)
            : refused > 0
              ? `${number.format(refused)} or more`
              : "Not known"
        }
      >
        <span className="block">
          No valid Key (401): {shown(refusedNoKey).toLowerCase()}
        </span>
        <Why missing={missing} of="refusedNoKey" />
        <span className="block">
          Rate limit (429): {shown(refusedRateLimit).toLowerCase()}
        </span>
        <Why missing={missing} of="refusedRateLimit" />
        {refusedNoKey !== undefined && refusedNoKey > 0 && (
          <span className="block">
            Varco&apos;s own check adds about two a minute.
          </span>
        )}
      </Figure>
      <Figure
        label="Latency, median"
        value={median === undefined ? "Not known" : latency(median)}
      >
        {high !== undefined
          ? `95 of 100 answers of the Backend within ${latency(high)}.`
          : !missing.some(({ figure }) => figure === "latency") &&
            "The Backend answered nothing."}
        <Why missing={missing} of="latency" />
      </Figure>
    </dl>
  );
}

function Content({ traffic }: { traffic: Traffic }) {
  const { state, figures, points, period, missing = [] } = traffic;
  const uncounted = traffic.backendDownUncounted && (
    <Notice
      tone="warning"
      role="status"
      title="Some requests are not counted now"
    >
      <p className="text-pretty">
        The Backend has no ready endpoints. The Gateway refuses the requests,
        and counts none of them: they are in no figure here.
      </p>
    </Notice>
  );
  if (state !== "ok") {
    const { title, text } = nothing[state];
    return (
      <>
        {uncounted}
        <EmptyState title={title}>{text}</EmptyState>
      </>
    );
  }
  return (
    <>
      {uncounted}
      {figures && <FigureList figures={figures} missing={missing} />}
      {points && points.length > 1 && (
        <TrafficChart key={period} points={points} period={period} />
      )}
    </>
  );
}

/** The traffic of a deployed API, as Prometheus tells it. */
export function TrafficView({ api }: { api: Schemas["Api"] }) {
  const [period, setPeriod] = useState<Period>("24h");
  const { data, error, isPlaceholderData, refetch } = useQuery({
    ...trafficQuery(api.name, period),
    enabled: api.deployed,
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
  if (!api.deployed) {
    return (
      <EmptyState title="Deploy the API first">
        Only a deployed API has traffic.
      </EmptyState>
    );
  }
  return (
    <>
      <div role="group" aria-label="Period" className="flex flex-wrap gap-2">
        {periods.map(([value, label]) => (
          <Button
            key={value}
            variant={value === period ? "secondary" : "ghost"}
            aria-pressed={value === period}
            className="aria-pressed:font-semibold"
            onClick={() => setPeriod(value)}
          >
            {label}
          </Button>
        ))}
      </div>
      {error && (
        <Notice tone="error" role="alert" title="The traffic could not be read">
          <p>
            {explain(error)}
            {data && " What is shown was read before."}
          </p>
          <div>
            <Button variant="outline" size="sm" onClick={() => void refetch()}>
              Try again
            </Button>
          </div>
        </Notice>
      )}
      {data ? (
        <div
          className={`flex min-w-0 flex-col gap-9 ${isPlaceholderData ? "opacity-50" : ""}`}
        >
          <Content traffic={data} />
        </div>
      ) : (
        !error && (
          <div role="status">
            <span className="sr-only">Loading the traffic…</span>
            <Skeleton className="h-72 rounded-lg" />
          </div>
        )
      )}
    </>
  );
}
