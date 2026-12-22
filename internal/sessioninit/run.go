// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/aimd54/releve/internal/session"
)

// Run prepares the session and runs its agent until the agent's tmux
// session ends, with an error, or ctx is cancelled, with nil.
func Run(ctx context.Context, c Config, logf func(string, ...any)) error {
	err := run(ctx, c, logf)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func run(ctx context.Context, c Config, logf func(string, ...any)) error {
	if err := PreinstallTools(ctx, c, logf); err != nil {
		logf("warning: %v", err)
	}
	s, err := WaitSession(ctx, c.AnnotationsFile, c.Poll, logf)
	if err != nil {
		return err
	}
	logf("session %s: %s on %s", s.Name, s.Repository, s.Branch)
	if err := SetupGit(ctx, c); err != nil {
		return err
	}
	ws, err := PrepareWorkspace(ctx, c, s)
	if err != nil {
		return err
	}
	if v, _ := git(ctx, ws, "config", "--get", "remote.origin.promisor"); v != "true" {
		logf("warning: %s is a full clone: the gate's mirror does not allow filters", ws)
	}
	if err := PrepareState(ctx, c, logf); err != nil {
		return err
	}
	if c.StateRepo != "" {
		if err := LinkPrivate(ctx, c, ws); err != nil {
			logf("warning: %v", err)
		}
	}
	if err := PrepareMemories(ctx, c, s); err != nil {
		logf("warning: %v", err)
	}
	var password string
	switch c.Agent {
	case AgentClaude:
		if err := SetupClaude(c, s, ws); err != nil {
			return err
		}
	case AgentOpencode:
		if password, err = SetupOpencode(c); err != nil {
			return err
		}
	}
	if err := InstallTools(ctx, ws); err != nil {
		logf("warning: %v", err)
	}
	resume := false
	if c.Agent == AgentClaude {
		if err := WaitLogin(ctx, c, logf); err != nil {
			return err
		}
		// The login may have rewritten ~/.claude.json.
		if err := SetupClaude(c, s, ws); err != nil {
			return err
		}
		data, _ := os.ReadFile(filepath.Join(c.Home, ".claude.json")) //nolint:gosec // a fixed path under the session's HOME
		resume = ClaudeResume(data, ws)
	}
	shims := filepath.Join(c.Home, ".local", "share", "mise", "shims")
	extra := append(Env(c, s, password), "PATH="+shims+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := StartAgent(ctx, ws, Command(c, s, resume), extra); err != nil {
		return err
	}
	if c.Interface == InterfaceOpencodeWeb {
		// opencode has read its password; later tmux windows do not get it.
		if out, err := exec.CommandContext(ctx, "tmux", "set-environment", "-g", "-u", "OPENCODE_PASSWORD").CombinedOutput(); err != nil {
			_ = exec.Command("tmux", "kill-server").Run()
			return fmt.Errorf("sessioninit: tmux: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	logf("agent started in tmux session %q", TmuxSession)
	return supervise(ctx, c.Poll)
}

// WaitSession waits until the annotations file at path names the
// session, which a warm pod receives when it is claimed.
func WaitSession(ctx context.Context, path string, poll time.Duration, logf func(string, ...any)) (session.Session, error) {
	logged := false
	for {
		s, err := session.Load(path)
		if err == nil {
			return s, nil
		}
		if !errors.Is(err, session.ErrIncomplete) {
			return session.Session{}, err
		}
		if !logged {
			logf("waiting for the claim's annotations in %s", path)
			logged = true
		}
		if err := sleep(ctx, poll); err != nil {
			return session.Session{}, err
		}
	}
}

// WaitLogin waits until Claude Code's credentials file holds a login,
// which start makes with claude auth login.
func WaitLogin(ctx context.Context, c Config, logf func(string, ...any)) error {
	path := filepath.Join(c.Home, ".claude", ".credentials.json")
	logged := false
	for {
		data, err := os.ReadFile(path) //nolint:gosec // a fixed path under the session's HOME
		if err == nil && CredentialsReady(data) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("sessioninit: %w", err)
		}
		if !logged {
			logf("waiting for a Claude login in %s", path)
			logged = true
		}
		if err := sleep(ctx, c.Poll); err != nil {
			return err
		}
	}
}

// miseFiles are the project configuration paths, relative to the
// workspace's root, that mise reads by default, in mise's order; the
// conf.d entries are glob patterns.
var miseFiles = []string{
	".tool-versions",
	".config/mise/conf.d/*.toml",
	".config/mise/conf.d/*/mise.toml",
	".config/mise/config.toml",
	".config/mise/mise.toml",
	".config/mise.toml",
	".mise/conf.d/*.toml",
	".mise/conf.d/*/mise.toml",
	".mise/config.toml",
	"mise/conf.d/*.toml",
	"mise/conf.d/*/mise.toml",
	"mise/config.toml",
	"mise.toml",
	".mise.toml",
	".config/mise/conf.d/*/mise.local.toml",
	".config/mise/config.local.toml",
	".config/mise/mise.local.toml",
	".config/mise.local.toml",
	".mise/conf.d/*/mise.local.toml",
	".mise/config.local.toml",
	"mise/conf.d/*/mise.local.toml",
	"mise/config.local.toml",
	"mise.local.toml",
	".mise.local.toml",
}

// InstallTools runs mise install in a workspace that has one of
// miseFiles, once mise trusts each file found, in miseFiles' order.
func InstallTools(ctx context.Context, ws string) error {
	var files []string
	for _, name := range miseFiles {
		matches, err := fs.Glob(os.DirFS(ws), name)
		if err != nil {
			return fmt.Errorf("sessioninit: %w", err)
		}
		if !strings.Contains(name, "*") {
			// fs.Glob drops errors other than a bad pattern.
			if _, err := os.Stat(filepath.Join(ws, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("sessioninit: %w", err)
			}
		}
		for _, m := range matches {
			if f := filepath.Join(ws, m); !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	if len(files) == 0 {
		return nil
	}
	calls := make([][]string, 0, len(files)+1)
	for _, f := range files {
		calls = append(calls, []string{"trust", f})
	}
	for _, args := range append(calls, []string{"install"}) {
		cmd := exec.CommandContext(ctx, "mise", args...) //nolint:gosec // an argument vector built here, no shell
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("sessioninit: mise %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// PreinstallTools installs the profile's tools into mise's data
// directory on the session volume, where the project's mise install
// finds them. A warm pod runs it before its claim. At c.ToolsTimeout it
// kills mise and the processes mise started.
func PreinstallTools(ctx context.Context, c Config, logf func(string, ...any)) error {
	if len(c.Tools) == 0 {
		return nil
	}
	logf("installing the profile's tools: %s", strings.Join(c.Tools, " "))
	ctx, cancel := context.WithTimeout(ctx, c.ToolsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "mise", append([]string{"install"}, c.Tools...)...) //nolint:gosec // an argument vector of validated tool@version
	cmd.Dir = c.Home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("sessioninit: mise install: stopped after %s: %s", c.ToolsTimeout, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("sessioninit: mise install: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// StartAgent starts command in a detached tmux session in ws. The tmux
// server starts here, with this process's environment plus extra.
func StartAgent(ctx context.Context, ws string, command, extra []string) error {
	args := append([]string{"new-session", "-d", "-s", TmuxSession, "-x", "200", "-y", "50", "-c", ws, "--"}, command...)
	cmd := exec.CommandContext(ctx, "tmux", args...) //nolint:gosec // an argument vector built here, no shell
	cmd.Env = append(os.Environ(), extra...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sessioninit: tmux: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// supervise returns when the agent's tmux session ends, with an error so
// that the pod restarts the container, or when ctx is cancelled, after
// stopping tmux.
func supervise(ctx context.Context, poll time.Duration) error {
	for {
		if err := sleep(ctx, poll); err != nil {
			_ = exec.Command("tmux", "kill-server").Run()
			return nil
		}
		if exec.CommandContext(ctx, "tmux", "has-session", "-t", TmuxSession).Run() != nil {
			if ctx.Err() != nil {
				_ = exec.Command("tmux", "kill-server").Run()
				return nil
			}
			return errors.New("sessioninit: the agent's tmux session ended")
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
