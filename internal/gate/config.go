// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package gate is the push gate: it serves git to a session over a
// loopback address, from mirrors of the forge, and forwards to the forge
// only the pushes the session may make.
package gate

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// Config is the gate's configuration, read from GATE_* variables.
type Config struct {
	Listen          string // loopback host:port
	Root            string // mirrors live at Root/<owner>/<name>.git
	HooksDir        string // core.hooksPath of every mirror
	AnnotationsFile string // the pod's downward API annotations
	ForgeURL        string // base URL of the forge
	ForgeUser       string // account the token belongs to
	TokenFile       string // forge token; empty sends no credential
	StateRepo       string // owner/name of gellee's state repository
	StateBranch     string // the state repository's branch
	MemoryRepo      string // owner/name of the memory store
}

var envNames = []struct {
	name  string
	field func(*Config) *string
}{
	{"GATE_LISTEN", func(c *Config) *string { return &c.Listen }},
	{"GATE_ROOT", func(c *Config) *string { return &c.Root }},
	{"GATE_HOOKS_DIR", func(c *Config) *string { return &c.HooksDir }},
	{"GATE_ANNOTATIONS", func(c *Config) *string { return &c.AnnotationsFile }},
	{"GATE_FORGE_URL", func(c *Config) *string { return &c.ForgeURL }},
	{"GATE_FORGE_USER", func(c *Config) *string { return &c.ForgeUser }},
	{"GATE_TOKEN_FILE", func(c *Config) *string { return &c.TokenFile }},
	{"GATE_STATE_REPO", func(c *Config) *string { return &c.StateRepo }},
	{"GATE_STATE_BRANCH", func(c *Config) *string { return &c.StateBranch }},
	{"GATE_MEMORY_REPO", func(c *Config) *string { return &c.MemoryRepo }},
}

// ConfigFromEnv reads and validates the configuration.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	var c Config
	for _, e := range envNames {
		*e.field(&c) = getenv(e.name)
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8099"
	}
	if c.StateBranch == "" {
		c.StateBranch = "main"
	}
	for _, r := range []struct{ name, value string }{
		{"GATE_ROOT", c.Root}, {"GATE_HOOKS_DIR", c.HooksDir}, {"GATE_ANNOTATIONS", c.AnnotationsFile},
	} {
		if r.value == "" {
			return Config{}, fmt.Errorf("gate: %s is required", r.name)
		}
		if !filepath.IsAbs(r.value) {
			return Config{}, fmt.Errorf("gate: %s must be an absolute path", r.name)
		}
	}
	if c.ForgeURL == "" {
		return Config{}, errors.New("gate: GATE_FORGE_URL is required")
	}
	u, err := url.Parse(c.ForgeURL)
	if err != nil {
		return Config{}, fmt.Errorf("gate: GATE_FORGE_URL: %w", err)
	}
	if u.User != nil {
		return Config{}, errors.New("gate: GATE_FORGE_URL must not hold credentials; use GATE_TOKEN_FILE")
	}
	if c.TokenFile != "" && u.Scheme != "https" {
		if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
			return Config{}, errors.New("gate: GATE_FORGE_URL must use https when GATE_TOKEN_FILE is set")
		}
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return Config{}, fmt.Errorf("gate: GATE_LISTEN must be a loopback address, got %q", c.Listen)
	}
	if c.TokenFile != "" && c.ForgeUser == "" {
		return Config{}, errors.New("gate: GATE_FORGE_USER is required with GATE_TOKEN_FILE")
	}
	if !session.ValidRepository(c.StateRepo) {
		return Config{}, fmt.Errorf("gate: GATE_STATE_REPO must be owner/name, got %q", c.StateRepo)
	}
	if !session.ValidRepository(c.MemoryRepo) {
		return Config{}, fmt.Errorf("gate: GATE_MEMORY_REPO must be owner/name, got %q", c.MemoryRepo)
	}
	return c, nil
}

// Environ returns the configuration as GATE_* variables, for the hook
// that git http-backend starts.
func (c Config) Environ() []string {
	out := make([]string, 0, len(envNames))
	for _, e := range envNames {
		if v := *e.field(&c); v != "" {
			out = append(out, e.name+"="+v)
		}
	}
	return out
}

// MirrorDir is the bare mirror of repo.
func (c Config) MirrorDir(repo string) string {
	return filepath.Join(c.Root, filepath.FromSlash(repo)+".git")
}

// UpstreamURL is repo on the forge.
func (c Config) UpstreamURL(repo string) string {
	return strings.TrimSuffix(c.ForgeURL, "/") + "/" + repo + ".git"
}
