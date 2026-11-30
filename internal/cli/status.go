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

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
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
		Short:       "is everything ready? what kc opens, your key, your laptop",
		Annotations: map[string]string{levelKey: Student},
		Args:        cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			lk, err := a.look(c.Context(), 2*time.Second, true)
			if err != nil {
				return err
			}
			lk.wait()
			if all {
				a.writeAll(a.Out, lk)
			} else {
				a.writeStatus(a.Out, lk)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "the technology too, to send to your teacher (no keys in it)")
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
	settings settings.Settings
	setUp    bool // kingo setup ran (it writes the settings)

	p       *project.Project // what kc opens without a folder
	why     reason           // and why
	askHere string           // else: the folder kc asks to make a project
	hereErr error            // else: why kc opens nothing here

	key       *keys.Key // the key kc takes without asking
	keyChoice bool      // several keys: kc asks

	newer      newer
	newest     update.Release
	newestErr  error
	serverTime time.Time

	laptop    machine.Info
	kingoSize int64

	rc       string
	rcErr    error    // a shell kingo does not know
	names    []string // in kingo's block
	blockErr error    // kingo's block cannot be read
	kingo1   bool     // kingo 1's shortcuts are in the file too
	entries  []string // right-click bundles
	login    bool     // a Claude login for kcl

	wait func() // until the answer from GitHub (and the size) is in
}

// look gathers what is on this laptop. The question for a newer kingo goes
// out to the internet, at most for wait, and with sizes the size of
// kingo's files is counted; both run on while look returns: lk.wait().
func (a *App) look(ctx context.Context, wait time.Duration, sizes bool) (*looked, error) {
	lk := &looked{}
	var wg sync.WaitGroup
	lk.wait = wg.Wait
	wg.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		lk.newest, lk.serverTime, lk.newestErr = update.Newest(ctx, a.HTTP, a.updateSource())
		lk.newer = newerState(lk)
	})
	if sizes {
		wg.Go(func() {
			for _, d := range []string{a.Places.Programs(), filepath.Join(a.Places.Share, "agents"), filepath.Join(a.Places.Cache, "agents")} {
				lk.kingoSize += dirSize(d)
			}
		})
	}
	fail := func(err error) (*looked, error) {
		wg.Wait()
		return nil, err
	}
	var err error
	if lk.projects, err = a.loadProjects(); err != nil {
		return fail(err)
	}
	if lk.keys, lk.checks, err = a.loadKeys(); err != nil {
		return fail(err)
	}
	if lk.settings, err = settings.Load(a.Places.SettingsFile()); err != nil {
		return fail(err)
	}
	_, err = os.Stat(a.Places.SettingsFile())
	lk.setUp = err == nil
	cwd := a.cwd()
	if lk.p, lk.why = a.pick(lk.projects, cwd); lk.p == nil {
		if res, err := folder.Check(cwd, a.folderEnv(cwd)); err != nil {
			lk.hereErr = err
		} else {
			lk.askHere = a.short(res.Dir)
		}
	}
	current := ""
	if lk.p != nil {
		current = lk.p.Keys["openrouter"]
	}
	lk.key, lk.keyChoice = projectKey(lk.keys, current)
	lk.laptop = a.Laptop(ctx)
	lk.rc, _, lk.rcErr = shell.RC(a.Getenv("SHELL"), a.Places.Home, a.Getenv("ZDOTDIR"), a.GOOS)
	if lk.rcErr == nil {
		lk.names, lk.blockErr = shell.Have(lk.rc)
		if data, err := os.ReadFile(lk.rc); err == nil {
			lk.kingo1 = strings.Contains(string(data), shell.Old)
		}
	}
	if a.GOOS == "darwin" {
		lk.entries, _ = rightclick.Mine(a.Places.Home)
	}
	_, err = os.Stat(filepath.Join(agent.LoginDir(a.Places), ".credentials.json"))
	lk.login = err == nil
	return lk, nil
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
	var out []finding
	add := func(f finding) {
		if f.sign != good {
			out = append(out, f)
		}
	}
	if lk.p == nil && len(lk.projects.Projects) == 0 {
		add(finding{bad, "You have no project yet. Make one: kingo projects new ~/projects/practice"})
	}
	add(a.keyFinding(lk))
	add(a.roomFinding(lk.laptop))
	if !lk.setUp {
		add(finding{warn, "kingo is not set up yet: kc is not in your terminal. Set it up: kingo setup"})
	} else {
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
	case lk.keyChoice:
		return finding{good, "kc asks which of your keys to use"}
	case lk.key == nil:
		return finding{bad, "You " + noKeyYet}
	}
	k := lk.key
	c, ok := lk.checks[k.ID()]
	switch {
	case !ok:
		return finding{good, fmt.Sprintf("Your key %q: not checked yet", k.Name)}
	case c.Rejected:
		return finding{bad, rejected(k.Name)}
	case c.Credit.Low():
		return finding{warn, fmt.Sprintf("Your key %q is nearly used up: %s. %s", k.Name, c.Credit, refill(c.Credit))}
	}
	return finding{good, fmt.Sprintf("Your key %q works: %s", k.Name, c.Credit)}
}

