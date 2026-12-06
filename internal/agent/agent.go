// Package agent builds how kingo starts a coding agent inside nono: the
// command line, the environment, the agent's settings and the sandbox
// profile. It starts nothing itself; the command line runs it.
//
// What it keeps from kingo 1.4 (cmd_claude): the variables that turn off
// traffic the student did not ask for, --permission-mode default (Claude
// Code 2.1.283 and newer start in auto mode, where GLM refused the
// homework's flow), a config folder of kingo's own (the student's ~/.claude
// stays untouched), GLM through OpenRouter, and the sandbox around it all.
package agent

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/sandbox"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/tools"
)

// Model is kingo-pod's model, through OpenRouter (Entscheidungen, 2 Nov
// 2026: GLM 5.3 Flash; it passes the zero-data-retention rule). A course
// may name another for its key, a student for a key of their own
// (Request.Model).
const Model = "z-ai/glm-5.3-flash"

// ModelName is the model as students read it (kingo status).
const ModelName = "GLM 5.3 Flash"

// MaxContext is the most tokens a session holds before the agent compacts
// it, whatever the model holds: as with GLM, which holds more (kingo 1.4:
// "makes Claude Code compact a long session at 200k").
const MaxContext = 200_000

// Request is what the student asked for: kc, kcy, kcl, kcyl, ko, koy.
type Request struct {
	Agent string   // "claude" or "opencode"
	Yolo  bool     // y: no questions before commands
	Login bool     // l: the student's own subscription (Claude Code only)
	Dir   string   // the project folder, already checked
	Args  []string // passed on to the agent
	KeyID string   // the key for the model (not with Login)
	// KeyKind is the kind of that key: "openrouter" (the course's model,
	// or the key's: Model) or "anthropic" (Claude's models, through
	// Anthropic's API; Claude Code only). "" is openrouter.
	KeyKind string
	// Model is the OpenRouter model of the key (part 7q), with how many
	// tokens it holds; the zero Model for kingo-pod's own (Model).
	Model keys.Model
	ID    string // the project's ID: it names the agent's own folders
	// Read and Write are more folders for this start, checked, full paths:
	// the project's (kingo projects, then Folders) and those of kc --read
	// and --write. nono opens them; the agent learns of them at its start.
	Read, Write []string
}

// startNote tells the agent at its start what holds for this start only:
// its more folders, not in AGENTS.md, which lies in git and would show paths
// of the home folder (plan of step 3, part 3g), the open laptop, and the
// project's browser.
func (r Request) startNote(e Env) string {
	var b strings.Builder
	if len(r.Read)+len(r.Write) > 0 {
		b.WriteString("Besides your project, kingo-pod gave you more folders for this start.")
		if len(r.Read) > 0 {
			b.WriteString(" To read only: " + strings.Join(r.Read, ", ") + ".")
		}
		if len(r.Write) > 0 {
			b.WriteString(" To read and change: " + strings.Join(r.Write, ", ") + ". kingo-pod keeps no copy of what you change there: its commits and undo reach only your project.")
		}
		b.WriteString(" The sandbox opens no other folder; a new start with kpc --read <folder> or --write <folder> does.")
	}
	if r.Yolo {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(openNote)
	}
	if e.BrowserMCP != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(tools.BrowserNote(e.DevPort))
		if r.Yolo {
			b.WriteString(" With the open laptop, its pages of this laptop open too, by http and WebSocket, as in clickthrough.")
		}
	}
	return b.String()
}

// listenPlugin is OpenCode's side of kingo listen-check; KINGO is kingo's
// path, as JSON.
const listenPlugin = `// kingo-pod writes this file at each start: no server on every network card, where the whole Wi-Fi reaches it.
// The check is kingo-pod's own (kingo-pod listen-check), as for Claude Code's hook.
import { spawnSync } from "node:child_process"

export default {
  id: "kingo-pod.listen",
  async setup(ctx) {
    await ctx.tool.hook("execute.before", (event) => {
      const command = typeof event.input?.command === "string" ? event.input.command : ""
      if (!command) return
      const r = spawnSync(KINGO, ["listen-check"], { input: JSON.stringify({ command }), encoding: "utf8" })
      if (r.status === 2) throw new Error(String(r.stderr).trim())
    })
  },
}
`

// openNote: the student started the agent without questions, and kingo
// opened this laptop to it (Frank, 2 Dec 2026).
const openNote = "The student started you without questions, and this laptop is open to you for this start: you may start servers on any port (a frontend and its backend), reach every port here with curl, and test your pages with Playwright scripts through clickthrough, whose browser opens pages on this laptop too, by http and WebSocket, without --dev; a page of the internet gets https only there and cannot reach this laptop. Start every server on 127.0.0.1, never on all network cards (0.0.0.0), where everyone in the same Wi-Fi reaches it: python3 -m http.server --bind 127.0.0.1, vite --host 127.0.0.1, uvicorn --host 127.0.0.1. Other programs of the student may run here as well: leave alone what is not part of this project."

// anthropic reports whether the agent reaches Claude's models with an
// Anthropic key.
func (r Request) anthropic() bool { return !r.Login && r.KeyKind == "anthropic" }

// model is the OpenRouter model the agent takes.
func (r Request) model() string { return cmp.Or(r.Model.ID, Model) }

