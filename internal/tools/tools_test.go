package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWrite(t *testing.T) {
	programs := t.TempDir()
	p := Paths{Node: "/x/node", Browser: "/x/it's chrome", Playwright: "/x/pw"}
	dir, err := Write(programs, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bin/look", "bin/clickthrough", "bin/browser-mcp", "launch.sh"} {
		path := filepath.Join(dir, name)
		fi, err := os.Stat(path)
		if err != nil || (fi.Mode().Perm() != 0o755) != (name == "launch.sh") {
			t.Fatalf("%s: %v %v", name, fi, err)
		}
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), "__") {
			t.Errorf("%s keeps a placeholder:\n%s", name, data)
		}
		if out, err := exec.Command("bash", "-n", path).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	// the shims say what to do when the copies are not there
	out, err := exec.Command(filepath.Join(dir, "bin", "look"), "page.html").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "look: Node.js is not there yet. Ask the student to run this in their own terminal:  kp update") {
		t.Errorf("look without a browser: %v %s", err, out)
	}
	out, err = exec.Command(filepath.Join(dir, "bin", "clickthrough"), "--help").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "clickthrough try.cjs") {
		t.Errorf("clickthrough --help: %v %s", err, out)
	}
	out, _ = exec.Command(filepath.Join(dir, "bin", "clickthrough"), "--dev", "05173", "x.cjs").CombinedOutput()
	if !strings.Contains(string(out), "without leading zeros") {
		t.Errorf("--dev 05173: %s", out)
	}
	// browser-mcp: kingo's settings only, and it says what to do without the copies
	out, err = exec.Command(filepath.Join(dir, "bin", "browser-mcp"), "--isolated").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "it takes no arguments") {
		t.Errorf("browser-mcp --isolated: %v %s", err, out)
	}
	out, err = exec.Command(filepath.Join(dir, "bin", "browser-mcp")).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Node.js is not there yet") {
		t.Errorf("browser-mcp without Node.js: %v %s", err, out)
	}
	mcp, _ := os.ReadFile(filepath.Join(dir, "bin", "browser-mcp"))
	start := string(mcp)[strings.Index(string(mcp), "\nrun "):]
	for _, want := range []string{"lib/entry/mcp.js", "--no-webmcp", "--block-service-workers", "--headless", "--ignore-roots",
		`--output-dir "$out"`, "KINGO_BROWSER_MCP=1", `--executable-path "$browser"`} {
		if !strings.Contains(string(mcp), want) {
			t.Errorf("browser-mcp lacks %q", want)
		}
	}
	// what would open more: files, other browsers, a port
	for _, not := range []string{"--allow-unrestricted-file-access", "--isolated", "--port", "--cdp-endpoint", "--extension", "--endpoint"} {
		if strings.Contains(start, not) {
			t.Errorf("browser-mcp starts the server with %s", not)
		}
	}
	// one launcher: each script sources it, and only it starts Node.js
	launch, _ := os.ReadFile(filepath.Join(dir, "launch.sh"))
	if !strings.Contains(string(launch), `--require "$here/setup.js"`) || strings.Contains(string(launch), "__") {
		t.Errorf("launch.sh:\n%s", launch)
	}
	for _, name := range []string{"bin/look", "bin/clickthrough", "bin/browser-mcp"} {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		if !strings.Contains(string(data), `. "$here/launch.sh"`) || strings.Contains(string(data), `exec "$node"`) {
			t.Errorf("%s does not start through launch.sh", name)
		}
	}

	// the same again: the same folder; other paths: another, and the one before stays
	if again, err := Write(programs, p); err != nil || again != dir {
		t.Errorf("again: %s %v", again, err)
	}
	os.Chtimes(dir, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	p2 := p
	p2.Node = "/y/node"
	dir2, err := Write(programs, p2)
	if err != nil || dir2 == dir {
		t.Fatalf("new paths: %s %v", dir2, err)
	}
	p3 := p
	p3.Node = "/z/node"
	dir3, _ := Write(programs, p3)
	if _, err := os.Stat(dir2); err != nil {
		t.Error("the one before went")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the oldest stayed")
	}
	if _, err := os.Stat(dir3); err != nil {
		t.Error(err)
	}

	// psql: only with Paths.Psql, as a link to it, in a folder of its own
	// (part 7k)
	if _, err := os.Lstat(filepath.Join(dir3, "bin", "psql")); err == nil {
		t.Error("a psql without Paths.Psql")
	}
	p4 := p3
	p4.Psql = "/x/kp"
	dir4, err := Write(programs, p4)
	if err != nil || dir4 == dir3 {
		t.Fatalf("with psql: %s %v", dir4, err)
	}
	if target, err := os.Readlink(filepath.Join(dir4, "bin", "psql")); err != nil || target != "/x/kp" {
		t.Errorf("bin/psql: %q %v", target, err)
	}
}

// The dev server's port: one check for clickthrough --dev and browser-mcp
// (launch.sh): not an app's port, not nono's proxy, a port.
func TestDevPortProblem(t *testing.T) {
	dir, err := Write(t.TempDir(), Paths{Node: "/x/node", Browser: "/x/chrome", Playwright: "/x/pw"})
	if err != nil {
		t.Fatal(err)
	}
	for port, want := range map[string]string{"5173": "", "05173": "without leading zeros", "70000": "is not a port", "5678": "a port of the course's apps",
		"8080": "nono's proxy", "": "without leading zeros"} {
		cmd := exec.Command("bash", "-c", `me=t; here=$1; . "$here/launch.sh"; dev_port_problem "$2"`, "x", dir, port)
		cmd.Env = []string{"KINGO_APP_PORTS=5678 7860", "HTTPS_PROXY=http://nono:secret@127.0.0.1:8080", "PATH=/usr/bin:/bin"}
		out, _ := cmd.CombinedOutput()
		if want == "" && len(out) != 0 || want != "" && !strings.Contains(string(out), want) {
			t.Errorf("%q: %q, want %q", port, out, want)
		}
	}
}

// Ready: the three copies and the MCP server of playwright-core.
func TestReady(t *testing.T) {
	d := t.TempDir()
	p := Paths{Node: filepath.Join(d, "node"), Browser: filepath.Join(d, "chrome"), Playwright: filepath.Join(d, "pw")}
	if p.Ready() {
		t.Error("ready without anything")
	}
	os.WriteFile(p.Node, nil, 0o755)
	os.WriteFile(p.Browser, nil, 0o755)
	mcp := filepath.Join(p.Playwright, "node_modules", "playwright-core", "lib", "entry", "mcp.js")
	if p.Ready() {
		t.Error("ready without the MCP server")
	}
	os.MkdirAll(filepath.Dir(mcp), 0o755)
	os.WriteFile(mcp, nil, 0o644)
	if !p.Ready() {
		t.Error("not ready with all")
	}
}

func TestBrowserNote(t *testing.T) {
	if n := BrowserNote(5173); !strings.Contains(n, "port 5173") || strings.Contains(n, "$KINGO") || !strings.Contains(n, "opens no file") {
		t.Errorf("%s", n)
	}
}

func TestBriefingNamesBoth(t *testing.T) {
	for _, want := range []string{"look <file.html>", "clickthrough <script.cjs>", "--dev <port>", "$KINGO_DEV_PORT", "kp projects browser on"} {
		if !strings.Contains(Briefing, want) {
			t.Errorf("the briefing lacks %q", want)
		}
	}
}
