package project

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/block"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/tools"
)

// The folders of a project (Skizze, "Projekt-Ordner"). Who writes decides
// about git: the team's in git, kingo's and the AI's not (Runde 13, V5).
var folders = []string{
	"ai-briefing/from-kingo-pod", // what kingo brings for the AI to read
	"ai-briefing/team",           // what the team writes for it
	"ai-skills/from-kingo-pod",
	"ai-skills/team",
	"ai-memory",            // what the AI keeps (Claude Code's autoMemoryDirectory)
	"ai-sessions/claude",   // the conversations, Claude Code's (linked from its config)
	"ai-sessions/opencode", // and OpenCode's (OPENCODE_DB)
}

// NotesFile is where an agent leaves notes for the next session (Runde 9, V6).
const NotesFile = "ai-memory/notes-for-next-session.md"

const headerStart = "<!-- kingo-pod project "

// Header is the first line of AGENTS.md (decided with the plan of step 2).
func Header(id string) string {
	return headerStart + id + "; kingo-pod writes this file, put your own text in ai-briefing/team/ -->"
}

// ReadID is the project ID in the first line of dir/AGENTS.md, or "". An
// AGENTS.md that is a link has none.
func ReadID(dir string) string {
	f, err := os.OpenFile(filepath.Join(dir, "AGENTS.md"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	rest, ok := strings.CutPrefix(line, headerStart)
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, ";")
	if !ValidID(id) {
		return ""
	}
	return id
}

// Result is what Ensure did.
type Result struct {
	Sum    string   // the SHA-256 of the AGENTS.md kingo wrote
	Notes  []string // what the student should know
	Placed Placed   // what came from the course
}

// Ensure puts kingo's files into a project folder: when it becomes a
// project, and again at each start of an agent, so that new briefing files
// and skills are found; with a course c, the course's files too. lastSum is
// the SHA-256 of the AGENTS.md kingo wrote last.
//
// kingo runs outside the sandbox, the agent inside, with the project open
// to it. So Ensure reads and writes through os.Root: no path and no link
// leads out of the project. And kingo's own files and folders are never
// links; Ensure replaces one it finds. Before, an agent could make AGENTS.md
// a link to kingo's keys file, and kingo copied the keys into
// ai-briefing/team/, where the agent reads (plan of step 3, part 0).
func Ensure(dir, id, lastSum string, now time.Time, c *Course) (res Result, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return res, err
	}
	defer root.Close()
	note := func(n ...string) {
		for _, x := range n {
			if x != "" {
				res.Notes = append(res.Notes, x)
			}
		}
	}
	for _, f := range slices.Concat(folders, []string{skillsDir, notesSkillDir}) {
		n, err := realDir(root, f)
		note(n...)
		if err != nil {
			return res, err
		}
	}
	write := map[string]string{
		filepath.Join(notesSkillDir, "SKILL.md"):                           notesSkill,
		filepath.Join("ai-briefing", "from-kingo-pod", "look-at-pages.md"): tools.Briefing,
	}
	if c != nil && len(c.Apps) > 0 {
		n, err := realDir(root, appsSkillDir)
		note(n...)
		if err != nil {
			return res, err
		}
		write[filepath.Join(appsSkillDir, "SKILL.md")] = appsSkill
	}
	for name, content := range write {
		if err := writeIfChanged(root, name, content); err != nil {
			return res, err
		}
	}
	if _, err := root.Lstat(NotesFile); errors.Is(err, fs.ErrNotExist) {
		// what an agent does with a missing file the docs do not say (Runde 9)
		if err := fsx.WriteFileIn(root, NotesFile, []byte("No notes yet.\n"), 0o644, 0o755); err != nil {
			return res, err
		}
	}
	if c != nil && c.Dir == "" && len(c.Lines) == 0 {
		c.Lines = writtenLines(c.Written) // for the commits: OutOfGit
	}
	if c != nil && c.Dir != "" {
		placed, n, err := placeCourse(root, c, now)
		note(n...)
		if err != nil {
			return res, err
		}
		res.Placed = placed
	}
	n, err := writeGitignore(root, c)
	note(n)
	if err != nil {
		return res, err
	}
	res.Sum, n, err = writeAgentsMD(root, id, lastSum, now, c)
	note(n)
	if err != nil {
		return res, err
	}
	return res, linkSkills(root)
}

