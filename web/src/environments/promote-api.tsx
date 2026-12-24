// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { MoveRightIcon } from "lucide-react";
import { useNavigate } from "react-router";

import { api as client, body, type Schemas } from "@/api/client";
import { nameSchema } from "@/api/name";
import { apiQuery, apisQuery, inTime } from "@/api/queries";
import { rereadAfterWrite } from "@/api/reread";
import { Differences } from "@/apis/differences";
import { gatewayKey, toForm } from "@/apis/spec-form";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import {
  promotedChanges,
  refusalOfPromotion,
  type Refusal,
} from "@/environments/promoted";
import { ActionButton } from "@/session/action-button";

type Api = Schemas["Api"];
type Request = Schemas["PromoteRequest"];

function FieldRow({
  label,
  problem,
  help,
  children,
}: {
  label: string;
  problem: string | undefined;
  help?: string;
  children: (control: {
    id: string;
    "aria-invalid": true | undefined;
    "aria-describedby": string | undefined;
  }) => ReactNode;
}) {
  const id = useId();
  const described = [help && `${id}-help`, problem && `${id}-error`]
    .filter(Boolean)
    .join(" ");
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium">
        {label}
      </label>
      {children({
        id,
        "aria-invalid": problem ? true : undefined,
        "aria-describedby": described || undefined,
      })}
      {problem && (
        <p
          id={`${id}-error`}
          role="alert"
          className="text-[13px] text-destructive"
        >
          {problem}
        </p>
      )}
      {help && (
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          {help}
        </p>
      )}
    </div>
  );
}

/** What the draft of an API that exists would become. */
function Changes({ api, target }: { api: Api; target: string }) {
  const { data } = useQuery(apiQuery(target));
  if (!data || !api.deployedSpec) {
    return null;
  }
  const from = toForm(data.draft);
  const to = toForm(api.deployedSpec);
  const changed = promotedChanges(from, to);
  return changed.length > 0 ? (
    <Differences
      label={`Changes to the draft of ${target}`}
      fields={changed}
      columns={[
        { title: "Now", values: from },
        { title: "After", values: to },
      ]}
    />
  ) : (
    <p className="text-[13px]">
      The draft of {target} has these settings already.
    </p>
  );
}

