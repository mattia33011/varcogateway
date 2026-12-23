// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Outlet, useParams } from "react-router";

import { CreateApi } from "@/apis/create-api";
import { ApisHome } from "@/apis/home";
import { ApiListContent } from "@/apis/list-pane";
import { useApiList } from "@/apis/use-api-list";
import { ListAndDetail } from "@/components/list-pane";
import { useListSearch } from "@/hooks/use-list-search";

/** The list of the APIs and, next to it, the one that is open. */
export function ApisPage() {
  const { apiName } = useParams();
  const onList = apiName === undefined;
  const list = useApiList();
  const [search, setSearch] = useListSearch(onList);

  return (
    <ListAndDetail
      title="APIs"
      label="List of APIs"
      onList={onList}
      action={<CreateApi />}
      list={
        <ApiListContent
          list={list}
          search={search}
          onSearch={setSearch}
          current={apiName}
        />
      }
    >
      {onList ? (
        list.apis && <ApisHome apis={list.apis} outdated={list.outdated} />
      ) : (
        <Outlet />
      )}
    </ListAndDetail>
  );
}
