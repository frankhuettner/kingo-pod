package keys_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

const (
	orKey    = "sk-or-v1-0123456789abcdefghijklmnopqrstuvwxyz0123456789ghijklmnopqrstuv3f9a"
	antKey   = "sk-ant-api03-0123456789abcdef0123456789abcdef0123456789abcdefAb12"
	shortKey = "naver-0123456789abcdef"
)

// sealedFile is keys.toml with three keys, locked with Touch ID's
// stand-in; o opens it.
func sealedFile(t *testing.T, e keys.Enclave) (string, *keys.Opener) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kingo-pod", "keys.toml")
	o := &keys.Opener{Enclave: e, Host: keys.ThisHost}
	seal, err := o.Seal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f := &keys.File{Seal: seal}
	for _, k := range []keys.Key{{Name: "course key", Kind: "openrouter", Value: orKey}, {Name: "claude", Kind: "anthropic", Value: antKey}, {Name: "mine", Kind: "naver", Value: shortKey}} {
		if err := f.Put(k); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	return path, o
}

// The file holds no key; a long key shows its provider's beginning and
// its end, and keeps a slow sum; a short one shows nothing. One Touch ID
// opens every key, and a key added later is locked without one.
func TestSealLocksAndOpens(t *testing.T) {
	e := &fakeenclave.Enclave{}
	path, o := sealedFile(t, e)
	data, _ := os.ReadFile(path)
	for _, v := range []string{orKey, antKey, shortKey, "AGE-SECRET-KEY"} {
		if strings.Contains(string(data), v) {
			t.Fatalf("keys.toml holds %.12s…:\n%s", v, data)
		}
	}
	f, err := keys.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	or, _ := f.Find("course key")
	ant, _ := f.Find("claude")
	mine, _ := f.Find("mine")
	if !or.IsSealed() || or.Masked() != "sk-or-v1-…3f9a" || or.Sum == "" || or.Size != len(orKey) {
		t.Errorf("course key: %+v", or)
	}
	if ant.Masked() != "sk-ant-api03-…Ab12" || ant.Sum == "" {
		t.Errorf("claude: %+v", ant)
	}
	if mine.Masked() != "…" || mine.Sum != "" || mine.Size != 0 {
		t.Errorf("a short key shows or sums something: %+v", mine)
	}
	if e.Count() != 0 {
		t.Errorf("load and mask opened something %d times", e.Count())
	}
	for k, want := range map[keys.Key]string{or: orKey, ant: antKey, mine: shortKey} {
		if v, err := o.Value(context.Background(), f, k); err != nil || v != want {
			t.Errorf("%s: %q %v", k.Name, v, err)
		}
	}
	if e.Count() != 1 {
		t.Errorf("three keys took %d Touch IDs, want 1", e.Count())
	}
	before := or.Sealed
	f.Put(keys.Key{Name: "new", Kind: "openrouter", Value: strings.Replace(orKey, "3f9a", "4e8b", 1)})
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	f, _ = keys.Load(path)
	or, _ = f.Find("course key")
	n, _ := f.Find("new")
	if or.Sealed != before || !n.IsSealed() || e.Count() != 1 {
		t.Errorf("a key locked before changed, or the new one is open: %+v, %d", n, e.Count())
	}
	if v, err := o.Value(context.Background(), f, n); err != nil || !strings.HasSuffix(v, "4e8b") || e.Count() != 1 {
		t.Errorf("the new key: %q %v %d", v, err, e.Count())
	}
}

