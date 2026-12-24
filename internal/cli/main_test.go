// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func noEnv(string) string { return "" }

func TestMainRefusesABadCommandLine(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"frobnicate"},
		{"start"},
		{"attach", "a", "b"},
		{"list", "extra"},
		{"stop", "--nope"},
		{"pause", "a", "b"},
		{"resume", "--force"},
	} {
		var out, errw bytes.Buffer
		if code := Main(context.Background(), args, nil, &out, &errw, noEnv); code != 2 {
			t.Errorf("%v: exit %d, stderr %q", args, code, errw.String())
		}
		if !strings.Contains(errw.String(), "usage") && !strings.Contains(errw.String(), "unexpected") && !strings.Contains(errw.String(), "flag provided but not defined") {
			t.Errorf("%v: stderr %q", args, errw.String())
		}
	}
}

// stubKubectl records each call as one line in $STUB_DIR/calls and
// prints an empty list.
const stubKubectl = `#!/bin/sh
printf '%s ' "$@" >> "$STUB_DIR/calls"
echo >> "$STUB_DIR/calls"
printf '{"apiVersion":"v1","items":[],"kind":"List"}'
`

func TestMainRunsKubectlInTheNamespace(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(bin, []byte(stubKubectl), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUB_DIR", dir)
	env := map[string]string{"RELEVE_NAMESPACE": "forge", "RELEVE_KUBECTL": bin}
	var out, errw bytes.Buffer
	if code := Main(context.Background(), []string{"list", "--no-check"}, nil, &out, &errw, func(k string) string { return env[k] }); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errw.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	want := "--namespace=forge get sandboxclaims.extensions.agents.x-k8s.io -l releve.aimd54.github.io/key -o json \n" +
		"--namespace=forge get pods -l agents.x-k8s.io/claim-uid -o json \n"
	if string(data) != want {
		t.Errorf("calls = %q\nwant    %q", data, want)
	}
	if !strings.HasPrefix(out.String(), "SESSION") {
		t.Errorf("stdout = %q", out.String())
	}
	// -n overrides the environment.
	if err := os.Remove(filepath.Join(dir, "calls")); err != nil {
		t.Fatal(err)
	}
	if code := Main(context.Background(), []string{"-n", "other", "list", "--no-check"}, nil, &out, &errw, func(k string) string { return env[k] }); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "calls")); !strings.HasPrefix(string(data), "--namespace=other ") {
		t.Errorf("calls = %q", data)
	}
}

func TestMainExitsOneOnARefusal(t *testing.T) {
	t.Chdir(t.TempDir())
	var out, errw bytes.Buffer
	if code := Main(context.Background(), []string{"--kubectl", "/nonexistent/kubectl", "stop", "x"}, nil, &out, &errw, noEnv); code != 1 {
		t.Errorf("exit %d, stderr %q", code, errw.String())
	}
	if !strings.HasPrefix(errw.String(), "releve stop: ") {
		t.Errorf("stderr = %q", errw.String())
	}
}

func TestMainPrintsTheVersion(t *testing.T) {
	var out, errb bytes.Buffer
	code := Main(context.Background(), []string{"version"}, strings.NewReader(""), &out, &errb, func(string) string { return "" })
	if code != 0 || out.String() != "releve dev\n" {
		t.Fatalf("version: exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}
