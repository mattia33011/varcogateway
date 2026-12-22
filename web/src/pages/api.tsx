// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";

import { ApiError, type Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { gatewaysQuery, meQuery } from "@/api/queries";
import { AccessTab } from "@/apis/access";
import { AddressChangePanel } from "@/apis/address-change-panel";
import { ApiStateLabel } from "@/apis/api-state";
import { Advanced } from "@/apis/advanced";
import { ApiTabs } from "@/apis/api-tabs";
import { Configuration } from "@/apis/configuration";
import { HeaderActions } from "@/apis/header-actions";
import { forgetEdit } from "@/apis/kept-edits";
import { LeaveGuard } from "@/apis/leave-guard";
import { formatAddress, stateOf } from "@/apis/list";
import { DeployFailure, Overview } from "@/apis/overview";
import { useTab } from "@/apis/tabs";
import { describeValue, fieldLabels, fields } from "@/apis/spec-form";
import { useApi } from "@/apis/use-api";
import { useDeploy } from "@/apis/use-deploy";
import { useDraftForm, type DraftForm } from "@/apis/use-draft-form";
import { useWithdrawFlow } from "@/apis/use-withdraw-flow";
import { WithdrawDialog } from "@/apis/withdraw";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { ProtectionBadge, Tag } from "@/components/tag";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

const link = "text-primary underline-offset-4 hover:underline";

const Back = () => (
  <nav
    aria-label="Breadcrumb"
    className="mb-1.5 text-[13px] text-muted-foreground"
  >
    {/* Tall enough to hit: 24 px at least. */}
    <Link
      to="/apis"
      className="inline-block py-1 underline-offset-4 hover:text-foreground hover:underline"
    >
      <span aria-hidden>← </span>APIs
    </Link>
  </nav>
);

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
  const tab = useTab();
  const { api, error, failed, outdated, refetch } = useApi(apiName);
  const gateways = useQuery({ ...gatewaysQuery, refetchInterval: 30_000 });
  const form = useDraftForm(apiName, api, user);
  const deploy = useDeploy(apiName);
  const withdraw = useWithdrawFlow(apiName);
  const guard = (
    <LeaveGuard
      dirty={form.edit !== null}
      onDiscard={() => forgetEdit(apiName)}
    />
  );

  if (!api || !form.values) {
    return (
      <Page title={apiName} above={<Back />}>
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

  const shown = (api.deployed && api.deployedSpec) || api.draft;

  function content(api: Schemas["Api"]) {
    switch (tab) {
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
            values={form.values!}
            gateways={gateways.data}
          />
        );
      case "access":
        return <AccessTab api={api} />;
      case "advanced":
        return <Advanced api={api} gone={isMissing(error)} />;
    }
  }

  return (
    <Page
      title={api.name}
      above={<Back />}
      badges={
        <div className="flex flex-wrap items-center gap-2">
          <ApiStateLabel state={stateOf(api)} outdated={outdated} pill />
          <ProtectionBadge protection={shown.protection} />
          {api.pendingChanges && <Tag tone="pending">Pending changes</Tag>}
        </div>
      }
      actions={
        <HeaderActions
          api={api}
          form={form}
          deploy={deploy}
          withdraw={withdraw}
        />
      }
      below={
        <>
          <p className="mt-1 font-mono text-[12.5px] break-all text-muted-foreground">
            {formatAddress(shown.address) ?? "No address yet"}
          </p>
          <ApiTabs current={tab} />
        </>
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
      {(tab === "overview" || tab === "configuration") && (
        <AddressChangePanel
          api={api}
          outdated={outdated}
          gateways={gateways.data}
          withCause={tab !== "overview"}
        />
      )}
      {content(api)}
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
