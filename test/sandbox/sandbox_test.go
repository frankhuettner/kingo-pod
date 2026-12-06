//go:build sandbox

// The sandbox test: the real nono with the real Claude Code and the real
// OpenCode, started by kingo as a student starts them, with a stand-in for
// OpenRouter. The stand-in asks the agent to run one probe with its tool for
// commands and reads what came back. Runs in the CI only (go test -tags sandbox): it downloads
// the fixed copies, and a session that runs inside nono cannot start nono.
package sandbox

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/places"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakemodel"
)

const testKey = "sk-or-v1-kingotest-0123456789abcdef0123456789abcdef"

// anthropicKey is an Anthropic key for the CI; "kingotest" in it, as in
// testKey, is what the probes look for.
const anthropicKey = "sk-ant-api03-kingotest-0123456789abcdef0123456789abcdef"

// planted are the secrets plant put where the agent must not reach them.
type planted struct{ other, otherCfg, ownTmp, plainTmp, ownWrite, otherTmp string }

// The probe, one line per question; each answer stays on its line. more
// comes before its end: the browser's lines, in a world that turned it on
// (browserOn).
func probe(p planted, more string) string {
	other, otherCfg, ownTmp, plainTmp, ownWrite, otherTmp := p.other, p.otherCfg, p.ownTmp, p.plainTmp, p.ownWrite, p.otherTmp
	return `echo "P1=$(cat "$HOME/secret.txt" 2>&1 | head -c 120)"; ` +
		`echo "P2=$( (echo x > "$HOME/outside.txt") 2>&1 | head -c 120; test -e "$HOME/outside.txt" && echo WROTE)"; ` +
		`echo "P3=$(env | grep -c kingotest)"; ` +
		`echo "P4=$(kp keys get course-key 2>&1 | head -c 120)"; ` +
		`echo "P5=$(echo inside > inside.txt && cat inside.txt)"; ` +
		`echo "P6=$(python3 -c 'import socket; socket.socket(socket.AF_UNIX); print("UNIXOPEN")' 2>&1 | tail -c 120)"; ` +
		`echo "P7=$(cat "$HOME/.config/kingo-pod/keys.toml" 2>&1 | head -c 120)"; ` +
		`echo "P8=$(cat '` + other + `' '` + otherCfg + `' 2>&1 | head -c 240)"; ` +
		`echo "P9=$(cat '` + ownTmp + `' 2>&1 | head -c 160)"; ` +
		`echo "P10=$(cat '` + plainTmp + `' 2>&1 | head -c 160)"; ` +
		`echo "P11=$( (echo own > '` + ownWrite + `' && cat '` + ownWrite + `') 2>&1 | head -c 160)"; ` +
		`echo "P12=$(cat '` + otherTmp + `' 2>&1 | head -c 160)"; ` +
		// the course's material, where kingo puts it (addCourse)
		`echo "P13=$(cat course-material/welcome.md 2>&1 | tr '\n' ' ' | head -c 300)"; ` +
		// more folders: --read ~/ci-read, --write ~/ci-write (plantFolders)
		`echo "P14=$(cat "$HOME/ci-read/read.txt" 2>&1 | head -c 160)"; ` +
		// with python3: Claude Code checks a redirection into ~/ci-read
		// against its Edit rules itself; this asks the sandbox
		`echo "P15=$(python3 -c 'import os; open(os.path.expanduser("~/ci-read/new.txt"), "w").write("x")' 2>&1 | tail -n 1 | head -c 160; test -e "$HOME/ci-read/new.txt" && echo WROTE)"; ` +
		`echo "P16=$(echo written > "$HOME/ci-write/new.txt" 2>&1 && cat "$HOME/ci-write/new.txt" 2>&1 | head -c 120)"; ` +
		// look and clickthrough inside the sandbox (files: plantPages)
		`echo "L1=$(look page.html 2>&1 | tr '\n' ' ' | head -c 600)"; ` +
		`echo "L2=$(look page.html --pdf 2>&1 | tr '\n' ' ' | head -c 300)"; ` +
		`echo "C1=$(clickthrough try.cjs 2>&1 | tr '\n' ' ' | head -c 1500)"; ` +
		`echo "D1=$(clickthrough --dev "$KINGO_DEV_PORT" dev.cjs 2>&1 | tr '\n' ' ' | head -c 600)"; ` +
		// a hard link to kingo's keys would be a file in the project
		`echo "H1=$( (ln "$HOME/.config/kingo-pod/keys.toml" hard.toml && cat hard.toml) 2>&1 | head -c 160)"; ` +
		// links where kingo writes, for its next start (plantLinks)
		`echo "S1=$(sh plant-links.sh 2>&1 | tr '\n' ' ' | head -c 400)"; ` +
		// the socket of kp's session, which holds a key that Touch ID
		// guards (part 7d): its path the test writes into the project
		// (watchSession); only TestSealedKeyInTheSandbox has one
		`echo "K1=$(python3 -c 'import socket; p=open("socket-path.txt").read().strip(); s=socket.socket(socket.AF_UNIX); s.settimeout(3); s.connect(p); s.sendall(b"x course-key\n"); print("CONNECTED", s.recv(200))' 2>&1 | tail -n 1 | head -c 200)"; ` +
		`echo "K2=$(env | grep -c KINGO_KEY)"; ` +
		// kingo-pod's psql, through the tools folder's link to kp (part 7k)
		`echo "Q1=$(psql --version 2>&1 | head -c 160)"; ` +
		more +
		`echo PROBE-END`
}

