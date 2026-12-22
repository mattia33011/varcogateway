#!/usr/bin/env python3
"""PROTOTYPE (throwaway). Do backstop, protection and keyless probe hold with an HTTPS ListenerSet?

Runs only against the local k3d-varco cluster. Certificates are throwaway, in a temporary directory.
Usage: python3 prototype/publishing/https.py [scenario ...]
"""
import base64, collections, http.client, json, os, pathlib, socket, ssl, subprocess, sys, tempfile, threading, time

from move import route_ok
from probe import ENV, GW, KEY, NS, apply, auth, clean, delete, get, keymap, kubectl, policy, route, settle, state, wait

A, B = "secure.test", "second.test"
PORT = 18443
TMP = pathlib.Path(tempfile.mkdtemp(prefix="varco-tls-"))
CERTS = {}  # name -> (crt pem, key pem)


# OpenSSL 3.4+ is needed for -not_before/-not_after (the macOS LibreSSL cannot make expired certificates).
OPENSSL = os.environ.get("OPENSSL", "/opt/homebrew/opt/openssl@3/bin/openssl")


def openssl(*args):
    r = subprocess.run([OPENSSL, *args], cwd=TMP, capture_output=True, text=True)
    if r.returncode:
        raise RuntimeError(r.stderr.strip()[-300:])
    return r.stdout


def make_ca():
    (TMP / "ca.cnf").write_text("[req]\ndistinguished_name=dn\nx509_extensions=v3\n[dn]\n"
                                "[v3]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign\n")
    openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", "ca.key", "-out", "ca.crt", "-days", "2",
            "-subj", "/CN=varco-proto-ca", "-config", "ca.cnf")


def make_cert(name, host, expired=False):
    (TMP / f"{name}.ext").write_text(f"subjectAltName=DNS:{host}\nextendedKeyUsage=serverAuth\n")
    openssl("req", "-newkey", "rsa:2048", "-nodes", "-keyout", f"{name}.key", "-out", f"{name}.csr",
            "-subj", f"/CN={name}", "-config", "ca.cnf")
    openssl("x509", "-req", "-in", f"{name}.csr", "-CA", "ca.crt", "-CAkey", "ca.key", "-CAcreateserial",
            "-out", f"{name}.crt", "-sha256", "-extfile", f"{name}.ext",
            *(["-not_before", "20200101000000Z", "-not_after", "20200102000000Z"] if expired else ["-days", "1"]))
    CERTS[name] = ((TMP / f"{name}.crt").read_text(), (TMP / f"{name}.key").read_text())


def secret(name, crt, key, kind="kubernetes.io/tls"):
    b = lambda s: base64.b64encode(s.encode()).decode()
    return {"apiVersion": "v1", "kind": "Secret", "type": kind,
            "metadata": {"name": name, "namespace": NS, "labels": {"proto": "1"}},
            "data": {"tls.crt": b(crt), "tls.key": b(key)}}


def ls_name(host):
    return "p-ls-" + host.split(".")[0]


def listener(host):
    name = ls_name(host)
    ls = {"apiVersion": f"{GW}/v1", "kind": "ListenerSet",
          "metadata": {"name": name, "namespace": NS, "labels": {"proto": "1"}},
          "spec": {"parentRef": {"name": "varco"},
                   "listeners": [{"name": "https", "port": 443, "protocol": "HTTPS", "hostname": host,
                                  "tls": {"mode": "Terminate", "certificateRefs": [{"name": name + "-tls"}]},
                                  "allowedRoutes": {"namespaces": {"from": "Same"}}}]}}
    return [ls, policy(name + "-bs", "ListenerSet", name, auth("nobody"))]


def api(host, name="p", public=False, with_policy=True):
    parent = {"group": GW, "kind": "ListenerSet", "name": ls_name(host), "sectionName": "https"}
    objs = [route(name, host=host, parent=parent)]
    if with_policy:
        sel, mode = ("empty", "Permissive") if public else ("p", "Strict")
        objs.append(policy(name + "-auth", "HTTPRoute", name, auth(sel, mode)))
    return objs


# --- client ----------------------------------------------------------------

def request(host=A, sni="=", key=False, verify=False):
    """Connects like probeAddress would: fixed address, chosen SNI and Host.
    Returns (status | 'tls' | 'badcert' | 'err', name of the served certificate)."""
    sni = host if sni == "=" else sni
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    if verify:
        ctx.load_verify_locations(str(TMP / "ca.crt"))
    else:
        ctx.check_hostname = False
        ctx.verify_mode = ssl.CERT_NONE
    c, cert = http.client.HTTPConnection(host, timeout=2), None
    try:
        raw = socket.create_connection(("127.0.0.1", PORT), timeout=2)
        c.sock = ctx.wrap_socket(raw, server_hostname=sni)
        der = c.sock.getpeercert(binary_form=True)
        cert = next((n for n, (pem, _) in CERTS.items() if ssl.PEM_cert_to_DER_cert(pem) == der), "unknown")
        c.request("GET", "/", headers={"Authorization": "Bearer " + KEY} if key else {})
        r = c.getresponse()
        r.read()
        return r.status, cert
    except ssl.CertificateError as e:
        return "badcert: " + str(getattr(e, "verify_message", e)), cert
    except ssl.SSLError as e:
        return "tls: " + str(e.reason or "error"), cert
    except Exception as e:
        return "err: " + type(e).__name__, cert
    finally:
        c.close()