// Unseal keeps every field; Save refuses another Mac's seal; SetAside
// keeps the whole file beside it and the open keys in it, and deletes
// nothing.
func TestUnsealAndSetAside(t *testing.T) {
	e := &fakeenclave.Enclave{}
	path, o := sealedFile(t, e)
	f, _ := keys.Load(path)
	or, _ := f.Find("course key")
	if err := f.Unseal(func(k keys.Key) (string, error) { return o.Value(context.Background(), f, k) }); err != nil {
		t.Fatal(err)
	}
	k, _ := f.Find("course key")
	if f.Seal != nil || k.Value != orKey || !k.Added.Equal(or.Added) || k.Stamp() != or.Stamp() || k.Sealed != "" || k.Shown != "" {
		t.Errorf("unsealed: %+v", k)
	}
	f, _ = keys.Load(path)
	if err := f.Unseal(func(keys.Key) (string, error) { return "", keys.ErrCancelled }); !errors.Is(err, keys.ErrCancelled) || f.Seal == nil || !f.Keys[0].IsSealed() {
		t.Errorf("a failed unseal changed f: %v %+v", err, f.Keys[0])
	}
	if keys.ThisHost() != "" {
		f.Seal.Host = "another-mac"
		if err := f.Save(path); !errors.Is(err, keys.ErrOtherMac) {
			t.Errorf("saved another Mac's seal: %v", err)
		}
	}
	if _, err := (&keys.Opener{Enclave: e, Host: func() string { return "this" }}).Identity(context.Background(), &keys.Seal{Host: "that"}); !errors.Is(err, keys.ErrOtherMac) {
		t.Errorf("an opener on another Mac: %v", err)
	}

	before, _ := os.ReadFile(path)
	names, aside, err := keys.SetAside(path, time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC))
	if err != nil || strings.Join(names, ",") != "course key,claude,mine" || filepath.Base(aside) != "keys.toml.locked-2027-03-02-1140" {
		t.Fatalf("%v %q %v", names, aside, err)
	}
	if kept, _ := os.ReadFile(aside); string(kept) != string(before) {
		t.Error("the file set aside is not the whole file")
	}
	if fi, _ := os.Stat(aside); fi.Mode().Perm() != 0o600 {
		t.Errorf("the file set aside: %v", fi.Mode())
	}
	if f, err := keys.Load(path); err != nil || f.Seal != nil || len(f.Keys) != 0 {
		t.Errorf("after: %+v %v", f, err)
	}
}

// A failed or cancelled Touch ID is not asked again in the same kp.
func TestOpenerRemembersAFailure(t *testing.T) {
	e := &fakeenclave.Enclave{}
	path, o := sealedFile(t, e)
	f, _ := keys.Load(path)
	e.Err = keys.ErrCancelled
	o2 := &keys.Opener{Enclave: e, Host: o.Host}
	for range 3 {
		if _, err := o2.Identity(context.Background(), f.Seal); !errors.Is(err, keys.ErrCancelled) {
			t.Fatal(err)
		}
	}
	if e.Count() != 1 {
		t.Errorf("Touch ID asked %d times", e.Count())
	}
	// Ctrl-C is no answer: the next ask asks
	stopped, stop := context.WithCancel(context.Background())
	stop()
	o3 := &keys.Opener{Enclave: e}
	o3.Identity(stopped, f.Seal)
	o3.Identity(context.Background(), f.Seal)
	if e.Count() != 3 {
		t.Errorf("after Ctrl-C: %d", e.Count())
	}
}

// Stamp stands for a key in the apps' sums: it changes with a new key
// (a new time), not with Touch ID, and holds nothing of the key.
func TestStamp(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	k := keys.Key{Name: "a", Kind: "openrouter", Value: orKey, Added: at}
	again := keys.Key{Name: "a", Kind: "openrouter", Value: orKey, Added: at.Add(time.Microsecond)}
	if k.Stamp() == "" || k.Stamp() == again.Stamp() || strings.Contains(k.Stamp(), orKey[9:20]) {
		t.Errorf("stamps %q %q", k.Stamp(), again.Stamp())
	}
	sealed := k
	sealed.Value, sealed.Sealed = "", "x"
	if sealed.Stamp() != k.Stamp() {
		t.Error("Touch ID changed the stamp")
	}
}

