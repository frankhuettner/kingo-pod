// Package fsx writes files and folders so that a reader never sees half of
// one.
//
// kingo 1.4 learned this the hard way: nono read a half-written profile in
// 19 of 400 tries, until the profiles were written to a temporary file and
// renamed (kingo 1.4.32, cmd_claude).
package fsx

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// WriteFile writes data to a temporary file next to path, syncs it and
// renames it over path. The folder is created with dirPerm if missing; an
// existing folder keeps its permissions.
func WriteFile(path string, data []byte, perm, dirPerm os.FileMode) error {
	return Write(path, bytes.NewReader(data), perm, dirPerm)
}

// Write is WriteFile for what r gives, without holding it all in memory (a
// program of 100 MB).
func Write(path string, r io.Reader, perm, dirPerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("cannot replace %s: %w", path, err)
	}
	ok = true
	return nil
}

// ReplaceDir fills a new folder next to dir and then renames it over dir,
// so that dir is either the old folder or the whole new one. Until then the
// new folder's name starts with a dot (Prune leaves it alone). One writer
// of dir at a time: a caller that may run twice at once locks (fetch.Get).
func ReplaceDir(dir string, fill func(tmp string) error) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(dir)+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := fill(tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil { // a half one from before
		return err
	}
	return os.Rename(tmp, dir)
}

// halfAfter is when a folder that ReplaceDir left behind counts as given up
// (kingo was stopped while it unpacked).
const halfAfter = time.Hour

// Prune removes the folders in parent other than keep, all but the newest of
// them: a session started before an update may still run from that one. A
// folder that is being filled (its name starts with a dot) stays, unless it
// was left behind more than an hour ago.
func Prune(parent, keep string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	var others []os.FileInfo
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || !e.IsDir() || e.Name() == keep {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") {
			if time.Since(fi.ModTime()) > halfAfter {
				os.RemoveAll(filepath.Join(parent, e.Name()))
			}
			continue
		}
		others = append(others, fi)
	}
	slices.SortFunc(others, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for i, fi := range others {
		if i > 0 {
			os.RemoveAll(filepath.Join(parent, fi.Name()))
		}
	}
}
