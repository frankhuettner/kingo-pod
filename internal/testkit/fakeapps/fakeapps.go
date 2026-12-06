// Package fakeapps answers as n8n 2.47.7 and Langflow 1.13.2 do to what
// kingo asks of them (probes 2 and 3 of step 4), for tests without Podman.
package fakeapps

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// Serve answers on 127.0.0.1:port with h until stop, or until the test
// ends.
func Serve(t testing.TB, port int, h http.Handler) (stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return func() { srv.Close() }
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Scopes are some of n8n's 117 scopes, of each sort kingo decides on.
var Scopes = []string{
	"credential:create", "credential:delete", "credential:list", "credential:move", "credential:read", "credential:update",
	"workflow:create", "workflow:delete", "workflow:list", "workflow:move", "workflow:read", "workflow:update", "workflow:activate",
	"execution:delete", "execution:list", "execution:read", "execution:retry",
	"dataTable:create", "folder:create", "tag:create", "user:list", "variable:create", "sourceControl:pull", "communityPackage:install",
}

// N8n is n8n: an account, API keys with scopes, credentials.
type N8n struct {
	mu    sync.Mutex
	email string
	hash  []byte // the account's password; nil: no account yet
	keys  []apiKey
	creds []Cred
	flows []map[string]any // the workflows
	calls []string         // "POST /api/v1/credentials"
	n     int
	// NoKeys: n8n fails to make API keys, as when kingo stops halfway
	NoKeys bool
	// Imports counts the runs of n8n import:workflow (see Import)
	Imports int
	// NotReady: the next requests to its APIs answer 503 "Database is not
	// ready!", as n8n does for a moment after its PostgreSQL was made anew
	// (CI run 46815551971)
	NotReady int
}

type apiKey struct {
	id, label, raw string
	scopes         []string
}

// scopesOf are the scopes of the API key raw; nil for no key.
func (n *N8n) scopesOf(raw string) []string {
	for _, k := range n.keys {
		if k.raw == raw && raw != "" {
			return k.scopes
		}
	}
	return nil
}

// Cred is a credential in n8n, with its data as kingo sent it.
type Cred struct {
	ID, Name, Type string
	Data           map[string]any
}

// Creds are the credentials now.
func (n *N8n) Creds() []Cred {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.creds)
}

// Workflows are the workflows now.
func (n *N8n) Workflows() []map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []map[string]any
	for _, f := range n.flows {
		out = append(out, maps.Clone(f))
	}
	return out
}

// DeleteWorkflow deletes the workflow id, as a student may.
func (n *N8n) DeleteWorkflow(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.flows = slices.DeleteFunc(n.flows, func(f map[string]any) bool { return f["id"] == id })
}

// AddWorkflow makes a workflow, as a student does in n8n.
func (n *N8n) AddWorkflow(id, name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.flows = append(n.flows, map[string]any{"id": id, "name": name, "active": false,
		"nodes": []any{map[string]any{"name": "Start", "type": "n8n-nodes-base.manualTrigger"}}, "connections": map[string]any{}})
}

// N8nState is what n8n keeps in its database, as a backup holds it.
type N8nState struct {
	email string
	hash  []byte
	keys  []apiKey
	creds []Cred
	flows []map[string]any
}

// State is what n8n's database holds now.
func (n *N8n) State() N8nState {
	n.mu.Lock()
	defer n.mu.Unlock()
	return N8nState{n.email, slices.Clone(n.hash), slices.Clone(n.keys), cloneCreds(n.creds), cloneMaps(n.flows)}
}

// SetState puts s into n8n's database, as a backup going back does; the
// zero N8nState is an empty database.
func (n *N8n) SetState(s N8nState) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.email, n.hash, n.keys, n.creds, n.flows = s.email, slices.Clone(s.hash), slices.Clone(s.keys), cloneCreds(s.creds), cloneMaps(s.flows)
}

func cloneCreds(list []Cred) []Cred {
	out := slices.Clone(list)
	for i := range out {
		out[i].Data = maps.Clone(out[i].Data)
	}
	return out
}

func cloneMaps(list []map[string]any) []map[string]any {
	out := slices.Clone(list)
	for i := range out {
		out[i] = maps.Clone(out[i])
	}
	return out
}

