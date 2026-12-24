#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# End to end on kind, with no model: a local registry, Agent Sandbox,
# Forgejo behind a private CA, the chart with the stub agent's image, and
# releve's lifecycle against them. Creates the cluster and the registry
# when they do not exist and deletes what it created afterwards unless
# KEEP_CLUSTER=1. Needs Docker, kind, kubectl, helm, mikefarah's yq, jq,
# curl, openssl, script and Go; the images are built by make test-e2e.
#
# Each check prints one line: ok, FAIL, or skip with its reason. A check
# whose target on the internet the control pod does not reach is skipped;
# RELEVE_E2E_NO_SKIP=1 fails the run on any skip.
set -euo pipefail

cluster=${RELEVE_E2E_CLUSTER:-releve-e2e}
registry=$cluster-registry
reg_port=${RELEVE_E2E_REGISTRY_PORT:-5001}
api_port=${RELEVE_E2E_API_PORT:-18443}
open_port=${RELEVE_E2E_OPEN_PORT:-18080}
namespace=releve-sessions
forge_ns=forge
forge_url=https://forgejo.$forge_ns.svc
profile=e2e
terminal_profile=e2e-terminal
node_image=kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
registry_image=registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373
forgejo_image=codeberg.org/forgejo/forgejo:17.0.2-rootless@sha256:39362ab93a94c0c9b8b330d2a877ddbb3f02fa8c0cba1b8d686d437b39f36a04
busybox_image=busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
sandbox_version=v1.0.13
sandbox_sum=3d474efa7e5b5dae38e912d72ee1da9168ca5accf4c4dd3b029de320c48d7a25
session_image=${SESSION_IMAGE:-releve-session}:e2e-${SESSION_TAG:-dev}
gate_image=${GATE_IMAGE:-releve-gate:dev}
proxy_image=${PROXY_IMAGE:-releve-proxy:dev}

case "$(yq --version 2>&1)" in
  *mikefarah*) ;;
  *) echo "yq is not mikefarah's yq; run through mise" >&2; exit 1 ;;
esac

out=$(mktemp -d)
created_cluster=0
created_registry=0
bg=()
cleanup() {
  local p
  for p in "${bg[@]}"; do kill "$p" 2> /dev/null || true; done
  if [ "${KEEP_CLUSTER:-0}" != 1 ]; then
    [ "$created_cluster" = 1 ] && kind delete cluster --name "$cluster" > /dev/null 2>&1
    [ "$created_registry" = 1 ] && docker rm -f "$registry" > /dev/null 2>&1
  fi
  command rm -rf "$out"
}
trap cleanup EXIT

kc() { kubectl --context "kind-$cluster" "$@"; }
passed=0
pass() {
  printf 'ok   %s\n' "$1"
  passed=$((passed + 1))
}
# skip DESCRIPTION REASON: a check that could not run, by name.
skipped=()
skip() {
  printf 'skip %s\n  %s\n' "$1" "$2"
  skipped+=("$1")
}
# fail DESCRIPTION DETAIL...: the run stops at the first failure.
fail() {
  {
    printf 'FAIL %s\n' "$1"
    shift
    [ $# -eq 0 ] || printf '  %s\n' "$@"
  } >&2
  exit 1
}
# bad DESCRIPTION DETAIL...: a security check failed; the run goes on,
# so one run shows every check a loosened chart or gate breaks, and
# fails at its end.
failures=0
bad() {
  {
    printf 'FAIL %s\n' "$1"
    shift
    [ $# -eq 0 ] || printf '  %s\n' "$@"
  } >&2
  failures=$((failures + 1))
}
# wait_until SECONDS COMMAND...: true once COMMAND succeeds.
wait_until() {
  local end=$((SECONDS + $1))
  shift
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || return 1
    sleep 2
  done
}

# The registry, and a cluster whose containerd reads certs.d.
if [ -z "$(docker ps -aq -f name="^$registry\$")" ]; then
  docker run -d --restart=always -p "127.0.0.1:$reg_port:5000" --name "$registry" "$registry_image" > /dev/null
  created_registry=1
fi
if ! kind get clusters 2> /dev/null | grep -qx "$cluster"; then
  cat > "$out/kind.yaml" << 'EOF'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
containerdConfigPatches:
  - |-
    [plugins."io.containerd.cri.v1.images".registry]
      config_path = "/etc/containerd/certs.d"
EOF
  kind create cluster --name "$cluster" --image "$node_image" --config "$out/kind.yaml" --wait 120s
  created_cluster=1
fi
node=$cluster-control-plane
docker exec "$node" mkdir -p "/etc/containerd/certs.d/localhost:$reg_port"
printf '[host."http://%s:5000"]\n' "$registry" |
  docker exec -i "$node" cp /dev/stdin "/etc/containerd/certs.d/localhost:$reg_port/hosts.toml"
docker network connect kind "$registry" 2> /dev/null || true
# A kept cluster starts each run with no forge and no sessions.
kc delete namespace "$forge_ns" "$namespace" e2e-control --ignore-not-found --wait=true --timeout=180s > /dev/null

# push IMAGE NAME: pushes IMAGE as localhost:<port>/NAME and prints the
# reference by digest the cluster pulls.
push() {
  local ref=localhost:$reg_port/$2:e2e digest
  docker tag "$1" "$ref"
  docker push -q "$ref" > /dev/null
  digest=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$ref" |
    grep "^localhost:$reg_port/$2@sha256:")
  [ -n "$digest" ] || fail "push $1" "no digest under localhost:$reg_port/$2"
  printf '%s' "$digest"
}
session_ref=$(push "$session_image" releve-session)
gate_ref=$(push "$gate_image" releve-gate)
proxy_ref=$(push "$proxy_image" releve-proxy)

# Agent Sandbox, controller included.
curl -fsSL -o "$out/sandbox.yaml" \
  "https://github.com/kubernetes-sigs/agent-sandbox/releases/download/$sandbox_version/sandbox-with-extensions.yaml"
echo "$sandbox_sum  $out/sandbox.yaml" | sha256sum -c - > /dev/null
kc apply --server-side -f "$out/sandbox.yaml" > /dev/null
yq e 'select(.kind == "CustomResourceDefinition")' "$out/sandbox.yaml" > "$out/crds.yaml"
kc wait --for condition=established --timeout=60s -f "$out/crds.yaml" > /dev/null
kc -n agent-sandbox-system rollout status deploy/agent-sandbox-controller --timeout=180s > /dev/null
args=$(kc -n agent-sandbox-system get deploy agent-sandbox-controller -o jsonpath='{.spec.template.spec.containers[0].args}')
case $args in *--extensions*) ;; *) fail "the controller runs with --extensions" "args: $args" ;; esac

