// Package course is a kingo course: a folder that a teacher fills with
// material, a briefing and skills for the AI and the keys the course needs,
// and then builds into one signed file for the students (Skizze, "Kurs
// machen"; plan of step 3).
package course

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// SpecFile describes the course; it sits at the top of the course folder.
const SpecFile = "kingo-pod-course.toml"

// Folders are what a course brings into each student's project.
var Folders = []string{"course-material", "ai-briefing", "ai-skills"}

// DataFolder holds the course's data for the database classroom, which
// stays out of the project: .sql files kingo runs and .csv files it loads
// into the table of their name, when the apps start the first time and
// when the student starts the course data anew (kingo undo, then the
// beginning; Skizze, "Kurs machen").
const DataFolder = "course-data"

// TemplatesFolder holds the course's templates for the apps, which stay
// out of the project too: app-templates/n8n/*.json and
// app-templates/langflow/*.json, workflows and flows as the apps' APIs
// give them. kingo puts them in at the apps' next start; a new version
// replaces a copy the student did not change, else it comes beside it as
// "… (course v3)" (Skizze, "Kurs machen", Runde 34).
const TemplatesFolder = "app-templates"

// Parts are the folders a course holds.
// And the folders its apps read (apps.App.CourseFolder): mail-case/, the
// case of the mail service (plan of step 6, part 6g).
var Parts = append(slices.Clone(Folders), slices.Concat([]string{DataFolder, TemplatesFolder, CommandsFolder}, apps.CourseFolders())...)

// Targets are who may use a key of the course: the agents, and the apps
// that take keys for models (apps.App.Keys: Langflow and n8n).
var Targets = append([]string{"agents"}, slices.Sorted(slices.Values(apps.KeyApps("")))...)

// later are the parts of kingo-course.toml that a later kingo brings: this
// kingo cannot do them yet (Skizze, "Kurs machen").
var later = map[string]string{
	"apps.more": "[apps] more", // with "+ Choose apps" in kingo apps, put off in part 4b (Frank, 1 Dec)
}

// Spec is what kingo-course.toml says.
type Spec struct {
	Title   string         `toml:"title"`
	Version string         `toml:"version"`
	Changes string         `toml:"changes"` // one sentence, shown when the version arrives
	Keys    map[string]Use `toml:"keys"`    // by kind: "openrouter"
	Ignore  Ignore         `toml:"gitignore"`
	// PortOffset moves the apps' ports: standard + offset (Skizze, "Ports").
	PortOffset int  `toml:"port-offset"`
	Apps       Apps `toml:"apps"`
	// Reset says what kingo undo offers to start anew, at "the beginning".
	Reset Reset `toml:"reset"`
	// Commands are the course's commands for the students' terminal, by
	// name: kingo mail runs commands/mail.sh (part 4i).
	Commands map[string]Command `toml:"commands"`
}

// Reset names the parts the student may start anew (Skizze, Runde 9: "Die
// Teile nennt das Paket, kingo liefert den Ablauf"). "everything" is always
// there. Without [reset], every part the course has.
type Reset struct {
	Parts []string `toml:"parts"`
}

// ResetParts are the parts that can start anew: "n8n", "langflow" and
// "course-data", as many as the course has, unless [reset] names fewer.
// hasData: the course has course data.
func (s Spec) ResetParts(hasData bool) []string {
	if s.Reset.Parts != nil {
		return s.Reset.Parts
	}
	return s.AnewParts(hasData)
}

// AnewParts are all the parts of the course that can start anew: its apps,
// and its course data if it has some (hasData). "the beginning" starts
// them all with "everything".
func (s Spec) AnewParts(hasData bool) []string {
	out := slices.DeleteFunc(slices.Clone(s.Apps.On), func(name string) bool { a, _ := apps.Lookup(name); return a.Anew == "" })
	if hasData {
		out = append(out, DataFolder)
	}
	return out
}

// Apps are the course's apps (plan of step 4). PostgreSQL always comes
// along.
type Apps struct {
	On   []string `toml:"on"`   // start with the course
	From string   `toml:"from"` // the app versions kingo <From> runs
	// Variants chooses an app's variant, by app: jupyter = "ml" (part 6m;
	// apps.App.Variants).
	Variants map[string]string `toml:"variants"`
}

// HasApps reports whether the course has apps.
func (s Spec) HasApps() bool { return len(s.Apps.On) > 0 }

