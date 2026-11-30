// Package keys keeps the keys a student types in once.
//
// They live in ~/.config/kingo/keys.toml, readable by the user only
// (decided 30 Nov 2026, Runde 34: the same key sits in n8n anyway, and the
// per-person limit bounds the damage). The agent never sees a key: nono
// fetches it with `kingo keys get` and puts it into the request.
//
// keys.toml changes only when the student changes a key. What a check
// found (credit, time) goes to ~/.local/state/kingo/checks.toml, so that
// a start of kc never rewrites the only copy of the keys.
package keys

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Kinds are the kinds of key kingo knows. A course may name more later.
var Kinds = []string{"openrouter"}

// ForAgents are the kinds of key kingo can give the agents. Each needs its
// own route in nono's proxy (internal/sandbox), which puts the key into the
// agent's requests.
var ForAgents = []string{"openrouter"}

// Key is one key with its short name ("course key", "my own").
type Key struct {
	Name  string    `toml:"name"`
	Kind  string    `toml:"kind"`
	Value string    `toml:"value"`
	Added time.Time `toml:"added"`
}

// ID is the key's name as kingo uses it in commands and profiles:
// lower case, spaces as hyphens ("course key" → "course-key").
func (k Key) ID() string { return ID(k.Name) }

// File is the content of keys.toml.
type File struct {
	Keys []Key `toml:"key"`
}

// ID turns a short name into its id.
func ID(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), "-")
}

// CheckName says whether a short name is fine: 1 to 32 letters, digits,
// spaces or hyphens, with at least one letter or digit.
func CheckName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("a key needs a short name, for example \"course key\"")
	}
	if len([]rune(name)) > 32 {
		return fmt.Errorf("%q is too long: at most 32 characters", name)
	}
	some := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			some = true
		case r == ' ' || r == '-':
		default:
			return fmt.Errorf("%q: use letters, digits, spaces and hyphens only", name)
		}
	}
	if !some {
		return fmt.Errorf("%q: a name needs a letter or a digit", name)
	}
	return nil
}

const header = "# kingo's keys. Readable by you only. Change them with: kingo keys\n\n"

// Load reads keys.toml. A missing file means no keys. If someone made the
// file readable for others, kingo makes it private again.
func Load(path string) (*File, error) {
	f := &File{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("%s is readable by others and kingo cannot change that: %w", path, err)
		}
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		var bad *toml.DecodeError
		if errors.As(err, &bad) {
			row, _ := bad.Position()
			return nil, fmt.Errorf("%s, line %d: %s", path, row, bad.Error())
		}
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// Save writes keys.toml in one step, readable by the user only.
func (f *File) Save(path string) error {
	body, err := toml.Marshal(f)
	if err != nil {
		return err
	}
	if err := fsx.WriteFile(path, append([]byte(header), body...), 0o600, 0o700); err != nil {
		return err
	}
	return os.Chmod(filepath.Dir(path), 0o700)
}

// Find returns the key with this name or id.
func (f *File) Find(nameOrID string) (Key, bool) {
	id := ID(nameOrID)
	for _, k := range f.Keys {
		if k.ID() == id {
			return k, true
		}
	}
	return Key{}, false
}

// Put adds a key, or replaces the key with the same id.
func (f *File) Put(k Key) error {
	if err := CheckName(k.Name); err != nil {
		return err
	}
	if !slices.Contains(Kinds, k.Kind) {
		return fmt.Errorf("kingo does not know keys of the kind %q (it knows %v)", k.Kind, Kinds)
	}
	k.Name = strings.TrimSpace(k.Name)
	k.Value = strings.TrimSpace(k.Value)
	if k.Value == "" {
		return errors.New("the key is empty")
	}
	for i := range f.Keys {
		if f.Keys[i].ID() == k.ID() {
			f.Keys[i] = k
			return nil
		}
	}
	f.Keys = append(f.Keys, k)
	return nil
}

// Remove removes the key with this name or id and reports whether it was there.
func (f *File) Remove(nameOrID string) bool {
	id := ID(nameOrID)
	n := len(f.Keys)
	f.Keys = slices.DeleteFunc(f.Keys, func(k Key) bool { return k.ID() == id })
	return len(f.Keys) != n
}

// Mask shows enough of a key to recognise it, and no more:
// "sk-or-v1-…3f9a".
func Mask(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 16 {
		return "…"
	}
	head := value[:3]
	if i := strings.LastIndex(value[:min(len(value)-8, 12)], "-"); i > 0 {
		head = value[:i+1]
	}
	return head + "…" + value[len(value)-4:]
}
