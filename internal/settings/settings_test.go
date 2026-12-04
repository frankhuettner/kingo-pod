package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMissingFileGivesDefaults(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "settings.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, Defaults()) {
		t.Errorf("got %+v", s)
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kingo", "settings.toml")
	in := Settings{TabCompletion: false, Commits: true, NonoList: true, RightClick: []string{"kpo"}}
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("got %+v, want %+v", out, in)
	}
	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), "# kingo-pod's settings.") {
		t.Errorf("no header:\n%s", data)
	}
}

func TestPartialFileKeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	os.WriteFile(path, []byte("nono-list = true\n"), 0o644)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.NonoList = true
	if !reflect.DeepEqual(s, want) {
		t.Errorf("got %+v", s)
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]string{
		"unknown":    "tab-complete = true\n",
		"wrong type": "commits = \"yes\"\n",
		"bad entry":  "right-click = [\"kpc\", \"kol\"]\n",
	}
	for name, body := range cases {
		path := filepath.Join(t.TempDir(), "settings.toml")
		os.WriteFile(path, []byte(body), 0o644)
		s, err := Load(path)
		if err == nil {
			t.Errorf("%s: no error", name)
		}
		if !reflect.DeepEqual(s, Defaults()) {
			t.Errorf("%s: settings not the defaults after an error", name)
		}
	}
}
