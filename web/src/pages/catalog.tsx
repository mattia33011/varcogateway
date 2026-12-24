// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useParams } from "react-router";

import type { Schemas } from "@/api/client";
import { CatalogDetail } from "@/catalog/catalog-detail";
import { briefOf, canCall, groupsOf, lookOf, selectApis } from "@/catalog/list";
import { useCatalog } from "@/catalog/use-catalog";
import { BackTo } from "@/components/back-to";
import {
  ListAndDetail,
  ListGroup,
  ListHome,
  ListMessage,
  ListOutdated,
  ListPending,
  ListRow,
  ListSearch,
  NoMatch,
} from "@/components/list-pane";
import { EmptyState, Page } from "@/components/page";
import { Tag } from "@/components/tag";
import { EnvironmentFilter } from "@/environments/environment-filter";
import { useChosenEnvironment } from "@/environments/use-environments";
import { useListSearch } from "@/hooks/use-list-search";

const nothing =
  "You see the APIs that are deployed and that your permissions name. When one is, it appears here.";

function Home({ apis }: { apis: Schemas["CatalogApi"][] }) {
  const callable = apis.filter(canCall).length;
  return apis.length === 0 ? (
    <ListHome title="No APIs to show yet.">
      <p className="-mt-5 max-w-[60ch] text-lg text-pretty text-text-2">
        {nothing}
      </p>
    </ListHome>
  ) : (
    <ListHome
      title={`You can call ${callable} of ${apis.length} ${apis.length === 1 ? "API" : "APIs"}.`}
    >
      <p className="-mt-5 max-w-[60ch] text-lg text-pretty text-text-2">
        Open one to see how to call it, or to ask for access. Once a request is
        approved, you create the Key yourself in My apps.
      </p>
    </ListHome>
  );
}

/** The APIs a Developer sees and, next to them, the one that is open. */
export function CatalogPage() {
  const { apiName } = useParams();
  const onList = apiName === undefined;
  const { apis, error, failed, outdated, refetch } = useCatalog();
  const [search, setSearch] = useListSearch(onList);
  const filter = useChosenEnvironment();
  const found =
    apis &&
    selectApis(
      apis.filter(({ environment }) => filter.shows(environment)),
      search,
    );
  const shown = apis?.find(({ name }) => name === apiName);

  const list =
    !apis || !found ? (
      <ListPending what="APIs" error={error} onRetry={refetch} />
    ) : (
      <>
        {outdated && (
          <ListOutdated error={failed ? error : null} onRetry={refetch} />
        )}
        {apis.length > 0 ? (
          <>
            <EnvironmentFilter filter={filter} />
            <ListSearch
              label="Find an API"
              value={search}
              onChange={setSearch}
            />
          </>
        ) : (
          <ListMessage role="status">
            <p>No APIs to show yet. {nothing}</p>
          </ListMessage>
        )}
        {groupsOf(found).map((group) => (
          <ListGroup key={group.title} title={group.title}>
            {group.apis.map((api) => (
              <ListRow
                key={api.name}
                to={`/apis/${api.name}`}
                current={api.name === apiName}
                name={api.name}
                {...lookOf(api)}
              >
                {briefOf(api)}
                {api.environment && !filter.chosen && (
                  <>
                    {" "}
                    <Tag tone="neutral">{api.environment}</Tag>
                  </>
                )}
              </ListRow>
            ))}
          </ListGroup>
        ))}
        {apis.length > 0 &&
          found.length === 0 &&
          (search ? (
            <NoMatch what="API" search={search} onClear={() => setSearch("")} />
          ) : (
            <ListMessage role="status">
              <p>No APIs in {filter.chosen} that you can see.</p>
            </ListMessage>
          ))}
      </>
    );

  return (
    <ListAndDetail
      title="APIs"
      label="List of APIs"
      onList={onList}
      list={list}
    >
      {onList ? (
        apis && <Home apis={apis} />
      ) : shown ? (
        <CatalogDetail
          key={shown.name}
          api={shown}
          above={<BackTo to="/apis">APIs</BackTo>}
        />
      ) : (
        <Page title={apiName} above={<BackTo to="/apis">APIs</BackTo>}>
          {apis && (
            <EmptyState title="This API is not among those you can see">
              <p>{nothing}</p>
            </EmptyState>
          )}
        </Page>
      )}
    </ListAndDetail>
  );
}
