package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// What kingo undo brings back into the apps (plan of step 4, part 4g): a
// database from a backup, or a database anew (the beginning), or one
// workflow or flow.

// Restore puts the database db ("n8n", "langflow", "classroom") back as the
// dump in parts holds it: the dump, then more of it (n8n's executions).
// Without parts, db starts anew, empty. A new database is filled first, so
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
	if _, err := m.psql(ctx, c, "postgres", nil, "-c", "DROP DATABASE IF EXISTS "+quoteIdent(db)+" WITH (FORCE)",
		"-c", "ALTER DATABASE "+quoteIdent(tmp)+" RENAME TO "+quoteIdent(db)); err != nil {
		return err
	}
	// the rights on the database and in it, as at each start
	if err := m.roles(ctx, c, sec); err != nil {
		return err
	}
	if !isApp {
		return nil
	}
	if _, err := output(ctx, m.Podman, nil, "start", c.Container(db)); err != nil {
		return err
	}
	if err := m.waitFor(ctx, c, []App{app}, false); err != nil {
		return err
	}
	// what kingo put into the app is as the backup had it: all again
	for slot := range sec.Sums {
		if strings.HasPrefix(slot, db+" ") {
			delete(sec.Sums, slot)
		}
	}
	return m.setUpApp(ctx, c, app, &sec)
}

// StartAnew starts part of the course's apps anew, as at the course's
// start: "n8n" or "langflow" with an empty database, which kingo then sets
// up; "course-data": classroom with the course's data alone.
func (m *Manager) StartAnew(ctx context.Context, c Course, part string) error {
	if part != "course-data" {
		return m.Restore(ctx, c, part)
	}
	if err := m.Restore(ctx, c, "classroom"); err != nil {
		return err
	}
	return m.loadCourseData(ctx, c)
}

// PutWorkflow puts the workflow raw, as n8n's API gave it, back into n8n
// with its ID: in place of the one with that ID, or anew. n8n's own import
// keeps the ID (probe 2 of step 4); it leaves the workflow inactive, so
// kingo activates one that was active.
func (m *Manager) PutWorkflow(ctx context.Context, c Course, raw []byte) error {
	var w struct {
		ID     string `json:"id"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(raw, &w); err != nil || !safeID(w.ID) {
		return errors.New("the backup's file of the workflow is damaged")
	}
	_, err := output(ctx, m.Podman, bytes.NewReader(raw), "exec", "-i", c.Container("n8n"), "sh", "-c",
		`f=$(mktemp) && cat >"$f" && n8n import:workflow --input="$f"; r=$?; rm -f "$f"; exit $r`)
	if err != nil || !w.Active {
		return err
	}
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	return m.n8nAPI(c, headers("X-N8N-API-KEY", sec.N8n.KingoKey)).do(ctx, "POST", "/api/v1/workflows/"+w.ID+"/activate", nil, nil)
}

// flowFields are what kingo puts back of a flow that is there: what the
// student made, not where it lies or whose it is.
var flowFields = []string{"name", "description", "data", "icon", "icon_bg_color", "gradient", "endpoint_name", "locked", "tags"}

// PutFlow puts the flow raw, as Langflow's API gave it, back into Langflow
// with its ID: in place of the one with that ID, or anew (probe 3 of step
// 4: a flow keeps its ID through POST /flows/), in its folder if that is
// still there, else in the first.
func (m *Manager) PutFlow(ctx context.Context, c Course, raw []byte) error {
	var f map[string]any
	if err := json.Unmarshal(raw, &f); err != nil {
		return errors.New("the backup's file of the flow is damaged")
	}
	id, _ := f["id"].(string)
	if !safeID(id) {
		return errors.New("the backup's file of the flow is damaged")
	}
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	key := m.langflowAPI(c, headers("X-Api-Key", sec.Langflow.APIKey))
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
	if _, ok := f["folder_id"]; ok && err != nil && status(err)/100 >= 4 {
		delete(f, "folder_id") // its folder is gone
		err = key.do(ctx, "POST", "/api/v1/flows/", f, nil)
	}
	return err
}

// Has reports whether the course has the database db: classroom always,
// n8n and langflow with their app.
func (c Course) Has(db string) bool { return db == "classroom" || slices.Contains(c.On, db) }
