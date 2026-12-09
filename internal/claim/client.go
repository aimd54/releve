// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package claim

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aimd54/releve/internal/kube"
)

// ErrNoPod means the claim has no pod whose session container runs.
var ErrNoPod = errors.New("claim: no running pod")

// Client reads and writes claims and their pods through kubectl. The
// session users' Role grants no watch, so waits poll.
type Client struct {
	K kube.Kubectl
}

// Create creates r's claim. An existing claim of the same name gives an
// error for which kube.IsAlreadyExists holds.
func (c Client) Create(ctx context.Context, r Request) (Claim, error) {
	m, err := Manifest(r)
	if err != nil {
		return Claim{}, err
	}
	out, err := c.K.Output(ctx, m, "create", "-f", "-", "-o", "json")
	if err != nil {
		return Claim{}, err
	}
	return ParseClaim(out)
}

// Get reads the claim name.
func (c Client) Get(ctx context.Context, name string) (Claim, error) {
	out, err := c.K.Output(ctx, nil, "get", Resource, name, "-o", "json")
	if err != nil {
		return Claim{}, err
	}
	return ParseClaim(out)
}

// List reads every claim releve made.
func (c Client) List(ctx context.Context) ([]Claim, error) { return c.list(ctx, LabelKey) }

// ForKey reads the claims of one repository and branch.
func (c Client) ForKey(ctx context.Context, key string) ([]Claim, error) {
	return c.list(ctx, LabelKey+"="+key)
}

func (c Client) list(ctx context.Context, selector string) ([]Claim, error) {
	out, err := c.K.Output(ctx, nil, "get", Resource, "-l", selector, "-o", "json")
	if err != nil {
		return nil, err
	}
	return ParseClaims(out)
}

// Delete deletes the claim name without waiting: its sandbox, pod and
// volume follow through owner references.
func (c Client) Delete(ctx context.Context, name string) error {
	_, err := c.K.Output(ctx, nil, "delete", Resource, name, "--wait=false")
	return err
}

// Pods reads every claimed pod.
func (c Client) Pods(ctx context.Context) ([]Pod, error) { return c.pods(ctx, LabelClaimUID) }

func (c Client) pods(ctx context.Context, selector string) ([]Pod, error) {
	out, err := c.K.Output(ctx, nil, "get", "pods", "-l", selector, "-o", "json")
	if err != nil {
		return nil, err
	}
	return ParsePods(out)
}

// Pod returns cl's pod whose session container runs, or ErrNoPod.
func (c Client) Pod(ctx context.Context, cl Claim) (Pod, error) {
	ps, err := c.pods(ctx, LabelClaimUID+"="+cl.UID)
	if err != nil {
		return Pod{}, err
	}
	for _, p := range ps {
		if p.Running && !p.Deleting {
			return p, nil
		}
	}
	return Pod{}, ErrNoPod
}

// WaitReady polls the claim name until its Ready condition is True,
// calling progress each time the reason or message changes.
func (c Client) WaitReady(ctx context.Context, name string, poll time.Duration, progress func(Claim)) (Claim, error) {
	var last Claim
	for {
		cl, err := c.Get(ctx, name)
		if err != nil {
			if ctx.Err() != nil {
				return last, notReady(name, last, ctx.Err())
			}
			return last, err
		}
		if cl.Deleting {
			return cl, fmt.Errorf("claim: %s is being deleted", name)
		}
		if cl.Ready {
			return cl, nil
		}
		if cl.Reason != last.Reason || cl.Message != last.Message {
			progress(cl)
		}
		last = cl
		if err := sleep(ctx, poll); err != nil {
			return last, notReady(name, last, err)
		}
	}
}

func notReady(name string, last Claim, err error) error {
	if last.Reason == "" {
		return fmt.Errorf("claim: %s not ready: %w", name, err)
	}
	return fmt.Errorf("claim: %s not ready (%s: %s): %w", name, last.Reason, last.Message, err)
}

// WaitPod polls until cl has a running pod.
func (c Client) WaitPod(ctx context.Context, cl Claim, poll time.Duration) (Pod, error) {
	for {
		p, err := c.Pod(ctx, cl)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, ErrNoPod) && ctx.Err() == nil {
			return Pod{}, err
		}
		if err := sleep(ctx, poll); err != nil {
			return Pod{}, fmt.Errorf("claim: no running pod for %s: %w", cl.Name, err)
		}
	}
}

// Exec runs command in pod's session container and returns its output.
func (c Client) Exec(ctx context.Context, pod string, command ...string) ([]byte, error) {
	return c.K.Output(ctx, nil, append([]string{"exec", pod, "-c", Container, "--"}, command...)...)
}

// ExecTTY runs command in pod's session container on the terminal.
func (c Client) ExecTTY(ctx context.Context, pod string, command ...string) error {
	return c.K.Interactive(ctx, append([]string{"exec", "-it", pod, "-c", Container, "--"}, command...)...)
}

// PortForward forwards 127.0.0.1:local to remote in pod, until stopped.
// The process is ready once kubectl reports it listens on the port.
func (c Client) PortForward(ctx context.Context, pod string, local, remote int) (kube.Process, error) {
	return c.K.Start(ctx, "Forwarding from 127.0.0.1:"+strconv.Itoa(local)+" ",
		"port-forward", "pod/"+pod, "--address=127.0.0.1",
		strconv.Itoa(local)+":"+strconv.Itoa(remote))
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