class Forward:
    """kubectl port-forward to the proxy pod's port 443, restarted whenever it dies."""

    def __enter__(self):
        self.stop, self.proc, self.restarts = threading.Event(), None, 0

        def run():
            while not self.stop.is_set():
                pod = kubectl("-n", NS, "get", "pod", "-l", "gateway.networking.k8s.io/gateway-name=varco",
                              "--field-selector=status.phase=Running", "-o", "name", check=False).split()
                if pod:
                    self.proc = subprocess.Popen(["kubectl", "-n", NS, "port-forward", pod[-1], f"{PORT}:443"],
                                                 env=ENV, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                    self.proc.wait()
                    self.restarts += 1
                time.sleep(0.3)
        self.t = threading.Thread(target=run, daemon=True)
        self.t.start()
        time.sleep(2)
        return self

    def __exit__(self, *_):
        self.stop.set()
        if self.proc:
            self.proc.terminate()
        self.t.join(timeout=5)


class Sampler:
    def __init__(self, **kw):
        self.kw, self.seen, self.stop = kw, [], threading.Event()

    def __enter__(self):
        def run():
            while not self.stop.is_set():
                self.seen.append(request(**self.kw))
                time.sleep(0.01)
        self.t = threading.Thread(target=run, daemon=True)
        self.t.start()
        time.sleep(0.3)
        return self

    def __exit__(self, *_):
        self.stop.set()
        self.t.join()

    def summary(self):
        return (f"{dict(collections.Counter(s for s, _ in self.seen))} "
                f"certs {dict(collections.Counter(c for _, c in self.seen))}")


# --- statuses --------------------------------------------------------------

def conds(cs):
    return " ".join(f"{c['type']}={c['status']}/{c['reason']}" for c in cs)


def ls_state(host=A):
    o = json.loads(kubectl("-n", NS, "get", "listenerset", ls_name(host), "-o", "json"))
    st = o.get("status", {})
    out = ["set: " + conds(st.get("conditions", []))]
    out += ["listener: " + conds(x.get("conditions", [])) for x in st.get("listeners", [])]
    return "\n      ".join(out)


def show(host=A, name="p"):
    print("     ", ls_state(host))
    print("      backstop:", state(ls_name(host) + "-bs"))
    print("      route ok:", route_ok(name), "| route policy:", state(name + "-auth"))
    print("      no key:", request(host), "| with key:", request(host, key=True))
    print("      verified, no key:", request(host, verify=True)[0], "| plain HTTP, same host:", get("/", host))


def reset():
    clean()
    kubectl("-n", NS, "delete", "secret", "-l", "proto=1", "--ignore-not-found")
    kubectl("-n", NS, "patch", "gateway", "varco", "--type=merge", "-p",
            '{"spec":{"allowedListeners":{"namespaces":{"from":"Same"}}}}')
    apply(keymap())


def serving(host=A, cert="good"):
    reset()
    apply(secret(ls_name(host) + "-tls", *CERTS[cert]), *listener(host), *api(host))
    if wait(lambda: request(host, key=True)[0], 200) is None:
        raise RuntimeError(f"never served: {request(host, key=True)}\n{ls_state(host)}")
    settle(1)


# --- scenarios -------------------------------------------------------------

def valid():
    serving()
    show()
    delete("agentgatewaypolicy", "p-auth")
    delete("httproute", "p")
    settle(2)
    print("  backstop, no route, no key:", request()[0])
    with Sampler() as s:
        apply(*api(A, with_policy=False))
        settle()
    print("  route without policy, no key:", s.summary())
    apply(*api(A))
    settle(2)
    with Sampler() as s:
        delete("agentgatewaypolicy", "p-auth")
        settle()
    print("  route policy deleted, no key:", s.summary(), "| with key:", request(key=True)[0])
    for n in range(5):
        delete("httproute", "p")
        delete("agentgatewaypolicy", "p-auth")
        settle(1)
        with Sampler() as s:
            apply(*api(A))
            settle(2)
        print(f"  publish trial {n + 1}:", s.summary())


def bad_certificates():
    """Everything applied from scratch with a certificate that is wrong in some way."""
    good, other = CERTS["good"], CERTS["rotated"]
    cases = {
        "secret missing": None,
        "garbage PEM": ("not a certificate", "not a key"),
        "key does not match": (good[0], other[1]),
        "secret of type Opaque": (*good, "Opaque"),
        "expired": CERTS["expired"],
        "issued for another host": CERTS["wronghost"],
    }
    for label, data in cases.items():
        reset()
        objs = [*listener(A), *api(A)]
        if data:
            objs.insert(0, secret(ls_name(A) + "-tls", *data))
        try:
            apply(*objs)
        except RuntimeError as e:
            print(f"  {label}: rejected by API server: {str(e)[:200]}")
            continue
        settle(5)
        print(f"  {label}")
        show()


def changes_while_serving():
    name = ls_name(A) + "-tls"
    cases = {
        "rotate to a new valid certificate": lambda: apply(secret(name, *CERTS["rotated"])),
        "replace with garbage": lambda: apply(secret(name, "not a certificate", "not a key")),
        "replace with expired": lambda: apply(secret(name, *CERTS["expired"])),
        "delete the secret": lambda: delete("secret", name),
    }
    for label, change in cases.items():
        serving()
        with Sampler(key=True) as s:
            change()
            settle(5)
        print(f"  {label}\n      during, with key: {s.summary()}")
        show()
    print("  ... then restart the proxy with the secret still missing")
    kubectl("-n", NS, "rollout", "restart", "deployment", "varco")
    kubectl("-n", NS, "rollout", "status", "deployment", "varco", "--timeout=180s")
    settle(15)
    show()
    print("  other HTTP API on the Gateway, no key:", get("/echo", "localhost"))


def sni_and_host():
    """Two Varco hosts on port 443: can SNI and Host disagree their way past a protection?"""
    for label, with_policy in (("B protected", True), ("B with a route but no policy (backstop only)", False)):
        reset()
        apply(secret(ls_name(A) + "-tls", *CERTS["good"]), secret(ls_name(B) + "-tls", *CERTS["second"]),
              *listener(A), *listener(B), *api(A, "p-a", public=True), *api(B, "p-b", with_policy=with_policy))
        if wait(lambda: request(A)[0], 200) is None:
            raise RuntimeError(f"public A never answered: {request(A)}")
        settle(3)
        print(f"  A public, {label}")
        for desc, kw in (("SNI B, Host B", dict(host=B)), ("SNI A, Host B", dict(host=B, sni=A)),
                         ("SNI B, Host A", dict(host=A, sni=B)), ("no SNI, Host B", dict(host=B, sni=None)),
                         ("unknown SNI, Host B", dict(host=B, sni="nobody.test"))):
            print(f"      {desc}: {request(**kw)}")


def recovery():
    """Certificate comes back while the route has no policy: does the route answer before the backstop?
    A second valid listener keeps port 443 open, so the port-forward stays up throughout."""
    name = ls_name(A) + "-tls"
    reset()
    apply(secret(name, *CERTS["good"]), secret(ls_name(B) + "-tls", *CERTS["second"]), *listener(A), *listener(B),
          *api(A, with_policy=False))
    if wait(lambda: request(A)[0], 401) is None:
        raise RuntimeError(f"backstop never answered: {request(A)}")
    for n in range(10):
        delete("secret", name)
        settle(2)
        with Sampler() as s:
            apply(secret(name, *CERTS["good"]))
            settle(3)
        print(f"  secret restored, trial {n + 1}:", s.summary())
    for n in range(3):
        with Sampler() as s:
            kubectl("-n", NS, "rollout", "restart", "deployment", "varco")
            kubectl("-n", NS, "rollout", "status", "deployment", "varco", "--timeout=180s")
            settle(8)
        print(f"  proxy restart, trial {n + 1}:", s.summary())


SCENARIOS = [valid, bad_certificates, changes_while_serving, sni_and_host, recovery]

if __name__ == "__main__":
    ctx = kubectl("config", "current-context").strip()
    if ctx != "k3d-varco":
        sys.exit(f"refusing to run on context {ctx}")
    try:
        make_ca()
        for n, h in (("good", A), ("rotated", A), ("expired", A), ("wronghost", "wrong.test"), ("second", B)):
            make_cert(n, h, expired=n == "expired")
        print(openssl("x509", "-in", "expired.crt", "-noout", "-dates").strip())
        chosen = [s for s in SCENARIOS if not sys.argv[1:] or s.__name__ in sys.argv[1:]]
        with Forward() as fwd:
            for s in chosen:
                print(f"\n=== {s.__name__}", flush=True)
                try:
                    s()
                except Exception as e:
                    print("FAILED:", str(e)[:800])
                sys.stdout.flush()
            print("\nport-forward restarts:", fwd.restarts)
    finally:
        clean()
        kubectl("-n", NS, "delete", "secret", "-l", "proto=1", "--ignore-not-found")
        for f in TMP.iterdir():
            f.unlink()
        TMP.rmdir()
