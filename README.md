# kingo 2.0 (in the making)

This branch, `feature/kingo-2.0`, holds kingo 2.0: one program in Go that
brings a coding agent, and a course, onto a student's laptop. It shares no
files with kingo 1.x. Students of the running course stay on 1.4 (`main`)
and 1.5 (`release-1.5`); nothing here reaches them.

The design is decided in the instructor's notes ("Kingo 2.0 — Skizze").
The build goes step by step:

1. decide (done)
2. a project without a course (done): installer, shortcuts `kc`/`ko`,
   Claude Code and OpenCode in the nono sandbox, keys, `kingo projects`,
   `kingo status`, `kingo doctor`, `kingo update`, right-click on the Mac
3. a course without apps (done): `kingo course new`, `preview`, `build`,
   the signed course file, `kingo install`, new versions at `kc`
4. a course with apps (done): n8n, Langflow and PostgreSQL in Podman,
   backups, `kingo undo`, Pack into one file, the course's commands
5. **releases** (now): pre-releases only for those who test them, the list
   of courses on huettner.io, Podman under Ubuntu (WSL)

## Install

Paste this line into a terminal (on Windows: in Ubuntu, WSL):

```sh
curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh
```

On Windows, Ubuntu comes first, once, in PowerShell (it asks to restart
Windows the first time):

```powershell
wsl --install -d Ubuntu-24.04
```

Then open Ubuntu and paste the line above there. For a course with apps,
kingo asks to install Podman in Ubuntu (sudo apt-get), as it does the
packages Chrome needs; Ubuntu 24.04 has Podman 4.9.3, which kingo needs.
On a Mac, Podman comes once from its installer at podman.io, with the
admin password; kingo makes and starts its machine itself.

`install.sh` puts kingo into `~/.local/bin`, checks it against the SHA-256
it names, and starts `kingo setup`. No admin password, and nothing outside
your home folder. curl marks no download for Gatekeeper, and Go signs the
Mac program itself, so macOS shows no warning.

`kingo setup` asks:

- the folder of your first project (`~/projects/practice`)
- on a Mac, the right-click entries for a folder in the Finder, under
  Quick Actions: "kingo: Claude Code" (`kc`), "…, no questions" (`kcy`),
  "…, with login" (`kcl`), "…, with login, no questions" (`kcyl`),
  "kingo: OpenCode" (`ko`), "…, no questions" (`koy`); ticked at first:
  `kc`, `kcyl`, `koy`
- Tab completion, the commits around each session, the sandbox's list
  after a session
- your course key, if you have none yet

Then it gets nono, Claude Code and OpenCode, and Chrome without a window,
Node.js and playwright-core for look and clickthrough (about 180 MB; under
Linux it asks to install the libraries and fonts Chrome needs, with sudo
apt-get), makes the project, and writes
its lines into the file a new terminal reads (`~/.zshrc`; for bash
`~/.bashrc`, on a Mac `~/.bash_profile`): `~/.local/bin` on the PATH, the
shortcuts `kc kcy kcl kcyl ko koy`, and Tab completion. It keeps a copy of
the file first, changes nothing outside its two marked lines, and asks
before it takes a name that means something in your terminal already.
`kingo setup` asks it all again later.

With a course, its name goes at the end of the line, or its address
(`… | sh -s -- abp-fmba-2027`); later, `kingo install abp-fmba-2027`. A
name comes from the list of courses on huettner.io
(`https://huettner.io/kingo/courses.toml`), which names each course's
title, the address of its file and its teacher's key: kingo takes a listed
course only with that key, also from its address. `kingo install` alone
shows the list. Before the yes, kingo shows where the course comes from,
its apps, the keys it needs and its commands. A teacher gets the lines for
the list from `kingo course build`. A course that is not in the list goes
by its address (see "Your course on GitHub").

`kingo uninstall` takes out kingo, its lines, its right-click entries and
the agents it got, and stops the courses' apps. Your projects always stay;
your keys and kingo's data go only after a yes (`--keys-and-data`), and
the apps' data (workflows, flows, the course's database) only when you
type the course's name, also when `kingo projects` removes a course with
its project. Without a terminal it stays, in Podman's volumes
`kingo-<course>-…`.

