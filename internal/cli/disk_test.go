package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// What BitLocker's line can say, and what kingo-pod makes of it (part 7p).
func TestBitLockerState(t *testing.T) {
	for _, c := range []struct {
		out             string
		known           bool
		problem, advice string // parts of them; "": none
		absent          string // what the problem must not say
	}{
		{"bitlocker C: 1\r\n", true, "", "", ""},
		{"bitlocker C: 6\r\n", true, "", "", ""}, // locked
		{"bitlocker C: 2\r\n", true, "Your disk is not encrypted. Anyone who has your laptop can read your keys.", "Device encryption", ""},
		{"bitlocker C: 4\r\n", true, "Your disk is not encrypted.", "Device encryption", ""}, // decrypting
		{"bitlocker C: 7\r\n", true, "Drive C: is not encrypted, and Windows cannot encrypt it. Anyone who", "Keep your laptop with you.", "Turn"},
		{"bitlocker D: 5\r\n", true, "BitLocker is suspended on drive D:, so the key to the disk lies open on it. Anyone who", "Resume protection.", ""},
		{"bitlocker C: 8\r\n", true, "The encryption of drive C: waits for activation, so the key to the disk lies open on it. Anyone who", "Microsoft account", ""},
		{"bitlocker C: 3\r\n", true, "Windows is still encrypting drive C:, so part of it is not encrypted yet.", "Leave your laptop on", "Anyone"},
		{"bitlocker C: \r\n", false, "", "", ""}, // no value: maybe another program's encryption
		{"bitlocker-error\r\n", false, "", "", ""},
		{"bitlocker C: 0\r\n", false, "", "", ""},
		{"bitlocker C: 9\r\n", false, "", "", ""},
		{"", false, "", "", ""},
		{"New-Object : Cannot create the COM object\r\n", false, "", "", ""},
		{"a line before\r\nbitlocker C: 2\r\n", true, "Your disk is not encrypted.", "", ""},
	} {
		d := bitLockerState(c.out)
		if d.known != c.known || !strings.Contains(d.problem, c.problem) || !strings.Contains(d.advice, c.advice) ||
			(c.problem == "") != (d.problem == "") || (d.problem == "") != (d.advice == "") ||
			c.absent != "" && strings.Contains(d.problem+d.advice, c.absent) {
			t.Errorf("%q: %+v", c.out, d)
		}
	}
}

// The script names this Ubuntu, if its name is one WSL gives; else none,
// and Windows looks at %LOCALAPPDATA%'s drive.
func TestBitLockerScript(t *testing.T) {
	for distro, want := range map[string]string{
		"Ubuntu":                "'Ubuntu'",
		"Ubuntu-24.04":          "'Ubuntu-24.04'",
		"my_ubuntu.2":           "'my_ubuntu.2'",
		"":                      "''",
		"Ubuntu'; rm -r C:":     "''",
		"Ubuntu 24":             "''",
		"Übuntu":                "''",
		strings.Repeat("u", 65): "''",
	} {
		if s := bitLockerFor(distro); !strings.Contains(s, "$n = "+want+"\n") || strings.Contains(s, "KINGO_DISTRO") {
			t.Errorf("%q: %s", distro, s)
		}
	}
}

