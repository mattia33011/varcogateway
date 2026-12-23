// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useInfiniteQuery } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import { historyQuery, type HistoryFilter } from "@/api/queries";
import { trustedFor, whenSettled } from "@/apis/use-api-list";
import { useOlderThan } from "@/hooks/use-older-than";

/**
 * The history, kept fresh, and whether it still is. Every loaded page is read
 * again each `whenSettled`, in the background only; cursors never repeat or
 * skip an entry, so the pages stay in step.
 */
export function useHistory(filter: HistoryFilter) {
  const query = useInfiniteQuery({
    ...historyQuery(filter),
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: ({ state }) => (state.data ? whenSettled : false),
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, historyQuery(filter).queryKey);
  return {
    entries: query.data?.pages.flatMap((page) => page.items),
    hasMore: query.hasNextPage,
    loadingMore: query.isFetchNextPageError ? false : query.isFetchingNextPage,
    loadMore: () => void query.fetchNextPage(),
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refreshing: query.isFetching && !query.isFetchingNextPage,
    refetch,
  };
}
