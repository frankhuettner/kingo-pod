package apps

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOffsetFor(t *testing.T) {
	cases := []struct {
		name string
		year int
		want int
	}{
		{"abp-fmba-2027", 1999, 2028}, // Skizze, "Ports": Langflow 9888
		{"fmba-2026", 1999, 2032},     // Frank: "f->6 … year 2026 gives 9892"
		{"om", 2026, 2041},            // no year in the name: this year
		{"om-20271", 2026, 2041},      // not a year
		{"x-2030-b", 2026, 2054},
	}
	for _, c := range cases {
		if got := OffsetFor(c.name, c.year); got != c.want {
			t.Errorf("OffsetFor(%q, %d) = %d, want %d", c.name, c.year, got, c.want)
		}
	}
	if MaxOffset != 32767-7860 {
		t.Errorf("MaxOffset = %d", MaxOffset)
	}
}

func TestSets(t *testing.T) {
	if !HasSet("2.0.0") || HasSet("9.9.9") {
		t.Fatalf("sets: %v", Sets())
	}
	for _, a := range table {
		img, err := Course{Name: "x", From: "2.0.0"}.Image(a.Name)
		if err != nil || !strings.HasPrefix(img.Ref(), "docker.io/") || !strings.Contains(img.Ref(), "@sha256:") || len(img.Digest) != 71 {
			t.Errorf("%s: %+v %v", a.Name, img, err)
		}
	}
	if _, err := (Course{Name: "x", From: "9.9.9"}).Image("n8n"); err == nil || !strings.Contains(err.Error(), "kingo update") {
		t.Errorf("unknown set: %v", err)
	}
}

func testCourse(t *testing.T) Course {
	return Course{Name: "abp-fmba-2027", Offset: 2028, On: []string{"n8n", "langflow"}, From: "2.0.0", Dir: t.TempDir()}
}

func TestRunArgs(t *testing.T) {
	c := testCourse(t)
	m := &Manager{TZ: "Asia/Seoul"}
	var sec Secrets
	sec.Postgres.N8n = "n8npassword"
	sec.N8n.EncryptionKey = "encryptionkey"
	n8n, _ := Lookup("n8n")
	args, env, err := m.runArgs(c, n8n, sec, true)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(args, " ")
	for _, want := range []string{
		"run -d --name kingo-abp-fmba-2027-n8n",
		"--label io.kingo.course=abp-fmba-2027 --label io.kingo.app=n8n",
		"--network kingo-abp-fmba-2027",
		"-p 127.0.0.1:7706:5678",
		"-v kingo-abp-fmba-2027-n8n:/home/node/.n8n",
		"-v " + filepath.Join(c.Dir, "files-for-apps") + ":/files-for-apps",
		"--userns keep-id:uid=1000,gid=1000",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("no %q in %s", want, line)
		}
	}
	if !strings.HasPrefix(args[len(args)-1], "docker.io/n8nio/n8n@sha256:") {
		t.Errorf("the image comes last: %s", args[len(args)-1])
	}
	if strings.Contains(line, "n8npassword") || strings.Contains(line, "encryptionkey") || strings.Contains(line, "-e ") {
		t.Errorf("a secret on the command line: %s", line)
	}
	for _, want := range []string{"DB_POSTGRESDB_HOST=kingo-abp-fmba-2027-postgres", "DB_POSTGRESDB_PASSWORD=n8npassword",
		"N8N_ENCRYPTION_KEY=encryptionkey", "WEBHOOK_URL=http://localhost:7706/", "TZ=Asia/Seoul", "N8N_RESTRICT_FILE_ACCESS_TO=/files-for-apps"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %v", want, env)
		}
	}
	if !slices.IsSorted(env) {
		t.Errorf("env not sorted: %v", env)
	}

	// without rootless Podman under Linux: no keep-id
	args, _, _ = m.runArgs(c, n8n, sec, false)
	if slices.Contains(args, "--userns") {
		t.Errorf("keep-id without rootless Linux: %v", args)
	}
	// PostgreSQL: no files-for-apps/, no keep-id
	pg, _ := Lookup("postgres")
	args, env, _ = m.runArgs(c, pg, sec, true)
	if line := strings.Join(args, " "); strings.Contains(line, "files-for-apps") || strings.Contains(line, "--userns") || !strings.Contains(line, "-p 127.0.0.1:7460:5432") {
		t.Errorf("postgres: %s", line)
	}
	if !slices.Contains(env, "POSTGRES_USER=kingo") {
		t.Errorf("postgres env: %v", env)
	}
	// no empty variable: no TZ known
	_, env, _ = (&Manager{}).runArgs(c, pg, sec, true)
	if slices.ContainsFunc(env, func(e string) bool { return strings.HasSuffix(e, "=") }) {
		t.Errorf("empty variable: %v", env)
	}
}

