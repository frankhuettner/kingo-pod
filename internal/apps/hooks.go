package apps

import (
	"context"
	"fmt"
	"io"
	"maps"
)

// hooks are what an app needs beyond its row in the table. Each app's own
// file fills them (postgres.go, n8n.go, langflow.go), so that a new app
// brings a row and a file, not a case in every switch (plan of step 6,
// part 6-0). Not a field of App: setUp reads the table, and Go refuses a
// table that holds what reads it.
type hooks struct {
	// env is the app's environment, besides TZ.
	env func(r runCtx) map[string]string
	// files are files the app reads, by their place in its container, with
	// what they hold: kingo-pod writes them beside the secrets file before
	// each start and mounts each read-only.
	files func(r runCtx) map[string]string
	// setUp makes what the app needs once it answers, and notes in the
	// secrets file at once what it made (save).
	setUp func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error
	// agent is what the agent gets of the app, as variables of its
	// environment; nil or none: nothing, and its sandbox does not open the
	// app's port.
	agent func(c Course, a App, sec Secrets) map[string]string
	// credentials and variables are what the app gives n8n and Langflow,
	// beside the project's keys: the way to it (Qdrant, part 6d).
	credentials func(c Course, sec Secrets) []n8nCredential
	variables   func(c Course, sec Secrets) []langflowVariable
	// snapshots keep the data of an app without a database of its own in
	// a backup, and put it back (Qdrant's collections).
	snapshots *snapshots
	// login is how the student logs in to the app in the browser, as
	// pairs such as {"Email", …}; none: not yet, before kp up.
	login func(sec Secrets) [][2]string
	// reset gives the app a new login, after kp apps asked.
	reset *reset
	// open is where kp apps opens the app, logged in: path and query;
	// nil: App.Page.
	open func(sec Secrets) string
	// mcp is the app's MCP server for the agent: its path on the app's
	// port, and the variable of the agent's environment that holds the
	// token it sends as Bearer; "": none.
	mcp struct{ path, tokenVar string }
}

// MCP is an MCP server of an app for the agent, as Claude Code and OpenCode
// are told of it: the variable's name, never the token itself.
type MCP struct {
	URL      string // "http://127.0.0.1:10916/mcp"
	TokenVar string // "JUPYTER_TOKEN"
}

// OpenPage is where kp apps opens the app a, logged in with sec.
func OpenPage(a App, sec Secrets) string {
	if h := appHooks[a.Name].open; h != nil {
		return h(sec)
	}
	return a.Page
}

// snapshots are how a backup keeps an app's data, and kp undo puts it
// back.
type snapshots struct {
	// backUp: put(name, sum, write) for each thing, as the app gives it;
	// put skips write when the newest backup has that sum already.
	backUp func(ctx context.Context, m *Manager, c Course, sec Secrets, put func(name, sum string, write func(io.Writer) error) error) error
	// restore: files are the things of a backup by name, as files on this
	// laptop; none: the app starts empty.
	restore func(ctx context.Context, m *Manager, c Course, sec Secrets, files map[string]string) error
}

// reset is how kp apps gives an app a new login: the question, the line
// under it, and what it does; postgres: the new password goes straight
// into the app's database, so PostgreSQL must run (n8n, Metabase).
type reset struct {
	ask, say string
	do       func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error
	postgres bool
}

// ResetQuestion is what kp apps asks before it gives the app called name a
// new login; ok: the app can have one.
func ResetQuestion(name string) (ask, say string, ok bool) {
	r := appHooks[name].reset
	if r == nil {
		return "", "", false
	}
	return r.ask, r.say, true
}

// ResetLogin gives the app called name a new login, and returns it as
// Login does.
func (m *Manager) ResetLogin(ctx context.Context, c Course, name string) ([][2]string, error) {
	release, err := m.Hold()
	if err != nil {
		return nil, err
	}
	defer release()
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return nil, err
	}
	r := appHooks[name].reset
	if r == nil {
		return nil, fmt.Errorf("kingo-pod cannot give %s a new login", name)
	}
	if r.postgres {
		if err := m.postgresRuns(ctx, c); err != nil {
			return nil, err
		}
	}
	if err := r.do(ctx, m, c, &sec, func() error { return SaveSecrets(m.Secrets, sec) }); err != nil {
		return nil, err
	}
	if sec, err = LoadSecrets(m.Secrets); err != nil { // as the reset left it
		return nil, err
	}
	login, _ := Login(name, sec)
	return login, nil
}

// runCtx is what an app's environment depends on: only these, so that a
// container stays as it is while its own app does not change (plan of
// step 6).
type runCtx struct {
	m   *Manager
	c   Course
	a   App
	sec Secrets
}

// appHooks are the apps' hooks, by name.
var appHooks = map[string]hooks{}

// Access is the agent's way to the course's apps: the variables kingo sets
// in its environment, and the ports on the laptop its sandbox opens.
type Access struct {
	Env   map[string]string
	Ports []int
	MCP   map[string]MCP // by name: "jupyter"
}

// AgentAccess is the agent's way to the apps of c, with the secrets sec.
func AgentAccess(c Course, sec Secrets) Access {
	out := Access{Env: map[string]string{}}
	for _, a := range c.Apps() {
		h := appHooks[a.Name]
		if h.agent == nil {
			continue
		}
		env := h.agent(c, a, sec)
		if len(env) == 0 {
			continue
		}
		maps.Copy(out.Env, env)
		if p := c.HostPort(a); p > 0 {
			out.Ports = append(out.Ports, p)
		}
		if m := h.mcp; m.path != "" {
			if out.MCP == nil {
				out.MCP = map[string]MCP{}
			}
			out.MCP[a.Name] = MCP{URL: c.LocalURL(a) + m.path, TokenVar: m.tokenVar}
		}
	}
	return out
}

// Snapshots are the apps of c that keep their data in a backup as
// snapshots, not as a database: Qdrant.
func (c Course) Snapshots() []App {
	var out []App
	for _, a := range c.Apps() {
		if appHooks[a.Name].snapshots != nil {
			out = append(out, a)
		}
	}
	return out
}

// HasSnapshots reports whether the app called name keeps its data in a
// backup as snapshots.
func HasSnapshots(name string) bool { return appHooks[name].snapshots != nil }

// BackUp keeps the data of the app called name in a backup, as hooks.backUp
// says.
func (m *Manager) BackUp(ctx context.Context, c Course, name string, put func(name, sum string, write func(io.Writer) error) error) error {
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	return appHooks[name].snapshots.backUp(ctx, m, c, sec, put)
}

// RestoreSnapshots puts the data of the app called name back, as
// hooks.restore says; files nil: the app starts empty.
func (m *Manager) RestoreSnapshots(ctx context.Context, c Course, name string, files map[string]string) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	return appHooks[name].snapshots.restore(ctx, m, c, sec, files)
}

// Login is how the student logs in to the app called name, as kp apps
// shows it: pairs of what and its value, none before kp up made them;
// has: the app has a login at all.
func Login(name string, sec Secrets) (pairs [][2]string, has bool) {
	h := appHooks[name].login
	if h == nil {
		return nil, false
	}
	return h(sec), true
}
