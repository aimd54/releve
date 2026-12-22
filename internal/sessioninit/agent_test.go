// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"slices"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/session"
)

func TestCommand(t *testing.T) {
	s := session.Session{Name: "s1"}
	rc := Config{Agent: AgentClaude, Interface: InterfaceRemoteControl}
	term := Config{Agent: AgentClaude, Interface: InterfaceTerminal}
	oc := Config{Agent: AgentOpencode, Interface: InterfaceOpencodeWeb, OpencodePort: 4096}
	ocTerm := Config{Agent: AgentOpencode, Interface: InterfaceTerminal, OpencodePort: 4096}
	for _, c := range []struct {
		name   string
		c      Config
		resume bool
		want   string
	}{
		{"claude with remote control", rc, false, "claude --remote-control s1"},
		{"claude with remote control, resumed", rc, true, "claude --continue --remote-control s1"},
		{"claude in the terminal", term, false, "claude"},
		{"claude in the terminal, resumed", term, true, "claude --continue"},
		{"opencode", oc, true, "opencode serve --hostname 127.0.0.1 --port 4096"},
		{"opencode in the terminal", ocTerm, false, "opencode --standalone --continue"},
	} {
		if got := strings.Join(Command(c.c, s, c.resume), " "); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEnv(t *testing.T) {
	s := session.Session{Name: "s1"}
	claude := Config{Home: "/home/session", Agent: AgentClaude, StateRepo: "team/state", MemoryRepo: "team/memories"}
	switches := []string{"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_AUTOUPDATER=1", "ENABLE_CLAUDEAI_MCP_SERVERS=false"}
	if got := Env(claude, s, ""); !slices.Equal(got, append(claude.GelleeEnv(s), switches...)) {
		t.Errorf("claude: %v", got)
	}
	if !slices.Contains(Env(claude, s, ""), "GELLEE_MEMORIES_BRANCH=releve/s1") {
		t.Error("claude: no memory branch")
	}
	noState := Config{Home: "/home/session", Agent: AgentClaude}
	if got := Env(noState, s, ""); !slices.Equal(got, switches) {
		t.Errorf("claude without state: %v", got)
	}
	oc := Config{Home: "/home/session", Agent: AgentOpencode, Interface: InterfaceOpencodeWeb}
	want := []string{"OPENCODE_PASSWORD" + "=pw", "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_DISABLE_AUTOUPDATE=1"}
	if got := Env(oc, s, "pw"); !slices.Equal(got, want) {
		t.Errorf("opencode: %v", got)
	}
	oc.Interface = InterfaceTerminal
	if got := Env(oc, s, ""); !slices.Equal(got, want[1:]) {
		t.Errorf("opencode in the terminal: %v", got)
	}
	ocState := Config{Home: "/home/session", Agent: AgentOpencode, StateRepo: "team/state", GelleeDir: "/opt/gellee"}
	if !slices.Contains(Env(ocState, s, "pw"), "GELLEE_SESSION_START=/opt/gellee/bin/gellee-session-start") {
		t.Errorf("opencode with state: %v", Env(ocState, s, "pw"))
	}
}
