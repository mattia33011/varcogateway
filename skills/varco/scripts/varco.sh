#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
#
# Changes the resources of Varco with kubectl, using only the verbs of the Role
# varco-edit (get, list, create, update): no patch, no watch.
#
#   varco.sh --context C --namespace N change   API JQ_FILTER [--confirm CODE]
#   varco.sh --context C --namespace N deploy   API [--confirm CODE]
#   varco.sh --context C --namespace N withdraw API [--confirm CODE]
#   varco.sh --context C --namespace N wait     API
#   varco.sh --context C --namespace N new-key  CONSUMER --out FILE [--note TEXT]
#                                       [--expires TIME] [--replaces KEY]
#                                       [--environment NAME]
#
# change, deploy and withdraw write nothing without --confirm: they show the
# difference and the code that confirms exactly that difference.
# JQ_FILTER works on the spec of the API, for example: .draft.timeoutSeconds = 5
#
# new-key writes the value of the Key to FILE, which must not exist, and never
# prints it. TIME is in UTC, for example 2027-03-31T23:59:59Z; KEY is the name of
# the resource that the new Key takes the place of: it goes on working. NAME is
# the only environment whose APIs the Key opens. Without it the Key takes that of
# the one it replaces, or else opens every environment, production included.
set -euo pipefail

die() { echo "error: $*" >&2; exit 1; }
usage() { sed -n '/^# Changes/,/production included\.$/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2; }

context='' namespace='' confirm='' out='' note='' expires='' replaces='' environment=''
args=()
while (($#)); do
  case $1 in
    --context | --namespace | --confirm | --out | --note | --expires | --replaces | --environment)
      (($# >= 2)) || die "$1 needs a value"
      case $1 in
        --context) context=$2 ;;
        --namespace) namespace=$2 ;;
        --confirm) confirm=$2 ;;
        --out) out=$2 ;;
        --note) note=$2 ;;
        --expires) expires=$2 ;;
        --replaces) replaces=$2 ;;
        --environment) environment=$2 ;;
      esac
      shift 2
      ;;
    -h | --help) usage ;;
    --*) die "unknown option $1" ;;
    *) args+=("$1"); shift ;;
  esac
