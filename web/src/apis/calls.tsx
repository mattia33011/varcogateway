// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRightIcon } from "lucide-react";
import { cn } from "cn";

import { api as client, ApiError, body, type Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { recordedCallQuery, recordingQuery } from "@/api/queries";
import { block, kindOf, readable } from "@/apis/message";
import { writeFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { EmptyState } from "@/components/page";
import { StatusMark } from "@/components/status-mark";
import { Tag } from "@/components/tag";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { ActionButton } from "@/session/action-button";

type Recording = Schemas["Recording"];
type Call = Schemas["RecordedCall"];
type Message = Schemas["RecordedMessage"];

const clock = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
});
const exact = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});
const number = new Intl.NumberFormat("en");

/** Why a recording ended before its time, when nobody stopped it. */
const endings: Record<NonNullable<Recording["endedBecause"]>, string> = {
  notEncrypted:
    "What encrypts the copies was missing for a moment, so Varco stopped. The copies sent meanwhile may have travelled in clear inside the cluster.",
  notInPlace:
    "What makes the Gateway send the copies was removed or changed, or a policy of others took its place.",
  alone: "Varco was stopped while it was recording.",
};

const stalls =
  "While it is recorded, a large answer can stall for some seconds if the recorder hangs, and is cut if the timeout of the API is shorter. Varco then stops the recording.";

const lasted = (ms: number) =>
  ms < 10 ? `${ms.toFixed(1)} ms` : `${number.format(Math.round(ms))} ms`;

/** Headers and body of what was asked or answered. */
function MessageView({ title, message }: { title: string; message: Message }) {
  const { headers, bodySize, bodyCut } = message;
  const type = headers.find(({ name }) => name === "content-type")?.value;
  const subtle = "text-[13px] text-text-3";
  if (message.unseen) {
    return (
      <section aria-label={title} className="flex min-w-0 flex-col gap-2">
        <h3 className="text-base font-semibold">{title}</h3>
        <p className={subtle}>
          The Gateway refused the call before it copied this part: its headers
          and its body are not known.
        </p>
      </section>
    );
  }
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h3 className="text-base font-semibold">{title}</h3>
      {headers.length > 0 ? (
        <pre
          tabIndex={0}
          aria-label={`${title}, headers`}
          className={`${block} max-h-72 whitespace-pre-wrap wrap-anywhere`}
        >
          {headers.map(({ name, value }, index) => (
            <span key={index} className="block">
              {name}:{" "}
              {value ?? <span className="text-text-3">hidden by Varco</span>}
            </span>
          ))}
        </pre>
      ) : (
        <p className={subtle}>No headers.</p>
      )}
      {message.body ? (
        <>
          <pre
            tabIndex={0}
            aria-label={`${title}, body`}
            className={`${block} max-h-[28rem] whitespace-pre-wrap wrap-anywhere`}
          >
            {readable(message.body, type, bodyCut)}
          </pre>
          {bodyCut && (
            <p className="text-[13px] text-warning">
              Cut here: only the first 16 KB of {number.format(bodySize)} bytes
              are kept.
            </p>
          )}
        </>
      ) : (
        <p className={subtle}>
          {bodySize > 0
            ? `${type ?? "Content without a type"}, ${number.format(bodySize)} bytes: not text, so it is not shown.`
            : "No body."}
        </p>
      )}
    </section>
  );
}

