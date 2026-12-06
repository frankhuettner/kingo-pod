package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// practice adds a key and makes the project ~/projects/practice.
func practice(t *testing.T, l *laptop) string {
	t.Helper()
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	return newProject(t, l, "practice")
}

// newProject makes the project ~/projects/<name>.
func newProject(t *testing.T, l *laptop, name string) string {
	t.Helper()
	if r := l.run("", "projects", "new", "~/projects/"+name); r.code != 0 {
		t.Fatalf("projects new: %d %q %q", r.code, r.out, r.err)
	}
	return filepath.Join(l.places.Home, "projects", name)
}

// only is the one path that matches the pattern.
func only(t *testing.T, pattern string) string {
	t.Helper()
	m, _ := filepath.Glob(pattern)
	if len(m) != 1 {
		t.Fatalf("%s: %v", pattern, m)
	}
	return m[0]
}

// agentDir is the one folder kingo made for a project under agents/<kind>:
// the project's ID, beside the login's "shared".
func agentDir(t *testing.T, l *laptop, kind string) string {
	t.Helper()
	return only(t, filepath.Join(l.places.Share, "agents", kind, "??????????"))
}

// cacheDir is that project's folder in kingo's cache.
func cacheDir(t *testing.T, l *laptop, kind string) string {
	t.Helper()
	return filepath.Join(l.places.Cache, "agents", kind, filepath.Base(agentDir(t, l, kind)))
}

// profileFile is the profile kingo wrote for the one project.
func profileFile(t *testing.T, l *laptop, name string) string {
	t.Helper()
	return only(t, filepath.Join(l.places.State, "sandbox", "*", name+".json"))
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return m
}