// Use says who uses a key of the course. With the OpenRouter key, the
// course may name the model its agents take (part 7q): Model, such as
// "openai/gpt-oss-20b"; without one, kingo-pod's (agent.Model). Context is
// how many tokens that model holds: a student's kp needs it at each start,
// without asking OpenRouter. kp course build checks both there.
type Use struct {
	For     []string `toml:"for"`
	Model   string   `toml:"model"`
	Context int      `toml:"context"`
}

// Ignore holds the course's lines for each project's .gitignore.
type Ignore struct {
	Lines []string `toml:"lines"`
}

// maxContext is the most tokens a course may say its model holds (kingo
// 1.4, claude_key_context_ok).
const maxContext = 10_000_000

// checkModel says whether the model in the line of the key kind can be
// one: only the OpenRouter key's, for the agents, with an ID OpenRouter
// could have, and with its context, from keys.MinContext to maxContext.
func checkModel(kind string, use Use) error {
	switch {
	case use.Model == "" && use.Context != 0:
		return fmt.Errorf("the key %s names a context but no model. Name the model too, such as model = \"openai/gpt-oss-20b\"", kind)
	case use.Model == "":
		return nil
	case kind != "openrouter":
		return fmt.Errorf("only the key openrouter can name a model for the agents, not the key %s", kind)
	case !slices.Contains(use.For, "agents"):
		return fmt.Errorf(`the key %s names a model for the agents, but it is not for the agents. Add them: for = ["agents", …]`, kind)
	case use.Context == 0:
		return fmt.Errorf("the key %s names the model %s, but not how many tokens it holds. Write it beside the model, such as context = 131072. kp course build checks it at OpenRouter", kind, use.Model)
	case use.Context < keys.MinContext || use.Context > maxContext:
		return fmt.Errorf("the context of the model %s must be between %d and %d tokens, not %d", use.Model, keys.MinContext, maxContext, use.Context)
	}
	return keys.CheckModel(use.Model)
}

// Course is a course folder and what its kingo-course.toml says.
type Course struct {
	Name string // the folder's name (Skizze, Runde 18: "name ist ordner")
	Dir  string
	Spec
}

// Load reads the course in dir.
func Load(dir string) (*Course, error) {
	name := filepath.Base(dir)
	if err := CheckName(name); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, SpecFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s has no %s, so it is no course. Make one with: kp course new <folder>", dir, SpecFile)
	}
	if err != nil {
		return nil, err
	}
	s, err := Parse(data)
	if err != nil {
		return nil, err
	}
	return &Course{Name: name, Dir: dir, Spec: s}, nil
}

// LaterError says that kingo-course.toml holds a part that comes with a
// later kingo (Field: "[apps]"), or one that kingo does not know at all.
// A student's kingo says "needs a newer kingo" for it (plan of step 3).
type LaterError struct {
	Line  int
	Field string
	Known bool   // a part of a later kingo, not a typing slip
	What  string // all of the message after the line, if not the usual one
}

func (e *LaterError) Error() string {
	if e.What != "" {
		return at(e.Line, e.What)
	}
	if e.Known {
		return at(e.Line, fmt.Sprintf("%s comes with a later kingo-pod. This kingo-pod cannot do it yet. Put # in front of its lines for now", e.Field))
	}
	return at(e.Line, fmt.Sprintf("kingo-pod does not know %q. Check how it is spelled. A newer kingo-pod may know it. To get the newest kingo-pod, run: kp update", e.Field))
}

// at puts the file and the line in front of msg: "on line 7 of
// kingo-pod-course.toml, …".
func at(line int, msg string) string {
	if line <= 0 {
		return "in " + SpecFile + ", " + msg
	}
	return fmt.Sprintf("on line %d of %s, %s", line, SpecFile, msg)
}

