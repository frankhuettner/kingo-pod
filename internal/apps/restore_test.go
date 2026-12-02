package apps

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		"notes.csv":      " id , text \n1,x\n",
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
		`classroom: COPY "public"."notes" ("id", "text") FROM STDIN WITH (FORMAT csv, HEADER true, ENCODING 'UTF8') <  id , text ` + "\n1,x\n",
	}
	if got := classroomSQL(f); !slices.Equal(got, want) {
		t.Errorf("classroom:\n%q\nwant\n%q", got, want)
	}
	if !slices.Contains(said, "Loading the course data into classroom …") {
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
	if sum, err := DataSum(c.Data); err != nil || len(sum) != 64 {
		t.Errorf("sum: %q %v", sum, err)
	}
	if sum, err := DataSum(filepath.Join(c.Data, "missing")); sum != "" || err != nil {
		t.Errorf("no data: %q %v", sum, err)
	}
}

// A file that fails leaves no classroom with half the data: the next start
// loads it again.
func TestCourseDataFails(t *testing.T) {
	c := postgresOnly(t)
	withData(t, &c)
	f := &fake{ps: "[]", failSQL: "CREATE VIEW"}
	m := newManager(t, f)
	err := m.Up(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), `the course data did not load: course-data/02-views.sql: psql:<stdin>:1: ERROR:  syntax error at or near "x". kingo tries again at the next start`) {
		t.Fatalf("%v", err)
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
	c.Keys[0].Value = "sk-or-v1-second"
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	f.onSQL = func(db, sql string) {
		if strings.Contains(sql, `RENAME TO "n8n"`) {
			n8n.SetState(backup)
		}
	}
	f.sql, f.calls = nil, nil
	if err := m.Restore(ctx, c, "n8n", strings.NewReader("the dump"), strings.NewReader("the executions")); err != nil {
		t.Fatal(err)
	}
	if want := []string{
		`postgres: DROP DATABASE IF EXISTS "n8n_kingo_back" WITH (FORCE)`,
		`postgres: CREATE DATABASE "n8n_kingo_back" OWNER "n8n"`,
		"n8n_kingo_back:  < the dump",
		"n8n_kingo_back:  < the executions",
		`postgres: DROP DATABASE IF EXISTS "n8n" WITH (FORCE); ALTER DATABASE "n8n_kingo_back" RENAME TO "n8n"`,
	}; !slices.Equal(f.sql[:5], want) || !strings.HasPrefix(f.sql[5], "postgres:  < DO $$") {
		t.Errorf("sql:\n%q", f.sql)
	}
	var stop, start int
	for i, call := range f.calls {
		switch strings.Join(call, " ") {
		case "stop -t 10 kingo-om-2027-n8n":
			stop = i
		case "start kingo-om-2027-n8n":
			start = i
		}
	}
	if stop == 0 || start < stop {
		t.Errorf("stop %d, start %d: %v", stop, start, f.calls)
	}
	// the credential as the backup had it, with the key of then: kingo
	// puts it in again, though its note says it put the second already
	for _, cr := range n8n.Creds() {
		if cr.Name == "openrouter" && cr.Data["apiKey"] != "sk-or-v1-second" {
			t.Errorf("openrouter: %v", cr.Data)
		}
	}
	if !f.dbs["n8n"] || f.dbs["n8n_kingo_back"] {
		t.Errorf("databases: %v", f.dbs)
	}
}

// A dump that does not go back leaves the database as it was.
func TestRestoreFails(t *testing.T) {
	c, f, m, _, _ := upWithApps(t)
	f.failSQL, f.calls = "broken", nil
	err := m.Restore(context.Background(), c, "n8n", strings.NewReader("a broken dump"))
	if err == nil || !strings.Contains(err.Error(), "it did not go back into PostgreSQL, so it stays as it was") {
		t.Fatalf("%v", err)
	}
	if len(f.called("stop")) != 0 || !f.dbs["n8n"] || f.dbs["n8n_kingo_back"] {
		t.Errorf("calls %v, databases %v", f.calls, f.dbs)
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
	if sec.N8n.Password == before.N8n.Password || !n8n.LogsIn(N8nEmail, sec.N8n.Password) || len(n8n.Creds()) != 3 {
		t.Errorf("not set up: %v %d", n8n.LogsIn(N8nEmail, sec.N8n.Password), len(n8n.Creds()))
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
	if f.sql[1] != `postgres: CREATE DATABASE "classroom_kingo_back"` || len(classroomSQL(f)) != 4 || len(f.called("stop")) != 0 {
		t.Errorf("sql %q, calls %v", f.sql, f.calls)
	}
}

func TestPutWorkflow(t *testing.T) {
	c, f, m, n8n, _ := upWithApps(t)
	f.imported = func(raw string) { n8n.Import(raw) }
	ctx := context.Background()
	if err := m.PutWorkflow(ctx, c, strings.NewReader(`{"id":"wf1","name":"Triage","active":true,"nodes":[]}`)); err != nil {
		t.Fatal(err)
	}
	if w := n8n.Workflow("wf1"); w["name"] != "Triage" || w["active"] != true {
		t.Errorf("wf1: %v", w)
	}
	if err := m.PutWorkflow(ctx, c, strings.NewReader(`{"id":"wf2","name":"Draft","active":false}`)); err != nil {
		t.Fatal(err)
	}
	if n8n.Called("POST /api/v1/workflows/wf2/activate") != 0 || n8n.Workflow("wf2") == nil {
		t.Error("an inactive workflow came back active, or not at all")
	}
	if err := m.PutWorkflow(ctx, c, strings.NewReader(`{"id":"../x"}`)); err == nil {
		t.Error("an ID that is no file name")
	}
}

func TestPutFlow(t *testing.T) {
	c, _, m, _, lf := upWithApps(t)
	ctx := context.Background()
	lf.AddFlow("f1", "Reply", false)
	if err := m.PutFlow(ctx, c, strings.NewReader(`{"id":"f1","name":"Reply v1","data":{"nodes":[1]},"user_id":"u9","folder_id":"x"}`)); err != nil {
		t.Fatal(err)
	}
	if f := lf.Flow("f1"); f["name"] != "Reply v1" || f["user_id"] != nil || f["folder_id"] != nil {
		t.Errorf("f1: %v", f)
	}
	// gone, and its folder too: anew, with its ID, in the first folder
	if err := m.PutFlow(ctx, c, strings.NewReader(`{"id":"f2","name":"Old","user_id":"u9","folder_id":"gone"}`)); err != nil {
		t.Fatal(err)
	}
	if f := lf.Flow("f2"); f["name"] != "Old" || f["user_id"] != nil || f["folder_id"] != nil {
		t.Errorf("f2: %v", f)
	}
	// its folder is there: it goes back in
	lf.Folders = []string{"mine"}
	if err := m.PutFlow(ctx, c, strings.NewReader(`{"id":"f3","name":"Kept","folder_id":"mine"}`)); err != nil {
		t.Fatal(err)
	}
	if f := lf.Flow("f3"); f["folder_id"] != "mine" {
		t.Errorf("f3: %v", f)
	}
}
