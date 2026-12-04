// Package folder decides whether a coding agent may work in a folder.
//
// The agent may read and write everything in the folder, and what it reads
// goes to the model's company. The rules come from kingo 1.4
// (claude_folder_rules, after the review of 18 Nov 2026), plus the cloud
// rule of Runde 34: the top of a cloud folder is refused, a folder inside
// one gets a warning.
package folder

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Env is what the rules look at besides the folder itself.
type Env struct {
	Home    string   // the home folder
	Cwd     string   // where kingo was started, for relative folders
	Path    []string // the folders of PATH
	Private []string // kingo's and nono's own folders (keys, settings, agents' logins and temp files)
}

// Result is a folder the agent may use.
type Result struct {
	Dir     string // the full path, links resolved
	Warning string // set when the folder lies in a cloud folder
}

// wide are the folders of a home folder that are too wide as a whole; a
// folder inside them is fine.
var wide = []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Movies", "Library"}

// Check applies the rules to a folder as the student typed it, for an
// agent that writes there: a project, or a folder to write in.
func Check(want string, env Env) (Result, error) { return check(want, env, true) }

// CheckRead applies the rules to a folder the agent only reads (kc --read,
// a project's folder to read): as Check, but a folder of commands or
// ~/Library/LaunchAgents is fine there, as the agent puts nothing into it
// (kingo 1.4, claude_folder_rules: those rules are for --in and --write).
func CheckRead(want string, env Env) (Result, error) { return check(want, env, false) }

func check(want string, env Env, write bool) (Result, error) {
	ex := "~/projects/thesis"
	switch {
	case want == "":
		return Result{}, fmt.Errorf("name a folder, for example %s", ex)
	case strings.HasPrefix(want, "-"):
		return Result{}, fmt.Errorf("%s is not a folder. Name a folder, for example %s", want, ex)
	case want == "~":
		want = env.Home
	case strings.HasPrefix(want, "~/"):
		want = filepath.Join(env.Home, want[2:])
	}
	if !filepath.IsAbs(want) {
		if env.Cwd == "" {
			return Result{}, fmt.Errorf("kingo-pod cannot tell which folder you are in. Name the folder in full, for example %s", ex)
		}
		want = filepath.Join(env.Cwd, want)
	}
	if isWindows(want) {
		return Result{}, fmt.Errorf("%s is a Windows folder. kingo-pod takes a folder in Linux, for example %s. The sandbox is tested there. To see that folder in Windows, open it with: explorer.exe .", want, ex)
	}
	fi, err := os.Stat(want)
	if err != nil || !fi.IsDir() {
		return Result{}, fmt.Errorf("there is no folder %s", want)
	}
	dir, err := filepath.EvalSymlinks(want)
	if err != nil {
		return Result{}, fmt.Errorf("kingo-pod cannot open the folder %s", want)
	}
	if isWindows(dir) {
		return Result{}, fmt.Errorf("%s is a Windows folder (%s). kingo-pod takes a folder in Linux", want, dir)
	}
	home := real(env.Home)
	rel, inside := below(dir, home)
	if !inside || rel == "" {
		return Result{}, fmt.Errorf("choose a folder inside your home folder (%s), not %s and not the home folder itself. The agent may read and change everything in the folder that you give it", home, dir)
	}
	if strings.HasPrefix(rel, ".") {
		return Result{}, fmt.Errorf("%s is a hidden folder of your home folder, where programs keep their settings and keys. Choose a folder for your work, or copy the files into one", dir)
	}
	for _, w := range wide {
		if same(dir, filepath.Join(home, w)) {
			return Result{}, fmt.Errorf("%s holds too much to give to the agent as a whole. The agent may read and change everything in it. Choose a folder inside it, or make one: mkdir -p %s", dir, ex)
		}
	}
	for _, p := range privatePlaces(env) {
		if _, in := below(dir, p.at); in {
			return Result{}, fmt.Errorf("%s is in %s, where kingo-pod or another program keeps its keys and settings. Choose a folder for your work, or copy the files into one", dir, p.name)
		}
		if _, holds := below(p.at, dir); holds {
			return Result{}, fmt.Errorf("%s holds %s, where kingo-pod or another program keeps its keys and settings. Choose a folder for your work, or copy the files into one", dir, p.name)
		}
	}
	if _, in := below(dir, filepath.Join(home, "Library", "LaunchAgents")); in && write {
		return Result{}, fmt.Errorf("%s is in ~/Library/LaunchAgents, where your Mac keeps programs it starts by itself at login. A program that the agent put there would run outside the sandbox. Choose another folder", dir)
	}
	for _, p := range commandPlaces(env) {
		if _, holds := below(p, dir); holds && write {
			return Result{}, fmt.Errorf("%s is or holds %s, a folder where your terminal finds its commands. A program that the agent put there would run outside the sandbox. Choose a folder without commands in it. Is a Python environment on in this terminal? Type deactivate, then start again", dir, p)
		}
	}
	res := Result{Dir: dir}
	for _, c := range cloudRoots(home) {
		if same(dir, c) {
			return Result{}, fmt.Errorf("%s is the top of a cloud folder, which holds too much to give to the agent as a whole. Choose a folder inside it, or make one", dir)
		}
		if _, in := below(dir, c); in {
			res.Warning = fmt.Sprintf("%s is in a cloud folder (%s). The agent's sessions may break when the cloud syncs them. A folder outside the cloud, like ~/projects, is safer.", dir, c)
		}
	}
	return res, nil
}

