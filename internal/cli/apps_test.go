package cli

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakePodman records what kingo asks of Podman and answers as one where
// everything exists already.
type fakePodman struct {
	mu    sync.Mutex
	calls [][]string
	ps    string
	onRun func(args []string) // podman run made a container
}

func (f *fakePodman) Run(_ context.Context, in io.Reader, out, _ io.Writer, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	if in != nil {
		io.Copy(io.Discard, in)
	}
	switch args[0] {
	case "info":
		io.WriteString(out, `{"host":{"security":{"rootless":true}},"version":{"Version":"4.9.3"}}`)
	case "ps":
		ps := f.ps
		if ps == "" {
			ps = "[]"
		}
		io.WriteString(out, ps)
	case "run":
		if f.onRun != nil {
			f.onRun(args)
		}
	}
	return nil
}

func (f *fakePodman) called(prefix ...string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if len(c) >= len(prefix) && slices.Equal(c[:len(prefix)], prefix) {
			n++
		}
	}
	return n
}

// appsCoursePreview makes the course name with apps (only n8n) and its
// preview project, and goes into it. n8n's port is one that is free here;
// serve puts a page there that answers as n8n does when it is ready.
func appsCoursePreview(t *testing.T, l *laptop, name string) (dir string, n8nPort int, serve func()) {
	t.Helper()
	// a port so that every app's port stays below 32768, as kingo wants
	// them: Langflow's is n8n's + 2182
	var ln net.Listener
	for i := 0; ln == nil && i < 200; i++ {
		n8nPort = 20000 + rand.IntN(10000)
		ln, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", n8nPort))
	}
	if ln == nil {
		t.Fatal("no free port")
	}
	ln.Close()
	serve = func() {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", n8nPort))
		if err != nil {
			t.Error(err)
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz/readiness" {
				http.NotFound(w, r)
			}
		})}
		go srv.Serve(ln)
		t.Cleanup(func() { srv.Close() })
	}

	src := filepath.Join(l.places.Home, "courses", name)
	if r := l.run("", "course", "new", src); r.code != 0 {
		t.Fatal(r.err)
	}
	spec := filepath.Join(src, "kingo-course.toml")
	data, _ := os.ReadFile(spec)
	text := string(data)
	for old, new := range map[string]string{
		"# port-offset = ": fmt.Sprintf("port-offset = %d\n# was ", n8nPort-5678),
		"# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n": "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n",
	} {
		if !strings.Contains(text, old) {
			t.Fatalf("the starter has no %q", old)
		}
		text = strings.Replace(text, old, new, 1)
	}
	os.WriteFile(spec, []byte(text), 0o644)
	if r := l.run("", "course", "preview", src); r.code != 0 {
		t.Fatalf("preview: %s %s", r.out, r.err)
	}
	dir = filepath.Join(l.places.Home, "kingo-preview", name)
	l.cwd = dir
	return dir, n8nPort, serve
}

func TestAppsUp(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	dir, port, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	f := &fakePodman{onRun: func(args []string) {
		if slices.Contains(args, "kingo-abp-fmba-2027-preview-n8n") {
			serve()
		}
	}}
	l.podman = f
	r := l.run("", "up")
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	contains(t, "err", r.err, fmt.Sprintf("✓ n8n: http://localhost:%d\n", port))
	contains(t, "out", r.out, "✓ The apps of abp-fmba-2027-preview run. To stop them: kingo down\n")
	for _, want := range [][]string{
		{"run", "-d", "--name", "kingo-abp-fmba-2027-preview-postgres"},
		{"run", "-d", "--name", "kingo-abp-fmba-2027-preview-n8n"},
		{"exec", "-i", "kingo-abp-fmba-2027-preview-postgres", "psql"},
	} {
		if f.called(want...) != 1 {
			t.Errorf("not once: %v\n%v", want, f.calls)
		}
	}
	if f.called("run", "-d", "--name", "kingo-abp-fmba-2027-preview-langflow") != 0 {
		t.Error("Langflow started, which the course did not choose")
	}
	if fi, err := os.Stat(l.places.AppsSecrets("abp-fmba-2027-preview")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("secrets: %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "files-for-apps")); err != nil || !fi.IsDir() {
		t.Errorf("files-for-apps: %v", err)
	}
	// keep-id: under rootless Podman on Linux
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c[0] == "run" && slices.Contains(c, "kingo-abp-fmba-2027-preview-n8n") && !slices.Contains(c, "keep-id:uid=1000,gid=1000") {
			t.Errorf("n8n without keep-id: %v", c)
		}
	}
}