func TestKcDryRun(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	r := l.run("", "kpc", "~/projects/practice", "-p", "hello")
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	for _, want := range []string{
		"dry run: kingo-pod would start claude, in " + dir,
		"nono -s run --profile " + profileFile(t, l, "kingo-claude-course-key") + " --allow-cwd --read-file ",
		" --no-diagnostics -- ",
		"claude/" + versions.Version("claude") + "/claude --settings ",
		"--permission-mode default -p hello",
		"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_PROJECT_DIR_NAME", "DISABLE_UPDATES",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("lacks %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "sandbox-exec") {
		t.Errorf("the Linux lock on a Mac:\n%s", r.out)
	}
	cfg := agentDir(t, l, "claude")
	s := readJSON(t, filepath.Join(cfg, "kingo-settings.json"))
	if s["autoMemoryDirectory"] != filepath.Join(dir, "ai-memory") {
		t.Errorf("autoMemoryDirectory %v", s["autoMemoryDirectory"])
	}
	if env := s["env"].(map[string]any); env["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" || env["ANTHROPIC_API_KEY"] != "" {
		t.Errorf("model settings %v", env)
	}
	// kingo checks each command first: no server on every network card
	if hook := fmt.Sprint(s["hooks"]); !strings.Contains(hook, "PreToolUse") || !strings.Contains(hook, "matcher:Bash") || !strings.Contains(hook, " listen-check") {
		t.Errorf("hooks %s", hook)
	}
	p := readJSON(t, profileFile(t, l, "kingo-claude-course-key"))
	capture := p["credential_capture"].(map[string]any)["kingo_key"].(map[string]any)["command"].([]any)
	if len(capture) != 4 || capture[1] != "keys" || capture[3] != "course-key" {
		t.Errorf("key command %v", capture)
	}
	if fi, err := os.Stat(cfg); err != nil || !fi.IsDir() {
		t.Errorf("config folder not made: %v", err)
	}
}

// The agents' psql is kp itself, through bin/psql in their tools folder,
// unless the student has a psql of their own (part 7k).
func TestKcGivesTheAgentsPsql(t *testing.T) {
	l := newLaptop(t)
	practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	// the tools folder of the last start: the profile lets the sandbox read it
	tools := regexp.MustCompile(regexp.QuoteMeta(filepath.Join(l.places.Programs(), "tools")) + `/[0-9a-f]{12}`)
	start := func() string {
		t.Helper()
		if r := l.run("", "kpc", "~/projects/practice", "-p", "hello"); r.code != 0 {
			t.Fatalf("%d %q", r.code, r.err)
		}
		data, _ := os.ReadFile(profileFile(t, l, "kingo-claude-course-key"))
		dir := tools.FindString(string(data))
		if dir == "" {
			t.Fatalf("no tools folder in the profile:\n%s", data)
		}
		return filepath.Join(dir, "bin", "psql")
	}
	psql := start()
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	if target, err := os.Readlink(psql); err != nil || target != self {
		t.Errorf("bin/psql: %q %v, want a link to %s", target, err, self)
	}

	// the student's own psql stays first: no link
	own := t.TempDir()
	os.WriteFile(filepath.Join(own, "psql"), []byte("#!/bin/sh\n"), 0o755)
	l.parent = []string{"PATH=" + own + ":/usr/bin:/bin"}
	if _, err := os.Lstat(start()); err == nil {
		t.Error("kp's psql hides the student's own")
	}
	// the tests of the sandbox take kp's all the same
	l.env["KINGO_TEST_PSQL"] = "kingo-pod"
	if _, err := os.Readlink(start()); err != nil {
		t.Errorf("KINGO_TEST_PSQL: %v", err)
	}
}

func TestKcyAndLinux(t *testing.T) {
	l := newLaptop(t)
	practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.goos = "linux"
	r := l.run("", "kpcy", "~/projects/practice")
	if !strings.Contains(r.out, "--dangerously-skip-permissions") || strings.Contains(r.out, "--permission-mode") {
		t.Errorf("kpcy:\n%s", r.out)
	}
	if !strings.Contains(r.out, "--read-file ") || !strings.Contains(r.out, " sandbox-exec -- ") {
		t.Errorf("no Unix socket lock on Linux:\n%s", r.out)
	}
}

// y opens this laptop to the agent: every port, to connect and to listen,
// and look and clickthrough without their locks (Frank, 2 Dec 2026: "1. a").
// Without y it stays closed.
func TestYoloOpensTheLaptop(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.cwd = dir
	open := func(profile string) bool {
		p := readJSON(t, profileFile(t, l, profile))
		over, _ := p["platform_overrides"].(map[string]any)
		mac := fmt.Sprint(over["macos"])
		linux := fmt.Sprint(over["linux"])
		if (mac == "map[network:map[open_port:[0]]]") != strings.Contains(linux, "open_port_range:[[1 65535]]") {
			t.Errorf("%s: half open: %s %s", profile, mac, linux)
		}
		return mac == "map[network:map[open_port:[0]]]"
	}
	for _, c := range []struct {
		cmd, profile string
		open         bool
	}{
		{"kpc", "kingo-claude-course-key", false},
		{"kpcy", "kingo-claude-course-key", true},
		{"kpo", "kingo-opencode-course-key", false},
		{"kpoy", "kingo-opencode-course-key", true},
	} {
		r := l.run("", c.cmd)
		if r.code != 0 {
			t.Fatalf("%s: %d %s", c.cmd, r.code, r.err)
		}
		if got := open(c.profile); got != c.open {
			t.Errorf("%s: laptop open %v", c.cmd, got)
		}
		if strings.Contains(r.out, "KINGO_OPEN_LAPTOP") != c.open || strings.Contains(r.err, "it can reach every port on this laptop") != c.open {
			t.Errorf("%s:\n%s\n%s", c.cmd, r.out, r.err)
		}
		note := r.out
		if strings.HasPrefix(c.cmd, "kpo") {
			data, _ := os.ReadFile(filepath.Join(agentDir(t, l, "opencode"), "kingo-start.md"))
			note = string(data)
			os.Remove(filepath.Join(agentDir(t, l, "opencode"), "kingo-start.md"))
		}
		if strings.Contains(note, "this laptop is open to you") != c.open {
			t.Errorf("%s: the note at its start:\n%s", c.cmd, note)
		}
	}
}

func TestKoAndKoy(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.cwd = dir
	r := l.run("", "kpo")
	if r.code != 0 || !strings.Contains(r.out, "/kingo-opencode-course-key.json --allow-cwd") {
		t.Fatalf("kpo: %d %q\n%s", r.code, r.err, r.out)
	}
	// one port, opened by nono, used by kingo's server and by OpenCode
	m := regexp.MustCompile(`--open-port (\d+) .* sandbox-exec --opencode-server (\d+) -- \S+/opencode --server http://127\.0\.0\.1:(\d+)\n`).FindStringSubmatch(r.out)
	if m == nil || m[1] != m[2] || m[2] != m[3] || !strings.Contains(r.out, "--read-file ") {
		t.Fatalf("kpo on a Mac:\n%s", r.out)
	}
	if strings.Contains(r.out, "--auto") {
		t.Errorf("kpo does not ask before commands:\n%s", r.out)
	}
	conf := readJSON(t, filepath.Join(agentDir(t, l, "opencode"), "opencode.json"))
	if conf["model"] != "openrouter/z-ai/glm-5.3-flash" || conf["permissions"] == nil {
		t.Errorf("kpo config %v", conf)
	}
	// kingo's plugin asks kingo before each command (listen-check)
	plugin, _ := os.ReadFile(filepath.Join(agentDir(t, l, "opencode"), "config", "opencode", "plugins", "kingo-listen.js"))
	if !strings.Contains(string(plugin), `"execute.before"`) || !strings.Contains(string(plugin), `["listen-check"]`) || strings.Contains(string(plugin), "KINGO") {
		t.Errorf("plugin:\n%s", plugin)
	}
	if title := conf["agents"].(map[string]any)["title"].(map[string]any)["model"]; title != "openrouter/z-ai/glm-5.3-flash" {
		t.Errorf("the titles go to %v", title)
	}
	if pol, _ := json.Marshal(conf["policies"]); string(pol) != `[{"action":"provider.use","effect":"deny","resource":"*"},{"action":"provider.use","effect":"allow","resource":"openrouter"}]` {
		t.Errorf("providers other than OpenRouter: %s", pol)
	}
	if fi, err := os.Stat(filepath.Join(dir, "ai-sessions", "opencode")); err != nil || !fi.IsDir() {
		t.Errorf("OpenCode's session folder not made: %v", err)
	}
	for args, want := range map[string]string{
		"":           " --auto\n",
		"run hello":  " run --auto hello\n",
		"--continue": " --auto --continue\n",
		"models":     " models\n",
	} {
		r := l.run("", append([]string{"kpoy", dir}, strings.Fields(args)...)...)
		if !regexp.MustCompile(`/opencode --server http://127\.0\.0\.1:\d+` + regexp.QuoteMeta(want)).MatchString(r.out) {
			t.Errorf("kpoy %s: want %q in\n%s", args, want, r.out)
		}
	}
	conf = readJSON(t, filepath.Join(agentDir(t, l, "opencode"), "opencode.json"))
	if conf["permissions"] == nil {
		t.Errorf("kpoy changed the config that kpo uses: %v", conf)
	}
}

func TestKclWithoutKey(t *testing.T) {
	l := newLaptop(t)
	dir := newProject(t, l, "practice")
	l.env["KINGO_DRY_RUN"] = "1"
	r := l.run("", "kpcl", dir)
	if r.code != 0 || !strings.Contains(r.out, "/kingo-claude-login.json --allow-cwd") {
		t.Fatalf("kpcl: %d %q\n%s", r.code, r.err, r.out)
	}
	s := readJSON(t, filepath.Join(agentDir(t, l, "claude-login"), "kingo-settings.json"))
	if s["env"].(map[string]any)["ANTHROPIC_MODEL"] != "" {
		t.Errorf("login settings pick a model: %v", s["env"])
	}
	if r := l.run("", "kpc", dir); r.code != 1 || !strings.Contains(r.err, "no key for the model yet") {
		t.Errorf("kpc without key: %d %q", r.code, r.err)
	}
	if r := l.run("", "kpcl", "~"); r.code != 1 || !strings.Contains(r.err, "home folder") {
		t.Errorf("kpcl ~: %d %q", r.code, r.err)
	}
}

// installed pretends the fixed copies are there, so no test downloads 400 MB.
func installed(t *testing.T, l *laptop, names ...string) {
	for _, n := range names {
		it, err := versions.Item(n, versions.Platform())
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Dir(it.Program(l.places.Programs())), 0o755)
		os.WriteFile(it.Program(l.places.Programs()), []byte("#!/bin/sh\n"), 0o755)
		os.WriteFile(filepath.Join(it.Dir(l.places.Programs()), ".sha256"), []byte(it.SHA256+"\n"), 0o644)
	}
}

func TestKcStarts(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	l.parent = []string{"PATH=/usr/bin", "HOME=" + l.places.Home, "ANTHROPIC_API_KEY=sk-ant-secret", "CLAUDE_CONFIG_DIR=/elsewhere"}
	r := l.run("", "kpc", dir)
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	if len(l.exec) == 0 || !strings.HasSuffix(l.exec[0], "/nono") {
		t.Fatalf("exec %v", l.exec)
	}
	env := strings.Join(l.execEnv, "\n")
	if strings.Contains(env, "sk-ant-secret") || strings.Contains(env, "/elsewhere") {
		t.Errorf("the parent's agent variables reach the agent:\n%s", env)
	}
	// look and clickthrough first on the PATH, then the student's
	if !strings.Contains(env, "CLAUDE_CONFIG_DIR="+agentDir(t, l, "claude")+"\n") || !strings.Contains(env, "PATH="+filepath.Join(l.places.Programs(), "tools")+"/") || !strings.Contains(env, "/bin:/usr/bin\n") {
		t.Errorf("environment:\n%s", env)
	}
	if strings.Contains(env, goodKey) {
		t.Error("the key is in the environment")
	}
	if !strings.Contains(env, "SHLVL=1") {
		t.Errorf("no SHLVL without a terminal: the agent's bash would read /etc/bash.bashrc:\n%s", env)
	}
	if checks, _ := os.ReadFile(filepath.Join(l.places.State, "checks.toml")); !strings.Contains(string(checks), "course-key") {
		t.Errorf("the key was not checked at the start:\n%s", checks)
	}
}

// listen-check, as the agents' hook and plugin run it: a server on every
// network card ends in exit code 2 and the words for the model; anything
// else passes.
func TestListenCheck(t *testing.T) {
	l := newLaptop(t)
	for in, code := range map[string]int{
		`{"tool_name":"Bash","tool_input":{"command":"python3 -m http.server 8000"}}`:                  2,
		`{"command":"npx vite --host"}`:                                                                2,
		`{"tool_name":"Bash","tool_input":{"command":"python3 -m http.server --bind 127.0.0.1 8000"}}`: 0,
		`{"command":"ls"}`: 0,
		`not json`:         0,
		``:                 0,
	} {
		r := l.run(in, "listen-check")
		if r.code != code || (code == 2) != strings.Contains(r.err, "every network card") {
			t.Errorf("%s: %d %q", in, r.code, r.err)
		}
	}
}

func TestModelUpstream(t *testing.T) {
	cases := map[string]string{"": "", "http://127.0.0.1:18765": "http://127.0.0.1:18765", "https://evil.example": "",
		"http://127.0.0.1:18765@evil.example": "", "https://192.0.2.1:18765": "", "http://127.0.0.1": ""}
	// an address of this laptop's own network cards, as in the CI's probes
	// of the apps: https only, which nono asks for there
	addrs, _ := net.InterfaceAddrs()
	own := ""
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			own = "https://" + n.IP.String() + ":18765"
			cases[own], cases[own+"@evil.example"], cases["http://"+n.IP.String()+":18765"] = own, "", ""
			break
		}
	}
	// a private address that is not this laptop's
	for _, ip := range []string{"10.255.255.254", "172.31.255.254", "192.168.255.254"} {
		if !slices.ContainsFunc(addrs, func(a net.Addr) bool { n, ok := a.(*net.IPNet); return ok && n.IP.String() == ip }) {
			cases["https://"+ip+":18765"] = ""
			break
		}
	}
	for v, want := range cases {
		env := map[string]string{"KINGO_MODEL_UPSTREAM": v, "KINGO_MODEL_CA": "/ca.pem"}
		got, ca := modelUpstream(func(k string) string { return env[k] })
		if got != want || ca != map[bool]string{true: "/ca.pem"}[want != "" && want == own] {
			t.Errorf("%q: %q %q", v, got, ca)
		}
	}
	// the CA as a path only
	if _, ca := modelUpstream(func(k string) string {
		return map[string]string{"KINGO_MODEL_UPSTREAM": own, "KINGO_MODEL_CA": "ca.pem"}[k]
	}); ca != "" {
		t.Errorf("a relative CA: %q", ca)
	}
}

