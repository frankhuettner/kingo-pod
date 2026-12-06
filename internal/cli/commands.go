package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// The commands a course brings for the students' terminal (Skizze, "Kurs
// machen": "Befehle des Kurses laufen mit den Rechten der Studierenden,
// nicht in der Sandbox; neue oder geänderte kommen nur mit kingo update";
// plan of step 4, part 4i). kingo mail runs the file the course names with
// sh: of the course of the project kingo picks, as kc does (its folder,
// else the one used last); kingo abp-fmba-2027 mail names the course.
// kingo's own commands come first. The files stay where kingo keeps the
// course, which the sandbox does not open: the agent cannot change what
// runs outside it.

// courseCall is a call of a course's command.
type courseCall struct {
	name    string
	cmd     course.Command
	course  *course.Course // as kingo keeps it
	project *project.Project
	args    []string
}

// courseOf is the course name as kingo keeps it; nil if it has none.
func (a *App) courseOf(name string) *course.Course {
	c, err := course.Installed(a.Places.Courses(), name)
	if err != nil {
		return nil
	}
	return c
}

// courseHere is the course of the project kingo picks (pick), and the
// project; nil if there is none.
func (a *App) courseHere(l *project.List) (*course.Course, *project.Project) {
	p, _ := a.pick(l, a.cwd())
	if p == nil || p.Course == "" {
		return nil, nil
	}
	return a.courseOf(p.Course), p
}

// findCall is the course's command that args call, if they call none of
// kingo's own (root): args[0] of the course of the project kingo picks,
// else args[1] of the course args[0]. nil and no error: args call none.
func (a *App) findCall(root *cobra.Command, args []string) (*courseCall, error) {
	if len(args) == 0 || args[0] == "" || args[0][0] < 'a' || args[0][0] > 'z' || slices.Contains(course.KingoCommands, args[0]) {
		return nil, nil // such as completion, which each new terminal runs, and which cobra adds only later
	}
	if c, _, err := root.Find(args); err == nil && c != root {
		return nil, nil
	}
	l, err := a.loadProjects()
	if err != nil {
		return nil, nil // kingo says it does not know the command
	}
	if c, p := a.courseHere(l); c != nil {
		if cmd, ok := c.Commands[args[0]]; ok {
			return &courseCall{name: args[0], cmd: cmd, course: c, project: p, args: args[1:]}, nil
		}
	}
	if course.CheckName(args[0]) == nil {
		if c := a.courseOf(args[0]); c != nil {
			return a.callOf(l, c, args[1:])
		}
	}
	seen := map[string]bool{}
	for _, p := range l.Projects {
		if p.Course == "" || seen[p.Course] {
			continue
		}
		seen[p.Course] = true
		if c := a.courseOf(p.Course); c != nil && c.Commands[args[0]].Run != "" {
			return nil, fmt.Errorf("kp %s is a command of the course %s. Run it in the folder of its project, %s, or run: kp %s %s",
				args[0], p.Course, a.short(p.Dir), p.Course, args[0])
		}
	}
	return nil, nil
}

// callOf is the call of the command rest[0] of the course c.
func (a *App) callOf(l *project.List, c *course.Course, rest []string) (*courseCall, error) {
	p := l.ByCourse(c.Name)
	names := slices.Sorted(maps.Keys(c.Commands))
	switch {
	case !c.HasCommands():
		return nil, usageError{fmt.Sprintf("the course %s has no commands of its own. kp help shows the commands of kingo-pod", c.Name)}
	case p == nil:
		addr := "<its address>"
		if in := a.installed(c.Name); in != nil && in.Address != "" {
			addr = quoteArg(in.Address)
		}
		return nil, fmt.Errorf("the course %s has no project now, and its commands need one. Make one with: kp install %s", c.Name, addr)
	case len(rest) == 0:
		return nil, usageError{fmt.Sprintf("kp %s needs one of its commands: %s", c.Name, strings.Join(names, ", "))}
	}
	cmd, ok := c.Commands[rest[0]]
	if !ok {
		return nil, usageError{fmt.Sprintf("the course %s has no command %s. Its commands are: %s", c.Name, rest[0], strings.Join(names, ", "))}
	}
	return &courseCall{name: rest[0], cmd: cmd, course: c, project: p, args: rest[1:]}, nil
}

