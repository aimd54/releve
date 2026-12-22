#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# The release on a local registry: each image built, pushed, signed and
# attested with a key pair made for the run, then verified by digest;
# an unsigned image, another key and a missing SBOM are each refused.
# The binaries are released to a fake GitHub API holding a draft for the
# tag, which the run replaces.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
port=${RELEVE_RELEASE_REGISTRY_PORT:-5056}
reg=localhost:$port
name=releve-release-test-registry
work=$(mktemp -d)
cleanup() {
  docker rm -f "$name" > /dev/null 2>&1 || true
  command rm -rf "$work" "$root/dist"
}
trap cleanup EXIT
fail() { echo "test-release: $*" >&2; exit 1; }

docker run -d --rm -p "127.0.0.1:$port:5000" --name "$name" \
  registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373 > /dev/null
COSIGN_PASSWORD=
export COSIGN_PASSWORD
cosign generate-key-pair --output-key-prefix "$work/cosign" > /dev/null
mkdir "$work/other"
cosign generate-key-pair --output-key-prefix "$work/other/cosign" > /dev/null
export COSIGN_KEY=$work/cosign.key COSIGN_PUBLIC_KEY=$work/cosign.pub
export RELEASE_TAG=0.0.0-test
# The daemon pushes to localhost; a container builder would not reach it.
export BUILDX_BUILDER=default
export RELEASE_INSECURE_REGISTRY=1

cd "$root"
gate=$(ci/scripts/release-image "$reg" releve-gate images/gate/Dockerfile "" . | tail -1)
proxy=$(ci/scripts/release-image "$reg" releve-proxy images/proxy/Dockerfile "" images/proxy | tail -1)
for ref in "$gate" "$proxy"; do
  [[ $ref =~ ^$reg/releve-(gate|proxy)@sha256:[0-9a-f]{64}$ ]] || fail "release-image printed $ref, want a digest reference"
  ci/scripts/verify-image "$ref" > /dev/null || fail "$ref does not verify"
done

# The chart, with the proxy's image standing in for opencode's session
# image, whose build CI covers elsewhere.
export RELEASE_OUT=$work/out
mkdir -p "$RELEASE_OUT"
chart=$(ci/scripts/release-chart "$reg" 0.0.0-test "$gate" "$proxy" "$proxy" | tail -1)
[[ $chart =~ ^$reg/charts/releve@sha256:[0-9a-f]{64}$ ]] || fail "release-chart printed $chart"
cosign verify --key "$COSIGN_PUBLIC_KEY" --insecure-ignore-tlog=true "$chart" > /dev/null 2>&1 \
  || fail "the chart's signature does not verify"
mkdir -p "$work/pulled"
helm pull "oci://$reg/charts/releve" --version 0.0.0-test --plain-http -d "$work/pulled" > /dev/null
vals=$(helm show values "$work/pulled/releve-0.0.0-test.tgz")
[ "$(yq .images.gate <<< "$vals")" = "$gate" ] || fail "the released chart's images.gate is not the gate's digest"
[ "$(yq .images.proxy <<< "$vals")" = "$proxy" ] || fail "images.proxy not set"
[ "$(yq '.images.session.claudeCode | tag + .' <<< "$vals")" = '!!str' ] || fail "images.session.claudeCode is not the empty string"
[ "$(yq .images.session.opencode <<< "$vals")" = "$proxy" ] || fail "images.session.opencode not set"
[ "$(yq .images.gate "$RELEASE_OUT/images.yaml")" = "$gate" ] || fail "images.yaml lacks the gate"
git diff --quiet -- charts/releve || fail "release-chart changed the chart in the tree"

# An image pushed without release-image is refused. It has content of
# its own, so its digest is not one release-image signed.
printf 'FROM gcr.io/distroless/static:nonroot@sha256:e2e927ec666bae08560abb3c55d0659eceabb657f56b6782ab500a9fc7f555e3\nLABEL releve.test=unsigned\n' \
  | docker buildx build --platform linux/amd64 --provenance=false -t "$reg/releve-unsigned:x" --push \
    --metadata-file "$work/unsigned.json" - > /dev/null 2>&1
unsigned=$reg/releve-unsigned@$(jq -r '."containerimage.digest"' "$work/unsigned.json")
[ "${unsigned#*@}" != "${gate#*@}" ] || fail "the unsigned image has the gate's digest"
if ci/scripts/verify-image "$unsigned" > /dev/null 2>&1; then fail "an unsigned image verified"; fi

