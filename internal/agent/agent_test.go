package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/sandbox"
)

// The agent can write in its own folder and in the project. A link it put
// where kingo makes folders and links does not lead kingo out.
func TestPrepareReplacesLinks(t *testing.T) {
	h, outside := t.TempDir(), t.TempDir()
	project := filepath.Join(h, "practice")
	cfg := filepath.Join(h, "agents", "claude", "abcdefghij")
	os.MkdirAll(filepath.Join(project, "ai-sessions"), 0o755)
	os.MkdirAll(cfg, 0o700)
	os.Symlink(outside, filepath.Join(cfg, "projects"))
	os.Symlink(outside, filepath.Join(project, "ai-sessions", "claude"))
	sessions := filepath.Join(project, "ai-sessions", "claude")
	p := Plan{
		Dir: project, ProfilesDir: filepath.Join(h, "state"),
		Dirs:    []string{cfg, sessions, filepath.Join(cfg, "projects")},
		Files:   map[string][]byte{filepath.Join(cfg, "kingo-settings.json"): []byte("{}\n")},
		Links:   map[string]string{filepath.Join(cfg, "projects", "abcdefghij"): sessions},
		Profile: sandbox.Spec{Name: "kingo-claude-x", Agent: "claude", ConfigDir: cfg},
	}
	if err := p.Prepare(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("kingo-pod made something outside: %v", left)
	}
	if target, err := os.Readlink(filepath.Join(cfg, "projects", "abcdefghij")); err != nil || target != sessions {
		t.Errorf("link %q %v", target, err)
	}
	if fi, err := os.Lstat(sessions); err != nil || !fi.IsDir() {
		t.Errorf("sessions: %v %v", fi, err)
	}
	// a link anywhere else: refused
	p.Links = map[string]string{filepath.Join(h, "elsewhere"): sessions}
	if err := p.Prepare(); err == nil {
		t.Error("a link outside the project and the agent's folder: no error")
	}
}

// An Anthropic key reaches Claude Code only; a kind kingo cannot route
// reaches no agent.
func TestBuildRefusesKeyKinds(t *testing.T) {
	e := Env{ServerPort: 4096}
	for _, r := range []Request{
		{Agent: "opencode", KeyID: "claude", KeyKind: "anthropic", ID: "abcdefghij"},
		{Agent: "claude", KeyID: "naver", KeyKind: "naver", ID: "abcdefghij"},
	} {
		if _, err := Build(r, e); err == nil {
			t.Errorf("%+v: no error", r)
		}
	}
}

// The apps' MCP servers reach both agents by the name of the variable that
// holds the token, never by the token (plan of step 6, part 6f).
func TestMCPOfTheApps(t *testing.T) {
	h := t.TempDir()
	e := Env{ServerPort: 4096, Places: places.Places{Home: h, Share: filepath.Join(h, "share"), Cache: filepath.Join(h, "cache"), State: filepath.Join(h, "state")},
		Apps: &Apps{Env: map[string]string{"JUPYTER_TOKEN": "secret-token"}, Ports: []int{10916},
			MCP: map[string]MCP{"jupyter": {URL: "http://127.0.0.1:10916/mcp", TokenVar: "JUPYTER_TOKEN"}}}}
	for _, agent := range []string{"claude", "opencode"} {
		p, err := Build(Request{Agent: agent, KeyID: "openrouter", KeyKind: "openrouter", ID: "abcdefghij", Dir: filepath.Join(h, "practice")}, e)
		if err != nil {
			t.Fatal(err)
		}
		var file string
		for path, data := range p.Files {
			if strings.HasSuffix(path, "kingo-mcp.json") || strings.HasSuffix(path, "opencode.json") {
				file = string(data)
			}
		}
		want := map[string]string{"claude": `"Authorization": "Bearer ${JUPYTER_TOKEN}"`, "opencode": `"Authorization": "Bearer {env:JUPYTER_TOKEN}"`}[agent]
		if !strings.Contains(file, want) || !strings.Contains(file, "http://127.0.0.1:10916/mcp") || strings.Contains(file, "secret-token") {
			t.Errorf("%s: %s", agent, file)
		}
		if agent == "claude" && !slices.Contains(p.Argv, "--mcp-config") {
			t.Errorf("claude: %v", p.Argv)
		}
		if agent == "opencode" && !strings.Contains(file, `"oauth": false`) {
			t.Errorf("opencode: %s", file)
		}
	}
	// no app with MCP: no file, no flag
	e.Apps.MCP = nil
	p, err := Build(Request{Agent: "claude", KeyID: "openrouter", KeyKind: "openrouter", ID: "abcdefghij", Dir: filepath.Join(h, "practice")}, e)
	if err != nil || slices.Contains(p.Argv, "--mcp-config") {
		t.Errorf("without MCP: %v %v", err, p.Argv)
	}
}