// compactAt is how many tokens a session may hold before the agent
// compacts it: what the model holds, MaxContext at most.
func (r Request) compactAt() int { return min(cmp.Or(r.Model.Context, MaxContext), MaxContext) }

// Env is the laptop.
type Env struct {
	Places   places.Places
	GOOS     string
	Kingo    string // the kingo program: nono runs it for the key; on Linux it locks the Unix sockets
	Nono     string // the fixed copy of nono
	Program  string // the fixed copy of the agent
	NonoList bool   // show nono's list after a session that failed
	Upstream string // the model's address; "" means OpenRouter
	// UpstreamCA: a test's CA for Upstream (a file), "" for the system's
	UpstreamCA string
	Parent     []string // the environment kingo was started with
	WSL        bool
	// ServerPort is the free port for OpenCode's server (sandbox.Server).
	ServerPort int
	// Tools is the folder of look and clickthrough (internal/tools), ""
	// for none; ToolsRead the fixed copies they use, which the sandbox
	// reads; DevPort the port of the student's dev server; AppPorts the
	// ports where apps answer, which clickthrough --dev refuses.
	Tools     string
	ToolsRead []string
	DevPort   int
	AppPorts  []int
	// BrowserMCP is browser-mcp (tools.MCPCommand) when the project's
	// agents have a browser and its programs are there this start, "" for
	// none: the agent starts it as an MCP server of its own, inside the
	// sandbox (part 7c).
	BrowserMCP string
	// Apps: how the agent reaches the course's apps; nil for none.
	Apps *Apps
	// KeyCache is how long nono keeps the key it got from kp keys get, in
	// seconds; 0: nono's 15 minutes. Only the CI sets it (part 7d).
	KeyCache int
}

// Apps is the way to the course's apps (plan of step 4, part 4c): each on
// its port, n8n and Langflow with the agent's keys in N8N_API_KEY and
// LANGFLOW_API_KEY, PostgreSQL as the role agent with its password in
// PGPASSWORD. The keys work only on this laptop: the apps answer only on
// 127.0.0.1. Not through nono's proxy, which would hold the keys: a route
// to this laptop opens every service here to the agent (Frank, 1 Dec:
// option B; docs/sandbox.md).
type Apps struct {
	// Env are the variables that lead to the apps: PGHOST and PGPASSWORD
	// (the role agent's), N8N_BASE_URL and N8N_API_KEY (the agent's key,
	// with fewer scopes than kingo's), …
	Env map[string]string
	// Ports are the apps' ports on the laptop that the sandbox opens.
	Ports []int
	// MCP are the apps' MCP servers, by name: jupyter-mcp in Jupyter (plan
	// of step 6, part 6f).
	MCP map[string]MCP
}

// MCP is an MCP server of an app: its address, and the variable of Env
// whose token goes as Bearer. The agents' settings name the variable,
// never the token.
type MCP struct{ URL, TokenVar string }

// Plan is everything kingo does to start the agent.
type Plan struct {
	Dir         string
	Argv        []string // argv[0] is nono
	Env         []string // the whole environment for nono
	Set         []string // the variables kingo sets, for the dry run
	Profile     sandbox.Spec
	ProfilesDir string
	Files       map[string][]byte // written before the start
	Links       map[string]string // link → target, made before the start if missing
	Dirs        []string          // made before the start: nono grants only folders that exist
}

// claudeCacheName is the name Claude Code gives a folder under its cache
// (~/Library/Caches/claude-cli-nodejs/<name>, the MCP logs): every character
// but a letter or a digit becomes "-"; over 200 it adds a hash kingo cannot
// compute, and then kingo grants nothing (Claude Code 2.1.322, function D).
func claudeCacheName(dir string) string {
	out := make([]byte, 0, len(dir))
	for _, r := range dir {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			out = append(out, byte(r))
		} else {
			out = append(out, '-')
			if r >= 0x10000 {
				out = append(out, '-') // two UTF-16 units, two dashes
			}
		}
	}
	if len(out) > 200 {
		return ""
	}
	return string(out)
}

