package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/rightclick"
	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// The setup (Skizze, Runde 3, answer 5): the installer runs it once, and
// `kingo setup` asks the same again; `kingo uninstall` takes it all out.
func (a *App) setupCmds() []*cobra.Command {
	var yes bool
	var courseSrc, touch string
	setup := &cobra.Command{
		Use:   "setup [--yes] [--course <address>] [--touch-id on|off]",
		Short: "set up kingo-pod: shortcuts, right-click, your course",
		Long: "Sets up kingo-pod on this laptop: shortcuts, right-click, your course. In a\n" +
			"terminal it asks first; --yes keeps the choices as they are.\n" +
			"--touch-id on or off alone turns Touch ID on or off and changes nothing else.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			touch, err := touchIDValue(touch)
			if err != nil {
				return err
			}
			return a.setup(c.Context(), yes, courseSrc, touch)
		},
	}
	setup.Flags().BoolVar(&yes, "yes", false, "no questions: keep the choices as they are")
	setup.Flags().StringVar(&courseSrc, "course", "", "install the course at this address (from the installer)")
	setup.Flags().StringVar(&touch, "touch-id", "", "on a Mac, Touch ID guards your keys: `on` or off")

	var sure, all bool
	uninstall := &cobra.Command{
		Use:   "uninstall [--yes] [--keys-and-data]",
		Short: "take kingo-pod off this laptop; your projects stay",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.uninstall(sure, all) },
	}
	uninstall.Flags().BoolVar(&sure, "yes", false, "uninstall without asking")
	uninstall.Flags().BoolVar(&all, "keys-and-data", false, "delete your keys and kingo-pod's data too")

	rightClick := &cobra.Command{
		Use:    "right-click <shortcut> <folder>…",
		Short:  "open Terminal with a shortcut in a folder (the Finder's right-click runs this)",
		Hidden: true,
		Args:   cobra.MinimumNArgs(2),
		RunE:   func(_ *cobra.Command, args []string) error { return a.rightClick(args[0], args[1:]) },
	}
	return []*cobra.Command{setup, uninstall, rightClick}
}

// dataGoes says what kp uninstall --keys-and-data deletes.
const dataGoes = "This deletes your keys and the models chosen for them, the agents' logins and settings, the list of your projects, " +
	"the moments kp undo saved of your projects without a course, and kingo-pod's settings. A new kingo-pod starts from scratch then."

