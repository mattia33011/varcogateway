// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type ReactNode } from "react";
import { cn } from "cn";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { capabilitiesFor } from "@/apis/capabilities";
import { useHeldBack } from "@/apis/held-back";
import { Differences } from "@/apis/differences";
import { formatAddress } from "@/apis/list";
import { ReasonDetails, ReasonList } from "@/apis/reasons";
import { changedFields, gatewayKey, toForm } from "@/apis/spec-form";
import type { Deploy } from "@/apis/use-deploy";
import type { DraftForm } from "@/apis/use-draft-form";
import { problemCode, writeFailure } from "@/apis/writes";
import { ApiError } from "@/api/client";
import { Box, Notice } from "@/components/box";
import { Button } from "@/components/ui/button";
import { useRestoreFocus } from "@/components/use-restore-focus";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ActionButton } from "@/session/action-button";

type Api = Schemas["Api"];

interface Props {
  api: Api;
  outdated: boolean;
  form: DraftForm;
  deploy: Deploy;
  gateways: Schemas["Gateway"][] | undefined;
}

const link = "text-primary underline-offset-4 hover:underline";

function Unsaved({ form }: Props) {
  if (!form.edit) {
    return null;
  }
  return (
    <Notice tone="info" role="status" title="You have unsaved edits">
      <p>
        {form.conflict
          ? "The draft also changed elsewhere. "
          : "They are not part of the draft yet: save them or undo them before a deploy or a discard. "}
        <Link
          to={{ search: "?tab=configuration" }}
          className={cn(link, "underline")}
        >
          Review in Configuration
        </Link>
      </p>
    </Notice>
  );
}

/** What went wrong with a deploy or a discard, from any tab. */
export function DeployFailure({ api, deploy }: Pick<Props, "api" | "deploy">) {
  const { error, variables } = deploy.deploy.isError
    ? deploy.deploy
    : deploy.discard;
  if (!error) {
    return null;
  }
  const what = deploy.deploy.isError ? "deployed" : "discarded";
  const title = deploy.deploy.isError ? "Deploy failed" : "Discard failed";
  const code = problemCode(error);
  if (code === "revisionMismatch") {
    return (
      <Notice tone="warning" role="alert" title={title}>
        <p>
          The draft changed before your request arrived, so nothing was {what}.
          Review what is shown now and try again.
        </p>
      </Notice>
    );
  }
  if (code === "deployBlocked") {
    // The checks are about a draft: they say nothing about a newer one.
    if (variables !== api.draftRevision) {
      return null;
    }
    const blockers = (error as ApiError).problem?.blockers ?? [];
    return (
      <div
        role="alert"
        aria-label={title}
        className="overflow-hidden rounded-lg border border-danger-border bg-card"
      >
        <div className="bg-danger-soft px-5 py-4">
          <h2 className="font-medium">{title}</h2>
          <p className="mt-1 text-[13px]">
            The preliminary checks did not pass. Nothing was written.
          </p>
        </div>
        <ReasonList label="Failed checks" reasons={blockers} />
      </div>
    );
  }
  return (
    <Notice tone="error" role="alert" title={title}>
      <p>{writeFailure(error)}</p>
    </Notice>
  );
}

const statusTitles: Record<Schemas["ApiStatus"], string> = {
  ready: "Ready, with a remark",
  waiting: "Waiting for the cluster",
  error: "This API is in error",
  withdrawing: "Being withdrawn",
  deleting: "Being deleted",
};

const withoutReason: Partial<Record<Schemas["ApiStatus"], string>> = {
  waiting: "The cluster has not caught up yet. Nothing to do for now.",
  error: "The cluster gave no cause.",
  withdrawing: "The API may still answer until the cluster has caught up.",
  deleting: "It stays listed until route and protection are gone.",
};

function Status(props: Props) {
  const { api, outdated } = props;
  const { status, reason } = api;
  if (!status || (status === "ready" && !reason)) {
    return null;
  }
  const title = statusTitles[status];
  return (
    <Notice
      tone={status === "error" ? "error" : "warning"}
      title={outdated ? `At the last read: ${title.toLowerCase()}` : title}
    >
      {reason ? (
        <ReasonDetails reason={reason} />
      ) : (
        <p>{withoutReason[status]}</p>
      )}
    </Notice>
  );
}

