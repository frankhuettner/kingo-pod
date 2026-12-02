package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"time"
)

// On a Mac, Podman's machine forwards the apps' ports with gvproxy, which
// can keep a port after its container is gone (kingo 1.x saw it, 29 Aug
// 2026: 6333 and 6334 still taken after a clean down). The next start then
// finds the port taken. Restarting the machine would free it, but stops
// every other container in it. So kingo asks gvproxy itself to let go of
// that port, and only when no running container publishes it (1.x,
// release_leaked_forwards).

// gvproxyAPI is gvproxy's forwarder, which answers inside the machine at
// its gateway (1.x: "always reachable from INSIDE the machine at the
// gateway IP"; that is how Podman publishes ports there).
const gvproxyAPI = "http://192.168.127.1/services/forwarder"

// localAddr is how a forward's address on the Mac looks: "127.0.0.1:7706".
// Anything else kingo does not hand to the machine's shell.
var localAddr = regexp.MustCompile(`^[0-9a-fA-F.:\[\]]+$`)

// portFree reports whether no program holds port on 127.0.0.1.
func portFree(port int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// freePort fails when another program holds a's port on 127.0.0.1. On a
// Mac, a port that gvproxy kept for a container that is gone it frees
// first.
func (m *Manager) freePort(ctx context.Context, a App, port int) error {
	if portFree(port) {
		return nil
	}
	if m.GOOS == "darwin" && m.releaseForward(ctx, port) && poll(ctx, 2*time.Second, func() bool { return portFree(port) }) {
		m.Say("Freed port %d, which Podman's machine still held for a container that is gone.", port)
		return nil
	}
	return &PortError{App: a.Label, Port: port}
}

// releaseForward asks gvproxy to let go of port, unless a running
// container publishes it, and reports whether it did. When Podman or
// gvproxy cannot say, it does nothing.
func (m *Manager) releaseForward(ctx context.Context, port int) bool {
	used, err := m.published(ctx)
	if err != nil || used[port] {
		return false
	}
	out, err := output(ctx, m.Podman, nil, "machine", "ssh", "--", "curl", "-sf", "--max-time", "3", gvproxyAPI+"/all")
	if err != nil {
		return false
	}
	var forwards []struct {
		Local string `json:"local"`
	}
	if json.Unmarshal(out, &forwards) != nil {
		return false
	}
	freed := false
	for _, f := range forwards {
		_, p, err := net.SplitHostPort(f.Local)
		if err != nil || p != strconv.Itoa(port) || !localAddr.MatchString(f.Local) {
			continue
		}
		// in single quotes: ssh hands the command to the machine's shell
		body := fmt.Sprintf(`'{"local":"%s","protocol":"tcp"}'`, f.Local)
		if _, err := output(ctx, m.Podman, nil, "machine", "ssh", "--", "curl", "-sf", "--max-time", "3", "-X", "POST", "-d", body, gvproxyAPI+"/unexpose"); err == nil {
			freed = true
		}
	}
	return freed
}

// published are the ports on the laptop that running containers publish,
// kingo's and any other's.
func (m *Manager) published(ctx context.Context) (map[int]bool, error) {
	out, err := output(ctx, m.Podman, nil, "ps", "--format", "json")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Ports []struct {
			HostPort int `json:"host_port"`
			Range    int `json:"range"`
		} `json:"Ports"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	used := map[int]bool{}
	for _, k := range raw {
		for _, p := range k.Ports {
			for i := range max(p.Range, 1) {
				used[p.HostPort+i] = true
			}
		}
	}
	return used, nil
}
