package apps

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// N8nEmail is the login kingo makes in n8n.
const N8nEmail = "student@kingo-pod.local"

// n8nKinds are the credential types of the kinds of keys, with the one
// address n8n may send each to (Frank, 1 Dec: a credential only for its
// provider; probe 2 of step 4: n8n then refuses "Domain not allowed"), and
// the credential's name.
var n8nKinds = map[string]struct{ Type, Domain, Name string }{
	"openrouter": {"openRouterApi", "openrouter.ai", CredOpenRouter},
	"anthropic":  {"anthropicApi", "api.anthropic.com", CredAnthropic},
}

// The names of the credentials kingo-pod makes in n8n: the app, and what
// the credential is for (Frank, 5 Dec 2026: "eher länger (z.b. mail ist
// auch mailbox)", then "App und Zweck"). AGENTS.md and the skill
// use-the-apps name them from here (internal/project).
const (
	CredClassroom  = "PostgreSQL (classroom)"
	CredOpenRouter = "OpenRouter (your key)"
	CredAnthropic  = "Anthropic (your key)"
	CredQdrant     = "Qdrant (vector search)"
	CredMail       = "Mailbox (mail tables)"
	CredJupyter    = "Jupyter (run code)"
	CredLangflow   = "Langflow (run flows)"
)

// credentialWas: the short name each had until rc.12, and its name now. An
// n8n of before still holds them, and kp up renames kingo's in place
// (n8nCredentials); a workflow from before still names them, and finds
// them by the new name (ownCredentials). Frozen: a new credential gets no
// entry.
var credentialWas = map[string]string{
	"classroom": CredClassroom, "openrouter": CredOpenRouter, "anthropic": CredAnthropic,
	"qdrant": CredQdrant, "mail": CredMail, "jupyter": CredJupyter,
}

// agentScope reports whether the agent's n8n key gets the scope s (plan of
// step 4, decided 29 Nov): workflows, executions, data tables, folders and
// tags, but no deleting or moving; credentials only listed and read, never
// their secret (probe 2).
func agentScope(s string) bool {
	what, act, _ := strings.Cut(s, ":")
	switch what {
	case "workflow", "execution", "dataTable", "folder", "tag":
		return act != "delete" && act != "move" && act != "transfer"
	case "credential":
		return act == "list" || act == "read"
	}
	return false
}

func init() {
	appHooks["n8n-runners"] = hooks{env: runnersEnv}
	appHooks["n8n"] = hooks{
		env: n8nEnv,
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			return m.setUpN8n(ctx, c, sec, save)
		},
		agent: func(c Course, a App, sec Secrets) map[string]string {
			if sec.N8n.AgentKey == "" {
				return nil
			}
			// the agent's key, with fewer scopes than kingo's (part 4c)
			return map[string]string{"N8N_BASE_URL": c.LocalURL(a), "N8N_API_KEY": sec.N8n.AgentKey}
		},
		login: func(sec Secrets) [][2]string {
			if sec.N8n.Password == "" {
				return nil
			}
			return [][2]string{{"Email", sec.N8n.Email}, {"Password", sec.N8n.Password}}
		},
		reset: &reset{ask: "Give n8n a new password?", say: "Your workflows and credentials stay. Use the new password from then on.",
			do: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
				return m.resetN8n(ctx, c, sec, save)
			}},
	}
}

