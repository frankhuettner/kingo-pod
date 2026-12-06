package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/logx"
	"github.com/frankhuettner/kingo-pod/v2/internal/machine"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
)

const goodKey = "sk-or-v1-0123456789abcdef0123456789abcdef3f9a"

// Anthropic's: one it takes, and one it takes only with a workspace.
const (
	anthropicKey = "sk-ant-api03-0123456789abcdef0123456789abcdefAb12"
	workspaceKey = "sk-ant-api03-ffffffffffffffffffffffffffffffffWs99"
)

// fakeModels is OpenRouter's list of models, as the fake OpenRouter gives
// it (part 7q): models the agents can take, one only for batches, one
// without tools and one too small.
const fakeModels = `{"data":[
{"id":"z-ai/glm-5.3-flash","name":"Z.ai: GLM 5.3 Flash","context_length":1048576,"top_provider":{"context_length":1048576},"supported_parameters":["max_tokens","tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"openai/gpt-oss-20b","name":"OpenAI: gpt-oss-20b","context_length":131072,"top_provider":{"context_length":131072},"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"anthropic/claude-sonnet-5.5","name":"Anthropic: Claude Sonnet 5.5","context_length":1000000,"top_provider":{"context_length":1000000},"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"anthropic/claude-sonnet-5.5:batch","name":"Anthropic: Claude Sonnet 5.5 (batch)","context_length":1000000,"supported_parameters":["tools"],"endpoints":["/api/v1/batches"]},
{"id":"mistralai/pixtral-large-2502","name":"Mistral: Pixtral Large","context_length":131072,"supported_parameters":["max_tokens"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"tiny/small-8k","name":"Tiny 8k","context_length":8192,"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"mid/64k","name":"Mid 64k","context_length":65536,"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]},
{"id":"keeps/everything","name":"Keeps Everything","context_length":200000,"supported_parameters":["tools"],"endpoints":["/api/v1/chat/completions","/api/v1/messages"]}
]}`

// fakeZDR is OpenRouter's list of endpoints without data retention: none
// for keeps/everything.
const fakeZDR = `{"data":[
{"model_id":"z-ai/glm-5.3-flash","safety_retention":false,"supported_parameters":["tools"]},
{"model_id":"openai/gpt-oss-20b","safety_retention":false,"supported_parameters":["tools"]},
{"model_id":"anthropic/claude-sonnet-5.5","safety_retention":false,"supported_parameters":["tools"]},
{"model_id":"keeps/everything","safety_retention":true,"supported_parameters":["tools"]}
]}`

// laptop is one fake laptop: a home folder that lasts across commands,
// and a fake OpenRouter.
type laptop struct {
	t         *testing.T
	places    places.Places
	srv       *httptest.Server
	tls       *httptest.Server // a course's server, with https (tlsServer)
	encrypted bool
	env       map[string]string
	goos      string
	cwd       string
	parent    []string
	exec      []string // argv of the last start of nono
	execEnv   []string
	execDir   string
	during    func() // what the agent does in the session
	exitCode  int    // and how it ends
	opened    string // the folder kingo showed
	commands  [][]string
	root      bool
	machine   machine.Info
	restarts  [][]string                                                             // kingo update started another kingo
	terminal  [][]string                                                             // programs run in the terminal (sudo apt-get)
	wsl       bool                                                                   // Linux inside Windows
	output    func(ctx context.Context, name string, args ...string) ([]byte, error) // App.Output; nil: none
	needs     []string                                                               // packages the browser lacks (Linux)
	podman    apps.Runner                                                            // nil: no Podman on this laptop
	enclave   keys.Enclave                                                           // Touch ID's stand-in (part 7d); nil: the real one
	sockets   string                                                                 // the folder of the sessions' sockets; "": kp's
	models    string                                                                 // OpenRouter's list of models; "": the fake one
	lookup    func()                                                                 // what happens while kp looks up a model
	zdr       string                                                                 // OpenRouter's endpoints without data retention; "": the fake one
}

