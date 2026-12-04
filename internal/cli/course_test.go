package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/update"
)

func TestCourseNew(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	r := l.run("", "course", "new", "~/courses/abp-fmba-2027")
	if r.code != 0 {
		t.Fatalf("code %d: %s %s", r.code, r.out, r.err)
	}
	for _, want := range []string{
		"✓ kingo-pod made the course abp-fmba-2027 in ~/courses/abp-fmba-2027:",
		"course-material/", "ai-briefing/", "ai-skills/",
		"✓ kingo-pod made your signing key for abp-fmba-2027 and saved it in ~/.config/kingo-pod/course-keys/abp-fmba-2027.key.",
		"Keep a copy in a safe place",
		"Next: open ~/courses/abp-fmba-2027/kingo-pod-course.toml",
		"The page ~/courses/abp-fmba-2027/HOW-TEACHERS-PUBLISH-THIS-COURSE.html shows how to publish the course, step by step, with pictures. Open it in your browser.",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "ingerprint") { // Frank, 4 Dec 2026: "sagt nichttechnischen nix"
		t.Errorf("a fingerprint:\n%s", r.out)
	}
	if _, err := course.Load(dir); err != nil {
		t.Errorf("the new course: %v", err)
	}
	// the teacher's page, with the course's name and the installer's line
	// (Frank, 4 Dec 2026: "vielleicht ist eine gut illustrierte html besser")
	page, _ := os.ReadFile(filepath.Join(dir, course.HowToFile))
	for _, want := range []string{"<title>How teachers publish the course abp-fmba-2027</title>",
		"curl -fsSL " + update.Source + " | sh -s -- https://example.com/abp-fmba-2027.kp",
		"~/.config/kingo-pod/course-keys/abp-fmba-2027.key"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("%s lacks %q", course.HowToFile, want)
		}
	}
	if strings.Contains(string(page), "{{") {
		t.Errorf("%s has a mark left", course.HowToFile)
	}
	key := l.places.CourseKey("abp-fmba-2027")
	if fi, err := os.Stat(key); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("key %v %v", fi, err)
	}
	first, _ := os.ReadFile(key)

	// the same folder again: kingo leaves it alone
	r = l.run("", "course", "new", "~/courses/abp-fmba-2027")
	if r.code != 1 || !strings.Contains(r.err, "is not empty") {
		t.Errorf("again: %d %s", r.code, r.err)
	}

	// the same name elsewhere, from a relative path: the key stays
	l.cwd = filepath.Join(l.places.Home, "Desktop")
	os.MkdirAll(l.cwd, 0o755)
	r = l.run("", "course", "new", "abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod keeps your signing key for abp-fmba-2027") ||
		!strings.Contains(r.out, "in ~/Desktop/abp-fmba-2027:") {
		t.Errorf("same name: %d\n%s%s", r.code, r.out, r.err)
	}
	if now, _ := os.ReadFile(key); string(now) != string(first) {
		t.Error("the signing key changed")
	}
}

