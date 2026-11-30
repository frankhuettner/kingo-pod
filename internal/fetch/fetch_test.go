package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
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

func tgz(t *testing.T, name string, body []byte) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "README", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg})
	tw.Write([]byte("hi"))
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write(body)
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func zipped(t *testing.T, name string, body []byte) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create(name)
	w.Write(body)
	zw.Close()
	return b.Bytes()
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func serve(t *testing.T, files map[string][]byte) (*httptest.Server, *int) {
	hits := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv, hits
}

func TestGetArchivesAndPlain(t *testing.T) {
	prog := []byte("#!/bin/sh\necho nono\n")
	tarball := tgz(t, "nono-v0.82.0-aarch64-apple-darwin/nono", prog)
	zipfile := zipped(t, "opencode", prog)
	srv, hits := serve(t, map[string][]byte{"/nono.tar.gz": tarball, "/oc.zip": zipfile, "/claude": prog})
	share, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()

	items := []Item{
		{Name: "nono", Version: "0.82.0", URL: srv.URL + "/nono.tar.gz", SHA256: sum(tarball), Member: "nono-v0.82.0-aarch64-apple-darwin/nono"},
		{Name: "opencode", Version: "2.4.2", URL: srv.URL + "/oc.zip", SHA256: sum(zipfile), Member: "opencode"},
		{Name: "claude", Version: "2.1.340", URL: srv.URL + "/claude", SHA256: sum(prog)},
	}
	for _, it := range items {
		p, err := Get(ctx, srv.Client(), it, share, cache)
		if err != nil {
			t.Fatalf("%s: %v", it.Name, err)
		}
		got, _ := os.ReadFile(p)
		fi, _ := os.Stat(p)
		if !bytes.Equal(got, prog) || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %q %v", it.Name, got, fi.Mode())
		}
		if !it.Have(share) {
			t.Errorf("%s: Have is false after Get", it.Name)
		}
	}
	before := *hits
	if _, err := Get(ctx, srv.Client(), items[0], share, cache); err != nil || *hits != before {
		t.Errorf("second Get downloaded again: %v, hits %d → %d", err, before, *hits)
	}
	if left, _ := os.ReadDir(cache); len(left) != 0 {
		t.Errorf("downloads left in the cache: %v", left)
	}
}

func TestGetRejectsWrongChecksum(t *testing.T) {
	prog := []byte("evil")
	srv, _ := serve(t, map[string][]byte{"/claude": prog})
	share := t.TempDir()
	it := Item{Name: "claude", Version: "1", URL: srv.URL + "/claude", SHA256: strings.Repeat("0", 64)}
	_, err := Get(context.Background(), srv.Client(), it, share, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "threw it away") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(it.Program(share)); err == nil {
		t.Error("a file with the wrong checksum was installed")
	}
}

// The version before stays, for a session that still runs from it; older
// ones go.
func TestGetRemovesOldVersions(t *testing.T) {
	prog := []byte("x")
	srv, _ := serve(t, map[string][]byte{"/c": prog})
	share := t.TempDir()
	older := filepath.Join(share, "claude", "2.1.0")
	before := filepath.Join(share, "claude", "2.1.1")
	os.MkdirAll(older, 0o755)
	os.MkdirAll(before, 0o755)
	os.Chtimes(older, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))
	it := Item{Name: "claude", Version: "2.1.2", URL: srv.URL + "/c", SHA256: sum(prog)}
	if _, err := Get(context.Background(), srv.Client(), it, share, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(older); err == nil {
		t.Error("the older version is still there")
	}
	if _, err := os.Stat(before); err != nil {
		t.Error("the version before went")
	}
}

func TestOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", "Tue, 02 Mar 2027 11:40:00 GMT")
		w.Header().Set("Age", "290")
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("hi"))
	}))
	defer srv.Close()
	want := time.Date(2027, 3, 2, 11, 44, 50, 0, time.UTC)
	body, date, err := Open(context.Background(), srv.Client(), srv.URL+"/x")
	if err != nil || !date.Equal(want) {
		t.Fatalf("%v %v", date, err)
	}
	body.Close()
	if _, date, err := Open(context.Background(), srv.Client(), srv.URL+"/gone"); err == nil || !strings.Contains(err.Error(), "answered 404") || !date.Equal(want) {
		t.Errorf("gone: %v %v", date, err)
	}
	file := filepath.Join(t.TempDir(), "a b")
	os.WriteFile(file, []byte("x"), 0o644)
	for _, src := range []string{"file://" + file, "file:" + file} {
		body, _, err := Open(context.Background(), nil, src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		body.Close()
	}
}

func TestGetMissingMemberAndNoURL(t *testing.T) {
	tarball := tgz(t, "other", []byte("x"))
	srv, _ := serve(t, map[string][]byte{"/n.tar.gz": tarball})
	it := Item{Name: "nono", Version: "1", URL: srv.URL + "/n.tar.gz", SHA256: sum(tarball), Member: "nono"}
	if _, err := Get(context.Background(), srv.Client(), it, t.TempDir(), t.TempDir()); err == nil {
		t.Error("archive without the program accepted")
	}
	if _, err := Get(context.Background(), srv.Client(), Item{Name: "x", Version: "1"}, t.TempDir(), t.TempDir()); err == nil {
		t.Error("item without URL accepted")
	}
}
