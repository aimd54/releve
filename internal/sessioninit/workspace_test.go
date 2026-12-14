// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/session"
)

var appSession = session.Session{Repository: "team/app", Branch: "agent/x", Name: "s1", Project: "team/app"}

// testWorkspace gives a session HOME and a forge reached through
// file://: team/app with main and agent/x one commit ahead.
func testWorkspace(t *testing.T) (Config, *gittest.Forge) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := gittest.NewForge(t, "u", "p")
	f.CreateRepo("team/app", map[string]string{"README.md": "app\n"}, "agent/x")
	f.Advance("team/app", "agent/x")
	gittest.Git(t, f.Bare("team/app"), "config", "uploadpack.allowFilter", "true")
	c := Config{
		Home: home, Agent: AgentClaude, Interface: InterfaceTerminal,
		ForgeURL:    "https://forge.invalid",
		GateURL:     "file://" + filepath.Dir(filepath.Dir(f.Bare("team/app"))),
		StateBranch: "main", GelleeDir: "/opt/gellee", Poll: 10 * time.Millisecond,
		AuthorName: "Ada Author", AuthorEmail: "ada@example.com",
		CommitterName: "releve bot", CommitterEmail: "bot@forge.invalid",
	}
	if err := SetupGit(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c, f
}

// sessionGit runs git as the session does: its HOME's configuration.
func sessionGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSetupGitConfiguresIdentityAndGate(t *testing.T) {
	c, _ := testWorkspace(t)
	if err := SetupGit(context.Background(), c); err != nil {
		t.Fatalf("a second run: %v", err)
	}
	for key, want := range map[string]string{
		"user.email":                       "ada@example.com",
		"author.name":                      "Ada Author",
		"author.email":                     "ada@example.com",
		"committer.name":                   "releve bot",
		"committer.email":                  "bot@forge.invalid",
		"commit.gpgsign":                   "false",
		"tag.gpgsign":                      "false",
		"core.hookspath":                   c.HooksDir(),
		"push.autosetupremote":             "true",
		"url." + c.GateURL + "/.insteadof": "https://forge.invalid/",
	} {
		if got := sessionGit(t, c.Home, "config", "--global", "--get", key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestSetupGitDropsAnEarlierGateURL(t *testing.T) {
	c, _ := testWorkspace(t)
	old := c.GateURL
	c.GateURL = "https://gate.invalid"
	if err := SetupGit(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	got := sessionGit(t, c.Home, "config", "--global", "--get-regexp", `^url\..*\.insteadof$`)
	if want := "url.https://gate.invalid/.insteadof https://forge.invalid/"; got != want {
		t.Fatalf("insteadOf rules after the gate moved from %s:\n%s\nwant only %q", old, got, want)
	}
}

func TestCommitsCarryAuthorCommitterAndOneSignoff(t *testing.T) {
	testWorkspace(t)
	repo := t.TempDir()
	sessionGit(t, repo, "init", "--quiet")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionGit(t, repo, "add", "a.txt")
	for _, args := range [][]string{
		{"commit", "--quiet", "-m", "feat: one"},
		{"commit", "--quiet", "--allow-empty", "-s", "-m", "feat: two"},
	} {
		sessionGit(t, repo, args...)
		if got := sessionGit(t, repo, "log", "-1", "--format=%an <%ae>|%cn <%ce>"); got != "Ada Author <ada@example.com>|releve bot <bot@forge.invalid>" {
			t.Errorf("%v: identities %q", args, got)
		}
		if got := sessionGit(t, repo, "log", "-1", "--format=%(trailers:key=Signed-off-by,valueonly)"); got != "Ada Author <ada@example.com>" {
			t.Errorf("%v: sign-off %q", args, got)
		}
	}
}

func TestCommitsByAnotherAuthorCarryNoSignoff(t *testing.T) {
	testWorkspace(t)
	repo := t.TempDir()
	sessionGit(t, repo, "init", "--quiet")
	other := "Teammate <t@example.com>"
	for _, args := range [][]string{
		{"commit", "--quiet", "--allow-empty", "-s", "--author", other, "-m", "feat: theirs"},
		{"commit", "--quiet", "--allow-empty", "--author", other, "-m", "feat: also theirs"},
		{"commit", "--quiet", "--amend", "--allow-empty", "-m", "feat: reworded"},
	} {
		sessionGit(t, repo, args...)
		if got := sessionGit(t, repo, "log", "-1", "--format=%an <%ae>"); got != other {
			t.Fatalf("%v: author %q, want %q", args, got, other)
		}
		if got := sessionGit(t, repo, "log", "-1", "--format=%(trailers:key=Signed-off-by,valueonly)"); got != "" {
			t.Errorf("%v: sign-off %q, want none", args, got)
		}
		if got := sessionGit(t, repo, "log", "-1", "--format=%s"); !strings.HasPrefix(got, "feat: ") {
			t.Errorf("%v: subject %q lost", args, got)
		}
	}
}

func TestPrepareWorkspaceClonesTheBranchPartially(t *testing.T) {
	c, f := testWorkspace(t)
	ctx := context.Background()
	ws, err := PrepareWorkspace(ctx, c, appSession)
	if err != nil {
		t.Fatal(err)
	}
	if ws != c.Workspace(appSession) {
		t.Errorf("workspace %s", ws)
	}
	for _, check := range [][2]string{
		{sessionGit(t, ws, "rev-parse", "HEAD"), f.Ref("team/app", "refs/heads/agent/x")},
		{sessionGit(t, ws, "rev-parse", "--abbrev-ref", "HEAD"), "agent/x"},
		{sessionGit(t, ws, "rev-parse", "--abbrev-ref", "@{upstream}"), "origin/agent/x"},
		{sessionGit(t, ws, "config", "remote.origin.url"), "https://forge.invalid/team/app.git"},
		{sessionGit(t, ws, "config", "remote.origin.promisor"), "true"},
		{sessionGit(t, ws, "config", "remote.origin.partialclonefilter"), "blob:none"},
	} {
		if check[0] != check[1] {
			t.Errorf("got %q, want %q", check[0], check[1])
		}
	}
	if _, err := os.Stat(ws + ".partial"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("partial clone left behind: %v", err)
	}
	sessionGit(t, ws, "commit", "--quiet", "--allow-empty", "-m", "feat: x")
	sessionGit(t, ws, "push", "--quiet")
	if got, want := f.Ref("team/app", "refs/heads/agent/x"), sessionGit(t, ws, "rev-parse", "HEAD"); got != want {
		t.Errorf("forge holds %s after the push, want %s", got, want)
	}
}

func TestPrepareWorkspaceStartsANewBranchFromTheDefault(t *testing.T) {
	c, f := testWorkspace(t)
	s := appSession
	s.Branch = "agent/new"
	ws, err := PrepareWorkspace(context.Background(), c, s)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sessionGit(t, ws, "rev-parse", "HEAD"), f.Ref("team/app", "refs/heads/main"); got != want {
		t.Errorf("HEAD %s, want main %s", got, want)
	}
	if got := sessionGit(t, ws, "rev-parse", "--abbrev-ref", "HEAD"); got != "agent/new" {
		t.Errorf("branch %s", got)
	}
	sessionGit(t, ws, "push", "--quiet")
	if got, want := f.Ref("team/app", "refs/heads/agent/new"), sessionGit(t, ws, "rev-parse", "HEAD"); got != want {
		t.Errorf("forge holds %q for agent/new, want %s", got, want)
	}
}

func TestPrepareWorkspaceResumesWithoutTheForge(t *testing.T) {
	c, f := testWorkspace(t)
	ctx := context.Background()
	ws, err := PrepareWorkspace(ctx, c, appSession)
	if err != nil {
		t.Fatal(err)
	}
	sessionGit(t, ws, "commit", "--quiet", "--allow-empty", "-m", "feat: local")
	local := sessionGit(t, ws, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(ws, "draft.txt"), []byte("draft\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.Bare("team/app")); err != nil {
		t.Fatal(err)
	}
	again, err := PrepareWorkspace(ctx, c, appSession)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if again != ws || sessionGit(t, ws, "rev-parse", "HEAD") != local {
		t.Error("the workspace was not kept")
	}
	if _, err := os.Stat(filepath.Join(ws, "draft.txt")); err != nil {
		t.Errorf("untracked work lost: %v", err)
	}
}

func TestPrepareWorkspaceRefusesAnotherRepository(t *testing.T) {
	c, _ := testWorkspace(t)
	ws := c.Workspace(appSession)
	if err := os.MkdirAll(ws, 0o750); err != nil {
		t.Fatal(err)
	}
	sessionGit(t, ws, "init", "--quiet")
	sessionGit(t, ws, "remote", "add", "origin", "https://forge.invalid/other/repo.git")
	_, err := PrepareWorkspace(context.Background(), c, appSession)
	if err == nil || !strings.Contains(err.Error(), "holds https://forge.invalid/other/repo.git") {
		t.Errorf("err = %v", err)
	}
}

func TestPrepareWorkspaceLeavesNothingAfterAFailedClone(t *testing.T) {
	c, _ := testWorkspace(t)
	s := appSession
	s.Repository = "team/missing"
	if _, err := PrepareWorkspace(context.Background(), c, s); err == nil {
		t.Fatal("no error")
	}
	for _, p := range []string{c.Workspace(s), c.Workspace(s) + ".partial"} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestPrepareStateClonesThenUpdates(t *testing.T) {
	c, f := testWorkspace(t)
	f.CreateRepo("team/state", map[string]string{"config": "roots=team\n", "team/app.md": "status\n"})
	c.StateRepo = "team/state"
	ctx := context.Background()
	var warnings []string
	warn := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
	if err := PrepareState(ctx, c, warn); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.StateDir(), "team", "app.md")); err != nil {
		t.Errorf("status file: %v", err)
	}
	if fi, err := os.Stat(c.ProjectsRoot()); err != nil || !fi.IsDir() {
		t.Errorf("projects root: %v", err)
	}
	next := f.Advance("team/state", "main")
	if err := PrepareState(ctx, c, warn); err != nil {
		t.Fatal(err)
	}
	if got := sessionGit(t, c.StateDir(), "rev-parse", "HEAD"); got != next {
		t.Errorf("state at %s, want %s", got, next)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings: %v", warnings)
	}
	if err := os.RemoveAll(f.Bare("team/state")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareState(ctx, c, warn); err != nil {
		t.Fatalf("an unreachable remote is a warning: %v", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "could not be updated") {
		t.Errorf("warnings: %v", warnings)
	}
}
