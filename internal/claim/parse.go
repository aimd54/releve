// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aimd54/releve/internal/session"
)

// Claim is a SandboxClaim as releve reads it.
type Claim struct {
	Name, UID  string
	Key        string // the guard label; empty on a claim releve did not make
	Profile    string
	Repository string
	Branch     string
	Project    string
	Created    time.Time
	Deleting   bool
	Ready      bool   // the Ready condition is True
	Reason     string // of the Ready condition
	Message    string
	Sandbox    string // status.sandbox.name
}

// Paused reports whether the claim's sandbox is suspended. Its pod may
// be in its grace period.
func (c Claim) Paused() bool { return !c.Ready && c.Reason == "SandboxSuspended" }

// Expired reports whether the claim or its sandbox reached a shutdown time.
func (c Claim) Expired() bool {
	return !c.Ready && (c.Reason == "ClaimExpired" || c.Reason == "SandboxExpired")
}

// Pod is a claimed session pod as releve reads it.
type Pod struct {
	Name      string
	ClaimUID  string
	Agent     string // from the pod template's annotations
	Interface string
	Phase     string
	Running   bool // the session container is running
	Deleting  bool
}

type meta struct {
	Name              string            `json:"name"`
	UID               string            `json:"uid"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	DeletionTimestamp *time.Time        `json:"deletionTimestamp"`
	Labels            map[string]string `json:"labels"`
	Annotations       map[string]string `json:"annotations"`
}

type claimObject struct {
	Metadata meta `json:"metadata"`
	Status   struct {
		Conditions []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
		Sandbox struct {
			Name string `json:"name"`
		} `json:"sandbox"`
	} `json:"status"`
}

type podObject struct {
	Metadata meta `json:"metadata"`
	Status   struct {
		Phase             string `json:"phase"`
		ContainerStatuses []struct {
			Name  string `json:"name"`
			State struct {
				Running *struct{} `json:"running"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

func (o claimObject) claim() Claim {
	m := o.Metadata
	c := Claim{
		Name: m.Name, UID: m.UID,
		Key: m.Labels[LabelKey], Profile: m.Labels[LabelProfile],
		Repository: m.Annotations[session.KeyRepository],
		Branch:     m.Annotations[session.KeyBranch],
		Project:    m.Annotations[session.KeyProject],
		Created:    m.CreationTimestamp,
		Deleting:   m.DeletionTimestamp != nil,
		Sandbox:    o.Status.Sandbox.Name,
	}
	for _, cond := range o.Status.Conditions {
		if cond.Type == "Ready" {
			c.Ready = cond.Status == "True"
			c.Reason, c.Message = cond.Reason, cond.Message
		}
	}
	return c
}

func (o podObject) pod() Pod {
	m := o.Metadata
	p := Pod{
		Name: m.Name, ClaimUID: m.Labels[LabelClaimUID],
		Agent: m.Annotations[AnnotationAgent], Interface: m.Annotations[AnnotationInterface],
		Phase: o.Status.Phase, Deleting: m.DeletionTimestamp != nil,
	}
	for _, cs := range o.Status.ContainerStatuses {
		if cs.Name == Container {
			p.Running = cs.State.Running != nil
		}
	}
	return p
}

// ParseClaim reads one claim, as kubectl get or create prints it.
func ParseClaim(data []byte) (Claim, error) {
	var o claimObject
	if err := json.Unmarshal(data, &o); err != nil {
		return Claim{}, fmt.Errorf("claim: %w", err)
	}
	if o.Metadata.Name == "" {
		return Claim{}, errors.New("claim: not a claim: no name")
	}
	return o.claim(), nil
}

// ParseClaims reads a list of claims.
func ParseClaims(data []byte) ([]Claim, error) {
	var l struct {
		Items []claimObject `json:"items"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	out := make([]Claim, 0, len(l.Items))
	for _, o := range l.Items {
		out = append(out, o.claim())
	}
	return out, nil
}

// ParsePods reads a list of pods.
func ParsePods(data []byte) ([]Pod, error) {
	var l struct {
		Items []podObject `json:"items"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	out := make([]Pod, 0, len(l.Items))
	for _, o := range l.Items {
		out = append(out, o.pod())
	}
	return out, nil
}