func isWindows(p string) bool { return p == "/mnt" || strings.HasPrefix(p, "/mnt/") }

// below reports whether p is top or inside top, and the path from top to p.
func below(p, top string) (string, bool) {
	rel, err := filepath.Rel(top, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	if rel == "." {
		rel = ""
	}
	return rel, true
}

func same(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// real resolves links; a path that does not exist stays as it is.
func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

type place struct{ at, name string }

// privatePlaces are kingo's and nono's folders, and where each hidden
// entry of the home folder that is a link really lies: a dotfiles setup
// keeps ~/.config in ~/dotfiles/config, where the rule for hidden folders
// does not see it (the review of 18 Nov 2026).
func privatePlaces(env Env) []place {
	var out []place
	for _, d := range env.Private {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, place{real(d), d})
		}
	}
	entries, _ := os.ReadDir(env.Home)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(env.Home, e.Name())
		target, err := filepath.EvalSymlinks(link)
		if err != nil {
			continue
		}
		// A linked file such as ~/.zshrc: the file is private, its folder is not.
		out = append(out, place{target, link})
	}
	return out
}

// commandPlaces are the folders of PATH and ~/bin, as on the disk. A
// program put there runs outside the sandbox the next time someone starts
// it (the review of 18 Nov 2026).
func commandPlaces(env Env) []string {
	var out []string
	for _, p := range append(append([]string{}, env.Path...), filepath.Join(env.Home, "bin")) {
		if !filepath.IsAbs(p) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, real(p))
		}
	}
	return out
}

// cloudRoots are the tops of the cloud folders kingo knows: iCloud Drive,
// the File Provider folders (OneDrive, Dropbox, Google Drive …) in
// ~/Library/CloudStorage, and the classic ~/Dropbox and ~/OneDrive.
func cloudRoots(home string) []string {
	out := []string{
		filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs"),
		filepath.Join(home, "Dropbox"),
		filepath.Join(home, "OneDrive"),
	}
	if entries, err := os.ReadDir(filepath.Join(home, "Library", "CloudStorage")); err == nil {
		for _, e := range entries {
			out = append(out, filepath.Join(home, "Library", "CloudStorage", e.Name()))
		}
	}
	var exist []string
	for _, c := range out {
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			exist = append(exist, real(c))
		}
	}
	return exist
}

// Within reports whether the folder a lies in the folder b, or is b; both
// full paths with links resolved.
func Within(a, b string) bool {
	_, in := below(a, b)
	return in
}
