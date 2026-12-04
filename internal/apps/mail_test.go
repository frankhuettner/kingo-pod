package apps

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMailHooks(t *testing.T) {
	c := Course{Name: "om-2027", Offset: 2028, On: []string{"n8n", "langflow", "mail"}, From: "2.0.0", Dir: t.TempDir(), Source: t.TempDir()}
	var sec Secrets
	sec.App = map[string]map[string]string{"mail": {"container": "cpw", "n8n": "npw", "agent": "apw", "reply": "rpw"}}
	a, _ := Lookup("mail")
	args, env := (&Manager{TZ: "Asia/Seoul"}).runArgs(c, a, sec, true, map[string]string{"mail": "10.89.3.17"})
	for _, want := range []string{"PGUSER=n8n_workshop_mail_container", "PGPASSWORD=cpw", "PGDATABASE=classroom"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %s in %v", want, env)
		}
	}
	line := strings.Join(args, " ")
	if strings.Contains(line, " -p ") || strings.Contains(line, "/opt/case") || !strings.Contains(line, "-v kingo-pod-om-2027-mail:/data") {
		t.Errorf("args without a case: %s", line)
	}
	// the course's case, read-only, once the course has one
	os.MkdirAll(filepath.Join(c.Source, "mail-case"), 0o755)
	args, _ = (&Manager{TZ: "Asia/Seoul"}).runArgs(c, a, sec, true, map[string]string{"mail": "10.89.3.17"})
	if !strings.Contains(strings.Join(args, " "), "-v "+filepath.Join(c.Source, "mail-case")+":/opt/case:ro") {
		t.Errorf("args with a case: %v", args)
	}
	if !slices.ContainsFunc(wantedCredentials(c, sec), func(x n8nCredential) bool {
		return x.Name == "mail" && x.Type == "postgres" && x.Data["user"] == "n8n_workshop_mail_n8n" && x.Data["password"] == "npw"
	}) {
		t.Errorf("n8n's credentials: %+v", wantedCredentials(c, sec))
	}
	if vars := wantedVariables(c, sec); !slices.Contains(vars, langflowVariable{"mail_reply_password", "rpw", "Credential"}) {
		t.Errorf("Langflow's variables: %+v", vars)
	}
	// no login, no port: kp mail is the way
	if _, has := Login("mail", sec); has || c.HostPort(a) != 0 {
		t.Error("a login or a port for Mail")
	}
}

// The agent reads the mail tables in a course's mailbox, not in a person's
// own (plan of step 6, part 6g).
func TestMailRights(t *testing.T) {
	c := Course{Name: "om-2027", On: []string{"mail"}, From: "2.0.0", Dir: t.TempDir()}
	for state, want := range map[string]string{
		`{"address":"me@example.org","own":false,"course_mode":true}`: "GRANT SELECT ON ALL TABLES IN SCHEMA n8n_workshop_mail TO agent",
		`{"address":"me@example.org","own":true}`:                     "REVOKE ALL ON ALL TABLES IN SCHEMA n8n_workshop_mail FROM agent",
		`{}`: "GRANT SELECT ON ALL TABLES IN SCHEMA n8n_workshop_mail TO agent",
	} {
		f := &fake{notReady: -1, execOut: map[string]string{"mailctl status --json": state}}
		m := newManager(t, f)
		if err := m.MailRights(context.Background(), c); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(f.calls, func(call []string) bool { return strings.Contains(strings.Join(call, " "), want) }) {
			t.Errorf("%s: %v", state, f.calls)
		}
	}
}
