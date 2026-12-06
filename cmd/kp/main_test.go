package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Under the name psql, kp is kingo-pod's small psql and nothing else; as kp
// it is kp (part 7k).
func TestKpAsPsql(t *testing.T) {
	dir := t.TempDir()
	kp := filepath.Join(dir, "kp")
	if out, err := exec.Command("go", "build", "-o", kp, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	psql := filepath.Join(dir, "psql")
	if err := os.Symlink(kp, psql); err != nil {
		t.Fatal(err)
	}
	run := func(prog string, args ...string) (string, error) {
		cmd := exec.Command(prog, args...)
		// no server answers here: psql must fail fast and say so
		cmd.Env = append(os.Environ(), "HOME="+dir, "PGHOST=127.0.0.1", "PGPORT=1", "PGCONNECT_TIMEOUT=2")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(psql, "--version"); err != nil || !strings.HasPrefix(out, "psql (kingo-pod's small psql) ") {
		t.Errorf("psql --version: %v %q", err, out)
	}
	out, err := run(psql, "-c", "SELECT 1")
	if x, ok := err.(*exec.ExitError); !ok || x.ExitCode() != 2 || !strings.HasPrefix(out, "psql: error: connection to server at \"127.0.0.1\", port 1 failed") {
		t.Errorf("psql without a server: %v %q", err, out)
	}
	if out, err := run(kp, "--version"); err != nil || !strings.HasPrefix(out, "kingo-pod ") {
		t.Errorf("kp --version: %v %q", err, out)
	}
}
