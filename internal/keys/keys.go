// Package keys keeps the keys a student types in once.
//
// They live in ~/.config/kingo-pod/keys.toml, readable by the user only
// (decided 30 Nov 2026, Runde 34: the same key sits in n8n anyway, and the
// per-person limit bounds the damage). The agent never sees a key: nono
// fetches it with `kp keys get` and puts it into the request. On a Mac,
// Touch ID may guard the keys (seal.go, part 7d): then keys.toml holds
// each key locked, and its name, its mask and its sum in the open.
//
// keys.toml changes only when the student changes a key. What a check
// found (credit, time) goes to ~/.local/state/kingo/checks.toml, so that
// a start of kc never rewrites the only copy of the keys.
package keys

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

// Kinds are the kinds of key kingo knows: it tells them by their beginning
// (KindOf) and asks the provider whether they work. A student may keep keys
// of any other kind too (Frank, 30 Nov: "ANT, OpenAI, Naver etc"), for
// Langflow and n8n (step 4); kingo keeps those as they are.
var Kinds = []string{"openrouter", "anthropic"}

// ForAgents are the kinds of key kingo can give the agents. Each needs its
// own route in nono's proxy (internal/sandbox), which puts the key into the
// agent's requests. Claude Code takes both; OpenCode only openrouter.
var ForAgents = []string{"openrouter", "anthropic"}

// Names of the kinds kingo knows, as the students read them.
var kindNames = map[string]string{"openrouter": "OpenRouter", "anthropic": "Anthropic"}

// KindName is how kingo names a kind in a sentence: "OpenRouter", or the
// kind itself for one it does not know.
func KindName(kind string) string {
	if n, ok := kindNames[kind]; ok {
		return n
	}
	return kind
}

// KindOf is the kind of a key by its beginning (sk-or-: OpenRouter's keys;
// sk-ant-api: Anthropic's API keys), or "" when kingo cannot tell. A token
// of a Claude login is no key for kingo: kcl keeps that one.
func KindOf(value string) (string, error) {
	switch {
	case strings.HasPrefix(value, "sk-or-"):
		return "openrouter", nil
	case strings.HasPrefix(value, "sk-ant-api"):
		return "anthropic", nil
	case strings.HasPrefix(value, "sk-ant-"):
		return "", errors.New("this is the token of a Claude login, not an API key. To use your Claude subscription, start Claude Code with kpcl. Then Claude Code keeps the login itself")
	}
	return "", nil
}

// CheckKind says whether kind can name a kind of key: a to z, 0 to 9 and
// hyphens, from a letter, at most 32 characters, for example openrouter.
func CheckKind(kind string) error {
	ok := len(kind) >= 1 && len(kind) <= 32 && kind[0] >= 'a' && kind[0] <= 'z'
	for _, r := range kind {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			ok = false
		}
	}
	if ok {
		return nil
	}
	return fmt.Errorf("%q cannot name a kind of key. Use only a to z, 0 to 9 and -, and start with a letter, for example openrouter", kind)
}

// CheckValue says whether value can be a key: one word of letters, digits
// and signs, as providers make them. A space or a line break in it is a
// slip of the copy, and would break the request it goes into.
func CheckValue(value string) error {
	switch {
	case value == "":
		return errors.New("the key is empty")
	case len(value) > 4096:
		return errors.New("this is too long for a key. Copy the key alone")
	case strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r > '~' }):
		return errors.New("a key is one word of letters, digits and signs. This one has a space, a line break or another character in it. Copy the key alone")
	}
	return nil
}

// Key is one key with its short name ("course key", "my own").
type Key struct {
	Name  string `toml:"name"`
	Kind  string `toml:"kind"`
	Value string `toml:"value,omitempty"` // "" when Touch ID guards the key
	// Sealed is the key locked with Touch ID (File.Seal): age, armored.
	// Shown is what it shows (sealedMask). Sum and Size, only for a key
	// long enough to show its end, let kp projects pack find it in a file
	// without opening it (a slow, salted sum: slowSum).
	Sealed string    `toml:"sealed,omitempty"`
	Shown  string    `toml:"shown,omitempty"`
	Sum    string    `toml:"sum,omitempty"`
	Size   int       `toml:"size,omitempty"`
	Added  time.Time `toml:"added"`
	// Model is the OpenRouter model the student chose for the key (part
	// 7q), "" for the course's; ModelName and ModelContext are what
	// OpenRouter said of it then (LookUpModel), so that a start needs no
	// network. Only a key with a model of its own has these lines: an
	// older kp refuses fields it does not know (see Stamp).
	Model        string `toml:"model,omitempty"`
	ModelName    string `toml:"model-name,omitempty"`
	ModelContext int    `toml:"model-context,omitempty"`
}