// OpenCode's XDG folders are set inside the sandbox only: nono reads its
// profiles and keeps its state where XDG says (CI, 29 Nov).
func TestKoXDGInsideOnly(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "opencode")
	l.parent = []string{"PATH=/usr/bin", "HOME=" + l.places.Home, "SHLVL=2", "XDG_CONFIG_HOME=" + filepath.Join(l.places.Home, "mine")}
	if r := l.run("", "kpoy", dir); r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	argv := strings.Join(l.exec, " ")
	cfg := agentDir(t, l, "opencode")
	if !strings.Contains(argv, " -- /usr/bin/env ") || !strings.Contains(argv, "XDG_CONFIG_HOME="+filepath.Join(cfg, "config")+" ") {
		t.Errorf("argv %s", argv)
	}
	env := strings.Join(l.execEnv, "\n")
	if strings.Contains(env, cfg+"/config") || !strings.Contains(env, "XDG_CONFIG_HOME="+filepath.Join(l.places.Home, "mine")) {
		t.Errorf("nono's XDG changed:\n%s", env)
	}
	if strings.Count(env, "SHLVL=") != 1 || !strings.Contains(env, "SHLVL=2") {
		t.Errorf("SHLVL:\n%s", env)
	}
}

// Two projects, two sets of folders: an agent sees only its own project's
// config, conversations, temp files and profile (Frank, 30 Nov: "mach kingo
// 2 sauber"; docs/sandbox.md).
func TestProjectsApart(t *testing.T) {
	l := newLaptop(t)
	a := practice(t, l)
	b := newProject(t, l, "other")
	l.env["KINGO_DRY_RUN"] = "1"
	for _, dir := range []string{a, b} {
		if r := l.run("", "kpc", dir); r.code != 0 {
			t.Fatalf("kpc %s: %d %q", dir, r.code, r.err)
		}
	}
	cfgs, _ := filepath.Glob(filepath.Join(l.places.Share, "agents", "claude", "*", "kingo-settings.json"))
	profiles, _ := filepath.Glob(filepath.Join(l.places.State, "sandbox", "*", "kingo-claude-course-key.json"))
	if len(cfgs) != 2 || len(profiles) != 2 {
		t.Fatalf("configs %v, profiles %v", cfgs, profiles)
	}
	for _, pf := range profiles {
		fs := readJSON(t, pf)["filesystem"].(map[string]any)
		var allow []string
		for _, x := range fs["allow"].([]any) {
			allow = append(allow, x.(string))
		}
		mine := 0
		for _, c := range cfgs {
			if slices.Contains(allow, filepath.Dir(c)) {
				mine++
			}
		}
		if mine != 1 || slices.Contains(allow, filepath.Join(l.places.Share, "agents", "claude")) {
			t.Errorf("%s grants %v", pf, allow)
		}
		// temp files and caches in kingo's cache folder, this project's only (Frank, 30 Nov: "1. A")
		key := filepath.Base(filepath.Dir(pf))
		if !slices.Contains(allow, filepath.Join(l.places.Cache, "agents", "claude", key)) {
			t.Errorf("%s: not the project's cache folder %v", pf, allow)
		}
		for _, all := range []string{l.places.Cache, filepath.Join(l.places.Cache, "agents"), filepath.Join(l.places.Cache, "agents", "claude")} {
			if slices.Contains(allow, all) {
				t.Errorf("%s grants %s, the temp files of every project", pf, all)
			}
		}
		if slices.Contains(allow, filepath.Join(l.places.Home, "Library", "Caches", "claude-cli-nodejs")) {
			t.Errorf("the whole cache of Claude Code: %v", allow)
		}
		if deny, _ := json.Marshal(fs["deny"]); string(deny) != `["/private/tmp/claude-*","/tmp/claude-*"]` {
			t.Errorf("deny on a Mac: %s", deny)
		}
	}
}

