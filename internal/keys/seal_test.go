package keys_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

const (
	orKey  = "sk-or-v1-0123456789abcdef0123456789abcdef3f9a"
	antKey = "sk-ant-api03-0123456789abcdef0123456789abcdefAb12"
)

// sealedFile is keys.toml with two keys, locked with Touch ID's stand-in.
func sealedFile(t *testing.T, e keys.Enclave) (string, *keys.File) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kingo-pod", "keys.toml")
	seal, err := e.Make(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f := &keys.File{Seal: &seal}
	for _, k := range []keys.Key{{Name: "course key", Kind: "openrouter", Value: orKey}, {Name: "claude", Kind: "anthropic", Value: antKey}} {
		if err := f.Put(k); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	return path, f
}

// The file holds no key, but each key's name, mask, sum and length; it
// opens with the identity, and a key added later is locked by Save, with
// no Touch ID (age locks to the recipient by itself).
func TestSealLocksAndOpens(t *testing.T) {
	e := &fakeenclave.Enclave{}
	path, _ := sealedFile(t, e)
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), orKey) || strings.Contains(string(data), antKey) || !strings.Contains(string(data), "[seal]") {
		t.Fatalf("keys.toml:\n%s", data)
	}
	f, err := keys.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := f.Find("course key")
	if !k.IsSealed() || k.Value != "" || k.Masked() != "sk-or-v1-…3f9a" || k.Sum != keys.Fingerprint(orKey) || k.Size != len(orKey) || k.Print() != keys.Fingerprint(orKey) {
		t.Fatalf("%+v", k)
	}
	if e.Opens != 0 {
		t.Errorf("load and mask opened a key %d times", e.Opens)
	}
	v, err := e.Open(context.Background(), *f.Seal, k.Sealed)
	if err != nil || v != orKey {
		t.Fatalf("open: %q %v", v, err)
	}
	before := k.Sealed
	f.Put(keys.Key{Name: "mine", Kind: "naver", Value: "naver-0123456789abcdef"})
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	f, _ = keys.Load(path)
	k, _ = f.Find("course key")
	mine, _ := f.Find("mine")
	if k.Sealed != before || !mine.IsSealed() || e.Opens != 1 {
		t.Errorf("a key locked before changed, or the new one is open: %+v %+v, %d opens", k, mine, e.Opens)
	}
	if v, err := e.Open(context.Background(), *f.Seal, mine.Sealed); err != nil || v != "naver-0123456789abcdef" {
		t.Errorf("the new key: %q %v", v, err)
	}
}

// Packing finds a locked key in a file by its mask, length and sum,
// without Touch ID; a key with the same beginning and end is not it.
func TestFoundIn(t *testing.T) {
	e := &fakeenclave.Enclave{}
	path, _ := sealedFile(t, e)
	f, _ := keys.Load(path)
	k, _ := f.Find("course key")
	other := "sk-or-v1-ffffffffffffffffffffffffffffffff3f9a"
	for data, want := range map[string]bool{
		`{"key":"` + orKey + `"}`:      true,
		orKey:                          true,
		"x " + other + " y":            false,
		orKey[:20]:                     false,
		"sk-or-v1- " + orKey[9:]:       false,
		strings.Repeat("sk-or-v1-", 3): false,
	} {
		if got := k.FoundIn([]byte(data)); got != want {
			t.Errorf("%q: %t", data, got)
		}
	}
	plain := keys.Key{Name: "p", Kind: "openrouter", Value: orKey}
	if !plain.FoundIn([]byte("a"+orKey)) || plain.FoundIn([]byte(other)) {
		t.Error("the open key")
	}
	if e.Opens != 0 {
		t.Errorf("FoundIn opened a key")
	}
}

