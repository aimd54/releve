// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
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

// AuthEnv returns git configuration, as environment variables, that sends
// the forge credential to the forge's URL only. It is empty when no token
// file is configured. The token is read on every call, so a rotated
// token is picked up.
func AuthEnv(c Config) ([]string, error) {
	if c.TokenFile == "" {
		return nil, nil
	}
	tok, err := os.ReadFile(c.TokenFile) //nolint:gosec // the path comes from the gate's configuration
	if err != nil {
		return nil, fmt.Errorf("gate: read token: %w", err)
	}
	t := strings.TrimSpace(string(tok))
	if t == "" {
		return nil, errors.New("gate: the token file is empty")
	}
	basic := base64.StdEncoding.EncodeToString([]byte(c.ForgeUser + ":" + t))
	key := "http." + strings.TrimSuffix(c.ForgeURL, "/") + "/.extraHeader"
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=" + key,
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + basic,
	}, nil
}
