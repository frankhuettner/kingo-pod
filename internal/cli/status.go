package cli

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/folder"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/machine"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/rightclick"
	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/ui"
	"github.com/frankhuettner/kingo-pod/v2/internal/update"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// kingo status is the info page (Skizze, Runden 30–32): first the verdict
// and what needs the student, each with its command; then a line per
// question a student has, in their words; the technology only with --all,
// to send to the teacher. kingo doctor checks more, and slower.

// sign is a traffic light that reads without colour too (Runde 31).
type sign int

const (
	good sign = iota
	warn      // needs the student
	bad       // does not work until the student acts
)

func (s sign) String() string { return [...]string{"✓", "!", "✗"}[s] }

// finding is one thing kingo found, in the student's words. For warn and
// bad, the text ends with what to do.
type finding struct {
	sign sign
	text string
}

// The free room below which kingo warns, and below which it says kc may
// fail. *(Vorschlag: the agents and their caches take about 1 GB.)*
const (
	roomLow  = 5e9
	roomFull = 1e9
)

func (a *App) statusCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:         "status",
		Short:       "is everything ready? what kpc opens, your key, your laptop",
		Annotations: map[string]string{levelKey: Student},
		Args:        cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			lk := a.look(c.Context(), 2*time.Second, true)
			lk.wait()
			if all {
				a.writeAll(a.Out, lk)
			} else {
				a.writeStatus(a.Out, lk)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "add the technical details for your teacher (no keys)")
	return cmd
}

// newer is what kingo knows about a newer kingo.
type newer int

const (
	ownBuild newer = iota // dev: kingo update leaves it as it is
	unknown               // no answer from GitHub
	newest
	newerOut
)

// looked is what kingo status found.
type looked struct {
	projects *project.List
	keys     *keys.File
	checks   keys.Checks
	models   *models // the model of each key
	settings settings.Settings
	setUp    bool // kingo setup ran (it writes the settings)

	// a file kingo cannot read: said first, and what depends on it is not
	broken                                     []finding
	projectsBroken, keysBroken, settingsBroken bool

	p       *project.Project // what kc opens without a folder
	why     reason           // and why
	openErr error            // kc would refuse p's folder
	askHere string           // else: the folder kc asks to make a project
	hereErr error            // else: why kc opens nothing here

	key       *keys.Key // the key kc takes without asking
	keyChoice bool      // several keys: kc asks

	newer      newer
	newest     update.Release
	newestErr  error
	serverTime time.Time // GitHub's clock when it answered
	answered   time.Time // the laptop's then

	laptop    machine.Info
	kingoSize int64 // -1: not counted in time

	rc       string
	rcErr    error    // a shell kingo does not know
	hasBlock bool     // kingo's block is in rc
	names    []string // and the names in it
	blockErr error    // kingo's block cannot be read
	kingo1   bool     // kingo 1's shortcuts are in the file too
	entries  []string // right-click bundles
	login    bool     // a Claude login for kcl

	apps *appsLook // the apps of p's course; nil for none

	wait func() // until the answer from GitHub (and the size) is in
}

