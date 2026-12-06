package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/packed"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

// readPacked opens the packed file at file.
func readPacked(t *testing.T, file string) *packed.Packed {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	p, err := packed.Read(strings.NewReader(string(data)), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Pack into one file, then load it into the project again, after changes:
// the files come back, the project's own version goes to kingo-saved/, the
// workflow comes back with its ID.
func TestPackAndLoad(t *testing.T) {
	l, dir, course, f := undoCourse(t)
	downloads := filepath.Join(l.places.Home, "Downloads")
	os.MkdirAll(downloads, 0o755)
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("ours"), 0o644)
	r := l.run("", "projects", "pack", dir)
	file := filepath.Join(downloads, "abp-fmba-2027-preview-2027-03-02-1140.zip")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod packed abp-fmba-2027-preview into ~/Downloads/"+filepath.Base(file)+". The file holds ") ||
		!strings.Contains(r.out, " and 1 workflow.\n  To load it into a project of the course "+course+", run: kp projects load ~/Downloads/"+filepath.Base(file)+"\n") {
		t.Fatalf("pack: %d %s %s", r.code, r.out, r.err)
	}
	p := readPacked(t, file)
	var names []string
	for _, e := range p.Files {
		names = append(names, e.Name)
	}
	if p.About.Course != course || p.About.Apps != "2.0.0" || !slices.Contains(names, "notes.md") || len(p.Items["n8n"]) != 1 || p.Items["n8n"][0].Name != "wf1" {
		t.Errorf("packed: %+v, files %v, items %v", p.About, names, p.Items)
	}
	if slices.ContainsFunc(names, func(n string) bool {
		return n == "AGENTS.md" || strings.HasPrefix(n, "course-material/") || strings.HasPrefix(n, "ai-briefing/from-kingo-pod/") || strings.HasPrefix(n, ".git/")
	}) {
		t.Errorf("kingo-pod's own files in it: %v", names)
	}

	// changed since: the packed file's version comes in
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("changed"), 0o644)
	f.inputs = nil
	r = l.run("", "projects", "load", file, dir)
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod loaded "+filepath.Base(file)+" into abp-fmba-2027-preview: 1 file and 1 workflow.\n  kingo-pod kept your own version of 1 file in kingo-saved/") ||
		!strings.Contains(r.out, "To go back to how it was before, run kp undo and pick the moment today 11:40 before a load.") {
		t.Fatalf("load: %d %s %s", r.code, r.out, r.err)
	}
	if read(t, filepath.Join(dir, "notes.md")) != "ours" {
		t.Error("notes.md did not come back")
	}
	saved, _ := filepath.Glob(filepath.Join(dir, "kingo-saved", "*", "notes.md"))
	if len(saved) != 1 || read(t, saved[0]) != "changed" {
		t.Errorf("the project's own version: %v", saved)
	}
	if !slices.ContainsFunc(f.inputs, func(in string) bool {
		return strings.Contains(in, "import:workflow") && strings.Contains(in, `"id":"wf1"`)
	}) {
		t.Errorf("the workflow did not go into n8n: %q", f.inputs)
	}
	list, _ := backup.List(l.places.Backups(course))
	if len(list) == 0 || list[0].Why != backup.Load {
		t.Errorf("no backup before the load: %+v", list)
	}

	// a key in a file: kingo packs nothing
	os.WriteFile(filepath.Join(dir, "secret.md"), []byte("OPENROUTER="+goodKey), 0o644)
	os.Remove(file)
	r = l.run("", "projects", "pack", dir)
	if r.code == 0 || !strings.Contains(r.err, "kingo-pod packed nothing, because the project holds a key that kingo-pod knows: secret.md holds your key \"course key\".") {
		t.Errorf("a key: %d %s %s", r.code, r.out, r.err)
	}
	if entries, _ := os.ReadDir(downloads); len(entries) != 0 {
		t.Errorf("a file was left: %v", entries)
	}

	// the same when Touch ID guards the key: found by its fingerprint,
	// without Touch ID (part 7d)
	e := &fakeenclave.Enclave{}
	l.enclave = e
	a, _ := l.app()
	if err := a.touchID(context.Background(), "on"); err != nil {
		t.Fatal(err)
	}
	r = l.run("", "projects", "pack", dir)
	if r.code == 0 || !strings.Contains(r.err, "secret.md holds your key \"course key\".") || e.Count() != 0 {
		t.Errorf("a key Touch ID guards: %d opens; %d %s %s", e.Count(), r.code, r.out, r.err)
	}
}