func TestCourseNewRefuses(t *testing.T) {
	l := newLaptop(t)
	r := l.run("", "course", "new", "~/courses/ABP 2027")
	if r.code != 1 || !strings.Contains(r.err, `"ABP 2027" cannot be the name of a course`) {
		t.Errorf("bad name: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(l.places.Home, "courses")); err == nil {
		t.Error("kingo-pod made a folder for a bad name")
	}
	r = l.run("", "course", "new", "--fresh")
	if r.code != 2 {
		t.Errorf("--fresh: %d %s", r.code, r.err)
	}
	r = l.run("", "course", "new")
	if r.code != 2 || !strings.Contains(r.err, "See: kp help") {
		t.Errorf("no folder: %d %s", r.code, r.err)
	}

	// a damaged key stops kingo before it makes the folder
	key := l.places.CourseKey("om-2027")
	os.MkdirAll(filepath.Dir(key), 0o700)
	os.WriteFile(key, []byte("course = 'om-2027'\n"), 0o600)
	r = l.run("", "course", "new", "~/courses/om-2027")
	if r.code != 1 || !strings.Contains(r.err, "is not a signing key kingo-pod can read") {
		t.Errorf("damaged key: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(l.places.Home, "courses", "om-2027")); err == nil {
		t.Error("kingo-pod made the folder anyway")
	}
}

func TestCourseHelp(t *testing.T) {
	l := newLaptop(t)
	all := l.run("", "help", "all").out
	if !strings.Contains(all, "For teachers:") || !strings.Contains(all, "kp course") {
		t.Errorf("help all:\n%s", all)
	}
	if short := l.run("", "help").out; strings.Contains(short, "kp course") {
		t.Errorf("students see kp course:\n%s", short)
	}
	r := l.run("", "course")
	if r.code != 0 || !strings.Contains(r.out, "new") {
		t.Errorf("kp course: %d\n%s", r.code, r.out)
	}
}

// setVersion sets the version and changes in a course's kingo-course.toml.
func setVersion(t *testing.T, dir, v, changes string) {
	t.Helper()
	p := filepath.Join(dir, course.SpecFile)
	data, _ := os.ReadFile(p)
	s := regexp.MustCompile(`(?m)^version = ".*"$`).ReplaceAllString(string(data), `version = "`+v+`"`)
	s = regexp.MustCompile(`(?m)^changes = ".*"$`).ReplaceAllString(s, `changes = "`+changes+`"`)
	os.WriteFile(p, []byte(s), 0o644)
}

// A pre-release of kingo says so when it builds: students on a release do
// not get it (step 5, part 5b).
func TestCourseBuildWithAPreRelease(t *testing.T) {
	l := newLaptop(t)
	released(t, "2.0.1-rc.1")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	r := l.run("", "course", "build", "~/courses/abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.err, "! This kingo-pod (2.0.1-rc.1) is a pre-release, a version for testing.") {
		t.Errorf("%d %s %s", r.code, r.out, r.err)
	}
}

func TestCourseBuild(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("for colleagues"), 0o644)
	os.WriteFile(filepath.Join(dir, "course-material", ".env"), []byte("x"), 0o644)

	// from inside the course folder, without naming it
	l.cwd = filepath.Join(dir, "course-material")
	r := l.run("", "course", "build")
	if r.code != 0 {
		t.Fatalf("code %d: %s %s", r.code, r.out, r.err)
	}
	key, _ := course.LoadKey(l.places.CourseKey("abp-fmba-2027"), "abp-fmba-2027")
	for _, want := range []string{
		"You are about to build version 1.0.0 of the course abp-fmba-2027.\nIt is the first version, and it has these 4 files:\n  ai-briefing/about-the-course.md\n",
		"Your students do not get these files: README.md, course-material/.env.\n" +
			"They get only kingo-pod-course.toml and the folders course-material/, ai-briefing/, ai-skills/, course-data/, app-templates/, commands/ and mail-case/. Hidden files always stay out.\n",
		"✓ kingo-pod built the course package abp-fmba-2027.kp\n  Version:      1.0.0\n  Folder:       ~/courses/abp-fmba-2027\n  Files:        4 (",
		" KB)\n  Password:     none\n  Signed:       with your signing key, ~/.config/kingo-pod/course-keys/abp-fmba-2027.key\n" +
			"                You need this key to make a legitimate change to this course.\n                Don't share it with others.\n" +
			"  Fingerprint:  " + course.Fingerprint(key.Public) + "\n                Can be made public: proof that this course package comes from you.\n" +
			"                Share it with your students: their kingo-pod shows it when they\n                install the course, so they can check that the package is yours.\n",
		"Next:\n  1. Upload abp-fmba-2027.kp to your website or to GitHub.\n",
		"  3. For a new version: build again and upload the new package to the\n     same place",
		"Step by step, with pictures: ~/courses/abp-fmba-2027/HOW-TEACHERS-PUBLISH-THIS-COURSE.html\n",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "kingo-pod made your signing key") {
		t.Errorf("course new made the key already:\n%s", r.out)
	}
	file := filepath.Join(dir, "abp-fmba-2027.kp")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	f, err := course.Check(bytes.NewReader(data), int64(len(data)), course.Want{Course: "abp-fmba-2027", Public: key.Public})
	if err != nil || f.Encrypted {
		t.Fatalf("%+v %v", f, err)
	}
	built, err := course.LoadBuilt(dir)
	if err != nil || built.Version != "1.0.0" || len(built.Files) != 4 || built.Encrypted {
		t.Fatalf("%+v %v", built, err)
	}

	// the same version again
	r = l.run("", "course", "build", "~/courses/abp-fmba-2027")
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod-course.toml says version 1.0.0, but the version you built before was 1.0.0. Each new package needs a higher version. Raise the version, for example to 1.0.1 for a fix or to 1.1.0 for new material. Then build again") {
		t.Errorf("same version: %d %s", r.code, r.err)
	}

	// a new version, with a password
	setVersion(t, dir, "1.1.0", "Workbook 1 is new.")
	os.WriteFile(filepath.Join(dir, "course-material", "workbook-1.md"), []byte("# Workbook 1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "course-material", "welcome.md"), []byte("# Welcome\n"), 0o644)
	r = l.run("k7mq-x2pd-9hfa-3rtw\n", "course", "build", "~/courses/abp-fmba-2027", "--password")
	if r.code != 0 {
		t.Fatalf("code %d: %s %s", r.code, r.out, r.err)
	}
	for _, want := range []string{
		"You are about to build version 1.1.0 of the course abp-fmba-2027.\nYour last build was version 1.0.0 (today 11:40). Since then, these files are new, changed or gone:\n",
		"  New      course-material/workbook-1.md\n",
		"  Changed  course-material/welcome.md\n  Changed  kingo-pod-course.toml\n",
		"! The packages of abp-fmba-2027 that you built before have no password. Anyone who has one of them can still open it.",
		"  Files:        5 (", "  Password:     yes\n",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q:\n%s", want, r.out)
		}
	}
	built, _ = course.LoadBuilt(dir)
	if !built.Encrypted || !built.HasPassword("k7mq-x2pd-9hfa-3rtw") {
		t.Errorf("%+v", built)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, course.BuiltFile)); strings.Contains(string(b), "k7mq") {
		t.Errorf(".kingo-pod-built holds the password:\n%s", b)
	}

	// the next build keeps the password, and takes only the right one
	setVersion(t, dir, "1.1.1", "A fix.")
	r = l.run("k7mq-x2pd-9hfa-3rtx\n", "course", "build")
	if r.code != 1 || !strings.Contains(r.err, "that is not the password of version 1.1.0 of abp-fmba-2027. To give the course a new password, run: kp course build --password") {
		t.Errorf("wrong password: %d %s", r.code, r.err)
	}
	r = l.run("", "course", "build")
	if r.code != 1 || !strings.Contains(r.err, "no password on the input") {
		t.Errorf("no password: %d %s", r.code, r.err)
	}
	r = l.run("k7mq-x2pd-9hfa-3rtw\n", "course", "build")
	if r.code != 0 || !strings.Contains(r.out, "Your last build was version 1.1.0 (today 11:40).\n  No file changed since version 1.1.0.") && !strings.Contains(r.out, "Changed  kingo-pod-course.toml") ||
		!strings.Contains(r.out, "  Password:     yes\n") {
		t.Errorf("right password: %d %s %s", r.code, r.out, r.err)
	}
	data, _ = os.ReadFile(file)
	f, err = course.Check(bytes.NewReader(data), int64(len(data)), course.Want{Public: key.Public, After: "1.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Unpack(t.TempDir(), "k7mq-x2pd-9hfa-3rtw"); err != nil {
		t.Errorf("unpack: %v", err)
	}
	setVersion(t, dir, "1.1.2", "Another fix.")
	r = l.run("short\n", "course", "build", "--password")
	if r.code != 1 || !strings.Contains(r.err, "at least 10 characters") {
		t.Errorf("short password: %d %s", r.code, r.err)
	}
}

// A file signed with another key would lock the students out: kingo
// builds only with the key that signed the last file.
func TestCourseBuildKeepsTheKey(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "om-2027")
	os.MkdirAll(dir, 0o755)
	for name, text := range course.Starter("om-2027", 2026) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
	}
	// a course folder from a colleague, built never: the first build makes the key
	r := l.run("", "course", "build", "~/courses/om-2027")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod made your signing key for om-2027 and saved it in ~/.config/kingo-pod/course-keys/om-2027.key.") {
		t.Fatalf("first: %d %s %s", r.code, r.out, r.err)
	}
	keyPath := l.places.CourseKey("om-2027")
	first, _ := course.LoadKey(keyPath, "om-2027")

	setVersion(t, dir, "1.0.1", "A fix.")
	os.Rename(keyPath, keyPath+".away")
	r = l.run("", "course", "build", "~/courses/om-2027")
	if r.code != 1 || !strings.Contains(r.err, "there is no signing key for the course om-2027") ||
		!strings.Contains(r.err, "The last package of om-2027 was signed with the key "+course.Fingerprint(first.Public)) {
		t.Errorf("no key: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(keyPath); err == nil {
		t.Error("kingo-pod made a new key")
	}
	course.NewKey(keyPath, "om-2027", time.Now())
	r = l.run("", "course", "build", "~/courses/om-2027")
	if r.code != 1 || !strings.Contains(r.err, "The last package was signed with the key that has the fingerprint "+course.Fingerprint(first.Public)+".") {
		t.Errorf("another key: %d %s", r.code, r.err)
	}
	os.Remove(keyPath)
	os.Rename(keyPath+".away", keyPath)
	if r = l.run("", "course", "build", "~/courses/om-2027"); r.code != 0 {
		t.Errorf("its key back: %d %s", r.code, r.err)
	}
}

