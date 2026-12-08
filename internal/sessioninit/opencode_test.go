// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"bytes"
	"strings"
	"testing"
)

func TestOpencodeConfig(t *testing.T) {
	b, err := OpencodeConfig("http://gateway.invalid:8080/v1", "local/qwen4-35b", 65536, 8192)
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, b)
	p := []string{"providers", "releve"}
	model := append(append([]string{}, p...), "models", "default")
	for _, c := range []struct {
		got, want any
	}{
		{at(m, "model"), "releve/default"},
		{at(m, append(p, "package")...), "@opencode/ai/providers/openai-compatible"},
		{at(m, append(p, "settings", "baseURL")...), "http://gateway.invalid:8080/v1"},
		{at(m, append(model, "modelID")...), "local/qwen4-35b"},
		{at(m, append(model, "capabilities", "tools")...), true},
		{at(m, append(model, "limit", "context")...), float64(65536)},
		{at(m, append(model, "limit", "output")...), float64(8192)},
	} {
		if c.got != c.want {
			t.Errorf("got %v, want %v in\n%s", c.got, c.want, b)
		}
	}
}

func TestNewPassword(t *testing.T) {
	p, err := NewPassword(bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if p != strings.Repeat("00", 32) || !ValidPassword(p) {
		t.Errorf("got %q", p)
	}
	if _, err := NewPassword(bytes.NewReader(make([]byte, 10))); err == nil {
		t.Error("a short read gave a password")
	}
	for _, bad := range []string{"", "abc", strings.Repeat("g", 64), strings.Repeat("A", 64)} {
		if ValidPassword(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
