package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sync"
)

// Database is a database in the course's PostgreSQL, as a backup takes it.
type Database struct {
	Name string // "n8n"
	// Logs are the tables whose rows a backup leaves out: the executions
	// and logs (Skizze, "Daten und Sicherungen"; in Frank's pod 99 % of
	// n8n's dump were execution_data, and most of Langflow's vertex_build
	// and transaction).
	Logs []string
	// Noise are the tables the app writes by itself, without the student:
	// they alone do not make a backup another.
	Noise []string
}

// database is the database name of the course, as a backup takes it.
func (c Course) database(name string) Database {
	for _, d := range c.Databases() {
		if d.Name == name {
			return d
		}
	}
	return Database{Name: name}
}

// ExecutionTables are n8n's executions, which a backup takes only when the
// student asks (Skizze: "Executions nur mit --executions").
const ExecutionTables = "execution*"

// Databases are the databases of the course's apps, and classroom, the
// course's: what a backup holds.
func (c Course) Databases() []Database {
	out := []Database{{Name: "classroom"}}
	for _, a := range c.Apps() {
		switch a.Name {
		case "n8n":
			out = append(out, Database{Name: "n8n",
				Logs: []string{ExecutionTables, "insights_raw", "insights_by_period"},
				// what n8n 2.47.7 wrote by itself between two backups (CI
				// run 46858599710): the account's updatedAt, its own trusted
				// source's timestamp
				Noise: []string{"workflow_statistics", "processed_data", "invalid_auth_token", "user", "trusted_source"}})
		case "langflow":
			out = append(out, Database{Name: "langflow",
				Logs: []string{"vertex_build", "transaction"},
				// Langflow 1.13.2 (CI runs 46858599710, 46860816784): its
				// key's last use, its scheduler's leases, and its examples,
				// which it makes anew at each start, with new IDs; they
				// belong to no user. A flow's time alone does not count.
				Noise: []string{"apikey", "user", "trigger_lease", `flow.user_id=\N`, "flow.updated_at"}})
		}
	}
	return out
}

// Dump writes the database db as pg_dump does, in plain SQL, to w; with
// the arguments args for pg_dump ("--exclude-table-data=…"). begun is
// called once pg_dump has written something: from then on its snapshot
// holds, and what changes later is not in the dump (PostgreSQL Docs,
// pg_dump: "consistent backups even if the database is being used
// concurrently"). So the agent may start then.
func (m *Manager) Dump(ctx context.Context, c Course, db string, args []string, w io.Writer, begun func()) error {
	var errOut bytes.Buffer
	cmd := append([]string{"exec", c.Container("postgres"), "pg_dump", "-U", "kingo", "-d", db}, args...)
	if err := m.Podman.Run(ctx, nil, &first{w: w, begun: begun}, &errOut, cmd...); err != nil {
		return &PodmanError{Args: cmd, Said: lastWords(errOut.String()), Err: err}
	}
	return nil
}

// first calls begun at the first bytes written to it.
type first struct {
	w     io.Writer
	once  sync.Once
	begun func()
}

func (f *first) Write(p []byte) (int, error) {
	if len(p) > 0 && f.begun != nil {
		f.once.Do(f.begun)
	}
	return f.w.Write(p)
}

// Running are the course's apps that run now, by name.
func (m *Manager) Running(ctx context.Context, c Course) (map[string]bool, error) {
	if down, err := m.machineState(ctx); err != nil || down != "" {
		return nil, err
	}
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, a := range c.Apps() {
		if k := find(list, c.Container(a.Name)); k != nil && k.State == "running" {
			out[a.Name] = true
		}
	}
	return out, nil
}

// backupRead is how much of an app's answer a backup reads: all the
// workflows or flows, with their pinned data.
const backupRead = 512 << 20

// Workflows are n8n's workflows as its API gives them, by ID.
func (m *Manager) Workflows(ctx context.Context, c Course) (map[string][]byte, error) {
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return nil, err
	}
	key := m.n8nKingo(c, sec)
	key.limit = backupRead
	out := map[string][]byte{}
	cursor := ""
	for {
		var page struct {
			Data       []json.RawMessage `json:"data"`
			NextCursor string            `json:"nextCursor"`
		}
		path := "/api/v1/workflows?limit=50"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		if err := key.do(ctx, "GET", path, nil, &page); err != nil {
			return nil, err
		}
		if err := byID(out, page.Data); err != nil {
			return nil, fmt.Errorf("n8n's workflows: %w", err)
		}
		if page.NextCursor == "" || len(page.Data) == 0 {
			return out, nil
		}
		cursor = page.NextCursor
	}
}

// Flows are the student's flows and components in Langflow, as its API
// gives them, by ID; without Langflow's examples.
func (m *Manager) Flows(ctx context.Context, c Course) (map[string][]byte, error) {
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return nil, err
	}
	key := m.langflowKingo(c, sec)
	key.limit = backupRead
	var list []json.RawMessage
	if err := key.do(ctx, "GET", "/api/v1/flows/?get_all=true&remove_example_flows=true", nil, &list); err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	if err := byID(out, list); err != nil {
		return nil, fmt.Errorf("Langflow's flows: %w", err)
	}
	return out, nil
}

// byID puts each object of list into out by its "id".
func byID(out map[string][]byte, list []json.RawMessage) error {
	for _, raw := range list {
		var o struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return err
		}
		if !safeID(o.ID) {
			return fmt.Errorf("an object with the ID %q", o.ID)
		}
		out[o.ID] = raw
	}
	return nil
}

// safeID reports whether id may name a file: letters, digits, - and _.
func safeID(id string) bool {
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return id != "" && len(id) <= 64
}
