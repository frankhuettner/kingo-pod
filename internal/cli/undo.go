package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// kingo undo (plan of step 4, part 4g; Skizze, Runde 30, B, and Runde 34):
// the moments kingo saved, "the beginning" and "+ Save this moment"; then
// what should go back. Before it brings anything back, kingo saves how it
// is now, so that an undo can be undone too.

func (a *App) undoCmd() *cobra.Command {
	var executions bool
	var to, what string
	cmd := &cobra.Command{
		Use:   "undo [<folder>]",
		Short: "bring back files, workflows and flows as they were",
		Long: "Shows the moments kingo-pod saved: before each session, and when you said so.\n" +
			"Pick one, then what should go back: everything, your files, n8n, Langflow,\n" +
			"or one workflow, flow or file. kingo-pod saves how it is now first, so you can\n" +
			"undo an undo too. \"the beginning\" starts n8n, Langflow or the course data\n" +
			"anew. \"+ Save this moment\" saves how it is now.",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{levelKey: Student},
		RunE: func(c *cobra.Command, args []string) error {
			return a.undo(c.Context(), firstArg(args), to, what, executions)
		},
	}
	cmd.Flags().BoolVar(&executions, "executions", false, "save n8n's executions too (only the 3 newest such moments)")
	// for scripts and tests: the menu's choices as words
	cmd.Flags().StringVar(&to, "to", "", `the moment: its folder's name, "beginning", or "now" to save this moment`)
	cmd.Flags().StringVar(&what, "what", "", "what goes back: everything, files, an app (n8n …), n8n/<id>, langflow/<id>, files/<path>; at the beginning: an app, course-data, everything")
	cmd.Flags().MarkHidden("to")
	cmd.Flags().MarkHidden("what")
	return cmd
}

// undoing is what kingo undo works on: a course's project and its apps.
type undoing struct {
	p        *project.Project
	outOfGit []string
	spec     *course.Spec // nil while the course is not on this laptop
	c        *apps.Course // nil: no apps, or they cannot run here (appsErr)
	m        *apps.Manager
	appsErr  error // why c is nil although the course has apps
}

// undoingFor is what kingo undo works on in the course's project p.
func (a *App) undoingFor(p *project.Project) *undoing {
	pc, spec := a.projectCourse(p)
	u := &undoing{p: p, outOfGit: pc.OutOfGit(), spec: spec}
	if !u.hasApps() {
		return u
	}
	c, err := a.projectApps(p)
	if err == nil {
		u.m, err = a.courseManager(c, false)
	}
	if err != nil {
		u.appsErr = err
		return u
	}
	u.c = &c
	return u
}

// hasApps reports whether the course has apps, whether they can run or not.
func (u *undoing) hasApps() bool { return u.spec != nil && u.spec.HasApps() }

// backUp is what a backup of u takes: the files, and the apps' data if
// they can run.
func (u *undoing) backUp(why string, executions bool) toBackUp {
	return toBackUp{course: u.p.Course, version: u.p.CourseVersion, dir: u.p.Dir, outOfGit: u.outOfGit,
		apps: u.c, m: u.m, why: why, executions: executions}
}

func (a *App) undo(ctx context.Context, want, to, what string, executions bool) error {
	p, err := a.backupProject(want)
	if err != nil {
		return err
	}
	u := a.undoingFor(p)
	list, err := backup.List(a.Places.Backups(p.Course))
	if err != nil {
		return err
	}
	switch {
	case to == "now":
		return a.saveMoment(ctx, u, executions)
	case to == "beginning":
		return a.beginAgain(ctx, u, what, false)
	case to != "":
		b, ok := momentNamed(list, to)
		if !ok {
			return fmt.Errorf("kingo-pod has no saved moment %q of %s. See the saved moments with: kp undo", to, p.Course)
		}
		return a.undoTo(ctx, u, b, what, false)
	case !a.interactive():
		a.writeMoments(u, list)
		return nil
	}
	return a.undoMenu(ctx, u, list, executions)
}