// Import puts the workflow raw in as n8n import:workflow does: with its ID,
// in place of one with the same, inactive; raw may be a list of them, as
// n8n's export writes it. Imports counts the imports.
func (n *N8n) Import(raw string) error {
	var list []map[string]any
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		var w map[string]any
		if err := json.Unmarshal([]byte(raw), &w); err != nil {
			return err
		}
		list = []map[string]any{w}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Imports++
	for _, w := range list {
		w["active"] = false
		n.flows = slices.DeleteFunc(n.flows, func(f map[string]any) bool { return f["id"] == w["id"] })
		n.flows = append(n.flows, w)
	}
	return nil
}

// Workflow is the workflow id; nil if there is none.
func (n *N8n) Workflow(id string) map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	if i := slices.IndexFunc(n.flows, func(f map[string]any) bool { return f["id"] == id }); i >= 0 {
		return maps.Clone(n.flows[i])
	}
	return nil
}

// RenameCred gives the credential called name the name to, as an n8n of
// rc.12 still has the short names.
func (n *N8n) RenameCred(name, to string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := range n.creds {
		if n.creds[i].Name == name {
			n.creds[i].Name = to
		}
	}
}

// DeleteCred takes the credential called name away, as a student may.
func (n *N8n) DeleteCred(name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.creds = slices.DeleteFunc(n.creds, func(c Cred) bool { return c.Name == name })
}

// Scopes are the scopes of the API key.
func (n *N8n) Scopes(key string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.scopesOf(key)
}

// Labels are the labels of the API keys there are.
func (n *N8n) Labels() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, k := range n.keys {
		out = append(out, k.label)
	}
	return out
}

// Called counts the requests "METHOD /path" so far.
func (n *N8n) Called(call string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(n.calls), func(c string) bool { return c != call }))
}

// LogsIn reports whether the account takes email and password.
func (n *N8n) LogsIn(email, password string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.hash != nil && email == n.email && bcrypt.CompareHashAndPassword(n.hash, []byte(password)) == nil
}

// uuidV5 is a flow ID that Langflow 1.13.2 refuses (apps.FlowIDProblem).
var uuidV5 = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-5[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)

var setPassword = regexp.MustCompile(`UPDATE "user" SET password = '([^']+)'.*WHERE "roleSlug" = 'global:owner' RETURNING email`)

// SQL runs what kingo sends to psql in the database n8n, as far as it
// touches n8n: a new password for the account. It returns what psql
// prints.
func (n *N8n) SQL(sql string) string {
	m := setPassword.FindStringSubmatch(sql)
	if m == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.hash == nil {
		return ""
	}
	n.hash = []byte(m[1])
	return n.email + "\n"
}

