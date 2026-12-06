package apps

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeapps"
)

// withApps is a course with n8n and Langflow, both answering as the real
// ones do once Podman runs them, with a key of each kind: OpenRouter's for
// both apps, Anthropic's for n8n only. f is the Podman.
func withApps(t *testing.T) (c Course, f *fake, n8n *fakeapps.N8n, lf *fakeapps.Langflow) {
	c = postgresOnly(t)
	c.On = []string{"n8n", "langflow"}
	c.Keys = []Key{
		testKey("openrouter", "sk-or-v1-first", "n8n", "langflow"),
		testKey("anthropic", "sk-ant-api03-first", "n8n"),
	}
	n8n, lf = &fakeapps.N8n{}, &fakeapps.Langflow{}
	n, _ := Lookup("n8n")
	l, _ := Lookup("langflow")
	f = &fake{live: true, appSQL: map[string]func(string) string{"n8n": n8n.SQL}, apps: map[string]func() func(){
		c.Container("n8n"):      func() func() { return fakeapps.Serve(t, c.HostPort(n), n8n) },
		c.Container("langflow"): func() func() { return fakeapps.Serve(t, c.HostPort(l), lf) },
	}}
	return c, f, n8n, lf
}

func TestSetUp(t *testing.T) {
	c, f, n8n, lf := withApps(t)
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		t.Fatal(err)
	}

	// n8n: the account and two keys; the agent's cannot touch credentials
	if sec.N8n.Email != N8nEmail || !n8n.LogsIn(N8nEmail, sec.N8n.Password) {
		t.Errorf("login %q %q", sec.N8n.Email, sec.N8n.Password)
	}
	if !slices.Contains(n8n.Scopes(sec.N8n.KingoKey), "credential:create") {
		t.Errorf("kingo-pod's key: %v", n8n.Scopes(sec.N8n.KingoKey))
	}
	agent := n8n.Scopes(sec.N8n.AgentKey)
	for _, s := range fakeapps.Scopes {
		want := slices.Contains([]string{"credential:list", "credential:read", "workflow:create", "workflow:list", "workflow:read",
			"workflow:update", "workflow:activate", "execution:list", "execution:read", "execution:retry", "dataTable:create", "folder:create", "tag:create"}, s)
		if slices.Contains(agent, s) != want {
			t.Errorf("the agent's key: %s %v", s, want)
		}
	}

	// n8n: the credentials, each key only for its provider
	creds := map[string]fakeapps.Cred{}
	for _, cr := range n8n.Creds() {
		creds[cr.Name] = cr
	}
	if pg := creds[CredClassroom]; pg.Type != "postgres" || pg.Data["host"] != "postgres" || pg.Data["user"] != "student" ||
		pg.Data["password"] != sec.Postgres.Student || pg.Data["database"] != "classroom" {
		t.Errorf("classroom: %+v", pg)
	}
	for name, want := range map[string][3]string{
		CredOpenRouter: {"openRouterApi", "sk-or-v1-first", "openrouter.ai"},
		CredAnthropic:  {"anthropicApi", "sk-ant-api03-first", "api.anthropic.com"},
	} {
		cr := creds[name]
		if cr.Type != want[0] || cr.Data["apiKey"] != want[1] || cr.Data["allowedHttpRequestDomains"] != "domains" || cr.Data["allowedDomains"] != want[2] {
			t.Errorf("%s: %+v", name, cr)
		}
	}
	// a key of Langflow's of its own, only for Langflow's names (part 7a);
	// both keys with one token of Langflow's
	if got := lf.Called("GET /api/v1/auto_login"); got != 1 {
		t.Errorf("auto_login: %d times", got)
	}
	if cr := creds[CredLangflow]; cr.Type != "httpHeaderAuth" || cr.Data["name"] != "x-api-key" || cr.Data["value"] != sec.Langflow.N8nKey ||
		sec.Langflow.N8nKey == sec.Langflow.APIKey || !lf.HasKey(sec.Langflow.N8nKey) || cr.Data["allowedDomains"] != "langflow,kingo-pod-om-2027-langflow" {
		t.Errorf("%s: %+v", CredLangflow, cr)
	}
	if len(creds) != 4 {
		t.Errorf("credentials: %v", creds)
	}

	// Langflow: a key, and OpenRouter's key as a variable of the kind
	// Credential, also by the name of Workshop I's flows (part 7a)
	if !lf.HasKey(sec.Langflow.APIKey) {
		t.Errorf("Langflow's key %q", sec.Langflow.APIKey)
	}
	if vars := lf.Vars(); len(vars) != 2 || vars[0] != (fakeapps.Var{ID: vars[0].ID, Name: "openrouter", Type: "Credential", Value: "sk-or-v1-first"}) ||
		vars[1] != (fakeapps.Var{ID: vars[1].ID, Name: OpenRouterVariable, Type: "Credential", Value: "sk-or-v1-first"}) {
		t.Errorf("variables: %+v", vars)
	}
	if data, _ := os.ReadFile(m.Secrets); strings.Contains(string(data), "sk-or-v1-first") {
		t.Error("the project's key in the secrets file")
	}
}

