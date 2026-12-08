# kingo-pod 2.0 (in the making)

kingo-pod 2.0: one program in Go that brings a coding agent, and a course,
onto a student's laptop. It lives in
[skkgsb/kingo-pod](https://github.com/skkgsb/kingo-pod). kingo 1.x lives in
[frankhuettner/kingo-pod](https://github.com/frankhuettner/kingo-pod), where
this history begins: 2.0 was built there, on the branch `feature/kingo-2.0`,
until 8 Dec 2026.

**Students:** the guide for you is [docs/STUDENT-GUIDE.md](docs/STUDENT-GUIDE.md).

The design is decided in the instructor's notes ("Kingo 2.0 — Skizze").
The build goes step by step:

1. decide (done)
2. a project without a course (done): installer, shortcuts `kpc`/`kpo`,
   Claude Code and OpenCode in the nono sandbox, keys, `kp projects`,
   `kp status`, `kp doctor`, `kp update`, right-click on the Mac
3. a course without apps (done): `kp course new`, `preview`, `build`,
   the signed course package, `kp install`, new versions at `kpc`
4. a course with apps (done): n8n, Langflow and PostgreSQL in Podman,
   backups, `kp undo`, Pack into one file, the course's commands
5. **releases** (now): pre-releases only for those who test them, Podman
   under Ubuntu (WSL), courses at any address (no list of courses)

## Install

Paste this line into a terminal (on Windows: in Ubuntu, WSL):

```sh
curl -fsSL https://raw.githubusercontent.com/skkgsb/kingo-pod/main/install.sh | sh
```

On Windows, Ubuntu comes first, once, in PowerShell (it asks to restart
Windows the first time):

```powershell
wsl --install -d Ubuntu-24.04
```

Then open Ubuntu and paste the line above there. For a course with apps,
kingo-pod asks to install Podman in Ubuntu (sudo apt-get), as it does the
packages Chrome needs; Ubuntu 24.04 has Podman 4.9.3, which kingo-pod needs.
On a Mac, Podman comes once from its installer at podman.io, with the
admin password; kingo-pod makes and starts its machine itself.

`install.sh` puts kingo-pod into `~/.local/bin`, checks it against the SHA-256
it names, and starts `kp setup`. No admin password, and nothing outside
your home folder. curl marks no download for Gatekeeper, and Go signs the
Mac program itself, so macOS shows no warning.

`kp setup` asks:

- the folder of your first project (`~/projects/practice`)
- on a Mac, the right-click entries for a folder in the Finder, under
  Quick Actions: "kingo-pod: Claude Code" (`kpc`), "…, no questions" (`kpcy`),
  "…, with login" (`kpcl`), "…, with login, no questions" (`kpcyl`),
  "kingo-pod: OpenCode" (`kpo`), "…, no questions" (`kpoy`); ticked at first:
  `kpc`, `kpcyl`, `kpoy`
- Tab completion, the commits around each session, the sandbox's list
  after a session
- your course key, if you have none yet

Then it gets nono, Claude Code and OpenCode, and Chrome without a window,
Node.js and playwright-core for look and clickthrough (about 180 MB; under
Linux it asks to install the libraries and fonts Chrome needs, with sudo
apt-get), makes the project, and writes
its lines into the file a new terminal reads (`~/.zshrc`; for bash
`~/.bashrc`, on a Mac `~/.bash_profile`): `~/.local/bin` on the PATH, the
shortcuts `kpc kpcy kpcl kpcyl kpo kpoy`, and Tab completion. It keeps a copy of
the file first, changes nothing outside its two marked lines, and asks
before it takes a name that means something in your terminal already.
`kp setup` asks it all again later.

With a course, its address goes at the end of the line, as the teacher
gives it (`… | sh -s -- https://example.edu/abp-fmba-2027.kp`); later,
`kp install <address>`. Before the yes, kingo-pod shows where the course
comes from, its teacher's key, its apps, the keys it needs and its
commands. A teacher finds both lines in the page that `kp course new`
puts in the course folder, `HOW-TEACHERS-PUBLISH-THIS-COURSE.html` (see
"Your course on GitHub").

`kp uninstall` takes out kingo-pod, its lines, its right-click entries and
the agents it got, and stops the courses' apps. Your projects always stay;
your keys and kingo-pod's data go only after a yes (`--keys-and-data`), and
the apps' data (workflows, flows, the course's database) only when you
type the course's name, also when `kp projects` removes a course with
its project. Without a terminal it stays, in Podman's volumes
`kingo-pod-<course>-…`.

## Your course on GitHub

A teacher can keep the course package at any https address: on a website,
or on GitHub. There is no list of courses; each course goes by its
address.

1. Build the course: `kp course build`. It writes `<course>.kp`
   into the course folder.
2. In a repository of yours on GitHub, under Releases: "Draft a new
   release", with a new tag (such as `v1.0.0`), and attach
   `<course>.kp`. Leave "This is a pre-release" unticked: the address
   below leads to the latest release, and GitHub never counts a
   pre-release as the latest.
3. Give your students this line, with the address of that file in the
   latest release at the end (GitHub Docs, "Linking to releases"):

   ```sh
   curl -fsSL https://raw.githubusercontent.com/skkgsb/kingo-pod/main/install.sh | sh -s -- https://github.com/<you>/<repo>/releases/latest/download/<course>.kp
   ```

   With kingo-pod there already: `kp install https://github.com/<you>/<repo>/releases/latest/download/<course>.kp`.

For a new version, build again and attach the file to a new release,
under the same name. The address stays and leads to the new release, so
the students' kingo-pod finds the new version, at the next `kpc` or with
`kp update`.

- **The file's address, not a page's.** For the page of a release
  (`…/releases/tag/v1.0.0`) or of a file (`…/blob/…`), kingo-pod says "it is
  no kingo-pod course package".
- **The key.** At the first install of a course, kingo-pod remembers the
  key the file is signed with; after that, it takes new versions only
  with that key. `kp course build` shows the key's fingerprint, and
  your students' kingo-pod shows the same at the first install, so that
  they can compare. Keep your signing key (`~/.config/kingo-pod/course-keys/<course>.key`) in a safe
  place and never upload it: without it, no new version reaches your
  students. `kp course keys show <course>` shows it as one line of text
  for your password manager; on another computer, `kp course keys add`
  takes the line and puts the key in its place. `kp course keys` lists
  the signing keys on a computer.
- **The name.** A student's kingo-pod keeps one course per name, so give
  yours its program and year (`abp-fmba-2027`).
- **A public repository.** Anyone can download its files. For material
  that is not for everyone, lock the course: `kp course build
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
`ai-briefing/from-kingo-pod/look-at-pages.md` tells the agent. The details, and
what the sandbox allows for it: `docs/sandbox.md`.

A project can also give its agents a browser they drive themselves, step by
step (open a page, click, type, read it): `kp projects browser on` in the
project's folder, or `kp projects` → the project → "Give its agents a
browser". It is Playwright's MCP server, with the same browser and locks,
inside the sandbox. It opens https pages and the project's dev server, not
files, and keeps what it writes in `look/browser/`. Its tools take room in
every request to the model, so it is off until a project turns it on (`kp
projects browser off`).

## Apps

A course can bring apps, with PostgreSQL always beside them. kingo-pod runs
them in Podman, each course in its own network and with its own data, and
without Podman's socket. The apps:

| App | What for | On disk |
|---|---|---|
| `n8n` | workflows; its Code node runs in a container of its own, with Python, HiGHS, Pyomo and PuLP | 2.2 GB |
| `langflow` | flows; with ragas, statsmodels, NeMo Guardrails and the component Qdrant | 2.7 GB |
| `qdrant` | a database of vectors, with a key of its own | 0.2 GB |
| `cloudbeaver` | an SQL workbench in the browser, with the connection `classroom` | 0.7 GB |
| `metabase` | charts and dashboards on the course's data, with the connection `classroom`; no AI, and nothing goes out by itself | 1.1 GB |
| `jupyter` | notebooks in Python and Julia (JuMP, HiGHS, Ipopt); the agent works in them through jupyter-mcp | 4.6 GB |
| `jupyter`, variant `ml` | notebooks in Python with TensorFlow, Keras and the MNIST data, for a first neural network; no Julia, no Ipopt | 3.4 GB |
| `mail` | the mailbox of the mail assistant: a course's, or your own (`kp mailbox`) | 0.1 GB |

PostgreSQL takes 0.5 GB. A course should name only the apps it needs. In
`kingo-pod-course.toml`:

```toml
port-offset = 2028   # the apps' ports: standard + offset (Langflow 9888)

[apps]
on = ["n8n", "langflow"]
from = "2.0.0"       # the app versions as kingo-pod 2.0.0 runs them
```

Some apps come in variants: the same app, its port, password and place for
the agent, with other packages. A course chooses one in `[apps]`, for
example `variants = { jupyter = "ml" }` for Jupyter with TensorFlow.

- `kpc` and `kpo` start the apps of the project's course, beside their
  checks of key and course, and the agent starts once they run; it starts
  also when they do not (without Podman, with another course's apps that
  stay, an app that fails), with a line that says why and what to do. The
  apps run on after the session.
- `kp install`, `kp setup --course` and a course that comes with
  `kp update` get the apps' images at once, all at the same time
  (a few GB the first time); without Podman they say how to get it and go
  on. `kp up` and `kpc` get what is still missing the same way.
- `kp up` starts them by hand, for the course of the project you are
  in; `kp down` stops them, and their data stays; `kp logs [<app>]`
  shows what they wrote last.
- `kp apps` lists them with their addresses and states; in a terminal,
  pick one to open it in the browser (Jupyter logged in, Qdrant on its
  dashboard) or restart it, to see its login (n8n, CloudBeaver, Metabase,
  Qdrant's key, Jupyter's token), or for n8n, CloudBeaver and Metabase to
  give it a new one.
- `kp mailbox` sets up the mail service's account: a mailbox made for the
  course, from which kingo-pod sends what you approved in n8n, and only to
  your own address; or your own mailbox, from which it never sends, and
  where workflows may change mails or put drafts only after you turned
  that on with `kp mailbox` (both start off). The agent's own role in
  PostgreSQL reads the mail tables of a course's mailbox, but not those
  of your own, also not after `kp undo`. Workflows in n8n and flows in
  Langflow do read them, and the agent can build and run those with its
  keys. `kp mailbox forget` removes your own mailbox's mails from
  `classroom`. The course's case goes into `mail-case/` of the course,
  with its calendar in `mail-case/calendar.csv`.
- Only one course's apps run at a time.
- `files-for-apps/` in the project is `/files-for-apps` in n8n and
  Langflow; what they write there belongs to you.
- Inside the apps, each reaches the others, and itself, by the app's
  name: `postgres:5432`, `http://n8n:5678`, `http://langflow:7860`,
  `http://qdrant:6333`, `http://jupyter:8888`. The names are the same in
  a course and in its preview, so a course's workflows and flows work in
  both; the containers' names (`kingo-pod-<course>-…`) work too.
- kingo-pod makes a password for each app on this laptop. The agent's own role
  in PostgreSQL reads the course's data in `classroom` and builds only in
  the schema `project`. The agent reaches it with `psql`; on a laptop
  without a psql of its own, that is kingo-pod's small psql (`kp` under
  the name `psql`, linked in the agents' tools folder): SQL from `-c`, `-f`
  or a pipe, psql's output and exit codes, and the backslash commands that
  look around (`\d`, `\dt`, `\dn`, `\l` and a few more; `psql --help`).
- kingo-pod sets the apps up: your account in n8n, and the project's keys:
  in n8n as credentials, each only for its provider's address, such as
  `OpenRouter (your key)`, and in Langflow as global variables named by
  their kind (`openrouter`; the OpenRouter key also as
  `OPEN_ROUTER_API_KEY`, the name older flows use). n8n also gets
  `PostgreSQL (classroom)`, the course's database, and the ways to Qdrant
  (`Qdrant (vector search)`), to the mail tables (`Mailbox (mail tables)`),
  to Jupyter (`Jupyter (run code)`, see below) and to Langflow
  (`Langflow (run flows)`, a key of Langflow's of its own, sent as
  `x-api-key` only to Langflow, for an HTTP Request node to
  `http://langflow:7860/api/v1/run/<flow id>`): each credential names its
  app, and in brackets what it is for. Langflow gets `qdrant_url` and
  `qdrant`. A
  key goes to the apps the
  course names in `for`; a kind the course does not name goes to all. No
  key for models goes into n8n's code runner or into Jupyter, where the
  agent could run code.
- The agent reaches each app on its port with a key of its own: n8n with
  fewer rights than yours, Langflow, Qdrant, and Jupyter, whose notebooks
  it uses through jupyter-mcp (Claude Code and OpenCode are told of it by
  the name of the variable, never the token). Jupyter reads PostgreSQL as
  the agent's role. `notebooks/` in the project is Jupyter's folder.
- With Jupyter beside n8n, a workflow runs code in Jupyter's kernel: an
  MCP Client node, or the MCP Client Tool of an AI Agent, with the
  endpoint `http://jupyter:8888/mcp` and the credential
  `Jupyter (run code)` (Bearer Auth, with Jupyter's token, only for
  Jupyter: by this name, or by its container's,
  `kingo-pod-<course>-jupyter`, which workflows of before used); the agent
  finds the address in `$N8N_JUPYTER_MCP_URL`. n8n gets no more of PostgreSQL this way: code in
  Jupyter runs as the agent's role, which reads `public` and builds in
  `project`, while n8n's own role reads and writes both. What is new is
  that a workflow can run any code in Jupyter's kernel, as the agent can
  through jupyter-mcp.
- n8n and Langflow keep the keys that lock their data in their own data,
  so nothing is lost if kingo-pod's file with the passwords goes.
- On a Mac the apps run in Podman's machine. kingo-pod makes it when there is
  none (`podman-machine-default`, with the memory the course's apps want,
  from 2 GB for PostgreSQL alone up to 9 GB with every app; macOS
  keeps 3 GB),
  starts it when it stopped, and restarts it when it runs but does not
  answer, as after the Mac slept. `kp apps` → "Give the apps more
  memory" gives it more; the machine and everything in it stop for a
  moment.
- What Podman leaves behind, kingo-pod clears: a dead container that an
  unclean shutdown left in Podman's storage under an app's name (seen
  under WSL), and on a Mac a port that Podman's machine still holds for a
  container that is gone. It touches nothing that Podman still knows or
  that a running container uses.
- `course-data/` in the course holds its tables for `classroom`: `.sql`
  files kingo-pod runs, by name, then `.csv` files it loads into the table of
  their name (`mails.csv` into `mails`, `mail.inbox.csv` into
  `mail.inbox`; the first line names the columns, in any case: `Name` is
  the column `name`). The `.sql` files hold SQL only: a line that starts
  with `\` would be a command of psql, and `kp course build` refuses
  it. kingo-pod loads them when the apps start the first time; if a file
  fails, the apps start all the same, without `classroom`, and the next
  start tries again. A version with other course data waits for `kingo-pod
  update`, which asks before it loads it (and saves the old first).
- `app-templates/n8n/` and `app-templates/langflow/` in the course hold
  workflows and flows, as `.json` files the way the apps' APIs give them
  (`kp projects pack` writes them so). kingo-pod puts them into the apps at
  their next start, with their IDs and the credentials found by name. In
  them, the apps go by their names (`postgres`, `http://langflow:7860`),
  which are the same in the course and in its preview. A new
  version of the course replaces a copy the student did not change; next to
  one the student changed it puts the new one, as "… (course v2.0.0)"; one
  the student deleted stays gone. "the beginning" brings them back.

## Backups

kingo-pod saves a project before each `kpc` and `kpo`, and a course's project
also before the apps start in new versions (a course's new `from`), which
change their databases:

- the databases `classroom`, `n8n` and `langflow`, as `pg_dump` writes
  them, without n8n's executions and Langflow's logs;
- Qdrant's collections, each as a snapshot of Qdrant's, made only when it
  changed;
- n8n's workflows and Langflow's flows, each as a JSON file;
- the project's files as git would hold them, read without `.git/`, which
  the agent can change.

A project without a course has backups of its files, as the project of a
course without apps; they are kept by the project's ID, in
`backups/projects/<ID>/`, so two such projects never share them. `kp
projects remove` deletes them with the project, and `kp uninstall
--keys-and-data` deletes them all: a folder that becomes a project again
gets a new ID, so nothing could reach them. A course's backups stay with
the course. When such a project gets a course (`kp install` into its
folder), its moments go among the course's (a name the course has gets a
free one); what does not move, each `kp install` and `kp update` of the
course tries again.

Before a load of a packed file kingo-pod saves a moment. When it cannot
(files over 500 MB together), a load of files only takes the project's
own git as the way back, if git then holds every file: it commits first,
or names its last commit when nothing changed. After Ctrl-C, without git
of its own, or with a file git leaves out, the load changes nothing.

Files over 500 MB together cost one walk through the folder, not the
reading of them, and the session names them once, not again while they
stay; whatever else a backup lacks, it names at each session, and a
backup you asked for names everything. The backup that marks such a
folder holds nothing, and `kp undo` and `kp status` do not show it.

The agent starts as soon as each dump has begun (`pg_dump` holds that
moment), and the rest goes on behind; a backup is made in a hidden folder
and renamed at the end, so Ctrl-C leaves no half one. A backup that holds
the same as the newest is not kept (what n8n and Langflow write by
themselves does not count), and what did not change is a hard link to the
newest. kingo-pod keeps the newest 10 and the newest of each day for 14 days,
and the ones you saved yourself until you delete them. `kp status` shows
the last one.

## Undo

`kp undo` shows the moments kingo-pod saved, the newest first, with why:
before a session, before an update, before an undo, saved by you. Pick one,
then what should go back: everything, your files only, n8n only, Langflow
only, or one workflow, flow or file (the files only where they differ from
now). Before it brings anything back, kingo-pod saves how it is now, so an
undo can be undone too; if it cannot save it, it changes nothing.

- Your files come from the copy in the backup, as git held them: changed
  files go back, files you made or changed since that the copy lacks go
  (the moment before the undo holds them), and what git does not hold
  (`.env`, big files) stays, as does a file older than the moment that git
  did not hold then.
- A database goes back whole: kingo-pod fills a new one from the backup and
  puts it in place of the old in one step, only when that worked; Ctrl-C
  waits until it is there and the app runs again. n8n and Langflow keep
  the keys that lock their credentials in their own data, so the
  credentials of the moment still open; kingo-pod then sets the app up as at
  each start.
- One workflow or flow goes back with its ID, in place of the one there is
  or anew; a workflow that runs now stops first.
- A moment from newer versions of the apps (after an update) can bring
  back only your files.
- "the beginning" starts n8n, Langflow or the course data anew, as at the
  course's start, after you type the part's name; your files stay. The
  course chooses the parts in `[reset] parts`; "everything" is always
  there and names what it takes, also a part `[reset]` leaves out.
- "+ Save this moment" saves how it is now; `kp undo --executions` takes
  n8n's executions too (only the 3 newest such moments keep them).

## Pack into one file

`kp projects` → a project → "Pack into one file" (or `kp projects
pack [<folder>]`) writes the project into one zip in your Downloads: its
files as git holds them, n8n's workflows and Langflow's flows as their APIs
give them (`apps/n8n/<id>.json`, `apps/langflow/<id>.json`), and
`kingo-pack.toml`, which says what it is. To hand in, to share with your
team, to take to a new laptop. What the course and kingo-pod bring
(`course-material/`, `AGENTS.md`, `from-kingo-pod/`, the AI's memory and
sessions) is not in it. kingo-pod packs nothing if a key it knows is in it: one
of your keys, or a key or password of the apps. On Windows the zip goes
into Windows' Downloads folder, where a Windows student looks, not into
Ubuntu's (part 7m): kingo-pod asks Windows for the profile folder
(`/mnt/c/Windows/System32/cmd.exe /d /u /c echo %USERPROFILE%`, then
`wslpath`); without Windows' interop, with a Downloads folder moved
elsewhere, or when Windows refuses the file there, it goes to Ubuntu's
Downloads, or the home folder without one. While kingo-pod writes, the
file's name ends in `.unfinished-…`; Ctrl-C stops the packing and leaves
nothing behind.

"Load a packed file" (or `kp projects load <file> [<folder>]`) puts it
into a project of the same course. The menu lists the packed files of the
project's course in your Downloads (on Windows, Windows' Downloads too),
newest first, and "Another file …" for one elsewhere. kingo-pod saves how it is first (before a
load; `kp undo` brings it back), then the files come in (a file of yours
that differs goes to `kingo-saved/<date-time>/`; files the packed file
lacks stay), and the workflows and flows with their IDs, in place of the
ones there or anew. A workflow's credentials are found by their name, so
`OpenRouter (your key)` is your own on every laptop.

