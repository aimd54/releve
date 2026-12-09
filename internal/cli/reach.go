// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/report"
	"github.com/aimd54/releve/internal/sessioninit"
)

// forwardTimeout bounds the wait for a port-forward to answer.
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
	Port      int  // local port; 0 picks a free one
	NoBrowser bool // print the address without opening a browser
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
		return a.openWeb(ctx, pod, o)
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

func (a App) openWeb(ctx context.Context, pod claim.Pod, o OpenOptions) error {
	var pw report.Password
	if err := a.execReport(ctx, pod.Name, &pw, "password"); err != nil {
		return err
	}
	if pw.Error != "" {
		return errors.New(pw.Error)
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
	deadline := time.Now().Add(forwardTimeout)
	for a.Dial(addr) != nil {
		if time.Now().After(deadline) || ctx.Err() != nil {
			p.Stop()
			_ = p.Wait()
			return fmt.Errorf("the port-forward to %s did not answer on %s", pod.Name, addr)
		}
		time.Sleep(a.Poll)
	}
	url := "http://" + addr + "/"
	fmt.Fprintf(a.Stdout, "%s\nuser %s, password %s\nCtrl-C ends the port-forward\n", url, pw.User, pw.Secret)
	if !o.NoBrowser {
		if err := a.Browse(url); err != nil {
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