// Build works out the plan.
func Build(r Request, e Env) (Plan, error) {
	if e.Apps != nil && e.BrowserMCP != "" {
		if _, clash := e.Apps.MCP[tools.MCPServer]; clash {
			return Plan{}, fmt.Errorf("an app's MCP server is named %q, as the project's browser is", tools.MCPServer)
		}
	}
	switch {
	case r.Agent != "claude" && r.Agent != "opencode":
		return Plan{}, fmt.Errorf("kingo-pod knows no agent %q", r.Agent)
	case r.Login && r.Agent != "claude":
		return Plan{}, errors.New("OpenCode with your own login comes in a later version of kingo-pod. Start OpenCode without l for now")
	case !r.Login && r.KeyID == "":
		return Plan{}, errors.New("kingo-pod has no key for the model")
	case r.KeyKind != "" && r.KeyKind != "openrouter" && r.KeyKind != "anthropic":
		return Plan{}, fmt.Errorf("kingo-pod cannot give the agents a key of the kind %q", r.KeyKind)
	case r.anthropic() && r.Agent != "claude":
		return Plan{}, errors.New("OpenCode takes only an OpenRouter key. kingo-pod cannot give it an Anthropic key yet")
	case r.Model.ID != "" && (r.Login || r.anthropic()):
		return Plan{}, errors.New("only an OpenRouter key takes a model of OpenRouter")
	case r.Agent == "opencode" && e.ServerPort == 0:
		return Plan{}, errors.New("kingo-pod has no port for OpenCode's server")
	case !project.ValidID(r.ID):
		return Plan{}, errors.New("the project has no valid ID")
	}
	if r.Model.ID != "" {
		if err := r.Model.Check(); err != nil {
			return Plan{}, err
		}
	}
	// Each project has its own folders for the agent: its config, its temp
	// files, its caches; the sandbox grants only those. Before (and in kingo
	// 1.4) all projects shared one config folder, so an agent in one project
	// could read the conversations of every other one, a GLM session those of
	// a session with confidential data (Frank, 30 Nov 2026: "mach kingo 2
	// sauber"). They are named after the project's ID, so a moved folder
	// keeps them (docs/sandbox.md).
	key := r.ID
	kind := r.Agent
	if r.Login {
		// Apart from the OpenRouter way: kingo 1.4 deleted a login found
		// there, and here the login is wanted.
		kind = "claude-login"
	}
	// Settings and login in kingo's data folder; temp files and caches in
	// kingo's cache folder, the usual place for what may be deleted (Frank,
	// 30 Nov: "1. A"). One folder each per project. The conversations live
	// in the project (ai-sessions/), so they stay when kingo's folders go.
	f := folders{
		cfg:   filepath.Join(e.Places.Share, "agents", kind, key),
		cache: filepath.Join(e.Places.Cache, "agents", kind, key),
	}
	f.tmp = filepath.Join(f.cache, "tmp")
	// The profile in kingo's own state, one per project: two projects started
	// at once do not overwrite each other's, and the agent cannot change it.
	p := Plan{
		Dir: r.Dir, ProfilesDir: filepath.Join(e.Places.State, "sandbox", key),
		Files: map[string][]byte{}, Links: map[string]string{}, Dirs: []string{f.cfg, f.tmp},
	}
	set := map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "NONO_NO_SAVE_PROMPT": "1", "TMPDIR": f.tmp}
	inside := map[string]string{}
	var agentArgv []string
	var err error
	if r.Agent == "claude" {
		agentArgv, err = claude(r, e, f, &p, set, inside)
	} else {
		agentArgv, err = opencode(r, e, f, &p, set, inside)
	}
	if err != nil {
		return Plan{}, err
	}
	p.Profile.ConfigDir = f.cfg
	p.Profile.Readable = append(p.Profile.Readable, filepath.Dir(e.Program))
	// the more folders of this start (Request.Read, Write): nono opens them
	p.Profile.Readable = append(p.Profile.Readable, r.Read...)
	p.Profile.Writable = append(p.Profile.Writable, r.Write...)
	if e.Tools != "" {
		// look and clickthrough on the PATH, before the student's own; no
		// empty part at its end, which a shell takes for this folder
		set["PATH"] = filepath.Join(e.Tools, "bin")
		if parent := shell.Getenv(e.Parent, "PATH"); parent != "" {
			set["PATH"] += string(os.PathListSeparator) + parent
		}
		set["KINGO_DEV_PORT"] = strconv.Itoa(e.DevPort)
		set["KINGO_APP_PORTS"] = strings.Trim(fmt.Sprint(e.AppPorts), "[]")
		p.Profile.Readable = append(p.Profile.Readable, e.Tools)
		p.Profile.Readable = append(p.Profile.Readable, e.ToolsRead...)
		// the fonts the student installed: the system knows them by name,
		// and a page that names one shows a box for every letter when the
		// browser cannot read its file (kingo 1.4)
		for _, fonts := range fontDirs(e) {
			if isDir(fonts) {
				p.Profile.Readable = append(p.Profile.Readable, fonts)
			}
		}
		// Chrome registers a Mach service for its helper programs, named
		// org.chromium.Chromium.MachPortRendezvousServer.<its process
		// number>; nono's sandbox allows no mach-register, and Chrome then
		// stops at its start. This allows names with exactly this
		// beginning. It gives no file and no network. What it leaves open: a
		// program in the sandbox could take such a name before a Chromium
		// outside the sandbox with that process number asks for it, and that
		// Chromium would then not start (kingo 1.4, nono-profile-core.json).
		p.Profile.MachRegister = []string{"org.chromium.Chromium.MachPortRendezvousServer."}
		p.Profile.Ports = append(p.Profile.Ports, e.DevPort)
		// the student's (single: Chrome as one program)
		p.Profile.Vars = append(p.Profile.Vars, "KINGO_BROWSER_MODE")
	}
	if r.Yolo {
		// the open laptop: every port here, and look and clickthrough
		// without their locks (setup.js reads KINGO_OPEN_LAPTOP)
		p.Profile.OpenLaptop = true
		set["KINGO_OPEN_LAPTOP"] = "1"
	}
	if a := e.Apps; a != nil {
		maps.Copy(set, a.Env)
		p.Profile.Ports = append(p.Profile.Ports, a.Ports...)
	}
	// every variable kingo sets reaches the agent, but nono's own
	p.Profile.Vars = append(p.Profile.Vars, slices.DeleteFunc(slices.Sorted(maps.Keys(set)), func(k string) bool { return k == "NONO_NO_SAVE_PROMPT" })...)
	if !r.Login {
		p.Profile.Way = sandbox.OpenRouter
		p.Profile.KeyCommand = []string{e.Kingo, "keys", "get", r.KeyID}
		p.Profile.KeyCache = e.KeyCache
	}
	if e.GOOS == "darwin" {
		// /tmp is readable for every program on a Mac (nono's group
		// system_read_macos); there Claude Code keeps the temp files of the
		// student's own sessions, outside kingo: /tmp/claude-<uid>. Under
		// Linux nono opens /tmp for writing only, and a deny inside a grant
		// would stop nono from starting (nono profile guide).
		p.Profile.Deny = []string{"/private/tmp/claude-*", "/tmp/claude-*"}
	}

	// The profile by its path: nono looks for a name under
	// $XDG_CONFIG_HOME/nono/profiles, and a student may have set that variable.
	argv := []string{e.Nono, "-s", "run", "--profile", p.ProfilePath(), "--allow-cwd"}
	// kingo runs inside the sandbox too: on Linux for the seccomp lock
	// (sandbox.ExecLocked), for OpenCode to start its server (OpenCodeServer),
	// and for both agents to check a command (listen-check)
	server := r.Agent == "opencode"
	port := strconv.Itoa(e.ServerPort)
	inner := e.GOOS == "linux" || server
	argv = append(argv, "--read-file", e.Kingo)
	if server {
		argv = append(argv, "--open-port", port) // that one port, nothing more
	}
	if !e.NonoList {
		argv = append(argv, "--no-diagnostics")
	}
	argv = append(argv, "--")
	if len(inside) > 0 {
		// set inside the sandbox only: nono must not see them
		argv = append(argv, "/usr/bin/env")
		for _, k := range slices.Sorted(maps.Keys(inside)) {
			argv = append(argv, k+"="+inside[k])
		}
	}
	if inner {
		argv = append(argv, e.Kingo, "sandbox-exec")
		if server {
			argv = append(argv, "--opencode-server", port)
		}
		argv = append(argv, "--")
	}
	p.Argv = append(append(argv, e.Program), agentArgv...)

	p.Set = slices.Concat(slices.Collect(maps.Keys(set)), slices.Collect(maps.Keys(inside)))
	slices.Sort(p.Set)
	p.Env = environment(e, set)
	return p, nil
}

