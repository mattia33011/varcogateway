#!/usr/bin/env bash
# Installs in the local test cluster the Roles of the chart and the bindings of
# the Dex users. Run by up.sh; can be run on its own on an existing cluster.
# Never touches the default kubeconfig.
set -euo pipefail

DIR=$(cd "$(dirname "$0")" && pwd)
export KUBECONFIG=${KUBECONFIG_FILE:-$DIR/../../.local/kubeconfig}
[[ -s $KUBECONFIG ]] || { echo "missing $KUBECONFIG: run $DIR/up.sh" >&2; exit 1; }
[[ $(kubectl config current-context) == "k3d-${CLUSTER:-varco}" ]] || { echo "unexpected context" >&2; exit 1; }

# The namespace of dev/cluster/varco.yaml, created by manifests.yaml.
kubectl apply -n apim -f "$DIR/../../deploy/chart/templates/people/"
kubectl apply -f "$DIR/permissions.yaml"

# The example Roles of the chart for a Developer and an approver, with the two
# people of the example replaced by the Dex users of dev/cluster/dex.yaml. The
# Roles name the APIs orders and payments; the test also deploys one that they
# do not name. The examples are the truth: only the two emails change.
for example in developer approver; do
  sed -e 's/alice@example\.com/developer@example.com/' -e 's/bob@example\.com/approver@example.com/' \
    -e 's/shop-alice/shop-developer/' -e 's/shop-bob/shop-approver/' \
    "$DIR/../../deploy/chart/examples/$example.yaml" | kubectl apply -f -
done
