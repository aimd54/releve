// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/report"
	"github.com/aimd54/releve/internal/session"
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

// stub writes an executable at dir/name that records its arguments and
// working directory in $STUB_DIR, prints $STUB_OUT and $STUB_ERR and
// exits $STUB_CODE.
func stub(t *testing.T, dir, name string) {
	t.Helper()
	const script = `#!/bin/sh
printf '%s\n' "$@" > "$STUB_DIR/args"
pwd > "$STUB_DIR/pwd"
printf '%s' "$STUB_OUT"
printf '%s' "$STUB_ERR" >&2
exit "${STUB_CODE:-0}"
`
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, name), script)
	if err := os.Chmod(filepath.Join(dir, name), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUB_DIR", dir)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// flushConfig is a claimed session with a state repository, its
// workspace present, and a stub gellee.
func flushConfig(t *testing.T) (c Config, ws, stubDir string) {
	t.Helper()
	home := t.TempDir()
	gellee := t.TempDir()
	stub(t, filepath.Join(gellee, "bin"), "gellee")
	c = Config{
		Home: home, AnnotationsFile: filepath.Join(home, "annotations"),
		StateRepo: "team/state", StateBranch: "main", GelleeDir: gellee,
	}
	write(t, c.AnnotationsFile, string(annotations("agent/x")))
	ws = filepath.Join(home, "projects", "team", "app")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	return c, ws, filepath.Join(gellee, "bin")
}

const gelleeDelivered = `{"project":"team/app","memories":{"configured":true,"delivered":true,"pushed_at":"2026-12-09T10:00:00Z","unpushed":0,"error":""},"state":{"delivered":true,"pushed_at":"2026-12-09T10:00:01Z","unpushed":0,"committed":"","private":{},"error":""}}`

func TestFlushRunsGelleeInTheWorkspace(t *testing.T) {
	c, ws, dir := flushConfig(t)
	t.Setenv("STUB_OUT", gelleeDelivered)
	f := Flush(context.Background(), c)
	if !f.Configured || f.Gellee == nil || f.Problems() != nil {
		t.Fatalf("flush = %+v, problems %q", f, f.Problems())
	}
	want := "flush\n--json\n--state\n" + c.Home + "/state\n--projects\n" + c.Home + "/projects\n--dir\n" + ws +
		"\n--claude\n" + c.Home + "/.claude\n"
	if got := readFile(t, filepath.Join(dir, "args")); got != want {
		t.Errorf("args = %q\nwant   %q", got, want)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(dir, "pwd"))); got != ws {
		t.Errorf("ran in %s, want %s", got, ws)
	}
}

