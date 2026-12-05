package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// MetabaseEmail is the login kingo-pod makes in Metabase, as in n8n.
const MetabaseEmail = "student@kingo-pod.local"

// metabaseKey is kingo-pod's API key for Metabase in the secrets file
// ([app.metabase]): Metabase makes it, so it is no App.Secret, which
// kingo-pod would make itself. metabaseEmail is the account's email, there
// once kingo-pod made the account.
const metabaseKey, metabaseEmail = "kingo-key", "email"

// Metabase, charts and dashboards on the course's data (part 7b; Frank,
// 6 Dec 2026, the research's recommendations): Metabase's long-term-support
// line, set up without clicks, with the connection classroom as the role
// student. No way in for the agent, no AI.
func init() {
	appHooks["metabase"] = hooks{
		env: func(r runCtx) map[string]string {
			return map[string]string{
				// its own database in the course's PostgreSQL, which initSQL
				// makes: Metabase does not (Metabase Docs, "Configuring the
				// Metabase application database")
				"MB_DB_TYPE": "postgres", "MB_DB_HOST": r.c.Container("postgres"), "MB_DB_PORT": "5432",
				"MB_DB_DBNAME": "metabase", "MB_DB_USER": "metabase", "MB_DB_PASS": r.sec.Postgres.Metabase,
				"JAVA_OPTS": "-Xmx1g",
				// nothing leaves the laptop by itself, and no examples: kingo
				// 1.x's setup turned the tracking on without anyone noticing
				"MB_ANON_TRACKING_ENABLED": "false", "MB_CHECK_FOR_UPDATES": "false",
				"MB_LOAD_SAMPLE_CONTENT": "false", "MB_AI_FEATURES_ENABLED": "false",
				"MB_SITE_URL": fmt.Sprintf("http://localhost:%d", r.c.HostPort(r.a)),
			}
		},
		// the other apps work without it: kp up says so and goes on, as for
		// CloudBeaver, and tries again at the next start
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			if err := m.setUpMetabase(ctx, c, sec, save); err != nil {
				m.say("! kingo-pod could not set up Metabase: %v. kp up tries again.", err)
			}
			return nil
		},
		login: func(sec Secrets) [][2]string {
			if email := sec.Get("metabase", metabaseEmail); email != "" {
				return [][2]string{{"Email", email}, {"Password", sec.Get("metabase", "password")}}
			}
			return nil
		},
		reset: &reset{ask: "Give Metabase a new password?", say: "Your questions and dashboards stay. Use the new password from then on.",
			do: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
				if err := m.postgresRuns(ctx, c); err != nil {
					return err
				}
				return m.resetMetabaseLogin(ctx, c, sec, save)
			}},
	}
}

// setUpMetabase makes Metabase's account and kingo-pod's key, unless that
// key still works, and then the connection classroom.
func (m *Manager) setUpMetabase(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	if err := m.metabaseAdmin(ctx, c, sec, save); err != nil {
		return err
	}
	return m.metabaseClassroom(ctx, c, sec, save)
}

// metabaseAPI is Metabase's API with kingo-pod's key.
func (m *Manager) metabaseAPI(c Course, sec Secrets) api {
	return m.appAPI(c, "metabase", header("X-API-Key", sec.Get("metabase", metabaseKey)))
}

// metabaseAdmin makes Metabase's account at its first start, then
// kingo-pod's API key, in the group Administrators. A login that fails (a
// lost secrets file, an older database from a backup) gets a new password
// first, straight in Metabase's database, as n8n's.
func (m *Manager) metabaseAdmin(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	if sec.Get("metabase", metabaseKey) != "" {
		err := m.metabaseAPI(c, *sec).do(ctx, "GET", "/api/user/current", nil, nil)
		switch status(err) {
		case http.StatusUnauthorized, http.StatusForbidden: // the key is gone
		default:
			return err // it works, or Metabase did not answer: the key stays
		}
	}
	rest := m.appAPI(c, "metabase", nil)
	// the token to make the first account, until there is one (Metabase
	// 0.64, setup/settings.clj: it is no variable of the environment)
	var props struct {
		Token   string `json:"setup-token"`
		HasUser bool   `json:"has-user-setup"`
	}
	if err := rest.do(ctx, "GET", "/api/session/properties", nil, &props); err != nil {
		return err
	}
	if !props.HasUser {
		// the email first into the file: once Metabase has the account,
		// kingo-pod must know it
		setApp(sec, "metabase", metabaseEmail, MetabaseEmail)
		if err := save(); err != nil {
			return err
		}
		// Metabase 0.64 takes these fields only (setup_rest/api.clj)
		body := map[string]any{"token": props.Token,
			"user":  map[string]string{"email": MetabaseEmail, "password": sec.Get("metabase", "password"), "first_name": "kingo", "last_name": "student"},
			"prefs": map[string]string{"site_name": "kingo-pod " + c.Name, "site_locale": "en"}}
		if err := rest.do(ctx, "POST", "/api/setup", body, nil); err != nil {
			return fmt.Errorf("Metabase did not make the account: %w", err)
		}
	}
	session, err := m.metabaseLogin(ctx, rest, *sec)
	if status(err) == http.StatusUnauthorized {
		if err := m.resetMetabaseLogin(ctx, c, sec, save); err != nil {
			return err
		}
		session, err = m.metabaseLogin(ctx, rest, *sec)
	}
	if err != nil {
		return fmt.Errorf("the login to Metabase failed: %w", err)
	}
	admin := m.appAPI(c, "metabase", header("X-Metabase-Session", session))
	defer admin.do(context.WithoutCancel(ctx), "DELETE", "/api/session", nil, nil) // kingo-pod's session goes, the key stays

	var groups []struct {
		ID    int    `json:"id"`
		Magic string `json:"magic_group_type"`
	}
	if err := admin.do(ctx, "GET", "/api/permissions/group", nil, &groups); err != nil {
		return err
	}
	group := 0
	for _, g := range groups {
		if g.Magic == "admin" {
			group = g.ID
		}
	}
	if group == 0 {
		return errors.New("Metabase has no group Administrators")
	}
	// kingo-pod's keys from before go: nobody has them any more
	var keys []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := admin.do(ctx, "GET", "/api/api-key", nil, &keys); err != nil {
		return err
	}
	for _, k := range keys {
		if k.Name == metabaseKeyName {
			if err := admin.do(ctx, "DELETE", "/api/api-key/"+strconv.Itoa(k.ID), nil, nil); err != nil {
				return fmt.Errorf("Metabase did not delete the old API key: %w", err)
			}
		}
	}
	var made struct {
		Key string `json:"unmasked_key"`
	}
	if err := admin.do(ctx, "POST", "/api/api-key", map[string]any{"group_id": group, "name": metabaseKeyName}, &made); err != nil {
		return fmt.Errorf("Metabase did not make the API key: %w", err)
	}
	if made.Key == "" {
		return errors.New("Metabase did not give the API key")
	}
	setApp(sec, "metabase", metabaseKey, made.Key)
	return save()
}

