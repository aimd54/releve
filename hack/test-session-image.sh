#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks the session images: user 1000 with HOME at /home/session,
# session-init under tini, the pinned agent, mise and gellee.
set -euo pipefail

usage="usage: test-session-image.sh CLAUDE_IMAGE OPENCODE_IMAGE"
claude_image=${1:?$usage}
opencode_image=${2:?$usage}

fail() {
  echo "$*" >&2
  exit 1
}
# run IMAGE PROGRAM ARGS...: PROGRAM in IMAGE, in place of session-init.
run() { docker run --rm --entrypoint "$2" "$1" "${@:3}"; }

for image in "$claude_image" "$opencode_image"; do
  uid=$(run "$image" id -u)
  [ "$uid" = 1000 ] || fail "$image runs as uid $uid, want 1000"
  home=$(run "$image" sh -c 'printf %s "$HOME"')
  [ "$home" = /home/session ] || fail "$image has HOME=$home, want /home/session"
  entry=$(docker image inspect -f '{{json .Config.Entrypoint}}' "$image")
  [ "$entry" = '["/usr/bin/tini","--","/usr/local/bin/session-init"]' ] ||
    fail "$image has entrypoint $entry"
  for tool in git tmux jq column mise gellee gellee-session-start gellee-prompt; do
    run "$image" sh -c "command -v $tool" >/dev/null || fail "$image lacks $tool"
  done
  version=$(run "$image" mise --version)
  case $version in *2026.12.5*) ;; *) fail "$image has mise $version, want 2026.12.5" ;; esac
  run "$image" test -f /opt/gellee/skills/handoff/SKILL.md || fail "$image lacks gellee's /handoff skill"
  out=$(run "$image" gellee flush 2>&1 || true)
  case $out in
  *"GELLEE_STATE is required"*) ;;
  *) fail "$image: gellee has no flush, want v0.4.0: $out" ;;
  esac
  run "$image" test -f /opt/gellee/opencode/gellee-status.ts || fail "$image lacks gellee's opencode plugin"
  for part in releve gellee mise; do
    run "$image" test -s "/usr/share/licenses/$part/LICENSE" || fail "$image lacks the licence of $part"
  done
  out=$(docker run --rm "$image" 2>&1 || true)
  case $out in
  *RELEVE_ANNOTATIONS*) ;;
  *) fail "$image: session-init did not report its missing configuration: $out" ;;
  esac
done
env_out=$(run "$claude_image" env)
for v in DISABLE_TELEMETRY=1 DISABLE_ERROR_REPORTING=1 DISABLE_AUTOUPDATER=1 ENABLE_CLAUDEAI_MCP_SERVERS=false; do
  printf '%s\n' "$env_out" | grep -qx "$v" || fail "the Claude image lacks $v, which login and logout under exec need"
done
version=$(run "$claude_image" claude --version)
case $version in 2.1.337*) ;; *) fail "claude is $version, want 2.1.337" ;; esac
run "$opencode_image" test -s /usr/share/licenses/opencode/LICENSE || fail "$opencode_image lacks the licence of opencode"
version=$(run "$opencode_image" opencode --version)
case $version in *2.4.5*) ;; *) fail "opencode is $version, want 2.4.5" ;; esac
echo "session images ok: uid 1000, tini and session-init, Claude Code 2.1.337 with its network switches, opencode 2.4.5, mise, gellee v0.4.0 and its opencode plugin"
