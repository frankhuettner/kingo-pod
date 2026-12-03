package packed

import (
	"archive/zip"
	"bytes"
	"errors"
	"maps"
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
