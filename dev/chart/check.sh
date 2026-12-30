#!/usr/bin/env bash
# Checks of the Helm chart that need no cluster: lint and render with each test
# values file of deploy/chart/ci, assertions on what is rendered, and the values
# that must be refused. Needs helm. Run from anywhere (make lint-chart).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
CHART=$ROOT/deploy/chart
CI=$CHART/ci
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

render() { helm template varco "$CHART" -n apim "$@"; }

# Whatever the values, these hold.
for values in "$CI"/*.yaml; do
  name=$(basename "$values" .yaml)
  echo "== $name"
  helm lint "$CHART" -f "$values" --strict >"$OUT/lint.txt" 2>&1 || { cat "$OUT/lint.txt"; fail "helm lint $name"; }
  render -f "$values" >"$OUT/$name.yaml"
  r=$OUT/$name.yaml
  # One replica on the volume, unless there is a PostgreSQL to share.
  if [[ $name != postgresql ]]; then
    grep -q '^    type: Recreate$' "$r" || fail "$name: the strategy is not Recreate"
    grep -q '^  replicas: 1$' "$r" || fail "$name: not one replica"
    grep -q 'claimName: ' "$r" || fail "$name: no volume"
    ! grep -Eq 'resources: \[leases\]|election:' "$r" || fail "$name: an election that nobody needs"
  fi
  grep -q '^  type: ClusterIP$' "$r" || fail "$name: the Service is not a ClusterIP"
  ! grep -Eq 'kind: (Ingress|HTTPRoute)|type: (LoadBalancer|NodePort)' "$r" || fail "$name: the chart exposes the panel"
  ! grep -Eq '(resources|verbs|apiGroups|resourceNames): .*\*' "$r" || fail "$name: a wildcard in the permissions"
  [[ $(grep -c 'helm.sh/resource-policy: keep' "$r") -ge 4 ]] || fail "$name: the CRDs lack the keep annotation"
  [[ $(grep -c '^kind: CustomResourceDefinition$' "$r") -eq 4 ]] || fail "$name: expected four CRDs"
  for setting in 'runAsUser: 65532' 'fsGroup: 65532' 'readOnlyRootFilesystem: true' 'allowPrivilegeEscalation: false' \
    'drop: \[ALL\]' 'type: RuntimeDefault' 'path: /healthz' 'path: /readyz'; do
    grep -q "$setting" "$r" || fail "$name: missing $setting"
  done
  # The ServiceAccount may write the access requests, and update the Consumers.
  grep -q 'resources: \[accessrequests\]' "$r" && grep -q 'resources: \[accessrequests/status\]' "$r" || fail "$name: no permission on accessrequests"
  grep -A2 'resources: \[consumers\]' "$r" | grep -q 'update' || fail "$name: the Consumers cannot be updated"
  # The Roles of people are there, and bound to nobody.
  grep -q 'name: varco-read$' "$r" && grep -q 'name: varco-edit$' "$r" || fail "$name: the Roles of people are missing"
  ! grep -E 'kind: (Role|Cluster)?RoleBinding' -A12 "$r" | grep -Eq 'name: varco-(read|edit)' || fail "$name: a binding for the Roles of people"
done

echo "== the CRDs listed for Artifact Hub"
listed=$(sed -nE 's/^      name: ([a-z]+\.varcogateway\.dev)$/\1/p' "$CHART/Chart.yaml" | sort)
rendered=$(sed -nE 's/^  name: ([a-z]+\.varcogateway\.dev)$/\1/p' "$OUT/minimal.yaml" | sort)
[[ -n $listed && $listed == "$rendered" ]] || fail "Chart.yaml lists other CRDs than the chart has: $listed / $rendered"

echo "== claims"
grep -q 'kind: PersistentVolumeClaim' "$OUT/minimal.yaml" || fail "minimal: no claim"
grep -q 'helm.sh/resource-policy: keep' <(grep -B3 -A12 'kind: PersistentVolumeClaim' "$OUT/minimal.yaml") || fail "the claim is not kept"
grep -q 'storage: "1Gi"' "$OUT/minimal.yaml" || fail "the default claim is not 1Gi"
grep -q 'storageClassName: "fast"' "$OUT/storage.yaml" || fail "storage: the class is lost"
grep -q 'storage: "5Gi"' "$OUT/storage.yaml" || fail "storage: the size is lost"
! grep -q 'kind: PersistentVolumeClaim' "$OUT/full.yaml" || fail "full: a claim next to an existing one"
grep -q 'claimName: varco-data' "$OUT/full.yaml" || fail "full: the existing claim is not used"

echo "== image pull secrets"
grep -q -- '- name: registry' "$OUT/full.yaml" || fail "full: imagePullSecrets are lost"

echo "== permissions"
roles=$(grep -c '^kind: Role$' "$OUT/full.yaml")
[[ $roles -eq 7 ]] || fail "full: expected 5 Roles of the service account and 2 of people, got $roles"
# One Role per namespace of the release, of a Gateway and of a backend.
for ns in apim agentgateway-system shop billing edge; do
  grep -q "^  namespace: $ns$" "$OUT/full.yaml" || fail "full: nothing in the namespace $ns"
done
[[ $(grep -c '^kind: Role$' "$OUT/minimal.yaml") -eq 3 ]] || fail "minimal: expected one Role of the service account and 2 of people"
grep -q 'resourceNames: \["internal","public"\]' "$OUT/full.yaml" || fail "full: the Gateways are not named"
grep -q 'resourceNames: \["agentgateway","core"\]' "$OUT/full.yaml" || fail "full: the GatewayClasses are not named"
# Nothing is written outside the release namespace.
outside=$(awk -v RS='---' '/kind: Role\n/ && /app.kubernetes.io\/name: varco/ && !/namespace: apim\n/' "$OUT/full.yaml" | grep -E 'verbs: \[.*(create|update|patch|delete)' || true)
[[ -z $outside ]] || fail "full: a write outside the release namespace: $outside"

echo "== metrics, dashboard and Prometheus"
for r in minimal storage; do
  ! grep -Eq 'metrics|grafana_dashboard|prometheus-token' <(grep -v '^ *#' "$OUT/$r.yaml" | sed '/kind: CustomResourceDefinition/,/^---$/d') || fail "$r: metrics or dashboard that nobody asked for"
done
grep -q '^      listenAddress: ":9090"$' "$OUT/full.yaml" || fail "full: Varco does not open the port of the metrics"
grep -q '^  name: varco-metrics$' "$OUT/full.yaml" || fail "full: no Service of the metrics"
[[ $(grep -c 'targetPort: metrics' "$OUT/full.yaml") -eq 1 ]] || fail "full: the metrics are on the Service of the panel"
grep -q '^kind: ServiceMonitor$' "$OUT/full.yaml" && grep -q '^    release: prometheus$' "$OUT/full.yaml" || fail "full: no ServiceMonitor"
grep -q 'grafana_dashboard: "1"' "$OUT/full.yaml" && grep -q '"uid": "varco"' "$OUT/full.yaml" || fail "full: no dashboard"
grep -q 'secretName: prometheus-token' "$OUT/full.yaml" && grep -q 'mountPath: /etc/varco/prometheus$' "$OUT/full.yaml" || fail "full: the token of Prometheus is not mounted"

echo "== recording of calls"
for r in minimal storage full; do
  ! grep -v '^ *#' "$OUT/$r.yaml" | sed '/kind: CustomResourceDefinition/,/^---$/d' | grep -q 'recording' || fail "$r: a recording that nobody asked for"
done
render -f "$CI/recording.yaml" --show-only templates/recorder.yaml >"$OUT/recorder.txt"
[[ $(grep -c '^kind: ' "$OUT/recorder.txt") -eq 5 ]] || fail "recording: not the five resources of the recorder"
grep -q '^      service: varco-recorder$' "$OUT/recording.yaml" && grep -q '^      certificateSecret: varco-recorder-tls$' "$OUT/recording.yaml" &&
  grep -q '^      authoritySecret: varco-authority$' "$OUT/recording.yaml" || fail "recording: Varco does not know the recorder"
# The recorder reads its certificate, and nothing else where no Gateway is of Envoy Gateway.
[[ $(grep -c 'verbs:' "$OUT/recorder.txt") -eq 1 ]] && grep -q 'verbs: \[get, list, watch\]' "$OUT/recorder.txt" &&
  grep -q 'resourceNames: \["varco-recorder-tls"\]' "$OUT/recorder.txt" || fail "recording: the recorder may do more than read its certificate"
grep -q 'readOnlyRootFilesystem: true' "$OUT/recorder.txt" && ! grep -Eq 'volumeMounts|emptyDir' "$OUT/recorder.txt" || fail "recording: the recorder has where to write"
! grep -q 'app.kubernetes.io/name: varco$' "$OUT/recorder.txt" || fail "recording: the Service of the panel selects the recorder"
! grep -Eq 'backendtlspolicies|envoyextensionpolicies' "$OUT/recording.yaml" || fail "recording: permissions that only Envoy Gateway needs"
# The only writes outside the release namespace: one policy per Gateway, by name.
writes=$(awk -v RS='---' '/kind: Role\n/ && /app.kubernetes.io\/name: varco/ && !/namespace: apim\n/' "$OUT/recording.yaml" | grep -E 'verbs: \[.*(create|update|patch|delete)' | sort -u | tr -s ' ')
[[ $writes == $' verbs: [create]\n verbs: [get, update, delete]' ]] || fail "recording: other writes outside the release namespace: $writes"
grep -q '^      - varco-recording-apim-public$' "$OUT/recording.yaml" || fail "recording: the policy is not named"
# With Envoy Gateway: in the namespace of the Gateway Varco only lists the policies.
render -f "$CI/envoy-gateway.yaml" --set recording.enabled=true >"$OUT/both.txt"
extensions() { awk -v RS='  - apiGroups' '/resources: \[envoyextensionpolicies\]/' <<<"$1" | grep -Eo '(verbs|resourceNames): \[.*\]' | sort | tr '\n' ' '; }
[[ $(extensions "$(awk -v RS='---' '/kind: Role\n/ && /namespace: edge\n/' "$OUT/both.txt")") == 'verbs: [list] ' ]] || fail "recording: other permissions in the namespace of a Gateway of Envoy Gateway"
[[ $(extensions "$(render -f "$CI/envoy-gateway.yaml" --set recording.enabled=true --show-only templates/recorder.yaml)") == 'resourceNames: ["varco-recording-edge.public"] verbs: [get, update] ' ]] ||
  fail "recording: the recorder may write other policies"
! grep -q '^      - varco-recording-apim-public$' "$OUT/both.txt" && grep -q '^      - varco-recording-apim-internal$' "$OUT/both.txt" || fail "recording: a policy of agentgateway on a Gateway of Envoy Gateway"

echo "== the verifier"
for r in minimal storage full recording environments; do
  ! grep -v '^ *#' "$OUT/$r.yaml" | sed '/kind: CustomResourceDefinition/,/^---$/d' | grep -q 'verifier' || fail "$r: a verifier that nobody asked for"
done
v=$OUT/envoy-gateway.yaml
render -f "$CI/envoy-gateway.yaml" --show-only templates/verifier.yaml >"$OUT/verifier.txt"
[[ $(grep -c '^kind: ' "$OUT/verifier.txt") -eq 6 ]] || fail "envoy-gateway: not the six resources of the verifier"
grep -q '^      service: varco-verifier$' "$v" && grep -q '^      port: 9443$' "$v" || fail "envoy-gateway: Varco does not know the verifier"
grep -q '^  replicas: 2$' "$OUT/verifier.txt" && grep -q 'maxUnavailable: 0' "$OUT/verifier.txt" || fail "envoy-gateway: the verifier can be without replicas"
[[ $(grep -Ec 'verbs: \[get, list, watch\]' "$OUT/verifier.txt") -eq 2 && $(grep -c 'verbs:' "$OUT/verifier.txt") -eq 3 ]] &&
  grep -q 'resourceNames: \["varco-verifier-tls"\]' "$OUT/verifier.txt" &&
  [[ $(grep -A1 'resources: \[keys/status\]' "$OUT/verifier.txt" | grep -c 'verbs: \[patch\]') -eq 1 ]] || fail "envoy-gateway: the verifier may do more than read, and write the status of the Keys"
grep -q 'readOnlyRootFilesystem: true' "$OUT/verifier.txt" || fail "envoy-gateway: the verifier can write its file system"
# The certificate of the verifier: Varco fills two Secrets that are empty, by name,
# or reads the one that is given, and makes none.
secrets() { awk -v RS='  - apiGroups' '/resources: \[secrets\]/' "$1" | grep -Eo '(verbs|resourceNames): \[.*\]' | sort | tr '\n' ' '; }
render -f "$CI/envoy-gateway.yaml" --show-only templates/rbac.yaml >"$OUT/rbac.txt"
[[ $(secrets "$OUT/rbac.txt") == 'resourceNames: ["varco-authority","varco-verifier-tls"] verbs: [get, update] ' ]] || fail "envoy-gateway: other permissions on Secrets: $(secrets "$OUT/rbac.txt")"
proxies=$(awk '/^---/{r=""} {r=r $0 "\n"} /^kind: Role$/{role=1} /^kind: RoleBinding$/{role=0} /^  namespace: /{ns=$2} role && ns=="envoy-gateway-system" && /apiGroups|resources|verbs/{print $0}' "$OUT/rbac.txt" | tr -s ' ' | tr -d '\n')
[[ $proxies == ' - apiGroups: [discovery.k8s.io] resources: [endpointslices] verbs: [list]' ]] || fail "envoy-gateway: other permissions where the proxies are: $proxies"
render -f "$CI/envoy-gateway.yaml" --show-only templates/certificates.yaml >"$OUT/certificates.txt"
[[ $(grep -c '^kind: Secret$' "$OUT/certificates.txt") -eq 2 ]] && ! grep -Eq '^(data|stringData):' "$OUT/certificates.txt" || fail "envoy-gateway: not two empty Secrets"
render -f "$CI/envoy-gateway.yaml" --set verifier.certificateSecret=theirs >"$OUT/theirs.txt"
render -f "$CI/envoy-gateway.yaml" --set verifier.certificateSecret=theirs --set recording.enabled=true --show-only templates/rbac.yaml >"$OUT/theirs-recording.txt"
[[ $(secrets "$OUT/theirs-recording.txt") == 'resourceNames: ["theirs"] resourceNames: ["varco-authority","varco-recorder-tls"] verbs: [get, update] verbs: [get] ' ]] ||
  fail "a certificate that is given, and the recorder: other permissions on Secrets: $(secrets "$OUT/theirs-recording.txt")"
[[ $(secrets "$OUT/theirs.txt") == 'resourceNames: ["theirs"] resourceNames: ["theirs"] verbs: [get, list, watch] verbs: [get] ' ]] || fail "a certificate that is given: other permissions on Secrets: $(secrets "$OUT/theirs.txt")"
! grep -Eq '^kind: Secret$|authoritySecret' "$OUT/theirs.txt" && grep -q 'certificateSecret: theirs$' "$OUT/theirs.txt" || fail "a certificate that is given: Varco makes one"
for r in minimal storage full environments; do
  ! grep -Eq 'resources: \[(secrets|backendtlspolicies)\]' "$OUT/$r.yaml" || fail "$r: permissions that only the verifier needs"
done
# With agentgateway it is there only if it is asked for, and then whole.
render -f "$CI/minimal.yaml" --set verifier.enabled=true >"$OUT/asked.txt"
grep -q '^  name: varco-verifier$' "$OUT/asked.txt" && grep -q '^      service: varco-verifier$' "$OUT/asked.txt" &&
  grep -q 'resources: \[backendtlspolicies\]' "$OUT/asked.txt" || fail "a verifier that was asked for: not there"
# A store brings the verifier with it; its password is a file, never an argument.
render -f "$CI/minimal.yaml" --set verifier.store.address=valkey.data:6379 --set verifier.store.passwordSecret.name=pw --set verifier.store.caSecret.name=ca >"$OUT/store.txt"
grep -q '^      sharedLimit: true$' "$OUT/store.txt" && grep -q -- '"-store=valkey.data:6379"' "$OUT/store.txt" && grep -q -- '"-store-tls=true"' "$OUT/store.txt" &&
  grep -q 'secretName: pw$' "$OUT/store.txt" && grep -q 'secretName: ca$' "$OUT/store.txt" || fail "a store: the verifier does not know it"
! grep -q 'store' <(grep -v '^ *#' "$OUT/asked.txt" | sed '/kind: CustomResourceDefinition/,/^---$/d') || fail "a store that nobody gave"
# The Service of the panel must not send anybody to the verifier.
grep -q 'app.kubernetes.io/name: varco$' <(render -f "$CI/envoy-gateway.yaml" --show-only templates/service.yaml) &&
  ! grep -q 'app.kubernetes.io/name: varco$' "$OUT/verifier.txt" || fail "envoy-gateway: the Service of the panel selects the verifier"
! grep -q '^kind: PodDisruptionBudget$' <(render -f "$CI/envoy-gateway.yaml" --set verifier.replicas=1) || fail "one replica that cannot be evicted"

echo "== PostgreSQL"
p=$CI/postgresql.yaml
render -f "$p" --show-only templates/deployment.yaml >"$OUT/several.txt"
grep -q '^  replicas: 2$' "$OUT/several.txt" && grep -q 'maxUnavailable: 0' "$OUT/several.txt" && ! grep -Eq 'Recreate|claimName' "$OUT/several.txt" || fail "postgresql: not two replicas without a volume"
[[ $(grep -c '^kind: PersistentVolumeClaim$' "$OUT/postgresql.yaml") -eq 0 ]] || fail "postgresql: a claim that nothing uses"
[[ $(grep -c '^kind: PodDisruptionBudget$' "$OUT/postgresql.yaml") -eq 1 ]] || fail "postgresql: every replica can be evicted at once"
! grep -q '^kind: PodDisruptionBudget$' <(render -f "$p" --set postgresql.replicas=1) || fail "postgresql: one replica that cannot be evicted"
render -f "$p" --set recording.enabled=true >"$OUT/shared.txt"
grep -q '^      service: varco-recorder$' "$OUT/shared.txt" && grep -q '^      lease: varco$' "$OUT/shared.txt" || fail "postgresql: no recording with several replicas"
grep -q '^      lease: varco$' "$OUT/postgresql.yaml" || fail "postgresql: no election"
leases=$(grep -A2 'resources: \[leases\]' "$OUT/postgresql.yaml" | grep -E 'verbs|resourceNames' | tr -s ' ' | tr '\n' ';')
[[ $leases == ' verbs: [create]; verbs: [get, update]; resourceNames: ["varco"];' ]] || fail "postgresql: other permissions on Leases: $leases"
[[ $(grep -c 'secretName: varco-postgresql$' "$OUT/several.txt") -eq 2 ]] || fail "postgresql: the password or the authority is not mounted"
render -f "$p" --show-only templates/postgresql.yaml | grep -A200 '^kind: Job$' >"$OUT/copy.txt"
grep -q 'helm.sh/hook: pre-upgrade' "$OUT/copy.txt" && grep -q 'claimName: varco$' "$OUT/copy.txt" && grep -q 'automountServiceAccountToken: false' "$OUT/copy.txt" || fail "postgresql: the history is not copied"
! grep -q '^kind: Job$' <(render -f "$p" --set postgresql.copyHistory=false) || fail "postgresql: a copy that nobody asked for"

echo "== a change of the configuration restarts the pod"
a=$(render -f "$CI/minimal.yaml" | grep 'checksum/config')
b=$(render -f "$CI/minimal.yaml" --set config.history.retentionDays=10 | grep 'checksum/config')
c=$(render -f "$CI/minimal.yaml" | grep 'checksum/config')
[[ $a != "$b" ]] || fail "the checksum does not follow the configuration"
[[ $a == "$c" ]] || fail "the checksum is not stable"

echo "== the config is copied as it is"
grep -q 'retentionDays: 30' "$OUT/full.yaml" || fail "config lost"

echo "== values that must be refused"
refused() {
  local why=$1 expected=$2
  shift 2
  if render -f "$CI/minimal.yaml" "$@" >"$OUT/refused.txt" 2>&1; then
    fail "accepted: $why"
  fi
  grep -q -- "$expected" "$OUT/refused.txt" || { cat "$OUT/refused.txt"; fail "$why: the message does not say '$expected'"; }
  echo "ok: $why"
}
refused "a number of replicas" "replicas" --set replicas=2
refused "a strategy" "strategy" --set strategy.type=RollingUpdate
refused "a LoadBalancer" "type" --set service.type=LoadBalancer
refused "a namespace in config" "namespace" --set config.namespace=elsewhere
refused "a misspelled field" "publicUrl" --set config.publicUrl=https://x.example.com
refused "a missing public address" "publicURL" --set config.publicURL=null
refused "a public address with a path" "publicURL" --set config.publicURL=https://varco.example.com/panel
refused "a missing issuer" "issuerURL" --set config.oidc.issuerURL=null
refused "a prefix that reaches system:" "claimPrefix" --set config.oidc.claimPrefix=system:
refused "a missing client secret" "oidcClientSecret" --set oidcClientSecret.name=
refused "a size that is not a size" "size" --set persistence.size=big
refused "a driver that does not exist" "driver" --set-json 'config.gatewayClasses=[{"name":"x","driver":"nginx"}]'
refused "an agentgateway Gateway without a probe address" "probeAddress" \
  --set-json 'config.gatewayClasses=[{"name":"x","driver":"agentgateway","gateways":[{"namespace":"a","name":"b"}]}]'
refused "an Envoy Gateway without a probe address" "probeAddress" \
  --set-json 'config.gatewayClasses=[{"name":"x","driver":"envoy-gateway","gateways":[{"namespace":"a","name":"b"}]}]'
refused "a verifier in config" "verifier" --set config.verifier.service=x
refused "a verifier without replicas" "replicas" --set verifier.replicas=0
refused "an HTTPS host without a certificate" "certificateSecret" \
  --set-json 'config.gatewayClasses=[{"name":"x","driver":"core","gateways":[{"namespace":"a","name":"b","hosts":[{"name":"h.example.com","protocol":"HTTPS"}]}]}]'
refused "a protocol that does not exist" "protocol" \
  --set-json 'config.gatewayClasses=[{"name":"x","driver":"core","gateways":[{"namespace":"a","name":"b","hosts":[{"name":"h.example.com","protocol":"FTP"}]}]}]'
refused "a namespace that is not a name" "backendNamespaces" --set-json 'config.backendNamespaces=["Shop"]'
refused "a list cache that is too long" "listCacheSeconds" --set config.permissions.listCacheSeconds=301
refused "a negative list cache" "listCacheSeconds" --set config.permissions.listCacheSeconds=-1
refused "metrics in config" "metrics" --set config.metrics.listenAddress=:9090
refused "metrics on the port of the panel" "metrics.port" --set metrics.enabled=true --set metrics.port=8080
refused "a recorder with one port" "must differ" --set recording.enabled=true --set recording.port=9444
refused "recording in config" "recording" --set config.recording.service=x
refused "PostgreSQL without a port" "address" --set postgresql.address=db
refused "PostgreSQL without an address" "address" --set postgresql.passwordSecret.name=x
refused "a history to copy to nowhere" "address" --set postgresql.copyHistory=true
refused "an authority without TLS" "postgresql.tls" --set postgresql.address=db:5432 --set postgresql.tls=false --set postgresql.caSecret.name=x
refused "PostgreSQL in config" "postgresql" --set config.postgresql.address=db:5432
refused "PostgreSQL without replicas" "replicas" --set postgresql.replicas=0
refused "a ServiceMonitor without metrics" "metrics.enabled" --set metrics.serviceMonitor.enabled=true
refused "a token without its file" "tokenFile" --set prometheusToken.name=x
refused "an address of Prometheus that is not one" "url" --set config.prometheus.url=prometheus:9090
refused "a pull secret without a name" "name" --set-json 'imagePullSecrets=[{}]'
echo "the chart is fine"
