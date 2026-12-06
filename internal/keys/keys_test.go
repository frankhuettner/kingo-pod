package keys

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

func TestID(t *testing.T) {
	for in, want := range map[string]string{"course key": "course-key", "  My  Own ": "my-own", "k1": "k1"} {
		if got := ID(in); got != want {
			t.Errorf("ID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, ok := range []string{"course key", "my-own", "Key 2", "키"} {
		if err := CheckName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "   ", "---", "a/b", "sk-or-v1-0123456789abcdef0123456789", "x;rm"} {
		if err := CheckName(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestSaveLoadPutRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kingo")
	path := filepath.Join(dir, "keys.toml")
	f, err := Load(path)
	if err != nil || len(f.Keys) != 0 {
		t.Fatalf("missing file: %v %v", f, err)
	}
	added := time.Date(2027, 3, 2, 10, 0, 0, 0, time.UTC)
	if err := f.Put(Key{Name: "course key", Kind: "openrouter", Value: " sk-or-v1-aaaa \n", Added: added}); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(Key{Name: "my own", Kind: "openrouter", Value: "sk-or-v1-bbbb", Added: added}); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(Key{Name: "Course Key", Kind: "openrouter", Value: "sk-or-v1-cccc", Added: added}); err != nil {
		t.Fatal(err)
	}
	if len(f.Keys) != 2 {
		t.Fatalf("replace by id did not replace: %+v", f.Keys)
	}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, dir: 0o700} {
		fi, _ := os.Stat(p)
		if fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", p, fi.Mode().Perm(), want)
		}
	}
	g, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	k, ok := g.Find("course-key")
	if !ok || k.Value != "sk-or-v1-cccc" || k.Name != "Course Key" || !k.Added.Equal(added) {
		t.Errorf("Find: %+v %v", k, ok)
	}
	if !g.Remove("my own") || g.Remove("my own") || len(g.Keys) != 1 {
		t.Errorf("Remove: %+v", g.Keys)
	}
}

func TestPutRejects(t *testing.T) {
	f := &File{}
	for _, k := range []Key{
		{Name: "x", Kind: "Open Router", Value: "v"},
		{Name: "x", Kind: "", Value: "v"},
		{Name: "x", Kind: "openrouter", Value: "  "},
		{Name: "x", Kind: "openrouter", Value: "sk-or-v1 abcd"},
		{Name: "x", Kind: "openrouter", Value: "sk-or-v1-ab\ncd"},
		{Name: "x", Kind: "openrouter", Value: "sk-or-v1-äbcd"},
	} {
		if err := f.Put(k); err == nil {
			t.Errorf("accepted %+v", k)
		}
	}
	// any kind kingo does not know, such as naver, is fine
	if err := f.Put(Key{Name: "x", Kind: "naver", Value: "abc-123_XYZ.=/+"}); err != nil {
		t.Error(err)
	}
}

func TestKindOf(t *testing.T) {
	for value, want := range map[string]string{
		"sk-or-v1-0123":      "openrouter",
		"sk-ant-api03-0123":  "anthropic",
		"sk-proj-0123":       "",
		"0123456789abcdef":   "",
		"":                   "",
		"sk-ant-oat01-0123":  "error",
		"sk-ant-ort01-0123":  "error",
		"SK-OR-V1-uppercase": "",
	} {
		got, err := KindOf(value)
		if err != nil {
			got = "error"
			if !strings.Contains(err.Error(), "kpcl") {
				t.Errorf("%q: %v", value, err)
			}
		}
		if got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
}

func TestCheckKind(t *testing.T) {
	for _, ok := range []string{"openrouter", "anthropic", "naver", "open-ai2", strings.Repeat("a", 32)} {
		if err := CheckKind(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Naver", "2ai", "-ai", "open ai", "open_ai", strings.Repeat("a", 33)} {
		if CheckKind(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// CheckAnthropic sends the key as Bearer, with the version Anthropic wants,
// and reads only the status.
func TestCheckAnthropic(t *testing.T) {
	var got http.Header
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(code)
	}))
	defer srv.Close()
	ctx := context.Background()
	if err := CheckAnthropic(ctx, srv.Client(), srv.URL, "sk-ant-api03-x"); err != nil {
		t.Fatal(err)
	}
	if got.Get("Authorization") != "Bearer sk-ant-api03-x" || got.Get("anthropic-version") != "2023-06-01" || got.Get("x-api-key") != "" {
		t.Errorf("headers %v", got)
	}
	for c, want := range map[int]error{401: ErrRejected, 403: ErrRejected, 400: ErrWorkspace} {
		code = c
		if err := CheckAnthropic(ctx, srv.Client(), srv.URL, "k"); !errors.Is(err, want) {
			t.Errorf("%d: %v", c, err)
		}
	}
	code = 500
	if err := CheckAnthropic(ctx, srv.Client(), srv.URL, "k"); err == nil || !strings.Contains(err.Error(), "Anthropic answered with the error 500") {
		t.Errorf("500: %v", err)
	}
	srv.Close()
	if err := CheckAnthropic(ctx, srv.Client(), srv.URL, "k"); !errors.Is(err, ErrOffline) {
		t.Errorf("closed: %v", err)
	}
}

func TestLoadMakesFilePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.toml")
	os.WriteFile(path, []byte("[[key]]\nname = \"a\"\nkind = \"openrouter\"\nvalue = \"v\"\nadded = 2027-03-02T10:00:00Z\n"), 0o644)
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{
		"sk-or-v1-0123456789abcdef3f9a": "sk-or-v1-…3f9a",
		"short":                         "…",
	} {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Mask("abcdefghijklmnopqrstuvwxyz"); strings.Contains(got, "klmnop") {
		t.Errorf("Mask shows too much: %q", got)
	}
}

func TestCheckOpenRouter(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch gotAuth {
		case "Bearer budget":
			fmt.Fprint(w, `{"data":{"limit":null,"limit_remaining":null,"usage":3,"effective_budget":{"limit_usd":10,"remaining_usd":7.4,"reset_interval":"weekly","spend_usd":2.6}}}`)
		case "Bearer limit":
			fmt.Fprint(w, `{"data":{"limit":100,"limit_remaining":74.5,"limit_reset":"monthly","usage":25.5,"effective_budget":null}}`)
		case "Bearer free":
			fmt.Fprint(w, `{"data":{"limit":null,"limit_remaining":null,"usage":1.25}}`)
		case "Bearer broken":
			fmt.Fprint(w, `not json`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	c, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "budget")
	if err != nil || c.String() != "$7.40 of $10 left this week" || c.Low() {
		t.Errorf("budget: %q %v", c, err)
	}
	if gotAuth != "Bearer budget" {
		t.Errorf("header %q", gotAuth)
	}
	c, err = CheckOpenRouter(ctx, srv.Client(), srv.URL, "limit")
	if err != nil || c.String() != "$74.50 of $100 left this month" {
		t.Errorf("limit: %q %v", c, err)
	}
	c, err = CheckOpenRouter(ctx, srv.Client(), srv.URL, "free")
	if err != nil || c.String() != "used $1.25 and has no spending limit" {
		t.Errorf("free: %q %v", c, err)
	}
	if _, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "wrong"); !errors.Is(err, ErrRejected) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "broken"); err == nil {
		t.Error("broken answer: no error")
	}
	srv.Close()
	if _, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "budget"); !errors.Is(err, ErrOffline) {
		t.Errorf("closed server: %v", err)
	}
}

func TestCreditLow(t *testing.T) {
	if !(Credit{Known: true, Limit: 10, Remaining: 1.5}).Low() {
		t.Error("1.50 of 10 is low")
	}
	if (Credit{Known: true, Limit: 10, Remaining: 2.5}).Low() {
		t.Error("2.50 of 10 is not low")
	}
	if (Credit{Known: true}).Low() || (Credit{}).Low() {
		t.Error("no limit or unknown is not low")
	}
}

func TestChecksRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "checks.toml")
	at := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	in := Checks{"course-key": {Checked: at, Credit: Credit{Known: true, Limit: 10, Remaining: 7.4, Reset: "weekly"}}}
	if err := in.Save(path); err != nil {
		t.Fatal(err)
	}
	out := LoadChecks(path)
	got := out["course-key"]
	if !got.Checked.Equal(at) || got.Credit != in["course-key"].Credit {
		t.Errorf("got %+v", got)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "sk-") {
		t.Errorf("checks hold a key:\n%s", data)
	}
	if len(LoadChecks(filepath.Join(t.TempDir(), "none.toml"))) != 0 {
		t.Error("missing file gives checks")
	}
}