// look gathers what is on this laptop. The question for a newer kingo goes
// out to the internet, and with sizes the size of kingo's files is
// counted, each for at most wait; both run on while look returns:
// lk.wait(). A file kingo cannot read is a finding, not an end: status and
// doctor are what a student runs then.
func (a *App) look(ctx context.Context, wait time.Duration, sizes bool) *looked {
	lk := &looked{}
	var wg sync.WaitGroup
	lk.wait = wg.Wait
	wg.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		var s update.Script
		s, lk.serverTime, lk.newestErr = update.Newest(ctx, a.HTTP, a.updateSource())
		lk.newest = s.For(version.Version, false) // what kingo update gets
		lk.answered = time.Now()
		lk.newer = newerState(lk)
	})
	if sizes {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, wait)
			defer cancel()
			for _, d := range []string{a.Places.Programs(), filepath.Join(a.Places.Share, "agents"), filepath.Join(a.Places.Cache, "agents")} {
				n, done := dirSize(ctx, d)
				if !done {
					lk.kingoSize = -1
					return
				}
				lk.kingoSize += n
			}
		})
	}
	broken := func(what, path string, err error, fix string) {
		lk.broken = append(lk.broken, finding{bad, fmt.Sprintf("kingo-pod cannot read %s (%s): %v. %s", what, a.short(path), err, fix)})
	}
	var err error
	if lk.projects, err = a.loadProjects(); err != nil {
		lk.projects, lk.projectsBroken = &project.List{}, true
		broken("the list of your projects", a.Places.ProjectsFile(), err, "Correct the file, or move it away. Your folders stay. Run kp projects new <folder> to add each of them again")
	}
	if lk.keys, lk.checks, err = a.loadKeys(); err != nil {
		lk.keys, lk.checks, lk.keysBroken = &keys.File{}, keys.Checks{}, true
		broken("your keys", a.Places.KeysFile(), err, "Correct the file, or move it away and add your key again: "+addCourseKey)
	}
	if lk.models, err = a.loadModels(lk.projects, nil); err != nil {
		lk.broken = append(lk.broken, finding{bad, err.Error()})
	}
	if lk.settings, err = settings.Load(a.Places.SettingsFile()); err != nil {
		lk.settings, lk.settingsBroken = settings.Defaults(), true
		broken("your settings", a.Places.SettingsFile(), err, "Correct the file, or move it away and run: kp setup")
	}
	_, err = os.Stat(a.Places.SettingsFile())
	lk.setUp = err == nil
	cwd := a.cwd()
	env := a.folderEnv(cwd)
	if lk.p, lk.why = a.pick(lk.projects, cwd); lk.p != nil {
		_, lk.openErr = folder.Check(lk.p.Dir, env) // as kc does before it opens it
	} else if res, err := folder.Check(cwd, env); err != nil {
		lk.hereErr = err
	} else {
		lk.askHere = a.short(res.Dir)
	}
	lk.key, lk.keyChoice = agentKey(lk.keys, lk.p, "claude")
	wg.Go(func() { lk.apps = a.lookAtApps(ctx, lk.p, wait) })
	lk.laptop = a.Laptop(ctx)
	lk.rc, _, lk.rcErr = shell.RC(a.Getenv("SHELL"), a.Places.Home, a.Getenv("ZDOTDIR"), a.GOOS)
	if lk.rcErr == nil {
		lk.names, lk.hasBlock, lk.blockErr = shell.Block(lk.rc)
		if data, err := os.ReadFile(lk.rc); err == nil {
			lk.kingo1 = strings.Contains(string(data), shell.Old)
		}
	}
	if a.GOOS == "darwin" {
		lk.entries, _ = rightclick.Mine(a.Places.Home)
	}
	lk.login = a.claudeLogin()
	return lk
}

func newerState(lk *looked) newer {
	v := version.Version
	switch {
	case !version.Valid(v):
		return ownBuild
	case lk.newestErr != nil:
		return unknown
	}
	if c, _ := version.Compare(lk.newest.Version, v); c > 0 { // Parse let only versions through
		return newerOut
	}
	return newest
}

// problems are what needs the student, worst first.
func (a *App) problems(lk *looked) []finding {
	out := slices.Clone(lk.broken)
	add := func(f finding) {
		if f.sign != good {
			out = append(out, f)
		}
	}
	switch {
	case lk.openErr != nil:
		add(finding{bad, fmt.Sprintf("kpc cannot open %s: %v", lk.p.Name, lk.openErr)})
	case lk.p == nil && len(lk.projects.Projects) == 0 && lk.askHere == "" && !lk.projectsBroken:
		add(finding{bad, "You have no project yet. Make one: kp projects new ~/projects/practice"})
	}
	add(a.keyFinding(lk))
	add(a.courseFinding(lk.p))
	add(a.appsFinding(lk.apps, lk.laptop.MemTotal))
	add(a.roomFinding(lk.laptop))
	switch {
	case lk.settingsBroken:
	case !lk.setUp:
		add(finding{warn, "kingo-pod is not set up yet, so kpc is not in your terminal. Set it up: kp setup"})
	default:
		add(a.terminalFinding(lk))
		add(a.rightClickFinding(lk))
	}
	add(a.kingoFinding(lk))
	// bad before warn, else in this order
	slices.SortStableFunc(out, func(x, y finding) int { return cmp.Compare(y.sign, x.sign) })
	return out
}

