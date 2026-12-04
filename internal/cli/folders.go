package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/folder"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// More folders for a project (plan of step 3, part 3g): kept with the
// project (kingo projects, then Folders) or for one start (kc --read
// <folder>, --write <folder>, as in kingo 1.4). The rules are those of a
// project's folder (folder.Check; only to read: folder.CheckRead), and
// more: not in the project, the project not in it, and no other kingo
// project to write in.

// noCopy is what kingo says of a folder the agent may change.
const noCopy = "kingo-pod keeps no copy of this folder, because its commits and undo reach only the project"

// splitFolders takes kc's own options from the start of its arguments:
// the project's folder, and --read and --write with theirs. The rest goes
// to the agent.
func splitFolders(args []string) (want string, read, write, rest []string, err error) {
	took := false
	for len(args) > 0 {
		a := args[0]
		name, value, eq := strings.Cut(a, "=")
		if name != "--read" && name != "--write" {
			if !took && !strings.HasPrefix(a, "-") {
				want, took, args = a, true, args[1:]
				continue
			}
			return want, read, write, args, nil
		}
		args = args[1:]
		if !eq && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			value, args = args[0], args[1:]
		}
		if value == "" {
			return "", nil, nil, nil, usageError{fmt.Sprintf("%s needs a folder, for example: kpc %s ~/projects/notes", name, name)}
		}
		if name == "--read" {
			read = append(read, value)
		} else {
			write = append(write, value)
		}
	}
	return want, read, write, nil, nil
}

// moreFolder checks a folder for p: write says the agent may change it.
// It returns the folder, full and with links resolved.
func (a *App) moreFolder(l *project.List, p *project.Project, want string, write bool) (string, error) {
	env := a.folderEnv(a.cwd())
	check := folder.CheckRead
	if write {
		check = folder.Check
	}
	res, err := check(want, env)
	if err != nil {
		return "", err
	}
	dir := res.Dir
	switch {
	case folder.Within(dir, p.Dir):
		return "", fmt.Errorf("%s is in the project %s already", a.short(dir), p.Name)
	case folder.Within(p.Dir, dir):
		return "", fmt.Errorf("%s holds the project %s. Choose a folder beside it", a.short(dir), p.Name)
	}
	if write {
		for _, q := range l.Projects {
			if q.ID != p.ID && (folder.Within(dir, q.Dir) || folder.Within(q.Dir, dir)) {
				return "", fmt.Errorf("%s is or holds the kingo-pod project %s. An agent of %s would change it without the commits that kingo-pod makes for %s. Give it to the agent to read only (--read), or open %s itself", a.short(dir), q.Name, p.Name, q.Name, q.Name)
			}
		}
	}
	if res.Warning != "" {
		fmt.Fprintln(a.Err, "! "+res.Warning)
	}
	return dir, nil
}

// startFolders are the more folders of this start: the project's, and
// those of kc --read and --write. A folder of the project that is gone,
// or no longer passes the rules, kc leaves out and says so.
func (a *App) startFolders(l *project.List, p *project.Project, read, write []string) (r, w []string, err error) {
	for _, f := range p.Folders {
		dir, err := a.moreFolder(l, p, f.Dir, f.Write)
		if err != nil {
			fmt.Fprintf(a.Err, "! kingo-pod leaves out %s. %s. To take it off the list, run kp projects and choose %s, then Give its agents more folders.\n", a.short(f.Dir), upper(err.Error()), p.Name)
			continue
		}
		if f.Write {
			w = append(w, dir)
		} else {
			r = append(r, dir)
		}
	}
	for _, want := range read {
		dir, err := a.moreFolder(l, p, want, false)
		if err != nil {
			return nil, nil, fmt.Errorf("kingo-pod cannot give the agent %s to read: %w", want, err)
		}
		r = append(r, dir)
	}
	for _, want := range write {
		dir, err := a.moreFolder(l, p, want, true)
		if err != nil {
			return nil, nil, fmt.Errorf("kingo-pod cannot give the agent %s to change: %w", want, err)
		}
		w = append(w, dir)
	}
	// each once; a folder to change is one to read too
	w = once(w)
	r = slices.DeleteFunc(once(r), func(d string) bool { return slices.Contains(w, d) })
	return r, w, nil
}

// once keeps the first of each folder, in order.
func once(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// addFolder gives p one more folder, kept until the student takes it away.
func (a *App) addFolder(l *project.List, p *project.Project, want string, write bool) error {
	dir, err := a.moreFolder(l, p, want, write)
	if err != nil {
		return err
	}
	p.Folders = slices.DeleteFunc(p.Folders, func(f project.Folder) bool { return f.Dir == dir })
	p.Folders = append(p.Folders, project.Folder{Dir: dir, Write: write})
	if err := a.saveProjects(l); err != nil {
		return err
	}
	if write {
		fmt.Fprintf(a.Out, "✓ The agents of %s may read and change %s at each start. %s.\n", p.Name, a.short(dir), noCopy)
	} else {
		fmt.Fprintf(a.Out, "✓ The agents of %s may read %s at each start.\n", p.Name, a.short(dir))
	}
	return nil
}

// foldersLine says a project's more folders: "~/data (read) · ~/out (read
// and write)".
func (a *App) foldersLine(p project.Project) string {
	var out []string
	for _, f := range p.Folders {
		out = append(out, fmt.Sprintf("%s (%s)", a.short(f.Dir), f.How()))
	}
	return strings.Join(out, " · ")
}

// projectFolders is the menu kingo projects, then a project, then Folders.
func (a *App) projectFolders(l *project.List, p *project.Project) error {
	list := []choice{{"+ Add a folder", "+"}}
	for _, f := range p.Folders {
		list = append(list, choice{fmt.Sprintf("%s  (%s) · take it away", a.short(f.Dir), f.How()), f.Dir})
	}
	picked, err := a.choose(fmt.Sprintf("More folders for %s. Its agents may use them at each start.", p.Name), list)
	if err != nil {
		return err
	}
	if picked != "+" {
		p.Folders = slices.DeleteFunc(p.Folders, func(f project.Folder) bool { return f.Dir == picked })
		if err := a.saveProjects(l); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "✓ The agents of %s no longer get %s.\n", p.Name, a.short(picked))
		return nil
	}
	want, err := a.askText("The folder", "~/projects/notes", nil)
	if err != nil {
		return err
	}
	if want == "" {
		return errors.New("you gave no folder. Nothing changed")
	}
	how, err := a.choose("May the agents change it?", []choice{
		{"Read only", "read"},
		{"Read and write (" + noCopy + ")", "write"},
	})
	if err != nil {
		return err
	}
	return a.addFolder(l, p, want, how == "write")
}
