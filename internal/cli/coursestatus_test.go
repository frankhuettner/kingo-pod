package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// needAnthropic gives the course in ~/courses/abp-fmba-2027 a key for
// Anthropic, as a teacher who adds Claude does.
func needAnthropic(t *testing.T, l *laptop) {
	spec := filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.SpecFile)
	data, _ := os.ReadFile(spec)
	os.WriteFile(spec, []byte(strings.Replace(string(data), `openrouter = { for = ["agents"] }`, `openrouter = { for = ["agents"] }`+"\nanthropic = { for = [\"agents\"] }", 1)), 0o644)
}

// status says the course's version and how kc's last question went, and
// that a version waits; kingo update takes it, and asks for the new key.
func TestStatusAndUpdateWithCourse(t *testing.T) {
	l, srv, dir := installedCourse(t)
	installed(t, l, versions.Names...)
	l.cwd = dir
	if r := l.run("", "kpc"); r.code != 0 {
		t.Fatal(r.err)
	}
	r := l.run("", "status")
	contains(t, "status", r.out, "  Course     abp-fmba-2027 1.0.0 · up to date (checked today 11:40)\n", "What is new: First version.")
	r = l.run("", "status", "--all")
	contains(t, "status --all", r.out, "from "+l.tls.URL+"/abp-fmba-2027.kp", "signed with the key ")

	needAnthropic(t, l)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "Claude too.", "", nil))
	l.run("", "kpc")
	r = l.run("", "status")
	contains(t, "status", r.out, "Version 1.1.0 of the course abp-fmba-2027 is ready. kingo-pod did not put it in yet, because it needs a key for Anthropic. Run kp update to get it",
		"  Course     abp-fmba-2027 1.0.0 · 1.1.0 waits: it needs a key for Anthropic. Get it: kp update\n")

	r = l.run("", "update", "--programs")
	contains(t, "update", r.out, "kingo-pod is looking for a new version of the course abp-fmba-2027.", "✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.\n  What is new: Claude too.",
		`! The course needs a key for Anthropic. Add one with: kp keys add "anthropic key"`)
	if st := courseState(t, l); st.Waits != nil {
		t.Errorf("still waits: %+v", st)
	}
	l.run(anthropicKey+"\n", "keys", "add", "anthropic key")
	r = l.run("", "update", "--programs")
	contains(t, "update again", r.out, "✓ Version 1.1.0 of the course abp-fmba-2027 is installed already.", "✓ Your project for abp-fmba-2027 is in ~/abp-fmba-2027.")
	p := projects(t, l).Projects[0]
	if p.Keys["anthropic"] != "anthropic-key" || p.Keys["openrouter"] != "course-key" || p.Agents != "" {
		t.Errorf("project keys %v agents %q", p.Keys, p.Agents)
	}
	if r = l.run("", "kpc"); !strings.Contains(r.err, "✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.\n  What is new: Claude too.") {
		t.Errorf("kpc: %s", r.err)
	}
}

// kingo update asks for the new password of a version that waits for it.
func TestUpdateAsksTheNewPassword(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	installed(t, l, versions.Names...)
	srv.put("/om-2027.kp", buildCourse(t, l, "om-2027", "1.0.0", "First.", "pass-one-2027", nil))
	if r := l.run("pass-one-2027\n", "install", l.tls.URL+"/om-2027.kp"); r.code != 0 {
		t.Fatal(r.err)
	}
	src := filepath.Join(l.places.Home, "courses", "om-2027")
	setVersion(t, src, "1.1.0", "New password.")
	l.run("pass-two-2027\n", "course", "build", src, "--password")
	srv.put("/om-2027.kp", filepath.Join(src, "om-2027.kp"))
	r := l.run("pass-two-2027\n", "update", "--programs")
	contains(t, "update", r.err, "! om-2027 has a new password. Ask your teacher for it.")
	contains(t, "update", r.out, "✓ kingo-pod installed version 1.1.0 of the course om-2027. You had version 1.0.0.\n  What is new: New password.")
	if in := installs(t, l).Find("om-2027"); in.Password != "pass-two-2027" || in.Version != "1.1.0" {
		t.Errorf("courses.toml %+v", in)
	}
}

// doctor asks the course's server now.
func TestDoctorAsksTheCourse(t *testing.T) {
	l, srv, _ := installedCourse(t)
	r := l.run("", "doctor")
	contains(t, "doctor", r.out, "The server of the course abp-fmba-2027 answers. You have version 1.0.0\n")
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "More.", "", nil))
	r = l.run("", "doctor")
	contains(t, "doctor", r.out, "The server of the course abp-fmba-2027 answers. You have version 1.0.0. The server has version 1.1.0, and kpc gets it at its next start")
	srv.mu.Lock()
	srv.files = map[string]string{}
	srv.mu.Unlock()
	r = l.run("", "doctor")
	contains(t, "doctor", r.out, "kingo-pod could not check the course abp-fmba-2027 at "+l.tls.URL+"/abp-fmba-2027.kp: the server answered with the error 404. kpc starts the course with the version you have, 1.0.0")
}

// Removing the course's project keeps the course without a question;
// uninstall --keys-and-data deletes it, but not the teacher's signing keys.
func TestRemoveAndUninstallWithCourse(t *testing.T) {
	l, _, dir := installedCourse(t)
	r := l.run("", "projects", "remove", dir, "--yes")
	contains(t, "remove", r.out, "kingo-pod keeps the course abp-fmba-2027. To install it in another folder, run: kp install <its address>")
	if installs(t, l).Find("abp-fmba-2027") == nil {
		t.Error("the course is gone")
	}
	// a preview's copy goes with its project
	if r = l.run("", "course", "preview", filepath.Join(l.places.Home, "courses", "abp-fmba-2027")); r.code != 0 {
		t.Fatal(r.err)
	}
	if r = l.run("", "projects", "remove", "~/kingo-pod-preview/abp-fmba-2027", "--yes"); r.code != 0 {
		t.Fatal(r.err)
	}
	if _, err := os.Stat(filepath.Join(l.places.Courses(), "abp-fmba-2027-preview")); err == nil {
		t.Error("the preview's copy stayed")
	}

	r = l.run("", "uninstall", "--yes", "--keys-and-data")
	contains(t, "uninstall", r.out, "Your signing keys for courses stay in ~/.config/kingo-pod/course-keys. Keep them")
	for _, gone := range []string{l.places.CoursesFile(), l.places.Courses(), l.places.CourseState("abp-fmba-2027")} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s stayed", gone)
		}
	}
	if _, err := os.Stat(l.places.CourseKey("abp-fmba-2027")); err != nil {
		t.Errorf("the signing key went: %v", err)
	}
}
