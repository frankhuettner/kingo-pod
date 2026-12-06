package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeapps"
)

// fakePodman records what kingo asks of Podman and answers as one where
// everything exists already.
type fakePodman struct {
	mu    sync.Mutex
	calls [][]string
	ps    string
	onRun func(args []string) // podman run made a container
	// runFails: podman run fails, as when an image cannot be pulled
	runFails error
	version  string // podman --version says it; "" is 4.9.3
	machines string // podman machine list's JSON; "" is one that runs, with 4 GB
	noImages bool   // no image is here yet, but those pulled
	pulled   map[string]bool
	volumes  map[string]string // name -> course, for volume ls
	// live: ps answers with the containers run made and rm did not take
	live bool
	made [][]string
	// pg_dump writes a line, then waits for dumpHold (nil: does not wait);
	// dumpFails: it fails; dumpFailsLate: after its first line
	dumpHold      chan struct{}
	dumpFails     bool
	dumpFailsLate bool
	// dumpSlow: pg_dump takes a while before its first line, as when it
	// waits for a lock; begun counts the dumps at their first line
	dumpSlow bool
	begun    int
	// dumpRow: the row each dump holds ("1" without one); another row is
	// other data in the databases
	dumpRow string
	// inputs: each call that read an input, "<args> < <input>"
	inputs []string
	// mail: what mailctl status --json answers in the mail service
	mail string
}

