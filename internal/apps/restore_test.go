package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeapps"
)

// withData gives the course c course data: two .sql files and two .csv
// files, out of the order kingo loads them in, and a file kingo skips.
func withData(t *testing.T, c *Course) {
	c.Data = filepath.Join(t.TempDir(), "course-data")
	os.Mkdir(c.Data, 0o755)
	for name, text := range map[string]string{
		"02-views.sql":   "CREATE VIEW recent AS SELECT 1;",
		"01-tables.sql":  "CREATE TABLE mails (id int, subject text);",
		"notes.csv":      " ID , Text \n1,x\n", // Excel's header: in lower case
		"mail.inbox.csv": "\xef\xbb\xbfid,subject\n1,Hi\n",
		"README.md":      "for the teacher",
	} {
		os.WriteFile(filepath.Join(c.Data, name), []byte(text), 0o644)
	}
}

// classroomSQL is what kingo sent to psql in classroom.
func classroomSQL(f *fake) []string {
	return slices.DeleteFunc(slices.Clone(f.sql), func(l string) bool { return !strings.HasPrefix(l, "classroom: ") })
}

func TestCourseData(t *testing.T) {
	c := postgresOnly(t)
	withData(t, &c)
	f := &fake{ps: "[]"}
	m := newManager(t, f)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, format) }
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"classroom:  < CREATE TABLE mails (id int, subject text);",
		"classroom:  < CREATE VIEW recent AS SELECT 1;",
		`classroom: COPY "mail"."inbox" ("id", "subject") FROM STDIN WITH (FORMAT csv, HEADER true, ENCODING 'UTF8') < ` + "\xef\xbb\xbfid,subject\n1,Hi\n",
		`classroom: COPY "public"."notes" ("id", "text") FROM STDIN WITH (FORMAT csv, HEADER true, ENCODING 'UTF8') <  ID , Text ` + "\n1,x\n",
	}
	if got := classroomSQL(f); !slices.Equal(got, want) {
		t.Errorf("classroom:\n%q\nwant\n%q", got, want)
	}
	if !slices.Contains(said, "kingo-pod is loading the course data into the database classroom …") {
		t.Errorf("said: %q", said)
	}
	// classroom is there: the next start loads nothing
	f.sql = nil
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if got := classroomSQL(f); len(got) != 0 {
		t.Errorf("loaded again: %q", got)
	}
	// a load that was cut off (Ctrl-C, a stopped kingo) left its mark on
	// classroom: the next start loads it anew (code review of step 4)
	f.marks["classroom"] = loadingMark
	f.sql = nil
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if got := classroomSQL(f); !slices.Equal(got, want) || f.marks["classroom"] == loadingMark {
		t.Errorf("after a cut-off load: %q %q", got, f.marks)
	}
	// and the course's schemas get their rights after a load, too
	if n := len(slices.DeleteFunc(slices.Clone(f.sql), func(l string) bool { return !strings.Contains(l, "GRANT USAGE ON SCHEMA %I TO student, agent") })); n != 2 {
		t.Errorf("rights in the course's schemas %d times: %q", n, f.sql)
	}
	if sum, err := DataSum(c.Data); err != nil || len(sum) != 64 {
		t.Errorf("sum: %q %v", sum, err)
	}
	if sum, err := DataSum(filepath.Join(c.Data, "missing")); sum != "" || err != nil {
		t.Errorf("no data: %q %v", sum, err)
	}
}

// A file that fails leaves no classroom with half the data: the next start
// loads it again. The apps start all the same.
func TestCourseDataFails(t *testing.T) {
	c := postgresOnly(t)
	withData(t, &c)
	f := &fake{ps: "[]", failSQL: "CREATE VIEW"}
	m := newManager(t, f)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(said, `! The course data did not load: the file course-data/02-views.sql did not load: psql:<stdin>:1: ERROR:  syntax error at or near "x". `+
		`kingo-pod tries again at the next start. If it fails again, tell your teacher.`) {
		t.Errorf("said: %q", said)
	}
	if f.dbs["classroom"] {
		t.Error("classroom stayed, with half the data")
	}
	f.failSQL, f.sql = "", nil
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if got := classroomSQL(f); len(got) != 4 {
		t.Errorf("not loaded again: %q", got)
	}
}

