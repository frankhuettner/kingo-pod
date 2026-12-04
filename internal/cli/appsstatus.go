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
	size    uint64        // the room of their images
	missing []string      // apps without their image yet
	err     error         // apps.ErrNoPodman, or what Podman said
	done    bool          // Podman answered in time
	machine *apps.Machine // a Mac's, where the apps run; nil: none, or not known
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
		if a.GOOS == "darwin" {
			wg.Go(func() {
				if list, err := m.Machines(ctx); err == nil {
					al.machine = apps.TheMachine(list)
				}
			})
		}
		al.states, al.err = m.States(ctx, c)
		wg.Wait()
		al.err = cmp.Or(al.err, imagesErr)
	}
	al.done = ctx.Err() == nil
	return al
}

// newerPodmanHow says how to get a Podman new enough for the apps. Under
// Linux, apt-get gives the one of the Ubuntu: 22.04 has 3.4, 24.04 has
// 4.9.3 (code review of step 5).
func (a *App) newerPodmanHow() string {
	switch {
	case a.GOOS != "linux":
		return "Get a newer one with " + a.podmanHow()
	case a.WSL:
		return "Ubuntu 24.04 has it. To get Ubuntu 24.04, type wsl --install -d Ubuntu-24.04 in Windows' PowerShell. Then paste kingo-pod's line into the new Ubuntu"
	}
	return "On Ubuntu 24.04, sudo apt-get install podman gets one that is new enough. For another Linux, see podman.io/docs/installation"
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
		return "Podman did not answer in time: kp apps"
	case al.err != nil:
		return "Podman said: " + al.err.Error()
	}
	var parts []string
	made := false
	state := map[string]string{}
	for _, s := range al.states {
		state[s.Name] = s.State
		// a sidecar only when something is wrong with it: n8n's runner
		// that stopped while n8n runs (a sidecar comes after its app)
		if s.With != "" && (s.State == "runs" || s.State == state[s.With]) {
			continue
		}
		parts = append(parts, s.Label+" "+stateWords[s.State])
		made = made || s.State != "not made yet"
	}
	if !made {
		return "not started yet: kpc starts them"
	}
	return strings.Join(parts, " · ") + " · kp apps"
}

// appsFinding is status's line when the apps need the student: without
// Podman, kc starts the agent without them; on a Mac, a machine with less
// memory than they want, when the Mac can spare more (total: its memory).
func (a *App) appsFinding(al *appsLook, total uint64) finding {
	switch {
	case al == nil:
	case errors.Is(al.err, apps.ErrNoPodman):
		return finding{warn, fmt.Sprintf("The apps of %s need Podman, which is not on this laptop. Until you get it, kpc starts the agent without the apps. Get it with %s", al.c.Name, a.podmanHow())}
	case al.machine != nil:
		return memoryFinding(al.c, *al.machine, total, true)
	}
	return finding{}
}

