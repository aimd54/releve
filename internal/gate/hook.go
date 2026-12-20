// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// HookName is the name the binary runs as when git starts it as a hook.
const HookName = "pre-receive"

// CredentialName is the name the binary runs as when git starts it as a
// credential helper.
const CredentialName = "releve-credential" //nolint:gosec // a program name, not a credential

// PrepareHooks makes dir hold one hook, pre-receive, and the credential
// helper, both links to the gate binary at self.
func PrepareHooks(dir, self string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	for _, name := range []string{HookName, CredentialName} {
		link := filepath.Join(dir, name)
		if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("gate: %w", err)
		}
		if err := os.Symlink(self, link); err != nil {
			return fmt.Errorf("gate: %w", err)
		}
	}
	return nil
}

// HookMain runs the pre-receive hook: configuration from GATE_*
// variables, the session from the annotations file, commands on stdin.
// It returns the exit status. A refusal goes to the server's log, then to
// stderr, which git relays to the client: writing there can end the hook
// when the client has left.
func HookMain(stdin io.Reader, stderr io.Writer) int {
	ctx := context.Background()
	c, err := ConfigFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintf(stderr, "gate: %v\n", err)
		return 1
	}
	what := "a push"
	deny := func(err error) int {
		logErr := reportRefusal(c, what, strings.TrimPrefix(err.Error(), "gate: "))
		fmt.Fprintf(stderr, "gate: %v\n", err)
		if logErr != nil {
			fmt.Fprintf(stderr, "gate: this refusal is not in the gate's log: %v\n", logErr)
		}
		return 1
	}
	out, err := runGit(ctx, "", nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return deny(err)
	}
	gitDir := strings.TrimSpace(string(out))
	repo, err := c.RepoOf(gitDir)
	if err != nil {
		return deny(err)
	}
	what = "a push to " + repo
	s, err := session.Load(c.AnnotationsFile)
	if err != nil {
		return deny(err)
	}
	if err := RunPreReceive(ctx, c, s, gitDir, stdin, stderr); err != nil {
		return deny(err)
	}
	return 0
}

// RunPreReceive checks every command of a push to the mirror at gitDir,
// then forwards all of them to the forge. Any refusal returns before
// anything is forwarded.
func RunPreReceive(ctx context.Context, c Config, s session.Session, gitDir string, stdin io.Reader, stderr io.Writer) error {
	repo, err := c.RepoOf(gitDir)
	if err != nil {
		return err
	}
	role, ok := c.RoleOf(s, repo)
	if !ok {
		return fmt.Errorf("%s: no push rule", repo)
	}
	want := c.WantRef(role, s)
	var cmds []Command
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 {
			return fmt.Errorf("unexpected hook input %q", sc.Text())
		}
		cmd := Command{Old: f[0], New: f[1], Ref: f[2]}
		if err := CheckRef(want, cmd); err != nil {
			return err
		}
		if err := CheckCommits(ctx, gitDir, role, s, cmd); err != nil {
			return err
		}
		cmds = append(cmds, cmd)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(cmds) == 0 {
		return nil
	}
	return Forward(ctx, c, gitDir, repo, cmds, stderr)
}

// Forward pushes the commands' commits to repo on the forge, atomically
// and never forced, writing git's output, the forge's reasons included,
// to stderr, then a line saying the forge accepted.
func Forward(ctx context.Context, c Config, gitDir, repo string, cmds []Command, stderr io.Writer) error {
	auth, err := ForgeEnv(c)
	if err != nil {
		return err
	}
	args := []string{"push", "--atomic", "--porcelain", c.UpstreamURL(repo)}
	for _, cmd := range cmds {
		args = append(args, cmd.New+":"+cmd.Ref)
	}
	push := gitCommand(ctx, gitDir, auth, args...)
	push.Stdout, push.Stderr = stderr, stderr
	if err := push.Run(); err != nil {
		return errors.New("the forge refused the push or did not confirm it: fetch before pushing again")
	}
	fmt.Fprintln(stderr, "gate: the forge accepted the push")
	return nil
}
