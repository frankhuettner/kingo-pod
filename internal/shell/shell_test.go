package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)

func home(t *testing.T) string {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestRC(t *testing.T) {
	for _, c := range []struct{ shell, zdotdir, goos, want, kind string }{
		{"/bin/zsh", "", "darwin", "/h/.zshrc", "zsh"},
		{"/usr/bin/zsh", "/h/.config/zsh", "linux", "/h/.config/zsh/.zshrc", "zsh"},
		{"/bin/bash", "", "darwin", "/h/.bash_profile", "bash"},
		{"/usr/bin/bash", "", "linux", "/h/.bashrc", "bash"},
	} {
		got, kind, err := RC(c.shell, "/h", c.zdotdir, c.goos)
		if err != nil || got != c.want || kind != c.kind {
			t.Errorf("%v: %s %s %v", c, got, kind, err)
		}
	}
	if _, _, err := RC("/usr/bin/fish", "/h", "", "linux"); err == nil || !strings.Contains(err.Error(), "your shell is fish") {
		t.Errorf("fish: %v", err)
	}
}

// fakeKingo is a kingo that says what it got.
func fakeKingo(t *testing.T, h string) string {
	t.Helper()
	k := filepath.Join(h, ".local", "bin", "kingo")
	os.MkdirAll(filepath.Dir(k), 0o755)
	os.WriteFile(k, []byte("#!/bin/sh\ncase \"$1\" in completion) exit 0;; esac\necho \"KINGO $*\"\n"), 0o755)
	return k
}

// TestBodyRuns sources the block in the real shells: an old alias gives way,
// the shortcuts reach kingo with what follows them, kingo is on the PATH.
func TestBodyRuns(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		sh, err := exec.LookPath(kind)
		if err != nil {
			t.Logf("no %s here", kind)
			continue
		}
		h := home(t)
		k := fakeKingo(t, h)
		rc := filepath.Join(h, "rc")
		text := "alias kpc='echo OLD'\nalias kp='echo OLD'\n" + Start + "\n" + Body(kind, k, Names, true) + End + "\n"
		os.WriteFile(rc, []byte(text), 0o644)
		script := `. "$1"; kpc "a b" -p hi; kp --version; kpo; case ":$PATH:" in *:"$2":*) echo ONPATH;; esac`
		args := []string{"-c", script, "x", rc, filepath.Dir(k)}
		if kind == "zsh" {
			args = append([]string{"-f"}, args...)
		} else {
			args = append([]string{"-O", "expand_aliases"}, args...)
		}
		cmd := exec.Command(sh, args...)
		cmd.Env = []string{"HOME=" + h, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		want := "KINGO kpc a b -p hi\nKINGO --version\nKINGO kpo\nONPATH\n"
		if err != nil || string(out) != want {
			t.Errorf("%s: %v\n%s", kind, err, out)
		}
	}
}

func TestBody(t *testing.T) {
	b := Body("zsh", "/Users/o'neil/.local/bin/kp", []string{"kpc", "kpo"}, false)
	for _, want := range []string{
		`export PATH='/Users/o'\''neil/.local/bin':"$PATH"`,
		`function kpc { '/Users/o'\''neil/.local/bin/kp' kpc "$@"; }`,
		"unalias kpc kpo 2>/dev/null",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(b, "completion") || strings.Contains(b, "function kp {") {
		t.Errorf("more than asked:\n%s", b)
	}
	if b := Body("bash", "/h/.local/bin/kp", nil, false); strings.Contains(b, "if [") {
		t.Errorf("only the PATH was asked:\n%s", b)
	}
	if b := Body("bash", "/h/.local/bin/kp", []string{"kpc"}, true); !strings.Contains(b, "complete -d kpc") || !strings.Contains(b, "completion bash") {
		t.Errorf("bash completion:\n%s", b)
	}
}

func TestWrite(t *testing.T) {
	h := home(t)
	rc := filepath.Join(h, ".zshrc")

	res, err := Write(rc, "a\n", now)
	if err != nil || !res.Made || !res.Changed || res.Backup != "" {
		t.Fatalf("new: %+v %v", res, err)
	}
	os.WriteFile(rc, []byte("mine\n"), 0o600)
	os.Chmod(rc, 0o600)
	res, err = Write(rc, "a\n", now)
	if err != nil || res.Made || !res.Changed || res.Backup != rc+".kingo-pod-backup-20270302-114000" {
		t.Fatalf("existing: %+v %v", res, err)
	}
	if got, _ := os.ReadFile(res.Backup); string(got) != "mine\n" {
		t.Errorf("backup %q", got)
	}
	if fi, _ := os.Stat(rc); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if res, err := Write(rc, "a\n", now); err != nil || res.Changed {
		t.Errorf("unchanged: %+v %v", res, err)
	}
	res, err = Write(rc, "b\n", now)
	if err != nil || res.Backup != rc+".kingo-pod-backup-20270302-114000-2" {
		t.Errorf("second copy: %+v %v", res, err)
	}
	if have, _ := Have(rc); len(have) != 0 {
		t.Errorf("have %v", have)
	}
	Write(rc, Body("zsh", "/k", []string{"kpc", "kpoy"}, true), now)
	if have, _ := Have(rc); !slices.Equal(have, []string{"kpc", "kpoy"}) {
		t.Errorf("have %v", have)
	}
	if res, err := Write(rc, "", now); err != nil || !res.Changed {
		t.Errorf("out: %+v %v", res, err)
	}
	if got, _ := os.ReadFile(rc); string(got) != "mine\n" {
		t.Errorf("after taking it out: %q", got)
	}

	os.WriteFile(rc, []byte(Start+"\nx\n"), 0o644)
	if _, err := Write(rc, "a\n", now); err == nil {
		t.Error("a mark without its partner")
	}
}

func TestWriteThroughALink(t *testing.T) {
	h := home(t)
	dots := filepath.Join(h, "dotfiles", "zshrc")
	os.MkdirAll(filepath.Dir(dots), 0o755)
	os.WriteFile(dots, []byte("mine\n"), 0o644)
	rc := filepath.Join(h, ".zshrc")
	os.Symlink(dots, rc)
	res, err := Write(rc, "a\n", now)
	if err != nil || !res.Changed {
		t.Fatal(res, err)
	}
	if fi, _ := os.Lstat(rc); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link is gone")
	}
	if got, _ := os.ReadFile(dots); !strings.Contains(string(got), "mine\n\n"+Start) {
		t.Errorf("dotfiles: %q", got)
	}
	if !strings.HasPrefix(res.Backup, rc+".kingo-pod-backup-") {
		t.Errorf("backup %s", res.Backup)
	}
}

func TestNewBashProfile(t *testing.T) {
	h := home(t)
	os.WriteFile(filepath.Join(h, ".profile"), []byte("export X=1\n"), 0o644)
	rc := filepath.Join(h, ".bash_profile")
	res, err := Write(rc, "a\n", now)
	if err != nil || res.From != ".profile" {
		t.Fatal(res, err)
	}
	if got, _ := os.ReadFile(rc); !strings.Contains(string(got), "[ -r ~/.profile ] && . ~/.profile\n") {
		t.Errorf("%q", got)
	}
}

// TestTaken asks the real shell, as a new terminal starts it.
func TestTaken(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		sh, err := exec.LookPath(kind)
		if err != nil {
			t.Logf("no %s here", kind)
			continue
		}
		h := home(t)
		own := fakeKingo(t, h)
		rc, _, _ := RC(sh, h, "", runtime.GOOS)
		other := filepath.Join(h, "tools")
		os.MkdirAll(other, 0o755)
		os.WriteFile(filepath.Join(other, "kpoy"), []byte("#!/bin/sh\n"), 0o755)
		text := "alias kpc='claude'\nfunction kpo { :; }\nexport PATH=\"$HOME/tools:$HOME/.local/bin:$PATH\"\n" +
			Start + "\n" + Body(kind, own, Names, false) + End + "\n" // kingo's own block does not count
		os.WriteFile(rc, []byte(text), 0o644)
		p := Probe{Shell: sh, Kind: kind, Home: h, Env: []string{"PATH=/usr/bin:/bin"}, GOOS: runtime.GOOS, Own: own}
		taken, late := p.Taken(context.Background(), Names)
		if late {
			t.Errorf("%s did not answer", kind)
		}
		var got []string
		for n := range taken {
			got = append(got, n)
		}
		slices.Sort(got)
		if !slices.Equal(got, []string{"kpc", "kpo", "kpoy"}) {
			t.Errorf("%s: %v", kind, taken)
		}
		if !strings.Contains(taken["kpc"], "claude") || !strings.Contains(taken["kpoy"], filepath.Join(other, "kpoy")) {
			t.Errorf("%s: %v", kind, taken)
		}
	}
}

