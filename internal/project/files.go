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

	"github.com/frankhuettner/kingo-pod/v2/internal/block"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/tools"
)

// The folders of a project (Skizze, "Projekt-Ordner"). Who writes decides
// about git: the team's in git, kingo's and the AI's not (Runde 13, V5).
var folders = []string{
	"ai-briefing/from-kingo", // what kingo brings for the AI to read
	"ai-briefing/team",       // what the team writes for it
	"ai-skills/from-kingo",
	"ai-skills/team",
	"ai-memory",            // what the AI keeps (Claude Code's autoMemoryDirectory)
	"ai-sessions/claude",   // the conversations, Claude Code's (linked from its config)
	"ai-sessions/opencode", // and OpenCode's (OPENCODE_DB)
}

// NotesFile is where an agent leaves notes for the next session (Runde 9, V6).
const NotesFile = "ai-memory/notes-for-next-session.md"

const headerStart = "<!-- kingo project "

// Header is the first line of AGENTS.md (decided with the plan of step 2).
func Header(id string) string {
	return headerStart + id + "; kingo writes this file, put your own text in ai-briefing/team/ -->"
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
	for name, content := range map[string]string{
		filepath.Join(notesSkillDir, "SKILL.md"):                       notesSkill,
		filepath.Join("ai-briefing", "from-kingo", "look-at-pages.md"): tools.Briefing,
	} {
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
	notesSkillDir = filepath.Join("ai-skills", "from-kingo", "write-notes-for-next-session")
)

// realDir is fsx.RealDir, with a note for each link it replaced.
func realDir(root *os.Root, name string) (notes []string, err error) {
	links, err := fsx.RealDir(root, name, 0o755)
	for _, l := range links {
		notes = append(notes, l+" was a link. kingo made it a folder again; what the link pointed to is untouched.")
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
	return name + " was a link. kingo wrote its own file in its place; what the link pointed to is untouched."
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
		note = fmt.Sprintf("kingo writes AGENTS.md. The text that was in it is now in %s, where the agent reads it too.", filepath.ToSlash(keep))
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
		case strings.HasPrefix(p, "ai-briefing/from-kingo/"):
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
	b.WriteString(". kingo started you, inside a sandbox: you can read and change the files of this folder, and little else.\n\n## The folders\n\n")
	if c != nil {
		b.WriteString("- `course-material/`: what the course brings, such as workbooks, data and slides. Read it, but do not change it: kingo puts in each new version of the course. To change a file, copy it to another folder first.\n")
	}
	b.WriteString(`- ` + "`ai-briefing/`" + `: what you should know about this project. Read its files before you start.
- ` + "`ai-skills/`" + `: skills for this project.
- ` + "`ai-memory/`" + `: what you keep from session to session.
- ` + "`ai-sessions/`" + `: the conversations. Read them only when the student asks.
`)
	outside := "`from-kingo/`"
	if c != nil {
		b.WriteString("- `from-kingo/` holds what kingo and the course bring. kingo replaces it with each update. Put your own versions in `team/`.\n")
		b.WriteString("- `" + SavedDir + "/`: files the student had changed, kept there when kingo put in a new version of the course.\n")
		outside = "`course-material/`, " + outside
	} else {
		b.WriteString("- `from-kingo/` holds what kingo brings. kingo replaces it with each update. Put your own versions in `team/`.\n")
	}
	b.WriteString(`
kingo commits the student's files before and after each session. What kingo or you write (this file, ` + outside + `, ` + "`ai-memory/`" + `, ` + "`ai-sessions/`" + `) stays out of git.

## Briefing
`)
	// never empty: kingo's own look-at-pages.md is always there
	b.WriteString("\nIf their text is not in front of you yet, read these files:\n\n")
	for _, f := range briefing {
		b.WriteString(atLine(f))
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
	startMark = "# kingo: start"
	endMark   = "# kingo: end"
)

var ignored = []string{
	"AGENTS.md",
	"ai-briefing/from-kingo/",
	"ai-skills/from-kingo/",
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
	b.WriteString("# kingo writes the lines up to \"" + endMark + "\"; put your own lines outside them.\n")
	if c != nil {
		if len(c.Lines) > 0 {
			b.WriteString("# from the course " + c.Name + ":\n" + strings.Join(c.Lines, "\n") + "\n# kingo's own:\n")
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
		return "", fmt.Errorf("%s: %v. Put back the line kingo needs, or delete both, then start again", filepath.Join(root.Name(), ".gitignore"), err)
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
	for _, sub := range []string{"from-kingo", "team"} {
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