var (
	skillsDir     = filepath.Join(".claude", "skills") // where kingo links the skills for Claude Code
	notesSkillDir = filepath.Join("ai-skills", "from-kingo-pod", "write-notes-for-next-session")
	appsSkillDir  = filepath.Join("ai-skills", "from-kingo-pod", "use-the-apps")
)

// realDir is fsx.RealDir, with a note for each link it replaced.
func realDir(root *os.Root, name string) (notes []string, err error) {
	links, err := fsx.RealDir(root, name, 0o755)
	for _, l := range links {
		notes = append(notes, fsx.LinkNote(l))
	}
	return notes, err
}

// errLink: a file kingo writes is a link.
var errLink = errors.New("is a link")

// readOwn reads one of kingo's files in the project, never through a link
// (errLink): an agent may have put the link there, so that kingo, outside
// the sandbox, reads for it what lies elsewhere.
func readOwn(root *os.Root, name string) ([]byte, error) {
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return nil, errLink
	}
	return root.ReadFile(name)
}

func linkNote(name string) string {
	return name + " was a link. kingo-pod wrote its own file in its place. What the link pointed to stays as it was."
}

func writeIfChanged(root *os.Root, name, content string) error {
	if old, err := readOwn(root, name); err == nil && string(old) == content {
		return nil
	}
	return fsx.WriteFileIn(root, name, []byte(content), 0o644, 0o755)
}

func sha(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// writeAgentsMD writes AGENTS.md, the entry for both agents (Skizze:
// "CLAUDE.md fällt weg"). An AGENTS.md kingo did not write, or one changed
// since, moves into ai-briefing/team/, where the agent still reads it.
func writeAgentsMD(root *os.Root, id, lastSum string, now time.Time, c *Course) (sum, note string, err error) {
	text := agentsMD(id, briefing(root), c)
	old, err := readOwn(root, "AGENTS.md")
	switch {
	case err == nil && string(old) == text:
		return sha(old), "", nil
	case errors.Is(err, errLink):
		note = linkNote("AGENTS.md")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", "", err
	}
	// Someone else wrote it: kingo's last one looked different, or, with no
	// last one on the list, it lacks kingo's first line.
	foreign := err == nil && (lastSum != "" && sha(old) != lastSum || lastSum == "" && !strings.HasPrefix(string(old), headerStart))
	if foreign {
		// keep their text
		keep := filepath.Join("ai-briefing", "team", "agents-md-"+now.Format("2006-01-02-1504")+".md")
		body := string(old)
		if first, rest, ok := strings.Cut(body, "\n"); ok && strings.HasPrefix(first, headerStart) {
			body = rest
		}
		if err := fsx.WriteFileIn(root, keep, []byte(body), 0o644, 0o755); err != nil {
			return "", "", err
		}
		note = fmt.Sprintf("kingo-pod writes AGENTS.md. The text that was in it is now in %s, where the agent reads it too.", filepath.ToSlash(keep))
		text = agentsMD(id, briefing(root), c)
	}
	if err := fsx.WriteFileIn(root, "AGENTS.md", []byte(text), 0o644, 0o755); err != nil {
		return "", "", err
	}
	return sha([]byte(text)), note, nil
}

// Briefing lists the Markdown files in ai-briefing/, by path from the
// project: kingo's first, then the team's, then other folders.
func Briefing(dir string) []string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	return briefing(root)
}

