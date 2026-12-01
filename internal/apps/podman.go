package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Runner runs Podman's command line. kingo never talks to Podman's socket.
type Runner interface {
	Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error
}

// Podman is the real one.
type Podman struct {
	Path string
	Env  []string // nil: kingo's own
}

func (p Podman) Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, p.Path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = in, out, errOut, p.Env
	return cmd.Run()
}

// ErrNoPodman: Podman is not on this laptop.
var ErrNoPodman = errors.New("Podman is not on this laptop")

// FindPodman finds the podman program: on the PATH, and where its
// installers put it. A right-click starts kingo with a short PATH.
func FindPodman(path string) (string, error) {
	dirs := append(filepath.SplitList(path), "/opt/podman/bin", "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin")
	for _, d := range dirs {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		p := filepath.Join(d, "podman")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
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
		return what + ": " + e.Said
	}
	return what + ": " + e.Err.Error()
}

func (e *PodmanError) Unwrap() error { return e.Err }

// exitCode is the exit code of a podman that ran and failed, or -1.
func exitCode(err error) int {
	var x *exec.ExitError
	if errors.As(err, &x) {
		return x.ExitCode()
	}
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

// Info is what kingo needs to know of this Podman.
type Info struct {
	Version  string
	Rootless bool
}

// ReadInfo asks Podman about itself. It fails when Podman cannot run
// containers now, such as when the Mac's Podman machine is stopped.
func ReadInfo(ctx context.Context, r Runner) (Info, error) {
	out, err := output(ctx, r, nil, "info", "--format", "json")
	if err != nil {
		return Info{}, err
	}
	var raw struct {
		Host struct {
			Security struct {
				Rootless bool `json:"rootless"`
			} `json:"security"`
		} `json:"host"`
		Version struct {
			Version string `json:"Version"`
		} `json:"version"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return Info{}, fmt.Errorf("podman info: %w", err)
	}
	return Info{Version: raw.Version.Version, Rootless: raw.Host.Security.Rootless}, nil
}

// container is a container kingo made, as podman ps shows it.
type container struct {
	Name   string
	ID     string
	State  string // running, exited, created …
	Course string
	App    string
	Config string // the label with the sum of how kingo made it
}

// Labels kingo puts on what it makes, to find its own things.
const (
	labelCourse = "io.kingo.course"
	labelApp    = "io.kingo.app"
	labelConfig = "io.kingo.config"
)

// containers are kingo's containers, of every course.
func containers(ctx context.Context, r Runner) ([]container, error) {
	out, err := output(ctx, r, nil, "ps", "-a", "--filter", "label="+labelCourse, "--format", "json")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Names  []string          `json:"Names"`
		ID     string            `json:"Id"`
		State  string            `json:"State"`
		Labels map[string]string `json:"Labels"`
	}
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &raw); err != nil {
			return nil, fmt.Errorf("podman ps: %w", err)
		}
	}
	var list []container
	for _, c := range raw {
		if len(c.Names) == 0 {
			continue
		}
		list = append(list, container{Name: c.Names[0], ID: c.ID, State: c.State,
			Course: c.Labels[labelCourse], App: c.Labels[labelApp], Config: c.Labels[labelConfig]})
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
