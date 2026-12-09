// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package kubetest is a scripted kube.Kubectl for tests.
package kubetest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/aimd54/releve/internal/kube"
)

// Result is what a matched call returns.
type Result struct {
	Out string
	Err error
}

// Call is one recorded call.
type Call struct {
	Kind  string // "output", "interactive" or "start"
	Args  []string
	Stdin string
}

type rule struct {
	prefix  string
	results []Result
}

// Fake answers kubectl calls from rules and records them. A call that
// no rule matches fails the test.
type Fake struct {
	t     testing.TB
	mu    sync.Mutex
	rules []*rule
	calls []Call
}

// New returns a Fake with no rules.
func New(t testing.TB) *Fake { return &Fake{t: t} }

// On answers calls whose space-joined arguments start with prefix, with
// results in order, the last one repeating. Rules match in the order
// they were added.
func (f *Fake) On(prefix string, results ...Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(results) == 0 {
		results = []Result{{}}
	}
	f.rules = append(f.rules, &rule{prefix: prefix, results: results})
}

// Calls returns the recorded calls whose arguments start with prefix,
// in order; an empty prefix returns them all.
func (f *Fake) Calls(prefix string) []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Call
	for _, c := range f.calls {
		if strings.HasPrefix(strings.Join(c.Args, " "), prefix) {
			out = append(out, c)
		}
	}
	return out
}

func (f *Fake) next(kind string, stdin []byte, args []string) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, Call{Kind: kind, Args: args, Stdin: string(stdin)})
	line := strings.Join(args, " ")
	for _, r := range f.rules {
		if strings.HasPrefix(line, r.prefix) {
			res := r.results[0]
			if len(r.results) > 1 {
				r.results = r.results[1:]
			}
			return res
		}
	}
	f.t.Errorf("kubetest: unexpected kubectl %s", line)
	return Result{Err: &kube.Error{Args: args, Code: 1, Stderr: "kubetest: unexpected call"}}
}

// Output answers from the rules.
func (f *Fake) Output(_ context.Context, stdin []byte, args ...string) ([]byte, error) {
	r := f.next("output", stdin, args)
	return []byte(r.Out), r.Err
}

// Interactive answers from the rules; only the error is used.
func (f *Fake) Interactive(_ context.Context, args ...string) error {
	return f.next("interactive", nil, args).Err
}

// Start answers from the rules with a process that runs until stopped
// or until ctx ends.
func (f *Fake) Start(ctx context.Context, args ...string) (kube.Process, error) {
	if r := f.next("start", nil, args); r.Err != nil {
		return nil, r.Err
	}
	p := &Process{done: make(chan struct{})}
	go func() {
		select {
		case <-ctx.Done():
			p.Stop()
		case <-p.done:
		}
	}()
	return p, nil
}

// Process is the Fake's started command.
type Process struct {
	once sync.Once
	done chan struct{}
}

// Wait returns once the process is stopped.
func (p *Process) Wait() error {
	<-p.done
	return nil
}

// Stop ends the process.
func (p *Process) Stop() { p.once.Do(func() { close(p.done) }) }

// NotFound is kubectl's error for a missing object, what being the
// resource and quoted name.
func NotFound(what string) error {
	return &kube.Error{Code: 1, Stderr: "Error from server (NotFound): " + what + " not found"}
}

// AlreadyExists is kubectl create's error for an existing object.
func AlreadyExists(what string) error {
	return &kube.Error{Code: 1, Stderr: `Error from server (AlreadyExists): error when creating "STDIN": ` + what + " already exists"}
}

// Exit is a kubectl failure with code and no message.
func Exit(code int) error { return &kube.Error{Code: code} }
