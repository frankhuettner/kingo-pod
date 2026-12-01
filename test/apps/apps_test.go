//go:build apps

// Package apps_test runs a course's apps in a real Podman, through kingo
// as a student starts it (plan of step 4, part 4a). Only in the CI (job
// "apps", test/apps/podman-setup.sh): it gets about 4 GB of images.
package apps_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
)

type world struct {
	t      *testing.T
	home   string
	bin    string
	places places.Places // kingo's, in home
}

func newWorld(t *testing.T) *world {
	home, err := os.MkdirTemp("", "kingo-apps-")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin", "kingo")
	build := exec.Command("go", "build", "-o", bin, "./cmd/kingo")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	at, err := places.From(home, func(string) string { return "" }) // env has no XDG_*_HOME
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, home: home, bin: bin, places: at}
}

func (w *world) env() []string {
	return []string{"HOME=" + w.home, "PATH=" + os.Getenv("PATH"), "XDG_RUNTIME_DIR=" + os.Getenv("XDG_RUNTIME_DIR"), "TZ=Asia/Seoul"}
}

// kingo runs kingo in dir, without a terminal.
func (w *world) kingo(dir string, args ...string) (code int, out, errOut string) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.bin, args...)
	cmd.Dir, cmd.Env = dir, w.env()
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	code = 0
	if x, ok := err.(*exec.ExitError); ok {
		code = x.ExitCode()
	} else if err != nil {
		w.t.Fatal(err)
	}
	w.t.Logf("kingo %s → %d\n%s%s", strings.Join(args, " "), code, o.String(), e.String())
	return code, o.String(), e.String()
}

