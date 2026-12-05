// Package settings reads and writes ~/.config/kingo/settings.toml: what
// `kingo setup` changes. The file never holds keys.
package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// RightClickEntries are the right-click entries step 2 can offer, in menu
// order. The two OpenCode entries with login come with `kpol`, after
// v2.0.0 (Skizze, "kpol: P1 scheitert schon im Quellcode").
var RightClickEntries = []string{"kpc", "kpcy", "kpcl", "kpcyl", "kpo", "kpoy"}

// Settings are the choices `kingo setup` changes (Skizze, Runden 29–34).
type Settings struct {
	TabCompletion bool     `toml:"tab-completion" comment:"Tab completes kingo-pod's commands in the terminal."`
	Commits       bool     `toml:"commits" comment:"kingo-pod commits your files before and after each session."`
	NonoList      bool     `toml:"nono-list" comment:"After a session, the sandbox lists what it blocked."`
	RightClick    []string `toml:"right-click" comment:"Entries in the right-click menu of a folder (Mac)."`
}

// Defaults are the settings on a fresh install (decided 30 Nov 2026).
func Defaults() Settings {
	return Settings{
		TabCompletion: true,
		Commits:       true,
		NonoList:      false,
		RightClick:    []string{"kpc", "kpcyl", "kpoy"},
	}
}

// Load reads the settings. A missing file gives the defaults. A setting
// kingo does not know is an error, so that a typo does not silently do
// nothing.
func Load(path string) (Settings, error) {
	s := Defaults()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return Defaults(), err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		var missing *toml.StrictMissingError
		var bad *toml.DecodeError
		switch {
		case errors.As(err, &missing):
			return Defaults(), fmt.Errorf("kingo-pod does not know this setting in %s:\n%s", path, missing.String())
		case errors.As(err, &bad):
			row, _ := bad.Position()
			return Defaults(), fmt.Errorf("there is a mistake in line %d of %s: %s", row, path, bad.Error())
		default:
			return Defaults(), fmt.Errorf("%s: %w", path, err)
		}
	}
	for _, e := range s.RightClick {
		if !slices.Contains(RightClickEntries, e) {
			return Defaults(), fmt.Errorf("%s names the right-click entry %q, which kingo-pod does not have. It has these entries: %s", path, e, strings.Join(RightClickEntries, " "))
		}
	}
	return s, nil
}

const header = "# kingo-pod's settings. Change them with: kp setup\n\n"

// Save writes the settings in one step.
func Save(path string, s Settings) error {
	body, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte(header), body...), 0o644, 0o700)
}
