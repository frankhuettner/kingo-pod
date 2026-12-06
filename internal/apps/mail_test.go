package apps

import (
	"context"
	"errors"
	"fmt"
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
		return x.Name == CredMail && x.Type == "postgres" && x.Data["user"] == "n8n_workshop_mail_n8n" && x.Data["password"] == "npw"
	}) {
		t.Errorf("n8n's credentials: %+v", wantedCredentials(c, sec))
	}
	if vars := wantedVariables(c, sec); !slices.Contains(vars, langflowVariable{Name: "mail_reply_password", Value: "rpw", Type: "Credential"}) {
		t.Errorf("Langflow's variables: %+v", vars)
	}
	// no login, no port: kp mailbox is the way
	if _, has := Login("mail", sec); has || c.HostPort(a) != 0 {
		t.Error("a login or a port for Mail")
	}
}

// The agent reads the mail tables in a course's mailbox, not in a person's
// own; classroom notes an own mailbox's mails, and while the note is there
// the agent reads nothing, also after the account became a course's (plan
// of step 6, part 6g; code review of step 6).
func TestMailRights(t *testing.T) {
	c := Course{Name: "om-2027", On: []string{"mail"}, From: "2.0.0", Dir: t.TempDir()}
	for state, want := range map[string]string{
		`{"address":"me@example.org","own":false,"course_mode":true}`: "IF false THEN",
		`{"address":"me@example.org","own":true}`:                     "IF true THEN",
		`{}`: "IF false THEN",
	} {
		f := &fake{notReady: -1, execOut: map[string]string{"mailctl status --json": state}}
		m := newManager(t, f)
		if err := m.MailRights(context.Background(), c); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(f.sql, func(line string) bool {
			return strings.Contains(line, want) && strings.Contains(line, "GRANT SELECT ON ALL TABLES IN SCHEMA n8n_workshop_mail TO agent") &&
				strings.Contains(line, "REVOKE ALL ON ALL TABLES IN SCHEMA n8n_workshop_mail FROM agent")
		}) {
			t.Errorf("%s: %v", state, f.sql)
		}
	}
	// a course's mailbox over an own mailbox's mails: kingo-pod says why
	f := &fake{notReady: -1, answers: map[string]string{"own_mailbox') IS NOT NULL;": "t"}}
	m := newManager(t, f)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.mailRights(context.Background(), c, false); err != nil || len(said) != 1 || !strings.Contains(said[0], "kp mailbox forget removes them") {
		t.Errorf("%v %q", err, said)
	}
}

// The schema goes in with the case's calendar, and again only when
// something changed or classroom lacks the tables.
func TestMailSetUp(t *testing.T) {
	c := Course{Name: "om-2027", On: []string{"mail"}, From: "2.0.0", Dir: t.TempDir(), Source: t.TempDir()}
	os.MkdirAll(filepath.Join(c.Source, "mail-case"), 0o755)
	cal := filepath.Join(c.Source, "mail-case", "calendar.csv")
	os.WriteFile(cal, []byte("event,event_date,quiet_from,quiet_to\r\nQ4 results,2026-01-20,2026-01-06,2026-01-20\r\n\r\n"), 0o644)
	f := &fake{notReady: -1, execOut: map[string]string{"mailctl status --json": "{}", "cat /opt/mail/n8n_workshop_mail.sql": "-- the schema\n"}}
	m := newManager(t, f)
	sec := Secrets{App: map[string]map[string]string{"mail": {"container": "c", "n8n": "n", "agent": "a", "reply": "r"}}}
	save := func() error { return nil }
	applied := func() int {
		n := 0
		for _, in := range f.stdin {
			if strings.Contains(in, "-- the schema") {
				n++
			}
		}
		return n
	}
	setUp := appHooks["mail"].setUp
	if err := setUp(context.Background(), m, c, &sec, save); err != nil || applied() != 1 {
		t.Fatalf("%v %d", err, applied())
	}
	in := f.stdin[len(f.stdin)-1]
	if !strings.Contains(in, "COPY kingo_calendar FROM STDIN") || !strings.Contains(in, "\nQ4 results,2026-01-20,2026-01-06,2026-01-20\n\\.\n") || strings.Contains(in, "\r") ||
		!strings.Contains(in, "ALTER ROLE \"n8n_workshop_mail_reply\" PASSWORD 'r'") {
		t.Errorf("%s", in)
	}
	// the same: the tables there, nothing goes in
	f.answers = map[string]string{"to_regclass('n8n_workshop_mail.sync_state')": "t"}
	if err := setUp(context.Background(), m, c, &sec, save); err != nil || applied() != 1 {
		t.Errorf("again: %v %d", err, applied())
	}
	// a corrected date goes in
	os.WriteFile(cal, []byte("event,event_date,quiet_from,quiet_to\nQ4 results,2026-01-21,2026-01-07,2026-01-21\n"), 0o644)
	if err := setUp(context.Background(), m, c, &sec, save); err != nil || applied() != 2 {
		t.Errorf("new calendar: %v %d", err, applied())
	}
	// classroom without the tables (a new PostgreSQL): they go in again
	f.answers = nil
	if err := setUp(context.Background(), m, c, &sec, save); err != nil || applied() != 3 {
		t.Errorf("no tables: %v %d", err, applied())
	}
}

