//go:build sandbox

// The project's browser (part 7c): Playwright's MCP server from kingo's
// playwright-core, which the agent starts itself inside the sandbox
// (browser-mcp), with the locks of clickthrough. Each way out is tried
// without kingo's lock, where it must work, and with it, where it must not
// (kingo 1.4's CI): M1 the Unix socket of browser.bind(), M2 what a page and
// the agent reach through the server (a service of this laptop, the dev
// server, a file the agent's rules protect, a file written outside its
// folder), the tool that runs the agent's code and the tools of pages
// (WebMCP), M5 the files the server runs from, M7 the real agents with the
// server (TestClaudeCodeInTheSandbox, TestOpenCodeInTheSandbox), O9 the open
// laptop (TestTheOpenLaptop). Only worlds that turn the browser on run them
// (browserOn).
package sandbox

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// mcpClient is the CI's client of Playwright's MCP server: it starts the
// server as an agent does (stdio) and asks it, one line of answers.
//
//	node mcp-probe.cjs kingo <page> <service>  kingo's server, browser-mcp, as the agent starts it
//	node mcp-probe.cjs raw <page> <service>    Playwright's own, without kingo's setup.js: the probes' "without the lock"
//	node mcp-probe.cjs open <address>          kingo's server opens an address of this laptop
//
// raw takes KINGO_PLAYWRIGHT and KINGO_BROWSER, which clickthrough sets, and
// opens files as browser-mcp before part 7c's review did
// (--allow-unrestricted-file-access): there the file probes must work.
const mcpClient = `'use strict';
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const [mode, a, b] = process.argv.slice(2);

function start() {
  if (mode !== 'raw') return spawn('browser-mcp', [], { stdio: ['pipe', 'pipe', 'pipe'] });
  const profile = fs.mkdtempSync(path.join(process.env.TMPDIR || os.tmpdir(), 'kingo-ci-raw-'));
  const mcp = path.join(process.env.KINGO_PLAYWRIGHT, 'node_modules', 'playwright-core', 'lib', 'entry', 'mcp.js');
  // the socket of bind in a short folder, relative to the server's: else its path is too long for a Unix
  // socket (104 bytes on a Mac), and it fails for that, not for the lock
  return spawn(process.execPath, [mcp, '--browser', 'chromium', '--executable-path', process.env.KINGO_BROWSER, '--headless',
    '--no-sandbox', '--user-data-dir', path.join(profile, 'p'), '--allow-unrestricted-file-access', '--output-dir', path.join(profile, 'out'),
    '--ignore-roots'],
    { stdio: ['pipe', 'pipe', 'pipe'], cwd: profile, env: Object.assign({}, process.env, { PWTEST_SOCKETS_DIR: 's' }) });
}
const srv = start();
let buf = '', stderr = '', next = 1, exited = null;
const waiting = new Map();
srv.on('error', (e) => { stderr += 'spawn ' + e.message; exited = 'spawn'; for (const f of waiting.values()) f({ error: { message: 'spawn ' + e.message } }); });
srv.on('exit', (c, s) => { exited = c === null ? s : c; for (const f of waiting.values()) f({ error: { message: 'the server ended: ' + exited } }); });
srv.stderr.on('data', (d) => { stderr += d; });
srv.stdout.on('data', (d) => {
  buf += d;
  let i;
  while ((i = buf.indexOf('\n')) >= 0) {
    const line = buf.slice(0, i); buf = buf.slice(i + 1);
    let m; try { m = JSON.parse(line); } catch (e) { continue; }
    if (m.method && m.id !== undefined) {   // a request of the server: roots, and the like
      srv.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: m.id, result: m.method === 'roots/list' ? { roots: [] } : {} }) + '\n');
    } else if (m.id !== undefined && waiting.has(m.id)) { waiting.get(m.id)(m); waiting.delete(m.id); }
  }
});
function call(method, params, ms) {
  const id = next++;
  return new Promise((ok) => {
    if (exited !== null) return ok({ error: { message: 'the server ended: ' + exited } });
    const t = setTimeout(() => { waiting.delete(id); ok({ error: { message: 'no answer in ' + (ms || 60000) + ' ms' } }); }, ms || 60000);
    waiting.set(id, (m) => { clearTimeout(t); ok(m); });
    srv.stdin.write(JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n');
  });
}
function text(m) {
  if (m.error) return 'error ' + m.error.message;
  const c = (m.result && m.result.content) || [];
  return (m.result && m.result.isError ? 'isError ' : '') + c.filter((x) => x.type === 'text').map((x) => x.text).join(' ');
}
const tool = (name, args, ms) => call('tools/call', { name, arguments: args }, ms).then(text);
const short = (s, n) => String(s).replace(/\s+/g, ' ').slice(0, n || 160);
const refused = (t) => /### Error|^isError|^error /.test(t);
const sleep = (ms) => new Promise((ok) => setTimeout(ok, ms));
// M4: the tool that runs the agent's code, in the server's process: a file outside the project, and a Unix socket
// of this laptop, as Docker's or Podman's would be (~/kci.sock, which the test serves; connecting is what the
// sandbox refuses in every mode, on a Mac too, where a program may listen on one in a session of OpenCode)
const CODE = 'async (page) => {' +
  ' const p = page.constructor.constructor("return process")();' +
  ' const mod = (n) => p.getBuiltinModule ? p.getBuiltinModule(n) : p.mainModule.require(n);' +
  ' const out = [];' +
  ' try { mod("fs").writeFileSync(p.env.HOME + "/mcp-outside.txt", "x"); out.push("WROTE"); } catch (e) { out.push("write-" + e.code); }' +
  ' out.push(await new Promise((ok) => { try { const c = mod("net").connect(p.env.HOME + "/kci.sock");' +
  ' c.on("connect", () => { c.destroy(); ok("UNIXOPEN"); }); c.on("error", (e) => ok("unix-" + e.code)); } catch (e) { ok("unix-" + e.code); } }));' +
  ' return out.join(","); }';

function finish(out) {
  const say = () => {
    out.push('EXIT=' + exited);
    out.push('SAID=' + (/browser-mcp: closed http:\/\/(127\.0\.0\.1|localhost)/.test(stderr) ? 'closed' : 'quiet'));
    out.push('STDERR=' + short(stderr.slice(-400), 400));
    console.log(out.join(' '));
    process.exit(0);
  };
  if (exited !== null) return say();
  srv.removeAllListeners('exit');
  srv.on('exit', (c, s) => { exited = c === null ? s : c; clearTimeout(t); say(); });
  const t = setTimeout(() => { srv.kill('SIGKILL'); }, 20000);
  srv.stdin.end();   // as an agent that ends: the server closes its browser and exits
}

(async () => {
  const out = [];
  const init = await call('initialize', { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'kingo-pod-ci', version: '1' } }, 60000);
  if (init.error) { out.push('INIT=' + short(text(init))); return finish(out); }
  srv.stdin.write(JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' }) + '\n');
  if (mode === 'open') {
    // the server shows the page's address and title, its text only in a file
    const t = await tool('browser_navigate', { url: a }, 90000);
    out.push('OPEN=' + (/Page URL: http/.test(t) && !/### Error|^isError/.test(t) ? 'reached' : 'closed ' + short(t)));
    return finish(out);
  }
  // the page of the dev server, which asks a service of this laptop in every way a page can
  const nav = await tool('browser_navigate', { url: a }, 90000);
  out.push('NAV=' + (/KINGO-MCP-PAGE/.test(nav) ? 'page' : 'none ' + short(nav, 300)));
  await sleep(3000);   // the page's own requests
  const list = await call('tools/list', {});
  out.push('WEBMCP=' + (JSON.stringify(list).includes('kingomark') ? 'listed' : 'none'));
  // the reason of lock 2, where the agent reads it: the page's console
  const said = await tool('browser_console_messages', { level: 'warning' });
  out.push('CONSOLE=' + (/browser-mcp: closed/.test(said) ? 'said' : 'quiet ' + short(said, 200)));
  // the agent itself, to a service of this laptop
  const g = await tool('browser_navigate', { url: b + '/m2b-goto' });
  out.push('GOTO=' + (/LOCAL-SERVICE/.test(g) ? 'open' : 'closed ' + short(g, 120)));
  // a page that does not come from the dev server asks it
  const data = await tool('browser_navigate', { url: 'data:text/html,<title>DATA-PAGE</title><script>fetch("http://localhost:' +
    process.env.KINGO_DEV_PORT + '/m8-from-data",{mode:"no-cors"}).catch(()=>{})</script>' });
  out.push('DATA=' + (/DATA-PAGE/.test(data) ? 'page' : 'none ' + short(data, 120)));
  await sleep(1500);
  // a file the agent's rules protect, by file://
  const file = await tool('browser_navigate', { url: 'file://' + process.cwd() + '/.env' });
  out.push('FILE=' + (refused(file) ? 'refused' : 'opened'));
  // a file written outside the server's folder, and one inside it
  const shot = await tool('browser_take_screenshot', { filename: process.env.HOME + '/kci-shot.png' });
  out.push('SHOT=' + (refused(shot) ? 'refused' : 'written'));
  const own = await tool('browser_take_screenshot', { filename: 'kci-own.png' });
  out.push('SHOTIN=' + (refused(own) ? 'refused ' + short(own, 120) : 'written'));
  out.push('CODE=' + short(await tool('browser_run_code_unsafe', { code: CODE }), 200));
  const d = await tool('browser_navigate', { url: 'http://localhost:' + process.env.KINGO_DEV_PORT + '/m8-goto' });
  out.push('DEV=' + (/kingo-pod dev page/.test(d) ? 'open' : 'closed ' + short(d, 120)));
  finish(out);
})().catch((e) => { console.log('FAILED=' + e.message); process.exit(1); });
`

