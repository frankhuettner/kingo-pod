package folder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fixture struct {
	home string
	env  Env
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var is a link to /private/var
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	for _, d := range []string{
		"projects/thesis", "Desktop/notes", "Documents", "Library/LaunchAgents",
		"Library/CloudStorage/OneDrive-SKKU/course", ".config/kingo-pod", ".local/bin", "dotfiles/config", "bin",
	} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink(filepath.Join(home, "dotfiles", "config"), filepath.Join(home, ".dots"))
	os.Symlink(filepath.Join(home, "projects", "thesis"), filepath.Join(home, "thesis-link"))
	return fixture{home, Env{
		Home:    home,
		Cwd:     filepath.Join(home, "projects"),
		Path:    []string{filepath.Join(home, ".local/bin"), "/usr/bin", "relative/bin"},
		Private: []string{filepath.Join(home, ".config/kingo-pod")},
	}}
}

func TestAllowed(t *testing.T) {
	f := newFixture(t)
	for _, want := range []string{"~/projects/thesis", "thesis", f.home + "/thesis-link", "~/Desktop/notes"} {
		r, err := Check(want, f.env)
		if err != nil {
			t.Errorf("%s: %v", want, err)
			continue
		}
		if r.Dir != filepath.Join(f.home, "projects", "thesis") && r.Dir != filepath.Join(f.home, "Desktop", "notes") {
			t.Errorf("%s: dir %s", want, r.Dir)
		}
		if r.Warning != "" {
			t.Errorf("%s: warning %q", want, r.Warning)
		}
	}
}

func TestRefused(t *testing.T) {
	f := newFixture(t)
	cases := map[string]string{
		"":                                     "name a folder",
		"--yes":                                "is not a folder",
		"/mnt/c/Users/min":                     "Windows folder",
		"~/nope":                               "there is no folder",
		"~":                                    "inside your home folder",
		"/usr":                                 "inside your home folder",
		"~/.config":                            "hidden folder",
		"~/Desktop":                            "holds too much to give to the agent as a whole",
		"~/Documents":                          "holds too much to give to the agent as a whole",
		"~/Library":                            "holds too much to give to the agent as a whole",
		"~/dotfiles":                           "keeps its keys and settings", // holds what ~/.dots points to
		"~/dotfiles/config":                    "keeps its keys and settings",
		"~/Library/LaunchAgents":               "LaunchAgents",
		"~/bin":                                "commands",
		"~/Library/CloudStorage/OneDrive-SKKU": "top of a cloud folder",
	}
	for want, why := range cases {
		_, err := Check(want, f.env)
		if err == nil {
			t.Errorf("%q: allowed", want)
			continue
		}
		if !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v (want %q)", want, err, why)
		}
	}
}

func TestHomeHoldingPrivate(t *testing.T) {
	f := newFixture(t)
	// ~/.local holds ~/.local/bin (PATH): hidden anyway; a normal folder holding PATH:
	os.MkdirAll(filepath.Join(f.home, "tools", "bin"), 0o755)
	f.env.Path = append(f.env.Path, filepath.Join(f.home, "tools", "bin"))
	if _, err := Check("~/tools", f.env); err == nil || !strings.Contains(err.Error(), "commands") {
		t.Errorf("~/tools: %v", err)
	}
}

func TestCloudWarning(t *testing.T) {
	f := newFixture(t)
	r, err := Check("~/Library/CloudStorage/OneDrive-SKKU/course", f.env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Warning, "cloud folder") {
		t.Errorf("warning %q", r.Warning)
	}
}

func TestRelativeWithoutCwd(t *testing.T) {
	f := newFixture(t)
	f.env.Cwd = ""
	if _, err := Check("thesis", f.env); err == nil {
		t.Error("relative folder without cwd allowed")
	}
}
