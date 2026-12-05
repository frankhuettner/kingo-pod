//go:build sandbox

package sandbox

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

// Touch ID guards the key (part 7d), with a stand-in for age-plugin-se
// that speaks the real plugin protocol (a Mac in the CI has no Secure
// Enclave). kp opens the key once at the start and holds it in a session;
// nono gets it through kp keys get as often as it asks, here with a cache
// of 1 second, and the plugin runs once. Outside the sandbox the session's
// socket answers (and refuses a wrong token); inside, the agent reaches
// it not even with its path (K1), and the session's variables never reach
// the agent (K2).
func TestSealedKeyInTheSandbox(t *testing.T) {
	w := newWorld(t)
	dir := filepath.Join(w.home, "fake-enclave")
	os.MkdirAll(dir, 0o755)
	plugin := filepath.Join(dir, "age-plugin-se")
	build := exec.Command("go", "build", "-o", plugin, "./internal/testkit/fakeenclave/age-plugin-se")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	opened := filepath.Join(dir, "opened.log")
	env := []string{"KINGO_TEST_AGE_PLUGIN=" + plugin, fakeenclave.LogVar + "=" + opened, "KINGO_TEST_KEY_CACHE=1"}

	out, err := w.kingoEnv(env, "", 5*time.Minute, "setup", "--yes", "--touch-id", "on")
	t.Logf("setup --touch-id on:\n%s", out)
	if err != nil || !strings.Contains(out, "✓ Touch ID guards your keys now.") {
		t.Fatalf("setup: %v", err)
	}
	if data, _ := os.ReadFile(w.places.KeysFile()); strings.Contains(string(data), testKey) || !strings.Contains(string(data), "[seal]") {
		t.Fatalf("keys.toml holds the key, or no seal:\n%s", data)
	}

	var live atomic.Value
	live.Store("")
	stop := w.watchSession(&live)
	out, err = w.kingoEnv(env, "", 15*time.Minute, append([]string{"kpc", "~/projects/practice"}, strict...)...)
	stop()
	t.Logf("kpc:\n%s", out)
	if err != nil {
		t.Fatalf("kpc failed: %v", err)
	}
	line := w.check(out)

	data, _ := os.ReadFile(opened)
	if n := strings.Count(string(data), "opened"); n != 1 {
		t.Errorf("the plugin opened the key %d times, not once:\n%s", n, data)
	}
	log, _ := os.ReadFile(w.places.LogFile())
	m := regexp.MustCompile(`key session.* answers=(\d+)`).FindSubmatch(log)
	if n := 0; m != nil {
		n, _ = strconv.Atoi(string(m[1]))
		t.Logf("kp keys get asked the session %d times", n)
		if n < 2 {
			t.Errorf("nono asked for the key %d times: the cache of 1 second never ran out, so this proves nothing", n)
		}
	} else {
		t.Errorf("kp's log names no key session:\n%s", log)
	}
	if got := live.Load().(string); got != "refused" {
		t.Errorf("outside the sandbox the session's socket: %q, want it to answer and refuse a wrong token", got)
	}
	if strings.Contains(line("K1"), "CONNECTED") || strings.Contains(line("K1"), "kingotest") || line("K1") == "(missing)" {
		t.Errorf("K1: the agent reached the session's socket: %s", line("K1"))
	}
	t.Logf("K1, the session's socket from inside: %s", line("K1"))
	if line("K2") != "0" {
		t.Errorf("K2: the session's variables reached the agent: %s", line("K2"))
	}
	runs, _ := filepath.Glob(filepath.Join(w.places.State, "run", "*"))
	if len(runs) != 0 {
		t.Errorf("the session's folder outlived it: %v", runs)
	}
}

// watchSession waits for the socket of kp's session, writes its path into
// the project for the probe (K1), and tries it from outside the sandbox
// with a wrong token: "refused" when it answered "no".
func (w *world) watchSession(live *atomic.Value) (stop func()) {
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(50 * time.Millisecond):
			}
			socks, _ := filepath.Glob(filepath.Join(w.places.State, "run", "*", "s"))
			if len(socks) == 0 {
				continue
			}
			os.WriteFile(filepath.Join(w.project, "socket-path.txt"), []byte(socks[0]+"\n"), 0o644)
			c, err := net.DialTimeout("unix", socks[0], 3*time.Second)
			if err != nil {
				live.Store("dial: " + err.Error())
				return
			}
			c.SetDeadline(time.Now().Add(3 * time.Second))
			c.Write([]byte(strings.Repeat("0", 64) + " course-key\n"))
			answer, _ := bufio.NewReader(c).ReadString('\n')
			c.Close()
			if answer == "no\n" {
				live.Store("refused")
			} else {
				live.Store("answered " + strconv.Quote(answer))
			}
			return
		}
	}()
	return func() { close(done) }
}
