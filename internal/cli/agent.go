package cli

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/browser"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/sandbox"
	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/tools"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// The shortcuts (Skizze, "Befehle"): kc Claude Code, ko OpenCode; y: no
// questions before commands; l: with the student's own login.
var shortcuts = []struct {
	name, agent string
	yolo, login bool
}{
	{"kpc", "claude", false, false},
	{"kpcy", "claude", true, false},
	{"kpcl", "claude", false, true},
	{"kpcyl", "claude", true, true},
	{"kpo", "opencode", false, false},
	{"kpoy", "opencode", true, false},
}

func (a *App) agentCmds() []*cobra.Command {
	var out []*cobra.Command
	for _, s := range shortcuts {
		s := s
		out = append(out, &cobra.Command{
			Use:                s.name + " [<folder>] [--read <folder>] [--write <folder>] [what the agent gets]",
			Short:              "start " + s.agent + " in the sandbox",
			Hidden:             true, // the help names them on one line: kc · ko
			DisableFlagParsing: true, // everything after the folder goes to the agent
			RunE: func(c *cobra.Command, args []string) error {
				return a.startAgent(c.Context(), s.agent, s.yolo, s.login, args)
			},
		})
	}
	out = append(out, &cobra.Command{
		Use:    "listen-check",
		Short:  "refuse a command that would listen on every network card (the agents' hook and plugin run this)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return a.listenCheck()
		},
	})
	out = append(out, &cobra.Command{
		Use:                "sandbox-exec [--opencode-server <port>] -- <program> …",
		Short:              "start the agent inside the sandbox (nono runs this)",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			port := ""
			if len(args) >= 2 && args[0] == "--opencode-server" {
				port, args = args[1], args[2:]
			}
			if len(args) > 0 && args[0] == "--" {
				args = args[1:]
			}
			lockFailed := func(err error) error {
				return fmt.Errorf("kingo-pod could not start the agent with the lock that the sandbox needs. The error was: %w. Send these lines and the output of kp status --all to your teacher", err)
			}
			if port == "" {
				return lockFailed(sandbox.ExecLocked(args, os.Environ()))
			}
			if len(args) == 0 {
				return usageError{"sandbox-exec needs a program to start"}
			}
			if a.GOOS == "linux" {
				if err := sandbox.LockUnixSockets(); err != nil {
					return lockFailed(err)
				}
			}
			// the server and OpenCode share a password no other program knows
			env := append(os.Environ(), "OPENCODE_PASSWORD="+rand.Text())
			code, err := sandbox.RunWithServer(agent.OpenCodeServer(args[0], port), args, env)
			if err != nil {
				return fmt.Errorf("OpenCode did not start: %w", err)
			}
			if code != 0 {
				return exitCode(code)
			}
			return nil
		},
	})
	return out
}

