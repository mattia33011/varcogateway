# Manifests

Apply these with `kubectl --context C -n N create -f FILE`, after showing them to the user.

## An API

```yaml
apiVersion: varcogateway.dev/v1alpha1
kind: Api
metadata:
  name: orders            # lowercase letters, digits and dashes, at most 63 characters
spec:
  draft:
    address:
      gateway: {namespace: gateway, name: public}
      host: api.example.test
      pathPrefix: /orders
    backend:
      type: service
      service: {namespace: shop, name: orders, port: 80}
    protection: protected # the default; public answers without a Key
```

The Gateways, the hosts and the namespaces of the Backends that are allowed are in the configuration of Varco. The other
APIs show values that work. If you cannot tell, ask the user instead of guessing: a value that is not allowed puts the
API in error at the deploy.

With `environments` in the configuration, an API is in the environment of its Gateway. `spec.promotedFrom` names the API
of the environment before that it follows; the panel writes it at a promotion.

Optional fields of `draft`:

| Field | Value |
|---|---|
| `backend.service.namespace` | Without it, the namespace of Varco. Another namespace needs a `ReferenceGrant` there. |
| `rateLimit` | `{requests: 100, unit: second}`, or `minute`. It counts for the whole API and per replica of the proxy, not per Consumer. |
| `cors` | `{allowedOrigins: ["https://app.example.com"]}`, or `["*"]`: lets web pages call the API from the browser; the Gateway answers the preflight without a Key, the call still needs it. Optional `allowedMethods` (default all) and `allowedHeaders` (default `Authorization` and `Content-Type`). Only where the Gateway offers it. |
| `rewritePrefix` | The path the Backend receives. For an API on `/shop/orders` and a request to `/shop/orders/7`: absent keeps the path (`/shop/orders/7`), `/` removes the prefix (`/7`), `/v2` replaces it (`/v2/7`). Links, redirects and cookie paths written by the application are not rewritten. |
| `timeoutSeconds` | Without it, the Gateway decides. |

A Backend outside the cluster, only where the Gateway offers it (agentgateway does, and Envoy Gateway if its Backends are enabled):

```yaml
    backend:
      type: external
      external: {host: api.partner.example, port: 443, tls: true}
```

Varco sends no credentials to an external host.

## A Consumer

```yaml
apiVersion: varcogateway.dev/v1alpha1
kind: Consumer
metadata:
  name: shop
```

Leave `spec.owner` out: Varco sets it for the applications that come from an access request.

## Calling a protected API

The Key goes in `Authorization: Bearer`. To test it without showing it, let curl read the header from the file that
`new-key` wrote:

```sh
printf 'Authorization: Bearer %s\n' "$(cat FILE)" | curl -sS -o /dev/null -w '%{http_code}\n' -H @- https://HOST/PATH
```
