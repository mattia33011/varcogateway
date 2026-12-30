#!/usr/bin/env bash
# Creates the local test cluster. Never touches the default kubeconfig.
# The defaults make the cluster of every day; e2e.sh sets the others to make
# a short-lived one:
#   CLUSTER          name of the k3d cluster
#   HTTP_PORT        port on 127.0.0.1 that the load balancer publishes for the port 80
#   KUBECONFIG_FILE  where the kubeconfig of the cluster is written
#   WITH_DEX         0 leaves out Dex
#   WITH_VARCO       0 leaves out the CRDs of Varco and the permissions of the people
#   IMPLEMENTATION   agentgateway, or envoy-gateway
#   K3S_IMAGE        the version of Kubernetes. The oldest and the newest that both
#                    Gateways support are in .github/workflows/cluster.yml
#   PROXY_REPLICAS   replicas of the proxy of the Gateway, 1 by default
set -euo pipefail

CLUSTER=${CLUSTER:-varco}
K3S_IMAGE=${K3S_IMAGE:-rancher/k3s:v1.35.5-k3s1}
GATEWAY_API_VERSION=v1.6.1
AGENTGATEWAY_VERSION=v1.8.1
ENVOY_GATEWAY_VERSION=v1.10.1
# What implements the Gateway of the cluster.
IMPLEMENTATION=${IMPLEMENTATION:-agentgateway}
[[ $IMPLEMENTATION == agentgateway || $IMPLEMENTATION == envoy-gateway ]] || { echo "unknown IMPLEMENTATION: $IMPLEMENTATION" >&2; exit 1; }
HTTP_PORT=${HTTP_PORT:-18080}

DIR=$(cd "$(dirname "$0")" && pwd)
LOCAL="$DIR/../../.local"
mkdir -p "$LOCAL"
chmod 700 "$LOCAL"
export KUBECONFIG=${KUBECONFIG_FILE:-$LOCAL/kubeconfig}

# From 1.37 k3s installs a Gateway API of its own, as Helm charts, a moment after it
# starts: it would take the place of the version below, or refuse it.
if ! k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
  k3d cluster create "$CLUSTER" \
    --image "$K3S_IMAGE" \
    --k3s-arg '--disable=traefik@server:*' \
    --k3s-arg '--disable=gateway-api-crd@server:*' \
    --port "127.0.0.1:${HTTP_PORT}:80@loadbalancer" \
    --kubeconfig-update-default=false \
    --kubeconfig-switch-context=false \
    --timeout 300s \
    --wait
fi
(umask 077 && k3d kubeconfig get "$CLUSTER" >"$KUBECONFIG")
[[ $(kubectl config current-context) == "k3d-$CLUSTER" ]] || { echo "unexpected context" >&2; exit 1; }

# k3s can stop and start again some seconds after k3d says that the cluster is there:
# seen once in CI, in the middle of this. What comes next finds it running.
for attempt in 1 2 3 4 5; do
  if kubectl apply --server-side -f \
    "https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml"; then break; fi
  echo "the cluster does not answer (attempt $attempt)" >&2
  ((attempt < 5)) || exit 1
  sleep 5
done

if [[ $IMPLEMENTATION == envoy-gateway ]]; then
  # Its own definitions alone: those of the Gateway API are the ones above.
  helm template eg-crds oci://docker.io/envoyproxy/gateway-crds-helm --version "$ENVOY_GATEWAY_VERSION" \
    --set crds.gatewayAPI.enabled=false --set crds.envoyGateway.enabled=true | kubectl apply --server-side -f -
  # Without enableBackend no API can have a backend outside the cluster.
  helm upgrade --install eg oci://docker.io/envoyproxy/gateway-helm --version "$ENVOY_GATEWAY_VERSION" \
    -n envoy-gateway-system --create-namespace --skip-crds \
    --set config.envoyGateway.extensionApis.enableBackend=true --wait --timeout 10m
  kubectl apply -f "$DIR/envoy-gateway.yaml"
  sed 's/gatewayClassName: agentgateway/gatewayClassName: envoy/' "$DIR/manifests.yaml" | kubectl apply -f -
else
  helm upgrade --install agentgateway-crds oci://cr.agentgateway.dev/charts/agentgateway-crds \
    --version "$AGENTGATEWAY_VERSION" -n agentgateway-system --create-namespace --wait
  helm upgrade --install agentgateway oci://cr.agentgateway.dev/charts/agentgateway \
    --version "$AGENTGATEWAY_VERSION" -n agentgateway-system --wait --timeout 10m
  kubectl apply -f "$DIR/manifests.yaml" -f "$DIR/agentgateway.yaml"
fi
# The resources of Varco, as the chart will install them.
if [[ ${WITH_VARCO:-1} != 0 ]]; then
  kubectl apply --server-side -f "$DIR/../../deploy/chart/templates/crds/"
  kubectl wait --for=condition=Established --timeout=60s crd/apis.varcogateway.dev
fi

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
if [[ ${WITH_VARCO:-1} != 0 ]]; then
  "$DIR/permissions.sh"
fi

if [[ ${PROXY_REPLICAS:-1} != 1 ]]; then
  if [[ $IMPLEMENTATION == agentgateway ]]; then
    kubectl -n apim wait gateway/varco --for=condition=Programmed --timeout=300s
    kubectl -n apim scale deployment/varco --replicas="$PROXY_REPLICAS"
  else
    kubectl apply -f - <<EOF
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata: {name: replicas, namespace: envoy-gateway-system}
spec: {provider: {type: Kubernetes, kubernetes: {envoyDeployment: {replicas: $PROXY_REPLICAS}}}}
EOF
    kubectl patch gatewayclass envoy --type=merge -p '{"spec":{"parametersRef":{"group":"gateway.envoyproxy.io","kind":"EnvoyProxy","name":"replicas","namespace":"envoy-gateway-system"}}}'
  fi
fi

kubectl -n apim rollout status deployment/echo --timeout=300s
kubectl -n outside rollout status deployment/echo --timeout=300s
kubectl -n apim wait gateway/varco --for=condition=Programmed --timeout=300s
if [[ $IMPLEMENTATION == agentgateway ]]; then
  kubectl -n apim rollout status deployment/varco --timeout=300s
else
  # Envoy Gateway writes the replicas in the Deployment a moment after the class.
  proxy=(-n envoy-gateway-system deployment -l gateway.envoyproxy.io/owning-gateway-name=varco)
  kubectl wait "${proxy[@]}" --for=jsonpath='{.spec.replicas}'="${PROXY_REPLICAS:-1}" --timeout=300s
  kubectl wait "${proxy[@]}" --for=jsonpath='{.status.readyReplicas}'="${PROXY_REPLICAS:-1}" --timeout=300s
fi
echo "ready: run $DIR/check.sh"
