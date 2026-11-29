package sandbox

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Server is a program the agent needs beside it, inside the same sandbox.
//
// Why (CI, 29 Nov 2026): OpenCode 2 always runs a server. --standalone starts
// it with "--port 0", a port the system picks, and nono lets a program open
// only the ports it names: "Failed to start server. Is port 0 in use?". So
// kingo picks a free port before nono starts, nono opens just that port
// (--open-port), and kingo starts the server on it here. A whole range of
// ports would also let the agent reach other servers on the laptop, such as
// a student's own OpenCode service, which runs commands outside the sandbox.
type Server struct {
	Argv  []string
	Ready string        // the start of a line on its output that says it listens
	Wait  time.Duration // how long it may take
}

// RunWithServer starts the server, waits until it is ready, runs the program
// in the foreground with the terminal, and stops the server when the
// program ends. It returns the program's exit code.
func RunWithServer(s Server, argv, env []string) (int, error) {
	if len(s.Argv) == 0 || len(argv) == 0 {
		return 1, errors.New("no program to start")
	}
	srv := exec.Command(s.Argv[0], s.Argv[1:]...)
	srv.Env = env
	// One pipe of our own for both outputs. Not StdoutPipe: Wait would close
	// it while the last lines are still in it. Not a buffer for stderr:
	// Wait would then also wait for every program the server started.
	out, w, err := os.Pipe()
	if err != nil {
		return 1, err
	}
	defer out.Close()
	var tail lastLines
	srv.Stdout, srv.Stderr = w, w
	err = srv.Start()
	w.Close()
	if err != nil {
		return 1, fmt.Errorf("cannot start %s: %w", s.Argv[0], err)
	}
	exited := make(chan struct{})
	go func() { srv.Wait(); close(exited) }()
	stop := func() {
		srv.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			srv.Process.Kill()
			<-exited
		}
	}

	ready, read := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(out)
		said := false
		for sc.Scan() {
			line := sc.Text()
			tail.Write([]byte(line + "\n"))
			if !said && strings.Contains(line, s.Ready) {
				said = true
				close(ready)
			}
		}
		io.Copy(io.Discard, out)
	}()
	select {
	case <-ready:
	case <-exited:
		select {
		case <-read:
		case <-time.After(time.Second):
		}
		return 1, fmt.Errorf("the server of %s ended before it was ready:\n%s", s.Argv[0], tail.String())
	case <-time.After(s.Wait):
		stop()
		return 1, fmt.Errorf("the server of %s was not ready after %s:\n%s", s.Argv[0], s.Wait, tail.String())
	}

	// Ctrl-C reaches every program in the terminal's group: the agent
	// decides what it means, kingo stays to stop the server afterwards.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(sigs)

	prog := exec.Command(argv[0], argv[1:]...)
	prog.Env = env
	prog.Stdin, prog.Stdout, prog.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := prog.Start(); err != nil {
		stop()
		return 1, fmt.Errorf("cannot start %s: %w", argv[0], err)
	}
	done := make(chan error, 1)
	go func() { done <- prog.Wait() }()
	var waitErr error
	for waiting := true; waiting; {
		select {
		case waitErr = <-done:
			waiting = false
		case sig := <-sigs:
			if sig != os.Interrupt && sig != syscall.SIGQUIT {
				prog.Process.Signal(sig) // the terminal closed, or someone ends kingo
			}
		}
	}
	stop()
	var ee *exec.ExitError
	switch {
	case waitErr == nil:
		return 0, nil
	case errors.As(waitErr, &ee):
		return ee.ExitCode(), nil
	}
	return 1, waitErr
}

// lastLines keeps the last few lines a server wrote, for the message when
// it does not start.
type lastLines struct {
	mu    sync.Mutex
	lines []string
	part  string
}

func (l *lastLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := l.part + string(p)
	parts := strings.Split(text, "\n")
	l.part = parts[len(parts)-1]
	l.lines = append(l.lines, parts[:len(parts)-1]...)
	if len(l.lines) > 20 {
		l.lines = l.lines[len(l.lines)-20:]
	}
	return len(p), nil
}

func (l *lastLines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(append(append([]string{}, l.lines...), l.part), "\n")
}