func TestLangflowArgs(t *testing.T) {
	c := testCourse(t)
	var sec Secrets
	sec.Postgres.Langflow = "lfpw"
	sec.Langflow.SecretKey = "fernet"
	lf, _ := Lookup("langflow")
	args, env, _ := (&Manager{}).runArgs(c, lf, sec, true)
	if line := strings.Join(args, " "); !strings.Contains(line, "-p 127.0.0.1:9888:7860") || !strings.Contains(line, "kingo-abp-fmba-2027-langflow:/app/data") {
		t.Errorf("langflow: %s", line)
	}
	for _, want := range []string{"LANGFLOW_DATABASE_URL=postgresql://langflow:lfpw@kingo-abp-fmba-2027-postgres:5432/langflow",
		"LANGFLOW_SECRET_KEY=fernet", "LANGFLOW_AUTO_LOGIN=true"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %v", want, env)
		}
	}
}

// fake is a Podman that only records what kingo asks of it.
type fake struct {
	calls    [][]string
	stdin    []string
	envFiles []string // what each --env-file held when podman run read it
	ps       string   // what ps answers
	missing  map[string]bool
	failOn   string // the first argument of a call that fails
	notReady int    // PostgreSQL answers pg_isready only after so many tries
	tries    int
}

type exitErr int

func (e exitErr) Error() string { return "exit status " + strconv.Itoa(int(e)) }
func (e exitErr) ExitCode() int { return int(e) }

func (f *fake) Run(_ context.Context, in io.Reader, out, errOut io.Writer, args ...string) error {
	f.calls = append(f.calls, args)
	if in != nil {
		b, _ := io.ReadAll(in)
		f.stdin = append(f.stdin, string(b))
	}
	if args[0] == f.failOn {
		fmt.Fprintln(errOut, "Error: it went wrong")
		return exitErr(125)
	}
	switch {
	case args[0] == "info":
		io.WriteString(out, `{"host":{"security":{"rootless":true}},"version":{"Version":"4.9.3"}}`)
	case args[0] == "ps":
		io.WriteString(out, f.ps)
	case len(args) == 3 && args[1] == "exists":
		if f.missing[args[0]+" "+args[2]] {
			return exitErr(1)
		}
	case slices.Contains(args, "pg_isready"):
		f.tries++
		if f.tries <= f.notReady {
			return exitErr(2)
		}
	case slices.Contains(args, "psql") && f.tries <= f.notReady:
		fmt.Fprintln(errOut, "psql: error: the database system is starting up")
		return exitErr(2)
	case args[0] == "run":
		i := slices.Index(args, "--env-file")
		data, err := os.ReadFile(args[i+1])
		if err != nil {
			return err
		}
		f.envFiles = append(f.envFiles, string(data))
	}
	return nil
}

func (f *fake) called(prefix ...string) [][]string {
	var out [][]string
	for _, c := range f.calls {
		if len(c) >= len(prefix) && slices.Equal(c[:len(prefix)], prefix) {
			out = append(out, c)
		}
	}
	return out
}

// postgresOnly is a course of which only PostgreSQL runs, so that Up waits
// for no web page; on a port that is free here.
func postgresOnly(t *testing.T) Course {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return Course{Name: "om-2027", Offset: port - 5432, From: "2.0.0", Dir: t.TempDir()}
}

