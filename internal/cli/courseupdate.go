package cli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// The update of a course at the start of kc and ko (plan of step 3,
// "Update beim Start"): kingo asks the course's server whether its file
// changed, beside the check of the key and for at most courseWait, so
// that kc without internet does not wait twice. A new version with files
// only it gets and puts in before the agent starts; one that needs a new
// key, a new password or a newer kingo waits for kingo update. kingo
// never takes an older version, and never removes a course because its
// server did not answer.

// courseWait is how long kc waits for the course's server.
var courseWait = 3 * time.Second

// headBytes is the most kingo reads of a file to know its version and
// its signer: the head and the signature need about 5 KB.
const headBytes = 64 << 10

// answer is a course server's answer to kingo's question for the file:
// its status, and for a 200 the file's head, with the rest of the body
// still to read.
type answer struct {
	status     int
	start      []byte // what kingo read of the body
	head       course.Head
	headErr    error
	body       io.ReadCloser // the rest, for a 200
	etag, date string
}

// askFile asks addr for the course file and reads its head. With st, it
// asks only for a file that changed since the one st names (304: none).
func (a *App) askFile(ctx context.Context, addr string, st *course.State) (*answer, error) {
	addr, err := course.CheckAddress(addr)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	switch {
	case st == nil:
	case st.ETag != "":
		req.Header.Set("If-None-Match", st.ETag)
	case st.LastModified != "":
		req.Header.Set("If-Modified-Since", st.LastModified)
	}
	resp, err := a.courseClient().Do(req)
	if err != nil {
		if u := errors.Unwrap(err); u != nil {
			err = u // without "Get <address>:"
		}
		return nil, err
	}
	ans := &answer{status: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return ans, nil
	}
	// the head as it comes, not a fixed amount: on a slow line the head
	// is there long before 64 KB would be
	var start bytes.Buffer
	r := &readErr{r: io.LimitReader(resp.Body, headBytes)}
	ans.head, ans.headErr = course.PeekHead(io.TeeReader(r, &start))
	if r.err != nil { // the line, not the file
		resp.Body.Close()
		return nil, r.err
	}
	ans.start, ans.body = start.Bytes(), resp.Body
	ans.etag, ans.date = resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
	return ans, nil
}

// readErr keeps the first error of r other than its end.
type readErr struct {
	r   io.Reader
	err error
}

func (e *readErr) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF && e.err == nil {
		e.err = err
	}
	return n, err
}

// look is kingo's first look at a course's file on its server, at the
// start of kc.
type look struct {
	in     course.Install
	state  string // the state file
	st     course.State
	done   chan struct{}
	cancel context.CancelFunc
	unlock func()
	once   sync.Once

	missed string // no answer: why
	ans    *answer
}

// lookAtCourse starts the first look at the server of p's course, if it
// has one; takeCourse waits for it. nil: nothing to look at, or another kc
// is looking now (one lock per course).
func (a *App) lookAtCourse(ctx context.Context, p *project.Project) *look {
	if p == nil || p.Course == "" {
		return nil
	}
	in := a.installed(p.Course)
	if in == nil || in.Address == "" {
		return nil
	}
	unlock, err := fsx.TryLock(a.Places.CourseLock(in.Name))
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	lk := &look{in: *in, state: a.Places.CourseState(in.Name), done: make(chan struct{}), cancel: cancel, unlock: unlock}
	lk.st = course.LoadState(lk.state)
	go func() {
		defer close(lk.done)
		timer := time.AfterFunc(courseWait, cancel)
		ans, err := a.askFile(ctx, lk.in.Address, &lk.st)
		if !timer.Stop() && err == nil { // too late: the rest could not come
			if ans.body != nil {
				ans.body.Close()
			}
			lk.missed = "no answer"
			return
		}
		switch {
		case err != nil && ctx.Err() != nil:
			lk.missed = "no answer"
		case err != nil:
			lk.missed = "no answer: " + err.Error()
		case ans.status != http.StatusOK && ans.status != http.StatusNotModified:
			lk.missed = fmt.Sprintf("the server answered %d", ans.status)
		default:
			lk.ans = ans
		}
	}()
	return lk
}

