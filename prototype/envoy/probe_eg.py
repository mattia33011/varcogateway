#!/usr/bin/env python3
"""PROTOTYPE (throwaway). Does the core's safe order hold on Envoy Gateway?

Runs only against the local k3d-varco-eg cluster (see up.sh).
Usage: python3 prototype/envoy/probe_eg.py [scenario ...]
"""
import base64, collections, json, pathlib, secrets, sys, threading, time

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "publishing"))
import probe  # noqa: E402
from move import Sampler, route_ok  # noqa: E402
from probe import GW, KEY, NS, Probe, apply, delete, get, kubectl, route, settle, wait  # noqa: E402

probe.ENV["KUBECONFIG"] = str(HERE.parents[1] / ".local/kubeconfig-eg")
EG = "gateway.envoyproxy.io"
KEY2 = secrets.token_hex(32)
HOST = "a.test"


def meta(name):
    return {"name": name, "namespace": NS, "labels": {"proto": "1"}}


def secret(name, entries):
    return {"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": meta(name),
            "data": {k: base64.b64encode(v.encode()).decode() for k, v in entries.items()}}


def sp(name, kind, target, spec, section=None):
    ref = {"group": GW, "kind": kind, "name": target, **({"sectionName": section} if section else {})}
    return {"apiVersion": f"{EG}/v1alpha1", "kind": "SecurityPolicy", "metadata": meta(name),
            "spec": {"targetRefs": [ref], **spec}}


DENY = {"authorization": {"defaultAction": "Deny"}}
ALLOW = {"authorization": {"defaultAction": "Allow"}}


def keyauth(*refs):
    return {"apiKeyAuth": {"credentialRefs": [{"group": "", "kind": "Secret", "name": r} for r in refs],
                           "extractFrom": [{"headers": ["Authorization"]}]}}


def listener(name="p-ls", host=HOST):
    return {"apiVersion": f"{GW}/v1", "kind": "ListenerSet", "metadata": meta(name),
            "spec": {"parentRef": {"name": "varco"},
                     "listeners": [{"name": "http", "port": 80, "protocol": "HTTP", "hostname": host,
                                    "allowedRoutes": {"namespaces": {"from": "Same"}}}]}}


def backstop(ls="p-ls", spec=DENY):
    return sp(ls + "-bs", "ListenerSet", ls, spec)


def api_route(name="p", ls="p-ls", host=HOST, path="/"):
    r = route(name, host=host, path=path, parent={"group": GW, "kind": "ListenerSet", "name": ls,
                                                  "sectionName": "http"})
    r["spec"]["rules"][0]["name"] = "main"
    return r


def protect(name="p", refs=("p-c1",)):
    return sp(name + "-auth", "HTTPRoute", name, keyauth(*refs))


def consumer(name="p-c1", key=KEY, client="c1.k1"):
    return secret(name, {client: key})


def conds(cs):
    return " ".join(f"{c['type']}={c['status']}/{c['reason']}" for c in cs)


def state(name, kind="securitypolicy"):
    o = json.loads(kubectl("-n", NS, "get", kind, name, "-o", "json"))
    gen, out = o["metadata"]["generation"], []
    for a in o.get("status", {}).get("ancestors", []):
        stale = any(c.get("observedGeneration", gen) != gen for c in a.get("conditions", []))
        out.append(f"{a['ancestorRef'].get('kind', 'Gateway')}/{a['ancestorRef']['name']}: "
                   f"{conds(a.get('conditions', []))}{' (stale)' if stale else ''}")
    return "; ".join(out) or "no status"


def ls_state(name="p-ls"):
    o = json.loads(kubectl("-n", NS, "get", "listenerset", name, "-o", "json"))
    return conds(o.get("status", {}).get("conditions", []))


def accepted(name):
    s = state(name)
    return "Accepted=True" in s and "Accepted=False" not in s and "Overridden" not in s and "(stale)" not in s


def statuses_ok(name="p"):
    return route_ok(name) and accepted(name + "-auth")


def clean():
    kubectl("-n", NS, "delete", "httproute,securitypolicy,secret,listenerset", "-l", "proto=1", "--ignore-not-found")
    wait(lambda: get("/", HOST), 404)
    time.sleep(1)


