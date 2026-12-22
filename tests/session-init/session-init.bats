#!/usr/bin/env bats
# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# session-init against a gate of bare repositories, gellee from the
# image, and stub agents. Each test asserts the state session-init left.

load helpers
bats_require_minimum_version 1.5.0

setup() {
  setup_session
}

@test "waits for the claim, then clones the session's branch partially through the gate" {
  start_init
  sleep 1
  [ ! -e "$WS" ]
  annotate
  login
  wait_for 30 agent_started
  [ "$(git -C "$WS" rev-parse HEAD)" = "$(fixture_git -C "$GATE/team/app.git" rev-parse agent/x)" ]
  [ "$(git -C "$WS" rev-parse --abbrev-ref HEAD)" = agent/x ]
  [ "$(git -C "$WS" config remote.origin.url)" = https://forge.invalid/team/app.git ]
  [ "$(git -C "$WS" config remote.origin.promisor)" = true ]
  [ "$(git -C "$WS" config remote.origin.partialclonefilter)" = blob:none ]
}

@test "commits carry the user as author, the forge account as committer and one sign-off, and push through the gate" {
  annotate
  login
  start_init
  wait_for 30 agent_started
  printf 'x\n' >"$WS/x.txt"
  git -C "$WS" add x.txt
  git -C "$WS" commit -q -m "feat: x"
  [ "$(git -C "$WS" log -1 --format='%an <%ae>|%cn <%ce>')" = 'Ada Author <ada@example.com>|releve bot <bot@forge.invalid>' ]
  [ "$(git -C "$WS" log -1 --format='%(trailers:key=Signed-off-by,valueonly)')" = 'Ada Author <ada@example.com>' ]
  git -C "$WS" push -q
  [ "$(fixture_git -C "$GATE/team/app.git" rev-parse agent/x)" = "$(git -C "$WS" rev-parse HEAD)" ]
}

@test "links the project's private files, and gellee's hook shows the project's status" {
  annotate
  login
  start_init
  wait_for 30 agent_started
  [ -L "$WS/plan.private.md" ]
  [ "$(cat "$WS/plan.private.md")" = "the plan" ]
  [ "$(git -C "$HOME/state" rev-parse HEAD)" = "$(fixture_git -C "$GATE/team/state.git" rev-parse main)" ]
  settings=$HOME/.claude/settings.json
  [ "$(jq -r '.hooks.SessionStart[0].hooks[0].command' "$settings")" = /opt/gellee/bin/gellee-session-start ]
  [ "$(jq -r '.hooks.UserPromptSubmit[0].hooks[0].command' "$settings")" = /opt/gellee/bin/gellee-prompt ]
  [ "$(jq -r '.env.GELLEE_STATE' "$settings")" = "$HOME/state" ]
  [ -f "$HOME/.claude/skills/handoff/SKILL.md" ]
  grep -qx "env: GELLEE_PROJECTS_ROOT=$HOME/projects" "$RELEVE_STUB_LOG"
  out=$(cd "$WS" && GELLEE_STATE=$HOME/state GELLEE_PROJECTS_ROOT=$HOME/projects gellee-session-start </dev/null)
  printf '%s' "$out" | grep -q 'Start with Task 1\.'
}

@test "starts Claude only once logged in, with Remote Control and its network switches" {
  annotate
  start_init
  wait_for 30 test -d "$WS/.git"
  sleep 1
  run ! agent_started
  run ! tmux has-session -t releve
  login
  wait_for 10 agent_started
  grep -qx 'agent: claude --remote-control s1' "$RELEVE_STUB_LOG"
  grep -qx "cwd: $WS" "$RELEVE_STUB_LOG"
  for v in DISABLE_TELEMETRY=1 DISABLE_ERROR_REPORTING=1 DISABLE_AUTOUPDATER=1 ENABLE_CLAUDEAI_MCP_SERVERS=false; do
    grep -qx "env: $v" "$RELEVE_STUB_LOG"
  done
  grep -q "^path: $HOME/.local/share/mise/shims:" "$RELEVE_STUB_LOG"
  [ "$(jq -r '.hasCompletedOnboarding' "$HOME/.claude.json")" = true ]
  [ "$(jq -r --arg w "$WS" '.projects[$w].hasTrustDialogAccepted' "$HOME/.claude.json")" = true ]
  tmux has-session -t releve
}

@test "a restart keeps the workspace and its unpushed work, and continues the conversation" {
  annotate
  login
  start_init
  wait_for 30 agent_started
  git -C "$WS" commit -q --allow-empty -m "feat: local"
  local_head=$(git -C "$WS" rev-parse HEAD)
  printf 'draft\n' >"$WS/draft.txt"
  jq --arg w "$WS" '.projects[$w].lastSessionId = "c1"' "$HOME/.claude.json" >"$BATS_TEST_TMPDIR/claude.json"
  mv "$BATS_TEST_TMPDIR/claude.json" "$HOME/.claude.json"
  stop_init
  [ "$INIT_STATUS" -eq 0 ]
  run ! tmux has-session -t releve
  rm -rf "$GATE/team/app.git"
  : >"$RELEVE_STUB_LOG"
  start_init
  wait_for 30 agent_started
  [ "$(git -C "$WS" rev-parse HEAD)" = "$local_head" ]
  [ -f "$WS/draft.txt" ]
  grep -qx 'agent: claude --continue --remote-control s1' "$RELEVE_STUB_LOG"
}

@test "a branch the forge does not have starts from its default branch" {
  annotate agent/new
  login
  start_init
  wait_for 30 agent_started
  [ "$(git -C "$WS" rev-parse --abbrev-ref HEAD)" = agent/new ]
  [ "$(git -C "$WS" rev-parse HEAD)" = "$(fixture_git -C "$GATE/team/app.git" rev-parse main)" ]
}

@test "installs the project's tools with mise once mise trusts its mise.toml" {
  annotate
  login
  start_init
  wait_for 30 agent_started
  grep -qx "mise: trust $WS/mise.toml | cwd: $WS" "$RELEVE_STUB_LOG"
  grep -qx "mise: install | cwd: $WS" "$RELEVE_STUB_LOG"
  [ "$(grep -n '^mise: trust' "$RELEVE_STUB_LOG" | cut -d: -f1)" -lt "$(grep -n '^mise: install' "$RELEVE_STUB_LOG" | cut -d: -f1)" ]
}

@test "installs the project's tools from a .mise.toml" {
  tools_branch .mise.toml '[tools]'
  annotate agent/tools
  login
  start_init
  wait_for 30 agent_started
  [ "$(grep '^mise: ' "$RELEVE_STUB_LOG")" = "$(printf 'mise: %s | cwd: %s\n' "trust $WS/.mise.toml" "$WS" install "$WS")" ]
}

@test "installs the project's tools from a .tool-versions" {
  tools_branch .tool-versions 'jq 1.7.1'
  annotate agent/tools
  login
  start_init
  wait_for 30 agent_started
  [ "$(grep '^mise: ' "$RELEVE_STUB_LOG")" = "$(printf 'mise: %s | cwd: %s\n' "trust $WS/.tool-versions" "$WS" install "$WS")" ]
}

@test "installs the project's tools from a .config/mise.toml" {
  tools_branch .config/mise.toml '[tools]'
  annotate agent/tools
  login
  start_init
  wait_for 30 agent_started
  [ "$(grep '^mise: ' "$RELEVE_STUB_LOG")" = "$(printf 'mise: %s | cwd: %s\n' "trust $WS/.config/mise.toml" "$WS" install "$WS")" ]
}

@test "installs the project's tools from a mise/config.toml" {
  tools_branch mise/config.toml '[tools]'
  annotate agent/tools
  login
  start_init
  wait_for 30 agent_started
  [ "$(grep '^mise: ' "$RELEVE_STUB_LOG")" = "$(printf 'mise: %s | cwd: %s\n' "trust $WS/mise/config.toml" "$WS" install "$WS")" ]
}

@test "installs the project's tools from a .mise/conf.d/node.toml" {
  tools_branch .mise/conf.d/node.toml '[tools]'
  annotate agent/tools
  login
  start_init
  wait_for 30 agent_started
  [ "$(grep '^mise: ' "$RELEVE_STUB_LOG")" = "$(printf 'mise: %s | cwd: %s\n' "trust $WS/.mise/conf.d/node.toml" "$WS" install "$WS")" ]
}

@test "a warm pod installs the profile's tools before its claim, and a session without them runs no install" {
  export RELEVE_TOOLS='aqua:mikefarah/yq@4.54.3 go@1.27.4'
  start_init
  wait_for 30 grep -q '^mise: ' "$RELEVE_STUB_LOG"
  [ ! -e "$WS" ]
  [ "$(grep '^mise: ' "$RELEVE_STUB_LOG")" = "mise: install aqua:mikefarah/yq@4.54.3 go@1.27.4 | cwd: $HOME" ]
  : >"$RELEVE_STUB_LOG"
  annotate agent/new
  login
  wait_for 30 agent_started
  run ! grep '^mise: ' "$RELEVE_STUB_LOG"
}

@test "does not run mise in a project without a mise configuration" {
  annotate agent/new
  login
  start_init
  wait_for 30 agent_started
  run ! grep '^mise: ' "$RELEVE_STUB_LOG"
}

@test "opencode serves on localhost with the gateway's model and a password kept across restarts" {
  opencode_session opencode-web
  annotate
  start_init
  wait_for 30 agent_started
  grep -qx 'agent: opencode serve --hostname 127.0.0.1 --port 4096' "$RELEVE_STUB_LOG"
  pw_file=$HOME/.config/releve/opencode-password
  [ "$(stat -c %a "$pw_file")" = 600 ]
  grep -Eqx '[0-9a-f]{64}' "$pw_file"
  pw=$(cat "$pw_file")
  grep -qx "env: OPENCODE_PASSWORD=$pw" "$RELEVE_STUB_LOG"
  grep -qx 'env: OPENCODE_DISABLE_MODELS_FETCH=1' "$RELEVE_STUB_LOG"
  [ "$(tmux show-environment -g OPENCODE_DISABLE_MODELS_FETCH)" = OPENCODE_DISABLE_MODELS_FETCH=1 ]
  run tmux show-environment -g OPENCODE_PASSWORD
  [ "$status" -ne 0 ]
  [ "$output" = 'unknown variable: OPENCODE_PASSWORD' ]
  cfg=$HOME/.config/opencode/opencode.jsonc
  [ "$(jq -r '.model' "$cfg")" = releve/default ]
  [ "$(jq -r '.providers.releve.settings.baseURL' "$cfg")" = http://gateway.invalid:8080/v1 ]
  [ "$(jq -r '.providers.releve.models.default.modelID' "$cfg")" = local/qwen ]
  [ "$(jq -r '.providers.releve.models.default.name' "$cfg")" = local/qwen ]
  [ "$(jq -c '[.policies[] | [.action, .resource, .effect]]' "$cfg")" = '[["provider.use","*","deny"],["provider.use","releve","allow"]]' ]
  [ -f "$HOME/.claude/skills/handoff/SKILL.md" ]
  [ "$(readlink "$HOME/.config/opencode/plugins/gellee-status.ts")" = /opt/gellee/opencode/gellee-status.ts ]
  [ -f /opt/gellee/opencode/gellee-status.ts ]
  grep -qx 'env: GELLEE_SESSION_START=/opt/gellee/bin/gellee-session-start' "$RELEVE_STUB_LOG"
  [ "$(cat "$HOME/.claude/CLAUDE.md")" = 'global rules' ]
  out=$(GELLEE_STATE=$HOME/state GELLEE_PROJECTS_ROOT=$HOME/projects gellee-session-start --text --dir "$WS")
  printf '%s' "$out" | grep -q 'Start with Task 1\.'
  stop_init
  : >"$RELEVE_STUB_LOG"
  start_init
  wait_for 30 agent_started
  grep -qx "env: OPENCODE_PASSWORD=$pw" "$RELEVE_STUB_LOG"
}

@test "opencode in the terminal: its own server, no password, and the web interface's setup" {
  opencode_session terminal go@1.27.4
  start_init
  wait_for 30 grep -qx "mise: install go@1.27.4 | cwd: $HOME" "$RELEVE_STUB_LOG"
  run ! tmux has-session -t releve
  annotate
  wait_for 30 agent_started
  tmux has-session -t releve
  [ "$(grep '^agent: ' "$RELEVE_STUB_LOG")" = 'agent: opencode --standalone --continue' ]
  grep -qx "cwd: $WS" "$RELEVE_STUB_LOG"
  grep -qx "mise: install | cwd: $WS" "$RELEVE_STUB_LOG"
  run ! grep -q OPENCODE_PASSWORD "$RELEVE_STUB_LOG"
  [ ! -e "$HOME/.config/releve/opencode-password" ]
  grep -qx 'env: OPENCODE_DISABLE_MODELS_FETCH=1' "$RELEVE_STUB_LOG"
  grep -qx 'env: GELLEE_SESSION_START=/opt/gellee/bin/gellee-session-start' "$RELEVE_STUB_LOG"
  grep -qx 'env: GELLEE_MEMORIES_BRANCH=releve/s1' "$RELEVE_STUB_LOG"
  [ "$(jq -r '.providers.releve.models.default.modelID' "$HOME/.config/opencode/opencode.jsonc")" = local/qwen ]
  [ "$(readlink "$HOME/.config/opencode/plugins/gellee-status.ts")" = /opt/gellee/opencode/gellee-status.ts ]
  [ "$(cat "$HOME/.claude/CLAUDE.md")" = 'global rules' ]
  [ "$(cat "$(memory fact.md)")" = 'the fact' ]
  [ "$(session-init password | jq -r '[(.starting // false), (.error | test("releve attach"))] | join(" ")')" = 'false true' ]
}

@test "refuses a branch outside agent/ and clones nothing" {
  annotate main
  run session-init
  [ "$status" -ne 0 ]
  printf '%s' "$output" | grep -q 'invalid branch'
  [ ! -e "$WS" ]
}

@test "exits with an error when the agent's tmux session ends, so the pod restarts it" {
  annotate
  login
  start_init
  wait_for 30 agent_started
  tmux kill-session -t releve
  INIT_STATUS=0
  wait "$INIT_PID" || INIT_STATUS=$?
  INIT_PID=
  [ "$INIT_STATUS" -ne 0 ]
  grep -q "tmux session ended" "$BATS_TEST_TMPDIR/init.log"
}

@test "joins the memory store once: the rules file and the project's memories arrive, only releve/<session> is pushed" {
  main=$(store rev-parse main)
  annotate
  login
  start_init
  wait_for 30 agent_started
  [ "$(cat "$HOME/.claude/CLAUDE.md")" = 'global rules' ]
  [ "$(cat "$(memory fact.md)")" = 'the fact' ]
  [ "$(git -C "$HOME/memories" symbolic-ref --short HEAD)" = releve/s1 ]
  [ "$(store log -1 --format=%s releve/s1)" = 'adopt(releve-s1): 0 files' ]
  [ "$(store rev-parse main)" = "$main" ]
  grep -qx 'env: GELLEE_MEMORIES_BRANCH=releve/s1' "$RELEVE_STUB_LOG"
  grep -qx 'env: GELLEE_MACHINE=releve-s1' "$RELEVE_STUB_LOG"
  [ "$(jq -r '.env.GELLEE_MEMORIES' "$HOME/.claude/settings.json")" = "$HOME/memories" ]
  joined=$(store rev-parse releve/s1)
  stop_init
  : >"$RELEVE_STUB_LOG"
  start_init
  wait_for 30 agent_started
  [ "$(store rev-parse releve/s1)" = "$joined" ]
  run ! grep -q 'warning: sessioninit: \(memory store\|gellee memories\)' "$BATS_TEST_TMPDIR/init.log"
}

@test "flush delivers a new memory to releve/<session> and leaves main alone" {
  main=$(store rev-parse main)
  annotate
  login
  start_init
  wait_for 30 agent_started
  printf 'learned\n' >"$(memory learned.md)"
  printf -- '- [Learned](learned.md) - learned\n' >>"$(memory MEMORY.md)"
  out=$(cd "$WS" && session-init flush)
  [ "$(printf '%s' "$out" | jq -r '.gellee.memories.delivered')" = true ]
  [ "$(store show releve/s1:team/app/learned.md)" = learned ]
  [ "$(store rev-parse main)" = "$main" ]
}

@test "gellee collect, as /handoff runs it, leaves the state repository to the project's own files" {
  main=$(fixture_git -C "$GATE/team/state.git" rev-parse main)
  annotate
  login
  start_init
  wait_for 30 agent_started
  mapfile -t agent_env < <(sed -n 's/^env: \(GELLEE_\)/\1/p' "$RELEVE_STUB_LOG")
  (cd "$WS" && env "${agent_env[@]}" gellee collect)
  printf 'notes\n' >"$WS/notes.private.md"
  out=$(cd "$WS" && session-init flush)
  [ "$(printf '%s' "$out" | jq -r '.gellee.state.delivered')" = true ]
  [ "$(fixture_git -C "$GATE/team/state.git" diff --name-only "$main" main)" = private/team/app/notes.private.md ]
  [ "$(jq -r '.env.GELLEE_COLLECT' "$HOME/.claude/settings.json")" = off ]
}
