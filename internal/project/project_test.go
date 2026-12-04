package project

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

var now = time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)

func home(t *testing.T) string {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// newProject makes a folder and puts kingo's files in it.
func newProject(t *testing.T, dir string) (id, sum string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	id = NewID()
	res, err := Ensure(dir, id, "", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id, res.Sum
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestNewID(t *testing.T) {
	a, b := NewID(), NewID()
	if !ValidID(a) || !ValidID(b) || a == b {
		t.Errorf("%q %q", a, b)
	}
	for _, bad := range []string{"", "short", "ABCDEFGHIJ", "abcdefgh1j", "abcdefghijk"} {
		if ValidID(bad) {
			t.Errorf("%q counts as an ID", bad)
		}
	}
}

func TestListSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "share", "projects.toml")
	l, err := Load(path)
	if err != nil || len(l.Projects) != 0 {
		t.Fatalf("a missing file: %v %v", l, err)
	}
	l.Add(Project{Name: "practice", Dir: "/h/projects/practice", ID: "abcdefghij", Added: now, Keys: map[string]string{"openrouter": "course-key"}})
	l.Add(Project{Name: "thesis", Dir: "/h/thesis", ID: "bcdefghijk", Added: now})
	if err := l.Save(path); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	m, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := m.ByID("abcdefghij"); p == nil || p.Keys["openrouter"] != "course-key" || !p.Added.Equal(now) {
		t.Errorf("after load: %+v", m)
	}
	m.Remove("abcdefghij")
	if m.ByID("abcdefghij") != nil || len(m.Projects) != 1 {
		t.Errorf("after remove: %+v", m)
	}
}

func TestFind(t *testing.T) {
	h := home(t)
	a := filepath.Join(h, "projects", "practice")
	id, _ := newProject(t, a)
	l := &List{Projects: []Project{{Name: "practice", Dir: a, ID: id}}}

	if p, moved := l.Find(filepath.Join(a, "src"), h); p == nil || p.ID != id || moved {
		t.Errorf("a folder inside: %v %v", p, moved)
	}
	if p, _ := l.Find(filepath.Join(h, "projects"), h); p != nil {
		t.Errorf("the folder above: %v", p)
	}
	// a copy: the original still has the ID
	c := filepath.Join(h, "copy")
	os.MkdirAll(c, 0o755)
	os.WriteFile(filepath.Join(c, "AGENTS.md"), []byte(read(t, filepath.Join(a, "AGENTS.md"))), 0o644)
	if p, _ := l.Find(c, h); p != nil {
		t.Errorf("a copy counts as the project: %v", p)
	}
	// moved: the list follows
	b := filepath.Join(h, "work", "practice")
	os.MkdirAll(filepath.Dir(b), 0o755)
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	p, moved := l.Find(b, h)
	if p == nil || !moved || p.Dir != b || l.Projects[0].Dir != b {
		t.Errorf("moved: %v %v %+v", p, moved, l.Projects)
	}
}

func TestEnsure(t *testing.T) {
	h := home(t)
	dir := filepath.Join(h, "projects", "practice")
	id, sum := newProject(t, dir)
	for _, f := range folders {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || !fi.IsDir() {
			t.Errorf("no %s: %v", f, err)
		}
	}
	if ReadID(dir) != id {
		t.Errorf("ReadID %q, want %q", ReadID(dir), id)
	}
	agents := read(t, filepath.Join(dir, "AGENTS.md"))
	for _, want := range []string{Header(id) + "\n", "- @ai-memory/notes-for-next-session.md\n", "/write-notes-for-next-session", "- @ai-briefing/from-kingo-pod/look-at-pages.md\n"} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md lacks %q:\n%s", want, agents)
		}
	}
	if got := read(t, filepath.Join(dir, NotesFile)); got != "No notes yet.\n" {
		t.Errorf("notes %q", got)
	}
	if !strings.Contains(read(t, filepath.Join(dir, ".gitignore")), "ai-sessions/\n") {
		t.Error("no .gitignore block")
	}
	link := filepath.Join(dir, ".claude", "skills", "write-notes-for-next-session")
	if target, err := os.Readlink(link); err != nil || target != "../../ai-skills/from-kingo-pod/write-notes-for-next-session" {
		t.Errorf("skill link %q %v", target, err)
	}
	if !strings.Contains(read(t, filepath.Join(link, "SKILL.md")), "name: write-notes-for-next-session") {
		t.Error("the skill is not behind the link")
	}

	// the notes stay; a new briefing file shows up in AGENTS.md
	os.WriteFile(filepath.Join(dir, NotesFile), []byte("We stopped at step 3.\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "ai-briefing", "team", "rules.md"), []byte("Use English.\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "ai-briefing", "team", "my notes.md"), []byte("x\n"), 0o644)
	res, err := Ensure(dir, id, sum, now, nil)
	sum2, notes := res.Sum, res.Notes
	if err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}
	if read(t, filepath.Join(dir, NotesFile)) != "We stopped at step 3.\n" {
		t.Error("kingo-pod wrote over the notes")
	}
	agents = read(t, filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(agents, "- @ai-briefing/team/rules.md\n") || !strings.Contains(agents, "- `ai-briefing/team/my notes.md`\n") {
		t.Errorf("briefing files:\n%s", agents)
	}

	// the student changed AGENTS.md: their text moves to team/
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(Header(id)+"\nAlways answer in German.\n"), 0o644)
	res, err = Ensure(dir, id, sum2, now, nil)
	notes = res.Notes
	if err != nil || len(notes) != 1 {
		t.Fatalf("%v %v", notes, err)
	}
	kept := filepath.Join(dir, "ai-briefing", "team", "agents-md-2027-03-02-1140.md")
	if read(t, kept) != "Always answer in German.\n" || !strings.Contains(read(t, filepath.Join(dir, "AGENTS.md")), "@ai-briefing/team/agents-md-2027-03-02-1140.md") {
		t.Errorf("the student's text: %q", read(t, kept))
	}
}