// metabaseKeyName is the name of kingo-pod's API key in Metabase.
const metabaseKeyName = "kingo-pod"

// metabaseLogin logs in as the student's account and returns the session.
func (m *Manager) metabaseLogin(ctx context.Context, rest api, sec Secrets) (string, error) {
	email, pw := sec.Get("metabase", metabaseEmail), sec.Get("metabase", "password")
	if email == "" || pw == "" {
		return "", &APIError{Method: "POST", Path: "/api/session", Status: http.StatusUnauthorized}
	}
	var session struct {
		ID string `json:"id"`
	}
	if err := rest.do(ctx, "POST", "/api/session", map[string]string{"username": email, "password": pw}, &session); err != nil {
		return "", err
	}
	if session.ID == "" {
		return "", errors.New("Metabase gave no session")
	}
	return session.ID, nil
}

// metabaseClassroom puts the connection classroom into Metabase, as the
// role student, with its password: anew when it is missing, again when
// that password or the way to PostgreSQL changed.
func (m *Manager) metabaseClassroom(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	key := m.metabaseAPI(c, *sec)
	var list struct {
		Data []struct {
			ID     int    `json:"id"`
			Name   string `json:"name"`
			Engine string `json:"engine"`
		} `json:"data"`
	}
	if err := key.do(ctx, "GET", "/api/database", nil, &list); err != nil {
		return err
	}
	id := 0
	for _, d := range list.Data {
		if d.Name == "classroom" && d.Engine == "postgres" {
			id = d.ID
		}
	}
	details := map[string]any{"host": c.Container("postgres"), "port": 5432, "dbname": "classroom",
		"user": "student", "password": sec.Postgres.Student, "ssl": false}
	return sec.put(slot("metabase", "classroom"), sumOf(details), id != 0,
		func() error {
			body := map[string]any{"name": "classroom", "engine": "postgres", "details": details}
			if err := key.do(ctx, "POST", "/api/database", body, nil); err != nil {
				return fmt.Errorf("Metabase did not take the database classroom: %w", err)
			}
			return nil
		},
		func() error {
			if err := key.do(ctx, "PUT", "/api/database/"+strconv.Itoa(id), map[string]any{"details": details}, nil); err != nil {
				return fmt.Errorf("Metabase did not take the new password of classroom: %w", err)
			}
			return nil
		}, save)
}

// resetMetabaseLogin gives Metabase's account a new password, straight in
// Metabase's database, which keeps it as bcrypt of a salt and the password
// (Metabase 0.64, auth_identity/models/auth_identity.clj); without an
// encryption key of Metabase's, as JSON in plain text. Questions and
// dashboards stay. The email stays as it is; kingo-pod notes it.
func (m *Manager) resetMetabaseLogin(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	pw, salt := n8nPassword(), password()
	hash, err := bcrypt.GenerateFromPassword([]byte(salt+pw), 10)
	if err != nil {
		return err
	}
	creds, _ := json.Marshal(map[string]string{"password_hash": string(hash), "password_salt": salt})
	// bcrypt's alphabet and hex have no quote; through stdin, so that ps
	// shows nothing. The first account of a person that may do all.
	sql := fmt.Sprintf(`UPDATE auth_identity SET credentials = '%s', expires_at = NULL WHERE provider = 'password' AND user_id = `+
		`(SELECT id FROM core_user WHERE is_superuser AND is_active AND type = 'personal' ORDER BY id LIMIT 1) `+
		`RETURNING (SELECT email FROM core_user WHERE id = auth_identity.user_id);`, creds)
	out, err := m.psql(ctx, c, "metabase", strings.NewReader(sql), "-At")
	if err != nil {
		return fmt.Errorf("kingo-pod could not give Metabase a new password: %w", err)
	}
	email, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if email == "" {
		return errors.New("kingo-pod could not give Metabase a new password, because Metabase has no account")
	}
	setApp(sec, "metabase", metabaseEmail, email)
	setApp(sec, "metabase", "password", pw)
	return save()
}

// setApp sets the app app's secret called name in s.
func setApp(s *Secrets, app, name, v string) {
	if s.App == nil {
		s.App = map[string]map[string]string{}
	}
	if s.App[app] == nil {
		s.App[app] = map[string]string{}
	}
	s.App[app][name] = v
}
