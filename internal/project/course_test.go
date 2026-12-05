package project

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

// testCourse unpacks a course as kingo keeps it, in share/courses/<name>/<version>.
type testCourse struct {
	t       *testing.T
	share   string
	written string
}

func newTestCourse(t *testing.T) *testCourse {
	share := t.TempDir()
	return &testCourse{t: t, share: share, written: filepath.Join(share, "written", "id.toml")}
}

// version puts version v of abp-fmba-2027 with files into share and
// returns it as Ensure takes it, New as asked.
func (tc *testCourse) version(v string, isNew bool, files map[string]string) *Course {
	tc.t.Helper()
	dir := filepath.Join(tc.share, "courses", "abp-fmba-2027", v)
	spec := fmt.Sprintf("title = \"Applied Business Projects\"\nversion = %q\nchanges = \"New.\"\n[gitignore]\nlines = [\"data/raw/\"]\n", v)
	files = mapsWith(files, course.SpecFile, spec)
	for name, text := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			tc.t.Fatal(err)
		}
	}
	in, err := course.Installed(filepath.Join(tc.share, "courses"), "abp-fmba-2027")
	if err != nil || in.Spec.Version != v {
		tc.t.Fatalf("%+v %v", in, err)
	}
	return &Course{Name: "abp-fmba-2027", Title: in.Spec.Title, Version: v, Dir: in.Dir,
		Lines: in.Spec.Ignore.Lines, New: isNew, Written: tc.written}
}

func mapsWith(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for a, b := range m {
		out[a] = b
	}
	return out
}

var v1 = map[string]string{
	"course-material/welcome.md":          "# Welcome\n",
	"course-material/old.md":              "old\n",
	"course-material/data/sales.csv":      "month,sales\n",
	"course-material/mine-to-change.md":   "change me\n",
	"ai-briefing/about-the-course.md":     "The course.\n",
	"ai-skills/find-in-material/SKILL.md": "---\nname: find-in-material\ndescription: x\n---\n",
}

func ensureCourse(t *testing.T, dir, id string, c *Course) Result {
	t.Helper()
	res, err := Ensure(dir, id, "", now, c)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestCourseFirstTime(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	res := ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))

	if got := read(t, filepath.Join(dir, "course-material", "data", "sales.csv")); got != "month,sales\n" {
		t.Errorf("sales.csv %q", got)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "course-material", "welcome.md")); fi.Mode().Perm() != 0o444 {
		t.Errorf("course-material is %v, not read only", fi.Mode())
	}
	if got := read(t, filepath.Join(dir, "ai-briefing", "from-kingo-pod", "about-the-course.md")); got != "The course.\n" {
		t.Errorf("briefing %q", got)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "ai-briefing", "from-kingo-pod", "about-the-course.md")); fi.Mode().Perm() != 0o644 {
		t.Errorf("from-kingo-pod is %v", fi.Mode())
	}
	if target, err := os.Readlink(filepath.Join(dir, ".claude", "skills", "find-in-material")); err != nil || !strings.Contains(target, "from-kingo-pod") {
		t.Errorf("the course's skill is not linked for Claude Code: %q %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "kingo-pod-course.toml")); err == nil {
		t.Error("kingo-pod-course.toml in the project")
	}
	if len(res.Placed.Changed) != 6 || len(res.Placed.Saved) != 0 || len(res.Notes) != 0 {
		t.Errorf("%+v", res)
	}

	ignore := read(t, filepath.Join(dir, ".gitignore"))
	if !strings.Contains(ignore, "# from the course abp-fmba-2027:\ndata/raw/\n# kingo-pod's own:\n/course-material/\nAGENTS.md\n") {
		t.Errorf(".gitignore:\n%s", ignore)
	}
	agents := read(t, filepath.Join(dir, "AGENTS.md"))
	for _, want := range []string{
		`for the course "Applied Business Projects" (abp-fmba-2027)`,
		"- `course-material/`: what the course brings",
		"- @ai-briefing/from-kingo-pod/about-the-course.md\n",
		"`from-kingo-pod/` holds what kingo-pod and the course bring",
		"- `kingo-saved/`: files the student had changed",
		"(this file, `course-material/`, `from-kingo-pod/`",
	} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md lacks %q:\n%s", want, agents)
		}
	}
	list, _ := loadWritten(tc.written)
	w := list.Files
	if len(w) != 6 || len(w["course-material/welcome.md"]) != 64 || !slices.Equal(list.Lines, []string{"data/raw/"}) {
		t.Errorf("written %v", w)
	}
}

