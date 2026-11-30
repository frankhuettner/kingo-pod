package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// tryOf is the test project of kingo course try for the course name.
func tryOf(t *testing.T, l *laptop, name string) *project.Project {
	t.Helper()
	var found *project.Project
	for _, p := range projects(t, l).Projects {
		if p.Course == name+"-try" {
			if found != nil {
				t.Fatalf("two test projects of %s", name)
			}
			found = &p
		}
	}
	return found
}

// inGit lists the files of the last commit in dir.
func inGit(t *testing.T, dir string) []string {
	t.Helper()
	repo, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatal(err)
	}
	c, err := repo.CommitObject(head.Hash())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := c.Tree()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	tree.Files().ForEach(func(f *object.File) error { out = append(out, f.Name); return nil })
	return out
}

func read(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func has(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, got)
		}
	}
}

// try: the first time like an install, then like an update, with the
// message the students see; the same version again shows what changed.
func TestCourseTry(t *testing.T) {
	l := newLaptop(t)
	src := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	os.WriteFile(filepath.Join(src, "README.md"), []byte("for colleagues"), 0o644)
	dir := filepath.Join(l.places.Home, "kingo-try", "abp-fmba-2027")
	welcome := filepath.Join(dir, "course-material", "welcome.md")

	// the first time, from inside the course folder
	l.cwd = filepath.Join(src, "ai-briefing")
	r := l.run("", "course", "try")
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	has(t, "err", r.err, "✓ The course abp-fmba-2027-try 1.0.0 is in abp-fmba-2027-try now.")
	has(t, "out", r.out,
		"✓ abp-fmba-2027-try is a kingo project now (~/kingo-try/abp-fmba-2027).",
		"Not for your students: README.md. Only kingo-course.toml and the three folders go to them",
		"Open the test project as your students will: kc ~/kingo-try/abp-fmba-2027\n",
		"Your students get the course only from the file: kingo course build")
	if fi, err := os.Stat(welcome); err != nil || fi.Mode().Perm() != 0o444 {
		t.Errorf("welcome.md: %v %v", fi, err)
	}
	for _, f := range []string{"ai-briefing/from-kingo/about-the-course.md", "ai-skills/from-kingo/find-in-course-material/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err == nil {
		t.Error("README.md went into the test project")
	}
	p := tryOf(t, l, "abp-fmba-2027")
	if p == nil || p.Name != "abp-fmba-2027-try" || p.Dir != dir || p.CourseVersion != "1.0.0" || len(p.Keys) != 0 {
		t.Fatalf("test project %+v", p)
	}
	first := p.ID
	if s := subjects(t, dir); !slices.Equal(s, []string{project.MsgNew}) {
		t.Errorf("commits %v", s)
	}
	files := inGit(t, dir)
	if slices.Contains(files, "course-material/welcome.md") || slices.Contains(files, "ai-briefing/from-kingo/about-the-course.md") || !slices.Contains(files, ".gitignore") {
		t.Errorf("in git: %v", files)
	}
	has(t, ".gitignore", read(t, filepath.Join(dir, ".gitignore")), "/course-material/")
	has(t, "AGENTS.md", read(t, filepath.Join(dir, "AGENTS.md")), "abp-fmba-2027-try")
	if _, err := os.Stat(filepath.Join(l.places.Courses(), "abp-fmba-2027")); err == nil {
		t.Error("try touched the course's real place")
	}

	// again, nothing changed
	r = l.run("", "course", "try", "~/courses/abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.err, "✓ Nothing changed in abp-fmba-2027-try 1.0.0 since your last try.") {
		t.Errorf("again: %d %s %s", r.code, r.out, r.err)
	}

	// a change at the same version: the test project gets the folder as it is
	os.WriteFile(filepath.Join(src, "course-material", "welcome.md"), []byte("Welcome, v2.\n"), 0o644)
	r = l.run("", "course", "try", "~/courses/abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.err, "✓ abp-fmba-2027-try 1.0.0 again, with what changed since your last try:\n  course-material/welcome.md\n") {
		t.Errorf("same version: %d %s %s", r.code, r.out, r.err)
	}
	if got := read(t, welcome); got != "Welcome, v2.\n" {
		t.Errorf("welcome.md: %q", got)
	}

	// a new version: as the students see it, with the student's change kept
	os.Chmod(welcome, 0o644)
	os.WriteFile(welcome, []byte("my notes"), 0o644)
	os.WriteFile(filepath.Join(src, "course-material", "workbook-2.md"), []byte("# Workbook 2\n"), 0o644)
	setVersion(t, src, "1.1.0", "Workbook 2 is new.")
	r = l.run("", "course", "try", "~/courses/abp-fmba-2027")
	if r.code != 0 {
		t.Fatalf("1.1.0: %d %s %s", r.code, r.out, r.err)
	}
	has(t, "err", r.err,
		"✓ abp-fmba-2027-try 1.1.0 is here (before: 1.0.0): Workbook 2 is new.\n  course-material/welcome.md\n  course-material/workbook-2.md\n",
		"! These files of the course were changed: course-material/welcome.md. kingo kept them in kingo-saved/2027-03-02-114000/")
	if got := read(t, filepath.Join(dir, "kingo-saved", "2027-03-02-114000", "course-material", "welcome.md")); got != "my notes" {
		t.Errorf("saved: %q", got)
	}
	if v := courseVersion(t, l, dir); v != "1.1.0" {
		t.Errorf("course-version %q", v)
	}
	versions, _ := os.ReadDir(filepath.Join(l.places.Courses(), "abp-fmba-2027-try"))
	if len(versions) != 1 || versions[0].Name() != "1.1.0" {
		t.Errorf("kept versions: %v", versions)
	}

	// back to a lower version: as for the students, no
	setVersion(t, src, "1.0.5", "A fix.")
	r = l.run("", "course", "try", "~/courses/abp-fmba-2027")
	if r.code != 1 || !strings.Contains(r.err, "kingo-course.toml says version 1.0.5, lower than 1.1.0 in the test project. Your students' kingo never goes back to a lower version. To see the course anew: kingo course try --fresh") {
		t.Errorf("lower: %d %s", r.code, r.err)
	}

	// --fresh: a new test project, as a new student gets it
	r = l.run("", "course", "try", "--fresh", "~/courses/abp-fmba-2027")
	if r.code != 0 {
		t.Fatalf("fresh: %d %s %s", r.code, r.out, r.err)
	}
	has(t, "out", r.out, "✓ kingo deleted the test project ~/kingo-try/abp-fmba-2027.")
	has(t, "err", r.err, "✓ The course abp-fmba-2027-try 1.0.5 is in abp-fmba-2027-try now.")
	p = tryOf(t, l, "abp-fmba-2027")
	if p == nil || p.ID == first || p.CourseVersion != "1.0.5" {
		t.Fatalf("fresh project %+v", p)
	}
	if _, err := os.Stat(filepath.Join(dir, "kingo-saved")); err == nil {
		t.Error("kingo-saved/ is still there")
	}
	if _, err := os.Stat(l.places.Written(first)); err == nil {
		t.Error("the old project's list of written files is still there")
	}
	if len(projects(t, l).Projects) != 1 {
		t.Errorf("projects: %+v", projects(t, l).Projects)
	}

	// its folder deleted: try makes a new one
	os.RemoveAll(dir)
	r = l.run("", "course", "try", "~/courses/abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.err, "✓ The course abp-fmba-2027-try 1.0.5 is in abp-fmba-2027-try now.") {
		t.Errorf("gone: %d %s %s", r.code, r.out, r.err)
	}
	if len(projects(t, l).Projects) != 1 {
		t.Errorf("projects: %+v", projects(t, l).Projects)
	}
}

