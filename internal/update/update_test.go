package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The install.sh of the repo, as the release stamped it.
func TestParseTheRepo(t *testing.T) {
	data, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64"} {
		if len(r.Release.SHA256[p]) != 64 {
			t.Errorf("%s: %q", p, r.Release.SHA256[p])
		}
	}
	t.Logf("%s", r.Release.Version)
}

// TestTheLinesNameThisPlace: every curl line, and the downloads of
// install.sh, name the place kp update reads (Source, Releases), so that
// a move changes all of them (8 Dec 2026: to skkgsb/kingo-pod).
func TestTheLinesNameThisPlace(t *testing.T) {
	for _, f := range []string{"../../install.sh", "../../README.md", "../../docs/STUDENT-GUIDE.md"} {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		if !strings.Contains(s, "curl -fsSL "+Source+" | sh") {
			t.Errorf("%s has no curl line with %s", f, Source)
		}
		if n := strings.Count(s, "raw.githubusercontent.com/"); n != strings.Count(s, Source) {
			t.Errorf("%s names %d places on raw.githubusercontent.com, not all %s", f, n, Source)
		}
	}
	data, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "from=${KINGO_INSTALL_FROM:-"+Releases+"/v$version}") {
		t.Errorf("install.sh does not download from %s", Releases)
	}
}

func TestParse(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	r, err := Parse([]byte("#!/bin/sh\nversion=\"2.0.0-rc.2\"\nsha256_darwin_arm64=\"" + sum + "\"\nsha256_linux_amd64=\"\"\n"))
	if err != nil || r.Release.Version != "2.0.0-rc.2" || r.Release.SHA256["darwin-arm64"] != sum || r.Release.SHA256["linux-amd64"] != "" {
		t.Errorf("%+v %v", r, err)
	}
	for script, want := range map[string]string{
		"version=\"\"\n":             "no release yet",
		"echo hello\n":               "no version",
		"version=\"2.0.0; rm\"\n":    "which is no version",
		"  version=\"2.0.0\"\n":      "no version", // only a line of its own
		"version=\"2.0.0\" # x\n":    "no version",
		"version=\"$(evil)\"\n":      "which is no version",
		"version=\"2.0.0-rc.1\"\n":   "",
		"version='2.0.0-rc.1'\n":     "no version",
		"version=\"2.0.0-rc.1\"\r\n": "no version",
	} {
		_, err := Parse([]byte(script))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", script, err, want)
		}
	}
}

func TestNewestAndReplace(t *testing.T) {
	program := []byte("#!/bin/sh\necho kingo-pod 9.9.9\n")
	h := sha256.Sum256(program)
	sum := hex.EncodeToString(h[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/install.sh":
			w.Write([]byte("version=\"9.9.9\"\nsha256_linux_amd64=\"" + sum + "\"\n"))
		case "/v9.9.9/kp-linux-amd64":
			w.Write(program)
		case "/bad/kp-linux-amd64":
			w.Write(append(program, 'x'))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	r, date, err := Newest(ctx, srv.Client(), srv.URL+"/install.sh")
	if err != nil || r.Release.Version != "9.9.9" || r.Release.SHA256["linux-amd64"] != sum {
		t.Fatalf("%+v %v", r, err)
	}
	if time.Since(date) > time.Minute {
		t.Errorf("server time %v", date)
	}
	if _, _, err := Newest(ctx, srv.Client(), srv.URL+"/gone"); err == nil || !strings.Contains(err.Error(), "answered with the error 404") {
		t.Errorf("gone: %v", err)
	}

	dir := t.TempDir()
	dest := filepath.Join(dir, "kingo")
	os.WriteFile(dest, []byte("old"), 0o755)
	if err := Replace(ctx, srv.Client(), From(srv.URL+"/bad", "9.9.9")+"/kp-linux-amd64", "9.9.9", sum, dest); err == nil || !strings.Contains(err.Error(), "the download of kingo-pod 9.9.9 is not the file that kingo-pod knows") {
		t.Errorf("damaged: %v", err)
	}
	if data, _ := os.ReadFile(dest); string(data) != "old" {
		t.Errorf("a damaged download replaced kingo-pod: %q", data)
	}
	if err := Replace(ctx, srv.Client(), From(srv.URL+"/", "")+"/v9.9.9/kp-linux-amd64", "9.9.9", sum, dest); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dest); string(data) != string(program) {
		t.Errorf("not replaced: %q", data)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", fi.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "kingo-pod-*.download")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	// file:// as in the CI, for the program too
	os.WriteFile(filepath.Join(dir, "next"), program, 0o644)
	os.WriteFile(dest, []byte("old"), 0o755)
	if err := Replace(ctx, nil, "file://"+filepath.Join(dir, "next"), "9.9.9", sum, dest); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dest); string(data) != string(program) {
		t.Errorf("not replaced from a file: %q", data)
	}

	os.WriteFile(filepath.Join(dir, "install.sh"), []byte("version=\"9.9.10\"\n"), 0o644)
	if r, _, err := Newest(ctx, srv.Client(), "file://"+filepath.Join(dir, "install.sh")); err != nil || r.Release.Version != "9.9.10" {
		t.Errorf("file: %+v %v", r, err)
	}
	if From("", "2.0.0") != Releases+"/v2.0.0" {
		t.Errorf("From: %s", From("", "2.0.0"))
	}
}
