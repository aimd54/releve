// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gate"
	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/session"
)

const (
	botUser  = "releve-bot"
	botToken = "fg-secret"
)

var gateBin string

func TestMain(m *testing.M) { os.Exit(runMain(m)) }

func runMain(m *testing.M) int {
	dir, err := os.MkdirTemp("", "releve-gate-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	gateBin = filepath.Join(dir, "releve-gate")
	build := exec.Command("go", "build", "-o", gateBin, "github.com/aimd54/releve/cmd/releve-gate")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build releve-gate:", err)
		return 1
	}
	// The gate's own git commands, and the hook they start, read HOME:
	// give them an empty one, so no user configuration applies.
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for k, v := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": home, "GIT_CONFIG_NOSYSTEM": "1"} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	return m.Run()
}

type fixture struct {
	t     *testing.T
	forge *gittest.Forge
	cfg   gate.Config
	gate  *gate.Handler
	url   string
}

// logBuffer holds log lines and can be read while the gate writes them.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor returns the log once it ends with a line, or fails after ten
// seconds without one.
func (b *logBuffer) waitFor(t *testing.T) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s := b.String(); strings.HasSuffix(s, "\n") {
			return strings.TrimSuffix(s, "\n")
		}
	}
	t.Fatalf("nothing was logged: %q", b.String())
	return ""
}

// captureLog sends the standard logger's lines, without timestamps, to
// the returned buffer until t ends.
func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	var buf logBuffer
	w, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(w); log.SetFlags(flags) })
	return &buf
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeAnnotations(t *testing.T, path string, a map[string]string) {
	t.Helper()
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%q\n", k, a[k])
	}
	writeFile(t, path, b.String())
}

