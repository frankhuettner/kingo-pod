package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

func projects(t *testing.T, l *laptop) *project.List {
	t.Helper()
	list, err := project.Load(l.places.ProjectsFile())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// subjects are the messages of the commits in dir, the newest first.
func subjects(t *testing.T, dir string) []string {
	t.Helper()
	repo, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	iter, err := repo.Log(&git.LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	iter.ForEach(func(c *object.Commit) error { out = append(out, strings.TrimSpace(c.Message)); return nil })
	return out
}

func TestProjectsNew(t *testing.T) {
	l := newLaptop(t)
	if r := l.run("", "projects"); r.code != 0 || !strings.Contains(r.out, "You have no projects yet. Make one: kp projects new ~/projects/practice") {
		t.Errorf("no projects: %d %q", r.code, r.out)
	}
	l.run(goodKey+"\n", "keys", "add", "course key")
	r := l.run("", "projects", "new", "~/projects/practice")
	dir := filepath.Join(l.places.Home, "projects", "practice")
	if r.code != 0 || !strings.Contains(r.out, "✓ practice is a kingo-pod project now (~/projects/practice).") || !strings.Contains(r.out, "Open it with: kpc ~/projects/practice") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	for _, f := range []string{"AGENTS.md", ".gitignore", ".git", project.NotesFile, "ai-briefing/team", "ai-sessions/claude"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("no %s: %v", f, err)
		}
	}
	list := projects(t, l)
	if len(list.Projects) != 1 {
		t.Fatalf("%+v", list)
	}
	p := list.Projects[0]
	if p.Name != "practice" || p.Dir != dir || project.ReadID(dir) != p.ID || p.Keys["openrouter"] != "course-key" || p.AgentsMD == "" {
		t.Errorf("%+v", p)
	}
	if got := subjects(t, dir); !slices.Equal(got, []string{project.MsgNew}) {
		t.Errorf("commits %v", got)
	}
	if r := l.run("", "projects"); !strings.Contains(r.out, "practice         ~/projects/practice · key: course key · used last") {
		t.Errorf("list:\n%s", r.out)
	}
	if r := l.run("", "projects", "new", dir); r.code != 0 || !strings.Contains(r.out, "is a kingo-pod project already") || len(projects(t, l).Projects) != 1 {
		t.Errorf("again: %d %q", r.code, r.out)
	}
}

func TestProjectsNewRefused(t *testing.T) {
	l := newLaptop(t)
	for _, want := range []string{"~", "~/.ssh/work", "~/Desktop", "-x"} {
		if r := l.run("", "projects", "new", want); r.code == 0 {
			t.Errorf("%s: %q", want, r.out)
		}
	}
	// kingo made ~/.ssh/work to check it, and took it away again
	if _, err := os.Stat(filepath.Join(l.places.Home, ".ssh")); err == nil {
		t.Error("~/.ssh is left behind")
	}
	if len(projects(t, l).Projects) != 0 {
		t.Error("a refused folder is on the list")
	}
}

func TestKcNotAProject(t *testing.T) {
	l := newLaptop(t)
	practice(t, l)
	plain := filepath.Join(l.places.Home, "projects", "plain")
	os.MkdirAll(plain, 0o755)
	r := l.run("", "kpc", plain)
	if r.code != 1 || !strings.Contains(r.err, "~/projects/plain is not a kingo-pod project yet. Make it one: kp projects new ~/projects/plain") {
		t.Errorf("%d %q", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(plain, "AGENTS.md")); err == nil {
		t.Error("kingo-pod changed a folder without asking")
	}
}

func TestKcWithoutFolder(t *testing.T) {
	l := newLaptop(t)
	a := practice(t, l)
	b := newProject(t, l, "other")
	l.env["KINGO_DRY_RUN"] = "1"
	// in no project's folder: the one used last
	r := l.run("", "kpc")
	if r.code != 0 || !strings.Contains(r.out, "in "+b+":") || !strings.Contains(r.err, "kingo-pod opens other (~/projects/other), the project that you used last.") {
		t.Errorf("last: %d %q\n%s", r.code, r.err, r.out)
	}
	// in a project's folder, also deeper: that one
	os.MkdirAll(filepath.Join(a, "src"), 0o755)
	l.cwd = filepath.Join(a, "src")
	if r := l.run("", "kpc"); r.code != 0 || !strings.Contains(r.out, "in "+a+":") {
		t.Errorf("in a folder of practice: %d %q\n%s", r.code, r.err, r.out)
	}
	l.cwd = l.places.Home
	if r := l.run("", "kpc"); !strings.Contains(r.out, "in "+a+":") {
		t.Errorf("practice is the last one now:\n%s", r.out)
	}
}

func TestKcCommits(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	os.WriteFile(filepath.Join(dir, "draft.md"), []byte("before\n"), 0o644)
	l.during = func() { os.WriteFile(filepath.Join(dir, "by-agent.md"), []byte("after\n"), 0o644) }
	l.exitCode = 3
	r := l.run("", "kpc", dir)
	if r.code != 3 {
		t.Errorf("the agent's exit code: %d %q", r.code, r.err)
	}
	if l.execDir != dir {
		t.Errorf("nono runs in %q", l.execDir)
	}
	if got := subjects(t, dir); !slices.Equal(got, []string{project.MsgAfter, project.MsgBefore, project.MsgNew}) {
		t.Errorf("commits %v", got)
	}
	// commits off (kingo setup): none
	os.WriteFile(l.places.SettingsFile(), []byte("commits = false\n"), 0o644)
	l.during = func() { os.WriteFile(filepath.Join(dir, "more.md"), []byte("x\n"), 0o644) }
	l.run("", "kpc", dir)
	if got := subjects(t, dir); len(got) != 3 {
		t.Errorf("commits with commits = false: %v", got)
	}
}

func TestSessionsInProject(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	if r := l.run("", "kpc", dir); r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	id := projects(t, l).Projects[0].ID
	cfg := agentDir(t, l, "claude")
	if filepath.Base(cfg) != id {
		t.Errorf("the agent's folder %s is not named after the ID %s", cfg, id)
	}
	if target, err := os.Readlink(filepath.Join(cfg, "projects", id)); err != nil || target != filepath.Join(dir, "ai-sessions", "claude") {
		t.Errorf("sessions link %q %v", target, err)
	}
	if !slices.Contains(l.execEnv, "CLAUDE_CODE_PROJECT_DIR_NAME="+id) {
		t.Errorf("env %v", l.execEnv)
	}
	if s := readJSON(t, filepath.Join(cfg, "kingo-settings.json")); s["autoMemoryDirectory"] != filepath.Join(dir, "ai-memory") {
		t.Errorf("autoMemoryDirectory %v", s["autoMemoryDirectory"])
	}
}

func TestKoReadsBriefingAndSkills(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	os.WriteFile(filepath.Join(dir, "ai-briefing", "team", "rules.md"), []byte("Use English.\n"), 0o644)
	l.env["KINGO_DRY_RUN"] = "1"
	if r := l.run("", "kpo", dir); r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	conf := readJSON(t, filepath.Join(agentDir(t, l, "opencode"), "opencode.json"))
	var got []string
	for _, x := range conf["instructions"].([]any) {
		got = append(got, x.(string))
	}
	want := []string{filepath.Join(dir, "ai-briefing", "from-kingo-pod", "look-at-pages.md"), filepath.Join(dir, "ai-briefing", "team", "rules.md"), filepath.Join(dir, "ai-memory", "notes-for-next-session.md")}
	if !slices.Equal(got, want) {
		t.Errorf("instructions %v", got)
	}
	if skills := conf["skills"].([]any); len(skills) != 1 || skills[0] != filepath.Join(dir, "ai-skills") {
		t.Errorf("skills %v", skills)
	}
	if agents, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md")); !strings.Contains(string(agents), "- @ai-briefing/team/rules.md\n") {
		t.Errorf("AGENTS.md:\n%s", agents)
	}
}

func TestMovedProject(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.run("", "kpc", dir)
	cfg := agentDir(t, l, "claude")
	moved := filepath.Join(l.places.Home, "work", "practice")
	os.MkdirAll(filepath.Dir(moved), 0o755)
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	r := l.run("", "kpc", moved)
	if r.code != 0 || !strings.Contains(r.err, "kingo-pod found the project practice in its new folder, ~/work/practice.") {
		t.Fatalf("%d %q", r.code, r.err)
	}
	if agentDir(t, l, "claude") != cfg {
		t.Error("the moved project got new agent folders")
	}
	if p := projects(t, l).Projects[0]; p.Dir != moved {
		t.Errorf("the list did not follow: %+v", p)
	}
	if target, _ := os.Readlink(filepath.Join(cfg, "projects", filepath.Base(cfg))); target != filepath.Join(moved, "ai-sessions", "claude") {
		t.Errorf("the sessions link did not follow: %q", target)
	}
}

func TestKeyPerProject(t *testing.T) {
	l := newLaptop(t)
	practice(t, l)
	r := l.run(goodKey+"\n", "keys", "add", "my own")
	if r.code != 0 || !strings.Contains(r.out, "Your projects keep their keys. To give a project this key, run: kp projects") {
		t.Errorf("second key: %d %q", r.code, r.out)
	}
	if r := l.run("", "projects", "new", "~/projects/thesis"); r.code != 1 || !strings.Contains(r.err, `--key "my own"`) {
		t.Errorf("two keys, none named: %d %q", r.code, r.err)
	}
	if r := l.run("", "projects", "new", "~/projects/thesis", "--key", "my own"); r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	l.env["KINGO_DRY_RUN"] = "1"
	if r := l.run("", "kpc", "~/projects/thesis"); !strings.Contains(r.out, "/kingo-claude-my-own.json") {
		t.Errorf("thesis does not use its key:\n%s", r.out)
	}
	if r := l.run("", "kpc", "~/projects/practice"); !strings.Contains(r.out, "/kingo-claude-course-key.json") {
		t.Errorf("practice does not keep its key:\n%s", r.out)
	}
	// its key gone: with two left kingo cannot guess
	if r := l.run(goodKey+"\n", "keys", "add", "spare"); r.code != 0 {
		t.Fatalf("keys add spare: %q", r.err)
	}
	l.run("", "keys", "remove", "course key", "--yes")
	if r := l.run("", "kpc", "~/projects/practice"); r.code != 1 || !strings.Contains(r.err, "Say which one practice should use") {
		t.Errorf("practice without its key: %d %q", r.code, r.err)
	}
}

func TestProjectsRemove(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	l.run("", "kpc", dir)
	cfg := agentDir(t, l, "claude")
	// a conversation in the project, where Claude Code's folder links to
	links, _ := filepath.Glob(filepath.Join(cfg, "projects", "*"))
	if len(links) != 1 {
		t.Fatalf("Claude Code's folder for the project's conversations: %v", links)
	}
	if target, err := os.Readlink(links[0]); err != nil || target != filepath.Join(dir, "ai-sessions", "claude") {
		t.Fatalf("not a link into the project: %q %v", target, err)
	}
	talk := filepath.Join(links[0], "talk.jsonl")
	os.WriteFile(talk, []byte("{}\n"), 0o600)
	// its backups go too: nothing could reach them again (part 7o)
	if r := l.run("", "backup", dir); r.code != 0 {
		t.Fatal(r.err)
	}
	backups := filepath.Dir(momentsOf(t, l, dir)[0].Dir)
	if r := l.run("", "projects", "remove", "~/projects/practice"); r.code != 1 || !strings.Contains(r.err, "--yes") {
		t.Errorf("without --yes: %d %q", r.code, r.err)
	}
	r := l.run("", "projects", "remove", "~/projects/practice", "--yes")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod forgot practice. The folder ~/projects/practice stays as it is.\n  kingo-pod deleted the moments kp undo saved of it.\n") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if len(projects(t, l).Projects) != 0 {
		t.Error("still on the list")
	}
	if _, err := os.Stat(cfg); err == nil {
		t.Error("the agent's folder is still there")
	}
	if _, err := os.Stat(backups); err == nil {
		t.Error("the project's backups are still there")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Errorf("the project's folder lost its files: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ai-sessions", "claude", "talk.jsonl")); err != nil {
		t.Errorf("the conversation went with the agent's folder: %v", err)
	}

	// a project that has a course now, with moments of its own from before
	// (a move that failed): they go too, and the line says so; one that
	// cannot be deleted gets a line of its own (code review of 7o)
	later := newProject(t, l, "later")
	if r := l.run("", "backup", later); r.code != 0 {
		t.Fatal(r.err)
	}
	list := projects(t, l)
	p, _ := list.Find(later, l.places.Home)
	p.Course = "abp-fmba-2027"
	list.Save(l.places.ProjectsFile())
	own := l.places.ProjectBackups(p.ID)
	moments, _ := backup.List(own)
	if len(moments) != 1 {
		t.Fatalf("moments of its own: %+v", moments)
	}
	moment := moments[0].Dir
	if os.Getuid() != 0 { // root deletes in a read-only folder
		os.Chmod(moment, 0o500)
		t.Cleanup(func() { os.Chmod(moment, 0o700) })
	}
	r = l.run("", "projects", "remove", later, "--yes")
	if r.code != 0 || !strings.Contains(r.out, "  kingo-pod deleted the moments kp undo saved of it.\n") {
		t.Errorf("a course's project with moments of its own: %d %q %q", r.code, r.out, r.err)
	}
	if os.Getuid() != 0 && !strings.Contains(r.err, "! kingo-pod could not delete all the moments kp undo saved of this project, in ") {
		t.Errorf("a moment that could not go: %q", r.err)
	}

	// without moments, no word of them
	newProject(t, l, "empty")
	if r := l.run("", "projects", "remove", "~/projects/empty", "--yes"); r.code != 0 || strings.Contains(r.out, "moments") {
		t.Errorf("without moments: %d %q", r.code, r.out)
	}

	// an ID kingo-pod does not make (projects.toml changed by hand) deletes
	// no folder of backups
	other := filepath.Join(l.places.BackupsOfProjects(), "abcdefgh23")
	os.MkdirAll(other, 0o700)
	odd := filepath.Join(l.places.Home, "odd")
	os.MkdirAll(odd, 0o755)
	list = projects(t, l)
	list.Add(project.Project{Name: "odd", Dir: odd, ID: ""})
	list.Save(l.places.ProjectsFile())
	if r := l.run("", "projects", "remove", odd, "--yes"); r.code != 0 {
		t.Fatalf("odd: %d %q", r.code, r.err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("another project's backups went: %v", err)
	}
}

func TestProjectInsideARepository(t *testing.T) {
	l := newLaptop(t)
	repo := filepath.Join(l.places.Home, "GitHub", "thesis")
	os.MkdirAll(repo, 0o755)
	project.Init(repo)
	r := l.run("", "projects", "new", "~/GitHub/thesis/practice")
	if r.code != 0 || !strings.Contains(r.out, "inside the git repository ~/GitHub/thesis. kingo-pod does not start git here, and it does not commit") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if _, err := os.Stat(filepath.Join(repo, "practice", ".git")); err == nil {
		t.Error("kingo-pod started git inside a repository")
	}
}

func TestShortThroughALink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	a := &App{Places: places.Places{Home: link}}
	resolved, _ := filepath.EvalSymlinks(real)
	if got := a.short(filepath.Join(resolved, "projects", "practice")); got != "~/projects/practice" {
		t.Errorf("%s", got)
	}
	if got := a.short("/opt/x"); got != "/opt/x" {
		t.Errorf("%s", got)
	}
}

