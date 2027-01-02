# Varco Helm chart

One chart installs Varco: the panel, the controller, the Custom Resource
Definitions, the database volume and the permissions. The namespace of Varco is
the namespace of the release.

Prerequisites, which the chart does not install:

- Kubernetes 1.30 or later (tried on 1.34, 1.35 and 1.37).
- Gateway API 1.5 or later, standard channel (it has `ListenerSet`).
- agentgateway, for the driver `agentgateway`, or Envoy Gateway, for the driver
  `envoy-gateway` (protected APIs). The driver `core` does without them, but the
  controller still watches their policies when the cluster serves them.
- A `GatewayClass` and a `Gateway` for each entry of `config.gatewayClasses`; the
  Gateway must let the namespace of the release attach `ListenerSet`s
  (`spec.allowedListeners`).
- A `Secret` with the client secret of the OIDC provider, in the namespace of the
  release.

## Install

```sh
kubectl create namespace apim
kubectl -n apim create secret generic varco-oidc --from-file=clientSecret=./oidc-client-secret

helm install varco oci://ghcr.io/mattia33011/charts/varco --version 0.6.0 -n apim -f values.yaml
```

Or from the Helm repository, with the same chart:

```sh
helm repo add varcogateway https://mattia33011.github.io/varcogateway
helm install varco varcogateway/varco --version 0.6.0 -n apim -f values.yaml
```

The chart is published by the release; until then use the directory
(`deploy/chart`). `values.yaml` needs at least what `deploy/chart/ci/minimal.yaml`
has. A wrong value fails at `helm install` with the field and the reason, from
`values.schema.json`: `config` is checked as Varco checks its file at startup,
and a field that does not exist (a misspelling, `replicas`, `service.type`) is
refused.

A release whose name does not contain `varco` names its resources
`<release>-varco`. Avoid a name that a Gateway already uses in the same
namespace: agentgateway makes a Deployment and a Service named like the Gateway.

Nothing is exposed. The chart makes a `ClusterIP` Service; expose it as you do
the rest (Gateway, Ingress, port-forward) on the address of `config.publicURL`,
which is the only address the panel accepts.

## What it installs

What the pods ask of the cluster, with the values by default. There is no CPU limit, and a memory limit on the recorder alone.

