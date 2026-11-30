package versions

import (
	"regexp"
	"strings"
	"testing"
)

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestEveryProgramOnEveryPlatform(t *testing.T) {
	for _, name := range Names {
		if Version(name) == "" {
			t.Errorf("%s: no version", name)
		}
		for _, platform := range []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64"} {
			it, err := Item(name, platform)
			if err != nil {
				t.Errorf("%s %s: %v", name, platform, err)
				continue
			}
			if !strings.HasPrefix(it.URL, "https://") || !hex64.MatchString(it.SHA256) {
				t.Errorf("%s %s: %+v", name, platform, it)
			}
			if !strings.Contains(it.URL, it.Version) {
				t.Errorf("%s %s: the address does not name version %s: %s", name, platform, it.Version, it.URL)
			}
			if it.Tree != "" && (it.Main == "" || !strings.HasSuffix(it.URL, ".zip") && !strings.HasSuffix(it.URL, ".tgz")) {
				t.Errorf("%s %s: a folder without its main file, or not an archive: %+v", name, platform, it)
			}
		}
	}
	if _, err := Item("nono", "windows-amd64"); err == nil {
		t.Error("windows accepted")
	}
	if _, err := Item("vim", "linux-amd64"); err == nil {
		t.Error("unknown program accepted")
	}
}
