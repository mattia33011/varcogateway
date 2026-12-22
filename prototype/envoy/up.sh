#!/usr/bin/env bash
# PROTOTYPE (throwaway). Local cluster with Envoy Gateway, separate from the agentgateway one.
# Needs DOCKER_HOST pointing at the Colima profile, and the k3d-varco cluster stopped (same host port).
set -euo pipefail

CLUSTER=varco-eg
K3S_IMAGE=rancher/k3s:v1.35.5-k3s1
GATEWAY_API_VERSION=v1.6.1
EG_VERSION=v1.10.0

DIR=$(cd "$(dirname "$0")" && pwd)
LOCAL="$DIR/../../.local"
mkdir -p "$LOCAL"
export KUBECONFIG="$LOCAL/kubeconfig-eg"

if ! k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
  k3d cluster create "$CLUSTER" \
    --image "$K3S_IMAGE" \
    --k3s-arg '--disable=traefik@server:*' \
    --port "127.0.0.1:18080:80@loadbalancer" \
    --kubeconfig-update-default=false \
    --kubeconfig-switch-context=false \
    --timeout 300s \
    --wait
fi
(umask 077 && k3d kubeconfig get "$CLUSTER" >"$KUBECONFIG")
[[ $(kubectl config current-context) == "k3d-$CLUSTER" ]] || { echo "unexpected context" >&2; exit 1; }

kubectl apply --server-side -f \
  "https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml"

helm template eg-crds oci://docker.io/envoyproxy/gateway-crds-helm --version "$EG_VERSION" \
  --set crds.gatewayAPI.enabled=false --set crds.envoyGateway.enabled=true |
  kubectl apply --server-side -f -
helm upgrade --install eg oci://docker.io/envoyproxy/gateway-helm --version "$EG_VERSION" \
  -n envoy-gateway-system --create-namespace --skip-crds --wait --timeout 8m

kubectl apply -f - <<EOF
apiVersion: v1
kind: Namespace
metadata: {name: apim}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: echo, namespace: apim}
spec:
  selector: {matchLabels: {app: echo}}
  template:
    metadata: {labels: {app: echo}}
    spec:
      containers:
        - {name: echo, image: "traefik/whoami:v1.11.0", ports: [{containerPort: 80}]}
---
apiVersion: v1
kind: Service
metadata: {name: echo, namespace: apim}
spec:
  selector: {app: echo}
  ports: [{port: 80, targetPort: 80}]
---
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata: {name: eg}
spec: {controllerName: gateway.envoyproxy.io/gatewayclass-controller}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: varco, namespace: apim}
spec:
  gatewayClassName: eg
  allowedListeners: {namespaces: {from: Same}}
  listeners:
    - {name: http, port: 80, protocol: HTTP, allowedRoutes: {namespaces: {from: Same}}}
EOF

kubectl -n apim rollout status deployment/echo --timeout=300s
kubectl -n apim wait gateway/varco --for=condition=Programmed --timeout=300s
echo ready
