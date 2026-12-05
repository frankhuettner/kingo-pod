package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// On a Mac the apps run in Podman's machine, a small Linux that Podman
// starts (plan of step 4, part 4e). kingo makes it, starts it, and gives it
// more memory when the student asks (Skizze, step 0: „die Podman-Maschine
// mit dem Speicher des Kurses legt kingo an“).

// Machine is the Podman machine on a Mac, where the apps run.
type Machine struct {
	Name    string
	Default bool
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
		Default bool            `json:"Default"`
		Running bool            `json:"Running"`
		Memory  json.RawMessage `json:"Memory"` // bytes: a number, or one in a string
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, &PodmanError{Args: []string{"machine", "list"}, Said: err.Error()}
	}
	list := make([]Machine, len(raw))
	for i, r := range raw {
		mem, _ := strconv.ParseUint(strings.Trim(string(r.Memory), `"`), 10, 64)
		list[i] = Machine{Name: strings.TrimSuffix(r.Name, "*"), Default: r.Default, Running: r.Running, Memory: mem}
	}
	return list, nil
}

// TheMachine is the machine the apps use: the one that runs (Podman runs
// one at a time: "Only one Podman managed VM can be active at a time",
// podman-machine-start(1)), else the default one, else the first; nil
// when there is none.
func TheMachine(list []Machine) *Machine {
	for _, ok := range []func(Machine) bool{
		func(x Machine) bool { return x.Running },
		func(x Machine) bool { return x.Default },
		func(Machine) bool { return true },
	} {
		if i := slices.IndexFunc(list, ok); i >= 0 {
			return &list[i]
		}
	}
	return nil
}

// MachineMemory is the memory, in MiB, that Podman's machine wants for c's
// apps, the sum of their Memory: what kingo 1.x measured for its modes (5
// Sep 2026; mode_mem_mb): n8n and Langflow 4096 (mode abp, which had more),
// Langflow 3584, n8n 2560; PostgreSQL alone gets Podman's 2048 (podman
// machine init --help, Podman 5.4.1: "Memory in MiB", default 2048).
func MachineMemory(c Course) int {
	mib := 0
	for _, a := range c.Apps() {
		mib += a.Memory
	}
	return mib
}

// MacKeeps is the memory, in MiB, that macOS keeps for itself: kingo gives
// the machine no more than the rest (kingo 1.x, mode_cap_mb).
const MacKeeps = 3072

// MachineCap is the most memory, in MiB, that the machine may get on a Mac
// with total bytes of memory; 0 when total is unknown.
func MachineCap(total uint64) int {
	if total == 0 {
		return 0
	}
	return max(int(total>>20)-MacKeeps, 0)
}

// GiB says mib as the student reads it: "4 GB", "3.5 GB".
func GiB(mib int) string {
	return strconv.FormatFloat(float64(mib)/1024, 'f', -1, 64) + " GB"
}

// answerWait is how long kingo waits for Podman's machine to answer.
var answerWait = 30 * time.Second

// Ready makes sure that Podman can run c's apps. Under Linux it can. On a
// Mac they run in Podman's machine: kingo makes it when there is none,
// with the memory c's apps want; starts it when it stopped; and restarts
// it when it runs but does not answer, as after the Mac slept (kingo 1.x
// saw that, and only named the commands).
func (m *Manager) Ready(ctx context.Context, c Course) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	if m.GOOS != "darwin" {
		return nil
	}
	list, err := m.Machines(ctx)
	if err != nil {
		return err
	}
	mc := TheMachine(list)
	if mc == nil {
		mib := MachineMemory(c)
		if limit := MachineCap(m.memTotal()); limit > 0 {
			mib = max(min(mib, limit), 2048)
		}
		m.say("kingo-pod is making Podman's machine, where the apps run. The machine gets %s of memory. kingo-pod does this only once, and it takes a few minutes …", GiB(mib))
		_, err := output(ctx, m.Podman, nil, "machine", "init", "--memory", strconv.Itoa(mib), "--now")
		return err
	}
	if !mc.Running {
		m.say("kingo-pod is starting Podman's machine, where the apps run …")
		_, err := output(ctx, m.Podman, nil, "machine", "start", mc.Name)
		return err
	}
	if m.podmanAnswers(ctx) == nil {
		return nil
	}
	m.say("Podman's machine is running, but it does not answer. This can happen after the Mac slept. kingo-pod restarts the machine …")
	if err := m.restart(ctx, mc.Name); err != nil {
		return err
	}
	if err := m.podmanAnswers(ctx); err != nil {
		return fmt.Errorf("Podman's machine does not answer, even after a restart: %w. Try these two commands: podman machine stop, then podman machine start", err)
	}
	return nil
}

