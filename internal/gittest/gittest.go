// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package gittest runs git for tests and serves bare repositories over
// smart HTTP behind Basic authentication, as a forge would.
package gittest

import (
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/cgi" //nolint:gosec // test-only; the handler runs git http-backend with an explicit environment
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Env is the environment of every git command a test runs: no system or
// global configuration, no prompt, fixed identities.
func Env() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=author@example.com",
		"GIT_COMMITTER_NAME=Test Author",
		"GIT_COMMITTER_EMAIL=author@example.com",
	)
}

// Run runs git in dir and returns its trimmed combined output and exit
// code.
func Run(t testing.TB, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // test helper; arguments come from the test
	cmd.Dir = dir
	cmd.Env = Env()
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("git %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return strings.TrimSpace(string(out)), code
}

// Git runs git in dir and fails the test unless it exits 0.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	out, code := Run(t, dir, args...)
	if code != 0 {
		t.Fatalf("git %v: exit %d\n%s", args, code, out)
	}
	return out
}

// Forge serves bare repositories under its root over smart HTTP, to one
// user and token.
type Forge struct {
	t         testing.TB
	root      string
	srv       *httptest.Server
	onRequest atomic.Pointer[func(*http.Request)]
}

// OnRequest makes the forge call fn with every later request that carries
// the credential, before serving it.
func (f *Forge) OnRequest(fn func(*http.Request)) { f.onRequest.Store(&fn) }

// NewForge starts a forge that answers 401 to any request without user
// and token as Basic credentials.
func NewForge(t testing.TB, user, token string) *Forge {
	t.Helper()
	return newForge(t, user, token, (*httptest.Server).Start)
}

// NewTLSForge starts the same forge on https, its certificate signed by
// a CA of its own: see CAFile.
func NewTLSForge(t testing.TB, user, token string) *Forge {
	t.Helper()
	return newForge(t, user, token, (*httptest.Server).StartTLS)
}

// CAFile writes the forge's CA certificate, PEM, and returns its path.
func (f *Forge) CAFile() string {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), "ca.crt")
	block := &pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func newForge(t testing.TB, user, token string, start func(*httptest.Server)) *Forge {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git: %v", err)
	}
	f := &Forge{t: t, root: t.TempDir()}
	backend := &cgi.Handler{
		Path: gitPath,
		Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + f.root, "GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"},
		InheritEnv: []string{"PATH"},
	}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if fn := f.onRequest.Load(); fn != nil {
			(*fn)(r)
		}
		if len(r.TransferEncoding) > 0 {
			// cgi refuses chunks; http-backend reads an unsized body to its end.
			r.TransferEncoding, r.ContentLength = nil, -1
		}
		backend.ServeHTTP(flushWriter{w}, r)
	}))
	start(f.srv)
	t.Cleanup(f.srv.Close)
	return f
}

// flushWriter sends every write at once, so that a client sees the
// server's progress as it happens.
type flushWriter struct{ http.ResponseWriter }

func (w flushWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	if err == nil {
		err = http.NewResponseController(w.ResponseWriter).Flush()
	}
	return n, err
}

// URL is the forge's base URL.
func (f *Forge) URL() string { return f.srv.URL }

// Bare is the directory of repo on the forge.
func (f *Forge) Bare(repo string) string {
	return filepath.Join(f.root, filepath.FromSlash(repo)+".git")
}

// CreateRepo creates repo with one commit on main holding files, and
// each of branches at that commit.
func (f *Forge) CreateRepo(repo string, files map[string]string, branches ...string) {
	f.t.Helper()
	bare := f.Bare(repo)
	Git(f.t, "", "init", "--quiet", "--bare", "--initial-branch=main", bare)
	Git(f.t, bare, "config", "http.receivepack", "true")
	work := f.t.TempDir()
	Git(f.t, work, "init", "--quiet", "--initial-branch=main")
	for p, content := range files {
		full := filepath.Join(work, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	Git(f.t, work, "add", "--all")
	Git(f.t, work, "commit", "--quiet", "-m", "initial")
	Git(f.t, work, "push", "--quiet", bare, "main")
	for _, b := range branches {
		Git(f.t, work, "push", "--quiet", bare, "main:refs/heads/"+b)
	}
}

// Ref is the commit ref points at on the forge, or "" when it does not
// exist.
func (f *Forge) Ref(repo, ref string) string {
	f.t.Helper()
	out, code := Run(f.t, f.Bare(repo), "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if code != 0 {
		return ""
	}
	return out
}

// Advance adds a commit to branch on the forge, as another writer would,
// and returns it.
func (f *Forge) Advance(repo, branch string) string {
	f.t.Helper()
	work := filepath.Join(f.t.TempDir(), "w")
	Git(f.t, "", "clone", "--quiet", "--branch", branch, f.Bare(repo), work)
	Git(f.t, work, "commit", "--quiet", "--allow-empty", "-m", "from another writer")
	Git(f.t, work, "push", "--quiet", "origin", branch)
	return Git(f.t, work, "rev-parse", "HEAD")
}

// Refuse makes the forge refuse every push to ref with reason, as a
// protected branch does.
func (f *Forge) Refuse(repo, ref, reason string) {
	f.t.Helper()
	hook := "#!/bin/sh\nwhile read -r old new ref; do\n" +
		"  if [ \"$ref\" = '" + ref + "' ]; then echo '" + reason + "' >&2; exit 1; fi\n" +
		"done\nexit 0\n"
	if err := os.WriteFile(filepath.Join(f.Bare(repo), "hooks", "pre-receive"), []byte(hook), 0o700); err != nil { //nolint:gosec // a hook must be executable
		f.t.Fatal(err)
	}
}