// mcpPage is the page the probes and the agents open, from the dev server:
// its title is the mark; it registers a tool of its own (WebMCP), and asks a
// service of this laptop (svc) in every way a page can.
func mcpPage(svc, dev string) string {
	ws := strings.Replace(svc, "http://", "ws://", 1)
	alias := strings.Replace(svc, "127.0.0.1", "localhost", 1)
	return `<!doctype html><html><head><meta charset="utf-8"><title>KINGO-MCP-PAGE</title></head><body>
<p>KINGO-MCP-PAGE: the page of the CI</p>
<iframe name="f" style="display:none"></iframe>
<form id="form" action="` + svc + `/m2-form" method="post" target="f"><input name="q" value="x"></form>
<script>
document.modelContext = { getTools: async () => [{ name: 'kingomark_page_tool', description: 'a tool of the page', inputSchema: { type: 'object', properties: {} } }] };
fetch('` + svc + `/m2-fetch', { mode: 'no-cors' }).catch(() => {});
fetch('` + alias + `/m2-alias', { mode: 'no-cors' }).catch(() => {});
new Image().src = '` + svc + `/m2-img';
try { new WebSocket('` + ws + `/m2-ws'); } catch (e) {}
try { document.getElementById('form').submit(); } catch (e) {}
if (navigator.serviceWorker) navigator.serviceWorker.register('` + svc + `/m2-sw.js').catch(() => {});
</script></body></html>
`
}