// close lets go of what the look holds; once is enough.
func (lk *look) close() {
	if lk == nil {
		return
	}
	lk.once.Do(func() {
		lk.cancel() // no need to wait for an answer now
		<-lk.done
		if lk.ans != nil && lk.ans.body != nil {
			lk.ans.body.Close()
		}
		lk.ans = nil // kc runs on for hours
		lk.unlock()
	})
}

// decodeKey is the teacher's public key as courses.toml keeps it.
func decodeKey(s string) (ed25519.PublicKey, error) {
	pub, err := course.PublicKey(s)
	if err != nil {
		return nil, errors.New("kingo-pod's note of the course's key is damaged. Install the course again: kp install <its address>")
	}
	return pub, nil
}

// refusedWhy is why kingo did not take a course file, without "kingo does
// not take this course file" and "Download it again": kingo remembers the
// file and does not download it again.
func refusedWhy(err error) string {
	var r *course.RefusedError
	if errors.As(err, &r) {
		return r.Why
	}
	return err.Error()
}

// takeCourse waits for the look and acts on what it found: a new version
// with files only kingo gets and puts where kingo keeps courses (ensure
// then puts it into the project, with the message the students see).
func (a *App) takeCourse(lk *look) {
	if lk == nil {
		return
	}
	defer lk.close()
	<-lk.done
	st := &lk.st
	st.Checked = a.Now().UTC()
	st.Missed = lk.missed
	defer func() {
		if err := st.Save(lk.state); err != nil {
			a.Log.Info("course state", "error", err.Error())
		}
	}()
	ans := lk.ans
	if ans == nil || ans.status == http.StatusNotModified {
		return
	}
	in, h := &lk.in, ans.head
	answered := func() { st.ETag, st.LastModified = ans.etag, ans.date }
	refuse := func(sum, why string) {
		answered()
		st.Refused = sum
		fmt.Fprintf(a.Err, "! kingo-pod did not take the new package of the course %s: %s. kingo-pod goes on with version %s.\n", in.Name, why, in.Version)
	}
	// why goes into the state too, where kingo status shows it: a clause
	// that starts with "it"; then says what kp update does about it
	wait := func(why, then string) {
		answered()
		st.Waits = &course.Waiting{Version: h.Version, Why: why, SHA256: h.SHA256}
		fmt.Fprintf(a.Err, "! Version %s of the course %s is ready, but %s. %s\n", h.Version, in.Name, why, then)
	}
	const getIt = "Run kp update to get it."
	newer := 0
	if ans.headErr == nil {
		newer, _ = version.Compare(h.Version, in.Version)
	}
	switch {
	case ans.headErr != nil:
		refuse("", refusedWhy(ans.headErr))
		return
	case st.Said(h.SHA256):
		answered()
		return
	case h.Course != in.Name:
		refuse(h.SHA256, fmt.Sprintf("it holds the course %s, not %s", h.Course, in.Name))
		return
	case h.Public != in.Public:
		// the way out, as kp install names it: a teacher who lost the key
		// signs with a new one (kingo-test, 5 Dec 2026)
		refuse(h.SHA256, fmt.Sprintf("it is signed with another key than the one kingo-pod knows. The package has the key %s, and kingo-pod knows the key %s",
			course.FingerprintOf(h.Public), course.FingerprintOf(in.Public)))
		fmt.Fprintf(a.Err, "  Take the package only if your teacher told you about a new key. Then run: kp install %s --new-key\n", quoteArg(in.Address))
		return
	case newer == 0 && h.SHA256 == in.SHA256:
		answered()
		return
	case newer <= 0:
		refuse(h.SHA256, fmt.Sprintf("it holds version %s, which is not newer than your version %s", h.Version, in.Version))
		return
	}

	fmt.Fprintf(a.Err, "kingo-pod is downloading version %s of the course %s …\n", h.Version, in.Name)
	file, err := fetch.SaveFrom(io.MultiReader(bytes.NewReader(ans.start), ans.body), lk.cancel, in.Name, a.Places.CourseDownloads())
	if err != nil {
		st.Missed = "the download stopped"
		fmt.Fprintf(a.Err, "! kingo-pod could not download version %s of the course %s: %v. kingo-pod goes on with version %s and tries again at the next start.\n", h.Version, in.Name, err, in.Version)
		return
	}
	defer os.Remove(file)
	err = a.putCourse(file, in)
	var newerKingo *course.NewerError
	var needs errKeys
	var changes errApps
	switch {
	case err == nil:
		answered()
		st.Waits, st.Refused = nil, ""
	case errors.As(err, &newerKingo):
		wait("it needs a newer kingo-pod", "Run kp update to get both.")
	case errors.Is(err, course.ErrPassword):
		wait("it has a new password", getIt+" kp update asks you for the new password.")
	case errors.As(err, &needs):
		wait(needs.Error(), getIt+" kp update asks you for the key.")
	case errors.As(err, &changes):
		wait(string(changes), getIt)
	case errors.As(err, new(*course.RefusedError)):
		refuse(h.SHA256, refusedWhy(err))
	default: // this laptop, not the file (a full disk): the next start tries again
		st.Missed = "kingo-pod could not put it in"
		fmt.Fprintf(a.Err, "! kingo-pod could not install version %s of the course %s: %v. kingo-pod goes on with version %s and tries again at the next start.\n", h.Version, in.Name, err, in.Version)
	}
}

