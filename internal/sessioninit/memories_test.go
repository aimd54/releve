// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/session"
)

// memoryConfig returns a configuration whose forge is a directory of
// bare repositories holding team/memories, and a stub gellee.
func memoryConfig(t *testing.T) (Config, string) {
	t.Helper()
	home, forge, gellee := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	stub(t, filepath.Join(gellee, "bin"), "gellee")
	seed := t.TempDir()
	gittest.Git(t, seed, "init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(seed, "global"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(seed, "global", "CLAUDE.md"), "rules\n")
	gittest.Git(t, seed, "add", ".")
	gittest.Git(t, seed, "commit", "-q", "-m", "seed")
	gittest.Git(t, "", "clone", "-q", "--bare", seed, filepath.Join(forge, "team", "memories.git"))
	return Config{
		Home: home, ForgeURL: "file://" + forge, GelleeDir: gellee,
		StateRepo: "team/state", MemoryRepo: "team/memories",
	}, filepath.Join(gellee, "bin")
}

func TestPrepareMemoriesClonesAndJoinsOnce(t *testing.T) {
	c, stubDir := memoryConfig(t)
	s := session.Session{Name: "s1"}
	if err := PrepareMemories(context.Background(), c, s); err != nil {
		t.Fatal(err)
	}
	if got, err := git(context.Background(), c.MemoryDir(), "symbolic-ref", "refs/remotes/origin/HEAD"); err != nil || got != "refs/remotes/origin/main" {
		t.Errorf("origin/HEAD = %q, %v: gellee reads the store's default branch from it", got, err)
	}
	want := "memories\nadopt\n--apply\n" + strings.Join(c.MemoryFlags(s), "\n") + "\n"
	if got := readFile(t, filepath.Join(stubDir, "args")); got != want {
		t.Errorf("gellee args = %q\nwant %q", got, want)
	}
	if fi, err := os.Stat(filepath.Join(c.Home, ".claude")); err != nil || !fi.IsDir() {
		t.Errorf("~/.claude: %v", err)
	}
	// gellee records the join; a later start leaves the clone alone.
	if err := os.MkdirAll(filepath.Join(c.MemoryDir(), ".git", "gellee"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(c.MemoryDir(), ".git", "gellee", "synced"), "0123\n")
	if err := os.Remove(filepath.Join(stubDir, "args")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareMemories(context.Background(), c, s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stubDir, "args")); !os.IsNotExist(err) {
		t.Errorf("gellee ran again on a joined clone: %v", err)
	}
}

func TestPrepareMemoriesRetriesAJoinThatFailed(t *testing.T) {
	c, stubDir := memoryConfig(t)
	s := session.Session{Name: "s1"}
	t.Setenv("STUB_CODE", "1")
	t.Setenv("STUB_ERR", "the remote did not answer")
	err := PrepareMemories(context.Background(), c, s)
	if err == nil || !strings.Contains(err.Error(), "the remote did not answer") {
		t.Fatalf("err = %v, want gellee's message", err)
	}
	t.Setenv("STUB_CODE", "0")
	if err := PrepareMemories(context.Background(), c, s); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(readFile(t, filepath.Join(stubDir, "args")), "memories\nadopt\n--apply\n") {
		t.Error("the join was not retried on the existing clone")
	}
}

func TestPrepareMemoriesWithoutAStoreDoesNothing(t *testing.T) {
	c, stubDir := memoryConfig(t)
	c.MemoryRepo = ""
	if err := PrepareMemories(context.Background(), c, session.Session{Name: "s1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.MemoryDir()); !os.IsNotExist(err) {
		t.Errorf("memory dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stubDir, "args")); !os.IsNotExist(err) {
		t.Errorf("gellee ran: %v", err)
	}
}
