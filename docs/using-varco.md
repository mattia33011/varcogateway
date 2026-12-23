# Using Varco

How to work with the panel once it is installed. To install it and publish a first API, start from the
[README](../README.md#install).

## Manage APIs

An API is a host and a path prefix on a Gateway, forwarded to one Backend. The **APIs** page lists them with their
address and state, those that need you first. Open one to see its path: the address, the gate that asks for a Key, and
the Backend.

### Draft and deploy

**New** creates a draft. Nothing is exposed until you deploy it. In **Edit** you set:

| Setting | What it does |
|---|---|
| Gateway, host, path prefix | The address. The Gateways and hosts on offer come from the configuration of Varco. |
| Backend | A Service in the cluster, or an external host if the Gateway offers it. |
| Protection | **Protected** asks for a Key and is the default. **Public** answers anyone. |
| Rate limit | Optional: requests per second or per minute, for the whole API. |
| Rewrite prefix | Optional: replaces the path prefix before the request is forwarded. |
| Timeout | Optional: when empty, the Gateway decides. |

**Save draft** keeps the changes, **Deploy** makes them active. If the API is already deployed, saved changes wait as
pending changes and the deployed version keeps answering until you deploy again.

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

### Withdraw or delete

**Withdraw** takes the API off its address and keeps the draft and the Accesses, so you can deploy it again.
**Delete** also removes the draft and the Accesses. Consumers and Keys stay in both cases.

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
| 401 | The Key is missing, unknown or revoked. |
| 429 | The rate limit of the API is spent. |

### Rotate or revoke a Key

A Key cannot be changed. To rotate it, create a new one, move the application to it, then revoke the old one. A
revoked Key cannot be restored.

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
