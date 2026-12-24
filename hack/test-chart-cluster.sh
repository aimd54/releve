#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks the rendered chart against a kind cluster that has Agent
# Sandbox's CRDs: every object passes a strict server-side dry run (the
# templates and pools against the CRDs' schemas), and every pod the
# chart describes is admitted by a namespace enforcing the restricted
# Pod Security Standard. Then a session user, holding only the chart's
# Role, may pause and resume a claimed Sandbox and change nothing else.
# Creates the cluster when it does not exist and deletes it afterwards
# unless KEEP_CLUSTER=1. Needs Docker, kind, kubectl, helm, mikefarah's
# yq and curl.
set -euo pipefail

chart=charts/releve
values=$chart/ci/test-values.yaml
cluster=${RELEVE_KIND_CLUSTER:-releve-chart}
namespace=releve-sessions
sandbox_version=v1.0.13
sandbox_sum=3d474efa7e5b5dae38e912d72ee1da9168ca5accf4c4dd3b029de320c48d7a25

case "$(yq --version 2>&1)" in
  *mikefarah*) ;;
  *) echo "yq is not mikefarah's yq; run through mise" >&2; exit 1 ;;
esac

out=$(mktemp -d)
created=0
cleanup() {
  rm -rf "$out"
  if [ "$created" = 1 ] && [ "${KEEP_CLUSTER:-0}" != 1 ]; then
    kind delete cluster --name "$cluster" > /dev/null 2>&1 || true
  fi
}
trap cleanup EXIT
kc() { kubectl --context "kind-$cluster" "$@"; }

if ! kind get clusters 2> /dev/null | grep -qx "$cluster"; then
  kind create cluster --name "$cluster" --wait 120s
  created=1
fi

curl -fsSL -o "$out/sandbox.yaml" \
  "https://github.com/kubernetes-sigs/agent-sandbox/releases/download/$sandbox_version/sandbox-with-extensions.yaml"
echo "$sandbox_sum  $out/sandbox.yaml" | sha256sum -c -
yq e 'select(.kind == "CustomResourceDefinition")' "$out/sandbox.yaml" > "$out/crds.yaml"
kc apply --server-side -f "$out/crds.yaml"
kc wait --for condition=established --timeout=60s -f "$out/crds.yaml"

kc create namespace "$namespace" --dry-run=client -o yaml | kc apply -f -
kc label --overwrite namespace "$namespace" \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/enforce-version=latest

helm template releve "$chart" --namespace "$namespace" -f "$values" > "$out/all.yaml"

# Every object, strictly: an unknown field in a template or pool fails here.
kc apply --server-side --dry-run=server --validate=strict -n "$namespace" -f "$out/all.yaml"

# Every pod the chart describes, as the Pod it becomes. The session
# volume comes from the template's volumeClaimTemplates, which only the
# controller turns into a pod volume, so an emptyDir stands in for it.
yq e 'select(.kind == "SandboxTemplate") | {"apiVersion": "v1", "kind": "Pod",
  "metadata": {"name": .metadata.name + "-session", "labels": .spec.podTemplate.metadata.labels},
  "spec": (.spec.podTemplate.spec | .volumes += [{"name": "home", "emptyDir": {}}])}' \
  "$out/all.yaml" > "$out/pods.yaml"
echo "---" >> "$out/pods.yaml"
yq e 'select(.kind == "Deployment") | {"apiVersion": "v1", "kind": "Pod",
  "metadata": {"name": .metadata.name, "labels": .spec.template.metadata.labels},
  "spec": .spec.template.spec}' "$out/all.yaml" >> "$out/pods.yaml"
want=$(yq ea '[select(.kind == "SandboxTemplate" or .kind == "Deployment")] | length' "$out/all.yaml")

if ! kc create --dry-run=server -n "$namespace" -f "$out/pods.yaml" -o name > "$out/pods.txt" 2> "$out/pods.err"; then
  echo "FAIL a pod is refused:"
  cat "$out/pods.err"
  exit 1
fi
got=$(grep -c '^pod/' "$out/pods.txt" || true)
if [ "$got" != "$want" ]; then
  echo "FAIL admitted $got pods, want $want"
  cat "$out/pods.txt"
  exit 1
fi
if grep -qi 'warning' "$out/pods.err"; then
  echo "FAIL admission warned:"
  cat "$out/pods.err"
  exit 1
fi
echo "ok   every object passes a strict server-side dry run"
echo "ok   all $got pods are admitted under the restricted Pod Security Standard"

# The pause policy, against a user who holds only the chart's Role. No
# controller runs here, so the claim and the pool are inert owners.
helm template releve "$chart" --namespace "$namespace" -f "$values" \
  --set pause.policy=true --set pause.enabled=true |
  yq e 'select(.kind == "Role" or .kind == "RoleBinding" or .kind == "ValidatingAdmissionPolicy" or .kind == "ValidatingAdmissionPolicyBinding")' - \
    > "$out/rights.yaml"
