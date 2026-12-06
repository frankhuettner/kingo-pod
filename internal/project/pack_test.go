package project

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSnap(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"notes.md":                  "mine",
		"src/app.py":                "print(1)",
		"files-for-apps/mails.csv":  "id,subject",
		".gitignore":                "build/\n*.log\n",
		"sub/.gitignore":            "secret.txt\n",
		"sub/secret.txt":            "no",
		"sub/kept.txt":              "yes",
		"build/out.bin":             "no",
		"run.log":                   "no",
		".env":                      "OPENROUTER_API_KEY=no", // kingo's own line
		"ai-sessions/today.jsonl":   "no",
		"course-material/slides.md": "no", // the course's: outOfGit
		".git/config":               "no",
		".git/info/exclude":         "excluded.txt\n",
		"excluded.txt":              "no",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(dir, "src/app.py"), 0o755)
	// a link, to a file outside and to a folder: neither goes in
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("not the project's"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "link.txt"))
	os.Symlink(t.TempDir(), filepath.Join(dir, "linkdir"))

	s, err := Snap(dir, materialLine)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range s.Files {
		names = append(names, f.Path)
	}
	want := []string{".gitignore", "files-for-apps/mails.csv", "notes.md", "src/app.py", "sub/.gitignore", "sub/kept.txt"}
	if !slices.Equal(names, want) {
		t.Errorf("files: %v, want %v", names, want)
	}
	if i := slices.Index(names, "src/app.py"); i < 0 || !s.Files[i].Exec {
		t.Error("app.py lost its x")
	}

	var buf bytes.Buffer
	if err := s.Pack(dir, &buf); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&buf)
	got := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		got[h.Name] = string(body)
		if h.Name == "src/app.py" && h.Mode != 0o755 || h.Name == "notes.md" && h.Mode != 0o644 {
			t.Errorf("%s: mode %o", h.Name, h.Mode)
		}
	}
	if len(got) != len(want) || got["sub/kept.txt"] != "yes" || got["files-for-apps/mails.csv"] != "id,subject" {
		t.Errorf("packed: %v", got)
	}

	// the sum: the same files, the same; a changed byte, another
	again, _ := Snap(dir, materialLine)
	if again.Sum != s.Sum {
		t.Error("the same files, another sum")
	}
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("Mine"), 0o644)
	changed, _ := Snap(dir, materialLine)
	if changed.Sum == s.Sum {
		t.Error("a changed file, the same sum")
	}
	// a file git does not hold changes nothing
	os.WriteFile(filepath.Join(dir, "run.log"), []byte("more"), 0o644)
	if ignored, _ := Snap(dir, materialLine); ignored.Sum != changed.Sum {
		t.Error("an ignored file changed the sum")
	}
}

func TestSnapLeavesOutBigFiles(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "video.mp4")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(MaxFile + 1) // sparse
	f.Close()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
	s, err := Snap(dir)
	if err != nil || len(s.Files) != 1 || !slices.Equal(s.LeftOut, []string{"video.mp4"}) {
		t.Errorf("%+v %v", s, err)
	}
	// more than MaxCommit together: no snapshot
	for _, name := range []string{"b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		f, _ := os.Create(filepath.Join(dir, name))
		f.Truncate(MaxFile - 1)
		f.Close()
	}
	if _, err := Snap(dir); !errors.Is(err, ErrTooMany) {
		t.Errorf("too many: %v", err)
	}
	// found by their sizes, before a file is read: one that cannot be read
	// is never opened (code review of 7o)
	if os.Getuid() == 0 {
		t.Skip("root reads a file without read rights")
	}
	os.WriteFile(filepath.Join(dir, "a0.txt"), []byte("x"), 0o000)
	if _, err := Snap(dir); !errors.Is(err, ErrTooMany) {
		t.Errorf("too many, with a file that cannot be read: %v", err)
	}
}

// A file that grows between Snap's walk and its sums, or before Pack,
// counts as it is then: never past MaxCommit together (code review of 7o).
func TestSnapCountsWhatItReads(t *testing.T) {
	dir := t.TempDir()
	grows := filepath.Join(dir, "grows.bin")
	os.WriteFile(grows, []byte("x"), 0o644)
	defer func(was func()) { walked = was }(walked)
	walked = func() { os.Truncate(grows, MaxCommit+1) } // sparse
	if _, err := Snap(dir); !errors.Is(err, ErrTooMany) {
		t.Errorf("grown before its sum: %v", err)
	}
	walked = func() {}
	os.Truncate(grows, 1)
	s, err := Snap(dir)
	if err != nil {
		t.Fatal(err)
	}
	os.Truncate(grows, MaxCommit+1)
	if err := s.Pack(dir, io.Discard); !errors.Is(err, ErrTooMany) {
		t.Errorf("grown before Pack: %v", err)
	}
}
