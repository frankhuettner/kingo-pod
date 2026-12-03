package project

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// packed packs the project in dir as a backup does, and gives an opener
// of the copy.
func packed(t *testing.T, dir string) func() (io.ReadCloser, error) {
	t.Helper()
	snap, err := Snap(dir)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := snap.Pack(dir, &buf); err != nil {
		t.Fatal(err)
	}
	return func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(buf.Bytes())), nil }
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func text(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(data)
}

func TestBack(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, map[string]string{"a.md": "a", "sub/b.md": "b", "run.sh": "echo", "x": "a file", ".gitignore": ".env\nold/\n", ".env": "KEY=1",
		"old/data.csv": "outside git then", "keep.md": "the same"})
	os.Chmod(filepath.Join(dir, "run.sh"), 0o755)
	open := packed(t, dir)
	since := time.Now()
	time.Sleep(10 * time.Millisecond)

	// then: one changed, one gone, one new, one no longer runs, a folder
	// where a file was, and .env, which git does not hold
	put(t, dir, map[string]string{"a.md": "a, changed", "new.md": "new", ".env": "KEY=2", ".gitignore": ".env\n"}) // old/ in git now
	os.Remove(filepath.Join(dir, "sub/b.md"))
	os.Chmod(filepath.Join(dir, "run.sh"), 0o644)
	os.Remove(filepath.Join(dir, "x"))
	put(t, dir, map[string]string{"x/y.md": "in a folder"})
	before, _ := os.Stat(filepath.Join(dir, "keep.md"))

	r, _ := open()
	differ, err := Differ(dir, r)
	if want := []string{".gitignore", "a.md", "sub/b.md", "x"}; err != nil || !slices.Equal(differ, want) {
		t.Errorf("differ: %v %v, want %v", differ, err, want)
	}

	changed, err := Back(dir, open, since)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".gitignore", "a.md", "new.md", "run.sh", "sub/b.md", "x", "x/y.md"}; !slices.Equal(changed, want) {
		t.Errorf("changed %v, want %v", changed, want)
	}
	for name, want := range map[string]string{"a.md": "a", "sub/b.md": "b", "x": "a file", ".env": "KEY=2", "old/data.csv": "outside git then"} {
		if got := text(t, dir, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "new.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("new.md stayed: %v", err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "run.sh")); fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("run.sh does not run: %v", fi.Mode())
	}
	if after, _ := os.Stat(filepath.Join(dir, "keep.md")); !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Error("a file that was the same was written anew")
	}

	// one file alone: the rest stays as it is now
	put(t, dir, map[string]string{"a.md": "again", "sub/b.md": "changed too", "newer.md": "newer"})
	r, _ = open()
	if err := BackFile(dir, r, "a.md"); err != nil {
		t.Fatalf("one file: %v", err)
	}
	if text(t, dir, "a.md") != "a" || text(t, dir, "sub/b.md") != "changed too" || text(t, dir, "newer.md") != "newer" {
		t.Error("one file changed more")
	}
	r, _ = open()
	if err := BackFile(dir, r, "missing.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file the copy lacks: %v", err)
	}
}

// A link the agent put where the copy has a folder leads nowhere: the
// folder comes back as a folder, and what the link pointed to stays as it
// is.
func TestBackThroughALink(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	put(t, dir, map[string]string{"sub/b.md": "b"})
	open := packed(t, dir)
	os.RemoveAll(filepath.Join(dir, "sub"))
	os.Symlink(outside, filepath.Join(dir, "sub"))
	if _, err := Back(dir, open, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "sub")); err != nil || !fi.IsDir() {
		t.Errorf("sub: %v %v", fi, err)
	}
	if text(t, dir, "sub/b.md") != "b" {
		t.Error("b.md did not come back")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("written outside: %v", entries)
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{"a.md": true, "sub/b.md": true, ".git/config": false, "sub/.git/HEAD": false,
		"sub/.GIT/hooks/pre-commit": false, "../x": false, "/etc/passwd": false, ".": false, `a\b`: false, ".gitignore": true} {
		if ValidName(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
