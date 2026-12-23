// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";

import type { Schemas } from "@/api/client";
import {
  ListGroup,
  ListMessage,
  ListOutdated,
  ListPending,
  ListRow,
  ListSearch,
  NoMatch,
} from "@/components/list-pane";
import { Button } from "@/components/ui/button";
import { lookOf, selectRequests, splitRequests } from "@/requests/list";
import type { useRequests, Verb } from "@/requests/use-requests";

type Item = Schemas["AccessRequest"];

/** The requests: those to decide, the oldest first, and the answered on demand. */
export function RequestListContent({
  list,
  search,
  onSearch,
  current,
  applying,
}: {
  list: ReturnType<typeof useRequests>;
  search: string;
  onSearch: (search: string) => void;
  /** The request open next to the list. */
  current: string | undefined;
  applying: (item: Item) => Verb | undefined;
}) {
  const [asked, setAsked] = useState(false);
  const { items, undecidable, readAt, error, failed, outdated, refetch } = list;
  if (!items) {
    return <ListPending what="requests" error={error} onRetry={refetch} />;
  }
  const { waiting, answered } = splitRequests(selectRequests(items, search));
  const searching = search.trim() !== "";
  // A search looks among all of them, and the open one is always in sight.
  const open = asked || searching || answered.some(({ id }) => id === current);
  const row = (item: Item) => (
    <ListRow
      key={item.id}
      to={`/requests/${item.id}`}
      current={item.id === current}
      name={item.application}
      {...lookOf(item, applying(item), readAt)}
    >
      {item.requester.replace(/^oidc:/, "")}, for {item.apiName}
    </ListRow>
  );
  return (
    <>
      {outdated && (
        <ListOutdated error={failed ? error : null} onRetry={refetch} />
      )}
      {items.length > 0 && (
        <ListSearch
          label="Find by person, API or reason"
          value={search}
          onChange={onSearch}
        />
      )}
      {waiting.length > 0 && (
        <ListGroup title="Waiting for you, oldest first">
          {waiting.map(row)}
        </ListGroup>
      )}
      {waiting.length === 0 && !searching && (
        <ListMessage role="status">
          <p>
            {items.length === 0
              ? "No requests yet. When someone asks for access to an API you decide, the request appears here."
              : "No request is waiting for you."}
          </p>
        </ListMessage>
      )}
      {searching && waiting.length + answered.length === 0 && (
        <NoMatch what="request" search={search} onClear={() => onSearch("")} />
      )}
      {open && answered.length > 0 && (
        <ListGroup title="Answered">{answered.map(row)}</ListGroup>
      )}
      {!open && answered.length > 0 && (
        <Button
          variant="ghost"
          className="self-start px-3"
          onClick={() => setAsked(true)}
        >
          Show {answered.length} answered
        </Button>
      )}
      {undecidable > 0 && (
        <ListMessage role="status">
          <p>
            {undecidable === 1
              ? "1 request is for an API you cannot decide."
              : `${undecidable} requests are for APIs you cannot decide.`}{" "}
            <span className="text-text-3">
              You see nothing else about them: an approver of those APIs
              decides.
            </span>
          </p>
        </ListMessage>
      )}
    </>
  );
}