func (n *N8n) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, r.Method+" "+r.URL.Path)
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	str := func(k string) string { s, _ := body[k].(string); return s }
	owner := func() bool {
		c, err := r.Cookie("n8n-auth")
		return err == nil && c.Value == "owner" && r.Header.Get("browser-id") != ""
	}
	can := func(scope string) bool { return slices.Contains(n.scopesOf(r.Header.Get("X-N8N-API-KEY")), scope) }
	path := r.URL.Path
	if n.NotReady > 0 && path != "/healthz/readiness" {
		n.NotReady--
		reply(w, 503, map[string]any{"code": 503, "message": "Database is not ready!"})
		return
	}
	switch {
	case path == "/healthz/readiness":
		reply(w, 200, map[string]any{"status": "ok"})
	case path == "/rest/settings":
		reply(w, 200, map[string]any{"data": map[string]any{"userManagement": map[string]any{"showSetupOnFirstLoad": n.hash == nil}}})
	case r.Method == "POST" && path == "/rest/owner/setup":
		if n.hash != nil {
			reply(w, 400, map[string]any{"code": 400, "message": "Instance owner already setup"})
			return
		}
		pw := str("password")
		if len(pw) < 8 || !strings.ContainsAny(pw, "0123456789") || strings.ToLower(pw) == pw {
			reply(w, 400, map[string]any{"message": "Password must be 8 to 64 characters, with a number and a capital letter"})
			return
		}
		n.email = str("email")
		n.hash, _ = bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
		reply(w, 200, map[string]any{"data": map[string]any{"email": n.email}})
	case r.Method == "POST" && path == "/rest/login":
		if n.hash == nil || str("emailOrLdapLoginId") != n.email || bcrypt.CompareHashAndPassword(n.hash, []byte(str("password"))) != nil {
			reply(w, 401, map[string]any{"code": 401, "message": "Wrong username or password. Do you have caps lock on?"})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "n8n-auth", Value: "owner", Path: "/"})
		reply(w, 200, map[string]any{"data": map[string]any{"email": n.email}})
	case path == "/rest/api-keys/scopes":
		if !owner() {
			reply(w, 401, map[string]any{"message": "Unauthorized"})
			return
		}
		reply(w, 200, map[string]any{"data": Scopes})
	case r.Method == "POST" && path == "/rest/api-keys" && n.NoKeys:
		reply(w, 500, map[string]any{"message": "Internal Server Error"})
	case strings.HasPrefix(path, "/rest/api-keys") && !owner():
		reply(w, 401, map[string]any{"message": "Unauthorized"})
	case r.Method == "GET" && path == "/rest/api-keys":
		list := []map[string]any{}
		for _, k := range n.keys {
			list = append(list, map[string]any{"id": k.id, "label": k.label, "apiKey": "******" + k.raw[len(k.raw)-4:]})
		}
		// as n8n 2.47.7 answers (CI run 46565826455)
		reply(w, 200, map[string]any{"data": map[string]any{"items": list}})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/rest/api-keys/"):
		id := strings.TrimPrefix(path, "/rest/api-keys/")
		n.keys = slices.DeleteFunc(n.keys, func(k apiKey) bool { return k.id == id })
		reply(w, 200, map[string]any{"data": map[string]any{"success": true}})
	case r.Method == "POST" && path == "/rest/api-keys":
		if slices.ContainsFunc(n.keys, func(k apiKey) bool { return k.label == str("label") }) {
			// n8n 2.47.7 (CI run 46563100136)
			reply(w, 500, map[string]any{"code": 0, "message": "There is already an entry with this name"})
			return
		}
		var scopes []string
		for _, s := range body["scopes"].([]any) {
			scopes = append(scopes, s.(string))
		}
		n.n++
		k := apiKey{id: fmt.Sprintf("key%d", n.n), label: str("label"), raw: fmt.Sprintf("n8n-key-%04d", n.n), scopes: scopes}
		n.keys = append(n.keys, k)
		reply(w, 200, map[string]any{"data": map[string]any{"rawApiKey": k.raw, "label": k.label}})
	case strings.HasPrefix(path, "/api/v1/credentials"):
		n.credentials(w, r, body, can)
	case r.Method == "GET" && strings.HasPrefix(path, "/api/v1/workflows/"):
		if !can("workflow:read") {
			reply(w, 403, map[string]any{"message": "Forbidden"})
			return
		}
		id := strings.TrimPrefix(path, "/api/v1/workflows/")
		i := slices.IndexFunc(n.flows, func(f map[string]any) bool { return f["id"] == id })
		if i < 0 {
			reply(w, 404, map[string]any{"message": "Not Found"})
			return
		}
		reply(w, 200, n.flows[i])
	case r.Method == "POST" && strings.HasPrefix(path, "/api/v1/workflows/") && strings.HasSuffix(path, "/deactivate"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/workflows/"), "/deactivate")
		i := slices.IndexFunc(n.flows, func(f map[string]any) bool { return f["id"] == id })
		if i < 0 {
			reply(w, 404, map[string]any{"message": "Not Found"})
			return
		}
		n.flows[i]["active"] = false
		reply(w, 200, n.flows[i])
	case r.Method == "POST" && strings.HasPrefix(path, "/api/v1/workflows/") && strings.HasSuffix(path, "/activate"):
		if !can("workflow:activate") {
			reply(w, 403, map[string]any{"message": "Forbidden"})
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/workflows/"), "/activate")
		i := slices.IndexFunc(n.flows, func(f map[string]any) bool { return f["id"] == id })
		if i < 0 {
			reply(w, 404, map[string]any{"message": "Not Found"})
			return
		}
		n.flows[i]["active"] = true
		reply(w, 200, n.flows[i])
	case r.Method == "GET" && path == "/api/v1/workflows":
		if !can("workflow:list") {
			reply(w, 403, map[string]any{"message": "Forbidden"})
			return
		}
		// pages of limit, the cursor is where the next starts
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		from, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		limit = min(max(limit, 1), 250)
		page := n.flows[min(from, len(n.flows)):min(from+limit, len(n.flows))]
		var next any
		if from+limit < len(n.flows) {
			next = strconv.Itoa(from + limit)
		}
		reply(w, 200, map[string]any{"data": page, "nextCursor": next})
	default:
		reply(w, 404, map[string]any{"message": "not found"})
	}
}

