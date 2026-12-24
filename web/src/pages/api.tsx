// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ActivityIcon, EyeIcon, PencilIcon, SendIcon } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";

import { ApiError, type Schemas } from "@/api/client";
import { BackTo } from "@/components/back-to";
import { explain } from "@/api/explain";
import { gatewaysQuery, meQuery } from "@/api/queries";
import { AddressChangePanel } from "@/apis/address-change-panel";
import { Configuration } from "@/apis/configuration";
import { DeleteApi } from "@/apis/delete-api";
import { DeployButton } from "@/apis/deploy-actions";
import { forgetEdit } from "@/apis/kept-edits";
import { LeaveGuard } from "@/apis/leave-guard";
import { isStopped } from "@/apis/list";
import { DuplicateApi } from "@/apis/duplicate-api";
import { ApiNotices, DeployNotes } from "@/apis/notices";
import { Calls } from "@/apis/calls";
import { TestView } from "@/apis/test-request";
import { TrafficView } from "@/apis/traffic";
import { DeployFailure, Overview } from "@/apis/overview";
import { sentenceOf } from "@/apis/sentence";
import { useView } from "@/apis/view";
import { describeValue, fieldLabels, fields } from "@/apis/spec-form";
import { useApi } from "@/apis/use-api";
import { useDeploy } from "@/apis/use-deploy";
import { useDraftForm, type DraftForm } from "@/apis/use-draft-form";
import { useLeaveWhenGone } from "@/hooks/removed";
import { useWithdrawFlow } from "@/apis/use-withdraw-flow";
import { WithdrawButton, WithdrawDialog } from "@/apis/withdraw";
import { YamlView } from "@/apis/yaml-view";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Tag } from "@/components/tag";
import { Skeleton } from "@/components/ui/skeleton";
import { useCan } from "@/session/permissions";

const link = "text-primary underline-offset-4 hover:underline";

const isMissing = (error: Error | null) =>
  error instanceof ApiError && error.status === 404;

function Retry({ onRetry }: { onRetry: () => void }) {
  return (
    <Button
      variant="outline"
      size="sm"
      className="text-foreground"
      onClick={onRetry}
    >
      Try again
    </Button>
  );
}

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading…</span>
      <Skeleton className="h-24 rounded-lg" />
      <Skeleton className="h-48 rounded-lg" />
    </div>
  );
}

function Failure({
  title,
  error,
  onRetry,
}: {
  title: string;
  error: Error;
  onRetry: () => void;
}) {
  return (
    <div role="alert">
      <EmptyState title={title}>
        <p className="mb-4 break-words">{explain(error)}</p>
        <Retry onRetry={onRetry} />
      </EmptyState>
    </div>
  );
}

/** For edits with no API left to show them in: they can still be copied. */
function Orphaned({ form }: { form: DraftForm }) {
  const { edit } = form;
  if (!edit) {
    return null;
  }
  return (
    <Notice tone="warning" title="Your unsaved edits">
      <dl className="grid gap-x-4 gap-y-1 text-[13px] sm:grid-cols-[auto_1fr]">
        {fields
          .filter((field) => edit.values[field] !== edit.base[field])
          .map((field) => (
            <div key={field} className="contents">
              <dt className="text-muted-foreground">{fieldLabels[field]}</dt>
              <dd className="font-mono break-all">
                {describeValue(edit.values, field)}
              </dd>
            </div>
          ))}
      </dl>
      <div>
        <Button variant="outline" size="sm" onClick={form.undo}>
          Discard these edits
        </Button>
      </div>
    </Notice>
  );
}

