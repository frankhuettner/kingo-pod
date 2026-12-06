package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeapps"
)

// kc saves the project and its apps before the session, and the agent
// starts while pg_dump still runs (plan of step 4, part 4f).
func TestKcBacksUp(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("keys add: %q", r.err)
	}
	dir, _, serve := appsCoursePreview(t, l, "abp-fmba-2027")
	installed(t, l, "nono", "claude")
	course := "abp-fmba-2027-preview"
	var n8n *fakeapps.N8n
	f := &fakePodman{live: true, dumpHold: make(chan struct{}), dumpSlow: true, onRun: func(args []string) {
		if slices.Contains(args, "kingo-pod-"+course+"-n8n") {
			n8n = serve()
			n8n.AddWorkflow("wf1", "Triage")
		}
	}}
	l.podman = f
	backups := l.places.Backups(course)
	l.during = func() {
		// the agent runs: the dumps have begun, and wait
		if list, _ := backup.List(backups); len(list) != 0 {
			t.Error("the backup was done before the agent started")
		}
		f.mu.Lock()
		begun := f.begun
		f.mu.Unlock()
		if begun != 2 {
			t.Errorf("the agent started before the dumps began: %d of 2", begun)
		}
		close(f.dumpHold)
	}
	r := l.run("", "kpc")
	if r.code != 0 || len(l.exec) == 0 {
		t.Fatalf("kpc: %d %s", r.code, r.err)
	}
	list, err := backup.List(backups)
	if err != nil || len(list) != 1 {
		t.Fatalf("backups: %+v %v\n%s", list, err, r.err)
	}
	b := list[0]
	for _, part := range []string{backup.Files, backup.Database("classroom"), backup.Database("n8n"), "n8n/wf1.json"} {
		if b.Parts[part] == "" {
			t.Errorf("no %s in %v", part, b.Parts)
		}
		if _, err := os.Stat(filepath.Join(b.Dir, part)); err != nil {
			t.Error(err)
		}
	}
	if b.Why != backup.Session || b.Course != course || b.Apps != "2.0.0" || len(b.Missing) != 0 {
		t.Errorf("about: %+v", b)
	}
	// n8n's executions not, and not their rows: only on request
	for _, c := range f.calls {
		if slices.Contains(c, "pg_dump") && slices.Contains(c, "n8n") && !slices.Contains(c, "--exclude-table-data=execution*") {
			t.Errorf("n8n with its executions: %v", c)
		}
	}
	if strings.Contains(r.err, "backup") {
		t.Errorf("a line about the backup: %s", r.err)
	}

	// nothing changed: no second backup
	l.during = nil
	f.dumpHold, f.dumpSlow = nil, false
	if r := l.run("", "kpc"); r.code != 0 {
		t.Fatal(r.err)
	}
	if list, _ := backup.List(backups); len(list) != 1 {
		t.Errorf("the same state again: %d backups", len(list))
	}
	if r := l.run("", "status"); !strings.Contains(r.out, "Backup     today 11:40, before a session. To go back: kp undo\n") {
		t.Errorf("status:\n%s", r.out)
	}

	// a file changed: another one
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("new"), 0o644)
	if r := l.run("", "kpc"); r.code != 0 {
		t.Fatal(r.err)
	}
	if list, _ := backup.List(backups); len(list) != 2 {
		t.Errorf("a changed file: %d backups", len(list))
	}

	// pg_dump fails: the agent starts, and kingo says what the backup lacks
	f.dumpFails = true
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("newer"), 0o644)
	r = l.run("", "kpc")
	if r.code != 0 || !strings.Contains(r.err, "! The backup before this session is not complete.\n  The database classroom is not in the backup: ") {
		t.Errorf("a failed dump: %d\n%s", r.code, r.err)
	}
	f.dumpFails = false

	// kingo backup: the student's own, also when nothing changed
	r = l.run("", "backup")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod saved the backup in ") {
		t.Fatalf("kp backup: %d %s %s", r.code, r.out, r.err)
	}
	// (the test's clock stands still, so the list cannot tell which is newest)
	if list, _ := backup.List(backups); len(list) != 4 || !slices.ContainsFunc(list, func(b backup.About) bool { return b.Why == backup.Saved }) {
		t.Errorf("after kp backup: %+v", list)
	}
	if r := l.run("", "help", "all"); strings.Contains(r.out, "backup") {
		t.Errorf("kp backup in the help:\n%s", r.out)
	}

	// before the apps start in new versions (apps.Manager.BeforeNewVersions):
	// with the project's files; a database it cannot save stops them
	a, out := l.app()
	c, err := a.appsCourse(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := a.courseManager(c, false)
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("before the update"), 0o644)
	if err := a.backupBeforeNewVersions(t.Context(), c, m); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	list, _ = backup.List(backups)
	i := slices.IndexFunc(list, func(b backup.About) bool { return b.Why == backup.Update })
	if i < 0 || list[i].Parts[backup.Files] == "" || list[i].Parts[backup.Database("n8n")] == "" || !strings.Contains(out.String(), "kingo-pod is saving the data of the apps") {
		t.Errorf("before new versions: %+v\n%s", list, out)
	}
	f.dumpFails = true
	if err := a.backupBeforeNewVersions(t.Context(), c, m); err == nil || !strings.Contains(err.Error(), "the database n8n") {
		t.Errorf("a database not saved: %v", err)
	}
	// also when it fails after it began (code review of step 4)
	f.dumpFails, f.dumpFailsLate = false, true
	if err := a.backupBeforeNewVersions(t.Context(), c, m); err == nil || !strings.Contains(err.Error(), "the database n8n") {
		t.Errorf("a database that failed halfway: %v", err)
	}
}