// n8nEnv is n8n's environment. Its Code node runs in the runners'
// container (part 6b): n8n waits for them on 5679, which only the
// course's network reaches.
func n8nEnv(r runCtx) map[string]string {
	return map[string]string{
		"DB_TYPE": "postgresdb", "DB_POSTGRESDB_HOST": NetworkHost("postgres"), "DB_POSTGRESDB_PORT": "5432",
		"DB_POSTGRESDB_DATABASE": "n8n", "DB_POSTGRESDB_USER": "n8n", "DB_POSTGRESDB_PASSWORD": r.sec.Postgres.N8n,
		// no N8N_ENCRYPTION_KEY: n8n makes one and keeps it in its
		// volume (n8n Docs, "Set a custom encryption key")
		"N8N_SECURE_COOKIE":       "false", // http on this laptop
		"N8N_DIAGNOSTICS_ENABLED": "false", "N8N_VERSION_NOTIFICATIONS_ENABLED": "false",
		"N8N_PERSONALIZATION_ENABLED": "false",
		"N8N_RUNNERS_MODE":            "external", "N8N_RUNNERS_BROKER_LISTEN_ADDRESS": "0.0.0.0",
		"N8N_RUNNERS_AUTH_TOKEN": r.sec.Get("n8n-runners", "auth-token"), "N8N_NATIVE_PYTHON_RUNNER": "true",
		"N8N_RESTRICT_FILE_ACCESS_TO": "/" + FilesForApps,
		// the address n8n shows for webhooks: the laptop's port, not 5678
		"WEBHOOK_URL":      fmt.Sprintf("http://localhost:%d/", r.c.HostPort(r.a)),
		"GENERIC_TIMEZONE": r.m.TZ,
	}
}

// runnersEnv is the environment of n8n's runners: the token, and where
// n8n waits for them. Nothing else of n8n's.
func runnersEnv(r runCtx) map[string]string {
	return map[string]string{
		"N8N_RUNNERS_AUTH_TOKEN":      r.sec.Get("n8n-runners", "auth-token"),
		"N8N_RUNNERS_TASK_BROKER_URI": "http://" + NetworkHost(r.a.With) + ":5679",
		// as N8N_RUNNERS_MAX_OLD_SPACE_SIZE did in n8n: without it, V8
		// takes half the memory it sees, and a runaway Code node ends with
		// the machine's kernel killing Langflow (kingo 1.x, compose.yml)
		"NODE_OPTIONS":     "--max-old-space-size=512",
		"GENERIC_TIMEZONE": r.m.TZ,
	}
}

// n8nPassword is a password n8n takes: 8 to 64 characters, with a capital
// letter and a digit.
func n8nPassword() string { return "Kingo2-" + password()[:16] }

// setUpN8n makes n8n's account and the API keys, unless kingo's key still
// works, and then the credentials: with Langflow, first Langflow's key for
// n8n (part 7a). Without that key the other credentials go in all the
// same, and the next kp up tries again.
func (m *Manager) setUpN8n(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	key := m.kingoAPI(c, "n8n", *sec)
	var have []n8nListed
	works := false
	if sec.N8n.KingoKey != "" {
		var err error
		have, err = n8nCredentialList(ctx, key) // and whether kingo's key still works
		switch {
		case keyGone(err):
		case err != nil:
			return err // n8n did not answer: the keys stay, the agent's too
		default:
			works = true
		}
	}
	if !works {
		if err := m.n8nKeys(ctx, c, sec, save); err != nil {
			return err
		}
		key.header.Set("X-N8N-API-KEY", sec.N8n.KingoKey)
		var err error
		if have, err = n8nCredentialList(ctx, key); err != nil {
			return err
		}
	}
	var lf error
	if c.Runs("langflow") {
		if lf = m.ensureLangflowKey(ctx, c, "n8n (kingo-pod)", &sec.Langflow.N8nKey, save, nil); lf != nil {
			lf = fmt.Errorf("n8n has no key for Langflow yet: %w", lf)
		}
	}
	return errors.Join(m.n8nCredentials(ctx, key, have, c, sec, save), lf)
}

