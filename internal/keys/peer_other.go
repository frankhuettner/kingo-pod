//go:build !darwin && !linux

package keys

import (
	"errors"
	"net"
)

// On other systems kp runs no agent: no session, and so no asker to check.
var errNoPeers = errors.New("kingo-pod checks who asks only on a Mac and under Linux")

func peerPID(net.Conn) (int, error) { return 0, errNoPeers }
func parentPID(int) (int, error)    { return 0, errNoPeers }
func exeOf(int) (string, error)     { return "", errNoPeers }
func argvOf(int) ([]string, error)  { return nil, errNoPeers }
func commOf(int) string             { return "" }