// setup runs kp setup; touch is "on" or "off" for Touch ID on the keys
// (--touch-id), or "" to keep it. --touch-id alone changes only Touch ID:
// no questions, nothing else written (part 7n).
func (a *App) setup(ctx context.Context, yes bool, courseSrc, touch string) error {
	if a.Root() {
		// with sudo, the files in the home folder would belong to root, and
		// kingo would fail for the student later
		return errors.New("kp setup runs as you, not as root. Run it without sudo")
	}
	if touch != "" && !yes && courseSrc == "" {
		return a.touchID(ctx, touch)
	}
	s, err := settings.Load(a.Places.SettingsFile())
	if err != nil {
		return err
	}
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	f, checks, err := a.loadKeys()
	if err != nil {
		return err
	}
	ask := a.interactive() && !yes
	where := ""
	if len(l.Projects) == 0 && courseSrc == "" {
		where = "~/projects/practice" // the installer's suggestion (plan, gap 5)
	}
	hasKey := slices.ContainsFunc(f.Keys, func(k keys.Key) bool { return k.Kind == "openrouter" })
	key := ""
	if ask {
		fmt.Fprintln(a.Out, "kp setup asks what kingo-pod should set up on this laptop. Press Enter to take what is shown.")
		if courseSrc == "" {
			// Plan of step 3, "Installieren": without an address, setup asks.
			v, err := a.askText("Paste the address of your course, which your teacher gave you. Press Enter if you have no course.", "", nil)
			if err != nil {
				return err
			}
			if courseSrc = strings.TrimSpace(v); courseSrc != "" {
				where = ""
			}
		} else {
			fmt.Fprintf(a.Out, "kingo-pod will install the course from %s.\n", courseSrc)
		}
		if where != "" {
			v, err := a.askText("Where should your project be?", where, nil)
			if err != nil {
				return err
			}
			if v != "" {
				where = v
			}
		}
		if a.GOOS == "darwin" {
			var list []choice
			for _, e := range rightclick.Entries {
				list = append(list, choice{e.Title, e.Name})
			}
			if s.RightClick, err = a.chooseSome("Which entries do you want in the Finder? You find them when you right-click on a folder, under Quick Actions.  (Space ticks, Enter saves)", list, s.RightClick); err != nil {
				return err
			}
		}
		also := []choice{
			{"Tab completes kingo-pod's commands and folders", "tab"},
			{"kingo-pod keeps your files in git: a commit before and after each session", "commits"},
			{"After a session, the sandbox lists what it blocked", "nono-list"},
		}
		if a.enclaveHere() && touch == "" {
			also = append(also, choice{"Touch ID guards your keys: kingo-pod asks for your finger at each start of an agent", "touch-id"})
		}
		var on []string
		for v, b := range map[string]bool{"tab": s.TabCompletion, "commits": s.Commits, "nono-list": s.NonoList, "touch-id": f.Seal != nil} {
			if b {
				on = append(on, v)
			}
		}
		picked, err := a.chooseSome("What else should kingo-pod do?  (Space ticks, Enter saves)", also, on)
		if err != nil {
			return err
		}
		s.TabCompletion, s.Commits, s.NonoList = slices.Contains(picked, "tab"), slices.Contains(picked, "commits"), slices.Contains(picked, "nono-list")
		if on := slices.Contains(picked, "touch-id"); a.enclaveHere() && touch == "" && on != (f.Seal != nil) {
			touch = map[bool]string{true: "on", false: "off"}[on]
		}
		if !hasKey && courseSrc == "" { // a course asks for the keys it needs
			if key, err = a.askSecret("Paste your course key from OpenRouter. The key stays hidden on the screen. Press Enter to skip this."); err != nil {
				return err
			}
		}
	}

	if err := settings.Save(a.Places.SettingsFile(), s); err != nil {
		return err
	}
	if touch != "" {
		if err := a.touchID(ctx, touch); err != nil {
			fmt.Fprintf(a.Err, "! %v\n", err)
		}
		if f, checks, err = a.loadKeys(); err != nil {
			return err
		}
	}
	// both agents and the browser now, so that the first kc starts at once
	// (Gesamtbild, 1; the browser: Frank, 30 Nov, "In setup")
	for _, name := range versions.Names {
		if _, err := a.program(ctx, name); err != nil {
			fmt.Fprintf(a.Err, "! kingo-pod could not get %s now: %v. It tries again when you start kpc.\n", versions.Label(name), err)
		}
	}
	a.offerPackages(ctx, ask)
	if key != "" {
		k := keys.Key{Name: courseKeyName, Kind: "openrouter", Value: strings.TrimSpace(key), Added: a.Now()}
		if err := a.saveKey(ctx, f, checks, k, false); err != nil {
			fmt.Fprintf(a.Err, "! %v. Add it later: %s\n", err, addCourseKey)
		} else {
			hasKey = true
		}
	}
	if courseSrc != "" {
		if _, err := a.installCourse(ctx, courseSrc, false); err != nil {
			fmt.Fprintf(a.Err, "! %v\n  Install the course later: kp install %s\n", err, quoteArg(courseSrc))
		}
		if f, _, err := a.loadKeys(); err == nil {
			hasKey = slices.ContainsFunc(f.Keys, func(k keys.Key) bool { return slices.Contains(keys.ForAgents, k.Kind) })
		}
	}
	if where != "" {
		if err := a.projectsNew(where, ""); err != nil {
			fmt.Fprintf(a.Err, "! %v. Make it later: kp projects new ~/projects/practice\n", err)
		}
	}
	a.writeShortcuts(ctx, s, ask)
	if a.GOOS == "darwin" {
		a.writeRightClick(s.RightClick)
	}

	fmt.Fprintln(a.Out, "\n✓ kingo-pod is set up. To change the setup later, run: kp setup")
	if !hasKey {
		fmt.Fprintln(a.Out, "  Next, add your course key: "+addCourseKey)
	}
	fmt.Fprintln(a.Out, "  Then open a new terminal and type: kpc")
	return nil
}

