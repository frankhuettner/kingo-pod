package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The mail service (plan of step 6, part 6g;
// images/mailbox-postgres-sync): a course's mailbox, which sends after an
// approval in n8n, only to its own address; or a person's own, which never
// sends, and whose changes and drafts wait for their switches. It talks to
// n8n only through PostgreSQL: the schema n8n_workshop_mail in classroom,
// which kingo-pod applies at each start.
func init() {
	appHooks["mail"] = hooks{
		// libpq's variables, which the service's psycopg reads (db.py)
		env: func(r runCtx) map[string]string {
			return classroomEnv("n8n_workshop_mail_container", r.sec.Get("mail", "container"))
		},
		// the schema with the roles' passwords and the case's calendar,
		// then the agent's rights: when the image, a password, the calendar
		// or the kind of mailbox is new, or classroom lacks the tables (the
		// schema replaces triggers and policies, locking the tables a
		// moment: not at each start)
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			img, err := c.Image("mail")
			if err != nil {
				return err
			}
			calendar, err := mailCalendar(c)
			if err != nil {
				return err
			}
			state, _ := m.Mail(ctx, c) // none yet: a course's
			parts := []any{img.Ref(), state.Own, string(calendar)}
			for _, r := range mailRoles() {
				parts = append(parts, sec.Get("mail", r))
			}
			sum, at := sumOf(parts...), slot("mail", "schema")
			if sec.Sums[at] == sum && m.mailTablesThere(ctx, c) {
				return nil
			}
			if err := m.mailSchema(ctx, c, *sec, calendar); err != nil {
				return err
			}
			if err := m.mailRights(ctx, c, state.Own); err != nil {
				return err
			}
			return sec.note(at, sum, save)
		},
		// the workflows of the mail assistant write to the outbox as this role
		credentials: func(c Course, sec Secrets) []n8nCredential {
			return []n8nCredential{{Name: CredMail, Type: "postgres", Data: map[string]any{
				"host": NetworkHost("postgres"), "port": 5432, "database": "classroom",
				"user": "n8n_workshop_mail_n8n", "password": sec.Get("mail", "n8n"),
				"ssl": "disable", "allowUnauthorizedCerts": false, "sshTunnel": false,
			}}}
		},
		// Langflow's flows read the mails (agent) and the replies' context
		// (reply), as in kingo 1.x
		variables: func(c Course, sec Secrets) []langflowVariable {
			return []langflowVariable{
				{Name: "mail_agent_password", Value: sec.Get("mail", "agent"), Type: "Credential"},
				{Name: "mail_reply_password", Value: sec.Get("mail", "reply"), Type: "Credential"},
			}
		},
	}
}

// mailRoles are the roles of the schema n8n_workshop_mail
// ("n8n_workshop_mail_" and each), as the secrets of the app mail name
// their passwords.
func mailRoles() []string {
	a, _ := Lookup("mail")
	var out []string
	for _, x := range a.Secrets {
		out = append(out, x.Name)
	}
	return out
}

// mailTablesThere reports whether classroom holds the mail service's
// tables; when PostgreSQL cannot say, it reports no, so that they go in.
func (m *Manager) mailTablesThere(ctx context.Context, c Course) bool {
	out, err := m.psql(ctx, c, "classroom", nil, "-At", "-c", "SELECT to_regclass('n8n_workshop_mail.sync_state') IS NOT NULL")
	return err == nil && strings.TrimSpace(string(out)) == "t"
}

// classroomEnv are libpq's variables for classroom as the role user.
func classroomEnv(user, password string) map[string]string {
	return map[string]string{
		"PGHOST": NetworkHost("postgres"), "PGPORT": "5432", "PGDATABASE": "classroom",
		"PGUSER": user, "PGPASSWORD": password,
	}
}