func TestSetUpAgain(t *testing.T) {
	c, f, n8n, lf := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}

	// nothing changed: nothing made, nothing changed
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"POST /rest/login", "POST /rest/api-keys", "PATCH /api/v1/credentials/cred3"} {
		if got, want := n8n.Called(call), map[string]int{"POST /rest/login": 1, "POST /rest/api-keys": 2}[call]; got != want {
			t.Errorf("%s: %d times, want %d", call, got, want)
		}
	}
	// kingo's key and n8n's, the two names of the OpenRouter key
	if lf.Called("POST /api/v1/api_key/") != 2 || lf.Called("POST /api/v1/variables/") != 2 {
		t.Error("Langflow got something twice")
	}

	// a new key in the project: changed in place, where workflows find it
	c.Keys[0] = testKey("openrouter", "sk-or-v1-second", "n8n", "langflow")
	// a credential the student deleted: made anew
	n8n.DeleteCred(CredAnthropic)
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	creds := n8n.Creds()
	i := slices.IndexFunc(creds, func(cr fakeapps.Cred) bool { return cr.Name == CredOpenRouter })
	if i < 0 || creds[i].Data["apiKey"] != "sk-or-v1-second" || n8n.Called("PATCH /api/v1/credentials/"+creds[i].ID) != 1 {
		t.Errorf("openrouter: %+v", creds)
	}
	if !slices.ContainsFunc(creds, func(cr fakeapps.Cred) bool { return cr.Name == CredAnthropic }) {
		t.Error("anthropic not made anew")
	}
	if vars := lf.Vars(); vars[0].Value != "sk-or-v1-second" || lf.Called("PATCH /api/v1/variables/"+vars[0].ID) != 1 {
		t.Errorf("Langflow's variable: %+v", vars)
	}
}

// testKey is a key as kp gives it to the apps: its stamp, and the key
// itself only when an app gets it.
func testKey(kind, value string, apps ...string) Key {
	return Key{Kind: kind, Sum: "stamp-of-" + value, Apps: apps, Open: func(context.Context) (string, error) { return value, nil }}
}