// podman runs podman as kingo does, with kingo's home.
func (w *world) podman(stdin string, args ...string) (string, error) {
	cmd := exec.Command("podman", args...)
	cmd.Env = w.env()
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// course makes the course name with the apps on, and its preview project;
// it returns the project's folder.
func (w *world) course(name string, on string) string {
	w.t.Helper()
	src := filepath.Join(w.home, "courses", name)
	if code, _, e := w.kingo(w.home, "course", "new", src); code != 0 {
		w.t.Fatal(e)
	}
	spec := filepath.Join(src, course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = "+on+"\nfrom = \"2.0.0\"\n", 1)
	os.WriteFile(spec, []byte(text), 0o644)
	if code, _, e := w.kingo(w.home, "course", "preview", src); code != 0 {
		w.t.Fatal(e)
	}
	return w.places.Preview(name)
}

// ids are the IDs of the containers of course, by name.
func (w *world) ids(course string) map[string]string {
	out, err := w.podman("", "ps", "-a", "--filter", "label=io.kingo.course="+course, "--format", "json")
	if err != nil {
		w.t.Fatal(out)
	}
	var list []struct {
		Names []string `json:"Names"`
		ID    string   `json:"Id"`
		State string   `json:"State"`
	}
	json.Unmarshal([]byte(out), &list)
	ids := map[string]string{}
	for _, c := range list {
		ids[c.Names[0]] = c.ID + " " + c.State
	}
	return ids
}

// statUID is who owns a file.
func statUID(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

func answers(url string) bool {
	resp, err := http.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func TestAppsInPodman(t *testing.T) {
	w := newWorld(t)
	dir := w.course("apps-2027", `["n8n", "langflow"]`) // ports +2028
	c := "apps-2027-preview"
	pg, n8n, lf := "kingo-"+c+"-postgres", "kingo-"+c+"-n8n", "kingo-"+c+"-langflow"

	start := time.Now()
	code, out, errOut := w.kingo(dir, "up")
	if code != 0 {
		t.Fatalf("up: %d", code)
	}
	t.Logf("the first up took %s", time.Since(start).Round(time.Second))
	for _, want := range []string{"Getting PostgreSQL pg16-trixie …", "Getting n8n 2.47.7 …", "Getting Langflow 1.13.2 …",
		"✓ n8n: http://localhost:7706", "✓ Langflow: http://localhost:9888"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("up did not say %q", want)
		}
	}
	if !strings.Contains(out, "✓ The apps of "+c+" run.") {
		t.Errorf("up: %q", out)
	}
	if !answers("http://127.0.0.1:7706/healthz/readiness") || !answers("http://127.0.0.1:9888/health") {
		t.Error("an app does not answer")
	}
	first := w.ids(c)
	if len(first) != 3 {
		t.Fatalf("containers: %v", first)
	}

	t.Run("a second up changes nothing", func(t *testing.T) {
		code, _, errOut := w.kingo(dir, "up")
		if code != 0 || strings.Contains(errOut, "Getting") {
			t.Fatalf("%d %s", code, errOut)
		}
		if again := w.ids(c); fmt.Sprint(again) != fmt.Sprint(first) {
			t.Errorf("containers changed:\n%v\n%v", first, again)
		}
	})

	t.Run("files-for-apps belongs to the student", func(t *testing.T) {
		for _, k := range []string{n8n, lf} {
			if out, err := w.podman("", "exec", k, "sh", "-c", "echo hi > /files-for-apps/"+k+".txt"); err != nil {
				t.Errorf("%s writes: %s", k, out)
				continue
			}
			fi, err := os.Stat(filepath.Join(dir, "files-for-apps", k+".txt"))
			if err != nil {
				t.Error(err)
				continue
			}
			if st, ok := statUID(fi); !ok || st != uint32(os.Getuid()) {
				t.Errorf("%s's file belongs to uid %d, not %d", k, st, os.Getuid())
			}
			if err := os.Remove(filepath.Join(dir, "files-for-apps", k+".txt")); err != nil {
				t.Errorf("the student cannot delete it: %v", err)
			}
		}
	})

	t.Run("the roles in PostgreSQL", func(t *testing.T) {
		sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
		if err != nil || sec.Postgres.Agent == "" {
			t.Fatalf("secrets: %v", err)
		}
		if fi, _ := os.Stat(w.places.AppsSecrets(c)); fi.Mode().Perm() != 0o600 {
			t.Errorf("secrets file: %v", fi.Mode())
		}
		if out, err := w.podman("CREATE TABLE IF NOT EXISTS public.sales (id int); INSERT INTO public.sales VALUES (1); CREATE TABLE IF NOT EXISTS public.orders (id serial PRIMARY KEY, x int);",
			"exec", "-i", pg, "psql", "-U", "kingo", "-d", "classroom", "-v", "ON_ERROR_STOP=1", "-q"); err != nil {
			t.Fatal(out)
		}
		sql := func(user, pw, db, q string) (string, error) {
			return w.podman("", "exec", "-e", "PGPASSWORD="+pw, pg, "psql", "-h", "127.0.0.1", "-U", user, "-d", db, "-v", "ON_ERROR_STOP=1", "-qAtc", q)
		}
		a, s := sec.Postgres.Agent, sec.Postgres.Student
		for _, c := range []struct {
			what, user, pw, db, q string
			ok                    bool
		}{
			{"agent reads classroom", "agent", a, "classroom", "SELECT count(*) FROM public.sales", true},
			{"agent builds in project", "agent", a, "classroom", "CREATE TABLE project.mine (id serial PRIMARY KEY, x int)", true},
			{"agent builds in public", "agent", a, "classroom", "CREATE TABLE public.mine (x int)", false},
			{"agent changes the course's data", "agent", a, "classroom", "DELETE FROM public.sales", false},
			{"agent into n8n", "agent", a, "n8n", "SELECT 1", false},
			{"agent into langflow", "agent", a, "langflow", "SELECT 1", false},
			{"student writes classroom", "student", s, "classroom", "INSERT INTO public.sales VALUES (2)", true},
			{"student reads what the agent built", "student", s, "classroom", "SELECT count(*) FROM project.mine", true},
			{"student adds to what the agent built, with a serial id", "student", s, "classroom", "INSERT INTO project.mine (x) VALUES (1)", true},
			{"student adds to the course's data, with a serial id", "student", s, "classroom", "INSERT INTO public.orders (x) VALUES (1)", true},
			{"student into n8n", "student", s, "n8n", "SELECT 1", false},
			{"a wrong password", "agent", "wrong", "classroom", "SELECT 1", false},
			{"the superuser without its password", "kingo", "wrong", "postgres", "SELECT 1", false},
		} {
			out, err := sql(c.user, c.pw, c.db, c.q)
			if (err == nil) != c.ok {
				t.Errorf("%s: %v %s", c.what, err, out)
			}
		}
		// from the laptop, through the port, as the agent will come
		psql, err := exec.LookPath("psql")
		if err != nil {
			t.Log("no psql on this runner: the port is not tried")
			return
		}
		for _, c := range []struct {
			what, user, pw string
			ok             bool
		}{{"agent through the port", "agent", a, true}, {"agent, wrong password, through the port", "agent", "wrong", false},
			{"the superuser without its password, through the port", "kingo", "wrong", false}} {
			cmd := exec.Command(psql, "-h", "127.0.0.1", "-p", "7460", "-U", c.user, "-d", "classroom", "-qAtc", "SELECT 1")
			cmd.Env = append(os.Environ(), "PGPASSWORD="+c.pw, "PGCONNECT_TIMEOUT=5")
			out, err := cmd.CombinedOutput()
			if (err == nil) != c.ok {
				t.Errorf("%s: %v %s", c.what, err, out)
			}
		}
	})

	t.Run("down, then up starts the same containers", func(t *testing.T) {
		if code, out, _ := w.kingo(dir, "down"); code != 0 || !strings.Contains(out, "✓ The apps stopped; their data stays.") {
			t.Fatalf("down: %d %s", code, out)
		}
		for name, s := range w.ids(c) {
			if !strings.HasSuffix(s, "exited") {
				t.Errorf("%s: %s", name, s)
			}
		}
		if code, _, _ := w.kingo(dir, "up"); code != 0 {
			t.Fatal("up")
		}
		again := w.ids(c)
		for name, s := range first {
			if strings.Fields(again[name])[0] != strings.Fields(s)[0] {
				t.Errorf("%s made anew", name)
			}
		}
	})

	t.Run("a port another program holds", func(t *testing.T) {
		w.kingo(dir, "down")
		l, err := net.Listen("tcp", "127.0.0.1:7706")
		if err != nil {
			t.Fatal(err)
		}
		code, _, errOut := w.kingo(dir, "up")
		l.Close()
		if code != 1 || !strings.Contains(errOut, "port 7706, which n8n needs, is taken by another program") {
			t.Errorf("%d %s", code, errOut)
		}
		if code, _, _ := w.kingo(dir, "up"); code != 0 {
			t.Fatal("up after the port is free")
		}
	})

	t.Run("one course's apps at a time", func(t *testing.T) {
		other := w.course("other-2027", `["n8n"]`)
		code, _, errOut := w.kingo(other, "up")
		if code != 1 || !strings.Contains(errOut, "the apps of "+c+" run now; only one course's apps run at a time. Stop them first: kingo down") {
			t.Errorf("%d %s", code, errOut)
		}
		if len(w.ids("other-2027-preview")) != 0 {
			t.Error("the other course's apps started")
		}
	})

	t.Run("logs", func(t *testing.T) {
		code, out, _ := w.kingo(dir, "logs", "postgres")
		if code != 0 || !strings.Contains(out, "database system is ready to accept connections") {
			t.Errorf("%d %.500s", code, out)
		}
	})

	t.Run("no socket", func(t *testing.T) {
		out, _ := exec.Command("systemctl", "--user", "is-active", "podman.socket").CombinedOutput()
		if strings.TrimSpace(string(out)) == "active" {
			t.Error("podman.socket runs; kingo must not need it")
		}
	})
	w.kingo(dir, "down")
}