func (n *N8n) credentials(w http.ResponseWriter, r *http.Request, body map[string]any, can func(string) bool) {
	id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/v1/credentials"), "/")
	need := map[string]string{"GET": "credential:list", "POST": "credential:create", "PATCH": "credential:update"}[r.Method]
	if n.scopesOf(r.Header.Get("X-N8N-API-KEY")) == nil {
		reply(w, 401, map[string]any{"message": "'X-N8N-API-KEY' header required"})
		return
	}
	if need == "" || !can(need) {
		reply(w, 403, map[string]any{"message": "Forbidden"})
		return
	}
	data, _ := body["data"].(map[string]any)
	switch r.Method {
	case "GET":
		var list []map[string]any
		for _, c := range n.creds {
			list = append(list, map[string]any{"id": c.ID, "name": c.Name, "type": c.Type})
		}
		reply(w, 200, map[string]any{"data": list})
	case "POST":
		n.n++
		c := Cred{ID: fmt.Sprintf("cred%d", n.n), Name: body["name"].(string), Type: body["type"].(string), Data: data}
		n.creds = append(n.creds, c)
		reply(w, 200, map[string]any{"id": c.ID, "name": c.Name, "type": c.Type})
	case "PATCH":
		i := slices.IndexFunc(n.creds, func(c Cred) bool { return c.ID == id })
		if i < 0 {
			reply(w, 404, map[string]any{"message": "Credential not found"})
			return
		}
		n.creds[i].Data = data
		if name, _ := body["name"].(string); name != "" {
			n.creds[i].Name = name
		}
		reply(w, 200, map[string]any{"id": id})
	}
}

// Langflow is Langflow without a login (LANGFLOW_AUTO_LOGIN): API keys
// and global variables.
type Langflow struct {
	mu    sync.Mutex
	keys  []string
	vars  []Var
	flows []map[string]any
	calls []string
	n     int
	// Folders are the folders a flow may be in, by ID
	Folders []string
}

// ChangeFlow changes the flow id, as the student does in Langflow.
func (l *Langflow) ChangeFlow(id string, fields map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, f := range l.flows {
		if f["id"] == id {
			maps.Copy(f, fields)
		}
	}
}

// Flows are the flows now.
func (l *Langflow) Flows() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, f := range l.flows {
		out = append(out, maps.Clone(f))
	}
	return out
}

// Flow is the flow id; nil if there is none.
func (l *Langflow) Flow(id string) map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i := slices.IndexFunc(l.flows, func(f map[string]any) bool { return f["id"] == id }); i >= 0 {
		return maps.Clone(l.flows[i])
	}
	return nil
}

// AddFlow makes a flow; example: one of Langflow's own, in its folder
// Starter Projects.
func (l *Langflow) AddFlow(id, name string, example bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.flows = append(l.flows, map[string]any{"id": id, "name": name, "data": map[string]any{"nodes": []any{}, "edges": []any{}}, "example": example})
}

// Var is a global variable.
type Var struct{ ID, Name, Type, Value string }

// AddVar makes a global variable, as the student does in Langflow.
func (l *Langflow) AddVar(name, typ, value string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.n++
	l.vars = append(l.vars, Var{ID: fmt.Sprintf("var%d", l.n), Name: name, Type: typ, Value: value})
}

// Vars are the global variables now.
func (l *Langflow) Vars() []Var {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.vars)
}

// Called counts the requests "METHOD /path" so far.
func (l *Langflow) Called(call string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(l.calls), func(c string) bool { return c != call }))
}

// ForgetKeys forgets every API key, as a Langflow made anew or from an
// older backup.
func (l *Langflow) ForgetKeys() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keys = nil
}

// HasKey reports whether Langflow takes the API key.
func (l *Langflow) HasKey(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Contains(l.keys, key)
}