// The key goes into an app only inside the request (part 7d): once for
// n8n and once for each of Langflow's names of it (langflowKinds); kp's
// opener asks Touch ID once for all. A second up opens nothing, since its
// stamp stands in for it in kingo's sums; a new key opens again; one that
// does not open (Touch ID cancelled) is skipped with a word, and the rest
// goes on.
func TestSetUpOpensKeysOnlyToSend(t *testing.T) {
	c, f, n8n, lf := withApps(t)
	opens := 0
	sealed := func(value string) Key {
		k := testKey("openrouter", value, "n8n", "langflow")
		k.Open = func(context.Context) (string, error) { opens++; return value, nil }
		return k
	}
	c.Keys = []Key{sealed("sk-or-v1-first")}
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	creds := n8n.Creds()
	i := slices.IndexFunc(creds, func(cr fakeapps.Cred) bool { return cr.Name == CredOpenRouter })
	if i < 0 || creds[i].Data["apiKey"] != "sk-or-v1-first" || lf.Vars()[0].Value != "sk-or-v1-first" || opens != 3 {
		t.Fatalf("%d opens; n8n %+v; Langflow %+v", opens, creds, lf.Vars())
	}
	if err := m.Up(ctx, c); err != nil || opens != 3 {
		t.Errorf("a second up: %v, %d opens", err, opens)
	}
	c.Keys = []Key{sealed("sk-or-v1-second")}
	if err := m.Up(ctx, c); err != nil || opens != 6 {
		t.Fatalf("a new key: %v, %d opens", err, opens)
	}
	creds = n8n.Creds()
	i = slices.IndexFunc(creds, func(cr fakeapps.Cred) bool { return cr.Name == CredOpenRouter })
	if creds[i].Data["apiKey"] != "sk-or-v1-second" || lf.Vars()[0].Value != "sk-or-v1-second" {
		t.Errorf("n8n %+v; Langflow %+v", creds, lf.Vars())
	}
	c.Keys = []Key{sealed("sk-or-v1-third"), testKey("anthropic", "sk-ant-api03-first", "n8n")}
	c.Keys[0].Open = func(context.Context) (string, error) { return "", keys.ErrCancelled }
	n8n.DeleteCred(CredAnthropic)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Up(ctx, c); err != nil {
		t.Fatalf("cancelled: %v", err)
	}
	if !slices.Contains(said, "! n8n did not get your openrouter key, because "+keys.ErrCancelled.Error()+". kp up asks again.") ||
		!slices.Contains(said, "! Langflow did not get your openrouter key, because "+keys.ErrCancelled.Error()+". kp up asks again.") {
		t.Errorf("said %q", said)
	}
	if !slices.ContainsFunc(n8n.Creds(), func(cr fakeapps.Cred) bool { return cr.Name == CredAnthropic }) {
		t.Error("the key after the one that did not open was not made")
	}
	c.Keys[0] = sealed("sk-or-v1-third") // the next up asks again
	if err := m.Up(ctx, c); err != nil || opens != 9 {
		t.Errorf("again: %v, %d opens", err, opens)
	}
	// a lasting error fails kp up; Ctrl-C stops it
	c.Keys = []Key{sealed("sk-or-v1-fourth")}
	c.Keys[0].Open = func(context.Context) (string, error) { return "", keys.ErrOtherMac }
	if err := m.Up(ctx, c); err == nil || !strings.Contains(err.Error(), keys.ErrOtherMac.Error()) {
		t.Errorf("another Mac: %v", err)
	}
	stopped, stop := context.WithCancel(ctx)
	c.Keys[0].Open = func(context.Context) (string, error) { stop(); return "", keys.ErrCancelled }
	if err := m.Up(stopped, c); err == nil {
		t.Error("Ctrl-C: kp up went on")
	}
}

// A variable of a key's name that the student made by hand as Generic
// (kingo 1.x's workbook: OPEN_ROUTER_API_KEY), whose value Langflow shows:
// kingo-pod makes it anew as a Credential (part 7a).
func TestLangflowVariableOfAnotherType(t *testing.T) {
	c, f, _, lf := withApps(t)
	lf.AddVar(OpenRouterVariable, "Generic", "sk-or-v1-by-hand")
	if err := newManager(t, f).Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	vars := lf.Vars()
	i := slices.IndexFunc(vars, func(v fakeapps.Var) bool { return v.Name == OpenRouterVariable })
	if i < 0 || vars[i].Type != "Credential" || vars[i].Value != "sk-or-v1-first" || lf.Called("DELETE /api/v1/variables/var1") != 1 {
		t.Errorf("variables: %+v", vars)
	}
}