func TestTakenLate(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	h := home(t)
	rc, _, _ := RC(sh, h, "", runtime.GOOS)
	os.WriteFile(rc, []byte("sleep 30\n"), 0o644)
	p := Probe{Shell: sh, Kind: "bash", Home: h, Env: []string{"PATH=/usr/bin:/bin"}, GOOS: runtime.GOOS, Wait: 500 * time.Millisecond}
	start := time.Now()
	if _, late := p.Taken(context.Background(), Names); !late {
		t.Error("not late")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// kingo 1.x's block steps aside for its own variable, not for kingo 2's:
// its shortcuts count as taken.
func TestTakenSeesKingo1(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	h := home(t)
	rc, _, _ := RC(sh, h, "", runtime.GOOS)
	old := Old + "\nif [ -z \"${KINGO_SHORTCUTS_SKIP:-}\" ]; then\n  function kc { '/x/kingo-pod/kingo' claude \"$@\"; }\n  function kingo { '/x/kingo-pod/kingo' \"$@\"; }\nfi\n# <<< kingo shortcuts <<<\n"
	os.WriteFile(rc, []byte(old), 0o644)
	p := Probe{Shell: sh, Kind: "bash", Home: h, Env: []string{"PATH=/usr/bin:/bin"}, GOOS: runtime.GOOS, RC: rc}
	// kingo pod's own names begin with kp, so none is kingo 1's
	taken, late := p.Taken(context.Background(), []string{"kc", "kingo", "kpc"})
	if late || taken["kc"] == "" || taken["kingo"] == "" || taken["kpc"] != "" {
		t.Errorf("%v %v", taken, late)
	}
}

// A startup file that ends the shell early (exit, exec tmux) leaves the
// probe unanswered: then kingo reads the file itself.
func TestTakenEndsEarly(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	h := home(t)
	rc, _, _ := RC(sh, h, "", runtime.GOOS)
	os.WriteFile(rc, []byte("exit 0\nalias kpc='claude'\nkpo() { :; }\n"), 0o644)
	p := Probe{Shell: sh, Kind: "bash", Home: h, Env: []string{"PATH=/usr/bin:/bin"}, GOOS: runtime.GOOS, RC: rc}
	taken, late := p.Taken(context.Background(), Names)
	if !late || taken["kpc"] == "" || taken["kpo"] == "" || taken["kpcy"] != "" {
		t.Errorf("%v %v", taken, late)
	}
}

// What the startup file starts in the background goes with the probe, and
// kingo does not wait for it.
func TestTakenLeavesNothingRunning(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	h := home(t)
	rc, _, _ := RC(sh, h, "", runtime.GOOS)
	mark := filepath.Join(h, "still-running")
	os.WriteFile(rc, []byte("(sleep 3; touch '"+mark+"') &\n"), 0o644)
	p := Probe{Shell: sh, Kind: "bash", Home: h, Env: []string{"PATH=/usr/bin:/bin"}, GOOS: runtime.GOOS, RC: rc}
	start := time.Now()
	if _, late := p.Taken(context.Background(), Names); late {
		t.Error("late")
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("took %v", d)
	}
	time.Sleep(3500 * time.Millisecond)
	if _, err := os.Stat(mark); err == nil {
		t.Error("the startup file's background job ran on")
	}
}

func TestWriteRefuses(t *testing.T) {
	h := home(t)
	rc := filepath.Join(h, ".zshrc")
	os.Symlink(filepath.Join(h, "Dropbox", "zshrc"), rc)
	if _, err := Write(rc, "a\n", now); err == nil || !strings.Contains(err.Error(), "which is not there") {
		t.Errorf("a link to nothing: %v", err)
	}
	if fi, _ := os.Lstat(rc); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link is gone")
	}
	os.Remove(rc)
	os.WriteFile(rc, []byte("mine\n"), 0o444)
	if _, err := Write(rc, "a\n", now); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("read-only: %v", err)
	}
	if got, _ := os.ReadFile(rc); string(got) != "mine\n" {
		t.Errorf("%q", got)
	}
}

// A startup file with set -e must not close the terminal because of kingo.
func TestBodyUnderSetE(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		sh, err := exec.LookPath(kind)
		if err != nil {
			continue
		}
		h := home(t)
		k := fakeKingo(t, h)
		rc := filepath.Join(h, "rc")
		os.WriteFile(rc, []byte("set -e\n"+Start+"\n"+Body(kind, k, Names, true)+End+"\necho STILL-HERE\n"), 0o644)
		args := []string{"-c", `. "$1"`, "x", rc}
		if kind == "zsh" {
			args = append([]string{"-f"}, args...)
		}
		cmd := exec.Command(sh, args...)
		cmd.Env = []string{"HOME=" + h, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "STILL-HERE") {
			t.Errorf("%s: %v\n%s", kind, err, out)
		}
	}
}
