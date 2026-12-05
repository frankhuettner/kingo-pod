package apps

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestJupyterHooks(t *testing.T) {
	c := Course{Name: "om-2027", Offset: 2028, On: []string{"jupyter"}, From: "2.0.0", Dir: t.TempDir(),
		Keys: []Key{{Kind: "openrouter", Value: "sk-model", Apps: []string{"n8n", "langflow"}}}}
	var sec Secrets
	sec.Postgres.Agent = "agentpw"
	sec.App = map[string]map[string]string{"jupyter": {"token": "jt"}}
	a, _ := Lookup("jupyter")
	args, env := (&Manager{TZ: "Asia/Seoul"}).runArgs(c, a, sec, true, map[string]string{"jupyter": "10.89.3.16"})
	line := strings.Join(args, " ")
	if !strings.Contains(line, "-v "+filepath.Join(c.Dir, "notebooks")+":/home/jovyan/work") || !strings.Contains(line, "--userns keep-id:uid=1000,gid=100") || strings.Contains(line, "files-for-apps") {
		t.Errorf("args: %s", line)
	}
	for _, want := range []string{"JUPYTER_TOKEN=jt", "PGUSER=agent", "PGPASSWORD=agentpw", "PGHOST=kingo-pod-om-2027-postgres"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %s in %v", want, env)
		}
	}
	// no key for models: the agent runs code there
	if strings.Contains(strings.Join(env, " "), "sk-model") {
		t.Errorf("a key in Jupyter: %v", env)
	}
	access := AgentAccess(c, sec)
	if access.Env["JUPYTER_URL"] != "http://127.0.0.1:10916" || access.Env["JUPYTER_TOKEN"] != "jt" ||
		access.MCP["jupyter"] != (MCP{URL: "http://127.0.0.1:10916/mcp", TokenVar: "JUPYTER_TOKEN"}) {
		t.Errorf("the agent: %+v", access)
	}
	if OpenPage(a, sec) != "/lab?token=jt" {
		t.Errorf("open: %s", OpenPage(a, sec))
	}
	if login, _ := Login("jupyter", sec); !slices.Equal(login, [][2]string{{"Token", "jt"}}) {
		t.Errorf("login: %v", login)
	}
	if q, _ := Lookup("qdrant"); OpenPage(q, sec) != "/dashboard" {
		t.Errorf("Qdrant opens %s", OpenPage(q, sec))
	}
	// without n8n, no address for it
	if _, has := access.Env["N8N_JUPYTER_MCP_URL"]; has {
		t.Errorf("n8n's address without n8n: %+v", access.Env)
	}
}

// n8n reaches jupyter-mcp (part 6o): the credential jupyter, with the
// token, only for Jupyter's name in the course's network, and the agent
// knows that address.
func TestJupyterForN8n(t *testing.T) {
	c := Course{Name: "om-2027", Offset: 2028, On: []string{"n8n", "jupyter"}, From: "2.0.0", Dir: t.TempDir()}
	var sec Secrets
	sec.App = map[string]map[string]string{"jupyter": {"token": "jt"}}
	creds := wantedCredentials(c, sec)
	i := slices.IndexFunc(creds, func(x n8nCredential) bool { return x.Name == "Jupyter (run code)" })
	if i < 0 || creds[i].Type != "httpBearerAuth" || creds[i].Data["token"] != "jt" ||
		creds[i].Data["allowedHttpRequestDomains"] != "domains" || creds[i].Data["allowedDomains"] != "kingo-pod-om-2027-jupyter" {
		t.Errorf("n8n's credentials: %+v", creds)
	}
	if got := AgentAccess(c, sec).Env["N8N_JUPYTER_MCP_URL"]; got != "http://kingo-pod-om-2027-jupyter:8888/mcp" {
		t.Errorf("the address for n8n: %q", got)
	}
	// the variant ml: the same app, the same address (part 6m)
	c.Variants = map[string]string{"jupyter": "ml"}
	if got := AgentAccess(c, sec).Env["N8N_JUPYTER_MCP_URL"]; got != "http://kingo-pod-om-2027-jupyter:8888/mcp" {
		t.Errorf("the address for n8n with the variant ml: %q", got)
	}
	// a course without Jupyter: no credential for it
	c.On = []string{"n8n"}
	if slices.ContainsFunc(wantedCredentials(c, sec), func(x n8nCredential) bool { return x.Name == "Jupyter (run code)" }) {
		t.Error("the credential jupyter in a course without Jupyter")
	}
}

