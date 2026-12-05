package apps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

func init() {
	appHooks["langflow"] = hooks{
		env: langflowEnv,
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			return m.setUpLangflow(ctx, c, sec, save)
		},
		agent: func(c Course, a App, sec Secrets) map[string]string {
			if sec.Langflow.APIKey == "" {
				return nil
			}
			// kingo's own key: Langflow has only one (part 4c)
			return map[string]string{"LANGFLOW_BASE_URL": c.LocalURL(a), "LANGFLOW_API_KEY": sec.Langflow.APIKey}
		},
		// a workflow runs a flow with an HTTP Request node to
		// http://langflow:7860/api/v1/run/<flow id> (part 7a; kingo 1.x:
		// "Langflow (Run API)", which the students made by hand). Only for
		// Langflow's name in the course's network.
		credentials: func(c Course, sec Secrets) []n8nCredential {
			if sec.Langflow.N8nKey == "" {
				return nil
			}
			return []n8nCredential{{Name: CredLangflow, Type: "httpHeaderAuth", Data: map[string]any{
				"name": "x-api-key", "value": sec.Langflow.N8nKey,
				"allowedHttpRequestDomains": "domains", "allowedDomains": "langflow",
			}}}
		},
	}
}

// langflowEnv is Langflow's environment.
func langflowEnv(r runCtx) map[string]string {
	return map[string]string{
		"LANGFLOW_DATABASE_URL": fmt.Sprintf("postgresql://langflow:%s@postgres:5432/langflow", r.sec.Postgres.Langflow),
		// no LANGFLOW_SECRET_KEY: Langflow makes one and keeps it in
		// its config folder, the volume
		"LANGFLOW_AUTO_LOGIN": "true",
		"LANGFLOW_CONFIG_DIR": "/app/data", "LANGFLOW_HOST": "0.0.0.0", "LANGFLOW_PORT": "7860",
		"DO_NOT_TRACK": "true",
		// flows may call the course's other apps, and files-for-apps/
		"LANGFLOW_SSRF_ALLOWED_HOSTS":         strings.Join(ssrfHosts(r.c), ","),
		"LANGFLOW_RESTRICT_LOCAL_FILE_ACCESS": "false",
	}
}

// ssrfHosts are the hosts Langflow's components may call: PostgreSQL, n8n
// and the laptop; and each app of the course that gives Langflow a way to
// it (hooks.variables) and answers on a port, as Qdrant, whose component
// checks the address (validate_connector_url_for_ssrf). Only the course's,
// so that Langflow's container stays as it is in a course without them
// (plan of step 6).
func ssrfHosts(c Course) []string {
	hosts := []string{"postgres", "n8n", "localhost", "127.0.0.1", "host.containers.internal"}
	for _, a := range c.Apps() {
		if appHooks[a.Name].variables != nil && a.Port > 0 {
			hosts = append(hosts, a.Name)
		}
	}
	return hosts
}

// OpenRouterVariable is the second name of the OpenRouter key in Langflow.
const OpenRouterVariable = "OPEN_ROUTER_API_KEY"

// langflowVar is a global variable as Langflow lists it.
type langflowVar struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// setUpLangflow makes Langflow's API key, unless kingo's still works, and
// n8n's, and puts the project's keys in as global variables of the kind
// Credential, which Langflow's API does not show (probe 3 of step 4).
func (m *Manager) setUpLangflow(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	key := m.kingoAPI(c, "langflow", *sec)
	var have []langflowVar
	if sec.Langflow.APIKey == "" || key.do(ctx, "GET", "/api/v1/variables/", nil, &have) != nil {
		made, err := m.langflowKey(ctx, c, "kingo-pod")
		if err != nil {
			return err
		}
		sec.Langflow.APIKey = made
		if err := save(); err != nil {
			return err
		}
		key.header.Set("X-Api-Key", sec.Langflow.APIKey)
		if err := key.do(ctx, "GET", "/api/v1/variables/", nil, &have); err != nil {
			return err
		}
	}
	if c.Runs("n8n") {
		if err := m.langflowN8nKey(ctx, c, sec, save); err != nil {
			return err
		}
	}
	for _, v := range wantedVariables(c, *sec) {
		want := map[string]any{"name": v.Name, "value": v.Value, "type": v.Type, "default_fields": []string{}}
		i := slices.IndexFunc(have, func(h langflowVar) bool { return h.Name == v.Name })
		err := sec.put(slot("langflow", v.Name), sumOf(want), i >= 0,
			func() error { return key.do(ctx, "POST", "/api/v1/variables/", want, nil) },
			func() error {
				return key.do(ctx, "PATCH", "/api/v1/variables/"+have[i].ID, map[string]any{"id": have[i].ID, "name": v.Name, "value": v.Value}, nil)
			},
			save)
		if err != nil {
			return fmt.Errorf("the variable %s did not go into Langflow: %w", v.Name, err)
		}
	}
	return nil
}

// langflowKey makes an API key in Langflow called name. Without a login
// (LANGFLOW_AUTO_LOGIN), Langflow gives a token to make it with.
func (m *Manager) langflowKey(ctx context.Context, c Course, name string) (string, error) {
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := m.appAPI(c, "langflow", nil).do(ctx, "GET", "/api/v1/auto_login", nil, &token); err != nil {
		return "", err
	}
	var made struct {
		APIKey string `json:"api_key"`
	}
	bearer := m.appAPI(c, "langflow", header("Authorization", "Bearer "+token.AccessToken))
	if err := bearer.do(ctx, "POST", "/api/v1/api_key/", map[string]string{"name": name}, &made); err != nil {
		return "", fmt.Errorf("Langflow did not give an API key: %w", err)
	}
	if made.APIKey == "" {
		return "", errors.New("Langflow did not give an API key")
	}
	return made.APIKey, nil
}

// langflowN8nKey makes Langflow's API key for n8n's credential Langflow
// (run flows), unless the one kingo has still works: a key of its own, not
// the agent's (part 7a). A Langflow made anew, or from a backup, may not
// know it.
func (m *Manager) langflowN8nKey(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	if sec.Langflow.N8nKey != "" {
		err := m.appAPI(c, "langflow", header("X-Api-Key", sec.Langflow.N8nKey)).do(ctx, "GET", "/api/v1/variables/", nil, nil)
		if s := status(err); s != http.StatusUnauthorized && s != http.StatusForbidden {
			return err // nil: it works
		}
	}
	made, err := m.langflowKey(ctx, c, "n8n (kingo-pod)")
	if err != nil {
		return err
	}
	sec.Langflow.N8nKey = made
	return save()
}

// langflowVariable is a global variable kingo-pod puts into Langflow: of
// the type Credential, which Langflow's API does not show, or Generic.
type langflowVariable struct{ Name, Value, Type string }

// wantedVariables are the variables Langflow gets: one for each key of the
// project, named by its kind, and what the course's other apps give
// (hooks.variables). The OpenRouter key has a second name, the one the
// flows of Workshop I take (kingo 1.x; part 7a).
func wantedVariables(c Course, sec Secrets) []langflowVariable {
	var out []langflowVariable
	for _, k := range c.Keys {
		if slices.Contains(k.Apps, "langflow") {
			out = append(out, langflowVariable{Name: k.Kind, Value: k.Value, Type: "Credential"})
			if k.Kind == "openrouter" {
				out = append(out, langflowVariable{Name: OpenRouterVariable, Value: k.Value, Type: "Credential"})
			}
		}
	}
	for _, a := range c.Apps() {
		if h := appHooks[a.Name].variables; h != nil {
			out = append(out, h(c, sec)...)
		}
	}
	return out
}
