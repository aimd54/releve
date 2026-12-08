#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks the rendered chart against a kind cluster that has Agent
# Sandbox's CRDs: every object passes a strict server-side dry run (the
# templates and pools against the CRDs' schemas), and every pod the
# chart describes is admitted by a namespace enforcing the restricted
# Pod Security Standard. Creates the cluster when it does not exist and
# deletes it afterwards unless KEEP_CLUSTER=1. Needs Docker, kind,
# kubectl, helm, mikefarah's yq and curl.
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
