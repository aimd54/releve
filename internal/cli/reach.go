// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/kube"
	"github.com/aimd54/releve/internal/report"
	"github.com/aimd54/releve/internal/sessioninit"
)

// forwardTimeout bounds the wait for a port-forward to listen.
const forwardTimeout = 10 * time.Second

// Attach opens the session's tmux terminal.
func (a App) Attach(ctx context.Context, name string) error {
	cl, err := a.target(ctx, name)
	if err != nil {
		return err
	}
	pod, err := a.running(ctx, cl)
	if err != nil {
		return err
	}
	return a.Claims.ExecTTY(ctx, pod.Name, "tmux", "attach-session", "-t", sessioninit.TmuxSession)
}

// OpenOptions are open's flags.
type OpenOptions struct {
	Name      string
	Port      int           // local port; 0 picks a free one
	NoBrowser bool          // print the address without opening a browser
	Timeout   time.Duration // for opencode to answer in the pod
}

// Open reaches the session's interface: a port-forward to opencode
// serve, or Remote Control's link.
func (a App) Open(ctx context.Context, o OpenOptions) error {
	cl, err := a.target(ctx, o.Name)
	if err != nil {
		return err
	}
	pod, err := a.running(ctx, cl)
	if err != nil {
		return err
	}
	switch pod.Interface {
	case sessioninit.InterfaceOpencodeWeb:
		return a.openWeb(ctx, cl.Name, pod, o)
	case sessioninit.InterfaceRemoteControl:
		var l report.Link
		if err := a.execReport(ctx, pod.Name, &l, "link"); err != nil {
			return err
		}
		if l.URL != "" {
			fmt.Fprintln(a.Stdout, l.URL)
			return nil
		}
		fmt.Fprintf(a.Stdout, "no link in the terminal yet: open Remote Control session %s in the claude.ai app\n", cl.Name)
		return nil
	}
	return fmt.Errorf("session %s has no interface beyond its terminal: releve attach %s", cl.Name, cl.Name)
}

// waitPassword polls session-init password until opencode answers in
// pod, for up to limit.
func (a App) waitPassword(ctx context.Context, name, pod string, limit time.Duration) (report.Password, error) {
	wctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for said := false; ; {
		var pw report.Password
		err := a.execReport(wctx, pod, &pw, "password")
		if err == nil && !pw.Starting {
			return pw, nil
		}
		if err != nil && wctx.Err() == nil {
			return pw, err
		}
		if !said {
			fmt.Fprintf(a.Stderr, "waiting: session %s is still starting\n", name)
			said = true
		}
		select {
		case <-wctx.Done():
			if ctx.Err() != nil {
				return pw, ctx.Err()
			}
			return pw, fmt.Errorf("session %s has not finished starting after %s: kubectl logs %s -c %s shows how far it is",
				name, limit, pod, claim.Container)
		case <-time.After(a.Poll):
		}
	}
}

func (a App) openWeb(ctx context.Context, name string, pod claim.Pod, o OpenOptions) error {
	pw, err := a.waitPassword(ctx, name, pod.Name, o.Timeout)
	if err != nil {
		return err
	}
	if pw.Error != "" {
		return errors.New(pw.Error)
	}
	if pw.Secret == "" || pw.Port <= 0 {
		return fmt.Errorf("session-init password on %s reported no password or no port", pod.Name)
	}
	port := o.Port
	if port == 0 {
		p, err := a.FreePort()
		if err != nil {
			return err
		}
		port = p
	}
	p, err := a.Claims.PortForward(ctx, pod.Name, port, pw.Port)
	if err != nil {
		return err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	if err := listening(ctx, p, pod.Name, addr); err != nil {
		p.Stop()
		_ = p.Wait()
		return err
	}
	u := signInURL(addr, pw.User, pw.Secret)
	fmt.Fprintf(a.Stdout, "%s\nuser %s, password %s\n", u, pw.User, pw.Secret)
	if pw.Workspace != "" {
		fmt.Fprintf(a.Stdout, "checkout %s\n", pw.Workspace)
	}
	fmt.Fprintln(a.Stdout, "Ctrl-C ends the port-forward")
	if !o.NoBrowser {
		if err := a.Browse(u); err != nil {
			a.warnf("%v", err)
		}
	}
	go func() {
		<-ctx.Done()
		p.Stop()
	}()
	if err := p.Wait(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// signInURL is opencode's web app at addr, signed in: the app reads the
// credentials from auth_token, base64 of user:password, and removes the
// parameter from the address bar.
func signInURL(addr, user, password string) string {
	q := url.Values{"auth_token": {base64.StdEncoding.EncodeToString([]byte(user + ":" + password))}}
	return "http://" + addr + "/?" + q.Encode()
}

// listening waits until kubectl reports that it listens on addr, so that
// the password goes to no other listener; a port-forward that exited
// first, or never reports, is an error.
func listening(ctx context.Context, p kube.Process, pod, addr string) error {
	ended := func() error {
		msg := fmt.Sprintf("the port-forward to %s ended before it listened on %s", pod, addr)
		if err := p.Wait(); err != nil {
			msg += ": " + err.Error()
		}
		return errors.New(msg)
	}
	t := time.NewTimer(forwardTimeout)
	defer t.Stop()
	select {
	case <-p.Ready():
	case <-p.Exited():
		return ended()
	case <-t.C:
		return fmt.Errorf("the port-forward to %s did not listen on %s", pod, addr)
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-p.Exited():
		return ended()
	default:
		return nil
	}
}