// Parse reads and checks kingo-course.toml. Each error names its line.
func Parse(data []byte) (Spec, error) {
	var s Spec
	if err := decodeStrict(data, &s); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) && len(strict.Errors) > 0 {
			e := strict.Errors[0]
			row, _ := e.Position()
			field := positions(data).named(row, e.Key())
			name, ok := later[strings.Join(e.Key(), ".")]
			if !ok {
				name, ok = later[e.Key()[0]]
			}
			if ok {
				return s, &LaterError{Line: row, Field: name, Known: true}
			}
			return s, &LaterError{Line: row, Field: field}
		}
		var bad *toml.DecodeError
		if errors.As(err, &bad) {
			row, _ := bad.Position()
			msg := strings.TrimPrefix(bad.Error(), "toml: ")
			switch {
			case strings.HasPrefix(msg, "cannot decode TOML") && len(bad.Key()) == 2 && bad.Key()[0] == "commands":
				name := bad.Key()[1]
				msg = fmt.Sprintf(`write [commands] %s like this: %s = { run = "%s/%s.sh", about = "what it does" }`, name, name, CommandsFolder, name)
			case strings.HasPrefix(msg, "cannot decode TOML") && len(bad.Key()) > 0:
				msg = "the value of " + strings.Join(bad.Key(), ".") + ` has the wrong kind. Text goes in quotes, such as "1.0.0", and a list goes in [ ]`
			default:
				msg = "kingo-pod cannot read this line. The TOML reader says: " + msg
			}
			return s, errors.New(at(row, msg))
		}
		return s, errors.New(at(0, err.Error()))
	}
	lines := positions(data)
	fail := lines.fail

	if err := CheckText(s.Title, 80); err != nil {
		return s, fail("the title "+err.Error(), "title")
	}
	switch {
	case s.Version == "":
		return s, fail(`the version is missing. Write one, for example version = "1.0.0"`, "version")
	case !validVersion(s.Version):
		return s, fail(fmt.Sprintf("the version %q is not a version like 1.0.0 or 1.2.3", s.Version), "version")
	}
	if err := CheckText(s.Changes, 300); err != nil {
		return s, fail("the sentence in changes "+err.Error()+". Write one sentence there on what is new in this version", "changes")
	}

	if len(s.Keys) > 20 {
		return s, fail("[keys] names more than 20 keys. A course may have at most 20", "keys")
	}
	for _, kind := range slices.Sorted(maps.Keys(s.Keys)) {
		use := s.Keys[kind]
		if err := keys.CheckKind(kind); err != nil {
			return s, fail(err.Error(), "keys", kind)
		}
		if len(use.For) == 0 {
			return s, fail(fmt.Sprintf(`say who uses the key %s, for example %s = { for = ["agents"] }`, kind, kind), "keys", kind)
		}
		for i, t := range use.For {
			switch {
			case !slices.Contains(Targets, t):
				return s, fail(fmt.Sprintf("the key %s is for %q, which kingo-pod does not know. A key can be for one of these: %s", kind, t, strings.Join(quoted(Targets), ", ")), "keys", kind, "for")
			case slices.Contains(use.For[:i], t):
				return s, fail(fmt.Sprintf("the key %s names %q twice", kind, t), "keys", kind, "for")
			case t == "agents" && !slices.Contains(keys.ForAgents, kind):
				return s, fail(fmt.Sprintf("kingo-pod cannot give a key of the kind %s to the agents yet. It can give them keys of these kinds: %s", kind, strings.Join(keys.ForAgents, ", ")), "keys", kind, "for")
			}
		}
		if err := checkModel(kind, use); err != nil {
			return s, fail(err.Error(), "keys", kind)
		}
	}

	if err := checkApps(s, lines); err != nil {
		return s, err
	}
	if err := checkReset(s, lines); err != nil {
		return s, err
	}
	if err := checkCommands(s, lines); err != nil {
		return s, err
	}

	if len(s.Ignore.Lines) > 200 {
		return s, fail("[gitignore] has more than 200 lines. It may have at most 200", "gitignore", "lines")
	}
	for _, l := range s.Ignore.Lines {
		switch {
		case strings.TrimSpace(l) == "":
			return s, fail("[gitignore] has an empty line. Take it out", "gitignore", "lines")
		case strings.HasPrefix(strings.TrimSpace(l), "!"):
			return s, fail(fmt.Sprintf("the line %q in [gitignore] starts with !. Such a line would bring files back into git, maybe .env, so kingo-pod does not take it", l), "gitignore", "lines")
		case strings.HasPrefix(strings.TrimSpace(l), "# kingo-pod"):
			return s, fail(fmt.Sprintf("the line %q in [gitignore] starts like the lines that kingo-pod marks as its own. Write it another way", l), "gitignore", "lines")
		case len(l) > 200:
			return s, fail("a line in [gitignore] has more than 200 characters", "gitignore", "lines")
		case strings.ContainsFunc(l, hidden):
			return s, fail(fmt.Sprintf("the line %q in [gitignore] holds a character that does not show, such as a line break", l), "gitignore", "lines")
		}
	}
	return s, nil
}