func TestFlushNamesTheMemoryStore(t *testing.T) {
	c, ws, dir := flushConfig(t)
	c.MemoryRepo = "team/memories"
	t.Setenv("STUB_OUT", gelleeDelivered)
	if f := Flush(context.Background(), c); f.Problems() != nil {
		t.Fatalf("problems %q", f.Problems())
	}
	s, err := session.Load(c.AnnotationsFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "flush\n--json\n--dir\n" + ws + "\n" + strings.Join(c.MemoryFlags(s), "\n") + "\n"
	if got := readFile(t, filepath.Join(dir, "args")); got != want {
		t.Errorf("args = %q\nwant   %q", got, want)
	}
}

func TestFlushKeepsGelleesReportWhenAStoreLacksSomething(t *testing.T) {
	c, _, _ := flushConfig(t)
	t.Setenv("STUB_OUT", strings.Replace(gelleeDelivered,
		`"delivered":true,"pushed_at":"2026-12-09T10:00:00Z","unpushed":0,"error":""`,
		`"delivered":false,"pushed_at":"","unpushed":0,"error":"the remote did not answer"`, 1))
	t.Setenv("STUB_CODE", "1")
	f := Flush(context.Background(), c)
	if f.Error != "" || f.Gellee == nil {
		t.Fatalf("flush = %+v", f)
	}
	if p := f.Problems(); len(p) != 1 || p[0] != "memory store: the remote did not answer" {
		t.Errorf("problems = %q", p)
	}
}

func TestFlushReportsAGelleeWithoutFlush(t *testing.T) {
	c, _, _ := flushConfig(t)
	t.Setenv("STUB_ERR", "gellee: unknown command \"flush\"\n")
	t.Setenv("STUB_CODE", "2")
	f := Flush(context.Background(), c)
	if f.Gellee != nil || !strings.Contains(f.Error, `unknown command "flush"`) {
		t.Errorf("flush = %+v", f)
	}
}

func TestFlushWithoutAStateRepositoryRunsNothing(t *testing.T) {
	c, _, dir := flushConfig(t)
	c.StateRepo = ""
	f := Flush(context.Background(), c)
	if f.Configured || f.Problems() != nil {
		t.Errorf("flush = %+v", f)
	}
	if _, err := os.Stat(filepath.Join(dir, "args")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("gellee ran: %v", err)
	}
}

func logoutConfig(t *testing.T) (c Config, creds, dir string) {
	t.Helper()
	dir = t.TempDir()
	stub(t, dir, "claude")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	c = Config{Home: t.TempDir()}
	creds = filepath.Join(c.Home, ".claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(creds), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, creds, `{"claudeAiOauth":{"accessToken":"t"}}`)
	return c, creds, dir
}

func TestLogoutLogsOutAndRemovesTheCredentials(t *testing.T) {
	c, creds, dir := logoutConfig(t)
	l := Logout(context.Background(), c)
	if !l.LoggedOut || !l.CredentialsRemoved || l.LogoutError != "" || l.Error != "" {
		t.Errorf("logout = %+v", l)
	}
	if _, err := os.Stat(creds); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("credentials file: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "args")); got != "auth\nlogout\n" {
		t.Errorf("args = %q", got)
	}
}

func TestLogoutRemovesTheCredentialsWhenClaudeFails(t *testing.T) {
	c, creds, _ := logoutConfig(t)
	t.Setenv("STUB_CODE", "1")
	l := Logout(context.Background(), c)
	if l.LoggedOut || !strings.Contains(l.LogoutError, "claude auth logout") || !l.CredentialsRemoved {
		t.Errorf("logout = %+v", l)
	}
	if _, err := os.Stat(creds); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("credentials file: %v", err)
	}
}

func TestReadPasswordNeverCreatesOne(t *testing.T) {
	port := servePort(t)
	c := Config{Home: t.TempDir(), OpencodePort: port}
	p := ReadPassword(context.Background(), c)
	if p.Error == "" || p.Secret != "" || !p.Starting {
		t.Errorf("password report %+v", p)
	}
	if _, err := os.Stat(c.OpencodePasswordFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("password file: %v", err)
	}
	secret := strings.Repeat("ab", 32)
	if err := os.MkdirAll(filepath.Dir(c.OpencodePasswordFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, c.OpencodePasswordFile(), secret+"\n")
	if p := ReadPassword(context.Background(), c); p != (report.Password{User: "opencode", Secret: secret, Port: port}) {
		t.Errorf("password report %+v", p)
	}
}

// servePort is the port of a server on 127.0.0.1 that refuses requests
// without credentials, as opencode serve does.
func servePort(t *testing.T) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

func TestReadPasswordSaysOpencodeIsStartingUntilItAnswers(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	c := Config{Home: t.TempDir(), OpencodePort: port}
	if err := os.MkdirAll(filepath.Dir(c.OpencodePasswordFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, c.OpencodePasswordFile(), strings.Repeat("ab", 32)+"\n")
	if p := ReadPassword(context.Background(), c); !p.Starting || p.Secret == "" || p.Error != "" {
		t.Errorf("nothing listens: password report %+v", p)
	}
	c.OpencodePort = servePort(t)
	if p := ReadPassword(context.Background(), c); p.Starting || p.Secret == "" || p.Error != "" {
		t.Errorf("a server answers: password report %+v", p)
	}
	write(t, c.OpencodePasswordFile(), "corrupt\n")
	if p := ReadPassword(context.Background(), c); p.Starting || p.Error == "" {
		t.Errorf("a corrupt file: password report %+v", p)
	}
}

func TestReadPasswordOfATerminalSessionIsNeverStarting(t *testing.T) {
	c := Config{Home: t.TempDir(), Agent: AgentOpencode, Interface: InterfaceTerminal, OpencodePort: 4096}
	p := ReadPassword(context.Background(), c)
	if p.Starting || p.Secret != "" || p.Port != 0 || !strings.Contains(p.Error, "releve attach") {
		t.Errorf("password report %+v, want an error naming releve attach", p)
	}
}

func TestReadPasswordNamesTheCheckout(t *testing.T) {
	home := t.TempDir()
	c := Config{Home: home, AnnotationsFile: filepath.Join(home, "annotations"), OpencodePort: 4096}
	write(t, c.AnnotationsFile, string(annotations("agent/x")))
	if err := os.MkdirAll(filepath.Dir(c.OpencodePasswordFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, c.OpencodePasswordFile(), strings.Repeat("ab", 32)+"\n")
	if p := ReadPassword(context.Background(), c); p.Workspace != filepath.Join(home, "projects", "team", "app") || p.Error != "" {
		t.Errorf("password report %+v", p)
	}
}

func TestLinkFindsTheLastRemoteControlLink(t *testing.T) {
	dir := t.TempDir()
	stub(t, dir, "tmux")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("STUB_OUT", "Remote Control active\nhttps://claude.ai/code/session_old\n...\n  https://claude.ai/code/session_01AbC-x_9 \n> ")
	if l := Link(context.Background()); l.URL != "https://claude.ai/code/session_01AbC-x_9" || l.Error != "" {
		t.Errorf("link = %+v", l)
	}
	if got := readFile(t, filepath.Join(dir, "args")); got != "capture-pane\n-p\n-J\n-t\nreleve\n-S\n-1000\n" {
		t.Errorf("args = %q", got)
	}
	t.Setenv("STUB_OUT", "no link yet\n")
	if l := Link(context.Background()); l.URL != "" || l.Error != "" {
		t.Errorf("link = %+v", l)
	}
	t.Setenv("STUB_CODE", "1")
	if l := Link(context.Background()); l.Error == "" {
		t.Errorf("link = %+v, want an error", l)
	}
}
