// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Outlet, useParams } from "react-router";

import { ListAndDetail } from "@/components/list-pane";
import { ConsumerListContent, ConsumersHome } from "@/consumers/consumer-list";
import { CreateConsumer } from "@/consumers/create-consumer";
import { useConsumerList } from "@/consumers/use-consumers";
import { useListSearch } from "@/hooks/use-list-search";

/** The list of the Consumers and, next to it, the one that is open. */
export function ConsumersPage() {
  const { consumerName } = useParams();
  const onList = consumerName === undefined;
  const list = useConsumerList();
  const [search, setSearch] = useListSearch(onList);

  return (
    <ListAndDetail
      title="Consumers"
      label="List of Consumers"
      onList={onList}
      action={<CreateConsumer />}
      list={
        <ConsumerListContent
          list={list}
          search={search}
          onSearch={setSearch}
          current={consumerName}
        />
      }
    >
      {onList ? (
        list.consumers && (
          <ConsumersHome consumers={list.consumers} outdated={list.outdated} />
        )
      ) : (
        <Outlet />
      )}
    </ListAndDetail>
  );
}
