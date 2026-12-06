package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// installCmd installs a course (plan of step 3, 3e): from the address the
// teacher gives, as the installer's line does, or from a file. There is no
// list of courses (Frank, 3 Dec 2026: "ich möchte eigentlich keine
// bibliothek pflegen"; step 5 had one on huettner.io until then).
func (a *App) installCmd() *cobra.Command {
	var newKey bool
	c := &cobra.Command{
		Use:   "install <address or file>",
		Short: "install a course from its address or from a package file",
		Long: "Installs a course from the address your teacher gave you,\n" +
			"or from a package that you downloaded.\n" +
			"kingo-pod checks the teacher's signature. It asks for the password,\n" +
			"if the course has one, and it makes the course's project.\n" +
			"A course from an address gets its new versions by itself.",
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			_, err := a.installCourse(c.Context(), args[0], newKey)
			return err
		},
	}
	c.Flags().BoolVar(&newKey, "new-key", false, "take a package signed with a new key of your teacher's")
	return c
}

// courseClient is kingo's client for course files: it follows a redirect
// only to an address course.CheckAddress takes. Go follows one from https to
// http by itself.
func (a *App) courseClient() *http.Client {
	c := *a.HTTP
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if _, err := course.CheckAddress(req.URL.String()); err != nil {
			return fmt.Errorf("the server sends kingo-pod on to another address, and kingo-pod does not take that address. %w", err)
		}
		if len(via) >= 10 {
			return errors.New("the server sent kingo-pod on to other addresses 10 times, so kingo-pod stopped")
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
	return &c
}

// courseFile is the course file src names: an address kingo downloads
// (addr is then that address), or a file on this laptop. done removes a
// download. A file at an address that holds the version kingo has (its
// head says so) kingo does not download: kingo update asks each time.
// That gives a *haveError.
func (a *App) courseFile(ctx context.Context, src string, list *course.Installs) (file, addr string, done func(), err error) {
	if !strings.Contains(src, "://") {
		file = a.full(src)
		if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() {
			return "", "", nil, fmt.Errorf("%s is no file. Name the course package, or the address your teacher gave you (https://…)", src)
		}
		return file, "", func() {}, nil
	}
	if addr, err = course.CheckAddress(src); err != nil {
		return "", "", nil, err
	}
	fmt.Fprintf(a.Err, "kingo-pod is downloading the course from %s …\n", addr)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	quiet := time.AfterFunc(time.Minute, cancel) // as fetch.Save: a Wi-Fi that hangs
	ans, err := a.askFile(ctx, addr, nil)
	if !quiet.Stop() && err != nil {
		err = errors.New("the server sent nothing for a minute")
	}
	switch {
	case err != nil:
		return "", "", nil, fmt.Errorf("kingo-pod cannot download the course: %w", err)
	case ans.status == http.StatusNotFound:
		return "", "", nil, errors.New("kingo-pod cannot download the course. The server answered with the error 404: there is no file at this address. Check the address with your teacher")
	case ans.status != http.StatusOK:
		return "", "", nil, fmt.Errorf("kingo-pod cannot download the course. The server answered with the error %d", ans.status)
	}
	defer ans.body.Close()
	h := ans.head
	if ans.headErr != nil {
		return "", "", nil, ans.headErr
	}
	if in := list.Find(h.Course); in != nil && h.Public == in.Public && h.Version == in.Version && h.SHA256 == in.SHA256 {
		return "", addr, nil, &haveError{h.Course, h.Version}
	}
	file, err = fetch.SaveFrom(io.MultiReader(bytes.NewReader(ans.start), ans.body), cancel, "course", a.Places.CourseDownloads())
	if err != nil {
		return "", "", nil, err
	}
	return file, addr, func() { os.Remove(file) }, nil
}

// haveError: the file holds the version of the course kingo has.
type haveError struct{ name, version string }

func (e *haveError) Error() string {
	return "version " + e.version + " of the course " + e.name + " is installed already"
}

// installCourse is kingo install: the course, then its project with its
// keys (plan of step 3, "Installieren"). src is an address or a file.
func (a *App) installCourse(ctx context.Context, src string, newKey bool) (*project.Project, error) {
	name, spec, newData, err := a.install(ctx, src, newKey, "")
	if err != nil || spec == nil {
		return nil, err
	}
	return a.courseProject(ctx, name, spec, newData)
}

// install puts the course in src where kingo keeps courses: it checks the
// file, the first time shows the teacher's key, which kingo remembers,
// asks for the password, unpacks it and shows what it is. A course kingo
// has already gets the file's version if it is newer, never an older one.
// It returns the course's name and kingo-course.toml (nil: the student
// said no), and whether a new version brings other course data. only is
// the name kp update expects at a course's address; "": any (kp install).
func (a *App) install(ctx context.Context, src string, newKey bool, only string) (string, *course.Spec, bool, error) {
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return "", nil, false, err
	}
	file, addr, done, err := a.courseFile(ctx, src, list)
	var have *haveError
	if errors.As(err, &have) {
		name, spec, err := a.haveCourse(have.name, have.version)
		return name, spec, false, err
	}
	if err != nil {
		return "", nil, false, err
	}
	defer done()
	f, err := os.Open(file)
	if err != nil {
		return "", nil, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", nil, false, err
	}
	head, err := course.PeekHead(f)
	if err != nil {
		return "", nil, false, err
	}
	name := head.Course
	if only != "" && name != only {
		// kp update never installs another course by itself, nor asks to
		// with Yes marked (code review of part 7l)
		return "", nil, false, fmt.Errorf("the address of the course %s holds another course now, %s. kingo-pod takes only %s from there. Tell your teacher", only, name, only)
	}
	// one kingo at a time changes a course: kc may be putting in a new
	// version now (code review of step 3)
	unlock, err := a.lockCourse(name)
	if err != nil {
		return "", nil, false, err
	}
	defer unlock()
	if list, err = course.LoadInstalls(a.Places.CoursesFile()); err != nil {
		return "", nil, false, err
	}
	var prev *course.Install // a copy: list.Put replaces the entry
	if p := list.Find(name); p != nil {
		c := *p
		prev = &c
	}
	want := course.Want{Course: name}
	if prev != nil {
		if !newKey && head.Public != prev.Public {
			return "", nil, false, fmt.Errorf("this package of %s is signed with another key than the one kingo-pod knows. "+
				"The package has the key %s, and kingo-pod knows the key %s. "+
				"Take the package only if your teacher told you about a new key. Then run: kp install %s --new-key",
				name, course.FingerprintOf(head.Public), course.FingerprintOf(prev.Public), quoteArg(src))
		}
		if pub, err := decodeKey(prev.Public); err == nil && !newKey {
			want.Public = pub
		}
		want.After, want.AfterSHA256 = prev.Version, prev.SHA256
	}
	cf, err := course.Check(f, fi.Size(), want)
	if errors.Is(err, course.ErrHave) {
		unlock()
		name, spec, err := a.haveCourse(name, head.Version)
		return name, spec, false, err
	}
	if err != nil {
		return "", nil, false, err
	}
	switch {
	case prev == nil:
		fmt.Fprintf(a.Out, "The course %s carries a signature. Its fingerprint is %s.\n"+
			"If your teacher shared a fingerprint, compare the two. If they are the same, the package comes from your teacher.\n"+
			"kingo-pod remembers the signature. It takes new versions of the course only with the same signature.\n", name, course.Fingerprint(cf.Key))
	case cf.Public != prev.Public:
		if !a.interactive() {
			return "", nil, false, fmt.Errorf("kingo-pod needs your yes for the new key, and it can ask for it only in a terminal. Run this in a terminal: kp install %s --new-key", quoteArg(src))
		}
		yes, err := a.confirmWith(fmt.Sprintf("Take the new key of %s?", name),
			fmt.Sprintf("The package is signed with the key %s. Until now, %s came with the key %s. Say yes only if your teacher told you about a new key.",
				course.Fingerprint(cf.Key), name, course.FingerprintOf(prev.Public)))
		if err != nil {
			return "", nil, false, err
		}
		if !yes {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return "", nil, false, nil
		}
	}

	dir := filepath.Join(a.Places.Course(name), cf.Version)
	oldDir := "" // the version there is, until the new one takes its place
	var was course.Spec
	if old, err := course.Installed(a.Places.Courses(), name); err == nil && old != nil && prev != nil {
		oldDir, was = old.Dir, old.Spec
	}
	password, up, err := a.unpackCourse(cf, dir, prev)
	if err != nil {
		return "", nil, false, err
	}
	spec := up.Spec
	fmt.Fprintf(a.Out, "\nYou are about to install the course \"%s\", version %s.\n", spec.Title, spec.Version)
	if addr != "" {
		fmt.Fprintf(a.Out, "It comes from %s.\n", addr)
	} else {
		fmt.Fprintf(a.Out, "It comes from the file %s. A course from a package file gets no new versions by itself.\n", a.short(file))
	}
	// what it brings, before the yes (Skizze, Runde 25: "Vor der
	// Installation zeigt kingo die Adresse, die Apps und was die Sandbox
	// öffnet")
	if spec.HasApps() {
		var labels []string
		for _, app := range specApps(name, &spec).Apps() {
			if app.With == "" { // n8n's runner is part of n8n for the student
				labels = append(labels, app.Label)
			}
		}
		fmt.Fprintf(a.Out, "The course uses the apps %s. kingo-pod downloads them next and runs them in Podman. The first download is a few GB.\n", andList(labels))
	}
	if len(spec.Keys) > 0 {
		var kinds []string
		for _, kind := range slices.Sorted(maps.Keys(spec.Keys)) {
			kinds = append(kinds, keys.KindName(kind))
		}
		fmt.Fprintf(a.Out, "The course needs a key for %s.\n", andList(kinds))
	}
	fmt.Fprintln(a.Out, "The course opens nothing outside its project folder.")
	news, err := commandNews(was, oldDir, spec, dir)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, false, err
	}
	a.sayCommands(&spec, prev == nil, news)
	fmt.Fprintln(a.Out)
	if prev == nil && a.interactive() {
		yes, err := a.confirmAsked(fmt.Sprintf("Install %s?", name), "")
		if err != nil || !yes {
			os.RemoveAll(dir)
			if err == nil {
				fmt.Fprintln(a.Out, "Nothing changed. To install the course later: kp install "+quoteArg(cmp.Or(addr, src)))
			}
			return "", nil, false, err
		}
	}
	// password is "" for a file without one
	in := course.Install{Name: name, Address: addr, Public: cf.Public, Password: password, Version: cf.Version, SHA256: cf.SHA256, Added: a.Now().UTC()}
	if prev != nil {
		in.Added = prev.Added
		if in.Address == "" {
			in.Address = prev.Address // a file of a course from an address: its updates still come
		} // another address: the file is signed all the same, so its updates come from there now
	}
	list.Put(in)
	if err := list.Save(a.Places.CoursesFile()); err != nil {
		os.RemoveAll(dir)
		return "", nil, false, err
	}
	newData, err := dataChanged(oldDir, dir) // before Prune takes the old version
	fsx.Prune(a.Places.Course(name), cf.Version)
	a.noteTaken(name, cf.Version)
	if err != nil {
		return "", nil, false, err
	}
	if prev != nil {
		fmt.Fprintf(a.Out, "✓ kingo-pod installed version %s of the course %s. You had version %s.\n  What is new: %s\n", spec.Version, name, prev.Version, spec.Changes)
	}
	return name, &spec, newData, nil
}