## Your course on GitHub

A teacher can keep the course file at any https address, for example on
GitHub. The list on huettner.io names only the courses of its keeper; a
course elsewhere goes by its address, without a short name.

1. Build the course: `kingo course build`. It writes `<course>.kingo`
   into the course folder.
2. In a repository of yours on GitHub, under Releases: "Draft a new
   release", with a new tag (such as `v1.0.0`), and attach
   `<course>.kingo`. Leave "This is a pre-release" unticked: the address
   below leads to the latest release, and GitHub never counts a
   pre-release as the latest.
3. Give your students the line with the address of that file in the
   latest release (GitHub Docs, "Linking to releases"):

   ```sh
   curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh -s -- https://github.com/<you>/<repo>/releases/latest/download/<course>.kingo
   ```

   With kingo there already: `kingo install https://github.com/<you>/<repo>/releases/latest/download/<course>.kingo`.

For a new version, build again and attach the file to a new release,
under the same name. The address stays and leads to the new release, so
the students' kingo finds the new version, at the next `kc` or with
`kingo update`.

- **The file's address, not a page's.** For the page of a release
  (`…/releases/tag/v1.0.0`) or of a file (`…/blob/…`), kingo says "it is
  no kingo course file".
- **The key.** At the first install of a course outside the list, kingo
  takes the key the file is signed with and shows its fingerprint; after
  that, it takes new versions only with that key. Tell your students the
  fingerprint `kingo course build` shows, so that they can compare. Keep
  your signing key (`~/.config/kingo/course-keys/<course>.key`) in a safe
  place and never upload it: without it, no new version reaches your
  students.
- **The name.** Choose one that the list on huettner.io does not have:
  kingo takes a listed name only with the key the list names, also from
  another address. `kingo course build` warns when the list has it with
  another key.
- **A public repository.** Anyone can download its files. For material
  that is not for everyone, lock the course: `kingo course build
  --password`. Your students type the password once, when they install;
  the course's name, version and key stay readable.

## look and clickthrough

In a session, the agent sees and tries the pages it writes:
`look page.html` makes pictures of the whole page in `look/` (`--width
600` for a phone, `--pdf` as it prints), and `clickthrough script.cjs`
runs a Node.js script with playwright-core that fills in a form or presses
a button. Both run inside the sandbox, and no page reaches a service on
this laptop over http or a WebSocket; `clickthrough --dev <port>` opens the
student's dev server (`KINGO_DEV_PORT`, 5173). Each project's
`ai-briefing/from-kingo/look-at-pages.md` tells the agent. The details, and
what the sandbox allows for it: `docs/sandbox.md`.

## Apps

A course can bring apps: n8n and Langflow, with PostgreSQL. kingo runs
them in Podman, each course in its own network and with its own data, and
without Podman's socket. In `kingo-course.toml`:

```toml
port-offset = 2028   # the apps' ports: standard + offset (Langflow 9888)

[apps]
on = ["n8n", "langflow"]
from = "2.0.0"       # the app versions as kingo 2.0.0 runs them
```

- `kc` and `ko` start the apps of the project's course, beside their
  checks of key and course, and the agent starts once they run; it starts
  also when they do not (without Podman, with another course's apps that
  stay, an app that fails), with a line that says why and what to do. The
  apps run on after the session.
- `kingo install`, `kingo setup --course` and a course that comes with
  `kingo update` get the apps' images at once, all at the same time
  (a few GB the first time); without Podman they say how to get it and go
  on. `kingo up` and `kc` get what is still missing the same way.
- `kingo up` starts them by hand, for the course of the project you are
  in; `kingo down` stops them, and their data stays; `kingo logs [<app>]`
  shows what they wrote last.
- `kingo apps` lists them with their addresses and states; in a terminal,
  pick one to open it in the browser or restart it, and for n8n to see
  your login or give it a new password (your workflows stay).
- Only one course's apps run at a time.
- `files-for-apps/` in the project is `/files-for-apps` in n8n and
  Langflow; what they write there belongs to you.
- kingo makes a password for each app on this laptop. The agent's own role
  in PostgreSQL reads the course's data in `classroom` and builds only in
  the schema `project`.