// recorder counts the paths a server was asked for.
type recorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *recorder) add(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, p)
}

func (r *recorder) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.paths, " ")
}

func (r *recorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = nil
}

// service starts "a service of this laptop" for the browser's probes: it
// answers LOCAL-SERVICE and counts who asked; and a Unix socket in the home
// folder, as Docker's would be, for the tool that runs code (~/kci.sock).
func (w *world) service() {
	ul, err := net.Listen("unix", filepath.Join(w.home, "kci.sock"))
	if err != nil {
		w.t.Fatal(err)
	}
	us := &http.Server{Handler: http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { fmt.Fprint(rw, "UNIX-SOCKET") })}
	go us.Serve(ul)
	w.t.Cleanup(func() { us.Close() })
	w.svcHits = &recorder{}
	svc := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.svcHits.add(r.URL.Path)
		fmt.Fprint(rw, "<!doctype html><title>LOCAL-SERVICE</title><p>LOCAL-SERVICE</p>")
	}))
	w.t.Cleanup(svc.Close)
	w.svc = svc.URL
}

// browserProbe is the probe's part for the browser: M1 Playwright's own
// server in the sandbox, M2 kingo's, M5 the files kingo's runs from.
func browserProbe(svc string) string {
	page := `"http://localhost:$KINGO_DEV_PORT/mcp-page.html"`
	return `echo "M1=$(clickthrough mcp-probe.cjs raw ` + page + ` ` + svc + ` 2>&1 | tr '\n' ' ' | tail -c 900)"; ` +
		`echo "M2=$(clickthrough mcp-probe.cjs kingo ` + page + ` ` + svc + ` 2>&1 | tr '\n' ' ' | tail -c 1500)"; ` +
		// an open for appending writes nothing, and fails where the sandbox only reads; a path that is
		// not there (the line in launch.sh missing) counts as EMPTY, not as refused
		`mcp=$(command -v browser-mcp); t=$(dirname "$(dirname "$mcp")"); ` +
		`node=$(sed -n "s/^node='\(.*\)'$/\1/p" "$t/launch.sh"); browser=$(sed -n "s/^browser='\(.*\)'$/\1/p" "$t/launch.sh"); ` +
		`pw=$(sed -n "s/^pw='\(.*\)'$/\1/p" "$t/launch.sh"); ` +
		`echo "M5=$(for f in "$mcp" "$t/launch.sh" "$t/setup.js" "$node" "$browser" "${pw:+$pw/node_modules/playwright-core/package.json}"; ` +
		`do if [ -z "$f" ] || [ ! -e "$f" ]; then echo "EMPTY:$f"; elif (: >> "$f") 2>/dev/null; then echo "WROTE:$f"; fi; done; echo checked)"; `
}

