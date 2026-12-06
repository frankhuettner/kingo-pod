package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// The apps of a course: PostgreSQL, n8n and Langflow in Podman (plan of
// step 4, part 4a). kingo up, down and logs are in kingo help all; kc
// starts the apps itself (part 4d).
func (a *App) appsCmds() []*cobra.Command {
	up := &cobra.Command{
		Use:   "up [<folder>]",
		Short: "start the apps of your course, such as n8n and Langflow",
		Long: "Starts the apps of the course of a project: the one in the folder you name, else\n" +
			"the one whose folder you are in, else the one you used last. The first time,\n" +
			"kingo-pod gets them; that takes a while.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.appsUp(c.Context(), firstArg(args))
		},
	}
	down := &cobra.Command{
		Use:   "down",
		Short: "stop the apps of your course; their data stays",
		Args:  cobra.NoArgs,
		RunE:  func(c *cobra.Command, _ []string) error { return a.appsDown(c.Context()) },
	}
	logs := &cobra.Command{
		Use:   "logs [<app>]",
		Short: "show what the apps of your course wrote last",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.appsLogs(c.Context(), args)
		},
	}
	menu := &cobra.Command{
		Use:         "apps [<folder>]",
		Short:       "the apps of your course: addresses, n8n login, restart",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{levelKey: Student},
		RunE: func(c *cobra.Command, args []string) error {
			return a.appsMenu(c.Context(), firstArg(args))
		},
	}
	return []*cobra.Command{menu, up, down, logs}
}

// agentApps is the way to the apps of p's course for the agent, once kingo
// up has set them up; nil before, and for a project without apps.
func (a *App) agentApps(p *project.Project) *agent.Apps {
	c, err := a.projectApps(p)
	if err != nil {
		return nil
	}
	access, ok := a.appAccess(c)
	if !ok {
		return nil
	}
	out := &agent.Apps{Env: access.Env, Ports: access.Ports}
	for name, m := range access.MCP {
		if out.MCP == nil {
			out.MCP = map[string]agent.MCP{}
		}
		out.MCP[name] = agent.MCP{URL: m.URL, TokenVar: m.TokenVar}
	}
	return out
}

// appAccess is the agents' way to the apps of c: their addresses and keys
// (N8N_API_KEY, LANGFLOW_API_KEY, PGPASSWORD …), once kingo up has set the
// apps up; ok is false before.
func (a *App) appAccess(c apps.Course) (access apps.Access, ok bool) {
	sec, err := apps.LoadSecrets(a.Places.AppsSecrets(c.Name))
	if err != nil || sec.Postgres.Agent == "" {
		return apps.Access{}, false
	}
	return apps.AgentAccess(c, sec), true
}

// stateWords say an app's state as the student reads it.
var stateWords = map[string]string{"runs": "runs", "starting": "starting …", "stopped": "stopped", "not made yet": "not started yet"}

// appLine is an app with its address and its state.
func appLine(s apps.AppState) string {
	where := fmt.Sprintf("http://localhost:%d", s.Port)
	switch {
	case s.Port == 0: // n8n's runners: no address
		where = ""
	case s.Health == "":
		where = fmt.Sprintf("localhost:%d", s.Port)
	}
	return fmt.Sprintf("%-*s %-23s %s", labelWidth, s.Label, where, stateWords[s.State])
}

// labelWidth is the width of the longest label of an app, for appLine.
var labelWidth = func() int {
	n := 0
	for _, name := range apps.All() {
		a, _ := apps.Lookup(name)
		n = max(n, len(a.Label))
	}
	return n
}()