function Detail({ apiName, call }: { apiName: string; call: Call }) {
  const { data, error, refetch } = useQuery(
    recordedCallQuery(apiName, call.id),
  );
  if (error) {
    return (
      <Notice tone="error" role="alert">
        <p>
          {error instanceof ApiError && error.status === 404
            ? "This call is no longer kept: newer ones took its place."
            : explain(error)}
        </p>
        <div>
          <Button variant="outline" size="sm" onClick={() => void refetch()}>
            Try again
          </Button>
        </div>
      </Notice>
    );
  }
  if (!data) {
    return (
      <div role="status">
        <span className="sr-only">Loading the call…</span>
        <Skeleton className="h-40 rounded-lg" />
      </div>
    );
  }
  return (
    <>
      {call.error && (
        <p className="text-[13px] text-pretty">
          The Gateway says: {call.error}
        </p>
      )}
      {call.backendPath && (
        <p className="text-[13px] text-text-3">
          The Backend received{" "}
          <code className="break-all">{call.backendPath}</code>
        </p>
      )}
      <div className="grid gap-6 xl:grid-cols-2">
        <MessageView title="Request" message={data.request} />
        <MessageView title="Response" message={data.response} />
      </div>
    </>
  );
}

function CallRow({
  apiName,
  call,
  open,
  onToggle,
}: {
  apiName: string;
  call: Call;
  open: boolean;
  onToggle: () => void;
}) {
  const id = useId();
  return (
    <li className="border-t">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={onToggle}
        className="flex w-full flex-wrap items-center gap-x-4 gap-y-1 py-2.5 text-left outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring"
      >
        <ChevronRightIcon
          aria-hidden
          className={cn("size-4 shrink-0 text-text-3", open && "rotate-90")}
        />
        <span className="w-20 shrink-0">
          {call.status ? (
            <StatusMark kind={kindOf(call.status)}>{call.status}</StatusMark>
          ) : (
            <StatusMark kind="error">None</StatusMark>
          )}
        </span>
        <span className="min-w-0 flex-1 basis-60 font-mono text-[13px] wrap-anywhere">
          <strong className="font-semibold">{call.method}</strong> {call.path}
        </span>
        <span className="text-[13px] text-text-3">
          {call.consumer && `${call.consumer} · `}
          {lasted(call.durationMs)} ·{" "}
          <time dateTime={call.time}>{exact.format(new Date(call.time))}</time>
        </span>
      </button>
      {open && (
        <div id={id} className="flex flex-col gap-4 pt-2 pb-6">
          <Detail apiName={apiName} call={call} />
        </div>
      )}
    </li>
  );
}

function CallList({
  apiName,
  recording,
}: {
  apiName: string;
  recording: Recording;
}) {
  const [opened, setOpened] = useState<number>();
  const { calls, total, state } = recording;
  if (calls.length === 0) {
    return (
      <p role="status" className="border-t py-6 text-text-3">
        {state === "recording"
          ? "Waiting for the first call. One shows here a second or two after it is made."
          : "No call came while it was recording."}
      </p>
    );
  }
  return (
    <>
      <ul aria-label="Calls">
        {calls.map((call) => (
          <CallRow
            key={call.id}
            apiName={apiName}
            call={call}
            open={opened === call.id}
            onToggle={() => setOpened(opened === call.id ? undefined : call.id)}
          />
        ))}
      </ul>
      {total > calls.length && (
        <p className="border-t pt-3 text-[13px] text-text-3">
          The last {calls.length} of {number.format(total)} calls.
        </p>
      )}
    </>
  );
}