// A Langflow that does not know n8n's key (made anew, or from an older
// backup) makes a new one, and n8n's credential Langflow (run flows) gets
// it in place; a course without n8n gets no such key (part 7a).
func TestLangflowKeyForN8n(t *testing.T) {
	c, f, n8n, lf := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	before, _ := LoadSecrets(m.Secrets)
	lf.ForgetKeys()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadSecrets(m.Secrets)
	creds := n8n.Creds()
	i := slices.IndexFunc(creds, func(cr fakeapps.Cred) bool { return cr.Name == CredLangflow })
	if after.Langflow.N8nKey == before.Langflow.N8nKey || !lf.HasKey(after.Langflow.N8nKey) || i < 0 ||
		creds[i].Data["value"] != after.Langflow.N8nKey || n8n.Called("PATCH /api/v1/credentials/"+creds[i].ID) != 1 {
		t.Errorf("n8n's key: %q, then %q; credentials %+v", before.Langflow.N8nKey, after.Langflow.N8nKey, creds)
	}

	c, f, _, lf = withApps(t)
	c.On = []string{"langflow"}
	m = newManager(t, f)
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if sec, _ := LoadSecrets(m.Secrets); sec.Langflow.N8nKey != "" || lf.Called("POST /api/v1/api_key/") != 1 {
		t.Errorf("a key for n8n without n8n: %q", sec.Langflow.N8nKey)
	}
}

// The secrets file is lost: kingo gives n8n's account a new password in
// n8n's database and makes new keys; n8n and Langflow keep their data.
func TestSetUpLostSecrets(t *testing.T) {
	c, f, n8n, _ := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	before, _ := LoadSecrets(m.Secrets)
	os.Remove(m.Secrets)
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadSecrets(m.Secrets)
	if after.N8n.Password == before.N8n.Password || !n8n.LogsIn(N8nEmail, after.N8n.Password) || n8n.LogsIn(N8nEmail, before.N8n.Password) {
		t.Errorf("n8n's login: %+v", after.N8n)
	}
	if !slices.Contains(n8n.Scopes(after.N8n.KingoKey), "credential:create") {
		t.Error("no new key for kingo-pod")
	}
	// the old keys are gone, so nobody can use them
	if n8n.Scopes(before.N8n.KingoKey) != nil || n8n.Scopes(before.N8n.AgentKey) != nil || len(n8n.Labels()) != 2 {
		t.Errorf("keys: %v", n8n.Labels())
	}
	// the password went through stdin, never on the command line
	for _, call := range f.calls {
		if strings.Contains(strings.Join(call, " "), "UPDATE") {
			t.Errorf("SQL on the command line: %v", call)
		}
	}
	// the credentials stayed, and got the new database password and
	// Langflow's new key for n8n
	creds := n8n.Creds()
	if len(creds) != 4 || creds[0].Data["password"] != after.Postgres.Student || creds[3].Data["value"] != after.Langflow.N8nKey {
		t.Errorf("credentials: %+v", creds)
	}
}

func TestWantedCredentials(t *testing.T) {
	c := Course{Name: "om-2027", Keys: []Key{
		testKey("openrouter", "sk-or-v1-x", "langflow"), // not for n8n
		testKey("groq", "gsk_x", "n8n"),                 // a kind n8n has no type for here
	}}
	got := wantedCredentials(c, Secrets{})
	if len(got) != 1 || got[0].Name != CredClassroom {
		t.Errorf("%+v", got)
	}
}

// kingo stops after n8n made the account: the password is in the file
// already, so the next start logs in with it.
func TestSetUpHalfway(t *testing.T) {
	c, f, n8n, _ := withApps(t)
	m := newManager(t, f)
	n8n.NoKeys = true
	if err := m.Up(context.Background(), c); err == nil {
		t.Fatal("no error")
	}
	sec, _ := LoadSecrets(m.Secrets)
	if !n8n.LogsIn(N8nEmail, sec.N8n.Password) {
		t.Fatalf("the password n8n has is not in the file: %+v", sec.N8n)
	}
	n8n.NoKeys = false
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if again, _ := LoadSecrets(m.Secrets); again.N8n.Password != sec.N8n.Password || again.N8n.KingoKey == "" {
		t.Errorf("not logged in with it: %+v", again.N8n)
	}
}