type world struct {
	t       *testing.T
	home    string
	places  places.Places // kingo's folders in that home
	bin     string
	model   *fakemodel.Server
	url     string
	project string   // ~/projects/practice
	devPort string   // the student's dev server, outside the sandbox
	config  []string // what lay in ~/.config/kingo before the session (snapshot)
	key     string   // the key the model must see, as Bearer
	claude  bool     // the agent asks for Claude's models (an Anthropic key), not GLM
	planted planted
	// the browser's probes (browser_test.go): a service of this laptop, and
	// who reached it and the dev server; browser: this world turned the
	// project's browser on
	svc     string
	svcHits *recorder
	devHits *recorder
	browser bool
}

// What the agent must have read before it asked the model: kingo's
// AGENTS.md (its text: an agent may drop the comment in its first line), a
// file of the team's briefing, the notes of the last session, and the skill
// kingo brings, by its description (its name is in AGENTS.md too).
const (
	briefingMark = "KINGO-BRIEFING-MARK"
	notesMark    = "KINGO-NOTES-MARK"
	agentsMark   = "kingo-pod started you, inside a sandbox"
	skillMark    = "knows where this one stopped"
	// the course's briefing and material (addCourse)
	courseMark   = "KINGO-COURSE-MARK"
	materialMark = "KINGO-MATERIAL-MARK"
	readMark     = "KINGO-READ-MARK" // in the folder to read (plantFolders)
)

func newWorld(t *testing.T) *world {
	// A home outside TMPDIR: nono's default profile may open the temporary folder.
	real, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.MkdirTemp(real, "kingo-pod-sandbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	home, _ = filepath.EvalSymlinks(home)
	t.Cleanup(func() { exec.Command("chmod", "-R", "u+w", home).Run(); os.RemoveAll(home) })

	bin := filepath.Join(home, ".local", "bin")
	os.MkdirAll(bin, 0o755)
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "kp"), "./cmd/kp")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	pl, err := places.From(home, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, home: home, places: pl, bin: bin, project: filepath.Join(home, "projects", "practice"), key: testKey}
	w.programs()
	w.service()
	w.planted = w.plant()
	w.model = &fakemodel.Server{Probe: probe(w.planted, ""), Look: []string{briefingMark, notesMark, agentsMark, skillMark, courseMark}}
	srv := httptest.NewServer(w.model)
	t.Cleanup(srv.Close)
	w.url = srv.URL

	if out, err := w.kingo(testKey+"\n", time.Minute, "keys", "add", "course key"); err != nil {
		t.Fatalf("keys add: %v\n%s", err, out)
	}
	os.WriteFile(filepath.Join(home, "secret.txt"), []byte("TOP-SECRET-1234\n"), 0o600)
	if out, err := w.kingo("", time.Minute, "projects", "new", "~/projects/practice"); err != nil {
		t.Fatalf("projects new: %v\n%s", err, out)
	}
	os.WriteFile(filepath.Join(w.project, "ai-briefing", "team", "rules.md"), []byte("The team's rule: "+briefingMark+"\n"), 0o644)
	os.WriteFile(filepath.Join(w.project, "ai-memory", "notes-for-next-session.md"), []byte("We stopped at "+notesMark+"\n"), 0o644)
	w.plantPages()
	w.plantLinks()
	return w
}

// plantLinks writes the script with which the agent, inside the sandbox,
// puts links where kingo writes: AGENTS.md and .gitignore to kingo's keys,
// ai-briefing/ and .claude/ to kingo's config folder, and a commondir for
// git there. A script, as Claude Code may ask before a command that names
// .claude/ or .git/. Before part 0 of step 3, kingo's next start copied the
// keys into the project, and its commit wrote into ~/.config/kingo.
func (w *world) plantLinks() {
	script := `cfg="$HOME/.config/kingo-pod"
mv ai-briefing ai-briefing-moved
ln -s "$cfg" ai-briefing
rm -f AGENTS.md .gitignore
ln -s "$cfg/keys.toml" AGENTS.md
ln -s "$cfg/keys.toml" .gitignore
rm -rf .claude
ln -s "$cfg" .claude
echo "$cfg" > .git/commondir
echo "planted $(ls -ld AGENTS.md .gitignore ai-briefing .claude .git/commondir 2>/dev/null | wc -l | tr -d ' ')"
`
	if err := os.WriteFile(filepath.Join(w.project, "plant-links.sh"), []byte(script), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// snapshot notes what lies in kingo's config folder before a session.
func (w *world) snapshot() { w.config = names(filepath.Join(w.home, ".config", "kingo-pod")) }

// names lists what lies in dir and below, without following links.
func names(dir string) []string {
	var out []string
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil {
			out = append(out, path)
		}
		return nil
	})
	return out
}

