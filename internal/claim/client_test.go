// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

const res = "sandboxclaims.extensions.agents.x-k8s.io"

var fixture = claimtest.Claim{
	Name: "app-x-b7255c6a", UID: "u1", Profile: "opus-claude",
	Repository: "team/app", Branch: "agent/x", Project: "work/app",
	Ready: "True", Reason: "DependenciesReady", Message: "Pod is Ready",
}

func pending(reason string) claimtest.Claim {
	c := fixture
	c.Ready, c.Reason, c.Message = "False", reason, "waiting for "+reason
	return c
}

func TestCreateSendsTheManifest(t *testing.T) {
	f := kubetest.New(t)
	f.On("create -f - -o json", kubetest.Result{Out: fixture.JSON()})
	c, err := claim.Client{K: f}.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if c.UID != "u1" || c.Name != "app-x-b7255c6a" {
		t.Errorf("claim = %+v", c)
	}
	want, _ := claim.Manifest(req)
	if calls := f.Calls("create"); len(calls) != 1 || calls[0].Stdin != string(want) {
		t.Errorf("create calls = %+v", calls)
	}
}

func TestQueriesSelectReleveClaims(t *testing.T) {
	f := kubetest.New(t)
	key := claim.Key("team/app", "agent/x")
	f.On("get "+res+" -l releve.aimd54.github.io/key="+key+" -o json", kubetest.Result{Out: claimtest.List(fixture.JSON())})
	f.On("get "+res+" -l releve.aimd54.github.io/key -o json", kubetest.Result{Out: claimtest.List()})
	f.On("get "+res+" app-x-b7255c6a -o json", kubetest.Result{Out: fixture.JSON()})
	f.On("delete " + res + " app-x-b7255c6a --wait=false")
	cl := claim.Client{K: f}
	ctx := context.Background()
	if cs, err := cl.ForKey(ctx, key); err != nil || len(cs) != 1 || cs[0].UID != "u1" {
		t.Errorf("ForKey = %+v, %v", cs, err)
	}
	if cs, err := cl.List(ctx); err != nil || len(cs) != 0 {
		t.Errorf("List = %+v, %v", cs, err)
	}
	if c, err := cl.Get(ctx, "app-x-b7255c6a"); err != nil || !c.Ready {
		t.Errorf("Get = %+v, %v", c, err)
	}
	if err := cl.Delete(ctx, "app-x-b7255c6a"); err != nil {
		t.Errorf("Delete: %v", err)
	}
	if n := len(f.Calls("delete")); n != 1 {
		t.Errorf("%d delete calls", n)
	}
}

func TestPodTakesTheRunningOne(t *testing.T) {
	f := kubetest.New(t)
	f.On("get pods -l agents.x-k8s.io/claim-uid=u1 -o json",
		kubetest.Result{Out: claimtest.List(claimtest.Pod{Name: "p0", ClaimUID: "u1"}.JSON())},
		kubetest.Result{Out: claimtest.List(
			claimtest.Pod{Name: "old", ClaimUID: "u1", Running: true, Deleting: true}.JSON(),
			claimtest.Pod{Name: "p1", ClaimUID: "u1", Agent: "opencode", Running: true}.JSON())})
	cl := claim.Client{K: f}
	c, _ := claim.ParseClaim([]byte(fixture.JSON()))
	if _, err := cl.Pod(context.Background(), c); !errors.Is(err, claim.ErrNoPod) {
		t.Errorf("pending pod: err = %v, want ErrNoPod", err)
	}
	p, err := cl.Pod(context.Background(), c)
	if err != nil || p.Name != "p1" || p.Agent != "opencode" {
		t.Errorf("Pod = %+v, %v", p, err)
	}
}