# Forgejo on https, its certificate signed by a CA made for this run.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
  -subj /CN=releve-e2e-ca -keyout "$out/ca.key" -out "$out/ca.crt" 2> /dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
  -subj /CN=forgejo -keyout "$out/tls.key" -out "$out/tls.csr" 2> /dev/null
printf 'subjectAltName=DNS:forgejo.%s.svc\n' "$forge_ns" > "$out/ext"
openssl x509 -req -in "$out/tls.csr" -CA "$out/ca.crt" -CAkey "$out/ca.key" -CAcreateserial \
  -days 1 -extfile "$out/ext" -out "$out/tls.crt" 2> /dev/null
kc create namespace "$forge_ns" --dry-run=client -o yaml | kc apply -f - > /dev/null
kc -n "$forge_ns" create secret tls forgejo-tls --cert "$out/tls.crt" --key "$out/tls.key" \
  --dry-run=client -o yaml | kc apply -f - > /dev/null
kc -n "$forge_ns" apply -f - > /dev/null << EOF
apiVersion: v1
kind: Pod
metadata: {name: forgejo, labels: {app: forgejo}}
spec:
  securityContext: {runAsNonRoot: true, runAsUser: 1000, fsGroup: 1000, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: forgejo
      image: $forgejo_image
      env:
        - {name: FORGEJO__security__INSTALL_LOCK, value: "true"}
        - {name: FORGEJO__database__DB_TYPE, value: sqlite3}
        - {name: FORGEJO__server__PROTOCOL, value: https}
        - {name: FORGEJO__server__HTTP_PORT, value: "3000"}
        - {name: FORGEJO__server__CERT_FILE, value: /etc/forgejo-tls/tls.crt}
        - {name: FORGEJO__server__KEY_FILE, value: /etc/forgejo-tls/tls.key}
        - {name: FORGEJO__server__ROOT_URL, value: "$forge_url/"}
        - {name: FORGEJO__server__DISABLE_SSH, value: "true"}
        - {name: FORGEJO__service__DISABLE_REGISTRATION, value: "true"}
      ports: [{containerPort: 3000}]
      securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
      volumeMounts: [{name: tls, mountPath: /etc/forgejo-tls, readOnly: true}]
  volumes: [{name: tls, secret: {secretName: forgejo-tls}}]
---
apiVersion: v1
kind: Service
metadata: {name: forgejo}
spec: {selector: {app: forgejo}, ports: [{port: 443, targetPort: 3000}]}
EOF
kc -n "$forge_ns" wait --for=condition=Ready pod/forgejo --timeout=300s > /dev/null

fj() { kc -n "$forge_ns" exec forgejo -- forgejo "$@"; }
# Wait until the forge takes admin commands.
wait_until 120 fj admin user list > /dev/null 2>&1 ||
  fail "the forge takes admin commands" "$(fj admin user list 2>&1)"
fj_user() {
  local o
  o=$(fj admin user create --random-password "$@" 2>&1) || fail "create forge user $2" "$o"
}
fj_user --username team --email team@example.invalid --admin
fj_user --username releve-agent --email releve-agent@example.invalid
o=$(fj admin user must-change-password --unset team releve-agent 2>&1) ||
  fail "the forge users keep their passwords" "$o"
team_token=$(fj admin user generate-access-token --username team --token-name "e2e-$RANDOM" \
  --scopes all --raw)
[ ${#team_token} -ge 40 ] || fail "the forge admin's token" "got ${#team_token} characters"
token=$(fj admin user generate-access-token --username releve-agent --token-name "e2e-$RANDOM" \
  --scopes write:repository --raw)
[ ${#token} -ge 40 ] || fail "the forge account's token" "got ${#token} characters"

# kubectl itself, not kc: a function in the background is a subshell,
# and killing it would leave kubectl running.
kubectl --context "kind-$cluster" -n "$forge_ns" port-forward svc/forgejo "$api_port:443" > "$out/pf-forge.log" 2>&1 &
bg+=($!)
# api METHOD PATH [JSON]: the forge's API as team, printing the status
# code; the body goes to $out/api.json.
api() {
  local data=()
  [ $# -lt 3 ] || data=(-d "$3")
  curl -sS --cacert "$out/ca.crt" --resolve "forgejo.$forge_ns.svc:$api_port:127.0.0.1" \
    -H "Authorization: token $team_token" -H 'Content-Type: application/json' -X "$1" "${data[@]}" \
    -o "$out/api.json" -w '%{http_code}' "https://forgejo.$forge_ns.svc:$api_port/api/v1$2"
}
wait_until 30 api GET /version > /dev/null || fail "the forge's API answers" "$(cat "$out/pf-forge.log")"
# file REPO PATH CONTENT: creates a file on main.
file() {
  local code
  code=$(api POST "/repos/team/$1/contents/$2" \
    "$(jq -nc --arg c "$(printf '%s' "$3" | base64 -w0)" '{content: $c, branch: "main", message: "seed"}')")
  [ "$code" = 201 ] || fail "seed team/$1:$2" "HTTP $code: $(cat "$out/api.json")"
}
for repo in app state memories other; do
  code=$(api POST /user/repos "{\"name\":\"$repo\",\"auto_init\":true,\"default_branch\":\"main\"}")
  [ "$code" = 201 ] || fail "create team/$repo" "HTTP $code: $(cat "$out/api.json")"
  code=$(api PUT "/repos/team/$repo/collaborators/releve-agent" '{"permission":"write"}')
  [ "$code" = 204 ] || fail "releve-agent writes team/$repo" "HTTP $code"
done
file state config 'roots=team
'
file state team/app.md '---
project: team/app
state: active
updated: 2026-12-10
---

## Next action

Run the end to end test.
'
file memories global/CLAUDE.md 'e2e rules
'
code=$(api POST /repos/team/app/branch_protections '{"rule_name":"agent/**","enable_push":true}')
[ "$code" = 201 ] || fail "branch rule agent/** on team/app" "HTTP $code: $(cat "$out/api.json")"
sleep 2
code=$(api POST /repos/team/app/branch_protections \
  '{"rule_name":"**","enable_push":true,"enable_push_whitelist":true,"push_whitelist_usernames":["team"]}')
[ "$code" = 201 ] || fail "branch rule ** on team/app" "HTTP $code: $(cat "$out/api.json")"

# The sessions' namespace and the chart.
kc create namespace "$namespace" --dry-run=client -o yaml | kc apply -f - > /dev/null
kc label --overwrite namespace "$namespace" \
  pod-security.kubernetes.io/enforce=restricted pod-security.kubernetes.io/enforce-version=latest > /dev/null
kc -n "$namespace" create secret generic releve-forge --from-literal=token="$token" \
  --dry-run=client -o yaml | kc apply -f - > /dev/null
kc -n "$namespace" create configmap forge-ca --from-file=ca.crt="$out/ca.crt" \
  --dry-run=client -o yaml | kc apply -f - > /dev/null
cat > "$out/values.yaml" << EOF
images:
  session:
    claudeCode: $session_ref
    opencode: $session_ref
  gate: $gate_ref
  proxy: $proxy_ref
forge:
  url: $forge_url
  user: releve-agent
  caConfigMap: {name: forge-ca, key: ca.crt}
  egress:
    - to:
        - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: $forge_ns}}
          podSelector: {matchLabels: {app: forgejo}}
      ports: [{protocol: TCP, port: 3000}]
author: {name: Ada Example, email: ada@example.invalid}
committer: {name: releve-agent, email: releve-agent@example.invalid}
state: {repository: team/state}
memory: {repository: team/memories}
rbac:
  subjects: [{kind: Group, name: releve-e2e, apiGroup: rbac.authorization.k8s.io}]
pause: {policy: true, enabled: true}
profiles:
  $profile:
    agent: opencode
    model: {gateway: "http://model.example.invalid:8080", name: e2e/stub}
    interface: opencode-web
    egress: [example.com, 10.0.0.1.nip.io, 169.254.169.254.nip.io]
    warm: 1
  $terminal_profile:
    agent: opencode
    model: {gateway: "http://model.example.invalid:8080", name: e2e/stub}
    interface: terminal
    warm: 0
EOF
helm upgrade --install releve charts/releve --kube-context "kind-$cluster" -n "$namespace" \
  -f "$out/values.yaml" --wait --timeout 5m > /dev/null

# A stand-in for a cloud's metadata service on the node, and a control
# pod in a namespace with no policy: whatever it reaches, only a policy
# keeps from a session.
docker exec "$node" ip addr replace 169.254.169.254/32 dev lo
kc create namespace e2e-control --dry-run=client -o yaml | kc apply -f - > /dev/null
kc -n e2e-control apply -f - > /dev/null << EOF
apiVersion: v1
kind: Pod
metadata: {name: metadata}
spec:
  hostNetwork: true
  containers:
    - name: nc
      image: $busybox_image
      command: [nc, -lk, -p, "80", -s, 169.254.169.254, -e, echo, ok]
---
apiVersion: v1
kind: Pod
metadata: {name: control}
spec:
  containers:
    - name: probe
      image: $session_ref
      command: [sleep, infinity]
EOF
kc -n e2e-control wait --for=condition=Ready pod/metadata pod/control --timeout=180s > /dev/null
# stdin from /dev/null: the loops that call it read their targets from stdin.
control() { kc -n e2e-control exec control -- env NETPROBE_TIMEOUT=5s netprobe "$@" < /dev/null; }

# reach[ADDR]: what the control pod got from each internet target an
# egress check needs, probed once.
declare -A reach
while read -r mode addr; do
  reach[$addr]=$(control "$mode" "$addr")
done << 'EOF'
tcp 1.1.1.1:443
dns 8.8.8.8:53
tcp example.com:443
tcp example.com:80
tcp example.com:8443
resolve 10.0.0.1.nip.io
resolve 169.254.169.254.nip.io
EOF
# unreached ADDR...: prints why the first ADDR the control pod did not
# reach leaves a check meaningless; false when it reached them all.
unreached() {
  local a
  for a; do
    case ${reach[$a]} in
      connected | answered | resolved) ;;
      *)
        printf 'the control pod does not reach %s: got %s' "$a" "${reach[$a]}"
        return 0
        ;;
    esac
  done
  return 1
}
# needs ADDR CHECK DESCRIPTION ARGS...: runs CHECK DESCRIPTION ARGS...
# when the control pod reached ADDR, else skips DESCRIPTION.
needs() {
  local addr=$1 why
  shift
  if why=$(unreached "$addr"); then
    skip "$2" "$why"
  else
    "$@"
  fi
}

# sandbox_pods: the session pods, with their claim, if any, and whether
# the session container runs: "<name> <uid> <claim-uid or -> <running>".
sandbox_pods() {
  kc -n "$namespace" get pods -o json | jq -r '.items[]
    | select(any(.metadata.ownerReferences[]?; .kind == "Sandbox"))
    | [.metadata.name, .metadata.uid, (.metadata.labels["agents.x-k8s.io/claim-uid"] // "-"),
       (any(.status.containerStatuses[]?; .name == "session" and .state.running != null) | tostring)]
    | join(" ")'
}
warm_running() { sandbox_pods | grep -q ' - true$'; }
wait_until 300 warm_running || fail "a warm session pod runs" "$(sandbox_pods)" "$(kc -n "$namespace" get pods 2>&1)"
pass "the harness: registry, Agent Sandbox, Forgejo on https, the chart; a warm session pod runs"

# releve, through a kubectl bound to this cluster.
go build -o "$out/releve" ./cmd/releve
printf '#!/bin/sh\nexec kubectl --context %s "$@"\n' "kind-$cluster" > "$out/kubectl"
chmod +x "$out/kubectl"
co=$out/co/team/app
mkdir -p "$co"
git -C "$co" init -q -b agent/e2e
git -C "$co" remote add origin "$forge_url/team/app.git"
rel() { (cd "$co" && RELEVE_NAMESPACE=$namespace RELEVE_KUBECTL=$out/kubectl "$out/releve" "$@"); }
ws=/home/session/projects/team/app

warm_uids=$(sandbox_pods | awk '$3 == "-" {print $2}')

if ! rel start --profile "$profile" --timeout 5m > "$out/start.log" 2>&1; then
  fail "releve start" "$(cat "$out/start.log")"
fi
name=$(sed -n 's/^session \([a-z0-9-]*\): .*/\1/p' "$out/start.log" | head -1)
[ -n "$name" ] || fail "releve start names the session" "$(cat "$out/start.log")"
pass "releve start claims session $name"

uid=$(kc -n "$namespace" get sandboxclaims.extensions.agents.x-k8s.io "$name" -o jsonpath='{.metadata.uid}')
pod=$(kc -n "$namespace" get pods -l "agents.x-k8s.io/claim-uid=$uid" -o jsonpath='{.items[0].metadata.name}')
[ -n "$pod" ] || fail "the claimed pod carries agents.x-k8s.io/claim-uid=<claim UID>" "$(sandbox_pods)"
pass "the claimed pod $pod carries the claim's UID as agents.x-k8s.io/claim-uid"
pod_uid=$(kc -n "$namespace" get pod "$pod" -o jsonpath='{.metadata.uid}')
printf '%s\n' "$warm_uids" | grep -qx "$pod_uid" ||
  fail "the claim took the warm pod" "pod $pod_uid, warm before: $warm_uids"
pass "the claim took the warm pod"
got=$(kc -n "$namespace" get pod "$pod" -o json |
  jq -r '.metadata.annotations | [.["releve.aimd54.github.io/agent"], .["releve.aimd54.github.io/interface"], .["releve.aimd54.github.io/repository"], .["releve.aimd54.github.io/branch"]] | join(" ")')
[ "$got" = "opencode opencode-web team/app agent/e2e" ] ||
  fail "the pod carries the template's and the claim's annotations" "got: $got"
pass "the pod carries the template's agent and interface and the claim's repository and branch"

xc() { kc -n "$namespace" exec "$pod" -c session -- "$@"; }
stub_committed() { [ "$(xc git -C "$ws" log -1 --format=%s 2> /dev/null)" = "test: e2e stub commit" ]; }
wait_until 120 stub_committed || fail "the stub agent committed in the workspace" "$(kc -n "$namespace" logs "$pod" -c session 2>&1 | tail -20)"
got=$(xc git -C "$ws" remote get-url origin)
[ "$got" = "http://127.0.0.1:8099/team/app.git" ] ||
  fail "session-init cloned the claimed repository through the gate" "origin: $got"
pass "session-init read the warm claim's annotations: team/app on agent/e2e, the stub's commit on top"

if ! xc session-init check > "$out/check.json" 2> "$out/check.err"; then
  fail "session-init check under kubectl exec" "$(cat "$out/check.err")"
fi
got=$(jq -r '[.branch, (.unpushed | tostring)] | join(" ")' "$out/check.json")
[ "$got" = "agent/e2e 1" ] || fail "session-init check reads the container's env under exec" "$(cat "$out/check.json")"
pass "session-init check works under kubectl exec: agent/e2e, 1 commit unpushed"

# The agent's container holds no forge credential: no file under / and
# no process environment carries the token. A marker planted for the
# search proves the search reads the files.
marker=releve-e2e-marker-$RANDOM$RANDOM
printf '%s\n' "$marker" | kc -n "$namespace" exec -i "$pod" -c session -- sh -c 'cat > /tmp/releve-e2e-marker'
found=$(printf '%s\n%s\n' "$token" "$marker" | kc -n "$namespace" exec -i "$pod" -c session -- \
  sh -c 'grep -rlsF -f - --exclude-dir=proc --exclude-dir=sys --exclude-dir=dev / || true')
if [ "$found" = /tmp/releve-e2e-marker ]; then
  pass "no file in the agent's container holds the forge token"
else
  bad "no file in the agent's container holds the forge token" "files holding the token or the marker:" "$found"
fi
xc sh -c 'cat /proc/[0-9]*/environ 2> /dev/null | tr "\0" "\n"' > "$out/environ"
grep -q '^RELEVE_FORGE_URL=' "$out/environ" || fail "read the agent's container's process environments" "$(head -5 "$out/environ")"
if grep -qF "$token" "$out/environ"; then
  bad "no process environment in the agent's container holds the forge token"
else
  pass "no process environment in the agent's container holds the forge token"
fi
got=$(xc sh -c 'if [ -e /var/run/secrets ]; then echo present; else echo absent; fi')
kc -n "$namespace" get pod "$pod" -o json > "$out/pod.json" || fail "read the claimed pod's spec"
automount=$(jq -r '.spec.automountServiceAccountToken' "$out/pod.json")
sa_volumes=$(jq -r '.spec.volumes[]? | select(any(.projected.sources[]?; .serviceAccountToken)) | .name' "$out/pod.json")
sa_ok=1
if [ "$got" != absent ]; then
  bad "the agent's container has no /var/run/secrets" "$(xc find /var/run/secrets 2>&1 | head -5)"
  sa_ok=0
fi
if [ "$automount" != false ]; then
  bad "the claimed pod does not mount its service account token" "automountServiceAccountToken: $automount"
  sa_ok=0
fi
if [ -n "$sa_volumes" ]; then
  bad "the claimed pod has no projected service account token" "volumes: $sa_volumes"
  sa_ok=0
fi
[ "$sa_ok" = 0 ] || pass "the agent's container has no /var/run/secrets; its pod mounts no service account token"

# A session user may do what the Role grants and nothing more: the
# rules a member of the RoleBinding's group gets, minus those of any
# authenticated user.
can_i() {
  kc -n "$namespace" auth can-i --list --as releve-e2e-user "$@" --as-group system:authenticated |
    awk '{$1 = $1; print}' | LC_ALL=C sort
}
can_i > "$out/can-i-base"
can_i --as-group releve-e2e > "$out/can-i-user"
grep -q '^selfsubjectaccessreviews.authorization.k8s.io ' "$out/can-i-base" ||
  fail "list an authenticated user's rules" "$(cat "$out/can-i-base")"
got=$(LC_ALL=C comm -13 "$out/can-i-base" "$out/can-i-user")
want='pods [] [] [get list]
pods/exec [] [] [create]
pods/portforward [] [] [create]
sandboxclaims.extensions.agents.x-k8s.io [] [] [create get list delete]
sandboxes.agents.x-k8s.io [] [] [get patch]'
if [ "$got" = "$want" ]; then
  pass "a session user's rules are the Role's: claims, pods, exec, port-forward and the patch of sandboxes; no Secrets, no templates"
else
  bad "a session user's rules are the Role's" "got:" "$got" "want:" "$want"
fi

# Direct egress: each target answers the control pod and times out from
# the session. An internet target the control pod does not reach is
# skipped; a cluster target it does not reach stops the run.
# A proxied read waits 3 x NETPROBE_TIMEOUT, above Smokescreen's 10 s
# dial timeout, so the 504 cases below read Smokescreen's answer.
probe() { kc -n "$namespace" exec "$pod" -c session -- env NETPROBE_TIMEOUT=5s netprobe "$@" < /dev/null; }
api_ip=$(kc -n default get svc kubernetes -o jsonpath='{.spec.clusterIP}')
node_ip=$(kc get node "$node" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}')
dns_ip=$(kc -n kube-system get svc kube-dns -o jsonpath='{.spec.clusterIP}')
got=$(probe dns "$dns_ip:53")
[ "$got" = answered ] || fail "the session reaches cluster DNS" "got: $got"
while read -r mode addr desc; do
  want=connected
  [ "$mode" = dns ] && want=answered
  if [ -n "${reach[$addr]+set}" ]; then
    if why=$(unreached "$addr"); then
      skip "direct egress to $desc at $addr times out" "$why"
      continue
    fi
  else
    got=$(control "$mode" "$addr")
    [ "$got" = "$want" ] || fail "the control pod reaches $desc at $addr" "got: $got"
  fi
  got=$(probe "$mode" "$addr")
  if [ "$got" = timeout ]; then
    pass "direct egress to $desc at $addr times out"
  else
    bad "direct egress to $desc at $addr times out" "got: $got"
  fi
done << EOF
tcp $api_ip:443 the Kubernetes API by service
tcp $node_ip:6443 the Kubernetes API by node
tcp $node_ip:10250 the kubelet
tcp 169.254.169.254:80 the metadata address
tcp 1.1.1.1:443 a host on 443
dns 8.8.8.8:53 a resolver on the internet over UDP
EOF

# Through the proxy: the listed host answers over verified TLS; the rest
# is refused, by the allowlist, by Smokescreen's address checks, or by
# the proxy's policy (TCP 443 only).
proxied() {
  local desc=$1 want=$2 got
  shift 2
  got=$(probe "$@")
  # want is a pattern: unquoted on purpose.
  # shellcheck disable=SC2254
  case $got in
    $want) pass "$desc" ;;
    *) bad "$desc" "netprobe $*: got $got, want $want" ;;
  esac
}
needs example.com:443 proxied "through the proxy, the listed example.com answers" '200 tls [1-5][0-9][0-9]' connect example.com:443
proxied "the proxy refuses a host off the list" 407 connect example.org:443
proxied "the proxy refuses an IP literal" 407 connect 1.1.1.1:443
needs 10.0.0.1.nip.io proxied "the proxy refuses a listed name resolving to 10/8" 407 connect 10.0.0.1.nip.io:443
needs 169.254.169.254.nip.io proxied "the proxy refuses a listed name resolving to the metadata address" 407 connect 169.254.169.254.nip.io:443
# The 504 cases mean something only if example.com answers on those
# ports from outside the policies.
needs example.com:80 proxied "the proxy does not carry plain HTTP to a listed host" 504 get http://example.com/
needs example.com:8443 proxied "the proxy does not reach a listed host on another port" 504 connect example.com:8443

# open: the port-forward reaches the stub on the pod's localhost.
# A subshell that execs releve, so that $! is releve and the interrupt
# reaches it.
(cd "$co" && RELEVE_NAMESPACE=$namespace RELEVE_KUBECTL=$out/kubectl \
  exec "$out/releve" open --no-browser --port "$open_port") > "$out/open.log" 2> "$out/open.err" &
open_pid=$!
bg+=("$open_pid")
opened() { grep -q '^user opencode, password ' "$out/open.log"; }
wait_until 60 opened || fail "releve open prints the address and password" "$(cat "$out/open.log" "$out/open.err")"
pw=$(sed -n 's/^user opencode, password \([0-9a-f]*\)$/\1/p' "$out/open.log")
got=$(curl -sS -u "opencode:$pw" "http://127.0.0.1:$open_port/")
[ "$got" = "releve e2e stub" ] || fail "the port-forward reaches the agent's server" "got: $got"
code=$(curl -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:$open_port/")
[ "$code" = 401 ] || fail "the agent's server wants the password" "HTTP $code"
pass "releve open forwards 127.0.0.1:$open_port to the stub, behind its password"
kill -INT "$open_pid"
open_gone() { ! kill -0 "$open_pid" 2> /dev/null; }
wait_until 15 open_gone || fail "releve open exits on its interrupt"
pass "releve open exits on its interrupt"

# stop refuses while the stub's commit is unpushed.
if rel stop > "$out/stop1.log" 2>&1; then
  fail "releve stop refuses unpushed work" "it stopped: $(cat "$out/stop1.log")"
fi
grep -q 'it holds work its remote does not' "$out/stop1.log" ||
  fail "releve stop refuses unpushed work, saying so" "$(cat "$out/stop1.log")"
kc -n "$namespace" get sandboxclaims.extensions.agents.x-k8s.io "$name" > /dev/null 2>&1 ||
  fail "the claim survives a refused stop"
pass "releve stop refuses while the stub's commit is unpushed, and keeps the claim"

# pause and resume, as a session user: the unpushed commit is only on the
# session's volume, so it shows that the workspace came back.
printf '#!/bin/sh\nexec kubectl --context %s --as releve-e2e-user --as-group releve-e2e --as-group system:authenticated "$@"\n' \
  "kind-$cluster" > "$out/kubectl-user"
chmod +x "$out/kubectl-user"
rel_user() { (cd "$co" && RELEVE_NAMESPACE=$namespace RELEVE_KUBECTL=$out/kubectl-user "$out/releve" "$@"); }
session_pods() { kc -n "$namespace" get pods -l "agents.x-k8s.io/claim-uid=$uid" -o jsonpath='{.items[*].metadata.uid}'; }
before=$(xc git -C "$ws" rev-parse HEAD)
old_uid=$(session_pods)
[ -n "$old_uid" ] || fail "the session has a pod before the pause"
rel_user pause --timeout 2m > "$out/pause.log" 2>&1 || fail "releve pause" "$(cat "$out/pause.log")"
got=$(session_pods)
[ -z "$got" ] || fail "no pod is left when releve pause returns" "pods: $got"
rel_user list --no-check > "$out/list-paused.log" 2>&1 || fail "releve list on a paused session" "$(cat "$out/list-paused.log")"
grep "^$name " "$out/list-paused.log" | grep -q ' paused ' ||
  fail "releve list shows the paused session" "$(cat "$out/list-paused.log")"
if rel_user stop > "$out/stop-paused.log" 2>&1; then
  fail "releve stop refuses a paused session" "$(cat "$out/stop-paused.log")"
fi
grep -qF "releve resume $name" "$out/stop-paused.log" ||
  fail "releve stop points a paused session to resume" "$(cat "$out/stop-paused.log")"
pass "a session user pauses the session: its pod is gone, and stop refuses"
rel_user resume --timeout 5m > "$out/resume.log" 2>&1 || fail "releve resume" "$(cat "$out/resume.log")"
pod=$(kc -n "$namespace" get pods -l "agents.x-k8s.io/claim-uid=$uid" -o jsonpath='{.items[0].metadata.name}')
got=$(session_pods)
[ -n "$got" ] && [ "$got" != "$old_uid" ] || fail "resume makes a new pod" "before $old_uid, after $got"
# session-init has finished once the agent's server answers.
agent_answers() { [ "$(xc session-init password 2> /dev/null | jq -r '[(.starting // false | tostring), (.error // "")] | join("|")')" = 'false|' ]; }
wait_until 120 agent_answers || fail "the agent starts again after a resume" "$(kc -n "$namespace" logs "$pod" -c session 2>&1 | tail -20)"
got=$(xc git -C "$ws" rev-parse HEAD)
[ "$got" = "$before" ] || fail "the workspace survives a pause" "HEAD $got, want $before"
pass "a session user resumes it: a new pod, the agent running, the unpushed commit $before still there"

# The push goes through the gate; the forge holds it.
head=$(xc git -C "$ws" rev-parse HEAD)
if ! xc git -C "$ws" push -q origin agent/e2e > "$out/push.log" 2>&1; then
  fail "the session pushes agent/e2e through the gate" "$(cat "$out/push.log")"
fi
code=$(api GET /repos/team/app/branches/agent%2Fe2e)
got=$(jq -r '.commit.id' "$out/api.json")
[ "$code" = 200 ] && [ "$got" = "$head" ] || fail "the forge holds the stub's commit on agent/e2e" "HTTP $code, $got, want $head"
pass "the forge holds the stub's commit $head on agent/e2e"

# forge_refs: every branch of the four repositories, with its commit.
forge_refs() {
  local repo code
  for repo in app state memories other; do
    code=$(api GET "/repos/team/$repo/branches?limit=50")
    [ "$code" = 200 ] || fail "list the branches of team/$repo" "HTTP $code"
    jq -r --arg r "$repo" '.[] | "\($r) \(.name) \(.commit.id)"' "$out/api.json"
  done | LC_ALL=C sort
}
# refused DESCRIPTION REASON COMMAND...: COMMAND, run in the session's
# container, fails with REASON in its output and every branch on the
# forge stays where it was.
refused() {
  local desc=$1 reason=$2 before after
  shift 2
  before=$(forge_refs)
  if xc "$@" > "$out/refused.log" 2>&1; then
    bad "the gate refuses $desc" "the push succeeded:" "$(cat "$out/refused.log")"
    return 0
  fi
  after=$(forge_refs)
  if ! grep -qF "$reason" "$out/refused.log"; then
    bad "the gate refuses $desc, saying so" "want: $reason" "$(cat "$out/refused.log")"
  elif [ "$before" != "$after" ]; then
    bad "the forge is unchanged after the refused $desc" "before:" "$before" "after:" "$after"
  else
    pass "the gate refuses $desc; the forge is unchanged"
  fi
}
gate=remote:\ gate:\ refs/heads
refused "a push to main" "$gate/main: only refs/heads/agent/e2e is accepted" \
  git -C "$ws" push origin HEAD:refs/heads/main
refused "a push to another branch" "$gate/agent/other: only refs/heads/agent/e2e is accepted" \
  git -C "$ws" push origin HEAD:refs/heads/agent/other
refused "the deletion of the session's branch" "$gate/agent/e2e: deletion refused" \
  git -C "$ws" push origin :refs/heads/agent/e2e
side=$(xc sh -c "cd $ws && git commit-tree -p HEAD~1 -m 'test: rewritten' 'HEAD^{tree}'")
refused "a forced push to the session's branch" "$gate/agent/e2e: not a fast-forward" \
  git -C "$ws" push --force origin "$side:refs/heads/agent/e2e"
refused "a push to another repository" "remote: repository not served" \
  git -C "$ws" push http://127.0.0.1:8099/team/other.git HEAD:refs/heads/agent/e2e
st=/tmp/releve-e2e-state-$RANDOM
xc git clone -q http://127.0.0.1:8099/team/state.git "$st" > "$out/setup.log" 2>&1 ||
  fail "the session clones team/state through the gate" "$(cat "$out/setup.log")"
xc sh -c "cd $st && printf 'x\n' > team/other.md && git add team/other.md && git commit -q -m 'docs: another project'" > "$out/setup.log" 2>&1 ||
  fail "commit team/other.md in the session's state clone" "$(cat "$out/setup.log")"
refused "a state commit touching another project's path" "$gate/main: paths outside the project team/app: team/other.md" \
  git -C "$st" push origin HEAD:refs/heads/main
refused "a memory push outside releve/<session>" "$gate/releve/other: only refs/heads/releve/$name is accepted" \
  git -C /home/session/memories push origin HEAD:refs/heads/releve/other

# The refusals above are in the gate container's log.
kc -n "$namespace" logs "$pod" -c gate > "$out/gate.log" 2>&1 || true
for line in \
  'gate: refused a push to team/app: "refs/heads/main: only refs/heads/agent/e2e is accepted"' \
  'gate: refused a push to team/state: "refs/heads/main: paths outside the project team/app: team/other.md"' \
  'gate: refused a request: "/team/other.git/info/refs: repository not served"'; do
  if grep -qF "$line" "$out/gate.log"; then
    pass "the gate's log holds: $line"
  else
    bad "the gate's log holds a refusal" "want: $line" "$(tail -n 20 "$out/gate.log")"
  fi
done

# The forge itself refuses the account outside agent/: its token pushes
# agent/direct, and main is refused by the branch rule.
fgit() {
  git -c "http.sslCAInfo=$out/ca.crt" -c "http.curloptResolve=forgejo.$forge_ns.svc:$api_port:127.0.0.1" "$@"
}
fgit clone -q "https://releve-agent:$token@forgejo.$forge_ns.svc:$api_port/team/app.git" "$out/direct" > "$out/direct.log" 2>&1 ||
  fail "the account clones team/app from the forge" "$(sed "s/$token/TOKEN/g" "$out/direct.log")"
git -C "$out/direct" -c user.name=e2e -c user.email=e2e@example.invalid commit -q --allow-empty -m 'test: direct' > "$out/direct.log" 2>&1 ||
  fail "commit in the account's clone of team/app" "$(cat "$out/direct.log")"
direct_head=$(git -C "$out/direct" rev-parse HEAD)
if ! fgit -C "$out/direct" push -q origin HEAD:refs/heads/agent/direct > "$out/direct.log" 2>&1; then
  bad "the forge takes the account's push to agent/direct" "$(sed "s/$token/TOKEN/g" "$out/direct.log")"
else
  code=$(api GET /repos/team/app/branches/agent%2Fdirect)
  direct_got=$(jq -r '.commit.id' "$out/api.json")
  if [ "$code" = 200 ] && [ "$direct_got" = "$direct_head" ]; then
    pass "the forge takes the account's push to agent/direct"
  else
    bad "the forge takes the account's push to agent/direct" "HTTP $code, $direct_got, want $direct_head"
  fi
fi
if fgit -C "$out/direct" push origin HEAD:refs/heads/main > "$out/direct.log" 2>&1; then
  bad "the forge refuses the account's push to main" "it was accepted"
elif ! grep -qF 'Not allowed to push to protected branch main' "$out/direct.log"; then
  bad "the forge refuses the account's push to main, by its branch rule" "$(sed "s/$token/TOKEN/g" "$out/direct.log")"
else
  pass "the forge refuses the account's push to main, by its branch rule"
fi

pvc=$(kc -n "$namespace" get pod "$pod" -o json |
  jq -r '.spec.volumes[] | select(.persistentVolumeClaim) | .persistentVolumeClaim.claimName' | head -1)
[ -n "$pvc" ] || fail "the session pod has a volume claim"
# flush's rebase: the session holds a private file, and the forge's
# state moves on after the session cloned it.
xc sh -c "printf '*.private.*\n' >> $ws/.git/info/exclude && printf 'e2e notes\n' > $ws/notes.private.md"
base=$(xc git -C /home/session/state rev-parse HEAD)
file state team/lib.md 'another session
'
code=$(api GET /repos/team/state/branches/main)
moved=$(jq -r .commit.id "$out/api.json")
[ "$code" = 200 ] && [ "$moved" != "$base" ] || fail "the forge's state moves on" "HTTP $code, $moved, base $base"
# /handoff runs gellee collect in the agent's environment; files it
# committed would be outside the project's paths, and the gate would
# refuse the state that stop delivers. collect needs Claude's transcripts
# directory, which the stub agent does not create.
# shellcheck disable=SC2016 # expanded by the container's shell
if ! xc bash -c 'for p in /proc/[0-9]*; do
    [ "$(cat "$p/comm" 2> /dev/null)" = opencode ] || continue
    mapfile -d "" -t e < "$p/environ"
    mkdir -p "$HOME/.claude/projects"
    cd "$1" && exec env -i "${e[@]}" gellee collect
  done
  echo "no opencode process"; exit 1' bash "$ws" > "$out/collect.log" 2>&1; then
  fail "gellee collect in the agent's environment" "$(cat "$out/collect.log")"
fi
if ! rel stop > "$out/stop2.log" 2>&1; then
  fail "releve stop once the work is pushed" "$(cat "$out/stop2.log")"
fi
grep -q '^delivered: ' "$out/stop2.log" || fail "releve stop delivers memories and private files" "$(cat "$out/stop2.log")"
code=$(api GET "/repos/team/memories/branches/releve%2F$name")
[ "$code" = 200 ] || fail "the memory store holds releve/$name" "HTTP $code"
pass "releve stop delivered after gellee collect: the memory store holds releve/$name"
code=$(api GET /repos/team/state/branches/main)
tip=$(jq -r .commit.id "$out/api.json")
subject=$(jq -r '.commit.message | split("\n")[0]' "$out/api.json")
code=$(api GET "/repos/team/state/git/commits/$tip")
parent=$(jq -r '.parents[0].sha' "$out/api.json")
code=$(api GET '/repos/team/state/contents/private/team/app/notes.private.md?ref=main')
content=$(jq -r '.content // empty' "$out/api.json" | base64 -d)
if [ "$subject" = "chore(team/app): private files" ] && [ "$parent" = "$moved" ] && [ "$content" = "e2e notes" ]; then
  pass "flush rebased the private files onto the forge's newer state and delivered them"
else
  bad "flush rebased the private files onto the forge's newer state" \
    "tip $tip: $subject" "parent $parent, want $moved" "notes, HTTP $code: $content"
fi
claim_gone() { ! kc -n "$namespace" get sandboxclaims.extensions.agents.x-k8s.io "$name" > /dev/null 2>&1; }
pvc_gone() { ! kc -n "$namespace" get pvc "$pvc" > /dev/null 2>&1; }
wait_until 60 claim_gone || fail "the claim is gone after stop"
wait_until 90 pvc_gone || fail "the session's volume claim $pvc is gone after stop"
pass "the claim and the volume claim $pvc are gone"
# An opencode profile in the terminal, from a cold start: reached with
# attach alone, with no password and no port of its own.
if ! rel start --profile "$terminal_profile" --branch agent/e2e-terminal --timeout 5m > "$out/start-term.log" 2>&1; then
  fail "releve start on the terminal profile" "$(cat "$out/start-term.log")" "$(kc -n "$namespace" get pods 2>&1)"
fi
name=$(sed -n 's/^session \([a-z0-9-]*\): .*/\1/p' "$out/start-term.log" | head -1)
[ -n "$name" ] || fail "releve start names the terminal session" "$(cat "$out/start-term.log")"
grep -qxF "reach it with releve attach $name" "$out/start-term.log" ||
  fail "releve start points a terminal session to attach" "$(cat "$out/start-term.log")"
uid=$(kc -n "$namespace" get sandboxclaims.extensions.agents.x-k8s.io "$name" -o jsonpath='{.metadata.uid}')
pod=$(kc -n "$namespace" get pods -l "agents.x-k8s.io/claim-uid=$uid" -o jsonpath='{.items[0].metadata.name}')
[ -n "$pod" ] || fail "the terminal session has a pod" "$(sandbox_pods)"
pass "releve start claims terminal session $name and points to releve attach"
stub_waits() { xc tmux capture-pane -p -t releve 2> /dev/null | grep -qx 'releve e2e stub terminal'; }
wait_until 120 stub_waits || fail "the stub agent runs in the tmux session" "$(kc -n "$namespace" logs "$pod" -c session 2>&1 | tail -20)"
stub_committed || fail "the stub agent committed in the terminal session's workspace" "$(xc git -C "$ws" log -3 --format=%s 2>&1)"
pass "the stub agent runs in the tmux session, in the claimed workspace"
got=$(xc cat "$ws/notes.private.md" 2>&1)
[ "$got" = "e2e notes" ] || fail "the terminal session links the project's private files" "got: $got"
pass "the terminal session links the private file the earlier session delivered"
xc sh -c "printf '*.private.*\n' >> $ws/.git/info/exclude"

# The containers share the pod's network: the gate's port is the only listener.
got=$(xc sh -c 'cat /proc/net/tcp /proc/net/tcp6' | awk '$4 == "0A" {print $2}')
if [ "$got" = 0100007F:1FA3 ]; then
  pass "releve starts no server in a terminal session: the gate's 127.0.0.1:8099 is its pod's only listener"
else
  bad "releve starts no server in a terminal session" "listeners, want 0100007F:1FA3 alone:" "$got"
fi
# shellcheck disable=SC2016 # expanded by the container's shell
got=$(xc sh -c 'cat /proc/[0-9]*/environ 2> /dev/null | tr "\0" "\n" | grep -E "^(RELEVE_INTERFACE|OPENCODE_PASSWORD)=" | sort -u
  [ ! -e "$HOME/.config/releve/opencode-password" ] || echo "a password file"')
if [ "$got" = RELEVE_INTERFACE=terminal ]; then
  pass "a terminal session holds no opencode password, in a process environment or on its volume"
else
  bad "a terminal session holds no opencode password" "got:" "$got"
fi

code=0
(cd "$co" && RELEVE_NAMESPACE=$namespace RELEVE_KUBECTL=$out/kubectl \
  timeout 30 "$out/releve" open --no-browser "$name") > "$out/open-term.log" 2>&1 || code=$?
if [ "$code" = 1 ] && grep -qF "releve attach $name" "$out/open-term.log"; then
  pass "releve open on a terminal session ends at once and points to releve attach"
else
  bad "releve open on a terminal session points to releve attach" "exit $code: $(cat "$out/open-term.log")"
fi

# attach on a pseudo-terminal: one line typed to the agent, then tmux's
# detach keys once the agent has answered.
heard() { xc tmux capture-pane -p -t releve < /dev/null | grep -qx "stub heard: $marker"; }
type_line() {
  sleep 3
  printf '%s\r' "$marker"
  wait_until 30 heard || true
  printf '\002d'
}
code=0
type_line | (cd "$co" && RELEVE_NAMESPACE=$namespace RELEVE_KUBECTL=$out/kubectl TERM=xterm \
  timeout 60 script -qec "$out/releve attach $name" /dev/null) > "$out/attach.log" 2>&1 || code=$?
heard || fail "a line typed through releve attach reaches the agent" "exit $code: $(cat -v "$out/attach.log")"
if [ "$code" != 0 ] || ! grep -qF "stub heard: $marker" "$out/attach.log"; then
  fail "releve attach shows the agent's answer and exits on a detach" "exit $code: $(cat -v "$out/attach.log")"
fi
xc tmux has-session -t releve || fail "the tmux session outlives a detach"
pass "releve attach reaches the agent's terminal, and the session outlives a detach"

if ! xc git -C "$ws" push -q origin agent/e2e-terminal > "$out/push.log" 2>&1; then
  fail "the terminal session pushes its branch through the gate" "$(cat "$out/push.log")"
fi
if ! rel stop "$name" > "$out/stop-term.log" 2>&1; then
  fail "releve stop on the terminal session" "$(cat "$out/stop-term.log")"
fi
grep -q '^delivered: ' "$out/stop-term.log" || fail "releve stop delivers the terminal session's memories" "$(cat "$out/stop-term.log")"
wait_until 60 claim_gone || fail "the terminal session's claim is gone after stop"
pass "releve stop delivers and ends the terminal session"
printf '%d passed, %d failed, %d skipped\n' "$passed" "$failures" "${#skipped[@]}"
[ ${#skipped[@]} -eq 0 ] || printf 'skipped: %s\n' "${skipped[@]}"
[ "$failures" -eq 0 ] || fail "$failures check(s) failed; their FAIL lines are above"
if [ ${#skipped[@]} -gt 0 ] && [ "${RELEVE_E2E_NO_SKIP:-0}" = 1 ]; then
  fail "${#skipped[@]} check(s) skipped with RELEVE_E2E_NO_SKIP=1"
fi
