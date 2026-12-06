package apps

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	if MaxOffset != 32767-8978 { // CloudBeaver's 8978 is the highest port (part 6e)
		t.Errorf("MaxOffset = %d", MaxOffset)
	}
}

func TestSets(t *testing.T) {
	if !HasSet("2.0.0") || HasSet("9.9.9") {
		t.Fatalf("sets: %v", Sets())
	}
	for _, a := range table {
		img, err := Course{Name: "x", From: "2.0.0"}.Image(a.Name)
		// Docker Hub's images, or kingo-pod's own on ghcr.io (part 6a)
		from := strings.HasPrefix(img.Ref(), "docker.io/") || strings.HasPrefix(img.Ref(), "ghcr.io/frankhuettner/kingo-pod-")
		if err != nil || !from || !strings.Contains(img.Ref(), "@sha256:") || len(img.Digest) != 71 {
			t.Errorf("%s: %+v %v", a.Name, img, err)
		}
	}
	// a set with an app has its sidecars, in the app's version: n8n's
	// environment counts on its runners (code review of part 6b)
	for from, set := range sets {
		for _, a := range table {
			parent, ok := set[a.With]
			if a.With == "" || !ok {
				continue
			}
			if img, ok := set[a.Name]; !ok || !strings.HasPrefix(img.Tag, parent.Tag+"-") {
				t.Errorf("set %s: %s %+v beside %s %s", from, a.Name, img, a.With, parent.Tag)
			}
		}
	}
	if _, err := (Course{Name: "x", From: "9.9.9"}).Image("n8n"); err == nil || !strings.Contains(err.Error(), "kp update") {
		t.Errorf("unknown set: %v", err)
	}
	if got := Choosable("2.0.0"); !slices.Equal(got, []string{"n8n", "langflow", "qdrant", "cloudbeaver", "jupyter", "mail", "metabase"}) {
		t.Errorf("Choosable: %v", got)
	}
	if Choosable("9.9.9") != nil {
		t.Error("apps of a set kingo-pod does not know")
	}
	// as versions, not as text: 2.10.0 is newer than 2.9.0
	sets["2.10.0"], sets["2.9.0"] = sets["2.0.0"], sets["2.0.0"]
	defer delete(sets, "2.10.0")
	defer delete(sets, "2.9.0")
	if got := Sets(); !slices.Equal(got, []string{"2.0.0", "2.9.0", "2.10.0"}) || Latest() != "2.10.0" {
		t.Errorf("Sets: %v, Latest: %s", got, Latest())
	}
}

func testCourse(t *testing.T) Course {
	return Course{Name: "abp-fmba-2027", Offset: 2028, On: []string{"n8n", "langflow"}, From: "2.0.0", Dir: t.TempDir()}
}

var testIPs = map[string]string{"postgres": "10.89.3.10", "n8n": "10.89.3.11", "langflow": "10.89.3.12"}