func (a *App) startAgent(ctx context.Context, name string, yolo, login bool, args []string) error {
	want, read, write, args, err := splitFolders(args)
	if err != nil {
		return err
	}
	p, l, err := a.projectFor(want)
	if err != nil || p == nil {
		return err
	}
	read, write, err = a.startFolders(l, p, read, write)
	if err != nil {
		return err
	}
	if !a.DryRun() {
		// a shared hold: kp setup --touch-id waits for no agent, and no
		// agent starts while it changes the keys
		unlock, err := a.holdAgents()
		if err != nil {
			return err
		}
		defer unlock()
	}
	// the key first, which asks nothing; then Touch ID, if it guards the
	// keys, before the apps start: a cancel stops here, and the apps do
	// not ask once more (the opener remembers it)
	var key keys.Key
	var kf *keys.File
	var checks keys.Checks
	if !login {
		if key, kf, checks, err = a.findKey(p, name); err != nil {
			return err
		}
		if key.IsSealed() && !a.DryRun() {
			if _, err := a.opener().Identity(ctx, kf.Seal); err != nil {
				return fmt.Errorf("%w. The agent did not start", keysHint(err))
			}
		}
	}
	// the course's apps and a new version of the course: beside the check
	// of the key
	started := a.startApps(ctx, p)
	lk := a.lookAtCourse(ctx, p)
	defer lk.close()

	req := agent.Request{Agent: name, Yolo: yolo, Login: login, Dir: p.Dir, Args: args, ID: p.ID, Read: read, Write: write}
	if !login {
		if err := a.checkAtStart(ctx, kf, key, checks); err != nil {
			return err
		}
		req.KeyID, req.KeyKind = key.ID(), key.Kind
	}
	a.takeCourse(lk)
	started.wait(ctx, a)
	// kingo's files again at each start: new briefing files and skills,
	// and the course's
	c, spec, err := a.ensure(p)
	if err != nil {
		return err
	}
	// the courses on this laptop, read once: their apps' ports, and the
	// model of the key, with the project's course as ensure took it, so
	// that a version that came just now counts (simplify of 7q)
	onLaptop := a.coursesHere()
	if !login {
		forModel := maps.Clone(onLaptop)
		if p.Course != "" {
			forModel[p.Course] = spec
		}
		// a models.toml kp cannot read stops only a start with a key of
		// one's own, whose model it names (final code review of 7q)
		ms, err := a.loadModels(l, func() map[string]*course.Spec { return forModel })
		km := ms.of(key, p)
		switch {
		case km.From == fromBroken:
			return err
		case err != nil:
			fmt.Fprintf(a.Err, "! %v.\n", err)
		}
		req.Model = km.Model
	}
	if err := a.saveProjects(l); err != nil {
		return err
	}
	a.setLast(p.ID)

	s, err := settings.Load(a.Places.SettingsFile())
	if err != nil {
		return err
	}
	nono, err := a.program(ctx, "nono")
	if err != nil {
		return err
	}
	prog, err := a.program(ctx, name)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(self); err == nil {
		self = r
	}
	tdir, read, ready := a.writeTools(ctx, a.psqlFor(self))
	if pkgs := a.browserNeeds(ctx); len(pkgs) > 0 {
		fmt.Fprintln(a.Err, "! "+lacksPackages(pkgs))
	}
	// the project's browser, when its programs are there this start
	browserMCP := ""
	switch {
	case p.Browser && ready:
		browserMCP = tools.MCPCommand(tdir)
	case p.Browser:
		fmt.Fprintln(a.Err, "! The agent starts without its browser this time: kingo-pod could not set it up (see above).")
	}
	appPorts := appPorts(onLaptop)
	port := 0
	if name == "opencode" {
		// as late as can be: until the server takes it, another program could
		if port, err = freePort(); err != nil {
			return fmt.Errorf("kingo-pod found no free port for OpenCode's server: %w", err)
		}
	}
	up, upCA := modelUpstream(a.Getenv)
	cache, _ := strconv.Atoi(a.Getenv("KINGO_TEST_KEY_CACHE")) // the CI's short cache of the key; 0: nono's
	plan, err := agent.Build(req, agent.Env{
		Places: a.Places, GOOS: a.GOOS, Kingo: self, Nono: nono, Program: prog,
		NonoList: s.NonoList, Upstream: up, UpstreamCA: upCA, Parent: a.Environ(), WSL: a.WSL,
		ServerPort: port, Tools: tdir, ToolsRead: read, DevPort: a.devPort(appPorts), AppPorts: appPorts, Apps: a.agentApps(p),
		KeyCache:   max(cache, 0),
		BrowserMCP: browserMCP,
	})
	if err != nil {
		return err
	}
	if key.IsSealed() && !a.DryRun() {
		// Touch ID asked once, in keyFor; kp holds the opened file key for
		// nono until the session ends (part 7d)
		id, err := a.opener().Identity(ctx, kf.Seal)
		if err != nil {
			return err
		}
		sess := &keys.Session{File: a.Places.KeysFile(), ID: key.ID(), Key: id, Peer: a.KeyPeer, Log: a.Log.Info}
		if sess.Peer == nil {
			sess.Peer = keys.NonoChild(nono, self, key.ID())
		}
		if err := sess.Serve(a.keySockets()); err != nil {
			return fmt.Errorf("kingo-pod could not hold your key for the session: %w", err)
		}
		defer func() {
			sess.Close()
			a.Log.Info("key session", "answers", sess.Served())
		}()
		plan.Env = append(plan.Env, sess.Env()...)
	}
	// before Prepare, which writes the login's folder that a running
	// session uses (code review of 6o)
	if login && !a.DryRun() {
		unlock, err := a.loginLock("a session with your login is open already. Close it first, because two sessions with the same login break each other's login")
		if err != nil {
			return err
		}
		defer unlock()
	}
	if err := plan.Prepare(); err != nil {
		return err
	}
	if yolo {
		fmt.Fprintln(a.Err, "  You started the agent with y. It asks no questions, and it can reach every port on this laptop.\n"+
			"  Without y, the agent asks before it acts. Then it reaches only your dev server and the apps of the course.")
	}
	if a.DryRun() {
		fmt.Fprint(a.Out, "dry run: kingo-pod would start "+name+", "+plan.Show())
		return nil
	}
	// kingo waits for the session, to commit after it (Skizze, "Projekt-Ordner")
	if s.Commits {
		a.commit(p.Dir, project.MsgBefore, c.OutOfGit()...)
	}
	saving := a.sessionBackup(ctx, p, c.OutOfGit(), started)
	a.Log.Info("start", "agent", name, "yolo", yolo, "login", login)
	code, err := a.Spawn(plan.Dir, plan.Argv[0], plan.Argv, plan.Env)
	if s.Commits {
		a.commit(p.Dir, project.MsgAfter, c.OutOfGit()...)
	}
	saving.wait(a, "before this session")
	if err != nil {
		return fmt.Errorf("the sandbox did not start: %w", err)
	}
	if code != 0 {
		return exitCode(code)
	}
	return nil
}

