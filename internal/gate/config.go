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
	"strconv"
	"strings"
	"time"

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
	StallTimeout    string // how long the forge may stay silent, as a Go duration

	AppID          string // GitHub App id; app mode when AppKeyFile is set
	InstallationID string // the app's installation on the repositories' owner
	AppKeyFile     string // the app's private key
	APIURL         string // GitHub's REST API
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
	{"GATE_STALL_TIMEOUT", func(c *Config) *string { return &c.StallTimeout }},
	{"GATE_GITHUB_APP_ID", func(c *Config) *string { return &c.AppID }},
	{"GATE_GITHUB_INSTALLATION_ID", func(c *Config) *string { return &c.InstallationID }},
	{"GATE_GITHUB_APP_KEY_FILE", func(c *Config) *string { return &c.AppKeyFile }},
	{"GATE_GITHUB_API_URL", func(c *Config) *string { return &c.APIURL }},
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
	if _, err := c.stallSeconds(); err != nil {
		return Config{}, err
	}
	if err := c.checkApp(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// defaultStallTimeout leaves time for a server's work on a push. git's
// server sends a keepalive every five seconds meanwhile, but a forge that
// buffers its responses looks silent until it is done.
const defaultStallTimeout = time.Minute

// stallSeconds is StallTimeout in the unit git takes.
func (c Config) stallSeconds() (int, error) {
	if c.StallTimeout == "" {
		return int(defaultStallTimeout / time.Second), nil
	}
	d, err := time.ParseDuration(c.StallTimeout)
	if err != nil || d < time.Second || d%time.Second != 0 {
		return 0, fmt.Errorf("gate: GATE_STALL_TIMEOUT must be a duration in whole seconds, at least 1s, got %q", c.StallTimeout)
	}
	return int(d / time.Second), nil
}

// AppMode reports whether the gate mints GitHub App tokens.
func (c Config) AppMode() bool { return c.AppKeyFile != "" }

// AppTokenFile is where the gate keeps the current minted token, beside
// the mirrors and outside what git http-backend serves.
func (c Config) AppTokenFile() string {
	return filepath.Join(filepath.Dir(filepath.Clean(c.Root)), "app-token")
}

// ForgeConfig is the configuration the mirrors and the hook use to reach
// the forge: in app mode, the minted token's file and user in place of
// the app's settings.
func (c Config) ForgeConfig() Config {
	if !c.AppMode() {
		return c
	}
	f := c
	f.AppID, f.InstallationID, f.AppKeyFile, f.APIURL = "", "", "", ""
	f.TokenFile, f.ForgeUser = c.AppTokenFile(), AppTokenUser
	return f
}

func (c *Config) checkApp() error {
	if !c.AppMode() {
		if c.AppID != "" || c.InstallationID != "" || c.APIURL != "" {
			return errors.New("gate: GATE_GITHUB_APP_ID, GATE_GITHUB_INSTALLATION_ID and GATE_GITHUB_API_URL need GATE_GITHUB_APP_KEY_FILE")
		}
		return nil
	}
	if c.TokenFile != "" || c.ForgeUser != "" {
		return errors.New("gate: GATE_TOKEN_FILE and GATE_FORGE_USER are not used with a GitHub App")
	}
	if !filepath.IsAbs(c.AppKeyFile) {
		return errors.New("gate: GATE_GITHUB_APP_KEY_FILE must be an absolute path")
	}
	for _, v := range []struct{ name, value string }{
		{"GATE_GITHUB_APP_ID", c.AppID}, {"GATE_GITHUB_INSTALLATION_ID", c.InstallationID},
	} {
		if _, err := strconv.ParseUint(v.value, 10, 64); err != nil {
			return fmt.Errorf("gate: %s must be a decimal number, got %q", v.name, v.value)
		}
	}
	if c.APIURL == "" {
		c.APIURL = "https://api.github.com"
	}
	for _, v := range []struct{ name, value string }{
		{"GATE_FORGE_URL", c.ForgeURL}, {"GATE_GITHUB_API_URL", c.APIURL},
	} {
		if err := checkCredentialURL(v.name, v.value); err != nil {
			return err
		}
	}
	so, _, _ := strings.Cut(c.StateRepo, "/")
	mo, _, _ := strings.Cut(c.MemoryRepo, "/")
	if so != mo {
		return fmt.Errorf("gate: with a GitHub App, the state repository and the memory store must have one owner, got %s and %s", so, mo)
	}
	return nil
}

// checkCredentialURL refuses a URL that carries credentials, or that a
// credential would cross in clear: https, or http to a loopback address.
func checkCredentialURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("gate: %s: %w", name, err)
	}
	if u.User != nil {
		return fmt.Errorf("gate: %s must not hold credentials", name)
	}
	if u.Scheme == "https" {
		return nil
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme == "http" && ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("gate: %s must use https", name)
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
