package cli

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/frankhuettner/kingo-pod/v2/internal/packed"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// utf16le is s as cmd.exe /u writes it into a pipe.
func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// interop plays Windows' interop for l: cmd.exe answers echo with out,
// wslpath turns the profile want into a folder of the test (made with
// Downloads unless noDownloads); ran gets each call.
type interop struct {
	out         []byte // cmd.exe's answer
	cmdErr      error
	want        string // the profile wslpath must get
	wslErr      error
	noDownloads bool
	ran         []string
}

func (w *interop) play(t *testing.T, l *laptop) (downloads string) {
	t.Helper()
	profile := filepath.Join(t.TempDir(), "c", "Users", "an na") // a space, as in "Anna Kim"
	downloads = filepath.Join(profile, "Downloads")
	if !w.noDownloads {
		os.MkdirAll(downloads, 0o755)
	}
	l.wsl = true
	l.output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		w.ran = append(w.ran, name+" "+strings.Join(args, " "))
		switch {
		case name == system32+"/"+cmdExe:
			return w.out, w.cmdErr
		case name == "wslpath" && len(args) == 2 && args[0] == "-u" && args[1] == w.want && w.wslErr == nil:
			return []byte(profile + "\n"), nil
		case name == "wslpath":
			return nil, cmp.Or(w.wslErr, errors.New("wslpath: "+args[len(args)-1]+": no such path"))
		}
		return nil, errors.New("unknown")
	}
	return downloads
}

// windows plays a usual Windows: the profile C:\Users\anna.
func windows(t *testing.T, l *laptop) (downloads string, w *interop) {
	t.Helper()
	w = &interop{out: utf16le("C:\\Users\\anna\r\n"), want: `C:\Users\anna`}
	return w.play(t, l), w
}

// What cmd.exe can answer, and what kingo-pod makes of it (part 7m).
func TestWindowsDownloads(t *testing.T) {
	for _, c := range []struct {
		name  string
		w     interop
		found bool
	}{
		{"the usual", interop{out: utf16le("C:\\Users\\anna\r\n"), want: `C:\Users\anna`}, true},
		{"a name with ü and a space", interop{out: utf16le("C:\\Users\\Jürgen Müller\r\n"), want: `C:\Users\Jürgen Müller`}, true},
		{"an AutoRun line before", interop{out: utf16le("conda: base activated\r\nC:\\Users\\anna\r\n"), want: `C:\Users\anna`}, true},
		{"plain text, without /u", interop{out: []byte("C:\\Users\\anna\r\n"), want: `C:\Users\anna`}, true},
		{"no USERPROFILE", interop{out: utf16le("%USERPROFILE%\r\n"), want: "%USERPROFILE%"}, false},
		{"no cmd.exe", interop{cmdErr: errors.New("exec: no such file"), want: `C:\Users\anna`}, false},
		{"wslpath fails", interop{out: utf16le("C:\\Users\\anna\r\n"), want: `C:\Users\anna`, wslErr: errors.New("wslpath failed")}, false},
		{"no Downloads", interop{out: utf16le("C:\\Users\\anna\r\n"), want: `C:\Users\anna`, noDownloads: true}, false},
	} {
		l := newLaptop(t)
		w := c.w
		downloads := w.play(t, l)
		a, _ := l.app()
		got := a.windowsDownloads()
		if c.found && got != downloads || !c.found && got != "" {
			t.Errorf("%s: %q, ran %q", c.name, got, w.ran)
		}
		// first where System32 is: not below /mnt/c here, and wslpath fails
		if want := system32 + "/" + cmdExe + " /d /u /c echo %USERPROFILE%"; len(w.ran) < 2 || w.ran[0] != sys32Query || w.ran[1] != want {
			t.Errorf("%s: ran %q, want %q first", c.name, w.ran, want)
		}
		a.windowsDownloads() // once per run
		if n := len(w.ran); n > 3 {
			t.Errorf("%s: asked Windows %d times", c.name, n)
		}
	}
	// a Mac, or a Linux without Windows, never asks
	l := newLaptop(t)
	l.output = func(_ context.Context, name string, _ ...string) ([]byte, error) {
		t.Errorf("asked %s outside WSL", name)
		return nil, nil
	}
	if a, _ := l.app(); a.windowsDownloads() != "" {
		t.Error("a Windows folder outside WSL")
	}
}

