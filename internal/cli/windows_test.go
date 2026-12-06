package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/logx"
)

// sys32Query is how kingo-pod asks where System32 is, when it is not below
// /mnt/c.
const sys32Query = `wslpath -u C:\Windows\System32`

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
	if d := bitLockerState(windowsText(append([]byte{0xFF, 0xFE}, utf16le("bitlocker C: 2\r\n")...))); !d.Known {
		t.Errorf("a line after UTF-16's mark: %+v", d)
	}
}

// What BitLocker's line can say, and what kingo-pod makes of it (part 7p).
func TestBitLockerState(t *testing.T) {
	for _, c := range []struct {
		out              string
		known, encrypted bool
		problem          string // a part of it
		advice           string // a part of it
	}{
		{"bitlocker C: 1\r\n", true, true, "", ""},
		{"bitlocker C: 6\r\n", true, true, "", ""}, // locked
		{"bitlocker C: 2\r\n", true, false, "Your disk is not encrypted. Anyone who has your laptop can read your keys", "Device encryption"},
		{"bitlocker C: 4\r\n", true, false, "Your disk is not encrypted", "Device encryption"}, // decrypting
		{"bitlocker C: 7\r\n", true, false, "Drive C: is not encrypted, and Windows cannot encrypt it. Anyone who", "Keep your laptop with you."},
		{"bitlocker D: 5\r\n", true, false, "BitLocker is suspended on drive D:, so the key to the disk lies open on it. Anyone who", "Resume protection"},
		{"bitlocker C: 8\r\n", true, false, "The encryption of drive C: waits for activation, so the key to the disk lies open on it. Anyone who", "Microsoft account"},
		{"bitlocker C: 3\r\n", true, false, "Windows is still encrypting drive C:, so part of it is not encrypted yet", "Leave your laptop on"},
		{"bitlocker C: \r\n", false, false, "", ""}, // no value: maybe another program's encryption
		{"bitlocker-error\r\n", false, false, "", ""},
		{"bitlocker C: 0\r\n", false, false, "", ""},
		{"bitlocker C: 9\r\n", false, false, "", ""},
		{"", false, false, "", ""},
		{"New-Object : Cannot create the COM object\r\n", false, false, "", ""},
		{"a line before\r\nbitlocker C: 2\r\n", true, false, "Your disk is not encrypted", ""},
	} {
		d := bitLockerState(c.out)
		if d.Known != c.known || d.Encrypted != c.encrypted || !strings.Contains(d.Problem, c.problem) || !strings.Contains(d.Advice, c.advice) {
			t.Errorf("%q: %+v", c.out, d)
		}
		if d.Known && !d.Encrypted && (d.Problem == "" || d.Advice == "") {
			t.Errorf("%q: no problem or advice: %+v", c.out, d)
		}
	}
	// encrypting is no alarm
	if d := bitLockerState("bitlocker C: 3"); strings.Contains(d.Problem, "Anyone") {
		t.Errorf("3: %q", d.Problem)
	}
}

// The script names this Ubuntu, if its name is one WSL gives; else none,
// and Windows looks at %LOCALAPPDATA%'s drive. It asks the drive's root,
// and says so when that fails.
func TestBitLockerScript(t *testing.T) {
	for distro, want := range map[string]string{
		"Ubuntu":            "$n = 'Ubuntu'",
		"Ubuntu-24.04":      "$n = 'Ubuntu-24.04'",
		"my_ubuntu.2":       "$n = 'my_ubuntu.2'",
		"":                  "$n = ''",
		"Ubuntu'; rm -r C:": "$n = ''",
		"Ubuntu 24":         "$n = ''",
	} {
		if s := bitLockerFor(distro); !strings.Contains(s, "\n  "+want+"\n") || strings.Contains(s, "KINGO_DISTRO") {
			t.Errorf("%q: %s", distro, s)
		}
	}
	s := bitLockerFor("Ubuntu")
	for _, want := range []string{
		`if ($e.DistributionName -eq $n) { $p = $e.BasePath }`,
		`if (-not $p) { $p = $env:LOCALAPPDATA }`,
		`if ($p -match '^(\\\\\?\\)?([A-Za-z]:)') { $d = $Matches[2] } else { throw 'no drive' }`,
		`.NameSpace($d + '\')`,
		`if (-not $f) { throw 'no folder' }`,
		`} catch { 'bitlocker-error' }`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the script lacks %s", want)
		}
	}
}