func newManager(t *testing.T, f *fake) *Manager {
	dir := t.TempDir()
	return &Manager{Podman: f, GOOS: "linux", Secrets: filepath.Join(dir, "apps", "om-2027.toml"), Temp: filepath.Join(dir, "tmp"),
		Say: func(string, ...any) {}}
}

func TestUpMakesWhatIsMissing(t *testing.T) {
	c := postgresOnly(t)
	f := &fake{ps: "[]", missing: map[string]bool{
		"network kingo-om-2027": true, "volume kingo-om-2027-postgres": true,
		"image docker.io/pgvector/pgvector@" + sets["2.0.0"]["postgres"].Digest: true,
	}}
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]string{
		{"network", "create", "--label", "io.kingo.course=om-2027", "kingo-om-2027"},
		{"pull", "-q", sets["2.0.0"]["postgres"].Ref()},
		{"volume", "create", "--label", "io.kingo.course=om-2027", "kingo-om-2027-postgres"},
		{"run", "-d", "--name", "kingo-om-2027-postgres"},
		{"exec", "kingo-om-2027-postgres", "pg_isready"},
		{"exec", "-i", "kingo-om-2027-postgres", "psql", "-U", "kingo"},
	} {
		if len(f.called(want...)) != 1 {
			t.Errorf("not once: %v\ncalls: %v", want, f.calls)
		}
	}
	sec, err := LoadSecrets(m.Secrets)
	if err != nil || sec.Postgres.Agent == "" {
		t.Fatalf("secrets: %+v %v", sec, err)
	}
	if fi, err := os.Stat(m.Secrets); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("secrets file: %v %v", fi.Mode(), err)
	}
	if len(f.envFiles) != 1 || !strings.Contains(f.envFiles[0], "POSTGRES_PASSWORD="+sec.Postgres.Kingo+"\n") {
		t.Errorf("env file: %q", f.envFiles)
	}
	if left, _ := os.ReadDir(m.Temp); len(left) != 0 {
		t.Errorf("env file left behind: %v", left)
	}
	for _, call := range f.calls {
		if strings.Contains(strings.Join(call, " "), sec.Postgres.Kingo) {
			t.Errorf("a password on the command line: %v", call)
		}
	}
	if len(f.stdin) != 2 || f.stdin[0] != HBA || !strings.HasPrefix(f.stdin[1], "SELECT pg_reload_conf();\n") ||
		!strings.Contains(f.stdin[1], "ALTER ROLE agent PASSWORD '"+sec.Postgres.Agent+"'") {
		t.Errorf("podman exec got: %q", f.stdin)
	}
	if !strings.Contains(f.envFiles[0], "POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256\n") {
		t.Errorf("env file: %q", f.envFiles[0])
	}
	if fi, err := os.Stat(filepath.Join(c.Dir, "files-for-apps")); err != nil || !fi.IsDir() {
		t.Errorf("files-for-apps: %v", err)
	}
}

// ps answers what one podman run made: the container, running or not.
func psOf(f *fake, course, state string) string {
	run := f.called("run")[0]
	sum := ""
	for i, a := range run {
		if a == "--label" && strings.HasPrefix(run[i+1], labelConfig+"=") {
			sum = strings.TrimPrefix(run[i+1], labelConfig+"=")
		}
	}
	return fmt.Sprintf(`[{"Names":["kingo-%s-postgres"],"Id":"abc","State":%q,"Labels":{"io.kingo.course":%q,"io.kingo.app":"postgres","io.kingo.config":%q}}]`,
		course, state, course, sum)
}

func TestUpAgain(t *testing.T) {
	c := postgresOnly(t)
	first := &fake{ps: "[]", missing: map[string]bool{}}
	m := newManager(t, first)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}

	// running, made the same way: nothing to do
	f := &fake{ps: psOf(first, "om-2027", "running")}
	m.Podman = f
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.called("run")) != 0 || len(f.called("rm")) != 0 || len(f.called("start")) != 0 {
		t.Errorf("a second start changed something: %v", f.calls)
	}

	// stopped: started, not made anew
	f = &fake{ps: psOf(first, "om-2027", "exited")}
	m.Podman = f
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.called("start", "kingo-om-2027-postgres")) != 1 || len(f.called("run")) != 0 {
		t.Errorf("a stopped container: %v", f.calls)
	}

	// made another way (here: another port): made anew, the volume stays
	f = &fake{ps: psOf(first, "om-2027", "running")}
	m.Podman = f
	c.Offset++
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.called("rm", "-f")) != 1 || len(f.called("run")) != 1 || len(f.called("volume", "rm")) != 0 {
		t.Errorf("a container made another way: %v", f.calls)
	}
}