func TestEnsureKeepsAForeignAgentsMD(t *testing.T) {
	dir := filepath.Join(home(t), "thesis")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Our rules\n"), 0o644)
	res, err := Ensure(dir, NewID(), "", now, nil)
	notes := res.Notes
	if err != nil || len(notes) != 1 {
		t.Fatalf("%v %v", notes, err)
	}
	if read(t, filepath.Join(dir, "ai-briefing", "team", "agents-md-2027-03-02-1140.md")) != "# Our rules\n" {
		t.Error("the team's AGENTS.md is lost")
	}
}

func TestWithBlock(t *testing.T) {
	ours := startMark + "\n" + gitignoreBody(nil) + endMark + "\n"
	for _, c := range []struct{ old, want string }{
		{"", ours},
		{"data/", "data/\n\n" + ours},
		{"data/\n", "data/\n\n" + ours},
		{"a\n# kingo-pod: start\nold\n# kingo-pod: end\nb\n", "a\n" + ours + "b\n"},
	} {
		got, err := withBlock(c.old, nil)
		if err != nil || got != c.want {
			t.Errorf("%q:\n%q\nwant\n%q (%v)", c.old, got, c.want, err)
		}
	}
	for _, bad := range []string{"# kingo-pod: start\nx\n", "x\n# kingo-pod: end\n", "# kingo-pod: end\n# kingo-pod: start\n", "# kingo-pod: start\n# kingo-pod: start\n# kingo-pod: end\n"} {
		if _, err := withBlock(bad, nil); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestLinkSkills(t *testing.T) {
	dir := filepath.Join(home(t), "p")
	id, sum := newProject(t, dir)
	skill := func(sub, name string) {
		os.MkdirAll(filepath.Join(dir, "ai-skills", sub, name), 0o755)
		os.WriteFile(filepath.Join(dir, "ai-skills", sub, name, "SKILL.md"), []byte("---\nname: "+name+"\n---\n"), 0o644)
	}
	skill("team", "write-notes-for-next-session") // the team's own version wins
	skill("team", "review")
	own := filepath.Join(dir, ".claude", "skills", "mine")
	os.MkdirAll(own, 0o755)
	os.Symlink("../../ai-skills/team/gone", filepath.Join(dir, ".claude", "skills", "gone"))
	if _, err := Ensure(dir, id, sum, now, nil); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{}
	entries, _ := os.ReadDir(filepath.Join(dir, ".claude", "skills"))
	for _, e := range entries {
		target, _ := os.Readlink(filepath.Join(dir, ".claude", "skills", e.Name()))
		links[e.Name()] = target
	}
	want := map[string]string{
		"write-notes-for-next-session": "../../ai-skills/team/write-notes-for-next-session",
		"review":                       "../../ai-skills/team/review",
		"mine":                         "",
	}
	if len(links) != len(want) {
		t.Errorf("links %v", links)
	}
	for k, v := range want {
		if links[k] != v {
			t.Errorf("%s → %q, want %q", k, links[k], v)
		}
	}
}

// files is what the last commit holds.
func files(t *testing.T, dir string) []string {
	t.Helper()
	repo, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatal(err)
	}
	c, err := repo.CommitObject(head.Hash())
	if err != nil {
		t.Fatal(err)
	}
	tree, _ := c.Tree()
	var out []string
	tree.Files().ForEach(func(f *object.File) error { out = append(out, f.Name); return nil })
	return out
}

func TestSave(t *testing.T) {
	h := home(t)
	t.Setenv("HOME", h) // no git config of the laptop running the test
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	dir := filepath.Join(h, "projects", "practice")
	newProject(t, dir)
	os.WriteFile(filepath.Join(dir, "report.md"), []byte("# Report\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=secret\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "ai-sessions", "claude", "s.jsonl"), []byte("{}\n"), 0o600)
	big, _ := os.Create(filepath.Join(dir, "video.mp4"))
	big.Truncate(MaxFile + 1) // sparse: no disk used
	big.Close()

	if s, err := Save(dir, MsgNew, now); err != nil || s.Why != "this folder has no git" {
		t.Fatalf("without git: %+v %v", s, err)
	}
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	s, err := Save(dir, MsgNew, now)
	if err != nil || s.Hash == "" || !slices.Equal(s.LeftOut, []string{"video.mp4"}) {
		t.Fatalf("%+v %v", s, err)
	}
	got := files(t, dir)
	for _, f := range []string{".gitignore", "report.md"} {
		if !slices.Contains(got, f) {
			t.Errorf("not committed: %s (%v)", f, got)
		}
	}
	for _, f := range got {
		if f == "AGENTS.md" || f == ".env" || f == "video.mp4" || strings.HasPrefix(f, "ai-sessions/") || strings.HasPrefix(f, "ai-memory/") ||
			strings.HasPrefix(f, ".claude/") || strings.HasPrefix(f, "ai-skills/from-kingo-pod/") {
			t.Errorf("committed: %s", f)
		}
	}
	repo, _ := git.PlainOpen(dir)
	head, _ := repo.Head()
	c, _ := repo.CommitObject(head.Hash())
	if c.Message != MsgNew || c.Author.Name != "kingo-pod" {
		t.Errorf("commit %q by %q", c.Message, c.Author.Name)
	}

	// nothing changed: no commit
	if s, err := Save(dir, MsgBefore, now); err != nil || s.Hash != "" || s.Why != "" {
		t.Errorf("nothing changed: %+v %v", s, err)
	}
	// a change, and a deleted file
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x\n"), 0o644)
	os.Remove(filepath.Join(dir, "report.md"))
	if s, err := Save(dir, MsgAfter, now); err != nil || s.Hash == "" {
		t.Fatalf("after: %+v %v", s, err)
	}
	if got := files(t, dir); slices.Contains(got, "report.md") || !slices.Contains(got, "notes.txt") {
		t.Errorf("after: %v", got)
	}

	// in the middle of a merge: no commit
	os.WriteFile(filepath.Join(dir, ".git", "MERGE_HEAD"), []byte("0000\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "more.txt"), []byte("x\n"), 0o644)
	if s, err := Save(dir, MsgAfter, now); err != nil || s.Hash != "" || !strings.Contains(s.Why, "merge") {
		t.Errorf("merge: %+v %v", s, err)
	}
}

func TestSaveTooMuch(t *testing.T) {
	h := home(t)
	t.Setenv("HOME", h)
	dir := filepath.Join(h, "videos")
	os.MkdirAll(dir, 0o755)
	Init(dir)
	for i := range 11 {
		f, _ := os.Create(filepath.Join(dir, "part"+string(rune('a'+i))+".bin"))
		f.Truncate(MaxFile - 1)
		f.Close()
	}
	s, err := Save(dir, MsgNew, now)
	if err != nil || s.Hash != "" || !strings.Contains(s.Why, "MB together") {
		t.Errorf("%+v %v", s, err)
	}
}

func TestGitAbove(t *testing.T) {
	h := home(t)
	repo := filepath.Join(h, "GitHub", "thesis")
	os.MkdirAll(filepath.Join(repo, "practice"), 0o755)
	Init(repo)
	if got := GitAbove(filepath.Join(repo, "practice"), h); got != repo {
		t.Errorf("%q", got)
	}
	if got := GitAbove(repo, h); got != "" {
		t.Errorf("the repository itself: %q", got)
	}
}

// secretOutside is a keys file outside the project, in a folder of its own.
func secretOutside(t *testing.T) (dir, file string) {
	t.Helper()
	dir = home(t)
	file = filepath.Join(dir, "keys.toml")
	os.WriteFile(file, []byte("KEY-SECRET-0042\n"), 0o600)
	return dir, file
}

// noSecretIn fails when a file in dir holds the secret; links it does not
// follow, and git's objects it unpacks.
func noSecretIn(t *testing.T, dir string) {
	t.Helper()
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.Contains(read(t, path), "KEY-SECRET") {
			t.Errorf("the secret is in %s", path)
		}
		return nil
	})
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return
	}
	blobs, _ := repo.BlobObjects()
	blobs.ForEach(func(b *object.Blob) error {
		r, _ := b.Reader()
		data, _ := io.ReadAll(r)
		if strings.Contains(string(data), "KEY-SECRET") {
			t.Errorf("the secret is in git, blob %s", b.Hash)
		}
		return nil
	})
}

// An agent puts links where kingo writes; at the next start kingo reads
// nothing through them and writes nothing outside the project.
func TestEnsureReplacesLinks(t *testing.T) {
	out, secret := secretOutside(t)
	dir := filepath.Join(home(t), "p")
	id, sum := newProject(t, dir)
	link := func(target, name string) {
		t.Helper()
		os.RemoveAll(filepath.Join(dir, name))
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	link(secret, "AGENTS.md")
	link(secret, ".gitignore")
	link(out, "ai-briefing")
	link(out, ".claude")
	link(out, filepath.Join("ai-sessions", "claude"))
	link(out, filepath.Join("ai-skills", "from-kingo-pod", "write-notes-for-next-session"))

	res, err := Ensure(dir, id, sum, now, nil)
	notes := res.Notes
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"AGENTS.md was a link", ".gitignore was a link", "ai-briefing was a link", ".claude was a link",
		"ai-sessions/claude was a link", "write-notes-for-next-session was a link"} {
		if !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, want) }) {
			t.Errorf("no note %q: %q", want, notes)
		}
	}
	if left, _ := os.ReadDir(out); len(left) != 1 {
		t.Errorf("kingo-pod wrote outside the project: %v", left)
	}
	if read(t, secret) != "KEY-SECRET-0042\n" {
		t.Error("kingo-pod changed the file a link pointed to")
	}
	if ReadID(dir) != id || !strings.Contains(read(t, filepath.Join(dir, ".gitignore")), startMark) {
		t.Error("no AGENTS.md or .gitignore of kingo-pod's")
	}
	for _, f := range append(folders, ".claude/skills") {
		if fi, err := os.Lstat(filepath.Join(dir, f)); err != nil || !fi.IsDir() {
			t.Errorf("%s: %v", f, err)
		}
	}
	noSecretIn(t, dir)

	// a skill or a briefing file that leads out: not listed, not linked
	os.Symlink(out, filepath.Join(dir, "ai-skills", "team", "evil"))
	os.WriteFile(filepath.Join(out, "SKILL.md"), []byte("---\nname: evil\n---\n"), 0o644)
	if _, err := Ensure(dir, id, "", now, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".claude", "skills", "evil")); err == nil {
		t.Error("kingo-pod linked a skill from outside the project")
	}
}

