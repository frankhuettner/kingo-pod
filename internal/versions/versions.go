// Package versions holds the fixed copies kingo starts (versions.toml,
// embedded in the program, so every kingo knows exactly what it fetches).
package versions

import (
	"cmp"
	_ "embed"
	"fmt"
	"runtime"
	"slices"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
)

//go:embed versions.toml
var table []byte

type program struct {
	Version     string     `toml:"version"`
	Label       string     `toml:"label"` // the name kingo shows
	DarwinArm64 fetch.Item `toml:"darwin-arm64"`
	DarwinAmd64 fetch.Item `toml:"darwin-amd64"`
	LinuxArm64  fetch.Item `toml:"linux-arm64"`
	LinuxAmd64  fetch.Item `toml:"linux-amd64"`
	Any         fetch.Item `toml:"any"` // the same file for every platform
}

func (p program) on(platform string) (fetch.Item, bool) {
	if p.Any.URL != "" {
		return p.Any, true
	}
	switch platform {
	case "darwin-arm64":
		return p.DarwinArm64, p.DarwinArm64.URL != ""
	case "darwin-amd64":
		return p.DarwinAmd64, p.DarwinAmd64.URL != ""
	case "linux-arm64":
		return p.LinuxArm64, p.LinuxArm64.URL != ""
	case "linux-amd64":
		return p.LinuxAmd64, p.LinuxAmd64.URL != ""
	}
	return fetch.Item{}, false
}

var programs map[string]program

func init() {
	if err := toml.Unmarshal(table, &programs); err != nil {
		panic("versions.toml: " + err.Error())
	}
}

// Tools are what look and clickthrough need; without them only those two
// do not work.
var Tools = []string{"browser", "node", "playwright"}

// Names are the programs kingo gets, in the order it names them: the
// sandbox, the agents, and the Tools.
var Names = slices.Concat([]string{"nono", "claude", "opencode"}, Tools)

// Platform is this laptop's platform, as versions.toml names it.
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Item returns the download of a program ("nono", "claude", "opencode")
// for a platform.
func Item(name, platform string) (fetch.Item, error) {
	p, ok := programs[name]
	if !ok {
		return fetch.Item{}, fmt.Errorf("kingo-pod knows no program %q", name)
	}
	it, ok := p.on(platform)
	if !ok {
		return fetch.Item{}, fmt.Errorf("kingo-pod has no %s for %s", name, platform)
	}
	it.Name, it.Version = name, p.Version
	return it, nil
}

// Version returns the fixed version of a program.
func Version(name string) string { return programs[name].Version }

// Label is the name kingo shows for a program ("Claude Code").
func Label(name string) string { return cmp.Or(programs[name].Label, name) }