// mailSchema applies the service's schema to classroom: idempotent, from
// the image, so that a new image brings its schema (kingo 1.x:
// mail_schema). Then the roles' passwords, and the calendar becomes a copy
// of the case's (calendar; nil: it stays), so that the rules in n8n work
// before any mailbox does and a corrected date replaces the old one.
// lock_timeout: a session that holds these tables (a notebook's open
// transaction) makes it fail after 20 s instead of hanging kp up.
func (m *Manager) mailSchema(ctx context.Context, c Course, sec Secrets, calendar []byte) error {
	sql, err := output(ctx, m.Podman, nil, "exec", c.Container("mail"), "cat", "/opt/mail/n8n_workshop_mail.sql")
	if err != nil {
		return fmt.Errorf("kingo-pod could not read the schema of the mail service: %w", err)
	}
	var b strings.Builder
	b.WriteString("SET lock_timeout = '20s';\n")
	b.Write(sql)
	for _, r := range mailRoles() {
		fmt.Fprintf(&b, "\nALTER ROLE %s PASSWORD %s;", quoteIdent("n8n_workshop_mail_"+r), quoteLiteral(sec.Get("mail", r)))
	}
	b.WriteString("\n")
	if calendar != nil {
		b.WriteString(`BEGIN;
CREATE TEMP TABLE kingo_calendar (event text, event_date date, quiet_from date, quiet_to date) ON COMMIT DROP;
COPY kingo_calendar FROM STDIN WITH (FORMAT csv, HEADER true);
`)
		// without CRs (a CSV saved by Excel has CRLF, and psql then
		// rejects the end marker) and without empty lines (kingo 1.x)
		for line := range strings.Lines(string(calendar)) {
			if line = strings.TrimRight(line, "\r\n"); line != "" {
				b.WriteString(line + "\n")
			}
		}
		b.WriteString(`\.
INSERT INTO n8n_workshop_mail.calendar (event, event_date, quiet_from, quiet_to)
  SELECT event, event_date, quiet_from, quiet_to FROM kingo_calendar
  ON CONFLICT (event, event_date) DO UPDATE SET quiet_from = EXCLUDED.quiet_from, quiet_to = EXCLUDED.quiet_to;
DELETE FROM n8n_workshop_mail.calendar c
  WHERE NOT EXISTS (SELECT FROM kingo_calendar k WHERE k.event = c.event AND k.event_date = c.event_date);
COMMIT;
`)
	}
	if _, err := m.psql(ctx, c, "classroom", strings.NewReader(b.String())); err != nil {
		return fmt.Errorf("the tables of the mail service did not go into classroom: %w", err)
	}
	return nil
}

// MailState is what the mail service says of its account (mailctl status
// --json); the zero value: none set up yet.
type MailState struct {
	Address    string `json:"address"`
	Own        bool   `json:"own"`
	Organize   bool   `json:"organize"`
	Drafts     bool   `json:"drafts"`
	CourseMode bool   `json:"course_mode"`
	Seeded     bool   `json:"seeded"`
}

// Mail is the mail service's account now.
func (m *Manager) Mail(ctx context.Context, c Course) (MailState, error) {
	var s MailState
	out, err := output(ctx, m.Podman, nil, "exec", c.Container("mail"), "mailctl", "status", "--json")
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(out, &s)
}

// MailRights gives the coding agent the tables of the mail service to read,
// in a course's mailbox, and takes them from it in a person's own: their
// mails should not go through the agent to the provider of its model
// (plan of step 6, part 6g).
func (m *Manager) MailRights(ctx context.Context, c Course) error {
	s, err := m.Mail(ctx, c)
	if err != nil {
		return err
	}
	return m.mailRights(ctx, c, s.Own)
}

