// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

var opts = StartOptions{Profile: "opus-claude", Timeout: time.Second}

func TestStartNeedsAProfile(t *testing.T) {
	h := newHarness(t)
	if err := h.app.Start(context.Background(), StartOptions{}); !errors.Is(err, errUsage) {
		t.Errorf("err = %v, want a usage error", err)
	}
}

func TestStartRefusesABranchOutsideAgent(t *testing.T) {
	h := newHarness(t)
	o := opts
	o.Branch = "main"
	err := h.app.Start(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "agent/") {
		t.Errorf("err = %v", err)
	}
	if calls := h.fullOrder(); calls != "" {
		t.Errorf("kubectl ran:\n%s", calls)
	}
}

func TestStartRefusesASecondSessionOnTheBranch(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List(readyClaim.JSON())})
	err := h.app.Start(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), sessionName) || !strings.Contains(err.Error(), "already runs") {
		t.Errorf("err = %v", err)
	}
	if calls := h.fake.Calls("create"); len(calls) != 0 {
		t.Errorf("a claim was created: %+v", calls)
	}
}

func TestStartReportsAClaimThatStillExists(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List()})
	h.fake.On("create", kubetest.Result{Err: kubetest.AlreadyExists(res + ` "` + sessionName + `"`)})
	err := h.app.Start(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), sessionName) || !strings.Contains(err.Error(), "still be stopping") {
		t.Errorf("err = %v", err)
	}
}

func pendingClaim(reason string) string {
	c := readyClaim
	c.Ready, c.Reason, c.Message = "False", reason, "not yet"
	return c.JSON()
}

func TestStartClaimsWaitsAndLogsClaudeIn(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List()})
	created := readyClaim
	created.Ready = ""
	h.fake.On("create", kubetest.Result{Out: created.JSON()})
	h.fake.On(getClaim, kubetest.Result{Out: pendingClaim("SandboxNotReady")}, kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod("claude-code", "remote-control").JSON())})
	h.fake.On(execTTY + "claude auth login")
	if err := h.app.Start(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	want, err := claim.Manifest(claim.Request{Repository: "team/app", Branch: "agent/x", Project: "work/app", Profile: "opus-claude"})
	if err != nil {
		t.Fatal(err)
	}
	c := h.fake.Calls("create")
	if len(c) != 1 || !json.Valid([]byte(c[0].Stdin)) || c[0].Stdin != string(want) {
		t.Errorf("create calls = %+v", c)
	}
	if c := h.fake.Calls(execTTY + "claude auth login"); len(c) != 1 || c[0].Kind != "interactive" {
		t.Errorf("login calls = %+v", c)
	}
	if !strings.Contains(h.stderr.String(), "waiting: SandboxNotReady") {
		t.Errorf("stderr = %q", h.stderr.String())
	}
	if out := h.stdout.String(); !strings.Contains(out, "Remote Control session "+sessionName) || !strings.Contains(out, "releve stop "+sessionName) {
		t.Errorf("stdout = %q", out)
	}
}

func TestStartOpencodeNeedsNoLogin(t *testing.T) {
	for iface, command := range map[string]string{"opencode-web": "releve open ", "terminal": "releve attach "} {
		h := newHarness(t)
		h.fake.On(getByKey, kubetest.Result{Out: claimtest.List()})
		h.fake.On("create", kubetest.Result{Out: readyClaim.JSON()})
		h.fake.On(getClaim, kubetest.Result{Out: readyClaim.JSON()})
		h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod("opencode", iface).JSON())})
		if err := h.app.Start(context.Background(), opts); err != nil {
			t.Fatalf("%s: %v", iface, err)
		}
		if c := h.fake.Calls("exec"); len(c) != 0 {
			t.Errorf("%s: exec calls = %+v", iface, c)
		}
		if !strings.Contains(h.stdout.String(), "reach it with "+command+sessionName) {
			t.Errorf("%s: stdout = %q", iface, h.stdout.String())
		}
	}
}

func TestStartKeepsTheClaimWhenNoPodRuns(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List()})
	h.fake.On("create", kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getClaim, kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(claimtest.Pod{Name: podName, ClaimUID: "u1"}.JSON())})
	o := opts
	o.Timeout = 30 * time.Millisecond
	err := h.app.Start(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "releve stop --force "+sessionName) {
		t.Errorf("err = %v", err)
	}
	if c := h.fake.Calls("delete"); len(c) != 0 {
		t.Errorf("the claim was deleted: %+v", c)
	}
}

func TestStartNamesTheRetryWhenTheLoginFails(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List()})
	h.fake.On("create", kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getClaim, kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod("claude-code", "terminal").JSON())})
	h.fake.On(execTTY, kubetest.Result{Err: kubetest.Exit(1)})
	err := h.app.Start(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "releve login "+sessionName) {
		t.Errorf("err = %v", err)
	}
}

func TestLoginFindsTheSessionOfTheCheckout(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getByKey, kubetest.Result{Out: claimtest.List(readyClaim.JSON())})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod("claude-code", "remote-control").JSON())})
	h.fake.On(execTTY + "claude auth login")
	if err := h.app.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls(execTTY); len(c) != 1 {
		t.Errorf("login calls = %+v", c)
	}
}

func TestLoginRefusesAnOpencodeSession(t *testing.T) {
	h := newHarness(t)
	h.fake.On(getClaim, kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod("opencode", "opencode-web").JSON())})
	if err := h.app.Login(context.Background(), sessionName); err == nil || !strings.Contains(err.Error(), "no Claude login") {
		t.Errorf("err = %v", err)
	}
}

func TestTargetRefusesAClaimReleveDidNotMake(t *testing.T) {
	h := newHarness(t)
	h.fake.On("get "+res+" other", kubetest.Result{Out: claimtest.Claim{Name: "other", UID: "u9", Foreign: true}.JSON()})
	if _, err := h.app.target(context.Background(), "other"); err == nil || !strings.Contains(err.Error(), "not a releve session") {
		t.Errorf("err = %v", err)
	}
	h.fake.On("get "+res+" gone", kubetest.Result{Err: kubetest.NotFound(res + ` "gone"`)})
	if _, err := h.app.target(context.Background(), "gone"); err == nil || !strings.Contains(err.Error(), "no session gone") {
		t.Errorf("err = %v", err)
	}
}
