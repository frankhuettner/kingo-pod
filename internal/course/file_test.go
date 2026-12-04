package course

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
)

// testCourse makes the course abp-fmba-2027 with the starter files and a
// few more, and its signing key.
func testCourse(t testing.TB) (*Contents, *Key) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "abp-fmba-2027")
	if err := New(dir, 2026); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"course-material/workbook-1.md":  "# Workbook 1\n",
		"course-material/data/sales.csv": "month,sales\n1,10\n",
		"ai-briefing/rules.md":           "Answer in English.\n",
		"course-material/Überblick-é.md": "Unicode names travel too.\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
	}
	os.Mkdir(filepath.Join(dir, "course-material", "empty"), 0o755)
	key, _, err := NewKey(filepath.Join(t.TempDir(), "abp-fmba-2027.key"), "abp-fmba-2027", day)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c, key
}

// pack builds the course file and returns its bytes.
func pack(t testing.TB, c *Contents, key *Key, password string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), c.Name+".kp")
	if _, err := c.Pack(out, key, password); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func check(data []byte, want Want) (*File, error) {
	return Check(bytes.NewReader(data), int64(len(data)), want)
}

func open(t *testing.T, data []byte, want Want, password string) (*Unpacked, error) {
	t.Helper()
	f, err := check(data, want)
	if err != nil {
		return nil, err
	}
	return f.Unpack(t.TempDir(), password)
}

func TestPackOpen(t *testing.T) {
	c, key := testCourse(t)
	for _, password := range []string{"", "k7mq-x2pd-9hfa-3rtw"} {
		data := pack(t, c, key, password)
		f, err := check(data, Want{Course: "abp-fmba-2027", Public: key.Public})
		if err != nil {
			t.Fatal(err)
		}
		if f.Course != "abp-fmba-2027" || f.Version != "1.0.0" || f.Encrypted != (password != "") {
			t.Errorf("head %+v", f.Head)
		}
		dir := t.TempDir()
		u, err := f.Unpack(dir, password)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(u.Files, c.Files) || u.Spec.Version != "1.0.0" {
			t.Errorf("files %v\nwant %v", u.Files, c.Files)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "course-material", "data", "sales.csv"))
		if string(got) != "month,sales\n1,10\n" {
			t.Errorf("sales.csv: %q", got)
		}
		if fi, err := os.Stat(filepath.Join(dir, "course-material", "empty")); err != nil || !fi.IsDir() {
			t.Errorf("an empty folder is lost: %v", err)
		}
		if bytes.Contains(data, []byte("age-encryption.org/v1")) != (password != "") {
			t.Errorf("password %q: encrypted is %v", password, !f.Encrypted)
		}
	}
}

// layout finds the three parts' content in a course file: [start, end).
func layout(t *testing.T, data []byte) [3][2]int {
	t.Helper()
	var out [3][2]int
	tr := tar.NewReader(bytes.NewReader(data))
	at := 0
	for i := range out {
		hd, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		at += 512 // one header block each: names are short, no PAX
		out[i] = [2]int{at, at + int(hd.Size)}
		at += (int(hd.Size) + 511) / 512 * 512
	}
	return out
}

// Each byte of each part is covered: change it, and kingo refuses the file.
func TestCheckRefusesAChangedByte(t *testing.T) {
	c, key := testCourse(t)
	data := pack(t, c, key, "")
	parts := layout(t, data)
	for i, p := range parts {
		step := 1
		if i == 2 {
			step = 7
		}
		for at := p[0]; at < p[1]; at += step {
			bad := bytes.Clone(data)
			bad[at] ^= 0x01
			if _, err := check(bad, Want{}); err == nil {
				t.Fatalf("part %d, byte %d: Check took the changed file", i, at-p[0])
			}
		}
	}
}

// A file that changes after Check: Unpack reads it once more, and refuses.
func TestUnpackSeesAChange(t *testing.T) {
	c, key := testCourse(t)
	for _, password := range []string{"", "k7mq-x2pd-9hfa-3rtw"} {
		data := pack(t, c, key, password)
		parts := layout(t, data)
		for _, at := range []int{parts[2][0] + 30, (parts[2][0] + parts[2][1]) / 2, parts[2][1] - 1} {
			f, err := check(data, Want{})
			if err != nil {
				t.Fatal(err)
			}
			bad := bytes.Clone(data)
			bad[at] ^= 0x01
			f.r = bytes.NewReader(bad)
			if _, err := f.Unpack(t.TempDir(), password); err == nil {
				t.Errorf("password %q, byte %d: Unpack took the changed file", password, at)
			}
		}
	}
}

