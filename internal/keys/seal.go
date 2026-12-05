package keys

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"filippo.io/age/plugin"
	"filippo.io/age/tag"
)

// Seal is how keys.toml locks its keys with Touch ID (part 7d; Frank, 6
// Dec 2026: "Jetzt, erst aus"). Each key is encrypted with age to
// Recipient, a tagged P-256 key that age encrypts to by itself, without
// the plugin (age >= 1.3.0). Only Identity opens it: a key that
// age-plugin-se keeps in this Mac's Secure Enclave, made with the access
// control any-biometry-or-passcode, so Touch ID or the Mac's password
// opens it, and a new finger breaks nothing. The Identity is useless on
// any other Mac (kSecAttrAccessibleWhenUnlockedThisDeviceOnly).
type Seal struct {
	Identity  string    `toml:"identity"`  // AGE-PLUGIN-SE-1…
	Recipient string    `toml:"recipient"` // age1tag1…
	Host      string    `toml:"host"`      // the Mac that made it (HostID)
	Made      time.Time `toml:"made"`
}

// lock seals k's value to the recipient and keeps what tells k without
// it. A key that is locked already stays as it is.
func (s *Seal) lock(k *Key) error {
	if k.Value == "" {
		return nil
	}
	r, err := tag.ParseRecipient(s.Recipient)
	if err != nil {
		return fmt.Errorf("keys.toml names a recipient that kingo-pod cannot use: %w", err)
	}
	var out bytes.Buffer
	aw := armor.NewWriter(&out)
	w, err := age.Encrypt(aw, r)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, k.Value); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := aw.Close(); err != nil {
		return err
	}
	k.Sealed, k.Shown, k.Sum, k.Size = out.String(), Mask(k.Value), Fingerprint(k.Value), len(k.Value)
	k.Value = ""
	return nil
}

// Enclave makes the identity of a Seal and opens what a Seal locked.
// SecureEnclave is the real one; the tests have stand-ins.
type Enclave interface {
	// Make makes a new identity in this Mac's Secure Enclave. It needs no
	// Touch ID.
	Make(ctx context.Context) (Seal, error)
	// Open opens one locked key: Touch ID or the Mac's password, once.
	Open(ctx context.Context, s Seal, sealed string) (string, error)
}

// What can go wrong when kingo-pod opens a key, in the students' words.
var (
	ErrCancelled = errors.New("Touch ID was cancelled, so kingo-pod could not open your key")
	ErrNoEnclave = errors.New("this Mac has no Secure Enclave, which Touch ID needs to guard your keys. It needs Touch ID or Apple silicon, and macOS 14 or newer")
	ErrOtherMac  = errors.New("Touch ID guarded your keys on another Mac, and this Mac cannot open them")
	ErrLocked    = errors.New("the Mac is locked or asks no one, so Touch ID could not ask you. Unlock it, then try again in a terminal")
	// ErrCannotOpen: macOS said something else; most likely the key in
	// the Secure Enclave is gone (the Mac was erased).
	ErrCannotOpen = errors.New("Touch ID could not open your key")
)

// AccessControl is how Touch ID guards the keys: Touch ID or the Mac's
// password; a finger added or removed later breaks nothing.
const AccessControl = "any-biometry-or-passcode"

// SecureEnclave is the Enclave of a Mac, through age-plugin-se.
type SecureEnclave struct {
	// Plugin is the path of age-plugin-se; it may download it first.
	Plugin func(ctx context.Context) (string, error)
	// Host names this Mac (HostID).
	Host func(ctx context.Context) string
	// Say tells the student what is about to ask: "Touch ID asks …".
	Say func(string)
}

// Make runs age-plugin-se keygen. The identity it prints opens nothing on
// another Mac.
func (e SecureEnclave) Make(ctx context.Context) (Seal, error) {
	path, err := e.Plugin(ctx)
	if err != nil {
		return Seal{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "keygen", "--access-control", AccessControl, "--recipient-type", "tag")
	cmd.Dir = os.TempDir()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Seal{}, pluginError(string(out), err)
	}
	s, err := ParseIdentityFile(string(out))
	if err != nil {
		return Seal{}, err
	}
	s.Host, s.Made = e.Host(ctx), time.Now().UTC().Truncate(time.Second)
	return s, nil
}

