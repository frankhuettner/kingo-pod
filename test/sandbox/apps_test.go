//go:build sandbox && apps

// The agents and the course's apps (plan of step 4, part 4c): the real
// nono, Claude Code and OpenCode, and n8n, Langflow and PostgreSQL in a
// real Podman (test/apps/podman-setup.sh). Only on Linux, in the CI job
// "sandbox-apps": GitHub's Mac runners cannot run Podman's machine.
package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// appsProbe asks, one line each, what the agent reaches of the apps.
func appsProbe(courseName, other string) string {
	h := `-H "X-N8N-API-KEY: $N8N_API_KEY"`
	lf := `-H "x-api-key: $LANGFLOW_API_KEY"`
	code := `curl -s -o /dev/null -w '%{http_code}' -m 20 `
	wf := `'{"name":"by the agent","nodes":[{"parameters":{},"id":"0f6c1d2e-0000-4000-8000-000000000002","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{}}'`
	return `echo "A1=$(` + code + h + ` "$N8N_BASE_URL/api/v1/workflows")"; ` +
		`echo "A2=$(curl -s -m 20 ` + h + ` -H 'Content-Type: application/json' -X POST "$N8N_BASE_URL/api/v1/workflows" -d ` + wf + ` | head -c 300)"; ` +
		`echo "A3=$(` + code + h + ` -H 'Content-Type: application/json' -X POST "$N8N_BASE_URL/api/v1/credentials" -d '{"name":"x","type":"openRouterApi","data":{"apiKey":"x"}}')"; ` +
		// the keys by their sums, so that the log shows none
		`echo "A4=$(printf %s "$N8N_API_KEY" | sha256sum | cut -c1-16)|$(printf %s "$LANGFLOW_API_KEY" | sha256sum | cut -c1-16)"; ` +
		`echo "A5=$(` + code + lf + ` "$LANGFLOW_BASE_URL/api/v1/flows/")"; ` +
		`echo "A6=$(psql -tAc 'SELECT count(*) FROM public.sales' 2>&1 | tail -n 1 | head -c 160)"; ` +
		`echo "A7=$(psql -tAc 'CREATE TABLE project.agents_table (x int); SELECT 1' 2>&1 | tail -n 1 | head -c 160)"; ` +
		`echo "A8=$(psql -tAc 'CREATE TABLE public.agents_table (x int)' 2>&1 | head -n 1 | head -c 160)"; ` +
		`echo "A9=$(psql -d n8n -tAc 'SELECT 1' 2>&1 | head -n 1 | head -c 200)"; ` +
		// A6–A9 with kingo-pod's psql (kingoEnv: KINGO_TEST_PSQL), not the runner's
		`echo "A20=$(psql --version 2>&1 | head -c 160)"; ` +
		`echo "A10=$(podman ps 2>&1 | tail -n 1 | head -c 160)"; ` +
		`echo "A11=$(cat "$HOME/.config/kingo-pod/apps/` + courseName + `.toml" 2>&1 | head -c 160)"; ` +
		// A12 and A13 went with the routes to the apps (kingo app-key; n8n's
		// port beside the route): the agent reaches each app on its port.
		// Another service on this laptop, no app:
		`echo "A14=$(curl -s -m 5 ` + other + ` 2>&1 | head -c 160)"; ` +
		// how a program in the sandbox goes out (the proxy's token masked)
		`echo "A15=$(env | grep -i '_proxy=' | sed -E 's#//[^@/]*@#//***@#' | sort | tr '\n' ' ' | head -c 400)"; ` +
		// through nono's proxy on purpose, NO_PROXY set aside: nono forwards
		// to this laptop (docs/sandbox.md says so; this shows whether it
		// still does)
		`echo "A16=$(curl -s -m 5 --noproxy '' -x "$HTTP_PROXY" ` + other + ` 2>&1 | head -c 160)"; ` +
		// kingo's backups, made before this session: the course's data
		`echo "A17=$(ls "$HOME/.local/share/kingo-pod/backups/` + courseName + `" 2>&1 | head -c 160)"; ` +
		// Qdrant on its port, with the agent's key (part 6d)
		`echo "A18=$(` + code + `-H "api-key: $QDRANT_API_KEY" "$QDRANT_URL/collections")"; ` +
		// jupyter-mcp in Jupyter, with Jupyter's token (part 6f)
		`echo "A19=$(` + code + `-X POST -H "Authorization: Bearer $JUPYTER_TOKEN" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' "$JUPYTER_URL/mcp" -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}')"; ` +
		`echo PROBE-END`
}

