package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

func someKeys() *keys.File {
	return &keys.File{Keys: []keys.Key{
		{Name: "course key", Kind: "openrouter", Value: "sk-or-v1-a"},
		{Name: "my own", Kind: "openrouter", Value: "sk-or-v1-b"},
		{Name: "claude", Kind: "anthropic", Value: "sk-ant-api03-c"},
		{Name: "naver", Kind: "naver", Value: "n"},
	}}
}

func keyName(k *keys.Key) string {
	if k == nil {
		return "-"
	}
	return k.Name
}

// Which key an agent takes in a project, without asking.
func TestAgentKey(t *testing.T) {
	f := someKeys()
	for _, c := range []struct {
		p      *project.Project
		agent  string
		want   string
		choose bool
	}{
		{&project.Project{Keys: map[string]string{"openrouter": "my-own"}}, "claude", "my own", false},
		{&project.Project{Keys: map[string]string{"anthropic": "claude"}}, "claude", "claude", false},
		{&project.Project{Keys: map[string]string{"anthropic": "claude", "openrouter": "course-key"}}, "claude", "course key", false},
		{&project.Project{Keys: map[string]string{"anthropic": "claude", "openrouter": "course-key"}, Agents: "anthropic"}, "claude", "claude", false},
		{&project.Project{Keys: map[string]string{"anthropic": "claude", "openrouter": "course-key"}, Agents: "anthropic"}, "opencode", "course key", false},
		// ko in a project with only Anthropic's: it asks among OpenRouter's
		{&project.Project{Keys: map[string]string{"anthropic": "claude"}}, "opencode", "-", true},
		// a key that is gone, or of another kind under the kind's name, counts not
		{&project.Project{Keys: map[string]string{"openrouter": "gone"}}, "claude", "-", true},
		{&project.Project{Keys: map[string]string{"openrouter": "claude"}}, "claude", "-", true},
		{nil, "claude", "-", true},
		{&project.Project{Keys: map[string]string{"naver": "naver"}}, "claude", "-", true},
	} {
		k, choose := agentKey(f, c.p, c.agent)
		if keyName(k) != c.want || choose != c.choose {
			t.Errorf("%+v %s: %s %v, want %s %v", c.p, c.agent, keyName(k), choose, c.want, c.choose)
		}
	}
	// only one key the agent can use: that one
	one := &keys.File{Keys: []keys.Key{{Name: "claude", Kind: "anthropic", Value: "x"}, {Name: "naver", Kind: "naver", Value: "n"}}}
	if k, choose := agentKey(one, &project.Project{}, "claude"); keyName(k) != "claude" || choose {
		t.Errorf("only one: %s %v", keyName(k), choose)
	}
	if k, choose := agentKey(one, &project.Project{}, "opencode"); k != nil || choose {
		t.Errorf("opencode, only Anthropic's: %s %v", keyName(k), choose)
	}
}

func TestKeysByKind(t *testing.T) {
	f := someKeys()
	got, err := keysByKind(f, []string{"course-key", "claude", "naver"})
	if err != nil || len(got) != 3 || got["openrouter"] != "course-key" || got["anthropic"] != "claude" || got["naver"] != "naver" {
		t.Errorf("%v %v", got, err)
	}
	if _, err := keysByKind(f, []string{"course-key", "my-own"}); err == nil || !strings.Contains(err.Error(), `"course key" and "my own" are both for OpenRouter`) {
		t.Errorf("two of a kind: %v", err)
	}
	if got, err := keysByKind(f, nil); got != nil || err != nil {
		t.Errorf("none: %v %v", got, err)
	}
}

// A second kind of key changes nothing for the agents.
func TestGiveKey(t *testing.T) {
	p := &project.Project{Keys: map[string]string{"anthropic": "claude"}}
	giveKey(p, keys.Key{Name: "course key", Kind: "openrouter"})
	if p.Agents != "anthropic" || p.Keys["openrouter"] != "course-key" {
		t.Errorf("%+v", p)
	}
	p = &project.Project{Keys: map[string]string{"openrouter": "course-key"}}
	giveKey(p, keys.Key{Name: "claude", Kind: "anthropic"})
	if p.Agents != "" {
		t.Errorf("OpenRouter's stays without a word: %+v", p)
	}
	p = &project.Project{Keys: map[string]string{"anthropic": "claude"}}
	giveKey(p, keys.Key{Name: "naver", Kind: "naver"})
	if p.Agents != "" {
		t.Errorf("a key the agents cannot use: %+v", p)
	}
}

