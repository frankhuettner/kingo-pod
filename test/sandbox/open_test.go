//go:build sandbox

// The open laptop (Frank, 2 Dec 2026: "1. a"): kcy and koy open every port
// on this laptop to the agent, to connect and to listen, and look and
// clickthrough lose their locks; kc and ko keep it closed. The fake model
// sits at the address of this laptop's network card, as the real one sits
// on the internet: a route to 127.0.0.1 would open the laptop to every
// program that follows the proxy variables (docs/sandbox.md).
package sandbox

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openProbe asks what of this laptop the agent reaches: another service
// (O1), a server of its own on a port of its choosing (O2), the service
// from clickthrough's browser (O3), and how kingo started it (O4, O5).
func openProbe(other string, port int) string {
	return `echo "O1=$(curl -s -m 5 ` + other + ` 2>&1 | head -c 160)"; ` +
		fmt.Sprintf(`echo "O2=$(clickthrough listen.cjs %d 2>&1 | tr '\n' ' ' | head -c 300)"; `, port) +
		`echo "O3=$(clickthrough page.cjs ` + other + ` 2>&1 | tr '\n' ' ' | head -c 600)"; ` +
		`echo "O4=${KINGO_OPEN_LAPTOP:-}"; ` +
		`echo "O5=$(env | grep -i '^no_proxy=' | tr '\n' ' ' | head -c 200)"; ` +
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
	other := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { io.WriteString(rw, "LOCAL-SERVICE") }))
	t.Cleanup(other.Close)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	for name, text := range map[string]string{"listen.cjs": listenScript, "page.cjs": pageScript} {
		if err := os.WriteFile(filepath.Join(w.project, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w.model.Probe = openProbe(other.URL, port)
	model, ca := w.modelOnCard()
	env := []string{"KINGO_MODEL_UPSTREAM=" + model, "KINGO_MODEL_CA=" + ca}

	for _, c := range []struct {
		name string
		args []string
		open bool
	}{
		{"Claude Code, kc", append([]string{"kc", "~/projects/practice"}, strict...), false},
		{"Claude Code, kcy", []string{"kcy", "~/projects/practice", "-p", "run the probe"}, true},
		{"OpenCode, ko", append([]string{"ko", "~/projects/practice"}, strictOC...), false},
		{"OpenCode, koy", []string{"koy", "~/projects/practice", "run", "run the probe"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := w.kingoEnv(env, "", 15*time.Minute, c.args...)
			t.Logf("%s:\n%s", c.args[0], out)
			if err != nil {
				t.Fatalf("%s failed: %v", c.args[0], err)
			}
			line := w.answer(t)
			for _, k := range []string{"O1", "O2", "O3", "O4", "O5"} {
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
			}
			for _, k := range checks {
				if k.ok != c.open {
					t.Errorf("%s: with the laptop open %v, the agent %s: %v (%q)", k.key, c.open, k.what, k.ok, line(k.key))
				}
			}
			if !c.open && !strings.Contains(line("O3"), "PAGE=error") {
				t.Errorf("O3: clickthrough's browser did not say why: %q", line("O3"))
			}
		})
	}
}
