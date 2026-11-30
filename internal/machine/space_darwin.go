package machine

import "golang.org/x/sys/unix"

// space is the size of the disk of path and what the user may still
// write there; macOS counts blocks in f_bsize (statfs(2)).
func space(path string) (total, free uint64, ok bool) {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return 0, 0, false
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize), true
}
