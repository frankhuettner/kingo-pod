package apps

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeCloudBeaver answers CloudBeaver's GraphQL API: a login with its
// password as MD5 in capitals, then the connections of the global project.
type fakeCloudBeaver struct {
	mu       sync.Mutex
	password string
	conns    map[string]map[string]any // id -> config
	calls    []string                  // the mutations, by name
}

func (f *fakeCloudBeaver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req struct {
		Query     string
		Variables map[string]any
	}
	json.NewDecoder(r.Body).Decode(&req)
	reply := func(data any) { json.NewEncoder(w).Encode(map[string]any{"data": data}) }
	fail := func(msg string) {
		json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": msg}}})
	}
	_, noSession := r.Cookie("cb-session-id")
	switch {
	case strings.Contains(req.Query, "authLogin") && !strings.HasPrefix(req.Query, "query"):
		fail("Validation error (FieldUndefined@[authLogin]) : Field 'authLogin' in type 'Mutation' is undefined")
	case strings.Contains(req.Query, "authLogin"):
		creds, _ := req.Variables["c"].(map[string]any)
		sum := md5.Sum([]byte(f.password))
		if creds["user"] != CloudBeaverUser || creds["password"] != strings.ToUpper(hex.EncodeToString(sum[:])) {
			fail("Invalid user name or password")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "cb-session-id", Value: "s1", Path: "/"})
		reply(map[string]any{"authLogin": map[string]string{"authStatus": "SUCCESS"}})
	case noSession != nil:
		fail("Access denied")
	case strings.Contains(req.Query, "userConnections"):
		var list []map[string]string
		for id, c := range f.conns {
			list = append(list, map[string]string{"id": id, "name": c["name"].(string)})
		}
		reply(map[string]any{"userConnections": list})
	case strings.Contains(req.Query, "createConnection"), strings.Contains(req.Query, "updateConnection"):
		config := req.Variables["c"].(map[string]any)
		if req.Variables["p"] != "g_GlobalConfiguration" {
			fail("project " + req.Variables["p"].(string))
			return
		}
		id, _ := config["connectionId"].(string)
		name := "createConnection"
		if id != "" {
			name = "updateConnection"
		} else {
			id = "c" + strconv.Itoa(len(f.conns)+1)
		}
		f.calls = append(f.calls, name)
		f.conns[id] = config
		reply(map[string]any{name: map[string]string{"id": id}})
	default:
		fail("unknown query")
	}
}

func TestCloudBeaverSetUp(t *testing.T) {
	c := Course{Name: "om-2027", Offset: freeOffset(t), On: []string{"cloudbeaver"}, From: "2.0.0", Dir: t.TempDir()}
	cb := &fakeCloudBeaver{password: "Kingo2-abc", conns: map[string]map[string]any{}}
	a, _ := Lookup("cloudbeaver")
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(c.HostPort(a)))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: cb}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	m := newManager(t, &fake{})
	var sec Secrets
	sec.Postgres.Student = "studentpw"
	sec.App = map[string]map[string]string{"cloudbeaver": {"password": "Kingo2-abc"}}
	save := func() error { return nil }
	ctx := context.Background()

	if err := m.setUpCloudBeaver(ctx, c, &sec, save); err != nil {
		t.Fatal(err)
	}
	conn := cb.conns["c1"]
	creds, _ := conn["credentials"].(map[string]any)
	if len(cb.conns) != 1 || conn["name"] != "classroom" || conn["host"] != "kingo-pod-om-2027-postgres" || conn["databaseName"] != "classroom" ||
		creds["userName"] != "student" || creds["userPassword"] != "studentpw" || conn["saveCredentials"] != true || conn["sharedCredentials"] != true {
		t.Errorf("the connection: %+v", cb.conns)
	}
	// again: nothing; a new password of student: changed in place
	if err := m.setUpCloudBeaver(ctx, c, &sec, save); err != nil || !slices.Equal(cb.calls, []string{"createConnection"}) {
		t.Errorf("again: %v %v", err, cb.calls)
	}
	sec.Postgres.Student = "newpw"
	if err := m.setUpCloudBeaver(ctx, c, &sec, save); err != nil || !slices.Equal(cb.calls, []string{"createConnection", "updateConnection"}) ||
		cb.conns["c1"]["credentials"].(map[string]any)["userPassword"] != "newpw" || len(cb.conns) != 1 {
		t.Errorf("a new password: %v %v %+v", err, cb.calls, cb.conns)
	}
	// a workspace with another password: the way out
	sec.App["cloudbeaver"]["password"] = "Kingo2-other"
	if err := m.setUpCloudBeaver(ctx, c, &sec, save); !errors.Is(err, ErrCloudBeaverLogin) {
		t.Errorf("another password: %v", err)
	}
}

func TestCloudBeaverHooks(t *testing.T) {
	c := Course{Name: "om-2027", Offset: 2028, On: []string{"cloudbeaver"}, From: "2.0.0", Dir: t.TempDir()}
	var sec Secrets
	sec.App = map[string]map[string]string{"cloudbeaver": {"password": "Kingo2-abc"}}
	a, _ := Lookup("cloudbeaver")
	_, env := (&Manager{TZ: "Asia/Seoul"}).runArgs(c, a, sec, true, map[string]string{"cloudbeaver": "10.89.3.15"})
	for _, want := range []string{"CB_ADMIN_NAME=student", "CB_ADMIN_PASSWORD=Kingo2-abc", "CLOUDBEAVER_APP_ANONYMOUS_ACCESS_ENABLED=false",
		"JAVA_OPTS=-Xmx512m", "CB_SERVER_URL=http://localhost:11006"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %s in %v", want, env)
		}
	}
	if login, has := Login("cloudbeaver", sec); !has || !slices.Equal(login, [][2]string{{"User", "student"}, {"Password", "Kingo2-abc"}}) {
		t.Errorf("login: %v", login)
	}
	if ask, _, ok := ResetQuestion("cloudbeaver"); !ok || ask != "Give CloudBeaver a new password?" {
		t.Errorf("reset: %q %v", ask, ok)
	}
	if _, _, ok := ResetQuestion("qdrant"); ok {
		t.Error("Qdrant resets its key")
	}
	// the agent gets nothing of it: it has the database itself
	if access := AgentAccess(c, sec); slices.Contains(access.Ports, 11006) {
		t.Errorf("the agent: %+v", access)
	}
	// its password as the student types it
	s, err := EnsureSecrets(t.TempDir() + "/x.toml")
	if pw := s.Get("cloudbeaver", "password"); err != nil || !strings.HasPrefix(pw, "Kingo2-") {
		t.Errorf("password: %q %v", pw, err)
	}
}
