// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package session_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/session"
)

func valid() map[string]string {
	return map[string]string{
		session.KeyRepository: "team/proj",
		session.KeyBranch:     "agent/add-login",
		session.KeyName:       "s-7f3a",
		session.KeyProject:    "group/proj",
	}
}

func TestParseAnnotationsReadsTheDownwardAPIFormat(t *testing.T) {
	in := "kubectl.kubernetes.io/note=\"a \\\"quoted\\\" word\"\n" +
		"releve.aimd54.github.io/branch=\"agent/x\"\n" +
		"\n" +
		"releve.aimd54.github.io/repository=\"team/proj\"\n"
	got, err := session.ParseAnnotations(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"kubectl.kubernetes.io/note":         `a "quoted" word`,
		"releve.aimd54.github.io/branch":     "agent/x",
		"releve.aimd54.github.io/repository": "team/proj",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d keys %v, want %d", len(got), got, len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestParseAnnotationsRefusesMalformedLines(t *testing.T) {
	for _, in := range []string{"no-equals-sign\n", "k=unquoted\n", "k=\"open\n"} {
		if _, err := session.ParseAnnotations(strings.NewReader(in)); err == nil {
			t.Errorf("%q parsed without an error", in)
		}
	}
}

func TestFromAnnotationsAcceptsAValidSession(t *testing.T) {
	s, err := session.FromAnnotations(valid())
	if err != nil {
		t.Fatal(err)
	}
	want := session.Session{Repository: "team/proj", Branch: "agent/add-login", Name: "s-7f3a", Project: "group/proj"}
	if s != want {
		t.Fatalf("got %+v, want %+v", s, want)
	}
}

func TestFromAnnotationsIncomplete(t *testing.T) {
	for _, k := range []string{session.KeyRepository, session.KeyBranch, session.KeyName, session.KeyProject} {
		a := valid()
		delete(a, k)
		if _, err := session.FromAnnotations(a); !errors.Is(err, session.ErrIncomplete) {
			t.Errorf("without %s: err = %v, want ErrIncomplete", k, err)
		}
	}
}

func TestFromAnnotationsRefusesInvalidValues(t *testing.T) {
	cases := []struct{ key, value string }{
		{session.KeyBranch, "main"},
		{session.KeyBranch, "agent/"},
		{session.KeyBranch, "agent/../main"},
		{session.KeyBranch, "agent/.hidden"},
		{session.KeyBranch, "agent/x.lock"},
		{session.KeyBranch, "agent//x"},
		{session.KeyRepository, "proj"},
		{session.KeyRepository, "a/b/c"},
		{session.KeyRepository, "team/proj.git"},
		{session.KeyRepository, "../proj"},
		{session.KeyName, "S1"},
		{session.KeyName, "-s1"},
		{session.KeyProject, "../other"},
		{session.KeyProject, "group/"},
		{session.KeyProject, "group/a b"},
		{session.KeyProject, "group"},
		{session.KeyProject, "g/n/sub"},
	}
	for _, c := range cases {
		a := valid()
		a[c.key] = c.value
		_, err := session.FromAnnotations(a)
		if err == nil || errors.Is(err, session.ErrIncomplete) {
			t.Errorf("%s=%q: err = %v, want a validation error", c.key, c.value, err)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "annotations")
	if _, err := session.Load(path); !errors.Is(err, session.ErrIncomplete) {
		t.Fatalf("missing file: err = %v, want ErrIncomplete", err)
	}
	content := "releve.aimd54.github.io/branch=\"agent/x\"\nreleve.aimd54.github.io/project=\"g/p\"\n" +
		"releve.aimd54.github.io/repository=\"team/proj\"\nreleve.aimd54.github.io/session=\"s1\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := session.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Repository != "team/proj" || s.Branch != "agent/x" || s.Name != "s1" || s.Project != "g/p" {
		t.Fatalf("got %+v", s)
	}
}
