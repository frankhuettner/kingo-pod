// Package backup keeps the backups of a project: a packed copy of its
// files and, in a course with apps, the apps' databases and their
// workflows and flows as JSON (Skizze, "Daten und Sicherungen"; plan of
// step 4, part 4f; a project without a course: part 7o).
//
// A backup is a folder in Places.Backups, named by its time and its
// occasion. It is made in a folder whose name starts with ".making-" and
// renamed at the end, so that Ctrl-C leaves no half one: the next backup
// clears what is left. A part that is the same as in the newest backup is
// a hard link to it, and a whole backup that is the same as the newest is
// not kept ("gleiche Stände zählen nicht").
package backup

import (
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// The occasions of a backup.
const (
	Session = "session" // before kc or ko
	Update  = "update"  // before the apps start in new versions
	Undo    = "undo"    // before kingo undo brings something back
	Load    = "load"    // before Load a packed file
	Saved   = "saved"   // the student's own: + Save this moment
)

// The parts every backup may have, by their file in its folder.
const (
	Files      = "files.tar.gz"               // the project's files, as git holds them
	Executions = "postgres/executions.sql.gz" // n8n's executions, only on request
)

// databases is the folder of the databases' parts.
const databases = "postgres/"

// Database is the part of the database name: "postgres/n8n.sql.gz".
func Database(name string) string { return databases + name + ".sql.gz" }

// snapshots is where a backup keeps the data of an app without a database
// of its own: Qdrant's collections (plan of step 6, part 6d).
const snapshots = "snapshots/"

// Snapshots is the part that lists what the app app kept, one name a line,
// path-escaped: "snapshots/qdrant.txt". A backup with it and no names had
// the app empty.
func Snapshots(app string) string { return snapshots + app + ".txt" }

// Snapshot is the part of the thing name of the app app (a collection of
// Qdrant), as the app gave it: "snapshots/qdrant/<sum of name>.snapshot".
// The name's sum, not the name: macOS takes "Notes" and "notes" for one
// file (code review of step 6).
func Snapshot(app, name string) string {
	h := sha256.Sum256([]byte(name))
	return snapshots + app + "/" + hex.EncodeToString(h[:16]) + ".snapshot"
}

// SnapshotList is what the part Snapshots holds for the names.
func SnapshotList(names []string) []byte {
	var b strings.Builder
	for _, n := range names {
		b.WriteString(url.PathEscape(n) + "\n")
	}
	return []byte(b.String())
}

// SnapshotFiles are the things the app app kept in b, by name, as files of
// b's folder: what kp undo puts back.
func (b About) SnapshotFiles(app string) (map[string]string, error) {
	r, err := b.Open(Snapshots(app))
	if err != nil {
		return nil, err
	}
	list, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for _, line := range strings.Fields(string(list)) {
		name, err := url.PathUnescape(line)
		if err != nil {
			return nil, err
		}
		files[name] = filepath.Join(b.Dir, filepath.FromSlash(Snapshot(app, name)))
	}
	return files, nil
}

// Item is the part of the workflow or flow id of the app app, as its API
// gave it: "n8n/<id>.json".
func Item(app, id string) string { return app + "/" + id + ".json" }

// ItemOf is the app and the ID of the part name, if it is an Item.
func ItemOf(name string) (app, id string, ok bool) {
	rest, ok := strings.CutSuffix(name, ".json")
	if !ok {
		return "", "", false
	}
	app, id, ok = strings.Cut(rest, "/")
	return app, id, ok && id != ""
}

// HasData reports whether b holds data of the apps: a database, or what
// an app without one kept.
func (b About) HasData() bool {
	for name := range b.Parts {
		if strings.HasPrefix(name, databases) || strings.HasPrefix(name, snapshots) {
			return true
		}
	}
	return false
}

// About is a backup, as its about.toml says.
type About struct {
	When       time.Time         `toml:"when"`
	Why        string            `toml:"why"`
	Kingo      string            `toml:"kingo"`
	Course     string            `toml:"course"`
	Version    string            `toml:"course-version,omitempty"` // the course's
	Apps       string            `toml:"apps,omitempty"`           // the set of app versions (from)
	Executions bool              `toml:"executions,omitempty"`
	Same       string            `toml:"same"`              // the sum by which two backups are the same
	Parts      map[string]string `toml:"parts"`             // file -> the sum of what it holds
	Missing    []string          `toml:"missing,omitempty"` // what is not in it, and why
	// Lasting is what it lacks for a reason that lasts until the student
	// changes something (MissLasting): its key ("files/too-big") and its
	// line in Missing.
	Lasting map[string]string `toml:"lasting,omitempty"`

	Dir string `toml:"-"` // its folder
	// Said are the keys of Lasting that the newest backup before had too:
	// the student heard them already (Finish). Never in a backup the
	// student asked for, which says every lack.
	Said []string `toml:"-"`
}

// Empty reports whether b holds nothing at all: no moment to go back to,
// only the mark that its lack was said (code review of 7o).
func (b About) Empty() bool { return len(b.Parts) == 0 }

// Unsaid is what b lacks that the student has not heard yet: Missing
// without the lines of the keys in Said.
func (b About) Unsaid() []string {
	out := slices.Clone(b.Missing)
	for _, key := range b.Said {
		if i := slices.Index(out, b.Lasting[key]); i >= 0 {
			out = slices.Delete(out, i, i+1)
		}
	}
	return out
}

// lasting is b.Lasting; none without b.
func (b *About) lasting() map[string]string {
	if b == nil {
		return nil
	}
	return b.Lasting
}

// asked reports whether the student asked for a backup of the occasion
// why, or one is made before kingo changes something on their word.
func asked(why string) bool { return slices.Contains([]string{Saved, Undo, Load}, why) }

// TooBig is the key of the files' lack when the project's files are too
// big together (MissLasting).
const TooBig = "files/too-big"

// The files in a folder of backups that are no backup: the lock, and the
// folders of backups being made.
const (
	lockFile     = ".lock"
	makingPrefix = ".making-"
)

// isBackup reports whether e may be a backup: a folder, not hidden.
func isBackup(e fs.DirEntry) bool { return e.IsDir() && !strings.HasPrefix(e.Name(), ".") }

// lockDir holds the lock of the folder of backups dir (and makes dir):
// one kingo at a time makes, or moves, a backup there.
func lockDir(dir string) (unlock func(), err error) { return fsx.Lock(filepath.Join(dir, lockFile)) }

// clearStopped deletes in dir what a backup that was stopped left.
func clearStopped(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), makingPrefix) {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// Has reports whether dir holds a backup that holds something (Empty):
// it reads only until it finds one.
func Has(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if b, err := read(filepath.Join(dir, e.Name())); isBackup(e) && err == nil && !b.Empty() {
			return true
		}
	}
	return false
}

