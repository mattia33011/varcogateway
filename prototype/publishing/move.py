#!/usr/bin/env python3
"""PROTOTYPE (throwaway). In what order can a deployed API change host or prefix?

Runs only against the local k3d-varco cluster. Reuses probe.py.
Usage: python3 prototype/publishing/move.py [scenario ...]
"""
import collections, json, sys, threading, time

from probe import (GW, KEY, NS, apply, auth, clean, delete, get, keymap, kubectl, policy, route, settle,
                   state, wait)

OLD, NEW = "old.test", "new.test"
TRIALS = 5


class Sampler:
    """Hammers several URLs in parallel; remembers (time, status) for each."""

    def __init__(self, **targets):  # name -> (host, path, with_key)
        self.targets, self.seen, self.stop = targets, {n: [] for n in targets}, threading.Event()

    def __enter__(self):
        def run(n, host, path, key):
            while not self.stop.is_set():
                self.seen[n].append((time.monotonic(), get(path, host, KEY if key else None)))
                time.sleep(0.005)
        self.threads = [threading.Thread(target=run, args=(n, *t), daemon=True) for n, t in self.targets.items()]
        for t in self.threads:
            t.start()
        time.sleep(0.3)
        return self

    def __exit__(self, *_):
        self.stop.set()
        for t in self.threads:
            t.join()

    def counts(self, n):
        return dict(collections.Counter(s for _, s in self.seen[n]))

    def hits(self, n, status=200):
        return sum(1 for _, s in self.seen[n] if s == status)

    def blackout(self, *names):
        """Longest stretch (ms) between two 200 answers from any of the named targets."""
        ok = sorted(t for n in names for t, s in self.seen[n] if s == 200)
        return round(1000 * max((b - a for a, b in zip(ok, ok[1:])), default=0)) if ok else "never 200"

    def report(self, label):
        print(f"  {label}: " + " | ".join(f"{n} {self.counts(n)}" for n in self.targets))


def listener(host):
    name = "p-ls-" + host.split(".")[0]
    ls = {"apiVersion": f"{GW}/v1", "kind": "ListenerSet", "metadata": {"name": name, "namespace": NS,
                                                                        "labels": {"proto": "1"}},
          "spec": {"parentRef": {"name": "varco"},
                   "listeners": [{"name": "http", "port": 80, "protocol": "HTTP", "hostname": host,
                                  "allowedRoutes": {"namespaces": {"from": "Same"}}}]}}
    return [ls, policy(name + "-bs", "ListenerSet", name, auth("nobody"))]


def api_route(name, host, path):
    parent = {"group": GW, "kind": "ListenerSet", "name": "p-ls-" + host.split(".")[0], "sectionName": "http"}
    return route(name, host=host, path=path, parent=parent)


def api_policy(name, public):
    sel, mode = ("empty", "Permissive") if public else ("p", "Strict")
    return policy(name + "-auth", "HTTPRoute", name, auth(sel, mode))


def route_ok(name):
    o = json.loads(kubectl("-n", NS, "get", "httproute", name, "-o", "json"))
    gen = o["metadata"]["generation"]
    parents = o.get("status", {}).get("parents", [])
    return bool(parents) and all(
        {"Accepted", "ResolvedRefs"} <= {c["type"] for c in p["conditions"]
                                         if c["status"] == "True" and c.get("observedGeneration") == gen}
        for p in parents)


def statuses_ok(name):
    """What Varco can read without owning a key."""
    s = state(name + "-auth")
    return route_ok(name) and "Accepted=True/Valid" in s and "Attached=True" in s


def setup(public=False, path="/a"):
    clean()
    kubectl("-n", NS, "patch", "gateway", "varco", "--type=merge", "-p",
            '{"spec":{"allowedListeners":{"namespaces":{"from":"Same"}}}}')
    apply(*listener(OLD), keymap(), api_route("p-v1", OLD, path), api_policy("p-v1", public))
    if wait(lambda: get(path, OLD, KEY), 200) is None:
        raise RuntimeError("setup: old address never answered")
    settle(1)


def prepare_new_host():
    apply(*listener(NEW))
    if wait(lambda: "Attached=True" in state("p-ls-new-bs"), True) is None:
        raise RuntimeError("new host backstop never attached: " + state("p-ls-new-bs"))
    settle(2)


def remove_old():
    delete("httproute", "p-v1")
    delete("agentgatewaypolicy", "p-v1-auth")
    delete("listenerset", "p-ls-old")
    delete("agentgatewaypolicy", "p-ls-old-bs")


# --- scenarios -------------------------------------------------------------

def prefix_in_place():
    """Same host, same route object, only the path changes."""
    for public in (False, True):
        print("public API" if public else "protected API")
        for n in range(TRIALS):
            setup(public)
            k = not public
            with Sampler(a=(OLD, "/a", k), b=(OLD, "/b", k), a_nokey=(OLD, "/a", False),
                         b_nokey=(OLD, "/b", False)) as s:
                apply(api_route("p-v1", OLD, "/b"))
                settle(2)
            print(f"  trial {n + 1}: blackout {s.blackout('a', 'b')} ms, open without key "
                  f"{'n/a' if public else s.hits('a_nokey') + s.hits('b_nokey')}")
        s.report("last trial")


