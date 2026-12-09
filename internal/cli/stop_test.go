// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

const (
	workClean    = `{"branch":"agent/x","head":"abc","dirty":0,"unpushed":0,"stashes":0}`
	workUnpushed = `{"branch":"agent/x","head":"abc","dirty":0,"unpushed":1,"stashes":0}`
	workDirty    = `{"branch":"agent/x","head":"abc","dirty":2,"unpushed":0,"stashes":0}`
	workFailed   = `{"error":"git fetch --quiet --prune origin: exit status 128"}`
	flushOK      = `{"configured":true,"gellee":{"project":"work/app","memories":{"configured":true,"delivered":true,"pushed_at":"2026-12-09T10:00:00Z","unpushed":0,"error":""},"state":{"delivered":true,"pushed_at":"2026-12-09T10:00:01Z","unpushed":0,"error":""}}}`
	flushMissed  = `{"configured":true,"gellee":{"project":"work/app","memories":{"configured":true,"delivered":false,"pushed_at":"","unpushed":1,"error":""},"state":{"delivered":true,"pushed_at":"2026-12-09T10:00:01Z","unpushed":0,"error":""}}}`
	flushNoFlush = `{"configured":true,"error":"gellee flush: exit status 2: gellee: unknown command \"flush\""}`
	logoutOK     = `{"logged_out":true,"credentials_removed":true}`
)

// stopFixture is the checkout's session, running agent in its pod,
// whose in-pod reports are work, flush and logout.
func stopFixture(h *harness, agent, work, flush, logout string) {
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List(readyClaim.JSON())})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod(agent, "terminal").JSON())})
	h.fake.On(execIn+"session-init check", kubetest.Result{Out: work})
	h.fake.On(execIn+"session-init flush", kubetest.Result{Out: flush})
	h.fake.On(execIn+"session-init logout", kubetest.Result{Out: logout})
	h.fake.On(deleteClaim)
}

func TestStopChecksDeliversLogsOutThenDeletes(t *testing.T) {
	h := newHarness(t)
	stopFixture(h, "claude-code", workClean, flushOK, logoutOK)
	if err := h.app.Stop(context.Background(), StopOptions{}); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		getByKey + " -o json",
		getPod + " -o json",
		execIn + "session-init check",
		execIn + "session-init flush",
		execIn + "session-init check",
		execIn + "session-init logout",
		deleteClaim,
	}, "\n")
	if got := h.fullOrder(); got != want {
		t.Errorf("calls:\n%s\nwant:\n%s", got, want)
	}
	if out := h.stdout.String(); !strings.Contains(out, "memory store pushed at 2026-12-09T10:00:00Z") || !strings.Contains(out, "session "+sessionName+" stopped") {
		t.Errorf("stdout = %q", out)
	}
}

func TestStopRefusesUnpushedWorkAndTouchesNothing(t *testing.T) {
	for name, work := range map[string]string{"unpushed": workUnpushed, "dirty": workDirty, "check failed": workFailed, "no report": "", "empty report": "{}"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			stopFixture(h, "claude-code", work, flushOK, logoutOK)
			err := h.app.Stop(context.Background(), StopOptions{})
			if err == nil || !strings.Contains(err.Error(), "--force") {
				t.Fatalf("err = %v", err)
			}
			for _, call := range []string{execIn + "session-init flush", execIn + "session-init logout", "delete"} {
				if c := h.fake.Calls(call); len(c) != 0 {
					t.Errorf("%s ran: %+v", call, c)
				}
			}
		})
	}
}

func TestStopRefusesUndeliveredMemoriesAndKeepsTheLogin(t *testing.T) {
	for name, flush := range map[string]string{"memories unpushed": flushMissed, "gellee without flush": flushNoFlush, "empty report": "{}"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			stopFixture(h, "claude-code", workClean, flush, logoutOK)
			err := h.app.Stop(context.Background(), StopOptions{})
			if err == nil || !strings.Contains(err.Error(), "did not reach their stores") {
				t.Fatalf("err = %v", err)
			}
			if c := h.fake.Calls(execIn + "session-init logout"); len(c) != 0 {
				t.Errorf("logout ran: %+v", c)
			}
			if c := h.fake.Calls("delete"); len(c) != 0 {
				t.Errorf("delete ran: %+v", c)
			}
		})
	}
}

