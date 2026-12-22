#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
#
# Validates the tag of a release and derives the version from it. Used by the
# release workflow (.github/workflows/release.yml), tested by dev/release/test.sh.
#
#   dev/release/version.sh v1.2.3
#
# A tag is vMAJOR.MINOR.PATCH, optionally followed by -PRERELEASE, as in semantic
# versioning 2.0.0 (v1.2.3-rc.1). Build metadata (+build) is refused: a plus
# sign cannot be part of the tag of an image. Numbers have no leading zeros.
#
# Prints key=value lines, ready for $GITHUB_OUTPUT:
#   version=1.2.3-rc.1    the tag without the v: the tag of the image, the
#                         version and the appVersion of the chart
#   prerelease=true       true when there is a prerelease suffix
# Exits with 1 and a message on stderr when the tag is not valid.
set -euo pipefail
export LC_ALL=C

tag=${1-}

num='0|[1-9][0-9]*'
ident='0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*'
pattern="^v($num)\\.($num)\\.($num)(-($ident)(\\.($ident))*)?\$"

if ! [[ $tag =~ $pattern ]]; then
  echo "'$tag' is not a release tag: use vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-PRERELEASE, for example v0.1.0 or v0.2.0-rc.1" >&2
  exit 1
fi

version=${tag#v}
# The tag of an image is at most 128 characters.
if ((${#version} > 128)); then
  echo "'$tag' is too long for the tag of an image" >&2
  exit 1
fi

prerelease=false
if [[ $version == *-* ]]; then
  prerelease=true
fi

echo "version=$version"
echo "prerelease=$prerelease"