func briefing(root *os.Root) []string {
	const top = "ai-briefing"
	var out []string
	// fs.WalkDir goes into no link to a folder, and root into none that
	// leads out
	fs.WalkDir(root.FS(), top, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if path != top && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.Count(strings.TrimPrefix(path, top), "/") > 3 {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(name), ".md") && len(out) < 100 {
			out = append(out, path)
		}
		return nil
	})
	rank := func(p string) int {
		switch {
		case strings.HasPrefix(p, "ai-briefing/from-kingo-pod/"):
			return 0
		case strings.HasPrefix(p, "ai-briefing/team/"):
			return 1
		}
		return 2
	}
	slices.SortStableFunc(out, func(a, b string) int { return rank(a) - rank(b) })
	return out
}

// agentsMD is the text of AGENTS.md. Claude Code puts the text of each
// @file in its place ("Inside each AGENTS.md: @path imports are expanded",
// code.claude.com/docs/en/memory); OpenCode reads the @ as text (Skizze,
// Runde 9), so the text says in words which files to read, and kingo lists
// them under instructions in OpenCode's config too. With a course c, it
// names the course and its folders (plan of step 3).
func agentsMD(id string, briefing []string, c *Course) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n# This project\n\n", Header(id))
	b.WriteString("You work with a student in this folder")
	if c != nil {
		b.WriteString(", for the course " + c.title())
	}
	b.WriteString(". kingo-pod started you, inside a sandbox: you can read and change the files of this folder, and little else.\n\n## The folders\n\n")
	if c != nil {
		b.WriteString("- `course-material/`: what the course brings, such as workbooks, data and slides. Read it, but do not change it: kingo-pod puts in each new version of the course. To change a file, copy it to another folder first.\n")
	}
	b.WriteString(`- ` + "`ai-briefing/`" + `: what you should know about this project. Read its files before you start.
- ` + "`ai-skills/`" + `: skills for this project.
- ` + "`ai-memory/`" + `: what you keep from session to session.
- ` + "`ai-sessions/`" + `: the conversations. Read them only when the student asks.
`)
	outside := "`from-kingo-pod/`"
	if c != nil {
		b.WriteString("- `from-kingo-pod/` holds what kingo-pod and the course bring. kingo-pod replaces it with each update. Put your own versions in `team/`.\n")
		b.WriteString("- `" + SavedDir + "/`: files the student had changed, kept there when kingo-pod put in a new version of the course.\n")
		outside = "`course-material/`, " + outside
	} else {
		b.WriteString("- `from-kingo-pod/` holds what kingo-pod brings. kingo-pod replaces it with each update. Put your own versions in `team/`.\n")
	}
	b.WriteString(`
kingo-pod commits the student's files before and after each session. What kingo-pod or you write (this file, ` + outside + `, ` + "`ai-memory/`" + `, ` + "`ai-sessions/`" + `) stays out of git.

## Briefing
`)
	// never empty: kingo's own look-at-pages.md is always there
	b.WriteString("\nIf their text is not in front of you yet, read these files:\n\n")
	for _, f := range briefing {
		b.WriteString(atLine(f))
	}
	if c != nil && len(c.Apps) > 0 {
		b.WriteString(appsSection(c.Apps))
	}
	b.WriteString(`
## Where the last session stopped

The notes of the last session. Ask the student before you continue that work. If their text is not in front of you yet, read the file.

` + atLine(NotesFile) + `
At the end of a session, or when the student asks for it, write new notes with the skill /write-notes-for-next-session.
`)
	return b.String()
}

// atLine is one file as a list item: an @import, unless the path holds a
// space, which ends an @path.
func atLine(path string) string {
	if strings.ContainsAny(path, " \t") {
		return "- `" + path + "`\n"
	}
	return "- @" + path + "\n"
}

// notesSkill is the skill /write-notes-for-next-session (Runde 7 and 9): the
// bridge between agents, between a long session and a fresh one, and to the
// team. The notes say where the work stopped; ai-memory/ keeps what lasts.
const notesSkill = `---
name: write-notes-for-next-session
description: Write ai-memory/notes-for-next-session.md, so that the next session (yours, another agent's or a teammate's) knows where this one stopped. Use it at the end of a session, or when the student asks for notes.
---

# Write notes for the next session

Replace the whole file ` + "`ai-memory/notes-for-next-session.md`" + `; do not add to the old notes. Write plain English, at most 40 lines, under these headings:

## What we did
## Where we stopped
## Next steps
## Open questions
## Files we changed

Name each file by its path in the project. Write no keys, passwords or personal data. Then tell the student in one sentence that the notes are saved.
`

