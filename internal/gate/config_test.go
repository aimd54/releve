// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/gate"
)

func baseEnv() map[string]string {
	return map[string]string{
		"GATE_ROOT":        "/var/lib/releve-gate/mirrors",
		"GATE_HOOKS_DIR":   "/var/lib/releve-gate/hooks",
		"GATE_ANNOTATIONS": "/etc/podinfo/annotations",
		"GATE_FORGE_URL":   "https://forge.internal",
		"GATE_FORGE_USER":  "releve-bot",
		"GATE_TOKEN_FILE":  "/etc/releve-gate/token",
		"GATE_STATE_REPO":  "team/state",
		"GATE_MEMORY_REPO": "team/memories",
	}
}

func getenv(over map[string]string) func(string) string {
	env := baseEnv()
	for k, v := range over {
		env[k] = v
	}
	return func(k string) string { return env[k] }
}

func TestConfigFromEnvDefaults(t *testing.T) {
	c, err := gate.ConfigFromEnv(getenv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8099" || c.StateBranch != "main" {
		t.Fatalf("defaults: Listen=%q StateBranch=%q", c.Listen, c.StateBranch)
	}
	if c.ForgeURL != "https://forge.internal" || c.StateRepo != "team/state" {
		t.Fatalf("values not read: %+v", c)
	}
}

func TestConfigFromEnvAcceptsIPv6Loopback(t *testing.T) {
	if _, err := gate.ConfigFromEnv(getenv(map[string]string{"GATE_LISTEN": "[::1]:8099"})); err != nil {
		t.Fatal(err)
	}
}

func TestConfigFromEnvRefusals(t *testing.T) {
	cases := []struct {
		name string
		over map[string]string
		want string
	}{
		{"no root", map[string]string{"GATE_ROOT": ""}, "GATE_ROOT is required"},
		{"relative root", map[string]string{"GATE_ROOT": "mirrors"}, "GATE_ROOT must be an absolute path"},
		{"relative hooks", map[string]string{"GATE_HOOKS_DIR": "hooks"}, "GATE_HOOKS_DIR must be an absolute path"},
		{"no annotations", map[string]string{"GATE_ANNOTATIONS": ""}, "GATE_ANNOTATIONS is required"},
		{"no forge", map[string]string{"GATE_FORGE_URL": ""}, "GATE_FORGE_URL is required"},
		{"forge URL with credentials", map[string]string{"GATE_FORGE_URL": "https://u:p@forge.internal"}, "GATE_FORGE_URL must not hold credentials"},
		{"listen on every address", map[string]string{"GATE_LISTEN": "0.0.0.0:8099"}, "GATE_LISTEN must be a loopback address"},
		{"listen without a host", map[string]string{"GATE_LISTEN": ":8099"}, "GATE_LISTEN must be a loopback address"},
		{"listen on a name", map[string]string{"GATE_LISTEN": "localhost:8099"}, "GATE_LISTEN must be a loopback address"},
		{"token without user", map[string]string{"GATE_FORGE_USER": ""}, "GATE_FORGE_USER is required with GATE_TOKEN_FILE"},
		{"state repository not owner/name", map[string]string{"GATE_STATE_REPO": "state"}, "GATE_STATE_REPO must be owner/name"},
		{"memory repository not owner/name", map[string]string{"GATE_MEMORY_REPO": "a/b/c"}, "GATE_MEMORY_REPO must be owner/name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gate.ConfigFromEnv(getenv(tc.over))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestConfigEnvironRoundTrips(t *testing.T) {
	c, err := gate.ConfigFromEnv(getenv(map[string]string{"GATE_STATE_BRANCH": "trunk"}))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, kv := range c.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	c2, err := gate.ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c2 != c {
		t.Fatalf("round trip: got %+v, want %+v", c2, c)
	}
}

func TestMirrorDirAndUpstreamURL(t *testing.T) {
	c, err := gate.ConfigFromEnv(getenv(map[string]string{"GATE_FORGE_URL": "https://forge.internal/"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.MirrorDir("team/proj"); got != "/var/lib/releve-gate/mirrors/team/proj.git" {
		t.Errorf("MirrorDir = %q", got)
	}
	if got := c.UpstreamURL("team/proj"); got != "https://forge.internal/team/proj.git" {
		t.Errorf("UpstreamURL = %q", got)
	}
}

func TestConfigFromEnvForgeScheme(t *testing.T) {
	cases := []struct {
		name string
		over map[string]string
		ok   bool
	}{
		{"http forge with a token", map[string]string{"GATE_FORGE_URL": "http://forge.internal"}, false},
		{"http forge on an address with a token", map[string]string{"GATE_FORGE_URL": "http://10.1.2.3:3000"}, false},
		{"http forge on loopback with a token", map[string]string{"GATE_FORGE_URL": "http://127.0.0.1:3000"}, true},
		{"http forge on IPv6 loopback with a token", map[string]string{"GATE_FORGE_URL": "http://[::1]:3000"}, true},
		{"http forge with no token", map[string]string{"GATE_FORGE_URL": "http://forge.internal", "GATE_TOKEN_FILE": ""}, true},
		{"https forge with a token", map[string]string{"GATE_FORGE_URL": "https://forge.internal"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gate.ConfigFromEnv(getenv(tc.over))
			if tc.ok && err != nil {
				t.Fatalf("err = %v, want none", err)
			}
			if !tc.ok && (err == nil || !strings.Contains(err.Error(), "GATE_FORGE_URL must use https")) {
				t.Fatalf("err = %v, want one containing %q", err, "GATE_FORGE_URL must use https")
			}
		})
	}
}