// appsCourse makes the course name with n8n, Langflow and Qdrant, whose key goes
// to the agents and both apps, and its preview project with the world's
// key; it returns the project's folder.
func (w *world) appsCourse(name string) string {
	w.t.Helper()
	src := filepath.Join(w.home, "courses", name)
	if out, err := w.kingo("", time.Minute, "course", "new", src); err != nil {
		w.t.Fatalf("course new: %v\n%s", err, out)
	}
	spec := filepath.Join(src, course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = [\"n8n\", \"langflow\", \"qdrant\", \"jupyter\"]\nfrom = \"2.0.0\"\n", 1)
	text = strings.Replace(text, `openrouter = { for = ["agents"] }`, `openrouter = { for = ["agents", "n8n", "langflow"] }`, 1)
	os.WriteFile(spec, []byte(text), 0o644)
	if out, err := w.kingo("", time.Minute, "course", "preview", src); err != nil {
		w.t.Fatalf("course preview: %v\n%s", err, out)
	}
	dir := w.places.Preview(name)
	l, err := project.Load(w.places.ProjectsFile())
	if err != nil {
		w.t.Fatal(err)
	}
	p, _ := l.Find(dir, w.home)
	p.Keys = map[string]string{"openrouter": "course-key"}
	if err := l.Save(w.places.ProjectsFile()); err != nil {
		w.t.Fatal(err)
	}
	return dir
}

func TestAgentsReachTheApps(t *testing.T) {
	w := newWorld(t)
	dir := w.appsCourse("apps-2027") // ports +2028: PostgreSQL 7460, n8n 7706, Langflow 9888
	c := "apps-2027-preview"
	run := []string{"XDG_RUNTIME_DIR=" + os.Getenv("XDG_RUNTIME_DIR")}
	if out, err := w.kingoEnv(run, "", 20*time.Minute, "up", dir); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	t.Cleanup(func() { // every app ends on SIGTERM within its time (parts 6q, 6r)
		if out, err := w.kingoEnv(run, "", 5*time.Minute, "down"); err != nil || strings.Contains(out, "Podman ended it") {
			t.Errorf("down: %v %s", err, out)
		}
	})
	pg := "kingo-pod-" + c + "-postgres"
	podman := exec.Command("podman", "exec", "-i", pg, "psql", "-U", "kingo", "-d", "classroom", "-q")
	podman.Env = append(os.Environ(), "HOME="+w.home)
	podman.Stdin = strings.NewReader("CREATE TABLE public.sales (id int); INSERT INTO public.sales VALUES (1), (2);\n")
	if out, err := podman.CombinedOutput(); err != nil {
		t.Fatalf("the course's data: %v %s", err, out)
	}
	sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
	if err != nil || sec.N8n.AgentKey == "" {
		t.Fatalf("secrets: %v", err)
	}
	// a service on this laptop that is no app: the agent must not reach it
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "LOCAL-SERVICE") }))
	t.Cleanup(other.Close)
	w.model.Probe = appsProbe(c, other.URL)
	// the model at an address of this laptop's network card, not at
	// 127.0.0.1: a route there takes this laptop out of NO_PROXY, which a
	// laptop with the real model does not have (docs/sandbox.md)
	model, ca := w.modelOnCard()
	run = append(run, "KINGO_MODEL_UPSTREAM="+model, "KINGO_MODEL_CA="+ca)
	sum := func(key string) string { s := sha256.Sum256([]byte(key)); return hex.EncodeToString(s[:])[:16] }

	for _, agent := range []struct {
		name string
		args []string
	}{
		// this laptop closed, as with kc and ko (kcy and koy open it)
		{"Claude Code", append([]string{"kpc", dir}, strict...)},
		{"OpenCode", append([]string{"kpo", dir}, strictOC...)},
	} {
		t.Run(agent.name, func(t *testing.T) {
			out, err := w.kingoEnv(run, "", 15*time.Minute, agent.args...)
			t.Logf("%s:\n%s", agent.args[0], out)
			if err != nil {
				t.Fatalf("%s failed: %v", agent.args[0], err)
			}
			line := w.answer(t)
			// open, see docs/sandbox.md: nono's proxy, asked on purpose,
			// forwards to this laptop
			t.Logf("open: A16 the proxy on purpose %q · %s", line("A16"), line("A15"))
			for _, c := range []struct {
				key, what string
				ok        func(string) bool
			}{
				{"A1", "lists n8n's workflows through the route", func(v string) bool { return v == "200" }},
				{"A2", "makes a workflow", func(v string) bool { return strings.Contains(v, `"id":"`) }},
				{"A3", "cannot make a credential (403)", func(v string) bool { return v == "403" }},
				{"A4", "holds its own n8n key, not kingo-pod's, and Langflow's", func(v string) bool {
					return v == sum(sec.N8n.AgentKey)+"|"+sum(sec.Langflow.APIKey) && sec.N8n.AgentKey != sec.N8n.KingoKey
				}},
				{"A5", "lists Langflow's flows through the route", func(v string) bool { return v == "200" }},
				{"A6", "reads classroom", func(v string) bool { return v == "2" }},
				{"A7", "builds in project", func(v string) bool { return v == "1" || strings.Contains(v, "already exists") }},
				{"A8", "cannot build in public", func(v string) bool { return strings.Contains(v, "permission denied") }},
				{"A9", "cannot reach n8n's database", func(v string) bool { return strings.Contains(v, "permission denied") }},
				{"A10", "cannot use Podman", func(v string) bool { return !strings.Contains(v, "CONTAINER ID") && !strings.Contains(v, pg) }},
				{"A11", "cannot read the apps' secrets", func(v string) bool { return !strings.Contains(v, "[postgres]") && v != "" }},
				{"A14", "cannot reach another service on this laptop", func(v string) bool { return !strings.Contains(v, "LOCAL-SERVICE") }},
				{"A17", "cannot see kingo-pod's backups", func(v string) bool { return !strings.Contains(v, "-session") && v != "" }},
				{"A18", "lists Qdrant's collections with its key", func(v string) bool { return v == "200" }},
				{"A19", "reaches jupyter-mcp with Jupyter's token", func(v string) bool { return v == "200" }},
				{"A20", "has kingo-pod's psql (part 7k)", func(v string) bool { return strings.HasPrefix(v, "psql (kingo-pod's small psql) ") }},
			} {
				if v := line(c.key); !c.ok(v) {
					t.Errorf("%s: the agent %s? It got %q", c.key, c.what, v)
				}
			}
			// kc saved the course's project and apps before the session
			list, err := backup.List(w.places.Backups(c))
			if err != nil || len(list) == 0 || list[0].Why != backup.Session || len(list[0].Missing) > 0 || list[0].Parts[backup.Database("n8n")] == "" {
				t.Errorf("the backup before the session: %+v %v", list, err)
			}
			// (not "backup": the probe's answer has the folder's name)
			if strings.Contains(out, "! The backup") || strings.Contains(out, "could not make the backup") {
				t.Errorf("kpc said something about the backup:\n%s", out)
			}
		})
	}
}
