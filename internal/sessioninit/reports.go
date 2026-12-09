// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"strconv"
	"strings"

	"github.com/aimd54/releve/internal/report"
)

// CheckWork fetches origin through the gate, pruning branches deleted
// on the forge, and reports what deleting the workspace would lose:
// changed and untracked paths, commits that no origin branch holds, and
// stashes.
func CheckWork(ctx context.Context, ws string) report.Work {
	var w report.Work
	fail := func(err error) report.Work {
		w.Error = err.Error()
		return w
	}
	if _, err := git(ctx, ws, "fetch", "--quiet", "--prune", "origin"); err != nil {
		return fail(err)
	}
	w.Branch, _ = git(ctx, ws, "symbolic-ref", "--quiet", "--short", "HEAD")
	head, err := git(ctx, ws, "rev-parse", "HEAD")
	if err != nil {
		return fail(err)
	}
	w.Head = head
	status, err := git(ctx, ws, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return fail(err)
	}
	w.Dirty = lines(status)
	n, err := git(ctx, ws, "rev-list", "--count", "HEAD", "--branches", "--not", "--remotes=origin")
	if err != nil {
		return fail(err)
	}
	if w.Unpushed, err = strconv.Atoi(n); err != nil {
		return fail(err)
	}
	stashes, err := git(ctx, ws, "stash", "list")
	if err != nil {
		return fail(err)
	}
	w.Stashes = lines(stashes)
	return w
}

// lines counts the lines of git's trimmed output.
func lines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}