func TestCheckRefuses(t *testing.T) {
	c, key := testCourse(t)
	data := pack(t, c, key, "")
	other, _, _ := NewKey(filepath.Join(t.TempDir(), "x.key"), "abp-fmba-2027", day)
	f, _ := check(data, Want{})
	cases := []struct {
		name string
		data []byte
		want Want
		msg  string
	}{
		{"another key", data, Want{Public: other.Public}, "it is signed with the key " + Fingerprint(key.Public) + ", but your course has the key "},
		{"another course", data, Want{Course: "om-2027"}, "it holds the course abp-fmba-2027 instead of om-2027"},
		{"older", data, Want{After: "1.1.0"}, "it holds version 1.0.0 of abp-fmba-2027, which is older than your version 1.1.0. kingo-pod never goes back to an older version"},
		{"same version, other content", data, Want{After: "1.0.0", AfterSHA256: strings.Repeat("0", 64)}, "again, but its content is not the same"},
		// the tar ends in two empty blocks of 512; the last block before
		// them holds at least one byte of the payload
		{"cut short in the payload", data[:len(data)-1024-512], Want{}, "it is cut short"},
		{"cut short in the head", data[:600], Want{}, "it is cut short"},
		{"empty", nil, Want{}, "it is cut short"},
		{"no tar", []byte(strings.Repeat("x", 2048)), Want{}, "kingo-pod does not take this course package"},
		{"a part too many", withPart(t, data, "extra", []byte("x")), Want{}, "it holds more than a course package does"},
	}
	for _, c := range cases {
		_, err := open(t, c.data, c.want, "")
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s:\n got %v\nwant …%s…", c.name, err, c.msg)
		}
	}
	if _, err := check(data, Want{After: "1.0.0", AfterSHA256: f.SHA256}); !errors.Is(err, ErrHave) {
		t.Errorf("the same file again: %v", err)
	}
	if _, err := check(data, Want{Course: "abp-fmba-2027", Public: key.Public, After: "0.9.0"}); err != nil {
		t.Errorf("a newer version: %v", err)
	}
}

// withPart is data with one more part at its end.
func withPart(t *testing.T, data []byte, name string, content []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	b.Write(data[:len(data)-1024]) // without the two empty blocks that end a tar
	tw := tar.NewWriter(&b)
	tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(content))})
	tw.Write(content)
	tw.Close()
	return b.Bytes()
}

