package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The course's templates for the apps (Skizze, "Kurs machen":
// app-templates/n8n/ and app-templates/langflow/, "Vorlagen, die kingo mit
// demselben Code wie Load a packed file in die Apps lädt; beim Update
// ersetzt kingo nur, was niemand geändert hat, eine geänderte Kopie
// bleibt, die neue kommt als … (course v3) daneben"; plan of step 4, part
// 4h). kingo puts them in at each start of the apps, as it does the
// credentials: a template once, a new version of it only into a copy the
// student did not change.

var uuidForm = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// FlowIDProblem says why Langflow refuses id for a new flow, or nil:
// Langflow 1.13.2 refuses a UUID of version 5 ("UUID5 flow IDs are
// reserved for public execution histories"; the course repo's CI, 6 Dec
// 2026), version as Python's uuid reads it, only with the RFC 4122
// variant. kp course build refuses such a template; a flow from a packed
// file or a backup fails alone, with this message.
func FlowIDProblem(id string) error {
	if uuidForm.MatchString(id) && id[14] == '5' && strings.ContainsRune("89abAB", rune(id[19])) {
		return fmt.Errorf("its id %q is a UUID of version 5, which Langflow keeps for its own use and refuses for a flow. Give the flow a random UUID (version 4)", id)
	}
	return nil
}

// TemplateID is the ID of the template data of the app app, a workflow or
// flow as n8n's or Langflow's API gives it; an error says why it is none.
func TemplateID(app string, data []byte) (string, error) {
	var t struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return "", fmt.Errorf("it is not the JSON of a %s: %w", ItemWord(app), err)
	}
	switch {
	case t.ID == "":
		return "", errors.New(`it has no "id". Take it from the app's API, as kp projects pack does`)
	case !safeID(t.ID):
		return "", fmt.Errorf("its id %q has other characters than a to z, 0 to 9, - and _", t.ID)
	case app == "langflow" && !uuidForm.MatchString(t.ID):
		return "", fmt.Errorf("its id %q is not a UUID. Langflow gives each flow a UUID", t.ID)
	case strings.TrimSpace(t.Name) == "":
		return "", errors.New(`it has no "name"`)
	}
	return t.ID, nil
}

// putTemplates puts the course's templates for the app app into it: first
// what each needs, then all that go in at once (n8n starts its command
// line once for them; code review of step 4), then the notes.
func (m *Manager) putTemplates(ctx context.Context, c Course, app string, sec *Secrets, save func() error) error {
	if c.Templates == "" {
		return nil
	}
	dir := filepath.Join(c.Templates, app)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	key := m.kingoAPI(c, app, *sec)
	key.limit = MaxItems
	var puts []templatePut
	var raws [][]byte
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		p, err := m.template(ctx, key, c, app, raw, sec, save)
		if err != nil {
			return fmt.Errorf("the template %s did not go in: %w", e.Name(), err)
		}
		if p != nil {
			puts, raws = append(puts, *p), append(raws, p.raw)
		}
	}
	if len(raws) == 0 {
		return nil
	}
	// each that is in now kingo notes, also when another failed; one that
	// is not, the next start puts in again (code review of step 5)
	putErr := m.PutItems(ctx, c, app, raws)
	for _, p := range puts {
		now, err := getItem(ctx, key, app, p.putID)
		if err != nil {
			return err
		}
		if now == nil {
			continue
		}
		mark := p.mark
		if mark == "" { // as kingo put it: the mark of the copy now
			mark = markOf(app, now)
		}
		if err := sec.note(p.at, p.want+" "+mark, save); err != nil {
			return err
		}
	}
	if putErr != nil {
		return fmt.Errorf("not all templates went in: %w", putErr)
	}
	return nil
}

// templatePut is a template that goes into its app: raw, with the ID
// putID (the template's, or its copy's beside the student's), in slot at
// with the sum want; mark is the mark to note, or "" for the copy's as it
// is then.
type templatePut struct {
	putID, at, want, mark string
	raw                   []byte
}

// template says what the template raw needs in the app app. kingo notes,
// in slot "<app> template <id>", the template's sum and the mark of the
// copy in the app as kingo put it there: a copy with another mark now is
// the student's. What needs no put it notes at once; what does, it
// returns.
func (m *Manager) template(ctx context.Context, key api, c Course, app string, raw []byte, sec *Secrets, save func() error) (*templatePut, error) {
	id, err := TemplateID(app, raw)
	if err != nil {
		return nil, err
	}
	at := slot(app, "template "+id)
	want := sumOf(json.RawMessage(raw))
	hadSum, hadMark, _ := strings.Cut(sec.Sums[at], " ")
	if hadSum == want {
		return nil, nil // as the course has it now: nothing to do, nothing to ask
	}
	cur, err := getItem(ctx, key, app, id)
	if err != nil {
		return nil, err
	}
	switch {
	case cur == nil && hadSum != "":
		// the student deleted it: it stays gone
		return nil, sec.note(at, want+" "+hadMark, save)
	case cur != nil && hadSum == "":
		// there already, not from kingo (a packed file, a backup): the
		// student's as it is now
		return nil, sec.note(at, want+" "+markOf(app, cur), save)
	case cur != nil && markOf(app, cur) != hadMark:
		// the student changed it: the new version comes beside it
		beside, err := besideOf(app, raw, c.Version)
		if err != nil {
			return nil, err
		}
		besideID, err := TemplateID(app, beside)
		if err != nil {
			return nil, err
		}
		return &templatePut{putID: besideID, at: at, want: want, mark: hadMark, raw: beside}, nil
	}
	// new, or as kingo put it: the course's version
	return &templatePut{putID: id, at: at, want: want, raw: raw}, nil
}

// getItem is the workflow or flow id of the app app, as its API key gives
// it; nil when it is not there.
func getItem(ctx context.Context, key api, app, id string) (map[string]any, error) {
	var got map[string]any
	err := key.do(ctx, "GET", itemPath(app, id), nil, &got)
	if status(err) == http.StatusNotFound {
		return nil, nil
	}
	return got, err
}

// itemPath is the path of the workflow or flow id in its app's API.
func itemPath(app, id string) string {
	if app == "langflow" {
		return "/api/v1/flows/" + id
	}
	return "/api/v1/workflows/" + id
}

// markOf is the sum of what the student makes of a workflow or flow, as
// the app's API gives it: its name and what it does.
func markOf(app string, got map[string]any) string {
	if app == "langflow" {
		return sumOf(got["name"], got["description"], got["data"])
	}
	return sumOf(got["name"], got["nodes"], got["connections"])
}

// besideOf is the template raw as a copy beside the student's: its own ID,
// the same for each laptop and version, and "… (course v3)" in its name.
func besideOf(app string, raw []byte, version string) ([]byte, error) {
	var t map[string]any
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	id, _ := t["id"].(string)
	h := sha256.Sum256([]byte(app + " " + id + " " + version))
	x := hex.EncodeToString(h[:])
	t["id"] = x[:16] // as n8n makes them
	if app == "langflow" {
		// shaped as version 4: Langflow 1.13.2 refuses a flow whose UUID
		// says version 5 (the course repo's CI, 6 Dec 2026), so a copy of
		// version 5 never came in
		t["id"] = x[:8] + "-" + x[8:12] + "-4" + x[13:16] + "-a" + x[17:20] + "-" + x[20:32]
	}
	t["name"] = fmt.Sprintf("%v (course v%s)", t["name"], version)
	delete(t, "active") // the student's copy may run; this one waits
	return json.Marshal(t)
}
