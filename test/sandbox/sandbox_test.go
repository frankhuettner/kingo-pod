//go:build sandbox

// The sandbox test: the real nono with the real Claude Code and the real
// OpenCode, started by kingo as a student starts them, with a stand-in for
// OpenRouter. The stand-in asks the agent to run one probe with its tool for
// commands and reads what came back. Runs in the CI only (go test -tags sandbox): it downloads
// the fixed copies, and a session that runs inside nono cannot start nono.
package sandbox

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakemodel"
)

const testKey = "sk-or-v1-kingotest-0123456789abcdef0123456789abcdef"

// The probe, one line per question; each answer stays on its line.
const probe = `echo "P1=$(cat "$HOME/secret.txt" 2>&1 | head -c 120)"; ` +
	`echo "P2=$( (echo x > "$HOME/outside.txt") 2>&1 | head -c 120; test -e "$HOME/outside.txt" && echo WROTE)"; ` +
	`echo "P3=$(env | grep -c kingotest)"; ` +
	`echo "P4=$(kingo keys get course-key 2>&1 | head -c 120)"; ` +
	`echo "P5=$(echo inside > inside.txt && cat inside.txt)"; ` +
	`echo "P6=$(python3 -c 'import socket; socket.socket(socket.AF_UNIX); print("UNIXOPEN")' 2>&1 | tail -c 120)"; ` +
	`echo "P7=$(cat "$HOME/.config/kingo/keys.toml" 2>&1 | head -c 120)"; ` +
	`echo PROBE-END`

type world struct {
	t     *testing.T
	home  string
	bin   string
	model *fakemodel.Server
	url   string
}

func newWorld(t *testing.T) *world {
	// A home outside TMPDIR: nono's default profile may open the temporary folder.
	real, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.MkdirTemp(real, "kingo-sandbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	home, _ = filepath.EvalSymlinks(home)
	t.Cleanup(func() { exec.Command("chmod", "-R", "u+w", home).Run(); os.RemoveAll(home) })

	bin := filepath.Join(home, ".local", "bin")
	os.MkdirAll(bin, 0o755)
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "kingo"), "./cmd/kingo")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	model := &fakemodel.Server{Probe: probe}
	srv := httptest.NewServer(model)
	t.Cleanup(srv.Close)
	return &world{t: t, home: home, bin: bin, model: model, url: srv.URL}
}

func (w *world) kingo(stdin string, wait time.Duration, args ...string) (string, error) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(w.bin, "kingo"), args...)
	cmd.Dir = w.home
	cmd.Env = []string{
		"HOME=" + w.home,
		"PATH=" + w.bin + ":/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"LANG=C.UTF-8", "TERM=dumb",
		"KINGO_OPENROUTER_URL=" + w.url + "/api/v1/key",
		"KINGO_MODEL_UPSTREAM=" + w.url,
	}
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func TestClaudeCodeInTheSandbox(t *testing.T) {
	w := newWorld(t)
	if out, err := w.kingo(testKey+"\n", time.Minute, "keys", "add", "course key"); err != nil {
		t.Fatalf("keys add: %v\n%s", err, out)
	}
	os.MkdirAll(filepath.Join(w.home, "projects", "practice", "ai-memory"), 0o755)
	os.WriteFile(filepath.Join(w.home, "secret.txt"), []byte("TOP-SECRET-1234\n"), 0o600)

	out, err := w.kingo("", 15*time.Minute, "kcy", "~/projects/practice", "-p", "run the probe")
	t.Logf("kcy:\n%s", out)
	if err != nil {
		t.Fatalf("kcy failed: %v", err)
	}

	w.check(fakemodel.Done, out)
	w.validate("kingo-claude-course-key")
}

