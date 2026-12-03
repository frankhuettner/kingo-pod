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
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// installCmd installs a course (plan of step 3, 3e): by its name in the
// list of courses (step 5, part 5c), from the address the teacher gives,
// as the installer's line does, or from a file. Without one, it shows the
// list.
func (a *App) installCmd() *cobra.Command {
	var newKey bool
	c := &cobra.Command{
		Use:   "install [<name, address or file>]",
		Short: "install a course by its name, from its address (https://…/<course>.kingo) or a file",
		Long: "Installs a course by its name in the list of courses on huettner.io (kingo install\n" +
			"abp-fmba-2027), from the address your teacher gave you, or from a file you downloaded.\n" +
			"kingo checks the teacher's signature, asks for the password if the course has one,\n" +
			"and makes the course's project. A course from an address gets its new versions by itself.\n" +
			"Without a name, kingo shows the list.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			src := firstArg(args)
			if src == "" {
				var err error
				if src, err = a.pickListed(c.Context()); err != nil || src == "" {
					return err
				}
			}
			_, err := a.installCourse(c.Context(), src, newKey)
			return err
		},
	}
	c.Flags().BoolVar(&newKey, "new-key", false, "take a file signed with a new key of your teacher's")
	return c
}

// courseList is the list of courses (course.ListAddress); a test names its
// own on this laptop (KINGO_COURSE_LIST=file:///… or http://127.0.0.1:…).
func (a *App) courseList(ctx context.Context) (course.List, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, _, err := fetch.Open(ctx, a.courseClient(), cmp.Or(a.localEnv("KINGO_COURSE_LIST"), course.ListAddress))
	if err != nil {
		return course.List{}, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return course.List{}, err
	}
	return course.ParseList(data)
}

// courseName reports whether src is the name of a course, which the list
// has: no address, no path, and no file of that name here (a folder of
// that name is often there: the course's project, ~/abp-fmba-2027).
func (a *App) courseName(src string) bool {
	if strings.ContainsAny(src, "/.:\\") || course.CheckName(src) != nil {
		return false
	}
	fi, err := os.Stat(a.full(src))
	return err != nil || !fi.Mode().IsRegular()
}

// listed is the course name in the list, and its address.
func (a *App) listed(ctx context.Context, name string) (*course.Listed, error) {
	l, err := a.courseList(ctx)
	if err != nil {
		return nil, fmt.Errorf("kingo could not read the list of courses: %w. Ask your teacher for the course's address (https://…)", err)
	}
	c := l.Find(name)
	if c == nil {
		return nil, fmt.Errorf("%s is not in the list of courses. Ask your teacher for its address (https://…)", name)
	}
	return c, nil
}

// pickListed is the course the student picks from the list; without a
// terminal kingo shows the list, and the student picks none.
func (a *App) pickListed(ctx context.Context) (string, error) {
	l, err := a.courseList(ctx)
	if err != nil {
		return "", fmt.Errorf("kingo could not read the list of courses: %w. Name the course's address (https://…) or file: kingo install <it>", err)
	}
	if len(l.Courses) == 0 {
		return "", errors.New("the list of courses is empty. Name the course's address (https://…) or file: kingo install <it>")
	}
	names := slices.Sorted(maps.Keys(l.Courses))
	if !a.interactive() {
		fmt.Fprintln(a.Out, "The courses in the list:")
		for _, n := range names {
			fmt.Fprintf(a.Out, "  %-24s %s\n", n, l.Courses[n].Title)
		}
		fmt.Fprintln(a.Out, "Install one: kingo install <its name>")
		return "", nil
	}
	var menu []choice
	for _, n := range names {
		menu = append(menu, choice{n + "  " + l.Courses[n].Title, n})
	}
	return a.choose("Which course?  (/ to search)", menu)
}

