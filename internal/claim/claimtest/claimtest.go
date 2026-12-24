// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package claimtest writes claims and pods as the API server returns
// them, for tests.
package claimtest

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/session"
)

const stamp = "2026-12-09T10:00:00Z"

// Claim describes a claim.
type Claim struct {
	Name, UID  string
	Profile    string
	Repository string
	Branch     string
	Project    string
	Ready      string // "True", "False", or empty for no Ready condition
	Reason     string
	Message    string
	Deleting   bool
	Foreign    bool // made by someone else: no releve labels or annotations
	NoSandbox  bool // the controller has not named its sandbox
	Created    time.Time
}

// JSON is the claim as kubectl get -o json prints it.
func (c Claim) JSON() string {
	meta := map[string]any{
		"name": c.Name, "uid": c.UID,
		"creationTimestamp": c.Created.UTC().Format(time.RFC3339),
	}
	if !c.Foreign {
		meta["labels"] = map[string]string{
			claim.LabelKey: claim.Key(c.Repository, c.Branch), claim.LabelProfile: c.Profile,
		}
		meta["annotations"] = map[string]string{
			session.KeyRepository: c.Repository, session.KeyBranch: c.Branch,
			session.KeyName: c.Name, session.KeyProject: c.Project,
		}
	}
	if c.Deleting {
		meta["deletionTimestamp"] = stamp
	}
	status := map[string]any{}
	if !c.NoSandbox {
		status["sandbox"] = map[string]string{"name": c.Name}
	}
	if c.Ready != "" {
		status["conditions"] = []map[string]string{{
			"type": "Ready", "status": c.Ready, "reason": c.Reason,
			"message": c.Message, "lastTransitionTime": stamp,
		}}
	}
	return mustJSON(map[string]any{
		"apiVersion": claim.APIVersion, "kind": "SandboxClaim",
		"metadata": meta, "spec": map[string]any{"warmPoolRef": map[string]string{"name": c.Profile}},
		"status": status,
	})
}

// Pod describes a claimed session pod.
type Pod struct {
	Name, ClaimUID   string
	Agent, Interface string
	Running          bool // the session container runs; else it is still being created
	Deleting         bool
}

// JSON is the pod as kubectl get -o json prints it. Its push gate runs
// in every case.
func (p Pod) JSON() string {
	meta := map[string]any{
		"name":   p.Name,
		"labels": map[string]string{claim.LabelClaimUID: p.ClaimUID},
		"annotations": map[string]string{
			claim.AnnotationAgent: p.Agent, claim.AnnotationInterface: p.Interface,
		},
	}
	if p.Deleting {
		meta["deletionTimestamp"] = stamp
	}
	running := map[string]any{"running": map[string]string{"startedAt": stamp}}
	state, phase := map[string]any{"waiting": map[string]string{"reason": "ContainerCreating"}}, "Pending"
	if p.Running {
		state, phase = running, "Running"
	}
	return mustJSON(map[string]any{
		"apiVersion": "v1", "kind": "Pod", "metadata": meta,
		"status": map[string]any{
			"phase":                 phase,
			"initContainerStatuses": []any{map[string]any{"name": "gate", "state": running}},
			"containerStatuses":     []any{map[string]any{"name": claim.Container, "state": state}},
		},
	})
}

// Sandbox describes a claim's Sandbox.
type Sandbox struct {
	Name      string
	Mode      string // empty leaves spec.operatingMode out
	Suspended string // "True", "False", or empty for no Suspended condition
	Reason    string
}

// JSON is the Sandbox as kubectl get -o json prints it.
func (s Sandbox) JSON() string {
	spec, status := map[string]any{}, map[string]any{}
	if s.Mode != "" {
		spec["operatingMode"] = s.Mode
	}
	if s.Suspended != "" {
		status["conditions"] = []map[string]string{{
			"type": "Suspended", "status": s.Suspended, "reason": s.Reason, "lastTransitionTime": stamp,
		}}
	}
	return mustJSON(map[string]any{
		"apiVersion": "agents.x-k8s.io/v1beta1", "kind": "Sandbox",
		"metadata": map[string]any{"name": s.Name}, "spec": spec, "status": status,
	})
}

// List wraps items as kubectl get -o json prints a list.
func List(items ...string) string {
	return `{"apiVersion": "v1", "kind": "List", "items": [` + strings.Join(items, ",") + `]}`
}

func mustJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}
