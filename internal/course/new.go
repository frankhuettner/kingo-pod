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

// The starter names kingo-pod's model, GLM 5.3 Flash, as agent.ModelName
// does; the course package does not import agent, and a test in cli keeps
// the two the same.

// starter is what kingo course new writes: a kingo-course.toml whose notes
// explain each part, and one example in each folder (plan of step 3, 3a).
// "NAME" stands for the course's name.
var starter = map[string]string{
	SpecFile: `# This file describes the course NAME for kingo-pod. The name of the course
# is the name of this folder.
# Lines that start with # are notes for you. kingo-pod skips them.

# Students see the title when they install the course, and in kp status.
title = "NAME"

# Raise the version before each new package for your students. For example,
# go from 1.0.0 to 1.0.1 for a fix, and to 1.1.0 for new material.
version = "1.0.0"

# Write one sentence on what is new in this version. kingo-pod shows it to
# the students when the version arrives.
changes = "First version."

# Only a course with apps ([apps] at the end) needs port-offset. It moves
# the ports of the apps, so that two courses never take the same ones.
# kingo-pod took the year in the name of the course, or else this year, and
# added the place of the first letter in the alphabet.
# Langflow then answers on 7860 + OFFSET = LANGFLOWPORT.
# port-offset = OFFSET

# These are the keys the course needs. kingo-pod asks each student once for
# each key, checks the key, and keeps it on the laptop, outside the project.
# for says who uses the key: "agents" (Claude Code, OpenCode), "langflow"
# or "n8n".
# The agents never see the key itself. Langflow gets it as a global
# variable named like the kind of the key, for example "openrouter", and
# n8n as a credential named like its provider, "OpenRouter (your key)". A
# flow or a workflow can read the key there.
# With the OpenRouter key, the agents take GLM 5.3 Flash. To give them
# another model, name it by its ID on openrouter.ai/models, with how many
# tokens it holds (its context there); kp course build checks both:
#   openrouter = { for = ["agents"], model = "openai/gpt-oss-20b", context = 131072 }
[keys]
openrouter = { for = ["agents"] }

# kingo-pod adds these lines to the .gitignore of each project, so that git
# skips these files, for example big data files: lines = ["data/raw/"]
# kingo-pod does not take a line that starts with !.
[gitignore]
lines = []

# These are the apps that kingo-pod runs for the course, in Podman on each
# laptop, with their own data. PostgreSQL always comes along. The others:
#   APPLIST
# Students need Podman for the apps. To give the course apps, take out the
# # in front of the three lines, and in front of port-offset above.
# from names the app versions that kingo-pod SET runs. A newer kingo-pod
# keeps these versions until you change from.
# [apps]
# on = ["n8n", "langflow"]
# from = "SET"
# Some apps come in variants, with other packages. To choose one, add a
# line to [apps], for example: variants = { jupyter = "ml" }
VARIANTLIST
# [reset] says what kp undo offers to start anew, at "the beginning": the
# apps, and course-data, which means the tables of course-data/. Without
# [reset], kp undo offers all the parts that the course has. "everything" is
# always there.
# [reset]
# parts = ["n8n", "langflow", "course-data"]

# The tables of the course go into the database classroom. Put .sql files
# into course-data/, and kingo-pod runs them in the order of their names.
# Put .csv files there too, each named like its table: mails.csv goes into
# the table mails, and mail.inbox.csv goes into mail.inbox. The first line
# of a .csv file names the columns. kingo-pod loads the files when the apps
# start for the first time.

# Workflows and flows for the apps go into app-templates/n8n/ and
# app-templates/langflow/. Put them there as .json files, the way the APIs
# of the apps give them. kp projects pack writes them that way. kingo-pod
# puts them into the apps at their next start, with their IDs. A new version
# of the course replaces a copy that the student did not change. Next to a
# copy that the student changed, kingo-pod puts the new one, as
# "… (course v2.0.0)".

# Commands for the students' terminal go into [commands]. kp check runs
# commands/check.sh with sh, with the student's rights and outside the
# sandbox, in the folder the student is in. The command gets KINGO_COURSE,
# KINGO_PROJECT (the project's folder) and, with apps, their addresses, such
# as KINGO_N8N_URL. Once the apps ran, it also gets what the agents get for
# them, such as LANGFLOW_BASE_URL and LANGFLOW_API_KEY. A new or changed
# command waits for kp update, which shows it first.
# [commands]
# check = { run = "commands/check.sh", about = "check your answers" }
`,

	"course-material/welcome.md": `# Welcome to NAME

<!-- For you, the teacher: put in course-material/ what your students read
and use, such as workbooks, data and slides. kingo-pod copies the folder into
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
AI. kingo-pod copies ai-briefing/ into each student's project as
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
step. Each skill is a folder with a SKILL.md like this one. kingo-pod copies
ai-skills/ into each student's project as ai-skills/from-kingo-pod/. -->
`,
}

// appList are the apps a course can name, as on takes them: "n8n",
// "langflow", "qdrant".
func appList() string {
	var quoted []string
	for _, name := range apps.Choosable(apps.Latest()) {
		quoted = append(quoted, strconv.Quote(name))
	}
	return strings.Join(quoted, ", ")
}

// variantList are the variants of the apps of the latest set, one comment
// line each: "#   jupyter = "ml": with TensorFlow, …".
func variantList() string {
	var out strings.Builder
	for _, name := range apps.Choosable(apps.Latest()) {
		a, _ := apps.Lookup(name)
		for _, v := range apps.VariantsOf(apps.Latest(), name) {
			fmt.Fprintf(&out, "#   %s = %q: %s\n", name, v, a.Variants[v].About)
		}
	}
	return out.String()
}

// Starter is what kingo course new writes for the course name in the
// year: file → text.
func Starter(name string, year int) map[string]string {
	offset := apps.OffsetFor(name, year)
	langflow, _ := apps.Lookup("langflow")
	fill := strings.NewReplacer("NAME", name, "LANGFLOWPORT", strconv.Itoa(langflow.Port+offset),
		"OFFSET", strconv.Itoa(offset), "SET", apps.Latest(), "APPLIST", appList(), "VARIANTLIST", variantList())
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
			return fmt.Errorf("%s is a file. kp course new makes a new folder, so name another one", dir)
		}
		return err
	case len(entries) > 0:
		return fmt.Errorf("%s is not empty. kp course new only makes a new folder, so that your files stay safe. Name another folder", dir)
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
