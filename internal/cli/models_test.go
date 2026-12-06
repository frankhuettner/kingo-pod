package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// The model of a key (part 7q): the student chooses one for a key of
// their own; the key of a course takes the course's.

// starterKeyLine is the OpenRouter key's line in a new course.
const starterKeyLine = `openrouter = { for = ["agents"] }`

// onlyKey is the one key in keys.toml.
func onlyKey(t *testing.T, l *laptop) keys.Key {
	t.Helper()
	f, err := keys.Load(l.places.KeysFile())
	if err != nil || len(f.Keys) != 1 {
		t.Fatalf("keys: %v %v", f, err)
	}
	return f.Keys[0]
}

func TestKeysAddWithModel(t *testing.T) {
	l := newLaptop(t)
	r := l.run(goodKey+"\n", "keys", "add", "my own", "--model", "openai/gpt-oss-20b")
	if r.code != 0 || !strings.Contains(r.out, "  With it, the agents take the model OpenAI: gpt-oss-20b.\n") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if k := onlyKey(t, l); k.Model != "openai/gpt-oss-20b" || k.ModelName != "OpenAI: gpt-oss-20b" || k.ModelContext != 131072 {
		t.Errorf("kept %+v", k)
	}
	if r := l.run("", "keys"); !strings.Contains(r.out, "openrouter · sk-or-v1-…3f9a · model OpenAI: gpt-oss-20b · ") {
		t.Errorf("the list:\n%s", r.out)
	}
	// a key that replaces it keeps the model
	if r := l.run(goodKey+"\n", "keys", "add", "my own", "--replace"); r.code != 0 {
		t.Fatalf("replace: %q", r.err)
	}
	if k := onlyKey(t, l); k.Model != "openai/gpt-oss-20b" || k.ModelContext != 131072 {
		t.Errorf("the new key lost its model: %+v", k)
	}

	// kp keys model shows it, chooses another, and goes back
	if r := l.run("", "keys", "model", "my own"); r.code != 0 || r.out != "With your key \"my own\", the agents take the model OpenAI: gpt-oss-20b.\nTo choose another, run: kp keys model \"my own\" <ID>\n" {
		t.Errorf("show: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys", "model", "my own", "anthropic/claude-sonnet-5.5"); r.code != 0 || r.out != "✓ With your key \"my own\", the agents take the model Anthropic: Claude Sonnet 5.5 now.\n" {
		t.Errorf("choose: %d %q %q", r.code, r.out, r.err)
	}
	if k := onlyKey(t, l); k.Model != "anthropic/claude-sonnet-5.5" || k.ModelContext != 1000000 || k.Value != goodKey {
		t.Errorf("kept %+v", k)
	}
	if r := l.run("", "keys", "model", "my-own", "default"); r.code != 0 || r.out != "✓ With your key \"my own\", the agents take the model GLM 5.3 Flash now.\n" {
		t.Errorf("default: %d %q %q", r.code, r.out, r.err)
	}
	if data, _ := os.ReadFile(l.places.KeysFile()); strings.Contains(string(data), "model") {
		t.Errorf("keys.toml still names a model:\n%s", strings.ReplaceAll(string(data), goodKey, "<key>"))
	}
}

// kp refuses a model the agents cannot work with, and changes nothing.
func TestKeysModelRefuses(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		{"anthropic/claude-sonet-5.5", "OpenRouter has no model of this ID: anthropic/claude-sonet-5.5. Did you mean anthropic/claude-sonnet-5.5"},
		{"mistralai/pixtral-large-2502", "mistralai/pixtral-large-2502 cannot use tools, and the agents work with tools"},
		{"anthropic/claude-sonnet-5.5:batch", "it serves only /api/v1/batches"},
		{"tiny/small-8k", "tiny/small-8k holds only 8192 tokens, and the agents need at least 32000"},
		{"offline", ""},
	} {
		t.Run(c.id, func(t *testing.T) {
			l := newLaptop(t)
			if c.id == "offline" {
				c.id, c.want, l.models = "openai/gpt-oss-20b", "kingo-pod could not reach OpenRouter to look up the model openai/gpt-oss-20b. Nothing changed. Try again when this laptop is online", "http://127.0.0.1:1/none"
			}
			r := l.run(goodKey+"\n", "keys", "add", "my own", "--model", c.id)
			if r.code != 1 || !strings.Contains(r.err, c.want) || !strings.Contains(r.err, "Nothing changed") {
				t.Errorf("add: %d %q", r.code, r.err)
			}
			if _, err := os.Stat(l.places.KeysFile()); err == nil {
				t.Error("kp kept the key")
			}
			l.run(goodKey+"\n", "keys", "add", "my own")
			r = l.run("", "keys", "model", "my own", c.id)
			if r.code != 1 || !strings.Contains(r.err, c.want) {
				t.Errorf("model: %d %q", r.code, r.err)
			}
			if k := onlyKey(t, l); k.Model != "" {
				t.Errorf("kp kept the model: %+v", k)
			}
		})
	}
	l := newLaptop(t)
	if r := l.run("", "keys", "model", "x", "claude sonnet"); r.code != 2 || !strings.Contains(r.err, `"claude sonnet" is not the ID of a model`) {
		t.Errorf("letters: %d %q", r.code, r.err)
	}
	r := l.run(anthropicKey+"\n", "keys", "add", "claude", "--model", "anthropic/claude-sonnet-5.5")
	if r.code != 1 || !strings.Contains(r.err, "this is a key for Anthropic, and --model is for an OpenRouter key. Nothing changed") {
		t.Errorf("an Anthropic key: %d %q", r.code, r.err)
	}
	l.run(anthropicKey+"\n", "keys", "add", "claude")
	if r := l.run("", "keys", "model", "claude", "anthropic/claude-sonnet-5.5"); r.code != 1 || !strings.Contains(r.err, `your key "claude" is for Anthropic. Only an OpenRouter key takes a model that you choose`) {
		t.Errorf("model of an Anthropic key: %d %q", r.code, r.err)
	}
	if r := l.run(anthropicKey+"\n", "keys", "add", "claude", "--replace", "--model", "anthropic/claude-sonnet-5.5"); r.code != 2 || !strings.Contains(r.err, "--model is for an OpenRouter key") {
		t.Errorf("replace an Anthropic key with a model: %d %q", r.code, r.err)
	}
}

