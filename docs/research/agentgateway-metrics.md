# Metrics of agentgateway for a route of Varco

Research for [#18](https://github.com/mattia33011/varcogateway/issues/18), 2026-12-23. Sources: the agentgateway source at tag `v1.8.1` and its official documentation; for the names of the routes, the source of Varco at `bb8a4d8`.

**Nothing was tried on a cluster, and the PromQL was not run.** Legend:

- no mark: read in the cited source;
- **[deduced]**: follows from the code read, but no source says it;
- **[not verified]**: not found or not checked.

## Summary

- **Traffic can be told apart per `HTTPRoute`.** Requests, status codes and latency all carry the label `route`, whose value is `<namespace>/<name of the HTTPRoute>`.
- An API of Varco is `route=~"<namespace>/varco-<api>([.]2)?"`. Both names must always be asked for, not only while the address changes.
- A 401 or a 429 of the Gateway is counted on the route, and the label `reason` tells it from one of the Backend: `APIKeyAuth` and `RateLimit` against `Upstream`.
- Consumers are not told apart by default. One policy on the Gateway can add a label `consumer`; it multiplies the series by the number of Consumers that call. Keys need a change in what Varco writes, and cost more.
- The proxy serves `/metrics` on port 15020 with no configuration, and its pods already carry the `prometheus.io` annotations. The chart of agentgateway can add a `PodMonitor`, off by default.
- **The probe of Varco is counted as traffic**: about two 401s a minute on every Protected API that has a probe address (§4).

## 1. Metrics for HTTP

Every name starts with `agentgateway_` ([metrics.rs#L17](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/core/src/metrics.rs#L17)). The upstream list is [metrics.md#L11](https://github.com/agentgateway/agentgateway/blob/v1.8.1/schema/metrics.md#L11), the same as in the [data plane metrics](https://agentgateway.dev/docs/kubernetes/latest/documentation/observability/metrics/dataplane/) page.

| Metric | Type | Labels |
|---|---|---|
| `agentgateway_requests_total` | counter | full set |
| `agentgateway_request_duration_seconds` | histogram | full set |
| `agentgateway_response_bytes_total` | counter | full set |
| `agentgateway_retries_total` | counter | full set |
| `agentgateway_request_processing_seconds` | histogram | reduced set |
| `agentgateway_response_processing_seconds` | histogram | reduced set |
| `agentgateway_requests_active` | gauge | `backend` only |
| `agentgateway_requests_shed_total` | counter | `bind` only |

Types and labels: [metrics.rs#L300](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L300-L342), [metrics.rs#L215](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L215-L223); registration: [metrics.rs#L584](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L584-L694).

**Full set** ([metrics.rs#L98](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L98-L112), [metrics.rs#L26](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L26-L33)):

| Label | Value |
|---|---|
| `route` | `<namespace>/<name>` of the `HTTPRoute` ([agent.rs#L891](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/types/agent.rs#L891-L893)) |
| `route_rule` | name of the rule, `unknown` if it has none ([log.rs#L1593](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L1593-L1597)). Varco names no rule ([resources.go#L180](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/controller/resources.go#L180-L195)) |
| `gateway` | `<namespace>/<name>` of the Gateway ([agent.rs#L934](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/types/agent.rs#L934-L936)). For a `ListenerSet` it is the parent Gateway ([syncer.go#L854](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/syncer/syncer.go#L854-L858)) |
| `listener` | name of the listener. Always `http` for Varco, HTTPS included ([resources.go#L32](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/controller/resources.go#L32-L35)), so it does not identify the host |
| `bind` | `<port>/<namespace>/<Gateway>` ([syncer.go#L862](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/syncer/syncer.go#L862)) |
| `backend` | `<hostname>:<port>` of a Service, `<namespace>/<name>` of an `AgentgatewayBackend` ([agent.rs#L1891](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/types/agent.rs#L1891-L1909)); `unknown` if the request was refused before a Backend was chosen (§4) |
| `method` | HTTP method; unusual ones become `_OTHER` ([metrics.rs#L424](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L424-L441)) |
| `status` | status code sent to the client, as a number ([log.rs#L1620](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L1620), [httpproxy.rs#L3936](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L3936)) |
| `reason` | who made the response (§4) |
| `protocol` | protocol of the Backend |

The **reduced set** is `backend` and the five labels of the route, without `status`, `reason` and `method` ([metrics.rs#L77](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L77-L86)).

- A value that is missing is the text `unknown`, not an empty label ([metrics.rs#L120](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/core/src/metrics.rs#L120-L122), [metrics.rs#L226](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/core/src/metrics.rs#L226-L233)).
- `request_duration_seconds` is recorded when the log entry of the request is dropped ([log.rs#L1627](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L1627-L1628), [log.rs#L1722](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L1722-L1727)), and the entry travels inside the body of the response until the stream is complete ([httpproxy.rs#L819](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L819-L838)). So latency includes sending the body to the client. **[deduced]** Long downloads and streams raise it, though the Backend is not slow.
- Buckets, in seconds: 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 80 ([metrics.rs#L822](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L822-L824)). Classic histograms are the default; an installation can choose native only, and then there are no `_bucket` series ([lib.rs#L594](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/lib.rs#L594-L604), [metrics.rs#L281](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L281-L292)).
- A series appears with its first request ([data plane metrics](https://agentgateway.dev/docs/kubernetes/latest/documentation/observability/metrics/dataplane/)). An API with no traffic has **no data**, not zero.

**Where:** port 15020 on every interface, unless `STATS_ADDR` or `statsAddr` changes it ([config.rs#L400](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/config.rs#L400-L406)); paths `/metrics` and `/stats/prometheus` ([metrics_server.rs#L55](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/management/metrics_server.rs#L55-L59)). OpenMetrics text by default, Prometheus protobuf on request ([metrics_server.rs#L136](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/management/metrics_server.rs#L136-L170)).

## 2. From a route to an API of Varco

Agentgateway builds the name from the metadata of the `HTTPRoute` ([conversion.go#L49](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/translator/conversion.go#L49)), and the proxy sets it as soon as the route is chosen ([httpproxy.rs#L1022](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1022)). Varco names the routes `varco-<api>` and `varco-<api>.2` ([resources.go#L48](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/controller/resources.go#L48-L56)). With Varco in the namespace `varco`, the API `orders` is:

```
route="varco/varco-orders"
route="varco/varco-orders.2"
```

- The two names are not "old" and "new". A change of address writes the new route under whichever name is free ([versions.go#L16](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/controller/versions.go#L16-L22)), and **[deduced]** the API then stays there until the next change. A query for `varco-<api>` alone would lose an API that has moved once.
- The name of an API has no dots ([api_types.go#L263](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/api/v1alpha1/api_types.go#L263)), so `([.]2)?` never catches the route of another API.
- During a move the two routes are two series: traffic on the old and on the new address can be shown apart. Which is which is in the cluster, not in the metrics.
- Annotations and labels of the `HTTPRoute` are not in the metrics: the join is by name only.
- A request that matches no route is counted with `route="unknown"`, `status="404"`, `reason="NotFound"` ([httpproxy.rs#L1013](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1013-L1022), [mod.rs#L35](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L35-L39)). It belongs to no API. **[deduced]**
- **[deduced]** An API deleted and created again with the same name continues the same series.
- Metrics are per proxy pod: always aggregate. In Prometheus the label `namespace` is usually that of the pod of the proxy, not that of the route.

## 3. Per Consumer and per Key

Not by default: no label of the full set names who calls. An `AgentgatewayPolicy` can add labels from CEL expressions, in `spec.frontend.metrics.attributes.add` ([agentgateway_policy_types.go#L752](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L752-L757), [agentgateway_policy_types.go#L3803](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3803-L3828)). Varco already writes the name of the Consumer in the metadata of every Key ([agentgateway.go#L267](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/driver/agentgateway/agentgateway.go#L267-L273)), and metadata fields are read as `apiKey.<field>` ([apikey.rs#L49](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs#L49-L60)). So:

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayPolicy
metadata:
  name: varco-metrics
  namespace: gateway-namespace
spec:
  targetRefs:
    - {group: gateway.networking.k8s.io, kind: Gateway, name: my-gateway}
  frontend:
    metrics:
      attributes:
        add:
          - {name: consumer, expression: apiKey.consumer}
```

**[deduced]** from the pieces above; the exact policy was not tried. Limits:

- `frontend` can target **only a Gateway** ([agentgateway_policy_types.go#L62](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L62)), not a route or a `ListenerSet`. The label falls on every route of the Gateway, also those that are not of Varco.
- Only one policy gives the metric labels for a request: the first found wins and the others are not merged ([binds.rs#L219](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L219-L221), [binds.rs#L1536](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L1536-L1572)). If the Operator already has one, Varco's would conflict with it.
- The value is `unknown` when the expression fails ([agentgateway_policy_types.go#L3813](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3813-L3816)): a refused 401, a Public API. A 429 does have the Consumer, because Keys are checked before the limit ([httpproxy.rs#L274](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L274-L277), [httpproxy.rs#L330](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L330-L333)) and the request is captured on error ([httpproxy.rs#L713](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L713-L725)). **[deduced]**
- **Per Key:** Varco does not write the name of the Key in the metadata, only as the name of the entry. It would have to add a field, for example `key-name`. The field `apiKey.key` is the value of the Key and must never become a label; it is redacted by default ([apikey.rs#L54](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs#L54-L56)).

**Cost** **[deduced]**, with classic histograms. Each combination of the full set that has occurred costs 19 series: 1 for `requests_total`, 17 for `request_duration_seconds` (14 buckets, `+Inf`, `_sum`, `_count`), 1 for `response_bytes_total`; one more if there were retries. Each combination of the reduced set costs at most 26 (two histograms of 13). Everything is multiplied by the proxy pods.

| Example: 50 APIs, 6 combinations of method, status and reason each, 2 pods | Series |
|---|---|
| No added label: (6 × 19 + 26) × 50 × 2 | 14,000 |
| `consumer`, 10 active Consumers per API | up to 140,000 |
| per Key, 3 Keys per Consumer | up to 420,000 |

Agentgateway puts no ceiling on added labels ([lib.rs#L611](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/lib.rs#L611-L612)), and its API warns about high cardinality ([agentgateway_policy_types.go#L3818](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3818-L3820)). No code was found that removes old series before the proxy restarts **[not verified]**.

## 4. 401 and 429: of the Gateway or of the Backend

Both are counted in `requests_total` and in `request_duration_seconds`: the metrics are written for every HTTP request, whatever ended it ([log.rs#L1712](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L1712-L1727)).

| Case | `status` | `reason` | Source |
|---|---|---|---|
| No Key, or a wrong one | `401` | `APIKeyAuth` | [mod.rs#L70](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L70), [mod.rs#L569](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L569), [apikey.rs#L366](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs#L366) |
| Rate limit of the Gateway | `429` | `RateLimit` | [mod.rs#L91](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L91-L94), [mod.rs#L602](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L602), [localratelimit.rs#L164](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/localratelimit.rs#L164-L171) |
| Any response of the Backend, also 401, 429 or 5xx | its own | `Upstream` | [httpproxy.rs#L3896](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L3896-L3899) |
| Backend not reached | `503` | `UpstreamFailure`, `NoHealthyBackend` | [mod.rs#L40](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L40-L44), [mod.rs#L83](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L83-L88), [mod.rs#L587](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L587-L589) |
| Timeout | `504` | `Timeout` | [mod.rs#L89](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L89), [mod.rs#L590](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L590-L592) |
| Client gone before the response | `unknown` | `DownstreamDisconnect` | [log.rs#L1601](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L1601-L1609) |

All the values of `reason`: [mod.rs#L115](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L115-L164).

- Both refusals carry the route. The policies that Varco writes set no `phase` ([agentgateway.go#L236](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/driver/agentgateway/agentgateway.go#L236-L246), [agentgateway.go#L300](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/driver/agentgateway/agentgateway.go#L300-L312)), so they run after routing ([agentgateway_policy_types.go#L1051](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1051-L1067)), when `route` is already set ([httpproxy.rs#L1022](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1022), [httpproxy.rs#L1107](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1107-L1114)).
- They come before the Backend is recorded ([httpproxy.rs#L1149](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1149)), so their `backend` is `unknown`. **[deduced]** Filtering by `backend` hides every refusal.
- `reason` does not tell a missing Key from a wrong one: both are `APIKeyAuth`.
- A `PreRouting` policy written by others on the Gateway refuses before routing ([httpproxy.rs#L1000](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1000-L1008)): that 401 has `route="unknown"`. **[deduced]**
- Refusals are fast, so they pull the p95 of the route down. Latency should be filtered with `reason="Upstream"`. **[deduced]**

**The probe of Varco.** Varco sends a request without a Key to a Protected API at every round ([protection.go#L40](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/controller/protection.go#L40-L41)), and an idle API has a round every 30 seconds ([reconciler.go#L33](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/controller/reconciler.go#L33)). **[deduced]** Each probe is a request with `status="401"`, `reason="APIKeyAuth"` on the route of the API: an API nobody uses shows about 0.033 requests per second, more during a deploy. The default labels cannot tell the probe from a client without a Key. It has its own `User-Agent`, `varco-probe` ([probe.go#L390](https://github.com/mattia33011/varcogateway/blob/bb8a4d8bd0dc3f78c0bfb8c30510bf4b1a64e779/internal/probe/probe.go#L390)), which a CEL label could read, with the limits of §3. Leaving `APIKeyAuth` out of the main figure and showing it apart avoids the problem.

## 5. How Prometheus reaches the proxy

- **Annotations.** The pods of a provisioned proxy have `prometheus.io/scrape: "true"`, `prometheus.io/port: "15020"`, `prometheus.io/path: /metrics` ([_helpers.tpl#L86](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/helm/agentgateway/templates/_helpers.tpl#L86-L102)). They only work if Prometheus is configured to read them.
- **`PodMonitor`.** The pods declare the container port `metrics`, 15020 ([_helpers.tpl#L144](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/helm/agentgateway/templates/_helpers.tpl#L144-L147)). With `monitoring.enabled=true` the chart creates a `PodMonitor` for them ([monitoring.yaml#L1](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/templates/monitoring.yaml#L1-L55)). It is **off by default** and needs the CRDs of the Prometheus Operator ([values.yaml#L287](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/values.yaml#L287-L290)).
  - It selects pods by the label `gateway.networking.k8s.io/gateway-class-name`, value `agentgateway` ([values.yaml#L330](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/values.yaml#L330-L332)), and only in the namespace of the release ([values.yaml#L333](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/values.yaml#L333-L334)). A proxy lives in the namespace of its Gateway, so elsewhere it needs `namespaceSelector` ([Enable metrics scraping](https://agentgateway.dev/docs/kubernetes/latest/documentation/observability/metrics/overview/)).
  - Some Prometheus installations select monitors by label: `monitoring.serviceMonitor.extraLabels` ([values.yaml#L297](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/values.yaml#L297-L298)).
- **`ServiceMonitor`.** The one of the chart is for the controller, port 9092, not for the proxy ([monitoring.yaml#L56](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/templates/monitoring.yaml#L56-L99), [Enable metrics scraping](https://agentgateway.dev/docs/kubernetes/latest/documentation/observability/metrics/overview/)). It does not fit the proxy: its Service lists only the ports of the listeners ([service.yaml#L20](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/helm/agentgateway/templates/service.yaml#L20-L29)).
- **Dashboard.** The same switch installs a Grafana dashboard, in a ConfigMap with the label `grafana_dashboard: "1"` ([monitoring.yaml#L100](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/templates/monitoring.yaml#L100-L119), [values.yaml#L336](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/values.yaml#L336-L341)). It shows requests by Gateway, status and reason, and latency by route ([agentgateway-dashboard.py#L226](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/dashboards/agentgateway-dashboard.py#L226-L255), [agentgateway-dashboard.py#L330](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/dashboards/agentgateway-dashboard.py#L330-L350)). It has no variable for the route and no request rate per route ([agentgateway-dashboard.py#L425](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/dashboards/agentgateway-dashboard.py#L425-L475)).

## 6. PromQL

For the API `orders`, Varco in the namespace `varco`. Not run.

Requests per second:

```promql
sum(rate(agentgateway_requests_total{route=~"varco/varco-orders([.]2)?"}[5m]))
```

Without the refusals for a missing or wrong Key, and so without the probe: add `reason!="APIKeyAuth"`.

Share of 5xx, whoever made them, over the requests that were let in:

```promql
(
  sum(rate(agentgateway_requests_total{route=~"varco/varco-orders([.]2)?", status=~"5.."}[5m]))
  or vector(0)
)
/
sum(rate(agentgateway_requests_total{route=~"varco/varco-orders([.]2)?", reason!~"APIKeyAuth|RateLimit"}[5m]))
```

For the Backend alone, put `reason="Upstream"` in both parts. The `or vector(0)` is there because an API that never had a 5xx has no such series.

p95 of what the Backend answered:

```promql
histogram_quantile(0.95, sum by (le) (
  rate(agentgateway_request_duration_seconds_bucket{route=~"varco/varco-orders([.]2)?", reason="Upstream"}[5m])
))
```

Refusals of the Gateway, by cause:

```promql
sum by (reason) (rate(agentgateway_requests_total{route=~"varco/varco-orders([.]2)?", reason=~"APIKeyAuth|RateLimit"}[5m]))
```

Every API at once, with a label `api` and its two routes added together:

```promql
sum by (api) (
  label_replace(
    rate(agentgateway_requests_total{route=~"varco/varco-.+"}[5m]),
    "api", "$1", "route", "varco/varco-([^.]+)([.]2)?"
  )
)
```

For the p95 of every API, use the same `label_replace` around the `rate` of the buckets, with `sum by (le, api)`. To keep the two routes apart, use `sum by (route)`.

If the same Prometheus scrapes several clusters, or several Gateways carry an equal route name, add a filter on the label of the cluster or on `gateway`.

## Not verified

- Any of this on a running proxy: the exact text of the series, the queries, the policy with `apiKey.consumer`.
- Latency and bytes of WebSocket and other upgraded connections.
- The pods of the proxy when the Operator replaces the template with `AgentgatewayParameters`: port and annotations could differ.
- Whether these names and labels stay the same in later versions. The documentation marks only the XDS metrics as unstable; no promise about the others was found.
