//go:build linux

package panelstate

import "golang.org/x/sys/unix"

// freeBytes is what the panel's user may still write to dir's filesystem.
func freeBytes(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Frsize), nil
}