// keyFinding is what the last check said about the key kc takes.
func (a *App) keyFinding(lk *looked) finding {
	switch {
	case lk.keysBroken:
		return finding{} // said already
	case lk.keyChoice:
		return finding{good, "kpc asks which of your keys to use"}
	case lk.key == nil:
		return finding{bad, "You " + noKeyYet}
	}
	k := lk.key
	c, ok := lk.checks[k.ID()]
	switch {
	case !ok:
		return finding{good, fmt.Sprintf("kingo-pod has not checked your key %q yet", k.Name)}
	case c.Rejected:
		return finding{bad, rejected(*k)}
	case !c.Credit.Known:
		return finding{good, fmt.Sprintf("Your key %q works. %s accepts it", k.Name, keys.KindName(k.Kind))}
	case c.Credit.Low():
		return finding{warn, fmt.Sprintf("Your key %q has only %s. %s", k.Name, c.Credit, refill(c.Credit))}
	}
	return finding{good, fmt.Sprintf("Your key %q works. It has %s", k.Name, c.Credit)}
}

// refill says when a key's money comes back.
func refill(c keys.Credit) string {
	when := map[string]string{"daily": "tomorrow", "weekly": "next week", "monthly": "next month"}[c.Reset]
	if when == "" {
		return "If you need more, ask your teacher."
	}
	return "It fills up again " + when + ". If you need more now, ask your teacher."
}

func (a *App) roomFinding(in machine.Info) finding {
	free := size(in.DiskFree, 1e9)
	switch {
	case in.DiskTotal == 0:
		return finding{good, ""}
	case in.DiskFree < roomFull && a.GOOS == "darwin":
		// macOS frees some room only when it is needed (local Time Machine
		// snapshots, iCloud files); the Finder counts it, statfs does not,
		// so kingo cannot know (Frank, 30 Nov: "ok")
		return finding{warn, fmt.Sprintf("Your Mac is nearly full. It has %s free. The Finder may show more, because macOS frees some room only when it is needed. If the agents fail, delete files that you no longer need%s", free, trash(a.GOOS))}
	case in.DiskFree < roomFull:
		return finding{bad, fmt.Sprintf("Your laptop is nearly full. It has only %s free, so the agents may fail. Delete files that you no longer need%s", free, trash(a.GOOS))}
	case in.DiskFree < roomLow:
		return finding{warn, fmt.Sprintf("Your laptop has little room left. It has %s free. Delete files that you no longer need%s", free, trash(a.GOOS))}
	}
	return finding{good, free + " free on the laptop"}
}

func trash(goos string) string {
	if goos == "darwin" {
		return ", then empty the Trash"
	}
	return ""
}

func (a *App) terminalFinding(lk *looked) finding {
	switch {
	case lk.rcErr != nil:
		return finding{good, ""} // a shell kingo does not know: setup said so
	case lk.blockErr != nil:
		return finding{warn, fmt.Sprintf("kingo-pod cannot read its lines in %s: %v. Take them out by hand, from %q to %q, then run: kp setup", a.short(lk.rc), lk.blockErr, shell.Start, shell.End)}
	case !lk.hasBlock:
		return finding{warn, "kpc is not in your terminal yet. Add it: kp setup"}
	case len(lk.names) == 0:
		return finding{good, fmt.Sprintf("kingo-pod's lines are in %s. They have no shortcuts, because you kept your own", a.short(lk.rc))}
	}
	return finding{good, fmt.Sprintf("kingo-pod's lines in %s give you these shortcuts: %s", a.short(lk.rc), strings.Join(lk.names, " "))}
}

func (a *App) rightClickFinding(lk *looked) finding {
	if a.GOOS != "darwin" || !lk.setUp || len(lk.settings.RightClick) == 0 {
		return finding{good, ""} // kingo setup makes them
	}
	for _, e := range rightclick.Entries {
		if slices.Contains(lk.settings.RightClick, e.Name) && !slices.Contains(lk.entries, filepath.Join(rightclick.Dir(a.Places.Home), rightclick.Bundle(e))) {
			return finding{warn, "Some right-click entries are missing. Make them again: kp setup"}
		}
	}
	return finding{good, fmt.Sprintf("%d right-click entries", len(lk.settings.RightClick))}
}