func TestRunArgs(t *testing.T) {
	c := testCourse(t)
	m := &Manager{TZ: "Asia/Seoul"}
	var sec Secrets
	sec.Postgres.N8n = "n8npassword"
	n8n, _ := Lookup("n8n")
	args, env := m.runArgs(c, n8n, sec, true, testIPs)
	line := strings.Join(args, " ")
	for _, want := range []string{
		"run -d --name kingo-pod-abp-fmba-2027-n8n",
		"--label io.kp.course=abp-fmba-2027 --label io.kp.app=n8n",
		"--network kingo-pod-abp-fmba-2027 --ip 10.89.3.11",
		// the others by name in /etc/hosts, not by Podman's DNS: by the
		// apps' names and their containers', and its own app's (part 7a)
		"--add-host postgres:10.89.3.10 --add-host kingo-pod-abp-fmba-2027-postgres:10.89.3.10 --add-host n8n:10.89.3.11 --add-host langflow:10.89.3.12 --add-host kingo-pod-abp-fmba-2027-langflow:10.89.3.12",
		"-p 127.0.0.1:7706:5678",
		"-v kingo-pod-abp-fmba-2027-n8n:/home/node/.n8n",
		"-v " + filepath.Join(c.Dir, "files-for-apps") + ":/files-for-apps",
		"--userns keep-id:uid=1000,gid=1000",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("no %q in %s", want, line)
		}
	}
	if strings.Contains(line, "n8npassword") || strings.Contains(line, "-e ") {
		t.Errorf("a secret on the command line: %s", line)
	}
	for _, want := range []string{"DB_POSTGRESDB_HOST=postgres", "DB_POSTGRESDB_PASSWORD=n8npassword",
		"WEBHOOK_URL=http://localhost:7706/", "TZ=Asia/Seoul", "N8N_RESTRICT_FILE_ACCESS_TO=/files-for-apps"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %v", want, env)
		}
	}
	// n8n makes its key and keeps it in its volume (Frank, 1 Dec)
	if slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "N8N_ENCRYPTION_KEY=") }) {
		t.Errorf("n8n's key from kingo-pod: %v", env)
	}
	if !slices.IsSorted(env) {
		t.Errorf("env not sorted: %v", env)
	}

	// without rootless Podman under Linux: no keep-id
	args, _ = m.runArgs(c, n8n, sec, false, testIPs)
	if slices.Contains(args, "--userns") {
		t.Errorf("keep-id without rootless Linux: %v", args)
	}
	// PostgreSQL: no files-for-apps/, no keep-id
	pg, _ := Lookup("postgres")
	args, env = m.runArgs(c, pg, sec, true, testIPs)
	if line := strings.Join(args, " "); strings.Contains(line, "files-for-apps") || strings.Contains(line, "--userns") || !strings.Contains(line, "-p 127.0.0.1:7460:5432") {
		t.Errorf("postgres: %s", line)
	}
	if !slices.Contains(env, "POSTGRES_USER=kingo") {
		t.Errorf("postgres env: %v", env)
	}
	// no empty variable: no TZ known
	_, env = (&Manager{}).runArgs(c, pg, sec, true, testIPs)
	if slices.ContainsFunc(env, func(e string) bool { return strings.HasSuffix(e, "=") }) {
		t.Errorf("empty variable: %v", env)
	}
}

func TestLangflowArgs(t *testing.T) {
	c := testCourse(t)
	var sec Secrets
	sec.Postgres.Langflow = "lfpw"
	lf, _ := Lookup("langflow")
	args, env := (&Manager{}).runArgs(c, lf, sec, true, testIPs)
	if line := strings.Join(args, " "); !strings.Contains(line, "-p 127.0.0.1:9888:7860") || !strings.Contains(line, "kingo-pod-abp-fmba-2027-langflow:/app/data") {
		t.Errorf("langflow: %s", line)
	}
	for _, want := range []string{"LANGFLOW_DATABASE_URL=postgresql://langflow:lfpw@postgres:5432/langflow",
		"LANGFLOW_AUTO_LOGIN=true"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %v", want, env)
		}
	}
	if slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "LANGFLOW_SECRET_KEY=") }) {
		t.Errorf("Langflow's key from kingo-pod: %v", env)
	}
}

// fake is a Podman that only records what kingo asks of it.
type fake struct {
	mu       sync.Mutex // Pull asks in parallel
	calls    [][]string
	stdin    []string
	envFiles []string // what each --env-file held when podman run read it
	ps       string   // what ps answers
	psLater  string   // what ps answers once a stop ran; "": ps
	missing  map[string]bool
	failOn   string // the first argument of a call that fails
	notReady int    // PostgreSQL answers pg_isready only after so many tries
	tries    int
	inspect  string // what network inspect says; "": a /24
	stopped  bool   // container inspect says the container does not run
	// appSQL answers psql in an app's database, by its name: what the
	// stand-in for n8n or Metabase prints
	appSQL  map[string]func(sql string) string
	execOut map[string]string // podman exec: what a command answers, by its words after the container
	// live: ps answers with the containers run made and rm did not take;
	// apps answers for them on their ports, as a container would
	live bool
	made [][]string // their run commands
	apps map[string]func() (stop func())
	stop map[string]func()
	// ghosts: containers only Podman's storage holds, name -> ID; stuck:
	// rm cannot remove them
	ghosts map[string]string
	stuck  bool
	// dumpHold: pg_dump writes its first line, then waits until it is
	// closed, as a large database does
	dumpHold chan struct{}
	// PostgreSQL: its databases, as the SQL kingo sent makes them; sql is
	// that SQL, "<database>: <-c commands> < <input>"; onSQL sees each; a
	// psql whose SQL holds failSQL fails
	dbs     map[string]bool
	marks   map[string]string // the comments on them
	sql     []string
	onSQL   func(db, sql string)
	failSQL string
	// answers: what psql's -c answers, by a part of its SQL
	answers map[string]string
	// imported sees what n8n import:workflow reads; an import that reads
	// refuse fails, as n8n's does for a workflow it cannot take
	imported func(raw string)
	refuse   string
}

