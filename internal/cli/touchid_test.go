package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

// touchLaptop is a laptop with the project practice and its key, where
// Touch ID's stand-in can guard the keys (part 7d).
func touchLaptop(t *testing.T) (*laptop, *fakeenclave.Enclave, string) {
	t.Helper()
	l := newLaptop(t)
	e := &fakeenclave.Enclave{Host: thisHost()}
	l.enclave, l.env[testPlugin] = e, "stand-in"
	dir := practice(t, l)
	return l, e, dir
}

func keysFileHolds(t *testing.T, l *laptop, s string) bool {
	t.Helper()
	data, err := os.ReadFile(l.places.KeysFile())
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(data), s)
}

// On and off with kp setup; what lists, shows and checks keys asks for
// no finger; kp keys check, kp keys get outside a session, and off do.
func TestTouchIDOnAndOff(t *testing.T) {
	l, e, _ := touchLaptop(t)
	installed(t, l, "nono", "claude")
	a, out := l.app()
	if err := a.touchID(context.Background(), true); err != nil || !strings.Contains(out.String(), "✓ Touch ID guards your keys now.") {
		t.Fatalf("on: %v %s", err, out)
	}
	if keysFileHolds(t, l, goodKey) || !keysFileHolds(t, l, "[seal]") {
		t.Fatal("keys.toml holds the key")
	}
	for _, args := range [][]string{{"keys"}, {"status"}, {"projects"}, {"doctor"}, {"kpc", "~/projects/practice"}} {
		if args[0] == "kpc" { // a dry run opens no key
			l.env["KINGO_DRY_RUN"] = "1"
		}
		r := l.run("", args...)
		delete(l.env, "KINGO_DRY_RUN")
		if e.Opens != 0 {
			t.Fatalf("%v opened a key: %d %s %s", args, r.code, r.out, r.err)
		}
		if args[0] == "keys" && !strings.Contains(r.out, "Your keys (Touch ID guards them)\n  course key     openrouter · sk-or-v1-…3f9a") {
			t.Errorf("kp keys: %s", r.out)
		}
	}
	if r := l.run("", "keys", "check"); r.code != 0 || e.Opens != 1 || !strings.Contains(r.out, "$7.40 of $10 left this week") {
		t.Errorf("check: %d opens, %s %s", e.Opens, r.out, r.err)
	}
	if r := l.run("", "keys", "get", "course key"); r.code != 0 || r.out != goodKey || e.Opens != 2 {
		t.Errorf("get: %d opens, %q %s", e.Opens, r.out, r.err)
	}
	// a new key is locked when it is saved, without Touch ID
	if r := l.run("naver-0123456789abcdef\n", "keys", "add", "mine", "--kind", "naver"); r.code != 0 || e.Opens != 2 || keysFileHolds(t, l, "naver-0123456789abcdef") {
		t.Errorf("add: %d opens, %s %s", e.Opens, r.out, r.err)
	}
	a, out = l.app()
	if err := a.touchID(context.Background(), true); err != nil || !strings.Contains(out.String(), "already") {
		t.Errorf("on again: %v %s", err, out)
	}
	a, out = l.app()
	if err := a.touchID(context.Background(), false); err != nil || e.Opens != 4 || !strings.Contains(out.String(), "Touch ID asks 2 times") || !strings.Contains(out.String(), "✓ Touch ID no longer guards your keys.") {
		t.Fatalf("off: %v, %d opens, %s", err, e.Opens, out)
	}
	if !keysFileHolds(t, l, goodKey) || !keysFileHolds(t, l, "naver-0123456789abcdef") || keysFileHolds(t, l, "[seal]") {
		t.Error("off: keys.toml")
	}
	if r := l.run("", "keys", "get", "course key"); r.out != goodKey || e.Opens != 4 {
		t.Errorf("get without Touch ID: %d opens, %q", e.Opens, r.out)
	}
}

// Touch ID only where it can be: a Mac with macOS 14 or newer, or the
// tests' stand-in; the flag takes on and off.
func TestTouchIDWhere(t *testing.T) {
	l := newLaptop(t)
	l.goos = "linux"
	l.run(goodKey+"\n", "keys", "add", "course key")
	a, _ := l.app()
	if err := a.touchID(context.Background(), true); err == nil || !strings.Contains(err.Error(), "macOS 14 or newer") {
		t.Errorf("Linux: %v", err)
	}
	if r := l.run("", "setup", "--yes", "--touch-id", "maybe"); r.code != 2 || !strings.Contains(r.err, "--touch-id takes on or off") {
		t.Errorf("--touch-id maybe: %d %s", r.code, r.err)
	}
}