func TestCSVTable(t *testing.T) {
	for file, want := range map[string]string{
		"mails.csv": "public.mails", "mail.inbox.csv": "mail.inbox", "mail_2.csv": "public.mail_2",
		"Mails.csv": "", "2mails.csv": "", "a.b.c.csv": "", ".csv": "", "mails.sql": "", "mail-box.csv": "",
		strings.Repeat("a", 64) + ".csv": "",
	} {
		s, tb, ok := CSVTable(file)
		if got := s + "." + tb; ok && got != want || !ok && want != "" {
			t.Errorf("%s: %s %v, want %q", file, got, ok, want)
		}
	}
}

// up starts the course's apps, with what n8n's database holds as a backup
// would have it.
func upWithApps(t *testing.T) (Course, *fake, *Manager, *fakeapps.N8n, *fakeapps.Langflow) {
	t.Helper()
	c, f, n8n, lf := withApps(t)
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c, f, m, n8n, lf
}

func TestRestore(t *testing.T) {
	c, f, m, n8n, _ := upWithApps(t)
	ctx := context.Background()
	backup := n8n.State() // with OpenRouter's first key
	c.Keys[0] = testKey("openrouter", "sk-or-v1-second", "n8n", "langflow")
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	var atSwap Secrets // as kingo stops there, it must put the credentials in again
	f.onSQL = func(db, sql string) {
		if strings.Contains(sql, `RENAME TO "n8n"`) {
			n8n.SetState(backup)
			atSwap, _ = LoadSecrets(m.Secrets)
		}
	}
	f.sql, f.calls = nil, nil
	// a link in place of files-for-apps/ goes before n8n starts again
	dir := filepath.Join(c.Dir, FilesForApps)
	os.RemoveAll(dir)
	os.Symlink(t.TempDir(), dir)
	if err := m.Restore(ctx, c, "n8n", strings.NewReader("the dump"), strings.NewReader("the executions")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		t.Errorf("files-for-apps after the restore: %v", err)
	}
	for slot := range atSwap.Sums {
		if strings.HasPrefix(slot, "n8n ") {
			t.Errorf("at the swap, the secrets file still says %s is in n8n", slot)
		}
	}
	if want := []string{
		`postgres: DROP DATABASE IF EXISTS "n8n_kingo_back" WITH (FORCE); DROP DATABASE IF EXISTS "n8n_kingo_old" WITH (FORCE); CREATE DATABASE "n8n_kingo_back" OWNER "n8n"`,
		"n8n_kingo_back:  < the dump",
		"n8n_kingo_back:  < the executions",
		`postgres: SELECT 1 FROM pg_database WHERE datname = 'n8n'`,
		// in one transaction: n8n is always there
		`postgres: SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname = 'n8n' AND pid <> pg_backend_pid(); ` +
			`ALTER DATABASE "n8n" RENAME TO "n8n_kingo_old"; ALTER DATABASE "n8n_kingo_back" RENAME TO "n8n"`,
		`postgres: DROP DATABASE IF EXISTS "n8n_kingo_old" WITH (FORCE)`,
	}; !slices.Equal(f.sql[:6], want) || !strings.HasPrefix(f.sql[6], "postgres:  < DO $$") {
		t.Errorf("sql:\n%q", f.sql)
	}
	var stop, start int
	for i, call := range f.calls {
		switch strings.Join(call, " ") {
		case "stop -t 10 kingo-pod-om-2027-n8n":
			stop = i
		case "start kingo-pod-om-2027-n8n":
			start = i
		}
	}
	if stop == 0 || start < stop {
		t.Errorf("stop %d, start %d: %v", stop, start, f.calls)
	}
	// the credential as the backup had it, with the key of then: kingo
	// puts it in again, though its note says it put the second already
	for _, cr := range n8n.Creds() {
		if cr.Name == CredOpenRouter && cr.Data["apiKey"] != "sk-or-v1-second" {
			t.Errorf("openrouter: %v", cr.Data)
		}
	}
	if !f.dbs["n8n"] || f.dbs["n8n_kingo_back"] || f.dbs["n8n_kingo_old"] {
		t.Errorf("databases: %v", f.dbs)
	}
}