// runCall runs the course's command with sh: with the student's rights,
// outside the sandbox, in the folder the student is in. Its exit code is
// kingo's.
func (a *App) runCall(call *courseCall) error {
	file := filepath.Join(call.course.Dir, filepath.FromSlash(call.cmd.Run))
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("the course %s lacks the file %s, which kp %s runs. Tell your teacher", call.project.Course, call.cmd.Run, call.name)
	}
	dir := cmp.Or(a.cwd(), call.project.Dir)
	argv := append([]string{"sh", file}, call.args...)
	if a.DryRun() {
		fmt.Fprintf(a.Out, "dry run: kingo-pod would run %s in %s\n", strings.Join(argv, " "), dir)
		return nil
	}
	code, err := a.Spawn(dir, "/bin/sh", argv, a.callEnv(call))
	if err != nil {
		return fmt.Errorf("kingo-pod could not run kp %s: %w", call.name, err)
	}
	a.Log.Info("course command", "course", call.project.Course, "command", call.name, "exit", code)
	if code != 0 {
		return exitCode(code)
	}
	return nil
}

// callEnv is the environment of a course's command: the student's, and
// its course, its project, the addresses of the course's apps, and what the
// agents get for the apps, under the same names (LANGFLOW_API_KEY …; part
// 7j): a test bench of the course runs with the student's rights, which
// may read these keys anyway, and needs not know where kingo-pod keeps them.
func (a *App) callEnv(call *courseCall) []string {
	set := [][2]string{
		{"KINGO_COURSE", call.project.Course},
		{"KINGO_COURSE_VERSION", call.course.Version},
		{"KINGO_PROJECT", call.project.Dir},
	}
	if s := call.course.Spec; s.HasApps() {
		c := specApps(call.project.Course, &s)
		for _, app := range c.Apps() {
			// a shell reads no "-" in a name: KINGO_JUPYTER_MCP_URL
			key := "KINGO_" + strings.ToUpper(strings.ReplaceAll(app.Name, "-", "_"))
			switch {
			case app.Port == 0: // no address
			case app.Name == "postgres":
				set = append(set, [2]string{key + "_URL", fmt.Sprintf("postgresql://127.0.0.1:%d/classroom", c.HostPort(app))})
			default:
				set = append(set, [2]string{key + "_URL", fmt.Sprintf("http://127.0.0.1:%d", c.HostPort(app))})
			}
			set = append(set, [2]string{key + "_CONTAINER", c.Container(app.Name)})
		}
		if access, ok := a.appAccess(c); ok {
			for _, k := range slices.Sorted(maps.Keys(access.Env)) {
				set = append(set, [2]string{k, access.Env[k]})
			}
		}
		if a.FindPodman != nil {
			if path, err := a.FindPodman(); err == nil {
				set = append(set, [2]string{"KINGO_PODMAN", path})
			}
		}
	}
	var env []string
	if a.Environ != nil {
		env = slices.Clone(a.Environ())
	}
	// the way to PostgreSQL is the agent's, whole: a PGSERVICE or
	// PGHOSTADDR of the student's would lead elsewhere
	ownPG := slices.ContainsFunc(set, func(s [2]string) bool { return s[0] == "PGHOST" })
	env = slices.DeleteFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return ownPG && strings.HasPrefix(name, "PG") || slices.ContainsFunc(set, func(s [2]string) bool { return s[0] == name })
	})
	for _, s := range set {
		env = append(env, s[0]+"="+s[1])
	}
	return env
}

// writeCourseCommands lists the commands of the course here, for kingo
// help all.
func (a *App) writeCourseCommands(w io.Writer) {
	l, err := a.loadProjects()
	if err != nil {
		return
	}
	c, p := a.courseHere(l)
	if c == nil || !c.HasCommands() {
		return
	}
	fmt.Fprintf(w, "\nFrom the course %s:\n", p.Course)
	for _, name := range slices.Sorted(maps.Keys(c.Commands)) {
		line(w, "kp "+name, c.Commands[name].About)
	}
}

