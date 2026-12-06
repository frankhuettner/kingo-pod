package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain is main itself when KINGO_TEST_MAIN is set: the test binary,
// started under another name, is kp under that name.
func TestMain(m *testing.M) {
	if os.Getenv("KINGO_TEST_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// Under the name psql, kp is kingo-pod's small psql and nothing else; as kp
// it is kp (part 7k).
func TestKpAsPsql(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	psql := filepath.Join(dir, "psql")
	if err := os.Symlink(self, psql); err != nil {
		t.Fatal(err)
	}
	run := func(prog string, args ...string) (string, int) {
		cmd := exec.Command(prog, args...)
		// no server answers here: psql must fail fast and say so
		cmd.Env = append(os.Environ(), "KINGO_TEST_MAIN=1", "HOME="+dir, "PGHOST=127.0.0.1", "PGPORT=1", "PGCONNECT_TIMEOUT=2")
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	if out, code := run(psql, "--version"); code != 0 || !strings.HasPrefix(out, "psql (kingo-pod's small psql) ") {
		t.Errorf("psql --version: %d %q", code, out)
	}
	if out, code := run(psql, "-c", "SELECT 1"); code != 2 || !strings.HasPrefix(out, "psql: error: connection to server at \"127.0.0.1\", port 1 failed") {
		t.Errorf("psql without a server: %d %q", code, out)
	}
	if out, code := run(self, "--version"); code != 0 || !strings.HasPrefix(out, "kingo-pod ") {
		t.Errorf("kp --version: %d %q", code, out)
	}
}