## The course's commands

A course can bring commands for the students' terminal. `[commands]` in
`kingo-pod-course.toml` names each, with its file in `commands/` and one line
for `kp help all`:

```toml
[commands]
mail = { run = "commands/mail.sh", about = "check the course mailbox" }
```

`kp mail` then runs `commands/mail.sh` with `sh`, in the folder the
student is in, with the student's arguments; its exit code is kingo-pod's. It
runs the command of the course of the project the student is in, else of
the project used last, as `kpc` does; `kingo-pod abp-fmba-2027 mail` names the
course. Tab completes the commands, and `kp help mail` says where one
comes from.

- A command runs with the student's rights, outside the sandbox. Its files
  stay where kingo-pod keeps the course, which the sandbox does not open, so the
  agent cannot change what runs; they never go into the project. The
  project is open to the agent, though: a command should run nothing it
  finds there (no `python -m`, no `source` of a file in the project).
- It gets the student's environment and `KINGO_COURSE`,
  `KINGO_COURSE_VERSION` and `KINGO_PROJECT` (the project's folder); with
  apps, for each `KINGO_<APP>_URL` (`http://127.0.0.1:<port>`, for
  PostgreSQL `postgresql://127.0.0.1:<port>/classroom`) and
  `KINGO_<APP>_CONTAINER`, and `KINGO_PODMAN`, the Podman kingo-pod uses.
  Once `kp up` has set the apps up, it also gets what the agents get for
  them, under the same names (part 7j): `N8N_BASE_URL` and `N8N_API_KEY`
  (the agents' key, not kingo-pod's), `LANGFLOW_BASE_URL` and
  `LANGFLOW_API_KEY`, and `PGHOST`, `PGPORT`, `PGUSER`, `PGDATABASE`,
  `PGPASSWORD` as the role `agent` (the student's other `PG…` variables
  go). A test bench of the course needs not know where kingo-pod keeps
  the keys. A command that needs another role sets `PGUSER` and
  `PGPASSWORD` itself.
- Names: a to z, 0 to 9 and `-`, at most 20 characters, at most 20
  commands; none is called like a command of kingo-pod, and no course either.
  `kp course build` checks that each file is in `commands/`, which may
  hold more files the commands use. A command finds the course's folder
  as `"$(dirname "$0")/.."`, so it can copy files of the course, such as
  data from `course-material/`, into `"$KINGO_PROJECT/files-for-apps/"`,
  where n8n and Langflow see them.
- `kp install` shows the commands before the student says yes. A new
  version with a new command, or with another file in `commands/`, waits
  for `kp update`, which shows what is new or changed.

## Status, doctor, update

`kp status` answers a student's questions, in their words: is
everything ready (and if not, what to do, worst first, each with its
command), what `kpc` opens and why, the folder, the model and the key with
what it may still spend (as OpenRouter said at the last check), the laptop
with bars for memory and storage, the apps of the course and how they are
(and the room their images take), the other projects, and whether a newer
kingo-pod is out. `kp status --all` adds the technology for the teacher:
versions, places, settings, the projects with their IDs, the key names
(never the keys), the apps' images and Podman's version, the last error
from the log.

`kp doctor` checks more, and slower: GitHub and the laptop's clock
(certificates fail when it is off by more than 5 minutes), the terminal's
lines, the sandbox (`nono setup --check-only`), Claude Code and OpenCode,
the key at OpenRouter now, free room, disk encryption, the projects'
folders, the right-click entries, and for courses with apps: Podman (4.9.3
or newer, as Ubuntu 24.04 has it), under Linux the IDs that rootless
Podman gives its containers (`/etc/subuid`, `/etc/subgid`), on a Mac
Podman's machine and its memory, and room for images not downloaded yet. It says what to
do, and ends with 1 when something does not work.

`kp update` reads the version and the SHA-256 of the programs from the
`install.sh` of the line above, so it always agrees with a fresh install.
A newer kingo-pod is downloaded next to the old one, checked, and renamed into
its place in one step; a download that does not match changes nothing.
Then the new kingo-pod gets its own fixed copies of the agents, removes the
old ones, and writes its lines and right-click entries again, with the
names chosen before. kingo-pod never goes back to an older version, and a
build of its own (`dev`) stays as it is.

`install.sh` names two versions of kingo-pod: the newest release, and the next one
before its release (`next`), for those who test it. A release of kingo-pod
gets releases only; a pre-release (`2.0.1-rc.1`) gets the next pre-release
and each release. `kp update --next` and `… | sh -s -- --next` take the
next one once, and from then on that kingo-pod is a pre-release. `KINGO_UPDATE_FROM` and
`KINGO_INSTALL_FROM` (only `file:///…` or `http://127.0.0.1:…`) point
tests at their own build.

## Build and test

```sh
go test ./...
go run ./cmd/kp help all
scripts/build.sh          # dist/kp-{darwin,linux}-{arm64,amd64} and SHA256SUMS
```

`KINGO_DRY_RUN=1`: `kpc` and `kpo` print the sandbox and the command line
instead of starting the agent, kingo-pod downloads nothing and checks no key,
and a right-click entry writes its file but opens no Terminal.

The CI also runs the line itself, with its own build, in a fresh home
folder on Ubuntu and macOS (`test/install/run.sh`), then `kp status`,
`kp doctor` with the real nono, and `kp update` to a newer build.

A release (only on the instructor's word): `scripts/release.sh` builds the
programs and writes their SHA-256 into `install.sh` (a release into the
first block, emptying `next`; a pre-release into `next` once there is a
release, before that into the first); then commit, tag
`v<version>`, push. The workflow "kingo 2.0 release" builds again from the
tag, checks that the programs match `install.sh`, and publishes them.
Push `main` after that: `kp update` reads `install.sh` from it, so
students get the release only then. kingo-pod up to 2.0.0-rc.17 reads
`install.sh` from the branch `feature/kingo-2.0` of frankhuettner/kingo-pod,
where 2.0 was begun, and downloads from that repository's releases: keep
that branch and the release v2.0.0-rc.18 there, the first kingo-pod that
reads it here.

## Where kingo-pod keeps its files

| Place | What |
|---|---|
| `~/.local/bin/kp` | the program |
| `~/.config/kingo-pod/` | `settings.toml`, `keys.toml` (readable by you only; with Touch ID each key locked), `models.toml` (the models chosen for your keys); `courses.toml`, `course-keys/`; `apps/<course>.toml`: the passwords and keys of a course's apps, made on this laptop |
| `~/.local/share/kingo-pod/` | `programs/`: fixed copies of nono, Claude Code, OpenCode, the browser, Node.js, playwright-core, and `tools/`, look and clickthrough as kingo-pod wrote them, and psql, a link to `kp`; `projects.toml`, the list of projects; `agents/<agent>/<project ID>/`: the agents' settings, login and data; `backups/<course>/` and `backups/projects/<project ID>/`: the backups of a course's project and of a project without a course, which the sandbox does not reach |
| `~/.local/state/kingo-pod/` | `kingo-pod.log`, `last-project`; `sandbox/<project ID>/`: the sandbox profiles; `apps/lock`: one kingo-pod at a time starts or stops apps |
| `~/.cache/kingo-pod/` | downloads; `agents/<agent>/<project ID>/`: the agents' temp files and caches (delete them between sessions only); `right-click/`: the file Terminal opens for a right-click entry, which removes itself |

Outside these, with their reason: kingo-pod's lines in `~/.zshrc`, `~/.bashrc`
or `~/.bash_profile` (where a new terminal looks), and on a Mac the
right-click entries in `~/Library/Services/kingo-pod - ….workflow` (where the
Finder looks).

XDG variables (`XDG_CONFIG_HOME` …) count when they hold an absolute path.

kingo 1.x uses two of these folders too: `~/.config/kingo-pod` for its keys,
`~/.local/share/kingo-pod` for its nono and browser. kingo-pod 2 touches only its
own files there, also in `kp uninstall`, and keeps its programs in
`programs/`, because kingo 1.x deletes every other nono next to its own.
The shortcuts of kingo 1.x (`kpc kpcl ky kyl kingo-pod`) count as taken: kingo-pod 2
asks before it takes one of their names.

## Projects

`kpc` and `kpo` work in a project: a folder of your work that kingo-pod knows.
`kp projects new ~/projects/practice` makes one (kingo-pod makes the folder
if it is not there); `kpc` in another folder asks once whether to make it one.
`kp projects` lists them, and opens, removes or changes one.

kingo-pod puts this into the folder:

| What | Who writes it | In git |
|---|---|---|
| `AGENTS.md` | kingo-pod, at each start (its first line holds the project's ID) | no |
| `ai-briefing/from-kingo-pod/`, `ai-skills/from-kingo-pod/` | kingo-pod; the skill `/write-notes-for-next-session` | no |
| `ai-briefing/team/`, `ai-skills/team/` | you and your team: what the agent should know, your skills | yes |
| `ai-memory/` | the agent: what it keeps, and `notes-for-next-session.md` | no |
| `ai-sessions/` | the agents: the conversations of Claude Code and OpenCode | no |
| `.claude/skills/` | kingo-pod: links to the skills in `ai-skills/`, for Claude Code | no |
| `.gitignore` | kingo-pod, between `# kingo-pod: start` and `# kingo-pod: end`; the rest is yours | yes |

kingo-pod starts git in the folder (with go-git: you need no git of your own)
and commits your files before and after each session ("kingo-pod: before
session", "kingo-pod: after session"; off with `commits = false` in
`settings.toml`). A file over 50 MB stays out, and so does a commit of over
500 MB together. A folder that has git already keeps it; inside another
repository kingo-pod does not commit.

Each project has its key for the model; with one key there is nothing to
choose, with more `kp projects` or `--key` picks it.

A course key, the OpenRouter key kp names "course key" (or "course key
2", …) and tells students to use, takes the course's model: that of the
course whose project takes it, or of the one course kp installed on the
laptop (a teacher's preview does not count), else GLM 5.3 Flash. The
course pays, so `kp keys` refuses another model for it.
A course names its model in the line of its key, with how many tokens the
model holds (a student's kp needs no network for it at a start):

```toml
[keys]
openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 131072 }
```

`kp course build` checks both at OpenRouter, and again only when they
changed since the last build (`.kingo-pod-built` remembers them). It
refuses a model that no provider at OpenRouter serves with zero data
retention (OpenRouter's list `/api/v1/endpoints/zdr`, without Safety
Retention): the course's key must not send students' work to a provider
that keeps it, as GLM does not.

Every other OpenRouter key is the student's own. A model chosen for it
counts in every project, also in a course's: `kp keys add <name> --model
<ID>`, `kp keys model <name> <ID>` (`default` takes the choice back), or
`kp keys` → the key → "Choose its model". Without a choice it takes the
course's model in a course's project and GLM 5.3 Flash elsewhere. kp looks
the ID up in OpenRouter's list of models, which anyone may read (the
request carries no key), and refuses a model without tools, one that
kpc or kpo cannot reach (one key serves both), one that holds fewer than
100000 tokens (so that Claude Code always takes kp's window for
compacting), and one that writes fewer than 32000 in one answer (OpenCode
asks for that many). For a model that no provider serves with zero data
retention, it says that the providers may keep what the agent sends, and
takes it: the key is the student's. The choices live in
`~/.config/kingo-pod/models.toml`, by the key's name, with the model's
name and context, so a start needs no network; `keys.toml` stays as an
older kp reads it, and no agent reaches either file. A session compacts at
what the model holds, at 200000 tokens at most, as with GLM.

## Your Claude login

`kpcl` and `kpcyl` start Claude Code with your own Claude subscription.
At the first start Claude Code asks you to log in, in the browser. nono
keeps the real tokens outside the sandbox, in
`~/.local/state/nono/oauth-capture/providers.json` (plain text, readable
by you only, for 90 days); Claude Code gets stand-ins only, in
`agents/claude-login/`. One session with the login runs at a time: two
would break each other's login (nono issue 2087, not fixed in nono 0.83).

`kp login` says whether this laptop has your login, and in a terminal asks
whether to log out. `kp login logout` logs out: kingo-pod deletes the
stand-ins and the login's tokens in nono's file, and leaves other logins
there alone. It waits until no session with the login runs, because nono
would write the tokens back. Your Claude account stays as it is.

OpenCode with a ChatGPT login (`kpol`) comes after v2.0.0. At the login
OpenCode checks the signature of OpenAI's ID token, and nono replaces that
token or refuses the answer, in every version so far.

## Touch ID for your keys

On a Mac with Touch ID or Apple silicon and macOS 14 or newer, `kp setup`
offers to guard your keys with Touch ID (off until you turn it on;
`kp setup --touch-id on`, and `off` again: without `--yes` or `--course`,
the switch changes only this and asks nothing else). Then `keys.toml`
holds each key locked with [age](https://age-encryption.org) to a key of
its own, and that one locked to a key in your Mac's Secure Enclave, made by
[age-plugin-se](https://github.com/remko/age-plugin-se) 0.3.0, which
kingo-pod downloads with a fixed checksum. Touch ID or your Mac's password
opens it; a copy of the file is useless on any other Mac.

- Touch ID asks once at each start of an agent, for all your keys, and
  not again in that run, also after you cancelled it. kingo-pod holds the
  opened key of the file for the session and gives your key to nono
  through a socket of its own, in kingo-pod's state folder: only
  `kp keys get` that this nono started may ask, and the agent cannot
  reach it. A key you replace during the session goes to the agent at
  nono's next ask.
- `kp keys`, `kp status`, `kp projects` and `kp doctor` never ask. `kp keys
  check` asks. `kp up` asks only when an app must get a key anew, such as
  after you replaced it; turning Touch ID on or off changes nothing in the
  apps. If you cancel there, that app goes without the new key this time,
  and the next `kp up` asks again.
- `kp setup --touch-id` waits for no agent: while one runs, it asks you to
  close your agents first.
- The file shows a provider's beginning and the last 4 characters of a
  key, and only of a long one. `kp projects pack` finds such a key by a
  slow, salted sum without Touch ID; a short one it cannot look for, and
  says so.
- kingo-pod deletes no key. When your keys cannot be opened (another Mac,
  an erased one), `kp setup --touch-id off` names the cause and, after
  your yes in a terminal, sets them aside: the whole file stays beside it
  as `keys.toml.locked-<date>`, and you paste the keys again.
- Not guarded: the copies in n8n and Langflow, and the apps' secrets.
  Backups from before you turned it on may hold your keys readable.

## The sandbox

What an agent started with `kpc` or `kpo` can and cannot reach, and what stays
shared (`/tmp` on a Mac): [docs/sandbox.md](docs/sandbox.md). With y (`kpcy`,
`kpcyl`, `kpoy`) the agent asks nothing, and this laptop is open to it: every
port, to connect and to listen, and look and clickthrough without their
locks ("The open laptop" there).
