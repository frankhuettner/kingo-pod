# kingo-pod — the guide for students

kingo-pod puts a coding agent and the apps of your course on your own laptop.
The agent is Claude Code or OpenCode. It writes and changes files with you,
and it can build workflows in n8n and flows in Langflow. It works inside a
sandbox: it can change the files of your project, and little else on your
laptop. The apps of your course, such as n8n, Langflow and a database, run on
your laptop too, so your work does not depend on a server or on the Wi-Fi.
And kingo-pod saves your course's project before every session, so you can
always go back.

You install it once, with one line. After that, one short command starts
the agent: `kpc`.

> **Jump to:** [Before you start](#before-you-start) ·
> [Install](#install-kingo-pod-and-your-course) ·
> [Start working](#start-working) · [The apps](#the-apps-of-your-course) ·
> [Your project folder](#your-project-folder) ·
> [When something breaks](#when-something-breaks) ·
> [New versions](#new-versions) · [Keys and models](#keys-and-models) ·
> [Hand in and share](#hand-in-and-share) ·
> [Take it off](#take-kingo-pod-off-your-laptop)

## Before you start

You need:

- **A Mac, or a laptop with Windows 10 or 11.**
- **Memory:** 8 GB works, and 16 GB is better. The apps of a course need
  their own memory, besides your browser and the agent.
- **Disk space:** about 10 GB free for a course with apps. The first
  install downloads the apps, which take a few GB.
- **Good internet, once.** Install at home, not on the classroom Wi-Fi.
  After the first install, the apps start without a download.

**On Windows,** kingo-pod runs inside Ubuntu, so set up Ubuntu first (see
[On Windows](#on-windows-ubuntu-once)). **On a Mac,** a course with apps
(n8n, Langflow …) needs **Podman**, the program that runs the apps (see
[On a Mac](#on-a-mac-podman-once)). Your teacher tells you whether your
course has apps. Without apps, a Mac needs nothing more: go on to
[Install](#install-kingo-pod-and-your-course).

### On a Mac: Podman, once

Only for a course with apps.

1. Open <https://podman.io> in your browser and download the installer of
   Podman for macOS.
2. Open the downloaded file and follow the installer. It asks for your Mac's
   password once.

That is all. kingo-pod makes and starts Podman's machine by itself, with the
memory your course needs. You never type a Podman command.

### On Windows: Ubuntu, once

kingo-pod runs on Windows inside **Ubuntu**, a Linux that Windows brings
with it (WSL). You turn it on once.

1. Open **PowerShell** from the Start menu, paste this line and press
   Enter. If Windows asks for your permission, click **Yes**.

   ```powershell
   wsl --install -d Ubuntu-24.04
   ```

2. If Windows asks you to restart, restart.
3. Open **Ubuntu** from the Start menu. The first time, it asks for a Linux
   user name and a password. You do not see the password as you type it:
   that is normal. Remember the password: kingo-pod asks for it when it
   installs something into Ubuntu.

From now on, everything happens in the **Ubuntu** window: the install line,
`kpc` and every `kp` command. Your browser stays the one in Windows: it opens
the apps at their `localhost` addresses.

> **Pasting into Ubuntu:** Ctrl+V often does nothing there. Right-click into
> the Ubuntu window to paste. On some laptops, Ctrl+Shift+V works too.

Take Ubuntu 24.04, as the line above does. An older Ubuntu has a Podman that
is too old for the apps, and kingo-pod says so.

## Install kingo-pod and your course

Your teacher gives you **one line**. It ends with the address of your
course. It looks like this, but with your course's address at the end:

```sh
curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh -s -- <the address of your course>
```

Copy the whole line from your teacher, with its copy button. On a Mac, open
the **Terminal** app (press ⌘ Space, type *Terminal*, press Enter). On
Windows, open **Ubuntu**. Paste the line and press Enter.

Never put `sudo` in front of the line. kingo-pod installs everything into
your home folder and needs no admin password for itself.

**What it asks.** Press Enter to take what kingo-pod shows. In this order:

1. **On a Mac:** which entries you want when you right-click a folder in the
   Finder (see [Right-click on a Mac](#right-click-on-a-mac)).
2. **What else kingo-pod should do:** Tab completes its commands; it keeps
   your files in git, with a commit before and after each session; after a
   session, the sandbox lists what it blocked. On a Mac with macOS 14 or
   newer, it also offers Touch ID for your keys (see
   [Touch ID](#touch-id-for-your-keys-on-a-mac)). Space ticks a line, and
   Enter saves.
3. **Under Ubuntu:** whether it may install the packages that the agent's
   browser needs. It runs `sudo apt-get`, which asks for your Linux password.
4. **The course.** kingo-pod shows the course's signature, as a
   fingerprint. If your teacher shared a fingerprint, compare the two: if
   they are the same, the course comes from your teacher. A course with a
   password asks for it now, once. Then kingo-pod shows the course's title
   and version, its apps and the keys it needs, and asks whether to install
   it. Say yes.
5. **Where the course's project should be.** Press Enter for the folder
   that kingo-pod shows, such as `~/abp-fmba-2027`.
6. **Your OpenRouter key,** if the course needs one. Paste it and press
   Enter. You do not see the key as you paste it: that is on purpose.
7. **Under Ubuntu, for a course with apps:** whether it may install Podman.
   It runs `sudo apt-get` again.

**What it does.** kingo-pod puts itself into `~/.local/bin`. It gets Claude
Code, OpenCode, the sandbox (nono) and a browser for the agent. It makes
your project, the folder for your work. For a course with apps, it downloads
the apps: a few GB, which takes a while the first time. At the end it says:

```
✓ kingo-pod is set up. To change the setup later, run: kp setup
```

**Then open a new terminal window** and type `kpc`. A new window is needed
once: only a new window knows kingo-pod's short commands.

**Without a course.** Your teacher may give you the line without an address
at the end:

```sh
curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh
```

Then kingo-pod asks for the address of a course (press Enter for none), for
the folder of your first project (`~/projects/practice`), and for your key
from OpenRouter.

**A course later.** With kingo-pod on your laptop, a course comes with one
command: `kp install <the address of your course>`.

## Start working

Open a terminal (on Windows: Ubuntu) and type:

```sh
kpc
```

`kpc` starts Claude Code in your project. In the folder of a project, it
opens that project. Anywhere else, it opens the project that you used last,
and it says which one. To name the project, add its folder: `kpc
~/abp-fmba-2027`.

At every start, kingo-pod first checks your key. For a course's project, it
also starts the course's apps, puts in the course's new files, and saves the
project. Then the agent starts. To end a session with Claude Code, type `/exit`.

Six short commands start an agent. `kp help` lists them too.

| Command | What it starts |
|---|---|
| `kpc` | Claude Code with your API key |
| `kpo` | OpenCode with your API key |
| `kpcy` | Claude Code with your API key; it acts without asking ("yolo") |
| `kpoy` | OpenCode with your API key; it acts without asking ("yolo") |
| `kpcl` | Claude Code with your Claude login (see [Your Claude subscription](#your-claude-subscription)) |
| `kpcyl` | Claude Code with your Claude login; it acts without asking |

**With y, the agent acts without asking.** Without y, Claude Code asks
you before each command and each change of a file, and OpenCode before each
command. With y, they do the work and show you what they did. The sandbox holds either way. With y, the
agent may also reach every port on your laptop, so that it can test a web
app the way a developer does. kingo-pod saves your course's project before
each session, so `kp undo` can bring it back.

### What the agent can do, and what it cannot

| The agent can | The agent cannot |
|---|---|
| read and change the files in your project folder | read or change other files on your laptop |
| build and run workflows in n8n and flows in Langflow, with keys of its own | make a credential in n8n, delete a workflow, or see your keys: it gets stand-ins |
| read the course's data in the database, and build tables of its own | change the course's data |
| look things up on the web | reach the apps and services of your laptop through the web pages it opens |
| look at the pages it writes, and click through them as a person would | start Podman, or reach the apps' containers |

Your keys stay outside the sandbox, in `~/.config/kingo-pod/`. The agent
works with stand-ins, which are of no use outside the sandbox.

### More folders for the agent

The agent reads and changes only your project folder. To give it one more
folder for one session, add `--read <folder>` (it may read the folder) or
`--write <folder>` (it may also change it), for example `kpc --read
~/Downloads/data`. To give a folder for good, run `kp projects`, pick the
project, and choose **Give its agents more folders**.

### More projects

Each project is a folder of its own, with its own agent sessions and
memory. To make one:

```sh
kp projects new ~/projects/thesis
```

Then go into that folder and type `kpc`. A project folder must be inside
your home folder, and it must not be your home folder itself. Under Ubuntu,
take a folder in Linux, not a Windows folder (`/mnt/c/…`).

`kp projects` shows all your projects. Pick one to open it with Claude Code
or OpenCode, to show its folder, to pack it into one file, to choose its
keys, or to remove it from the list (its folder and your files stay).

### Right-click on a Mac

On a Mac, kingo-pod can add entries to the menu of a folder in the Finder.
Right-click a folder, then **Quick Actions**, then for example
**kingo-pod: Claude Code**. It starts Claude Code in that folder, as `kpc`
does there. If the folder is no project yet, kingo-pod asks first whether to
make it one. Which entries there are, you choose in `kp setup`.

### A browser for the agent

The agent can drive a browser itself, step by step: open a page, click,
type, read. It is off at first, because its tools take room in every request
to the model, and so cost money. To turn it on for a project, run this in
the project's folder:

```sh
kp projects browser on
```

`kp projects browser off` takes it away again.

## The apps of your course

`kpc` starts the apps of your course before the agent starts. They run on
after the session, until you stop them or turn the laptop off.

```sh
kp apps
```

`kp apps` lists the apps with their addresses and whether they run. Pick an
app with the arrow keys and press Enter. Then you can:

- **Open in the browser:** the app opens in your browser.
- **Show the login:** for n8n, your email and password. kingo-pod made your
  n8n account for you.
- **Restart** the app. For n8n, CloudBeaver and Metabase, also **Reset the
  login**: the app gets a new password, and your work in it stays.

At the end of the list you can **Stop all** or **Start them**. On a Mac
there is also **Give the apps more memory**: Podman's machine and every app
in it stop for a moment, and then start again.

The addresses stay the same for the whole course, for example
`http://localhost:9888` for Langflow in the course abp-fmba-2027. On Windows,
open them in your Windows browser.

| Command | What it does |
|---|---|
| `kp up` | start the apps of your course |
| `kp down` | stop the apps; their data stays |
| `kp logs` | show what the apps wrote last, to find an error |
| `kp mailbox` | set up the mailbox of the course's mail app, if your course has one |

Only one course's apps run at a time. Their data stays when you stop them,
when you close the terminal and when you restart the laptop.

**Your own files in the apps.** The folder `files-for-apps/` in your
project is open to n8n and Langflow. Inside the apps, it is called
`/files-for-apps`. Put a CSV file, a PDF or a database there, and a workflow
or a flow can read it. Keep private files out of it: whatever runs in the
apps can read, change and delete what is in this folder.

## Your project folder

| Folder or file | What it holds |
|---|---|
| your own files | your work. kingo-pod keeps them in git, with a commit before and after each session |
| `course-material/` | what your course brings: workbooks, data, slides. It is read only: copy a file to another folder before you change it |
| `files-for-apps/` | files that n8n and Langflow can read and write |
| `ai-briefing/` | what the agent reads at each start. `from-kingo-pod/` is the course's, and kingo-pod replaces it with each new version. Put your team's own briefing into `team/` |
| `ai-skills/` | skills for the agent: `from-kingo-pod/` from the course, `team/` your own |
| `ai-memory/` | what the agent keeps from session to session, such as its notes for the next session |
| `ai-sessions/` | the conversations with the agent |
| `AGENTS.md` | written by kingo-pod: it tells the agent where everything is |

**On Windows,** the project lives in Ubuntu. To see it in File Explorer,
run `kp projects`, pick the project and choose **Show the folder**. Or type
`explorer.exe .` in the project folder.

## When something breaks

**Bring it back with `kp undo`.** kingo-pod saves your course's project
before each session: your files, n8n's workflows and Langflow's flows. `kp undo` shows
these moments, the newest first, with the reason for each. Pick one, then
what should go back: everything, your files only, n8n only, Langflow only,
or one workflow, flow or file. kingo-pod saves how it is now first, so you
can undo an undo too. **+ Save this moment** saves how it is now, before
you try something risky. **the beginning** starts n8n, Langflow or the
course's data anew, as at the start of the course. A project without a
course has no such moments, but its files are in git, with a commit before
and after each session.

**Find out what is wrong.**

| Command | What it does |
|---|---|
| `kp status` | is everything ready? It names what needs you, each with the command to run |
| `kp doctor` | checks everything in detail and says what to do |
| `kp status --all` | adds the technical details for your teacher, without your keys |

**Stuck?** Run `kp status --all` and send what it shows to your teacher.

| What you see | What to do |
|---|---|
| `command not found: kpc` or `kp` | Open a new terminal window. Only a new window knows kingo-pod's commands. |
| The apps need Podman, which is not on this laptop | On a Mac, get Podman from its installer (see [On a Mac](#on-a-mac-podman-once)). Under Ubuntu, `kp up` offers to install it. Then run `kp up`. |
| kingo-pod installed Podman, but the apps need a newer one | Your Ubuntu is older than 24.04. Install Ubuntu 24.04 (see [On Windows](#on-windows-ubuntu-once)) and paste kingo-pod's line into the new Ubuntu. |
| A port is taken by another program on this laptop | Stop that program, for example your own n8n or Langflow, then run `kp up`. |
| Windows will not turn on WSL ("Virtual Machine Platform") | Virtualization is off in your laptop's firmware. Restart, open the firmware setup (often F2, F10 or Del while the laptop starts), turn on **Virtualization** (Intel VT-x, AMD-V or SVM), save, and run the PowerShell line again. |
| A folder is "a Windows folder" | Take a folder in Ubuntu, such as `~/projects/thesis`. |
| Your key stopped working | Run `kp keys`, pick the key and choose **Replace it**. |
| The apps are slow | Close the programs and browser tabs you do not need. Stop the apps with `kp down` while you do not use them. On a Mac, `kp apps` → **Give the apps more memory** gives them more, if your Mac has it. |

## New versions

```sh
kp update
```

`kp update` gets the newest kingo-pod, the newest versions of the agents,
and the newest version of your course. Run it when your teacher says so.

New files of your course come by themselves: at each start of `kpc`,
kingo-pod asks whether there is a new version, puts in the new files, and
shows what is new. A file of the course that you changed, kingo-pod keeps
in the folder `kingo-saved/` of your project. A new version that brings new apps waits for `kp update`, which saves
your project first.

## Keys and models

```sh
kp keys
```

`kp keys` shows your keys, never their secret. Pick one to check it (and
see how much it may still spend), to replace it or to remove it.
**+ Add a key** adds one. kingo-pod checks each new key with its provider
first.

In the course, Claude Code and OpenCode use the model **GLM 5.3 Flash**,
through **OpenRouter**, and your **OpenRouter key** pays. kingo-pod sets
this model at every start. With an OpenRouter key, the agents always use
the course's model.

For Claude's models, there are two ways. Both need only Claude Code; OpenCode
stays with OpenRouter.

### Your Claude subscription

Do you have Claude Pro or Max? Then Claude Code can use it, with Anthropic's
models, and your subscription pays.

```sh
kpcl
```

The first time, Claude Code asks you to log in. On a Mac, your browser opens:
log in to Claude and allow the access. On Windows, Claude Code shows a long
address: copy it into your Windows browser, log in, allow the access, then
copy the code that the page shows, paste it into the Ubuntu window and press
Enter. The next time, `kpcl` starts at once. `kpcyl` is the same, without
asking before each command.

- **The model** is one of Anthropic's. Type `/model` in Claude Code to pick
  another one.
- **Your login stays outside the sandbox.** Claude Code gets a stand-in that
  works only inside it.
- **One session with the login at a time.** Two sessions at once would
  break the login, so kingo-pod does not start a second one.
- **Back to the course's model:** start with `kpc`. Both ways stay set up,
  side by side.
- **Your apps** still use your OpenRouter key.
- **Log out:** `kp login` shows whether this laptop has your login, and
  `kp login logout` makes kingo-pod forget it.

### An API key from Anthropic

With a key for Anthropic's API, Claude Code uses Anthropic's models, and the
key pays.

1. Make the key on <https://platform.claude.com>, under **API keys**. Make
   it for one workspace.
2. Add it to kingo-pod, with a short name such as `claude`. kingo-pod asks
   you to paste the key, and it knows Anthropic's keys by their beginning:

   ```sh
   kp keys add claude
   ```

   kingo-pod says that Anthropic keeps what your agent sends with this key
   for up to 30 days.
3. Give the key to your project: run `kp projects`, pick the project, choose
   **Choose its keys**, and tick the new key beside your OpenRouter key (one
   key of each kind). kingo-pod then asks which kind the agents should use:
   choose **Anthropic's**.
4. Start Claude Code with `kpc`. Type `/model` to pick another of Anthropic's
   models.

**Back to the course's model:** **Choose its keys** again, and choose
OpenRouter's. Your apps keep your OpenRouter key either way.

Other providers, such as a model on your own laptop or a server of your
company, do not work with kingo-pod.

### Touch ID for your keys (on a Mac)

On a Mac with macOS 14 or newer, Touch ID can guard your keys. Then
kingo-pod asks for your finger (or your Mac's password) once at each start
of an agent. It is off at first. To turn it on:

```sh
kp setup --touch-id on
```

`kp setup --touch-id off` turns it off again.

**Is your disk encrypted?** If it is not, anyone who has your laptop can read
your keys, and kingo-pod says so when you add a key. On a Mac, turn on
FileVault; on Windows, BitLocker.

## Hand in and share

`kp projects` → your project → **Pack into one file** puts your project into
one zip file in your Downloads folder: your files, n8n's workflows and
Langflow's flows. Hand it in, share it with your team, or take it to a new
laptop. kingo-pod packs nothing if one of your keys is in it.

**Load a packed file** (in the same menu) puts such a file into a project of
the same course. kingo-pod saves the project first, so `kp undo` brings it
back. A file of yours that differs from the packed one goes to the folder
`kingo-saved/` in your project.

The same in one line each:

```sh
kp projects pack
```

```sh
kp projects load ~/Downloads/<the packed file>.zip
```

## Take kingo-pod off your laptop

```sh
kp uninstall
```

`kp uninstall` takes out kingo-pod, its sandbox, the Claude Code and
OpenCode that it got, its lines in your terminal and its right-click
entries. It stops the apps. **Your projects stay.** Then it asks whether to
delete your keys and kingo-pod's data too. The data in the apps (your
workflows, flows and the course's database) goes only when you type the
course's name. Otherwise it stays in Podman, in case you install kingo-pod
again.
