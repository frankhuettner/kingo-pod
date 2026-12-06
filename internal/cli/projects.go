package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/folder"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
)

// projectsCmd is `kingo projects`: the list is the menu; `new` and `remove`
// are the direct forms for workbooks and scripts (Skizze, Runde 29; Frank,
// 30 Nov: "besser kingo projects … und dort kann man dann new usw.
// auswählen").
func (a *App) projectsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:         "projects",
		Short:       "your projects: open, new, pack, load, browser, remove",
		Annotations: map[string]string{levelKey: Student},
		Args:        cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return a.projectsMenu(c.Context())
		},
	}
	var key string
	add := &cobra.Command{
		Use:   "new <folder>",
		Short: "make a folder a project, and the folder if it is not there",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.projectsNew(args[0], key)
		},
	}
	add.Flags().StringVar(&key, "key", "", "the name of the key the project uses, when you have several")
	var yes bool
	remove := &cobra.Command{
		Use:   "remove <folder>",
		Short: "kingo-pod forgets a project; the folder and your files stay",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.projectsRemove(args[0], yes)
		},
	}
	remove.Flags().BoolVar(&yes, "yes", false, "remove without asking")
	pack := &cobra.Command{
		Use:   "pack [<folder>]",
		Short: "pack files, workflows and flows into one file, to hand in",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.packProject(c.Context(), firstArg(args))
		},
	}
	load := &cobra.Command{
		Use:   "load <file> [<folder>]",
		Short: "load a packed file; kingo-pod saves the project first",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			return a.loadPacked(c.Context(), args[0], firstArg(args[1:]))
		},
	}
	browser := &cobra.Command{
		Use:   "browser on|off [<folder>]",
		Short: "give its agents a browser they drive, or take it away",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(_ *cobra.Command, args []string) error {
			if args[0] != "on" && args[0] != "off" {
				return fmt.Errorf("kp projects browser takes on or off, not %q. For example: kp projects browser on", args[0])
			}
			return a.projectsBrowser(args[0] == "on", firstArg(args[1:]))
		},
	}
	cmd.AddCommand(add, pack, load, browser, remove)
	return cmd
}

// projectsBrowser gives the agents of the project in want, or of the folder
// the student is in, a browser, or takes it away (part 7c).
func (a *App) projectsBrowser(on bool, want string) error {
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	if want == "" {
		want = a.cwd()
	}
	p := a.findProject(l, want)
	if p == nil {
		return fmt.Errorf("%s is not a kingo-pod project. Name one, for example: kp projects browser on ~/projects/practice. See yours: kp projects", a.short(a.full(want)))
	}
	return a.setBrowser(l, p, on)
}

// setBrowser turns the browser of p's agents on or off, from their next
// start: Playwright's MCP server with the locks of clickthrough (Frank, 6
// Dec 2026: "pro Projekt einschaltbar").
func (a *App) setBrowser(l *project.List, p *project.Project, on bool) error {
	if p.Browser == on {
		if on {
			fmt.Fprintf(a.Out, "The agents of %s have a browser already.\n", p.Name)
		} else {
			fmt.Fprintf(a.Out, "The agents of %s have no browser. Nothing changed.\n", p.Name)
		}
		return nil
	}
	p.Browser = on
	if err := a.saveProjects(l); err != nil {
		return err
	}
	if on {
		fmt.Fprintf(a.Out, "✓ The agents of %s have a browser from their next start: they open pages, click and type themselves, with the locks of clickthrough.\n", p.Name)
		fmt.Fprintln(a.Out, "  Its tools take room in every request to the model. To take it away again: kp projects browser off")
	} else {
		fmt.Fprintf(a.Out, "✓ The agents of %s have no browser from their next start. look and clickthrough stay.\n", p.Name)
	}
	return nil
}

func (a *App) loadProjects() (*project.List, error) { return project.Load(a.Places.ProjectsFile()) }