func sessionAnnotations() map[string]string {
	return map[string]string{
		session.KeyRepository: "alice/proj",
		session.KeyBranch:     "agent/t",
		session.KeyName:       "s1",
		session.KeyProject:    "group/a",
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureOn(t, gittest.NewForge(t, botUser, botToken))
}

// newFixtureOn is newFixture with the given forge and configuration edits.
func newFixtureOn(t *testing.T, forge *gittest.Forge, edit ...func(*gate.Config)) *fixture {
	t.Helper()
	forge.CreateRepo("alice/proj", map[string]string{"README.md": "proj\n", "src/a.txt": "a\n"}, "agent/t")
	forge.CreateRepo("alice/other", map[string]string{"README.md": "other\n"}, "agent/t")
	forge.CreateRepo("alice/state", map[string]string{
		"group/a.md":                      "status a\n",
		"group/b.md":                      "status b\n",
		"private/group/a/plan.private.md": "plan a\n",
		"private/group/b/plan.private.md": "plan b\n",
	})
	forge.CreateRepo("alice/memories", map[string]string{"global/rules.md": "rules\n"})
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	writeFile(t, token, botToken+"\n")
	cfg := gate.Config{
		Listen:          "127.0.0.1:0",
		Root:            filepath.Join(dir, "mirrors"),
		HooksDir:        filepath.Join(dir, "hooks"),
		AnnotationsFile: filepath.Join(dir, "annotations"),
		ForgeURL:        forge.URL(),
		ForgeUser:       botUser,
		TokenFile:       token,
		StateRepo:       "alice/state",
		StateBranch:     "main",
		MemoryRepo:      "alice/memories",
	}
	for _, e := range edit {
		e(&cfg)
	}
	writeAnnotations(t, cfg.AnnotationsFile, sessionAnnotations())
	if err := gate.PrepareHooks(cfg.HooksDir, gateBin); err != nil {
		t.Fatal(err)
	}
	h, err := gate.NewHandler(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &fixture{t: t, forge: forge, cfg: cfg, gate: h, url: srv.URL}
}

// clone clones repo through the gate, with no credential.
func (f *fixture) clone(repo string, args ...string) string {
	f.t.Helper()
	dir := filepath.Join(f.t.TempDir(), "w")
	cmd := append(append([]string{"clone", "--quiet"}, args...), f.url+"/"+repo+".git", dir)
	gittest.Git(f.t, "", cmd...)
	return dir
}

// sessionClone clones the session's repository and checks out its branch.
func (f *fixture) sessionClone() string {
	f.t.Helper()
	dir := f.clone("alice/proj")
	gittest.Git(f.t, dir, "switch", "--quiet", "agent/t")
	return dir
}

func (f *fixture) commitFile(dir, path, content string) string {
	f.t.Helper()
	writeFile(f.t, filepath.Join(dir, filepath.FromSlash(path)), content)
	gittest.Git(f.t, dir, "add", "--all")
	gittest.Git(f.t, dir, "commit", "--quiet", "-m", "change "+path)
	return gittest.Git(f.t, dir, "rev-parse", "HEAD")
}

func (f *fixture) mirrorRef(repo, ref string) string {
	f.t.Helper()
	out, code := gittest.Run(f.t, f.cfg.MirrorDir(repo), "rev-parse", "--verify", "--quiet", ref)
	if code != 0 {
		return ""
	}
	return out
}

// pushed asserts that a push exited 0 and that the forge's ref is head.
func (f *fixture) pushed(dir, repo, ref, head string, args ...string) {
	f.t.Helper()
	out, code := gittest.Run(f.t, dir, append([]string{"push"}, args...)...)
	if code != 0 {
		f.t.Fatalf("push %v: exit %d\n%s", args, code, out)
	}
	if got := f.forge.Ref(repo, ref); got != head {
		f.t.Fatalf("forge %s %s = %q, want %q", repo, ref, got, head)
	}
}

// refused asserts that a push exited non-zero with want in its output,
// and that the forge's ref did not move.
func (f *fixture) refused(dir, repo, ref, want string, args ...string) {
	f.t.Helper()
	before := f.forge.Ref(repo, ref)
	out, code := gittest.Run(f.t, dir, append([]string{"push"}, args...)...)
	if code == 0 {
		f.t.Fatalf("push %v exited 0, want a refusal\n%s", args, out)
	}
	if !strings.Contains(out, want) {
		f.t.Fatalf("push %v output lacks %q\n%s", args, want, out)
	}
	if after := f.forge.Ref(repo, ref); after != before {
		f.t.Fatalf("forge %s %s moved from %q to %q", repo, ref, before, after)
	}
}

func status(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestSessionBranchFastForwardReachesTheForge(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	if got := f.mirrorRef("alice/proj", "refs/heads/agent/t"); got != head {
		t.Fatalf("mirror agent/t = %q, want %q", got, head)
	}
}

func TestPushReachesAForgeBehindAPrivateCA(t *testing.T) {
	forge := gittest.NewTLSForge(t, botUser, botToken)
	t.Setenv("GIT_SSL_CAINFO", forge.CAFile())
	f := newFixtureOn(t, forge)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
}

func TestSessionRefusals(t *testing.T) {
	cases := []struct {
		name, ref, want string
		args            []string
	}{
		{"to main", "refs/heads/main", "only refs/heads/agent/t is accepted", []string{"origin", "HEAD:refs/heads/main"}},
		{"to another branch", "refs/heads/other/x", "only refs/heads/agent/t is accepted", []string{"origin", "HEAD:refs/heads/other/x"}},
		{"a tag", "refs/tags/v1", "only refs/heads/agent/t is accepted", []string{"origin", "HEAD:refs/tags/v1"}},
		{"a deletion", "refs/heads/agent/t", "deletion refused", []string{"origin", ":refs/heads/agent/t"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			dir := f.sessionClone()
			f.commitFile(dir, "src/b.txt", "b\n")
			f.refused(dir, "alice/proj", tc.ref, tc.want, tc.args...)
		})
	}
}

func TestSessionForcedPushIsRefused(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	f.commitFile(dir, "src/b.txt", "b\n")
	f.forge.Advance("alice/proj", "agent/t")
	f.refused(dir, "alice/proj", "refs/heads/agent/t", "not a fast-forward", "origin", "+HEAD:refs/heads/agent/t")
}

func TestOtherRepositoryIsNotServed(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	f.commitFile(dir, "src/b.txt", "b\n")
	f.refused(dir, "alice/other", "refs/heads/agent/t", "403", f.url+"/alice/other.git", "HEAD:refs/heads/agent/t")
	if out, code := gittest.Run(t, "", "clone", "--quiet", f.url+"/alice/other.git", filepath.Join(t.TempDir(), "o")); code == 0 {
		t.Fatalf("clone of alice/other through the gate succeeded\n%s", out)
	}
}

func TestUncleanPathsAreRefused(t *testing.T) {
	f := newFixture(t)
	if got := status(t, f.url+"/alice/proj.git/info/refs?service=git-upload-pack"); got != http.StatusOK {
		t.Fatalf("clean path: status %d, want 200", got)
	}
	for _, p := range []string{"/alice/proj.git/../other.git/info/refs", "/alice/proj.git//info/refs", "/alice/proj.git/./info/refs"} {
		if got := status(t, f.url+p+"?service=git-upload-pack"); got != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", p, got)
		}
	}
}

func TestServesNothingBeforeTheSessionIsAssigned(t *testing.T) {
	f := newFixture(t)
	u := f.url + "/alice/proj.git/info/refs?service=git-upload-pack"
	if err := os.Remove(f.cfg.AnnotationsFile); err != nil {
		t.Fatal(err)
	}
	if got := status(t, u); got != http.StatusServiceUnavailable {
		t.Fatalf("no annotations file: status %d, want 503", got)
	}
	writeAnnotations(t, f.cfg.AnnotationsFile, map[string]string{"example.internal/note": "warm"})
	if got := status(t, u); got != http.StatusServiceUnavailable {
		t.Fatalf("unclaimed pod: status %d, want 503", got)
	}
	writeAnnotations(t, f.cfg.AnnotationsFile, sessionAnnotations())
	if got := status(t, u); got != http.StatusOK {
		t.Fatalf("claimed pod: status %d, want 200", got)
	}
}

func TestStateOwnPathsReachTheForge(t *testing.T) {
	f := newFixture(t)
	dir := f.clone("alice/state")
	f.commitFile(dir, "group/a.md", "status a, later\n")
	head := f.commitFile(dir, "private/group/a/notes.private.md", "notes\n")
	f.pushed(dir, "alice/state", "refs/heads/main", head, "origin", "HEAD:refs/heads/main")
}

func TestStateRefusals(t *testing.T) {
	cases := []struct {
		name, want string
		prepare    func(f *fixture, dir string)
	}{
		{"another project's status", "paths outside the project group/a: group/b.md", func(f *fixture, dir string) {
			f.commitFile(dir, "group/b.md", "x\n")
		}},
		{"another project's private files", "private/group/b/plan.private.md", func(f *fixture, dir string) {
			f.commitFile(dir, "private/group/b/plan.private.md", "x\n")
		}},
		{"a project sharing the prefix", "private/group/ab/x.md", func(f *fixture, dir string) {
			f.commitFile(dir, "private/group/ab/x.md", "x\n")
		}},
		{"a file beside the status file", "group/a.md.bak", func(f *fixture, dir string) {
			f.commitFile(dir, "group/a.md.bak", "x\n")
		}},
		{"a change reverted before an own commit", "group/b.md", func(f *fixture, dir string) {
			f.commitFile(dir, "group/b.md", "x\n")
			gittest.Git(f.t, dir, "revert", "--no-edit", "HEAD")
			f.commitFile(dir, "group/a.md", "y\n")
		}},
		{"a file moved out of another project", "private/group/b/plan.private.md", func(f *fixture, dir string) {
			gittest.Git(f.t, dir, "mv", "private/group/b/plan.private.md", "private/group/a/taken.md")
			gittest.Git(f.t, dir, "commit", "--quiet", "-m", "move")
		}},
		{"a symlink in the own path", "only regular files are accepted: private/group/a/link", func(f *fixture, dir string) {
			if err := os.Symlink("../../b/plan.private.md", filepath.Join(dir, "private/group/a/link")); err != nil {
				f.t.Fatal(err)
			}
			gittest.Git(f.t, dir, "add", "--all")
			gittest.Git(f.t, dir, "commit", "--quiet", "-m", "link")
		}},
		{"the status file turned into a symlink", "only regular files are accepted: group/a.md", func(f *fixture, dir string) {
			if err := os.Remove(filepath.Join(dir, "group/a.md")); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink("../README.md", filepath.Join(dir, "group/a.md")); err != nil {
				f.t.Fatal(err)
			}
			gittest.Git(f.t, dir, "add", "--all")
			gittest.Git(f.t, dir, "commit", "--quiet", "-m", "link")
		}},
		{"a gitlink in the own path", "only regular files are accepted: private/group/a/sub", func(f *fixture, dir string) {
			head := gittest.Git(f.t, dir, "rev-parse", "HEAD")
			gittest.Git(f.t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",private/group/a/sub")
			gittest.Git(f.t, dir, "commit", "--quiet", "-m", "gitlink")
		}},
		{"a merge commit", "merge commits refused", func(f *fixture, dir string) {
			gittest.Git(f.t, dir, "switch", "--quiet", "-c", "side")
			f.commitFile(dir, "private/group/a/side.md", "s\n")
			gittest.Git(f.t, dir, "switch", "--quiet", "main")
			f.commitFile(dir, "group/a.md", "m\n")
			gittest.Git(f.t, dir, "merge", "--quiet", "--no-edit", "side")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			dir := f.clone("alice/state")
			tc.prepare(f, dir)
			f.refused(dir, "alice/state", "refs/heads/main", tc.want, "origin", "HEAD:refs/heads/main")
		})
	}
	t.Run("another branch", func(t *testing.T) {
		f := newFixture(t)
		dir := f.clone("alice/state")
		f.commitFile(dir, "group/a.md", "y\n")
		f.refused(dir, "alice/state", "refs/heads/x", "only refs/heads/main is accepted", "origin", "HEAD:refs/heads/x")
	})
}

func TestMemoryBranchOfTheSessionReachesTheForge(t *testing.T) {
	f := newFixture(t)
	dir := f.clone("alice/memories")
	head := f.commitFile(dir, "group/proj/m.md", "m\n")
	f.pushed(dir, "alice/memories", "refs/heads/releve/s1", head, "origin", "HEAD:refs/heads/releve/s1")
}

func TestMemoryRefusals(t *testing.T) {
	for _, ref := range []string{"refs/heads/main", "refs/heads/releve/s2"} {
		t.Run(ref, func(t *testing.T) {
			f := newFixture(t)
			dir := f.clone("alice/memories")
			f.commitFile(dir, "group/proj/m.md", "m\n")
			f.refused(dir, "alice/memories", ref, "only refs/heads/releve/s1 is accepted", "origin", "HEAD:"+ref)
		})
	}
	t.Run("forced", func(t *testing.T) {
		f := newFixture(t)
		dir := f.clone("alice/memories")
		head := f.commitFile(dir, "group/proj/m.md", "m\n")
		f.pushed(dir, "alice/memories", "refs/heads/releve/s1", head, "origin", "HEAD:refs/heads/releve/s1")
		gittest.Git(t, dir, "commit", "--quiet", "--amend", "-m", "amended")
		f.refused(dir, "alice/memories", "refs/heads/releve/s1", "not a fast-forward", "origin", "+HEAD:refs/heads/releve/s1")
	})
}

func TestForgeRefusalReachesTheClient(t *testing.T) {
	f := newFixture(t)
	f.forge.Refuse("alice/proj", "refs/heads/agent/t", "agent/t is protected on the forge")
	dir := f.sessionClone()
	before := f.forge.Ref("alice/proj", "refs/heads/agent/t")
	f.commitFile(dir, "src/b.txt", "b\n")
	f.refused(dir, "alice/proj", "refs/heads/agent/t", "agent/t is protected on the forge", "origin", "HEAD:refs/heads/agent/t")
	if got := f.mirrorRef("alice/proj", "refs/heads/agent/t"); got != before {
		t.Fatalf("mirror agent/t = %q after a forge refusal, want %q", got, before)
	}
}

func TestStaleClientIsToldToFetch(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	f.commitFile(dir, "src/b.txt", "b\n")
	theirs := f.forge.Advance("alice/proj", "agent/t")
	out, code := gittest.Run(t, dir, "push", "origin", "HEAD:refs/heads/agent/t")
	if code == 0 || !strings.Contains(out, "fetch first") {
		t.Fatalf("push over a moved forge: exit %d\n%s", code, out)
	}
	if got := f.forge.Ref("alice/proj", "refs/heads/agent/t"); got != theirs {
		t.Fatalf("forge agent/t = %q, want the other writer's %q", got, theirs)
	}
}

func TestPartialCloneThroughTheGate(t *testing.T) {
	f := newFixture(t)
	dir := f.clone("alice/proj", "--filter=blob:none", "--no-checkout")
	missing := gittest.Git(t, dir, "rev-list", "--objects", "--missing=print", "--all")
	if !strings.Contains("\n"+missing, "\n?") {
		t.Fatalf("no object is missing after a blob:none clone: the filter was ignored\n%s", missing)
	}
	gittest.Git(t, dir, "checkout", "--quiet", "main")
	got, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil || string(got) != "proj\n" {
		t.Fatalf("README.md after an on-demand fetch = %q, %v", got, err)
	}
}

func TestTheForgeNeedsTheCredentialTheGateHolds(t *testing.T) {
	f := newFixture(t)
	if out, code := gittest.Run(t, "", "clone", "--quiet", f.forge.URL()+"/alice/proj.git", filepath.Join(t.TempDir(), "d")); code == 0 {
		t.Fatalf("the test forge served a clone without a credential\n%s", out)
	}
	dir := f.clone("alice/proj")
	if got, want := gittest.Git(t, dir, "rev-parse", "origin/main"), f.forge.Ref("alice/proj", "refs/heads/main"); got != want {
		t.Fatalf("clone through the gate: origin/main = %q, want %q", got, want)
	}
}

func TestAWrongTokenFailsAtTheForge(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.cfg.TokenFile, "wrong\n")
	if out, code := gittest.Run(t, "", "clone", "--quiet", f.url+"/alice/proj.git", filepath.Join(t.TempDir(), "w")); code == 0 {
		t.Fatalf("clone through the gate with a wrong token succeeded\n%s", out)
	}
}

func TestAFailedRefreshIsLoggedWithOnePrefix(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.cfg.TokenFile, "")
	logged := captureLog(t)
	if out, code := gittest.Run(t, "", "clone", "--quiet", f.url+"/alice/proj.git", filepath.Join(t.TempDir(), "w")); code == 0 {
		t.Fatalf("clone through the gate with an empty token file succeeded\n%s", out)
	}
	if got, want := strings.TrimSpace(logged.String()), "gate: refresh alice/proj: the token file is empty"; got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestTheCredentialStaysOutOfTheMirrors(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	secrets := [][]byte{[]byte(botToken), []byte(base64.StdEncoding.EncodeToString([]byte(botUser + ":" + botToken)))}
	files := 0
	err := filepath.WalkDir(f.cfg.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		files++
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, s := range secrets {
			if bytes.Contains(b, s) {
				t.Errorf("%s holds the forge credential", p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 10 {
		t.Fatalf("read %d files under the mirrors, too few to have covered a mirror", files)
	}
}

// gitStdin runs git in dir with stdin and returns its trimmed output.
func gitStdin(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gittest.Env()
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// withEntry returns the tree of treeish with the entry name replaced by
// line, or removed when line is empty.
func withEntry(t *testing.T, dir, treeish, name, line string) string {
	t.Helper()
	var lines []string
	for _, l := range strings.Split(gittest.Git(t, dir, "ls-tree", treeish), "\n") {
		if _, n, ok := strings.Cut(l, "\t"); l != "" && (!ok || n != name) {
			lines = append(lines, l)
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return gitStdin(t, dir, strings.Join(lines, "\n")+"\n", "mktree")
}

// commitWithEntry commits, on top of rev, a tree that holds an entry
// called name under private/group/a, and returns the commit.
func commitWithEntry(t *testing.T, dir, rev, name string) string {
	t.Helper()
	blob := gitStdin(t, dir, "x\n", "hash-object", "-w", "--stdin")
	a := withEntry(t, dir, rev+":private/group/a", name, "100644 blob "+blob+"\t"+name)
	g := withEntry(t, dir, rev+":private/group", "a", "040000 tree "+a+"\ta")
	p := withEntry(t, dir, rev+":private", "group", "040000 tree "+g+"\tgroup")
	r := withEntry(t, dir, rev, "private", "040000 tree "+p+"\tprivate")
	return gittest.Git(t, dir, "commit-tree", r, "-p", rev, "-m", "unsafe entry")
}

// unsafeNames are entries git's fsck refuses: ".git" in any letter case and
// the spellings NTFS or HFS+ resolve to it.
var unsafeNames = []string{
	".", "..", ".git", ".GIT", ".Git",
	"git~1", "GIT~1", "git~1.", ".git.", ".git..", ".git ", ".git. .",
	".git::$INDEX_ALLOCATION", ".git:x",
	".g\u200cit", ".\u200dgit", ".git\ufeff", ".G\u202aIT",
}

// nearDotGitNames are entries git's fsck accepts that resemble ".git".
var nearDotGitNames = []string{"git", "git~2", ".gitx", "git~1x", ".git-x", "x.git", ".g\u200bit"}

func TestUnsafeTreeEntriesAreRefused(t *testing.T) {
	for _, name := range unsafeNames {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			dir := f.clone("alice/state")
			commit := commitWithEntry(t, dir, "HEAD", name)
			f.refused(dir, "alice/state", "refs/heads/main", "rejected", "origin", commit+":refs/heads/main")
		})
	}
}

// The path rule itself refuses the entry, whatever the mirror's object
// checks say: the commit is written into the mirror directly.
func TestStateRuleRefusesUnsafePathComponents(t *testing.T) {
	for _, name := range unsafeNames {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.clone("alice/state")
			mirror := f.cfg.MirrorDir("alice/state")
			old := f.mirrorRef("alice/state", "refs/heads/main")
			commit := commitWithEntry(t, mirror, "refs/heads/main", name)
			s, err := session.FromAnnotations(sessionAnnotations())
			if err != nil {
				t.Fatal(err)
			}
			in := old + " " + commit + " refs/heads/main\n"
			err = gate.RunPreReceive(context.Background(), f.cfg, s, mirror, strings.NewReader(in), io.Discard)
			if err == nil || !strings.Contains(err.Error(), "unsafe path component") {
				t.Fatalf("RunPreReceive = %v, want an unsafe path component refusal", err)
			}
			if got, want := f.forge.Ref("alice/state", "refs/heads/main"), old; got != want {
				t.Fatalf("forge main = %q, want it unchanged at %q", got, want)
			}
		})
	}
}

func TestStateRuleAcceptsNamesNearDotGit(t *testing.T) {
	for _, name := range nearDotGitNames {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.clone("alice/state")
			mirror := f.cfg.MirrorDir("alice/state")
			old := f.mirrorRef("alice/state", "refs/heads/main")
			commit := commitWithEntry(t, mirror, "refs/heads/main", name)
			s, err := session.FromAnnotations(sessionAnnotations())
			if err != nil {
				t.Fatal(err)
			}
			in := old + " " + commit + " refs/heads/main\n"
			if err := gate.RunPreReceive(context.Background(), f.cfg, s, mirror, strings.NewReader(in), io.Discard); err != nil {
				t.Fatalf("RunPreReceive = %v, want the entry accepted", err)
			}
		})
	}
}

func TestMirrorsRejectMalformedObjects(t *testing.T) {
	f := newFixture(t)
	f.clone("alice/state")
	for k, want := range map[string]string{
		"receive.fsckobjects":    "true",
		"receive.fsck.hasdot":    "error",
		"receive.fsck.hasdotdot": "error",
		"receive.fsck.hasdotgit": "error",
		"core.hookspath":         f.cfg.HooksDir,
		"uploadpack.allowfilter": "true",
		"http.receivepack":       "true",
	} {
		if got := gittest.Git(t, f.cfg.MirrorDir("alice/state"), "config", "--get", k); got != want {
			t.Errorf("mirror config %s = %q, want %q", k, got, want)
		}
	}
}

// A gate started on mirrors an older gate created, without the receive
// settings, writes them before it serves a request.
func TestARestartedGateConfiguresExistingMirrors(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	mirror := f.cfg.MirrorDir("alice/proj")
	for _, k := range []string{"receive.fsckObjects", "receive.fsck.hasDot", "receive.fsck.hasDotdot", "receive.fsck.hasDotgit"} {
		gittest.Git(t, mirror, "config", "--unset", k)
	}
	h, err := gate.NewHandler(f.cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	gittest.Git(t, dir, "remote", "set-url", "origin", srv.URL+"/alice/proj.git")
	if got := gittest.Git(t, mirror, "config", "--get", "receive.fsck.hasDotgit"); got != "error" {
		t.Fatalf("mirror receive.fsck.hasDotgit = %q, want error", got)
	}
	blob := gitStdin(t, dir, "x\n", "hash-object", "-w", "--stdin")
	src := withEntry(t, dir, "HEAD:src", ".git", "100644 blob "+blob+"\t.git")
	root := withEntry(t, dir, "HEAD", "src", "040000 tree "+src+"\tsrc")
	commit := gittest.Git(t, dir, "commit-tree", root, "-p", "HEAD", "-m", "unsafe entry")
	f.refused(dir, "alice/proj", "refs/heads/agent/t", "rejected", "origin", commit+":refs/heads/agent/t")
}

// The hook decides from the annotations at the time of the push: with no
// session it refuses, and nothing reaches the forge.
func TestHookRefusesWithoutASession(t *testing.T) {
	f := newFixture(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	mirror := f.cfg.MirrorDir("alice/proj")
	old := f.mirrorRef("alice/proj", "refs/heads/agent/t")
	if err := os.Remove(f.cfg.AnnotationsFile); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(f.cfg.HooksDir, "pre-receive"))
	cmd.Dir = mirror
	cmd.Env = append(gittest.Env(), f.cfg.Environ()...)
	cmd.Stdin = strings.NewReader(old + " " + head + " refs/heads/agent/t\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("hook without a session: err = %v, want exit status 1\n%s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "gate:") {
		t.Fatalf("hook stderr = %q, want a gate refusal", stderr.String())
	}
	if got := f.forge.Ref("alice/proj", "refs/heads/agent/t"); got != old {
		t.Fatalf("forge agent/t = %q, want it unchanged at %q", got, old)
	}
}