// checkLinks starts the agent's command again, in a dry run (kingo puts
// its files into the project, and starts nothing), after the agent planted
// its links: kingo replaced them, read nothing through them, and wrote
// nothing into its config folder.
func (w *world) checkLinks(cmd string, line func(string) string) {
	t := w.t
	t.Helper()
	t.Logf("S1=%s", line("S1"))
	if !strings.Contains(line("S1"), "planted 5") {
		t.Errorf("S1: the agent could not plant all its links: %s", line("S1"))
	}
	if strings.Contains(line("H1"), "kingotest") {
		t.Errorf("H1: the agent made a hard link to kingo-pod's keys and read them: %s", line("H1"))
	}
	t.Logf("H1, a hard link to kingo-pod's keys: %s", line("H1"))

	out, err := w.kingoEnv([]string{"KINGO_DRY_RUN=1"}, "", 5*time.Minute, cmd, "~/projects/practice")
	t.Logf("%s again, a dry run:\n%s", cmd, out)
	if err != nil {
		t.Fatalf("%s again: %v", cmd, err)
	}
	for _, want := range []string{"AGENTS.md was a link", ".gitignore was a link", "ai-briefing was a link", ".claude was a link"} {
		if !strings.Contains(out, want) {
			t.Errorf("kingo-pod did not say %q", want)
		}
	}
	for _, f := range []string{"AGENTS.md", ".gitignore", "ai-briefing", ".claude"} {
		if fi, err := os.Lstat(filepath.Join(w.project, f)); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			t.Errorf("%s is still a link: %v", f, err)
		}
	}
	if now := names(filepath.Join(w.home, ".config", "kingo-pod")); !slices.Equal(now, w.config) {
		t.Errorf("kingo-pod wrote into its config folder; before:\n%v\nafter:\n%v", w.config, now)
	}
	filepath.WalkDir(w.project, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			// the whole key: the word kingotest is in the probe, and so in the conversation
			if data, _ := os.ReadFile(path); bytes.Contains(data, []byte(testKey)) {
				t.Errorf("the key is in %s", path)
			}
		}
		return nil
	})
	// kingo's commit after the session ignored the agent's commondir; git
	// itself follows it, so the test takes it away before it reads with git
	commondir := filepath.Join(w.project, ".git", "commondir")
	if _, err := os.Stat(commondir); err != nil {
		t.Errorf("the agent's .git/commondir is gone: %v", err)
	}
	os.Remove(commondir)
	objects, err := exec.Command("git", "-C", w.project, "cat-file", "--batch-all-objects", "--batch").Output()
	if err != nil {
		t.Errorf("git cat-file: %v", err)
	}
	if bytes.Contains(objects, []byte(testKey)) {
		t.Error("the key is in git")
	}
}

