// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/claim/claimtest"
	"github.com/aimd54/releve/internal/kube"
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
	h.fake.On(execIn+"session-init password", kubetest.Result{Out: `{"user":"opencode","password":"` + secret +
		`","port":4096,"workspace":"/home/session/projects/team/app"}`})
	h.fake.On("port-forward pod/"+podName+" --address=127.0.0.1 4242:4096",
		kubetest.Result{Out: "Forwarding from 127.0.0.1:4242 -> 4096\n"})
	ctx, cancel := context.WithCancel(context.Background())
	h.app.Browse = func(u string) error {
		h.browsed = append(h.browsed, u)
		cancel() // the user's Ctrl-C
		return nil
	}
	if err := h.app.Open(ctx, OpenOptions{Name: sessionName}); err != nil {
		t.Fatal(err)
	}
	if len(h.browsed) != 1 {
		t.Fatalf("browsed = %v", h.browsed)
	}
	u, err := url.Parse(h.browsed[0])
	if err != nil {
		t.Fatal(err)
	}
	token, err := base64.StdEncoding.DecodeString(u.Query().Get("auth_token"))
	if u.Scheme+"://"+u.Host+u.Path != "http://127.0.0.1:4242/" || err != nil || string(token) != "opencode:"+secret {
		t.Errorf("browsed %s: token %q, %v", h.browsed[0], token, err)
	}
	out := h.stdout.String()
	for _, want := range []string{h.browsed[0] + "\n", "user opencode, password " + secret, "checkout /home/session/projects/team/app\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q lacks %q", out, want)
		}
	}
	if c := h.fake.Calls("port-forward"); len(c) != 1 || c[0].Kind != "start" {
		t.Errorf("port-forward calls = %+v", c)
	}
	if strings.Contains(h.fullOrder(), secret) {
		t.Errorf("a kubectl argument holds the password, calls\n%s", h.fullOrder())
	}
}

func TestOpenRefusesWhenThePortForwardDoesNotListen(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "opencode", "opencode-web")
	h.fake.On(execIn+"session-init password", kubetest.Result{Out: `{"user":"opencode","password":"` + secret + `","port":4096}`})
	// kubectl could not bind the port, which another process holds and
	// answers on.
	h.fake.On("port-forward pod/"+podName+" --address=127.0.0.1 4242:4096", kubetest.Result{
		Out:  "",
		Exit: &kube.Error{Code: 1},
	})
	err := h.app.Open(context.Background(), OpenOptions{Name: sessionName})
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:4242") {
		t.Errorf("err = %v", err)
	}
	if strings.Contains(h.stdout.String(), secret) || len(h.browsed) != 0 {
		t.Errorf("stdout = %q, browsed %v", h.stdout.String(), h.browsed)
	}
}

func TestOpenRefusesAPasswordReportWithoutPasswordOrPort(t *testing.T) {
	for _, out := range []string{`{}`, `{"user":"opencode","password":"` + secret + `"}`, `{"user":"opencode","port":4096}`} {
		h := newHarness(t)
		reachFixture(h, "opencode", "opencode-web")
		h.fake.On(execIn+"session-init password", kubetest.Result{Out: out})
		if err := h.app.Open(context.Background(), OpenOptions{Name: sessionName, NoBrowser: true}); err == nil {
			t.Errorf("%s: no error", out)
		}
		if c := h.fake.Calls("port-forward"); len(c) != 0 {
			t.Errorf("%s: port-forward calls = %+v", out, c)
		}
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

func TestOpenWaitsUntilOpencodeAnswers(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "opencode", "opencode-web")
	ready := `{"user":"opencode","password":"` + secret + `","port":4096}`
	h.fake.On(execIn+"session-init password",
		kubetest.Result{Out: `{"starting":true,"error":"open /home/session/.config/releve/opencode-password is missing"}`},
		kubetest.Result{Out: strings.Replace(ready, "{", `{"starting":true,`, 1)},
		kubetest.Result{Out: ready})
	h.fake.On("port-forward pod/"+podName+" --address=127.0.0.1 4242:4096",
		kubetest.Result{Out: "Forwarding from 127.0.0.1:4242 -> 4096\n"})
	ctx, cancel := context.WithCancel(context.Background())
	h.app.Browse = func(string) error {
		cancel() // the user's Ctrl-C
		return nil
	}
	time.AfterFunc(10*time.Second, cancel)
	if err := h.app.Open(ctx, OpenOptions{Name: sessionName, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if c := h.fake.Calls(execIn + "session-init password"); len(c) != 3 {
		t.Errorf("%d password calls, want 3", len(c))
	}
	if !strings.Contains(h.stdout.String(), "password "+secret) {
		t.Errorf("stdout = %q", h.stdout.String())
	}
	if n := strings.Count(h.stderr.String(), "still starting"); n != 1 {
		t.Errorf("%d waiting messages, want 1: %q", n, h.stderr.String())
	}
}

func TestOpenGivesUpOnASessionThatStaysStarting(t *testing.T) {
	h := newHarness(t)
	reachFixture(h, "opencode", "opencode-web")
	h.fake.On(execIn+"session-init password", kubetest.Result{Out: `{"user":"opencode","password":"` + secret + `","port":4096,"starting":true}`})
	err := h.app.Open(context.Background(), OpenOptions{Name: sessionName, NoBrowser: true, Timeout: 20 * time.Millisecond})
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"has not finished starting", "20ms", "logs " + podName + " -c session"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err %q lacks %q", err, want)
		}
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
	for _, agent := range []string{"claude-code", "opencode"} {
		h := newHarness(t)
		reachFixture(h, agent, "terminal")
		err := h.app.Open(context.Background(), OpenOptions{Name: sessionName})
		if err == nil || !strings.Contains(err.Error(), "releve attach "+sessionName) {
			t.Errorf("%s: err = %v", agent, err)
		}
		if c := append(h.fake.Calls("exec"), h.fake.Calls("port-forward")...); len(c) != 0 {
			t.Errorf("%s: open reached into the pod: %+v", agent, c)
		}
	}
}
