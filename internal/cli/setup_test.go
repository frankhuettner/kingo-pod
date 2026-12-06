package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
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
		"✓ practice is a kingo-pod project now (~/projects/practice).",
		"✓ kingo-pod wrote its shortcuts for your terminal into ~/.bash_profile: kpc kpcy kpcl kpcyl kpo kpoy",
		"✓ kingo-pod made these right-click entries: kingo-pod: Claude Code; kingo-pod: Claude Code, with login, no questions; kingo-pod: OpenCode, no questions\n  You find them when you right-click on a folder in the Finder, under Quick Actions.",
		"✓ kingo-pod is set up. To change the setup later, run: kp setup",
		`Next, add your course key: kp keys add "course key"`,
		"Then open a new terminal and type: kpc",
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
	if r.code != 0 || !strings.Contains(r.out, "✓ ~/.bash_profile has kingo-pod's lines already.") || strings.Contains(r.out, "is a kingo-pod project now") {
		t.Errorf("again: %d %q %q", r.code, r.out, r.err)
	}
	if len(l.commands) != 0 {
		t.Errorf("again: %v", l.commands)
	}
	backups, _ := filepath.Glob(rc + ".kingo-pod-backup-*")
	if len(backups) != 0 {
		t.Errorf("copies: %v", backups)
	}
}

func TestSetupKeepsWhatIsTaken(t *testing.T) {
	l := setupLaptop(t)
	rc := filepath.Join(l.places.Home, ".bash_profile")
	os.WriteFile(rc, []byte("alias kpc='echo mine'\n"), 0o644)
	r := l.run("", "setup", "--yes")
	if r.code != 0 || !strings.Contains(r.err, "! kpc already means something in your terminal (kpc is aliased to `echo mine'), so kingo-pod left it out.") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if have, _ := shell.Have(rc); slices.Contains(have, "kpc") || !slices.Contains(have, "kpcy") {
		t.Errorf("block: %v", have)
	}
	if !strings.Contains(r.out, "kingo-pod kept a copy of the file as it was before: ~/.bash_profile.kingo-pod-backup-") {
		t.Errorf("no copy: %s", r.out)
	}
}

