// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gittest_test

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
)

func TestForgeServesOnlyWithTheCredential(t *testing.T) {
	f := gittest.NewForge(t, "bot", "tok")
	f.CreateRepo("team/proj", map[string]string{"README.md": "hello\n"}, "agent/t")
	main := f.Ref("team/proj", "refs/heads/main")
	if len(main) != 40 || f.Ref("team/proj", "refs/heads/agent/t") != main {
		t.Fatalf("main=%q agent/t=%q", main, f.Ref("team/proj", "refs/heads/agent/t"))
	}
	if f.Ref("team/proj", "refs/heads/absent") != "" {
		t.Fatal("Ref of an absent branch is not empty")
	}

	anon := filepath.Join(t.TempDir(), "anon")
	if out, code := gittest.Run(t, "", "clone", "--quiet", f.URL()+"/team/proj.git", anon); code == 0 {
		t.Fatalf("clone without a credential succeeded\n%s", out)
	}
	u, err := url.Parse(f.URL())
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("bot", "tok")
	dir := filepath.Join(t.TempDir(), "w")
	gittest.Git(t, "", "clone", "--quiet", u.String()+"/team/proj.git", dir)
	if got := gittest.Git(t, dir, "rev-parse", "HEAD"); got != main {
		t.Fatalf("clone HEAD = %q, want %q", got, main)
	}
}

func TestAdvanceAndRefuse(t *testing.T) {
	f := gittest.NewForge(t, "bot", "tok")
	f.CreateRepo("team/proj", map[string]string{"README.md": "hello\n"}, "agent/t")
	before := f.Ref("team/proj", "refs/heads/agent/t")
	after := f.Advance("team/proj", "agent/t")
	if after == before || f.Ref("team/proj", "refs/heads/agent/t") != after {
		t.Fatalf("Advance: before=%q after=%q forge=%q", before, after, f.Ref("team/proj", "refs/heads/agent/t"))
	}
	f.Refuse("team/proj", "refs/heads/agent/t", "agent/t is protected here")
	work := filepath.Join(t.TempDir(), "w")
	gittest.Git(t, "", "clone", "--quiet", "--branch", "agent/t", f.Bare("team/proj"), work)
	gittest.Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "x")
	out, code := gittest.Run(t, work, "push", "origin", "agent/t")
	if code == 0 || !strings.Contains(out, "agent/t is protected here") {
		t.Fatalf("push through Refuse: exit %d\n%s", code, out)
	}
	if f.Ref("team/proj", "refs/heads/agent/t") != after {
		t.Fatal("refused push moved the ref")
	}
}
