package course

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var day = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)

func TestNewKey(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "kingo")
	path := filepath.Join(cfg, "course-keys", "abp-fmba-2027.key")
	k, made, err := NewKey(path, "abp-fmba-2027", day)
	if err != nil || !made {
		t.Fatalf("made %v, err %v", made, err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("key file %v", fi.Mode())
	}
	di, _ := os.Stat(filepath.Dir(path))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("key folder %v", di.Mode())
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "made by kingo pod on 30 November 2026") || !strings.Contains(string(data), "never put it in git") {
		t.Errorf("key file:\n%s", data)
	}
	msg := []byte("kingo-course-file/1\n")
	if !ed25519.Verify(k.Public, msg, k.Sign(msg)) {
		t.Error("signature does not verify")
	}

	// a second NewKey keeps the first key, byte for byte
	again, made, err := NewKey(path, "abp-fmba-2027", day.Add(time.Hour))
	if err != nil || made || !bytes.Equal(again.Public, k.Public) {
		t.Errorf("again: made %v, err %v", made, err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, data) {
		t.Error("NewKey wrote over the key")
	}
	loaded, err := LoadKey(path, "abp-fmba-2027")
	if err != nil || !bytes.Equal(loaded.Public, k.Public) || !ed25519.Verify(k.Public, msg, loaded.Sign(msg)) {
		t.Errorf("load: %v", err)
	}
}

// Two kingo at the same time: one key, the same for both.
func TestNewKeyAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "course-keys", "om-2027.key")
	var wg sync.WaitGroup
	keys := make([]*Key, 8)
	mades := make([]bool, 8)
	for i := range keys {
		wg.Go(func() {
			k, made, err := NewKey(path, "om-2027", day)
			if err != nil {
				t.Error(err)
				return
			}
			keys[i], mades[i] = k, made
		})
	}
	wg.Wait()
	n := 0
	for i, k := range keys {
		if k == nil || !bytes.Equal(k.Public, keys[0].Public) {
			t.Fatalf("key %d differs", i)
		}
		if mades[i] {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d made a key", n)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestLoadKeyRefuses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "abp-fmba-2027.key")
	if _, _, err := NewKey(path, "abp-fmba-2027", day); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)

	if _, err := LoadKey(path, "om-2027"); err == nil || !strings.Contains(err.Error(), `the key of the course "abp-fmba-2027"`) {
		t.Errorf("other course: %v", err)
	}
	if _, err := LoadKey(filepath.Join(dir, "none.key"), "none"); err == nil || !strings.Contains(err.Error(), "there is no signing key") {
		t.Errorf("missing: %v", err)
	}

	os.Chmod(path, 0o644)
	if _, err := LoadKey(path, "abp-fmba-2027"); err != nil {
		t.Errorf("readable by others: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("not private again: %v", fi.Mode())
	}

	// a link is not a key: an agent must not pick the teacher's key
	link := filepath.Join(dir, "link.key")
	os.Symlink(path, link)
	if _, err := LoadKey(link, "abp-fmba-2027"); err == nil || !strings.Contains(err.Error(), "is not a file") {
		t.Errorf("link: %v", err)
	}
	if _, _, err := NewKey(link, "abp-fmba-2027", day); err == nil {
		t.Error("NewKey took a link")
	}

	other := regexp.MustCompile(`public = '[^']*'`).ReplaceAll(data, []byte(`public = 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='`))
	if bytes.Equal(other, data) {
		t.Fatalf("test did not change public:\n%s", data)
	}
	os.WriteFile(path, other, 0o600)
	if _, err := LoadKey(path, "abp-fmba-2027"); err == nil || !strings.Contains(err.Error(), "do not belong together") {
		t.Errorf("other public: %v", err)
	}
	os.WriteFile(path, []byte("course = 'abp-fmba-2027'\nprivate = 'xyz'\npublic = ''\n"), 0o600)
	if _, err := LoadKey(path, "abp-fmba-2027"); err == nil || !strings.Contains(err.Error(), "private is damaged") {
		t.Errorf("damaged: %v", err)
	}
}

func TestFingerprint(t *testing.T) {
	pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	got := Fingerprint(pub)
	if !regexp.MustCompile(`^[0-9a-f]{4}( [0-9a-f]{4}){4}$`).MatchString(got) {
		t.Errorf("%q", got)
	}
	pub[0] = 1
	if Fingerprint(pub) == got {
		t.Error("two keys, one fingerprint")
	}
}