// kp mailbox forget: the container goes with its time to stop, an own
// mailbox's mails leave classroom, the volume goes; nothing goes while
// another course's apps run.
func TestForgetMail(t *testing.T) {
	c := postgresOnly(t)
	c.On = append(c.On, "mail")
	first := &fake{ps: "[]"}
	if err := newManager(t, first).Up(context.Background(), postgresOnly(t)); err != nil {
		t.Fatal(err)
	}
	f := &fake{ps: psOf(first, "abp-fmba-2027", "running")}
	var other *OtherCourseError
	if err := newManager(t, f).ForgetMail(context.Background(), c); !errors.As(err, &other) || len(f.called("rm")) != 0 || len(f.called("volume")) != 0 {
		t.Errorf("another course: %v %v", err, f.calls)
	}
	f = &fake{ps: "[]", failOn: "network"} // Up stops at once: what came before counts
	newManager(t, f).ForgetMail(context.Background(), c)
	var did []string
	for _, call := range f.calls {
		did = append(did, strings.Join(call, " "))
	}
	all := strings.Join(did, "\n")
	rm := strings.Index(all, "rm -f -t 60 kingo-pod-om-2027-mail")
	sql := strings.Index(all, "psql")
	vol := strings.Index(all, "volume rm -f kingo-pod-om-2027-mail")
	if rm < 0 || vol < rm || sql < vol || !slices.ContainsFunc(f.stdin, func(in string) bool { return strings.Contains(in, "DROP TABLE n8n_workshop_mail.own_mailbox") }) {
		t.Errorf("%s", all)
	}
}

// kp down gives each app its time to stop, the apps at the same time, and
// PostgreSQL last, after every app that uses it (part 6q).
func TestStopEach(t *testing.T) {
	f := &fake{}
	err := stopEach(context.Background(), f, []string{"stop"}, []string{"kingo-pod-om-2027-postgres", "kingo-pod-om-2027-mail", "kingo-pod-om-2027-n8n", "kingo-pod-om-2027-n8n-runners", "kingo-pod-om-2027-langflow"})
	var apps []string
	for _, call := range f.calls[:min(len(f.calls), 3)] {
		apps = append(apps, strings.Join(call, " "))
	}
	slices.Sort(apps)
	if err != nil || len(f.calls) != 4 || !slices.Equal(apps, []string{"stop -t 10 kingo-pod-om-2027-n8n kingo-pod-om-2027-n8n-runners", "stop -t 30 kingo-pod-om-2027-langflow", "stop -t 60 kingo-pod-om-2027-mail"}) ||
		strings.Join(f.calls[3], " ") != "stop -t 10 kingo-pod-om-2027-postgres" {
		t.Errorf("%v %v", err, f.calls)
	}
	// PostgreSQL alone; and its turn also when a group before failed
	f = &fake{}
	if err := stopEach(context.Background(), f, []string{"rm", "-f"}, []string{"kingo-pod-om-2027-postgres"}); err != nil || len(f.calls) != 1 ||
		strings.Join(f.calls[0], " ") != "rm -f -t 10 kingo-pod-om-2027-postgres" {
		t.Errorf("alone: %v %v", err, f.calls)
	}
	f = &fake{failOn: "stop"}
	err = stopEach(context.Background(), f, []string{"stop"}, []string{"kingo-pod-om-2027-postgres", "kingo-pod-om-2027-mail", "kingo-pod-om-2027-n8n"})
	if err == nil || len(f.calls) != 3 || strings.Join(f.calls[2], " ") != "stop -t 10 kingo-pod-om-2027-postgres" {
		t.Errorf("after a failure: %v %v", err, f.calls)
	}
}

// kp down names an app that Podman had to end because it did not stop
// within its time (part 6r), as ps shows it after the stop; not one that
// stopped by itself, nor one that was not running before (a 137 of
// earlier is not this stop's doing).
func TestStopAllSaysWhatPodmanEnded(t *testing.T) {
	row := func(app, state string, code int) string {
		return fmt.Sprintf(`{"Names":["kingo-pod-om-2027-%s"],"State":%q,"ExitCode":%d,"Labels":{"io.kp.course":"om-2027"}}`, app, state, code)
	}
	f := &fake{ps: "[" + row("n8n", "running", 0) + "," + row("langflow", "running", 0) + "," + row("postgres", "running", 0) + "," + row("mail", "exited", 137) + "]",
		psLater: "[" + row("n8n", "exited", 137) + "," + row("langflow", "exited", 137) + "," + row("postgres", "exited", 0) + "," + row("mail", "exited", 137) + "]"}
	m := newManager(t, f)
	var said []string
	m.Say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	if err := m.StopAll(context.Background()); err != nil || !slices.Equal(said, []string{"! n8n of om-2027 did not stop within 10 s. Podman ended it.", "! Langflow of om-2027 did not stop within 30 s. Podman ended it."}) {
		t.Errorf("%v %q", err, said)
	}
	// nothing ran: no second look
	f = &fake{ps: "[" + row("n8n", "exited", 137) + "]"}
	if err := newManager(t, f).StopAll(context.Background()); err != nil || len(f.called("ps")) != 1 {
		t.Errorf("nothing running: %v %v", err, f.calls)
	}
}
