// Package versions holds the fixed copies kingo starts (versions.toml,
// embedded in the program, so every kingo knows exactly what it fetches).
package versions

import (
	_ "embed"
	"fmt"
	"runtime"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
)

//go:embed versions.toml
var table []byte

type download struct {
	URL    string `toml:"url"`
	SHA256 string `toml:"sha256"`
	Member string `toml:"member"`
	// a whole folder of the archive (fetch.Item)
	Tree string `toml:"tree"`
	Into string `toml:"into"`
	Main string `toml:"main"`
	Data bool   `toml:"data"`
}

type program struct {
	Version     string   `toml:"version"`
	DarwinArm64 download `toml:"darwin-arm64"`
	DarwinAmd64 download `toml:"darwin-amd64"`
	LinuxArm64  download `toml:"linux-arm64"`
	LinuxAmd64  download `toml:"linux-amd64"`
	Any         download `toml:"any"` // the same file for every platform
}

func (p program) on(platform string) (download, bool) {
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
	return download{}, false
}

var programs map[string]program

func init() {
	if err := toml.Unmarshal(table, &programs); err != nil {
		panic("versions.toml: " + err.Error())
	}
}

// Names are the programs kingo gets, in the order it names them: the
// sandbox, the agents, and what look and clickthrough need.
var Names = []string{"nono", "claude", "opencode", "browser", "node", "playwright"}

// Agents are those of Names without which kc and ko do not start; without
// the others only look and clickthrough do not.
var Agents = []string{"nono", "claude", "opencode"}

// Platform is this laptop's platform, as versions.toml names it.
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Item returns the download of a program ("nono", "claude", "opencode")
// for a platform.
func Item(name, platform string) (fetch.Item, error) {
	p, ok := programs[name]
	if !ok {
		return fetch.Item{}, fmt.Errorf("kingo knows no program %q", name)
	}
	d, ok := p.on(platform)
	if !ok {
		return fetch.Item{}, fmt.Errorf("kingo has no %s for %s", name, platform)
	}
	return fetch.Item{Name: name, Version: p.Version, URL: d.URL, SHA256: d.SHA256, Member: d.Member,
		Tree: d.Tree, Into: d.Into, Main: d.Main, Data: d.Data}, nil
}

// Version returns the fixed version of a program.
func Version(name string) string { return programs[name].Version }