def host_in_place():
    """New listener and backstop first, then the same route object moves."""
    for public in (False, True):
        print("public API" if public else "protected API")
        for n in range(TRIALS):
            setup(public)
            prepare_new_host()
            if n == 0:
                print("  new host with backstop and no route, no key:", get("/a", NEW))
            k = not public
            with Sampler(old=(OLD, "/a", k), new=(NEW, "/a", k), old_nokey=(OLD, "/a", False),
                         new_nokey=(NEW, "/a", False)) as s:
                apply(api_route("p-v1", NEW, "/a"))
                settle(2)
            print(f"  trial {n + 1}: blackout {s.blackout('old', 'new')} ms, open without key "
                  f"{'n/a' if public else s.hits('old_nokey') + s.hits('new_nokey')}")
        s.report("last trial")


def host_side_by_side():
    """New route and policy beside the old ones; old removed as soon as the new statuses are good."""
    for public in (False, True):
        print("public API" if public else "protected API")
        for n in range(TRIALS):
            setup(public)
            prepare_new_host()
            k = not public
            with Sampler(old=(OLD, "/a", k), new=(NEW, "/a", k), old_nokey=(OLD, "/a", False),
                         new_nokey=(NEW, "/a", False)) as s:
                apply(api_route("p-v2", NEW, "/a"), api_policy("p-v2", public))
                took = wait(lambda: statuses_ok("p-v2"), True)
                good = time.monotonic()
                remove_old()
                settle(2)
            late = sum(1 for t, st in s.seen["new"] if t > good and st != 200)
            print(f"  trial {n + 1}: statuses good after {took and round(1000 * took)} ms, new address refusing "
                  f"afterwards {late}, blackout {s.blackout('old', 'new')} ms, open without key "
                  f"{'n/a' if public else s.hits('old_nokey') + s.hits('new_nokey')}")
        s.report("last trial")


def protection_and_host():
    """Host and protection change in the same Deploy. Forbidden: 200 without key on the protected side."""
    for old_public in (True, False):
        new_public = not old_public
        forbidden = "new_nokey" if old_public else "old_nokey"
        print(f"{'public -> protected' if old_public else 'protected -> public'} (forbidden: {forbidden} = 200)")
        for method in ("in place, route first", "in place, policy first", "side by side"):
            res = []
            for _ in range(TRIALS):
                setup(old_public)
                prepare_new_host()
                with Sampler(old_nokey=(OLD, "/a", False), new_nokey=(NEW, "/a", False)) as s:
                    if method == "side by side":
                        apply(api_route("p-v2", NEW, "/a"), api_policy("p-v2", new_public))
                        wait(lambda: statuses_ok("p-v2"), True)
                        remove_old()
                    else:
                        objs = [api_route("p-v1", NEW, "/a"), api_policy("p-v1", new_public)]
                        apply(*(objs if method.endswith("route first") else objs[::-1]))
                    settle(2)
                res.append(s.hits(forbidden))
            print(f"  {method}: forbidden answers per trial {res}")


def failed_preparation():
    """The new pair is broken: does the old address keep answering, and does the new one stay closed?"""
    cases = {
        "policy with wrong target": policy("p-v2-auth", "HTTPRoute", "does-not-exist", auth("p")),
        "policy with bad CEL only": policy("p-v2-auth", "HTTPRoute", "p-v2",
                                           {"authorization": {"action": "Deny",
                                                              "policy": {"matchExpressions": ["((("]}}}),
    }
    for label, bad in cases.items():
        for public in (False, True):
            setup(public)
            prepare_new_host()
            with Sampler(old=(OLD, "/a", not public), new_nokey=(NEW, "/a", False)) as s:
                apply(api_route("p-v2", NEW, "/a"), bad)
                settle(3)
                seen, rok = state("p-v2-auth"), route_ok("p-v2")
                delete("httproute", "p-v2")
                delete("agentgatewaypolicy", "p-v2-auth")
                settle(2)
            s.report(f"{label}, {'public' if public else 'protected'} (route ok: {rok}; {seen})")


SCENARIOS = [prefix_in_place, host_in_place, host_side_by_side, protection_and_host, failed_preparation]

if __name__ == "__main__":
    ctx = kubectl("config", "current-context").strip()
    if ctx != "k3d-varco":
        sys.exit(f"refusing to run on context {ctx}")
    chosen = [s for s in SCENARIOS if not sys.argv[1:] or s.__name__ in sys.argv[1:]]
    try:
        for s in chosen:
            print(f"\n=== {s.__name__}", flush=True)
            try:
                s()
            except Exception as e:
                print("FAILED:", str(e)[:400])
            sys.stdout.flush()
    finally:
        clean()
