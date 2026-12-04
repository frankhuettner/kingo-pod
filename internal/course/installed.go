package course

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// Installed is the newest version of the course name that kingo keeps,
// unpacked, in dir (places.Courses: one folder per version), or nil if
// there is none. A folder being filled has a name with a dot first
// (fsx.ReplaceDir), which is no version.
func Installed(dir, name string) (*Course, error) {
	entries, err := os.ReadDir(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	best := ""
	for _, e := range entries {
		v := e.Name()
		if !e.IsDir() || !version.Valid(v) {
			continue
		}
		if c, err := version.Compare(v, best); best == "" || err == nil && c > 0 {
			best = v
		}
	}
	if best == "" {
		return nil, nil
	}
	at := filepath.Join(dir, name, best)
	data, err := os.ReadFile(filepath.Join(at, SpecFile))
	if err != nil {
		return nil, err
	}
	spec, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("the file %s has an error: %w", filepath.Join(at, SpecFile), err)
	}
	if spec.Version != best {
		return nil, fmt.Errorf("the folder %s holds version %s of the course, which does not match its name", at, spec.Version)
	}
	return &Course{Name: name, Dir: at, Spec: spec}, nil
}