// writeShortcuts writes kingo's block into the file a new terminal reads.
// A name that means something already is written only when the student
// says yes; one in kingo's block now, they said yes to before (kingo 1.4).
func (a *App) writeShortcuts(ctx context.Context, s settings.Settings, ask bool) {
	sh := a.Getenv("SHELL")
	rc, kind, err := shell.RC(sh, a.Places.Home, a.Getenv("ZDOTDIR"), a.GOOS)
	if err != nil {
		fmt.Fprintf(a.Err, "! %v. Without the shortcuts, type the full command: %s kpc\n", err, a.short(a.Places.Program()))
		return
	}
	have, err := shell.Have(rc)
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod cannot read its lines in %s: %v. kingo-pod changed nothing there. Take out its lines by hand, from %q to %q, then run kp setup again.\n", a.short(rc), err, shell.Start, shell.End)
		return
	}
	if data, err := os.ReadFile(rc); err == nil && strings.Contains(string(data), shell.Old) {
		fmt.Fprintf(a.Out, "%s has the shortcuts of kingo 1 too. kingo-pod leaves them alone. Its own shortcuts begin with kp.\n", a.short(rc))
	}
	p := shell.Probe{Shell: sh, Kind: kind, Home: a.Places.Home, Env: a.Environ(), GOOS: a.GOOS, RC: rc, Own: a.Places.Program()}
	taken, late := p.Taken(ctx, shell.Names)
	if late {
		fmt.Fprintln(a.Err, "! Your shell did not answer within 10 seconds, so kingo-pod checked only the programs on your PATH.")
	}
	var keep []string
	for _, n := range shell.Names {
		what, isTaken := taken[n]
		if !isTaken || slices.Contains(have, n) {
			keep = append(keep, n)
			continue
		}
		if !ask {
			fmt.Fprintf(a.Err, "! %s already means something in your terminal (%s), so kingo-pod left it out. To take kingo-pod's %s in its place, run kp setup in a terminal.\n", n, what, n)
			continue
		}
		yes, err := a.confirmWith(fmt.Sprintf("%s already means something in your terminal. Take kingo-pod's %s in its place?", n, n), what)
		if err == nil && yes {
			keep = append(keep, n)
		} else {
			fmt.Fprintf(a.Out, "kingo-pod keeps your own %s and does not add its %s.\n", n, n)
		}
	}
	res, err := a.writeBlock(rc, kind, keep, s)
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not write %s: %v\n", a.short(rc), err)
		return
	}
	var short []string
	for _, n := range keep {
		if n != "kp" {
			short = append(short, n)
		}
	}
	if !res.Changed {
		fmt.Fprintf(a.Out, "✓ %s has kingo-pod's lines already.\n", a.short(rc))
		return
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod wrote its shortcuts for your terminal into %s: %s\n", a.short(rc), strings.Join(short, " "))
	if res.Backup != "" {
		fmt.Fprintf(a.Out, "  kingo-pod kept a copy of the file as it was before: %s\n", a.short(res.Backup))
	}
	if res.From != "" {
		fmt.Fprintf(a.Out, "  kingo-pod made this file. It reads ~/%s first, as bash did before.\n", res.From)
	}
}

// writeBlock writes kingo's block with these names, as this kingo writes
// it, and notes the file for kingo uninstall.
func (a *App) writeBlock(rc, kind string, names []string, s settings.Settings) (shell.Result, error) {
	res, err := shell.Write(rc, shell.Body(kind, a.Places.Program(), names, s.TabCompletion), a.Now())
	if err == nil {
		a.rememberRC(rc)
	}
	return res, err
}

// rcFilesFile lists the files kingo wrote its block into, for uninstall: a
// $ZDOTDIR of then may not be set now.
func (a *App) rcFilesFile() string { return filepath.Join(a.Places.State, "shell-files") }

