package course

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Install is a course kingo installed: where it comes from, whose key signs
// it, its password, and the newest version kingo took (plan of step 3,
// "Wo was liegt": courses.toml beside the keys, readable by the student
// only; the agent does not reach that folder).
type Install struct {
	Name string `toml:"name"`
	// Address is where its new versions come from; "" for a course
	// installed from a file (behind a login): it gets no update by itself.
	Address string `toml:"address,omitempty"`
	Public  string `toml:"public"` // the teacher's key, base64, as the head has it
	// Password opens its files, for the updates (Skizze: "Das Passwort des
	// Kurses merkt sich kingo für Updates").
	Password string    `toml:"password,omitempty"`
	Version  string    `toml:"version"` // the newest version kingo took
	SHA256   string    `toml:"sha256"`  // that file's payload
	Added    time.Time `toml:"added"`
}

// Installs is the content of courses.toml.
type Installs struct {
	Courses []Install `toml:"course"`
}

const installsHeader = "# The courses kingo installed. Readable by you only: it holds their passwords.\n\n"

// LoadInstalls reads courses.toml; a missing file is none.
func LoadInstalls(path string) (*Installs, error) {
	l := &Installs{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(l); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

// Save writes courses.toml in one step, readable by the student only.
func (l *Installs) Save(path string) error {
	body, err := toml.Marshal(l)
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte(installsHeader), body...), 0o600, 0o700)
}

// Find is the course name, or nil.
func (l *Installs) Find(name string) *Install {
	for i := range l.Courses {
		if l.Courses[i].Name == name {
			return &l.Courses[i]
		}
	}
	return nil
}

// Put adds a course, or replaces the one with its name.
func (l *Installs) Put(c Install) {
	if i := slices.IndexFunc(l.Courses, func(x Install) bool { return x.Name == c.Name }); i >= 0 {
		l.Courses[i] = c
		return
	}
	l.Courses = append(l.Courses, c)
}

// Remove takes the course name off the list and says whether it was there.
func (l *Installs) Remove(name string) bool {
	n := len(l.Courses)
	l.Courses = slices.DeleteFunc(l.Courses, func(c Install) bool { return c.Name == name })
	return len(l.Courses) != n
}
