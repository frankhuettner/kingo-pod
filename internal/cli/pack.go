package cli

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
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
	p, err := a.wantProject(want, "kingo pod packs a project. Go to its folder, or name it: kp projects pack <folder>")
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
			return fmt.Errorf("%w. kingo pod packs nothing without them: your workflows and flows belong in it", err)
		}
		for _, app := range apps.ItemApps {
			if !slices.Contains(u.c.On, app) {
				continue
			}
			if items[app], err = u.m.Items(ctx, *u.c, app); err != nil {
				return fmt.Errorf("%s: %w", partWords[app], err)
			}
		}
	}

	dest := a.packPlace(p)
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".kp-pack-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone once renamed
	defer tmp.Close()
	now := a.Now()
	w, err := packed.Create(tmp, packed.About{Project: p.Name, Course: p.Course, CourseVersion: p.CourseVersion,
		Apps: courseFrom(u), Kingo: version.Version, When: now.UTC()})
	if err != nil {
		return err
	}
	// kingo packs nothing that holds a key it knows (Skizze: "packt nicht,
	// wenn ein Key darin steht, den kingo kennt")
	secrets := a.knownSecrets(p)
	var leaks []string
	root, err := os.OpenRoot(p.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	nFiles := 0
	for _, f := range snap.Files { // what git holds: not kingo's own files
		if packed.IsItem(f.Path) {
			return fmt.Errorf("the project has a file %s, where a packed file holds a workflow or flow. Move it, then pack again", f.Path)
		}
		data, err := root.ReadFile(f.Path)
		if err != nil {
			return err
		}
		if name := packed.Holds(data, secrets); name != "" {
			leaks = append(leaks, f.Path+" holds "+name)
		}
		if err := w.File(f.Path, f.Exec, now, bytes.NewReader(data)); err != nil {
			return err
		}
		nFiles++
	}
	for _, app := range apps.ItemApps {
		for _, id := range slices.Sorted(maps.Keys(items[app])) {
			raw := items[app][id]
			if name := packed.Holds(raw, secrets); name != "" {
				leaks = append(leaks, fmt.Sprintf("the %s %s holds %s", apps.ItemWord(app), nameOf(raw, id), name))
			}
			if err := w.Item(app, id, now, raw); err != nil {
				return err
			}
		}
	}
	if len(leaks) > 0 {
		return fmt.Errorf("kingo pod packed nothing, because a key it knows is in it: %s. Take the key out (in n8n and Langflow: a credential or variable holds it), then pack again",
			strings.Join(leaks[:min(len(leaks), 5)], "; "))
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
	fmt.Fprintf(a.Out, "✓ Packed %s into %s: %s.\n", p.Name, a.short(dest), packedWords(nFiles, len(items["n8n"]), len(items["langflow"])))
	for _, f := range snap.LeftOut {
		fmt.Fprintf(a.Err, "! Not in it: %s, which has over %d MB, as in git.\n", f, project.MaxFile>>20)
	}
	fmt.Fprintf(a.Out, "  To load it into a project of %s: kp projects load %s\n", cmp.Or(p.Course, "no course"), quoteArg(a.short(dest)))
	return nil
}

// courseFrom is the set of the apps' versions of u's course, if it has apps.
func courseFrom(u *undoing) string {
	if u.hasApps() {
		return u.spec.Apps.From
	}
	return ""
}

// packPlace is where the packed file of p goes: the student's Downloads,
// where people look for a file to hand in; the home without one. A name
// taken gets a number.
func (a *App) packPlace(p *project.Project) string {
	dir := filepath.Join(a.Places.Home, "Downloads")
	if !isDir(dir) {
		dir = a.Places.Home
	}
	return fsx.FreeName(dir, strings.TrimSuffix(packed.Name(p.Name, a.Now()), ".zip"), ".zip")
}

// knownSecrets are the keys and passwords kingo knows, by what they are:
// the student's keys, and the apps' of p's course (the agent's keys among
// them, plan of 4c: "Pack into one file muss auch auf diese Keys prüfen").
func (a *App) knownSecrets(p *project.Project) map[string]string {
	out := map[string]string{}
	if f, _, err := a.loadKeys(); err == nil {
		for _, k := range f.Keys {
			out["your key "+k.Name] = k.Value
		}
	}
	if p.Course == "" {
		return out
	}
	if sec, err := apps.LoadSecrets(a.Places.AppsSecrets(p.Course)); err == nil {
		maps.Copy(out, sec.Named())
	}
	return out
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
	p, err := a.wantProject(want, "kingo pod loads a packed file into a project. Go to its folder, or name it: kp projects load <file> <folder>")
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
		return fmt.Errorf("%s: %w", a.short(a.full(file)), err)
	}
	if pk.About.Course != p.Course {
		return fmt.Errorf("%s is a project of %s; %s is of %s. Load it into a project of the same course",
			a.short(a.full(file)), cmp.Or(pk.About.Course, "no course"), p.Name, cmp.Or(p.Course, "no course"))
	}
	u := a.undoingFor(p)
	sel := undoSel{parts: []string{partFiles}}
	for _, app := range apps.ItemApps {
		if len(pk.Items[app]) == 0 {
			continue
		}
		if !u.hasApps() || !slices.Contains(u.spec.Apps.On, app) {
			return fmt.Errorf("it holds %ss of %s, and the course %s has no %s", apps.ItemWord(app), partWords[app], p.Course, partWords[app])
		}
		sel.parts = append(sel.parts, app)
	}
	if u.hasApps() && newerSet(pk.About.Apps, u.spec.Apps.From) {
		return fmt.Errorf("it comes from newer versions of the apps (those of kingo pod %s), and n8n and Langflow cannot load into older ones. Update first: kp update", pk.About.Apps)
	}

	before := "How it was before: in git, in the commit before the load"
	unlock := func() {}
	if p.Course != "" {
		if before, unlock, err = a.saveFirst(ctx, u, sel, backup.Load, ""); err != nil {
			return err
		}
	} else {
		a.commit(p.Dir, "kingo pod: before loading "+filepath.Base(file), u.outOfGit...)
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
		return fmt.Errorf("your files did not all come in: %w. %s", err, before)
	}
	var failed []string
	for _, app := range apps.ItemApps {
		var raws [][]byte
		for _, e := range pk.Items[app] {
			raw, err := e.Read()
			if err != nil {
				failed = append(failed, fmt.Sprintf("the %s %s: %v", apps.ItemWord(app), nameOf(raw, e.Name), err))
				continue
			}
			raws = append(raws, raw)
		}
		if len(raws) == 0 {
			continue
		}
		// all at once: n8n starts its command line once for them
		if err := u.m.PutItems(ctx, *u.c, app, raws); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", partWords[app], err))
		}
	}
	fmt.Fprintf(a.Out, "✓ Loaded %s into %s: %s.\n", filepath.Base(file), p.Name, packedWords(len(taken.Wrote), len(pk.Items["n8n"]), len(pk.Items["langflow"])))
	if len(taken.Saved) > 0 {
		fmt.Fprintf(a.Out, "  Your own version of %s is in %s/.\n", count(len(taken.Saved), "file"), taken.Dir)
	}
	fmt.Fprintf(a.Out, "  %s\n", before)
	if len(failed) > 0 {
		return fmt.Errorf("not loaded: %s", strings.Join(failed, "; "))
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
