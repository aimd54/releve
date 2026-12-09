// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube/kubetest"
)

func reachFixture(h *harness, agent, iface string) {
	h.fake.On(getClaim, kubetest.Result{Out: readyClaim.JSON()})
	h.fake.On(getPod, kubetest.Result{Out: claimtest.List(runningPod(agent, iface).JSON())})
}

func TestAttachOpensTheTmuxSession(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "opencode", "terminal")
	h.fake.On(execTTY + "tmux attach-session -t releve")
	if err := h.app.Attach(context.Background(), sessionName); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls(execTTY); len(c) != 1 || c[0].Kind != "interactive" {
		t.Errorf("calls = %+v", c)
	}
}

const secret = "abababababababababababababababababababababababababababababababab"

func TestOpenForwardsToOpencodeAndOpensTheBrowser(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "opencode", "opencode-web")
	h.fake.On(execIn+"session-init password", kubetest.Result{Out: `{"user":"opencode","password":"` + secret + `","port":4096}`})
	h.fake.On("port-forward pod/" + podName + " --address=127.0.0.1 4242:4096")
	ctx, cancel := context.WithCancel(context.Background())
	h.app.Browse = func(u string) error {
		h.browsed = append(h.browsed, u)
		cancel() // the user's Ctrl-C
		return nil
	}
	if err := h.app.Open(ctx, OpenOptions{Name: sessionName}); err != nil {
		t.Fatal(err)
	}
	if len(h.browsed) != 1 || h.browsed[0] != "http://127.0.0.1:4242/" {
		t.Errorf("browsed = %v", h.browsed)
	}
	if out := h.stdout.String(); !strings.Contains(out, "user opencode, password "+secret) {
		t.Errorf("stdout = %q", out)
	}
	if c := h.fake.Calls("port-forward"); len(c) != 1 || c[0].Kind != "start" {
		t.Errorf("port-forward calls = %+v", c)
	}
}

func TestOpenRefusesWithoutAPassword(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "opencode", "opencode-web")
	h.fake.On(execIn+"session-init password", kubetest.Result{Out: `{"error":"open /home/session/.config/releve/opencode-password is missing"}`})
	err := h.app.Open(context.Background(), OpenOptions{Name: sessionName, NoBrowser: true})
	if err == nil || !strings.Contains(err.Error(), "opencode-password") {
		t.Errorf("err = %v", err)
	}
	if c := h.fake.Calls("port-forward"); len(c) != 0 {
		t.Errorf("port-forward calls = %+v", c)
	}
}

func TestOpenPrintsTheRemoteControlLink(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "claude-code", "remote-control")
	h.fake.On(execIn+"session-init link",
		kubetest.Result{Out: `{"url":"https://claude.ai/code/session_01abc"}`},
		kubetest.Result{Out: `{"url":""}`})
	if err := h.app.Open(context.Background(), OpenOptions{Name: sessionName, NoBrowser: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.stdout.String(), "https://claude.ai/code/session_01abc") || len(h.browsed) != 0 {
		t.Errorf("stdout = %q, browsed %v", h.stdout.String(), h.browsed)
	}
	h.stdout.Reset()
	if err := h.app.Open(context.Background(), OpenOptions{Name: sessionName, NoBrowser: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.stdout.String(), "Remote Control session "+sessionName) {
		t.Errorf("stdout = %q", h.stdout.String())
	}
}

func TestOpenATerminalSessionPointsToAttach(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "claude-code", "terminal")
	err := h.app.Open(context.Background(), OpenOptions{Name: sessionName})
	if err == nil || !strings.Contains(err.Error(), "releve attach "+sessionName) {
		t.Errorf("err = %v", err)
	}
}
