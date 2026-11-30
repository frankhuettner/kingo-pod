// Package fetch downloads the fixed copies kingo starts: nono, Claude Code,
// OpenCode, and kingo itself. Each has a fixed version and a SHA-256 per
// platform; a file that does not match is thrown away (the rule of kingo
// 1.4 for nono, now for all of them).
package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// MaxSize is the largest download kingo accepts.
const MaxSize = 512 << 20

// Item is one program for one platform.
type Item struct {
	Name    string // "nono", "claude", "opencode"
	Version string
	URL     string
	SHA256  string // of the downloaded file, in hex
	Member  string // the program's path inside an archive; "" for a plain program
}

// Dir is where a version lives: <share>/<name>/<version>/.
func (it Item) Dir(share string) string { return filepath.Join(share, it.Name, it.Version) }

// Program is the path of the program once it is there.
func (it Item) Program(share string) string {
	base := it.Name
	if it.Member != "" {
		base = path.Base(it.Member)
	}
	return filepath.Join(it.Dir(share), base)
}

// Have reports whether this version is already there and whole.
func (it Item) Have(share string) bool {
	data, err := os.ReadFile(filepath.Join(it.Dir(share), ".sha256"))
	if err != nil || strings.TrimSpace(string(data)) != strings.ToLower(it.SHA256) {
		return false
	}
	fi, err := os.Stat(it.Program(share))
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o100 != 0
}

// Get makes sure the item is in share and returns the program's path.
// Old versions of the same program are removed afterwards.
func Get(ctx context.Context, client *http.Client, it Item, share, cache string) (string, error) {
	if it.Have(share) {
		return it.Program(share), nil
	}
	if it.URL == "" || len(it.SHA256) != 64 {
		return "", fmt.Errorf("kingo has no download of %s %s for this laptop", it.Name, it.Version)
	}
	file, err := Download(ctx, client, it, cache)
	if err != nil {
		return "", err
	}
	defer os.Remove(file)
	dir := it.Dir(share)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := install(file, it, it.Program(share)); err != nil {
		return "", err
	}
	if err := fsx.WriteFile(filepath.Join(dir, ".sha256"), []byte(strings.ToLower(it.SHA256)+"\n"), 0o644, 0o755); err != nil {
		return "", err
	}
	removeOthers(filepath.Dir(dir), it.Version)
	return it.Program(share), nil
}

// Download gets it.URL into a new file in dir and checks its SHA-256; a
// file that does not match is thrown away. A file:// address reads a file
// on this laptop (the CI's own build of kingo).
func Download(ctx context.Context, client *http.Client, it Item, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	body, _, err := Open(ctx, client, it.URL)
	if err != nil {
		return "", fmt.Errorf("cannot download %s: %w", it.Name, err)
	}
	defer body.Close()
	f, err := os.CreateTemp(dir, it.Name+"-*.download")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, MaxSize+1))
	if err == nil {
		err = f.Sync()
	}
	f.Close()
	if err == nil && n > MaxSize {
		err = fmt.Errorf("the download of %s is larger than %d MB", it.Name, MaxSize>>20)
	}
	if err == nil {
		if got := hex.EncodeToString(h.Sum(nil)); got != strings.ToLower(it.SHA256) {
			err = fmt.Errorf("the download of %s %s is not the file kingo knows (SHA-256 %s); kingo threw it away", it.Name, it.Version, got)
		}
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// Open reads an http(s) address, or a file:/// one on this laptop (the
// CI's own build). date is the server's clock when it answered (its Date
// header, plus Age for an answer from a cache); zero for a file or a
// server that says none. A server that answers with an error still gives
// its date.
func Open(ctx context.Context, client *http.Client, src string) (body io.ReadCloser, date time.Time, err error) {
	u, err := url.Parse(src)
	if err != nil {
		return nil, time.Time{}, err
	}
	if u.Scheme == "file" {
		f, err := os.Open(u.Path)
		return f, time.Time{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	if date, err = http.ParseTime(resp.Header.Get("Date")); err == nil {
		if age, err := strconv.Atoi(resp.Header.Get("Age")); err == nil && age > 0 {
			date = date.Add(time.Duration(age) * time.Second)
		}
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, date, fmt.Errorf("%s answered %d", u.Host, resp.StatusCode)
	}
	return resp.Body, date, nil
}

// install puts the program at dest, from a plain file or from an archive.
func install(file string, it Item, dest string) error {
	var r io.Reader
	var closer func() error
	switch {
	case it.Member == "":
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		r, closer = f, f.Close
	case strings.HasSuffix(it.URL, ".zip"):
		zr, err := zip.OpenReader(file)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Name, err)
		}
		defer zr.Close()
		for _, zf := range zr.File {
			if zf.Name == it.Member {
				rc, err := zf.Open()
				if err != nil {
					return err
				}
				r, closer = rc, rc.Close
				break
			}
		}
	default: // .tar.gz, .tgz
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Name, err)
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			if path.Clean(h.Name) == path.Clean(it.Member) && h.Typeflag == tar.TypeReg {
				r = tr
				break
			}
		}
	}
	if r == nil {
		return fmt.Errorf("the download of %s has no %s", it.Name, it.Member)
	}
	if closer != nil {
		defer closer()
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxSize))
	if err != nil {
		return err
	}
	return fsx.WriteFile(dest, data, 0o755, 0o755)
}

// removeOthers removes the versions other than keep, all but the newest of
// them: a session started before the update may still run from that one,
// and an agent may start its own program again. It goes with the next.
func removeOthers(parent, keep string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	var others []os.FileInfo
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && e.IsDir() && e.Name() != keep {
			others = append(others, fi)
		}
	}
	slices.SortFunc(others, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for i, fi := range others {
		if i > 0 {
			os.RemoveAll(filepath.Join(parent, fi.Name()))
		}
	}
}
