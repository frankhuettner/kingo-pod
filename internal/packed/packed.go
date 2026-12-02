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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// AboutFile says what a packed file is.
const AboutFile = "kingo-pack.toml"

// AppsDir holds the workflows and flows.
const AppsDir = "apps"

// Apps are the apps whose items a packed file holds.
var Apps = []string{"n8n", "langflow"}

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
	app, file, ok := strings.Cut(rest, "/")
	id, json := strings.CutSuffix(file, ".json")
	return app, id, ok && json && slices.Contains(Apps, app) && id != "" && !strings.Contains(id, "/")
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

// Limits of what kingo reads of a packed file: a file of the project, and
// all of them; a workflow or flow, as a backup reads it.
var (
	MaxFile  int64 = 50 << 20
	MaxTotal int64 = 2 << 30
	MaxItem  int64 = 512 << 20
)

// ErrNotPacked: the file is no file that "Pack into one file" wrote.
var ErrNotPacked = errors.New("it is no file that kingo packed: it has no " + AboutFile)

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
		if !validName(name) {
			return nil, fmt.Errorf("it holds %q, which is no file of a project", name)
		}
		if !f.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is no plain file", name)
		}
		limit := MaxFile
		app, id, isItem := itemOf(name)
		if isItem {
			limit = MaxItem
		}
		if total += int64(f.UncompressedSize64); f.UncompressedSize64 > uint64(limit) || total > MaxTotal {
			return nil, fmt.Errorf("%s is too big", name)
		}
		switch {
		case name == AboutFile:
			data, err := readAll(f, limit)
			if err != nil {
				return nil, err
			}
			if err := toml.Unmarshal(data, &p.About); err != nil {
				return nil, fmt.Errorf("%s: %w", AboutFile, err)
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

// validName says whether name can be a file of a project: in it, not in a
// .git/ folder.
func validName(name string) bool {
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, `\`) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(name, "/"), func(p string) bool { return strings.EqualFold(p, ".git") })
}

// Open opens the entry e.
func (e Entry) Open() (io.ReadCloser, error) {
	r, err := e.f.Open()
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(r, int64(e.f.UncompressedSize64)), r}, nil
}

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
// Values under 12 characters count as none: they would match by chance.
func Holds(data []byte, secrets map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(secrets)) {
		if v := secrets[name]; len(v) >= 12 && bytes.Contains(data, []byte(v)) {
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
