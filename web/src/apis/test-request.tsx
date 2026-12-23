// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import {
  useEffect,
  useId,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { useMutation } from "@tanstack/react-query";
import { PlusIcon, XIcon } from "lucide-react";

import { api as client, ApiError, body, type Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { inTime } from "@/api/queries";
import { forgetKey, handedKey } from "@/apis/handed-key";
import { formatAddress } from "@/apis/list";
import { writeFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { EmptyState } from "@/components/page";
import { StatusMark, type StatusKind } from "@/components/status-mark";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/session/action-button";
import { useCan } from "@/session/permissions";

type Api = Schemas["Api"];
type Method = Schemas["TestMethod"];
type Result = Schemas["TestResult"];

const methods: Method[] = [
  "GET",
  "HEAD",
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
  "OPTIONS",
];
const changesData = (method: Method) =>
  !["GET", "HEAD", "OPTIONS"].includes(method);
const hasBody = (method: Method) => !["GET", "HEAD"].includes(method);

/** The server gives up on the Gateway after 30 seconds, and then answers. */
const answerWithin = 40_000;
const testSeconds = 30;

interface Row {
  id: number;
  name: string;
  value: string;
}

/** What the server said about each field, and the rest in a sentence. */
function refusalOf(error: Error | null, sent: Row[]) {
  const fields: Record<string, string> = {};
  if (!error) {
    return { fields, message: undefined };
  }
  const problem = error instanceof ApiError ? error.problem : undefined;
  for (const { field, message } of problem?.errors ?? []) {
    const header = /^headers\.(\d+)\.(name|value)$/.exec(field);
    const row = header && sent[Number(header[1])];
    fields[row ? `${row.id}.${header[2]}` : field] = message;
  }
  if (!problem) {
    return {
      fields,
      message: `${explain(error)} It is not known whether the request reached the Backend.`,
    };
  }
  return {
    fields,
    message:
      Object.keys(fields).length > 0
        ? "Correct the fields marked above. Nothing was sent."
        : problem.code === "testInProgress"
          ? "Another test request of yours is still waiting for its answer."
          : writeFailure(error),
  };
}

function Field({
  id,
  label,
  help,
  error,
  children,
}: {
  id: string;
  label: string;
  help?: ReactNode;
  error?: string | undefined;
  children: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium">
        {label}
      </label>
      {children}
      {error && (
        <p
          id={`${id}-error`}
          role="alert"
          className="text-[13px] text-destructive"
        >
          {error}
        </p>
      )}
      {help && (
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          {help}
        </p>
      )}
    </div>
  );
}

/** What ties an input to its error and its help. */
const described = (id: string, error?: string, help = false) => ({
  id,
  "aria-invalid": error ? (true as const) : undefined,
  "aria-describedby":
    [error && `${id}-error`, help && `${id}-help`].filter(Boolean).join(" ") ||
    undefined,
});

const plain = {
  autoComplete: "off",
  autoCapitalize: "none",
  spellCheck: false,
} as const;

const failures: Record<NonNullable<Result["failure"]>["kind"], string> = {
  connection: "Nothing answered: the Gateway was not reached",
  tls: "Nothing answered: the TLS connection failed",
  certificate: "Nothing was sent: the certificate of the host is not good",
  timeout: `Nothing answered in ${testSeconds} seconds`,
};

/** Indented when it is whole JSON, and as it came otherwise. */
function readable({ body: text = "", contentType, bodyCut }: Result) {
  if (bodyCut || !contentType?.includes("json")) {
    return text;
  }
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

const kindOf = (status: number): StatusKind =>
  status < 400 ? "ready" : status < 500 ? "waiting" : "error";

const block =
  "overflow-auto rounded-lg border bg-code px-4 py-3 font-mono text-[12.5px] leading-relaxed outline-none focus-visible:ring-2 focus-visible:ring-ring";

function Answer({ result }: { result: Result }) {
  const { status, durationMs, failure, answeredBy, backendPath, headers } =
    result;
  if (failure) {
    return (
      <Notice tone="error" title={failures[failure.kind]}>
        <p className="break-words">{failure.message}</p>
        <p className="font-mono text-[13px] break-all">{result.url}</p>
      </Notice>
    );
  }
  const redirect =
    status !== undefined &&
    status >= 300 &&
    status < 400 &&
    headers.some(({ name }) => name.toLowerCase() === "location");
  return (
    <>
      <div className="flex flex-col gap-1.5 border-t pt-4">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
          <StatusMark kind={kindOf(status ?? 0)}>Status {status}</StatusMark>
          <span className="text-[13px] text-text-3">{durationMs} ms</span>
        </div>
        {answeredBy && (
          <p>
            {answeredBy === "gateway"
              ? "The Gateway refused this."
              : "This did not come from the Gateway's own check."}
          </p>
        )}
        {redirect && <p>A redirect: it is shown, not followed.</p>}
        <p className="font-mono text-[13px] break-all">{result.url}</p>
        {backendPath && answeredBy !== "gateway" && (
          <p className="text-[13px] text-text-3">
            According to the configuration, the Backend receives{" "}
            <code className="break-all">{backendPath}</code>
          </p>
        )}
      </div>
      <div className="flex flex-col gap-2">
        <h3 className="text-base font-semibold">Body</h3>
        {result.body === undefined && result.bodySize ? (
          <p className="text-[13px] text-text-3">
            {result.contentType ?? "Content without a type"}, {result.bodySize}{" "}
            bytes: not text, so it is not shown.
          </p>
        ) : result.body ? (
          <>
            <pre
              tabIndex={0}
              aria-label="Body of the answer"
              className={`${block} max-h-[28rem] whitespace-pre-wrap wrap-anywhere`}
            >
              {readable(result)}
            </pre>
            {result.bodyCut && (
              <p className="text-[13px] text-warning">
                Cut here: only the first 256 KB are read.
              </p>
            )}
          </>
        ) : (
          <p className="text-[13px] text-text-3">The answer has no body.</p>
        )}
      </div>
      <div className="flex flex-col gap-2">
        <h3 className="text-base font-semibold">Headers</h3>
        <pre
          tabIndex={0}
          aria-label="Headers of the answer"
          className={`${block} max-h-72 whitespace-pre-wrap wrap-anywhere`}
        >
          {headers.map(({ name, value }) => `${name}: ${value}`).join("\n")}
        </pre>
      </div>
    </>
  );
}

function TestForm({
  api,
  gateways,
}: {
  api: Api;
  gateways: Schemas["Gateway"][] | undefined;
}) {
  const id = useId();
  const allowed = useCan("apis.test");
  const spec = api.deployedSpec!;
  const [previous, setPrevious] = useState(false);
  const [method, setMethod] = useState<Method>("GET");
  const [path, setPath] = useState("");
  const [query, setQuery] = useState("");
  // The value of a Key is here and nowhere else: it goes with the page.
  const [handed] = useState(() => handedKey(api.name));
  const [key, setKey] = useState(handed);
  const [rows, setRows] = useState<Row[]>([]);
  const [nextRow, setNextRow] = useState(1);
  const [text, setText] = useState("");
  useEffect(forgetKey, []);

  const isProtected = spec.protection === "protected";
  const before = previous ? api.previousAddress : undefined;
  const address = before ?? spec.address;
  const headers = rows.filter(({ name, value }) => name.trim() || value);
  // Nothing of the request is in the variables: the cache would keep them.
  const send = useMutation({
    gcTime: 0,
    mutationFn: () =>
      inTime(
        new AbortController().signal,
        async (signal) =>
          body(
            await client.POST("/apis/{apiName}/test-request", {
              params: { path: { apiName: api.name } },
              body: {
                method,
                ...(before && { previousAddress: true }),
                ...(path && { path }),
                ...(query && { query: query.replace(/^\?/, "") }),
                ...(headers.length > 0 && {
                  headers: headers.map(({ name, value }) => ({
                    name: name.trim(),
                    value,
                  })),
                }),
                ...(hasBody(method) && text && { body: text }),
                ...(isProtected && key && { key: key.trim() }),
              },
              signal,
            }),
          ),
        answerWithin,
      ),
  });
  const { fields, message } = refusalOf(send.error, headers);

  const http = gateways
    ?.find(
      ({ namespace, name }) =>
        namespace === address?.gateway?.namespace &&
        name === address?.gateway?.name,
    )
    ?.hosts.some(
      (host) => host.name === address?.host && host.protocol === "HTTP",
    );

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!send.isPending) {
      send.mutate();
    }
  }

  const change = (row: number, patch: Partial<Row>) =>
    setRows((all) =>
      all.map((item) => (item.id === row ? { ...item, ...patch } : item)),
    );

  return (
    <>
      <form
        noValidate
        aria-label="Test request"
        className="flex flex-col gap-5"
        onSubmit={submit}
      >
        {api.pendingChanges && (
          <Notice tone="info">
            <p>
              Changes that are not deployed yet are not part of the test: it
              goes to the active configuration.
            </p>
          </Notice>
        )}
        {(spec.timeoutSeconds ?? 0) > testSeconds && (
          <Notice tone="info">
            <p>
              The timeout of this API is {spec.timeoutSeconds} s. A test request
              stops after {testSeconds} s, earlier than a real caller.
            </p>
          </Notice>
        )}
        {api.previousAddress && (
          <Field id={`${id}-address`} label="Address">
            <NativeSelect
              id={`${id}-address`}
              value={previous ? "previous" : "new"}
              onChange={(event) =>
                setPrevious(event.target.value === "previous")
              }
            >
              <option value="new">New: {formatAddress(spec.address)}</option>
              <option value="previous">
                Previous: {formatAddress(api.previousAddress)}
              </option>
            </NativeSelect>
          </Field>
        )}
        <div className="grid items-start gap-4 sm:grid-cols-[9rem_1fr]">
          <Field id={`${id}-method`} label="Method">
            <NativeSelect
              id={`${id}-method`}
              value={method}
              onChange={(event) => setMethod(event.target.value as Method)}
            >
              {methods.map((name) => (
                <option key={name}>{name}</option>
              ))}
            </NativeSelect>
          </Field>
          <Field
            id={`${id}-path`}
            label="Path"
            error={fields.path}
            help={
              <>
                Added after{" "}
                <code className="break-all">{formatAddress(address)}</code>
              </>
            }
          >
            <Input
              {...described(`${id}-path`, fields.path, true)}
              {...plain}
              value={path}
              placeholder="/items/1"
              onChange={(event) => setPath(event.target.value)}
            />
          </Field>
        </div>
        {changesData(method) && (
          <p
            role="status"
            className="rounded-lg border border-warning/50 bg-warning-soft px-4 py-3 text-[13px]"
          >
            This reaches the real Backend: {method} can change its data.
          </p>
        )}
        {isProtected && (
          <Field
            id={`${id}-key`}
            label="Key (optional)"
            error={fields.key}
            help={
              http && key
                ? "This host is served without HTTPS: the Key travels unencrypted. It is used once, and Varco does not keep it."
                : handed && key === handed
                  ? "The new Key. The Gateway may need a few seconds to accept it. It stays here until you leave this page."
                  : "Paste one you have. Without it you see how the Gateway refuses a call. Varco uses it once and does not keep it."
            }
          >
            <Input
              {...described(`${id}-key`, fields.key, true)}
              {...plain}
              type="password"
              data-1p-ignore
              data-lpignore="true"
              value={key}
              placeholder="vk_…"
              onChange={(event) => setKey(event.target.value)}
            />
          </Field>
        )}
        <Field
          id={`${id}-query`}
          label="Query (optional)"
          error={fields.query}
          help="As it is sent, with spaces and special characters already encoded."
        >
          <Input
            {...described(`${id}-query`, fields.query, true)}
            {...plain}
            value={query}
            placeholder="page=2&sort=name"
            onChange={(event) => setQuery(event.target.value)}
          />
        </Field>
        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className="pb-1.5 text-[13px] font-medium">
            Headers (optional)
          </legend>
          {rows.map((row, index) => {
            const nameError = fields[`${row.id}.name`];
            const valueError = fields[`${row.id}.value`];
            const error = nameError ?? valueError;
            const errorId = `${id}-header-${row.id}-error`;
            return (
              <div key={row.id} className="flex flex-col gap-1">
                <div className="flex gap-2">
                  <Input
                    {...plain}
                    aria-label={`Name of header ${index + 1}`}
                    aria-invalid={nameError ? true : undefined}
                    aria-describedby={error ? errorId : undefined}
                    value={row.name}
                    placeholder="Content-Type"
                    onChange={(event) =>
                      change(row.id, { name: event.target.value })
                    }
                  />
                  <Input
                    {...plain}
                    aria-label={`Value of header ${index + 1}`}
                    aria-invalid={valueError ? true : undefined}
                    aria-describedby={error ? errorId : undefined}
                    value={row.value}
                    placeholder="application/json"
                    onChange={(event) =>
                      change(row.id, { value: event.target.value })
                    }
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={`Remove header ${index + 1}`}
                    onClick={() =>
                      setRows((all) => all.filter(({ id }) => id !== row.id))
                    }
                  >
                    <XIcon aria-hidden />
                  </Button>
                </div>
                {error && (
                  <p
                    id={errorId}
                    role="alert"
                    className="text-[13px] text-destructive"
                  >
                    {error}
                  </p>
                )}
              </div>
            );
          })}
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="self-start"
            onClick={() => {
              setRows((all) => [...all, { id: nextRow, name: "", value: "" }]);
              setNextRow(nextRow + 1);
            }}
          >
            <PlusIcon aria-hidden />
            Add header
          </Button>
        </fieldset>
        {hasBody(method) && (
          <Field
            id={`${id}-body`}
            label="Body (optional)"
            error={fields.body}
            help="Text, 64 KB at most. Add a Content-Type header if the Backend needs one."
          >
            <Textarea
              {...described(`${id}-body`, fields.body, true)}
              value={text}
              spellCheck={false}
              className="min-h-32 font-mono md:text-[13px]"
              onChange={(event) => setText(event.target.value)}
            />
          </Field>
        )}
        {message && (
          <Notice
            tone="error"
            role="alert"
            title="The request was not completed"
          >
            <p>{message}</p>
          </Notice>
        )}
        <div className="flex flex-wrap items-center gap-4">
          <ActionButton
            action="apis.test"
            type="submit"
            disabled={send.isPending || api.status === "deleting"}
          >
            {send.isPending ? "Waiting for the answer…" : "Send"}
          </ActionButton>
          {allowed && (
            <p className="max-w-[60ch] text-[13px] text-text-3">
              The History keeps who sent it, the method and the status, and
              nothing else of the request.
            </p>
          )}
        </div>
      </form>
      <p role="status" className="sr-only">
        {send.data &&
          (send.data.failure
            ? failures[send.data.failure.kind]
            : `Answered with status ${send.data.status}.`)}
      </p>
      {send.data && (
        <Box title="Answer">
          <div
            className={`flex flex-col gap-6 ${send.isPending ? "opacity-50" : ""}`}
          >
            <Answer result={send.data} />
          </div>
        </Box>
      )}
    </>
  );
}

/** A request to the API through its Gateway, and what came back. */
export function TestView({
  api,
  gateways,
}: {
  api: Api;
  gateways: Schemas["Gateway"][] | undefined;
}) {
  return api.deployed && api.deployedSpec ? (
    <TestForm api={api} gateways={gateways} />
  ) : (
    <EmptyState title="Deploy the API first">
      A test request goes through the Gateway, which knows only what is
      deployed.
    </EmptyState>
  );
}
