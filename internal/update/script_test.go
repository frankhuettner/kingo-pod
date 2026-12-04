package update

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Pre-releases by the version (Frank, 3 Dec 2026: "Die Version
// entscheidet"): a release gets releases only, a pre-release or --next
// the newer of both, and never an older one.
func TestFor(t *testing.T) {
	rel := func(v string) Release { return Release{Version: v} }
	for _, c := range []struct {
		release, next, own string
		wantNext           bool
		want               string
	}{
		{"2.0.0", "", "2.0.0", false, "2.0.0"},
		{"2.0.0", "2.0.1-rc.1", "2.0.0", false, "2.0.0"},     // a release keeps to releases
		{"2.0.0", "2.0.1-rc.1", "2.0.0", true, "2.0.1-rc.1"}, // unless it asks: --next
		{"2.0.0", "2.0.1-rc.1", "2.0.1-rc.1", false, "2.0.1-rc.1"},
		{"2.0.1", "2.0.1-rc.2", "2.0.1-rc.1", false, "2.0.1"}, // the release passed the pre-release
		{"2.0.0", "2.0.1-rc.2", "2.0.0-rc.6", false, "2.0.1-rc.2"},
		{"2.0.0-rc.7", "", "2.0.0-rc.6", false, "2.0.0-rc.7"},
		{"2.0.0", "1.9.0-rc.1", "2.0.0", true, "2.0.0"}, // an older next is none
	} {
		s := Script{Release: rel(c.release), Next: rel(c.next)}
		if got := s.For(c.own, c.wantNext).Version; got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestParseNext(t *testing.T) {
	sum, other := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	s, err := Parse([]byte("version=\"2.0.0\"\nsha256_linux_amd64=\"" + sum + "\"\nnext=\"2.0.1-rc.1\"\nnext_sha256_linux_amd64=\"" + other + "\"\n"))
	if err != nil || s.Release.Version != "2.0.0" || s.Release.SHA256["linux-amd64"] != sum ||
		s.Next.Version != "2.0.1-rc.1" || s.Next.SHA256["linux-amd64"] != other {
		t.Errorf("%+v %v", s, err)
	}
	if s, err := Parse([]byte("version=\"2.0.0\"\nnext=\"\"\n")); err != nil || s.Next.Version != "" {
		t.Errorf("no next: %+v %v", s, err)
	}
	if _, err := Parse([]byte("version=\"2.0.0\"\nnext=\"$(evil)\"\n")); err == nil || !strings.Contains(err.Error(), "as the next") {
		t.Errorf("a next that is no version: %v", err)
	}
}

// kingo 2.0.0-rc.1 to rc.6 read install.sh with these, as they were: they
// find the first block only, so they come to the release (or, until the
// first one, to the newest pre-release).
var (
	oldVersionLine = regexp.MustCompile(`(?m)^version="([^"\n]*)"$`)
	oldSumLine     = regexp.MustCompile(`(?m)^sha256_(darwin|linux)_(arm64|amd64)="([0-9a-f]{64})"$`)
)

// stamp runs scripts/stamp-install.sh for version v, with programs whose
// content is v and their platform, from in to a new file; it returns that
// file and the programs' folder.
func stamp(t *testing.T, v, in string) (out, dist string) {
	t.Helper()
	out, dist, err := stamping(t, v, in)
	if err != nil {
		t.Fatal(err)
	}
	return out, dist
}

// stamping is stamp, with the script's error.
func stamping(t *testing.T, v, in string) (out, dist string, err error) {
	t.Helper()
	dist = t.TempDir()
	os.WriteFile(filepath.Join(dist, "VERSION"), []byte(v+"\n"), 0o644)
	var sums []string
	for _, p := range []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64"} {
		program := []byte("#!/bin/sh\necho \"kingo-pod " + v + " $*\"\n")
		os.WriteFile(filepath.Join(dist, "kp-"+p), program, 0o755)
		h := sha256.Sum256(program)
		sums = append(sums, hex.EncodeToString(h[:])+"  kp-"+p)
	}
	os.WriteFile(filepath.Join(dist, "SHA256SUMS"), []byte(strings.Join(sums, "\n")+"\n"), 0o644)
	out = filepath.Join(t.TempDir(), "install.sh")
	if b, err := exec.Command("sh", "../../scripts/stamp-install.sh", dist, in, out).CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("stamp %s: %v %s", v, err, b)
	}
	return out, dist, nil
}

func parseFile(t *testing.T, path string) (Script, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return s, data
}

// The blocks as the release stamps them: until the first release each
// pre-release in the first; then a release there, a pre-release in next,
// and the next release empties next. Stamping again changes nothing, as
// the release workflow checks.
func TestStamp(t *testing.T) {
	rc7, _ := stamp(t, "2.0.0-rc.7", "../../install.sh")
	if s, _ := parseFile(t, rc7); s.Release.Version != "2.0.0-rc.7" || s.Next.Version != "" {
		t.Errorf("before the first release: %+v", s)
	}
	rel, _ := stamp(t, "2.0.0", rc7)
	rc, _ := stamp(t, "2.0.1-rc.1", rel)
	s, data := parseFile(t, rc)
	if s.Release.Version != "2.0.0" || s.Next.Version != "2.0.1-rc.1" || len(s.Next.SHA256) != 4 || s.Next.SHA256["linux-amd64"] == s.Release.SHA256["linux-amd64"] {
		t.Errorf("a pre-release after a release: %+v", s)
	}
	// what rc.1 to rc.6 read of it: the release, with its sums
	if m := oldVersionLine.FindSubmatch(data); m == nil || string(m[1]) != "2.0.0" {
		t.Errorf("an old kingo-pod reads %q", m)
	}
	for _, m := range oldSumLine.FindAllSubmatch(data, -1) {
		if string(m[3]) != s.Release.SHA256[string(m[1])+"-"+string(m[2])] {
			t.Errorf("an old kingo-pod reads the sum of the pre-release: %s", m[0])
		}
	}
	again, _ := stamp(t, "2.0.1-rc.1", rc)
	if a, b := read(t, rc), read(t, again); a != b {
		t.Error("stamping the same pre-release again changed install.sh")
	}
	next, _ := stamp(t, "2.0.1", rc)
	if s, _ := parseFile(t, next); s.Release.Version != "2.0.1" || s.Next.Version != "" || len(s.Next.SHA256) != 0 {
		t.Errorf("the release after it: %+v", s)
	}
	// a release before the next one keeps it; a pre-release older than the
	// release is refused (code review of step 5)
	later, _ := stamp(t, "2.1.0-rc.2", rel)
	patch, _ := stamp(t, "2.0.1", later)
	if s, _ := parseFile(t, patch); s.Release.Version != "2.0.1" || s.Next.Version != "2.1.0-rc.2" {
		t.Errorf("a patch beside a next: %+v", s)
	}
	if _, _, err := stamping(t, "2.0.0-rc.8", rel); err == nil || !strings.Contains(err.Error(), "is not newer than the release 2.0.0") {
		t.Errorf("an older pre-release: %v", err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The curl line: the release, or with --next the pre-release, each checked
// against its own sums; a course's address after it, or before --next.
func TestInstallNext(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	rel, _ := stamp(t, "2.0.0", "../../install.sh")
	script, nextDist := stamp(t, "2.0.1-rc.1", rel)
	run := func(args ...string) (string, error) {
		home := t.TempDir()
		cmd := exec.Command("sh", append([]string{script}, args...)...)
		if len(args) > 0 && args[0] == "release" { // the release's install.sh, without a next
			cmd = exec.Command("sh", append([]string{rel}, args[1:]...)...)
		}
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "KINGO_INSTALL_FROM=file://" + nextDist}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// the programs here are the pre-release's: the release's sums refuse them
	if out, err := run("https://example.edu/c.kp"); err == nil || !strings.Contains(out, "is not the kingo-pod 2.0.0 it should be") {
		t.Errorf("the release from the pre-release's programs: %v %s", err, out)
	}
	// without a next, --next says so and takes the release
	if out, _ := run("release", "--next"); !strings.Contains(out, "There is no kingo-pod before its release now, so this is the release.") {
		t.Errorf("--next without a next: %s", out)
	}
	for _, args := range [][]string{{"--next", "https://example.edu/c.kp"}, {"https://example.edu/c.kp", "--next"}} {
		out, err := run(args...)
		if err != nil || !strings.Contains(out, "✓ kingo-pod 2.0.1-rc.1 is in ~/.local/bin") || !strings.Contains(out, "kingo-pod 2.0.1-rc.1 setup --course https://example.edu/c.kp") {
			t.Errorf("%v: %v %s", args, err, out)
		}
	}
}