function ApiScreen({ apiName, user }: { apiName: string; user: string }) {
  const view = useView();
  const canEdit = useCan("apis.update");
  // Reading is not enough: the calls hold what the callers sent.
  const canSeeCalls = useCan("apis.test");
  const { api, error, failed, outdated, refetch } = useApi(apiName);
  const gateways = useQuery({ ...gatewaysQuery, refetchInterval: 30_000 });
  const form = useDraftForm(apiName, api, user);
  const navigate = useNavigate();
  const deploy = useDeploy(apiName, () => {
    // The form does not say how the deploy goes: the page of the API does. Not
    // under the hands of somebody who is typing again.
    if (view === "configuration" && !form.edit) {
      void navigate({ search: "" });
      // The button that had the focus goes away with the form.
      document.querySelector<HTMLElement>("main h1")?.focus();
    }
  });
  const withdraw = useWithdrawFlow(apiName);
  // Edits that are not saved are not thrown away: they can still be copied.
  const leaving = useLeaveWhenGone(
    isMissing(error) && api !== undefined && !form.edit,
    "/apis",
    apiName,
  );
  const guard = (
    <LeaveGuard
      dirty={form.edit !== null}
      onDiscard={() => forgetEdit(apiName)}
    />
  );

  if (leaving) {
    return null;
  }
  if (!api || !form.values) {
    return (
      <Page title={apiName} above={<BackTo to="/apis">APIs</BackTo>}>
        {guard}
        {isMissing(error) ? (
          <>
            <EmptyState title="There is no API with this name">
              <Link to="/apis" className={link}>
                Back to APIs
              </Link>
            </EmptyState>
            <Orphaned form={form} />
          </>
        ) : error ? (
          <Failure
            title="The API could not be read"
            error={error}
            onRetry={refetch}
          />
        ) : (
          <Loading />
        )}
      </Page>
    );
  }

  function content(api: Schemas["Api"]) {
    switch (view) {
      case "overview":
        return (
          <Overview
            api={api}
            outdated={outdated}
            form={form}
            deploy={deploy}
            gateways={gateways.data}
          />
        );
      case "configuration":
        if (!gateways.data) {
          return gateways.error ? (
            <Failure
              title="The Gateways could not be read"
              error={gateways.error}
              onRetry={() => void gateways.refetch()}
            />
          ) : (
            <Loading />
          );
        }
        return (
          <Configuration
            api={api}
            form={form}
            deploy={deploy}
            values={form.values!}
            gateways={gateways.data}
          />
        );
      case "advanced":
        return <YamlView api={api} />;
      case "test":
        return <TestView api={api} gateways={gateways.data} />;
      case "traffic":
        return (
          <>
            {canSeeCalls && <Calls api={api} />}
            <TrafficView api={api} />
          </>
        );
    }
  }

  // Deploy is offered where there is something to deploy; for an API that was
  // stopped it is the second step of the way back, further down.
  const deployable =
    !api.deployed || api.pendingChanges || api.status === "error";
  const toDeploy = deployable && !isStopped(api);

  return (
    <Page
      title={api.name}
      above={<BackTo to="/apis">APIs</BackTo>}
      mark={api.environment && <Tag tone="neutral">{api.environment}</Tag>}
      description={
        view === "configuration"
          ? api.deployed
            ? "You are editing a draft. The live API stays as it is until you deploy."
            : "You are editing a draft. Nothing is exposed until you deploy."
          : view === "test"
            ? "Sent from Varco to the Gateway. This does not check your DNS or anything in front of the Gateway."
            : view === "traffic"
              ? "What this API is asked, and what it answers."
              : sentenceOf(api, outdated)
      }
      actions={
        view === "overview" ? (
          <div
            role="group"
            aria-label="Actions"
            className="flex flex-wrap gap-2"
          >
            {api.deployed && (
              <>
                <Button
                  asChild
                  variant="outline"
                  className="border-primary-border bg-primary-soft text-primary hover:bg-primary-soft hover:text-primary hover:underline"
                >
                  <Link to={{ search: "?tab=traffic" }}>
                    <ActivityIcon aria-hidden />
                    Traffic
                  </Link>
                </Button>
                <Button asChild variant="outline">
                  <Link to={{ search: "?tab=test" }}>
                    <SendIcon aria-hidden />
                    Test
                  </Link>
                </Button>
              </>
            )}
            <Button asChild variant="outline">
              <Link to={{ search: "?tab=configuration" }}>
                {canEdit ? <PencilIcon aria-hidden /> : <EyeIcon aria-hidden />}
                {canEdit ? "Edit" : "See the settings"}
              </Link>
            </Button>
            {toDeploy && <DeployButton api={api} form={form} deploy={deploy} />}
          </div>
        ) : (
          <Button asChild variant="outline">
            <Link to={{ search: "" }}>Close</Link>
          </Button>
        )
      }
    >
      {guard}
      {isMissing(error) ? (
        <Notice tone="error" role="alert" title="This API no longer exists">
          <p>
            What follows was read before it was removed.{" "}
            <Link to="/apis" className={`${link} underline`}>
              Back to APIs
            </Link>
          </p>
        </Notice>
      ) : (
        outdated && (
          <Notice tone="warning" role="status">
            <p>
              {failed && error
                ? `The API could not be read again: ${explain(error)} `
                : ""}
              What is shown may be out of date.
            </p>
            <div>
              <Retry onRetry={refetch} />
            </div>
          </Notice>
        )
      )}
      {form.restored && (
        <Notice tone="info" role="status" title="Unsaved edits restored">
          <p>
            They were typed in this tab before the page was loaded again, and
            are not saved yet.
          </p>
          <div>
            <Button variant="outline" size="sm" onClick={form.undo}>
              Undo edits
            </Button>
          </div>
        </Notice>
      )}
      <DeployFailure api={api} deploy={deploy} />
      <WithdrawDialog api={api} flow={withdraw} />
      {view === "overview" && <ApiNotices api={api} />}
      {(view === "overview" || view === "configuration") && deployable && (
        <DeployNotes api={api} />
      )}
      {view === "configuration" && (
        <AddressChangePanel
          api={api}
          outdated={outdated}
          gateways={gateways.data}
          withCause
        />
      )}
      {content(api)}
      {view === "overview" && (
        <footer className="flex flex-wrap items-center gap-1 border-t pt-4">
          <Button asChild variant="ghost" className="-ml-[18px]">
            <Link to={{ search: "?tab=advanced" }}>Show YAML</Link>
          </Button>
          <Button asChild variant="ghost">
            <Link to={`/history?resourceType=api&resourceName=${api.name}`}>
              History of this API
            </Link>
          </Button>
          <DuplicateApi api={api} unsaved={form.edit !== null} />
          <span aria-hidden className="flex-1" />
          {api.status && <WithdrawButton api={api} flow={withdraw} />}
          <DeleteApi api={api} />
        </footer>
      )}
    </Page>
  );
}

export function ApiPage() {
  const { apiName = "" } = useParams();
  // The session gate shows the page only once it knows who is signed in.
  const { data: me } = useQuery({ ...meQuery, staleTime: Infinity });
  // Mounted again for another API: edits and answers do not carry over.
  return me ? (
    <ApiScreen key={apiName} apiName={apiName} user={me.user} />
  ) : null;
}