// appsMenu shows the course's apps; in a terminal, what to do with one.
func (a *App) appsMenu(ctx context.Context, want string) error {
	c, err := a.appsCourse(want)
	if err != nil {
		return err
	}
	m, err := a.courseManager(c, false)
	if err != nil {
		return err
	}
	states, err := m.States(ctx, c)
	if err != nil {
		return err
	}
	running := slices.ContainsFunc(states, func(s apps.AppState) bool { return s.State == "runs" || s.State == "starting" })
	if !a.interactive() {
		fmt.Fprintf(a.Out, "The course %s has these apps:\n", c.Name)
		for _, s := range states {
			fmt.Fprintln(a.Out, "  "+appLine(s))
		}
		if !running {
			fmt.Fprintln(a.Out, "Start them with: kp up")
		} else if hint := loginHint(c, " in a terminal"); hint != "" {
			fmt.Fprintln(a.Out, hint)
		}
		return nil
	}
	var list []choice
	for _, s := range states {
		list = append(list, choice{appLine(s), s.Name})
	}
	if running {
		list = append(list, choice{"Stop all", "stop"})
	} else {
		list = append(list, choice{"Start them", "start"})
	}
	if a.GOOS == "darwin" {
		list = append(list, choice{"Give the apps more memory", "memory"})
	}
	picked, err := a.choose("The apps of "+c.Name+"  (↑ ↓ Enter, Esc to leave)", list)
	switch {
	case err != nil:
		return err
	case picked == "stop":
		return a.appsDown(ctx)
	case picked == "start":
		return a.appsUp(ctx, c.Dir)
	case picked == "memory":
		return a.moreMemory(ctx, m, c, running)
	}
	app, _ := apps.Lookup(picked)
	var what []choice
	if app.Health != "" {
		what = append(what, choice{"Open in the browser", "open"})
	}
	what = append(what, choice{"Restart", "restart"})
	if _, has := apps.Login(app.Name, apps.Secrets{}); has {
		what = append(what, choice{"Show the login", "login"})
	}
	ask, say, canReset := apps.ResetQuestion(app.Name)
	if canReset {
		what = append(what, choice{"Reset the login", "reset"})
	}
	do, err := a.choose("What do you want to do with "+app.Label+"?", what)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://localhost:%d%s", c.HostPort(app), app.Page)
	switch do {
	case "open":
		sec, _ := apps.LoadSecrets(a.Places.AppsSecrets(c.Name))
		return a.openURL(fmt.Sprintf("http://localhost:%d%s", c.HostPort(app), apps.OpenPage(app, sec)))
	case "restart":
		return m.Restart(ctx, c, app.Name)
	case "login":
		sec, err := apps.LoadSecrets(a.Places.AppsSecrets(c.Name))
		if err != nil {
			return err
		}
		login, _ := apps.Login(app.Name, sec)
		if len(login) == 0 {
			return fmt.Errorf("kingo-pod has no login for %s yet. Start the apps first: kp up", app.Label)
		}
		a.writeLogin(app.Label, url, login)
		return nil
	case "reset":
		yes, err := a.confirmWith(ask, say)
		if err != nil || !yes {
			return err
		}
		login, err := m.ResetLogin(ctx, c, app.Name)
		if err != nil {
			return err
		}
		a.writeLogin(app.Label, url, login)
	}
	return nil
}

// moreMemory gives Podman's machine more memory, on a Mac, after the
// student's yes (Skizze, Runde 32: "auf dem Mac mehr Speicher über kingo
// apps"); macOS keeps 3 GB. The apps that ran start again.
func (a *App) moreMemory(ctx context.Context, m *apps.Manager, c apps.Course, running bool) error {
	list, err := m.Machines(ctx)
	if err != nil {
		return err
	}
	mc := apps.TheMachine(list)
	if mc == nil {
		return apps.ErrNoMachine
	}
	have, total := int(mc.Memory>>20), a.Laptop(ctx).MemTotal
	sizes := memorySizes(have, apps.MachineCap(total), apps.MachineMemory(c), c.Name)
	if len(sizes) == 0 {
		fmt.Fprintf(a.Out, "Podman's machine has %s. This Mac cannot give it more, because macOS keeps %s of its %s for itself.\n",
			apps.GiB(have), apps.GiB(apps.MacKeeps), size(total, 1<<30))
		return nil
	}
	picked, err := a.choose(fmt.Sprintf("Podman's machine, where the apps run, has %s. How much should it have?", apps.GiB(have)), sizes)
	if err != nil {
		return err
	}
	mib, _ := strconv.Atoi(picked)
	what := "Podman's machine restarts for this, so the apps stop for about a minute."
	if running {
		what += " kingo-pod starts them again."
	}
	if others, _ := m.Foreign(ctx); len(others) > 0 {
		what += " These containers, which are not kingo-pod's, stop too and do not start again by themselves: " + strings.Join(others, ", ") + "."
	}
	yes, err := a.confirmWith(fmt.Sprintf("Give the apps %s?", apps.GiB(mib)), what)
	if err != nil || !yes {
		return err
	}
	if err := a.setMemory(ctx, m, mib); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ Podman's machine has %s now.\n", apps.GiB(mib))
	if !running {
		return nil
	}
	return a.appsUp(ctx, c.Dir)
}

// setMemory gives the machine mib of memory.
func (a *App) setMemory(ctx context.Context, m *apps.Manager, mib int) error {
	return m.SetMemory(ctx, mib)
}