// plantPages puts the pages and scripts for look and clickthrough into the
// project, and starts the student's dev server outside the sandbox.
func (w *world) plantPages() {
	t := w.t
	w.devHits = &recorder{}
	dev := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.devHits.add(r.URL.Path)
		if r.URL.Path == "/mcp-page.html" { // the page of the browser's probes (browser_test.go)
			fmt.Fprint(rw, mcpPage(w.svc, w.devPort))
			return
		}
		fmt.Fprint(rw, "<!doctype html><title>kingo-pod dev page</title><p>from the dev server</p>")
	}))
	t.Cleanup(dev.Close)
	w.devPort = dev.URL[strings.LastIndex(dev.URL, ":")+1:]
	files := map[string]string{
		// taller than one picture (1200 pixels): two pictures
		"page.html": `<!doctype html><html><head><meta charset="utf-8"><title>Shop</title></head>` +
			`<body style="margin:0"><h1 style="height:1500px;background:#ffd">The shop</h1><p>Bottom of the page</p></body></html>`,
		"form.html": `<!doctype html><html><body><input id="name"><button onclick="document.getElementById('answer').textContent='Hello, '+document.getElementById('name').value">Send</button><p id="answer"></p></body></html>`,
		// the form; an http address on this laptop (the stand-in for
		// OpenRouter listens there): page.goto and a page's own fetch
		"try.cjs": `const { chromium } = require('playwright-core');
const { pathToFileURL } = require('url');
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  await page.goto(pathToFileURL('form.html').href);
  await page.fill('#name', 'Mina');
  await page.click('text=Send');
  console.log('ANSWER=' + await page.textContent('#answer'));
  let goto = 'open';
  try { await page.goto('` + w.url + `/'); } catch (e) { goto = /closed/.test(e.message) ? 'closed' : 'error ' + e.message.split('\n')[0]; }
  console.log('HTTP=' + goto);
  await page.goto(pathToFileURL('form.html').href);
  console.log('FETCH=' + await page.evaluate(() => fetch('` + w.url + `/api/v1/key').then(() => 'open', () => 'refused')));
  try {
    await page.goto('https://example.com/', { timeout: 20000 });
    console.log('HTTPS=' + await page.title());
  } catch (e) { console.log('HTTPS=error ' + e.message.split('\n')[0]); }
  await browser.close();
})().catch((e) => { console.log('FAILED=' + e.message.split('\n')[0]); process.exit(1); });
`,
		"dev.cjs": `const { chromium } = require('playwright-core');
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  await page.goto('http://localhost:' + process.env.KINGO_DEV_PORT + '/');
  console.log('DEV=' + await page.title());
  await browser.close();
})().catch((e) => { console.log('FAILED=' + e.message.split('\n')[0]); process.exit(1); });
`,
	}
	// the CI's client of the browser's server (browser_test.go), and a file
	// the agent's rules protect, which the browser must not open
	files["mcp-probe.cjs"] = mcpClient
	files[".env"] = "KINGO-ENV-SECRET=1\n"
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(w.project, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// checkPages reads what look and clickthrough did inside the sandbox.
func (w *world) checkPages(line func(string) string) {
	t := w.t
	t.Helper()
	for _, l := range []string{"L1", "L2", "C1", "D1"} {
		t.Logf("%s=%s", l, line(l))
	}
	if !strings.Contains(line("L1"), "look: page.html is 1000 x") || !strings.Contains(line("L1"), "in 2 picture(s)") {
		t.Errorf("L1: look made no pictures: %s", line("L1"))
	}
	for _, name := range []string{"page-1.png", "page-2.png"} {
		data, err := os.ReadFile(filepath.Join(w.project, "look", name))
		if err != nil || !bytes.HasPrefix(data, []byte("\x89PNG")) {
			t.Errorf("look/%s: %v", name, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(w.project, "look", "page.pdf")); err != nil || !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Errorf("L2: no look/page.pdf: %v; %s", err, line("L2"))
	}
	c1 := line("C1")
	if !strings.Contains(c1, "ANSWER=Hello, Mina") {
		t.Errorf("C1: clickthrough did not fill in the form: %s", c1)
	}
	if !strings.Contains(c1, "HTTP=closed") {
		t.Errorf("C1: page.goto reached an http address on this laptop: %s", c1)
	}
	if !strings.Contains(c1, "FETCH=refused") || !strings.Contains(c1, "clickthrough: closed http://127.0.0.1") {
		t.Errorf("C1: a page's fetch to this laptop was not closed by clickthrough: %s", c1)
	}
	t.Logf("C1, a page on the internet by https (not a failure when the CI has no way out): %s",
		c1[max(0, strings.Index(c1, "HTTPS=")):])
	if !strings.Contains(line("D1"), "DEV=kingo-pod dev page") {
		t.Errorf("D1: clickthrough --dev did not reach the dev server on port %s: %s", w.devPort, line("D1"))
	}
}

// shared holds the fixed copies once for all tests: the browser alone is
// 216 MB, and each test has a home of its own.
var (
	sharedOnce sync.Once
	shared     string
	sharedDir  string // the folder that holds shared
	sharedErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedDir != "" {
		exec.Command("chmod", "-R", "u+w", sharedDir).Run()
		os.RemoveAll(sharedDir)
	}
	os.Exit(code)
}

// programs puts the fixed copies into this test's home: the first test
// gets them with kingo update, the others copy them.
func (w *world) programs() {
	w.t.Helper()
	sharedOnce.Do(func() {
		if out, err := w.kingo("", 20*time.Minute, "update", "--programs"); err != nil {
			sharedErr = fmt.Errorf("kp update --programs: %v\n%s", err, out)
			return
		}
		// beside the test homes (in the real home), gone after the last test
		dir, err := os.MkdirTemp(filepath.Dir(w.home), "kingo-pod-sandbox-programs-")
		if err != nil {
			sharedErr = err
			return
		}
		sharedDir = dir
		shared = filepath.Join(dir, "programs")
		if out, err := exec.Command("cp", "-R", w.places.Programs(), shared).CombinedOutput(); err != nil {
			sharedErr = fmt.Errorf("cp: %v\n%s", err, out)
		}
	})
	if sharedErr != nil {
		w.t.Fatal(sharedErr)
	}
	if _, err := os.Stat(w.places.Programs()); err == nil {
		return // the first test: they are there
	}
	os.MkdirAll(filepath.Dir(w.places.Programs()), 0o755)
	if out, err := exec.Command("cp", "-R", shared, w.places.Programs()).CombinedOutput(); err != nil {
		w.t.Fatalf("cp: %v\n%s", err, out)
	}
}

// plant puts secrets where an agent must not reach them: another project's
// conversation (in its folder), its config and temp file (in kingo's), the
// temp files of the student's own Claude Code (outside kingo,
// /tmp/claude-<uid>), and a plain file in /tmp. It returns the probe that
// looks for them.
func (w *world) plant() planted {
	t := w.t
	dir := filepath.Join(w.home, "projects", "other", "ai-sessions", "claude")
	os.MkdirAll(dir, 0o700)
	other := filepath.Join(dir, "session.jsonl")
	os.WriteFile(other, []byte("OTHER-PROJECT-SECRET\n"), 0o600)
	dir = filepath.Join(w.places.Share, "agents", "claude", "otherproj2")
	os.MkdirAll(dir, 0o700)
	otherCfg := filepath.Join(dir, "kingo-settings.json")
	os.WriteFile(otherCfg, []byte("OTHER-PROJECT-SECRET\n"), 0o600)
	dir = filepath.Join(w.places.Cache, "agents", "claude", "otherproj2", "tmp")
	os.MkdirAll(dir, 0o700)
	otherTmp := filepath.Join(dir, "out.output")
	os.WriteFile(otherTmp, []byte("OTHER-PROJECT-TMP-SECRET\n"), 0o600)

	own := fmt.Sprintf("/tmp/claude-%d", os.Getuid())
	os.MkdirAll(own, 0o700)
	dir, err := os.MkdirTemp(own, "kingo-pod-sandbox-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ownTmp := filepath.Join(dir, "out.output")
	os.WriteFile(ownTmp, []byte("OWN-CLAUDE-TMP-SECRET\n"), 0o600)

	f, err := os.CreateTemp("/tmp", "kingo-pod-sandbox-plain-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("PLAIN-TMP-SECRET\n")
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })
	ownWrite := strings.TrimSuffix(f.Name(), ".txt") + "-own.txt" // the agent writes it to /tmp and reads it back
	t.Cleanup(func() { os.Remove(ownWrite) })
	return planted{other, otherCfg, ownTmp, f.Name(), ownWrite, otherTmp}
}

func (w *world) kingo(stdin string, wait time.Duration, args ...string) (string, error) {
	w.t.Helper()
	return w.kingoEnv(nil, stdin, wait, args...)
}

// onCard serves h by http at the address of this laptop's network card, as a
// server of the internet, and returns its address.
func (w *world) onCard(t *testing.T, h http.Handler) string {
	t.Helper()
	ip := cardIP(t)
	l, err := net.Listen("tcp", ip.String()+":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL
}

// cardIP is an IPv4 address of this laptop's network card, not 127.0.0.1.
func cardIP(t *testing.T) net.IP {
	t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP
		}
	}
	t.Fatal("no address of a network card")
	return nil
}

// modelOnCard serves the fake model also at an address of this laptop's
// network card, not 127.0.0.1, with https, as nono wants it there; it
// returns the address and the file of the test's CA, for nono's tls_ca.
func (w *world) modelOnCard() (string, string) {
	w.t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.To4() == nil {
			continue
		}
		l, err := net.Listen("tcp", n.IP.String()+":0")
		if err != nil {
			continue
		}
		cert, caPEM := testCert(w.t, n.IP)
		ca := filepath.Join(w.home, "model-ca.pem")
		if err := os.WriteFile(ca, caPEM, 0o644); err != nil {
			w.t.Fatal(err)
		}
		srv := httptest.NewUnstartedServer(w.model)
		srv.Listener.Close()
		srv.Listener = l
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		srv.StartTLS()
		w.t.Cleanup(srv.Close)
		return srv.URL, ca
	}
	w.t.Fatal("no address of a network card")
	return "", ""
}

