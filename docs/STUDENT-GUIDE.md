# kingo-pod — the guide for students

kingo-pod puts a coding agent and the apps of your course on your own laptop.
The agent is Claude Code or OpenCode. It writes and changes files with you,
and it can build workflows in n8n and flows in Langflow. It works inside a
sandbox: it can change the files of your project, and little else on your
laptop. The apps of your course, such as n8n, Langflow and a database, run on
your laptop too, so your work does not depend on a server or on the Wi-Fi.
And kingo-pod saves your project before every session, so you can always go
back.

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
- **Disk space:** at least 20 GB free for a course with apps. The apps take
  several GB, up to about 12 GB.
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

1. Open <https://podman.io/downloads> in your browser. Choose the tab
   **macOS**, and download the **Podman installer**
   (`podman-installer-macos-universal.pkg`). Do not take Podman Desktop:
   kingo-pod does not need it.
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
3. Ubuntu asks for a Linux user name and a password. It may ask right in
   the PowerShell window: then answer there. If it does not ask there, open
   **Ubuntu 24.04** from the Start menu (take this one, also when an older
   Ubuntu is there too).
   - **The user name:** short, in small letters, without spaces, for
     example `anna`.
   - **The password:** you do not see it as you type it, not even as
     stars. That is normal. Remember it: Ubuntu asks for it when kingo-pod
     installs something into Ubuntu.

From now on, everything happens in the **Ubuntu 24.04** window: the install
line, `kpc` and every `kp` command. Your browser stays the one in Windows: it
opens the apps at their `localhost` addresses.

> **Pasting into Ubuntu:** Ctrl+V often does nothing there. Right-click into
> the Ubuntu window to paste. On some laptops, Ctrl+Shift+V works too.

Take Ubuntu 24.04, as the line above does. An older Ubuntu has a Podman that
is too old for the apps, and kingo-pod says so.

## Install kingo-pod and your course

Your teacher gives you **one line**, with the address of your course at its
end. It looks like this, with your course's address in place of the last
part:

> `curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh -s -- https://…/<course>.kp`

Copy the whole line from your teacher, not the example above. On a Mac,
open the **Terminal** app (press ⌘ Space, type *Terminal*, press Enter). On
Windows, open **Ubuntu 24.04**. Paste the line and press Enter.

Never put `sudo` in front of the line. kingo-pod installs everything into
your home folder and needs no admin password for itself.

**How to answer.** Enter takes what kingo-pod shows or marks. For a Yes/No
question, kingo-pod marks Yes where you go on with what you started, such
as installing your course. It marks No where something would be deleted,
replaced or changed for good: there, press y to say yes. kingo-pod asks, in
this order:

