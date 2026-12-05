package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// touchLaptop is a laptop with the project practice and its key, where
// Touch ID's stand-in guards the keys (part 7d).
func touchLaptop(t *testing.T) (*laptop, *fakeenclave.Enclave, string) {
	t.Helper()
	l := newLaptop(t)
	e := &fakeenclave.Enclave{}
	l.enclave = e
	sockets, err := os.MkdirTemp("/tmp", "kps-") // a socket's path must be short; t.TempDir on a Mac is not
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockets) })
	l.sockets = sockets
	dir := practice(t, l)
	installed(t, l, "nono", "claude")
	if err := l.touchID("on"); err != nil {
		t.Fatal(err)
	}
	return l, e, dir
}

// touchID runs kp setup's switch; what it says goes to the result.
func (l *laptop) touchID(want string) error {
	a, _ := l.app()
	return a.touchID(context.Background(), want)
}

func (l *laptop) keysFileHolds(s string) bool {
	l.t.Helper()
	data, err := os.ReadFile(l.places.KeysFile())
	if err != nil {
		l.t.Fatal(err)
	}
	return strings.Contains(string(data), s)
}

// envOf is an environment as a lookup.
func envOf(list []string) func(string) string {
	m := map[string]string{}
	for _, kv := range list {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return func(k string) string { return m[k] }
}

// On and off; what lists, shows and checks keys asks for no finger; kp
// keys check does, once; kp keys get outside a session refuses; off asks
// once for every key.
func TestTouchIDOnAndOff(t *testing.T) {
	l, e, _ := touchLaptop(t)
	if l.keysFileHolds(goodKey) || !l.keysFileHolds("[seal]") {
		t.Fatal("keys.toml holds the key, or no seal")
	}
	for _, args := range [][]string{{"keys"}, {"status"}, {"projects"}, {"doctor"}, {"kpc", "~/projects/practice"}} {
		if args[0] == "kpc" { // a dry run opens no key
			l.env["KINGO_DRY_RUN"] = "1"
		}
		r := l.run("", args...)
		delete(l.env, "KINGO_DRY_RUN")
		if e.Count() != 0 {
			t.Fatalf("%v opened the keys: %d %s %s", args, r.code, r.out, r.err)
		}
		if args[0] == "keys" && !strings.Contains(r.out, "Your keys (Touch ID guards them)\n  course key     openrouter · sk-or-v1-…3f9a") {
			t.Errorf("kp keys: %s", r.out)
		}
	}
	if r := l.run("", "keys", "check"); r.code != 0 || e.Count() != 1 || !strings.Contains(r.out, "$7.40 of $10 left this week") {
		t.Errorf("check: %d opens, %s %s", e.Count(), r.out, r.err)
	}
	if r := l.run("", "keys", "get", "course key"); r.code == 0 || r.out != "" || e.Count() != 1 || !strings.Contains(r.err, "Start the agent again") {
		t.Errorf("get without a session: %d opens, %q %s", e.Count(), r.out, r.err)
	}
	if r := l.run("naver-0123456789abcdef\n", "keys", "add", "mine", "--kind", "naver"); r.code != 0 || e.Count() != 1 || l.keysFileHolds("naver-0123456789abcdef") {
		t.Errorf("add: %d opens, %s %s", e.Count(), r.out, r.err)
	}
	a, out := l.app()
	if err := a.touchID(context.Background(), "on"); err != nil || !strings.Contains(out.String(), "already") {
		t.Errorf("on again: %v %s", err, out)
	}
	a, out = l.app()
	if err := a.touchID(context.Background(), "off"); err != nil || e.Count() != 2 || !strings.Contains(out.String(), "✓ Touch ID no longer guards your keys.") {
		t.Fatalf("off: %v, %d opens, %s", err, e.Count(), out)
	}
	if !l.keysFileHolds(goodKey) || !l.keysFileHolds("naver-0123456789abcdef") || l.keysFileHolds("[seal]") {
		t.Error("off: keys.toml")
	}
	if r := l.run("", "keys", "get", "course key"); r.out != goodKey || e.Count() != 2 {
		t.Errorf("get without Touch ID: %d opens, %q", e.Count(), r.out)
	}
}

// Touch ID only where it can be: a Mac with macOS 14 or newer, or a
// stand-in; the flag takes on and off.
func TestTouchIDWhere(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	l.run(goodKey+"\n", "keys", "add", "course key")
	if err := l.touchID("on"); err == nil || !strings.Contains(err.Error(), "macOS 14 or newer") {
		t.Errorf("Linux: %v", err)
	}
	if r := l.run("", "setup", "--yes", "--touch-id", "maybe"); r.code != 2 || !strings.Contains(r.err, "--touch-id takes on or off") {
		t.Errorf("--touch-id maybe: %d %s", r.code, r.err)
	}
}

// One finger at a start: the check of the key and the session share it;
// nono's environment names the session, which gives the key as keys.toml
// holds it, also one replaced during the session, and goes with the
// session; the agent's variables never name it.
func TestTouchIDAtAStart(t *testing.T) {
	l, e, dir := touchLaptop(t)
	other := strings.Replace(goodKey, "3f9a", "4e8b", 1)
	var got []string
	l.during = func() {
		v, err := keys.Fetch(envOf(l.execEnv), "course-key")
		got = append(got, fmt.Sprint(v, err))
		// replaced meanwhile (the fake OpenRouter takes only goodKey)
		f, _ := keys.Load(l.places.KeysFile())
		f.Put(keys.Key{Name: "course key", Kind: "openrouter", Value: other})
		if err := f.Save(l.places.KeysFile()); err != nil {
			t.Error(err)
		}
		v, err = keys.Fetch(envOf(l.execEnv), "course-key")
		got = append(got, fmt.Sprint(v, err))
	}
	if r := l.run("", "kpc", dir); r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	if e.Count() != 1 || len(got) != 2 || got[0] != goodKey+"<nil>" || got[1] != other+"<nil>" {
		t.Errorf("%d opens; the session gave %q", e.Count(), got)
	}
	env := strings.Join(l.execEnv, "\n")
	if strings.Contains(env, goodKey) || !strings.Contains(env, keys.SessionVar+"=") || !strings.Contains(env, keys.TokenVar+"=") {
		t.Errorf("nono's environment:\n%s", env)
	}
	if profile, _ := os.ReadFile(profileFile(t, l, "kingo-claude-course-key")); strings.Contains(string(profile), "KINGO_KEY") || !strings.Contains(string(profile), "cmd://kingo_key") {
		t.Errorf("the profile lets the session's variables reach the agent:\n%s", profile)
	}
	if _, err := keys.Fetch(envOf(l.execEnv), "course-key"); err == nil {
		t.Error("the session outlived the agent")
	}

	// Touch ID cancelled: no agent
	e.Err = keys.ErrCancelled
	l.exec, l.during = nil, nil
	if r := l.run("", "kpc", dir); r.code == 0 || l.exec != nil || !strings.Contains(r.err, "Touch ID was cancelled, so kingo-pod could not open your keys. The agent did not start") {
		t.Errorf("cancelled: %d %s %v", r.code, r.err, l.exec)
	}
}

// answerSetAside answers kp setup's question whether to set the locked
// keys aside, for the test.
func answerSetAside(t *testing.T, yes bool) {
	old := askSetAside
	askSetAside = func(*App, error) (bool, error) { return yes, nil }
	t.Cleanup(func() { askSetAside = old })
}

// Keys that Touch ID locked on another Mac: no path that saves deletes
// them; kp setup --touch-id off sets them aside after a yes, and the
// student pastes the key again.
func TestTouchIDFromAnotherMac(t *testing.T) {
	l, _, _ := touchLaptop(t)
	if keys.ThisHost() == "" {
		t.Skip("this computer has no id")
	}
	data, _ := os.ReadFile(l.places.KeysFile())
	os.WriteFile(l.places.KeysFile(), []byte(strings.Replace(string(data), "host = '"+keys.ThisHost()+"'", "host = 'another-mac'", 1)), 0o600)
	if !l.keysFileHolds("another-mac") {
		t.Fatalf("no foreign host in:\n%s", data)
	}
	r := l.run(goodKey+"\n", "keys", "add", "new key")
	if r.code == 0 || !strings.Contains(r.err, "Touch ID guarded your keys on another Mac, and this Mac cannot open them. Nothing changed. To set them aside and paste them again, run in a terminal: kp setup --touch-id off") {
		t.Fatalf("add: %d %s %s", r.code, r.out, r.err)
	}
	if err := l.touchID("off"); err == nil || !strings.Contains(err.Error(), "In a terminal, kp setup --touch-id off offers to set your locked keys aside") {
		t.Errorf("off without a terminal: %v", err)
	}
	answerSetAside(t, true)
	a, out := l.app()
	if err := a.touchID(context.Background(), "off"); err != nil || !strings.Contains(out.String(), `✓ kingo-pod set aside "course key", in ~/.config/kingo-pod/keys.toml.locked-2027-03-02-1140. Paste them again`) {
		t.Fatalf("off: %v %s", err, out)
	}
	if r := l.run(goodKey+"\n", "keys", "add", "course key"); r.code != 0 {
		t.Fatalf("add again: %d %s", r.code, r.err)
	}
	if f, err := keys.Load(l.places.KeysFile()); err != nil || f.Seal != nil || len(f.Keys) != 1 || f.Keys[0].Value != goodKey {
		t.Errorf("%+v %v", f, err)
	}
}

// Off when Touch ID fails, whatever the cause: it names the cause, and
// only after a yes sets the keys aside; nothing is ever deleted.
func TestTouchIDOffWhenItFails(t *testing.T) {
	l, e, _ := touchLaptop(t)
	for _, fail := range []error{keys.ErrCancelled, keys.ErrNotInEnclave, errors.New("Touch ID could not open your keys: Biometry is locked out.")} {
		e.Err = fail
		answerSetAside(t, false)
		a, out := l.app()
		if err := a.touchID(context.Background(), "off"); err != nil || !strings.Contains(out.String(), "Nothing changed.") || !l.keysFileHolds("[seal]") {
			t.Fatalf("%v, no: %v %s", fail, err, out)
		}
	}
	answerSetAside(t, true)
	a, out := l.app()
	if err := a.touchID(context.Background(), "off"); err != nil || !strings.Contains(out.String(), `✓ kingo-pod set aside "course key"`) {
		t.Fatalf("yes: %v %s", err, out)
	}
	aside, _ := os.ReadFile(l.places.KeysFile() + ".locked-2027-03-02-1140")
	if !strings.Contains(string(aside), "[seal]") || l.keysFileHolds("[seal]") {
		t.Errorf("set aside:\n%s", aside)
	}
}

// Not while an agent runs: its way to its key was set at its start.
func TestTouchIDWaitsForTheAgents(t *testing.T) {
	l, _, _ := touchLaptop(t)
	a, _ := l.app()
	unlock, err := fsx.LockShared(a.agentsLock())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := l.touchID("off"); err == nil || !strings.Contains(err.Error(), "Close your agents first") {
		t.Errorf("%v", err)
	}
	for in, want := range map[string]string{" ON ": "on", "Off": "off", "": ""} {
		if got, err := touchIDValue(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

// Turning Touch ID on and off changes nothing the apps hold: the stamp
// of the key stands in for it, and nothing opens it.
func TestTouchIDKeepsTheAppsAsTheyAre(t *testing.T) {
	l, e, dir := touchLaptop(t)
	stamp := func() string {
		a, _ := l.app()
		pl, _ := a.loadProjects()
		var p *project.Project
		for i := range pl.Projects {
			if pl.Projects[i].Dir == dir {
				p = &pl.Projects[i]
			}
		}
		p.Keys = map[string]string{"openrouter": "course key"}
		ks, err := a.appKeys(p, &course.Spec{Apps: course.Apps{From: "2.0.0"}})
		if err != nil || len(ks) != 1 {
			t.Fatalf("%+v %v", ks, err)
		}
		return ks[0].Sum
	}
	on := stamp()
	if err := l.touchID("off"); err != nil {
		t.Fatal(err)
	}
	if off := stamp(); off != on || e.Count() != 1 {
		t.Errorf("stamp %q on, %q off; %d opens (off's one)", on, off, e.Count())
	}
}

// kp update gets age-plugin-se on a Mac whose keys Touch ID guards, so a
// start offline after a new pin opens them.
func TestTouchIDUpdateGetsThePlugin(t *testing.T) {
	l, _, _ := touchLaptop(t)
	installed(t, l, versions.Names...)
	a, _ := l.app()
	err := a.updatePrograms(context.Background())
	if err == nil || !strings.Contains(err.Error(), versions.Label("age-plugin-se")) {
		t.Errorf("kp update did not try age-plugin-se: %v", err)
	}
}