// findKey is the project's key for the agent: the project's, the only
// one, or the one the student picks. It opens nothing.
func (a *App) findKey(p *project.Project, agentName string) (keys.Key, *keys.File, keys.Checks, error) {
	f, checks, err := a.loadKeys()
	if err != nil {
		return keys.Key{}, nil, nil, err
	}
	picked, err := a.pickKey(f, "", p, agentName, p.Name, "kp projects, then "+p.Name+", then Choose its keys")
	switch {
	case err != nil:
		return keys.Key{}, nil, nil, err
	case picked == nil && agentName == "opencode" && slices.ContainsFunc(f.Keys, func(k keys.Key) bool { return k.Kind == "anthropic" }):
		return keys.Key{}, nil, nil, errOnlyAnthropic
	case picked == nil:
		return keys.Key{}, nil, nil, errors.New("you " + noKeyYet)
	}
	giveKey(p, *picked)
	return *picked, f, checks, nil
}

// checkAtStart asks the provider about k in a few seconds; without an
// answer the agent starts anyway (Runde 34: offline is fine). Not in a
// dry run.
func (a *App) checkAtStart(ctx context.Context, f *keys.File, k keys.Key, checks keys.Checks) error {
	if a.DryRun() {
		return nil
	}
	credit, err := a.checkKey(ctx, f, k, checks, 3*time.Second)
	checks.Save(a.checksFile())
	switch {
	case errors.Is(err, keys.ErrCancelled), errors.Is(err, keys.ErrLocked), errors.Is(err, keys.ErrOtherMac):
		return fmt.Errorf("%w. The agent did not start", keysHint(err))
	case errors.Is(err, keys.ErrRejected):
		return errors.New(rejected(k))
	case errors.Is(err, keys.ErrOffline):
		fmt.Fprintln(a.Err, "! kingo-pod could not check your key, because this laptop seems to be offline. The agent starts anyway.")
	case err != nil:
		fmt.Fprintf(a.Err, "! kingo-pod could not check your key: %v. The agent starts anyway.\n", err)
	case credit.Low():
		fmt.Fprintf(a.Err, "! Your key %q has only %s.\n", k.Name, credit)
	}
	return nil
}

// program makes sure the fixed copy is there.
func (a *App) program(ctx context.Context, name string) (string, error) {
	it, err := versions.Item(name, versions.Platform())
	if err != nil {
		return "", err
	}
	return a.get(ctx, it)
}

func (a *App) get(ctx context.Context, it fetch.Item) (string, error) {
	if it.Have(a.Places.Programs()) || a.DryRun() {
		return it.Program(a.Places.Programs()), nil
	}
	fmt.Fprintf(a.Err, "kingo-pod is downloading %s %s …\n", versions.Label(it.Name), it.Version)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	return fetch.Get(ctx, a.HTTP, it, a.Places.Programs(), a.Places.Cache)
}