- kingo sets the apps up: your account in n8n, and the project's keys,
  named by their kind (`openrouter`): in n8n as credentials, each only for
  its provider's address, and in Langflow as global variables. n8n also
  gets `classroom`, the course's database. A key goes to the apps the
  course names in `for`; a kind the course does not name goes to all.
- n8n and Langflow keep the keys that lock their data in their own data,
  so nothing is lost if kingo's file with the passwords goes.
- On a Mac the apps run in Podman's machine. kingo makes it when there is
  none (`podman-machine-default`, with the memory the course's apps want:
  4 GB for n8n and Langflow, as kingo 1.x measured; macOS keeps 3 GB),
  starts it when it stopped, and restarts it when it runs but does not
  answer, as after the Mac slept. `kingo apps` → "Give the apps more
  memory" gives it more; the machine and everything in it stop for a
  moment.
- What Podman leaves behind, kingo clears: a dead container that an
  unclean shutdown left in Podman's storage under an app's name (seen
  under WSL), and on a Mac a port that Podman's machine still holds for a
  container that is gone. It touches nothing that Podman still knows or
  that a running container uses.
- `course-data/` in the course holds its tables for `classroom`: `.sql`
  files kingo runs, by name, then `.csv` files it loads into the table of
  their name (`mails.csv` into `mails`, `mail.inbox.csv` into
  `mail.inbox`; the first line names the columns, in any case: `Name` is
  the column `name`). The `.sql` files hold SQL only: a line that starts
  with `\` would be a command of psql, and `kingo course build` refuses
  it. kingo loads them when the apps start the first time; if a file
  fails, the apps start all the same, without `classroom`, and the next
  start tries again. A version with other course data waits for `kingo
  update`, which asks before it loads it (and saves the old first).
- `app-templates/n8n/` and `app-templates/langflow/` in the course hold
  workflows and flows, as `.json` files the way the apps' APIs give them
  (`kingo projects pack` writes them so). kingo puts them into the apps at
  their next start, with their IDs and the credentials found by name. A new
  version of the course replaces a copy the student did not change; next to
  one the student changed it puts the new one, as "… (course v2.0.0)"; one
  the student deleted stays gone. "the beginning" brings them back.

## Backups

kingo saves a course's project before each `kc` and `ko`, and before the
apps start in new versions (a course's new `from`), which change their
databases:

- the databases `classroom`, `n8n` and `langflow`, as `pg_dump` writes
  them, without n8n's executions and Langflow's logs;
- n8n's workflows and Langflow's flows, each as a JSON file;
- the project's files as git would hold them, read without `.git/`, which
  the agent can change.

The agent starts as soon as each dump has begun (`pg_dump` holds that
moment), and the rest goes on behind; a backup is made in a hidden folder
and renamed at the end, so Ctrl-C leaves no half one. A backup that holds
the same as the newest is not kept (what n8n and Langflow write by
themselves does not count), and what did not change is a hard link to the
newest. kingo keeps the newest 10 and the newest of each day for 14 days,
and the ones you saved yourself until you delete them. `kingo status` shows
the last one.

## Undo

`kingo undo` shows the moments kingo saved, the newest first, with why:
before a session, before an update, before an undo, saved by you. Pick one,
then what should go back: everything, your files only, n8n only, Langflow
only, or one workflow, flow or file (the files only where they differ from
now). Before it brings anything back, kingo saves how it is now, so an
undo can be undone too; if it cannot save it, it changes nothing.

- Your files come from the copy in the backup, as git held them: changed
  files go back, files you made or changed since that the copy lacks go
  (the moment before the undo holds them), and what git does not hold
  (`.env`, big files) stays, as does a file older than the moment that git
  did not hold then.
- A database goes back whole: kingo fills a new one from the backup and
  puts it in place of the old in one step, only when that worked; Ctrl-C
  waits until it is there and the app runs again. n8n and Langflow keep
  the keys that lock their credentials in their own data, so the
  credentials of the moment still open; kingo then sets the app up as at
  each start.
- One workflow or flow goes back with its ID, in place of the one there is
  or anew; a workflow that runs now stops first.
- A moment from newer versions of the apps (after an update) can bring
  back only your files.
- "the beginning" starts n8n, Langflow or the course data anew, as at the
  course's start, after you type the part's name; your files stay. The
  course chooses the parts in `[reset] parts`; "everything" is always
  there and names what it takes, also a part `[reset]` leaves out.
- "+ Save this moment" saves how it is now; `kingo undo --executions` takes
  n8n's executions too (the newest 3 such moments keep them).

## Pack into one file

`kingo projects` → a project → "Pack into one file" (or `kingo projects
pack [<folder>]`) writes the project into one zip in your Downloads: its
files as git holds them, n8n's workflows and Langflow's flows as their APIs
give them (`apps/n8n/<id>.json`, `apps/langflow/<id>.json`), and
`kingo-pack.toml`, which says what it is. To hand in, to share with your
team, to take to a new laptop. What the course and kingo bring
(`course-material/`, `AGENTS.md`, `from-kingo/`, the AI's memory and
sessions) is not in it. kingo packs nothing if a key it knows is in it: one
of your keys, or a key or password of the apps.

"Load a packed file" (or `kingo projects load <file> [<folder>]`) puts it
into a project of the same course: kingo saves how it is first (before a
load; `kingo undo` brings it back), then the files come in (a file of yours
that differs goes to `kingo-saved/<date-time>/`; files the packed file
lacks stay), and the workflows and flows with their IDs, in place of the
ones there or anew. A workflow's credentials are found by their name, so
`openrouter` is your own on every laptop.

## The course's commands

A course can bring commands for the students' terminal. `[commands]` in
`kingo-course.toml` names each, with its file in `commands/` and one line
for `kingo help all`:

```toml
[commands]
mail = { run = "commands/mail.sh", about = "check the course mailbox" }
```

`kingo mail` then runs `commands/mail.sh` with `sh`, in the folder the
student is in, with the student's arguments; its exit code is kingo's. It
runs the command of the course of the project the student is in, else of
the project used last, as `kc` does; `kingo abp-fmba-2027 mail` names the
course. Tab completes the commands, and `kingo help mail` says where one
comes from.

- A command runs with the student's rights, outside the sandbox. Its files
  stay where kingo keeps the course, which the sandbox does not open, so the
  agent cannot change what runs; they never go into the project. The
  project is open to the agent, though: a command should run nothing it
  finds there (no `python -m`, no `source` of a file in the project).
- It gets the student's environment and `KINGO_COURSE`,
  `KINGO_COURSE_VERSION` and `KINGO_PROJECT` (the project's folder); with
  apps, for each `KINGO_<APP>_URL` (`http://127.0.0.1:<port>`, for
  PostgreSQL `postgresql://127.0.0.1:<port>/classroom`) and
  `KINGO_<APP>_CONTAINER`, and `KINGO_PODMAN`, the Podman kingo uses.