def base(spec=DENY):
    """Listener and backstop, as the core prepares a host."""
    clean()
    apply(listener(), backstop(spec=spec), consumer())
    settle(3)


def served(spec=DENY):
    base(spec)
    apply(api_route(), protect())
    if wait(lambda: get("/", HOST, KEY), 200) is None:
        raise RuntimeError(f"never served: {state('p-auth')}")
    settle(1)


def codes():
    return f"no key {get('/', HOST)} | wrong key {get('/', HOST, 'wrong')} | key {get('/', HOST, KEY)}"


# --- scenarios -------------------------------------------------------------

def baseline():
    clean()
    apply(listener(), api_route())
    settle(4)
    print("  no backstop, route without policy:", codes())


def backstops():
    for label, spec in (("authorization defaultAction Deny", DENY), ("apiKeyAuth on an empty Secret", keyauth("p-empty"))):
        clean()
        apply(secret("p-empty", {}), listener(), backstop(spec=spec), consumer())
        settle(4)
        print(f"  backstop = {label}")
        print("    listenerset:", ls_state())
        print("    state before any route:", state("p-ls-bs"), "| no key:", get("/", HOST))
        with Probe(host=HOST) as p:
            apply(api_route())
            settle(3)
        print("    route without policy:", p.summary(), "|", codes())
        print("    state with route:", state("p-ls-bs"))
        apply(protect())
        settle(3)
        print("    with route policy:", codes())
        print("    route policy:", state("p-auth"), "\n    backstop:", state("p-ls-bs"))
        with Probe(host=HOST) as p:
            delete("securitypolicy", "p-auth")
            settle(3)
        print("    route policy deleted:", p.summary(), "|", codes())


def publishing():
    for label in ("route then policy", "policy then route", "policy first and waited, route later"):
        res = []
        for _ in range(5):
            base()
            with Probe(host=HOST) as p:
                if label == "route then policy":
                    apply(api_route(), protect())
                elif label == "policy then route":
                    apply(protect(), api_route())
                else:
                    apply(protect())
                    settle(2)
                    orphan = state("p-auth")
                    apply(api_route())
                settle(2)
            res.append(p.summary())
        print(" ", label, f"(policy without route: {orphan})" if "waited" in label else "")
        for r in res:
            print("     ", r)
    with Probe(host=HOST) as p:
        delete("httproute", "p")
        delete("securitypolicy", "p-auth")
        settle(2)
    print("  withdraw, route first:", p.summary())


def status_timing():
    for n in range(8):
        base()
        t = time.monotonic()
        apply(api_route(), protect())
        s = wait(statuses_ok, True)
        good = time.monotonic()
        first = get("/", HOST, KEY)
        k = wait(lambda: get("/", HOST, KEY), 200)
        print(f"  trial {n + 1}: statuses good after {s and round(1000 * (good - t))} ms; first keyed request then: "
              f"{first}; 200 after further {k and round(1000 * k)} ms")


def broken():
    cases = {
        "wrong target name": ([sp("p-auth", "HTTPRoute", "does-not-exist", keyauth("p-c1"))], []),
        "wrong rule sectionName": ([sp("p-auth", "HTTPRoute", "p", keyauth("p-c1"), section="nope")], []),
        "only secret missing": ([protect(refs=("p-gone",))], []),
        "one secret present, one missing": ([protect(refs=("p-c1", "p-gone"))], []),
        "same key value under two client ids": ([protect(refs=("p-c1", "p-c2"))], [consumer("p-c2", KEY, "c2.k1")]),
        "secret with no keys": ([protect(refs=("p-empty",))], [secret("p-empty", {})]),
        "no accesses: authorization Deny": ([sp("p-auth", "HTTPRoute", "p", DENY)], []),
    }
    for label, (pols, extra) in cases.items():
        base()
        try:
            with Probe(host=HOST) as p:
                apply(*extra, api_route(), *pols)
                settle(3)
        except RuntimeError as e:
            print(f"  {label}: rejected by API server: {str(e)[:200]}")
            continue
        print(f"  {label}: {codes()}\n      seen without key {p.summary()}; route ok {route_ok('p')}; {state(pols[0]['metadata']['name'])}")
    base()
    try:
        apply(api_route(), sp("p-auth", "HTTPRoute", "p", {"apiKeyAuth": {"credentialRefs": [], "extractFrom": [{"headers": ["Authorization"]}]}}))
        settle(3)
        print("  empty credentialRefs:", codes(), state("p-auth"))
    except RuntimeError as e:
        print("  empty credentialRefs: rejected by API server:", str(e)[:200])


