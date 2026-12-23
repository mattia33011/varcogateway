// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { useParams } from "react-router";

import type { Schemas } from "@/api/client";
import { BackTo } from "@/components/back-to";
import { ListAndDetail, ListHome } from "@/components/list-pane";
import { EmptyState, Page } from "@/components/page";
import { useRestoreFocus } from "@/components/use-restore-focus";
import { useListSearch } from "@/hooks/use-list-search";
import { DecisionDialog, type Decision } from "@/requests/decision-dialog";
import { splitRequests } from "@/requests/list";
import { RequestDetail } from "@/requests/request-detail";
import { RequestListContent } from "@/requests/request-list";
import { useRequests, type Verb } from "@/requests/use-requests";

/** The requests to decide and, next to them, one at a time. */
export function RequestsPage() {
  const { requestId } = useParams();
  const onList = requestId === undefined;
  // The decisions this screen took and the controller has not applied yet.
  const [taken, setTaken] = useState<Record<string, Verb>>({});
  const [asked, setAsked] = useState<Decision>();
  // The request shown when the address names none. It stays the same while the
  // list changes: the question must not turn into another one under the hand.
  const [first, setFirst] = useState<string>();
  const focus = useRestoreFocus();
  const list = useRequests((id) => taken[id] !== undefined);
  const { items, readAt } = list;
  const [search, setSearch] = useListSearch(onList);

  const waiting = items ? splitRequests(items).waiting : [];
  if (first === undefined && waiting[0]) {
    setFirst(waiting[0].id);
  }
  const shown = items?.find(({ id }) => id === (requestId ?? first));

  /** The verb being applied, for a request that is still waiting for it. */
  const applying = (item: Schemas["AccessRequest"]) =>
    item.state === "pending" && !item.statusReason ? taken[item.id] : undefined;

  function detail() {
    if (shown) {
      return (
        <RequestDetail
          item={shown}
          now={readAt}
          applying={applying(shown)}
          embedded={onList}
          above={!onList && <BackTo to="/requests">Requests</BackTo>}
          next={waiting.find((item) => item.id !== shown.id && !applying(item))}
          onDecide={(request, verb, event) => {
            focus.remember(event);
            setAsked({ request, verb });
          }}
        />
      );
    }
    if (onList) {
      return (
        items && (
          <ListHome
            title={
              items.length === 0
                ? "No requests yet."
                : "Nothing is waiting for you."
            }
          >
            <p className="-mt-5 max-w-[60ch] text-lg text-pretty text-text-2">
              When someone asks for access to an API you decide, the request
              appears here.
            </p>
          </ListHome>
        )
      );
    }
    return (
      <Page title="Request" above={<BackTo to="/requests">Requests</BackTo>}>
        {items && (
          <EmptyState title="There is no request at this address">
            <p>It may be for an API you cannot decide, or no longer be kept.</p>
          </EmptyState>
        )}
      </Page>
    );
  }

  return (
    <>
      <ListAndDetail
        title="Requests"
        label="List of requests"
        onList={onList}
        list={
          <RequestListContent
            list={list}
            search={search}
            onSearch={setSearch}
            current={shown?.id}
            applying={applying}
          />
        }
      >
        {detail()}
      </ListAndDetail>
      <DecisionDialog
        decision={asked}
        onClose={() => setAsked(undefined)}
        onDecided={({ request, verb }) => {
          setTaken((current) => ({ ...current, [request.id]: verb }));
          setAsked(undefined);
        }}
        onCloseAutoFocus={focus.onCloseAutoFocus}
      />
    </>
  );
}