// AGENTS.md as a link to another project's: no ID.
func TestReadIDNotThroughALink(t *testing.T) {
	h := home(t)
	a := filepath.Join(h, "a")
	newProject(t, a)
	b := filepath.Join(h, "b")
	os.MkdirAll(b, 0o755)
	os.Symlink(filepath.Join(a, "AGENTS.md"), filepath.Join(b, "AGENTS.md"))
	if id := ReadID(b); id != "" {
		t.Errorf("ID %q through a link", id)
	}
}

// What an agent can write in .git and in the project does not lead kingo's
// commit out of it.
func TestSaveStaysInTheProject(t *testing.T) {
	h := home(t)
	t.Setenv("HOME", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	out, secret := secretOutside(t)
	dir := filepath.Join(h, "p")
	newProject(t, dir)
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "notes"), 0o755)
	os.WriteFile(filepath.Join(dir, "notes", "a.md"), []byte("a\n"), 0o644)
	if s, err := Save(dir, MsgNew, now); err != nil || s.Hash == "" {
		t.Fatalf("%+v %v", s, err)
	}

	// a folder git knows becomes a link: as with git, its files count as
	// deleted, and the link is in the commit
	os.RemoveAll(filepath.Join(dir, "notes"))
	os.Symlink(out, filepath.Join(dir, "notes"))
	// commondir: go-git's PlainOpen took objects and refs from there
	os.WriteFile(filepath.Join(dir, ".git", "commondir"), []byte(out+"\n"), 0o644)
	// a .gitignore that leads out: read as none, kingo's lines still hold
	os.Remove(filepath.Join(dir, ".gitignore"))
	os.Symlink(secret, filepath.Join(dir, ".gitignore"))
	os.Symlink(out, filepath.Join(dir, "data"))
	os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=x\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "report.md"), []byte("# Report\n"), 0o644)
	s, err := Save(dir, MsgAfter, now)
	if err != nil || s.Hash == "" {
		t.Fatalf("%+v %v", s, err)
	}
	got := files(t, dir)
	if !slices.Contains(got, "report.md") || !slices.Contains(got, "notes") || slices.Contains(got, "notes/a.md") ||
		slices.Contains(got, ".env") || slices.Contains(got, "AGENTS.md") {
		t.Errorf("committed: %v", got)
	}
	if left, _ := os.ReadDir(out); len(left) != 1 {
		t.Errorf("kingo-pod wrote outside the project: %v", left)
	}
	noSecretIn(t, dir)

	// .git as a file that names a folder elsewhere: no commit
	other := filepath.Join(h, "other")
	Init(other)
	os.RemoveAll(filepath.Join(dir, ".git"))
	os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(other, ".git")+"\n"), 0o644)
	if s, err := Save(dir, MsgAfter, now); err != nil || s.Hash != "" || !strings.Contains(s.Why, ".git is a file or a link") {
		t.Errorf(".git file: %+v %v", s, err)
	}
	if _, err := os.Stat(filepath.Join(other, ".git", "index")); err == nil {
		t.Error("kingo-pod wrote into the repository the .git file names")
	}
}