def public_and_nested():
    served()
    apply(api_route("p-pub", path="/status"), sp("p-pub-auth", "HTTPRoute", "p-pub", ALLOW))
    settle(3)
    print("  protected /:", get("/", HOST), "| public /status:", get("/status", HOST), "| public with a key:",
          get("/status", HOST, KEY))
    print("  public policy:", state("p-pub-auth"))
    with Probe("/status", HOST) as p:
        delete("securitypolicy", "p-pub-auth")
        settle(3)
    print("  public policy deleted:", p.summary())


def foreign():
    for label, pol in (("older policy on our route, Allow", sp("p-foreign", "HTTPRoute", "p", ALLOW)),
                       ("older policy on our rule (sectionName), Allow", sp("p-foreign", "HTTPRoute", "p", ALLOW, section="main"))):
        base()
        apply(api_route(), pol)
        settle(2)
        apply(protect())
        settle(3)
        print(f"  {label}: {codes()}\n      ours:    {state('p-auth')}\n      foreign: {state('p-foreign')}")
    served()
    apply(sp("p-foreign", "HTTPRoute", "p", ALLOW))
    settle(3)
    print(f"  newer policy on our route, Allow: {codes()}\n      ours:    {state('p-auth')}\n      foreign: {state('p-foreign')}")
    served()
    apply(sp("p-foreign", "HTTPRoute", "p", ALLOW, section="main"))
    settle(3)
    print(f"  newer policy on our rule, Allow: {codes()}\n      ours:    {state('p-auth')}\n      foreign: {state('p-foreign')}")
    served()
    r = route("p-other", host=HOST, path="/sneak")
    apply(r)
    settle(3)
    print("  foreign route on the Gateway listener, same host, longer path: no key", get("/sneak", HOST),
          "| route ok:", route_ok("p-other"))
    with Probe(host=HOST) as p:
        delete("listenerset", "p-ls")
        settle(3)
    print("  ListenerSet deleted while routes remain:", p.summary(), "| /sneak", get("/sneak", HOST))


def keys():
    base()
    apply(consumer("p-c2", KEY2, "c2.k1"), api_route(), protect(refs=("p-c1", "p-c2")))
    wait(lambda: get("/", HOST, KEY2), 200)
    settle(1)
    both = lambda: (get("/", HOST, KEY), get("/", HOST, KEY2))
    print("  two consumers:", both())
    times = []
    for _ in range(5):
        apply(secret("p-c2", {}))
        times.append(wait(lambda: get("/", HOST, KEY2), 401))
        apply(consumer("p-c2", KEY2, "c2.k1"))
        wait(lambda: get("/", HOST, KEY2), 200)
    print("  key removed from its Secret, refused after ms:", [t and round(1000 * t) for t in times])
    with Sampler(c1=(HOST, "/", True)) as s:
        apply(protect(refs=("p-c1",)))
        t = wait(lambda: get("/", HOST, KEY2), 401)
        delete("secret", "p-c2")
        settle(3)
    print(f"  consumer removed (ref first, then Secret): refused after {t and round(1000 * t)} ms; other consumer {s.counts('c1')}")
    apply(consumer("p-c2", KEY2, "c2.k1"), protect(refs=("p-c1", "p-c2")))
    wait(lambda: get("/", HOST, KEY2), 200)
    delete("secret", "p-c2")
    settle(3)
    print("  Secret deleted while still referenced:", both(), "| no key", get("/", HOST), "|", state("p-auth"))