var (
	dropDB   = regexp.MustCompile(`^DROP DATABASE IF EXISTS "([^"]+)"`)
	createDB = regexp.MustCompile(`^CREATE DATABASE "([^"]+)"`)
	renameDB = regexp.MustCompile(`^ALTER DATABASE "([^"]+)" RENAME TO "([^"]+)"`)
	hasDB    = regexp.MustCompile(`datname = '([^']+)'`)
	markDB   = regexp.MustCompile(`^COMMENT ON DATABASE "([^"]+)" IS (NULL|'.*')$`)
)

// psql is PostgreSQL as far as kingo's SQL makes and deletes databases.
func (f *fake) psql(args []string, stdin string, out, errOut io.Writer) error {
	db := args[slices.Index(args, "-d")+1]
	var cmds []string
	for i, a := range args {
		if a == "-c" {
			cmds = append(cmds, args[i+1])
		}
	}
	line := db + ": " + strings.Join(cmds, "; ")
	if stdin != "" {
		line += " < " + stdin
	}
	f.sql = append(f.sql, line)
	if f.failSQL != "" && strings.Contains(line, f.failSQL) {
		fmt.Fprintln(errOut, `psql:<stdin>:1: ERROR:  syntax error at or near "x"`)
		return exitErr(3)
	}
	if f.dbs == nil {
		f.dbs = map[string]bool{}
	}
	if strings.HasPrefix(stdin, "DO $$") { // initSQL
		f.dbs["n8n"], f.dbs["langflow"], f.dbs["classroom"] = true, true, true
	}
	var stmts []string // the statements of each -c, in one transaction
	for _, c := range cmds {
		stmts = append(stmts, strings.Split(c, "; ")...)
	}
	for _, c := range stmts {
		if m := dropDB.FindStringSubmatch(c); m != nil {
			delete(f.dbs, m[1])
			delete(f.marks, m[1])
		} else if m := markDB.FindStringSubmatch(c); m != nil {
			if f.marks == nil {
				f.marks = map[string]string{}
			}
			f.marks[m[1]] = strings.Trim(m[2], "'")
		} else if m := hasDB.FindStringSubmatch(c); m != nil && strings.Contains(c, "shobj_description") {
			if f.dbs[m[1]] && f.marks[m[1]] == loadingMark {
				fmt.Fprintln(out, "1")
			}
		} else if m := createDB.FindStringSubmatch(c); m != nil {
			f.dbs[m[1]] = true
		} else if m := renameDB.FindStringSubmatch(c); m != nil {
			delete(f.dbs, m[1])
			f.dbs[m[2]] = true
		} else if m := hasDB.FindStringSubmatch(c); m != nil && f.dbs[m[1]] {
			fmt.Fprintln(out, "1")
		}
		if f.onSQL != nil {
			f.onSQL(db, c)
		}
		for part, answer := range f.answers {
			if strings.Contains(c, part) {
				fmt.Fprintln(out, answer)
			}
		}
	}
	if len(cmds) == 0 && f.onSQL != nil {
		f.onSQL(db, stdin)
	}
	return nil
}

// dumpOf is what the fake pg_dump writes of the database db.
func dumpOf(db string) string {
	return "--\n-- PostgreSQL database dump\n--\n\\restrict k" + db + "\nCOPY public.t (id) FROM stdin;\n1\t" + db + "\n\\.\n"
}

