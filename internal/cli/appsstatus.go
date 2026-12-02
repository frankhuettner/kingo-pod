package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/browser"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// appsLook is what status knows of the apps of a project's course (plan of
// step 4, part 4d).
type appsLook struct {
	c       apps.Course
	podman  string // its version
	states  []apps.AppState
	size    uint64   // the room of their images
	missing []string // apps without their image yet
	err     error    // apps.ErrNoPodman, or what Podman said
	done    bool     // Podman answered in time
}

// lookAtApps asks Podman how the apps of p's course are, for at most wait;
// nil when the course has none.
func (a *App) lookAtApps(ctx context.Context, p *project.Project, wait time.Duration) *appsLook {
	if p == nil {
		return nil
	}
	c, err := a.projectApps(p)
	if err != nil {
		return nil
	}
	al := &appsLook{c: c}
	m, err := a.manager(c.Name)
	if err != nil {
		al.err, al.done = err, true
		return al
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if al.podman, al.err = m.Version(ctx); al.err == nil {
		var imagesErr error
		var wg sync.WaitGroup
		wg.Go(func() { al.size, al.missing, imagesErr = m.Images(ctx, c) })
		al.states, al.err = m.States(ctx, c)
		wg.Wait()
		al.err = cmp.Or(al.err, imagesErr)
	}
	al.done = ctx.Err() == nil
	return al
}

// podmanHow says how to get Podman on this laptop.
func (a *App) podmanHow() string {
	if a.GOOS == "darwin" {
		return "the installer from podman.io (once, with your admin password)"
	}
	return browser.InstallLine([]string{"podman"})
}

// appsText is the row Apps of status.
func (a *App) appsText(al *appsLook) string {
	switch {
	case errors.Is(al.err, apps.ErrNoPodman):
		return "need Podman, which is not on this laptop"
	case !al.done:
		return "Podman did not answer in time: kingo apps"
	case al.err != nil:
		return "Podman said: " + al.err.Error()
	}
	var parts []string
	made := false
	for _, s := range al.states {
		parts = append(parts, s.Label+" "+stateWords[s.State])
		made = made || s.State != "not made yet"
	}
	if !made {
		return "not started yet: kc starts them"
	}
	return strings.Join(parts, " · ") + " · kingo apps"
}

// appsFinding is status's line when the apps need the student: without
// Podman, kc starts the agent without them.
func (a *App) appsFinding(al *appsLook) finding {
	if al == nil || !errors.Is(al.err, apps.ErrNoPodman) {
		return finding{}
	}
	return finding{warn, fmt.Sprintf("The apps of %s need Podman, which is not on this laptop: until then, kc starts the agent without them. Get it with %s", al.c.Name, a.podmanHow())}
}

// appsRows are the apps in status --all: Podman's version, the set of
// versions, and each app with its image and state.
func (a *App) appsRows(al *appsLook) []string {
	if al == nil {
		return nil
	}
	if al.err != nil || !al.done {
		return []string{al.c.Name + ": " + a.appsText(al)}
	}
	out := []string{fmt.Sprintf("%s · the versions of kingo %s · Podman %s", al.c.Name, al.c.From, al.podman)}
	for _, s := range al.states {
		img, _ := al.c.Image(s.Name)
		state := stateWords[s.State]
		if slices.Contains(al.missing, s.Name) {
			state += ", not downloaded"
		}
		out = append(out, fmt.Sprintf("%s: %s · port %d · %s", s.Label, img.Repo, s.Port, state))
	}
	return out
}

// imagesRoom is about the room the images of a course with n8n, Langflow
// and PostgreSQL take (probe 4-0: 4.3 GB, Langflow 2.6 GB), with a margin.
const imagesRoom = 5e9

// appsFindings are what the apps of the courses on this laptop need (plan
// of step 4, part 4d): Podman, new enough; under Linux the IDs that
// rootless Podman gives its containers; on a Mac its machine; and room for
// the images not downloaded yet.
func (a *App) appsFindings(ctx context.Context, lk *looked) []finding {
	var cs []apps.Course
	for i := range lk.projects.Projects {
		if c, err := a.projectApps(&lk.projects.Projects[i]); err == nil && !slices.ContainsFunc(cs, func(x apps.Course) bool { return x.Name == c.Name }) {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return nil
	}
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = c.Name
	}
	who := "The apps of " + strings.Join(names, " and ")
	m, err := a.manager(cs[0].Name)
	if err != nil {
		return []finding{{bad, fmt.Sprintf("%s need Podman, which is not on this laptop. Get it with %s", who, a.podmanHow())}}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	v, err := m.Version(ctx)
	if err != nil {
		return []finding{{bad, "Podman does not answer: " + err.Error()}}
	}
	if c, err := version.Compare(v, apps.MinPodman); err == nil && c < 0 {
		return []finding{{bad, fmt.Sprintf("Podman %s is older than %s, which %s need. Get a newer one with %s", v, apps.MinPodman, strings.ToLower(who[:1])+who[1:], a.podmanHow())}}
	}
	out := []finding{{good, "Podman " + v + " runs the apps"}}
	switch a.GOOS {
	case "linux":
		out = append(out, a.subIDsFinding())
	case "darwin":
		out = append(out, a.machineFinding(ctx, m))
	}
	for _, c := range cs {
		_, missing, err := m.Images(ctx, c)
		switch {
		case err != nil || len(missing) == 0:
		case lk.laptop.DiskTotal > 0 && lk.laptop.DiskFree < imagesRoom:
			out = append(out, finding{bad, fmt.Sprintf("The apps of %s are not downloaded yet, and need about 4.3 GB; %s are free. Make room: empty the %s", c.Name, size(lk.laptop.DiskFree, 1e9), trash(a.GOOS))})
		default:
			out = append(out, finding{warn, fmt.Sprintf("The apps of %s are not downloaded yet (about 4.3 GB). kc gets them at its next start, or now: kingo up", c.Name)})
		}
	}
	return out
}

// subIDsFinding: rootless Podman gives each container a range of IDs that
// /etc/subuid and /etc/subgid name for the student; without them it
// cannot start one.
func (a *App) subIDsFinding() finding {
	user := a.Getenv("USER")
	for _, f := range subIDFiles {
		data, _ := os.ReadFile(f)
		if user == "" || !hasSubIDs(data, user) {
			return finding{bad, fmt.Sprintf("Podman needs IDs for your containers in %s, and there are none for %s. Add them: sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 %s", f, cmp.Or(user, "you"), cmp.Or(user, "$USER"))}
		}
	}
	return finding{good, "Your containers have their IDs (/etc/subuid, /etc/subgid)"}
}

// subIDFiles are where Linux keeps them (a test points elsewhere).
var subIDFiles = []string{"/etc/subuid", "/etc/subgid"}

func hasSubIDs(data []byte, user string) bool {
	for _, l := range bytes.Split(data, []byte("\n")) {
		if name, _, ok := bytes.Cut(bytes.TrimSpace(l), []byte(":")); ok && string(name) == user {
			return true
		}
	}
	return false
}

// machineFinding: on a Mac the apps run in Podman's machine.
func (a *App) machineFinding(ctx context.Context, m *apps.Manager) finding {
	list, err := m.Machines(ctx)
	switch {
	case err != nil:
		return finding{warn, "Podman cannot list its machines: " + err.Error()}
	case len(list) == 0:
		return finding{bad, "Podman has no machine yet, where the apps run. Make it once: podman machine init, then: podman machine start"}
	case !slices.ContainsFunc(list, func(x apps.Machine) bool { return x.Running }):
		return finding{warn, fmt.Sprintf("Podman's machine %s does not run, so the apps cannot start. Start it: podman machine start", list[0].Name)}
	}
	return finding{good, "Podman's machine runs"}
}
