// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// SetupClaude writes Claude Code's first-run state, under Claude Code's
// own lock on ~/.claude.json, and, when gellee has a state repository,
// gellee's hooks, variables and /handoff skill.
func SetupClaude(c Config, s session.Session, ws string) error {
	err := updateLocked(filepath.Join(c.Home, ".claude.json"), func(b []byte) ([]byte, error) {
		return ClaudeState(b, ws)
	})
	if err != nil || c.StateRepo == "" {
		return err
	}
	dir := filepath.Join(c.Home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	bin := filepath.Join(c.GelleeDir, "bin")
	hooks := []Hook{
		{"SessionStart", filepath.Join(bin, "gellee-session-start")},
		{"UserPromptSubmit", filepath.Join(bin, "gellee-prompt")},
	}
	env := map[string]string{}
	for _, kv := range c.GelleeEnv(s) {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	err = updateFile(filepath.Join(dir, "settings.json"), func(b []byte) ([]byte, error) {
		return ClaudeSettings(b, hooks, env)
	})
	if err != nil {
		return err
	}
	return linkSkill(c)
}

// SetupOpencode writes opencode's configuration and, for the web
// interface, returns the server password, generated at the first start
// and kept on the volume.
func SetupOpencode(c Config) (string, error) {
	dir := filepath.Join(c.Home, ".config", "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("sessioninit: %w", err)
	}
	cfg, err := OpencodeConfig(c.ModelGateway, c.ModelName, c.ModelContext, c.ModelOutput)
	if err != nil {
		return "", err
	}
	if err := writeFile(filepath.Join(dir, "opencode.jsonc"), cfg, 0o600); err != nil {
		return "", err
	}
	if c.StateRepo != "" {
		if err := linkSkill(c); err != nil {
			return "", err
		}
		if err := linkPlugin(c); err != nil {
			return "", err
		}
	}
	if c.Interface != InterfaceOpencodeWeb {
		return "", nil
	}
	return password(c.OpencodePasswordFile())
}

// password reads the password at path, or creates it.
func password(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a fixed path under the session's HOME
	if err == nil {
		p := strings.TrimSpace(string(data))
		if !ValidPassword(p) {
			return "", fmt.Errorf("sessioninit: %s does not hold a password", path)
		}
		return p, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("sessioninit: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("sessioninit: %w", err)
	}
	p, err := NewPassword(rand.Reader)
	if err != nil {
		return "", err
	}
	if err := writeFile(path, []byte(p+"\n"), 0o600); err != nil {
		return "", err
	}
	return p, nil
}

// updateFile replaces path's content with edit's result, mode 0600. A
// missing file is edited as empty.
func updateFile(path string, edit func([]byte) ([]byte, error)) error {
	data, err := os.ReadFile(path) //nolint:gosec // a fixed path under the session's HOME
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("sessioninit: %w", err)
	}
	out, err := edit(data)
	if err != nil {
		return err
	}
	return writeFile(path, out, 0o600)
}

// linkSkill links gellee's /handoff skill into ~/.claude/skills, where
// both agents read skills.
func linkSkill(c Config) error {
	return linkOnce(filepath.Join(c.GelleeDir, "skills", "handoff"), filepath.Join(c.Home, ".claude", "skills", "handoff"))
}

// linkPlugin links gellee's opencode plugin into opencode's global
// plugins, so every request carries the project's status.
func linkPlugin(c Config) error {
	return linkOnce(filepath.Join(c.GelleeDir, "opencode", "gellee-status.ts"),
		filepath.Join(c.Home, ".config", "opencode", "plugins", "gellee-status.ts"))
}

// linkOnce makes link point to target. A symbolic link to another
// target is replaced; anything else already at link is kept.
func linkOnce(target, link string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&fs.ModeSymlink == 0 {
			return nil
		}
		if got, err := os.Readlink(link); err == nil && got == target {
			return nil
		}
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("sessioninit: %w", err)
		}
	}
	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	return nil
}

// LinkPrivate runs gellee private link: the project's private files from
// the state repository appear in the workspace.
func LinkPrivate(ctx context.Context, c Config, ws string) error {
	cmd := exec.CommandContext(ctx, filepath.Join(c.GelleeDir, "bin", "gellee"), "private", "link", "--dir", ws) //nolint:gosec // an argument vector built here, no shell
	cmd.Env = append(gitEnv(), "GELLEE_STATE="+c.StateDir(), "GELLEE_PROJECTS_ROOT="+c.ProjectsRoot())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sessioninit: gellee private link: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
