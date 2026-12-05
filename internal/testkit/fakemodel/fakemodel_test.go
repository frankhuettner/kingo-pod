package fakemodel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// post sends body with a key and returns the answer.
func post(t *testing.T, url, body string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer real-key")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestTurn(t *testing.T) {
	s := &Server{Probe: "echo hi"}
	srv := httptest.NewServer(s)
	defer srv.Close()
	post := func(body string) string { return post(t, srv.URL+"/anthropic/v1/messages", body) }
	first := post(`{"stream":true,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":"go"}]}`)
	if !strings.Contains(first, `"name":"Bash"`) || !strings.Contains(first, `echo hi`) || !strings.Contains(first, "tool_use") {
		t.Errorf("first answer:\n%s", first)
	}
	second := post(`{"stream":false,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":"go"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_kingo_ci_1","name":"Bash","input":{}}]},{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"P1=denied"}]}]}]}`)
	if !strings.Contains(second, Done) {
		t.Errorf("second answer:\n%s", second)
	}
	notes := s.Notes()
	if len(notes) != 2 || notes[1].Results[0] != "P1=denied" || notes[0].Auth != "Bearer real-key" {
		t.Errorf("notes %+v", notes)
	}
}

func TestChatTurn(t *testing.T) {
	s := &Server{Probe: "echo hi"}
	srv := httptest.NewServer(s)
	defer srv.Close()
	post := func(body string) string { return post(t, srv.URL+"/chat/completions", body) }
	title := post(`{"model":"z-ai/glm-5.3-flash","stream":true,"messages":[{"role":"user","content":"name it"}]}`)
	if !strings.Contains(title, `"content":"Probe"`) || !strings.Contains(title, "[DONE]") {
		t.Errorf("title:\n%s", title)
	}
	first := post(`{"model":"z-ai/glm-5.3-flash","stream":true,"tools":[{"type":"function","function":{"name":"shell"}}],"messages":[{"role":"user","content":"go"}]}`)
	if !strings.Contains(first, `"name":"shell"`) || !strings.Contains(first, `echo hi`) || !strings.Contains(first, `"finish_reason":"tool_calls"`) {
		t.Errorf("first answer:\n%s", first)
	}
	second := post(`{"model":"z-ai/glm-5.3-flash","stream":false,"tools":[{"type":"function","function":{"name":"shell"}}],"messages":[{"role":"user","content":"go"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_kingo_ci_1","type":"function","function":{"name":"shell","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_kingo_ci_1","content":"P1=denied"}]}`)
	if !strings.Contains(second, Done) {
		t.Errorf("second answer:\n%s", second)
	}
	notes := s.Notes()
	if len(notes) != 3 || notes[2].Results[0] != "P1=denied" || notes[1].Kind != "tool call" || notes[1].Model != "z-ai/glm-5.3-flash" {
		t.Errorf("notes %+v", notes)
	}
}

