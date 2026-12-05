package keys

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"filippo.io/age/tag"
	"golang.org/x/crypto/argon2"
)

// Touch ID for the keys (part 7d; Frank, 6 Dec 2026: "Jetzt, erst aus").
//
// The file has an age key of its own (X25519), made at random; each key
// is locked to it, so adding a key asks no one. That file key is locked
// to a key in this Mac's Secure Enclave, made by age-plugin-se with the
// access control any-biometry-or-passcode: Touch ID or the Mac's
// password, once per kp, opens the file key, and with it every key. The
// key in the Secure Enclave is useless on any other Mac
// (kSecAttrAccessibleWhenUnlockedThisDeviceOnly).

// Seal is keys.toml's [seal].
type Seal struct {
	Identity string `toml:"identity"` // AGE-PLUGIN-SE-1…: the key in the Secure Enclave
	Locked   string `toml:"locked"`   // the file key, locked to Identity (age, armored)
	To       string `toml:"to"`       // the file key's recipient (age1…): each key is locked to it
	Salt     string `toml:"salt"`     // for the keys' sums (Key.Sum)
	Host     string `toml:"host"`     // the Mac that made it (HostID)
}

// MinSecret: a key shorter than this counts as not found in a file: it
// would match by chance (packed.Holds, Key.FoundIn).
const MinSecret = 12

// knownHeads are the beginnings that tell a provider's key, which a
// sealed key may show: nothing secret in them.
var knownHeads = []string{"sk-or-v1-", "sk-or-", "sk-ant-api03-", "sk-ant-api", "sk-ant-"}

// minHidden is how many characters of a sealed key stay hidden at least,
// for kingo-pod to show its end and keep its sum: 32 of the letters and
// digits a provider uses are 128 bits and more.
const minHidden = 32

// sealedMask is what a sealed key shows: a provider's known beginning and
// its last 4 characters, and only when at least minHidden characters stay
// hidden (end); else "…" alone.
func sealedMask(value string) (mask string, end bool) {
	head := ""
	for _, h := range knownHeads {
		if strings.HasPrefix(value, h) {
			head = h
			break
		}
	}
	if len(value)-len(head)-4 < minHidden {
		return "…", false
	}
	return head + "…" + value[len(value)-4:], true
}

// slowSum is the sum of a sealed key that a copy of keys.toml shows:
// argon2id with the file's salt, 64 MiB, about 50 ms on an M3 (6 Dec
// 2026), so that guessing the hidden part stays out of reach (with
// minHidden characters it is anyway), and kp projects pack, which sums
// only what has the key's mask and length, stays quick.
func slowSum(salt, value string) string {
	s, _ := hex.DecodeString(salt)
	return hex.EncodeToString(argon2.IDKey([]byte(value), s, 3, 64*1024, 2, 32))
}

// lock locks k's value to the file key and keeps what tells k without
// it. A key that is locked already stays as it is.
func (s *Seal) lock(k *Key) error {
	if k.Value == "" {
		return nil
	}
	r, err := age.ParseX25519Recipient(s.To)
	if err != nil {
		return fmt.Errorf("keys.toml names a recipient that kingo-pod cannot use: %w", err)
	}
	sealed, err := encrypt(r, k.Value)
	if err != nil {
		return err
	}
	mask, end := sealedMask(k.Value)
	k.Sealed, k.Shown, k.Sum, k.Size = sealed, mask, "", 0
	if end { // long enough to be looked for in a file
		k.Sum, k.Size = slowSum(s.Salt, k.Value), len(k.Value)
	}
	k.Value = ""
	return nil
}

func encrypt(r age.Recipient, value string) (string, error) {
	var out bytes.Buffer
	aw := armor.NewWriter(&out)
	w, err := age.Encrypt(aw, r)
	if err == nil {
		_, err = io.WriteString(w, value)
	}
	if err == nil {
		err = w.Close()
	}
	if err == nil {
		err = aw.Close()
	}
	return out.String(), err
}

func decrypt(id age.Identity, sealed string) (string, error) {
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), id)
	if err != nil {
		return "", err
	}
	v, err := io.ReadAll(io.LimitReader(r, 8192))
	return string(v), err
}