// startEnv starts Claude Code in dir and returns its environment and
// settings.
func startEnv(t *testing.T, l *laptop, dir string) (string, map[string]any) {
	t.Helper()
	if r := l.run("", "kpc", dir); r.code != 0 {
		t.Fatalf("kpc: %d %q", r.code, r.err)
	}
	cfg := "" // the project's own
	for _, kv := range l.execEnv {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			cfg = v
		}
	}
	return strings.Join(l.execEnv, "\n") + "\n", readJSON(t, filepath.Join(cfg, "kingo-settings.json"))["env"].(map[string]any)
}

// A start takes the key's model: in Claude Code with where it compacts,
// in OpenCode with the model named for it. Without one, as before.
func TestKcTakesTheKeysModel(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	env, settings := startEnv(t, l, dir)
	if settings["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" || !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=200000\n") || strings.Contains(env, "AUTO_COMPACT") {
		t.Errorf("kingo-pod's model: %v\n%s", settings, env)
	}
	l.env["KINGO_DRY_RUN"] = "1"
	l.run("", "kpo", dir)
	conf := readJSON(t, filepath.Join(agentDir(t, l, "opencode"), "opencode.json"))
	if or := conf["providers"].(map[string]any)["openrouter"].(map[string]any); or["models"] != nil {
		t.Errorf("OpenCode names a model of its own: %v", or)
	}
	delete(l.env, "KINGO_DRY_RUN")

	l.run("", "keys", "model", "course key", "openai/gpt-oss-20b")
	env, settings = startEnv(t, l, dir)
	for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"} {
		if settings[k] != "openai/gpt-oss-20b" {
			t.Errorf("%s: %v", k, settings[k])
		}
	}
	if !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=131072\n") || !strings.Contains(env, "\nCLAUDE_CODE_AUTO_COMPACT_WINDOW=131072\n") {
		t.Errorf("where it compacts:\n%s", env)
	}
	// one that holds more compacts at 200000, as kingo-pod's own
	l.run("", "keys", "model", "course key", "anthropic/claude-sonnet-5.5")
	if env, _ = startEnv(t, l, dir); !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=200000\n") || !strings.Contains(env, "\nCLAUDE_CODE_AUTO_COMPACT_WINDOW=200000\n") {
		t.Errorf("where it compacts:\n%s", env)
	}
	l.env["KINGO_DRY_RUN"] = "1"
	l.run("", "kpo", dir)
	conf = readJSON(t, filepath.Join(agentDir(t, l, "opencode"), "opencode.json"))
	title := conf["agents"].(map[string]any)["title"].(map[string]any)["model"]
	models, _ := conf["providers"].(map[string]any)["openrouter"].(map[string]any)["models"].(map[string]any)
	if conf["model"] != "openrouter/anthropic/claude-sonnet-5.5" || title != "openrouter/anthropic/claude-sonnet-5.5" ||
		models["anthropic/claude-sonnet-5.5"].(map[string]any)["limit"].(map[string]any)["context"] != float64(200000) {
		t.Errorf("OpenCode: %v", conf)
	}
	delete(l.env, "KINGO_DRY_RUN")
	if r := l.run("", "status"); !strings.Contains(r.out, "  AI         Anthropic: Claude Sonnet 5.5, paid with your key\n") {
		t.Errorf("status:\n%s", r.out)
	}
}

