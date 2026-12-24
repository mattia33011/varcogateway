// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import {
  formatBackend,
  isStopped,
  lookOf,
  shownSpec,
  stateOf,
} from "@/apis/list";
import type { Field } from "@/apis/spec-form";
import {
  End,
  Gate,
  Stage,
  Wire,
  Breakable,
  Wrapping,
  type WireKind,
} from "@/components/gate";
import { StatusMark } from "@/components/status-mark";
import { Button } from "@/components/ui/button";
import { useCan } from "@/session/permissions";

type Api = Schemas["Api"];

/** Opens the settings of the API on one field. */
function Set({
  field,
  missing,
  children,
}: {
  field: Field;
  /** Nothing is there yet: setting it is the next thing to do. */
  missing: boolean;
  children: string;
}) {
  const to = { search: "?tab=configuration" };
  return missing ? (
    <Button asChild>
      <Link to={to} state={{ field }}>
        {children}
      </Link>
    </Button>
  ) : (
    <Link
      to={to}
      state={{ field }}
      aria-label={children}
      className="inline-flex min-h-8 items-center text-sm font-medium text-primary underline underline-offset-4"
    >
      Change
    </Link>
  );
}

export function BackendEnd({
  api,
  children,
}: {
  api: Api;
  children?: ReactNode;
}) {
  const { backend } = shownSpec(api);
  const shown = formatBackend(backend);
  const outside = backend?.type === "external";
  return (
    <End label="Backend" value={shown && <Breakable>{shown}</Breakable>}>
      {outside && (
        <span className="text-[13px] text-text-3">Outside the cluster</span>
      )}
      {children}
    </End>
  );
}

function wires(api: Api, outdated: boolean): [WireKind, WireKind] {
  const state = stateOf(api);
  if (state === "draft" || state === "unknown" || outdated) {
    return ["off", "off"];
  }
  if (isStopped(api)) {
    return ["stopped", "off"];
  }
  return state === "ready" ? ["open", "open"] : ["waiting", "waiting"];
}

/**
 * The API as a path: the address it answers at, the gate, the Backend. Where the
 * path stops, the line changes too, and it is said in words.
 */
export function ApiPath({ api, outdated }: { api: Api; outdated: boolean }) {
  const allowed = useCan("apis.update") && api.status !== "deleting";
  const { address, backend } = shownSpec(api);
  const [before, after] = wires(api, outdated);
  const stopped = isStopped(api) && !outdated;
  const noAddress = !address?.host && !address?.pathPrefix;
  const noBackend = !formatBackend(backend);
  return (
    <Stage>
      <div className="stage-path">
        <End
          label="Address"
          value={
            noAddress ? undefined : (
              <Wrapping
                parts={[address?.host || "…", address?.pathPrefix || "/…"]}
              />
            )
          }
        >
          {stopped ? (
            <StatusMark kind="error">Does not answer</StatusMark>
          ) : allowed ? (
            <Set
              field={noAddress ? "gateway" : "pathPrefix"}
              missing={noAddress}
            >
              {noAddress ? "Set the address" : "Change the address"}
            </Set>
          ) : (
            noAddress && <span>Not set</span>
          )}
        </End>
        <Wire kind={before} />
        <Gate
          kind={lookOf(api, outdated).gate}
          className="size-24 md:size-[132px]"
        />
        <Wire kind={after} />
        <BackendEnd api={api}>
          {stopped ? (
            <span className="text-[13px] text-text-3">Not reached</span>
          ) : allowed ? (
            <Set
              field={
                backend?.type === "external" ? "externalHost" : "serviceName"
              }
              missing={noBackend}
            >
              {noBackend ? "Set the Backend" : "Change the Backend"}
            </Set>
          ) : (
            noBackend && <span>Not set</span>
          )}
        </BackendEnd>
      </div>
    </Stage>
  );
}