// ChosenModel is the model the student chose for k, if any.
func (k Key) ChosenModel() (Model, bool) {
	return Model{ID: k.Model, Name: k.ModelName, Context: k.ModelContext}, k.Model != ""
}

// Choose gives k the model m; Model{} goes back to the course's.
func (k *Key) Choose(m Model) { k.Model, k.ModelName, k.ModelContext = m.ID, m.Name, m.Context }

// Masked shows the key without its middle: "sk-or-v1-…3f9a". It never
// opens a sealed key.
func (k Key) Masked() string {
	if k.Value != "" {
		return Mask(k.Value)
	}
	return k.Shown
}

// IsSealed reports whether Touch ID guards the key: kingo must open it
// to use it.
func (k Key) IsSealed() bool { return k.Value == "" && k.Sealed != "" }

// Stamp stands for the key in kingo-pod's sums of the apps: its kind,
// name and the time it was added, which a new key changes. It holds
// nothing of the key, and stays when Touch ID turns on or off, so kp up
// then changes nothing and asks for no finger. No field of its own: an
// older kp refuses fields it does not know (DisallowUnknownFields), and
// would no longer read the keys (CI, apps-upgrade).
func (k Key) Stamp() string {
	h := sha256.Sum256([]byte(k.Kind + "\x00" + k.Name + "\x00" + k.Added.UTC().Format(time.RFC3339Nano)))
	return hex.EncodeToString(h[:8])
}

// FoundIn reports whether data holds the key; checked is false for a
// sealed key that shows too little to look for it without opening it.
// A key under MinSecret characters counts as not found: it would match
// by chance. A sealed key is found by its mask and length first, and
// only then by its slow sum.
func (f *File) FoundIn(k Key, data []byte) (found, checked bool) {
	if !k.IsSealed() {
		return len(k.Value) >= MinSecret && bytes.Contains(data, []byte(k.Value)), true
	}
	if k.Sum == "" || f.Seal == nil {
		return false, false
	}
	head, tail, _ := strings.Cut(k.Shown, "…")
	for i := 0; i+k.Size <= len(data); i++ {
		if head != "" {
			j := bytes.Index(data[i:], []byte(head))
			if j < 0 || i+j+k.Size > len(data) {
				return false, true
			}
			i += j
		}
		piece := data[i : i+k.Size]
		if bytes.HasSuffix(piece, []byte(tail)) && !bytes.ContainsFunc(piece, func(r rune) bool { return r <= ' ' || r > '~' }) &&
			slowSum(f.Seal.Salt, string(piece)) == k.Sum {
			return true, true
		}
	}
	return false, true
}

// ID is the key's name as kingo uses it in commands and profiles:
// lower case, spaces as hyphens ("course key" → "course-key").
func (k Key) ID() string { return ID(k.Name) }

// File is the content of keys.toml. With Seal, Touch ID guards the keys:
// Save locks each one.
type File struct {
	Seal *Seal `toml:"seal,omitempty"`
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
		return fmt.Errorf("%q is too long. A name has at most 32 characters", name)
	}
	some := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			some = true
		case r == ' ' || r == '-':
		default:
			return fmt.Errorf("%q has a sign that a name cannot have. Use only letters, digits, spaces and hyphens", name)
		}
	}
	if !some {
		return fmt.Errorf("%q cannot be a name, because a name needs a letter or a digit", name)
	}
	return nil
}

const header = "# kingo-pod's keys. Readable by you only. Change them with: kp keys\n\n"

// Load reads keys.toml. A missing file means no keys. If someone made the
// file readable for others, kingo makes it private again.
func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &File{}, nil
	}
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("%s is readable by others and kingo-pod cannot change that: %w", path, err)
		}
	}
	return parse(data, path)
}

