package backup

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var seoul = time.FixedZone("KST", 9*3600)

func TestKeep(t *testing.T) {
	now := time.Date(2027, 3, 20, 12, 0, 0, 0, seoul)
	var list []About
	at := func(daysAgo, hour int, why string) About {
		b := About{When: now.AddDate(0, 0, -daysAgo).Add(time.Duration(hour-12) * time.Hour), Why: why}
		b.Dir = b.When.Format("01-02 15h") + " " + why
		return b
	}
	// three sessions a day for 20 days, newest first
	for d := 0; d < 20; d++ {
		for _, h := range []int{11, 9, 8} {
			list = append(list, at(d, h, Session))
		}
	}
	list = append(list, at(30, 10, Saved), at(15, 10, Undo), at(2, 10, Undo))
	slices.SortFunc(list, func(a, b About) int { return b.When.Compare(a.When) })

	drop, _ := Keep(list, now)
	kept := slices.DeleteFunc(slices.Clone(list), func(b About) bool { return slices.ContainsFunc(drop, func(d About) bool { return d.Dir == b.Dir }) })
	var names []string
	for _, b := range kept {
		names = append(names, b.Dir)
	}
	want := []string{
		// the newest 10 sessions, and the undo from 2 days ago
		"03-20 11h session", "03-20 09h session", "03-20 08h session",
		"03-19 11h session", "03-19 09h session", "03-19 08h session",
		"03-18 11h session", "03-18 10h undo", "03-18 09h session", "03-18 08h session",
		"03-17 11h session",
		// then the newest of each day, until 14 days ago
		"03-16 11h session", "03-15 11h session", "03-14 11h session", "03-13 11h session",
		"03-12 11h session", "03-11 11h session", "03-10 11h session", "03-09 11h session",
		"03-08 11h session", "03-07 11h session",
		// the student's own stays; the undo 15 days ago does not
		"02-18 10h saved",
	}
	if !slices.Equal(names, want) {
		t.Errorf("kept:\n%s\nwant:\n%s", strings.Join(names, "\n"), strings.Join(want, "\n"))
	}

	// executions stay in the newest 3 that have them
	var withEx []About
	for i := range 5 {
		b := at(i, 11, Session)
		b.Executions = i != 1
		withEx = append(withEx, b)
	}
	_, dropEx := Keep(withEx, now)
	if len(dropEx) != 1 || dropEx[0].Dir != withEx[4].Dir {
		t.Errorf("executions dropped from %v", dropEx)
	}
}