func (a *App) saveProjects(l *project.List) error { return l.Save(a.Places.ProjectsFile()) }

// The project used last: kc opens it when the student is in no project's
// folder (Skizze, "Befehle").
func (a *App) lastFile() string { return filepath.Join(a.Places.State, "last-project") }

func (a *App) last() string {
	data, _ := os.ReadFile(a.lastFile())
	return strings.TrimSpace(string(data))
}

func (a *App) setLast(id string) {
	if os.MkdirAll(a.Places.State, 0o700) == nil {
		os.WriteFile(a.lastFile(), []byte(id+"\n"), 0o600)
	}
}

// folderEnv is what the folder rules look at.
func (a *App) folderEnv(cwd string) folder.Env {
	return folder.Env{
		Home: a.Places.Home, Cwd: cwd, Path: filepath.SplitList(a.Getenv("PATH")),
		Private: []string{
			a.Places.Config, a.Places.Share, a.Places.State, a.Places.Cache,
			filepath.Join(a.Places.Home, ".config", "nono"), filepath.Join(a.Places.Home, ".local", "state", "nono"),
		},
	}
}

func (a *App) cwd() string {
	if a.Cwd == nil {
		return ""
	}
	cwd, err := a.Cwd()
	if err != nil {
		return ""
	}
	return cwd
}

// full is a folder the student names, as a full path: ~ and ~/… from the
// home folder, any other relative path from where kingo was started.
func (a *App) full(want string) string {
	switch {
	case want == "~":
		return a.Places.Home
	case strings.HasPrefix(want, "~/"):
		return filepath.Join(a.Places.Home, want[2:])
	case !filepath.IsAbs(want) && a.cwd() != "":
		return filepath.Join(a.cwd(), want)
	}
	return filepath.Clean(want)
}

// short writes a folder the way the student types it: ~/projects/practice.
func (a *App) short(dir string) string {
	homes := []string{a.Places.Home}
	if real, err := filepath.EvalSymlinks(a.Places.Home); err == nil && real != a.Places.Home {
		homes = append(homes, real) // a home reached through a link (/var is /private/var on a Mac)
	}
	for _, home := range homes {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return "~/" + rel
		}
	}
	return dir
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// projectFor is the project kc or ko opens. With a folder: the project that
// holds it; a folder that is none becomes one, after one question (Skizze,
// "Agenten": "Make 'Desktop' a kingo project?"). Without: the project of the
// folder the student is in, else the one used last, else the folder the
// student is in. nil and no error: the student said no.
func (a *App) projectFor(want string) (*project.Project, *project.List, error) {
	l, err := a.loadProjects()
	if err != nil {
		return nil, nil, err
	}
	cwd := a.cwd()
	env := a.folderEnv(cwd)
	open := func(p *project.Project) (*project.Project, *project.List, error) {
		res, err := folder.Check(p.Dir, env)
		if err != nil {
			return nil, nil, err
		}
		if res.Warning != "" {
			fmt.Fprintln(a.Err, "! "+res.Warning)
		}
		return p, l, nil
	}
	if want == "" {
		p, why := a.pick(l, cwd)
		switch why {
		case movedFolder:
			fmt.Fprintf(a.Err, "kingo-pod found the project %s in its new folder, %s.\n", p.Name, a.short(p.Dir))
		case usedLast:
			fmt.Fprintf(a.Err, "kingo-pod opens %s (%s), the project that you used last.\n", p.Name, a.short(p.Dir))
		}
		if p != nil {
			return open(p)
		}
		want = cwd
	}
	res, err := folder.Check(want, env)
	if err != nil {
		if len(l.Projects) == 0 {
			return nil, nil, fmt.Errorf("%w\nTo start, make a project: kp projects new ~/projects/practice", err)
		}
		return nil, nil, err
	}
	if res.Warning != "" {
		fmt.Fprintln(a.Err, "! "+res.Warning)
	}
	if p, moved := l.Find(res.Dir, a.Places.Home); p != nil {
		if moved {
			fmt.Fprintf(a.Err, "kingo-pod found the project %s in its new folder, %s.\n", p.Name, a.short(p.Dir))
		}
		return p, l, nil
	}
	if !a.interactive() {
		return nil, nil, fmt.Errorf("%s is not a kingo-pod project yet. Make it one: kp projects new %s", a.short(res.Dir), quoteArg(a.short(res.Dir)))
	}
	yes, err := a.confirmWith(fmt.Sprintf("Make %q a kingo-pod project?", filepath.Base(res.Dir)),
		"kingo-pod adds AGENTS.md and the folders ai-briefing, ai-skills, ai-memory and ai-sessions, and keeps your files in git.")
	if err != nil {
		return nil, nil, err
	}
	if !yes {
		fmt.Fprintln(a.Out, "Nothing changed. kpc and kpo work only in kingo-pod projects. To see yours, run: kp projects")
		return nil, nil, nil
	}
	p, err := a.makeProject(l, projectToMake{dir: res.Dir})
	return p, l, err
}