// kp projects browser on|off: the project's agents get Playwright's MCP
// server from their next start, or no longer; only when its programs are
// there, else the warning and nothing of it (part 7c).
func TestProjectsBrowser(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	if r := l.run("", "projects", "browser", "maybe", dir); r.code == 0 || !strings.Contains(r.err, "takes on or off") {
		t.Errorf("maybe: %d %q", r.code, r.err)
	}
	if r := l.run("", "projects", "browser", "on", "~/elsewhere"); r.code == 0 || !strings.Contains(r.err, "is not a kingo-pod project") {
		t.Errorf("not a project: %d %q", r.code, r.err)
	}
	r := l.run("", "projects", "browser", "on", "~/projects/practice")
	if r.code != 0 || !strings.Contains(r.out, "✓ The agents of practice have a browser from their next start") || !projects(t, l).Projects[0].Browser {
		t.Fatalf("on: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "projects", "browser", "on", "~/projects/practice"); !strings.Contains(r.out, "have a browser already") {
		t.Errorf("on again: %q", r.out)
	}
	if r := l.run("", "projects"); !strings.Contains(r.out, "browser") {
		t.Errorf("the list does not say so: %q", r.out)
	}
	mcpFile := func() string {
		data, _ := os.ReadFile(filepath.Join(agentDir(t, l, "claude"), "kingo-mcp.json"))
		return string(data)
	}

	// the programs are not there (no download here): no browser, and why
	r = l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "starts without its browser this time") || strings.Contains(mcpFile(), "browser-mcp") {
		t.Errorf("without the programs: %d %q %s", r.code, r.err, mcpFile())
	}

	// with them, and playwright-core's MCP server
	installed(t, l, "browser", "node", "playwright")
	it, _ := versions.Item("playwright", versions.Platform())
	server := filepath.Join(it.Dir(l.places.Programs()), "node_modules", "playwright-core", "lib", "entry", "mcp.js")
	os.MkdirAll(filepath.Dir(server), 0o755)
	os.WriteFile(server, nil, 0o644)
	if r := l.run("", "kpc", dir); r.code != 0 || strings.Contains(r.err, "without its browser") || !strings.Contains(mcpFile(), "/bin/browser-mcp") {
		t.Errorf("with the programs: %d %q %s", r.code, r.err, mcpFile())
	}

	r = l.run("", "projects", "browser", "off", "~/projects/practice")
	if r.code != 0 || !strings.Contains(r.out, "✓ The agents of practice have no browser from their next start") || projects(t, l).Projects[0].Browser {
		t.Fatalf("off: %d %q %q", r.code, r.out, r.err)
	}
	l.run("", "kpc", dir)
	if strings.Contains(mcpFile(), "browser-mcp") {
		t.Errorf("off, and the agent still gets it: %s", mcpFile())
	}
}
