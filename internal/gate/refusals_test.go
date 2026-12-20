// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
)

func TestARefusedPushIsLogged(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	f.commitFile(dir, "src/b.txt", "b\n")
	logged := captureLog(t)
	f.refused(dir, "alice/proj", "refs/heads/main", "only refs/heads/agent/t is accepted", "origin", "HEAD:refs/heads/main")
	want := `gate: refused a push to alice/proj: "refs/heads/main: only refs/heads/agent/t is accepted"`
	if got := logged.waitFor(t); got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestAnAcceptedPushLogsNoRefusal(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	logged := captureLog(t)
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	// A refusal that follows is the only line: the log was listening.
	f.refused(dir, "alice/proj", "refs/heads/main", "only refs/heads/agent/t is accepted", "origin", "HEAD:refs/heads/main")
	if got := logged.waitFor(t); strings.Count(got, "gate:") != 1 {
		t.Fatalf("log = %q, want the refused push only", got)
	}
}

// The session names the paths: a line break in one starts no log line.
func TestALoggedPathStaysOnOneLine(t *testing.T) {
	f := newFixture(t)
	dir := f.clone("alice/state")
	f.commitFile(dir, "x\ngate: forged \x1b[2J", "x\n")
	logged := captureLog(t)
	f.refused(dir, "alice/state", "refs/heads/main", "paths outside the project", "origin", "HEAD:refs/heads/main")
	want := `gate: refused a push to alice/state: "refs/heads/main: paths outside the project group/a: x\ngate: forged \x1b[2J"`
	if got := logged.waitFor(t); got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestARequestForAnotherRepositoryIsLogged(t *testing.T) {
	f := newFixture(t)
	logged := captureLog(t)
	if got := status(t, f.url+"/alice/other%0Agate:.git/info/refs"); got != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", got)
	}
	want := `gate: refused a request: "/alice/other\ngate:.git/info/refs: repository not served"`
	if got := logged.waitFor(t); got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

// A client that leaves closes the hook's stderr; the refusal is logged
// all the same.
func TestARefusalIsLoggedWithoutAClient(t *testing.T) {
	f := newFixture(t)
	f.sessionClone()
	old := f.mirrorRef("alice/proj", "refs/heads/agent/t")
	logged := captureLog(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	defer func() { _ = w.Close() }()
	cmd := exec.Command(filepath.Join(f.cfg.HooksDir, "pre-receive"))
	cmd.Dir = f.cfg.MirrorDir("alice/proj")
	cmd.Env = append(gittest.Env(), f.cfg.Environ()...)
	cmd.Stdin = strings.NewReader(old + " " + old + " refs/heads/main\n")
	cmd.Stderr = w
	if err := cmd.Run(); err == nil {
		t.Fatal("the hook accepted a push to main")
	}
	if got := logged.waitFor(t); !strings.Contains(got, "refs/heads/main: only refs/heads/agent/t is accepted") {
		t.Fatalf("log = %q, want the refusal", got)
	}
}
