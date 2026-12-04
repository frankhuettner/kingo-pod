package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

// courseServer serves course files with https, as a teacher's website
// does, from a map the test fills: path → file on this laptop.
type courseServer struct {
	mu    sync.Mutex
	dir   string // the test's own folder for the served copies
	files map[string]string
	// asked are the requests, each as its path and its If-None-Match
	asked []string
	// plain: no ETag and no Last-Modified, as some servers do
	plain bool
	// hang: the server takes this long before it answers
	hang time.Duration
	// send: the server sends this many bytes of a file and then nothing
	// for 5 s, as a slow line would; 0: all
	send int
}

func (s *courseServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

func (s *courseServer) put(path, file string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(file)
	if err != nil {
		panic(err)
	}
	// in the test's own folder: a fixed place in os.TempDir() let two test
	// runs at the same time serve each other's packages
	copy := filepath.Join(s.dir, "served-"+strings.ReplaceAll(path, "/", "_"))
	os.WriteFile(copy, data, 0o644)
	s.files[path] = copy
}

func (s *courseServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/to-http": // a redirect from https to http, which Go follows by itself
		http.Redirect(w, r, "http://example.invalid/abp-fmba-2027.kp", http.StatusFound)
		return
	case "/moved.kp":
		http.Redirect(w, r, "/abp-fmba-2027.kp", http.StatusMovedPermanently)
		return
	}
	s.mu.Lock()
	file, ok := s.files[r.URL.Path]
	s.asked = append(s.asked, r.URL.Path+" "+r.Header.Get("If-None-Match"))
	plain, hang, send := s.plain, s.hang, s.send
	s.mu.Unlock()
	if hang > 0 {
		select {
		case <-time.After(hang):
		case <-r.Context().Done():
			return
		}
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(file)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if send > 0 {
		w.Write(data[:send])
		w.(http.Flusher).Flush()
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
		return
	}
	if plain {
		w.Write(data)
		return
	}
	sum := sha256.Sum256(data)
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
	http.ServeContent(w, r, "", time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC), bytes.NewReader(data))
}

// tlsServer starts the course server for the laptop.
func tlsServer(t *testing.T, l *laptop) *courseServer {
	s := &courseServer{dir: t.TempDir(), files: map[string]string{}}
	l.tls = httptest.NewTLSServer(s)
	t.Cleanup(l.tls.Close)
	return s
}

// buildCourse builds version v of the course name in ~/courses/<name> and
// returns its file. A password locks it (and is typed again for each
// later build).
func buildCourse(t *testing.T, l *laptop, name, v, changes, password string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(l.places.Home, "courses", name)
	if _, err := os.Stat(dir); err != nil {
		if r := l.run("", "course", "new", "~/courses/"+name); r.code != 0 {
			t.Fatal(r.err)
		}
	}
	setVersion(t, dir, v, changes)
	for f, text := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
		os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644)
	}
	args := []string{"course", "build", dir}
	stdin := ""
	if password != "" {
		stdin = password + "\n"
		if _, err := os.Stat(filepath.Join(dir, name+".kp")); err != nil {
			args = append(args, "--password")
		}
	}
	if r := l.run(stdin, args...); r.code != 0 {
		t.Fatalf("build %s: %s %s", v, r.out, r.err)
	}
	return filepath.Join(dir, name+".kp")
}

