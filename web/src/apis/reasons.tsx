// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { remedies } from "@/apis/remedies";
import {
  fieldLabels,
  fieldOfPath,
  type Field,
  type FormValues,
} from "@/apis/spec-form";

type Reason = Schemas["Reason"];

/** What to call the place a path leads to: a whole group, or one field. */
function placeName(path: string, field: Field) {
  const group = /^(spec\.)?(draft\.)?(address|backend)$/.exec(path)?.[3];
  return group ?? fieldLabels[field].toLowerCase();
}

function Manifest({ yaml }: { yaml: string }) {
  return (
    <details>
      <summary className="cursor-pointer py-1 text-[13px] text-muted-foreground">
        ReferenceGrant to apply
      </summary>
      <pre
        tabIndex={0}
        aria-label="ReferenceGrant YAML"
        className="mt-1 overflow-auto rounded-md border bg-code px-4 py-3 font-mono text-[12.5px]"
      >
        {yaml}
      </pre>
    </details>
  );
}

function Conditions({
  conditions,
}: {
  conditions: Schemas["ClusterCondition"][];
}) {
  return (
    <details>
      <summary className="cursor-pointer py-1 text-[13px] text-muted-foreground">
        Details from the cluster
      </summary>
      <ul className="mt-1 flex flex-col gap-2 rounded-md border bg-code px-4 py-3 font-mono text-[12.5px] break-words">
        {conditions.map((condition, index) => (
          <li key={index}>
            <span className="block">
              {condition.kind} {condition.namespace}/{condition.name}
            </span>
            <span className="block text-muted-foreground">
              {condition.type}={condition.status}
              {condition.reason && ` (${condition.reason})`}
              {condition.message && `: ${condition.message}`}
            </span>
          </li>
        ))}
      </ul>
    </details>
  );
}

/** Cause, remedy and what the cluster says about a reason. */
export function ReasonDetails({ reason }: { reason: Reason }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <p className="text-pretty break-words">{reason.message}</p>
      <p className="text-pretty">
        <strong className="font-semibold">What to do: </strong>
        {remedies[reason.code] ?? "Read the details from the cluster."}
      </p>
      {reason.referenceGrantYaml && (
        <Manifest yaml={reason.referenceGrantYaml} />
      )}
      {reason.conditions && reason.conditions.length > 0 && (
        <Conditions conditions={reason.conditions} />
      )}
    </div>
  );
}

export function ReasonList({
  label,
  reasons,
  values,
}: {
  label: string;
  reasons: Reason[];
  /** When given, each reason about a field leads to its settings. */
  values?: FormValues;
}) {
  return (
    <ul aria-label={label} className="flex flex-col">
      {reasons.map((reason, index) => {
        const field = values && fieldOfPath(reason.field, values);
        return (
          <li
            key={index}
            className="border-t px-(--row-x,0px) py-3 text-[13px]"
          >
            <ReasonDetails reason={reason} />
            {field && (
              <Link
                to={{ search: "?tab=configuration" }}
                state={{ field }}
                className="inline-flex min-h-6 items-center text-primary underline-offset-4 hover:underline"
              >
                Edit {placeName(reason.field!, field)}
              </Link>
            )}
          </li>
        );
      })}
    </ul>
  );
}
