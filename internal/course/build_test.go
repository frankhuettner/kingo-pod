package course

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func newCourse(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "abp-fmba-2027")
	if err := New(dir, 2026); err != nil {
		t.Fatal(err)
	}
	return dir
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Only kingo-course.toml and the three folders go into the file; hidden
// files and what else is in the folder stay out, and kingo says so.
func TestCollect(t *testing.T) {
	dir := newCourse(t)
	write(t, dir, "README.md", "for colleagues")
	write(t, dir, "notes/plan.md", "x")
	write(t, dir, ".git/config", "x")
	write(t, dir, ".kingo-pod-built", "x")
	write(t, dir, "abp-fmba-2027.kp", "x")
	write(t, dir, "course-material/.env", "OPENROUTER_API_KEY=x")
	write(t, dir, "course-material/.DS_Store", "x")
	write(t, dir, "ai-skills/.claude/settings.json", "{}")
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for name := range c.Files {
		files = append(files, name)
	}
	slices.Sort(files)
	want := []string{"ai-briefing/about-the-course.md", "ai-skills/find-in-course-material/SKILL.md", "course-material/welcome.md", SpecFile}
	if !slices.Equal(files, want) {
		t.Errorf("files %v\nwant %v", files, want)
	}
	if want := []string{".git/", "README.md", "ai-skills/.claude/", "course-material/.env", "notes/"}; !slices.Equal(c.Left, want) {
		t.Errorf("left %v\nwant %v", c.Left, want)
	}
	if want := []string{"ai-briefing", "ai-skills", "ai-skills/find-in-course-material", "course-material"}; !slices.Equal(c.Dirs, want) {
		t.Errorf("dirs %v", c.Dirs)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(c.Files[SpecFile]) || c.Size == 0 {
		t.Errorf("sum %q size %d", c.Files[SpecFile], c.Size)
	}
}

func TestCollectRefuses(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "keys.toml")
	os.WriteFile(outside, []byte("secret"), 0o600)
	cases := []struct {
		name string
		make func(dir string)
		msg  string
	}{
		{"a link to a file", func(dir string) { os.Symlink(outside, filepath.Join(dir, "course-material", "keys.toml")) },
			"course-material/keys.toml is a link. A course package holds no links"},
		{"a link to a folder", func(dir string) { os.Symlink(filepath.Dir(outside), filepath.Join(dir, "ai-briefing", "more")) },
			"ai-briefing/more is a link"},
		{"a folder that is a link", func(dir string) {
			os.RemoveAll(filepath.Join(dir, "ai-skills"))
			os.Symlink(filepath.Dir(outside), filepath.Join(dir, "ai-skills"))
		}, "ai-skills must be a folder, not a link or a file"},
		{"kingo-pod-course.toml as a link", func(dir string) {
			data, _ := os.ReadFile(filepath.Join(dir, SpecFile))
			other := filepath.Join(filepath.Dir(outside), "spec.toml")
			os.WriteFile(other, data, 0o644)
			os.Remove(filepath.Join(dir, SpecFile))
			os.Symlink(other, filepath.Join(dir, SpecFile))
		}, "kingo-pod-course.toml is a link"},
		{"a pipe", func(dir string) { syscall.Mkfifo(filepath.Join(dir, "course-material", "pipe"), 0o644) },
			"course-material/pipe is no file and no folder"},
		{"kingo-pod's own file", func(dir string) { write(t, dir, "ai-briefing/look-at-pages.md", "x") },
			"ai-briefing/look-at-pages.md is the name of a file kingo-pod writes into each project itself"},
		{"kingo-pod's own skill", func(dir string) { write(t, dir, "ai-skills/write-notes-for-next-session/SKILL.md", "x") },
			"ai-skills/write-notes-for-next-session is the name of a file kingo-pod writes"},
		{"a control character", func(dir string) { write(t, dir, "course-material/a\x1b[2J.md", "x") },
			"holds a character that does not show"},
		{"a backslash", func(dir string) { write(t, dir, `course-material/a\b.md`, "x") }, `holds a \`},
		{"a file for a folder", func(dir string) {
			os.RemoveAll(filepath.Join(dir, "ai-briefing"))
			write(t, dir, "ai-briefing", "x")
		}, "ai-briefing must be a folder"},
		{"a bad version", func(dir string) {
			data, _ := os.ReadFile(filepath.Join(dir, SpecFile))
			os.WriteFile(filepath.Join(dir, SpecFile), []byte(strings.Replace(string(data), `"1.0.0"`, `"1.0"`, 1)), 0o644)
		}, `version "1.0" is not a version`},
	}
	for _, c := range cases {
		dir := newCourse(t)
		c.make(dir)
		if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s:\n got %v\nwant …%s…", c.name, err, c.msg)
		}
	}
}

// Two names that differ only in case are two files on Linux, one on a Mac.
func TestCollectRefusesCase(t *testing.T) {
	dir := newCourse(t)
	write(t, dir, "course-material/Data.csv", "1")
	write(t, dir, "course-material/data.csv", "2")
	if entries, _ := os.ReadDir(filepath.Join(dir, "course-material")); len(entries) != 3 {
		t.Skip("this file system does not tell case apart")
	}
	if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), "would be one file on a Mac") {
		t.Errorf("%v", err)
	}
}

func TestCollectWarnsOfALongBriefing(t *testing.T) {
	dir := newCourse(t)
	write(t, dir, "ai-briefing/long.md", strings.Repeat("x", briefBytes))
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "ai-briefing/ holds 2 files (201 KB)") {
		t.Errorf("%v", c.Warnings)
	}
}

func TestSince(t *testing.T) {
	dir := newCourse(t)
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	added, changed, gone := c.Since(nil)
	if len(added) != 4 || changed != nil || gone != nil {
		t.Errorf("first: %v %v %v", added, changed, gone)
	}
	b := &Built{Files: c.Files}
	write(t, dir, "course-material/workbook.md", "new")
	write(t, dir, "course-material/welcome.md", "changed")
	os.Remove(filepath.Join(dir, "ai-briefing", "about-the-course.md"))
	c, _ = Collect(dir)
	added, changed, gone = c.Since(b)
	if !slices.Equal(added, []string{"course-material/workbook.md"}) || !slices.Equal(changed, []string{"course-material/welcome.md"}) ||
		!slices.Equal(gone, []string{"ai-briefing/about-the-course.md"}) {
		t.Errorf("%v %v %v", added, changed, gone)
	}
}

// A file that changes between the list and the file stops the build.
func TestPackSeesAChange(t *testing.T) {
	c, key := testCourse(t)
	write(t, c.Dir, "course-material/workbook-1.md", "changed")
	out := filepath.Join(t.TempDir(), "abp-fmba-2027.kp")
	if _, err := c.Pack(out, key, ""); err == nil || !strings.Contains(err.Error(), "course-material/workbook-1.md changed while kingo-pod built the package") {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a file anyway")
	}
}

// Copy gives the preview project of kingo course preview the course as a
// student's kingo has it after Unpack: the same files and folders.
func TestCopy(t *testing.T) {
	c, key := testCourse(t)
	write(t, c.Dir, "README.md", "for colleagues")
	write(t, c.Dir, "course-material/.env", "OPENROUTER_API_KEY=x")
	c, err := Collect(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := check(pack(t, c, key, ""), Want{Course: c.Name, Public: key.Public})
	if err != nil {
		t.Fatal(err)
	}
	unpacked := t.TempDir()
	if _, err := f.Unpack(unpacked, ""); err != nil {
		t.Fatal(err)
	}
	copied := t.TempDir()
	if err := c.Copy(copied); err != nil {
		t.Fatal(err)
	}
	if a, b := tree(t, unpacked), tree(t, copied); !slices.Equal(a, b) {
		t.Errorf("unpacked %v\ncopied   %v", a, b)
	}

	write(t, c.Dir, "course-material/workbook-1.md", "changed")
	if err := c.Copy(t.TempDir()); err == nil || !strings.Contains(err.Error(), "course-material/workbook-1.md changed while kingo-pod read it") {
		t.Errorf("%v", err)
	}
}

// tree lists what is in dir: each folder, and each file with its content.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			out = append(out, rel+"/")
			return nil
		}
		data, err := os.ReadFile(p)
		out = append(out, rel+": "+string(data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBuilt(t *testing.T) {
	dir := newCourse(t)
	if b, err := LoadBuilt(dir); b != nil || err != nil {
		t.Fatalf("none yet: %v %v", b, err)
	}
	check, err := NewPasswordCheck("k7mq-x2pd-9hfa-3rtw")
	if err != nil {
		t.Fatal(err)
	}
	want := &Built{Version: "1.2.0", Changes: "Workbook 3 is new.", When: day, Public: "cHVi", Encrypted: true,
		PasswordCheck: check, Files: map[string]string{"course-material/a.md": strings.Repeat("0", 64)}}
	if err := WriteBuilt(dir, want); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, BuiltFile))
	if !strings.HasPrefix(string(data), "# kp course build wrote this file.") || strings.Contains(string(data), "k7mq") {
		t.Errorf("%s", data)
	}
	b, err := LoadBuilt(dir)
	if err != nil || b.Version != "1.2.0" || !b.When.Equal(day) || b.Files["course-material/a.md"] == "" {
		t.Fatalf("%+v %v", b, err)
	}
	if !b.HasPassword("k7mq-x2pd-9hfa-3rtw") || b.HasPassword("k7mq-x2pd-9hfa-3rtx") || b.HasPassword("") {
		t.Error("HasPassword")
	}

	for v, msg := range map[string]string{
		"1.2.0":      "says version 1.2.0, but the version you built before was 1.2.0. Each new package needs a higher version. Raise the version, for example to 1.2.1 for a fix or to 1.3.0 for new material. Then build again",
		"1.1.9":      "the version you built before was 1.2.0. Each new package needs a higher version. Raise the version",
		"1.2.0-rc.1": "the version you built before was 1.2.0",
	} {
		if err := b.CheckVersion(v); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v", v, err)
		}
	}
	if err := b.CheckVersion("1.2.1"); err != nil {
		t.Error(err)
	}
	b.Version = "2.0.0-rc.1"
	if err := b.CheckVersion("2.0.0-rc.1"); err == nil || !strings.Contains(err.Error(), "Raise the version, then build again") {
		t.Errorf("%v", err)
	}

	os.WriteFile(filepath.Join(dir, BuiltFile), []byte("version = 3\n"), 0o644)
	if _, err := LoadBuilt(dir); err == nil || !strings.Contains(err.Error(), "is damaged") {
		t.Errorf("damaged: %v", err)
	}
	os.Remove(filepath.Join(dir, BuiltFile))
	os.Symlink(filepath.Join(t.TempDir(), "x"), filepath.Join(dir, BuiltFile))
	if _, err := LoadBuilt(dir); err == nil || !strings.Contains(err.Error(), "is not a normal file. Maybe it is a link.") {
		t.Errorf("link: %v", err)
	}
}

func TestNewPassword(t *testing.T) {
	a, b := NewPassword(), NewPassword()
	if !regexp.MustCompile(`^[a-km-np-z2-9]{4}(-[a-km-np-z2-9]{4}){3}$`).MatchString(a) || a == b {
		t.Errorf("%q %q", a, b)
	}
	if CheckPassword(a) != nil || CheckPassword("abp2027") == nil || CheckPassword("abp-2027-fmba\u200b") == nil {
		t.Error("CheckPassword")
	}
}

// withApps turns on the starter's apps.
func withApps(t *testing.T, dir string, more string) {
	t.Helper()
	p := filepath.Join(dir, SpecFile)
	data, _ := os.ReadFile(p)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = ", "[apps]\non = [\"n8n\", \"langflow\"]\nfrom = ", 1)
	os.WriteFile(p, []byte(text+more), 0o644)
}

// course-data/ goes into the file, but holds only .sql and .csv files
// (part 4g).
func TestCollectCourseData(t *testing.T) {
	dir := newCourse(t)
	withApps(t, dir, "[reset]\nparts = [\"n8n\", \"course-data\"]\n")
	write(t, dir, "course-data/01-tables.sql", "CREATE TABLE mails (id int);")
	write(t, dir, "course-data/mail.inbox.csv", "id\n1\n")
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Files["course-data/01-tables.sql"] == "" || c.Files["course-data/mail.inbox.csv"] == "" || !slices.Contains(c.Dirs, "course-data") {
		t.Errorf("files %v dirs %v", c.Files, c.Dirs)
	}
	if got := c.ResetParts(true); !slices.Equal(got, []string{"n8n", "course-data"}) {
		t.Errorf("reset parts: %v", got)
	}

	for _, bad := range []struct{ name, msg string }{
		{"course-data/notes.txt", "course-data/notes.txt is neither .sql nor .csv"},
		{"course-data/more/a.sql", "course-data/more is a folder in course-data/, which holds only .sql and .csv files"},
		{"course-data/Mails.csv", "course-data/Mails.csv names no table"},
		{"course-data/a.b.c.csv", "course-data/a.b.c.csv names no table"},
	} {
		dir := newCourse(t)
		withApps(t, dir, "")
		write(t, dir, bad.name, "x")
		if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), bad.msg) {
			t.Errorf("%s: %v", bad.name, err)
		}
	}
	// SQL only: psql would take \c as a command of its own
	dir = newCourse(t)
	withApps(t, dir, "")
	write(t, dir, "course-data/a.sql", "CREATE TABLE a (id int);\n\\c n8n\n")
	if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), `line 2 of course-data/a.sql starts with \, so psql would take it as a command of its own. Course data may hold SQL only`) {
		t.Errorf("psql command: %v", err)
	}
	// without apps no classroom
	dir = newCourse(t)
	write(t, dir, "course-data/a.sql", "x")
	if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), "course-data/ needs apps, because its tables go into the PostgreSQL of the apps") {
		t.Errorf("without apps: %v", err)
	}
	// [reset] names course data the course does not have
	dir = newCourse(t)
	withApps(t, dir, "[reset]\nparts = [\"course-data\"]\n")
	if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), `[reset] parts names "course-data", but course-data/ holds no .sql or .csv file`) {
		t.Errorf("reset without data: %v", err)
	}
}

// Without [reset], the beginning offers every part the course has.
func TestResetParts(t *testing.T) {
	s := Spec{Apps: Apps{On: []string{"n8n", "langflow"}}}
	if got := s.ResetParts(false); !slices.Equal(got, []string{"n8n", "langflow"}) {
		t.Errorf("%v", got)
	}
	if got := s.ResetParts(true); !slices.Equal(got, []string{"n8n", "langflow", "course-data"}) {
		t.Errorf("%v", got)
	}
	s.Reset.Parts = []string{}
	if got := s.ResetParts(true); len(got) != 0 {
		t.Errorf("an empty list: %v", got)
	}
}

func TestCollectTemplates(t *testing.T) {
	const flow = `{"id":"0b9c7f1e-1111-4222-8333-444455556666","name":"Reply","data":{}}`
	dir := newCourse(t)
	withApps(t, dir, "")
	write(t, dir, "app-templates/n8n/triage.json", `{"id":"tpl1","name":"Triage","nodes":[]}`)
	write(t, dir, "app-templates/langflow/reply.json", flow)
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Files["app-templates/n8n/triage.json"] == "" || c.Files["app-templates/langflow/reply.json"] == "" {
		t.Errorf("files %v", c.Files)
	}
	for _, bad := range []struct {
		files map[string]string
		msg   string
	}{
		{map[string]string{"app-templates/mail/x.json": "{}"}, "app-templates/mail is no app kingo-pod puts templates into"},
		{map[string]string{"app-templates/n8n": "{}"}, "app-templates/n8n must be a folder"},
		{map[string]string{"app-templates/n8n/sub/x.json": "{}"}, "app-templates/n8n/sub is a folder in app-templates/n8n/"},
		{map[string]string{"app-templates/n8n/x.txt": "x"}, "app-templates/n8n/x.txt is no .json file"},
		{map[string]string{"app-templates/n8n/x.json": `{"name":"X"}`}, `app-templates/n8n/x.json: it has no "id"`},
		{map[string]string{"app-templates/langflow/x.json": `{"id":"f1","name":"X"}`}, `app-templates/langflow/x.json: its id "f1" is not a UUID`},
		{map[string]string{"app-templates/langflow/x.json": `{"id":"2ed0e1c4-5c9a-5b1e-9f3d-7c1a2b3c4d5e","name":"X"}`}, `app-templates/langflow/x.json: its id "2ed0e1c4-5c9a-5b1e-9f3d-7c1a2b3c4d5e" is a UUID of version 5`},
		{map[string]string{"app-templates/n8n/a.json": `{"id":"t","name":"A"}`, "app-templates/n8n/b.json": `{"id":"t","name":"B"}`},
			"app-templates/n8n/a.json and app-templates/n8n/b.json have the same id t"},
	} {
		dir := newCourse(t)
		withApps(t, dir, "")
		for name, body := range bad.files {
			write(t, dir, name, body)
		}
		if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), bad.msg) {
			t.Errorf("%v: %v", bad.files, err)
		}
	}
	// a template for an app the course does not have
	dir = newCourse(t)
	withApps(t, dir, "")
	write(t, dir, "app-templates/langflow/reply.json", flow)
	spec, _ := os.ReadFile(filepath.Join(dir, SpecFile))
	os.WriteFile(filepath.Join(dir, SpecFile), []byte(strings.Replace(string(spec), `on = ["n8n", "langflow"]`, `on = ["n8n"]`, 1)), 0o644)
	if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), "app-templates/langflow/reply.json is a template for langflow, but on in [apps] of kingo-pod-course.toml does not name langflow") {
		t.Errorf("no langflow: %v", err)
	}
}

// commands/ goes into the file with the course's commands (part 4i): a
// command's file must be in it, and files nothing runs bring a warning.
func TestCollectCommands(t *testing.T) {
	dir := newCourse(t)
	spec := filepath.Join(dir, SpecFile)
	data, _ := os.ReadFile(spec)
	os.WriteFile(spec, append(data, "\n[commands]\nletters = { run = \"commands/letters.sh\", about = \"check the course mailbox\" }\n"...), 0o644)
	if _, err := Collect(dir); err == nil || !strings.Contains(err.Error(), "the command letters in [commands] runs commands/letters.sh, but the course does not hold that file") {
		t.Errorf("without its file: %v", err)
	}
	write(t, dir, "commands/letters.sh", "echo letters\n")
	write(t, dir, "commands/lib/mail.py", "print('mail')\n")
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Files["commands/letters.sh"] == "" || c.Files["commands/lib/mail.py"] == "" || len(c.Warnings) != 0 {
		t.Errorf("files %v, warnings %v", c.Files, c.Warnings)
	}

	// files in commands/ without [commands]: nothing runs them
	os.WriteFile(spec, data, 0o644)
	c, err = Collect(dir)
	if err != nil || len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "commands/ holds files, but [commands] in kingo-pod-course.toml names none") {
		t.Errorf("%v %v", err, c.Warnings)
	}
}
