# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# Helpers for session-init's tests: a home per test, a gate of bare
# repositories reached through file://, and stubs that record how they
# were started.

# fixture_git: git for building fixtures, outside the session's
# configuration.
fixture_git() {
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
    GIT_AUTHOR_NAME=Fixture GIT_AUTHOR_EMAIL=fixture@example.com \
    GIT_COMMITTER_NAME=Fixture GIT_COMMITTER_EMAIL=fixture@example.com \
    git "$@"
}

setup_session() {
  export HOME=$BATS_TEST_TMPDIR/home
  export TMUX_TMPDIR=$BATS_TEST_TMPDIR/tmux
  mkdir -p "$HOME" "$TMUX_TMPDIR"
  export RELEVE_STUB_LOG=$BATS_TEST_TMPDIR/stub.log
  : >"$RELEVE_STUB_LOG"
  export PATH=$BATS_TEST_DIRNAME/stubs:$PATH
  GATE=$BATS_TEST_TMPDIR/gate
  # shellcheck disable=SC2034 # read by session-init.bats
  WS=$HOME/projects/team/app
  export RELEVE_GATE_URL=file://$GATE
  export RELEVE_FORGE_URL=https://forge.invalid
  export RELEVE_ANNOTATIONS=$BATS_TEST_TMPDIR/annotations
  export RELEVE_AGENT=claude-code RELEVE_INTERFACE=remote-control
  export RELEVE_AUTHOR_NAME='Ada Author' RELEVE_AUTHOR_EMAIL=ada@example.com
  export RELEVE_COMMITTER_NAME='releve bot' RELEVE_COMMITTER_EMAIL=bot@forge.invalid
  export RELEVE_STATE_REPO=team/state
  export RELEVE_MEMORY_REPO=team/memories
  export RELEVE_POLL=100ms
  make_gate
}

# make_gate: team/app with main, and agent/x one commit ahead holding a
# mise.toml; team/state with gellee's config, the project's status and
# one private file; and team/memories with the global rules file and one
# memory of team/app.
make_gate() {
  local work=$BATS_TEST_TMPDIR/fixture
  fixture_git init -q -b main "$work/app"
  printf '*.private.*\n' >"$work/app/.gitignore"
  printf 'app\n' >"$work/app/README.md"
  fixture_git -C "$work/app" add .gitignore README.md
  fixture_git -C "$work/app" commit -q -m initial
  fixture_git -C "$work/app" checkout -q -b agent/x
  printf '[tools]\n' >"$work/app/mise.toml"
  fixture_git -C "$work/app" add mise.toml
  fixture_git -C "$work/app" commit -q -m tools
  fixture_git clone -q --bare "$work/app" "$GATE/team/app.git"
  fixture_git -C "$GATE/team/app.git" symbolic-ref HEAD refs/heads/main
  fixture_git -C "$GATE/team/app.git" config uploadpack.allowFilter true

  fixture_git init -q -b main "$work/state"
  mkdir -p "$work/state/team" "$work/state/private/team/app"
  printf 'roots=team\n' >"$work/state/config"
  printf -- '---\nproject: team/app\nstate: active\nupdated: 2026-12-08\n---\n\n## Next action\n\nStart with Task 1.\n' \
    >"$work/state/team/app.md"
  printf 'the plan\n' >"$work/state/private/team/app/plan.private.md"
  fixture_git -C "$work/state" add .
  fixture_git -C "$work/state" commit -q -m state
  fixture_git clone -q --bare "$work/state" "$GATE/team/state.git"

  fixture_git init -q -b main "$work/memories"
  mkdir -p "$work/memories/global" "$work/memories/team/app"
  printf 'global rules\n' >"$work/memories/global/CLAUDE.md"
  printf -- '- [Fact](fact.md) - a fact\n' >"$work/memories/team/app/MEMORY.md"
  printf 'the fact\n' >"$work/memories/team/app/fact.md"
  fixture_git -C "$work/memories" add .
  fixture_git -C "$work/memories" commit -q -m memories
  fixture_git clone -q --bare "$work/memories" "$GATE/team/memories.git"
}

# tools_branch FILE LINE: the branch agent/tools of team/app, main plus
# FILE holding LINE.
tools_branch() {
  local work=$BATS_TEST_TMPDIR/fixture/app
  fixture_git -C "$work" checkout -q -b agent/tools main
  mkdir -p "$(dirname "$work/$1")"
  printf '%s\n' "$2" >"$work/$1"
  fixture_git -C "$work" add "$1"
  fixture_git -C "$work" commit -q -m tools
  fixture_git -C "$work" push -q "$GATE/team/app.git" agent/tools
}

# annotate [branch]: the claim's annotations, written whole as the
# kubelet writes them.
annotate() {
  printf '%s="%s"\n' \
    releve.aimd54.github.io/repository team/app \
    releve.aimd54.github.io/branch "${1:-agent/x}" \
    releve.aimd54.github.io/session s1 \
    releve.aimd54.github.io/project team/app >"$RELEVE_ANNOTATIONS.tmp"
  mv "$RELEVE_ANNOTATIONS.tmp" "$RELEVE_ANNOTATIONS"
}

# login: a credentials file as claude auth login leaves it.
login() {
  mkdir -p "$HOME/.claude"
  printf '{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1}}\n' \
    >"$HOME/.claude/.credentials.json"
}

# opencode_session INTERFACE [TOOLS]: an opencode profile's variables.
opencode_session() {
  export RELEVE_AGENT=opencode RELEVE_INTERFACE=$1 RELEVE_TOOLS=${2:-}
  export RELEVE_MODEL_GATEWAY=http://gateway.invalid:8080/v1 RELEVE_MODEL_NAME=local/qwen
}

start_init() {
  session-init >>"$BATS_TEST_TMPDIR/init.log" 2>&1 &
  INIT_PID=$!
}

# stop_init: SIGTERM, as the kubelet sends; the exit status in
# INIT_STATUS.
stop_init() {
  kill -TERM "$INIT_PID"
  INIT_STATUS=0
  # shellcheck disable=SC2034 # read by session-init.bats
  wait "$INIT_PID" || INIT_STATUS=$?
  INIT_PID=
}

# wait_for SECONDS COMMAND...: polls COMMAND until it succeeds.
wait_for() {
  local n=$(($1 * 10))
  shift
  until "$@" 2>/dev/null; do
    n=$((n - 1))
    if [ "$n" -le 0 ]; then
      echo "timed out waiting for: $*" >&2
      cat "$BATS_TEST_TMPDIR/init.log" >&2
      return 1
    fi
    sleep 0.1
  done
}

agent_started() { grep -q '^agent: ' "$RELEVE_STUB_LOG"; }

# memory FILE: the path of FILE in Claude's memory directory of team/app.
memory() { printf '%s/memory/%s' "$(find "$HOME/.claude/projects" -maxdepth 1 -name '*-team-app')" "$1"; }
store() { fixture_git -C "$GATE/team/memories.git" "$@"; }

teardown() {
  if [ -n "${INIT_PID:-}" ]; then
    kill -TERM "$INIT_PID" 2>/dev/null || true
    wait "$INIT_PID" 2>/dev/null || true
  fi
  tmux kill-server 2>/dev/null || true
}