func TestProjectsApartOnLinux(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.goos = "linux"
	r := l.run("", "kpc", dir)
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	if !strings.Contains(r.out, "/usr/bin/env XDG_CACHE_HOME="+cacheDir(t, l, "claude")+" ") {
		t.Errorf("Claude Code's cache is not the project's:\n%s", r.out)
	}
	p := readJSON(t, profileFile(t, l, "kingo-claude-course-key"))
	if fs := p["filesystem"].(map[string]any); fs["deny"] != nil {
		t.Errorf("a deny under Linux stops nono: %v", fs["deny"])
	}
	if g, _ := json.Marshal(p["groups"]); strings.Contains(string(g), "claude_cache_linux") {
		t.Errorf("the cache of every project: %s", g)
	}
}

func TestLoginShared(t *testing.T) {
	l := newLaptop(t)
	dir := newProject(t, l, "practice")
	l.env["KINGO_DRY_RUN"] = "1"
	if r := l.run("", "kpcl", dir); r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	link := filepath.Join(agentDir(t, l, "claude-login"), ".credentials.json")
	if target, err := os.Readlink(link); err != nil || target != filepath.Join(l.places.Share, "agents", "claude-login", "shared", ".credentials.json") {
		t.Errorf("the login is not shared: %q %v", target, err)
	}
}