// Accepts: each way a new key comes in (keys add, setup, a course's
// install) is checked the same.
func TestAccepts(t *testing.T) {
	f := &File{}
	if err := f.Put(Key{Name: "course key", Kind: "openrouter", Value: "sk-or-v1-0123456789abcdef"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		k    Key
		want string
	}{
		{Key{Name: "x", Kind: "anthropic", Value: "sk-ant-oat01-0123456789abcdef"}, "the token of a Claude login"},
		{Key{Name: "x", Kind: "openrouter", Value: "sk-ant-api03-0123456789abcdef"}, "looks like a key for Anthropic, not for OpenRouter"},
		{Key{Name: "course key", Kind: "naver", Value: "abc0123456789"}, `your key "course key" is for OpenRouter, and this one is for naver`},
		{Key{Name: "x", Kind: "naver", Value: "abc 0123456789"}, "one word"},
		{Key{Name: "x", Kind: "Naver", Value: "abc0123456789"}, "cannot name a kind"},
	} {
		if err := f.Accepts(c.k); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v", c.k, err)
		}
		if err := f.Put(c.k); err == nil {
			t.Errorf("Put took %+v", c.k)
		}
	}
	if err := f.Put(Key{Name: "course key", Kind: "openrouter", Value: "sk-or-v1-fedcba9876543210"}); err != nil {
		t.Errorf("a new value for a key: %v", err)
	}
	if len(f.Keys) != 1 || len(f.OfKind("openrouter")) != 1 || len(f.OfKind("anthropic")) != 0 {
		t.Errorf("%+v", f.Keys)
	}
}