// Under WSL, Pack into one file writes into Windows' Downloads, where a
// Windows student looks; when that folder refuses the file, or without
// Windows' interop, into Ubuntu's (part 7m).
func TestPackIntoWindowsDownloads(t *testing.T) {
	l, dir, _, _ := undoCourse(t)
	win, w := windows(t, l)
	r := l.run("", "projects", "pack", dir)
	file := filepath.Join(win, "abp-fmba-2027-preview-2027-03-02-1140.zip")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod packed abp-fmba-2027-preview into your Windows Downloads folder, as "+filepath.Base(file)+". The file holds ") ||
		!strings.Contains(r.out, "run: kp projects load '"+file+"'\n") {
		t.Fatalf("pack: %d %s %s", r.code, r.out, r.err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(win, "*unfinished*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	home := filepath.Join(l.places.Home, "Downloads")
	os.MkdirAll(home, 0o755)
	next := "abp-fmba-2027-preview-2027-03-02-1140.zip"
	// Windows' folder refuses (Controlled Folder Access, rights): Ubuntu's
	// (root writes into any folder)
	if os.Geteuid() != 0 {
		os.Chmod(win, 0o555)
		t.Cleanup(func() { os.Chmod(win, 0o755) })
		if r := l.run("", "projects", "pack", dir); r.code != 0 || !strings.Contains(r.out, "into ~/Downloads/"+next+".") {
			t.Errorf("refused: %d %s %s", r.code, r.out, r.err)
		}
		os.Chmod(win, 0o755)
		next = "abp-fmba-2027-preview-2027-03-02-1140-2.zip"
	}

	// no interop (off in wsl.conf): Ubuntu's Downloads
	w.cmdErr = errors.New("exec format error")
	if r := l.run("", "projects", "pack", dir); r.code != 0 || !strings.Contains(r.out, "into ~/Downloads/"+next+".") {
		t.Errorf("without interop: %d %s %s", r.code, r.out, r.err)
	}
}

// Ctrl-C while kingo-pod packs: it stops and leaves no unfinished file
// where Explorer would show it (part 7m).
func TestPackStopped(t *testing.T) {
	l, dir, _, _ := undoCourse(t)
	win, _ := windows(t, l)
	a, _ := l.app()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var made []string
	packStarted = func() {
		made, _ = filepath.Glob(filepath.Join(win, "abp-fmba-2027-preview-2027-03-02-1140.zip.unfinished-*"))
		cancel() // as Ctrl-C would
	}
	t.Cleanup(func() { packStarted = func() {} })
	if err := a.packProject(ctx, dir); !errors.Is(err, errPackStopped) {
		t.Errorf("stopped: %v", err)
	}
	if len(made) != 1 {
		t.Errorf("the unfinished file was %q", made)
	}
	if left, _ := os.ReadDir(win); len(left) > 0 {
		t.Errorf("left behind: %v", left)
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

// menuKeys answers a menu: first, then Enter as often as asked; then the end.
// A menu that has its answer may still be in a read while the next
// question reads: both go through mu.
type menuKeys struct {
	mu    sync.Mutex
	first string
	n     int
}

func (k *menuKeys) Read(p []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case k.first != "":
		n := copy(p, k.first)
		k.first = k.first[n:]
		return n, nil
	case k.n > 0:
		// slowly: a menu that has its answer stops reading after one more
		// read, and the next question gets the rest
		time.Sleep(50 * time.Millisecond)
		k.n--
		return copy(p, "\r"), nil
	}
	return 0, io.EOF
}

// Load a packed file offers the packed files of the project's course in
// both Downloads folders, newest first, ten at most, with where they are;
// other zips and other courses' files are not offered; "Another file …"
// asks for the path, and so does a course without any (part 7m).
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
	found := a.packedFiles("abp-fmba-2027")
	var got []string
	for _, f := range found {
		got = append(got, f.path)
	}
	if strings.Join(got, "\n") != newer+"\n"+older {
		t.Errorf("offered %q, want the newer, then the older", got)
	}
	labels := []string{}
	for _, c := range a.packedChoices(found) {
		labels = append(labels, c.label)
	}
	if want := []string{"abp-team-2027-03-02-1100 (1).zip (packed today 11:00, in Windows' Downloads)",
		"abp-team-2027-03-01-0900.zip (packed yesterday 09:40)", "Another file …"}; !slices.Equal(labels, want) {
		t.Errorf("menu %q, want %q", labels, want)
	}
	p := &project.Project{Name: "abp-team", Course: "abp-fmba-2027"}
	a, _ = l.app()
	a.In = &menuKeys{first: "\r"} // Enter: the first, the newest
	if file, err := a.pickPacked(p); err != nil || file != newer {
		t.Errorf("picked %q %v", file, err)
	}
	a, out := l.app()
	a.In = &menuKeys{first: "G\r", n: 5} // the last: Another file …, then the path, here none
	if file, err := a.pickPacked(p); err != nil || file != "" || !strings.Contains(out.String(), "The packed file") {
		t.Errorf("another: %q %v\n%s", file, err, out)
	}

	// ten at most: the newest
	for i := range 12 {
		writePacked(t, filepath.Join(home, fmt.Sprintf("many-%02d.zip", i)), "ml-2027", now, now.Add(time.Duration(i)*time.Minute))
	}
	got = nil
	for _, f := range a.packedFiles("ml-2027") {
		got = append(got, filepath.Base(f.path))
	}
	if len(got) != 10 || got[0] != "many-11.zip" || got[9] != "many-02.zip" {
		t.Errorf("many: %q", got)
	}
	// none of a course: the question for the path comes at once
	if f := a.packedFiles("om-2027"); len(f) != 0 {
		t.Errorf("offered for another course: %v", f)
	}
}