func TestUpWaitsForPostgres(t *testing.T) {
	c := postgresOnly(t)
	f := &fake{ps: "[]", notReady: 2}
	if err := newManager(t, f).Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if f.tries != 3 {
		t.Errorf("asked pg_isready %d times", f.tries)
	}

	f = &fake{ps: "[]", notReady: 1000}
	m := newManager(t, f)
	m.PostgresWait = 2 * time.Second
	if err := m.Up(context.Background(), c); err == nil || err.Error() != "PostgreSQL did not get ready in 2s. See: kingo logs postgres" {
		t.Errorf("got %v", err)
	}
	if len(f.called("exec", "-i")) != 0 {
		t.Error("psql ran before PostgreSQL was ready")
	}
}

func TestUpWithAnotherCourse(t *testing.T) {
	c := postgresOnly(t)
	first := &fake{ps: "[]"}
	if err := newManager(t, first).Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f := &fake{ps: strings.ReplaceAll(psOf(first, "abp-fmba-2027", "running"), "om-2027", "abp-fmba-2027")}
	err := newManager(t, f).Up(context.Background(), c)
	var other *OtherCourseError
	if !errors.As(err, &other) || !slices.Equal(other.Courses, []string{"abp-fmba-2027"}) || !strings.Contains(err.Error(), "only one course's apps run at a time") {
		t.Fatalf("got %v", err)
	}
	if len(f.called("run")) != 0 {
		t.Errorf("started anyway: %v", f.calls)
	}
}

func TestUpPortTaken(t *testing.T) {
	c := postgresOnly(t)
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 5432+c.Offset))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f := &fake{ps: "[]"}
	err = newManager(t, f).Up(context.Background(), c)
	var pe *PortError
	if !errors.As(err, &pe) || pe.Port != 5432+c.Offset || !strings.Contains(err.Error(), "PostgreSQL needs, is taken by another program") {
		t.Fatalf("got %v", err)
	}
	if len(f.called("run")) != 0 {
		t.Errorf("ran anyway: %v", f.calls)
	}
}

func TestPodmanError(t *testing.T) {
	c := postgresOnly(t)
	f := &fake{ps: "[]", failOn: "run"}
	err := newManager(t, f).Up(context.Background(), c)
	if err == nil || err.Error() != "PostgreSQL: podman run -d: it went wrong" {
		t.Fatalf("got %v", err)
	}
}

func TestSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apps", "x.toml")
	a, err := EnsureSecrets(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Postgres.Kingo) != 32 || a.Postgres.Kingo == a.Postgres.Agent {
		t.Errorf("passwords: %+v", a.Postgres)
	}
	if key, err := base64.URLEncoding.DecodeString(a.Langflow.SecretKey); err != nil || len(key) != 32 {
		t.Errorf("Langflow's key is no Fernet key: %q %v", a.Langflow.SecretKey, err)
	}
	b, err := EnsureSecrets(path)
	if err != nil || b != a {
		t.Errorf("a second time changed them: %+v %v", b, err)
	}
	if fi, _ := os.Stat(filepath.Dir(path)); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder: %v", fi.Mode())
	}
}

func TestFindPodman(t *testing.T) {
	dir := t.TempDir()
	if _, err := FindPodman(dir); !errors.Is(err, ErrNoPodman) && err != nil {
		t.Fatalf("got %v", err)
	}
	p := filepath.Join(dir, "podman")
	os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
	if got, err := FindPodman("relative:" + dir); err != nil || got != p {
		t.Errorf("got %q %v", got, err)
	}
}
