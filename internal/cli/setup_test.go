package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/rightclick"
	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// setupLaptop is a laptop with bash, its agents, and kingo in ~/.local/bin.
func setupLaptop(t *testing.T) *laptop {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	l := newLaptop(t)
	l.env["SHELL"] = "/bin/bash"
	l.parent = []string{"PATH=/usr/bin:/bin"}
	installed(t, l, versions.Names...)
	os.MkdirAll(l.places.Bin, 0o755)
	os.WriteFile(l.places.Program(), []byte("#!/bin/sh\n"), 0o755)
	return l
}

func TestSetupFirstTime(t *testing.T) {
	l := setupLaptop(t)
	r := l.run("", "setup")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	for _, want := range []string{
		"✓ practice is a kingo project now (~/projects/practice).",
		"✓ Shortcuts for your terminal, in ~/.bash_profile: kc kcy kcl kcyl ko koy",
		"✓ Right-click on a folder in the Finder, then Quick Actions: kingo: Claude Code; kingo: Claude Code, with login, no questions; kingo: OpenCode, no questions",
		"✓ kingo is set up. To change it: kingo setup",
		`Next, add your course key: kingo keys add "course key"`,
		"Then open a new terminal and type: kc",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("lacks %q:\n%s\n%s", want, r.out, r.err)
		}
	}
	rc := filepath.Join(l.places.Home, ".bash_profile")
	if have, _ := shell.Have(rc); !slices.Equal(have, shell.Names) {
		t.Errorf("block: %v", have)
	}
	if data, _ := os.ReadFile(rc); !strings.Contains(string(data), "completion bash") {
		t.Errorf("no Tab completion:\n%s", data)
	}
	mine, _ := rightclick.Mine(l.places.Home)
	if len(mine) != 3 {
		t.Errorf("right-click: %v", mine)
	}
	if !slices.ContainsFunc(l.commands, func(c []string) bool { return slices.Equal(c, []string{pbs, "-update"}) }) {
		t.Errorf("the Finder was not told: %v", l.commands)
	}
	if _, err := os.Stat(l.places.SettingsFile()); err != nil {
		t.Errorf("no settings: %v", err)
	}

	// again: nothing new, no copy of the file
	l.commands = nil
	r = l.run("", "setup")
	if r.code != 0 || !strings.Contains(r.out, "✓ ~/.bash_profile has kingo's lines already.") || strings.Contains(r.out, "is a kingo project now") {
		t.Errorf("again: %d %q %q", r.code, r.out, r.err)
	}
	if len(l.commands) != 0 {
		t.Errorf("again: %v", l.commands)
	}
	backups, _ := filepath.Glob(rc + ".kingo-backup-*")
	if len(backups) != 0 {
		t.Errorf("copies: %v", backups)
	}
}

func TestSetupKeepsWhatIsTaken(t *testing.T) {
	l := setupLaptop(t)
	rc := filepath.Join(l.places.Home, ".bash_profile")
	os.WriteFile(rc, []byte("alias kc='echo mine'\n"), 0o644)
	r := l.run("", "setup", "--yes")
	if r.code != 0 || !strings.Contains(r.err, "! kc already means something in your terminal (kc is aliased to `echo mine'), so kingo left it out.") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if have, _ := shell.Have(rc); slices.Contains(have, "kc") || !slices.Contains(have, "kcy") {
		t.Errorf("block: %v", have)
	}
	if !strings.Contains(r.out, "The file as it was before: ~/.bash_profile.kingo-backup-") {
		t.Errorf("no copy: %s", r.out)
	}
}

func TestSetupFollowsTheSettings(t *testing.T) {
	l := setupLaptop(t)
	l.goos = "linux"
	l.parent = []string{"PATH=/usr/bin:/bin"}
	s := settings.Defaults()
	s.TabCompletion, s.RightClick = false, []string{"ko"}
	settings.Save(l.places.SettingsFile(), s)
	r := l.run("", "setup")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	data, _ := os.ReadFile(filepath.Join(l.places.Home, ".bashrc"))
	if strings.Contains(string(data), "completion") || !strings.Contains(string(data), "function kc ") {
		t.Errorf(".bashrc:\n%s", data)
	}
	if mine, _ := rightclick.Mine(l.places.Home); len(mine) != 0 || strings.Contains(r.out, "Right-click") {
		t.Errorf("right-click under Linux: %v\n%s", mine, r.out)
	}
}

func TestSetupWithAFish(t *testing.T) {
	l := setupLaptop(t)
	l.env["SHELL"] = "/usr/bin/fish"
	r := l.run("", "setup")
	if r.code != 0 || !strings.Contains(r.err, "kingo writes its shortcuts for zsh and bash, and your shell is fish. Without them, type: ~/.local/bin/kingo kc") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
}

