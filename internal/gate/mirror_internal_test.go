// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import "testing"

func TestSymrefHead(t *testing.T) {
	out := "ref: refs/heads/main\tHEAD\n" + "1111111111111111111111111111111111111111\tHEAD\n"
	if got := symrefHead([]byte(out)); got != "refs/heads/main" {
		t.Fatalf("symrefHead = %q", got)
	}
	if got := symrefHead([]byte("1111111111111111111111111111111111111111\tHEAD\n")); got != "" {
		t.Fatalf("symrefHead without a symref = %q", got)
	}
	if got := symrefHead([]byte("ref: refs/tags/x\tHEAD\n")); got != "" {
		t.Fatalf("symrefHead to a tag = %q", got)
	}
}
