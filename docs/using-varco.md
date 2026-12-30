# Using Varco

How to work with the panel once it is installed. To install it and publish a first API, start from the
[README](../README.md#install).

## Manage APIs

An API is a host and a path prefix on a Gateway, forwarded to one Backend. The **APIs** page lists them with their
address and state, those that need you first. Open one to see its path: the address, the gate that asks for a Key, and
the Backend.

What changes in the cluster shows at once, whoever changed it: a colleague in the panel, `kubectl` or GitOps. If
somebody deletes the API you are looking at, the panel says so and goes back to the list; if you were editing it, the page stays,
so that you can copy what you wrote.

### Draft and deploy

**New** creates a draft. Nothing is exposed until you deploy it. In **Edit** you set:

| Setting | What it does |
|---|---|
| Gateway, host, path prefix | The address. The Gateways and hosts on offer come from the configuration of Varco. |
| Backend | A Service in the cluster, or an external host if the Gateway offers it. |
| Protection | **Protected** asks for a Key and is the default. **Public** answers anyone. |
| Rate limit | Optional: requests per second or per minute, for the whole API. The panel says how it counts. **In total**: with a [store](../deploy/chart/README.md#a-store-for-the-rate-limits), 5 per minute is 5. **Per replica**: without one, each proxy replica counts on its own, and 5 per minute with 4 replicas is up to 20. The panel shows the sum where [it can count the replicas](limits.md#counting-the-replicas-of-the-proxy). |
| Web pages that can call it (CORS) | Optional: the origins whose pages may call the API from the browser. See [below](#calls-from-the-browser). |
| Path the Backend receives | The whole path of the request, or the path with the prefix removed or replaced. See [below](#the-path-the-backend-receives). |
| Timeout | Optional: when empty, the Gateway decides. |

**Save draft** keeps the changes, **Deploy** makes them active. If the API is already deployed, saved changes wait as
pending changes and the deployed version keeps answering until you deploy again. After a deploy from **Edit** you are back
on the page of the API, where its state updates by itself.

### The path the Backend receives

An API can answer on a path that its Backend does not know. For an API on `/meta/whatsapp`, and a request to
`/meta/whatsapp/send`:

| Choice | The Backend receives | `rewritePrefix` in the resource |
|---|---|---|
| **Keep the path**, the default | `/meta/whatsapp/send` | absent |
| **Remove the prefix** | `/send` | `/` |
| **Replace the prefix**, with `/whatsapp` | `/whatsapp/send` | `/whatsapp` |

The form shows each choice with what becomes of the same request, on the path of your API. Only the path of the request changes: links, redirects and
cookie paths that the application writes itself are not rewritten. If they carry its own path, configure the application
with the public one, or expose it on the path it already uses.

### Calls from the browser

Before a page calls an API of another origin, the browser asks with a request of its own, the preflight, which never
carries the Key. Without settings a Protected API answers it 401, and the page cannot call it. Write the origins of the
pages, such as `https://app.example.com`, and the Gateway answers the preflight by itself. You can also say which methods
and headers the pages may use: when empty, every method and the headers `Authorization` and `Content-Type`.

This does not open the API: the call itself needs its Key all the same. A Key that a page sends can be read by whoever
uses the page, so do not give a public site the Key of an application that must stay secret.

On a Public API without the settings the preflight goes to the Backend. If the Backend already answers it, leave them empty.

### States

| State | Meaning |
|---|---|
| Draft | Saved, not exposed. |
| Waiting | Deployed, and the cluster is catching up. |
| Moving | Its address is changing, and the previous one still answers. |
| Ready, Public | It answers. **Public** is an API that asks for no Key. A Protected API is Ready only after a request without a Key got a 401. |
| Stopped | Varco took the route away, because a call without a Key could get through. The page of the API says what to do. |
| Error | Something needs attention. The page of the API gives the reason and what to do. |
| Withdrawing | It is being taken off its address. |

### Change the address

Change the Gateway, host or path prefix, save and deploy. Varco prepares the new address beside the old one and
removes the old one only once the new one is verified. Meanwhile the panel shows both, and Keys work on both. If the
new address cannot be prepared, the old one keeps answering.

### Duplicate

**Duplicate**, at the bottom of the page of an API, creates a draft with the same settings. You choose its name and its
path prefix. The copy is always **Protected**, even if the original is Public, and Accesses are not copied. Only what is
saved is copied, so save your edits first.

### Environments and promotion

An administrator can list environments, in order, and say which one each Gateway belongs to:

```yaml
config:
  environments: [staging, production]
  gatewayClasses:
    - name: agentgateway
      driver: agentgateway
      gateways:
        - {namespace: gateway, name: staging, environment: staging, probeAddress: staging.gateway.svc, hosts: [{name: staging.example.test, protocol: HTTP}]}
        - {namespace: gateway, name: public, environment: production, probeAddress: public.gateway.svc, hosts: [{name: api.example.test, protocol: HTTP}]}
```

An API is in the environment of its Gateway. The panel shows it next to the name, and the list can be narrowed to one.

**Promote to production**, on the page of a **Ready** API, copies what is deployed to a draft in the next environment:

1. The first time, choose a name, a Gateway and a host, or an API that exists there already.
2. For a new API, choose its Backend. It starts empty, so that production never points at staging by mistake.
3. Deploy it there. A promotion changes no live API.

| Copied | Not copied |
|---|---|
| Path prefix, path the Backend receives, protection, rate limit, timeout | Host, Backend, browser origins, Accesses, Keys, changes not deployed yet |

The two APIs stay linked. Each page shows the settings that differ, and the next promotion goes to the same API.

### Withdraw or delete

**Withdraw** takes the API off its address and keeps the draft and the Accesses, so you can deploy it again.
**Delete** also removes the draft and the Accesses. Consumers and Keys stay in both cases.

### Send a test request

**Test**, on the page of a deployed API, sends a real request and shows the answer: status, headers, body and time. It
goes from Varco to the Gateway, so it does not check your DNS, a load balancer in front of the Gateway or a firewall.

- **It reaches the real Backend.** A `POST` or a `DELETE` does what it says.
- It uses the deployed version, not a draft.
- To call a Protected API, paste a Key, or choose **Try it** in the window that shows a new one. Varco uses it once and
  does not keep it. Without a Key you see how the Gateway refuses the call.
- The page tells a refusal of the Gateway from an answer that came from somewhere else.
- A request waits 30 seconds at most, and the first 256 KB of an answer are shown. A redirect is not followed.

It needs the permission to update the API. The history keeps who sent it, the method and the status, and nothing else.

### Warnings

Some things are not an error yet, or not an error of the API. The API stays Ready, and its page says what to look at:

| Warning | Meaning |
|---|---|
| No ready endpoints | The Service of the Backend has no Pod that is ready, or no longer exists. Callers are probably getting errors. |
| The certificate expires soon | Less than a sixth of its life is left, and 14 days at most. Renew the Secret that the page names. |

You see the same before you deploy a draft, and you can deploy all the same. External hosts are not checked: send a test
request instead.

### See the traffic

**Traffic**, on the page of a deployed API, shows its requests, the errors of the Backend, what the Gateway refused and
the latency, over the last hour, day or week. The Gateway measures them and Prometheus stores them, so it needs:

1. a Prometheus that scrapes the pods of the Gateway: [a ready example](../deploy/chart/README.md#connect-prometheus);
2. its address in `config.prometheus.url`, in the [values of the chart](../deploy/chart/README.md#values).

Varco works without it, and does not look for one by itself. When there are no figures the page says why, and never
shows a zero for something it does not know. The numbers are estimates of Prometheus, not an exact count to bill from.

A Gateway may lack a figure: the page then gives the reason in place of the number. On Envoy Gateway the requests over a
rate limit have a number only when the limit is shared by the replicas, and those refused while the Backend has no ready
endpoints are not counted: the page says so while that lasts. [The limits](limits.md#metrics-and-traffic).

### See the calls

Above the figures, **Calls** shows single calls: status, method, path, duration and Consumer, and for each one the
headers and the body of the request and of the response. Nothing is recorded until somebody presses **Record calls**.
From then on every call to that API shows a second or two after it is made. The recording stops by itself after 15 minutes, or
with **Stop**.

- The last 200 calls are kept, in the memory of the recorder of Varco only: they go with the next recording, or when it restarts.
- Only who may change the API sees them, the same people who can send a test request. The history says who recorded.
- Keys, cookies, `Authorization` and other headers and parameters whose name says that they are secret are hidden.
  **Bodies are shown as they are**: they may hold personal data.
- The first 16 KB of each body are kept. What is not text shows as its size.

- A recording that ends before its time says why.

On Envoy Gateway the Consumer and the path that the Backend received are not known. Of a call refused with 401 only the
method, the path and the answer are shown.

It needs `recording.enabled` in the [values of the chart](../deploy/chart/README.md#recording-of-calls), and does not need
Prometheus. [The limits in detail](limits.md#recorded-calls).

## Consumers and Keys

A Consumer is an application that calls your APIs. It has one or more Keys, and an Access for each API it may call.

### Add a Key

- For a new Consumer: open the API and, under **Who has a Key**, choose **Add key**. It creates the Consumer, its
  first Key and the Access together.
- For a Consumer that exists: choose **Grant access** in the same place. Its Keys start working on this API too.

The Key is shown **once**. Copy it before you close the window: Varco keeps only its hash and cannot show it again.
Accesses and Keys take effect without a deploy.

### Call an API

Send the Key in the `Authorization` header:

```sh
curl https://api.example.test/orders -H "Authorization: Bearer $KEY"
```

| Answer | Meaning |
|---|---|
| 401 | The Key is missing, unknown, expired or revoked. |
| 403 | On agentgateway, for the first seconds after a Key expires, or for as long as Varco is stopped: the Key has expired. |
| 429 | The rate limit of the API is spent. |

### Choose the environment of a Key

With [environments](#environments-and-promotion), every new Key opens the APIs of **one** environment, chosen when you
create it. **Add key** uses the environment of the API. The choice cannot be changed later.

Keys made before there were environments go on opening all of them, and the panel marks them **All environments**. To
narrow one, **Replace** it and choose an environment for the new Key.

### Give a Key an expiry

When you create a Key you can choose how long it lasts: a number of days, or a date. After that no API accepts it. You
can also add an expiry later, or bring it forward, but never postpone it: replace the Key instead.

The panel says when a Key is about to expire, with the same rule as certificates. An expired Key stays in the list until
you remove it, and does not count for the limit.

An administrator can set a longest life with `config.keys.maxLifetimeDays`: then every new Key needs an expiry. It
applies to Keys made in the panel, not to those that exist already or that are made with `kubectl`.

### Replace or revoke a Key

**Replace** makes a new Key for the same application, while the old one goes on working:

1. Choose **Replace** and copy the new Key.
2. Move the application to it.
3. Revoke the old one, or let it end on the day you chose when you replaced it.

Under each Key the panel says the last day it was used, if [the Gateway tells it](limits.md#keys). Check that the
application has moved before you revoke the old one. A revoked Key
cannot be restored.

**Remove access** stops a Consumer from calling one API and leaves its Keys working on the others. Deleting a
Consumer revokes all its Keys.

## Access requests

Developers can get their own Keys without going through an Operator for each one. What a person sees depends on
their Kubernetes permissions:

| Person | What they can do |
|---|---|
| Operator | Sees every API and Consumer, and the history. |
| Developer | Sees only the APIs that a Role names, asks for access and manages their own applications. |
| Approver | Decides the requests for the APIs they may update. |

The [chart README](../deploy/chart/README.md#people) explains the Roles, and
[`deploy/chart/examples`](../deploy/chart/examples) has manifests to copy.

### Ask for access

1. A Developer opens **APIs**, finds the API and fills **Ask for access**, with the name of the application and an
   optional reason.
2. An approver opens **Requests**, where the oldest comes first, and approves or rejects each one.
3. Once it is approved, the Developer opens the application in **My apps** and chooses **Create your first Key**. Only
   they see the Key: the approver never does.

An application may hold 5 Keys by default, not counting revoked ones. An Operator can change the limit, or the owner,
from the page of the Consumer.

## kubectl and GitOps

Everything the panel shows is a resource in the namespace of Varco:

```sh
kubectl -n varco get apis,consumers,keys,accessrequests
kubectl -n varco get apis -o wide   # also the host and the path of the drafts
```

### Write an API as YAML

`draft` is what people edit and `deployed` is what is live. Writing both deploys the API:

```yaml
apiVersion: varcogateway.dev/v1alpha1
kind: Api
metadata:
  name: orders
  namespace: varco
spec:
  draft: &exposure
    address:
      gateway: {namespace: gateway, name: public}
      host: api.example.test
      pathPrefix: /orders
    backend:
      type: service
      service: {name: echo, port: 80}
    protection: protected
    rateLimit: {requests: 100, unit: second}
  deployed: *exposure
  access:
    - consumerName: shop
```

Leave `deployed` out to keep the API a draft. The panel shows the YAML of each API.

### Keep one owner

If a GitOps tool applies an API, change it in Git: the tool may undo what you change in the panel. Create Keys in the
panel, or with the [skill](#from-an-ai-assistant), because a `Key` resource holds only a hash and the value is never
stored. Do not edit the routes and policies
that Varco generates: it puts them back.

The history lists what was done in the panel, not changes made with `kubectl` or Git.

## From an AI assistant

The skill in [`skills/varco`](../skills/varco) lets an assistant such as Claude Code read the state of Varco and change
it with `kubectl`. Install it with `npx skills add mattia33011/varcogateway`.

- It needs `kubectl` and `jq` on your computer, and works with the permissions of your kubeconfig: `varco-read` is
  enough to read, `varco-edit` to change. A binding made for the panel names you as `oidc:` and your email, so your
  kubeconfig may need one of its own.
- It is told to ask for the context, never to take the current one, and to show each change and wait for your yes. These
  are instructions to the assistant: what really limits it are your permissions.
- A new Key is written to a file that only you can read, and is not shown to the assistant.
- What it does is not in the history of the panel. Access requests are still decided in the panel.

## Troubleshooting

An API in `Error` or `Waiting` has a reason. The panel explains it, and `kubectl` shows its code:

```sh
kubectl -n varco get api orders -o jsonpath='{.status.reason}'
```

| Reason | What to do |
|---|---|
| `waitingForController` | Usually nothing: the state updates by itself. If it does not change, read the log of Varco and check that the Gateway implementation is running. |
| `gatewayUnavailable` | Check that the Gateway is in the configuration of Varco and in the cluster. |
| `gatewayUnreachable` | Check that Varco can reach the `probeAddress` of the Gateway. |
| `hostNotAllowed` | Choose a host allowed on the Gateway, or add this one to the configuration. |
| `hostInUse` | Something else uses the host: see [dedicated hosts](dedicated-hosts.md). |
| `addressConflict` | Use another host or path prefix, or free the one in use. |
| `backendNotFound` | Check the namespace, name and port of the Service. |
| `backendNamespaceNotAllowed` | Add the namespace to `backendNamespaces`, or use another one. |
| `referenceGrantMissing` | Apply the `ReferenceGrant` in the namespace of the Backend. Varco does not create it. |
| `certificateInvalid` | Fix the certificate in its Secret. The APIs recover at the next check: see [HTTPS hosts](../README.md#https-hosts). |
| `capabilityUnsupported` | Choose a Gateway that offers the feature, or remove the setting. |
| `foreignPolicy` | Correct or delete the policy that Varco names, then deploy again. |
| `probeFailed` | The API answered without a Key, so its route was taken away. Find what lets requests through, then use **Retry deploy**. |

If a person signs in and sees "No access", they have no Role yet: see
[who can use the panel](../README.md#install).
