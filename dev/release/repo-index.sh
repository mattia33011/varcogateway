#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
#
# Adds a packaged chart to the Helm repository kept in a directory (the `release`
# branch, served by GitHub Pages) and writes the index again from every package in
# it. Used by the release workflow (.github/workflows/release.yml), tested by
# dev/release/test.sh. It needs helm and sha256sum or shasum.
#
#   dev/release/repo-index.sh SITE_DIR BASE_URL PACKAGE.tgz
#
# The index is built from the packages, never merged with the old index: running
# the workflow again for a tag replaces the package, and the digest in the index
# is always the one of the package next to it.
set -euo pipefail

[[ $# -eq 3 ]] || { echo "usage: $0 SITE_DIR BASE_URL PACKAGE.tgz" >&2; exit 2; }
site=$1 url=${2%/} package=$3
[[ -d $site ]] || { echo "::error::$site is not a directory" >&2; exit 1; }
[[ -f $package ]] || { echo "::error::$package does not exist" >&2; exit 1; }
[[ $url =~ ^https://[^/]+(/[^/]+)*$ ]] || { echo "::error::'$url' is not an https URL" >&2; exit 1; }

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

name=$(basename "$package")
cp "$package" "$site/$name"
helm repo index "$site" --url "$url"
touch "$site/.nojekyll"
# The website (site/, published by site.yml on the same branch) owns the home page:
# this one is only for a branch that has none yet.
[[ -f $site/index.html ]] || cat > "$site/index.html" <<HTML
<!doctype html>
<meta charset="utf-8">
<title>Varco Helm repository</title>
<h1>Varco Helm repository</h1>
<pre>helm repo add varcogateway $url
helm repo update varcogateway
helm search repo varcogateway --versions
helm install varco varcogateway/varco --version &lt;version&gt; -n varco -f values.yaml</pre>
<p><a href="index.yaml">index.yaml</a></p>
HTML

# The index lists the package, with its address and its digest.
digest=$(sha256 "$site/$name")
version=$(helm show chart "$site/$name" | sed -n 's/^version: *//p')
index=$(cat "$site/index.yaml")
grep -q "$url/$name" <<<"$index" || { echo "::error::index.yaml does not list $url/$name" >&2; exit 1; }
grep -q "digest: $digest" <<<"$index" || { echo "::error::index.yaml has another digest than $name" >&2; exit 1; }
echo "$name ($version) is in the index, digest $digest"
