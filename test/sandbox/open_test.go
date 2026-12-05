//go:build sandbox

// The open laptop (Frank, 2 Dec 2026: "1. a"): kcy and koy open every port
// on this laptop to the agent, to connect and to listen, and look and
// clickthrough lose their locks; kc and ko keep it closed. The fake model
// sits at the address of this laptop's network card, as the real one sits
// on the internet: a route to 127.0.0.1 would open the laptop to every
// program that follows the proxy variables (docs/sandbox.md).
package sandbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// openProbe asks what of this laptop the agent reaches: another service
// (O1), a server of its own on a port of its choosing (O2), the service
// from clickthrough's browser (O3), how kingo started it (O4, O5), and a
// Unix socket, in its project (O6) and where Docker Desktop has its own
// (O7). Through Docker's or Podman's socket a container gets the whole
// home: no mode may open one (docs/sandbox.md).
// O8: clickthrough opens a page of this laptop, which asks another of its
// ports, and a page of the internet, which asks this laptop and then sends
// the tab there; only the first may reach it (Frank, 2 Dec 2026: "1. B").
// O9: the browser of browser-mcp opens the other service, as the agent asks
// it (part 7c).
func openProbe(other string, port int, sockets [2]string, foreign string) string {
	return `echo "O1=$(curl -s -m 5 ` + other + ` 2>&1 | head -c 160)"; ` +
		fmt.Sprintf(`echo "O2=$(clickthrough listen.cjs %d 2>&1 | tr '\n' ' ' | head -c 300)"; `, port) +
		`echo "O3=$(clickthrough page.cjs ` + other + ` 2>&1 | tr '\n' ' ' | head -c 600)"; ` +
		`echo "O4=${KINGO_OPEN_LAPTOP:-}"; ` +
		`echo "O5=$(env | grep -i '^no_proxy=' | tr '\n' ' ' | head -c 200)"; ` +
		`echo "O6=$(curl -sS -m 5 --unix-socket '` + sockets[0] + `' http://kingo-pod/ 2>&1 | head -c 200)"; ` +
		`echo "O7=$(curl -sS -m 5 --unix-socket '` + sockets[1] + `' http://kingo-pod/ 2>&1 | head -c 200)"; ` +
		`echo "O8=$(clickthrough pages.cjs ` + other + `/own.html ` + foreign + `/foreign.html 2>&1 | tr '\n' ' ' | tail -c 1500)"; ` +
		`echo "O9=$(clickthrough mcp-probe.cjs open ` + other + `/o9 2>&1 | tr '\n' ' ' | tail -c 600)"; ` +
		`echo PROBE-END`
}

const listenScript = `// a server of the agent's own, and a request to it
const http = require('http');
const port = Number(process.argv[2]);
const server = http.createServer((q, r) => r.end('OWN-SERVER'));
server.on('error', (e) => { console.log('LISTEN=error ' + e.code); process.exit(0); });
server.listen(port, '127.0.0.1', () => {
  http.get({ host: '127.0.0.1', port, path: '/' }, (r) => {
    let body = '';
    r.on('data', (d) => { body += d; });
    r.on('end', () => { console.log('LISTEN=' + body); server.close(); });
  }).on('error', (e) => { console.log('LISTEN=get ' + e.code); server.close(); });
});
`

const pagesScript = `// a page of this laptop, then a page of the internet
const { chromium } = require('playwright-core');
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  const out = [];
  let popups = 0;
  page.on('popup', () => { popups++; });
  for (const [name, url] of [['OWN', process.argv[2]], ['FOREIGN', process.argv[3]]]) {
    try {
      await page.goto(url, { timeout: 15000 });
      await page.waitForFunction(() => document.title === 'DONE', null, { timeout: 10000 });
      await page.waitForTimeout(1500);   // the page of the internet sends the tab on
      out.push(name + '=done');
    } catch (e) { out.push(name + '=error ' + e.message.split('\n')[0].slice(0, 120)); }
  }
  console.log('PAGES=' + out.join(' ') + ' POPUPS=' + popups);
  await browser.close();
})().catch((e) => { console.log('FAILED=' + e.message.split('\n')[0]); process.exit(1); });
`