func (f *fakePodman) Run(ctx context.Context, in io.Reader, out, _ io.Writer, args ...string) error {
	if slices.Contains(args, "pg_dump") {
		return f.pgDump(ctx, out, args)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	if in != nil {
		data, _ := io.ReadAll(in)
		f.inputs = append(f.inputs, strings.Join(args, " ")+" < "+string(data))
	}
	switch args[0] {
	case "exec":
		if slices.Contains(args, "mailctl") && slices.Contains(args, "--json") {
			io.WriteString(out, cmp.Or(f.mail, "{}"))
		}
	case "network":
		if args[1] == "inspect" {
			io.WriteString(out, "10.89.3.0/24 \n")
		}
	case "ps":
		ps := f.ps
		if f.live {
			ps = f.livePS()
		}
		if ps == "" {
			ps = "[]"
		}
		io.WriteString(out, ps)
	case "rm":
		f.made = slices.DeleteFunc(f.made, func(run []string) bool { return slices.Contains(run, args[len(args)-1]) })
	case "--version":
		io.WriteString(out, "podman version "+cmp.Or(f.version, "4.9.3")+"\n")
	case "machine":
		switch args[1] {
		case "list":
			io.WriteString(out, cmp.Or(f.machines, runningMachine))
		case "init", "start":
			f.machines = runningMachine
		}
	case "pull":
		if f.pulled == nil {
			f.pulled = map[string]bool{}
		}
		f.pulled[args[len(args)-1]] = true
	case "volume":
		if args[1] == "ls" {
			io.WriteString(out, volumeList(f.volumes, args))
		}
	case "image":
		if f.noImages && args[1] == "exists" && !f.pulled[args[len(args)-1]] {
			return exitError(1)
		}
		if args[1] == "inspect" {
			io.WriteString(out, "1400000000\n")
		}
	case "run":
		if f.runFails != nil {
			return f.runFails
		}
		if f.onRun != nil {
			f.onRun(args)
		}
		if f.live {
			f.made = append(f.made, args)
		}
	}
	return nil
}

// livePS is ps's JSON of the containers made.
func (f *fakePodman) livePS() string {
	var list []map[string]any
	for _, run := range f.made {
		labels := map[string]string{}
		for i, a := range run {
			if a == "--label" {
				k, v, _ := strings.Cut(run[i+1], "=")
				labels[k] = v
			}
		}
		list = append(list, map[string]any{"Names": []string{run[slices.Index(run, "--name")+1]}, "State": "running", "Labels": labels, "Image": run[len(run)-1]})
	}
	data, _ := json.Marshal(list)
	return string(data)
}

func (f *fakePodman) pgDump(ctx context.Context, out io.Writer, args []string) error {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	hold, fails, late, slow, row := f.dumpHold, f.dumpFails, f.dumpFailsLate, f.dumpSlow, cmp.Or(f.dumpRow, "1")
	f.mu.Unlock()
	if fails {
		return exitError(1)
	}
	if slow {
		time.Sleep(300 * time.Millisecond)
	}
	db := args[slices.Index(args, "-d")+1]
	f.mu.Lock()
	f.begun++ // before the line: kingo may start the agent the moment it reads it
	f.mu.Unlock()
	io.WriteString(out, "-- PostgreSQL database dump\n")
	if late {
		time.Sleep(300 * time.Millisecond) // after kingo took the workflows and flows
		return exitError(1)
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	_, err := io.WriteString(out, "COPY public.t (id) FROM stdin;\n"+row+"\t"+db+"\n\\.\n")
	return err
}

// runningMachine is a Mac's Podman machine that runs, with 4 GB.
const runningMachine = `[{"Name":"podman-machine-default*","Default":true,"Running":true,"Memory":"4294967296"}]`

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

// appsCoursePreview makes the course name with apps (only n8n; OpenRouter's
// key for the agents and n8n) and its preview project, and goes into it.
// n8n's port is one that is free here; serve puts n8n there, as Podman
// would.
func appsCoursePreview(t *testing.T, l *laptop, name string) (dir string, n8nPort int, serve func() *fakeapps.N8n) {
	t.Helper()
	// an offset at which every app's port is free, below 32768 as kingo
	// wants them
	offset := 0
	for i := 0; offset == 0 && i < 200; i++ {
		offset = 1000 + rand.IntN(apps.MaxOffset-1000)
		for _, port := range apps.Ports(offset) {
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				offset = 0
				break
			}
			ln.Close()
		}
	}
	if offset == 0 {
		t.Fatal("no free ports")
	}
	n8nPort = 5678 + offset
	serve = func() *fakeapps.N8n {
		n8n := &fakeapps.N8n{}
		fakeapps.Serve(t, n8nPort, n8n)
		return n8n
	}

	src := filepath.Join(l.places.Home, "courses", name)
	if r := l.run("", "course", "new", src); r.code != 0 {
		t.Fatal(r.err)
	}
	spec := filepath.Join(src, course.SpecFile)
	text := read(t, spec)
	for old, new := range map[string]string{
		"# port-offset = ": fmt.Sprintf("port-offset = %d\n# was ", offset),
		"# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n": "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n",
		`openrouter = { for = ["agents"] }`:                              `openrouter = { for = ["agents", "n8n"] }`,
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
	dir = l.places.Preview(name)
	l.cwd = dir
	return dir, n8nPort, serve
}

func TestAppsUp(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	dir, port, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	// the project took the course's key, as kc does
	list, _ := project.Load(l.places.ProjectsFile())
	p, _ := list.Find(dir, l.places.Home)
	p.Keys = map[string]string{"openrouter": "course-key"}
	list.Save(l.places.ProjectsFile())
	var n8n *fakeapps.N8n
	f := &fakePodman{onRun: func(args []string) {
		if slices.Contains(args, "kingo-pod-abp-fmba-2027-preview-n8n") {
			n8n = serve()
		}
	}}
	l.podman = f
	r := l.run("", "up")
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	contains(t, "err", r.err, fmt.Sprintf("✓ n8n is running at http://localhost:%d\n", port))
	contains(t, "out", r.out, "✓ The apps of abp-fmba-2027-preview are running. You can stop them with: kp down\n")
	for _, want := range [][]string{
		{"run", "-d", "--name", "kingo-pod-abp-fmba-2027-preview-postgres"},
		{"run", "-d", "--name", "kingo-pod-abp-fmba-2027-preview-n8n"},
		// the roles and databases; the course has no course data to load
		{"exec", "-i", "kingo-pod-abp-fmba-2027-preview-postgres", "psql", "-U", "kingo", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-q"},
	} {
		if f.called(want...) != 1 {
			t.Errorf("not once: %v\n%v", want, f.calls)
		}
	}
	if f.called("run", "-d", "--name", "kingo-pod-abp-fmba-2027-preview-langflow") != 0 {
		t.Error("Langflow started, which the course did not choose")
	}
	if fi, err := os.Stat(l.places.AppsSecrets("abp-fmba-2027-preview")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("secrets: %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "files-for-apps")); err != nil || !fi.IsDir() {
		t.Errorf("files-for-apps: %v", err)
	}
	// n8n got the project's key, as the course says, and classroom
	var names []string
	for _, c := range n8n.Creds() {
		names = append(names, c.Name)
		if c.Name == "OpenRouter (your key)" && c.Data["apiKey"] != goodKey {
			t.Errorf("openrouter: %+v", c)
		}
	}
	if !slices.Equal(names, []string{"PostgreSQL (classroom)", "OpenRouter (your key)"}) {
		t.Errorf("credentials: %v", names)
	}
	// keep-id: under rootless Podman on Linux
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c[0] == "run" && slices.Contains(c, "kingo-pod-abp-fmba-2027-preview-n8n") && !slices.Contains(c, "keep-id:uid=1000,gid=1000") {
			t.Errorf("n8n without keep-id: %v", c)
		}
	}
}

func TestAppsUpWithAnotherCourse(t *testing.T) {
	l := newLaptop(t)
	appsCoursePreview(t, l, "abp-fmba-2027")
	f := &fakePodman{ps: `[{"Names":["kingo-pod-om-2027-n8n"],"Id":"a","State":"running","Labels":{"io.kp.course":"om-2027","io.kp.app":"n8n"}}]`}
	l.podman = f
	r := l.run("", "up")
	if r.code != 1 || !strings.Contains(r.err, "the apps of om-2027 are running now. Only the apps of one course can run at a time. Stop them first with: kp down") {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	if f.called("run") != 0 {
		t.Errorf("started anyway: %v", f.calls)
	}
	r = l.run("", "down")
	if r.code != 0 || f.called("stop", "-t", "10", "kingo-pod-om-2027-n8n") != 1 {
		t.Fatalf("down: %d %s %s %v", r.code, r.out, r.err, f.calls)
	}
	contains(t, "out", r.out, "✓ The apps are stopped now. Your data in the apps stays. Start them again with: kp up")
}

func TestAppsWithoutPodman(t *testing.T) {
	l := newLaptop(t)
	appsCoursePreview(t, l, "abp-fmba-2027")
	for goos, how := range map[string]string{"linux": "sudo apt-get install -y podman", "darwin": "the installer from podman.io (once, with your admin password)"} {
		l.goos = goos
		r := l.run("", "up")
		if r.code != 1 || !strings.Contains(r.err, "the apps of abp-fmba-2027-preview need Podman, which is not on this laptop. Get it with "+how+". Then run: kp up") {
			t.Errorf("%s: %d %s", goos, r.code, r.err)
		}
	}
	if r := l.run("", "down"); r.code != 0 || !strings.Contains(r.out, "No apps are running, because Podman is not on this laptop.") {
		t.Errorf("down: %d %s %s", r.code, r.out, r.err)
	}
}

func TestAppsNeedACourseWithApps(t *testing.T) {
	l := newLaptop(t)
	l.podman = &fakePodman{}
	l.cwd = newProject(t, l, "practice")
	if r := l.run("", "up"); r.code != 1 || !strings.Contains(r.err, "the project practice has no course, so it has no apps") {
		t.Errorf("no course: %d %s", r.code, r.err)
	}
	src := filepath.Join(l.places.Home, "courses", "om-2027")
	l.run("", "course", "new", src)
	l.run("", "course", "preview", src)
	if r := l.run("", "up", "~/kingo-pod-preview/om-2027"); r.code != 1 || !strings.Contains(r.err, "the course om-2027-preview has no apps") {
		t.Errorf("no apps: %d %s", r.code, r.err)
	}
	if r := l.run("", "up", "~/nowhere"); r.code != 1 || !strings.Contains(r.err, "~/nowhere is not a kingo-pod project") {
		t.Errorf("no project: %d %s", r.code, r.err)
	}
}

func TestAppsLogs(t *testing.T) {
	l := newLaptop(t)
	appsCoursePreview(t, l, "abp-fmba-2027")
	f := &fakePodman{}
	l.podman = f
	if r := l.run("", "logs", "langflow"); r.code != 2 || !strings.Contains(r.err, `the course abp-fmba-2027-preview has no app "langflow". Its apps are: postgres, n8n`) {
		t.Errorf("%d %s", r.code, r.err)
	}
	if r := l.run("", "logs"); r.code != 0 || f.called("logs", "--tail", "100", "--names", "kingo-pod-abp-fmba-2027-preview-postgres", "kingo-pod-abp-fmba-2027-preview-n8n") != 1 {
		t.Errorf("%d %s %v", r.code, r.err, f.calls)
	}
}

func TestAppKeys(t *testing.T) {
	l := newLaptop(t)
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	a, _ := l.app()
	p := &project.Project{Keys: map[string]string{"openrouter": "course-key", "anthropic": "gone"}}
	for for_, want := range map[string][]string{
		`["agents"]`:             nil,
		`["agents", "langflow"]`: {"langflow"},
		`["n8n", "langflow"]`:    {"n8n", "langflow"},
	} {
		spec, err := course.Parse([]byte("title = \"x\"\nversion = \"1.0.0\"\nchanges = \"New.\"\nport-offset = 2028\n[keys]\nopenrouter = { for = " + for_ + " }\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n"))
		if err != nil {
			t.Fatal(err)
		}
		ks, err := a.appKeys(p, &spec)
		var got []string
		for _, k := range ks {
			got = k.Apps
		}
		if err != nil || !slices.Equal(got, want) || len(ks) > 1 {
			t.Errorf("for = %s: %+v %v", for_, ks, err)
		}
	}
	// a kind the course does not name: every app
	spec, _ := course.Parse([]byte("title = \"x\"\nversion = \"1.0.0\"\nchanges = \"New.\"\nport-offset = 2028\n[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n"))
	ks, _ := a.appKeys(p, &spec)
	if len(ks) != 1 || !slices.Equal(ks[0].Apps, []string{"n8n", "langflow"}) || ks[0].Sum == "" || strings.Contains(ks[0].Sum, goodKey[9:20]) {
		t.Fatalf("not named: %+v", ks)
	}
	if v, err := ks[0].Open(context.Background()); err != nil || v != goodKey {
		t.Errorf("the key itself: %q %v", v, err)
	}
}

func TestAppsList(t *testing.T) {
	l := newLaptop(t)
	_, port, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	serve()
	f := &fakePodman{ps: `[{"Names":["kingo-pod-abp-fmba-2027-preview-postgres"],"State":"running","Labels":{"io.kp.course":"abp-fmba-2027-preview"}},` +
		`{"Names":["kingo-pod-abp-fmba-2027-preview-n8n"],"State":"running","Labels":{"io.kp.course":"abp-fmba-2027-preview"}}]`}
	l.podman = f
	r := l.run("", "apps")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.err)
	}
	for _, want := range []string{
		"The course abp-fmba-2027-preview has these apps:\n",
		fmt.Sprintf("  PostgreSQL      localhost:%d", port-5678+5432),
		fmt.Sprintf("  n8n             %-23s runs\n", fmt.Sprintf("http://localhost:%d", port)),
		// the longest label sets the column (code review of part 6b)
		fmt.Sprintf("  n8n code runner %-23s not started yet\n", ""),
		"To see your login for n8n, run kp apps in a terminal and pick n8n, then Show the login.",
	} {
		contains(t, "out", r.out, want)
	}
	f.ps = "[]"
	if r := l.run("", "apps"); !strings.Contains(r.out, "not started yet") || !strings.Contains(r.out, "Start them with: kp up") {
		t.Errorf("%s", r.out)
	}
}

// The agent reaches the apps once kingo up set them up, each on its port:
// n8n with the agent's own key in its environment, PostgreSQL as the role
// agent. No route of nono's proxy to this laptop (docs/sandbox.md).
func TestKcWithApps(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	_, port, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	l.env["KINGO_DRY_RUN"] = "1"
	course := "abp-fmba-2027-preview"

	// before kingo up: no way to the apps, which have no keys yet
	if r := l.run("", "kpc"); r.code != 0 {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	if net := readJSON(t, profileFile(t, l, "kingo-claude-course-key"))["network"].(map[string]any); fmt.Sprint(net["credentials"]) != "[anthropic]" {
		t.Errorf("routes before kp up: %v", net["credentials"])
	}
	if r := l.run("", "kpc"); strings.Contains(r.out, "PGPASSWORD") {
		t.Errorf("PostgreSQL before kp up: %s", r.out)
	}

	l.podman = &fakePodman{onRun: func(args []string) {
		if slices.Contains(args, "kingo-pod-"+course+"-n8n") {
			serve()
		}
	}}
	if r := l.run("", "up"); r.code != 0 {
		t.Fatalf("up: %d %s", r.code, r.err)
	}
	r := l.run("", "kpc")
	if r.code != 0 {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	p := readJSON(t, profileFile(t, l, "kingo-claude-course-key"))
	if net := p["network"].(map[string]any); fmt.Sprint(net["credentials"]) != "[anthropic]" || p["credential_capture"].(map[string]any)["kingo_n8n"] != nil {
		t.Errorf("a route besides the model's: %v", net)
	}
	for _, open := range []int{port - 5678 + 5432, port} {
		if ports := fmt.Sprint(p["platform_overrides"]); !strings.Contains(ports, strconv.Itoa(open)) {
			t.Errorf("port %d not open: %s", open, ports)
		}
	}
	for _, v := range []string{"PGHOST", "PGPORT", "PGUSER", "PGDATABASE", "PGPASSWORD", "N8N_BASE_URL", "N8N_API_KEY"} {
		if !strings.Contains(r.out, v) {
			t.Errorf("no %s in %s", v, r.out)
		}
	}
	if data, _ := os.ReadFile(profileFile(t, l, "kingo-claude-course-key")); strings.Contains(string(data), "n8n-key-") {
		t.Error("an app's key in the profile")
	}

	if agents := read(t, filepath.Join(l.places.Preview("abp-fmba-2027"), "AGENTS.md")); !strings.Contains(agents, "## The apps of this course") {
		t.Errorf("AGENTS.md says nothing of the apps:\n%s", agents)
	}

	// the agent's own key in its environment, not kingo's
	sec, _ := apps.LoadSecrets(l.places.AppsSecrets(course))
	delete(l.env, "KINGO_DRY_RUN")
	installed(t, l, "nono", "claude")
	if r := l.run("", "kpc"); r.code != 0 {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	env := strings.Join(l.execEnv, "\n") + "\n"
	if !strings.Contains(env, "N8N_API_KEY="+sec.N8n.AgentKey+"\n") || sec.N8n.AgentKey == "" || strings.Contains(env, sec.N8n.KingoKey) ||
		!strings.Contains(env, fmt.Sprintf("N8N_BASE_URL=http://127.0.0.1:%d\n", port)) {
		t.Errorf("environment:\n%s", env)
	}
	// Langflow, which kingo up has not set up here: no way there
	if strings.Contains(env, "LANGFLOW_") {
		t.Errorf("Langflow without its key:\n%s", env)
	}
}

// kc starts the course's apps beside its checks of key and course, and the
// agent gets its keys on the first start already. Without Podman, with the
// apps of another course, or when an app does not start, the agent starts
// all the same, with a line (plan of step 4, part 4d).
func TestKcStartsTheApps(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	dir, _, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	l.cwd = dir
	installed(t, l, "nono", "claude")
	course := "abp-fmba-2027-preview"
	started := func(what string, r result) {
		t.Helper()
		if r.code != 0 || len(l.exec) == 0 {
			t.Fatalf("%s: the agent did not start: %d %s", what, r.code, r.err)
		}
		l.exec = nil
	}

	// without Podman
	r := l.run("", "kpc")
	started("without Podman", r)
	if !strings.Contains(r.err, "need Podman") || !strings.Contains(r.err, "The agent starts without the apps") {
		t.Errorf("without Podman: %s", r.err)
	}

	// an app that does not start
	l.podman = &fakePodman{runFails: errors.New("image not known")}
	r = l.run("", "kpc")
	started("an app that does not start", r)
	if !strings.Contains(r.err, "! The apps of "+course+" did not start") || !strings.Contains(r.err, "kp logs") {
		t.Errorf("an app that does not start: %s", r.err)
	}

	// the apps of another course run: kc asks, here it cannot
	l.podman = &fakePodman{ps: `[{"Names":["kingo-pod-om-2027-n8n"],"State":"running","Labels":{"io.kp.course":"om-2027"}}]`}
	r = l.run("", "kpc")
	started("another course's apps", r)
	if !strings.Contains(r.err, "om-2027") || !strings.Contains(r.err, "kp down") {
		t.Errorf("another course's apps: %s", r.err)
	}

	// they start, and the agent has its key from this first start on
	l.podman = &fakePodman{onRun: func(args []string) {
		if slices.Contains(args, "kingo-pod-"+course+"-n8n") {
			serve()
		}
	}}
	r = l.run("", "kpc")
	started("the apps start", r)
	if !strings.Contains(r.err, "✓ The apps of "+course+" are running") {
		t.Errorf("the apps start: %s", r.err)
	}
	sec, _ := apps.LoadSecrets(l.places.AppsSecrets(course))
	if env := strings.Join(l.execEnv, "\n") + "\n"; sec.N8n.AgentKey == "" || !strings.Contains(env, "N8N_API_KEY="+sec.N8n.AgentKey+"\n") {
		t.Errorf("the agent's key on the first start:\n%s", env)
	}

	// a dry run starts nothing
	f := &fakePodman{}
	l.podman = f
	l.env["KINGO_DRY_RUN"] = "1"
	if r := l.run("", "kpc"); r.code != 0 || len(f.calls) != 0 {
		t.Errorf("a dry run: %d %v", r.code, f.calls)
	}
}

// exitError is a podman that ended with code.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitError) ExitCode() int { return int(e) }

// status shows the apps of the project's course; --all their versions;
// without Podman it is a thing that needs the student (plan of step 4, part
// 4d).
func TestStatusWithApps(t *testing.T) {
	l := newLaptop(t)
	dir, _, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	l.cwd = dir
	course := "abp-fmba-2027-preview"

	r := l.run("", "status")
	if !strings.Contains(r.out, "need Podman, which is not on this laptop") || !strings.Contains(r.out, "The apps of "+course+" need Podman") {
		t.Errorf("without Podman:\n%s", r.out)
	}

	l.podman = &fakePodman{noImages: true}
	r = l.run("", "status")
	if !strings.Contains(r.out, "not started yet: kpc starts them") {
		t.Errorf("not started:\n%s", r.out)
	}

	serve()
	l.podman = &fakePodman{ps: `[{"Names":["kingo-pod-` + course + `-postgres"],"State":"running","Labels":{"io.kp.course":"` + course + `"}},` +
		`{"Names":["kingo-pod-` + course + `-n8n"],"State":"running","Labels":{"io.kp.course":"` + course + `"}},` +
		`{"Names":["kingo-pod-` + course + `-n8n-runners"],"State":"running","Labels":{"io.kp.course":"` + course + `"}}]`}
	r = l.run("", "status")
	if !strings.Contains(r.out, "PostgreSQL runs · n8n runs · kp apps") || !strings.Contains(r.out, "the apps 4.2 GB") ||
		strings.Contains(r.out, "more memory") {
		t.Errorf("running:\n%s", r.out)
	}
	// the runner shows only when something is wrong with it
	runs := l.podman.(*fakePodman).ps
	l.podman.(*fakePodman).ps = strings.Replace(runs, `-n8n-runners"],"State":"running"`, `-n8n-runners"],"State":"exited"`, 1)
	if r = l.run("", "status"); !strings.Contains(r.out, "PostgreSQL runs · n8n runs · n8n code runner stopped · kp apps") {
		t.Errorf("a runner that stopped:\n%s", r.out)
	}
	l.podman.(*fakePodman).ps = runs
	r = l.run("", "status", "--all")
	if !strings.Contains(r.out, "the versions of kingo-pod 2.0.0 · Podman 4.9.3") || !strings.Contains(r.out, "n8n: docker.io/n8nio/n8n") ||
		!strings.Contains(r.out, "Podman's machine podman-machine-default: 4 GB of memory · runs") ||
		!strings.Contains(r.out, "n8n code runner: ghcr.io/frankhuettner/kingo-pod-n8n-runners · runs") {
		t.Errorf("--all:\n%s", r.out)
	}

	// a Mac's machine with less memory than the apps want
	f := l.podman.(*fakePodman)
	f.machines = `[{"Name":"podman-machine-default*","Default":true,"Running":true,"Memory":"2147483648"}]`
	more := "The apps of " + course + " want 3 GB of memory, and Podman's machine has 2 GB. To give it more, run kp apps and choose Give the apps more memory"
	if r = l.run("", "status"); !strings.Contains(r.out, more) {
		t.Errorf("too little memory:\n%s", r.out)
	}
	// it could spare 2.5 GB, but kingo apps offers whole GB: no advice
	// that its menu does not keep (code review of step 4)
	l.machine.MemTotal = (2560 + apps.MacKeeps) << 20
	if r = l.run("", "status"); strings.Contains(r.out, "To give it more") {
		t.Errorf("advice the menu does not keep:\n%s", r.out)
	}
	l.machine.MemTotal = 5 << 30 // all this Mac can spare: doctor says so, status not
	if r = l.run("", "status"); strings.Contains(r.out, "want 3 GB") {
		t.Errorf("a Mac that cannot spare more:\n%s", r.out)
	}
	l.goos = "linux"
	if r = l.run("", "status"); strings.Contains(r.out, "want 3 GB") || strings.Contains(r.out, "Podman's machine") {
		t.Errorf("Linux has no machine:\n%s", r.out)
	}
}

func TestMemorySizes(t *testing.T) {
	for _, tc := range []struct {
		have, limit, want int
		sizes             string
	}{
		{2048, 13312, 4096, "3 GB=3072 4 GB  (what the apps of abp want)=4096 5 GB=5120 6 GB=6144 7 GB=7168 8 GB=8192 9 GB=9216 10 GB=10240 11 GB=11264 12 GB=12288 13 GB=13312"},
		{4096, 5120, 4096, "5 GB=5120"}, // an 8 GB Mac: one more GB
		{3584, 5120, 4096, "4 GB  (what the apps of abp want)=4096 5 GB=5120"},
		{5120, 5120, 4096, ""},          // all it can spare
		{2048, 3584, 4096, "3 GB=3072"}, // less than they want, all it can
		{2048, 0, 4096, ""},             // memory unknown: no guess
	} {
		var got []string
		for _, c := range memorySizes(tc.have, tc.limit, tc.want, "abp") {
			got = append(got, c.label+"="+c.value)
		}
		if strings.Join(got, " ") != tc.sizes {
			t.Errorf("%d of %d, want %d:\n%s\nnot\n%s", tc.have, tc.limit, tc.want, strings.Join(got, " "), tc.sizes)
		}
	}
}

// doctor checks what the apps need: Podman, new enough; under Linux the
// IDs of rootless Podman; on a Mac its machine; room for the images.
func TestDoctorWithApps(t *testing.T) {
	l := newLaptop(t)
	dir, _, _ := appsCoursePreview(t, l, "abp-fmba-2027")
	l.cwd = dir
	course := "abp-fmba-2027-preview"
	doctor := func() string { return l.run("", "doctor").out }

	if out := doctor(); !strings.Contains(out, "The apps of "+course+" need Podman, which is not on this laptop") {
		t.Errorf("without Podman:\n%s", out)
	}
	l.podman = &fakePodman{version: "4.3.1"}
	if out := doctor(); !strings.Contains(out, "Podman 4.3.1 is older than 4.9.3") {
		t.Errorf("an old Podman:\n%s", out)
	}

	// Linux: the IDs of rootless Podman
	l.goos = "linux"
	l.env["USER"] = "mina"
	ids := filepath.Join(t.TempDir(), "subuid")
	defer func(f []string) { subIDFiles = f }(subIDFiles)
	subIDFiles = []string{ids, ids}
	l.podman = &fakePodman{noImages: true}
	os.WriteFile(ids, []byte("other:100000:65536\n"), 0o644)
	// the course's images, as measured: PostgreSQL, n8n and its runner
	if out := doctor(); !strings.Contains(out, "none for mina") || !strings.Contains(out, "not downloaded yet") || !strings.Contains(out, "about 2.9 GB") {
		t.Errorf("no IDs, no images:\n%s", out)
	}
	os.WriteFile(ids, []byte("other:100000:65536\nmina:165536:65536\n"), 0o644)
	defer func(d string) { systemdDir = d }(systemdDir)
	systemdDir = t.TempDir()
	if out := doctor(); !strings.Contains(out, "Podman 4.9.3 runs the apps") || !strings.Contains(out, "Your containers have their IDs") || strings.Contains(out, "systemd") {
		t.Errorf("Linux:\n%s", out)
	}
	// without systemd (step 5, part 5e); in WSL, how to turn it on
	systemdDir = filepath.Join(t.TempDir(), "none")
	l.wsl = true
	if out := doctor(); !strings.Contains(out, "! systemd does not run in this Linux, and Podman leans on it for your apps. Add the two lines [boot] and systemd=true to /etc/wsl.conf") {
		t.Errorf("no systemd:\n%s", out)
	}
	// an old Podman: apt-get gives what the Ubuntu has, so: Ubuntu 24.04
	l.podman = &fakePodman{version: "3.4.4"}
	if out := doctor(); !strings.Contains(out, "Podman 3.4.4 is older than 4.9.3, which the apps of "+course+" need. Ubuntu 24.04 has it. To get Ubuntu 24.04, type wsl --install -d Ubuntu-24.04 in Windows' PowerShell") {
		t.Errorf("an old Podman in WSL:\n%s", out)
	}
	l.wsl = false
	if out := doctor(); !strings.Contains(out, "On Ubuntu 24.04, sudo apt-get install podman gets one that is new enough. For another Linux, see podman.io") {
		t.Errorf("an old Podman, not in WSL:\n%s", out)
	}
	l.podman = &fakePodman{noImages: true}
	if out := doctor(); !strings.Contains(out, "Start this Linux with systemd") {
		t.Errorf("no systemd, not in WSL:\n%s", out)
	}

	// a Mac: its machine, which kingo makes and starts itself
	l.goos = "darwin"
	l.podman = &fakePodman{machines: "[]"}
	if out := doctor(); !strings.Contains(out, "✓ Podman has no machine for the apps yet. kingo-pod makes it when the apps start for the first time") {
		t.Errorf("no machine:\n%s", out)
	}
	l.podman = &fakePodman{machines: `[{"Name":"podman-machine-default*","Running":false,"Memory":"4294967296"}]`}
	if out := doctor(); !strings.Contains(out, "✓ Podman's machine podman-machine-default, where the apps run, has 4 GB of memory. It does not run now, but kpc starts it") {
		t.Errorf("a machine that does not run:\n%s", out)
	}
	l.podman = &fakePodman{machines: `[{"Name":"podman-machine-default*","Running":true,"Memory":2147483648}]`}
	out := doctor()
	if !strings.Contains(out, "has 2 GB of memory and runs") ||
		!strings.Contains(out, "! The apps of abp-fmba-2027-preview want 3 GB of memory, and Podman's machine has 2 GB. To give it more, run kp apps and choose Give the apps more memory") {
		t.Errorf("a machine that runs, with too little memory:\n%s", out)
	}
	l.machine.MemTotal = 5 << 30 // the 2 GB are all it can spare
	if out := doctor(); !strings.Contains(out, "! The apps of abp-fmba-2027-preview want 3 GB of memory, and Podman's machine has 2 GB. That is all this Mac can spare, because macOS keeps 3 GB for itself. The apps may be slow") {
		t.Errorf("a Mac that cannot spare more:\n%s", out)
	}
}

// install gets the images of a course's apps; without Podman it says how to
// get it, and goes on (plan of step 4, part 4d).
func TestInstallGetsTheApps(t *testing.T) {
	l := newLaptop(t)
	dir, _, _ := appsCoursePreview(t, l, "abp-fmba-2027")
	list, _ := project.Load(l.places.ProjectsFile())
	p, _ := list.Find(dir, l.places.Home)
	a, out := l.app()
	a.getApps(context.Background(), p)
	if !strings.Contains(out.String(), "need Podman, which is not on this laptop") {
		t.Errorf("without Podman:\n%s", out)
	}
	f := &fakePodman{noImages: true}
	l.podman = f
	a, out = l.app()
	a.getApps(context.Background(), p)
	pulls := 0
	for _, c := range f.calls {
		if c[0] == "pull" {
			pulls++
		}
	}
	if pulls != 3 || !strings.Contains(out.String(), "n8n 2.47.7 is on this laptop now.") || !strings.Contains(out.String(), "✓ The apps of abp-fmba-2027-preview are on this laptop now. Together they take 4.2 GB.") {
		t.Errorf("%d pulls:\n%s", pulls, out)
	}
	// they are here: nothing to say
	a, out = l.app()
	a.getApps(context.Background(), p)
	if out.Len() != 0 {
		t.Errorf("again:\n%s", out)
	}

	// a Mac without Podman's machine: kingo makes it first
	f = &fakePodman{noImages: true, machines: "[]"}
	l.podman = f
	a, out = l.app()
	a.getApps(context.Background(), p)
	making := "kingo-pod is making Podman's machine, where the apps run. The machine gets 3 GB of memory. kingo-pod does this only once, and it takes a few minutes …\n"
	if !strings.HasPrefix(out.String(), making) || !strings.Contains(out.String(), "✓ The apps of abp-fmba-2027-preview are on this laptop now.") ||
		f.called("machine", "init", "--memory", "3072", "--now") != 1 {
		t.Errorf("no machine:\n%s\n%v", out, f.calls)
	}
	// one that stands still: started, then asked (code review of step 4)
	f = &fakePodman{noImages: true, machines: `[{"Name":"podman-machine-default*","Default":true,"Running":false,"Memory":"4294967296"}]`}
	l.podman = f
	a, out = l.app()
	a.getApps(context.Background(), p)
	if f.called("machine", "start") != 1 || !strings.Contains(out.String(), "✓ The apps of abp-fmba-2027-preview are on this laptop now.") {
		t.Errorf("a machine that stood still:\n%s\n%v", out, f.calls)
	}
}

// volumeList answers podman volume ls for volumes (name -> course): with
// --format json the volumes with their labels, else the names of those
// that the filter label=io.kingo.course=<course> asks for.
func volumeList(volumes map[string]string, args []string) string {
	filter := args[slices.Index(args, "--filter")+1]
	if slices.Contains(args, "json") {
		var list []string
		for name, c := range volumes {
			list = append(list, fmt.Sprintf(`{"Name":%q,"Labels":{"io.kp.course":%q}}`, name, c))
		}
		return "[" + strings.Join(list, ",") + "]"
	}
	var names []string
	for name, c := range volumes {
		if filter == "label=io.kp.course="+c {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return strings.Join(names, "\n") + "\n"
}

// The apps of a course that goes, and their data, go only when the student
// types the course's name; without a terminal they stay, and kingo says
// where (plan of step 4, part 4d). uninstall stops them first.
func TestRemoveTheApps(t *testing.T) {
	l := newLaptop(t)
	dir, _, _ := appsCoursePreview(t, l, "abp-fmba-2027")
	course := "abp-fmba-2027-preview"
	ps := `[{"Names":["kingo-pod-` + course + `-n8n"],"State":"running","Labels":{"io.kp.course":"` + course + `"}},` +
		`{"Names":["kingo-pod-om-2027-n8n"],"State":"exited","Labels":{"io.kp.course":"om-2027"}}]`
	vols := map[string]string{"kingo-pod-" + course + "-n8n": course, "kingo-pod-" + course + "-postgres": course, "kingo-pod-om-2027-n8n": "om-2027"}
	f := &fakePodman{ps: ps, volumes: vols}
	l.podman = f
	os.MkdirAll(filepath.Dir(l.places.AppsSecrets(course)), 0o700)
	os.WriteFile(l.places.AppsSecrets(course), []byte("[postgres]\n"), 0o600)

	// without a terminal: they stay
	r := l.run("", "projects", "remove", dir, "--yes")
	if r.code != 0 || !strings.Contains(r.out, "The apps of "+course+" keep their data in Podman, in the volumes kingo-pod-"+course+"-…") {
		t.Fatalf("remove: %d %s %s", r.code, r.out, r.err)
	}
	if slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "rm" || slices.Equal(c[:2], []string{"volume", "rm"}) }) {
		t.Errorf("deleted without the name: %v", f.calls)
	}

	// a name that is not the course's: they stay
	defer func(was func(*App, string, string) (string, bool, error)) { typedName = was }(typedName)
	typed := "abp-fmba-2027"
	typedName = func(*App, string, string) (string, bool, error) { return typed, true, nil }
	a, out := l.app()
	if err := a.removeApps(context.Background(), course); err != nil || !strings.Contains(out.String(), `"abp-fmba-2027" is not `+course) {
		t.Errorf("another name: %v %s", err, out)
	}

	// the course's name: they go, with their data and passwords, not
	// another course's
	typed = course
	a, out = l.app()
	if err := a.removeApps(context.Background(), course); err != nil || !strings.Contains(out.String(), "✓ kingo-pod deleted the apps of "+course) {
		t.Fatalf("the name: %v %s", err, out)
	}
	want := [][]string{
		{"rm", "-f", "-t", "10", "kingo-pod-" + course + "-n8n"},
		{"volume", "rm", "-f", "kingo-pod-" + course + "-n8n", "kingo-pod-" + course + "-postgres"},
		{"network", "rm", "kingo-pod-" + course},
	}
	for _, w := range want {
		if !slices.ContainsFunc(f.calls, func(c []string) bool { return slices.Equal(c, w) }) {
			t.Errorf("no %v in %v", w, f.calls)
		}
	}
	if _, err := os.Stat(l.places.AppsSecrets(course)); !os.IsNotExist(err) {
		t.Errorf("the passwords stay: %v", err)
	}

	// uninstall stops the apps of every course; their data stays
	f.calls = nil
	r = l.run("", "uninstall", "--yes")
	if !strings.Contains(r.out, "✓ kingo-pod stopped the apps of "+course+" and om-2027") || !strings.Contains(r.out, "Your data in the apps stays in Podman") {
		t.Errorf("uninstall: %s %s", r.out, r.err)
	}
	if !slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "stop" }) {
		t.Errorf("uninstall stopped nothing: %v", f.calls)
	}
}