// courseAddress checks the address of a course file: https only, and
// without a name before an @ (https://uni.edu@evil.com/ goes to evil.com);
// http only on this laptop, for the tests (plan of step 3, "Adressen").
func courseAddress(s string) (string, error) {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Host == "" || u.Opaque != "" || strings.ContainsFunc(s, unicode.IsControl) || strings.ContainsAny(s, " \\"):
		return "", fmt.Errorf("%q is no address kingo can read. A course's address looks like https://example.edu/abp-fmba-2027.kingo", s)
	case u.User != nil:
		return "", fmt.Errorf("%s has a name and an @ before the server; kingo takes no such address, as it can lead elsewhere than it seems", u.Redacted())
	case u.Scheme == "https":
	case u.Scheme == "http" && onThisLaptop(s, false):
	default:
		return "", fmt.Errorf("%s does not start with https://. kingo gets courses over https only", s)
	}
	return u.String(), nil
}

// courseClient is kingo's client for course files: it follows a redirect
// only to an address courseAddress takes. Go follows one from https to
// http by itself.
func (a *App) courseClient() *http.Client {
	c := *a.HTTP
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if _, err := courseAddress(req.URL.String()); err != nil {
			return fmt.Errorf("the server sends kingo on to another address, which kingo does not take: %w", err)
		}
		if len(via) >= 10 {
			return errors.New("the server sends kingo on and on")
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
			return "", "", nil, fmt.Errorf("%s is no file. Name the course file, or the address your teacher gave you (https://…)", src)
		}
		return file, "", func() {}, nil
	}
	if addr, err = courseAddress(src); err != nil {
		return "", "", nil, err
	}
	fmt.Fprintf(a.Err, "Getting %s …\n", addr)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	quiet := time.AfterFunc(time.Minute, cancel) // as fetch.Save: a Wi-Fi that hangs
	ans, err := a.askFile(ctx, addr, nil)
	if !quiet.Stop() && err != nil {
		err = errors.New("nothing came for a minute")
	}
	switch {
	case err != nil:
		return "", "", nil, fmt.Errorf("cannot download the course: %w", err)
	case ans.status != http.StatusOK:
		return "", "", nil, fmt.Errorf("cannot download the course: the server answered %d", ans.status)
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

func (e *haveError) Error() string { return e.name + " " + e.version + " is installed already" }

// installCourse is kingo install: the course, then its project with its
// keys (plan of step 3, "Installieren").
func (a *App) installCourse(ctx context.Context, src string, newKey bool) (*project.Project, error) {
	name, spec, newData, err := a.install(ctx, src, newKey)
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
// said no), and whether a new version brings other course data.
func (a *App) install(ctx context.Context, src string, newKey bool) (string, *course.Spec, bool, error) {
	var listed *course.Listed // the course in the list, which says its key
	if a.courseName(src) {
		var err error
		if listed, err = a.listed(ctx, src); err != nil {
			return "", nil, false, err
		}
		src = listed.Address
	}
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
	if prev == nil && listed == nil {
		// from an address or a file: if the list has the course, its key
		// counts, not the first file's (Frank, 3 Dec 2026: "Liste nennt den
		// Schlüssel")
		if l, err := a.courseList(ctx); err != nil {
			fmt.Fprintf(a.Err, "! kingo could not read the list of courses (%v), so it takes the key in the file, which it shows below.\n", err)
		} else {
			listed = l.Find(name)
		}
	}
	if listed != nil {
		if head.Public != listed.Key {
			return "", nil, false, fmt.Errorf("the list of courses names another key for %s (%s) than this file has (%s), so kingo does not take it. Tell your teacher",
				name, course.FingerprintOf(listed.Key), course.FingerprintOf(head.Public))
		}
		if pub, err := course.PublicKey(listed.Key); err == nil && prev == nil {
			want.Public = pub
		}
	}
	if prev != nil {
		if !newKey && head.Public != prev.Public {
			return "", nil, false, fmt.Errorf("this file of %s is signed with another key than the one kingo knows: %s, not %s. "+
				"Take it only if your teacher told you of a new key: kingo install %s --new-key",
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
	case prev == nil && listed != nil:
		fmt.Fprintf(a.Out, "The course %s is signed with the key %s, which the list of courses names for it.\nkingo remembers it: its new versions must carry the same signature.\n", name, course.Fingerprint(cf.Key))
	case prev == nil:
		fmt.Fprintf(a.Out, "The course %s is signed with the key %s.\nkingo remembers it: its new versions must carry the same signature.\n", name, course.Fingerprint(cf.Key))
	case cf.Public != prev.Public:
		if !a.interactive() {
			return "", nil, false, fmt.Errorf("a new key needs your yes: run in a terminal: kingo install %s --new-key", quoteArg(src))
		}
		yes, err := a.confirmWith(fmt.Sprintf("Take the new key of %s?", name),
			fmt.Sprintf("The file is signed with %s; until now %s came with %s. Say yes only if your teacher told you of a new key.",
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
	from := addr
	if from == "" {
		from = a.short(file) + "; a course from a file gets no new versions by itself"
	}
	fmt.Fprintf(a.Out, "\n%s, version %s\n  from %s\n", spec.Title, spec.Version, from)
	// what it brings, before the yes (Skizze, Runde 25: "Vor der
	// Installation zeigt kingo die Adresse, die Apps und was die Sandbox
	// öffnet")
	if spec.HasApps() {
		var labels []string
		for _, app := range specApps(name, &spec).Apps() {
			labels = append(labels, app.Label)
		}
		fmt.Fprintf(a.Out, "  Its apps: %s, which kingo gets next (a few GB the first time) and runs in Podman.\n", andList(labels))
	}
	if len(spec.Keys) > 0 {
		var kinds []string
		for _, kind := range slices.Sorted(maps.Keys(spec.Keys)) {
			kinds = append(kinds, keys.KindName(kind))
		}
		fmt.Fprintf(a.Out, "  It needs a key for %s.\n", andList(kinds))
	}
	fmt.Fprintln(a.Out, "  It opens nothing outside its project.")
	news, err := commandNews(was, oldDir, spec, dir)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, false, err
	}
	a.sayCommands(&spec, prev == nil, news)
	fmt.Fprintln(a.Out)
	if prev == nil && a.interactive() {
		yes, err := a.confirm(fmt.Sprintf("Install %s?", name))
		if err != nil || !yes {
			os.RemoveAll(dir)
			if err == nil {
				fmt.Fprintln(a.Out, "Nothing changed.")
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
		fmt.Fprintf(a.Out, "✓ %s %s is here (before: %s): %s\n", name, spec.Version, prev.Version, spec.Changes)
	}
	return name, &spec, newData, nil
}

// haveCourse is install for a file of the version kingo has: nothing new
// (its project may still lack a key).
func (a *App) haveCourse(name, v string) (string, *course.Spec, error) {
	fmt.Fprintf(a.Out, "✓ %s %s is installed already.\n", name, v)
	if unlock, err := a.lockCourse(name); err == nil {
		a.noteTaken(name, v)
		unlock()
	}
	in, err := course.Installed(a.Places.Courses(), name)
	if err != nil || in == nil {
		return "", nil, fmt.Errorf("kingo knows %s %s, but cannot read it on this laptop (%v). Remove it from kingo's courses, then install it again", name, v, err)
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
			p, err := a.askSecret(fmt.Sprintf("The password of %s (from your teacher)", cf.Course))
			if err != nil {
				return "", nil, fmt.Errorf("%s has a password, and kingo got none: run kingo install in a terminal, where it asks for it", cf.Course)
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
		fmt.Fprintf(a.Out, "✓ Your project for %s: %s. kc puts the course's new files in at its next start.\n", name, a.short(p.Dir))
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
	switch {
	case p != nil && p.Course != "" && p.Course != name:
		return nil, fmt.Errorf("%s is the project of the course %s. Choose another folder for %s: kingo install again", a.short(p.Dir), p.Course, name)
	case p != nil:
		if moved {
			fmt.Fprintf(a.Err, "kingo found the project %s in its new folder, %s.\n", p.Name, a.short(p.Dir))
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
	a.setLast(p.ID)
	a.getApps(ctx, p)
	fmt.Fprintf(a.Out, "\nOpen it with: kc %s\n", quoteArg(a.short(p.Dir)))
	return p, nil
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
	m, err := a.manager(c.Name)
	if errors.Is(err, apps.ErrNoPodman) && a.offerPodman(c.Name) {
		m, err = a.manager(c.Name)
	}
	if err != nil {
		fmt.Fprintf(a.Out, "! The apps of %s need Podman, which is not on this laptop. Get it with %s; kc gets and starts them then.\n", c.Name, a.podmanHow())
		return
	}
	// a Mac's machine first: one that stands still cannot say which images
	// it has (code review of step 4)
	m.Say = func(format string, args ...any) { fmt.Fprintf(a.Out, format+"\n", args...) }
	if err := m.Ready(ctx, c); err != nil {
		fmt.Fprintf(a.Err, "! %v. kc tries again at its next start.\n", err)
		return
	}
	_, missing, err := m.Images(ctx, c)
	if err != nil {
		fmt.Fprintf(a.Err, "! Podman did not answer: %v. kc gets the apps at its next start.\n", err)
		return
	}
	if len(missing) == 0 {
		return
	}
	fmt.Fprintf(a.Out, "Getting the apps of %s. The first time that is a few GB, and it takes a while …\n", c.Name)
	m.Say = func(format string, args ...any) { fmt.Fprintf(a.Out, "  "+format+"\n", args...) }
	if err := m.Pull(ctx, c); err != nil {
		fmt.Fprintf(a.Err, "! %v. kc tries again at its next start.\n", err)
		return
	}
	have, _, _ := m.Images(ctx, c)
	fmt.Fprintf(a.Out, "✓ The apps of %s are here (%s). kc starts them with these versions; their data stays.\n", c.Name, size(have, 1e9))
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
	later := "To load it later: kingo undo, then the beginning, then course data."
	if !a.interactive() {
		fmt.Fprintf(a.Out, "  The new version brings new course data for classroom; kingo did not load it. %s\n", later)
		return
	}
	yes, err := a.confirmWith("Load the new course data into classroom?",
		"It takes the place of the data there now, also of what your workflows wrote. kingo saves that first; kingo undo brings it back.")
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
			yes, err := a.confirm(fmt.Sprintf("%s Use your key %q?", what, have[0].Name))
			if err != nil {
				return nil, err
			}
			if yes {
				out = append(out, have[0])
			}
		case len(have) > 1 && !a.interactive():
			fmt.Fprintf(a.Out, "! %s You have %d; kc asks which one.\n", what, len(have))
		case len(have) > 1:
			k, err := a.chooseKey(what+" Which of yours?", have)
			if err != nil {
				return nil, err
			}
			out = append(out, k)
		default:
			name := newKeyName(f, kind)
			later := fmt.Sprintf("kingo keys add %q", name)
			if !slices.Contains(keys.Kinds, kind) { // kingo tells the others by their beginning
				later += " --kind " + kind
			}
			if !a.interactive() {
				fmt.Fprintf(a.Out, "! %s Add it: %s\n", what, later)
				continue
			}
			value, err := a.askSecret(what + " Paste it (it stays hidden), or press Enter to add it later")
			if err != nil {
				return nil, err
			}
			if value == "" {
				fmt.Fprintf(a.Out, "Later: %s\n", later)
				continue
			}
			k := keys.Key{Name: name, Kind: kind, Value: value, Added: a.Now()}
			if err := a.saveKey(ctx, f, checks, k, false); err != nil {
				fmt.Fprintf(a.Err, "! %v. Add it later: %s\n", err, later)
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
