// Package project knows kingo's projects: the list in projects.toml, the
// files kingo puts into a project folder, and git.
//
// A project is a folder to work in with a coding agent (Skizze, "Drei
// Wörter"). Each has an ID, written into the first line of its AGENTS.md:
// there kingo finds a project whose folder moved (Skizze, Runde 34, V8).
// The agents' own folders for a project are named after the ID, so a moved
// folder keeps them (docs/sandbox.md).
package project

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Project is one project kingo knows.
type Project struct {
	Name  string    `toml:"name"`
	Dir   string    `toml:"dir"`
	ID    string    `toml:"id"`
	Added time.Time `toml:"added"`
	// Keys names the key of each kind the project uses ("openrouter" →
	// "course-key"); one per kind (Skizze, "Keys pro Projekt").
	Keys map[string]string `toml:"keys,omitempty"`
	// Agents is the kind of key the agents take when the project has keys
	// of two kinds they can use (Frank, 30 Nov: "Agents use: …"); "" for
	// OpenRouter's, the course's.
	Agents string `toml:"agents,omitempty"`
	// AgentsMD is the SHA-256 of the AGENTS.md kingo wrote last: a file
	// that differs was changed by someone else (Ensure).
	AgentsMD string `toml:"agents-md,omitempty"`
	// Course is the project's course, if it has one; CourseVersion the
	// version kingo put in last, noted only when all of it went in (plan
	// of step 3).
	Course        string `toml:"course,omitempty"`
	CourseVersion string `toml:"course-version,omitempty"`
	// Folders are more folders the agents may use in this project, until
	// the student takes them away (Frank, 30 Nov: "weitere ordner zu einem
	// project freigeben (read/write)").
	Folders []Folder `toml:"folder,omitempty"`
	// Browser: the agents get a browser they drive themselves, Playwright's
	// MCP server with the locks of clickthrough (part 7c; Frank, 6 Dec 2026:
	// "pro Projekt einschaltbar"). Off by default: its tools cost room in
	// every request to the model.
	Browser bool `toml:"browser,omitempty"`
}

// Folder is one more folder of a project: to read, or to read and write.
type Folder struct {
	Dir   string `toml:"dir"` // full path, links resolved
	Write bool   `toml:"write,omitempty"`
}

// How says what the agents may do in f: "read", or "read and write".
func (f Folder) How() string {
	if f.Write {
		return "read and write"
	}
	return "read"
}

// List is the content of projects.toml.
type List struct {
	Projects []Project `toml:"project"`
}

const listHeader = "# The projects kingo-pod knows. kingo-pod writes this file; change it with: kp projects\n\n"

// Load reads the list; a missing file is an empty list.
func Load(path string) (*List, error) {
	l := &List{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := toml.Unmarshal(data, l); err != nil {
		return nil, fmt.Errorf("kingo-pod cannot read %s: %w", path, err)
	}
	return l, nil
}

// Save writes the list in one step.
func (l *List) Save(path string) error {
	body, err := toml.Marshal(l)
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte(listHeader), body...), 0o600, 0o700)
}

// NewID is a fresh project ID: ten letters and digits, short enough for
// the paths under it (macOS allows 104 bytes for the path of a Unix socket,
// and TMPDIR lies in the project's cache folder).
func NewID() string { return strings.ToLower(rand.Text()[:10]) }

// ValidID reports whether id looks like one NewID makes.
func ValidID(id string) bool {
	if len(id) != 10 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '2' && r <= '7') {
			return false
		}
	}
	return true
}

// ByCourse is the project of the course name, or nil.
func (l *List) ByCourse(name string) *Project {
	for i := range l.Projects {
		if l.Projects[i].Course == name {
			return &l.Projects[i]
		}
	}
	return nil
}

// ByID is the project with this ID, or nil.
func (l *List) ByID(id string) *Project {
	for i := range l.Projects {
		if l.Projects[i].ID == id {
			return &l.Projects[i]
		}
	}
	return nil
}

// Add puts a project on the list.
func (l *List) Add(p Project) { l.Projects = append(l.Projects, p) }

// Remove takes a project off the list; its folder stays.
func (l *List) Remove(id string) {
	l.Projects = slices.DeleteFunc(l.Projects, func(p Project) bool { return p.ID == id })
}

// Find is the project that holds dir: the nearest folder at or above dir,
// below home, that is a project on the list. A folder whose AGENTS.md names
// a project on the list that no longer is at its old place is that project,
// moved; the list follows it (moved is true). A copy, whose original still
// carries the same ID, is no project.
func (l *List) Find(dir, home string) (p *Project, moved bool) {
	for d := dir; d != home && d != filepath.Dir(d); d = filepath.Dir(d) {
		for i := range l.Projects {
			if l.Projects[i].Dir == d {
				return &l.Projects[i], false
			}
		}
		id := ReadID(d)
		if id == "" {
			continue
		}
		if q := l.ByID(id); q != nil && ReadID(q.Dir) != id {
			q.Dir = d
			return q, true
		}
	}
	return nil, false
}
