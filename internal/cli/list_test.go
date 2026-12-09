// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

func listFixture(h *harness) {
	stopping := claimtest.Claim{
		Name: "lib-y-0123abcd", UID: "u2", Profile: "qwen-opencode",
		Repository: "team/lib", Branch: "agent/y", Project: "work/lib",
		Deleting: true, Created: now.Add(-50 * time.Hour),
	}
	h.fake.On(getAll, kubetest.Result{Out: claimtest.List(readyClaim.JSON(), stopping.JSON())})
	h.fake.On(getPods, kubetest.Result{Out: claimtest.List(runningPod("claude-code", "remote-control").JSON())})
}

func TestListShowsEachSessionAndItsWork(t *testing.T) {
	h := newHarness(t)
	listFixture(h)
	h.fake.On(execIn+"session-init check", kubetest.Result{Out: `{"branch":"agent/x","head":"abc","dirty":1,"unpushed":2,"stashes":0}`})
	if err := h.app.List(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("output:\n%s", h.stdout.String())
	}
	for i, want := range [][]string{
		{"SESSION", "PROFILE", "REPOSITORY", "BRANCH", "AGE", "STATE", "WORK"},
		{"lib-y-0123abcd", "qwen-opencode", "team/lib", "agent/y", "2d", "stopping", "-"},
		{"app-x-b7255c6a", "opus-claude", "team/app", "agent/x", "3h", "running", "1 changed, 2 unpushed"},
	} {
		got := strings.Fields(lines[i])
		if strings.Join(got, "|") != strings.Join(strings.Fields(strings.Join(want, " ")), "|") {
			t.Errorf("line %d = %q, want %q", i, lines[i], want)
		}
	}
	if c := h.fake.Calls("exec"); len(c) != 1 {
		t.Errorf("exec calls = %+v", c)
	}
}

func TestListWithoutTheCheckExecsNothing(t *testing.T) {
	h := newHarness(t)
	listFixture(h)
	if err := h.app.List(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls("exec"); len(c) != 0 {
		t.Errorf("exec calls = %+v", c)
	}
}

func TestListSaysUnknownWhenTheCheckFails(t *testing.T) {
	h := newHarness(t)
	listFixture(h)
	h.fake.On(execIn+"session-init check", kubetest.Result{Out: `{"error":"git fetch: exit status 128"}`})
	if err := h.app.List(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 2 || f[len(f)-2] != "running" || f[len(f)-1] != "unknown" {
		t.Errorf("output:\n%s", h.stdout.String())
	}
}
