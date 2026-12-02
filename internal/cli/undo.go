package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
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
		Short: "bring back your files, workflows and flows as they were, or start anew",
		Long: "Shows the moments kingo saved: before each session, and when you said so.\n" +
			"Pick one, then what should go back: everything, your files, n8n, Langflow,\n" +
			"or one workflow, flow or file. kingo saves how it is now first, so you can\n" +
			"undo an undo too. \"the beginning\" starts n8n, Langflow or the course data\n" +
			"anew. \"+ Save this moment\" saves how it is now.",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{levelKey: Student},
		RunE: func(c *cobra.Command, args []string) error {
			want := ""
			if len(args) == 1 {
				want = args[0]
			}
			return a.undo(c.Context(), want, to, what, executions)
		},
	}
	cmd.Flags().BoolVar(&executions, "executions", false, "+ Save this moment takes n8n's executions too; the newest 3 such moments keep them")
	// for scripts and tests: the menu's choices as words
	cmd.Flags().StringVar(&to, "to", "", `the moment: its folder's name, "beginning", or "now" to save this moment`)
	cmd.Flags().StringVar(&what, "what", "", "what goes back: everything, files, n8n, langflow, n8n/<id>, langflow/<id>, files/<path>; at the beginning: n8n, langflow, course-data, everything")
	cmd.Flags().MarkHidden("to")
	cmd.Flags().MarkHidden("what")
	return cmd
}

// undoing is what kingo undo works on: a course's project and its apps.
type undoing struct {
	p        *project.Project
	outOfGit []string
	spec     *course.Spec // nil while the course is not on this laptop
	c        *apps.Course // nil: no apps, or they cannot run here
	m        *apps.Manager
	noApps   string // why c is nil although the course has apps
}

// hasApps reports whether the course has apps, whether they can run or not.
func (u *undoing) hasApps() bool { return u.spec != nil && u.spec.HasApps() }

func (a *App) undo(ctx context.Context, want, to, what string, executions bool) error {
	p, err := a.backupProject(want)
	if err != nil {
		return err
	}
	pc, spec := a.projectCourse(p)
	u := &undoing{p: p, outOfGit: pc.OutOfGit(), spec: spec}
	if u.hasApps() {
		c, err := a.projectApps(p)
		if err == nil {
			var m *apps.Manager
			if m, err = a.courseManager(c); err == nil {
				u.c, u.m = &c, m
			}
		}
		if err != nil {
			u.noApps = err.Error()
		}
	}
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
		i := slices.IndexFunc(list, func(b backup.About) bool { return filepath.Base(b.Dir) == to })
		if i < 0 {
			return fmt.Errorf("kingo has no moment %q of %s. See them: kingo undo", to, p.Course)
		}
		return a.undoTo(ctx, u, list[i], what, false)
	case !a.interactive():
		a.writeMoments(u, list)
		return nil
	}
	return a.undoMenu(ctx, u, list, executions)
}

// backupProject is the course's project want (see pick), whose backups
// kingo keeps.
func (a *App) backupProject(want string) (*project.Project, error) {
	l, err := a.loadProjects()
	if err != nil {
		return nil, err
	}
	var p *project.Project
	if want != "" {
		if p = a.findProject(l, want); p == nil {
			return nil, fmt.Errorf("%s is no kingo project. See yours: kingo projects", a.short(a.full(want)))
		}
	} else if p, _ = a.pick(l, a.cwd()); p == nil {
		return nil, errors.New("backups belong to a course's project. Go to its folder, or name it")
	}
	if p.Course == "" {
		return nil, fmt.Errorf("the project %s has no course, and only a course's projects have backups. Its files are in git: kingo commits them before and after each session", p.Name)
	}
	return p, nil
}

// whyWords say why kingo made a backup.
var whyWords = map[string]string{backup.Session: "before a session", backup.Update: "before an update",
	backup.Undo: "before an undo", backup.Saved: "saved by you"}