// podmanAnswers asks Podman, in its machine, for kingo's containers, and waits
// for no longer than answerWait.
func (m *Manager) podmanAnswers(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	_, err := output(ctx, m.Podman, nil, "ps", "-q", "--filter", "label="+labelCourse)
	return err
}

// restart stops the machine name and starts it again.
func (m *Manager) restart(ctx context.Context, name string) error {
	if _, err := output(ctx, m.Podman, nil, "machine", "stop", name); err != nil {
		return err
	}
	_, err := output(ctx, m.Podman, nil, "machine", "start", name)
	return err
}

// memTotal is the laptop's memory in bytes; 0 when unknown.
func (m *Manager) memTotal() uint64 {
	if m.MemTotal == nil {
		return 0
	}
	return m.MemTotal()
}

// machineState says, on a Mac, whether the apps cannot run now because
// Podman's machine does not: "none" when there is no machine yet,
// "stopped" when it does not run; "" when it runs, and under Linux.
func (m *Manager) machineState(ctx context.Context) (string, error) {
	if m.GOOS != "darwin" {
		return "", nil
	}
	list, err := m.Machines(ctx)
	if err != nil {
		return "", err
	}
	switch mc := TheMachine(list); {
	case mc == nil:
		return "none", nil
	case !mc.Running:
		return "stopped", nil
	}
	return "", nil
}

// Foreign are the running containers that are not kingo's: a restart of
// the machine stops them too.
func (m *Manager) Foreign(ctx context.Context) ([]string, error) {
	rows, err := ps(ctx, m.Podman)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, k := range rows {
		if _, ours := k.Labels[labelCourse]; !ours {
			names = append(names, k.Names[0])
		}
	}
	return names, nil
}

// ErrNoMachine: there is no machine yet whose memory could change.
var ErrNoMachine = errors.New("Podman has no machine yet. kingo-pod makes it when you start the apps with: kp up")

// SetMemory gives Podman's machine mib of memory. Podman changes it only
// while the machine stands still ("unable to change settings unless vm is
// stopped", pkg/machine/apple of Podman 5), so the machine and all in it
// stop for a moment. When it does not start with mib, it gets its memory
// back (kingo 1.x, resize_machine).
func (m *Manager) SetMemory(ctx context.Context, mib int) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	list, err := m.Machines(ctx)
	if err != nil {
		return err
	}
	mc := TheMachine(list)
	if mc == nil {
		return ErrNoMachine
	}
	had := strconv.FormatUint(mc.Memory>>20, 10)
	if mc.Running {
		// the apps first, each in its time and PostgreSQL last (stopEach):
		// the machine's own stop ends them all at once. What does not stop
		// here, the machine's stop ends, as before.
		m.StopAll(ctx)
		if _, err := output(ctx, m.Podman, nil, "machine", "stop", mc.Name); err != nil {
			return err
		}
	}
	if _, err := output(ctx, m.Podman, nil, "machine", "set", "--memory", strconv.Itoa(mib), mc.Name); err != nil {
		if _, again := output(ctx, m.Podman, nil, "machine", "start", mc.Name); again != nil {
			return fmt.Errorf("%w. The machine did not start again either. Try: podman machine start", err)
		}
		return err
	}
	_, err = output(ctx, m.Podman, nil, "machine", "start", mc.Name)
	if err == nil {
		return nil
	}
	if had != "0" {
		output(ctx, m.Podman, nil, "machine", "set", "--memory", had, mc.Name)
	}
	if _, again := output(ctx, m.Podman, nil, "machine", "start", mc.Name); again != nil {
		return fmt.Errorf("Podman's machine did not start with %s: %w. It did not start with the memory it had before either. Try: podman machine start", GiB(mib), err)
	}
	return fmt.Errorf("Podman's machine did not start with %s: %w. It runs again with the memory it had before", GiB(mib), err)
}