// The variant ml of Jupyter (part 6m) is the same app with another image:
// its port, token, MCP server and hooks stay; its image, memory and disk
// are the variant's.
func TestJupyterVariant(t *testing.T) {
	c := Course{Name: "ml-2027", Offset: 2040, On: []string{"jupyter"}, From: "2.0.0", Dir: t.TempDir(),
		Variants: map[string]string{"jupyter": "ml"}}
	if got := VariantsOf("2.0.0", "jupyter"); !slices.Equal(got, []string{"ml"}) {
		t.Errorf("variants of jupyter: %v", got)
	}
	if got := VariantsOf("2.0.0", "n8n"); got != nil {
		t.Errorf("variants of n8n: %v", got)
	}
	img, _ := c.Image("jupyter")
	plain, _ := Course{From: "2.0.0"}.Image("jupyter")
	// a variant this kingo-pod does not know: no empty image for podman pull
	if _, err := (Course{Name: "ml-2027", From: "2.0.0", Variants: map[string]string{"jupyter": "gpu"}}).Image("jupyter"); err == nil ||
		err.Error() != "the course ml-2027 chooses the variant gpu of jupyter, and this kingo-pod does not know it. Get a newer kingo-pod with: kp update" {
		t.Errorf("an unknown variant: %v", err)
	}
	if img.Repo != "ghcr.io/frankhuettner/kingo-pod-jupyter-ml" || plain.Repo != "ghcr.io/frankhuettner/kingo-pod-jupyter" {
		t.Errorf("images: %+v, without the variant %+v", img, plain)
	}
	base, _ := Lookup("jupyter")
	ml := base.Variants["ml"]
	a := c.Apps()[1]
	if a.Name != "jupyter" || a.Memory != ml.Memory || a.Disk != ml.Disk || a.Port != base.Port {
		t.Errorf("the app: %+v", a)
	}
	if got := c.DiskNeed([]string{"jupyter"}); got != int64(ml.Disk)<<20 {
		t.Errorf("disk: %d", got)
	}
	var sec Secrets
	sec.Postgres.Agent = "agentpw"
	sec.App = map[string]map[string]string{"jupyter": {"token": "mt"}}
	_, env := (&Manager{TZ: "Asia/Seoul"}).runArgs(c, a, sec, true, map[string]string{"jupyter": "10.89.3.16"})
	if !slices.Contains(env, "JUPYTER_TOKEN=mt") || !slices.Contains(env, "PGUSER=agent") {
		t.Errorf("env: %v", env)
	}
	access := AgentAccess(c, sec)
	if access.Env["JUPYTER_URL"] != "http://127.0.0.1:10928" || access.MCP["jupyter"] != (MCP{URL: "http://127.0.0.1:10928/mcp", TokenVar: "JUPYTER_TOKEN"}) {
		t.Errorf("the agent: %+v", access)
	}
}

// notebooks/ is a real folder before each start, as files-for-apps/ is: a
// link the agent put there does not hand Jupyter what it points to.
func TestNotebooksFolder(t *testing.T) {
	c := Course{Name: "om-2027", On: []string{"jupyter"}, From: "2.0.0", Dir: t.TempDir()}
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(c.Dir, "notebooks"))
	var said []string
	m := &Manager{Say: func(f string, a ...any) { said = append(said, f) }}
	if err := m.filesForApps(c); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"notebooks", FilesForApps} {
		if fi, err := os.Lstat(filepath.Join(c.Dir, f)); err != nil || !fi.IsDir() {
			t.Errorf("%s: %v %v", f, fi, err)
		}
	}
	if len(said) == 0 {
		t.Error("nothing said of the link")
	}
}