// The .gitignore block (Skizze, Runde 13 and 34; V5): kingo writes only
// between its two marks. Out of git: what kingo brings (or the team would
// get conflicts between versions), what the AI writes, the conversations
// (large, personal, all that was typed), what kingo links for the agents
// (.claude/), and files no one wants in git.
const (
	startMark = "# kingo-pod: start"
	endMark   = "# kingo-pod: end"
)

var ignored = []string{
	"AGENTS.md",
	"ai-briefing/from-kingo-pod/",
	"ai-skills/from-kingo-pod/",
	"ai-memory/",
	"ai-sessions/",
	".claude/",
	".env",
	".env.*",
	".DS_Store",
	"__pycache__/",
	".venv/",
	".ipynb_checkpoints/",
	"look/", // the pictures of look
}

// gitignoreBody is kingo's block. With a course, the course's lines come
// first, and kingo's own after them, so that a line of the course cannot
// undo one of kingo's; course-material/ is kingo's, so not in git either.
func gitignoreBody(c *Course) string {
	var b strings.Builder
	b.WriteString("# kingo-pod writes the lines up to \"" + endMark + "\"; put your own lines outside them.\n")
	if c != nil {
		if len(c.Lines) > 0 {
			b.WriteString("# from the course " + c.Name + ":\n" + strings.Join(c.Lines, "\n") + "\n# kingo-pod's own:\n")
		}
		b.WriteString(materialLine + "\n")
	}
	b.WriteString(strings.Join(ignored, "\n") + "\n")
	return b.String()
}

// withBlock is the .gitignore with kingo's block in it: the old block
// replaced, or a new one at the end.
func withBlock(old string, c *Course) (string, error) {
	return block.Set(old, startMark, endMark, gitignoreBody(c))
}

func writeGitignore(root *os.Root, c *Course) (note string, err error) {
	if c != nil && c.Dir == "" {
		return "", nil // the course is missing: its lines stay as they are
	}
	old, err := readOwn(root, ".gitignore")
	switch {
	case errors.Is(err, errLink):
		note = linkNote(".gitignore")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	text, err := withBlock(string(old), c)
	if err != nil {
		return "", fmt.Errorf("kingo-pod cannot update %s, because %v. Put back the line kingo-pod needs, or delete both of its lines, then start again", filepath.Join(root.Name(), ".gitignore"), err)
	}
	if text == string(old) && note == "" {
		return "", nil
	}
	return note, fsx.WriteFileIn(root, ".gitignore", []byte(text), 0o644, 0o755)
}

// linkSkills makes a link in .claude/skills/ for each skill in ai-skills/,
// where Claude Code looks for a project's skills; a skill in team/ wins over
// one of the same name in from-kingo/. The links are relative, so they hold
// when the folder moves. kingo removes only links it made (into
// ai-skills/); a skill the student put into .claude/skills/ stays and wins.
// OpenCode reads ai-skills/ itself (agent: "skills" in its config).
func linkSkills(root *os.Root) error {
	want := map[string]string{}
	for _, sub := range []string{"from-kingo-pod", "team"} {
		entries, _ := fs.ReadDir(root.FS(), "ai-skills/"+sub)
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			if _, err := root.Stat(filepath.Join("ai-skills", sub, name, "SKILL.md")); err == nil {
				want[name] = filepath.Join("..", "..", "ai-skills", sub, name)
			}
		}
	}
	mine := filepath.Join("..", "..", "ai-skills") + string(filepath.Separator)
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(skillsDir))
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(skillsDir, e.Name())
		target, err := root.Readlink(path)
		if err != nil || !strings.HasPrefix(target, mine) {
			delete(want, e.Name()) // the student's own
			continue
		}
		if want[e.Name()] == target {
			delete(want, e.Name())
			continue
		}
		if err := root.Remove(path); err != nil {
			return err
		}
	}
	for name, target := range want {
		if err := root.Symlink(target, filepath.Join(skillsDir, name)); err != nil {
			return err
		}
	}
	return nil
}

