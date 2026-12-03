package apps

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path"
	"slices"
	"strings"
	"syscall"
)

// What kingo undo brings back into the apps (plan of step 4, part 4g): a
// database from a backup, or a database anew (the beginning), or one
// workflow or flow.

// Restore puts the database db ("n8n", "langflow", "classroom") back as the
// dump in parts holds it: the dump, then more of it (n8n's executions).
// Without parts, db starts anew, as at the course's start: n8n and
// Langflow empty, classroom with the course's data. A new database is
// filled first, so that a dump that does not go back leaves the one there
// is; then the app of db stops, the new database takes the old one's
// place in one step, which Ctrl-C does not cut, and the app starts again,
// and kingo sets it up as at each start. The app's volume stays: n8n and
// Langflow keep there the keys that lock their credentials and variables
// (Skizze, Runde 9: "N8N_ENCRYPTION_KEY … bleibt").
func (m *Manager) Restore(ctx context.Context, c Course, db string, parts ...io.Reader) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return err
	}
	app, isApp := Lookup(db)
	tmp, old := db+"_kingo_back", db+"_kingo_old"
	create := "CREATE DATABASE " + quoteIdent(tmp)
	if isApp {
		create += " OWNER " + quoteIdent(db) // as initSQL makes it
	}
	// each -c in a transaction of its own: DROP DATABASE runs in none with others
	if _, err := m.psql(ctx, c, "postgres", nil, "-c", dropSQL(tmp), "-c", dropSQL(old), "-c", create); err != nil {
		return err
	}
	if !isApp && len(parts) == 0 { // classroom anew: with the course's data
		if err := m.loadCourseData(ctx, c, tmp); err != nil {
			return fmt.Errorf("the course data did not load, so classroom stays as it was: %w", err)
		}
	}
	logs := c.database(db).Logs
	for _, part := range parts {
		if _, err := m.psql(ctx, c, tmp, notValid(part, logs)); err != nil {
			m.dropDatabase(ctx, c, tmp)
			return fmt.Errorf("it did not go back into PostgreSQL, so it stays as it was: %w", err)
		}
	}
	if isApp {
		// what kingo put into the app is as the backup had it: all again,
		// also if kingo stops before it set the app up (code review of 4g)
		sec.forget(app.Name)
		if err := SaveSecrets(m.Secrets, sec); err != nil {
			m.dropDatabase(ctx, c, tmp)
			return err
		}
	}
	stopped, err := m.shield(ctx, func(ctx context.Context, m *Manager) error {
		if isApp {
			if _, err := output(ctx, m.Podman, nil, "stop", "-t", "10", c.Container(db)); err != nil {
				m.dropDatabase(ctx, c, tmp)
				return err
			}
		}
		err := m.swap(ctx, c, db, tmp, old)
		if err != nil {
			m.dropDatabase(ctx, c, tmp)
			err = fmt.Errorf("it did not go back into PostgreSQL, so it stays as it was: %w", err)
		} else {
			m.dropDatabase(ctx, c, old) // a failure leaves it to the next Restore
			// the rights on the database and in it, as at each start
			err = m.roles(ctx, c, sec)
		}
		if isApp { // also when the database stayed as it was
			serr := m.filesForApps(c) // as before each start
			if serr == nil {
				_, serr = output(ctx, m.Podman, nil, "start", c.Container(db))
			}
			if serr != nil {
				err = errors.Join(err, serr)
			}
		}
		return err
	})
	switch {
	case err != nil:
		return err
	case stopped && isApp:
		return fmt.Errorf("Ctrl-C stopped kingo once the database was back; to set %s up again: kingo up", app.Label)
	case stopped:
		return errors.New("Ctrl-C stopped kingo once the database was back")
	case !isApp:
		return nil
	}
	if err := m.waitFor(ctx, c, []App{app}, false); err != nil {
		return err
	}
	return m.setUpApp(ctx, c, app, &sec)
}

