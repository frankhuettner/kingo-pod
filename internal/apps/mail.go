package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// The mail service (plan of step 6, part 6g; images/mail): a course's
// mailbox, which sends after an approval in n8n, only to its own address;
// or a person's own, which never sends, and whose changes and drafts wait
// for their switches. It talks to n8n only through PostgreSQL: the schema
// n8n_workshop_mail in classroom, which kingo-pod applies at each start.
func init() {
	appHooks["mail"] = hooks{
		// libpq's variables, which the service's psycopg reads (db.py)
		env: func(r runCtx) map[string]string {
			return classroomEnv(r.c, "n8n_workshop_mail_container", r.sec.Get("mail", "container"))
		},
		// the schema with the roles' passwords, then the agent's rights:
		// when classroom lacks the tables, or the image, a password or the
		// kind of mailbox is new (the schema replaces triggers and
		// policies, locking the tables a moment: not at each start)
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			img, err := c.Image("mail")
			if err != nil {
				return err
			}
			state, _ := m.Mail(ctx, c) // none yet: a course's
			sum := []any{state.Own}
			for _, r := range mailRoles() {
				sum = append(sum, sec.Get("mail", r))
			}
			put := func() error {
				if err := m.mailSchema(ctx, c, *sec); err != nil {
					return err
				}
				return m.MailRights(ctx, c)
			}
			return sec.put(slot("mail", "schema"), sumOf(append(sum, img.Ref())...), m.mailTablesThere(ctx, c), put, put, save)
		},
		// the workflows of the mail assistant write to the outbox as this role
		credentials: func(c Course, sec Secrets) []n8nCredential {
			return []n8nCredential{{Name: "mail", Type: "postgres", Data: map[string]any{
				"host": c.Container("postgres"), "port": 5432, "database": "classroom",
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
func classroomEnv(c Course, user, password string) map[string]string {
	return map[string]string{
		"PGHOST": c.Container("postgres"), "PGPORT": "5432", "PGDATABASE": "classroom",
		"PGUSER": user, "PGPASSWORD": password,
	}
}

// mailSchema applies the service's schema to classroom: idempotent, at
// each start, from the image, so that a new image brings its schema
// (kingo 1.x: mail_schema). Then the roles' passwords.
func (m *Manager) mailSchema(ctx context.Context, c Course, sec Secrets) error {
	sql, err := output(ctx, m.Podman, nil, "exec", c.Container("mail"), "cat", "/opt/mail/n8n_workshop_mail.sql")
	if err != nil {
		return fmt.Errorf("kingo-pod could not read the schema of the mail service: %w", err)
	}
	var b strings.Builder
	b.Write(sql)
	for _, r := range mailRoles() {
		fmt.Fprintf(&b, "\nALTER ROLE %s PASSWORD %s;", quoteIdent("n8n_workshop_mail_"+r), quoteLiteral(sec.Get("mail", r)))
	}
	b.WriteString("\n")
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
	sql := "GRANT USAGE ON SCHEMA n8n_workshop_mail TO agent; GRANT SELECT ON ALL TABLES IN SCHEMA n8n_workshop_mail TO agent;"
	if s.Own {
		sql = "REVOKE ALL ON ALL TABLES IN SCHEMA n8n_workshop_mail FROM agent; REVOKE USAGE ON SCHEMA n8n_workshop_mail FROM agent;"
	}
	if _, err := m.psql(ctx, c, "classroom", nil, "-c", sql); err != nil {
		return fmt.Errorf("kingo-pod could not set what the agent reads of the mail: %w", err)
	}
	return nil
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
// volume go (address, app password, the copy of the mails), then kp up
// makes them anew. The mailbox at the provider stays. 60 seconds to stop,
// longer than the SMTP timeout (images/mail/Dockerfile).
func (m *Manager) ForgetMail(ctx context.Context, c Course) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	return m.anew(ctx, c, "mail", 60)
}
