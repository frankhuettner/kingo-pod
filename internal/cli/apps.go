package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/browser"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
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
			"kingo gets them; that takes a while.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			want := ""
			if len(args) == 1 {
				want = args[0]
			}
			return a.appsUp(c.Context(), want)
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
		Short: "what the apps of your course wrote last: postgres, n8n, langflow",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.appsLogs(c.Context(), args)
		},
	}
	menu := &cobra.Command{
		Use:         "apps [<folder>]",
		Short:       "the apps of your course: their addresses, your n8n login, restart",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{levelKey: Student},
		RunE: func(c *cobra.Command, args []string) error {
			want := ""
			if len(args) == 1 {
				want = args[0]
			}
			return a.appsMenu(c.Context(), want)
		},
	}
	key := &cobra.Command{
		Use:    "app-key <course> <app>",
		Short:  "print the agent's key for an app, for the sandbox (nono) only",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.appKey(args[0], args[1])
		},
	}
	return []*cobra.Command{menu, up, down, logs, key}
}

// appKey prints the agent's key for app in the course: nono runs it
// outside the sandbox and puts the key into the agent's requests.
func (a *App) appKey(courseName, app string) error {
	if courseName != filepath.Base(courseName) || strings.HasPrefix(courseName, ".") {
		return fmt.Errorf("no course %q", courseName)
	}
	sec, err := apps.LoadSecrets(a.Places.AppsSecrets(courseName))
	if err != nil {
		return err
	}
	key := map[string]string{"n8n": sec.N8n.AgentKey, "langflow": sec.Langflow.APIKey}[app]
	if key == "" {
		return fmt.Errorf("kingo has no key for the agent in %s of %s yet. Start the apps: kingo up", app, courseName)
	}
	_, err = io.WriteString(a.Out, key)
	return err
}

// agentApps is the way to the apps of p's course for the agent, once kingo
// up has set them up; nil before, and for a project without apps.
func (a *App) agentApps(p *project.Project) *agent.Apps {
	c, err := a.projectApps(p)
	if err != nil {
		return nil
	}
	sec, err := apps.LoadSecrets(a.Places.AppsSecrets(c.Name))
	if err != nil || sec.Postgres.Agent == "" {
		return nil
	}
	out := &agent.Apps{Course: c.Name, PGPassword: sec.Postgres.Agent}
	for _, app := range c.Apps() {
		switch {
		case app.Name == "postgres":
			out.PGPort = c.HostPort(app)
		case app.Name == "n8n" && sec.N8n.AgentKey != "":
			out.N8nPort = c.HostPort(app)
		case app.Name == "langflow" && sec.Langflow.APIKey != "":
			out.LangflowPort = c.HostPort(app)
		}
	}
	return out
}

// stateWords say an app's state as the student reads it.
var stateWords = map[string]string{"runs": "runs", "starting": "starting …", "stopped": "stopped", "not made yet": "not started yet"}

// appLine is an app with its address and its state.
func appLine(s apps.AppState) string {
	where := fmt.Sprintf("http://localhost:%d", s.Port)
	if s.Health == "" {
		where = fmt.Sprintf("localhost:%d", s.Port)
	}
	return fmt.Sprintf("%-11s %-23s %s", s.Label, where, stateWords[s.State])
}

