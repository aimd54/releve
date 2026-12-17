// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// gitCommand is git in dir with env added to the process environment.
// When ctx ends, git ends with the processes it started, its transport
// to the forge among them.
func gitCommand(ctx context.Context, dir string, env []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // arguments are built by the gate
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// runGit runs git in dir with env added to the process environment and
// returns its standard output.
func runGit(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := gitCommand(ctx, dir, env, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

// readToken returns the forge token in file, without the space around it.
func readToken(file string) (string, error) {
	b, err := os.ReadFile(file) //nolint:gosec // the path comes from the gate's configuration
	if err != nil {
		return "", fmt.Errorf("gate: read token: %w", err)
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", errors.New("gate: the token file is empty")
	}
	if strings.ContainsAny(t, "\r\n\x00") {
		return "", errors.New("gate: the token file holds more than one line")
	}
	return t, nil
}

// ForgeEnv returns the git configuration for reaching the forge, as
// environment variables. git gives up on a connection that stays silent
// for the stall timeout. With a token file, git asks the gate's credential
// helper for the forge's URL only, and sends the answer with the first
// request; the variables name the token's file and never hold the token.
// A file that holds no usable token is an error.
func ForgeEnv(c Config) ([]string, error) {
	stall, err := c.stallSeconds()
	if err != nil {
		return nil, err
	}
	config := [][2]string{
		{"http.lowSpeedLimit", "1"},
		{"http.lowSpeedTime", strconv.Itoa(stall)},
	}
	if c.TokenFile == "" {
		return configEnv(config), nil
	}
	if _, err := readToken(c.TokenFile); err != nil {
		return nil, err
	}
	forge := strings.TrimSuffix(c.ForgeURL, "/")
	helper := shellQuote(filepath.Join(c.HooksDir, CredentialName)) + " " +
		shellQuote(c.ForgeUser) + " " + shellQuote(c.TokenFile)
	return configEnv(append(config,
		// The empty value drops the helpers any other configuration names.
		[2]string{"credential." + forge + ".helper", ""},
		[2]string{"credential." + forge + ".helper", "!" + helper},
		[2]string{"http." + forge + "/.proactiveAuth", "basic"},
	)), nil
}

// configEnv returns config, pairs of key and value, as the variables git
// reads configuration from.
func configEnv(config [][2]string) []string {
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(config))}
	for i, kv := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	return env
}

// shellQuote returns s as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// CredentialMain is git's credential helper: args are the forge user, the
// token's file and git's operation. It answers get and ignores the other
// operations. The token is read on every call, so a rotated token is
// picked up. It returns the exit status.
func CredentialMain(args []string, stdout, stderr io.Writer) int {
	if len(args) != 3 {
		fmt.Fprintf(stderr, "usage: %s USER TOKEN-FILE OPERATION\n", CredentialName)
		return 2
	}
	if args[2] != "get" {
		return 0
	}
	t, err := readToken(args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, kv := range [][2]string{{"username", args[0]}, {"password", t}} {
		fmt.Fprintf(stdout, "%s=%s\n", kv[0], kv[1])
	}
	return 0
}