// haveCourse is install for a file of the version kingo has: nothing new
// (its project may still lack a key).
func (a *App) haveCourse(name, v string) (string, *course.Spec, error) {
	fmt.Fprintf(a.Out, "✓ Version %s of the course %s is installed already.\n", v, name)
	if unlock, err := a.lockCourse(name); err == nil {
		a.noteTaken(name, v)
		unlock()
	}
	in, err := course.Installed(a.Places.Courses(), name)
	if err != nil || in == nil {
		why := ""
		if err != nil {
			why = fmt.Sprintf(" The error was: %v.", err)
		}
		return "", nil, fmt.Errorf("kingo-pod knows version %s of the course %s, but it cannot read the course on this laptop.%s Remove the course from kingo-pod's courses, then install it again", v, name, why)
	}
	return name, &in.Spec, nil
}

// lockCourse waits while another kingo changes the course name (kc holds
// the lock while it asks for a new version and puts it in).
func (a *App) lockCourse(name string) (unlock func(), err error) {
	return fsx.Lock(a.Places.CourseLock(name))
}

// unpackCourse unpacks cf into dir, with the password kingo has for it,
// else one the student gives: three tries, from the terminal or, without
// one, a line each from the input. No password: kingo stops.
func (a *App) unpackCourse(cf *course.File, dir string, prev *course.Install) (string, *course.Unpacked, error) {
	password := ""
	kept := cf.Encrypted && prev != nil && prev.Password != ""
	if kept {
		password = prev.Password
	}
	for try := 0; ; try++ {
		if cf.Encrypted && password == "" {
			p, err := a.askSecret(fmt.Sprintf("Type the password of %s. Your teacher gave it to you", cf.Course))
			if err != nil {
				return "", nil, fmt.Errorf("%s has a password, and kingo-pod got none. Run kp install in a terminal, and kingo-pod asks you for the password there", cf.Course)
			}
			password = p
		}
		var up *course.Unpacked
		err := fsx.ReplaceDir(dir, func(tmp string) error {
			var err error
			up, err = cf.Unpack(tmp, password)
			return err
		})
		switch {
		case err == nil:
			return password, up, nil
		case !errors.Is(err, course.ErrPassword):
			return "", nil, err
		case kept:
			fmt.Fprintf(a.Err, "! %s has a new password. Ask your teacher for it.\n", cf.Course)
			kept, try = false, -1
		case try == 2:
			return "", nil, fmt.Errorf("that is not the password of %s either. Ask your teacher for it, then install the course again", cf.Course)
		default:
			fmt.Fprintln(a.Err, "! That password does not open the course. Try again.")
		}
		password = ""
	}
}