// craft signs a course file around payload, as kingo course build would.
func craft(t *testing.T, key *Key, h Head, payload []byte) []byte {
	t.Helper()
	sum := sha256.Sum256(payload)
	if h.Format == 0 {
		h.Format = Format
	}
	if h.Course == "" {
		h.Course, h.Version = "abp-fmba-2027", "1.0.0"
	}
	h.Public = base64.StdEncoding.EncodeToString(key.Public)
	h.Size, h.SHA256 = int64(len(payload)), hex.EncodeToString(sum[:])
	head, err := toml.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := writeFile(&b, head, key.Sign(append([]byte(signedPrefix), head...)), bytes.NewReader(payload), int64(len(payload))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type entry struct {
	name string
	kind byte // tar.TypeReg, TypeDir, TypeSymlink, …
	text string
}

const spec = "title = \"ABP\"\nversion = \"1.0.0\"\nchanges = \"New.\"\n"

// payload is a tar.gz of entries, with kingo-course.toml first unless
// noSpec.
func payload(t testing.TB, noSpec bool, entries ...entry) []byte {
	t.Helper()
	return payloadAt(t, gzip.DefaultCompression, noSpec, entries...)
}

func payloadAt(t testing.TB, level int, noSpec bool, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&b, level)
	tw := tar.NewWriter(gz)
	if !noSpec {
		entries = append([]entry{{SpecFile, tar.TypeReg, spec}}, entries...)
	}
	for _, e := range entries {
		hd := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0o644}
		switch e.kind {
		case tar.TypeReg:
			hd.Size = int64(len(e.text))
		case tar.TypeSymlink, tar.TypeLink:
			hd.Linkname = e.text
		}
		if err := tw.WriteHeader(hd); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(e.text))
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func TestUnpackRefuses(t *testing.T) {
	_, key := testCourse(t)
	reg := func(name string) entry { return entry{name, tar.TypeReg, "x"} }
	cases := []struct {
		name    string
		payload []byte
		msg     string
	}{
		{"link", payload(t, false, entry{"course-material/", tar.TypeDir, ""}, entry{"course-material/keys", tar.TypeSymlink, "/Users/x/.config/kingo-pod/keys.toml"}),
			`"course-material/keys", which is no file and no folder. It may be a link`},
		{"hard link", payload(t, false, reg("course-material/a.md"), entry{"course-material/b.md", tar.TypeLink, "course-material/a.md"}), "It may be a link"},
		{"up and out", payload(t, false, reg("course-material/../../x")), "leads out of the course folder"},
		{"absolute", payload(t, false, reg("/etc/x")), "leads out of the course folder"},
		{"hidden", payload(t, false, reg("course-material/.env")), "is hidden"},
		{"hidden folder", payload(t, false, reg("ai-skills/.claude/settings.json")), "is hidden"},
		{"no part of a course", payload(t, false, reg("notes/x.md")), "is no part of a course"},
		{"AGENTS.md", payload(t, false, reg("AGENTS.md")), "is no part of a course"},
		{"kingo-pod's own", payload(t, false, reg("ai-briefing/look-at-pages.md")), "kingo-pod writes into each project itself"},
		{"kingo-pod's own skill", payload(t, false, reg("ai-skills/write-notes-for-next-session/SKILL.md")), "kingo-pod writes into each project itself"},
		{"kingo-pod's own, in capitals", payload(t, false, reg("ai-briefing/Look-At-Pages.md")), "kingo-pod writes into each project itself"},
		{"kingo-pod's own skill, in capitals", payload(t, false, reg("ai-skills/Write-Notes-For-Next-Session/SKILL.md")), "kingo-pod writes into each project itself"},
		{"a file for a folder", payload(t, false, reg("ai-skills")), "must be a folder"},
		{"control character", payload(t, false, reg("course-material/a\x1b[2J.md")), "holds a character that does not show"},
		{"twice", payload(t, false, reg("course-material/a.md"), reg("course-material/a.md")), `"course-material/a.md" twice`},
		{"case", payload(t, false, reg("course-material/Data.csv"), reg("course-material/data.csv")), "would be one file on a Mac"},
		{"case of a folder", payload(t, false, reg("course-material/Data/a.csv"), reg("course-material/data/b.csv")), "would be one file on a Mac"},
		{"unicode form", payload(t, false, reg("course-material/caf\u00e9.md"), reg("course-material/cafe\u0301.md")), "would be one file on a Mac"},
		{"no kingo-pod-course.toml", payload(t, true, reg("course-material/a.md")), "it has no kingo-pod-course.toml"},
		{"a later field", payload(t, true, entry{SpecFile, tar.TypeReg, "port-offset = 2028\n" + spec + "[apps]\non = [\"n8n\"]\nmore = [\"langflow\"]\nfrom = \"2.0.0\"\n"}), "version 1.0.0 of the course abp-fmba-2027 needs a newer kingo-pod"},
		{"app versions of a later kingo-pod", payload(t, true, entry{SpecFile, tar.TypeReg, "port-offset = 2028\n" + spec + "[apps]\non = [\"n8n\"]\nfrom = \"9.0.0\"\n"}), "version 1.0.0 of the course abp-fmba-2027 needs a newer kingo-pod"},
		{"another version", payload(t, true, entry{SpecFile, tar.TypeReg, strings.Replace(spec, "1.0.0", "1.0.1", 1)}), "says version 1.0.1, but its head says version 1.0.0"},
		{"not gzip", []byte("plain text"), "its content is damaged"},
		{"a bomb", bomb(t), "larger than 1024 MB unpacked"},
		{"more after the end", tail(t), "it holds more than its files"},
	}
	for _, c := range cases {
		_, err := open(t, craft(t, key, Head{}, c.payload), Want{}, "")
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s:\n got %v\nwant …%s…", c.name, err, c.msg)
		}
	}
}

// bomb is a payload whose one file says it holds more than kingo unpacks.
func bomb(t *testing.T) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: SpecFile, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(spec))})
	tw.Write([]byte(spec))
	tw.WriteHeader(&tar.Header{Name: "course-material/zeros", Typeflag: tar.TypeReg, Mode: 0o644, Size: fetch.MaxTree + 1})
	tw.Write(make([]byte, 1<<20)) // the rest never comes
	gz.Close()
	return b.Bytes()
}

// tail is a payload with a megabyte of zeros after the tar's end.
func tail(t *testing.T) []byte {
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	tw.WriteHeader(&tar.Header{Name: SpecFile, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(spec))})
	tw.Write([]byte(spec))
	tw.Close()
	raw.Write(make([]byte, 1<<20))
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	gz.Write(raw.Bytes())
	gz.Close()
	return b.Bytes()
}

func TestTooManyFiles(t *testing.T) {
	_, key := testCourse(t)
	entries := make([]entry, MaxFiles+1)
	for i := range entries {
		entries[i] = entry{fmt.Sprintf("course-material/d%02d/f%05d", i/1000, i), tar.TypeReg, ""}
	}
	if _, err := open(t, craft(t, key, Head{}, payload(t, false, entries...)), Want{}, ""); err == nil || !strings.Contains(err.Error(), "more than 10000 files") {
		t.Errorf("%v", err)
	}
}

