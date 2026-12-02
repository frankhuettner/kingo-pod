package apps

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
)

// langflowKingo is Langflow's API with kingo's key.
func (m *Manager) langflowKingo(c Course, sec Secrets) api {
	return m.langflowAPI(c, headers("X-Api-Key", sec.Langflow.APIKey))
}

func (m *Manager) langflowAPI(c Course, header http.Header) api {
	a, _ := Lookup("langflow")
	return api{client: m.HTTP, base: "http://127.0.0.1:" + strconv.Itoa(c.HostPort(a)), header: header}
}

// setUpLangflow makes Langflow's API key, unless kingo's still works, and
// puts the project's keys in as global variables of the kind Credential,
// which Langflow's API does not show (probe 3 of step 4).
func (m *Manager) setUpLangflow(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	key := m.langflowKingo(c, *sec)
	var have []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	find := func(name string) int {
		for i, v := range have {
			if v.Name == name {
				return i
			}
		}
		return -1
	}
	if sec.Langflow.APIKey == "" || key.do(ctx, "GET", "/api/v1/variables/", nil, &have) != nil {
		// without a login (LANGFLOW_AUTO_LOGIN): Langflow gives a token
		var token struct {
			AccessToken string `json:"access_token"`
		}
		if err := m.langflowAPI(c, nil).do(ctx, "GET", "/api/v1/auto_login", nil, &token); err != nil {
			return err
		}
		var made struct {
			APIKey string `json:"api_key"`
		}
		bearer := m.langflowAPI(c, headers("Authorization", "Bearer "+token.AccessToken))
		if err := bearer.do(ctx, "POST", "/api/v1/api_key/", map[string]string{"name": "kingo"}, &made); err != nil {
			return fmt.Errorf("the API key: %w", err)
		}
		if made.APIKey == "" {
			return fmt.Errorf("the API key: Langflow gave none")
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
		i := find(k.Kind)
		err := sec.put(slot("langflow", k.Kind), sumOf(want), i >= 0,
			func() error { return key.do(ctx, "POST", "/api/v1/variables/", want, nil) },
			func() error {
				return key.do(ctx, "PATCH", "/api/v1/variables/"+have[i].ID, map[string]any{"id": have[i].ID, "name": k.Kind, "value": k.Value}, nil)
			},
			save)
		if err != nil {
			return fmt.Errorf("the variable %s: %w", k.Kind, err)
		}
	}
	return nil
}
