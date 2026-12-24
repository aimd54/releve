// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim_test

import (
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/claim/claimtest"
)

const readyClaim = `{
  "apiVersion": "extensions.agents.x-k8s.io/v1beta1",
  "kind": "SandboxClaim",
  "metadata": {
    "name": "app-x-b7255c6a",
    "uid": "1371004b-50d7-4b1f-87d6-34cd48d78cf8",
    "creationTimestamp": "2026-12-09T10:00:00Z",
    "labels": {
      "releve.aimd54.github.io/key": "b7255c6a00000000000000000000000000000000",
      "releve.aimd54.github.io/profile": "opus-claude"
    },
    "annotations": {
      "releve.aimd54.github.io/repository": "team/app",
      "releve.aimd54.github.io/branch": "agent/x",
      "releve.aimd54.github.io/session": "app-x-b7255c6a",
      "releve.aimd54.github.io/project": "work/app"
    }
  },
  "spec": {"warmPoolRef": {"name": "opus-claude"}},
  "status": {
    "conditions": [
      {"lastTransitionTime": "2026-12-09T10:00:01Z", "message": "Pod is Ready", "observedGeneration": 1,
       "reason": "DependenciesReady", "status": "True", "type": "Ready"}
    ],
    "sandbox": {"name": "opus-claude-rdw9v", "podIPs": ["10.244.0.5"]}
  }
}`

func TestParseClaimReadsReleveFieldsAndReadiness(t *testing.T) {
	c, err := claim.ParseClaim([]byte(readyClaim))
	if err != nil {
		t.Fatal(err)
	}
	want := claim.Claim{
		Name: "app-x-b7255c6a", UID: "1371004b-50d7-4b1f-87d6-34cd48d78cf8",
		Key: "b7255c6a00000000000000000000000000000000", Profile: "opus-claude",
		Repository: "team/app", Branch: "agent/x", Project: "work/app",
		Created: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		Ready:   true, Reason: "DependenciesReady", Message: "Pod is Ready",
		Sandbox: "opus-claude-rdw9v",
	}
	if !c.Created.Equal(want.Created) {
		t.Errorf("Created = %v", c.Created)
	}
	c.Created = want.Created
	if c != want {
		t.Errorf("claim = %+v\nwant    %+v", c, want)
	}
}

func TestParseClaimNotReadyAndDeleting(t *testing.T) {
	c, err := claim.ParseClaim([]byte(`{"metadata": {"name": "c", "uid": "u",
	  "deletionTimestamp": "2026-12-09T11:00:00Z"},
	  "status": {"conditions": [{"type": "Ready", "status": "False",
	  "reason": "EnvVarsInjectionRejected", "message": "env not allowed"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Ready || !c.Deleting || c.Reason != "EnvVarsInjectionRejected" || c.Message != "env not allowed" {
		t.Errorf("claim = %+v", c)
	}
}

func TestParseClaimRefusesWhatIsNotAnObject(t *testing.T) {
	for _, in := range []string{"", "{}", "[]", "not json"} {
		if _, err := claim.ParseClaim([]byte(in)); err == nil {
			t.Errorf("ParseClaim(%q) accepted", in)
		}
	}
}

func TestParseClaimsReadsAList(t *testing.T) {
	cs, err := claim.ParseClaims([]byte(`{"apiVersion": "v1", "kind": "List", "items": [` + readyClaim + `, {"metadata": {"name": "b", "uid": "u2"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 || cs[0].Name != "app-x-b7255c6a" || cs[1].Name != "b" || cs[1].Ready {
		t.Errorf("claims = %+v", cs)
	}
	cs, err = claim.ParseClaims([]byte(`{"apiVersion": "v1", "items": [], "kind": "List"}`))
	if err != nil || len(cs) != 0 {
		t.Errorf("empty list = %+v, %v", cs, err)
	}
}

func TestParsePodsReadsTheSessionContainer(t *testing.T) {
	ps, err := claim.ParsePods([]byte(`{"items": [
	  {"metadata": {"name": "p1", "labels": {"agents.x-k8s.io/claim-uid": "u1"},
	    "annotations": {"releve.aimd54.github.io/agent": "claude-code", "releve.aimd54.github.io/interface": "remote-control"}},
	   "status": {"phase": "Running",
	    "initContainerStatuses": [{"name": "gate", "state": {"running": {"startedAt": "2026-12-09T10:00:00Z"}}}],
	    "containerStatuses": [{"name": "session", "state": {"running": {"startedAt": "2026-12-09T10:00:01Z"}}}]}},
	  {"metadata": {"name": "p2", "labels": {"agents.x-k8s.io/claim-uid": "u2"}},
	   "status": {"phase": "Pending",
	    "initContainerStatuses": [{"name": "gate", "state": {"running": {"startedAt": "2026-12-09T10:00:00Z"}}}],
	    "containerStatuses": [{"name": "session", "state": {"waiting": {"reason": "ContainerCreating"}}}]}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []claim.Pod{
		{Name: "p1", ClaimUID: "u1", Agent: "claude-code", Interface: "remote-control", Phase: "Running", Running: true},
		{Name: "p2", ClaimUID: "u2", Phase: "Pending"},
	}
	if len(ps) != 2 || ps[0] != want[0] || ps[1] != want[1] {
		t.Errorf("pods = %+v", ps)
	}
}

func TestClaimPausedAndExpired(t *testing.T) {
	for _, c := range []struct {
		ready, reason   string
		paused, expired bool
	}{
		{"True", "DependenciesReady", false, false},
		{"False", "SandboxSuspended", true, false},
		{"False", "ClaimExpired", false, true},
		{"False", "SandboxExpired", false, true},
		{"False", "SandboxNotReady", false, false},
		{"", "", false, false},
	} {
		in := claimtest.Claim{Name: "s", UID: "u", Ready: c.ready, Reason: c.reason}
		cl, err := claim.ParseClaim([]byte(in.JSON()))
		if err != nil {
			t.Fatal(err)
		}
		if cl.Paused() != c.paused || cl.Expired() != c.expired {
			t.Errorf("%q: paused %v, expired %v", c.reason, cl.Paused(), cl.Expired())
		}
	}
}
