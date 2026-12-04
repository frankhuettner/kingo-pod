package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

// A teacher builds on two computers: the key goes from the first to the
// second as one line of text (Frank, 4 Dec 2026: "1. ja").
func TestCourseKeysToAnotherComputer(t *testing.T) {
	a := newLaptop(t)
	if r := a.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 ||
		!strings.Contains(r.out, "This command shows the key as one line of text for your password manager:\n    kp course keys show abp-fmba-2027\n") {
		t.Fatalf("new: %d\n%s%s", r.code, r.out, r.err)
	}
	dirA := filepath.Join(a.places.Home, "courses", "abp-fmba-2027")
	if r := a.run("", "course", "build", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatalf("build: %d %s", r.code, r.err)
	}
	key, _ := course.LoadKey(a.places.CourseKey("abp-fmba-2027"), "abp-fmba-2027")
	fp := course.Fingerprint(key.Public)

	r := a.run("", "course", "keys")
	if r.code != 0 || !strings.Contains(r.out, "kingo-pod keeps your signing keys in ~/.config/kingo-pod/course-keys:\n  abp-fmba-2027                fingerprint "+fp+"\n") ||
		!strings.Contains(r.out, "kp course keys show <course>") {
		t.Errorf("list: %d\n%s%s", r.code, r.out, r.err)
	}
	r = a.run("", "course", "keys", "show", "abp-fmba-2027")
	if r.code != 0 || r.out != key.Line()+"\n" {
		t.Fatalf("show: %d %q %s", r.code, r.out, r.err)
	}
	line := strings.TrimSpace(r.out)
	for _, want := range []string{"This is your signing key for abp-fmba-2027, as one line of text:",
		"Copy the whole line into your password manager.", "run kp course keys add and paste the line there.", "Don't share the line with others."} {
		if !strings.Contains(r.err, want) {
			t.Errorf("show lacks %q:\n%s", want, r.err)
		}
	}
	if strings.Contains(r.log, line[20:40]) {
		t.Errorf("the log holds the key:\n%s", r.log)
	}

	// the other computer: the course folder came by Dropbox, the key not yet
	b := newLaptop(t)
	dirB := filepath.Join(b.places.Home, "courses", "abp-fmba-2027")
	if err := os.CopyFS(dirB, os.DirFS(dirA)); err != nil {
		t.Fatal(err)
	}
	setVersion(t, dirB, "1.0.1", "A fix.")
	r = b.run("", "course", "build", "~/courses/abp-fmba-2027")
	if r.code != 1 || !strings.Contains(r.err, "there is no signing key for the course abp-fmba-2027 on this computer") ||
		!strings.Contains(r.err, "If you have the key in your password manager, add it with: kp course keys add") {
		t.Errorf("build without the key: %d %s", r.code, r.err)
	}
	r = b.run(line+"\n", "course", "keys", "add")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod added your signing key for abp-fmba-2027: ~/.config/kingo-pod/course-keys/abp-fmba-2027.key") ||
		!strings.Contains(r.out, "Its fingerprint is "+fp+".") {
		t.Fatalf("add: %d\n%s%s", r.code, r.out, r.err)
	}
	if strings.Contains(r.log, line[20:40]) {
		t.Errorf("the log holds the key:\n%s", r.log)
	}
	if r = b.run("", "course", "build", "~/courses/abp-fmba-2027"); r.code != 0 || !strings.Contains(r.out, fp) {
		t.Errorf("build with the key: %d %s %s", r.code, r.out, r.err)
	}
	r = b.run(line+"\n", "course", "keys", "add")
	if r.code != 0 || !strings.Contains(r.out, "This computer has your signing key for abp-fmba-2027 already") {
		t.Errorf("again: %d %s %s", r.code, r.out, r.err)
	}

	// a key made by mistake on the second computer: replaced only on purpose
	path := b.places.CourseKey("abp-fmba-2027")
	os.Remove(path)
	wrong, _, _ := course.NewKey(path, "abp-fmba-2027", b.newApp("", nil, nil, nil).Now())
	r = b.run(line+"\n", "course", "keys", "add")
	if r.code != 1 || !strings.Contains(r.err, "this computer has another signing key for abp-fmba-2027, with the fingerprint "+course.Fingerprint(wrong.Public)) ||
		!strings.Contains(r.err, "Nothing changed. To put the key from the line in its place, run: kp course keys add --replace") {
		t.Errorf("another key: %d %s", r.code, r.err)
	}
	setVersion(t, dirB, "1.0.2", "Another fix.")
	r = b.run("", "course", "build", "~/courses/abp-fmba-2027")
	if r.code != 1 || !strings.Contains(r.err, "put it in place with: kp course keys add --replace") {
		t.Errorf("build with the wrong key: %d %s", r.code, r.err)
	}
	r = b.run(line+"\n", "course", "keys", "add", "--replace")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod keeps the old key in ~/.config/kingo-pod/course-keys/abp-fmba-2027.key.replaced-2027-03-02-114000") {
		t.Fatalf("replace: %d\n%s%s", r.code, r.out, r.err)
	}
	if now, _ := course.LoadKey(path, "abp-fmba-2027"); now == nil || course.Fingerprint(now.Public) != fp {
		t.Error("not the key from the line")
	}
	if old, err := course.LoadKey(path+".replaced-2027-03-02-114000", "abp-fmba-2027"); err != nil || course.Fingerprint(old.Public) != course.Fingerprint(wrong.Public) {
		t.Errorf("the old key: %v", err)
	}
	if r = b.run("", "course", "keys"); strings.Contains(r.out, "replaced") {
		t.Errorf("the list shows the old key:\n%s", r.out)
	}
}

func TestCourseKeysRefuse(t *testing.T) {
	l := newLaptop(t)
	r := l.run("", "course", "keys")
	if r.code != 0 || !strings.Contains(r.out, "This computer has no signing keys yet.") || !strings.Contains(r.out, "kp course keys add") {
		t.Errorf("none: %d %s", r.code, r.out)
	}
	r = l.run("", "course", "keys", "show", "om-2027")
	if r.code != 1 || !strings.Contains(r.err, "this computer has no signing key for the course om-2027. See the keys it has: kp course keys") {
		t.Errorf("show none: %d %s", r.code, r.err)
	}
	r = l.run("", "course", "keys", "show", "ABP 2027")
	if r.code != 2 {
		t.Errorf("show a bad name: %d %s", r.code, r.err)
	}
	r = l.run("sk-or-v1-0123456789abcdef\n", "course", "keys", "add")
	if r.code != 1 || !strings.Contains(r.err, "this is not a signing key from kingo-pod") || strings.Contains(r.err+r.log, "0123456789abcdef") {
		t.Errorf("another key: %d %s", r.code, r.err)
	}
	r = l.run("", "course", "keys", "add")
	if r.code != 1 || !strings.Contains(r.err, "no key on the input. Nothing changed") {
		t.Errorf("no line: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(l.places.CourseKeys()); err == nil {
		t.Error("kingo-pod made the folder for keys")
	}
}
