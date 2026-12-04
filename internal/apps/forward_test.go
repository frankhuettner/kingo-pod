package apps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
)

// gvproxy is a Mac's Podman whose machine still holds a forward on the
// laptop: a listener, as gvproxy's.
type gvproxy struct {
	mu        sync.Mutex
	calls     []string
	held      net.Listener
	published string // ps --format json
	noSSH     bool   // machine ssh fails
}

func (f *gvproxy) Run(_ context.Context, _ io.Reader, out, errOut io.Writer, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	switch {
	case call == "ps --format json":
		io.WriteString(out, f.published)
	case strings.HasPrefix(call, "machine ssh") && f.noSSH:
		fmt.Fprintln(errOut, "Error: vm podman-machine-default is not running")
		return exitErr(125)
	case strings.HasSuffix(call, gvproxyAPI+"/all"):
		fmt.Fprintf(out, `[{"local":"127.0.0.1:2222","remote":"192.168.127.2:22","protocol":"tcp"},{"local":%q,"remote":"192.168.127.2:7706","protocol":"tcp"}]`, f.held.Addr().String())
	case strings.HasSuffix(call, gvproxyAPI+"/unexpose"):
		f.held.Close()
	}
	return nil
}

func (f *gvproxy) did(part string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, part) {
			n++
		}
	}
	return n
}

func heldPort(t *testing.T) (net.Listener, int) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, l.Addr().(*net.TCPAddr).Port
}

func TestFreePortGvproxyKept(t *testing.T) {
	n8n, _ := Lookup("n8n")
	l, port := heldPort(t)
	f := &gvproxy{held: l, published: `[{"Names":["my-redis"],"Ports":[{"host_ip":"127.0.0.1","container_port":6379,"host_port":6379,"range":1,"protocol":"tcp"}]}]`}
	m, said := macManager(nil, 16<<30)
	m.Podman = f
	if err := m.freePort(context.Background(), n8n, port); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`-X POST -d '{"local":"127.0.0.1:%d","protocol":"tcp"}' %s/unexpose`, port, gvproxyAPI)
	if f.did(body) != 1 || f.did("unexpose") != 1 {
		t.Errorf("calls: %q", f.calls)
	}
	if fmt.Sprint(*said) != fmt.Sprintf("[kingo-pod freed port %d. Podman's machine still held it for a container that is gone.]", port) {
		t.Errorf("said %q", *said)
	}

	t.Run("a running container publishes it", func(t *testing.T) {
		l, port := heldPort(t)
		f := &gvproxy{held: l, published: fmt.Sprintf(`[{"Names":["my-app"],"Ports":[{"host_ip":"127.0.0.1","container_port":80,"host_port":%d,"range":3,"protocol":"tcp"}]}]`, port-2)}
		m, _ := macManager(nil, 16<<30)
		m.Podman = f
		var pe *PortError
		if err := m.freePort(context.Background(), n8n, port); !errors.As(err, &pe) || pe.Port != port {
			t.Errorf("%v", err)
		}
		if f.did("machine ssh") != 0 {
			t.Errorf("asked gvproxy: %q", f.calls)
		}
	})

	t.Run("gvproxy cannot be asked", func(t *testing.T) {
		l, port := heldPort(t)
		f := &gvproxy{held: l, published: "[]", noSSH: true}
		m, _ := macManager(nil, 16<<30)
		m.Podman = f
		if err := m.freePort(context.Background(), n8n, port); err == nil || f.did("unexpose") != 0 {
			t.Errorf("%v %q", err, f.calls)
		}
	})

	t.Run("under Linux no machine holds it", func(t *testing.T) {
		l, port := heldPort(t)
		f := &gvproxy{held: l, published: "[]"}
		m := &Manager{Podman: f, GOOS: "linux", Say: func(string, ...any) {}}
		if err := m.freePort(context.Background(), n8n, port); err == nil || len(f.calls) != 0 {
			t.Errorf("%v %q", err, f.calls)
		}
	})
}

func TestLocalAddr(t *testing.T) {
	for addr, ok := range map[string]bool{"127.0.0.1:7706": true, "[::1]:7706": true, "127.0.0.1:7706'; rm -rf ~; '": false, "localhost:7706": false} {
		if localAddr.MatchString(addr) != ok {
			t.Errorf("%q: %t", addr, !ok)
		}
	}
}