- Names: a to z, 0 to 9 and `-`, at most 20 characters, at most 20
  commands; none is called like a command of kingo, and no course either.
  `kingo course build` checks that each file is in `commands/`, which may
  hold more files the commands use.
- `kingo install` shows the commands before the student says yes. A new
  version with a new command, or with another file in `commands/`, waits
  for `kingo update`, which shows what is new or changed.

## Status, doctor, update

`kingo status` answers a student's questions, in their words: is
everything ready (and if not, what to do, worst first, each with its
command), what `kc` opens and why, the folder, the model and the key with
what it may still spend (as OpenRouter said at the last check), the laptop
with bars for memory and storage, the apps of the course and how they are
(and the room their images take), the other projects, and whether a newer
kingo is out. `kingo status --all` adds the technology for the teacher:
versions, places, settings, the projects with their IDs, the key names
(never the keys), the apps' images and Podman's version, the last error
from the log.

`kingo doctor` checks more, and slower: GitHub and the laptop's clock
(certificates fail when it is off by more than 5 minutes), the terminal's
lines, the sandbox (`nono setup --check-only`), Claude Code and OpenCode,
the key at OpenRouter now, free room, disk encryption, the projects'
folders, the right-click entries, and for courses with apps: Podman (4.9.3
or newer, as Ubuntu 24.04 has it), under Linux the IDs that rootless
Podman gives its containers (`/etc/subuid`, `/etc/subgid`), on a Mac
Podman's machine and its memory, and room for images not downloaded yet. It says what to
do, and ends with 1 when something does not work.

