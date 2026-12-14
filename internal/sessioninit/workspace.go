// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// commitMsgHook drops the committer's sign-off, which git commit -s adds,
// and signs off once as the configured author, on that author's commits only.
const commitMsgHook = `#!/bin/sh
# Written by session-init: the configured author's sign-off, once, on that
# author's commits only; none by the committer.
author=$(git var GIT_AUTHOR_IDENT) || exit 1
committer=$(git var GIT_COMMITTER_IDENT) || exit 1
author="${author%%>*}>"
committer="${committer%%>*}>"
configured="$(git config author.name) <$(git config author.email)>"
if [ "$committer" != "$configured" ]; then
  grep -vxF "Signed-off-by: $committer" "$1" > "$1.tmp"
  [ $? -le 1 ] || exit 1
  mv -f "$1.tmp" "$1" || exit 1
fi
[ "$author" = "$configured" ] || exit 0
exec git interpret-trailers --in-place --if-exists addIfDifferent \
  --trailer "Signed-off-by: $configured" "$1"
`

// gitEnv is the process environment without GIT_ variables, so git reads
// only the session's own configuration, and never prompts.
func gitEnv() []string {
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

// git runs git in dir and returns its trimmed standard output.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // an argument vector built here, no shell
	cmd.Dir = dir
	cmd.Env = gitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// SetupGit writes the session's global git configuration: the user as
// author, the forge account as committer, no signing, the sign-off hook,
// and the forge's URLs rewritten to the push gate.
func SetupGit(ctx context.Context, c Config) error {
	if err := os.MkdirAll(c.HooksDir(), 0o700); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	if err := writeFile(filepath.Join(c.HooksDir(), "commit-msg"), []byte(commitMsgHook), 0o700); err != nil {
		return err
	}
	for _, kv := range [][2]string{
		{"user.name", c.AuthorName}, {"user.email", c.AuthorEmail},
		{"author.name", c.AuthorName}, {"author.email", c.AuthorEmail},
		{"committer.name", c.CommitterName}, {"committer.email", c.CommitterEmail},
		{"commit.gpgSign", "false"}, {"tag.gpgSign", "false"},
		{"core.hooksPath", c.HooksDir()},
		{"push.autoSetupRemote", "true"},
		{"url." + c.GateURL + "/.insteadOf", c.ForgeURL + "/"},
	} {
		if _, err := git(ctx, c.Home, "config", "--global", kv[0], kv[1]); err != nil {
			return fmt.Errorf("sessioninit: %w", err)
		}
	}
	// Drop the rewrite of the forge's URLs to an earlier gate URL.
	rules, err := git(ctx, c.Home, "config", "--global", "--get-regexp", `^url\..*\.insteadof$`)
	if err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	for _, line := range strings.Split(rules, "\n") {
		key, value, _ := strings.Cut(line, " ")
		if value != c.ForgeURL+"/" || key == "url."+c.GateURL+"/.insteadof" {
			continue
		}
		if _, err := git(ctx, c.Home, "config", "--global", "--unset-all", key); err != nil {
			return fmt.Errorf("sessioninit: %w", err)
		}
	}
	return nil
}

// PrepareWorkspace returns the checkout of s's branch: the one a previous
// start left on the volume, or a new partial clone through the gate. A
// new clone is made beside the workspace and moved into place once
// checked out, so an interrupted clone is never taken for a workspace.
func PrepareWorkspace(ctx context.Context, c Config, s session.Session) (string, error) {
	ws := c.Workspace(s)
	repoURL := c.RepoURL(s.Repository)
	if _, err := os.Stat(filepath.Join(ws, ".git")); err == nil {
		got, err := git(ctx, ws, "config", "--get", "remote.origin.url")
		if err != nil {
			return "", fmt.Errorf("sessioninit: workspace %s: %w", ws, err)
		}
		if got != repoURL {
			return "", fmt.Errorf("sessioninit: workspace %s holds %s, want %s", ws, got, repoURL)
		}
		return ws, nil
	}
	partial := ws + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		return "", fmt.Errorf("sessioninit: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(ws), 0o750); err != nil {
		return "", fmt.Errorf("sessioninit: %w", err)
	}
	if err := clone(ctx, repoURL, partial, s.Branch); err != nil {
		_ = os.RemoveAll(partial)
		return "", err
	}
	if err := os.Rename(partial, ws); err != nil {
		return "", fmt.Errorf("sessioninit: %w", err)
	}
	return ws, nil
}

// clone makes a blobless clone of repoURL in dir and checks out branch:
// tracking the forge's branch when it exists, else new from the
// repository's default branch.
func clone(ctx context.Context, repoURL, dir, branch string) error {
	if _, err := git(ctx, "", "clone", "--quiet", "--filter=blob:none", "--no-checkout", "--origin", "origin", repoURL, dir); err != nil {
		return fmt.Errorf("sessioninit: clone: %w", err)
	}
	start := []string{"checkout", "--quiet", "-b", branch, "--no-track", "origin/HEAD"}
	if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch); err == nil {
		start = []string{"checkout", "--quiet", "-b", branch, "--track", "origin/" + branch}
	}
	if _, err := git(ctx, dir, start...); err != nil {
		return fmt.Errorf("sessioninit: check out %s: %w", branch, err)
	}
	return nil
}

// PrepareState clones gellee's state repository through the gate, or
// brings an existing clone up to its remote, fast-forward only. A failed
// update is passed to warn: the clone stays usable.
func PrepareState(ctx context.Context, c Config, warn func(string, ...any)) error {
	if c.StateRepo == "" {
		return nil
	}
	if err := os.MkdirAll(c.ProjectsRoot(), 0o750); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	dir := c.StateDir()
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		if _, err := git(ctx, dir, "pull", "--quiet", "--ff-only"); err != nil {
			warn("warning: the state repository could not be updated: %v", err)
		}
		return nil
	}
	partial := dir + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	if _, err := git(ctx, "", "clone", "--quiet", "--branch", c.StateBranch, c.RepoURL(c.StateRepo), partial); err != nil {
		_ = os.RemoveAll(partial)
		return fmt.Errorf("sessioninit: state repository: %w", err)
	}
	if err := os.Rename(partial, dir); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	return nil
}
