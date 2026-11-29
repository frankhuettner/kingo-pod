package places

import "testing"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFromDefaults(t *testing.T) {
	p, err := From("/home/min", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Places{
		Home:   "/home/min",
		Bin:    "/home/min/.local/bin",
		Config: "/home/min/.config/kingo",
		Share:  "/home/min/.local/share/kingo",
		State:  "/home/min/.local/state/kingo",
		Cache:  "/home/min/.cache/kingo",
	}
	if p != want {
		t.Fatalf("got %+v\nwant %+v", p, want)
	}
	if got := p.KeysFile(); got != "/home/min/.config/kingo/keys.toml" {
		t.Errorf("KeysFile = %s", got)
	}
	if got := p.Program(); got != "/home/min/.local/bin/kingo" {
		t.Errorf("Program = %s", got)
	}
}

func TestFromXDG(t *testing.T) {
	p, err := From("/home/min", env(map[string]string{
		"XDG_CONFIG_HOME": "/cfg",
		"XDG_DATA_HOME":   "/data/",
		"XDG_STATE_HOME":  "relative/state", // ignored: not absolute
		"XDG_CACHE_HOME":  "",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Config != "/cfg/kingo" || p.Share != "/data/kingo" {
		t.Errorf("XDG not used: %+v", p)
	}
	if p.State != "/home/min/.local/state/kingo" || p.Cache != "/home/min/.cache/kingo" {
		t.Errorf("relative or empty XDG not ignored: %+v", p)
	}
	if p.Bin != "/home/min/.local/bin" {
		t.Errorf("Bin = %s", p.Bin)
	}
}

func TestFromNoHome(t *testing.T) {
	for _, h := range []string{"", "relative/home"} {
		if _, err := From(h, env(nil)); err == nil {
			t.Errorf("From(%q) gave no error", h)
		}
	}
}