func newLaptop(t *testing.T) *laptop {
	home, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var is a link to /private/var
	if err != nil {
		t.Fatal(err)
	}
	p, err := places.From(home, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	lap := &laptop{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/models" { // OpenRouter's, for anyone: no key in the request
			if r.Header.Get("Authorization") != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if l := lap; l.lookup != nil {
				l.lookup()
			}
			fmt.Fprint(w, fakeModels)
			return
		}
		if r.URL.Path == "/api/v1/endpoints/zdr" {
			fmt.Fprint(w, fakeZDR)
			return
		}
		if r.URL.Path == "/v1/models" { // Anthropic's
			switch {
			case r.Header.Get("anthropic-version") == "":
				w.WriteHeader(http.StatusBadRequest)
			case r.Header.Get("Authorization") == "Bearer "+anthropicKey:
				fmt.Fprint(w, `{"data":[]}`)
			case r.Header.Get("Authorization") == "Bearer "+workspaceKey:
				w.WriteHeader(http.StatusBadRequest)
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+goodKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":{"usage":2.6,"effective_budget":{"limit_usd":10,"remaining_usd":7.4,"reset_interval":"weekly","spend_usd":2.6}}}`)
	}))
	t.Cleanup(srv.Close)
	// no question to GitHub: nothing answers here (TestStatus… name their own)
	env := map[string]string{"KINGO_UPDATE_FROM": "http://127.0.0.1:1/install.sh"}
	*lap = laptop{t: t, places: p, srv: srv, encrypted: true, env: env, goos: "darwin", cwd: p.Home,
		machine: machine.Info{Kind: "Mac", System: "macOS 27.2.1", Chip: "Apple M3", Cores: 8,
			MemTotal: 16 << 30, MemUsed: 8 << 30, DiskTotal: 500e9, DiskFree: 200e9}}
	return lap
}

// localOnly is a client that reaches this laptop only: no test downloads
// a browser, nor asks GitHub or OpenRouter.
func localOnly(c *http.Client) *http.Client {
	next := c.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if !onThisLaptop(r.URL.String(), false) && !(r.URL.Scheme == "https" && r.URL.Host == "127.0.0.1:"+r.URL.Port()) {
			return nil, fmt.Errorf("a test may not reach %s", r.URL.Host)
		}
		return next.RoundTrip(r)
	})}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// helper plays the helpers of the system (App.Output): fdesetup says
// FileVault is on, or off (l.encrypted); the others are l.output's.
func (l *laptop) helper(ctx context.Context, name string, args ...string) ([]byte, error) {
	switch {
	case name == "/usr/bin/fdesetup" && l.encrypted:
		return []byte("FileVault is On.\n"), nil
	case name == "/usr/bin/fdesetup":
		return []byte("FileVault is Off.\n"), nil
	case l.output != nil:
		return l.output(ctx, name, args...)
	}
	return nil, errors.New("exec: " + name + ": not found")
}

func (l *laptop) run(stdin string, args ...string) result {
	l.t.Helper()
	log, closeLog := logx.Open(l.places.LogFile())
	var out, errb bytes.Buffer
	a := l.newApp(stdin, &out, &errb, log)
	code := a.Run(args)
	closeLog()
	data, _ := os.ReadFile(l.places.LogFile())
	return result{code, out.String(), errb.String(), string(data)}
}

// app is kingo on this laptop, for a test that calls it directly (a menu
// that needs a terminal); what it says goes to out.
func (l *laptop) app() (*App, *bytes.Buffer) {
	log, closeLog := logx.Open(l.places.LogFile())
	l.t.Cleanup(func() { closeLog() })
	var out bytes.Buffer
	return l.newApp("", &out, &out, log), &out
}