// n8nKeys logs in to n8n, making the account first if there is none, and
// makes kingo's and the agent's API keys. A login that fails (the secrets
// file was lost, or the student changed the password) kingo resets.
func (m *Manager) n8nKeys(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	jar, _ := cookiejar.New(nil)
	rest := m.appAPI(c, "n8n", header("Browser-Id", "kingo"))
	rest.client = &http.Client{Transport: m.HTTP.Transport, Jar: jar}

	var settings struct {
		Data struct {
			UserManagement struct {
				ShowSetupOnFirstLoad bool `json:"showSetupOnFirstLoad"`
			} `json:"userManagement"`
		} `json:"data"`
	}
	if err := rest.do(ctx, "GET", "/rest/settings", nil, &settings); err != nil {
		return err
	}
	if settings.Data.UserManagement.ShowSetupOnFirstLoad {
		// the password first into the file: once n8n has it, kingo must too
		sec.N8n.Email, sec.N8n.Password = N8nEmail, n8nPassword()
		if err := save(); err != nil {
			return err
		}
		owner := map[string]string{"email": sec.N8n.Email, "firstName": "kingo", "lastName": "student", "password": sec.N8n.Password}
		if err := rest.do(ctx, "POST", "/rest/owner/setup", owner, nil); err != nil {
			return fmt.Errorf("n8n did not make the account: %w", err)
		}
	}
	login := func() error {
		if sec.N8n.Password == "" {
			return &APIError{Method: "POST", Path: "/rest/login", Status: http.StatusUnauthorized}
		}
		return rest.do(ctx, "POST", "/rest/login", map[string]string{"emailOrLdapLoginId": sec.N8n.Email, "password": sec.N8n.Password}, nil)
	}
	err := login()
	if status(err) == http.StatusUnauthorized {
		if err := m.resetN8nLogin(ctx, c, sec, save); err != nil {
			return err
		}
		err = login()
	}
	if err != nil {
		return fmt.Errorf("the login to n8n failed: %w", err)
	}

	var scopes struct {
		Data []string `json:"data"`
	}
	if err := rest.do(ctx, "GET", "/rest/api-keys/scopes", nil, &scopes); err != nil {
		return err
	}
	// kingo's keys from before go: nobody has them any more, and n8n
	// takes a label only once (CI run 46563100136: "There is already an
	// entry with this name")
	var old any // n8n 2.47.7 wraps the list in an object (CI run 46564206092)
	if err := rest.do(ctx, "GET", "/rest/api-keys", nil, &old); err != nil {
		return err
	}
	for _, k := range objects(old, "id", "label") {
		if k["label"] == "kingo-pod" || k["label"] == "agent (kingo-pod)" {
			if err := rest.do(ctx, "DELETE", "/rest/api-keys/"+k["id"], nil, nil); err != nil {
				return fmt.Errorf("n8n did not delete the old API key %q: %w", k["label"], err)
			}
		}
	}
	for _, k := range []struct {
		label string
		into  *string
		scope func(string) bool
	}{
		{"kingo-pod", &sec.N8n.KingoKey, func(string) bool { return true }},
		{"agent (kingo-pod)", &sec.N8n.AgentKey, agentScope},
	} {
		var made struct {
			Data struct {
				RawAPIKey string `json:"rawApiKey"`
			} `json:"data"`
		}
		body := map[string]any{"label": k.label, "expiresAt": nil, "scopes": slices.DeleteFunc(slices.Clone(scopes.Data), func(s string) bool { return !k.scope(s) })}
		if err := rest.do(ctx, "POST", "/rest/api-keys", body, &made); err != nil {
			return fmt.Errorf("n8n did not make the API key %q: %w", k.label, err)
		}
		if made.Data.RawAPIKey == "" {
			return fmt.Errorf("n8n did not give the API key %q", k.label)
		}
		*k.into = made.Data.RawAPIKey
		if err := save(); err != nil {
			return err
		}
	}
	return nil
}

// resetN8nLogin gives n8n's account a new password, and turns off its
// second factor, straight in n8n's database: n8n's own reset leaves no
// account to log in with (probe 2 of step 4). Workflows and credentials
// stay. The email stays as it is; kingo notes it.
func (m *Manager) resetN8nLogin(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	pw := n8nPassword()
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), 10)
	if err != nil {
		return err
	}
	// bcrypt's alphabet has no quote; through stdin, so that ps shows nothing
	sql := fmt.Sprintf(`UPDATE "user" SET password = '%s', "mfaEnabled" = false WHERE "roleSlug" = 'global:owner' RETURNING email;`, hash)
	out, err := m.psql(ctx, c, "n8n", strings.NewReader(sql), "-At")
	if err != nil {
		return fmt.Errorf("kingo-pod could not give n8n a new password: %w", err)
	}
	email, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if email == "" {
		return errors.New("kingo-pod could not give n8n a new password, because n8n has no account")
	}
	sec.N8n.Email, sec.N8n.Password = email, pw
	return save()
}