function Warnings({ api }: Props) {
  // What already blocks the deploy is listed there.
  const warnings = api.warnings.filter(
    (warning) =>
      !api.deployBlockers.some(
        (blocker) =>
          blocker.code === warning.code && blocker.message === warning.message,
      ),
  );
  if (warnings.length === 0) {
    return null;
  }
  return (
    <Box title="Warnings">
      <ReasonList label="Warnings" reasons={warnings} />
    </Box>
  );
}

function Blockers({ api }: Props) {
  return (
    <>
      <p className="border-t px-5 py-3 text-[13px] font-medium">
        What is missing or prevents a deploy
      </p>
      <ReasonList
        label="Deploy blockers"
        reasons={api.deployBlockers}
        values={toForm(api.draft)}
      />
    </>
  );
}

function DiscardChanges(props: Props) {
  const { api, deploy } = props;
  const held = useHeldBack(props);
  // The revision on screen when the question was asked.
  const [asked, setAsked] = useState<string>();
  const focus = useRestoreFocus();
  return (
    <>
      <ActionButton
        action="apis.update"
        variant="outline"
        size="sm"
        disabled={held.discard !== undefined}
        reason={held.discard}
        onClick={(event) => {
          focus.remember(event);
          setAsked(api.draftRevision);
        }}
      >
        {deploy.discard.isPending ? "Discarding…" : "Discard changes"}
      </ActionButton>
      <Dialog
        open={asked !== undefined}
        onOpenChange={(open) => !open && setAsked(undefined)}
      >
        <DialogContent onCloseAutoFocus={focus.onCloseAutoFocus}>
          <DialogHeader>
            <DialogTitle>Discard pending changes?</DialogTitle>
            <DialogDescription>
              The draft goes back to the deployed version. The deployed version
              is not touched.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="outline">Cancel</Button>
            </DialogClose>
            <ActionButton
              action="apis.update"
              variant="destructive"
              disabled={held.discard !== undefined}
              reason={held.discard}
              onClick={() => {
                if (asked !== undefined) {
                  deploy.run("discard", asked);
                  setAsked(undefined);
                }
              }}
            >
              Discard changes
            </ActionButton>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

function Pending(props: Props) {
  const { api } = props;
  if (!api.pendingChanges) {
    return null;
  }
  const draft = toForm(api.draft);
  const deployed = api.deployedSpec && toForm(api.deployedSpec);
  const changed = deployed ? changedFields(deployed, draft) : [];
  return (
    <Box
      title="Pending changes"
      description="Saved, not active. The deployed version stays as it is until you deploy."
      footer={<DiscardChanges {...props} />}
    >
      {deployed && changed.length > 0 ? (
        <Differences
          label="Pending changes"
          fields={changed}
          columns={[
            { title: "Deployed", values: deployed },
            { title: "Draft", values: draft },
          ]}
        />
      ) : (
        <p className="border-t px-5 py-3 text-[13px]">
          The draft differs from the deployed version.
        </p>
      )}
      {api.deployBlockers.length > 0 && <Blockers {...props} />}
    </Box>
  );
}

function Draft(props: Props) {
  const { api, outdated } = props;
  if (api.deployed) {
    // A deployed API without pending changes can still fail the checks.
    return !api.pendingChanges && api.deployBlockers.length > 0 ? (
      <Box title="Deploy checks">
        <Blockers {...props} />
      </Box>
    ) : null;
  }
  const complete = api.deployBlockers.length === 0;
  return (
    <Box
      title={api.status ? "Draft" : "Draft, not exposed"}
      description={
        complete
          ? outdated
            ? "Nothing was missing at the last read."
            : "Nothing is missing: it can be deployed."
          : "It cannot be deployed yet."
      }
    >
      {!complete && <Blockers {...props} />}
    </Box>
  );
}

function Hop({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0 border-t px-5 py-4 md:border-l md:first:border-l-0">
      <dt className="text-[13px] text-muted-foreground">{label}</dt>
      <dd className="mt-1 break-words">{children}</dd>
    </div>
  );
}

const mono = "block font-mono text-[13px] break-all";
const note = "block text-[13px] text-muted-foreground";

/** Address, protection and backend, of what is deployed or else drafted. */
function Route({ api, outdated, gateways }: Props) {
  const spec = (api.deployed && api.deployedSpec) || api.draft;
  const { address, backend, protection, rateLimit } = spec;
  const gateway = gatewayKey(address?.gateway);
  const offered = gateways && capabilitiesFor(gateways, gateway);
  const limits = rateLimit || (offered && offered.rateLimitUnits.length > 0);
  const external = backend?.type === "external";
  const target = external ? backend?.external : backend?.service;
  const host =
    backend?.type === "external"
      ? backend.external?.host
      : backend?.service?.name &&
        [backend.service.name, backend.service.namespace]
          .filter(Boolean)
          .join(".");
  return (
    <Box
      title="Route"
      description={
        api.deployed
          ? "As of the deployed version."
          : "As it would be after a deploy."
      }
      footer={
        <span className="mr-auto">
          {gateway ? `Gateway ${gateway}` : "No Gateway chosen"}
        </span>
      }
    >
      <dl className="grid md:grid-cols-3">
        <Hop label="Address">
          <span className={mono}>{formatAddress(address) ?? "Not set"}</span>
          {api.url && (
            <span className={note}>
              {outdated
                ? "Address to call at the last read"
                : "Address to call"}
              <span className="block font-mono break-all">{api.url}</span>
            </span>
          )}
        </Hop>
        <Hop label="Protection">
          <span className="block">
            {protection === "public" ? "Public" : "Protected"}
          </span>
          <span className={note}>
            {protection === "public"
              ? "Answers without a key."
              : "Only Consumers with an Access."}
          </span>
          {limits && (
            <span className={note}>
              {rateLimit
                ? `${rateLimit.requests} requests per ${rateLimit.unit}`
                : "No rate limit"}
              {rateLimit && offered?.rateLimitPerReplica && (
                <span className="block">Counted by each proxy replica.</span>
              )}
            </span>
          )}
        </Hop>
        <Hop label={external ? "External backend" : "Backend"}>
          <span className={mono}>
            {host
              ? `${host}${target?.port ? `:${target.port}` : ""}`
              : "Not set"}
          </span>
          {external && backend?.external && (
            <span className={note}>
              {backend.external.tls === false ? "Without TLS" : "With TLS"}
              <span className="block">
                No credentials are sent. Varco does not check that the host
                answers.
              </span>
            </span>
          )}
          {spec.rewritePrefix && (
            <span className={note}>
              Prefix rewritten to {spec.rewritePrefix}
            </span>
          )}
          {spec.timeoutSeconds && (
            <span className={note}>Timeout {spec.timeoutSeconds} s</span>
          )}
        </Hop>
      </dl>
    </Box>
  );
}

function Callers({ api }: Props) {
  const protection = ((api.deployed && api.deployedSpec) || api.draft)
    .protection;
  const row = "border-t px-5 py-3 text-[13px]";
  return (
    <Box
      title="Who can call it"
      footer={
        <>
          <Link to={{ search: "?tab=access" }} className={cn(link, "py-1")}>
            Accesses
          </Link>
          <Link to="/consumers" className={cn(link, "py-1")}>
            Consumers
          </Link>
        </>
      }
    >
      {protection === "public" ? (
        <p className={row}>Anyone, without a key.</p>
      ) : api.access.length === 0 ? (
        <p className={row}>No Consumer has an Access.</p>
      ) : (
        <ul aria-label="Consumers with an Access">
          {api.access.map((access) => (
            <li
              key={access.consumerName}
              className={cn(row, "flex flex-wrap justify-between gap-2")}
            >
              <span className="min-w-0 break-words">{access.consumerName}</span>
              <span className="text-muted-foreground">
                {access.keys.length === 1
                  ? "1 key"
                  : `${access.keys.length} keys`}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Box>
  );
}

export function Overview(props: Props) {
  return (
    <>
      <Unsaved {...props} />
      <Status {...props} />
      <Pending {...props} />
      <Draft {...props} />
      <Warnings {...props} />
      <Route {...props} />
      <Callers {...props} />
    </>
  );
}
