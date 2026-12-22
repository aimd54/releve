// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/report"
	"github.com/aimd54/releve/internal/session"
)

// CheckWork fetches origin through the gate, pruning branches deleted
// on the forge, and reports what deleting the workspace would lose:
// changed and untracked paths, commits that no origin branch holds, and
// stashes.
func CheckWork(ctx context.Context, ws string) report.Work {
	var w report.Work
	fail := func(err error) report.Work {
		w.Error = err.Error()
		return w
	}
	if _, err := git(ctx, ws, "fetch", "--quiet", "--prune", "origin"); err != nil {
		return fail(err)
	}
	w.Branch, _ = git(ctx, ws, "symbolic-ref", "--quiet", "--short", "HEAD")
	head, err := git(ctx, ws, "rev-parse", "HEAD")
	if err != nil {
		return fail(err)
	}
	w.Head = head
	status, err := git(ctx, ws, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return fail(err)
	}
	w.Dirty = lines(status)
	n, err := git(ctx, ws, "rev-list", "--count", "HEAD", "--branches", "--not", "--remotes=origin")
	if err != nil {
		return fail(err)
	}
	if w.Unpushed, err = strconv.Atoi(n); err != nil {
		return fail(err)
	}
	stashes, err := git(ctx, ws, "stash", "list")
	if err != nil {
		return fail(err)
	}
	w.Stashes = lines(stashes)
	return w
}

// lines counts the lines of git's trimmed output.
func lines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// Flush runs gellee flush for the session's project and returns its
// report: memories to the session's branch of the memory store, private
// files to the state repository. Every path is named, so nothing falls
// back to gellee's environment. A session without a state repository
// has nothing to deliver.
func Flush(ctx context.Context, c Config) report.Flush {
	if c.StateRepo == "" {
		return report.Flush{}
	}
	f := report.Flush{Configured: true}
	s, err := session.Load(c.AnnotationsFile)
	if err != nil {
		f.Error = err.Error()
		return f
	}
	ws := c.Workspace(s)
	args := []string{"flush", "--json"}
	if c.MemoryRepo == "" {
		args = append(args, "--state", c.StateDir(), "--projects", c.ProjectsRoot(), "--dir", ws,
			"--claude", filepath.Join(c.Home, ".claude"))
	} else {
		args = append(append(args, "--dir", ws), c.MemoryFlags(s)...)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(c.GelleeDir, "bin", "gellee"), args...) //nolint:gosec // an argument vector built here, no shell
	cmd.Dir = ws
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var g report.GelleeFlush
	if len(bytes.TrimSpace(out)) > 0 && json.Unmarshal(out, &g) == nil {
		f.Gellee = &g
		return f
	}
	if runErr == nil {
		runErr = errors.New("no report")
	}
	f.Error = fmt.Sprintf("gellee flush: %v: %s", runErr, strings.TrimSpace(stderr.String()))
	return f
}

// Logout runs claude auth logout, then removes the credentials file
// whatever it did, and checks that the file is gone.
func Logout(ctx context.Context, c Config) report.Logout {
	var l report.Logout
	cmd := exec.CommandContext(ctx, "claude", "auth", "logout")
	cmd.Dir = c.Home
	cmd.Env = append(os.Environ(), "HOME="+c.Home)
	if out, err := cmd.CombinedOutput(); err != nil {
		l.LogoutError = fmt.Sprintf("claude auth logout: %v: %s", err, strings.TrimSpace(string(out)))
	} else {
		l.LoggedOut = true
	}
	path := filepath.Join(c.Home, ".claude", ".credentials.json")
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.Error = err.Error()
	}
	_, err := os.Lstat(path)
	l.CredentialsRemoved = errors.Is(err, fs.ErrNotExist)
	return l
}

// ReadPassword reads opencode serve's password, which the session's
// first start created; it never creates one. The report names the
// session's checkout when the annotations can be read, and says that
// opencode is starting until the password exists and the server answers.
// A session on the terminal interface has no password and is never
// starting: its report is an error.
func ReadPassword(ctx context.Context, c Config) report.Password {
	if c.Interface == InterfaceTerminal {
		return report.Password{Error: "the session has no web interface: reach its terminal with releve attach"}
	}
	data, err := os.ReadFile(c.OpencodePasswordFile())
	if err != nil {
		return report.Password{Error: err.Error(), Starting: errors.Is(err, fs.ErrNotExist)}
	}
	p := strings.TrimSpace(string(data))
	if !ValidPassword(p) {
		return report.Password{Error: c.OpencodePasswordFile() + " does not hold a password"}
	}
	pw := report.Password{User: "opencode", Secret: p, Port: c.OpencodePort, Starting: !answers(ctx, c.OpencodePort)}
	if s, err := session.Load(c.AnnotationsFile); err == nil {
		pw.Workspace = c.Workspace(s)
	}
	return pw
}

// answerTimeout bounds one request to opencode serve.
const answerTimeout = 2 * time.Second

// answers reports whether an HTTP server answers on 127.0.0.1:port. Any
// status will do: the request carries no credentials.
func answers(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

var linkRe = regexp.MustCompile(`https://claude\.ai/code/[A-Za-z0-9_\-/?=&.]+`)

// Link returns the last Remote Control link the agent's terminal shows,
// or none.
func Link(ctx context.Context) report.Link {
	out, err := exec.CommandContext(ctx, "tmux", "capture-pane", "-p", "-J", "-t", TmuxSession, "-S", "-1000").Output() //nolint:gosec // an argument vector built here, no shell
	if err != nil {
		return report.Link{Error: "tmux capture-pane: " + err.Error()}
	}
	m := linkRe.FindAll(out, -1)
	if len(m) == 0 {
		return report.Link{}
	}
	return report.Link{URL: string(m[len(m)-1])}
}
