// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package cli is releve's command-line tool: it starts, lists, reaches
// and stops sessions through kubectl and the user's kubectl configuration.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/kube"
	"github.com/aimd54/releve/internal/local"
)

// errUsage marks a command line that cannot run: exit status 2.
var errUsage = errors.New("usage")

// App runs the commands.
type App struct {
	Claims   claim.Client
	Dir      string // the working directory, inside the checkout
	Stdout   io.Writer
	Stderr   io.Writer
	Poll     time.Duration           // interval between checks while waiting
	Now      func() time.Time        // for ages in list
	Browse   func(url string) error  // opens a browser
	Dial     func(addr string) error // checks that a local port answers
	FreePort func() (int, error)     // picks a free local port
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
		return p, fmt.Errorf("session %s has no running pod", cl.Name)
	}
	return p, err
}
