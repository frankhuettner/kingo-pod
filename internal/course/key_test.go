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
	if !strings.Contains(string(data), "made by kingo-pod on 30 November 2026") || !strings.Contains(string(data), "never put it in git") {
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
	if _, err := LoadKey(path, "abp-fmba-2027"); err == nil || !strings.Contains(err.Error(), "its private half is damaged") {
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

// The key as one line of text: back from the line, the same key; a line
// copied wrong is refused, and no error repeats the line.
func TestKeyLine(t *testing.T) {
	dir := t.TempDir()
	k, _, err := NewKey(filepath.Join(dir, "abp-fmba-2027.key"), "abp-fmba-2027", day)
	if err != nil {
		t.Fatal(err)
	}
	line := k.Line()
	if !regexp.MustCompile(`^kingo-pod-key:abp-fmba-2027:[A-Za-z0-9_-]{43}:[0-9a-f]{4}$`).MatchString(line) {
		t.Fatalf("line %q", line)
	}
	back, err := ParseLine("  " + line + "\n")
	msg := []byte("kingo-course-file/1\n")
	if err != nil || back.Course != "abp-fmba-2027" || !bytes.Equal(back.Public, k.Public) || !ed25519.Verify(k.Public, msg, back.Sign(msg)) {
		t.Fatalf("back: %v", err)
	}

	// saved on another computer: the same key, with a note that it was added
	other := filepath.Join(t.TempDir(), "course-keys", "abp-fmba-2027.key")
	if err := SaveKey(other, back, day); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadKey(other, "abp-fmba-2027")
	if err != nil || !bytes.Equal(loaded.Public, k.Public) {
		t.Errorf("saved: %v", err)
	}
	data, _ := os.ReadFile(other)
	if !strings.Contains(string(data), "added to this computer by kingo-pod on 30 November 2026") ||
		!strings.Contains(string(data), "kp course keys show abp-fmba-2027") {
		t.Errorf("saved file:\n%s", data)
	}
	if fi, _ := os.Stat(other); fi.Mode().Perm() != 0o600 {
		t.Errorf("saved file %v", fi.Mode())
	}
	if err := SaveKey(other, back, day); err == nil {
		t.Error("SaveKey wrote over a key")
	}

	seed := line[len("kingo-pod-key:abp-fmba-2027:") : len(line)-5]
	flip := func(s string, i int) string {
		c := byte('A')
		if s[i] == 'A' {
			c = 'B'
		}
		return s[:i] + string(c) + s[i+1:]
	}
	for _, bad := range []string{
		strings.Replace(line, "abp-fmba-2027", "abp-fmba-2072", 1), // the name copied wrong
		"kingo-pod-key:abp-fmba-2027:" + flip(seed, 5) + line[len(line)-5:],
		"kingo-pod-key:abp-fmba-2027:" + seed[1:] + line[len(line)-5:],
		line[:len(line)-1],
		line + ":x",
		"kingo-pod-key:ABP:" + seed + line[len(line)-5:],
		"kingo-pod-key:abp-fmba-2027:" + seed + "=" + line[len(line)-5:],
	} {
		_, err := ParseLine(bad)
		if err == nil || !strings.Contains(err.Error(), "the line is damaged") {
			t.Errorf("%q: %v", bad, err)
		}
		if err != nil && strings.Contains(err.Error(), seed[:10]) {
			t.Errorf("the error repeats the line: %v", err)
		}
	}
	for _, bad := range []string{"", "sk-or-v1-abc", "kingo-pod:abp-fmba-2027"} {
		if _, err := ParseLine(bad); err == nil || !strings.Contains(err.Error(), "not a signing key from kingo-pod") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "om-2027.key")
	os.WriteFile(path, []byte("old"), 0o600)
	aside, err := SetAside(path, day)
	if err != nil || filepath.Base(aside) != "om-2027.key.replaced-2026-11-30-090000" {
		t.Fatalf("%s %v", aside, err)
	}
	if data, _ := os.ReadFile(aside); string(data) != "old" {
		t.Error("the old key is gone")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("still in place")
	}
	os.WriteFile(path, []byte("newer"), 0o600)
	if _, err := SetAside(path, day); err == nil {
		t.Error("SetAside wrote over an old key")
	}
	if names, _ := KeyCourses(dir); len(names) != 1 || names[0] != "om-2027" {
		t.Errorf("KeyCourses %v", names)
	}
	if names, err := KeyCourses(filepath.Join(dir, "none")); names != nil || err != nil {
		t.Errorf("no folder: %v %v", names, err)
	}
}