func TestUninstall(t *testing.T) {
	l := setupLaptop(t)
	l.run(goodKey+"\n", "keys", "add", "course key")
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %d %q %q", r.code, r.out, r.err)
	}
	project := filepath.Join(l.places.Home, "projects", "practice")
	if r := l.run("", "uninstall"); r.code != 1 || !strings.Contains(r.err, "kingo uninstall --yes") {
		t.Errorf("without --yes: %d %q", r.code, r.err)
	}
	r := l.run("", "uninstall", "--yes")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	for _, want := range []string{
		"✓ Took kingo's lines out of ~/.bash_profile (the file as it was before: ~/.bash_profile.kingo-backup-",
		"✓ Took out the right-click entries.",
		"✓ kingo is off this laptop.",
		"Your projects stay: ~/projects/practice",
		"Your keys and kingo's data stay in ~/.config/kingo and ~/.local/share/kingo",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("lacks %q:\n%s\n%s", want, r.out, r.err)
		}
	}
	if have, _ := shell.Have(filepath.Join(l.places.Home, ".bash_profile")); len(have) != 0 {
		t.Errorf("block: %v", have)
	}
	if mine, _ := rightclick.Mine(l.places.Home); len(mine) != 0 {
		t.Errorf("right-click: %v", mine)
	}
	it, _ := versions.Item("claude", versions.Platform())
	for _, gone := range []string{l.places.Program(), it.Dir(l.places.Programs()), l.places.Cache} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("still there: %s", gone)
		}
	}
	for _, stays := range []string{l.places.KeysFile(), l.places.ProjectsFile(), filepath.Join(project, "AGENTS.md")} {
		if _, err := os.Stat(stays); err != nil {
			t.Errorf("gone: %s", stays)
		}
	}

	r = l.run("", "uninstall", "--yes", "--keys-and-data")
	if r.code != 0 || strings.Contains(r.out, "Your keys and kingo's data stay") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
	for _, gone := range []string{l.places.Config, l.places.Share, l.places.State} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("still there: %s", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(project, "AGENTS.md")); err != nil {
		t.Errorf("the project is gone: %v", err)
	}
}

// TestUninstallLeavesKingo1 keeps what kingo 1.x has in the two folders it
// shares with kingo 2: its keys, its nono, its browser.
func TestUninstallLeavesKingo1(t *testing.T) {
	l := setupLaptop(t)
	old := []string{
		filepath.Join(l.places.Config, "openrouter.key"),
		filepath.Join(l.places.Share, "nono", "0.81.0", "nono"),
		filepath.Join(l.places.Share, "browsers", "chrome", "x"),
	}
	for _, f := range old {
		os.MkdirAll(filepath.Dir(f), 0o700)
		os.WriteFile(f, []byte("1.x\n"), 0o600)
	}
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "uninstall", "--yes", "--keys-and-data"); r.code != 0 {
		t.Fatalf("uninstall: %d %q %q", r.code, r.out, r.err)
	}
	for _, f := range old {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("kingo 1.x lost %s", f)
		}
	}
	for _, gone := range []string{l.places.KeysFile(), l.places.SettingsFile(), l.places.ProjectsFile(), l.places.Programs()} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("still there: %s", gone)
		}
	}
}