// moment is a backup as kingo undo shows it: "today 11:40      before a
// session".
func (a *App) moment(u *undoing, b backup.About) string {
	line := fmt.Sprintf("%-16s %s", a.day(b.When), whyWords[b.Why])
	files, data := b.Parts[backup.Files] != "", hasData(b)
	switch {
	case u.hasApps() && files && !data:
		line += "  (your files only)"
	case !files && data:
		line += "  (the apps only)"
	}
	return line
}

// hasData reports whether b holds a database.
func hasData(b backup.About) bool {
	return slices.ContainsFunc(slices.Collect(maps.Keys(b.Parts)), func(p string) bool { return strings.HasPrefix(p, "postgres/") })
}

// writeMoments lists the moments, without a terminal.
func (a *App) writeMoments(u *undoing, list []backup.About) {
	if len(list) == 0 {
		fmt.Fprintf(a.Out, "kingo has saved no moment of %s yet. It saves one before each session.\n", u.p.Course)
		return
	}
	fmt.Fprintf(a.Out, "The moments kingo saved of %s:\n", u.p.Course)
	for _, b := range list {
		fmt.Fprintln(a.Out, "  "+a.moment(u, b))
	}
	fmt.Fprintln(a.Out, "To bring one back, or to start the apps anew: kingo undo in a terminal.")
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
		i := slices.IndexFunc(list, func(b backup.About) bool { return filepath.Base(b.Dir) == picked })
		return a.undoTo(ctx, u, list[i], "", true)
	}
}

// saveMoment saves how the project is now: + Save this moment. With the
// apps' data, so it starts them, if it can.
func (a *App) saveMoment(ctx context.Context, u *undoing, executions bool) error {
	if u.c != nil {
		if err := a.appsReady(ctx, u); err != nil {
			fmt.Fprintf(a.Err, "! %v. kingo saves your files without them.\n", upper(err.Error()))
		}
	}
	b, err := a.save(ctx, u, backup.Saved, executions)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ Saved: %s. To bring it back: kingo undo\n", a.day(b.When))
	for _, m := range b.Missing {
		fmt.Fprintf(a.Err, "! Not in it: %s\n", m)
	}
	return nil
}

// save makes a backup of the project, with the apps' data if they run, and
// waits for it. It returns the backup that holds the project now: the
// newest, if nothing changed since (and why is not Saved).
func (a *App) save(ctx context.Context, u *undoing, why string, executions bool) (backup.About, error) {
	t := toBackUp{course: u.p.Course, version: u.p.CourseVersion, dir: u.p.Dir, outOfGit: u.outOfGit, why: why, executions: executions}
	if u.c != nil {
		t.apps, t.m = u.c, u.m
	}
	b, err := a.startBackup(ctx, t)
	if err != nil {
		return backup.About{}, err
	}
	<-b.done
	return b.about, errors.Join(b.dbErr, b.err)
}