func TestSetupFollowsTheSettings(t *testing.T) {
	l := setupLaptop(t)
	l.goos = "linux"
	l.parent = []string{"PATH=/usr/bin:/bin"}
	s := settings.Defaults()
	s.TabCompletion, s.RightClick = false, []string{"kpo"}
	settings.Save(l.places.SettingsFile(), s)
	r := l.run("", "setup")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	data, _ := os.ReadFile(filepath.Join(l.places.Home, ".bashrc"))
	if strings.Contains(string(data), "completion") || !strings.Contains(string(data), "function kpc ") {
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
	if r.code != 0 || !strings.Contains(r.err, "kingo-pod writes its shortcuts for zsh and bash, and your shell is fish. Without the shortcuts, type the full command: ~/.local/bin/kp kpc") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
}

func TestUninstall(t *testing.T) {
	l := setupLaptop(t)
	l.run(goodKey+"\n", "keys", "add", "course key")
	keys.ChangeChoices(l.places.ModelsFile(), l.places.ModelsLock(), func(c keys.Choices) {
		c["mine"] = keys.Model{ID: "openai/gpt-oss-20b", Context: 131072}
	})
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %d %q %q", r.code, r.out, r.err)
	}
	project := filepath.Join(l.places.Home, "projects", "practice")
	// a backup of the project, which has no course (part 7o)
	if r := l.run("", "backup", project); r.code != 0 {
		t.Fatalf("backup: %s", r.err)
	}
	if r := l.run("", "uninstall"); r.code != 1 || !strings.Contains(r.err, "kp uninstall --yes") {
		t.Errorf("without --yes: %d %q", r.code, r.err)
	}
	r := l.run("", "uninstall", "--yes")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	for _, want := range []string{
		"✓ kingo-pod took its lines out of ~/.bash_profile.\n  It kept a copy of the file as it was before: ~/.bash_profile.kingo-pod-backup-",
		"✓ kingo-pod took out its right-click entries.",
		"✓ kingo-pod is off this laptop.",
		"Your projects stay: ~/projects/practice",
		"Your keys and kingo-pod's data stay in ~/.config/kingo-pod and ~/.local/share/kingo-pod",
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
	for _, stays := range []string{l.places.KeysFile(), l.places.ModelsFile(), l.places.ProjectsFile(), filepath.Join(project, "AGENTS.md"), l.places.BackupsOfProjects()} {
		if _, err := os.Stat(stays); err != nil {
			t.Errorf("gone: %s", stays)
		}
	}

	// the question names the moments that go (code review of 7o)
	if !strings.Contains(dataGoes, "the moments kp undo saved of your projects without a course") {
		t.Errorf("the question: %s", dataGoes)
	}
	r = l.run("", "uninstall", "--yes", "--keys-and-data")
	if r.code != 0 || strings.Contains(r.out, "Your keys and kingo-pod's data stay") {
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
	r := l.run("", "right-click", "kpcyl", folder)
	if r.code != 0 || len(l.commands) != 1 || !slices.Equal(l.commands[0][:2], []string{"open", "-a"}) || l.commands[0][2] != "Terminal" {
		t.Fatalf("%d %q %q %v", r.code, r.out, r.err, l.commands)
	}
	file := l.commands[0][3]
	data, _ := os.ReadFile(file)
	if string(data) != rightclick.Command("kpcyl", folder, l.places.Program()) {
		t.Errorf("%s:\n%s", file, data)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o700 || filepath.Dir(file) != filepath.Join(l.places.Cache, "right-click") {
		t.Errorf("%s %v", file, fi.Mode())
	}
	if r := l.run("", "right-click", "kx", folder); r.code != 2 {
		t.Errorf("unknown entry: %d %q", r.code, r.err)
	}
	l.goos = "linux"
	if r := l.run("", "right-click", "kpc", folder); r.code != 1 || !strings.Contains(r.err, "for a Mac") {
		t.Errorf("linux: %d %q", r.code, r.err)
	}
}

// TestCompletionLoads loads kingo's Tab completion in the real shells, as
// kingo's block does in every new terminal.
func TestCompletionLoads(t *testing.T) {
	l := newLaptop(t)
	for _, c := range []struct{ shell, check string }{
		{"zsh", `autoload -Uz compinit && compinit -i -D; eval "$(cat "$1")"; print -r -- ${_comps[kp]}`},
		{"bash", `[ "${BASH_VERSINFO[0]}" -ge 4 ] || { echo _kp; exit; }; eval "$(cat "$1")"; complete -p kp`},
	} {
		sh, err := exec.LookPath(c.shell)
		if err != nil {
			t.Logf("no %s here", c.shell)
			continue
		}
		r := l.run("", "completion", c.shell)
		if r.code != 0 || !strings.Contains(r.out, "kp") {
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
		if err != nil || !strings.Contains(string(out), "_kp") {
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
	if r.code != 0 || !strings.Contains(r.out, "~/.bash_profile has the shortcuts of kingo 1 too. kingo-pod leaves them alone. Its own shortcuts begin with kp.") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if have, _ := shell.Have(rc); !slices.Contains(have, "kpc") || !slices.Contains(have, "kp") || !slices.Contains(have, "kpo") {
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
	if r := l.run("", "uninstall", "--yes"); r.code != 0 || !strings.Contains(r.out, "kingo-pod took its lines out of ~/.config/zsh/.zshrc") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
}

// Under Linux, setup names the packages Chrome for look lacks; without a
// terminal it installs nothing itself (Frank, 30 Nov: ask as 1.4 did).
func TestSetupNamesThePackagesOfTheBrowser(t *testing.T) {
	l := setupLaptop(t)
	l.goos = "linux"
	l.needs = []string{"libnss3", "fonts-noto-cjk"}
	// the same line in setup, kc and doctor
	const want = "! look and clickthrough need a few packages of your Linux. Install them once: sudo apt-get install -y libnss3 fonts-noto-cjk\n"
	r := l.run("", "setup")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if !strings.Contains(r.err, want) {
		t.Errorf("setup:\n%s", r.err)
	}
	if len(l.terminal) != 0 {
		t.Errorf("installed without a terminal: %v", l.terminal)
	}
	practice(t, l)
	l.env["KINGO_DRY_RUN"] = "1"
	if r := l.run("", "kpc"); !strings.Contains(r.err, want) {
		t.Errorf("kpc:\n%s", r.err)
	}
	delete(l.env, "KINGO_DRY_RUN")
	fakeNono(t, l, "ok", 0)
	if r := l.run("", "doctor"); !strings.Contains(r.out, want) {
		t.Errorf("doctor:\n%s", r.out)
	}
	l.goos = "darwin"
	if r := l.run("", "doctor"); strings.Contains(r.out, "packages") {
		t.Errorf("a Mac:\n%s", r.out)
	}
}