func (l *laptop) newApp(stdin string, out, errb *bytes.Buffer, log *slog.Logger) *App {
	a := &App{
		In: strings.NewReader(stdin), Out: out, Err: errb,
		Getenv: func(k string) string { return l.env[k] }, Places: l.places, Log: log,
		HTTP: localOnly(l.client()), OpenRouterURL: l.srv.URL, AnthropicURL: l.srv.URL + "/v1/models",
		ModelsURL: cmp.Or(l.models, l.srv.URL+"/api/v1/models"),
		ZDRURL:    cmp.Or(l.zdr, l.srv.URL+"/api/v1/endpoints/zdr"),
		Now:       func() time.Time { return time.Date(2027, 3, 2, 11, 40, 0, 0, time.Local) },
		GOOS:      l.goos,
		WSL:       l.wsl,
		Cwd:       func() (string, error) { return l.cwd, nil },
		Environ:   func() []string { return l.parent },
		Spawn: func(dir, path string, argv, env []string) (int, error) {
			l.exec, l.execEnv, l.execDir = argv, env, dir
			if l.during != nil {
				l.during()
			}
			return l.exitCode, nil
		},
		Open: func(dir string) error { l.opened = dir; return nil },
		Root: func() bool { return l.root },
		Command: func(name string, args ...string) error {
			l.commands = append(l.commands, append([]string{name}, args...))
			return nil
		},
		Output: l.helper,
		WinDir: "/mnt/c/Windows", // never the host's
		Restart: func(path string, argv []string) error {
			l.restarts = append(l.restarts, append([]string{path}, argv...))
			return nil
		},
		Laptop: func(context.Context) machine.Info { return l.machine },
		Terminal: func(name string, args ...string) error {
			l.terminal = append(l.terminal, append([]string{name}, args...))
			return nil
		},
		BrowserNeeds: func(context.Context, string) []string { return l.needs },
		Podman:       l.podman,
		FindPodman:   func() (string, error) { return "", apps.ErrNoPodman },
		Enclave:      l.enclave,
		KeyPeer:      func(int) error { return nil }, // the test asks from its own process
		KeySockets:   l.sockets,
	}
	a.DiskEncrypted = a.diskCheck()
	return a
}

func TestKeysWithoutKeys(t *testing.T) {
	l := newLaptop(t)
	r := l.run("", "keys")
	if r.code != 0 || !strings.Contains(r.out, `You have no keys yet. Add one: kp keys add "course key"`) {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "help"); !strings.Contains(r.out, "kp keys") {
		t.Errorf("help lacks kp keys:\n%s", r.out)
	}
}

func TestKeysAddGetCheckRemove(t *testing.T) {
	l := newLaptop(t)
	l.encrypted = false
	r := l.run(goodKey+"\n", "keys", "add", "course key")
	if r.code != 0 {
		t.Fatalf("add: %d %q %q", r.code, r.out, r.err)
	}
	for _, want := range []string{`✓ kingo-pod saved your OpenRouter key "course key" (sk-or-v1-…3f9a).`, "$7.40 of $10 left this week", "Your disk is not encrypted"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("add output lacks %q:\n%s", want, r.out)
		}
	}
	fi, err := os.Stat(l.places.KeysFile())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("keys.toml: %v %v", fi, err)
	}

	r = l.run("", "keys", "get", "course-key")
	if r.code != 0 || r.out != goodKey {
		t.Errorf("get: %d %q", r.code, r.out)
	}
	if r := l.run("", "keys", "get", "nope"); r.code != 1 {
		t.Errorf("get nope: %d", r.code)
	}

	r = l.run("", "keys")
	if !strings.Contains(r.out, "course key") || !strings.Contains(r.out, "sk-or-v1-…3f9a") || !strings.Contains(r.out, "checked today 11:40") {
		t.Errorf("list:\n%s", r.out)
	}
	if strings.Contains(r.out, goodKey) {
		t.Errorf("list shows the key:\n%s", r.out)
	}

	r = l.run("", "keys", "check")
	if r.code != 0 || !strings.Contains(r.out, `✓ Your key "course key" has $7.40 of $10 left this week.`) {
		t.Errorf("check: %d %q %q", r.code, r.out, r.err)
	}

	r = l.run("", "keys", "remove", "course key")
	if r.code != 1 || !strings.Contains(r.err, "--yes") {
		t.Errorf("remove without --yes: %d %q", r.code, r.err)
	}
	r = l.run("", "keys", "remove", "course key", "--yes")
	if r.code != 0 || !strings.Contains(r.out, `✓ kingo-pod removed your key "course key".`) {
		t.Errorf("remove: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys"); !strings.Contains(r.out, "You have no keys yet") {
		t.Errorf("after remove:\n%s", r.out)
	}

	log, _ := os.ReadFile(l.places.LogFile())
	if strings.Contains(string(log), goodKey) {
		t.Errorf("log holds the key:\n%s", log)
	}
}

func TestKeysAddRejectedKey(t *testing.T) {
	l := newLaptop(t)
	r := l.run("sk-or-v1-wrongwrongwrongwrong\n", "keys", "add", "course key")
	if r.code != 1 || !strings.Contains(r.err, "OpenRouter does not accept this key") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
	if _, err := os.Stat(l.places.KeysFile()); err == nil {
		t.Error("a rejected key was saved")
	}
}