// appsReady starts the course's apps, if they do not run.
func (a *App) appsReady(ctx context.Context, u *undoing) error {
	if u.c == nil {
		return errors.New(u.noApps)
	}
	err := a.upLocked(ctx, u.m, *u.c)
	if errors.As(err, new(*apps.OtherCourseError)) {
		err = a.upInstead(ctx, u.m, *u.c, err)
	}
	switch {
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

// partWords name the parts for the student.
var partWords = map[string]string{partFiles: "your files", partN8n: "n8n", partLangflow: "Langflow", partClassroom: "classroom"}

// canGoBack are the parts of b that can go back now, and why the apps'
// data cannot, if it cannot.
func (a *App) canGoBack(u *undoing, b backup.About) (parts []string, why string) {
	if b.Parts[backup.Files] != "" {
		parts = append(parts, partFiles)
	}
	var dbs []string
	for _, db := range []string{partN8n, partLangflow, partClassroom} {
		if b.Parts[backup.Database(db)] != "" && u.spec != nil && (db == partClassroom || slices.Contains(u.spec.Apps.On, db)) {
			dbs = append(dbs, db)
		}
	}
	switch {
	case len(dbs) == 0:
	case u.c == nil:
		why = "the apps' data cannot go back now: " + u.noApps
	case newerSet(b.Apps, u.c.From):
		why = fmt.Sprintf("this moment is from newer versions of the apps (those of kingo %s), and n8n and Langflow cannot go back to an older version", b.Apps)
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
		return fmt.Errorf("nothing of %s can go back", a.day(b.When))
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
		say := "kingo saves how it is now first, so kingo undo can bring that back too."
		if slices.Contains(sel.parts, partFiles) {
			say += " Files you made since go too; that backup holds them."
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
		var words []string
		for _, p := range parts {
			words = append(words, partWords[p])
		}
		menu = append(menu, choice{fmt.Sprintf("%-27s %s", "Everything", andList(words)), "everything"})
	}
	for _, p := range parts {
		switch p {
		case partFiles:
			menu = append(menu, choice{"Your files only", partFiles})
		case partN8n:
			menu = append(menu, choice{fmt.Sprintf("%-27s %s", "n8n only", "workflows and credentials"), partN8n})
		case partLangflow:
			menu = append(menu, choice{fmt.Sprintf("%-27s %s", "Langflow only", "flows and variables"), partLangflow})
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
// by one: the files only where they differ from now.
func (a *App) undoItems(u *undoing, b backup.About, parts []string) ([]choice, error) {
	var out []choice
	for _, app := range []struct{ part, label string }{{partN8n, "n8n"}, {partLangflow, "Langflow"}} {
		if !slices.Contains(parts, app.part) {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(b.Parts)) {
			id, ok := strings.CutPrefix(name, app.part+"/")
			if !ok {
				continue
			}
			id = strings.TrimSuffix(id, ".json")
			out = append(out, choice{app.label + ": " + itemName(b, name, id), app.part + "/" + id})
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
			out = append(out, choice{"file: " + f, "files/" + f})
		}
	}
	return out, nil
}

// itemName is the name a workflow or flow had in b, else its ID.
func itemName(b backup.About, part, id string) string {
	r, err := b.Open(part)
	if err != nil {
		return id
	}
	defer r.Close()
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
	item  string   // the part of a workflow or flow ("n8n/<id>.json"), or "files/<path>"
}

// apps reports whether the apps must run for it.
func (s undoSel) apps() bool {
	return slices.ContainsFunc(s.parts, func(p string) bool { return p != partFiles }) || s.item != "" && !strings.HasPrefix(s.item, "files/")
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
	if kind, rest, ok := strings.Cut(what, "/"); ok && slices.Contains(parts, kind) && rest != "" {
		item := what
		switch kind {
		case partN8n, partLangflow:
			item += ".json"
			if b.Parts[item] == "" {
				return undoSel{}, fmt.Errorf("the moment has no %s %s", map[string]string{partN8n: "workflow", partLangflow: "flow"}[kind], rest)
			}
		}
		return undoSel{item: item}, nil
	}
	return undoSel{}, fmt.Errorf("what goes back: everything, %s, or one of them with its ID or path (n8n/<id>, files/<path>)", strings.Join(parts, ", "))
}

// selWords name what goes back: "your files and n8n", "the workflow
// Triage".
func (a *App) selWords(b backup.About, sel undoSel) string {
	if sel.item == "" {
		var words []string
		for _, p := range sel.parts {
			words = append(words, partWords[p])
		}
		return andList(words)
	}
	kind, rest, _ := strings.Cut(sel.item, "/")
	switch kind {
	case partN8n:
		return "the workflow " + itemName(b, sel.item, strings.TrimSuffix(rest, ".json"))
	case partLangflow:
		return "the flow " + itemName(b, sel.item, strings.TrimSuffix(rest, ".json"))
	}
	return "the file " + rest
}

// andList joins words: "a", "a and b", "a, b and c".
func andList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// bringBack brings sel of the moment b back, after it saved how it is now.
func (a *App) bringBack(ctx context.Context, u *undoing, b backup.About, sel undoSel) error {
	if sel.apps() {
		if err := a.appsReady(ctx, u); err != nil {
			return fmt.Errorf("%w. Nothing changed", err)
		}
	}
	fmt.Fprintln(a.Err, "  Saving how it is now …")
	now, err := a.save(ctx, u, backup.Undo, false)
	if err == nil {
		err = covers(now, sel)
	}
	if err != nil {
		return fmt.Errorf("kingo changed nothing, because it could not save how it is now first: %w", err)
	}
	before := fmt.Sprintf("How it was before: kingo undo, then %s (%s)", a.day(now.When), whyWords[now.Why])
	if sel.apps() {
		unlock, err := fsx.Lock(a.Places.AppsLock())
		if err != nil {
			return err
		}
		defer unlock()
	}
	var done []string
	failed := func(what string, err error) error {
		if len(done) > 0 {
			return fmt.Errorf("%s did not come back: %w. Back already: %s. %s", what, err, andList(done), before)
		}
		return fmt.Errorf("%s did not come back: %w. %s", what, err, before)
	}
	open := func(part string) func() (io.ReadCloser, error) {
		return func() (io.ReadCloser, error) { return b.Open(part) }
	}
	for _, p := range sel.parts {
		if p == partFiles {
			if _, err := project.Back(u.p.Dir, open(backup.Files), "", u.outOfGit...); err != nil {
				return failed(partWords[p], err)
			}
		} else if err := a.restoreDatabase(ctx, u, b, p); err != nil {
			return failed(partWords[p], err)
		}
		done = append(done, partWords[p])
	}
	if sel.item != "" {
		if err := a.restoreItem(ctx, u, b, sel.item, open); err != nil {
			return failed(a.selWords(b, sel), err)
		}
	}
	fmt.Fprintf(a.Out, "✓ Back as it was %s: %s.\n  %s\n", a.day(b.When), a.selWords(b, sel), before)
	if slices.Contains(sel.parts, partN8n) {
		fmt.Fprintln(a.Out, "  Your login for n8n: kingo apps, then n8n, then Show the login.")
	}
	return nil
}

// covers says whether the backup now holds what sel changes, so that the
// undo can be undone.
func covers(now backup.About, sel undoSel) error {
	need := map[string]string{}
	for _, p := range sel.parts {
		if p == partFiles {
			need[backup.Files] = "your files"
		} else {
			need[backup.Database(p)] = "the database " + p
		}
	}
	if kind, _, _ := strings.Cut(sel.item, "/"); kind == partFiles {
		need[backup.Files] = "your files"
	} else if kind != "" {
		need[backup.Database(kind)] = "the database " + kind
	}
	for part, what := range need {
		if now.Parts[part] == "" {
			return fmt.Errorf("it lacks %s: %s", what, strings.Join(now.Missing, "; "))
		}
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

// restoreItem puts one workflow, flow or file of b back.
func (a *App) restoreItem(ctx context.Context, u *undoing, b backup.About, item string, open func(string) func() (io.ReadCloser, error)) error {
	kind, rest, _ := strings.Cut(item, "/")
	if kind == partFiles {
		_, err := project.Back(u.p.Dir, open(backup.Files), rest)
		return err
	}
	r, err := b.Open(item)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(r, 512<<20))
	r.Close()
	if err != nil {
		return err
	}
	if kind == partN8n {
		return u.m.PutWorkflow(ctx, *u.c, raw)
	}
	return u.m.PutFlow(ctx, *u.c, raw)
}

// The parts the beginning can start anew, besides everything.
var anewWords = map[string]struct{ label, goes string }{
	"n8n":         {"n8n", "an empty n8n: your workflows and credentials go"},
	"langflow":    {"Langflow", "an empty Langflow: your flows go"},
	"course-data": {"course data", "classroom as the course brings it: what workflows wrote there goes"},
	"everything":  {"everything", "all of these; your files stay"},
}

// beginAgain starts parts of the apps anew, as at the course's start:
// part, or the one the student picks (ask), after the student typed its
// name.
func (a *App) beginAgain(ctx context.Context, u *undoing, part string, ask bool) error {
	if !u.hasApps() {
		return fmt.Errorf("the course %s has no apps, so there is nothing to start anew. Your files go back with: kingo undo", u.p.Course)
	}
	if u.c == nil {
		return errors.New(upper(u.noApps))
	}
	files, err := apps.DataFiles(u.c.Data)
	if err != nil {
		return err
	}
	// kingo course build let only parts the course has into [reset]
	parts := u.spec.ResetParts(len(files) > 0)
	if ask {
		var menu []choice
		for _, p := range append(slices.Clone(parts), "everything") {
			menu = append(menu, choice{fmt.Sprintf("%-12s %s", anewWords[p].label, anewWords[p].goes), p})
		}
		if part, err = a.choose("Start what anew?  (↑ ↓ Enter, Esc to leave)", menu); err != nil {
			return err
		}
		typed, err := a.askText(fmt.Sprintf("Type %s to start %s anew. kingo saves how it is now first; kingo undo brings it back.", part, anewWords[part].label), "Enter changes nothing", nil)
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
		todo = nil
		for _, app := range u.c.Apps() { // as they start
			if app.Name != "postgres" {
				todo = append(todo, app.Name)
			}
		}
		if len(files) > 0 {
			todo = append(todo, course.DataFolder)
		}
	case !slices.Contains(parts, part):
		return fmt.Errorf("what starts anew: %s or everything", strings.Join(parts, ", "))
	}
	return a.startAnew(ctx, u, todo, backup.Undo)
}

// startAnew starts the parts todo anew, after it saved how they are now
// (why: the occasion of that backup).
func (a *App) startAnew(ctx context.Context, u *undoing, todo []string, why string) error {
	if err := a.appsReady(ctx, u); err != nil {
		return fmt.Errorf("%w. Nothing changed", err)
	}
	fmt.Fprintln(a.Err, "  Saving how it is now …")
	now, err := a.save(ctx, u, why, false)
	if err == nil {
		var dbs []string
		for _, p := range todo {
			dbs = append(dbs, cmp.Or(map[string]string{course.DataFolder: partClassroom}[p], p))
		}
		err = covers(now, undoSel{parts: dbs})
	}
	if err != nil {
		return fmt.Errorf("kingo changed nothing, because it could not save how it is now first: %w", err)
	}
	before := fmt.Sprintf("How it was before: kingo undo, then %s (%s)", a.day(now.When), whyWords[now.Why])
	unlock, err := fsx.Lock(a.Places.AppsLock())
	if err != nil {
		return err
	}
	defer unlock()
	var done []string
	for _, p := range todo {
		if err := u.m.StartAnew(ctx, *u.c, p); err != nil {
			if len(done) > 0 {
				return fmt.Errorf("%s did not start anew: %w. Anew already: %s. %s", anewWords[p].label, err, andList(done), before)
			}
			return fmt.Errorf("%s did not start anew: %w. %s", anewWords[p].label, err, before)
		}
		done = append(done, anewWords[p].label)
	}
	fmt.Fprintf(a.Out, "✓ Anew, as at the course's start: %s. Your files stayed.\n  %s\n", andList(done), before)
	if slices.Contains(todo, partN8n) {
		fmt.Fprintln(a.Out, "  Your new login for n8n: kingo apps, then n8n, then Show the login.")
	}
	return nil
}