func (a *App) kingoFinding(lk *looked) finding {
	v := version.Version
	switch lk.newer {
	case ownBuild:
		return finding{good, "kingo-pod " + v + ", a build of its own"}
	case unknown:
		return finding{good, "kingo-pod " + v}
	case newerOut:
		return finding{warn, fmt.Sprintf("kingo-pod %s is out, and it is newer than yours. Get it: kp update", lk.newest.Version)}
	}
	return finding{good, "kingo-pod " + v + ", the newest"}
}

// The page.

func (a *App) writeStatus(w io.Writer, lk *looked) {
	probs := a.problems(lk)
	if len(probs) == 0 {
		fmt.Fprintln(w, a.paint(good, "✓ Everything is ready."))
	} else {
		worst := probs[0].sign
		n := "1 thing needs you:"
		if len(probs) > 1 {
			n = fmt.Sprintf("%d things need you:", len(probs))
		}
		fmt.Fprintln(w, a.paint(worst, worst.String()+" "+n))
		for i, p := range probs {
			fmt.Fprintf(w, "  %d. %s %s\n", i+1, a.paint(p.sign, p.sign.String()), p.text)
		}
	}
	fmt.Fprintln(w)
	row := func(name, text string) { fmt.Fprintf(w, "  %-10s %s\n", name, text) }
	if lk.p != nil {
		row("kpc opens", fmt.Sprintf("%s, because %s", lk.p.Name, lk.why))
		row("Folder", a.short(lk.p.Dir))
		for _, r := range a.courseRows(lk.p, false) {
			row(r[0], r[1])
		}
		if lk.apps != nil {
			row("Apps", a.appsText(lk.apps))
		}
		if lk.p.Course != "" {
			if last := a.lastBackup(lk.p.Course); last != "" {
				row("Backup", last+". To go back: kp undo")
			}
		}
		if len(lk.p.Folders) > 0 {
			row("Folders", a.foldersLine(*lk.p))
		}
	} else {
		row("kpc opens", a.opensNothing(lk))
	}
	if len(lk.keys.Keys) > 0 {
		switch k := lk.key; {
		case k != nil && k.Kind == "anthropic":
			row("AI", "Claude's models through Anthropic, paid with your key")
		case k != nil:
			row("AI", lk.models.of(*k, lk.p).String()+", paid with your key")
		default: // kpc asks which key: the model of one of one's own
			row("AI", lk.models.inProject(lk.p).String()+", paid with your key")
		}
		if lk.login {
			row("", "with kpcl: your own Claude account")
		}
		if k := lk.key; k != nil {
			text := "not checked yet; check it: kp keys check"
			if c, ok := lk.checks[k.ID()]; ok {
				text = a.checkSays(*k, c)
			}
			row("Your key", k.Name+": "+text)
		}
	}
	in := lk.laptop
	row("Laptop", strings.Join(nonEmpty(in.Kind, systemName(in, a.WSL), in.Chip), " · "))
	if in.MemTotal > 0 {
		label := "in use"
		if a.WSL {
			label = "in use, of what Windows gives Linux"
		}
		row("Memory", fmt.Sprintf("%s  %s of %s %s", a.bar(in.MemUsed, in.MemTotal), size(in.MemUsed, 1<<30), size(in.MemTotal, 1<<30), label))
	}
	if in.DiskTotal > 0 {
		where := ""
		if in.DiskWindows {
			where = " on Windows' drive C:"
		}
		row("Storage", fmt.Sprintf("%s  %s free of %s%s%s", a.bar(in.DiskTotal-in.DiskFree, in.DiskTotal), size(in.DiskFree, 1e9), size(in.DiskTotal, 1e9), where, a.kingoUses(lk)))
	}
	var others []string
	for _, p := range lk.projects.Projects {
		if lk.p == nil || p.ID != lk.p.ID {
			others = append(others, p.Name)
		}
	}
	if len(others) > 0 {
		if len(others) > 3 {
			others = append(others[:3], "…")
		}
		row("Also", strings.Join(others, ", ")+" · all: kp projects")
	}
	fmt.Fprintln(w)
	line := "kingo-pod " + version.Version
	switch lk.newer {
	case newerOut:
		line += ", a newer one is out: " + lk.newest.Version
	case unknown:
		line += " (kingo-pod could not check for a newer one)"
	case newest:
		line += ", the newest"
	}
	fmt.Fprintln(w, line)
	fmt.Fprintln(w, "Stuck? Run kp status --all and send what it shows to your teacher.")
}

