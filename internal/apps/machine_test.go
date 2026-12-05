package apps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// mac is a Podman on a Mac: its machine and what it answers.
type mac struct {
	mu      sync.Mutex
	calls   []string
	exists  bool
	running bool
	memory  uint64 // bytes
	deaf    bool   // the machine runs but ps does not answer, as after sleep
	hang    bool   // ps waits until the context ends
	stuck   bool   // the machine does not start with the new memory
	setTo   []string
	others  string // ps --format json: what else runs
	ours    string // ps -a --filter label=io.kp.course: kingo-pod's containers
}

func (f *mac) Run(ctx context.Context, _ io.Reader, out, errOut io.Writer, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	fail := func(said string) error {
		fmt.Fprintln(errOut, "Error: "+said)
		return exitErr(125)
	}
	switch {
	case call == "machine list --format json":
		if !f.exists {
			io.WriteString(out, "[]")
			return nil
		}
		fmt.Fprintf(out, `[{"Name":"podman-machine-default*","Default":true,"Running":%t,"Memory":"%d"}]`, f.running, f.memory)
	case strings.HasPrefix(call, "machine init"):
		f.exists, f.running, f.deaf = true, true, false
	case strings.HasPrefix(call, "machine start"):
		if f.running {
			return fail("machine is already running")
		}
		if f.stuck && f.memory != 4<<30 {
			return fail("vfkit exited unexpectedly")
		}
		f.running, f.deaf = true, false
	case strings.HasPrefix(call, "machine stop"):
		f.running = false
	case strings.HasPrefix(call, "machine set --memory"):
		f.setTo = append(f.setTo, args[3])
		var mib uint64
		fmt.Sscan(args[3], &mib)
		f.memory = mib << 20
	case args[0] == "ps" && (!f.running || f.deaf):
		if f.hang {
			f.mu.Unlock()
			<-ctx.Done()
			f.mu.Lock()
			return ctx.Err()
		}
		return fail("unable to connect to Podman socket: failed to connect: dial tcp 127.0.0.1:50123: connect: connection refused")
	case call == "ps --format json":
		io.WriteString(out, f.others)
	case call == "ps -a --filter label=io.kp.course --format json" && f.ours != "":
		io.WriteString(out, f.ours)
	case args[0] == "ps":
		io.WriteString(out, "[]")
	}
	return nil
}

func (f *mac) did(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func macManager(f *mac, total uint64) (*Manager, *[]string) {
	var said []string
	return &Manager{Podman: f, GOOS: "darwin", MemTotal: func() uint64 { return total },
		Say: func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }}, &said
}

func n8nAndLangflow() Course {
	return Course{Name: "abp-2027", On: []string{"n8n", "langflow"}, From: "2.0.0"}
}

func TestMachineMemory(t *testing.T) {
	for _, tc := range []struct {
		on   []string
		want int
	}{
		// n8n brings its runner (part 6b)
		{[]string{"n8n", "langflow"}, 4608},
		{[]string{"langflow"}, 3584},
		{[]string{"n8n"}, 3072},
		{nil, 2048},
	} {
		if got := MachineMemory(Course{On: tc.on, From: "2.0.0"}); got != tc.want {
			t.Errorf("%v: %d, want %d", tc.on, got, tc.want)
		}
	}
	for total, want := range map[uint64]int{0: 0, 8 << 30: 5120, 16 << 30: 13312, 2 << 30: 0} {
		if got := MachineCap(total); got != want {
			t.Errorf("MachineCap(%d) = %d, want %d", total, got, want)
		}
	}
	for mib, want := range map[int]string{4096: "4 GB", 3584: "3.5 GB", 5120: "5 GB"} {
		if got := GiB(mib); got != want {
			t.Errorf("GiB(%d) = %q", mib, got)
		}
	}
}

func TestReadyMakesTheMachine(t *testing.T) {
	for total, want := range map[uint64]string{
		16 << 30: "4608", // what n8n, its runner and Langflow want
		7 << 30:  "4096", // 7 GB - 3 GB
		6 << 30:  "3072", // macOS keeps 3 GB
		4 << 30:  "2048", // but never below Podman's own
		0:        "4608", // memory unknown
	} {
		f := &mac{}
		m, said := macManager(f, total)
		if err := m.Ready(context.Background(), n8nAndLangflow()); err != nil {
			t.Fatal(err)
		}
		if f.did("machine init --memory "+want+" --now") != 1 {
			t.Errorf("%d GB: %v", total>>30, f.calls)
		}
		if len(*said) != 1 || !strings.HasPrefix((*said)[0], "kingo-pod is making Podman's machine, where the apps run. The machine gets ") {
			t.Errorf("said %q", *said)
		}
	}
}

