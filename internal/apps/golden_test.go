package apps

import (
	"slices"
	"testing"
)

// TestConfigSumsStay: a container whose sum changes is made anew on every
// laptop at the next start. The sums of a course on set 2.0.0 stay as they
// are, unless a part means to change them (plan of step 6, part 6-0): such
// a part changes them here, and names it in its commit and in the upgrade
// test.
func TestConfigSumsStay(t *testing.T) {
	c := Course{Name: "abp-fmba-2027", Offset: 2028, On: []string{"n8n", "langflow"}, From: "2.0.0", Dir: "/home/student/abp-fmba-2027"}
	m := &Manager{TZ: "Asia/Seoul"}
	var sec Secrets
	sec.Postgres.Kingo, sec.Postgres.N8n, sec.Postgres.Langflow = "kingopw", "n8npw", "langflowpw"
	want := map[bool]map[string]string{
		true:  {"postgres": "4fc8d543c6a7356d", "n8n": "0d38bb8b8ed49eef", "langflow": "96027256d895a0b8", "n8n-runners": "c63352c7cef6f3b8"},
		false: {"postgres": "4fc8d543c6a7356d", "n8n": "99b15c8fc5c8b413", "langflow": "2ab6762bfbcd0c68", "n8n-runners": "c63352c7cef6f3b8"},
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
