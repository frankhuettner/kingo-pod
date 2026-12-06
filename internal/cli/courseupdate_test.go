package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// installedCourse: a laptop with the course abp-fmba-2027 1.0.0 installed
// from its server, a key, and nono and Claude Code, so that kc starts.
func installedCourse(t *testing.T) (*laptop, *courseServer, string) {
	t.Helper()
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	if r := l.run("", "install", l.tls.URL+"/abp-fmba-2027.kp"); r.code != 0 {
		t.Fatalf("install: %s %s", r.out, r.err)
	}
	installed(t, l, "nono", "claude")
	return l, srv, filepath.Join(l.places.Home, "abp-fmba-2027")
}

func courseState(t *testing.T, l *laptop) course.State {
	return course.LoadState(l.places.CourseState("abp-fmba-2027"))
}

// kc asks with the ETag of the last answer; a new version with files only
// it gets and puts in, with the message the students see.
func TestKcGetsANewVersion(t *testing.T) {
	l, srv, dir := installedCourse(t)
	if r := l.run("", "kpc", dir); r.code != 0 || strings.Contains(r.err, "is downloading version") {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	if r := l.run("", "kpc", dir); r.code != 0 {
		t.Fatal(r.err)
	}
	asked := srv.requests()
	if last := asked[len(asked)-1]; !strings.HasPrefix(last, "/abp-fmba-2027.kp \"") {
		t.Errorf("the second kpc asked without the ETag: %v", asked)
	}
	if st := courseState(t, l); st.ETag == "" || st.Missed != "" || st.Checked.IsZero() {
		t.Errorf("state %+v", st)
	}

	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "Workbook 2 is new.", "", map[string]string{"course-material/workbook-2.md": "# 2\n"}))
	r := l.run("", "kpc", dir)
	if r.code != 0 {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	contains(t, "err", r.err, "kingo-pod is downloading version 1.1.0 of the course abp-fmba-2027 …\n",
		"✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.\n  What is new: Workbook 2 is new.\n  course-material/workbook-2.md\n")
	if _, err := os.Stat(filepath.Join(dir, "course-material", "workbook-2.md")); err != nil {
		t.Error(err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" {
		t.Errorf("courses.toml %+v", in)
	}
	if left, _ := filepath.Glob(filepath.Join(l.places.Cache, "courses", "*")); len(left) != 0 {
		t.Errorf("downloads left: %v", left)
	}

}

// A version that needs a new kind of key, or has a new password, waits
// for kingo update; kc says so once and starts with the version it has.
func TestKcLetsAVersionWait(t *testing.T) {
	l, srv, dir := installedCourse(t)
	src := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	spec := filepath.Join(src, course.SpecFile)
	data, _ := os.ReadFile(spec)
	os.WriteFile(spec, []byte(strings.Replace(string(data), `openrouter = { for = ["agents"] }`, `openrouter = { for = ["agents"] }`+"\nanthropic = { for = [\"agents\"] }", 1)), 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "Claude too.", "", nil))
	r := l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! Version 1.1.0 of the course abp-fmba-2027 is ready, but it needs a key for Anthropic. Run kp update to get it. kp update asks you for the key.") {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.0.0" {
		t.Errorf("courses.toml %+v", in)
	}
	if v := courseVersion(t, l, dir); v != "1.0.0" {
		t.Errorf("project at %s", v)
	}
	if st := courseState(t, l); st.Waits == nil || st.Waits.Version != "1.1.0" || st.Waits.Why != "it needs a key for Anthropic" {
		t.Errorf("state %+v", st)
	}
	if r = l.run("", "kpc", dir); r.code != 0 || strings.Contains(r.err, "is ready, but") {
		t.Errorf("again: %d %s", r.code, r.err)
	}
	srv.mu.Lock()
	srv.plain = true // no ETag: kingo reads the head, and knows the file
	srv.mu.Unlock()
	if r = l.run("", "kpc", dir); r.code != 0 || strings.Contains(r.err, "is ready, but") || strings.Contains(r.err, "is downloading version") {
		t.Errorf("without ETag: %d %s", r.code, r.err)
	}
}

