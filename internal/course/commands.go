package course

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// The course's commands for the students' terminal (Skizze, "Kurs machen":
// "Befehle des Kurses laufen mit den Rechten der Studierenden, nicht in
// der Sandbox; neue oder geänderte kommen nur mit kingo update"; plan of
// step 4, part 4i). [commands] names each, with the file in commands/ that
// kingo runs with sh: kingo mail runs commands/mail.sh.

// CommandsFolder holds the files of the course's commands. It stays out of
// the project, where the agent writes: a command runs outside the sandbox.
const CommandsFolder = "commands"

// MaxCommands is the most commands a course may have.
const MaxCommands = 20

// Command is one of the course's commands.
type Command struct {
	Run   string `toml:"run"`   // its file in commands/, which kingo runs with sh
	About string `toml:"about"` // one line on what it does, for kingo help all
}

// KingoCommands are the names of kingo's own commands, and of those the
// Skizze plans: no command of a course may have one, since kingo's own
// come first (a test of the command line keeps the list complete).
var KingoCommands = []string{
	"apps", "backup", "completion", "course", "doctor", "down", "help", "install",
	"kpc", "kpcl", "kpcy", "kpcyl", "keys", "kpo", "kpol", "kpoy", "kpoyl", "listen-check", "login", "logs", "mailbox",
	"projects", "right-click", "sandbox-exec", "setup", "status", "undo", "uninstall",
	"up", "update", "version",
}

// CheckCommandName says whether name can be the name of a course's
// command: a to z, 0 to 9 and -, from a letter to a letter or digit, at
// most 20 characters, and none of kingo's own.
func CheckCommandName(name string) error {
	ok := len(name) >= 2 && len(name) <= 20 && name[0] >= 'a' && name[0] <= 'z' && name[len(name)-1] != '-'
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			ok = false
		}
	}
	switch {
	case !ok:
		return fmt.Errorf("%q cannot be the name of a command. A name has 2 to 20 characters: a to z, 0 to 9 and -. It starts with a letter. An example is check", name)
	case slices.Contains(KingoCommands, name):
		return fmt.Errorf("%q is a command of kingo-pod itself: kp %s. Name your command another way", name, name)
	}
	return nil
}

// checkCommands checks [commands]: names, files in commands/, lines.
func checkCommands(s Spec, lines lineMap) error {
	fail := lines.fail
	if len(s.Commands) > MaxCommands {
		return fail(fmt.Sprintf("[commands] names more than %d commands. A course may have at most %d", MaxCommands, MaxCommands), "commands")
	}
	for _, name := range slices.Sorted(maps.Keys(s.Commands)) {
		c := s.Commands[name]
		if err := CheckCommandName(name); err != nil {
			return fail(err.Error(), "commands", name)
		}
		if c.Run == "" {
			return fail(fmt.Sprintf(`say which file the command %s runs, for example %s = { run = "%s/%s.sh", about = "…" }`, name, name, CommandsFolder, name), "commands", name)
		}
		if !strings.HasPrefix(c.Run, CommandsFolder+"/") || path.Clean(c.Run) != c.Run || checkPath(c.Run, false) != "" {
			return fail(fmt.Sprintf(`the command %s runs %q, but run must name a file in %s/, such as "%s/%s.sh"`, name, c.Run, CommandsFolder, CommandsFolder, name), "commands", name, "run")
		}
		if err := CheckText(c.About, 80); err != nil {
			return fail(fmt.Sprintf("the about line of the command %s %v. Write one line on what the command does. kp help all shows it", name, err), "commands", name, "about")
		}
	}
	return nil
}

// HasCommands reports whether the course has commands.
func (s Spec) HasCommands() bool { return len(s.Commands) > 0 }