func installs(t *testing.T, l *laptop) *course.Installs {
	t.Helper()
	list, err := course.LoadInstalls(l.places.CoursesFile())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// The address from the teacher: kingo checks the file, remembers the
// key, makes the project with the course's key, and takes new versions,
// but no older one and none signed with another key.
func TestInstallFromAddress(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	addr := l.tls.URL + "/abp-fmba-2027.kp"

	r := l.run("", "install", addr)
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	contains(t, "out", r.out,
		"The course abp-fmba-2027 carries a signature. Its fingerprint is ",
		"If your teacher shared a fingerprint, compare the two. If they are the same, the package comes from your teacher.\nkingo-pod remembers the signature. It takes new versions of the course only with the same signature.\n",
		"You are about to install the course \"abp-fmba-2027\", version 1.0.0.\nIt comes from "+addr+".\nThe course needs a key for OpenRouter.\nThe course opens nothing outside its project folder.",
		"✓ abp-fmba-2027 is a kingo-pod project now (~/abp-fmba-2027).",
		"Open it with: kpc ~/abp-fmba-2027")
	contains(t, "err", r.err, "kingo-pod is downloading the course from "+addr+" …", "✓ kingo-pod put version 1.0.0 of the course abp-fmba-2027 into your project abp-fmba-2027.")
	dir := filepath.Join(l.places.Home, "abp-fmba-2027")
	if _, err := os.Stat(filepath.Join(dir, "course-material", "welcome.md")); err != nil {
		t.Error(err)
	}
	p := projects(t, l).Projects[0]
	if p.Course != "abp-fmba-2027" || p.CourseVersion != "1.0.0" || p.Keys["openrouter"] != "course-key" {
		t.Errorf("project %+v", p)
	}
	in := installs(t, l).Find("abp-fmba-2027")
	if in == nil || in.Address != addr || in.Version != "1.0.0" || in.Password != "" || in.Public == "" {
		t.Fatalf("courses.toml: %+v", in)
	}
	if fi, err := os.Stat(l.places.CoursesFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("courses.toml: %v %v", fi, err)
	}
	if left, _ := filepath.Glob(filepath.Join(l.places.Cache, "courses", "*")); len(left) != 0 {
		t.Errorf("downloads left: %v", left)
	}

	// the same again
	r = l.run("", "install", addr)
	if r.code != 0 || !strings.Contains(r.out, "✓ Version 1.0.0 of the course abp-fmba-2027 is installed already.") ||
		!strings.Contains(r.out, "✓ Your project for abp-fmba-2027 is in ~/abp-fmba-2027.") {
		t.Errorf("again: %d %s %s", r.code, r.out, r.err)
	}

	// a new version, through a redirect on the same server
	old := filepath.Join(t.TempDir(), "old.kp")
	data, _ := os.ReadFile(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", "abp-fmba-2027.kp"))
	os.WriteFile(old, data, 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "Workbook 2 is new.", "", map[string]string{"course-material/workbook-2.md": "# 2\n"}))
	r = l.run("", "install", l.tls.URL+"/moved.kp")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod installed version 1.1.0 of the course abp-fmba-2027. You had version 1.0.0.\n  What is new: Workbook 2 is new.") {
		t.Errorf("1.1.0: %d %s %s", r.code, r.out, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" || in.Address != l.tls.URL+"/moved.kp" {
		t.Errorf("courses.toml after 1.1.0: %+v", in)
	}

	// back to 1.0.0: never
	r = l.run("", "install", old)
	if r.code != 1 || !strings.Contains(r.err, "it holds version 1.0.0 of abp-fmba-2027, which is older than your version 1.1.0. kingo-pod never goes back to an older version") {
		t.Errorf("older: %d %s", r.code, r.err)
	}

	// another key: only with --new-key and a yes
	os.Remove(l.places.CourseKey("abp-fmba-2027"))
	os.Remove(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.BuiltFile))
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.2.0", "New key.", "", nil))
	r = l.run("", "install", addr)
	if r.code != 1 || !strings.Contains(r.err, "this package of abp-fmba-2027 is signed with another key than the one kingo-pod knows") ||
		!strings.Contains(r.err, "kp install "+addr+" --new-key") {
		t.Errorf("another key: %d %s", r.code, r.err)
	}
	r = l.run("", "install", addr, "--new-key")
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod needs your yes for the new key, and it can ask for it only in a terminal") {
		t.Errorf("--new-key without a terminal: %d %s", r.code, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" {
		t.Errorf("courses.toml changed: %+v", in)
	}
}

// kingo course build ends with the line the students type; there is no
// list of courses (Frank, 3 Dec 2026: "ich möchte eigentlich keine
// bibliothek pflegen"); the line is kingo install with example.com, not
// the installer's (4 Dec 2026).
func TestCourseBuildSaysTheLine(t *testing.T) {
	l := newLaptop(t)
	buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	setVersion(t, dir, "1.0.1", "Second.")
	r := l.run("", "course", "build", dir)
	want := "  2. Your students can install it with kp install and its address, for example:\n       kp install https://example.com/abp-fmba-2027.kp\n"
	if r.code != 0 || !strings.Contains(r.out, want) || strings.Contains(r.out+r.err, "list") || strings.Contains(r.out, "curl") {
		t.Errorf("%d %s %s\nwant %s", r.code, r.out, r.err, want)
	}
}

// Before the yes, kingo says what the course brings: its apps and the
// keys it needs (Skizze, Runde 25).
func TestInstallSaysWhatItBrings(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil)
	spec := filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = [\"n8n\", \"langflow\"]\nfrom = \"2.0.0\"\n", 1)
	os.WriteFile(spec, []byte(text), 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.1", "Apps.", "", nil))
	r := l.run("", "install", l.tls.URL+"/abp-fmba-2027.kp")
	contains(t, "install", r.out,
		"The course uses the apps PostgreSQL, n8n and Langflow. kingo-pod downloads them next and runs them in Podman. The first download is a few GB.\nThe course needs a key for OpenRouter.\nThe course opens nothing outside its project folder.\n")
}

