// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package local reads the workstation's checkout a session is started
// from.
package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// Checkout is what start takes from the checkout.
type Checkout struct {
	Repository string // owner/name, from origin's URL
	Branch     string // the current branch; empty when HEAD is detached
	Project    string // gellee project: the main working tree's parent and name
}

// Read reads the checkout holding dir.
func Read(ctx context.Context, dir string) (Checkout, error) {
	origin, err := git(ctx, dir, "config", "--get", "remote.origin.url")
	if err != nil {
		return Checkout{}, fmt.Errorf("local: %s has no origin remote: %w", dir, err)
	}
	repo, err := RepositoryFromURL(origin)
	if err != nil {
		return Checkout{}, err
	}
	branch, _ := git(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Checkout{}, fmt.Errorf("local: %w", err)
	}
	tree := filepath.Dir(common) // the main working tree, also from a worktree
	project := filepath.Base(filepath.Dir(tree)) + "/" + filepath.Base(tree)
	return Checkout{Repository: repo, Branch: branch, Project: project}, nil
}

// RepositoryFromURL reads owner/name from a forge URL: scp-like
// (user@host:owner/name.git), ssh:// or https://.
func RepositoryFromURL(raw string) (string, error) {
	var p string
	switch {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("local: origin %q: %w", raw, err)
		}
		p = u.Path
	case strings.Contains(raw, ":"):
		_, p, _ = strings.Cut(raw, ":")
	default:
		return "", fmt.Errorf("local: origin %q is not a forge URL", raw)
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	if !session.ValidRepository(p) {
		return "", fmt.Errorf("local: origin %q does not name owner/name", raw)
	}
	return p, nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // an argument vector built here, no shell
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && stderr.Len() == 0 {
			return "", fmt.Errorf("git %s: exit %d", strings.Join(args, " "), ee.ExitCode())
		}
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