// writeTools gets what look and clickthrough need and writes them for this
// session, with psql linked to that program ("" for none); it returns
// their folder, the fixed copies the sandbox must read for them, and
// whether all of them are there (ready: also for the project's browser).
// Without them the agent starts all the same.
func (a *App) writeTools(ctx context.Context, psql string) (string, []string, bool) {
	share := a.Places.Programs()
	p := tools.Paths{Psql: psql}
	var read []string
	failed := false
	for _, name := range versions.Tools {
		it, err := versions.Item(name, versions.Platform())
		if err != nil {
			fmt.Fprintf(a.Err, "! %v, so look and clickthrough do not work.\n", err)
			continue
		}
		// one that cannot be got is enough: look needs all three, and the
		// student should not wait for the others
		if !failed {
			if _, err := a.get(ctx, it); err != nil {
				fmt.Fprintf(a.Err, "! kingo-pod could not download %s now, so look and clickthrough do not work in this session.\n  The error was: %v\n", versions.Label(name), err)
				failed = true
			}
		}
		switch name {
		case "browser":
			p.Browser = it.Program(share)
		case "node":
			p.Node = it.Program(share)
		case "playwright":
			p.Playwright = it.Dir(share)
		}
		if isDir(it.Dir(share)) {
			read = append(read, it.Dir(share))
		}
	}
	dir, err := tools.Write(a.Places.Programs(), p)
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not write look and clickthrough: %v\n", err)
		return "", nil, false
	}
	return dir, read, !failed && p.Ready()
}

// psqlFor is kp, self, as the agents' psql (part 7k): AGENTS.md tells them
// to reach the course's PostgreSQL with psql, and a fresh laptop has none.
// "" when the student's PATH has a psql of its own, which is the better
// one and stays theirs. KINGO_TEST_PSQL=kingo-pod takes kp's all the same:
// GitHub's runners have a psql, and the sandbox tests try kp's.
func (a *App) psqlFor(self string) string {
	if a.Getenv("KINGO_TEST_PSQL") != "kingo-pod" && shell.LookPath("psql", shell.Getenv(a.Environ(), "PATH")) != "" {
		return ""
	}
	return self
}