// backupProject is the course's project want (see pick), whose backups
// kingo keeps.
func (a *App) backupProject(want string) (*project.Project, error) {
	p, err := a.wantProject(want, "backups belong to a course's project. Go to its folder, or name it")
	if err != nil {
		return nil, err
	}
	if p.Course == "" {
		return nil, fmt.Errorf("the project %s has no course, and only the projects of a course have backups. Its files are in git, because kingo-pod commits them before and after each session", p.Name)
	}
	return p, nil
}

// whyWords say why kingo made a backup.
var whyWords = map[string]string{backup.Session: "before a session", backup.Update: "before an update",
	backup.Undo: "before an undo", backup.Load: "before a load", backup.Saved: "saved by you"}

// moment is a backup as kingo undo shows it: "today 11:40      before a
// session".
func (a *App) moment(u *undoing, b backup.About) string {
	line := fmt.Sprintf("%-16s %s", a.day(b.When), whyWords[b.Why])
	files, data := b.Parts[backup.Files] != "", b.HasData()
	switch {
	case u.hasApps() && files && !data:
		line += "  (your files only)"
	case !files && data:
		line += "  (the apps only)"
	}
	return line
}

// momentNamed is the moment of list in the folder name.
func momentNamed(list []backup.About, name string) (backup.About, bool) {
	i := slices.IndexFunc(list, func(b backup.About) bool { return filepath.Base(b.Dir) == name })
	if i < 0 {
		return backup.About{}, false
	}
	return list[i], true
}

// writeMoments lists the moments, without a terminal.
func (a *App) writeMoments(u *undoing, list []backup.About) {
	if len(list) == 0 {
		fmt.Fprintf(a.Out, "kingo-pod has saved no moment of %s yet. It saves one before each session.\n", u.p.Course)
		return
	}
	fmt.Fprintf(a.Out, "kingo-pod saved these moments of %s:\n", u.p.Course)
	for _, b := range list {
		fmt.Fprintln(a.Out, "  "+a.moment(u, b))
	}
	fmt.Fprintln(a.Out, "To bring one back, or to start the apps anew, run kp undo in a terminal.")
}

// undoShown is how many moments the menu shows before "Older moments".
const undoShown = 10

// undoMenu is kingo undo in a terminal.
func (a *App) undoMenu(ctx context.Context, u *undoing, list []backup.About, executions bool) error {
	shown := list[:min(len(list), undoShown)]
	for {
		var menu []choice
		for _, b := range shown {
			menu = append(menu, choice{a.moment(u, b), filepath.Base(b.Dir)})
		}
		if len(shown) < len(list) {
			menu = append(menu, choice{"Older moments …", "older"})
		}
		if u.hasApps() {
			menu = append(menu, choice{fmt.Sprintf("%-16s %s", "the beginning", "start n8n, Langflow or the course data anew"), "beginning"})
		}
		menu = append(menu, choice{"+ Save this moment", "now"})
		picked, err := a.choose("Go back to which moment?  (↑ ↓ Enter, Esc to leave)", menu)
		switch {
		case err != nil:
			return err
		case picked == "older":
			shown = list
			continue
		case picked == "now":
			return a.saveMoment(ctx, u, executions)
		case picked == "beginning":
			return a.beginAgain(ctx, u, "", true)
		}
		b, _ := momentNamed(list, picked)
		return a.undoTo(ctx, u, b, "", true)
	}
}

// saveMoment saves how the project is now: + Save this moment. With the
// apps' data, so it starts them, if it can.
func (a *App) saveMoment(ctx context.Context, u *undoing, executions bool) error {
	if u.c != nil {
		if err := a.appsReady(ctx, u); err != nil {
			fmt.Fprintf(a.Err, "! %v. kingo-pod saves only your files, without the data of the apps.\n", upper(err.Error()))
		}
	}
	b, err := a.save(ctx, u.backUp(backup.Saved, executions))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod saved this moment. kp undo shows it as %s and can bring it back.\n", a.day(b.When))
	for _, m := range b.Missing {
		fmt.Fprintf(a.Err, "! %s.\n", upper(m))
	}
	return nil
}

