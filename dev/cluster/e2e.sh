#!/usr/bin/env bash
# End to end test of Varco on a k3d cluster with agentgateway, or with Envoy
# Gateway (IMPLEMENTATION=envoy-gateway), over real traffic
# (cmd/varco/agentgateway_cluster_test.go, build tag "cluster"). Run from
# anywhere, it needs Docker, k3d, kubectl, helm and go.
#
#   dev/cluster/e2e.sh                     creates the cluster varco-e2e, runs the
#                                          test and deletes the cluster
#   E2E_CLUSTER=varco dev/cluster/e2e.sh   runs it on a cluster that already
#                                          exists; the script never deletes one
#                                          it did not create
#
# Varco runs with the permissions that the Helm chart generates for the values of
# dev/cluster/e2e-values.yaml, not with those of the administrator: a rule that
# the chart lacks fails the test. E2E_ADMIN=1 runs it as the administrator.
#
# E2E_RUN=<regexp> runs only the tests that match.
# K3S_IMAGE and PROXY_REPLICAS (see up.sh) are for the cluster that it creates: the
# tests see how many proxies there are.
# E2E_STORE=1 installs a Valkey, with a password and TLS, where the rate limits are
# counted for all the replicas of the proxy, and runs only the tests of that.
# E2E_POSTGRESQL=1 installs a PostgreSQL, with a password and TLS, and runs only the
# test of the panel in more than one replica, installed in the cluster with the chart.
# E2E_KEEP=1 keeps the cluster it created. The logs of a failure (Varco, pods,
# events) are in E2E_LOGS, .local/e2e by default. The default kubeconfig and the
# active Docker context are never touched.
set -euo pipefail

DIR=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$DIR/../.." && pwd)
CLUSTER=${E2E_CLUSTER:-varco-e2e}
export IMPLEMENTATION=${IMPLEMENTATION:-agentgateway}
VALUES=$DIR/e2e-values.yaml
if [[ $IMPLEMENTATION == envoy-gateway ]]; then
  VALUES=$DIR/e2e-values-envoy.yaml
