//go:build apps

package apps_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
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
	if len(before) < 3 { // PostgreSQL, n8n and Langflow at least
		t.Fatalf("containers of the last release: %v", before)
	}
	credsBefore := upgradeCredentials(t, w, dir, c)
	if code, _, e := w.kingo(dir, "up"); code != 0 {
		t.Fatalf("up: %s", e)
	}
	after := w.ids(c)
	// n8n's credentials keep their IDs, under their names of now: rc.12
	// named them short, and kp up renames them in place (part 6p)
	credsAfter := upgradeCredentials(t, w, dir, c)
	for _, name := range []string{"PostgreSQL (classroom) postgres", "OpenRouter (your key) openRouterApi"} {
		if credsAfter[name] == "" {
			t.Errorf("no credential %s: %v", name, credsAfter)
		}
	}
	if len(credsAfter) != len(credsBefore) {
		t.Errorf("credentials now: %v, with the last release %v", credsAfter, credsBefore)
	}
	for _, id := range credsBefore {
		if !slices.Contains(slices.Collect(maps.Values(credsAfter)), id) {
			t.Errorf("credential %s is gone: %v, with the last release %v", id, credsAfter, credsBefore)
		}
	}
	// made anew or added on purpose since the last release (rc.12): none.
	// A part that means to change a container names it here until the
	// next release (rc.11 to rc.12: n8n with its runner, parts 6b and 6l;
	// Langflow from kingo-pod's image, parts 6c and 6l).
	anew := map[string]bool{}
	var added []string
	for name, id := range before {
		if after[name] != id && !anew[name] {
			t.Errorf("%s was made anew: %s, now %s", name, id, after[name])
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

// upgradeCredentials are the credentials in n8n of the course c, whose
// folder is dir: "name type" and their IDs.
func upgradeCredentials(t *testing.T, w *world, dir, c string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "kingo-pod-course.toml"))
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
	code, out := call(http.DefaultClient, "GET", fmt.Sprintf("http://127.0.0.1:%d/api/v1/credentials", 5678+offset), "", "X-N8N-API-KEY", sec.N8n.KingoKey)
	if code != 200 {
		t.Fatalf("credentials: %d %.300s", code, out)
	}
	var list struct {
		Data []struct{ ID, Name, Type string } `json:"data"`
	}
	json.Unmarshal([]byte(out), &list)
	ids := map[string]string{}
	for _, cr := range list.Data {
		ids[cr.Name+" "+cr.Type] = cr.ID
	}
	return ids
}
