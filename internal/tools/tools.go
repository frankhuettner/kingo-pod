// Package tools writes look and clickthrough, the two commands with which an
// agent sees and tries the pages it writes (kingo 1.4: setup/claude/bin,
// clickthrough-setup.js). look makes pictures of an HTML page; clickthrough
// runs a script that clicks through one. Both run inside the sandbox, with
// kingo's browser, Node.js and playwright-core, and with the locks of
// setup.js: no page reaches a service on this laptop over http or a
// WebSocket.
//
// kingo writes them before each session, with the paths of the fixed
// copies, into a folder named after its content: a session that runs keeps
// its folder when a newer kingo writes another.
package tools

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed assets
var assets embed.FS

// Paths are the fixed copies look and clickthrough use; a copy that is not
// there yet makes them say what to do.
type Paths struct {
	Node       string // the program node
	Browser    string // chrome-headless-shell
	Playwright string // the folder that holds node_modules/playwright-core
}

// files are the files of the folder, by their path in it, and their mode.
var files = []struct {
	name, asset string
	mode        os.FileMode
}{
	{"bin/look", "assets/look.sh", 0o755},
	{"bin/clickthrough", "assets/clickthrough.sh", 0o755},
	{"setup.js", "assets/setup.js", 0o644},
	{"look.cjs", "assets/look.cjs", 0o644},
}

// Write puts look and clickthrough into <programs>/tools/<name> and returns
// that folder; its bin/ goes on the agent's PATH. Other folders there go,
// but the newest of them, for a session that may still use it.
func Write(programs string, p Paths) (string, error) {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	h := sha256.New()
	texts := make([]string, len(files))
	for i, f := range files {
		data, err := assets.ReadFile(f.asset)
		if err != nil {
			return "", err
		}
		texts[i] = strings.NewReplacer("__NODE__", quote(p.Node), "__BROWSER__", quote(p.Browser),
			"__PLAYWRIGHT__", quote(p.Playwright)).Replace(string(data))
		h.Write([]byte(f.name + "\x00" + texts[i] + "\x00"))
	}
	parent := filepath.Join(programs, "tools")
	dir := filepath.Join(parent, hex.EncodeToString(h.Sum(nil))[:12])
	if _, err := os.Stat(filepath.Join(dir, ".done")); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".new-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for i, f := range files {
		path := filepath.Join(tmp, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		text := strings.ReplaceAll(texts[i], "__HERE__", quote(dir))
		if err := os.WriteFile(path, []byte(text), f.mode); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, ".done"), nil, 0o644); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	os.RemoveAll(dir) // a half one from before
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	removeOld(parent, filepath.Base(dir))
	return dir, nil
}

// removeOld removes the folders but keep and the newest other one.
func removeOld(parent, keep string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	var others []os.FileInfo
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && e.IsDir() && e.Name() != keep && !strings.HasPrefix(e.Name(), ".") {
			others = append(others, fi)
		}
	}
	slices.SortFunc(others, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for i, fi := range others {
		if i > 0 {
			os.RemoveAll(filepath.Join(parent, fi.Name()))
		}
	}
}

// Briefing is what kingo tells both agents about look and clickthrough
// (kingo 1.4: CLAUDE_PAGE_HINT, CLAUDE_LOOK_HINT, claude_look_hint_in), in
// ai-briefing/from-kingo/.
const Briefing = `# Look at the pages you write

When you have written or changed an HTML page, look at it before you say it is done. Run: ` + "`look <file.html>`" + ` (add ` + "`--width 600`" + ` for a phone, ` + "`--pdf`" + ` for the page as it prints). It makes pictures of the whole page in the folder ` + "`look/`" + `. Read them with your tool for reading files and check the layout.

To click through a page as a person would (fill in a form, press a button, read what the page shows then), write a short Node.js script that uses ` + "`require(\"playwright-core\")`" + `, name it ` + "`.cjs`" + `, and run it with: ` + "`clickthrough <script.cjs>`" + ` (` + "`clickthrough --help`" + ` shows an example). There ` + "`chromium.launch()`" + ` starts the same browser; open a file with ` + "`require(\"url\").pathToFileURL(path).href`" + `. Pages on the internet work too, by https.

The names say what they do: look takes a picture of a page, clickthrough clicks through it, and to read the internet you have your web tools.

In look and clickthrough, http addresses and WebSockets are closed, so that no page can reach the programs on this laptop. For a dev server of this project (Vite and the like), run: ` + "`clickthrough --dev <port> <script.cjs>`" + `; the sandbox opens one port for it, ` + "`$KINGO_DEV_PORT`" + `. Under Linux and in WSL you may start the dev server yourself on that port (npm run dev). On a Mac the sandbox lets no program listen there: say so, and leave it to the student to start it in their own terminal.

When look or clickthrough says the browser is missing or cannot start, do not try to install anything: tell the student the command it names.
`