# Another key is refused.
if COSIGN_PUBLIC_KEY=$work/other/cosign.pub ci/scripts/verify-image "$gate" > /dev/null 2>&1; then
  fail "the gate image verified against another key"
fi

# A signature without an SBOM attestation is refused.
cosign sign --yes --key "$COSIGN_KEY" --tlog-upload=false --use-signing-config=false "$unsigned" > /dev/null 2>&1
if ci/scripts/verify-image "$unsigned" > /dev/null 2>&1; then fail "a signed image with no SBOM verified"; fi

# An attestation whose SBOM lists no package is refused.
printf '{"spdxVersion":"SPDX-2.3","SPDXID":"SPDXRef-DOCUMENT","name":"empty","packages":[]}\n' > "$work/empty.spdx.json"
cosign attest --yes --key "$COSIGN_KEY" --tlog-upload=false --use-signing-config=false \
  --type spdxjson --predicate "$work/empty.spdx.json" "$unsigned" > /dev/null 2>&1
if ci/scripts/verify-image "$unsigned" > /dev/null 2>&1; then fail "an SBOM with no package verified"; fi

# The binaries: a snapshot build, no signing, no publishing.
goreleaser check > /dev/null || fail "goreleaser check"
goreleaser release --snapshot --clean --skip=sign,publish --config .goreleaser.yaml > "$work/goreleaser.log" 2>&1 \
  || { tail -20 "$work/goreleaser.log" >&2; fail "goreleaser snapshot"; }
bin=$(find dist -path '*linux_amd64*' -name releve -type f | head -1)
[ -n "$bin" ] || fail "no linux/amd64 binary in dist/"
v=$("$bin" version)
[[ $v == "releve 0."* ]] || fail "the binary reports '$v', want the snapshot version"
for f in dist/checksums.txt dist/releve_*_linux_amd64.tar.gz.sbom.json; do
  [ -s "$f" ] || fail "$f is missing or empty"
done
command rm -rf dist

# A re-run over the draft a failed run left: goreleaser publishes to a
# fake GitHub API that starts with a draft for the tag, from a clone of
# HEAD tagged locally, with this tree's configuration.
api=127.0.0.1:${RELEVE_RELEASE_API_PORT:-5057}
go build -o "$work/fake-github" ./hack/fake-github-releases
"$work/fake-github" -addr "$api" -tag v0.0.0 2> "$work/fake-github.log" &
fake=$!
trap 'kill "$fake" 2> /dev/null || true; cleanup' EXIT
git clone -q "$root" "$work/src"
git -C "$work/src" -c user.name=test -c user.email=test@example.invalid tag -a v0.0.0 -m test
yq ".github_urls = {\"api\": \"http://$api/\", \"upload\": \"http://$api/\", \"download\": \"http://$api/\"}
  | .release.github = {\"owner\": \"o\", \"name\": \"r\"}" .goreleaser.yaml > "$work/goreleaser-api.yaml"
for _ in $(seq 50); do curl -fsS "http://$api/state" > /dev/null 2>&1 && break; sleep 0.1; done
(cd "$work/src" && GITHUB_TOKEN=fake-token goreleaser release --clean --skip=sign --config "$work/goreleaser-api.yaml") \
  > "$work/goreleaser-api.log" 2>&1 || { tail -20 "$work/goreleaser-api.log" >&2; fail "goreleaser over a draft"; }
state=$(curl -fsS "http://$api/state")
[ "$(yq -p json 'length' <<< "$state")" = 1 ] || fail "after a re-run, want one release, the API holds: $state"
[ "$(yq -p json '.[0].id != 7 and .[0].draft and .[0].tag_name == "v0.0.0"' <<< "$state")" = true ] \
  || fail "the re-run did not replace the earlier draft with a new one: $state"
for a in checksums.txt releve_0.0.0_linux_amd64.tar.gz; do
  [ "$(yq -p json "[.[0].asset_names[] | select(. == \"$a\")] | length" <<< "$state")" = 1 ] || fail "the new draft lacks $a: $state"
done
[ "$(yq -p json '[.[0].asset_names[] | select(. == "images.yaml")] | length' <<< "$state")" = 0 ] \
  || fail "the new draft holds the earlier draft's images.yaml: $state"

echo "release ok: $gate $proxy"