func TestReadyStartsTheMachine(t *testing.T) {
	f := &mac{exists: true, memory: 4 << 30}
	m, said := macManager(f, 16<<30)
	if err := m.Ready(context.Background(), n8nAndLangflow()); err != nil {
		t.Fatal(err)
	}
	if f.did("machine start podman-machine-default") != 1 || f.did("machine init") != 0 || f.did("ps") != 0 {
		t.Errorf("calls: %v", f.calls)
	}
	if fmt.Sprint(*said) != "[kingo-pod is starting Podman's machine, where the apps run …]" {
		t.Errorf("said %q", *said)
	}

	t.Run("a machine that runs and answers is left alone", func(t *testing.T) {
		f.calls = nil
		*said = nil
		if err := m.Ready(context.Background(), n8nAndLangflow()); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(f.calls) != "[machine list --format json ps -q --filter label=io.kp.course]" || len(*said) != 0 {
			t.Errorf("calls %v, said %q", f.calls, *said)
		}
	})

	t.Run("under Linux nothing is asked", func(t *testing.T) {
		f.calls = nil
		m := &Manager{Podman: f, GOOS: "linux"}
		if err := m.Ready(context.Background(), n8nAndLangflow()); err != nil || len(f.calls) != 0 {
			t.Errorf("%v %v", err, f.calls)
		}
	})
}

func TestReadyAfterSleep(t *testing.T) {
	for _, hang := range []bool{false, true} {
		f := &mac{exists: true, running: true, deaf: true, hang: hang, memory: 4 << 30}
		m, said := macManager(f, 16<<30)
		defer func(w time.Duration) { answerWait = w }(answerWait)
		answerWait = 200 * time.Millisecond
		if err := m.Ready(context.Background(), n8nAndLangflow()); err != nil {
			t.Fatal(err)
		}
		if f.did("machine stop podman-machine-default") != 1 || f.did("machine start podman-machine-default") != 1 || f.did("ps") != 2 {
			t.Errorf("hang %t: %v", hang, f.calls)
		}
		if len(*said) != 1 || !strings.Contains((*said)[0], "This can happen after the Mac slept. kingo-pod restarts the machine") {
			t.Errorf("said %q", *said)
		}
	}

	t.Run("still deaf after the restart", func(t *testing.T) {
		f := &mac{exists: true, running: true, deaf: true, memory: 4 << 30}
		m, _ := macManager(f, 16<<30)
		m.Podman = &deafAlways{f}
		err := m.Ready(context.Background(), n8nAndLangflow())
		if err == nil || !strings.Contains(err.Error(), "does not answer, even after a restart") || !strings.Contains(err.Error(), "podman machine stop") {
			t.Errorf("%v", err)
		}
	})
}

// deafAlways is a machine that does not answer, even after a restart.
type deafAlways struct{ *mac }

func (f *deafAlways) Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error {
	err := f.mac.Run(ctx, in, out, errOut, args...)
	f.mu.Lock()
	f.deaf = true
	f.mu.Unlock()
	return err
}

func TestUpOnAMacWithoutMachine(t *testing.T) {
	f := &mac{}
	m, _ := macManager(f, 16<<30)
	m.Podman = &failAfterReady{f}
	err := m.Up(context.Background(), n8nAndLangflow())
	if !errors.Is(err, errEnough) || f.did("machine init") != 1 {
		t.Errorf("%v %v", err, f.calls)
	}
}

// failAfterReady stops Up once it asks for containers: the machine came
// first.
type failAfterReady struct{ *mac }

var errEnough = errors.New("enough")

func (f *failAfterReady) Run(ctx context.Context, in io.Reader, out, errOut io.Writer, args ...string) error {
	if slices.Equal(args[:2], []string{"ps", "-a"}) {
		return errEnough
	}
	return f.mac.Run(ctx, in, out, errOut, args...)
}

