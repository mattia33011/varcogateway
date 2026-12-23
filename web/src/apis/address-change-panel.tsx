// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, type ReactNode } from "react";
import { cn } from "cn";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import {
  addressChange,
  settlingSeconds,
  type AddressChange,
  type Phase,
  type Step,
  type StepState,
} from "@/apis/address-change";
import { findGateway } from "@/apis/capabilities";
import { BackendEnd } from "@/apis/path";
import { ReasonDetails } from "@/apis/reasons";
import { gatewayKey } from "@/apis/spec-form";
import {
  Gate,
  Stage,
  Wire,
  Wrapping,
  type GateKind,
  type WireKind,
} from "@/components/gate";

type Address = Schemas["Address"];

const label = "text-sm text-text-3";

function Where({
  address,
  gateways,
}: {
  address: Address | undefined;
  gateways: Schemas["Gateway"][] | undefined;
}) {
  const gateway = gatewayKey(address?.gateway);
  const protocol =
    gateways &&
    findGateway(gateways, gateway)?.hosts.find(
      (host) => host.name === address?.host,
    )?.protocol;
  return (
    <>
      <code className="block text-base font-medium wrap-anywhere md:text-[17px]">
        {address ? (
          <Wrapping parts={[address.host ?? "…", address.pathPrefix ?? "/…"]} />
        ) : (
          "No address"
        )}
      </code>
      <span className="text-[13px] text-text-3">
        {gateway ? `Gateway ${gateway}` : "No Gateway"}
        {protocol && ` · ${protocol}`}
      </span>
    </>
  );
}

/** One of the two addresses, on its way to the same Backend. */
function Lane({
  name,
  kind,
  wire,
  children,
}: {
  name: string;
  kind: GateKind;
  wire: WireKind;
  children: ReactNode;
}) {
  return (
    <div className="stage-path">
      <div
        role="group"
        aria-label={name}
        className="stage-end flex flex-col items-center gap-1 @min-[540px]:flex-[0_1_250px] @min-[540px]:items-start"
      >
        {children}
      </div>
      <Wire kind={wire} />
      <Gate kind={kind} className="size-[76px]" />
      <Wire kind={wire} />
    </div>
  );
}

const newLabels: Record<Phase, string> = {
  preparing: "New address, waiting for the Gateway",
  verifying: "New address, being verified",
  failed: "New address, could not be prepared",
  ending: "New address, being removed",
};

const stepWords: Record<StepState, string> = {
  done: "Done",
  doing: "Waiting for it",
  later: "Not yet",
  unknown: "Not reported",
  skipped: "Not needed",
};

const bars: Record<StepState, string> = {
  done: "bg-primary",
  doing: "bg-[linear-gradient(90deg,var(--warning)_55%,var(--track)_55%)]",
  later: "bg-track",
  unknown: "bg-track",
  skipped: "bg-track opacity-50",
};

function StepItem({ step }: { step: Step }) {
  return (
    <li className="flex min-w-0 flex-col gap-2">
      <div aria-hidden className={cn("h-1 rounded-sm", bars[step.state])} />
      <span className="text-[13px] font-semibold">{step.title}</span>
      <span className="text-xs text-muted-foreground">{step.detail}</span>
      <span
        className={cn(
          "text-xs font-medium",
          step.state === "done" && "text-primary",
          step.state === "doing" && "text-warning",
          step.state !== "done" &&
            step.state !== "doing" &&
            "text-muted-foreground",
        )}
      >
        {stepWords[step.state]}
      </span>
    </li>
  );
}

function Next({ change }: { change: AddressChange }) {
  if (change.phase === "failed") {
    return (
      <div className="flex max-w-[70ch] flex-col gap-1">
        <p>
          The new address could not be prepared, so nothing was taken away: the
          previous address keeps answering, with no time limit.
        </p>
        <p>
          <strong className="font-semibold">What to do: </strong>
          correct{" "}
          <Link
            to={{ search: "?tab=configuration" }}
            className="text-primary underline underline-offset-4"
          >
            the settings
          </Link>{" "}
          and deploy again (the new deploy replaces the version being prepared),
          or withdraw the API to remove both addresses.
        </p>
      </div>
    );
  }
  if (change.phase === "ending") {
    return (
      <p className="text-[13px]">
        The API is going away: both addresses are removed once the cluster has
        caught up.
      </p>
    );
  }
  return (
    <div className="flex max-w-[70ch] flex-col gap-1 text-muted-foreground">
      <p>
        <strong className="font-semibold text-foreground">Next: </strong>
        the previous address is removed only after the new one is verified and
        both have answered for at least {settlingSeconds} s. Then it answers
        404, without a redirect. Until then Keys and Accesses apply to both
        addresses, and Withdraw removes both.
      </p>
      <p>
        This is not a promise that no request fails. Varco cannot send a valid
        Key to the new address, so it checks the statuses and the answer without
        a Key, not a call with a Key. In a test, on 1 change out of 16 a valid
        Key got a 401 for about 30 ms just after the new route started.
      </p>
    </div>
  );
}

/**
 * The address change of an API, from its status: the address that still
 * answers, the new one, and the steps the status can vouch for. Nothing when
 * the API has no change under way.
 */
export function AddressChangePanel({
  api,
  outdated,
  gateways,
  withCause,
}: {
  api: Schemas["Api"];
  outdated: boolean;
  gateways: Schemas["Gateway"][] | undefined;
  /** Where nothing else tells why the API waits or failed. */
  withCause: boolean;
}) {
  const id = useId();
  const change = addressChange(api);
  if (!change) {
    return null;
  }
  const failed = change.phase === "failed";
  const title = failed
    ? "Address change failed"
    : change.phase === "ending"
      ? "Both addresses are being removed"
      : "Address change in progress";
  return (
    <section aria-labelledby={id} className="flex flex-col gap-5">
      <Stage>
        <div className="flex flex-col gap-8 @min-[640px]:flex-row @min-[640px]:items-center @min-[640px]:gap-5">
          <div className="flex min-w-0 flex-[3_1_0] flex-col gap-8">
            <Lane name="Previous address" kind="ready" wire="open">
              <span className={label}>Previous address, still answering</span>
              <Where address={change.previous} gateways={gateways} />
            </Lane>
            {change.phase !== "ending" && (
              <Lane
                name="New address"
                kind={failed ? "error" : "waiting"}
                wire={failed ? "stopped" : "waiting"}
              >
                <span className={cn(label, failed && "text-destructive")}>
                  {newLabels[change.phase]}
                </span>
                <Where address={change.next} gateways={gateways} />
              </Lane>
            )}
          </div>
          <BackendEnd api={api} />
        </div>
      </Stage>
      <h2 id={id} className="text-xl font-semibold tracking-[-0.015em]">
        {outdated ? `At the last read: ${title.toLowerCase()}` : title}
      </h2>
      {change.steps.length > 0 && (
        <ol
          aria-label="Steps of the change"
          className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4"
        >
          {change.steps.map((step) => (
            <StepItem key={step.id} step={step} />
          ))}
        </ol>
      )}
      {withCause && api.reason && <ReasonDetails reason={api.reason} />}
      <Next change={change} />
    </section>
  );
}