func TestCourseBuildRefuses(t *testing.T) {
	l := newLaptop(t)
	l.cwd = filepath.Join(l.places.Home, "Desktop")
	os.MkdirAll(l.cwd, 0o755)
	r := l.run("", "course", "build")
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod found no course in ~/Desktop, because there is no kingo-pod-course.toml in this folder or in a folder above it") {
		t.Errorf("no course: %d %s", r.code, r.err)
	}
	r = l.run("", "course", "new", "~/courses/abp-fmba-2027")
	os.Symlink(l.places.KeysFile(), filepath.Join(l.places.Home, "courses", "abp-fmba-2027", "course-material", "keys.toml"))
	r = l.run("", "course", "build", "~/courses/abp-fmba-2027")
	if r.code != 1 || !strings.Contains(r.err, "course-material/keys.toml is a link") {
		t.Errorf("a link: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", "abp-fmba-2027.kp")); err == nil {
		t.Error("a file anyway")
	}
}

// A long list shows 20 names and how many more.
func TestCourseBuildLongList(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	l.run("", "course", "new", "~/courses/abp-fmba-2027")
	l.run("", "course", "build", "~/courses/abp-fmba-2027")
	for i := range 25 {
		os.WriteFile(filepath.Join(dir, "course-material", fmt.Sprintf("slide-%02d.pdf", i)), []byte("x"), 0o644)
	}
	setVersion(t, dir, "1.1.0", "Slides are new.")
	r := l.run("", "course", "build", "~/courses/abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.out, "  New      course-material/slide-19.pdf\n           … and 5 more\n") ||
		strings.Contains(r.out, "slide-20.pdf") {
		t.Errorf("%d\n%s%s", r.code, r.out, r.err)
	}
}

// installCourse puts version v of a course where kingo keeps courses, as
// kingo install will (step 3e), and gives the project the course.
func installCourse(t *testing.T, l *laptop, projectDir, name, v, changes string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(l.places.Courses(), name, v)
	for f, text := range course.Starter(name, 2026) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
		os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644)
	}
	for f, text := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
		os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644)
	}
	setVersion(t, dir, v, changes)
	list, err := project.Load(l.places.ProjectsFile())
	if err != nil {
		t.Fatal(err)
	}
	for i := range list.Projects {
		if list.Projects[i].Dir == projectDir {
			list.Projects[i].Course = name
		}
	}
	if err := list.Save(l.places.ProjectsFile()); err != nil {
		t.Fatal(err)
	}
}

