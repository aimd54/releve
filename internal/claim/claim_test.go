// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim_test

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/session"
)

func TestKeyIsAStableHashOfRepositoryAndBranch(t *testing.T) {
	if got := claim.Key("team/app", "agent/x"); got != "b7255c6a11899b69f71e74874f5614cec24d3988" {
		t.Errorf("Key = %s", got)
	}
	if claim.Key("team/app", "agent/x") == claim.Key("team/app", "agent/y") {
		t.Error("two branches share a key")
	}
}

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func TestNameIsReadableShortAndEndsInTheKey(t *testing.T) {
	long := "agent/" + strings.Repeat("very-long-topic-", 5)
	for _, tc := range []struct{ repo, branch, want string }{
		{"team/app", "agent/x", "app-x-b7255c6a"},
		{"team/App_Repo", "agent/Feature.One", "app-repo-feature-one-059146a0"},
		{"team/app", long, "app-very-long-topic-very-long-topic-very-long-topic-ve-3a2b4e89"},
	} {
		got := claim.Name(tc.repo, tc.branch)
		if got != tc.want {
			t.Errorf("Name(%s, %s) = %s, want %s", tc.repo, tc.branch, got, tc.want)
		}
		if !nameRe.MatchString(got) {
			t.Errorf("Name(%s, %s) = %s is not a DNS label", tc.repo, tc.branch, got)
		}
	}
}

var req = claim.Request{Repository: "team/app", Branch: "agent/x", Project: "work/app", Profile: "opus-claude"}

func TestManifestClaimsTheProfilesPoolWithTheSessionsAnnotations(t *testing.T) {
	data, err := claim.Manifest(req)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name        string            `json:"name"`
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
		Spec map[string]json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.APIVersion != "extensions.agents.x-k8s.io/v1beta1" || m.Kind != "SandboxClaim" || m.Metadata.Name != "app-x-b7255c6a" {
		t.Errorf("head = %s %s %s", m.APIVersion, m.Kind, m.Metadata.Name)
	}
	wantLabels := map[string]string{
		"releve.aimd54.github.io/key":     "b7255c6a11899b69f71e74874f5614cec24d3988",
		"releve.aimd54.github.io/profile": "opus-claude",
	}
	if !maps.Equal(m.Metadata.Labels, wantLabels) {
		t.Errorf("labels = %v", m.Metadata.Labels)
	}
	wantAnn := map[string]string{
		session.KeyRepository: "team/app", session.KeyBranch: "agent/x",
		session.KeyName: "app-x-b7255c6a", session.KeyProject: "work/app",
	}
	if !maps.Equal(m.Metadata.Annotations, wantAnn) {
		t.Errorf("claim annotations = %v", m.Metadata.Annotations)
	}
	// env or volumeClaimTemplates would cost the warm start.
	if keys := slices.Sorted(maps.Keys(m.Spec)); !slices.Equal(keys, []string{"additionalPodMetadata", "warmPoolRef"}) {
		t.Errorf("spec keys = %v", keys)
	}
	var pool struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(m.Spec["warmPoolRef"], &pool); err != nil || pool.Name != "opus-claude" {
		t.Errorf("warmPoolRef = %s", m.Spec["warmPoolRef"])
	}
	var pod struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	}
	if err := json.Unmarshal(m.Spec["additionalPodMetadata"], &pod); err != nil {
		t.Fatal(err)
	}
	if len(pod.Labels) != 0 || !maps.Equal(pod.Annotations, wantAnn) {
		t.Errorf("pod metadata = %+v", pod)
	}
	s, err := session.FromAnnotations(pod.Annotations)
	if err != nil || s.Name != "app-x-b7255c6a" {
		t.Errorf("session-init reads %+v, %v", s, err)
	}
}

func TestValidateRefusesWhatSessionInitWouldRefuse(t *testing.T) {
	if err := req.Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	for name, edit := range map[string]func(*claim.Request){
		"no profile":        func(r *claim.Request) { r.Profile = "" },
		"profile uppercase": func(r *claim.Request) { r.Profile = "Opus" },
		"profile too long":  func(r *claim.Request) { r.Profile = strings.Repeat("p", 51) },
		"branch outside":    func(r *claim.Request) { r.Branch = "main" },
		"repository .git":   func(r *claim.Request) { r.Repository = "team/app.git" },
		"project one level": func(r *claim.Request) { r.Project = "app" },
		"no repository":     func(r *claim.Request) { r.Repository = "" },
	} {
		r := req
		edit(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := claim.Manifest(r); err == nil {
			t.Errorf("%s: manifest built", name)
		}
	}
}