// checkApps checks [apps] and port-offset. A set of app versions this
// kingo does not know is a LaterError: a student's kingo says "needs a
// newer kingo".
func checkApps(s Spec, lines lineMap) error {
	fail := lines.fail
	if !s.HasApps() {
		if s.Apps.From != "" {
			return fail(`[apps] has from, but it names no apps. Name them, for example on = ["n8n", "langflow"]`, "apps", "from")
		}
		return nil
	}
	// the set first: it says which apps there are
	switch {
	case s.Apps.From == "":
		return fail(fmt.Sprintf(`from is missing in [apps]. It names the app versions that the course runs, for example from = %q`, apps.Latest()), "apps")
	case !validVersion(s.Apps.From):
		return fail(fmt.Sprintf("from in [apps] says %q, which is not a version of kingo-pod like 2.0.0", s.Apps.From), "apps", "from")
	case !apps.HasSet(s.Apps.From):
		return &LaterError{Line: lines.of("apps", "from"), Known: true,
			What: fmt.Sprintf("from in [apps] names the app versions of kingo-pod %s, but this kingo-pod does not know them. It knows those of kingo-pod %s. If you meant a newer kingo-pod, get it with: kp update",
				s.Apps.From, strings.Join(apps.Sets(), ", "))}
	}
	choosable := apps.Choosable(s.Apps.From)
	for i, a := range s.Apps.On {
		switch {
		case a == "postgres":
			return fail(`on in [apps] names "postgres", but PostgreSQL always comes along. Take "postgres" out`, "apps", "on")
		case !slices.Contains(choosable, a):
			return fail(fmt.Sprintf("on in [apps] names the app %q, but the app versions of kingo-pod %s have no such app. They have %s", a, s.Apps.From, strings.Join(quoted(choosable), ", ")), "apps", "on")
		case slices.Contains(s.Apps.On[:i], a):
			return fail(fmt.Sprintf("on in [apps] names %q twice", a), "apps", "on")
		}
	}
	// a variant of an app the course has, which the set has (part 6m)
	for _, a := range slices.Sorted(maps.Keys(s.Apps.Variants)) {
		v, have := s.Apps.Variants[a], apps.VariantsOf(s.Apps.From, a)
		switch {
		case !slices.Contains(s.Apps.On, a):
			return fail(fmt.Sprintf("variants in [apps] chooses a variant of %q, but on does not name that app", a), "apps", "variants")
		case len(have) == 0:
			return fail(fmt.Sprintf("variants in [apps] chooses the variant %q of %q, but the app versions of kingo-pod %s have no variants of that app", v, a, s.Apps.From), "apps", "variants")
		case !slices.Contains(have, v):
			return fail(fmt.Sprintf("variants in [apps] chooses the variant %q of %q, but the app versions of kingo-pod %s have only %s", v, a, s.Apps.From, strings.Join(quoted(have), ", ")), "apps", "variants")
		}
	}
	if s.PortOffset <= 0 || s.PortOffset > apps.MaxOffset {
		where := []string{"port-offset"}
		if s.PortOffset == 0 { // missing: the line of [apps]
			where = []string{"apps"}
		}
		return fail(fmt.Sprintf("a course with apps needs a port-offset from 1 to %d, so that its ports do not meet the ports of other courses. kp course new writes one", apps.MaxOffset), where...)
	}
	return nil
}

// checkReset checks [reset] parts: what the course's apps hold.
func checkReset(s Spec, lines lineMap) error {
	fail := lines.fail
	if s.Reset.Parts == nil {
		return nil
	}
	if !s.HasApps() {
		return fail(`the course has [reset], but a course without apps has nothing to start anew. Take [reset] out, or name the apps in [apps]`, "reset")
	}
	for i, p := range s.Reset.Parts {
		switch {
		case p == "everything":
			return fail(`parts in [reset] names "everything", but "everything" is always there. Take it out`, "reset", "parts")
		case !slices.Contains(s.AnewParts(true), p):
			return fail(fmt.Sprintf("parts in [reset] names %q, which is not a part of this course. It may name %s", p, strings.Join(quoted(s.AnewParts(true)), ", ")), "reset", "parts")
		case slices.Contains(s.Reset.Parts[:i], p):
			return fail(fmt.Sprintf("parts in [reset] names %q twice", p), "reset", "parts")
		}
	}
	return nil
}

// PreviewSuffix names the copy of a course that kingo course preview puts
// into its preview project, and that project: "<course>-preview", so that
// it never touches a real project of the course (Skizze, Runde 34, K;
// Frank, 30 Nov: "preview" rather than "try").
const PreviewSuffix = "-preview"

// IsPreview says whether name is such a copy.
func IsPreview(name string) bool { return strings.HasSuffix(name, PreviewSuffix) }

