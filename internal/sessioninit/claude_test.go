// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return m
}

// at walks m through keys, each naming an object but the last.
func at(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		o, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = o[k]
	}
	return v
}

// commands lists the hook commands of one event's entries.
func commands(entries any) []string {
	var out []string
	list, _ := entries.([]any)
	for _, e := range list {
		entry, _ := e.(map[string]any)
		inner, _ := entry["hooks"].([]any)
		for _, h := range inner {
			hook, _ := h.(map[string]any)
			out = append(out, fmt.Sprint(hook["command"]))
		}
	}
	return out
}

const ws = "/home/session/projects/team/app"

func TestClaudeStateOnAFreshHome(t *testing.T) {
	b, err := ClaudeState(nil, ws)
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, b)
	if at(m, "hasCompletedOnboarding") != true || at(m, "theme") != "dark" ||
		at(m, "projects", ws, "hasTrustDialogAccepted") != true {
		t.Errorf("first-run state missing:\n%s", b)
	}
}

func TestClaudeStateKeepsWhatIsThere(t *testing.T) {
	in := `{"theme":"light","userID":"u1","projects":{"` + ws + `":{"lastSessionId":"c1"},"/other":{"hasTrustDialogAccepted":false}}}`
	b, err := ClaudeState([]byte(in), ws)
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, b)
	for _, c := range []struct {
		got, want any
	}{
		{at(m, "theme"), "light"},
		{at(m, "userID"), "u1"},
		{at(m, "projects", ws, "lastSessionId"), "c1"},
		{at(m, "projects", ws, "hasTrustDialogAccepted"), true},
		{at(m, "projects", "/other", "hasTrustDialogAccepted"), false},
	} {
		if c.got != c.want {
			t.Errorf("got %v, want %v in\n%s", c.got, c.want, b)
		}
	}
}

func TestClaudeStateRefusesWhatIsNotAnObject(t *testing.T) {
	for _, in := range []string{`[]`, `null`, `{"projects":3}`, `{"projects":{"` + ws + `":"x"}}`} {
		if _, err := ClaudeState([]byte(in), ws); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
}

func TestClaudeResume(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{``, false},
		{`not json`, false},
		{`{"projects":{"` + ws + `":{}}}`, false},
		{`{"projects":{"` + ws + `":{"lastSessionId":""}}}`, false},
		{`{"projects":{"/other":{"lastSessionId":"c1"}}}`, false},
		{`{"projects":{"` + ws + `":{"lastSessionId":"c1"}}}`, true},
	} {
		if got := ClaudeResume([]byte(c.in), ws); got != c.want {
			t.Errorf("%s: got %v, want %v", c.in, got, c.want)
		}
	}
}

func TestClaudeSettingsRegistersEachHookOnce(t *testing.T) {
	in := `{"permissions":{"allow":["Bash(ls)"]},"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/usr/local/bin/other"}]}]}}`
	hooks := []Hook{
		{"SessionStart", "/opt/gellee/bin/gellee-session-start"},
		{"UserPromptSubmit", "/opt/gellee/bin/gellee-prompt"},
	}
	env := map[string]string{"GELLEE_STATE": "/home/session/state"}
	b1, err := ClaudeSettings([]byte(in), hooks, env)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := ClaudeSettings(b1, hooks, env)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Errorf("a second run changed the file:\n%s\n%s", b1, b2)
	}
	m := decode(t, b2)
	if got := commands(at(m, "hooks", "SessionStart")); !slices.Equal(got, []string{"/usr/local/bin/other", "/opt/gellee/bin/gellee-session-start"}) {
		t.Errorf("SessionStart: %v", got)
	}
	if got := commands(at(m, "hooks", "UserPromptSubmit")); !slices.Equal(got, []string{"/opt/gellee/bin/gellee-prompt"}) {
		t.Errorf("UserPromptSubmit: %v", got)
	}
	if at(m, "env", "GELLEE_STATE") != "/home/session/state" {
		t.Errorf("env: %v", at(m, "env"))
	}
	if fmt.Sprint(at(m, "permissions", "allow")) != "[Bash(ls)]" {
		t.Errorf("permissions lost: %v", at(m, "permissions"))
	}
}

func TestClaudeSettingsRefusesAHookThatIsNotAList(t *testing.T) {
	_, err := ClaudeSettings([]byte(`{"hooks":{"SessionStart":"x"}}`), []Hook{{"SessionStart", "/x"}}, nil)
	if err == nil {
		t.Error("no error")
	}
}

func TestCredentialsReady(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{``, false},
		{`garbage`, false},
		{`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0}}`, false},
		{`{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1}}`, true},
	} {
		if got := CredentialsReady([]byte(c.in)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.in, got, c.want)
		}
	}
}
