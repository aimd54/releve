// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
)

// checkedOut is a session workspace on agent/x, pushed and clean.
func checkedOut(t *testing.T) (*gittest.Forge, string) {
	t.Helper()
	c, f := testWorkspace(t)
	ws, err := PrepareWorkspace(context.Background(), c, appSession)
	if err != nil {
		t.Fatal(err)
	}
	return f, ws
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckWorkIsCleanAfterAClone(t *testing.T) {
	_, ws := checkedOut(t)
	w := CheckWork(context.Background(), ws)
	if !w.Clean() || w.Branch != "agent/x" || len(w.Head) != 40 {
		t.Errorf("work = %+v", w)
	}
}

func TestCheckWorkOnANewBranchWithNoCommitIsClean(t *testing.T) {
	c, _ := testWorkspace(t)
	s := appSession
	s.Branch = "agent/new"
	ws, err := PrepareWorkspace(context.Background(), c, s)
	if err != nil {
		t.Fatal(err)
	}
	if w := CheckWork(context.Background(), ws); !w.Clean() || w.Branch != "agent/new" {
		t.Errorf("work = %+v", w)
	}
}

func TestCheckWorkCountsWhatTheRemoteLacks(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		setup                    func(t *testing.T, f *gittest.Forge, ws string)
		dirty, unpushed, stashes int
	}{
		{"changed file", func(t *testing.T, _ *gittest.Forge, ws string) {
			write(t, filepath.Join(ws, "README.md"), "changed\n")
		}, 1, 0, 0},
		{"untracked file", func(t *testing.T, _ *gittest.Forge, ws string) {
			write(t, filepath.Join(ws, "new.txt"), "new\n")
		}, 1, 0, 0},
		{"ignored file", func(t *testing.T, _ *gittest.Forge, ws string) {
			write(t, filepath.Join(ws, ".git", "info", "exclude"), "*.log\n")
			write(t, filepath.Join(ws, "build.log"), "log\n")
		}, 0, 0, 0},
		{"unpushed commit", func(t *testing.T, _ *gittest.Forge, ws string) {
			sessionGit(t, ws, "commit", "-q", "--allow-empty", "-m", "local")
		}, 0, 1, 0},
		{"commit on another local branch", func(t *testing.T, _ *gittest.Forge, ws string) {
			sessionGit(t, ws, "switch", "-q", "-c", "agent/other")
			sessionGit(t, ws, "commit", "-q", "--allow-empty", "-m", "other")
			sessionGit(t, ws, "switch", "-q", "agent/x")
		}, 0, 1, 0},
		{"detached commit", func(t *testing.T, _ *gittest.Forge, ws string) {
			sessionGit(t, ws, "checkout", "-q", "--detach")
			sessionGit(t, ws, "commit", "-q", "--allow-empty", "-m", "detached")
		}, 0, 1, 0},
		{"stash", func(t *testing.T, _ *gittest.Forge, ws string) {
			write(t, filepath.Join(ws, "README.md"), "stashed\n")
			sessionGit(t, ws, "stash", "-q")
		}, 0, 0, 1},
		{"branch deleted on the forge", func(t *testing.T, f *gittest.Forge, _ string) {
			gittest.Git(t, f.Bare("team/app"), "update-ref", "-d", "refs/heads/agent/x")
		}, 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ws := checkedOut(t)
			tc.setup(t, f, ws)
			w := CheckWork(context.Background(), ws)
			if w.Error != "" || w.Dirty != tc.dirty || w.Unpushed != tc.unpushed || w.Stashes != tc.stashes {
				t.Errorf("work = %+v, want dirty %d unpushed %d stashes %d", w, tc.dirty, tc.unpushed, tc.stashes)
			}
			if w.Clean() != (tc.dirty+tc.unpushed+tc.stashes == 0) {
				t.Errorf("Clean = %v", w.Clean())
			}
		})
	}
}

func TestCheckWorkReportsAFailedFetch(t *testing.T) {
	_, ws := checkedOut(t)
	sessionGit(t, ws, "remote", "set-url", "origin", "file:///nonexistent/team/app.git")
	w := CheckWork(context.Background(), ws)
	if w.Error == "" || w.Clean() {
		t.Errorf("work = %+v, want a fetch error", w)
	}
}
