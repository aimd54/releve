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

// creatingPrefix starts the name of a mirror's directory until the mirror
// is configured.
const creatingPrefix = ".creating-"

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
// When ctx ends before the mirror is free, Refresh does nothing. Once
// started, it goes on after ctx ends: git killed during a fetch can leave
// locks that make the next one fail.
func (m *Mirrors) Refresh(ctx context.Context, repo string) error {
	unlock := m.lock(repo)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("gate: the client left: %w", err)
	}
	ctx = context.WithoutCancel(ctx)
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
	if err != nil {
		return errors.Join(err, removePartial(dir))
	}
	return nil
}

// removePartial removes the partial packs and objects that a failed fetch
// leaves in the mirror at dir. A repack git runs in the background may
// lose its temporary files to it: that repack fails, and the mirror keeps
// its packs.
func removePartial(dir string) error {
	for _, pattern := range []string{"pack/tmp_*", "??/tmp_obj_*"} {
		files, err := filepath.Glob(filepath.Join(dir, "objects", pattern))
		if err != nil {
			return fmt.Errorf("gate: %w", err)
		}
		for _, f := range files {
			if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("gate: %w", err)
			}
		}
	}
	return nil
}

// removeRemains removes what git commands killed with an earlier gate left
// in the mirror at dir: locks, temporary files and the marks that keep a
// pack from being repacked. No git command may be running in the mirror.
// No branch or tag is matched: git refuses a ref name that ends in .lock.
func removeRemains(dir string) error {
	objects := filepath.Join(dir, "objects")
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		inObjects := strings.HasPrefix(p, objects+string(filepath.Separator))
		if !strings.HasSuffix(name, ".lock") && (!inObjects || !strings.HasPrefix(name, "tmp_") &&
			!strings.HasPrefix(name, ".tmp-") && !strings.HasSuffix(name, ".keep")) {
			return nil
		}
		if err := os.RemoveAll(p); err != nil { //nolint:gosec // the gate alone writes here, and it serves nothing yet
			return err
		}
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	return nil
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
	tmp, err := os.MkdirTemp(parent, creatingPrefix)
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if _, err := m.git(ctx, "", nil, "init", "--quiet", "--bare", tmp); err != nil {
		return err
	}
	if err := m.configure(ctx, tmp); err != nil {
		return err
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

// configure writes into the mirror at dir the settings every mirror
// carries: the gate's hooks, pushes and partial clones served, and
// pushed objects checked.
func (m *Mirrors) configure(ctx context.Context, dir string) error {
	for _, kv := range [][2]string{
		{"core.hooksPath", m.cfg.HooksDir},
		{"http.receivepack", "true"},
		{"uploadpack.allowFilter", "true"},
		{"receive.fsckObjects", "true"},
		{"receive.fsck.hasDot", "error"},
		{"receive.fsck.hasDotdot", "error"},
		{"receive.fsck.hasDotgit", "error"},
	} {
		if _, err := m.git(ctx, "", nil, "-C", dir, "config", kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

// Recover readies the mirrors an earlier gate left under the root, before
// any request is served: it removes what that gate's git commands left
// when they were killed, unfinished mirrors included, and writes the
// settings configure writes.
func (m *Mirrors) Recover(ctx context.Context) error {
	unfinished, err := filepath.Glob(filepath.Join(m.cfg.Root, "*", creatingPrefix+"*"))
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	for _, dir := range unfinished {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("gate: %w", err)
		}
	}
	dirs, err := filepath.Glob(filepath.Join(m.cfg.Root, "*", "*.git"))
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	for _, dir := range dirs {
		if err := removeRemains(dir); err != nil {
			return err
		}
		if err := m.configure(ctx, dir); err != nil {
			return err
		}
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
