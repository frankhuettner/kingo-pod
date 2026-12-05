package apps

import (
	"slices"
	"testing"
)

// TestConfigSumsStay: a container whose sum changes is made anew on every
// laptop at the next start. The sums of a course on set 2.0.0 stay as
// kingo-pod 2.0.0-rc.11 made them, unless a part means to change them
// (plan of step 6, part 6-0). Part 6b changed n8n: its Code node runs in
// the runner's container now; part 6c Langflow: its image has the course's
// packages; part 6l Langflow again: scikit-network for ragas; part 7a every
// container: the apps' names in /etc/hosts, and the addresses by them.
func TestConfigSumsStay(t *testing.T) {
	c := Course{Name: "abp-fmba-2027", Offset: 2028, On: []string{"n8n", "langflow"}, From: "2.0.0", Dir: "/home/student/abp-fmba-2027"}
	m := &Manager{TZ: "Asia/Seoul"}
	var sec Secrets
	sec.Postgres.Kingo, sec.Postgres.N8n, sec.Postgres.Langflow = "kingopw", "n8npw", "langflowpw"
	want := map[bool]map[string]string{
		true:  {"postgres": "5f563c4b3ec6deb2", "n8n": "c8cf55815acd0499", "langflow": "b8741c0f29e8fde0", "n8n-runners": "bb14635ebd82fd28"},
		false: {"postgres": "5f563c4b3ec6deb2", "n8n": "4d467f9ecc5f7121", "langflow": "6905a1f200304103", "n8n-runners": "bb14635ebd82fd28"},
	}
	for _, keepID := range []bool{true, false} {
		for _, a := range c.Apps() {
			img, err := c.Image(a.Name)
			if err != nil {
				t.Fatal(err)
			}
			args, env := m.runArgs(c, a, sec, keepID, testIPs)
			if got := configSum(slices.Concat(args, []string{img.Ref()}, env)); got != want[keepID][a.Name] {
				t.Errorf("%s (keep-id %v): sum %s, want %s", a.Name, keepID, got, want[keepID][a.Name])
			}
		}
	}
}
