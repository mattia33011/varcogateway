// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { End, Gate, Stage, Wire, type GateKind } from "@/components/gate";
import type { WireKind } from "@/components/gate";
import { keysOf, lookOf } from "@/consumers/look";

const wires: Record<GateKind, WireKind> = {
  ready: "open",
  public: "open",
  waiting: "waiting",
  error: "stopped",
  draft: "off",
};

/** A Consumer as a path: the application with its Keys, the gate, its APIs. */
export function ConsumerPath({
  consumer,
  outdated,
}: {
  consumer: Schemas["Consumer"];
  outdated: boolean;
}) {
  const { gate, word } = lookOf(consumer, outdated);
  const { apis } = consumer;
  const [only] = apis;
  const wire = wires[gate];
  return (
    <Stage>
      <div className="stage-path">
        <End label="Application" value={consumer.name}>
          <span className="text-sm text-text-3">{keysOf(consumer)}</span>
        </End>
        <Wire kind={wire} />
        <span className="flex flex-col items-center gap-2">
          <Gate kind={gate} className="size-24 md:size-[132px]" />
          <span className="text-sm font-medium text-text-2">{word}</span>
        </span>
        <Wire kind={wire} />
        <End
          label="Has access to"
          value={
            apis.length === 1
              ? only?.apiName
              : apis.length > 1
                ? `${apis.length} APIs`
                : undefined
          }
        >
          {apis.length === 0 && <span>No API yet</span>}
          {apis.length === 1 && only && (
            <Link
              to={`/apis/${only.apiName}`}
              className="inline-flex min-h-8 items-center text-sm font-medium text-primary underline underline-offset-4"
            >
              Open the API
            </Link>
          )}
        </End>
      </div>
    </Stage>
  );
}
