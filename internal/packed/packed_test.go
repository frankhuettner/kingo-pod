package packed

import (
	"archive/zip"
	"bytes"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPacked(t *testing.T) {
	when := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	var buf bytes.Buffer
	w, err := Create(&buf, About{Project: "team", Course: "abp-2027", CourseVersion: "1.2.0", Apps: "2.0.0", Kingo: "2.0.0", When: when})
	if err != nil {
		t.Fatal(err)
	}
	w.File("notes.md", false, when, strings.NewReader("my notes"))
	w.File("run.sh", true, when, strings.NewReader("echo"))
	w.Item("n8n", "wf1", when, []byte(`{"id":"wf1"}`))
	w.Item("langflow", "f-1", when, []byte(`{"id":"f-1"}`))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := Read(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if p.About.Course != "abp-2027" || p.About.CourseVersion != "1.2.0" || !p.About.When.Equal(when) {
		t.Errorf("about: %+v", p.About)
	}
	var files []string
	for _, e := range p.Files {
		files = append(files, e.Name)
		if data, _ := e.Read(); e.Name == "notes.md" && string(data) != "my notes" {
			t.Errorf("notes.md: %q", data)
		}
		if e.Exec != (e.Name == "run.sh") {
			t.Errorf("%s: exec %v", e.Name, e.Exec)
		}
	}
	if !slices.Equal(files, []string{"notes.md", "run.sh"}) || len(p.Items["n8n"]) != 1 || p.Items["n8n"][0].Name != "wf1" || p.Items["langflow"][0].Name != "f-1" {
		t.Errorf("files %v, items %+v", files, p.Items)
	}
}

// zipOf is a zip with the files, as anyone may make one.
func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) { // in one order: Read stops at the first it refuses
		w, _ := zw.Create(name)
		w.Write([]byte(files[name]))
	}
	zw.Close()
	return buf.Bytes()
}

func TestReadRefuses(t *testing.T) {
	about := "project = 'x'\nkingo = '2.0.0'\nwhen = 2027-03-02T11:40:00Z\n"
	for name, want := range map[string]string{
		"../x": `it holds "../x"`, "/etc/passwd": `it holds "/etc/passwd"`, ".git/config": `it holds ".git/config"`,
		"sub/.GIT/hooks/pre-commit": `it holds "sub/.GIT/hooks/pre-commit"`, `a\b`: `it holds "a\\b"`,
	} {
		data := zipOf(t, map[string]string{AboutFile: about, name: "x"})
		if _, err := Read(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	data := zipOf(t, map[string]string{"notes.md": "x"})
	if _, err := Read(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrNotPacked) {
		t.Errorf("no %s: %v", AboutFile, err)
	}
	defer func(was int64) { MaxFile = was }(MaxFile)
	MaxFile = 3
	data = zipOf(t, map[string]string{AboutFile: about, "big.md": "four"})
	if _, err := Read(bytes.NewReader(data), int64(len(data))); err == nil || err.Error() != "big.md is too big" {
		t.Errorf("too big: %v", err)
	}
}

func TestIsItem(t *testing.T) {
	for name, want := range map[string]bool{"apps/n8n/wf1.json": true, "apps/langflow/f.json": true, "apps/n8n/a/b.json": false,
		"apps/other/x.json": false, "apps/n8n/.json": false, "apps/n8n/wf1.txt": false, "n8n/wf1.json": false} {
		if IsItem(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

func TestHolds(t *testing.T) {
	secrets := map[string]string{"your key work": "sk-or-v1-0123456789abcdef", "short": "abc"}
	if got := Holds([]byte("KEY=sk-or-v1-0123456789abcdef\n"), secrets); got != "your key work" {
		t.Errorf("%q", got)
	}
	if got := Holds([]byte("abc and sk-or-v1-0123"), secrets); got != "" {
		t.Errorf("%q", got)
	}
	if got := Name("team", time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)); got != "team-2027-03-02-1140.zip" {
		t.Errorf("name: %s", got)
	}
}

// ReadAbout reads only the first entry, where Create puts kingo-pack.toml:
// what Read would load, a zip of anything else, kingo-pack.toml not first,
// stored instead of deflated, too big, or cut off, is no packed file to it
// (part 7m).
func TestReadAbout(t *testing.T) {
	when := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	dir := t.TempDir()
	write := func(name string, build func(zw *zip.Writer)) string {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		build(zw)
		zw.Close()
		path := dir + "/" + name
		os.WriteFile(path, buf.Bytes(), 0o644)
		return path
	}
	var good bytes.Buffer
	w, _ := Create(&good, About{Project: "team", Course: "abp-2027", Kingo: "2.0.0", When: when})
	w.File("notes.md", false, when, strings.NewReader("my notes"))
	w.Close()
	os.WriteFile(dir+"/good.zip", good.Bytes(), 0o644)
	if about, err := ReadAbout(dir + "/good.zip"); err != nil || about.Course != "abp-2027" || !about.When.Equal(when) {
		t.Errorf("good: %+v %v", about, err)
	}
	entry := func(name string, method uint16, data []byte) func(*zip.Writer) {
		return func(zw *zip.Writer) {
			f, _ := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
			f.Write(data)
		}
	}
	about := []byte("project = \"team\"\ncourse = \"abp-2027\"\n")
	for name, path := range map[string]string{
		"photos":     write("photos.zip", entry("photo.jpg", zip.Deflate, []byte("jpg"))),
		"not first":  write("second.zip", func(zw *zip.Writer) { entry("a.md", zip.Deflate, nil)(zw); entry(AboutFile, zip.Deflate, about)(zw) }),
		"stored":     write("stored.zip", entry(AboutFile, zip.Store, about)),
		"too big":    write("big.zip", entry(AboutFile, zip.Deflate, append(about, bytes.Repeat([]byte("# "), maxAbout)...))),
		"cut off":    dir + "/cut.zip",
		"not a zip":  dir + "/text.zip",
		"empty file": dir + "/empty.zip",
	} {
		switch name {
		case "cut off":
			os.WriteFile(path, good.Bytes()[:40], 0o644)
		case "not a zip":
			os.WriteFile(path, []byte("PK, but no zip at all"), 0o644)
		case "empty file":
			os.WriteFile(path, nil, 0o644)
		}
		if got, err := ReadAbout(path); err == nil {
			t.Errorf("%s: read %+v", name, got)
		}
	}
	// Read takes kingo-pack.toml with the same limit
	big, _ := os.ReadFile(dir + "/big.zip")
	if _, err := Read(bytes.NewReader(big), int64(len(big))); err == nil || !strings.Contains(err.Error(), AboutFile+" is too big") {
		t.Errorf("Read of a big %s: %v", AboutFile, err)
	}
}