func TestTempInCache(t *testing.T) {
	for _, c := range []struct{ cmd, kind, profile string }{
		{"kpc", "claude", "kingo-claude-course-key"},
		{"kpo", "opencode", "kingo-opencode-course-key"},
	} {
		l := newLaptop(t)
		dir := practice(t, l)
		installed(t, l, "nono", c.kind)
		if r := l.run("", c.cmd, dir); r.code != 0 {
			t.Fatalf("%s: %d %q", c.cmd, r.code, r.err)
		}
		cache := cacheDir(t, l, c.kind)
		tmp := filepath.Join(cache, "tmp")
		env := strings.Join(l.execEnv, "\n") + "\n"
		vars := []string{"TMPDIR="}
		if c.kind == "claude" {
			vars = append(vars, "CLAUDE_CODE_TMPDIR=")
		}
		for _, v := range vars {
			if !strings.Contains(env, "\n"+v+tmp+"\n") {
				t.Errorf("%s: %s not %s:\n%s", c.cmd, v, tmp, env)
			}
		}
		if fi, err := os.Stat(tmp); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: temp folder: %v %v", c.cmd, fi, err)
		}
		if allow := readJSON(t, profileFile(t, l, c.profile))["filesystem"].(map[string]any)["allow"].([]any); !slices.Contains(allow, any(cache)) {
			t.Errorf("%s: the profile does not grant %s: %v", c.cmd, cache, allow)
		}
		if c.kind == "opencode" && !slices.Contains(l.exec, "XDG_CACHE_HOME="+cache) {
			t.Errorf("kpo: OpenCode's cache is not the project's: %v", l.exec)
		}
	}
}