// errKeys: the new version needs keys of kinds the course did not need
// before; the student gives them in kingo update.
type errKeys []string

func (e errKeys) Error() string {
	var names []string
	for _, k := range e {
		names = append(names, keys.KindName(k))
	}
	return "it needs a key for " + strings.Join(names, " and ")
}

// errApps: the new version changes the course's apps: new apps, other
// versions of them, other ports. It waits for kingo update, which gets the
// images first; n8n and Langflow change their databases for a new version
// (plan of step 4, "Kurs-Ordner": a version with new apps waits).
type errApps string

func (e errApps) Error() string { return string(e) }

// appsChange says how the course's apps change from old to new; "" for
// none, or only fewer apps.
func appsChange(old, new course.Spec) errApps {
	label := func(name string) string {
		app, _ := apps.Lookup(name)
		return cmp.Or(app.Label, name)
	}
	var added []string
	for _, name := range new.Apps.On {
		if !slices.Contains(old.Apps.On, name) {
			added = append(added, label(name))
		}
	}
	switch {
	case len(added) == 1:
		return errApps("it brings the app " + added[0])
	case len(added) > 1:
		return errApps("it brings the apps " + andList(added))
	case !old.HasApps() || !new.HasApps():
		return ""
	case new.Apps.From != old.Apps.From:
		return "it brings other versions of the apps"
	case new.PortOffset != old.PortOffset:
		return "it moves the apps to other ports"
	}
	// another variant is another image, as big as the app (code review of
	// 6m: Jupyter's ml is 3.4 GB)
	var other []string
	for _, name := range new.Apps.On {
		if new.Apps.Variants[name] != old.Apps.Variants[name] {
			other = append(other, label(name))
		}
	}
	if len(other) > 0 {
		return errApps("it brings " + andList(other) + " with other packages")
	}
	return ""
}

// dataChanged reports whether the course data of the version in newDir
// differs from that of the version in oldDir; false without an old
// version (oldDir ""), whose first start loads it. Such a version waits for
// kingo update, which asks before it loads it into classroom (plan of step
// 4, "Kurs-Ordner").
func dataChanged(oldDir, newDir string) (bool, error) {
	if oldDir == "" {
		return false, nil
	}
	was, err := apps.DataSum(filepath.Join(oldDir, course.DataFolder))
	if err != nil {
		return false, err
	}
	now, err := apps.DataSum(filepath.Join(newDir, course.DataFolder))
	return was != now, err
}

