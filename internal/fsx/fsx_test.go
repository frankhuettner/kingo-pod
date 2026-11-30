package fsx

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "keys.toml")
	if err := WriteFile(path, []byte("a"), 0o600, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("bb"), 0o600, 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "bb" {
		t.Fatalf("content %q, err %v", got, err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(path))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", di.Mode().Perm())
	}
	left, _ := os.ReadDir(filepath.Dir(path))
	if len(left) != 1 {
		t.Errorf("temporary files left: %v", left)
	}
}

// A folder is either the old one or the whole new one; a fill that fails
// leaves the old one and no half folder.
func TestReplaceDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tools", "abc")
	fill := func(text string) func(string) error {
		return func(tmp string) error { return os.WriteFile(filepath.Join(tmp, "a"), []byte(text), 0o644) }
	}
	if err := ReplaceDir(dir, fill("one")); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceDir(dir, func(tmp string) error { fill("half")(tmp); return os.ErrInvalid }); err == nil {
		t.Fatal("a failed fill replaced the folder")
	}
	if err := ReplaceDir(dir, fill("two")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "a"))
	left, _ := os.ReadDir(filepath.Dir(dir))
	if string(got) != "two" || len(left) != 1 {
		t.Errorf("content %q, left %v", got, left)
	}
}

// Prune keeps the one in use and the newest other; a folder being filled
// stays, one left behind long ago goes.
func TestPrune(t *testing.T) {
	parent := t.TempDir()
	now := time.Now()
	for i, name := range []string{"1.0", "2.0", "3.0", "4.0", ".4.0-filling", ".3.0-left"} {
		os.Mkdir(filepath.Join(parent, name), 0o755)
		at := now.Add(time.Duration(i-10) * time.Minute)
		if name == ".3.0-left" {
			at = now.Add(-2 * time.Hour)
		}
		os.Chtimes(filepath.Join(parent, name), at, at)
	}
	Prune(parent, "4.0")
	var names []string
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{".4.0-filling", "3.0", "4.0"}; !slices.Equal(names, want) {
		t.Errorf("left %v, want %v", names, want)
	}
}