done
((${#args[@]} >= 2)) || usage
command=${args[0]} name=${args[1]}
# Never the current context: it may be another cluster.
[[ -n $context ]] || die "--context is required"
[[ -n $namespace ]] || die "--namespace is required"
[[ $name =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?$ ]] || die "not a valid name: $name"
for tool in kubectl jq; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done

k() { kubectl --context "$context" --namespace "$namespace" "$@"; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | cut -d' ' -f1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

read_api() {
  k get apis.varcogateway.dev "$name" -o json >"$work/api.json"
  jq -e '.metadata.deletionTimestamp == null' "$work/api.json" >/dev/null || die "the API $name is being deleted"
}

# The panel makes this check before a deploy and the controller does not: a
# route to a port that the Service lacks is accepted, and answers 503.
check_service() {
  local service service_namespace port ports
  [[ $(jq -r '.spec.draft.backend.type // ""' "$work/api.json") == service ]] || return 0
  service=$(jq -r '.spec.draft.backend.service.name // ""' "$work/api.json")
  service_namespace=$(jq -r '.spec.draft.backend.service.namespace // ""' "$work/api.json")
  port=$(jq -r '.spec.draft.backend.service.port // ""' "$work/api.json")
  service_namespace=${service_namespace:-$namespace}
  [[ -n $service && -n $port ]] || die "the draft lacks the name or the port of the Service"
  if ! kubectl --context "$context" --namespace "$service_namespace" get service "$service" -o json \
    >"$work/service.json" 2>"$work/service.err"; then
    if grep -q '(NotFound)' "$work/service.err"; then
      die "the Service $service_namespace/$service does not exist"
    fi
    echo "warning: the Service $service_namespace/$service was not checked: $(cat "$work/service.err")"
    return 0
  fi
  ports=$(jq -r '[.spec.ports[]? | select((.protocol // "TCP") == "TCP") | .port] | join(", ")' "$work/service.json")
  jq -e --argjson port "$port" 'any(.spec.ports[]?; (.protocol // "TCP") == "TCP" and .port == $port)' \
    "$work/service.json" >/dev/null ||
    die "the Service $service_namespace/$service has no TCP port $port (it has: ${ports:-none})"
}

# Shows what changes from api.json to new.json, or writes it when confirmed.
# The write carries the resourceVersion that was read, so it cannot undo a
# change that somebody else makes meanwhile.
propose() {
  local code
  jq -S .spec "$work/api.json" >"$work/before"
  jq -S .spec "$work/new.json" >"$work/after"
  code=$({ echo "$context $namespace $name $command"; cat "$work/before" "$work/after"; } | sha256 | cut -c1-12)
  if [[ -z $confirm ]]; then
    echo "context $context, namespace $namespace, API $name: $command"
    if cmp -s "$work/before" "$work/after"; then
      echo "(the spec does not change)"
    else
      diff -U 3 -L current -L new "$work/before" "$work/after" || true
    fi
    if jq -e '[.metadata.labels // {}, .metadata.annotations // {}] | add | keys
        | any(test("argocd|fluxcd|app.kubernetes.io/managed-by"))' "$work/api.json" >/dev/null; then
      echo "warning: labels say that a tool manages this API, and it may undo the change: change it at its source"
    fi
    echo "nothing was written; to apply exactly this: --confirm $code"
    exit 0
  fi
  [[ $confirm == "$code" ]] || die "the code does not match: the API or the change is not the one shown. Nothing was written"
  k replace -f "$work/new.json"
}

# Polls, because the Role has no watch. A status counts only if it is about the
# spec and the deploy request that are there now.
wait_api() {
  local deadline=$((SECONDS + 120)) state=''
  while ((SECONDS < deadline)); do
    k get apis.varcogateway.dev "$name" -o json >"$work/now.json"
    state=$(jq -r '
      if .status.observedGeneration != .metadata.generation
        or (.metadata.annotations["varcogateway.dev/deploy-request"] // "") != (.status.observedDeployRequest // "")
      then "waiting"
      elif .spec.deployed == null and (.status.state // "") == "" then "draft"
      else .status.state // "waiting" end' "$work/now.json")
    case $state in
      ready | draft) break ;;
      error) break ;;
    esac
    sleep 2
  done
  jq --arg state "$state" '{name: .metadata.name, state: $state, reason: .status.reason,
    previousAddress: .status.previousAddress, access: .status.access} | with_entries(select(.value != null))' "$work/now.json"
  [[ $state == ready || $state == draft ]]
}

new_key() {
  local value hash key
  [[ -n $out ]] || die "--out is required"
  k get consumers.varcogateway.dev "$name" -o json >"$work/consumer.json"
  jq -e '.metadata.deletionTimestamp == null' "$work/consumer.json" >/dev/null || die "the Consumer $name is being deleted"
  if [[ -n $expires ]]; then
    [[ $expires =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || die "--expires wants a time like 2027-03-31T23:59:59Z"
    # In this form the order of the text is the order of time.
    [[ $expires > $(date -u +%Y-%m-%dT%H:%M:%SZ) ]] || die "--expires has passed already"
  fi
  if [[ -n $replaces ]]; then
    k get keys.varcogateway.dev "$replaces" -o json >"$work/old.json"
    [[ $(jq -r .spec.consumerName "$work/old.json") == "$name" ]] || die "the Key $replaces is not of the Consumer $name"
    local old
    old=$(jq -r '.spec.environment // ""' "$work/old.json")
    [[ -z $old || -z $environment || $old == "$environment" ]] || die "the Key $replaces is of the environment $old"
    environment=${environment:-$old}
  fi
  # As the panel does: 52 characters of base32, 260 bits.
  value=vk_$(head -c 4096 /dev/urandom | LC_ALL=C tr -dc 'A-Z2-7' | cut -c1-52)
  [[ $value =~ ^vk_[A-Z2-7]{52}$ ]] || die "no Key was generated"
  key=key-$(head -c 1024 /dev/urandom | LC_ALL=C tr -dc 'a-z2-7' | cut -c1-16)
  # noclobber: an existing file, or a link, is never written over.
  (umask 077 && set -o noclobber && printf '%s' "$value" >"$out") 2>/dev/null || die "cannot create $out (does it exist?)"
  hash=$(printf '%s' "$value" | sha256)
  jq -n --arg key "$key" --arg consumer "$name" --arg hash "sha256:$hash" --arg prefix "${value:0:8}" --arg note "$note" \
    --arg expires "$expires" --arg replaces "$replaces" --arg environment "$environment" '
    {apiVersion: "varcogateway.dev/v1alpha1", kind: "Key", metadata: {name: $key},
     spec: ({consumerName: $consumer, hash: $hash, prefix: $prefix} + if $note == "" then {} else {note: $note} end
       + if $expires == "" then {} else {expiresAt: $expires} end
       + if $replaces == "" then {} else {replaces: $replaces} end
       + if $environment == "" then {} else {environment: $environment} end)}' \
    >"$work/key.json"
  unset value
  if ! k create -f "$work/key.json"; then
    rm -f "$out"
    die "the Key was not confirmed and its value was discarded. If $key exists all the same, delete it"
  fi
  echo "the value is in $out, readable only by you: move it to its Secret or password manager, then delete the file"
}

case $command in
  change)
    ((${#args[@]} == 3)) || usage
    read_api
    jq ".spec |= (${args[2]})" "$work/api.json" >"$work/new.json" || die "the filter failed"
    [[ $(jq -cS .spec.deployed "$work/api.json") == "$(jq -cS .spec.deployed "$work/new.json")" ]] ||
      die "change does not touch what is deployed: change the draft, then use deploy or withdraw"
    propose
    ;;
  deploy)
    ((${#args[@]} == 2)) || usage
    read_api
    check_service
    # New each time, so that a deploy with no differences is a retry.
    request=$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')
    jq --arg request "$request" '.spec.deployed = .spec.draft
      | .metadata.annotations["varcogateway.dev/deploy-request"] = $request' "$work/api.json" >"$work/new.json"
    propose
    wait_api
    ;;
  withdraw)
    ((${#args[@]} == 2)) || usage
    read_api
    jq -e '.spec.deployed != null' "$work/api.json" >/dev/null || die "the API $name is not deployed"
    jq 'del(.spec.deployed)' "$work/api.json" >"$work/new.json"
    propose
    wait_api
    ;;
  wait)
    ((${#args[@]} == 2)) || usage
    wait_api
    ;;
  new-key)
    ((${#args[@]} == 2)) || usage
    new_key
    ;;
  *) usage ;;
esac