def move():
    for n in range(5):
        served()
        apply(listener("p-ls2", "b.test"), backstop("p-ls2"))
        wait(lambda: "Accepted=True" in ls_state("p-ls2"), True)
        settle(2)
        if n == 0:
            print("  new host, backstop and no route:", get("/", "b.test"), "|", state("p-ls2-bs"))
        with Sampler(old=(HOST, "/", True), new=("b.test", "/", True), old_nokey=(HOST, "/", False),
                     new_nokey=("b.test", "/", False)) as s:
            apply(api_route("p2", "p-ls2", "b.test"), protect("p2"))
            took = wait(lambda: statuses_ok("p2"), True)
            good = time.monotonic()
            for kind, name in (("httproute", "p"), ("securitypolicy", "p-auth"), ("listenerset", "p-ls"),
                               ("securitypolicy", "p-ls-bs")):
                delete(kind, name)
            settle(2)
        late = sum(1 for t, st in s.seen["new"] if t > good and st != 200)
        print(f"  trial {n + 1}: statuses good {took is not None}; new refusing afterwards {late}; blackout "
              f"{s.blackout('old', 'new')} ms; open without key {s.hits('old_nokey') + s.hits('new_nokey')}")
    s.report("last trial")


def restarts():
    served()
    apply(api_route("p-bare", path="/bare"))
    settle(2)
    ns = "envoy-gateway-system"
    sel = "gateway.envoyproxy.io/owning-gateway-name=varco"
    proxy = kubectl("-n", ns, "get", "deploy", "-l", sel, "-o", "name").strip()
    for what, targets in (("controller", ["deployment/envoy-gateway"]), ("proxy", [proxy]), ("both", ["deployment/envoy-gateway", proxy])):
        with Sampler(nokey=(HOST, "/", False), bare=(HOST, "/bare", False)) as s:
            for t in targets:
                kubectl("-n", ns, "rollout", "restart", t)
            for t in targets:
                kubectl("-n", ns, "rollout", "status", t, "--timeout=180s")
            settle(8)
        s.report(f"restart {what}")
    for n in range(3):
        with Sampler(nokey=(HOST, "/", False), bare=(HOST, "/bare", False)) as s:
            kubectl("-n", ns, "delete", "pod", "--all", "--grace-period=0", "--force")
            settle(3)
            kubectl("-n", ns, "rollout", "status", "deployment/envoy-gateway", "--timeout=180s")
            kubectl("-n", ns, "rollout", "status", proxy, "--timeout=180s")
            settle(10)
        s.report(f"cold start {n + 1}")
    print("  with key afterwards:", get("/", HOST, KEY))


def leak():
    """Backstop on an empty Secret: does another route's key open a route that has no policy?"""
    base(keyauth("p-empty"))
    apply(secret("p-empty", {}), api_route(), protect(), api_route("p-bare", path="/bare"))
    wait(lambda: get("/", HOST, KEY), 200)
    settle(3)
    print("  protected route with its key:", get("/", HOST, KEY), "| bare route with that key:",
          get("/bare", HOST, KEY), "| bare route without key:", get("/bare", HOST))
    with Sampler(bare=(HOST, "/bare", True)) as s:
        for _ in range(5):
            delete("securitypolicy", "p-auth")
            settle(1)
            apply(protect())
            settle(1)
    s.report("bare route hammered with that key while the other policy is removed and re-added")


def many_secrets():
    """How many Secrets may one policy reference? (one Secret per Key)"""
    for n in (16, 64, 65, 200):
        base()
        names = [f"p-k{i}" for i in range(n)]
        objs = [secret(x, {x: secrets.token_hex(32)}) for x in names[:-1]] + [secret(names[-1], {names[-1]: KEY2})]
        try:
            apply(*objs, api_route(), protect(refs=names))
        except RuntimeError as e:
            print(f"  {n} refs: rejected: {str(e)[-250:]}")
            continue
        took = wait(lambda: get("/", HOST, KEY2), 200)
        print(f"  {n} refs: last key accepted: {took is not None}; {state('p-auth')}")


SCENARIOS = [baseline, backstops, publishing, status_timing, broken, public_and_nested, foreign, keys, move, restarts, leak, many_secrets]

if __name__ == "__main__":
    ctx = kubectl("config", "current-context").strip()
    if ctx != "k3d-varco-eg":
        sys.exit(f"refusing to run on context {ctx}")
    chosen = [s for s in SCENARIOS if not sys.argv[1:] or s.__name__ in sys.argv[1:]]
    try:
        for s in chosen:
            print(f"\n=== {s.__name__}", flush=True)
            try:
                s()
            except Exception as e:
                print("FAILED:", str(e)[:600])
            sys.stdout.flush()
    finally:
        clean()
