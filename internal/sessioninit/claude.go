// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// ClaudeState returns ~/.claude.json's content with Claude Code's
// first-run state set: onboarding done, a theme, and workspace trusted.
// Without them an unattended start stops on a prompt. Other keys are
// kept; data may be empty.
func ClaudeState(data []byte, workspace string) ([]byte, error) {
	root, err := object(data)
	if err != nil {
		return nil, fmt.Errorf("sessioninit: ~/.claude.json: %w", err)
	}
	root["hasCompletedOnboarding"] = true
	if _, ok := root["theme"]; !ok {
		root["theme"] = "dark"
	}
	projects, err := child(root, "projects")
	if err != nil {
		return nil, fmt.Errorf("sessioninit: ~/.claude.json: %w", err)
	}
	project, err := child(projects, workspace)
	if err != nil {
		return nil, fmt.Errorf("sessioninit: ~/.claude.json: %w", err)
	}
	project["hasTrustDialogAccepted"] = true
	return marshal(root)
}

// ClaudeResume reports whether ~/.claude.json records a conversation in
// workspace, which a restarted agent continues.
func ClaudeResume(data []byte, workspace string) bool {
	root, err := object(data)
	if err != nil {
		return false
	}
	projects, _ := root["projects"].(map[string]any)
	project, _ := projects[workspace].(map[string]any)
	id, _ := project["lastSessionId"].(string)
	return id != ""
}

// Hook is a command Claude Code runs on an event.
type Hook struct{ Event, Command string }

// ClaudeSettings returns ~/.claude/settings.json's content with each hook
// registered once and each variable set. Other keys are kept.
func ClaudeSettings(data []byte, hooks []Hook, env map[string]string) ([]byte, error) {
	root, err := object(data)
	if err != nil {
		return nil, fmt.Errorf("sessioninit: settings.json: %w", err)
	}
	vars, err := child(root, "env")
	if err != nil {
		return nil, fmt.Errorf("sessioninit: settings.json: %w", err)
	}
	for k, v := range env {
		vars[k] = v
	}
	events, err := child(root, "hooks")
	if err != nil {
		return nil, fmt.Errorf("sessioninit: settings.json: %w", err)
	}
	for _, h := range hooks {
		var list []any
		if v, ok := events[h.Event]; ok && v != nil {
			if list, ok = v.([]any); !ok {
				return nil, fmt.Errorf("sessioninit: settings.json: hooks.%s is not a list", h.Event)
			}
		}
		if !hasCommand(list, h.Command) {
			list = append(list, map[string]any{
				"hooks": []any{map[string]any{"type": "command", "command": h.Command}},
			})
		}
		events[h.Event] = list
	}
	return marshal(root)
}

func hasCommand(list []any, command string) bool {
	for _, e := range list {
		entry, _ := e.(map[string]any)
		inner, _ := entry["hooks"].([]any)
		for _, h := range inner {
			hook, _ := h.(map[string]any)
			if hook["command"] == command {
				return true
			}
		}
	}
	return false
}

// CredentialsReady reports whether a credentials file holds a login. A
// client whose login expired keeps the file with empty tokens.
func CredentialsReady(data []byte) bool {
	var f struct {
		ClaudeAiOauth struct {
			AccessToken string `json:"accessToken"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(data, &f) != nil {
		return false
	}
	return f.ClaudeAiOauth.AccessToken != ""
}

// object parses data as a JSON object; empty data is an empty object.
func object(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("not a JSON object")
	}
	return m, nil
}

// child returns m[key] as an object, creating it when absent.
func child(m map[string]any, key string) (map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		c := map[string]any{}
		m[key] = c
		return c, nil
	}
	c, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%q is not an object", key)
	}
	return c, nil
}

// marshal renders v as indented JSON with a final newline.
func marshal(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
