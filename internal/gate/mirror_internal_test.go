// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
)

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

// The mirror directory appears under its final name only once it is
// complete: hook, receive settings and HEAD are all set before then, so
// no request can reach a mirror that would accept an unchecked push.
func TestMirrorIsPublishedComplete(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	forge := gittest.NewForge(t, "bot", "tok")
	forge.CreateRepo("alice/proj", map[string]string{"README.md": "x\n"})
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Root: filepath.Join(dir, "mirrors"), HooksDir: filepath.Join(dir, "hooks"),
		ForgeURL: forge.URL(), ForgeUser: "bot", TokenFile: token}
	if err := os.MkdirAll(cfg.HooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	helper := "#!/bin/sh\nprintf '%s=%s\\n' username bot password tok\n"
	if err := os.WriteFile(filepath.Join(cfg.HooksDir, CredentialName), []byte(helper), 0o755); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	logFile := filepath.Join(dir, "log")
	wrapper := filepath.Join(dir, "bin")
	if err := os.MkdirAll(wrapper, 0o755); err != nil {
		t.Fatal(err)
	}
	// The mirror's git receives only PATH, HOME and GIT_SSL_CAINFO: the
	// paths are written into the script.
	script := fmt.Sprintf("#!/bin/sh\nif [ -d %q ]; then echo \"$*\" >> %q; fi\nexec %q \"$@\"\n",
		cfg.MirrorDir("alice/proj"), logFile, realGit)
	if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(script), 0o755); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := NewMirrors(cfg).Refresh(context.Background(), "alice/proj"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(logFile) //nolint:gosec // a path of the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.HasPrefix(l, "fetch ") {
			seen = append(seen, l)
		}
	}
	if len(seen) > 0 {
		t.Fatalf("git ran against the mirror's final path before it was complete: %q", seen)
	}
	if !strings.Contains(string(b), "fetch ") {
		t.Fatalf("the wrapper saw no fetch, so it did not run: %q", b)
	}
}
