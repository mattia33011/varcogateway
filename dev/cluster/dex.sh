#!/usr/bin/env bash
# Installs Dex in the local test cluster. Run by up.sh; can be run on its own on
# an existing cluster. Never touches the default kubeconfig.
set -euo pipefail

DIR=$(cd "$(dirname "$0")" && pwd)
LOCAL="$DIR/../../.local"
export KUBECONFIG=${KUBECONFIG_FILE:-$LOCAL/kubeconfig}
[[ -s $KUBECONFIG ]] || { echo "missing $KUBECONFIG: run $DIR/up.sh" >&2; exit 1; }
[[ $(kubectl config current-context) == "k3d-${CLUSTER:-varco}" ]] || { echo "unexpected context" >&2; exit 1; }

# One random client secret per checkout, shared by Dex and Varco.
if [[ ! -s "$LOCAL/oidc-client-secret" ]]; then
  (umask 077 && openssl rand -hex 32 | tr -d '\n' >"$LOCAL/oidc-client-secret")
fi

kubectl apply -f "$DIR/dex.yaml"
# Read from the file, so the secret does not show up in the process list.
kubectl -n dex create secret generic dex-client \
  --from-file=VARCO_CLIENT_SECRET="$LOCAL/oidc-client-secret" --dry-run=client -o yaml |
  kubectl apply --server-side --force-conflicts -f -
# Dex reads configuration and secret only at startup: restart it when they change.
CHECKSUM=$(cat "$DIR/dex.yaml" "$LOCAL/oidc-client-secret" | shasum -a 256 | awk '{print $1}')
kubectl -n dex patch deployment dex --type merge \
  -p "{\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"checksum/config\":\"$CHECKSUM\"}}}}}"
kubectl -n dex rollout status deployment/dex --timeout=300s
