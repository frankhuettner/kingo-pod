# kingo 2.0 (in the making)

This branch, `feature/kingo-2.0`, holds kingo 2.0: one program in Go that
brings a coding agent, and a course, onto a student's laptop. It shares no
files with kingo 1.x. Students of the running course stay on 1.4 (`main`)
and 1.5 (`release-1.5`); nothing here reaches them.

The design is decided in the instructor's notes ("Kingo 2.0 — Skizze").
The build goes step by step:

1. decide (done)
2. **a project without a course** (now): installer, shortcuts `kc`/`ko`,
   Claude Code and OpenCode in the nono sandbox, keys, `kingo projects`,
   `kingo status`, right-click on the Mac
3. a course without apps
4. a course with apps (n8n, Langflow, PostgreSQL in Podman)
5. releases

## Build and test

```sh
go test ./...
go run ./cmd/kingo help all
scripts/build.sh          # dist/kingo-{darwin,linux}-{arm64,amd64} and SHA256SUMS
```

`KINGO_DRY_RUN=1` makes kingo print what it would do instead of doing it.

## Where kingo keeps its files

| Place | What |
|---|---|
| `~/.local/bin/kingo` | the program |
| `~/.config/kingo/` | `settings.toml`, `keys.toml` (readable by you only) |
| `~/.local/share/kingo/` | fixed copies of nono, Claude Code, OpenCode; `projects.toml`; `agents/<agent>/<project>/`: the agents' settings, login and data (for now also Claude Code's conversations) |
| `~/.local/state/kingo/` | `kingo.log`, the last project; `sandbox/<project>/`: the sandbox profiles |
| `~/.cache/kingo/` | downloads; `agents/<agent>/<project>/`: the agents' temp files and caches (delete them between sessions only) |

XDG variables (`XDG_CONFIG_HOME` …) count when they hold an absolute path.

## The sandbox

What an agent started with `kc` or `ko` can and cannot reach, and what stays
shared (`/tmp` on a Mac): [docs/sandbox.md](docs/sandbox.md).
