# Troubleshooting

```sh
kubectl --context C -n N get api NAME -o json | jq '{state: .status.state, reason: .status.reason, previousAddress: .status.previousAddress}'
kubectl --context C -n N get keys -o json | jq '.items[] | {name: .metadata.name, consumer: .spec.consumerName, prefix: .spec.prefix, state: .status.state, reason: .status.reason}'
```

`reason.message` says what is wrong, `reason.field` which setting, and `reason.conditions` what the cluster answered.
Say what the message says before offering an explanation of your own.

## Codes

| `reason.code` | What to do |
|---|---|
| `waitingForController` | Usually nothing. If it lasts, check that Varco and the Gateway implementation are running, and the log of Varco. |
| `incomplete` | Fill in the field it names, then deploy. |
| `gatewayUnavailable` | Check that the Gateway is in the configuration of Varco and in the cluster. |
| `gatewayUnreachable` | Check that Varco can reach the `probeAddress` of the Gateway. |
| `hostNotAllowed` | Use a host allowed on that Gateway, or add this one to the configuration of Varco. |
| `hostInUse` | Something else serves the host on the Gateway. A host given to Varco must be served by nothing else. |
| `addressConflict` | Another API has this host and path prefix. Change one of the two. |
| `backendNotFound` | Check the namespace and the name of the Service. |
| `backendNamespaceNotAllowed` | Use an allowed namespace, or add this one to `backendNamespaces` in the configuration. |
| `referenceGrantMissing` | Somebody who may write in the namespace of the Backend applies the manifest in `reason.referenceGrantYaml`. |
| `certificateInvalid` | Fix the certificate in the Secret of the host. The APIs recover at the next check. |
| `capabilityUnsupported` | The Gateway does not offer a feature that the API uses: remove the setting or choose another Gateway. |
| `foreignPolicy` | A policy that is not of Varco could let calls through without a Key. Its owner corrects or deletes it, then deploy again. |
| `policyRejected`, `policyPartiallyValid` | The Gateway did not accept the policy: read `reason.conditions`. |
| `probeFailed` | A call without a Key was not refused, so Varco took the route away. **Find what lets calls through before you deploy again.** |
| `invalidResource` | Read the message: it names the resource. |

## Ready, but not well

`Ready` is about the route and its protection. These conditions tell the rest:

```sh
kubectl --context C -n N get api NAME -o json | jq '.status.conditions[]? | select(.type == "BackendReady" or .type == "CertificateValid") | {type, status, reason, message}'
```

| Condition | What to do |
|---|---|
| `BackendReady` is `False` | The Service has no ready endpoint, or does not exist. Look at its Pods: `kubectl --context C -n NAMESPACE get endpointslices -l kubernetes.io/service-name=SERVICE`. |
| `BackendReady` is `Unknown` | Varco did not check it: the message says why. External hosts are never checked. |
| `CertificateValid` | The message has the date on which the certificate expires. |

## From the answer of a call

| Answer | Look at |
|---|---|
| 401 | The Key is missing, unknown, expired or revoked; or its Consumer is not in `spec.access` of this API; or the Key is not `active` yet. |
| 403 `authorization failed` | On agentgateway: the Key has expired, and Varco has not taken it away yet (it takes seconds) or is not running. |
| 404 | The API is not deployed, or the host or path does not match `spec.deployed.address`. |
| 429 | The rate limit is spent. |
| 503 | The Backend: the Service has no such port, or no Pod is ready. |

An API in error can still answer at `status.previousAddress`: a move that fails leaves the old address working.

If `kubectl` answers `Forbidden`, the person lacks a Role in the namespace of Varco: `varco-read` to read, `varco-edit` to
change. A binding made for the panel names the user as the panel sees them (`oidc:` and the email by default), which may
not be the user of the kubeconfig. Do not work around it: tell the user.
