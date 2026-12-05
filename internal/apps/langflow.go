package apps

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
				"allowedHttpRequestDomains": "domains", "allowedDomains": strings.Join(c.networkNames("langflow"), ","),
			}}}
		},
	}
}

// langflowEnv is Langflow's environment.
func langflowEnv(r runCtx) map[string]string {
	return map[string]string{
		"LANGFLOW_DATABASE_URL": fmt.Sprintf("postgresql://langflow:%s@%s:5432/langflow", r.sec.Postgres.Langflow, NetworkHost("postgres")),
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

// ssrfHosts are the hosts Langflow's components may call, as Qdrant's
// checks the address (validate_connector_url_for_ssrf): the laptop, and
// each app of the course that answers on a port, by both its names in the
// course's network. Only the course's, so that Langflow's container stays
// as it is in a course without them (plan of step 6).
func ssrfHosts(c Course) []string {
	hosts := []string{"localhost", "127.0.0.1", "host.containers.internal"}
	for _, a := range c.Apps() {
		if a.Port > 0 {
			hosts = append(hosts, c.networkNames(a.Name)...)
		}
	}
	return hosts
}

// OpenRouterVariable is the second name of the OpenRouter key in Langflow.
const OpenRouterVariable = "OPEN_ROUTER_API_KEY"

// langflowKinds are the second names of a kind of key in Langflow: the
// OpenRouter key also by the name Workshop I's flows take (kingo 1.x;
// part 7a).
var langflowKinds = map[string][]string{"openrouter": {OpenRouterVariable}}

// langflowVar is a global variable as Langflow lists it.
type langflowVar struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// setUpLangflow makes Langflow's API key, unless kingo's still works, and
// puts the project's keys in as global variables of the kind Credential,
// which Langflow's API does not show (probe 3 of step 4).
func (m *Manager) setUpLangflow(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	var have []langflowVar
	if err := m.ensureLangflowKey(ctx, c, "kingo-pod", &sec.Langflow.APIKey, save, &have); err != nil {
		return err
	}
	key := m.kingoAPI(c, "langflow", *sec)
	for _, v := range wantedVariables(c, *sec) {
		want := map[string]any{"name": v.Name, "value": v.Value, "type": v.Type, "default_fields": []string{}}
		i := slices.IndexFunc(have, func(h langflowVar) bool { return h.Name == v.Name })
		// one of another type, such as a Generic one made by hand by the
		// name of a key (kingo 1.x's workbook: OPEN_ROUTER_API_KEY), whose
		// value Langflow shows: made anew as a Credential
		if i >= 0 && have[i].Type != v.Type {
			if err := key.do(ctx, "DELETE", "/api/v1/variables/"+have[i].ID, nil, nil); err != nil {
				return fmt.Errorf("the variable %s did not go into Langflow: %w", v.Name, err)
			}
			i = -1
		}
		err := sec.put(slot("langflow", v.Name), sumOf(want), i >= 0,
			func() error { return v.send(ctx, key, "POST", "/api/v1/variables/", want) },
			func() error {
				return v.send(ctx, key, "PATCH", "/api/v1/variables/"+have[i].ID, map[string]any{"id": have[i].ID, "name": v.Name, "value": v.Value})
			},
			save)
		if m.skipKey(ctx, "Langflow", err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("the variable %s did not go into Langflow: %w", v.Name, err)
		}
	}
	return nil
}

// ensureLangflowKey makes Langflow's API key called name at *key, unless
// the one there still works: kingo's own, and n8n's for its credential
// Langflow (run flows) (part 7a). A Langflow made anew, or from a backup,
// may not know it. Only a refused key goes (keyGone): one that Langflow
// did not answer for stays. vars, if not nil, gets Langflow's variables,
// which the check reads.
func (m *Manager) ensureLangflowKey(ctx context.Context, c Course, name string, key *string, save func() error, vars *[]langflowVar) error {
	check := func() error {
		var out any // a nil *[]langflowVar in an any is no nil
		if vars != nil {
			out = vars
		}
		return m.appAPI(c, "langflow", header("X-Api-Key", *key)).do(ctx, "GET", "/api/v1/variables/", nil, out)
	}
	if *key != "" {
		if err := check(); !keyGone(err) {
			return err // nil: it works
		}
	}
	token, err := m.langflowToken(ctx, c)
	if err != nil {
		return err
	}
	var made struct {
		APIKey string `json:"api_key"`
	}
	bearer := m.appAPI(c, "langflow", header("Authorization", "Bearer "+token))
	if err := bearer.do(ctx, "POST", "/api/v1/api_key/", map[string]string{"name": name}, &made); err != nil {
		return fmt.Errorf("Langflow did not give an API key: %w", err)
	}
	if made.APIKey == "" {
		return errors.New("Langflow did not give an API key")
	}
	*key = made.APIKey
	if err := save(); err != nil {
		return err
	}
	if vars == nil {
		return nil
	}
	return check()
}

// langflowTokenKey holds, in the context of one setUp, the token Langflow
// gave: a Langflow made anew gives both keys with one auto_login.
type langflowTokenKey struct{}

// langflowToken is a token of Langflow's to make API keys with: without a
// login (LANGFLOW_AUTO_LOGIN), Langflow gives one. Within one setUp, the
// first one again.
func (m *Manager) langflowToken(ctx context.Context, c Course) (string, error) {
	memo, _ := ctx.Value(langflowTokenKey{}).(*string)
	if memo != nil && *memo != "" {
		return *memo, nil
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := m.appAPI(c, "langflow", nil).do(ctx, "GET", "/api/v1/auto_login", nil, &token); err != nil {
		return "", err
	}
	if memo != nil {
		*memo = token.AccessToken
	}
	return token.AccessToken, nil
}

// langflowVariable is a global variable kingo-pod puts into Langflow: of
// the type Credential, which Langflow's API does not show, or Generic.
// With key, Value is the key's stand-in (Key.shown), and send puts in the
// key itself.
type langflowVariable struct {
	Name, Value, Type string
	key               *Key
}

// send sends body, the variable v, to Langflow, with the key itself in
// place of its stand-in.
func (v langflowVariable) send(ctx context.Context, key api, method, path string, body map[string]any) error {
	if v.key != nil {
		val, err := v.key.open(ctx)
		if err != nil {
			return err
		}
		body = maps.Clone(body)
		body["value"] = val
	}
	return key.do(ctx, method, path, body, nil)
}

// wantedVariables are the variables Langflow gets: one for each key of the
// project, named by its kind and its second names (langflowKinds), and
// what the course's other apps give (hooks.variables).
func wantedVariables(c Course, sec Secrets) []langflowVariable {
	var out []langflowVariable
	for _, k := range c.Keys {
		if slices.Contains(k.Apps, "langflow") {
			for _, name := range append([]string{k.Kind}, langflowKinds[k.Kind]...) {
				out = append(out, langflowVariable{Name: name, Value: k.shown(), Type: "Credential", key: &k})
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
