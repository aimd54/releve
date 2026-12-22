// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/session"
)

type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) f(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func annotations(branch string) []byte {
	return []byte(fmt.Sprintf("%s=%q\n%s=%q\n%s=%q\n%s=%q\n",
		session.KeyRepository, "team/app", session.KeyBranch, branch,
		session.KeyName, "s1", session.KeyProject, "team/app"))
}

// writeLater replaces path's content after d, as the kubelet does: a
// whole new file, never a partial one.
func writeLater(path string, data []byte, d time.Duration) {
	go func() {
		time.Sleep(d)
		tmp := path + ".tmp"
		if os.WriteFile(tmp, data, 0o600) == nil {
			_ = os.Rename(tmp, path)
		}
	}()
}

func TestWaitSessionWaitsForTheAnnotations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "annotations")
	writeLater(path, annotations("agent/x"), 100*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var l logs
	s, err := WaitSession(ctx, path, 10*time.Millisecond, l.f)
	if err != nil {
		t.Fatal(err)
	}
	if s.Branch != "agent/x" || s.Name != "s1" {
		t.Errorf("session %+v", s)
	}
	if !strings.Contains(l.String(), "waiting for the claim's annotations") {
		t.Errorf("logs: %s", l.String())
	}
}

func TestWaitSessionRefusesInvalidAnnotations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "annotations")
	if err := os.WriteFile(path, annotations("main"), 0o600); err != nil {
		t.Fatal(err)
	}
	var l logs
	_, err := WaitSession(context.Background(), path, 10*time.Millisecond, l.f)
	if err == nil || !strings.Contains(err.Error(), "invalid branch") {
		t.Errorf("err = %v", err)
	}
}

func TestWaitSessionStopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var l logs
	_, err := WaitSession(ctx, filepath.Join(t.TempDir(), "annotations"), 10*time.Millisecond, l.f)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestWaitLoginWaitsForAToken(t *testing.T) {
	c := Config{Home: t.TempDir(), Poll: 10 * time.Millisecond}
	path := filepath.Join(c.Home, ".claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"claudeAiOauth":{"accessToken":"","refreshToken":""}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeLater(path, []byte(`{"claudeAiOauth":{"accessToken":"a","refreshToken":"r"}}`), 100*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var l logs
	if err := WaitLogin(ctx, c, l.f); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.String(), "waiting for a Claude login") {
		t.Errorf("logs: %s", l.String())
	}
}

func TestInstallTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	ctx := context.Background()
	if err := InstallTools(ctx, t.TempDir()); err != nil {
		t.Errorf("without a mise.toml: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tools]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallTools(ctx, dir); err == nil || !strings.Contains(err.Error(), "mise trust") {
		t.Errorf("with a mise.toml and no mise: %v", err)
	}
}

// TestInstallToolsFromEveryProjectConfigPath runs InstallTools against a
// stub mise for each project configuration path mise reads, and checks
// that the stub trusted that file and installed in the workspace.
func TestInstallToolsFromEveryProjectConfigPath(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "mise"), "#!/bin/sh\nprintf '%s | %s\\n' \"$*\" \"$PWD\" >>\"$STUB_LOG\"\n")
	if err := os.Chmod(filepath.Join(bin, "mise"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, name := range []string{
		".tool-versions",
		".config/mise/conf.d/node.toml",
		".config/mise/conf.d/web/mise.toml",
		".config/mise/config.toml",
		".config/mise/mise.toml",
		".config/mise.toml",
		".mise/conf.d/node.toml",
		".mise/conf.d/web/mise.toml",
		".mise/config.toml",
		"mise/conf.d/node.toml",
		"mise/conf.d/web/mise.toml",
		"mise/config.toml",
		"mise.toml",
		".mise.toml",
		".config/mise/conf.d/node.local.toml",
		".config/mise/conf.d/web/mise.local.toml",
		".config/mise/config.local.toml",
		".config/mise/mise.local.toml",
		".config/mise.local.toml",
		".mise/conf.d/web/mise.local.toml",
		".mise/config.local.toml",
		"mise/conf.d/web/mise.local.toml",
		"mise/config.local.toml",
		"mise.local.toml",
		".mise.local.toml",
	} {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			log := filepath.Join(t.TempDir(), "log")
			t.Setenv("STUB_LOG", log)
			if err := os.MkdirAll(filepath.Dir(filepath.Join(ws, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(ws, name), "[tools]\n")
			if err := InstallTools(context.Background(), ws); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("trust %s | %s\ninstall | %s\n", filepath.Join(ws, name), ws, ws)
			if got, err := os.ReadFile(log); err != nil || string(got) != want {
				t.Errorf("mise calls = %q, %v; want %q", got, err, want)
			}
		})
	}
}

// TestInstallToolsTrustsEachConfigFile checks that a workspace with
// several configuration files gets each trusted once and one install.
func TestInstallToolsTrustsEachConfigFile(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "mise"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >>\"$STUB_LOG\"\n")
	if err := os.Chmod(filepath.Join(bin, "mise"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ws := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("STUB_LOG", log)
	for _, name := range []string{"mise.toml", "mise/conf.d/web/mise.toml", "mise/conf.d/node.local.toml"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(ws, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(ws, name), "[tools]\n")
	}
	if err := InstallTools(context.Background(), ws); err != nil {
		t.Fatal(err)
	}
	want := "trust " + filepath.Join(ws, "mise/conf.d/node.local.toml") + "\n" +
		"trust " + filepath.Join(ws, "mise/conf.d/web/mise.toml") + "\n" +
		"trust " + filepath.Join(ws, "mise.toml") + "\n" +
		"install\n"
	if got := readFile(t, log); got != want {
		t.Errorf("mise calls = %q, want %q", got, want)
	}
}

func TestRunReturnsNilWhenCancelledWhileWaiting(t *testing.T) {
	c := Config{Home: t.TempDir(), AnnotationsFile: filepath.Join(t.TempDir(), "annotations"), Poll: 10 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	var l logs
	if err := Run(ctx, c, l.f); err != nil {
		t.Errorf("err = %v, want nil after a cancel", err)
	}
	if !strings.Contains(l.String(), "waiting for the claim's annotations") {
		t.Errorf("Run did not reach the wait: %s", l.String())
	}
}

func TestPreinstallToolsStopsAtItsTimeout(t *testing.T) {
	bin := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "pid")
	stub := "#!/bin/sh\nsleep 30 &\necho $! >\"$STUB_PID\"\nwait\n"
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte(stub), 0o700); err != nil { //nolint:gosec // an executable stub
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("STUB_PID", pidFile)
	c := Config{Home: t.TempDir(), Tools: []string{"go@1.27.4"}, ToolsTimeout: 500 * time.Millisecond}
	var l logs
	start := time.Now()
	err := PreinstallTools(context.Background(), c, l.f)
	if err == nil || !strings.Contains(err.Error(), "stopped after 500ms") {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("returned after %s", d)
	}
	data, err := os.ReadFile(pidFile) //nolint:gosec // a path the test made
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("mise's child %d is still running", pid)
}
