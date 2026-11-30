package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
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
	"syscall"
	"time"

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

// headBytes is how much of a new file kingo reads to know its version
// and its signer: the head and the signature, with room to spare.
const headBytes = 64 << 10

// look is kingo's first look at a course's file on its server: the answer,
// and for a 200 the file's head, with the rest of the body still to read.
type look struct {
	in     course.Install
	state  string // the state file
	st     course.State
	done   chan struct{}
	cancel context.CancelFunc
	unlock func()
	once   sync.Once

	missed      string // no answer: why
	notModified bool
	start       []byte // the first bytes of a 200
	head        course.Head
	headErr     error
	body        io.ReadCloser
	etag, date  string
}

// lookAtCourse starts the first look at the server of p's course, if it
// has one; wait gives its result. nil: nothing to look at, or another kc
// is looking now (one lock per course).
func (a *App) lookAtCourse(ctx context.Context, p *project.Project) *look {
	if p == nil || p.Course == "" {
		return nil
	}
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return nil
	}
	in := list.Find(p.Course)
	if in == nil || in.Address == "" {
		return nil
	}
	unlock, ok := tryLock(filepath.Join(a.Places.State, "courses", in.Name+".lock"))
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	lk := &look{in: *in, state: a.Places.CourseState(in.Name), done: make(chan struct{}), cancel: cancel, unlock: unlock}
	lk.st = course.LoadState(lk.state)
	go func() {
		defer close(lk.done)
		timer := time.AfterFunc(courseWait, cancel)
		defer timer.Stop()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.Address, nil)
		if err != nil {
			lk.missed = err.Error()
			return
		}
		switch {
		case lk.st.ETag != "":
			req.Header.Set("If-None-Match", lk.st.ETag)
		case lk.st.LastModified != "":
			req.Header.Set("If-Modified-Since", lk.st.LastModified)
		}
		resp, err := a.courseClient().Do(req)
		if err != nil {
			lk.missed = "no answer"
			if ctx.Err() == nil {
				lk.missed = "no answer: " + errors.Unwrap(err).Error()
			}
			return
		}
		switch resp.StatusCode {
		case http.StatusNotModified:
			lk.notModified = true
			resp.Body.Close()
			return
		case http.StatusOK:
		default:
			lk.missed = fmt.Sprintf("the server answered %d", resp.StatusCode)
			resp.Body.Close()
			return
		}
		lk.start = make([]byte, headBytes)
		n, err := io.ReadFull(resp.Body, lk.start)
		if err != nil && err != io.ErrUnexpectedEOF {
			lk.missed = "no answer"
			resp.Body.Close()
			return
		}
		lk.start = lk.start[:n]
		lk.head, lk.headErr = course.PeekHead(bytes.NewReader(lk.start), int64(n))
		lk.body, lk.etag, lk.date = resp.Body, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
	}()
	return lk
}

// tryLock takes the lock in file, or says another kingo has it.
func tryLock(file string) (unlock func(), ok bool) {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, false
	}
	return func() { f.Close() }, true
}

// close lets go of what the look holds; once is enough.
func (lk *look) close() {
	if lk == nil {
		return
	}
	lk.once.Do(func() {
		<-lk.done
		if lk.body != nil {
			lk.body.Close()
		}
		lk.cancel()
		lk.unlock()
	})
}

// decodeKey is the teacher's public key as courses.toml keeps it.
func decodeKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("kingo's note of the course's key is damaged. Install the course again: kingo install <its address>")
	}
	return b, nil
}

