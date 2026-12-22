#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks the session images: user 1000 with HOME at /home/session,
# session-init under tini, the pinned agent, mise and gellee, and that
# opencode with session-init's configuration offers the gateway's model
# alone, and that mise reuses an installed tool without network.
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
  # shellcheck disable=SC2016 # $HOME expands in the container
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
  out=$(run "$image" env GELLEE_COLLECT=off gellee collect 2>&1 || true)
  [ "$out" = "collect: turned off by GELLEE_COLLECT" ] ||
    fail "$image: gellee collect does not read GELLEE_COLLECT, want v0.5.0: $out"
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
# Without network and with the model fetch off, as in a session: opencode's
# built-in catalog still holds its free models, which the policies remove.
cfg=$(dirname "$0")/../internal/sessioninit/testdata/opencode.jsonc
models=$(docker run --rm -i --network none -e OPENCODE_DISABLE_MODELS_FETCH=1 --entrypoint sh "$opencode_image" -c \
  'mkdir -p ~/.config/opencode && cat >~/.config/opencode/opencode.jsonc && opencode models --standalone' <"$cfg") || fail "opencode models failed: $models"
[ "$models" = releve/default ] || fail "opencode offers models outside the gateway: $models"
# A tool a warm pod installed on the session volume serves a project's
# mise install, exact or by prefix, without network.
vol=releve-test-mise-$$
docker volume create "$vol" >/dev/null
trap 'docker volume rm -f "$vol" >/dev/null' EXIT
docker run --rm -v "$vol:/home/session" --entrypoint mise "$opencode_image" \
  install aqua:mikefarah/yq@4.54.3 >/dev/null 2>&1 || fail "mise could not install yq ahead of a session"
for want in 4.54.3 4.54; do
  # shellcheck disable=SC2016 # $1 expands in the container
  out=$(docker run --rm --network none -v "$vol:/home/session" --entrypoint sh "$opencode_image" -c \
    'mkdir -p p && cd p && printf "[tools]\n\"aqua:mikefarah/yq\" = \"%s\"\n" "$1" >mise.toml &&
     mise trust -q mise.toml && mise install -q && mise exec -- yq --version' sh "$want" 2>&1) ||
    fail "mise install without network did not reuse the installed yq for $want: $out"
  case $out in *"version v4.54.3"*) ;; *) fail "mise ran another yq for $want: $out" ;; esac
done
echo "session images ok: uid 1000, tini and session-init, Claude Code 2.1.337 with its network switches, opencode 2.4.5 offering the gateway's model alone, mise reusing installed tools offline, gellee v0.5.0 and its opencode plugin"