fi
LOGS=${E2E_LOGS:-$ROOT/.local/e2e}
mkdir -p "$LOGS"
rm -f "$LOGS"/*.log "$LOGS"/*.txt
# The kubeconfig stays out of the logs, which CI uploads.
WORK=$(mktemp -d)
export KUBECONFIG_FILE="$WORK/kubeconfig"
export KUBECONFIG="$KUBECONFIG_FILE"
export CLUSTER

# Only a cluster that this run created is ever deleted, and never the one of
# every day.
created=0
cleanup() {
  local status=$?
  if ((status != 0)) && [[ -s $KUBECONFIG_FILE ]]; then
    collect || true
  fi
  if ((created == 1)) && [[ $CLUSTER != varco && ${E2E_KEEP:-0} != 1 ]]; then
    k3d cluster delete "$CLUSTER" || true
  fi
  rm -rf "$WORK"
  exit "$status"
}
collect() {
  echo "collecting the state of the cluster into $LOGS" >&2
  # First: it answers also when the cluster does not. A k3s that stops starts again in
  # the same container, so its log has why.
  docker logs "k3d-$CLUSTER-server-0" >"$LOGS/k3s.log" 2>&1
  {
    docker inspect -f 'restarts={{.RestartCount}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}} started={{.State.StartedAt}}' "k3d-$CLUSTER-server-0"
    docker stats --no-stream
    df -h /
    free -m
  } >"$LOGS/k3s-state.txt" 2>&1
  kubectl get pods,svc,gateways,listenersets,httproutes,agentgatewaypolicies,agentgatewaybackends,apis,consumers,keys -A -o wide >"$LOGS/resources.txt" 2>&1
  kubectl get gateways,listenersets,httproutes,agentgatewaypolicies,agentgatewaybackends,apis -A -o yaml >"$LOGS/resources.yaml.txt" 2>&1
  kubectl get events -A --sort-by=.lastTimestamp >"$LOGS/events.txt" 2>&1
  kubectl describe pods -A >"$LOGS/pods-describe.txt" 2>&1
  kubectl -n agentgateway-system logs deployment/agentgateway --tail=500 >"$LOGS/controller.log" 2>&1
  kubectl -n apim logs deployment/varco --tail=500 >"$LOGS/proxy.log" 2>&1
  kubectl -n apim logs -l app.kubernetes.io/name=varco-recorder --tail=200 --prefix >"$LOGS/recorder.log" 2>&1
  kubectl -n apim logs -l app.kubernetes.io/instance=panel --tail=500 --prefix >"$LOGS/panel.log" 2>&1
  if [[ $IMPLEMENTATION == envoy-gateway ]]; then
    kubectl get securitypolicies,backendtrafficpolicies,backends,backendtlspolicies,envoyextensionpolicies -A -o yaml >"$LOGS/policies.yaml.txt" 2>&1
    kubectl -n envoy-gateway-system logs deployment/envoy-gateway --tail=500 >"$LOGS/controller.log" 2>&1
    kubectl -n envoy-gateway-system logs -l app.kubernetes.io/component=proxy -c envoy --tail=500 >"$LOGS/proxy.log" 2>&1
    kubectl -n apim logs -l app.kubernetes.io/name=varco-verifier --tail=200 --prefix >"$LOGS/verifier.log" 2>&1
  fi
}
trap cleanup EXIT

if k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
  echo "using the cluster $CLUSTER, which exists: it is left in place"
  k3d cluster start "$CLUSTER" >/dev/null 2>&1 || true
  (umask 077 && k3d kubeconfig get "$CLUSTER" >"$KUBECONFIG_FILE")
  # An old cluster may lack the CRDs that came after it was made (AccessRequest).
  kubectl apply --server-side -f "$ROOT/deploy/chart/templates/crds/"
  "$DIR/permissions.sh"
else
  [[ $CLUSTER != varco ]] || { echo "the cluster varco does not exist: run up.sh" >&2; exit 1; }
  created=1
  # A port that is free now, not an assumed one (80 and 18080 may be taken), below
  # the range of the ephemeral ports. Another process can still take it before k3d
  # does: a failed creation rolls itself back, so it is tried again with another.
  for attempt in 1 2 3; do
    HTTP_PORT=$(python3 - <<'PY'
import random, socket
while True:
    port = random.randint(20000, 30000)
    with socket.socket() as s:
        try:
            s.bind(("127.0.0.1", port))
        except OSError:
            continue
    print(port)
    break
PY
)
    export HTTP_PORT WITH_DEX=0
    echo "creating the cluster $CLUSTER, Gateway on 127.0.0.1:$HTTP_PORT (attempt $attempt)"
    if "$DIR/up.sh"; then
      break
    fi
    if k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
      # Created, but something after the creation failed: not a port problem.
      exit 1
    fi
    ((attempt < 3)) || exit 1
  done
fi

# The port that the load balancer of k3d publishes for the port 80.
port=$(docker port "k3d-$CLUSTER-serverlb" 80/tcp | head -n1)
port=${port##*:}
[[ $port =~ ^[0-9]+$ ]] || { echo "no published port for the Gateway: $port" >&2; exit 1; }

# The proxy may not have its address yet after a restart of the cluster.
kubectl -n apim wait gateway/varco --for=condition=Programmed --timeout=300s
if [[ $IMPLEMENTATION == agentgateway ]]; then
  kubectl -n apim rollout status deployment/varco --timeout=300s
fi

# The ServiceAccount and the permissions of the chart, and a kubeconfig with the
# token of that ServiceAccount, for Varco alone: the test reads the cluster as
# the administrator. The token is written to a file, not put on a command line.
if [[ ${E2E_ADMIN:-0} != 1 ]]; then
  # The ServiceAccount says no namespace, and the Roles are in more than one.
  helm template varco "$ROOT/deploy/chart" -n apim -f "$VALUES" --show-only templates/serviceaccount.yaml | kubectl apply -n apim -f -
  helm template varco "$ROOT/deploy/chart" -n apim -f "$VALUES" --show-only templates/rbac.yaml | kubectl apply -f -
  server=$(kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.server}')
  authority=$(kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
  token=$(kubectl -n apim create token varco --duration=2h)
  VARCO_KUBECONFIG="$WORK/varco-kubeconfig"
  (umask 077 && cat >"$VARCO_KUBECONFIG" <<KUBECONFIG
apiVersion: v1
kind: Config
clusters:
  - name: cluster
    cluster: {server: "$server", certificate-authority-data: "$authority"}
users:
  - name: varco
    user: {token: "$token"}
contexts:
  - name: varco
    context: {cluster: cluster, user: varco}
current-context: varco
KUBECONFIG
  )
  unset token
  export VARCO_E2E_VARCO_KUBECONFIG=$VARCO_KUBECONFIG
fi

# The verifier and the recorder run in the cluster, from the chart, on an image with this code: both
# implementations have it, though agentgateway does not need it.
arch=$(docker version -f '{{.Server.Arch}}')
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$WORK/image/varco" ./cmd/varco)
printf 'FROM scratch\nCOPY varco /varco\nUSER 65532:65532\nENTRYPOINT ["/varco"]\n' >"$WORK/image/Dockerfile"
store=()
if [[ ${E2E_STORE:-0} == 1 ]]; then
  # A certificate and a password of this run alone.
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -pkeyopt ec_param_enc:named_curve -nodes -days 2 -subj /CN=store \
    -addext 'subjectAltName=DNS:store.apim.svc' -keyout "$WORK/store.key" -out "$WORK/store.crt" 2>/dev/null
  (umask 077 && openssl rand -hex 16 | tr -d '\n' >"$WORK/store.password")
  kubectl -n apim create secret generic store --from-file=tls.key="$WORK/store.key" --from-file=ca.crt="$WORK/store.crt" \
    --from-file=password="$WORK/store.password" --dry-run=client -o yaml | kubectl apply -f -
  kubectl apply -f "$DIR/store.yaml"
  kubectl -n apim rollout restart deployment/store
  kubectl -n apim rollout status deployment/store --timeout=300s
  store=(--set verifier.store.address=store.apim.svc:6379 --set verifier.store.passwordSecret.name=store --set verifier.store.caSecret.name=store)
  export VARCO_E2E_STORE=1
fi
if [[ ${E2E_POSTGRESQL:-0} == 1 ]]; then
  # The test reaches it through a port of this machine.
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -pkeyopt ec_param_enc:named_curve -nodes -days 2 -subj /CN=postgresql \
    -addext 'subjectAltName=DNS:postgresql.apim.svc,IP:127.0.0.1' -keyout "$WORK/tls.key" -out "$WORK/ca.crt" 2>/dev/null
  (umask 077 && openssl rand -hex 16 | tr -d '\n' >"$WORK/password")
  # The password is of the volume: one that is there already keeps its own.
  kubectl -n apim get secret postgresql >/dev/null 2>&1 ||
    kubectl -n apim create secret generic postgresql --from-file="$WORK/tls.key" --from-file="$WORK/ca.crt" --from-file="$WORK/password"
  for file in ca.crt password; do
    kubectl -n apim get secret postgresql -o go-template="{{index .data \"$file\" | base64decode}}" >"$WORK/$file"
  done
  kubectl apply -f "$DIR/postgresql.yaml"
  kubectl -n apim rollout status deployment/postgresql --timeout=300s
  export VARCO_E2E_POSTGRESQL=$WORK
fi
# A tag of its own for each build, so that a cluster that stays takes the new one.
tag=e2e-$(date +%s)
docker build -q -t "varco:$tag" "$WORK/image"
# The nodes, also for the tests that stop a process of the cluster as a fault would.
VARCO_E2E_NODES=$(docker ps --filter "label=k3d.cluster=$CLUSTER" --format '{{.Names}}' | grep -E -- '-(server|agent)-[0-9]+$' | tr '\n' ' ')
export VARCO_E2E_NODES
# k3d says that it imported an image also when it could not.
imported() {
  local node
  for node in $VARCO_E2E_NODES; do
    docker exec "$node" ctr -n k8s.io images ls -q | grep -q "/varco:$tag\$" || return 1
  done
}
for attempt in 1 2 3; do
  k3d image import "varco:$tag" -c "$CLUSTER"
  if imported; then break; fi
  echo "the image is not on every node (attempt $attempt)" >&2
  ((attempt < 3)) || exit 1
done
docker image rm "varco:$tag" >/dev/null
export VARCO_E2E_IMAGE_TAG=$tag
[[ ${E2E_POSTGRESQL:-0} == 1 ]] || helm template varco "$ROOT/deploy/chart" -n apim -f "$VALUES" --set image.repository=varco --set image.tag="$tag" ${store[@]+"${store[@]}"} \
  --show-only templates/recorder.yaml --show-only templates/verifier.yaml --show-only templates/certificates.yaml | kubectl apply -n apim -f -
# They are ready once Varco, which the test starts, has made their certificates.

cd "$ROOT"
export VARCO_E2E_KUBECONFIG=$KUBECONFIG_FILE VARCO_E2E_GATEWAY_PORT=$port VARCO_E2E_LOG_DIR=$LOGS
export VARCO_E2E_DRIVER=$IMPLEMENTATION
# The scenarios of both, and those of each.
tests='TestProtectedAPIsOnAGateway|TestRateLimitOnAGateway|TestRateLimitWithSeveralReplicas|TestHTTPSOnAGateway|TestExternalBackendsOnAGateway|TestChangingTheAddressOnAGateway|TestAValidKeyIsNeverRefusedWhileTheAddressChanges|TestAccessRequestsOnAGateway|TestThePathTheBackendReceivesOnAGateway|TestCORSOnAGateway|TestAddressesOneInsideTheOtherOnAGateway|TestOpenWebSocketsOnAGateway|TestOpenWebSocketsOverHTTPS|TestKeysExpireWithoutVarco|TestTheLastUseOfAKey|TestTheTrafficOfAnAPIOnAGateway|TestRecordingOnAGateway|TestARecordingDisturbsNobody'
if [[ $IMPLEMENTATION == envoy-gateway ]]; then
  tests+='|TestEnvoyGateway.*|TestTheKeysAreEncryptedOnEnvoyGateway|TestABadCertificateOnEnvoyGateway'
else
  tests+='|TestPoliciesOfOthersOnAgentgateway|TestAnOlderPolicyOfOthersWinsTheTie|TestTheProbeOnARouteWhoseBackendAnswers401|TestTheWindowOfAPolicyOfOthers'
fi
if [[ ${E2E_STORE:-0} == 1 ]]; then
  tests='TestALimitIsSharedByTheReplicas|TestTheTrafficOfAnAPIOnAGateway'
fi
if [[ ${E2E_POSTGRESQL:-0} == 1 ]]; then
  tests=TestThePanelInSeveralReplicas
fi
go test -tags cluster -count=1 -timeout "${E2E_TIMEOUT:-60m}" -v -run "${E2E_RUN:-^($tests)\$}" ./cmd/varco 2>&1 | tee "$LOGS/go-test.log"
