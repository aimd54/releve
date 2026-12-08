#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Runs the proxy image with the configuration the chart renders for the
# test profile "probe", and checks its decisions through curl: the
# allowed host tunnels, a host off the list and an IP literal are
# refused, and names resolving to private, loopback, link-local and
# CGNAT addresses are refused by Smokescreen's own IP checks (the probe
# profile lists them, so the allowlist cannot be what refuses them).
# Needs Docker, helm, mikefarah's yq, curl, and the internet.
set -euo pipefail

image=${1:?usage: test-proxy-image.sh IMAGE}

case "$(yq --version 2>&1)" in
  *mikefarah*) ;;
  *) echo "yq is not mikefarah's yq; run through mise" >&2; exit 1 ;;
esac

dir=$(mktemp -d)
name=releve-proxy-test-$$
cleanup() { docker rm -f "$name" > /dev/null 2>&1 || true; rm -rf "$dir"; }
trap cleanup EXIT
chmod 0755 "$dir"
fails=0

helm template releve charts/releve --namespace releve-sessions \
  -f charts/releve/ci/test-values.yaml --show-only templates/proxy.yaml > "$dir/proxy.yaml"
cm='select(.kind == "ConfigMap" and .metadata.name == "releve-proxy-probe")'
yq e "$cm | .data[\"config.yaml\"]" "$dir/proxy.yaml" > "$dir/config.yaml"
yq e "$cm | .data[\"acl.yaml\"]" "$dir/proxy.yaml" > "$dir/acl.yaml"
grep -qx 'idle_timeout: 5m' "$dir/config.yaml" || { echo "FAIL no 5m idle timeout in the rendered config"; exit 1; }
grep -qx 'localtest.me' < <(yq e '.default.allowed_domains[]' "$dir/acl.yaml") || { echo "FAIL the probe profile does not list localtest.me"; exit 1; }
chmod 0644 "$dir/config.yaml" "$dir/acl.yaml"

docker run -d --name "$name" -p 127.0.0.1::3128 -v "$dir:/etc/smokescreen:ro" \
  "$image" --config-file=/etc/smokescreen/config.yaml > /dev/null
port=$(docker port "$name" 3128/tcp | head -n 1 | sed 's/.*://')
for _ in $(seq 1 30); do
  if curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$port/"; then break; fi
  sleep 1
done

# check DESCRIPTION URL WANT_CONNECT [REASON]: curl through the proxy to
# URL must get WANT_CONNECT as the CONNECT reply; with REASON, the
# proxy's log must hold a line naming the URL's host with that reason.
check() {
  local desc=$1 url=$2 want=$3 reason=${4:-} got host
  got=$(curl -s -o /dev/null --max-time 20 -w '%{http_connect}' \
    -x "http://127.0.0.1:$port" "$url" || true)
  host=${url#https://}
  host=${host%%/*}
  if [ "$got" != "$want" ]; then
    printf 'FAIL %s: CONNECT answered %s, want %s\n' "$desc" "$got" "$want"
    fails=$((fails + 1))
    return
  fi
  if [ -n "$reason" ] && ! docker logs "$name" 2>&1 | grep -F "$host" | grep -qF "$reason"; then
    printf 'FAIL %s: no log line for %s with %q\n' "$desc" "$host" "$reason"
    fails=$((fails + 1))
    return
  fi
  printf 'ok   %s\n' "$desc"
}

check "an allowed host tunnels" https://api.anthropic.com/ 200
check "a host off the list is refused" https://github.com/ 407
check "an IP literal off the list is refused" https://8.8.8.8/ 407
check "a name resolving to 10/8 is refused" https://10.0.0.1.nip.io/ 407 "Private Range"
check "a name resolving to 192.168/16 is refused" https://192.168.1.1.nip.io/ 407 "Private Range"
check "a name resolving to loopback is refused" https://localtest.me/ 407 "Self Connection"
check "a name resolving to the metadata address is refused" https://169.254.169.254.nip.io/ 407 "Not Global Unicast"
check "a name resolving to CGNAT is refused" https://100.64.0.1.nip.io/ 407 "CGNAT Range"

uid=$(docker inspect -f '{{.Config.User}}' "$image")
if [ "$uid" = "65532:65532" ]; then
  printf 'ok   %s\n' "the image runs as 65532"
else
  printf 'FAIL the image runs as %q\n' "$uid"
  fails=$((fails + 1))
fi

if [ "$fails" -ne 0 ]; then
  echo "--- proxy log"
  docker logs "$name" 2>&1 | tail -n 40
  echo "$fails check(s) failed"
  exit 1
fi
echo "all proxy image checks passed"
