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
	"strings"
)

// runGit runs git in dir with env added to the process environment and
// returns its standard output.
func runGit(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // arguments are built by the gate
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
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

// AuthEnv returns git configuration, as environment variables, that makes
// git ask the gate's credential helper for the forge's URL only, and send
// the answer with the first request. The variables name the token's file
// and never hold the token. It is empty when no token file is configured,
// and an error when the file holds no usable token.
func AuthEnv(c Config) ([]string, error) {
	if c.TokenFile == "" {
		return nil, nil
	}
	if _, err := readToken(c.TokenFile); err != nil {
		return nil, err
	}
	forge := strings.TrimSuffix(c.ForgeURL, "/")
	helper := shellQuote(filepath.Join(c.HooksDir, CredentialName)) + " " +
		shellQuote(c.ForgeUser) + " " + shellQuote(c.TokenFile)
	config := [][2]string{
		// The empty value drops the helpers any other configuration names.
		{"credential." + forge + ".helper", ""},
		{"credential." + forge + ".helper", "!" + helper},
		{"http." + forge + "/.proactiveAuth", "basic"},
	}
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(config))}
	for i, kv := range config {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	return env, nil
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