// A path through a link that leads out is not there, for go-git.
func TestRootFSOutside(t *testing.T) {
	out, _ := secretOutside(t)
	dir := home(t)
	os.Symlink(filepath.Join(out, "keys.toml"), filepath.Join(dir, "link"))
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f := &rootFS{r: r, path: dir}
	if _, err := f.Open("link"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("open: %v", err)
	}
	if _, err := f.Open("/../link"); !os.IsNotExist(err) { // go-git asks so
		t.Errorf("open: %v", err)
	}
	if fi, err := f.Lstat("link"); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("lstat: %v %v", fi, err)
	}
	tmp, err := f.TempFile("objects", "tmp_obj_")
	if err != nil || !strings.HasPrefix(tmp.Name(), filepath.Join("objects", "tmp_obj_")) {
		t.Fatalf("%v %v", tmp, err)
	}
	tmp.Close()
	if err := f.Rename(tmp.Name(), filepath.Join("objects", "ab", "cd")); err != nil {
		t.Error(err)
	}
}

// What kingo writes into from-kingo/ a course cannot bring: course.Reserved
// names each of kingo's own files there.
func TestCourseReservesKingosFiles(t *testing.T) {
	dir := filepath.Join(home(t), "practice")
	os.MkdirAll(dir, 0o755)
	if _, err := Ensure(dir, "id1", "", now, nil); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, folder := range []string{"ai-briefing", "ai-skills"} {
		entries, err := os.ReadDir(filepath.Join(dir, folder, "from-kingo-pod"))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			n++
			if name := folder + "/" + e.Name(); !slices.Contains(course.Reserved, name) {
				t.Errorf("kingo-pod writes %s/from-kingo-pod/%s, but course.Reserved lacks %s", folder, e.Name(), name)
			}
		}
	}
	if n != len(course.Reserved) {
		t.Errorf("kingo-pod writes %d files into from-kingo-pod/, course.Reserved names %d", n, len(course.Reserved))
	}
}