// ParseIdentityFile reads what age-plugin-se keygen prints: comments,
// one of them "# public key: age1tag1…", and the identity.
func ParseIdentityFile(text string) (Seal, error) {
	var s Seal
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "# public key: "):
			s.Recipient = strings.TrimPrefix(line, "# public key: ")
		case strings.HasPrefix(line, "AGE-PLUGIN-SE-1"):
			s.Identity = line
		}
	}
	if s.Identity == "" || !strings.HasPrefix(s.Recipient, "age1tag1") {
		return Seal{}, errors.New("age-plugin-se made no key that kingo-pod can use")
	}
	if _, err := tag.ParseRecipient(s.Recipient); err != nil {
		return Seal{}, fmt.Errorf("age-plugin-se made no key that kingo-pod can use: %w", err)
	}
	return s, nil
}

// pathMu: age finds a plugin on PATH only; kingo-pod puts its own
// age-plugin-se there for the moment it opens a key.
var pathMu sync.Mutex

// Open opens one locked key; Touch ID asks once.
func (e SecureEnclave) Open(ctx context.Context, s Seal, sealed string) (string, error) {
	if here := e.Host(ctx); s.Host != "" && here != "" && s.Host != here {
		return "", ErrOtherMac
	}
	path, err := e.Plugin(ctx)
	if err != nil {
		return "", err
	}
	// kingo-pod's own copy, never one that PATH finds elsewhere
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return "", errors.New("kingo-pod could not find its age-plugin-se, which opens your keys. Run kp update, then try again")
	}
	var said []string
	id, err := plugin.NewIdentity(s.Identity, &plugin.ClientUI{
		DisplayMessage: func(_, message string) error { said = append(said, message); return nil },
		RequestValue: func(_, prompt string, _ bool) (string, error) {
			return "", fmt.Errorf("age-plugin-se asked %q, and kingo-pod cannot answer", prompt)
		},
		Confirm: func(_, prompt, _, _ string) (bool, error) {
			return false, fmt.Errorf("age-plugin-se asked %q, and kingo-pod cannot answer", prompt)
		},
	})
	if err != nil {
		return "", fmt.Errorf("keys.toml names an identity that kingo-pod cannot use: %w", err)
	}
	if e.Say != nil {
		e.Say("Touch ID asks for your finger or your Mac's password, so that kingo-pod can open your key.")
	}
	pathMu.Lock()
	defer pathMu.Unlock()
	old := os.Getenv("PATH")
	os.Setenv("PATH", filepath.Dir(path)+string(os.PathListSeparator)+old)
	defer os.Setenv("PATH", old)
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), id)
	if err != nil {
		return "", pluginError(strings.Join(said, "\n"), err)
	}
	value, err := io.ReadAll(io.LimitReader(r, 8192))
	if err != nil {
		return "", pluginError(strings.Join(said, "\n"), err)
	}
	return string(value), nil
}

// pluginError says in the students' words what age-plugin-se said. Its
// texts come from macOS (LocalAuthentication, CryptoKit); kingo-pod knows
// some of them, and passes on the others.
func pluginError(said string, err error) error {
	all := strings.ToLower(said + " " + err.Error())
	switch {
	case strings.Contains(all, "secure enclave not supported"):
		return ErrNoEnclave
	case strings.Contains(all, "cancel"):
		return ErrCancelled
	case strings.Contains(all, "interaction is not allowed"), strings.Contains(all, "not interactive"), strings.Contains(all, "notinteractive"):
		return ErrLocked
	}
	var nf *plugin.NotFoundError
	if errors.As(err, &nf) {
		return errors.New("kingo-pod could not find its age-plugin-se, which opens your keys. Run kp update, then try again")
	}
	msg := strings.TrimSpace(said)
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("%w: %s. If this Mac was erased since you turned Touch ID on, the key in its Secure Enclave is gone. Then run kp setup --touch-id off, and paste your keys again", ErrCannotOpen, msg)
}