// kingoUses is the room of the agents and their files, and of the apps'
// images.
func (a *App) kingoUses(lk *looked) string {
	s := ""
	if lk.kingoSize >= 1e6 {
		s = " · kingo-pod uses " + size(uint64(lk.kingoSize), 1e9)
	}
	if lk.apps != nil && lk.apps.size >= 1e6 {
		s += " · the apps " + size(lk.apps.size, 1e9)
	}
	return s
}

func (a *App) opensNothing(lk *looked) string {
	switch {
	case lk.askHere != "":
		return "a new project in " + lk.askHere + ", after asking you"
	case len(lk.projects.Projects) == 0:
		return "nothing yet"
	}
	return "nothing in this folder. Start kpc in a project's folder, or pick one: kp projects"
}

// writeAll is the page for the teacher: the technology, without keys and
// without what is in the projects.
func (a *App) writeAll(w io.Writer, lk *looked) {
	now := a.Now()
	fmt.Fprintf(w, "kp status --all · %s · no keys in here\n\n", now.Format("2 Jan 2006 15:04 MST"))
	row := func(name, text string) { fmt.Fprintf(w, "%-12s %s\n", name, text) }
	// rows: one line each, the name on the first; "none" for none
	rows := func(name string, lines []string) {
		if len(lines) == 0 {
			lines = []string{"none"}
		}
		for i, l := range lines {
			if i > 0 {
				name = ""
			}
			row(name, l)
		}
	}
	newest := "newest: " + lk.newest.Version
	if lk.newestErr != nil {
		newest = "newest: unknown (" + lk.newestErr.Error() + ")"
	}
	self, _ := os.Executable()
	row("kingo-pod", strings.Join([]string{version.Version, a.short(self), newest}, " · "))
	in := lk.laptop
	row("System", strings.Join(nonEmpty(versions.Platform(), in.Kind, systemName(in, a.WSL), in.Chip, fmt.Sprintf("%d cores", in.Cores)), " · "))
	row("Memory", fmt.Sprintf("%s of %s in use", size(in.MemUsed, 1<<30), size(in.MemTotal, 1<<30)))
	disk := "the home folder's disk"
	if in.DiskWindows {
		disk = "drive C: of Windows, fuller than Linux's own disk"
	}
	row("Storage", fmt.Sprintf("%s free of %s (%s)%s", size(in.DiskFree, 1e9), size(in.DiskTotal, 1e9), disk, a.kingoUses(lk)))
	sh := a.Getenv("SHELL")
	switch {
	case lk.rcErr != nil:
		row("Shell", sh+" · "+lk.rcErr.Error())
	case lk.blockErr != nil:
		row("Shell", sh+" · "+a.short(lk.rc)+" · "+lk.blockErr.Error())
	default:
		names := "no kingo-pod lines"
		if lk.hasBlock {
			names = "kingo-pod's lines: " + orNone(strings.Join(lk.names, " "))
		}
		if lk.kingo1 {
			names += " · kingo 1's lines too"
		}
		row("Shell", sh+" · "+a.short(lk.rc)+" · "+names)
	}
	var progs []string
	for _, name := range versions.Names {
		it, err := versions.Item(name, versions.Platform())
		if err != nil {
			progs = append(progs, versions.Label(name)+": "+err.Error())
			continue
		}
		state := "there"
		if !it.Have(a.Places.Programs()) {
			state = "not there yet"
		}
		progs = append(progs, fmt.Sprintf("%s %s %s", versions.Label(name), it.Version, state))
	}
	row("Programs", strings.Join(progs, " · "))
	s := lk.settings
	settingsFile := "settings"
	if !lk.setUp {
		settingsFile = "kp setup never ran; the defaults"
	}
	row("Settings", fmt.Sprintf("%s: tab-completion %s · commits %s · nono-list %s · right-click %s", settingsFile,
		onOff(s.TabCompletion), onOff(s.Commits), onOff(s.NonoList), orNone(strings.Join(s.RightClick, " "))))
	if a.GOOS == "darwin" {
		var names []string
		for _, e := range lk.entries {
			names = append(names, filepath.Base(e))
		}
		rows("Right-click", names)
	}
	var projects []string
	for _, p := range lk.projects.Projects {
		projects = append(projects, p.Name+" · "+a.projectLine(p, lk.keys)+" · id "+p.ID)
	}
	rows("Projects", projects)
	if lk.p != nil {
		row("kpc opens", lk.p.Name+", because "+lk.why.String())
		for _, r := range a.courseRows(lk.p, true) {
			row(r[0], r[1])
		}
		rows("Apps", a.appsRows(lk.apps))
	} else if lk.hereErr != nil {
		row("kpc opens", "nothing: "+lk.hereErr.Error())
	} else {
		row("kpc opens", a.opensNothing(lk))
	}
	var keyLines []string
	for _, k := range lk.keys.Keys {
		text := fmt.Sprintf("%s (%s) · added %s", k.Name, k.Kind, when(k.Added, now))
		if c, ok := lk.checks[k.ID()]; ok {
			text += " · checked " + when(c.Checked, now) + ": "
			if c.Rejected {
				text += "rejected"
			} else {
				text += c.Credit.String()
			}
		}
		keyLines = append(keyLines, text)
	}
	rows("Keys", keyLines)
	row("Login", map[bool]string{true: "a Claude login for kpcl · log out: kp login logout", false: "no Claude login"}[lk.login])
	row("Places", strings.Join([]string{a.short(a.Places.Config), a.short(a.Places.Share), a.short(a.Places.State), a.short(a.Places.Cache)}, " · "))
	if t, cmd, msg := lastError(a.Places.LogFile()); cmd != "" {
		row("Last error", when(t, now)+" · "+cmd+" · "+msg)
	}
	if probs := a.problems(lk); len(probs) > 0 {
		fmt.Fprintln(w)
		for _, p := range probs {
			fmt.Fprintf(w, "%s %s\n", p.sign, p.text)
		}
	}
}

