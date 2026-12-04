package apps

// Jupyter, for the course's optimization (plan of step 6, part 6f):
// notebooks in Python and Julia, in the project's notebooks/, with a token
// of its own. jupyter-mcp runs inside it (images/jupyter): the agent works
// in the same notebooks at /mcp, with the same token. Jupyter gets the role
// agent of PostgreSQL, not student: through jupyter-mcp the agent runs code
// there, outside its sandbox, and so its rights stay its own (read
// classroom, build only in the schema project). No key for models.
func init() {
	appHooks["jupyter"] = hooks{
		env: func(r runCtx) map[string]string {
			env := classroomEnv(r.c, "agent", r.sec.Postgres.Agent)
			// Jupyter Server takes its token from JUPYTER_TOKEN
			env["JUPYTER_TOKEN"] = r.sec.Get("jupyter", "token")
			return env
		},
		agent: func(c Course, a App, sec Secrets) map[string]string {
			token := sec.Get("jupyter", "token")
			if token == "" {
				return nil
			}
			return map[string]string{"JUPYTER_URL": c.LocalURL(a), "JUPYTER_TOKEN": token}
		},
		// jupyter-mcp-server's extension: "Jupyter's identity provider still
		// authenticates the incoming MCP request" (its docs)
		mcp: struct{ path, tokenVar string }{"/mcp", "JUPYTER_TOKEN"},
		login: func(sec Secrets) [][2]string {
			if token := sec.Get("jupyter", "token"); token != "" {
				return [][2]string{{"Token", token}}
			}
			return nil
		},
		// logged in already (Jupyter's ?token=)
		open: func(sec Secrets) string { return "/lab?token=" + sec.Get("jupyter", "token") },
	}
}
