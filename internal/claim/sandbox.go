// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Sandbox is a claim's Sandbox as releve reads it.
type Sandbox struct {
	Mode      string // spec.operatingMode, ModeRunning when unset
	Suspended bool   // the Suspended condition is True: the pod is gone
	Reason    string // of the Suspended condition
}

// Sandbox reads the Sandbox name.
func (c Client) Sandbox(ctx context.Context, name string) (Sandbox, error) {
	out, err := c.K.Output(ctx, nil, "get", SandboxResource, name, "-o", "json")
	if err != nil {
		return Sandbox{}, err
	}
	var o struct {
		Spec struct {
			OperatingMode string `json:"operatingMode"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
				Reason string `json:"reason"`
			} `json:"conditions"`
		} `json:"status"`
	}
	if err := json.Unmarshal(out, &o); err != nil {
		return Sandbox{}, fmt.Errorf("claim: sandbox %s: %w", name, err)
	}
	s := Sandbox{Mode: o.Spec.OperatingMode}
	if s.Mode == "" {
		s.Mode = ModeRunning
	}
	for _, cond := range o.Status.Conditions {
		if cond.Type == "Suspended" {
			s.Suspended, s.Reason = cond.Status == "True", cond.Reason
		}
	}
	return s, nil
}

// SetMode sets the Sandbox's operating mode: ModeSuspended ends its pod
// and keeps its volume, ModeRunning makes a new pod.
func (c Client) SetMode(ctx context.Context, sandbox, mode string) error {
	patch, err := json.Marshal(map[string]any{"spec": map[string]string{"operatingMode": mode}})
	if err != nil {
		return fmt.Errorf("claim: %w", err)
	}
	_, err = c.K.Output(ctx, nil, "patch", SandboxResource, sandbox, "--type=merge", "-p", string(patch))
	return err
}

// WaitSuspended polls the Sandbox until its pod is gone.
func (c Client) WaitSuspended(ctx context.Context, sandbox string, poll time.Duration) error {
	reason := "no Suspended condition"
	for {
		s, err := c.Sandbox(ctx, sandbox)
		switch {
		case err != nil && ctx.Err() == nil:
			return err
		case err == nil && s.Suspended:
			return nil
		case err == nil && s.Reason != "":
			reason = s.Reason
		}
		if err := sleep(ctx, poll); err != nil {
			return fmt.Errorf("claim: sandbox %s not suspended (%s): %w", sandbox, reason, err)
		}
	}
}
