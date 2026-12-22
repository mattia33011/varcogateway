#!/usr/bin/env bash
# Smoke test: the demo API answers only with the right key. The key is never printed.
set -euo pipefail

DIR=$(cd "$(dirname "$0")" && pwd)
LOCAL="$DIR/../../.local"
URL=http://127.0.0.1:18080/echo
# The host name of the route of the test API.
HOST='Host: localhost'
fail=0

expect() {
  local want=$1 label=$2 got
  shift 2
  got=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -H "$HOST" "$@" "$URL")
  echo "$label: $got (expected $want)"
  [[ $got == "$want" ]] || fail=1
}

expect 401 "no key"
expect 401 "wrong key" -H 'Authorization: Bearer wrong'
# Header passed through a file descriptor so the key does not show up in the process list.
expect 200 "valid key" -H @<(printf 'Authorization: Bearer %s' "$(cat "$LOCAL/api-key")")

body=$(curl -s --max-time 10 -H "$HOST" -H @<(printf 'Authorization: Bearer %s' "$(cat "$LOCAL/api-key")") "$URL")
if grep -qi '^Authorization:' <<<"$body"; then
  echo "key forwarded to backend: yes (unexpected)"
  fail=1
else
  echo "key forwarded to backend: no"
fi
exit $fail
