package apps

import (
	"context"
	"errors"
	"fmt"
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
			return map[string]string{"LANGFLOW_BASE_URL": fmt.Sprintf("http://127.0.0.1:%d", c.HostPort(a)), "LANGFLOW_API_KEY": sec.Langflow.APIKey}
		},
	}
}

// langflowEnv is Langflow's environment.
func langflowEnv(r runCtx) map[string]string {
	pg := r.c.Container("postgres")
	return map[string]string{
		"LANGFLOW_DATABASE_URL": fmt.Sprintf("postgresql://langflow:%s@%s:5432/langflow", r.sec.Postgres.Langflow, pg),
		// no LANGFLOW_SECRET_KEY: Langflow makes one and keeps it in
		// its config folder, the volume
		"LANGFLOW_AUTO_LOGIN": "true",
		"LANGFLOW_CONFIG_DIR": "/app/data", "LANGFLOW_HOST": "0.0.0.0", "LANGFLOW_PORT": "7860",
		"DO_NOT_TRACK": "true",
		// flows may call the course's other apps, and files-for-apps/
		"LANGFLOW_SSRF_ALLOWED_HOSTS":         strings.Join([]string{pg, r.c.Container("n8n"), "localhost", "127.0.0.1", "host.containers.internal"}, ","),
		"LANGFLOW_RESTRICT_LOCAL_FILE_ACCESS": "false",
	}
}

// langflowVar is a global variable as Langflow lists it.
type langflowVar struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// setUpLangflow makes Langflow's API key, unless kingo's still works, and
// puts the project's keys in as global variables of the kind Credential,
// which Langflow's API does not show (probe 3 of step 4).
func (m *Manager) setUpLangflow(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	key := m.kingoAPI(c, "langflow", *sec)
	var have []langflowVar
	if sec.Langflow.APIKey == "" || key.do(ctx, "GET", "/api/v1/variables/", nil, &have) != nil {
		// without a login (LANGFLOW_AUTO_LOGIN): Langflow gives a token
		var token struct {
			AccessToken string `json:"access_token"`
		}
		if err := m.appAPI(c, "langflow", nil).do(ctx, "GET", "/api/v1/auto_login", nil, &token); err != nil {
			return err
		}
		var made struct {
			APIKey string `json:"api_key"`
		}
		bearer := m.appAPI(c, "langflow", header("Authorization", "Bearer "+token.AccessToken))
		if err := bearer.do(ctx, "POST", "/api/v1/api_key/", map[string]string{"name": "kingo-pod"}, &made); err != nil {
			return fmt.Errorf("Langflow did not give an API key: %w", err)
		}
		if made.APIKey == "" {
			return errors.New("Langflow did not give an API key")
		}
		sec.Langflow.APIKey = made.APIKey
		if err := save(); err != nil {
			return err
		}
		key.header.Set("X-Api-Key", sec.Langflow.APIKey)
		if err := key.do(ctx, "GET", "/api/v1/variables/", nil, &have); err != nil {
			return err
		}
	}
	for _, k := range c.Keys {
		if !slices.Contains(k.Apps, "langflow") {
			continue
		}
		want := map[string]any{"name": k.Kind, "value": k.Value, "type": "Credential", "default_fields": []string{}}
		i := slices.IndexFunc(have, func(v langflowVar) bool { return v.Name == k.Kind })
		err := sec.put(slot("langflow", k.Kind), sumOf(want), i >= 0,
			func() error { return key.do(ctx, "POST", "/api/v1/variables/", want, nil) },
			func() error {
				return key.do(ctx, "PATCH", "/api/v1/variables/"+have[i].ID, map[string]any{"id": have[i].ID, "name": k.Kind, "value": k.Value}, nil)
			},
			save)
		if err != nil {
			return fmt.Errorf("the variable %s did not go into Langflow: %w", k.Kind, err)
		}
	}
	return nil
}