`kingo update` reads the version and the SHA-256 of the programs from the
`install.sh` of the line above, so it always agrees with a fresh install.
A newer kingo is downloaded next to the old one, checked, and renamed into
its place in one step; a download that does not match changes nothing.
Then the new kingo gets its own fixed copies of the agents, removes the
old ones, and writes its lines and right-click entries again, with the
names chosen before. kingo never goes back to an older version, and a
build of its own (`dev`) stays as it is.

`install.sh` names two kingos: the newest release, and the next one
before its release (`next`), for those who test it. A release of kingo
gets releases only; a pre-release (`2.0.1-rc.1`) gets the next pre-release
and each release. `kingo update --next` and `… | sh -s -- --next` take the
next one once, and from then on that kingo is a pre-release. `KINGO_UPDATE_FROM` and
`KINGO_INSTALL_FROM` (only `file:///…` or `http://127.0.0.1:…`) point
tests at their own build.

## Build and test

```sh
go test ./...
go run ./cmd/kingo help all
scripts/build.sh          # dist/kingo-{darwin,linux}-{arm64,amd64} and SHA256SUMS
```

`KINGO_DRY_RUN=1`: `kc` and `ko` print the sandbox and the command line
instead of starting the agent, kingo downloads nothing and checks no key,
and a right-click entry writes its file but opens no Terminal.

The CI also runs the line itself, with its own build, in a fresh home
folder on Ubuntu and macOS (`test/install/run.sh`), then `kingo status`,
`kingo doctor` with the real nono, and `kingo update` to a newer build.

A release (only on the instructor's word): `scripts/release.sh` builds the
programs and writes their SHA-256 into `install.sh` (a release into the
first block, emptying `next`; a pre-release into `next` once there is a
release, before that into the first); then commit, tag
`v<version>`, push. The workflow "kingo 2.0 release" builds again from the
tag, checks that the programs match `install.sh`, and publishes them.
Push the branch after that: `kingo update` reads `install.sh` from it, so
students get the release only then.

## Where kingo keeps its files

| Place | What |
|---|---|
| `~/.local/bin/kingo` | the program |
| `~/.config/kingo/` | `settings.toml`, `keys.toml` (readable by you only); `courses.toml`, `course-keys/`; `apps/<course>.toml`: the passwords and keys of a course's apps, made on this laptop |
| `~/.local/share/kingo/` | `programs/`: fixed copies of nono, Claude Code, OpenCode, the browser, Node.js, playwright-core, and `tools/`, look and clickthrough as kingo wrote them; `projects.toml`, the list of projects; `agents/<agent>/<project ID>/`: the agents' settings, login and data; `backups/<course>/`: the backups, which the sandbox does not reach |
| `~/.local/state/kingo/` | `kingo.log`, `last-project`; `sandbox/<project ID>/`: the sandbox profiles; `apps/lock`: one kingo at a time starts or stops apps |
| `~/.cache/kingo/` | downloads; `agents/<agent>/<project ID>/`: the agents' temp files and caches (delete them between sessions only); `right-click/`: the file Terminal opens for a right-click entry, which removes itself |

Outside these, with their reason: kingo's lines in `~/.zshrc`, `~/.bashrc`
or `~/.bash_profile` (where a new terminal looks), and on a Mac the
right-click entries in `~/Library/Services/kingo - ….workflow` (where the
Finder looks).

XDG variables (`XDG_CONFIG_HOME` …) count when they hold an absolute path.

kingo 1.x uses two of these folders too: `~/.config/kingo` for its keys,
`~/.local/share/kingo` for its nono and browser. kingo 2 touches only its
own files there, also in `kingo uninstall`, and keeps its programs in
`programs/`, because kingo 1.x deletes every other nono next to its own.
The shortcuts of kingo 1.x (`kc kcl ky kyl kingo`) count as taken: kingo 2
asks before it takes one of their names.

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
shared (`/tmp` on a Mac): [docs/sandbox.md](docs/sandbox.md). With y (`kcy`,
`kcyl`, `koy`) the agent asks nothing, and this laptop is open to it: every
port, to connect and to listen, and look and clickthrough without their
locks ("The open laptop" there).
