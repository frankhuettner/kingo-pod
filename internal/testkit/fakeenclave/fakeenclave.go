// Package fakeenclave stands in for a Mac's Secure Enclave in tests (part
// 7d): an identity that opens what age locks to a tagged P-256 recipient
// (age1tag1…), as age-plugin-se's does, but with its private key in the
// identity itself, so that it works anywhere and asks no one. Enclave is
// the stand-in for keys.Enclave in-process; Main is a stand-in for the
// program age-plugin-se, which speaks the real plugin protocol (built from
// ./age-plugin-se).
package fakeenclave

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"filippo.io/age/plugin"
	"filippo.io/age/tag"
	"filippo.io/hpke"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// identity is a P-256 key, derived from seed.
type identity struct {
	seed []byte
	k    hpke.PrivateKey
}

func newIdentity(seed []byte) (*identity, error) {
	k, err := hpke.DHKEM(ecdh.P256()).DeriveKeyPair(seed)
	if err != nil {
		return nil, err
	}
	return &identity{seed: seed, k: k}, nil
}

// recipient is the age1tag1 recipient of i: the public key, compressed.
func (i *identity) recipient() (*tag.Recipient, error) {
	pub := i.k.PublicKey().Bytes() // 0x04 || X || Y
	if len(pub) != 65 {
		return nil, fmt.Errorf("public key of %d bytes", len(pub))
	}
	compressed := append([]byte{0x02 | pub[64]&1}, pub[1:33]...)
	return tag.NewClassicRecipient(compressed)
}

// strings gives the identity and the recipient as age-plugin-se writes
// them.
func (i *identity) strings() (id, rcpt string, err error) {
	r, err := i.recipient()
	if err != nil {
		return "", "", err
	}
	return plugin.EncodeIdentity("se", i.seed), r.String(), nil
}

var b64 = base64.RawStdEncoding.Strict()

// Unwrap opens a p256tag stanza, as age's own test identity does
// (filippo.io/age/tag/internal/tagtest).
func (i *identity) Unwrap(ss []*age.Stanza) ([]byte, error) {
	r, err := i.recipient()
	if err != nil {
		return nil, err
	}
	for _, s := range ss {
		if s.Type != "p256tag" || len(s.Args) != 2 {
			continue
		}
		tagArg, err1 := b64.DecodeString(s.Args[0])
		enc, err2 := b64.DecodeString(s.Args[1])
		if err1 != nil || err2 != nil || len(tagArg) != 4 || len(enc) != 65 || len(s.Body) != 32 {
			return nil, errors.New("malformed stanza")
		}
		want, err := r.Tag(enc)
		if err != nil {
			return nil, err
		}
		if subtle.ConstantTimeCompare(tagArg, want[:4]) != 1 {
			continue
		}
		hr, err := hpke.NewRecipient(enc, i.k, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte("age-encryption.org/p256tag"))
		if err != nil {
			return nil, err
		}
		if key, err := hr.Open(nil, s.Body); err == nil {
			return key, nil
		}
	}
	return nil, age.ErrIncorrectIdentity
}

// Make makes a new identity as age-plugin-se keygen prints it.
func Make() (string, error) {
	seed := make([]byte, 32)
	rand.Read(seed)
	i, err := newIdentity(seed)
	if err != nil {
		return "", err
	}
	id, rcpt, err := i.strings()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("# created: %s\n# access control: any biometry or passcode\n# public key: %s\n%s\n\n",
		time.Now().UTC().Format(time.RFC3339), rcpt, id), nil
}

func parse(s string) (*identity, error) {
	name, data, err := plugin.ParseIdentity(s)
	if err != nil || name != "se" {
		return nil, fmt.Errorf("no identity of age-plugin-se: %v", err)
	}
	return newIdentity(data)
}

// Enclave is a keys.Enclave that counts how often it opened something.
// Err, when set, is what Open answers (a cancelled Touch ID).
type Enclave struct {
	mu      sync.Mutex
	Opens   int
	Err     error
	MakeErr error // what Make answers (no Secure Enclave)
}

var _ keys.Enclave = (*Enclave)(nil)

func (e *Enclave) Make(context.Context) (string, string, error) {
	if e.MakeErr != nil {
		return "", "", e.MakeErr
	}
	text, err := Make()
	if err != nil {
		return "", "", err
	}
	return keys.ParseIdentityFile(text)
}

func (e *Enclave) Open(_ context.Context, identity, sealed string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Opens++
	if e.Err != nil {
		return "", e.Err
	}
	i, err := parse(identity)
	if err != nil {
		return "", err
	}
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), i)
	if err != nil {
		return "", err
	}
	v, err := io.ReadAll(r)
	return string(v), err
}

// Count is Opens, read under the lock.
func (e *Enclave) Count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Opens
}

// Build builds the stand-in program into dir and returns its path
// (dir/age-plugin-se), for a test.
func Build(t testing.TB, dir string) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	path := filepath.Join(dir, "age-plugin-se")
	out, err := exec.Command("go", "build", "-o", path, filepath.Join(filepath.Dir(file), "age-plugin-se")).CombinedOutput()
	if err != nil {
		t.Fatalf("build the stand-in for age-plugin-se: %v\n%s", err, out)
	}
	return path
}

// The stand-in program reads these: where it notes each opening, and
// what it answers.
const (
	LogVar       = "FAKE_AGE_PLUGIN_LOG"        // a file: one line per opened key
	NoEnclaveVar = "FAKE_AGE_PLUGIN_NO_ENCLAVE" // keygen fails as on a Mac without one
	CancelVar    = "FAKE_AGE_PLUGIN_CANCEL"     // opening fails as when Touch ID is cancelled
	GoneVar      = "FAKE_AGE_PLUGIN_GONE"       // the identity is not in this Secure Enclave
	FailVar      = "FAKE_AGE_PLUGIN_FAIL"       // opening fails with this text, as macOS's
)

// Main is the stand-in for the program age-plugin-se: keygen, --version,
// and the identity-v1 state machine of age's plugin protocol.
func Main() int {
	args := os.Args[1:]
	switch {
	case len(args) > 0 && args[0] == "--version":
		fmt.Println("v0.3.0 (kingo-pod's stand-in)")
		return 0
	case len(args) > 0 && args[0] == "keygen":
		if os.Getenv(NoEnclaveVar) != "" {
			fmt.Printf("%s: error: Secure Enclave not supported on this device\n", os.Args[0])
			return 255
		}
		text, err := Make()
		if err != nil {
			fmt.Printf("%s: error: %v\n", os.Args[0], err)
			return 255
		}
		fmt.Print(text)
		return 0
	}
	p, err := plugin.New("se")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	p.HandleIdentity(func(data []byte) (age.Identity, error) {
		if log := os.Getenv(LogVar); log != "" {
			if f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				fmt.Fprintln(f, "opened", time.Now().Format(time.RFC3339Nano))
				f.Close()
			}
		}
		switch {
		case os.Getenv(GoneVar) != "":
			return nil, errors.New("The operation couldn’t be completed. (CryptoKit.CryptoKitError error 3.)")
		case os.Getenv(CancelVar) != "":
			return failing{"Canceled by user."}, nil
		case os.Getenv(FailVar) != "":
			return failing{os.Getenv(FailVar)}, nil
		}
		return newIdentity(data)
	})
	return p.Main()
}

// failing answers as age-plugin-se does when Touch ID fails: macOS's
// words in a message, and no file key (Plugin.swift, runIdentityV1).
type failing struct{ said string }

func (f failing) Unwrap([]*age.Stanza) ([]byte, error) {
	return nil, errors.New(f.said)
}
