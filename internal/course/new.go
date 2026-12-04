package course

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// starter is what kingo course new writes: a kingo-course.toml whose notes
// explain each part, and one example in each folder (plan of step 3, 3a).
// "NAME" stands for the course's name.
var starter = map[string]string{
	SpecFile: `# The course NAME, for kingo pod. Its name is the name of this folder.
# Lines that start with # are notes for you; kingo pod skips them.

# What students see when they install the course, and in kp status.
title = "NAME"

# Raise the version before each new file for your students:
# 1.0.0, then 1.0.1 for a fix, 1.1.0 for new material.
version = "1.0.0"

# One sentence on what is new in this version. kingo pod shows it to the
# students when the version arrives.
changes = "First version."

# Only for a course with apps ([apps] at the end): moves the apps' ports,
# so that two courses never take the same ones. kingo pod took the year in the
# name, else this year, plus the place of the first letter in the alphabet.
# Langflow then answers on 7860 + OFFSET = LANGFLOWPORT.
# port-offset = OFFSET

# The keys the course needs. kingo pod asks each student once, checks the key,
# and keeps it on the laptop, outside the project.
# for: who uses the key: "agents" (Claude Code, OpenCode), "langflow", "n8n".
# The agents never see the key itself. Langflow gets it as a global
# variable, n8n as a credential, each named like the kind ("openrouter");
# there, a flow or a workflow can read it.
[keys]
openrouter = { for = ["agents"] }

# Lines that kingo pod adds to each project's .gitignore, so that git skips
# these files, for example big data files: lines = ["data/raw/"]
# kingo pod does not take a line that starts with !.
[gitignore]
lines = []

# The apps kingo pod runs for the course, in Podman on each laptop, with their
# own data: "n8n" and "langflow"; PostgreSQL always comes along. Students
# need Podman for them. To give the course apps, take out the # in front of
# the three lines, and in front of port-offset above.
# from: the app versions as kingo pod SET runs them. A newer kingo pod keeps them
# until you change from.
# [apps]
# on = ["n8n", "langflow"]
# from = "SET"

# What kp undo offers to start anew, at "the beginning": n8n, langflow,
# and course-data, the tables of course-data/. Without [reset], all the
# course has; "everything" is always there.
# [reset]
# parts = ["n8n", "langflow", "course-data"]

# The course's tables for the database classroom: put .sql files into
# course-data/ (kingo pod runs them by name), and .csv files named like their
# table (mails.csv goes into mails, mail.inbox.csv into mail.inbox; the
# first line names the columns). kingo pod loads them at the apps' first start.

# Workflows and flows for the apps: put them into app-templates/n8n/ and
# app-templates/langflow/, as .json files the way the apps' APIs give them
# (kp projects pack writes them so). kingo pod puts them in at the apps' next
# start, with their IDs; a new version replaces a copy the student did not
# change, else it comes beside it as "… (course v2.0.0)".

# Commands for the students' terminal: kingo pod mail runs commands/mail.sh
# with sh, with the student's rights and outside the sandbox, in the folder
# the student is in. It gets KINGO_COURSE, KINGO_PROJECT (the project's
# folder) and, with apps, their addresses, such as KINGO_N8N_URL. A new or
# changed command waits for kp update, which shows it first.
# [commands]
# mail = { run = "commands/mail.sh", about = "check the course mailbox" }
`,

	"course-material/welcome.md": `# Welcome to NAME

<!-- For you, the teacher: put in course-material/ what your students read
and use, such as workbooks, data and slides. kingo pod copies the folder into
each student's project as course-material/, read only. Replace this file
with your own. -->
`,

	"ai-briefing/about-the-course.md": `# About the course NAME

The student works on this project for the course NAME. The folder
course-material/ holds what the teacher gave the class, such as workbooks,
data and slides. Before you answer a question about the course, read the
part of course-material/ that fits, and name the file you used.

<!-- For you, the teacher: write here what the AI should know about your
course, such as its goal, the tools the class uses and your rules for the
AI. kingo pod copies ai-briefing/ into each student's project as
ai-briefing/from-kingo-pod/, and the AI reads it at the start of each session. -->
`,

	"ai-skills/find-in-course-material/SKILL.md": `---
name: find-in-course-material
description: Use when the student asks about the course, a workbook step or an assignment. Finds the answer in course-material/ and names the file.
---

# Find it in the course material

1. Look in course-material/ for the files that fit the question: their names first, then their text.
2. Answer from those files, and name each file you used.
3. If course-material/ does not answer the question, say so, and suggest that the student asks the teacher.

<!-- For you, the teacher: a skill tells the AI how to do one task, step by
step. Each skill is a folder with a SKILL.md like this one. kingo pod copies
ai-skills/ into each student's project as ai-skills/from-kingo-pod/. -->
`,
}

// Starter is what kingo course new writes for the course name in the
// year: file → text.
func Starter(name string, year int) map[string]string {
	offset := apps.OffsetFor(name, year)
	langflow, _ := apps.Lookup("langflow")
	fill := strings.NewReplacer("NAME", name, "LANGFLOWPORT", strconv.Itoa(langflow.Port+offset),
		"OFFSET", strconv.Itoa(offset), "SET", apps.Latest())
	out := make(map[string]string, len(starter))
	for file, text := range starter {
		out[file] = fill.Replace(text)
	}
	return out
}

// New makes the course folder dir and writes the starter into it; year is
// this year. dir must be missing or empty, so that New never writes over a
// teacher's work.
func New(dir string, year int) error {
	if err := CheckName(filepath.Base(dir)); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		if fi, serr := os.Stat(dir); serr == nil && !fi.IsDir() {
			return fmt.Errorf("%s is a file. kp course new makes a new folder: name another one", dir)
		}
		return err
	case len(entries) > 0:
		return fmt.Errorf("%s is not empty. kp course new makes a new folder, to keep your files safe: name another one", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	files := Starter(filepath.Base(dir), year)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := fsx.WriteFileIn(root, name, []byte(files[name]), 0o644, 0o755); err != nil {
			return err
		}
	}
	return nil
}
