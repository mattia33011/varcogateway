// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId } from "react";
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
import { formatAddress } from "@/apis/list";
import { ReasonDetails } from "@/apis/reasons";
import { gatewayKey } from "@/apis/spec-form";

type Address = Schemas["Address"];

const label = "text-xs tracking-wider text-muted-foreground uppercase";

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
      <code className="block font-mono text-sm break-all sm:text-base">
        {formatAddress(address) ?? "No address"}
      </code>
      <span className="text-xs text-muted-foreground">
        {gateway ? `Gateway ${gateway}` : "No Gateway"}
        {protocol && ` · ${protocol}`}
      </span>
    </>
  );
}

const newLabels: Record<Phase, string> = {
  preparing: "New address · waiting for the Gateway",
  verifying: "New address · being verified",
  failed: "New address · could not be prepared",
  ending: "New address · being removed",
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
      <div className="flex flex-col gap-1 text-[13px]">
        <p>
          The new address could not be prepared, so nothing was taken away: the
          previous address keeps answering, with no time limit.
        </p>
        <p>
          <strong className="font-semibold">What to do: </strong>
          correct the settings in{" "}
          <Link
            to={{ search: "?tab=configuration" }}
            className="text-primary underline underline-offset-4"
          >
            Configuration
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
    <div className="flex flex-col gap-1 text-[13px] text-muted-foreground">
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
    <section
      aria-labelledby={id}
      className={cn(
        "flex flex-col gap-5 rounded-xl border bg-card p-5 sm:p-6",
        failed && "border-danger-border",
      )}
    >
      <h2 id={id} className="text-lg font-semibold">
        {outdated ? `At the last read: ${title.toLowerCase()}` : title}
      </h2>
      <div className="grid gap-4 sm:grid-cols-2">
        <div
          role="group"
          aria-label="Previous address"
          className="flex min-w-0 flex-col gap-1.5 rounded-lg border border-dashed bg-background px-4 py-3.5 text-text-3"
        >
          <span className={label}>Previous address · still answering</span>
          <Where address={change.previous} gateways={gateways} />
        </div>
        {change.phase !== "ending" && (
          <div
            role="group"
            aria-label="New address"
            className={cn(
              "flex min-w-0 flex-col gap-1.5 rounded-lg border px-4 py-3.5",
              failed
                ? "border-danger-border bg-danger-soft"
                : "border-primary-border bg-primary-soft-2",
            )}
          >
            <span className={cn(label, !failed && "text-primary")}>
              {newLabels[change.phase]}
            </span>
            <Where address={change.next} gateways={gateways} />
          </div>
        )}
      </div>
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