func TestAppsUpWithAnotherCourse(t *testing.T) {
	l := newLaptop(t)
	appsCoursePreview(t, l, "abp-fmba-2027")
	f := &fakePodman{ps: `[{"Names":["kingo-om-2027-n8n"],"Id":"a","State":"running","Labels":{"io.kingo.course":"om-2027","io.kingo.app":"n8n"}}]`}
	l.podman = f
	r := l.run("", "up")
	if r.code != 1 || !strings.Contains(r.err, "the apps of om-2027 run now; only one course's apps run at a time. Stop them first: kingo down") {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	if f.called("run") != 0 {
		t.Errorf("started anyway: %v", f.calls)
	}
	r = l.run("", "down")
	if r.code != 0 || f.called("stop", "-t", "10", "kingo-om-2027-n8n") != 1 {
		t.Fatalf("down: %d %s %s %v", r.code, r.out, r.err, f.calls)
	}
	contains(t, "out", r.out, "✓ The apps stopped; their data stays. To start them again: kingo up")
}

func TestAppsWithoutPodman(t *testing.T) {
	l := newLaptop(t)
	appsCoursePreview(t, l, "abp-fmba-2027")
	for goos, how := range map[string]string{"linux": "sudo apt-get install podman", "darwin": "the installer from podman.io (once, with your admin password)"} {
		l.goos = goos
		r := l.run("", "up")
		if r.code != 1 || !strings.Contains(r.err, "the apps of abp-fmba-2027-preview need Podman, which is not on this laptop. Get it with "+how+", then: kingo up") {
			t.Errorf("%s: %d %s", goos, r.code, r.err)
		}
	}
	if r := l.run("", "down"); r.code != 0 || !strings.Contains(r.out, "No apps run: Podman is not on this laptop.") {
		t.Errorf("down: %d %s %s", r.code, r.out, r.err)
	}
}

func TestAppsNeedACourseWithApps(t *testing.T) {
	l := newLaptop(t)
	l.podman = &fakePodman{}
	practice := filepath.Join(l.places.Home, "projects", "practice")
	if r := l.run("", "projects", "new", practice); r.code != 0 {
		t.Fatal(r.err)
	}
	l.cwd = practice
	if r := l.run("", "up"); r.code != 1 || !strings.Contains(r.err, "the project practice has no course, so it has no apps") {
		t.Errorf("no course: %d %s", r.code, r.err)
	}
	src := filepath.Join(l.places.Home, "courses", "om-2027")
	l.run("", "course", "new", src)
	l.run("", "course", "preview", src)
	if r := l.run("", "up", "~/kingo-preview/om-2027"); r.code != 1 || !strings.Contains(r.err, "the course om-2027-preview has no apps") {
		t.Errorf("no apps: %d %s", r.code, r.err)
	}
	if r := l.run("", "up", "~/nowhere"); r.code != 1 || !strings.Contains(r.err, "~/nowhere is no kingo project") {
		t.Errorf("no project: %d %s", r.code, r.err)
	}
}

func TestAppsLogs(t *testing.T) {
	l := newLaptop(t)
	appsCoursePreview(t, l, "abp-fmba-2027")
	f := &fakePodman{}
	l.podman = f
	if r := l.run("", "logs", "langflow"); r.code != 2 || !strings.Contains(r.err, `the course abp-fmba-2027-preview has no app "langflow"; it has postgres, n8n`) {
		t.Errorf("%d %s", r.code, r.err)
	}
	if r := l.run("", "logs"); r.code != 0 || f.called("logs", "--tail", "100", "--names", "kingo-abp-fmba-2027-preview-postgres", "kingo-abp-fmba-2027-preview-n8n") != 1 {
		t.Errorf("%d %s %v", r.code, r.err, f.calls)
	}
}