func TestRightClick(t *testing.T) {
	l := newLaptop(t)
	folder := filepath.Join(l.places.Home, "My Project")
	os.MkdirAll(folder, 0o755)
	r := l.run("", "right-click", "kcyl", folder)
	if r.code != 0 || len(l.commands) != 1 || !slices.Equal(l.commands[0][:2], []string{"open", "-a"}) || l.commands[0][2] != "Terminal" {
		t.Fatalf("%d %q %q %v", r.code, r.out, r.err, l.commands)
	}
	file := l.commands[0][3]
	data, _ := os.ReadFile(file)
	if string(data) != rightclick.Command("kcyl", folder, l.places.Program()) {
		t.Errorf("%s:\n%s", file, data)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o700 || filepath.Dir(file) != filepath.Join(l.places.Cache, "right-click") {
		t.Errorf("%s %v", file, fi.Mode())
	}
	if r := l.run("", "right-click", "kx", folder); r.code != 2 {
		t.Errorf("unknown entry: %d %q", r.code, r.err)
	}
	l.goos = "linux"
	if r := l.run("", "right-click", "kc", folder); r.code != 1 || !strings.Contains(r.err, "for a Mac") {
		t.Errorf("linux: %d %q", r.code, r.err)
	}
}

// TestCompletionLoads loads kingo's Tab completion in the real shells, as
// kingo's block does in every new terminal.
func TestCompletionLoads(t *testing.T) {
	l := newLaptop(t)
	for _, c := range []struct{ shell, check string }{
		{"zsh", `autoload -Uz compinit && compinit -i -D; eval "$(cat "$1")"; print -r -- ${_comps[kingo]}`},
		{"bash", `[ "${BASH_VERSINFO[0]}" -ge 4 ] || { echo _kingo; exit; }; eval "$(cat "$1")"; complete -p kingo`},
	} {
		sh, err := exec.LookPath(c.shell)
		if err != nil {
			t.Logf("no %s here", c.shell)
			continue
		}
		r := l.run("", "completion", c.shell)
		if r.code != 0 || !strings.Contains(r.out, "kingo") {
			t.Fatalf("%s: %d %q", c.shell, r.code, r.err)
		}
		script := filepath.Join(t.TempDir(), "completion")
		os.WriteFile(script, []byte(r.out), 0o644)
		args := []string{"-c", c.check, "x", script}
		if c.shell == "zsh" {
			args = append([]string{"-f"}, args...)
		}
		cmd := exec.Command(sh, args...)
		cmd.Env = []string{"HOME=" + l.places.Home, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "_kingo") {
			t.Errorf("%s: %v\n%s", c.shell, err, out)
		}
	}
}

func TestSetupNotAsRoot(t *testing.T) {
	l := setupLaptop(t)
	l.root = true
	if r := l.run("", "setup"); r.code != 1 || !strings.Contains(r.err, "without sudo") {
		t.Errorf("%d %q", r.code, r.err)
	}
	if _, err := os.Stat(l.places.SettingsFile()); err == nil {
		t.Error("it wrote the settings")
	}
}

// TestSetupWithKingo1 leaves the shortcuts of kingo 1.x to the student.
func TestSetupWithKingo1(t *testing.T) {
	l := setupLaptop(t)
	rc := filepath.Join(l.places.Home, ".bash_profile")
	old := shell.Old + "\nif [ -z \"${KINGO_SHORTCUTS_SKIP:-}\" ]; then\n  function kc { '/x/kingo-pod/kingo' claude \"$@\"; }\n  function kingo { '/x/kingo-pod/kingo' \"$@\"; }\nfi\n# <<< kingo shortcuts <<<\n"
	os.WriteFile(rc, []byte(old), 0o644)
	r := l.run("", "setup")
	if r.code != 0 || !strings.Contains(r.out, "~/.bash_profile has the shortcuts of kingo 1 (for the course).") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if have, _ := shell.Have(rc); slices.Contains(have, "kc") || slices.Contains(have, "kingo") || !slices.Contains(have, "ko") {
		t.Errorf("block: %v", have)
	}
	if data, _ := os.ReadFile(rc); !strings.HasPrefix(string(data), old) {
		t.Errorf("kingo 1's block changed:\n%s", data)
	}
}

// TestUninstallFindsTheFile takes kingo's lines out of a file it wrote
// under a ZDOTDIR that is not set any more.
func TestUninstallFindsTheFile(t *testing.T) {
	l := setupLaptop(t)
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("no zsh")
	}
	zd := filepath.Join(l.places.Home, ".config", "zsh")
	os.MkdirAll(zd, 0o755)
	l.env["SHELL"], l.env["ZDOTDIR"] = "/bin/zsh", zd
	if r := l.run("", "setup"); r.code != 0 || !strings.Contains(r.out, "~/.config/zsh/.zshrc") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	delete(l.env, "ZDOTDIR")
	if r := l.run("", "uninstall", "--yes"); r.code != 0 || !strings.Contains(r.out, "Took kingo's lines out of ~/.config/zsh/.zshrc") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
}

// Under Linux, setup names the packages Chrome for look lacks; without a
// terminal it installs nothing itself (Frank, 30 Nov: ask as 1.4 did).
func TestSetupNamesThePackagesOfTheBrowser(t *testing.T) {
	l := setupLaptop(t)
	l.goos = "linux"
	l.needs = []string{"libnss3", "fonts-noto-cjk"}
	r := l.run("", "setup")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if !strings.Contains(r.err, "need a few packages of your Linux. Install them once, in this terminal:\n  sudo apt-get install -y libnss3 fonts-noto-cjk\n") {
		t.Errorf("setup:\n%s", r.err)
	}
	if len(l.terminal) != 0 {
		t.Errorf("installed without a terminal: %v", l.terminal)
	}
	practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	if r := l.run("", "kc"); !strings.Contains(r.err, "! look and clickthrough need a few packages of the system first. Install them once: sudo apt-get install -y libnss3 fonts-noto-cjk") {
		t.Errorf("kc:\n%s", r.err)
	}
	delete(l.env, "KINGO_DRY_RUN")
	fakeNono(t, l, "ok", 0)
	if r := l.run("", "doctor"); !strings.Contains(r.out, "! Chrome for look needs a few packages of your Linux. Install them once: sudo apt-get install -y libnss3 fonts-noto-cjk") {
		t.Errorf("doctor:\n%s", r.out)
	}
	l.goos = "darwin"
	if r := l.run("", "doctor"); strings.Contains(r.out, "packages") {
		t.Errorf("a Mac:\n%s", r.out)
	}
}