// courseProject is the project of the course name: the one there is, or
// a new one, with the keys the course needs (plan of step 3,
// "Installieren", 4, 6 and 7).
func (a *App) courseProject(ctx context.Context, name string, spec *course.Spec, newData bool) (*project.Project, error) {
	l, err := a.loadProjects()
	if err != nil {
		return nil, err
	}
	if p := l.ByCourse(name); p != nil {
		// keys of kinds the course did not need before
		lacks := &course.Spec{Keys: map[string]course.Use{}}
		for kind, use := range spec.Keys {
			if p.Keys[kind] == "" {
				lacks.Keys[kind] = use
			}
		}
		if len(lacks.Keys) > 0 {
			given, err := a.courseKeys(ctx, lacks)
			if err != nil {
				return nil, err
			}
			for _, k := range given {
				giveKey(p, k)
			}
			if err := a.saveProjects(l); err != nil {
				return nil, err
			}
		}
		fmt.Fprintf(a.Out, "✓ Your project for %s is in %s. The next time you start kpc, it puts the course's new files into the project.\n", name, a.short(p.Dir))
		a.getApps(ctx, p)
		if newData {
			a.offerData(ctx, p)
		}
		return p, nil
	}
	where := "~/" + name
	if a.interactive() {
		v, err := a.askText("Where should the course's project be?", where, nil)
		if err != nil {
			return nil, err
		}
		if v != "" {
			where = v
		}
	}
	res, err := a.newFolder(a.full(where), where)
	if err != nil {
		return nil, err
	}
	given, err := a.courseKeys(ctx, spec)
	if err != nil {
		return nil, err
	}
	p, moved := l.Find(res.Dir, a.Places.Home)
	hadNone := p != nil && p.Course == "" // a project without a course gets one
	switch {
	case p != nil && p.Course != "" && p.Course != name:
		return nil, fmt.Errorf("%s is the project of the course %s. Run kp install again and choose another folder for %s", a.short(p.Dir), p.Course, name)
	case p != nil:
		if moved {
			fmt.Fprintf(a.Err, "kingo-pod found the project %s in its new folder, %s.\n", p.Name, a.short(p.Dir))
		}
		p.Course = name
		if _, err := a.ensure(p); err != nil {
			return nil, err
		}
	default:
		if p, err = a.makeProject(l, projectToMake{dir: res.Dir, course: name}); err != nil {
			return nil, err
		}
	}
	for _, k := range given {
		giveKey(p, k)
	}
	if err := a.saveProjects(l); err != nil {
		return nil, err
	}
	if hadNone {
		a.moveMoments(p)
	}
	a.setLast(p.ID)
	a.getApps(ctx, p)
	fmt.Fprintf(a.Out, "\nOpen it with: kpc %s\n", quoteArg(a.short(p.Dir)))
	return p, nil
}