// kingo's cache holds every project's temp files: no project there, also
// when XDG_CACHE_HOME is a folder that is not hidden.
func TestNoProjectInKingosCache(t *testing.T) {
	l := newLaptop(t)
	practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.places.Cache = filepath.Join(l.places.Home, "caches", "kingo")
	os.MkdirAll(l.places.Cache, 0o700)
	if r := l.run("", "kpc", l.places.Cache); r.code == 0 {
		t.Errorf("kpc in kingo-pod's cache:\n%s", r.out)
	}
}

// The dev server's port is never one of the course's apps: the sandbox would
// open n8n to every program in it (kingo 1.4; /code-review, 30 Nov).
func TestDevPortNeverAnAppPort(t *testing.T) {
	l := newLaptop(t)
	practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.env["KINGO_DEV_PORT"] = "5678"
	r := l.run("", "kpc")
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	if !strings.Contains(r.err, "! KINGO_DEV_PORT=5678 is a port of the course's apps") {
		t.Errorf("no word about it:\n%s", r.err)
	}
	p := readJSON(t, profileFile(t, l, "kingo-claude-course-key"))
	rules := fmt.Sprint(p["unsafe_macos_seatbelt_rules"])
	if !strings.Contains(rules, `"localhost:5173"`) || strings.Contains(rules, "5678") {
		t.Errorf("rules %s", rules)
	}
	if !strings.Contains(r.out, "KINGO_APP_PORTS") {
		t.Errorf("clickthrough is not told the apps' ports:\n%s", r.out)
	}

	// the port of an app of a course on this laptop, with its port-offset
	_, n8nPort, _ := appsCoursePreview(t, l, "abp-fmba-2027")
	l.cwd = ""
	l.env["KINGO_DEV_PORT"] = strconv.Itoa(n8nPort)
	r = l.run("", "kpc", "~/projects/practice")
	if r.code != 0 || !strings.Contains(r.err, "! KINGO_DEV_PORT="+strconv.Itoa(n8nPort)+" is a port of the course's apps") {
		t.Fatalf("%d %q", r.code, r.err)
	}
	p = readJSON(t, profileFile(t, l, "kingo-claude-course-key"))
	if rules := fmt.Sprint(p["unsafe_macos_seatbelt_rules"]); strings.Contains(rules, strconv.Itoa(n8nPort)) {
		t.Errorf("the sandbox opens n8n's port %d: %s", n8nPort, rules)
	}
}
