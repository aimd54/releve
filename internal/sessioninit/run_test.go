// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