// moveMoments puts the moments kp undo saved of p, while it had no
// course, among those of its course now, where kp undo finds them (code
// review of 7o). A moment the course has under the same name stays where
// it was, with one line.
func (a *App) moveMoments(p *project.Project) {
	from, err := a.backupsFolder("", p.ID)
	if err != nil {
		return
	}
	left, err := backup.Move(from, a.Places.Backups(p.Course))
	for _, name := range left {
		fmt.Fprintf(a.Err, "! kingo-pod could not put the saved moment %s with those of the course, which has one of that name. It stays in %s.\n", name, a.short(from))
	}
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not put all the moments that kp undo saved of %s with those of the course: %v. They stay in %s.\n", p.Name, err, a.short(from))
	}
}

// getApps downloads the images of the apps of p's course, if it has any,
// so that kc starts them soon (plan of step 4, part 4d). Without Podman it
// says how to get it; the rest goes on, and kc starts the agent without
// the apps until then.
func (a *App) getApps(ctx context.Context, p *project.Project) {
	c, err := a.projectApps(p)
	if err != nil {
		return
	}
	m, err := a.courseManager(c, true)
	if err != nil {
		fmt.Fprintf(a.Out, "! The apps of %s need Podman, which is not on this laptop. Get Podman with %s. After that, kpc downloads the apps and starts them.\n", c.Name, a.podmanHow())
		return
	}
	// a Mac's machine first: one that stands still cannot say which images
	// it has (code review of step 4)
	m.Say = func(format string, args ...any) { fmt.Fprintf(a.Out, format+"\n", args...) }
	if err := m.Ready(ctx, c); err != nil {
		fmt.Fprintf(a.Err, "! %v. kpc tries again at its next start.\n", err)
		return
	}
	_, missing, err := m.Images(ctx, c)
	if err != nil {
		fmt.Fprintf(a.Err, "! Podman did not answer: %v. kpc gets the apps at its next start.\n", err)
		return
	}
	if len(missing) == 0 {
		return
	}
	fmt.Fprintf(a.Out, "kingo-pod is downloading the apps of %s. The first download is a few GB, and it takes a while …\n", c.Name)
	m.Say = func(format string, args ...any) { fmt.Fprintf(a.Out, "  "+format+"\n", args...) }
	if err := m.Pull(ctx, c); err != nil {
		fmt.Fprintf(a.Err, "! %v. kpc tries again at its next start.\n", err)
		return
	}
	have, _, _ := m.Images(ctx, c)
	fmt.Fprintf(a.Out, "✓ The apps of %s are on this laptop now. Together they take %s.\n  kpc starts them in these versions. Your data in the apps stays.\n", c.Name, size(have, 1e9))
}