// Packing finds a sealed key in a file by its mask, length and slow sum;
// a key with the same beginning and end is not it; a short sealed key
// cannot be looked for.
func TestFoundIn(t *testing.T) {
	path, _ := sealedFile(t, &fakeenclave.Enclave{})
	f, _ := keys.Load(path)
	k, _ := f.Find("course key")
	other := strings.Replace(orKey, "0123", "ffff", 1)
	for data, want := range map[string]bool{
		`{"key":"` + orKey + `"}`: true,
		orKey:                     true,
		"x " + other + " y":       false,
		orKey[:20]:                false,
		"sk-or-v1- " + orKey[9:]:  false,
	} {
		start := time.Now()
		if got, checked := f.FoundIn(k, []byte(data)); got != want || !checked {
			t.Errorf("%.30q: %t %t", data, got, checked)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%.30q took %s", data, d)
		}
	}
	mine, _ := f.Find("mine")
	if found, checked := f.FoundIn(mine, []byte(shortKey)); found || checked {
		t.Errorf("a short sealed key: %t %t", found, checked)
	}
	plain := keys.Key{Name: "p", Kind: "openrouter", Value: orKey}
	if found, _ := f.FoundIn(plain, []byte("a"+orKey)); !found {
		t.Error("the open key")
	}
	if found, _ := f.FoundIn(keys.Key{Value: "short"}, []byte("short")); found {
		t.Error("a key under MinSecret")
	}
}

