#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# End to end on kind, with no model: a local registry, Agent Sandbox,
# Forgejo behind a private CA, the chart with the stub agent's image, and
# releve's lifecycle against them. Creates the cluster and the registry
# when they do not exist and deletes what it created afterwards unless
# KEEP_CLUSTER=1. Needs Docker, kind, kubectl, helm, mikefarah's yq, jq,
# curl, openssl and Go; the images are built by make test-e2e.
set -euo pipefail

cluster=${RELEVE_E2E_CLUSTER:-releve-e2e}
registry=$cluster-registry
reg_port=${RELEVE_E2E_REGISTRY_PORT:-5001}
api_port=${RELEVE_E2E_API_PORT:-18443}
namespace=releve-sessions
forge_ns=forge
forge_url=https://forgejo.$forge_ns.svc
profile=e2e
node_image=kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
registry_image=registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373
forgejo_image=codeberg.org/forgejo/forgejo:17.0.2-rootless@sha256:39362ab93a94c0c9b8b330d2a877ddbb3f02fa8c0cba1b8d686d437b39f36a04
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
pass() { printf 'ok   %s\n' "$1"; }
# fail DESCRIPTION DETAIL...: the run stops at the first failure.
fail() {
  {
    printf 'FAIL %s\n' "$1"
    shift
    [ $# -eq 0 ] || printf '  %s\n' "$@"
  } >&2
  exit 1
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
kc delete namespace "$forge_ns" "$namespace" --ignore-not-found --wait=true --timeout=180s > /dev/null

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
for repo in app state memories; do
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
profiles:
  $profile:
    agent: opencode
    model: {gateway: "http://model.example.invalid:8080", name: e2e/stub}
    interface: opencode-web
    egress: [example.invalid]
    warm: 1
EOF
helm upgrade --install releve charts/releve --kube-context "kind-$cluster" -n "$namespace" \
  -f "$out/values.yaml" --wait --timeout 5m > /dev/null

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
