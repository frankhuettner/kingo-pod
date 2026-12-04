package logx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenWritesAndRotates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "kingo", "kingo-pod.log")
	log, closeLog := Open(path)
	log.Info("run", "command", "kp status")
	closeLog()
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `command="kp status"`) {
		t.Fatalf("log %q, err %v", data, err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}

	os.WriteFile(path, make([]byte, MaxSize+1), 0o600)
	log, closeLog = Open(path)
	log.Info("after")
	closeLog()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("no rotated log: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Size() > 1000 {
		t.Errorf("log not new after rotation: %d bytes", fi.Size())
	}
}

func TestOpenFailsQuietly(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	os.WriteFile(blocker, nil, 0o600)
	log, closeLog := Open(filepath.Join(blocker, "kingo-pod.log")) // parent is a file
	log.Info("nothing happens")
	if err := closeLog(); err != nil {
		t.Error(err)
	}
}
