package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/folder"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/sandbox"
	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// The shortcuts (Skizze, "Befehle"): kc Claude Code, ko OpenCode; y: no
// questions before commands; l: with the student's own login.
var shortcuts = []struct {
	name, agent string
	yolo, login bool
}{
	{"kc", "claude", false, false},
	{"kcy", "claude", true, false},
	{"kcl", "claude", false, true},
	{"kcyl", "claude", true, true},
	{"ko", "opencode", false, false},
	{"koy", "opencode", true, false},
}

func (a *App) agentCmds() []*cobra.Command {
	var out []*cobra.Command
	for _, s := range shortcuts {
		s := s
		out = append(out, &cobra.Command{
			Use:                s.name + " [<folder>] [what the agent gets]",
			Short:              "start " + s.agent + " in the sandbox",
			Hidden:             true, // the help names them on one line: kc · ko
			DisableFlagParsing: true, // everything after the folder goes to the agent
			RunE: func(c *cobra.Command, args []string) error {
				return a.startAgent(c.Context(), s.agent, s.yolo, s.login, args)
			},
		})
	}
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
				return fmt.Errorf("the agent was not started, because the sandbox would not hold without this lock: %w. Send these lines and the output of kingo status --all to your teacher", err)
			}
			if port == "" {
				return lockFailed(sandbox.ExecLocked(args, os.Environ()))
			}
			if len(args) == 0 {
				return usageError{"sandbox-exec: no program to start"}
			}
			if a.GOOS == "linux" {
				if err := sandbox.LockUnixSockets(); err != nil {
					return lockFailed(err)
				}
			}
			secret := make([]byte, 32)
			if _, err := rand.Read(secret); err != nil {
				return err
			}
			env := append(os.Environ(), "OPENCODE_PASSWORD="+hex.EncodeToString(secret))
			code, err := sandbox.RunWithServer(sandbox.Server{
				Argv:  []string{args[0], "serve", "--hostname", "127.0.0.1", "--port", port},
				Ready: "listening on http://127.0.0.1:" + port, // "server listening on http://127.0.0.1:<port>" (OpenCode 2.4.3)
				Wait:  time.Minute,
			}, args, env)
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
	want := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		want, args = args[0], args[1:]
	}
	cwd, err := a.Cwd()
	if err != nil {
		cwd = ""
	}
	if want == "" {
		want = cwd
	}
	dir, err := folder.Check(want, folder.Env{
		Home: a.Places.Home, Cwd: cwd, Path: filepath.SplitList(a.Getenv("PATH")),
		Private: []string{
			a.Places.Config, a.Places.Share, a.Places.State,
			filepath.Join(a.Places.Home, ".config", "nono"), filepath.Join(a.Places.Home, ".local", "state", "nono"),
		},
	})
	if err != nil {
		return err
	}
	if dir.Warning != "" {
		fmt.Fprintln(a.Err, "! "+dir.Warning)
	}

	req := agent.Request{Agent: name, Yolo: yolo, Login: login, Dir: dir.Dir, Args: args, Project: filepath.Base(dir.Dir)}
	port := 0
	if name == "opencode" {
		if port, err = freePort(); err != nil {
			return fmt.Errorf("no free port for OpenCode's server: %w", err)
		}
	}
	if !login {
		k, err := a.keyFor(ctx)
		if err != nil {
			return err
		}
		req.KeyID = k.ID()
	}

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
	plan, err := agent.Build(req, agent.Env{
		Places: a.Places, GOOS: a.GOOS, Kingo: self, Nono: nono, Program: prog,
		NonoList: s.NonoList, Upstream: modelUpstream(a.Getenv), Parent: a.Environ(), WSL: a.WSL,
		ServerPort: port,
	})
	if err != nil {
		return err
	}
	if _, err := plan.Prepare(); err != nil {
		return err
	}
	if a.DryRun() {
		fmt.Fprint(a.Out, "dry run: kingo would start "+name+", "+plan.Show())
		return nil
	}
	if login {
		unlock, err := a.loginLock()
		if err != nil {
			return err
		}
		_ = unlock // the lock stays with nono's process: exec keeps the process number
	}
	if err := os.Chdir(plan.Dir); err != nil {
		return err
	}
	a.Log.Info("start", "agent", name, "yolo", yolo, "login", login)
	return a.Exec(plan.Argv[0], plan.Argv, plan.Env)
}

// keyFor picks the OpenRouter key and checks it in a few seconds; without
// an answer the agent starts anyway (Runde 34: offline is fine).
func (a *App) keyFor(ctx context.Context) (keys.Key, error) {
	f, checks, err := a.loadKeys()
	if err != nil {
		return keys.Key{}, err
	}
	var mine []keys.Key
	for _, k := range f.Keys {
		if k.Kind == "openrouter" {
			mine = append(mine, k)
		}
	}
	if len(mine) == 0 {
		return keys.Key{}, errors.New("you have no key for the model yet. Add one: kingo keys add \"course key\"")
	}
	k := mine[0] // one key per kind per project comes with kingo projects (2d)
	if a.DryRun() {
		return k, nil
	}
	credit, err := a.checkKey(ctx, k, checks, 3*time.Second)
	checks.Save(a.checksFile())
	switch {
	case errors.Is(err, keys.ErrRejected):
		return keys.Key{}, fmt.Errorf("OpenRouter does not accept your key %q any more. Replace it: kingo keys add %q --replace", k.Name, k.Name)
	case errors.Is(err, keys.ErrOffline):
		fmt.Fprintln(a.Err, "! offline, skipped: kingo could not check your key")
	case err != nil:
		fmt.Fprintf(a.Err, "! kingo could not check your key: %v\n", err)
	case credit.Low():
		fmt.Fprintf(a.Err, "! Your key %q: %s\n", k.Name, credit)
	}
	return k, nil
}

// program makes sure the fixed copy is there.
func (a *App) program(ctx context.Context, name string) (string, error) {
	it, err := versions.Item(name, versions.Platform())
	if err != nil {
		return "", err
	}
	if it.Have(a.Places.Share) || a.DryRun() {
		return it.Program(a.Places.Share), nil
	}
	fmt.Fprintf(a.Err, "Getting %s %s, once …\n", label(name), it.Version)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	return fetch.Get(ctx, a.HTTP, it, a.Places.Share, a.Places.Cache)
}

func label(name string) string {
	switch name {
	case "claude":
		return "Claude Code"
	case "opencode":
		return "OpenCode"
	}
	return name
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

// modelUpstream lets a test put a fake model in OpenRouter's place, but only
// on this laptop (KINGO_MODEL_UPSTREAM=http://127.0.0.1:…).
func modelUpstream(getenv func(string) string) string {
	if v := getenv("KINGO_MODEL_UPSTREAM"); strings.HasPrefix(v, "http://127.0.0.1:") {
		return v
	}
	return ""
}

// loginLock allows one session with the login at a time: two break each
// other's login (nono issues 2087 and 2299; kingo 1.4).
func (a *App) loginLock() (func(), error) {
	path := filepath.Join(a.Places.State, "claude-login.lock")
	if data, err := os.ReadFile(path); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 && syscall.Kill(pid, 0) == nil && pid != os.Getpid() {
			return nil, errors.New("a session with your login is open already. Close it first: two sessions with the same login break each other's login")
		}
	}
	if err := os.MkdirAll(a.Places.State, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return nil, err
	}
	return func() { os.Remove(path) }, nil
}