const aboutFile = "about.toml"

// List are the backups in dir, newest first. A folder without a readable
// about.toml is none: one being made, or one kingo cannot read.
func List(dir string) ([]About, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []About
	for _, e := range entries {
		if !isBackup(e) {
			continue
		}
		b, err := read(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b About) int { return cmp.Or(b.When.Compare(a.When), strings.Compare(b.Dir, a.Dir)) })
	return out, nil
}

func read(dir string) (About, error) {
	data, err := os.ReadFile(filepath.Join(dir, aboutFile))
	if err != nil {
		return About{}, err
	}
	var b About
	if err := toml.Unmarshal(data, &b); err != nil {
		return About{}, err
	}
	b.Dir = dir
	return b, nil
}

func (b About) write(dir string) error {
	data, err := toml.Marshal(b)
	if err != nil {
		return err
	}
	return fsx.WriteFile(filepath.Join(dir, aboutFile), data, 0o600, 0o700)
}

// Open opens the part name of the backup, as it was before gzip.
func (b About) Open(name string) (io.ReadCloser, error) {
	f, err := os.Open(filepath.Join(b.Dir, filepath.FromSlash(name)))
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(name, ".gz") {
		return f, nil
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &unzipped{Reader: zr, f: f}, nil
}

type unzipped struct {
	*gzip.Reader
	f *os.File
}

func (u *unzipped) Close() error { return errors.Join(u.Reader.Close(), u.f.Close()) }

// The rule of what stays (Skizze, "Daten und Sicherungen"): the newest 10
// of kingo's own, and the newest of each day for 14 days; the student's
// own until they delete them; one from before an undo pushes out none and
// stays 14 days. n8n's executions stay in the newest 3 that have them.
const (
	keepNewest     = 10
	keepDays       = 14
	keepExecutions = 3
)

// Keep says which of list (newest first) go, and from which the executions
// go, at now.
func Keep(list []About, now time.Time) (drop, dropExecutions []About) {
	days := map[string]bool{}
	auto, withExecutions := 0, 0
	recent := func(b About) bool { return now.Sub(b.When) < keepDays*24*time.Hour }
	for _, b := range list {
		keep := true
		switch b.Why {
		case Saved:
		case Undo, Load:
			keep = recent(b)
		default:
			auto++
			day := b.When.In(now.Location()).Format(time.DateOnly)
			keep = auto <= keepNewest || recent(b) && !days[day]
			days[day] = true
		}
		if !keep {
			drop = append(drop, b)
			continue
		}
		if b.Executions {
			if withExecutions++; withExecutions > keepExecutions {
				dropExecutions = append(dropExecutions, b)
			}
		}
	}
	return drop, dropExecutions
}

// Prune applies Keep to the backups in dir, but for the backups in spare:
// kingo undo is about to read one of them (code review of 4g).
func Prune(dir string, now time.Time, spare ...string) error {
	list, err := List(dir)
	if err != nil {
		return err
	}
	drop, dropExecutions := Keep(list, now)
	spared := func(b About) bool { return slices.Contains(spare, b.Dir) }
	drop, dropExecutions = slices.DeleteFunc(drop, spared), slices.DeleteFunc(dropExecutions, spared)
	var errs []error
	for _, b := range drop {
		errs = append(errs, os.RemoveAll(b.Dir))
	}
	for _, b := range dropExecutions {
		errs = append(errs, os.Remove(filepath.Join(b.Dir, Executions)))
		b.Executions = false
		delete(b.Parts, Executions)
		errs = append(errs, b.write(b.Dir))
	}
	return errors.Join(errs...)
}

// Making is a backup being made.
type Making struct {
	dir, tmp string
	prev     *About // the newest backup there is
	unlock   func()

	mu    sync.Mutex
	about About
}

// Begin starts a backup in dir, the folder of the project's backups (its
// course's, or its own without a course). One kingo at a time makes one
// there; Begin waits while another does, and clears what one left that
// was stopped. about says what the backup is: its time, occasion, course.
func Begin(dir string, about About) (*Making, error) {
	if dir == "" { // else the lock and the backup would land where kp runs
		return nil, errors.New("kingo-pod has no folder for this backup")
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	clearStopped(dir)
	tmp, err := os.MkdirTemp(dir, makingPrefix)
	if err != nil {
		unlock()
		return nil, err
	}
	m := &Making{dir: dir, tmp: tmp, unlock: unlock, about: about}
	m.about.Parts = map[string]string{}
	if list, err := List(dir); err == nil && len(list) > 0 {
		m.prev = &list[0]
	}
	return m, nil
}

// Move puts the backups in from among those in to, while it holds the
// lock of both: the backups of a project without a course, when it gets
// one (part 7o). A name that to has already gets a free one, as in Finish.
// from stays, with its lock: a Begin that waits for it would else lock a
// file that is gone. A session that still runs under the project's old
// view may put one more backup there; the next Move takes it.
func Move(from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	unlockFrom, err := lockDir(from)
	if err != nil {
		return err
	}
	defer unlockFrom()
	unlockTo, err := lockDir(to)
	if err != nil {
		return err
	}
	defer unlockTo()
	clearStopped(from)
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if isBackup(e) {
			if err := os.Rename(filepath.Join(from, e.Name()), fsx.FreeName(to, e.Name(), "")); err != nil {
				return err
			}
		}
	}
	return nil
}

// Remove deletes the backups in dir under its lock, then, best effort, the
// lock and dir: the backups of a project that goes (code review of 7o).
func Remove(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	errs := []error{err}
	for _, e := range entries {
		if e.Name() != lockFile {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
		}
	}
	unlock()
	os.Remove(filepath.Join(dir, lockFile))
	os.Remove(dir)
	return errors.Join(errs...)
}

// Summer reads the bytes of a part and says their sum.
type Summer interface {
	io.Writer
	Sum() string
}

// Part writes the part name with what fill writes, gzipped when name ends
// in .gz. sum reads the same bytes, before gzip. A part the newest backup
// has with the same sum becomes a link to it.
func (m *Making) Part(name string, sum Summer, fill func(io.Writer) error) error {
	path, err := m.path(name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	var w io.Writer = f
	var gz *gzip.Writer
	if strings.HasSuffix(name, ".gz") {
		gz = gzip.NewWriter(f)
		w = gz
	}
	err = fill(io.MultiWriter(w, sum))
	if gz != nil {
		err = errors.Join(err, gz.Close())
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(path)
		return err
	}
	if s := sum.Sum(); !m.reuse(name, path, s) {
		m.note(name, s)
	}
	return nil
}

// PartSummed is Part for a part whose sum is known before it is written:
// fill runs only when the newest backup lacks it.
func (m *Making) PartSummed(name, sum string, fill func(io.Writer) error) error {
	path, err := m.path(name)
	if err != nil {
		return err
	}
	if m.reuse(name, path, sum) {
		return nil
	}
	return m.Part(name, known(sum), fill)
}

// PartBytes is PartSummed for a part held in memory: data, as it is.
func (m *Making) PartBytes(name string, data []byte) error {
	return m.PartSummed(name, SumOf(data), func(w io.Writer) error { _, err := w.Write(data); return err })
}

// reuse puts the newest backup's part name in path, in place of what is
// there, when it has the same sum, and notes the part; it reports whether
// it did. When it cannot (the newest lacks the file, or the disk has no
// links), path stays as it was: the part is written there, or will be.
func (m *Making) reuse(name, path, sum string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.prev == nil || m.prev.Parts[name] != sum {
		return false
	}
	link := path + ".link"
	os.Remove(link)
	if err := os.Link(filepath.Join(m.prev.Dir, filepath.FromSlash(name)), link); err != nil {
		return false
	}
	if err := os.Rename(link, path); err != nil {
		os.Remove(link)
		return false
	}
	m.about.Parts[name] = sum
	return true
}

// note notes the part name, written to the backup, with its sum.
func (m *Making) note(name, sum string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.about.Parts[name] = sum
}

// path is where the part name goes, with its folder.
func (m *Making) path(name string) (string, error) {
	path := filepath.Join(m.tmp, filepath.FromSlash(name))
	return path, os.MkdirAll(filepath.Dir(path), 0o700)
}

// Miss notes what the backup lacks, and why: "Langflow's flows: it did not
// answer".
func (m *Making) Miss(what string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.about.Missing = append(m.about.Missing, what)
}

// MissLasting is Miss for a reason that lasts until the student changes
// something, by its key (TooBig): Finish puts it in Said when the newest
// backup before lacked the same, so that it is said once, not at each
// session (code review of 7o).
func (m *Making) MissLasting(key, what string) {
	m.Miss(what)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.about.Lasting == nil {
		m.about.Lasting = map[string]string{}
	}
	m.about.Lasting[key] = what
}

// Abort throws away what was made.
func (m *Making) Abort() {
	os.RemoveAll(m.tmp)
	m.unlock()
}

// Finish puts the backup in place and applies the rule of what stays, at
// now, but for the backups in spare (Prune). A backup the same as the
// newest is not kept, unless the student asked for it: then kept is false,
// and the newest is returned.
func (m *Making) Finish(now time.Time, spare ...string) (b About, kept bool, err error) {
	defer m.Abort() // the folder is gone or renamed by then
	m.mu.Lock()
	b = m.about
	m.mu.Unlock()
	b.Same = same(b)
	b.Executions = b.Parts[Executions] != ""
	slices.Sort(b.Missing) // the parts are made at once
	for _, key := range slices.Sorted(maps.Keys(b.Lasting)) {
		if _, had := m.prev.lasting()[key]; had && !asked(b.Why) {
			b.Said = append(b.Said, key)
		}
	}
	// one the student made, or from before kingo changed something, is
	// kept by its own rule, even when it holds what the newest holds: the
	// newest may go sooner (code review of step 4). One that holds nothing
	// at all is no moment to go back to (code review of 7o).
	switch {
	case asked(b.Why) && b.Empty():
		return b, false, nil
	case m.prev != nil && m.prev.Same == b.Same && !asked(b.Why):
		return *m.prev, false, nil
	}
	if err := b.write(m.tmp); err != nil {
		return b, false, err
	}
	b.Dir = fsx.FreeName(m.dir, b.When.Local().Format("2006-01-02-150405")+"-"+b.Why, "")
	if err := os.Rename(m.tmp, b.Dir); err != nil {
		return b, false, err
	}
	return b, true, Prune(m.dir, now, spare...)
}

// same is the sum of a backup's files, databases and snapshots, without
// the executions: two backups with the same hold the same state. The
// workflows and flows as JSON do not count; they come from the databases.
func same(b About) string {
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(b.Parts)) {
		if name == Files || strings.HasPrefix(name, databases) && name != Executions || strings.HasPrefix(name, snapshots) {
			fmt.Fprintf(h, "%s %s\n", name, b.Parts[name])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// known is a Summer whose sum is known already.
type known string

func (known) Write(p []byte) (int, error) { return len(p), nil }
func (k known) Sum() string               { return string(k) }

// Plain sums the bytes as they are.
func Plain() Summer { return &plain{h: sha256.New()} }

// SumOf is the sum Plain gives of data.
func SumOf(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

type plain struct{ h hash.Hash }

func (p *plain) Write(b []byte) (int, error) { return p.h.Write(b) }
func (p *plain) Sum() string                 { return hex.EncodeToString(p.h.Sum(nil)) }
