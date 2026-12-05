//go:build apps

package apps_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

// mbURL is Metabase's address in the course bi-2027 (ports +2029).
const mbURL = "http://127.0.0.1:5029"

// mbLogin logs in to Metabase as the student, with what kingo-pod noted.
func mbLogin(sec apps.Secrets) (int, string) {
	body, _ := json.Marshal(map[string]string{"username": sec.Metabase.Email, "password": sec.Metabase.Password})
	return call(http.DefaultClient, "POST", mbURL+"/api/session", string(body))
}

// mbMemory is what Metabase's container holds in memory that is its own,
// not the files it read (cgroup v2, memory.stat "anon"): what App.Memory
// stands for.
func mbMemory(t *testing.T, w *world, mb string) string {
	stat, _ := w.podman("", "exec", mb, "cat", "/sys/fs/cgroup/memory.stat")
	for _, l := range strings.Split(stat, "\n") {
		if v, ok := strings.CutPrefix(l, "anon "); ok {
			n, _ := strconv.ParseInt(v, 10, 64)
			return fmt.Sprintf("%d MiB", n>>20)
		}
	}
	return "unknown: " + stat
}

// TestMetabaseInPodman: Metabase in a course of its own (part 7b), in a job
// of its own beside the others: set up without clicks, with classroom as
// the role student, nothing that goes out by itself, its database in the
// backups and in kp undo, stopped and started, PostgreSQL made anew, and a
// lost secrets file that costs no question. What it takes on the disk and
// in memory goes into the log, for App.Disk and App.Memory.
func TestMetabaseInPodman(t *testing.T) {
	w := newWorld(t)
	dir := w.course("bi-2027", "metabase") // ports +2029
	c := "bi-2027" + course.PreviewSuffix
	pg, mb := box(c, "postgres"), box(c, "metabase")
	_, errOut := w.up(t, dir)
	for _, want := range []string{"kingo-pod is downloading Metabase v0.64.10 …", "✓ Metabase is running at http://localhost:5029"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("up did not say %q", want)
		}
	}
	if strings.Contains(errOut, "could not set up Metabase") {
		t.Fatalf("up:\n%s", errOut)
	}
	t.Logf("the images:\n%s", w.podmanOut(t, "images", "--format", "{{.Repository}}:{{.Tag}} {{.Size}}"))

	sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
	key := func() []string { return []string{"X-API-Key", sec.Metabase.KingoKey} }
	get := func(t *testing.T, path string, out any) {
		t.Helper()
		code, body := call(http.DefaultClient, "GET", mbURL+path, "", key()...)
		if code != 200 || json.Unmarshal([]byte(body), out) != nil {
			t.Fatalf("GET %s: %d %.300s", path, code, body)
		}
	}
	post := func(t *testing.T, path string, body any) int {
		t.Helper()
		data, _ := json.Marshal(body)
		code, out := call(http.DefaultClient, "POST", mbURL+path, string(data), key()...)
		var made struct{ ID int }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == 0 {
			t.Fatalf("POST %s: %d %.300s", path, code, out)
		}
		return made.ID
	}
	classroom := func(t *testing.T) int {
		t.Helper()
		var list struct {
			Data []struct {
				ID     int
				Name   string
				Engine string
			}
		}
		get(t, "/api/database", &list)
		if len(list.Data) != 1 || list.Data[0].Name != "classroom" || list.Data[0].Engine != "postgres" {
			t.Fatalf("databases: %+v", list.Data) // no sample database either
		}
		return list.Data[0].ID
	}
	question := func(t *testing.T, name string) int {
		t.Helper()
		return post(t, "/api/card", map[string]any{"name": name, "type": "question", "display": "table", "visualization_settings": map[string]any{},
			"dataset_query": map[string]any{"database": classroom(t), "type": "native", "native": map[string]any{"query": "SELECT 1"}}})
	}
	asks := func(id int) (int, string) {
		return call(http.DefaultClient, "GET", mbURL+"/api/card/"+strconv.Itoa(id), "", key()...)
	}

	t.Run("the student's login; nothing goes out by itself", func(t *testing.T) {
		if code, out := mbLogin(sec); code != 200 || !strings.Contains(out, `"id"`) {
			t.Errorf("login as %s: %d %.300s", sec.Metabase.Email, code, out)
		}
		// the public settings, as the page reads them
		var props map[string]any
		if _, out := call(http.DefaultClient, "GET", mbURL+"/api/session/properties", ""); json.Unmarshal([]byte(out), &props) != nil {
			t.Fatalf("properties: %.300s", out)
		}
		for _, k := range []string{"anon-tracking-enabled", "ai-features-enabled?"} {
			if props[k] != false {
				t.Errorf("%s: %v", k, props[k])
			}
		}
		// a setting from the environment: GET /api/setting/<key> answers 204,
		// the list says where it comes from
		var settings []map[string]any
		get(t, "/api/setting", &settings)
		for _, s := range settings {
			switch k := s["key"]; k {
			case "anon-tracking-enabled", "check-for-updates", "ai-features-enabled?":
				if s["is_env_setting"] != true {
					t.Errorf("%s does not come from the environment: %v", k, s)
				}
			}
		}
		classroom(t)
		if _, out, _ := w.kingo(dir, "apps"); !strings.Contains(out, "Metabase") || !strings.Contains(out, "http://localhost:5029") {
			t.Errorf("kp apps:\n%s", out)
		}
	})

	t.Run("Metabase's own database: its role only", func(t *testing.T) {
		sql := func(user, pw, db string) error {
			_, err := w.podman("", "exec", "-e", "PGPASSWORD="+pw, pg, "psql", "-h", "127.0.0.1", "-U", user, "-d", db, "-qAtc", "SELECT 1")
			return err
		}
		if err := sql("metabase", sec.Postgres.Metabase, "metabase"); err != nil {
			t.Errorf("metabase into its database: %v", err)
		}
		for _, c := range [][3]string{{"agent", sec.Postgres.Agent, "metabase"}, {"student", sec.Postgres.Student, "metabase"}, {"metabase", sec.Postgres.Metabase, "n8n"}} {
			if sql(c[0], c[1], c[2]) == nil {
				t.Errorf("%s into %s", c[0], c[2])
			}
		}
	})

	t.Run("classroom, synced, as the role student", func(t *testing.T) {
		w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qc",
			"CREATE TABLE public.sales (id int PRIMARY KEY, amount numeric); INSERT INTO public.sales VALUES (1, 10), (2, 32)")
		id := classroom(t)
		if code, out := call(http.DefaultClient, "POST", fmt.Sprintf("%s/api/database/%d/sync_schema", mbURL, id), "", key()...); code != 200 {
			t.Fatalf("sync: %d %.300s", code, out)
		}
		synced := false
		for end := time.Now().Add(2 * time.Minute); !synced && time.Now().Before(end); time.Sleep(2 * time.Second) {
			_, out := call(http.DefaultClient, "GET", fmt.Sprintf("%s/api/database/%d/metadata", mbURL, id), "", key()...)
			synced = strings.Contains(out, `"name":"sales"`)
		}
		if !synced {
			t.Fatal("Metabase did not find the table sales")
		}
		query := func(sql string) (int, string) {
			body, _ := json.Marshal(map[string]any{"database": id, "type": "native", "native": map[string]any{"query": sql}})
			return call(http.DefaultClient, "POST", mbURL+"/api/dataset", string(body), key()...)
		}
		if code, out := query("SELECT sum(amount) AS total, current_user AS who FROM public.sales"); code/100 != 2 || !strings.Contains(out, `"rows":[[42,"student"]]`) {
			t.Errorf("a query: %d %.500s", code, out)
		}
		// Metabase marks its connection read-only, which does not stop
		// every write (its driver's source): the role decides. For the
		// record, as student may write
		code, out := query("INSERT INTO public.sales VALUES (3, 1) RETURNING id")
		t.Logf("a write through Metabase as student: %d %.300s", code, out)
		t.Logf("Metabase's own memory, warm: %s", mbMemory(t, w, mb))
		t.Logf("podman stats:\n%s", w.podmanOut(t, "stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}}"))
	})

	t.Run("backups: Metabase's database, and nothing that changes by itself", func(t *testing.T) {
		card := question(t, "Sales")
		dashboard := post(t, "/api/dashboard", map[string]any{"name": "Sales board"})
		first := w.saveBackup(t, dir, c)
		if first.Parts[backup.Database("metabase")] == "" {
			t.Fatalf("no metabase: %v", first.Parts)
		}
		// without its search index, which Metabase builds again
		raw, _ := os.ReadFile(filepath.Join(first.Dir, filepath.FromSlash(backup.Database("metabase"))))
		if zr, err := gzip.NewReader(bytes.NewReader(raw)); err != nil {
			t.Error(err)
		} else if dump, _ := io.ReadAll(zr); strings.Contains(string(dump), "search_index__") || !strings.Contains(string(dump), "report_card") {
			t.Errorf("the dump has the search index, or no questions (%d bytes)", len(dump))
		}
		// nothing changed: Metabase restarted and set up again, the student
		// logged in, opened the question and the dashboard and ran the
		// question
		w.podmanOut(t, "restart", "-t", "30", mb)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		mbLogin(sec)
		for _, path := range []string{fmt.Sprintf("/api/card/%d", card), fmt.Sprintf("/api/dashboard/%d", dashboard)} {
			if code, out := call(http.DefaultClient, "GET", mbURL+path, "", key()...); code != 200 {
				t.Errorf("GET %s: %d %.300s", path, code, out)
			}
		}
		if code, out := call(http.DefaultClient, "POST", fmt.Sprintf("%s/api/card/%d/query", mbURL, card), "", key()...); code/100 != 2 {
			t.Errorf("run the question: %d %.300s", code, out)
		}
		time.Sleep(30 * time.Second) // what Metabase does by itself after its start
		second := w.saveBackup(t, dir, c)
		if second.Same != first.Same {
			a, _ := apps.Lookup("metabase")
			for _, part := range []string{backup.Database("metabase"), backup.Database("classroom")} {
				if first.Parts[part] != second.Parts[part] {
					t.Errorf("%s changed though nothing did:\n%s", part, dumpDiff(t, first, second, part, append(a.Noise, a.Logs...)...))
				}
			}
		}
	})

	t.Run("undo: a question back, and Metabase anew", func(t *testing.T) {
		id := question(t, "Undo me")
		if code, _, errOut := w.kingo(dir, "undo", "--to", "now"); code != 0 {
			t.Fatal(errOut)
		}
		list, _ := backup.List(w.places.Backups(c))
		moment := filepath.Base(list[0].Dir)
		if code, out := call(http.DefaultClient, "DELETE", fmt.Sprintf("%s/api/card/%d", mbURL, id), "", key()...); code/100 != 2 {
			t.Fatalf("delete: %d %.300s", code, out)
		}
		if code, out, errOut := w.kingo(dir, "undo", "--to", moment, "--what", "metabase"); code != 0 || !strings.Contains(out, "✓ kingo-pod brought back ") {
			t.Fatalf("undo: %d %s %s", code, out, errOut)
		}
		sec, _ = apps.LoadSecrets(w.places.AppsSecrets(c))
		if code, out := asks(id); code != 200 || !strings.Contains(out, `"name":"Undo me"`) {
			t.Errorf("the question: %d %.300s", code, out)
		}
		// its search index comes back without the backup: Metabase builds it
		if code, out := call(http.DefaultClient, "GET", mbURL+"/api/search?q=Undo", "", key()...); code != 200 {
			t.Errorf("search after undo: %d %.300s", code, out)
		}

		code, out, errOut := w.kingo(dir, "undo", "--to", "beginning", "--what", "metabase")
		if code != 0 || !strings.Contains(out, "✓ kingo-pod started Metabase anew") {
			t.Fatalf("anew: %d %s %s", code, out, errOut)
		}
		sec, _ = apps.LoadSecrets(w.places.AppsSecrets(c))
		if code, _ := asks(id); code != 404 {
			t.Errorf("the question after Metabase anew: %d", code)
		}
		classroom(t) // set up again: the account, the key, the connection
		if code, out := mbLogin(sec); code != 200 {
			t.Errorf("login after Metabase anew: %d %.300s", code, out)
		}
	})

	// as TestAppsLifecycleInPodman does for the other apps
	t.Run("down, then up: the same container, the same key", func(t *testing.T) {
		before := w.ids(c)[mb]
		if code, _ := w.down(t, dir); code != 0 {
			t.Fatal("down")
		}
		if code, _, errOut := w.kingo(dir, "up"); code != 0 || strings.Contains(errOut, "could not set up Metabase") {
			t.Fatalf("up: %d %s", code, errOut)
		}
		if after := w.ids(c)[mb]; idOf(after) != idOf(before) || !strings.HasSuffix(after, "running") {
			t.Errorf("Metabase: %s, before %s", after, before)
		}
		if again, _ := apps.LoadSecrets(w.places.AppsSecrets(c)); again.Metabase.KingoKey != sec.Metabase.KingoKey {
			t.Error("a new key, though the old one works")
		}
		classroom(t)
	})

	t.Run("PostgreSQL made anew: Metabase finds it, its questions stay", func(t *testing.T) {
		id := question(t, "Through")
		w.podmanOut(t, "rm", "-f", "-t", "10", pg)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 || strings.Contains(errOut, "could not set up Metabase") {
			t.Fatalf("up: %d %s", code, errOut)
		}
		if code, out := asks(id); code != 200 || !strings.Contains(out, `"name":"Through"`) {
			t.Errorf("the question: %d %.300s", code, out)
		}
		if code, out := mbLogin(sec); code != 200 {
			t.Errorf("login: %d %.300s", code, out)
		}
	})

	t.Run("a lost secrets file costs no question", func(t *testing.T) {
		id := question(t, "Kept")
		before := sec
		if err := os.Remove(w.places.AppsSecrets(c)); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := w.kingo(dir, "up")
		if code != 0 || strings.Contains(errOut, "could not set up Metabase") {
			t.Fatalf("up: %d %s", code, errOut)
		}
		sec, _ = apps.LoadSecrets(w.places.AppsSecrets(c))
		if sec.Metabase.Password == before.Metabase.Password || sec.Metabase.KingoKey == before.Metabase.KingoKey {
			t.Error("the same password or key")
		}
		if code, out := asks(id); code != 200 || !strings.Contains(out, `"name":"Kept"`) {
			t.Errorf("the question: %d %.300s", code, out)
		}
		if code, out := mbLogin(sec); code != 200 {
			t.Errorf("login with the new password: %d %.300s", code, out)
		}
		// kingo-pod's old key went: one is left
		_, out := call(http.DefaultClient, "GET", mbURL+"/api/api-key", "", key()...)
		if strings.Count(out, `"name":"kingo-pod"`) != 1 {
			t.Errorf("keys: %.400s", out)
		}
		classroom(t)
	})

	t.Logf("Metabase's own memory at the end: %s", mbMemory(t, w, mb))
}
