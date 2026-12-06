package course

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const good = `title = "Applied Business Projects"
version = "1.2.0"
changes = "Workbook 3 is new."

[keys]
openrouter = { for = ["agents", "langflow"] }
naver = { for = ["n8n"] }

[gitignore]
lines = ["data/raw/", "*.parquet"]
`

func TestParseGood(t *testing.T) {
	s, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Applied Business Projects" || s.Version != "1.2.0" || s.Changes != "Workbook 3 is new." {
		t.Errorf("%+v", s)
	}
	if len(s.Keys) != 2 || len(s.Keys["openrouter"].For) != 2 || s.Keys["naver"].For[0] != "n8n" {
		t.Errorf("keys %+v", s.Keys)
	}
	if len(s.Ignore.Lines) != 2 {
		t.Errorf("lines %v", s.Ignore.Lines)
	}
}

// The course's key may name the model of its agents (part 7q).
func TestParseModel(t *testing.T) {
	s, err := Parse([]byte(strings.Replace(good, `openrouter = { for = ["agents", "langflow"] }`, `openrouter = { for = ["agents", "langflow"], model = "openai/gpt-oss-20b", context = 131072 }`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if use := s.Keys["openrouter"]; use.Model != "openai/gpt-oss-20b" || use.Context != 131072 {
		t.Errorf("%+v", use)
	}
}

func TestStarterIsGood(t *testing.T) {
	files := Starter("abp-fmba-2027", 2026)
	s, err := Parse([]byte(files[SpecFile]))
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "abp-fmba-2027" || s.Version != "1.0.0" || s.Keys["openrouter"].For[0] != "agents" {
		t.Errorf("%+v", s)
	}
	for name, text := range files {
		if strings.Contains(text, "NAME") {
			t.Errorf("%s still says NAME", name)
		}
		if top := strings.Split(name, "/")[0]; name != SpecFile && !contains(Folders, top) {
			t.Errorf("%s is not in a course folder", name)
		}
	}
	if !strings.Contains(files[SpecFile], "# port-offset = 2028\n") || !strings.Contains(files[SpecFile], "Langflow then answers on 7860 + 2028 = 9888") ||
		!strings.Contains(files[SpecFile], "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n") ||
		!strings.Contains(files[SpecFile], "# [reset]\n# parts = [\"n8n\", \"langflow\", \"course-data\"]\n") ||
		!strings.Contains(files[SpecFile], "# [commands]\n# check = { run = \"commands/check.sh\", about = \"check your answers\" }\n") {
		t.Errorf("kingo-pod-course.toml does not say what comes later")
	}
	// no year in the name: the year kingo course new runs in
	if text := Starter("om", 2030)[SpecFile]; !strings.Contains(text, "# port-offset = 2045\n") {
		t.Errorf("om in 2030: %s", text)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Each error names its line, so that a teacher finds it.
func TestParseErrors(t *testing.T) {
	head := "title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n"
	cases := []struct{ doc, want string }{
		{"title = \"ABP\"\nversion = \"1.0\"\nchanges = \"New.\"\n", `on line 2 of kingo-pod-course.toml, the version "1.0" is not a version`},
		{"title = \"ABP\"\nchanges = \"New.\"\n", "in kingo-pod-course.toml, the version is missing"},
		{"title = \"ABP\"\nversion = \"v1.0.0\"\nchanges = \"New.\"\n", `on line 2 of kingo-pod-course.toml, the version "v1.0.0"`},
		{"title = \"\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "on line 1 of kingo-pod-course.toml, the title is missing"},
		{"version = \"1.0.0\"\nchanges = \"New.\"\n", "in kingo-pod-course.toml, the title is missing"},
		{head + "titel = \"x\"\n", `on line 4 of kingo-pod-course.toml, kingo-pod does not know "titel". Check how it is spelled.`},
		// the course's commands (part 4i)
		{"title = \"ABP\" \nversion = \"1.0.0\"\nchanges = \"New.\"\n\n[commands]\nletters = \"x\"\n", `on line 6 of kingo-pod-course.toml, write [commands] letters like this: letters = { run = "commands/letters.sh", about = "what it does" }`},
		{head + "[commands]\nMail = { run = \"commands/m.sh\", about = \"x\" }\n", `on line 5 of kingo-pod-course.toml, "Mail" cannot be the name of a command`},
		{head + "[commands]\nletters- = { run = \"commands/m.sh\", about = \"x\" }\n", `on line 5 of kingo-pod-course.toml, "letters-" cannot be the name of a command`},
		{head + "[commands]\nup = { run = \"commands/up.sh\", about = \"x\" }\n", `on line 5 of kingo-pod-course.toml, "up" is a command of kingo-pod itself: kp up.`},
		{head + "[commands]\nletters = { about = \"x\" }\n", "on line 5 of kingo-pod-course.toml, say which file the command letters runs"},
		{head + "[commands]\nletters = { run = \"letters.sh\", about = \"x\" }\n", `on line 5 of kingo-pod-course.toml, the command letters runs "letters.sh", but run must name a file in commands/`},
		{head + "[commands]\nletters = { run = \"commands/../x.sh\", about = \"x\" }\n", "must name a file in commands/"},
		{head + "[commands]\nletters = { run = \"commands/.letters.sh\", about = \"x\" }\n", "must name a file in commands/"},
		{head + "[commands]\nletters = { run = \"commands\", about = \"x\" }\n", "must name a file in commands/"},
		{head + "[commands]\nletters = { run = \"commands/letters.sh\" }\n", "on line 5 of kingo-pod-course.toml, the about line of the command letters is missing. Write one line on what the command does"},
		{head + "[commands.letters]\nrun = \"commands/letters.sh\"\nabout = \"x\"\nshell = \"bash\"\n", `on line 7 of kingo-pod-course.toml, kingo-pod does not know "commands.letters.shell"`},
		// the apps (plan of step 4)
		{head + "[apps]\non = [\"n8n\"]\n", "on line 4 of kingo-pod-course.toml, from is missing in [apps]"},
		{head + "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", "on line 4 of kingo-pod-course.toml, a course with apps needs a port-offset"},
		{head + "port-offset = 30000\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", "on line 4 of kingo-pod-course.toml, a course with apps needs a port-offset from 1 to 23789"},
		{head + "port-offset = 2028\n[apps]\non = [\"postgres\"]\nfrom = \"2.0.0\"\n", "on line 6 of kingo-pod-course.toml, on in [apps] names \"postgres\", but PostgreSQL always comes along"},
		{head + "port-offset = 2028\n[apps]\non = [\"superset\"]\nfrom = \"2.0.0\"\n", `on line 6 of kingo-pod-course.toml, on in [apps] names the app "superset", but the app versions of kingo-pod 2.0.0 have no such app. They have "n8n", "langflow"`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\", \"n8n\"]\nfrom = \"2.0.0\"\n", `on line 6 of kingo-pod-course.toml, on in [apps] names "n8n" twice`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\nvariants = { jupyter = \"ml\" }\n", `on line 8 of kingo-pod-course.toml, variants in [apps] chooses a variant of "jupyter", but on does not name that app`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\nvariants = { n8n = \"ml\" }\n", `on line 8 of kingo-pod-course.toml, variants in [apps] chooses the variant "ml" of "n8n", but the app versions of kingo-pod 2.0.0 have no variants of that app`},
		{head + "port-offset = 2028\n[apps]\non = [\"jupyter\"]\nfrom = \"2.0.0\"\nvariants = { jupyter = \"gpu\" }\n", `on line 8 of kingo-pod-course.toml, variants in [apps] chooses the variant "gpu" of "jupyter", but the app versions of kingo-pod 2.0.0 have only "ml"`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nmore = [\"langflow\"]\nfrom = \"2.0.0\"\n", "on line 7 of kingo-pod-course.toml, [apps] more comes with a later kingo-pod"},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0\"\n", `on line 7 of kingo-pod-course.toml, from in [apps] says "2.0", which is not a version of kingo-pod`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"9.0.0\"\n", "on line 7 of kingo-pod-course.toml, from in [apps] names the app versions of kingo-pod 9.0.0, but this kingo-pod does not know them. It knows those of kingo-pod 2.0.0"},
		// a later set may bring an app this kingo does not know: newer kingo
		{head + "port-offset = 2028\n[apps]\non = [\"jupyter\"]\nfrom = \"9.0.0\"\n", "on line 7 of kingo-pod-course.toml, from in [apps] names the app versions of kingo-pod 9.0.0"},
		{head + "[apps]\nfrom = \"2.0.0\"\n", "on line 5 of kingo-pod-course.toml, [apps] has from, but it names no apps"},
		// what the beginning offers (part 4g)
		{head + "[reset]\nparts = []\n", "on line 4 of kingo-pod-course.toml, the course has [reset], but a course without apps has nothing to start anew"},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n[reset]\nparts = [\"everything\"]\n", `on line 9 of kingo-pod-course.toml, parts in [reset] names "everything", but "everything" is always there`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n[reset]\nparts = [\"langflow\"]\n", `on line 9 of kingo-pod-course.toml, parts in [reset] names "langflow", which is not a part of this course. It may name "n8n", "course-data"`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n[reset]\nparts = [\"n8n\", \"n8n\"]\n", `on line 9 of kingo-pod-course.toml, parts in [reset] names "n8n" twice`},
		{"title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n[keys]\nopenrouter = { for = [\"agents\"], name = \"x\" }\n", `on line 5 of kingo-pod-course.toml, kingo-pod does not know "keys.openrouter.name"`},
		{"title = \"ABP\u202egnp.exe\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "on line 1 of kingo-pod-course.toml, the title holds a character that does not show"},
		{"title = \"ABP \\u001b[2J\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "on line 1 of kingo-pod-course.toml, the title holds a character that does not show"},
		{"title = \"" + strings.Repeat("a", 81) + "\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "on line 1 of kingo-pod-course.toml, the title is longer than 80 characters"},
		{"title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"\"\"\nNew.\nAnd more.\"\"\"\n", "on line 3 of kingo-pod-course.toml, the sentence in changes holds a character that does not show"},
		{"title = \"ABP\"\nversion = \"1.0.0\"\n", "in kingo-pod-course.toml, the sentence in changes is missing. Write one sentence"},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"] }\nnaver = { for = [\"agents\"] }\n", "on line 7 of kingo-pod-course.toml, kingo-pod cannot give a key of the kind naver to the agents yet. It can give them keys of these kinds: openrouter, anthropic"},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\", \"agents\"] }\n", `on line 6 of kingo-pod-course.toml, the key openrouter names "agents" twice`},
		{head + "\n[keys]\nopenrouter = { for = [\"chat\"] }\n", `on line 6 of kingo-pod-course.toml, the key openrouter is for "chat", which kingo-pod does not know. A key can be for one of these: "agents", "langflow", "n8n"`},
		{head + "\n[keys]\nopenrouter = {}\n", "on line 6 of kingo-pod-course.toml, say who uses the key openrouter"},
		// the model of the course's key (part 7q)
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"], context = 131072 }\n", `on line 6 of kingo-pod-course.toml, the key openrouter names a context but no model`},
		{head + "\n[keys]\nnaver = { for = [\"n8n\"], model = \"openai/gpt-oss-20b\", context = 131072 }\n", "on line 6 of kingo-pod-course.toml, only the key openrouter can name a model for the agents, not the key naver"},
		{head + "\n[keys]\nopenrouter = { for = [\"n8n\"], model = \"openai/gpt-oss-20b\", context = 131072 }\n", `on line 6 of kingo-pod-course.toml, the key openrouter names a model for the agents, but it is not for the agents`},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"], model = \"gpt oss\", context = 131072 }\n", `on line 6 of kingo-pod-course.toml, "gpt oss" is not the ID of a model`},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"], model = \"openai/gpt-oss-20b\", context = 8192 }\n", "on line 6 of kingo-pod-course.toml, the context of the model openai/gpt-oss-20b must be between 100000 and 10000000 tokens, not 8192"},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"], model = \"openai/gpt-oss-20b\", context = 20000000 }\n", "must be between 100000 and 10000000 tokens, not 20000000"},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"], model = \"openai/gpt-oss-20b\" }\n", "on line 6 of kingo-pod-course.toml, the key openrouter names the model openai/gpt-oss-20b, but not how many tokens it holds. Write it beside the model, such as context = 131072"},
		{head + "\n[keys]\nOpenRouter = { for = [\"n8n\"] }\n", `on line 6 of kingo-pod-course.toml, "OpenRouter" cannot name a kind of key`},
		{head + "\n[keys.openrouter]\nfor = [\"chat\"]\n", `on line 6 of kingo-pod-course.toml, the key openrouter is for "chat"`},
		{head + "\n[gitignore]\nlines = [\"data/\", \"!.env\"]\n", `on line 6 of kingo-pod-course.toml, the line "!.env" in [gitignore] starts with !`},
		{head + "\n[gitignore]\nlines = [\"  !.env\"]\n", "starts with !"},
		{head + "\n[gitignore]\nlines = [\"\"]\n", "on line 6 of kingo-pod-course.toml, [gitignore] has an empty line"},
		{head + "\n[gitignore]\nlines = [\"# kingo-pod: end\"]\n", `on line 6 of kingo-pod-course.toml, the line "# kingo-pod: end" in [gitignore] starts like the lines that kingo-pod marks as its own`},
		{head + "\n[gitignore]\nlines = [\"a\\nb\"]\n", "on line 6 of kingo-pod-course.toml, the line \"a\\nb\" in [gitignore] holds a character that does not show"},
		{"title = \"ABP\nversion = \"1.0.0\"\n", "on line 1 of kingo-pod-course.toml, kingo-pod cannot read this line."},
		{"title = 3\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "on line 1 of kingo-pod-course.toml, the value of title has the wrong kind."},
		{head + "title = \"again\"\n", "on line 4 of kingo-pod-course.toml, "},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.doc))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q:\n got %v\nwant …%s…", c.doc, err, c.want)
		}
	}
}

// A field this kingo does not know is a LaterError, so that a student's
// kingo can say "needs a newer kingo".
func TestLaterError(t *testing.T) {
	_, err := Parse([]byte("title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\nport-offset = 2028\n[apps]\non = [\"n8n\"]\nmore = [\"langflow\"]\nfrom = \"2.0.0\"\n"))
	var later *LaterError
	if !errors.As(err, &later) || !later.Known || later.Field != "[apps] more" || later.Line != 7 {
		t.Errorf("%#v", err)
	}
	_, err = Parse([]byte("title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\nquiz = true\n"))
	if !errors.As(err, &later) || later.Known || later.Field != "quiz" {
		t.Errorf("%#v", err)
	}
}

func TestCheckName(t *testing.T) {
	for _, name := range []string{"abp-fmba-2027", "ab", "x1", "om-2027-spring", strings.Repeat("a", 28)} {
		if err := CheckName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", "a", "ABP", "Abp", "-ab", "ab-", "1abc", "ab--c", "abp-preview", "a b", "a_b", "a.b",
		"ü-kurs", strings.Repeat("a", 29), "..", "a/b"} {
		if err := CheckName(name); err == nil || !strings.Contains(err.Error(), "An example is abp-fmba-2027") {
			t.Errorf("%q: %v", name, err)
		}
	}
	// kingo abp-fmba-2027 mail: no course is called like a command of kingo
	for _, name := range []string{"status", "kpc", "listen-check"} {
		if err := CheckName(name); err == nil || !strings.Contains(err.Error(), "kingo-pod has a command of that name") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestLoad(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "abp-fmba-2027")
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "has no kingo-pod-course.toml") {
		t.Errorf("no file: %v", err)
	}
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, SpecFile), []byte(good), 0o644)
	c, err := Load(dir)
	if err != nil || c.Name != "abp-fmba-2027" || c.Dir != dir || c.Title != "Applied Business Projects" {
		t.Fatalf("%+v %v", c, err)
	}
	bad := filepath.Join(root, "ABP")
	os.MkdirAll(bad, 0o755)
	os.WriteFile(filepath.Join(bad, SpecFile), []byte(good), 0o644)
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "cannot be the name of a course") {
		t.Errorf("bad name: %v", err)
	}
}

func TestNew(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "courses", "abp-fmba-2027")
	if err := New(dir, 2026); err != nil {
		t.Fatal(err)
	}
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "abp-fmba-2027" {
		t.Errorf("name %q", c.Name)
	}
	for name := range Starter(c.Name, 2026) {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v %v", name, fi, err)
		}
	}

	// never over a teacher's work
	os.WriteFile(filepath.Join(dir, SpecFile), []byte("mine"), 0o644)
	if err := New(dir, 2026); err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Errorf("again: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, SpecFile)); string(data) != "mine" {
		t.Errorf("New wrote over the teacher's file: %q", data)
	}
	file := filepath.Join(root, "om-2027")
	os.WriteFile(file, []byte("x"), 0o644)
	if err := New(file, 2026); err == nil || !strings.Contains(err.Error(), "is a file") {
		t.Errorf("file: %v", err)
	}
	empty := filepath.Join(root, "om-2028")
	os.Mkdir(empty, 0o755)
	if err := New(empty, 2026); err != nil {
		t.Errorf("empty folder: %v", err)
	}
	if err := New(filepath.Join(root, "OM"), 2026); err == nil {
		t.Error("New took a bad name")
	}
	if _, err := os.Stat(filepath.Join(root, "OM")); err == nil {
		t.Error("New made a folder with a bad name")
	}
}

// A course has at most MaxCommands commands.
func TestTooManyCommands(t *testing.T) {
	doc := "title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n[commands]\n"
	for i := 0; i <= MaxCommands; i++ {
		doc += fmt.Sprintf("c%d = { run = \"commands/c%d.sh\", about = \"x\" }\n", i, i)
	}
	if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "on line 4 of kingo-pod-course.toml, [commands] names more than 20 commands") {
		t.Errorf("%v", err)
	}
}
