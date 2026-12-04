package course

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Key is a teacher's signing key for one course: ed25519 from Go's
// standard library (Skizze, Runde 34, C). kingo course build signs with
// it; a student's kingo remembers the public half at the first install and
// takes only files signed with the private half.
type Key struct {
	Course  string
	Public  ed25519.PublicKey
	private ed25519.PrivateKey
}

type keyFile struct {
	Course  string `toml:"course"`
	Public  string `toml:"public"`
	Private string `toml:"private"` // the seed, 32 bytes
}

var keyHeader = template.Must(template.New("").Parse(
	`# This is the signing key of the course {{.Course}}. It was {{.How}} on {{.Day}}.
# kp course build signs each package for your students with it, and their
# kingo-pod takes only packages signed with it.
#
# Keep a copy in a safe place, such as your password manager. This command
# shows the key as one line of text for it: kp course keys show {{.Course}}
# Never share the key, and never put it in git or in the course folder.
# Without it, no new version reaches the students who installed the course:
# they would have to install it again.

`))

// NewKey makes a signing key for the course and writes it to path, readable
// by the user only. If path holds a key already, that key stays and NewKey
// returns it with made false: a new key would lock out every student who
// installed the course (plan of step 3, 3a).
func NewKey(path, course string, now time.Time) (k *Key, made bool, err error) {
	if _, err := os.Lstat(path); err == nil {
		k, err := LoadKey(path, course)
		return k, false, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, false, err
	}
	k = &Key{Course: course, Public: pub, private: priv}
	err = writeKey(path, k, "made by kingo-pod", now)
	if errors.Is(err, fs.ErrExist) { // another kingo was quicker: its key holds
		k, err := LoadKey(path, course)
		return k, false, err
	}
	if err != nil {
		return nil, false, err
	}
	return k, true, nil
}

// SaveKey writes k, read from its line, to path, where no key is: on
// another computer of the teacher.
func SaveKey(path string, k *Key, now time.Time) error {
	return writeKey(path, k, "added to this computer by kingo-pod", now)
}

// writeKey writes k to path, readable by the user only, and never over a
// file that is there.
func writeKey(path string, k *Key, how string, now time.Time) error {
	var b bytes.Buffer
	if err := keyHeader.Execute(&b, map[string]string{"Course": k.Course, "How": how, "Day": now.Format("2 January 2006")}); err != nil {
		return err
	}
	body, err := toml.Marshal(keyFile{
		Course:  k.Course,
		Public:  base64.StdEncoding.EncodeToString(k.Public),
		Private: base64.StdEncoding.EncodeToString(k.private.Seed()),
	})
	if err != nil {
		return err
	}
	b.Write(body)
	if err := fsx.WriteNew(path, b.Bytes(), 0o600, 0o700); err != nil {
		return err
	}
	return os.Chmod(filepath.Dir(path), 0o700)
}

// SetAside moves the key file at path out of the way, so that another key
// can take its place: a key is never made again, so kingo-pod keeps the
// old one, as <course>.key.replaced-<time> in the same folder. It returns
// the new place.
func SetAside(path string, now time.Time) (string, error) {
	aside := path + ".replaced-" + now.Format("2006-01-02-150405")
	if _, err := os.Lstat(aside); err == nil {
		return "", fmt.Errorf("%s is there already. Try again in a second", aside)
	}
	return aside, os.Rename(path, aside)
}

// LoadKey reads the signing key of the course at path. If someone made the
// file readable for others, kingo makes it private again.
func LoadKey(path, course string) (*Key, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no signing key for the course %s on this computer, at %s", course, path)
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file. kingo-pod reads a signing key only from a file of its own", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("%s is readable by others and kingo-pod cannot change that: %w", path, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	bad := func(why string) error {
		return fmt.Errorf("%s is not a signing key kingo-pod can read: %s", path, why)
	}
	var f keyFile
	if err := decodeStrict(data, &f); err != nil {
		return nil, bad(err.Error())
	}
	if f.Course != course {
		return nil, bad(fmt.Sprintf("it is the key of the course %q", f.Course))
	}
	seed, err := base64.StdEncoding.DecodeString(f.Private)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, bad("its private half is damaged")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	if f.Public != base64.StdEncoding.EncodeToString(pub) {
		return nil, bad("its public half and its private half do not belong together")
	}
	return &Key{Course: course, Public: pub, private: priv}, nil
}

// The signing key as one line of text, for a password manager (Frank, 4
// Dec 2026, "1. ja" to: the key stays random, kingo-pod shows it as one
// line, and a second command puts it on another computer; not a key made
// from a password, which anyone with a package could guess at home). The
// line holds the course, the private half, and a check of both, which
// catches a character copied wrong:
//
//	kingo-pod-key:abp-fmba-2027:<43 characters>:<4 characters>
const linePrefix = "kingo-pod-key:"

// Line is the key as one line of text.
func (k *Key) Line() string {
	return linePrefix + k.Course + ":" + base64.RawURLEncoding.EncodeToString(k.private.Seed()) + ":" + lineCheck(k.Course, k.Public)
}

// lineCheck: the first 16 bits of the SHA-256 of the course and the public half.
func lineCheck(course string, pub ed25519.PublicKey) string {
	sum := sha256.Sum256(append([]byte(course+"\x00"), pub...))
	return hex.EncodeToString(sum[:2])
}

// ParseLine reads a key from its line. Its errors never repeat the line:
// they reach the screen and kingo-pod's log.
func ParseLine(line string) (*Key, error) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, linePrefix) {
		return nil, fmt.Errorf("this is not a signing key from kingo-pod: its line begins with %s. Copy the whole line from your password manager", linePrefix)
	}
	damaged := errors.New("the line is damaged: a character is missing or wrong. Copy the whole line again from your password manager, and paste it without changes")
	parts := strings.Split(strings.TrimPrefix(line, linePrefix), ":")
	if len(parts) != 3 || CheckName(parts[0]) != nil {
		return nil, damaged
	}
	seed, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, damaged
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	if lineCheck(parts[0], pub) != parts[2] {
		return nil, damaged
	}
	return &Key{Course: parts[0], Public: pub, private: priv}, nil
}

// KeyCourses are the courses with a signing key in dir, by name.
func KeyCourses(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".key"); ok && e.Type().IsRegular() {
			names = append(names, name)
		}
	}
	return names, nil
}

// Sign signs msg with the private half.
func (k *Key) Sign(msg []byte) []byte { return ed25519.Sign(k.private, msg) }

// FingerprintOf is Fingerprint for a key in base64, as kingo keeps it.
func FingerprintOf(public string) string {
	pub, err := PublicKey(public)
	if err != nil {
		return "(damaged)"
	}
	return Fingerprint(pub)
}

// Fingerprint shows a public key short enough to compare by eye, as kingo
// shows it at a first install: "3f9a 1c2b 7d8e 0a11 c4f2" (the first 80
// bits of its SHA-256).
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	h := hex.EncodeToString(sum[:10])
	parts := make([]string, 0, 5)
	for i := 0; i < len(h); i += 4 {
		parts = append(parts, h[i:i+4])
	}
	return strings.Join(parts, " ")
}
