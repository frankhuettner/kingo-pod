package keys

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// peerPID is the process at the other end of a Unix socket (LOCAL_PEERPID).
func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a Unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var serr error
	if err := raw.Control(func(fd uintptr) { pid, serr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID) }); err != nil {
		return 0, err
	}
	return pid, serr
}

// commOf is a process's name.
func commOf(pid int) string {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return ""
	}
	return unix.ByteSliceToString(kp.Proc.P_comm[:])
}

func parentPID(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(kp.Eproc.Ppid), nil
}

// exeOf reads the program's path from kern.procargs2.
func exeOf(pid int) (string, error) {
	exe, _, err := procArgs(pid)
	return exe, err
}

// argvOf reads the arguments from kern.procargs2.
func argvOf(pid int) ([]string, error) {
	_, args, err := procArgs(pid)
	return args, err
}

func procArgs(pid int) (string, []string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", nil, err
	}
	return ParseProcArgs(b)
}
