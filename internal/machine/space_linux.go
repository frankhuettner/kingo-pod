package machine

import "golang.org/x/sys/unix"

// space is the size of the disk of path and what the user may still
// write there. Linux counts blocks in f_frsize (statfs(2)).
func space(path string) (total, free uint64, ok bool) {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return 0, 0, false
	}
	unit := uint64(st.Frsize)
	if unit == 0 {
		unit = uint64(st.Bsize)
	}
	return st.Blocks * unit, st.Bavail * unit, true
}
