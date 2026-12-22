// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gate"
	"github.com/aimd54/releve/internal/gittest"
)

// process is what /proc shows of a running process.
type process struct{ args, env []byte }

// processesNaming lists the running processes whose arguments hold s.
func processesNaming(t *testing.T, s string) []process {
	t.Helper()
	dirs, err := filepath.Glob("/proc/[0-9]*")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no process under /proc: %v", err)
	}
	var out []process
	for _, d := range dirs {
		args, err := os.ReadFile(filepath.Join(d, "cmdline"))
		if err != nil || !bytes.Contains(args, []byte(s)) {
			continue
		}
		env, err := os.ReadFile(filepath.Join(d, "environ"))
		if err != nil || len(env) == 0 {
			continue // it ended in between
		}
		out = append(out, process{args, env})
	}
	return out
}

func TestTheCredentialStaysOutOfGitsProcesses(t *testing.T) {
	f := newFixture(t)
	secrets := [][]byte{[]byte(botToken), []byte(base64.StdEncoding.EncodeToString([]byte(botUser + ":" + botToken)))}
	var mu sync.Mutex
	seen := map[string]int{}
	f.forge.OnRequest(func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range processesNaming(t, f.forge.URL()) {
			seen[filepath.Base(r.URL.Path)]++
			for _, s := range secrets {
				if bytes.Contains(p.env, s) || bytes.Contains(p.args, s) {
					t.Errorf("%s %s: %q shows the forge credential", r.Method, r.URL.Path, p.args)
				}
			}
		}
	})
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	mu.Lock()
	defer mu.Unlock()
	for _, req := range []string{"refs", "git-upload-pack", "git-receive-pack"} {
		if seen[req] == 0 {
			t.Errorf("no git process was seen during a %s request: %v", req, seen)
		}
	}
}

// stallFixture is newFixture with a limit on the forge's silence. The
// first request whose path ends in the suffix given to stall is held
// until the test ends; stalled is closed when it arrives.
func stallFixture(t *testing.T, limit string) (f *fixture, stall func(suffix string) (stalled chan struct{})) {
	t.Helper()
	f = newFixtureOn(t, gittest.NewForge(t, botUser, botToken), func(c *gate.Config) { c.StallTimeout = limit })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return f, func(suffix string) chan struct{} {
		stalled := make(chan struct{})
		var taken atomic.Bool
		f.forge.OnRequest(func(r *http.Request) {
			if strings.HasSuffix(r.URL.Path, suffix) && taken.CompareAndSwap(false, true) {
				close(stalled)
				<-release
			}
		})
		return stalled
	}
}

// pushWithin pushes dir's HEAD to the session's branch and fails the test
// when the push has not ended within limit.
func pushWithin(t *testing.T, dir string, limit time.Duration) (string, int) {
	t.Helper()
	type result struct {
		out  string
		code int
	}
	done := make(chan result, 1)
	go func() {
		out, code := gittest.Run(t, dir, "push", "origin", "HEAD:refs/heads/agent/t")
		done <- result{out, code}
	}()
	select {
	case r := <-done:
		return r.out, r.code
	case <-time.After(limit):
		t.Fatalf("the push still runs after %s", limit)
		return "", 0
	}
}

