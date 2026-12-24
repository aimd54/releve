// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package cli is releve's command-line tool: it starts, lists, reaches,
// pauses and stops sessions through kubectl and the user's kubectl
// configuration.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/kube"
	"github.com/aimd54/releve/internal/local"
	"github.com/aimd54/releve/internal/report"
)

// errUsage marks a command line that cannot run: exit status 2.
var errUsage = errors.New("usage")

// App runs the commands.
type App struct {
	Claims   claim.Client
	Dir      string // the working directory, inside the checkout
	Stdout   io.Writer
	Stderr   io.Writer
	Poll     time.Duration          // interval between checks while waiting
	Now      func() time.Time       // for ages in list
	Browse   func(url string) error // opens a browser
	FreePort func() (int, error)    // picks a free local port
}

// target is the session named, or else the session of the checkout's
// repository and current branch.
func (a App) target(ctx context.Context, name string) (claim.Claim, error) {
	if name != "" {
		cl, err := a.Claims.Get(ctx, name)
		if kube.IsNotFound(err) {
			return cl, fmt.Errorf("no session %s", name)
		}
		if err != nil {
			return cl, err
		}
		if cl.Key == "" {
			return cl, fmt.Errorf("claim %s is not a releve session", name)
		}
		return cl, nil
	}
	co, err := local.Read(ctx, a.Dir)
	if err != nil {
		return claim.Claim{}, fmt.Errorf("%w; name the session", err)
	}
	if co.Branch == "" {
		return claim.Claim{}, errors.New("HEAD is detached; name the session")
	}
	cls, err := a.Claims.ForKey(ctx, claim.Key(co.Repository, co.Branch))
	if err != nil {
		return claim.Claim{}, err
	}
	switch len(cls) {
	case 0:
		return claim.Claim{}, fmt.Errorf("no session on %s %s", co.Repository, co.Branch)
	case 1:
		return cls[0], nil
	}
	names := make([]string, 0, len(cls))
	for _, c := range cls {
		names = append(names, c.Name)
	}
	return claim.Claim{}, fmt.Errorf("several sessions on %s %s: %s; name one", co.Repository, co.Branch, strings.Join(names, ", "))
}

// running is cl's pod whose session container runs.
func (a App) running(ctx context.Context, cl claim.Claim) (claim.Pod, error) {
	p, err := a.Claims.Pod(ctx, cl)
	if errors.Is(err, claim.ErrNoPod) {
		if cl.Paused() {
			return p, fmt.Errorf("session %s is paused (releve resume %s starts it again)", cl.Name, cl.Name)
		}
		return p, fmt.Errorf("session %s has no running pod", cl.Name)
	}
	return p, err
}

// checkTimeout bounds session-init check, which fetches through the
// gate.
const checkTimeout = time.Minute

func (a App) warnf(format string, args ...any) {
	fmt.Fprintf(a.Stderr, "warning: "+format+"\n", args...)
}

// execReport runs session-init command in pod and decodes its report
// into v. Missing or malformed output is an error.
func (a App) execReport(ctx context.Context, pod string, v any, command string) error {
	out, err := a.Claims.Exec(ctx, pod, "session-init", command)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("session-init %s: %w", command, err)
	}
	return nil
}

// describeWork says what a workspace holds that its remote does not.
func describeWork(w report.Work, err error) string {
	if err == nil && w.Error != "" {
		err = errors.New(w.Error)
	}
	if err != nil || w.Head == "" {
		return "unknown"
	}
	if w.Clean() {
		return "pushed"
	}
	var parts []string
	if w.Dirty > 0 {
		parts = append(parts, fmt.Sprintf("%d changed", w.Dirty))
	}
	if w.Unpushed > 0 {
		parts = append(parts, fmt.Sprintf("%d unpushed", w.Unpushed))
	}
	if w.Stashes > 0 {
		parts = append(parts, fmt.Sprintf("%d stashed", w.Stashes))
	}
	return strings.Join(parts, ", ")
}
