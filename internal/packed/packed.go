// Package packed is a project in one file (plan of step 4, part 4h): what
// "Pack into one file" in kingo projects writes, for handing in, for the
// team and for a new laptop, and what "Load a packed file" reads. A zip, so
// that a teacher opens it without kingo: the project's files as git holds
// them, n8n's workflows and Langflow's flows as their APIs give them
// (apps/n8n/<id>.json, apps/langflow/<id>.json), and kingo-pack.toml,
// which says what it is.
package packed

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// AboutFile says what a packed file is.
const AboutFile = "kingo-pack.toml"

// AppsDir holds the workflows and flows.
const AppsDir = "apps"

// Apps are the apps whose items a packed file holds.
var Apps = apps.ItemApps

// About is what kingo-pack.toml says.
type About struct {
	Project       string    `toml:"project"`
	Course        string    `toml:"course,omitempty"`
	CourseVersion string    `toml:"course-version,omitempty"`
	Apps          string    `toml:"apps,omitempty"` // the set of the apps' versions, the course's from
	Kingo         string    `toml:"kingo"`
	When          time.Time `toml:"when"`
}

// Item is the name of the workflow or flow id of the app app in a packed
// file: apps/n8n/<id>.json.
func Item(app, id string) string { return AppsDir + "/" + app + "/" + id + ".json" }

// itemOf is the app and the ID of the name, if it is an Item.
func itemOf(name string) (app, id string, ok bool) {
	rest, ok := strings.CutPrefix(name, AppsDir+"/")
	if !ok {
		return "", "", false
	}
	app, id, ok = backup.ItemOf(rest)
	return app, id, ok && slices.Contains(Apps, app) && !strings.Contains(id, "/")
}

// IsItem says whether name, a file of a project, would be read as a
// workflow or flow: such a file cannot go into a packed file.
func IsItem(name string) bool { _, _, ok := itemOf(name); return ok }

// Writer writes a packed file.
type Writer struct{ zw *zip.Writer }

// Create starts a packed file in w, with what it is.
func Create(w io.Writer, about About) (*Writer, error) {
	data, err := toml.Marshal(about)
	if err != nil {
		return nil, err
	}
	pw := &Writer{zw: zip.NewWriter(w)}
	return pw, pw.put(AboutFile, 0o644, about.When, bytes.NewReader(data))
}

// File adds the project's file name.
func (pw *Writer) File(name string, exec bool, when time.Time, r io.Reader) error {
	perm := fs.FileMode(0o644)
	if exec {
		perm = 0o755
	}
	return pw.put(name, perm, when, r)
}

// Item adds the workflow or flow id of the app app, as its API gave it.
func (pw *Writer) Item(app, id string, when time.Time, raw []byte) error {
	return pw.put(Item(app, id), 0o644, when, bytes.NewReader(raw))
}

func (pw *Writer) put(name string, perm fs.FileMode, when time.Time, r io.Reader) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: when}
	h.SetMode(perm)
	w, err := pw.zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// Close ends the packed file.
func (pw *Writer) Close() error { return pw.zw.Close() }

// Entry is a file of a packed file.
type Entry struct {
	Name string
	Exec bool
	f    *zip.File
}

// Packed is a packed file, opened.
type Packed struct {
	About About
	Files []Entry            // the project's files
	Items map[string][]Entry // the workflows (n8n) and flows (langflow), by app; Name is the ID
	zr    *zip.Reader
}

// Limits of what kingo reads of a packed file: a file of the project, as
// git takes it, and all of them; a workflow or flow, as a backup reads it.
var (
	MaxFile  int64 = project.MaxFile
	MaxTotal int64 = 2 << 30
	MaxItem  int64 = apps.MaxItems
)

// ErrNotPacked: the file is no file that "Pack into one file" wrote.
var ErrNotPacked = errors.New("it is not a file that kingo-pod packed. It has no " + AboutFile)