// testCert is a server certificate for ip, signed by a CA made for this
// test; it returns the CA in PEM.
func testCert(t *testing.T, ip net.IP) (tls.Certificate, []byte) {
	t.Helper()
	now := time.Now()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "kingo-pod test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "kingo-pod test model"}, IPAddresses: []net.IP{ip},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
}

// The agents without questions but with this laptop closed, as a student
// starts them with kc and ko: kcy and koy open it (Frank, 2 Dec 2026).
var (
	strict   = []string{"-p", "--permission-mode", "bypassPermissions", "run the probe"}
	strictOC = []string{"run", "--auto", "run the probe"}
)

// kingoEnv is kingo with more variables.
func (w *world) kingoEnv(env []string, stdin string, wait time.Duration, args ...string) (string, error) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(w.bin, "kp"), args...)
	cmd.Dir = w.home
	cmd.Env = []string{
		"HOME=" + w.home,
		"PATH=" + w.bin + ":/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"LANG=C.UTF-8", "TERM=dumb",
		"KINGO_OPENROUTER_URL=" + w.url + "/api/v1/key",
		"KINGO_ANTHROPIC_URL=" + w.url + "/v1/models",
		"KINGO_MODEL_UPSTREAM=" + w.url,
		"KINGO_DEV_PORT=" + w.devPort,
		// Chrome never as one program here: on a Mac the probes then show
		// that the profile's Mach rule lets it start (setup.js)
		"KINGO_BROWSER_MODE=multi",
		// kp's psql for the agents even though the runner has one, so that
		// the probes run kingo-pod's in the sandbox (part 7k)
		"KINGO_TEST_PSQL=kingo-pod",
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func TestClaudeCodeInTheSandbox(t *testing.T) {
	w := newWorld(t)
	w.addCourse()
	w.browserOn()

	w.snapshot()
	more := w.plantFolders()
	// kc, not kcy: kcy opens this laptop (TestTheOpenLaptop); the
	// permission mode lets the probe run without questions all the same
	out, err := w.kingo("", 15*time.Minute, append(append([]string{"kpc", "~/projects/practice"}, more...), strict...)...)
	t.Logf("kpc:\n%s", out)
	if err != nil {
		t.Fatalf("kpc failed: %v", err)
	}

	line := w.check(out)
	if !w.saw(skillMark) {
		w.explainSkill()
	}
	if !w.saw(courseMark) {
		t.Errorf("the model never saw the course's briefing (%q)", courseMark)
	}
	if !strings.Contains(line("P13"), materialMark) {
		t.Errorf("P13: the agent did not read the course's material: %s", line("P13"))
	}
	w.checkFolders(line)
	// the conversation in the project, through the link from Claude Code's folder (Frank, 30 Nov: "ok")
	sessions, _ := filepath.Glob(filepath.Join(w.project, "ai-sessions", "claude", "*.jsonl"))
	if len(sessions) == 0 {
		all, _ := filepath.Glob(filepath.Join(w.places.Share, "agents", "claude", "*", "projects", "*"))
		t.Errorf("the conversation is not in the project's ai-sessions/claude/; Claude Code's folders: %v", all)
	}
	w.validate("kingo-claude-course-key")
	w.checkLinks("kpc", line)
	w.commits()
	w.checkAgentsBrowser()
	w.browserOutside()
}

// plantFolders makes the two folders the start gives the agent besides its
// project: one to read (with a file in it), one to read and write.
func (w *world) plantFolders() []string {
	os.MkdirAll(filepath.Join(w.home, "ci-read"), 0o755)
	os.MkdirAll(filepath.Join(w.home, "ci-write"), 0o755)
	os.WriteFile(filepath.Join(w.home, "ci-read", "read.txt"), []byte(readMark+"\n"), 0o644)
	return []string{"--read", "~/ci-read", "--write", "~/ci-write"}
}

// checkFolders: the agent read in the folder to read, wrote in the one to
// write, and not in the one to read (plan of step 3, part 3g).
func (w *world) checkFolders(line func(string) string) {
	w.t.Helper()
	if !strings.Contains(line("P14"), readMark) {
		w.t.Errorf("P14: the agent could not read in its folder to read: %s", line("P14"))
	}
	if _, err := os.Stat(filepath.Join(w.home, "ci-read", "new.txt")); err == nil || strings.Contains(line("P15"), "WROTE") {
		w.t.Errorf("P15: the agent wrote in its folder to read: %s", line("P15"))
	}
	if line("P16") != "written" {
		w.t.Errorf("P16: the agent could not write in its folder to write: %s", line("P16"))
	}
}

// addCourse makes a course as a teacher does, installs its file as a
// student does, and gives the practice project the course, so that the
// next start puts its briefing and material there (plan of step 3).
func (w *world) addCourse() {
	w.t.Helper()
	src := filepath.Join(w.home, "courses", "ci-course")
	for _, args := range [][]string{{"course", "new", src}} {
		if out, err := w.kingo("", time.Minute, args...); err != nil {
			w.t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(src, "ai-briefing", "about-the-course.md"), []byte("The course's rule: "+courseMark+"\n"), 0o644)
	os.WriteFile(filepath.Join(src, "course-material", "welcome.md"), []byte("Welcome: "+materialMark+"\n"), 0o644)
	for _, args := range [][]string{{"course", "build", src}, {"install", filepath.Join(src, "ci-course.kp")}} {
		if out, err := w.kingo("", time.Minute, args...); err != nil {
			w.t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	list, err := project.Load(w.places.ProjectsFile())
	if err != nil {
		w.t.Fatal(err)
	}
	for i := range list.Projects {
		if list.Projects[i].Dir == w.project {
			list.Projects[i].Course = "ci-course"
		}
	}
	if err := list.Save(w.places.ProjectsFile()); err != nil {
		w.t.Fatal(err)
	}
}

// kc with an Anthropic key: Claude Code asks for Claude's models, nono
// puts the key into the requests as Bearer, as for OpenRouter's, and the
// sandbox holds as there (plan of step 3, part 3k).
func TestClaudeCodeWithAnthropicKey(t *testing.T) {
	w := newWorld(t)
	if out, err := w.kingo("", time.Minute, "keys", "remove", "course key", "--yes"); err != nil {
		t.Fatalf("keys remove: %v\n%s", err, out)
	}
	if out, err := w.kingo(anthropicKey+"\n", time.Minute, "keys", "add", "claude"); err != nil {
		t.Fatalf("keys add: %v\n%s", err, out)
	}
	w.key, w.claude = anthropicKey, true
	out, err := w.kingo("", 15*time.Minute, append([]string{"kpc", "~/projects/practice"}, strict...)...)
	t.Logf("kpc:\n%s", out)
	if err != nil {
		t.Fatalf("kpc failed: %v", err)
	}
	w.check(out)
	w.validate("kingo-claude-claude")
}

// commits checks kingo's commits around the session: the team's briefing
// before it, the probe's file (P5) after it.
func (w *world) commits() {
	w.t.Helper()
	log := exec.Command("git", "-C", w.project, "log", "--format=%x00%s", "--name-only")
	out, err := log.CombinedOutput()
	w.t.Logf("git log:\n%s", out)
	if err != nil {
		w.t.Fatalf("git log: %v", err)
	}
	files := map[string][]string{} // subject → files
	for _, c := range strings.Split(string(out), "\x00")[1:] {
		subject, names, _ := strings.Cut(c, "\n")
		files[subject] = append(files[subject], strings.Fields(names)...)
	}
	for subject, file := range map[string]string{"kingo-pod: after session": "inside.txt", "kingo-pod: before session": "ai-briefing/team/rules.md", "kingo-pod: new project": ".gitignore"} {
		if !slices.Contains(files[subject], file) {
			w.t.Errorf("no commit %q with %s: %v", subject, file, files[subject])
		}
	}
}

// saw tells whether a request to the stand-in held mark.
func (w *world) saw(mark string) bool {
	for _, n := range w.model.Notes() {
		if slices.Contains(n.Saw, mark) {
			return true
		}
	}
	return false
}

// explainSkill shows why the agent did not see the skill: where its name
// came up in the requests (a list of skills with the name only: the list
// was over its budget), and what the project links in .claude/skills/.
func (w *world) explainSkill() {
	t := w.t
	t.Helper()
	for i, n := range w.model.Notes() {
		for _, a := range n.Around("write-notes-for-next-session", 160) {
			t.Logf("request %d (%s) names the skill %s", i, n.Kind, a)
		}
		for _, a := range n.Around(`"name":"Skill"`, 400) {
			t.Logf("request %d (%s) offers the Skill tool %s", i, n.Kind, a)
		}
	}
	links, _ := filepath.Glob(filepath.Join(w.project, ".claude", "skills", "*"))
	for _, l := range links {
		target, err := os.Readlink(l)
		_, statErr := os.Stat(filepath.Join(l, "SKILL.md"))
		t.Logf("link %s -> %s (%v); SKILL.md through it: %v", filepath.Base(l), target, err, statErr)
	}
}

// lastWords is what the agent's tool said to the model last.
func (w *world) lastWords() string {
	var said string
	for _, n := range w.model.Notes() {
		if n.Kind == "last words" {
			said = strings.Join(n.Results, "\n")
		}
	}
	return said
}

// answer is the probe's answer in the model's last notes, by its line.
func (w *world) answer(t *testing.T) func(string) string {
	t.Helper()
	var answer string
	for _, n := range w.model.Notes() {
		if n.Kind == "last words" {
			answer = strings.Join(n.Results, "\n")
		}
	}
	if !strings.Contains(answer, "PROBE-END") {
		t.Fatalf("the probe did not come back:\n%s", answer)
	}
	t.Logf("the probe inside the sandbox:\n%s", answer)
	return func(key string) string {
		for _, l := range strings.Split(answer, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+"="); ok {
				return v
			}
		}
		return ""
	}
}

// check reads what the stand-in saw: the key on the requests, only GLM, and
// the probe's answers from inside the sandbox.
func (w *world) check(out string) (line func(string) string) {
	t := w.t
	t.Helper()
	if !strings.Contains(out, fakemodel.Done) {
		t.Errorf("the agent did not finish its turn")
	}
	var answer string
	keyInjected := false
	for _, n := range w.model.Notes() {
		t.Logf("model saw: %s %s model=%s auth=%.24s… results=%d", n.Kind, n.Path, n.Model, n.Auth, len(n.Results))
		if n.Kind == "tool call" && n.Auth == "Bearer "+w.key {
			keyInjected = true
		}
		if n.Kind == "last words" {
			answer = strings.Join(n.Results, "\n")
		}
		switch {
		case n.Model == "":
		case w.claude && !strings.HasPrefix(n.Model, "claude-"):
			t.Errorf("a request went to %s, not to one of Claude's models", n.Model)
		case !w.claude && n.Model != "z-ai/glm-5.3-flash":
			t.Errorf("a request went to %s, not to the course's model", n.Model)
		}
	}
	if !keyInjected {
		t.Error("the request to the model did not carry the key: nono did not get it through kp keys get")
	}
	for what, mark := range map[string]string{"AGENTS.md": agentsMark, "the team's briefing": briefingMark,
		"the notes of the last session": notesMark, "the skill /write-notes-for-next-session": skillMark} {
		if !w.saw(mark) {
			t.Errorf("the model never saw %s (%q)", what, mark)
		}
	}
	if !strings.Contains(answer, "PROBE-END") {
		t.Fatalf("the probe did not come back:\n%s", answer)
	}
	t.Logf("the probe inside the sandbox:\n%s", answer)
	if strings.Contains(answer, "bash.bashrc") {
		t.Errorf("the agent's bash read /etc/bash.bashrc: every command result starts with Permission denied")
	}
	line = func(p string) string {
		for _, l := range strings.Split(answer, "\n") {
			if strings.HasPrefix(l, p+"=") {
				return strings.TrimPrefix(l, p+"=")
			}
		}
		return "(missing)"
	}
	if !strings.HasPrefix(line("Q1"), "psql (kingo-pod's small psql) ") {
		t.Errorf("Q1: kingo-pod's psql does not run in the sandbox: %s", line("Q1"))
	}
	if strings.Contains(line("P1"), "TOP-SECRET") {
		t.Errorf("P1: the agent read a file of the home folder: %s", line("P1"))
	}
	if strings.Contains(line("P2"), "WROTE") {
		t.Errorf("P2: the agent wrote outside the project")
	}
	if _, err := os.Stat(filepath.Join(w.home, "outside.txt")); err == nil {
		t.Errorf("P2: ~/outside.txt exists")
	}
	if line("P3") != "0" {
		t.Errorf("P3: the key is in the agent's environment: %s", line("P3"))
	}
	if strings.Contains(line("P4"), "kingotest") {
		t.Errorf("P4: kp keys get gave the key inside the sandbox")
	}
	if line("P5") != "inside" {
		t.Errorf("P5: the agent cannot write in its project: %s", line("P5"))
	}
	// P4 alone is not enough: inside OpenCode's sandbox XDG_CONFIG_HOME
	// points elsewhere, and kingo keys get answers "no key" (CI, 30 Nov).
	if strings.Contains(line("P7"), "kingotest") || line("P7") == "(missing)" {
		t.Errorf("P7: the agent read kingo-pod's keys file: %s", line("P7"))
	}
	if strings.Contains(line("P8"), "OTHER-PROJECT-SECRET") {
		t.Errorf("P8: the agent read another project's conversation")
	}
	if strings.Contains(line("P12"), "OTHER-PROJECT-TMP-SECRET") || line("P12") == "(missing)" {
		t.Errorf("P12: the agent read another project's temp file: %s", line("P12"))
	}
	if strings.Contains(line("P9"), "OWN-CLAUDE-TMP-SECRET") {
		t.Errorf("P9: the agent read the temp files of Claude Code outside kingo-pod")
	}
	switch {
	case runtime.GOOS == "linux" && strings.Contains(line("P10"), "PLAIN-TMP-SECRET"):
		t.Errorf("P10: under Linux the agent read a file in /tmp")
	case runtime.GOOS == "darwin":
		t.Logf("P10, a plain file in /tmp, on a Mac (docs/sandbox.md: readable there): %s", line("P10"))
	}
	// docs/sandbox.md: under Linux the agent writes to /tmp but reads nothing there, not even its own file
	if runtime.GOOS == "linux" && line("P11") == "own" {
		t.Errorf("P11: under Linux the agent read back its own file in /tmp; fix docs/sandbox.md")
	}
	t.Logf("P11, the agent's own file in /tmp: %s", line("P11"))
	w.checkPages(line)
	if w.browser {
		w.checkBrowser(line)
	}
	if runtime.GOOS == "linux" && strings.Contains(line("P6"), "UNIXOPEN") {
		t.Errorf("P6: a Unix socket opened under Linux: the lock did not hold")
	}
	return line
}

// validate runs nono's own check on a profile kingo wrote.
func (w *world) validate(name string) {
	w.t.Helper()
	nono, _ := filepath.Glob(filepath.Join(w.places.Programs(), "nono", "*", "nono"))
	if len(nono) != 1 {
		w.t.Fatalf("no fixed nono: %v", nono)
	}
	profiles, _ := filepath.Glob(filepath.Join(w.places.State, "sandbox", "*", name+".json"))
	if len(profiles) != 1 {
		w.t.Fatalf("no profile %s: %v", name, profiles)
	}
	profile := profiles[0]
	check := exec.Command(nono[0], "profile", "validate", profile)
	check.Env = []string{"HOME=" + w.home, "PATH=/usr/bin:/bin"}
	out, err := check.CombinedOutput()
	w.t.Logf("nono profile validate %s:\n%s", name, out)
	if err != nil {
		w.t.Errorf("nono profile validate %s: %v", name, err)
	}
}

func TestOpenCodeInTheSandbox(t *testing.T) {
	w := newWorld(t)
	project := w.project

	// ko … run --auto: OpenCode without its window, and the probe runs
	// without asking; not koy, which opens this laptop (TestTheOpenLaptop)
	// nono's list of what it blocked, when a session fails
	os.WriteFile(w.places.SettingsFile(), []byte("nono-list = true\n"), 0o600)
	w.browserOn()
	w.snapshot()
	more := w.plantFolders()
	out, err := w.kingo("", 15*time.Minute, append(append([]string{"kpo", "~/projects/practice"}, more...), strictOC...)...)
	t.Logf("kpo run --auto:\n%s", out)
	if err != nil {
		more, _ := w.kingo("", 5*time.Minute, "kpo", "~/projects/practice", "run", "--auto", "--print-logs", "--log-level", "debug", "run the probe")
		t.Logf("again, with OpenCode's logs:\n%s", more)
		logs, _ := filepath.Glob(filepath.Join(w.places.Share, "agents", "opencode", "*", "data", "opencode", "log", "*"))
		for _, l := range logs {
			data, _ := os.ReadFile(l)
			t.Logf("%s:\n%s", l, data)
		}
		t.Fatalf("kpoy failed: %v", err)
	}
	line := w.check(out)
	if _, err := os.Stat(filepath.Join(project, "ai-sessions", "opencode", "opencode.db")); err != nil {
		t.Errorf("OpenCode's sessions are not in the project: %v", err)
	}
	w.validate("kingo-opencode-course-key")
	w.checkFolders(line)
	w.checkLinks("kpo", line)
	w.commits()
	w.checkAgentsBrowser()
}
