package version

import "testing"

func TestCompare(t *testing.T) {
	// in order, oldest first (semver.org, item 11, and kingo's own)
	order := []string{"1.4.32", "2.0.0-alpha", "2.0.0-alpha.1", "2.0.0-alpha.beta", "2.0.0-beta", "2.0.0-beta.2",
		"2.0.0-beta.11", "2.0.0-rc.1", "2.0.0-rc.1.1", "2.0.0-rc.2", "2.0.0-rc.10", "2.0.0", "2.0.1", "2.1.0", "10.0.0"}
	for i, a := range order {
		for j, b := range order {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got, err := Compare(a, b); err != nil || got != want {
				t.Errorf("Compare(%s, %s) = %d, %v; want %d", a, b, got, err, want)
			}
		}
	}
	if c, err := Compare("2.0.0+abc", "2.0.0"); err != nil || c != 0 {
		t.Errorf("build metadata: %d %v", c, err)
	}
	if c, err := Compare("2.0.0-rc.1+build.5", "2.0.0-rc.1"); err != nil || c != 0 {
		t.Errorf("build metadata on a pre-release: %d %v", c, err)
	}
	for _, bad := range []string{"dev", "", "2.0", "2.0.0.0", "v2.0.0", "02.0.0", "2.0.0-", "2.0.0-rc..1", "2.0.0-rc_1", "2.x.0",
		"2.0.0+", "2.0.0+$(evil)", "2.0.0+;rm", "2.0.0+a..b", "2.0.0+a/../b", "2.0.0-rc.01"} {
		if Valid(bad) {
			t.Errorf("%q counts as a version", bad)
		}
		if _, err := Compare(bad, "2.0.0"); err == nil {
			t.Errorf("Compare(%q) gave no error", bad)
		}
	}
}
