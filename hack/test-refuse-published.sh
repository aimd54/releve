#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Runs ci/scripts/refuse-published against a fake GitHub API: no release
# and a draft pass; a published release and any API error are refused.
# Every job of the release workflow that can push must run it.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
port=${RELEVE_GUARD_API_PORT:-5058}
api=http://127.0.0.1:$port
work=$(mktemp -d)
fake=
stop() {
  [ -z "$fake" ] || { kill "$fake" 2> /dev/null || true; wait "$fake" 2> /dev/null || true; }
  fake=
}
trap 'stop; command rm -rf "$work"' EXIT
fail() { echo "test-refuse-published: $*" >&2; exit 1; }

cd "$root"
go build -o "$work/fake-github" ./hack/fake-github-releases

# start [flag...]: runs the fake API, which holds a draft for v0.0.0.
start() {
  stop
  "$work/fake-github" -addr "127.0.0.1:$port" -tag v0.0.0 "$@" 2> "$work/fake.log" &
  fake=$!
  for _ in $(seq 50); do
    kill -0 "$fake" 2> /dev/null || fail "the fake API did not start: $(cat "$work/fake.log")"
    if curl -sS -o /dev/null "$api/state" 2> /dev/null; then return; fi
    sleep 0.1
  done
  fail "the fake API does not answer"
}

cases=0
# check <label> <exit status> <expected output>
check() {
  local out rc=0
  cases=$((cases + 1))
  out=$(GH_TOKEN=fake-token GITHUB_API_URL=$api GITHUB_REPOSITORY=o/r \
    ci/scripts/refuse-published v0.0.0 2>&1) || rc=$?
  [ "$rc" = "$2" ] || fail "$1: exit $rc, want $2: $out"
  [[ $out == *"$3"* ]] || fail "$1: want '$3' in: $out"
}

start
check "draft only" 0 "v0.0.0 has no published release"
curl -fsS -X PATCH -d '{"draft": false}' "$api/repos/o/r/releases/7" > /dev/null
check "published" 1 "already published"
curl -fsS -X DELETE "$api/repos/o/r/releases/7"
[ "$(curl -fsS "$api/state")" = "[]" ] || fail "the fake API still holds a release"
check "no release" 0 "v0.0.0 has no published release"

for code in 401 403 500; do
  start -release-status "$code"
  check "HTTP $code for the release" 1 "answered HTTP $code, want 200 or 404"
done
start -repo-status 404
check "unreadable repository" 1 "answered HTTP 404, want 200"
stop
check "no server" 1 "no answer from"

# In each job that can push packages or write releases, the guard is the
# step right after the checkout, so that re-running one job alone meets it.
wf=.github/workflows/release.yml
guard="ci/scripts/refuse-published \"\$GITHUB_REF_NAME\""
jobs=$(yq '.jobs | to_entries | .[]
  | select(.value.permissions.packages == "write" or .value.permissions.contents == "write") | .key' "$wf")
[ "$(tr '\n' ' ' <<< "$jobs")" = "images chart binaries " ] || fail "the jobs that can push are: $jobs"
for job in $jobs; do
  [ "$(yq ".jobs.$job.steps[1].run" "$wf")" = "$guard" ] || fail "job $job does not run the guard right after its checkout"
done
[ "$(yq '.jobs.unpublished.steps[1].run' "$wf")" = "$guard" ] || fail "job unpublished does not run the guard"
[ "$(yq '.jobs.images.needs | contains(["unpublished"])' "$wf")" = true ] || fail "images does not wait for unpublished"
[ "$(yq '.jobs.chart.needs + " " + .jobs.binaries.needs' "$wf")" = "images chart" ] || fail "chart and binaries do not follow images"

echo "refuse-published ok: $cases cases"
