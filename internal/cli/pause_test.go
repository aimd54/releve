// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

const (
	getSandbox   = "get sandboxes.agents.x-k8s.io " + sessionName
	patchSandbox = "patch sandboxes.agents.x-k8s.io " + sessionName + " --type=merge -p "
	toSuspended  = patchSandbox + `{"spec":{"operatingMode":"Suspended"}}`
	toRunning    = patchSandbox + `{"spec":{"operatingMode":"Running"}}`
)

var (
	boxRunning = claimtest.Sandbox{Name: sessionName}
	boxPausing = claimtest.Sandbox{Name: sessionName, Mode: "Suspended", Suspended: "False", Reason: "PodTerminating"}
	boxPaused  = claimtest.Sandbox{Name: sessionName, Mode: "Suspended", Suspended: "True", Reason: "PodTerminated"}
)

func pausedClaim() claimtest.Claim {
	c := readyClaim
	c.Ready, c.Reason, c.Message = "False", "SandboxSuspended", "Sandbox is suspended"
	return c
}

func out(items ...interface{ JSON() string }) []kubetest.Result {
	var rs []kubetest.Result
	for _, i := range items {
		rs = append(rs, kubetest.Result{Out: i.JSON()})
	}
	return rs
}

func pauseOpts() PauseOptions { return PauseOptions{Name: sessionName, Timeout: 5 * time.Second} }

func TestPauseWaitsForThePodToEnd(t *testing.T) {
	h := newHarness(t)
	// The claim reads suspended while the pod is in its grace period.
	h.fake.On(getClaim, out(readyClaim, pausedClaim())...)
	h.fake.On(getSandbox, out(boxRunning, boxPausing, boxPausing, boxPaused)...)
	h.fake.On(patchSandbox)
	if err := h.app.Pause(context.Background(), pauseOpts()); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Calls(toSuspended)); n != 1 {
		t.Errorf("suspended %d times, want 1", n)
	}
	if n := len(h.fake.Calls(getSandbox)); n != 4 {
		t.Errorf("read the sandbox %d times, want 4", n)
	}
	if !strings.Contains(h.stdout.String(), "session "+sessionName+" paused") {
		t.Errorf("stdout = %q", h.stdout.String())
	}
	if !strings.Contains(h.stderr.String(), "running processes") {
		t.Errorf("stderr = %q", h.stderr.String())
	}
}

func TestPauseOfAPausedSessionChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getClaim, out(pausedClaim())...)
	h.fake.On(getSandbox, out(boxPaused)...)
	if err := h.app.Pause(context.Background(), pauseOpts()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.stdout.String(), "already paused") || len(h.fake.Calls("patch")) != 0 {
		t.Errorf("stdout = %q, patches %+v", h.stdout.String(), h.fake.Calls("patch"))
	}
}

func TestPauseAndResumeRefuseASessionThatCannotSwitch(t *testing.T) {
	deleting, expired, unnamed := readyClaim, readyClaim, readyClaim
	deleting.Deleting = true
	expired.Ready, expired.Reason = "False", "ClaimExpired"
	unnamed.Ready, unnamed.Reason, unnamed.NoSandbox = "False", "SandboxMissing", true
	for want, cl := range map[string]claimtest.Claim{"being deleted": deleting, "expired": expired, "no sandbox": unnamed} {
		for name, run := range map[string]func(App) error{
			"pause":  func(a App) error { return a.Pause(context.Background(), pauseOpts()) },
			"resume": func(a App) error { return a.Resume(context.Background(), pauseOpts()) },
		} {
			t.Run(name+" "+want, func(t *testing.T) {
				h := newHarness(t)
				h.fake.On(getClaim, out(cl)...)
				if err := run(h.app); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want %q", err, want)
				}
			})
		}
	}
}