// refill says when a key's money comes back.
func refill(c keys.Credit) string {
	when := map[string]string{"daily": "tomorrow", "weekly": "next week", "monthly": "next month"}[c.Reset]
	if when == "" {
		return "If you need more, ask your teacher."
	}
	return "It fills up again " + when + "; if you need more now, ask your teacher."
}

func (a *App) roomFinding(in machine.Info) finding {
	free := size(in.DiskFree, 1e9)
	switch {
	case in.DiskTotal == 0:
		return finding{good, ""}
	case in.DiskFree < roomFull:
		return finding{bad, fmt.Sprintf("Your laptop is nearly full (%s free), so the agents may fail. Delete files you no longer need%s", free, trash(a.GOOS))}
	case in.DiskFree < roomLow:
		return finding{warn, fmt.Sprintf("Little room left on your laptop (%s free). Delete files you no longer need%s", free, trash(a.GOOS))}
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
		return finding{warn, fmt.Sprintf("kingo cannot read its lines in %s: %v. Take them out by hand, from %q to %q, then: kingo setup", a.short(lk.rc), lk.blockErr, shell.Start, shell.End)}
	case len(lk.names) == 0:
		return finding{warn, "kc is not in your terminal yet. Add it: kingo setup"}
	}
	return finding{good, fmt.Sprintf("kingo's lines in %s: %s", a.short(lk.rc), strings.Join(lk.names, " "))}
}

func (a *App) rightClickFinding(lk *looked) finding {
	if a.GOOS != "darwin" || len(lk.settings.RightClick) == 0 {
		return finding{good, ""}
	}
	if len(lk.entries) < len(lk.settings.RightClick) {
		return finding{warn, "Some right-click entries are missing. Make them again: kingo setup"}
	}
	return finding{good, fmt.Sprintf("%d right-click entries", len(lk.entries))}
}

