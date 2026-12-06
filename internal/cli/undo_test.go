package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// undoCourse is the preview project of a course with n8n, its apps in a
// fake Podman, and the project's key.
func undoCourse(t *testing.T) (l *laptop, dir, course string, f *fakePodman) {
	t.Helper()
	l = newLaptop(t)
	l.goos = "linux"
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	dir, _, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	course = "abp-fmba-2027-preview"
	list, _ := project.Load(l.places.ProjectsFile())
	p, _ := list.Find(dir, l.places.Home)
	p.Keys = map[string]string{"openrouter": "course-key"}
	list.Save(l.places.ProjectsFile())
	f = &fakePodman{live: true, onRun: func(args []string) {
		if slices.Contains(args, "kingo-pod-"+course+"-n8n") {
			n8n := serve()
			n8n.AddWorkflow("wf1", "Triage")
		}
	}}
	l.podman = f
	return l, dir, course, f
}

func TestUndo(t *testing.T) {
	l, dir, course, f := undoCourse(t)
	r := l.run("", "undo")
	if r.code != 0 || r.out != "kingo-pod has saved no moment of "+course+" yet. It saves one before each session.\n" {
		t.Fatalf("no moment: %d %q %s", r.code, r.out, r.err)
	}

	// while the apps do not run, kingo backup saves only the files
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("first"), 0o644)
	if r := l.run("", "backup"); r.code != 0 {
		t.Fatal(r.err)
	}
	// + Save this moment: with the apps' data, so it starts them
	r = l.run("", "undo", "--to", "now")
	if r.code != 0 || r.out != "✓ kingo-pod saved this moment. kp undo shows it as today 11:40 and can bring it back.\n" {
		t.Fatalf("save: %d %q %s", r.code, r.out, r.err)
	}
	list, _ := backup.List(l.places.Backups(course))
	if len(list) != 2 || list[0].Why != backup.Saved || list[0].Parts[backup.Database("n8n")] == "" || list[0].Parts["n8n/wf1.json"] == "" {
		t.Fatalf("saved: %+v", list)
	}
	saved := filepath.Base(list[0].Dir)

	r = l.run("", "undo")
	contains(t, "the list", r.out, "kingo-pod saved these moments of "+course+":\n  today 11:40      saved by you\n  today 11:40      saved by you  (your files only)\n",
		"To bring one back, or to start the apps anew, run kp undo in a terminal.")

	// your files: the changed one back, the new one gone; the moment
	// before the undo holds them
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("second"), 0o644)
	os.WriteFile(filepath.Join(dir, "extra.md"), []byte("new"), 0o644)
	// made after the moment (the laptop's clock says 11:40); one that was
	// there before and not in git then, as in an older [gitignore], stays
	later := time.Date(2027, 3, 2, 11, 41, 0, 0, time.Local)
	os.Chtimes(filepath.Join(dir, "extra.md"), later, later)
	os.WriteFile(filepath.Join(dir, "older.md"), []byte("outside git then"), 0o644)
	f.calls = nil
	r = l.run("", "undo", "--to", saved, "--what", "files")
	if r.code != 0 {
		t.Fatalf("files: %s %s", r.out, r.err)
	}
	contains(t, "files", r.out, "✓ kingo-pod brought back your files from the moment today 11:40.\n  To go back to how it was before, run kp undo and pick the moment today 11:40 before an undo.\n")
	if text := read(t, filepath.Join(dir, "notes.md")); text != "first" {
		t.Errorf("notes.md: %q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "extra.md")); err == nil {
		t.Error("extra.md stayed")
	}
	if text := read(t, filepath.Join(dir, "older.md")); text != "outside git then" {
		t.Errorf("older.md: %q", text)
	}
	os.Remove(filepath.Join(dir, "older.md"))
	if f.called("stop") != 0 {
		t.Errorf("your files alone stopped an app: %v", f.calls)
	}
	list, _ = backup.List(l.places.Backups(course))
	i := slices.IndexFunc(list, func(b backup.About) bool { return b.Why == backup.Undo })
	if i < 0 || list[i].Parts[backup.Files] == list[slices.IndexFunc(list, func(b backup.About) bool { return b.Why == backup.Saved })].Parts[backup.Files] {
		t.Errorf("the moment before the undo: %+v", list)
	}

	// one file
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("third"), 0o644)
	os.WriteFile(filepath.Join(dir, "other.md"), []byte("stays"), 0o644)
	r = l.run("", "undo", "--to", saved, "--what", "files/notes.md")
	contains(t, "one file", r.out, "✓ kingo-pod brought back the file notes.md from the moment today 11:40.")
	if read(t, filepath.Join(dir, "notes.md")) != "first" || read(t, filepath.Join(dir, "other.md")) != "stays" {
		t.Error("one file: not as it should be")
	}

	// n8n: its database from the moment, the app stopped meanwhile
	f.calls, f.inputs = nil, nil
	r = l.run("", "undo", "--to", saved, "--what", "n8n")
	if r.code != 0 {
		t.Fatalf("n8n: %s %s", r.out, r.err)
	}
	contains(t, "n8n", r.out, "✓ kingo-pod brought back n8n from the moment today 11:40.", "To see your login for n8n, run kp apps and pick n8n, then Show the login.")
	pg, n8n := "kingo-pod-"+course+"-postgres", "kingo-pod-"+course+"-n8n"
	if !slices.ContainsFunc(f.inputs, func(in string) bool {
		return strings.HasPrefix(in, "exec -i "+pg+" psql -U kingo -d n8n_kingo_back") && strings.Contains(in, "1\tn8n")
	}) {
		t.Errorf("the dump did not go back: %q", f.inputs)
	}
	if f.called("stop", "-t", "10", n8n) != 1 || f.called("start", n8n) != 1 {
		t.Errorf("n8n not stopped and started: %v", f.calls)
	}

	// everything: the files, and each database
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("again"), 0o644)
	f.inputs = nil
	if r := l.run("", "undo", "--to", saved, "--what", "everything"); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod brought back your files, n8n and classroom from the moment today 11:40.") {
		t.Fatalf("everything: %d %s %s", r.code, r.out, r.err)
	}
	for _, db := range []string{"n8n", "classroom"} {
		if !slices.ContainsFunc(f.inputs, func(in string) bool {
			return strings.HasPrefix(in, "exec -i "+pg+" psql -U kingo -d "+db+"_kingo_back")
		}) {
			t.Errorf("%s did not go back: %q", db, f.inputs)
		}
	}
	if read(t, filepath.Join(dir, "notes.md")) != "first" {
		t.Error("everything: notes.md")
	}

	// a moment with n8n's executions: they come back with n8n
	if r := l.run("", "undo", "--to", "now", "--executions"); r.code != 0 {
		t.Fatal(r.err)
	}
	list, _ = backup.List(l.places.Backups(course))
	withExecutions := list[slices.IndexFunc(list, func(b backup.About) bool { return b.Executions })]
	f.inputs = nil
	if r := l.run("", "undo", "--to", filepath.Base(withExecutions.Dir), "--what", "n8n"); r.code != 0 {
		t.Fatal(r.err)
	}
	if n := len(slices.DeleteFunc(slices.Clone(f.inputs), func(in string) bool { return !strings.Contains(in, "-d n8n_kingo_back") })); n != 2 {
		t.Errorf("n8n and its executions: %d inputs: %q", n, f.inputs)
	}

	// a file kingo cannot read: it cannot save the files first, so they stay
	locked := filepath.Join(dir, "locked.md")
	os.WriteFile(locked, []byte("x"), 0)
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("unsaved"), 0o644)
	r = l.run("", "undo", "--to", saved, "--what", "files")
	os.Chmod(locked, 0o644)
	os.Remove(locked)
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod changed nothing, because it could not save how it is now first: your files are not in the backup") ||
		read(t, filepath.Join(dir, "notes.md")) != "unsaved" {
		t.Errorf("unsaved files: %d %s", r.code, r.err)
	}

	// what the moment does not have
	for _, c := range []struct{ to, what, msg string }{
		{saved, "langflow", "--what takes everything, files, n8n, classroom, or one of them"},
		{saved, "n8n/nope", "the moment has no workflow nope"},
		{"2020-01-01-000000-session", "files", "kingo-pod has no saved moment \"2020-01-01-000000-session\" of " + course},
		{"beginning", "langflow", "only n8n or everything can start anew"},
	} {
		if r := l.run("", "undo", "--to", c.to, "--what", c.what); r.code != 1 || !strings.Contains(r.err, c.msg) {
			t.Errorf("%s %s: %d %s", c.to, c.what, r.code, r.err)
		}
	}

	// the beginning: n8n anew, the files stay
	f.inputs = nil
	r = l.run("", "undo", "--to", "beginning", "--what", "n8n")
	if r.code != 0 {
		t.Fatalf("beginning: %s %s", r.out, r.err)
	}
	contains(t, "beginning", r.out, "✓ kingo-pod started n8n anew, as at the start of the course. Your files stayed as they were.", "n8n has a new login now.")
	if slices.ContainsFunc(f.inputs, func(in string) bool { return strings.Contains(in, "-d n8n_kingo_back") }) {
		t.Errorf("something went into the new database: %q", f.inputs)
	}
	if read(t, filepath.Join(dir, "notes.md")) != "unsaved" {
		t.Error("the beginning changed a file")
	}

	// kingo cannot save how it is now: nothing changes
	f.dumpFails = true
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("fourth"), 0o644)
	r = l.run("", "undo", "--to", saved, "--what", "everything")
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod changed nothing, because it could not save how it is now first") {
		t.Errorf("no backup: %d %s", r.code, r.err)
	}
	if read(t, filepath.Join(dir, "notes.md")) != "fourth" {
		t.Error("a file changed without a backup first")
	}
	if r := l.run("", "help"); !strings.Contains(r.out, "kp undo ") {
		t.Errorf("kp undo not in the help:\n%s", r.out)
	}
}

