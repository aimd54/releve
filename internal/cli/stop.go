// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/report"
	"github.com/aimd54/releve/internal/sessioninit"
)

// flushTimeout bounds session-init flush, which fetches and pushes up
// to two stores.
const flushTimeout = 3 * time.Minute

// StopOptions are stop's flags.
type StopOptions struct {
	Name  string
	Force bool // stop despite unpushed work or undelivered memories
}

// Stop ends a session: it checks that the work is pushed, delivers the
// memories and private files, logs a Claude session out, and deletes the
// claim, which takes the sandbox, the pod and the volume with it.
func (a App) Stop(ctx context.Context, o StopOptions) error {
	cl, err := a.target(ctx, o.Name)
	if err != nil {
		return err
	}
	pod, err := a.running(ctx, cl)
	if err != nil {
		if !o.Force {
			return fmt.Errorf("%w: its work cannot be checked; --force stops it without checking", err)
		}
		a.warnf("%v: stopping without checking its work", err)
	} else if err := a.drain(ctx, cl, pod, o.Force); err != nil {
		return err
	}
	if err := a.Claims.Delete(ctx, cl.Name); err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "session %s stopped: the claim is deleted, and its sandbox, pod and volume follow\n", cl.Name)
	return nil
}

// drain checks the work, delivers memories and private files, checks the
// work again, and logs Claude out. A failed check or delivery is an error
// unless force.
func (a App) drain(ctx context.Context, cl claim.Claim, pod claim.Pod, force bool) error {
	refuse := func(msg string) error {
		if msg == "" {
			return nil
		}
		if !force {
			return fmt.Errorf("session %s: %s; --force stops it anyway", cl.Name, msg)
		}
		a.warnf("session %s: %s", cl.Name, msg)
		return nil
	}
	if err := refuse(a.checkWork(ctx, pod)); err != nil {
		return err
	}
	fctx, cancel := context.WithTimeout(ctx, flushTimeout)
	var f report.Flush
	err := a.execReport(fctx, pod.Name, &f, "flush")
	cancel()
	problems := f.Problems()
	if err != nil {
		problems = []string{err.Error()}
	}
	switch {
	case len(problems) > 0:
		if err := refuse("memories and private files did not reach their stores: " + strings.Join(problems, "; ")); err != nil {
			return err
		}
	case f.Configured:
		fmt.Fprintf(a.Stdout, "delivered: %s\n", f.Summary())
	default:
		a.warnf("session %s has no state repository: memories and private files are not kept", cl.Name)
	}
	// The agent may have worked while the stores were filled.
	if err := refuse(a.checkWork(ctx, pod)); err != nil {
		return err
	}
	switch pod.Agent {
	case sessioninit.AgentOpencode:
	case "":
		a.warnf("pod %s names no agent: logging Claude out in case", pod.Name)
		a.logout(ctx, pod)
	default:
		a.logout(ctx, pod)
	}
	return nil
}

// checkWork runs session-init check in pod and says what deleting the
// workspace would lose, or nothing when the report shows it clean.
func (a App) checkWork(ctx context.Context, pod claim.Pod) string {
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var w report.Work
	err := a.execReport(cctx, pod.Name, &w, "check")
	return workProblem(w, err)
}

func workProblem(w report.Work, err error) string {
	switch {
	case err != nil:
		return "its work could not be checked: " + err.Error()
	case w.Error != "":
		return "its work could not be checked: " + w.Error
	case w.Head == "":
		return "its work could not be checked: session-init check reported no commit"
	case !w.Clean():
		return "it holds work its remote does not: " + describeWork(w, nil)
	}
	return ""
}

// logout logs Claude out. Failures are warnings: the credentials file
// goes with the volume when the claim is deleted.
func (a App) logout(ctx context.Context, pod claim.Pod) {
	var l report.Logout
	if err := a.execReport(ctx, pod.Name, &l, "logout"); err != nil {
		a.warnf("Claude logout: %v; revoke the login from the account if it may have been copied", err)
		return
	}
	if l.LogoutError != "" {
		a.warnf("%s; revoke the login from the account if it may have been copied", l.LogoutError)
	}
	if !l.CredentialsRemoved {
		a.warnf("the Claude credentials file is still in the pod: %s", l.Error)
	}
}
