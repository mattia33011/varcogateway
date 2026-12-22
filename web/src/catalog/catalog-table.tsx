// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { formatRateLimit } from "@/apis/list";
import { RequestAccess } from "@/catalog/request-access";
import { YourAccess } from "@/catalog/your-access";
import { ProtectionBadge } from "@/components/tag";
import { focusRing } from "@/components/ui/focus";

const head =
  "border-b px-4 py-3 text-left text-xs font-medium tracking-wider text-muted-foreground uppercase";
const cell =
  "border-b border-hairline px-4 py-3.5 align-top [tbody>tr:last-child_&]:border-b-0";

function Action({
  api,
  onSent,
}: {
  api: Schemas["CatalogApi"];
  onSent: (apiName: string, application: string) => void;
}) {
  if (api.protection === "public") {
    return (
      <span className="text-[13px] text-muted-foreground">
        Public: no Key needed
      </span>
    );
  }
  return (
    <div className="flex flex-col items-start gap-1.5">
      <RequestAccess api={api} onSent={onSent} />
      {!api.requestable && api.notRequestable && (
        <p className="max-w-56 text-xs text-warning">
          {api.notRequestable.message}
        </p>
      )}
    </div>
  );
}

export function CatalogTable({
  apis,
  onSent,
}: {
  apis: Schemas["CatalogApi"][];
  onSent: (apiName: string, application: string) => void;
}) {
  return (
    <div
      role="region"
      aria-label="APIs table"
      tabIndex={0}
      className={`overflow-x-auto rounded-xl border bg-card ${focusRing}`}
    >
      <table className="w-full min-w-[820px] border-separate border-spacing-0 text-sm">
        <caption className="sr-only">
          APIs you can see, and the state of your requests for each application
        </caption>
        <thead>
          <tr>
            <th scope="col" className={`${head} w-[28%]`}>
              API
            </th>
            <th scope="col" className={`${head} w-[12%]`}>
              Protection
            </th>
            <th scope="col" className={`${head} w-[12%]`}>
              Rate limit
            </th>
            <th scope="col" className={`${head} w-[24%]`}>
              Your access
            </th>
            <th scope="col" className={`${head} w-[24%]`}>
              Action
            </th>
          </tr>
        </thead>
        <tbody>
          {apis.map((api) => (
            <tr key={api.name} className="hover:bg-accent/40">
              <th scope="row" className={`${cell} text-left font-normal`}>
                <div className="font-mono font-semibold break-all">
                  {api.name}
                </div>
                <div className="font-mono text-xs break-all text-muted-foreground">
                  {api.url}
                </div>
              </th>
              <td className={cell}>
                <ProtectionBadge protection={api.protection} />
              </td>
              <td className={`${cell} whitespace-nowrap`}>
                {formatRateLimit(api.rateLimit) ?? (
                  <span className="text-[13px] text-muted-foreground">
                    No limit
                  </span>
                )}
              </td>
              <td className={cell}>
                <YourAccess api={api} />
              </td>
              <td className={cell}>
                <Action api={api} onSent={onSent} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