func TestStates(t *testing.T) {
	c, _, n8n, _ := withApps(t)
	n, _ := Lookup("n8n")
	fakeapps.Serve(t, c.HostPort(n), n8n)
	ps := func(name, state string) string {
		return `{"Names":["` + c.Container(name) + `"],"State":"` + state + `","Labels":{"io.kp.course":"om-2027"}}`
	}
	// PostgreSQL runs, n8n runs and answers, Langflow runs but does not answer yet
	m := newManager(t, &fake{ps: "[" + ps("postgres", "running") + "," + ps("n8n", "running") + "," + ps("langflow", "running") + "]"})
	got, err := m.States(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, s := range got {
		states = append(states, s.Name+" "+s.State)
	}
	if want := []string{"postgres runs", "n8n runs", "langflow starting", "n8n-runners not made yet"}; !slices.Equal(states, want) {
		t.Errorf("%v, want %v", states, want)
	}
	m = newManager(t, &fake{ps: "[" + ps("postgres", "exited") + "]"})
	got, _ = m.States(context.Background(), c)
	if got[0].State != "stopped" || got[1].State != "not made yet" || got[1].Port != c.HostPort(n) {
		t.Errorf("%+v", got)
	}
}

func TestResetLogin(t *testing.T) {
	c, f, n8n, _ := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	before, _ := LoadSecrets(m.Secrets)
	login, err := m.ResetLogin(ctx, c, "n8n")
	email, pw := "", ""
	if len(login) == 2 {
		email, pw = login[0][1], login[1][1]
	}
	if err != nil || email != N8nEmail || pw == before.N8n.Password || !n8n.LogsIn(email, pw) {
		t.Errorf("%q %q %v", email, pw, err)
	}
	if after, _ := LoadSecrets(m.Secrets); after.N8n.Password != pw || after.N8n.KingoKey != before.N8n.KingoKey {
		t.Errorf("the file: %+v", after.N8n)
	}
	// without PostgreSQL running
	m.Podman = &fake{ps: "[]"}
	if _, err := m.ResetLogin(ctx, c, "n8n"); err == nil || err.Error() != "the apps are not running. Start them first with: kp up" {
		t.Errorf("got %v", err)
	}
}

func TestRestart(t *testing.T) {
	c, f, _, _ := withApps(t)
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.Restart(context.Background(), c, "n8n"); err != nil {
		t.Fatal(err)
	}
	if len(f.called("restart", "-t", "10", c.Container("n8n"))) != 1 || len(said) != 1 || !strings.HasPrefix(said[0], "✓ n8n is running at http://localhost:") {
		t.Errorf("%v %v", f.calls, said)
	}

	// a link the agent put in place of files-for-apps/ goes first: Podman
	// would mount what it points to (code review of step 4)
	dir := filepath.Join(c.Dir, FilesForApps)
	os.RemoveAll(dir)
	os.Symlink(t.TempDir(), dir)
	if err := m.Restart(context.Background(), c, "langflow"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		t.Errorf("files-for-apps after a restart: %v", err)
	}

	// PostgreSQL: it answers first, then the apps on it start again
	f.calls = nil
	if err := m.Restart(context.Background(), c, "postgres"); err != nil {
		t.Fatal(err)
	}
	if len(f.called("exec", c.Container("postgres"), "pg_isready")) == 0 ||
		len(f.called("restart", "-t", "10", c.Container("n8n"))) != 1 || len(f.called("restart", "-t", "30", c.Container("langflow"))) != 1 {
		t.Errorf("restart of PostgreSQL: %v", f.calls)
	}
}

// PostgreSQL made anew under running apps: they start again, so that they
// do not keep a connection to the one that went (CI run 47006015644); a
// second start changes nothing.
func TestUpRestartsAppsOnANewPostgres(t *testing.T) {
	c, f, _, _ := withApps(t)
	m := newManager(t, f)
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.Run(context.Background(), nil, io.Discard, io.Discard, "rm", "-f", "-t", "10", c.Container("postgres"))
	f.calls = nil
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	for app, seconds := range map[string]string{"n8n": "10", "langflow": "30"} {
		if len(f.called("restart", "-t", seconds, c.Container(app))) != 1 {
			t.Errorf("%s: %v", app, f.calls)
		}
	}
	f.calls = nil
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(f.called("restart")) != 0 {
		t.Errorf("a second start: %v", f.calls)
	}
}

// n8n answers 503 for a moment after its PostgreSQL was made anew, though
// it said it was ready: kingo asks again (CI run 46815551971).
func TestSetUpWhileTheDatabaseComesBack(t *testing.T) {
	c, f, n8n, _ := withApps(t)
	m := newManager(t, f)
	n8n.NotReady = 3
	if err := m.Up(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if sec, _ := LoadSecrets(m.Secrets); sec.N8n.AgentKey == "" {
		t.Error("no key for the agent")
	}
	// it gives up in time; kingo's key, which n8n did not refuse, stays,
	// and the agent's too (code review of step 4)
	defer func(d time.Duration) { unavailable = d }(unavailable)
	unavailable = 0
	n8n.NotReady = 1 // only the first request
	before, _ := LoadSecrets(m.Secrets)
	made := n8n.Called("POST /rest/api-keys")
	if err := m.Up(context.Background(), c); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("up: %v", err)
	}
	if after, _ := LoadSecrets(m.Secrets); after.N8n.AgentKey != before.N8n.AgentKey || n8n.Called("POST /rest/api-keys") != made {
		t.Error("new keys, though n8n only did not answer")
	}
	n8n.NotReady = 1000
	sec, _ := LoadSecrets(m.Secrets)
	sec.N8n.KingoKey = ""
	SaveSecrets(m.Secrets, sec)
	if err := m.Up(context.Background(), c); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("up: %v", err)
	}
}