// A project without a course is saved before each session too, as the
// project of a course without apps: in a folder of its own, by its ID, so
// that two such projects keep apart (part 7o).
func TestKcWithoutCourseBacksUp(t *testing.T) {
	l := newLaptop(t)
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatal(r.err)
	}
	installed(t, l, "nono", "claude")
	sums := map[string]string{}
	for _, name := range []string{"practice", "thesis"} {
		dir := newProject(t, l, name)
		os.WriteFile(filepath.Join(dir, "notes.md"), []byte(name), 0o644)
		l.cwd = dir
		if r := l.run("", "kpc"); r.code != 0 || len(l.exec) == 0 {
			t.Fatalf("kpc in %s: %d %s", name, r.code, r.err)
		}
		list := momentsOf(t, l, dir)
		if len(list) != 1 || list[0].Why != backup.Session || list[0].Course != "" || list[0].Parts[backup.Files] == "" {
			t.Fatalf("the backup of %s: %+v", name, list)
		}
		sums[name] = list[0].Parts[backup.Files]
	}
	if sums["practice"] == sums["thesis"] {
		t.Error("the two projects share their files' backup")
	}
	if r := l.run("", "status"); !strings.Contains(r.out, "Backup     today 11:40, before a session. To go back: kp undo\n") {
		t.Errorf("kp status: %s", r.out)
	}
	if r := l.run("", "backup"); r.code != 0 {
		t.Errorf("kp backup: %d %s", r.code, r.err)
	}
}

// The folder of a project's backups: its course's, or its own, and that
// only for an ID that kingo-pod makes: an empty one, or one that leads
// out, has none, so that nothing writes or deletes a folder above (code
// review of 7o).
func TestBackupsOf(t *testing.T) {
	l := newLaptop(t)
	a, _ := l.app()
	if dir, err := a.backupsOf(&project.Project{Course: "abp-fmba-2027", ID: "abcdefgh23"}); err != nil || dir != l.places.Backups("abp-fmba-2027") {
		t.Errorf("a course's: %q %v", dir, err)
	}
	if dir, err := a.backupsOf(&project.Project{ID: "abcdefgh23"}); err != nil || dir != l.places.ProjectBackups("abcdefgh23") {
		t.Errorf("a project's: %q %v", dir, err)
	}
	for _, id := range []string{"", "..", "a/b", "../../../x"} {
		if dir, err := a.ownBackups(id); err == nil {
			t.Errorf("the ID %q: %q", id, dir)
		}
	}
	if _, err := a.startBackup(t.Context(), toBackUp{dir: l.places.Home, why: backup.Saved}); err == nil || !strings.Contains(err.Error(), "keeps no backups for the project ID") {
		t.Errorf("a backup with neither a course nor a project: %v", err)
	}
}

