package rightclick

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	home := t.TempDir()
	kingo := "/Users/o'neil/.local/bin/kp"
	foreign := filepath.Join(Dir(home), "Mine.workflow", "Contents")
	os.MkdirAll(foreign, 0o755)
	os.WriteFile(filepath.Join(foreign, "Info.plist"), []byte("<string>com.example.mine</string>"), 0o644)

	made, removed, err := Write(home, kingo, []string{"kpc", "kpcyl", "kpoy"})
	if err != nil || len(removed) != 0 || !slices.Equal(made, []string{"kingo pod: Claude Code", "kingo pod: Claude Code, with login, no questions", "kingo pod: OpenCode, no questions"}) {
		t.Fatalf("%v %v %v", made, removed, err)
	}
	kc := filepath.Join(Dir(home), "kingo pod - Claude Code.workflow", "Contents")
	doc, _ := os.ReadFile(filepath.Join(kc, "document.wflow"))
	if !strings.Contains(string(doc), `<string>exec '/Users/o'\''neil/.local/bin/kp' right-click kpc "$@"</string>`) {
		t.Errorf("script:\n%s", doc)
	}
	info, _ := os.ReadFile(filepath.Join(kc, "Info.plist"))
	for _, want := range []string{"<string>io.huettner.kp.kpc</string>", "<string>kingo pod: Claude Code</string>", "<string>public.folder</string>", "<string>com.apple.finder</string>"} {
		if !strings.Contains(string(info), want) {
			t.Errorf("Info.plist lacks %s", want)
		}
	}
	if runtime.GOOS == "darwin" {
		for _, f := range []string{"Info.plist", "document.wflow"} {
			if out, err := exec.Command("plutil", "-lint", filepath.Join(kc, f)).CombinedOutput(); err != nil {
				t.Errorf("plutil %s: %v %s", f, err, out)
			}
		}
	}

	if made, removed, err := Write(home, kingo, []string{"kpc", "kpcyl", "kpoy"}); err != nil || len(made)+len(removed) != 0 {
		t.Errorf("again: %v %v %v", made, removed, err)
	}
	made, removed, err = Write(home, kingo, []string{"kpo"})
	if err != nil || !slices.Equal(made, []string{"kingo pod: OpenCode"}) || len(removed) != 3 {
		t.Errorf("fewer: %v %v %v", made, removed, err)
	}
	if _, removed, _ := Write(home, kingo, nil); len(removed) != 1 {
		t.Errorf("none: %v", removed)
	}
	left, _ := os.ReadDir(Dir(home))
	if len(left) != 1 || left[0].Name() != "Mine.workflow" {
		t.Errorf("left: %v", left)
	}
}

func TestCommand(t *testing.T) {
	got := Command("kpcyl", "/Users/me/My Project's", "/Users/me/.local/bin/kp")
	for _, want := range []string{"rm -f -- \"$0\"\n", "cd -- '/Users/me/My Project'\\''s' || exit 1\n", "exec '/Users/me/.local/bin/kp' kpcyl '/Users/me/My Project'\\''s'\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

// TestAutomatorRunsIt runs the entry the way the Finder does, through
// Automator, with a kingo that notes what it got. Only in the CI on a Mac
// (KINGO_TEST_AUTOMATOR=1): a program in a sandbox may not use Automator.
func TestAutomatorRunsIt(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("KINGO_TEST_AUTOMATOR") != "1" {
		t.Skip("only in the CI on a Mac")
	}
	home := t.TempDir()
	got := filepath.Join(home, "got.txt")
	kingo := filepath.Join(home, "kingo")
	os.WriteFile(kingo, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+got+"'\n"), 0o755)
	if _, _, err := Write(home, kingo, []string{"kpcyl"}); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(Dir(home), "kingo pod - Claude Code, with login, no questions.workflow")
	if out, err := exec.Command("/System/Library/CoreServices/pbs", "-read_bundle", bundle).CombinedOutput(); err != nil ||
		!strings.Contains(string(out), "kingo pod: Claude Code, with login, no questions") || !strings.Contains(string(out), "public.folder") {
		t.Errorf("pbs: %v\n%s", err, out)
	}
	folder := filepath.Join(home, "My Project's")
	os.Mkdir(folder, 0o755)
	if out, err := exec.Command("/usr/bin/automator", "-i", folder, bundle).CombinedOutput(); err != nil {
		t.Fatalf("automator: %v\n%s", err, out)
	}
	if data, _ := os.ReadFile(got); string(data) != "right-click\nkpcyl\n"+folder+"\n" {
		t.Errorf("kingo pod got %q", data)
	}
}