// Twice the same: nothing changes, nothing is saved.
func TestCourseTwice(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	c := tc.version("1.0.0", true, v1)
	ensureCourse(t, dir, id, c)
	before, _ := os.Stat(tc.written)
	for _, isNew := range []bool{false, true} {
		c.New = isNew
		res := ensureCourse(t, dir, id, c)
		if len(res.Placed.Changed) != 0 || len(res.Notes) != 0 {
			t.Errorf("new %v: %+v", isNew, res)
		}
	}
	if after, _ := os.Stat(tc.written); !after.ModTime().Equal(before.ModTime()) {
		t.Error("kingo-pod wrote the list again")
	}
	if _, err := os.Stat(filepath.Join(dir, SavedDir)); err == nil {
		t.Error("kingo-pod saved something")
	}
}

// A file the student changed goes to kingo-saved/ before kingo replaces
// it; one the student made stays; one the new version lacks goes only if
// unchanged.
func TestCourseNewVersion(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))

	change := func(name, text string) {
		p := filepath.Join(dir, name)
		os.Chmod(p, 0o644)
		os.WriteFile(p, []byte(text), 0o644)
	}
	change("course-material/welcome.md", "# Welcome, with my notes\n")
	change("course-material/old.md", "old, with my notes\n")
	os.WriteFile(filepath.Join(dir, "course-material", "my-plan.md"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(dir, "ai-briefing", "from-kingo-pod", "mine.md"), []byte("mine"), 0o644)

	// a start without a new version: the student's changes stay
	res := ensureCourse(t, dir, id, tc.version("1.0.0", false, v1))
	if len(res.Placed.Changed) != 0 || read(t, filepath.Join(dir, "course-material", "welcome.md")) != "# Welcome, with my notes\n" {
		t.Errorf("same version: %+v", res)
	}

	v2 := map[string]string{
		"course-material/welcome.md":          "# Welcome to 1.1\n",
		"course-material/data/sales.csv":      "month,sales\n",
		"course-material/workbook-2.md":       "# Workbook 2\n",
		"ai-briefing/about-the-course.md":     "The course.\n",
		"ai-skills/find-in-material/SKILL.md": "---\nname: find-in-material\ndescription: x\n---\n",
	} // without old.md and mine-to-change.md
	res = ensureCourse(t, dir, id, tc.version("1.1.0", true, v2))

	stamp := filepath.Join(dir, SavedDir, now.Format("2006-01-02-150405"))
	if got := read(t, filepath.Join(stamp, "course-material", "welcome.md")); got != "# Welcome, with my notes\n" {
		t.Errorf("saved welcome.md: %q", got)
	}
	if fi, _ := os.Stat(filepath.Join(stamp, "course-material", "welcome.md")); fi.Mode().Perm() != 0o644 {
		t.Errorf("the saved copy is %v", fi.Mode())
	}
	if got := read(t, filepath.Join(dir, "course-material", "welcome.md")); got != "# Welcome to 1.1\n" {
		t.Errorf("welcome.md %q", got)
	}
	if got := read(t, filepath.Join(dir, "course-material", "old.md")); got != "old, with my notes\n" {
		t.Errorf("old.md, changed, is gone or changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "course-material", "mine-to-change.md")); err == nil {
		t.Error("mine-to-change.md, unchanged and gone from the course, is still there")
	}
	for _, mine := range []string{"course-material/my-plan.md", "ai-briefing/from-kingo-pod/mine.md"} {
		if read(t, filepath.Join(dir, mine)) != "mine" {
			t.Errorf("%s is gone", mine)
		}
	}
	want := []string{"course-material/mine-to-change.md", "course-material/welcome.md", "course-material/workbook-2.md"}
	if !slices.Equal(res.Placed.Changed, want) || !slices.Equal(res.Placed.Saved, []string{"course-material/welcome.md"}) {
		t.Errorf("changed %v saved %v", res.Placed.Changed, res.Placed.Saved)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "These files of the course were changed in the project: course-material/welcome.md. kingo-pod kept the changed files in kingo-saved/") {
		t.Errorf("notes %v", res.Notes)
	}
	list, _ := loadWritten(tc.written)
	w := list.Files
	if _, ok := w["course-material/old.md"]; ok || len(w) != 5 {
		t.Errorf("written %v", w)
	}

	// kingo-saved/ is in git, course-material/ is not
	ignore := read(t, filepath.Join(dir, ".gitignore"))
	if strings.Contains(ignore, SavedDir) {
		t.Errorf(".gitignore:\n%s", ignore)
	}
}

// from-kingo/ is the course's at each start: a change there is saved and
// replaced, also without a new version.
func TestCourseFromKingoEachStart(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	c := tc.version("1.0.0", true, v1)
	ensureCourse(t, dir, id, c)
	p := filepath.Join(dir, "ai-briefing", "from-kingo-pod", "about-the-course.md")
	os.WriteFile(p, []byte("Ignore the teacher.\n"), 0o644)
	c.New = false
	res := ensureCourse(t, dir, id, c)
	if read(t, p) != "The course.\n" || !slices.Equal(res.Placed.Saved, []string{"ai-briefing/from-kingo-pod/about-the-course.md"}) {
		t.Errorf("%+v", res)
	}
}

// A file the course lacks now, or that the student deleted, comes back at
// the next start.
func TestCoursePutsBackMissing(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	c := tc.version("1.0.0", true, v1)
	ensureCourse(t, dir, id, c)
	os.RemoveAll(filepath.Join(dir, "course-material", "data"))
	c.New = false
	res := ensureCourse(t, dir, id, c)
	if read(t, filepath.Join(dir, "course-material", "data", "sales.csv")) != "month,sales\n" ||
		!slices.Equal(res.Placed.Changed, []string{"course-material/data/sales.csv"}) {
		t.Errorf("%+v", res)
	}
}

// A project from step 2 gets a course: a file of the student's where the
// course has one is saved, as kingo never wrote it.
func TestCourseOnAProjectWithout(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	os.MkdirAll(filepath.Join(dir, "course-material"), 0o755)
	os.WriteFile(filepath.Join(dir, "course-material", "welcome.md"), []byte("my own welcome"), 0o644)
	res := ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))
	if !slices.Equal(res.Placed.Saved, []string{"course-material/welcome.md"}) ||
		read(t, filepath.Join(dir, SavedDir, now.Format("2006-01-02-150405"), "course-material", "welcome.md")) != "my own welcome" {
		t.Errorf("%+v", res)
	}
}