// parse reads the content of keys.toml at path.
func parse(data []byte, path string) (*File, error) {
	f := &File{}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		var bad *toml.DecodeError
		if errors.As(err, &bad) {
			row, _ := bad.Position()
			return nil, fmt.Errorf("there is a mistake in line %d of %s: %s", row, path, bad.Error())
		}
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// Save writes keys.toml in one step, readable by the user only. With a
// Seal, it locks each key that is not locked yet: that needs no Touch ID,
// only opening does. It refuses a Seal of another Mac: a key locked to it
// could not be opened here (SetAside first).
func (f *File) Save(path string) error {
	if f.Seal.Foreign(ThisHost) {
		return ErrOtherMac
	}
	if f.Seal != nil {
		for i := range f.Keys {
			if err := f.Seal.lock(&f.Keys[i]); err != nil {
				return err
			}
		}
	}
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

// Accepts says why f cannot take k, or nil: its name, kind and value must
// do, its beginning must not say another kind, and a key that replaces
// one keeps its kind.
func (f *File) Accepts(k Key) error {
	if err := CheckName(k.Name); err != nil {
		return err
	}
	if err := CheckKind(k.Kind); err != nil {
		return err
	}
	value := strings.TrimSpace(k.Value)
	if err := CheckValue(value); err != nil {
		return err
	}
	seen, err := KindOf(value)
	switch {
	case err != nil:
		return err
	case seen != "" && seen != k.Kind:
		return fmt.Errorf("this looks like a key for %s, not for %s", KindName(seen), KindName(k.Kind))
	}
	if old, ok := f.Find(k.Name); ok && old.Kind != k.Kind {
		return fmt.Errorf("your key %q is for %s, and this one is for %s. Give the new key a name of its own", old.Name, KindName(old.Kind), KindName(k.Kind))
	}
	return nil
}

// OfKind are the keys of the kinds named.
func (f *File) OfKind(kinds ...string) []Key {
	var out []Key
	for _, k := range f.Keys {
		if slices.Contains(kinds, k.Kind) {
			out = append(out, k)
		}
	}
	return out
}

// Put adds a key, or replaces the key with the same id, if f accepts it.
func (f *File) Put(k Key) error {
	if err := f.Accepts(k); err != nil {
		return err
	}
	k.Name = strings.TrimSpace(k.Name)
	k.Value = strings.TrimSpace(k.Value)
	k.Sealed, k.Shown, k.Sum, k.Size = "", "", "", 0 // Save locks it anew
	for i := range f.Keys {
		if f.Keys[i].ID() == k.ID() {
			f.Keys[i] = k
			return nil
		}
	}
	f.Keys = append(f.Keys, k)
	return nil
}

// Unseal makes f plain again: open gives each sealed key, which keeps
// every other field. On an error f is as it was.
func (f *File) Unseal(open func(Key) (string, error)) error {
	keys := slices.Clone(f.Keys)
	for i, k := range keys {
		if !k.IsSealed() {
			continue
		}
		v, err := open(k)
		if err != nil {
			return err
		}
		k.Value, k.Sealed, k.Shown, k.Sum, k.Size = v, "", "", "", 0
		keys[i] = k
	}
	f.Keys, f.Seal = keys, nil
	return nil
}

// SetAside moves the locked keys of path aside, when they cannot be
// opened any more (another Mac, an erased one, a key of the Secure Enclave
// gone): kingo-pod deletes no key. The whole file goes to
// path.locked-<when> (0600); path keeps the open keys, without a seal. It
// returns the names of the keys set aside and that file.
func SetAside(path string, when time.Time) (names []string, aside string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	f, err := parse(data, path) // what goes aside is what is read: once
	if err != nil {
		return nil, "", err
	}
	aside = fsx.FreeName(filepath.Dir(path), filepath.Base(path)+".locked-"+when.Format("2006-01-02-1504"), "")
	if err := fsx.WriteFile(aside, data, 0o600, 0o700); err != nil {
		return nil, "", err
	}
	f.Keys = slices.DeleteFunc(f.Keys, func(k Key) bool {
		if k.IsSealed() {
			names = append(names, k.Name)
		}
		return k.IsSealed()
	})
	f.Seal = nil
	return names, aside, f.Save(path)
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
