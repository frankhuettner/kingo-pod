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
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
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

// ReadID is the project ID in the first line of dir/AGENTS.md, or "".
func ReadID(dir string) string {
	f, err := os.Open(filepath.Join(dir, "AGENTS.md"))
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

// Ensure puts kingo's files into a project folder: when it becomes a
// project, and again at each start of an agent, so that new briefing files
// and skills are found. lastSum is the SHA-256 of the AGENTS.md kingo wrote
// last; Ensure returns the new one, and what the student should know.
func Ensure(dir, id, lastSum string, now time.Time) (sum string, notes []string, err error) {
	for _, f := range folders {
		if err := os.MkdirAll(filepath.Join(dir, f), 0o755); err != nil {
			return "", nil, err
		}
	}
	if err := writeIfChanged(filepath.Join(dir, "ai-skills", "from-kingo", "write-notes-for-next-session", "SKILL.md"), notesSkill); err != nil {
		return "", nil, err
	}
	notesPath := filepath.Join(dir, NotesFile)
	if _, err := os.Lstat(notesPath); errors.Is(err, fs.ErrNotExist) {
		// what an agent does with a missing file the docs do not say (Runde 9)
		if err := fsx.WriteFile(notesPath, []byte("No notes yet.\n"), 0o644, 0o755); err != nil {
			return "", nil, err
		}
	}
	if err := writeGitignore(dir); err != nil {
		return "", nil, err
	}
	sum, note, err := writeAgentsMD(dir, id, lastSum, now)
	if err != nil {
		return "", nil, err
	}
	if note != "" {
		notes = append(notes, note)
	}
	return sum, notes, linkSkills(dir)
}

func writeIfChanged(path, content string) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return nil
	}
	return fsx.WriteFile(path, []byte(content), 0o644, 0o755)
}

func sha(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// writeAgentsMD writes AGENTS.md, the entry for both agents (Skizze:
// "CLAUDE.md fällt weg"). An AGENTS.md kingo did not write, or one changed
// since, moves into ai-briefing/team/, where the agent still reads it.
func writeAgentsMD(dir, id, lastSum string, now time.Time) (string, string, error) {
	path := filepath.Join(dir, "AGENTS.md")
	text := agentsMD(id, Briefing(dir))
	old, err := os.ReadFile(path)
	switch {
	case err == nil && string(old) == text:
		return sha(old), "", nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", "", err
	}
	note := ""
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
		if err := fsx.WriteFile(filepath.Join(dir, keep), []byte(body), 0o644, 0o755); err != nil {
			return "", "", err
		}
		note = fmt.Sprintf("kingo writes AGENTS.md. The text that was in it is now in %s, where the agent reads it too.", keep)
		text = agentsMD(id, Briefing(dir))
	}
	if err := fsx.WriteFile(path, []byte(text), 0o644, 0o755); err != nil {
		return "", "", err
	}
	return sha([]byte(text)), note, nil
}

