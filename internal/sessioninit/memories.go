// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// PrepareMemories clones the memory store through the gate, or keeps the
// clone a previous start left, and joins it once: gellee memories adopt
// --apply copies the store's rules file and memories into ~/.claude and
// pushes to the session's branch. A clone that has joined syncs through
// gellee's session start and flush instead. It does nothing without a
// memory store.
func PrepareMemories(ctx context.Context, c Config, s session.Session) error {
	if c.MemoryRepo == "" {
		return nil
	}
	dir := c.MemoryDir()
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		partial := dir + ".partial"
		if err := os.RemoveAll(partial); err != nil {
			return fmt.Errorf("sessioninit: %w", err)
		}
		// A plain clone records origin/HEAD, which gellee reads as the
		// store's default branch.
		if _, err := git(ctx, "", "clone", "--quiet", c.RepoURL(c.MemoryRepo), partial); err != nil {
			_ = os.RemoveAll(partial)
			return fmt.Errorf("sessioninit: memory store: %w", err)
		}
		if err := os.Rename(partial, dir); err != nil {
			return fmt.Errorf("sessioninit: %w", err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "gellee", "synced")); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(c.Home, ".claude"), 0o700); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	args := append([]string{"memories", "adopt", "--apply"}, c.MemoryFlags(s)...)
	cmd := exec.CommandContext(ctx, filepath.Join(c.GelleeDir, "bin", "gellee"), args...) //nolint:gosec // an argument vector built here, no shell
	cmd.Env = append(gitEnv(), c.GelleeEnv(s)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sessioninit: gellee memories adopt: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