// container's name in a run command.
func runName(args []string) string { return args[slices.Index(args, "--name")+1] }

func (f *fake) livePS() string {
	var list []string
	for _, run := range f.made {
		labels := map[string]string{}
		var ports []map[string]int
		for i, a := range run {
			switch a {
			case "--label":
				k, v, _ := strings.Cut(run[i+1], "=")
				labels[k] = v
			case "-p": // 127.0.0.1:7706:5678
				parts := strings.Split(run[i+1], ":")
				host, _ := strconv.Atoi(parts[1])
				inside, _ := strconv.Atoi(parts[2])
				ports = append(ports, map[string]int{"host_port": host, "container_port": inside, "range": 1})
			}
		}
		data, _ := json.Marshal(map[string]any{"Names": []string{runName(run)}, "State": "running", "Labels": labels, "Image": run[len(run)-1], "Ports": ports})
		list = append(list, string(data))
	}
	return "[" + strings.Join(list, ",") + "]"
}

type exitErr int

func (e exitErr) Error() string { return "exit status " + strconv.Itoa(int(e)) }
func (e exitErr) ExitCode() int { return int(e) }

func (f *fake) Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error {
	if slices.Contains(args, "pg_dump") { // without the lock: it may wait
		return f.pgDump(ctx, out, args)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	stdin := ""
	if in != nil {
		b, _ := io.ReadAll(in)
		stdin = string(b)
		f.stdin = append(f.stdin, stdin)
	}
	if args[0] == f.failOn {
		fmt.Fprintln(errOut, "Error: it went wrong")
		return exitErr(125)
	}
	switch {
	case args[0] == "ps" && slices.Contains(args, "--external"):
		for name, id := range f.ghosts {
			if slices.Contains(args, "{{.ID}} {{.Names}}") {
				fmt.Fprintln(out, id, name)
			} else {
				fmt.Fprintln(out, name)
			}
		}
	case args[0] == "ps" && slices.Contains(args, "{{.Names}}"):
		for _, run := range f.made {
			fmt.Fprintln(out, runName(run))
		}
	case args[0] == "rm" && len(f.ghosts) > 0:
		for name, id := range f.ghosts {
			if id == args[len(args)-1] && !f.stuck {
				delete(f.ghosts, name)
			}
		}
		if f.stuck {
			fmt.Fprintln(errOut, "Error: removing storage for container \"abc\": unlinkat /home/mina/.local/share/containers/storage/overlay-containers/abc/userdata/shm: directory not empty")
			return exitErr(125)
		}
	case args[0] == "run" && f.ghosts[runName(args)] != "":
		fmt.Fprintf(errOut, "Error: creating container storage: the container name %q is already in use by %s. You have to remove that container to be able to reuse that name: that name is already in use by an external entity, or use --replace to instruct Podman to do so.\n", runName(args), f.ghosts[runName(args)])
		return exitErr(125)
	case args[0] == "pull":
		delete(f.missing, "image "+args[len(args)-1])
	case args[0] == "ps" && f.psLater != "" && len(f.called("stop")) > 0:
		io.WriteString(out, f.psLater)
	case args[0] == "ps" && f.live:
		io.WriteString(out, f.livePS())
	case args[0] == "ps":
		io.WriteString(out, f.ps)
	case args[0] == "rm" && f.live:
		name := args[len(args)-1]
		f.made = slices.DeleteFunc(f.made, func(run []string) bool { return runName(run) == name })
		if stop := f.stop[name]; stop != nil {
			stop()
		}
	case args[0] == "network" && args[1] == "inspect":
		io.WriteString(out, cmp.Or(f.inspect, "10.89.3.0/24 \n"))
	case args[0] == "container" && args[1] == "inspect":
		fmt.Fprintln(out, !f.stopped)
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
	case slices.Contains(args, "psql") && f.appSQL[args[slices.Index(args, "-d")+1]] != nil:
		io.WriteString(out, f.appSQL[args[slices.Index(args, "-d")+1]](f.stdin[len(f.stdin)-1]))
	case slices.Contains(args, "psql"):
		return f.psql(args, stdin, out, errOut)
	case args[0] == "exec" && len(args) > 2 && f.execOut[strings.Join(args[2:], " ")] != "":
		io.WriteString(out, f.execOut[strings.Join(args[2:], " ")])
	case args[0] == "exec" && strings.Contains(strings.Join(args, " "), "n8n import:workflow"):
		if f.refuse != "" && strings.Contains(stdin, f.refuse) {
			fmt.Fprintln(errOut, "Error: an error occurred while importing workflows")
			return exitErr(1)
		}
		if f.imported != nil {
			f.imported(stdin)
		}
	case args[0] == "run":
		i := slices.Index(args, "--env-file")
		data, err := os.ReadFile(args[i+1])
		if err != nil {
			return err
		}
		f.envFiles = append(f.envFiles, string(data))
		if f.live {
			f.made = append(f.made, args)
			if serve := f.apps[runName(args)]; serve != nil {
				if f.stop == nil {
					f.stop = map[string]func(){}
				}
				f.stop[runName(args)] = serve()
			}
		}
	}
	return nil
}

func (f *fake) pgDump(ctx context.Context, out io.Writer, args []string) error {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	hold := f.dumpHold
	fail := f.failOn == "pg_dump"
	f.mu.Unlock()
	if fail {
		return exitErr(1)
	}
	db := args[slices.Index(args, "-d")+1]
	head, rest, _ := strings.Cut(dumpOf(db), "\n")
	io.WriteString(out, head+"\n")
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	_, err := io.WriteString(out, rest)
	return err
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

// freeOffset is a port-offset at which every app's port is free here.
func freeOffset(t *testing.T) int {
	t.Helper()
	for range 200 {
		offset, free := 1000+rand.IntN(MaxOffset-1000), true
		for _, port := range Ports(offset) {
			l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
			if err != nil {
				free = false
				break
			}
			l.Close()
		}
		if free {
			return offset
		}
	}
	t.Fatal("no free ports")
	return 0
}

// postgresOnly is a course of which only PostgreSQL runs, so that Up waits
// for no web page; on ports that are free here.
func postgresOnly(t *testing.T) Course {
	return Course{Name: "om-2027", Offset: freeOffset(t), From: "2.0.0", Dir: t.TempDir()}
}

func newManager(t *testing.T, f *fake) *Manager {
	dir := t.TempDir()
	return &Manager{Podman: f, GOOS: "linux", Secrets: filepath.Join(dir, "apps", "om-2027.toml"), Temp: filepath.Join(dir, "tmp"),
		Say: func(string, ...any) {}, HTTP: &http.Client{}, Wait: 10 * time.Second}
}

func TestUpMakesWhatIsMissing(t *testing.T) {
	c := postgresOnly(t)
	f := &fake{ps: "[]", missing: map[string]bool{"image " + sets["2.0.0"]["postgres"].Ref(): true}}
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]string{
		{"network", "create", "--ignore", "--label", "io.kp.course=om-2027", "kingo-pod-om-2027"},
		{"network", "inspect", "kingo-pod-om-2027"},
		{"pull", "-q", sets["2.0.0"]["postgres"].Ref()},
		{"volume", "create", "--ignore", "--label", "io.kp.course=om-2027", "kingo-pod-om-2027-postgres"},
		{"run", "-d", "--name", "kingo-pod-om-2027-postgres"},
		{"exec", "kingo-pod-om-2027-postgres", "pg_isready"},
		// the roles and databases; without course data kingo need not ask
		// whether classroom is there (TestCourseData)
		{"exec", "-i", "kingo-pod-om-2027-postgres", "psql", "-U", "kingo", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-q"},
	} {
		if n := len(f.called(want...)); n != 1 {
			t.Errorf("%d times: %v\ncalls: %v", n, want, f.calls)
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
	if len(f.stdin) != 1 || !strings.Contains(f.stdin[0], "ALTER ROLE agent PASSWORD '"+sec.Postgres.Agent+"'") {
		t.Errorf("podman exec got: %q", f.stdin)
	}
	if run := f.called("run")[0]; run[len(run)-1] != sets["2.0.0"]["postgres"].Ref() {
		t.Errorf("the image does not come last: %v", run)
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
	return fmt.Sprintf(`[{"Names":["kingo-pod-%s-postgres"],"Id":"abc","State":%q,"Labels":{"io.kp.course":%q,"io.kp.app":"postgres","io.kp.config":%q}}]`,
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
	if len(f.called("start", "kingo-pod-om-2027-postgres")) != 1 || len(f.called("run")) != 0 {
		t.Errorf("a stopped container: %v", f.calls)
	}

	// made another way (here: another port): made anew, the volume stays;
	// not before its image is here
	c.Offset = freeOffset(t)
	f = &fake{ps: psOf(first, "om-2027", "running"), missing: map[string]bool{"image " + sets["2.0.0"]["postgres"].Ref(): true}, failOn: "pull"}
	m.Podman = f
	if err := m.Up(context.Background(), c); err == nil || len(f.called("rm")) != 0 {
		t.Errorf("the old container went before the new image came: %v %v", err, f.calls)
	}
	f = &fake{ps: psOf(first, "om-2027", "running")}
	m.Podman = f
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.called("rm", "-f")) != 1 || len(f.called("run")) != 1 || len(f.called("volume", "rm")) != 0 {
		t.Errorf("a container made another way: %v", f.calls)
	}
}

func TestUpWaitsForPostgres(t *testing.T) {
	pollEvery = time.Millisecond
	defer func() { pollEvery = 500 * time.Millisecond }()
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
	m.PostgresWait = 50 * time.Millisecond
	if err := m.Up(context.Background(), c); err == nil || err.Error() != "PostgreSQL was not ready after 50ms. See why with: kp logs postgres" {
		t.Errorf("got %v", err)
	}
	if len(f.called("exec", "-i")) != 0 {
		t.Error("psql ran before PostgreSQL was ready")
	}
}

func TestUpNoticesAStoppedApp(t *testing.T) {
	pollEvery, stoppedEvery = time.Millisecond, time.Millisecond
	defer func() { pollEvery, stoppedEvery = 500*time.Millisecond, 5*time.Second }()
	c := postgresOnly(t)
	c.On = []string{"n8n"} // nothing answers on its port
	m := newManager(t, &fake{ps: "[]", stopped: true})
	m.HTTP, m.Wait = &http.Client{}, time.Minute
	start := time.Now()
	err := m.Up(context.Background(), c)
	if err == nil || err.Error() != "n8n and n8n code runner stopped right after the start. See why with: kp logs n8n" || time.Since(start) > 10*time.Second {
		t.Errorf("after %s: %v", time.Since(start), err)
	}
}

func TestUpWithAnotherCourse(t *testing.T) {
	c := postgresOnly(t)
	first := &fake{ps: "[]"}
	if err := newManager(t, first).Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f := &fake{ps: psOf(first, "abp-fmba-2027", "running")}
	err := newManager(t, f).Up(context.Background(), c)
	var other *OtherCourseError
	if !errors.As(err, &other) || !slices.Equal(other.Courses, []string{"abp-fmba-2027"}) || !strings.Contains(err.Error(), "Only the apps of one course can run at a time") {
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

	// running, but made for another port, which is taken: it goes, and then
	// kingo finds the port taken
	other := postgresOnly(t)
	first := &fake{ps: "[]"}
	if err := newManager(t, first).Up(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	other.Offset = c.Offset
	f = &fake{ps: psOf(first, "om-2027", "running")}
	err = newManager(t, f).Up(context.Background(), other)
	if !errors.As(err, &pe) || len(f.called("rm", "-f")) != 1 || len(f.called("run")) != 0 {
		t.Errorf("got %v, calls %v", err, f.calls)
	}
}

func TestFilesForAppsNoLink(t *testing.T) {
	c := postgresOnly(t)
	elsewhere := t.TempDir()
	os.WriteFile(filepath.Join(elsewhere, "keys.toml"), []byte("secret"), 0o600)
	if err := os.Symlink(elsewhere, filepath.Join(c.Dir, "files-for-apps")); err != nil {
		t.Fatal(err)
	}
	m := newManager(t, &fake{ps: "[]"})
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(c.Dir, "files-for-apps")); err != nil || !fi.IsDir() {
		t.Errorf("files-for-apps: %v %v", fi.Mode(), err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "keys.toml")); err != nil {
		t.Errorf("what the link pointed to: %v", err)
	}
	if !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, "! files-for-apps was a link.") }) {
		t.Errorf("said: %q", said)
	}
}

func TestPodmanError(t *testing.T) {
	c := postgresOnly(t)
	f := &fake{ps: "[]", failOn: "run"}
	err := newManager(t, f).Up(context.Background(), c)
	if err == nil || err.Error() != "PostgreSQL did not start: podman run -d failed: it went wrong" {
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
	b, err := EnsureSecrets(path)
	if err != nil || b.Postgres != a.Postgres {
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

func TestObjects(t *testing.T) {
	var v any
	json.Unmarshal([]byte(`{"data":{"count":2,"items":[{"id":"a","label":"kingo-pod","scopes":["x"]},{"id":"b","label":"agent (kingo-pod)"},{"id":"c"}]}}`), &v)
	got := objects(v, "id", "label")
	if len(got) != 2 || got[0]["id"] != "a" || got[1]["label"] != "agent (kingo-pod)" {
		t.Errorf("%v", got)
	}
	json.Unmarshal([]byte(`{"data":[{"id":"a","label":"kingo-pod"}]}`), &v)
	if got := objects(v, "id", "label"); len(got) != 1 {
		t.Errorf("a list: %v", got)
	}
}

func TestNetworkAddresses(t *testing.T) {
	c := testCourse(t)
	for out, want := range map[string]string{
		"10.89.3.0/24 \n":           "10.89.3.10 10.89.3.11 10.89.3.12",
		"fd00::/64 10.89.7.128/25 ": "10.89.7.138 10.89.7.139 10.89.7.140",
		" ":                         "", // no subnet at all
		"10.89.3.0/30 ":             "",
	} {
		m := newManager(t, &fake{inspect: out})
		ips, err := m.network(context.Background(), c)
		got := ""
		if err == nil {
			got = ips["postgres"] + " " + ips["n8n"] + " " + ips["langflow"]
		}
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%q: %q %v", out, got, err)
		}
	}
}

func TestUpClearsAGhost(t *testing.T) {
	c := postgresOnly(t)
	f := &fake{ps: "[]", missing: map[string]bool{}, ghosts: map[string]string{"kingo-pod-om-2027-postgres": "abc", "kingo-pod-other-n8n": "def"}}
	m := newManager(t, f)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.called("run")) != 2 || len(f.called("rm", "abc")) != 1 || len(f.called("rm", "-f")) != 0 {
		t.Errorf("calls: %v", f.calls)
	}
	if f.ghosts["kingo-pod-other-n8n"] != "def" {
		t.Error("removed another course's ghost")
	}
	if !slices.Contains(said, "kingo-pod cleared what an unclean shutdown had left of kingo-pod-om-2027-postgres.") {
		t.Errorf("said %q", said)
	}

	t.Run("one Podman cannot remove", func(t *testing.T) {
		f := &fake{ps: "[]", missing: map[string]bool{}, ghosts: map[string]string{"kingo-pod-om-2027-postgres": "abc"}, stuck: true}
		err := newManager(t, f).Up(context.Background(), c)
		var ge *GhostError
		if !errors.As(err, &ge) || !strings.Contains(err.Error(), "directory not empty") || !strings.Contains(err.Error(), "Do not run podman system reset") {
			t.Errorf("%v", err)
		}
		if len(f.called("rm", "abc")) != 1 || len(f.called("rm", "-f", "abc")) != 1 || len(f.called("run")) != 1 {
			t.Errorf("calls: %v", f.calls)
		}
	})

	t.Run("a name Podman knows is no ghost", func(t *testing.T) {
		f := &fake{ps: "[]", missing: map[string]bool{}, ghosts: map[string]string{"kingo-pod-om-2027-postgres": "abc"}, live: true}
		f.made = [][]string{{"run", "--name", "kingo-pod-om-2027-postgres"}}
		m := newManager(t, f)
		healed, err := m.healGhost(context.Background(), "kingo-pod-om-2027-postgres")
		if healed || err != nil || len(f.called("rm")) != 0 {
			t.Errorf("%t %v %v", healed, err, f.calls)
		}
	})

	t.Run("another failure of run is no ghost", func(t *testing.T) {
		f := &fake{ps: "[]", missing: map[string]bool{}, failOn: "run"}
		err := newManager(t, f).Up(context.Background(), c)
		if err == nil || len(f.called("ps", "-a", "--external")) != 1 || len(f.called("rm")) != 0 {
			t.Errorf("%v %v", err, f.calls)
		}
	})
}

// What kp status and kp doctor say the images take, before the download
// (plan of step 6, part 6i): each row's measured size.
func TestDiskNeed(t *testing.T) {
	c := Course{On: []string{"n8n"}, From: "2.0.0"}
	if got := c.DiskNeed([]string{"postgres", "n8n", "n8n-runners"}); got != (479+1300+940)<<20 {
		t.Errorf("%d", got)
	}
	for _, a := range table {
		if a.Disk == 0 {
			t.Errorf("%s has no size", a.Name)
		}
		for name, v := range a.Variants {
			if v.Disk == 0 || v.Memory == 0 {
				t.Errorf("the variant %s of %s has no size or memory", name, a.Name)
			}
		}
	}
}

// A PostgreSQL made anew under running apps (as after an update): the apps
// that hold a connection to it stop first, each in its time; Jupyter and
// Qdrant run on, and another course's apps too (a review of rc.16).
func TestStopUsers(t *testing.T) {
	c := Course{Name: "om-2027", On: []string{"n8n", "langflow", "mail", "jupyter", "qdrant"}, From: "2.0.0", Dir: t.TempDir()}
	var have []container
	for _, name := range []string{"postgres", "n8n", "n8n-runners", "langflow", "mail", "jupyter", "qdrant"} {
		have = append(have, container{Name: c.Container(name), State: "running", Course: c.Name})
	}
	have = append(have, container{Name: "kingo-pod-other-2027-n8n", State: "running", Course: "other-2027"})
	f := &fake{}
	m := newManager(t, f)
	stopped := m.stopUsers(context.Background(), c, have)
	slices.Sort(stopped)
	var did []string
	for _, call := range f.calls {
		did = append(did, strings.Join(call, " "))
	}
	slices.Sort(did)
	if !slices.Equal(stopped, []string{"langflow", "mail", "n8n"}) || !slices.Equal(did, []string{
		"stop -t 10 " + c.Container("n8n"), "stop -t 30 " + c.Container("langflow"), "stop -t 60 " + c.Container("mail")}) {
		t.Errorf("stopped %v: %v", stopped, did)
	}
}

// start runs its before hook only for a running container it makes anew,
// and only once the new image is here: a failed download keeps the apps
// running.
func TestStartBeforeMakingAnew(t *testing.T) {
	c := postgresOnly(t)
	pg, _ := Lookup("postgres")
	img, _ := c.Image("postgres")
	running := &container{Name: c.Container("postgres"), State: "running", Course: c.Name, Config: "old"}
	for _, tc := range []struct {
		name string
		f    *fake
		now  *container
		want bool
	}{
		{"the image does not come", &fake{missing: map[string]bool{"image " + img.Ref(): true}, failOn: "pull"}, running, false},
		{"made anew", &fake{}, running, true},
		{"stopped before", &fake{}, &container{Name: running.Name, State: "exited", Course: c.Name, Config: "old"}, false},
		{"new", &fake{}, nil, false},
	} {
		ran := false
		m := newManager(t, tc.f)
		m.start(context.Background(), c, pg, img, []string{"run", "-d", "--name", c.Container("postgres")}, nil, tc.now, func() {
			ran = true
			if len(tc.f.called("rm")) != 0 {
				t.Errorf("%s: before ran after rm", tc.name)
			}
		})
		if ran != tc.want {
			t.Errorf("%s: before ran %v: %v", tc.name, ran, tc.f.calls)
		}
	}
}
