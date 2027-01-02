# Limits in detail

What Varco does in the cases that matter for security, what was measured, and what was not tried. The short version
is in the [README](../README.md#security-and-limits).

## Permissions

The chart gives Varco's ServiceAccount what it needs and no wildcard; it writes only in its
own namespace, and reads Gateways, Services and, cluster wide, routes and namespaces (to know who else uses a
host). Every rule and its reason are in the [chart README](../deploy/chart/README.md#permissions).

## People

Varco has no roles of its own. It signs a person in with OIDC and asks Kubernetes
(`SubjectAccessReview`) what that person may do, on every request. The browser holds only an opaque session
cookie (`HttpOnly`, `SameSite=Lax`, 8 hours, no refresh token).

## Keys

Keys are shown once, at creation. Varco keeps only a hash, in the cluster, and the Gateway checks it; the
panel and the log never show a Key.

A Key may expire. Varco writes the date beside the hash, and what checks the Key refuses it from that moment, **also
while Varco is not running**: on agentgateway a policy of its own on the route, `<route>-expiry`, on Envoy Gateway the
verifier. A date that cannot be read refuses the Key. Varco then takes the hash away, as for a revoked one. Until it has,
agentgateway answers 403 `authorization failed` and not 401. Measured on k3d with Varco stopped (`TestKeysExpireWithoutVarco`):
the Key was refused within 0.2 seconds of its expiry, and no other Key was disturbed. What is left:

- **An expiry added or brought forward with `kubectl` while Varco is not running** reaches no Gateway until it runs again:
  it is Varco that writes the date where the Gateway reads it. A revocation waits for Varco too.
- The clock is that of the node of the proxy, or of the verifier. A WebSocket or a response that is open stays so past the expiry.
- On agentgateway, a policy of others on the Gateway that sets `authorization` with `inheritance: Override` turns the rule
  off (tried): an expired Key is then let in until Varco takes it away. A Key is still needed.

`config.keys.maxLifetimeDays` is a rule of the panel:
a Key made with `kubectl` can have any expiry, or none. The Kubernetes API refuses to postpone or remove the
expiry of a Key, whoever asks.

With environments, Varco gives each route only the hashes of the Keys of its environment, so the Gateway of
production refuses a Key of staging. A Key made with `kubectl` without `spec.environment` opens every
environment: only the panel asks for one. The Kubernetes API refuses to change it later. An API moved to a
Gateway of another environment is opened by the Keys of the new one.

The panel tells the **last day** a Key was used, to help decide whether an old one can go. The verifier writes it in the
status of the Key: the day alone, in UTC, with no history and no address. On Envoy Gateway it is always there. On
agentgateway it needs `verifier.enabled`, and nothing else depends on it: with the verifier gone every request went on
(`TestTheLastUseOfAKey`). What to know:

- A use is a request that the Gateway let in, a test request included, even if the rate limit or the Backend then refused it.
- "No use seen since" a day counts from when every Gateway of the Key tells its use. When one does not, the panel says so,
  and the Key may be in use.
- A use is lost if the verifier does not answer, or is killed before it has written it. On agentgateway a proxy tells the
  same Key again only after 10 minutes, so one used only in the first minutes of a day may show the day before.
- On agentgateway a pod of the cluster that knows the name of a Key, and not its value, can make it look used.
- Whoever can read the Keys with `kubectl` sees the day.

## Test requests

A test request goes through Varco with the Key that a person pasted. Varco keeps the Key, the headers, the query
and the bodies in memory for that request only: not in the log, the history or the database. The browser holds
the Key only in the page. The person chooses the path below the prefix, never the host or where the connection
goes. One request at a time for each person, 30 seconds, 64 KB sent and 256 KB read. On a host served over HTTP
the Key travels unencrypted inside the cluster, as it does for any caller, and the panel says so. The
certificate of an HTTPS host is always verified.

## Backends

An API with no ready endpoint behind its Service is still `Ready`: `Ready` is about the route and its protection.
Varco reads the `EndpointSlice`s at every round, 30 seconds at most, and reports what Kubernetes says. It does
not call the Backend. External hosts and Services of type `ExternalName` are not checked.

## Metrics and traffic

`/metrics` is off by default. It has no authentication and tells the names of APIs and hosts. It has a port and a
Service of its own, so that a NetworkPolicy can limit it.

The traffic of an API is read from Prometheus with a few fixed queries: the panel never sends a query. A person who can
see an API can see its traffic. The names of the metrics are those of agentgateway 1.8.1 and Envoy Gateway 1.10.1; another version
may change them, and the panel then says that there are no metrics. The requests that Varco sends to
check a Protected API are counted among those without a valid Key, about two a minute.

Prometheus does not count what a series already has when it first sees it. A series starts with the first answer of a kind
(a status, a reason) from each replica of the proxy: that one, and those before the next scrape, are missing from the figures. With 3
replicas just started, 11 of 30 errors of a Backend were shown; once each replica had answered with one, all were. It is so with every Gateway.

## Recorded calls

While a recording runs, the Gateway sends a copy of the calls to the recorder, a service of Varco that is installed only with
`recording.enabled`. No call waits for it to answer. See [ADR 0005](adr/0005-registrazione-delle-chiamate-su-richiesta.md).

- The copies travel over TLS inside the cluster, bodies included. The recorder hides the secret headers and query parameters
  before it keeps a call. On agentgateway the values of the secret headers do not leave the Gateway at all. A secret with an
  ordinary name, or inside a body, is not recognised. A Key of Varco (`vk_…`) is hidden wherever it is.
- The calls are in the memory of the recorder, for every replica of the panel. They go when it restarts.
- A body larger than 16 KB is cut, and one that is not text shows only its size.
- One policy at a time can do this. Where that of Varco would switch off one of somebody else, or the other way round, Varco
  leaves it alone and refuses to record.
- Five APIs at a time can be recorded.
- A call may be missing: what is lost is not sent again. It is a tool to understand a problem, not an audit log.
- A recording ends before its time, and the panel says why, when the recorder does not answer for two or three seconds, when what
  makes the Gateway send is deleted or changed, when the copies can no longer be encrypted, or when Varco is gone.

On agentgateway:

- While any API of a Gateway is recorded, the proxy keeps a copy of the bodies of **all** the calls of that Gateway while they pass, up
  to its own limit of 2 MB each. It sends only those of the recorded APIs, up to 16 KB for each body. Expect more memory
  in use on a Gateway with many large bodies. A size above the limit of the proxy shows as that limit.
- If Varco is killed the policy stays until it starts again, but the end of the recording is written in its filter: after that
  nothing is sent.

On Envoy Gateway:

- **A large answer can stall for some seconds** if the recorder hangs, with its connections open, while it records. Varco takes the
  recording off within about three seconds, and later calls are not touched; an answer already on its way goes on only when the
  cluster has killed the recorder. On k3d answers of 2 MB stalled for 7 seconds at most, with 1 and with 3 proxies. One that hangs in the first moments after it
  started, before its startup probe has passed, is killed only after about a minute and a half: answers stalled for 10 seconds, and one until the timeout of its API, 30 seconds. If the timeout of the API is shorter, the answer is cut. The panel says so
  before a start. A recorder that is down does not do this.
- Of a call refused with 401 only the method, the path and the answer are shown.
- The Consumer, and the path that the Backend received, are not known. The duration is measured by the recorder.
- What passes in a WebSocket is not shown: the copy ends when it opens.
- Envoy sends the secrets too, over TLS, and the recorder drops them. The Key of a call that is let in is taken away before the copy:
  the Backend no longer receives it either, also when nothing is recorded.
- If the `BackendTLSPolicy` of the recorder is deleted, Envoy sends in clear until Varco takes the recording off.
- Who can reach the recorder inside the cluster can send it false calls: Envoy has no way to prove who it is. They cannot read any.
- Turning `recording.enabled` on or off changes the listeners once, and Envoy then closes the connections that are open. A start or a
  stop of a recording does not.
- If Varco is killed, the recorder takes the recording off about 30 seconds later.

## Updates of the panel

The panel listens to the server on a connection that stays open (`GET /api/v1/changes`, server-sent events). A proxy in front of Varco
that holds back or cuts long answers makes it slower to notice: the panel then reads again by itself, as it did
before.

## Version of Varco

The panel shows its version at the bottom left. Once a day Varco asks `ghcr.io` for the versions of its chart,
and tells Operators when a newer one exists. The request names only the chart: it says nothing about the
installation, not even its version. `ghcr.io` sees the address it comes from, as when an image is pulled.
Without Internet nothing is shown. `config.updates.check: false` turns it off. Varco never updates itself.

## Environments

A promotion copies settings between two Gateways of one cluster, managed by one Varco. It does not go from
one cluster to another. An API follows one other API at most.

## History

The history is not a security log. It records what was done through the panel and the sign-ins, not
`kubectl` or GitOps changes.

## Several replicas

With a [PostgreSQL](../deploy/chart/README.md#more-than-one-replica) all the replicas serve the panel, and the one that has a
`Lease` runs the controller.

- **Two controllers never write in the cluster at once.** The one that leads may write for 10 seconds after its last renewal of the `Lease`, and what it
  sent last is given up after 12.5; another can take the `Lease` after 15. It holds also when the API server does not answer it, or
  when its machine is suspended and goes on later: it writes nothing more, ends, and its pod starts again. This counts on
  clocks that run at about the same speed, not on the same time.
- Between a leader that disappears and the next one, nothing is applied: a revoked Key is still accepted for that long. With one
  replica it is the same until the pod starts again. The new one then looks at the APIs one at a time, first at those
  that may still accept a Key that was revoked or has expired, a deleted Consumer or a removed Access. What is revoked meanwhile passes in
  front too, after the API that is being looked at. Any other change waits for its turn.
- The limits on Keys and requests, and the one test request at a time for each person, count for all the replicas. When PostgreSQL
  does not answer, a change is refused with 503 and nothing is written.
- An update stops an old replica 5 seconds after it says that it is no longer ready, for the requests that still reach it. A proxy that takes
  longer to notice can give an error.
- A recording goes on when a replica of the panel stops or dies, the one that leads too: the recorder has the calls. Every replica looks
  after the recordings, not only the one that leads.
- Each replica checks the Gateways every 15 seconds and looks for a new version once a day: two replicas ask twice.

Measured on k3d, one node, agentgateway 1.8.1, PostgreSQL 18 with TLS and a password (`TestThePanelInSeveralReplicas`, three runs unless said otherwise
on 2026-12-30, the last with a recording on), with 8 readers and one writer through the Gateway:

| What | Without the panel, or until it was applied |
|---|---|
| An update with SQLite, for comparison | 2.8 to 2.9 s without an answer |
| An update with PostgreSQL | none of 1,830 requests failed; at most 0.6 s between two answers |
| The leader killed, a Key revoked at once on the other replica | off the Gateway after 19 to 22 s in five runs, with another leading after 17 and 18 s in the two where it was noted. With the recorder installed, 17 to 20 s in three runs (2027-01-02); it was 34 to 38 s in four, when the API of the Key waited for the others |
| A recording, seen on both replicas | a call is shown after 0.8 to 1.1 s on the first one asked; also after an update, while nobody leads, and with the next leader. Stopped on the replica that did not start it: over on both, and off the Gateway after 0.2 and 0.6 s (one run) |
| The leader deleted | another leads after 0.2 to 2.2 s |
| The leader suspended, a Key revoked at once | off the Gateway after 16 to 20 s; the suspended one ended when it went on |
| PostgreSQL stopped | 503 from the panel; a Key deleted in the cluster off the Gateway after 0.4 to 2.1 s; the panel back 1 to 2 s after PostgreSQL |
| The move from SQLite, 20,000 entries of history | 6.4 to 8.8 s, the start of Varco included |

Not tried: a PostgreSQL that fails over to another machine, a pooler, managed PostgreSQL services, more than one node, Envoy Gateway as the proxy in front of the panel, a change of leader with a hundred APIs or more, recordings on Envoy Gateway with several replicas of the panel. The API server cut off from the one that leads was tried with a real API server, not on a cluster (`TestReplicasTakeTurns`).

A start with 100 other Protected APIs, one replica, the recorder installed, on the same cluster (`TestARevokedKeyAmongManyAPIs`, 2027-01-02). From when
Varco runs, or from the revocation, until the Key is off the Gateway:

| What | Now | When the APIs were looked at in no order |
|---|---|---|
| The 100 are still to be deployed, a Key revoked before the start | 0.4 s | 4 min 39 s |
| The same, a Key revoked during the first round | 3.0 s | 2 min 27 s |
| The 100 were deployed before, a Key revoked before the start | at most 0.6 s in three starts | 27 to 31 s in three |
| The same, a Key revoked during the first round | 2.4 to 4.2 s | 25 to 31 s |

To deploy all the 100 took 7 and a half minutes, and about 7 before: one run each.

## Changing the address

A new deploy that changes the Gateway, host or path prefix writes a new route and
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
and the host refuses what has no policy), and never after. The old address can do the same as it goes: once, in about 30 runs of
8 changes in CI, one request with a valid Key was answered 401 instead of 404, 5 ms before the first 404. With 3 proxies
the same tests pass. A change of Gateway is not in them. The protocol belongs to the host in the configuration, so an API that
moves between an HTTP and an HTTPS host is a change of host like any other, with two versions.

## Policies of others

A policy that Varco does not own can open a protected API, and Varco never edits or
deletes it: it takes its own route away and puts the API in error (`foreignPolicy`, naming the policy) until
the policy is gone. Tried on k3d with agentgateway 1.8.1 (74 cases, requests every 5 ms, see
[the research](research/agentgateway.md)): only `apiKeyAuthentication` that does not refuse (for example
`Permissive`) opens a route, on the route itself, on the `ListenerSet` or on the `Gateway` with
`strategy.inheritance: Override`; a `PreRouting` `transformation` on the Gateway or the `ListenerSet` that sets
the `Authorization` header opens it too. Basic, JWT, `extAuth`, `directResponse`, `authorization`, CORS, headers,
timeouts, a rate limit and a policy on one named rule of the route never let a request without a Key through (some close more),
so they are not conflicts. A policy more recent than the one of Varco, on the same field, loses and is ignored.
A selector of Gateways by labels is treated as a conflict even when the labels do not match, because Varco does
not see the labels of the Gateway. Not tried: a working `extProc` or `extAuth` server (a `PreRouting` one is
assumed to conflict). Window: a policy of others created while an API is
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

## Rate limit

An API may have a limit of a number of requests per second or per minute for the whole API
(`rateLimit` in the draft, **Edit** in the panel); none by default, and an API without it behaves as
before. On agentgateway it is a local limit in a policy of its own on the route, `<route>-limit`, beside the
policy of the Keys, for Protected and Public APIs and for both routes of an address change. **It counts per
replica of the proxy**: each replica has its own counter, so with several replicas more requests than the limit
get through in total: with 4 replicas, a limit of 5 per minute lets through **up to** 4 × 5 = 20. How many depends
on which replicas the requests reach. For a total of `T`, write `T ÷ replicas`: the total is then never exceeded,
but a client whose requests all reach one replica gets 429 at its share of `T`. The panel does the sum next to the
limit. `GET /api/v1/gateways` has what it needs: the capability `rateLimitPerReplica` and `replicas`, the ready
proxies at the last check (every 15 seconds), counted from the EndpointSlices that carry the label
`gateway.networking.k8s.io/gateway-name` of the Gateway. Without that label, or without the permission to list them,
`replicas` is absent and the panel says that it cannot tell. Nothing adjusts the limit when the replicas change.
Measured on k3d with agentgateway 1.8.1 (`TestRateLimitWithSeveralReplicas`): 3 replicas, 5 per minute, 90 requests in
911 ms, each on a new connection: 15 answered 200 and 75 answered 429. No burst is set: with a limit of N, N requests pass, then 429 (body `rate limit exceeded`) until
the counter refills. The Gateway checks the Key first: a request without a valid Key gets 401 whether or not the
limit is spent, and does not use it up, so the check without a key that Varco makes is never answered 429 (and if
a Gateway did, with its own body, Varco waits and tries again; a 429 with another body is taken as a route
that is open to a backend). A policy of others that only sets a rate limit is not a conflict. Measured on k3d
with agentgateway 1.8.1, one proxy replica (`dev/cluster/e2e.sh`, `TestRateLimitOnAGateway`): with 5 per
second, 12 requests in 23 ms with a Key were answered 200 five times and then 429 seven times, and one
request every 330 ms (3 per second) was answered 200 12 times out of 12; 30 requests without a Key while the
counter was empty were all 401, and 40 of them did not take anything from the next 5; with 3 per minute a Public
API answered 200 twice and then 429 in a burst of 8 (the counter was not new); removed, 60 requests in 68 ms
were all 200 and the policy was gone; during an address change with 4 per second, requests every 5 ms to both
addresses (about 21 to 27 seconds, three runs) each address answered 200 four times per second and 429 otherwise, and
nothing without a Key was answered 200 or 429. Not tried: a limit
per Consumer, a burst, and the moments after a deploy before the Gateway has applied the limit policy (a new
route can answer for a short time without a limit).

### Counting the replicas of the proxy

Varco counts them where the Gateway is, which is where agentgateway runs them. Envoy Gateway runs them in its own namespace: write it
in the class, and the chart grants `list` on `endpointslices` there, and nothing else.

```yaml
gatewayClasses:
  - name: envoy
    driver: envoy-gateway
    proxyNamespace: envoy-gateway-system
```

It is not there by default, because it is a permission in a namespace that is not of Varco: whoever has it can see the addresses of the pods
behind the Services there. The namespace must exist when the chart is installed. Without it, without the permission, or when several Gateways share their proxies
(`mergeGateways` of Envoy Gateway), Varco cannot tell how many there are and says so: it never shows a number it is not sure of.

### In total, with a store

With `verifier.store` in the [chart](../deploy/chart/README.md#a-store-for-the-rate-limits) the verifier counts the requests of
an API in a store with the protocol of Redis, for all the replicas together, and the limit is a total. Every API with a limit
uses it. `GET /api/v1/gateways` has the capability `rateLimitShared`, and `sharedLimitCounting`: false when the store does
not answer now, absent when Varco cannot tell. The limit of each replica stays where it is, below the total.

- **When the store or the verifier does not answer, requests pass** and each replica counts on its own, as without a store.
  The panel says that the total is not guaranteed. A verifier waits 100 ms at most for the store, then does not ask it for a second;
  the proxy waits 250 ms at most for the verifier.
- **The window is fixed** and starts with its first request: `5 per minute` is 5 requests in the 60 seconds after the first. Around
  the end of a window up to twice the limit can pass in a short time.
- Only requests with a valid Key count. During an address change the two addresses count apart, and a limit that is changed starts
  from zero.
- A 429 has the body `varco: rate limit exceeded` and `Retry-After`. If the proxy's own limit is reached first, the answer is the one of the proxy.
- Whoever reaches the verifier from inside the cluster can use up the count of an API, not open it.

Measured on k3d with Valkey 9.2.2 (password and TLS), 3 proxy replicas and 2 of the verifier, on agentgateway 1.8.1 and on Envoy Gateway
1.10.1 (`TestALimitIsSharedByTheReplicas`), with the same outcome: with 5 per minute, 60 requests in about 100 ms, each on a new
connection, were answered 200 five times and 429 fifty-five, for a Protected and for a Public API, after 40 requests
without a valid Key that did not count. A limit adds 0.16 ms to the median of a request and 0.8 ms to the 99th percentile (1,000 requests
one after the other, all on one machine: a store that is farther adds its own distance). While the store was stopped, about 700 requests to an API with
a limit it did not reach were all answered 200, and 90 requests with 5 per minute let 15 through, 5 for each replica; when the store came back the limit was
a total again. Not tried: Redis, Dragonfly, a store in several nodes (Cluster and Sentinel are not supported), many
requests at the same time.

## Calls from the browser (CORS)

`cors` in the draft becomes a policy of its own on the route, `<route>-cors`, beside the one of the Keys. agentgateway
answers the preflight before it checks the Key and the rate limit; the request that follows is checked as any other, and its
refusals (401, 429) carry the CORS headers too, so that the page can read them. A preflight from an origin that is not
allowed is answered 200 without CORS headers, and the browser stops there. Every `OPTIONS` request from an allowed origin is
answered by the Gateway and does not reach the Backend. `Access-Control-Allow-Credentials` is never set: cookies are not a
way to call an API of Varco. Browsers may remember an answer for 10 minutes. Only exact origins or `*`: no patterns. The `cors`
capability of `GET /api/v1/gateways` tells which Gateways offer it.

## External Backends

An API can go to a host outside the cluster (a name or an IPv4 address, and a port)
instead of a Service (`backend.type: external` in the draft, **Edit** in the panel). It is offered by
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
or does not accept the connection; the panel says "Varco does not check external hosts" and no probe is
made. Measured on k3d with agentgateway 1.8.1
(`TestExternalBackendsOnAGateway`, a Service of another namespace by its DNS name as the host): 401 without
a Key, 200 from the host with one; Service to host and back with requests every 5 ms, 1,458 and 1,959 requests
without a Key all 401, 1,457 and 1,952 with a Key all 200, no 5xx; a revoked Key 401; TLS on to a host that
speaks plain HTTP 503 `upstream connection failed` (so TLS is attempted); a name that does not resolve 503
`dns resolution failed`, with the API ready; withdraw and delete leave no backend. TLS to a real HTTPS host
was tried once by hand (200); not in the automated test, which needs no internet. Not tried:
a host that is slow or resets connections.

## HTTPS

Served as in [HTTPS hosts](../README.md#https-hosts). Tried on k3d with agentgateway 1.8.1
(`TestHTTPSOnAGateway`, certificates made by the test): a Protected and a Public API on an HTTPS host were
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
seconds expect up to about a minute. Not tried: a wildcard certificate, ports other than 443, HTTP/2, a certificate rotated while many requests
are made, cert-manager itself, a real public authority. A change in the configuration that
moves a host from HTTP to HTTPS, or to another Secret, is written to the `ListenerSet` in place (the route, the
policy and the reservation stay); the in-place move of a host with deployed APIs was proved in the unit tests,
not on a cluster.

## Envoy Gateway

The sections above were tried with agentgateway; this one says what is different with the driver `envoy-gateway`. Tried on
k3d with Envoy Gateway 1.10.1 (`IMPLEMENTATION=envoy-gateway dev/cluster/e2e.sh`; facts and causes in
[the research](research/envoy-gateway.md#10-provato-sul-cluster), in Italian).

- **Protected APIs depend on the verifier**, the service of Varco that Envoy asks at every request
  ([why](adr/0007-verificatore-per-envoy-gateway.md), in Italian). A rolling restart was not seen by
  5,952 requests. With one of its two replicas killed, calls got 503 for about 2 seconds in one trial, and nothing was seen
  in another. With none ready every call gets a 500 or a 503, with a valid Key too, and the panel says so; a valid Key was
  let in 4 seconds after they came back, with nothing to do. The panel can be down meanwhile. Each request costs one more call inside the cluster: its latency was not measured.
- **Keys travel to the verifier over TLS, as long as its `BackendTLSPolicy` is there**
  ([why](adr/0008-chiamate-a-varco-cifrate.md), in Italian). Without one Envoy speaks HTTP and says nothing. Deleted while an API was
  called all the time, it was made again after 0.3 seconds: 3 of 1,105 requests with a Key had been sent in clear and got a 400, and
  the panel said so. While Varco is off nobody makes it again: until it is back the Keys that callers send travel in clear, and
  every Protected API refuses them.
- **A certificate of the verifier that is expired, of another authority or for another name closes the Protected APIs**:
  every request got a 503 within 3 seconds, with a valid Key too, and none was let in. The one Varco makes is renewed 60 days before its end, so that takes Varco off for
  that long. A connection that is open stays so past the expiry. Another authority and another certificate, with new
  verifiers, were not seen by 20,588 requests with a Key.
- **Some changes close the open connections of a host**, WebSockets included, after about a minute (Envoy replaces its
  listener, and drains the old one), and can refuse one request with a 500 or 503 on such a connection:
  the first API of a Gateway, the last one that goes, and a verifier with no replica ready and its return. From the source of
  Envoy Gateway, not tried: the oldest host of a port that goes, and over HTTPS a certificate that expires or that covers
  another host too; a certificate that is renewed does not. An API that comes, changes or goes beside others does not: they share
  one `SecurityPolicy`, and a route that never answers (`<ListenerSet>.hold`) keeps in the listener all that an API may
  need. With a WebSocket open, over HTTP and over HTTPS, with 1 and with 3 proxies, up to 5 APIs with rate limit and CORS
  came, changed protection and went: the proxy changed no listener, and the WebSocket was still open 70 seconds later.
- **Updating from `0.6.0-rc.1`** needs no step by hand, and has no way back: see [Updating Varco](#updating-varco).
- **The route holds the value that opens it.** Who can read the `HTTPRoute`s of the namespace of Varco can learn it. Envoy
  asks for a Key all the same, except on a connection left from before one of the changes above.
- **A certificate that is expired is not served at all**: a client that does not verify cannot connect either.
- **Replicas of the proxy** are counted only with `proxyNamespace` ([why](#counting-the-replicas-of-the-proxy)).
- **Recorded calls** show less than on agentgateway: [what differs](#recorded-calls).
- **The traffic** has the figures of agentgateway, with some gaps. Read through Prometheus on k3d and compared with requests that
  were counted, each figure came within 15% of what was sent, also after a change of path, when the route has its second name:
  - The 429 of a limit that each replica counts have no number, and are not among the requests either: Envoy has one
    counter for all the APIs. When the limit is shared, those that the verifier refuses are counted; the few that a replica
    refuses by itself, as when the store is down, are not.
  - While a Backend has no ready endpoints its requests are in no figure: of 40 refused, none was counted. The tab says so
    from when Varco reports the Backend, after about a minute, and only while it lasts.
  - Requests answered 503 because the verifier does not answer are in no figure. From the source of Envoy, not tried.
  - An error of the Backend and a Backend that was not reached are not told apart in the dashboard.
  - The latency is that of the Backend, without the question to the verifier. It is an estimate within the buckets of Envoy: with a
    Backend that takes 100 ms, and a quarter of the answers or more at once, the median read 58 to 71 ms.
  - An `EnvoyProxy` that turns the metrics off, filters or renames them, or merges the Backends (`mergeBackends`), takes figures
    away. Read in the documentation of Envoy Gateway, not tried. Not tried either: the traffic of an external Backend.
- **Policies of others.** Three are conflicts: a `SecurityPolicy` on the route or the `ListenerSet` that takes the place of
  the one of Varco, a `ClientTrafficPolicy` that writes the `Authorization` header before it is read, and every
  `EnvoyPatchPolicy` on the Gateway or its class. `EnvoyProxy.spec.filterOrder` and extension policies are not checked. A
  new one is in effect until the route is taken away: with a policy that writes a valid Key into every request, 1 request
  without a Key got 200 in one trial out of two. Who can write such a policy already has a Key.
- External backends need `extensionApis.enableBackend` in the configuration of Envoy Gateway.
  From a Service to an external host and back, 2,461 requests without a Key were all 401 and 2,432 with one all 200.

## Updating Varco

`helm upgrade` is all there is to do, from 0.5.0 and from each release candidate of 0.6.0. `dev/cluster/update.sh` proves it: it
installs the published version, creates APIs and Keys, updates to the code of the tree with the same values, goes back with
`helm rollback` and updates again. All the while it sends about 40 requests a second of each of seven kinds: with a Key, with a Key that expires,
with a Key on a connection that stays open, without a Key, with a wrong one, without one on a connection that stays open, and to a Public API.
At the end what is in the cluster must be what a new installation makes.

Requests with a valid Key, or to the Public API, in one run of each on k3d (one proxy, Kubernetes 1.35):

| From | Gateway | Update: answered, refused | Way back: answered, refused |
|---|---|---|---|
| 0.5.0 | agentgateway | 5,076, 0 | 5,494, 0 |
| 0.6.0-rc.1 | agentgateway | 5,367, 0 | 5,976, 0 |
| 0.6.0-rc.2 | agentgateway | 5,413, 0 | 5,682, 0 |
| 0.6.0-rc.3 | agentgateway | 4,970, 0 | 5,331, 0 |
| 0.6.0-rc.4 | agentgateway | 4,915, 0 | 5,026, 0 |
| 0.6.0-rc.5 | agentgateway | 5,027, 0 | 4,965, 0 |
| 0.6.0-rc.1 | Envoy Gateway | 44,553, 0 (up to 2 in other runs) | none: see below |
| 0.6.0-rc.2 | Envoy Gateway | 23,935, 0 | 24,302, 0 |
| 0.6.0-rc.3 | Envoy Gateway | 23,825, 0 | 24,107, 0 |
| 0.6.0-rc.4 | Envoy Gateway | 23,356, 0 | 23,323, 0 |
| 0.6.0-rc.5 | Envoy Gateway | 23,288, 0 | 23,147, 0 |

**No request without a valid Key was answered 200**, in any of them. 228,272 requests without one, or with a wrong one, were sent in the runs up to 0.6.0-rc.3, on the way there, back and there again.
From 0.6.0-rc.4 and rc.5 it was also tried with the recorder, and from rc.5 with the recorder, PostgreSQL and two replicas: ten runs in all (2027-01-02), none
refused with a valid Key, and none let in of 323,864 without one.

- **From `0.6.0-rc.1` on Envoy Gateway** the APIs keep what they had until a new verifier answers over TLS, and show Waiting for
  about 15 seconds while they go on answering. Then each Protected API keeps the policy it had for 2 minutes beside the common one, until every
  verifier is the new one. When the old policy goes, Envoy Gateway replaces the listener, and a request on its way can get a 503: 0, 0, 0, 1 and 2 with a valid Key, in five runs, one of them with 3 proxies.
- **There is no way back to `0.6.0-rc.1` on Envoy Gateway.** That version does not know the common policy, leaves it there, and
  Envoy Gateway refuses its own: the Protected APIs answer 500 to everybody, with a valid Key too, and show the error `policyRejected`. None is
  open, and the Public ones go on answering. Update again: nothing else is needed, and
  the Keys worked again 2 to 4 seconds after `helm upgrade` started (three runs, one of them with 3 proxies).
- **A Key that stays `revoking` on `0.6.0-rc.1`.** On Envoy Gateway, with an API that has CORS, a revoked Key is refused at once, but the
  panel goes on showing it as `revoking`, and its Consumer, if you delete it, as `deleting` (this from the code, not tried). That version compares the
  policy in the cluster with one without CORS, and never finds them equal. The Key opens nothing. Update: later versions finish the job by themselves,
  15 and 31 seconds after the new one started, in two runs. There is nothing to delete by hand; do not take the finalizer off.
- **Turning on recordings in the same update** was tried too, from 0.5.0 to 0.6.0-rc.3, in one run of each: nobody was refused with a valid Key, or let in without one.
- **Not tried**: an update while a recording runs, a move from SQLite to PostgreSQL in the same update, a way back after using what the old version does not have (a [store](#in-total-with-a-store), for example), an update that skips
  from before 0.5.0, several proxies (except from `0.6.0-rc.1` on Envoy Gateway), a version of the Gateway that changes together with Varco.

## What was checked

Before a release the cluster tests run with each Gateway, with 1 and with 3 proxies, on the oldest and on the newest Kubernetes that
both Gateways support: 1.34 and 1.37 for [Envoy Gateway 1.10](https://gateway.envoyproxy.io/news/releases/matrix/) (1.34 to 1.37)
and [agentgateway 1.8](https://agentgateway.dev/docs/kubernetes/latest/release-notes/versions/) (1.32 to 1.37). On pull requests they run on 1.35
with one proxy. 1.36 was not tried. The probe of Varco reaches one of the proxies, not each of them.

k3s 1.37 installs a Gateway API of its own a moment after it starts (1.7.0 in v1.37.4), and refuses the one you install or takes its
place. The tests turn it off with `--disable=gateway-api-crd`, and use 1.6.1, which is what Envoy Gateway 1.10 declares.

What was checked, and what was not: see [Install on k3d](install-k3d.md). Not tried: a production OIDC
provider (only Dex), Gateway implementations other than agentgateway and Envoy Gateway,
several Gateways, HTTPS beyond what the list above says.
