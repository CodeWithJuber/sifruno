//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"os"
	"regexp"

	"golang.org/x/sys/unix"

	"sifruno/internal/olsweb"
)

// vhostConfigName matches the files a site's vhost directory holds: the
// config the broker writes, the temporary name writeAt renames over it, and
// the copies OpenLiteSpeed 1.9.4 makes beside every config it reads
// (src/main/plainconf.cpp): <name>.txt, its own reading of the file
// (parseFile), and with WebAdmin on <name>0 and, where rcs is installed,
// <name>0,v (checkInFile).
var vhostConfigName = regexp.MustCompile(`^vhconf\.conf(\.sifruno-new|\.txt|0|0,v)?$`)

// siteLogName matches a site's access and error logs and the copies
// OpenLiteSpeed 1.9.4 rotates them into: <name>.YYYY_MM_DD, then .01, .02
// and so on when that name is taken, each with .gz when the vhost compresses
// them (archiveFile in src/log4cxx/logrotate.cpp).
var siteLogName = regexp.MustCompile(`^(access|error)\.log(\.[0-9]{4}_[0-9]{2}_[0-9]{2}(\.[0-9]{2,4})?)?(\.gz)?$`)

// RemoveSiteVhost removes conf/vhosts/sifruno-<site>. It walks from the
// server root by handle and requires of conf and vhosts what writeSites
// does, so the web server's user cannot have put another directory there.
func (n *linuxSystem) RemoveSiteVhost(ctx context.Context, id string) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	dir, e := openRootDir(olsweb.ServerRoot)
	if e != nil {
		return e
	}
	defer func() { dir.Close() }()
	if uid, _, mode, e := ownerOfHandle(dir); e != nil || uid != 0 || mode&0022 != 0 {
		return ErrUnavailable
	}
	for _, name := range []string{"conf", "vhosts"} {
		next, e := openDirectoryAt(int(dir.Fd()), name)
		if e != nil {
			return ErrUnavailable
		}
		dir.Close()
		dir = next
		if uid, gid, mode, e := ownerOfHandle(dir); e != nil || !n.configDirSafe(uid, gid, mode) {
			return ErrUnavailable
		}
	}
	return removeSiteDir(int(dir.Fd()), olsweb.NamePrefix+siteName(id), vhostConfigName)
}

// RemoveSiteLogs removes logRoot/<site>. logRoot must be root's and writable
// by no one else along its whole path; one that is not there holds no logs.
func (n *linuxSystem) RemoveSiteLogs(ctx context.Context, id string) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	if authority(n.logRoot) != nil {
		if _, e := os.Lstat(n.logRoot); errors.Is(e, os.ErrNotExist) {
			return nil
		}
		return ErrUnavailable
	}
	root, e := openRootDir(n.logRoot)
	if e != nil {
		return e
	}
	defer root.Close()
	return removeSiteDir(int(root.Fd()), siteName(id), siteLogName)
}

// removeSiteDir removes the directory name in parent: first the regular
// files in it whose names match expected, then the directory, which stays,
// with rmdir's error, when anything else is in it. Nothing is opened or
// removed through a link: name must be a real directory, and a link or
// directory inside it is left where it is. A name that is not there is no
// error.
func removeSiteDir(parent int, name string, expected *regexp.Regexp) error {
	fd, e := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil
	}
	if e != nil {
		return ErrUnavailable
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	names, e := dir.Readdirnames(-1)
	if e != nil {
		return ErrUnavailable
	}
	for _, child := range names {
		var st unix.Stat_t
		if !expected.MatchString(child) || unix.Fstatat(fd, child, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
			continue
		}
		// One that stays keeps the directory, which rmdir then reports.
		_ = unix.Unlinkat(fd, child, 0)
	}
	if e := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); e != nil && !errors.Is(e, unix.ENOENT) {
		return e
	}
	return nil
}