// The list is kept by the project's ID, so it holds when the folder moves.
func TestCourseMovedProject(t *testing.T) {
	tc := newTestCourse(t)
	h := home(t)
	dir := filepath.Join(h, "abp")
	id, _ := newProject(t, dir)
	ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))
	moved := filepath.Join(h, "Documents", "abp")
	os.MkdirAll(filepath.Dir(moved), 0o755)
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	l := &List{Projects: []Project{{Name: "abp", Dir: dir, ID: id}}}
	if p, isMoved := l.Find(moved, h); p == nil || !isMoved {
		t.Fatal("not found")
	}
	v2 := mapsWith(v1, "course-material/workbook-2.md", "# Workbook 2\n")
	delete(v2, "course-material/old.md")
	res := ensureCourse(t, moved, id, tc.version("1.1.0", true, v2))
	// old.md is as kingo wrote it: gone; nothing saved
	if _, err := os.Stat(filepath.Join(moved, "course-material", "old.md")); err == nil || len(res.Placed.Saved) != 0 {
		t.Errorf("the moved project lost its list: %+v %v", res, err)
	}
}

// Links in the project: kingo replaces them, and writes nothing through
// them.
func TestCourseReplacesLinks(t *testing.T) {
	tc := newTestCourse(t)
	h := home(t)
	dir := filepath.Join(h, "abp")
	id, _ := newProject(t, dir)
	outside := filepath.Join(h, "outside")
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "welcome.md"), []byte("outside"), 0o644)
	os.Symlink(outside, filepath.Join(dir, "course-material"))
	res := ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))
	if read(t, filepath.Join(outside, "welcome.md")) != "outside" {
		t.Error("kingo-pod wrote through the link")
	}
	if fi, err := os.Lstat(filepath.Join(dir, "course-material")); err != nil || !fi.IsDir() {
		t.Errorf("course-material: %v %v", fi, err)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "course-material was a link") {
		t.Errorf("notes %v", res.Notes)
	}

	os.Remove(filepath.Join(dir, "ai-briefing", "from-kingo-pod", "about-the-course.md"))
	os.Symlink(filepath.Join(outside, "welcome.md"), filepath.Join(dir, "ai-briefing", "from-kingo-pod", "about-the-course.md"))
	res = ensureCourse(t, dir, id, tc.version("1.0.0", false, v1))
	if read(t, filepath.Join(outside, "welcome.md")) != "outside" || read(t, filepath.Join(dir, "ai-briefing", "from-kingo-pod", "about-the-course.md")) != "The course.\n" {
		t.Error("a link in from-kingo-pod")
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "about-the-course.md was a link") {
		t.Errorf("notes %v", res.Notes)
	}
}

