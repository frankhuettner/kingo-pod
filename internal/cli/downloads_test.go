package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/packed"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// windows plays Windows' interop under WSL for l: the profile C:\Users\anna,
// which wslpath turns into a folder with Downloads; the commands it ran go
// into ran.
func windows(t *testing.T, l *laptop) (downloads string, ran *[]string) {
	t.Helper()
	profile := filepath.Join(t.TempDir(), "c", "Users", "anna")
	downloads = filepath.Join(profile, "Downloads")
	os.MkdirAll(downloads, 0o755)
	ran = &[]string{}
	l.wsl = true
	l.output = func(_ context.Context, dir, name string, args ...string) (string, error) {
		*ran = append(*ran, dir+": "+name+" "+strings.Join(args, " "))
		switch {
		case name == "cmd.exe":
			return "C:\\Users\\anna\r\n", nil
		case name == "wslpath" && len(args) == 2 && args[1] == `C:\Users\anna`:
			return profile + "\n", nil
		}
		return "", errors.New("unknown")
	}
	return downloads, ran
}

// Under WSL, Pack into one file writes into Windows' Downloads, where a
// Windows student looks; without Windows' interop, into Ubuntu's, as
// before (part 7m).
func TestPackIntoWindowsDownloads(t *testing.T) {
	l, dir, _, _ := undoCourse(t)
	win, ran := windows(t, l)
	r := l.run("", "projects", "pack", dir)
	file := filepath.Join(win, "abp-fmba-2027-preview-2027-03-02-1140.zip")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod packed abp-fmba-2027-preview into your Windows Downloads folder, as "+filepath.Base(file)+". The file holds ") ||
		!strings.Contains(r.out, "run: kp projects load "+file+"\n") {
		t.Fatalf("pack: %d %s %s", r.code, r.out, r.err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Error(err)
	}
	if want := "/mnt/c: cmd.exe /c echo %USERPROFILE%"; len(*ran) == 0 || (*ran)[0] != want {
		t.Errorf("ran %q, want first %q", *ran, want)
	}

	// no interop (off in wsl.conf, or no cmd.exe): Ubuntu's Downloads
	l.output = func(context.Context, string, string, ...string) (string, error) {
		return "", errors.New("exec: cmd.exe: not found")
	}
	home := filepath.Join(l.places.Home, "Downloads")
	os.MkdirAll(home, 0o755)
	if r := l.run("", "projects", "pack", dir); r.code != 0 || !strings.Contains(r.out, "into ~/Downloads/abp-fmba-2027-preview-2027-03-02-1140.zip.") {
		t.Errorf("without interop: %d %s %s", r.code, r.out, r.err)
	}
	// and a Mac or a Linux without Windows never asks
	l.wsl, *ran = false, nil
	windows := l.output
	l.output = func(ctx context.Context, dir, name string, args ...string) (string, error) {
		t.Errorf("asked %s outside WSL", name)
		return windows(ctx, dir, name, args...)
	}
	if r := l.run("", "projects", "pack", dir); r.code != 0 || !strings.Contains(r.out, "into ~/Downloads/abp-fmba-2027-preview-2027-03-02-1140-2.zip.") {
		t.Errorf("no WSL: %d %s %s", r.code, r.out, r.err)
	}
}

// writePacked writes a packed file of course at path, modified at mod.
func writePacked(t *testing.T, path, course string, when, mod time.Time) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := packed.Create(f, packed.About{Project: "abp-team", Course: course, Kingo: "2.0.0", When: when})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	os.Chtimes(path, mod, mod)
}

// Load a packed file offers the packed files of the project's course in
// both Downloads folders, newest first; other zips and other courses' files
// are not offered; with none, it asks for the path (part 7m).
func TestLoadOffersPackedFiles(t *testing.T) {
	l := newLaptop(t)
	win, _ := windows(t, l)
	home := filepath.Join(l.places.Home, "Downloads")
	os.MkdirAll(home, 0o755)
	now := time.Date(2027, 3, 2, 11, 40, 0, 0, time.Local)
	older := filepath.Join(home, "abp-team-2027-03-01-0900.zip")
	newer := filepath.Join(win, "abp-team-2027-03-02-1100 (1).zip") // as a Windows browser names a second download
	writePacked(t, older, "abp-fmba-2027", now.Add(-26*time.Hour), now.Add(-2*time.Hour))
	writePacked(t, newer, "abp-fmba-2027", now.Add(-40*time.Minute), now.Add(-30*time.Minute))
	writePacked(t, filepath.Join(home, "other-2027-03-02-1000.zip"), "other-2027", now, now.Add(-time.Hour))
	os.WriteFile(filepath.Join(home, "broken.zip"), []byte("PK not a zip"), 0o644)
	os.Chtimes(filepath.Join(home, "broken.zip"), now, now)
	var plain bytes.Buffer // a zip, but not one kingo-pod packed
	zw := zip.NewWriter(&plain)
	zw.Create("photo.jpg")
	zw.Close()
	os.WriteFile(filepath.Join(win, "photos.zip"), plain.Bytes(), 0o644)
	os.Chtimes(filepath.Join(win, "photos.zip"), now, now)

	a, _ := l.app()
	var got []string
	for _, f := range a.packedFiles("abp-fmba-2027") {
		got = append(got, f.path)
	}
	if strings.Join(got, "\n") != newer+"\n"+older {
		t.Errorf("offered %q, want the newer, then the older", got)
	}
	p := &project.Project{Name: "abp-team", Course: "abp-fmba-2027"}
	a, _ = l.app()
	a.In = strings.NewReader("\r") // Enter: the first, the newest
	if file, err := a.pickPacked(p); err != nil || file != newer {
		t.Errorf("picked %q %v", file, err)
	}

	// none of another course: then the question for the path comes at once
	if f := a.packedFiles("ml-2027"); len(f) != 0 {
		t.Errorf("offered for another course: %v", f)
	}
}