// Read reads the packed file in r, of size bytes. Only what a project can
// hold comes out of it: no path out of the project, no .git/, no links.
func Read(r io.ReaderAt, size int64) (*Packed, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	p := &Packed{Items: map[string][]Entry{}, zr: zr}
	var total int64
	found := false
	for _, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") && f.Mode().IsDir() {
			continue
		}
		if !project.ValidName(name) {
			return nil, fmt.Errorf("it holds %q, which cannot be a file of a project", name)
		}
		if !f.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a plain file", name)
		}
		limit := MaxFile
		app, id, isItem := itemOf(name)
		switch {
		case isItem:
			limit = MaxItem
		case name == AboutFile:
			limit = maxAbout
		}
		if total += int64(f.UncompressedSize64); f.UncompressedSize64 > uint64(limit) || total > MaxTotal {
			return nil, fmt.Errorf("%s is too big", name)
		}
		switch {
		case name == AboutFile:
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			p.About, err = aboutOf(r)
			r.Close()
			if err != nil {
				return nil, err
			}
			found = true
		case isItem:
			p.Items[app] = append(p.Items[app], Entry{Name: id, f: f})
		default:
			p.Files = append(p.Files, Entry{Name: name, Exec: f.Mode().Perm()&0o111 != 0, f: f})
		}
	}
	if !found {
		return nil, ErrNotPacked
	}
	return p, nil
}

// ReadAbout reads what kingo-pack.toml of the packed file at path says,
// for a list to choose from (part 7m). It reads only the zip's first
// entry, where Create puts kingo-pack.toml, and no more of it than
// maxAbout: a big or hostile zip in Downloads costs no more than a small
// one, and a zip whose first entry is not kingo-pack.toml is none that
// kingo-pod packed. Read checks the whole file before a load.
func ReadAbout(path string) (About, error) {
	f, err := os.Open(path)
	if err != nil {
		return About{}, err
	}
	defer f.Close()
	// the local file header (APPNOTE 4.3.7): 30 bytes, then the name and
	// an extra field; the sizes may be 0, with a data descriptor after the
	// data, as zip.Writer writes it, so the end comes from the deflated
	// data itself
	var h [30]byte
	if _, err := io.ReadFull(f, h[:]); err != nil {
		return About{}, ErrNotPacked
	}
	le := binary.LittleEndian
	nameLen, extraLen := int64(le.Uint16(h[26:])), int64(le.Uint16(h[28:]))
	name := make([]byte, len(AboutFile))
	if le.Uint32(h[0:]) != 0x04034b50 || le.Uint16(h[8:]) != zip.Deflate || nameLen != int64(len(AboutFile)) {
		return About{}, ErrNotPacked
	}
	if _, err := io.ReadFull(f, name); err != nil || string(name) != AboutFile {
		return About{}, ErrNotPacked
	}
	// deflate adds a few bytes at most to what it cannot shrink
	return aboutOf(flate.NewReader(io.NewSectionReader(f, 30+nameLen+extraLen, 2*maxAbout)))
}

// aboutOf reads kingo-pack.toml from r: at most maxAbout bytes.
func aboutOf(r io.Reader) (About, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxAbout+1))
	if err != nil {
		return About{}, err
	}
	if len(data) > maxAbout {
		return About{}, fmt.Errorf("%s is too big", AboutFile)
	}
	var about About
	if err := toml.Unmarshal(data, &about); err != nil {
		return About{}, fmt.Errorf("kingo-pod cannot read %s in it: %w", AboutFile, err)
	}
	return about, nil
}

// maxAbout is more than kingo-pack.toml ever holds.
const maxAbout = 64 << 10

// Read reads the entry e.
func (e Entry) Read() ([]byte, error) {
	limit := MaxFile
	if _, _, ok := itemOf(e.f.Name); ok {
		limit = MaxItem
	}
	return readAll(e.f, limit)
}

func readAll(f *zip.File, limit int64) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%s is too big", f.Name)
	}
	return data, err
}

// Holds says which of secrets (name → value) data holds; "" for none.
// Values under keys.MinSecret characters count as none: they would match
// by chance.
func Holds(data []byte, secrets map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(secrets)) {
		if v := secrets[name]; len(v) >= keys.MinSecret && bytes.Contains(data, []byte(v)) {
			return name
		}
	}
	return ""
}

// Name is the name of the packed file of the project name at when:
// "abp-team-2027-03-02-1140.zip".
func Name(project string, when time.Time) string {
	return path.Base(project) + "-" + when.Format("2006-01-02-1504") + ".zip"
}