// A file kingo refuses it says so once and does not download again, also
// from a server without ETag.
func TestKcRefusesAFileOnce(t *testing.T) {
	l, srv, dir := installedCourse(t)
	first := filepath.Join(t.TempDir(), "first.kp")
	data, _ := os.ReadFile(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", "abp-fmba-2027.kp"))
	os.WriteFile(first, data, 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "More.", "", nil))
	if r := l.run("", "kpc", dir); r.code != 0 || !strings.Contains(r.err, "installed version 1.1.0") {
		t.Fatalf("kpc 1.1.0: %d %s", r.code, r.err)
	}

	// the server goes back to 1.0.0
	srv.put("/abp-fmba-2027.kp", first)
	r := l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! kingo-pod did not take the new package of the course abp-fmba-2027: it holds version 1.0.0, which is not newer than your version 1.1.0. kingo-pod goes on with version 1.1.0.") {
		t.Fatalf("older: %d %s", r.code, r.err)
	}
	if r = l.run("", "kpc", dir); strings.Contains(r.err, "did not take") {
		t.Errorf("said twice: %s", r.err)
	}
	srv.mu.Lock()
	srv.plain = true
	srv.mu.Unlock()
	if r = l.run("", "kpc", dir); strings.Contains(r.err, "did not take") || strings.Contains(r.err, "is downloading version") {
		t.Errorf("without ETag: %s", r.err)
	}

	// the same version with other content: refused from its head, without the download
	os.Remove(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.BuiltFile))
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "More.", "", map[string]string{"course-material/x.md": "x\n"}))
	r = l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "it holds version 1.1.0, which is not newer than your version 1.1.0") || strings.Contains(r.err, "is downloading version") {
		t.Errorf("same version: %d %s", r.code, r.err)
	}

	// a file signed with another key
	os.Remove(l.places.CourseKey("abp-fmba-2027"))
	os.Remove(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.BuiltFile))
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.2.0", "Other key.", "", nil))
	r = l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! kingo-pod did not take the new package of the course abp-fmba-2027: it is signed with another key than the one kingo-pod knows. The package has the key ") ||
		!strings.Contains(r.err, "kingo-pod goes on with version 1.1.0.\n  Take the package only if your teacher told you about a new key. Then run: kp install "+l.tls.URL+"/abp-fmba-2027.kp --new-key\n") {
		t.Errorf("other key: %d %s", r.code, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" {
		t.Errorf("courses.toml %+v", in)
	}
}

// A server that does not answer: kc starts all the same, in time; one
// that is gone (404) changes nothing either.
func TestKcCourseServerHangs(t *testing.T) {
	l, srv, dir := installedCourse(t)
	defer func(w time.Duration) { courseWait = w }(courseWait)
	courseWait = 200 * time.Millisecond
	srv.mu.Lock()
	srv.hang = 10 * time.Second
	srv.mu.Unlock()
	start := time.Now()
	r := l.run("", "kpc", dir)
	if r.code != 0 || time.Since(start) > 3*time.Second {
		t.Fatalf("kpc: %d after %v: %s", r.code, time.Since(start), r.err)
	}
	if st := courseState(t, l); st.Missed != "no answer" {
		t.Errorf("state %+v", st)
	}
	srv.mu.Lock()
	srv.hang, srv.files = 0, map[string]string{}
	srv.mu.Unlock()
	if r = l.run("", "kpc", dir); r.code != 0 || courseState(t, l).Missed != "the server answered 404" {
		t.Errorf("404: %d %s %+v", r.code, r.err, courseState(t, l))
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in == nil {
		t.Error("the course is gone")
	}

	// the line stops in the middle of the head: no answer, not a file
	// kingo refuses
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "More.", "", nil))
	srv.mu.Lock()
	srv.send = 700
	srv.mu.Unlock()
	if r = l.run("", "kpc", dir); r.code != 0 || strings.Contains(r.err, "did not take") || courseState(t, l).Missed != "no answer" {
		t.Errorf("a cut head: %d %s %+v", r.code, r.err, courseState(t, l))
	}
}

// Two kc at once: the second does not ask the server.
func TestKcCourseLocked(t *testing.T) {
	l, srv, dir := installedCourse(t)
	lock := filepath.Join(l.places.State, "courses", "abp-fmba-2027.lock")
	os.MkdirAll(filepath.Dir(lock), 0o700)
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	before := len(srv.requests())
	if r := l.run("", "kpc", dir); r.code != 0 || len(srv.requests()) != before {
		t.Errorf("kpc: %d %s %v", r.code, r.err, srv.requests())
	}
}

