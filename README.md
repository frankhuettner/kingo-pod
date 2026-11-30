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
| `~/.local/share/kingo/` | fixed copies of nono, Claude Code, OpenCode; `projects.toml`, the list of projects; `agents/<agent>/<project ID>/`: the agents' settings, login and data |
| `~/.local/state/kingo/` | `kingo.log`, `last-project`; `sandbox/<project ID>/`: the sandbox profiles |
| `~/.cache/kingo/` | downloads; `agents/<agent>/<project ID>/`: the agents' temp files and caches (delete them between sessions only) |

XDG variables (`XDG_CONFIG_HOME` …) count when they hold an absolute path.

## Projects

`kc` and `ko` work in a project: a folder of your work that kingo knows.
`kingo projects new ~/projects/practice` makes one (kingo makes the folder
if it is not there); `kc` in another folder asks once whether to make it one.
`kingo projects` lists them, and opens, removes or changes one.

kingo puts this into the folder:

| What | Who writes it | In git |
|---|---|---|
| `AGENTS.md` | kingo, at each start (its first line holds the project's ID) | no |
| `ai-briefing/from-kingo/`, `ai-skills/from-kingo/` | kingo; the skill `/write-notes-for-next-session` | no |
| `ai-briefing/team/`, `ai-skills/team/` | you and your team: what the agent should know, your skills | yes |
| `ai-memory/` | the agent: what it keeps, and `notes-for-next-session.md` | no |
| `ai-sessions/` | the agents: the conversations of Claude Code and OpenCode | no |
| `.claude/skills/` | kingo: links to the skills in `ai-skills/`, for Claude Code | no |
| `.gitignore` | kingo, between `# kingo: start` and `# kingo: end`; the rest is yours | yes |

kingo starts git in the folder (with go-git: you need no git of your own)
and commits your files before and after each session ("kingo: before
session", "kingo: after session"; off with `commits = false` in
`settings.toml`). A file over 50 MB stays out, and so does a commit of over
500 MB together. A folder that has git already keeps it; inside another
repository kingo does not commit.

Each project has its key for the model; with one key there is nothing to
choose, with more `kingo projects` or `--key` picks it.

## The sandbox

What an agent started with `kc` or `ko` can and cannot reach, and what stays
shared (`/tmp` on a Mac): [docs/sandbox.md](docs/sandbox.md).