// writeCallHelp is kingo help for a course's command.
func (a *App) writeCallHelp(w io.Writer, call *courseCall) {
	fmt.Fprintf(w, "kp %s: %s\n\nA command of the course %s (%s). kingo-pod runs it with sh, with your rights,\noutside the sandbox.\n",
		call.name, call.cmd.About, call.project.Course, call.cmd.Run)
}

// completeCourseCommands are the commands of the course here, for Tab.
func (a *App) completeCourseCommands(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	l, err := a.loadProjects()
	if len(args) > 0 || err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	if c, _ := a.courseHere(l); c != nil {
		for _, name := range slices.Sorted(maps.Keys(c.Commands)) {
			out = append(out, name+"\t"+c.Commands[name].About)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// commandNews says which of the course's commands are new or changed in
// the version in newDir (spec new) since the one in oldDir (spec old):
// name → "new" or "changed". A command changed when it runs another file
// or its file changed, and every command changed when another file in
// commands/ changed, which each may use (not the file of a command that
// went). None without an old version
// (oldDir ""): kingo install shows all.
func commandNews(old course.Spec, oldDir string, new course.Spec, newDir string) (map[string]string, error) {
	out := map[string]string{}
	if oldDir == "" || !new.HasCommands() {
		return out, nil
	}
	was, err := commandFiles(oldDir)
	if err != nil {
		return nil, err
	}
	now, err := commandFiles(newDir)
	if err != nil {
		return nil, err
	}
	runs, ran := map[string]bool{}, map[string]bool{}
	for _, c := range new.Commands {
		runs[c.Run] = true
	}
	for _, c := range old.Commands {
		ran[c.Run] = true
	}
	helpers := false // another file changed, not just one that went with its command
	for _, f := range slices.Concat(slices.Collect(maps.Keys(was)), slices.Collect(maps.Keys(now))) {
		if was[f] != now[f] && !runs[f] && !(now[f] == "" && ran[f]) {
			helpers = true
		}
	}
	for name, c := range new.Commands {
		prev, ok := old.Commands[name]
		switch {
		case !ok:
			out[name] = "new"
		case helpers || prev.Run != c.Run || was[c.Run] != now[c.Run]:
			out[name] = "changed"
		}
	}
	return out, nil
}

// commandFiles are the files in commands/ of the course in dir: path →
// SHA-256.
func commandFiles(dir string) (map[string]string, error) {
	out := map[string]string{}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), course.CommandsFolder, func(p string, d fs.DirEntry, err error) error {
		switch {
		case p == course.CommandsFolder && errors.Is(err, fs.ErrNotExist):
			return fs.SkipAll // a course without commands
		case err != nil || !d.Type().IsRegular():
			return err
		}
		sum, _, err := fsx.HashIn(root, p)
		out[p] = sum
		return err
	})
	return out, err
}

// commandsChange is why a version with new or changed commands waits for
// kingo update; "" if it brings none.
func commandsChange(news map[string]string) errApps {
	var added, changed []string
	for _, name := range slices.Sorted(maps.Keys(news)) {
		if news[name] == "new" {
			added = append(added, "kp "+name)
		} else {
			changed = append(changed, "kp "+name)
		}
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "brings "+commandWord(len(added))+" "+strings.Join(added, " and "))
	}
	if len(changed) > 0 {
		parts = append(parts, "changes "+commandWord(len(changed))+" "+strings.Join(changed, " and "))
	}
	if len(parts) == 0 {
		return ""
	}
	return errApps("it " + strings.Join(parts, " and "))
}

func commandWord(n int) string {
	if n == 1 {
		return "the command"
	}
	return "the commands"
}

// sayCommands shows the course's commands at kingo install and update: all
// of them for a new course (first), else only when some are new or changed
// (news), with a word for those.
func (a *App) sayCommands(spec *course.Spec, first bool, news map[string]string) {
	if !spec.HasCommands() || !first && len(news) == 0 {
		return
	}
	fmt.Fprintln(a.Out, "  It brings commands for your terminal, which run with your rights, outside the sandbox:")
	for _, name := range slices.Sorted(maps.Keys(spec.Commands)) {
		about := spec.Commands[name].About
		if n := news[name]; n != "" {
			about += " (" + n + ")"
		}
		fmt.Fprintf(a.Out, "    %-18s %s\n", "kp "+name, about)
	}
}
