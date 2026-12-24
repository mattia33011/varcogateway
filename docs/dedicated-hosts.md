# Hosts given to Varco must be dedicated

For every host it uses, Varco creates a `ListenerSet` with a listener of that name. The exact name wins over the
less precise listeners of the same `Gateway`: **the `ListenerSet` takes the whole host, on its port**, not only the
path prefix of the API. Routes of others that answered on that host stop answering, even with other prefixes.

So every host listed in the configuration (`gatewayClasses[].gateways[].hosts`) must be served by Varco alone.

## What Varco checks

Before it creates the `ListenerSet` of a host, Varco refuses the deploy (`hostInUse`, with the name of the resource)
if it finds on the same `Gateway`:

- a listener, of the `Gateway` or of an admitted `ListenerSet` of others, with exactly that name, on any port;
- on the port that Varco takes, which is 80 for a host with `protocol: HTTP` and 443 for one with `protocol: HTTPS`,
  an `HTTPRoute` or `GRPCRoute` that can answer on that host: it names the host, covers it with a
  wildcard, or **declares no host** and is attached to a listener with no name or with a wildcard that covers it;
- on other ports, a route that names exactly that host.

For an `HTTPS` host, a generic redirect from HTTP on port 80 is therefore not in the way: Varco takes nothing on that
port, and the redirect keeps answering.

A generic route without `hostnames` (for example a landing page on the whole `Gateway`) therefore blocks every host
whose port it answers on. Narrow it with `hostnames`, or bind it with `sectionName` to a listener that does not cover the
hosts of Varco.

What counts is what the resources declare, in the namespaces that the listeners admit, even if the implementation
has not accepted them.

## Limits

- The check happens only when Varco is about to create the `ListenerSet`. Whoever claims a host that Varco already
  has gets no traffic while the `ListenerSet` exists, and does not make Varco take the APIs away.
- When the last API of a host is withdrawn, deleted or moved, Varco deletes the `ListenerSet` and **routes of others
  that name the host, or serve it generically, answer again**.
- The `ListenerSet` stays as long as the deployed version of an API names the host, even if that API is in Error,
  and as long as a route is attached to it.
- A very short window remains between the check and the creation.

## Permissions

The check needs `list` on `httproutes`, `grpcroutes` and `listenersets` in the namespaces that the `Gateway` and its
listeners admit: only that of the `Gateway` with `from: Same`, the selected ones (plus `list` on `namespaces`) with
`Selector`, the whole cluster with `All`. Without the permission the deploy is refused.