func (l *Langflow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, r.Method+" "+r.URL.Path)
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	str := func(k string) string { s, _ := body[k].(string); return s }
	path := r.URL.Path
	switch {
	case path == "/health":
		reply(w, 200, map[string]any{"status": "ok"})
	case path == "/api/v1/auto_login":
		reply(w, 200, map[string]any{"access_token": "auto-token", "token_type": "bearer"})
	case r.Method == "POST" && path == "/api/v1/api_key/":
		if r.Header.Get("Authorization") != "Bearer auto-token" {
			reply(w, 401, map[string]any{"detail": "Could not validate credentials"})
			return
		}
		l.n++
		key := fmt.Sprintf("sk-lf-%d", l.n)
		l.keys = append(l.keys, key)
		reply(w, 200, map[string]any{"api_key": key, "name": str("name")})
	case r.Method == "GET" && path == "/api/v1/flows/":
		if !slices.Contains(l.keys, r.Header.Get("x-api-key")) {
			reply(w, 403, map[string]any{"detail": "An API key must be passed as query or header"})
			return
		}
		list := []map[string]any{}
		for _, f := range l.flows {
			if f["example"] == true && r.URL.Query().Get("remove_example_flows") == "true" {
				continue
			}
			list = append(list, f)
		}
		reply(w, 200, list)
	case strings.HasPrefix(path, "/api/v1/flows/"):
		if !slices.Contains(l.keys, r.Header.Get("x-api-key")) {
			reply(w, 403, map[string]any{"detail": "An API key must be passed as query or header"})
			return
		}
		id := strings.TrimPrefix(path, "/api/v1/flows/")
		i := slices.IndexFunc(l.flows, func(f map[string]any) bool { return f["id"] == id })
		switch {
		case r.Method == "POST" && id == "":
			if folder, ok := body["folder_id"].(string); ok && !slices.Contains(l.Folders, folder) {
				reply(w, 400, map[string]any{"detail": "Folder not found"})
				return
			}
			if id, _ := body["id"].(string); uuidV5.MatchString(id) {
				// as Langflow 1.13.2 (apps.FlowIDProblem; the course repo's
				// CI, 6 Dec 2026)
				reply(w, 400, map[string]any{"detail": "UUID5 flow IDs are reserved for public execution histories"})
				return
			}
			if body["id"] == nil {
				l.n++
				body["id"] = fmt.Sprintf("flow%d", l.n)
			}
			l.flows = append(l.flows, body)
			reply(w, 201, body)
		case i < 0:
			reply(w, 404, map[string]any{"detail": "Flow not found"})
		case r.Method == "GET":
			reply(w, 200, l.flows[i])
		case r.Method == "PATCH":
			maps.Copy(l.flows[i], body)
			reply(w, 200, l.flows[i])
		}
	case strings.HasPrefix(path, "/api/v1/variables/"):
		if !slices.Contains(l.keys, r.Header.Get("x-api-key")) {
			reply(w, 403, map[string]any{"detail": "An API key must be passed as query or header"})
			return
		}
		id := strings.TrimPrefix(path, "/api/v1/variables/")
		switch r.Method {
		case "GET":
			list := []map[string]any{}
			for _, v := range l.vars {
				list = append(list, map[string]any{"id": v.ID, "name": v.Name, "type": v.Type}) // no value
			}
			reply(w, 200, list)
		case "POST":
			if slices.ContainsFunc(l.vars, func(v Var) bool { return v.Name == str("name") }) {
				reply(w, 400, map[string]any{"detail": "Variable name already exists"})
				return
			}
			l.n++
			v := Var{ID: fmt.Sprintf("var%d", l.n), Name: str("name"), Type: str("type"), Value: str("value")}
			l.vars = append(l.vars, v)
			reply(w, 201, map[string]any{"id": v.ID, "name": v.Name})
		case "PATCH":
			i := slices.IndexFunc(l.vars, func(v Var) bool { return v.ID == id })
			if i < 0 || str("id") != id {
				reply(w, 404, map[string]any{"detail": "Variable not found"})
				return
			}
			l.vars[i].Value = str("value")
			reply(w, 200, map[string]any{"id": id})
		case "DELETE":
			i := slices.IndexFunc(l.vars, func(v Var) bool { return v.ID == id })
			if i < 0 {
				reply(w, 404, map[string]any{"detail": "Variable not found"})
				return
			}
			l.vars = slices.Delete(l.vars, i, i+1)
			w.WriteHeader(204)
		}
	default:
		reply(w, 404, map[string]any{"detail": "Not Found"})
	}
}
