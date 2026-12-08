// Package update finds the newest kingo and puts it in place of the old
// one, in one step.
//
// The newest kingo is the one the curl line installs: install.sh names its
// version and the SHA-256 of each program (scripts/stamp-install.sh). So
// kingo update and a fresh install always agree, and a release reaches the
// students when its install.sh reaches main (scripts/release.sh). Should
// the line move to another address one day, the install.sh at the old one
// names a kingo that knows the new one. So it was on 8 Dec 2026: kingo up
// to 2.0.0-rc.17 reads install.sh on the branch feature/kingo-2.0 of
// frankhuettner/kingo-pod, which names 2.0.0-rc.18, the first that reads
// it here; that branch stays.
//
// install.sh names two: the newest release, and a pre-release newer than
// it for those who test (next=; Frank, 3 Dec 2026: "Die Version
// entscheidet"). A kingo that is a release gets releases only; a
// pre-release gets the newer of both (Script.For). kingo 2.0.0-rc.1 to
// rc.6 read only the first: their lines start with version= and sha256_.
package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/skkgsb/kingo-pod/v2/internal/fetch"
	"github.com/skkgsb/kingo-pod/v2/internal/version"
)

// Source is the install.sh of the curl line.
const Source = "https://raw.githubusercontent.com/skkgsb/kingo-pod/main/install.sh"

// Releases is where the programs of each release are (as in install.sh).
const Releases = "https://github.com/skkgsb/kingo-pod/releases/download"

// Release is a kingo install.sh names.
type Release struct {
	Version string
	SHA256  map[string]string // by platform: "darwin-arm64" → hex
}

// Script is what install.sh names: the newest release, and a pre-release
// newer than it; Next.Version is "" when there is none.
type Script struct {
	Release, Next Release
}

// For is the kingo that own, the version of this kingo, gets: the release,
// or for a pre-release (or with next: kingo update --next) the newer of
// the release and the pre-release.
func (s Script) For(own string, next bool) Release {
	if (next || version.Pre(own)) && s.Next.Version != "" {
		if c, _ := version.Compare(s.Next.Version, s.Release.Version); c > 0 { // Parse let only versions through
			return s.Next
		}
	}
	return s.Release
}

var (
	versionLine = regexp.MustCompile(`(?m)^version="([^"\n]*)"$`)
	sumLine     = regexp.MustCompile(`(?m)^sha256_(darwin|linux)_(arm64|amd64)="([0-9a-f]{64})"$`)
	nextLine    = regexp.MustCompile(`(?m)^next="([^"\n]*)"$`)
	nextSumLine = regexp.MustCompile(`(?m)^next_sha256_(darwin|linux)_(arm64|amd64)="([0-9a-f]{64})"$`)
)

// Parse reads the versions and the sums from install.sh.
func Parse(script []byte) (Script, error) {
	m := versionLine.FindSubmatch(script)
	if m == nil {
		return Script{}, errors.New("install.sh names no version")
	}
	s := Script{Release: Release{Version: string(m[1]), SHA256: sums(sumLine, script)}}
	if s.Release.Version == "" {
		return Script{}, errors.New("install.sh names no release yet")
	}
	if !version.Valid(s.Release.Version) {
		return Script{}, fmt.Errorf("install.sh names %q, which is no version", s.Release.Version)
	}
	if m := nextLine.FindSubmatch(script); m != nil && len(m[1]) > 0 {
		if !version.Valid(string(m[1])) {
			return Script{}, fmt.Errorf("install.sh names %q as the next, which is no version", m[1])
		}
		s.Next = Release{Version: string(m[1]), SHA256: sums(nextSumLine, script)}
	}
	return s, nil
}

// sums are the SHA-256 that the lines re finds in script, by platform.
func sums(re *regexp.Regexp, script []byte) map[string]string {
	out := map[string]string{}
	for _, s := range re.FindAllSubmatch(script, -1) {
		out[string(s[1])+"-"+string(s[2])] = string(s[3])
	}
	return out
}

// Newest reads install.sh from src (Source, or a file:// or local address
// in tests). serverTime is the server's clock when it answered (see
// fetch.Open), also with an error: kingo doctor compares it with the
// laptop's.
func Newest(ctx context.Context, client *http.Client, src string) (s Script, serverTime time.Time, err error) {
	data, date, err := fetch.ReadSmall(ctx, client, src)
	if err != nil {
		return Script{}, date, err
	}
	s, err = Parse(data)
	return s, date, err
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
		return errors.New("kingo-pod knows no SHA-256 for this laptop's program")
	}
	// next to dest, so that the rename is one step on the same disk
	file, err := fetch.Download(ctx, client, fetch.Item{Name: "kingo-pod", Version: v, URL: src, SHA256: sum}, filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer os.Remove(file) // gone after the rename
	if err := os.Chmod(file, 0o755); err != nil {
		return err
	}
	return os.Rename(file, dest)
}
