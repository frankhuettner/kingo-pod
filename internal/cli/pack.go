package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/packed"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// "Pack into one file" and "Load a packed file" in kingo projects (plan of
// step 4, part 4h; Skizze, "Teilen und abgeben", Runden 34 and 35): the
// project's files, workflows and flows in one file, for handing in, for
// the team and for a new laptop.

// packProject packs the project want (see pick) into one file in the
// student's Downloads.
func (a *App) packProject(ctx context.Context, want string) error {
	p, err := a.wantProject(want, "kingo-pod can only pack a project. Go to its folder, or name it: kp projects pack <folder>")
	if err != nil {
		return err
	}
	u := a.undoingFor(p)
	snap, err := project.Files(p.Dir, u.outOfGit...)
	if err != nil {
		return err
	}
	items := map[string]map[string][]byte{} // app → ID → as its API gave it
	if u.hasApps() {
		if err := a.appsReady(ctx, u); err != nil {
			return fmt.Errorf("%w. kingo-pod packs nothing without the apps, because your workflows and flows belong in the packed file", err)
		}
		for _, app := range apps.ItemApps {
			if !slices.Contains(u.c.On, app) {
				continue
			}
			if items[app], err = u.m.Items(ctx, *u.c, app); err != nil {
				return fmt.Errorf("kingo-pod could not get the %ss of %s: %w", apps.ItemWord(app), partWords[app], err)
			}
		}
	}

	tmp, dest, err := a.packTemp(p)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone once renamed
	defer tmp.Close()
	// Ctrl-C, or a terminal closed, while kingo-pod writes: it stops after
	// the file at hand and leaves no unfinished file behind (part 7m)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	packStarted()
	now := a.Now()
	w, err := packed.Create(tmp, packed.About{Project: p.Name, Course: p.Course, CourseVersion: p.CourseVersion,
		Apps: courseFrom(u), Kingo: version.Version, When: now.UTC()})
	if err != nil {
		return err
	}
	// kingo packs nothing that holds a key it knows (Skizze: "packt nicht,
	// wenn ein Key darin steht, den kingo kennt")
	secrets, kf := a.knownSecrets(p)
	unchecked := map[string]bool{} // keys that show too little to be looked for
	holds := func(data []byte) string {
		if name := packed.Holds(data, secrets); name != "" {
			return name
		}
		for _, k := range kf.Keys { // a key Touch ID guards: by its mask and slow sum, unopened
			found, checked := kf.FoundIn(k, data)
			if !checked {
				unchecked[k.Name] = true
			}
			if found {
				return fmt.Sprintf("your key %q", k.Name)
			}
		}
		return ""
	}
	var leaks []string
	root, err := os.OpenRoot(p.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	nFiles := 0
	for _, f := range snap.Files { // what git holds: not kingo's own files
		if ctx.Err() != nil {
			return errPackStopped
		}
		if packed.IsItem(f.Path) {
			return fmt.Errorf("the project has a file %s, where a packed file holds a workflow or flow. Move it, then pack again", f.Path)
		}
		data, err := root.ReadFile(f.Path)
		if err != nil {
			return err
		}
		if name := holds(data); name != "" {
			leaks = append(leaks, f.Path+" holds "+name)
		}
		if err := w.File(f.Path, f.Exec, now, bytes.NewReader(data)); err != nil {
			return err
		}
		nFiles++
	}
	for _, app := range apps.ItemApps {
		for _, id := range slices.Sorted(maps.Keys(items[app])) {
			if ctx.Err() != nil {
				return errPackStopped
			}
			raw := items[app][id]
			if name := holds(raw); name != "" {
				leaks = append(leaks, fmt.Sprintf("the %s %s holds %s", apps.ItemWord(app), nameOf(raw, id), name))
			}
			if err := w.Item(app, id, now, raw); err != nil {
				return err
			}
		}
	}
	if len(leaks) > 0 {
		return fmt.Errorf("kingo-pod packed nothing, because the project holds a key that kingo-pod knows: %s. Take the key out, then pack again. In n8n and Langflow, put a key in a credential or a variable instead",
			andList(leaks[:min(len(leaks), 5)]))
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		return err
	}
	where := a.short(dest)
	if filepath.Dir(dest) == a.windowsDownloads() {
		where = "your Windows Downloads folder, as " + filepath.Base(dest)
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod packed %s into %s. The file holds %s.\n", p.Name, where, packedWords(nFiles, len(items["n8n"]), len(items["langflow"])))
	if len(unchecked) > 0 {
		fmt.Fprintf(a.Err, "! kingo-pod could not check whether the file holds your key %s: Touch ID guards it, and it is too short to look for without opening it. Look yourself before you give the file to anyone.\n",
			quotedList(slices.Sorted(maps.Keys(unchecked))))
	}
	for _, f := range snap.LeftOut {
		fmt.Fprintf(a.Err, "! %s is not in the packed file, because it has over %d MB. kingo-pod leaves such big files out of git too.\n", f, project.MaxFile>>20)
	}
	fmt.Fprintf(a.Out, "  To load it into %s, run: kp projects load %s\n", projectOf(p.Course), quoteArg(a.short(dest)))
	return nil
}

// projectOf says which projects belong to course: "a project of the
// course abp-fmba-2027", or "a project without a course" for "".
func projectOf(course string) string {
	if course == "" {
		return "a project without a course"
	}
	return "a project of the course " + course
}

// commitInstead is the way back when kingo-pod could not save how the
// project is now before a load (why), such as with files over
// project.MaxCommit: the project's own git, for a load of files only, once
// git holds all of them (code review of 7o). Not after a stop (Ctrl-C, or
// a backup that took too long), and not when git cannot commit here or
// leaves a file out: then why stays the error, and the load changes
// nothing.
func (a *App) commitInstead(ctx context.Context, p *project.Project, u *undoing, sel undoSel, file string, why error) (before string, err error) {
	var ns notSaved
	if !errors.As(why, &ns) || sel.apps() || ctx.Err() != nil || errors.Is(why, context.Canceled) || errors.Is(why, context.DeadlineExceeded) {
		return "", why
	}
	s, err := project.Save(p.Dir, "kingo-pod: before loading "+filepath.Base(file), a.Now(), u.outOfGit...)
	switch {
	case err != nil:
		return "", fmt.Errorf("%w. Nor could it commit them in git: %v", why, err)
	case s.Why != "":
		return "", fmt.Errorf("%w. Nor could it commit them in git, because %s", why, s.Why)
	case len(s.LeftOut) > 0:
		return "", fmt.Errorf("%w. Nor does git hold %s, with over %d MB", why, strings.Join(s.LeftOut, ", "), project.MaxFile>>20)
	case s.Hash == "": // nothing changed since the last commit
		fmt.Fprintf(a.Err, "! kingo-pod could not save how your project is now: %v. git holds your files as they are, in its last commit.\n", ns.cause)
		return "Your files as they were before are in git, in its last commit", nil
	}
	fmt.Fprintf(a.Err, "! kingo-pod could not save how your project is now: %v. It committed your files in git before the load instead.\n", ns.cause)
	return "Your files as they were before are in git, in the commit before the load", nil
}

// courseFrom is the set of the apps' versions of u's course, if it has apps.
func courseFrom(u *undoing) string {
	if u.hasApps() {
		return u.spec.Apps.From
	}
	return ""
}

// packStarted runs once the unfinished file is there: the test of a stop
// stops the packing there.
var packStarted = func() {}

// errPackStopped: the student stopped the packing.
var errPackStopped = errors.New("you stopped the packing, so kingo-pod packed nothing")

// packTemp makes the file the packing writes, and dest, the name it gets
// once it is whole. It goes where people look for a file to hand in: under
// WSL Windows' Downloads, where a Windows student looks (part 7m), else the
// student's Downloads, else the home; when a folder refuses the file
// (rights; Windows' Controlled Folder Access), the next. A name taken gets
// a number. The file says that it is unfinished, for Explorer shows it
// while kingo-pod writes, and after a kill.
func (a *App) packTemp(p *project.Project) (tmp *os.File, dest string, err error) {
	dirs := []string{a.windowsDownloads(), filepath.Join(a.Places.Home, "Downloads"), a.Places.Home}
	base := strings.TrimSuffix(packed.Name(p.Name, a.Now()), ".zip")
	for _, dir := range dirs {
		if dir == "" || !isDir(dir) {
			continue
		}
		dest = fsx.FreeName(dir, base, ".zip")
		if tmp, err = os.CreateTemp(dir, filepath.Base(dest)+".unfinished-*"); err == nil {
			return tmp, dest, nil
		}
	}
	return nil, "", cmp.Or(err, errors.New("kingo-pod found no folder for the packed file"))
}

// knownSecrets are the keys and passwords kingo knows: the apps' of p's
// course by what they are (the agent's keys among them, plan of 4c: "Pack
// into one file muss auch auf diese Keys prüfen"), and the student's keys,
// which keys.File.FoundIn finds, also those Touch ID guards.
func (a *App) knownSecrets(p *project.Project) (map[string]string, *keys.File) {
	out := map[string]string{}
	f, _, err := a.loadKeys()
	if err != nil {
		f = &keys.File{}
	}
	if p.Course != "" {
		if sec, err := apps.LoadSecrets(a.Places.AppsSecrets(p.Course)); err == nil {
			maps.Copy(out, sec.Named())
		}
	}
	return out, f
}

// packedWords say what a packed file holds: "12 files, 2 workflows and 1
// flow".
func packedWords(files, workflows, flows int) string {
	words := []string{count(files, "file")}
	if workflows > 0 {
		words = append(words, count(workflows, "workflow"))
	}
	if flows > 0 {
		words = append(words, count(flows, "flow"))
	}
	return andList(words)
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// nameOf is the name a workflow or flow has in raw, with its ID.
func nameOf(raw []byte, id string) string { return namedID(bytes.NewReader(raw), id) }

// loadPacked loads the packed file into the project want: first a backup
// (or, without a course, a commit), then the files, the workflows and the
// flows, with their IDs.
func (a *App) loadPacked(ctx context.Context, file, want string) error {
	p, err := a.wantProject(want, "kingo-pod can only load a packed file into a project. Go to its folder, or name it: kp projects load <file> <folder>")
	if err != nil {
		return err
	}
	f, err := os.Open(a.full(file))
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	pk, err := packed.Read(f, fi.Size())
	if err != nil {
		return fmt.Errorf("kingo-pod cannot load %s: %w", a.short(a.full(file)), err)
	}
	if pk.About.Course != p.Course {
		return fmt.Errorf("%s comes from %s, but %s is %s. Load it into a project of the same course",
			a.short(a.full(file)), projectOf(pk.About.Course), p.Name, projectOf(p.Course))
	}
	u := a.undoingFor(p)
	sel := undoSel{parts: []string{partFiles}}
	for _, app := range apps.ItemApps {
		if len(pk.Items[app]) == 0 {
			continue
		}
		if !u.hasApps() || !slices.Contains(u.spec.Apps.On, app) {
			return fmt.Errorf("the packed file holds %ss of %s, but the course %s has no %s", apps.ItemWord(app), partWords[app], p.Course, partWords[app])
		}
		sel.parts = append(sel.parts, app)
	}
	if u.hasApps() && newerSet(pk.About.Apps, u.spec.Apps.From) {
		return fmt.Errorf("the packed file comes from newer versions of the apps, the ones of kingo-pod %s. n8n and Langflow cannot load it into older versions. Update kingo-pod first with: kp update", pk.About.Apps)
	}

	before, unlock, err := a.saveFirst(ctx, u, sel, backup.Load, "")
	if err != nil {
		if before, err = a.commitInstead(ctx, p, u, sel, file, err); err != nil {
			return err
		}
		unlock = func() {}
	}
	defer unlock()

	var in []project.Incoming
	for _, e := range pk.Files {
		in = append(in, project.Incoming{Name: e.Name, Exec: e.Exec, Read: e.Read})
	}
	taken, err := project.Take(p.Dir, in, a.Now())
	for _, n := range taken.Notes {
		fmt.Fprintf(a.Err, "! %s\n", n)
	}
	if err != nil {
		return fmt.Errorf("kingo-pod could not load all the files: %w. %s", err, before)
	}
	var failed []string
	for _, app := range apps.ItemApps {
		var raws [][]byte
		for _, e := range pk.Items[app] {
			raw, err := e.Read()
			if err != nil {
				failed = append(failed, fmt.Sprintf("the %s %s did not load: %v", apps.ItemWord(app), nameOf(raw, e.Name), err))
				continue
			}
			raws = append(raws, raw)
		}
		if len(raws) == 0 {
			continue
		}
		// all at once: n8n starts its command line once for them
		if err := u.m.PutItems(ctx, *u.c, app, raws); err != nil {
			failed = append(failed, fmt.Sprintf("not all %ss went into %s: %v", apps.ItemWord(app), partWords[app], err))
		}
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod loaded %s into %s: %s.\n", filepath.Base(file), p.Name, packedWords(len(taken.Wrote), len(pk.Items["n8n"]), len(pk.Items["langflow"])))
	if len(taken.Saved) > 0 {
		fmt.Fprintf(a.Out, "  kingo-pod kept your own version of %s in %s/.\n", count(len(taken.Saved), "file"), taken.Dir)
	}
	fmt.Fprintf(a.Out, "  %s.\n", before)
	if len(failed) > 0 {
		return errors.New(sentences(failed))
	}
	return nil
}

// firstArg is args[0], or "" without one.
func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