// A dump that does not go back leaves the database as it was.
func TestRestoreFails(t *testing.T) {
	c, f, m, _, _ := upWithApps(t)
	f.failSQL, f.calls = "broken", nil
	err := m.Restore(context.Background(), c, "n8n", strings.NewReader("a broken dump"))
	if err == nil || !strings.Contains(err.Error(), "the database n8n did not go back into PostgreSQL, so it stays as it was") {
		t.Fatalf("%v", err)
	}
	if len(f.called("stop")) != 0 || !f.dbs["n8n"] || f.dbs["n8n_kingo_back"] {
		t.Errorf("calls %v, databases %v", f.calls, f.dbs)
	}
}

// A swap that fails changes nothing, and n8n runs again.
func TestRestoreSwapFails(t *testing.T) {
	c, f, m, _, _ := upWithApps(t)
	f.failSQL, f.calls = `RENAME TO "n8n_kingo_old"`, nil
	err := m.Restore(context.Background(), c, "n8n", strings.NewReader("the dump"))
	if err == nil || !strings.Contains(err.Error(), "the database n8n did not go back into PostgreSQL, so it stays as it was") {
		t.Fatalf("%v", err)
	}
	if len(f.called("stop")) != 1 || len(f.called("start", "kingo-pod-om-2027-n8n")) != 1 || !f.dbs["n8n"] || f.dbs["n8n_kingo_back"] {
		t.Errorf("calls %v, databases %v", f.calls, f.dbs)
	}
}

// Ctrl-C in the middle of the swap waits until the database is back and
// n8n runs again.
func TestRestoreCtrlC(t *testing.T) {
	c, f, m, _, _ := upWithApps(t)
	f.onSQL = func(db, sql string) {
		if strings.Contains(sql, `RENAME TO "n8n_kingo_old"`) {
			syscall.Kill(os.Getpid(), syscall.SIGINT)
			time.Sleep(100 * time.Millisecond) // until the signal is there
		}
	}
	f.calls = nil
	err := m.Restore(context.Background(), c, "n8n", strings.NewReader("the dump"))
	if err == nil || err.Error() != "Ctrl-C stopped kingo-pod after the database was back. To set up n8n again, run: kp up" {
		t.Fatalf("%v", err)
	}
	if len(f.called("start", "kingo-pod-om-2027-n8n")) != 1 || !f.dbs["n8n"] || f.dbs["n8n_kingo_back"] {
		t.Errorf("calls %v, databases %v", f.calls, f.dbs)
	}
}

// A foreign key into a table whose rows the backup left out goes back NOT
// VALID; others, and lines of data, stay as they are.
func TestNotValid(t *testing.T) {
	dump := "CREATE TABLE public.test_case_execution (id int, \"executionId\" int);\n" +
		"COPY public.notes (text) FROM stdin;\n    ADD CONSTRAINT x FOREIGN KEY (a) REFERENCES public.execution_entity(id);\n\\.\n" +
		"ALTER TABLE ONLY public.test_case_execution\n" +
		"    ADD CONSTRAINT \"FK_1\" FOREIGN KEY (\"executionId\") REFERENCES public.execution_entity(id) ON DELETE SET NULL;\n" +
		"ALTER TABLE ONLY public.shared_workflow\n" +
		"    ADD CONSTRAINT \"FK_2\" FOREIGN KEY (\"workflowId\") REFERENCES public.workflow_entity(id) ON DELETE CASCADE;\n" +
		"    ADD CONSTRAINT \"FK_3\" FOREIGN KEY (a) REFERENCES public.\"insights_raw\"(id);\n"
	got, err := io.ReadAll(notValid(strings.NewReader(dump), Course{On: []string{"n8n"}}.database("n8n").Logs))
	want := strings.Replace(dump, "ON DELETE SET NULL;", "ON DELETE SET NULL NOT VALID;", 1)
	want = strings.Replace(want, `"insights_raw"(id);`, `"insights_raw"(id) NOT VALID;`, 1)
	if err != nil || string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if r := strings.NewReader("x"); notValid(r, nil) != io.Reader(r) {
		t.Error("classroom's dump went through the filter")
	}
}

