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
			return fmt.Errorf("the database %s did not go back into PostgreSQL, so it stays as it was: %w", db, err)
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
			a, _ := Lookup(db)
			if _, err := output(ctx, m.Podman, nil, "stop", "-t", a.wait(), c.Container(db)); err != nil {
				m.dropDatabase(ctx, c, tmp)
				return err
			}
		}
		err := m.swap(ctx, c, db, tmp, old)
		if err != nil {
			m.dropDatabase(ctx, c, tmp)
			err = fmt.Errorf("the database %s did not go back into PostgreSQL, so it stays as it was: %w", db, err)
		} else {
			m.dropDatabase(ctx, c, old) // a failure leaves it to the next Restore
			// the rights on the database and in it, as at each start
			err = m.roles(ctx, c, sec)
			if db == "classroom" {
				// the apps that live in classroom: all again, as for an
				// app's own database (Mail's tables, its roles and the
				// agent's rights, part 6g)
				for _, a := range c.Apps() {
					if err == nil && len(a.Classroom) > 0 {
						sec.forget(a.Name)
						err = m.setUpApp(ctx, c, a, &sec)
					}
				}
			}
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
		return fmt.Errorf("Ctrl-C stopped kingo-pod after the database was back. To set up %s again, run: kp up", app.Label)
	case stopped:
		return errors.New("Ctrl-C stopped kingo-pod after the database was back")
	case !isApp:
		return nil
	}
	if err := m.waitFor(ctx, c, []App{app}, false); err != nil {
		return err
	}
	if err := m.setUpApp(ctx, c, app, &sec); err != nil {
		return err
	}
	// what the app gives n8n's credentials may have gone with its data
	// (Langflow's key for n8n, part 7a): n8n gets it now, not at the next
	// start. A failure there is n8n's: the app is back all the same.
	if appHooks[app.Name].credentials != nil && c.Runs("n8n") {
		n8n, _ := Lookup("n8n")
		if err := m.setUpApp(ctx, c, n8n, &sec); err != nil {
			m.say("! %v. %s is back all the same; the next kp up tries again.", err, app.Label)
		}
	}
	return nil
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
// (Skizze: "Credentials über den Namen"). A name of kingo-pod's from
// before rc.13 finds the credential by its name now (credentialWas).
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
			name, _ := ref["name"].(string)
			i := slices.IndexFunc(have, func(h n8nListed) bool { return h.Name == name && h.Type == kind })
			if now, ok := credentialWas[name]; i < 0 && ok {
				i = slices.IndexFunc(have, func(h n8nListed) bool { return h.Name == now && h.Type == kind })
			}
			if i >= 0 {
				ref["id"], ref["name"], changed = have[i].ID, have[i].Name, true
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
// back into the app app with their IDs: n8n's with one import
// (putWorkflows), Langflow's one by one (putFlow). A damaged one stays out,
// and the error says so; the rest goes in.
func (m *Manager) PutItems(ctx context.Context, c Course, app string, raws [][]byte) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	key, err := m.itemAPI(c, app)
	if err != nil {
		return err
	}
	if app != "langflow" {
		return m.putWorkflows(ctx, c, key, raws)
	}
	var errs []error
	for _, raw := range raws {
		errs = append(errs, putFlow(ctx, key, raw))
	}
	return errors.Join(errs...)
}