func TestKeysAddTwice(t *testing.T) {
	l := newLaptop(t)
	l.run(goodKey+"\n", "keys", "add", "course key")
	r := l.run(goodKey+"\n", "keys", "add", "Course Key")
	if r.code != 1 || !strings.Contains(r.err, "--replace") {
		t.Errorf("second add: %d %q", r.code, r.err)
	}
	r = l.run(goodKey+"\n", "keys", "add", "Course Key", "--replace")
	if r.code != 0 {
		t.Errorf("replace: %d %q", r.code, r.err)
	}
	if r := l.run("", "keys"); strings.Count(r.out, "openrouter") != 1 || !strings.Contains(r.out, "Course Key") {
		t.Errorf("after replace:\n%s", r.out)
	}
}

func TestKeysAddOffline(t *testing.T) {
	l := newLaptop(t)
	l.srv.Close()
	r := l.run(goodKey+"\n", "keys", "add", "course key")
	if r.code != 0 || !strings.Contains(r.out, "could not reach OpenRouter") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "keys"); !strings.Contains(r.out, "not checked yet") {
		t.Errorf("list:\n%s", r.out)
	}
}

func TestKeysBadInput(t *testing.T) {
	l := newLaptop(t)
	if r := l.run("", "keys", "add", "a/b"); r.code != 2 {
		t.Errorf("bad name: %d %q", r.code, r.err)
	}
	if r := l.run("", "keys", "add", "course key"); r.code != 1 || !strings.Contains(r.err, "no key") {
		t.Errorf("empty input: %d %q", r.code, r.err)
	}
	if r := l.run("", "keys", "add"); r.code != 2 {
		t.Errorf("no name: %d %q", r.code, r.err)
	}
}

func TestTestURL(t *testing.T) {
	for v, want := range map[string]string{
		"":                           "https://openrouter.ai/api/v1/key",
		"http://127.0.0.1:8080/key":  "http://127.0.0.1:8080/key",
		"https://evil.example/steal": "https://openrouter.ai/api/v1/key",
		// as the HTTP client reads them, these go to example.com
		"http://127.0.0.1:1@example.com/key":   "https://openrouter.ai/api/v1/key",
		"http://127.0.0.1:@example.com/key":    "https://openrouter.ai/api/v1/key",
		"http://127.0.0.1:80.example.com/key":  "https://openrouter.ai/api/v1/key",
		"http://127.0.0.1:8080\\@example.com/": "https://openrouter.ai/api/v1/key",
		"file:///tmp/key":                      "https://openrouter.ai/api/v1/key",
	} {
		if got := testURL(func(string) string { return v }, "KINGO_OPENROUTER_URL", keys.OpenRouterURL); got != want {
			t.Errorf("%q: got %q", v, got)
		}
	}
}

func TestWhen(t *testing.T) {
	now := time.Date(2027, 3, 2, 11, 40, 0, 0, time.Local)
	for at, want := range map[time.Time]string{
		now.Add(-time.Hour):      "today 10:40",
		now.Add(-20 * time.Hour): "yesterday 15:40",
		now.AddDate(0, 0, -5):    "25 Feb",
		now.AddDate(-1, 0, 0):    "2 Mar 2026",
	} {
		if got := when(at, now); got != want {
			t.Errorf("when(%v) = %q, want %q", at, got, want)
		}
	}
}