func TestStopRefusesAFailedExecWhateverItPrinted(t *testing.T) {
	for name, tc := range map[string]struct {
		command string
		out     string
		notRun  []string
	}{
		"check": {"check", workClean, []string{execIn + "session-init flush", execIn + "session-init logout", "delete"}},
		"flush": {"flush", flushOK, []string{execIn + "session-init logout", "delete"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.On(execIn+"session-init "+tc.command, kubetest.Result{Out: tc.out, Err: kubetest.Exit(1)})
			stopFixture(h, "claude-code", workClean, flushOK, logoutOK)
			err := h.app.Stop(context.Background(), StopOptions{})
			if err == nil || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), "exit 1") {
				t.Fatalf("err = %v", err)
			}
			for _, call := range tc.notRun {
				if c := h.fake.Calls(call); len(c) != 0 {
					t.Errorf("%s ran: %+v", call, c)
				}
			}
		})
	}
}

func TestStopRefusesWorkDoneWhileItDelivered(t *testing.T) {
	h := newHarness(t)
	h.fake.On(execIn+"session-init check", kubetest.Result{Out: workClean}, kubetest.Result{Out: workDirty})
	stopFixture(h, "claude-code", workClean, flushOK, logoutOK)
	err := h.app.Stop(context.Background(), StopOptions{})
	if err == nil || !strings.Contains(err.Error(), "2 changed") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v", err)
	}
	if c := h.fake.Calls(execIn + "session-init check"); len(c) != 2 {
		t.Errorf("check calls = %+v", c)
	}
	for _, call := range []string{execIn + "session-init logout", "delete"} {
		if c := h.fake.Calls(call); len(c) != 0 {
			t.Errorf("%s ran: %+v", call, c)
		}
	}
}

func TestStopWithoutAnAgentAnnotationLogsOutAndWarns(t *testing.T) {
	h := newHarness(t)
	stopFixture(h, "", workClean, flushOK, logoutOK)
	if err := h.app.Stop(context.Background(), StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls(execIn + "session-init logout"); len(c) != 1 {
		t.Errorf("logout calls = %+v", c)
	}
	if e := h.stderr.String(); !strings.Contains(e, "names no agent") {
		t.Errorf("stderr = %q", e)
	}
	if c := h.fake.Calls("delete"); len(c) != 1 {
		t.Errorf("delete calls = %+v", c)
	}
}

func TestStopForceDeletesAfterWarning(t *testing.T) {
	h := newHarness(t)
	stopFixture(h, "claude-code", workUnpushed, flushNoFlush, logoutOK)
	if err := h.app.Stop(context.Background(), StopOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls("delete"); len(c) != 1 {
		t.Errorf("delete calls = %+v", c)
	}
	if e := h.stderr.String(); !strings.Contains(e, "1 unpushed") || !strings.Contains(e, `unknown command "flush"`) {
		t.Errorf("stderr = %q", e)
	}
}

func TestStopAnOpencodeSessionLogsNothingOut(t *testing.T) {
	h := newHarness(t)
	stopFixture(h, "opencode", workClean, `{"configured":false}`, logoutOK)
	if err := h.app.Stop(context.Background(), StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls(execIn + "session-init logout"); len(c) != 0 {
		t.Errorf("logout ran: %+v", c)
	}
	if c := h.fake.Calls("delete"); len(c) != 1 {
		t.Errorf("delete calls = %+v", c)
	}
	if e := h.stderr.String(); !strings.Contains(e, "no state repository: memories and private files are not kept") {
		t.Errorf("stderr = %q", e)
	}
}

func TestStopWarnsWhenTheLogoutFails(t *testing.T) {
	h := newHarness(t)
	stopFixture(h, "claude-code", workClean, flushOK,
		`{"logged_out":false,"logout_error":"claude auth logout: exit status 1: network","credentials_removed":true}`)
	if err := h.app.Stop(context.Background(), StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.stderr.String(), "claude auth logout: exit status 1") {
		t.Errorf("stderr = %q", h.stderr.String())
	}
	if c := h.fake.Calls("delete"); len(c) != 1 {
		t.Errorf("delete calls = %+v", c)
	}
}

func TestStopWithoutAPodNeedsForce(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List(readyClaim.JSON())})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List()})
	h.fake.On(deleteClaim)
	if err := h.app.Stop(context.Background(), StopOptions{}); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("err = %v", err)
	}
	if c := h.fake.Calls("delete"); len(c) != 0 {
		t.Errorf("delete ran: %+v", c)
	}
	if err := h.app.Stop(context.Background(), StopOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls("delete"); len(c) != 1 {
		t.Errorf("delete calls = %+v", c)
	}
}