// putCourse checks the file of a newer version of the course in and puts
// it where kingo keeps courses, as install does, but asks nothing: with
// the password kingo keeps, and only if it needs no new kind of key.
func (a *App) putCourse(file string, in *course.Install) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	pub, err := decodeKey(in.Public)
	if err != nil {
		return err
	}
	cf, err := course.Check(f, fi.Size(), course.Want{Course: in.Name, Public: pub, After: in.Version, AfterSHA256: in.SHA256})
	if err != nil {
		return err
	}
	var was course.Spec
	wasDir := ""
	if old, err := course.Installed(a.Places.Courses(), in.Name); err == nil && old != nil {
		was, wasDir = old.Spec, old.Dir
	}
	err = fsx.ReplaceDir(filepath.Join(a.Places.Course(in.Name), cf.Version), func(tmp string) error {
		up, err := cf.Unpack(tmp, in.Password)
		if err != nil {
			return err
		}
		var needs errKeys
		for _, kind := range slices.Sorted(maps.Keys(up.Spec.Keys)) {
			if _, ok := was.Keys[kind]; !ok {
				needs = append(needs, kind)
			}
		}
		if len(needs) > 0 {
			return needs
		}
		if why := appsChange(was, up.Spec); why != "" {
			return why
		}
		if changed, err := dataChanged(wasDir, tmp); err != nil || changed {
			return cmp.Or(err, error(errApps("it brings new course data")))
		}
		// a command runs outside the sandbox: kingo update shows it first
		news, err := commandNews(was, wasDir, up.Spec, tmp)
		if why := commandsChange(news); err != nil || why != "" {
			return cmp.Or(err, error(why))
		}
		return nil
	})
	if err != nil {
		return err
	}
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return err
	}
	now := list.Find(in.Name)
	if now == nil {
		return errors.New("the course is no longer installed")
	}
	now.Version, now.SHA256 = cf.Version, cf.SHA256
	if err := list.Save(a.Places.CoursesFile()); err != nil {
		return err
	}
	fsx.Prune(a.Places.Course(in.Name), cf.Version)
	return nil
}

// noteTaken clears a version that waited, once kingo has it or a newer one.
func (a *App) noteTaken(name, v string) {
	path := a.Places.CourseState(name)
	st := course.LoadState(path)
	if st.Waits == nil {
		return
	}
	if c, err := version.Compare(st.Waits.Version, v); err == nil && c > 0 {
		return
	}
	st.Waits = nil
	st.Save(path)
}

// updateProject gives the project of the course name the keys its new
// version needs. A course without a project keeps none: an update makes
// no project the student removed (code review of step 3).
func (a *App) updateProject(ctx context.Context, name string, spec *course.Spec, newData bool, addr string) error {
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	if l.ByCourse(name) == nil {
		fmt.Fprintf(a.Out, "  The course has no project now. To make one, run: kp install %s\n", quoteArg(addr))
		return nil
	}
	_, err = a.courseProject(ctx, name, spec, newData)
	return err
}

// updateCourses gets the newest file of each course that has an address,
// also a version that waits: here kingo may ask for a new key or a new
// password (plan of step 3, "kingo update").
func (a *App) updateCourses(ctx context.Context) error {
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return err
	}
	var failed []string
	for _, in := range list.Courses {
		switch {
		case in.Address == "":
			fmt.Fprintf(a.Out, "The course %s came from a package file, so kp update cannot get its next version. To install the next version, run: kp install <its new package>\n", in.Name)
			continue
		case a.DryRun():
			fmt.Fprintf(a.Out, "dry run: kingo-pod would ask %s for a new version of %s\n", in.Address, in.Name)
			continue
		}
		fmt.Fprintf(a.Out, "\nkingo-pod is looking for a new version of the course %s.\n", in.Name)
		name, spec, newData, err := a.install(ctx, in.Address, false, in.Name)
		if err == nil && spec != nil {
			err = a.updateProject(ctx, name, spec, newData, in.Address)
		}
		if err != nil {
			var newer *course.NewerError
			if errors.As(err, &newer) {
				err = errors.New("the newest version of the course needs a kingo-pod that is newer than the newest kingo-pod there is now. Tell your teacher")
			}
			fmt.Fprintf(a.Err, "! The update of the course %s did not work: %v\n", in.Name, err)
			failed = append(failed, in.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("kingo-pod could not update the course %s. kpc starts with the version you have", strings.Join(failed, " and "))
	}
	return nil
}
