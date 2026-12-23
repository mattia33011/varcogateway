// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import { useId, useState } from "react";

import { ApiError, type Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { apiYamlQuery } from "@/api/queries";
import { Box, Notice } from "@/components/box";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

/** What changes the YAML of an API: a change of any of it reads it again. */
const versionOf = (api: Schemas["Api"]) =>
  JSON.stringify([
    api.draftRevision,
    api.deployed,
    api.status ?? null,
    api.access.map(({ consumerName, status }) => [consumerName, status]),
  ]);

type Copied = "done" | "failed" | undefined;

/**
 * The Api resource as the server serves it, read only. It is shown as it
 * comes: the panel adds nothing to it and takes nothing out.
 */
export function YamlView({ api }: { api: Schemas["Api"] }) {
  const query = useQuery({
    ...apiYamlQuery(api.name, versionOf(api)),
    placeholderData: keepPreviousData,
  });
  const [wrap, setWrap] = useState(false);
  const [copied, setCopied] = useState<Copied>();
  const wrapId = useId();
  const text = query.data;

  async function copy() {
    try {
      await navigator.clipboard.writeText(text ?? "");
      setCopied("done");
    } catch {
      setCopied("failed");
    }
  }

  const missing = query.error instanceof ApiError && query.error.status === 404;

  return (
    <Box
      title="The Api resource"
      description="As the cluster holds it, read only. It holds no key values. To change the API, use Edit."
      aside={
        <div className="flex flex-wrap items-center gap-3">
          <label
            htmlFor={wrapId}
            className="flex min-h-6 items-center gap-2 text-[13px]"
          >
            <input
              id={wrapId}
              type="checkbox"
              className="size-4 accent-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background focus-visible:outline-none"
              checked={wrap}
              onChange={(event) => setWrap(event.target.checked)}
            />
            Wrap lines
          </label>
          <span
            aria-live="polite"
            className={cn(
              "text-[13px]",
              copied === "failed"
                ? "text-destructive"
                : "text-muted-foreground",
            )}
          >
            {copied === "done" && "Copied."}
            {copied === "failed" && "Not copied: select the text and copy it."}
          </span>
          <Button
            variant="outline"
            size="sm"
            disabled={text === undefined}
            onClick={() => void copy()}
          >
            Copy YAML
          </Button>
        </div>
      }
    >
      <div className="overflow-hidden rounded-lg border">
        {text !== undefined ? (
          <>
            {query.isError && (
              <p role="status" className="px-5 pt-3 text-[13px] text-warning">
                {missing
                  ? "This API no longer exists. What follows was read before."
                  : `The YAML could not be read again: ${explain(query.error)} What is shown may be out of date.`}
              </p>
            )}
            <div
              role="region"
              aria-label="YAML of the Api resource"
              tabIndex={0}
              className={cn(
                "max-h-[32rem] bg-code px-5 py-4 focus-visible:ring-[3px] focus-visible:ring-ring focus-visible:outline-none",
                wrap ? "overflow-y-auto" : "overflow-auto",
              )}
            >
              <pre
                className={cn(
                  "font-mono text-[12.5px] leading-relaxed",
                  wrap ? "break-words whitespace-pre-wrap" : "whitespace-pre",
                )}
              >
                {text}
              </pre>
            </div>
          </>
        ) : query.isError ? (
          <div className="p-5">
            {missing ? (
              <Notice
                tone="error"
                role="alert"
                title="This API no longer exists"
              />
            ) : (
              <Notice
                tone="error"
                role="alert"
                title="The YAML could not be read"
              >
                <p>{explain(query.error)}</p>
                <div>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => void query.refetch()}
                  >
                    Try again
                  </Button>
                </div>
              </Notice>
            )}
          </div>
        ) : (
          <div role="status" className="p-5">
            <span className="sr-only">Loading the YAML…</span>
            <Skeleton className="h-40 rounded-lg" />
          </div>
        )}
      </div>
    </Box>
  );
}
