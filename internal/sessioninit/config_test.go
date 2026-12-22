// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/session"
)

// testEnv is a valid Claude Code configuration with over applied.
func testEnv(over map[string]string) func(string) string {
	vars := map[string]string{
		"HOME":                   "/home/session",
		"RELEVE_ANNOTATIONS":     "/etc/podinfo/annotations",
		"RELEVE_AGENT":           "claude-code",
		"RELEVE_INTERFACE":       "remote-control",
		"RELEVE_FORGE_URL":       "https://forge.internal/",
		"RELEVE_STATE_REPO":      "team/state",
		"RELEVE_AUTHOR_NAME":     "Ada Author",
		"RELEVE_AUTHOR_EMAIL":    "ada@example.com",
		"RELEVE_COMMITTER_NAME":  "releve bot",
		"RELEVE_COMMITTER_EMAIL": "bot@forge.internal",
	}
	for k, v := range over {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func TestConfigFromEnvDefaults(t *testing.T) {
	c, err := ConfigFromEnv(testEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Home: "/home/session", AnnotationsFile: "/etc/podinfo/annotations",
		Agent: AgentClaude, Interface: InterfaceRemoteControl,
		ForgeURL: "https://forge.internal", GateURL: "http://127.0.0.1:8099",
		StateRepo: "team/state", StateBranch: "main",
		AuthorName: "Ada Author", AuthorEmail: "ada@example.com",
		CommitterName: "releve bot", CommitterEmail: "bot@forge.internal",
		ModelContext: 131072, ModelOutput: 16384, OpencodePort: 4096,
		GelleeDir: "/opt/gellee", ToolsTimeout: 5 * time.Minute, Poll: time.Second,
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got  %+v\nwant %+v", c, want)
	}
}

func TestConfigFromEnvTools(t *testing.T) {
	c, err := ConfigFromEnv(testEnv(map[string]string{"RELEVE_TOOLS": " aqua:mikefarah/yq@4.54.3  go@1.27.4 npm:@scope/pkg@1.0.0 "}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"aqua:mikefarah/yq@4.54.3", "go@1.27.4", "npm:@scope/pkg@1.0.0"}
	if !slices.Equal(c.Tools, want) {
		t.Errorf("Tools = %q, want %q", c.Tools, want)
	}
}

func TestConfigFromEnvOpencode(t *testing.T) {
	c, err := ConfigFromEnv(testEnv(map[string]string{
		"RELEVE_AGENT": "opencode", "RELEVE_INTERFACE": "opencode-web",
		"RELEVE_MODEL_GATEWAY": "http://agentgateway.llm-gateway.svc:8080/v1",
		"RELEVE_MODEL_NAME":    "local/qwen4-35b", "RELEVE_MODEL_CONTEXT": "65536",
		"RELEVE_OPENCODE_PORT": "4100", "RELEVE_POLL": "250ms",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ModelGateway != "http://agentgateway.llm-gateway.svc:8080/v1" || c.ModelName != "local/qwen4-35b" ||
		c.ModelContext != 65536 || c.ModelOutput != 16384 || c.OpencodePort != 4100 ||
		c.Poll != 250*time.Millisecond {
		t.Errorf("got %+v", c)
	}
}

func TestConfigFromEnvOpencodeInTheTerminal(t *testing.T) {
	c, err := ConfigFromEnv(testEnv(map[string]string{
		"RELEVE_AGENT": "opencode", "RELEVE_INTERFACE": "terminal",
		"RELEVE_MODEL_GATEWAY": "http://gateway.invalid:8080/v1", "RELEVE_MODEL_NAME": "m",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Agent != AgentOpencode || c.Interface != InterfaceTerminal {
		t.Errorf("got %+v", c)
	}
}

func TestConfigFromEnvRefuses(t *testing.T) {
	opencode := map[string]string{
		"RELEVE_AGENT": "opencode", "RELEVE_INTERFACE": "opencode-web",
		"RELEVE_MODEL_GATEWAY": "http://gateway.invalid:8080/v1", "RELEVE_MODEL_NAME": "m",
	}
	with := func(base map[string]string, k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range base {
			m[a] = b
		}
		m[k] = v
		return m
	}
	for _, tc := range []struct {
		name string
		over map[string]string
		want string
	}{
		{"relative home", map[string]string{"HOME": "home"}, "HOME must be an absolute path"},
		{"no annotations", map[string]string{"RELEVE_ANNOTATIONS": ""}, "RELEVE_ANNOTATIONS is required"},
		{"unknown agent", map[string]string{"RELEVE_AGENT": "codex"}, "not supported"},
		{"claude on opencode's interface", map[string]string{"RELEVE_INTERFACE": "opencode-web"}, "not supported"},
		{"opencode with remote control", with(opencode, "RELEVE_INTERFACE", "remote-control"), "not supported"},
		{"forge over ftp", map[string]string{"RELEVE_FORGE_URL": "ftp://forge.internal"}, "RELEVE_FORGE_URL: scheme"},
		{"forge with credentials", map[string]string{"RELEVE_FORGE_URL": "https://u:p@forge.internal"}, "no credentials"},
		{"gate over https", map[string]string{"RELEVE_GATE_URL": "https://127.0.0.1:8099"}, "RELEVE_GATE_URL: scheme"},
		{"gate on the filesystem", map[string]string{"RELEVE_GATE_URL": "file:///srv/gate"}, "RELEVE_GATE_URL: scheme"},
		{"state repository without owner", map[string]string{"RELEVE_STATE_REPO": "state"}, "RELEVE_STATE_REPO"},
		{"state branch as an option", map[string]string{"RELEVE_STATE_BRANCH": "-x"}, "RELEVE_STATE_BRANCH"},
		{"author email", map[string]string{"RELEVE_AUTHOR_EMAIL": "ada"}, "RELEVE_AUTHOR_EMAIL"},
		{"committer name with brackets", map[string]string{"RELEVE_COMMITTER_NAME": "a <b>"}, "RELEVE_COMMITTER_NAME"},
		{"opencode without a gateway", with(opencode, "RELEVE_MODEL_GATEWAY", ""), "RELEVE_MODEL_GATEWAY is required"},
		{"opencode model of two words", with(opencode, "RELEVE_MODEL_NAME", "two words"), "RELEVE_MODEL_NAME"},
		{"port out of range", map[string]string{"RELEVE_OPENCODE_PORT": "70000"}, "RELEVE_OPENCODE_PORT"},
		{"zero poll", map[string]string{"RELEVE_POLL": "0s"}, "RELEVE_POLL"},
		{"tool without a version", map[string]string{"RELEVE_TOOLS": "go"}, "RELEVE_TOOLS"},
		{"tool with an empty version", map[string]string{"RELEVE_TOOLS": "go@"}, "RELEVE_TOOLS"},
		{"tool as an option", map[string]string{"RELEVE_TOOLS": "--yes@1"}, "RELEVE_TOOLS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ConfigFromEnv(testEnv(tc.over))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestConfigPaths(t *testing.T) {
	c, err := ConfigFromEnv(testEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	s := session.Session{Repository: "team/app", Branch: "agent/x", Name: "s1", Project: "team/app"}
	for _, p := range [][2]string{
		{c.ProjectsRoot(), "/home/session/projects"},
		{c.StateDir(), "/home/session/state"},
		{c.Workspace(s), "/home/session/projects/team/app"},
		{c.RepoURL("team/app"), "https://forge.internal/team/app.git"},
		{c.HooksDir(), "/home/session/.config/releve/git-hooks"},
	} {
		if p[0] != p[1] {
			t.Errorf("got %s, want %s", p[0], p[1])
		}
	}
}

func TestConfigFromEnvMemoryRepo(t *testing.T) {
	c, err := ConfigFromEnv(testEnv(map[string]string{"RELEVE_MEMORY_REPO": "team/memories"}))
	if err != nil || c.MemoryRepo != "team/memories" || c.MemoryDir() != "/home/session/memories" {
		t.Fatalf("config = %+v, %v", c, err)
	}
	for name, over := range map[string]map[string]string{
		"not owner/name":      {"RELEVE_MEMORY_REPO": "memories"},
		"no state repository": {"RELEVE_MEMORY_REPO": "team/memories", "RELEVE_STATE_REPO": ""},
	} {
		if _, err := ConfigFromEnv(testEnv(over)); err == nil || !strings.Contains(err.Error(), "RELEVE_MEMORY_REPO") {
			t.Errorf("%s: err = %v, want one naming RELEVE_MEMORY_REPO", name, err)
		}
	}
}

func TestGelleeEnv(t *testing.T) {
	s := session.Session{Name: "app-x-0123abcd"}
	c := Config{Home: "/home/session", StateRepo: "team/state", MemoryRepo: "team/memories"}
	want := []string{
		"GELLEE_STATE=/home/session/state", "GELLEE_PROJECTS_ROOT=/home/session/projects",
		"GELLEE_COLLECT=off",
		"GELLEE_MEMORIES=/home/session/memories", "GELLEE_MEMORIES_BRANCH=releve/app-x-0123abcd",
		"GELLEE_MACHINE=releve-app-x-0123abcd",
	}
	if got := c.GelleeEnv(s); !slices.Equal(got, want) {
		t.Errorf("with a store: %q", got)
	}
	c.MemoryRepo = ""
	if got := c.GelleeEnv(s); !slices.Equal(got, want[:3]) {
		t.Errorf("without a store: %q", got)
	}
	c.StateRepo = ""
	if got := c.GelleeEnv(s); got != nil {
		t.Errorf("without a state repository: %q", got)
	}
}

func TestMemoryFlagsNameEveryPath(t *testing.T) {
	s := session.Session{Name: "s1"}
	c := Config{Home: "/home/session", StateRepo: "team/state", MemoryRepo: "team/memories"}
	want := "--store /home/session/memories --state /home/session/state --projects /home/session/projects " +
		"--claude /home/session/.claude --machine releve-s1 --branch releve/s1"
	if got := strings.Join(c.MemoryFlags(s), " "); got != want {
		t.Errorf("flags = %q\nwant    %q", got, want)
	}
}
