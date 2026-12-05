//go:build apps

package apps_test

import (
	"encoding/json"
	"fmt"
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

// TestMetabaseInPodman: Metabase in a course of its own (part 7b), in a job
// of its own beside the others: set up without clicks, with classroom as
// the role student, nothing that goes out by itself, its database in the
// backups and in kp undo, and a lost secrets file that costs no question.
// What it takes on the disk and in memory goes into the log, for
// App.Disk and App.Memory.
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
	t.Logf("memory after the start:\n%s", w.podmanOut(t, "stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}}"))

	sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
	key := func() []string { return []string{"X-API-Key", sec.Get("metabase", "kingo-key")} }
	get := func(t *testing.T, path string, out any) {
		t.Helper()
		code, body := call(http.DefaultClient, "GET", mbURL+path, "", key()...)
		if code != 200 || json.Unmarshal([]byte(body), out) != nil {
			t.Fatalf("GET %s: %d %.300s", path, code, body)
		}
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
		body, _ := json.Marshal(map[string]any{"name": name, "type": "question", "display": "table", "visualization_settings": map[string]any{},
			"dataset_query": map[string]any{"database": classroom(t), "type": "native", "native": map[string]any{"query": "SELECT 1"}}})
		code, out := call(http.DefaultClient, "POST", mbURL+"/api/card", string(body), key()...)
		var made struct{ ID int }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == 0 {
			t.Fatalf("question %s: %d %.300s", name, code, out)
		}
		return made.ID
	}
	asks := func(id int) (int, string) {
		return call(http.DefaultClient, "GET", mbURL+"/api/card/"+strconv.Itoa(id), "", key()...)
	}

	t.Run("the student's login; nothing goes out by itself", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{"username": sec.Get("metabase", "email"), "password": sec.Get("metabase", "password")})
		if code, out := call(http.DefaultClient, "POST", mbURL+"/api/session", string(body)); code != 200 || !strings.Contains(out, `"id"`) {
			t.Errorf("login as %s: %d %.300s", sec.Get("metabase", "email"), code, out)
		}
		// a setting from the environment: GET /api/setting/<key> answers 204,
		// the list says where it comes from
		var props map[string]any
		if _, out := call(http.DefaultClient, "GET", mbURL+"/api/session/properties", ""); json.Unmarshal([]byte(out), &props) != nil || props["anon-tracking-enabled"] != false {
			t.Errorf("anon-tracking-enabled: %v", props["anon-tracking-enabled"])
		}
		var settings []map[string]any
		get(t, "/api/setting", &settings)
		for _, s := range settings {
			switch k := s["key"]; k {
			case "anon-tracking-enabled", "check-for-updates", "ai-features-enabled?":
				t.Logf("%v", s)
				if k != "ai-features-enabled?" && s["is_env_setting"] != true {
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
	})

	saved := func(t *testing.T) backup.About {
		t.Helper()
		code, out, errOut := w.kingo(dir, "backup")
		if code != 0 || !strings.Contains(out, "✓ kingo-pod saved the backup in ") || errOut != "" {
			t.Fatalf("kp backup: %d %s %s", code, out, errOut)
		}
		list, err := backup.List(w.places.Backups(c))
		if err != nil || len(list) == 0 {
			t.Fatalf("backups: %v", err)
		}
		return list[0]
	}

	t.Run("backups: Metabase's database, and nothing that changes by itself", func(t *testing.T) {
		question(t, "Sales")
		first := saved(t)
		if first.Parts[backup.Database("metabase")] == "" {
			t.Fatalf("no metabase: %v", first.Parts)
		}
		// nothing changed, Metabase restarted and set up again, the student
		// logged in: the same state
		w.podmanOut(t, "restart", "-t", "30", mb)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		body, _ := json.Marshal(map[string]string{"username": sec.Get("metabase", "email"), "password": sec.Get("metabase", "password")})
		call(http.DefaultClient, "POST", mbURL+"/api/session", string(body))
		time.Sleep(30 * time.Second) // what Metabase does by itself after its start
		second := saved(t)
		if second.Same != first.Same {
			for _, part := range []string{backup.Database("metabase"), backup.Database("classroom")} {
				if first.Parts[part] != second.Parts[part] {
					a, _ := apps.Lookup("metabase")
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

		code, out, errOut := w.kingo(dir, "undo", "--to", "beginning", "--what", "metabase")
		if code != 0 || !strings.Contains(out, "✓ kingo-pod started Metabase anew") {
			t.Fatalf("anew: %d %s %s", code, out, errOut)
		}
		sec, _ = apps.LoadSecrets(w.places.AppsSecrets(c))
		if code, _ := asks(id); code != 404 {
			t.Errorf("the question after Metabase anew: %d", code)
		}
		classroom(t) // set up again: the account, the key, the connection
		body, _ := json.Marshal(map[string]string{"username": sec.Get("metabase", "email"), "password": sec.Get("metabase", "password")})
		if code, out := call(http.DefaultClient, "POST", mbURL+"/api/session", string(body)); code != 200 {
			t.Errorf("login after Metabase anew: %d %.300s", code, out)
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
		if sec.Get("metabase", "password") == before.Get("metabase", "password") || sec.Get("metabase", "kingo-key") == before.Get("metabase", "kingo-key") {
			t.Error("the same password or key")
		}
		if code, out := asks(id); code != 200 || !strings.Contains(out, `"name":"Kept"`) {
			t.Errorf("the question: %d %.300s", code, out)
		}
		body, _ := json.Marshal(map[string]string{"username": sec.Get("metabase", "email"), "password": sec.Get("metabase", "password")})
		if code, out := call(http.DefaultClient, "POST", mbURL+"/api/session", string(body)); code != 200 {
			t.Errorf("login with the new password: %d %.300s", code, out)
		}
		// kingo-pod's old key went: one is left
		_, out := call(http.DefaultClient, "GET", mbURL+"/api/api-key", "", key()...)
		if strings.Count(out, `"name":"kingo-pod"`) != 1 {
			t.Errorf("keys: %.400s", out)
		}
		classroom(t)
	})

	// what Metabase took at most, against what kingo-pod gives it
	// (App.Memory); cgroup v2, the container's own
	peak, _ := w.podman("", "exec", mb, "cat", "/sys/fs/cgroup/memory.peak")
	t.Logf("memory of Metabase: peak %s bytes", peak)
}
