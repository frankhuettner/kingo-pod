//go:build !linux

package sandbox

import "errors"

// On a Mac, nono blocks Unix sockets itself: a profile with a credential
// route lets the agent connect only to nono's proxy (kingo 1.4,
// nono-profile-base.json). The seccomp lock is for Linux and WSL only.

// LockUnixSockets is for Linux only.
func LockUnixSockets() error { return errors.New("the Unix socket lock is for Linux only") }

// ExecLocked is for Linux only.
func ExecLocked(argv, env []string) error { return LockUnixSockets() }
