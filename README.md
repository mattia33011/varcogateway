# Varco

Varco is a panel and a controller that manage APIs, Backends, Consumers and Keys on the Kubernetes
[Gateway API](https://gateway-api.sigs.k8s.io/), and protect APIs with Keys. You describe an API in the
panel (an address, a Backend, public or protected), deploy it, and Varco creates the routes and the policies
that the Gateway implementation needs. People sign in with your OIDC provider, and what they may do is decided
by Kubernetes RBAC in the namespace of Varco.

Varco is not a Gateway: it drives one you already run. It is not an identity provider, it does not issue
tokens for end users, and it does not keep your configuration in a database: the APIs, Consumers and Keys are
Kubernetes resources, so they work with `kubectl` and GitOps too. The database only holds panel sessions and
the history.

**Status: pre-release.** The first version is `0.1.0-rc.3`. There are no stable releases yet, the packages are
private, and the features listed under [Limits](#security-and-limits) are not there. License:
[Apache-2.0](LICENSE).

- [Requirements](#requirements)
- [Install](#install)
- [Open the panel](#open-the-panel)
- [A first API](#a-first-api)
- [Upgrade, data and backup](#upgrade-data-and-backup)
- [Uninstall](#uninstall)
- [Security and limits](#security-and-limits)
- [More documentation](#more-documentation)

## Requirements

What was tried is what is listed; other versions may work but nobody has checked.

| What | Tried | Notes |
|---|---|---|
| Kubernetes | 1.35 (k3s v1.35.5 on k3d) | The chart accepts 1.30 or later. |
| Helm | 4.3 | Needed to pull a chart from an OCI registry (3.8 or later). |
| Gateway API CRDs | v1.6.1, standard channel | 1.5 or later: Varco needs `ListenerSet`. |
| Gateway implementation | agentgateway v1.8.1 | The only one Varco drives for protected APIs. |
| OIDC provider | Dex v2.46.1 | See below: nothing else was tried. |
| Storage | a default `StorageClass` | One 1 GiB `ReadWriteOnce` volume for the database. |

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
> to prefer, and it works from `0.1.0-rc.2`. `from: All`, used above, works with every version: with
> `0.1.0-rc.1` it is the only one that does, because a deploy to a Gateway with `from: Selector` stays
> `Waiting` with `list the namespaces: no kind is registered` in the log.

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

The image and the chart are published on `ghcr.io` as private packages (the repository is private), so you
need a pull secret and to log in to the registry. This is needed **only while the packages are private**: with
public packages skip the token and the `imagePullSecrets`.

Make a token: a personal access token (classic) of a person who can read the package, with **only** the scope
`read:packages` (GitHub, Settings, Developer settings). Put it in a file `ghcr-token`, nothing else in it.
`<user>` is the GitHub user of the token. `HELM_REGISTRY_CONFIG` points to a file made for this one login, so
that the pull secret holds no other credential:

```sh
kubectl create namespace varco

export HELM_REGISTRY_CONFIG="$PWD/ghcr-docker-config.json"
helm registry login ghcr.io -u <user> --password-stdin < ghcr-token
kubectl -n varco create secret generic ghcr --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson="$HELM_REGISTRY_CONFIG"

kubectl -n varco create secret generic varco-oidc --from-file=clientSecret=./oidc-client-secret
```

Keep `ghcr-docker-config.json` and `ghcr-token` out of git, and delete them when you are done. Save the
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
imagePullSecrets:
  - name: ghcr
```

Every other field has a default (the chart README lists them). A wrong value fails at `helm install` with the
field and the reason. Install:

```sh
helm repo add varcogateway https://mattia33011.github.io/varcogateway
helm repo update varcogateway
helm install varco varcogateway/varco --version 0.2.0 -n varco -f values.yaml
kubectl -n varco rollout status deployment/varco
kubectl -n varco logs deployment/varco
```

`helm search repo varcogateway --versions` lists the versions. The same chart is also the OCI package
`oci://ghcr.io/mattia33011/charts/varco`: `helm install varco oci://ghcr.io/mattia33011/charts/varco --version 0.2.0 ...`.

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
- Not there: a warning before the certificate expires (a certificate that is about to expire is `Ready`
  until it has), another port than 443 or the standard one, and `probePort` applies to every host of the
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

This is the panel; every step is a resource you can also read with `kubectl -n varco get apis,consumers,keys`.
You need a Service to call: the one below answers with what it receives.

```sh
kubectl -n varco create deployment echo --image=traefik/whoami:v1.11.0 --port=80
kubectl -n varco expose deployment echo --port=80
```

1. Sign in with a person who has `varco-edit`. **New API**, name `orders`, **Create draft**.
2. **Configuration**: Gateway `gateway/public`, Host `api.example.test`, Path prefix `/orders`, Service name
   `echo`, Service port `80`, Protection **Protected**. **Save draft**. (The Service is looked up in the
   namespace of Varco unless you write another, which must be in `backendNamespaces`.)
3. **Deploy**. The API goes `Waiting`, then `Ready` after a few seconds, when the Gateway answers 401 to a
   request without a key.
4. **Access**, **Add key**, a name for the Consumer (`shop`), **Create key**. The key (`vk_...`) is shown
   once: copy it, then **Done**. In the Key list it is `Waiting` for a few seconds and then `Active`.
5. Call it. Reach the Gateway with a port-forward, in another terminal:

   ```sh
   kubectl -n gateway port-forward service/public 8081:80
   ```

   ```sh
   curl -i -H 'Host: api.example.test' localhost:8081/orders                                     # 401
   curl -i -H 'Host: api.example.test' -H "Authorization: Bearer $KEY" localhost:8081/orders     # 200
   ```

   The backend answers, and does not see the key.
6. **Revoke** the key in **Access**: the same call is a 401 at once.

A revoked key is gone for good. **Remove access** stops one Consumer calling the API; deleting a Consumer
revokes its keys. **History** shows who did what in the panel.

## Upgrade, data and backup

```sh
helm upgrade varco oci://ghcr.io/mattia33011/charts/varco --version <new> -n varco -f values.yaml
```

`helm upgrade` also updates the CRDs (Helm never deletes them). The pod is replaced (strategy `Recreate`, one
replica: a few seconds without the panel; the APIs keep answering). A change of `config` restarts the pod by
itself. The client secret of the provider is read once at startup and is not watched: after rotating it run
`kubectl -n varco rollout restart deployment/varco`. Restart the `port-forward` after a restart.

Varco keeps **one SQLite file** on the volume (`/var/lib/varco/varco.db`, claim `varco`): panel sessions and the
history. APIs, Consumers and Keys are in the cluster. Losing the file costs a new login for everybody and the
history. There is no automatic backup: if you want the history, copy the file (or snapshot the volume) with
your usual tools while nothing writes, for example after `kubectl -n varco scale deployment/varco --replicas=0`.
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

   Only `kube-root-ca.crt` and the `varco` configuration should be left. Calls to the API now get 404.
2. Uninstall the chart:

   ```sh
   helm uninstall varco -n varco
   ```

   This removes the Deployment, the Service, the configuration, the permissions and the two Roles. It **keeps**
   the three CRDs and the claim `varco` (they hold the data), and the people's role bindings, which you made
   and now point to nothing. Installing again with the same release name and namespace picks the claim and the
   CRDs up, and with them the database.
3. To remove the rest for real:

   ```sh
   kubectl delete crd apis.varcogateway.dev consumers.varcogateway.dev keys.varcogateway.dev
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

- **Permissions.** The chart gives Varco's ServiceAccount what it needs and no wildcard; it writes only in its
  own namespace, and reads Gateways, Services and, cluster wide, routes and namespaces (to know who else uses a
  host). Every rule and its reason are in the [chart README](deploy/chart/README.md#permissions).
- **People.** Varco has no roles of its own. It signs a person in with OIDC and asks Kubernetes
  (`SubjectAccessReview`) what that person may do, on every request. The browser holds only an opaque session
  cookie (`HttpOnly`, `SameSite=Lax`, 8 hours, no refresh token).
- **Keys** are shown once, at creation. Varco keeps only a hash, in the cluster, and the Gateway checks it; the
  panel and the log never show a Key.
- **The history is not a security log.** It records what was done through the panel and the sign-ins, not
  `kubectl` or GitOps changes.
- **The packages are private** and the pull secret holds a token: give it `read:packages` only.
- **Changing the address.** A new deploy that changes the Gateway, host or path prefix writes a new route and
  policy beside the old ones, and removes the old ones only once the new ones are verified (statuses good and, for
  a protected API, a request without a key answered 401); the panel shows the previous address meanwhile, and for
  at least the settling time (10 seconds) both answer. If the preparation fails, the old address keeps answering
  without a time limit and the API is in error: deploy again, or withdraw it to remove both. Keys and Accesses
  apply to both. A change of protection at the same address goes policy first towards Protected, route first
  towards Public. The value of a Key is never held, so the controller cannot send a request with a valid Key
  to the new address: what it checks is the status of the Gateway and the 401 without a key. Measured on k3d
  with agentgateway 1.8.1, over 16 changes in two runs (prefix, host, both) with a valid Key sent every 5 ms to both addresses:
  the old address answered 200 until it was removed, and the new one 404 then 200; in 1 change out of 16 the new
  address answered 401 for about 30 ms before its first 200 (the route is in effect a moment before its policy,
  and the host refuses what has no policy), and never after. Several proxy replicas and a change of
  Gateway on a real cluster were not tried. The protocol belongs to the host in the configuration, so an API that
  moves between an HTTP and an HTTPS host is a change of host like any other, with two versions.
- **Policies of others.** A policy that Varco does not own can open a protected API, and Varco never edits or
  deletes it: it takes its own route away and puts the API in error (`foreignPolicy`, naming the policy) until
  the policy is gone. Tried on k3d with agentgateway 1.8.1 (74 cases, requests every 5 ms, see
  [the research](docs/research/agentgateway.md)): only `apiKeyAuthentication` that does not refuse (for example
  `Permissive`) opens a route, on the route itself, on the `ListenerSet` or on the `Gateway` with
  `strategy.inheritance: Override`; a `PreRouting` `transformation` on the Gateway or the `ListenerSet` that sets
  the `Authorization` header opens it too. Basic, JWT, `extAuth`, `directResponse`, `authorization`, CORS, headers,
  timeouts, a rate limit and a policy on one named rule of the route never let a request without a Key through (some close more),
  so they are not conflicts. A policy more recent than the one of Varco, on the same field, loses and is ignored.
  A selector of Gateways by labels is treated as a conflict even when the labels do not match, because Varco does
  not see the labels of the Gateway. Not tried: a working `extProc` or `extAuth` server (a `PreRouting` one is
  assumed to conflict), several proxy replicas. Window: a policy of others created while an API is
  deployed can let a request without a Key through until the route is taken away. A watch of its own for these
  policies takes the route away without waiting for the reconciliation of the API. Measured over 30 runs in two series (10 and 20 runs; 12,481 requests without a Key every 5 ms; `Override` on the
  Gateway with `Permissive`, one API, an idle k3d): 4 requests got a 200, in 2 runs of 30, each time 2
  requests 7 to 8 ms apart (the first 18 and 26 ms after the policy was created); in the other 28 runs none.
  The route was deleted 7 to 27 ms after the policy (median 18 to 20 ms) and the proxy answered 404 from 24 to 40
  ms after it (median 14 ms later than the deletion in the second series). So the window is a few milliseconds
  in some runs and not seen in most, and it is not zero: it is a race between the proxy applying the policy and the
  deletion of the route reaching it. Before the watch of its own, with a busy reconciliation, the route was
  taken away 65-80 ms after the policy, and under load a 200 lasted about 200 ms. A loaded Varco or API server
  makes it longer. A request that the proxy answers with a 401 from a backend (open route, backend that says 401 itself) is
  told apart from the refusal of the Gateway by the body (`authentication failed`); a backend that says exactly
  that is not.
- **Rate limit.** An API may have a limit of a number of requests per second or per minute for the whole API
  (`rateLimit` in the draft, **Configuration** in the panel); none by default, and an API without it behaves as
  before. On agentgateway it is a local limit in a policy of its own on the route, `<route>-limit`, beside the
  policy of the Keys, for Protected and Public APIs and for both routes of an address change. **It counts per
  replica of the proxy**: each replica has its own counter, so with several replicas more requests than the limit
  get through in total (the panel says so, from the `rateLimitPerReplica` capability that `GET /api/v1/gateways`
  returns). No burst is set: with a limit of N, N requests pass, then 429 (body `rate limit exceeded`) until
  the counter refills. The Gateway checks the Key first: a request without a valid Key gets 401 whether or not the
  limit is spent, and does not use it up, so the check without a key that Varco makes is never answered 429 (and if
  a Gateway did, with its own body, Varco waits and tries again; a 429 with another body is taken as a route
  that is open to a backend). A policy of others that only sets a rate limit is not a conflict. Measured on k3d
  with agentgateway 1.8.1, one proxy replica (`dev/cluster/e2e.sh`, `TestRateLimitOnAgentgateway`): with 5 per
  second, 12 requests in 23 ms with a Key were answered 200 five times and then 429 seven times, and one
  request every 330 ms (3 per second) was answered 200 12 times out of 12; 30 requests without a Key while the
  counter was empty were all 401, and 40 of them did not take anything from the next 5; with 3 per minute a Public
  API answered 200 twice and then 429 in a burst of 8 (the counter was not new); removed, 60 requests in 68 ms
  were all 200 and the policy was gone; during an address change with 4 per second, requests every 5 ms to both
  addresses (about 21 to 27 seconds, three runs) each address answered 200 four times per second and 429 otherwise, and
  nothing without a Key was answered 200 or 429. Not tried: several proxy replicas, a global limit, a limit
  per Consumer, a burst, and the moments after a deploy before the Gateway has applied the limit policy (a new
  route can answer for a short time without a limit).
- **External backends.** An API can go to a host outside the cluster (a name or an IPv4 address, and a port)
  instead of a Service (`backend.type: external` in the draft, **Configuration** in the panel). It is offered by
  the `agentgateway` driver (capability `externalBackends`); on a Gateway whose driver lacks it, such as `core`,
  the deploy is refused with `capabilityUnsupported` on `backend.type`. The driver writes an
  `AgentgatewayBackend` (`<route>-backend`, a static host and port, with the `tls` policy when TLS is on) before the
  route and removes it after the route, in the same order and with the same finalizer as the other generated
  resources, for both routes of an address change; going back to a Service removes it. **Varco keeps no
  credentials for the host and sends none**: no authentication to the upstream and no provider keys; the Key of
  the caller is checked by the Gateway and does not reach the host. The host sees its own name as `Host`.
  TLS is on by default and checks the certificate against the system authorities and the name of the host; no
  other trust setting is offered (no CA of its own, no client certificate, no skipping the check).
  **This lets whoever can write an Api make the proxy open connections.** Varco refuses `localhost`, loopback,
  `0.0.0.0/8`, link-local (`169.254.0.0/16`, where the metadata of a cloud usually is) and names that end in a
  number but are not a whole IPv4 address, in the panel, at deploy and in the controller; it accepts private
  ranges and names of the cluster (they are where most backends are, and a Service of another namespace can be
  reached this way, outside `backendNamespaces`). That is not a defence against SSRF: limit what the proxy can
  reach with a NetworkPolicy. IPv6 addresses are not offered. Varco does not check that the host answers: a Protected
  API is ready and refuses a request without a Key with 401 whatever the host does (the Gateway asks for the Key
  before it connects), and a request with a Key gets a 503 from the Gateway when the host does not resolve
  or does not accept the connection; the panel says "Varco does not check that the host answers" and no probe is
  made. Measured on k3d with agentgateway 1.8.1
  (`TestExternalBackendsOnAgentgateway`, a Service of another namespace by its DNS name as the host): 401 without
  a Key, 200 from the host with one; Service to host and back with requests every 5 ms, 1,458 and 1,959 requests
  without a Key all 401, 1,457 and 1,952 with a Key all 200, no 5xx; a revoked Key 401; TLS on to a host that
  speaks plain HTTP 503 `upstream connection failed` (so TLS is attempted); a name that does not resolve 503
  `dns resolution failed`, with the API ready; withdraw and delete leave no backend. TLS to a real HTTPS host
  was tried once by hand (200); not in the automated test, which needs no internet. Not tried: Envoy Gateway,
  several proxy replicas, a host that is slow or resets connections.
- **HTTPS.** Served as in [HTTPS hosts](#https-hosts). Tried on k3d with agentgateway 1.8.1
  (`TestHTTPSOnAgentgateway`, certificates made by the test): a Protected and a Public API on an HTTPS host were
  `Ready` 15 to 19 seconds after the deploy; over TLS a request without a Key got 401 and one with a Key 200, and
  the same host on port 80 got 404. With the interval at 10 seconds (the least allowed), after the Secret was
  swapped for an expired certificate, one for another name, one of an unknown authority, an unreadable one, and
  after it was deleted, every API of the host was in `Error` `certificateInvalid` after 3 to 12 seconds (3 runs;
  two of them with all five cases), with route, policies and reservation in place; a client that
  does not verify still got 401 without a Key and 200 with one (not for an unreadable or deleted Secret: the
  Gateway makes no handshake then). A request without a Key was sent every 50 ms throughout: 1,753, 807 and 743
  requests, all 401 (11 and 14 got no answer while there was no certificate), none let in. With the Secret fixed the APIs
  were `Ready` again after 3 to 12 seconds, with no deploy (the generation and the deploy request of the Api
  unchanged). The numbers depend on the interval and on where the checks fall in it: with the default of 60
  seconds expect up to about a minute. Not tried: several proxy
  replicas, a wildcard certificate, ports other than 443, HTTP/2, a certificate rotated while many requests
  are made, cert-manager itself, a real public authority, Envoy Gateway. A change in the configuration that
  moves a host from HTTP to HTTPS, or to another Secret, is written to the `ListenerSet` in place (the route, the
  policy and the reservation stay); the in-place move of a host with deployed APIs was proved in the unit tests,
  not on a cluster. One replica only.

What was checked, and what was not: see [Install on k3d](docs/install-k3d.md). Not tried: a production OIDC
provider (only Dex), Gateway implementations other than agentgateway, other Kubernetes versions,
several Gateways, HTTPS beyond what the list above says.

## More documentation

- [`docs/using-varco.md`](docs/using-varco.md): how to use the panel, access requests, `kubectl` and GitOps, and
  what to do when an API is in error.
- [`docs/dedicated-hosts.md`](docs/dedicated-hosts.md): why a host given to Varco must be served by nothing else.
- [`docs/install-k3d.md`](docs/install-k3d.md): everything above on a local k3d cluster, from nothing.
- [`deploy/chart/README.md`](deploy/chart/README.md): the chart, its values, the permissions, upgrade and uninstall.
- [`docs/release.md`](docs/release.md): how a release and the private packages work.
- [`dev/cluster/README.md`](dev/cluster/README.md): the development cluster (Italian).
- [`docs/adr/`](docs/adr/) (decisions, Italian), [`GLOSSARY.md`](GLOSSARY.md) (vocabulary, Italian),
  [`docs/research/`](docs/research/) (the research behind them, Italian).
