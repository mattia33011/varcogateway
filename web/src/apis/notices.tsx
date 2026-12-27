// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId } from "react";
import { useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { deployNotesQuery } from "@/api/queries";
import { Notice } from "@/components/box";
import { CodeBlock } from "@/components/code-block";
import { onDay, sinceWhen, timeLeft } from "@/hooks/dates";

type Api = Schemas["Api"];
type Down = Schemas["BackendDown"];
type Certificate = Schemas["CertificateExpiring"];

const Code = ({ children }: { children: string }) => (
  <code className="text-code-strong">{children}</code>
);

const endpointsCommand = ({ namespace, service, missing }: Down) =>
  missing
    ? `kubectl -n ${namespace} get service ${service}`
    : `kubectl -n ${namespace} get endpointslices -l kubernetes.io/service-name=${service}`;

const certificateCommand = ({ secret, secretNamespace }: Certificate) =>
  `kubectl -n ${secretNamespace} get secret ${secret} -o jsonpath='{.data.tls\\.crt}' \\\n  | base64 -d | openssl x509 -noout -subject -enddate`;

/** When the certificate of a host ends, and which one it is. */
function CertificateEnd({ certificate }: { certificate: Certificate }) {
  const { host, expiresAt, intermediate } = certificate;
  return (
    <>
      {intermediate ? (
        <>
          An intermediate certificate served for <Code>{host}</Code>
        </>
      ) : (
        <>
          The certificate of <Code>{host}</Code>
        </>
      )}{" "}
      expires on {onDay(expiresAt)}, {timeLeft(expiresAt)}.
    </>
  );
}

/** The Backend of a deployed API has nobody to answer: seen, not guessed. */
function BackendNotice({ down }: { down: Down }) {
  const { service, port, since, missing } = down;
  return (
    <Notice
      tone="warning"
      role="status"
      title={missing ? "The Backend is not there" : "No ready endpoints"}
    >
      <p className="text-pretty">
        {missing ? (
          <>
            The Service <Code>{service}</Code>, or its port {port}, has not
            existed since {sinceWhen(since)}. Callers are probably getting
            errors.
          </>
        ) : (
          <>
            The Service <Code>{service}</Code> has had no ready endpoints since{" "}
            {sinceWhen(since)}. Callers are probably getting errors. Check its
            pods.
          </>
        )}
      </p>
      <CodeBlock label="Look at it" text={endpointsCommand(down)} />
    </Notice>
  );
}

function CertificateNotice({ certificate }: { certificate: Certificate }) {
  const { secret, secretNamespace, lastCheckedAt } = certificate;
  return (
    <Notice tone="warning" role="status" title="The certificate expires soon">
      <p className="text-pretty">
        <CertificateEnd certificate={certificate} /> Then every API of the host
        goes to Error. Renew the Secret <Code>{secret}</Code> in the namespace{" "}
        <Code>{secretNamespace}</Code>.
        {lastCheckedAt &&
          ` The Gateway cannot be reached now: last checked at ${sinceWhen(lastCheckedAt)}.`}
      </p>
      <CodeBlock label="Look at it" text={certificateCommand(certificate)} />
    </Notice>
  );
}

const encryptionTitles: Record<Schemas["KeyEncryption"]["problem"], string> = {
  policyNotInPlace: "The Keys may not travel encrypted",
  policyWasMissing: "Some Keys may have travelled in clear",
  certificateInvalid: "The certificate of the verifier is not valid",
  certificateExpiring: "The certificate of the verifier expires soon",
};

function EncryptionNotice({
  encryption: { problem, message },
}: {
  encryption: Schemas["KeyEncryption"];
}) {
  return (
    <Notice tone="warning" role="status" title={encryptionTitles[problem]}>
      <p className="text-pretty wrap-anywhere">
        {message}
        {problem === "policyWasMissing" &&
          " If others can read the traffic of the cluster, replace the Keys in use."}
      </p>
    </Notice>
  );
}

/** What to look at although nothing is wrong with the API itself. */
export function ApiNotices({ api }: { api: Api }) {
  return (
    <>
      {api.backendDown && <BackendNotice down={api.backendDown} />}
      {api.certificateExpiring && (
        <CertificateNotice certificate={api.certificateExpiring} />
      )}
      {api.keyEncryption && <EncryptionNotice encryption={api.keyEncryption} />}
    </>
  );
}

/**
 * What to know before deploying, looked at now. It holds nothing back: an API
 * can be prepared before its application. What the page already says about the
 * deployed version is not said twice.
 */
export function DeployNotes({ api }: { api: Api }) {
  const { data } = useQuery({
    ...deployNotesQuery(api.name, api.draftRevision),
    refetchInterval: 30_000,
  });
  const live = api.backendDown;
  const down = data?.backendDown;
  const known =
    live?.namespace === down?.namespace &&
    live?.service === down?.service &&
    live?.port === down?.port;
  const certificate = data?.certificateExpiring;
  const shown = {
    down: known ? undefined : down,
    certificate:
      certificate && certificate.host !== api.certificateExpiring?.host
        ? certificate
        : undefined,
  };
  if (!shown.down && !shown.certificate) {
    return null;
  }
  return (
    <Notice tone="info" role="status" title="Before you deploy">
      {shown.down && (
        <p className="text-pretty">
          The Service <Code>{shown.down.service}</Code> has no ready endpoints
          now. You can deploy all the same: callers get errors until it has one.
        </p>
      )}
      {shown.certificate && (
        <p className="text-pretty">
          <CertificateEnd certificate={shown.certificate} />
        </p>
      )}
    </Notice>
  );
}

/** Over the list: one notice for each host, however many APIs it has. */
export function HostCertificates({ apis }: { apis: Schemas["ApiSummary"][] }) {
  const id = useId();
  const hosts = new Map<string, { certificate: Certificate; count: number }>();
  for (const { certificateExpiring: certificate } of apis) {
    if (certificate) {
      const { gateway, host } = certificate;
      const key = `${gateway.namespace}/${gateway.name}/${host}`;
      const count = (hosts.get(key)?.count ?? 0) + 1;
      hosts.set(key, { certificate, count });
    }
  }
  if (hosts.size === 0) {
    return null;
  }
  return (
    <section aria-labelledby={id} className="flex flex-col gap-2 px-3">
      <h2 id={id} className="sr-only">
        Certificates about to expire
      </h2>
      {[...hosts].map(([key, { certificate, count }]) => (
        <p
          key={key}
          className="rounded-lg border border-warning/50 bg-warning-soft px-3.5 py-2.5 text-[13px] text-pretty wrap-anywhere"
        >
          <CertificateEnd certificate={certificate} />{" "}
          {count === 1 ? "1 API uses it." : `${count} APIs use it.`}
        </p>
      ))}
    </section>
  );
}
