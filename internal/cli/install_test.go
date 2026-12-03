package cli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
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
	copy := filepath.Join(os.TempDir(), "kingo-served-"+strings.ReplaceAll(path, "/", "_"))
	os.WriteFile(copy, data, 0o644)
	s.files[path] = copy
}

func (s *courseServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/to-http": // a redirect from https to http, which Go follows by itself
		http.Redirect(w, r, "http://example.invalid/abp-fmba-2027.kingo", http.StatusFound)
		return
	case "/moved.kingo":
		http.Redirect(w, r, "/abp-fmba-2027.kingo", http.StatusMovedPermanently)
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
	s := &courseServer{files: map[string]string{}}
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
		if _, err := os.Stat(filepath.Join(dir, name+".kingo")); err != nil {
			args = append(args, "--password")
		}
	}
	if r := l.run(stdin, args...); r.code != 0 {
		t.Fatalf("build %s: %s %s", v, r.out, r.err)
	}
	return filepath.Join(dir, name+".kingo")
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
	srv.put("/abp-fmba-2027.kingo", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	addr := l.tls.URL + "/abp-fmba-2027.kingo"

	r := l.run("", "install", addr)
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	contains(t, "out", r.out,
		"The course abp-fmba-2027 is signed with the key ",
		"kingo remembers it: its new versions must carry the same signature.",
		"abp-fmba-2027, version 1.0.0\n  from "+addr+"\n  It needs a key for OpenRouter.\n  It opens nothing outside its project.",
		"✓ abp-fmba-2027 is a kingo project now (~/abp-fmba-2027).",
		"Open it with: kc ~/abp-fmba-2027")
	contains(t, "err", r.err, "Getting "+addr+" …", "✓ The course abp-fmba-2027 1.0.0 is in abp-fmba-2027 now.")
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
	if r.code != 0 || !strings.Contains(r.out, "✓ abp-fmba-2027 1.0.0 is installed already.") ||
		!strings.Contains(r.out, "✓ Your project for abp-fmba-2027: ~/abp-fmba-2027.") {
		t.Errorf("again: %d %s %s", r.code, r.out, r.err)
	}

	// a new version, through a redirect on the same server
	old := filepath.Join(t.TempDir(), "old.kingo")
	data, _ := os.ReadFile(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", "abp-fmba-2027.kingo"))
	os.WriteFile(old, data, 0o644)
	srv.put("/abp-fmba-2027.kingo", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "Workbook 2 is new.", "", map[string]string{"course-material/workbook-2.md": "# 2\n"}))
	r = l.run("", "install", l.tls.URL+"/moved.kingo")
	if r.code != 0 || !strings.Contains(r.out, "✓ abp-fmba-2027 1.1.0 is here (before: 1.0.0): Workbook 2 is new.") {
		t.Errorf("1.1.0: %d %s %s", r.code, r.out, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" || in.Address != l.tls.URL+"/moved.kingo" {
		t.Errorf("courses.toml after 1.1.0: %+v", in)
	}

	// back to 1.0.0: never
	r = l.run("", "install", old)
	if r.code != 1 || !strings.Contains(r.err, "it holds abp-fmba-2027 1.0.0, older than your 1.1.0. kingo never goes back") {
		t.Errorf("older: %d %s", r.code, r.err)
	}

	// another key: only with --new-key and a yes
	os.Remove(l.places.CourseKey("abp-fmba-2027"))
	os.Remove(filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.BuiltFile))
	srv.put("/abp-fmba-2027.kingo", buildCourse(t, l, "abp-fmba-2027", "1.2.0", "New key.", "", nil))
	r = l.run("", "install", addr)
	if r.code != 1 || !strings.Contains(r.err, "this file of abp-fmba-2027 is signed with another key than the one kingo knows") ||
		!strings.Contains(r.err, "kingo install "+addr+" --new-key") {
		t.Errorf("another key: %d %s", r.code, r.err)
	}
	r = l.run("", "install", addr, "--new-key")
	if r.code != 1 || !strings.Contains(r.err, "a new key needs your yes: run in a terminal") {
		t.Errorf("--new-key without a terminal: %d %s", r.code, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.1.0" {
		t.Errorf("courses.toml changed: %+v", in)
	}
}

// writeList writes the list of courses of the laptop (KINGO_COURSE_LIST).
func writeList(t *testing.T, l *laptop, text string) {
	t.Helper()
	if err := os.WriteFile(strings.TrimPrefix(l.env["KINGO_COURSE_LIST"], "file://"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// publicOf is the public key of the teacher's key for the course name, as
// the list names it.
func publicOf(t *testing.T, l *laptop, name string) string {
	t.Helper()
	k, err := course.LoadKey(l.places.CourseKey(name), name)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k.Public)
}

// A course by its name in the list of courses (step 5, part 5c): kingo
// takes it only with the key the list names, also from its address
// (Frank, 3 Dec 2026: "Liste nennt den Schlüssel").
func TestInstallByName(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	srv.put("/abp-fmba-2027.kingo", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	srv.put("/xyz-2027.kingo", buildCourse(t, l, "xyz-2027", "1.0.0", "First version.", "", nil))
	addr := l.tls.URL + "/abp-fmba-2027.kingo"
	other, _, _ := ed25519.GenerateKey(nil)
	writeList(t, l, "format = 1\n\n"+
		course.Entry("abp-fmba-2027", "Applied Business Project", addr, publicOf(t, l, "abp-fmba-2027"))+"\n"+
		course.Entry("xyz-2027", "Another", l.tls.URL+"/xyz-2027.kingo", base64.StdEncoding.EncodeToString(other)))

	// without a terminal, the list
	if r := l.run("", "install"); r.code != 0 || !strings.Contains(r.out, "abp-fmba-2027            Applied Business Project\n") ||
		!strings.Contains(r.out, "Install one: kingo install <its name>") {
		t.Errorf("the list: %d %s %s", r.code, r.out, r.err)
	}
	// an entry kingo cannot take: the list says so, the others stay
	data, _ := os.ReadFile(strings.TrimPrefix(l.env["KINGO_COURSE_LIST"], "file://"))
	writeList(t, l, string(data)+"\n[courses.slip-2027]\ntitle = 'Slip'\naddress = 'https://<where you upload it>/slip-2027.kingo'\nkey = 'AAAA'\n")
	if r := l.run("", "install"); r.code != 0 || !strings.Contains(r.out, "abp-fmba-2027") ||
		!strings.Contains(r.err, "! The list of courses has an entry kingo cannot take: the address of slip-2027") {
		t.Errorf("a slip in the list: %d %s %s", r.code, r.out, r.err)
	}
	writeList(t, l, string(data))
	r := l.run("", "install", "abp-fmba-2027")
	if r.code != 0 || !strings.Contains(r.out, "is signed with the key ") || !strings.Contains(r.out, ", which the list of courses names for it.") {
		t.Fatalf("by name: %d %s %s", r.code, r.out, r.err)
	}
	if in := installs(t, l).Find("abp-fmba-2027"); in == nil || in.Address != addr {
		t.Errorf("courses.toml: %+v", in)
	}
	// another key than the list's: by name, and by address
	for _, src := range []string{"xyz-2027", l.tls.URL + "/xyz-2027.kingo"} {
		if r := l.run("", "install", src); r.code != 1 || !strings.Contains(r.err, "the list of courses names another key for xyz-2027") {
			t.Errorf("%s: %d %s", src, r.code, r.err)
		}
	}
	if r := l.run("", "install", "nothere-2027"); r.code != 1 || !strings.Contains(r.err, "nothere-2027 is not in the list of courses. Ask your teacher for its address") {
		t.Errorf("not listed: %d %s", r.code, r.err)
	}
	// a name whose address holds another course
	writeList(t, l, "format = 1\n"+course.Entry("wrong-2027", "Wrong", l.tls.URL+"/xyz-2027.kingo", base64.StdEncoding.EncodeToString(other)))
	if r := l.run("", "install", "wrong-2027"); r.code != 1 || !strings.Contains(r.err, "but the file there holds the course xyz-2027") {
		t.Errorf("another course at the address: %d %s", r.code, r.err)
	}
	// also when that other course is here already
	writeList(t, l, "format = 1\n"+course.Entry("wrong-2027", "Wrong", addr, publicOf(t, l, "abp-fmba-2027")))
	if r := l.run("", "install", "wrong-2027"); r.code != 1 || !strings.Contains(r.err, "but the file there holds the course abp-fmba-2027") {
		t.Errorf("another course at the address, installed: %d %s %s", r.code, r.out, r.err)
	}
	writeList(t, l, "format = 2\n")
	if r := l.run("", "install", "abp-fmba-2027"); r.code != 1 || !strings.Contains(r.err, "the list of courses needs a newer kingo") {
		t.Errorf("format 2: %d %s", r.code, r.err)
	}
	// without the list, an address as before, and kingo says so
	l.env["KINGO_COURSE_LIST"] = "file:///nothing/here.toml"
	if r := l.run("", "install", l.tls.URL+"/xyz-2027.kingo"); r.code != 0 || !strings.Contains(r.err, "! kingo could not read the list of courses (") {
		t.Errorf("no list: %d %s %s", r.code, r.out, r.err)
	}
}

// kingo course build says how the course gets into the list of courses;
// when the list has its name with another key, that students would not
// take the file (step 5, part 5c).
func TestCourseBuildSaysTheListEntry(t *testing.T) {
	l := newLaptop(t)
	buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil)
	dir := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	setVersion(t, dir, "1.0.1", "Second.")
	r := l.run("", "course", "build", dir)
	want := course.Entry("abp-fmba-2027", "abp-fmba-2027", "https://<where you upload it>/abp-fmba-2027.kingo", publicOf(t, l, "abp-fmba-2027"))
	if r.code != 0 || !strings.Contains(r.out, "install it by its name (kingo install abp-fmba-2027)") || !strings.Contains(r.out, want) {
		t.Errorf("%d %s %s\nwant %s", r.code, r.out, r.err, want)
	}
	other, _, _ := ed25519.GenerateKey(nil)
	writeList(t, l, "format = 1\n"+course.Entry("abp-fmba-2027", "Theirs", "https://elsewhere.edu/abp-fmba-2027.kingo", base64.StdEncoding.EncodeToString(other)))
	setVersion(t, dir, "1.0.2", "Third.")
	r = l.run("", "course", "build", dir)
	if r.code != 0 || !strings.Contains(r.err, "! The list of courses has abp-fmba-2027 with another key") || strings.Contains(r.out, "To list it") {
		t.Errorf("listed with another key: %d %s %s", r.code, r.out, r.err)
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
	srv.put("/abp-fmba-2027.kingo", buildCourse(t, l, "abp-fmba-2027", "1.0.1", "Apps.", "", nil))
	r := l.run("", "install", l.tls.URL+"/abp-fmba-2027.kingo")
	contains(t, "install", r.out,
		"  Its apps: PostgreSQL, n8n and Langflow, which kingo gets next (a few GB the first time) and runs in Podman.\n  It needs a key for OpenRouter.\n  It opens nothing outside its project.\n")
}

// Only https, no name before an @, and no redirect to http.
func TestInstallRefusesAddresses(t *testing.T) {
	l := newLaptop(t)
	tlsServer(t, l)
	for src, want := range map[string]string{
		"http://huettner.io/abp-fmba-2027.kingo":           "does not start with https://. kingo gets courses over https only",
		"ftp://huettner.io/abp-fmba-2027.kingo":            "does not start with https://",
		"https://uni.edu@evil.example/abp-fmba-2027.kingo": "has a name and an @ before the server",
		"https://uni.edu:pw@evil.example/a.kingo":          "https://uni.edu:xxxxx@evil.example/a.kingo has a name and an @",
		l.tls.URL + "/to-http":                             "the server sends kingo on to another address, which kingo does not take",
		l.tls.URL + "/none.kingo":                          "answered 404",
		"huettner.io/abp-fmba-2027.kingo":                  "is no file. Name the course file, or the address your teacher gave you",
		"https://exa mple.edu/a.kingo":                     "is no address kingo can read",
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
	if r.code != 1 || !strings.Contains(r.err, "om-2027 has a password, and kingo got none: run kingo install in a terminal") {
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
	if r.code != 0 || !strings.Contains(r.out, "from ~/courses/om-2027/om-2027.kingo; a course from a file gets no new versions by itself") {
		t.Fatalf("second try: %d %s %s", r.code, r.out, r.err)
	}
	if in := installs(t, l).Find("om-2027"); in == nil || in.Password != "the-right-password" || in.Address != "" {
		t.Errorf("courses.toml: %+v", in)
	}

	// the next version opens with the password kingo keeps
	file = buildCourse(t, l, "om-2027", "1.1.0", "More.", "the-right-password", nil)
	if r = l.run("", "install", file); r.code != 0 || !strings.Contains(r.out, "✓ om-2027 1.1.0 is here (before: 1.0.0): More.") {
		t.Errorf("1.1.0: %d %s %s", r.code, r.out, r.err)
	}
}

// The installer's line: setup with the course's address installs it, and
// makes no practice project.
func TestSetupWithCourse(t *testing.T) {
	l := setupLaptop(t)
	srv := tlsServer(t, l)
	srv.put("/abp-fmba-2027.kingo", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	addr := l.tls.URL + "/abp-fmba-2027.kingo"
	r := l.run("", "setup", "--course", addr)
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	contains(t, "out", r.out, "✓ abp-fmba-2027 is a kingo project now (~/abp-fmba-2027).", "✓ kingo is set up.",
		`! The course needs a key for OpenRouter. Add it: kingo keys add "course key"`+"\n")
	if _, err := os.Stat(filepath.Join(l.places.Home, "projects", "practice")); err == nil {
		t.Error("a practice project too")
	}
	r = l.run("", "setup", "--course", "http://huettner.io/x.kingo")
	if r.code != 0 || !strings.Contains(r.err, "kingo gets courses over https only\n  Install the course later: kingo install http://huettner.io/x.kingo") {
		t.Errorf("bad address: %d %s", r.code, r.err)
	}
}