// The test project never touches a real project of the same course.
func TestCourseTryKeepsTheRealCourse(t *testing.T) {
	l := newLaptop(t)
	real := practice(t, l)
	installCourse(t, l, real, "abp-fmba-2027", "1.0.0", "First version.", nil)
	if r := l.run("", "projects", "new", "~/projects/other"); r.code != 0 {
		t.Fatal(r.err)
	}
	installed(t, l, "nono", "claude")
	if r := l.run("", "kc", real); r.code != 0 {
		t.Fatalf("kc: %s", r.err)
	}
	list := read(t, l.places.Written(projects(t, l).Projects[0].ID))
	store := filepath.Join(l.places.Courses(), "abp-fmba-2027", "1.0.0", "kingo-course.toml")
	spec := read(t, store)

	src := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	os.WriteFile(filepath.Join(src, "course-material", "welcome.md"), []byte("new\n"), 0o644)
	setVersion(t, src, "2.0.0", "All new.")
	for _, args := range [][]string{{"course", "try", "~/courses/abp-fmba-2027"}, {"course", "try", "--fresh", "~/courses/abp-fmba-2027"}} {
		if r := l.run("", args...); r.code != 0 {
			t.Fatalf("%v: %s %s", args, r.out, r.err)
		}
	}
	if got := read(t, l.places.Written(projects(t, l).Projects[0].ID)); got != list {
		t.Errorf("the real project's list changed:\n%s", got)
	}
	if got := read(t, store); got != spec {
		t.Error("the real course changed")
	}
	if v := courseVersion(t, l, real); v != "1.0.0" {
		t.Errorf("real course-version %q", v)
	}
	if got := read(t, filepath.Join(real, "course-material", "welcome.md")); got == "new\n" {
		t.Error("the real project got the test version")
	}
	if n := len(projects(t, l).Projects); n != 3 {
		t.Errorf("%d projects", n)
	}
}