// appsMenu shows the course's apps; in a terminal, what to do with one.
func (a *App) appsMenu(ctx context.Context, want string) error {
	c, err := a.appsCourse(want)
	if err != nil {
		return err
	}
	m, err := a.courseManager(c)
	if err != nil {
		return err
	}
	states, err := m.States(ctx, c)
	if err != nil {
		return err
	}
	running := slices.ContainsFunc(states, func(s apps.AppState) bool { return s.State == "runs" || s.State == "starting" })
	if !a.interactive() {
		fmt.Fprintf(a.Out, "The apps of %s:\n", c.Name)
		for _, s := range states {
			fmt.Fprintln(a.Out, "  "+appLine(s))
		}
		if !running {
			fmt.Fprintln(a.Out, "To start them: kingo up")
		} else if slices.Contains(c.On, "n8n") {
			fmt.Fprintln(a.Out, "Your login for n8n: kingo apps in a terminal, then n8n, then Show the login.")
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
	picked, err := a.choose("The apps of "+c.Name+"  (↑ ↓ Enter, Esc to leave)", list)
	switch {
	case err != nil:
		return err
	case picked == "stop":
		return a.appsDown(ctx)
	case picked == "start":
		return a.appsUp(ctx, c.Dir)
	}
	app, _ := apps.Lookup(picked)
	var what []choice
	if app.Health != "" {
		what = append(what, choice{"Open in the browser", "open"})
	}
	what = append(what, choice{"Restart", "restart"})
	if app.Name == "n8n" {
		what = append(what, choice{"Show the login", "login"}, choice{"Reset the login", "reset"})
	}
	do, err := a.choose(app.Label+": what now?", what)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://localhost:%d", c.HostPort(app))
	switch do {
	case "open":
		return a.openURL(url)
	case "restart":
		return m.Restart(ctx, c, app.Name)
	case "login":
		sec, err := apps.LoadSecrets(a.Places.AppsSecrets(c.Name))
		if err != nil {
			return err
		}
		if sec.N8n.Password == "" {
			return errors.New("kingo has no login for n8n yet. Start the apps first: kingo up")
		}
		a.writeLogin(url, sec.N8n.Email, sec.N8n.Password)
		return nil
	case "reset":
		yes, err := a.confirmWith("Give n8n a new password?", "Your workflows and credentials stay. Use the new password from then on.")
		if err != nil || !yes {
			return err
		}
		email, pw, err := m.ResetLogin(ctx, c)
		if err != nil {
			return err
		}
		a.writeLogin(url, email, pw)
	}
	return nil
}

// writeLogin shows n8n's login.
func (a *App) writeLogin(url, email, password string) {
	fmt.Fprintf(a.Out, "n8n: %s\n  Email:    %s\n  Password: %s\n", url, email, password)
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
	return &apps.Manager{
		Podman: runner, GOOS: a.GOOS,
		Secrets: a.Places.AppsSecrets(name), Temp: a.Places.AppsTemp(),
		TZ:   timeZone(a.Getenv),
		Say:  func(format string, args ...any) { fmt.Fprintf(a.Err, format+"\n", args...) },
		HTTP: a.HTTP,
		Wait: 5 * time.Minute,
	}, nil
}

// courseManager is the manager of the apps of c; without Podman, its error
// says how to get it (Skizze, "Weg der Studierenden", step 0).
func (a *App) courseManager(c apps.Course) (*apps.Manager, error) {
	m, err := a.manager(c.Name)
	if !errors.Is(err, apps.ErrNoPodman) {
		return m, err
	}
	how := browser.InstallLine([]string{"podman"})
	if a.GOOS == "darwin" {
		how = "the installer from podman.io (once, with your admin password)"
	}
	return nil, fmt.Errorf("the apps of %s need Podman, which is not on this laptop. Get it with %s, then: kingo up", c.Name, how)
}

// appsCourse is the course of the project want (see pick), with its apps.
func (a *App) appsCourse(want string) (apps.Course, error) {
	l, err := a.loadProjects()
	if err != nil {
		return apps.Course{}, err
	}
	var p *project.Project
	if want != "" {
		if p = a.findProject(l, want); p == nil {
			return apps.Course{}, fmt.Errorf("%s is no kingo project. See yours: kingo projects", a.short(a.full(want)))
		}
	} else if p, _ = a.pick(l, a.cwd()); p == nil {
		return apps.Course{}, errors.New("the apps belong to a course's project. Go to its folder, or name it: kingo up <folder>")
	}
	return a.projectApps(p)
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
		return apps.Course{}, fmt.Errorf("the course %s of %s is not on this laptop. Install it: kingo install <its address>", p.Course, p.Name)
	}
	if !cur.Spec.HasApps() {
		return apps.Course{}, fmt.Errorf("the course %s has no apps", p.Course)
	}
	ks, err := a.appKeys(p, &cur.Spec)
	if err != nil {
		return apps.Course{}, err
	}
	return apps.Course{Name: p.Course, Offset: cur.Spec.PortOffset, On: cur.Spec.Apps.On, From: cur.Spec.Apps.From, Dir: p.Dir, Keys: ks}, nil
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
		to := slices.Clone(apps.Choosable(spec.Apps.From))
		if use, ok := spec.Keys[kind]; ok {
			to = slices.DeleteFunc(to, func(app string) bool { return !slices.Contains(use.For, app) })
		}
		if len(to) > 0 {
			out = append(out, apps.Key{Kind: kind, Value: k.Value, Apps: to})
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
	m, err := a.courseManager(c)
	if err != nil {
		return err
	}
	unlock, err := fsx.Lock(a.Places.AppsLock())
	if err != nil {
		return err
	}
	defer unlock()
	err = m.Up(ctx, c)
	var other *apps.OtherCourseError
	if errors.As(err, &other) {
		if !a.interactive() {
			return fmt.Errorf("%w. Stop them first: kingo down", err)
		}
		yes, qerr := a.confirmWith(fmt.Sprintf("The apps of %s run now. Stop them and start those of %s?", strings.Join(other.Courses, " and "), c.Name),
			"Only one course's apps run at a time. Their data stays.")
		if qerr != nil {
			return qerr
		}
		if !yes {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
		if err := m.StopAll(ctx); err != nil {
			return err
		}
		err = m.Up(ctx, c)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ The apps of %s run. To stop them: kingo down\n", c.Name)
	if slices.Contains(c.On, "n8n") {
		fmt.Fprintln(a.Out, "  Your login for n8n: kingo apps, then n8n, then Show the login.")
	}
	return nil
}

// appsDown stops the apps of every course; only one course's run at a time.
func (a *App) appsDown(ctx context.Context) error {
	m, err := a.manager("")
	if errors.Is(err, apps.ErrNoPodman) {
		fmt.Fprintln(a.Out, "No apps run: Podman is not on this laptop.")
		return nil
	}
	if err != nil {
		return err
	}
	unlock, err := fsx.Lock(a.Places.AppsLock())
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.StopAll(ctx); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "✓ The apps stopped; their data stays. To start them again: kingo up")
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
			return usageError{fmt.Sprintf("the course %s has no app %q; it has %s", c.Name, args[0], strings.Join(names, ", "))}
		}
		names = args
	}
	m, err := a.courseManager(c)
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
