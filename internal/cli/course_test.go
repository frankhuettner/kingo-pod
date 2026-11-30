package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

func TestCourseNew(t *testing.T) {
	l := newLaptop(t)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	r := l.run("", "course", "new", "~/courses/abp-fmba-2027")
	if r.code != 0 {
		t.Fatalf("code %d: %s %s", r.code, r.out, r.err)
	}
	for _, want := range []string{
		"✓ kingo made the course abp-fmba-2027 in ~/courses/abp-fmba-2027:",
		"course-material/", "ai-briefing/", "ai-skills/",
		"✓ Your signing key for abp-fmba-2027: ~/.config/kingo/course-keys/abp-fmba-2027.key",
		"Keep a copy in a safe place",
		"Next: open ~/courses/abp-fmba-2027/kingo-course.toml",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q:\n%s", want, r.out)
		}
	}
	print := regexp.MustCompile(`Fingerprint: ([0-9a-f ]{24})\n`).FindStringSubmatch(r.out)
	if print == nil {
		t.Fatalf("no fingerprint:\n%s", r.out)
	}
	if _, err := course.Load(dir); err != nil {
		t.Errorf("the new course: %v", err)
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
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo keeps your signing key for abp-fmba-2027") ||
		!strings.Contains(r.out, "Fingerprint: "+print[1]) || !strings.Contains(r.out, "in ~/Desktop/abp-fmba-2027:") {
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
		t.Error("kingo made a folder for a bad name")
	}
	r = l.run("", "course", "new", "--fresh")
	if r.code != 2 {
		t.Errorf("--fresh: %d %s", r.code, r.err)
	}
	r = l.run("", "course", "new")
	if r.code != 2 || !strings.Contains(r.err, "See: kingo help") {
		t.Errorf("no folder: %d %s", r.code, r.err)
	}

	// a damaged key stops kingo before it makes the folder
	key := l.places.CourseKey("om-2027")
	os.MkdirAll(filepath.Dir(key), 0o700)
	os.WriteFile(key, []byte("course = 'om-2027'\n"), 0o600)
	r = l.run("", "course", "new", "~/courses/om-2027")
	if r.code != 1 || !strings.Contains(r.err, "is not a signing key kingo can read") {
		t.Errorf("damaged key: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(l.places.Home, "courses", "om-2027")); err == nil {
		t.Error("kingo made the folder anyway")
	}
}

func TestCourseHelp(t *testing.T) {
	l := newLaptop(t)
	all := l.run("", "help", "all").out
	if !strings.Contains(all, "For teachers:") || !strings.Contains(all, "kingo course") {
		t.Errorf("help all:\n%s", all)
	}
	if short := l.run("", "help").out; strings.Contains(short, "kingo course") {
		t.Errorf("students see kingo course:\n%s", short)
	}
	r := l.run("", "course")
	if r.code != 0 || !strings.Contains(r.out, "new") {
		t.Errorf("kingo course: %d\n%s", r.code, r.out)
	}
}