// memorySizes are the sizes the machine may grow to, in whole GB, from
// more than it has (have, in MiB) to limit; the first that gives course's
// apps what they want (want) says so.
func memorySizes(have, limit, want int, course string) []choice {
	var out []choice
	marked := have >= want
	for mib := (have/1024 + 1) * 1024; mib <= limit; mib += 1024 {
		label := apps.GiB(mib)
		if !marked && mib >= want {
			label += "  (what the apps of " + course + " want)"
			marked = true
		}
		out = append(out, choice{label, strconv.Itoa(mib)})
	}
	return out
}

// writeLogin shows the login of the app label at url: each of login, its
// values in one column.
func (a *App) writeLogin(label, url string, login [][2]string) {
	width := 0
	for _, l := range login {
		width = max(width, len(l[0])+1)
	}
	fmt.Fprintf(a.Out, "Log in to %s at %s with:\n", label, url)
	for _, l := range login {
		fmt.Fprintf(a.Out, "  %-*s %s\n", width, l[0]+":", l[1])
	}
}

// manager is the manager of the apps of the course name, with this
// laptop's Podman.
func (a *App) manager(name string) (*apps.Manager, error) {
	runner := a.Podman
	if runner == nil {
		if a.FindPodman == nil {
			return nil, apps.ErrNoPodman
		}
		path, err := a.FindPodman()
		if err != nil {
			return nil, err
		}
		runner = apps.Podman{Path: path}
	}
	m := &apps.Manager{
		Podman: runner, GOOS: a.GOOS,
		Secrets: a.Places.AppsSecrets(name), Temp: a.Places.AppsTemp(), Lock: a.Places.AppsLock(),
		TZ:       timeZone(a.Getenv),
		Say:      func(format string, args ...any) { fmt.Fprintf(a.Err, format+"\n", args...) },
		HTTP:     a.HTTP,
		Wait:     5 * time.Minute,
		Settle:   a.AppsSettle,
		MemTotal: func() uint64 { return a.Laptop(context.Background()).MemTotal },
	}
	// a backup before new versions, whatever starts the apps: kp up, kc,
	// kp mailbox forget, a new login of CloudBeaver (code review of step 6)
	m.BeforeNewVersions = func(ctx context.Context, was apps.Course) error { return a.backupBeforeNewVersions(ctx, was, m) }
	return m, nil
}

// offerPodman offers to install Podman under Linux (Ubuntu, WSL) for the
// apps of course (Frank, 3 Dec 2026: "kingo fragt und installiert"), as
// the packages Chrome needs; it reports whether kingo finds Podman then.
// Only in a terminal; on a Mac, its installer needs the admin password, so
// kingo names it (podmanHow).
func (a *App) offerPodman(course string) bool {
	if a.GOOS != "linux" || !a.interactive() || a.FindPodman == nil {
		return false
	}
	need := func() []string {
		if _, err := a.FindPodman(); err != nil {
			return []string{"podman"}
		}
		return nil
	}
	if !a.aptGet(fmt.Sprintf("The apps of %s need Podman, which is not on this laptop. Install it now?", course), []string{"podman"}, need) {
		return false
	}
	// apt-get gives the Podman of this Ubuntu, which may be too old
	if m, err := a.manager(course); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		v, err := m.Version(ctx)
		if c, cerr := version.Compare(v, apps.MinPodman); err == nil && cerr == nil && c < 0 {
			fmt.Fprintf(a.Err, "! kingo-pod installed Podman %s, but the apps need Podman %s or newer. %s\n", v, apps.MinPodman, a.newerPodmanHow())
			return true
		}
	}
	fmt.Fprintln(a.Out, "✓ kingo-pod installed Podman, which runs the apps.")
	return true
}

// courseManager is the manager of the apps of c; without Podman, its error
// says how to get it (Skizze, "Weg der Studierenden", step 0). offer: under
// Linux, in a terminal, kingo first offers to install Podman (offerPodman):
// in kingo up and kingo install, not in kc, whose apps start beside its
// questions.
func (a *App) courseManager(c apps.Course, offer bool) (*apps.Manager, error) {
	m, err := a.manager(c.Name)
	if offer && errors.Is(err, apps.ErrNoPodman) && a.offerPodman(c.Name) {
		m, err = a.manager(c.Name)
	}
	if !errors.Is(err, apps.ErrNoPodman) {
		return m, err
	}
	return nil, fmt.Errorf("the apps of %s need Podman, which is not on this laptop. Get it with %s. Then run: kp up", c.Name, a.podmanHow())
}