// fontDirs are where the student's own fonts are.
func fontDirs(e Env) []string {
	if e.GOOS == "darwin" {
		return []string{filepath.Join(e.Places.Home, "Library", "Fonts")}
	}
	return []string{filepath.Join(e.Places.Home, ".local", "share", "fonts"), filepath.Join(e.Places.Home, ".fonts")}
}

// folders are the agent's own folders for one project; the sandbox grants
// only those (Build).
type folders struct {
	cfg   string // settings and login: <data>/agents/<kind>/<project>
	cache string // temp files and caches: <cache>/agents/<kind>/<project>
	tmp   string // TMPDIR, inside cache
}

// LoginDir holds the login of kcl, one for all projects.
func LoginDir(p places.Places) string {
	return filepath.Join(p.Share, "agents", "claude-login", "shared")
}

func claude(r Request, e Env, f folders, p *Plan, set, inside map[string]string) ([]string, error) {
	name := "kingo-claude-" + r.KeyID
	var shared []string
	if r.Login {
		// Only the login is shared by the projects (nono's stand-in; the
		// real tokens stay with nono).
		name = "kingo-claude-login"
		login := LoginDir(e.Places)
		p.Links[filepath.Join(f.cfg, ".credentials.json")] = filepath.Join(login, ".credentials.json")
		shared = append(shared, login)
	}
	set["CLAUDE_CONFIG_DIR"] = f.cfg
	set["CLAUDE_CODE_TMPDIR"] = f.tmp
	set["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "1"
	set["DISABLE_TELEMETRY"] = "1"
	set["DISABLE_ERROR_REPORTING"] = "1"
	set["CLAUDE_CODE_DISABLE_ARTIFACT"] = "1"
	set["DISABLE_UPDATES"] = "1" // a fixed copy; "DISABLE_AUTOUPDATER alone isn't enough" (setup docs)
	// Claude Code 2.1.234 and newer, only with CLAUDE_CONFIG_DIR: the
	// sessions go to <config>/projects/<name>/ (sessions docs, "Name the
	// project directory yourself"). That folder is a link into the project:
	// the conversations stay with it (Frank, 30 Nov: "ok"). kingo makes it
	// again at each start, as the folder may have moved.
	sessions := filepath.Join(r.Dir, "ai-sessions", "claude")
	set["CLAUDE_CODE_PROJECT_DIR_NAME"] = r.ID
	p.Links[filepath.Join(f.cfg, "projects", r.ID)] = sessions
	p.Dirs = append(p.Dirs, sessions, filepath.Join(f.cfg, "projects"))
	if !r.Login && !r.anthropic() {
		// Where Claude Code compacts a session (compactAt): it takes this
		// only for a model it does not know, such as GLM.
		n := strconv.Itoa(r.compactAt())
		set["CLAUDE_CODE_MAX_CONTEXT_TOKENS"] = n
		if r.Model.ID != "" {
			// and this for one it knows, such as anthropic/claude-sonnet-5.5
			// through OpenRouter (code.claude.com/docs, model configuration,
			// "Context window behind an LLM gateway"), from 100000 to
			// 1000000 (kingo 1.4, claude_key_window): a chosen model holds
			// keys.MinContext, 100000. Only for a model the student or the
			// course chose: kingo-pod's own keeps what it had.
			set["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] = n
		}
	}

	settings := map[string]any{
		"env":                   claudeEnv(r),
		"enableArtifact":        false,
		"disableRemoteControl":  true,
		"skipWebFetchPreflight": true,
		// The default 30 days would delete sessions in the project too; the
		// docs suggest "a large value such as 3650".
		"cleanupPeriodDays": 3650,
		// The list of skills gets 1% of the context (in characters, x4),
		// and Claude Code's own skills keep their descriptions first. In
		// the CI they filled it, and the project's skills came with their
		// names only (2.1.326; its log says "raise
		// skillListingBudgetFraction in settings"). It is a limit: only
		// the descriptions there are go to the model.
		"skillListingBudgetFraction": 0.03,
		"permissions":                claudePermissions(r, e),
		"sandbox":                    map[string]any{"enabled": false}, // nono is the sandbox
		// no server on every network card: kingo checks each command first
		// and refuses one with exit code 2, which "Blocks the tool call"
		// (Claude Code Docs, Hooks; Frank, 2 Dec 2026)
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{
			"matcher": "Bash",
			"hooks":   []any{map[string]string{"type": "command", "command": quote(e.Kingo) + " listen-check"}},
		}}},
	}
	if mem := filepath.Join(r.Dir, "ai-memory"); isDir(mem) {
		settings["autoMemoryDirectory"] = mem
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	settingsFile := filepath.Join(f.cfg, "kingo-settings.json")
	p.Files[settingsFile] = append(data, '\n')

	// Locks and the updater's staging: no conversations in them.
	writable := append(append(shared, f.cache),
		filepath.Join(e.Places.Home, ".local", "state", "claude", "locks"),
		filepath.Join(e.Places.Home, ".cache", "claude"),
	)
	switch e.GOOS {
	case "darwin":
		// Claude Code keeps the MCP logs per folder under its cache; the
		// sandbox grants this project's, not the others'.
		if n := claudeCacheName(r.Dir); n != "" {
			writable = append(writable, filepath.Join(e.Places.Home, "Library", "Caches", "claude-cli-nodejs", n))
		}
	case "linux":
		// Under Linux that cache follows XDG_CACHE_HOME: into the project's
		// own folder. Inside the sandbox only, as for OpenCode.
		inside["XDG_CACHE_HOME"] = f.cache
	}
	p.Dirs = append(p.Dirs, writable...)
	// Anthropic's API takes its keys as Bearer too, where nono puts the
	// key Claude Code holds a stand-in for (platform.claude.com/docs, API
	// overview, "Authentication": x-api-key is the "Legacy fallback"). So
	// the route is OpenRouter's, to another address (kingo 1.4).
	up := "https://openrouter.ai/api"
	if r.anthropic() {
		up = "https://api.anthropic.com"
	}
	p.Profile = sandbox.Spec{
		Name: name, Agent: "claude", Way: sandbox.Login, Writable: writable,
		Upstream: upstream(e, up), UpstreamCA: e.UpstreamCA,
	}

	argv := []string{"--settings", settingsFile}
	servers := map[string]any{}
	if e.Apps != nil {
		// the apps' MCP servers; Claude Code fills ${VAR} in a file of
		// --mcp-config from its environment (Claude Code Docs, MCP,
		// "Environment variable expansion")
		for name, m := range e.Apps.MCP {
			servers[name] = map[string]any{"type": "http", "url": m.URL, "headers": map[string]string{"Authorization": "Bearer ${" + m.TokenVar + "}"}}
		}
	}
	if e.BrowserMCP != "" {
		// the project's browser: a server of Claude Code's own (stdio), so
		// it runs inside the sandbox, with Claude Code's environment
		servers[tools.MCPServer] = map[string]any{"type": "stdio", "command": e.BrowserMCP, "args": []string{}}
	}
	// written at every start, also empty: a start before may have left a
	// server there (the browser a project had)
	data, err = json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
	if err != nil {
		return nil, err
	}
	mcpFile := filepath.Join(f.cfg, "kingo-mcp.json")
	p.Files[mcpFile] = append(data, '\n')
	if len(servers) > 0 {
		argv = append(argv, "--mcp-config", mcpFile)
	}
	switch {
	case r.Yolo:
		argv = append(argv, "--dangerously-skip-permissions")
	case !slices.ContainsFunc(r.Args, func(a string) bool { return strings.HasPrefix(a, "--permission-mode") }):
		argv = append(argv, "--permission-mode", "default")
	}
	// The more folders: Claude Code reads and edits there without asking
	// ("--add-dir": "Add additional working directories for Claude to read
	// and edit files", CLI reference). One word each, as --add-dir takes
	// several and would take a prompt after it too (kingo 1.4).
	for _, d := range slices.Concat(r.Read, r.Write) {
		argv = append(argv, "--add-dir="+d)
	}
	if note := r.startNote(e); note != "" && !slices.ContainsFunc(r.Args, func(a string) bool { return strings.Contains(a, "system-prompt") }) {
		argv = append(argv, "--append-system-prompt", note)
	}
	return append(argv, r.Args...), nil
}

// claudePermissions are Claude Code's rules: no secrets to read, no edits
// in the folders it only reads, and with the project's browser its tools
// without asking (Frank, 6 Dec 2026: "seine Werkzeuge dann ohne
// Rückfrage"; they read and write only in look/browser/ and open no file,
// browser-mcp), but the one that runs code the agent writes, which asks as
// a command does. "mcp__browser" is every tool of that server, and ask wins
// over allow (Claude Code Docs, Permissions).
func claudePermissions(r Request, e Env) map[string]any {
	perms := map[string]any{"deny": append([]string{
		"Read(**/.env)", "Read(**/.env.*)", "Read(~/.ssh/**)", "Read(~/.aws/**)",
	}, readOnly(r.Read)...)}
	if e.BrowserMCP != "" {
		perms["allow"] = []string{"mcp__" + tools.MCPServer}
		perms["ask"] = []string{"mcp__" + tools.MCPServer + "__" + tools.RunCode}
	}
	return perms
}

// readOnly are Claude Code's rules that keep it from changing the folders
// it only reads: nono refuses it anyway, but so Claude Code does not try
// (permissions: "//" starts a path from the root, as in Read(//etc/secrets/**)).
func readOnly(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		out = append(out, "Edit(/"+d+"/**)")
	}
	return out
}

