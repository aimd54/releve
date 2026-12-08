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
cm='select(.kind == "ConfigMap" and .metadata.name == "releve-proxy-opus-claude")'
expect "one proxy per profile" \
  '[select(.kind == "Deployment")] | length' "3"
expect "Claude's allowlist: Anthropic's hosts and the profile's, sorted" \
  "$cm"' | .data["acl.yaml"] | from_yaml | .default.allowed_domains | join(",")' \
  "api.anthropic.com,platform.claude.com,proxy.golang.org,sum.golang.org"
expect "opencode's allowlist: the profile's hosts only" \
  'select(.kind == "ConfigMap" and .metadata.name == "releve-proxy-qwen-opencode") | .data["acl.yaml"] | from_yaml | .default.allowed_domains | join(",")' \
  "proxy.golang.org,sum.golang.org"
expect "a host listed twice is allowed once" \
  'select(.kind == "ConfigMap" and .metadata.name == "releve-proxy-probe") | .data["acl.yaml"] | from_yaml | .default.allowed_domains | join(",")' \
  "*.nip.io,api.anthropic.com,localtest.me,platform.claude.com"
expect "the ACL enforces its default rule, with no service rules" \
  "$cm"' | .data["acl.yaml"] | from_yaml | [.version, .default.action, (.services | length)] | join(",")' \
  "v1,enforce,0"
expect "the proxy needs no client identity, idles out at 5m, listens on 3128" \
  "$cm"' | .data["config.yaml"] | from_yaml | [.allow_missing_role, .idle_timeout, .port, .acl_file] | join(",")' \
  "true,5m,3128,/etc/smokescreen/acl.yaml"
dep='select(.kind == "Deployment" and .metadata.name == "releve-proxy-opus-claude")'
expect "the proxy runs the pinned image with its configuration" \
  "$dep"' | .spec.template.spec.containers[0] | [.image, .args[0]] | join(" ")' \
  "registry.internal/releve-proxy@sha256:4444444444444444444444444444444444444444444444444444444444444444 --config-file=/etc/smokescreen/config.yaml"
expect "the proxy restarts when its configuration changes" \
  "$dep"' | .spec.template.metadata.annotations["checksum/config"] | test("^[0-9a-f]{64}$")' \
  "true"
expect "the proxy has no service account token" \
  "$dep"' | .spec.template.spec.automountServiceAccountToken' "false"
expect "the proxy's root filesystem is read-only" \
  "$dep"' | .spec.template.spec.containers[0].securityContext.readOnlyRootFilesystem' "true"
expect "the Service selects the profile's proxy pods" \
  'select(.kind == "Service" and .metadata.name == "releve-proxy-opus-claude") | .spec.selector | to_entries | map(.key + "=" + .value) | join(",")' \
  "app.kubernetes.io/name=releve,app.kubernetes.io/instance=releve,app.kubernetes.io/component=proxy,releve.aimd54.github.io/profile=opus-claude"
pp='select(.kind == "NetworkPolicy" and .metadata.name == "releve-proxy-opus-claude")'
expect "the proxy admits its own profile's sessions only, on 3128" \
  "$pp"' | .spec.ingress[0] | (.from[0].podSelector.matchLabels | to_entries | map(.key + "=" + .value) | join(",")) + " " + (.ports[0].port | tostring)' \
  "app.kubernetes.io/name=releve,app.kubernetes.io/instance=releve,app.kubernetes.io/component=session,releve.aimd54.github.io/profile=opus-claude 3128"
expect "the proxy reaches cluster DNS" \
  "$pp"' | .spec.egress[0].to[0].namespaceSelector.matchLabels["kubernetes.io/metadata.name"]' "kube-system"
expect "the proxy reaches TCP 443 outside private, CGNAT, link-local and loopback ranges, and nothing else" \
  "$pp"' | .spec.egress[1] | .to[0].ipBlock.cidr + " " + (.to[0].ipBlock.except | join(",")) + " " + .ports[0].protocol + "/" + (.ports[0].port | tostring) + " " + ((.ports | length) | tostring)' \
  "0.0.0.0/0 10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,169.254.0.0/16,100.64.0.0/10,127.0.0.0/8 TCP/443 1"
expect "the proxy has no other egress rule" "$pp"' | .spec.egress | length' "2"
expect "the proxy's policy covers both directions" \
  "$pp"' | .spec.policyTypes | join(",")' "Ingress,Egress"

# Sessions (Task 4).

# RBAC and the namespace (Task 5).

if [ "$fails" -ne 0 ]; then
  echo "$fails check(s) failed"
  exit 1
fi
echo "all chart checks passed"