// The beginning with course data: everything is n8n and classroom anew,
// with the course's tables. A preview tells the teacher how to load new
// course data.
func TestUndoBeginningWithCourseData(t *testing.T) {
	l, _, _, f := undoCourse(t)
	src := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	os.MkdirAll(filepath.Join(src, "course-data"), 0o755)
	os.WriteFile(filepath.Join(src, "course-data", "mails.csv"), []byte("id\n1\n"), 0o644)
	r := l.run("", "course", "preview", src)
	contains(t, "preview", r.out, "course-data/ changed. The classroom of the preview project keeps the data it has. To load the new data, run kp undo ~/kingo-pod-preview/abp-fmba-2027 and choose \"the beginning\", then \"course data\".\n")
	r = l.run("", "undo", "--to", "beginning", "--what", "everything")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod started n8n and course data anew, as at the start of the course. Your files stayed as they were.") {
		t.Fatalf("everything: %d %s %s", r.code, r.out, r.err)
	}
	if !slices.ContainsFunc(f.inputs, func(in string) bool {
		// into the database that then takes classroom's place
		return strings.Contains(in, `-d classroom_kingo_back -v ON_ERROR_STOP=1 -q -c COPY "public"."mails" ("id")`) && strings.HasSuffix(in, " < id\n1\n")
	}) {
		t.Errorf("the course data did not load: %q", f.inputs)
	}
	if r := l.run("", "undo", "--to", "beginning", "--what", "course-data"); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod started course data anew, as at the start of the course.") {
		t.Errorf("course data: %d %s %s", r.code, r.out, r.err)
	}
	// the same again: nothing to say
	if r := l.run("", "course", "preview", src); strings.Contains(r.out, "course-data/ changed") {
		t.Errorf("preview again: %s", r.out)
	}
	// no preview copy before: nothing to say either; the apps' first start
	// loads the data
	os.WriteFile(filepath.Join(src, "course-data", "mails.csv"), []byte("id\n2\n"), 0o644)
	os.RemoveAll(l.places.Course("abp-fmba-2027-preview"))
	if r := l.run("", "course", "preview", src); r.code != 0 || strings.Contains(r.out, "course-data/ changed") {
		t.Errorf("first preview: %d %s %s", r.code, r.out, r.err)
	}
}