// making makes a backup in dir with the parts given, at when.
func making(t *testing.T, dir string, why string, when time.Time, parts map[string]string) (About, bool) {
	t.Helper()
	m, err := Begin(dir, About{When: when, Why: why, Course: "abp"})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range parts {
		if err := m.Part(name, Plain(), func(w io.Writer) error { _, err := io.WriteString(w, body); return err }); err != nil {
			t.Fatal(err)
		}
	}
	b, kept, err := m.Finish(when)
	if err != nil {
		t.Fatal(err)
	}
	return b, kept
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

func TestMaking(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "abp")
	when := time.Date(2027, 3, 20, 10, 15, 30, 0, time.UTC)
	first, kept := making(t, dir, Session, when, map[string]string{
		Files: "files", Database("n8n"): "n8n 1", "n8n/w1.json": "{}",
	})
	if !kept || filepath.Base(first.Dir) != when.Local().Format("2006-01-02-150405")+"-session" {
		t.Fatalf("first: %v %+v", kept, first)
	}
	got, err := os.ReadFile(filepath.Join(first.Dir, "n8n", "w1.json"))
	if err != nil || string(got) != "{}" {
		t.Fatalf("w1.json: %q %v", got, err)
	}
	// gzipped by name
	if data, _ := os.ReadFile(filepath.Join(first.Dir, "postgres", "n8n.sql.gz")); len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		t.Errorf("not gzipped: %q", data)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("backups folder: %v %v", fi.Mode(), err)
	}

	// the same state again: not kept; a workflow file alone does not count
	again, kept := making(t, dir, Session, when.Add(time.Hour), map[string]string{
		Files: "files", Database("n8n"): "n8n 1", "n8n/w1.json": `{"other": 1}`,
	})
	if kept || again.Dir != first.Dir {
		t.Errorf("the same state kept: %+v", again)
	}
	// but the student's own is kept, and its parts are links to the newest's
	saved, kept := making(t, dir, Saved, when.Add(2*time.Hour), map[string]string{
		Files: "files", Database("n8n"): "n8n 1",
	})
	if !kept {
		t.Fatal("a save the same as the newest was not kept")
	}
	if inode(t, filepath.Join(saved.Dir, Files)) != inode(t, filepath.Join(first.Dir, Files)) {
		t.Error("an unchanged part is not a link")
	}
	// another database: kept, the files still a link
	other, kept := making(t, dir, Session, when.Add(3*time.Hour), map[string]string{
		Files: "files", Database("n8n"): "n8n 2",
	})
	if !kept || inode(t, filepath.Join(other.Dir, Files)) != inode(t, filepath.Join(first.Dir, Files)) ||
		inode(t, filepath.Join(other.Dir, Database("n8n"))) == inode(t, filepath.Join(first.Dir, Database("n8n"))) {
		t.Errorf("another state: %v", kept)
	}
	// n8n's executions do not count either
	withEx, _ := making(t, dir, Saved, when.Add(4*time.Hour), map[string]string{
		Files: "files", Database("n8n"): "n8n 2", Executions: "runs",
	})
	if b, kept := making(t, dir, Session, when.Add(5*time.Hour), map[string]string{
		Files: "files", Database("n8n"): "n8n 2",
	}); kept || b.Dir != withEx.Dir {
		t.Errorf("the executions made it another state: %v", kept)
	}
	// two in the same second get two names
	twin, kept := making(t, dir, Session, other.When, map[string]string{Files: "files 2"})
	if !kept || twin.Dir == other.Dir || !strings.HasSuffix(twin.Dir, "-session-2") {
		t.Errorf("twin: %s", twin.Dir)
	}
	list, err := List(dir)
	if err != nil || len(list) != 5 || list[0].Dir != withEx.Dir || list[1].Dir != twin.Dir || list[4].Dir != first.Dir {
		t.Errorf("list: %+v %v", list, err)
	}
}