func TestPsqlCommand(t *testing.T) {
	for sql, want := range map[string]int{"SELECT 1;\n": 0, "SELECT 1;\n  \\c n8n\nSELECT 2;": 2, "\\! rm -rf /\n": 1, "SELECT 'a\\b';": 0} {
		if n, err := PsqlCommand(strings.NewReader(sql)); n != want || err != nil {
			t.Errorf("%q: %d %v, want %d", sql, n, err, want)
		}
	}
	c := postgresOnly(t)
	withData(t, &c)
	os.WriteFile(filepath.Join(c.Data, "03-more.sql"), []byte("SELECT 1;\n\\c n8n\nDROP TABLE x;\n"), 0o644)
	f := &fake{ps: "[]"}
	m := newManager(t, f)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(said, func(s string) bool {
		return strings.HasPrefix(s, `! The course data did not load: the file course-data/03-more.sql did not load: line 2 starts with \. That makes it a command of psql, but course data runs only SQL.`)
	}) || slices.ContainsFunc(f.sql, func(l string) bool { return strings.Contains(l, "DROP TABLE x") }) {
		t.Errorf("said %q, sql %q", said, f.sql)
	}
}

// n8n anew: an empty database, then kingo sets it up as the first time:
// a new account, new keys, the credentials.
func TestRestoreAnew(t *testing.T) {
	c, f, m, n8n, _ := upWithApps(t)
	before, _ := LoadSecrets(m.Secrets)
	f.onSQL = func(db, sql string) {
		if strings.Contains(sql, `RENAME TO "n8n"`) {
			n8n.SetState(fakeapps.N8nState{})
		}
	}
	f.sql = nil
	if err := m.Restore(context.Background(), c, "n8n"); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(f.sql, func(l string) bool { return strings.HasPrefix(l, "n8n_kingo_back:") }) {
		t.Errorf("something went into the new database: %q", f.sql)
	}
	sec, _ := LoadSecrets(m.Secrets)
	if sec.N8n.Password == before.N8n.Password || !n8n.LogsIn(N8nEmail, sec.N8n.Password) || len(n8n.Creds()) != 4 {
		t.Errorf("not set up: %v %d", n8n.LogsIn(N8nEmail, sec.N8n.Password), len(n8n.Creds()))
	}
}

// Langflow anew: it does not know n8n's key, makes a new one, and n8n's
// credential Langflow (run flows) gets it at once, not at the next start
// (part 7a).
func TestRestoreLangflowAnew(t *testing.T) {
	c, f, m, n8n, lf := upWithApps(t)
	f.onSQL = func(db, sql string) {
		if strings.Contains(sql, `RENAME TO "langflow"`) {
			lf.ForgetKeys()
		}
	}
	if err := m.Restore(context.Background(), c, "langflow"); err != nil {
		t.Fatal(err)
	}
	sec, _ := LoadSecrets(m.Secrets)
	creds := n8n.Creds()
	if i := slices.IndexFunc(creds, func(cr fakeapps.Cred) bool { return cr.Name == CredLangflow }); i < 0 || creds[i].Data["value"] != sec.Langflow.N8nKey || !lf.HasKey(sec.Langflow.N8nKey) {
		t.Errorf("n8n's credential: %+v, key %q", creds, sec.Langflow.N8nKey)
	}
}

// n8n cannot be set up again after Langflow came back: a warning of its
// own, and Langflow is back all the same (part 7a).
func TestRestoreLangflowN8nFails(t *testing.T) {
	c, _, m, n8n, _ := upWithApps(t)
	n8n.SetState(fakeapps.N8nState{}) // its keys gone, and it makes none
	n8n.NoKeys = true
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Restore(context.Background(), c, "langflow"); err != nil {
		t.Fatal(err)
	}
	if len(said) != 1 || !strings.HasPrefix(said[0], "! kingo-pod could not set up n8n: ") || !strings.HasSuffix(said[0], ". Langflow is back all the same; the next kp up tries again.") {
		t.Errorf("said %q", said)
	}
}

// classroom anew: with the course's data.
func TestRestoreClassroomAnew(t *testing.T) {
	c := postgresOnly(t)
	withData(t, &c)
	f := &fake{ps: "[]"}
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.sql, f.calls = nil, nil
	if err := m.Restore(context.Background(), c, "classroom"); err != nil {
		t.Fatal(err)
	}
	loaded := slices.DeleteFunc(slices.Clone(f.sql), func(l string) bool { return !strings.HasPrefix(l, "classroom_kingo_back: ") })
	if !strings.HasSuffix(f.sql[0], `CREATE DATABASE "classroom_kingo_back"`) || len(loaded) != 4 || len(f.called("stop")) != 0 || !f.dbs["classroom"] {
		t.Errorf("sql %q, calls %v", f.sql, f.calls)
	}
}

