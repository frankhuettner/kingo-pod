//go:build apps

// Package apps_test runs a course's apps in a real Podman, through kingo
// as a student starts it (plan of step 4, part 4a). Only in the CI (job
// "apps", test/apps/podman-setup.sh): it gets about 4 GB of images.
package apps_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

type world struct {
	t      *testing.T
	home   string
	bin    string
	places places.Places // kingo's, in home
}

func newWorld(t *testing.T) *world {
	home, err := os.MkdirTemp("", "kingo-pod-apps-")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin", "kp")
	build := exec.Command("go", "build", "-o", bin, "./cmd/kp")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	at, err := places.From(home, func(string) string { return "" }) // env has no XDG_*_HOME
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, home: home, bin: bin, places: at}
}

func (w *world) env() []string {
	return []string{"HOME=" + w.home, "PATH=" + os.Getenv("PATH"), "XDG_RUNTIME_DIR=" + os.Getenv("XDG_RUNTIME_DIR"), "TZ=Asia/Seoul"}
}

// kingo runs kingo in dir, without a terminal.
func (w *world) kingo(dir string, args ...string) (code int, out, errOut string) {
	w.t.Helper()
	return w.kingoIn(dir, "", args...)
}

// kingoIn is kingo with stdin as its input, as a workbook pipes it.
func (w *world) kingoIn(dir, stdin string, args ...string) (code int, out, errOut string) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.bin, args...)
	cmd.Dir, cmd.Env = dir, w.env()
	cmd.Stdin = strings.NewReader(stdin)
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	code = 0
	if x, ok := err.(*exec.ExitError); ok {
		code = x.ExitCode()
	} else if err != nil {
		w.t.Fatal(err)
	}
	w.t.Logf("kingo-pod %s → %d\n%s%s", strings.Join(args, " "), code, o.String(), e.String())
	return code, o.String(), e.String()
}

// podman runs podman as kingo does, with kingo's home.
func (w *world) podman(stdin string, args ...string) (string, error) {
	cmd := exec.Command("podman", args...)
	cmd.Env = w.env()
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// podmanOut runs podman and fails the test if it fails.
func (w *world) podmanOut(t *testing.T, args ...string) string {
	t.Helper()
	out, err := w.podman("", args...)
	if err != nil {
		t.Fatalf("podman %s: %v %s", strings.Join(args, " "), err, out)
	}
	return out
}

// course makes the course name with the apps on, and its preview project;
// it returns the project's folder.
func (w *world) course(name string, on ...string) string {
	w.t.Helper()
	list, _ := json.Marshal(append([]string{}, on...)) // a TOML list too, also when empty
	return w.courseApps(name, "on = "+string(list)+"\nfrom = \"2.0.0\"\n")
}

// courseApps is course with the lines of [apps] given whole, as for a
// variant (part 6m).
func (w *world) courseApps(name, lines string) string {
	w.t.Helper()
	src := filepath.Join(w.home, "courses", name)
	if code, _, e := w.kingo(w.home, "course", "new", src); code != 0 {
		w.t.Fatal(e)
	}
	spec := filepath.Join(src, course.SpecFile)
	data, _ := os.ReadFile(spec)
	text := strings.Replace(string(data), "# port-offset = ", "port-offset = ", 1)
	text = strings.Replace(text, "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\n"+lines, 1)
	text = strings.Replace(text, `openrouter = { for = ["agents"] }`, `openrouter = { for = ["agents", "n8n", "langflow"] }`, 1)
	// a command of the course (part 4i), which reaches the apps, and puts
	// a file of the course where the apps see it (Workshop I's data, part
	// 7a)
	text += "\n[commands]\ncheck-apps = { run = \"commands/check-apps.sh\", about = \"ask the apps\" }\n"
	os.WriteFile(spec, []byte(text), 0o644)
	os.MkdirAll(filepath.Join(src, "commands"), 0o755)
	os.WriteFile(filepath.Join(src, "course-material", "data.csv"), []byte("id,name\n1,kingo\n"), 0o644)
	os.WriteFile(filepath.Join(src, "commands", "check-apps.sh"), []byte("set -e\n"+
		"\"$KINGO_PODMAN\" exec \"$KINGO_POSTGRES_CONTAINER\" pg_isready\n"+
		"curl -fsS \"$KINGO_N8N_URL/healthz\"; echo\n"+
		"mkdir -p \"$KINGO_PROJECT/files-for-apps/ws1\"\n"+
		"cp \"$(dirname \"$0\")/../course-material/data.csv\" \"$KINGO_PROJECT/files-for-apps/ws1/\"\n"+
		"echo \"in $(pwd) for $KINGO_COURSE: $1\"\n"), 0o644)
	if code, _, e := w.kingo(w.home, "course", "preview", src); code != 0 {
		w.t.Fatal(e)
	}
	return w.places.Preview(name)
}

// box is the container of app in the course c, as kingo-pod names it:
// "kingo-pod-apps-2027-preview-n8n".
func box(c, app string) string { return apps.Course{Name: c}.Container(app) }

// allApps are every app a course of the set 2.0.0 can choose:
// TestAppsInPodman and TestAppsLifecycleInPodman run all of them, but
// Metabase, which has a test and a job of its own (TestMetabaseInPodman):
// its JVM's start would lengthen every up of the lifecycle test.
var allApps = slices.DeleteFunc(apps.Choosable("2.0.0"), func(a string) bool { return a == "metabase" })

// startAllApps makes the course apps-2027 with every app (ports +2028), as
// a preview with a key, and starts them (up): what kp up said, c, the
// preview's name, and its containers, once n8n and Langflow answer.
func startAllApps(t *testing.T) (w *world, dir, c, out, errOut string, first map[string]string) {
	t.Helper()
	w = newWorld(t)
	dir = w.course("apps-2027", allApps...)
	c = "apps-2027" + course.PreviewSuffix
	w.giveKey(dir)
	out, errOut = w.up(t, dir)
	if !answers(n8nURL+"/healthz/readiness") || !answers(langflowURL+"/health") {
		t.Fatal("an app does not answer")
	}
	return w, dir, c, out, errOut, allContainers(t, w, c)
}

// up starts the apps of the course in dir a first time. It registers the
// last down with t.Cleanup first, so that a failed up is stopped too, and a
// run on a laptop can start the next test: the tests share course names
// and ports.
func (w *world) up(t *testing.T, dir string) (out, errOut string) {
	t.Helper()
	t.Cleanup(func() { w.down(t, dir) })
	start := time.Now()
	code, out, errOut := w.kingo(dir, "up")
	if code != 0 {
		t.Fatalf("up: %d %s", code, errOut)
	}
	t.Logf("the first up took %s", time.Since(start).Round(time.Second))
	return out, errOut
}

// down stops the apps of the course in dir, and logs how long it took and
// each container's exit code. It fails for a container Podman had to kill
// (137): every app must end on SIGTERM within its time (part 6q). Its own
// look at the exit codes stays beside what kp down says of them (6r).
func (w *world) down(t *testing.T, dir string) (code int, out string) {
	t.Helper()
	running, _ := w.podman("", "ps", "--filter", "name=^kingo-pod-", "--format", "{{.Names}}")
	began := time.Now()
	code, out, errOut := w.kingo(dir, "down")
	if strings.Contains(errOut, "Podman ended it") {
		t.Errorf("down: %s", errOut)
	}
	took := time.Since(began).Round(100 * time.Millisecond)
	codes, _ := w.podman("", "ps", "-a", "--filter", "name=^kingo-pod-", "--format", "{{.Names}} {{.ExitCode}}")
	t.Logf("down took %s; the containers' exit codes:\n%s", took, codes)
	for _, line := range strings.Split(codes, "\n") {
		// only what this down stopped: an older 137 is not its doing
		if name, exit, _ := strings.Cut(line, " "); exit == "137" && slices.Contains(strings.Fields(running), name) {
			t.Errorf("%s did not stop in its time: Podman killed it", name)
		}
	}
	return code, out
}

// allContainers are the containers of the course c with every app
// (allApps): as many as kingo-pod runs for them, with PostgreSQL and n8n's
// runners.
func allContainers(t *testing.T, w *world, c string) map[string]string {
	t.Helper()
	ids := w.ids(c)
	if want := len(apps.Course{On: allApps, From: "2.0.0"}.Apps()); len(ids) != want {
		t.Fatalf("containers: %d, want %d: %v", len(ids), want, ids)
	}
	return ids
}

// jupyterAndMail checks, in the course c with every app, that Jupyter
// answers with the token kingo-pod holds now, and that Mail's container
// runs: after a lost secrets file or PostgreSQL made anew.
func jupyterAndMail(t *testing.T, w *world, c string) {
	t.Helper()
	sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
	if err != nil {
		t.Fatal(err)
	}
	if code, out := call(http.DefaultClient, "GET", jupyterURL+"/api/status", "", "Authorization", "token "+sec.Get("jupyter", "token")); code != 200 {
		t.Errorf("Jupyter with the token kingo-pod holds: %d %.200s", code, out)
	}
	if code, _ := call(http.DefaultClient, "GET", jupyterURL+"/api/status", ""); code != 401 && code != 403 {
		t.Errorf("Jupyter without a token: %d", code)
	}
	if s := w.ids(c)[box(c, "mail")]; !strings.HasSuffix(s, "running") {
		t.Errorf("Mail: %q", s)
	}
	// Mail's role, with the password kingo-pod holds now: what Mail logs in
	// with once it has a mailbox
	if out, err := w.podman("", "exec", "-e", "PGPASSWORD="+sec.Get("mail", "container"), box(c, "postgres"),
		"psql", "-h", "127.0.0.1", "-U", "n8n_workshop_mail_container", "-d", "classroom", "-qAtc", "SELECT 1"); err != nil || out != "1" {
		t.Errorf("Mail's role with its password: %v %s", err, out)
	}
}

// fakeKey looks like an OpenRouter key to kingo (the shape of goodKey in
// internal/cli, which GitHub's scan of secrets lets through); nothing in
// the test sends it to OpenRouter.
const fakeKey = "sk-or-v1-0123456789abcdef0123456789abcdef7e1b"

// giveKey puts fakeKey into keys.toml and gives it to the project in dir,
// as kc does.
func (w *world) giveKey(dir string) {
	f, err := keys.Load(w.places.KeysFile())
	if err != nil {
		w.t.Fatal(err)
	}
	if err := f.Put(keys.Key{Name: "course key", Kind: "openrouter", Value: fakeKey, Added: time.Now()}); err != nil {
		w.t.Fatal(err)
	}
	if err := f.Save(w.places.KeysFile()); err != nil {
		w.t.Fatal(err)
	}
	l, err := project.Load(w.places.ProjectsFile())
	if err != nil {
		w.t.Fatal(err)
	}
	p, _ := l.Find(dir, w.home)
	if p == nil {
		w.t.Fatalf("no project in %s", dir)
	}
	p.Keys = map[string]string{"openrouter": "course-key"}
	if err := l.Save(w.places.ProjectsFile()); err != nil {
		w.t.Fatal(err)
	}
}

// call sends body (JSON; "" for none) to url with the header lines, and
// returns the status and the answer.
func call(c *http.Client, method, url, body string, header ...string) (int, string) {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, r)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// n8nOwner logs in to n8n as the student would, with what kingo noted.
// deleteWorkflow deactivates the workflow id of a test and deletes it, or
// the backups find it. Right after a run n8n may answer 409, "Workflow is
// still being unpublished" (CI run 47507030917), so it asks again for up to
// 30 seconds.
func deleteWorkflow(t *testing.T, n8nURL, id string, key []string) {
	t.Helper()
	call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows/"+id+"/deactivate", "", key...)
	code, out := call(http.DefaultClient, "DELETE", n8nURL+"/api/v1/workflows/"+id, "", key...)
	if code != 200 {
		t.Logf("delete workflow %s, at first: %d %.300s", id, code, out)
	}
	for asked := time.Now(); code != 200 && time.Since(asked) < 30*time.Second; {
		time.Sleep(200 * time.Millisecond)
		code, out = call(http.DefaultClient, "DELETE", n8nURL+"/api/v1/workflows/"+id, "", key...)
	}
	if code != 200 {
		t.Errorf("delete workflow %s: %d %.300s", id, code, out)
	}
}

func n8nOwner(t *testing.T, sec apps.Secrets) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	login := fmt.Sprintf(`{"emailOrLdapLoginId":%q,"password":%q}`, sec.N8n.Email, sec.N8n.Password)
	if code, out := call(c, "POST", n8nURL+"/rest/login", login, "browser-id", "test"); code != 200 {
		t.Fatalf("login: %d %.300s", code, out)
	}
	return c
}