// One finger at a start: the check of the key and the session share it;
// nono's environment names the session, which gives the key while the
// agent runs and goes with it; the agent's variables do not name it.
func TestTouchIDAtAStart(t *testing.T) {
	l, e, dir := touchLaptop(t)
	installed(t, l, "nono", "claude")
	a, _ := l.app()
	if err := a.touchID(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	var during string
	var duringErr error
	l.during = func() {
		env := map[string]string{}
		for _, kv := range l.execEnv {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		during, duringErr = keys.Fetch(func(k string) string { return env[k] }, "course-key")
	}
	r := l.run("", "kpc", dir)
	if r.code != 0 {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	if e.Opens != 1 || during != goodKey || duringErr != nil {
		t.Errorf("%d opens; the session gave %q %v", e.Opens, during, duringErr)
	}
	env := strings.Join(l.execEnv, "\n")
	if strings.Contains(env, goodKey) || !strings.Contains(env, keys.SessionVar+"=") || !strings.Contains(env, keys.TokenVar+"=") {
		t.Errorf("nono's environment:\n%s", env)
	}
	profile, _ := os.ReadFile(profileFile(t, l, "kingo-claude-course-key"))
	if strings.Contains(string(profile), "KINGO_KEY") || !strings.Contains(string(profile), "cmd://kingo_key") {
		t.Errorf("the profile lets the session's variables reach the agent:\n%s", profile)
	}
	envm := map[string]string{}
	for _, kv := range l.execEnv {
		k, v, _ := strings.Cut(kv, "=")
		envm[k] = v
	}
	if _, err := keys.Fetch(func(k string) string { return envm[k] }, "course-key"); err == nil {
		t.Error("the session outlived the agent")
	}

	// Touch ID cancelled: no agent
	e.Err = keys.ErrCancelled
	l.exec = nil
	if r := l.run("", "kpc", dir); r.code == 0 || l.exec != nil || !strings.Contains(r.err, "Touch ID was cancelled, so kingo-pod could not open your key. The agent did not start") {
		t.Errorf("cancelled: %d %s %v", r.code, r.err, l.exec)
	}
}

// Keys that Touch ID locked on another Mac: kp keys add takes them out,
// names them, and keeps the new key without Touch ID.
func TestTouchIDFromAnotherMac(t *testing.T) {
	l, e, _ := touchLaptop(t)
	if thisHost() == "" {
		t.Skip("this computer has no id")
	}
	e.Host = "another-mac"
	a, _ := l.app()
	if err := a.touchID(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	e.Host = thisHost()
	r := l.run(goodKey+"\n", "keys", "add", "new key")
	if r.code != 0 || !strings.Contains(r.err, `Touch ID guarded your keys on another Mac, and this Mac cannot open them. kingo-pod took them out of your keys: "course key".`) {
		t.Fatalf("%d %s %s", r.code, r.out, r.err)
	}
	f, err := keys.Load(l.places.KeysFile())
	if err != nil || f.Seal != nil || len(f.Keys) != 1 || f.Keys[0].Name != "new key" || f.Keys[0].Value != goodKey {
		t.Errorf("%+v %v", f, err)
	}
}

// The apps get a key that Touch ID guards only when they must: its
// fingerprint stands in for it in what kingo sums.
func TestTouchIDAppKeys(t *testing.T) {
	l, e, dir := touchLaptop(t)
	a, _ := l.app()
	if err := a.touchID(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	a, _ = l.app()
	pl, err := a.loadProjects()
	if err != nil {
		t.Fatal(err)
	}
	var p *project.Project
	for i := range pl.Projects {
		if pl.Projects[i].Dir == dir {
			p = &pl.Projects[i]
		}
	}
	if p == nil {
		t.Fatalf("no project at %s: %+v", dir, pl)
	}
	p.Keys = map[string]string{"openrouter": "course key"}
	ks, err := a.appKeys(p, &course.Spec{Apps: course.Apps{From: "2.0.0"}})
	if err != nil || len(ks) != 1 || ks[0].Value != "" || ks[0].Sum != keys.Fingerprint(goodKey) || ks[0].Open == nil || e.Opens != 0 {
		t.Fatalf("%+v %v, %d opens", ks, err, e.Opens)
	}
	if v, err := ks[0].Open(); err != nil || v != goodKey || e.Opens != 1 {
		t.Errorf("open: %q %v %d", v, err, e.Opens)
	}
}

// An erased Mac: its Secure Enclave lost the key. Off takes out what
// cannot be opened and names it; a cancelled Touch ID changes nothing.
func TestTouchIDOffAfterAnErasedMac(t *testing.T) {
	l, e, _ := touchLaptop(t)
	l.run("naver-0123456789abcdef\n", "keys", "add", "mine", "--kind", "naver")
	a, _ := l.app()
	if err := a.touchID(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	e.Err = keys.ErrCancelled
	a, _ = l.app()
	if err := a.touchID(context.Background(), false); err == nil || !strings.Contains(err.Error(), "Nothing changed") || !keysFileHolds(t, l, "[seal]") {
		t.Fatalf("cancelled: %v", err)
	}
	e.Err = fmt.Errorf("%w: the key is gone", keys.ErrCannotOpen)
	a, out := l.app()
	if err := a.touchID(context.Background(), false); err != nil || !strings.Contains(out.String(), `! Touch ID could not open "course key" and "mine", so kingo-pod took them out.`) {
		t.Fatalf("erased: %v %s", err, out)
	}
	if f, _ := keys.Load(l.places.KeysFile()); f.Seal != nil || len(f.Keys) != 0 {
		t.Errorf("%+v", f)
	}
}