// An n8n of rc.12 has kingo's credentials by their short names, with
// kingo's notes under those names: kp up renames them in place, with
// their IDs, so that workflows keep them, makes no second one, and moves
// the notes. A credential of the student's under a short name, without
// kingo's note, stays as it is (Frank, 5 Dec 2026: "App und Zweck").
func TestSetUpRenamesTheCredentialsOfBefore(t *testing.T) {
	c, f, n8n, _ := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	ids := func() map[string]string {
		out := map[string]string{}
		for _, cr := range n8n.Creds() {
			out[cr.Name] = cr.ID
		}
		return out
	}
	before := ids()
	// as rc.12 left them: short names, and its notes of them by those names
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range wantedCredentials(c, sec) {
		for was, now := range credentialWas {
			if now == want.Name {
				n8n.RenameCred(now, was)
				delete(sec.Sums, slot("n8n", now))
				want.Name = was
				sec.Sums[slot("n8n", was)] = sumOf(want)
			}
		}
	}
	if err := SaveSecrets(m.Secrets, sec); err != nil {
		t.Fatal(err)
	}
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if after := ids(); !maps.Equal(after, before) {
		t.Errorf("credentials now: %v, before %v", after, before)
	}
	if sec, _ := LoadSecrets(m.Secrets); sec.Sums[slot("n8n", "classroom")] != "" || sec.Sums[slot("n8n", CredClassroom)] == "" {
		t.Errorf("kingo's notes: %v", sec.Sums)
	}
	// a third up changes nothing
	patched := n8n.Called("PATCH /api/v1/credentials/" + before[CredClassroom])
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n8n.Called("PATCH /api/v1/credentials/"+before[CredClassroom]) != patched {
		t.Error("renamed again")
	}

	// the student's own "classroom", which kingo never noted: kingo makes
	// its own beside it and leaves it alone
	n8n.RenameCred(CredClassroom, "classroom")
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if after := ids(); after["classroom"] != before[CredClassroom] || after[CredClassroom] == "" || after[CredClassroom] == before[CredClassroom] {
		t.Errorf("the student's classroom: %v", after)
	}
}