// Under WSL, kp keys add and kp doctor ask Windows about BitLocker through
// PowerShell, by its full path and with the script encoded, 10 s at most;
// outside WSL, never (part 7p).
func TestBitLockerFromWSL(t *testing.T) {
	l := newLaptop(t)
	l.realDisk, l.wsl = true, true
	l.env["WSL_DISTRO_NAME"] = "Ubuntu-24.04"
	answer, fail := []byte("bitlocker C: 5\r\n"), error(nil)
	var mu sync.Mutex
	var ran [][]string
	l.output = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, append([]string{name}, args...))
		if name == "wslpath" {
			return nil, errors.New("no such path")
		}
		if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 10*time.Second || time.Until(dl) < 8*time.Second {
			t.Errorf("asked PowerShell with %v left", time.Until(dl))
		}
		return answer, fail
	}
	r := l.run(goodKey+"\n", "keys", "add", "course key")
	if r.code != 0 || !strings.Contains(r.out, "! BitLocker is suspended on drive C:, so the key to the disk lies open on it. Anyone who has your laptop can read your keys.\n  Restart Windows") {
		t.Fatalf("add: %d %s %s", r.code, r.out, r.err)
	}
	if len(ran) != 2 || strings.Join(ran[0], " ") != sys32Query || len(ran[1]) != 8 ||
		!slices.Equal(ran[1][:7], []string{system32 + "/" + powershellExe, "-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text", "-EncodedCommand"}) {
		t.Fatalf("ran %q", ran)
	}
	script, err := base64.StdEncoding.DecodeString(ran[1][7])
	if err != nil || windowsText(script) != bitLockerFor("Ubuntu-24.04") {
		t.Errorf("the script came as %q (%v)", windowsText(script), err)
	}

	a, out := l.app()
	if f := a.diskFinding(context.Background()); f.sign != warn || !strings.HasPrefix(f.text, "BitLocker is suspended on drive C:") || !strings.Contains(f.text, "keys. Restart Windows") {
		t.Errorf("doctor: %+v", f)
	}
	answer = utf16le("\uFEFFbitlocker C: 1\r\n") // should PowerShell write UTF-16
	if f := a.diskFinding(context.Background()); f.sign != good || f.text != "Your disk is encrypted" {
		t.Errorf("doctor, BitLocker on: %+v", f)
	}
	// no answer from Windows: nothing said
	answer, fail = nil, errors.New("exec: no such file")
	if f := a.diskFinding(context.Background()); f.text != "" {
		t.Errorf("doctor without Windows: %+v", f)
	}
	if a.diskNote(a.DiskEncrypted(context.Background())); out.Len() > 0 {
		t.Errorf("a note without Windows: %s", out)
	}

	// a Mac, or a Linux without Windows, never asks Windows
	l.wsl, ran = false, nil
	l.run(goodKey+"\n", "keys", "add", "another")
	if len(ran) > 0 {
		t.Errorf("outside WSL: ran %q", ran)
	}
	l.realDisk, l.encrypted = false, false
	if r := l.run(goodKey+"\n", "keys", "add", "a third"); !strings.Contains(r.out, "! Your disk is not encrypted. Anyone who has your laptop can read your keys.\n  Turn on FileVault.") {
		t.Errorf("FileVault off: %s", r.out)
	}
}

// When /etc/wsl.conf mounts Windows' drives elsewhere than /mnt, wslpath
// says where System32 is; asked once per run.
func TestWinProgramElsewhere(t *testing.T) {
	l := newLaptop(t)
	l.wsl = true
	sys32 := filepath.Join(t.TempDir(), "windows", "c", "Windows", "System32")
	os.MkdirAll(sys32, 0o755)
	asked := 0
	l.output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name+" "+strings.Join(args, " ") == sys32Query {
			asked++
			return []byte(sys32 + "\n"), nil
		}
		return nil, errors.New("unknown")
	}
	a, _ := l.app()
	if got := a.winProgram(context.Background(), powershellExe); got != filepath.Join(sys32, powershellExe) {
		t.Errorf("powershell.exe: %s", got)
	}
	if got := a.winProgram(context.Background(), cmdExe); got != filepath.Join(sys32, cmdExe) || asked != 1 {
		t.Errorf("cmd.exe: %s, asked %d times", got, asked)
	}
}

// kp keys add checks the disk while it checks the key: the student waits
// once (code review of 7p).
func TestKeysAddChecksDiskAlongside(t *testing.T) {
	l := newLaptop(t)
	log, closeLog := logx.Open(l.places.LogFile())
	defer closeLog()
	var out bytes.Buffer
	a := l.newApp(goodKey+"\n", &out, &out, log)
	diskAsked, keyAsked := make(chan struct{}), make(chan struct{})
	a.DiskEncrypted = func(context.Context) keys.Disk {
		close(diskAsked)
		select {
		case <-keyAsked:
		case <-time.After(5 * time.Second):
			t.Error("the disk's check waited for nothing")
		}
		return keys.NotEncrypted("Turn on FileVault.")
	}
	next, keyOnce := l.client().Transport, sync.OnceFunc(func() { close(keyAsked) })
	a.HTTP = localOnly(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		select {
		case <-diskAsked:
		case <-time.After(2 * time.Second):
			t.Error("the key's check came before the disk's")
		}
		keyOnce()
		return next.RoundTrip(r)
	})})
	if code := a.Run([]string{"keys", "add", "course key"}); code != 0 || !strings.Contains(out.String(), "It has $7.40") || !strings.Contains(out.String(), "! Your disk is not encrypted.") {
		t.Errorf("%d %s", code, out.String())
	}
}
