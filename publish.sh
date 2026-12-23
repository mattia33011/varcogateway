#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
#
# Builds the website and publishes it to the branch `release`, next to the
# packages and the index of the Helm repository, which are never touched. Used by
# site.yml of this branch and by release.yml of main.
#
# The documentation is that of the last stable version in the Helm repository, so
# it describes what people can install; before the first one it is that of main.
#
#   REPOSITORY=owner/name TOKEN=... ./publish.sh
set -euo pipefail

cd "$(dirname "$0")"
token=${TOKEN:-}
unset TOKEN
remote=${REMOTE:-https://github.com/$REPOSITORY}
work=$(mktemp -d)

# A checkout of the branch release, or a new one when there is none yet.
checkout() {
  if git ls-remote --exit-code --heads "$remote" release >/dev/null; then
    git clone --quiet --depth 1 --branch release "$remote" "$1"
  else
    git init --quiet --initial-branch release "$1"
    git -C "$1" remote add origin "$remote"
  fi
}

checkout "$work/now"
version=
if [[ -f $work/now/index.yaml ]]; then
  version=$(sed -nE 's/^ +version: *"?([0-9]+\.[0-9]+\.[0-9]+)"? *$/\1/p' "$work/now/index.yaml" | sort -V | tail -n 1)
fi
ref=${version:+v$version}
ref=${ref:-main}
echo "The documentation is that of $ref."
git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$ref" "$remote" "$work/varco"

npm ci --ignore-scripts --no-audit --no-fund
VARCO_DIR=$work/varco DOCS_REF=$ref npm run build

if [[ -n $token ]]; then
  auth=$(printf 'x-access-token:%s' "$token" | base64 | tr -d '\n')
  echo "::add-mask::$auth"
  export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.https://github.com/.extraheader GIT_CONFIG_VALUE_0="Authorization: basic $auth"
fi
# A release may push to the same branch meanwhile: start again from what it left.
for attempt in 1 2 3; do
  branch=$work/release-$attempt
  checkout "$branch"
  git -C "$branch" rm -r --quiet --ignore-unmatch docs assets
  cp -R dist/. "$branch/"
  touch "$branch/.nojekyll"
  git -C "$branch" add -A
  if git -C "$branch" diff --cached --quiet; then echo "The website has not changed."; exit 0; fi
  git -C "$branch" -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
    commit --quiet -m "Website, documentation of $ref"
  if git -C "$branch" push --quiet origin release; then exit 0; fi
  sleep $((attempt * 5))
done
echo "::error::The branch release could not be pushed"
exit 1
