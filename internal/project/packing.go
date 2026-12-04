package project

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// "Pack into one file" and "Load a packed file" (plan of step 4, part 4h):
// which files of a project go into a packed file, and how they come into a
// project.

// packOut is what never comes from a packed file: what kingo's own lines
// keep out of git (AGENTS.md, from-kingo/, the AI's memory and sessions,
// .claude/, .env …), and what the course brings (plan: "Nicht hinein:
// course-material/, from-kingo/, ai-memory/, ai-sessions/ und .git/").
// Pack takes only what git holds, so it leaves them out by itself; a
// packed file may come from anywhere.
var packOut = gitignore.NewMatcher(func() (ps []gitignore.Pattern) {
	for _, p := range append(slices.Clone(ignored), "/course-material/") {
		ps = append(ps, gitignore.ParsePattern(p, nil))
	}
	return ps
}())

// Packable reports whether the file name of a packed file may come into a
// project.
func Packable(name string) bool {
	// a pattern of a folder matches what is in it too
	return ValidName(name) && !packOut.Match(strings.Split(name, "/"), false)
}

// Incoming is a file of a packed file, as Take puts it into a project.
type Incoming struct {
	Name string
	Exec bool
	Read func() ([]byte, error)
}

// Taken is what Take did.
type Taken struct {
	Wrote []string // new or changed
	Saved []string // the project's own, moved to kingo-saved/<date-time>/
	Dir   string   // that folder
	Notes []string
}

// Take puts files into the project in dir, as "Load a packed file" does: a
// file that is the same stays; one that differs goes to
// kingo-saved/<date-time>/ first, as when a course brings a new version of
// a file. The project's files that the packed file lacks stay, and kingo's
// own files never come from one (Packable).
func Take(dir string, files []Incoming, now time.Time) (Taken, error) {
	out := Taken{Dir: savedDir(now)}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return out, err
	}
	defer root.Close()
	for _, f := range files {
		if !Packable(f.Name) {
			continue
		}
		data, err := f.Read()
		if err != nil {
			return out, fmt.Errorf("kingo-pod cannot read %s in the packed file: %w", f.Name, err)
		}
		perm := fs.FileMode(0o644)
		if f.Exec {
			perm = 0o755
		}
		// a link the agent put on the way is no way out (as in Back)
		notes, err := realDir(root, path.Dir(f.Name))
		out.Notes = append(out.Notes, notes...)
		if err != nil {
			return out, fmt.Errorf("kingo-pod could not make the folder of %s: %w", f.Name, err)
		}
		fi, err := root.Lstat(f.Name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return out, err
		case fi.IsDir():
			return out, fmt.Errorf("%s is a folder in the project, but a file in the packed file", f.Name)
		default: // a file, or a link the agent put there
			if sum, _, err := fsx.HashIn(root, f.Name); err == nil && fi.Mode().IsRegular() && sum == sha(data) && fi.Mode().Perm()&0o111 == perm&0o111 {
				continue
			}
			notes, err := moveToSaved(root, out.Dir, f.Name)
			out.Notes = append(out.Notes, notes...)
			if err != nil {
				return out, fmt.Errorf("kingo-pod could not move your version of %s aside: %w", f.Name, err)
			}
			out.Saved = append(out.Saved, f.Name)
		}
		if err := fsx.WriteIn(root, f.Name, bytes.NewReader(data), perm, 0o755); err != nil {
			return out, fmt.Errorf("kingo-pod could not write %s: %w", f.Name, err)
		}
		out.Wrote = append(out.Wrote, f.Name)
	}
	return out, nil
}