// putWorkflows puts the workflows raws into n8n with their IDs: in place of
// the ones with those IDs, or anew. n8n's own import keeps the IDs (probe 2
// of step 4) and takes a list of them in one file, as its export writes
// it: one start of n8n's command line, which takes seconds, for all of
// them (code review of step 4). It leaves them inactive, so kingo
// activates those that were active. What goes wrong with one workflow
// stays with it, by its ID: a damaged one stays out, and when n8n refuses
// the list, each goes in alone (code review of step 5).
func (m *Manager) putWorkflows(ctx context.Context, c Course, key api, raws [][]byte) error {
	type workflow struct {
		ID     string `json:"id"`
		Active bool   `json:"active"`
		raw    []byte
	}
	var ws []workflow
	var errs []error
	for i, raw := range raws {
		w := workflow{raw: raw}
		if err := json.Unmarshal(raw, &w); err != nil || !safeID(w.ID) {
			errs = append(errs, fmt.Errorf("the file of workflow %d of %d is damaged", i+1, len(raws)))
			continue
		}
		ws = append(ws, w)
	}
	if len(ws) == 0 {
		return errors.Join(errs...)
	}
	have, err := n8nCredentialList(ctx, key)
	if err != nil {
		return err
	}
	var ready []workflow
	for _, w := range ws {
		raw, err := ownCredentials(w.raw, have)
		if err != nil {
			errs = append(errs, fmt.Errorf("the file of the workflow %s is damaged", w.ID))
			continue
		}
		// the running n8n does not see the import: the triggers of the
		// workflow there now go first (code review of 4g)
		if err := key.do(ctx, "POST", "/api/v1/workflows/"+w.ID+"/deactivate", nil, nil); err != nil && status(err) != http.StatusNotFound {
			errs = append(errs, fmt.Errorf("n8n did not deactivate the workflow %s: %w", w.ID, err))
			continue
		}
		w.raw = raw
		ready = append(ready, w)
	}
	importAll := func(ws []workflow) error {
		raws := make([][]byte, len(ws))
		for i, w := range ws {
			raws[i] = w.raw
		}
		list := slices.Concat([]byte("["), bytes.Join(raws, []byte(",")), []byte("]"))
		_, err := output(ctx, m.Podman, bytes.NewReader(list), "exec", "-i", c.Container("n8n"), "sh", "-c",
			`f=$(mktemp) && cat >"$f" && n8n import:workflow --input="$f"; r=$?; rm -f "$f"; exit $r`)
		return err
	}
	if len(ready) > 0 && importAll(ready) != nil {
		var in []workflow
		for _, w := range ready {
			if err := importAll([]workflow{w}); err != nil {
				errs = append(errs, fmt.Errorf("the workflow %s did not go into n8n: %w", w.ID, err))
			} else {
				in = append(in, w)
			}
		}
		ready = in
	}
	for _, w := range ready {
		if w.Active {
			if err := key.do(ctx, "POST", "/api/v1/workflows/"+w.ID+"/activate", nil, nil); err != nil {
				errs = append(errs, fmt.Errorf("n8n did not activate the workflow %s: %w", w.ID, err))
			}
		}
	}
	return errors.Join(errs...)
}

// flowFields are what kingo puts back of a flow that is there: what the
// student made, not where it lies or whose it is.
var flowFields = []string{"name", "description", "data", "icon", "icon_bg_color", "gradient", "endpoint_name", "locked", "tags"}

// putFlow puts the flow raw, as Langflow's API gave it, back into Langflow
// with its ID: in place of the one with that ID, or anew (probe 3 of step
// 4: a flow keeps its ID through POST /flows/), in its folder if that is
// still there, else in the first.
func putFlow(ctx context.Context, key api, raw []byte) error {
	var f map[string]any
	err := json.Unmarshal(raw, &f)
	id, _ := f["id"].(string) // f may be nil: no id then
	if err != nil || !safeID(id) {
		return errors.New("the file of a flow is damaged")
	}
	if err := putFlowAs(ctx, key, id, f); err != nil {
		return fmt.Errorf("the flow %s did not go into Langflow: %w", id, err)
	}
	return nil
}

// putFlowAs puts the flow f, with the ID id, into Langflow (putFlow).
func putFlowAs(ctx context.Context, key api, id string, f map[string]any) error {
	err := key.do(ctx, "GET", itemPath("langflow", id), nil, nil)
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
	if err := FlowIDProblem(id); err != nil { // a new flow only: one there keeps its ID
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