kc apply -n "$namespace" -f "$out/rights.yaml"
kc apply -n "$namespace" -f - << 'EOF'
apiVersion: extensions.agents.x-k8s.io/v1beta1
kind: SandboxClaim
metadata: {name: pause-claim}
spec: {warmPoolRef: {name: pause-pool}}
---
apiVersion: extensions.agents.x-k8s.io/v1beta1
kind: SandboxWarmPool
metadata: {name: pause-pool}
spec: {replicas: 0, sandboxTemplateRef: {name: pause-pool}}
EOF
# box NAME KIND OWNER: a Sandbox owned by OWNER.
box() {
  local uid
  uid=$(kc -n "$namespace" get "${2,,}.extensions.agents.x-k8s.io" "$3" -o jsonpath='{.metadata.uid}')
  kc apply -n "$namespace" -f - << EOF
apiVersion: agents.x-k8s.io/v1beta1
kind: Sandbox
metadata:
  name: $1
  labels: {keep: "1"}
  ownerReferences: [{apiVersion: extensions.agents.x-k8s.io/v1beta1, kind: $2, name: $3, uid: $uid}]
spec: {podTemplate: {spec: {containers: [{name: session, image: registry.internal/session}]}}}
EOF
}
box claimed SandboxClaim pause-claim
box pooled SandboxWarmPool pause-pool

user_patch() {
  kc --as=ada --as-group=releve-users --as-group=system:authenticated -n "$namespace" \
    patch sandboxes.agents.x-k8s.io "$1" --type=merge -p "$2" "${@:3}"
}
image='{"spec":{"podTemplate":{"spec":{"containers":[{"name":"session","image":"registry.internal/other"}]}}}}'
# The refused patch exits 1, so its output is read from a file, not a pipe.
image_refused() {
  user_patch claimed "$image" --dry-run=server > "$out/patch.log" 2>&1 && return 1
  grep -q 'only spec.operatingMode may change' "$out/patch.log"
}
image_accepted() { user_patch claimed "$image" --dry-run=server > /dev/null 2>&1; }
# within SECONDS COMMAND: polls COMMAND, since policies take effect late.
within() {
  local end=$((SECONDS + $1))
  until "$2"; do
    [ "$SECONDS" -lt "$end" ] || return 1
    sleep 1
  done
}
if ! within 60 image_refused; then
  echo "FAIL the pause policy refuses a new image:"
  user_patch claimed "$image" --dry-run=server || true
  exit 1
fi
while IFS='|' read -r desc target want patch; do
  if user_patch "$target" "$patch" --dry-run=server > "$out/patch.log" 2>&1; then
    echo "FAIL a session user may not change $desc: accepted"
    exit 1
  fi
  if ! grep -qF "denied request: $want" "$out/patch.log"; then
    echo "FAIL a session user may not change $desc: refused for another reason:"
    cat "$out/patch.log"
    exit 1
  fi
  echo "ok   a session user may not change $desc"
done << 'EOF'
the image while pausing|claimed|only spec.operatingMode may change|{"spec":{"operatingMode":"Suspended","podTemplate":{"spec":{"containers":[{"name":"session","image":"registry.internal/other"}]}}}}
the shutdown time|claimed|only spec.operatingMode may change|{"spec":{"shutdownTime":"2030-01-01T00:00:00Z"}}
a label|claimed|metadata may not change|{"metadata":{"labels":{"keep":"2"}}}
the set of labels|claimed|metadata may not change|{"metadata":{"labels":null}}
an annotation|claimed|metadata may not change|{"metadata":{"annotations":{"a":"b"}}}
a finalizer|claimed|metadata may not change|{"metadata":{"finalizers":["example.com/hold"]}}
the owner|claimed|metadata may not change|{"metadata":{"ownerReferences":null}}
who owns a field|claimed|metadata may not change|{"metadata":{"managedFields":[{"manager":"kubectl","operation":"Apply","apiVersion":"agents.x-k8s.io/v1beta1","time":"2026-01-01T00:00:00Z","fieldsType":"FieldsV1","fieldsV1":{"f:spec":{"f:podTemplate":{}}}}]}}
an unclaimed sandbox|pooled|only a claimed sandbox may be paused|{"spec":{"operatingMode":"Suspended"}}
EOF
for mode in Suspended Running; do
  user_patch claimed "{\"spec\":{\"operatingMode\":\"$mode\"}}" > "$out/patch.log" 2>&1 || {
    echo "FAIL a session user sets a claimed sandbox to $mode:"
    cat "$out/patch.log"
    exit 1
  }
  got=$(kc -n "$namespace" get sandboxes.agents.x-k8s.io claimed -o jsonpath='{.spec.operatingMode}')
  [ "$got" = "$mode" ] || { echo "FAIL the claimed sandbox is $mode: got $got"; exit 1; }
done
echo "ok   a session user pauses and resumes a claimed sandbox"
# With the binding gone the same patch passes: the policy is what refuses it.
kc delete validatingadmissionpolicybinding "releve-pause-$namespace"
if ! within 60 image_accepted; then
  echo "FAIL without the policy's binding, the Role alone allows a new image"
  exit 1
fi
echo "ok   the refusals come from the policy, not from the Role"
