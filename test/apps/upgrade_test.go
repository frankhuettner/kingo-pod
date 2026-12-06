//go:build apps

package apps_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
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
	dir := w.course("upgrade-2027", "n8n", "langflow")
	c := "upgrade-2027-preview"
	w.giveKey(dir)
	was := *w
	was.bin = old
	t.Cleanup(func() { w.down(t, dir) }) // with this kingo-pod, which also checks that every app stopped in time
	if code, _, e := was.kingo(dir, "up"); code != 0 {
		t.Fatalf("up with the last release: %s", e)
	}
	before := w.ids(c)
	if len(before) < 3 { // PostgreSQL, n8n and Langflow at least
		t.Fatalf("containers of the last release: %v", before)
	}
	credsBefore := upgradeCredentials(t, w, "upgrade-2027", c)
	if code, _, e := w.kingo(dir, "up"); code != 0 {
		t.Fatalf("up: %s", e)
	}
	after := w.ids(c)
	// n8n's credentials keep their IDs, under their names of now. The
	// rename of rc.12's short names in place (part 6p) no longer meets a
	// last release that has them: TestSetUpRenamesTheCredentialsOfBefore
	// in internal/apps checks it.
	credsAfter := upgradeCredentials(t, w, "upgrade-2027", c)
	for _, name := range []string{"PostgreSQL (classroom) postgres", "OpenRouter (your key) openRouterApi", "Langflow (run flows) httpHeaderAuth"} {
		if credsAfter[name] == "" {
			t.Errorf("no credential %s: %v", name, credsAfter)
		}
	}
	// added on purpose: the way to Langflow (part 7a), until the next release
	delete(credsAfter, "Langflow (run flows) httpHeaderAuth")
	if !slices.Equal(slices.Sorted(maps.Values(credsAfter)), slices.Sorted(maps.Values(credsBefore))) {
		t.Errorf("credentials now: %v, with the last release %v", credsAfter, credsBefore)
	}
	// made anew or added on purpose since the last release: every
	// container, for the apps' names in its /etc/hosts and the addresses
	// by them (part 7a), Langflow and n8n's runners also for their images
	// built again (part 7f), and every one for its --stop-timeout
	// (part 7g). A part that means to change a container
	// names it in anew or added, until the next release.
	anew := map[string]bool{}
	for name := range before {
		anew[name] = true
	}
	var added []string
	for name, then := range before {
		if idOf(after[name]) != idOf(then) && !anew[name] {
			t.Errorf("%s was made anew: %s, now %s", name, then, after[name])
		}
	}
	for name, now := range after {
		if !strings.HasSuffix(now, " running") {
			t.Errorf("%s does not run after up: %s", name, now)
		}
	}
	for _, name := range added {
		if after[name] == "" {
			t.Errorf("no %s: %v", name, after)
		}
	}
	if len(after) != len(before)+len(added) {
		t.Errorf("containers now: %v", after)
	}
}

// upgradeCredentials are the credentials in n8n of the course name, in
// its preview c: "name type" and their IDs.
func upgradeCredentials(t *testing.T, w *world, name, c string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(w.home, "courses", name, course.SpecFile))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^port-offset = (\d+)`).FindSubmatch(data)
	if m == nil {
		t.Fatalf("no port-offset in the course:\n%s", data)
	}
	offset, _ := strconv.Atoi(string(m[1]))
	sec, err := apps.LoadSecrets(w.places.AppsSecrets(c))
	if err != nil {
		t.Fatal(err)
	}
	return credentialsAt(t, fmt.Sprintf("http://127.0.0.1:%d", 5678+offset), sec)
}