func TestNewerFormat(t *testing.T) {
	_, key := testCourse(t)
	data := craft(t, key, Head{Format: 2, Course: "abp-fmba-2027", Version: "2.0.0"}, payload(t, false))
	var newer *NewerError
	if _, err := check(data, Want{}); !errors.As(err, &newer) || err.Error() != "version 2.0.0 of the course abp-fmba-2027 needs a newer kingo-pod. Get it with: kp update" {
		t.Errorf("%v", err)
	}
	// a name that cannot be shown is left out
	data = craft(t, key, Head{Format: 3, Course: "\x1b[2J", Version: "1.0.0"}, payload(t, false))
	if _, err := check(data, Want{}); err == nil || err.Error() != "this course package needs a newer kingo-pod. Get it with: kp update" {
		t.Errorf("%v", err)
	}
}

func TestPassword(t *testing.T) {
	c, key := testCourse(t)
	data := pack(t, c, key, "k7mq-x2pd-9hfa-3rtw")
	for _, p := range []string{"", "k7mq-x2pd-9hfa-3rtW", "wrong"} {
		if _, err := open(t, data, Want{}, p); !errors.Is(err, ErrPassword) {
			t.Errorf("%q: %v", p, err)
		}
	}
	// the password may come again: kingo asks once more
	f, _ := check(data, Want{})
	if _, err := f.Unpack(t.TempDir(), "wrong"); !errors.Is(err, ErrPassword) {
		t.Fatal(err)
	}
	if _, err := f.Unpack(t.TempDir(), "k7mq-x2pd-9hfa-3rtw"); err != nil {
		t.Errorf("the right one after a wrong one: %v", err)
	}
}

// A payload swapped after Check for another valid one, of the same size:
// gzip finds nothing wrong, the SHA-256 does.
func TestUnpackSeesASwap(t *testing.T) {
	_, key := testCourse(t)
	p1 := payloadAt(t, gzip.NoCompression, false, entry{"course-material/a.md", tar.TypeReg, "aaaa"})
	p2 := payloadAt(t, gzip.NoCompression, false, entry{"course-material/a.md", tar.TypeReg, "bbbb"})
	if len(p1) != len(p2) {
		t.Fatalf("sizes %d %d", len(p1), len(p2))
	}
	data := craft(t, key, Head{}, p1)
	f, err := check(data, Want{})
	if err != nil {
		t.Fatal(err)
	}
	swapped := bytes.Replace(data, p1, p2, 1)
	f.r = bytes.NewReader(swapped)
	if _, err := f.Unpack(t.TempDir(), ""); err == nil || !strings.Contains(err.Error(), "it changed while kingo-pod read it") {
		t.Errorf("%v", err)
	}
}

// FuzzOpen: whatever a file holds, kingo neither panics nor writes outside
// the folder it unpacks into.
func FuzzOpen(f *testing.F) {
	c, key := testCourse(f)
	f.Add(pack(f, c, key, ""))
	f.Add(pack(f, c, key, "k7mq-x2pd-9hfa-3rtw"))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := check(data, Want{})
		if err != nil {
			return
		}
		parent := t.TempDir()
		dir := filepath.Join(parent, "in")
		os.Mkdir(dir, 0o755)
		file.Unpack(dir, "k7mq-x2pd-9hfa-3rtw")
		if entries, _ := os.ReadDir(parent); len(entries) != 1 {
			t.Errorf("wrote next to its folder: %v", entries)
		}
	})
}

// FuzzPayload: the payload, which the signature covers, but which kingo
// unpacks with the same care as if it did not.
func FuzzPayload(f *testing.F) {
	f.Add(payload(f, false, entry{"course-material/", tar.TypeDir, ""}, entry{"course-material/a.md", tar.TypeReg, "a"}))
	f.Add(payload(f, false, entry{"course-material/x", tar.TypeSymlink, "../../x"}))
	f.Fuzz(func(t *testing.T, data []byte) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "in")
		os.Mkdir(dir, 0o755)
		files, err := unpackPayload(bytes.NewReader(data), dir)
		if entries, _ := os.ReadDir(parent); len(entries) != 1 {
			t.Errorf("wrote next to its folder: %v", entries)
		}
		if err != nil {
			return
		}
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Type()&os.ModeSymlink != 0 {
				t.Errorf("a link: %s", p)
			}
			return nil
		})
		if _, ok := files[SpecFile]; !ok {
			t.Error("no kingo-pod-course.toml, and no error")
		}
	})
}