// A packed file goes only into a project of its course; a project without
// a course packs and loads its files, with a moment saved before (part
// 7o). When no moment can be saved, git's commit is the way back, in a
// folder with git of its own; else the load changes nothing (code review
// of 7o).
func TestLoadOtherCourse(t *testing.T) {
	l, dir, _, _ := undoCourse(t)
	os.MkdirAll(filepath.Join(l.places.Home, "Downloads"), 0o755)
	other := newProject(t, l, "other")
	// a file where a packed file holds a workflow
	os.MkdirAll(filepath.Join(other, "apps", "n8n"), 0o755)
	os.WriteFile(filepath.Join(other, "apps", "n8n", "mine.json"), []byte("{}"), 0o644)
	if r := l.run("", "projects", "pack", other); r.code == 0 || !strings.Contains(r.err, "the project has a file apps/n8n/mine.json, where a packed file holds a workflow or flow") {
		t.Errorf("apps/n8n: %d %s %s", r.code, r.out, r.err)
	}
	os.RemoveAll(filepath.Join(other, "apps"))
	os.WriteFile(filepath.Join(other, "plan.md"), []byte("the plan"), 0o644)
	if r := l.run("", "projects", "pack", other); r.code != 0 {
		t.Fatalf("pack: %s %s", r.out, r.err)
	}
	file := filepath.Join(l.places.Home, "Downloads", "other-2027-03-02-1140.zip")
	if r := l.run("", "projects", "load", file, dir); r.code == 0 || !strings.Contains(r.err, "comes from a project without a course, but abp-fmba-2027-preview is a project of the course abp-fmba-2027-preview") {
		t.Errorf("other course: %d %s %s", r.code, r.out, r.err)
	}
	os.WriteFile(filepath.Join(other, "plan.md"), []byte("changed"), 0o644)
	r := l.run("", "projects", "load", file, other)
	if r.code != 0 || read(t, filepath.Join(other, "plan.md")) != "the plan" || !strings.Contains(r.out, "To go back to how it was before, run kp undo and pick the moment today 11:40 before a load.") {
		t.Errorf("no course: %d %s %s", r.code, r.out, r.err)
	}
	const commit = "kingo-pod: before loading other-2027-03-02-1140.zip"
	if s := subjects(t, other); slices.Contains(s, commit) {
		t.Errorf("a commit beside the moment: %v", s)
	}

	// no moment can be saved (here: kingo-pod cannot write its backups;
	// so too with files over project.MaxCommit): git is the way back, once
	// it holds every file (code review of 7o)
	if os.Getuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	backups := filepath.Dir(momentsOf(t, l, other)[0].Dir)
	os.Chmod(backups, 0o500)
	t.Cleanup(func() { os.Chmod(backups, 0o700) })
	load := func(plan string) result {
		t.Helper()
		os.WriteFile(filepath.Join(other, "plan.md"), []byte(plan), 0o644)
		return l.run("", "projects", "load", file, other)
	}
	r = load("changed again")
	if r.code != 0 || read(t, filepath.Join(other, "plan.md")) != "the plan" ||
		!strings.Contains(r.err, "! kingo-pod could not save how your project is now: ") ||
		!strings.Contains(r.err, "It committed your files in git before the load instead.") ||
		!strings.Contains(r.out, "Your files as they were before are in git, in the commit before the load.") {
		t.Errorf("git's way back: %d %s %s", r.code, r.out, r.err)
	}
	if s := subjects(t, other); !slices.Contains(s, commit) {
		t.Errorf("no commit before the load: %v", s)
	}
	// nothing changed since git's last commit: that one is the way back
	if _, err := project.Save(other, "mine", time.Now()); err != nil {
		t.Fatal(err)
	}
	r = load("the plan")
	if r.code != 0 || !strings.Contains(r.err, "git holds your files as they are, in its last commit.") ||
		!strings.Contains(r.out, "Your files as they were before are in git, in its last commit.") || strings.Contains(r.err, "committed") {
		t.Errorf("nothing to commit: %d %s %s", r.code, r.out, r.err)
	}
	// a file that git leaves out: nothing changes
	big, _ := os.Create(filepath.Join(other, "big.bin"))
	big.Truncate(project.MaxFile + 1) // sparse
	big.Close()
	if r = load("with a big file"); r.code == 0 || read(t, filepath.Join(other, "plan.md")) != "with a big file" || !strings.Contains(r.err, "Nor does git hold big.bin") {
		t.Errorf("a file git leaves out: %d %s %s", r.code, r.out, r.err)
	}
	os.Remove(filepath.Join(other, "big.bin"))
	// a stop (here: the backup ran out of time): nothing changes
	os.Chmod(backups, 0o700)
	defer func(was time.Duration) { backupWait = was }(backupWait)
	backupWait = 0
	if r = load("stopped"); r.code == 0 || read(t, filepath.Join(other, "plan.md")) != "stopped" || strings.Contains(r.err, "git") {
		t.Errorf("a stop: %d %s %s", r.code, r.out, r.err)
	}
	backupWait = time.Minute
	os.Chmod(backups, 0o500)
	// without git of its own, nothing changes
	os.RemoveAll(filepath.Join(other, ".git"))
	if r = load("changed once more"); r.code == 0 || read(t, filepath.Join(other, "plan.md")) != "changed once more" || !strings.Contains(r.err, "kingo-pod changed nothing, because it could not save how it is now first: ") {
		t.Errorf("no way back: %d %s %s", r.code, r.out, r.err)
	}
}