| You set | It adds | Requests it adds |
|---|---|---|
| nothing | the panel with the controller, 1 replica, and a 1 GiB volume | 25m CPU, 64Mi |
| a class with `driver: envoy-gateway`, `verifier.enabled` or `verifier.store.address` | the [verifier](#verifier), 2 replicas: once, whatever asks for it | 50m CPU, 64Mi |
| `recording.enabled` | the [recorder](#recording-of-calls), 1 replica, with a limit of 512Mi | 25m CPU, 32Mi |
| `postgresql.address` | a second replica of the panel, and [no volume](#more-than-one-replica) | 25m CPU, 64Mi |
| `metrics.enabled` | a Service: no pod | none |

The chart never installs a Gateway, a store, PostgreSQL, Prometheus, Grafana or cert-manager: it uses yours.

## People

The chart makes two Roles and binds them to nobody (`varco-read`: get and list
`apis`, `consumers`, `keys`, `accessrequests`; `varco-edit`: what the panel writes,
and read only `accessrequests`). Bind them to
the users and groups of your provider, **with the prefix of
`config.oidc.claimPrefix`** (`oidc:` by default):

```sh
kubectl -n apim create rolebinding varco-edit-alice --role=varco-edit --user='oidc:alice@example.com'
kubectl -n apim create rolebinding varco-read-ops --role=varco-read --group='oidc:ops'
```

Those two are for **Operators**, who see every API. There are three levels:

- **Operator**: `get` and `list` on `apis`, `consumers` and `keys`, with no names
  (`varco-read`, `varco-edit`).
- **Developer**: only `get` on single APIs, by name (`resourceNames`). They see
  those APIs, ask for access and manage their own applications, and nothing
  else: no permission on `keys`, `consumers` or `accessrequests`.
- **Approver**: a Developer who also has `update` on those APIs, by name, and
  `create` on `keys`. They decide the requests for those APIs.

The chart makes no Role for Developers or approvers: it does not know your APIs.
`examples/` has Roles and RoleBindings to copy and adapt (`developer.yaml`,
`approver.yaml`, `operator.yaml`); a person is bound as `oidc:` plus the verified
email. **Never bind `varco-read` or `varco-edit` to a Developer**: they have no
names, so the person would see everything. And a rule on `apis` without
`resourceNames` cancels the names of every other rule of that person. The list of
APIs that a Developer sees is kept for `config.permissions.listCacheSeconds`.

## Values

| Value | Default | Meaning |
|---|---|---|
| `config` | see `values.yaml` | The configuration file of Varco, copied as it is into a ConfigMap. A change restarts the pod (checksum annotation). Required: `publicURL`, `oidc.issuerURL`, `oidc.clientID`. `namespace` must not be set. |
| `config.publicURL` | required | The only address of the panel. |
| `config.listenAddress` | `:8080` | Port of the container and of the probes. |
| `config.backendNamespaces` | the release namespace | Namespaces whose Services may be backends. Each gets a Role to read Services and ReferenceGrants. |
| `config.gatewayClasses` | `[]` | GatewayClasses, drivers, Gateways and hosts. Each Gateway namespace gets a Role to read that Gateway. |
| `config.gatewayClasses[].proxyNamespace` | none | Where the proxies run, when it is not the namespace of the Gateway: `envoy-gateway-system` with Envoy Gateway. Varco [counts them](../../docs/limits.md#counting-the-replicas-of-the-proxy) there; it gets a Role with `endpointslices`: list. |
| `config.gatewayClasses[].gateways[].hosts[]` | none | `name`, `protocol` (`HTTP` or `HTTPS`) and, for HTTPS, `certificateSecret`: a Secret of the release namespace that you create (cert-manager or your own tools: the chart installs neither), with `tls.crt` and `tls.key`. Varco does not read it, and the chart gives it no permission on Secrets. |
| `config.environments` | none | Names of environments, in the order an API is promoted through them. With them every Gateway needs `environment`, one of these, and every Key made in the panel opens one alone. Keys that exist already go on opening all. |
| `config.updates.check` | `true` | Once a day, ask `ghcr.io` for the versions of this chart, and every 6 hours cache GitHub Release notes, telling Operators in the panel about a newer version and patch notes. Nothing about the installation is sent. |
| `config.probe.caBundle` | none | PEM bundle of a private authority, trusted besides the system ones when the certificate of an HTTPS host is checked. |
| `config.probe.certificateIntervalSeconds` | `60` | How often the certificate of an HTTPS host with deployed APIs is checked: at least 10. |
| `config.oidc.clientSecretFile` | `/etc/varco/secrets/oidc-client-secret` | The Secret is mounted on its directory, with this file name. |
| `config.requests.maxPending` | `10` | How many access requests a person may have pending at once: at least 1. Beyond that a new request is refused (`requestLimitReached`) until one is decided or withdrawn. |
| `config.keys.defaultLimit` | `5` | How many Keys a Consumer with an owner may hold when it sets no limit of its own: at least 1. Revoked Keys and those being revoked do not count. Beyond that creating a Key is refused (`keyLimitReached`). |
| `config.keys.maxLifetimeDays` | `0` | The longest life of a Key made in the panel, which then needs an expiry. `0`: no maximum, and the expiry is optional. Keys that exist already are not touched. |
| `config.prometheus.url` | none | The Prometheus that scrapes the Gateways, for the **Traffic** tab of an API. Varco discovers none, and works in full without one. |
| `config.prometheus.tokenFile` | none | File of a bearer token, read at every query. Set it with `prometheusToken`, for example `/etc/varco/prometheus/token`. |
| `config.prometheus.caBundle` | none | PEM bundle of a private authority, for an `https` address. |
| `config.permissions.listCacheSeconds` | `30` | How long the list of APIs that a Developer sees is kept for each person: from 0 (no cache) to 300. A permission taken away shows for at most this long in the list; opening an API and every action are checked live. |
| `config.database.path` | `/var/lib/varco/varco.db` | The volume is mounted on its directory. |
| `oidcClientSecret.name` | required | Existing Secret with the client secret of the provider. Never in values. |
| `oidcClientSecret.key` | `clientSecret` | Key of that Secret. |
| `prometheusToken.name`, `prometheusToken.key` | none, `token` | Existing Secret with the bearer token of Prometheus, mounted on the directory of `config.prometheus.tokenFile`. |
| `metrics.enabled` | `false` | Opens `/metrics` on a port and a ClusterIP Service (`<name>-metrics`) of its own. **It has no authentication and tells the names of APIs and hosts**: limit who reaches it with a NetworkPolicy if that matters. |
| `metrics.port` | `9090` | Not the port of the panel. |
| `metrics.serviceMonitor.enabled` | `false` | A `ServiceMonitor` for the Prometheus operator, whose definitions must be installed. `interval` (`30s`) and `labels` are its own. |
| `recording.enabled` | `false` | Installs the recorder, and lets who may change an API record its calls. See [Recording of calls](#recording-of-calls). |
| `recording.port` | `4318` | The port of the Service `<name>-recorder` that the Gateways send to, over TLS. |
| `recording.panelPort` | `9444` | The port of the same Service that the panel asks on, over TLS and with a certificate of its own. |
| `recording.healthPort` | `9090` | The port of its health checks. |
| `recording.clusterDomain` | `cluster.local` | Only for a cluster with another domain. |
| `recording.resources` | requests 25m CPU, 32Mi; limit 512Mi | The calls are in memory. |
| `verifier.enabled` | `false` | Installs the [verifier](#verifier) with agentgateway too, to know the last day each Key was used. With the driver `envoy-gateway` it is always there. |
| `verifier.replicas` | `2` | Its replicas. |
| `verifier.tlsPort` | `9443` | The port the Gateways ask on, over TLS, and that of the Service `<name>-verifier`. |
| `verifier.port` | `9090` | The port of its health checks. It also answers the policies made by `0.6.0-rc.1`, until they are replaced. |
| `verifier.certificateSecret` | none | A Secret of yours with [its certificate](#the-certificate-of-the-verifier). Empty, Varco makes one and renews it. |
| `verifier.store.address` | none | `host:port` of a [store](#a-store-for-the-rate-limits) to count the rate limits in, for all the proxy replicas together. An address installs the verifier whatever the driver. |
| `verifier.store.username`, `verifier.store.passwordSecret` | none | The user, and the `name` and `key` (`password`) of a Secret of yours. |
| `verifier.store.tls` | `true` | Turn it off only for a store reached over a network you trust. |
| `verifier.store.caSecret` | none | The `name` and `key` (`ca.crt`) of a Secret with the authority of its certificate. Empty: those of the system. |
| `verifier.resources` | requests 25m CPU, 32Mi | No limits by default. |
| `grafana.dashboard.enabled` | `false` | The dashboard in a ConfigMap, for the sidecar of Grafana. |
| `grafana.dashboard.labels` | `grafana_dashboard: "1"` | The labels that the sidecar looks for. |
| `image.repository` | `ghcr.io/mattia33011/varco` | A default: the one the release publishes. Override it for another registry. |
| `image.tag` | the chart `appVersion` | |
| `image.pullPolicy` | `IfNotPresent` | |
| `imagePullSecrets` | `[]` | List of `{name: ...}`. |
| `persistence.size` | `1Gi` | Size of the claim the chart makes. |
| `persistence.storageClassName` | cluster default | |
| `persistence.existingClaim` | none | Use this claim and make none. |
| `postgresql.address` | none | `host:port` of a PostgreSQL of yours, in place of the volume: Varco then runs in [more than one replica](#more-than-one-replica). |
| `postgresql.database`, `postgresql.username` | `varco`, `varco` | A database for Varco alone, and the user that owns it. |
| `postgresql.passwordSecret` | none | The `name` and `key` (`password`) of a Secret of yours. |
| `postgresql.tls` | `true` | Turn it off only for a PostgreSQL reached over a network you trust. |
| `postgresql.caSecret` | none | The `name` and `key` (`ca.crt`) of a Secret with the authority of its certificate. Empty: those of the system. |
| `postgresql.replicas` | `2` | All serve the panel; one at a time runs the controller. |
| `postgresql.copyHistory` | `false` | Copies the history from the volume before the upgrade. For one upgrade alone. |
| `resources` | requests 25m CPU, 64Mi | No limits by default. |
| `service.port` | `80` | Port of the ClusterIP Service. |
| `nodeSelector`, `tolerations`, `affinity` | empty | Passed to the pod. |

Not configurable on purpose: without PostgreSQL one replica and the strategy
`Recreate` (SQLite on a `ReadWriteOnce` volume), the Service type, the security
context.

The OIDC client secret is read once at startup, and it is not part of the
checksum: after rotating it run `kubectl -n <ns> rollout restart deployment/<name>`.

## Pod security

User and group 65532 (the `nonroot` of the image, numeric), `runAsNonRoot`,
`fsGroup: 65532` (the volume is writable by the pod whatever its driver; the image
creates no directory), read-only root file system (a 64 MiB `emptyDir` is
mounted on `/tmp`), no privilege escalation, all capabilities dropped, seccomp
`RuntimeDefault`. The service account token is mounted: Varco needs it.
Probes: `/healthz` (liveness) and `/readyz` (readiness) on the port of
`config.listenAddress`.

## Permissions

All generated from `config`; no wildcard. Writes happen in the namespace of the
release only. The exceptions are all reads (below). The code is the source of
each rule; the end to end test (`dev/cluster/e2e.sh`) runs Varco with exactly
these rules, and `dev/chart/can-i.sh` checks them against a cluster.

Role `<name>` in the **release namespace**:

| Rule | Why |
|---|---|
| `apis`: get, list, watch, create, update, patch, delete | The panel creates, saves, deploys and deletes (`create`, `update`, `delete`); the controller watches, patches the finalizer `varcogateway.dev/exposure` and `spec.access` (cascade of a Consumer); `patch` also writes the annotation of the last author before a delete. |
| `apis/status`, `keys/status`: update | The controller writes the status of an Api and of a Key. |
| `keys`: get, list, watch, create, update, patch, delete | The panel creates and deletes them, and brings their expiry forward (`update`: the definition refuses any other change); the controller watches them, patches their finalizers and deletes the Keys of a deleted Consumer. |
| `consumers`: get, list, watch, create, update, patch, delete | As Keys, and `update`: the panel changes the owner and the limit of Keys of a Consumer. |
| `accessrequests`: get, list, watch, create, update, delete; `accessrequests/status`: get, update | The panel creates and decides the requests; the controller applies the decision, closes a request whose API is gone and deletes the decided ones after `config.requests.retentionDays`. |
| `httproutes`, `listenersets` (Gateway API): get, list, watch, create, update, delete | What the controller generates for an Api (#6, #7). No `patch`: they carry no finalizer. |
| `agentgatewaypolicies`, `agentgatewaybackends` (agentgateway.dev): get, list, watch, create, update, patch, delete | Policies of the driver, and the backend of a route to an external host; they carry a finalizer. |
| `securitypolicies`, `backendtrafficpolicies`, `backends` (gateway.envoyproxy.io): get, list, watch, create, update, patch, delete; `clienttrafficpolicies`, `envoypatchpolicies`: list, watch | The same for the driver `envoy-gateway`. The last two are only read, to tell whether they let requests through. |
| `configmaps`: get, list, watch, create, update, patch, delete | The ConfigMap with the hashes of Keys of a route, with a finalizer. `resourceNames` cannot restrict `create`, so it covers every ConfigMap of the namespace. |
| `backendtlspolicies` (gateway.networking.k8s.io): get, list, watch, create, update. Only with a verifier, or with `recording.enabled` and a class of `envoy-gateway` | The policies that make the Gateways speak TLS to the verifier and to the recorder. |
| `secrets`: get, update, only `<name>-authority`, `<name>-verifier-tls` and `<name>-recorder-tls`. Only with a verifier or a recorder, and only what each needs | What Varco makes their certificates with, and proves with that it is the panel. Of `verifier.certificateSecret`: get. |
| `services`: get, only the verifier and the recorder; `endpointslices`: list. Only when they are there | Whether a pod of each answers over TLS, before anything calls it. |
| `envoyextensionpolicies` (gateway.envoyproxy.io): list, create; get, update, only `varco-recording-<namespace>.<gateway>`. Only with `recording.enabled` and a class of `envoy-gateway` | The policy that makes the Gateway send copies, and those of others that are in the way. |
| `leases` (`coordination.k8s.io`): create; get, update, only `<name>`. Only with PostgreSQL | Which replica runs the controller. `create` cannot be limited to a name. |
| `services`: get, list | Check before a deploy and suggestions (#16, #17), when the release namespace is a backend namespace. |
| `endpointslices` (`discovery.k8s.io`): list | Whether a backend has a ready endpoint, and how many replicas of the proxy are ready, when the release namespace is a backend or a Gateway namespace. |

Role `<name>` in each **Gateway namespace** (read only): `gateways`: get, named
(`resourceNames` are the configured Gateways); `agentgatewaypolicies`: list,
watch (policies of others that can prevail, #9; the controller does not start
without it), and the same for `securitypolicies`, `clienttrafficpolicies` and
`envoypatchpolicies`; `endpointslices`: list (how many replicas of the proxy are ready). In each **backend namespace**: `services`: get, list; `endpointslices`:
list; `referencegrants`: list (Varco never writes one, it tells you what to apply).
With `recording.enabled` alone, the namespace of each Gateway of agentgateway also gets `agentgatewaypolicies`: create, and
get, update, delete limited to the names `varco-recording-<namespace>-<gateway>`; that of each Gateway of Envoy Gateway
gets `envoyextensionpolicies`: list.

ClusterRole `<name>-<namespace>` (what no namespace can hold):

| Rule | Why |
|---|---|
| `subjectaccessreviews`: create | Every request of the panel asks what the person may do. |
| `gatewayclasses`: get, only the configured names | A Gateway is usable only if its class is accepted. |
| `namespaces`: get, only the release namespace | Whether the Gateway lets this namespace attach ListenerSets. |
| `namespaces`: list | A Gateway can admit namespaces by label selector; this cannot be answered from `config`. |
| `httproutes`, `grpcroutes`, `listenersets`: list | What attaches to a host given to Varco, in the namespaces a Gateway admits (`from: All` or a selector). Cluster-wide, read only, no watch. |

Exceptions to the narrowest set, and why: the two cluster-wide lists (routes and
namespaces) because the namespaces a Gateway admits are not known from `config`;
`configmaps`, and the resources of agentgateway and of Envoy Gateway, are granted whatever the driver, because
the controller watches the kinds of every driver compiled in when the cluster serves
them. `apis/finalizers` is not needed: generated resources are owned without
`blockOwnerDeletion`.

## Verifier

Envoy Gateway cannot check a key of which only the hash is kept, so with a class whose `driver` is `envoy-gateway` the
chart also installs the Deployment `<name>-verifier`. Envoy asks it, at every request to a protected API, whether the
key is valid.

- **While none of its pods is ready, protected APIs refuse every request.** Hence two replicas, a rolling update that
  never goes below them, and a PodDisruptionBudget. Public APIs do not use it.
- It is apart from the panel: an upgrade or a stop of the panel does not touch the APIs.
- Its ServiceAccount can only read the ConfigMaps of the release namespace, where the hashes are, and the Secret with its
  certificate, and write the status of the keys (`keys/status`: patch), which opens nothing. It logs no request.
- Envoy sends it the keys over TLS, always. If you have NetworkPolicies, let the pods of the proxies reach
  `verifier.tlsPort`, and nothing else.

**With agentgateway it is optional.** agentgateway checks the keys by itself. With `verifier.enabled: true` it also tells the
verifier the name of the key of a request, never its value, and the panel shows the last day each key was used
([what it says](../../docs/limits.md#keys)). The APIs do not depend on it: with no pod ready, or one that does not answer
within 250 ms, a request goes on.

### A store for the rate limits

Each proxy replica counts a rate limit on its own. With a store that speaks the protocol of Redis, the verifier counts the
requests of an API for all the replicas together, and **the limit is a total**. Every API with a limit uses it, with every
driver; an API without a limit does not. The store is yours: the chart installs none.

```yaml
verifier:
  store:
    address: valkey.databases.svc:6379
    passwordSecret: {name: varco-store}        # key: password
    caSecret: {name: varco-store, key: ca.crt} # when no public authority signs its certificate
```

- Suggested: [Valkey](https://valkey.io/docs/), the one Varco is tested with. Only commands that
  [Redis](https://redis.io/docs/latest/) and [Dragonfly](https://www.dragonflydb.io/docs) have too are used; those two were not tried.
- **When the store does not answer, requests pass**, each replica counts on its own again, and the panel says that the total
  is not guaranteed. Nothing has to be kept on disk: a store that restarts counts from zero.
- If you have NetworkPolicies, let the verifier reach the store, and the panel reach `verifier.port` of the verifier.
- A pod that can reach the verifier can use up the count of an API, not open it.

[What a total means](../../docs/limits.md#rate-limit).

### The certificate of the verifier

**It is not the certificate of your hosts.** That one, for example from Let's Encrypt, stays yours: Varco does not make it,
read it or change it. This one is only for the calls from the proxies to the verifier, inside the cluster.

With nothing to set, Varco makes an authority (Secret `<name>-authority`, 10 years) and the certificate (Secret
`<name>-verifier-tls`, 90 days, renewed after 30), and tells the Gateways to trust that authority with the `ConfigMap`
`<name>-verifier-ca` and the `BackendTLSPolicy` `<name>-verifier`.

- On Envoy Gateway, **a certificate that is expired or not valid closes the protected APIs**, and never opens them. With the one of Varco that
  takes 60 days with Varco off.
- **Do not delete the `BackendTLSPolicy`.** Without it Envoy speaks HTTP. Varco makes it again at once, and the panel
  says for 7 days that keys may have travelled in clear.
- **Do not delete the two Secrets**: the chart makes them empty, and Varco may fill them but not create them. `helm upgrade`
  brings them back. To have another authority and certificate, empty the first: `kubectl -n <ns> patch secret <name>-authority
  --type=json -p '[{"op":"remove","path":"/data"}]'`.

To use your own, for example from cert-manager with an internal CA, set `verifier.certificateSecret` to a Secret of the
release namespace with `tls.crt`, `tls.key` and the authority in `ca.crt`. It must be for the name
`<name>-verifier.<namespace>.svc`, which no public authority signs. You renew it; Varco reads it every 30 seconds, tells the
Gateways its authority, and warns in the panel when it is about to expire or not valid.

```yaml
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: varco-verifier, namespace: varco}
spec:
  secretName: my-verifier-tls # verifier.certificateSecret
  dnsNames: [varco-verifier.varco.svc]
  issuerRef: {name: internal-ca, kind: ClusterIssuer}
```

[The limits in detail](../../docs/limits.md#envoy-gateway).

## More than one replica

With a PostgreSQL, sessions and history are there and not on a volume, and Varco runs in two replicas. An update, or a node
that is lost, does not take the panel away. The APIs never depended on it. PostgreSQL is yours: the chart installs none.

```yaml
postgresql:
  address: postgresql.databases.svc:5432
  passwordSecret: {name: varco-postgresql}        # key: password
  caSecret: {name: varco-postgresql, key: ca.crt} # when no public authority signs its certificate
```

- Versions 14 to 18. Give Varco **a database of its own, owned by its user**: it makes its tables there at the first start.
- The connection uses TLS, and the certificate must be for the host of `address`. The password is read again at every connection:
  a new one needs no restart.
- All the replicas serve the panel. One runs the controller, and holds the `Lease` `<name>`. If it stops, another takes over in
  about 2 seconds; if it disappears, in about 15 to 21, and then it looks at the APIs one at a time, first at those of a Key that was revoked. One that loses the `Lease` writes nothing more and starts again.
- **While PostgreSQL does not answer, the panel does not either.** The APIs and the controller go on.
- Each replica opens at most 10 connections, and an update has one replica more. A pooler in transaction mode should work, but was not tried.
- Recorded calls are in the memory of the recorder, and every replica shows them. A replica that stops does not end a recording.
- `varco_*` metrics come from the replica that runs the controller, so a sum counts once. `varco_leader` is 1 there and 0 elsewhere;
  only `varco_build_info` comes from all.

### Move from the volume to PostgreSQL

Varco must be stopped: the one on the volume knows nothing of the `Lease`. The APIs keep answering. `helm upgrade` refuses to go on
while it runs; **a tool that only renders the chart (Argo CD, `helm template`) cannot check it**, so stop it yourself first.

```sh
kubectl -n varco scale deployment/varco --replicas=0
kubectl -n varco wait pod -l app.kubernetes.io/name=varco,app.kubernetes.io/instance=varco --for=delete
helm upgrade varco oci://ghcr.io/mattia33011/charts/varco --version <version> -n varco -f values.yaml \
  --set postgresql.copyHistory=true
```

- `values.yaml` has the `postgresql` section. **With Helm 4 add `--force-conflicts`**: the number of replicas was changed by `kubectl`. Helm 3 does not have it, nor need it.
- With `copyHistory` a Job copies the history before the new version starts, all or nothing, and only onto an empty one. Leave it
  out to start from an empty history. **Turn it off after**: another upgrade with it stops, because the history is no longer empty.
- Sessions are not copied: everybody signs in again.
- The volume is left as it was. To go back, take the `postgresql` section out and upgrade: Varco finds the sessions and history of before
  the move, without what was done since.

## Recording of calls

With `recording.enabled`, who may change an API can record its calls from the panel, for 15 minutes at a time, and
see their headers and bodies. Before you turn it on:

- The chart installs the Deployment `<name>-recorder`, one replica. The Gateways send it the copies, and every replica of
  the panel reads the calls from it. **The APIs do not depend on it.**
- Its ServiceAccount can read the Secret with its certificate and, with Envoy Gateway, update the policies of the recordings.
- **On agentgateway Varco writes in the namespaces of the Gateways**, which it otherwise only reads. While a recording runs
  there is one `AgentgatewayPolicy` for its Gateway, removed at the end. Kubernetes cannot limit `create` to a name, so the
  ServiceAccount could create other policies there.
- **On Envoy Gateway one `EnvoyExtensionPolicy` for each Gateway stays** in the release namespace, also while nothing is recorded:
  without it a recording would close the open connections. Turning `recording.enabled` on or off does it once.
- The copies travel over TLS, with a certificate that Varco makes as it does for [the verifier](#the-certificate-of-the-verifier)
  (Secret `<name>-recorder-tls`). You cannot give one of yours.
- If you have NetworkPolicies, let the pods of the Gateways reach `recording.port`, and the panel `recording.panelPort`.
- The calls are kept in memory only, 200 for each API. With every header and body as large as is kept, ten recordings took
  250 MB: keep that in mind if you lower the limit of `recording.resources`.

[The limits in detail](../../docs/limits.md#recorded-calls).

## Metrics and dashboard

With `metrics.enabled`, Varco exposes to Prometheus:

| Metric | Labels |
|---|---|
| `varco_build_info` | `version` |
| `varco_leader` | none: 1 for the replica that runs the controller |
| `varco_api_state` | `api`, `state`, `reason`: 1 for the state the API is in |
| `varco_api_backend_ready` | `api`: 1 or 0, absent when the backend is not checked |
| `varco_certificate_expiry_timestamp_seconds` | `host` |
| `varco_keys` | `state` |
| `varco_keys_expiring_soon` | none: Keys about to expire that were not replaced |
| `varco_access_requests` | `state` |
| `controller_runtime_*` | those of the library |

What cannot be read from the cluster is left out, never repeated from before.
The chart has no alert rules, because the thresholds are yours. Some to start
from:

```yaml
groups:
  - name: varco
    rules:
      - alert: VarcoApiInError
        expr: sum by (api, reason) (varco_api_state{state="error"}) > 0
        for: 5m
      - alert: VarcoBackendWithoutEndpoints
        expr: varco_api_backend_ready == 0
        for: 5m
      - alert: VarcoCertificateExpiring
        expr: varco_certificate_expiry_timestamp_seconds - time() < 7 * 86400
      - alert: VarcoKeysExpiring
        expr: varco_keys_expiring_soon > 0
        for: 1h
```

`dashboards/varco.json` is a dashboard for Grafana: import it by hand, or set
`grafana.dashboard.enabled`. It is one for agentgateway and Envoy Gateway together.
Its traffic is what the Gateways measure, so Prometheus must scrape their pods too.

### Connect Prometheus

The traffic of the APIs, in the panel and in the dashboard, is read from a
Prometheus that scrapes the **pods of the proxies**. Varco installs none.

- **To try**, [`examples/prometheus.yaml`](examples/prometheus.yaml) is a small one, ready to
  apply. It is what the end to end test uses, with both Gateways.
- **With a Prometheus of yours**, copy its job `gateways`. The proxies carry the
  annotations `prometheus.io/scrape`, `port` and `path`: a job that already
  follows them needs nothing else. With the Prometheus operator the job goes
  under `additionalScrapeConfigs`; this was not tried.

Then set its address:

```yaml
config:
  prometheus:
    url: http://prometheus.monitoring.svc:9090
```

When the tab **Traffic** says that Prometheus has no metrics of the Gateway:

1. Are the pods of the proxy among the targets of Prometheus, and up?
   `/api/v1/targets` lists them.
2. Does a NetworkPolicy keep Prometheus from their metrics port?
3. With Envoy Gateway, does an `EnvoyProxy` turn the metrics off or rename them?
   `telemetry.metrics.prometheus.disable`, `matches` and `clusterStatName`, and
   `mergeBackends`, take away what Varco reads.

## Upgrade

`helm upgrade` updates the CRDs (they are templates). Helm never deletes them.
From 0.5.0 on it needs no step by hand, and the APIs go on answering.
[What was measured, and the way back](../../docs/limits.md#updating-varco): there is none to `0.6.0-rc.1` with Envoy Gateway.

## Uninstall

`helm uninstall` removes the Deployment, the Service, the ConfigMap and the
permissions. It **keeps** the four CRDs and the claim (`helm.sh/resource-policy:
keep`), and everything Varco made: Apis, Consumers, Keys, AccessRequests, routes, policies,
ListenerSets. Exposed APIs go on answering with their protection, but a revoked
Key or a change has no effect until Varco runs again.

- Before removing the CRDs, delete every Api while Varco runs, so that the
  controller takes the routes and policies down in order.
- Install again with the **same release name and namespace** and the kept claim and
  CRDs are picked up (the database, so sessions and history, with them). With
  another name, or `persistence.existingClaim: <claim>`, use `--take-ownership`
  for the CRDs.
- Finalizers keep a CRD from disappearing while Varco is away. If somebody deletes
  a CRD by hand, the CRD stays `Terminating` (`InstanceDeletionInProgress`),
  the Api keeps its finalizer `varcogateway.dev/exposure`, and routes and policies
  go on protecting. Recover by installing or upgrading the chart: the controller
  runs, takes each Api down in order and the CRD goes. If another CRD of Varco was
  already gone, the controller cannot start until `helm upgrade` makes it again;
  once a Terminating CRD has finished, `helm upgrade` makes it again too.
- Deleting the namespace of Varco removes the controller and its permissions with
  it, so what holds a finalizer cannot be released: delete the Apis first.
  (Not tried.)

## Checks

The Roles of `examples/` are checked by `go test ./internal/permissions` (a
Developer has `get` by name and nothing else, an approver has `update` by name
and `create` on `keys`, each binding names its Role). `dev/chart/can-i.sh` also
checks a Developer against a cluster when `DEVELOPER` and `DEVELOPER_API` are set.

`make lint-chart` (`dev/chart/check.sh`) lints and renders the chart with each
values file of `ci/`, checks what is rendered (Recreate and one replica without PostgreSQL, ClusterIP,
no wildcard, no write outside the release namespace, security context, claims,
pull secrets, checksum) and that wrong values are refused.
