#!/usr/bin/env bash
# End to end test of Varco on a k3d cluster with agentgateway, over real traffic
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
# E2E_HOST is how the pods reach this machine, when the script does not guess it.
# E2E_KEEP=1 keeps the cluster it created. The logs of a failure (Varco, pods,
# events) are in E2E_LOGS, .local/e2e by default. The default kubeconfig and the
# active Docker context are never touched.
set -euo pipefail

DIR=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$DIR/../.." && pwd)
CLUSTER=${E2E_CLUSTER:-varco-e2e}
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
  kubectl get pods,svc,gateways,listenersets,httproutes,agentgatewaypolicies,agentgatewaybackends,apis,consumers,keys -A -o wide >"$LOGS/resources.txt" 2>&1
  kubectl get gateways,listenersets,httproutes,agentgatewaypolicies,agentgatewaybackends,apis -A -o yaml >"$LOGS/resources.yaml.txt" 2>&1
  kubectl get events -A --sort-by=.lastTimestamp >"$LOGS/events.txt" 2>&1
  kubectl describe pods -A >"$LOGS/pods-describe.txt" 2>&1
  kubectl -n agentgateway-system logs deployment/agentgateway --tail=500 >"$LOGS/controller.log" 2>&1
  kubectl -n apim logs deployment/varco --tail=500 >"$LOGS/proxy.log" 2>&1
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
kubectl -n apim rollout status deployment/varco --timeout=300s

# The ServiceAccount and the permissions of the chart, and a kubeconfig with the
# token of that ServiceAccount, for Varco alone: the test reads the cluster as
# the administrator. The token is written to a file, not put on a command line.
if [[ ${E2E_ADMIN:-0} != 1 ]]; then
  helm template varco "$ROOT/deploy/chart" -n apim -f "$DIR/e2e-values.yaml" \
    --show-only templates/serviceaccount.yaml --show-only templates/rbac.yaml | kubectl apply -f -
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

# Where the pods reach Varco, which runs on this machine: the Gateway sends the
# recorded calls there. On Linux it is the bridge of the cluster, elsewhere the
# name that Colima gives to the machine.
if [[ -z ${E2E_HOST:-} ]]; then
  E2E_HOST=host.lima.internal
  if [[ $(uname) == Linux ]]; then
    E2E_HOST=$(docker network inspect "k3d-$CLUSTER" -f '{{(index .IPAM.Config 0).Gateway}}')
  fi
fi

cd "$ROOT"
export VARCO_E2E_HOST=$E2E_HOST
export VARCO_E2E_KUBECONFIG=$KUBECONFIG_FILE VARCO_E2E_GATEWAY_PORT=$port VARCO_E2E_LOG_DIR=$LOGS
go test -tags cluster -count=1 -timeout 40m -v -run "${E2E_RUN:-TestProtectedAPIsOnAgentgateway|TestRateLimitOnAgentgateway|TestRateLimitWithSeveralReplicas|TestHTTPSOnAgentgateway|TestExternalBackendsOnAgentgateway|TestChangingTheAddressOnAgentgateway|TestAValidKeyIsNeverRefusedWhileTheAddressChanges|TestAccessRequestsOnAgentgateway|TestPoliciesOfOthersOnAgentgateway|TestAnOlderPolicyOfOthersWinsTheTie|TestTheProbeOnARouteWhoseBackendAnswers401|TestTheWindowOfAPolicyOfOthers|TestThePathTheBackendReceivesOnAgentgateway|TestCORSOnAgentgateway|TestRecordingOnAgentgateway}" ./cmd/varco 2>&1 | tee "$LOGS/go-test.log"
