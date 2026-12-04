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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// MaxSize is the largest download kingo accepts.
const MaxSize = 512 << 20

// MaxTree is the most a whole folder may hold once it is unpacked (the
// browser: 216 MB).
const MaxTree = 1 << 30

// Item is one program for one platform (one entry of versions.toml).
type Item struct {
	Name    string `toml:"-"` // "nono", "claude", "opencode", "browser", "node", "playwright"
	Version string `toml:"-"`
	URL     string `toml:"url"`
	SHA256  string `toml:"sha256"` // of the downloaded file, in hex
	Member  string `toml:"member"` // the program's path inside an archive; "" for a plain program
	// Or a whole folder of the archive (the browser with its libraries, an
	// npm package): Tree is that folder, Into where it goes in Dir, Main
	// the file in Dir that shows it is there; Data: Main is no program
	// (an npm package's package.json).
	Tree string `toml:"tree"`
	Into string `toml:"into"`
	Main string `toml:"main"`
	Data bool   `toml:"data"`
}

// Dir is where a version lives: <share>/<name>/<version>/.
func (it Item) Dir(share string) string { return filepath.Join(share, it.Name, it.Version) }

// Program is the path of the program once it is there.
func (it Item) Program(share string) string {
	if it.Tree != "" {
		return filepath.Join(it.Dir(share), filepath.FromSlash(it.Main))
	}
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
	return err == nil && fi.Mode().IsRegular() && (it.Data || fi.Mode().Perm()&0o100 != 0)
}

// Get makes sure the item is in share and returns the program's path.
// Old versions of the same program are removed afterwards.
func Get(ctx context.Context, client *http.Client, it Item, share, cache string) (string, error) {
	if it.Have(share) {
		return it.Program(share), nil
	}
	if it.URL == "" || len(it.SHA256) != 64 {
		return "", fmt.Errorf("kingo-pod has no download of %s %s for this laptop", it.Name, it.Version)
	}
	unlock, err := lock(filepath.Join(share, it.Name))
	if err != nil {
		return "", err
	}
	defer unlock()
	if it.Have(share) { // another kingo got it meanwhile
		return it.Program(share), nil
	}
	file, err := Download(ctx, client, it, cache)
	if err != nil {
		return "", err
	}
	defer os.Remove(file)
	dir := it.Dir(share)
	if it.Tree != "" {
		err = unpackTree(file, it, dir)
	} else if err = os.MkdirAll(dir, 0o755); err == nil {
		err = install(file, it, it.Program(share))
	}
	if err != nil {
		return "", err
	}
	if err := fsx.WriteFile(filepath.Join(dir, ".sha256"), []byte(strings.ToLower(it.SHA256)+"\n"), 0o644, 0o755); err != nil {
		return "", err
	}
	// the version before stays: a session started before the update may
	// still run from it, and an agent may start its own program again
	fsx.Prune(filepath.Dir(dir), it.Version)
	return it.Program(share), nil
}

// lock makes a second kingo wait while one gets the same program (two kc
// started at once): both would unpack into the same folder.
func lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return fsx.Lock(filepath.Join(dir, ".lock"))
}

// stall is how long a download may bring nothing before kingo gives up on
// it (a Wi-Fi that hangs), instead of waiting the whole time it allows.
var stall = time.Minute

var errStalled = errors.New("the server sent nothing for a minute")

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// Download gets it.URL into a new file in dir and checks its SHA-256; a
// file that does not match is thrown away. A file:// address reads a file
// on this laptop (the CI's own build of kingo).
func Download(ctx context.Context, client *http.Client, it Item, dir string) (string, error) {
	path, sum, err := save(ctx, client, it.URL, it.Name, dir)
	if err != nil {
		return "", err
	}
	if sum != strings.ToLower(it.SHA256) {
		os.Remove(path)
		return "", fmt.Errorf("the download of %s %s is not the file that kingo-pod knows, so kingo-pod threw it away. Its SHA-256 was %s", it.Name, it.Version, sum)
	}
	return path, nil
}