// A part the newest backup lists but lacks (deleted by hand) is written
// anew, not lost; one before an undo stays its own though nothing changed
// (code review of step 4).
func TestPartWithoutTheNewest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "abp")
	when := time.Date(2027, 3, 20, 10, 0, 0, 0, time.UTC)
	first, _ := making(t, dir, Session, when, map[string]string{Files: "files", "n8n/w1.json": "{}"})
	os.Remove(filepath.Join(first.Dir, Files))
	os.Remove(filepath.Join(first.Dir, "n8n", "w1.json"))
	m, err := Begin(dir, About{When: when.Add(time.Hour), Why: Saved, Course: "abp"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Part(Files, Plain(), func(w io.Writer) error { _, err := io.WriteString(w, "files"); return err }); err != nil {
		t.Fatal(err)
	}
	if err := m.PartSummed("n8n/w1.json", SumOf([]byte("{}")), func(w io.Writer) error { _, err := io.WriteString(w, "{}"); return err }); err != nil {
		t.Fatal(err)
	}
	b, _, err := m.Finish(when.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{Files, "n8n/w1.json"} {
		if fi, err := os.Stat(filepath.Join(b.Dir, name)); err != nil || fi.Size() == 0 || b.Parts[name] == "" {
			t.Errorf("%s: %v %v", name, err, b.Parts)
		}
	}
	undo, kept := making(t, dir, Undo, when.Add(2*time.Hour), map[string]string{Files: "files", "n8n/w1.json": "{}"})
	if !kept || undo.Dir == b.Dir || undo.Why != Undo {
		t.Errorf("before an undo: %v %+v", kept, undo)
	}
}

// Ctrl-C leaves no half backup: what Abort, or a stopped kingo, left is
// not listed, and the next backup clears it (Skizze: "Ctrl-C hinterlässt
// keine halbe").
func TestNoHalfBackup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "abp")
	when := time.Date(2027, 3, 20, 10, 0, 0, 0, time.UTC)
	m, err := Begin(dir, About{When: when, Why: Session})
	if err != nil {
		t.Fatal(err)
	}
	m.Part(Files, Plain(), func(w io.Writer) error { _, err := io.WriteString(w, "half"); return err })
	m.Abort()
	// a kingo that was stopped (kill -9): its folder stays
	stale := filepath.Join(dir, ".making-123")
	if err := os.MkdirAll(filepath.Join(stale, "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	if list, _ := List(dir); len(list) != 0 {
		t.Fatalf("listed: %+v", list)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 { // .lock and the stale one
		t.Errorf("left: %v", entries)
	}
	making(t, dir, Session, when, map[string]string{Files: "whole"})
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the stale one stayed: %v", err)
	}
	// a part that fails leaves no file
	m, _ = Begin(dir, About{When: when, Why: Session})
	defer m.Abort()
	if err := m.Part(Database("n8n"), Plain(), func(w io.Writer) error {
		io.WriteString(w, "half")
		return io.ErrUnexpectedEOF
	}); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(filepath.Join(m.tmp, "postgres", "n8n.sql.gz")); !os.IsNotExist(err) {
		t.Errorf("a failed part stayed: %v", err)
	}
}

func TestPrune(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "abp")
	now := time.Date(2027, 3, 20, 10, 0, 0, 0, time.UTC)
	var first About
	for i := range 12 {
		b, _ := making(t, dir, Session, now.Add(-time.Duration(12-i)*time.Minute), map[string]string{Files: string(rune('a' + i))})
		if i == 0 {
			first = b
		}
	}
	// 11 in one day: the newest 10 stay, and the newest of the day is one of them
	if list, _ := List(dir); len(list) != 10 {
		t.Errorf("%d kept", len(list))
	}
	if _, err := os.Stat(first.Dir); !os.IsNotExist(err) {
		t.Errorf("the oldest stayed: %v", err)
	}
	// executions go from all but the newest 3 that have them
	for i := range 4 {
		m, _ := Begin(dir, About{When: now.Add(time.Duration(i) * time.Minute), Why: Saved})
		m.Part(Files, Plain(), func(w io.Writer) error { _, err := io.WriteString(w, "x"); return err })
		m.Part(Executions, Plain(), func(w io.Writer) error { _, err := io.WriteString(w, "runs"); return err })
		if _, _, err := m.Finish(now); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := List(dir)
	n := 0
	for _, b := range list {
		_, err := os.Stat(filepath.Join(b.Dir, Executions))
		if b.Executions != (err == nil) || b.Executions != (b.Parts[Executions] != "") {
			t.Errorf("%s: executions %v, file %v", b.Dir, b.Executions, err)
		}
		if b.Executions {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d with executions", n)
	}

	// a backup kingo undo reads stays, with its executions: the third with
	// executions, when a fourth comes, and one before an undo, too old
	third := list[2]
	m, _ := Begin(dir, About{When: now.Add(time.Hour), Why: Saved})
	m.Part(Executions, Plain(), func(w io.Writer) error { _, err := io.WriteString(w, "more runs"); return err })
	if _, _, err := m.Finish(now, third.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(third.Dir, Executions)); err != nil {
		t.Errorf("the spared lost its executions: %v", err)
	}
	undo, _ := making(t, dir, Undo, now.Add(-20*24*time.Hour), map[string]string{Files: "u"})
	if err := Prune(dir, now, undo.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(undo.Dir); err != nil {
		t.Errorf("the spared went: %v", err)
	}
	Prune(dir, now)
	if _, err := os.Stat(undo.Dir); !os.IsNotExist(err) {
		t.Errorf("not spared, it stayed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(third.Dir, Executions)); !os.IsNotExist(err) {
		t.Errorf("not spared, its executions stayed: %v", err)
	}
}

func TestSQL(t *testing.T) {
	sum := func(dump string, chunk int, noisy ...string) string {
		s := SQL(noisy...)
		for len(dump) > 0 { // in pieces, as pg_dump's pipe gives them
			n := min(chunk, len(dump))
			s.Write([]byte(dump[:n]))
			dump = dump[n:]
		}
		return s.Sum()
	}
	dump := `--
\restrict abc123
SET statement_timeout = 0;
COPY public.workflow_entity (id, name) FROM stdin;
w1	Triage
w2	Reply
\.

COPY public."user" (id, "lastActiveAt") FROM stdin;
u1	2027-03-20
\.

COPY public.flow (name, updated_at, data, id, user_id) FROM stdin;
Basic Prompting	2027-03-20 10:00:00+09	{"nodes": []}	f1	\N
Triage	2027-03-20 10:00:00+09	{"nodes": []}	f2	u1
\.

COPY public.execution_entity (id) FROM stdin;
\.

COPY public.setting (key, value) FROM stdin;
startup-time-millis	1200
settings-last-updated	2027-03-20
theme	dark
\.

SELECT pg_catalog.setval('public.execution_entity_id_seq', 41, true);
SELECT pg_catalog.setval('public.user_id_seq', 3, true);
\unrestrict abc123
`
	noisy := []string{"user", "execution*", "flow.updated_at", `flow.user_id=\N`, "setting.key=startup-time-millis", "setting.key=settings-last-updated"}
	base := sum(dump, 1<<20, noisy...)
	for _, c := range []struct {
		name, dump string
		same       bool
	}{
		{"another restrict key", strings.ReplaceAll(dump, "abc123", "zzz999"), true},
		{"rows in another order", strings.Replace(dump, "w1\tTriage\nw2\tReply", "w2\tReply\nw1\tTriage", 1), true},
		{"a noisy table", strings.Replace(dump, "u1\t2027-03-20", "u1\t2027-03-21", 1), true},
		{"a noisy sequence", strings.Replace(dump, "', 41, true", "', 57, true", 1), true},
		{"the sequence of a noisy table", strings.Replace(dump, "user_id_seq', 3,", "user_id_seq', 4,", 1), true},
		{"a row changed", strings.Replace(dump, "Reply", "Answer", 1), false},
		{"a row more", strings.Replace(dump, "w2\tReply\n", "w2\tReply\nw3\tNew\n", 1), false},
		{"a row moved between tables", strings.Replace(strings.Replace(dump, "w2\tReply\n", "", 1), "u1\t2027-03-20\n", "u1\t2027-03-20\nw2\tReply\n", 1), false},
		{"another statement", strings.Replace(dump, "= 0", "= 1", 1), false},
		{"a noisy column", strings.Replace(dump, "10:00:00+09\t{\"nodes\": []}\tf2", "10:05:00+09\t{\"nodes\": []}\tf2", 1), true},
		{"another column of its row", strings.Replace(dump, "{\"nodes\": []}\tf2", "{\"nodes\": [1]}\tf2", 1), false},
		{"a row with a noisy value, made anew", strings.Replace(dump, "[]}\tf1\t", "[2]}\tf9\t", 1), true},
		{"a row with a noisy value goes", strings.Replace(dump, "Basic Prompting\t2027-03-20 10:00:00+09\t{\"nodes\": []}\tf1\t\\N\n", "", 1), true},
		// two noisy values of one column (Metabase's settings, part 7b)
		{"the first of two noisy values", strings.Replace(dump, "millis\t1200", "millis\t1500", 1), true},
		{"the second of two noisy values", strings.Replace(dump, "updated\t2027-03-20", "updated\t2027-03-21", 1), true},
		{"a row of the same column without a noisy value", strings.Replace(dump, "theme\tdark", "theme\tlight", 1), false},
	} {
		got := sum(c.dump, 7, noisy...)
		if (got == base) != c.same {
			t.Errorf("%s: same %v, want %v", c.name, got == base, c.same)
		}
	}
	if sum(dump, 3, noisy...) != base {
		t.Error("the sum depends on how the bytes come")
	}
	// without noisy, the noisy rows count
	if sum(dump, 64) == sum(strings.Replace(dump, "u1\t2027-03-20", "u1\t2027-03-21", 1), 64) {
		t.Error("user counted without noisy")
	}
	// the lines it counts, as it counts them: no noisy rows or sequences,
	// noisy columns blank
	var lines []string
	for _, l := range Counted([]byte(dump), noisy...) {
		lines = append(lines, l[0]+" | "+l[1])
	}
	for _, want := range []string{"public.workflow_entity | w2\tReply", "public.flow | Triage\t\t{\"nodes\": []}\tf2\tu1",
		"public.setting | theme\tdark", " | COPY public.setting (key, value) FROM stdin;"} {
		if !slices.Contains(lines, want) {
			t.Errorf("no %q in %q", want, lines)
		}
	}
	for _, l := range lines {
		if strings.Contains(l, "u1\t2027") || strings.Contains(l, "Basic Prompting") || strings.Contains(l, "startup") || strings.Contains(l, "user_id_seq") || strings.Contains(l, "restrict") {
			t.Errorf("counted: %q", l)
		}
	}
}

func TestItem(t *testing.T) {
	if got := Item("n8n", "wf1"); got != "n8n/wf1.json" {
		t.Errorf("Item: %s", got)
	}
	for name, want := range map[string]string{"n8n/wf1.json": "n8n wf1", "langflow/f-1.json": "langflow f-1",
		Database("n8n"): "", Files: "", "n8n/.json": "", "x.json": ""} {
		app, id, ok := ItemOf(name)
		if got := app + " " + id; ok && got != want || !ok && want != "" {
			t.Errorf("ItemOf(%s): %q %v, want %q", name, got, ok, want)
		}
	}
	if (About{Parts: map[string]string{Files: "a", "n8n/wf1.json": "b"}}).HasData() ||
		!(About{Parts: map[string]string{Database("classroom"): "c"}}).HasData() {
		t.Error("HasData")
	}
}

// The list of an app's snapshots goes back to the names it was made of,
// also with a slash or a space in one, each as a file of the backup.
func TestSnapshotList(t *testing.T) {
	dir := t.TempDir()
	names := []string{"a b/c ü", "notes"}
	os.MkdirAll(filepath.Join(dir, "snapshots"), 0o700)
	os.WriteFile(filepath.Join(dir, filepath.FromSlash(Snapshots("qdrant"))), SnapshotList(names), 0o600)
	files, err := About{Dir: dir}.SnapshotFiles("qdrant")
	if err != nil || len(files) != 2 || files["a b/c ü"] != filepath.Join(dir, filepath.FromSlash(Snapshot("qdrant", "a b/c ü"))) {
		t.Errorf("%v %v", files, err)
	}
	// two names apart only in case: two files, also on macOS
	if a, b := Snapshot("qdrant", "Notes"), Snapshot("qdrant", "notes"); strings.EqualFold(a, b) || strings.ContainsAny(a[len("snapshots/qdrant/"):], "/ ") {
		t.Errorf("%s %s", a, b)
	}
	// none: an empty Qdrant
	os.WriteFile(filepath.Join(dir, filepath.FromSlash(Snapshots("qdrant"))), SnapshotList(nil), 0o600)
	if files, err := (About{Dir: dir}).SnapshotFiles("qdrant"); err != nil || len(files) != 0 {
		t.Errorf("empty: %v %v", files, err)
	}
}

// Begin needs a folder: "" would put the backup where kp runs (code review
// of 7o).
func TestBeginWithoutAFolder(t *testing.T) {
	if _, err := Begin("", About{}); err == nil {
		t.Error("a backup without a folder")
	}
}

// Move puts the backups of a project without a course among those of its
// course, one whose name the course has under a free one; the folder stays,
// with its lock, which a waiting Begin may hold (code review of 7o).
func TestMove(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "projects", "abcdefgh23"), filepath.Join(root, "abp")
	when := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	first, _ := making(t, from, Session, when, map[string]string{Files: "first"})
	second, _ := making(t, from, Saved, when.Add(time.Minute), map[string]string{Files: "second"})
	taken := filepath.Base(first.Dir)
	os.MkdirAll(filepath.Join(to, taken), 0o700)
	os.MkdirAll(filepath.Join(from, makingPrefix+"x"), 0o700) // one that was stopped

	if err := Move(from, to); err != nil {
		t.Fatal(err)
	}
	var names []string
	list, _ := List(to)
	for _, b := range list {
		names = append(names, filepath.Base(b.Dir))
	}
	if want := []string{filepath.Base(second.Dir), taken + "-2"}; !slices.Equal(names, want) {
		t.Errorf("moved: %v, want %v", names, want)
	}
	if entries, err := os.ReadDir(from); err != nil || len(entries) != 1 || entries[0].Name() != lockFile {
		t.Errorf("what stays in the folder: %v %v", entries, err)
	}
	if err := Move(filepath.Join(root, "none"), to); err != nil {
		t.Errorf("nothing to move: %v", err)
	}
}

// Remove deletes the backups under the lock, then the lock and the folder.
func TestRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "abcdefgh23")
	making(t, dir, Session, time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC), map[string]string{Files: "x"})
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the folder stayed")
	}
	if err := Remove(dir); err != nil {
		t.Errorf("nothing to remove: %v", err)
	}
	if os.Getuid() == 0 {
		return // root deletes in a read-only folder
	}
	b, _ := making(t, dir, Session, time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC), map[string]string{Files: "x"})
	os.Chmod(b.Dir, 0o500)
	t.Cleanup(func() { os.Chmod(b.Dir, 0o700) })
	if err := Remove(dir); err == nil {
		t.Error("a backup it could not delete, without an error")
	}
}