// save makes the backup t and waits for it. It returns the backup that
// holds the project now: the newest, if nothing changed since (and why is
// not Saved). What it lacks, its Missing says: whether that matters, the
// caller decides (code review of 4g).
func (a *App) save(ctx context.Context, t toBackUp) (backup.About, error) {
	b, err := a.startBackup(ctx, t)
	if err != nil {
		return backup.About{}, err
	}
	<-b.done
	return b.about, b.err
}

// appsReady starts the course's apps, if they do not run.
func (a *App) appsReady(ctx context.Context, u *undoing) error {
	if u.c == nil {
		return cmp.Or(u.appsErr, fmt.Errorf("the course %s has no apps", u.p.Course))
	}
	switch err := a.upInstead(ctx, u.m, *u.c, a.upLocked(ctx, u.m, *u.c)); {
	case errors.Is(err, errNotChanged):
		return fmt.Errorf("the apps of %s must run for this", u.c.Name)
	case err != nil:
		return fmt.Errorf("the apps of %s did not start: %w", u.c.Name, err)
	}
	return nil
}

// The parts of a backup that kingo undo brings back, by its words.
const (
	partFiles     = "files"
	partN8n       = "n8n"
	partLangflow  = "langflow"
	partClassroom = "classroom"
)

// partWords name the parts for the student: also each app with data of
// its own, by its label.
var partWords = func() map[string]string {
	out := map[string]string{partFiles: "your files", partClassroom: "classroom"}
	for _, a := range dataApps() {
		out[a.Name] = a.Label
	}
	return out
}()

// dataApps are the apps whose data kp undo brings back, in the order of
// the table: with a database of their own, or with snapshots (Qdrant).
func dataApps() []apps.App {
	var out []apps.App
	for _, name := range apps.All() {
		if a, _ := apps.Lookup(name); a.DB || apps.HasSnapshots(name) {
			out = append(out, a)
		}
	}
	return out
}

// partFile is the part of a backup that holds the part p of kp undo.
func partFile(p string) string {
	switch {
	case p == partFiles:
		return backup.Files
	case apps.HasSnapshots(p):
		return backup.Snapshots(p)
	}
	return backup.Database(p)
}

// canGoBack are the parts of b that can go back now, and why the apps'
// data cannot, if it cannot.
func (a *App) canGoBack(u *undoing, b backup.About) (parts []string, why string) {
	if b.Parts[backup.Files] != "" {
		parts = append(parts, partFiles)
	}
	var dbs []string
	var all []string
	for _, a := range dataApps() {
		all = append(all, a.Name)
	}
	for _, db := range append(all, partClassroom) {
		if b.Parts[partFile(db)] != "" && u.hasApps() && (db == partClassroom || slices.Contains(u.spec.Apps.On, db)) {
			dbs = append(dbs, db)
		}
	}
	switch {
	case len(dbs) == 0:
	case u.c == nil:
		why = "the apps' data cannot go back now: " + u.appsErr.Error()
	case newerSet(b.Apps, u.c.From):
		why = fmt.Sprintf("this moment comes from newer versions of the apps, the ones of kingo-pod %s. n8n and Langflow cannot go back to an older version", b.Apps)
	default:
		parts = append(parts, dbs...)
	}
	return parts, why
}

// newerSet reports whether the set of app versions had is newer than now.
func newerSet(had, now string) bool {
	c, err := version.Compare(had, now)
	return err == nil && c > 0
}