func TestCheckModel(t *testing.T) {
	for _, id := range []string{"openai/gpt-oss-20b", "z-ai/glm-5.3-flash:tee", "anthropic/claude-sonnet-5.5", "a/b@c_d"} {
		if err := CheckModel(id); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, id := range []string{"", "gpt-oss-20b", "a/b/c", "/gpt", "openai/", "-x/y", "a/b c", `a/"b`, "a/b\n", "a/" + strings.Repeat("b", 99), "a/{env:X}"} {
		if err := CheckModel(id); err == nil {
			t.Errorf("%q passes", id)
		}
	}
}

func TestLookUpModel(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/broken":
			fmt.Fprint(w, "not json")
		case "/gone":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			fmt.Fprint(w, `{"data":[
{"id":"openai/gpt-oss-20b","name":"OpenAI: gpt-oss-20b","context_length":131072,"top_provider":{"context_length":120000,"max_completion_tokens":32000},"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"short/answers","name":"Short","context_length":131072,"top_provider":{"context_length":131072,"max_completion_tokens":16384},"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"openai/gpt-oss-120b","context_length":131072,"supported_parameters":["tools"]},
{"id":"openai/gpt-oss-20b:batch","name":"batch","context_length":131072,"supported_parameters":["tools"],"endpoints":["/api/v1/batches"]},
{"id":"openai/gpt-oss-20b-chat","name":"chat","context_length":131072,"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions"]},
{"id":"openai/gpt-oss-21b","name":"no tools","context_length":131072,"supported_parameters":["max_tokens"]},
{"id":"tiny/model","name":"Tiny","context_length":8192,"supported_parameters":["tools"]}
]}`)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	look := func(path, id string) (Model, error) { return LookUpModel(ctx, srv.Client(), srv.URL+path, id) }

	// the smaller context of the two; a name, else the ID; no endpoints named: no check
	if m, err := look("/", "openai/gpt-oss-20b"); err != nil || m != (Model{"openai/gpt-oss-20b", "OpenAI: gpt-oss-20b", 120000}) {
		t.Errorf("%+v %v", m, err)
	}
	if m, err := look("/", "openai/gpt-oss-120b"); err != nil || m != (Model{"openai/gpt-oss-120b", "openai/gpt-oss-120b", 131072}) {
		t.Errorf("%+v %v", m, err)
	}
	for id, want := range map[string]string{
		"openai/gpt-oss-20b:batch": "the agents cannot talk with openai/gpt-oss-20b:batch through OpenRouter: kpc and kpo both need /api/v1/messages and /api/v1/chat/completions, and it serves only /api/v1/batches",
		"openai/gpt-oss-20b-chat":  "and it serves only /api/v1/chat/completions",
		"short/answers":            "short/answers writes at most 16384 tokens in one answer, and the agents may ask for 32000",
		"openai/gpt-oss-21b":       "openai/gpt-oss-21b cannot use tools",
		"tiny/model":               "tiny/model holds only 8192 tokens, and the agents need at least 100000",
		// only models the agents can take, closest first
		"openai/gpt-oss-2b":   "OpenRouter has no model of this ID: openai/gpt-oss-2b. Did you mean openai/gpt-oss-20b, openai/gpt-oss-120b?",
		"someone/else-entire": "OpenRouter has no model of this ID: someone/else-entire. Copy the ID from openrouter.ai/models",
		"no id":               `"no id" is not the ID of a model`,
	} {
		if _, err := look("/", id); err == nil || err.Error() != want && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := look("/", "someone/else"); !errors.Is(err, errUnknownModel) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := look("/broken", "openai/gpt-oss-20b"); err == nil || !strings.Contains(err.Error(), "not what kingo-pod expects") {
		t.Errorf("broken: %v", err)
	}
	if _, err := look("/gone", "openai/gpt-oss-20b"); err == nil || !strings.Contains(err.Error(), "OpenRouter answered with the error 503") {
		t.Errorf("gone: %v", err)
	}
	for _, a := range auth {
		if a != "" {
			t.Errorf("the request carries %q", a)
		}
	}
	srv.Close()
	if _, err := look("/", "openai/gpt-oss-20b"); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
}

// The choices live in models.toml, under a lock, and keys.toml stays as
// an older kp reads it (code review of 7q).
func TestChoices(t *testing.T) {
	dir := t.TempDir()
	path, lock := filepath.Join(dir, "models.toml"), filepath.Join(dir, "models.lock")
	if c, err := LoadChoices(path); err != nil || len(c) != 0 {
		t.Fatalf("no file: %v %v", c, err)
	}
	gpt := Model{"openai/gpt-oss-20b", "OpenAI: gpt-oss-20b", 131072}
	if err := ChangeChoices(path, lock, func(c Choices) { c["my-own"] = gpt; c["other"] = gpt }); err != nil {
		t.Fatal(err)
	}
	if err := ChangeChoices(path, lock, func(c Choices) { delete(c, "other") }); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "[key.my-own]\nmodel = 'openai/gpt-oss-20b'\nname = 'OpenAI: gpt-oss-20b'\ncontext = 131072\n") || strings.Contains(string(data), "other") {
		t.Errorf("models.toml:\n%s", data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// a change waits for the lock
	unlock, err := fsx.Lock(lock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- ChangeChoices(path, lock, func(c Choices) { c["late"] = gpt }) }()
	select {
	case err := <-done:
		t.Errorf("changed under the lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Errorf("after the lock: %v", err)
	}
	if c, _ := LoadChoices(path); len(c) != 2 {
		t.Errorf("after the lock: %v", c)
	}
	ChangeChoices(path, lock, func(c Choices) { delete(c, "late") })
	data, _ = os.ReadFile(path)
	// nothing changed: nothing is written
	os.WriteFile(path, append([]byte("# mine\n"), data...), 0o600)
	if err := ChangeChoices(path, lock, func(c Choices) { c["my-own"] = gpt }); err != nil {
		t.Errorf("the same choice again: %v", err)
	}
	if again, _ := os.ReadFile(path); !strings.HasPrefix(string(again), "# mine\n") {
		t.Errorf("written anew:\n%s", again)
	}
	os.WriteFile(path, data, 0o600)
	// a field of a later kp is no mistake
	os.WriteFile(path, append(data, []byte("output = 64000\n")...), 0o600)
	if c, err := LoadChoices(path); err != nil || c["my-own"] != gpt || len(c) != 1 {
		t.Errorf("%v %v", c, err)
	}
	for _, bad := range []string{"[key.x]\nmodel = 'gpt oss'\ncontext = 131072\n", "[key.x]\nmodel = 'a/b'\ncontext = 10\n", "[key.x\n"} {
		os.WriteFile(path, []byte(bad), 0o600)
		if _, err := LoadChoices(path); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// A model keeps nothing where an endpoint without Safety Retention takes
// tools; the request carries no key.
func TestKeepsNothing(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"data":[
{"model_id":"a/zdr","safety_retention":false,"supported_parameters":["tools"]},
{"model_id":"a/safety","safety_retention":true,"supported_parameters":["tools"]},
{"model_id":"a/notools","safety_retention":false,"supported_parameters":["max_tokens"]}
]}`)
	}))
	defer srv.Close()
	for id, want := range map[string]bool{"a/zdr": true, "a/safety": false, "a/notools": false, "a/other": false} {
		if got, err := KeepsNothing(context.Background(), srv.Client(), srv.URL, id); err != nil || got != want {
			t.Errorf("%s: %v %v", id, got, err)
		}
	}
	if slices.ContainsFunc(auth, func(a string) bool { return a != "" }) {
		t.Errorf("a key in the request: %v", auth)
	}
	srv.Close()
	if _, err := KeepsNothing(context.Background(), srv.Client(), srv.URL, "a/zdr"); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
}