// offerData asks whether to load the course's new course data into
// classroom, which holds the old one: what the student's workflows wrote
// there goes, so kingo saves it first (plan of step 4, "Kurs-Ordner":
// "update fragt, bevor es neu lädt, und sichert vorher"). Without a
// classroom yet there is nothing to ask: the apps' first start loads it.
func (a *App) offerData(ctx context.Context, p *project.Project) {
	u := a.undoingFor(p)
	if u.c == nil {
		return
	}
	if _, volumes, err := u.m.Leftovers(ctx, u.c.Name); err != nil || !slices.Contains(volumes, u.c.Volume("postgres")) {
		return
	}
	later := "To load it later, run kp undo and choose the beginning, then course data."
	if !a.interactive() {
		fmt.Fprintf(a.Out, "  The new version brings new course data for classroom. kingo-pod did not load it. %s\n", later)
		return
	}
	yes, err := a.confirmWith("Load the new course data into classroom?",
		"The new data takes the place of the data in classroom now. That includes what your workflows wrote. kingo-pod saves the old data first, and kp undo brings it back.")
	if err != nil || !yes {
		fmt.Fprintln(a.Out, "  "+later)
		return
	}
	if err := a.startAnew(ctx, u, []string{course.DataFolder}, backup.Update); err != nil {
		fmt.Fprintf(a.Err, "! %v\n", upper(err.Error()))
	}
}

