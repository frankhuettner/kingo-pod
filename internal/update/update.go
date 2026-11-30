// Package update finds the newest kingo and puts it in place of the old
// one, in one step.
//
// The newest kingo is the one the curl line installs: install.sh names its
// version and the SHA-256 of each program (scripts/stamp-install.sh). So
// kingo update and a fresh install always agree, and a release reaches the
// students when its install.sh reaches the branch (scripts/release.sh).
// Should the line move to another address one day, the install.sh at the
// old one names a kingo that knows the new one.
package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// Source is the install.sh of the curl line.
const Source = "https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh"

// Releases is where the programs of each release are (as in install.sh).
const Releases = "https://github.com/frankhuettner/kingo-pod/releases/download"

// Release is what install.sh names.
type Release struct {
	Version string
	SHA256  map[string]string // by platform: "darwin-arm64" → hex
}

var (
	versionLine = regexp.MustCompile(`(?m)^version="([^"\n]*)"$`)
	sumLine     = regexp.MustCompile(`(?m)^sha256_(darwin|linux)_(arm64|amd64)="([0-9a-f]{64})"$`)
)

// Parse reads the version and the sums from install.sh.
func Parse(script []byte) (Release, error) {
	m := versionLine.FindSubmatch(script)
	if m == nil {
		return Release{}, errors.New("install.sh names no version")
	}
	r := Release{Version: string(m[1]), SHA256: map[string]string{}}
	if r.Version == "" {
		return Release{}, errors.New("install.sh names no release yet")
	}
	if !version.Valid(r.Version) {
		return Release{}, fmt.Errorf("install.sh names %q, which is no version", r.Version)
	}
	for _, s := range sumLine.FindAllSubmatch(script, -1) {
		r.SHA256[string(s[1])+"-"+string(s[2])] = string(s[3])
	}
	return r, nil
}

// Newest reads install.sh from src (Source, or a file:// or local address
// in tests). serverTime is the server's clock (its Date header), zero if
// it gave none: kingo doctor compares it with the laptop's.
func Newest(ctx context.Context, client *http.Client, src string) (r Release, serverTime time.Time, err error) {
	body, date, err := open(ctx, client, src)
	if err != nil {
		return Release{}, time.Time{}, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return Release{}, date, err
	}
	r, err = Parse(data)
	return r, date, err
}

// From is the folder of a release's programs: on GitHub, or from (a
// file:// or local address in tests), as KINGO_INSTALL_FROM in install.sh.
func From(from, v string) string {
	if from != "" {
		return strings.TrimSuffix(from, "/")
	}
	return Releases + "/v" + v
}

// Replace downloads kingo v from src, checks its SHA-256, and puts it at
// dest in one step: a program that does not match never replaces kingo.
func Replace(ctx context.Context, client *http.Client, src, v, sum, dest string) error {
	if len(sum) != 64 {
		return errors.New("kingo knows no SHA-256 for this laptop's program")
	}
	// next to dest, so that the rename is one step on the same disk
	file, err := fetch.Download(ctx, client, fetch.Item{Name: "kingo", Version: v, URL: src, SHA256: sum}, filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer os.Remove(file) // gone after the rename
	if err := os.Chmod(file, 0o755); err != nil {
		return err
	}
	return os.Rename(file, dest)
}

// open reads an http(s) address, or a file:// one (the CI's own build).
func open(ctx context.Context, client *http.Client, src string) (io.ReadCloser, time.Time, error) {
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
	date, _ := http.ParseTime(resp.Header.Get("Date"))
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, date, fmt.Errorf("%s answered %d", u.Host, resp.StatusCode)
	}
	return resp.Body, date, nil
}
