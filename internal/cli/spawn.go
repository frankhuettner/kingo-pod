package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// spawn runs a program in dir and waits for it: nono, or sh for a course's
// command. kingo used to replace itself
// with nono (exec); now it waits, to commit after the session.
//
// Ctrl-C reaches nono and the agent from the terminal itself, so kingo
// only keeps it from ending kingo: a handler, not "ignore", which a child
// would inherit. A request to end (SIGTERM, SIGHUP when the terminal
// closes) goes on to nono, and kingo commits once it has ended.
func spawn(dir, path string, argv, env []string) (int, error) {
	cmd := &exec.Cmd{Path: path, Args: argv, Env: env, Dir: dir, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-sigs:
				if s == syscall.SIGTERM || s == syscall.SIGHUP {
					cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return 0, err
}

// openFolder shows a folder: the Finder on a Mac, the Explorer under WSL,
// the file manager under Linux.
func (a *App) openFolder(dir string) error {
	if a.WSL { // Windows' explorer knows no Linux path
		cmd := exec.Command(a.explorer(), ".")
		cmd.Dir = dir
		return detach(cmd)
	}
	return a.open(dir)
}

// openURL shows a page in the student's browser: under WSL, Windows'.
func (a *App) openURL(url string) error {
	if a.WSL {
		return detach(exec.Command(a.explorer(), url))
	}
	return a.open(url)
}

// explorer is Windows' Explorer, by its full path when Windows is found,
// else by its name on the PATH.
func (a *App) explorer() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return cmp.Or(a.winProgram(ctx, winExplorer), "explorer.exe")
}

// open hands target to the system's opener, as a double-click would.
func (a *App) open(target string) error {
	if a.GOOS == "darwin" {
		return detach(exec.Command("open", target))
	}
	return detach(exec.Command("xdg-open", target))
}

// detach starts cmd and does not wait for it.
func detach(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// output runs a helper of the system and returns what it wrote to stdout
// (App.Output). Once ctx ends, a pipe that a child of it still holds keeps
// kp waiting one second at most.
func output(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// command runs a helper of the system and waits for it.
func command(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil && len(out) > 0 {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return err
}
