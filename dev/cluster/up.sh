#!/usr/bin/env bash
# Creates the local test cluster. Never touches the default kubeconfig.
# The defaults make the cluster of every day; e2e.sh sets the others to make
# a short-lived one:
#   CLUSTER          name of the k3d cluster
#   HTTP_PORT        port on 127.0.0.1 that the load balancer publishes for the port 80
#   KUBECONFIG_FILE  where the kubeconfig of the cluster is written
#   WITH_DEX         0 leaves out Dex
set -euo pipefail

CLUSTER=${CLUSTER:-varco}
K3S_IMAGE=rancher/k3s:v1.35.5-k3s1
GATEWAY_API_VERSION=v1.6.1
AGENTGATEWAY_VERSION=v1.8.1
HTTP_PORT=${HTTP_PORT:-18080}

DIR=$(cd "$(dirname "$0")" && pwd)
LOCAL="$DIR/../../.local"
mkdir -p "$LOCAL"
chmod 700 "$LOCAL"
export KUBECONFIG=${KUBECONFIG_FILE:-$LOCAL/kubeconfig}

if ! k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
  k3d cluster create "$CLUSTER" \
    --image "$K3S_IMAGE" \
    --k3s-arg '--disable=traefik@server:*' \
    --port "127.0.0.1:${HTTP_PORT}:80@loadbalancer" \
    --kubeconfig-update-default=false \
    --kubeconfig-switch-context=false \
    --timeout 300s \
    --wait
fi
(umask 077 && k3d kubeconfig get "$CLUSTER" >"$KUBECONFIG")
[[ $(kubectl config current-context) == "k3d-$CLUSTER" ]] || { echo "unexpected context" >&2; exit 1; }

kubectl apply --server-side -f \
  "https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml"

helm upgrade --install agentgateway-crds oci://cr.agentgateway.dev/charts/agentgateway-crds \
  --version "$AGENTGATEWAY_VERSION" -n agentgateway-system --create-namespace --wait
helm upgrade --install agentgateway oci://cr.agentgateway.dev/charts/agentgateway \
  --version "$AGENTGATEWAY_VERSION" -n agentgateway-system --wait --timeout 10m

kubectl apply -f "$DIR/manifests.yaml"
# The resources of Varco, as the chart will install them.
kubectl apply --server-side -f "$DIR/../../deploy/chart/templates/crds/"
kubectl wait --for=condition=Established --timeout=60s crd/apis.varcogateway.dev

# One random key per checkout: only its hash goes into the cluster.
if [[ ! -s "$LOCAL/api-key" ]]; then
  (umask 077 && openssl rand -hex 32 | tr -d '\n' >"$LOCAL/api-key")
fi
HASH=$(shasum -a 256 "$LOCAL/api-key" | awk '{print $1}')
kubectl apply -f - <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: key-demo
  namespace: apim
  labels:
    varcogateway.dev/api: echo
data:
  key-demo: '{"keyHash": "sha256:${HASH}", "metadata": {"consumer": "demo"}}'
EOF

if [[ ${WITH_DEX:-1} != 0 ]]; then
  "$DIR/dex.sh"
fi
"$DIR/permissions.sh"

kubectl -n apim rollout status deployment/echo --timeout=300s
kubectl -n outside rollout status deployment/echo --timeout=300s
kubectl -n apim wait gateway/varco --for=condition=Programmed --timeout=300s
kubectl -n apim rollout status deployment/varco --timeout=300s
echo "ready: run $DIR/check.sh"