// Only https, no name before an @, and no redirect to http.
func TestInstallRefusesAddresses(t *testing.T) {
	l := newLaptop(t)
	tlsServer(t, l)
	for src, want := range map[string]string{
		"http://huettner.io/abp-fmba-2027.kp":           "does not start with https://. kingo-pod gets courses over https only",
		"ftp://huettner.io/abp-fmba-2027.kp":            "does not start with https://",
		"https://uni.edu@evil.example/abp-fmba-2027.kp": "has a name and an @ before the server",
		"https://uni.edu:pw@evil.example/a.kp":          "https://uni.edu:xxxxx@evil.example/a.kp has a name and an @",
		l.tls.URL + "/to-http":                          "the server sends kingo-pod on to another address, and kingo-pod does not take that address",
		l.tls.URL + "/none.kp":                          "The server answered with the error 404: there is no file at this address",
		"huettner.io/abp-fmba-2027.kp":                  "is no file. Name the course package, or the address your teacher gave you",
		"https://exa mple.edu/a.kp":                     "is no address kingo-pod can read",
	} {
		r := l.run("", "install", src)
		if r.code != 1 || !strings.Contains(r.err, want) {
			t.Errorf("%s: %d %s", src, r.code, r.err)
		}
	}
	if _, err := os.Stat(l.places.CoursesFile()); err == nil {
		t.Error("courses.toml written")
	}
}

// A course with a password: three tries; kingo keeps the password for
// the updates; without one on the input, it stops.
func TestInstallWithPassword(t *testing.T) {
	l := newLaptop(t)
	file := buildCourse(t, l, "om-2027", "1.0.0", "First.", "the-right-password", nil)

	r := l.run("", "install", file)
	if r.code != 1 || !strings.Contains(r.err, "om-2027 has a password, and kingo-pod got none. Run kp install in a terminal") {
		t.Errorf("no password: %d %s", r.code, r.err)
	}
	r = l.run("wrong-one\nwrong-two\nwrong-three\n", "install", file)
	if r.code != 1 || strings.Count(r.err, "! That password does not open the course. Try again.") != 2 ||
		!strings.Contains(r.err, "that is not the password of om-2027 either") {
		t.Errorf("three wrong: %d %s", r.code, r.err)
	}
	if left, _ := os.ReadDir(filepath.Join(l.places.Courses(), "om-2027")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	r = l.run("wrong-one\nthe-right-password\n", "install", file)
	if r.code != 0 || !strings.Contains(r.out, "It comes from the file ~/courses/om-2027/om-2027.kp. A course from a package file gets no new versions by itself.") {
		t.Fatalf("second try: %d %s %s", r.code, r.out, r.err)
	}
	if in := installs(t, l).Find("om-2027"); in == nil || in.Password != "the-right-password" || in.Address != "" {
		t.Errorf("courses.toml: %+v", in)
	}

	// the next version opens with the password kingo keeps
	file = buildCourse(t, l, "om-2027", "1.1.0", "More.", "the-right-password", nil)
	if r = l.run("", "install", file); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod installed version 1.1.0 of the course om-2027. You had version 1.0.0.\n  What is new: More.") {
		t.Errorf("1.1.0: %d %s %s", r.code, r.out, r.err)
	}
}

// The installer's line: setup with the course's address installs it, and
// makes no practice project.
func TestSetupWithCourse(t *testing.T) {
	l := setupLaptop(t)
	srv := tlsServer(t, l)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	addr := l.tls.URL + "/abp-fmba-2027.kp"
	r := l.run("", "setup", "--course", addr)
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	contains(t, "out", r.out, "✓ abp-fmba-2027 is a kingo-pod project now (~/abp-fmba-2027).", "✓ kingo-pod is set up.",
		`! The course needs a key for OpenRouter. Add one with: kp keys add "course key"`+"\n")
	if _, err := os.Stat(filepath.Join(l.places.Home, "projects", "practice")); err == nil {
		t.Error("a practice project too")
	}
	r = l.run("", "setup", "--course", "http://huettner.io/x.kp")
	if r.code != 0 || !strings.Contains(r.err, "kingo-pod gets courses over https only\n  Install the course later: kp install http://huettner.io/x.kp") {
		t.Errorf("bad address: %d %s", r.code, r.err)
	}
}
