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
// packages; part 6l Langflow again: scikit-network for ragas.
func TestConfigSumsStay(t *testing.T) {
	c := Course{Name: "abp-fmba-2027", Offset: 2028, On: []string{"n8n", "langflow"}, From: "2.0.0", Dir: "/home/student/abp-fmba-2027"}
	m := &Manager{TZ: "Asia/Seoul"}
	var sec Secrets
	sec.Postgres.Kingo, sec.Postgres.N8n, sec.Postgres.Langflow = "kingopw", "n8npw", "langflowpw"
	want := map[bool]map[string]string{
		true:  {"postgres": "ce273f31d9211548", "n8n": "ec3c8ffb2e03466c", "langflow": "a35ff549d4737636", "n8n-runners": "6e2db4c59662e787"},
		false: {"postgres": "ce273f31d9211548", "n8n": "f60bdf773935ffd2", "langflow": "a8c5dfad1fd5f476", "n8n-runners": "6e2db4c59662e787"},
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
