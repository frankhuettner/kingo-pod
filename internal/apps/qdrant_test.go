package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeapps"
)

// fakeQdrant answers as Qdrant's API does, for the collections it holds:
// name -> points as JSON, each with its version.
type fakeQdrant struct {
	mu          sync.Mutex
	collections map[string][]string
	recovered   []string // "name location"
	deleted     []string // snapshots and collections that went
	snapshots   int
	hidden      int // points Qdrant counts that the pages do not give
}

func (q *fakeQdrant) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if r.Header.Get("api-key") != "qk" {
		http.Error(w, "Must provide an API key", http.StatusUnauthorized)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	name := ""
	if len(parts) > 1 {
		name, _ = url.PathUnescape(parts[1])
	}
	reply := func(v any) { json.NewEncoder(w).Encode(map[string]any{"result": v}) }
	switch {
	case r.Method == "GET" && len(parts) == 1:
		var list []map[string]string
		for _, n := range slices.Sorted(maps.Keys(q.collections)) {
			list = append(list, map[string]string{"name": n})
		}
		reply(map[string]any{"collections": list})
	case r.Method == "GET" && len(parts) == 2:
		reply(map[string]any{"status": "green", "config": map[string]any{"params": map[string]any{"vectors": map[string]any{"size": 2}}}})
	case r.Method == "POST" && len(parts) == 4 && parts[3] == "count":
		reply(map[string]any{"count": len(q.collections[name]) + q.hidden})
	case r.Method == "POST" && len(parts) == 4 && parts[3] == "query":
		var body struct{ Limit, Offset int }
		json.NewDecoder(r.Body).Decode(&body)
		points := []map[string]any{}
		for i, p := range q.collections[name] {
			if i >= body.Offset && len(points) < body.Limit {
				var pt map[string]any
				json.Unmarshal([]byte(p), &pt)
				points = append(points, map[string]any{"id": pt["id"], "version": pt["version"], "score": 0})
			}
		}
		reply(map[string]any{"points": points})
	case r.Method == "POST" && len(parts) == 3 && parts[2] == "snapshots":
		q.snapshots++
		reply(map[string]string{"name": "snap-" + strconv.Itoa(q.snapshots)})
	case r.Method == "GET" && len(parts) == 4 && parts[2] == "snapshots":
		fmt.Fprintf(w, "SNAPSHOT of %s", name)
	case r.Method == "DELETE" && len(parts) == 4 && parts[2] == "snapshots":
		q.deleted = append(q.deleted, name+"/"+parts[3])
		reply(true)
	case r.Method == "PUT" && len(parts) == 4 && parts[3] == "recover":
		var body struct{ Location, Priority string }
		json.NewDecoder(r.Body).Decode(&body)
		q.recovered = append(q.recovered, name+" "+body.Location+" "+body.Priority)
		q.collections[name] = []string{`{"id":1}`}
		reply(true)
	case r.Method == "DELETE" && len(parts) == 2:
		q.deleted = append(q.deleted, name)
		delete(q.collections, name)
		reply(true)
	default:
		http.Error(w, r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

// qdrantCourse is a course with Qdrant, whose fake answers on its port.
func qdrantCourse(t *testing.T, q *fakeQdrant) (Course, *Manager, *fake) {
	t.Helper()
	c := Course{Name: "om-2027", Offset: freeOffset(t), On: []string{"qdrant"}, From: "2.0.0", Dir: t.TempDir()}
	a, _ := Lookup("qdrant")
	fakeapps.Serve(t, c.HostPort(a), q)
	f := &fake{}
	m := newManager(t, f)
	var sec Secrets
	sec.App = map[string]map[string]string{"qdrant": {"api-key": "qk"}}
	if err := SaveSecrets(m.Secrets, sec); err != nil {
		t.Fatal(err)
	}
	return c, m, f
}

func TestQdrantBackUp(t *testing.T) {
	q := &fakeQdrant{collections: map[string][]string{
		"notes":   {`{"id":1,"vector":[0.1,0.2],"payload":{"t":"a"}}`, `{"id":2,"vector":[0.3,0.4],"payload":{"t":"b"}}`},
		"a b/c ü": {`{"id":7,"vector":[1,0]}`},
	}}
	c, m, _ := qdrantCourse(t, q)
	backUp := func(write bool) (names []string, sums, data map[string]string) {
		sums, data = map[string]string{}, map[string]string{}
		err := m.BackUp(context.Background(), c, "qdrant", func(name, sum string, w func(io.Writer) error) error {
			names, sums[name] = append(names, name), sum
			if write {
				var b bytes.Buffer
				if err := w(&b); err != nil {
					return err
				}
				data[name] = b.String()
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return names, sums, data
	}
	names, sums, data := backUp(true)
	if !slices.Equal(names, []string{"a b/c ü", "notes"}) || data["notes"] != "SNAPSHOT of notes" || data["a b/c ü"] != "SNAPSHOT of a b/c ü" {
		t.Errorf("backup: %v %v", names, data)
	}
	// each snapshot goes once read, and is made only when written
	if !slices.Equal(q.deleted, []string{"a b/c ü/snap-1", "notes/snap-2"}) {
		t.Errorf("snapshots left: %v", q.deleted)
	}
	_, again, _ := backUp(false)
	if again["notes"] != sums["notes"] || q.snapshots != 2 {
		t.Errorf("the same content, another sum: %v %v, %d snapshots", sums, again, q.snapshots)
	}
	// a point that changed, also on the second page, changes the sum: Qdrant
	// raises its version
	q.collections["notes"][1] = `{"id":2,"version":5,"vector":[0.3,0.5],"payload":{"t":"b"}}`
	if _, now, _ := backUp(false); now["notes"] == sums["notes"] || now["a b/c ü"] != sums["a b/c ü"] {
		t.Errorf("sums after a change: %v, before %v", now, sums)
	}
	// pages that missed a point: a sum of its own each time, so a snapshot
	q.hidden = 1
	_, one, _ := backUp(false)
	_, two, _ := backUp(false)
	if one["notes"] == two["notes"] {
		t.Errorf("a missed point, the same sum: %v", one)
	}
}

func TestQdrantRestore(t *testing.T) {
	q := &fakeQdrant{collections: map[string][]string{"keep": {`{"id":1}`}, "new": {`{"id":2}`}}}
	c, m, f := qdrantCourse(t, q)
	files := map[string]string{"keep": "/backups/x/snapshots/qdrant/keep.snapshot", "gone": "/backups/x/snapshots/qdrant/gone.snapshot"}
	if err := m.RestoreSnapshots(context.Background(), c, "qdrant", files); err != nil {
		t.Fatal(err)
	}
	// in the container, for Qdrant to read, then away again
	box := "kingo-pod-om-2027-qdrant"
	for i, coll := range []string{"gone", "keep"} {
		inside := fmt.Sprintf("/qdrant/snapshots/kingo-pod-%d.snapshot", i)
		if len(f.called("cp", files[coll], box+":"+inside)) != 1 || len(f.called("exec", box, "rm", "-f", inside)) != 1 {
			t.Errorf("%s: %v", coll, f.calls)
		}
		if !slices.Contains(q.recovered, coll+" file://"+inside+" snapshot") {
			t.Errorf("recovered: %v", q.recovered)
		}
	}
	// what the moment did not have goes
	if !slices.Equal(slices.Sorted(maps.Keys(q.collections)), []string{"gone", "keep"}) || !slices.Contains(q.deleted, "new") {
		t.Errorf("collections: %v, deleted %v", q.collections, q.deleted)
	}
	// anew: none stays
	if err := m.RestoreSnapshots(context.Background(), c, "qdrant", nil); err != nil || len(q.collections) != 0 {
		t.Errorf("anew: %v %v", err, q.collections)
	}
}

func TestQdrantHooks(t *testing.T) {
	c := Course{Name: "om-2027", Offset: 2028, On: []string{"n8n", "langflow", "qdrant"}, From: "2.0.0", Dir: t.TempDir()}
	var sec Secrets
	sec.App = map[string]map[string]string{"qdrant": {"api-key": "qk"}}
	a, _ := Lookup("qdrant")
	m := &Manager{TZ: "Asia/Seoul"}
	_, env := m.runArgs(c, a, sec, true, map[string]string{"qdrant": "10.89.3.14"})
	if !slices.Contains(env, "QDRANT__SERVICE__API_KEY=qk") || !slices.Contains(env, "QDRANT__TELEMETRY_DISABLED=true") {
		t.Errorf("env: %v", env)
	}
	access := AgentAccess(c, sec)
	if access.Env["QDRANT_URL"] != "http://127.0.0.1:8361" || access.Env["QDRANT_API_KEY"] != "qk" || !slices.Contains(access.Ports, 8361) {
		t.Errorf("the agent: %+v", access)
	}
	url := "http://kingo-pod-om-2027-qdrant:6333"
	creds := wantedCredentials(c, sec)
	if !slices.ContainsFunc(creds, func(x n8nCredential) bool {
		return x.Name == CredQdrant && x.Type == "qdrantApi" && x.Data["qdrantUrl"] == url && x.Data["apiKey"] == "qk"
	}) {
		t.Errorf("n8n's credentials: %+v", creds)
	}
	vars := wantedVariables(c, sec)
	if !slices.Contains(vars, langflowVariable{Name: "qdrant_url", Value: url, Type: "Generic"}) || !slices.Contains(vars, langflowVariable{Name: "qdrant", Value: "qk", Type: "Credential"}) {
		t.Errorf("Langflow's variables: %+v", vars)
	}
	if !slices.Contains(ssrfHosts(c), "kingo-pod-om-2027-qdrant") {
		t.Errorf("Langflow may not call Qdrant: %v", ssrfHosts(c))
	}
	if login, has := Login("qdrant", sec); !has || len(login) != 1 || login[0] != [2]string{"API key", "qk"} {
		t.Errorf("login: %v %v", login, has)
	}
	// a course without Qdrant: none of it
	c.On = []string{"n8n", "langflow"}
	if slices.ContainsFunc(wantedCredentials(c, sec), func(x n8nCredential) bool { return x.Name == CredQdrant }) ||
		slices.ContainsFunc(wantedVariables(c, sec), func(x langflowVariable) bool { return strings.HasPrefix(x.Name, "qdrant") }) ||
		slices.Contains(ssrfHosts(c), "kingo-pod-om-2027-qdrant") {
		t.Error("Qdrant's way in a course without it")
	}
	if _, has := Login("postgres", sec); has {
		t.Error("a login for PostgreSQL")
	}
}
