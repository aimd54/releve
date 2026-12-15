#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks which sign-offs ci/public-gate accepts, on commits made in a
# temporary repository. The gitleaks release pinned in mise.toml is needed.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_COMMITTER_NAME=GitHub GIT_COMMITTER_EMAIL=noreply@github.com
repo="$work/repo"
git init -q -b main "$repo"
cd "$repo"

# commit <author name> <author email> <message>: commits one changed file.
commit() {
  printf '%s\n' "$3" >>file
  git add file
  GIT_AUTHOR_NAME=$1 GIT_AUTHOR_EMAIL=$2 git commit -q -m "$3"
}

ada='Ada Author' ada_mail=ada@example.com
commit "$ada" "$ada_mail" "feat: start

Signed-off-by: $ada <$ada_mail>"
root=$(git rev-parse HEAD)

printf 'forbidden-word\n' >"$work/denylist"
GELLEE_GITLEAKS_VERSION=$(sed -n 's/^"aqua:gitleaks\/gitleaks" = "\(.*\)"$/\1/p' "$here/mise.toml")
export GELLEE_GITLEAKS_VERSION GELLEE_PUBLIC_ROOT=$root GELLEE_DENYLIST="$work/denylist"

failures=0 cases=0
# check <label> <exit status> <expected output> <author name> <author email> <message>
check() {
  local rc=0
  cases=$((cases + 1))
  git reset -q --hard "$root"
  commit "$4" "$5" "$6"
  "$here/ci/public-gate" HEAD "$root" >"$work/out" 2>&1 || rc=$?
  if [ "$rc" = "$2" ] && grep -qF -- "$3" "$work/out" &&
    grep -qF '1 commits, 1 patterns, 1 files' "$work/out"; then
    echo "ok: $1"
  else
    failures=$((failures + 1))
    echo "FAIL: $1: exit $rc, want $2 and: $3" >&2
    sed 's/^/  /' "$work/out" >&2
  fi
}

bot='dependabot[bot]' bot_mail='49699333+dependabot[bot]@users.noreply.github.com'
bot_sob="Signed-off-by: $bot <support@github.com>"
passed='1 commits, 1 patterns, 1 files'
refused='has no Signed-off-by matching its author'

check "an author's own sign-off passes" 0 "$passed" \
  "$ada" "$ada_mail" "feat: change

Signed-off-by: $ada <$ada_mail>"
check "Dependabot's sign-off passes on Dependabot's commit" 0 "$passed" \
  "$bot" "$bot_mail" "build: bump

$bot_sob"
check "Dependabot's commit without a sign-off is refused" 1 "$refused" \
  "$bot" "$bot_mail" "build: bump"
check "Dependabot's commit with another sign-off is refused" 1 "$refused" \
  "$bot" "$bot_mail" "build: bump

Signed-off-by: $ada <$ada_mail>"
check "Dependabot's sign-off on another author's commit is refused" 1 "$refused" \
  "$ada" "$ada_mail" "feat: change

$bot_sob"
check "Dependabot's name on another address is refused" 1 "$refused" \
  "$bot" "$ada_mail" "build: bump

$bot_sob"
check "the deny-list applies to Dependabot's commit" 1 "deny-list: message or identity" \
  "$bot" "$bot_mail" "build: bump forbidden-word

$bot_sob"

[ "$failures" -eq 0 ] || { echo "$failures of $cases cases failed" >&2; exit 1; }
echo "publication gate ok: $cases cases"