// claudeEnv are the model settings: the key's model through OpenRouter
// (GLM, unless the key or the course chose another); with a login the
// models of the subscription, with an Anthropic key those of the API
// (empty values: Claude Code's defaults, which /model changes).
func claudeEnv(r Request) map[string]string {
	model := r.model()
	if r.Login || r.anthropic() {
		model = ""
	}
	env := map[string]string{
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"DISABLE_TELEMETRY":                        "1",
		"DISABLE_ERROR_REPORTING":                  "1",
		"DISABLE_FEEDBACK_COMMAND":                 "1",
		"CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":      "1",
	}
	for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"} {
		env[k] = model
	}
	if !r.Login {
		// Claude Code sends ANTHROPIC_API_KEY as x-api-key, and asks before
		// it takes one; nono's stand-in is in ANTHROPIC_AUTH_TOKEN, which it
		// takes at once (code.claude.com/docs, LLM gateway, "Conflicts with
		// an existing login")
		env["ANTHROPIC_API_KEY"] = ""
	}
	return env
}

// openRouter is OpenCode's provider openrouter: nono's proxy for the route
// "openrouter" (OPENROUTER_BASE_URL; OpenCode reads {env:…} in its config,
// docs, "config"). A model the key or the course chose is named there too,
// with where to compact (compactAt): OpenCode then knows it even if its own
// list of models does not (2.4.3, schema/src/config/provider.ts: models,
// limit.context; config/plugin/provider.ts: "They can recreate or
// re-enable a model").
func openRouter(r Request) map[string]any {
	provider := map[string]any{"settings": map[string]any{"baseURL": "{env:OPENROUTER_BASE_URL}"}}
	if r.Model.ID != "" {
		provider["models"] = map[string]any{r.Model.ID: map[string]any{"limit": map[string]any{"context": r.compactAt()}}}
	}
	return provider
}

