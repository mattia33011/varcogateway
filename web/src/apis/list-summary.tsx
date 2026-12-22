// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { consumersQuery, gatewaysQuery } from "@/api/queries";
import {
  apiTotals,
  gatewayTotals,
  keyTotals,
  rateLimitTotals,
} from "@/apis/summary";

/** What a card knows: its number, or why it has none. */
function Card({
  title,
  value,
  unit,
  children,
}: {
  title: string;
  /** Undefined while the data is loading or could not be read. */
  value: number | undefined;
  /** After the number, such as the total. */
  unit?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <div
      role="group"
      aria-labelledby={id}
      className="flex min-w-0 flex-col gap-2.5 rounded-xl border bg-card p-5"
    >
      <span id={id} className="text-[13px] text-muted-foreground">
        {title}
      </span>
      <span className="font-display text-4xl leading-none font-semibold tracking-tight tabular-nums">
        {value ?? <span aria-hidden>—</span>}
        {unit && (
          <span className="text-lg font-normal text-muted-foreground">
            {unit}
          </span>
        )}
      </span>
      <div className="text-[13px] break-words text-muted-foreground">
        {children}
      </div>
    </div>
  );
}

const Note = ({ children }: { children: ReactNode }) => (
  <p className="text-[13px]">{children}</p>
);

const segments = [
  { key: "ready", label: "Ready", color: "bg-primary" },
  { key: "waiting", label: "Waiting", color: "bg-warning" },
  { key: "error", label: "Error", color: "bg-danger" },
  { key: "draft", label: "Draft", color: "bg-track" },
] as const;

/** The proportions as a bar, and in words, so that the color is not alone. */
function StatusBar({ totals }: { totals: ReturnType<typeof apiTotals> }) {
  const present = segments.filter(({ key }) => totals[key] > 0);
  return (
    <>
      <div aria-hidden className="flex h-1.5 gap-1">
        {present.length === 0 ? (
          <div className="h-full flex-1 rounded-[3px] bg-track" />
        ) : (
          present.map(({ key, color }) => (
            <div
              key={key}
              className={`h-full rounded-[3px] ${color}`}
              style={{ flexGrow: totals[key] }}
            />
          ))
        )}
      </div>
      <Note>
        {totals.total === 0
          ? "No APIs yet"
          : present.filter(({ key }) => key !== "ready").length === 0
            ? "All Ready"
            : present
                .filter(({ key }) => key !== "ready")
                .map(({ key, label }) => `${totals[key]} ${label}`)
                .join(" · ")}
      </Note>
    </>
  );
}

function ApisCard({
  apis,
  failed,
  outdated,
}: {
  apis: Schemas["ApiSummary"][] | undefined;
  failed: boolean;
  outdated: boolean;
}) {
  if (!apis) {
    return (
      <Card title="APIs Ready" value={undefined}>
        <Note>{failed ? "The APIs could not be read" : "Loading…"}</Note>
      </Card>
    );
  }
  const totals = apiTotals(apis);
  // An answer that is not current does not say what works.
  if (outdated) {
    return (
      <Card title="APIs Ready" value={undefined} unit={` / ${totals.total}`}>
        <Note>Not confirmed by the last read</Note>
      </Card>
    );
  }
  return (
    <Card title="APIs Ready" value={totals.ready} unit={` / ${totals.total}`}>
      <StatusBar totals={totals} />
    </Card>
  );
}

function ConsumersCard() {
  const { data, isError } = useQuery(consumersQuery);
  if (!data) {
    return (
      <Card title="Consumers" value={undefined}>
        <Note>{isError ? "Could not be read" : "Loading…"}</Note>
      </Card>
    );
  }
  const { consumers, parts } = keyTotals(data);
  return (
    <Card title="Consumers" value={consumers}>
      <Note>
        {parts
          .map(
            ({ count, label }) =>
              `${count} ${count === 1 ? "Key" : "Keys"} ${label}`,
          )
          .join(" · ")}
      </Note>
    </Card>
  );
}

function GatewaysCard() {
  const { data, isError } = useQuery(gatewaysQuery);
  if (!data) {
    return (
      <Card title="Gateways" value={undefined}>
        <Note>{isError ? "Could not be read" : "Loading…"}</Note>
      </Card>
    );
  }
  const { count, drivers, unavailable } = gatewayTotals(data);
  return (
    <Card title="Gateways" value={count}>
      {drivers.length > 0 && (
        <p className="font-mono text-xs">{drivers.join(", ")}</p>
      )}
      {unavailable > 0 && <Note>{unavailable} not available</Note>}
      {count === 0 && <Note>None configured</Note>}
    </Card>
  );
}

function RateLimitsCard({
  apis,
}: {
  apis: Schemas["ApiSummary"][] | undefined;
}) {
  const { data: gateways, isError } = useQuery(gatewaysQuery);
  if (!apis) {
    return (
      <Card title="Active rate limits" value={undefined}>
        <Note>Waiting for the APIs</Note>
      </Card>
    );
  }
  const { count, perReplica } = rateLimitTotals(apis, gateways ?? []);
  // What the Gateway counts on is only known with the Gateways.
  return (
    <Card title="Active rate limits" value={count}>
      {count === 0 ? (
        <Note>No API is limited</Note>
      ) : perReplica ? (
        <Note>Counted by each proxy replica</Note>
      ) : !gateways ? (
        <Note>
          {isError
            ? "How the Gateway counts could not be read"
            : "Loading how the Gateway counts…"}
        </Note>
      ) : null}
    </Card>
  );
}

/**
 * The four cards over the list. Each has its own data and shows a dash and a
 * word, never a number it does not know.
 */
export function ListSummary({
  apis,
  failed,
  outdated,
}: {
  apis: Schemas["ApiSummary"][] | undefined;
  /** The list could not be read and there is no earlier answer. */
  failed: boolean;
  outdated: boolean;
}) {
  return (
    <section
      aria-label="Summary"
      className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4"
    >
      <ApisCard apis={apis} failed={failed} outdated={outdated} />
      <ConsumersCard />
      <GatewaysCard />
      <RateLimitsCard apis={apis} />
    </section>
  );
}