func TestLook(t *testing.T) {
	s := &Server{Look: []string{"BRIEFING-MARK", "SKILL-MARK"}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	post(t, srv.URL+"/anthropic/v1/messages", `{"system":"read BRIEFING-MARK","messages":[{"role":"user","content":"go"}]}`)
	post(t, srv.URL+"/chat/completions", `{"tools":[{"type":"function","function":{"name":"skill","description":"SKILL-MARK"}}],"messages":[]}`)
	notes := s.Notes()
	if len(notes) != 2 || len(notes[0].Saw) != 1 || notes[0].Saw[0] != "BRIEFING-MARK" || len(notes[1].Saw) != 1 || notes[1].Saw[0] != "SKILL-MARK" {
		t.Errorf("notes %+v", notes)
	}
	if got := notes[0].Around("BRIEFING", 5); len(got) != 1 || got[0] != `at 16: …read BRIEFING-MARK…` {
		t.Errorf("Around: %q", got)
	}
}

// With Browse, the browser's tool opens the page first, then the probe runs,
// then the last words; Claude Code's ToolSearch first when the tool is
// deferred; without the tool offered at all, the probe comes first.
func TestBrowse(t *testing.T) {
	s := &Server{Probe: "echo hi", Browse: "file:///p/page.html"}
	srv := httptest.NewServer(s)
	defer srv.Close()
	msgs := func(body string) string { return post(t, srv.URL+"/anthropic/v1/messages", body) }
	used := func(name string) string {
		return `{"role":"assistant","content":[{"type":"tool_use","id":"x","name":"` + name + `","input":{}}]},` +
			`{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"PAGE"}]}]}`
	}
	tools := `"tools":[{"name":"Bash"},{"name":"mcp__browser__browser_navigate"}]`
	first := msgs(`{"stream":false,` + tools + `,"messages":[{"role":"user","content":"go"}]}`)
	if !strings.Contains(first, `"name":"mcp__browser__browser_navigate"`) || !strings.Contains(first, `"url":"file:///p/page.html"`) {
		t.Errorf("first:\n%s", first)
	}
	second := msgs(`{"stream":false,` + tools + `,"messages":[{"role":"user","content":"go"},` + used("mcp__browser__browser_navigate") + `]}`)
	if !strings.Contains(second, `"name":"Bash"`) || !strings.Contains(second, "echo hi") {
		t.Errorf("second:\n%s", second)
	}
	third := msgs(`{"stream":false,` + tools + `,"messages":[{"role":"user","content":"go"},` + used("mcp__browser__browser_navigate") + `,` + used("Bash") + `]}`)
	if !strings.Contains(third, Done) {
		t.Errorf("third:\n%s", third)
	}
	if n := s.Notes(); len(n) != 3 || n[0].Kind != "browse call" || n[1].Kind != "tool call" || n[2].Kind != "last words" {
		t.Errorf("notes %+v", n)
	}
	// deferred behind ToolSearch: ask it first, then open the page
	deferred := `"tools":[{"name":"Bash"},{"name":"ToolSearch"}]`
	if got := msgs(`{"stream":false,` + deferred + `,"messages":[{"role":"user","content":"go"}]}`); !strings.Contains(got, `"name":"ToolSearch"`) || !strings.Contains(got, "select:mcp__browser__browser_navigate") {
		t.Errorf("deferred, first:\n%s", got)
	}
	if got := msgs(`{"stream":false,` + tools + `,"messages":[{"role":"user","content":"go"},` + used("ToolSearch") + `]}`); !strings.Contains(got, `"name":"mcp__browser__browser_navigate"`) {
		t.Errorf("deferred, after the search:\n%s", got)
	}
	// the search found nothing: the probe, not the search again
	if got := msgs(`{"stream":false,` + deferred + `,"messages":[{"role":"user","content":"go"},` + used("ToolSearch") + `]}`); !strings.Contains(got, "echo hi") {
		t.Errorf("deferred, nothing found:\n%s", got)
	}
	// OpenCode's names
	chat := post(t, srv.URL+"/chat/completions", `{"stream":false,"tools":[{"type":"function","function":{"name":"shell"}},{"type":"function","function":{"name":"browser_browser_navigate"}}],"messages":[{"role":"user","content":"go"}]}`)
	if !strings.Contains(chat, `"name":"browser_browser_navigate"`) || !strings.Contains(chat, `file:///p/page.html`) {
		t.Errorf("chat:\n%s", chat)
	}
	chat2 := post(t, srv.URL+"/chat/completions", `{"stream":false,"tools":[{"type":"function","function":{"name":"shell"}},{"type":"function","function":{"name":"browser_browser_navigate"}}],"messages":[{"role":"user","content":"go"},{"role":"assistant","content":null,"tool_calls":[{"id":"c","type":"function","function":{"name":"browser_browser_navigate","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c","content":"PAGE"}]}`)
	if !strings.Contains(chat2, `"name":"shell"`) {
		t.Errorf("chat, after the page:\n%s", chat2)
	}
	// no browser offered: the probe first
	if got := msgs(`{"stream":false,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":"go"}]}`); !strings.Contains(got, "echo hi") {
		t.Errorf("without the tool:\n%s", got)
	}
}
