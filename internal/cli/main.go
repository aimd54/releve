// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/kube"
)

// Version is the release, set at link time.
var Version = "dev"

const usage = `usage: releve [-n namespace] [--kubectl path] <command> [flags] [session]

commands:
  start --profile <name> [--branch agent/<topic>] [--project group/name]
        [--timeout 5m] [--no-login]
                  claim a session for this checkout's repository and branch
  list [--no-check]
                  the sessions in the namespace, and whether their work is pushed
  login [session] log a Claude session in again
  attach [session]
                  open the session's terminal
  open [--port n] [--no-browser] [--timeout 5m] [session]
                  reach the session's interface, once it has started
  pause [--timeout 5m] [session]
                  end the session's pod and keep its workspace; the chart's
                  pause.enabled grants it
  resume [--timeout 5m] [session]
                  start a paused session again
  stop [--force] [session]
                  check that the work is pushed, deliver memories and private
                  files, log Claude out and delete the session
  version         the release of this binary

Flags come before the session name. Without a name, a command acts on
the session of this checkout's repository and current branch. The
namespace defaults to RELEVE_NAMESPACE, then to the current
context's; kubectl to RELEVE_KUBECTL, then to kubectl on the PATH.
`

// Main runs releve with args, the program name left out, and returns
// the exit status: 0 done, 1 refused or failed, 2 a bad command line.
func Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	global := flag.NewFlagSet("releve", flag.ContinueOnError)
	global.SetOutput(stderr)
	global.Usage = func() { fmt.Fprint(stderr, usage) }
	var ns string
	global.StringVar(&ns, "n", getenv("RELEVE_NAMESPACE"), "namespace")
	global.StringVar(&ns, "namespace", getenv("RELEVE_NAMESPACE"), "namespace")
	bin := getenv("RELEVE_KUBECTL")
	if bin == "" {
		bin = "kubectl"
	}
	global.StringVar(&bin, "kubectl", bin, "kubectl binary")
	if err := global.Parse(args); err != nil {
		return 2
	}
	rest := global.Args()
	if len(rest) == 0 {
		global.Usage()
		return 2
	}
	if rest[0] == "version" {
		fmt.Fprintf(stdout, "releve %s\n", Version)
		return 0
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "releve: %v\n", err)
		return 1
	}
	a := App{
		Claims: claim.Client{K: kube.Runner{Bin: bin, Namespace: ns, Stdin: stdin, Stdout: stdout, Stderr: stderr}},
		Dir:    dir, Stdout: stdout, Stderr: stderr, Poll: 2 * time.Second, Now: time.Now,
		Browse: browse, FreePort: freePort,
	}
	return a.run(ctx, rest[0], rest[1:])
}

func (a App) run(ctx context.Context, cmd string, args []string) int {
	fs := flag.NewFlagSet("releve "+cmd, flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	fs.Usage = func() { fmt.Fprint(a.Stderr, usage) }
	maxArgs := 1
	var run func() error
	switch cmd {
	case "start":
		var o StartOptions
		fs.StringVar(&o.Profile, "profile", "", "the profile")
		fs.StringVar(&o.Branch, "branch", "", "the branch, agent/<topic>; the current one by default")
		fs.StringVar(&o.Project, "project", "", "gellee project, group/name; from the checkout's path by default")
		fs.DurationVar(&o.Timeout, "timeout", 5*time.Minute, "how long to wait for the session's pod")
		fs.BoolVar(&o.NoLogin, "no-login", false, "skip the Claude login")
		maxArgs = 0
		run = func() error { return a.Start(ctx, o) }
	case "list":
		noCheck := fs.Bool("no-check", false, "do not check each session's work")
		maxArgs = 0
		run = func() error { return a.List(ctx, !*noCheck) }
	case "login":
		run = func() error { return a.Login(ctx, fs.Arg(0)) }
	case "attach":
		run = func() error { return a.Attach(ctx, fs.Arg(0)) }
	case "open":
		var o OpenOptions
		fs.IntVar(&o.Port, "port", 0, "local port; a free one by default")
		fs.BoolVar(&o.NoBrowser, "no-browser", false, "print the address without opening a browser")
		fs.DurationVar(&o.Timeout, "timeout", 5*time.Minute, "how long to wait for opencode to answer in the session")
		run = func() error { o.Name = fs.Arg(0); return a.Open(ctx, o) }
	case "pause", "resume":
		var o PauseOptions
		fs.DurationVar(&o.Timeout, "timeout", 5*time.Minute, "how long to wait for the session's pod")
		run = func() error {
			o.Name = fs.Arg(0)
			if cmd == "pause" {
				return a.Pause(ctx, o)
			}
			return a.Resume(ctx, o)
		}
	case "stop":
		var o StopOptions
		fs.BoolVar(&o.Force, "force", false, "stop despite unpushed work or undelivered memories")
		run = func() error { o.Name = fs.Arg(0); return a.Stop(ctx, o) }
	default:
		fmt.Fprintf(a.Stderr, "releve: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > maxArgs {
		fmt.Fprintf(a.Stderr, "releve %s: unexpected arguments %v\n", cmd, fs.Args()[maxArgs:])
		return 2
	}
	if err := run(); err != nil {
		fmt.Fprintf(a.Stderr, "releve %s: %v\n", cmd, err)
		if errors.Is(err, errUsage) {
			fmt.Fprint(a.Stderr, usage)
			return 2
		}
		return 1
	}
	return 0
}

// browse opens url in the desktop's browser without waiting for it.
func browse(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, url) //nolint:gosec // an argument vector built here, no shell
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open a browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("pick a local port: %w", err)
	}
	defer func() { _ = l.Close() }()
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("pick a local port: not a TCP address")
	}
	return addr.Port, nil
}
