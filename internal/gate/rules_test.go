// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gate"
	"github.com/aimd54/releve/internal/session"
)

const (
	oidA = "1111111111111111111111111111111111111111"
	oidB = "2222222222222222222222222222222222222222"
	zero = "0000000000000000000000000000000000000000"
)

var testSession = session.Session{Repository: "team/proj", Branch: "agent/t", Name: "s1", Project: "group/a"}

func testConfig() gate.Config {
	return gate.Config{Root: "/m", StateRepo: "team/state", StateBranch: "main", MemoryRepo: "team/memories"}
}

func TestRoleOfAndWantRef(t *testing.T) {
	c := testConfig()
	cases := []struct {
		repo string
		role gate.Role
		want string
	}{
		{"team/proj", gate.RoleSession, "refs/heads/agent/t"},
		{"team/state", gate.RoleState, "refs/heads/main"},
		{"team/memories", gate.RoleMemory, "refs/heads/releve/s1"},
	}
	for _, tc := range cases {
		role, ok := c.RoleOf(testSession, tc.repo)
		if !ok || role != tc.role {
			t.Errorf("RoleOf(%s) = %v, %v", tc.repo, role, ok)
		}
		if got := c.WantRef(role, testSession); got != tc.want {
			t.Errorf("WantRef(%s) = %q, want %q", tc.repo, got, tc.want)
		}
	}
	if _, ok := c.RoleOf(testSession, "team/other"); ok {
		t.Error("RoleOf(team/other) has a role")
	}
}

func TestRepoOf(t *testing.T) {
	root := t.TempDir()
	c := gate.Config{Root: root}
	for _, d := range []string{"team/proj.git", "team/proj"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	got, err := c.RepoOf(filepath.Join(root, "team", "proj.git"))
	if err != nil || got != "team/proj" {
		t.Fatalf("RepoOf = %q, %v", got, err)
	}
	for _, dir := range []string{t.TempDir(), filepath.Join(root, "team", "proj")} {
		if got, err := c.RepoOf(dir); err == nil {
			t.Errorf("RepoOf(%s) = %q, want an error", dir, got)
		}
	}
}

func TestCheckRef(t *testing.T) {
	want := "refs/heads/agent/t"
	if err := gate.CheckRef(want, gate.Command{Old: oidA, New: oidB, Ref: want}); err != nil {
		t.Fatalf("update of the own ref refused: %v", err)
	}
	if err := gate.CheckRef(want, gate.Command{Old: zero, New: oidB, Ref: want}); err != nil {
		t.Fatalf("creation of the own ref refused: %v", err)
	}
	cases := []struct {
		cmd  gate.Command
		want string
	}{
		{gate.Command{Old: oidA, New: zero, Ref: want}, "deletion refused"},
		{gate.Command{Old: oidA, New: oidB, Ref: "refs/heads/main"}, "only refs/heads/agent/t is accepted"},
		{gate.Command{Old: zero, New: oidB, Ref: "refs/tags/v1"}, "only refs/heads/agent/t is accepted"},
		{gate.Command{Old: oidA, New: oidB, Ref: "refs/heads/agent/t2"}, "only refs/heads/agent/t is accepted"},
	}
	for _, tc := range cases {
		err := gate.CheckRef(want, tc.cmd)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v, want %q", tc.cmd, err, tc.want)
		}
	}
}

func TestOwnsStatePath(t *testing.T) {
	owned := []string{"group/a.md", "private/group/a/plan.private.md", "private/group/a/deep/x"}
	notOwned := []string{"group/b.md", "group/a.md.bak", "group/a", "private/group/ab/x",
		"private/group/a", "private/group/b/x", "a.md", "README.md"}
	for _, p := range owned {
		if !gate.OwnsStatePath("group/a", p) {
			t.Errorf("%s not owned by group/a", p)
		}
	}
	for _, p := range notOwned {
		if gate.OwnsStatePath("group/a", p) {
			t.Errorf("%s owned by group/a", p)
		}
	}
}

func TestRoleOfRefusesASessionOnAServedRepository(t *testing.T) {
	c := testConfig()
	for _, repo := range []string{"team/state", "team/memories", "Team/State", "TEAM/memories"} {
		s := testSession
		s.Repository = repo
		for _, served := range []string{repo, "team/state", "team/memories"} {
			if role, ok := c.RoleOf(s, served); ok {
				t.Errorf("session repository %s: RoleOf(%s) = %v, want no role", repo, served, role)
			}
		}
	}
}