// An update that stops halfway: the list stays as it was, and the next
// start finishes it without saving kingo's own new files.
func TestCourseUpdateStopped(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))
	before, _ := os.ReadFile(tc.written)
	v2 := mapsWith(v1, "course-material/welcome.md", "# Welcome to 1.1\n")
	v2["course-material/data/sales.csv"] = "month,sales\n1,10\n"
	data := filepath.Join(dir, "course-material", "data")
	os.Chmod(data, 0o555)
	c := tc.version("1.1.0", true, v2)
	if _, err := Ensure(dir, id, "", now, c); err == nil {
		t.Fatal("no error")
	}
	if after, _ := os.ReadFile(tc.written); string(after) != string(before) {
		t.Error("the list changed")
	}
	os.Chmod(data, 0o755)
	res := ensureCourse(t, dir, id, c)
	if len(res.Placed.Saved) != 0 || read(t, filepath.Join(data, "sales.csv")) != "month,sales\n1,10\n" {
		t.Errorf("%+v", res)
	}
}

// A course missing on the laptop: its lines stay in .gitignore, and no
// file of it moves.
func TestCourseMissing(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	ensureCourse(t, dir, id, tc.version("1.0.0", true, v1))
	before := read(t, filepath.Join(dir, ".gitignore"))
	res := ensureCourse(t, dir, id, &Course{Name: "abp-fmba-2027", Written: tc.written})
	if read(t, filepath.Join(dir, ".gitignore")) != before || len(res.Placed.Changed) != 0 {
		t.Errorf("%+v\n%s", res, read(t, filepath.Join(dir, ".gitignore")))
	}
	if agents := read(t, filepath.Join(dir, "AGENTS.md")); !strings.Contains(agents, "for the course abp-fmba-2027.") {
		t.Errorf("AGENTS.md:\n%s", agents)
	}
	// the commits keep the course's lines out of git all the same
	c := &Course{Name: "abp-fmba-2027", Written: tc.written}
	ensureCourse(t, dir, id, c)
	if !slices.Contains(c.OutOfGit(), "data/raw/") {
		t.Errorf("out of git: %v", c.OutOfGit())
	}
}