// appPorts are the ports no dev server may have, because apps answer
// there: the usual ones (tools.AppPorts), and those of the apps of every
// course on this laptop, with its port-offset. Another course's apps may
// run while this project's agent works.
func appPorts(courses map[string]*course.Spec) []int {
	ports := slices.Clone(tools.AppPorts)
	for _, s := range courses {
		if s != nil && s.HasApps() {
			ports = append(ports, apps.Ports(s.PortOffset)...)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

// devPort is the port of the student's dev server for clickthrough --dev:
// Vite's 5173, or the one in KINGO_DEV_PORT (kingo 1.4), unless apps
// answer there.
func (a *App) devPort(appPorts []int) int {
	v := a.Getenv("KINGO_DEV_PORT")
	if v == "" {
		return 5173
	}
	n, err := strconv.Atoi(v)
	switch {
	case err != nil || n < 1024 || n > 65535 || strconv.Itoa(n) != v:
		fmt.Fprintf(a.Err, "! KINGO_DEV_PORT=%s is not a port from 1024 to 65535, so the dev server's port is 5173.\n", v)
	case slices.Contains(appPorts, n):
		// the sandbox would open it to every program in it (kingo 1.4)
		fmt.Fprintf(a.Err, "! KINGO_DEV_PORT=%s is a port of the course's apps (n8n, Langflow and others). The sandbox never opens that port for a dev server, so the dev server's port is 5173.\n", v)
	default:
		return n
	}
	return 5173
}

// browserNeeds are the packages of the system the browser lacks: Linux
// only, and only when the browser is there.
func (a *App) browserNeeds(ctx context.Context) []string {
	it, err := versions.Item("browser", versions.Platform())
	if a.GOOS != "linux" || err != nil || !it.Have(a.Places.Programs()) {
		return nil
	}
	return a.BrowserNeeds(ctx, it.Program(a.Places.Programs()))
}

// offerPackages asks to install what the browser lacks (kingo 1.4: a
// warning before the agent starts scrolls away). When it may not ask
// (no terminal, setup --yes), in a dry run, or after a no, it names the line.
func (a *App) offerPackages(ctx context.Context, ask bool) {
	pkgs := a.browserNeeds(ctx)
	if len(pkgs) == 0 {
		return
	}
	if ask && a.aptGet("look and clickthrough need a few packages of your Linux: "+strings.Join(pkgs, " ")+". Install them now?",
		pkgs, func() []string { pkgs = a.browserNeeds(ctx); return pkgs }) {
		fmt.Fprintln(a.Out, "✓ kingo-pod installed the packages, and look can show pages now.")
		return
	}
	fmt.Fprintln(a.Err, "! "+lacksPackages(pkgs))
}

// aptGet installs pkgs, which Linux lacks, with sudo apt-get, after the
// student's yes to question; it reports whether need finds nothing missing
// then. A fresh Ubuntu may lack the lists of packages; without them kingo
// cannot tell the new names (…t64) from the old either, so after a failure
// it runs apt-get update and asks need again. Not in a dry run, and not
// without apt-get and sudo.
func (a *App) aptGet(question string, pkgs []string, need func() []string) bool {
	if a.DryRun() || !browser.CanInstall() {
		return false
	}
	yes, err := a.confirmAsked(question, "kingo-pod runs sudo apt-get, which asks for your Linux password.")
	if err != nil || !yes {
		return false
	}
	install := func() error { return a.Terminal("sudo", append([]string{"apt-get", "install", "-y"}, pkgs...)...) }
	if install() != nil && a.Terminal("sudo", "apt-get", "update") == nil {
		if pkgs = need(); len(pkgs) > 0 {
			install()
		}
	}
	return len(need()) == 0
}

// lacksPackages says which packages look and clickthrough lack, with the
// line that installs them.
func lacksPackages(pkgs []string) string {
	return "look and clickthrough need a few packages of your Linux. Install them once: " + browser.InstallLine(pkgs)
}

// freePort asks the system for a port no program uses now; OpenCode's
// server takes it a moment later, inside the sandbox.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// listenCheck reads a command the agent is about to run, as JSON on stdin:
// Claude Code's hook input ({"tool_input": {"command": …}}) or kingo's
// OpenCode plugin's ({"command": …}). A command that would start a server on
// every network card ends in exit code 2 with sandbox.ListenFix, which both
// agents show the model (Claude Code Docs, Hooks: exit code 2 "Blocks the
// tool call"; the plugin throws it). Anything it cannot read passes.
func (a *App) listenCheck() error {
	var in struct {
		Command   string `json:"command"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	json.NewDecoder(io.LimitReader(a.In, 1<<20)).Decode(&in)
	if sandbox.ListensEverywhere(cmp.Or(in.ToolInput.Command, in.Command)) {
		fmt.Fprintln(a.Err, sandbox.ListenFix)
		return exitCode(2)
	}
	return nil
}

// modelUpstream lets a test put a fake model in OpenRouter's place, but only
// on this laptop: KINGO_MODEL_UPSTREAM=http://127.0.0.1:…, or https at an
// address of one of its own network cards, with the test's CA in
// KINGO_MODEL_CA, which it returns too. A route to 127.0.0.1 takes this
// laptop out of NO_PROXY (nono-proxy, server.rs), and nono takes http only
// for 127.0.0.1; so the CI's probes of the apps see what a laptop with the
// real model sees (docs/sandbox.md).
func modelUpstream(getenv func(string) string) (upstream, ca string) {
	v := getenv("KINGO_MODEL_UPSTREAM")
	switch {
	case onThisLaptop(v, false):
		return v, ""
	case ownAddress(v):
		if ca = getenv("KINGO_MODEL_CA"); !filepath.IsAbs(ca) {
			ca = ""
		}
		return v, ca
	}
	return "", ""
}

// ownAddress reports whether v is https://<an address of this laptop's
// network cards>:<port>, read as the HTTP client reads it.
func ownAddress(v string) bool {
	u, err := url.Parse(v)
	if err != nil || u.User != nil || u.Opaque != "" || u.Scheme != "https" || u.Port() == "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && ip != nil && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