// Under WSL, kp keys add and kp doctor ask Windows about BitLocker through
// PowerShell, by its full path and with the script encoded, bitLockerWait
// at most; outside WSL, never (part 7p).
func TestBitLockerFromWSL(t *testing.T) {
	l := newLaptop(t)
	l.goos, l.wsl = "linux", true
	l.env["WSL_DISTRO_NAME"] = "Ubuntu-24.04"
	answer, fail := []byte("bitlocker C: 5\r\n"), error(nil)
	var mu sync.Mutex
	var ran [][]string
	l.output = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, append([]string{name}, args...))
		if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > bitLockerWait || time.Until(dl) < bitLockerWait-2*time.Second {
			t.Errorf("asked PowerShell with %v left", time.Until(dl))
		}
		return answer, fail
	}
	r := l.run(goodKey+"\n", "keys", "add", "course key")
	if r.code != 0 || !strings.Contains(r.out, "! BitLocker is suspended on drive C:, so the key to the disk lies open on it. Anyone who has your laptop can read your keys.\n  Restart Windows") {
		t.Fatalf("add: %d %s %s", r.code, r.out, r.err)
	}
	if len(ran) != 1 || len(ran[0]) != 8 ||
		!slices.Equal(ran[0][:7], []string{"/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text", "-EncodedCommand"}) {
		t.Fatalf("ran %q", ran)
	}
	script, err := base64.StdEncoding.DecodeString(ran[0][7])
	if err != nil || windowsText(script) != bitLockerFor("Ubuntu-24.04") {
		t.Errorf("the script came as %q (%v)", windowsText(script), err)
	}

	finding := func() finding { a, _ := l.app(); return a.diskFinding(context.Background()) }
	if f := finding(); f.sign != warn || !strings.HasPrefix(f.text, "BitLocker is suspended on drive C:") || !strings.Contains(f.text, "your keys. Restart Windows") {
		t.Errorf("doctor: %+v", f)
	}
	answer = utf16le("\uFEFFbitlocker C: 1\r\n") // should PowerShell write UTF-16
	if f := finding(); f.sign != good || f.text != "Your disk is encrypted" {
		t.Errorf("doctor, BitLocker on: %+v", f)
	}
	// no answer from Windows: nothing said
	answer, fail = nil, errors.New("exec: no such file")
	if f := finding(); f.text != "" {
		t.Errorf("doctor without Windows: %+v", f)
	}

	// a Mac never asks Windows
	l.goos, l.wsl, ran = "darwin", false, nil
	if r := l.run(goodKey+"\n", "keys", "add", "on a Mac"); len(ran) > 0 || strings.Contains(r.out, "! ") {
		t.Errorf("a Mac with FileVault: ran %q, out %s", ran, r.out)
	}
	l.encrypted = false
	if r := l.run(goodKey+"\n", "keys", "add", "another"); len(ran) > 0 || !strings.Contains(r.out, "! Your disk is not encrypted. Anyone who has your laptop can read your keys.\n  Turn on FileVault: System Settings") {
		t.Errorf("a Mac: ran %q, out %s", ran, r.out)
	}
	// nor Linux, which cannot tell
	l.goos = "linux"
	if r := l.run(goodKey+"\n", "keys", "add", "a third"); len(ran) > 0 || strings.Contains(r.out, "encrypt") {
		t.Errorf("Linux: ran %q, out %s", ran, r.out)
	}
}

// On a Mac, fdesetup says whether FileVault is on, within 3 s.
func TestFileVault(t *testing.T) {
	l := newLaptop(t)
	a, _ := l.app()
	for out, want := range map[string]diskState{
		"FileVault is On.\n":   {known: true},
		"FileVault is Off.\n":  {known: true, problem: notEncrypted, advice: "Turn on FileVault: System Settings → Privacy & Security → FileVault."},
		"FileVault is busy.\n": {},
	} {
		a.Output = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 3*time.Second {
				t.Errorf("asked fdesetup with %v left", time.Until(dl))
			}
			if name+" "+strings.Join(args, " ") != "/usr/bin/fdesetup status" {
				t.Errorf("ran %s %q", name, args)
			}
			return []byte(out), nil
		}
		if got := a.fileVault(context.Background()); got != want {
			t.Errorf("%q: %+v", out, got)
		}
	}
}

// The disk is asked once per run: saving several keys starts PowerShell
// once. An attempt that its caller cancelled is not kept.
func TestDiskAskedOnce(t *testing.T) {
	l := newLaptop(t)
	a, _ := l.app()
	asked := 0
	a.DiskEncrypted = func(ctx context.Context) diskState {
		asked++
		if ctx.Err() != nil {
			return diskState{}
		}
		return diskState{known: true}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if d := a.disk(cancelled); d.known || asked != 1 {
		t.Errorf("cancelled: %+v, asked %d", d, asked)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if d := a.disk(context.Background()); !d.encrypted() {
				t.Errorf("%+v", d)
			}
		})
	}
	wg.Wait()
	if asked != 2 {
		t.Errorf("asked %d times", asked)
	}
}
