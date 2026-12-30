// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type ReactNode } from "react";
import { cn } from "cn";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { examplePaths } from "@/apis/backend-path";
import { capabilitiesFor, findGateway } from "@/apis/capabilities";
import { useHeldBack } from "@/apis/held-back";
import { Differences } from "@/apis/differences";
import { AccessSection } from "@/apis/access";
import { AddressChangePanel } from "@/apis/address-change-panel";
import { callExample } from "@/apis/call-example";
import { DeployButton } from "@/apis/deploy-actions";
import { isStopped, shownSpec } from "@/apis/list";
import { ApiPath } from "@/apis/path";
import { ReasonDetails, ReasonList } from "@/apis/reasons";
import { LimitNote, SharedNote } from "@/apis/rate-limit";
import { changedFields, gatewayKey, pathModes, toForm } from "@/apis/spec-form";
import type { Deploy } from "@/apis/use-deploy";
import type { DraftForm } from "@/apis/use-draft-form";
import { problemCode, writeFailure } from "@/apis/writes";
import { ApiError } from "@/api/client";
import { Box, Notice } from "@/components/box";
import { CodeBlock } from "@/components/code-block";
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
import { EnvironmentsBox } from "@/environments/environments-box";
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
          Review them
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
        className="overflow-hidden rounded-lg border border-danger-border bg-card [--row-x:1.25rem]"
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
  withdrawing: "Waiting for the cluster",
  deleting: "Waiting for the cluster",
};

const withoutReason: Partial<Record<Schemas["ApiStatus"], string>> = {
  waiting: "The cluster has not caught up yet. Nothing to do for now.",
  error: "The cluster gave no cause.",
};

const section = "text-xl font-semibold tracking-[-0.015em]";

/** The way back for an API whose route was taken away: two steps, in order. */
function OpenAgain({ api, form, deploy }: Props) {
  return (
    <section aria-labelledby="open-again" className="flex flex-col gap-4">
      <h2 id="open-again" className={section}>
        Open it again
      </h2>
      <ol className="flex flex-col">
        <li className="flex flex-col gap-2 border-t py-4">
          <strong className="font-semibold">1. Remove the cause</strong>
          <div className="max-w-[70ch] text-text-2">
            {api.reason && <ReasonDetails reason={api.reason} />}
          </div>
        </li>
        <li className="flex flex-wrap items-center justify-between gap-4 border-t py-4">
          <div className="flex min-w-0 flex-[1_1_300px] flex-col gap-1">
            <strong className="font-semibold">
              2. Deploy {api.name} again
            </strong>
            {api.pendingChanges && (
              <span className="text-text-2">
                This also deploys the saved changes listed below.
              </span>
            )}
          </div>
          <DeployButton api={api} form={form} deploy={deploy} />
        </li>
      </ol>
    </section>
  );
}

function Status(props: Props) {
  const { api, outdated } = props;
  const { status, reason } = api;
  if (!status || (status === "ready" && !reason)) {
    return null;
  }
  if (isStopped(api)) {
    return <OpenAgain {...props} />;
  }
  // The sentence of the page already says it.
  if (!reason && (status === "withdrawing" || status === "deleting")) {
    return null;
  }
  const title = statusTitles[status];
  return (
    <section aria-labelledby="cause" className="flex flex-col gap-2">
      <h2 id="cause" className={section}>
        {outdated ? `At the last read: ${title.toLowerCase()}` : title}
      </h2>
      <div className="max-w-[70ch] text-text-2">
        {reason ? (
          <ReasonDetails reason={reason} />
        ) : (
          <p>{withoutReason[status]}</p>
        )}
      </div>
    </section>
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
        <p className="border-t px-(--row-x,0px) py-3 text-[13px]">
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
      title={complete ? "Before you deploy" : "What prevents a deploy"}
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

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 max-w-[40ch] flex-col gap-0.5">
      <dt className="text-sm text-text-3">{label}</dt>
      <dd className="font-medium wrap-anywhere">{children}</dd>
    </div>
  );
}