func TestStatesWithoutTheMachine(t *testing.T) {
	for _, tc := range []struct {
		f    *mac
		want string
	}{
		{&mac{}, "not made yet"},
		{&mac{exists: true}, "stopped"},
	} {
		m, _ := macManager(tc.f, 16<<30)
		all := len(n8nAndLangflow().Apps())
		states, err := m.States(context.Background(), n8nAndLangflow())
		if err != nil || len(states) != all {
			t.Fatalf("%v %v", states, err)
		}
		for _, s := range states {
			if s.State != tc.want {
				t.Errorf("%s: %s, want %s", s.Name, s.State, tc.want)
			}
		}
		if tc.f.did("ps") != 0 {
			t.Errorf("asked Podman in a machine that does not run: %v", tc.f.calls)
		}
		size, missing, err := m.Images(context.Background(), n8nAndLangflow())
		if tc.want == "not made yet" && (err != nil || size != 0 || len(missing) != all) {
			t.Errorf("without machine: %d %v %v", size, missing, err)
		}
		if tc.f.did("image") != 0 {
			t.Errorf("asked for images in a machine that does not run: %v", tc.f.calls)
		}
		if tc.want == "stopped" && (err != nil || size != 0 || len(missing) != 0) {
			t.Errorf("machine stopped: %d %v %v", size, missing, err)
		}
		if err := m.StopAll(context.Background()); err != nil || tc.f.did("ps") != 0 {
			t.Errorf("StopAll: %v %v", err, tc.f.calls)
		}
	}
}

func TestSetMemory(t *testing.T) {
	// the apps stop first, PostgreSQL last, and then the machine
	f := &mac{exists: true, running: true, memory: 4 << 30, ours: `[{"Names":["kingo-pod-abp-2027-postgres"],"State":"running","Labels":{"io.kp.course":"abp-2027"}},` +
		`{"Names":["kingo-pod-abp-2027-n8n"],"State":"running","Labels":{"io.kp.course":"abp-2027"}}]`}
	m, _ := macManager(f, 16<<30)
	if err := m.SetMemory(context.Background(), 6144); err != nil {
		t.Fatal(err)
	}
	want := []string{"machine list --format json", "machine list --format json", "ps -a --filter label=io.kp.course --format json",
		"stop -t 10 kingo-pod-abp-2027-n8n", "stop -t 10 kingo-pod-abp-2027-postgres", "machine stop podman-machine-default",
		"machine set --memory 6144 podman-machine-default", "machine start podman-machine-default"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls:\n%v\nwant\n%v", f.calls, want)
	}

	t.Run("it does not start with more: it gets its memory back", func(t *testing.T) {
		f := &mac{exists: true, running: true, memory: 4 << 30, stuck: true}
		m, _ := macManager(f, 16<<30)
		err := m.SetMemory(context.Background(), 8192)
		if err == nil || !strings.Contains(err.Error(), "did not start with 8 GB") || !strings.Contains(err.Error(), "It runs again with the memory it had before") {
			t.Errorf("%v", err)
		}
		if !slices.Equal(f.setTo, []string{"8192", "4096"}) || !f.running {
			t.Errorf("set %v, running %t", f.setTo, f.running)
		}
	})

	t.Run("its memory unknown: it gets no 0", func(t *testing.T) {
		f := &mac{exists: true, running: true, stuck: true}
		m, _ := macManager(f, 16<<30)
		err := m.SetMemory(context.Background(), 8192)
		if err == nil || !strings.Contains(err.Error(), "It did not start with the memory it had before either") || !slices.Equal(f.setTo, []string{"8192"}) {
			t.Errorf("%v, set %v", err, f.setTo)
		}
	})

	t.Run("no machine", func(t *testing.T) {
		m, _ := macManager(&mac{}, 16<<30)
		if err := m.SetMemory(context.Background(), 6144); !errors.Is(err, ErrNoMachine) {
			t.Errorf("%v", err)
		}
	})
}

func TestForeign(t *testing.T) {
	f := &mac{exists: true, running: true, others: `[{"Names":["kingo-pod-abp-2027-n8n"],"Labels":{"io.kp.course":"abp-2027"}},{"Names":["my-redis"],"Labels":null}]`}
	m, _ := macManager(f, 16<<30)
	if got, err := m.Foreign(context.Background()); err != nil || fmt.Sprint(got) != "[my-redis]" {
		t.Errorf("%v %v", got, err)
	}
}

func TestTheMachine(t *testing.T) {
	list := []Machine{{Name: "a"}, {Name: "b", Default: true}, {Name: "c", Running: true}}
	for _, tc := range []struct {
		list []Machine
		want string
	}{{list, "c"}, {list[:2], "b"}, {list[:1], "a"}, {nil, ""}} {
		got := TheMachine(tc.list)
		if (got == nil && tc.want != "") || (got != nil && got.Name != tc.want) {
			t.Errorf("%v: %v", tc.list, got)
		}
	}
}