// try leaves alone what it did not make, and a test project the teacher
// moved.
func TestCourseTryLeavesAlone(t *testing.T) {
	l := newLaptop(t)
	src := filepath.Join(l.places.Home, "courses", "om-2027")
	if r := l.run("", "course", "new", "~/courses/om-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	place := filepath.Join(l.places.Home, "kingo-try", "om-2027")
	os.MkdirAll(place, 0o755)
	os.WriteFile(filepath.Join(place, "mine.md"), []byte("mine"), 0o644)
	r := l.run("", "course", "try", src)
	if r.code != 1 || !strings.Contains(r.err, "~/kingo-try/om-2027 is there already, and it is not the test project of kingo course try. Move it away, then try again") {
		t.Errorf("taken: %d %s", r.code, r.err)
	}
	if r = l.run("", "course", "try", "--fresh", src); r.code != 1 {
		t.Errorf("taken, --fresh: %d %s", r.code, r.err)
	}
	if got := read(t, filepath.Join(place, "mine.md")); got != "mine" {
		t.Errorf("mine.md: %q", got)
	}
	if len(projects(t, l).Projects) != 0 {
		t.Errorf("projects: %+v", projects(t, l).Projects)
	}

	// an empty folder is fine
	os.Remove(filepath.Join(place, "mine.md"))
	if r = l.run("", "course", "try", src); r.code != 0 {
		t.Fatalf("empty: %d %s", r.code, r.err)
	}

	// moved by the teacher, kc found it there: --fresh leaves it there
	moved := filepath.Join(l.places.Home, "old-try")
	if err := os.Rename(place, moved); err != nil {
		t.Fatal(err)
	}
	list := projects(t, l)
	list.Projects[0].Dir = moved
	list.Save(l.places.ProjectsFile())
	r = l.run("", "course", "try", "--fresh", src)
	if r.code != 0 || !strings.Contains(r.out, "kingo leaves the old test project where you moved it, ~/old-try, and makes a new one.") {
		t.Errorf("moved: %d %s %s", r.code, r.out, r.err)
	}
	if _, err := os.Stat(filepath.Join(moved, "AGENTS.md")); err != nil {
		t.Error(err)
	}
	if p := tryOf(t, l, "om-2027"); p == nil || p.Dir != place {
		t.Errorf("new test project %+v", p)
	}
}

// A home reached through a link (/tmp on a Mac): --fresh finds the test
// project at its place all the same, and deletes it.
func TestCourseTryHomeThroughALink(t *testing.T) {
	l := newLaptop(t)
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(l.places.Home, link); err != nil {
		t.Fatal(err)
	}
	real := l.places.Home
	p, err := places.From(link, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	l.places, l.cwd = p, link
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	src := filepath.Join(link, "courses", "abp-fmba-2027")
	if r := l.run("", "course", "try", src); r.code != 0 {
		t.Fatalf("%s %s", r.out, r.err)
	}
	old := tryOf(t, l, "abp-fmba-2027")
	if old == nil || old.Dir != filepath.Join(real, "kingo-try", "abp-fmba-2027") {
		t.Fatalf("test project %+v", old)
	}
	r := l.run("", "course", "try", "--fresh", src)
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo deleted the test project ~/kingo-try/abp-fmba-2027.") {
		t.Fatalf("fresh: %d %s %s", r.code, r.out, r.err)
	}
	if p := tryOf(t, l, "abp-fmba-2027"); p == nil || p.ID == old.ID || p.Dir != old.Dir {
		t.Errorf("new test project %+v", p)
	}
}

// --fresh with the old project moved and something else at its place:
// kingo stops before it forgets the old project.
func TestCourseTryFreshKeepsTheOldWhenItCannot(t *testing.T) {
	l := newLaptop(t)
	src := filepath.Join(l.places.Home, "courses", "om-2027")
	if r := l.run("", "course", "new", "~/courses/om-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	if r := l.run("", "course", "try", src); r.code != 0 {
		t.Fatal(r.err)
	}
	place := filepath.Join(l.places.Home, "kingo-try", "om-2027")
	moved := filepath.Join(l.places.Home, "old-try")
	os.Rename(place, moved)
	list := projects(t, l)
	list.Projects[0].Dir = moved
	list.Save(l.places.ProjectsFile())
	os.MkdirAll(place, 0o755)
	os.WriteFile(filepath.Join(place, "mine.md"), []byte("mine"), 0o644)
	r := l.run("", "course", "try", "--fresh", src)
	if r.code != 1 || !strings.Contains(r.err, "is there already") {
		t.Errorf("%d %s %s", r.code, r.out, r.err)
	}
	if p := tryOf(t, l, "om-2027"); p == nil || p.Dir != moved {
		t.Errorf("kingo forgot the old test project: %+v", p)
	}
}