// memoryFinding: Podman's machine mc has less memory than c's apps want.
// When the Mac (total) can spare more, the student can give it in kingo
// apps; else doctor (all) says that they may be slow.
func memoryFinding(c apps.Course, mc apps.Machine, total uint64, onlyIfMore bool) finding {
	have, want, limit := int(mc.Memory>>20), apps.MachineMemory(c), apps.MachineCap(total)
	switch {
	case mc.Memory == 0 || have >= want:
		return finding{}
	case len(memorySizes(have, limit, want, c.Name)) > 0: // what kingo apps offers
		return finding{warn, fmt.Sprintf("The apps of %s want %s of memory, and Podman's machine has %s. To give it more, run kp apps and choose Give the apps more memory", c.Name, apps.GiB(want), apps.GiB(have))}
	case onlyIfMore || limit == 0: // the Mac's memory unknown: kingo cannot say
		return finding{}
	}
	return finding{warn, fmt.Sprintf("The apps of %s want %s of memory, and Podman's machine has %s. That is all this Mac can spare, because macOS keeps %s for itself. The apps may be slow. Close the programs that you do not need", c.Name, apps.GiB(want), apps.GiB(have), apps.GiB(apps.MacKeeps))}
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
	out := []string{fmt.Sprintf("%s · the versions of kingo-pod %s · Podman %s", al.c.Name, al.c.From, al.podman)}
	if mc := al.machine; mc != nil {
		state := "stopped"
		if mc.Running {
			state = "runs"
		}
		out = append(out, fmt.Sprintf("Podman's machine %s: %s of memory · %s", mc.Name, apps.GiB(int(mc.Memory>>20)), state))
	}
	for _, s := range al.states {
		img, _ := al.c.Image(s.Name)
		state := stateWords[s.State]
		if slices.Contains(al.missing, s.Name) {
			state += ", not downloaded"
		}
		port := ""
		if s.Port > 0 {
			port = fmt.Sprintf(" · port %d", s.Port)
		}
		out = append(out, fmt.Sprintf("%s: %s%s · %s", s.Label, img.Repo, port, state))
	}
	return out
}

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
		return []finding{{bad, fmt.Sprintf("Podman %s is older than %s, which %s need. %s", v, apps.MinPodman, strings.ToLower(who[:1])+who[1:], a.newerPodmanHow())}}
	}
	out := []finding{{good, "Podman " + v + " runs the apps"}}
	switch a.GOOS {
	case "linux":
		out = append(out, a.subIDsFinding(), a.systemdFinding()) // doctor leaves out an empty one
	case "darwin":
		out = append(out, a.machineFindings(ctx, m, cs, lk.laptop.MemTotal)...)
	}
	for _, c := range cs {
		_, missing, err := m.Images(ctx, c)
		// what the missing images take, as measured (apps.App.Disk); the
		// download needs a margin beside it
		need := apps.DiskNeed(missing)
		switch {
		case err != nil || len(missing) == 0:
		case lk.laptop.DiskTotal > 0 && float64(lk.laptop.DiskFree) < float64(need)*1.2:
			out = append(out, finding{bad, fmt.Sprintf("The apps of %s are not downloaded yet, and they need about %s. Only %s are free. To make room, delete files that you no longer need%s", c.Name, size(uint64(need), 1e9), size(lk.laptop.DiskFree, 1e9), trash(a.GOOS))})
		default:
			out = append(out, finding{warn, fmt.Sprintf("The apps of %s are not downloaded yet. They take about %s. kpc gets them at its next start. To get them now, run: kp up", c.Name, size(uint64(need), 1e9))})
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

// systemdFinding: rootless Podman leans on systemd for the student's
// session and the containers' cgroups (Gesamtbild, step 0: "doctor prüft
// zuerst Uhr, systemd, Podman und Speicher"). A WSL that kingo's line went
// into with wsl --install has it; an older one may not.
func (a *App) systemdFinding() finding {
	if fi, err := os.Stat(systemdDir); err == nil && fi.IsDir() {
		return finding{}
	}
	how := "Start this Linux with systemd, as most Linux systems start. The help of your Linux says how"
	if a.WSL {
		how = "Add the two lines [boot] and systemd=true to /etc/wsl.conf. You can open that file with sudo nano /etc/wsl.conf. Then type wsl --shutdown in Windows' PowerShell, and open Ubuntu again"
	}
	return finding{warn, "systemd does not run in this Linux, and Podman leans on it for your apps. " + how}
}

// systemdDir is there when systemd runs (sd_booted(3); a test points
// elsewhere).
var systemdDir = "/run/systemd/system"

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

// machineFindings: on a Mac the apps run in Podman's machine, which kingo
// makes and starts itself (plan of step 4, part 4e); doctor says how it is,
// and whether it has the memory the apps of cs want (total: the Mac's).
func (a *App) machineFindings(ctx context.Context, m *apps.Manager, cs []apps.Course, total uint64) []finding {
	list, err := m.Machines(ctx)
	mc := apps.TheMachine(list)
	switch {
	case err != nil:
		return []finding{{warn, "Podman cannot list its machines: " + err.Error()}}
	case mc == nil:
		return []finding{{good, "Podman has no machine for the apps yet. kingo-pod makes it when the apps start for the first time"}}
	}
	state := " and runs"
	if !mc.Running {
		state = ". It does not run now, but kpc starts it"
	}
	out := []finding{{good, fmt.Sprintf("Podman's machine %s, where the apps run, has %s of memory%s", mc.Name, apps.GiB(int(mc.Memory>>20)), state)}}
	for _, c := range cs {
		if f := memoryFinding(c, *mc, total, false); f.text != "" {
			out = append(out, f)
		}
	}
	return out
}