func TestParseIdentityFile(t *testing.T) {
	text, err := fakeenclave.Make()
	if err != nil {
		t.Fatal(err)
	}
	s, err := keys.ParseIdentityFile(text)
	if err != nil || !strings.HasPrefix(s.Identity, "AGE-PLUGIN-SE-1") || !strings.HasPrefix(s.Recipient, "age1tag1") {
		t.Fatalf("%+v %v", s, err)
	}
	for _, bad := range []string{"", "age-plugin-se: error: Secure Enclave not supported on this device\n", "# public key: age1se1qg8vwwqhztnh3vpt2nf2xwn7famktxlmp0nmkfltp8lkvzp8nafkqleh258\nAGE-PLUGIN-SE-1XYZ\n"} {
		if _, err := keys.ParseIdentityFile(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// The session answers only with its token and for its key; without the
// variables kp keys get is outside a session.
func TestSession(t *testing.T) {
	s, err := keys.Serve(filepath.Join(t.TempDir(), "run"), "course-key", orKey)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, kv := range s.Env() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	fi, err := os.Stat(filepath.Dir(env[keys.SessionVar]))
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the socket's folder: %v %v", fi, err)
	}
	if v, err := keys.Fetch(func(k string) string { return env[k] }, "course-key"); err != nil || v != orKey {
		t.Errorf("fetch: %q %v", v, err)
	}
	if v, err := keys.Fetch(func(k string) string { return env[k] }, "claude"); err == nil || v != "" {
		t.Errorf("another key: %q %v", v, err)
	}
	wrong := map[string]string{keys.SessionVar: env[keys.SessionVar], keys.TokenVar: strings.Repeat("0", 64)}
	if v, err := keys.Fetch(func(k string) string { return wrong[k] }, "course-key"); err == nil || v != "" {
		t.Errorf("a wrong token: %q %v", v, err)
	}
	if _, err := keys.Fetch(func(string) string { return "" }, "course-key"); !errors.Is(err, keys.ErrNoSession) {
		t.Errorf("no session: %v", err)
	}
	s.Close()
	if _, err := os.Stat(filepath.Dir(env[keys.SessionVar])); !os.IsNotExist(err) {
		t.Errorf("the socket's folder stayed: %v", err)
	}
	if _, err := keys.Fetch(func(k string) string { return env[k] }, "course-key"); err == nil {
		t.Error("an ended session answered")
	}
}

// A folder too deep for a socket's path: the session goes to the
// temporary folder.
func TestSessionDeepFolder(t *testing.T) {
	deep := filepath.Join(t.TempDir(), strings.Repeat("d", 60), strings.Repeat("e", 60))
	s, err := keys.Serve(deep, "k", "value-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	env := s.Env()
	if path := strings.TrimPrefix(env[0], keys.SessionVar+"="); len(path) > 100 || strings.HasPrefix(path, deep) {
		t.Errorf("socket at %s", path)
	}
}

// buildPlugin builds the stand-in for age-plugin-se, the program.
func buildPlugin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "age-plugin-se"), "../testkit/fakeenclave/age-plugin-se").CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return filepath.Join(dir, "age-plugin-se")
}

// SecureEnclave with the stand-in program: keygen, and opening through
// age's plugin protocol, as with the real age-plugin-se; its errors in the
// students' words.
func TestSecureEnclaveWithThePlugin(t *testing.T) {
	plugin := buildPlugin(t)
	log := filepath.Join(t.TempDir(), "opened.log")
	t.Setenv(fakeenclave.LogVar, log)
	e := keys.SecureEnclave{
		Plugin: func(context.Context) (string, error) { return plugin, nil },
		Host:   func(context.Context) string { return "this-mac" },
	}
	path, _ := sealedFile(t, e)
	f, _ := keys.Load(path)
	if f.Seal.Host != "this-mac" || f.Seal.Made.IsZero() || f.Seal.Made.After(time.Now()) {
		t.Errorf("seal: %+v", f.Seal)
	}
	k, _ := f.Find("claude")
	if v, err := e.Open(context.Background(), *f.Seal, k.Sealed); err != nil || v != antKey {
		t.Fatalf("open: %q %v", v, err)
	}
	if data, _ := os.ReadFile(log); strings.Count(string(data), "opened") != 1 {
		t.Errorf("the plugin opened %q", data)
	}
	if os.Getenv("PATH") == filepath.Dir(plugin) || strings.HasPrefix(os.Getenv("PATH"), filepath.Dir(plugin)) {
		t.Error("PATH kept the plugin's folder")
	}

	t.Setenv(fakeenclave.CancelVar, "1")
	if _, err := e.Open(context.Background(), *f.Seal, k.Sealed); !errors.Is(err, keys.ErrCancelled) {
		t.Errorf("cancelled: %v", err)
	}
	os.Unsetenv(fakeenclave.CancelVar)

	other := keys.SecureEnclave{Plugin: e.Plugin, Host: func(context.Context) string { return "another-mac" }}
	if _, err := other.Open(context.Background(), *f.Seal, k.Sealed); !errors.Is(err, keys.ErrOtherMac) {
		t.Errorf("another Mac: %v", err)
	}

	t.Setenv(fakeenclave.NoEnclaveVar, "1")
	if _, err := e.Make(context.Background()); !errors.Is(err, keys.ErrNoEnclave) {
		t.Errorf("no Secure Enclave: %v", err)
	}

	gone := keys.SecureEnclave{Plugin: func(context.Context) (string, error) { return filepath.Join(t.TempDir(), "age-plugin-se"), nil }, Host: e.Host}
	if _, err := gone.Open(context.Background(), *f.Seal, k.Sealed); err == nil || !strings.Contains(err.Error(), "could not find its age-plugin-se") {
		t.Errorf("no plugin: %v", err)
	}
}

// On a Mac, HostID names it; elsewhere /etc/machine-id may, or nothing.
func TestHostID(t *testing.T) {
	id := keys.HostID(context.Background())
	if runtime.GOOS == "darwin" && len(id) != 16 {
		t.Errorf("HostID on a Mac: %q", id)
	}
	if id != keys.HostID(context.Background()) {
		t.Error("HostID changed")
	}
}
