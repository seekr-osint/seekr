//go:build !windows

package server

import "syscall"

// diskFree returns the bytes available to unprivileged users on the file
// system holding path. ok is false if it cannot be read.
func diskFree(path string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}