// A new password: the version waits for kingo update, which asks for it.
func TestKcNewPasswordWaits(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	srv.put("/om-2027.kp", buildCourse(t, l, "om-2027", "1.0.0", "First.", "pass-one-2027", nil))
	if r := l.run("pass-one-2027\n", "install", l.tls.URL+"/om-2027.kp"); r.code != 0 {
		t.Fatalf("install: %s %s", r.out, r.err)
	}
	installed(t, l, "nono", "claude")
	src := filepath.Join(l.places.Home, "courses", "om-2027")
	setVersion(t, src, "1.1.0", "New password.")
	if r := l.run("pass-two-2027\n", "course", "build", src, "--password"); r.code != 0 {
		t.Fatalf("build: %s %s", r.out, r.err)
	}
	srv.put("/om-2027.kp", filepath.Join(src, "om-2027.kp"))
	dir := filepath.Join(l.places.Home, "om-2027")
	if r := l.run("", "kpc", dir); r.code != 0 || !strings.Contains(r.err, "! Version 1.1.0 of the course om-2027 is ready, but it has a new password. Run kp update to get it. kp update asks you for the new password.") {
		t.Errorf("kpc: %d %s", r.code, r.err)
	}
	if in := installs(t, l).Find("om-2027"); in.Version != "1.0.0" || in.Password != "pass-one-2027" {
		t.Errorf("courses.toml %+v", in)
	}
}

// kingo reads only the head of a file it has: kc on a slow line does not
// wait for more, and kingo update does not download it again (efficiency
// review of step 3).
func TestOnlyTheHeadOfAFileKingoHas(t *testing.T) {
	l, srv, dir := installedCourse(t)
	installed(t, l, versions.Names...)
	srv.mu.Lock()
	srv.send = 4096 // the head and more
	srv.mu.Unlock()
	start := time.Now()
	if r := l.run("", "kpc", dir); r.code != 0 {
		t.Fatal(r.err)
	}
	if st := courseState(t, l); st.Missed != "" || st.Checked.IsZero() {
		t.Errorf("kpc waited for more than the head: %+v", st)
	}
	r := l.run("", "update", "--programs")
	if r.code != 0 {
		t.Fatalf("update: %s %s", r.out, r.err)
	}
	contains(t, "update", r.out, "✓ Version 1.0.0 of the course abp-fmba-2027 is installed already.")
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("kpc and update took %v", d)
	}
}

// A new version kingo cannot put in for a reason on this laptop (here a
// folder it may not write; a full disk alike) is no damaged file: the
// next start tries again (code review of step 3).
func TestKcRetriesWhatTheLaptopStopped(t *testing.T) {
	l, srv, dir := installedCourse(t)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "More.", "", nil))
	store := l.places.Course("abp-fmba-2027")
	os.Chmod(store, 0o500)
	defer os.Chmod(store, 0o755)
	r := l.run("", "kpc", dir)
	if st := courseState(t, l); r.code != 0 || st.Refused != "" || st.Missed != "kingo-pod could not put it in" || strings.Contains(r.err, "did not take") {
		t.Fatalf("kpc: %d %s %+v", r.code, r.err, st)
	}
	os.Chmod(store, 0o755)
	if r = l.run("", "kpc", dir); !strings.Contains(r.err, "✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.") {
		t.Errorf("the next start: %s", r.err)
	}
}

// kingo install and update wait while kc changes the course, and an
// update makes no project the student removed (code review of step 3).
func TestUpdateWaitsAndMakesNoProject(t *testing.T) {
	l, srv, dir := installedCourse(t)
	installed(t, l, versions.Names...)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "More.", "", nil))
	unlock, err := fsx.Lock(l.places.CourseLock("abp-fmba-2027"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan result)
	go func() { done <- l.run("", "install", l.tls.URL+"/abp-fmba-2027.kp") }()
	select {
	case r := <-done:
		t.Fatalf("install did not wait: %s %s", r.out, r.err)
	case <-time.After(500 * time.Millisecond):
	}
	unlock()
	select {
	case r := <-done:
		contains(t, "install", r.out, "✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.\n  What is new: More.")
	case <-time.After(20 * time.Second):
		t.Fatal("install still waits")
	}

	if r := l.run("", "projects", "remove", dir, "--yes"); r.code != 0 {
		t.Fatal(r.err)
	}
	r := l.run("", "update", "--programs")
	contains(t, "update", r.out, "✓ Version 1.1.0 of the course abp-fmba-2027 is installed already.", "The course has no project now. To make one, run: kp install "+l.tls.URL+"/abp-fmba-2027.kp")
	if n := len(projects(t, l).Projects); n != 0 || r.code != 0 {
		t.Errorf("update: %d, %d projects: %s", r.code, n, r.err)
	}
}

