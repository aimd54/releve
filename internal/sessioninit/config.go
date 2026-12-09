// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package sessioninit is session-init, the session container's
// entrypoint: it waits for the claim, prepares the workspace through the
// push gate, sets up gellee and the agent, and runs the agent in tmux.
package sessioninit

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aimd54/releve/internal/session"
)

// Agents and interfaces a profile can name.
const (
	AgentClaude            = "claude-code"
	AgentOpencode          = "opencode"
	InterfaceRemoteControl = "remote-control"
	InterfaceOpencodeWeb   = "opencode-web"
	InterfaceTerminal      = "terminal"
)

// Config is session-init's configuration, read from HOME and RELEVE_*
// variables.
type Config struct {
	Home            string // HOME, on the session volume
	AnnotationsFile string // the pod's downward API annotations
	Agent           string // AgentClaude or AgentOpencode
	Interface       string // one of the Interface constants
	ForgeURL        string // forge base URL, no trailing slash
	GateURL         string // push gate base URL, no trailing slash
	StateRepo       string // gellee's state repository, owner/name; empty for none
	StateBranch     string // its branch
	AuthorName      string // the user, author of the session's commits
	AuthorEmail     string
	CommitterName   string // the forge account, their committer
	CommitterEmail  string
	ModelGateway    string        // opencode: OpenAI-compatible base URL
	ModelName       string        // opencode: model id at the gateway
	ModelContext    int           // opencode: context window, in tokens
	ModelOutput     int           // opencode: output limit, in tokens
	OpencodePort    int           // opencode serve's port on 127.0.0.1
	GelleeDir       string        // gellee's bin, lib and skills
	Poll            time.Duration // interval between checks while waiting
}

var (
	refRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	emailRe = regexp.MustCompile(`^[^\s<>@]+@[^\s<>@]+$`)
)

// ConfigFromEnv reads and validates the configuration.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Home:            getenv("HOME"),
		AnnotationsFile: getenv("RELEVE_ANNOTATIONS"),
		Agent:           getenv("RELEVE_AGENT"),
		Interface:       getenv("RELEVE_INTERFACE"),
		ForgeURL:        strings.TrimSuffix(getenv("RELEVE_FORGE_URL"), "/"),
		GateURL:         strings.TrimSuffix(orDefault(getenv("RELEVE_GATE_URL"), "http://127.0.0.1:8099"), "/"),
		StateRepo:       getenv("RELEVE_STATE_REPO"),
		StateBranch:     orDefault(getenv("RELEVE_STATE_BRANCH"), "main"),
		AuthorName:      getenv("RELEVE_AUTHOR_NAME"),
		AuthorEmail:     getenv("RELEVE_AUTHOR_EMAIL"),
		CommitterName:   getenv("RELEVE_COMMITTER_NAME"),
		CommitterEmail:  getenv("RELEVE_COMMITTER_EMAIL"),
		ModelGateway:    getenv("RELEVE_MODEL_GATEWAY"),
		ModelName:       getenv("RELEVE_MODEL_NAME"),
		GelleeDir:       orDefault(getenv("RELEVE_GELLEE_DIR"), "/opt/gellee"),
		Poll:            time.Second,
	}
	var err error
	if c.ModelContext, err = intVar(getenv, "RELEVE_MODEL_CONTEXT", 131072, 1<<30); err != nil {
		return Config{}, err
	}
	if c.ModelOutput, err = intVar(getenv, "RELEVE_MODEL_OUTPUT", 16384, 1<<30); err != nil {
		return Config{}, err
	}
	if c.OpencodePort, err = intVar(getenv, "RELEVE_OPENCODE_PORT", 4096, 65535); err != nil {
		return Config{}, err
	}
	if v := getenv("RELEVE_POLL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("sessioninit: RELEVE_POLL: want a positive duration, got %q", v)
		}
		c.Poll = d
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// intVar reads name as an integer from 1 to limit, or def when unset.
func intVar(getenv func(string) string, name string, def, limit int) (int, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > limit {
		return 0, fmt.Errorf("sessioninit: %s: want an integer from 1 to %d, got %q", name, limit, v)
	}
	return n, nil
}

