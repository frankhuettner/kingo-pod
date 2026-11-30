package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileOpenRouterClaude(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kingo-claude-course-key.json")
	err := Write(path, Spec{
		Name: "kingo-claude-course-key", Agent: "claude", Way: OpenRouter,
		ConfigDir: "/h/.local/share/kingo/agents/claude", Readable: []string{"/h/.local/share/kingo/claude/2.1.340"},
		Vars: []string{"CLAUDE_CONFIG_DIR"}, Upstream: "https://openrouter.ai/api",
		KeyCommand: []string{"/h/.local/bin/kingo", "keys", "get", "course-key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var p map[string]any
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, data)
	}
	net := p["network"].(map[string]any)
	route := net["custom_credentials"].(map[string]any)["anthropic"].(map[string]any)
	if route["credential_key"] != "cmd://kingo_key" || route["env_var"] != "ANTHROPIC_AUTH_TOKEN" {
		t.Errorf("route %v", route)
	}
	capture := p["credential_capture"].(map[string]any)["kingo_key"].(map[string]any)
	if cmd := toStrings(capture["command"].([]any)); strings.Join(cmd, " ") != "/h/.local/bin/kingo keys get course-key" {
		t.Errorf("capture %v", capture)
	}
	allow := p["filesystem"].(map[string]any)["allow"].([]any)
	if allow[0] != "/h/.local/share/kingo/agents/claude" || allow[1] != "/h/.local/share/kingo/agents/claude.lock" {
		t.Errorf("allow %v", allow)
	}
	vars := strings.Join(toStrings(p["environment"].(map[string]any)["allow_vars"].([]any)), " ")
	for _, v := range []string{"SHLVL", "PATH", "CLAUDE_CONFIG_DIR"} {
		if !strings.Contains(vars, v) {
			t.Errorf("allow_vars lacks %s: %s", v, vars)
		}
	}
	if strings.Contains(string(data), "sk-or-") {
		t.Error("a profile holds a key")
	}
}

func TestProfileLoginAndOpenCode(t *testing.T) {
	login := Profile(Spec{Name: "kingo-claude-login", Agent: "claude", Way: Login, ConfigDir: "/c"})
	if _, ok := login["credential_providers"]; !ok || login["network"].(map[string]any)["block"] != false {
		t.Errorf("login profile %v", login)
	}
	oc := Profile(Spec{Name: "kingo-opencode-x", Agent: "opencode", Way: OpenRouter, ConfigDir: "/o", Upstream: "https://openrouter.ai/api/v1", KeyCommand: []string{"k"}})
	creds := oc["network"].(map[string]any)["custom_credentials"].(map[string]any)
	if _, ok := creds["openrouter"]; !ok {
		t.Errorf("opencode routes %v", creds)
	}
}

func toStrings(xs []any) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i], _ = x.(string)
	}
	return out
}

// look and clickthrough: Chrome's rule on a Mac, the dev server's port;
// nothing of it without them, and no variable twice.
func TestProfileForTheBrowser(t *testing.T) {
	plain := Profile(Spec{Name: "p", Agent: "claude", Vars: []string{"PATH", "KINGO_DEV_PORT"}})
	if _, ok := plain["unsafe_macos_seatbelt_rules"]; ok {
		t.Error("a Mac rule without the browser")
	}
	if _, ok := plain["platform_overrides"]; ok {
		t.Error("a port without a dev server")
	}
	vars := plain["environment"].(map[string]any)["allow_vars"].([]string)
	seen := map[string]bool{}
	for _, v := range vars {
		if seen[v] {
			t.Errorf("%s twice in allow_vars", v)
		}
		seen[v] = true
	}
	p := Profile(Spec{Name: "p", Agent: "claude", MachRegister: []string{"org.chromium.Chromium.MachPortRendezvousServer."}, DevPort: 5173})
	rules, _ := p["unsafe_macos_seatbelt_rules"].([]string)
	if len(rules) != 2 || !strings.Contains(rules[0], `(global-name-prefix "org.chromium.Chromium.MachPortRendezvousServer.")`) ||
		rules[1] != `(allow network-outbound (remote tcp "localhost:5173"))` {
		t.Errorf("rules %q", rules)
	}
	linux := p["platform_overrides"].(map[string]any)["linux"].(map[string]any)["network"].(map[string]any)["open_port"]
	if ports, _ := linux.([]int); len(ports) != 1 || ports[0] != 5173 {
		t.Errorf("open_port %v", linux)
	}
}
