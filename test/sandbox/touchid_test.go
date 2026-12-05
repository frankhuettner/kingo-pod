//go:build sandbox

package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

// Touch ID guards the key (part 7d), with a stand-in for age-plugin-se
// that speaks the real plugin protocol: Touch ID itself the CI cannot
// press. kp opens the keys once at the start and holds the file key in a
// session; nono gets the key through kp keys get as often as it asks, here
// with a cache of 1 second, and the plugin runs once. Outside the sandbox
// the session's socket answers, and refuses this test (not kp, not
// started by nono); inside, the agent's connect is refused even with the
// socket's path (K1), and the session's variables never reach the agent
// (K2).
func TestSealedKeyInTheSandbox(t *testing.T) {
	w := newWorld(t)
	dir := filepath.Join(w.home, "fake-enclave")
	os.MkdirAll(dir, 0o755)
	plugin := fakeenclave.Build(t, dir)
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
	log, _ := os.ReadFile(w.places.LogFile())
	for _, l := range strings.Split(string(log), "\n") {
		if strings.Contains(l, "key session") {
			t.Logf("kp's log: %s", l)
		}
	}
	if err != nil {
		t.Fatalf("kpc failed: %v", err)
	}
	line := w.check(out)

	data, _ := os.ReadFile(opened)
	if n := strings.Count(string(data), "opened"); n != 1 {
		t.Errorf("the plugin opened the key %d times, not once:\n%s", n, data)
	}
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
	if got := live.Load().(string); !strings.HasPrefix(got, "refused") {
		t.Errorf("outside the sandbox the session's socket: %q, want it to answer and refuse this test", got)
	}
	if k1 := line("K1"); !strings.Contains(k1, "Operation not permitted") && !strings.Contains(k1, "Permission denied") {
		t.Errorf("K1: the sandbox did not refuse the agent's connect to the session's socket: %s", k1)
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
// the project for the probe (K1), and asks it from outside the sandbox,
// with a wrong token, as a process that is not kp: "refused …" when the
// session answered and gave no key.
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
			env := map[string]string{keys.SessionVar: socks[0], keys.TokenVar: strings.Repeat("A", 26)}
			v, err := keys.Fetch(func(k string) string { return env[k] }, "course-key")
			switch {
			case err != nil && strings.Contains(err.Error(), "gave no key"):
				live.Store("refused: " + err.Error())
			case err != nil:
				live.Store(err.Error())
			default:
				live.Store("gave a key of " + strconv.Itoa(len(v)) + " characters")
			}
			return
		}
	}()
	return func() { close(done) }
}