// A lack for a lasting reason is said once: Finish puts its key in Said
// when the newest backup before lacked the same; another lack is said
// every time, and so is every lack of a backup the student asked for
// (code review of 7o).
func TestSaidOnce(t *testing.T) {
	dir := t.TempDir()
	when := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	const big, failed = "your files are not in the backup: too big", "the database n8n is not in the backup: it failed"
	lacking := func(i int, why string, lasting bool) About {
		t.Helper()
		at := when.Add(time.Duration(i) * time.Hour)
		m, err := Begin(dir, About{When: at, Why: why})
		if err != nil {
			t.Fatal(err)
		}
		m.PartBytes(Database("classroom"), []byte{byte(i)}) // other data each time: it is kept
		if lasting {
			m.MissLasting(TooBig, big)
		}
		m.Miss(failed)
		b, kept, err := m.Finish(at)
		if err != nil || !kept {
			t.Fatalf("%d: kept %v, %v", i, kept, err)
		}
		return b
	}
	if b := lacking(0, Session, true); len(b.Said) != 0 || b.Lasting[TooBig] != big || !slices.Equal(b.Unsaid(), []string{failed, big}) {
		t.Errorf("the first: %+v", b)
	}
	if b := lacking(1, Session, true); !slices.Equal(b.Said, []string{TooBig}) || !slices.Equal(b.Unsaid(), []string{failed}) {
		t.Errorf("the second: said %v, unsaid %v", b.Said, b.Unsaid())
	}
	if b := lacking(2, Saved, true); len(b.Said) != 0 {
		t.Errorf("one the student asked for: said %v", b.Said)
	}
	if b := lacking(3, Session, false); len(b.Said) != 0 {
		t.Errorf("without it: said %v", b.Said)
	}
	if b := lacking(4, Session, true); len(b.Said) != 0 {
		t.Errorf("again after one without it: said %v", b.Said)
	}
	if list, _ := List(dir); len(list) != 5 || list[0].Lasting[TooBig] != big {
		t.Errorf("about.toml: %+v", list)
	}
}