// reason says why kc opens a project when no folder is named.
type reason int

const (
	none reason = iota
	inFolder
	movedFolder
	usedLast
)

func (r reason) String() string {
	return [...]string{"", "you are in its folder", "you are in its folder, which moved", "it is the project you used last"}[r]
}

// pick is the project kc opens without a folder, and why: the one whose
// folder the student is in, else the one used last; nil if none.
func (a *App) pick(l *project.List, cwd string) (*project.Project, reason) {
	if real, err := filepath.EvalSymlinks(cwd); err == nil && cwd != "" {
		if p, moved := l.Find(real, a.Places.Home); p != nil {
			if moved {
				return p, movedFolder
			}
			return p, inFolder
		}
	}
	if p := l.ByID(a.last()); p != nil && isDir(p.Dir) {
		return p, usedLast
	}
	return nil, none
}

// quoteArg quotes a folder for the shell when it needs it.
func quoteArg(s string) string {
	if !strings.ContainsAny(s, " '\"$`\\!*?[](){}&;|<>#") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// projectToMake is a project for makeProject to make.
type projectToMake struct {
	dir  string // checked with folder.Check
	name string // "" for the folder's name
	key  string // the name of the key the student chose, if any
	// course is the course, by the name kingo keeps it under. A course's
	// project gets its keys from install, or from kc at the first start
	course string
}

// makeProject turns a checked folder into a project: kingo's files and the
// course's, git, the key, the list.
func (a *App) makeProject(l *project.List, np projectToMake) (*project.Project, error) {
	f, _, err := a.loadKeys()
	if err != nil {
		return nil, err
	}
	dir, name := np.dir, np.name
	if name == "" {
		name = filepath.Base(dir)
	}
	var key *keys.Key
	if np.course == "" {
		key, err = a.pickKey(f, np.key, nil, "claude", name, "kp projects new "+quoteArg(a.short(dir))+" --key \"my own\"")
		if err != nil {
			return nil, err
		}
	}
	s, err := settings.Load(a.Places.SettingsFile())
	if err != nil {
		return nil, err
	}
	p := &project.Project{Name: name, Dir: dir, ID: project.NewID(), Added: a.Now(), Course: np.course}
	c, _, err := a.ensure(p)
	if err != nil {
		return nil, err
	}
	switch above := project.GitAbove(dir, a.Places.Home); {
	case project.HasGit(dir):
		fmt.Fprintln(a.Out, "This folder has git already. kingo-pod added only its own files and its lines in .gitignore.")
	case above != "":
		fmt.Fprintf(a.Out, "! This folder is inside the git repository %s. kingo-pod does not start git here, and it does not commit.\n", a.short(above))
	default:
		if err := project.Init(dir); err != nil {
			return nil, fmt.Errorf("kingo-pod could not start git in %s: %w", dir, err)
		}
		if s.Commits {
			a.commit(dir, project.MsgNew, c.OutOfGit()...)
		}
	}
	if key != nil {
		p.Keys = map[string]string{key.Kind: key.ID()}
	}
	l.Add(*p)
	if err := a.saveProjects(l); err != nil {
		return nil, err
	}
	a.setLast(p.ID)
	a.Log.Info("new project", "id", p.ID)
	fmt.Fprintf(a.Out, "✓ %s is a kingo-pod project now (%s).\n", name, a.short(dir))
	return l.ByID(p.ID), nil
}

// commit saves the project's files in git and says what it left out; it
// never stops a start.
func (a *App) commit(dir, message string, outOfGit ...string) {
	s, err := project.Save(dir, message, a.Now(), outOfGit...)
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not commit your files: %v\n", err)
		a.Log.Info("commit failed", "error", err.Error())
		return
	}
	for _, f := range s.LeftOut {
		fmt.Fprintf(a.Err, "! kingo-pod left %s out of git, because it has over %d MB.\n", f, project.MaxFile>>20)
	}
	if s.Why != "" && s.Why != "this folder has no git" {
		fmt.Fprintf(a.Err, "! kingo-pod did not commit your files, because %s.\n", s.Why)
	}
}

