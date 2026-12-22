#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
#
# Tests of the scripts of the release workflow. They need bash and jq, no network.
set -euo pipefail

DIR=$(cd "$(dirname "$0")" && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

echo "== version.sh: valid tags"
check() {
  local tag=$1 version=$2 prerelease=$3 out
  out=$("$DIR/version.sh" "$tag") || fail "$tag was refused"
  [[ $out == "version=$version"$'\n'"prerelease=$prerelease" ]] || fail "$tag: got $out"
  echo "ok: $tag -> $version (prerelease: $prerelease)"
}
check v0.1.0 0.1.0 false
check v1.2.3 1.2.3 false
check v10.20.30 10.20.30 false
check v1.2.3-rc.1 1.2.3-rc.1 true
check v1.0.0-alpha 1.0.0-alpha true
check v1.0.0-alpha.1.x-y 1.0.0-alpha.1.x-y true
check v1.0.0-0 1.0.0-0 true

echo "== version.sh: refused tags"
refused() {
  local tag=$1
  if "$DIR/version.sh" "$tag" >/dev/null 2>"$TMP/err"; then fail "$tag was accepted"; fi
  grep -q 'is not a release tag' "$TMP/err" || fail "$tag: no message ($(cat "$TMP/err"))"
  echo "ok: '$tag' refused"
}
for tag in "" v v1 v1.2 1.2.3 V1.2.3 v1.2.3.4 v1.2.3+build v1.2.3-rc.1+build v01.2.3 v1.02.3 v1.2.03 \
  v1.2.3- v1.2.3-rc. v1.2.3-.rc v1.2.3-01 v1.2.3-rc..1 'v1.2.3 ' ' v1.2.3' v1.2.3-rc_1 'v1.2.3-é' \
  v-1.2.3 v1.2.x release 'v1.2.3
v1.2.4'; do
  refused "$tag"
done
if "$DIR/version.sh" >/dev/null 2>&1; then fail "no argument was accepted"; fi
long=v1.0.0-$(printf 'a%.0s' $(seq 1 130))
if "$DIR/version.sh" "$long" >/dev/null 2>"$TMP/err"; then fail "a tag too long was accepted"; fi
grep -q 'too long' "$TMP/err" || fail "too long: no message"
echo "ok: a tag longer than an image tag refused"

echo "== ci-passed.sh"
# A gh that answers with the runs in $RUNS, one JSON object per line like --jq does.
mkdir "$TMP/bin"
cat >"$TMP/bin/gh" <<'GH'
#!/usr/bin/env bash
[[ $1 == api && $2 == --paginate && $3 == */commits/abc123/check-runs* ]] || { echo "unexpected: $*" >&2; exit 1; }
cat "$RUNS"
GH
chmod +x "$TMP/bin/gh"
runs() { # runs FILE name:status:conclusion:id...
  local file=$1 spec
  shift
  : >"$file"
  for spec in "$@"; do
    IFS=: read -r name status conclusion id <<<"$spec"
    jq -nc --arg n "$name" --arg s "$status" --arg c "$conclusion" --argjson i "$id" \
      '{id: $i, name: $n, status: $s, conclusion: (if $c == "" then null else $c end)}' >>"$file"
  done
}
ci() { PATH="$TMP/bin:$PATH" RUNS=$1 "$DIR/ci-passed.sh" owner/repo abc123; }
passing=(Contract:completed:success:1 Backend:completed:success:2 Frontend:completed:success:3 Chart:completed:success:4 "Release scripts:completed:success:7" Build:completed:success:5)

runs "$TMP/all" "${passing[@]}" Cluster:completed:failure:6
ci "$TMP/all" >/dev/null 2>&1 || fail "all required checks passed, and it failed"
echo "ok: every check passed (a failed Cluster does not count)"

runs "$TMP/failed" "${passing[@]:0:5}" Build:completed:failure:5
! ci "$TMP/failed" >/dev/null 2>&1 || fail "a failed check was accepted"
echo "ok: a failed check refused"

runs "$TMP/missing" "${passing[@]:0:5}"
! ci "$TMP/missing" >/dev/null 2>&1 || fail "a missing check was accepted"
echo "ok: a missing check refused"

runs "$TMP/running" "${passing[@]:0:5}" Build:in_progress::5
! ci "$TMP/running" >/dev/null 2>&1 || fail "a check still running was accepted"
echo "ok: a check that has not finished refused"

runs "$TMP/rerun" "${passing[@]:0:5}" Build:completed:failure:5 Build:completed:success:9
ci "$TMP/rerun" >/dev/null 2>&1 || fail "a successful rerun was refused"
runs "$TMP/rerun2" "${passing[@]:0:5}" Build:completed:success:5 Build:completed:failure:9
! ci "$TMP/rerun2" >/dev/null 2>&1 || fail "a failed rerun was accepted"
echo "ok: the latest run of a check counts"

echo "== repo-index.sh: the Helm repository"
if ! command -v helm >/dev/null; then
  echo "skipped: helm is not installed"
else
  ROOT=$(cd "$DIR/../.." && pwd)
  site="$TMP/site"; mkdir -p "$site" "$TMP/pkg"
  url=https://owner.github.io/repo
  for v in 0.2.0 0.3.0-rc.1; do
    helm package "$ROOT/deploy/chart" --version "$v" --app-version "$v" --destination "$TMP/pkg" >/dev/null
    "$DIR/repo-index.sh" "$site" "$url/" "$TMP/pkg/varco-$v.tgz" >/dev/null || fail "$v was not added"
  done
  [[ $(grep -c "$url/varco-" "$site/index.yaml") -eq 2 ]] || fail "the index does not list both versions"
  [[ -f $site/.nojekyll && -f $site/index.html ]] || fail "no .nojekyll or index.html"
  echo "ok: two versions in one index, the first one kept"

  helm package "$ROOT/deploy/chart" --version 0.2.0 --app-version 0.2.0 --destination "$TMP/pkg" >/dev/null
  "$DIR/repo-index.sh" "$site" "$url" "$TMP/pkg/varco-0.2.0.tgz" >/dev/null || fail "the rerun failed"
  [[ $(grep -c "$url/varco-" "$site/index.yaml") -eq 2 ]] || fail "a rerun duplicated a version"
  echo "ok: a rerun replaces the version"

  echo "the website" >"$site/index.html"
  "$DIR/repo-index.sh" "$site" "$url" "$TMP/pkg/varco-0.2.0.tgz" >/dev/null || fail "a site with a home page failed"
  [[ $(cat "$site/index.html") == "the website" ]] || fail "the home page of the website was replaced"
  echo "ok: the home page of the website is kept"

  ! "$DIR/repo-index.sh" "$site" http://owner.github.io/repo "$TMP/pkg/varco-0.2.0.tgz" >/dev/null 2>&1 || fail "an http URL was accepted"
  ! "$DIR/repo-index.sh" "$TMP/none" "$url" "$TMP/pkg/varco-0.2.0.tgz" >/dev/null 2>&1 || fail "a missing directory was accepted"
  echo "ok: an http URL and a missing directory refused"
fi

echo "the scripts of the release are fine"