func opencode(r Request, e Env, f folders, p *Plan, set, inside map[string]string) ([]string, error) {
	// OpenCode keeps its data where XDG says; kingo gives it folders of its
	// own, so a student's own OpenCode stays apart, as ~/.claude does. Only
	// inside the sandbox: nono reads its profiles and keeps its state where
	// XDG says too (CI, 29 Nov: "nono: Profile not found").
	for _, x := range []struct{ v, d string }{
		{"XDG_CONFIG_HOME", "config"}, {"XDG_DATA_HOME", "data"}, {"XDG_STATE_HOME", "state"},
	} {
		inside[x.v] = filepath.Join(f.cfg, x.d)
		p.Dirs = append(p.Dirs, inside[x.v])
	}
	inside["XDG_CACHE_HOME"] = f.cache
	sessions := filepath.Join(r.Dir, "ai-sessions", "opencode")
	p.Dirs = append(p.Dirs, sessions)
	// The briefing and the notes of the last session: OpenCode reads the
	// @-lines of AGENTS.md as text (Skizze, Runde 9). Absolute files, as the
	// project's folder name may hold what a glob would read otherwise
	// (OpenCode 2.4.3, config/plugin/instruction.ts: "Keep literal
	// directories working").
	var instructions []string
	for _, b := range append(project.Briefing(r.Dir), project.NotesFile) {
		instructions = append(instructions, filepath.Join(r.Dir, filepath.FromSlash(b)))
	}
	// no server on every network card: kingo's plugin asks kingo before each
	// command, as Claude Code's hook does. OpenCode loads the .js files in
	// plugins/ of its config folder (OpenCode Docs, Plugins, "Discover"); a
	// plugin is an object with id and setup (Plugin.define returns it as it
	// is), and a hook that throws stops the tool (Migrate V1 plugins).
	plugins := filepath.Join(inside["XDG_CONFIG_HOME"], "opencode", "plugins")
	p.Dirs = append(p.Dirs, filepath.Dir(plugins), plugins)
	kingo, _ := json.Marshal(e.Kingo)
	p.Files[filepath.Join(plugins, "kingo-listen.js")] = []byte(strings.ReplaceAll(listenPlugin, "KINGO", string(kingo)))
	if note := r.startNote(e); note != "" {
		// OpenCode reads instructions from files: this one in its own folder
		file := filepath.Join(f.cfg, "kingo-start.md")
		p.Files[file] = []byte(note + "\n")
		instructions = append(instructions, file)
	}
	// OpenCode lets an agent reach a folder outside its project
	// (external_directory) without asking; kingo keeps its edit tool out
	// of the folders it only reads (OpenCode docs, Permissions,
	// "Directories"). The sandbox refuses it anyway.
	permissions := []any{map[string]string{"action": "shell", "resource": "*", "effect": "ask"}}
	for _, d := range r.Read {
		permissions = append(permissions, map[string]string{"action": "edit", "resource": d + "/*", "effect": "deny"})
	}
	if e.BrowserMCP != "" {
		// the browser's tools go without asking, as OpenCode's base allows
		// all; its tool that runs code asks, as a command does (OpenCode
		// 2.4.3, tool/mcp.ts: the action is the tool's name in OpenCode)
		permissions = append(permissions, map[string]string{"action": tools.MCPServer + "_" + tools.RunCode, "resource": "*", "effect": "ask"})
	}
	config := filepath.Join(f.cfg, "opencode.json")
	set["OPENCODE_CONFIG"] = config
	set["OPENCODE_DB"] = filepath.Join(sessions, "opencode.db")
	set["OPENCODE_DISABLE_CLAUDE_CODE_PROMPT"] = "1" // v2: skip every CLAUDE.md
	set["OPENCODE_DISABLE_AUTOUPDATE"] = "1"         // a fixed copy

	conf := map[string]any{
		"model":        "openrouter/" + r.model(),
		"update":       "disable",
		"instructions": instructions,
		// OpenCode looks for SKILL.md in each folder named here, down to six
		// levels, and follows links (2.4.3, config/plugin/skill-scan.ts):
		// both from-kingo/ and team/; the later one wins a name.
		"skills": []string{filepath.Join(r.Dir, "ai-skills")},
		// The titles of the sessions too: else OpenCode picks a model of
		// its own on OpenRouter (openai/gpt-6-luna-pro, 30 Nov 2026). v2
		// keeps v1's small_model as agents.title.model.
		"agents": map[string]any{"title": map[string]any{"model": "openrouter/" + r.model()}},
		// nono's proxy, and a model the key or the course chose
		"providers": map[string]any{"openrouter": openRouter(r)},
		// v2 rules: the last matching rule wins, and the base allows all.
		// koy keeps the rule and starts with --auto ("Auto-approve
		// permissions that are not explicitly denied", opencode --help).
		"permissions": permissions,
		// Only OpenRouter: without a config OpenCode uses its own free
		// models (opencode/big-pickle, OpenCode Zen), with no key at all
		// (30 Nov). v2 keeps v1's enabled_providers as these policies.
		"policies": []any{
			map[string]string{"action": "provider.use", "resource": "*", "effect": "deny"},
			map[string]string{"action": "provider.use", "resource": "openrouter", "effect": "allow"},
		},
	}
	servers := map[string]any{}
	if e.Apps != nil {
		// the apps' MCP servers (OpenCode 2.4.3, schema/src/mcp.ts:
		// RemoteConfig); no OAuth, the token is Jupyter's own
		for name, m := range e.Apps.MCP {
			servers[name] = map[string]any{"type": "remote", "url": m.URL, "oauth": false,
				"headers": map[string]string{"Authorization": "Bearer {env:" + m.TokenVar + "}"}}
		}
	}
	if e.BrowserMCP != "" {
		// the project's browser, started by OpenCode inside the sandbox
		// (LocalConfig); its tools as tools of their own, not through Code
		// Mode, which would call them from code the model writes
		servers[tools.MCPServer] = map[string]any{"type": "local", "command": []string{e.BrowserMCP}, "codemode": false}
	}
	if len(servers) > 0 {
		conf["mcp"] = map[string]any{"servers": servers}
	}
	data, err := json.MarshalIndent(conf, "", "  ")
	if err != nil {
		return nil, err
	}
	p.Files[config] = append(data, '\n')
	p.Profile = sandbox.Spec{
		Name: "kingo-opencode-" + r.KeyID, Agent: "opencode", Writable: []string{f.cache},
		Upstream: upstream(e, "https://openrouter.ai/api/v1"), UpstreamCA: e.UpstreamCA,
	}
	// The server kingo starts inside the sandbox (OpenCodeServer), not the
	// shared one that may run outside it, nor --standalone's: that one
	// wants a port nono does not open. --server is a global flag; --auto
	// is not, and goes after a subcommand: "opencode --server … run --auto
	// …" ("Unrecognized flag: --auto in command opencode run" before it).
	argv := []string{"--server", "http://127.0.0.1:" + strconv.Itoa(e.ServerPort)}
	rest := r.Args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		argv, rest = append(argv, rest[0]), rest[1:]
	}
	if r.Yolo && (len(argv) == 2 || argv[2] == "run") {
		argv = append(argv, "--auto")
	}
	return append(argv, rest...), nil
}

