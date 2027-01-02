#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0

# Updates a published version of Varco to the code of this tree, as a person does with
# Helm, while requests go on. On a k3d cluster of its own, which it deletes at the end.
#
#   dev/cluster/update.sh 0.5.0
#   IMPLEMENTATION=envoy-gateway dev/cluster/update.sh 0.6.0-rc.1
#
# It installs the version from the public registry, creates a Protected and a Public API
# and some Keys, and runs `helm upgrade` with the chart and an image of this tree and the
# same values. It fails if a request without a Key ever gets a 200, if more than MAX_REFUSED
# requests with a Key were refused, if a step by hand is needed, or if what is in the
# cluster afterwards is not what a new installation makes.
#
#   BACK=1           then goes back to the old version (helm rollback) and forward again,
#                    with the same rules. There is no way back to 0.6.0-rc.1 on Envoy
#                    Gateway: there it checks that the Protected API is closed, not open,
#                    and that updating again is enough to open it to its Keys
#   RECORDING=1      with recording.enabled in the values, all the way: the update brings
#                    the recorder, which 0.6.0-rc.3 and those before it do not have
#   POSTGRESQL=1     two replicas of Varco that share a PostgreSQL, all the way: from
#                    0.6.0-rc.5 on, the first that can
#   MAX_REFUSED      requests with a Key, or to the Public API, that may be refused during
#                    an update: 0 by default, and 6 on Envoy Gateway from 0.6.0-rc.1, or with
#                    RECORDING=1. It may refuse some with a 500 or 503 when its listeners
#                    change: when the policies of that version go, and when the one of the
#                    recorder comes (docs/limits.md)
#   K3S_IMAGE, PROXY_REPLICAS, IMPLEMENTATION   as in up.sh
#   UPDATE_CLUSTER   name of the cluster, varco-update by default: it must not exist
#   UPDATE_KEEP=1    keeps the cluster
#   UPDATE_LOGS      where the results and the logs are left, .local/update by default
set -euo pipefail

FROM=${1:?the version to start from, for example 0.5.0}
DIR=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$DIR/../.." && pwd)
export CLUSTER=${UPDATE_CLUSTER:-varco-update}
export IMPLEMENTATION=${IMPLEMENTATION:-agentgateway}
# 0.6.0-rc.1 had a policy for each route, and does not know the common one of later versions.
own_policies=0
if [[ $FROM == 0.6.0-rc.1 && $IMPLEMENTATION == envoy-gateway ]]; then
  own_policies=1
fi
RECORDING=${RECORDING:-0}
listeners_change=0
if [[ $IMPLEMENTATION == envoy-gateway ]] && ((own_policies || RECORDING)); then
  listeners_change=1
fi
MAX_REFUSED=${MAX_REFUSED:-$((listeners_change * 6))}
LOGS=${UPDATE_LOGS:-$ROOT/.local/update}
CHART=oci://ghcr.io/mattia33011/charts/varco
NS=apim HOST=api.example.test
# Not `varco`: agentgateway names the Deployment of the proxy like the Gateway.
RELEASE=panel
mkdir -p "$LOGS"
WORK=$(mktemp -d)
export KUBECONFIG_FILE="$WORK/kubeconfig" KUBECONFIG="$WORK/kubeconfig"

if k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
  echo "the cluster $CLUSTER exists already: delete it, or choose another name with UPDATE_CLUSTER" >&2
  exit 1
fi

# What Varco makes for the APIs.
KINDS=httproutes,listenersets,configmaps,backendtlspolicies
if [[ $IMPLEMENTATION == envoy-gateway ]]; then
  KINDS+=,securitypolicies,backendtrafficpolicies,clienttrafficpolicies,envoyextensionpolicies,backends.gateway.envoyproxy.io
else
  KINDS+=,agentgatewaypolicies,agentgatewaybackends
fi

