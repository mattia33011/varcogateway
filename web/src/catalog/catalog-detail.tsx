// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { meQuery } from "@/api/queries";
import { callExample } from "@/apis/call-example";
import { canCall, grantedTo, lookOf, sentenceOf } from "@/catalog/list";
import { RequestAccess } from "@/catalog/request-access";
import { YourAccess } from "@/catalog/your-access";
import { CodeBlock } from "@/components/code-block";
import {
  End,
  Gate,
  Stage,
  Wire,
  Wrapping,
  type GateKind,
  type WireKind,
} from "@/components/gate";
import { Page } from "@/components/page";
import { Tag } from "@/components/tag";

type Api = Schemas["CatalogApi"];

const wires: Record<GateKind, WireKind> = {
  ready: "open",
  public: "open",
  waiting: "off",
  error: "stopped",
  draft: "off",
};

/** An address, that wraps before its path. */
function partsOf(url: string) {
  const at = url.indexOf("/", url.indexOf("//") + 2);
  return at < 0 ? [url] : [url.slice(0, at), url.slice(at)];
}

function CatalogPath({ api }: { api: Api }) {
  const { data: me } = useQuery(meQuery);
  const { gate, word } = lookOf(api);
  const granted = grantedTo(api);
  return (
    <Stage>
      <div className="stage-path">
        <End
          label={
            granted.length > 1
              ? "Your applications"
              : granted.length === 1
                ? "Your application"
                : "You"
          }
          value={granted.length > 0 ? granted.join(", ") : me?.user}
        />
        <Wire kind={wires[gate]} />
        <span className="flex flex-col items-center gap-2">
          <Gate kind={gate} className="size-24 md:size-[132px]" />
          {word && (
            <span className="text-sm font-medium text-text-2">{word}</span>
          )}
        </span>
        <Wire kind={wires[gate]} />
        <End label="Address" value={<Wrapping parts={partsOf(api.url)} />}>
          <span className="text-sm text-text-3">
            {api.rateLimit
              ? `${api.rateLimit.requests} requests per ${api.rateLimit.unit}`
              : "No rate limit"}
          </span>
        </End>
      </div>
    </Stage>
  );
}

/** An API as a Developer sees it: how to call it, or how to ask for it. */
export function CatalogDetail({ api, above }: { api: Api; above: ReactNode }) {
  const open = api.protection === "public";
  return (
    <Page
      title={api.name}
      above={above}
      mark={api.environment && <Tag tone="neutral">{api.environment}</Tag>}
      description={sentenceOf(api)}
    >
      <CatalogPath api={api} />
      {canCall(api) && (
        <section className="flex flex-col gap-3">
          <h2 className="text-xl font-semibold tracking-[-0.015em]">Call it</h2>
          <CodeBlock
            label="Shell"
            text={
              open ? `curl "${api.url}"` : callExample(api.url, "$VARCO_KEY")
            }
          />
        </section>
      )}
      {!open && <YourAccess api={api} />}
      {!open && <RequestAccess key={api.name} api={api} />}
    </Page>
  );
}