// undoTo brings back what (or what the student picks, ask) of the moment b.
func (a *App) undoTo(ctx context.Context, u *undoing, b backup.About, what string, ask bool) error {
	parts, why := a.canGoBack(u, b)
	if why != "" {
		fmt.Fprintf(a.Err, "! %s.\n", upper(why))
	}
	if len(parts) == 0 {
		return fmt.Errorf("nothing of the moment %s can go back", a.day(b.When))
	}
	if ask {
		var err error
		if what, err = a.chooseWhat(u, b, parts); err != nil {
			return err
		}
	}
	sel, err := pickWhat(b, parts, what)
	if err != nil {
		return err
	}
	if ask {
		say := "kingo-pod saves how it is now first, so kp undo can bring that back too."
		if slices.Contains(sel.parts, partFiles) {
			say += " Files that you made since then go away too. That backup keeps them."
		}
		yes, err := a.confirmWith(fmt.Sprintf("Bring back %s as it was %s?", a.selWords(b, sel), a.day(b.When)), say)
		if err != nil || !yes {
			return err
		}
	}
	return a.bringBack(ctx, u, b, sel)
}

// chooseWhat asks what of b should go back.
func (a *App) chooseWhat(u *undoing, b backup.About, parts []string) (string, error) {
	var menu []choice
	if len(parts) > 1 {
		menu = append(menu, choice{fmt.Sprintf("%-27s %s", "Everything", a.selWords(b, undoSel{parts: parts})), "everything"})
	}
	for _, p := range parts {
		if p == partFiles {
			menu = append(menu, choice{"Your files only", partFiles})
		} else if a, ok := apps.Lookup(p); ok && a.Holds != "" {
			menu = append(menu, choice{fmt.Sprintf("%-27s %s", a.Label+" only", a.Holds), p})
		}
	}
	items, err := a.undoItems(u, b, parts)
	if err != nil {
		return "", err
	}
	if len(items) > 0 {
		menu = append(menu, choice{"One workflow, flow or file …", "one"})
	}
	picked, err := a.choose(fmt.Sprintf("What should go back to how it was %s?", a.day(b.When)), menu)
	if err != nil || picked != "one" {
		return picked, err
	}
	return a.choose("Which one?  (/ to search)", items)
}

// undoItems are the workflows, flows and files of b that can go back one
// by one, in the words of --what: the files only where they differ from
// now.
func (a *App) undoItems(u *undoing, b backup.About, parts []string) ([]choice, error) {
	var out []choice
	for _, app := range apps.ItemApps {
		if !slices.Contains(parts, app) {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(b.Parts)) {
			if kind, id, ok := backup.ItemOf(name); ok && kind == app {
				out = append(out, choice{partWords[app] + ": " + itemName(b, app, id), app + "/" + id})
			}
		}
	}
	if slices.Contains(parts, partFiles) {
		r, err := b.Open(backup.Files)
		if err != nil {
			return nil, err
		}
		files, err := project.Differ(u.p.Dir, r)
		r.Close()
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			out = append(out, choice{"file: " + f, partFiles + "/" + f})
		}
	}
	return out, nil
}

// itemName is the name the workflow or flow id of app had in b, else its
// ID.
func itemName(b backup.About, app, id string) string {
	r, err := b.Open(backup.Item(app, id))
	if err != nil {
		return id
	}
	defer r.Close()
	return namedID(r, id)
}

// namedID is the name of the workflow or flow id that r gives, with the ID:
// "Triage (wf1)"; the ID alone without one.
func namedID(r io.Reader, id string) string {
	var o struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&o) != nil || o.Name == "" {
		return id
	}
	return fmt.Sprintf("%s (%s)", o.Name, id)
}

// undoSel is what goes back: parts of a backup, or one item of it.
type undoSel struct {
	parts []string // partFiles, partN8n …
	// one item: partN8n and a workflow's ID, partLangflow and a flow's,
	// or partFiles and a file's path
	kind, id string
}

// touches are the parts of the project it changes.
func (s undoSel) touches() []string {
	if s.kind != "" {
		return []string{s.kind}
	}
	return s.parts
}