// A moment from newer versions of the apps: only the files go back.
func TestUndoNewerApps(t *testing.T) {
	l, dir, course, _ := undoCourse(t)
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("first"), 0o644)
	if r := l.run("", "undo", "--to", "now"); r.code != 0 {
		t.Fatal(r.err)
	}
	list, _ := backup.List(l.places.Backups(course))
	about := filepath.Join(list[0].Dir, "about.toml")
	text := read(t, about)
	os.WriteFile(about, []byte(strings.Replace(text, `apps = '2.0.0'`, `apps = '9.9.9'`, 1)), 0o600)
	r := l.run("", "undo", "--to", filepath.Base(list[0].Dir), "--what", "n8n")
	if r.code != 1 || !strings.Contains(r.err, "! This moment comes from newer versions of the apps, the ones of kingo-pod 9.9.9.") ||
		!strings.Contains(r.err, "--what takes everything, files, or one of them") {
		t.Errorf("%d %s", r.code, r.err)
	}
}

// momentsOf are the moments kp undo saved of the project in dir, newest
// first.
func momentsOf(t *testing.T, l *laptop, dir string) []backup.About {
	t.Helper()
	p, _ := projects(t, l).Find(dir, l.places.Home)
	if p == nil {
		t.Fatalf("no project in %s", dir)
	}
	a, _ := l.app()
	list, err := a.moments(p)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// kp undo in a project without a course brings its files back, as in the
// project of a course without apps (part 7o).
func TestUndoWithoutCourse(t *testing.T) {
	l := newLaptop(t)
	dir := newProject(t, l, "mine")
	r := l.run("", "undo", dir)
	if r.code != 0 || r.out != "kingo-pod has saved no moment of mine yet. It saves one before each session.\n" {
		t.Fatalf("no moment: %d %q %s", r.code, r.out, r.err)
	}
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("first"), 0o644)
	if r = l.run("", "undo", dir, "--to", "now"); r.code != 0 {
		t.Fatalf("save: %d %s", r.code, r.err)
	}
	r = l.run("", "undo", dir)
	if r.code != 0 || r.out != "kingo-pod saved these moments of mine:\n  today 11:40      saved by you\nTo bring one back, run kp undo in a terminal.\n" {
		t.Errorf("the list: %d %q %s", r.code, r.out, r.err)
	}
	list := momentsOf(t, l, dir)
	if len(list) != 1 {
		t.Fatalf("moments: %+v", list)
	}
	saved := filepath.Base(list[0].Dir)

	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("second"), 0o644)
	os.WriteFile(filepath.Join(dir, "extra.md"), []byte("new"), 0o644)
	later := time.Date(2027, 3, 2, 11, 41, 0, 0, time.Local) // made after the moment
	os.Chtimes(filepath.Join(dir, "extra.md"), later, later)
	r = l.run("", "undo", dir, "--to", saved, "--what", "files")
	contains(t, "files", r.out, "✓ kingo-pod brought back your files from the moment today 11:40.\n  To go back to how it was before, run kp undo and pick the moment today 11:40 before an undo.\n")
	if text := read(t, filepath.Join(dir, "notes.md")); text != "first" {
		t.Errorf("notes.md: %q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "extra.md")); err == nil {
		t.Error("extra.md stayed")
	}
	if list = momentsOf(t, l, dir); len(list) != 2 || list[0].Why != backup.Undo {
		t.Errorf("the moment before the undo: %+v", list)
	}

	if r = l.run("", "undo", dir, "--to", "beginning"); r.code != 1 || !strings.Contains(r.err, "mine has no apps, so there is nothing to start anew") {
		t.Errorf("the beginning: %d %s", r.code, r.err)
	}
	if r = l.run("", "undo", dir, "--to", saved, "--what", "n8n"); r.code != 1 || !strings.Contains(r.err, "--what takes everything, files, or one of them") {
		t.Errorf("n8n: %d %s", r.code, r.err)
	}
	// another project without a course has moments of its own
	other := newProject(t, l, "other")
	if r = l.run("", "undo", other, "--to", saved); r.code != 1 || !strings.Contains(r.err, "kingo-pod has no saved moment \""+saved+"\" of other") {
		t.Errorf("another project: %d %s", r.code, r.err)
	}
}

