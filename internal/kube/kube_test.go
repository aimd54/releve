// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/kube"
)

// stub records its arguments and stdin in $STUB_DIR, prints $STUB_OUT
// and $STUB_ERR and exits $STUB_CODE; with $STUB_SLEEP it prints $STUB_OUT
// and sleeps instead.
const stub = `#!/bin/sh
printf '%s\n' "$@" > "$STUB_DIR/args"
if [ -n "$STUB_SLEEP" ]; then printf '%s' "$STUB_OUT"; if [ -n "$STUB_IGNORE_INT" ]; then trap '' INT; fi; exec sleep "$STUB_SLEEP"; fi
cat > "$STUB_DIR/stdin"
printf '%s' "$STUB_OUT"
printf '%s' "$STUB_ERR" >&2
exit "${STUB_CODE:-0}"
`

func stubKubectl(t *testing.T) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "kubectl")
	if err := os.WriteFile(bin, []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUB_DIR", dir)
	return bin, dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOutputAddsTheNamespaceAndPassesStdin(t *testing.T) {
	bin, dir := stubKubectl(t)
	t.Setenv("STUB_OUT", `{"items":[]}`)
	r := kube.Runner{Bin: bin, Namespace: "forge"}
	out, err := r.Output(context.Background(), []byte("manifest"), "create", "-f", "-")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"items":[]}` {
		t.Errorf("out = %q", out)
	}
	if got := read(t, filepath.Join(dir, "args")); got != "--namespace=forge\ncreate\n-f\n-\n" {
		t.Errorf("args = %q", got)
	}
	if got := read(t, filepath.Join(dir, "stdin")); got != "manifest" {
		t.Errorf("stdin = %q", got)
	}
}

func TestOutputWithoutANamespaceLeavesTheContextsOwn(t *testing.T) {
	bin, dir := stubKubectl(t)
	if _, err := (kube.Runner{Bin: bin}).Output(context.Background(), nil, "get", "pods"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "args")); got != "get\npods\n" {
		t.Errorf("args = %q", got)
	}
}

func TestOutputErrorCarriesTheCodeAndStderr(t *testing.T) {
	bin, _ := stubKubectl(t)
	t.Setenv("STUB_CODE", "1")
	t.Setenv("STUB_ERR", `Error from server (NotFound): sandboxclaims.extensions.agents.x-k8s.io "nope" not found`+"\n")
	_, err := (kube.Runner{Bin: bin}).Output(context.Background(), nil, "get", "x")
	var e *kube.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *kube.Error", err)
	}
	if e.Code != 1 || !strings.HasSuffix(e.Stderr, `"nope" not found`) {
		t.Errorf("error = %+v", e)
	}
	if !kube.IsNotFound(err) || kube.IsAlreadyExists(err) {
		t.Errorf("IsNotFound %v, IsAlreadyExists %v", kube.IsNotFound(err), kube.IsAlreadyExists(err))
	}
}

func TestIsAlreadyExistsReadsKubectlsMessage(t *testing.T) {
	err := &kube.Error{Code: 1, Stderr: `Error from server (AlreadyExists): error when creating "STDIN": sandboxclaims.extensions.agents.x-k8s.io "app-x-b7255c6a" already exists`}
	if !kube.IsAlreadyExists(err) || kube.IsNotFound(err) {
		t.Errorf("IsAlreadyExists %v, IsNotFound %v", kube.IsAlreadyExists(err), kube.IsNotFound(err))
	}
	if kube.IsAlreadyExists(errors.New("Error from server (AlreadyExists)")) {
		t.Error("an error that is not kubectl's counts as AlreadyExists")
	}
}

func TestInteractiveUsesTheTerminalAndReportsTheExitCode(t *testing.T) {
	bin, dir := stubKubectl(t)
	t.Setenv("STUB_OUT", "attached")
	t.Setenv("STUB_CODE", "3")
	var stdout bytes.Buffer
	r := kube.Runner{Bin: bin, Stdin: strings.NewReader("typed"), Stdout: &stdout, Stderr: io.Discard}
	err := r.Interactive(context.Background(), "exec", "-it", "p")
	var e *kube.Error
	if !errors.As(err, &e) || e.Code != 3 {
		t.Fatalf("err = %v, want exit 3", err)
	}
	if stdout.String() != "attached" {
		t.Errorf("stdout = %q", stdout.String())
	}
	if got := read(t, filepath.Join(dir, "stdin")); got != "typed" {
		t.Errorf("stdin = %q", got)
	}
}

func TestStartRunsUntilStopped(t *testing.T) {
	bin, dir := stubKubectl(t)
	t.Setenv("STUB_SLEEP", "30")
	r := kube.Runner{Bin: bin, Stdout: io.Discard, Stderr: io.Discard}
	p, err := r.Start(context.Background(), "", "port-forward", "pod/p", "1:2")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("kubectl did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	select {
	case err := <-done:
		t.Fatalf("kubectl exited before Stop: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	p.Stop()
	select {
	case err := <-done:
		t.Logf("kubectl stopped: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("kubectl still runs after Stop")
	}
}

func TestStopKillsAKubectlThatIgnoresTheInterrupt(t *testing.T) {
	defer kube.SetStopGrace(100 * time.Millisecond)()
	bin, dir := stubKubectl(t)
	t.Setenv("STUB_SLEEP", "30")
	t.Setenv("STUB_IGNORE_INT", "1")
	r := kube.Runner{Bin: bin, Stdout: io.Discard, Stderr: io.Discard}
	p, err := r.Start(context.Background(), "", "port-forward", "pod/p", "1:2")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("kubectl did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.Stop()
	if !closed(p.Exited(), 3*time.Second) {
		t.Fatal("kubectl still runs 3s after Stop, its interrupt ignored")
	}
}

func closed(c <-chan struct{}, within time.Duration) bool {
	select {
	case <-c:
		return true
	case <-time.After(within):
		return false
	}
}

func TestStartIsReadyOnceItsOutputShowsTheLine(t *testing.T) {
	bin, _ := stubKubectl(t)
	t.Setenv("STUB_SLEEP", "30")
	t.Setenv("STUB_OUT", "Forwarding from 127.0.0.1:4242 -> 4096\n")
	var out bytes.Buffer
	r := kube.Runner{Bin: bin, Stdout: &out, Stderr: io.Discard}
	p, err := r.Start(context.Background(), "Forwarding from 127.0.0.1:4242 ", "port-forward", "pod/p", "4242:4096")
	if err != nil {
		t.Fatal(err)
	}
	if !closed(p.Ready(), 5*time.Second) {
		t.Fatal("not ready after the line")
	}
	if closed(p.Exited(), 100*time.Millisecond) {
		t.Fatal("exited before Stop")
	}
	p.Stop()
	if !closed(p.Exited(), 5*time.Second) {
		t.Fatal("still runs after Stop")
	}
	if out.String() != "Forwarding from 127.0.0.1:4242 -> 4096\n" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestStartThatExitsIsNeverReady(t *testing.T) {
	bin, _ := stubKubectl(t)
	t.Setenv("STUB_ERR", "Unable to listen on port 4242")
	t.Setenv("STUB_CODE", "1")
	r := kube.Runner{Bin: bin, Stdout: io.Discard, Stderr: io.Discard}
	p, err := r.Start(context.Background(), "Forwarding from 127.0.0.1:4242 ", "port-forward", "pod/p", "4242:4096")
	if err != nil {
		t.Fatal(err)
	}
	if !closed(p.Exited(), 5*time.Second) {
		t.Fatal("did not exit")
	}
	if closed(p.Ready(), 0) {
		t.Error("ready without the line")
	}
	var e *kube.Error
	if err := p.Wait(); !errors.As(err, &e) || e.Code != 1 {
		t.Errorf("Wait = %v", err)
	}
}

func TestIsForbiddenReadsKubectlsMessage(t *testing.T) {
	err := &kube.Error{Code: 1, Stderr: `Error from server (Forbidden): sandboxes.agents.x-k8s.io "box" is forbidden: User "ada" cannot patch resource "sandboxes"`}
	if !kube.IsForbidden(err) || kube.IsNotFound(err) {
		t.Errorf("IsForbidden %v, IsNotFound %v", kube.IsForbidden(err), kube.IsNotFound(err))
	}
}
