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
	for _, name := range []string{"bin/look", "bin/clickthrough", "bin/browser-mcp"} {
		path := filepath.Join(dir, name)
		fi, err := os.Stat(path)
		if err != nil || fi.Mode().Perm() != 0o755 {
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
	if err == nil || !strings.Contains(string(out), "the browser is not there yet. Ask the student to run this in their own terminal:  kp update") {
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
	for _, want := range []string{"--require " + `"$here/setup.js"`, "lib/entry/mcp.js", "--no-webmcp", "--block-service-workers", "--headless",
		"KINGO_BROWSER_MCP=1", "--executable-path " + `"$browser"`} {
		if !strings.Contains(string(mcp), want) {
			t.Errorf("browser-mcp lacks %q", want)
		}
	}
	for _, not := range []string{"--isolated", "--port", "--cdp-endpoint", "--extension", "--endpoint"} {
		if strings.Contains(strings.SplitN(string(mcp), "exec ", 2)[1], not) {
			t.Errorf("browser-mcp starts the server with %s", not)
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
}

func TestBriefingNamesBoth(t *testing.T) {
	for _, want := range []string{"look <file.html>", "clickthrough <script.cjs>", "--dev <port>", "$KINGO_DEV_PORT", "kp projects browser on"} {
		if !strings.Contains(Briefing, want) {
			t.Errorf("the briefing lacks %q", want)
		}
	}
}
