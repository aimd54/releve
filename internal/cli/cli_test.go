// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

const (
	sessionName = "app-x-b7255c6a"
	podName     = "opus-claude-abcde"
	res         = "sandboxclaims.extensions.agents.x-k8s.io"
	getClaim    = "get " + res + " " + sessionName
	getPod      = "get pods -l agents.x-k8s.io/claim-uid=u1"
	execTTY     = "exec -it " + podName + " -c session -- "
	getAll      = "get " + res + " -l releve.aimd54.github.io/key -o json"
	getPods     = "get pods -l agents.x-k8s.io/claim-uid -o json"
	execIn      = "exec " + podName + " -c session -- "
	deleteClaim = "delete " + res + " " + sessionName + " --wait=false"
)

// getByKey selects the claims of the harness checkout by its guard key.
var getByKey = "get " + res + " -l " + claim.LabelKey + "=" + claim.Key("team/app", "agent/x")

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// readyClaim is the session of the harness's checkout, ready for 3 hours.
var readyClaim = claimtest.Claim{
	Name: sessionName, UID: "u1", Profile: "opus-claude",
	Repository: "team/app", Branch: "agent/x", Project: "work/app",
	Ready: "True", Reason: "DependenciesReady", Message: "Pod is Ready",
	Created: now.Add(-3 * time.Hour),
}

func runningPod(agent, iface string) claimtest.Pod {
	return claimtest.Pod{Name: podName, ClaimUID: "u1", Agent: agent, Interface: iface, Running: true}
}

type harness struct {
	app     App
	fake    *kubetest.Fake
	stdout  *bytes.Buffer
	stderr  *bytes.Buffer
	browsed []string
}

// newHarness is an App on a checkout <tmp>/work/app of team/app on
// agent/x, with a fake kubectl and no real browser, dialer or port.
func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(t.TempDir(), "work", "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gittest.Git(t, dir, "init", "-q", "-b", "agent/x")
	gittest.Git(t, dir, "remote", "add", "origin", "git@forge.internal:team/app.git")
	gittest.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	h := &harness{fake: kubetest.New(t), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	h.app = App{
		Claims: claim.Client{K: h.fake}, Dir: dir,
		Stdout: h.stdout, Stderr: h.stderr, Poll: time.Millisecond,
		Now:      func() time.Time { return now },
		Browse:   func(u string) error { h.browsed = append(h.browsed, u); return nil },
		Dial:     func(string) error { return nil },
		FreePort: func() (int, error) { return 4242, nil },
	}
	return h
}

// fullOrder lists the recorded kubectl calls in full, one per line.
func (h *harness) fullOrder() string {
	var out []string
	for _, c := range h.fake.Calls("") {
		out = append(out, strings.Join(c.Args, " "))
	}
	return strings.Join(out, "\n")
}