func (a *App) projectsNew(want, keyName string) error {
	if strings.HasPrefix(want, "-") {
		return usageError{fmt.Sprintf("%s is not a folder. Name a folder, for example ~/projects/practice", want)}
	}
	res, err := a.newFolder(a.full(want), want)
	if err != nil {
		return err
	}
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	if p, moved := l.Find(res.Dir, a.Places.Home); p != nil {
		if moved {
			if err := a.saveProjects(l); err != nil {
				return err
			}
		}
		fmt.Fprintf(a.Out, "✓ %s is a kingo-pod project already (%s).\n", p.Name, a.short(p.Dir))
		return nil
	}
	if _, err := a.makeProject(l, projectToMake{dir: res.Dir, key: keyName}); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "  Open it with: kpc %s\n", quoteArg(a.short(res.Dir)))
	return nil
}

// makeDirs makes a folder and the ones above it that are missing, and
// returns those it made, top first.
func makeDirs(dir string) ([]string, error) {
	var missing []string
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil || !errors.Is(err, fs.ErrNotExist) || d == filepath.Dir(d) {
			break
		}
		missing = append([]string{d}, missing...)
	}
	for _, d := range missing {
		if err := os.Mkdir(d, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	return missing, nil
}

// newFolder makes the folder full, if it is missing, and checks it for a
// project (folder.Check). What it made for a folder that does not do, it
// removes again. shown is the folder as the student named it.
func (a *App) newFolder(full, shown string) (folder.Result, error) {
	made, err := makeDirs(full)
	if err != nil {
		return folder.Result{}, fmt.Errorf("kingo-pod could not make the folder %s: %w", shown, err)
	}
	res, err := folder.Check(full, a.folderEnv(a.cwd()))
	if err != nil {
		for i := len(made) - 1; i >= 0; i-- {
			os.Remove(made[i]) // only what kingo made, and only when empty
		}
		return res, err
	}
	if res.Warning != "" {
		fmt.Fprintln(a.Err, "! "+res.Warning)
	}
	return res, nil
}

// findProject is the project a student names by its folder, also when the
// folder is gone.
func (a *App) findProject(l *project.List, want string) *project.Project {
	full := a.full(want)
	for i := range l.Projects {
		if l.Projects[i].Dir == full {
			return &l.Projects[i]
		}
	}
	if real, err := filepath.EvalSymlinks(full); err == nil {
		if p, _ := l.Find(real, a.Places.Home); p != nil {
			return p
		}
	}
	return nil
}

func (a *App) projectsRemove(want string, yes bool) error {
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	p := a.findProject(l, want)
	if p == nil {
		return fmt.Errorf("%s is not a kingo-pod project. See yours: kp projects", want)
	}
	moments := a.ownMoments(p)
	if !yes {
		if !a.interactive() {
			return fmt.Errorf("kingo-pod asks before it removes a project. To remove %s without the question, run: kp projects remove %s --yes", p.Name, quoteArg(a.short(p.Dir)))
		}
		gone := "the agents' settings for it"
		if moments {
			gone += " and the moments kp undo saved of it"
		}
		sure, err := a.confirmWith(fmt.Sprintf("Remove %s from kingo-pod?", p.Name),
			fmt.Sprintf("The folder %s stays, with your files and git. kingo-pod forgets the project and deletes %s.", a.short(p.Dir), gone))
		if err != nil {
			return err
		}
		if !sure {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	name, dir, crs := p.Name, p.Dir, p.Course
	if err := a.forget(l, p.ID); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod forgot %s. The folder %s stays as it is.\n", name, a.short(dir))
	if moments {
		fmt.Fprintln(a.Out, "  kingo-pod deleted the moments kp undo saved of it.")
	}
	return a.removeCourse(crs, l, yes)
}

// ownMoments reports whether p has moments that kp undo saved and that go
// with it: those of its own folder, from while it had no course, also when
// it has one now (a course's stay with the course).
func (a *App) ownMoments(p *project.Project) bool {
	dir, err := a.ownBackups(p.ID)
	return err == nil && backup.Has(dir)
}

// removeCourse asks, after the course's project went, whether the course
// goes too (plan of step 3, "Remove …"): its key, its password and its
// copies; a preview's copy goes without a question. A course another
// project still has stays.
func (a *App) removeCourse(name string, l *project.List, yes bool) error {
	if name == "" || l.ByCourse(name) != nil {
		return nil
	}
	if a.installed(name) == nil {
		if course.IsPreview(name) {
			if err := a.forgetCourse(name); err != nil {
				return err
			}
			return a.removeApps(context.Background(), name)
		}
		return nil
	}
	if yes || !a.interactive() {
		fmt.Fprintf(a.Out, "  kingo-pod keeps the course %s. To install it in another folder, run: kp install <its address>\n", name)
		return nil
	}
	sure, err := a.confirmWith(fmt.Sprintf("Remove the course %s too?", name),
		"kingo-pod forgets its address, its teacher's key and its password, and deletes its copies. You can install it again.")
	if err != nil || !sure {
		return err
	}
	if err := a.forgetCourse(name); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod forgot the course %s too.\n", name)
	return a.removeApps(context.Background(), name)
}

// forget takes the project id off the list, and deletes what kingo keeps
// for it outside its folder: the agents' settings, the list of what kingo
// wrote into it from its course, and its backups without a course, which
// nothing could reach again: a folder made a project anew gets a new ID
// (a course's backups stay with the course). The folder stays, with the
// conversations.
func (a *App) forget(l *project.List, id string) error {
	l.Remove(id)
	if err := a.saveProjects(l); err != nil {
		return err
	}
	for _, pattern := range []string{
		filepath.Join(a.Places.Share, "agents", "*", id),
		filepath.Join(a.Places.Cache, "agents", "*", id),
		filepath.Join(a.Places.State, "sandbox", id),
	} {
		dirs, _ := filepath.Glob(pattern)
		for _, d := range dirs {
			os.RemoveAll(d)
		}
	}
	os.Remove(a.Places.Written(id))
	if dir, err := a.ownBackups(id); err == nil { // never with an ID kingo-pod does not make
		if err := backup.Remove(dir); err != nil {
			fmt.Fprintf(a.Err, "! kingo-pod could not delete all the moments kp undo saved of this project, in %s: %v\n", a.short(dir), err)
		}
	}
	if a.last() == id {
		os.Remove(a.lastFile())
	}
	a.Log.Info("removed project", "id", id)
	return nil
}

// writeProjects prints the list.
func (a *App) writeProjects(w io.Writer, l *project.List, f *keys.File) {
	if len(l.Projects) == 0 {
		fmt.Fprintln(w, "You have no projects yet. Make one: kp projects new ~/projects/practice")
		return
	}
	fmt.Fprintln(w, "Your projects")
	width := nameWidth(l)
	for _, p := range l.Projects {
		fmt.Fprintf(w, "  %-*s %s\n", width, p.Name, a.projectLine(p, f))
	}
}

// nameWidth is the width of the column of project names: 16, or the
// longest name, such as "abp-fmba-2027-preview".
func nameWidth(l *project.List) int {
	width := 16
	for _, p := range l.Projects {
		width = max(width, utf8.RuneCountInString(p.Name))
	}
	return width
}

func (a *App) projectLine(p project.Project, f *keys.File) string {
	parts := []string{a.short(p.Dir)}
	if !isDir(p.Dir) {
		return parts[0] + " · the folder is gone"
	}
	parts = append(parts, projectKeysLine(p, f))
	if p.Browser {
		parts = append(parts, "browser")
	}
	if p.ID == a.last() {
		parts = append(parts, "used last")
	}
	return strings.Join(parts, " · ")
}

func (a *App) projectsMenu(ctx context.Context) error {
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	f, _, err := a.loadKeys()
	if err != nil {
		return err
	}
	if !a.interactive() {
		a.writeProjects(a.Out, l, f)
		return nil
	}
	var list []choice
	width := nameWidth(l)
	for _, p := range l.Projects {
		list = append(list, choice{fmt.Sprintf("%-*s %s", width, p.Name, a.projectLine(p, f)), p.ID})
	}
	list = append(list, choice{"+ New project", "+"})
	picked, err := a.choose("Your projects  (↑ ↓ Enter, Esc to leave)", list)
	if err != nil {
		return err
	}
	if picked == "+" {
		dir, err := a.askText("The folder for the new project", "~/projects/practice", nil)
		if err != nil {
			return err
		}
		if dir == "" {
			dir = "~/projects/practice"
		}
		return a.projectsNew(dir, "")
	}
	p := l.ByID(picked)
	browser := choice{"Give its agents a browser", "browser"}
	if p.Browser {
		browser.label = "Take the browser from its agents"
	}
	what, err := a.choose(fmt.Sprintf("What do you want to do with %s?", p.Name), []choice{
		{"Open with Claude Code", "kpc"},
		{"Open with OpenCode", "kpo"},
		{"Show the folder", "show"},
		{"Pack into one file", "pack"},
		{"Load a packed file", "load"},
		{"Choose its keys", "keys"},
		{"Give its agents more folders", "folders"},
		browser,
		{"Remove …", "remove"},
	})
	if err != nil {
		return err
	}
	switch what {
	case "kpc":
		return a.startAgent(ctx, "claude", false, false, []string{p.Dir})
	case "kpo":
		return a.startAgent(ctx, "opencode", false, false, []string{p.Dir})
	case "show":
		fmt.Fprintln(a.Out, p.Dir)
		if err := a.Open(p.Dir); err != nil {
			fmt.Fprintf(a.Err, "! kingo-pod could not open the folder: %v\n", err)
		}
		return nil
	case "pack":
		return a.packProject(ctx, p.Dir)
	case "load":
		file, err := a.pickPacked(p)
		if err != nil || file == "" {
			return err
		}
		return a.loadPacked(ctx, file, p.Dir)
	case "keys":
		return a.projectKeys(l, p, f)
	case "folders":
		return a.projectFolders(l, p)
	case "browser":
		return a.setBrowser(l, p, !p.Browser)
	default:
		return a.projectsRemove(p.Dir, false)
	}
}