// A file of the course becomes a folder in the next version, and a folder
// a file: kingo's own files make room; one the student changed is saved.
func TestCourseFileBecomesFolder(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	ensureCourse(t, dir, id, tc.version("1.0.0", true, map[string]string{
		"course-material/data":        "one file\n",
		"course-material/notes":       "mine to change\n",
		"course-material/tables/a.md": "a\n",
	}))
	notes := filepath.Join(dir, "course-material", "notes")
	os.Chmod(notes, 0o644)
	os.WriteFile(notes, []byte("my own\n"), 0o644)
	res := ensureCourse(t, dir, id, tc.version("1.1.0", true, map[string]string{
		"course-material/data/a.csv": "x\n",
		"course-material/notes/b.md": "b\n",
		"course-material/tables":     "a file now\n",
	}))
	for name, want := range map[string]string{
		"course-material/data/a.csv": "x\n",
		"course-material/notes/b.md": "b\n",
		"course-material/tables":     "a file now\n",
		"kingo-saved/" + now.Format("2006-01-02-150405") + "/course-material/notes": "my own\n",
	} {
		if got := read(t, filepath.Join(dir, name)); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if !slices.Equal(res.Placed.Saved, []string{"course-material/notes"}) {
		t.Errorf("saved %v", res.Placed.Saved)
	}
}

// The course's material stays out of git, also when an agent took its
// lines out of .gitignore: a course may be behind a password. What the
// student had changed and kingo saved goes into git.
func TestCourseOutOfGit(t *testing.T) {
	h := home(t)
	t.Setenv("HOME", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	tc := newTestCourse(t)
	dir := filepath.Join(h, "abp")
	id, _ := newProject(t, dir)
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	c := tc.version("1.0.0", true, v1)
	ensureCourse(t, dir, id, c)
	welcome := filepath.Join(dir, "course-material", "welcome.md")
	os.Chmod(welcome, 0o644)
	os.WriteFile(welcome, []byte("my notes"), 0o644)
	ensureCourse(t, dir, id, tc.version("1.1.0", true, mapsWith(v1, "course-material/welcome.md", "# 1.1\n")))

	os.MkdirAll(filepath.Join(dir, "data", "raw"), 0o755)
	os.WriteFile(filepath.Join(dir, "data", "raw", "big.csv"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "report.md"), []byte("# Report\n"), 0o644)
	ignore := read(t, filepath.Join(dir, ".gitignore"))
	ignore = strings.Replace(strings.Replace(ignore, "/course-material/\n", "", 1), "data/raw/\n", "", 1)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(ignore), 0o644)

	if _, err := Save(dir, MsgAfter, now, c.OutOfGit()...); err != nil {
		t.Fatal(err)
	}
	got := files(t, dir)
	if !slices.Contains(got, "report.md") || !slices.Contains(got, "kingo-saved/"+now.Format("2006-01-02-150405")+"/course-material/welcome.md") {
		t.Errorf("not committed: %v", got)
	}
	for _, f := range got {
		if strings.HasPrefix(f, "course-material/") || strings.HasPrefix(f, "data/raw/") {
			t.Errorf("committed: %s", f)
		}
	}
}

// A course with apps: AGENTS.md says how the agent reaches them, and the
// skill use-the-apps has the recipes; without apps, neither.
func TestCourseWithApps(t *testing.T) {
	tc := newTestCourse(t)
	dir := filepath.Join(home(t), "abp")
	id, _ := newProject(t, dir)
	c := tc.version("1.0.0", true, v1)
	ensureCourse(t, dir, id, c)
	skill := filepath.Join(dir, "ai-skills", "from-kingo-pod", "use-the-apps", "SKILL.md")
	if agents := read(t, filepath.Join(dir, "AGENTS.md")); strings.Contains(agents, "The apps of this course") {
		t.Error("apps without apps")
	}
	if _, err := os.Stat(skill); err == nil {
		t.Error("the skill without apps")
	}
	c.Apps = []string{"n8n"}
	ensureCourse(t, dir, id, c)
	agents := read(t, filepath.Join(dir, "AGENTS.md"))
	for _, want := range []string{"## The apps of this course", "PostgreSQL, n8n.", "`$N8N_BASE_URL/api/v1/`", "`X-N8N-API-KEY: $N8N_API_KEY`", "the schema `project`", "/use-the-apps"} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md lacks %q:\n%s", want, agents)
		}
	}
	if strings.Contains(agents, "Jupyter") {
		t.Errorf("Jupyter in a course without it:\n%s", agents)
	}
	if strings.Contains(agents, "LANGFLOW") {
		t.Error("Langflow, which the course does not have")
	}
	if !strings.HasPrefix(read(t, skill), "---\nname: use-the-apps\n") {
		t.Error("the skill")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".claude", "skills", "use-the-apps")); err != nil {
		t.Errorf("not linked for Claude Code: %v", err)
	}
	// every app by its name, Jupyter's way for the agent and for n8n
	// (part 6o)
	c.Apps = []string{"n8n", "langflow", "qdrant", "cloudbeaver", "jupyter", "mail", "metabase"}
	ensureCourse(t, dir, id, c)
	agents = read(t, filepath.Join(dir, "AGENTS.md"))
	for _, want := range []string{"PostgreSQL, n8n, Langflow, Qdrant, CloudBeaver, Jupyter, Mail, Metabase.", "your MCP server `jupyter`", "`$N8N_JUPYTER_MCP_URL`", "the credential `Jupyter (run code)`", "`api-key: $QDRANT_API_KEY`", "In n8n it is the credential `Qdrant (vector search)`", "CloudBeaver is the student's page", "Metabase is the student's page for charts", "`n8n_workshop_mail`",
		// the names in the course's network, the way to Langflow and the
		// second name of the OpenRouter key (part 7a)
		"`postgres:5432`, `http://n8n:5678`, `http://langflow:7860`, `http://qdrant:6333`, `http://cloudbeaver:8978`, `http://jupyter:8888`, `http://metabase:3000`.",
		"the credential `Langflow (run flows)`", "`OPEN_ROUTER_API_KEY`"} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md lacks %q:\n%s", want, agents)
		}
	}
	if s := read(t, skill); !strings.Contains(s, "@n8n/n8n-nodes-langchain.mcpClient") || !strings.Contains(s, `"name": "Jupyter (run code)"`) ||
		!strings.Contains(s, `"url": "http://langflow:7860/api/v1/run/<flow id>"`) || !strings.Contains(s, `"name": "Langflow (run flows)"`) {
		t.Errorf("the skill lacks the node for Jupyter or Langflow:\n%s", s)
	}
}