func (a *App) kingoFinding(lk *looked) finding {
	v := version.Version
	switch lk.newer {
	case ownBuild:
		return finding{good, "kingo " + v + ", a build of its own"}
	case unknown:
		return finding{good, "kingo " + v}
	case newerOut:
		return finding{warn, fmt.Sprintf("A newer kingo is out (%s). Get it: kingo update", lk.newest.Version)}
	}
	return finding{good, "kingo " + v + ", the newest"}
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
		row("kc opens", fmt.Sprintf("%s, because %s", lk.p.Name, lk.why))
		row("Folder", a.short(lk.p.Dir))
	} else {
		row("kc opens", a.opensNothing(lk))
	}
	if len(lk.keys.Keys) > 0 {
		row("AI", agent.ModelName+", paid with your key")
		if lk.login {
			row("", "with kcl: your own Claude account")
		}
		if k := lk.key; k != nil {
			text := "not checked yet; check it: kingo keys check"
			if c, ok := lk.checks[k.ID()]; ok {
				text = c.Credit.String()
				if c.Rejected {
					text = "OpenRouter does not accept it"
				}
				text += " (checked " + when(c.Checked, a.Now()) + ")"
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
		row("Storage", fmt.Sprintf("%s  %s free of %s%s", a.bar(in.DiskTotal-in.DiskFree, in.DiskTotal), size(in.DiskFree, 1e9), size(in.DiskTotal, 1e9), a.kingoUses(lk)))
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
		row("Also", strings.Join(others, ", ")+" · all: kingo projects")
	}
	fmt.Fprintln(w)
	line := "kingo " + version.Version
	switch lk.newer {
	case newerOut:
		line += ", a newer one is out: " + lk.newest.Version
	case unknown:
		line += " (kingo could not check for a newer one)"
	case newest:
		line += ", the newest"
	}
	fmt.Fprintln(w, line)
	fmt.Fprintln(w, "Stuck? Send your teacher: kingo status --all")
}

// kingoUses is the room of the agents and their files.
func (a *App) kingoUses(lk *looked) string {
	if lk.kingoSize < 1e6 {
		return ""
	}
	return " · kingo uses " + size(uint64(lk.kingoSize), 1e9)
}

func (a *App) opensNothing(lk *looked) string {
	switch {
	case lk.askHere != "":
		return "a new project in " + lk.askHere + ", after asking you"
	case len(lk.projects.Projects) == 0:
		return "nothing yet"
	}
	return "nothing in this folder. Start kc in a project's folder, or pick one: kingo projects"
}

// writeAll is the page for the teacher: the technology, without keys and
// without what is in the projects.
func (a *App) writeAll(w io.Writer, lk *looked) {
	now := a.Now()
	fmt.Fprintf(w, "kingo status --all · %s · no keys in here\n\n", now.Format("2 Jan 2006 15:04 MST"))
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
	row("kingo", strings.Join([]string{version.Version, a.short(self), newest}, " · "))
	in := lk.laptop
	row("System", strings.Join(nonEmpty(versions.Platform(), in.Kind, systemName(in, a.WSL), in.Chip, fmt.Sprintf("%d cores", in.Cores)), " · "))
	row("Memory", fmt.Sprintf("%s of %s in use", size(in.MemUsed, 1<<30), size(in.MemTotal, 1<<30)))
	row("Storage", fmt.Sprintf("%s free of %s%s", size(in.DiskFree, 1e9), size(in.DiskTotal, 1e9), a.kingoUses(lk)))
	sh := a.Getenv("SHELL")
	switch {
	case lk.rcErr != nil:
		row("Shell", sh+" · "+lk.rcErr.Error())
	case lk.blockErr != nil:
		row("Shell", sh+" · "+a.short(lk.rc)+" · "+lk.blockErr.Error())
	default:
		names := "no kingo lines"
		if len(lk.names) > 0 {
			names = "kingo's lines: " + strings.Join(lk.names, " ")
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
			progs = append(progs, label(name)+": "+err.Error())
			continue
		}
		state := "there"
		if !it.Have(a.Places.Programs()) {
			state = "not there yet"
		}
		progs = append(progs, fmt.Sprintf("%s %s %s", label(name), it.Version, state))
	}
	row("Programs", strings.Join(progs, " · "))
	s := lk.settings
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	settingsFile := "settings"
	if !lk.setUp {
		settingsFile = "kingo setup never ran; the defaults"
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
		row("kc opens", lk.p.Name+", because "+lk.why.String())
	} else if lk.hereErr != nil {
		row("kc opens", "nothing: "+lk.hereErr.Error())
	} else {
		row("kc opens", a.opensNothing(lk))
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
	row("Login", map[bool]string{true: "a Claude login for kcl", false: "no Claude login"}[lk.login])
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

// dirSize is the size of the files in a folder, without following links.
func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
