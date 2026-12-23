// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { consumersQuery, gatewaysQuery } from "@/api/queries";
import { gatewayTotals, keyTotals, rateLimitTotals } from "@/apis/summary";

/** What a fact knows: its number, or why it has none. */
function Fact({
  title,
  value,
  children,
}: {
  title: string;
  /** Undefined while the data is loading or could not be read. */
  value: number | undefined;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <div
      role="group"
      aria-labelledby={id}
      className="flex min-w-0 flex-col gap-1"
    >
      <span id={id} className="text-sm text-text-3">
        {title}
      </span>
      <span className="text-base font-semibold tabular-nums">
        {value ?? <span aria-hidden>—</span>}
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

function ConsumersFact() {
  const { data, isError } = useQuery(consumersQuery);
  if (!data) {
    return (
      <Fact title="Consumers" value={undefined}>
        <Note>{isError ? "Could not be read" : "Loading…"}</Note>
      </Fact>
    );
  }
  const { consumers, parts } = keyTotals(data);
  return (
    <Fact title="Consumers" value={consumers}>
      <Note>
        {parts
          .map(
            ({ count, label }) =>
              `${count} ${count === 1 ? "Key" : "Keys"} ${label}`,
          )
          .join(" · ")}
      </Note>
    </Fact>
  );
}

function GatewaysFact() {
  const { data, isError } = useQuery(gatewaysQuery);
  if (!data) {
    return (
      <Fact title="Gateways" value={undefined}>
        <Note>{isError ? "Could not be read" : "Loading…"}</Note>
      </Fact>
    );
  }
  const { count, drivers, unavailable } = gatewayTotals(data);
  return (
    <Fact title="Gateways" value={count}>
      {drivers.length > 0 && (
        <p className="font-mono text-xs">{drivers.join(", ")}</p>
      )}
      {unavailable > 0 && <Note>{unavailable} not available</Note>}
      {count === 0 && <Note>None configured</Note>}
    </Fact>
  );
}

function RateLimitsFact({ apis }: { apis: Schemas["ApiSummary"][] }) {
  const { data: gateways, isError } = useQuery(gatewaysQuery);
  const { count, perReplica } = rateLimitTotals(apis, gateways ?? []);
  // What the Gateway counts on is only known with the Gateways.
  return (
    <Fact title="Active rate limits" value={count}>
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
    </Fact>
  );
}

/**
 * What stands around the APIs. Each fact has its own data and shows a dash and
 * a word, never a number it does not know.
 */
export function ListSummary({ apis }: { apis: Schemas["ApiSummary"][] }) {
  return (
    <section
      aria-label="Summary"
      className="flex flex-wrap gap-x-12 gap-y-6 border-t pt-6"
    >
      <ConsumersFact />
      <GatewaysFact />
      <RateLimitsFact apis={apis} />
    </section>
  );
}
