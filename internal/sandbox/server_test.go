package sandbox

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunWithServer(t *testing.T) {
	dir := t.TempDir()
	mark := dir + "/stopped"
	srv := Server{
		Argv:  []string{"/bin/sh", "-c", `trap 'echo bye > ` + mark + `; exit 0' TERM; echo starting; echo "server listening on http://127.0.0.1:1"; while :; do sleep 0.1; done`},
		Ready: "server listening on http://127.0.0.1:1",
		Wait:  10 * time.Second,
	}
	start := time.Now()
	code, err := RunWithServer(srv, []string{"/bin/sh", "-c", "exit 3"}, os.Environ())
	if err != nil || code != 3 {
		t.Fatalf("code %d, err %v", code, err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
	if data, _ := os.ReadFile(mark); strings.TrimSpace(string(data)) != "bye" {
		t.Errorf("the server was not stopped with TERM")
	}
}

func TestServerEndsEarly(t *testing.T) {
	srv := Server{Argv: []string{"/bin/sh", "-c", "echo 'Failed to start server. Is port 0 in use?' >&2; exit 1"}, Ready: "listening", Wait: 10 * time.Second}
	_, err := RunWithServer(srv, []string{"/bin/true"}, os.Environ())
	if err == nil || !strings.Contains(err.Error(), "ended before it was ready") || !strings.Contains(err.Error(), "port 0 in use") {
		t.Fatalf("err %v", err)
	}
}

func TestServerTooSlow(t *testing.T) {
	srv := Server{Argv: []string{"/bin/sh", "-c", "sleep 30"}, Ready: "listening", Wait: 300 * time.Millisecond}
	start := time.Now()
	_, err := RunWithServer(srv, []string{"/bin/true"}, os.Environ())
	if err == nil || !strings.Contains(err.Error(), "not ready after") || time.Since(start) > 5*time.Second {
		t.Fatalf("err %v after %s", err, time.Since(start))
	}
}
