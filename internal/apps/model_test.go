package apps

import (
	"context"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// withRows makes the table PostgreSQL, n8n, Langflow and rows, and puts
// their images in the set 2.0.0, for one test (plan of step 6, part 6-0:
// the model before the apps). The first three rows never move, for their
// addresses; the rows after them change with each app to come.
func withRows(t *testing.T, rows ...App) {
	t.Helper()
	oldTable, oldSet := table, maps.Clone(sets["2.0.0"])
	table = append(slices.Clone(table[:3]), rows...)
	for _, a := range rows {
		sets["2.0.0"][a.Name] = Image{Repo: "docker.io/example/" + a.Name, Tag: "1", Digest: "sha256:" + strings.Repeat("a", 64)}
	}
	t.Cleanup(func() { table, sets["2.0.0"] = oldTable, oldSet })
}

// vectorsRow is an app with a port and a volume, but no database.
var vectorsRow = App{Name: "vectors", Label: "Vectors", Port: 6333, Health: "/readyz", Data: "/storage", Memory: 128}

// runnerRow is the row of n8n's runners, a sidecar without port or volume.
func runnerRow(t *testing.T) App {
	t.Helper()
	a, ok := Lookup("n8n-runners")
	if !ok {
		t.Fatal("no n8n-runners")
	}
	return a
}

func TestSidecar(t *testing.T) {
	runner := runnerRow(t)
	withRows(t, runner, vectorsRow)
	c := testCourse(t)
	if got := Choosable("2.0.0"); !slices.Equal(got, []string{"n8n", "langflow", "vectors"}) {
		t.Errorf("Choosable: %v", got)
	}
	names := func(c Course) []string {
		var out []string
		for _, a := range c.Apps() {
			out = append(out, a.Name)
		}
		return out
	}
	if got := names(c); !slices.Equal(got, []string{"postgres", "n8n", "langflow", "n8n-runners"}) {
		t.Errorf("Apps: %v", got)
	}
	// without n8n, no runner; in a set without it, neither
	if got := names(Course{On: []string{"langflow"}, From: "2.0.0"}); slices.Contains(got, "n8n-runners") {
		t.Errorf("a runner without n8n: %v", got)
	}
	delete(sets["2.0.0"], "n8n-runners")
	if got := names(c); slices.Contains(got, "n8n-runners") {
		t.Errorf("a runner the set does not have: %v", got)
	}
	sets["2.0.0"]["n8n-runners"] = Image{Repo: "docker.io/example/n8n-runners", Digest: "sha256:" + strings.Repeat("a", 64)}

	ips := map[string]string{"postgres": "10.89.3.10", "n8n": "10.89.3.11", "langflow": "10.89.3.12", "n8n-runners": "10.89.3.13"}
	var sec Secrets
	args, _ := (&Manager{}).runArgs(c, runner, sec, true, ips)
	line := strings.Join(args, " ")
	if strings.Contains(line, " -p ") || strings.Contains(line, " -v ") || strings.Contains(line, "--userns") {
		t.Errorf("a runner publishes nothing and keeps no volume: %s", line)
	}
	if !strings.Contains(line, "--add-host kingo-pod-abp-fmba-2027-n8n:10.89.3.11") || !strings.Contains(line, "--ip 10.89.3.13") {
		t.Errorf("the runner finds n8n: %s", line)
	}
	// the others stay as they were: the sidecar is in nobody's /etc/hosts
	for _, a := range c.Apps() {
		if a.Name == "n8n-runners" {
			continue
		}
		args, _ := (&Manager{}).runArgs(c, a, sec, true, ips)
		if strings.Contains(strings.Join(args, " "), "n8n-runners") {
			t.Errorf("%s knows the runner: %v", a.Name, args)
		}
	}
	if c.HostPort(runner) != 0 || slices.Contains(Ports(0), 0) {
		t.Errorf("a port for the runner: %d %v", c.HostPort(runner), Ports(0))
	}
	var dbs []string
	for _, d := range c.Databases() {
		dbs = append(dbs, d.Name)
	}
	if !slices.Equal(dbs, []string{"classroom", "n8n", "langflow"}) {
		t.Errorf("Databases: %v", dbs)
	}
	if MachineMemory(c) != 2048+512+1536+512 {
		t.Errorf("MachineMemory: %d", MachineMemory(c))
	}
	if got := KeyApps("2.0.0"); !slices.Equal(got, []string{"n8n", "langflow"}) {
		t.Errorf("KeyApps: %v", got)
	}
}

func TestSidecarStops(t *testing.T) {
	pollEvery, stoppedEvery = time.Millisecond, time.Millisecond
	defer func() { pollEvery, stoppedEvery = 500*time.Millisecond, 5*time.Second }()
	c := postgresOnly(t)
	runner := runnerRow(t)
	var said []string
	m := newManager(t, &fake{stopped: true})
	m.HTTP, m.Wait = &http.Client{}, time.Minute
	m.Say = func(f string, a ...any) { said = append(said, f) }
	err := m.waitFor(context.Background(), c, []App{runner}, true)
	if err == nil || err.Error() != "n8n code runner stopped right after the start. See why with: kp logs n8n-runners" {
		t.Errorf("stopped: %v", err)
	}
	m = newManager(t, &fake{})
	m.HTTP, m.Wait = &http.Client{}, time.Minute
	m.Say = func(f string, a ...any) { said = append(said, f) }
	if err := m.waitFor(context.Background(), c, []App{runner}, true); err != nil || !slices.Contains(said, "✓ %s is running") {
		t.Errorf("runs: %v %q", err, said)
	}
}

func TestNetworkFitsTheTable(t *testing.T) {
	runner := runnerRow(t)
	withRows(t, runner, vectorsRow)
	c := testCourse(t)
	for out, want := range map[string]string{
		"10.89.3.0/24 ": "10.89.3.13 10.89.3.14",
		// .10 to .14 and one after, in 16 addresses: fits
		"10.89.3.0/28 ": "10.89.3.13 10.89.3.14",
		// eight addresses: .10 is not even in it
		"10.89.3.0/29 ": "",
	} {
		m := newManager(t, &fake{inspect: out})
		ips, err := m.network(context.Background(), c)
		got := ""
		if err == nil {
			got = ips["n8n-runners"] + " " + ips["vectors"]
		}
		if got != want {
			t.Errorf("%q: %q %v", out, got, err)
		}
	}
	// .10 to .15, and .16 would be past the /28
	withRows(t, runner, vectorsRow, App{Name: "one-more", Label: "One more", Port: 1234, Data: "/d"})
	m := newManager(t, &fake{inspect: "10.89.3.0/28 "})
	if _, err := m.network(context.Background(), c); err == nil {
		t.Error("six apps in a /28")
	}
}

func TestHooksForEveryApp(t *testing.T) {
	for _, a := range table {
		if _, ok := appHooks[a.Name]; !ok {
			t.Errorf("%s has no hooks", a.Name)
		}
	}
	for name := range appHooks {
		if _, ok := Lookup(name); !ok {
			t.Errorf("hooks for %s, which is not in the table", name)
		}
	}
}

func TestAgentAccess(t *testing.T) {
	c := testCourse(t)
	var sec Secrets
	if a := AgentAccess(c, sec); len(a.Env) != 0 || len(a.Ports) != 0 {
		t.Errorf("before kp up: %+v", a)
	}
	sec.Postgres.Agent, sec.N8n.AgentKey = "agentpw", "agentkey"
	a := AgentAccess(c, sec)
	if !slices.Equal(a.Ports, []int{7460, 7706}) {
		t.Errorf("ports: %v", a.Ports)
	}
	for k, v := range map[string]string{"PGHOST": "127.0.0.1", "PGPORT": "7460", "PGUSER": "agent", "PGDATABASE": "classroom",
		"PGPASSWORD": "agentpw", "N8N_BASE_URL": "http://127.0.0.1:7706", "N8N_API_KEY": "agentkey"} {
		if a.Env[k] != v {
			t.Errorf("%s = %q, want %q", k, a.Env[k], v)
		}
	}
	if _, ok := a.Env["LANGFLOW_API_KEY"]; ok {
		t.Error("Langflow without its key")
	}
}

func TestAppSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.toml")
	// a file of rc.11, without [app]
	old := "[postgres]\nkingo = 'k'\nn8n = 'n'\nlangflow = 'l'\nstudent = 's'\nagent = 'a'\n\n[n8n]\nemail = 'e'\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := EnsureSecrets(path)
	if err != nil {
		t.Fatal(err)
	}
	token := s.Get("n8n-runners", "auth-token")
	if s.Postgres.Kingo != "k" || s.N8n.Email != "e" || len(token) != 32 {
		t.Errorf("secrets: %+v", s)
	}
	if s.Named()["the token between n8n and its runners"] != token {
		t.Errorf("Named: %v", s.Named())
	}
	again, err := EnsureSecrets(path)
	if err != nil || again.Get("n8n-runners", "auth-token") != token {
		t.Errorf("a second time: %v", err)
	}
	data, _ := os.ReadFile(path)
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil || raw["app"] == nil {
		t.Errorf("file: %s %v", data, err)
	}
	// every name the leak check shows is one
	names := map[string]bool{}
	for _, a := range table {
		for _, x := range a.Secrets {
			if names[x.Named] {
				t.Errorf("two secrets named %q", x.Named)
			}
			names[x.Named] = true
		}
	}
}