// takeCourse waits for the look and acts on what it found: a new version
// with files only kingo gets and puts where kingo keeps courses (ensure
// then puts it into the project, with the message the students see).
func (a *App) takeCourse(ctx context.Context, lk *look) {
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
	if lk.missed != "" || lk.notModified {
		return
	}
	in, h := &lk.in, lk.head
	answered := func() { st.ETag, st.LastModified = lk.etag, lk.date }
	refuse := func(sum, why string) {
		why = strings.TrimSuffix(why, ". Download it again") // kingo does not: it remembers the file
		answered()
		st.Refused, st.RefusedWhy = sum, why
		fmt.Fprintf(a.Err, "! kingo did not take the new file of %s: %s. It goes on with %s %s.\n", in.Name, why, in.Name, in.Version)
	}
	wait := func(why string) {
		answered()
		st.Waits, st.WaitsWhy, st.WaitsSHA256 = h.Version, why, h.SHA256
		fmt.Fprintf(a.Err, "! %s %s waits: %s. Get it with: kingo update\n", in.Name, h.Version, why)
	}
	newer := 0
	if lk.headErr == nil {
		newer, _ = version.Compare(h.Version, in.Version)
	}
	switch {
	case lk.headErr != nil:
		refuse("", strings.TrimPrefix(lk.headErr.Error(), "kingo does not take this course file: "))
		return
	case h.SHA256 == st.Refused || h.SHA256 == st.WaitsSHA256:
		answered() // said already
		return
	case h.Course != in.Name || h.Public != in.Public:
		refuse(h.SHA256, fmt.Sprintf("it is %s, signed with the key %s, not your course's", h.Course, course.FingerprintOf(h.Public)))
		return
	case newer == 0 && h.SHA256 == in.SHA256:
		answered()
		return
	case newer <= 0:
		refuse(h.SHA256, fmt.Sprintf("it holds %s, not newer than your %s", h.Version, in.Version))
		return
	}

	fmt.Fprintf(a.Err, "Getting %s %s …\n", in.Name, h.Version)
	file, err := a.saveRest(lk)
	if err != nil {
		st.Missed = "the download stopped"
		fmt.Fprintf(a.Err, "! kingo could not get %s %s (%v). It goes on with %s; the next start tries again.\n", in.Name, h.Version, err, in.Version)
		return
	}
	defer os.Remove(file)
	err = a.putCourse(file, in)
	var newerKingo *course.NewerError
	var needs errKeys
	switch {
	case err == nil:
		answered()
		st.Waits, st.WaitsWhy, st.WaitsSHA256, st.Refused, st.RefusedWhy = "", "", "", "", ""
	case errors.As(err, &newerKingo):
		wait("it needs a newer kingo")
	case errors.Is(err, course.ErrPassword):
		wait("it has a new password")
	case errors.As(err, &needs):
		wait(needs.Error())
	default:
		refuse(h.SHA256, strings.TrimPrefix(err.Error(), "kingo does not take this course file: "))
	}
}

// saveRest writes the new file, its first bytes and the rest of the body,
// into kingo's cache: at most fetch.MaxSize, and it gives up when nothing
// comes for a minute.
func (a *App) saveRest(lk *look) (string, error) {
	dir := filepath.Join(a.Places.Cache, "courses")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, lk.in.Name+"-*.kingo")
	if err != nil {
		return "", err
	}
	quiet := time.AfterFunc(time.Minute, lk.cancel)
	defer quiet.Stop()
	watched := readFunc(func(p []byte) (int, error) {
		quiet.Reset(time.Minute)
		return lk.body.Read(p)
	})
	n, err := io.Copy(f, io.LimitReader(io.MultiReader(bytes.NewReader(lk.start), watched), fetch.MaxSize+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > fetch.MaxSize {
		err = fmt.Errorf("larger than %d MB", fetch.MaxSize>>20)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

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
	var had map[string]course.Use
	if old, err := course.Installed(a.Places.Courses(), in.Name); err == nil && old != nil {
		had = old.Spec.Keys
	}
	err = fsx.ReplaceDir(filepath.Join(a.Places.Courses(), in.Name, cf.Version), func(tmp string) error {
		up, err := cf.Unpack(tmp, in.Password)
		if err != nil {
			return err
		}
		var needs errKeys
		for _, kind := range slices.Sorted(maps.Keys(up.Spec.Keys)) {
			if _, ok := had[kind]; !ok {
				needs = append(needs, kind)
			}
		}
		if len(needs) > 0 {
			return needs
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
	fsx.Prune(filepath.Join(a.Places.Courses(), in.Name), cf.Version)
	return nil
}

// noteTaken clears a version that waited, once kingo has it or a newer one.
func (a *App) noteTaken(name, v string) {
	path := a.Places.CourseState(name)
	st := course.LoadState(path)
	if st.Waits == "" {
		return
	}
	if c, err := version.Compare(st.Waits, v); err == nil && c > 0 {
		return
	}
	st.Waits, st.WaitsWhy, st.WaitsSHA256 = "", "", ""
	st.Save(path)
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
			fmt.Fprintf(a.Out, "The course %s came from a file: kingo install <its new file> brings its next version.\n", in.Name)
			continue
		case a.DryRun():
			fmt.Fprintf(a.Out, "dry run: kingo would ask %s for a new version of %s\n", in.Address, in.Name)
			continue
		}
		fmt.Fprintf(a.Out, "\nThe course %s:\n", in.Name)
		if _, err := a.install(ctx, in.Address, false); err != nil {
			var newer *course.NewerError
			if errors.As(err, &newer) {
				err = fmt.Errorf("its newest version needs a kingo newer than the newest there is now. Tell your teacher")
			}
			fmt.Fprintf(a.Err, "! %s: %v\n", in.Name, err)
			failed = append(failed, in.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("kingo could not update the course %s; kc starts with the version you have", strings.Join(failed, " and "))
	}
	return nil
}