// Save gets src into a new file in dir, as Download does, for a file that
// carries its own check: a course file is signed (internal/course).
func Save(ctx context.Context, client *http.Client, src, name, dir string) (string, error) {
	path, _, err := save(ctx, client, src, name, dir)
	return path, err
}

// SaveFrom is Save for the body of a request kingo made itself (it read
// the first bytes already): stop ends that request when nothing comes for
// a minute.
func SaveFrom(body io.Reader, stop func(), name, dir string) (string, error) {
	var stopped atomic.Bool
	quiet := time.AfterFunc(stall, func() { stopped.Store(true); stop() })
	defer quiet.Stop()
	path, _, err := saveBody(body, quiet, name, dir, func(err error) error {
		if stopped.Load() {
			return errStalled
		}
		return err
	})
	return path, err
}

// save gets src into a new file in dir, at most MaxSize, and gives up when
// nothing comes for a minute. It returns the file and its SHA-256.
func save(ctx context.Context, client *http.Client, src, name, dir string) (path, sum string, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	quiet := time.AfterFunc(stall, func() { cancel(errStalled) })
	defer quiet.Stop()
	stalled := func(err error) error {
		if context.Cause(ctx) == errStalled {
			return errStalled
		}
		return err
	}
	body, _, err := Open(ctx, client, src)
	if err != nil {
		return "", "", fmt.Errorf("kingo-pod cannot download %s: %w", name, stalled(err))
	}
	defer body.Close()
	return saveBody(body, quiet, name, dir, stalled)
}

// saveBody writes body into a new file in dir, at most MaxSize; each read
// resets quiet. stalled says why a read failed.
func saveBody(body io.Reader, quiet *time.Timer, name, dir string, stalled func(error) error) (path, sum string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(dir, strings.ReplaceAll(name, " ", "-")+"-*.download") // "kingo-pod"
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	watched := readFunc(func(p []byte) (int, error) {
		quiet.Reset(stall)
		return body.Read(p)
	})
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(watched, MaxSize+1))
	if err != nil {
		err = fmt.Errorf("the download of %s stopped: %w", name, stalled(err))
	}
	if err == nil {
		err = f.Sync()
	}
	f.Close()
	if err == nil && n > MaxSize {
		err = fmt.Errorf("the download of %s is larger than %d MB", name, MaxSize>>20)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

// ReadSmall reads a small file, up to 1 MB, as Open does: install.sh.
func ReadSmall(ctx context.Context, client *http.Client, src string) (data []byte, date time.Time, err error) {
	body, date, err := Open(ctx, client, src)
	if err != nil {
		return nil, date, err
	}
	defer body.Close()
	data, err = io.ReadAll(io.LimitReader(body, 1<<20))
	return data, date, err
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
		return nil, date, fmt.Errorf("%s answered with the error %d", u.Host, resp.StatusCode)
	}
	return resp.Body, date, nil
}

// errFound stops walk once install has its member.
var errFound = errors.New("found")

// atMost stops a copy that goes beyond MaxSize, instead of cutting the
// program short.
func atMost(r io.Reader, it Item) io.Reader {
	var n int64
	return readFunc(func(p []byte) (int, error) {
		k, err := r.Read(p)
		if n += int64(k); n > MaxSize {
			return k, fmt.Errorf("%s is larger than %d MB", it.Name, MaxSize>>20)
		}
		return k, err
	})
}

// install puts the program at dest, from a plain file or from an archive.
func install(file string, it Item, dest string) error {
	if it.Member == "" {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		return fsx.Write(dest, atMost(f, it), 0o755, 0o755)
	}
	err := walk(file, it, func(name string, mode fs.FileMode, _ string, r io.Reader) error {
		if !mode.IsRegular() || name != path.Clean(it.Member) {
			return nil
		}
		if err := fsx.Write(dest, atMost(r, it), 0o755, 0o755); err != nil {
			return err
		}
		return errFound
	})
	switch {
	case errors.Is(err, errFound):
		return nil
	case err != nil:
		return err
	}
	return fmt.Errorf("the download of %s has no %s", it.Name, it.Member)
}

