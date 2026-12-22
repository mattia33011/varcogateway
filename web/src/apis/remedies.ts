// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

// The contract gives the cause of a state, not what to do about it: that is
// said here, by code.
export const remedies: Record<Schemas["ReasonCode"], string> = {
  incomplete: "Fill in what is missing in Configuration and save the draft.",
  invalidResource:
    "Read the details and the log of Varco. Correct the Api resource with what wrote it, or save the draft again from Configuration and deploy. A resource of this API that Varco did not create has to be removed or renamed.",
  notDeployed: "Deploy the API.",
  noDeployedApi: "Deploy an API that this applies to.",
  apiPublic:
    "A public API needs no Access. Make it Protected to require a key.",
  waitingForController:
    "Nothing to do for now: the state updates by itself. The message above says what Varco is waiting for. If it does not change, read the log of Varco and check that the implementation of the Gateway is running.",
  gatewayUnavailable:
    "Check that the Gateway is in the configuration of Varco and that it and its prerequisites are in the cluster, or choose another Gateway and deploy.",
  gatewayUnreachable:
    "Check that Varco can reach the check address of the Gateway. The check repeats by itself.",
  certificateInvalid:
    "Fix the certificate in the Secret named above, in the namespace of Varco (renew it, or put one for this host with its whole chain), or ask whoever runs Varco to add the authority to its configuration. Every API of the host is affected, nothing was taken away and requests without a key are still refused. The APIs are ready again by themselves at the next check, within a minute or so, with no deploy.",
  hostNotAllowed:
    "Choose a host allowed on the Gateway, or add this one to the configuration of Varco.",
  backendNamespaceNotAllowed:
    "Choose a backend in an allowed namespace, or add this one to the configuration of Varco.",
  backendNotFound:
    "Check the namespace, name and port of the service, or create it in the cluster.",
  referenceGrantMissing:
    "Apply the ReferenceGrant in the namespace of the backend. Varco does not create it.",
  capabilityUnsupported:
    "Choose a Gateway that offers this, or remove the setting in Configuration. A Gateway that cannot do this offers no protected APIs.",
  addressConflict:
    "Use another host or path prefix, or withdraw the API or remove the route that holds this address.",
  hostInUse: "Choose another host, or remove what else uses it in the cluster.",
  foreignPolicy:
    "Delete or correct the policy that Varco did not create, then deploy again.",
  policyRejected:
    "Read the details from the cluster, correct the cause and deploy again.",
  policyPartiallyValid:
    "Read the details from the cluster, correct the rejected part and deploy again.",
  probeFailed:
    "Without a key, a protected API has to refuse the call, and this one did not, so its route was taken away. Find what lets requests through. If it is a policy of others, remove it. Then use Retry deploy: the route is written again and checked once. Varco never writes it again by itself.",
  apiUnavailable:
    "Nothing to do: the API was withdrawn or deleted, so the request was closed.",
  nameInUse:
    "The application name is already used by another person or by an Operator. The request has to be rejected, and the person asks again with another name.",
  apiNotRequestable:
    "The API is no longer deployed, so the approval cannot be applied. It is applied by itself if the API is deployed again; otherwise reject the request.",
  publicSubpath:
    "A path below this one is public and answers without a key. If that is not intended, change that API.",
};
