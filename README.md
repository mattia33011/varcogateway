# Varco

![A call with a Key goes through the gate of Varco and the Backend answers 200. A call without a Key is turned back with a 401.](docs/design/logo/varco-gate.svg)

**Put a Key on your Kubernetes APIs.** [Website](https://mattia33011.github.io/varcogateway/) ·
[Documentation](https://mattia33011.github.io/varcogateway/docs/introduction/)

Varco is a panel and a controller that manage APIs, Backends, Consumers and Keys on the Kubernetes
[Gateway API](https://gateway-api.sigs.k8s.io/), and protect APIs with Keys. You describe an API in the
panel (an address, a Backend, public or protected), deploy it, and Varco creates the routes and the policies
that the Gateway implementation needs. People sign in with your OIDC provider, and what they may do is decided
by Kubernetes RBAC in the namespace of Varco.

Varco is not a Gateway: it drives one you already run. It is not an identity provider, it does not issue
tokens for end users, and it does not keep your configuration in a database: the APIs, Consumers and Keys are
Kubernetes resources, so they work with `kubectl` and GitOps too. The database only holds panel sessions and
the history.

**Status: early.** The first stable version is `0.1.0`. What is not there yet is listed under
[Limits](#security-and-limits). License: [Apache-2.0](LICENSE).

- [Requirements](#requirements)
- [Install](#install)
- [Open the panel](#open-the-panel)
- [A first API](#a-first-api)
- [Manage it from an AI assistant](#manage-it-from-an-ai-assistant)
- [Upgrade, data and backup](#upgrade-data-and-backup)
- [Uninstall](#uninstall)
- [Security and limits](#security-and-limits)
- [More documentation](#more-documentation)

## Requirements

What was tried is what is listed; other versions may work but nobody has checked.

| What | Tried | Notes |
|---|---|---|
| Kubernetes | 1.34, 1.35 and 1.37 (k3s on k3d) | 1.34 to 1.37 is what both Gateways support. The chart accepts 1.30 or later. |
| Helm | 4.3 | Needed to pull a chart from an OCI registry (3.8 or later). |
| Gateway API CRDs | v1.6.1, standard channel | 1.5 or later: Varco needs `ListenerSet`. |
| Gateway implementation | agentgateway v1.8.1, or Envoy Gateway v1.10.1 | The two Varco drives for protected APIs. [What changes with Envoy Gateway](#envoy-gateway). |
| OIDC provider | Dex v2.46.1 | See below: nothing else was tried. |
| Storage | a default `StorageClass` | One 1 GiB `ReadWriteOnce` volume for the database, or a [PostgreSQL](deploy/chart/README.md#more-than-one-replica) of yours, 14 to 18. |

**Gateway.** Install Gateway API and agentgateway first (Varco does not install them), then make a `Gateway`
that Varco may publish on. Varco gives each host to a `ListenerSet` in its own namespace, so the Gateway must
let that namespace attach one (`allowedListeners`). **A host you give to Varco must be served by nothing else
on that Gateway**: the `ListenerSet` takes the whole host ([why](docs/dedicated-hosts.md)).

```sh
kubectl apply --server-side -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.1/standard-install.yaml

helm upgrade --install agentgateway-crds oci://cr.agentgateway.dev/charts/agentgateway-crds \
  --version v1.8.1 --namespace agentgateway-system --create-namespace --wait
helm upgrade --install agentgateway oci://cr.agentgateway.dev/charts/agentgateway \
  --version v1.8.1 --namespace agentgateway-system --wait --timeout 10m
```

Save this as `gateway.yaml` and apply it. The Gateway is `public` in its own namespace `gateway`, and admits
`ListenerSet`s from the namespace `varco`, where Varco will be installed:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: gateway
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: public
  namespace: gateway
spec:
  gatewayClassName: agentgateway
  # Varco publishes each host through a ListenerSet in its own namespace.
  allowedListeners:
    namespaces:
      from: All
  listeners:
    - name: http
      port: 80
      protocol: HTTP
      allowedRoutes:
        namespaces:
          from: Same
```

```sh
kubectl apply -f gateway.yaml
kubectl -n gateway wait gateway/public --for=condition=Programmed --timeout=120s
```

> The narrower form, `from: Selector` with `matchLabels: {kubernetes.io/metadata.name: varco}`, is the one
> to prefer: only the namespace of Varco can attach routes. `from: All`, used above, lets every namespace.

### Which Gateway to choose

**If you already run one of the two, keep it.** Everything Varco offers works with both: Protected and Public APIs, rate limits,
calls from the browser, external Backends, traffic and recorded calls. **If you start from nothing, agentgateway has fewer
parts**: it checks the Keys by itself. What differs:

| | agentgateway | Envoy Gateway |
|---|---|---|
| Who checks the Keys | The Gateway | The verifier, a service of Varco, asked at every request |
| With every service of Varco down | Keys go on working | Protected APIs refuse everything until the verifier is back |
| Last day a Key was used | With `verifier.enabled` | Always |
| How many proxies there are | Counted | Counted with `proxyNamespace` |
| Traffic | Every figure | No number for the requests over a limit that each replica counts |
| Recorded calls | With the Consumer and the path the Backend received | Without them; a large answer can stall for some seconds if the recorder hangs |
| Kubernetes, for the versions above | 1.32 to 1.37 | 1.34 to 1.37 |

The reasons and the measures are in [Limits in detail](docs/limits.md#envoy-gateway).

### Envoy Gateway

Instead of agentgateway. Its own definitions come from a chart apart, so that those of the Gateway API stay the ones above:

```sh
helm template eg-crds oci://docker.io/envoyproxy/gateway-crds-helm --version v1.10.1 \
  --set crds.gatewayAPI.enabled=false --set crds.envoyGateway.enabled=true | kubectl apply --server-side -f -
helm upgrade --install eg oci://docker.io/envoyproxy/gateway-helm --version v1.10.1 \
  --namespace envoy-gateway-system --create-namespace --skip-crds \
  --set config.envoyGateway.extensionApis.enableBackend=true --wait --timeout 10m

kubectl apply -f - <<'YAML'
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: envoy
spec:
  controllerName: gateway.envoyproxy.io/gatewayclass-controller
YAML
```

Then make the Gateway above with `gatewayClassName: envoy`. `enableBackend` is only for APIs whose backend is outside
the cluster. In the values of Varco the class is `name: envoy` with `driver: envoy-gateway` and
`proxyNamespace: envoy-gateway-system`, where Varco counts the proxies, and `probeAddress` is the
Service that Envoy Gateway made for the Gateway, followed by `.envoy-gateway-system.svc`:

```sh
kubectl -n envoy-gateway-system get service -o name \
  -l gateway.envoyproxy.io/owning-gateway-namespace=gateway,gateway.envoyproxy.io/owning-gateway-name=public
```

What is different from agentgateway:

- **The keys are checked by the verifier**, a small service of Varco that the chart installs in two replicas. Envoy asks
  it at every request to a protected API. While none of its pods is ready, protected APIs refuse everything; the panel
  can be down. The keys travel to it over TLS, with a certificate that Varco makes and renews for this alone: the one of
  your hosts, for example from Let's Encrypt, stays yours, and Varco does not read or change it.
- All the protected APIs of a Gateway share one `SecurityPolicy`, and each host has a route that never answers, named
  `….hold`: they keep open connections, such as WebSockets, when other APIs come and go. Do not delete them.
- [The limits](docs/limits.md#envoy-gateway) are its own.

**OIDC provider.** Any provider that supports the authorization code flow with PKCE and publishes its
discovery document (`<issuer>/.well-known/openid-configuration`). Register a **confidential client** with:

- the redirect URI `<publicURL>/auth/callback`, exactly (`publicURL` is set below);
- the claim `email` with `email_verified: true` (Varco refuses an unverified email), and, if you want to give
  permissions to groups, a claim `groups` (and the `groups` scope, which Varco asks for when the provider
  lists it). The names of the claims can be changed in the configuration.

The issuer URL must be reachable **from the Varco pod and from the browser of the person logging in**, with the
same name. Save the client secret in a file named `oidc-client-secret`.

Only Dex over plain `http` was tried (see [the k3d appendix](docs/install-k3d.md)). A provider behind a private
CA needs `config.oidc.caBundle`.

## Install

The image and the chart are public on `ghcr.io`: there is no account to make and nothing to log in to. Create the
namespace and the secret of the OIDC client (its value in the file `oidc-client-secret`, nothing else in it):

```sh
kubectl create namespace varco
kubectl -n varco create secret generic varco-oidc --from-file=clientSecret=./oidc-client-secret
```

Keep `oidc-client-secret` out of git, and delete it when you are done. Save the
configuration as `values.yaml`. `publicURL` is the address of the panel: for the `port-forward` of the next
section it is `http://localhost:8080`. `issuerURL` is that of your provider:

```yaml
config:
  publicURL: http://localhost:8080
  oidc:
    issuerURL: https://id.example.com
    clientID: varco
  gatewayClasses:
    - name: agentgateway
      driver: agentgateway
      gateways:
        - namespace: gateway
          name: public
          # The name the Gateway answers on inside the cluster: Varco sends a request
          # without a key to it, and an API is Ready only if that gets a 401.
          probeAddress: public.gateway.svc
          hosts:
            - name: api.example.test
              protocol: HTTP
oidcClientSecret:
  name: varco-oidc
```

Every other field has a default (the chart README lists them). A wrong value fails at `helm install` with the
field and the reason. Install:

```sh
helm repo add varcogateway https://mattia33011.github.io/varcogateway
helm repo update varcogateway
helm install varco varcogateway/varco --version 0.6.0 -n varco -f values.yaml
kubectl -n varco rollout status deployment/varco
kubectl -n varco logs deployment/varco
```

`helm search repo varcogateway --versions` lists the versions. The same chart is also the OCI package
`oci://ghcr.io/mattia33011/charts/varco`: `helm install varco oci://ghcr.io/mattia33011/charts/varco --version 0.6.0 ...`.

The log shows `configuration loaded`, `database open`, `gateway available` for each Gateway of the
configuration and `Starting workers`. Varco does not start with a configuration it cannot read: the log says
which field.

**Who can use the panel.** The chart makes two Roles, `varco-read` and `varco-edit`, and binds them to nobody.
You bind them to the people of your provider, with the prefix of `config.oidc.claimPrefix` (`oidc:` by
default) in front of the email and of the group:

```sh
kubectl -n varco create rolebinding varco-edit-alice --role=varco-edit --user='oidc:alice@example.com'
kubectl -n varco create rolebinding varco-read-ops --role=varco-read --group='oidc:ops'
```

A person with no binding signs in and sees "No access", with the name and groups Varco saw.

## HTTPS hosts

A host of the configuration with `protocol: HTTPS` is served on port 443 of the Gateway, with a certificate
that **you** provide: Varco does not issue, renew or write certificates, and it never reads the Secret. You put
the certificate in a `Secret` of type `kubernetes.io/tls` (`tls.crt` with the whole chain, leaf first, and
`tls.key`) **in the namespace of Varco**, and name it in the configuration:

```yaml
          hosts:
            - name: api.example.test
              protocol: HTTPS
              certificateSecret: api-example-test
```

How the Secret comes to exist is up to you. [cert-manager](https://cert-manager.io) is the usual way, and it is
a prerequisite you bring (the chart does not install or configure it): a `Certificate` for the host, in the
namespace of Varco, with `secretName: api-example-test`, renews the Secret by itself. Without cert-manager,
create the Secret with your own tools:
`kubectl -n varco create secret tls api-example-test --cert=tls.crt --key=tls.key`. The Secret is in the same
namespace as the `ListenerSet` that points at it, so no `ReferenceGrant` is involved. The Gateway (not Varco)
needs to be allowed to read Secrets there; for agentgateway that is its own permission.

Varco looks at what the Gateway **serves**, the only truth: a certificate that has expired, is for another
name or comes from an authority nobody trusts leaves every status of the Gateway good, so only a client can see
it. The check is a TLS connection to `probeAddress` (port 443, or `probePort`) that asks for the name of the
host, and it verifies the name, the dates and the chain against the system authorities and, if you set it,
`config.probe.caBundle` (a PEM bundle of a private authority; put intermediate certificates in `tls.crt`, not
here). When the check fails, **every API of the host** goes to `Error` with `certificateInvalid` and a message
that says what is wrong (expired on a date, for another name, an authority that is not trusted) and which
Secret to fix. Nothing is taken away: routes and policies stay, a request without a Key is still refused, and a
Key still works for a client that does not verify. When the certificate is fixed the APIs are `Ready` again at
the next check, with no deploy. A Secret that is missing or that the Gateway cannot read is told the same way,
from the status of the `ListenerSet`.

- A Protected API is `Ready` only after a request without a key got a 401 **on a connection whose certificate
  verified**; the request is sent whatever the certificate is, so the protection is judged by the answer and a
  route that answers without a key is still taken away. The request goes at every round of the controller (every
  30 seconds at most).
- A Public API has no such request, and Varco does not call a Public API's backend to look at a certificate: it
  makes only the TLS handshake, **once per host** in an interval, however many APIs the host has. It is `Ready`
  only after a handshake whose certificate verified.
- The interval is `config.probe.certificateIntervalSeconds`: 60 by default, 10 at least, with a little jitter.
  Detection takes up to about one interval, and an API in error is looked at again within the interval.
- Before a certificate expires the panel warns, once per host over the list and on the page of each API: when less
  than a sixth of its life is left, and at most 14 days before (for one of 90 days, all of the last 14). A certificate
  that renews by itself should never get there. The APIs stay `Ready` until it has expired.
- Not there: another port than 443 or the standard one, and `probePort` applies to every host of the
  Gateway, so a Gateway with HTTP and HTTPS hosts needs both on their standard ports for the check to reach them.

## Open the panel

Nothing is exposed by the chart: it makes a `ClusterIP` Service. To try it, forward a local port to it:

```sh
kubectl -n varco port-forward service/varco 8080:80
```

and open <http://localhost:8080>. For this to work, three things must agree:

- `config.publicURL` is `http://localhost:8080`, the address in the browser. Varco accepts requests only on
  that address, and the login cookie belongs to that name: **use `localhost`, not `127.0.0.1`**, and the same
  port on both sides.
- the redirect URI registered at the provider is `http://localhost:8080/auth/callback`;
- your browser can reach the issuer URL.

The port-forward is tied to one pod: if the pod restarts (an upgrade, a new configuration) run it again. To
serve the panel to other people, expose the Service with your Gateway or Ingress on its real address, change
`publicURL` and the redirect URI to it, and prefer `https`: with `http` outside `localhost` Varco warns in the
log, and the cookie is not marked `Secure`.

## A first API

Expose a small Service, protect it with a Key, and call it. Every step makes a resource you can also read with
`kubectl -n varco get apis,consumers,keys`.

### 1. Start something to call

A small Service that answers with what it receives.

```sh
kubectl -n varco create deployment echo --image=traefik/whoami:v1.11.0 --port=80
kubectl -n varco expose deployment echo --port=80
```

### 2. Create the draft

Sign in with a person who has `varco-edit`. Choose **New**, name it `orders` and choose **Create draft**. Nothing
is exposed yet.

### 3. Say where it answers and where it goes

A draft has two open ends. Choose **Set the address**, fill in these fields, then **Save draft**.

| Field | Value |
|---|---|
| Gateway | `gateway/public` |
| Host | `api.example.test` |
| Path prefix | `/orders` |
| Service name | `echo` |
| Service port | `80` |
| Protection | Protected |

Varco looks for the Service in its own namespace. Another namespace must be listed in `backendNamespaces`.

### 4. Deploy it

Choose **Deploy**. The API is Waiting for a few seconds, then Ready: the Gateway answered 401 to a call without a
Key.

### 5. Create a Key

Under **Who has a Key**, choose **Add key**, name the Consumer `shop` and choose **Create key**. Copy the Key
(`vk_...`): it is shown once. Under **Manage** it is Waiting for a few seconds, then Active.

### 6. Call it

Reach the Gateway from your computer, and leave this running in another terminal:

```sh
kubectl -n gateway port-forward service/public 8081:80
```

With Envoy Gateway the Service has [another name](#envoy-gateway), in the namespace `envoy-gateway-system`.

Without a Key, the answer is 401:

```sh
curl -i -H 'Host: api.example.test' localhost:8081/orders
```

With the Key, it is 200:

```sh
curl -i -H 'Host: api.example.test' \
  -H "Authorization: Bearer $KEY" \
  localhost:8081/orders
```

The Backend answers, and does not see the Key.

### 7. Revoke the Key

Choose **Manage** beside `shop`, then **Revoke**, and the same call gets a 401. A revoked Key is gone for good.

**Remove access** stops one Consumer calling this API. Deleting a Consumer revokes all its Keys. **History** shows
who did what in the panel.

## Manage it from an AI assistant

A skill teaches Claude Code, and other assistants that read skills, to inspect and manage Varco with your `kubectl`:

```sh
npx skills add mattia33011/varcogateway
```

Add `-g` to have it in every project. Then ask, for example, "why is the API `orders` in error?" or "give `shop` access
to `orders`". [What it does and what it needs](docs/using-varco.md#from-an-ai-assistant).

## Upgrade, data and backup

```sh
helm upgrade varco oci://ghcr.io/mattia33011/charts/varco --version <new> -n varco -f values.yaml
```

The panel says at the bottom left when a newer version exists (`config.updates.check: false` turns the check off).

`helm upgrade` also updates the CRDs (Helm never deletes them). The pod is replaced (strategy `Recreate`, one
replica: a few seconds without the panel, unless there is [more than one](deploy/chart/README.md#more-than-one-replica); the APIs keep answering). A change of `config` restarts the pod by
itself. [What was seen during an update, and the way back](docs/limits.md#updating-varco). The client secret of the provider is read once at startup and is not watched: after rotating it run
`kubectl -n varco rollout restart deployment/varco`. Restart the `port-forward` after a restart.

Varco keeps **one SQLite file** on the volume (`/var/lib/varco/varco.db`, claim `varco`): panel sessions and the
history. APIs, Consumers and Keys are in the cluster. Losing the file costs a new login for everybody and the
history. There is no automatic backup: if you want the history, copy the file (or snapshot the volume) with
your usual tools while nothing writes, for example after `kubectl -n varco scale deployment/varco --replicas=0`.
This is the default, with one replica. With a PostgreSQL of yours Varco runs in two replicas, and an update does not
interrupt the panel: [More than one replica](deploy/chart/README.md#more-than-one-replica).

Close every session with `kubectl -n varco exec deployment/varco -- varco -config /etc/varco/config.yaml sessions revoke --all`.

## Uninstall

The order matters. Varco removes what it generated (routes, `ListenerSet`s, policies, the Key ConfigMaps) with
finalizers, so the APIs and Consumers must be deleted **while Varco is still running**.

1. Delete every API and Consumer, and wait:

   ```sh
   kubectl -n varco delete apis --all --wait --timeout=120s
   kubectl -n varco delete consumers --all --wait --timeout=120s
   kubectl -n varco get apis,consumers,keys,httproutes,listenersets,agentgatewaypolicies,agentgatewaybackends,configmaps
   ```

   With Envoy Gateway ask for `securitypolicies,backendtrafficpolicies,backends.gateway.envoyproxy.io` in place of the two of agentgateway.
   Only `kube-root-ca.crt` and the `varco` configuration should be left. Calls to the API now get 404.
2. Uninstall the chart:

   ```sh
   helm uninstall varco -n varco
   ```

   This removes the Deployment, the Service, the configuration, the permissions and the two Roles. It **keeps**
   the four CRDs and the claim `varco` (they hold the data), and the people's role bindings, which you made
   and now point to nothing. Installing again with the same release name and namespace picks the claim and the
   CRDs up, and with them the database.
3. To remove the rest for real:

   ```sh
   kubectl delete crd accessrequests.varcogateway.dev apis.varcogateway.dev consumers.varcogateway.dev keys.varcogateway.dev
   kubectl -n varco delete pvc varco
   kubectl delete namespace varco
   ```

Warnings:

- **If you uninstall with APIs left**, the generated routes and policies stay and **go on protecting** (a call
  without a key is still 401, a key still gets 200), but nobody revokes a key or applies a change until Varco
  runs again. To fix it, install the chart again with the same name and namespace and delete the APIs, or
  delete the generated resources yourself (they are owned by the APIs and named `varco-<api>-...`).
- **Do not delete a CRD by hand while Varco has APIs.** It stays `Terminating` and the APIs keep their
  finalizer; installing or upgrading the chart makes Varco run, take each API down, and the CRD goes.
- **Do not delete the namespace while Varco runs and APIs exist**: the controller and its permissions go with
  it, so nothing can release the finalizers. Delete the APIs first. (The chart README says this was not tried.)

## Security and limits

What Varco protects, what it does not, and what was tested. The measurements behind this page are in
[Limits in detail](docs/limits.md).

### Know this before production

| What can happen | What to do |
|---|---|
| Someone else's policy can open a protected API for a few milliseconds, until Varco takes the route away. | Limit who can write policies on your Gateway. |
| With several proxy replicas, more requests than the rate limit get through. | Each replica counts on its own: 5 per minute with 4 replicas is up to 20. For a limit in total, give Varco a [store](deploy/chart/README.md#a-store-for-the-rate-limits), such as Valkey. |
| With Envoy Gateway, Protected APIs refuse every request while no pod of the verifier is ready. | Keep its two replicas. The chart puts them on different nodes when there is more than one. |
| An API with an external Backend makes the proxy open connections. | Limit what the proxy can reach with a NetworkPolicy. |
| Not tried: Gateways other than agentgateway and Envoy Gateway, OIDC providers other than Dex. | Try your own setup before you depend on it. |

### People and permissions

Varco has no roles of its own. People sign in with OIDC, and Kubernetes decides what each one may do, on every
request.

The browser holds only an opaque session cookie, for 8 hours. The chart gives Varco no wildcard permission, and
Varco writes only in its own namespace. Every rule and its reason are in the
[chart README](deploy/chart/README.md#permissions).

### Keys

A Key is shown once. Varco keeps only a hash, in the cluster, and the Gateway checks it. The panel and the log never
show a Key again.

A Key may have an expiry, which is enforced **also while Varco is not running**. A Key pasted in a test request goes through Varco once and is not kept.
[More on Keys](docs/limits.md#keys).

### Policies of others

Varco never edits or deletes a policy it does not own. If one could open a protected API, Varco takes its own route
away and puts the API in Error, with `foreignPolicy` and the name of the policy.
[What we measured](docs/limits.md#policies-of-others).

### Changing the address

Varco writes the new route beside the old one, and removes the old one only once the new one is verified. Both
answer for at least 10 seconds, and the same Keys work on both.

Varco keeps no Key, so it cannot try a valid one on the new address. It checks the status of the Gateway and
the 401 without a Key. [What we measured](docs/limits.md#changing-the-address).

### Rate limit

The limit is for the whole API, per second or per minute. After it, the Gateway answers 429. A request without a
valid Key gets 401 and does not use the limit up. [What we measured](docs/limits.md#rate-limit).

Each replica of the proxy counts on its own. For one limit in total, give the chart the address of a store with the protocol
of Redis, such as Valkey ([how](deploy/chart/README.md#a-store-for-the-rate-limits)). When the store does not answer,
requests pass and each replica counts on its own again. [In detail](docs/limits.md#in-total-with-a-store).

### External Backends

Varco sends no credentials to the host, and the Key of the caller does not reach it. TLS is on by default and checks
the certificate.

Varco refuses localhost, loopback and link-local addresses, but accepts private ranges. That is not a defence
against SSRF. [What we measured](docs/limits.md#external-backends).

### Backends, metrics and traffic

Varco tells you when a Service has no ready endpoints. It does not check external hosts, and "ready" is what Kubernetes
says: it does not call the Backend.

Varco works without Prometheus. With one, it shows the traffic of each API, and it can expose
[metrics of its own](deploy/chart/README.md#metrics-and-dashboard), with a dashboard for Grafana. Both are off by
default.

It can also [record the calls of an API](docs/using-varco.md#see-the-calls) for 15 minutes, with headers and bodies. It is off by default too,
because it shows the bodies as they are and lets Varco write policies for the Gateway. The copies travel over TLS.

### History

The history records what was done in the panel, and who signed in. It is not a security log: `kubectl` and GitOps
changes are not in it.

## More documentation

- [`docs/using-varco.md`](docs/using-varco.md): how to use the panel, access requests, `kubectl` and GitOps, and
  what to do when an API is in error.
- [`docs/limits.md`](docs/limits.md): the limits in detail, with what was measured and what was not tried.
- [`docs/dedicated-hosts.md`](docs/dedicated-hosts.md): why a host given to Varco must be served by nothing else.
- [`docs/install-k3d.md`](docs/install-k3d.md): everything above on a local k3d cluster, from nothing.
- [`deploy/chart/README.md`](deploy/chart/README.md): the chart, its values, the permissions, upgrade and uninstall.
- [`docs/release.md`](docs/release.md): how a release works.
- [`dev/cluster/README.md`](dev/cluster/README.md): the development cluster (Italian).
- [`docs/adr/`](docs/adr/) (decisions, Italian), [`GLOSSARY.md`](GLOSSARY.md) (vocabulary, Italian),
  [`docs/research/`](docs/research/) (the research behind them, Italian).
