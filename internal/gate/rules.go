// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// Command is one line of a pre-receive hook's input.
type Command struct{ Old, New, Ref string }

// Role is what a served repository is to the session.
type Role int

// Roles of the three served repositories.
const (
	RoleSession Role = iota + 1
	RoleState
	RoleMemory
)

func isZero(oid string) bool { return strings.Trim(oid, "0") == "" }

// RoleOf returns repo's role for session s; false when the gate does not
// serve repo, and for every repo when the session's own repository is the
// state or memory repository (compared without regard to case).
func (c Config) RoleOf(s session.Session, repo string) (Role, bool) {
	if strings.EqualFold(s.Repository, c.StateRepo) || strings.EqualFold(s.Repository, c.MemoryRepo) {
		return 0, false
	}
	switch repo {
	case s.Repository:
		return RoleSession, true
	case c.StateRepo:
		return RoleState, true
	case c.MemoryRepo:
		return RoleMemory, true
	}
	return 0, false
}

// WantRef is the only ref a push to a repository of this role may update.
func (c Config) WantRef(role Role, s session.Session) string {
	switch role {
	case RoleSession:
		return "refs/heads/" + s.Branch
	case RoleState:
		return "refs/heads/" + c.StateBranch
	case RoleMemory:
		return "refs/heads/releve/" + s.Name
	}
	return ""
}

// RepoOf returns the owner/name of the mirror at gitDir.
func (c Config) RepoOf(gitDir string) (string, error) {
	root, err := filepath.EvalSymlinks(c.Root)
	if err != nil {
		return "", fmt.Errorf("gate: %w", err)
	}
	dir, err := filepath.EvalSymlinks(gitDir)
	if err != nil {
		return "", fmt.Errorf("gate: %w", err)
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return "", fmt.Errorf("gate: %w", err)
	}
	rel = filepath.ToSlash(rel)
	repo := strings.TrimSuffix(rel, ".git")
	if repo == rel || !session.ValidRepository(repo) {
		return "", fmt.Errorf("gate: %s is not a mirror under %s", gitDir, c.Root)
	}
	return repo, nil
}

// CheckRef refuses a deletion, and any ref but want.
func CheckRef(want string, cmd Command) error {
	if isZero(cmd.New) {
		return fmt.Errorf("%s: deletion refused", cmd.Ref)
	}
	if cmd.Ref != want {
		return fmt.Errorf("%s: only %s is accepted", cmd.Ref, want)
	}
	return nil
}

// OwnsStatePath reports whether path in the state repository belongs to
// project: its status file or its private files.
func OwnsStatePath(project, path string) bool {
	return path == project+".md" || strings.HasPrefix(path, "private/"+project+"/")
}

// CheckCommits checks the commits cmd brings into the mirror at gitDir:
// a fast-forward and, for the state repository, no merge commit and no
// path outside the session's project.
func CheckCommits(ctx context.Context, gitDir string, role Role, s session.Session, cmd Command) error {
	revs := []string{cmd.New, "--not", "--all"}
	if !isZero(cmd.Old) {
		if _, err := runGit(ctx, gitDir, nil, "merge-base", "--is-ancestor", cmd.Old, cmd.New); err != nil {
			return fmt.Errorf("%s: not a fast-forward", cmd.Ref)
		}
		revs = []string{cmd.Old + ".." + cmd.New}
	}
	if role != RoleState {
		return nil
	}
	merges, err := runGit(ctx, gitDir, nil, append([]string{"rev-list", "--merges"}, revs...)...)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(merges)) > 0 {
		return fmt.Errorf("%s: merge commits refused", cmd.Ref)
	}
	list, err := runGit(ctx, gitDir, nil, append([]string{"rev-list"}, revs...)...)
	if err != nil {
		return err
	}
	bad := map[string]bool{}
	for _, commit := range strings.Fields(string(list)) {
		out, err := runGit(ctx, gitDir, nil, "diff-tree", "-r", "-z", "--root", "--no-commit-id",
			"--name-only", "--no-renames", commit)
		if err != nil {
			return err
		}
		for _, p := range strings.Split(string(out), "\x00") {
			if p != "" && !OwnsStatePath(s.Project, p) {
				bad[p] = true
			}
		}
	}
	if len(bad) == 0 {
		return nil
	}
	paths := make([]string, 0, len(bad))
	for p := range bad {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if len(paths) > 3 {
		paths = paths[:3]
	}
	return fmt.Errorf("%s: paths outside the project %s: %s", cmd.Ref, s.Project, strings.Join(paths, ", "))
}