func (a *App) rememberRC(rc string) {
	noted := a.notedRCs()
	if slices.Contains(noted, rc) {
		return
	}
	if os.MkdirAll(a.Places.State, 0o700) == nil {
		os.WriteFile(a.rcFilesFile(), []byte(strings.Join(append(noted, rc), "\n")+"\n"), 0o600)
	}
}

func (a *App) notedRCs() []string {
	data, _ := os.ReadFile(a.rcFilesFile())
	var out []string
	for _, f := range strings.Split(string(data), "\n") {
		if filepath.IsAbs(f) {
			out = append(out, f)
		}
	}
	return out
}

// rcFiles are the files kingo may have written into: the usual ones, and
// those it noted.
func (a *App) rcFiles() []string {
	files := shell.Files(a.Places.Home, a.Getenv("ZDOTDIR"))
	for _, f := range a.notedRCs() {
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	return files
}

// pbs reads the Quick Actions again, so that the Finder shows a change at once.
const pbs = "/System/Library/CoreServices/pbs"

func (a *App) writeRightClick(want []string) {
	if _, err := a.syncRightClick(want); err != nil {
		fmt.Fprintf(a.Err, "! %v\n", err)
		return
	}
	if len(want) == 0 {
		fmt.Fprintln(a.Out, "✓ You have no right-click entries now.")
		return
	}
	var titles []string
	for _, n := range want {
		titles = append(titles, rightclick.Title(n))
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod made these right-click entries: %s\n  You find them when you right-click on a folder in the Finder, under Quick Actions.\n", strings.Join(titles, "; "))
}

// syncRightClick makes the right-click entries those in want, as this kingo
// writes them, and tells the Finder when something changed.
func (a *App) syncRightClick(want []string) (changed bool, err error) {
	made, removed, err := rightclick.Write(a.Places.Home, a.Places.Program(), want)
	if err != nil || len(made)+len(removed) == 0 {
		return false, err
	}
	a.Command(pbs, "-update")
	return true, nil
}

// rightClick opens Terminal with the shortcut in each folder: a .command
// file, which Terminal runs without the permission to be controlled.
func (a *App) rightClick(name string, folders []string) error {
	if rightclick.Title(name) == "" {
		return usageError{fmt.Sprintf("kingo-pod has no right-click entry %q", name)}
	}
	if a.GOOS != "darwin" {
		return errors.New("the right-click entries are for a Mac")
	}
	dir := filepath.Join(a.Places.Cache, "right-click")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// a file Terminal never ran
	if old, err := os.ReadDir(dir); err == nil {
		for _, e := range old {
			if fi, err := e.Info(); err == nil && a.Now().Sub(fi.ModTime()) > 24*time.Hour {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	for _, folder := range folders {
		f, err := os.CreateTemp(dir, name+"-*.command")
		if err != nil {
			return err
		}
		text := rightclick.Command(name, folder, a.Places.Program())
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Chmod(f.Name(), 0o700)
		}
		if err != nil {
			os.Remove(f.Name())
			return err
		}
		if a.DryRun() {
			fmt.Fprintf(a.Out, "dry run: kingo-pod would open Terminal with %s:\n%s", f.Name(), text)
			continue
		}
		if err := a.Command("open", "-a", "Terminal", f.Name()); err != nil {
			os.Remove(f.Name())
			return fmt.Errorf("Terminal did not open: %w", err)
		}
	}
	return nil
}

// uninstall takes kingo off the laptop (Skizze, Runde 4: "genau"): the
// projects always stay; the keys and kingo's data only after a yes.
func (a *App) uninstall(yes, all bool) error {
	l, err := a.loadProjects()
	if err != nil {
		l = nil // a broken list must not keep kingo on the laptop
	}
	if !yes {
		if !a.interactive() {
			return errors.New("kp uninstall asks before it takes kingo-pod off this laptop. With --keys-and-data, it deletes your keys and kingo-pod's data too. To uninstall without the question, run: kp uninstall --yes")
		}
		ok, err := a.confirmWith("Take kingo-pod off this laptop?",
			"kingo-pod takes out itself, nono, Claude Code and OpenCode as kingo-pod got them, its lines for your terminal and its right-click entries. Your projects stay.")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
		if !all {
			if all, err = a.confirmWith("Delete your keys and kingo-pod's data too?", dataGoes); err != nil {
				return err
			}
		}
	}
	a.uninstallApps(context.Background(), all)
	for _, rc := range a.rcFiles() {
		res, err := shell.Write(rc, "", a.Now())
		switch {
		case err != nil:
			fmt.Fprintf(a.Err, "! kingo-pod could not take its lines out of %s: %v. Take them out by hand, from %q to %q.\n", a.short(rc), err, shell.Start, shell.End)
		case res.Changed:
			fmt.Fprintf(a.Out, "✓ kingo-pod took its lines out of %s.\n  It kept a copy of the file as it was before: %s\n", a.short(rc), a.short(res.Backup))
		}
	}
	if a.GOOS == "darwin" {
		if _, removed, err := rightclick.Write(a.Places.Home, "", nil); err != nil {
			fmt.Fprintf(a.Err, "! %v\n", err)
		} else if len(removed) > 0 {
			a.Command(pbs, "-update")
			fmt.Fprintln(a.Out, "✓ kingo-pod took out its right-click entries.")
		}
	}
	// kingo 1.x keeps its keys in ~/.config/kingo and its nono and browser
	// in ~/.local/share/kingo: there kingo 2 deletes only its own files,
	// and the folder only when nothing else is left in it.
	gone := []string{a.Places.Programs(), a.Places.Cache, filepath.Join(a.Places.State, "sandbox")}
	if all {
		// the courses too (their passwords), but never a teacher's signing
		// keys in course-keys/: without them, no new version of a course
		// reaches its students (plan of step 3, "uninstall")
		aside, _ := filepath.Glob(a.Places.KeysFile() + ".locked-*") // keys set aside (Touch ID)
		gone = append(gone, aside...)
		gone = append(gone, a.Places.KeysFile(), a.Places.ModelsFile(), a.Places.SettingsFile(),
			a.Places.ProjectsFile(), filepath.Join(a.Places.Share, "agents"), a.Places.State,
			a.Places.CoursesFile(), a.Places.Courses(), a.Places.WrittenLists(),
			// the backups of projects without a course: without projects.toml
			// nothing reaches them again (part 7o). A course's backups stay
			// for the course, as the apps' data does.
			a.Places.BackupsOfProjects())
	}
	for _, path := range gone {
		if err := os.RemoveAll(path); err != nil {
			fmt.Fprintf(a.Err, "! kingo-pod could not delete %s: %v\n", a.short(path), err)
		}
	}
	if all {
		os.Remove(a.Places.AppsSecretsDir()) // only when empty
		os.Remove(a.Places.Config)           // only when empty
		os.Remove(a.Places.Backups(""))
		os.Remove(a.Places.Share)
	}
	if fi, err := os.Lstat(a.Places.Program()); err == nil && !fi.IsDir() {
		if err := os.Remove(a.Places.Program()); err != nil {
			fmt.Fprintf(a.Err, "! kingo-pod could not delete %s: %v\n", a.short(a.Places.Program()), err)
		}
	}

	fmt.Fprintln(a.Out, "✓ kingo-pod is off this laptop.")
	if l != nil && len(l.Projects) > 0 {
		var dirs []string
		for _, p := range l.Projects {
			dirs = append(dirs, a.short(p.Dir))
		}
		fmt.Fprintf(a.Out, "  Your projects stay: %s\n", strings.Join(dirs, ", "))
	}
	if !all {
		fmt.Fprintf(a.Out, "  Your keys and kingo-pod's data stay in %s and %s. A new kingo-pod finds them there.\n", a.short(a.Places.Config), a.short(a.Places.Share))
	}
	if signing := a.Places.CourseKeys(); isDir(signing) {
		fmt.Fprintf(a.Out, "  Your signing keys for courses stay in %s. Keep them, because without them no new version of a course reaches your students.\n", a.short(signing))
	}
	fmt.Fprintln(a.Out, "  This terminal keeps the shortcuts until you close it.")
	return nil
}