// apps reports whether the apps must run for it.
func (s undoSel) apps() bool {
	return slices.ContainsFunc(s.touches(), func(p string) bool { return p != partFiles })
}

// pickWhat reads what, in the words of --what, against the parts of b
// that can go back.
func pickWhat(b backup.About, parts []string, what string) (undoSel, error) {
	switch {
	case what == "everything":
		return undoSel{parts: parts}, nil
	case slices.Contains(parts, what):
		return undoSel{parts: []string{what}}, nil
	}
	kind, id, _ := strings.Cut(what, "/")
	switch noun := apps.ItemWord(kind); {
	case id == "" || !slices.Contains(parts, kind):
	case noun != "" && b.Parts[backup.Item(kind, id)] == "":
		return undoSel{}, fmt.Errorf("the moment has no %s %s", noun, id)
	case noun != "" || kind == partFiles:
		return undoSel{kind: kind, id: id}, nil
	}
	return undoSel{}, fmt.Errorf("--what takes everything, %s, or one of them with its ID or path, such as n8n/<id> or files/<path>", strings.Join(parts, ", "))
}

// selWords name what goes back: "your files and n8n", "the workflow
// Triage".
func (a *App) selWords(b backup.About, sel undoSel) string {
	switch sel.kind {
	case "":
		var words []string
		for _, p := range sel.parts {
			words = append(words, partWords[p])
		}
		return andList(words)
	case partFiles:
		return "the file " + sel.id
	}
	return "the " + apps.ItemWord(sel.kind) + " " + itemName(b, sel.kind, sel.id)
}

// andList joins words: "a", "a and b", "a, b and c".
func andList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// saveFirst saves how it is now, before kingo undo changes sel (why: the
// occasion of that backup), and keeps the backup spare, which the undo
// reads. If sel needs the apps, it holds the apps' lock from their start
// until unlock, so that no other kingo changes them in between. before
// says how to go back to now.
func (a *App) saveFirst(ctx context.Context, u *undoing, sel undoSel, why, spare string) (before string, unlock func(), err error) {
	unlock = func() {}
	if sel.apps() {
		if u.m == nil {
			return "", nil, fmt.Errorf("%w. Nothing changed", a.appsReady(ctx, u))
		}
		if unlock, err = u.m.Hold(); err != nil {
			return "", nil, err
		}
		if err := a.appsReady(ctx, u); err != nil {
			unlock()
			return "", nil, fmt.Errorf("%w. Nothing changed", err)
		}
	}
	fmt.Fprintln(a.Err, "  kingo-pod is saving how your project is now …")
	t := u.backUp(why, false)
	t.spare = spare
	now, err := a.save(ctx, t)
	if err == nil {
		err = covers(now, sel)
	}
	if err != nil {
		unlock()
		return "", nil, fmt.Errorf("kingo-pod changed nothing, because it could not save how it is now first: %w", err)
	}
	return fmt.Sprintf("To go back to how it was before, run kp undo and pick the moment %s %s", a.day(now.When), whyWords[now.Why]), unlock, nil
}

// covers says whether the backup now holds what sel changes, so that the
// undo can be undone.
func covers(now backup.About, sel undoSel) error {
	for _, p := range sel.touches() {
		part, what := partFile(p), "the database "+p
		if a, ok := apps.Lookup(p); ok && apps.HasSnapshots(p) {
			what = "the " + a.Holds + " of " + a.Label
		} else if p == partFiles {
			what = partWords[partFiles]
		}
		if now.Parts[part] == "" && len(now.Missing) > 0 {
			return errors.New(sentences(now.Missing))
		}
		if now.Parts[part] == "" {
			return fmt.Errorf("the backup lacks %s", what)
		}
	}
	return nil
}

// halfway is the error of an undo that stopped at err, after done went
// through already (already: "came back", "started anew"); before says how
// to go back.
func halfway(err error, already string, done []string, before string) error {
	if len(done) > 0 {
		return fmt.Errorf("%w. These parts %s already: %s. %s", err, already, andList(done), before)
	}
	return fmt.Errorf("%w. %s", err, before)
}

