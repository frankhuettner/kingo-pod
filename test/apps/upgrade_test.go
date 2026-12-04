//go:build apps

package apps_test

import (
	"os"
	"testing"
)

// TestUpAfterTheLastRelease: the apps the last release started stay as
// they are when this kingo-pod starts them, unless a part means to change
// them (plan of step 6, part 6-0). A container made anew costs the student
// a wait at the first start after kp update. KP_OLD is the last release's
// kp (CI job apps-upgrade).
func TestUpAfterTheLastRelease(t *testing.T) {
	old := os.Getenv("KP_OLD")
	if old == "" {
		t.Skip("KP_OLD names no kingo-pod of the last release")
	}
	w := newWorld(t)
	dir := w.course("upgrade-2027", `["n8n", "langflow"]`)
	c := "upgrade-2027-preview"
	w.giveKey(dir)
	was := *w
	was.bin = old
	if code, _, e := was.kingo(dir, "up"); code != 0 {
		t.Fatalf("up with the last release: %s", e)
	}
	before := w.ids(c)
	if len(before) != 3 {
		t.Fatalf("containers of the last release: %v", before)
	}
	if code, _, e := w.kingo(dir, "up"); code != 0 {
		t.Fatalf("up: %s", e)
	}
	after := w.ids(c)
	for name, id := range before {
		if after[name] != id {
			t.Errorf("%s was made anew: %s, now %s", name, id, after[name])
		}
	}
	if len(after) != len(before) {
		t.Errorf("containers now: %v", after)
	}
}