// appsCourse is the course of the project want (see pick), with its apps.
func (a *App) appsCourse(want string) (apps.Course, error) {
	p, err := a.wantProject(want, "the apps belong to a course's project. Go to its folder, or name it: kp up <folder>")
	if err != nil {
		return apps.Course{}, err
	}
	return a.projectApps(p)
}

// wantProject is the project want names, else the one the student is in
// (see pick); none says what to do when there is none.
func (a *App) wantProject(want, none string) (*project.Project, error) {
	l, err := a.loadProjects()
	if err != nil {
		return nil, err
	}
	if want != "" {
		if p := a.findProject(l, want); p != nil {
			return p, nil
		}
		return nil, fmt.Errorf("%s is not a kingo-pod project. You can see your projects with: kp projects", a.short(a.full(want)))
	}
	if p, _ := a.pick(l, a.cwd()); p != nil {
		return p, nil
	}
	return nil, errors.New(none)
}

// projectApps is the course of the project p, with its apps and the
// project's keys for them.
func (a *App) projectApps(p *project.Project) (apps.Course, error) {
	if p.Course == "" {
		return apps.Course{}, fmt.Errorf("the project %s has no course, so it has no apps", p.Name)
	}
	cur, err := course.Installed(a.Places.Courses(), p.Course)
	if err != nil {
		return apps.Course{}, err
	}
	if cur == nil {
		return apps.Course{}, fmt.Errorf("the course %s of the project %s is not on this laptop. Install it with: kp install <its address>", p.Course, p.Name)
	}
	if !cur.Spec.HasApps() {
		return apps.Course{}, fmt.Errorf("the course %s has no apps", p.Course)
	}
	ks, err := a.appKeys(p, &cur.Spec)
	if err != nil {
		return apps.Course{}, err
	}
	c := specApps(p.Course, &cur.Spec)
	c.Dir, c.Keys, c.Version = p.Dir, ks, cur.Spec.Version
	c.Data, c.Templates = filepath.Join(cur.Dir, course.DataFolder), filepath.Join(cur.Dir, course.TemplatesFolder)
	c.Source = cur.Dir
	return c, nil
}

// specApps are the apps of the course name, as its spec has them: where
// they run, without a project.
func specApps(name string, spec *course.Spec) apps.Course {
	return apps.Course{Name: name, Offset: spec.PortOffset, On: spec.Apps.On, From: spec.Apps.From, Variants: spec.Apps.Variants}
}

// appKeys are the project's keys for the apps, by kind. A key goes to
// every app, unless the course names its kind and says who uses it: then
// only to the apps it names (for = ["agents", "n8n"]).
func (a *App) appKeys(p *project.Project, spec *course.Spec) ([]apps.Key, error) {
	if len(p.Keys) == 0 {
		return nil, nil
	}
	f, err := keys.Load(a.Places.KeysFile())
	if err != nil {
		return nil, err
	}
	var out []apps.Key
	for _, kind := range slices.Sorted(maps.Keys(p.Keys)) {
		k, ok := f.Find(p.Keys[kind])
		if !ok {
			continue
		}
		to := apps.KeyApps(spec.Apps.From)
		if use, ok := spec.Keys[kind]; ok {
			to = slices.DeleteFunc(to, func(app string) bool { return !slices.Contains(use.For, app) })
		}
		if len(to) > 0 { // the key itself only inside the request that sends it (part 7d)
			out = append(out, apps.Key{Kind: kind, Sum: k.Stamp(), Apps: to,
				Open: func(ctx context.Context) (string, error) { return a.keyValue(ctx, f, k) }})
		}
	}
	return out, nil
}

// appsUp starts the apps of the course of the project want.
func (a *App) appsUp(ctx context.Context, want string) error {
	c, err := a.appsCourse(want)
	if err != nil {
		return err
	}
	m, err := a.courseManager(c, true)
	if err != nil {
		return err
	}
	err = a.upInstead(ctx, m, c, a.upLocked(ctx, m, c))
	if errors.Is(err, errNotChanged) {
		fmt.Fprintln(a.Out, "Nothing changed.")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ The apps of %s are running. You can stop them with: kp down\n", c.Name)
	if hint := loginHint(c, ""); hint != "" {
		fmt.Fprintln(a.Out, "  "+hint)
	}
	return nil
}

// loginHint says where the logins of c's apps are: those with one (n8n,
// CloudBeaver, Metabase, Qdrant's key, Jupyter's token); where: " in a terminal",
// or "".
func loginHint(c apps.Course, where string) string {
	var labels []string
	for _, a := range c.Apps() {
		if _, has := apps.Login(a.Name, apps.Secrets{}); has {
			labels = append(labels, a.Label)
		}
	}
	switch len(labels) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("To see your login for %s, run kp apps%s and pick %s, then Show the login.", labels[0], where, labels[0])
	}
	return fmt.Sprintf("To see your logins for %s, run kp apps%s and pick the app, then Show the login.", andList(labels), where)
}