func TestProjectKeysLine(t *testing.T) {
	f := someKeys()
	for _, c := range []struct {
		p    project.Project
		want string
	}{
		{project.Project{}, "no key yet"},
		{project.Project{Keys: map[string]string{"openrouter": "course-key"}}, "key: course key"},
		{project.Project{Keys: map[string]string{"openrouter": "course-key", "naver": "naver"}}, "keys: naver, course key"},
		{project.Project{Keys: map[string]string{"openrouter": "course-key", "anthropic": "claude"}}, "keys: claude, course key · agents: OpenRouter's"},
		{project.Project{Keys: map[string]string{"openrouter": "course-key", "anthropic": "claude"}, Agents: "anthropic"}, "keys: claude, course key · agents: Anthropic's"},
	} {
		if got := projectKeysLine(c.p, f); got != c.want {
			t.Errorf("%+v: %q, want %q", c.p, got, c.want)
		}
	}
}

// kc with an Anthropic key: Claude's models through Anthropic's API, the
// key through nono's proxy as for OpenRouter's; ko cannot take it.
func TestKcWithAnthropicKey(t *testing.T) {
	l := newLaptop(t)
	if r := l.run(anthropicKey+"\n", "keys", "add", "claude"); r.code != 0 {
		t.Fatal(r.err)
	}
	if r := l.run("", "projects", "new", "~/projects/practice"); r.code != 0 {
		t.Fatal(r.err)
	}
	dir := filepath.Join(l.places.Home, "projects", "practice")
	if p := projects(t, l).Projects[0]; p.Keys["anthropic"] != "claude" {
		t.Fatalf("the project's keys: %v", p.Keys)
	}
	l.env["KINGO_DRY_RUN"] = "1"
	r := l.run("", "kpc", dir)
	if r.code != 0 || strings.Contains(r.out, "CLAUDE_CODE_MAX_CONTEXT_TOKENS") {
		t.Fatalf("kpc: %d %s\n%s", r.code, r.err, r.out)
	}
	p := readJSON(t, profileFile(t, l, "kingo-claude-claude"))
	route := p["network"].(map[string]any)["custom_credentials"].(map[string]any)["anthropic"].(map[string]any)
	if route["upstream"] != "https://api.anthropic.com" || route["inject_header"] != "Authorization" ||
		route["credential_format"] != "Bearer {}" || route["env_var"] != "ANTHROPIC_AUTH_TOKEN" {
		t.Errorf("route %v", route)
	}
	s := readJSON(t, filepath.Join(agentDir(t, l, "claude"), "kingo-settings.json"))
	if env := s["env"].(map[string]any); env["ANTHROPIC_MODEL"] != "" || env["CLAUDE_CODE_SUBAGENT_MODEL"] != "" || env["ANTHROPIC_API_KEY"] != "" {
		t.Errorf("model settings %v", env)
	}

	r = l.run("", "kpo", dir)
	if r.code != 1 || !strings.Contains(r.err, "OpenCode takes only an OpenRouter key, and you have none yet") {
		t.Errorf("kpo: %d %s", r.code, r.err)
	}

	// an OpenRouter key too: ko takes it, and kc stays with Claude
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatal(r.err)
	}
	if r = l.run("", "kpo", dir); r.code != 0 || !strings.Contains(r.out, "/kingo-opencode-course-key.json") {
		t.Fatalf("kpo: %d %s\n%s", r.code, r.err, r.out)
	}
	if r = l.run("", "kpc", dir); r.code != 0 || !strings.Contains(r.out, "/kingo-claude-claude.json") {
		t.Errorf("kpc after kpo: %d %s\n%s", r.code, r.err, r.out)
	}
	if got := l.run("", "projects").out; !strings.Contains(got, "keys: claude, course key · agents: Anthropic's") {
		t.Errorf("projects:\n%s", got)
	}

	// status and the start check the key with Anthropic
	delete(l.env, "KINGO_DRY_RUN")
	l.cwd = dir
	if got := l.run("", "status").out; !strings.Contains(got, "Claude's models through Anthropic, paid with your key") {
		t.Errorf("status:\n%s", got)
	}
	installed(t, l, "nono", "claude")
	os.Remove(l.places.KeysFile())
	l.run(workspaceKey+"\n", "keys", "add", "claude")
	if r = l.run("", "kpc", dir); r.code != 0 || !strings.Contains(r.err, "! kingo pod could not check your key: Anthropic wants the workspace of this key") {
		t.Errorf("kpc, a key without workspace: %d %s", r.code, r.err)
	}
}