// Enclave is the crypto of a Secure Enclave: make a key there, and open
// what was locked to it. SecureEnclave is the real one; the tests have
// stand-ins. Neither checks the Mac: Opener does.
type Enclave interface {
	// Make makes a key in the Secure Enclave; it needs no Touch ID. It
	// returns the identity and its recipient (age1tag1…).
	Make(ctx context.Context) (identity, recipient string, err error)
	// Open opens what was locked to identity: Touch ID, once.
	Open(ctx context.Context, identity, sealed string) (string, error)
}

// What can go wrong with Touch ID, in the students' words.
var (
	ErrCancelled = errors.New("Touch ID was cancelled, so kingo-pod could not open your keys")
	ErrNoEnclave = errors.New("this Mac has no Secure Enclave, which Touch ID needs to guard your keys. It needs Touch ID or Apple silicon, and macOS 14 or newer")
	ErrOtherMac  = errors.New("Touch ID guarded your keys on another Mac, and this Mac cannot open them")
	ErrLocked    = errors.New("the Mac is locked or asks no one, so Touch ID could not ask you. Unlock it, then try again in a terminal")
	// ErrNotInEnclave: age-plugin-se could not load the key from this
	// Mac's Secure Enclave (an error of the kind "identity" in age's
	// plugin protocol): the Mac was erased, or the key is from another.
	ErrNotInEnclave = errors.New("this Mac's Secure Enclave does not have the key that locked your keys any more (the Mac was erased, or the keys come from another Mac)")
	errNoPlugin     = errors.New("kingo-pod could not find its age-plugin-se, which opens your keys. Run kp update, then try again")
)

// AccessControl is how Touch ID guards the keys: Touch ID or the Mac's
// password; a finger added or removed later breaks nothing.
const AccessControl = "any-biometry-or-passcode"

// SecureEnclave is this Mac's Secure Enclave, through age-plugin-se.
type SecureEnclave struct {
	// Plugin is the path of kingo-pod's age-plugin-se; it may download it
	// first.
	Plugin func(ctx context.Context) (string, error)
	// AccessControl for Make; "": AccessControl. The CI's test takes none.
	AccessControl string
	// Say tells the student what is about to ask.
	Say func(string)
}

func (e SecureEnclave) plugin(ctx context.Context) (string, error) {
	path, err := e.Plugin(ctx)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return "", errNoPlugin
	}
	return path, nil
}

// Make runs age-plugin-se keygen.
func (e SecureEnclave) Make(ctx context.Context) (string, string, error) {
	path, err := e.plugin(ctx)
	if err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ac := e.AccessControl
	if ac == "" {
		ac = AccessControl
	}
	cmd := exec.CommandContext(ctx, path, "keygen", "--access-control", ac, "--recipient-type", "tag")
	cmd.Dir = os.TempDir()
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(strings.ToLower(string(out)), "secure enclave not supported") {
			return "", "", ErrNoEnclave
		}
		return "", "", fmt.Errorf("age-plugin-se could not make a key in this Mac's Secure Enclave: %s", cause(string(out), err))
	}
	return ParseIdentityFile(string(out))
}

// ParseIdentityFile reads what age-plugin-se keygen prints: comments, one
// of them "# public key: age1tag1…", and the identity.
func ParseIdentityFile(text string) (identity, recipient string, err error) {
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "# public key: "):
			recipient = strings.TrimPrefix(line, "# public key: ")
		case strings.HasPrefix(line, "AGE-PLUGIN-SE-1"):
			identity = line
		}
	}
	if identity == "" || !strings.HasPrefix(recipient, "age1tag1") {
		return "", "", errors.New("age-plugin-se made no key that kingo-pod can use")
	}
	if _, err := tag.ParseRecipient(recipient); err != nil {
		return "", "", fmt.Errorf("age-plugin-se made no key that kingo-pod can use: %w", err)
	}
	return identity, recipient, nil
}

// Open opens one thing locked to identity, through age-plugin-se.
func (e SecureEnclave) Open(ctx context.Context, identity, sealed string) (string, error) {
	path, err := e.plugin(ctx)
	if err != nil {
		return "", err
	}
	if e.Say != nil {
		e.Say("Touch ID asks for your finger or your Mac's password, so that kingo-pod can open your keys.")
	}
	id := &pluginIdentity{ctx: ctx, path: path, identity: identity}
	v, err := decrypt(id, sealed)
	if err != nil {
		return "", openError(id, err)
	}
	return v, nil
}