// sentences joins clauses, each a whole sentence that starts in lower case
// (what a backup lacks), into sentences: the first stays in lower case, as
// an error starts.
func sentences(list []string) string {
	out := slices.Clone(list)
	for i := 1; i < len(out); i++ {
		out[i] = upper(out[i])
	}
	return strings.Join(out, ". ")
}

// bringBack brings sel of the moment b back, after it saved how it is now.
func (a *App) bringBack(ctx context.Context, u *undoing, b backup.About, sel undoSel) error {
	before, unlock, err := a.saveFirst(ctx, u, sel, backup.Undo, b.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	var done []string
	for _, p := range sel.parts {
		switch {
		case p == partFiles:
			_, err = project.Back(u.p.Dir, func() (io.ReadCloser, error) { return b.Open(backup.Files) }, b.When, u.outOfGit...)
		case apps.HasSnapshots(p):
			err = a.restoreSnapshots(ctx, u, b, p)
		default:
			err = a.restoreDatabase(ctx, u, b, p)
		}
		if err != nil {
			return halfway(fmt.Errorf("%s did not come back: %w", partWords[p], err), "came back", done, before)
		}
		done = append(done, partWords[p])
	}
	if sel.kind != "" {
		if err := a.restoreItem(ctx, u, b, sel); err != nil {
			return halfway(fmt.Errorf("%s did not come back: %w", a.selWords(b, sel), err), "came back", done, before)
		}
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod brought back %s from the moment %s.\n  %s.\n", a.selWords(b, sel), a.day(b.When), before)
	if slices.Contains(sel.parts, partN8n) {
		fmt.Fprintln(a.Out, "  To see your login for n8n, run kp apps and pick n8n, then Show the login.")
	}
	return nil
}

// restoreDatabase puts the database db of b back: n8n with its executions,
// if b has them.
func (a *App) restoreDatabase(ctx context.Context, u *undoing, b backup.About, db string) error {
	names := []string{backup.Database(db)}
	if db == partN8n && b.Parts[backup.Executions] != "" {
		names = append(names, backup.Executions)
	}
	var parts []io.Reader
	for _, n := range names {
		r, err := b.Open(n)
		if err != nil {
			return err
		}
		defer r.Close()
		parts = append(parts, r)
	}
	return u.m.Restore(ctx, *u.c, db, parts...)
}

// restoreSnapshots puts the data of the app app back as b has it: each of
// its snapshots, from the backup's folder.
func (a *App) restoreSnapshots(ctx context.Context, u *undoing, b backup.About, app string) error {
	r, err := b.Open(backup.Snapshots(app))
	if err != nil {
		return err
	}
	list, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return err
	}
	files := map[string]string{}
	for _, line := range strings.Fields(string(list)) {
		name, err := url.PathUnescape(line)
		if err != nil {
			return err
		}
		files[name] = filepath.Join(b.Dir, filepath.FromSlash(backup.Snapshot(app, name)))
	}
	return u.m.RestoreSnapshots(ctx, *u.c, app, files)
}

// restoreItem puts the one workflow, flow or file of sel back as b has it.
func (a *App) restoreItem(ctx context.Context, u *undoing, b backup.About, sel undoSel) error {
	part := backup.Files
	if sel.kind != partFiles {
		part = backup.Item(sel.kind, sel.id)
	}
	r, err := b.Open(part)
	if err != nil {
		return err
	}
	defer r.Close()
	if sel.kind == partFiles {
		return project.BackFile(u.p.Dir, r, sel.id)
	}
	return u.m.PutItem(ctx, *u.c, sel.kind, r)
}

// The parts the beginning can start anew, besides everything, with the
// database each starts anew.
var anewWords = func() map[string]struct{ label, goes, db string } {
	out := map[string]struct{ label, goes, db string }{
		course.DataFolder: {"course data", "classroom as the course brings it: what workflows wrote there goes", partClassroom},
		"everything":      {"everything", "", ""}, // what goes: everythingGoes
	}
	for _, a := range dataApps() {
		if a.Anew != "" {
			out[a.Name] = struct{ label, goes, db string }{a.Label, a.Anew, a.Name}
		}
	}
	return out
}()

// everythingGoes says what "everything" starts anew, of all the parts: also
// those [reset] leaves out, so the menu names them (code review of 4g).
func everythingGoes(all []string) string {
	var labels []string
	for _, p := range all {
		labels = append(labels, anewWords[p].label)
	}
	return andList(labels) + "; your files stay"
}

// beginAgain starts parts of the apps anew, as at the course's start:
// part, or the one the student picks (ask), after the student typed its
// name.
func (a *App) beginAgain(ctx context.Context, u *undoing, part string, ask bool) error {
	if !u.hasApps() {
		return fmt.Errorf("the course %s has no apps, so there is nothing to start anew. Your files go back with: kp undo", u.p.Course)
	}
	if u.c == nil {
		return errors.New(upper(u.appsErr.Error()))
	}
	files, err := apps.DataFiles(u.c.Data)
	if err != nil {
		return err
	}
	// kingo course build let only parts the course has into [reset]
	parts, all := u.spec.ResetParts(len(files) > 0), u.spec.AnewParts(len(files) > 0)
	if ask {
		var menu []choice
		for _, p := range parts {
			menu = append(menu, choice{fmt.Sprintf("%-12s %s", anewWords[p].label, anewWords[p].goes), p})
		}
		menu = append(menu, choice{fmt.Sprintf("%-12s %s", "everything", everythingGoes(all)), "everything"})
		if part, err = a.choose("Start what anew?  (↑ ↓ Enter, Esc to leave)", menu); err != nil {
			return err
		}
		typed, _, err := typedName(a, fmt.Sprintf("Type %s to start %s anew. kingo-pod saves how it is now first. kp undo can bring that back.", part, anewWords[part].label), "Enter changes nothing")
		if err != nil {
			return err
		}
		if typed != part {
			if typed != "" {
				fmt.Fprintf(a.Out, "%q is not %s, so nothing changed.\n", typed, part)
			} else {
				fmt.Fprintln(a.Out, "Nothing changed.")
			}
			return nil
		}
	}
	todo := []string{part}
	switch {
	case part == "everything": // every part, also one [reset] leaves out
		todo = all
	case !slices.Contains(parts, part):
		return fmt.Errorf("only %s or everything can start anew", strings.Join(parts, ", "))
	}
	return a.startAnew(ctx, u, todo, backup.Undo)
}

// startAnew starts the parts todo anew, after it saved how they are now
// (why: the occasion of that backup).
func (a *App) startAnew(ctx context.Context, u *undoing, todo []string, why string) error {
	var dbs []string
	for _, p := range todo {
		dbs = append(dbs, anewWords[p].db)
	}
	before, unlock, err := a.saveFirst(ctx, u, undoSel{parts: dbs}, why, "")
	if err != nil {
		return err
	}
	defer unlock()
	var done []string
	for _, p := range todo {
		restore := u.m.Restore
		if apps.HasSnapshots(p) {
			restore = func(ctx context.Context, c apps.Course, app string, _ ...io.Reader) error {
				return u.m.RestoreSnapshots(ctx, c, app, nil)
			}
		}
		if err := restore(ctx, *u.c, anewWords[p].db); err != nil {
			return halfway(fmt.Errorf("%s did not start anew: %w", anewWords[p].label, err), "started anew", done, before)
		}
		done = append(done, anewWords[p].label)
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod started %s anew, as at the start of the course. Your files stayed as they were.\n  %s.\n", andList(done), before)
	if slices.Contains(todo, partN8n) {
		fmt.Fprintln(a.Out, "  n8n has a new login now. To see it, run kp apps and pick n8n, then Show the login.")
	}
	return nil
}
