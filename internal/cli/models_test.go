package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// The model of a key (part 7q): the student chooses one for a key of
// their own; a course key takes the course's.

// starterKeyLine is the OpenRouter key's line in a new course.
const starterKeyLine = `openrouter = { for = ["agents"] }`

// gptLine names gpt-oss-20b for the course's key.
const gptLine = `openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 131072 }`

// choices are the models chosen on the laptop.
func choices(t *testing.T, l *laptop) keys.Choices {
	t.Helper()
	c, err := keys.LoadChoices(l.places.ModelsFile())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestKeysAddWithModel(t *testing.T) {
	l := newLaptop(t)
	r := l.run(goodKey+"\n", "keys", "add", "my own", "--model", "openai/gpt-oss-20b")
	if r.code != 0 || !strings.Contains(r.out, "  With it, the agents take the model OpenAI: gpt-oss-20b, in every project.\n") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if c := choices(t, l); c["my-own"] != (keys.Model{ID: "openai/gpt-oss-20b", Name: "OpenAI: gpt-oss-20b", Context: 131072}) {
		t.Errorf("chosen %v", c)
	}
	// keys.toml stays as an older kp reads it
	if data, _ := os.ReadFile(l.places.KeysFile()); strings.Contains(string(data), "model") {
		t.Error("keys.toml names a model")
	}
	if r := l.run("", "keys"); !strings.Contains(r.out, "openrouter · sk-or-v1-…3f9a · model OpenAI: gpt-oss-20b · ") {
		t.Errorf("the list:\n%s", r.out)
	}
	// a key that replaces it keeps the model
	if r := l.run(goodKey+"\n", "keys", "add", "my own", "--replace"); r.code != 0 || !strings.Contains(r.out, "  It keeps its model, OpenAI: gpt-oss-20b.\n") {
		t.Fatalf("replace: %q %q", r.out, r.err)
	}
	if c := choices(t, l); c["my-own"].ID != "openai/gpt-oss-20b" {
		t.Errorf("the new key lost its model: %v", c)
	}

	// kp keys model shows it, chooses another, and goes back
	if r := l.run("", "keys", "model", "my own"); r.code != 0 || r.out != "With your key \"my own\", the agents take the model OpenAI: gpt-oss-20b.\nTo choose a model, run: kp keys model \"my own\" <ID>\n" {
		t.Errorf("show: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys", "model", "my own", "anthropic/claude-sonnet-5.5"); r.code != 0 || r.out != "✓ With your key \"my own\", the agents take the model Anthropic: Claude Sonnet 5.5 now, in every project.\n" {
		t.Errorf("choose: %d %q %q", r.code, r.out, r.err)
	}
	if c := choices(t, l); c["my-own"].Context != 1000000 {
		t.Errorf("chosen %v", c)
	}
	if r := l.run("", "keys", "model", "my-own", "default"); r.code != 0 || r.out != "✓ With your key \"my own\", the agents take the course's model in its project, and GLM 5.3 Flash elsewhere.\n" {
		t.Errorf("default: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys", "model", "my own"); !strings.Contains(r.out, "the agents take the model GLM 5.3 Flash, or the course's in its project.\n") {
		t.Errorf("show: %q", r.out)
	}
	if len(choices(t, l)) != 0 {
		t.Errorf("chosen %v", choices(t, l))
	}

	// kp keys remove forgets the model; a new key of that name has none
	l.run("", "keys", "model", "my own", "openai/gpt-oss-20b")
	if r := l.run("", "keys", "remove", "my own", "--yes"); r.code != 0 || len(choices(t, l)) != 0 {
		t.Errorf("remove: %q %v", r.err, choices(t, l))
	}
	keys.ChangeChoices(l.places.ModelsFile(), l.places.ModelsLock(), func(c keys.Choices) {
		c["my-own"] = keys.Model{ID: "openai/gpt-oss-20b", Context: 131072} // left behind by hand
	})
	if r := l.run(goodKey+"\n", "keys", "add", "my own"); r.code != 0 || strings.Contains(r.out, "model") || len(choices(t, l)) != 0 {
		t.Errorf("a new key: %q %v", r.out, choices(t, l))
	}
}

// kp refuses a model the agents cannot work with, and changes nothing.
func TestKeysModelRefuses(t *testing.T) {
	for _, c := range []struct{ id, models, want string }{
		{"anthropic/claude-sonet-5.5", "", "OpenRouter has no model of this ID: anthropic/claude-sonet-5.5. Did you mean anthropic/claude-sonnet-5.5?"},
		{"mistralai/pixtral-large-2502", "", "mistralai/pixtral-large-2502 cannot use tools, and the agents work with tools"},
		{"anthropic/claude-sonnet-5.5:batch", "", "kpc and kpo both need /api/v1/messages and /api/v1/chat/completions, and it serves only /api/v1/batches"},
		{"tiny/small-8k", "", "tiny/small-8k holds only 8192 tokens, and the agents need at least 100000"},
		{"mid/64k", "", "mid/64k holds only 65536 tokens, and the agents need at least 100000"},
		{"openai/gpt-oss-20b", "http://127.0.0.1:1/none", "kingo-pod could not reach OpenRouter to look up the model openai/gpt-oss-20b. Try again when this laptop is online. Nothing changed"},
	} {
		t.Run(c.id+c.models, func(t *testing.T) {
			l := newLaptop(t)
			l.models = c.models
			r := l.run(goodKey+"\n", "keys", "add", "my own", "--model", c.id)
			if r.code != 1 || !strings.Contains(r.err, c.want) || !strings.Contains(r.err, "Nothing changed") {
				t.Errorf("add: %d %q", r.code, r.err)
			}
			if _, err := os.Stat(l.places.KeysFile()); err == nil {
				t.Error("kp kept the key")
			}
			l.run(goodKey+"\n", "keys", "add", "my own")
			if r = l.run("", "keys", "model", "my own", c.id); r.code != 1 || !strings.Contains(r.err, c.want) {
				t.Errorf("model: %d %q", r.code, r.err)
			}
			if _, err := os.Stat(l.places.ModelsFile()); err == nil {
				t.Error("kp wrote models.toml")
			}
		})
	}
	l := newLaptop(t)
	l.models = "http://127.0.0.1:1/none" // no refusal here may need OpenRouter
	if r := l.run("", "keys", "model", "x", "claude sonnet"); r.code != 2 || !strings.Contains(r.err, `"claude sonnet" is not the ID of a model`) {
		t.Errorf("letters: %d %q", r.code, r.err)
	}
	// a course key, before the key is asked for
	for _, name := range []string{"course key", "course key 2"} {
		r := l.run(goodKey+"\n", "keys", "add", name, "--model", "openai/gpt-oss-20b")
		if r.code != 1 || !strings.Contains(r.err, `your key "`+name+`" is a course key, so its agents take the course's model, GLM 5.3 Flash. Nothing changed. To use another model, add a key of your own with it`) {
			t.Errorf("%s: %d %q", name, r.code, r.err)
		}
	}
	if _, err := os.Stat(l.places.KeysFile()); err == nil {
		t.Error("kp kept a course key")
	}
	r := l.run(anthropicKey+"\n", "keys", "add", "claude", "--kind", "anthropic", "--model", "anthropic/claude-sonnet-5.5")
	if r.code != 2 || !strings.Contains(r.err, "--model is for an OpenRouter key") {
		t.Errorf("an Anthropic key: %d %q", r.code, r.err)
	}
	l.run(anthropicKey+"\n", "keys", "add", "claude")
	if r := l.run("", "keys"); !strings.Contains(r.out, "claude         anthropic · sk-ant-…Ab12 · Anthropic accepts it") {
		t.Errorf("an Anthropic key in the list:\n%s", r.out)
	}
	if r := l.run("", "keys", "model", "claude", "anthropic/claude-sonnet-5.5"); r.code != 1 || !strings.Contains(r.err, `your key "claude" is for Anthropic. Only an OpenRouter key takes a model that you choose`) {
		t.Errorf("model of an Anthropic key: %d %q", r.code, r.err)
	}
	if r := l.run(anthropicKey+"\n", "keys", "add", "claude", "--replace", "--model", "anthropic/claude-sonnet-5.5"); r.code != 2 || !strings.Contains(r.err, "--model is for an OpenRouter key") {
		t.Errorf("replace an Anthropic key with a model: %d %q", r.code, r.err)
	}
	if r := l.run(goodKey+"\n", "keys", "add", "claude", "--model", "openai/gpt-oss-20b"); r.code != 2 {
		t.Errorf("an existing Anthropic key: %d %q", r.code, r.err)
	}
	l.models = ""
	// with --model the key is OpenRouter's: another one is refused at the
	// paste, and kp asks nothing about its kind
	r = l.run(anthropicKey+"\n", "keys", "add", "claude 2", "--model", "anthropic/claude-sonnet-5.5")
	if r.code != 1 || !strings.Contains(r.err, "this looks like a key for Anthropic, not for OpenRouter. Nothing changed") {
		t.Errorf("a pasted Anthropic key: %d %q", r.code, r.err)
	}
	r = l.run("xyz-0123456789abcdef0123456789\n", "keys", "add", "other", "--model", "anthropic/claude-sonnet-5.5")
	if r.code != 1 || !strings.Contains(r.err, "OpenRouter does not accept this key") {
		t.Errorf("a key of no known kind: %d %q", r.code, r.err)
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

// openCode is OpenCode's config after a dry start in dir.
func openCode(t *testing.T, l *laptop, dir string) map[string]any {
	t.Helper()
	l.env["KINGO_DRY_RUN"] = "1"
	defer delete(l.env, "KINGO_DRY_RUN")
	if r := l.run("", "kpo", dir); r.code != 0 {
		t.Fatalf("kpo: %d %q", r.code, r.err)
	}
	return readJSON(t, filepath.Join(agentDir(t, l, "opencode"), "opencode.json"))
}

// A start takes the key's model: in Claude Code with where it compacts,
// in OpenCode with the model named for it. Without one, as before.
func TestKcTakesTheKeysModel(t *testing.T) {
	l := newLaptop(t)
	l.run(goodKey+"\n", "keys", "add", "mine")
	dir := newProject(t, l, "practice")
	installed(t, l, "nono", "claude")
	env, settings := startEnv(t, l, dir)
	if settings["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" || !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=200000\n") || strings.Contains(env, "AUTO_COMPACT") {
		t.Errorf("kingo-pod's model: %v\n%s", settings, env)
	}
	if or := openCode(t, l, dir)["providers"].(map[string]any)["openrouter"].(map[string]any); or["models"] != nil {
		t.Errorf("OpenCode names a model of its own: %v", or)
	}

	l.run("", "keys", "model", "mine", "openai/gpt-oss-20b")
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
	l.run("", "keys", "model", "mine", "anthropic/claude-sonnet-5.5")
	if env, _ = startEnv(t, l, dir); !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=200000\n") || !strings.Contains(env, "\nCLAUDE_CODE_AUTO_COMPACT_WINDOW=200000\n") {
		t.Errorf("where it compacts:\n%s", env)
	}
	// OpenCode: the model, the titles' model, and only limit.context of
	// its schema (2.4.3: limit.output keeps OpenCode's 32000)
	conf := openCode(t, l, dir)
	title := conf["agents"].(map[string]any)["title"].(map[string]any)["model"]
	models, _ := conf["providers"].(map[string]any)["openrouter"].(map[string]any)["models"].(map[string]any)
	limit, _ := models["anthropic/claude-sonnet-5.5"].(map[string]any)
	if conf["model"] != "openrouter/anthropic/claude-sonnet-5.5" || title != "openrouter/anthropic/claude-sonnet-5.5" || len(models) != 1 || len(limit) != 1 ||
		limit["limit"].(map[string]any)["context"] != float64(200000) || len(limit["limit"].(map[string]any)) != 1 {
		t.Errorf("OpenCode: %v", conf)
	}
	if r := l.run("", "status"); !strings.Contains(r.out, "  AI         Anthropic: Claude Sonnet 5.5, paid with your key\n") {
		t.Errorf("status:\n%s", r.out)
	}
}

// installCourseWith installs a course whose OpenRouter key has the line
// line, through a course package, as a student does; the project of the
// course takes the course key.
func installCourseWith(t *testing.T, l *laptop, line string) string {
	t.Helper()
	srv := tlsServer(t, l)
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	setKeyLine(t, filepath.Join(l.places.Home, "courses", "abp-fmba-2027"), starterKeyLine, line)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	if r := l.run("", "install", l.tls.URL+"/abp-fmba-2027.kp"); r.code != 0 {
		t.Fatalf("install: %s %s", r.out, r.err)
	}
	return filepath.Join(l.places.Home, "abp-fmba-2027")
}

// A course key takes the model the course names, with its context, and
// the student cannot change it; a key of their own takes theirs, also in
// the course's project, as the refusal advises.
func TestCourseKeyTakesTheCoursesModel(t *testing.T) {
	l := newLaptop(t)
	l.run(goodKey+"\n", "keys", "add", "course key")
	courseDir := installCourseWith(t, l, gptLine)
	installed(t, l, "nono", "claude")
	env, settings := startEnv(t, l, courseDir)
	if settings["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" || !strings.Contains(env, "\nCLAUDE_CODE_MAX_CONTEXT_TOKENS=131072\n") {
		t.Errorf("the course's model: %v\n%s", settings, env)
	}
	// in a project without a course too: the key is the course's
	practice := newProject(t, l, "practice")
	if _, settings := startEnv(t, l, practice); settings["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" {
		t.Errorf("elsewhere: %v", settings)
	}
	want := `kp: your key "course key" is a course key, so its agents take the course's model, openai/gpt-oss-20b. Nothing changed. To use another model, add a key of your own with it, then pick that key for your project in kp projects (Choose its keys): kp keys add <name> --model <ID>` + "\n"
	if r := l.run("", "keys", "model", "course key", "openai/gpt-oss-20b"); r.code != 1 || r.err != want {
		t.Errorf("model: %d %q", r.code, r.err)
	}
	if r := l.run(goodKey+"\n", "keys", "add", "course key", "--replace", "--model", "openai/gpt-oss-20b"); r.code != 1 || r.err != want {
		t.Errorf("add: %d %q", r.code, r.err)
	}
	if r := l.run("", "keys", "model", "course key"); r.code != 0 || r.out != "Your key \"course key\" is a course key. Its agents take the course's model, openai/gpt-oss-20b.\n" {
		t.Errorf("show: %d %q %q", r.code, r.out, r.err)
	}
	// a course key that no project takes: the one course kp installed on
	// this laptop, also beside a teacher's preview
	installCourse(t, l, "", "abp-fmba-2027-preview", "1.0.0", "First version.", nil)
	l.run(goodKey+"\n", "keys", "add", "course key 2")
	if r := l.run("", "keys"); !strings.Contains(r.out, "course key     openrouter · sk-or-v1-…3f9a · model openai/gpt-oss-20b, the course abp-fmba-2027's · ") ||
		!strings.Contains(r.out, "course key 2   openrouter · sk-or-v1-…3f9a · model openai/gpt-oss-20b, the course abp-fmba-2027's · ") {
		t.Errorf("the list:\n%s", r.out)
	}

	// the way the refusal names: a key of one's own, picked for the project
	if r := l.run(goodKey+"\n", "keys", "add", "mine", "--model", "anthropic/claude-sonnet-5.5"); r.code != 0 {
		t.Fatalf("add mine: %q", r.err)
	}
	pickKey(t, l, courseDir, "mine")
	if _, settings := startEnv(t, l, courseDir); settings["ANTHROPIC_MODEL"] != "anthropic/claude-sonnet-5.5" {
		t.Errorf("mine in the course: %v", settings["ANTHROPIC_MODEL"])
	}
	// without a choice, a key of one's own takes the course's model in its
	// project, and kingo-pod's elsewhere
	l.run("", "keys", "model", "mine", "default")
	if _, settings := startEnv(t, l, courseDir); settings["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" {
		t.Errorf("mine without a model, in the course: %v", settings["ANTHROPIC_MODEL"])
	}
	pickKey(t, l, practice, "mine")
	if _, settings := startEnv(t, l, practice); settings["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" {
		t.Errorf("mine without a model, elsewhere: %v", settings["ANTHROPIC_MODEL"])
	}
}

// pickKey gives the project in dir the OpenRouter key name, as kp
// projects → Choose its keys does: Space unticks the course key, Down,
// Space ticks the key, Enter saves.
func pickKey(t *testing.T, l *laptop, dir, name string) {
	t.Helper()
	a, out := l.app()
	list, err := project.Load(l.places.ProjectsFile())
	if err != nil {
		t.Fatal(err)
	}
	f, _ := keys.Load(l.places.KeysFile())
	var p *project.Project
	for i := range list.Projects {
		if list.Projects[i].Dir == dir {
			p = &list.Projects[i]
		}
	}
	var moves strings.Builder
	for _, k := range f.Keys {
		if k.ID() == p.Keys["openrouter"] || k.Name == name {
			moves.WriteString(" ")
		}
		moves.WriteString("\x1b[B")
	}
	a.In = strings.NewReader(moves.String() + "\r")
	if err := a.projectKeys(list, p, f); err != nil || p.Keys["openrouter"] != keys.ID(name) {
		t.Fatalf("pick %s: %v %v\n%s", name, err, p.Keys, out)
	}
}

// One course key for two courses, as kp install offers: each course's
// project takes its course's model.
func TestTwoCoursesOneKey(t *testing.T) {
	l := newLaptop(t)
	a := practice(t, l)
	b := newProject(t, l, "hw3")
	installed(t, l, "nono", "claude")
	installCourse(t, l, a, "course-a", "1.0.0", "First version.", nil)
	setKeyLine(t, filepath.Join(l.places.Courses(), "course-a", "1.0.0"), starterKeyLine, gptLine)
	installCourse(t, l, b, "course-b", "1.0.0", "First version.", nil)
	if _, s := startEnv(t, l, b); s["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" {
		t.Errorf("course-b: %v", s["ANTHROPIC_MODEL"])
	}
	if _, s := startEnv(t, l, a); s["ANTHROPIC_MODEL"] != "openai/gpt-oss-20b" {
		t.Errorf("course-a: %v", s["ANTHROPIC_MODEL"])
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

// kp course build looks the course's model up, and its context; it asks
// again only when they changed since the last build.
func TestCourseBuildChecksTheModel(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	line := starterKeyLine
	for _, c := range []struct{ line, want string }{
		{`openrouter = { for = ["agents"], model = "openai/gpt-oss-20b" }`, "the key openrouter names the model openai/gpt-oss-20b, but not how many tokens it holds"},
		{`openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 150000 }`, "says that openai/gpt-oss-20b holds 150000 tokens, but OpenRouter says it holds 131072. Write context = 131072"},
		{`openrouter = { for = ["agents"], model = "anthropic/claude-sonet-5.5", context = 131072 }`, "Did you mean anthropic/claude-sonnet-5.5?"},
		{`openrouter = { for = ["agents"], model = "tiny/small-8k", context = 100000 }`, "tiny/small-8k holds only 8192 tokens"},
		{`openrouter = { for = ["agents"], model = "keeps/everything", context = 200000 }`, "no provider of keeps/everything at OpenRouter promises to keep nothing of what it gets (zero data retention). The course's key must not send your students' work to a provider that keeps it"},
	} {
		setKeyLine(t, dir, line, c.line)
		line = c.line
		if r := l.run("", "course", "build", dir); r.code != 1 || !strings.Contains(r.err, c.want) {
			t.Errorf("%s: %d %q", c.line, r.code, r.err)
		}
	}
	setKeyLine(t, dir, line, gptLine)
	l.models = "http://127.0.0.1:1/none"
	if r := l.run("", "course", "build", dir); r.code != 1 || !strings.Contains(r.err, "the model of the key openrouter in kingo-pod-course.toml: kp course build looks it up at OpenRouter, which did not answer. Try again when this computer is online") {
		t.Errorf("offline: %d %q", r.code, r.err)
	}
	l.models = ""
	if r := l.run("", "course", "build", dir); r.code != 0 {
		t.Fatalf("a model that holds enough: %d %q", r.code, r.err)
	}
	// offline, the same model and context build without OpenRouter
	l.models = "http://127.0.0.1:1/none"
	setVersion(t, dir, "1.1.0", "Again.")
	if r := l.run("", "course", "build", dir); r.code != 0 {
		t.Errorf("unchanged, offline: %d %q", r.code, r.err)
	}
	setKeyLine(t, dir, gptLine, strings.Replace(gptLine, "131072", "100000", 1))
	// what this computer can check comes first: the version
	if r := l.run("", "course", "build", dir); r.code != 1 || !strings.Contains(r.err, "Raise the version") {
		t.Errorf("the same version: %d %q", r.code, r.err)
	}
	setVersion(t, dir, "1.2.0", "Less context.")
	if r := l.run("", "course", "build", dir); r.code != 1 || !strings.Contains(r.err, "which did not answer") {
		t.Errorf("changed, offline: %d %q", r.code, r.err)
	}
}

// The starter of a course names kingo-pod's model as agent.ModelName does.
func TestStarterNamesTheModel(t *testing.T) {
	if !strings.Contains(course.Starter("abp-fmba-2027", 2027)[course.SpecFile], "the agents take "+agent.ModelName+".") {
		t.Errorf("the starter does not name %s", agent.ModelName)
	}
}

// Keys that came or went while kp asked OpenRouter: kp stops, and asks
// no question for nothing.
func TestKeysAddChangedMeanwhile(t *testing.T) {
	l := newLaptop(t)
	l.lookup = func() { l.run(goodKey+"\n", "keys", "add", "mine") }
	r := l.run(goodKey+"\n", "keys", "add", "mine", "--model", "openai/gpt-oss-20b")
	if r.code != 1 || !strings.Contains(r.err, `your keys changed while kingo-pod asked OpenRouter. Nothing changed. Run it again: kp keys add "mine" --model openai/gpt-oss-20b`) {
		t.Errorf("%d %q", r.code, r.err)
	}
	if len(choices(t, l)) != 0 {
		t.Errorf("chosen %v", choices(t, l))
	}
}

// kp status names the model also where kpc asks which key: the course's
// in its project.
func TestStatusModelWithoutOneKey(t *testing.T) {
	l := newLaptop(t)
	dir := newProject(t, l, "practice") // no key yet: the project has none
	installCourse(t, l, dir, "abp-fmba-2027", "1.0.0", "First version.", nil)
	setKeyLine(t, filepath.Join(l.places.Courses(), "abp-fmba-2027", "1.0.0"), starterKeyLine, gptLine)
	l.run(goodKey+"\n", "keys", "add", "mine")
	l.run(goodKey+"\n", "keys", "add", "other")
	l.cwd = dir
	if r := l.run("", "status"); !strings.Contains(r.out, "  AI         openai/gpt-oss-20b, paid with your key\n") {
		t.Errorf("status:\n%s", r.out)
	}
}

// A models.toml kp cannot read: every place says so, none takes another
// model.
func TestBrokenModelsFile(t *testing.T) {
	l := newLaptop(t)
	l.run(goodKey+"\n", "keys", "add", "mine")
	dir := newProject(t, l, "practice")
	installed(t, l, "nono", "claude")
	os.WriteFile(l.places.ModelsFile(), []byte("[key.mine\n"), 0o600)
	cannot := "kingo-pod cannot read the models of your keys (~/.config/kingo-pod/models.toml): there is a mistake in it"
	if r := l.run("", "kpc", dir); r.code != 1 || !strings.Contains(r.err, cannot) {
		t.Errorf("kpc: %d %q", r.code, r.err)
	}
	if r := l.run("", "keys", "model", "mine", "openai/gpt-oss-20b"); r.code != 1 || !strings.Contains(r.err, cannot) {
		t.Errorf("keys model: %d %q", r.code, r.err)
	}
	if r := l.run("", "keys"); !strings.Contains(r.err, cannot) || !strings.Contains(r.out, " · model unknown: kingo-pod cannot read models.toml · ") {
		t.Errorf("keys: %q %q", r.out, r.err)
	}
	l.cwd = dir
	if r := l.run("", "status"); !strings.Contains(r.out, cannot) || !strings.Contains(r.out, "  AI         the model that models.toml names, which kingo-pod cannot read, paid with your key\n") {
		t.Errorf("status:\n%s", r.out)
	}
}

// kp keys model's question takes only an ID, default or nothing.
func TestModelAnswer(t *testing.T) {
	for in, ok := range map[string]bool{"": true, " default ": true, "openai/gpt-oss-20b ": true, "gpt oss": false, "claude": false} {
		if err := modelAnswer(in); (err == nil) != ok {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// The model of the course as the start takes the course: a version older
// than the project's does not count, so neither does its model.
func TestKcModelOfTheCourseItTakes(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	installCourse(t, l, dir, "abp-fmba-2027", "1.1.0", "Second version.", nil)
	startEnv(t, l, dir)
	os.RemoveAll(filepath.Join(l.places.Courses(), "abp-fmba-2027", "1.1.0"))
	installCourse(t, l, dir, "abp-fmba-2027", "1.0.0", "First version.", nil)
	setKeyLine(t, filepath.Join(l.places.Courses(), "abp-fmba-2027", "1.0.0"), starterKeyLine, gptLine)
	if _, s := startEnv(t, l, dir); s["ANTHROPIC_MODEL"] != "z-ai/glm-5.3-flash" {
		t.Errorf("the model of a version the project is past: %v", s["ANTHROPIC_MODEL"])
	}
}

// For a model that no provider keeps nothing of, kp keys says so, and
// takes it: the student's own key pays.
func TestKeysModelThatKeeps(t *testing.T) {
	l := newLaptop(t)
	r := l.run(goodKey+"\n", "keys", "add", "mine", "--model", "keeps/everything")
	note := "  The providers of Keeps Everything at OpenRouter may keep what your agent sends: none of them promises to keep nothing.\n"
	if r.code != 0 || !strings.Contains(r.out, note) {
		t.Errorf("add: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys", "model", "mine", "openai/gpt-oss-20b"); r.code != 0 || strings.Contains(r.out, "may keep") {
		t.Errorf("a model that keeps nothing: %q", r.out)
	}
	if r := l.run("", "keys", "model", "mine", "keeps/everything"); r.code != 0 || !strings.Contains(r.out, note) {
		t.Errorf("model: %q", r.out)
	}
	l.zdr = "http://127.0.0.1:1/none"
	if r := l.run("", "keys", "model", "mine", "openai/gpt-oss-20b"); r.code != 0 || !strings.Contains(r.out, "kingo-pod could not ask OpenRouter whether the providers of OpenAI: gpt-oss-20b keep what your agent sends") {
		t.Errorf("offline: %q", r.out)
	}
}

// A models.toml kp cannot read stops only a start with a key of one's own;
// with a course key or an Anthropic key the agent starts, with one line.
func TestBrokenModelsFileStopsOnlyOwnKeys(t *testing.T) {
	cannot := "! kingo-pod cannot read the models of your keys (~/.config/kingo-pod/models.toml)"
	for _, c := range []struct{ name, key string }{{"course key", goodKey}, {"claude", anthropicKey}} {
		l := newLaptop(t)
		l.run(c.key+"\n", "keys", "add", c.name)
		dir := newProject(t, l, "practice")
		installed(t, l, "nono", "claude")
		os.WriteFile(l.places.ModelsFile(), []byte("[key.mine\n"), 0o600)
		if r := l.run("", "kpc", dir); r.code != 0 || strings.Count(r.err, cannot) != 1 {
			t.Errorf("%s: %d %q", c.name, r.code, r.err)
		}
		// nothing to forget for a key that is not OpenRouter's
		if c.name == "claude" {
			if r := l.run("", "keys", "remove", "claude", "--yes"); r.code != 0 || strings.Contains(r.err, "could not forget") {
				t.Errorf("remove: %d %q", r.code, r.err)
			}
		}
	}
}

// kp keys offers a model to choose only where one can be chosen.
func TestKeyActions(t *testing.T) {
	has := func(km keyModel) bool {
		return slices.ContainsFunc(keyActions(km), func(c choice) bool { return c.value == "model" })
	}
	if has(keyModel{From: fromCourse, Course: "abp-fmba-2027"}) || has(keyModel{}) {
		t.Error("a model to choose for a course key or an Anthropic key")
	}
	if !has(keyModel{From: fromKingo}) || !has(keyModel{From: fromChoice}) {
		t.Error("no model to choose for a key of one's own")
	}
}