// Keys of any kind: OpenRouter's and Anthropic's kingo tells by their
// beginning and checks; any other it keeps as given, once told its kind.
func TestKeysOfAnyKind(t *testing.T) {
	l := newLaptop(t)
	r := l.run(anthropicKey+"\n", "keys", "add", "claude")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod saved your Anthropic key \"claude\" (sk-ant-…Ab12).\n  Anthropic accepts it.\n  Anthropic keeps what your agent sends with this key for up to 30 days.\n") {
		t.Fatalf("anthropic: %d %s %s", r.code, r.out, r.err)
	}
	r = l.run("naver-0123456789abcdef\n", "keys", "add", "naver")
	if r.code != 1 || !strings.Contains(r.err, `kingo-pod cannot tell what this key is for. Say it: kp keys add "naver" --kind <what>, for example --kind naver`) {
		t.Errorf("unknown: %d %s", r.code, r.err)
	}
	r = l.run("naver-0123456789abcdef\n", "keys", "add", "naver", "--kind", "naver")
	if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod saved your naver key \"naver\" (naver-…cdef).\n  kingo-pod cannot ask naver whether the key works. It keeps the key as you gave it.\n") || strings.Contains(r.out, "30 days") {
		t.Errorf("naver: %d %s %s", r.code, r.out, r.err)
	}
	r = l.run(workspaceKey+"\n", "keys", "add", "work")
	if r.code != 0 || !strings.Contains(r.out, "! Anthropic wants the workspace of this key in each request.") {
		t.Errorf("workspace: %d %s %s", r.code, r.out, r.err)
	}

	for _, c := range []struct {
		stdin string
		args  []string
		want  string
	}{
		{"sk-ant-api03-0000000000000000000000000000000000\n", []string{"bad"}, "Anthropic does not accept this key. Nothing changed. Copy all of the key and try again"},
		{goodKey + "\n", []string{"x", "--kind", "anthropic"}, "this looks like a key for OpenRouter, not for Anthropic. Nothing changed"},
		{"sk-ant-oat01-0123456789abcdef\n", []string{"x"}, "this is the token of a Claude login, not an API key. To use your Claude subscription, start Claude Code with kpcl"},
		{"sk-or-v1-0123 4567\n", []string{"x"}, "a key is one word of letters, digits and signs"},
		{goodKey + "\n", []string{"claude", "--replace"}, `your key "claude" is for Anthropic, and this one is for OpenRouter. Nothing changed. Give the new key a name of its own`},
		{goodKey + "\n", []string{"x", "--kind", "Open AI"}, `"Open AI" cannot name a kind of key`},
	} {
		r := l.run(c.stdin, append([]string{"keys", "add"}, c.args...)...)
		if r.code == 0 || !strings.Contains(r.err, c.want) {
			t.Errorf("%v: %d %s", c.args, r.code, r.err)
		}
	}

	r = l.run("", "keys")
	for _, want := range []string{
		"claude         anthropic · sk-ant-…Ab12 · Anthropic accepts it (checked today 11:40)",
		"naver          naver · naver-…cdef · kingo-pod does not check this kind",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("list lacks %q:\n%s", want, r.out)
		}
	}
	r = l.run("", "keys", "check")
	for _, want := range []string{
		"✓ Anthropic accepts your key \"claude\".",
		"· kingo-pod cannot ask naver whether your key \"naver\" works.",
		"✗ kingo-pod found a problem with your key \"work\". Anthropic wants the workspace of this key in each request.",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("check lacks %q:\n%s", want, r.out)
		}
	}
	if r = l.run("", "keys", "get", "naver"); r.out != "naver-0123456789abcdef" {
		t.Errorf("get: %q", r.out)
	}
}

// client reaches the fake OpenRouter, and a course's server with https
// when the test has one: its client trusts that server's certificate.
func (l *laptop) client() *http.Client {
	if l.tls != nil {
		return l.tls.Client()
	}
	return l.srv.Client()
}

// kp keys add checks the disk while it checks the key: the student waits
// once (code review of 7p).
func TestKeysAddChecksDiskAlongside(t *testing.T) {
	l := newLaptop(t)
	a, out := l.app()
	a.In = strings.NewReader(goodKey + "\n")
	diskAsked, keyAsked := make(chan struct{}), make(chan struct{})
	a.DiskEncrypted = func(context.Context) diskState {
		close(diskAsked)
		select {
		case <-keyAsked:
		case <-time.After(5 * time.Second):
			t.Error("the disk's check waited for nothing")
		}
		return diskState{known: true, problem: notEncrypted, advice: "Turn it on."}
	}
	next, keyOnce := l.client().Transport, sync.OnceFunc(func() { close(keyAsked) })
	a.HTTP = localOnly(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		select {
		case <-diskAsked:
		case <-time.After(2 * time.Second):
			t.Error("the key's check came before the disk's")
		}
		keyOnce()
		return next.RoundTrip(r)
	})})
	if code := a.Run([]string{"keys", "add", "course key"}); code != 0 || !strings.Contains(out.String(), "It has $7.40") || !strings.Contains(out.String(), "! Your disk is not encrypted.") {
		t.Errorf("%d %s", code, out.String())
	}
}
