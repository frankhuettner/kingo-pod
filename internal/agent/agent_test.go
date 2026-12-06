package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/sandbox"
	"github.com/frankhuettner/kingo-pod/v2/internal/tools"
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
	gpt := keys.Model{ID: "openai/gpt-oss-20b", Context: 131072}
	for _, r := range []Request{
		{Agent: "opencode", KeyID: "claude", KeyKind: "anthropic", ID: "abcdefghij"},
		{Agent: "claude", KeyID: "naver", KeyKind: "naver", ID: "abcdefghij"},
		// a model of OpenRouter only with an OpenRouter key, and only one
		// whose ID goes into JSON and the environment as it is (part 7q)
		{Agent: "claude", KeyID: "claude", KeyKind: "anthropic", ID: "abcdefghij", Model: gpt},
		{Agent: "claude", Login: true, ID: "abcdefghij", Model: gpt},
		{Agent: "claude", KeyID: "or", KeyKind: "openrouter", ID: "abcdefghij", Model: keys.Model{ID: "openai/gpt\"oss", Context: 131072}},
		{Agent: "opencode", KeyID: "or", KeyKind: "openrouter", ID: "abcdefghij", Model: keys.Model{ID: "{env:HOME}/x", Context: 131072}},
		{Agent: "claude", KeyID: "or", KeyKind: "openrouter", ID: "abcdefghij", Model: keys.Model{ID: "openai/gpt-oss-20b", Context: 8192}},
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

// A project with a browser: both agents start browser-mcp themselves, as a
// server of their own inside the sandbox; its tools go without asking, the
// one that runs code asks; the start note names the dev server's port.
// Without Env.BrowserMCP nothing of it; an app's MCP server by the
// browser's name is refused (part 7c).
func TestTheProjectsBrowser(t *testing.T) {
	h := t.TempDir()
	server := tools.MCPCommand(filepath.Join(h, "programs", "tools", "abc"))
	e := Env{ServerPort: 4096, DevPort: 5173, BrowserMCP: server, Places: places.Places{Home: h, Share: filepath.Join(h, "share"), Cache: filepath.Join(h, "cache"), State: filepath.Join(h, "state")}}
	build := func(agent string, yolo bool, e Env) (mcp, settings string, p Plan) {
		t.Helper()
		p, err := Build(Request{Agent: agent, KeyID: "openrouter", KeyKind: "openrouter", ID: "abcdefghij", Dir: filepath.Join(h, "practice"), Yolo: yolo}, e)
		if err != nil {
			t.Fatal(err)
		}
		for path, data := range p.Files {
			if strings.HasSuffix(path, "kingo-mcp.json") || strings.HasSuffix(path, "opencode.json") {
				mcp = string(data)
			}
			if strings.HasSuffix(path, "kingo-settings.json") || strings.HasSuffix(path, "opencode.json") {
				settings = string(data)
			}
		}
		return mcp, settings, p
	}
	noteOf := func(p Plan) string {
		all := strings.Join(p.Argv, " ")
		for _, data := range p.Files {
			all += string(data)
		}
		return all
	}

	mcp, settings, p := build("claude", false, e)
	if !strings.Contains(mcp, `"type": "stdio"`) || !strings.Contains(mcp, `"command": "`+server+`"`) || !slices.Contains(p.Argv, "--mcp-config") {
		t.Errorf("claude, the server: %s %v", mcp, p.Argv)
	}
	if !strings.Contains(settings, `"mcp__browser"`) || !strings.Contains(settings, `"mcp__browser__browser_run_code_unsafe"`) {
		t.Errorf("claude, the rules: %s", settings)
	}
	if note := noteOf(p); !strings.Contains(note, "This project gives you a browser") || !strings.Contains(note, "port 5173 (http://localhost:5173/)") ||
		strings.Contains(note, "$KINGO_DEV_PORT") || strings.Contains(note, "With the open laptop") {
		t.Errorf("claude, the start note: %v", p.Argv)
	}

	mcp, _, p = build("opencode", false, e)
	if !strings.Contains(mcp, `"type": "local"`) || !strings.Contains(mcp, server) || !strings.Contains(mcp, `"codemode": false`) ||
		!strings.Contains(mcp, `"action": "browser_browser_run_code_unsafe"`) || !strings.Contains(noteOf(p), "This project gives you a browser") {
		t.Errorf("opencode: %s", mcp)
	}

	// with y: the note says that this laptop's pages open
	if _, _, p := build("claude", true, e); !strings.Contains(noteOf(p), "With the open laptop, its pages of this laptop open too") {
		t.Errorf("claude y: %v", p.Argv)
	}

	// no browser this start: none of it, and Claude Code's file of servers empty
	e2 := e
	e2.BrowserMCP = ""
	for _, agent := range []string{"claude", "opencode"} {
		mcp, settings, p := build(agent, false, e2)
		if strings.Contains(mcp+settings, "browser-mcp") || strings.Contains(settings, "mcp__browser") || strings.Contains(mcp, "browser_browser") ||
			strings.Contains(noteOf(p), "gives you a browser") {
			t.Errorf("%s without the browser: %s %s", agent, mcp, settings)
		}
		if agent == "claude" && (slices.Contains(p.Argv, "--mcp-config") || !strings.Contains(mcp, `"mcpServers": {}`)) {
			t.Errorf("claude without servers: %v %s", p.Argv, mcp)
		}
	}

	// an app's MCP server named as the browser: refused, not merged
	e3 := e
	e3.Apps = &Apps{MCP: map[string]MCP{tools.MCPServer: {URL: "http://127.0.0.1:1/mcp", TokenVar: "T"}}}
	if _, err := Build(Request{Agent: "claude", KeyID: "openrouter", KeyKind: "openrouter", ID: "abcdefghij", Dir: filepath.Join(h, "practice")}, e3); err == nil {
		t.Error("an app's MCP server by the browser's name: no error")
	}
}
