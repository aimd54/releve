// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Mirrors keeps one bare mirror per repository under the root, one
// refresh or push at a time per repository. Its git commands receive only the
// variables inheritedEnv names, as the hook does.
type Mirrors struct {
	cfg   Config
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewMirrors returns the mirrors of c.
func NewMirrors(c Config) *Mirrors {
	return &Mirrors{cfg: c, locks: map[string]*sync.Mutex{}}
}

// git runs git with the variables of the gate's environment that
// inheritedEnv names.
func (m *Mirrors) git(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	return runGitFrom(ctx, inherited(os.Environ()), dir, env, args...)
}

func (m *Mirrors) lock(repo string) func() {
	m.mu.Lock()
	l, ok := m.locks[repo]
	if !ok {
		l = &sync.Mutex{}
		m.locks[repo] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Refresh creates repo's mirror when it is missing, then fetches every
// branch and tag from the forge, pruning what the forge no longer has.
func (m *Mirrors) Refresh(ctx context.Context, repo string) error {
	unlock := m.lock(repo)
	defer unlock()
	auth, err := ForgeEnv(m.cfg)
	if err != nil {
		return err
	}
	dir := m.cfg.MirrorDir(repo)
	up := m.cfg.UpstreamURL(repo)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := m.create(ctx, dir, up, auth); err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	_, err = m.git(ctx, dir, auth, "fetch", "--quiet", "--prune", "--no-write-fetch-head", up,
		"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
	return err
}

// create builds a bare mirror that serves pushes and partial clones,
// runs the gate's hooks, and points HEAD where the forge's does, in a
// sibling directory that it renames to dir once complete. The forge's
// URL is kept under no remote: a push forwarded from the quarantine must
// not update a local ref.
func (m *Mirrors) create(ctx context.Context, dir, up string, auth []string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".creating-")
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, args := range [][]string{
		{"init", "--quiet", "--bare", tmp},
		{"-C", tmp, "config", "core.hooksPath", m.cfg.HooksDir},
		{"-C", tmp, "config", "http.receivepack", "true"},
		{"-C", tmp, "config", "uploadpack.allowFilter", "true"},
		{"-C", tmp, "config", "receive.fsckObjects", "true"},
		{"-C", tmp, "config", "receive.fsck.hasDot", "error"},
		{"-C", tmp, "config", "receive.fsck.hasDotdot", "error"},
		{"-C", tmp, "config", "receive.fsck.hasDotgit", "error"},
	} {
		if _, err := m.git(ctx, "", nil, args...); err != nil {
			return err
		}
	}
	out, err := m.git(ctx, "", auth, "ls-remote", "--symref", up, "HEAD")
	if err != nil {
		return err
	}
	if target := symrefHead(out); target != "" {
		if _, err := m.git(ctx, tmp, nil, "symbolic-ref", "HEAD", target); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	return nil
}

// symrefHead returns the branch HEAD names in ls-remote --symref output,
// or "".
func symrefHead(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		rest, ok := strings.CutPrefix(line, "ref: ")
		if !ok {
			continue
		}
		target, name, ok := strings.Cut(rest, "\t")
		if ok && name == "HEAD" && strings.HasPrefix(target, "refs/heads/") {
			return target
		}
	}
	return ""
}