const note = "block text-[13px] font-normal text-text-3";

/** What the path does not draw: who may pass, how often, and the rest. */
function Facts({ api, gateways }: Props) {
  const spec = shownSpec(api);
  const { address, backend, protection, rateLimit } = spec;
  const gateway = gatewayKey(address?.gateway);
  const offered = gateways && capabilitiesFor(gateways, gateway);
  const chosen = gateways && findGateway(gateways, gateway);
  const replicas = chosen?.replicas;
  const counting = chosen?.sharedLimitCounting;
  const paths = examplePaths(address?.pathPrefix ?? "/", spec.rewritePrefix);
  const limits = rateLimit || (offered && offered.rateLimitUnits.length > 0);
  return (
    <dl aria-label="Settings" className="flex flex-wrap gap-x-12 gap-y-4">
      <Fact label="At the gate">
        {protection === "public"
          ? "Public, no Key is asked for"
          : "A Key is required"}
      </Fact>
      {limits && (
        <Fact label="Limit">
          {rateLimit
            ? `${rateLimit.requests} requests per ${rateLimit.unit}`
            : "No rate limit"}
          {rateLimit && offered?.rateLimitShared && (
            <span className={note}>
              <SharedNote counting={counting}>
                <LimitNote limit={rateLimit} replicas={replicas} />
              </SharedNote>
            </span>
          )}
          {rateLimit && offered?.rateLimitPerReplica && (
            <span className={note}>
              <LimitNote limit={rateLimit} replicas={replicas} />
            </span>
          )}
        </Fact>
      )}
      {spec.cors && (
        <Fact label="From the browser">
          {spec.cors.allowedOrigins.includes("*")
            ? "Every web page"
            : spec.cors.allowedOrigins.join(", ")}
        </Fact>
      )}
      <Fact label="Gateway">{gateway || "None chosen"}</Fact>
      {backend?.type === "external" && backend.external && (
        <Fact label="To the Backend">
          {backend.external.tls === false ? "Without TLS" : "With TLS"}
          <span className={note}>
            No credentials are sent. Varco does not check external hosts: send a
            test request to try it.
          </span>
        </Fact>
      )}
      <Fact label="Path the Backend receives">
        {pathModes[toForm(spec).pathMode]}
        {address?.pathPrefix && (
          <span className={note}>
            {paths.sent} arrives as {paths.received}
          </span>
        )}
      </Fact>
      {spec.timeoutSeconds && (
        <Fact label="Timeout">{spec.timeoutSeconds} s</Fact>
      )}
    </dl>
  );
}

/** The command that calls the API, once there is something to call. */
function CallIt({ api, outdated }: Props) {
  if (!api.url || !api.deployed || isStopped(api)) {
    return null;
  }
  const open = shownSpec(api).protection === "public";
  return (
    <section aria-labelledby="call-it" className="flex flex-col gap-3">
      <h2 id="call-it" className={section}>
        Call it
      </h2>
      <CodeBlock
        label={outdated ? "Shell, address at the last read" : "Shell"}
        text={open ? `curl "${api.url}"` : callExample(api.url, "$VARCO_KEY")}
      />
      <Button asChild variant="outline" className="self-start">
        <Link to={{ search: "?tab=test" }}>Send a test request</Link>
      </Button>
    </section>
  );
}

export function Overview(props: Props) {
  const { api, outdated, gateways } = props;
  return (
    <>
      <Unsaved {...props} />
      <div className="flex flex-col gap-5">
        {api.previousAddress ? (
          <AddressChangePanel
            api={api}
            outdated={outdated}
            gateways={gateways}
            withCause={false}
          />
        ) : (
          <ApiPath api={api} outdated={outdated} />
        )}
        <Facts {...props} />
      </div>
      <Status {...props} />
      <Pending {...props} />
      <Draft {...props} />
      <Warnings {...props} />
      <EnvironmentsBox api={api} gateways={gateways} />
      <AccessSection api={api} />
      <CallIt {...props} />
    </>
  );
}
