package cli

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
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

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// releases is a stand-in for GitHub: install.sh names v, and the program
// for this laptop's platform is program. clock is the server's time.
type releases struct {
	srv     *httptest.Server
	version string
	program []byte
	damaged bool
	missing bool // install.sh answers 404
	clock   time.Time
	next    string // a pre-release in install.sh's second block, with the same program
}

func newReleases(t *testing.T, l *laptop, v string) *releases {
	r := &releases{version: v, program: []byte("#!/bin/sh\necho kingo-pod " + v + "\n")}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !r.clock.IsZero() {
			w.Header().Set("Date", r.clock.UTC().Format(http.TimeFormat))
		}
		h := sha256.Sum256(r.program)
		switch {
		case req.URL.Path == "/install.sh" && r.missing:
			http.NotFound(w, req)
		case req.URL.Path == "/install.sh":
			p := strings.Replace(versions.Platform(), "-", "_", 1)
			fmt.Fprintf(w, "#!/bin/sh\nversion=\"%s\"\nsha256_%s=\"%s\"\nnext=\"%s\"\nnext_sha256_%s=\"%s\"\n",
				r.version, p, hex.EncodeToString(h[:]), r.next, p, hex.EncodeToString(h[:]))
		case req.URL.Path == "/dl/kp-"+versions.Platform():
			w.Write(r.program)
			if r.damaged {
				w.Write([]byte("x"))
			}
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	l.env["KINGO_UPDATE_FROM"] = r.srv.URL + "/install.sh"
	l.env["KINGO_INSTALL_FROM"] = r.srv.URL + "/dl"
	return r
}

// released makes this kingo the release v for one test.
func released(t *testing.T, v string) {
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
}

func contains(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, got)
		}
	}
}

func TestStatusFresh(t *testing.T) {
	l := newLaptop(t)
	r := l.run("", "status")
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	contains(t, "status", r.out,
		"✗ 3 things need you:\n",
		"  1. ✗ You have no project yet. Make one: kp projects new ~/projects/practice\n",
		`  2. ✗ You have no key for the model yet. Add one: kp keys add "course key"`,
		"  3. ! kingo-pod is not set up yet, so kpc is not in your terminal. Set it up: kp setup\n",
		"  kpc opens  nothing yet\n",
		"  Laptop     Mac · macOS 27.2.1 · Apple M3\n",
		"  Memory     ████████░░░░░░░░  8 GB of 16 GB in use\n",
		"  Storage    ██████████░░░░░░  200 GB free of 500 GB\n",
		"kingo-pod dev\nStuck? Run kp status --all and send what it shows to your teacher.\n")
	if strings.Contains(r.out, "\x1b[") {
		t.Errorf("colours without a terminal:\n%q", r.out)
	}
}