func TestParseIdentityFile(t *testing.T) {
	text, err := fakeenclave.Make()
	if err != nil {
		t.Fatal(err)
	}
	id, rcpt, err := keys.ParseIdentityFile(text)
	if err != nil || !strings.HasPrefix(id, "AGE-PLUGIN-SE-1") || !strings.HasPrefix(rcpt, "age1tag1") {
		t.Fatalf("%q %q %v", id, rcpt, err)
	}
	for _, bad := range []string{"", "age-plugin-se: error: Secure Enclave not supported on this device\n", "# public key: age1se1qg8vwwqhztnh3vpt2nf2xwn7famktxlmp0nmkfltp8lkvzp8nafkqleh258\nAGE-PLUGIN-SE-1XYZ\n"} {
		if _, _, err := keys.ParseIdentityFile(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// The session answers only with its token, for its key, as keys.toml
// holds it at that moment, and to the asker Peer accepts; several askers
// at once.
func TestSession(t *testing.T) {
	path, o := sealedFile(t, &fakeenclave.Enclave{})
	f, _ := keys.Load(path)
	id, err := o.Identity(context.Background(), f.Seal)
	if err != nil {
		t.Fatal(err)
	}
	var refuse atomic.Bool
	s := &keys.Session{File: path, ID: "course-key", Key: id, Peer: func(int) error {
		if refuse.Load() {
			return errors.New("no")
		}
		return nil
	}}
	if err := s.Serve(shortDir(t)); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, kv := range s.Env() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	getenv := func(k string) string { return env[k] }
	if fi, err := os.Stat(filepath.Dir(env[keys.SessionVar])); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the socket's folder: %v %v", fi, err)
	}
	// an asker that says nothing holds up no other
	idle, err := net.Dial("unix", env[keys.SessionVar])
	if err != nil {
		t.Fatal(err)
	}
	if v, err := keys.Fetch(getenv, "course-key"); err != nil || v != orKey {
		t.Errorf("fetch: %q %v", v, err)
	}
	// replaced during the session: the new key
	f.Put(keys.Key{Name: "course key", Kind: "openrouter", Value: strings.Replace(orKey, "3f9a", "4e8b", 1)})
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	if v, err := keys.Fetch(getenv, "course-key"); err != nil || !strings.HasSuffix(v, "4e8b") {
		t.Errorf("after a replace: %q %v", v, err)
	}
	if v, err := keys.Fetch(getenv, "claude"); err == nil || v != "" {
		t.Errorf("another key: %q %v", v, err)
	}
	wrong := map[string]string{keys.SessionVar: env[keys.SessionVar], keys.TokenVar: strings.Repeat("A", 26)}
	if v, err := keys.Fetch(func(k string) string { return wrong[k] }, "course-key"); err == nil || v != "" {
		t.Errorf("a wrong token: %q %v", v, err)
	}
	refuse.Store(true)
	if v, err := keys.Fetch(getenv, "course-key"); err == nil || v != "" {
		t.Errorf("a refused peer: %q %v", v, err)
	}
	if _, err := keys.Fetch(func(string) string { return "" }, "course-key"); !errors.Is(err, keys.ErrNoSession) {
		t.Errorf("no session: %v", err)
	}
	idle.Close()
	s.Close() // and its answers counted
	if s.Served() != 2 {
		t.Errorf("served %d times, want 2", s.Served())
	}
	if _, err := os.Stat(filepath.Dir(env[keys.SessionVar])); !os.IsNotExist(err) {
		t.Errorf("the socket's folder stayed: %v", err)
	}
}

// shortDir is a folder whose path a socket's fits (t.TempDir on a Mac is
// too deep).
func shortDir(t *testing.T) string {
	d, err := os.MkdirTemp("/tmp", "kpk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// A folder too deep for a socket's path: no session, and no temporary
// folder instead (nono opens /tmp to the agent under Linux). Of the
// folders there, one a session before left (kp killed) goes; one that
// answers stays, and its session notes no refusal for the look; a young
// one without a socket stays (another kp between MkdirTemp and Listen).
func TestSessionFolder(t *testing.T) {
	deep := filepath.Join(t.TempDir(), strings.Repeat("d", 60), strings.Repeat("e", 60))
	if err := (&keys.Session{ID: "k"}).Serve(deep); err == nil || !strings.Contains(err.Error(), "too long for a socket") {
		t.Errorf("deep: %v", err)
	}
	base := shortDir(t)
	old := time.Now().Add(-time.Minute)
	left := filepath.Join(base, "key-left")
	os.MkdirAll(left, 0o700)
	os.WriteFile(filepath.Join(left, "s"), nil, 0o600)
	os.Chtimes(left, old, old)
	young := filepath.Join(base, "key-young")
	os.MkdirAll(young, 0o700)
	var noted atomic.Int32
	live := &keys.Session{ID: "k", Peer: func(int) error { return errors.New("no") }, Log: func(string, ...any) { noted.Add(1) }}
	if err := live.Serve(base); err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	liveDir := filepath.Dir(strings.TrimPrefix(live.Env()[0], keys.SessionVar+"="))
	os.Chtimes(liveDir, old, old)
	s := &keys.Session{ID: "k"}
	if err := s.Serve(base); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dirs, _ := filepath.Glob(filepath.Join(base, "key-*"))
	if len(dirs) != 3 || slices.Contains(dirs, left) || !slices.Contains(dirs, young) || !slices.Contains(dirs, liveDir) {
		t.Errorf("folders: %v", dirs)
	}
	time.Sleep(100 * time.Millisecond)
	if noted.Load() != 0 {
		t.Errorf("the look noted %d refusals", noted.Load())
	}
}

// NonoChild refuses this test: it does not run kp keys get, and nono did
// not start it. IsKeysGet takes the command nono runs, and nothing else.
func TestNonoChild(t *testing.T) {
	self, _ := os.Executable()
	if err := keys.NonoChild("/bin/sh", self, "course-key")(os.Getpid()); err == nil || !strings.Contains(err.Error(), "not keys get") {
		t.Errorf("the test itself: %v", err)
	}
	if err := keys.NonoChild("/bin/sh", "/bin/sh", "course-key")(os.Getpid()); err == nil || !strings.Contains(err.Error(), "not kp") {
		t.Errorf("another program: %v", err)
	}
	kp := "/h/.local/bin/kp"
	for args, want := range map[string]bool{
		kp + " keys get course-key":       true,
		kp + " keys get claude":           false,
		kp + " sandbox-exec -- claude":    false,
		kp + " keys get course-key extra": false,
		kp + " keys check course-key":     false,
	} {
		if got := keys.IsKeysGet(strings.Fields(args), "course-key"); got != want {
			t.Errorf("%q: %t", args, got)
		}
	}
}

// ParseProcArgs reads macOS's kern.procargs2: the count, the program's
// path, zeros, the arguments, the environment.
func TestParseProcArgs(t *testing.T) {
	b := []byte{4, 0, 0, 0}
	b = append(b, "/h/kp\x00\x00\x00\x00kp\x00keys\x00get\x00course-key\x00HOME=/h\x00"...)
	exe, args, err := keys.ParseProcArgs(b)
	if err != nil || exe != "/h/kp" || strings.Join(args, " ") != "kp keys get course-key" {
		t.Errorf("%q %q %v", exe, args, err)
	}
	if _, _, err := keys.ParseProcArgs(b[:20]); err == nil {
		t.Error("a short one")
	}
}

// SecureEnclave with the stand-in program, through kingo-pod's own client
// of age's plugin protocol, as with the real age-plugin-se: keygen, one
// opening, and the plugin's errors in the students' words. PATH stays.
func TestSecureEnclaveWithThePlugin(t *testing.T) {
	plugin := fakeenclave.Build(t, t.TempDir())
	log := filepath.Join(t.TempDir(), "opened.log")
	t.Setenv(fakeenclave.LogVar, log)
	path0 := os.Getenv("PATH")
	e := keys.SecureEnclave{Plugin: func(context.Context) (string, error) { return plugin, nil }}
	path, o := sealedFile(t, e)
	f, _ := keys.Load(path)
	k, _ := f.Find("claude")
	if v, err := o.Value(context.Background(), f, k); err != nil || v != antKey {
		t.Fatalf("open: %q %v", v, err)
	}
	if data, _ := os.ReadFile(log); strings.Count(string(data), "opened") != 1 {
		t.Errorf("the plugin opened %q", data)
	}
	if os.Getenv("PATH") != path0 {
		t.Error("PATH changed")
	}
	open := func() error { // a new kp each time: the opener remembers a failure
		_, err := (&keys.Opener{Enclave: e}).Identity(context.Background(), f.Seal)
		return err
	}
	for env, want := range map[string]error{fakeenclave.CancelVar: keys.ErrCancelled, fakeenclave.GoneVar: keys.ErrNotInEnclave} {
		t.Setenv(env, "1")
		if err := open(); !errors.Is(err, want) {
			t.Errorf("%s: %v", env, err)
		}
		os.Unsetenv(env)
	}
	t.Setenv(fakeenclave.FailVar, "Biometry is locked out.")
	if err := open(); err == nil || errors.Is(err, keys.ErrNotInEnclave) || !strings.Contains(err.Error(), "Biometry is locked out") {
		t.Errorf("an error kingo-pod does not know: %v", err)
	}
	os.Unsetenv(fakeenclave.FailVar)
	t.Setenv(fakeenclave.NoEnclaveVar, "1")
	if _, _, err := e.Make(context.Background()); !errors.Is(err, keys.ErrNoEnclave) {
		t.Errorf("no Secure Enclave: %v", err)
	}
	gone := keys.SecureEnclave{Plugin: func(context.Context) (string, error) { return filepath.Join(t.TempDir(), "age-plugin-se"), nil }}
	if _, err := gone.Open(context.Background(), f.Seal.Identity, f.Seal.Locked); err == nil || !strings.Contains(err.Error(), "could not find its age-plugin-se") {
		t.Errorf("no plugin: %v", err)
	}
}

// On a Mac, HostID names it; elsewhere /etc/machine-id may, or nothing.
func TestHostID(t *testing.T) {
	id := keys.HostID(context.Background())
	if runtime.GOOS == "darwin" && len(id) != 16 {
		t.Errorf("HostID on a Mac: %q", id)
	}
	if id != keys.ThisHost() {
		t.Error("ThisHost differs")
	}
}
