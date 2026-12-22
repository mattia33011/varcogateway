// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";
import { Link } from "react-router";

import { tabs, type Tab } from "@/apis/tabs";

export function ApiTabs({ current }: { current: Tab }) {
  return (
    <nav aria-label="Sections of the API" className="mt-4 overflow-x-auto">
      <ul className="flex gap-1">
        {tabs.map(({ value, label }) => (
          <li key={value}>
            <Link
              to={{ search: value === "overview" ? "" : `?tab=${value}` }}
              aria-current={current === value ? "page" : undefined}
              className={cn(
                "block border-b-2 border-transparent px-3 py-2.5 whitespace-nowrap text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
                current === value && "border-primary text-foreground",
              )}
            >
              {label}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}