func (c Config) validate() error {
	for _, p := range []struct{ name, value string }{
		{"HOME", c.Home}, {"RELEVE_ANNOTATIONS", c.AnnotationsFile}, {"RELEVE_GELLEE_DIR", c.GelleeDir},
	} {
		if p.value == "" {
			return fmt.Errorf("sessioninit: %s is required", p.name)
		}
		if !filepath.IsAbs(p.value) {
			return fmt.Errorf("sessioninit: %s must be an absolute path", p.name)
		}
	}
	switch {
	case c.Agent == AgentClaude && (c.Interface == InterfaceRemoteControl || c.Interface == InterfaceTerminal):
	case c.Agent == AgentOpencode && c.Interface == InterfaceOpencodeWeb:
	default:
		return fmt.Errorf("sessioninit: agent %q with interface %q is not supported", c.Agent, c.Interface)
	}
	if err := checkURL("RELEVE_FORGE_URL", c.ForgeURL, "https", "http"); err != nil {
		return err
	}
	if err := checkURL("RELEVE_GATE_URL", c.GateURL, "http", "file"); err != nil {
		return err
	}
	if c.StateRepo != "" && !session.ValidRepository(c.StateRepo) {
		return fmt.Errorf("sessioninit: invalid RELEVE_STATE_REPO %q: want owner/name", c.StateRepo)
	}
	if !refRe.MatchString(c.StateBranch) || strings.HasPrefix(c.StateBranch, "-") {
		return fmt.Errorf("sessioninit: invalid RELEVE_STATE_BRANCH %q", c.StateBranch)
	}
	if err := checkIdent("RELEVE_AUTHOR", c.AuthorName, c.AuthorEmail); err != nil {
		return err
	}
	if err := checkIdent("RELEVE_COMMITTER", c.CommitterName, c.CommitterEmail); err != nil {
		return err
	}
	if c.Agent == AgentOpencode {
		if err := checkURL("RELEVE_MODEL_GATEWAY", c.ModelGateway, "http", "https"); err != nil {
			return err
		}
		if c.ModelName == "" || strings.ContainsAny(c.ModelName, " \t\r\n") {
			return fmt.Errorf("sessioninit: RELEVE_MODEL_NAME must be one word, got %q", c.ModelName)
		}
	}
	return nil
}

func checkURL(name, v string, schemes ...string) error {
	if v == "" {
		return fmt.Errorf("sessioninit: %s is required", name)
	}
	u, err := url.Parse(v)
	if err != nil {
		return fmt.Errorf("sessioninit: %s: %w", name, err)
	}
	if !slices.Contains(schemes, u.Scheme) {
		return fmt.Errorf("sessioninit: %s: scheme must be one of %s", name, strings.Join(schemes, ", "))
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("sessioninit: %s must hold no credentials, query or fragment", name)
	}
	if u.Scheme != "file" && u.Host == "" {
		return fmt.Errorf("sessioninit: %s has no host", name)
	}
	return nil
}

func checkIdent(prefix, name, email string) error {
	if name == "" || strings.ContainsAny(name, "<>\r\n") {
		return fmt.Errorf("sessioninit: %s_NAME is required and holds no '<', '>' or line break", prefix)
	}
	if !emailRe.MatchString(email) {
		return fmt.Errorf("sessioninit: %s_EMAIL: invalid address %q", prefix, email)
	}
	return nil
}

// ProjectsRoot is gellee's projects root, on the session volume.
func (c Config) ProjectsRoot() string { return filepath.Join(c.Home, "projects") }

// StateDir is the checkout of gellee's state repository.
func (c Config) StateDir() string { return filepath.Join(c.Home, "state") }

// Workspace is the checkout of s's repository, at its gellee project
// path, so that gellee finds the project's status and private files.
func (c Config) Workspace(s session.Session) string {
	return filepath.Join(c.ProjectsRoot(), filepath.FromSlash(s.Project))
}

// RepoURL is repo's URL on the forge, which git rewrites to the gate.
func (c Config) RepoURL(repo string) string { return c.ForgeURL + "/" + repo + ".git" }

// HooksDir holds the git hooks of every repository in the session.
func (c Config) HooksDir() string { return filepath.Join(c.Home, ".config", "releve", "git-hooks") }

// OpencodePasswordFile holds opencode serve's password, on the volume.
func (c Config) OpencodePasswordFile() string {
	return filepath.Join(c.Home, ".config", "releve", "opencode-password")
}