// swap puts the database tmp in the place of db in one transaction, so
// that db is always there; db is old then. classroom stays open to n8n and
// the agent while it runs: their sessions go first, and RENAME waits up to
// 5 seconds until they are gone.
func (m *Manager) swap(ctx context.Context, c Course, db, tmp, old string) error {
	had, err := m.hasDatabase(ctx, c, db)
	if err != nil {
		return err
	}
	sql := ""
	if had {
		sql = "SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname = " + quoteLiteral(db) + " AND pid <> pg_backend_pid(); " +
			"ALTER DATABASE " + quoteIdent(db) + " RENAME TO " + quoteIdent(old) + "; "
	}
	sql += "ALTER DATABASE " + quoteIdent(tmp) + " RENAME TO " + quoteIdent(db)
	_, err = m.psql(ctx, c, "postgres", nil, "-c", sql)
	return err
}

// shield runs fn to its end also when the student presses Ctrl-C, with a
// Podman that Ctrl-C does not reach; stopped says whether they pressed it.
func (m *Manager) shield(ctx context.Context, fn func(context.Context, *Manager) error) (stopped bool, err error) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	err = fn(context.WithoutCancel(ctx), m.Alone())
	select {
	case <-sigs:
		return true, err
	default:
		return false, err
	}
}

// notValid passes the dump r on, with each foreign key into a table whose
// rows the backup left out (logs: patterns of tables) made NOT VALID: rows
// of other tables may point to rows that are not in it, as n8n's
// evaluations point to their executions (code review of 4g). New rows are
// checked all the same.
func notValid(r io.Reader, logs []string) io.Reader {
	if len(logs) == 0 {
		return r
	}
	return &fkReader{r: bufio.NewReader(r), logs: logs}
}

type fkReader struct {
	r      *bufio.Reader
	logs   []string
	inCopy bool // between COPY … FROM stdin; and \.
	buf    []byte
	err    error
}

func (f *fkReader) Read(p []byte) (int, error) {
	for len(f.buf) == 0 {
		if f.err != nil {
			return 0, f.err
		}
		var line string
		line, f.err = f.r.ReadString('\n')
		f.buf = []byte(f.line(line))
	}
	n := copy(p, f.buf)
	f.buf = f.buf[n:]
	return n, nil
}

// line is the line of pg_dump's SQL as it goes on: "    ADD CONSTRAINT x
// FOREIGN KEY (y) REFERENCES public.execution_entity(id) …;" ends in NOT
// VALID.
func (f *fkReader) line(line string) string {
	switch {
	case f.inCopy:
		f.inCopy = line != "\\.\n"
		return line
	case strings.HasPrefix(line, "COPY ") && strings.HasSuffix(line, " FROM stdin;\n"):
		f.inCopy = true
		return line
	}
	rest, ok := strings.CutPrefix(line, "    ADD CONSTRAINT ")
	if !ok || !strings.Contains(rest, " FOREIGN KEY ") || !strings.HasSuffix(line, ";\n") {
		return line
	}
	_, ref, _ := strings.Cut(rest, " REFERENCES ")
	table, _, _ := strings.Cut(ref, "(")
	if i := strings.LastIndex(table, "."); i >= 0 {
		table = table[i+1:]
	}
	table = strings.Trim(table, `"`)
	for _, pattern := range f.logs {
		if ok, _ := path.Match(pattern, table); ok {
			return strings.TrimSuffix(line, ";\n") + " NOT VALID;\n"
		}
	}
	return line
}

