package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// What BitLocker's line can say, and what kingo-pod makes of it (part 7p).
func TestBitLockerState(t *testing.T) {
	for _, c := range []struct {
		out              string
		known, encrypted bool
		problem          string // a part of it
	}{
		{"bitlocker C: 1\r\n", true, true, ""},
		{"bitlocker C: 6\r\n", true, true, ""}, // locked
		{"bitlocker C: 2\r\n", true, false, "Your disk is not encrypted"},
		{"bitlocker C: 4\r\n", true, false, "Your disk is not encrypted"}, // decrypting
		{"bitlocker C: 7\r\n", true, false, "Your disk is not encrypted"}, // off, cannot turn on
		{"bitlocker D: 5\r\n", true, false, "BitLocker is suspended on drive D:, so the key to the disk lies open on it"},
		{"bitlocker C: 8\r\n", true, false, "The encryption of drive C: waits for activation"},
		{"bitlocker C: 3\r\n", false, false, ""}, // encrypting, or paused
		{"bitlocker C: \r\n", false, false, ""},  // no BitLocker on this Windows
		{"bitlocker C: 0\r\n", false, false, ""},
		{"bitlocker C: 9\r\n", false, false, ""},
		{"", false, false, ""},
		{"New-Object : Cannot create the COM object\r\n", false, false, ""},
		{"a line before\r\nbitlocker C: 2\r\n", true, false, "Your disk is not encrypted"},
		{windowsText(utf16le("bitlocker C: 1\r\n")), true, true, ""},
	} {
		d := bitLockerState(c.out)
		if d.Known != c.known || d.Encrypted != c.encrypted || !strings.Contains(d.Problem, c.problem) {
			t.Errorf("%q: %+v", c.out, d)
		}
		if d.Known && !d.Encrypted && (d.Problem == "" || !strings.Contains(d.Advice, "Windows")) {
			t.Errorf("%q: no problem or advice: %+v", c.out, d)
		}
	}
}

// Under WSL, kp keys add and kp doctor ask Windows about BitLocker through
// PowerShell, by its full path and with the script encoded; outside WSL,
// never (part 7p).
func TestBitLockerFromWSL(t *testing.T) {
	l := newLaptop(t)
	l.encrypted = true // what a Mac's check would say: not asked under WSL
	l.wsl = true
	answer, fail := []byte("bitlocker C: 5\r\n"), error(nil)
	var ran [][]string
	l.output = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		ran = append(ran, append([]string{name}, args...))
		if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 5*time.Second {
			t.Errorf("asked Windows without a deadline of 5 s at most")
		}
		return answer, fail
	}
	r := l.run(goodKey+"\n", "keys", "add", "course key")
	if r.code != 0 || !strings.Contains(r.out, "! BitLocker is suspended on drive C:, so the key to the disk lies open on it. Anyone who has your laptop can read your keys.\n  Restart Windows") {
		t.Fatalf("add: %d %s %s", r.code, r.out, r.err)
	}
	if len(ran) != 1 || len(ran[0]) != 8 || !slices.Equal(ran[0][:7], []string{powershellExe, "-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text", "-EncodedCommand"}) {
		t.Fatalf("ran %q", ran)
	}
	script, err := base64.StdEncoding.DecodeString(ran[0][7])
	if err != nil || windowsText(script) != bitLockerScript {
		t.Errorf("the script came as %q (%v)", windowsText(script), err)
	}

	a, out := l.app()
	if f := a.diskFinding(context.Background()); f.sign != warn || !strings.HasPrefix(f.text, "BitLocker is suspended on drive C:") {
		t.Errorf("doctor: %+v", f)
	}
	answer = utf16le("bitlocker C: 1\r\n") // should PowerShell write UTF-16
	if f := a.diskFinding(context.Background()); f.sign != good || f.text != "Your disk is encrypted" {
		t.Errorf("doctor, BitLocker on: %+v", f)
	}
	// no answer from Windows: nothing said
	answer, fail = nil, errors.New("exec: no such file")
	if f := a.diskFinding(context.Background()); f.text != "" {
		t.Errorf("doctor without Windows: %+v", f)
	}
	if a.diskNote(context.Background()); out.Len() > 0 {
		t.Errorf("a note without Windows: %s", out)
	}

	// a Mac, or a Linux without Windows, never asks
	l.wsl, l.encrypted, ran = false, false, nil
	if r := l.run(goodKey+"\n", "keys", "add", "another"); len(ran) > 0 || !strings.Contains(r.out, "! Your disk is not encrypted. Anyone who has your laptop can read your keys.\n  Turn on FileVault.") {
		t.Errorf("outside WSL: ran %q, out %s", ran, r.out)
	}
}