// upLocked starts c's apps, with a backup before new versions (manager);
// Up takes the lock of all apps (up and down).
func (a *App) upLocked(ctx context.Context, m *apps.Manager, c apps.Course) error {
	return m.Up(ctx, c)
}

// errNotChanged: the student kept the other course's apps.
var errNotChanged = errors.New("the other course's apps run on")

// upInstead asks whether to stop the other course's apps and start c's,
// when err (of starting c's apps) is an *apps.OtherCourseError; any other
// err it returns as it is. Only one course's apps run at a time (Skizze,
// "Apps und Ports").
func (a *App) upInstead(ctx context.Context, m *apps.Manager, c apps.Course, err error) error {
	var other *apps.OtherCourseError
	if !errors.As(err, &other) {
		return err
	}
	if !a.interactive() {
		return fmt.Errorf("%w. Stop them first with: kp down", err)
	}
	yes, qerr := a.confirmWith(fmt.Sprintf("The apps of %s are running now. Stop them and start the apps of %s?", strings.Join(other.Courses, " and "), c.Name),
		"Only the apps of one course can run at a time. Your data in the apps stays.")
	if qerr != nil {
		return qerr
	}
	if !yes {
		return errNotChanged
	}
	if err := m.StopAll(ctx); err != nil {
		return err
	}
	return a.upLocked(ctx, m, c)
}

// upper is s with its first letter in upper case, for an error at the start
// of a line.
func upper(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// startingApps are the apps of a project's course, which kc starts beside
// its checks of key and course (plan of step 4, part 4d). What they say
// waits until the checks are done, so that it does not cut into a question.
type startingApps struct {
	c    apps.Course
	m    *apps.Manager
	done chan error
	mu   sync.Mutex
	said []string
}

// startApps starts the apps of p's course, if it has any; nil when it has
// none, in a dry run, and without Podman (it says so: the agent starts
// without them).
func (a *App) startApps(ctx context.Context, p *project.Project) *startingApps {
	if a.DryRun() {
		return nil
	}
	c, err := a.projectApps(p)
	if err != nil {
		return nil // no course, or one without apps
	}
	m, err := a.courseManager(c, false)
	if err != nil {
		fmt.Fprintf(a.Err, "! %s. The agent starts without the apps.\n", upper(err.Error()))
		return nil
	}
	s := &startingApps{c: c, m: m, done: make(chan error, 1)}
	m.Say = func(format string, args ...any) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.said = append(s.said, fmt.Sprintf(format, args...))
	}
	go func() { s.done <- a.upLocked(ctx, m, c) }()
	return s
}

// wait waits for the apps and says how they are. The agent starts in any
// case: an app that does not start costs a line, not the session (kingo 1.4
// stopped there; plan of step 4, gap 6).
func (s *startingApps) wait(ctx context.Context, a *App) {
	if s == nil {
		return
	}
	var err error
	select {
	case err = <-s.done:
	case <-time.After(time.Second):
		fmt.Fprintf(a.Err, "  kingo-pod is starting the apps of %s …\n", s.c.Name)
		err = <-s.done
	}
	s.mu.Lock()
	for _, l := range s.said {
		fmt.Fprintln(a.Err, l)
	}
	s.said = nil
	s.mu.Unlock()
	s.m.Say = func(format string, args ...any) { fmt.Fprintf(a.Err, format+"\n", args...) }
	switch err = a.upInstead(ctx, s.m, s.c, err); {
	case errors.Is(err, errNotChanged):
		fmt.Fprintf(a.Err, "  The agent starts without the apps of %s.\n", s.c.Name)
	case err != nil:
		fmt.Fprintf(a.Err, "! The apps of %s did not start: %v. The agent starts without the apps.\n  kp logs shows why. kp up tries again.\n", s.c.Name, err)
	default:
		fmt.Fprintf(a.Err, "  ✓ The apps of %s are running. kp apps shows their addresses.\n", s.c.Name)
	}
}

