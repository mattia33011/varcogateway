#!/usr/bin/env python3
"""PROTOTYPE (throwaway). Can a protected API ever answer without a key?

Runs only against the local k3d-varco cluster. Every temporary object is labelled proto=1.
Usage: python3 prototype/publishing/probe.py [scenario ...]
"""
import collections, hashlib, http.client, json, os, pathlib, secrets, subprocess, sys, threading, time

ROOT = pathlib.Path(__file__).resolve().parents[2]
ENV = dict(os.environ, KUBECONFIG=str(ROOT / ".local/kubeconfig"))
NS = "apim"
KEY = secrets.token_hex(32)
GW = "gateway.networking.k8s.io"


def kubectl(*args, stdin=None, check=True):
    r = subprocess.run(["kubectl", *args], input=stdin, env=ENV, capture_output=True, text=True)
    if check and r.returncode:
        raise RuntimeError(r.stderr.strip())
    return r.stdout


def apply(*objs):
    # One kubectl call; objects are created in the given order.
    kubectl("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "List", "items": list(objs)}))


def delete(kind, name):
    kubectl("-n", NS, "delete", kind, name, "--ignore-not-found")


def meta(name, labels=None):
    return {"name": name, "namespace": NS, "labels": {"proto": "1", **(labels or {})}}


def route(name="p", host="proto.test", path="/", parent=None, backends=True):
    rule = {"matches": [{"path": {"type": "PathPrefix", "value": path}}]}
    if backends:
        rule["backendRefs"] = [{"name": "echo", "port": 80}]
    return {"apiVersion": f"{GW}/v1", "kind": "HTTPRoute", "metadata": meta(name),
            "spec": {"parentRefs": [parent or {"name": "varco"}], "hostnames": [host], "rules": [rule]}}


def policy(name, kind, target, traffic):
    return {"apiVersion": "agentgateway.dev/v1alpha1", "kind": "AgentgatewayPolicy", "metadata": meta(name),
            "spec": {"targetRefs": [{"group": GW, "kind": kind, "name": target}], "traffic": traffic}}


def auth(selector, mode="Strict"):
    return {"apiKeyAuthentication": {"mode": mode, "configMapSelector": {"matchLabels": {"proto/sel": selector}}}}


def protect(name="p-auth", target="p", sel="p", mode="Strict"):
    return policy(name, "HTTPRoute", target, auth(sel, mode))


def backstop(kind="Gateway", target="varco"):
    return policy("p-backstop", kind, target, auth("nobody"))


def keymap(name="p-key", sel="p", extra=None):
    data = {name: json.dumps({"keyHash": "sha256:" + hashlib.sha256(KEY.encode()).hexdigest(),
                              "metadata": {"consumer": "proto"}})}
    data.update(extra or {})
    return {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta(name, {"proto/sel": sel}), "data": data}


def get(path="/", host="proto.test", key=None):
    c = http.client.HTTPConnection("127.0.0.1", 18080, timeout=2)
    try:
        h = {"Host": host}
        if key:
            h["Authorization"] = "Bearer " + key
        c.request("GET", path, headers=h)
        r = c.getresponse()
        r.read()
        return r.status
    except Exception:
        return "err"
    finally:
        c.close()


class Probe:
    """Hammers one URL without a key and remembers every status seen."""

    def __init__(self, path="/", host="proto.test"):
        self.path, self.host, self.seen, self.stop = path, host, [], threading.Event()

    def __enter__(self):
        def run():
            while not self.stop.is_set():
                self.seen.append((time.monotonic(), get(self.path, self.host)))
                time.sleep(0.005)
        self.t = threading.Thread(target=run, daemon=True)
        self.t.start()
        return self

    def __exit__(self, *_):
        self.stop.set()
        self.t.join()

    def summary(self):
        n = collections.Counter(s for _, s in self.seen)
        opened = [t for t, s in self.seen if s == 200]
        span = f", open for {1000 * (opened[-1] - opened[0]):.0f} ms" if opened else ""
        return f"{dict(n)}{span}"


def state(name):
    o = json.loads(kubectl("-n", NS, "get", "agentgatewaypolicy", name, "-o", "json"))
    out = []
    for a in o.get("status", {}).get("ancestors", []):
        c = " ".join(f"{x['type']}={x['status']}/{x['reason']}" for x in a.get("conditions", []))
        out.append(f"{a['ancestorRef']['name']}: {c}")
    return "; ".join(out) or "no status"


def wait(fn, want, limit=30):
    t = time.monotonic()
    while time.monotonic() - t < limit:
        if fn() == want:
            return time.monotonic() - t
        time.sleep(0.02)
    return None


def clean():
    kubectl("-n", NS, "delete", "httproute,agentgatewaypolicy,configmap,listenerset", "-l", "proto=1",
            "--ignore-not-found")
    kubectl("-n", NS, "patch", "gateway", "varco", "--type=json", "-p",
            '[{"op":"remove","path":"/spec/allowedListeners"}]', check=False)
    wait(lambda: get(), 404)
    time.sleep(1)


def settle(seconds=3):
    time.sleep(seconds)


# --- scenarios -------------------------------------------------------------

def no_backstop():
    apply(route()); settle()
    print("route without any policy, no key:", get())


def ordering():
    """Without a backstop: how long is the route open, per publishing order?"""
    for label in ("route then policy (one apply)", "policy then route (one apply)", "two phases: backend added last"):
        results = []
        for _ in range(5):
            clean(); apply(keymap())
            with Probe() as p:
                if label.startswith("route"):
                    apply(route(), protect())
                elif label.startswith("policy"):
                    apply(protect(), route())
                else:
                    apply(route(backends=False), protect())
                    wait(lambda: "Attached=True" in state("p-auth"), True)
                    wait(lambda: get(), 401)
                    apply(route())
                settle(2)
            results.append(p.summary())
        print(label)
        for r in results:
            print("   ", r)


def gateway_backstop():
    apply(backstop()); settle()
    print("backstop state:", state("p-backstop"))
    with Probe() as p:
        apply(route()); settle()
    print("new route, no policy:", p.summary())
    print("other protected API (echo), no key:", get("/echo", "localhost"))
    apply(keymap(), protect()); settle()
    print("with route policy: no key", get(), "| with key", get(key=KEY))
    with Probe() as p:
        delete("agentgatewaypolicy", "p-auth"); settle()
    print("route policy deleted:", p.summary(), "| with key", get(key=KEY))
    for n in range(5):
        clean(); apply(backstop(), keymap()); settle(1)
        with Probe() as p:
            apply(route(), protect()); settle(2)
        print(f"publish trial {n + 1}:", p.summary())
    with Probe() as p:
        delete("httproute", "p"); delete("agentgatewaypolicy", "p-auth"); settle(2)
    print("unpublish (route first):", p.summary())


def broken_policies():
    cases = {
        "wrong target name": protect(target="does-not-exist"),
        "selector matches nothing": protect(sel="empty"),
        "bad CEL only in Deny": policy("p-auth", "HTTPRoute", "p",
                                       {"authorization": {"action": "Deny", "policy": {"matchExpressions": ["((("]}}}),
    }
    for with_backstop in (False, True):
        print("--- with gateway backstop" if with_backstop else "--- without backstop")
        for label, pol in cases.items():
            clean()
            if with_backstop:
                apply(backstop())
            apply(keymap(), route())
            try:
                apply(pol)
            except RuntimeError as e:
                print(f"{label}: rejected by API server: {str(e)[:160]}")
                continue
            settle()
            print(f"{label}: no key {get()} | with key {get(key=KEY)} | {state('p-auth')}")
        clean()
        if with_backstop:
            apply(backstop())
        bad = {"broken": json.dumps({"keyHash": "sha256:zz"})}
        apply(keymap(extra=bad), route(), protect()); settle()
        print(f"one bad key entry: no key {get()} | with good key {get(key=KEY)} | {state('p-auth')}")


def foreign_policy():
    """Somebody else's older Permissive policy on our route."""
    apply(backstop(), route(), protect("p-foreign", sel="empty", mode="Permissive")); settle(2)
    apply(keymap(), protect()); settle()
    print("no key:", get())
    print("ours:   ", state("p-auth"))
    print("foreign:", state("p-foreign"))


def public_and_nested():
    apply(backstop(), keymap(), route(), protect()); settle()
    apply(route("p-pub", path="/status"), protect("p-pub-auth", "p-pub", "empty", "Permissive")); settle()
    print("protected /:", get(), "| public /status:", get("/status"), "| /other:", get("/other"))
    with Probe("/status") as p:
        delete("agentgatewaypolicy", "p-pub-auth"); settle()
    print("public policy deleted:", p.summary())


def listenerset_backstop():
    """Backstop scoped to a listener owned by Varco, leaving the rest of the Gateway alone."""
    kubectl("-n", NS, "patch", "gateway", "varco", "--type=merge", "-p",
            '{"spec":{"allowedListeners":{"namespaces":{"from":"Same"}}}}')
    ls = {"apiVersion": f"{GW}/v1", "kind": "ListenerSet", "metadata": meta("p-ls"),
          "spec": {"parentRef": {"name": "varco"},
                   "listeners": [{"name": "http", "port": 80, "protocol": "HTTP", "hostname": "ls.test",
                                  "allowedRoutes": {"namespaces": {"from": "Same"}}}]}}
    apply(ls, backstop("ListenerSet", "p-ls")); settle(4)
    print("backstop state:", state("p-backstop"))
    parent = {"group": GW, "kind": "ListenerSet", "name": "p-ls", "sectionName": "http"}
    with Probe(host="ls.test") as p:
        apply(route(host="ls.test", parent=parent)); settle()
    print("route on ListenerSet, no policy:", p.summary())
    print("backstop state:", state("p-backstop"))
    apply(route("p-other", host="other.test")); settle()
    print("unprotected route outside the ListenerSet:", get(host="other.test"))
    apply(keymap(), protect()); settle()
    print("with route policy: no key", get(host="ls.test"), "| with key", get(host="ls.test", key=KEY))
    with Probe(host="ls.test") as p:
        delete("agentgatewaypolicy", "p-auth"); settle()
    print("route policy deleted:", p.summary())


def restarts():
    apply(backstop(), keymap(), route(), protect()); settle()
    for what, ns, dep in (("proxy", NS, "varco"), ("controller", "agentgateway-system", "agentgateway"),
                          ("both", None, None)):
        with Probe() as p:
            targets = [(ns, dep)] if ns else [(NS, "varco"), ("agentgateway-system", "agentgateway")]
            for n, d in targets:
                kubectl("-n", n, "rollout", "restart", "deployment", d)
            for n, d in targets:
                kubectl("-n", n, "rollout", "status", "deployment", d, "--timeout=180s")
            settle(5)
        print(f"restart {what}:", p.summary())


def revocation():
    apply(backstop(), route(), protect()); settle()
    added, revoked = [], []
    for _ in range(5):
        apply(keymap()); added.append(wait(lambda: get(key=KEY), 200))
        delete("configmap", "p-key"); revoked.append(wait(lambda: get(key=KEY), 401))
    fmt = lambda xs: [f"{1000 * x:.0f} ms" if x is not None else "TIMEOUT" for x in xs]
    print("key accepted after:", fmt(added))
    print("key refused after: ", fmt(revoked))


def cold_start():
    """Kill every proxy and controller pod at once: no old replica keeps serving."""
    apply(backstop(), keymap(), route(), protect()); settle()
    for n in range(3):
        with Probe() as p:
            kubectl("-n", "agentgateway-system", "delete", "pod", "--all", "--grace-period=0", "--force")
            kubectl("-n", NS, "delete", "pod", "-l", "gateway.networking.k8s.io/gateway-name=varco",
                    "--grace-period=0", "--force")
            settle(3)
            kubectl("-n", "agentgateway-system", "rollout", "status", "deployment", "agentgateway", "--timeout=180s")
            kubectl("-n", NS, "rollout", "status", "deployment", "varco", "--timeout=180s")
            settle(8)
        print(f"cold start {n + 1}:", p.summary(), "| with key", get(key=KEY))


def listenerset_hijack():
    """Can a route on the shared Gateway listener answer for a host owned by Varco's ListenerSet?"""
    kubectl("-n", NS, "patch", "gateway", "varco", "--type=merge", "-p",
            '{"spec":{"allowedListeners":{"namespaces":{"from":"Same"}}}}')
    ls = {"apiVersion": f"{GW}/v1", "kind": "ListenerSet", "metadata": meta("p-ls"),
          "spec": {"parentRef": {"name": "varco"},
                   "listeners": [{"name": "http", "port": 80, "protocol": "HTTP", "hostname": "ls.test",
                                  "allowedRoutes": {"namespaces": {"from": "Same"}}}]}}
    parent = {"group": GW, "kind": "ListenerSet", "name": "p-ls", "sectionName": "http"}
    apply(ls, backstop("ListenerSet", "p-ls"), keymap(), route(host="ls.test", parent=parent), protect()); settle(4)
    apply(route("p-other", host="ls.test", path="/sneak")); settle()
    print("foreign route, same host, longer path, on the Gateway: no key", get("/sneak", "ls.test"))
    with Probe(host="ls.test") as p:
        delete("listenerset", "p-ls"); settle(3)
    print("ListenerSet deleted while routes remain:", p.summary(), "| /sneak", get("/sneak", "ls.test"))


SCENARIOS = [no_backstop, ordering, gateway_backstop, broken_policies, foreign_policy, public_and_nested,
             listenerset_backstop, restarts, revocation, cold_start, listenerset_hijack]

if __name__ == "__main__":
    ctx = kubectl("config", "current-context").strip()
    if ctx != "k3d-varco":
        sys.exit(f"refusing to run on context {ctx}")
    chosen = [s for s in SCENARIOS if not sys.argv[1:] or s.__name__ in sys.argv[1:]]
    try:
        for s in chosen:
            clean()
            print(f"\n=== {s.__name__}", flush=True)
            try:
                s()
            except Exception as e:
                print("FAILED:", str(e)[:400])
            sys.stdout.flush()
    finally:
        clean()
