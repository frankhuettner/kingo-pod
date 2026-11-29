//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

// The lock cannot be taken off, so the test runs it in a child: this test
// binary again, with KINGO_TEST_LOCK set.
func TestLockUnixSockets(t *testing.T) {
	switch os.Getenv("KINGO_TEST_LOCK") {
	case "parent":
		os.Exit(lockedChecks())
	case "child":
		// started from the locked process: the lock must hold here too
		if _, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
			fmt.Println("child: unix socket:", err)
			os.Exit(9)
		}
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockUnixSockets$")
	cmd.Env = append(os.Environ(), "KINGO_TEST_LOCK=parent")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("locked process failed: %v\n%s", err, out)
	}
}

func lockedChecks() int {
	if err := LockUnixSockets(); err != nil {
		fmt.Println("lock:", err)
		return 3
	}
	if fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0); err == nil || !errors.Is(err, unix.EPERM) {
		fmt.Println("unix dgram socket:", fd, err)
		return 4
	}
	if fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0); err != nil {
		fmt.Println("stream socketpair refused:", err)
		return 5
	} else {
		unix.Close(fds[0])
		unix.Close(fds[1])
	}
	if _, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0); !errors.Is(err, unix.EPERM) {
		fmt.Println("dgram socketpair:", err)
		return 6
	}
	if fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0); err != nil {
		fmt.Println("tcp refused:", err)
		return 7
	} else {
		unix.Close(fd)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestLockUnixSockets$")
	child.Env = append(os.Environ(), "KINGO_TEST_LOCK=child")
	if out, err := child.CombinedOutput(); err != nil {
		fmt.Printf("child: %v\n%s", err, out)
		return 8
	}
	return 0
}

func TestFilterJumps(t *testing.T) {
	for name, m := range machines {
		prog := filterFor(m)
		for i, ins := range prog {
			if ins.Code&0x07 != 0x05 { // only jumps (BPF_JMP) jump
				continue
			}
			if i+1+int(ins.Jt) >= len(prog) || i+1+int(ins.Jf) >= len(prog) {
				t.Errorf("%s: line %d jumps out of the filter", name, i)
			}
		}
		if last := prog[len(prog)-1]; last.Code != opReturn {
			t.Errorf("%s: the filter does not end in a return", name)
		}
	}
}
