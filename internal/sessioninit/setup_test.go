// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/session"
)

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return decode(t, b)
}

func TestSetupClaudeWritesStateSettingsAndSkill(t *testing.T) {
	c := Config{Home: t.TempDir(), StateRepo: "team/state", MemoryRepo: "team/memories", GelleeDir: "/opt/gellee"}
	for range 2 {
		if err := SetupClaude(c, session.Session{Name: "s1"}, ws); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(c.Home, ".claude.json")
	if m := readJSON(t, state); at(m, "projects", ws, "hasTrustDialogAccepted") != true {
		t.Errorf("workspace not trusted: %v", m)
	}
	settings := filepath.Join(c.Home, ".claude", "settings.json")
	m := readJSON(t, settings)
	if got := commands(at(m, "hooks", "SessionStart")); len(got) != 1 || got[0] != "/opt/gellee/bin/gellee-session-start" {
		t.Errorf("SessionStart: %v", got)
	}
	if got := commands(at(m, "hooks", "UserPromptSubmit")); len(got) != 1 || got[0] != "/opt/gellee/bin/gellee-prompt" {
		t.Errorf("UserPromptSubmit: %v", got)
	}
	if at(m, "env", "GELLEE_PROJECTS_ROOT") != filepath.Join(c.Home, "projects") {
		t.Errorf("env: %v", at(m, "env"))
	}
	if at(m, "env", "GELLEE_MEMORIES_BRANCH") != "releve/s1" || at(m, "env", "GELLEE_MACHINE") != "releve-s1" {
		t.Errorf("env: %v", at(m, "env"))
	}
	for _, p := range []string{state, settings} {
		if got := mode(t, p); got != 0o600 {
			t.Errorf("%s: mode %v", p, got)
		}
	}
	if got, err := os.Readlink(filepath.Join(c.Home, ".claude", "skills", "handoff")); err != nil || got != "/opt/gellee/skills/handoff" {
		t.Errorf("skill link: %q, %v", got, err)
	}
}

func TestSetupClaudeWithoutStateWritesOnlyTheFirstRunState(t *testing.T) {
	c := Config{Home: t.TempDir(), GelleeDir: "/opt/gellee"}
	if err := SetupClaude(c, session.Session{Name: "s1"}, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Home, ".claude.json")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(c.Home, ".claude", "settings.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("settings.json written without a state repository: %v", err)
	}
}

func TestSetupOpencodeKeepsItsPassword(t *testing.T) {
	c := Config{
		Home: t.TempDir(), Agent: AgentOpencode, Interface: InterfaceOpencodeWeb, StateRepo: "team/state", GelleeDir: "/opt/gellee",
		ModelGateway: "http://gateway.invalid:8080/v1", ModelName: "local/qwen", ModelContext: 131072, ModelOutput: 16384,
	}
	p1, err := SetupOpencode(c)
	if err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(c.Home, ".config", "opencode", "plugins", "gellee-status.ts")
	if got, err := os.Readlink(plugin); err != nil || got != "/opt/gellee/opencode/gellee-status.ts" {
		t.Errorf("plugin link: %q, %v", got, err)
	}
	p2, err := SetupOpencode(c)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidPassword(p1) || p1 != p2 {
		t.Errorf("passwords %q and %q", p1, p2)
	}
	file := filepath.Join(c.Home, ".config", "releve", "opencode-password")
	if got := mode(t, file); got != 0o600 {
		t.Errorf("password file mode %v", got)
	}
	if got := mode(t, filepath.Dir(file)); got != 0o700 {
		t.Errorf("password directory mode %v", got)
	}
	cfg := filepath.Join(c.Home, ".config", "opencode", "opencode.jsonc")
	if m := readJSON(t, cfg); at(m, "providers", "releve", "models", "default", "modelID") != "local/qwen" {
		t.Errorf("config: %v", m)
	}
	if got := mode(t, cfg); got != 0o600 {
		t.Errorf("config mode %v", got)
	}
	if _, err := os.Lstat(filepath.Join(c.Home, ".claude", "skills", "handoff")); err != nil {
		t.Errorf("skill link: %v", err)
	}
}

func TestSetupOpencodeInTheTerminalMakesNoPassword(t *testing.T) {
	c := Config{
		Home: t.TempDir(), Agent: AgentOpencode, Interface: InterfaceTerminal, StateRepo: "team/state", GelleeDir: "/opt/gellee",
		ModelGateway: "http://gateway.invalid:8080/v1", ModelName: "local/qwen", ModelContext: 131072, ModelOutput: 16384,
	}
	p, err := SetupOpencode(c)
	if err != nil || p != "" {
		t.Errorf("password %q, %v, want none", p, err)
	}
	if _, err := os.Lstat(c.OpencodePasswordFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("password file: %v, want none", err)
	}
	if m := readJSON(t, filepath.Join(c.Home, ".config", "opencode", "opencode.jsonc")); at(m, "model") != "releve/default" {
		t.Errorf("config: %v", m)
	}
	plugin := filepath.Join(c.Home, ".config", "opencode", "plugins", "gellee-status.ts")
	if got, err := os.Readlink(plugin); err != nil || got != "/opt/gellee/opencode/gellee-status.ts" {
		t.Errorf("plugin link: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(c.Home, ".claude", "skills", "handoff")); err != nil {
		t.Errorf("skill link: %v", err)
	}
}

func TestSetupClaudeReplacesALinkToAnotherSkill(t *testing.T) {
	c := Config{Home: t.TempDir(), StateRepo: "team/state", GelleeDir: "/opt/gellee"}
	link := filepath.Join(c.Home, ".claude", "skills", "handoff")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/old/gellee/skills/handoff", link); err != nil {
		t.Fatal(err)
	}
	if err := SetupClaude(c, session.Session{Name: "s1"}, ws); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "/opt/gellee/skills/handoff" {
		t.Errorf("skill link: %q, %v", got, err)
	}
}

func TestSetupClaudeKeepsADirectoryAtTheSkillPath(t *testing.T) {
	c := Config{Home: t.TempDir(), StateRepo: "team/state", GelleeDir: "/opt/gellee"}
	dir := filepath.Join(c.Home, ".claude", "skills", "handoff")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetupClaude(c, session.Session{Name: "s1"}, ws); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		t.Errorf("the directory at the skill path was replaced: %v, %v", fi, err)
	}
}

