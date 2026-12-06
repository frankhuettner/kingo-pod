package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
)

// Runner runs Podman's command line. kingo never talks to Podman's socket.
type Runner interface {
	Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error
}

// Podman is the real one: the program at Path.
type Podman struct {
	Path string
	// Alone: in a process group of its own, which Ctrl-C in the terminal
	// does not reach: a backup goes on while the student works with the
	// agent and presses Ctrl-C there.
	Alone bool
}

func (p Podman) Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, p.Path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut
	if p.Alone {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	return cmd.Run()
}

// Alone is m with its Podman in a process group of its own (Podman.Alone),
// if it is the real one.
func (m *Manager) Alone() *Manager {
	p, ok := m.Podman.(Podman)
	if !ok {
		return m
	}
	c := *m
	p.Alone = true
	c.Podman = p
	return &c
}

// ErrNoPodman: Podman is not on this laptop.
var ErrNoPodman = errors.New("Podman is not on this laptop")

// FindPodman finds the podman program: on the PATH, and where its
// installers put it. A right-click starts kingo with a short PATH.
func FindPodman(path string) (string, error) {
	if p := shell.LookPath("podman", path+":/opt/podman/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin"); p != "" {
		return p, nil
	}
	return "", ErrNoPodman
}

// output runs podman and returns what it printed. Its error names the
// command and Podman's last words.
func output(ctx context.Context, r Runner, in io.Reader, args ...string) ([]byte, error) {
	var out, errOut bytes.Buffer
	if err := r.Run(ctx, in, &out, &errOut, args...); err != nil {
		return out.Bytes(), &PodmanError{Args: args, Said: lastWords(errOut.String()), Err: err}
	}
	return out.Bytes(), nil
}

// PodmanError is a podman command that failed.
type PodmanError struct {
	Args []string
	Said string
	Err  error
}

func (e *PodmanError) Error() string {
	what := "podman " + strings.Join(e.Args[:min(2, len(e.Args))], " ")
	if e.Said != "" {
		return what + " failed: " + e.Said
	}
	return what + " failed: " + e.Err.Error()
}

func (e *PodmanError) Unwrap() error { return e.Err }

// exitCode is the exit code of a podman that ran and failed, or -1
// (*exec.ExitError has ExitCode).
func exitCode(err error) int {
	var f interface{ ExitCode() int }
	if errors.As(err, &f) {
		return f.ExitCode()
	}
	return -1
}

// lastWords is the last line of what Podman said, without "Error: ".
func lastWords(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	last = strings.TrimPrefix(last, "Error: ")
	if len(last) > 400 {
		last = last[:400] + " …"
	}
	return last
}

// container is a container kingo made, as podman ps shows it.
type container struct {
	Name     string
	State    string // running, exited, created …
	ExitCode int    // how it ended last: 137 when Podman killed it
	Course   string
	Config   string // the label with the sum of how kingo made it
	Image    string // as podman run named it: "docker.io/n8nio/n8n@sha256:…"
	Port     int    // the first port it publishes on the laptop; 0: none
	// HeldPort: Up stopped it a moment ago, so its port may still be held
	// (gvproxy on a Mac) when it is made anew
	HeldPort bool
}

// Labels kingo puts on what it makes, to find its own things.
const (
	labelCourse = "io.kp.course"
	labelApp    = "io.kp.app"
	labelConfig = "io.kp.config"
)

// psRow is a container as podman ps --format json shows it.
type psRow struct {
	Names    []string          `json:"Names"`
	State    string            `json:"State"`
	ExitCode int               `json:"ExitCode"`
	Image    string            `json:"Image"`
	Labels   map[string]string `json:"Labels"`
	Ports    []struct {
		HostPort int `json:"host_port"`
		Range    int `json:"range"`
	} `json:"Ports"`
}

// ps are the containers podman ps args shows: those that run, with -a all.
func ps(ctx context.Context, r Runner, args ...string) ([]psRow, error) {
	out, err := output(ctx, r, nil, slices.Concat([]string{"ps"}, args, []string{"--format", "json"})...)
	if err != nil {
		return nil, err
	}
	var rows []psRow
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &rows); err != nil {
			return nil, fmt.Errorf("kingo-pod cannot read the answer of podman ps: %w", err)
		}
	}
	return slices.DeleteFunc(rows, func(c psRow) bool { return len(c.Names) == 0 }), nil
}

// containers are kingo's containers, of every course.
func containers(ctx context.Context, r Runner) ([]container, error) {
	rows, err := ps(ctx, r, "-a", "--filter", "label="+labelCourse)
	if err != nil {
		return nil, err
	}
	var list []container
	for _, c := range rows {
		k := container{Name: c.Names[0], State: c.State, ExitCode: c.ExitCode, Course: c.Labels[labelCourse], Config: c.Labels[labelConfig], Image: c.Image}
		if len(c.Ports) > 0 {
			k.Port = c.Ports[0].HostPort
		}
		list = append(list, k)
	}
	return list, nil
}

// exists runs "podman <what> exists <name>": true, false, or an error when
// Podman could not say.
func exists(ctx context.Context, r Runner, what, name string) (bool, error) {
	_, err := output(ctx, r, nil, what, "exists", name)
	switch {
	case err == nil:
		return true, nil
	case exitCode(err) == 1:
		return false, nil
	}
	return false, err
}
