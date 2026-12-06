package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// withCommand is the course's kingo-course.toml of course new, with the
// command hello.
func withCommand(name string) string {
	return course.Starter(name, 2026)[course.SpecFile] +
		"\n[commands]\nhello = { run = \"commands/hello.sh\", about = \"say hello\" }\n"
}

// withApps is the kingo-course.toml spec of course new with n8n.
func withApps(spec string) string {
	spec = strings.Replace(spec, "# port-offset = ", "port-offset = ", 1)
	return strings.Replace(spec, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", 1)
}

// A course's command: kingo hello in the project's folder runs the
// course's file with sh, where the student is, with the course, the
// project and the student's arguments; its exit code is kingo's (plan of
// step 4, part 4i).
func TestCourseCommand(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	name := "abp-fmba-2027"
	installCourse(t, l, dir, name, "1.0.0", "First.", map[string]string{
		course.SpecFile: withCommand(name), "commands/hello.sh": "echo hello\n"})
	file := filepath.Join(l.places.Course(name), "1.0.0", "commands", "hello.sh")
	l.cwd = filepath.Join(dir, "course-material")
	l.parent = []string{"PATH=/usr/bin:/bin", "KINGO_COURSE=stale"}
	l.exitCode = 3
	r := l.run("", "hello", "a b", "--help")
	if r.code != 3 || !slices.Equal(l.exec, []string{"sh", file, "a b", "--help"}) || l.execDir != l.cwd {
		t.Fatalf("%d %q in %s: %s", r.code, l.exec, l.execDir, r.err)
	}
	for _, want := range []string{"PATH=/usr/bin:/bin", "KINGO_COURSE=" + name, "KINGO_COURSE_VERSION=1.0.0", "KINGO_PROJECT=" + dir} {
		if !slices.Contains(l.execEnv, want) {
			t.Errorf("env lacks %s: %q", want, l.execEnv)
		}
	}
	if slices.Contains(l.execEnv, "KINGO_COURSE=stale") || slices.ContainsFunc(l.execEnv, func(kv string) bool { return strings.HasPrefix(kv, "KINGO_N8N") }) {
		t.Errorf("env: %q", l.execEnv)
	}
	if !strings.Contains(r.log, "course command") || strings.Contains(r.log, "a b") {
		t.Errorf("log:\n%s", r.log)
	}
	l.exitCode = 0

	// the help: all of it names the course's commands, and each
	r = l.run("", "help", "all")
	contains(t, "help all", r.out, "From the course abp-fmba-2027:\n  kp hello           say hello\n")
	if r = l.run("", "help"); strings.Contains(r.out, "kp hello") {
		t.Errorf("kp help names it:\n%s", r.out)
	}
	r = l.run("", "help", "hello")
	contains(t, "help hello", r.out, "kp hello: say hello\n\nA command of the course abp-fmba-2027 (commands/hello.sh). kingo-pod runs it with sh")
	r = l.run("", "__complete", "")
	contains(t, "Tab", r.out, "hello\tsay hello\n", "status\t")

	// outside a project: the one used last, as for kc
	l.cwd = l.places.Home
	if r = l.run("", "hello"); r.code != 0 || !slices.Equal(l.exec, []string{"sh", file}) || l.execDir != l.places.Home {
		t.Errorf("used last: %d %q %s", r.code, l.exec, r.err)
	}
	// in another project: by the course's name
	l.cwd = newProject(t, l, "other")
	l.exec = nil
	r = l.run("", "hello")
	if r.code != 1 || l.exec != nil || !strings.Contains(r.err, "kp hello is a command of the course abp-fmba-2027. Run it in the folder of its project, ~/projects/practice, or run: kp abp-fmba-2027 hello") {
		t.Errorf("elsewhere: %d %s", r.code, r.err)
	}
	if r = l.run("", name, "hello", "x"); r.code != 0 || !slices.Equal(l.exec, []string{"sh", file, "x"}) || l.execDir != l.cwd {
		t.Errorf("by name: %d %q %s", r.code, l.exec, r.err)
	}
	for args, want := range map[string]string{
		name:          "kp abp-fmba-2027 needs one of its commands: hello",
		name + " bye": "the course abp-fmba-2027 has no command bye. Its commands are: hello",
		"bye":         `"bye" is not a kingo-pod command`,
	} {
		if r = l.run("", strings.Fields(args)...); r.code != 2 || !strings.Contains(r.err, want) {
			t.Errorf("%s: %d %s", args, r.code, r.err)
		}
	}

	// a course without a project
	list, _ := project.Load(l.places.ProjectsFile())
	list.ByCourse(name).Course = ""
	list.Save(l.places.ProjectsFile())
	if r = l.run("", name, "hello"); r.code != 1 || !strings.Contains(r.err, "the course abp-fmba-2027 has no project now, and its commands need one. Make one with: kp install <its address>") {
		t.Errorf("no project: %d %s", r.code, r.err)
	}
	list.Projects[0].Course = name
	list.Save(l.places.ProjectsFile())

	// a file the course lacks
	os.Remove(file)
	l.cwd = dir
	if r = l.run("", "hello"); r.code != 1 || !strings.Contains(r.err, "the course abp-fmba-2027 lacks the file commands/hello.sh, which kp hello runs. Tell your teacher") {
		t.Errorf("no file: %d %s", r.code, r.err)
	}
}

// kingo hello really runs with sh, with the addresses of the course's
// apps.
func TestCourseCommandRuns(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	name := "abp-fmba-2027"
	installCourse(t, l, dir, name, "1.0.0", "First.", map[string]string{
		course.SpecFile:     withApps(withCommand(name)),
		"commands/hello.sh": "env | grep '^KINGO_' | sort > \"$KINGO_PROJECT/env.txt\"\npwd >> \"$KINGO_PROJECT/env.txt\"\necho \"$1\" >> \"$KINGO_PROJECT/env.txt\"\nexit 4\n",
	})
	l.cwd = dir
	l.parent = []string{"PATH=/usr/bin:/bin"}
	a, _ := l.app()
	a.Spawn = spawn
	if code := a.Run([]string{"hello", "a b"}); code != 4 {
		t.Fatalf("exit %d", code)
	}
	want := strings.Join([]string{
		"KINGO_COURSE=abp-fmba-2027", "KINGO_COURSE_VERSION=1.0.0",
		"KINGO_N8N_CONTAINER=kingo-pod-abp-fmba-2027-n8n", "KINGO_N8N_RUNNERS_CONTAINER=kingo-pod-abp-fmba-2027-n8n-runners", "KINGO_N8N_URL=http://127.0.0.1:7706",
		"KINGO_POSTGRES_CONTAINER=kingo-pod-abp-fmba-2027-postgres", "KINGO_POSTGRES_URL=postgresql://127.0.0.1:7460/classroom",
		"KINGO_PROJECT=" + dir, dir, "a b", ""}, "\n")
	if got := read(t, filepath.Join(dir, "env.txt")); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Once kp up has set the apps up, a course's command gets what the agents
// get for them, under the same names: a test bench of the course reaches
// Langflow with LANGFLOW_API_KEY, wherever kingo-pod keeps it (part 7j).
func TestCourseCommandGetsTheAgentsWay(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	name := "abp-fmba-2027"
	installCourse(t, l, dir, name, "1.0.0", "First.", map[string]string{
		course.SpecFile:     strings.Replace(withApps(withCommand(name)), `on = ["n8n"]`, `on = ["n8n", "langflow"]`, 1),
		"commands/hello.sh": "env | grep -E '^(N8N_|LANGFLOW_|PG)' | sort > \"$KINGO_PROJECT/env.txt\"\n",
	})
	l.cwd = dir
	l.parent = []string{"PATH=/usr/bin:/bin", "N8N_API_KEY=the student's own", "PGSERVICE=elsewhere"}
	run := func() string {
		t.Helper()
		a, _ := l.app()
		a.Spawn = spawn
		if code := a.Run([]string{"hello"}); code != 0 {
			t.Fatalf("exit %d", code)
		}
		return read(t, filepath.Join(dir, "env.txt"))
	}
	// before kp up: nothing of kingo-pod's, the student's own stays
	if got := run(); got != "N8N_API_KEY=the student's own\nPGSERVICE=elsewhere\n" {
		t.Errorf("before kp up:\n%s", got)
	}
	var sec apps.Secrets
	sec.Postgres.Agent, sec.N8n.AgentKey, sec.N8n.KingoKey = "agent-pw", "agent-key", "kingo-key"
	sec.Langflow.APIKey = "langflow-key"
	if err := apps.SaveSecrets(l.places.AppsSecrets(name), sec); err != nil {
		t.Fatal(err)
	}
	// the student's PGSERVICE goes: it would lead elsewhere
	want := strings.Join([]string{"LANGFLOW_API_KEY=langflow-key", "LANGFLOW_BASE_URL=http://127.0.0.1:9888",
		"N8N_API_KEY=agent-key", "N8N_BASE_URL=http://127.0.0.1:7706",
		"PGDATABASE=classroom", "PGHOST=127.0.0.1", "PGPASSWORD=agent-pw", "PGPORT=7460", "PGUSER=agent", ""}, "\n")
	if got := run(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A version with a new or changed command waits for kingo update, which
// shows it; one that changes only words takes kc by itself.
func TestCourseCommandWaits(t *testing.T) {
	l, srv, dir := installedCourse(t)
	src := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	spec := filepath.Join(src, course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := string(data) + "\n[commands]\nhello = { run = \"commands/hello.sh\", about = \"say hello\" }\n"
	step := func(v string, files map[string]string, kc, update string) {
		t.Helper()
		srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", v, "New.", "", files))
		r := l.run("", "kpc", dir)
		if r.code != 0 || !strings.Contains(r.err, kc) {
			t.Fatalf("kpc %s: %d %s", v, r.code, r.err)
		}
		if update == "" {
			return
		}
		if in := installs(t, l).Find("abp-fmba-2027"); in.Version == v {
			t.Errorf("%s did not wait", v)
		}
		r = l.run("", "update", "--programs")
		contains(t, "update "+v, r.out, update, "✓ kingo-pod installed version "+v+" of the course abp-fmba-2027.")
	}
	os.WriteFile(spec, []byte(text), 0o644)
	step("1.1.0", map[string]string{"commands/hello.sh": "echo hello\n"},
		"! Version 1.1.0 of the course abp-fmba-2027 is ready, but it brings the command kp hello. Run kp update to get it.",
		"  It brings commands for your terminal, which run with your rights, outside the sandbox:\n    kp hello           say hello (new)\n")
	step("1.2.0", map[string]string{"commands/hello.sh": "echo hi\n"},
		"! Version 1.2.0 of the course abp-fmba-2027 is ready, but it changes the command kp hello.", "kp hello           say hello (changed)\n")
	step("1.3.0", map[string]string{"commands/lib.sh": "x=1\n"},
		"! Version 1.3.0 of the course abp-fmba-2027 is ready, but it changes the command kp hello.", "kp hello           say hello (changed)\n")
	// only its words: no wait
	os.WriteFile(spec, []byte(strings.Replace(text, "say hello", "say hello to you", 1)), 0o644)
	step("1.4.0", nil, "✓ kingo-pod installed version 1.4.0 of the course abp-fmba-2027.", "")
	if in := installs(t, l).Find("abp-fmba-2027"); in.Version != "1.4.0" {
		t.Errorf("1.4.0 waited: %+v", in)
	}
}

// kingo install shows the course's commands before the student says yes.
func TestInstallShowsCommands(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	if r := l.run("", "course", "new", "~/courses/abp-fmba-2027"); r.code != 0 {
		t.Fatal(r.err)
	}
	spec := filepath.Join(l.places.Home, "courses", "abp-fmba-2027", course.SpecFile)
	data, _ := os.ReadFile(spec)
	os.WriteFile(spec, append(data, "\n[commands]\nhello = { run = \"commands/hello.sh\", about = \"say hello\" }\n"...), 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First.", "", map[string]string{"commands/hello.sh": "echo hello\n"}))
	r := l.run("", "install", l.tls.URL+"/abp-fmba-2027.kp")
	contains(t, "install", r.out, "The course opens nothing outside its project folder.\n  It brings commands for your terminal, which run with your rights, outside the sandbox:\n    kp hello           say hello\n\n")
	// an update that leaves them as they are does not list them again
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.1", "A fix.", "", nil))
	if r = l.run("", "update", "--programs"); !strings.Contains(r.out, "✓ kingo-pod installed version 1.0.1 of the course abp-fmba-2027.") || strings.Contains(r.out, "kp hello") {
		t.Errorf("update:\n%s%s", r.out, r.err)
	}
}

// What makes a version wait: a new command, another file, a changed file
// of it or another file in commands/; not fewer commands, nor other words.
func TestCommandNews(t *testing.T) {
	old, now := t.TempDir(), t.TempDir()
	put := func(dir string, files map[string]string) {
		os.RemoveAll(filepath.Join(dir, course.CommandsFolder))
		for f, text := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
			os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644)
		}
	}
	spec := func(cmds ...string) course.Spec {
		s := course.Spec{Commands: map[string]course.Command{}}
		for _, c := range cmds {
			name, run, _ := strings.Cut(c, "=")
			s.Commands[name] = course.Command{Run: run, About: "x"}
		}
		return s
	}
	a, b := map[string]string{"commands/a.sh": "a"}, map[string]string{"commands/a.sh": "a", "commands/b.sh": "b"}
	for _, c := range []struct {
		name              string
		was, is           course.Spec
		wasFiles, isFiles map[string]string
		oldDir            string
		want              string
	}{
		{"first install", course.Spec{}, spec("a=commands/a.sh"), nil, a, "", ""},
		{"same", spec("a=commands/a.sh"), spec("a=commands/a.sh"), a, a, old, ""},
		{"new", spec("a=commands/a.sh"), spec("a=commands/a.sh", "b=commands/b.sh"), a, b, old, "it brings the command kp b"},
		{"its file", spec("a=commands/a.sh"), spec("a=commands/a.sh"), a, map[string]string{"commands/a.sh": "A"}, old, "it changes the command kp a"},
		{"another file", spec("a=commands/a.sh", "b=commands/b.sh"), spec("a=commands/a.sh", "b=commands/b.sh"), b,
			map[string]string{"commands/a.sh": "a", "commands/b.sh": "b", "commands/lib/x.py": "x"}, old, "it changes the commands kp a and kp b"},
		{"runs another", spec("a=commands/a.sh"), spec("a=commands/b.sh"), b, b, old, "it changes the command kp a"},
		{"fewer", spec("a=commands/a.sh", "b=commands/b.sh"), spec("a=commands/a.sh"), b, a, old, ""},
		{"none now", spec("a=commands/a.sh"), course.Spec{}, a, nil, old, ""},
		{"both", spec("a=commands/a.sh"), spec("a=commands/b.sh", "c=commands/c.sh"), a,
			map[string]string{"commands/b.sh": "b", "commands/c.sh": "c"}, old, "it brings the command kp c and changes the command kp a"},
	} {
		put(old, c.wasFiles)
		put(now, c.isFiles)
		news, err := commandNews(c.was, c.oldDir, c.is, now)
		if got := commandsChange(news); err != nil || string(got) != c.want {
			t.Errorf("%s: %q %v", c.name, got, err)
		}
	}
}

// No command of a course can have the name of one of kingo's.
func TestKingoCommandsAreKnown(t *testing.T) {
	l := newLaptop(t)
	a, _ := l.app()
	root := a.root()
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		for _, name := range append([]string{c.Name()}, c.Aliases...) {
			if !slices.Contains(course.KingoCommands, name) {
				t.Errorf("course.KingoCommands lacks %q", name)
			}
		}
	}
}