/** The calls of an API, recorded only while somebody asks for it. */
export function Calls({ api }: { api: Schemas["Api"] }) {
  const queries = useQueryClient();
  const query = recordingQuery(api.name);
  const { data, error, refetch } = useQuery({
    ...query,
    // The server says when a call comes; this is for when it cannot.
    refetchInterval: ({ state }) =>
      state.data?.state === "recording" ? 5_000 : 30_000,
  });
  const reread = () => queries.invalidateQueries({ queryKey: query.queryKey });
  const start = useMutation({
    mutationFn: async () =>
      body(
        await client.POST("/apis/{apiName}/recording", {
          params: { path: { apiName: api.name } },
        }),
      ),
    onSuccess: (recording) => queries.setQueryData(query.queryKey, recording),
    onSettled: reread,
  });
  const stop = useMutation({
    mutationFn: async () =>
      body(
        await client.DELETE("/apis/{apiName}/recording", {
          params: { path: { apiName: api.name } },
        }),
      ),
    onSettled: reread,
  });

  if (!api.deployed && (!data || data.state === "none")) {
    return null;
  }
  const state = data?.state;
  const failure = start.error ?? stop.error;
  const recorded = state === "recording" || state === "ended";

  return (
    <Box
      title="Calls"
      description={
        state === "recording"
          ? `Recording for ${data?.startedBy ?? "somebody"}. It stops by itself at ${data?.endsAt ? clock.format(new Date(data.endsAt)) : "the end"}.`
          : state === "ended"
            ? "The recording is over. These calls stay in the memory of the recorder until the next one, or until it restarts."
            : "See each call with its status, headers and bodies."
      }
      aside={
        state === "recording" ? (
          <div className="flex items-center gap-3">
            <Tag tone="pending">Recording</Tag>
            <ActionButton
              action="apis.test"
              variant="outline"
              disabled={stop.isPending}
              onClick={() => {
                start.reset();
                stop.mutate();
              }}
            >
              {stop.isPending ? "Stopping…" : "Stop"}
            </ActionButton>
          </div>
        ) : state === "ended" && api.deployed ? (
          <ActionButton
            action="apis.test"
            variant="outline"
            disabled={start.isPending}
            onClick={() => {
              stop.reset();
              start.mutate();
            }}
          >
            {start.isPending ? "Starting…" : "Record again"}
          </ActionButton>
        ) : undefined
      }
    >
      {failure && (
        <div className="pb-4">
          <Notice
            tone="error"
            role="alert"
            title={
              start.error
                ? "The recording did not start"
                : "The recording was not stopped"
            }
          >
            <p>{writeFailure(failure)}</p>
          </Notice>
        </div>
      )}
      {error && (
        <div className="pb-4">
          <Notice tone="error" role="alert" title="The calls could not be read">
            <p>{explain(error)}</p>
            <div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void refetch()}
              >
                Try again
              </Button>
            </div>
          </Notice>
        </div>
      )}
      {data?.endedBecause && (
        <div className="pb-4">
          <Notice tone="warning" title="The recording ended before its time">
            <p>{endings[data.endedBecause]}</p>
          </Notice>
        </div>
      )}
      {data?.canStall && state === "ended" && api.deployed && (
        <p className="max-w-[70ch] pb-4 text-[13px] text-pretty text-text-3">
          {stalls}
        </p>
      )}
      {recorded && data ? (
        <CallList key={data.startedAt} apiName={api.name} recording={data} />
      ) : state === "none" ? (
        <div className="flex flex-col items-start gap-4 border-t pt-4">
          <p className="max-w-[70ch] text-sm text-pretty">
            For 15 minutes the Gateway sends Varco a copy of every call to this
            API. The last 200 are kept, in memory only. Keys, cookies and other
            secret headers are hidden, but the bodies are shown as they are:
            they may hold personal data.
          </p>
          {data?.canStall && (
            <p className="max-w-[70ch] text-sm text-pretty">{stalls}</p>
          )}
          <ActionButton
            action="apis.test"
            disabled={start.isPending}
            onClick={() => start.mutate()}
          >
            {start.isPending ? "Starting…" : "Record calls"}
          </ActionButton>
        </div>
      ) : state === "disabled" ? (
        <EmptyState title="Recording is off">
          Whoever installs Varco can turn it on with{" "}
          <code>recording.enabled</code> in the values of the chart.
        </EmptyState>
      ) : state === "unavailable" ? (
        <EmptyState title="The recorder does not answer">
          Nothing is recorded meanwhile, and the APIs work as usual. The calls
          show here again as soon as it answers.
        </EmptyState>
      ) : state === "unsupported" ? (
        <EmptyState title="This Gateway cannot record calls">
          Its implementation has no way to send a copy of them.
        </EmptyState>
      ) : (
        !error && (
          <div role="status">
            <span className="sr-only">Loading the calls…</span>
            <Skeleton className="h-24 rounded-lg" />
          </div>
        )
      )}
    </Box>
  );
}
