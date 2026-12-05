package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginStore(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if got := LoginStore(getenv, "/h"); got != "/h/.local/state/nono/oauth-capture/providers.json" {
		t.Errorf("default: %s", got)
	}
	env["XDG_STATE_HOME"] = "rel" // nono takes an absolute one only
	if got := LoginStore(getenv, "/h"); got != "/h/.local/state/nono/oauth-capture/providers.json" {
		t.Errorf("relative: %s", got)
	}
	env["XDG_STATE_HOME"] = "/s"
	if got := LoginStore(getenv, "/h"); got != "/s/nono/oauth-capture/providers.json" {
		t.Errorf("XDG_STATE_HOME: %s", got)
	}
}

// nono 0.83's file (persist.rs, as in 0.82): version, and each stand-in with its real
// token, who may use it and when nono captured it.
const store = `{
  "version": 1,
  "tokens": {
    "sk-ant-oat01-aaa": {"real": "real-access", "admitted_consumers": ["oauth.claude_code", "proxy.claude_code_oauth_0", "proxy.claude_code_oauth_1"], "created_at_secs": 1},
    "nono_bbb": {"real": "real-refresh", "admitted_consumers": ["oauth.claude_code"], "created_at_secs": 2},
    "nono_ccc": {"real": "old-access", "admitted_consumers": ["proxy.claude_code_oauth"], "created_at_secs": 3},
    "nono_ddd": {"real": "codex", "admitted_consumers": ["oauth.openai", "proxy.codex_oauth"], "created_at_secs": 4, "later": true},
    "nono_eee": {"real": "lookalike", "admitted_consumers": ["proxy.claude_code_oauth_x", "oauth.claude_code_two"], "created_at_secs": 5}
  },
  "later": "a field of a later nono"
}`

func TestForgetLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nono", "oauth-capture", "providers.json")
	if n, err := ForgetLogin(path, ClaudeProvider, ClaudeRoute); n != 0 || err != nil {
		t.Fatalf("no file: %d %v", n, err)
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(store), 0o600)
	n, err := ForgetLogin(path, ClaudeProvider, ClaudeRoute)
	if n != 3 || err != nil {
		t.Fatalf("forget: %d %v", n, err)
	}
	data, _ := os.ReadFile(path)
	for _, gone := range []string{"real-access", "real-refresh", "old-access"} {
		if strings.Contains(string(data), gone) {
			t.Errorf("%s is still there:\n%s", gone, data)
		}
	}
	var got struct {
		Version int                        `json:"version"`
		Tokens  map[string]json.RawMessage `json:"tokens"`
		Later   string                     `json:"later"`
	}
	if err := json.Unmarshal(data, &got); err != nil || got.Version != 1 || got.Later == "" || len(got.Tokens) != 2 ||
		got.Tokens["nono_eee"] == nil {
		t.Errorf("the others changed: %v\n%s", err, data)
	}
	var codex map[string]any
	if json.Unmarshal(got.Tokens["nono_ddd"], &codex); codex["later"] != true || codex["real"] != "codex" {
		t.Errorf("another login changed:\n%s", data)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", fi.Mode(), err)
	}
	// again: nothing to do, the file stays as it is
	before, _ := os.Stat(path)
	if n, err := ForgetLogin(path, ClaudeProvider, ClaudeRoute); n != 0 || err != nil {
		t.Errorf("again: %d %v", n, err)
	}
	if after, _ := os.Stat(path); !after.ModTime().Equal(before.ModTime()) {
		t.Error("written again without a change")
	}
}

// A file kingo cannot read, or of a format it does not know, stays as it is.
func TestForgetLoginUnknown(t *testing.T) {
	for _, data := range []string{`{"version": 2, "tokens": {}}`, `{"tokens": {}}`, `not json`, `{"version": 1, "tokens": {"x": 1}}`} {
		path := filepath.Join(t.TempDir(), "providers.json")
		os.WriteFile(path, []byte(data), 0o600)
		if n, err := ForgetLogin(path, ClaudeProvider, ClaudeRoute); n != 0 || err == nil {
			t.Errorf("%s: %d %v", data, n, err)
		}
		if got, _ := os.ReadFile(path); string(got) != data {
			t.Errorf("%s changed: %s", data, got)
		}
	}
}
