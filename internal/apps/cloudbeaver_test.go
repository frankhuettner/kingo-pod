package apps

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
	logins   int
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
		f.logins++
		creds, _ := req.Variables["c"].(map[string]any)
		sum := md5.Sum([]byte(f.password))
		if creds["user"] != CloudBeaverUser || creds["password"] != strings.ToUpper(hex.EncodeToString(sum[:])) {
			fail("User authentication failed:\nInvalid user credentials")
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

func TestCloudBeaverLogin(t *testing.T) {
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
	var said []string
	m := newManager(t, &fake{})
	m.Say = func(f string, a ...any) { said = append(said, fmt.Sprintf(f, a...)) }
	var sec Secrets
	sec.App = map[string]map[string]string{"cloudbeaver": {"password": "Kingo2-abc"}}
	ctx := context.Background()
	setUp := appHooks["cloudbeaver"].setUp
	if err := setUp(ctx, m, c, &sec, func() error { return nil }); err != nil || len(said) != 0 || cb.logins != 1 {
		t.Errorf("the right password: %v %v %d", err, said, cb.logins)
	}
	// once it worked, kp up does not ask again: CloudBeaver refuses logins
	// that come often
	if err := setUp(ctx, m, c, &sec, func() error { return nil }); err != nil || cb.logins != 1 {
		t.Errorf("again: %v, %d logins", err, cb.logins)
	}
	// a workspace with another password: kp up says the way out, and goes on
	sec.App["cloudbeaver"]["password"] = "Kingo2-other"
	if _, err := m.cloudBeaverLogin(ctx, c, sec); !errors.Is(err, ErrCloudBeaverLogin) {
		t.Errorf("another password: %v", err)
	}
	if err := setUp(ctx, m, c, &sec, func() error { return nil }); err != nil || len(said) != 1 || !strings.HasPrefix(said[0], "! CloudBeaver does not take the password") {
		t.Errorf("up: %v %v", err, said)
	}
}

// The connection classroom comes in at CloudBeaver's first start, from a
// file kingo-pod writes beside the secrets file and mounts read-only.
func TestCloudBeaverSources(t *testing.T) {
	c := Course{Name: "om-2027", Offset: 2028, On: []string{"cloudbeaver"}, From: "2.0.0", Dir: t.TempDir()}
	m := newManager(t, &fake{})
	var sec Secrets
	sec.Postgres.Student = "studentpw"
	sec.App = map[string]map[string]string{"cloudbeaver": {"password": "Kingo2-abc"}}
	a, _ := Lookup("cloudbeaver")
	if err := m.writeFiles(c, a, sec); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(filepath.Dir(m.Secrets), "om-2027-cloudbeaver", "initial-data-sources.conf")
	args, _ := m.runArgs(c, a, sec, true, map[string]string{"cloudbeaver": "10.89.3.15"})
	if !strings.Contains(strings.Join(args, " "), "-v "+file+":/opt/cloudbeaver/conf/initial-data-sources.conf:ro") {
		t.Errorf("args: %v", args)
	}
	data, err := os.ReadFile(file)
	var sources struct {
		Connections map[string]struct {
			Configuration map[string]string
		}
	}
	json.Unmarshal(data, &sources)
	conf := sources.Connections["classroom"].Configuration
	if err != nil || conf["host"] != "kingo-pod-om-2027-postgres" || conf["database"] != "classroom" || conf["user"] != "student" || conf["password"] != "studentpw" {
		t.Errorf("the file: %s %v", data, err)
	}
	fi, _ := os.Stat(file)
	dir, _ := os.Stat(filepath.Dir(file))
	if fi.Mode().Perm() != 0o644 || dir.Mode().Perm() != 0o700 {
		t.Errorf("modes: %v %v", fi.Mode(), dir.Mode())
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
