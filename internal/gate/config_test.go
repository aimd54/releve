// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"path/filepath"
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
		{"stall timeout without a unit", map[string]string{"GATE_STALL_TIMEOUT": "60"}, "GATE_STALL_TIMEOUT must be a duration"},
		{"stall timeout of zero", map[string]string{"GATE_STALL_TIMEOUT": "0s"}, "GATE_STALL_TIMEOUT must be a duration"},
		{"stall timeout below git's unit", map[string]string{"GATE_STALL_TIMEOUT": "1500ms"}, "GATE_STALL_TIMEOUT must be a duration"},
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
	c, err := gate.ConfigFromEnv(getenv(map[string]string{"GATE_STATE_BRANCH": "trunk", "GATE_STALL_TIMEOUT": "30s"}))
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

func appEnv(over map[string]string) func(string) string {
	m := map[string]string{
		"GATE_TOKEN_FILE":             "",
		"GATE_FORGE_USER":             "",
		"GATE_FORGE_URL":              "https://github.com",
		"GATE_GITHUB_APP_ID":          "7",
		"GATE_GITHUB_INSTALLATION_ID": "42",
		"GATE_GITHUB_APP_KEY_FILE":    "/etc/releve-gate/credential/credential",
	}
	for k, v := range over {
		m[k] = v
	}
	return getenv(m)
}

func TestConfigFromEnvAppMode(t *testing.T) {
	c, err := gate.ConfigFromEnv(appEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !c.AppMode() || c.APIURL != "https://api.github.com" {
		t.Fatalf("AppMode=%v APIURL=%q", c.AppMode(), c.APIURL)
	}
	f := c.ForgeConfig()
	if f.AppMode() || f.TokenFile != "/var/lib/releve-gate/app-token" || f.ForgeUser != gate.AppTokenUser {
		t.Fatalf("ForgeConfig = %+v", f)
	}
	if _, err := gate.ConfigFromEnv(func(k string) string {
		for _, e := range f.Environ() {
			if name, v, _ := strings.Cut(e, "="); name == k {
				return v
			}
		}
		return ""
	}); err != nil {
		t.Fatalf("the hook cannot read the forge configuration back: %v", err)
	}
}

func TestConfigFromEnvAppModeRefusals(t *testing.T) {
	for name, over := range map[string]map[string]string{
		"token file as well":   {"GATE_TOKEN_FILE": "/etc/releve-gate/token"},
		"forge user":           {"GATE_FORGE_USER": "releve-bot"},
		"no app id":            {"GATE_GITHUB_APP_ID": ""},
		"app id not a number":  {"GATE_GITHUB_APP_ID": "seven"},
		"no installation":      {"GATE_GITHUB_INSTALLATION_ID": ""},
		"installation 0x2a":    {"GATE_GITHUB_INSTALLATION_ID": "0x2a"},
		"relative key file":    {"GATE_GITHUB_APP_KEY_FILE": "key.pem"},
		"api over http":        {"GATE_GITHUB_API_URL": "http://api.github.com"},
		"api with credentials": {"GATE_GITHUB_API_URL": "https://u:p@api.github.com"},
		"forge over http":      {"GATE_FORGE_URL": "http://github.com"},
		"two owners":           {"GATE_MEMORY_REPO": "other/memories"},
		"app id without key":   {"GATE_GITHUB_APP_KEY_FILE": "", "GATE_TOKEN_FILE": "/etc/releve-gate/token", "GATE_FORGE_USER": "releve-bot"},
	} {
		if _, err := gate.ConfigFromEnv(appEnv(over)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAppTokenFileLiesOutsideATrailingSlashRoot(t *testing.T) {
	c, err := gate.ConfigFromEnv(appEnv(map[string]string{"GATE_ROOT": "/var/lib/releve-gate/mirrors/"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.AppTokenFile(); got != "/var/lib/releve-gate/app-token" || strings.HasPrefix(got, filepath.Clean(c.Root)+"/") {
		t.Fatalf("AppTokenFile = %q with Root %q, want a path outside Root", got, c.Root)
	}
}