// n8nCredential is a credential kingo keeps in n8n. With key, its apiKey
// is the key's stand-in (Key.shown), and send puts in the key itself.
type n8nCredential struct {
	Name string         `json:"name"`
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
	key  *Key
}

// send sends want to n8n, with the key itself in place of its stand-in.
func (want n8nCredential) send(ctx context.Context, key api, method, path string) error {
	if want.key != nil {
		v, err := want.key.open(ctx)
		if err != nil {
			return err
		}
		want.Data = maps.Clone(want.Data)
		want.Data["apiKey"] = v
	}
	return key.do(ctx, method, path, want, nil)
}

// wantedCredentials are the credentials n8n gets: PostgreSQL (classroom),
// as the role student, one for each key of the project whose kind n8n
// takes (n8nKinds), and what the course's other apps give
// (hooks.credentials).
func wantedCredentials(c Course, sec Secrets) []n8nCredential {
	out := []n8nCredential{{Name: CredClassroom, Type: "postgres", Data: map[string]any{
		"host": NetworkHost("postgres"), "port": 5432, "database": "classroom",
		"user": "student", "password": sec.Postgres.Student,
		"ssl": "disable", "allowUnauthorizedCerts": false, "sshTunnel": false,
	}}}
	for _, k := range c.Keys {
		t, ok := n8nKinds[k.Kind]
		if !ok || !slices.Contains(k.Apps, "n8n") {
			continue
		}
		out = append(out, n8nCredential{Name: t.Name, Type: t.Type, Data: map[string]any{
			"apiKey": k.shown(), "allowedHttpRequestDomains": "domains", "allowedDomains": t.Domain,
		}, key: &k})
	}
	for _, a := range c.Apps() { // the way to Qdrant (part 6d)
		if h := appHooks[a.Name].credentials; h != nil {
			out = append(out, h(c, sec)...)
		}
	}
	return out
}

// n8nListed is a credential as n8n lists it, without its data.
type n8nListed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// n8nCredentialList are the credentials n8n has.
func n8nCredentialList(ctx context.Context, key api) ([]n8nListed, error) {
	var have struct {
		Data []n8nListed `json:"data"`
	}
	err := key.do(ctx, "GET", "/api/v1/credentials?limit=250", nil, &have)
	return have.Data, err
}

// n8nCredentials puts each credential into n8n: anew if it is missing,
// changed in place (workflows find it by its ID) if kingo's part of it
// changed, else not at all, so that a change the student made stays.
func (m *Manager) n8nCredentials(ctx context.Context, key api, have []n8nListed, c Course, sec *Secrets, save func() error) error {
	for _, want := range wantedCredentials(c, *sec) {
		i := slices.IndexFunc(have, func(h n8nListed) bool { return h.Name == want.Name && h.Type == want.Type })
		was := ""
		if i < 0 {
			// kingo's own under its name until rc.12, which its note in the
			// secrets file proves (a student's own "qdrant" has none):
			// renamed in place, so that workflows keep it by its ID
			i = slices.IndexFunc(have, func(h n8nListed) bool {
				return credentialWas[h.Name] == want.Name && h.Type == want.Type && sec.Sums[slot("n8n", h.Name)] != ""
			})
			if i >= 0 {
				was = have[i].Name
			}
		}
		err := sec.put(slot("n8n", want.Name), sumOf(want), i >= 0,
			func() error { return want.send(ctx, key, "POST", "/api/v1/credentials") },
			func() error { return want.send(ctx, key, "PATCH", "/api/v1/credentials/"+have[i].ID) },
			save)
		if m.skipKey("n8n", err) {
			continue
		}
		if err == nil && was != "" { // the note goes with the name
			delete(sec.Sums, slot("n8n", was))
			err = save()
		}
		if err != nil {
			return fmt.Errorf("the credential %s did not go into n8n: %w", want.Name, err)
		}
	}
	return nil
}