// Briefing lists the Markdown files in ai-briefing/, by path from the
// project: kingo's first, then the team's, then other folders.
func Briefing(dir string) []string {
	root := filepath.Join(dir, "ai-briefing")
	var out []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if path != root && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.Count(strings.TrimPrefix(path, root), string(filepath.Separator)) > 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(name), ".md") && len(out) < 100 {
			rel, _ := filepath.Rel(dir, path)
			out = append(out, filepath.ToSlash(rel))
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
// them under instructions in OpenCode's config too.
func agentsMD(id string, briefing []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n# This project\n\n", Header(id))
	b.WriteString(`You work with a student in this folder. kingo started you, inside a sandbox: you can read and change the files of this folder, and little else.

## The folders

- ` + "`ai-briefing/`" + `: what you should know about this project. Read its files before you start.
- ` + "`ai-skills/`" + `: skills for this project.
- ` + "`ai-memory/`" + `: what you keep from session to session.
- ` + "`ai-sessions/`" + `: the conversations. Read them only when the student asks.
- ` + "`from-kingo/`" + ` holds what kingo brings. kingo replaces it with each update. Put your own versions in ` + "`team/`" + `.

kingo commits the student's files before and after each session. What kingo or you write (this file, ` + "`from-kingo/`" + `, ` + "`ai-memory/`" + `, ` + "`ai-sessions/`" + `) stays out of git.

## Briefing
`)
	if len(briefing) == 0 {
		b.WriteString("\nThere are no briefing files yet.\n")
	} else {
		b.WriteString("\nIf their text is not in front of you yet, read these files:\n\n")
		for _, f := range briefing {
			b.WriteString(atLine(f))
		}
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
}

func gitignoreBlock() string {
	return startMark + "\n# kingo writes the lines up to \"" + endMark + "\"; put your own lines outside them.\n" +
		strings.Join(ignored, "\n") + "\n" + endMark + "\n"
}

// withBlock is the .gitignore with kingo's block in it: the old block
// replaced, or a new one at the end. A mark without its partner is an
// error: kingo does not guess where its block ends.
func withBlock(old string) (string, error) {
	lines := strings.SplitAfter(old, "\n")
	start, end := -1, -1
	for i, l := range lines {
		switch strings.TrimSpace(l) {
		case startMark:
			if start >= 0 {
				return "", fmt.Errorf("it has %q twice", startMark)
			}
			start = i
		case endMark:
			if end >= 0 {
				return "", fmt.Errorf("it has %q twice", endMark)
			}
			end = i
		}
	}
	switch {
	case start < 0 && end < 0:
		if old != "" && !strings.HasSuffix(old, "\n") {
			old += "\n"
		}
		if old != "" && !strings.HasSuffix(old, "\n\n") {
			old += "\n"
		}
		return old + gitignoreBlock(), nil
	case start < 0 || end < 0 || end < start:
		return "", fmt.Errorf("it has %q without %q after it", startMark, endMark)
	}
	return strings.Join(lines[:start], "") + gitignoreBlock() + strings.Join(lines[end+1:], ""), nil
}

func writeGitignore(dir string) error {
	path := filepath.Join(dir, ".gitignore")
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text, err := withBlock(string(old))
	if err != nil {
		return fmt.Errorf("%s: %v. Put back the line kingo needs, or delete both, then start again", path, err)
	}
	if text == string(old) {
		return nil
	}
	return fsx.WriteFile(path, []byte(text), 0o644, 0o755)
}

// linkSkills makes a link in .claude/skills/ for each skill in ai-skills/,
// where Claude Code looks for a project's skills; a skill in team/ wins over
// one of the same name in from-kingo/. The links are relative, so they hold
// when the folder moves. kingo removes only links it made (into
// ai-skills/); a skill the student put into .claude/skills/ stays and wins.
// OpenCode reads ai-skills/ itself (agent: "skills" in its config).
func linkSkills(dir string) error {
	want := map[string]string{}
	for _, sub := range []string{"from-kingo", "team"} {
		entries, _ := os.ReadDir(filepath.Join(dir, "ai-skills", sub))
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, "ai-skills", sub, name, "SKILL.md")); err == nil {
				want[name] = filepath.Join("..", "..", "ai-skills", sub, name)
			}
		}
	}
	skills := filepath.Join(dir, ".claude", "skills")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		return err
	}
	mine := filepath.Join("..", "..", "ai-skills") + string(filepath.Separator)
	entries, err := os.ReadDir(skills)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(skills, e.Name())
		target, err := os.Readlink(path)
		if err != nil || !strings.HasPrefix(target, mine) {
			delete(want, e.Name()) // the student's own
			continue
		}
		if want[e.Name()] == target {
			delete(want, e.Name())
			continue
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	for name, target := range want {
		if err := os.Symlink(target, filepath.Join(skills, name)); err != nil {
			return err
		}
	}
	return nil
}