watcher=
cleanup() {
  local status=$?
  [[ -z $watcher ]] || kill "$watcher" 2>/dev/null || true
  if ((status != 0)) && [[ -s $KUBECONFIG ]]; then
    # As in e2e.sh: why k3s stopped, if it did.
    docker logs "k3d-$CLUSTER-server-0" >"$LOGS/k3s.log" 2>&1 || true
    docker inspect -f 'restarts={{.RestartCount}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}} started={{.State.StartedAt}}' \
      "k3d-$CLUSTER-server-0" >"$LOGS/k3s-state.txt" 2>&1 || true
    kubectl get "$KINDS,pods" -A >"$LOGS/resources.txt" 2>&1 || true
    kubectl -n $NS get "$KINDS,apis,consumers" -o yaml >"$LOGS/resources.yaml.txt" 2>&1 || true
    kubectl -n $NS logs deployment/$RELEASE-varco --tail=2000 >"$LOGS/varco.log" 2>&1 || true
    kubectl -n $NS logs -l app.kubernetes.io/name=varco-verifier --tail=200 --prefix >"$LOGS/verifier.log" 2>&1 || true
    kubectl -n $NS logs -l app.kubernetes.io/name=varco-recorder --tail=200 --prefix >"$LOGS/recorder.log" 2>&1 || true
    kubectl get events -A --sort-by=.lastTimestamp >"$LOGS/events.txt" 2>&1 || true
  fi
  if [[ ${UPDATE_KEEP:-0} != 1 ]]; then
    k3d cluster delete "$CLUSTER" || true
  fi
  rm -rf "$WORK"
  exit "$status"
}
trap cleanup EXIT

fail() { echo "FAILED: $*" >&2; exit 1; }
say() { echo; echo "== $*"; }
now() { python3 -c 'import time; print(time.time())'; }
until_true() { # <seconds> <what> <command...>
  local deadline=$((SECONDS + $1)) what=$2
  shift 2
  until "$@"; do
    ((SECONDS < deadline)) || fail "timed out waiting for $what"
    sleep 0.5
  done
}

HTTP_PORT=$(python3 -c 'import random; print(random.randint(20000, 30000))')
export HTTP_PORT
say "a cluster with $IMPLEMENTATION, and nothing of Varco$([[ $RECORDING != 1 ]] || echo " (recording enabled)")$([[ ${POSTGRESQL:-0} != 1 ]] || echo " (two replicas, PostgreSQL)")"
WITH_DEX=0 WITH_VARCO=0 "$DIR/up.sh" >"$LOGS/up.log" 2>&1 || { tail -20 "$LOGS/up.log" >&2; fail "the cluster"; }

# The image of the tree.
arch=$(docker version -f '{{.Server.Arch}}')
tag=update-$(date +%s)
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$WORK/image/varco" ./cmd/varco)
printf 'FROM scratch\nCOPY varco /varco\nUSER 65532:65532\nENTRYPOINT ["/varco"]\n' >"$WORK/image/Dockerfile"
docker build -q -t "varco:$tag" "$WORK/image" >/dev/null
# k3d says that it imported an image also when it could not.
for attempt in 1 2 3; do
  k3d image import "varco:$tag" -c "$CLUSTER" >"$LOGS/import.log" 2>&1 || true
  if docker exec "k3d-$CLUSTER-server-0" ctr -n k8s.io images ls -q | grep -q "/varco:$tag\$"; then break; fi
  ((attempt < 3)) || fail "the image is not in the cluster"
done
docker image rm "varco:$tag" >/dev/null

# The values of a person, which do not change with the version.
probe=varco.$NS.svc class=agentgateway
if [[ $IMPLEMENTATION == envoy-gateway ]]; then
  class=envoy
  probe=$(kubectl -n envoy-gateway-system get service -l gateway.envoyproxy.io/owning-gateway-name=varco -o jsonpath='{.items[0].metadata.name}').envoy-gateway-system.svc
fi
cat >"$WORK/values.yaml" <<EOF
config:
  publicURL: http://localhost:8080
  # Nobody signs in here.
  oidc: {issuerURL: "http://localhost:5556/dex", clientID: varco}
  updates: {check: false}
  gatewayClasses:
    - name: $class
      driver: $IMPLEMENTATION
      gateways:
        - {namespace: $NS, name: varco, probeAddress: $probe, hosts: [{name: $HOST, protocol: HTTP}]}