// A project without a course that gets one keeps its moments: they go
// among the course's, one whose name the course has under a free name, and
// kp undo brings back their files (code review of 7o).
func TestUndoAfterTheProjectGotACourse(t *testing.T) {
	l := newLaptop(t)
	srv := tlsServer(t, l)
	l.run(goodKey+"\n", "keys", "add", "course key")
	dir := filepath.Join(l.places.Home, "abp-fmba-2027") // where kp install puts the course
	if r := l.run("", "projects", "new", dir); r.code != 0 {
		t.Fatal(r.err)
	}
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("mine"), 0o644)
	if r := l.run("", "undo", dir, "--to", "now"); r.code != 0 {
		t.Fatal(r.err)
	}
	list := momentsOf(t, l, dir)
	if len(list) != 1 {
		t.Fatalf("moments: %+v", list)
	}
	name := filepath.Base(list[0].Dir)
	os.MkdirAll(filepath.Join(l.places.Backups("abp-fmba-2027"), name), 0o700) // the course has that name

	p, _ := projects(t, l).Find(dir, l.places.Home)
	own := l.places.ProjectBackups(p.ID)

	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.0.0", "First version.", "", nil))
	url := l.tls.URL + "/abp-fmba-2027.kp"
	if os.Getuid() != 0 { // root writes into a read-only folder
		// the move fails: the moments stay, and the next kp install moves them
		course := l.places.Backups("abp-fmba-2027")
		os.Chmod(course, 0o500)
		r := l.run("", "install", url)
		os.Chmod(course, 0o700)
		if r.code != 0 || !strings.Contains(r.err, "They stay in ") || !strings.Contains(r.err, "kingo-pod tries again at the next kp install or kp update of the course.") || !backup.Has(own) {
			t.Fatalf("install, the move failed: %d %s %s", r.code, r.out, r.err)
		}
	}
	if r := l.run("", "install", url); r.code != 0 || strings.Contains(r.err, "moments") {
		t.Fatalf("install: %s %s", r.out, r.err)
	}
	if list = momentsOf(t, l, dir); len(list) != 1 || filepath.Base(list[0].Dir) != name+"-2" || list[0].Course != "" {
		t.Fatalf("the course's moments: %+v", list)
	}
	if backup.Has(own) {
		t.Error("a moment left behind")
	}

	r := l.run("", "undo", dir)
	contains(t, "the list", r.out, "kingo-pod saved these moments of abp-fmba-2027:\n  today 11:40      saved by you\n")
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("changed"), 0o644)
	if r = l.run("", "undo", dir, "--to", name+"-2", "--what", "files"); r.code != 0 {
		t.Fatalf("files: %s %s", r.out, r.err)
	}
	if text := read(t, filepath.Join(dir, "notes.md")); text != "mine" {
		t.Errorf("notes.md: %q", text)
	}
}

