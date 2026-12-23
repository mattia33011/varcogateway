#!/usr/bin/env bash
# Asks a cluster what the ServiceAccount of a Varco release may do, and fails
# when it differs from the intended set: the yes list is what the code needs, the
# no list is a sample of what it must not be able to do. Needs a cluster where the
# chart was installed in NAMESPACE with the values of dev/cluster/e2e-values.yaml
# (the Gateway apim/varco, the GatewayClass agentgateway, the default backend
# namespace), and a kubeconfig that may impersonate.
#
#   RELEASE=panel NAMESPACE=apim KUBECONFIG=... dev/chart/can-i.sh
#
# With DEVELOPER (a user as the cluster sees it, for example oidc:dev@example.com)
# and DEVELOPER_API (the name of an Api that person is bound to by the Role of
# deploy/chart/examples/developer.yaml) it also checks that a Developer reads
# that API and nothing else: no Keys, Consumers or access requests.
set -euo pipefail

NAMESPACE=${NAMESPACE:-apim}
RELEASE=${RELEASE:-panel}
# The name the chart gives the ServiceAccount: the release, or release-varco.
case $RELEASE in *varco*) NAME=$RELEASE ;; *) NAME=$RELEASE-varco ;; esac
SA=system:serviceaccount:$NAMESPACE:$NAME
status=0

check() {
  local want=$1 got
  shift
  # A warning about cluster scoped resources comes first: the answer is the last line.
  got=$(kubectl auth can-i "$@" --as="$SA" 2>/dev/null | tail -n 1 || true)
  if [[ $got != "$want" ]]; then
    echo "FAIL: want $want, got $got: $*"
    status=1
  else
    echo "ok   $want: $*"
  fi
}

yes_for() { while read -r line; do [[ -z $line ]] || { read -ra a <<<"$line"; check yes "${a[@]}"; }; done; }
no_for() { while read -r line; do [[ -z $line ]] || { read -ra a <<<"$line"; check no "${a[@]}"; }; done; }