// appsSection tells the agent how it reaches the course's apps (plan of
// step 4, part 4c): each on its port, nothing else; the skill
// use-the-apps has the recipes.
func appsSection(names []string) string {
	var b strings.Builder
	b.WriteString("\n## The apps of this course\n\nThe course brings apps that run on this laptop, each with its own data: PostgreSQL")
	for _, a := range names {
		if app, ok := apps.Lookup(a); ok {
			b.WriteString(", " + app.Label)
		}
	}
	b.WriteString(". Reach them only this way; the sandbox opens nothing else.\n\n")
	if slices.Contains(names, "n8n") || slices.Contains(names, "langflow") {
		// the names in the course's network, the same in its preview (part 7a)
		pg, _ := apps.Lookup("postgres")
		b.WriteString(fmt.Sprintf("- Inside n8n and Langflow, a workflow or a flow reaches the other apps by their names: `%s:%d`", apps.NetworkHost(pg.Name), pg.Port))
		for _, a := range names {
			if app, ok := apps.Lookup(a); ok && app.Port > 0 {
				b.WriteString(", `" + apps.NetworkURL(app) + "`")
			}
		}
		b.WriteString(". You reach them by the addresses below, on this laptop.\n")
	}
	if slices.Contains(names, "n8n") {
		b.WriteString("- n8n: its API at `$N8N_BASE_URL/api/v1/`, with the header `X-N8N-API-KEY: $N8N_API_KEY`. Your key makes, reads, changes and activates workflows and reads their executions; it does not delete workflows or make credentials. Use the credentials n8n has, by their names: `" + apps.CredClassroom + "` for the database, and one per key, such as `" + apps.CredOpenRouter + "`.")
		if slices.Contains(names, "langflow") {
			b.WriteString(" A workflow runs a Langflow flow with the credential `" + apps.CredLangflow + "` (Header Auth); the skill /use-the-apps has a node to copy.")
		}
		b.WriteString("\n")
	}
	if slices.Contains(names, "jupyter") {
		b.WriteString("- Jupyter: your MCP server `jupyter` (jupyter-mcp) works in the student's notebooks, which are `notebooks/` of the project. Code you run there runs outside your sandbox, as the role `agent` in PostgreSQL.\n")
		if slices.Contains(names, "n8n") {
			b.WriteString("- n8n runs code in Jupyter too: an MCP Client node, or the MCP Client Tool of an AI Agent, with the endpoint `$N8N_JUPYTER_MCP_URL` and the credential `" + apps.CredJupyter + "` (Bearer Auth). The skill /use-the-apps has a node to copy.\n")
		}
	}
	if slices.Contains(names, "qdrant") {
		b.WriteString("- Qdrant: its API at `$QDRANT_URL`, with the header `api-key: $QDRANT_API_KEY`.")
		if slices.Contains(names, "n8n") {
			b.WriteString(" In n8n it is the credential `" + apps.CredQdrant + "`.")
		}
		if slices.Contains(names, "langflow") {
			b.WriteString(" In Langflow it is the global variables `qdrant_url` and `qdrant`.")
		}
		b.WriteString("\n")
	}
	if slices.Contains(names, "cloudbeaver") {
		b.WriteString("- CloudBeaver is the student's page for SQL in the browser. You do not reach it; use `psql`.\n")
	}
	if slices.Contains(names, "metabase") {
		b.WriteString("- Metabase is the student's page for charts and dashboards. You do not reach it; use `psql`.\n")
	}
	if slices.Contains(names, "mail") {
		b.WriteString("- Mail has no page or API for you. Its mails are rows in the schema `n8n_workshop_mail`, which you read with `psql` while it holds the course's mailbox; a mailbox of the student's own you cannot read.\n")
	}
	if slices.Contains(names, "langflow") {
		b.WriteString("- Langflow: its API at `$LANGFLOW_BASE_URL/api/v1/`, with the header `x-api-key: $LANGFLOW_API_KEY`. The project's keys are global variables named like their kind, such as `openrouter`; the OpenRouter key is also `" + apps.OpenRouterVariable + "`, the name older flows use.\n")
	}
	b.WriteString("- PostgreSQL: run `psql`; you are the role `agent` in the database `classroom`. Read the course's data in the schema `public`; make your own tables only in the schema `project`. When `psql --version` names kingo-pod, it is kingo-pod's small psql: SQL, and of the backslash commands only those `psql --help` names.\n")
	b.WriteString("- The apps' pages are for the student, in the browser; look and clickthrough do not open them.\n")
	b.WriteString("- If a variable such as `$PGPORT` is empty, the apps were not set up when you started: ask the student to run `kp up` and then to start you again. If an app does not answer, ask the student to run `kp apps`.\n")
	b.WriteString("- Recipes: the skill /use-the-apps.\n")
	return b.String()
}

