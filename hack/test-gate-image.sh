#!/usr/bin/env bash
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Checks the push gate's image: it runs as user 65532, holds the gate
# binary and git's HTTP backend, its binary starts and reports a missing
# configuration, a process git leaves behind is reaped once it ends, and
# SIGTERM ends the gate.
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

# --init=false: PID 1 is the image's own whatever the daemon's default is.
gate=$(docker run -d --init=false \
  -e GATE_ROOT=/var/lib/releve-gate/mirrors -e GATE_HOOKS_DIR=/var/lib/releve-gate/hooks \
  -e GATE_ANNOTATIONS=/etc/releve/annotations -e GATE_FORGE_URL=http://127.0.0.1:1 \
  -e GATE_STATE_REPO=o/state -e GATE_MEMORY_REPO=o/memory "$image")
trap 'docker rm -f "$gate" >/dev/null' EXIT
for _ in $(seq 50); do
  docker logs "$gate" 2>&1 | grep -q 'releve-gate listening' && break
  sleep 0.2
done
docker logs "$gate" 2>&1 | grep -q 'releve-gate listening' ||
  { echo "the gate does not serve: $(docker logs "$gate" 2>&1)" >&2; exit 1; }

# status PID prints the process's name, state and parent, or "gone".
status() {
  docker exec "$gate" sh -c 'cat "/proc/$1/status" 2>/dev/null || echo gone' sh "$1" |
    awk '$1 == "gone" { print } $1 == "Name:" { n = $2 } $1 == "State:" { s = $2 } $1 == "PPid:" { print n, s, $2 }'
}
# git's alias starts a sleep in the background and ends before it.
orphan=$(docker exec "$gate" git -c 'alias.leave=!sleep 300 >/dev/null 2>&1 & echo $!' leave)
before=$(status "$orphan")
[ "$before" = "sleep S 1" ] || { echo "PID 1 did not adopt git's orphan $orphan: $before" >&2; exit 1; }
docker exec "$gate" kill "$orphan"
for _ in $(seq 25); do
  after=$(status "$orphan")
  [ "$after" = gone ] && break
  sleep 0.2
done
[ "$after" = gone ] || { echo "PID 1 did not reap git's orphan $orphan: was \"$before\", is \"$after\"" >&2; exit 1; }

docker kill -s TERM "$gate" >/dev/null
code=$(timeout 10 docker wait "$gate") || { echo "the gate still runs 10 s after SIGTERM" >&2; exit 1; }
[ "$code" = 143 ] || { echo "the gate exited $code on SIGTERM, want 143" >&2; exit 1; }
echo "gate image ok: uid $uid, releve-gate and git http-backend present, orphan $orphan adopted by PID 1 and reaped, SIGTERM ends the gate"
