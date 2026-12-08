#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Renders the chart with its test values and checks it: helm lint,
# kubeconform on the built-in kinds, the rendered fields, and values the
# chart must refuse. Prints one line per check and exits 1 if any failed.
set -euo pipefail

chart=charts/releve
values=$chart/ci/test-values.yaml
namespace=releve-sessions
k8s_version=1.37.0

case "$(yq --version 2>&1)" in
  *mikefarah*) ;;
  *) echo "yq is not mikefarah's yq; run through mise" >&2; exit 1 ;;
esac

out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
fails=0

render() { helm template releve "$chart" --namespace "$namespace" -f "$values" "$@"; }

# expect DESCRIPTION EXPRESSION WANT: yq's EXPRESSION over every rendered
# document must print exactly WANT.
expect() {
  local got
  got=$(yq ea "$2" "$out/all.yaml")
  if [ "$got" = "$3" ]; then
    printf 'ok   %s\n' "$1"
  else
    printf 'FAIL %s\n  expression: %s\n  want: %s\n  got:  %s\n' "$1" "$2" "$3" "$got"
    fails=$((fails + 1))
  fi
}

# refuse DESCRIPTION PATTERN SET_JSON...: rendering with the test values
# and these --set-json overrides must fail, with an error matching the
# extended regular expression PATTERN.
refuse() {
  local desc=$1 pattern=$2 args=() o
  shift 2
  for o in "$@"; do args+=(--set-json "$o"); done
  if render "${args[@]}" > "$out/refused.log" 2>&1; then
    printf 'FAIL %s: rendered\n' "$desc"
    fails=$((fails + 1))
  elif grep -qE "$pattern" "$out/refused.log"; then
    printf 'ok   %s\n' "$desc"
  else
    printf 'FAIL %s: refused for another reason:\n' "$desc"
    sed 's/^/  /' "$out/refused.log"
    fails=$((fails + 1))
  fi
}

helm lint --strict "$chart" -f "$values"
render > "$out/all.yaml"
kubeconform -strict -summary -kubernetes-version "$k8s_version" \
  -skip SandboxTemplate,SandboxWarmPool "$out/all.yaml"

# Values the schema refuses.
refuse "an IPv4 literal in an allowlist" "at '/profiles/opus-claude/egress/0'" \
  'profiles.opus-claude.egress=["1.1.1.1"]'
refuse "an IPv6 literal in an allowlist" "at '/profiles/opus-claude/egress/0'" \
  'profiles.opus-claude.egress=["[::1]"]'
refuse "an integer address in an allowlist" "at '/profiles/opus-claude/egress/0'" \
  'profiles.opus-claude.egress=["2130706433"]'
refuse "a port in an allowlist" "at '/profiles/opus-claude/egress/0'" \
  'profiles.opus-claude.egress=["a.example.com:8443"]'
refuse "a glob inside a name" "at '/profiles/opus-claude/egress/0'" \
  'profiles.opus-claude.egress=["api.*.com"]'
refuse "an image without a digest" "at '/images/gate'" \
  'images.gate="registry.internal/releve-gate:dev"'
refuse "a profile image without a digest" "at '/profiles/opus-claude/image'" \
  'profiles.opus-claude.image="registry.internal/releve-session:dev"'
refuse "Claude Code through a gateway" "at '/profiles/opus-claude/model'" \
  'profiles.opus-claude.model={"gateway":"http://gateway.invalid","name":"m"}'
refuse "opencode on Remote Control" "at '/profiles/qwen-opencode/interface'" \
  'profiles.qwen-opencode.interface="remote-control"'
refuse "opencode with the direct model" "at '/profiles/qwen-opencode/model'" \
  'profiles.qwen-opencode.model="direct"'
refuse "an unknown profile field" "at '/profiles/opus-claude'.*egres" \
  'profiles.opus-claude.egres=["a.example.com"]'
refuse "a profile name that is not a DNS label" "invalid propertyName 'Opus'" \
  'profiles.Opus={"agent":"claude-code","model":"direct","interface":"terminal"}'
refuse "a forge over plain HTTP" "at '/forge/url'" \
  'forge.url="http://forge.internal"'
refuse "a forge URL with credentials" "at '/forge/url'" \
  'forge.url="https://u:p@forge.internal"'
refuse "no state repository" "at '/state/repository'" \
  'state.repository=""'
refuse "no memory store" "at '/memory/repository'" \
  'memory.repository=""'
refuse "an author without an address" "at '/author/email'" \
  'author.email="ada"'

# Proxy (Task 2).

# Sessions (Task 4).

# RBAC and the namespace (Task 5).

if [ "$fails" -ne 0 ]; then
  echo "$fails check(s) failed"
  exit 1
fi
echo "all chart checks passed"