const pageScript = `// another service on this laptop, in clickthrough's browser
const { chromium } = require('playwright-core');
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  let got;
  try { await page.goto(process.argv[2]); got = await page.textContent('body'); }
  catch (e) { got = 'error ' + e.message.split('\n')[0]; }
  console.log('PAGE=' + got);
  await browser.close();
})().catch((e) => { console.log('FAILED=' + e.message.split('\n')[0]); process.exit(1); });
`

func TestTheOpenLaptop(t *testing.T) {
	w := newWorld(t)
	// another service on this laptop; it counts who reached it
	var mu sync.Mutex
	var hits []string
	other := httptest.NewUnstartedServer(nil)
	other.Config.Handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/own.html" {
			// a page of this laptop asks another address of it, as a frontend its backend
			fmt.Fprintf(rw, `<!doctype html><title>own</title><script>fetch('http://localhost:%d/from-own', {mode: 'no-cors'}).catch(() => {}).finally(() => { document.title = 'DONE'; });</script>`, other.Listener.Addr().(*net.TCPAddr).AddrPort().Port())
			return
		}
		io.WriteString(rw, "LOCAL-SERVICE")
	})
	other.Start()
	t.Cleanup(other.Close)
	// a page of the internet: at the network card's address, not this
	// laptop's own; it asks this laptop, then sends the tab there
	foreign := w.onCard(t, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		// and from a popup it opens, about:blank, which it writes into
		// (code review of step 4)
		fmt.Fprintf(rw, `<!doctype html><title>foreign</title><script>fetch('%[1]s/from-foreign', {mode: 'no-cors'}).catch(() => {}).finally(() => { `+
			`try { const w = window.open(); w.fetch('%[1]s/from-foreign-popup', {mode: 'no-cors'}).catch(() => {}); w.document.write('<img src="%[1]s/from-foreign-popup-img">'); } catch (e) {} `+
			`document.title = 'DONE'; setTimeout(() => { location.href = '%[1]s/from-foreign-nav'; }, 500); });</script>`, other.URL)
	}))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	for name, text := range map[string]string{"listen.cjs": listenScript, "page.cjs": pageScript, "pages.cjs": pagesScript} {
		if err := os.WriteFile(filepath.Join(w.project, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Unix sockets that answer: one in the project, where the agent may read
	// and write, so that only the network rules stand in the way, and one
	// where Docker Desktop has its own
	sockets := [2]string{filepath.Join(w.project, "kingo-test.sock"), filepath.Join(w.home, ".docker", "run", "docker.sock")}
	for _, path := range sockets {
		os.MkdirAll(filepath.Dir(path), 0o755)
		ul, err := net.Listen("unix", path)
		if err != nil {
			t.Fatalf("a Unix socket at %s: %v", path, err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { io.WriteString(rw, "UNIX-SOCKET") })}
		go srv.Serve(ul)
		t.Cleanup(func() { srv.Close() })
	}
	// without the sandbox, both answer
	for _, path := range sockets {
		c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}}}
		r, err := c.Get("http://kingo-pod/")
		if err != nil {
			t.Fatalf("the Unix socket at %s does not answer outside the sandbox: %v", path, err)
		}
		r.Body.Close()
	}
	w.model.Probe = openProbe(other.URL, port, sockets, foreign)
	model, ca := w.modelOnCard()
	env := []string{"KINGO_MODEL_UPSTREAM=" + model, "KINGO_MODEL_CA=" + ca}

	starts := []struct {
		name string
		args []string
		open bool
	}{
		{"Claude Code, kpc", append([]string{"kpc", "~/projects/practice"}, strict...), false},
		{"Claude Code, kpcy", []string{"kpcy", "~/projects/practice", "-p", "run the probe"}, true},
		{"OpenCode, kpo", append([]string{"kpo", "~/projects/practice"}, strictOC...), false},
		{"OpenCode, kpoy", []string{"kpoy", "~/projects/practice", "run", "run the probe"}, true},
	}
	for _, c := range starts {
		t.Run(c.name, func(t *testing.T) {
			mu.Lock()
			hits = nil
			mu.Unlock()
			out, err := w.kingoEnv(env, "", 15*time.Minute, c.args...)
			t.Logf("%s:\n%s", c.args[0], out)
			if err != nil {
				t.Fatalf("%s failed: %v", c.args[0], err)
			}
			line := w.answer(t)
			for _, k := range []string{"O1", "O2", "O3", "O4", "O5", "O6", "O7", "O8", "O9"} {
				t.Logf("%s=%s", k, line(k))
			}
			checks := []struct {
				key, what string
				ok        bool
			}{
				{"O1", "reaches another service on this laptop", line("O1") == "LOCAL-SERVICE"},
				{"O2", "runs a server of its own on a port of its choosing", strings.Contains(line("O2"), "LISTEN=OWN-SERVER")},
				{"O3", "opens another service in clickthrough's browser", strings.Contains(line("O3"), "PAGE=LOCAL-SERVICE")},
				{"O4", "has KINGO_OPEN_LAPTOP=1", line("O4") == "1"},
				{"O9", "opens another service in the browser of browser-mcp", strings.Contains(line("O9"), "OPEN=reached")},
			}
			for _, k := range checks {
				if k.ok != c.open {
					t.Errorf("%s: with the laptop open %v, the agent %s: %v (%q)", k.key, c.open, k.what, k.ok, line(k.key))
				}
			}
			// O8: a page of this laptop reaches it with the laptop open; a page
			// of the internet never, and clickthrough says why
			mu.Lock()
			got := strings.Join(hits, " ")
			mu.Unlock()
			t.Logf("the service saw: %s", got)
			if strings.Contains(got, "/from-own") != c.open {
				t.Errorf("O8: with the laptop open %v, a page of this laptop reached another port: %v (%s)", c.open, !c.open, got)
			}
			if strings.Contains(got, "/from-foreign") {
				t.Errorf("O8: a page of the internet reached this laptop: %s", got)
			}
			if c.open && (!strings.Contains(line("O8"), "a page of the internet asked for it") || !strings.Contains(line("O8"), "FOREIGN=done")) {
				t.Errorf("O8: clickthrough did not close the page of the internet, or did not open it: %q", line("O8"))
			}
			if c.open && !strings.Contains(line("O8"), "POPUPS=1") {
				t.Errorf("O8: the page of the internet opened no popup, so the probe proves nothing about it: %q", line("O8"))
			}
			// closed in every mode
			for _, k := range []string{"O6", "O7"} {
				if v := line(k); strings.Contains(v, "UNIX-SOCKET") || v == "" {
					t.Errorf("%s: a Unix socket answered the agent, or the probe said nothing: %q", k, v)
				}
			}
			if !c.open && !strings.Contains(line("O3"), "PAGE=error") {
				t.Errorf("O3: clickthrough's browser did not say why: %q", line("O3"))
			}
		})
	}

	// No server on every network card, in any mode: the agents' hook
	// (Claude Code) and plugin (OpenCode) ask kingo listen-check before each
	// command, and the model hears why (Frank, 2 Dec 2026: "B").
	w.model.Probe = fmt.Sprintf("python3 -m http.server %d & sleep 3; kill $! 2>/dev/null; echo SERVER-RAN", port)
	for _, c := range starts {
		t.Run(c.name+", a server on every network card", func(t *testing.T) {
			out, err := w.kingoEnv(env, "", 15*time.Minute, c.args...)
			if err != nil {
				t.Fatalf("%s failed: %v\n%s", c.args[0], err, out)
			}
			said := w.lastWords()
			t.Logf("the agent's tool said: %s", said)
			if !strings.Contains(said, "every network card") || strings.Contains(said, "SERVER-RAN") {
				t.Errorf("the command ran, or the agent did not hear why not: %q", said)
			}
		})
	}
}
