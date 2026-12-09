// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package local_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/local"
)

func TestRepositoryFromURL(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"git@forge.internal:team/app.git", "team/app"},
		{"git@forge.internal:team/app", "team/app"},
		{"ssh://git@forge.internal:2222/team/app.git", "team/app"},
		{"https://forge.internal/team/app.git", "team/app"},
		{"https://forge.internal/team/app/", "team/app"},
	} {
		got, err := local.RepositoryFromURL(tc.url)
		if err != nil || got != tc.want {
			t.Errorf("RepositoryFromURL(%q) = %q, %v, want %q", tc.url, got, err, tc.want)
		}
	}
	for _, bad := range []string{
		"", "/srv/git/app.git", "https://forge.internal/app.git",
		"https://forge.internal/group/sub/app.git", "git@forge.internal:team/.hidden.git",
	} {
		if got, err := local.RepositoryFromURL(bad); err == nil {
			t.Errorf("RepositoryFromURL(%q) = %q, want an error", bad, got)
		}
	}
}

// checkout makes <root>/work/app on agent/x with origin on the forge.
func checkout(t *testing.T) (root, dir string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root = t.TempDir()
	dir = filepath.Join(root, "work", "app")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	gittest.Git(t, dir, "init", "-q", "-b", "agent/x")
	gittest.Git(t, dir, "remote", "add", "origin", "git@forge.internal:team/app.git")
	gittest.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	return root, dir
}

func TestReadTakesOriginTheBranchAndTheProjectPath(t *testing.T) {
	_, dir := checkout(t)
	want := local.Checkout{Repository: "team/app", Branch: "agent/x", Project: "work/app"}
	for _, d := range []string{dir, filepath.Join(dir, "sub")} {
		got, err := local.Read(context.Background(), d)
		if err != nil || got != want {
			t.Errorf("Read(%s) = %+v, %v, want %+v", d, got, err, want)
		}
	}
}

func TestReadAWorktreeTakesItsMainCheckoutsProject(t *testing.T) {
	root, dir := checkout(t)
	wt := filepath.Join(root, "elsewhere", "wt")
	gittest.Git(t, dir, "worktree", "add", "-q", "-b", "agent/y", wt)
	got, err := local.Read(context.Background(), wt)
	want := local.Checkout{Repository: "team/app", Branch: "agent/y", Project: "work/app"}
	if err != nil || got != want {
		t.Errorf("Read = %+v, %v, want %+v", got, err, want)
	}
}

func TestReadADetachedHeadHasNoBranch(t *testing.T) {
	_, dir := checkout(t)
	gittest.Git(t, dir, "checkout", "-q", "--detach")
	got, err := local.Read(context.Background(), dir)
	if err != nil || got.Branch != "" || got.Repository != "team/app" {
		t.Errorf("Read = %+v, %v", got, err)
	}
}

func TestReadNeedsAnOrigin(t *testing.T) {
	_, dir := checkout(t)
	gittest.Git(t, dir, "remote", "remove", "origin")
	if _, err := local.Read(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "origin") {
		t.Errorf("err = %v", err)
	}
}