func TestSetupOpencodeRefusesACorruptPassword(t *testing.T) {
	c := Config{Home: t.TempDir(), Agent: AgentOpencode, Interface: InterfaceOpencodeWeb, ModelGateway: "http://g.invalid", ModelName: "m", ModelContext: 1, ModelOutput: 1}
	file := filepath.Join(c.Home, ".config", "releve", "opencode-password")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupOpencode(c); err == nil {
		t.Error("no error")
	}
}

// claudeSave does what Claude Code does to save ~/.claude.json once it
// holds its lock and has read the file: it adds key to what it read,
// renames the result over the file and releases the lock.
func claudeSave(t *testing.T, state string, read []byte, key string) {
	t.Helper()
	m := decode(t, read)
	m[key] = map[string]any{"accountUuid": "a1"}
	out, err := marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(state, out, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(state + ".lock"); err != nil {
		t.Fatal(err)
	}
}

func TestSetupClaudeWaitsForClaudeCodesLock(t *testing.T) {
	c := Config{Home: t.TempDir()}
	state := filepath.Join(c.Home, ".claude.json")
	if err := os.WriteFile(state, []byte(`{"numStartups": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Claude Code takes its lock and reads the file under it.
	if err := os.Mkdir(state+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	read, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- SetupClaude(c, session.Session{Name: "s1"}, ws) }()
	select {
	case err := <-done:
		done <- err
	case <-time.After(500 * time.Millisecond):
	}
	claudeSave(t, state, read, "oauthAccount")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m := readJSON(t, state)
	if at(m, "oauthAccount", "accountUuid") != "a1" {
		t.Errorf("Claude Code's save lost: %v", m)
	}
	if at(m, "hasCompletedOnboarding") != true || at(m, "projects", ws, "hasTrustDialogAccepted") != true {
		t.Errorf("first-run state lost: %v", m)
	}
	if _, err := os.Stat(state + ".lock"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock left behind: %v", err)
	}
}

func TestSetupClaudeTakesOverAStaleLock(t *testing.T) {
	c := Config{Home: t.TempDir()}
	lock := filepath.Join(c.Home, ".claude.json.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if err := SetupClaude(c, session.Session{Name: "s1"}, ws); err != nil {
		t.Fatal(err)
	}
	if m := readJSON(t, filepath.Join(c.Home, ".claude.json")); at(m, "hasCompletedOnboarding") != true {
		t.Errorf("first-run state not written: %v", m)
	}
	if _, err := os.Stat(lock); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock left behind: %v", err)
	}
}

func TestSetupClaudeGivesUpOnAHeldLock(t *testing.T) {
	defer func(d time.Duration) { lockWait = d }(lockWait)
	lockWait = 200 * time.Millisecond
	c := Config{Home: t.TempDir()}
	lock := filepath.Join(c.Home, ".claude.json.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetupClaude(c, session.Session{Name: "s1"}, ws); err == nil {
		t.Fatal("no error while Claude Code holds the lock")
	}
	if _, err := os.Stat(filepath.Join(c.Home, ".claude.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("~/.claude.json written under another holder's lock: %v", err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Errorf("another holder's lock removed: %v", err)
	}
}