func courseVersion(t *testing.T, l *laptop, projectDir string) string {
	t.Helper()
	list, _ := project.Load(l.places.ProjectsFile())
	for _, p := range list.Projects {
		if p.Dir == projectDir {
			return p.CourseVersion
		}
	}
	return "?"
}

// kc puts the project's course in, and a new version at the next start.
func TestKcWithCourse(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	installCourse(t, l, dir, "abp-fmba-2027", "1.0.0", "First version.", nil)
	r := l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "✓ kingo-pod put version 1.0.0 of the course abp-fmba-2027 into your project practice.") {
		t.Fatalf("%d %s", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(dir, "course-material", "welcome.md")); err != nil {
		t.Error(err)
	}
	if v := courseVersion(t, l, dir); v != "1.0.0" {
		t.Errorf("course-version %q", v)
	}
	// the same version again: the student's change stays
	welcome := filepath.Join(dir, "course-material", "welcome.md")
	os.Chmod(welcome, 0o644)
	os.WriteFile(welcome, []byte("my notes"), 0o644)
	if r = l.run("", "kpc", dir); strings.Contains(r.err, "abp-fmba-2027") || strings.Contains(r.err, "kingo-saved") {
		t.Errorf("again: %s", r.err)
	}
	if data, _ := os.ReadFile(welcome); string(data) != "my notes" {
		t.Errorf("welcome.md: %q", data)
	}

	installCourse(t, l, dir, "abp-fmba-2027", "1.1.0", "Workbook 2 is new.", map[string]string{"course-material/workbook-2.md": "# Workbook 2\n"})
	r = l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.\n  What is new: Workbook 2 is new.\n  course-material/welcome.md\n  course-material/workbook-2.md\n") ||
		!strings.Contains(r.err, "! These files of the course were changed in the project: course-material/welcome.md. kingo-pod kept the changed files in kingo-saved/2027-03-02-114000/") {
		t.Errorf("%d %s", r.code, r.err)
	}
	if v := courseVersion(t, l, dir); v != "1.1.0" {
		t.Errorf("course-version %q", v)
	}

	os.RemoveAll(l.places.Courses())
	r = l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! The course abp-fmba-2027 is not on this laptop. The project practice starts without the course's new files.") {
		t.Errorf("%d %s", r.code, r.err)
	}
	if v := courseVersion(t, l, dir); v != "1.1.0" {
		t.Errorf("course-version %q", v)
	}
	if ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(ignore), "course-material/") {
		t.Errorf(".gitignore lost course-material/:\n%s", ignore)
	}
}