/** Mounted only while its dialog is open: it starts again every time. */
function PromoteForm({
  api,
  promotion,
  gateways,
  onDone,
}: {
  api: Api;
  promotion: Schemas["Promotion"];
  gateways: Schemas["Gateway"][];
  onDone: (api: Api, created: boolean) => void;
}) {
  const { environment, sourceRevision, blocked, targets } = promotion;
  const linked = targets.some((target) => target.linked);
  const cache = useQueryClient();
  const [picked, pick] = useState(linked ? targets[0]!.apiName : "");
  const target = targets.find(({ apiName }) => apiName === picked);
  const [name, setName] = useState(`${api.name}-${environment}`);
  const places = gateways.filter((item) => item.environment === environment);
  const [chosenGateway, setGateway] = useState("");
  const [chosenHost, setHost] = useState("");
  // The only one there is needs no choice.
  const gateway =
    places.find((item) => gatewayKey(item) === chosenGateway) ??
    (places.length === 1 ? places[0] : undefined);
  const hosts = gateway?.hosts ?? [];
  const host =
    hosts.find((item) => item.name === chosenHost)?.name ??
    (hosts.length === 1 ? hosts[0]!.name : "");
  const [missing, setMissing] = useState<Refusal>();

  const promote = useMutation({
    mutationFn: (wanted: Request) =>
      inTime(new AbortController().signal, async (signal) =>
        body(
          await client.POST("/apis/{apiName}/promote", {
            params: { path: { apiName: api.name } },
            body: wanted,
            signal,
          }),
        ),
      ),
    // Also after a failure: without an answer, it may have been done.
    onSettled: () =>
      void rereadAfterWrite(cache, [{ queryKey: apisQuery.queryKey }]),
  });
  const refusal =
    missing ?? (promote.error ? refusalOfPromotion(promote.error) : undefined);
  const problemOf = (field: Refusal["field"]) =>
    refusal?.field === field ? refusal?.message : undefined;
  const change = <T,>(set: (value: T) => void) => {
    return (value: T) => {
      setMissing(undefined);
      promote.reset();
      set(value);
    };
  };

  function check(): Refusal | undefined {
    if (picked) {
      return undefined;
    }
    const valid = nameSchema.safeParse(name);
    if (!valid.success) {
      return { field: "name", message: valid.error.issues[0]!.message };
    }
    if (!gateway) {
      return { field: "gateway", message: "Choose a Gateway." };
    }
    return host ? undefined : { field: "host", message: "Choose a host." };
  }

  function submit() {
    if (promote.isPending || !sourceRevision) {
      return;
    }
    const found = check();
    setMissing(found);
    if (found) {
      return;
    }
    promote.mutate(
      target
        ? {
            name: target.apiName,
            sourceRevision,
            targetRevision: target.draftRevision,
          }
        : {
            name,
            sourceRevision,
            gateway: { namespace: gateway!.namespace, name: gateway!.name },
            host,
          },
      { onSuccess: (answer) => onDone(answer, !target) },
    );
  }

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      {(targets.length > 1 || (targets.length > 0 && !linked)) && (
        <FieldRow label="Promote to" problem={undefined}>
          {(control) => (
            <NativeSelect
              {...control}
              value={picked}
              disabled={promote.isPending}
              onChange={(event) => change(pick)(event.target.value)}
            >
              {!linked && <option value="">A new API</option>}
              {targets.map(({ apiName }) => (
                <option key={apiName} value={apiName}>
                  {linked ? apiName : `${apiName}, which exists`}
                </option>
              ))}
            </NativeSelect>
          )}
        </FieldRow>
      )}
      {picked ? (
        <>
          {!linked && (
            <p className="text-[13px] text-pretty">
              From now on {picked} follows {api.name}: the next promotions go
              there.
            </p>
          )}
          <Changes api={api} target={picked} />
        </>
      ) : (
        <>
          <FieldRow
            label="Name"
            problem={problemOf("name")}
            help="Lowercase letters, digits and hyphens. It cannot be changed later."
          >
            {(control) => (
              <Input
                {...control}
                value={name}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                disabled={promote.isPending}
                onChange={(event) => change(setName)(event.target.value)}
              />
            )}
          </FieldRow>
          <div className="grid items-start gap-4 sm:grid-cols-2">
            <FieldRow label="Gateway" problem={problemOf("gateway")}>
              {(control) => (
                <NativeSelect
                  {...control}
                  value={gateway ? gatewayKey(gateway) : ""}
                  disabled={promote.isPending}
                  onChange={(event) => change(setGateway)(event.target.value)}
                >
                  {places.length !== 1 && (
                    <option value="">Choose a Gateway</option>
                  )}
                  {places.map((item) => (
                    <option key={gatewayKey(item)} value={gatewayKey(item)}>
                      {gatewayKey(item)}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </FieldRow>
            <FieldRow label="Host" problem={problemOf("host")}>
              {(control) => (
                <NativeSelect
                  {...control}
                  value={host}
                  disabled={promote.isPending}
                  onChange={(event) => change(setHost)(event.target.value)}
                >
                  {hosts.length !== 1 && (
                    <option value="">
                      {gateway ? "Choose a host" : "Choose a Gateway first"}
                    </option>
                  )}
                  {hosts.map((item) => (
                    <option key={item.name} value={item.name}>
                      {item.name}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </FieldRow>
          </div>
        </>
      )}
      <dl className="grid gap-x-4 gap-y-1.5 border-t pt-4 text-[13px] sm:grid-cols-[auto_1fr]">
        <dt className="font-medium">Copied</dt>
        <dd>
          Path prefix, path the Backend receives, protection, rate limit,
          timeout.
        </dd>
        <dt className="font-medium">Not copied</dt>
        <dd>Host, Backend, browser origins, Accesses and Keys.</dd>
      </dl>
      {api.pendingChanges && (
        <p className="text-[13px] text-pretty text-warning">
          The draft of {api.name} has changes that are not deployed. They are
          not promoted.
        </p>
      )}
      {refusal && !refusal.field && (
        <p role="alert" className="text-[13px] break-words text-destructive">
          {refusal.message}
        </p>
      )}
      <DialogFooter>
        <DialogClose asChild>
          <Button type="button" variant="outline">
            Cancel
          </Button>
        </DialogClose>
        <ActionButton
          action="apis.create"
          type="submit"
          disabled={promote.isPending || !sourceRevision}
          reason={blocked}
        >
          {promote.isPending
            ? "Promoting…"
            : picked
              ? "Write the draft"
              : "Create draft"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/** Takes what is deployed of an API to the draft of one of the next environment. */
export function PromoteApi({
  api,
  promotion,
  gateways,
}: {
  api: Api;
  promotion: Schemas["Promotion"];
  gateways: Schemas["Gateway"][] | undefined;
}) {
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  const { environment, blocked } = promotion;
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton
          action="apis.create"
          variant="outline"
          disabled={blocked !== undefined || !gateways}
          reason={blocked}
        >
          Promote to {environment}
          <MoveRightIcon aria-hidden />
        </ActionButton>
      </DialogTrigger>
      <DialogContent className="grid-cols-[minmax(0,1fr)]">
        <DialogHeader>
          <DialogTitle>
            Promote {api.name} to {environment}
          </DialogTitle>
          <DialogDescription>
            Copies what is deployed now to a draft. Nothing changes in{" "}
            {environment} until you deploy it there.
          </DialogDescription>
        </DialogHeader>
        <PromoteForm
          api={api}
          promotion={promotion}
          gateways={gateways ?? []}
          onDone={({ name }, created) => {
            setOpen(false);
            // A new one still needs its Backend.
            void navigate(
              created ? `/apis/${name}?tab=configuration` : `/apis/${name}`,
              created ? { state: { field: "serviceName" } } : {},
            );
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