func TestPutWorkflow(t *testing.T) {
	c, f, m, n8n, _ := upWithApps(t)
	f.imported = func(raw string) {
		var list []struct{ ID string }
		json.Unmarshal([]byte(raw), &list)
		for _, w := range list {
			if n8n.Workflow(w.ID)["active"] == true {
				t.Errorf("%s was active at the import: the running n8n keeps its triggers", w.ID)
			}
		}
		n8n.Import(raw)
	}
	ctx := context.Background()
	if err := m.PutItem(ctx, c, "n8n", strings.NewReader(`{"id":"wf1","name":"Triage","active":true,"nodes":[]}`)); err != nil {
		t.Fatal(err)
	}
	// active now, inactive in the backup
	if err := m.PutItem(ctx, c, "n8n", strings.NewReader(`{"id":"wf1","name":"Triage v0","active":false,"nodes":[]}`)); err != nil {
		t.Fatal(err)
	}
	if w := n8n.Workflow("wf1"); w["name"] != "Triage v0" || w["active"] != false {
		t.Errorf("wf1 back: %v", w)
	}
	if err := m.PutItem(ctx, c, "n8n", strings.NewReader(`{"id":"wf1","name":"Triage","active":true,"nodes":[]}`)); err != nil {
		t.Fatal(err)
	}
	if w := n8n.Workflow("wf1"); w["name"] != "Triage" || w["active"] != true {
		t.Errorf("wf1: %v", w)
	}
	// from another laptop: its credential has another ID there, and the
	// short name of before rc.13, which finds the credential by its name now
	if err := m.PutItem(ctx, c, "n8n", strings.NewReader(`{"id":"wf3","name":"Other","active":false,"nodes":[{"name":"A","credentials":{"openRouterApi":{"id":"elsewhere","name":"openrouter"}}}]}`)); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(n8n.Creds(), func(cr fakeapps.Cred) bool { return cr.Name == CredOpenRouter })
	if got := fmt.Sprint(n8n.Workflow("wf3")["nodes"]); i < 0 || !strings.Contains(got, "id:"+n8n.Creds()[i].ID+" ") {
		t.Errorf("wf3's credential: %s", got)
	}
	if err := m.PutItem(ctx, c, "n8n", strings.NewReader(`{"id":"wf2","name":"Draft","active":false}`)); err != nil {
		t.Fatal(err)
	}
	if n8n.Called("POST /api/v1/workflows/wf2/activate") != 0 || n8n.Workflow("wf2") == nil {
		t.Error("an inactive workflow came back active, or not at all")
	}
	for _, raw := range []string{`{"id":"../x"}`, `{"name":"no ID"}`} {
		if err := m.PutItem(ctx, c, "n8n", strings.NewReader(raw)); err == nil || err.Error() != "the file of workflow 1 of 1 is damaged" {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if err := m.PutItem(ctx, c, "langflow", strings.NewReader(`{"name":"no ID"}`)); err == nil {
		t.Error("a flow without an ID")
	}
}

// Many workflows go in with one import: n8n starts its command line once
// for them (code review of step 4); the active ones run again, a damaged
// one stays out, the rest come in.
func TestPutWorkflows(t *testing.T) {
	c, f, m, n8n, _ := upWithApps(t)
	f.imported = func(raw string) { n8n.Import(raw) }
	err := m.PutItems(context.Background(), c, "n8n", [][]byte{
		[]byte(`{"id":"wa","name":"A","active":true,"nodes":[]}`),
		[]byte(`{"id":"../x"}`),
		[]byte(`{"id":"wb","name":"B","active":false,"nodes":[{"name":"N","credentials":{"openRouterApi":{"id":"elsewhere","name":"openrouter"}}}]}`),
		[]byte(`{"id":"wc","name":"C","active":false,"nodes":[]}`),
	})
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("a damaged workflow: %v", err)
	}
	if n8n.Imports != 1 || n8n.Workflow("wa")["active"] != true || n8n.Workflow("wb") == nil || n8n.Workflow("wc")["active"] != false {
		t.Errorf("%d imports: %v", n8n.Imports, n8n.Workflows())
	}
	i := slices.IndexFunc(n8n.Creds(), func(cr fakeapps.Cred) bool { return cr.Name == CredOpenRouter })
	if got := fmt.Sprint(n8n.Workflow("wb")["nodes"]); i < 0 || !strings.Contains(got, "id:"+n8n.Creds()[i].ID+" ") {
		t.Errorf("wb's credential: %s", got)
	}

	// n8n refuses one: the list goes in one by one, and only that one
	// stays out; the running ones run again (code review of step 5)
	f.refuse = "REFUSED"
	err = m.PutItems(context.Background(), c, "n8n", [][]byte{
		[]byte(`{"id":"wa","name":"A2","active":true,"nodes":[]}`),
		[]byte(`{"id":"wd","name":"REFUSED","active":true,"nodes":[]}`),
	})
	if err == nil || !strings.Contains(err.Error(), "the workflow wd did not go into n8n: ") || strings.Contains(err.Error(), "wa") {
		t.Errorf("one refused: %v", err)
	}
	if w := n8n.Workflow("wa"); w["name"] != "A2" || w["active"] != true || n8n.Workflow("wd") != nil {
		t.Errorf("after one refused: %v %v", w, n8n.Workflow("wd"))
	}
}

func TestPutFlow(t *testing.T) {
	c, _, m, _, lf := upWithApps(t)
	ctx := context.Background()
	lf.AddFlow("f1", "Reply", false)
	if err := m.PutItem(ctx, c, "langflow", strings.NewReader(`{"id":"f1","name":"Reply v1","data":{"nodes":[1]},"user_id":"u9","folder_id":"x"}`)); err != nil {
		t.Fatal(err)
	}
	if f := lf.Flow("f1"); f["name"] != "Reply v1" || f["user_id"] != nil || f["folder_id"] != nil {
		t.Errorf("f1: %v", f)
	}
	// gone, and its folder too: anew, with its ID, in the first folder
	if err := m.PutItem(ctx, c, "langflow", strings.NewReader(`{"id":"f2","name":"Old","user_id":"u9","folder_id":"gone"}`)); err != nil {
		t.Fatal(err)
	}
	if f := lf.Flow("f2"); f["name"] != "Old" || f["user_id"] != nil || f["folder_id"] != nil {
		t.Errorf("f2: %v", f)
	}
	// its folder is there: it goes back in
	lf.Folders = []string{"mine"}
	if err := m.PutItem(ctx, c, "langflow", strings.NewReader(`{"id":"f3","name":"Kept","folder_id":"mine"}`)); err != nil {
		t.Fatal(err)
	}
	if f := lf.Flow("f3"); f["folder_id"] != "mine" {
		t.Errorf("f3: %v", f)
	}
}

// A workflow from another laptop names its credentials with that one's
// IDs: kingo finds this n8n's by name and type.
func TestOwnCredentials(t *testing.T) {
	have := []n8nListed{{ID: "c9", Name: "openrouter", Type: "openRouterApi"}, {ID: "c2", Name: "classroom", Type: "postgres"}}
	raw := `{"id":"wf1","nodes":[{"name":"A","credentials":{"openRouterApi":{"id":"old","name":"openrouter"}}},` +
		`{"name":"B","credentials":{"postgres":{"id":"c2","name":"classroom"}}},{"name":"C","credentials":{"httpHeaderAuth":{"id":"x","name":"openrouter"}}},{"name":"D"}]}`
	got, err := ownCredentials([]byte(raw), have)
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Nodes []struct {
			Credentials map[string]struct{ ID string } `json:"credentials"`
		} `json:"nodes"`
	}
	json.Unmarshal(got, &w)
	if w.Nodes[0].Credentials["openRouterApi"].ID != "c9" || w.Nodes[1].Credentials["postgres"].ID != "c2" || w.Nodes[2].Credentials["httpHeaderAuth"].ID != "x" {
		t.Errorf("%s", got)
	}
	same := `{"id":"wf2","nodes":[{"credentials":{"postgres":{"id":"c2","name":"classroom"}}}]}`
	if got, _ := ownCredentials([]byte(same), have); string(got) != same {
		t.Errorf("changed though all were there: %s", got)
	}
}