// ownCredentials gives each credential that a node of the workflow raw
// names the ID it has in this n8n, found by its name and type, if the ID
// it names is not there: a workflow from another laptop (a packed file, a
// course's template) or from before n8n started anew names other IDs
// (Skizze: "Credentials über den Namen").
func ownCredentials(raw []byte, have []n8nListed) ([]byte, error) {
	var w map[string]any
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	changed := false
	nodes, _ := w["nodes"].([]any)
	for _, n := range nodes {
		node, _ := n.(map[string]any)
		creds, _ := node["credentials"].(map[string]any)
		for kind, v := range creds {
			ref, _ := v.(map[string]any)
			if ref == nil || slices.ContainsFunc(have, func(h n8nListed) bool { return h.ID == ref["id"] && h.Type == kind }) {
				continue
			}
			if i := slices.IndexFunc(have, func(h n8nListed) bool { return h.Name == ref["name"] && h.Type == kind }); i >= 0 {
				ref["id"], changed = have[i].ID, true
			}
		}
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(w)
}

// readItem reads a workflow or flow of a backup, as the app's API gave it.
func readItem(r io.Reader) ([]byte, error) { return io.ReadAll(io.LimitReader(r, MaxItems)) }

// PutItem puts the workflow or flow r gives, as its app's API gave it,
// back into the app app (see PutItems).
func (m *Manager) PutItem(ctx context.Context, c Course, app string, r io.Reader) error {
	raw, err := readItem(r)
	if err != nil {
		return err
	}
	return m.PutItems(ctx, c, app, [][]byte{raw})
}

// PutItems puts the workflows or flows raws, as the app's API gave them,
// back into the app app: n8n's with one import (see PutWorkflows),
// Langflow's one by one (PutFlow). What it could not put, its error says,
// by ID; the rest goes in.
func (m *Manager) PutItems(ctx context.Context, c Course, app string, raws [][]byte) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	if app != "langflow" {
		return m.PutWorkflows(ctx, c, raws)
	}
	var errs []error
	for _, raw := range raws {
		errs = append(errs, m.PutFlow(ctx, c, bytes.NewReader(raw)))
	}
	return errors.Join(errs...)
}

// PutWorkflow puts the workflow r gives, as n8n's API gave it, back into
// n8n (see PutWorkflows).
func (m *Manager) PutWorkflow(ctx context.Context, c Course, r io.Reader) error {
	raw, err := readItem(r)
	if err != nil {
		return err
	}
	return m.PutWorkflows(ctx, c, [][]byte{raw})
}

// PutWorkflows puts the workflows raws, as n8n's API gave them, back into
// n8n with their IDs: in place of the ones with those IDs, or anew. n8n's
// own import keeps the IDs (probe 2 of step 4) and takes a list of them in
// one file, as its export writes it: one start of n8n's command line,
// which takes seconds, for all of them (code review of step 4). It leaves
// them inactive, so kingo activates those that were active. A file that
// is damaged stays out; its error names it.
func (m *Manager) PutWorkflows(ctx context.Context, c Course, raws [][]byte) error {
	type workflow struct {
		ID     string `json:"id"`
		Active bool   `json:"active"`
	}
	var ws []workflow
	var good [][]byte
	var errs []error
	for _, raw := range raws {
		var w workflow
		if err := json.Unmarshal(raw, &w); err != nil || !safeID(w.ID) {
			errs = append(errs, errors.New("the backup's file of the workflow is damaged"))
			continue
		}
		ws, good = append(ws, w), append(good, raw)
	}
	if len(good) == 0 {
		return errors.Join(errs...)
	}
	key, err := m.itemAPI(c, "n8n")
	if err != nil {
		return err
	}
	have, err := n8nCredentialList(ctx, key)
	if err != nil {
		return err
	}
	for i, raw := range good {
		if good[i], err = ownCredentials(raw, have); err != nil {
			return fmt.Errorf("the workflow %s: the backup's file is damaged", ws[i].ID)
		}
		// the running n8n does not see the import: the triggers of the
		// workflow there now go first (code review of 4g)
		if err := key.do(ctx, "POST", "/api/v1/workflows/"+ws[i].ID+"/deactivate", nil, nil); err != nil && status(err) != http.StatusNotFound {
			return err
		}
	}
	list := slices.Concat([]byte("["), bytes.Join(good, []byte(",")), []byte("]"))
	_, err = output(ctx, m.Podman, bytes.NewReader(list), "exec", "-i", c.Container("n8n"), "sh", "-c",
		`f=$(mktemp) && cat >"$f" && n8n import:workflow --input="$f"; r=$?; rm -f "$f"; exit $r`)
	if err != nil {
		return err
	}
	for _, w := range ws {
		if w.Active {
			if err := key.do(ctx, "POST", "/api/v1/workflows/"+w.ID+"/activate", nil, nil); err != nil {
				errs = append(errs, fmt.Errorf("the workflow %s: %w", w.ID, err))
			}
		}
	}
	return errors.Join(errs...)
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
	key, err := m.itemAPI(c, "langflow")
	if err != nil {
		return err
	}
	err = key.do(ctx, "GET", itemPath("langflow", id), nil, nil)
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