// ownMailSQL notes in classroom that it holds the mails of a person's own
// mailbox (own_mailbox), and gives the agent the mail tables only without
// that note. The note goes into each backup with the mails and comes back
// with them (kp undo), and only kp mailbox forget takes it, with the mails
// (forgetOwnSQL): so the agent never reads them, also after the account
// became a course's (code review of step 6).
const ownMailSQL = `DO $$ BEGIN
  IF %s THEN
    CREATE TABLE IF NOT EXISTS n8n_workshop_mail.own_mailbox (since timestamptz NOT NULL DEFAULT now());
    INSERT INTO n8n_workshop_mail.own_mailbox SELECT WHERE NOT EXISTS (SELECT FROM n8n_workshop_mail.own_mailbox);
  END IF;
  IF to_regclass('n8n_workshop_mail.own_mailbox') IS NULL THEN
    GRANT USAGE ON SCHEMA n8n_workshop_mail TO agent;
    GRANT SELECT ON ALL TABLES IN SCHEMA n8n_workshop_mail TO agent;
  ELSE
    REVOKE ALL ON ALL TABLES IN SCHEMA n8n_workshop_mail FROM agent;
    REVOKE USAGE ON SCHEMA n8n_workshop_mail FROM agent;
  END IF;
END $$;
SELECT to_regclass('n8n_workshop_mail.own_mailbox') IS NOT NULL;`

// mailRights sets what the agent reads of the mail tables (ownMailSQL);
// own: the account is a person's own mailbox.
func (m *Manager) mailRights(ctx context.Context, c Course, own bool) error {
	out, err := m.psql(ctx, c, "classroom", nil, "-At", "-c", fmt.Sprintf(ownMailSQL, strconv.FormatBool(own)))
	if err != nil {
		return fmt.Errorf("kingo-pod could not set what the agent reads of the mail: %w", err)
	}
	if !own && strings.TrimSpace(string(out)) == "t" {
		m.say("! The coding agent cannot read the mail tables, because they still hold the mails of an own mailbox. kp mailbox forget removes them.")
	}
	return nil
}

// forgetOwnSQL removes the copy of an own mailbox's mails from classroom,
// and what workflows made of them (drafts, changes, results, the mails'
// chunks), with the note (ownMailSQL); a course's mails it leaves.
const forgetOwnSQL = `SET lock_timeout = '20s';
DO $$ BEGIN
  IF to_regclass('n8n_workshop_mail.own_mailbox') IS NOT NULL THEN
    DELETE FROM n8n_workshop_mail.changes;
    DELETE FROM n8n_workshop_mail.outbox;
    DELETE FROM n8n_workshop_mail.processed;
    DELETE FROM n8n_workshop_mail.messages;
    DELETE FROM n8n_workshop_mail.chunks WHERE NOT metadata ? 'doc';
    DROP TABLE n8n_workshop_mail.own_mailbox;
  END IF;
END $$;
`

// mailCalendar is the course's mail-case/calendar.csv; nil: none.
func mailCalendar(c Course) ([]byte, error) {
	if c.Source == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(c.Source, "mail-case", "calendar.csv"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// MailCtl runs mailctl in the mail service's container: tty, with a
// terminal of its own, for its questions and the hidden password.
func (m *Manager) MailCtl(ctx context.Context, c Course, tty bool, in io.Reader, out, errOut io.Writer, args ...string) error {
	exec := []string{"exec"}
	switch {
	case tty:
		exec = append(exec, "-it")
	case in != nil:
		exec = append(exec, "-i")
	}
	return m.Podman.Run(ctx, in, out, errOut, append(append(exec, c.Container("mail"), "mailctl"), args...)...)
}

// ForgetMail forgets the mail service's account: its container and its
// volume go (address, app password, the copy of the mails), and an own
// mailbox's mails in classroom (forgetOwnSQL); then kp up makes them anew.
// The mailbox at the provider stays.
func (m *Manager) ForgetMail(ctx context.Context, c Course) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	return m.anew(ctx, c, "mail", func() error {
		if _, err := m.psql(ctx, c, "classroom", strings.NewReader(forgetOwnSQL)); err != nil {
			return fmt.Errorf("kingo-pod could not remove the mails of your own mailbox from classroom: %w", err)
		}
		return nil
	})
}