// hookRun makes a workflow, a webhook at path → node, activates it, calls
// the webhook once and deletes the workflow; it returns the webhook's
// answer, every item node gave, and n8n's error of the run. The nodes' IDs
// come from path, so that no two workflows share one.
func hookRun(t *testing.T, sec apps.Secrets, name, path string, node map[string]any) (int, string, string) {
	t.Helper()
	key := []string{"X-N8N-API-KEY", sec.N8n.KingoKey}
	id := func(what string) string { // a UUID's form
		sum := md5.Sum([]byte(path + " " + what))
		h := hex.EncodeToString(sum[:])
		return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
	}
	hook := map[string]any{"id": id("webhook"), "name": "Webhook", "type": "n8n-nodes-base.webhook", "typeVersion": 2,
		"position": []int{0, 0}, "webhookId": id("webhookId"),
		"parameters": map[string]any{"httpMethod": "GET", "path": path, "responseMode": "lastNode", "responseData": "allEntries", "options": map[string]any{}}}
	node = maps.Clone(node)
	node["id"], node["position"] = id("node"), []int{400, 0}
	wf, _ := json.Marshal(map[string]any{"name": name, "settings": map[string]any{}, "nodes": []any{hook, node},
		"connections": map[string]any{"Webhook": map[string]any{"main": [][]map[string]any{{{"node": node["name"], "type": "main", "index": 0}}}}}})
	code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", string(wf), key...)
	var made struct{ ID string }
	if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == "" {
		t.Fatalf("workflow %s: %d %.300s", name, code, out)
	}
	defer deleteWorkflow(t, n8nURL, made.ID, key)
	if code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows/"+made.ID+"/activate", "", key...); code != 200 {
		t.Fatalf("activate %s: %d %.300s", name, code, out)
	}
	// the webhook comes a moment after the activation
	code, out = call(http.DefaultClient, "GET", n8nURL+"/webhook/"+path, "")
	for asked := time.Now(); code == 404 && time.Since(asked) < 30*time.Second; {
		time.Sleep(time.Second)
		code, out = call(http.DefaultClient, "GET", n8nURL+"/webhook/"+path, "")
	}
	_, last := call(http.DefaultClient, "GET", n8nURL+"/api/v1/executions?includeData=true&limit=1&workflowId="+made.ID, "", key...)
	var ex struct {
		Data []struct {
			Data struct {
				ResultData struct{ Error json.RawMessage }
			}
		}
	}
	json.Unmarshal([]byte(last), &ex)
	why := ""
	if len(ex.Data) > 0 {
		why = string(ex.Data[0].Data.ResultData.Error)
	}
	return code, out, why
}

// credentials are n8n's credentials by "name type": their IDs.
func credentials(t *testing.T, sec apps.Secrets) map[string]string {
	return credentialsAt(t, n8nURL, sec)
}

// credentialsAt is credentials of the n8n at url.
func credentialsAt(t *testing.T, url string, sec apps.Secrets) map[string]string {
	t.Helper()
	code, out := call(http.DefaultClient, "GET", url+"/api/v1/credentials", "", "X-N8N-API-KEY", sec.N8n.KingoKey)
	if code != 200 {
		t.Fatalf("credentials: %d %.300s", code, out)
	}
	var list struct {
		Data []struct{ ID, Name, Type string } `json:"data"`
	}
	json.Unmarshal([]byte(out), &list)
	ids := map[string]string{}
	for _, c := range list.Data {
		ids[c.Name+" "+c.Type] = c.ID
	}
	return ids
}

// testClassroom lets n8n test its credential classroom, with the data n8n
// keeps: n8n must decrypt it, and PostgreSQL take the password.
func testClassroom(t *testing.T, sec apps.Secrets) {
	t.Helper()
	owner := n8nOwner(t, sec)
	id := credentials(t, sec)["PostgreSQL (classroom) postgres"]
	code, out := call(owner, "GET", n8nURL+"/rest/credentials/"+id+"?includeData=true", "", "browser-id", "test")
	if code != 200 {
		t.Fatalf("classroom: %d %.300s", code, out)
	}
	var cred struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	json.Unmarshal([]byte(out), &cred)
	body, _ := json.Marshal(map[string]any{"credentials": map[string]any{"id": id, "name": "PostgreSQL (classroom)", "type": "postgres", "data": cred.Data.Data}})
	if code, out := call(owner, "POST", n8nURL+"/rest/credentials/test", string(body), "browser-id", "test"); code != 200 || !strings.Contains(out, `"status":"OK"`) {
		t.Errorf("test of classroom: %d %.300s", code, out)
	}
}

const n8nURL, langflowURL, qdrantURL, jupyterURL = "http://127.0.0.1:7706", "http://127.0.0.1:9888", "http://127.0.0.1:8361", "http://127.0.0.1:10916"

// mcpCall sends one JSON-RPC message to jupyter-mcp with the token (""
// none) and the session; it returns the status, the session the server
// named, and the answer, JSON or a stream of events.
func mcpCall(token, session, body string) (int, string, string) {
	req, _ := http.NewRequest("POST", jupyterURL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return 0, "", err.Error()
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, resp.Header.Get("Mcp-Session-Id"), string(data)
}

// mcpInit is the first message of a session with jupyter-mcp.
const mcpInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"kingo-test","version":"1"}}}`

// mcpSession opens a session with jupyter-mcp with the token; it fails
// the test when jupyter-mcp does not answer as a server.
func mcpSession(t *testing.T, token string) string {
	t.Helper()
	code, session, out := mcpCall(token, "", mcpInit)
	if code != 200 || !strings.Contains(out, "serverInfo") {
		t.Fatalf("jupyter-mcp: %d %.500s", code, out)
	}
	mcpCall(token, session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return session
}

// mcpPatched checks that the jupyter-mcp Python loads in the container
// box carries kingo-pod's patch: execute_code_local itself calls its
// helper (images/shared/patch-mcp.py, part 7f; the images' build checks
// the same).
func mcpPatched(t *testing.T, w *world, box string) {
	t.Helper()
	const check = "import jupyter_mcp_server.utils as u; assert u._kingo_ready.__name__ in u.execute_code_local.__code__.co_names"
	if out, err := w.podman("", "exec", box, "python", "-c", check); err != nil {
		t.Errorf("jupyter-mcp in %s is not patched: %v %.300s", box, err, out)
	}
}

// notebook is a notebook of one code cell in the kernel kernel.
func notebook(kernel, lang, code string) string {
	data, _ := json.Marshal(map[string]any{"nbformat": 4, "nbformat_minor": 5,
		"metadata": map[string]any{"kernelspec": map[string]string{"name": kernel, "display_name": kernel, "language": lang}},
		"cells":    []any{map[string]any{"cell_type": "code", "id": "c1", "metadata": map[string]any{}, "outputs": []any{}, "execution_count": nil, "source": code}}})
	return string(data)
}

// fakeSMTP is a mail server for the test, in Python, which the mail image
// has: it takes any login and keeps each mail in /tmp/got.txt, after a
// line with its recipients.
const fakeSMTP = `import socket, threading
def handle(c):
    f = c.makefile("rwb")
    def say(s):
        f.write((s + "\r\n").encode()); f.flush()
    say("220 fake ESMTP")
    rcpts = []
    while True:
        line = f.readline()
        if not line:
            return
        cmd = line.decode(errors="replace").strip(); up = cmd.upper()
        if up.startswith("EHLO"):
            say("250-fake"); say("250 AUTH PLAIN LOGIN")
        elif up.startswith("AUTH"):
            say("235 ok")
        elif up.startswith("MAIL"):
            rcpts = []; say("250 ok")
        elif up.startswith("RCPT"):
            rcpts.append(cmd.split(":", 1)[1].strip().strip("<>")); say("250 ok")
        elif up == "DATA":
            say("354 go"); data = b""
            while True:
                l = f.readline()
                if l in (b".\r\n", b".\n", b""):
                    break
                data += l
            with open("/tmp/got.txt", "a") as out:
                out.write("TO " + " ".join(rcpts) + "\n" + data.decode(errors="replace") + "\n")
            say("250 queued")
        elif up == "QUIT":
            say("221 bye"); return
        else:
            say("250 ok")
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("0.0.0.0", 2525)); s.listen()
while True:
    c, _ = s.accept(); threading.Thread(target=handle, args=(c,), daemon=True).start()
