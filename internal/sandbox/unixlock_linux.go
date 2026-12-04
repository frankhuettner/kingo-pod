//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Why this lock exists (kingo 1.4, setup/claude/no_unix_sockets.py, after
// Greg's mail of 13 Nov 2026): under Linux nono keeps the agent away from
// files, but Landlock does not look at connect(2), and nono's own guard needs
// seccomp user notification, which WSL2 lacks. Docker, Podman's API socket
// and the systemd user manager listen on Unix sockets outside the sandbox;
// one `docker run -v /home:/h …` from inside would reach every file.
//
// The lock is a plain seccomp filter. The kernel keeps it on this process
// and on everything started from it; nothing can take it off. It refuses:
//   - socket(AF_UNIX, …): no new Unix socket to connect or bind
//   - socketpair(AF_UNIX, SOCK_DGRAM, …): a datagram socket can send to a path
//   - io_uring_setup: io_uring can open sockets without the calls above
//   - every call in another calling convention (32-bit on a 64-bit kernel)
// Pipes and socketpair(AF_UNIX, SOCK_STREAM) stay: programs start programs
// with them. Network sockets stay: the agent reaches its model through TCP.

type machine struct {
	arch                           uint32
	socket, socketpair, ioUringSet uint32
}

// The kernel's name for each processor in a filter, and its numbers for
// socket, socketpair and io_uring_setup (the same as no_unix_sockets.py).
var machines = map[string]machine{
	"amd64": {unix.AUDIT_ARCH_X86_64, 41, 53, 425},
	"arm64": {unix.AUDIT_ARCH_AARCH64, 198, 199, 425},
}

const (
	opLoad    = 0x20 // BPF_LD | BPF_W | BPF_ABS
	opEqual   = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	opAtLeast = 0x35 // BPF_JMP | BPF_JGE | BPF_K
	opAnd     = 0x54 // BPF_ALU | BPF_AND | BPF_K
	opReturn  = 0x06 // BPF_RET | BPF_K
	retAllow  = 0x7FFF0000
	retErrno  = 0x00050000
	x32Bit    = 0x40000000 // x86-64: calls of the x32 convention carry this bit
	sockDgram = 2
)

type line struct {
	label   string
	op      uint16
	value   uint32
	yes, no string
}

// assemble turns labelled lines into a filter; a jump counts from the next line.
func assemble(lines []line) []unix.SockFilter {
	at := map[string]int{}
	for i, l := range lines {
		if l.label != "" {
			at[l.label] = i
		}
	}
	jump := func(from int, to string) uint8 {
		if to == "" {
			return 0
		}
		return uint8(at[to] - from - 1)
	}
	out := make([]unix.SockFilter, len(lines))
	for i, l := range lines {
		out[i] = unix.SockFilter{Code: l.op, Jt: jump(i, l.yes), Jf: jump(i, l.no), K: l.value}
	}
	return out
}

func filterFor(m machine) []unix.SockFilter {
	return assemble([]line{
		{"", opLoad, 4, "", ""}, // the calling convention
		{"", opEqual, m.arch, "number", "no_such_call"},
		{"number", opLoad, 0, "", ""}, // the number of the call
		{"", opAtLeast, x32Bit, "no_such_call", "io_uring"},
		{"io_uring", opEqual, m.ioUringSet, "no_such_call", "socket"},
		{"socket", opEqual, m.socket, "family", "socketpair"},
		{"socketpair", opEqual, m.socketpair, "pair_family", "allow"},
		{"family", opLoad, 16, "", ""}, // socket(family, …)
		{"", opEqual, unix.AF_UNIX, "refuse", "allow"},
		{"pair_family", opLoad, 16, "", ""}, // socketpair(family, type, …)
		{"", opEqual, unix.AF_UNIX, "pair_type", "allow"},
		{"pair_type", opLoad, 24, "", ""},
		{"", opAnd, 0xF, "", ""}, // the type without its flags
		{"", opEqual, sockDgram, "refuse", "allow"},
		{"allow", opReturn, retAllow, "", ""},
		{"refuse", opReturn, retErrno | uint32(unix.EPERM), "", ""},        // "Operation not permitted"
		{"no_such_call", opReturn, retErrno | uint32(unix.ENOSYS), "", ""}, // "Function not implemented": programs do without
	})
}

// LockUnixSockets puts the filter on this process, on all its threads, and
// checks that a Unix socket no longer opens.
func LockUnixSockets() error {
	m, ok := machines[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("the lock does not know the processor %s", runtime.GOARCH)
	}
	prog := filterFor(m)
	runtime.LockOSThread() // the thread that execs keeps the filter
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("the kernel refused no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER,
		unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog))); errno != 0 {
		return fmt.Errorf("the kernel refused the filter: %w", errno)
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.Close(fd)
		return errors.New("a Unix socket still opens")
	}
	if !errors.Is(err, unix.EPERM) {
		return fmt.Errorf("a Unix socket fails, but not as the lock says: %w", err)
	}
	return nil
}

// ExecLocked locks the Unix sockets and replaces kingo with the program.
// It returns only when something failed: then the agent does not start,
// because the sandbox would not hold without the lock.
func ExecLocked(argv, env []string) error {
	if len(argv) == 0 {
		return errors.New("there is no program to start")
	}
	if err := LockUnixSockets(); err != nil {
		return err
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return fmt.Errorf("kingo-pod cannot find %s: %w", argv[0], err)
	}
	return unix.Exec(path, argv, env)
}
