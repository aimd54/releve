#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks the push gate's image: it runs as user 65532, holds the gate
# binary and git's HTTP backend, and its binary starts and reports a
# missing configuration.
set -euo pipefail

image=${1:?usage: test-gate-image.sh IMAGE}
run() { docker run --rm --entrypoint "$1" "$image" "${@:2}"; }

uid=$(run id -u)
[ "$uid" = 65532 ] || { echo "the image runs as uid $uid, want 65532" >&2; exit 1; }
run test -x /usr/local/bin/releve-gate || { echo "releve-gate is missing" >&2; exit 1; }
run sh -c 'test -x "$(git --exec-path)/git-http-backend"' || { echo "git http-backend is missing" >&2; exit 1; }
run test -w /var/lib/releve-gate || { echo "/var/lib/releve-gate is not writable" >&2; exit 1; }
run test -s /usr/share/licenses/releve/LICENSE || { echo "the licence is missing" >&2; exit 1; }
out=$(docker run --rm "$image" 2>&1 || true)
case $out in
  *GATE_ROOT*) ;;
  *) echo "releve-gate did not report its missing configuration: $out" >&2; exit 1 ;;
esac
echo "gate image ok: uid $uid, releve-gate and git http-backend present"
