package mailcopy

import (
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// openIn opens a file below folder for reading, one name of its path at a
// time and never through a link, and only if it is a regular file: opening
// a pipe or a device must neither wait nor do anything.
func openIn(folder *os.File, path string) (*os.File, error) {
	dir := int(folder.Fd())
	parts := strings.Split(path, "/")
	for i, name := range parts {
		if name == "" || name == "." || name == ".." {
			return nil, unix.EINVAL
		}
		flags := unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NOCTTY | unix.O_NONBLOCK
		if i < len(parts)-1 {
			flags |= unix.O_PATH | unix.O_DIRECTORY
		}
		fd, err := unix.Openat(dir, name, flags, 0)
		if i > 0 {
			unix.Close(dir)
		}
		if err != nil {
			return nil, err
		}
		dir = fd
	}
	var st unix.Stat_t
	if err := unix.Fstat(dir, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(dir)
		return nil, unix.EINVAL
	}
	return os.NewFile(uintptr(dir), "a file of the copy"), nil
}
