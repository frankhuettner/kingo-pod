package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// MinPodman is the oldest Podman kingo runs the apps with: Ubuntu 24.04's,
// as WSL's Ubuntu has it; the CI's jobs apps and sandbox-apps run it.
const MinPodman = "4.9.3"

// Version is Podman's own version ("4.9.3"), which it knows without its
// machine or service.
func (m *Manager) Version(ctx context.Context) (string, error) {
	out, err := output(ctx, m.Podman, nil, "--version")
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(out)) // "podman version 4.9.3"
	if len(f) == 0 {
		return "", &PodmanError{Args: []string{"--version"}, Said: "no answer"}
	}
	return f[len(f)-1], nil
}

// Images says how much room the images of c's apps take on this laptop,
// in bytes, and which apps have none yet.
func (m *Manager) Images(ctx context.Context, c Course) (size uint64, missing []string, err error) {
	for _, a := range c.Apps() {
		img, err := c.Image(a.Name)
		if err != nil {
			return 0, nil, err
		}
		have, err := exists(ctx, m.Podman, "image", img.Ref())
		if err != nil {
			return 0, nil, err
		}
		if !have {
			missing = append(missing, a.Name)
			continue
		}
		out, err := output(ctx, m.Podman, nil, "image", "inspect", "--format", "{{.Size}}", img.Ref())
		if err != nil {
			return 0, nil, err
		}
		n, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
		size += n
	}
	return size, missing, nil
}

// Machine is the Podman machine on a Mac, where the apps run.
type Machine struct {
	Name    string
	Running bool
	Memory  uint64 // bytes
}

// Machines lists Podman's machines (a Mac's; none under Linux).
func (m *Manager) Machines(ctx context.Context) ([]Machine, error) {
	out, err := output(ctx, m.Podman, nil, "machine", "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Name    string          `json:"Name"`
		Running bool            `json:"Running"`
		Memory  json.RawMessage `json:"Memory"` // bytes: a number, or one in a string
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, &PodmanError{Args: []string{"machine", "list"}, Said: err.Error()}
	}
	list := make([]Machine, len(raw))
	for i, r := range raw {
		mem, _ := strconv.ParseUint(strings.Trim(string(r.Memory), `"`), 10, 64)
		list[i] = Machine{Name: strings.TrimSuffix(r.Name, "*"), Running: r.Running, Memory: mem}
	}
	return list, nil
}

// Pull downloads the images of c's apps that are not here yet, all at
// once; Say names each app before and when its image is in.
func (m *Manager) Pull(ctx context.Context, c Course) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	for _, a := range c.Apps() {
		img, err := c.Image(a.Name)
		if err != nil {
			return err
		}
		have, err := exists(ctx, m.Podman, "image", img.Ref())
		if err != nil {
			return err
		}
		if have {
			continue
		}
		m.Say("Getting %s %s …", a.Label, img.Tag)
		wg.Go(func() {
			_, err := output(ctx, m.Podman, nil, "pull", "-q", img.Ref())
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", a.Label, err))
				return
			}
			m.Say("Got %s %s", a.Label, img.Tag)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Leftovers are what Podman holds of the course name: its containers and
// volumes, which kingo marks with the label io.kingo.course.
func (m *Manager) Leftovers(ctx context.Context, name string) (names, volumes []string, err error) {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return nil, nil, err
	}
	for _, k := range list {
		if k.Course == name {
			names = append(names, k.Name)
		}
	}
	out, err := output(ctx, m.Podman, nil, "volume", "ls", "--filter", "label="+labelCourse+"="+name, "--format", "{{.Name}}")
	if err != nil {
		return nil, nil, err
	}
	volumes = strings.Fields(string(out))
	return names, volumes, nil
}

// Remove deletes the apps of the course name and their data: its
// containers, its volumes (workflows, flows, its database), its network,
// and kingo's file with their passwords. What is not there is no error.
func (m *Manager) Remove(ctx context.Context, name string) error {
	ks, vs, err := m.Leftovers(ctx, name)
	if err != nil {
		return err
	}
	if len(ks) > 0 {
		if _, err := output(ctx, m.Podman, nil, append([]string{"rm", "-f", "-t", "10"}, ks...)...); err != nil {
			return err
		}
	}
	if len(vs) > 0 {
		if _, err := output(ctx, m.Podman, nil, append([]string{"volume", "rm", "-f"}, vs...)...); err != nil {
			return err
		}
	}
	net := Course{Name: name}.Network()
	if have, err := exists(ctx, m.Podman, "network", net); err != nil {
		return err
	} else if have {
		if _, err := output(ctx, m.Podman, nil, "network", "rm", net); err != nil {
			return err
		}
	}
	if err := os.Remove(m.Secrets); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Courses are the courses whose apps Podman holds, by their containers and
// volumes.
func (m *Manager) Courses(ctx context.Context) ([]string, error) {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, k := range list {
		names = append(names, k.Course)
	}
	out, err := output(ctx, m.Podman, nil, "volume", "ls", "--filter", "label="+labelCourse, "--format", "json")
	if err != nil {
		return nil, err
	}
	var vols []struct {
		Labels map[string]string `json:"Labels"`
	}
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &vols); err != nil {
			return nil, &PodmanError{Args: []string{"volume", "ls"}, Said: err.Error()}
		}
	}
	for _, v := range vols {
		names = append(names, v.Labels[labelCourse])
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(s string) bool { return s == "" }), nil
}
