// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package kube runs kubectl for releve's command-line tool: JSON in and
// out for the API, and the user's terminal for exec and port-forward.
package kube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Kubectl runs kubectl commands. Arguments never name the namespace:
// the implementation adds it.
type Kubectl interface {
	// Output runs a command with stdin and returns its standard output.
	Output(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
	// Interactive runs a command on the user's terminal.
	Interactive(ctx context.Context, args ...string) error
	// Start starts a command that runs until stopped, such as
	// port-forward.
	Start(ctx context.Context, args ...string) (Process, error)
}

// Process is a command started by Start.
type Process interface {
	Wait() error // returns when the command exits
	Stop()       // asks the command to exit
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

// Start starts kubectl, its output on Stdout and Stderr.
func (r Runner) Start(ctx context.Context, args ...string) (Process, error) {
	cmd := r.command(ctx, args)
	cmd.Stdout, cmd.Stderr = r.Stdout, r.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("kube: start kubectl: %w", err)
	}
	return process{cmd: cmd, args: args}, nil
}

type process struct {
	cmd  *exec.Cmd
	args []string
}

func (p process) Wait() error {
	if err := p.cmd.Wait(); err != nil {
		return wrap(p.args, err, "")
	}
	return nil
}

func (p process) Stop() { _ = p.cmd.Process.Signal(os.Interrupt) }

func wrap(args []string, err error, stderr string) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return &Error{Args: args, Code: ee.ExitCode(), Stderr: stderr}
	}
	return fmt.Errorf("kube: kubectl %s: %w", strings.Join(args, " "), err)
}