recording: {enabled: $([[ $RECORDING == 1 ]] && echo true || echo false)}
oidcClientSecret: {name: varco-oidc}
EOF
if [[ ${POSTGRESQL:-0} == 1 ]]; then
  # As in e2e.sh: a certificate and a password of this run alone.
  mkdir "$WORK/postgresql"
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -pkeyopt ec_param_enc:named_curve -nodes -days 2 -subj /CN=postgresql \
    -addext 'subjectAltName=DNS:postgresql.apim.svc' -keyout "$WORK/postgresql/tls.key" -out "$WORK/postgresql/ca.crt" 2>/dev/null
  (umask 077 && openssl rand -hex 16 | tr -d '\n' >"$WORK/postgresql/password")
  kubectl -n $NS create secret generic postgresql --from-file="$WORK/postgresql" >/dev/null
  kubectl apply -f "$DIR/postgresql.yaml" >/dev/null
  kubectl -n $NS rollout status deployment/postgresql --timeout=300s >/dev/null
  cat >>"$WORK/values.yaml" <<EOF
postgresql:
  address: postgresql.$NS.svc:5432
  passwordSecret: {name: postgresql}
  caSecret: {name: postgresql}
  replicas: 2
EOF
fi
NEW=("$ROOT/deploy/chart" -f "$WORK/values.yaml" --set image.repository=varco --set image.tag="$tag")
kubectl -n $NS create secret generic varco-oidc --from-literal=clientSecret=update >/dev/null

ready() { [[ $(kubectl -n $NS get api "$1" -o jsonpath='{.status.state}') == ready ]]; }
gone() { [[ -z $(kubectl -n $NS get "$@" -o name --ignore-not-found) ]]; }
status() { # <path> [<key>]
  local auth=()
  [[ -z ${2:-} ]] || auth=(-H "Authorization: Bearer $2")
  curl -s -o /dev/null -m 5 -w '%{http_code}' -H "Host: $HOST" ${auth[@]+"${auth[@]}"} "http://127.0.0.1:$HTTP_PORT$1" || true
}
answers() { [[ $(status "$1" "${3:-}") == "$2" ]]; } # <path> <status> [<key>]