func upstream(e Env, real string) string {
	if e.Upstream != "" {
		return e.Upstream
	}
	return real
}

// OpenCodeServer is the server kingo starts for OpenCode inside the sandbox,
// on the one port nono opens (sandbox.Server; --server in opencode()).
func OpenCodeServer(program, port string) sandbox.Server {
	return sandbox.Server{
		Argv:  []string{program, "serve", "--hostname", "127.0.0.1", "--port", port},
		Ready: "listening on http://127.0.0.1:" + port, // "server listening on http://127.0.0.1:<port>" (OpenCode 2.4.3)
		Wait:  time.Minute,
	}
}

// environment is the parent's, without what kingo decides, plus kingo's.
func environment(e Env, set map[string]string) []string {
	drop := func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		if _, ours := set[k]; ours {
			return true
		}
		// KINGO_KEY_: a session of kp holds a key for nono (keys.Session);
		// kp adds its own after Build, never one from its parent
		for _, prefix := range []string{"ANTHROPIC_", "CLAUDE_", "OPENCODE_", "OPENROUTER_", "NONO_", "KINGO_KEY_"} {
			if strings.HasPrefix(k, prefix) {
				return true
			}
		}
		// WSL points XDG_RUNTIME_DIR at a folder that is not there, and nono
		// then fails with "Failed to create PTY proxy" (kingo 1.4).
		return e.WSL && k == "XDG_RUNTIME_DIR"
	}
	var out []string
	shlvl := false
	for _, kv := range e.Parent {
		if !drop(kv) {
			out = append(out, kv)
			shlvl = shlvl || strings.HasPrefix(kv, "SHLVL=")
		}
	}
	if !shlvl {
		// A terminal sets SHLVL. Without it, the agent's bash reads
		// /etc/bash.bashrc, which the sandbox refuses, and every command
		// result starts with "Permission denied" (CI, 29 Nov; kingo 1.4).
		out = append(out, "SHLVL=1")
	}
	for _, k := range slices.Sorted(maps.Keys(set)) {
		out = append(out, k+"="+set[k])
	}
	return out
}

