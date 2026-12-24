// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

const getSandbox = "get sandboxes.agents.x-k8s.io box -o json"

func TestSandboxReadsTheModeAndTheSuspendedCondition(t *testing.T) {
	for _, c := range []struct {
		name string
		in   claimtest.Sandbox
		want claim.Sandbox
	}{
		{"never paused", claimtest.Sandbox{Name: "box"}, claim.Sandbox{Mode: claim.ModeRunning}},
		{"pausing", claimtest.Sandbox{Name: "box", Mode: "Suspended", Suspended: "False", Reason: "PodTerminating"},
			claim.Sandbox{Mode: claim.ModeSuspended, Reason: "PodTerminating"}},
		{"paused", claimtest.Sandbox{Name: "box", Mode: "Suspended", Suspended: "True", Reason: "PodTerminated"},
			claim.Sandbox{Mode: claim.ModeSuspended, Suspended: true, Reason: "PodTerminated"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := kubetest.New(t)
			f.On(getSandbox, kubetest.Result{Out: c.in.JSON()})
			got, err := claim.Client{K: f}.Sandbox(context.Background(), "box")
			if err != nil || got != c.want {
				t.Errorf("Sandbox = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

func TestSetModePatchesOnlyTheMode(t *testing.T) {
	f := kubetest.New(t)
	f.On("patch ")
	if err := (claim.Client{K: f}).SetMode(context.Background(), "box", claim.ModeSuspended); err != nil {
		t.Fatal(err)
	}
	want := `patch sandboxes.agents.x-k8s.io box --type=merge -p {"spec":{"operatingMode":"Suspended"}}`
	if c := f.Calls(""); len(c) != 1 || strings.Join(c[0].Args, " ") != want {
		t.Errorf("calls = %+v, want %s", c, want)
	}
}

func TestWaitSuspendedWaitsForThePodToEnd(t *testing.T) {
	f := kubetest.New(t)
	pausing := claimtest.Sandbox{Name: "box", Mode: "Suspended", Suspended: "False", Reason: "PodTerminating"}
	paused := claimtest.Sandbox{Name: "box", Mode: "Suspended", Suspended: "True", Reason: "PodTerminated"}
	f.On(getSandbox, kubetest.Result{Out: pausing.JSON()}, kubetest.Result{Out: pausing.JSON()}, kubetest.Result{Out: paused.JSON()})
	if err := (claim.Client{K: f}).WaitSuspended(context.Background(), "box", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Calls(getSandbox)); n != 3 {
		t.Errorf("read the sandbox %d times, want 3", n)
	}
}

func TestWaitSuspendedNamesTheLastStateOnATimeout(t *testing.T) {
	f := kubetest.New(t)
	f.On(getSandbox, kubetest.Result{Out: claimtest.Sandbox{Name: "box", Mode: "Suspended", Suspended: "False", Reason: "PodTerminating"}.JSON()})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := (claim.Client{K: f}).WaitSuspended(ctx, "box", time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "PodTerminating") {
		t.Errorf("err = %v", err)
	}
}
