# What the sandbox keeps apart

`kc` and `ko` start the coding agent (Claude Code or OpenCode) inside
[nono](https://github.com/nolabs-ai/nono). This page says what the agent can
reach there, what it cannot, and what stays shared. Every line under
"cannot" is a probe in the CI's sandbox test (`test/sandbox`, P1 to P12), on
Ubuntu and on macOS, with the real nono, Claude Code and OpenCode.

## What the agent can reach

- its project folder, to read and write; the conversations live there too,
  in `ai-sessions/` (Claude Code's folder links there)
- its own folders for this project, named after the project's ID:
  - `~/.local/share/kingo/agents/<agent>/<project ID>/`: its settings,
    login and data (OpenCode's logs)
  - `~/.cache/kingo/agents/<agent>/<project ID>/`: its temp files (`TMPDIR`
    points there) and caches. You may delete them between sessions, not
    while the agent runs: under Linux the sandbox would then refuse the
    folder kingo makes again.
  - on a Mac, Claude Code's own cache for this project
    (`~/Library/Caches/claude-cli-nodejs/<project>`, the logs of its MCP
    servers; see below)
- the fixed copies of the programs kingo brings (read only)
- the model, through nono's proxy, which adds the key on the way out

## What the agent cannot reach

| What | Probe |
|---|---|
| other files in your home folder | P1 |
| writing anywhere outside its project and its own folders | P2 |
| your OpenRouter key: not in its environment, not through `kingo keys get`, not in `keys.toml` | P3, P4, P7 |
| Unix sockets (Docker, Podman, systemd) under Linux and WSL | P6 |
| another project's conversations (in that project) and config (in kingo's folder) | P8 |
| another project's temp files | P12 |
| the temp files of Claude Code outside kingo (`/tmp/claude-<uid>`) | P9 |

Each project has its own folders, so an agent in one project cannot read
what an agent did in another, even with the same key. Before 30 Nov 2026 all
projects shared one folder per agent; kingo 1.4 still does. The folders are
named after the project's ID, which kingo writes into the first line of the
project's `AGENTS.md`: a project folder that moved keeps them.

The sandbox profile for each project lives in kingo's own state
(`~/.local/state/kingo/sandbox/<project ID>/`), where the agent cannot change
it, and kingo writes it again at every start. kingo gives nono its path, so
it needs no place in nono's own folder (`~/.config/nono/profiles/`), which
stays for profiles you write yourself.

## /tmp: what stays shared

`/tmp` is the one place every program on the laptop shares, and nono treats
it differently on the two systems:

- **macOS:** every program in nono may read and write `/tmp` (nono's
  groups `system_read_macos` and `system_write_macos`). kingo denies
  `/tmp/claude-*`, where Claude Code keeps the temp files of sessions
  outside kingo: the full output of commands it ran in the background,
  images, notes. Any other file in `/tmp` stays readable to the agent
  (probe P10 shows it in the log).
- **Linux and WSL:** nono opens `/tmp` for writing only
  (`system_write_linux`). The agent can put a file there but cannot read
  any (P10), not even its own (P11). kingo cannot add a deny there: a deny inside
  a grant stops nono from starting under Linux ("Landlock is strictly
  allow-list", `nono profile guide`).

kingo's own agents keep their temp files in their own folders, not in
`/tmp`. But an agent may still write to `/tmp` on purpose, and so may any
other program. So:

- **Never put a confidential file in `/tmp`.** On a Mac, an agent started
  with `kc` or `ko` can read it, and what the agent reads goes to its model.
- **Teachers:** if you work with confidential data in another tool or
  session on the same Mac, for example with a model on your own servers,
  that work may leave files in `/tmp`. A kingo agent on a model outside your
  campus could read them. On 30 Nov 2026 an agent that was looking for a
  file listed `/tmp` on its own.

Why kingo does not close `/tmp` on a Mac entirely: programs that write a
file to `/tmp` and read it back would fail, and the agent would run into
errors it cannot explain to the student.

## Shared on purpose, without conversations

- `~/.local/state/claude/locks` and `~/.cache/claude`: Claude Code's locks
  and the staging folder of its updater (updates are off).
- The login of `kcl`: one file for all projects
  (`agents/claude-login/shared/.credentials.json`). It holds only nono's
  stand-in; the real tokens stay with nono.
- On a Mac, Claude Code's cache folder (`~/Library/Caches/claude-cli-nodejs`)
  holds one folder per project with the logs of its MCP servers. The agent
  may write only its own project's.
