// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { lookOf, needsYou, selectApis } from "@/apis/list";
import { HostCertificates } from "@/apis/notices";
import type { useApiList } from "@/apis/use-api-list";
import { Wrapping } from "@/components/gate";
import { Removed } from "@/components/removed";
import {
  ListGroup,
  ListMessage,
  ListOutdated,
  ListPending,
  ListRow,
  ListSearch,
  NoMatch,
} from "@/components/list-pane";

import { Tag } from "@/components/tag";
import { EnvironmentFilter } from "@/environments/environment-filter";
import { useChosenEnvironment } from "@/environments/use-environments";

type Api = Schemas["ApiSummary"];

/** What to know about an API besides its address. */
function remarks(api: Api) {
  return [
    api.warnings.some(({ code }) => code === "addressConflict") &&
      "already in use",
    api.protection === "public" && "no Key needed",
    api.pendingChanges && "changes to deploy",
  ]
    .filter(Boolean)
    .map((remark) => `, ${remark}`)
    .join("");
}

/** The address, without the host when every API has the same one. */
function Address({ api, oneHost }: { api: Api; oneHost: boolean }) {
  const { host, pathPrefix } = api.address ?? {};
  if (!host && !pathPrefix) {
    return "No address yet";
  }
  return oneHost && pathPrefix ? (
    pathPrefix
  ) : (
    <Wrapping parts={[host || "…", pathPrefix || "/…"]} />
  );
}

/** The APIs, always at hand: first what needs a person, then the rest. */
export function ApiListContent({
  list,
  search,
  onSearch,
  current,
}: {
  list: ReturnType<typeof useApiList>;
  search: string;
  onSearch: (search: string) => void;
  /** The API open next to the list. */
  current: string | undefined;
}) {
  const filter = useChosenEnvironment();
  const { apis, error, failed, outdated, refetch } = list;
  if (!apis) {
    return <ListPending what="APIs" error={error} onRetry={refetch} />;
  }
  const inPlace = apis.filter(({ environment }) => filter.shows(environment));
  const oneHost =
    new Set(inPlace.flatMap(({ address }) => address?.host ?? [])).size < 2;
  const found = selectApis(inPlace, search, outdated);
  const groups = [
    { title: "Needs you", apis: found.filter(needsYou) },
    {
      title: "Running, and drafts",
      apis: found.filter((api) => !needsYou(api)),
    },
  ];
  return (
    <>
      <Removed what="API" present={apis} />
      {outdated && (
        <ListOutdated error={failed ? error : null} onRetry={refetch} />
      )}
      <HostCertificates apis={apis} />
      {apis.length > 0 && (
        <>
          <EnvironmentFilter filter={filter} />
          <ListSearch label="Find an API" value={search} onChange={onSearch} />
        </>
      )}
      {groups.map(
        (group) =>
          group.apis.length > 0 && (
            <ListGroup key={group.title} title={group.title}>
              {group.apis.map((api) => (
                <ListRow
                  key={api.name}
                  to={`/apis/${api.name}`}
                  current={api.name === current}
                  name={api.name}
                  {...lookOf(api, outdated)}
                >
                  <Address api={api} oneHost={oneHost} />
                  {remarks(api)}
                  {api.environment && !filter.chosen && (
                    <>
                      {" "}
                      <Tag tone="neutral">{api.environment}</Tag>
                    </>
                  )}
                  {api.status === "ready" && !outdated && api.backendDown && (
                    <>
                      {" "}
                      <Tag tone="caution">No ready endpoints</Tag>
                    </>
                  )}
                </ListRow>
              ))}
            </ListGroup>
          ),
      )}
      {apis.length === 0 ? (
        <ListMessage role="status">
          <p>
            {outdated ? "No APIs at the last read." : "No APIs yet."} A draft
            only needs a name. It exposes nothing until you deploy it.
          </p>
        </ListMessage>
      ) : (
        found.length === 0 &&
        (!search && filter.chosen ? (
          <ListMessage role="status">
            <p>No APIs in {filter.chosen} yet.</p>
          </ListMessage>
        ) : (
          <NoMatch what="API" search={search} onClear={() => onSearch("")} />
        ))
      )}
    </>
  );
}