n=$NAMESPACE
yes_for <<EOF
get apis.varcogateway.dev -n $n
list apis.varcogateway.dev -n $n
watch apis.varcogateway.dev -n $n
create apis.varcogateway.dev -n $n
update apis.varcogateway.dev -n $n
patch apis.varcogateway.dev -n $n
delete apis.varcogateway.dev -n $n
update apis.varcogateway.dev --subresource=status -n $n
get keys.varcogateway.dev -n $n
watch keys.varcogateway.dev -n $n
create keys.varcogateway.dev -n $n
update keys.varcogateway.dev -n $n
patch keys.varcogateway.dev -n $n
delete keys.varcogateway.dev -n $n
update keys.varcogateway.dev --subresource=status -n $n
get consumers.varcogateway.dev -n $n
update consumers.varcogateway.dev -n $n
watch consumers.varcogateway.dev -n $n
create consumers.varcogateway.dev -n $n
patch consumers.varcogateway.dev -n $n
delete consumers.varcogateway.dev -n $n
create httproutes.gateway.networking.k8s.io -n $n
update httproutes.gateway.networking.k8s.io -n $n
delete httproutes.gateway.networking.k8s.io -n $n
watch listenersets.gateway.networking.k8s.io -n $n
create listenersets.gateway.networking.k8s.io -n $n
delete listenersets.gateway.networking.k8s.io -n $n
create agentgatewaypolicies.agentgateway.dev -n $n
patch agentgatewaypolicies.agentgateway.dev -n $n
delete agentgatewaypolicies.agentgateway.dev -n $n
get agentgatewaybackends.agentgateway.dev -n $n
list agentgatewaybackends.agentgateway.dev -n $n
watch agentgatewaybackends.agentgateway.dev -n $n
create agentgatewaybackends.agentgateway.dev -n $n
update agentgatewaybackends.agentgateway.dev -n $n
patch agentgatewaybackends.agentgateway.dev -n $n
delete agentgatewaybackends.agentgateway.dev -n $n
watch configmaps -n $n
create configmaps -n $n
patch configmaps -n $n
delete configmaps -n $n
get gateways.gateway.networking.k8s.io/varco -n $n
get gatewayclasses.gateway.networking.k8s.io/agentgateway
get namespaces/$n
list namespaces
list httproutes.gateway.networking.k8s.io --all-namespaces
list grpcroutes.gateway.networking.k8s.io --all-namespaces
list listenersets.gateway.networking.k8s.io --all-namespaces
get services -n $n
list services -n $n
list endpointslices.discovery.k8s.io -n $n
create accessrequests.varcogateway.dev -n $n
update accessrequests.varcogateway.dev -n $n
delete accessrequests.varcogateway.dev -n $n
update accessrequests.varcogateway.dev --subresource=status -n $n
create subjectaccessreviews.authorization.k8s.io
EOF
no_for <<EOF
get secrets -n $n
list secrets --all-namespaces
get pods -n $n
create deployments.apps -n $n
list gateways.gateway.networking.k8s.io -n $n
get gateways.gateway.networking.k8s.io/other -n $n
update gateways.gateway.networking.k8s.io/varco -n $n
delete gateways.gateway.networking.k8s.io/varco -n $n
get gatewayclasses.gateway.networking.k8s.io/other
list gatewayclasses.gateway.networking.k8s.io
create httproutes.gateway.networking.k8s.io -n kube-system
patch httproutes.gateway.networking.k8s.io -n $n
patch listenersets.gateway.networking.k8s.io -n $n
create referencegrants.gateway.networking.k8s.io -n $n
list referencegrants.gateway.networking.k8s.io -n $n
get configmaps -n kube-system
create configmaps -n kube-system
delete apis.varcogateway.dev -n kube-system
create agentgatewaypolicies.agentgateway.dev -n kube-system
create agentgatewaybackends.agentgateway.dev -n kube-system
update agentgatewaybackends.agentgateway.dev --subresource=status -n $n
get namespaces/kube-system
delete namespaces/$n
update consumers.varcogateway.dev --subresource=status -n $n
create services -n $n
watch endpointslices.discovery.k8s.io -n $n
list endpointslices.discovery.k8s.io -n kube-system
delete services -n $n
create rolebindings.rbac.authorization.k8s.io -n $n
delete customresourcedefinitions.apiextensions.k8s.io
update apis.varcogateway.dev --subresource=finalizers -n $n
create tokenreviews.authentication.k8s.io
EOF
# A Developer: the only permission is get on the Apis they are bound to.
if [[ -n ${DEVELOPER:-} ]]; then
  [[ -n ${DEVELOPER_API:-} ]] || { echo "DEVELOPER needs DEVELOPER_API" >&2; exit 2; }
  as_developer() {
    local want=$1 got
    shift
    got=$(kubectl auth can-i "$@" --as="$DEVELOPER" 2>/dev/null | tail -n 1 || true)
    if [[ $got != "$want" ]]; then
      echo "FAIL: want $want, got $got: $* (as $DEVELOPER)"
      status=1
    else
      echo "ok   $want: $* (as $DEVELOPER)"
    fi
  }
  as_developer yes get apis.varcogateway.dev/"$DEVELOPER_API" -n "$n"
  as_developer no list apis.varcogateway.dev -n "$n"
  as_developer no get apis.varcogateway.dev/no-such-api-of-this-person -n "$n"
  as_developer no update apis.varcogateway.dev/"$DEVELOPER_API" -n "$n"
  for resource in keys consumers accessrequests; do
    as_developer no get "$resource.varcogateway.dev" -n "$n"
    as_developer no list "$resource.varcogateway.dev" -n "$n"
  done
  as_developer no create keys.varcogateway.dev -n "$n"
fi
exit "$status"
