package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// What kingo undo brings back into the apps (plan of step 4, part 4g): a
// database from a backup, or a database anew (the beginning), or one
// workflow or flow.

// Restore puts the database db ("n8n", "langflow", "classroom") back as the
// dump in parts holds it: the dump, then more of it (n8n's executions).
// Without parts, db starts anew, as at the course's start: n8n and
// Langflow empty, classroom with the course's data. A new database is filled first, so
// that a dump that does not go back leaves the one there is; then the app
// of db stops, the new database takes the old one's place, and the app
// starts again, and kingo sets it up as at each start. The app's volume
// stays: n8n and Langflow keep there the keys that lock their credentials
// and variables (Skizze, Runde 9: "N8N_ENCRYPTION_KEY … bleibt").
func (m *Manager) Restore(ctx context.Context, c Course, db string, parts ...io.Reader) error {
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	app, isApp := Lookup(db)
	tmp := db + "_kingo_back"
	if err := m.dropDatabase(ctx, c, tmp); err != nil {
		return err
	}
	create := "CREATE DATABASE " + quoteIdent(tmp)
	if isApp {
		create += " OWNER " + quoteIdent(db) // as initSQL makes it
	}
	if _, err := m.psql(ctx, c, "postgres", nil, "-c", create); err != nil {
		return err
	}
	for _, part := range parts {
		if _, err := m.psql(ctx, c, tmp, part); err != nil {
			m.dropDatabase(ctx, c, tmp)
			return fmt.Errorf("it did not go back into PostgreSQL, so it stays as it was: %w", err)
		}
	}
	if isApp {
		if _, err := output(ctx, m.Podman, nil, "stop", "-t", "10", c.Container(db)); err != nil {
			m.dropDatabase(ctx, c, tmp)
			return err
		}
	}
	// each -c in a transaction of its own: DROP DATABASE runs in none with others
	if _, err := m.psql(ctx, c, "postgres", nil, "-c", dropSQL(db), "-c", "ALTER DATABASE "+quoteIdent(tmp)+" RENAME TO "+quoteIdent(db)); err != nil {
		return err
	}
	// the rights on the database and in it, as at each start
	if err := m.roles(ctx, c, sec); err != nil {
		return err
	}
	if !isApp {
		if len(parts) == 0 { // classroom anew
			return m.loadCourseData(ctx, c)
		}
		return nil
	}
	if _, err := output(ctx, m.Podman, nil, "start", c.Container(db)); err != nil {
		return err
	}
	if err := m.waitFor(ctx, c, []App{app}, false); err != nil {
		return err
	}
	// what kingo put into the app is as the backup had it: all again
	sec.forget(app.Name)
	return m.setUpApp(ctx, c, app, &sec)
}

// readItem reads a workflow or flow of a backup, as the app's API gave it.
func readItem(r io.Reader) ([]byte, error) { return io.ReadAll(io.LimitReader(r, backupRead)) }

// PutWorkflow puts the workflow r gives, as n8n's API gave it, back into
// n8n with its ID: in place of the one with that ID, or anew. n8n's own
// import keeps the ID (probe 2 of step 4); it leaves the workflow
// inactive, so kingo activates one that was active.
func (m *Manager) PutWorkflow(ctx context.Context, c Course, r io.Reader) error {
	raw, err := readItem(r)
	if err != nil {
		return err
	}
	var w struct {
		ID     string `json:"id"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(raw, &w); err != nil || !safeID(w.ID) {
		return errors.New("the backup's file of the workflow is damaged")
	}
	_, err = output(ctx, m.Podman, bytes.NewReader(raw), "exec", "-i", c.Container("n8n"), "sh", "-c",
		`f=$(mktemp) && cat >"$f" && n8n import:workflow --input="$f"; r=$?; rm -f "$f"; exit $r`)
	if err != nil || !w.Active {
		return err
	}
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	return m.n8nKingo(c, sec).do(ctx, "POST", "/api/v1/workflows/"+w.ID+"/activate", nil, nil)
}

// flowFields are what kingo puts back of a flow that is there: what the
// student made, not where it lies or whose it is.
var flowFields = []string{"name", "description", "data", "icon", "icon_bg_color", "gradient", "endpoint_name", "locked", "tags"}

// PutFlow puts the flow r gives, as Langflow's API gave it, back into
// Langflow with its ID: in place of the one with that ID, or anew (probe 3
// of step 4: a flow keeps its ID through POST /flows/), in its folder if
// that is still there, else in the first.
func (m *Manager) PutFlow(ctx context.Context, c Course, r io.Reader) error {
	raw, err := readItem(r)
	if err != nil {
		return err
	}
	var f map[string]any
	err = json.Unmarshal(raw, &f)
	id, _ := f["id"].(string) // f may be nil: no id then
	if err != nil || !safeID(id) {
		return errors.New("the backup's file of the flow is damaged")
	}
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	key := m.langflowKingo(c, sec)
	key.limit = backupRead
	err = key.do(ctx, "GET", "/api/v1/flows/"+id, nil, nil)
	switch {
	case err == nil:
		patch := map[string]any{}
		for _, k := range flowFields {
			if v, ok := f[k]; ok {
				patch[k] = v
			}
		}
		return key.do(ctx, "PATCH", "/api/v1/flows/"+id, patch, nil)
	case status(err) != http.StatusNotFound:
		return err
	}
	delete(f, "user_id")
	err = key.do(ctx, "POST", "/api/v1/flows/", f, nil)
	if _, ok := f["folder_id"]; ok && status(err)/100 == 4 {
		delete(f, "folder_id") // its folder is gone
		err = key.do(ctx, "POST", "/api/v1/flows/", f, nil)
	}
	return err
}
