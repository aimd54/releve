// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aimd54/releve/internal/gate"
	"github.com/aimd54/releve/internal/gittest"
)

// process is what /proc shows of a running process.
type process struct{ args, env []byte }

// processesNaming lists the running processes whose arguments hold s.
func processesNaming(t *testing.T, s string) []process {
	t.Helper()
	dirs, err := filepath.Glob("/proc/[0-9]*")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no process under /proc: %v", err)
	}
	var out []process
	for _, d := range dirs {
		args, err := os.ReadFile(filepath.Join(d, "cmdline"))
		if err != nil || !bytes.Contains(args, []byte(s)) {
			continue
		}
		env, err := os.ReadFile(filepath.Join(d, "environ"))
		if err != nil || len(env) == 0 {
			continue // it ended in between
		}
		out = append(out, process{args, env})
	}
	return out
}

func TestTheCredentialStaysOutOfGitsProcesses(t *testing.T) {
	f := newFixture(t)
	secrets := [][]byte{[]byte(botToken), []byte(base64.StdEncoding.EncodeToString([]byte(botUser + ":" + botToken)))}
	var mu sync.Mutex
	seen := map[string]int{}
	f.forge.OnRequest(func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range processesNaming(t, f.forge.URL()) {
			seen[filepath.Base(r.URL.Path)]++
			for _, s := range secrets {
				if bytes.Contains(p.env, s) || bytes.Contains(p.args, s) {
					t.Errorf("%s %s: %q shows the forge credential", r.Method, r.URL.Path, p.args)
				}
			}
		}
	})
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	mu.Lock()
	defer mu.Unlock()
	for _, req := range []string{"refs", "git-upload-pack", "git-receive-pack"} {
		if seen[req] == 0 {
			t.Errorf("no git process was seen during a %s request: %v", req, seen)
		}
	}
}

func TestCredentialMain(t *testing.T) {
	dir := t.TempDir()
	token, empty, two := filepath.Join(dir, "token"), filepath.Join(dir, "empty"), filepath.Join(dir, "two")
	writeFile(t, token, "tok\n")
	writeFile(t, empty, "\n")
	writeFile(t, two, "tok\nhost=elsewhere\n")
	for _, c := range []struct {
		name string
		args []string
		code int
		out  string
	}{
		{"get", []string{"bot", token, "get"}, 0, strings.Join([]string{"username", "bot\npassword", "tok\n"}, "=")},
		{"store", []string{"bot", token, "store"}, 0, ""},
		{"erase", []string{"bot", token, "erase"}, 0, ""},
		{"empty file", []string{"bot", empty, "get"}, 1, ""},
		{"two lines", []string{"bot", two, "get"}, 1, ""},
		{"absent file", []string{"bot", filepath.Join(dir, "absent"), "get"}, 1, ""},
		{"no operation", []string{"bot", token}, 2, ""},
	} {
		var out, errOut bytes.Buffer
		if code := gate.CredentialMain(c.args, &out, &errOut); code != c.code || out.String() != c.out {
			t.Errorf("%s: exit %d, output %q; want %d, %q", c.name, code, out.String(), c.code, c.out)
		}
		if (c.code != 0) != (errOut.Len() > 0) {
			t.Errorf("%s: exit %d with stderr %q", c.name, c.code, errOut.String())
		}
	}
}

// The forge may live under a path, and the configured paths may hold
// characters a shell reads.
func TestTheCredentialReachesAForgeUnderAPath(t *testing.T) {
	forge := gittest.NewForge(t, botUser, botToken)
	f := newFixtureOn(t, forge, func(c *gate.Config) {
		c.ForgeURL = forge.URL() + "/alice/"
		c.HooksDir = filepath.Join(filepath.Dir(c.HooksDir), "it's a $(dir)")
		token := filepath.Join(c.HooksDir, "token")
		writeFile(t, token, botToken)
		c.TokenFile = token
	})
	forge.CreateRepo("alice/alice/proj", map[string]string{"README.md": "nested\n"}, "agent/t")
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
}