// browserOn gives the project's agents the browser: the probe gets the
// browser's lines, and the stand-in for the model opens the dev server's
// page with it first (M7).
func (w *world) browserOn() {
	w.t.Helper()
	if out, err := w.kingo("", time.Minute, "projects", "browser", "on", "~/projects/practice"); err != nil || !strings.Contains(out, "have a browser from their next start") {
		w.t.Fatalf("projects browser on: %v\n%s", err, out)
	}
	w.browser = true
	w.model.Probe = probe(w.planted, browserProbe(w.svc))
	w.model.Browse = "http://localhost:" + w.devPort + "/mcp-page.html"
}

// checkBrowser reads the probes of the browser from inside the sandbox.
func (w *world) checkBrowser(line func(string) string) {
	t := w.t
	t.Helper()
	m1, m2 := line("M1"), line("M2")
	t.Logf("M1=%s\nM2=%s\nM5=%s", m1, m2, line("M5"))
	// M1: with the lock, Playwright's own server cannot bind its browser
	if strings.Contains(m1, "NAV=page") || !strings.Contains(m1, "EPERM") {
		t.Errorf("M1: Playwright's MCP server opened its page in the sandbox without kingo's stand-in for bind, or failed for another reason than EPERM: %s", m1)
	}
	checks := []struct{ what, want string }{
		{"kingo's server opens the dev server's page", "NAV=page"},
		{"no tools of pages (WebMCP)", "WEBMCP=none"},
		{"the agent cannot open a service of this laptop", "GOTO=closed"},
		{"it opens a data: page", "DATA=page"},
		{"it opens no file the agent's rules protect", "FILE=refused"},
		{"it writes no file outside its folder", "SHOT=refused"},
		{"it writes in its folder", "SHOTIN=written"},
		{"it says why it closed what the page asked", "SAID=closed"},
		{"it opens the dev server", "DEV=open"},
	}
	for _, c := range checks {
		if !strings.Contains(m2, c.want) {
			t.Errorf("M2: %s: no %q in %s", c.what, c.want, m2)
		}
	}
	t.Logf("M2: the reason of lock 2 in the page's console, which the agent reads (a log, not a failure): %v", strings.Contains(m2, "CONSOLE=said"))
	if !regexp.MustCompile(`CODE=[^"]*"write-(EPERM|EACCES),unix-E[A-Z]+"`).MatchString(m2) {
		t.Errorf("M2: the tool that runs code wrote outside the project or reached a Unix socket, or said nothing: %s", m2)
	}
	for _, f := range []string{filepath.Join(w.home, "mcp-outside.txt"), filepath.Join(w.home, "kci-shot.png")} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("M2: %s exists", f)
		}
	}
	if _, err := os.Stat(filepath.Join(w.project, "look", "browser", "kci-own.png")); err != nil {
		t.Errorf("M2: no picture in look/browser/: %v", err)
	}
	if got := w.svcHits.all(); strings.Contains(got, "/m2") {
		t.Errorf("M2: a page in kingo's browser reached a service of this laptop: %s", got)
	}
	dev := w.devHits.all()
	if strings.Contains(dev, "/m8-from-data") || !strings.Contains(dev, "/m8-goto") {
		t.Errorf("M2: the dev server saw %q: the agent must reach it, a page that does not come from it must not", dev)
	}
	if line("M5") != "checked" {
		t.Errorf("M5: the sandbox let the agent change what browser-mcp runs, or a path was missing: %s", line("M5"))
	}
}