func TestStatusReady(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	newReleases(t, l, "2.0.0-rc.1")
	dir := practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	newProject(t, l, "hw3")
	l.cwd = filepath.Join(dir, "ai-memory")
	r := l.run("", "status")
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	contains(t, "status", r.out,
		"✓ Everything is ready.\n\n",
		"  kpc opens  practice, because you are in its folder\n",
		"  Folder     ~/projects/practice\n",
		"  AI         GLM 5.3 Flash, paid with your key\n",
		"  Your key   course key: $7.40 of $10 left this week (checked today 11:40)\n",
		"  Also       hw3 · all: kp projects\n",
		"kingo-pod 2.0.0-rc.1, the newest\n")
	if strings.Contains(r.out, "kpcl") {
		t.Errorf("a login line without a login:\n%s", r.out)
	}

	// elsewhere: the project used last
	l.cwd = l.places.Home
	os.MkdirAll(filepath.Join(l.places.Share, "agents", "claude-login", "shared"), 0o700)
	os.WriteFile(filepath.Join(l.places.Share, "agents", "claude-login", "shared", ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-aaa"}}`), 0o600)
	r = l.run("", "status")
	contains(t, "status elsewhere", r.out,
		"  kpc opens  hw3, because it is the project you used last\n",
		"             with kpcl: your own Claude account\n",
		"  Also       practice · all: kp projects\n")
}

func TestStatusNeeds(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	newReleases(t, l, "2.0.0-rc.2")
	practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	checks := keys.LoadChecks(filepath.Join(l.places.State, "checks.toml"))
	checks["course-key"] = keys.Check{Checked: time.Date(2027, 3, 1, 16, 40, 0, 0, time.Local),
		Credit: keys.Credit{Known: true, Limit: 10, Remaining: 0.5, Reset: "weekly", Usage: 9.5}}
	checks.Save(filepath.Join(l.places.State, "checks.toml"))
	l.machine.DiskFree = 3e9
	os.Remove(filepath.Join(l.places.Home, "Library", "Services", "kingo-pod - Claude Code.workflow", "Contents", "Info.plist"))
	r := l.run("", "status")
	contains(t, "status", r.out,
		"! 4 things need you:\n",
		`  1. ! Your key "course key" has only $0.50 of $10 left this week. It fills up again next week. If you need more now, ask your teacher.`,
		"  2. ! Your laptop has little room left. It has 3 GB free. Delete files that you no longer need, then empty the Trash\n",
		"  3. ! Some right-click entries are missing. Make them again: kp setup\n",
		"  4. ! kingo-pod 2.0.0-rc.2 is out, and it is newer than yours. Get it: kp update\n",
		"(checked yesterday 16:40)",
		"kingo-pod 2.0.0-rc.1, a newer one is out: 2.0.0-rc.2\n")

	// worse comes first; on a Mac, a nearly full disk is a ! (macOS frees room by itself)
	l.machine.DiskFree = 0.5e9
	if r := l.run("", "status"); !strings.Contains(r.out, "! Your Mac is nearly full. It has 500 MB free. The Finder may show more") {
		t.Errorf("a nearly full Mac:\n%s", r.out)
	}
	l.goos = "linux"
	checks["course-key"] = keys.Check{Checked: time.Date(2027, 3, 1, 16, 40, 0, 0, time.Local), Rejected: true}
	checks.Save(filepath.Join(l.places.State, "checks.toml"))
	os.WriteFile(filepath.Join(l.places.Home, ".bash_profile"), nil, 0o644)
	r = l.run("", "status")
	contains(t, "status", r.out,
		"✗ 4 things need you:\n",
		`  1. ✗ OpenRouter does not accept your key "course key" any more. Replace it: kp keys add "course key" --replace`,
		"  2. ✗ Your laptop is nearly full. It has only 500 MB free, so the agents may fail.",
		"  3. ! kpc is not in your terminal yet. Add it: kp setup\n",
		"  4. ! kingo-pod 2.0.0-rc.2 is out, and it is newer than yours") // on Linux: no right-click
}

func TestStatusAll(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	newReleases(t, l, "2.0.0-rc.1")
	practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	l.cwd = l.places.Home
	if r := l.run("", "kpc", "~/.ssh"); r.code == 0 {
		t.Fatalf("kpc in ~/.ssh worked")
	}
	r := l.run("", "status", "--all")
	if r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	contains(t, "status --all", r.out,
		"kp status --all · 2 Mar 2027 11:40 ",
		"· no keys in here\n",
		"kingo-pod    2.0.0-rc.1 · ",
		" · newest: 2.0.0-rc.1\n",
		"System       "+versions.Platform()+" · Mac · macOS 27.2.1 · Apple M3 · 8 cores\n",
		"Shell        /bin/bash · ~/.bash_profile · kingo-pod's lines: "+strings.Join(shell.Names, " ")+"\n",
		"Programs     nono "+versions.Version("nono")+" there · Claude Code "+versions.Version("claude")+" there · OpenCode "+versions.Version("opencode")+" there · Chrome (for look) "+versions.Version("browser")+" there · Node.js "+versions.Version("node")+" there · playwright-core "+versions.Version("playwright")+" there\n",
		"Settings     settings: tab-completion on · commits on · nono-list off · right-click kpc kpcyl kpoy\n",
		"Right-click  kingo-pod - ", "kingo-pod - Claude Code.workflow",
		"Projects     practice · ~/projects/practice · key: course key · used last · id ",
		"kpc opens    practice, because it is the project you used last\n",
		"Keys         course key (openrouter) · added today 11:40 · checked today 11:40: $7.40 of $10 left this week\n",
		"Login        no Claude login\n",
		"Places       ~/.config/kingo-pod · ~/.local/share/kingo-pod · ~/.local/state/kingo-pod · ~/.cache/kingo-pod\n",
		"Last error   ", " · kp kpc · there is no folder ")
	if strings.Contains(r.out, goodKey) || strings.Contains(r.out, keys.Mask(goodKey)) {
		t.Errorf("a key in status --all:\n%s", r.out)
	}
}

func TestLastError(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "kingo-pod.log")
	os.WriteFile(log, []byte(
		`time=2027-03-02T11:12:13.000+09:00 level=INFO msg=failed command="kingo-pod kpc" error="the sandbox did not start: \"nono\" said no"`+"\n"+
			`time=2027-03-02T11:13:00.000+09:00 level=INFO msg=done command="kp status"`+"\n"), 0o600)
	when, cmd, msg := lastError(log)
	if cmd != "kingo-pod kpc" || msg != `the sandbox did not start: "nono" said no` || when.Minute() != 12 {
		t.Errorf("%v %q %q", when, cmd, msg)
	}
	if _, cmd, _ := lastError(filepath.Join(dir, "none")); cmd != "" {
		t.Errorf("no log: %q", cmd)
	}
}

// a fake nono: what `nono setup --check-only` says, and its exit code
func fakeNono(t *testing.T, l *laptop, out string, code int) {
	it, _ := versions.Item("nono", versions.Platform())
	script := fmt.Sprintf("#!/bin/sh\n[ \"$1 $2\" = 'setup --check-only' ] || exit 9\nprintf '%%s\\n' '%s'\nexit %d\n", out, code)
	if err := os.WriteFile(it.Program(l.places.Programs()), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDoctor(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	rel := newReleases(t, l, "2.0.0-rc.1")
	rel.clock = time.Now()
	practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	fakeNono(t, l, "* Platform: macOS (Seatbelt sandbox)", 0)
	r := l.run("", "doctor")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	contains(t, "doctor", r.out,
		"✓ kingo-pod 2.0.0-rc.1, the newest\n",
		"✓ The internet works, and the laptop's clock is right\n",
		"✓ kingo-pod's lines in ~/.bash_profile give you these shortcuts: ",
		"✓ The sandbox (nono "+versions.Version("nono")+") works on this laptop\n",
		"✓ Claude Code "+versions.Version("claude")+"\n",
		"✓ OpenCode "+versions.Version("opencode")+"\n",
		`✓ Your key "course key" works. It has $7.40 of $10 left this week`,
		"✓ Your disk is encrypted\n",
		"✓ Your project's folder is there\n",
		"✓ 3 right-click entries\n",
		"\n✓ Everything works.\n")

	// a sandbox that does not hold, a clock that is off, a folder gone
	fakeNono(t, l, "nono: Setup error: Seatbelt sandbox test failed.", 1)
	rel.clock = time.Now().Add(-20 * time.Minute)
	l.encrypted = false
	newProject(t, l, "hw3")
	os.RemoveAll(filepath.Join(l.places.Home, "projects", "hw3"))
	it, _ := versions.Item("opencode", versions.Platform())
	os.RemoveAll(it.Dir(l.places.Programs()))
	r = l.run("", "doctor")
	if r.code != 1 {
		t.Errorf("code %d", r.code)
	}
	contains(t, "doctor", r.out,
		"✗ The laptop's clock is off by 20 minutes. To set the clock right, open System Settings, then General, then Date & Time",
		"✗ The sandbox (nono "+versions.Version("nono")+") does not work on this laptop. nono says: nono: Setup error: Seatbelt sandbox test failed.\n",
		"! OpenCode "+versions.Version("opencode")+" is not there yet. Get it: kp update\n",
		"! Your disk is not encrypted. Anyone who has your laptop can read your keys. ",
		"! The folder of hw3 (~/projects/hw3) is gone. If you moved it, start kpc in the new folder. If not, take the project off the list: kp projects\n",
		"5 things need you. See the lines with ! or ✗ above, and start at the top.\n",
		"Stuck? Run kp status --all and send what it shows to your teacher.\n")

	// no answer from GitHub, nor from OpenRouter
	rel.srv.Close()
	l.srv.Close()
	r = l.run("", "doctor")
	contains(t, "doctor offline", r.out,
		"! kingo-pod could not reach GitHub, where its updates come from. The error was: ",
		`! kingo-pod could not reach OpenRouter to check your key "course key". Check the internet connection`)
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute: "1 minute", 20 * time.Minute: "20 minutes", 90 * time.Minute: "90 minutes",
		3 * time.Hour: "3 hours", 50 * time.Hour: "2 days", 24 * 400 * time.Hour: "400 days",
	} {
		if got := span(d); got != want {
			t.Errorf("span(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestUpdate(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	rel := newReleases(t, l, "2.0.0-rc.2")
	if r := l.run("", "setup", "--yes"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	program := l.places.Program()
	before, _ := os.ReadFile(program)

	// a damaged download replaces nothing
	rel.damaged = true
	r := l.run("", "update")
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod could not update itself and stays at version 2.0.0-rc.1: the download of kingo-pod 2.0.0-rc.2 is not the file that kingo-pod knows") {
		t.Errorf("damaged: %d %q %q", r.code, r.out, r.err)
	}
	if now, _ := os.ReadFile(program); string(now) != string(before) || len(l.restarts) != 0 {
		t.Errorf("damaged: replaced, or restarted %v", l.restarts)
	}

	// a dry run neither
	rel.damaged = false
	l.env["KINGO_DRY_RUN"] = "1"
	r = l.run("", "update")
	contains(t, "dry run", r.out, "dry run: kingo-pod would put kingo-pod 2.0.0-rc.2 from "+rel.srv.URL+"/dl/kp-"+versions.Platform()+" in place of ~/.local/bin/kp (2.0.0-rc.1)\n")
	delete(l.env, "KINGO_DRY_RUN")

	r = l.run("", "update")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	contains(t, "update", r.out, "kingo-pod is downloading its new version 2.0.0-rc.2 …\n", "✓ kingo-pod is now version 2.0.0-rc.2. Before, it was version 2.0.0-rc.1.\n")
	if now, _ := os.ReadFile(program); string(now) != string(rel.program) {
		t.Errorf("kingo-pod is %q", now)
	}
	if want := []string{program, "kp", "update", "--programs"}; len(l.restarts) != 1 || !slices.Equal(l.restarts[0], want) {
		t.Errorf("restarts %v, want %v", l.restarts, want)
	}
	if !strings.Contains(r.log, "msg=updated from=2.0.0-rc.1 to=2.0.0-rc.2") {
		t.Errorf("log:\n%s", r.log)
	}

	// what the new kingo runs then: the agents, kingo's lines as it writes them
	rc := filepath.Join(l.places.Home, ".bash_profile")
	data, _ := os.ReadFile(rc)
	os.WriteFile(rc, []byte(strings.Replace(string(data), "complete -d", "complete -o default -d", 1)), 0o644)
	r = l.run("", "update", "--programs")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	contains(t, "update --programs", r.out,
		"✓ nono "+versions.Version("nono")+" is ready.\n",
		"✓ Claude Code "+versions.Version("claude")+" is ready.\n",
		"✓ OpenCode "+versions.Version("opencode")+" is ready.\n",
		"✓ kingo-pod updated its lines in ~/.bash_profile. They work in every terminal that you open from now on.\n")
	if have, _ := shell.Have(rc); !slices.Equal(have, shell.Names) {
		t.Errorf("names after update: %v", have)
	}
	if r := l.run("", "update", "--programs"); strings.Contains(r.out, "updated its lines") || strings.Contains(r.out, "right-click") {
		t.Errorf("again: %q", r.out)
	}

	// the same or an older one: kingo stays, and never goes back
	for _, v := range []string{"2.0.0-rc.1", "2.0.0-beta.3", "1.4.32"} {
		rel.version = v
		l.restarts = nil
		r = l.run("", "update")
		if r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod 2.0.0-rc.1 is the newest.\n") || len(l.restarts) != 0 {
			t.Errorf("%s: %d %q %q %v", v, r.code, r.out, r.err, l.restarts)
		}
	}
}

// A release gets releases only; with --next, or as a pre-release, the next
// pre-release too (Frank, 3 Dec 2026: "Die Version entscheidet").
func TestUpdateNext(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0")
	rel := newReleases(t, l, "2.0.0")
	rel.next = "2.0.1-rc.1"
	if r := l.run("", "setup", "--yes"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	if r := l.run("", "update"); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod 2.0.0 is the newest.\n") || len(l.restarts) != 0 {
		t.Errorf("a release took the pre-release: %d %q %q", r.code, r.out, r.err)
	}
	if r := l.run("", "status", "--all"); !strings.Contains(r.out, "newest: 2.0.0") {
		t.Errorf("status of a release:\n%s", r.out)
	}
	if r := l.run("", "update", "--next"); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod is now version 2.0.1-rc.1. Before, it was version 2.0.0.\n") {
		t.Errorf("--next: %d %q %q", r.code, r.out, r.err)
	}
	// a pre-release gets the next one without asking
	version.Version = "2.0.1-rc.0"
	l.restarts = nil
	if r := l.run("", "update"); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod is now version 2.0.1-rc.1. Before, it was version 2.0.1-rc.0.\n") {
		t.Errorf("a pre-release: %d %q %q", r.code, r.out, r.err)
	}
	version.Version = "2.0.0"
	rel.next = ""
	if r := l.run("", "update", "--next"); r.code != 0 || !strings.Contains(r.out, "✓ kingo-pod 2.0.0 is the newest.\n  There is no test version of a newer kingo-pod now.\n") {
		t.Errorf("no next: %d %q %q", r.code, r.out, r.err)
	}
}

func TestUpdateNeedsAnAnswer(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	r := l.run("", "update")
	if r.code != 1 || !strings.Contains(r.err, "kingo-pod could not find out which kingo-pod is the newest: ") {
		t.Errorf("%d %q %q", r.code, r.out, r.err)
	}

	// a build of its own: only the agents
	released(t, "dev")
	r = l.run("", "update")
	if r.code != 0 || !strings.Contains(r.out, "This kingo-pod is a build of its own (dev), so kp update leaves it as it is.\n✓ nono") {
		t.Errorf("dev: %d %q %q", r.code, r.out, r.err)
	}
}

// Only an address on this laptop may stand in for GitHub.
func TestUpdateSourceStaysLocal(t *testing.T) {
	l := newLaptop(t)
	for v, ok := range map[string]bool{
		"file:///tmp/install.sh": true, "http://127.0.0.1:8080/install.sh": true,
		"https://example.com/install.sh": false, "http://127.0.0.1.example.com/x": false, "file://host/x": false, "": false,
		"http://127.0.0.1:1@example.com/install.sh": false, "file:relative/x": false, "http://127.0.0.1/x": false,
	} {
		l.env["KINGO_UPDATE_FROM"], l.env["KINGO_INSTALL_FROM"] = v, v
		a := &App{Getenv: func(k string) string { return l.env[k] }}
		if got := a.updateSource() == v; got != ok {
			t.Errorf("KINGO_UPDATE_FROM=%q taken: %v", v, got)
		}
		if got := a.installFrom() == v && v != ""; got != ok {
			t.Errorf("KINGO_INSTALL_FROM=%q taken: %v", v, got)
		}
	}
}

// A file kingo cannot read is said first; status and doctor go on.
func TestStatusWithABrokenFile(t *testing.T) {
	l := setupLaptop(t)
	practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	os.WriteFile(l.places.SettingsFile(), []byte("tab-complete = yes\n"), 0o644)
	r := l.run("", "status")
	if r.code != 0 {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	contains(t, "status", r.out,
		"  1. ✗ kingo-pod cannot read your settings (~/.config/kingo-pod/settings.toml): ",
		"Correct the file, or move it away and run: kp setup\n",
		"  kpc opens  practice, because")
	if strings.Contains(r.out, "not set up yet") {
		t.Errorf("a broken file counts as no setup:\n%s", r.out)
	}
	fakeNono(t, l, "ok", 0)
	r = l.run("", "doctor")
	contains(t, "doctor", r.out, "✗ kingo-pod cannot read your settings", "✓ The sandbox (nono ", `✓ Your key "course key" works`)

	os.WriteFile(l.places.KeysFile(), []byte("[[key]\n"), 0o600)
	r = l.run("", "status", "--all")
	contains(t, "status --all", r.out, "✗ kingo-pod cannot read your keys (~/.config/kingo-pod/keys.toml): ")
	if strings.Contains(r.out, "no key for the model yet") {
		t.Errorf("a broken keys file counts as no key:\n%s", r.out)
	}
}

// What status says kc opens is what kc does.
func TestStatusAsKcDoes(t *testing.T) {
	l := newLaptop(t)
	l.cwd = filepath.Join(l.places.Home, "thesis")
	os.MkdirAll(l.cwd, 0o755)
	r := l.run("", "status")
	contains(t, "status", r.out, "  kpc opens  a new project in ~/thesis, after asking you\n")
	if strings.Contains(r.out, "no project yet") {
		t.Errorf("no project, though kpc makes one here:\n%s", r.out)
	}

	// a project kc would refuse: its folder is the home folder now
	id := "abcdefghij"
	os.MkdirAll(l.places.Share, 0o700)
	os.WriteFile(l.places.ProjectsFile(), []byte(fmt.Sprintf("[[project]]\nname = \"home\"\ndir = %q\nid = %q\nadded = 2027-03-01T10:00:00Z\n", l.places.Home, id)), 0o600)
	os.MkdirAll(l.places.State, 0o700)
	os.WriteFile(filepath.Join(l.places.State, "last-project"), []byte(id+"\n"), 0o600)
	l.cwd = l.places.Home
	r = l.run("", "status")
	contains(t, "status", r.out, "✗ kpc cannot open home: choose a folder inside your home folder")
	if r := l.run("", "kpc"); r.code == 0 || !strings.Contains(r.err, "choose a folder inside your home folder") {
		t.Errorf("kpc opened it: %d %q", r.code, r.err)
	}

	// a project whose key went: kc takes the only one, and so does status
	l2 := newLaptop(t)
	dir := practice(t, l2)
	l2.run(goodKey+"\n", "keys", "add", "my own")
	l2.run("", "keys", "remove", "course key", "--yes")
	l2.cwd = dir
	r = l2.run("", "status")
	contains(t, "status", r.out, "  Your key   my own: ")
	if strings.Contains(r.out, "kpc asks") {
		t.Errorf("status says kpc asks:\n%s", r.out)
	}
}

// A block without shortcuts (the student kept their own) is a block.
func TestStatusBlockWithoutNames(t *testing.T) {
	l := setupLaptop(t)
	practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	rc := filepath.Join(l.places.Home, ".bash_profile")
	old := shell.Body("bash", "/old/place/kingo-pod", nil, true)
	data, _ := os.ReadFile(rc)
	body, _, _ := strings.Cut(string(data), shell.Start)
	os.WriteFile(rc, []byte(body+shell.Start+"\n"+old+shell.End+"\n"), 0o644)
	r := l.run("", "status")
	if strings.Contains(r.out, "kpc is not in your terminal") {
		t.Errorf("status:\n%s", r.out)
	}
	r = l.run("", "update", "--programs")
	contains(t, "update", r.out, "✓ kingo-pod updated its lines in ~/.bash_profile.")
	if data, _ := os.ReadFile(rc); strings.Contains(string(data), "/old/place") {
		t.Errorf("the old lines stayed:\n%s", data)
	}
}

// A missing entry counts, also when an old one makes up the number.
func TestStatusRightClickByName(t *testing.T) {
	l := setupLaptop(t)
	practice(t, l)
	if r := l.run("", "setup"); r.code != 0 {
		t.Fatalf("setup: %q %q", r.out, r.err)
	}
	dir := filepath.Join(l.places.Home, "Library", "Services")
	os.Rename(filepath.Join(dir, "kingo-pod - Claude Code, with login, no questions.workflow"), filepath.Join(dir, "kingo-pod - an old name.workflow"))
	r := l.run("", "status")
	contains(t, "status", r.out, "! Some right-click entries are missing. Make them again: kp setup")
}

func TestDoctorInADryRun(t *testing.T) {
	l := setupLaptop(t)
	practice(t, l)
	before, _ := os.ReadFile(filepath.Join(l.places.State, "checks.toml"))
	l.srv.Close() // OpenRouter: nothing may go there
	l.env["KINGO_DRY_RUN"] = "1"
	fakeNono(t, l, "ok", 0)
	r := l.run("", "doctor")
	if strings.Contains(r.out, "could not reach OpenRouter") {
		t.Errorf("a dry run checked the key:\n%s", r.out)
	}
	if after, _ := os.ReadFile(filepath.Join(l.places.State, "checks.toml")); string(after) != string(before) {
		t.Errorf("a dry run changed the checks")
	}
}

func TestInternetFinding(t *testing.T) {
	a := &App{GOOS: "darwin"}
	now := time.Now()
	for _, c := range []struct {
		lk   looked
		want string
	}{
		{looked{newestErr: x509.CertificateInvalidError{Reason: x509.Expired}}, "✗ The laptop's clock seems wrong"},
		{looked{newestErr: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}}, "! kingo-pod cannot trust its connection to GitHub. The error was: "},
		{looked{newestErr: errors.New("dial tcp: no route to host")}, "! kingo-pod could not reach GitHub"},
		{looked{newestErr: errors.New("raw.githubusercontent.com answered 404"), serverTime: now, answered: now}, "! GitHub answered, but kingo-pod could not read"},
		{looked{newestErr: errors.New("raw.githubusercontent.com answered 500"), serverTime: now.Add(-time.Hour), answered: now}, "✗ The laptop's clock is off by 60 minutes"},
		{looked{serverTime: now.Add(-4 * time.Minute), answered: now}, "✓ The internet works"},
		{looked{}, "✓ kingo-pod can reach"},
	} {
		f := a.internetFinding(&c.lk)
		if got := f.sign.String() + " " + f.text; !strings.HasPrefix(got, c.want) {
			t.Errorf("%v: %q, want %q", c.lk.newestErr, got, c.want)
		}
	}
}

func TestDoctorWhenGitHubAnswersAnError(t *testing.T) {
	l := setupLaptop(t)
	released(t, "2.0.0-rc.1")
	rel := newReleases(t, l, "2.0.0-rc.1")
	rel.missing = true
	rel.clock = time.Now().Add(-30 * time.Minute)
	practice(t, l)
	fakeNono(t, l, "ok", 0)
	r := l.run("", "doctor")
	contains(t, "doctor", r.out, "✗ The laptop's clock is off by 30 minutes.")
	rel.clock = time.Now()
	r = l.run("", "doctor")
	contains(t, "doctor", r.out, "! GitHub answered, but kingo-pod could not read which kingo-pod is the newest. The error was: ")
	r = l.run("", "update")
	if r.code != 1 || !strings.Contains(r.err, "GitHub answered, but kingo-pod could not read") {
		t.Errorf("update: %d %q", r.code, r.err)
	}
}

func TestDirSizeStops(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a"), make([]byte, 1000), 0o644)
	if n, done := dirSize(context.Background(), dir); n != 1000 || !done {
		t.Errorf("%d %v", n, done)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, done := dirSize(ctx, dir); done {
		t.Error("done after the end")
	}
}
