package apps

import (
	"bytes"
	"cmp"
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

// TemplateID is the ID of the template data of the app app, a workflow or
// flow as n8n's or Langflow's API gives it; an error says why it is none.
func TemplateID(app string, data []byte) (string, error) {
	var t struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return "", fmt.Errorf("it is no JSON of a %s: %w", ItemWord(app), err)
	}
	switch {
	case t.ID == "":
		return "", errors.New(`it has no "id". Take it from the app's API, as kingo projects pack does`)
	case !safeID(t.ID):
		return "", fmt.Errorf("its id %q has other characters than a to z, 0 to 9, - and _", t.ID)
	case app == "langflow" && !uuidForm.MatchString(t.ID):
		return "", fmt.Errorf("its id %q is no UUID, as Langflow gives each flow", t.ID)
	case strings.TrimSpace(t.Name) == "":
		return "", errors.New(`it has no "name"`)
	}
	return t.ID, nil
}

// putTemplates puts the course's templates for the app app into it.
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
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		if err := m.putTemplate(ctx, c, app, raw, sec, save); err != nil {
			return fmt.Errorf("the template %s: %w", e.Name(), err)
		}
	}
	return nil
}

// putTemplate puts one template into the app app. kingo notes, in slot
// "<app> template <id>", the template's sum and the sum of the copy in the
// app as kingo put it there: a copy with another sum now is the student's.
func (m *Manager) putTemplate(ctx context.Context, c Course, app string, raw []byte, sec *Secrets, save func() error) error {
	id, err := TemplateID(app, raw)
	if err != nil {
		return err
	}
	at := slot(app, "template "+id)
	want := sumOf(json.RawMessage(raw))
	hadSum, hadMark, _ := strings.Cut(sec.Sums[at], " ")
	if hadSum == want {
		return nil // as the course has it now: nothing to do, nothing to ask
	}
	key := m.kingoAPI(c, app, *sec)
	key.limit = MaxItems
	cur, err := getItem(ctx, key, app, id)
	if err != nil {
		return err
	}
	switch {
	case cur == nil && hadSum != "":
		// the student deleted it: it stays gone
		return sec.note(at, want+" "+hadMark, save)
	case cur != nil && hadSum == "":
		// there already, not from kingo (a packed file, a backup): the
		// student's as it is now
		return sec.note(at, want+" "+mark(app, cur), save)
	case cur != nil && mark(app, cur) != hadMark:
		// the student changed it: the new version comes beside it
		beside, err := besideOf(app, raw, c.Version)
		if err != nil {
			return err
		}
		if err := m.PutItem(ctx, c, app, bytes.NewReader(beside)); err != nil {
			return err
		}
		return sec.note(at, want+" "+hadMark, save)
	}
	// new, or as kingo put it: the course's version
	if err := m.PutItem(ctx, c, app, bytes.NewReader(raw)); err != nil {
		return err
	}
	now, err := getItem(ctx, key, app, id)
	if err != nil || now == nil {
		return cmp.Or(err, fmt.Errorf("%s is not there after kingo put it in", id))
	}
	return sec.note(at, want+" "+mark(app, now), save)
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

// mark is the sum of what the student makes of a workflow or flow, as the
// app's API gives it: its name and what it does.
func mark(app string, got map[string]any) string {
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
		t["id"] = x[:8] + "-" + x[8:12] + "-5" + x[13:16] + "-a" + x[17:20] + "-" + x[20:32]
	}
	t["name"] = fmt.Sprintf("%v (course v%s)", t["name"], version)
	delete(t, "active") // the student's copy may run; this one waits
	return json.Marshal(t)
}