// networkURL is where the app called name answers in the course's network.
func networkURL(name string) string {
	a, _ := apps.Lookup(name)
	return apps.NetworkURL(a)
}

var appsSkill = `---
name: use-the-apps
description: Recipes for the course's apps on this laptop: n8n's API (workflows, executions, webhooks, a node that runs code in Jupyter), Langflow's API (flows, running a flow), and PostgreSQL with psql. Use it when the student asks you to look into, build or change something in n8n, Langflow or the database.
---

# Use the apps of the course

kingo-pod started you with the apps' addresses and your keys in your environment. Use them from there, as ` + "`$N8N_API_KEY`" + ` and the others: never write a key itself into a file, a workflow or a flow, where it would land in git and in what the student hands in.

## n8n

Its public API (n8n Docs, "n8n public REST API"):

` + "```" + `sh
H="X-N8N-API-KEY: $N8N_API_KEY"
curl -s -H "$H" "$N8N_BASE_URL/api/v1/workflows"                    # list
curl -s -H "$H" "$N8N_BASE_URL/api/v1/workflows/<id>"               # one, with its nodes
curl -s -H "$H" -H 'Content-Type: application/json' -X POST "$N8N_BASE_URL/api/v1/workflows" -d @workflow.json   # make one: name, nodes, connections, settings
curl -s -H "$H" -H 'Content-Type: application/json' -X PUT "$N8N_BASE_URL/api/v1/workflows/<id>" -d @workflow.json  # change one
curl -s -H "$H" -X POST "$N8N_BASE_URL/api/v1/workflows/<id>/activate"
curl -s -H "$H" "$N8N_BASE_URL/api/v1/executions?workflowId=<id>&includeData=true&limit=1"   # its last run
curl -s -H "$H" "$N8N_BASE_URL/api/v1/credentials"                  # their names and kinds, never their secrets
` + "```" + `

- A workflow's node uses a credential by its ID and name: list the credentials and take the one named ` + "`" + apps.CredClassroom + "`" + ` for the database, or the key's, such as ` + "`" + apps.CredOpenRouter + "`" + `. kingo-pod's credentials name the app, and in brackets what they are for. You cannot make credentials; if one is missing, ask the student.
- A webhook of an active workflow answers at ` + "`$N8N_BASE_URL/webhook/<path>`" + `.
- You cannot delete a workflow. To start over, change it, or make a new one and ask the student to delete the old one.
- Keep a copy of each workflow you make in the project, as JSON, so that the student's git has it.

### Code in Jupyter, from a workflow

If the course has Jupyter, n8n has the credential ` + "`" + apps.CredJupyter + "`" + ` (Bearer Auth), and a workflow runs code in Jupyter's kernel through jupyter-mcp. Its address in n8n is in ` + "`$N8N_JUPYTER_MCP_URL`" + `, ` + "`" + networkURL("jupyter") + "/mcp`" + `: Jupyter's name in the course's network, which n8n reaches; ` + "`$JUPYTER_URL`" + ` is this laptop's address, which n8n does not reach. The node, with the credential's ID from the list:

` + "```" + `json
{"name": "Jupyter", "type": "@n8n/n8n-nodes-langchain.mcpClient", "typeVersion": 1.1, "position": [400, 0],
 "parameters": {"serverTransport": "httpStreamable", "endpointUrl": "<the value of $N8N_JUPYTER_MCP_URL>",
   "authentication": "bearerAuth", "tool": {"__rl": true, "mode": "id", "value": "execute_code"},
   "inputMode": "json", "jsonInput": "{\"code\": \"print(6 * 7)\"}", "options": {}},
 "credentials": {"httpBearerAuth": {"id": "<its ID>", "name": "` + apps.CredJupyter + `"}}}
` + "```" + `

- ` + "`execute_code`" + ` saves nothing in a notebook. It runs in the kernel of the notebook last chosen with ` + "`use_notebook`" + `, by a workflow or by you, else in a kernel of its own; workflows and you share that kernel and its variables. ` + "`use_notebook`" + ` and ` + "`execute_cell`" + ` work in a notebook. Your own MCP server ` + "`jupyter`" + ` has the same tools: try one there first.
- For an AI Agent, the node is the MCP Client Tool (` + "`@n8n/n8n-nodes-langchain.mcpClientTool`" + `) with the same address and credential.
- Code from n8n runs in Jupyter as the role ` + "`agent`" + ` of PostgreSQL, which has fewer rights than n8n's own.

### A Langflow flow, from a workflow

If the course has Langflow, n8n has the credential ` + "`" + apps.CredLangflow + "`" + ` (Header Auth, a key of Langflow's), only for Langflow's name in the course's network. An HTTP Request node runs a flow, with the flow's id from Langflow's list and the credential's ID from n8n's:

` + "```" + `json
{"name": "Run flow", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4.2, "position": [400, 0],
 "parameters": {"method": "POST", "url": "` + networkURL("langflow") + `/api/v1/run/<flow id>",
   "authentication": "genericCredentialType", "genericAuthType": "httpHeaderAuth",
   "sendBody": true, "specifyBody": "json", "jsonBody": "{\"input_value\": \"Hello\", \"input_type\": \"chat\", \"output_type\": \"chat\"}", "options": {}},
 "credentials": {"httpHeaderAuth": {"id": "<its ID>", "name": "` + apps.CredLangflow + `"}}}
` + "```" + `

## Langflow

` + "```" + `sh
H="x-api-key: $LANGFLOW_API_KEY"
curl -s -H "$H" "$LANGFLOW_BASE_URL/api/v1/flows/"                  # list, with each flow's id
curl -s -H "$H" "$LANGFLOW_BASE_URL/api/v1/variables/"              # the global variables, without their values
curl -s -H "$H" -H 'Content-Type: application/json' -X POST "$LANGFLOW_BASE_URL/api/v1/run/<flow id>" \
  -d '{"input_value": "Hello", "input_type": "chat", "output_type": "chat"}'   # run a flow (Langflow Docs, "Run flows")
` + "```" + `

- In a component, choose a key by its global variable, named like the key's kind (` + "`openrouter`" + `); never paste a key.

## PostgreSQL

` + "`psql`" + ` needs no arguments: the variables ` + "`PGHOST`" + `, ` + "`PGPORT`" + `, ` + "`PGUSER`" + `, ` + "`PGDATABASE`" + ` and ` + "`PGPASSWORD`" + ` hold the way in.

` + "```" + `sh
psql -c '\dt public.*'                                   # the course's tables
psql -c 'SELECT * FROM public.<table> LIMIT 5'
psql -c 'CREATE TABLE project.results (id serial PRIMARY KEY, note text)'
` + "```" + `

- You read the schema ` + "`public`" + ` and build in the schema ` + "`project`" + `; n8n's workflows (the role ` + "`student`" + `) may read and write both.
- For a script, use the same variables, for example ` + "`psycopg.connect()`" + ` in Python without arguments.
`