1. **On a Mac:** which entries you want when you right-click a folder in the
   Finder (see [Right-click on a Mac](#right-click-on-a-mac)). Enter keeps
   the ticks that are there.
2. **What else kingo-pod should do:** Tab completes its commands; it keeps
   your files in git, with a commit before and after each session; after a
   session, the sandbox lists what it blocked. On a Mac with macOS 14 or
   newer, it also offers Touch ID for your keys (see
   [Touch ID](#touch-id-for-your-keys-on-a-mac)). Space ticks a line, and
   Enter saves.
3. **Under Ubuntu:** whether it may install the packages that the agent's
   browser needs. Press Enter for yes. Ubuntu then asks for your Linux
   password.
4. **The course.** kingo-pod shows the course's signature, as a
   fingerprint. If your teacher shared a fingerprint, compare the two. If
   they are the same, the course comes from your teacher. **If they differ,
   press n for No when kingo-pod asks whether to install the course, and
   tell your teacher.** A course with a password asks for it now, once.
   Then kingo-pod shows the course's title and version, its apps and the
   keys it needs, and asks whether to install it. Press Enter for yes.
5. **Where the course's project should be.** Press Enter for the folder
   that kingo-pod shows, such as `~/abp-fmba-2027`.
6. **Your course key from OpenRouter,** if the course needs one. Paste it
   and press Enter. You see stars or dots in place of the key: that is on
   purpose. If you added a key before, kingo-pod asks whether to use it:
   press Enter for yes.
7. **Under Ubuntu, for a course with apps:** whether it may install Podman.
   Press Enter for yes, and type your Linux password if Ubuntu asks for it.

**What it does.** kingo-pod gets Claude Code, OpenCode, the sandbox and a
browser for the agent. It makes your project, the folder for your work. For
a course with apps, it downloads the apps: several GB, which takes a while
the first time. At the end it says:

```
✓ kingo-pod is set up. To change the setup later, run: kp setup
```

**Then open a new terminal window** (on Windows: a new Ubuntu window) and
type `kpc`. A new window is needed once: only a new window knows
kingo-pod's short commands.

**Without a course.** Your teacher may give you the line without an address
at the end:

```sh
curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh
```

Then kingo-pod asks for the address of a course (press Enter for none), for
the folder of your first project (`~/projects/practice`), and for your
course key from OpenRouter.

**A course later.** With kingo-pod on your laptop, a course comes with one
command: `kp install`, then a space and the address of your course.

## Start working

Open a terminal (on Windows: Ubuntu 24.04) and type:

```sh
kpc
```

`kpc` starts Claude Code in your project. In the folder of a project, it
opens that project. Anywhere else, it opens the project that you used last,
and it says which one. To open a certain project, add its folder:

```sh
kpc ~/abp-fmba-2027
```

At every start, kingo-pod first checks your key. For a course's project, it
also starts the course's apps, puts in the course's new files, and saves the
project. Then the agent starts.

The first time, Claude Code asks a few questions of its own. It asks you to
pick a look for its text: press Enter. It asks whether you trust this
folder: press Enter for yes. To end a session with Claude Code, type
`/exit`.

Six short commands start an agent. `kp help` lists them too.

| Command | What it starts |
|---|---|
| `kpc` | Claude Code with your course key (OpenRouter) |
| `kpo` | OpenCode with your course key (OpenRouter) |
| `kpcy` | Claude Code with your course key; it acts without asking ("yolo") |
| `kpoy` | OpenCode with your course key; it acts without asking ("yolo") |
| `kpcl` | Claude Code with your Claude login (see [Your Claude subscription](#your-claude-subscription)) |
| `kpcyl` | Claude Code with your Claude login; it acts without asking |

**With y, the agent acts without asking.** Without y, Claude Code asks you
before each command and each change of a file, and OpenCode before each
command. With y, they do the work and show you what they did. The sandbox
holds either way. With y, the agent may also reach every port on your
laptop, so that it can test a web app the way a developer does. kingo-pod
saves your project before each session, so `kp undo` can bring it back.

### What the agent can do, and what it cannot

| The agent can | The agent cannot |
|---|---|
| read and change the files in your project folder | read or change other files on your laptop |
| build and run workflows in n8n and flows in Langflow | make a credential in n8n or delete a workflow |
| use your key to talk to the model | see your key: kingo-pod adds it to each request on the way out |
| read the course's data in the database, and build tables of its own | change the course's data |
| look things up on the web | reach the apps and services of your laptop through the web pages it opens |
| look at the pages it writes, and click through them as a person would | start Podman, or reach the apps' containers |

**On Windows,** the sandbox cannot close the network. There the agent can
reach every app and every port on your laptop, also without y.

**Your keys in the apps.** A workflow or a flow that the agent builds can
use the keys that are stored in n8n and Langflow. So give the course only
its course key, with a spending limit, and never your own key for other
things.

### More folders for the agent

The agent reads and changes only your project folder. To give it one more
folder for one session, add `--read` and the folder (it may read the
folder) or `--write` and the folder (it may also change it), for example
`kpc ~/abp-fmba-2027 --read ~/Documents/data`.

To give a folder for good, run `kp projects`, pick the project, and choose
**Give its agents more folders**.

**On Windows,** the agent can take only folders in Ubuntu, not your Windows
folders (`/mnt/c/…`). To give it a file from Windows, copy the file into
your project folder with File Explorer (see
[Your project folder](#your-project-folder)).

### More projects

Each project is a folder of its own, with its own agent sessions and
memory. To make one, and to open it:

```sh
kp projects new ~/projects/thesis
```

```sh
kpc ~/projects/thesis
```

A project folder must be inside your home folder, and it must not be your
home folder itself. Under Ubuntu, take a folder in Ubuntu, not a Windows
folder (`/mnt/c/…`).

`kp projects` shows all your projects. Pick one to open it with Claude Code
or OpenCode, to show its folder, to pack it into one file, to choose its
keys, or to remove it from the list (its folder and your files stay).

### Right-click on a Mac

On a Mac, kingo-pod can add entries to the menu of a folder in the Finder.
Right-click a folder, then **Quick Actions**, then for example
**kingo-pod: Claude Code**. It starts Claude Code in that folder, as `kpc`
does there. If the folder is no project yet, kingo-pod asks first whether to
make it one: press y. Which entries there are, you choose in `kp setup`.

### A browser for the agent

The agent can drive a browser itself, step by step: open a page, click,
type, read. It is off at first, because its tools take room in every request
to the model, and so cost money. To turn it on, run `kp projects`, pick the
project, and choose **Give its agents a browser**. Or name the project in
one line:

```sh
kp projects browser on ~/abp-fmba-2027
```

The same menu entry, or `kp projects browser off` with the project's folder,
takes it away again.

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
- **Restart** the app.
- **Reset the login,** for n8n, CloudBeaver and Metabase: the app gets a
  new password. Your work in n8n and Metabase stays. **CloudBeaver starts
  anew:** your saved queries and settings in CloudBeaver go, while the data
  in the database stays.

At the end of the list you can **Stop all** or **Start them**.

**On a Mac,** the list also has **Give the apps more memory**. For this,
Podman's machine restarts, and the apps stop for about a minute; kingo-pod
starts them again. **It stops all your containers in Podman,** also those
that are not kingo-pod's, for example of another course or project of
yours. Those do not start again by themselves. kingo-pod names them before
it asks, and marks No: press y to go on.

The addresses stay the same for the whole course. On Windows, open them in
your Windows browser.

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

| Folder | What it holds |
|---|---|
| your own files | your work. kingo-pod keeps them in git, with a commit before and after each session |
| `course-material/` | what your course brings: workbooks, data, slides. It is read only: copy a file to another folder before you change it |
| `files-for-apps/` | files that n8n and Langflow can read and write |
| `ai-briefing/` | what the agent reads at each start. `from-kingo-pod/` is the course's, and kingo-pod replaces it with each new version. Put your team's own briefing into `team/` |
| `ai-skills/` | skills for the agent: `from-kingo-pod/` from the course, `team/` your own |
| `ai-memory/` | what the agent keeps from session to session, such as its notes for the next session |
| `ai-sessions/` | the conversations with the agent |

**On Windows,** the project lives in Ubuntu. To see it in File Explorer,
run `kp projects`, pick the project and choose **Show the folder**. Or open
it with this line:

```sh
cd ~/abp-fmba-2027 && explorer.exe .
```

Drag files from your Windows folders into it, and out of it.

## When something breaks

**Bring it back with `kp undo`.** kingo-pod saves your project before each
session: your files, and in a course with apps, n8n's workflows and
Langflow's flows. `kp
undo` shows these moments, the newest first, with the reason for each. Pick
one, then what should go back: everything, your files only, n8n only,
Langflow only, or one workflow, flow or file. kingo-pod saves how it is now
first, so you can undo an undo too. **+ Save this moment** saves how it is
now, before you try something risky. **the beginning** starts n8n, Langflow
or the course's data anew, as at the start of the course. A project without
a course has these moments too, for its files.

**Find out what is wrong.**

| Command | What it does |
|---|---|
| `kp status` | is everything ready? It names what needs you, each with the command to run |
| `kp doctor` | checks everything in detail and says what to do |
| `kp status --all` | adds the technical details for your teacher, without your keys |

**Stuck?** Run `kp status --all` and send what it shows to your teacher.

| What you see | What to do |
|---|---|
| `command not found: kpc` or `kp` | Open a new terminal window (on Windows: a new Ubuntu window). Only a new window knows kingo-pod's commands. |
| The apps need Podman, which is not on this laptop | On a Mac, get Podman from its installer (see [On a Mac](#on-a-mac-podman-once)). Under Ubuntu, `kp up` offers to install it: press Enter for yes. Then run `kp up`. |
| kingo-pod installed Podman, but the apps need a newer one | Your Ubuntu is older than 24.04. Install Ubuntu 24.04 (see [On Windows](#on-windows-ubuntu-once)), open **Ubuntu 24.04** from the Start menu, and paste kingo-pod's line there. |
| A port is taken by another program on this laptop | Stop that program, for example your own n8n or Langflow, then run `kp up`. |
| Windows will not turn on WSL ("Virtual Machine Platform") | Virtualization is off in your laptop's firmware. Restart, open the firmware setup (often F2, F10 or Del while the laptop starts), turn on **Virtualization** (Intel VT-x, AMD-V or SVM), save, and run the PowerShell line again. |
| A folder is "a Windows folder" | Take a folder in Ubuntu, such as `~/projects/thesis`. |
| Your key stopped working | Run `kp keys`, pick the key and choose **Replace it**. |
| The apps are slow | Close the programs and browser tabs you do not need. Stop the apps with `kp down` while you do not use them. On a Mac, `kp apps` → **Give the apps more memory** gives them more, if your Mac has it (read [the warning](#the-apps-of-your-course) first). |

## New versions

```sh
kp update
```

`kp update` gets the newest kingo-pod, the newest versions of the agents,
and the newest version of your course. Run it when your teacher says so.

New files of your course come by themselves: at each start of `kpc`,
kingo-pod asks whether there is a new version, puts in the new files, and
shows what is new. A file of the course that you changed, kingo-pod keeps
in the folder `kingo-saved/` of your project. A new version that brings new
apps waits for `kp update`, which saves your project first.

## Keys and models

```sh
kp keys
```

`kp keys` shows your keys, never their secret. Pick one to check it (and
see how much it may still spend), to replace it or to remove it.
**+ Add a key** adds one. kingo-pod checks each new key with its provider
first.

In the course, Claude Code and OpenCode use the course's model through
**OpenRouter**, and your **course key** pays. The model is **GLM 5.3
Flash**, unless your teacher chose another one. Your course key always
takes the course's model.

With an OpenRouter key of your own, you can choose another model. Copy its
ID from <https://openrouter.ai/models>, such as
`anthropic/claude-sonnet-5.5`, and add the key with it:

```sh
kp keys add "my own" --model anthropic/claude-sonnet-5.5
```

kingo-pod checks that the agents can work with the model, and asks which
of your projects should use the new key. For the course's project, run
`kp projects`, pick it and choose **Choose its keys**. For a key you have
already: run `kp keys`, pick the key and choose **Choose its model**.
`kp keys` shows each key's model. Your key pays for the model, and a large
model costs more for each question. kingo-pod tells you when the
providers of a model may keep what your agent sends. A key of your own without a model
takes the course's model in the course's project, and GLM 5.3 Flash
elsewhere.

For Claude's models, there are two ways. Both work only for Claude Code;
OpenCode stays with OpenRouter.

### Your Claude subscription

Do you have Claude Pro or Max? Then Claude Code can use it, with Anthropic's
models, and your subscription pays.

```sh
kpcl
```

The first time, Claude Code asks you to log in. Your browser opens: log in
to Claude and allow the access. If no browser opens, copy the long address
that Claude Code shows into your browser. If the page then shows a code,
copy it, paste it into the terminal (on Windows: into Ubuntu) and press
Enter. The next time, `kpcl` starts at once. `kpcyl` is the same, without
asking before each command.

- **The model** is one of Anthropic's. Type `/model` in Claude Code to pick
  another one.
- **Your login stays outside the sandbox.** Claude Code works with a
  placeholder that is of no use outside the sandbox.
- **One session with the login at a time.** Two sessions at once would
  break the login, so kingo-pod does not start a second one.
- **Back to the course's model:** start with `kpc`. Both ways stay set up,
  side by side.
- **Your apps** still use your course key.
- **Log out:** `kp login` shows whether this laptop has your login, and
  `kp login logout` makes kingo-pod forget it.

### An API key from Anthropic

With a key for Anthropic's API, Claude Code uses Anthropic's models, and the
key pays.

1. Make the key on <https://platform.claude.com>, under **API keys**.
2. Add it to kingo-pod, with a short name such as `claude`. kingo-pod asks
   you to paste the key:

   ```sh
   kp keys add claude
   ```

   kingo-pod says that Anthropic keeps what your agent sends with this key
   for up to 30 days.
3. Give the key to your project: run `kp projects`, pick the project, choose
   **Choose its keys**, and tick the new key beside your course key (one
   key of each kind). kingo-pod then asks which kind the agents should use:
   choose **Anthropic's**.
4. Start Claude Code with `kpc`. Type `/model` to pick another of Anthropic's
   models.

**Back to the course's model:** **Choose its keys** again, and choose
OpenRouter's. Your apps keep your course key either way.

Other providers, such as a model on your own laptop or a server of your
company, do not work with kingo-pod.

### Touch ID for your keys (on a Mac)

On a Mac with macOS 14 or newer, Touch ID can guard your keys. Then
kingo-pod asks for your finger (or your Mac's password) once at each start
of an agent. It is off at first. To turn it on, run `kp setup` and tick the
line about Touch ID. Or turn it on in one line, which asks nothing else and
changes nothing else:

```sh
kp setup --touch-id on
```

`kp setup --touch-id off` turns it off again.

**Is your disk encrypted?** If it is not, anyone who has your laptop can
read your keys. kingo-pod says so when you add a key, and `kp doctor` says
it too. On a Mac, turn on FileVault. On Windows, turn on Device encryption
(Settings → Privacy & security → Device encryption); on Windows Pro,
BitLocker does the same. kingo-pod looks at the Windows drive that holds
Ubuntu, usually C:.

## Hand in and share

`kp projects` → your project → **Pack into one file** puts your project into
one zip file in your Downloads folder: your files, n8n's workflows and
Langflow's flows. On Windows, it goes into your Windows Downloads folder,
where File Explorer shows it. kingo-pod names the file when it is done.
Hand it in, share it with your team, or take it to a new laptop. kingo-pod
packs nothing if one of your keys is in it.

**Load a packed file** (in the same menu) lists the packed files of your
course in your Downloads folder, the newest first. On Windows, it looks in
your Windows Downloads folder too, so a file from your teammate that you
downloaded in Windows is in the list. Pick the file. For a file somewhere
else, pick **Another file …** and type where it is. kingo-pod saves the
project first, so `kp undo` brings it back. A file of yours that differs
from the packed one goes to the folder `kingo-saved/` in your project.

The same in one line: pack with `kp projects pack ~/abp-fmba-2027`, and load
with `kp projects load`, then the file and the project's folder, for example
`kp projects load ~/Downloads/<the file>.zip ~/abp-fmba-2027`. On Windows,
your Windows Downloads folder is `/mnt/c/Users/<your Windows name>/Downloads`
in Ubuntu.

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