// walk calls fn for each entry of the archive (zip, or tar.gz and tgz) with
// its cleaned name, its kind and, for a link, where it leads; a regular
// file's content is r. An error of fn stops it, and so does a name that
// leads out of the archive's folder (/etc/x, ../x).
func walk(file string, it Item, fn func(name string, mode fs.FileMode, link string, r io.Reader) error) error {
	each := fn
	fn = func(name string, mode fs.FileMode, link string, r io.Reader) error {
		clean := path.Clean(strings.TrimPrefix(name, "./"))
		if !fs.ValidPath(clean) {
			return fmt.Errorf("the download of %s holds %q, which is a name that leads out of its folder", it.Name, name)
		}
		return each(clean, mode, link, r)
	}
	if strings.HasSuffix(it.URL, ".zip") {
		zr, err := zip.OpenReader(file)
		if err != nil {
			return fmt.Errorf("kingo-pod cannot unpack %s: %w", it.Name, err)
		}
		defer zr.Close()
		for _, zf := range zr.File {
			rc, err := zf.Open()
			if err != nil {
				return err
			}
			link := ""
			if zf.Mode()&fs.ModeSymlink != 0 {
				data, _ := io.ReadAll(io.LimitReader(rc, 4096))
				link = string(data)
			}
			err = fn(zf.Name, zf.Mode(), link, rc)
			rc.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("kingo-pod cannot unpack %s: %w", it.Name, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("kingo-pod cannot unpack %s: %w", it.Name, err)
		}
		mode := h.FileInfo().Mode()
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeDir:
		case tar.TypeSymlink:
			mode = fs.ModeSymlink
		default: // hard links, devices: nothing kingo keeps
			mode = fs.ModeIrregular
		}
		if err := fn(h.Name, mode, h.Linkname, tr); err != nil {
			return err
		}
	}
}

// unpackTree puts the folder it.Tree of the archive into dir/it.Into, in one
// step (fsx.ReplaceDir). Only regular files, folders and links that go down
// into the folder; each is written through os.Root, so nothing lands
// outside it, not even through a link an earlier entry made.
func unpackTree(file string, it Item, dir string) error {
	return fsx.ReplaceDir(dir, func(tmp string) error {
		top := filepath.Join(tmp, filepath.FromSlash(it.Into))
		if err := os.MkdirAll(top, 0o755); err != nil {
			return err
		}
		root, err := os.OpenRoot(top)
		if err != nil {
			return err
		}
		defer root.Close()
		var total int64
		err = walk(file, it, func(name string, mode fs.FileMode, link string, r io.Reader) error {
			rel, ok := strings.CutPrefix(name, it.Tree+"/")
			if !ok {
				return nil // outside the folder kingo keeps
			}
			local := filepath.FromSlash(rel)
			switch {
			case mode.IsDir():
				return root.MkdirAll(local, 0o755)
			case mode&fs.ModeSymlink != 0:
				// a link with .. could, with other links, lead out
				if path.IsAbs(link) || slices.Contains(strings.Split(link, "/"), "..") {
					return fmt.Errorf("the download of %s holds a link that goes up or out of its folder (%s → %s)", it.Name, name, link)
				}
				if err := root.MkdirAll(filepath.Dir(local), 0o755); err != nil {
					return err
				}
				return root.Symlink(link, local)
			case !mode.IsRegular():
				return nil
			}
			if err := root.MkdirAll(filepath.Dir(local), 0o755); err != nil {
				return err
			}
			perm := fs.FileMode(0o644)
			if mode&0o111 != 0 {
				perm = 0o755
			}
			f, err := root.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, io.LimitReader(r, MaxTree-total+1))
			total += n
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err == nil && total > MaxTree {
				err = fmt.Errorf("the download of %s is larger than %d MB unpacked", it.Name, MaxTree>>20)
			}
			return err
		})
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(it.Main))); err != nil {
			return fmt.Errorf("the download of %s has no %s", it.Name, it.Main)
		}
		return nil
	})
}