func TestPauseWithoutTheRightNamesTheChartValue(t *testing.T) {
	denied := &kube.Error{Code: 1, Stderr: `Error from server (Forbidden): sandboxes.agents.x-k8s.io "x" is forbidden`}
	for name, set := range map[string]func(*harness){
		"read": func(h *harness) { h.fake.On(getSandbox, kubetest.Result{Err: denied}) },
		"patch": func(h *harness) {
			h.fake.On(getSandbox, out(boxRunning)...)
			h.fake.On(patchSandbox, kubetest.Result{Err: denied})
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.On(getClaim, out(readyClaim)...)
			set(h)
			if err := h.app.Pause(context.Background(), pauseOpts()); err == nil || !strings.Contains(err.Error(), "pause.enabled") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestResumeWaitsForThePodAndSaysHowToReachIt(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getClaim, out(pausedClaim(), pausedClaim(), readyClaim)...)
	h.fake.On(getSandbox, out(boxPaused)...)
	h.fake.On(patchSandbox)
	old := runningPod("claude-code", "terminal")
	old.Deleting = true
	h.fake.On(getPod,
		kubetest.Result{Out: claimtest.List(old.JSON())},
		kubetest.Result{Out: claimtest.List(runningPod("claude-code", "terminal").JSON())})
	if err := h.app.Resume(context.Background(), pauseOpts()); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Calls(toRunning)); n != 1 {
		t.Errorf("resumed %d times, want 1", n)
	}
	for _, want := range []string{"session " + sessionName + " resumed", "releve attach " + sessionName} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("stdout = %q, want %q", h.stdout.String(), want)
		}
	}
	if c := h.fake.Calls("exec"); len(c) != 0 {
		t.Errorf("exec calls = %+v", c)
	}
}

func TestResumeOfARunningSessionChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getClaim, out(readyClaim)...)
	h.fake.On(getSandbox, out(boxRunning)...)
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod("claude-code", "terminal").JSON())})
	if err := h.app.Resume(context.Background(), pauseOpts()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.stdout.String(), "already runs") || len(h.fake.Calls("patch")) != 0 {
		t.Errorf("stdout = %q, patches %+v", h.stdout.String(), h.fake.Calls("patch"))
	}
}

func TestOtherCommandsPointAPausedSessionToResume(t *testing.T) {
	ctx := context.Background()
	for name, run := range map[string]func(App) error{
		"attach": func(a App) error { return a.Attach(ctx, sessionName) },
		"open":   func(a App) error { return a.Open(ctx, OpenOptions{Name: sessionName}) },
		"login":  func(a App) error { return a.Login(ctx, sessionName) },
		"stop":   func(a App) error { return a.Stop(ctx, StopOptions{Name: sessionName}) },
		"start":  func(a App) error { return a.Start(ctx, StartOptions{Profile: "opus-claude", Timeout: time.Second}) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.On(getClaim, out(pausedClaim())...)
			h.fake.On(getByKey, kubetest.Result{Out: claimtest.List(pausedClaim().JSON())})
			h.fake.On(getPod, kubetest.Result{Out: claimtest.List()})
			err := run(h.app)
			if err == nil || !strings.Contains(err.Error(), "paused") || !strings.Contains(err.Error(), "releve resume "+sessionName) {
				t.Errorf("err = %v", err)
			}
			if c := h.fake.Calls("delete"); len(c) != 0 {
				t.Errorf("deleted: %+v", c)
			}
		})
	}
}

func TestStopForceDeletesAPausedSession(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getClaim, out(pausedClaim())...)
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List()})
	h.fake.On(deleteClaim)
	if err := h.app.Stop(context.Background(), StopOptions{Name: sessionName, Force: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(h.fake.Calls(deleteClaim)); n != 1 {
		t.Errorf("deleted %d times, want 1", n)
	}
}

func TestListShowsAPausedSession(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getAll, kubetest.Result{Out: claimtest.List(pausedClaim().JSON())})
	h.fake.On(getPods, kubetest.Result{Out: claimtest.List()})
	if err := h.app.List(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if f := strings.Fields(lines[len(lines)-1]); len(f) != 7 || f[5] != "paused" || f[6] != "-" {
		t.Errorf("output:\n%s", h.stdout.String())
	}
}
