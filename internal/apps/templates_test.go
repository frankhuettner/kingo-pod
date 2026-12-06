package apps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// template writes the course's template of app.
func template(t *testing.T, c Course, app, file, body string) {
	t.Helper()
	os.MkdirAll(filepath.Join(c.Templates, app), 0o755)
	if err := os.WriteFile(filepath.Join(c.Templates, app, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const flowID = "0b9c7f1e-1111-4222-8333-444455556666"

// The course's templates go into the apps at their start; a new version
// replaces a copy the student did not change, comes beside one the
// student changed, and leaves one the student deleted gone.
func TestTemplates(t *testing.T) {
	c, f, n8n, lf := withApps(t)
	c.Templates, c.Version = filepath.Join(t.TempDir(), "app-templates"), "1.0.0"
	f.imported = func(raw string) { n8n.Import(raw) }
	template(t, c, "n8n", "triage.json", `{"id":"tpl1","name":"Triage","nodes":[{"name":"Start"}],"connections":{}}`)
	template(t, c, "n8n", "gone.json", `{"id":"tpl2","name":"Gone","nodes":[],"connections":{}}`)
	template(t, c, "langflow", "reply.json", `{"id":"`+flowID+`","name":"Reply","data":{"nodes":[]},"user_id":"u9"}`)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n8n.Workflow("tpl1")["name"] != "Triage" || n8n.Workflow("tpl2") == nil || lf.Flow(flowID)["name"] != "Reply" {
		t.Fatalf("not put in: %v %v", n8n.Workflow("tpl1"), lf.Flow(flowID))
	}
	if n8n.Imports != 1 {
		t.Errorf("two templates in %d imports, not one", n8n.Imports)
	}
	// again: nothing to ask the apps
	gets := n8n.Called("GET /api/v1/workflows/tpl1")
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n := n8n.Called("GET /api/v1/workflows/tpl1"); n != gets {
		t.Errorf("asked n8n %d times more", n-gets)
	}

	// version 2: the student did not change it, so it goes in its place
	c.Version = "2.0.0"
	template(t, c, "n8n", "triage.json", `{"id":"tpl1","name":"Triage","nodes":[{"name":"Start"},{"name":"Reply"}],"connections":{}}`)
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := n8n.Workflow("tpl1"); len(got["nodes"].([]any)) != 2 {
		t.Errorf("version 2 did not come: %v", got)
	}

	// the student changes it, and deletes the other; version 3 comes
	// beside the student's, and the deleted stays gone; a new template
	// whose workflow is there already (from a packed file) stays the
	// student's, and the student's flow too
	n8n.Import(`{"id":"tpl1","name":"Triage","nodes":[{"name":"Start"},{"name":"Mine"}],"connections":{}}`)
	n8n.DeleteWorkflow("tpl2")
	n8n.Import(`{"id":"tpl3","name":"Third","nodes":[{"name":"Theirs"}],"connections":{}}`)
	lf.ChangeFlow(flowID, map[string]any{"data": map[string]any{"nodes": []any{"mine"}}})
	c.Version = "3.0.0"
	template(t, c, "n8n", "third.json", `{"id":"tpl3","name":"Third","nodes":[{"name":"Course"}],"connections":{}}`)
	template(t, c, "langflow", "reply.json", `{"id":"`+flowID+`","name":"Reply","data":{"nodes":["v3"]}}`)
	template(t, c, "n8n", "triage.json", `{"id":"tpl1","name":"Triage","nodes":[{"name":"Start"},{"name":"Better"}],"connections":{}}`)
	template(t, c, "n8n", "gone.json", `{"id":"tpl2","name":"Gone v3","nodes":[],"connections":{}}`)
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := n8n.Workflow("tpl1"); !strings.Contains(fmtNodes(got), "Mine") {
		t.Errorf("the student's copy changed: %v", got)
	}
	var beside map[string]any
	for _, w := range n8n.Workflows() {
		if w["name"] == "Triage (course v3.0.0)" {
			beside = w
		}
	}
	if beside == nil || !strings.Contains(fmtNodes(beside), "Better") || beside["id"] == "tpl1" {
		t.Errorf("no version 3 beside it: %v", n8n.Workflows())
	}
	if n8n.Workflow("tpl2") != nil {
		t.Error("a template the student deleted came back")
	}
	if got := fmtNodes(n8n.Workflow("tpl3")); got != "Theirs" || len(n8n.Workflows()) != 3 {
		t.Errorf("tpl3: %s, workflows %v", got, n8n.Workflows())
	}
	if got := fmt.Sprint(lf.Flow(flowID)["data"]); got != "map[nodes:[mine]]" || len(lf.Flows()) != 2 {
		t.Errorf("the student's flow: %s, flows %v", got, lf.Flows())
	}
	// the beginning: n8n anew, the templates come again
	sec, _ := LoadSecrets(m.Secrets)
	sec.forget("n8n")
	SaveSecrets(m.Secrets, sec)
	n8n.DeleteWorkflow("tpl2")
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n8n.Workflow("tpl2")["name"] != "Gone v3" {
		t.Errorf("after forget: %v", n8n.Workflow("tpl2"))
	}
}

func fmtNodes(w map[string]any) string {
	var names []string
	nodes, _ := w["nodes"].([]any)
	for _, n := range nodes {
		node, _ := n.(map[string]any)
		names = append(names, node["name"].(string))
	}
	return strings.Join(names, ",")
}

// Langflow refuses a flow ID of UUID version 5 (RFC 4122 variant); the
// copy beside a changed flow is shaped as version 4 and goes in (part 7i).
func TestFlowIDProblem(t *testing.T) {
	for id, refused := range map[string]bool{
		"2ed0e1c4-5c9a-5b1e-9f3d-7c1a2b3c4d5e": true,
		"2ed0e1c4-5c9a-5b1e-0f3d-7c1a2b3c4d5e": false, // not the RFC variant: Python says no version
		flowID:                                 false,
		"flow1":                                false,
	} {
		if err := FlowIDProblem(id); (err != nil) != refused {
			t.Errorf("%s: %v", id, err)
		}
	}
	beside, err := besideOf("langflow", []byte(`{"id":"`+flowID+`","name":"Reply"}`), "3.0.0")
	if err != nil {
		t.Fatal(err)
	}
	id, err := TemplateID("langflow", beside)
	if err != nil || id[14] != '4' || FlowIDProblem(id) != nil {
		t.Errorf("the copy beside: %s %v", id, err)
	}
}

func TestTemplateID(t *testing.T) {
	for _, tc := range []struct{ app, data, want string }{
		{"n8n", `{"id":"tpl1","name":"T"}`, "tpl1"},
		{"langflow", `{"id":"` + flowID + `","name":"R"}`, flowID},
		{"n8n", `{"name":"T"}`, `it has no "id"`},
		{"n8n", `{"id":"../x","name":"T"}`, `its id "../x" has other characters`},
		{"langflow", `{"id":"f1","name":"R"}`, `its id "f1" is not a UUID`},
		{"n8n", `{"id":"tpl1"}`, `it has no "name"`},
		{"n8n", `[`, "it is not the JSON of a workflow"},
	} {
		got, err := TemplateID(tc.app, []byte(tc.data))
		if err != nil {
			got = err.Error()
		}
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s %s: %q, want %q", tc.app, tc.data, got, tc.want)
		}
	}
}

// A template n8n refuses fails alone: the other is noted, so that the next
// start puts no copy beside it, and the refused one comes in then (code
// review of step 5).
func TestTemplatesNotedOneByOne(t *testing.T) {
	c, f, n8n, _ := withApps(t)
	c.Templates, c.Version = filepath.Join(t.TempDir(), "app-templates"), "1.0.0"
	f.imported = func(raw string) { n8n.Import(raw) }
	template(t, c, "n8n", "one.json", `{"id":"tpl1","name":"One","nodes":[],"connections":{}}`)
	template(t, c, "n8n", "two.json", `{"id":"tpl9","name":"REFUSED","nodes":[],"connections":{}}`)
	m := newManager(t, f)
	ctx := context.Background()
	f.refuse = "REFUSED"
	if err := m.Up(ctx, c); err == nil || !strings.Contains(err.Error(), "the workflow tpl9") {
		t.Fatalf("up: %v", err)
	}
	sec, _ := LoadSecrets(m.Secrets)
	if sec.Sums["n8n template tpl1"] == "" || sec.Sums["n8n template tpl9"] != "" {
		t.Errorf("notes: %v", sec.Sums)
	}
	f.refuse = ""
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n8n.Workflow("tpl9") == nil || len(n8n.Workflows()) != 2 {
		t.Errorf("after the second start: %v", n8n.Workflows())
	}
}