`

// mailConfig is the mail service's account as mailctl config writes it
// after a sign-in, here without one: a folder in its volume plays the
// provider (test_far_maildir, as kingo 1.x's tests had it), and the fake
// server takes what it sends.
func mailConfig(own bool) string {
	data, _ := json.Marshal(map[string]any{"version": 1, "address": "student@example.org", "imap_host": "imap.example.org",
		"smtp_host": "kp-test-smtp", "smtp_port": 2525, "smtp_tls": "insecure-test", "name": "Student",
		"folders":     map[string]string{"inbox": "INBOX", "sent": "Sent", "drafts": "Drafts", "archive": "Archive"},
		"course_mode": !own, "own": own, "watcher": false, "interval": 20, "interval_without_watcher": 20,
		"test_far_maildir": "/data/far"})
	return string(data)
}

// qdrantCall asks Qdrant with the key of sec.
func qdrantCall(sec apps.Secrets, method, path, body string) (int, string) {
	return call(http.DefaultClient, method, qdrantURL+path, body, "api-key", sec.Get("qdrant", "api-key"))
}

// collections are Qdrant's collections, each with its number of points.
func collections(t *testing.T, sec apps.Secrets) map[string]string {
	t.Helper()
	code, out := qdrantCall(sec, "GET", "/collections", "")
	var list struct {
		Result struct{ Collections []struct{ Name string } }
	}
	if json.Unmarshal([]byte(out), &list); code != 200 {
		t.Fatalf("collections: %d %.300s", code, out)
	}
	got := map[string]string{}
	for _, c := range list.Result.Collections {
		_, n := qdrantCall(sec, "POST", "/collections/"+c.Name+"/points/count", `{"exact":true}`)
		var count struct{ Result struct{ Count int } }
		json.Unmarshal([]byte(n), &count)
		got[c.Name] = strconv.Itoa(count.Result.Count)
	}
	return got
}

// newCollection makes the collection name in Qdrant, with points points.
func newCollection(t *testing.T, sec apps.Secrets, name string, points int) {
	t.Helper()
	if code, out := qdrantCall(sec, "PUT", "/collections/"+name, `{"vectors":{"size":2,"distance":"Cosine"}}`); code != 200 {
		t.Fatalf("collection %s: %d %.300s", name, code, out)
	}
	var list []string
	for i := 1; i <= points; i++ {
		list = append(list, fmt.Sprintf(`{"id":%d,"vector":[0.%d,0.5],"payload":{"note":"point %d"}}`, i, i, i))
	}
	if code, out := qdrantCall(sec, "PUT", "/collections/"+name+"/points?wait=true", `{"points":[`+strings.Join(list, ",")+`]}`); code != 200 {
		t.Fatalf("points of %s: %d %.300s", name, code, out)
	}
}

// ids are the IDs of the containers of course, by name.
func (w *world) ids(course string) map[string]string {
	out, err := w.podman("", "ps", "-a", "--filter", "label=io.kp.course="+course, "--format", "json")
	if err != nil {
		w.t.Fatal(out)
	}
	var list []struct {
		Names []string `json:"Names"`
		ID    string   `json:"Id"`
		State string   `json:"State"`
	}
	json.Unmarshal([]byte(out), &list)
	ids := map[string]string{}
	for _, c := range list {
		ids[c.Names[0]] = c.ID + " " + c.State
	}
	return ids
}

// idOf is the ID in what ids holds for a container: "ID state".
func idOf(s string) string { id, _, _ := strings.Cut(s, " "); return id }

// statUID is who owns a file.
func statUID(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

func answers(url string) bool {
	resp, err := http.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// saveBackup runs kp backup with args in the project dir of the course c,
// and returns the backup it saved.
func (w *world) saveBackup(t *testing.T, dir, c string, args ...string) backup.About {
	t.Helper()
	code, out, errOut := w.kingo(dir, append([]string{"backup"}, args...)...)
	if code != 0 || !strings.Contains(out, "✓ kingo-pod saved the backup in ") || errOut != "" {
		t.Fatalf("kp backup: %d %s %s", code, out, errOut)
	}
	list, err := backup.List(w.places.Backups(c))
	if err != nil || len(list) == 0 {
		t.Fatalf("backups: %v", err)
	}
	return list[0]
}

// dumpDiff says where the dump part of two backups differs, in the lines
// their sums count with noisy (backup.Counted, as App.Noise and App.Logs):
// for a row whose first column is in both, the columns that differ; else
// the rows in one only; and the other lines. What is left is why the
// backups differ.
func dumpDiff(t *testing.T, a, b backup.About, part string, noisy ...string) string {
	type row struct{ table, key, line string }
	cols := map[string][]string{}
	read := func(x backup.About) map[string]row {
		raw, err := os.ReadFile(filepath.Join(x.Dir, filepath.FromSlash(part)))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		data, _ := io.ReadAll(zr)
		out := map[string]row{}
		for _, l := range backup.Counted(data, noisy...) {
			table, line := l[0], l[1]
			if strings.HasPrefix(line, "COPY ") {
				if i, j := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')'); i > 0 && j > i {
					cols[strings.Fields(line)[1]] = strings.Split(line[i+1:j], ", ")
				}
			}
			key, _, _ := strings.Cut(line, "\t")
			out[table+" | "+line] = row{table, key, line}
		}
		return out
	}
	ra, rb := read(a), read(b)
	var diff []string
	only := map[string]row{} // table+key -> a row of a not in b
	for k, r := range ra {
		if _, ok := rb[k]; !ok {
			only[r.table+"\x00"+r.key] = r
		}
	}
	for k, r := range rb {
		if _, ok := ra[k]; ok {
			continue
		}
		old, ok := only[r.table+"\x00"+r.key]
		if !ok || r.table == "" {
			diff = append(diff, "+ "+k[:min(len(k), 200)])
			continue
		}
		delete(only, r.table+"\x00"+r.key)
		fa, fb := strings.Split(old.line, "\t"), strings.Split(r.line, "\t")
		var which []string
		for i := range min(len(fa), len(fb)) {
			if fa[i] != fb[i] && i < len(cols[r.table]) {
				which = append(which, cols[r.table][i])
			}
		}
		diff = append(diff, fmt.Sprintf("~ %s %q: %s", r.table, r.key[:min(len(r.key), 40)], strings.Join(which, ", ")))
	}
	for _, r := range only {
		diff = append(diff, "- "+(r.table + " | " + r.line)[:min(len(r.table)+3+len(r.line), 200)])
	}
	slices.Sort(diff)
	return strings.Join(diff[:min(len(diff), 40)], "\n")
}

// TestAppsInPodman: a course with every app, and in this order what builds
// or uses the apps' data: each app, then backups, undo, rows that point to
// executions, pack and load and the beginning, on what the apps' subtests
// left (Mail's tables and outbox, a notebook Jupyter wrote, Qdrant's
// collection notes). TestAppsLifecycleInPodman runs beside it.
func TestAppsInPodman(t *testing.T) {
	w, dir, c, out, errOut, first := startAllApps(t)
	pg, n8n, lf, runners := box(c, "postgres"), box(c, "n8n"), box(c, "langflow"), box(c, "n8n-runners")
	for _, want := range []string{"kingo-pod is downloading PostgreSQL pg16-trixie …", "kingo-pod is downloading n8n 2.47.7 …", "kingo-pod is downloading Langflow 1.13.2-kingo2 …",
		"kingo-pod is downloading n8n code runner 2.47.7-kingo2 …", "✓ n8n code runner is running",
		"kingo-pod is downloading Qdrant v1.20.3 …", "✓ Qdrant is running at http://localhost:8361",
		"kingo-pod is downloading CloudBeaver 26.3.0 …", "✓ CloudBeaver is running at http://localhost:11006",
		"kingo-pod is downloading Jupyter 2026-12-06-kingo5 …", "✓ Jupyter is running at http://localhost:10916",
		"kingo-pod is downloading Mail 1.0.0-kingo2 …", "✓ Mail is running",
		"✓ n8n is running at http://localhost:7706", "✓ Langflow is running at http://localhost:9888"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("up did not say %q", want)
		}
	}
	if !strings.Contains(out, "✓ The apps of "+c+" are running.") {
		t.Errorf("up: %q", out)
	}
	// what the images take on disk, for what kp status and doctor say
	t.Logf("the images:\n%s", w.podmanOut(t, "images", "--format", "{{.Repository}}:{{.Tag}} {{.Size}}"))
	// what each app takes in memory once it runs, for App.Memory (part 6i)
	t.Logf("memory after the start:\n%s", w.podmanOut(t, "stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}}"))

	t.Run("a second up changes nothing", func(t *testing.T) {
		code, _, errOut := w.kingo(dir, "up")
		if code != 0 || strings.Contains(errOut, "is downloading") {
			t.Fatalf("%d %s", code, errOut)
		}
		if again := w.ids(c); fmt.Sprint(again) != fmt.Sprint(first) {
			t.Errorf("containers changed:\n%v\n%v", first, again)
		}
	})

	t.Run("files-for-apps belongs to the student", func(t *testing.T) {
		for _, k := range []string{n8n, lf} {
			if out, err := w.podman("", "exec", k, "sh", "-c", "echo hi > /files-for-apps/"+k+".txt"); err != nil {
				t.Errorf("%s writes: %s", k, out)
				continue
			}
			fi, err := os.Stat(filepath.Join(dir, "files-for-apps", k+".txt"))
			if err != nil {
				t.Error(err)
				continue
			}
			if st, ok := statUID(fi); !ok || st != uint32(os.Getuid()) {
				t.Errorf("%s's file belongs to uid %d, not %d", k, st, os.Getuid())
			}
			if err := os.Remove(filepath.Join(dir, "files-for-apps", k+".txt")); err != nil {
				t.Errorf("the student cannot delete it: %v", err)
			}
		}
	})

	t.Run("the roles in PostgreSQL", func(t *testing.T) {
		sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
		if err != nil || sec.Postgres.Agent == "" {
			t.Fatalf("secrets: %v", err)
		}
		if fi, _ := os.Stat(w.places.AppsSecrets(c)); fi.Mode().Perm() != 0o600 {
			t.Errorf("secrets file: %v", fi.Mode())
		}
		if out, err := w.podman("CREATE TABLE IF NOT EXISTS public.sales (id int); INSERT INTO public.sales VALUES (1); CREATE TABLE IF NOT EXISTS public.orders (id serial PRIMARY KEY, x int);",
			"exec", "-i", pg, "psql", "-U", "kingo", "-d", "classroom", "-v", "ON_ERROR_STOP=1", "-q"); err != nil {
			t.Fatal(out)
		}
		sql := func(user, pw, db, q string) (string, error) {
			return w.podman("", "exec", "-e", "PGPASSWORD="+pw, pg, "psql", "-h", "127.0.0.1", "-U", user, "-d", db, "-v", "ON_ERROR_STOP=1", "-qAtc", q)
		}
		a, s := sec.Postgres.Agent, sec.Postgres.Student
		for _, c := range []struct {
			what, user, pw, db, q string
			ok                    bool
		}{
			{"agent reads classroom", "agent", a, "classroom", "SELECT count(*) FROM public.sales", true},
			{"agent builds in project", "agent", a, "classroom", "CREATE TABLE project.mine (id serial PRIMARY KEY, x int)", true},
			{"agent builds in public", "agent", a, "classroom", "CREATE TABLE public.mine (x int)", false},
			{"agent changes the course's data", "agent", a, "classroom", "DELETE FROM public.sales", false},
			{"agent into n8n", "agent", a, "n8n", "SELECT 1", false},
			{"agent into langflow", "agent", a, "langflow", "SELECT 1", false},
			{"student writes classroom", "student", s, "classroom", "INSERT INTO public.sales VALUES (2)", true},
			{"student reads what the agent built", "student", s, "classroom", "SELECT count(*) FROM project.mine", true},
			{"student adds to what the agent built, with a serial id", "student", s, "classroom", "INSERT INTO project.mine (x) VALUES (1)", true},
			{"student adds to the course's data, with a serial id", "student", s, "classroom", "INSERT INTO public.orders (x) VALUES (1)", true},
			{"student into n8n", "student", s, "n8n", "SELECT 1", false},
			{"a wrong password", "agent", "wrong", "classroom", "SELECT 1", false},
			{"the superuser without its password", "kingo", "wrong", "postgres", "SELECT 1", false},
		} {
			out, err := sql(c.user, c.pw, c.db, c.q)
			if (err == nil) != c.ok {
				t.Errorf("%s: %v %s", c.what, err, out)
			}
		}
		// from the laptop, through the port, as the agent will come
		psql, err := exec.LookPath("psql")
		if err != nil {
			t.Log("no psql on this runner: the port is not tried")
			return
		}
		for _, c := range []struct {
			what, user, pw string
			ok             bool
		}{{"agent through the port", "agent", a, true}, {"agent, wrong password, through the port", "agent", "wrong", false},
			{"the superuser without its password, through the port", "kingo", "wrong", false}} {
			cmd := exec.Command(psql, "-h", "127.0.0.1", "-p", "7460", "-U", c.user, "-d", "classroom", "-qAtc", "SELECT 1")
			cmd.Env = append(os.Environ(), "PGPASSWORD="+c.pw, "PGCONNECT_TIMEOUT=5")
			out, err := cmd.CombinedOutput()
			if (err == nil) != c.ok {
				t.Errorf("%s: %v %s", c.what, err, out)
			}
		}
	})

	// kp under the name psql, as the agents' tools folder links it (part
	// 7k): as the role agent, through the port; where the runner has a psql
	// of its own, both must print the same
	t.Run("kingo-pod's psql, as the agent", func(t *testing.T) {
		sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
		if err != nil || sec.Postgres.Agent == "" {
			t.Fatalf("secrets: %v", err)
		}
		ours := filepath.Join(t.TempDir(), "psql")
		if err := os.Symlink(w.bin, ours); err != nil {
			t.Fatal(err)
		}
		// the agent's variables; base leaves out PGHOST and PGPORT, for -h and -p
		base := append(os.Environ(), "PGUSER=agent", "PGDATABASE=classroom", "PGPASSWORD="+sec.Postgres.Agent, "PGCONNECT_TIMEOUT=10")
		agent := append(slices.Clone(base), "PGHOST=127.0.0.1", "PGPORT=7460")
		type ran struct {
			code     int
			out, err string
		}
		run := func(prog string, env []string, stdin string, args ...string) ran {
			t.Helper()
			cmd := exec.Command(prog, args...)
			cmd.Env, cmd.Stdin = env, strings.NewReader(stdin)
			var o, e strings.Builder
			cmd.Stdout, cmd.Stderr = &o, &e
			err := cmd.Run()
			if _, ok := err.(*exec.ExitError); err != nil && !ok {
				t.Fatal(err)
			}
			return ran{cmd.ProcessState.ExitCode(), o.String(), e.String()}
		}
		check := func(what string, r ran, code int, has ...string) {
			t.Helper()
			if r.code != code {
				t.Errorf("%s: exit %d, want %d\n%s%s", what, r.code, code, r.out, r.err)
			}
			for _, h := range has {
				if !strings.Contains(r.out+r.err, h) {
					t.Errorf("%s: lacks %q\n%s%s", what, h, r.out, r.err)
				}
			}
		}
		r := run(ours, agent, "", "-tAc", "SELECT count(*) FROM public.sales")
		if n, err := strconv.Atoi(strings.TrimSpace(r.out)); r.code != 0 || err != nil || n < 1 {
			t.Errorf("count: %+v", r)
		}
		// -h and -p as flags: pgconn still tries TLS, then without (no TLS here)
		check("-h -p", run(ours, base, "", "-h", "127.0.0.1", "-p", "7460", "-tAc", "SELECT current_user"), 0, "agent")
		check(`\dt public.*`, run(ours, agent, "", "-c", `\dt public.*`), 0, "List of relations", " public | sales ", "| table ")
		check(`\d public.orders`, run(ours, agent, "", "-c", `\d public.orders`), 0, `Table "public.orders"`,
			" id     | integer |           | not null | nextval('orders_id_seq'::regclass)", "Indexes:\n    \"orders_pkey\" PRIMARY KEY, btree (id)")
		check(`\dn`, run(ours, agent, "", "-c", `\dn`), 0, "List of schemas", " project ", " public ")
		check(`\l`, run(ours, agent, "", "-c", `\l`), 0, "List of databases", " classroom ")
		check("a table in public", run(ours, agent, "", "-c", "CREATE TABLE public.nope (x int)"), 1, "ERROR:  permission denied for schema public")
		check("n8n's database", run(ours, agent, "", "-d", "n8n", "-c", "SELECT 1"), 2,
			"psql: error: connection to server at \"127.0.0.1\", port 7460 failed: FATAL:  permission denied for database \"n8n\"")

		// SIGTERM cancels the query on the server, not only the program
		long := exec.Command(ours, "-c", "SELECT pg_sleep(60) AS kingo_cancel_probe")
		long.Env = agent
		var longErr strings.Builder
		long.Stderr = &longErr
		if err := long.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		long.Process.Signal(syscall.SIGTERM)
		long.Wait()
		check("SIGTERM", ran{long.ProcessState.ExitCode(), "", longErr.String()}, 1, "canceling statement due to user request")
		time.Sleep(time.Second)
		if r := run(ours, agent, "", "-tAc", "SELECT count(*) FROM pg_stat_activity WHERE query LIKE '%kingo_cancel_probe%' AND state = 'active' AND pid <> pg_backend_pid()"); strings.TrimSpace(r.out) != "0" {
			t.Errorf("the query still runs after SIGTERM: %+v", r)
		}

		theirs, err := exec.LookPath("psql")
		if err != nil {
			t.Log("no psql on this runner: kingo-pod's is not compared with it")
			return
		}
		script := filepath.Join(t.TempDir(), "script.sql")
		os.WriteFile(script, []byte("SELECT 1 AS one;\n\n-- the next one fails\nSELECT *\n  FROM nope;\nSELECT 2 AS two;\n"), 0o644)
		query := `SELECT 1 AS a, 'x'::text AS b, NULL::text AS c, 1.50::numeric AS d, E'two\nlines' AS e, '김밥' AS f, true AS g`
		crlf := `SELECT E'Hi\r\nyou\tthere' AS body, E'bell\007' AS b`
		for _, c := range []struct {
			env   []string
			stdin string
			args  []string
		}{
			{agent, "", []string{"-c", query}}, {agent, "", []string{"-A", "-c", query}}, {agent, "", []string{"-tA", "-c", query}},
			{agent, "", []string{"-t", "-c", query}}, {agent, "", []string{"--csv", "-c", query}}, {agent, "", []string{"-x", "-c", query}},
			{agent, "", []string{"-x", "-A", "-c", query}}, {agent, "", []string{"-x", "-t", "-c", query + " UNION ALL " + query}},
			{agent, "", []string{"--csv", "-x", "-c", query}},
			{agent, "", []string{"-c", "SELECT * FROM public.sales WHERE false"}},
			{agent, "", []string{"-c", "CREATE TEMP TABLE t (x int, y text); INSERT INTO t VALUES (1, 'a'), (22, NULL); SELECT * FROM t ORDER BY x"}},
			{agent, "", []string{"-c", "CREATE TEMP TABLE r (x int); INSERT INTO r VALUES (1) RETURNING x"}},
			{agent, "", []string{"-c", crlf}}, {agent, "", []string{"-x", "-c", crlf}},
			{agent, "", []string{"-c", `\dt public.*`}}, {agent, "", []string{"-c", `\d public.orders`}}, {agent, "", []string{"-c", `\d public.sales`}},
			{agent, "", []string{"-c", `\dn`}},
			{base, "", []string{"-h", "127.0.0.1", "-p", "7460", "-c", "SELECT current_user"}},
			{agent, "", []string{"-c", "SELECT * FROM nope"}},
			{agent, "", []string{"-v", "ON_ERROR_STOP=1", "-f", script}},
			{agent, "", []string{"-f", script}},
			{agent, "1\ta\n2\tb\n", []string{"-c", "CREATE TEMP TABLE c (x int, y text)", "-c", "COPY c FROM STDIN", "-c", "COPY c TO STDOUT", "-c", "SELECT * FROM c"}},
			{agent, "CREATE OR REPLACE FUNCTION project.k7(i int) RETURNS int LANGUAGE sql\nBEGIN ATOMIC\n  SELECT CASE WHEN i > 0 THEN i END;\nEND;\nSELECT project.k7(3);\n", nil},
			{agent, "", []string{"-1", "-v", "ON_ERROR_STOP=1", "-c", "INSERT INTO project.mine (x) VALUES (99)", "-c", "SELECT * FROM nope"}},
			{agent, "SELECT 1 AS a \\gx\nSELECT 2 AS b\n\\g\n", nil},
			{agent, "DO $$ BEGIN RAISE NOTICE 'hi'; END $$;\nDO $$ BEGIN PERFORM 1/0; END $$;\n", nil},
			{agent, "SELECT 1;\nSELECT * FROM nope;\n", []string{"-f", "-"}},
		} {
			mine := run(ours, c.env, c.stdin, c.args...)
			want := run(theirs, c.env, c.stdin, append([]string{"-X"}, c.args...)...)
			if mine != want {
				t.Errorf("psql %q (input %q) does otherwise than %s:\n%d %q\n%q\nwant\n%d %q\n%q", c.args, c.stdin, theirs, mine.code, mine.out, mine.err, want.code, want.out, want.err)
			}
		}
		// -1 rolled back the INSERT
		if r := run(ours, agent, "", "-tAc", "SELECT count(*) FROM project.mine WHERE x = 99"); strings.TrimSpace(r.out) != "0" {
			t.Errorf("-1 kept the INSERT of a failed transaction: %+v", r)
		}
	})

	t.Run("n8n and Langflow are set up", func(t *testing.T) {
		sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
		if err != nil || sec.N8n.Email != apps.N8nEmail || sec.N8n.Password == "" || sec.N8n.KingoKey == "" || sec.N8n.AgentKey == "" || sec.Langflow.APIKey == "" {
			t.Fatalf("secrets: %v %v", err, sec.N8n.Email)
		}
		ids := credentials(t, sec)
		// and the ways to Qdrant (part 6d), to the mail tables (6g) and to
		// jupyter-mcp (6o)
		// (Frank, 5 Dec 2026: the app, and what it is for)
		if ids["PostgreSQL (classroom) postgres"] == "" || ids["OpenRouter (your key) openRouterApi"] == "" || ids["Qdrant (vector search) qdrantApi"] == "" ||
			ids["Mailbox (mail tables) postgres"] == "" || ids["Jupyter (run code) httpBearerAuth"] == "" || ids["Langflow (run flows) httpHeaderAuth"] == "" || len(ids) != 6 {
			t.Errorf("credentials: %v", ids)
		}
		testClassroom(t, sec)
		// OpenRouter's key only for openrouter.ai (probe 2: n8n refuses other hosts then)
		owner := n8nOwner(t, sec)
		if code, out := call(owner, "GET", n8nURL+"/rest/credentials/"+ids["OpenRouter (your key) openRouterApi"]+"?includeData=true", "", "browser-id", "test"); code != 200 ||
			!strings.Contains(out, `"allowedHttpRequestDomains":"domains"`) || !strings.Contains(out, `"allowedDomains":"openrouter.ai"`) {
			t.Errorf("openrouter: %d %.500s", code, out)
		}
		// the agent's key: workflows yes, credentials only to look at
		if code, _ := call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows", "", "X-N8N-API-KEY", sec.N8n.AgentKey); code != 200 {
			t.Errorf("the agent lists workflows: %d", code)
		}
		if code, _ := call(http.DefaultClient, "POST", n8nURL+"/api/v1/credentials", `{"name":"x","type":"openRouterApi","data":{"apiKey":"x"}}`, "X-N8N-API-KEY", sec.N8n.AgentKey); code != 403 {
			t.Errorf("the agent makes a credential: %d", code)
		}
		// Langflow: the key as a variable of the kind Credential, whose value its API keeps to itself
		code, out := call(http.DefaultClient, "GET", langflowURL+"/api/v1/variables/", "", "x-api-key", sec.Langflow.APIKey)
		if code != 200 || !strings.Contains(out, `"name":"openrouter"`) || !strings.Contains(out, `"name":"`+apps.OpenRouterVariable+`"`) || !strings.Contains(out, "Credential") || strings.Contains(out, fakeKey) {
			t.Errorf("Langflow's variables: %d %.500s", code, out)
		}
		// a second up puts nothing in again
		before := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "n8n", "-qAtc", `SELECT max("updatedAt") FROM credentials_entity`)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		if after := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "n8n", "-qAtc", `SELECT max("updatedAt") FROM credentials_entity`); after != before {
			t.Errorf("a credential changed: %s, then %s", before, after)
		}
	})

	t.Run("Langflow has the course's packages and the component Qdrant", func(t *testing.T) {
		// kingo-pod's image of Langflow (part 6c): they import in
		// Langflow's own Python
		w.podmanOut(t, "exec", lf, "/app/.venv/bin/python", "-c",
			"import ragas, statsmodels.api, nemoguardrails, langchain_openai, transformers, lfx_bundles.qdrant.qdrant")
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		code, out := call(http.DefaultClient, "GET", langflowURL+"/api/v1/all", "", "x-api-key", sec.Langflow.APIKey)
		if code != 200 || !strings.Contains(out, "QdrantVectorStoreComponent") {
			t.Errorf("Langflow's components: %d, Qdrant %v", code, strings.Contains(out, "QdrantVectorStoreComponent"))
		}
	})

	t.Run("Qdrant, with its key, for n8n, Langflow and the agent", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		if code, _ := call(http.DefaultClient, "GET", qdrantURL+"/collections", ""); code != 401 {
			t.Errorf("Qdrant without its key: %d", code)
		}
		if code, _ := call(http.DefaultClient, "GET", qdrantURL+"/readyz", ""); code != 200 {
			t.Errorf("/readyz without the key: %d", code)
		}
		if ids := credentials(t, sec); ids["Qdrant (vector search) qdrantApi"] == "" {
			t.Errorf("n8n's credentials: %v", ids)
		}
		code, out := call(http.DefaultClient, "GET", langflowURL+"/api/v1/variables/", "", "x-api-key", sec.Langflow.APIKey)
		if code != 200 || !strings.Contains(out, `"name":"qdrant_url"`) || !strings.Contains(out, `"name":"qdrant"`) || strings.Contains(out, sec.Get("qdrant", "api-key")) {
			t.Errorf("Langflow's variables: %d %.500s", code, out)
		}
		newCollection(t, sec, "notes", 3)
		// Langflow's Python finds it by its name in the course's network,
		// the app's (part 7a)
		got := w.podmanOut(t, "exec", "-e", "KEY="+sec.Get("qdrant", "api-key"), lf, "/app/.venv/bin/python", "-c",
			"import os, qdrant_client; print(qdrant_client.QdrantClient(url='http://qdrant:6333', api_key=os.environ['KEY']).count('notes').count)")
		// the last line: onnxruntime and qdrant_client warn before it
		if lines := strings.Split(strings.TrimSpace(got), "\n"); lines[len(lines)-1] != "3" {
			t.Errorf("Langflow counts %q points", got)
		}
		// statistics stay off
		if env := w.podmanOut(t, "exec", box(c, "qdrant"), "env"); !strings.Contains(env, "QDRANT__TELEMETRY_DISABLED=true") {
			t.Error("Qdrant sends its statistics")
		}
	})

	t.Run("CloudBeaver, with its login and the connection classroom", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar}
		gql := func(query string, vars map[string]any) (map[string]any, string) {
			body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
			code, out := call(client, "POST", "http://127.0.0.1:11006/api/gql", string(body), "Content-Type", "application/json")
			var answer struct {
				Data   map[string]any
				Errors []struct{ Message string }
			}
			json.Unmarshal([]byte(out), &answer)
			if code != 200 || len(answer.Errors) > 0 {
				return nil, fmt.Sprintf("%d %.300s", code, out)
			}
			return answer.Data, ""
		}
		connections := `query($p: ID) { userConnections(projectId: $p) { id name credentialsSaved } }`
		project := map[string]any{"p": "g_GlobalConfiguration"}
		// no guests: without the login no connection
		if data, _ := gql(connections, project); data != nil && fmt.Sprint(data["userConnections"]) != "[]" {
			t.Errorf("a guest sees %v", data)
		}
		sum := md5.Sum([]byte(sec.Get("cloudbeaver", "password")))
		data, failed := gql(`query($c: Object) { authLogin(provider: "local", credentials: $c) { authStatus } }`,
			map[string]any{"c": map[string]string{"user": apps.CloudBeaverUser, "password": strings.ToUpper(hex.EncodeToString(sum[:]))}})
		if failed != "" || fmt.Sprint(data["authLogin"]) != "map[authStatus:SUCCESS]" {
			t.Fatalf("login: %v %s", data, failed)
		}
		data, failed = gql(connections, project)
		list, _ := data["userConnections"].([]any)
		if failed != "" || len(list) != 1 || fmt.Sprint(list[0].(map[string]any)["name"]) != "classroom" || list[0].(map[string]any)["credentialsSaved"] != true {
			t.Fatalf("connections: %v %s", data, failed)
		}
		id := list[0].(map[string]any)["id"]
		// it connects with the saved password of student
		data, failed = gql(`mutation($id: ID!, $p: ID) { initConnection(id: $id, projectId: $p) { connected connectionError { message } } }`,
			map[string]any{"id": id, "p": "g_GlobalConfiguration"})
		if failed != "" || fmt.Sprint(data["initConnection"].(map[string]any)["connected"]) != "true" {
			t.Errorf("connect: %v %s", data, failed)
		}
		if _, out, _ := w.kingo(dir, "apps"); !strings.Contains(out, "CloudBeaver") {
			t.Errorf("kp apps:\n%s", out)
		}
	})

	t.Run("Jupyter, with its token, Python and Julia, and jupyter-mcp", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		token := sec.Get("jupyter", "token")
		jup := box(c, "jupyter")
		if code, _ := call(http.DefaultClient, "GET", jupyterURL+"/api/contents", ""); code != 403 && code != 401 {
			t.Errorf("Jupyter without its token: %d", code)
		}
		if code, out := call(http.DefaultClient, "GET", jupyterURL+"/api/contents/work", "", "Authorization", "token "+token); code != 200 {
			t.Errorf("Jupyter with its token: %d %.200s", code, out)
		}
		// the notebooks live in the project, the student's own files
		milp := "import pyomo.environ as pyo\nm = pyo.ConcreteModel()\nm.x = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))\n" +
			"m.y = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))\nm.profit = pyo.Objective(expr=5 * m.x + 4 * m.y, sense=pyo.maximize)\n" +
			"m.a = pyo.Constraint(expr=6 * m.x + 4 * m.y <= 24)\nm.b = pyo.Constraint(expr=m.x + 2 * m.y <= 6)\n" +
			"pyo.SolverFactory('appsi_highs').solve(m)\nimport psycopg\nprint('python', pyo.value(m.profit), psycopg.connect().execute('SELECT current_user').fetchone()[0])"
		jl := "using JuMP, HiGHS\nm = Model(HiGHS.Optimizer)\nset_silent(m)\n@variable(m, 0 <= x <= 10, Int)\n@variable(m, 0 <= y <= 10, Int)\n" +
			"@objective(m, Max, 5x + 4y)\n@constraint(m, 6x + 4y <= 24)\n@constraint(m, x + 2y <= 6)\noptimize!(m)\nprintln(\"julia \", objective_value(m))"
		os.WriteFile(filepath.Join(dir, "notebooks", "python.ipynb"), []byte(notebook("python3", "python", milp)), 0o644)
		os.WriteFile(filepath.Join(dir, "notebooks", "julia.ipynb"), []byte(notebook("julia-1.12", "julia", jl)), 0o644)
		for name, want := range map[string]string{"python": "python 20.0 agent", "julia": "julia 20.0"} {
			start := time.Now()
			out, err := w.podman("", "exec", jup, "jupyter", "nbconvert", "--to", "notebook", "--execute", "--stdout", "work/"+name+".ipynb")
			t.Logf("%s ran in %s", name, time.Since(start).Round(time.Second))
			if err != nil || !strings.Contains(out, want) {
				t.Errorf("%s: %v %.1500s", name, err, out)
			}
		}
		w.podmanOut(t, "exec", jup, "touch", "/home/jovyan/work/made-in-jupyter.txt")
		if fi, err := os.Stat(filepath.Join(dir, "notebooks", "made-in-jupyter.txt")); err != nil {
			t.Errorf("a file Jupyter made: %v", err)
		} else if uid, ok := statUID(fi); !ok || uid != uint32(os.Getuid()) {
			t.Errorf("a file Jupyter made belongs to %d", uid)
		}
		// no key for models in there
		if env := w.podmanOut(t, "exec", jup, "env"); strings.Contains(env, "OPENROUTER") || strings.Contains(env, "sk-or-") {
			t.Error("a key for models in Jupyter")
		}
		// jupyter-mcp: with Jupyter's token only
		if code, _, out := mcpCall("", "", mcpInit); code != 401 && code != 403 {
			t.Errorf("jupyter-mcp without the token: %d %.300s", code, out)
		}
		session := mcpSession(t, token)
		code, _, out := mcpCall(token, session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
		if code != 200 || !strings.Contains(out, "execute_code") || !strings.Contains(out, "list_notebooks") {
			t.Errorf("jupyter-mcp's tools: %d %.800s", code, out)
		}
	})

	t.Run("n8n runs code in Jupyter through jupyter-mcp", func(t *testing.T) {
		// part 6o: the credential jupyter, Bearer Auth with Jupyter's
		// token, only for Jupyter's name in the course's network; a
		// workflow's MCP Client node runs code in Jupyter's kernel with it.
		// Not just before the backups: n8n writes the statistics of these
		// runs a moment later, and the backups' "nothing changed" would
		// see them (CI run 47505832790); the Code node's test restarts n8n
		// in between.
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		token := sec.Get("jupyter", "token")
		jup := box(c, "jupyter")
		id := credentials(t, sec)["Jupyter (run code) httpBearerAuth"]
		if id == "" {
			t.Fatal("no credential jupyter")
		}
		code, out := call(n8nOwner(t, sec), "GET", n8nURL+"/rest/credentials/"+id+"?includeData=true", "", "browser-id", "test")
		if code != 200 || !strings.Contains(out, `"allowedHttpRequestDomains":"domains"`) || !strings.Contains(out, `"allowedDomains":"jupyter,`+jup+`"`) {
			t.Errorf("jupyter: %d %.500s", code, strings.ReplaceAll(out, token, "<token>"))
		}
		// run makes a workflow, webhook → MCP Client with execute_code at
		// endpoint, and runs it once (hookRun)
		run := func(name, path, endpoint string) (int, string, string) {
			return hookRun(t, sec, name, path, map[string]any{"name": "Jupyter", "type": "@n8n/n8n-nodes-langchain.mcpClient", "typeVersion": 1.1,
				"parameters": map[string]any{"serverTransport": "httpStreamable", "endpointUrl": endpoint, "authentication": "bearerAuth",
					"tool":      map[string]any{"__rl": true, "mode": "id", "value": "execute_code"},
					"inputMode": "json", "jsonInput": `{"code": "print('kingo', 6 * 7)"}`, "options": map[string]any{}},
				"credentials": map[string]any{"httpBearerAuth": map[string]any{"id": id, "name": "Jupyter (run code)"}}})
		}
		start := time.Now()
		// by Jupyter's name in the course's network (part 7a)
		code, out, why := run("Jupyter from n8n", "kingo-jupyter-01", "http://jupyter:8888/mcp")
		t.Logf("the run took %s", time.Since(start).Round(time.Millisecond))
		if code != 200 || !strings.Contains(out, "kingo 42") {
			n8nLog, _ := w.podman("", "logs", "--tail", "40", n8n)
			jupyterLog, _ := w.podman("", "logs", "--tail", "40", jup)
			t.Errorf("the workflow: %d %.1500s\nits error: %.1500s\nn8n's log:\n%s\nJupyter's log:\n%s", code, out, why,
				strings.ReplaceAll(n8nLog, token, "<token>"), strings.ReplaceAll(jupyterLog, token, "<token>"))
		}
		// a workflow from before part 7a, by the name of Jupyter's container
		if code, out, why := run("Jupyter from n8n, by its container's name", "kingo-jupyter-03", "http://"+jup+":8888/mcp"); code != 200 || !strings.Contains(out, "kingo 42") {
			t.Errorf("by the container's name: %d %.500s\nits error: %.1000s", code, out, why)
		}
		// the credential only for Jupyter: n8n refuses it for another
		// address, before it sends the token there
		code, out, why = run("Jupyter's token elsewhere", "kingo-jupyter-02", "http://langflow:7860/mcp")
		if code == 200 || !strings.Contains(why, "Domain not allowed") {
			t.Errorf("the token went elsewhere: %d %.500s\nits error: %.1000s", code, out, why)
		}
	})

	// parts 7e and 7f: jupyter-mcp-server 2.2.6 sent code to a kernel
	// before the kernel was ready or this call's client heard it, so the
	// output was lost although the code ran (CI run 47547661583). The image
	// makes every call wait until the kernel answers. Ten kernels, each
	// asked at once after its start, a kernel restarted and a running one:
	// every answer must hold the output; one miss fails, no second try.
	t.Run("jupyter-mcp gives the output of code on a kernel just started", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		token := sec.Get("jupyter", "token")
		mcpPatched(t, w, box(c, "jupyter"))
		session := mcpSession(t, token)
		for i := range 10 {
			code, out := call(http.DefaultClient, "POST", jupyterURL+"/api/kernels", `{"name":"python3"}`, "Authorization", "token "+token)
			var k struct {
				ID string `json:"id"`
			}
			if json.Unmarshal([]byte(out), &k); code != 201 || k.ID == "" {
				t.Fatalf("a new kernel: %d %.300s", code, out)
			}
			code, _, out = mcpCall(token, session, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"execute_code","arguments":{"code":"print('kingo', 6*7)","kernel_id":%q}}}`, 10+i, k.ID))
			call(http.DefaultClient, "DELETE", jupyterURL+"/api/kernels/"+k.ID, "", "Authorization", "token "+token)
			if code != 200 || !strings.Contains(out, "kingo 42") {
				t.Errorf("kernel %d of 10: %d %.400s", i+1, code, out)
			}
		}

		// a kernel started again, asked at once, three times; then ten
		// calls on that kernel while it runs and waits (part 7f): each
		// call's new client must hear the output too
		code, out := call(http.DefaultClient, "POST", jupyterURL+"/api/kernels", `{"name":"python3"}`, "Authorization", "token "+token)
		var k struct {
			ID string `json:"id"`
		}
		if json.Unmarshal([]byte(out), &k); code != 201 || k.ID == "" {
			t.Fatalf("a new kernel: %d %.300s", code, out)
		}
		defer call(http.DefaultClient, "DELETE", jupyterURL+"/api/kernels/"+k.ID, "", "Authorization", "token "+token)
		run := func(what string, n int) {
			t.Helper()
			code, _, out := mcpCall(token, session, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"execute_code","arguments":{"code":"print('kingo', %d*7)","kernel_id":%q}}}`, n, n, k.ID))
			if want := fmt.Sprintf("kingo %d", n*7); code != 200 || !strings.Contains(out, want) {
				t.Errorf("%s: %d %.400s", what, code, out)
			}
		}
		for i := range 3 {
			if code, out := call(http.DefaultClient, "POST", jupyterURL+"/api/kernels/"+k.ID+"/restart", "", "Authorization", "token "+token); code != 200 {
				t.Fatalf("restart %d: %d %.300s", i+1, code, out)
			}
			run(fmt.Sprintf("right after restart %d of 3", i+1), 100+i)
		}
		for i := range 10 {
			run(fmt.Sprintf("call %d of 10 on a running kernel", i+1), 200+i)
		}
	})

	t.Run("n8n reaches Langflow by its name, with the credential Langflow (run flows)", func(t *testing.T) {
		// part 7a: the address of a course's templates, the same in its
		// preview; a key of Langflow's for n8n, only for Langflow's name
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		id := credentials(t, sec)["Langflow (run flows) httpHeaderAuth"]
		if id == "" {
			t.Fatal("no credential Langflow (run flows)")
		}
		ask := func(name, path, url string) (int, string, string) {
			return hookRun(t, sec, name, path, map[string]any{"name": "Langflow", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4.2,
				"parameters":  map[string]any{"url": url, "authentication": "genericCredentialType", "genericAuthType": "httpHeaderAuth", "options": map[string]any{}},
				"credentials": map[string]any{"httpHeaderAuth": map[string]any{"id": id, "name": "Langflow (run flows)"}}})
		}
		// the variables' names, the OpenRouter key's second one among them
		if code, out, why := ask("Langflow from n8n", "kingo-langflow-01", "http://langflow:7860/api/v1/variables/"); code != 200 || !strings.Contains(out, `"name":"`+apps.OpenRouterVariable+`"`) {
			t.Errorf("Langflow from n8n: %d %.500s\nits error: %.1000s", code, out, why)
		}
		if code, out, why := ask("Langflow's key elsewhere", "kingo-langflow-02", "http://jupyter:8888/api/status"); code == 200 || !strings.Contains(why, "Domain not allowed") {
			t.Errorf("Langflow's key went elsewhere: %d %.500s\nits error: %.1000s", code, out, why)
		}
	})

	t.Run("Mail: a course's mailbox sends only to itself, an own one never", func(t *testing.T) {
		mailBox := box(c, "mail")
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		sql := func(q string) string {
			return w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qAtc", q)
		}
		asAgent := func(q string) (string, error) {
			return w.podman("", "exec", "-e", "PGPASSWORD="+sec.Postgres.Agent, pg, "psql", "-h", "127.0.0.1", "-U", "agent", "-d", "classroom", "-qAtc", q)
		}
		// the schema, its owner the service's role, not kingo
		if owner := sql("SELECT nspowner::regrole FROM pg_namespace WHERE nspname = 'n8n_workshop_mail'"); owner != "n8n_workshop_mail_container" {
			t.Errorf("the schema belongs to %q", owner)
		}
		img, _ := apps.Course{From: "2.0.0"}.Image("mail")
		w.podmanOut(t, "run", "-d", "--name", "kp-test-smtp", "--network", "kingo-pod-"+c, "--entrypoint", "python3", img.Ref(), "-c", fakeSMTP)
		defer w.podman("", "rm", "-f", "-t", "0", "kp-test-smtp")
		account := func(own bool) {
			t.Helper()
			script := "mkdir -p /data/far/INBOX/cur /data/far/INBOX/new /data/far/INBOX/tmp /data/far/Sent/cur /data/far/Sent/new /data/far/Sent/tmp " +
				"/data/far/Drafts/cur /data/far/Drafts/new /data/far/Drafts/tmp /data/far/Archive/cur /data/far/Archive/new /data/far/Archive/tmp" +
				" && printf pw > /data/password && chmod 600 /data/password && cat > /data/config.tmp && mv /data/config.tmp /data/config.json"
			if out, err := w.podman(mailConfig(own), "exec", "-i", mailBox, "sh", "-c", script); err != nil {
				t.Fatalf("the account: %v %s", err, out)
			}
		}
		// propose and approve a row as n8n would; wait until the service moved it
		row := func(mode, to string) string {
			t.Helper()
			id := sql("INSERT INTO n8n_workshop_mail.outbox (mode, to_addrs, subject, body) VALUES ('" + mode + "', ARRAY['" + to + "'], 'Hello', 'A test') RETURNING id")
			sql("SELECT status FROM n8n_workshop_mail.approve(" + id + ", 'tester')")
			return id
		}
		waitFor := func(id, want string) string {
			t.Helper()
			var got string
			for start := time.Now(); time.Since(start) < 90*time.Second; time.Sleep(2 * time.Second) {
				got = sql("SELECT status || ' ' || coalesce(error, '') FROM n8n_workshop_mail.outbox WHERE id = " + id)
				if strings.HasPrefix(got, want) {
					return got
				}
			}
			logs, _ := w.podman("", "logs", "--tail", "30", mailBox)
			t.Errorf("outbox %s: %q, want %s. The service's log:\n%s", id, got, want, logs)
			return got
		}

		// a course's mailbox: to its own plus address yes, to a stranger no
		account(false)
		if got := waitFor(row("send", "student+test@example.org"), "sent"); !strings.HasPrefix(got, "sent") {
			t.Logf("%s", got)
		}
		if got, _ := w.podman("", "exec", "kp-test-smtp", "cat", "/tmp/got.txt"); !strings.Contains(got, "TO student+test@example.org") {
			t.Errorf("the fake server got: %q", got)
		}
		if got := waitFor(row("send", "boss@example.com"), "failed"); !strings.Contains(got, "course mode: not an allowed address: boss@example.com") {
			t.Errorf("a stranger: %q", got)
		}
		if n, err := asAgent("SELECT count(*) FROM n8n_workshop_mail.outbox"); err != nil || n == "0" {
			t.Errorf("the agent reads a course's mail: %q %v", n, err)
		}

		// a person's own mailbox: it never sends; drafts wait for their switch
		account(true)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		if code, out, _ := w.kingo(dir, "mailbox", "status"); code != 0 || !strings.Contains(out, "student@example.org") {
			t.Errorf("kp mailbox status: %d %s", code, out)
		}
		if got := waitFor(row("send", "student@example.org"), "failed"); !strings.Contains(got, "an own mailbox never sends") {
			t.Errorf("own, send: %q", got)
		}
		draft := row("draft", "boss@example.com")
		if got := waitFor(draft, "approved drafts are off"); !strings.HasPrefix(got, "approved drafts are off") {
			t.Logf("%s", got)
		}
		if out, err := asAgent("SELECT count(*) FROM n8n_workshop_mail.outbox"); err == nil || !strings.Contains(out, "permission denied") {
			t.Errorf("the agent reads an own mailbox: %q %v", out, err)
		}
		if code, out, _ := w.kingoIn(dir, "no\n", "mailbox", "drafts", "on"); code != 0 || !strings.Contains(out, "Nothing changed.") {
			t.Errorf("drafts on, no: %d %s", code, out)
		}
		if code, out, errOut := w.kingoIn(dir, "yes\n", "mailbox", "drafts", "on"); code != 0 || !strings.Contains(out, "Drafts are on now.") {
			t.Errorf("drafts on: %d %s %s", code, out, errOut)
		}
		waitFor(draft, "drafted")

		// kp mailbox forget: the own mailbox's mails leave classroom with the
		// note, and the agent reads the (empty) tables again (code review of
		// step 6)
		if got := sql("SELECT to_regclass('n8n_workshop_mail.own_mailbox') IS NOT NULL"); got != "t" {
			t.Errorf("no note of the own mailbox: %q", got)
		}
		if code, out, errOut := w.kingoIn(dir, "yes\n", "mailbox", "forget"); code != 0 || !strings.Contains(out, "kingo-pod forgot the account") {
			t.Fatalf("kp mailbox forget: %d %s %s", code, out, errOut)
		}
		if got := sql("SELECT (SELECT count(*) FROM n8n_workshop_mail.outbox) || ' ' || (to_regclass('n8n_workshop_mail.own_mailbox') IS NULL)"); got != "0 true" {
			t.Errorf("after kp mailbox forget: %q", got)
		}
		if n, err := asAgent("SELECT count(*) FROM n8n_workshop_mail.outbox"); err != nil || n != "0" {
			t.Errorf("the agent after kp mailbox forget: %q %v", n, err)
		}
		// mailctl says so, and ends with 1
		if _, out, _ := w.kingo(dir, "mailbox", "status"); !strings.Contains(out, "Not set up yet") {
			t.Errorf("kp mailbox status after forget: %s", out)
		}
	})

	t.Run("the Code node runs in its own container, with Python and solvers", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		key := []string{"X-N8N-API-KEY", sec.N8n.KingoKey}
		// Python with HiGHS and Pyomo, then JavaScript, behind a webhook.
		// Not m.obj: n8n refuses the attribute obj before the code runs
		// ("Access to attribute 'obj' is disallowed", CI run 47408713886)
		py := "import highspy\nimport pyomo.environ as pyo\n" +
			"h = highspy.Highs()\nh.setOptionValue('output_flag', False)\n" +
			"x = h.addIntegral(lb=0, ub=10)\ny = h.addIntegral(lb=0, ub=10)\n" +
			"h.addConstr(6 * x + 4 * y <= 24)\nh.addConstr(x + 2 * y <= 6)\nh.maximize(5 * x + 4 * y)\n" +
			"m = pyo.ConcreteModel()\nm.x = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))\n" +
			"m.y = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))\n" +
			"m.profit = pyo.Objective(expr=5 * m.x + 4 * m.y, sense=pyo.maximize)\n" +
			"m.a = pyo.Constraint(expr=6 * m.x + 4 * m.y <= 24)\nm.b = pyo.Constraint(expr=m.x + 2 * m.y <= 6)\n" +
			"pyo.SolverFactory('appsi_highs').solve(m)\n" +
			"return [{'json': {'highs': h.getInfo().objective_function_value, 'pyomo': pyo.value(m.profit)}}]\n"
		node := func(id, name, typ string, version int, params map[string]any) map[string]any {
			return map[string]any{"id": id, "name": name, "type": typ, "typeVersion": version, "position": []int{0, 0}, "parameters": params}
		}
		hook := node("0f6c1d2e-0000-4000-8000-0000000000a1", "Webhook", "n8n-nodes-base.webhook", 2,
			map[string]any{"httpMethod": "GET", "path": "kingo-milp", "responseMode": "lastNode", "options": map[string]any{}})
		hook["webhookId"] = "0f6c1d2e-0000-4000-8000-0000000000a9"
		wf, _ := json.Marshal(map[string]any{"name": "MILP", "settings": map[string]any{},
			"nodes": []any{hook,
				node("0f6c1d2e-0000-4000-8000-0000000000a2", "Python", "n8n-nodes-base.code", 2, map[string]any{"language": "pythonNative", "pythonCode": py}),
				node("0f6c1d2e-0000-4000-8000-0000000000a3", "JavaScript", "n8n-nodes-base.code", 2, map[string]any{"jsCode": "return [{json: {...$input.first().json, js: true}}];"})},
			"connections": map[string]any{
				"Webhook": map[string]any{"main": [][]map[string]any{{{"node": "Python", "type": "main", "index": 0}}}},
				"Python":  map[string]any{"main": [][]map[string]any{{{"node": "JavaScript", "type": "main", "index": 0}}}}}})
		code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", string(wf), key...)
		var made struct{ ID string }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == "" {
			t.Fatalf("workflow: %d %.300s", code, out)
		}
		defer deleteWorkflow(t, n8nURL, made.ID, key)
		if code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows/"+made.ID+"/activate", "", key...); code != 200 {
			t.Fatalf("activate: %d %.300s", code, out)
		}
		// solves runs the workflow; the webhook comes a moment after the
		// activation
		solves := func() bool {
			code, out := call(http.DefaultClient, "GET", n8nURL+"/webhook/kingo-milp", "")
			for asked := time.Now(); code == 404 && time.Since(asked) < 30*time.Second; {
				time.Sleep(time.Second)
				code, out = call(http.DefaultClient, "GET", n8nURL+"/webhook/kingo-milp", "")
			}
			var got struct {
				Highs, Pyomo float64
				JS           bool
			}
			if json.Unmarshal([]byte(out), &got); code != 200 || got.Highs != 20 || got.Pyomo != 20 || !got.JS {
				t.Logf("the workflow: %d %.500s", code, out)
				return false
			}
			return true
		}
		// why a run failed: n8n's error of the last execution, its log and
		// the runners'
		why := func() string {
			_, last := call(http.DefaultClient, "GET", n8nURL+"/api/v1/executions?includeData=true&limit=1&workflowId="+made.ID, "", key...)
			var ex struct {
				Data []struct {
					Data struct {
						ResultData struct {
							Error            json.RawMessage
							LastNodeExecuted string
						}
					}
				}
			}
			json.Unmarshal([]byte(last), &ex)
			n8nLog, _ := w.podman("", "logs", "--tail", "40", n8n)
			runnersLog, _ := w.podman("", "logs", "--tail", "40", runners)
			out := ""
			if len(ex.Data) > 0 {
				out = fmt.Sprintf("in %s: %.1500s\n", ex.Data[0].Data.ResultData.LastNodeExecuted, ex.Data[0].Data.ResultData.Error)
			}
			return out + "n8n's log:\n" + n8nLog + "\nthe runners' log:\n" + runnersLog
		}
		start := time.Now()
		if !solves() {
			t.Fatalf("the workflow failed. %s", why())
		}
		t.Logf("the first run took %s", time.Since(start).Round(time.Millisecond))
		// n8n starts again, its runners run on: they find it again (code
		// review of part 6b)
		w.podmanOut(t, "restart", "-t", "10", n8n)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		start = time.Now()
		for !solves() {
			if time.Since(start) > 2*time.Minute {
				t.Fatalf("no Code node after n8n started again. %s", why())
			}
			time.Sleep(5 * time.Second)
		}
		t.Logf("after n8n started again, the Code node ran within %s", time.Since(start).Round(time.Second))
		if code, _ := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows/"+made.ID+"/deactivate", "", key...); code != 200 {
			t.Errorf("deactivate: %d", code)
		}
		// what code there could find: no secret but its own token
		env := w.podmanOut(t, "exec", runners, "env")
		for name, secret := range sec.Named() {
			if secret != "" && name != "the token between n8n and its runners" && strings.Contains(env, secret) {
				t.Errorf("%s in the runners' environment", name)
			}
		}
		if out, err := w.podman("", "exec", runners, "ls", "/home/node/.n8n"); err == nil {
			t.Errorf("n8n's folder in the runners' container: %s", out)
		}
		if !strings.Contains(w.podmanOut(t, "exec", n8n, "env"), "N8N_RUNNERS_MODE=external") {
			t.Error("n8n does not run its Code node outside")
		}
	})

	t.Run("backups", func(t *testing.T) {
		// what kingo compares to see new versions of the apps: ps names
		// the image as kingo ran it
		ps := w.podmanOut(t, "ps", "--filter", "name=^"+n8n+"$", "--format", "{{.Image}}")
		img, _ := apps.Course{From: "2.0.0"}.Image("n8n")
		if ps != img.Ref() {
			t.Errorf("ps names n8n's image %q, kingo-pod ran %q", ps, img.Ref())
		}
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		wf := `{"name":"Triage","nodes":[{"parameters":{},"id":"0f6c1d2e-0000-4000-8000-000000000002","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{}}`
		code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", wf, "X-N8N-API-KEY", sec.N8n.KingoKey)
		var made struct{ ID string }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == "" {
			t.Fatalf("workflow: %d %.300s", code, out)
		}
		code, out = call(http.DefaultClient, "POST", langflowURL+"/api/v1/flows/", `{"name":"Reply","data":{"nodes":[],"edges":[]}}`, "x-api-key", sec.Langflow.APIKey)
		var flow struct{ ID string }
		if json.Unmarshal([]byte(out), &flow); code/100 != 2 || flow.ID == "" {
			t.Fatalf("flow: %d %.300s", code, out)
		}
		w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qc",
			"CREATE TABLE public.mails (id serial PRIMARY KEY, subject text); INSERT INTO public.mails (subject) VALUES ('Where is my order?')")
		os.WriteFile(filepath.Join(dir, "notes.md"), []byte("my notes"), 0o644)

		save := func(args ...string) backup.About { t.Helper(); return w.saveBackup(t, dir, c, args...) }
		first := save()
		for _, part := range []string{backup.Files, backup.Database("classroom"), backup.Database("n8n"), backup.Database("langflow"),
			"n8n/" + made.ID + ".json", "langflow/" + flow.ID + ".json"} {
			if first.Parts[part] == "" {
				t.Errorf("no %s: %v", part, first.Parts)
			}
		}
		if len(first.Missing) > 0 || first.Executions {
			t.Errorf("first: %+v", first)
		}
		if n := len(first.Parts); n > 8 {
			t.Errorf("Langflow's examples in the backup? %d parts: %v", n, first.Parts)
		}

		// each dump goes back into an empty database
		for db, check := range map[string]string{
			"n8n":       `SELECT name FROM workflow_entity WHERE id = '` + made.ID + `'`,
			"langflow":  `SELECT name FROM flow WHERE id::text = '` + flow.ID + `'`,
			"classroom": `SELECT subject FROM public.mails`,
		} {
			raw, err := os.ReadFile(filepath.Join(first.Dir, filepath.FromSlash(backup.Database(db))))
			if err != nil {
				t.Fatal(err)
			}
			zr, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			sql, _ := io.ReadAll(zr)
			if db == "n8n" && strings.Contains(string(sql), "COPY public.execution_entity (") {
				t.Errorf("n8n's dump has executions")
			}
			// each -c in a transaction of its own: DROP DATABASE cannot run in one with others
			w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "postgres", "-q", "-c", "DROP DATABASE IF EXISTS back", "-c", "CREATE DATABASE back")
			if out, err := w.podman(string(sql), "exec", "-i", pg, "psql", "-U", "kingo", "-d", "back", "-q", "-v", "ON_ERROR_STOP=1"); err != nil {
				t.Errorf("%s back into an empty database: %v %.2000s", db, err, out)
				continue
			}
			got := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "back", "-qAtc", check)
			if want := map[string]string{"n8n": "Triage", "langflow": "Reply", "classroom": "Where is my order?"}[db]; got != want {
				t.Errorf("%s back: %q, want %q", db, got, want)
			}
		}

		// nothing changed, the apps restarted and set up again: the same
		// state (what n8n and Langflow write by themselves does not count)
		w.podmanOut(t, "restart", n8n, lf) // each with its own --stop-timeout (part 7g)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		second := save()
		if second.Same != first.Same {
			for part, sum := range second.Parts {
				if first.Parts[part] != sum && !strings.HasSuffix(part, ".json") {
					t.Errorf("%s changed though nothing did:\n%s", part, dumpDiff(t, first, second, part))
				}
			}
		}
		// executions on request
		if third := save("--executions"); third.Parts[backup.Executions] == "" || !third.Executions {
			t.Errorf("executions: %+v", third)
		}
	})

	// kingo undo (part 4g): a moment, then everything, one workflow and one
	// flow back, with their IDs
	t.Run("undo", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		key := []string{"X-N8N-API-KEY", sec.N8n.KingoKey}
		lfKey := []string{"x-api-key", sec.Langflow.APIKey}
		wf := `{"name":"Undo me","nodes":[{"parameters":{},"id":"0f6c1d2e-0000-4000-8000-000000000003","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{}}`
		code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", wf, key...)
		var made struct{ ID string }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == "" {
			t.Fatalf("workflow: %d %.300s", code, out)
		}
		code, out = call(http.DefaultClient, "POST", langflowURL+"/api/v1/flows/", `{"name":"Back","data":{"nodes":[],"edges":[]}}`, lfKey...)
		var flow struct{ ID string }
		if json.Unmarshal([]byte(out), &flow); code/100 != 2 || flow.ID == "" {
			t.Fatalf("flow: %d %.300s", code, out)
		}
		w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qc", "CREATE TABLE public.undo_rows (id int); INSERT INTO public.undo_rows VALUES (1)")
		os.WriteFile(filepath.Join(dir, "undo.md"), []byte("as it was"), 0o644)
		newCollection(t, sec, "undo_me", 2)
		qdrantBefore := collections(t, sec)
		if code, _, errOut := w.kingo(dir, "undo", "--to", "now"); code != 0 {
			t.Fatal(errOut)
		}
		list, _ := backup.List(w.places.Backups(c))
		saved := filepath.Base(list[0].Dir)
		if list[0].Why != backup.Saved || len(list[0].Missing) > 0 || list[0].Parts[backup.Snapshot("qdrant", "undo_me")] == "" {
			t.Fatalf("saved: %+v", list[0])
		}

		// then all of it changes
		if code, out := call(http.DefaultClient, "DELETE", n8nURL+"/api/v1/workflows/"+made.ID, "", key...); code != 200 {
			t.Fatalf("delete the workflow: %d %.300s", code, out)
		}
		if code, out := call(http.DefaultClient, "PATCH", langflowURL+"/api/v1/flows/"+flow.ID, `{"name":"Changed"}`, lfKey...); code != 200 {
			t.Fatalf("change the flow: %d %.300s", code, out)
		}
		w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qc", "INSERT INTO public.undo_rows VALUES (2)")
		os.WriteFile(filepath.Join(dir, "undo.md"), []byte("changed"), 0o644)
		qdrantCall(sec, "DELETE", "/collections/undo_me", "")
		newCollection(t, sec, "later", 1)

		code, out, errOut := w.kingo(dir, "undo", "--to", saved, "--what", "everything")
		if code != 0 || !strings.Contains(out, "✓ kingo-pod brought back ") {
			t.Fatalf("everything: %d %s %s", code, out, errOut)
		}
		sec, _ = apps.LoadSecrets(w.places.AppsSecrets(c))
		if code, out := call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows/"+made.ID, "", "X-N8N-API-KEY", sec.N8n.KingoKey); code != 200 || !strings.Contains(out, `"name":"Undo me"`) {
			t.Errorf("the workflow: %d %.300s", code, out)
		}
		if code, out := call(http.DefaultClient, "GET", langflowURL+"/api/v1/flows/"+flow.ID, "", "x-api-key", sec.Langflow.APIKey); code != 200 || !strings.Contains(out, `"name":"Back"`) {
			t.Errorf("the flow: %d %.300s", code, out)
		}
		if rows := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qAtc", "SELECT count(*) FROM public.undo_rows"); rows != "1" {
			t.Errorf("classroom: %s rows", rows)
		}
		if data, _ := os.ReadFile(filepath.Join(dir, "undo.md")); string(data) != "as it was" {
			t.Errorf("undo.md: %q", data)
		}
		// Qdrant's collections as they were: undo_me back, later gone (part 6d)
		if got := collections(t, sec); !maps.Equal(got, qdrantBefore) {
			t.Errorf("Qdrant: %v, want %v", got, qdrantBefore)
		}
		testClassroom(t, sec) // n8n decrypts its credentials, PostgreSQL takes the passwords
		if !slices.ContainsFunc(func() []backup.About { l, _ := backup.List(w.places.Backups(c)); return l }(), func(b backup.About) bool { return b.Why == backup.Undo }) {
			t.Error("no moment before the undo")
		}

		// one workflow and one flow, each gone, come back with their IDs
		key, lfKey = []string{"X-N8N-API-KEY", sec.N8n.KingoKey}, []string{"x-api-key", sec.Langflow.APIKey}
		call(http.DefaultClient, "DELETE", n8nURL+"/api/v1/workflows/"+made.ID, "", key...)
		call(http.DefaultClient, "DELETE", langflowURL+"/api/v1/flows/"+flow.ID, "", lfKey...)
		for _, what := range []string{"n8n/" + made.ID, "langflow/" + flow.ID} {
			if code, out, errOut := w.kingo(dir, "undo", "--to", saved, "--what", what); code != 0 {
				t.Errorf("%s: %d %s %s", what, code, out, errOut)
			}
		}
		if code, out := call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows/"+made.ID, "", key...); code != 200 || !strings.Contains(out, `"name":"Undo me"`) {
			t.Errorf("one workflow: %d %.300s", code, out)
		}
		if code, out := call(http.DefaultClient, "GET", langflowURL+"/api/v1/flows/"+flow.ID, "", lfKey...); code != 200 || !strings.Contains(out, `"name":"Back"`) {
			t.Errorf("one flow: %d %.300s", code, out)
		}
	})

	// a dump without the executions goes back, though rows point to them
	// (code review of 4g): n8n's own such keys, for the record, and one of
	// ours, as n8n's evaluations point to their executions
	t.Run("rows that point to executions", func(t *testing.T) {
		fks := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "n8n", "-qAtc",
			`SELECT conrelid::regclass || ' -> ' || confrelid::regclass FROM pg_constraint WHERE contype = 'f' `+
				`AND confrelid::regclass::text LIKE 'execution%' AND conrelid::regclass::text NOT LIKE 'execution%' ORDER BY 1`)
		t.Logf("n8n's foreign keys from other tables into its executions:\n%s", fks)
		w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "n8n", "-qc",
			"CREATE TABLE execution_kingo_probe (id int PRIMARY KEY); CREATE TABLE kingo_probe_ref (eid int REFERENCES execution_kingo_probe (id)); "+
				"INSERT INTO execution_kingo_probe VALUES (1); INSERT INTO kingo_probe_ref VALUES (1)")
		if code, _, errOut := w.kingo(dir, "undo", "--to", "now"); code != 0 {
			t.Fatal(errOut)
		}
		list, _ := backup.List(w.places.Backups(c))
		code, out, errOut := w.kingo(dir, "undo", "--to", filepath.Base(list[0].Dir), "--what", "n8n")
		if code != 0 {
			t.Fatalf("n8n back: %d %s %s", code, out, errOut)
		}
		if got := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "n8n", "-qAtc", "SELECT count(*) FROM kingo_probe_ref"); got != "1" {
			t.Errorf("rows that point to executions: %s", got)
		}
		w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "n8n", "-qc", "DROP TABLE kingo_probe_ref, execution_kingo_probe")
	})

	// Pack into one file, n8n anew (as on a new laptop: other IDs of the
	// credentials), then Load a packed file: the workflow and the flow come
	// back with their IDs, the workflow's credential by its name (part 4h)
	t.Run("pack and load", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		key := []string{"X-N8N-API-KEY", sec.N8n.KingoKey}
		credID := func() string {
			t.Helper()
			_, out := call(http.DefaultClient, "GET", n8nURL+"/api/v1/credentials?limit=250", "", key...)
			var list struct {
				Data []struct{ ID, Name, Type string }
			}
			json.Unmarshal([]byte(out), &list)
			for _, cr := range list.Data {
				if cr.Name == "PostgreSQL (classroom)" {
					return cr.ID
				}
			}
			t.Fatalf("no credential classroom: %.500s", out)
			return ""
		}
		wf := `{"name":"Packed","nodes":[{"parameters":{"operation":"executeQuery","query":"SELECT 1"},"id":"0f6c1d2e-0000-4000-8000-000000000004","name":"Query",` +
			`"type":"n8n-nodes-base.postgres","typeVersion":2.5,"position":[0,0],"credentials":{"postgres":{"id":"` + credID() + `","name":"classroom"}}}],"connections":{},"settings":{}}`
		code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", wf, key...)
		var made struct{ ID string }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == "" {
			t.Fatalf("workflow: %d %.300s", code, out)
		}
		// two more: all go back with one import (step 5, part 5a)
		var more []string
		for _, name := range []string{"Packed 2", "Packed 3"} {
			code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", `{"name":"`+name+`","nodes":[{"parameters":{},"id":"0f6c1d2e-0000-4000-8000-00000000000`+name[len(name)-1:]+
				`","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{}}`, key...)
			var w struct{ ID string }
			if json.Unmarshal([]byte(out), &w); code != 200 || w.ID == "" {
				t.Fatalf("%s: %d %.300s", name, code, out)
			}
			more = append(more, w.ID)
		}
		code, out = call(http.DefaultClient, "POST", langflowURL+"/api/v1/flows/", `{"name":"Packed flow","data":{"nodes":[],"edges":[]}}`, "x-api-key", sec.Langflow.APIKey)
		var flow struct{ ID string }
		if json.Unmarshal([]byte(out), &flow); code/100 != 2 || flow.ID == "" {
			t.Fatalf("flow: %d %.300s", code, out)
		}
		os.WriteFile(filepath.Join(dir, "packed.md"), []byte("as packed"), 0o644)
		code, out, errOut := w.kingo(dir, "projects", "pack", dir)
		if code != 0 || !strings.Contains(out, "✓ kingo-pod packed ") {
			t.Fatalf("pack: %d %s %s", code, out, errOut)
		}
		file := strings.TrimSpace(out[strings.LastIndex(out, "kp projects load ")+len("kp projects load "):])
		file = strings.Replace(file, "~", w.places.Home, 1)

		if code, out, errOut := w.kingo(dir, "undo", "--to", "beginning", "--what", "n8n"); code != 0 {
			t.Fatalf("n8n anew: %d %s %s", code, out, errOut)
		}
		sec, _ = apps.LoadSecrets(w.places.AppsSecrets(c))
		key = []string{"X-N8N-API-KEY", sec.N8n.KingoKey}
		call(http.DefaultClient, "DELETE", langflowURL+"/api/v1/flows/"+flow.ID, "", "x-api-key", sec.Langflow.APIKey)
		os.WriteFile(filepath.Join(dir, "packed.md"), []byte("changed"), 0o644)

		began := time.Now()
		code, out, errOut = w.kingo(dir, "projects", "load", file, dir)
		if code != 0 || !strings.Contains(out, "✓ kingo-pod loaded ") {
			t.Fatalf("load: %d %s %s", code, out, errOut)
		}
		t.Logf("the load took %s", time.Since(began).Round(time.Second))
		for i, id := range more {
			if code, out := call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows/"+id, "", key...); code != 200 || !strings.Contains(out, fmt.Sprintf(`"name":"Packed %d"`, i+2)) {
				t.Errorf("workflow %s: %d %.300s", id, code, out)
			}
		}
		code, out = call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows/"+made.ID, "", key...)
		if want := `"postgres":{"id":"` + credID() + `"`; code != 200 || !strings.Contains(out, `"name":"Packed"`) || !strings.Contains(out, want) {
			t.Errorf("the workflow, with %s: %d %.800s", want, code, out)
		}
		if code, out := call(http.DefaultClient, "GET", langflowURL+"/api/v1/flows/"+flow.ID, "", "x-api-key", sec.Langflow.APIKey); code != 200 || !strings.Contains(out, `"name":"Packed flow"`) {
			t.Errorf("the flow: %d %.300s", code, out)
		}
		if data, _ := os.ReadFile(filepath.Join(dir, "packed.md")); string(data) != "as packed" {
			t.Errorf("packed.md: %q", data)
		}
	})

	// the beginning: n8n, Langflow and classroom anew, with the course's
	// data and its templates (part 4h); n8n keeps the key that locks its
	// credentials
	t.Run("the beginning", func(t *testing.T) {
		n8nKey := w.podmanOut(t, "exec", n8n, "cat", "/home/node/.n8n/config")
		src := filepath.Join(w.home, "courses", "apps-2027")
		os.MkdirAll(filepath.Join(src, "app-templates", "n8n"), 0o755)
		os.MkdirAll(filepath.Join(src, "app-templates", "langflow"), 0o755)
		os.WriteFile(filepath.Join(src, "app-templates", "n8n", "welcome.json"), []byte(`{"id":"kingoWelcome0001","name":"Welcome","nodes":[{"parameters":{},`+
			`"id":"0f6c1d2e-0000-4000-8000-000000000005","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{}}`), 0o644)
		os.WriteFile(filepath.Join(src, "app-templates", "langflow", "welcome.json"), []byte(`{"id":"7d1b6a0e-5c3f-4e2a-9b8d-0a1b2c3d4e5f","name":"Welcome flow","data":{"nodes":[],"edges":[]}}`), 0o644)
		os.MkdirAll(filepath.Join(src, "course-data"), 0o755)
		os.WriteFile(filepath.Join(src, "course-data", "01-tables.sql"), []byte("CREATE TABLE public.products (id int PRIMARY KEY, name text);\n"), 0o644)
		os.WriteFile(filepath.Join(src, "course-data", "products.csv"), []byte("id,name\n1,Espresso\n2,\"Latte, large\"\n"), 0o644)
		// a schema of the course's own (code review of step 4)
		os.WriteFile(filepath.Join(src, "course-data", "02-mail.sql"), []byte("CREATE SCHEMA mail;\nCREATE TABLE mail.inbox (id int PRIMARY KEY, subject text);\n"), 0o644)
		os.WriteFile(filepath.Join(src, "course-data", "mail.inbox.csv"), []byte("id,subject\n1,Hello\n"), 0o644)
		if code, out, errOut := w.kingo(w.home, "course", "preview", src); code != 0 || !strings.Contains(out, "course-data/ changed") {
			t.Fatalf("preview: %d %s %s", code, out, errOut)
		}
		code, out, errOut := w.kingo(dir, "undo", "--to", "beginning", "--what", "everything")
		if code != 0 || !strings.Contains(out, "✓ kingo-pod started n8n, Langflow, Qdrant and course data anew, as at the start of the course.") {
			t.Fatalf("everything: %d %s %s", code, out, errOut)
		}
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		// only the course's templates, with their IDs
		code, out = call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows", "", "X-N8N-API-KEY", sec.N8n.KingoKey)
		var wfs struct{ Data []struct{ ID, Name string } }
		if json.Unmarshal([]byte(out), &wfs); code != 200 || len(wfs.Data) != 1 || wfs.Data[0].ID != "kingoWelcome0001" || wfs.Data[0].Name != "Welcome" {
			t.Errorf("n8n's workflows: %d %.500s", code, out)
		}
		code, out = call(http.DefaultClient, "GET", langflowURL+"/api/v1/flows/?get_all=true&remove_example_flows=true", "", "x-api-key", sec.Langflow.APIKey)
		var flows []struct{ ID, Name string }
		if json.Unmarshal([]byte(out), &flows); code != 200 || len(flows) != 1 || flows[0].ID != "7d1b6a0e-5c3f-4e2a-9b8d-0a1b2c3d4e5f" || flows[0].Name != "Welcome flow" {
			t.Errorf("Langflow's flows: %d %.500s", code, out)
		}
		if ids := credentials(t, sec); ids["PostgreSQL (classroom) postgres"] == "" || ids["OpenRouter (your key) openRouterApi"] == "" {
			t.Errorf("credentials: %v", ids)
		}
		testClassroom(t, sec)
		if got := collections(t, sec); len(got) != 0 {
			t.Errorf("Qdrant kept %v", got)
		}
		if w.podmanOut(t, "exec", n8n, "cat", "/home/node/.n8n/config") != n8nKey {
			t.Error("n8n has a new key")
		}
		if got := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qAtc", "SELECT string_agg(name, '|' ORDER BY id) FROM public.products"); got != "Espresso|Latte, large" {
			t.Errorf("the course data: %q", got)
		}
		if got := w.podmanOut(t, "exec", pg, "psql", "-U", "kingo", "-d", "classroom", "-qAtc", "SELECT to_regclass('public.undo_rows') IS NULL"); got != "t" {
			t.Error("classroom kept what was written there")
		}
		// the agent reads the course's tables
		if out, err := w.podman("", "exec", "-e", "PGPASSWORD="+sec.Postgres.Agent, pg, "psql", "-h", "127.0.0.1", "-U", "agent", "-d", "classroom", "-qAtc", "SELECT count(*) FROM public.products"); err != nil || out != "2" {
			t.Errorf("the agent reads products: %v %s", err, out)
		}
		// in the course's own schema: the agent reads, n8n's role writes
		if out, err := w.podman("", "exec", "-e", "PGPASSWORD="+sec.Postgres.Agent, pg, "psql", "-h", "127.0.0.1", "-U", "agent", "-d", "classroom", "-qAtc", "SELECT subject FROM mail.inbox"); err != nil || out != "Hello" {
			t.Errorf("the agent reads mail.inbox: %v %s", err, out)
		}
		if out, err := w.podman("", "exec", "-e", "PGPASSWORD="+sec.Postgres.Student, pg, "psql", "-h", "127.0.0.1", "-U", "student", "-d", "classroom", "-qAtc", "INSERT INTO mail.inbox VALUES (2, 'Re: Hello')"); err != nil {
			t.Errorf("n8n's role writes mail.inbox: %v %s", err, out)
		}
	})

	t.Run("kp apps", func(t *testing.T) {
		code, out, _ := w.kingo(dir, "apps")
		for _, want := range []string{"PostgreSQL      localhost:7460", "n8n             http://localhost:7706", "Langflow        http://localhost:9888"} {
			if i := strings.Index(out, want); code != 0 || i < 0 || !strings.HasPrefix(strings.TrimSpace(strings.SplitN(out[i+len(want):], "\n", 2)[0]), "runs") {
				t.Errorf("%d: no %q that runs in\n%s", code, want, out)
			}
		}
	})

	t.Run("a command of the course", func(t *testing.T) {
		code, out, errOut := w.kingo(filepath.Join(dir, "course-material"), "check-apps", "a b")
		for _, want := range []string{"accepting connections", `{"status":"ok"}`, "in " + filepath.Join(dir, "course-material") + " for " + c + ": a b"} {
			if code != 0 || !strings.Contains(out, want) {
				t.Errorf("%d: no %q in\n%s%s", code, want, out, errOut)
			}
		}
		// the course's file, copied by the command, in Langflow
		if got, err := w.podman("", "exec", lf, "cat", "/files-for-apps/ws1/data.csv"); err != nil || got != "id,name\n1,kingo" {
			t.Errorf("the course's data in Langflow: %v %q", err, got)
		}
	})

	t.Run("one course's apps at a time", func(t *testing.T) {
		other := w.course("other-2027", "n8n")
		code, _, errOut := w.kingo(other, "up")
		if code != 1 || !strings.Contains(errOut, "the apps of "+c+" are running now. Only the apps of one course can run at a time. Stop them first with: kp down") {
			t.Errorf("%d %s", code, errOut)
		}
		if len(w.ids("other-2027-preview")) != 0 {
			t.Error("the other course's apps started")
		}
	})

	t.Run("logs", func(t *testing.T) {
		code, out, _ := w.kingo(dir, "logs", "postgres")
		if code != 0 || !strings.Contains(out, "database system is ready to accept connections") {
			t.Errorf("%d %.500s", code, out)
		}
	})

	t.Run("no socket", func(t *testing.T) {
		out, _ := exec.Command("systemctl", "--user", "is-active", "podman.socket").CombinedOutput()
		if strings.TrimSpace(string(out)) == "active" {
			t.Error("podman.socket runs; kingo-pod must not need it")
		}
	})
}

// TestAppsLifecycleInPodman: the apps stopped, started, made anew and
// found again, in a course of its own beside TestAppsInPodman, so that the
// CI runs both at once (Frank, 5 Dec 2026: "können wir ci beschleunigen?").
// The course is apps-2027 again, for the same ports, with every app, so
// that down and up, a lost secrets file and PostgreSQL anew meet Jupyter
// and Mail too: after each, Jupyter answers with the token kingo-pod holds
// now, and Mail's container runs (jupyterAndMail). Mail's own connection to
// PostgreSQL needs a mailbox, which only TestAppsInPodman sets up. These
// subtests no longer meet the data TestAppsInPodman's subtests leave.
func TestAppsLifecycleInPodman(t *testing.T) {
	w, dir, c, _, _, first := startAllApps(t)
	pg, n8n, lf := box(c, "postgres"), box(c, "n8n"), box(c, "langflow")

	// down and up, with a port another program holds in between: up fails
	// at its check of the ports, then starts the same containers
	t.Run("down, then up: the same containers, after a port another program held", func(t *testing.T) {
		upAgain := false
		defer func() { // a failure before the last up: the later subtests still need the apps
			if !upAgain {
				if code, _, errOut := w.kingo(dir, "up"); code != 0 {
					t.Errorf("up for the later subtests: %d %s", code, errOut)
				}
			}
		}()
		if code, out := w.down(t, dir); code != 0 || !strings.Contains(out, "✓ The apps are stopped now. Your data in the apps stays.") {
			t.Fatalf("down: %d %s", code, out)
		}
		for name, s := range w.ids(c) {
			if !strings.HasSuffix(s, "exited") {
				t.Errorf("%s: %s", name, s)
			}
		}
		l, err := net.Listen("tcp", "127.0.0.1:7706")
		if err != nil {
			t.Fatal(err)
		}
		code, _, errOut := w.kingo(dir, "up")
		l.Close()
		if code != 1 || !strings.Contains(errOut, "port 7706, which n8n needs, is taken by another program") {
			t.Errorf("up with the port taken: %d %s", code, errOut)
		}
		upAgain = true // tried once: not again, also when it fails or hangs
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatalf("up after the port is free: %d %s", code, errOut)
		}
		again := w.ids(c)
		for name, s := range first {
			if now, ok := again[name]; !ok {
				t.Errorf("%s is gone", name)
			} else if idOf(now) != idOf(s) {
				t.Errorf("%s made anew", name)
			}
		}
		jupyterAndMail(t, w, c)
	})

	t.Run("n8n and Langflow keep their keys in their volumes", func(t *testing.T) {
		n8nKey := w.podmanOut(t, "exec", n8n, "cat", "/home/node/.n8n/config")
		lfKey := w.podmanOut(t, "exec", lf, "cat", "/app/data/secret_key")
		if !strings.Contains(n8nKey, "encryptionKey") || lfKey == "" {
			t.Fatalf("n8n: %.100s, Langflow: %d bytes", n8nKey, len(lfKey))
		}
		w.podmanOut(t, "rm", "-f", n8n, lf)
		if code, _, errOut := w.kingo(dir, "up"); code != 0 {
			t.Fatal(errOut)
		}
		if w.podmanOut(t, "exec", n8n, "cat", "/home/node/.n8n/config") != n8nKey || w.podmanOut(t, "exec", lf, "cat", "/app/data/secret_key") != lfKey {
			t.Error("a new key")
		}
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		testClassroom(t, sec)
	})

	t.Run("a lost secrets file costs no data", func(t *testing.T) {
		sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		wf := `{"name":"kept","nodes":[{"parameters":{},"id":"0f6c1d2e-0000-4000-8000-000000000001","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{}}`
		code, out := call(http.DefaultClient, "POST", n8nURL+"/api/v1/workflows", wf, "X-N8N-API-KEY", sec.N8n.KingoKey)
		var made struct{ ID string }
		if json.Unmarshal([]byte(out), &made); code != 200 || made.ID == "" {
			t.Fatalf("a workflow: %d %.300s", code, out)
		}
		newCollection(t, sec, "kept", 1)
		if err := os.Remove(w.places.AppsSecrets(c)); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := w.kingo(dir, "up")
		if code != 0 {
			t.Fatal(errOut)
		}
		// CloudBeaver keeps the password of its workspace: kp up says how to
		// give it a new one (part 6e)
		if !strings.Contains(errOut, "! CloudBeaver does not take the password kingo-pod has for it.") {
			t.Errorf("up after a lost secrets file:\n%s", errOut)
		}
		again, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
		if again.N8n.Password == sec.N8n.Password || again.Postgres.Student == sec.Postgres.Student {
			t.Error("the same passwords")
		}
		if code, _ := call(http.DefaultClient, "GET", n8nURL+"/api/v1/workflows/"+made.ID, "", "X-N8N-API-KEY", again.N8n.KingoKey); code != 200 {
			t.Errorf("the workflow: %d", code)
		}
		if again.Get("qdrant", "api-key") == sec.Get("qdrant", "api-key") || collections(t, again)["kept"] != "1" {
			t.Errorf("Qdrant after a lost secrets file: %v", collections(t, again))
		}
		testClassroom(t, again)
		// kingo's old keys went: one of each label is left
		code, out = call(n8nOwner(t, again), "GET", n8nURL+"/rest/api-keys", "", "browser-id", "test")
		t.Logf("GET /rest/api-keys: %d %.400s", code, out)
		if strings.Count(out, `"label":"kingo-pod"`) != 1 || strings.Count(out, `"label":"agent (kingo-pod)"`) != 1 {
			t.Errorf("keys: %.400s", out)
		}
		jupyterAndMail(t, w, c)
	})

	// CI runs 46565020212 and 46581155625: after PostgreSQL was made anew,
	// n8n and Langflow could not find it by Podman's DNS for a while. Now
	// each finds the others by fixed addresses in /etc/hosts.
	t.Run("PostgreSQL made anew: n8n and Langflow find it", func(t *testing.T) {
		for round := 1; round <= 2; round++ {
			w.podmanOut(t, "rm", "-f", "-t", "10", pg)
			if code, _, errOut := w.kingo(dir, "up"); code != 0 {
				t.Fatalf("round %d: %s", round, errOut)
			}
			sec, _ := apps.LoadSecrets(w.places.AppsSecrets(c))
			testClassroom(t, sec)
		}
		for _, app := range []string{n8n, lf} {
			if hosts := w.podmanOut(t, "exec", app, "cat", "/etc/hosts"); !strings.Contains(hosts, pg) {
				t.Errorf("%s's /etc/hosts:\n%s", app, hosts)
			}
		}
		jupyterAndMail(t, w, c)
	})

	// what an unclean shutdown leaves (kingo 1.x, WSL, 14 Sep 2026): a
	// container only Podman's storage holds, by n8n's name. buildah makes
	// one: Podman sees its containers only with --external.
	t.Run("a ghost takes n8n's name", func(t *testing.T) {
		w.down(t, dir)
		w.podmanOut(t, "rm", n8n) // its volume stays
		img, err := apps.Course{Name: c, From: "2.0.0"}.Image("n8n")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("buildah", "from", "--name", n8n, img.Ref())
		cmd.Env = w.env()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("buildah: %v %s", err, out)
		}
		// whole names: n8n's runners begin with n8n's name
		if names := w.podmanOut(t, "ps", "-a", "--format", "{{.Names}}"); slices.Contains(strings.Fields(names), n8n) {
			t.Fatalf("Podman knows the ghost: %s", names)
		}
		if names := w.podmanOut(t, "ps", "-a", "--external", "--format", "{{.Names}}"); !slices.Contains(strings.Fields(names), n8n) {
			t.Fatalf("no ghost: %s", names)
		}
		code, _, errOut := w.kingo(dir, "up")
		if code != 0 || !strings.Contains(errOut, "kingo-pod cleared what an unclean shutdown had left of "+n8n+".") {
			t.Fatalf("%d %s", code, errOut)
		}
		if !answers("http://127.0.0.1:7706/healthz/readiness") {
			t.Error("n8n does not answer")
		}
	})

	// an app that does not end on SIGTERM: kp down names it (part 6r).
	// sleep as a container's first process ignores SIGTERM, so Podman ends
	// it after n8n's 10 s; it stands in for an n8n of another course.
	t.Run("an app that does not stop within its time: kp down names it", func(t *testing.T) {
		img, err := apps.Course{Name: c, From: "2.0.0"}.Image("postgres")
		if err != nil {
			t.Fatal(err)
		}
		stubborn := "kingo-pod-stubborn-2027-n8n"
		w.podmanOut(t, "run", "-d", "--name", stubborn, "--label", "io.kp.course=stubborn-2027", "--entrypoint", "sleep", img.Ref(), "600")
		t.Cleanup(func() { w.podmanOut(t, "rm", "-f", stubborn) })
		code, _, errOut := w.kingo(dir, "down")
		if code != 0 || !strings.Contains(errOut, "! n8n of stubborn-2027 did not stop within 10 s. Podman ended it.") || strings.Count(errOut, "Podman ended it") != 1 {
			t.Errorf("down: %d %s", code, errOut)
		}
	})
}
