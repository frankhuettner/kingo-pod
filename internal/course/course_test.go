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
		!strings.Contains(files[SpecFile], "# [commands]\n# mail = { run = \"commands/mail.sh\", about = \"check the course mailbox\" }\n") {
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
		{"title = \"ABP\"\nversion = \"1.0\"\nchanges = \"New.\"\n", `line 2: version "1.0" is not a version`},
		{"title = \"ABP\"\nchanges = \"New.\"\n", "kingo-pod-course.toml: version: missing"},
		{"title = \"ABP\"\nversion = \"v1.0.0\"\nchanges = \"New.\"\n", `line 2: version "v1.0.0"`},
		{"title = \"\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "line 1: title: missing"},
		{"version = \"1.0.0\"\nchanges = \"New.\"\n", "kingo-pod-course.toml: title: missing"},
		{head + "titel = \"x\"\n", `line 4: kingo-pod does not know "titel"`},
		// the course's commands (part 4i)
		{"title = \"ABP\" \nversion = \"1.0.0\"\nchanges = \"New.\"\n\n[commands]\nmail = \"x\"\n", `line 6: [commands] mail: write it as mail = { run = "commands/mail.sh", about = "what it does" }`},
		{head + "[commands]\nMail = { run = \"commands/m.sh\", about = \"x\" }\n", `line 5: [commands] "Mail" cannot be the name of a command`},
		{head + "[commands]\nmail- = { run = \"commands/m.sh\", about = \"x\" }\n", `line 5: [commands] "mail-" cannot be the name of a command`},
		{head + "[commands]\nup = { run = \"commands/up.sh\", about = \"x\" }\n", `line 5: [commands] "up" is a command of kingo-pod itself (kp up)`},
		{head + "[commands]\nmail = { about = \"x\" }\n", "line 5: [commands] mail: say which file it runs"},
		{head + "[commands]\nmail = { run = \"mail.sh\", about = \"x\" }\n", `line 5: [commands] mail: run = "mail.sh" must name a file in commands/`},
		{head + "[commands]\nmail = { run = \"commands/../x.sh\", about = \"x\" }\n", "must name a file in commands/"},
		{head + "[commands]\nmail = { run = \"commands/.mail.sh\", about = \"x\" }\n", "must name a file in commands/"},
		{head + "[commands]\nmail = { run = \"commands\", about = \"x\" }\n", "must name a file in commands/"},
		{head + "[commands]\nmail = { run = \"commands/mail.sh\" }\n", "line 5: [commands] mail: about: missing. Write one line on what it does"},
		{head + "[commands.mail]\nrun = \"commands/mail.sh\"\nabout = \"x\"\nshell = \"bash\"\n", `line 7: kingo-pod does not know "commands.mail.shell"`},
		// the apps (plan of step 4)
		{head + "[apps]\non = [\"n8n\"]\n", "line 4: [apps]: from is missing"},
		{head + "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", "line 4: port-offset: a course with apps needs one"},
		{head + "port-offset = 30000\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", "line 4: port-offset: a course with apps needs one from 1 to 24907"},
		{head + "port-offset = 2028\n[apps]\non = [\"postgres\"]\nfrom = \"2.0.0\"\n", "line 6: [apps] on: PostgreSQL always comes along"},
		{head + "port-offset = 2028\n[apps]\non = [\"jupyter\"]\nfrom = \"2.0.0\"\n", `line 6: [apps] on: the app versions of kingo-pod 2.0.0 have no app "jupyter"; they have "n8n", "langflow"`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\", \"n8n\"]\nfrom = \"2.0.0\"\n", `line 6: [apps] on: "n8n" twice`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nmore = [\"langflow\"]\nfrom = \"2.0.0\"\n", "line 7: [apps] more comes with a later kingo-pod"},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0\"\n", `line 7: [apps] from: "2.0" is not a kp version`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"9.0.0\"\n", "line 7: [apps] from: this kingo-pod does not know the app versions of kingo-pod 9.0.0; it knows 2.0.0"},
		// a later set may bring an app this kingo does not know: newer kingo
		{head + "port-offset = 2028\n[apps]\non = [\"jupyter\"]\nfrom = \"9.0.0\"\n", "line 7: [apps] from: this kingo-pod does not know the app versions of kingo-pod 9.0.0"},
		{head + "[apps]\nfrom = \"2.0.0\"\n", "line 5: [apps]: from without apps"},
		// what the beginning offers (part 4g)
		{head + "[reset]\nparts = []\n", "line 4: [reset]: a course without apps has nothing to start anew"},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n[reset]\nparts = [\"everything\"]\n", `line 9: [reset] parts: "everything" is always there`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n[reset]\nparts = [\"langflow\"]\n", `line 9: [reset] parts: "langflow" is no part of this course. It may name "n8n", "course-data"`},
		{head + "port-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n[reset]\nparts = [\"n8n\", \"n8n\"]\n", `line 9: [reset] parts: "n8n" twice`},
		{"title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n[keys]\nopenrouter = { for = [\"agents\"], name = \"x\" }\n", `line 5: kingo-pod does not know "keys.openrouter.name"`},
		{"title = \"ABP\u202egnp.exe\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "line 1: title: holds a character that does not show"},
		{"title = \"ABP \\u001b[2J\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "line 1: title: holds a character that does not show"},
		{"title = \"" + strings.Repeat("a", 81) + "\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "line 1: title: at most 80 characters"},
		{"title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"\"\"\nNew.\nAnd more.\"\"\"\n", "line 3: changes: holds a character that does not show"},
		{"title = \"ABP\"\nversion = \"1.0.0\"\n", "changes: missing. Write one sentence"},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\"] }\nnaver = { for = [\"agents\"] }\n", "line 7: naver: kingo-pod cannot give a key of this kind to the agents yet; it can for openrouter, anthropic"},
		{head + "\n[keys]\nopenrouter = { for = [\"agents\", \"agents\"] }\n", `line 6: openrouter: "agents" twice`},
		{head + "\n[keys]\nopenrouter = { for = [\"chat\"] }\n", `line 6: openrouter: "chat" is not one of "agents", "langflow", "n8n"`},
		{head + "\n[keys]\nopenrouter = {}\n", "line 6: openrouter: say who uses the key"},
		{head + "\n[keys]\nOpenRouter = { for = [\"n8n\"] }\n", `line 6: "OpenRouter" cannot name a kind of key`},
		{head + "\n[keys.openrouter]\nfor = [\"chat\"]\n", `line 6: openrouter: "chat" is not one of`},
		{head + "\n[gitignore]\nlines = [\"data/\", \"!.env\"]\n", `line 6: [gitignore] lines: "!.env" starts with !`},
		{head + "\n[gitignore]\nlines = [\"  !.env\"]\n", "starts with !"},
		{head + "\n[gitignore]\nlines = [\"\"]\n", "line 6: [gitignore] lines: an empty line"},
		{head + "\n[gitignore]\nlines = [\"# kingo-pod: end\"]\n", `line 6: [gitignore] lines: "# kingo-pod: end": kingo-pod marks its own lines so`},
		{head + "\n[gitignore]\nlines = [\"a\\nb\"]\n", "line 6: [gitignore] lines: \"a\\nb\" holds a character that does not show"},
		{"title = \"ABP\nversion = \"1.0.0\"\n", "line 1: "},
		{"title = 3\nversion = \"1.0.0\"\nchanges = \"New.\"\n", "line 1: title has the wrong kind of value"},
		{head + "title = \"again\"\n", "line 4: "},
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
		if err := CheckName(name); err == nil || !strings.Contains(err.Error(), "For example: abp-fmba-2027") {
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
	if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "line 4: [commands]: at most 20 commands") {
		t.Errorf("%v", err)
	}
}