// lastError is the last failed command in kingo's log.
func lastError(path string) (time.Time, string, string) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, "", ""
	}
	defer f.Close()
	var t time.Time
	var cmd, msg string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if !strings.Contains(l, " msg=failed ") {
			continue
		}
		v := logFields(l)
		if tt, err := time.Parse(time.RFC3339Nano, v["time"]); err == nil {
			t = tt
		}
		cmd, msg = v["command"], v["error"]
	}
	return t, cmd, msg
}

// logFields reads one line of slog's text format: key=value, a value with
// spaces quoted as Go quotes it.
func logFields(l string) map[string]string {
	out := map[string]string{}
	for l != "" {
		k, rest, ok := strings.Cut(l, "=")
		if !ok {
			break
		}
		v := ""
		if q, err := strconv.QuotedPrefix(rest); err == nil {
			v, _ = strconv.Unquote(q)
			rest = rest[len(q):]
		} else {
			v, rest, _ = strings.Cut(rest, " ")
		}
		out[k] = v
		l = strings.TrimLeft(rest, " ")
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func systemName(in machine.Info, wsl bool) string {
	if wsl && in.System != "" {
		return "Linux in Windows (WSL) · " + in.System
	}
	return in.System
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// size says a size in GB, as the Mac says it: memory in units of 2^30,
// storage in units of 10^9; under 1 GB in MB.
func size(n uint64, unit float64) string {
	v := float64(n) / unit
	switch {
	case v < 1:
		return fmt.Sprintf("%.0f MB", v*1000)
	case v >= 100:
		return fmt.Sprintf("%.0f GB", v)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + " GB"
}

// bar is 16 boxes: in use, then free (Runde 32).
func (a *App) bar(used, total uint64) string {
	const width = 16
	n := 0
	if total > 0 {
		n = int((used*width + total/2) / total)
	}
	n = max(0, min(width, n))
	return a.color("33", strings.Repeat("█", n)) + strings.Repeat("░", width-n)
}

// paint colours a text by its sign, in a terminal that wants colours.
func (a *App) paint(s sign, text string) string {
	return a.color([...]string{"32", "33", "31"}[s], text)
}

func (a *App) color(code, text string) string {
	if text == "" || !ui.IsTerminal(a.Out) || a.Getenv("NO_COLOR") != "" || a.Getenv("TERM") == "dumb" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// dirSize is the size of the files in a folder, without following links;
// done is false when ctx ended first.
func dirSize(ctx context.Context, dir string) (n int64, done bool) {
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n, ctx.Err() == nil
}
