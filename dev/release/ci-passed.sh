#!/usr/bin/env bash
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
#
# Fails unless the checks of the CI workflow have passed on a commit. The release
# workflow publishes only what the CI accepted on main, and does not run the tests
# a second time. Needs gh and jq, and a token that can read checks.
#
#   dev/release/ci-passed.sh OWNER/REPOSITORY COMMIT
#
# The required checks are the jobs of .github/workflows/ci.yml. The Cluster
# workflow is not required: it runs on pull requests only, and only when they
# touch the backend or the chart. Of a check that ran twice the latest run counts.
set -euo pipefail

repository=${1:?repository}
commit=${2:?commit}
required=(Contract Backend Frontend Chart "Release scripts" Build)

runs=$(gh api --paginate "repos/$repository/commits/$commit/check-runs?per_page=100" \
  --jq '.check_runs[] | {id, name, status, conclusion}' | jq -s '.')

status=0
for name in "${required[@]}"; do
  state=$(jq -r --arg n "$name" '
    map(select(.name == $n)) | sort_by(.id) | last
    | if . == null then "missing" elif .status != "completed" then "not finished" else .conclusion end' <<<"$runs")
  if [[ $state == success ]]; then
    echo "ok: $name"
  else
    echo "not ok: $name ($state)" >&2
    status=1
  fi
done
if ((status != 0)); then
  echo "The CI has not passed on $commit: wait for it on main, then run this workflow again." >&2
fi
exit $status