// noGitLeft fails the test when a git process still talks to the forge
// two seconds from now.
func (f *fixture) noGitLeft() {
	f.t.Helper()
	var left []process
	for range 20 {
		if left = processesNaming(f.t, f.forge.URL()); len(left) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.t.Errorf("%d git processes still run, the first %q", len(left), left[0].args)
}

func TestAPushTheForgeNeverAnswersEnds(t *testing.T) {
	f, stall := stallFixture(t, "1s")
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	before := f.mirrorRef("alice/proj", "refs/heads/agent/t")
	stall("/git-receive-pack")
	out, code := pushWithin(t, dir, 20*time.Second)
	if code == 0 || !strings.Contains(out, "Operation too slow") || !strings.Contains(out, "fetch before pushing again") {
		t.Fatalf("push: exit %d\n%s", code, out)
	}
	f.noGitLeft()
	if got := f.mirrorRef("alice/proj", "refs/heads/agent/t"); got != before {
		t.Errorf("mirror agent/t = %q, want it unmoved at %q", got, before)
	}
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
}

func TestAFetchTheForgeNeverAnswersEnds(t *testing.T) {
	f, stall := stallFixture(t, "1s")
	logged := captureLog(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	stall("/info/refs")
	if out, code := pushWithin(t, dir, 20*time.Second); code == 0 {
		t.Fatalf("a push whose fetch got no answer exited 0\n%s", out)
	}
	if !strings.Contains(logged.String(), "Operation too slow") {
		t.Errorf("log lacks git's reason: %q", logged.String())
	}
	f.noGitLeft()
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
}

// A fetch whose client left holds the mirror no longer than the limit on
// the forge's silence: the next push goes through.
func TestAFetchWithoutAClientEndsOnASilentForge(t *testing.T) {
	f, stall := stallFixture(t, "2s")
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	stalled := stall("/info/refs")
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url+"/alice/proj.git/info/refs?service=git-receive-pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-stalled
	leave()
	<-gone
	if out, code := pushWithin(t, dir, 20*time.Second); code != 0 {
		t.Fatalf("push after a client left: exit %d\n%s", code, out)
	}
	if got := f.forge.Ref("alice/proj", "refs/heads/agent/t"); got != head {
		t.Errorf("forge agent/t = %q, want %q", got, head)
	}
	f.noGitLeft()
}

// The limit is on silence: a forge that takes longer but keeps answering
// gets the push through.
func TestASlowForgeThatKeepsAnsweringTakesThePush(t *testing.T) {
	f, _ := stallFixture(t, "2s")
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	hook := "#!/bin/sh\ni=0\nwhile [ $i -lt 20 ]; do echo checking >&2; sleep 0.5; i=$((i+1)); done\n"
	if err := os.WriteFile(filepath.Join(f.forge.Bare("alice/proj"), "hooks", "pre-receive"), []byte(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	if took := time.Since(start); took < 8*time.Second {
		t.Errorf("the push took %s, too short to have outlasted the limit", took)
	}
}

func TestCredentialMain(t *testing.T) {
	dir := t.TempDir()
	token, empty, two := filepath.Join(dir, "token"), filepath.Join(dir, "empty"), filepath.Join(dir, "two")
	writeFile(t, token, "tok\n")
	writeFile(t, empty, "\n")
	writeFile(t, two, "tok\nhost=elsewhere\n")
	for _, c := range []struct {
		name string
		args []string
		code int
		out  string
	}{
		{"get", []string{"bot", token, "get"}, 0, strings.Join([]string{"username", "bot\npassword", "tok\n"}, "=")},
		{"store", []string{"bot", token, "store"}, 0, ""},
		{"erase", []string{"bot", token, "erase"}, 0, ""},
		{"empty file", []string{"bot", empty, "get"}, 1, ""},
		{"two lines", []string{"bot", two, "get"}, 1, ""},
		{"absent file", []string{"bot", filepath.Join(dir, "absent"), "get"}, 1, ""},
		{"no operation", []string{"bot", token}, 2, ""},
	} {
		var out, errOut bytes.Buffer
		if code := gate.CredentialMain(c.args, &out, &errOut); code != c.code || out.String() != c.out {
			t.Errorf("%s: exit %d, output %q; want %d, %q", c.name, code, out.String(), c.code, c.out)
		}
		if (c.code != 0) != (errOut.Len() > 0) {
			t.Errorf("%s: exit %d with stderr %q", c.name, c.code, errOut.String())
		}
	}
}

// The forge may live under a path, and the configured paths may hold
// characters a shell reads.
func TestTheCredentialReachesAForgeUnderAPath(t *testing.T) {
	forge := gittest.NewForge(t, botUser, botToken)
	f := newFixtureOn(t, forge, func(c *gate.Config) {
		c.ForgeURL = forge.URL() + "/alice/"
		c.HooksDir = filepath.Join(filepath.Dir(c.HooksDir), "it's a $(dir)")
		token := filepath.Join(c.HooksDir, "token")
		writeFile(t, token, botToken)
		c.TokenFile = token
	})
	forge.CreateRepo("alice/alice/proj", map[string]string{"README.md": "nested\n"}, "agent/t")
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
}

// TestGitSeesTheSameEnvironmentForFetchAndPush checks the variables the
// gate's git commands inherit: the mirror's fetch and the hook's push
// see PATH, HOME and GIT_SSL_CAINFO, and no other variable of the
// gate's environment.
func TestGitSeesTheSameEnvironmentForFetchAndPush(t *testing.T) {
	forge := gittest.NewTLSForge(t, botUser, botToken)
	t.Setenv("GIT_SSL_CAINFO", forge.CAFile())
	t.Setenv("RELEVE_STRAY", "stray")
	f := newFixtureOn(t, forge)
	want := map[string]string{}
	for _, k := range []string{"PATH", "HOME", "GIT_SSL_CAINFO"} {
		want[k] = os.Getenv(k)
	}
	var mu sync.Mutex
	seen := map[string]int{}
	f.forge.OnRequest(func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		req := filepath.Base(r.URL.Path)
		for _, p := range processesNaming(t, f.forge.URL()) {
			seen[req]++
			env := map[string]string{}
			for _, kv := range bytes.Split(p.env, []byte{0}) {
				if k, v, ok := strings.Cut(string(kv), "="); ok {
					env[k] = v
				}
			}
			for k, v := range want {
				// git puts its exec path in front of PATH.
				if env[k] != v && (k != "PATH" || !strings.HasSuffix(env[k], ":"+v)) {
					t.Errorf("%s: %q has %s=%q, want %q", req, p.args, k, env[k], v)
				}
			}
			if _, ok := env["RELEVE_STRAY"]; ok {
				t.Errorf("%s: %q inherits RELEVE_STRAY", req, p.args)
			}
		}
	})
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	mu.Lock()
	defer mu.Unlock()
	for _, req := range []string{"refs", "git-upload-pack", "git-receive-pack"} {
		if seen[req] == 0 {
			t.Errorf("no git process was seen during a %s request: %v", req, seen)
		}
	}
}

// A fetch that arrives while the forge holds a push it accepted waits
// for the push: the push ends accepted and the mirror holds what the
// forge does.
func TestAFetchDuringAPushWaitsForIt(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	accepted := filepath.Join(t.TempDir(), "accepted")
	hook := "#!/bin/sh\n: > '" + accepted + "'\ni=0\nwhile [ $i -lt 6 ]; do echo waiting >&2; sleep 0.5; i=$((i+1)); done\n"
	if err := os.WriteFile(filepath.Join(f.forge.Bare("alice/proj"), "hooks", "post-receive"), []byte(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	fetched := make(chan int, 1)
	go func() {
		for range 200 {
			if _, err := os.Stat(accepted); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		resp, err := http.Get(f.url + "/alice/proj.git/info/refs?service=git-upload-pack")
		if err != nil {
			fetched <- 0
			return
		}
		_ = resp.Body.Close()
		fetched <- resp.StatusCode
	}()
	out, code := pushWithin(t, dir, 30*time.Second)
	if code != 0 || !strings.Contains(out, "gate: the forge accepted the push") {
		t.Fatalf("push: exit %d\n%s", code, out)
	}
	if status := <-fetched; status != http.StatusOK {
		t.Errorf("the fetch during the push got status %d", status)
	}
	for name, got := range map[string]string{
		"forge":  f.forge.Ref("alice/proj", "refs/heads/agent/t"),
		"mirror": f.mirrorRef("alice/proj", "refs/heads/agent/t"),
	} {
		if got != head {
			t.Errorf("%s agent/t = %q, want %q", name, got, head)
		}
	}
}