// ProfilePath is where Prepare writes the profile, and where nono reads it.
func (p Plan) ProfilePath() string {
	return filepath.Join(p.ProfilesDir, p.Profile.Name+".json")
}

// Prepare makes the folders and writes the files and the profile. The
// project and the agent's own folder are open to the agent; there Prepare
// works through os.Root and replaces a link where it makes a folder
// (fsx.RealDir), so that a link the agent put there does not lead kingo out.
func (p Plan) Prepare() error {
	if err := os.MkdirAll(p.Profile.ConfigDir, 0o700); err != nil {
		return err
	}
	var roots []*os.Root
	defer func() {
		for _, r := range roots {
			r.Close()
		}
	}()
	for _, top := range []string{p.Dir, p.Profile.ConfigDir} {
		r, err := os.OpenRoot(top)
		if err != nil {
			return err
		}
		roots = append(roots, r)
	}
	// in is the root that holds path, and path's name there
	in := func(path string) (*os.Root, string) {
		for _, r := range roots {
			if name, err := filepath.Rel(r.Name(), path); err == nil && filepath.IsLocal(name) {
				return r, name
			}
		}
		return nil, ""
	}
	for _, d := range p.Dirs {
		if r, name := in(d); r != nil {
			if _, err := fsx.RealDir(r, name, 0o700); err != nil {
				return err
			}
		} else if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	for path, data := range p.Files {
		if err := fsx.WriteFile(path, data, 0o600, 0o700); err != nil {
			return err
		}
	}
	for link, target := range p.Links {
		r, name := in(link)
		if r == nil {
			return fmt.Errorf("kingo-pod makes links only in the project and in the agent's folder, not at %s", link)
		}
		if err := makeLink(r, name, target); err != nil {
			return err
		}
	}
	return sandbox.Write(p.ProfilePath(), p.Profile)
}

// makeLink makes the link name in root point to target. A link to elsewhere
// (a project that moved) is replaced; a file in its place stays: an agent
// may have written its login there itself.
func makeLink(root *os.Root, name, target string) error {
	if _, err := fsx.RealDir(root, filepath.Dir(name), 0o700); err != nil {
		return err
	}
	old, err := root.Readlink(name)
	switch {
	case err == nil && old == target:
		return nil
	case err == nil:
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	if err := root.Symlink(target, name); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// Show is the plan for a person: what would run, and which variables kingo sets.
func (p Plan) Show() string {
	q := make([]string, len(p.Argv))
	for i, a := range p.Argv {
		q[i] = quote(a)
	}
	return fmt.Sprintf("in %s:\n  %s\n  variables: %s\n  profile: %s\n",
		p.Dir, strings.Join(q, " "), strings.Join(p.Set, " "), p.ProfilePath())
}

func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
