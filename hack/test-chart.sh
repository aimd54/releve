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

# expect DESCRIPTION EXPRESSION WANT [FILE]: yq's EXPRESSION over every
# document of FILE, the render of the test values by default, must print
# exactly WANT.
expect() {
  local got
  got=$(yq ea "$2" "${4:-$out/all.yaml}")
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
refuse "Claude Code on opencode's web interface" "at '/profiles/opus-claude/interface'" \
  'profiles.opus-claude.interface="opencode-web"'
refuse "a profile without an interface" "missing property 'interface'" \
  'profiles.bare={"agent":"opencode","model":{"gateway":"http://gateway.invalid","name":"m"}}'
refuse "opencode in the terminal with the direct model" "at '/profiles/qwen-opencode/model'" \
  'profiles.qwen-opencode.interface="terminal"' 'profiles.qwen-opencode.model="direct"'
refuse "opencode with the direct model" "at '/profiles/qwen-opencode/model'" \
  'profiles.qwen-opencode.model="direct"'
refuse "a tool version given as a number" "at '/profiles/opus-claude/tools/go'" \
  'profiles.opus-claude.tools={"go":1.27}'
refuse "a tool version with a space" "at '/profiles/opus-claude/tools/go'" \
  'profiles.opus-claude.tools={"go":"1.27 node@1"}'
refuse "a tool name that reads as an option" "invalid propertyName '-y'" \
  'profiles.opus-claude.tools={"-y":"1"}'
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
st='select(.kind == "SandboxTemplate" and .metadata.name == "opus-claude")'
qt='select(.kind == "SandboxTemplate" and .metadata.name == "qwen-opencode")'
pod='.spec.podTemplate.spec'
sess="$pod"'.containers[] | select(.name == "session")'
gate="$pod"'.initContainers[] | select(.name == "gate")'
# envval CONTAINER_EXPRESSION NAME: the expression reading one variable.
envval() { printf '%s' "$1"' | .env[] | select(.name == "'"$2"'") | .value'; }
expect "one template per profile" '[select(.kind == "SandboxTemplate")] | length' "3"
expect "the template recreates a failed pod and takes nothing from a claim" \
  "$st"' | .spec | [.failedPodPolicy, .envVarsInjectionPolicy, .volumeClaimTemplatesPolicy, .networkPolicyManagement, (.service | tostring)] | join(",")' \
  "Recreate,Disallowed,Disallowed,Managed,false"
expect "the template records its profile" \
  "$st"' | [.metadata.labels["releve.aimd54.github.io/profile"], .metadata.annotations["releve.aimd54.github.io/agent"], .metadata.annotations["releve.aimd54.github.io/interface"]] | join(",")' \
  "opus-claude,claude-code,remote-control"
expect "session pods carry the labels the proxy admits" \
  "$st"' | .spec.podTemplate.metadata.labels | to_entries | map(.key + "=" + .value) | join(",")' \
  "app.kubernetes.io/name=releve,app.kubernetes.io/instance=releve,app.kubernetes.io/component=session,releve.aimd54.github.io/profile=opus-claude"
expect "the session runs its agent's image" \
  "$st | $sess"' | .image' \
  "registry.internal/releve-session@sha256:1111111111111111111111111111111111111111111111111111111111111111"
expect "the opencode profile runs opencode's image" \
  "$qt | $sess"' | .image' \
  "registry.internal/releve-session@sha256:2222222222222222222222222222222222222222222222222222222222222222"
expect "the session's traffic goes to its own proxy" \
  "$(envval "$st | $sess" HTTPS_PROXY)" "http://releve-proxy-opus-claude.releve-sessions.svc:3128"
expect "every proxy variable is set, in both cases, to the same URL" \
  "$st | $sess"' | [.env[] | select(.name | test("^(HTTPS?_PROXY|https?_proxy)$")) | .value] | (length | tostring) + " " + (unique | length | tostring)' "4 1"
expect "the gate and cluster services stay off the proxy" \
  "$(envval "$st | $sess" NO_PROXY)" "127.0.0.1,localhost,.svc,.cluster.local"
expect "session-init reads the downward API file" \
  "$(envval "$st | $sess" RELEVE_ANNOTATIONS)" "/etc/releve/annotations"
expect "session-init gets the profile's agent and interface" \
  "$st | $sess"' | [.env[] | select(.name == "RELEVE_AGENT" or .name == "RELEVE_INTERFACE") | .value] | join(",")' \
  "claude-code,remote-control"
expect "session-init gets the identities and repositories" \
  "$st | $sess"' | [.env[] | select(.name | test("^RELEVE_(FORGE_URL|STATE_REPO|STATE_BRANCH|MEMORY_REPO|AUTHOR_NAME|AUTHOR_EMAIL|COMMITTER_NAME|COMMITTER_EMAIL)$")) | .value] | join(",")' \
  "https://forge.internal,team/state,main,team/memories,Ada Example,ada@example.invalid,releve-agent,releve-agent@example.invalid"
expect "a Claude session gets no model gateway" \
  "$st | $sess"' | .name + " " + ([.env[] | select(.name | test("^RELEVE_MODEL_"))] | length | tostring)' "session 0"
expect "an opencode session gets its gateway, model and context, as integers" \
  "$qt | $sess"' | [.env[] | select(.name | test("^RELEVE_MODEL_")) | .name + "=" + .value] | join(",")' \
  "RELEVE_MODEL_GATEWAY=http://agentgateway.llm-gateway.svc:8080,RELEVE_MODEL_NAME=local/qwen4-35b,RELEVE_MODEL_CONTEXT=1000000"
expect "a profile's tools reach session-init as name@version, by name" \
  "$(envval "$qt | $sess" RELEVE_TOOLS)" "aqua:mikefarah/yq@4.54.3 go@1.27.4"
expect "a profile without tools sets no RELEVE_TOOLS" \
  "$st | $sess"' | [.env[] | select(.name == "RELEVE_TOOLS")] | length' "0"
expect "HOME is the session volume" \
  "$st | $sess"' | .volumeMounts[] | select(.name == "home") | .mountPath' "/home/session"
expect "the session volume is one RWO claim of the default size" \
  "$st"' | .spec.volumeClaimTemplates[0] | .metadata.name + " " + .spec.accessModes[0] + " " + .spec.resources.requests.storage' \
  "home ReadWriteOnce 10Gi"
expect "the gate's mirrors have a size limit" \
  "$st | $pod"' | .volumes[] | select(.name == "gate-data") | .emptyDir.sizeLimit' "10Gi"
# Ephemeral storage. The kubelet holds the whole pod, its emptyDirs
# included, to the sum of the containers' limits, so the gate's limit
# carries the mirrors' share. A render that fails leaves its file empty
# and fails the checks that read it.
disk='.resources | [.requests["ephemeral-storage"], .limits["ephemeral-storage"]] | join(",")'
expect "the session's ephemeral storage has a limit and requests none" \
  "$st | $sess | $disk" "0,10Gi"
expect "the gate's ephemeral-storage limit is the mirrors' size" \
  "$st | $gate | $disk" "0,10Gi"
render --set storage.scratchSize=3Gi --set storage.mirrorSize=25Gi > "$out/disk.yaml" || true
expect "storage.scratchSize sets every session's limit" \
  "[select(.kind == \"SandboxTemplate\") | $sess | .resources.limits[\"ephemeral-storage\"]] | join(\",\")" "3Gi,3Gi,3Gi" "$out/disk.yaml"
expect "storage.mirrorSize sets the emptyDir's limit and the gate's" \
  "$st | $pod"' | [(.volumes[] | select(.name == "gate-data") | .emptyDir.sizeLimit), (.initContainers[] | select(.name == "gate") | .resources.limits["ephemeral-storage"])] | join(",")' \
  "25Gi,25Gi" "$out/disk.yaml"
render --set-json 'profiles.opus-claude.resources={"requests":{"cpu":"2"},"limits":{"memory":"8Gi"}}' \
  --set-json 'profiles.qwen-opencode.resources={"requests":{"ephemeral-storage":"1Gi"},"limits":{"ephemeral-storage":"40Gi"}}' \
  > "$out/resources.yaml" || true
expect "a profile that sets only cpu and memory keeps the storage limit" \
  "$st | $sess"' | .resources | [.requests.cpu, .limits.memory, .requests["ephemeral-storage"], .limits["ephemeral-storage"]] | join(",")' \
  "2,8Gi,0,10Gi" "$out/resources.yaml"
expect "a profile's own storage request and limit replace the defaults" \
  "$qt | $sess | $disk" "1Gi,40Gi" "$out/resources.yaml"
expect "a profile without resources is unchanged by another's" \
  'select(.kind == "SandboxTemplate" and .metadata.name == "probe") | '"$sess"' | .resources | [.requests.cpu, .requests.memory, .limits.memory, .limits["ephemeral-storage"]] | join(",")' \
  "500m,1Gi,4Gi,10Gi" "$out/resources.yaml"
# The kubelet does not count the termination log as ephemeral storage.
expect "every session's termination log is out of the session user's reach" \
  "[select(.kind == \"SandboxTemplate\") | $sess | .terminationMessagePath] | join(\",\")" \
  "/root/termination-log,/root/termination-log,/root/termination-log"
refuse "a storage limit of zero" "profile opus-claude: .*ephemeral-storage" \
  'profiles.opus-claude.resources={"limits":{"ephemeral-storage":"0"}}'
refuse "a storage limit of zero with a unit" "profile opus-claude: .*ephemeral-storage" \
  'profiles.opus-claude.resources={"limits":{"ephemeral-storage":"0Gi"}}'
refuse "a scratch size of zero" "at '/storage/scratchSize'" 'storage.scratchSize="0Gi"'
refuse "a scratch size without a unit" "at '/storage/scratchSize'" 'storage.scratchSize="10"'
refuse "a mirror size of zero" "at '/storage/mirrorSize'" 'storage.mirrorSize="0Gi"'
refuse "a storage request without its limit" "profile opus-claude: .*ephemeral-storage" \
  'profiles.opus-claude.resources={"requests":{"ephemeral-storage":"20Gi"}}'
expect "a profile's storageSize overrides the default" \
  "$qt"' | .spec.volumeClaimTemplates[0].spec.resources.requests.storage' "20Gi"
expect "the agent's container holds no forge credential" \
  "$st | $sess"' | .name + " " + ([.volumeMounts[] | select(.name == "forge-credential")] | length | tostring)' "session 0"
expect "a profile's secrets reach the session container read-only" \
  "$qt | $sess"' | .volumeMounts[] | select(.mountPath == "/run/releve/secrets/qwen-extra") | .readOnly' "true"
expect "a profile's secret volume names the Secret" \
  "$qt | $pod"' | .volumes[] | select(.name == "secret-0") | .secret.secretName + " " + (.secret.defaultMode | tostring)' "qwen-extra 288"
expect "the gate is a native sidecar running its pinned image" \
  "$st | $gate"' | .restartPolicy + " " + .image' \
  "Always registry.internal/releve-gate@sha256:3333333333333333333333333333333333333333333333333333333333333333"
expect "the gate holds the forge credential, read-only" \
  "$st | $gate"' | .volumeMounts[] | select(.name == "forge-credential") | .mountPath + " " + (.readOnly | tostring)' \
  "/etc/releve-gate/credential true"
expect "the credential volume maps the Secret's key to the credential file" \
  "$st | $pod"' | .volumes[] | select(.name == "forge-credential") | .secret.secretName + " " + .secret.items[0].key + " " + .secret.items[0].path + " " + (.secret.defaultMode | tostring)' \
  "releve-forge token credential 288"
expect "the gate mounts the forge's CA, read-only" \
  "$st | $gate"' | .volumeMounts[] | select(.name == "forge-ca") | .mountPath + " " + (.readOnly | tostring)' \
  "/etc/releve-gate/forge-ca true"
expect "the CA volume maps the ConfigMap's key to ca.crt" \
  "$st | $pod"' | .volumes[] | select(.name == "forge-ca") | .configMap.name + " " + .configMap.items[0].key + " " + .configMap.items[0].path' \
  "forge-ca ca.crt ca.crt"
expect "the agent's container does not mount the forge's CA" \
  "$st | $sess"' | [.volumeMounts[] | select(.name == "forge-ca")] | length' "0"
yq 'del(.forge.caConfigMap)' "$values" > "$out/noca-values.yaml"
helm template releve "$chart" --namespace "$namespace" -f "$out/noca-values.yaml" > "$out/noca.yaml"
got=$(yq ea "$st | $gate"' | [.env[] | select(.name == "GIT_SSL_CAINFO")] | length' "$out/noca.yaml")
got=$got,$(yq ea "$st | $pod"' | [.volumes[] | select(.name == "forge-ca")] | length' "$out/noca.yaml")
if [ "$got" = "0,0" ]; then
  echo "ok   without a CA ConfigMap the gate gets no CA"
else
  echo "FAIL without a CA ConfigMap the gate gets no CA: got $got, want 0,0"
  fails=$((fails + 1))
fi
expect "the gate's configuration" \
  "$st | $gate"' | [.env[] | .name + "=" + .value] | join(",")' \
  "GATE_ANNOTATIONS=/etc/releve/annotations,GATE_ROOT=/var/lib/releve-gate/mirrors,GATE_HOOKS_DIR=/var/lib/releve-gate/hooks,GATE_FORGE_URL=https://forge.internal,GATE_FORGE_USER=releve-agent,GATE_TOKEN_FILE=/etc/releve-gate/credential/credential,GATE_STATE_REPO=team/state,GATE_STATE_BRANCH=main,GATE_MEMORY_REPO=team/memories,GIT_SSL_CAINFO=/etc/releve-gate/forge-ca/ca.crt"
render --set forge.stallTimeout=2m30s > "$out/stall.yaml" || true
expect "forge.stallTimeout sets the gate's timeout in every profile" \
  "[select(.kind == \"SandboxTemplate\") | $(envval "$gate" GATE_STALL_TIMEOUT)] | join(\",\")" \
  "2m30s,2m30s,2m30s" "$out/stall.yaml"
for t in '"90"' '90' '"0s"' '"1500ms"' '"1.5m"' '"30s1m"' '"-1m"'; do
  refuse "a stall timeout of $t" "at '/forge/stallTimeout'" "forge.stallTimeout=$t"
done
expect "the gate runs as its own user on a read-only root" \
  "$st | $gate"' | .securityContext | [(.runAsUser | tostring), (.readOnlyRootFilesystem | tostring)] | join(",")' "65532,true"
expect "both containers read the annotations file" \
  "$st | $pod"' | [(.containers[], .initContainers[]) | .volumeMounts[] | select(.name == "podinfo") | .mountPath] | join(",")' \
  "/etc/releve,/etc/releve"
expect "the annotations file is the pod's annotations" \
  "$st | $pod"' | .volumes[] | select(.name == "podinfo") | .downwardAPI.items[0] | .path + " " + .fieldRef.fieldPath' \
  "annotations metadata.annotations"
expect "the pod has no service account token" "$st | $pod"' | .automountServiceAccountToken' "false"
expect "the pod runs as the session user, restricted" \
  "$st | $pod"' | .securityContext | [(.runAsNonRoot | tostring), (.runAsUser | tostring), (.fsGroup | tostring), .seccompProfile.type] | join(",")' \
  "true,1000,1000,RuntimeDefault"
expect "no container may escalate or keep a capability" \
  "$st | $pod"' | [(.containers[], .initContainers[]) | select(.securityContext.allowPrivilegeEscalation == false and (.securityContext.capabilities.drop | join(",")) == "ALL")] | length' "2"
np='.spec.networkPolicy'
expect "session ingress is closed" "$st"' | '"$np"'.ingress | length' "0"
expect "a Claude session reaches DNS, the forge and its proxy" \
  "$st"' | '"$np"'.egress | length' "3"
expect "an opencode session also reaches agentgateway" \
  "$qt"' | '"$np"'.egress | length' "4"
expect "the session's first rule is cluster DNS" \
  "$st"' | '"$np"'.egress[0].to[0].namespaceSelector.matchLabels["kubernetes.io/metadata.name"] + " " + ('"$np"'.egress[0].ports | map(.protocol) | join("/"))' \
  "kube-system UDP/TCP"
expect "the forge rule is the installation's" \
  "$st"' | '"$np"'.egress[1].to[0].ipBlock.cidr' "192.0.2.10/32"
expect "the gateway rule is the installation's" \
  "$qt"' | '"$np"'.egress[2].to[0].namespaceSelector.matchLabels["kubernetes.io/metadata.name"]' "llm-gateway"
expect "the last rule reaches the profile's own proxy on 3128 only" \
  "$st"' | '"$np"'.egress[-1] | (.to[0].podSelector.matchLabels | to_entries | map(.key + "=" + .value) | join(",")) + " " + (.ports[0].port | tostring)' \
  "app.kubernetes.io/name=releve,app.kubernetes.io/instance=releve,app.kubernetes.io/component=proxy,releve.aimd54.github.io/profile=opus-claude 3128"
expect "no session rule opens a CIDR beyond the installation's forge" \
  "$st"' | ['"$np"'.egress[].to[] | select(.ipBlock)] | length' "1"
wp='select(.kind == "SandboxWarmPool")'
expect "one warm pool per profile, on its template, recreating stale pods" \
  "[$wp | .metadata.name + \"=\" + .spec.sandboxTemplateRef.name + \"/\" + .spec.updateStrategy.type] | join(\",\")" \
  "opus-claude=opus-claude/Recreate,probe=probe/Recreate,qwen-opencode=qwen-opencode/Recreate"
expect "warm pods: one by default, none when the profile asks" \
  "[$wp | .metadata.name + \"=\" + (.spec.replicas | tostring)] | join(\",\")" \
  "opus-claude=1,probe=1,qwen-opencode=0"
# An opencode profile in the terminal: its interface differs from the web
# profile's render, and nothing else does.
if render --set-json 'profiles.qwen-opencode.interface="terminal"' > "$out/terminal.yaml" 2> "$out/terminal.err"; then
  sed 's/opencode-web/terminal/' "$out/all.yaml" > "$out/terminal-want.yaml"
  got=$(yq ea "$qt"' | [.metadata.annotations["releve.aimd54.github.io/interface"], .spec.podTemplate.metadata.annotations["releve.aimd54.github.io/interface"], ('"$sess"' | .env[] | select(.name == "RELEVE_INTERFACE") | .value)] | join(",")' "$out/terminal.yaml")
  if [ "$got" = "terminal,terminal,terminal" ] && diff "$out/terminal-want.yaml" "$out/terminal.yaml" > "$out/terminal.diff"; then
    echo "ok   opencode in the terminal renders the web profile's objects with its own interface"
  else
    echo "FAIL opencode in the terminal: interface $got, and a diff from the web profile's objects:"
    sed 's/^/  /' "$out/terminal.diff"
    fails=$((fails + 1))
  fi
else
  echo "FAIL opencode in the terminal does not render:"
  sed 's/^/  /' "$out/terminal.err"
  fails=$((fails + 1))
fi
expect "a session pod declares no port and no probe" \
  "[select(.kind == \"SandboxTemplate\") | $pod.containers[] | select(has(\"ports\") or has(\"readinessProbe\") or has(\"livenessProbe\") or has(\"startupProbe\"))] | length" "0"
refuse "a profile with no image for its agent" "profile opus-claude: no session image" \
  'images.session={"claudeCode":""}'
refuse "a CA ConfigMap without a key" "caConfigMap" 'forge.caConfigMap={"name":"forge-ca"}'

# GitHub App mode: the gate gets the app's variables and the key file,
# and neither a token file nor a forge user.
gate_env() { yq ea "$st | $gate"' | .env[] | select(.name == "'"$1"'") | .value' "$2"; }
render --set-string forge.githubApp.appId=7 --set-string forge.githubApp.installationId=42 > "$out/app.yaml"
[ "$(gate_env GATE_GITHUB_APP_ID "$out/app.yaml")" = 7 ] || { echo "FAIL app mode: GATE_GITHUB_APP_ID"; fails=$((fails + 1)); }
[ "$(gate_env GATE_GITHUB_INSTALLATION_ID "$out/app.yaml")" = 42 ] || { echo "FAIL app mode: GATE_GITHUB_INSTALLATION_ID"; fails=$((fails + 1)); }
[ "$(gate_env GATE_GITHUB_APP_KEY_FILE "$out/app.yaml")" = /etc/releve-gate/credential/credential ] || { echo "FAIL app mode: key file"; fails=$((fails + 1)); }
[ -z "$(gate_env GATE_GITHUB_API_URL "$out/app.yaml")" ] || { echo "FAIL app mode renders GATE_GITHUB_API_URL unset"; fails=$((fails + 1)); }
[ -z "$(gate_env GATE_TOKEN_FILE "$out/app.yaml")" ] || { echo "FAIL app mode renders GATE_TOKEN_FILE"; fails=$((fails + 1)); }
[ -z "$(gate_env GATE_FORGE_USER "$out/app.yaml")" ] || { echo "FAIL app mode renders GATE_FORGE_USER"; fails=$((fails + 1)); }
render --set-string forge.githubApp.appId=7 --set-string forge.githubApp.installationId=42 \
  --set forge.githubApp.apiUrl=https://api.ghe.internal > "$out/app-url.yaml"
[ "$(gate_env GATE_GITHUB_API_URL "$out/app-url.yaml")" = https://api.ghe.internal ] || { echo "FAIL app mode: GATE_GITHUB_API_URL"; fails=$((fails + 1)); }
[ "$(gate_env GATE_TOKEN_FILE "$out/all.yaml")" = /etc/releve-gate/credential/credential ] || { echo "FAIL token mode: GATE_TOKEN_FILE"; fails=$((fails + 1)); }
[ -z "$(gate_env GATE_GITHUB_APP_ID "$out/all.yaml")" ] || { echo "FAIL token mode renders GATE_GITHUB_APP_ID"; fails=$((fails + 1)); }
render --set forge.githubApp.appId=7 --set forge.githubApp.installationId=42 > "$out/app-int.yaml"
[ "$(gate_env GATE_GITHUB_INSTALLATION_ID "$out/app-int.yaml")" = 42 ] || { echo "FAIL app mode: numeric --set values"; fails=$((fails + 1)); }
yq '.forge.githubApp = {"appId": 12345678, "installationId": 98765432}' "$values" > "$out/app-values.yaml"
helm template releve "$chart" --namespace "$namespace" -f "$out/app-values.yaml" > "$out/app-file.yaml"
got=$(gate_env GATE_GITHUB_APP_ID "$out/app-file.yaml"),$(gate_env GATE_GITHUB_INSTALLATION_ID "$out/app-file.yaml")
[ "$got" = 12345678,98765432 ] || { echo "FAIL app mode: unquoted ids from a values file render as $got"; fails=$((fails + 1)); }
# An app needs both ids, as decimal numbers, and an https API URL.
refuse "an app id without an installation" "installationId" 'forge.githubApp={"appId":"7"}'
refuse "an app id that is not a number" "appId" 'forge.githubApp={"appId":"x","installationId":"1"}'
refuse "an app API URL that is not https" "apiUrl" 'forge.githubApp={"appId":"7","installationId":"1","apiUrl":"http://api.internal"}'
refuse "a negative app id" "appId" 'forge.githubApp={"appId":-5,"installationId":1}'
refuse "an app API URL with credentials" "apiUrl" 'forge.githubApp={"appId":"7","installationId":"1","apiUrl":"https://u:p@api.internal"}'
refuse "an app API URL with a query" "apiUrl" 'forge.githubApp={"appId":"7","installationId":"1","apiUrl":"https://api.internal/v3?x=1"}'
refuse "an app API URL with a space in its path" "apiUrl" 'forge.githubApp={"appId":"7","installationId":"1","apiUrl":"https://api.internal/a b"}'
refuse "an app with state and memory under different owners" "one owner" \
  'forge.githubApp={"appId":"7","installationId":"1"}' 'memory.repository="other/memories"'

# Image pull secrets: on every session pod and every proxy pod, and no
# field at all when the list is empty.
session_pods='select(.kind == "SandboxTemplate") | .spec.podTemplate.spec'
proxy_pods='select(.kind == "Deployment") | .spec.template.spec'
pull_names='(.imagePullSecrets // [] | map(.name) | join("+"))'
expect "every session pod names the image pull secrets" \
  "[$session_pods | $pull_names] | join(\",\")" \
  "registry-credential+registry-mirror,registry-credential+registry-mirror,registry-credential+registry-mirror"
expect "every proxy pod names the image pull secrets" \
  "[$proxy_pods | $pull_names] | join(\",\")" \
  "registry-credential+registry-mirror,registry-credential+registry-mirror,registry-credential+registry-mirror"
render --set-json 'imagePullSecrets=[]' > "$out/no-pull-secrets.yaml"
for kind in session proxy; do
  pods=${kind}_pods
  pods=${!pods}
  got=$(yq ea "[$pods | has(\"imagePullSecrets\")] | join(\",\")" "$out/no-pull-secrets.yaml")
  if [ "$got" = "false,false,false" ]; then
    echo "ok   $kind pods have no imagePullSecrets field when the list is empty"
  else
    echo "FAIL $kind pods, imagePullSecrets with an empty list: want false,false,false, got $got"
    fails=$((fails + 1))
  fi
done
refuse "an image pull secret given as a bare name" "at '/imagePullSecrets/0'" \
  'imagePullSecrets=["registry-credential"]'
refuse "an image pull secret whose name is not a Secret's" "at '/imagePullSecrets/0/name'" \
  'imagePullSecrets=[{"name":"Registry_Credential"}]'

# RBAC and the namespace (Task 5).
role='select(.kind == "Role" and .metadata.name == "releve-session-user")'
expect "session users create, read and delete claims" \
  "$role"' | .rules[] | select((.resources | join(",")) == "sandboxclaims") | .apiGroups[0] + " " + (.verbs | join(","))' \
  "extensions.agents.x-k8s.io create,get,list,delete"
expect "session users read pods" \
  "$role"' | .rules[] | select((.resources | join(",")) == "pods") | .verbs | join(",")' "get,list"
expect "session users exec and port-forward" \
  "$role"' | .rules[] | select((.resources | join(",")) == "pods/exec,pods/portforward") | .verbs | join(",")' "create"
expect "the Role has exactly these three rules" "$role"' | .rules | length' "3"
expect "the Role grants nothing on Secrets, templates or pools" \
  "$role"' | .metadata.name + " " + ([.rules[].resources[] | select(test("secret|template|warmpool"))] | length | tostring)' "releve-session-user 0"
expect "the Role is bound to the configured subjects" \
  'select(.kind == "RoleBinding" and .metadata.name == "releve-session-user") | .roleRef.name + " " + .subjects[0].kind + "/" + .subjects[0].name' \
  "releve-session-user Group/releve-users"
expect "the namespace denies by default, both ways" \
  'select(.kind == "NetworkPolicy" and .metadata.name == "releve-default-deny") | ((.spec.podSelector | length) | tostring) + " " + (.spec.policyTypes | join(",")) + " " + (((.spec.ingress // []) + (.spec.egress // []) | length) | tostring)' \
  "0 Ingress,Egress 0"

# Pausing: off by default, and never without its admission policy.
policies='[select(.kind == "ValidatingAdmissionPolicy" or .kind == "ValidatingAdmissionPolicyBinding")] | length'
sandbox_rule="$role"' | .rules[] | select((.resources | join(",")) == "sandboxes") | .apiGroups[0] + " " + (.verbs | join(","))'
expect "no admission policy by default" "$policies" "0"
expect "no right on sandboxes by default" "$sandbox_rule" ""
refuse "pausing without its admission policy" "pause.enabled needs pause.policy" 'pause.enabled=true'
refuse "a pause value that is not a boolean" "at '/pause/policy'" 'pause.policy="yes"'

render --set pause.policy=true > "$out/policy.yaml"
expect "the policy alone comes with its binding" "$policies" "2" "$out/policy.yaml"
expect "the policy alone grants nothing" "$role"' | .rules | length' "3" "$out/policy.yaml"
expect "the policy fails closed" \
  'select(.kind == "ValidatingAdmissionPolicy") | .metadata.name + " " + .spec.failurePolicy' \
  "releve-pause-$namespace Fail" "$out/policy.yaml"
expect "the binding denies, in the release's namespace" \
  'select(.kind == "ValidatingAdmissionPolicyBinding") | .spec.policyName + " " + (.spec.validationActions | join(",")) + " " + .spec.matchResources.namespaceSelector.matchLabels["kubernetes.io/metadata.name"]' \
  "releve-pause-$namespace Deny $namespace" "$out/policy.yaml"

render --set pause.policy=true --set pause.enabled=true > "$out/pause.yaml"
expect "the Role and its binding name the namespace the policy covers" \
  'select(.kind == "Role" or .kind == "RoleBinding") | .metadata.namespace' \
  "$namespace"$'\n---\n'"$namespace" "$out/pause.yaml"
kubeconform -strict -summary -kubernetes-version "$k8s_version" \
  -skip SandboxTemplate,SandboxWarmPool "$out/pause.yaml"
expect "with both, session users read and patch sandboxes" "$sandbox_rule" \
  "agents.x-k8s.io get,patch" "$out/pause.yaml"
expect "with both, the Role has one more rule" "$role"' | .rules | length' "4" "$out/pause.yaml"

if [ "$fails" -ne 0 ]; then
  echo "$fails check(s) failed"
  exit 1
fi
echo "all chart checks passed"
