// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/kube"
)

// PauseOptions are pause's and resume's flags.
type PauseOptions struct {
	Name    string
	Timeout time.Duration // for the pod to end, or to run again
}

// Pause ends the session's pod and keeps its volume. The claim reads
// suspended while the pod is in its grace period, so the wait is on the
// Sandbox.
func (a App) Pause(ctx context.Context, o PauseOptions) error {
	cl, box, err := a.sandbox(ctx, o.Name)
	if err != nil {
		return err
	}
	if box.Mode == claim.ModeSuspended && box.Suspended {
		fmt.Fprintf(a.Stdout, "session %s is already paused; releve resume %s starts it again\n", cl.Name, cl.Name)
		return nil
	}
	a.warnf("the running processes of session %s end; its workspace stays", cl.Name)
	if err := a.Claims.SetMode(ctx, cl.Sandbox, claim.ModeSuspended); err != nil {
		return pauseRight(err)
	}
	wctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	if err := a.Claims.WaitSuspended(wctx, cl.Sandbox, a.Poll); err != nil {
		return fmt.Errorf("%w; releve pause %s waits again", err, cl.Name)
	}
	fmt.Fprintf(a.Stdout, "session %s paused: its pod is gone and its volume kept; releve resume %s starts it again\n", cl.Name, cl.Name)
	return nil
}

// Resume starts a paused session's pod on the volume it left.
func (a App) Resume(ctx context.Context, o PauseOptions) error {
	cl, box, err := a.sandbox(ctx, o.Name)
	if err != nil {
		return err
	}
	if box.Mode == claim.ModeRunning && cl.Ready {
		if pod, err := a.Claims.Pod(ctx, cl); err == nil {
			fmt.Fprintf(a.Stdout, "session %s already runs\n", cl.Name)
			a.next(cl.Name, pod)
			return nil
		}
	}
	if err := a.Claims.SetMode(ctx, cl.Sandbox, claim.ModeRunning); err != nil {
		return pauseRight(err)
	}
	wctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	// WaitReady's claim is empty when its first read fails.
	name := cl.Name
	again := func(err error) error { return fmt.Errorf("%w; releve resume %s waits again", err, name) }
	cl, err = a.Claims.WaitReady(wctx, name, a.Poll, func(c claim.Claim) {
		fmt.Fprintf(a.Stderr, "waiting: %s: %s\n", c.Reason, c.Message)
	})
	if err != nil {
		return again(err)
	}
	pod, err := a.Claims.WaitPod(wctx, cl, a.Poll)
	if err != nil {
		return again(err)
	}
	fmt.Fprintf(a.Stdout, "session %s resumed\n", cl.Name)
	a.next(cl.Name, pod)
	return nil
}

// sandbox is the session named, as target finds it, with its Sandbox.
func (a App) sandbox(ctx context.Context, name string) (claim.Claim, claim.Sandbox, error) {
	cl, err := a.target(ctx, name)
	if err != nil {
		return cl, claim.Sandbox{}, err
	}
	switch {
	case cl.Deleting:
		return cl, claim.Sandbox{}, fmt.Errorf("session %s is being deleted", cl.Name)
	case cl.Expired():
		return cl, claim.Sandbox{}, fmt.Errorf("session %s has expired", cl.Name)
	case cl.Sandbox == "":
		return cl, claim.Sandbox{}, fmt.Errorf("session %s has no sandbox yet", cl.Name)
	}
	box, err := a.Claims.Sandbox(ctx, cl.Sandbox)
	return cl, box, pauseRight(err)
}

// pauseRight says which chart value grants what err was refused.
func pauseRight(err error) error {
	if kube.IsForbidden(err) {
		return fmt.Errorf("%w; the chart's pause.enabled lets session users pause and resume", err)
	}
	return err
}