// The key of a course takes the model the course names, with its context,
// and the student cannot change it there.
func TestCourseKeyTakesTheCoursesModel(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	l.run("", "keys", "model", "course key", "anthropic/claude-sonnet-5.5") // the student's, before the course takes the key
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	setKeyLine(t, filepath.Join(l.places.Home, "courses", "abp-fmba-2027"), starterKeyLine, `openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 131072 }`)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	if r := l.run("", "install", l.tls.URL+"/abp-fmba-2027.kp"); r.code != 0 {
		t.Fatalf("install: %s %s", r.out, r.err)
	}
	installed(t, l, "nono", "claude")
	env, settings := startEnv(t, l, filepath.Join(l.places.Home, "abp-fmba-2027"))
	if settings["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" || !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=131072\n") {
		t.Errorf("the course's model: %v\n%s", settings, env)
	}
	// in a project without a course too: the key is the course's
	newProject(t, l, "practice")
	if _, settings := startEnv(t, l, filepath.Join(l.places.Home, "projects", "practice")); settings["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" {
		t.Errorf("elsewhere: %v", settings)
	}
	want := `your key "course key" is the key of the course abp-fmba-2027, so its agents take the course's model, openai/gpt-oss-20b. To use another model, add a key of your own: kp keys add <name> --model <ID>`
	if r := l.run("", "keys", "model", "course key", "openai/gpt-oss-20b"); r.code != 1 || r.err != "kp: "+want+"\n" {
		t.Errorf("model: %d %q", r.code, r.err)
	}
	if r := l.run(goodKey+"\n", "keys", "add", "course key", "--replace", "--model", "openai/gpt-oss-20b"); r.code != 1 || !strings.Contains(r.err, want+". Nothing changed") {
		t.Errorf("add: %d %q", r.code, r.err)
	}
	// a new course key keeps the student's model of before, which still does not count
	if r := l.run(goodKey+"\n", "keys", "add", "course key", "--replace"); r.code != 0 || !strings.Contains(r.out, "  With it, the agents take the model openai/gpt-oss-20b.\n") {
		t.Errorf("replace: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys", "model", "course key"); r.code != 0 || r.out != "Your key \"course key\" is the key of the course abp-fmba-2027. Its agents take the course's model, openai/gpt-oss-20b.\n" {
		t.Errorf("show: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys"); !strings.Contains(r.out, " · model openai/gpt-oss-20b, the course abp-fmba-2027's · ") {
		t.Errorf("the list:\n%s", r.out)
	}
}

// kp course build looks the course's model up, and wants its context when
// it holds fewer tokens than kingo-pod lets a session hold.
func TestCourseBuildChecksTheModel(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	line := starterKeyLine
	for _, c := range []struct{ line, want string }{
		{`openrouter = { for = ["agents"], model = "openai/gpt-oss-20b" }`, "openai/gpt-oss-20b holds 131072 tokens, fewer than the 200000 at which kingo-pod lets the agents compact a session. Write it in the line of the key openrouter in kingo-pod-course.toml: context = 131072"},
		{`openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 150000 }`, "says that openai/gpt-oss-20b holds 150000 tokens, but OpenRouter says it holds 131072. Write context = 131072"},
		{`openrouter = { for = ["agents"], model = "anthropic/claude-sonet-5.5" }`, "Did you mean anthropic/claude-sonnet-5.5?"},
		{`openrouter = { for = ["agents"], model = "tiny/small-8k" }`, "tiny/small-8k holds only 8192 tokens"},
	} {
		setKeyLine(t, dir, line, c.line)
		line = c.line
		r := l.run("", "course", "build", dir)
		if r.code != 1 || !strings.Contains(r.err, c.want) {
			t.Errorf("%s: %d %q", c.line, r.code, r.err)
		}
	}
	setKeyLine(t, dir, line, `openrouter = { for = ["agents"], model = "anthropic/claude-sonnet-5.5" }`)
	l.models = "http://127.0.0.1:1/none"
	if r := l.run("", "course", "build", dir); r.code != 1 || !strings.Contains(r.err, "kp course build looks up the model anthropic/claude-sonnet-5.5 at OpenRouter, and could not reach it") {
		t.Errorf("offline: %d %q", r.code, r.err)
	}
	l.models = ""
	if r := l.run("", "course", "build", dir); r.code != 0 {
		t.Errorf("a model that holds enough: %d %q", r.code, r.err)
	}
}

// setKeyLine puts line in place of the line was in the course in dir.
func setKeyLine(t *testing.T, dir, was, line string) {
	t.Helper()
	p := filepath.Join(dir, course.SpecFile)
	data, _ := os.ReadFile(p)
	s := strings.Replace(string(data), "\n"+was+"\n", "\n"+line+"\n", 1)
	if s == string(data) {
		t.Fatalf("no line %s in %s", was, p)
	}
	os.WriteFile(p, []byte(s), 0o644)
}

// One key for two courses, as kp install offers: each course's project
// takes its course's model.
func TestTwoCoursesOneKey(t *testing.T) {
	l := newLaptop(t)
	a := practice(t, l)
	b := newProject(t, l, "hw3")
	installed(t, l, "nono", "claude")
	spec := strings.Replace(course.Starter("course-a", 2026)[course.SpecFile], "\n"+starterKeyLine+"\n", "\n"+`openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 131072 }`+"\n", 1)
	installCourse(t, l, a, "course-a", "1.0.0", "First version.", map[string]string{course.SpecFile: spec})
	installCourse(t, l, b, "course-b", "1.0.0", "First version.", nil)
	if _, s := startEnv(t, l, b); s["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" {
		t.Errorf("course-b: %v", s["ANTHROPIC_MODEL"])
	}
	if _, s := startEnv(t, l, a); s["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" {
		t.Errorf("course-a: %v", s["ANTHROPIC_MODEL"])
	}
}
