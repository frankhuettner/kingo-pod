package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// Where a command shows up in the help (Skizze, "Befehle"): students see
// their few commands in "kingo help"; "kingo help all" adds the rest.
const (
	levelKey = "kingo-level"
	Student  = "student" // kingo help
	More     = "more"    // kingo help all
	Teacher  = "teacher" // kingo help all, own part
)

func level(c *cobra.Command) string {
	if l := c.Annotations[levelKey]; l != "" {
		return l
	}
	return More
}

// writeHelp prints kingo's own help page. It lists only commands that
// exist, so a student never reads about something that is not there.
func (a *App) writeHelp(w io.Writer, root *cobra.Command, all bool) {
	fmt.Fprintf(w, "kingo-pod %s · %s\n\n", version.Version, root.Short)

	var student, more, teacher []*cobra.Command
	for _, c := range root.Commands() {
		if c.Hidden || !c.IsAvailableCommand() && c.Name() != "help" {
			continue
		}
		switch level(c) {
		case Student:
			student = append(student, c)
		case Teacher:
			teacher = append(teacher, c)
		default:
			more = append(more, c)
		}
	}
	if kc, _, err := root.Find([]string{"kpc"}); err == nil && kc != root {
		// Frank, 4 Dec 2026: "hilfe und menu verständlich halten (kann kurz
		// sein wenn klar)"
		line(w, "kpc · kpo", "start Claude Code · OpenCode in your project")
		line(w, "kpcy · kpoy", "the same, but the agent asks no questions and can reach every port on this laptop")
		line(w, "kpcl · kpcyl", "Claude Code with your own Claude login instead of a key")
		line(w, "--read <folder>", "after kpc or kpo: the agent may also read this folder, for this start")
		line(w, "--write <folder>", "after kpc or kpo: the agent may also read and change this folder, for this start")
	}
	for _, c := range student {
		line(w, "kp "+c.Name(), c.Short)
	}
	if !all {
		fmt.Fprintln(w, "\nMore: kp help all")
		return
	}
	if len(more) > 0 {
		fmt.Fprintln(w, "\nMore:")
		for _, c := range more {
			line(w, "kp "+c.Name(), c.Short)
		}
	}
	a.writeCourseCommands(w)
	if len(teacher) > 0 {
		fmt.Fprintln(w, "\nFor teachers:")
		for _, c := range teacher {
			line(w, "kp "+c.Name(), c.Short)
		}
	}
	fmt.Fprintln(w)
	line(w, "kp --version", "kingo-pod's version, in one line")
}

func line(w io.Writer, name, what string) {
	fmt.Fprintf(w, "  %-18s %s\n", name, what)
}