# The resources that the panel writes. The cluster has only the hash of a Key: its
# value is in the variable KEY_<name>, of this run alone.
key() { # <name> [<expiry>]
  local variable=KEY_$1
  [[ -n ${!variable:-} ]] || export "$variable=vk_$(openssl rand -hex 24)"
  kubectl apply -f - >/dev/null <<EOF
apiVersion: varcogateway.dev/v1alpha1
kind: Key
metadata: {name: key-$1, namespace: $NS}
spec:
  consumerName: shop
  createdBy: "oidc:update"
  hash: "sha256:$(printf %s "${!variable}" | openssl dgst -sha256 -r | cut -d' ' -f1)"
  prefix: ${!variable:0:9}
  ${2:+expiresAt: "$2"}
EOF
}
api() { # <name> <protection> <more settings>
  local spec="{protection: $2, address: {gateway: {namespace: $NS, name: varco}, host: $HOST, pathPrefix: /$1}, backend: {type: service, service: {name: echo, port: 80}}, rewritePrefix: /, timeoutSeconds: 5$3}"
  kubectl apply -f - >/dev/null <<EOF
apiVersion: varcogateway.dev/v1alpha1
kind: Api
metadata: {name: $1, namespace: $NS, annotations: {varcogateway.dev/deploy-request: "000000000000000000000001"}}
spec: {access: [{consumerName: shop}], draft: $spec, deployed: $spec}
EOF
}
expiry=$(python3 -c 'import datetime as d; print((d.datetime.now(d.timezone.utc) + d.timedelta(days=30)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
settings=', rateLimit: {requests: 100000, unit: minute}, cors: {allowedOrigins: ["https://app.example.test"]}'

people() {
  printf 'apiVersion: varcogateway.dev/v1alpha1\nkind: Consumer\nmetadata: {name: shop, namespace: %s}\n' $NS | kubectl apply -f - >/dev/null
  key first
  key expiring "$expiry"
  api orders protected "$settings"
  api catalog public ''
  until_true 180 "the Protected API" ready orders
  until_true 180 "the Public API" ready catalog
  until_true 60 "the first Key" answers /orders 200 "$KEY_first"
  until_true 60 "the Key with an expiry" answers /orders 200 "$KEY_expiring"
  until_true 60 "the Public API to answer" answers /catalog 200
  answers /orders 401 || fail "the Protected API without a Key: $(status /orders)"
}

# works <n>: Keys go on being made and revoked, and an API too. Those revoked with the
# version before must be gone as well.
works() {
  local variable=KEY_extra$1
  key "extra$1"
  until_true 60 "a new Key to work" answers /orders 200 "${!variable}"
  kubectl -n $NS delete key "key-extra$1" --wait=false >/dev/null
  until_true 60 "a revoked Key to be refused" answers /orders 401 "${!variable}"
  until_true 120 "the revoked Keys to go" gone key key-revoked "key-extra$1"
  api "extra$1" protected ''
  until_true 120 "a new API" ready "extra$1"
  answers "/extra$1" 401 || fail "the new API without a Key: $(status "/extra$1")"
  until_true 30 "the new API with a Key" answers "/extra$1" 200 "$KEY_first"
  kubectl -n $NS delete api "extra$1" --wait=false >/dev/null
  until_true 120 "the new API to go" gone api "extra$1"
  until_true 30 "its address to go" answers "/extra$1" 404
  answers /orders 200 "$KEY_first" || fail "the first Key does not work"
  answers /orders 200 "$KEY_expiring" || fail "the Key with an expiry does not work"
  answers /orders 401 "$KEY_revoked" || fail "the Key revoked before the update works"
  echo "  a new Key works, a revoked one does not, an API comes and goes"
}

running() { # the Deployments of Varco, on what Helm has just applied
  kubectl -n $NS rollout status deployment/$RELEASE-varco --timeout=300s >/dev/null
  local part
  for part in verifier recorder; do
    if ! gone deployment $RELEASE-varco-$part; then
      kubectl -n $NS rollout status deployment/$RELEASE-varco-$part --timeout=300s >/dev/null
    fi
  done
}

# state <file>: what the chart and Varco made in the cluster, a line for each resource.
state() {
  { kubectl -n $NS get "$KINDS,deployments,services,serviceaccounts,roles,rolebindings,secrets,poddisruptionbudgets,persistentvolumeclaims" -o json
    kubectl get clusterroles,clusterrolebindings -o json; } | python3 -c '
import json, re, sys
release, decoder, text, items = sys.argv[1], json.JSONDecoder(), sys.stdin.read().strip(), []
while text:
    part, end = decoder.raw_decode(text)
    text = text[end:].strip()
    items += part["items"]
whole = {"HTTPRoute", "ListenerSet", "AgentgatewayPolicy", "SecurityPolicy", "BackendTrafficPolicy", "EnvoyExtensionPolicy", "Role", "ClusterRole"}
lines = []
for i in items:
    kind, name = i["kind"], i["metadata"]["name"]
    if kind.startswith("Cluster") and release not in name or name.startswith("sh.helm.release"):
        continue
    line = kind + " " + name
    if kind in whole:
        line += " " + json.dumps(i.get("spec", i.get("rules")), sort_keys=True)
    elif kind == "Service":
        line += " " + json.dumps([[p.get("name"), p["port"]] for p in i["spec"]["ports"]])
    elif kind == "ConfigMap" and name.endswith("-keys"):
        line += " " + json.dumps(i.get("data"), sort_keys=True)
    lines.append(line)
# What opens a route on Envoy Gateway comes from the UID of its Api.
print(re.sub(r"\b[0-9a-f]{40}\b", "<pass>", "\n".join(sorted(lines))))' $RELEASE-varco >"$1"
}

# settled: nothing that Varco makes has changed for a while. On Envoy Gateway the old
# policies stay 2 minutes beside the new one.
settled() {
  local quiet=20 since=$SECONDS last='' seen deadline=$((SECONDS + 420))
  [[ $IMPLEMENTATION == agentgateway ]] || quiet=140
  while ((SECONDS - since < quiet)); do
    ((SECONDS < deadline)) || fail "the resources go on changing"
    seen=$(kubectl -n $NS get "$KINDS" -o jsonpath='{range .items[*]}{.kind}/{.metadata.name}/{.metadata.generation}{"\n"}{end}')
    if [[ $seen != "$last" ]]; then
      [[ -z $last ]] || echo "  $((SECONDS - began))s: $(diff <(echo "$last") <(echo "$seen") | sed -n 's/^< /-/p; s/^> /+/p' | tr '\n' ' ')"
      last=$seen since=$SECONDS
    fi
    sleep 1
  done
}

# watch <name> starts the requests, and told <name> <most refused> ends them and says
# what they saw. The times are from the change.
watch() {
  python3 "$DIR/watch.py" "$HTTP_PORT" $HOST "$LOGS/$1.json" protected=/orders=200=KEY_first expiring=/orders=200=KEY_expiring \
    kept=/orders=200=KEY_first=keep without=/orders=401 wrong=/orders=401=WRONG kept-without=/orders=401=keep public=/catalog=200 &
  watcher=$!
  sleep 5
  start=$(now) began=$SECONDS
}
told() {
  sleep 5
  kill "$watcher"
  wait "$watcher" || fail "the requests"
  watcher=
  python3 - "$LOGS/$1.json" "$start" "$2" <<'PY' || fail "the requests during: $1"
import json, sys
seen, start, most = json.load(open(sys.argv[1])), float(sys.argv[2]), int(sys.argv[3])
opened = refused = 0
for name, s in seen.items():
    print(f"  {name}: " + ", ".join(f"{n} x {status}" for status, n in sorted(s["counts"].items())) + f" (expected {s['expected']})")
    for o in s["unexpected"][:20]:
        print(f"    {o['requests']} x {o['status']} from {o['first'] - start:.1f}s to {o['last'] - start:.1f}s: {o['said']!r}")
        if s["expected"] != "401" and most >= 0 and o["status"] not in ("500", "503"):
            sys.exit(f"  a {o['status']} for a request that was to be answered")
    if s["expected"] == "401":
        opened += s["counts"].get("200", 0)
    else:
        refused += sum(o["requests"] for o in s["unexpected"])
print(f"  let in without a valid Key: {opened}; refused with one, or to the Public API: {refused}")
if opened:
    sys.exit("  a request without a valid Key was let in")
if 0 <= most < refused:
    sys.exit(f"  more than {most} refused")
if any(s["counts"].get(s["expected"], 0) < 100 for s in seen.values()):
    sys.exit("  too few requests to say anything")
PY
}

say "Varco $FROM, from the registry"
helm install $RELEASE "$CHART" --version "$FROM" -n $NS -f "$WORK/values.yaml" >/dev/null
running
WRONG=vk_$(openssl rand -hex 24)
export WRONG
people
key revoked
until_true 60 "the Key to revoke" answers /orders 200 "$KEY_revoked"
kubectl -n $NS delete key key-revoked --wait=false >/dev/null
until_true 60 "the revoked Key to be refused" answers /orders 401 "$KEY_revoked"
# 0.6.0-rc.1 on Envoy Gateway refuses a revoked Key of an API with CORS, but compares the
# policy with one that has no CORS and so never lets the Key go: it stays `revoking`. Any
# later version finishes the job, and a Key that stays there is a failure.
deadline=$((SECONDS + 60))
until gone key key-revoked; do
  if ((SECONDS >= deadline)); then
    ((own_policies)) || fail "the revoked Key is refused, and does not go"
    echo "  the revoked Key is refused, and after a minute it is still $(kubectl -n $NS get key key-revoked -o jsonpath='{.status.state}')"
    break
  fi
  sleep 0.5
done
# A version with the recorder makes its policy up to some 40 seconds after it starts.
if [[ $IMPLEMENTATION == envoy-gateway ]] && ! gone deployment $RELEASE-varco-recorder; then
  recorder_policy() { [[ -n $(kubectl -n $NS get envoyextensionpolicies -o name) ]]; }
  until_true 120 "the policy of the recorder" recorder_policy
fi
state "$LOGS/state-old.txt"

forward() { # <name> <most refused>
  watch "$1"
  helm upgrade $RELEASE "${NEW[@]}" -n $NS >/dev/null
  running
  echo "  $((SECONDS - began))s: the new Varco runs"
  settled
  if ! ready orders || ! ready catalog; then
    kubectl -n $NS get apis -o yaml >&2
    fail "the APIs are not Ready"
  fi
  told "$1" "$2"
}

say "helm upgrade to this tree"
forward update "$MAX_REFUSED"
until_true 60 "the Key that the old version had not finished to revoke" gone key key-revoked
kubectl -n $NS logs deployment/$RELEASE-varco | python3 -c '
import datetime, json, sys
lines = [json.loads(l) for l in sys.stdin if l.startswith("{")]
at = lambda l: datetime.datetime.fromisoformat(l["time"][:19])
for l in lines:
    if l["msg"] == "key revoked" and l["key"] == "key-revoked":
        print(f"  {(at(l) - at(lines[0])).total_seconds():.0f}s after it started, the new Varco finished to revoke the Key of before")'
works update

if [[ ${BACK:-0} == 1 ]]; then
  say "the way back: helm rollback to $FROM"
  watch back
  helm rollback $RELEASE 1 -n $NS >/dev/null
  running
  echo "  $((SECONDS - began))s: the old Varco runs"
  settled
  kubectl -n $NS get apis -o jsonpath='{range .items[*]}{"  "}{.metadata.name}{": "}{.status.state}{" "}{.status.reason.code}{"\n"}{end}'
  state "$LOGS/state-back.txt"
  if ((own_policies)); then
    told back -1
    [[ $(status /orders "$KEY_first") == 5* && $(status /orders) == 5* ]] || fail "the Protected API is not closed: the way back has changed, look at docs/limits.md"
    answers /catalog 200 || fail "the Public API does not answer"
    echo "  the Protected API is closed to everybody: there is no way back"
    say "and forward again"
    forward again -1
  else
    told back "$MAX_REFUSED"
    ready orders && ready catalog || fail "the APIs are not Ready"
    diff "$LOGS/state-old.txt" "$LOGS/state-back.txt" >"$LOGS/state-back.diff" || {
      cut -c1-400 "$LOGS/state-back.diff"
      fail "what the way back left (>) is not what the old version had made (<)"
    }
    works back
    say "and forward again"
    forward again "$MAX_REFUSED"
  fi
  works again
fi

say "the same as a new installation"
state "$LOGS/state-updated.txt"
kubectl -n $NS delete apis,keys,consumers --all >/dev/null
helm uninstall $RELEASE -n $NS --wait >/dev/null
kubectl -n $NS delete pvc -l app.kubernetes.io/instance=$RELEASE >/dev/null
kubectl delete crd apis.varcogateway.dev consumers.varcogateway.dev keys.varcogateway.dev accessrequests.varcogateway.dev >/dev/null
helm install $RELEASE "${NEW[@]}" -n $NS >/dev/null
running
people
began=$SECONDS
settled
state "$LOGS/state-new.txt"
if ! diff "$LOGS/state-new.txt" "$LOGS/state-updated.txt" >"$LOGS/state.diff"; then
  cut -c1-400 "$LOGS/state.diff"
  fail "what the update left (>) is not what a new installation makes (<)"
fi
echo "  $(wc -l <"$LOGS/state-new.txt" | tr -d ' ') resources, all the same"

say "PASSED: from $FROM on $IMPLEMENTATION"
