package fakemodel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTurn(t *testing.T) {
	s := &Server{Probe: "echo hi"}
	srv := httptest.NewServer(s)
	defer srv.Close()
	post := func(body string) string {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/anthropic/v1/messages", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer real-key")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	first := post(`{"stream":true,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":"go"}]}`)
	if !strings.Contains(first, `"name":"Bash"`) || !strings.Contains(first, `echo hi`) || !strings.Contains(first, "tool_use") {
		t.Errorf("first answer:\n%s", first)
	}
	second := post(`{"stream":false,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":"go"},{"role":"assistant","content":[]},{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"P1=denied"}]}]}]}`)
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
	post := func(body string) string {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer real-key")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	title := post(`{"model":"z-ai/glm-5.3-flash","stream":true,"messages":[{"role":"user","content":"name it"}]}`)
	if !strings.Contains(title, `"content":"Probe"`) || !strings.Contains(title, "[DONE]") {
		t.Errorf("title:\n%s", title)
	}
	first := post(`{"model":"z-ai/glm-5.3-flash","stream":true,"tools":[{"type":"function","function":{"name":"shell"}}],"messages":[{"role":"user","content":"go"}]}`)
	if !strings.Contains(first, `"name":"shell"`) || !strings.Contains(first, `echo hi`) || !strings.Contains(first, `"finish_reason":"tool_calls"`) {
		t.Errorf("first answer:\n%s", first)
	}
	second := post(`{"model":"z-ai/glm-5.3-flash","stream":false,"tools":[{"type":"function","function":{"name":"shell"}}],"messages":[{"role":"user","content":"go"},{"role":"assistant","content":null},{"role":"tool","tool_call_id":"call_kingo_ci_1","content":"P1=denied"}]}`)
	if !strings.Contains(second, Done) {
		t.Errorf("second answer:\n%s", second)
	}
	notes := s.Notes()
	if len(notes) != 3 || notes[2].Results[0] != "P1=denied" || notes[1].Kind != "tool call" || notes[1].Model != "z-ai/glm-5.3-flash" {
		t.Errorf("notes %+v", notes)
	}
}
