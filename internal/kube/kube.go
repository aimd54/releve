// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package kube runs kubectl for releve's command-line tool: JSON in and
// out for the API, and the user's terminal for exec and port-forward.
package kube

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Kubectl runs kubectl commands. Arguments never name the namespace:
// the implementation adds it.
type Kubectl interface {
	// Output runs a command with stdin and returns its standard output.
	Output(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
	// Interactive runs a command on the user's terminal.
	Interactive(ctx context.Context, args ...string) error
	// Start starts a command that runs until stopped, such as
	// port-forward. Its process is ready once a line of its standard
	// output begins with ready; an empty ready is ready at once.
	Start(ctx context.Context, ready string, args ...string) (Process, error)
}

// Process is a command started by Start.
type Process interface {
	Wait() error             // returns when the command exits
	Stop()                   // asks the command to exit
	Ready() <-chan struct{}  // closed once the command printed its ready line
	Exited() <-chan struct{} // closed once the command exited
}

// Error is a kubectl command that exited non-zero.
type Error struct {
	Args   []string
	Code   int
	Stderr string // trimmed; empty for Interactive and Start
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("kubectl %s: exit %d", strings.Join(e.Args, " "), e.Code)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

// IsNotFound reports whether err is the API server's NotFound.
func IsNotFound(err error) bool { return hasReason(err, "NotFound") }

// IsAlreadyExists reports whether err is the API server's AlreadyExists.
func IsAlreadyExists(err error) bool { return hasReason(err, "AlreadyExists") }

// IsForbidden reports whether err is the API server's Forbidden.
func IsForbidden(err error) bool { return hasReason(err, "Forbidden") }

func hasReason(err error, reason string) bool {
	var e *Error
	return errors.As(err, &e) && strings.Contains(e.Stderr, "Error from server ("+reason+")")
}

// Runner runs the kubectl binary Bin with the user's kubectl configuration.
type Runner struct {
	Bin       string    // the kubectl binary
	Namespace string    // empty for the context's namespace
	Stdin     io.Reader // the terminal, for Interactive
	Stdout    io.Writer // for Interactive and Start
	Stderr    io.Writer
}

func (r Runner) command(ctx context.Context, args []string) *exec.Cmd {
	argv := args
	if r.Namespace != "" {
		argv = append([]string{"--namespace=" + r.Namespace}, args...)
	}
	return exec.CommandContext(ctx, r.Bin, argv...) //nolint:gosec // an argument vector built here, no shell
}

// Output runs kubectl with stdin and returns its standard output.
func (r Runner) Output(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := r.command(ctx, args)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, wrap(args, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Interactive runs kubectl on the terminal in Stdin, Stdout and Stderr.
func (r Runner) Interactive(ctx context.Context, args ...string) error {
	cmd := r.command(ctx, args)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r.Stdin, r.Stdout, r.Stderr
	if err := cmd.Run(); err != nil {
		return wrap(args, err, "")
	}
	return nil
}

// Start starts kubectl, its output copied to Stdout and Stderr, and
// watches its standard output for the ready line.
func (r Runner) Start(ctx context.Context, ready string, args ...string) (Process, error) {
	cmd := r.command(ctx, args)
	cmd.Stderr = r.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("kube: start kubectl: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("kube: start kubectl: %w", err)
	}
	p := &process{cmd: cmd, ready: make(chan struct{}), done: make(chan struct{})}
	if ready == "" {
		close(p.ready)
	}
	out := r.Stdout
	if out == nil {
		out = io.Discard
	}
	go func() {
		seen := ready == ""
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			fmt.Fprintln(out, sc.Text())
			if !seen && strings.HasPrefix(sc.Text(), ready) {
				seen = true
				close(p.ready)
			}
		}
		_, _ = io.Copy(out, stdout)
		if err := cmd.Wait(); err != nil {
			p.err = wrap(args, err, "")
		}
		close(p.done)
	}()
	return p, nil
}

type process struct {
	cmd   *exec.Cmd
	ready chan struct{}
	done  chan struct{}
	err   error // set before done is closed
}

func (p *process) Wait() error {
	<-p.done
	return p.err
}

// stopGrace is how long Stop lets kubectl exit after the interrupt.
var stopGrace = 5 * time.Second

// Stop interrupts kubectl, and kills it if it still runs after
// stopGrace.
func (p *process) Stop() {
	_ = p.cmd.Process.Signal(os.Interrupt)
	grace := stopGrace
	go func() {
		select {
		case <-p.done:
		case <-time.After(grace):
			_ = p.cmd.Process.Kill()
		}
	}()
}

func (p *process) Ready() <-chan struct{} { return p.ready }

func (p *process) Exited() <-chan struct{} { return p.done }

func wrap(args []string, err error, stderr string) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return &Error{Args: args, Code: ee.ExitCode(), Stderr: stderr}
	}
	return fmt.Errorf("kube: kubectl %s: %w", strings.Join(args, " "), err)
}
