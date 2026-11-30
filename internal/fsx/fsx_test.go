package fsx

import (
	"errors"
	"io"
	"io/fs"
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

// WriteFileIn replaces a link at its name and never writes through a link
// that leads out of the folder.
func TestWriteNew(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys", "om-2027.key")
	if err := WriteNew(path, []byte("first"), 0o600, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteNew(path, []byte("second"), 0o600, 0o700); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "first" {
		t.Errorf("got %q", got)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// a link there counts as there: WriteNew neither follows nor replaces it
	link := filepath.Join(dir, "keys", "link.key")
	os.Symlink(filepath.Join(dir, "elsewhere"), link)
	if err := WriteNew(link, []byte("x"), 0o600, 0o700); !errors.Is(err, fs.ErrExist) {
		t.Errorf("link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "elsewhere")); err == nil {
		t.Error("WriteNew followed the link")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 2 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestWriteFileIn(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "keys.toml")
	os.WriteFile(secret, []byte("KEY"), 0o600)
	os.Symlink(secret, filepath.Join(dir, "AGENTS.md"))
	os.Symlink(outside, filepath.Join(dir, "linked"))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	if err := WriteFileIn(root, "AGENTS.md", []byte("kingo's"), 0o644, 0o755); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(filepath.Join(dir, "AGENTS.md")); !fi.Mode().IsRegular() {
		t.Errorf("AGENTS.md is still a link: %v", fi.Mode())
	}
	if got, _ := os.ReadFile(secret); string(got) != "KEY" {
		t.Errorf("kingo wrote through the link: %q", got)
	}
	if err := WriteFileIn(root, filepath.Join("linked", "x.md"), []byte("x"), 0o644, 0o755); err == nil {
		t.Error("kingo wrote through a folder link that leads out")
	}
	if left, _ := os.ReadDir(outside); len(left) != 1 {
		t.Errorf("files outside: %v", left)
	}
	if err := WriteFileIn(root, filepath.Join("a", "b", "c.md"), []byte("c"), 0o644, 0o755); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "a", "b")); len(left) != 1 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestRealDir(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	os.Symlink(outside, filepath.Join(dir, "ai-sessions"))
	os.WriteFile(filepath.Join(dir, "file"), nil, 0o644)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	links, err := RealDir(root, filepath.Join("ai-sessions", "claude"), 0o755)
	if err != nil || !slices.Equal(links, []string{"ai-sessions"}) {
		t.Fatalf("%v %v", links, err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "ai-sessions", "claude")); err != nil || !fi.IsDir() {
		t.Errorf("%v %v", fi, err)
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("made outside: %v", left)
	}
	if links, err := RealDir(root, ".", 0o755); err != nil || links != nil {
		t.Errorf("the folder itself: %v %v", links, err)
	}
	if _, err := RealDir(root, filepath.Join("file", "x"), 0o755); err == nil {
		t.Error("a file on the way: no error")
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

func TestWriteWith(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "abp.kingo")
	os.WriteFile(path, []byte("old"), 0o644)
	err := WriteWith(path, 0o644, 0o755, func(w io.Writer) error {
		io.WriteString(w, "half")
		return errors.New("stopped")
	})
	if err == nil || err.Error() != "stopped" {
		t.Errorf("%v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "old" {
		t.Errorf("a failed write changed the file: %q", data)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	if err := WriteWith(path, 0o644, 0o755, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "new" {
		t.Errorf("%q", data)
	}
}