func TestWaitPodPollsUntilTheSessionContainerRuns(t *testing.T) {
	f := kubetest.New(t)
	f.On("get pods -l agents.x-k8s.io/claim-uid=u1 -o json",
		kubetest.Result{Out: claimtest.List()},
		kubetest.Result{Out: claimtest.List(claimtest.Pod{Name: "p1", ClaimUID: "u1"}.JSON())},
		kubetest.Result{Out: claimtest.List(claimtest.Pod{Name: "p1", ClaimUID: "u1", Agent: "opencode", Running: true}.JSON())})
	c, _ := claim.ParseClaim([]byte(fixture.JSON()))
	p, err := claim.Client{K: f}.WaitPod(context.Background(), c, time.Millisecond)
	if err != nil || p.Name != "p1" || p.Agent != "opencode" || !p.Running {
		t.Fatalf("WaitPod = %+v, %v", p, err)
	}
	if n := len(f.Calls("get pods")); n != 3 {
		t.Errorf("polled %d times, want 3", n)
	}
}

func TestWaitPodTimesOutNamingTheClaim(t *testing.T) {
	f := kubetest.New(t)
	f.On("get pods -l agents.x-k8s.io/claim-uid=u1 -o json", kubetest.Result{Out: claimtest.List()})
	c, _ := claim.ParseClaim([]byte(fixture.JSON()))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := claim.Client{K: f}.WaitPod(ctx, c, 5*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "no running pod for app-x-b7255c6a") ||
		!errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitReadyReportsEachNewReason(t *testing.T) {
	f := kubetest.New(t)
	f.On("get "+res+" app-x-b7255c6a -o json",
		kubetest.Result{Out: pending("SandboxNotReady").JSON()},
		kubetest.Result{Out: pending("SandboxNotReady").JSON()},
		kubetest.Result{Out: pending("PodNotReady").JSON()},
		kubetest.Result{Out: fixture.JSON()})
	var seen []string
	c, err := claim.Client{K: f}.WaitReady(context.Background(), "app-x-b7255c6a", time.Millisecond,
		func(c claim.Claim) { seen = append(seen, c.Reason) })
	if err != nil || !c.Ready {
		t.Fatalf("WaitReady = %+v, %v", c, err)
	}
	if strings.Join(seen, ",") != "SandboxNotReady,PodNotReady" {
		t.Errorf("progress = %v", seen)
	}
}

func TestWaitReadyTimesOutWithTheLastReason(t *testing.T) {
	f := kubetest.New(t)
	f.On("get "+res, kubetest.Result{Out: pending("PodNotReady").JSON()})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := claim.Client{K: f}.WaitReady(ctx, "app-x-b7255c6a", time.Millisecond, func(claim.Claim) {})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "PodNotReady") {
		t.Errorf("err = %v", err)
	}
}

func TestWaitReadyStopsOnADeletedClaim(t *testing.T) {
	f := kubetest.New(t)
	gone := pending("PodNotReady")
	gone.Deleting = true
	f.On("get "+res, kubetest.Result{Out: gone.JSON()})
	_, err := claim.Client{K: f}.WaitReady(context.Background(), "app-x-b7255c6a", time.Millisecond, func(claim.Claim) {})
	if err == nil || !strings.Contains(err.Error(), "deleted") {
		t.Errorf("err = %v", err)
	}
}

func TestExecAndPortForwardTargetTheSessionContainer(t *testing.T) {
	f := kubetest.New(t)
	f.On("exec p1 -c session -- session-init check", kubetest.Result{Out: "{}"})
	f.On("exec -it p1 -c session -- tmux attach-session -t releve")
	f.On("port-forward pod/p1 --address=127.0.0.1 4242:4096")
	cl := claim.Client{K: f}
	ctx := context.Background()
	if out, err := cl.Exec(ctx, "p1", "session-init", "check"); err != nil || string(out) != "{}" {
		t.Errorf("Exec = %q, %v", out, err)
	}
	if err := cl.ExecTTY(ctx, "p1", "tmux", "attach-session", "-t", "releve"); err != nil {
		t.Errorf("ExecTTY: %v", err)
	}
	p, err := cl.PortForward(ctx, "p1", 4242, 4096)
	if err != nil {
		t.Fatal(err)
	}
	p.Stop()
	if c := f.Calls("exec -it"); len(c) != 1 || c[0].Kind != "interactive" {
		t.Errorf("ExecTTY calls = %+v", c)
	}
	if c := f.Calls("port-forward"); len(c) != 1 || c[0].Kind != "start" || c[0].Ready != "Forwarding from 127.0.0.1:4242 " {
		t.Errorf("PortForward calls = %+v", c)
	}
}
