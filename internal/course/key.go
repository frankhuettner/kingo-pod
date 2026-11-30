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
	`# The signing key of the course {{.Course}}, made by kingo on {{.Day}}.
# kingo course build signs each file for your students with it, and their
# kingo takes only files signed with it.
#
# Keep a copy in a safe place, such as your password manager. Never share
# it, and never put it in git or in the course folder. Without it, no new
# version reaches the students who installed the course: they would have to
# install it again.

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
	var b bytes.Buffer
	if err := keyHeader.Execute(&b, map[string]string{"Course": course, "Day": now.Format("2 January 2006")}); err != nil {
		return nil, false, err
	}
	body, err := toml.Marshal(keyFile{
		Course:  course,
		Public:  base64.StdEncoding.EncodeToString(pub),
		Private: base64.StdEncoding.EncodeToString(priv.Seed()),
	})
	if err != nil {
		return nil, false, err
	}
	b.Write(body)
	err = fsx.WriteNew(path, b.Bytes(), 0o600, 0o700)
	if errors.Is(err, fs.ErrExist) { // another kingo was quicker: its key holds
		k, err := LoadKey(path, course)
		return k, false, err
	}
	if err != nil {
		return nil, false, err
	}
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	return &Key{Course: course, Public: pub, private: priv}, true, nil
}

// LoadKey reads the signing key of the course at path. If someone made the
// file readable for others, kingo makes it private again.
func LoadKey(path, course string) (*Key, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no signing key for the course %s at %s. If you have a copy, put it there", course, path)
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file. kingo reads a signing key only from a file of its own", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("%s is readable by others and kingo cannot change that: %w", path, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	bad := func(why string) error {
		return fmt.Errorf("%s is not a signing key kingo can read: %s", path, why)
	}
	var f keyFile
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, bad(err.Error())
	}
	if f.Course != course {
		return nil, bad(fmt.Sprintf("it is the key of the course %q", f.Course))
	}
	seed, err := base64.StdEncoding.DecodeString(f.Private)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, bad("private is damaged")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	if f.Public != base64.StdEncoding.EncodeToString(pub) {
		return nil, bad("public and private do not belong together")
	}
	return &Key{Course: course, Public: pub, private: priv}, nil
}

// Sign signs msg with the private half.
func (k *Key) Sign(msg []byte) []byte { return ed25519.Sign(k.private, msg) }

// FingerprintOf is Fingerprint for a key in base64, as kingo keeps it.
func FingerprintOf(public string) string {
	pub, err := base64.StdEncoding.DecodeString(public)
	if err != nil || len(pub) != ed25519.PublicKeySize {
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