// tooBig puts files into dir that are too big together for a backup
// (project.MaxCommit), sparse: they take no room on the disk. kingo-pod's
// commits are off, which would read them.
func tooBig(t *testing.T, l *laptop, dir string) {
	t.Helper()
	os.WriteFile(l.places.SettingsFile(), []byte("commits = false\n"), 0o600)
	os.MkdirAll(filepath.Join(dir, "big"), 0o755)
	for i := range project.MaxCommit/(project.MaxFile-1) + 1 {
		f, err := os.Create(filepath.Join(dir, "big", fmt.Sprintf("part-%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		f.Truncate(project.MaxFile - 1)
		f.Close()
	}
}

// unreadable writes the file name, which kingo-pod cannot read.
func unreadable(t *testing.T, name string) {
	t.Helper()
	os.WriteFile(name, []byte("x"), 0o000)
	t.Cleanup(func() { os.Chmod(name, 0o600) })
}

// Files too big for a backup, kingo names once, not at each session, in
// either kind of project; what a backup lacks for another reason, at each
// (code review of 7o).
func TestKcSaysTooBigOnce(t *testing.T) {
	const said = "! The backup before this session is not complete.\n  Your files are not in the backup: "

	// a course's project, whose apps' data changes between the sessions,
	// so that each session's backup is kept
	l, dir, _, f := undoCourse(t)
	installed(t, l, "nono", "claude")
	tooBig(t, l, dir)
	if r := l.run("", "kpc", dir); r.code != 0 || !strings.Contains(r.err, said+"the files of the project are too big together") {
		t.Fatalf("the first: %d\n%s", r.code, r.err)
	}
	f.dumpRow = "2"
	r := l.run("", "kpc", dir)
	if list := momentsOf(t, l, dir); len(list) != 2 || r.code != 0 || strings.Contains(r.err, "is not complete") {
		t.Errorf("the second: %d backups; %d\n%s", len(list), r.code, r.err)
	}

	// another reason: at each session
	if os.Getuid() != 0 { // root reads a file without read rights
		os.RemoveAll(filepath.Join(dir, "big"))
		unreadable(t, filepath.Join(dir, "secret.md"))
		for _, row := range []string{"3", "4"} {
			f.dumpRow = row
			if r := l.run("", "kpc", dir); !strings.Contains(r.err, said) || !strings.Contains(r.err, "secret.md") {
				t.Errorf("a file that cannot be read, %s: %s", row, r.err)
			}
		}
	}

	// a project without a course
	own := newProject(t, l, "own")
	tooBig(t, l, own)
	if r := l.run("", "kpc", own); !strings.Contains(r.err, said) {
		t.Errorf("without a course, the first: %s", r.err)
	}
	if r := l.run("", "kpc", own); strings.Contains(r.err, "is not complete") {
		t.Errorf("without a course, the second: %s", r.err)
	}

	// the backup that marks it holds nothing: it is no moment to go back
	// to, in kp undo, kp status and kp projects remove (code review of 7o)
	p, _ := projects(t, l).Find(own, l.places.Home)
	marks, _ := backup.List(l.places.ProjectBackups(p.ID))
	if len(marks) != 1 || !marks[0].Empty() {
		t.Fatalf("the mark: %+v", marks)
	}
	if r := l.run("", "undo", own); r.out != "kingo-pod has saved no moment of own yet. It saves one before each session.\n" {
		t.Errorf("kp undo: %q", r.out)
	}
	if r := l.run("", "undo", own, "--to", filepath.Base(marks[0].Dir)); r.code != 1 || !strings.Contains(r.err, "kingo-pod has no saved moment") {
		t.Errorf("kp undo --to the mark: %d %s", r.code, r.err)
	}
	if r := l.run("", "undo", own, "--to", "now"); r.code != 1 || !strings.Contains(r.err, "your files are not in the backup: the files of the project are too big together") {
		t.Errorf("+ Save this moment: %d %s", r.code, r.err)
	}
	if list, _ := backup.List(l.places.ProjectBackups(p.ID)); len(list) != 1 {
		t.Errorf("an empty moment kept: %+v", list)
	}
	l.cwd = own
	if r := l.run("", "status"); strings.Contains(r.out, "Backup ") {
		t.Errorf("kp status: %s", r.out)
	}
	if r := l.run("", "projects", "remove", own, "--yes"); r.code != 0 || strings.Contains(r.out, "moments") {
		t.Errorf("kp projects remove: %d %s", r.code, r.out)
	}
}

// A backup's Podman runs alone, out of the reach of Ctrl-C in the agent's
// terminal; the Manager it came from stays as it is.
func TestBackupRunsAlone(t *testing.T) {
	m := &apps.Manager{Podman: apps.Podman{Path: "/opt/podman/bin/podman"}}
	if p := m.Alone().Podman.(apps.Podman); !p.Alone || p.Path != "/opt/podman/bin/podman" || m.Podman.(apps.Podman).Alone {
		t.Errorf("alone: %+v, the old: %+v", p, m.Podman)
	}
	f := &fakePodman{}
	if (&apps.Manager{Podman: f}).Alone().Podman != f {
		t.Error("a fake changed")
	}
}
