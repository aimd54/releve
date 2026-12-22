// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"path/filepath"
	"strconv"

	"github.com/aimd54/releve/internal/session"
)

// TmuxSession is the tmux session the agent runs in.
const TmuxSession = "releve"

// Command returns the agent's command line. resume continues the
// workspace's last conversation; opencode's terminal interface, which
// starts a new one when there is none, always continues.
func Command(c Config, s session.Session, resume bool) []string {
	if c.Agent == AgentOpencode {
		if c.Interface == InterfaceTerminal {
			// --standalone makes the interface's server its own child, which
			// ends with it, in place of a background service.
			return []string{"opencode", "--standalone", "--continue"}
		}
		return []string{"opencode", "serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(c.OpencodePort)}
	}
	cmd := []string{"claude"}
	if resume {
		cmd = append(cmd, "--continue")
	}
	if c.Interface == InterfaceRemoteControl {
		cmd = append(cmd, "--remote-control", s.Name)
	}
	return cmd
}

// Env returns the variables the agent gets beyond session-init's own
// environment: gellee's paths, the agent's switches and, for opencode
// serve, its password.
func Env(c Config, s session.Session, password string) []string {
	env := c.GelleeEnv(s)
	switch c.Agent {
	case AgentClaude:
		// Turns telemetry, error reporting, updates and claude.ai MCP
		// servers off one by one, leaving Remote Control on.
		env = append(env, "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1",
			"DISABLE_AUTOUPDATER=1", "ENABLE_CLAUDEAI_MCP_SERVERS=false")
	case AgentOpencode:
		if c.Interface == InterfaceOpencodeWeb {
			env = append(env, "OPENCODE_PASSWORD"+"="+password)
		}
		env = append(env, "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_DISABLE_AUTOUPDATE=1")
		if c.StateRepo != "" {
			env = append(env, "GELLEE_SESSION_START="+filepath.Join(c.GelleeDir, "bin", "gellee-session-start"))
		}
	}
	return env
}
