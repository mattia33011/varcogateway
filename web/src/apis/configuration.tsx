// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import { useLocation } from "react-router";

import { ApiError, type Schemas } from "@/api/client";
import { backendServicesQuery } from "@/api/queries";
import { examplePaths } from "@/apis/backend-path";
import { capabilitiesFor, findGateway } from "@/apis/capabilities";
import { Conflict } from "@/apis/conflict";
import { DeployButton } from "@/apis/deploy-actions";
import { formatAddress, formatBackend } from "@/apis/list";
import { ReasonDetails, ReasonList } from "@/apis/reasons";
import {
  changedFields,
  describeValue,
  fieldLabels,
  fieldOfPath,
  fields,
  gatewayKey,
  pathModes,
  toForm,
  toSpec,
  validate,
  type Field,
  type FieldErrors,
  type FormValues,
} from "@/apis/spec-form";
import { LimitInTotal, SharedNote } from "@/apis/rate-limit";
import type { Deploy } from "@/apis/use-deploy";
import type { DraftForm } from "@/apis/use-draft-form";
import { problemCode, writeFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { Example } from "@/components/example";
import { Breakable, End, Gate, Stage, Wire } from "@/components/gate";
import { Tag } from "@/components/tag";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { ActionButton } from "@/session/action-button";
import { useCan } from "@/session/permissions";

/** What the backend said about the fields of the draft it refused. */
function refusals(form: DraftForm) {
  const { error, variables } = form.save;
  const byField: FieldErrors = {};
  const others: string[] = [];
  const problem = error instanceof ApiError ? error.problem : undefined;
  for (const item of problem?.errors ?? []) {
    const field = variables && fieldOfPath(item.field, variables.values);
    if (field) {
      byField[field] = item.message;
    } else {
      others.push(`${item.field}: ${item.message}`);
    }
  }
  return { byField, others };
}

interface Control {
  id: string;
  name: Field;
  value: string;
  disabled: boolean;
  "aria-invalid": true | undefined;
  "aria-describedby": string | undefined;
  onBlur: () => void;
}

/** What every field of the form needs. */
interface Fields {
  values: FormValues;
  deployed: FormValues | undefined;
  errors: FieldErrors;
  disabled: boolean;
  prefix: string;
  change: (patch: Partial<FormValues>) => void;
  touch: (field: Field) => void;
}

function Labelled({
  form,
  name,
  help,
  example,
  label = fieldLabels[name],
  children,
}: {
  form: Fields;
  name: Field;
  help?: ReactNode;
  example?: string | undefined;
  label?: string;
  children: (control: Control) => ReactNode;
}) {
  const id = `${form.prefix}-${name}`;
  const error = form.errors[name];
  const active =
    form.deployed && changedFields(form.deployed, form.values).includes(name)
      ? describeValue(form.deployed, name)
      : undefined;
  const described = [
    (help || example) && `${id}-help`,
    error && `${id}-error`,
    active && `${id}-active`,
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium">
        {label}
      </label>
      {children({
        id,
        name,
        value: form.values[name],
        disabled: form.disabled,
        "aria-invalid": error ? true : undefined,
        "aria-describedby": described || undefined,
        onBlur: () => form.touch(name),
      })}
      {error && (
        <p
          id={`${id}-error`}
          role="alert"
          className="text-[13px] text-destructive"
        >
          {error}
        </p>
      )}
      {(help || example) && (
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          {help}
          {example && <Example>{example}</Example>}
        </p>
      )}
      {active && (
        <p id={`${id}-active`} className="text-xs break-all text-primary">
          Deployed: {active}
        </p>
      )}
    </div>
  );
}

function TextField({
  form,
  name,
  help,
  example,
  label,
  ...input
}: {
  form: Fields;
  name: Field;
  help?: ReactNode;
  example?: string;
  label?: string;
  list?: string;
  inputMode?: "numeric";
}) {
  return (
    <Labelled
      form={form}
      name={name}
      help={help}
      example={example}
      {...(label && { label })}
    >
      {(control) => (
        <Input
          {...control}
          {...input}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          onChange={(event) => form.change({ [name]: event.target.value })}
        />
      )}
    </Labelled>
  );
}

/** A choice among options. A value that is not among them stays visible. */
function Choice({
  form,
  name,
  options,
  stranger,
  empty,
  help,
  label,
  onChange,
}: {
  form: Fields;
  name: Field;
  options: { value: string; label: string }[];
  /** Added to a value that is not offered. */
  stranger?: string;
  /** The label of no value, when that can be chosen. */
  empty?: string;
  help?: ReactNode;
  label?: string;
  onChange?: (value: string) => void;
}) {
  const value = form.values[name];
  const unknown = value && !options.some((option) => option.value === value);
  return (
    <Labelled form={form} name={name} help={help} {...(label && { label })}>
      {(control) => (
        <NativeSelect
          {...control}
          onChange={(event) =>
            onChange
              ? onChange(event.target.value)
              : form.change({ [name]: event.target.value })
          }
        >
          {empty !== undefined && <option value="">{empty}</option>}
          {options.map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
          {unknown && (
            <option value={value}>
              {value} ({stranger})
            </option>
          )}
        </NativeSelect>
      )}
    </Labelled>
  );
}

const Grid = ({ children }: { children: ReactNode }) => (
  <div className="grid items-start gap-4 border-t px-(--row-x,0px) py-4 sm:grid-cols-2">
    {children}
  </div>
);

/** A setting that the chosen Gateway cannot honour, and the way out. */
function NotOffered({
  children,
  action,
}: {
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div
      role="note"
      className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-warning/50 bg-warning-soft px-4 py-3 text-[13px] sm:col-span-2"
    >
      <p className="min-w-0 text-pretty">{children}</p>
      {action}
    </div>
  );
}

type Gateways = Schemas["Gateway"][];

function Address({ form, gateways }: { form: Fields; gateways: Gateways }) {
  const { values } = form;
  const chosen = findGateway(gateways, values.gateway);
  const hosts = chosen?.hosts ?? [];
  const secure = hosts.find(
    (host) => host.name === values.host && host.protocol === "HTTPS",
  );

  function chooseGateway(gateway: string) {
    const allowed = findGateway(gateways, gateway)?.hosts ?? [];
    const kept = allowed.some((host) => host.name === values.host);
    const only = allowed.length === 1 ? allowed[0]!.name : "";
    form.change({
      gateway,
      host: !gateway || kept ? values.host : only,
    });
  }

  return (
    <>
      <Grid>
        <Choice
          form={form}
          name="gateway"
          empty="Choose a Gateway"
          stranger="not configured"
          onChange={chooseGateway}
          options={gateways.map((gateway) => ({
            value: gatewayKey(gateway),
            label: `${gatewayKey(gateway)}${gateway.environment ? `, ${gateway.environment}` : ""}${gateway.available ? "" : " (unavailable)"}`,
          }))}
        />
        <Choice
          form={form}
          name="host"
          empty={chosen ? "Choose a host" : "Choose a Gateway first"}
          stranger="not allowed here"
          options={hosts.map((host) => ({
            value: host.name,
            label: `${host.name} (${host.protocol})`,
          }))}
        />
        {secure && (
          <div
            data-testid="https-host"
            className="rounded-md border bg-muted/40 px-4 py-3 text-[13px] sm:col-span-2"
          >
            <p className="text-pretty">
              This host is served with HTTPS.
              {secure.certificateSecret && (
                <>
                  {" "}
                  Its certificate is in the Secret{" "}
                  <code className="font-mono">
                    {secure.certificateSecret}
                  </code>{" "}
                  of the namespace of Varco.
                </>
              )}{" "}
              Whoever runs Varco creates and renews it; Varco checks what the
              Gateway serves about once a minute, and every API of the host goes
              to Error if the certificate is expired, for another name or from
              an authority it does not trust.
            </p>
          </div>
        )}
        <TextField
          form={form}
          name="pathPrefix"
          example="/bookings"
          help="Starts with /. Requests to this path, and to everything below it, go to the Backend."
        />
        {gateways.length === 0 && (
          <NotOffered>No Gateway is configured in Varco.</NotOffered>
        )}
        {chosen && !chosen.available && (
          <div
            role="note"
            className="rounded-lg border border-warning/50 bg-warning-soft px-4 py-3 text-[13px] sm:col-span-2"
          >
            <p className="font-medium">This Gateway is not available.</p>
            {chosen.unavailableReason && (
              <ReasonDetails reason={chosen.unavailableReason} />
            )}
          </div>
        )}
      </Grid>
    </>
  );
}

function Suggestions({ id, values }: { id: string; values: string[] }) {
  return (
    <datalist id={id}>
      {[...new Set(values)].map((value) => (
        <option key={value} value={value} />
      ))}
    </datalist>
  );
}

function ServiceFields({ form }: { form: Fields }) {
  const services = useQuery({
    ...backendServicesQuery,
    refetchInterval: 30_000,
  });
  const items = services.data ?? [];
  const { serviceNamespace, serviceName } = form.values;
  const inNamespace = items.filter(
    (item) => !serviceNamespace || item.namespace === serviceNamespace,
  );
  const ports = inNamespace
    .filter((item) => item.name === serviceName)
    .flatMap((item) => item.ports.map(({ port }) => String(port)));
  const list = (name: string) => `${form.prefix}-${name}-suggestions`;
  return (
    <>
      <TextField
        form={form}
        name="serviceNamespace"
        example="shop"
        list={list("namespace")}
        help={
          services.isError && !services.data
            ? "Suggestions could not be read: type the names. Empty means the namespace of Varco."
            : "Empty means the namespace of Varco."
        }
      />
      <TextField
        form={form}
        name="serviceName"
        example="bookings"
        help="As kubectl get services shows it."
        list={list("name")}
      />
      <TextField
        form={form}
        name="servicePort"
        example="8080"
        help="The port of the Service, not that of the container."
        inputMode="numeric"
        list={list("port")}
      />
      <Suggestions
        id={list("namespace")}
        values={items.map((item) => item.namespace)}
      />
      <Suggestions
        id={list("name")}
        values={inNamespace.map((item) => item.name)}
      />
      <Suggestions id={list("port")} values={ports} />
    </>
  );
}

/**
 * What the Backend receives of the path. Each choice shows what becomes of the
 * same request, with the path prefix of this API.
 */
function PathToBackend({ form }: { form: Fields }) {
  const { values } = form;
  // Comes back when "replace" is chosen again; the form itself holds only what
  // is in use, so that the first choice is no edit any more.
  const [typed, setTyped] = useState("");
  const { address } = toSpec(values);
  const prefix = address?.pathPrefix ?? "/…";
  const replacement =
    (values.pathMode === "replace" ? values.rewritePrefix.trim() : typed) ||
    "/…";
  const received = (mode: FormValues["pathMode"]) =>
    examplePaths(
      prefix,
      { keep: undefined, remove: "/", replace: replacement }[mode],
    ).received;
  const id = `${form.prefix}-pathMode`;
  const error = form.errors.pathMode;
  const before = form.deployed;
  const active =
    before && changedFields(before, values).includes("pathMode")
      ? describeValue(before, "pathMode")
      : undefined;

  function choose(pathMode: FormValues["pathMode"]) {
    if (values.pathMode === "replace") {
      setTyped(values.rewritePrefix);
    }
    form.change({
      pathMode,
      rewritePrefix: pathMode === "replace" ? typed : "",
    });
  }

  return (
    <>
      <fieldset
        aria-describedby={`${id}-help`}
        className="flex min-w-0 flex-col gap-3 sm:col-span-2"
      >
        <legend className="pb-1.5 text-[13px] font-medium">
          {fieldLabels.pathMode}
        </legend>
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          When somebody calls{" "}
          <code className="text-foreground wrap-anywhere">
            {address?.host ?? "…"}
            {examplePaths(prefix, undefined).sent}
          </code>
          , the Backend receives:
        </p>
        <div className="grid gap-3 md:grid-cols-3">
          {pathChoices.map((mode) => (
            <label
              key={mode}
              className="flex min-w-0 cursor-pointer items-start gap-3 rounded-lg border border-input bg-field px-4 py-3 transition-colors hover:bg-accent has-checked:border-primary has-checked:bg-primary-soft has-focus-visible:ring-2 has-focus-visible:ring-ring has-disabled:pointer-events-none has-disabled:opacity-50"
            >
              <input
                type="radio"
                name="pathMode"
                value={mode}
                checked={values.pathMode === mode}
                disabled={form.disabled}
                aria-labelledby={`${id}-${mode}`}
                aria-describedby={`${id}-${mode}-received`}
                onChange={() => choose(mode)}
                className="mt-0.5 size-4 shrink-0 accent-primary outline-none"
              />
              <span className="flex min-w-0 flex-col gap-1">
                <span id={`${id}-${mode}`} className="text-sm font-medium">
                  {pathModes[mode]}
                </span>
                <code
                  id={`${id}-${mode}-received`}
                  className="text-[13px] wrap-anywhere text-text-3"
                >
                  {received(mode)}
                </code>
              </span>
            </label>
          ))}
        </div>
        {error && (
          <p role="alert" className="text-[13px] text-destructive">
            {error}
          </p>
        )}
        {active && (
          <p className="text-xs break-all text-primary">Deployed: {active}</p>
        )}
        {values.pathMode !== "keep" && (
          <p className="text-[13px] text-muted-foreground">
            Only the path of the request changes. Links, redirects and cookie
            paths that the application writes itself are not rewritten.
          </p>
        )}
      </fieldset>
      {values.pathMode === "replace" && (
        <div className="sm:col-span-2">
          <Labelled
            form={form}
            name="rewritePrefix"
            help={
              <>
                Takes the place of{" "}
                <code className="text-foreground wrap-anywhere">{prefix}</code>.
                What follows it stays the same. The first slash is already
                there.
              </>
            }
            example="v2"
          >
            {(control) => (
              <div className="flex items-center gap-2 font-mono text-sm">
                <span aria-hidden>/</span>
                <Input
                  {...control}
                  value={control.value.replace(/^\/+/, "")}
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  className="max-w-xs"
                  onChange={(event) => {
                    // Whoever types or pastes the slash too is right as well.
                    const rest = event.target.value.trim().replace(/^\/+/, "");
                    form.change({ rewritePrefix: rest && `/${rest}` });
                  }}
                />
                <span aria-hidden className="text-text-3">
                  /example
                </span>
              </div>
            )}
          </Labelled>
        </div>
      )}
    </>
  );
}

function Backend({
  form,
  offered,
}: {
  form: Fields;
  offered: Schemas["Capabilities"];
}) {
  const external = form.values.backendType === "external";
  return (
    <Grid>
      {(offered.externalBackends || external) && (
        <Choice
          form={form}
          name="backendType"
          options={[
            { value: "service", label: "Service in the cluster" },
            {
              value: "external",
              label: offered.externalBackends
                ? "External host"
                : "External host (not offered here)",
            },
          ]}
        />
      )}
      {external && !offered.externalBackends && (
        <NotOffered>
          This Gateway cannot reach external hosts. Choose a service in the
          cluster, or another Gateway.
        </NotOffered>
      )}
      {external ? (
        <>
          <TextField
            form={form}
            name="externalHost"
            example="partner.example.com"
            help="A host name or an IPv4 address, without scheme, path or port. Varco keeps no credentials for it and sends none: the host receives the request as the caller made it, with its own name as Host."
          />
          <TextField
            form={form}
            name="externalPort"
            help="443 for HTTPS, usually."
            inputMode="numeric"
          />
          <Choice
            form={form}
            name="externalTls"
            help="When on, the Gateway checks the certificate of the host against the system authorities."
            options={[
              { value: "true", label: "On" },
              { value: "false", label: "Off" },
            ]}
          />
        </>
      ) : (
        <ServiceFields form={form} />
      )}
      <PathToBackend form={form} />
      <TextField
        form={form}
        name="timeoutSeconds"
        inputMode="numeric"
        example="30"
        help="How long the Gateway waits for the answer. Empty: the Gateway decides."
      />
    </Grid>
  );
}

function RateLimit({
  form,
  offered,
  replicas,
  counting,
}: {
  form: Fields;
  offered: Schemas["Capabilities"];
  replicas: number | undefined;
  counting: boolean | undefined;
}) {
  const { limitRequests, limitUnit } = form.values;
  const units = offered.rateLimitUnits;
  if (units.length === 0) {
    // Nothing to offer, but a limit already in the draft has to be removable.
    return limitRequests ? (
      <NotOffered
        action={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={form.disabled}
            onClick={() => form.change({ limitRequests: "" })}
          >
            Remove the limit
          </Button>
        }
      >
        This Gateway has no rate limits, but the draft has one of{" "}
        {limitRequests} per {limitUnit}. It cannot be deployed with it.
      </NotOffered>
    ) : null;
  }
  return (
    <>
      <Labelled
        form={form}
        name="limitRequests"
        label="Rate limit, requests"
        example="100"
        help={`How many requests get through in each unit of time${offered.rateLimitPerReplica ? ", on each proxy replica" : ""}. Empty means no limit. It covers the whole API. Requests over the limit are refused with 429.`}
      >
        {(control) => (
          <Input
            {...control}
            inputMode="numeric"
            autoComplete="off"
            onChange={(event) => {
              const first = !limitRequests && !units.includes(limitUnit);
              form.change({
                limitRequests: event.target.value,
                ...(first && { limitUnit: units[0]! }),
              });
            }}
          />
        )}
      </Labelled>
      <Choice
        form={form}
        name="limitUnit"
        stranger="not offered here"
        options={units.map((unit) => ({ value: unit, label: `per ${unit}` }))}
      />
      {offered.rateLimitShared && (
        <p className="rounded-md bg-muted p-3 text-[13px] text-text-2 sm:col-span-2">
          <SharedNote counting={counting}>
            Until it does, each proxy replica counts on its own.
          </SharedNote>
        </p>
      )}
      {offered.rateLimitPerReplica && (
        <LimitInTotal
          requests={limitRequests}
          unit={limitUnit}
          replicas={replicas}
        />
      )}
    </>
  );
}

/** Which web pages may call the API from the browser. */
function Browsers({
  form,
  offered,
}: {
  form: Fields;
  offered: Schemas["Capabilities"];
}) {
  const { corsOrigins, protection } = form.values;
  if (!offered.cors) {
    return corsOrigins ? (
      <NotOffered
        action={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={form.disabled}
            onClick={() =>
              form.change({ corsOrigins: "", corsMethods: "", corsHeaders: "" })
            }
          >
            Remove the browser settings
          </Button>
        }
      >
        This Gateway cannot answer browsers by itself, but the draft allows
        calls from {corsOrigins}. It cannot be deployed with it.
      </NotOffered>
    ) : null;
  }
  return (
    <>
      <div className="sm:col-span-2">
        <TextField
          form={form}
          name="corsOrigins"
          label="Web pages that can call it from the browser (CORS)"
          example="https://app.example.com, https://admin.example.com"
          help={
            protection === "protected"
              ? "Origins separated by commas, or * for all. Empty means none: browsers ask first without the Key, and get 401. A Key is still required for the call itself, and whoever uses the page can read a Key that the page sends."
              : "Origins separated by commas, or * for all. Empty leaves the answer to the Backend."
          }
        />
      </div>
      {corsOrigins.trim() && (
        <>
          <TextField
            form={form}
            name="corsMethods"
            example="GET, POST"
            help="Separated by commas. Empty means all of them."
          />
          <TextField
            form={form}
            name="corsHeaders"
            example="Content-Type, X-Request-Id"
            help={`Headers the page may send, separated by commas, or * for all.${protection === "protected" ? " Authorization, which carries the Key, is always allowed." : ""}`}
          />
        </>
      )}
    </>
  );
}

function Protection({
  form,
  offered,
  replicas,
  counting,
}: {
  form: Fields;
  offered: Schemas["Capabilities"];
  replicas: number | undefined;
  counting: boolean | undefined;
}) {
  const open = form.values.protection === "public";
  return (
    <Grid>
      {offered.protectedApis ? (
        <Choice
          form={form}
          name="protection"
          options={[
            { value: "protected", label: "Protected: a key is required" },
            { value: "public", label: "Public: anyone can call it" },
          ]}
          help={open ? "It will answer without a key." : undefined}
        />
      ) : open ? (
        <p className="text-[13px] sm:col-span-2">
          Public: it answers anyone, without a key.
        </p>
      ) : (
        // Public is a choice of the operator: it is never made for them.
        <NotOffered
          action={
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={form.disabled}
              onClick={() => form.change({ protection: "public" })}
            >
              Make it Public
            </Button>
          }
        >
          This Gateway cannot require a key, and the draft is Protected: it
          cannot be deployed here. Choose another Gateway, or make the API
          Public so that it answers anyone.
        </NotOffered>
      )}
      <RateLimit
        form={form}
        offered={offered}
        replicas={replicas}
        counting={counting}
      />
      <Browsers form={form} offered={offered} />
    </Grid>
  );
}

/** What is being changed, in a line: the values when there is only one. */
function unsaved({ base, values }: NonNullable<DraftForm["edit"]>) {
  const changed = changedFields(base, values);
  const [field] = changed;
  return changed.length === 1 && field
    ? `Unsaved edits. ${fieldLabels[field]}: ${describeValue(base, field)} becomes ${describeValue(values, field)}.`
    : `Unsaved edits. ${changed.length} changes.`;
}

/** The path as it would be with what is typed; what is not live is marked. */
function PathPreview({
  values,
  deployed,
}: {
  values: FormValues;
  deployed: FormValues | undefined;
}) {
  const spec = toSpec(values);
  const live = deployed && toSpec(deployed);
  const address = formatAddress(spec.address);
  const backend = formatBackend(spec.backend);
  const end = (label: string, now?: string, before?: string) => {
    const changed = live !== undefined && now !== before;
    return (
      <End
        label={label}
        value={
          now && (
            <span className={cn(changed && "text-warning")}>
              <Breakable>{now}</Breakable>
            </span>
          )
        }
      >
        {!now && <span className="text-[13px] text-text-3">Not set</span>}
        {changed && (
          <span className="text-[13px] wrap-anywhere text-text-3">
            Live now: {before ?? "none"}
          </span>
        )}
      </End>
    );
  };
  const wire = (now?: string, before?: string) => (
    <Wire kind={!now || !live ? "off" : now === before ? "still" : "waiting"} />
  );
  const liveAddress = live && formatAddress(live.address);
  const liveBackend = live && formatBackend(live.backend);
  return (
    <Stage>
      <div className="stage-path">
        {end("Address", address, liveAddress)}
        {wire(address, liveAddress)}
        <Gate
          kind={
            !live ? "draft" : spec.protection === "public" ? "public" : "ready"
          }
          className="size-20 md:size-24"
        />
        {wire(backend, liveBackend)}
        {end("Backend", backend, liveBackend)}
      </div>
    </Stage>
  );
}

const pathChoices = ["keep", "remove", "replace"] as const;

const groups: Record<"address" | "backend" | "protection", Field[]> = {
  address: ["gateway", "host", "pathPrefix"],
  backend: [
    "backendType",
    "serviceNamespace",
    "serviceName",
    "servicePort",
    "externalHost",
    "externalPort",
    "externalTls",
    "pathMode",
    "rewritePrefix",
    "timeoutSeconds",
  ],
  protection: [
    "protection",
    "limitRequests",
    "limitUnit",
    "corsOrigins",
    "corsMethods",
    "corsHeaders",
  ],
};

export function Configuration({
  api,
  form,
  deploy,
  values,
  gateways,
}: {
  api: Schemas["Api"];
  form: DraftForm;
  deploy: Deploy;
  values: FormValues;
  gateways: Gateways;
}) {
  const prefix = useId();
  const element = useRef<HTMLFormElement>(null);
  const allowed = useCan("apis.update");
  const deleting = api.status === "deleting";
  const [touched, setTouched] = useState<ReadonlySet<Field>>(new Set());
  const [attempted, setAttempted] = useState(false);

  const invalid = validate(values);
  const refused = refusals(form);
  const errors: FieldErrors = {};
  for (const field of fields) {
    // Not before the person is done with a field, or asks to save.
    const local = attempted || touched.has(field) ? invalid[field] : undefined;
    const message = local ?? (form.edit ? refused.byField[field] : undefined);
    if (message) {
      errors[field] = message;
    }
  }

  const deployed = api.deployedSpec && toForm(api.deployedSpec);
  const shared: Fields = {
    values,
    deployed: api.deployed ? deployed : undefined,
    errors,
    disabled: !allowed || deleting || form.save.isPending,
    prefix,
    change: form.change,
    touch: (field) => setTouched((before) => new Set(before).add(field)),
  };
  const offered = capabilitiesFor(gateways, values.gateway);
  const awaiting = (group: Field[]) =>
    api.deployed &&
    deployed &&
    changedFields(deployed, toForm(api.draft)).some((field) =>
      group.includes(field),
    ) ? (
      <Tag tone="pending">Awaits deploy</Tag>
    ) : undefined;

  const focus = (field: Field) => {
    const named = `[name="${field}"]`;
    const find = (selector: string) =>
      element.current?.querySelector<HTMLElement>(selector);
    // Of a group of choices, the one that is chosen.
    (find(`${named}:checked`) ?? find(named))?.focus();
  };

  // A link from Overview names the field it is about.
  const { state } = useLocation() as {
    state: { field?: Field; fromPublic?: boolean } | null;
  };
  const wanted = state?.field;
  useEffect(() => {
    if (wanted) {
      focus(wanted);
    }
  }, [wanted]);

  const saveError = form.edit ? form.save.error : null;
  const code = problemCode(saveError);
  const fieldErrors = Object.keys(refused.byField).length > 0;

  return (
    <form
      ref={element}
      noValidate
      aria-label={`Edit ${api.name}`}
      // Keeps a focused field clear of the bar stuck to the bottom.
      className="flex flex-col gap-9 [&_input]:scroll-mb-24 [&_select]:scroll-mb-24"
      onSubmit={(event) => {
        event.preventDefault();
        setAttempted(true);
        const first = fields.find((field) => invalid[field]);
        if (first) {
          focus(first);
        } else if (allowed && !deleting) {
          form.submit();
        }
      }}
    >
      {!allowed && form.edit && (
        <Notice tone="warning" role="status">
          <p>
            You can no longer change this API. Your unsaved edits are still
            shown and kept in this tab.
          </p>
        </Notice>
      )}
      <PathPreview values={values} deployed={shared.deployed} />
      {deleting && (
        <Notice tone="warning" role="status">
          <p>This API is being deleted: it cannot be changed any more.</p>
        </Notice>
      )}
      {state?.fromPublic && values.protection === "protected" && (
        <Notice tone="info" role="status">
          <p>
            The original is Public. This copy is Protected until you change it.
          </p>
        </Notice>
      )}
      <Conflict api={api} form={form} />
      {api.warnings.length > 0 && (
        <Box title="Warnings" description="About the saved draft.">
          <ReasonList label="Warnings" reasons={api.warnings} />
        </Box>
      )}
      <Box
        title="Address"
        description={`Where the API answers.${api.deployed ? ` Deployed: ${formatAddress(api.deployedSpec?.address) ?? "no address"}.` : ""}`}
        aside={awaiting(groups.address)}
      >
        <Address form={shared} gateways={gateways} />
      </Box>
      <Box
        title="At the gate"
        description={
          offered.rateLimitUnits.length > 0
            ? "Who can call the API, and how often."
            : "Who can call the API."
        }
        aside={awaiting(groups.protection)}
      >
        <Protection
          form={shared}
          offered={offered}
          replicas={findGateway(gateways, values.gateway)?.replicas}
          counting={findGateway(gateways, values.gateway)?.sharedLimitCounting}
        />
      </Box>
      <Box
        title="Backend"
        description="Where requests are forwarded."
        aside={awaiting(groups.backend)}
      >
        <Backend form={shared} offered={offered} />
      </Box>
      {saveError && !(code === "revisionMismatch" && form.conflict) && (
        <Notice tone="error" role="alert" title="The draft was not saved">
          <p>
            {code === "revisionMismatch"
              ? "The draft changed elsewhere, and it could not be read again yet."
              : code === "validationFailed" && fieldErrors
                ? "Correct the fields marked above."
                : writeFailure(saveError)}{" "}
            Your edits are still here.
          </p>
          {refused.others.map((message) => (
            <p key={message}>{message}</p>
          ))}
        </Notice>
      )}
      <div
        className={cn(
          "flex flex-wrap items-center justify-between gap-3 rounded-xl border bg-raised px-5 py-3",
          // Within reach while there is something to save.
          form.edit && "sticky bottom-2 z-10 shadow-md",
        )}
      >
        <p role="status" className="min-w-0 text-[13px] text-muted-foreground">
          {form.edit
            ? unsaved(form.edit)
            : form.save.data?.draftRevision === api.draftRevision
              ? "Draft saved."
              : api.deployed
                ? "Changes are saved to the draft and wait for a deploy."
                : "Nothing is exposed until you deploy."}
        </p>
        <div className="flex flex-wrap gap-2">
          {form.edit && (
            <Button
              type="button"
              variant="ghost"
              disabled={form.save.isPending}
              onClick={() => {
                form.undo();
                setAttempted(false);
                setTouched(new Set());
              }}
            >
              Undo edits
            </Button>
          )}
          <ActionButton
            action="apis.update"
            type="submit"
            variant="outline"
            disabled={
              !form.edit || form.conflict || deleting || form.save.isPending
            }
          >
            {form.save.isPending ? "Saving…" : "Save draft"}
          </ActionButton>
          <DeployButton api={api} form={form} deploy={deploy} />
        </div>
      </div>
    </form>
  );
}
