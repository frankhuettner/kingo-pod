package apps

import (
	"context"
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
	// setUp makes what the app needs once it answers, and notes in the
	// secrets file at once what it made (save).
	setUp func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error
	// agent is what the agent gets of the app, as variables of its
	// environment; nil or none: nothing, and its sandbox does not open the
	// app's port.
	agent func(c Course, a App, sec Secrets) map[string]string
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
	}
	return out
}