// openError says in the students' words what age-plugin-se said. Its
// texts come from macOS (LocalAuthentication, CryptoKit); kingo-pod knows
// some, and passes on the others with the real cause.
func openError(id *pluginIdentity, err error) error {
	said := strings.Join(id.said, "; ")
	all := strings.ToLower(said + " " + err.Error())
	switch {
	case strings.Contains(all, "cancel"):
		return ErrCancelled
	case strings.Contains(all, "interaction is not allowed"), strings.Contains(all, "not interactive"), strings.Contains(all, "notinteractive"):
		return ErrLocked
	case id.notInEnclave != "":
		return fmt.Errorf("%w. age-plugin-se said: %s", ErrNotInEnclave, id.notInEnclave)
	}
	return fmt.Errorf("Touch ID could not open your keys: %s", cause(said, err))
}

// cause is what a program said, or else the error.
func cause(said string, err error) string {
	if s := strings.TrimSpace(said); s != "" {
		return s
	}
	return err.Error()
}

// Opener opens the keys of a file: the file key once per kp (one Touch
// ID), then each key with it. A failed or cancelled Touch ID is not
// asked again in the same kp: the apps beside a start would otherwise ask
// once more. Host names this Mac (ThisHost), asked only for a seal that
// names one: a seal made on another is refused before anything asks.
type Opener struct {
	Enclave Enclave
	Host    func() string

	mu     sync.Mutex
	locked string              // the file key it opened, locked
	id     *age.X25519Identity // and opened
	err    error               // or why it could not
}

// Seal makes a seal: a key in the Secure Enclave, a file key locked to
// it, and a salt. It needs no Touch ID.
func (o *Opener) Seal(ctx context.Context) (*Seal, error) {
	identity, recipient, err := o.Enclave.Make(ctx)
	if err != nil {
		return nil, err
	}
	r, err := tag.ParseRecipient(recipient)
	if err != nil {
		return nil, err
	}
	fileKey, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, err
	}
	locked, err := encrypt(r, fileKey.String())
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	host := ""
	if o.Host != nil {
		host = o.Host()
	}
	return &Seal{Identity: identity, Locked: locked, To: fileKey.Recipient().String(), Salt: hex.EncodeToString(salt), Host: host}, nil
}

// Identity is the file key of s, opened: Touch ID once per Opener.
func (o *Opener) Identity(ctx context.Context, s *Seal) (*age.X25519Identity, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.locked == s.Locked && (o.id != nil || o.err != nil) {
		return o.id, o.err
	}
	if s.Foreign(o.Host) {
		return nil, ErrOtherMac
	}
	v, err := o.Enclave.Open(ctx, s.Identity, s.Locked)
	if err != nil {
		if ctx.Err() == nil { // Ctrl-C is no answer to remember
			o.locked, o.id, o.err = s.Locked, nil, err
		}
		return nil, err
	}
	id, err := age.ParseX25519Identity(strings.TrimSpace(v))
	if err != nil {
		return nil, errors.New("keys.toml holds a file key that kingo-pod cannot read")
	}
	o.locked, o.id = s.Locked, id
	return id, nil
}

// Value is k itself: as f holds it, or opened.
func (o *Opener) Value(ctx context.Context, f *File, k Key) (string, error) {
	if !k.IsSealed() {
		return k.Value, nil
	}
	if f.Seal == nil {
		return "", fmt.Errorf("keys.toml holds your key %q locked, but not how to open it. Paste it again: kp keys add %q --replace", k.Name, k.Name)
	}
	id, err := o.Identity(ctx, f.Seal)
	if err != nil {
		return "", err
	}
	return OpenWith(id, k)
}

// OpenWith opens a sealed key with the file key.
func OpenWith(id *age.X25519Identity, k Key) (string, error) {
	v, err := decrypt(id, k.Sealed)
	if err != nil {
		return "", fmt.Errorf("kingo-pod could not open your key %q with the key of keys.toml: %w. Paste it again: kp keys add %q --replace", k.Name, err, k.Name)
	}
	return v, nil
}

// Foreign reports whether s was made on another Mac than host names; host
// is asked only when s names one.
func (s *Seal) Foreign(host func() string) bool {
	if s == nil || s.Host == "" || host == nil {
		return false
	}
	here := host()
	return here != "" && here != s.Host
}

// thisHost is HostID, asked once per kp.
var thisHost = sync.OnceValue(func() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return HostID(ctx)
})

// ThisHost names this Mac (HostID), once per kp; "" when it cannot tell.
func ThisHost() string { return thisHost() }
