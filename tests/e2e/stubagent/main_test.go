// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandlerNeedsOpencodesPassword(t *testing.T) {
	h := handler("s3cret")
	for _, c := range []struct {
		user, pass string
		auth       bool
		want       int
	}{
		{"opencode", "s3cret", true, http.StatusOK},
		{"opencode", "wrong", true, http.StatusUnauthorized},
		{"other", "s3cret", true, http.StatusUnauthorized},
		{"", "", false, http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if c.auth {
			req.SetBasicAuth(c.user, c.pass)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s/%s: %d, want %d", c.user, c.pass, rec.Code, c.want)
		}
		if c.want == http.StatusOK && rec.Body.String() != "releve e2e stub\n" {
			t.Errorf("body %q", rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("opencode", "")
	handler("").ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("an empty password let a request in: %d", rec.Code)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitOnceCommitsTheFileOnce(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
	t.Setenv("GIT_AUTHOR_NAME", "a")
	t.Setenv("GIT_AUTHOR_EMAIL", "a@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "a")
	t.Setenv("GIT_COMMITTER_EMAIL", "a@example.invalid")
	gitOut(t, dir, "init", "-q", "-b", "agent/x")
	gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	if err := commitOnce(dir); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, dir, "log", "-1", "--format=%s"); got != "test: e2e stub commit" {
		t.Errorf("last commit %q", got)
	}
	if got := gitOut(t, dir, "show", "HEAD:e2e-stub.txt"); got != "stub" {
		t.Errorf("file %q", got)
	}
	if err := commitOnce(dir); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, dir, "rev-list", "--count", "HEAD"); got != "2" {
		t.Errorf("%s commits after a second run, want 2", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "e2e-stub.txt")); err != nil {
		t.Error(err)
	}
}