// A version with other course data waits for kingo update, which asks
// before it loads it into classroom (plan of step 4, part 4g).
func TestKcLetsNewCourseDataWait(t *testing.T) {
	l, srv, dir := installedCourse(t)
	installed(t, l, versions.Names...)
	src := filepath.Join(l.places.Home, "courses", "abp-fmba-2027")
	spec := filepath.Join(src, course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = [\"n8n\"]\nfrom = \"2.0.0\"\n", 1)
	os.WriteFile(spec, []byte(text), 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.1.0", "n8n.", "", nil))
	f := &fakePodman{}
	l.podman = f
	if r := l.run("", "update", "--programs"); r.code != 0 {
		t.Fatalf("update: %s %s", r.out, r.err)
	}

	os.MkdirAll(filepath.Join(src, "course-data"), 0o755)
	os.WriteFile(filepath.Join(src, "course-data", "mails.csv"), []byte("id\n1\n"), 0o644)
	srv.put("/abp-fmba-2027.kp", buildCourse(t, l, "abp-fmba-2027", "1.2.0", "Mails.", "", nil))
	l.podman = nil // the agent starts without the apps
	r := l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! Version 1.2.0 of the course abp-fmba-2027 is ready, but it brings new course data. Run kp update to get it.") {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	// kingo update takes it; classroom is there, so it asks first, and
	// without a terminal it loads nothing
	f.volumes = map[string]string{"kingo-pod-abp-fmba-2027-postgres": "abp-fmba-2027"}
	l.podman = f
	r = l.run("", "update", "--programs")
	contains(t, "update", r.out, "✓ kingo-pod installed version 1.2.0 of the course abp-fmba-2027. You had version 1.1.0.\n  What is new: Mails.",
		"The new version brings new course data for classroom. kingo-pod did not load it. To load it later, run kp undo and choose the beginning, then course data.")
	if f.called("exec", "-i", "kingo-pod-abp-fmba-2027-postgres", "psql", "-U", "kingo", "-d", "classroom") != 0 {
		t.Errorf("loaded without a yes: %v", f.calls)
	}
}

// covers: the backup before an undo must hold what the undo changes, also
// for one item.
func TestCovers(t *testing.T) {
	now := backup.About{Parts: map[string]string{backup.Files: "a", backup.Database("n8n"): "b"}, Missing: []string{"the database langflow is not in the backup: it went wrong"}}
	for _, sel := range []undoSel{{parts: []string{partFiles, partN8n}}, {kind: partFiles, id: "a.md"}, {kind: partN8n, id: "wf1"}} {
		if err := covers(now, sel); err != nil {
			t.Errorf("%+v: %v", sel, err)
		}
	}
	for _, sel := range []undoSel{{parts: []string{partFiles, partLangflow}}, {kind: partLangflow, id: "f1"}} {
		if err := covers(now, sel); err == nil || err.Error() != "the database langflow is not in the backup: it went wrong" {
			t.Errorf("%+v: %v", sel, err)
		}
	}
	if err := covers(backup.About{}, undoSel{kind: partFiles, id: "a.md"}); err == nil || err.Error() != "the backup lacks your files" {
		t.Errorf("no files: %v", err)
	}
}

// dataChanged: without an old version there is nothing to compare.
func TestDataChanged(t *testing.T) {
	old, now := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(now, "course-data"), 0o755)
	os.WriteFile(filepath.Join(now, "course-data", "a.sql"), []byte("SELECT 1;"), 0o644)
	if changed, err := dataChanged("", now); changed || err != nil {
		t.Errorf("no old version: %v %v", changed, err)
	}
	if changed, err := dataChanged(old, now); !changed || err != nil {
		t.Errorf("new data: %v %v", changed, err)
	}
	if changed, err := dataChanged(now, now); changed || err != nil {
		t.Errorf("the same: %v %v", changed, err)
	}
}

// A course that has no apps (any more) brings back only the files of a
// moment that holds classroom too.
func TestCanGoBackWithoutApps(t *testing.T) {
	b := backup.About{Parts: map[string]string{backup.Files: "a", backup.Database("classroom"): "b"}}
	parts, why := (&App{}).canGoBack(&undoing{spec: &course.Spec{}}, b)
	if !slices.Equal(parts, []string{partFiles}) || why != "" {
		t.Errorf("%v %q", parts, why)
	}
}

// "everything" names its parts, also one that [reset] leaves out.
func TestEverythingGoes(t *testing.T) {
	if got := everythingGoes([]string{"n8n", "langflow", "course-data"}); got != "n8n, Langflow and course data; your files stay" {
		t.Errorf("%q", got)
	}
}

// A database that cannot be saved stops only an undo that changes it: the
// moment is saved without it, and the files go back.
func TestUndoWhileADumpFails(t *testing.T) {
	l, dir, course, f := undoCourse(t)
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("first"), 0o644)
	f.dumpFails = true
	r := l.run("", "undo", "--to", "now")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod saved this moment.") || !strings.Contains(r.err, "! The database ") {
		t.Fatalf("save: %d %s %s", r.code, r.out, r.err)
	}
	list, _ := backup.List(l.places.Backups(course))
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("second"), 0o644)
	r = l.run("", "undo", "--to", filepath.Base(list[0].Dir), "--what", "files")
	if r.code != 0 || read(t, filepath.Join(dir, "notes.md")) != "first" {
		t.Errorf("files: %d %s %s", r.code, r.out, r.err)
	}
}

