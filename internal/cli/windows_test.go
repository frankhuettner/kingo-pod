package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What Windows' programs write, with a byte-order mark or without.
func TestWindowsText(t *testing.T) {
	for in, want := range map[string]string{
		"C:\\Users\\anna\r\n":                       "C:\\Users\\anna\r\n",
		string(utf16le("C:\\Users\\Jürgen\r\n")):    "C:\\Users\\Jürgen\r\n",
		string(utf16le("\uFEFFbitlocker C: 1\r\n")): "bitlocker C: 1\r\n", // UTF-16's mark: FF FE
		"\xEF\xBB\xBFbitlocker C: 1\r\n":            "bitlocker C: 1\r\n", // UTF-8's
	} {
		if got := windowsText([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// C:\Windows is below /mnt/c, or where wslpath says when /etc/wsl.conf
// mounts the drives elsewhere; found once per run, and never outside WSL.
func TestWinDir(t *testing.T) {
	l := newLaptop(t)
	l.wsl = true
	asked := 0
	elsewhere := filepath.Join(t.TempDir(), "windows", "c", "Windows")
	os.MkdirAll(elsewhere, 0o755)
	l.output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "wslpath" && strings.Join(args, " ") == `-u C:\Windows` {
			asked++
			return []byte(elsewhere + "\n"), nil
		}
		return nil, errors.New("unknown")
	}
	defer func(old string) { mntWindows = old }(mntWindows)
	ctx := context.Background()

	mntWindows = filepath.Join(t.TempDir(), "no-mnt") // /etc/wsl.conf moved it
	a, _ := l.app()
	a.WinDir = ""
	if got := a.winProgram(ctx, winPowerShell); got != filepath.Join(elsewhere, "System32/WindowsPowerShell/v1.0/powershell.exe") {
		t.Errorf("powershell.exe: %s", got)
	}
	if got := a.winProgram(ctx, winCmd); got != filepath.Join(elsewhere, "System32/cmd.exe") || asked != 1 {
		t.Errorf("cmd.exe: %s, asked %d times", got, asked)
	}
	if got := a.windowsDrive(ctx); got != filepath.Dir(elsewhere) {
		t.Errorf("drive C: %s", got)
	}

	mntWindows = elsewhere // WSL's usual place: no question
	a, _ = l.app()
	a.WinDir = ""
	if got := a.winProgram(ctx, winExplorer); got != filepath.Join(elsewhere, "explorer.exe") || asked != 1 {
		t.Errorf("explorer.exe: %s, asked %d times", got, asked)
	}

	// neither there: asked once, and then no Windows
	mntWindows, elsewhere = filepath.Join(t.TempDir(), "no-mnt"), filepath.Join(t.TempDir(), "gone")
	a, _ = l.app()
	a.WinDir = ""
	if a.winProgram(ctx, winCmd) != "" || a.winProgram(ctx, winPowerShell) != "" || asked != 2 {
		t.Errorf("no Windows: asked %d times", asked)
	}

	l.wsl = false
	if a, _ = l.app(); a.winProgram(ctx, winCmd) != "" || a.windowsDrive(ctx) != "" {
		t.Error("Windows outside WSL")
	}
	if _, err := a.windows(ctx, winCmd, "/c", "echo"); !errors.Is(err, errNoWindows) {
		t.Errorf("ran Windows outside WSL: %v", err)
	}
}

// Under WSL, the Explorer shows folders and pages by its full path, so that
// it starts with appendWindowsPath off too.
func TestExplorer(t *testing.T) {
	win := t.TempDir()
	said := filepath.Join(t.TempDir(), "said")
	os.WriteFile(filepath.Join(win, "explorer.exe"), []byte("#!/bin/sh\necho \"$(pwd -P) $*\" >> '"+said+"'\n"), 0o755)
	l := newLaptop(t)
	l.wsl = true
	a, _ := l.app()
	a.WinDir = win
	dir := t.TempDir()
	if err := a.openFolder(dir); err != nil {
		t.Fatal(err)
	}
	if err := a.openURL("http://localhost:7706/"); err != nil {
		t.Fatal(err)
	}
	var got string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		data, _ := os.ReadFile(said)
		if got = string(data); strings.Count(got, "\n") == 2 {
			break
		}
	}
	if real, _ := filepath.EvalSymlinks(dir); !strings.Contains(got, real+" .\n") || !strings.Contains(got, " http://localhost:7706/\n") {
		t.Errorf("the Explorer was told %q", got)
	}
}