// CheckName says whether name can be a course's name: a to z, 0 to 9 and
// hyphens, from a letter to a letter or digit, at most 28 characters (plan
// of step 3, gap 1), not ending in -preview, and none of kingo's commands. The first letter gives the
// course's ports (Skizze, "Ports").
func CheckName(name string) error {
	ok := len(name) >= 2 && len(name) <= 28 && name[0] >= 'a' && name[0] <= 'z' &&
		name[len(name)-1] != '-' && !IsPreview(name) && !strings.Contains(name, "--")
	if slices.Contains(KingoCommands, name) {
		// kingo abp-fmba-2027 mail names the course: none is called like a
		// command of kingo (Skizze, "Befehle": "kein Kurs heißt wie ein Befehl")
		return fmt.Errorf("%q cannot be the name of a course, because kingo-pod has a command of that name. Name the folder another way, for example abp-fmba-2027", name)
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			ok = false
		}
	}
	if ok {
		return nil
	}
	return fmt.Errorf("%q cannot be the name of a course. The name of a course is the name of its folder. "+
		"It has 2 to 28 characters: a to z, 0 to 9 and -. It starts with a letter and does not end in -preview. An example is abp-fmba-2027", name)
}

// CheckText says whether s can be a line that kingo shows: not empty, at
// most max characters, and nothing that does not show or that turns text
// around, so that a course cannot hide or fake a part of what kingo says.
// Its error goes after the name of the line: "the title is missing".
func CheckText(s string, max int) error {
	switch {
	case strings.TrimSpace(s) == "":
		return errors.New("is missing")
	case !utf8.ValidString(s):
		return errors.New("is not valid UTF-8 text")
	case utf8.RuneCountInString(s) > max:
		return fmt.Errorf("is longer than %d characters", max)
	case strings.ContainsFunc(s, hidden):
		return errors.New("holds a character that does not show, such as a line break")
	}
	return nil
}

// hidden is a character that does not show as itself in a terminal: a
// control character (line break, escape) or a format character (U+202E
// turns the text after it around).
func hidden(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func quoted(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}

// lineMap knows the line of each key in kingo-course.toml: "title",
// "keys.openrouter", "keys.openrouter.for".
type lineMap map[string]int

// of is the line of the key, or of the nearest table around it.
func (m lineMap) of(key ...string) int {
	for n := len(key); n > 0; n-- {
		if l, ok := m[strings.Join(key[:n], ".")]; ok {
			return l
		}
	}
	return 0
}

// fail is the error msg at the line of the key.
func (m lineMap) fail(msg string, key ...string) error { return errors.New(at(m.of(key...), msg)) }

// named is the full name of the key on line row whose name ends like key.
// go-toml leaves out the key in a table of tables ("keys.name" for
// "keys.openrouter.name").
func (m lineMap) named(row int, key []string) string {
	best := strings.Join(key, ".")
	last := "." + key[len(key)-1]
	for name, l := range m {
		if l == row && strings.HasSuffix(name, last) && len(name) > len(best) {
			best = name
		}
	}
	return best
}

// positions reads where each key stands, with go-toml's parser (the
// decoder knows only where it failed).
func positions(data []byte) lineMap {
	m := lineMap{}
	var p unstable.Parser
	p.Reset(data)
	var table []string
	var add func(prefix []string, n *unstable.Node)
	add = func(prefix []string, n *unstable.Node) {
		key, line := names(&p, n.Key())
		full := slices.Concat(prefix, key)
		for i := range full {
			if _, ok := m[strings.Join(full[:i+1], ".")]; !ok {
				m[strings.Join(full[:i+1], ".")] = line
			}
		}
		if v := n.Value(); v != nil && v.Kind == unstable.InlineTable {
			for c := v.Children(); c.Next(); {
				if c.Node().Kind == unstable.KeyValue {
					add(full, c.Node())
				}
			}
		}
	}
	for p.NextExpression() {
		e := p.Expression()
		switch e.Kind {
		case unstable.Table, unstable.ArrayTable:
			var line int
			table, line = names(&p, e.Key())
			if _, ok := m[strings.Join(table, ".")]; !ok && len(table) > 0 {
				m[strings.Join(table, ".")] = line
			}
		case unstable.KeyValue:
			add(table, e)
		}
	}
	return m
}

// names are the parts of a key and the line it starts on.
func names(p *unstable.Parser, it unstable.Iterator) ([]string, int) {
	var parts []string
	line := 0
	for it.Next() {
		n := it.Node()
		if line == 0 {
			line = p.Shape(n.Raw).Start.Line
		}
		parts = append(parts, string(n.Data))
	}
	return parts, line
}