// A backup that holds nothing is no moment: one the student asked for is
// not kept, and Has does not count one (code review of 7o).
func TestEmpty(t *testing.T) {
	dir := t.TempDir()
	when := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	for _, why := range []string{Session, Saved} {
		m, err := Begin(dir, About{When: when, Why: why})
		if err != nil {
			t.Fatal(err)
		}
		m.MissLasting(TooBig, "too big")
		b, kept, err := m.Finish(when)
		if err != nil || !b.Empty() || kept != (why == Session) {
			t.Errorf("%s: kept %v, %+v, %v", why, kept, b, err)
		}
	}
	if list, _ := List(dir); len(list) != 1 || Has(dir) {
		t.Errorf("an empty one counts: %+v %v", list, Has(dir))
	}
}

// Has finds a backup that holds something: the lock, and one being made,
// are none (code review of 7o).
func TestHas(t *testing.T) {
	dir := t.TempDir()
	if Has(dir) || Has(filepath.Join(dir, "none")) {
		t.Error("a backup in an empty folder")
	}
	unlock, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	os.MkdirAll(filepath.Join(dir, makingPrefix+"x"), 0o700)
	if Has(dir) {
		t.Error("the lock, or one being made, is a backup")
	}
	making(t, dir, Session, time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC), map[string]string{Files: "x"})
	if !Has(dir) {
		t.Error("no backup")
	}
}
