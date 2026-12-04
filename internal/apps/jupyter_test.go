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