// A version that changes the course's apps waits for kingo update, which
// takes it and gets their images first (plan of step 4, part 4d).
func TestKcLetsANewAppsVersionWait(t *testing.T) {
	l, srv, dir := installedCourse(t)
	installed(t, l, versions.Names...)
	spec := filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", 1)
	os.WriteFile(spec, []byte(text), 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "n8n.", "", nil))
	r := l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! Version 1.1.0 of the course abp-fmba-2027 is ready, but it brings the app n8n. Run kp update to get it.") {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.0.0" {
		t.Errorf("courses.toml %+v", in)
	}

	f := &fakePodman{noImages: true}
	l.podman = f
	r = l.run("", "update", "--programs")
	if r.code != 0 {
		t.Fatalf("update: %s %s", r.out, r.err)
	}
	contains(t, "update", r.out, "kingo-pod is downloading the apps of abp-fmba-2027.", "n8n 2.47.7 is on this laptop now.", "✓ The apps of abp-fmba-2027 are on this laptop now.")
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" {
		t.Errorf("courses.toml after update %+v", in)
	}
}

func TestAppsChange(t *testing.T) {
	with := func(on []string, from string, offset int) course.Spec {
		return course.Spec{PortOffset: offset, Apps: course.Apps{On: on, From: from}}
	}
	variant := func(s course.Spec, v string) course.Spec {
		s.Apps.Variants = map[string]string{"jupyter": v}
		return s
	}
	for _, c := range []struct {
		old, new course.Spec
		want     string
	}{
		{course.Spec{}, with([]string{"n8n", "langflow"}, "2.0.0", 2028), "it brings the apps n8n and Langflow"},
		{with([]string{"n8n"}, "2.0.0", 2028), with([]string{"n8n", "langflow"}, "2.0.0", 2028), "it brings the app Langflow"},
		{with([]string{"n8n"}, "2.0.0", 2028), with([]string{"n8n"}, "2.1.0", 2028), "it brings other versions of the apps"},
		{with([]string{"n8n"}, "2.0.0", 2028), with([]string{"n8n"}, "2.0.0", 3028), "it moves the apps to other ports"},
		{with([]string{"n8n", "langflow"}, "2.0.0", 2028), with([]string{"n8n"}, "2.0.0", 2028), ""},
		{with([]string{"n8n"}, "2.0.0", 2028), with([]string{"n8n"}, "2.0.0", 2028), ""},
		{course.Spec{}, course.Spec{}, ""},
		{with([]string{"jupyter"}, "2.0.0", 2028), variant(with([]string{"jupyter"}, "2.0.0", 2028), "ml"), "it brings Jupyter with other packages"},
		{variant(with([]string{"jupyter"}, "2.0.0", 2028), "ml"), with([]string{"jupyter"}, "2.0.0", 2028), "it brings Jupyter with other packages"},
		{variant(with([]string{"jupyter"}, "2.0.0", 2028), "ml"), variant(with([]string{"jupyter"}, "2.0.0", 2028), "ml"), ""},
		{variant(with([]string{"n8n", "jupyter"}, "2.0.0", 2028), "ml"), with([]string{"n8n"}, "2.0.0", 2028), ""},
	} {
		if got := appsChange(c.old, c.new); string(got) != c.want {
			t.Errorf("%+v → %+v: %q", c.old.Apps, c.new.Apps, got)
		}
	}
}

// kp update takes only the course it asks for: another course at the
// same address is refused, never installed, and never asked about with
// Yes marked (code review of part 7l).
func TestUpdateTakesOnlyItsCourse(t *testing.T) {
	l, srv, _ := installedCourse(t)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "other-2027", "1.0.0", "Another.", "", nil))
	r := l.run("", "update", "--programs")
	contains(t, "update", r.out+r.err, "the address of the course abp-fmba-2027 holds another course now, other-2027. kingo-pod takes only abp-fmba-2027 from there. Tell your teacher")
	if in := installs(t, l).Find("other-2027"); in != nil {
		t.Errorf("kp update installed %+v", in)
	}
}