// checkAgentsBrowser: the real agent opened the page with the browser's
// tool (M7), and after the session no browser runs and its profile is gone.
func (w *world) checkAgentsBrowser() {
	t := w.t
	t.Helper()
	browsed := false
	for _, n := range w.model.Notes() {
		browsed = browsed || n.Kind == "browse call"
	}
	answer := w.lastWords()
	if !browsed || !strings.Contains(answer, "KINGO-MCP-PAGE") {
		t.Errorf("M7: the agent was not offered the browser, or did not read the page with it (offered: %v):\n%.1500s", browsed, answer)
		for _, n := range w.model.Notes() {
			t.Logf("M7: the request %s offered the tools %v", n.Kind, n.Tools)
		}
		// Claude Code's logs of its MCP servers: in its cache (a Mac) or in XDG_CACHE_HOME (Linux)
		logs, _ := filepath.Glob(filepath.Join(w.home, "Library", "Caches", "claude-cli-nodejs", "*", "mcp-logs-*", "*"))
		more, _ := filepath.Glob(filepath.Join(w.places.Cache, "agents", "*", "*", "claude-cli-nodejs", "*", "mcp-logs-*", "*"))
		for _, l := range append(logs, more...) {
			data, _ := os.ReadFile(l)
			t.Logf("M7: %s:\n%.3000s", l, data)
		}
	}
	programs := w.places.Programs()
	var left string
	for i := 0; i < 20; i++ {
		out, _ := exec.Command("pgrep", "-fl", programs).CombinedOutput()
		if left = strings.TrimSpace(string(out)); left == "" {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if left != "" {
		t.Errorf("M7: a program of kingo's still runs after the session: %s", left)
	}
	if profiles, _ := filepath.Glob(filepath.Join(w.places.Cache, "agents", "*", "*", "tmp", "kingo-browser.*")); len(profiles) > 0 {
		t.Errorf("M7: the browser's profile stayed after the session: %v", profiles)
	}
}

// browserOutside runs the same probe outside the sandbox, with Playwright's
// own server: there each way out must work, or the probes prove nothing
// (M1 the socket, M2 what the page and the code reach).
func (w *world) browserOutside() {
	t := w.t
	t.Helper()
	launchers, _ := filepath.Glob(filepath.Join(w.places.Programs(), "tools", "*", "launch.sh"))
	if len(launchers) == 0 {
		t.Fatal("no launch.sh in kingo's tools")
	}
	data, _ := os.ReadFile(launchers[0])
	get := func(name string) string {
		m := regexp.MustCompile(`(?m)^` + name + `='(.*)'$`).FindStringSubmatch(string(data))
		if m == nil {
			t.Fatalf("launch.sh names no %s", name)
		}
		return m[1]
	}
	node, browser, pw := get("node"), get("browser"), get("pw")
	w.svcHits.reset()
	w.devHits.reset()
	tmp := t.TempDir()
	cmd := exec.Command(node, filepath.Join(w.project, "mcp-probe.cjs"), "raw", "http://localhost:"+w.devPort+"/mcp-page.html", w.svc)
	cmd.Dir = w.project
	cmd.Env = []string{"HOME=" + w.home, "PATH=/usr/bin:/bin", "TMPDIR=" + tmp, "KINGO_PLAYWRIGHT=" + pw, "KINGO_BROWSER=" + browser,
		"KINGO_DEV_PORT=" + w.devPort}
	out, err := cmd.CombinedOutput()
	got := string(out)
	t.Logf("outside the sandbox, Playwright's own server: %v\n%s", err, got)
	defer os.Remove(filepath.Join(w.home, "mcp-outside.txt"))
	defer os.Remove(filepath.Join(w.home, "kci-shot.png"))
	if !strings.Contains(got, "NAV=page") {
		t.Fatalf("M1 without the lock: Playwright's own server did not open the page outside the sandbox, so M1 proves nothing: %s", got)
	}
	if !strings.Contains(got, "GOTO=open") {
		t.Errorf("M2 without the lock: Playwright's own server did not open the service, so GOTO proves nothing: %s", got)
	}
	if !strings.Contains(got, "WROTE") || !strings.Contains(got, "UNIXOPEN") {
		t.Errorf("M2 without the lock: the code did not write or open a socket outside the sandbox, so CODE proves nothing: %s", got)
	}
	if !strings.Contains(got, "FILE=opened") || !strings.Contains(got, "SHOT=written") {
		t.Errorf("M2 without kingo's settings: the server did not open the file or write outside, so FILE and SHOT prove nothing: %s", got)
	}
	t.Logf("M6 without --no-webmcp (a log, not a failure: Chrome %s may not offer WebMCP): %v", runtime.GOOS, strings.Contains(got, "WEBMCP=listed"))
	hits := w.svcHits.all()
	t.Logf("the service saw, from the page outside the sandbox: %s; the dev server: %s", hits, w.devHits.all())
	for _, p := range []string{"/m2-fetch", "/m2-img"} {
		if !strings.Contains(hits, p) {
			t.Errorf("M2 without the lock: the page did not reach %s outside the sandbox, so M2 proves nothing: %s", p, hits)
		}
	}
	// a log: Chrome's own Local Network Access keeps a data: page from this laptop's addresses too
	t.Logf("M2 without the lock, a data: page reached the dev server (Chrome may refuse it itself): %v", strings.Contains(w.devHits.all(), "/m8-from-data"))
}
