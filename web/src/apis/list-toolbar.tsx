// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";

import { filters, type Filter } from "@/apis/list";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function ListToolbar({
  search,
  filter,
  counts,
  onSearch,
  onFilter,
}: {
  search: string;
  filter: Filter;
  /** How many APIs each pill shows. */
  counts: Record<Filter, number>;
  onSearch: (search: string) => void;
  onFilter: (filter: Filter) => void;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <Input
        type="search"
        aria-label="Search APIs"
        placeholder="Search by name or address"
        value={search}
        onChange={(event) => onSearch(event.target.value)}
        className="max-w-xs min-w-48 flex-1 bg-card"
      />
      <div
        role="group"
        aria-label="Filter"
        className="flex max-w-full gap-2 overflow-x-auto p-1"
      >
        {filters.map(({ value, label }) => (
          <Button
            key={value}
            variant="outline"
            size="sm"
            aria-pressed={filter === value}
            onClick={() => onFilter(value)}
            className={cn(
              "h-9 shrink-0 rounded-full px-3.5 font-normal text-text-3",
              filter === value &&
                "border-foreground bg-foreground font-medium text-background hover:bg-foreground hover:text-background",
            )}
          >
            {label}{" "}
            <span className="ml-1.5 tabular-nums opacity-80">
              {counts[value]}
            </span>
          </Button>
        ))}
      </div>
    </div>
  );
}
