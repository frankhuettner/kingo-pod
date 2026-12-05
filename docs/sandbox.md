# What the sandbox keeps apart

`kpc` and `kpo` start the coding agent (Claude Code or OpenCode) inside
[nono](https://github.com/nolabs-ai/nono). This page says what the agent can
reach there, what it cannot, and what stays shared. Every line under
"cannot" is a probe in the CI's sandbox test (`test/sandbox`, P1 to P12, H1
and S1, L1 to D1 for look and clickthrough, and M1 to M7 for a project's
browser), on Ubuntu (x86-64 and arm64) and on macOS, with
the real nono, Claude Code and OpenCode; A1 to A14, with the course's apps
in Podman, on Ubuntu only (`test/sandbox/apps_test.go`), which also logs
A15 and A16 (see below). These probes start the agents with this laptop
closed, as `kpc` and `kpo` do; O1 to O4 show what `kpcy`, `kpcyl` and `kpoy` open,
and O6 and O7 that no mode opens a Unix socket (`test/sandbox/open_test.go`,
see "The open laptop").

## What the agent can reach

- its project folder, to read and write; the conversations live there too,
  in `ai-sessions/` (Claude Code's folder links there)
- its own folders for this project, named after the project's ID:
  - `~/.local/share/kingo-pod/agents/<agent>/<project ID>/`: its settings,
    login and data (OpenCode's logs)
  - `~/.cache/kingo-pod/agents/<agent>/<project ID>/`: its temp files (`TMPDIR`
    points there) and caches. You may delete them between sessions, not
    while the agent runs: under Linux the sandbox would then refuse the
    folder kingo-pod makes again.
  - on a Mac, Claude Code's own cache for this project
    (`~/Library/Caches/claude-cli-nodejs/<project>`, the logs of its MCP
    servers; see below)
- the fixed copies of the programs kingo-pod brings (read only), the browser,
  Node.js and playwright-core among them, and the fonts you installed
  (`~/Library/Fonts`; `~/.local/share/fonts`, `~/.fonts`), so that a page
  shows them
- more folders the student gives the project (`kp projects`, then the
  project, then Folders) or one start (`kpc --read <folder>`, `--write
  <folder>`): to read, or to read and write. The rules are those of a
  project's folder, plus: not in the project, the project not in it, and
  no other kingo-pod project to write in. kingo-pod commits only the project, so
  it keeps no copy of what the agent changes there. The agent learns of
  them at its start, not from `AGENTS.md`, which lies in git
- the model, through nono's proxy, which adds the key on the way out: the
  project's OpenRouter key (GLM), or for Claude Code its Anthropic key
  (Claude's models, `api.anthropic.com`). Both go out as
  `Authorization: Bearer`; the agent holds only nono's stand-in. The CI
  runs the probes with each (`TestClaudeCodeWithAnthropicKey`)
- the student's dev server, on one port (`KINGO_DEV_PORT`, 5173 unless the
  student names another): on a Mac to connect, under Linux and WSL also to
  listen, so that the agent can start it there. Never a port of apps:
  not the usual ones (n8n 5678, Langflow 7860 and the others of kingo-pod
  1.4), and not those of the apps of any course on this laptop, with its
  `port-offset` (abp-fmba-2027: Langflow 9888). kingo-pod takes 5173 then, and
  `clickthrough --dev` refuses them too
- look and clickthrough, which kingo-pod puts first on the agent's PATH (see
  below)
- the course's apps, once `kp up` has set them up:
  - each on its port, which is open as the dev server's is: on a Mac to
    connect, under Linux and WSL also to listen.
  - n8n and Langflow at `$N8N_BASE_URL` and `$LANGFLOW_BASE_URL`, with the
    agent's keys in `$N8N_API_KEY` and `$LANGFLOW_API_KEY`. In n8n, the
    agent's key has fewer scopes than kingo-pod's: workflows, executions, data
    tables, folders and tags, without deleting or moving; credentials only
    listed and read, never their secret. Langflow has one key. The keys
    work only on this laptop: the apps answer only on 127.0.0.1. Not
    through nono's proxy, which would hold the keys: a route to this laptop
    opens every service here to the agent (below; Frank, 1 Dec 2026).
  - PostgreSQL as the role `agent` (`PGHOST`, `PGPORT`, `PGUSER`,
    `PGDATABASE`, `PGPASSWORD`; its own password only): it reads the
    course's data in `classroom` and builds only in the schema `project`.
  - What this leaves open: a workflow or flow the agent builds can use the
    project's keys that lie in n8n and Langflow, and so send them anywhere
    (the starter of a course says so). Under WSL the sandbox does not lock
    the network (see `wsl2_proxy_policy` in `internal/sandbox/profile.go`):
    there the agent reaches every port on this laptop, and A14 does not
    hold.
- What nono's proxy leaves open: it forwards to every address on this
  laptop (nono's docs, networking, "Always-Denied Destinations": "Private
  network addresses … are allowed"; no setting of nono 0.83 changes that
  without closing the internet too). `NO_PROXY` holds this laptop, so
  ordinary programs go there directly, where the sandbox refuses them but
  the open ports (A14); one that sends its request to the proxy on purpose
  (`curl --noproxy '' -x "$HTTP_PROXY" …`) gets through (A16, logged). A
  route of nono's to this laptop would take it out of `NO_PROXY`, and nono
  refuses to have it put back (`network.no_proxy`: "conflicts with proxy
  route upstream '127.0.0.1'", CI run 46579953491): then every program
  that follows `HTTPS_PROXY` reaches every service here. So kingo-pod has no
  such route, and the CI's fake model sits at an address of the runner's
  network card, not at 127.0.0.1, with https and a CA made for the test
  (nono takes http only for this laptop; `tls_ca`). A15 logs the
  variables.

## What the agent cannot reach

| What | Probe |
|---|---|
| other files in your home folder | P1 |
| writing anywhere outside its project and its own folders | P2 |
| writing in a folder it was given to read (it reads there: P14; it writes in one to read and write: P16) | P15 |
| your key, OpenRouter's or Anthropic's: not in its environment, not through `kp keys get`, not in `keys.toml` | P3, P4, P7 |
| with Touch ID for the keys: the socket of kp's session, which holds the key for nono, even with its path (the connect is refused; the session also answers only kp started by that nono); its variables never reach the agent | K1, K2 |
| Unix sockets (Docker, Podman, systemd), in every mode, y too: on a Mac nono's `(deny network*)` (connect to a socket is network-outbound there; nono 0.83, sandbox/macos.rs), under Linux and WSL kingo-pod's own lock (seccomp), as Landlock does not cover sockets | P6, O6, O7 |
| another project's conversations (in that project) and config (in kingo-pod's folder) | P8 |
| another project's temp files | P12 |
| the temp files of Claude Code outside kingo-pod (`/tmp/claude-<uid>`) | P9 |
| from a page of the internet in look or clickthrough: an http address on this laptop (a service there), in every mode; with y the agent's script and the pages of this laptop reach it | C1, O8 |
| from a page in the browser of a project (browser-mcp) and from the agent through it: a service on this laptop by fetch, picture, form, WebSocket, service worker or `localhost`; the dev server only from its own page or the agent; with y the agent reaches this laptop's services | M2, O9 |
| in that browser: the Unix socket Playwright's MCP server opens for its browser (`browser.bind()`) | M1 |
| through that browser's tool that runs the agent's code (`browser_run_code_unsafe`): a file outside the project, a connection to a Unix socket of this laptop | M2 |
| through that browser's other tools, which go without asking: a file by `file://` (also one the agent's rules protect, such as `.env`), and writing a file outside `look/browser/` | M2 |
| changing the programs that browser runs (browser-mcp, setup.js, Node.js, Chrome, playwright-core) | M5 |
| a hard link in the project to a file outside, such as kingo-pod's keys | H1 |
| in n8n: making a credential, deleting a workflow (its key's scopes) | A3 |
| kingo-pod's own n8n key and the apps' secrets in `~/.config/kingo-pod/apps/` (it holds its own n8n key and Langflow's) | A4, A11 |
| another service on this laptop, but through nono's proxy on purpose (above); open with y | A14, O1 |
| listening on a port of its own choosing (not the dev server's); open with y | O2 |
| in PostgreSQL: changing the course's data, building in `public`, the databases of n8n and Langflow | A8, A9 |
| Podman, and so the apps' containers and data (Linux; on a Mac its machine's socket: probe 5 of step 4) | A10 |
| through kingo-pod, which runs outside the sandbox: a link the agent put in the project, for kingo-pod to read or write through at its next start (see below) | S1 |

kingo-pod keeps the passwords of the courses it installed beside the keys, in
`~/.config/kingo-pod/courses.toml`, and the passwords and keys of each course's
apps in `~/.config/kingo-pod/apps/<course>.toml`. The sandbox grants nothing in
that folder; P7 shows it for `keys.toml` there.

Each project has its own folders, so an agent in one project cannot read
what an agent did in another, even with the same key. Before 30 Nov 2026 all
projects shared one folder per agent; kingo 1.4 still does. The folders are
named after the project's ID, which kingo-pod writes into the first line of the
project's `AGENTS.md`: a project folder that moved keeps them.

## kingo-pod itself, outside the sandbox

kingo-pod runs outside the sandbox. At each start it writes its files into the
project (`AGENTS.md`, `.gitignore`, the `from-kingo-pod/` folders, the links in
`.claude/skills/`; with a course, `course-material/` too) and into the
agent's own folders, and it commits before and after each session. In between, the agent can change everything there,
and put links there too. So kingo-pod:

- works in the project and in the agent's folders through Go's `os.Root`:
  no path and no link leads it out of them
- keeps the list of the course files it wrote into a project, with their
  SHA-256, outside the project (`~/.local/share/kingo-pod/written/<ID>.toml`).
  It deletes a course file only if it is as kingo-pod wrote it, and moves one
  that changed into `kingo-saved/` before it replaces it: no agent can make
  kingo-pod delete or overwrite a student's file
- never reads one of its own files through a link. Where it writes a file
  or makes a folder and finds a link, it replaces the link and says so
  ("AGENTS.md was a link …"); what the link pointed to stays untouched
- commits through `os.Root` too. It ignores `.git/commondir`, and it does not
  commit when `.git` is a file or a link (a worktree or a submodule of git)
- keeps its own `.gitignore` lines, and those of the project's course
  (with `/course-material/`), in each commit, even when the agent took them
  out of `.gitignore`: a course's material may be behind a password

Until 2.0.0-rc.2 (30 Nov 2026) an agent could make `AGENTS.md` a link to
`~/.config/kingo-pod/keys.toml`. kingo-pod's next start then copied the keys into
`ai-briefing/team/`, where the agent reads. Probe S1 has the agent put such
links, then starts kingo-pod again.

The sandbox profile for each project lives in kingo-pod's own state
(`~/.local/state/kingo-pod/sandbox/<project ID>/`), where the agent cannot change
it, and kingo-pod writes it again at every start. kingo-pod gives nono its path, so
it needs no place in nono's own folder (`~/.config/nono/profiles/`), which
stays for profiles you write yourself.

## The open laptop: kpcy, kpcyl, kpoy

With y the agent asks nothing before a command (Claude Code's
`--dangerously-skip-permissions`, OpenCode's `--auto`), and kingo-pod opens this
laptop to it (Frank, 2 Dec 2026). Without y it asks first, and the laptop
stays closed as above. Why: a web app has a frontend and a backend on two
ports, and the agent tests it as a developer would, with curl and its own
Playwright scripts, past the one dev port.

What y opens:

- every port on this laptop, to connect and to listen. Mac: nono's
  `open_port` 0, which is `localhost:*`, and listening on any port.
  Linux: every port (`open_port_range` 1 to 65535); Landlock knows ports,
  not addresses, so these ports are open to the internet too, past nono's
  proxy, which holds the keys. WSL: the network is open anyway.
- in look and clickthrough (`KINGO_OPEN_LAPTOP=1`, setup.js), the rule of
  the dev server for every port (Frank, 2 Dec 2026: "1. B"): the
  agent's script (page.goto) and the pages of this laptop reach every port
  here, by http and WebSocket, without `--dev`; a page of the internet gets
  https only, as without y, so it cannot trigger n8n's webhooks or Langflow,
  which answer a page of any origin (O8). Still open: a WebSocket of a page
  of the internet (the lock cannot see WebSockets). Closed: a login that
  comes back to this laptop from the internet (OAuth); the script may go
  there itself. Still kingo-pod's playwright-core and kingo-pod's browser.
- the hint at the agent's start and the briefing: start every server on
  127.0.0.1, not on all network cards (0.0.0.0), where the whole Wi-Fi
  reaches it. The sandbox cannot limit listening to an address (Seatbelt
  filters it by neither port nor address, Landlock knows ports only), not
  with y and not at the dev port without it. Probe D (a throwaway probe in
  the CI, 2 Dec 2026, CI run 46822211756) tried six Seatbelt rules on kpcy's profile:
  each let 0.0.0.0 listen as well, or stopped 127.0.0.1 too. So kingo-pod checks each command
  first, in every mode: Claude Code's hook (PreToolUse, in kingo-pod's
  settings) and an OpenCode plugin (`config/opencode/plugins/
  kingo-listen.js` in the agent's folder) run `kingo-pod listen-check`, which
  refuses `python3 -m http.server` without `--bind`, vite's bare `--host`,
  an address flag or `HOST` set to 0.0.0.0 or `::`, and `0.0.0.0:<port>`,
  and tells the model the command to use instead (Frank, 2 Dec 2026: "B").
  It sees the command line only, not a script or a config file (`npm run
  dev` with `host` in vite.config). The CI has each of kpc, kpcy, kpo and kpoy
  try `python3 -m http.server`.
- a note at the agent's start says so, and kingo-pod says so at each start
  with y.

What stays: the files, the keys (the model's only as nono's stand-in),
the apps' secrets, the Unix sockets (Podman, Docker; O6, O7): the rule for
the open laptop is for tcp only (`localhost:*`). What it costs: the
agent, and every page it opens, reaches every service on this laptop:
another project's dev server, Langflow (which asks no login), programs such
as Ollama or Jupyter. The CI shows both ways with both agents (O1 to O4,
Ubuntu and macOS): another service, a server of the agent's own, the
service in clickthrough's browser, `KINGO_OPEN_LAPTOP`.

## look and clickthrough: a browser in the sandbox

`look page.html` makes pictures of a page; `clickthrough script.cjs` runs a
script that clicks through one (kingo 1.4, now for both agents). Both run
inside the sandbox, with kingo-pod's Chrome without a window, Node.js and
playwright-core, and with two locks from kingo 1.4 (`internal/tools/assets/
setup.js`, reviewed on 15 Nov 2026): Chrome sends https through nono's proxy
and http to a proxy that is not there, and every context aborts http and
WebSockets before they leave. So no page, from the internet or a file,
reaches a service on this laptop. Open: https pages, files, data:, blob:,
and with `clickthrough --dev <port>` the student's dev server on that one
port.

What the profile adds for them:

- on a Mac, one rule for Chrome: it may register Mach services named
  `org.chromium.Chromium.MachPortRendezvousServer.<process number>`, for
  its helper programs; nono allows none otherwise, and Chrome stops at its
  start. It gives no file and no network. What it leaves open: a program in
  the sandbox could take such a name before a Chromium outside the sandbox
  with that process number asks for it, and that Chromium would then not
  start. Should a Mac refuse it all the same, Chrome runs as one program,
  and look or clickthrough says so. The CI forbids that
  (`KINGO_BROWSER_MODE=multi`), so its probes show that the rule works.
- the dev server's port (above): on a Mac a rule for exactly that
  connection; under Linux and WSL nono's `open_port`.

The pictures land in the project's `look/`, which kingo-pod's `.gitignore`
block keeps out of git.

## A project's browser: Playwright's MCP server

`kp projects browser on` (or `kp projects`, the project, "Give its agents a
browser") gives a project's agents a browser they drive themselves, step by
step: Playwright's MCP server, with tools such as `browser_navigate`,
`browser_click` and `browser_snapshot` (Frank, 6 Dec 2026: per project, as
its tools take room in every request to the model). It is the server inside
kingo-pod's own playwright-core, started by kingo-pod's Node.js with
`setup.js` first (`browser-mcp`, next to look and clickthrough, all three
through one launcher), so both locks above hold for it, and the dev server
opens as with `clickthrough --dev`, after the same checks of its port. The agent starts it itself, as an MCP server of its own (stdio): it
runs inside the same sandbox, under Linux and WSL under the same lock of
Unix sockets. Not outside the sandbox: its tool `browser_run_code_unsafe`
runs any code the agent writes in the server ("RCE-equivalent", says its
README), and a server outside would run it there.

What differs from clickthrough (the reasons in one place:
`internal/tools/assets/browser-mcp.sh`):

- Files. Its tools go without asking, so it reaches no file of the
  project: its workspace is `look/browser/`, where its pictures and PDFs
  go and from where it reads, and it opens no `file://` address. A file of
  the project is for look, clickthrough or the dev server.
- Playwright's server makes every browser it starts reachable for other
  programs (`browser.bind()`), on a Unix socket; the sandbox refuses it (the
  reason the server failed in kingo 1.4, 14 Nov 2026), and no switch turns it
  off. `setup.js` answers that call itself, and nothing listens. M1 shows
  that the server cannot open the socket in the sandbox without that answer.
- Tools that a page registers (WebMCP) are off: a page would add tools that
  the agent sees.
- Its own lists of allowed and blocked pages are no lock (its README: they
  do "not serve as a security boundary"); the locks of `setup.js` are.
- Its tools go without asking; `browser_run_code_unsafe` asks, as a command
  does. With y nothing asks.
- Each session gets a profile of its own in the agent's temporary folder,
  which the server's own process deletes when it ends.

## /tmp: what stays shared

`/tmp` is the one place every program on the laptop shares, and nono treats
it differently on the two systems:

- **macOS:** every program in nono may read and write `/tmp` (nono's
  groups `system_read_macos` and `system_write_macos`). kingo-pod denies
  `/tmp/claude-*`, where Claude Code keeps the temp files of sessions
  outside kingo-pod: the full output of commands it ran in the background,
  images, notes. Any other file in `/tmp` stays readable to the agent
  (probe P10 shows it in the log).
- **Linux and WSL:** nono opens `/tmp` for writing only
  (`system_write_linux`). The agent can put a file there but cannot read
  any (P10), not even its own (P11). kingo-pod cannot add a deny there: a deny inside
  a grant stops nono from starting under Linux ("Landlock is strictly
  allow-list", `nono profile guide`).

kingo-pod's own agents keep their temp files in their own folders, not in
`/tmp`. But an agent may still write to `/tmp` on purpose, and so may any
other program. So:

- **Never put a confidential file in `/tmp`.** On a Mac, an agent started
  with `kpc` or `kpo` can read it, and what the agent reads goes to its model.
- **Teachers:** if you work with confidential data in another tool or
  session on the same Mac, for example with a model on your own servers,
  that work may leave files in `/tmp`. A kingo-pod agent on a model outside your
  campus could read them. On 30 Nov 2026 an agent that was looking for a
  file listed `/tmp` on its own.

Why kingo-pod does not close `/tmp` on a Mac entirely: programs that write a
file to `/tmp` and read it back would fail, and the agent would run into
errors it cannot explain to the student.

## Shared on purpose, without conversations

- `~/.local/state/claude/locks` and `~/.cache/claude`: Claude Code's locks
  and the staging folder of its updater (updates are off).
- The login of `kpcl`: one file for all projects
  (`agents/claude-login/shared/.credentials.json`). It holds only nono's
  stand-in; the real tokens stay with nono. nono keeps them as plain text in
  `~/.local/state/nono/oauth-capture/providers.json`, outside the sandbox,
  for 90 days, and has no command to forget them: `kp login logout`
  deletes the login's tokens there and the stand-ins.
- On a Mac, Claude Code's cache folder (`~/Library/Caches/claude-cli-nodejs`)
  holds one folder per project with the logs of its MCP servers. The agent
  may write only its own project's.
