package keys

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// ParseProcArgs reads kern.procargs2: the count of the arguments (4
// bytes, little-endian), the program's path, zeros up to the arguments,
// then the arguments, each ended by a zero (the environment follows).
func ParseProcArgs(b []byte) (exe string, args []string, err error) {
	if len(b) < 5 {
		return "", nil, errors.New("kern.procargs2 is too short")
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	rest := b[4:]
	i := bytes.IndexByte(rest, 0)
	if i <= 0 {
		return "", nil, errors.New("no path in kern.procargs2")
	}
	exe, rest = string(rest[:i]), rest[i:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	for len(args) < argc {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			return "", nil, errors.New("kern.procargs2 ends early")
		}
		args, rest = append(args, string(rest[:j])), rest[j+1:]
	}
	return exe, args, nil
}
