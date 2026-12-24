// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/kube"
	"github.com/aimd54/releve/internal/local"
	"github.com/aimd54/releve/internal/session"
	"github.com/aimd54/releve/internal/sessioninit"
)

// StartOptions are start's flags.
type StartOptions struct {
	Profile string
	Branch  string        // empty for the checkout's current branch
	Project string        // empty for the checkout's gellee project
	Timeout time.Duration // for the claim to be ready and its pod to run
	NoLogin bool          // skip the Claude login
}

// Start claims a session for the checkout's repository and branch,
// waits for its pod, and logs a Claude session in.
func (a App) Start(ctx context.Context, o StartOptions) error {
	if o.Profile == "" {
		return fmt.Errorf("%w: --profile is required", errUsage)
	}
	co, err := local.Read(ctx, a.Dir)
	if err != nil {
		return err
	}
	if o.Branch != "" {
		co.Branch = o.Branch
	}
	if o.Project != "" {
		co.Project = o.Project
	}
	if co.Branch == "" {
		return errors.New("HEAD is detached: name the branch with --branch")
	}
	if !strings.HasPrefix(co.Branch, session.BranchPrefix) {
		return fmt.Errorf("branch %s: sessions work on %s<topic> branches only, the only ones the forge account may push",
			co.Branch, session.BranchPrefix)
	}
	req := claim.Request{Repository: co.Repository, Branch: co.Branch, Project: co.Project, Profile: o.Profile}
	if err := req.Validate(); err != nil {
		return err
	}
	held, err := a.Claims.ForKey(ctx, claim.Key(req.Repository, req.Branch))
	if err != nil {
		return err
	}
	if len(held) > 0 {
		if held[0].Paused() {
			return fmt.Errorf("session %s on %s %s is paused: releve resume %s starts it again",
				held[0].Name, req.Repository, req.Branch, held[0].Name)
		}
		return fmt.Errorf("session %s already runs on %s %s: two sessions would push the same branch",
			held[0].Name, req.Repository, req.Branch)
	}
	name := claim.Name(req.Repository, req.Branch)
	_, err = a.Claims.Create(ctx, req)
	if kube.IsAlreadyExists(err) {
		return fmt.Errorf("session %s already exists for %s %s; it may still be stopping", name, req.Repository, req.Branch)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "session %s: %s on %s, profile %s\n", name, req.Repository, req.Branch, req.Profile)
	wctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	cl, err := a.Claims.WaitReady(wctx, name, a.Poll, func(c claim.Claim) {
		fmt.Fprintf(a.Stderr, "waiting: %s: %s\n", c.Reason, c.Message)
	})
	if err != nil {
		return fmt.Errorf("%w; the claim is kept: releve stop --force %s deletes it", err, name)
	}
	pod, err := a.Claims.WaitPod(wctx, cl, a.Poll)
	if err != nil {
		return fmt.Errorf("%w; the claim is kept: releve stop --force %s deletes it", err, name)
	}
	if pod.Agent == sessioninit.AgentClaude && !o.NoLogin {
		if err := a.login(ctx, pod); err != nil {
			return fmt.Errorf("%w; retry with releve login %s", err, name)
		}
	}
	a.next(name, pod)
	return nil
}

// Login logs a Claude session in again.
func (a App) Login(ctx context.Context, name string) error {
	cl, err := a.target(ctx, name)
	if err != nil {
		return err
	}
	pod, err := a.running(ctx, cl)
	if err != nil {
		return err
	}
	if pod.Agent != sessioninit.AgentClaude {
		return fmt.Errorf("session %s runs %s, which has no Claude login", cl.Name, pod.Agent)
	}
	return a.login(ctx, pod)
}

func (a App) login(ctx context.Context, pod claim.Pod) error {
	fmt.Fprintln(a.Stdout, "log the session in to Claude: open the link below, then paste the code back")
	if err := a.Claims.ExecTTY(ctx, pod.Name, "claude", "auth", "login"); err != nil {
		return fmt.Errorf("claude auth login: %w", err)
	}
	return nil
}

// next says how to reach the session and how to end it.
func (a App) next(name string, pod claim.Pod) {
	switch pod.Interface {
	case sessioninit.InterfaceRemoteControl:
		fmt.Fprintf(a.Stdout, "steer it from the claude.ai app: Remote Control session %s; releve open %s prints its link\n", name, name)
	case sessioninit.InterfaceOpencodeWeb:
		fmt.Fprintf(a.Stdout, "reach it with releve open %s\n", name)
	default:
		fmt.Fprintf(a.Stdout, "reach it with releve attach %s\n", name)
	}
	fmt.Fprintf(a.Stdout, "releve stop %s ends it once the branch is pushed\n", name)
}
