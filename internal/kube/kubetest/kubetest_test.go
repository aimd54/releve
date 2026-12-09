// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package kubetest_test

import (
	"context"
	"testing"

	"github.com/aimd54/releve/internal/kube"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

func TestFakeAnswersInOrderAndRecords(t *testing.T) {
	f := kubetest.New(t)
	f.On("get pods", kubetest.Result{Out: "a"}, kubetest.Result{Out: "b"})
	f.On("get", kubetest.Result{Err: kubetest.NotFound(`claims "x"`)})
	ctx := context.Background()
	for _, want := range []string{"a", "b", "b"} {
		out, err := f.Output(ctx, nil, "get", "pods")
		if err != nil || string(out) != want {
			t.Fatalf("out = %q, %v, want %q", out, err, want)
		}
	}
	if _, err := f.Output(ctx, []byte("in"), "get", "claims"); !kube.IsNotFound(err) {
		t.Errorf("err = %v, want NotFound", err)
	}
	if err := f.Interactive(ctx, "get", "x"); !kube.IsNotFound(err) {
		t.Errorf("interactive err = %v, want NotFound", err)
	}
	if n := len(f.Calls("get pods")); n != 3 {
		t.Errorf("%d calls to get pods, want 3", n)
	}
	c := f.Calls("get claims")
	if len(c) != 1 || c[0].Stdin != "in" || c[0].Kind != "output" {
		t.Errorf("calls = %+v", c)
	}
	if c := f.Calls("get x"); len(c) != 1 || c[0].Kind != "interactive" {
		t.Errorf("calls = %+v", c)
	}
}

func TestFakeProcessStopsWithTheContext(t *testing.T) {
	f := kubetest.New(t)
	f.On("port-forward", kubetest.Result{})
	ctx, cancel := context.WithCancel(context.Background())
	p, err := f.Start(ctx, "port-forward", "pod/p")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
}