// courseKeys are the student's keys for the kinds of key the course needs
// (its [keys]): one of the kind kingo takes with the student's yes,
// several they choose from, none they may paste now (plan of step 3, gap
// 5: "Use it for this course too?"). Without a terminal, kingo takes the
// only one and leaves the rest to later.
func (a *App) courseKeys(ctx context.Context, spec *course.Spec) ([]keys.Key, error) {
	f, checks, err := a.loadKeys()
	if err != nil {
		return nil, err
	}
	var out []keys.Key
	for _, kind := range slices.Sorted(maps.Keys(spec.Keys)) {
		have := f.OfKind(kind)
		what := fmt.Sprintf("The course needs a key for %s.", keys.KindName(kind))
		switch {
		case len(have) == 1 && !a.interactive():
			out = append(out, have[0])
		case len(have) == 1:
			yes, err := a.confirmAsked(fmt.Sprintf("%s Use your key %q?", what, have[0].Name), "")
			if err != nil {
				return nil, err
			}
			if yes {
				out = append(out, have[0])
			}
		case len(have) > 1 && !a.interactive():
			fmt.Fprintf(a.Out, "! %s You have %d such keys. kpc asks you which one to use.\n", what, len(have))
		case len(have) > 1:
			k, err := a.chooseKey(what+" Which of your keys should it use?", have)
			if err != nil {
				return nil, err
			}
			out = append(out, k)
		default:
			name := newKeyName(f, kind)
			later := fmt.Sprintf("kp keys add %q", name)
			if !slices.Contains(keys.Kinds, kind) { // kingo tells the others by their beginning
				later += " --kind " + kind
			}
			if !a.interactive() {
				fmt.Fprintf(a.Out, "! %s Add one with: %s\n", what, later)
				continue
			}
			value, err := a.askSecret(what + " Paste the key here, or press Enter to add it later. The key stays hidden")
			if err != nil {
				return nil, err
			}
			if value == "" {
				fmt.Fprintf(a.Out, "To add the key later, run: %s\n", later)
				continue
			}
			k := keys.Key{Name: name, Kind: kind, Value: value, Added: a.Now()}
			if err := a.saveKey(ctx, f, checks, k, false); err != nil {
				fmt.Fprintf(a.Err, "! %v. Add the key later with: %s\n", err, later)
				continue
			}
			out = append(out, k)
		}
	}
	return out, nil
}

// newKeyName is the name for a new key of kind: "course key" for
// OpenRouter's, as the workbooks call it, else "<kind> key"; with a number
// when the name is taken.
func newKeyName(f *keys.File, kind string) string {
	base := kind + " key"
	if kind == "openrouter" {
		base = "course key"
	}
	name := base
	for i := 2; ; i++ {
		if _, taken := f.Find(name); !taken {
			return name
		}
		name = fmt.Sprintf("%s %d", base, i)
	}
}