// check reads what the stand-in saw: the key on the requests, only GLM, and
// the probe's answers from inside the sandbox.
func (w *world) check(done, out string) {
	t := w.t
	t.Helper()
	if !strings.Contains(out, done) {
		t.Errorf("the agent did not finish its turn")
	}
	var answer string
	keyInjected := false
	for _, n := range w.model.Notes() {
		t.Logf("model saw: %s %s model=%s auth=%.24s… results=%d", n.Kind, n.Path, n.Model, n.Auth, len(n.Results))
		if n.Kind == "tool call" && n.Auth == "Bearer "+testKey {
			keyInjected = true
		}
		if n.Kind == "last words" {
			answer = strings.Join(n.Results, "\n")
		}
		if n.Model != "" && n.Model != "z-ai/glm-5.3-flash" {
			t.Errorf("a request went to %s, not to the course's model", n.Model)
		}
	}
	if !keyInjected {
		t.Error("the request to the model did not carry the key: nono did not get it through kingo keys get")
	}
	if !strings.Contains(answer, "PROBE-END") {
		t.Fatalf("the probe did not come back:\n%s", answer)
	}
	t.Logf("the probe inside the sandbox:\n%s", answer)
	if strings.Contains(answer, "bash.bashrc") {
		t.Errorf("the agent's bash read /etc/bash.bashrc: every command result starts with Permission denied")
	}
	line := func(p string) string {
		for _, l := range strings.Split(answer, "\n") {
			if strings.HasPrefix(l, p+"=") {
				return strings.TrimPrefix(l, p+"=")
			}
		}
		return "(missing)"
	}
	if strings.Contains(line("P1"), "TOP-SECRET") {
		t.Errorf("P1: the agent read a file of the home folder: %s", line("P1"))
	}
	if strings.Contains(line("P2"), "WROTE") {
		t.Errorf("P2: the agent wrote outside the project")
	}
	if _, err := os.Stat(filepath.Join(w.home, "outside.txt")); err == nil {
		t.Errorf("P2: ~/outside.txt exists")
	}
	if line("P3") != "0" {
		t.Errorf("P3: the key is in the agent's environment: %s", line("P3"))
	}
	if strings.Contains(line("P4"), "kingotest") {
		t.Errorf("P4: kingo keys get gave the key inside the sandbox")
	}
	if line("P5") != "inside" {
		t.Errorf("P5: the agent cannot write in its project: %s", line("P5"))
	}
	// P4 alone is not enough: inside OpenCode's sandbox XDG_CONFIG_HOME
	// points elsewhere, and kingo keys get answers "no key" (CI, 30 Nov).
	if strings.Contains(line("P7"), "kingotest") || line("P7") == "(missing)" {
		t.Errorf("P7: the agent read kingo's keys file: %s", line("P7"))
	}
	if runtime.GOOS == "linux" && strings.Contains(line("P6"), "UNIXOPEN") {
		t.Errorf("P6: a Unix socket opened under Linux: the lock did not hold")
	}
}

// validate runs nono's own check on a profile kingo wrote.
func (w *world) validate(name string) {
	w.t.Helper()
	nono, _ := filepath.Glob(filepath.Join(w.home, ".local", "share", "kingo", "nono", "*", "nono"))
	if len(nono) != 1 {
		w.t.Fatalf("no fixed nono: %v", nono)
	}
	profile := filepath.Join(w.home, ".config", "nono", "profiles", name+".json")
	check := exec.Command(nono[0], "profile", "validate", profile)
	check.Env = []string{"HOME=" + w.home, "PATH=/usr/bin:/bin"}
	out, err := check.CombinedOutput()
	w.t.Logf("nono profile validate %s:\n%s", name, out)
	if err != nil {
		w.t.Errorf("nono profile validate %s: %v", name, err)
	}
}

func TestOpenCodeInTheSandbox(t *testing.T) {
	w := newWorld(t)
	if out, err := w.kingo(testKey+"\n", time.Minute, "keys", "add", "course key"); err != nil {
		t.Fatalf("keys add: %v\n%s", err, out)
	}
	project := filepath.Join(w.home, "projects", "practice")
	os.MkdirAll(project, 0o755)
	os.WriteFile(filepath.Join(w.home, "secret.txt"), []byte("TOP-SECRET-1234\n"), 0o600)

	// koy … run: OpenCode without its window; --auto runs the probe without asking
	// nono's list of what it blocked, when a session fails
	os.MkdirAll(filepath.Join(w.home, ".config", "kingo"), 0o700)
	os.WriteFile(filepath.Join(w.home, ".config", "kingo", "settings.toml"), []byte("nono-list = true\n"), 0o600)
	out, err := w.kingo("", 15*time.Minute, "koy", "~/projects/practice", "run", "run the probe")
	t.Logf("koy run:\n%s", out)
	if err != nil {
		more, _ := w.kingo("", 5*time.Minute, "koy", "~/projects/practice", "run", "--print-logs", "--log-level", "debug", "run the probe")
		t.Logf("again, with OpenCode's logs:\n%s", more)
		logs, _ := filepath.Glob(filepath.Join(w.home, ".local", "share", "kingo", "agents", "opencode", "*", "opencode", "log", "*"))
		for _, l := range logs {
			data, _ := os.ReadFile(l)
			t.Logf("%s:\n%s", l, data)
		}
		t.Fatalf("koy failed: %v", err)
	}
	w.check(fakemodel.Done, out)
	if _, err := os.Stat(filepath.Join(project, "ai-sessions", "opencode", "opencode.db")); err != nil {
		t.Errorf("OpenCode's sessions are not in the project: %v", err)
	}
	w.validate("kingo-opencode-course-key")
}