// The moment an undo brings back stays, though the backup before the undo
// would drop it by the rule of what stays: one before an undo, 20 days old.
func TestUndoKeepsItsMoment(t *testing.T) {
	l, dir, course, _ := undoCourse(t)
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("then"), 0o644)
	if r := l.run("", "undo", "--to", "now"); r.code != 0 {
		t.Fatal(r.err)
	}
	list, _ := backup.List(l.places.Backups(course))
	about := filepath.Join(list[0].Dir, "about.toml")
	var b backup.About
	data, _ := os.ReadFile(about)
	if err := toml.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	b.Why, b.When = backup.Undo, b.When.Add(-20*24*time.Hour)
	data, _ = toml.Marshal(b)
	os.WriteFile(about, data, 0o600)

	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("now"), 0o644)
	r := l.run("", "undo", "--to", filepath.Base(list[0].Dir), "--what", "files")
	if r.code != 0 || read(t, filepath.Join(dir, "notes.md")) != "then" {
		t.Errorf("%d %s %s", r.code, r.out, r.err)
	}
}

// Qdrant's collections are a part of kp undo as a database is (plan of
// step 6, part 6d): by their list among the snapshots of a backup.
func TestQdrantIsAPart(t *testing.T) {
	if partWords["qdrant"] != "Qdrant" || partFile("qdrant") != backup.Snapshots("qdrant") || partFile("n8n") != backup.Database("n8n") {
		t.Errorf("words %q, files %q %q", partWords["qdrant"], partFile("qdrant"), partFile("n8n"))
	}
	if anewWords["qdrant"].goes != "an empty Qdrant: your collections go" {
		t.Errorf("anew: %+v", anewWords["qdrant"])
	}
	b := backup.About{Parts: map[string]string{backup.Files: "a", backup.Database("n8n"): "b", backup.Snapshots("qdrant"): "c"}}
	spec := &course.Spec{Apps: course.Apps{On: []string{"n8n", "qdrant"}, From: "2.0.0"}}
	c := apps.Course{From: "2.0.0"}
	if parts, why := (&App{}).canGoBack(&undoing{spec: spec, c: &c}, b); !slices.Equal(parts, []string{partFiles, "n8n", "qdrant"}) || why != "" {
		t.Errorf("%v %q", parts, why)
	}
	// a moment saved without Qdrant's list cannot bring Qdrant back
	delete(b.Parts, backup.Snapshots("qdrant"))
	if parts, _ := (&App{}).canGoBack(&undoing{spec: spec, c: &c}, b); slices.Contains(parts, "qdrant") {
		t.Errorf("%v", parts)
	}
	if err := covers(backup.About{Parts: map[string]string{}}, undoSel{parts: []string{"qdrant"}}); err == nil || err.Error() != "the backup lacks the collections of Qdrant" {
		t.Errorf("covers: %v", err)
	}
}