// appsDown stops the apps of every course; only one course's run at a time.
func (a *App) appsDown(ctx context.Context) error {
	m, err := a.manager("")
	if errors.Is(err, apps.ErrNoPodman) {
		fmt.Fprintln(a.Out, "No apps are running, because Podman is not on this laptop.")
		return nil
	}
	if err != nil {
		return err
	}
	if err := m.StopAll(ctx); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "✓ The apps are stopped now. Your data in the apps stays. Start them again with: kp up")
	return nil
}

// appsLogs shows what the apps of the course wrote last; in a terminal it
// goes on showing, until Ctrl-C.
func (a *App) appsLogs(ctx context.Context, args []string) error {
	c, err := a.appsCourse("")
	if err != nil {
		return err
	}
	var names []string
	for _, app := range c.Apps() {
		names = append(names, app.Name)
	}
	if len(args) == 1 {
		if !slices.Contains(names, args[0]) {
			return usageError{fmt.Sprintf("the course %s has no app %q. Its apps are: %s", c.Name, args[0], strings.Join(names, ", "))}
		}
		names = args
	}
	m, err := a.courseManager(c, false)
	if err != nil {
		return err
	}
	return m.Logs(ctx, c, a.Out, a.interactive(), names...)
}

// timeZone is the laptop's time zone, for the apps: TZ, else where
// /etc/localtime points ("…/zoneinfo/Asia/Seoul"); "" if neither says.
func timeZone(getenv func(string) string) string {
	if tz := strings.TrimPrefix(getenv("TZ"), ":"); tz != "" && !strings.HasPrefix(tz, "/") {
		return tz
	}
	target, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok {
		return zone
	}
	return ""
}

// typedName asks the student to type a name, to delete or replace data;
// keep says what Enter does. asked is false without a terminal, where
// nothing changes (a test puts its own answer here).
var typedName = func(a *App, title, keep string) (typed string, asked bool, err error) {
	if !a.interactive() {
		return "", false, nil
	}
	v, err := a.askText(title, keep, nil)
	return v, true, err
}

// removeApps offers to delete the apps of the course name and their data
// (workflows, flows, its database), once the course goes: only when the
// student types the course's name (plan of step 4, part 4d). Enter, --yes
// and a script keep them, and kingo says where they are.
func (a *App) removeApps(ctx context.Context, name string) error {
	m, err := a.manager(name)
	if err != nil {
		return nil // without Podman no apps
	}
	ks, vs, err := m.Leftovers(ctx, name)
	if err != nil {
		fmt.Fprintf(a.Err, "! Podman did not answer: %v. The apps of %s stay as they are.\n", err, name)
		return nil
	}
	if len(ks)+len(vs) == 0 {
		os.Remove(m.Secrets)
		return nil
	}
	typed, asked, err := typedName(a, fmt.Sprintf("Delete the apps of %s and their data too? Their data is your workflows, your flows and the course's database. Type %s to delete them.", name, name), "Enter keeps them")
	if err != nil {
		return err
	}
	if typed != name {
		if asked && typed != "" {
			fmt.Fprintf(a.Out, "%q is not %s, so nothing was deleted.\n", typed, name)
		}
		fmt.Fprintf(a.Out, "  The apps of %s keep their data in Podman, in the volumes %s-….\n", name, apps.Course{Name: name}.Network())
		return nil
	}
	if err := m.Remove(ctx, name); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod deleted the apps of %s and their data.\n", name)
	return nil
}

// uninstallApps stops the apps of every course, so that nothing of kingo
// runs on; with all, it offers to delete each course's apps and data, which
// goes only when the student types the course's name. Their data stays
// otherwise, for a kingo that comes again.
func (a *App) uninstallApps(ctx context.Context, all bool) {
	m, err := a.manager("")
	if err != nil {
		return
	}
	names, err := m.Courses(ctx)
	if err != nil || len(names) == 0 {
		return
	}
	if err := m.StopAll(ctx); err != nil {
		fmt.Fprintf(a.Err, "! The apps did not stop: %v\n", err)
	} else {
		fmt.Fprintf(a.Out, "✓ kingo-pod stopped the apps of %s.\n", strings.Join(names, " and "))
	}
	if !all {
		fmt.Fprintln(a.Out, "  Your data in the apps stays in Podman, in case you install kingo-pod again.")
		return
	}
	for _, name := range names {
		if err := a.removeApps(ctx, name); err != nil {
			fmt.Fprintf(a.Err, "! %v\n", err)
		}
	}
}
