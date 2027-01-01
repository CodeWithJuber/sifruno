//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"sifruno/internal/olsweb"
)

// Realm user files of protected folders (folders.go). OpenLiteSpeed reads a
// realm's userDB when a request needs it, as the web server user, and its
// config test checks, as root, that the file exists. So the files live in
// olsweb.RealmRoot, outside every home, which root makes in /var/lib like the
// challenge and suspended directories (root, 0755): one directory per site,
// root:root 0750 with one ACL entry giving the web server user read and
// traverse, and in it the site's realm files, root:root 0640 with one ACL
// entry giving the web server user read and the group nothing. Every path is
// reached through directory handles opened with O_NOFOLLOW, files are made
// with O_EXCL|O_NOFOLLOW under a temporary name and renamed into place, and
// nothing a tenant controls is read or written: the bytes come from the
// migration's root-only staging copy.

// realmFileACL is the access ACL of a 0640 realm file: the web server user
// may read it, root's group may not.
func realmFileACL(webUID int) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint32(aclVersion))
	entry := func(tag, p uint16, id uint32) {
		_ = binary.Write(&b, binary.LittleEndian, tag)
		_ = binary.Write(&b, binary.LittleEndian, p)
		_ = binary.Write(&b, binary.LittleEndian, id)
	}
	entry(aclUserObj, 6, aclUndefined)
	entry(aclUser, 4, uint32(webUID))
	entry(aclGroupObj, 0, aclUndefined)
	entry(aclMask, 4, aclUndefined)
	entry(aclOther, 0, aclUndefined)
	return b.Bytes()
}

// realmFileName is the name of a realm file in its site directory, from the
// path olsweb.RealmFile gives.
func realmFileName(site, path string) (string, bool) {
	name, ok := strings.CutPrefix(path, olsweb.RealmRoot+"/"+site+"/")
	if !ok || name == "" || strings.ContainsRune(name, '/') || !strings.HasPrefix(name, "realm") || !strings.HasSuffix(name, ".htpasswd") {
		return "", false
	}
	return name, true
}

// openRealmRoot opens olsweb.RealmRoot, making it when missing. It must be
// root's and writable by no one else, along its whole path.
func openRealmRoot(create bool) (*os.File, error) {
	if authority(filepath.Dir(olsweb.RealmRoot)) != nil {
		return nil, ErrUnavailable
	}
	parent, e := openRootDir(filepath.Dir(olsweb.RealmRoot))
	if e != nil {
		return nil, ErrUnavailable
	}
	defer parent.Close()
	name := filepath.Base(olsweb.RealmRoot)
	if create {
		if e := unix.Mkdirat(int(parent.Fd()), name, 0755); e == nil {
			d, e := openDirectoryAt(int(parent.Fd()), name)
			if e != nil {
				return nil, ErrUnavailable
			}
			if unix.Fchown(int(d.Fd()), 0, 0) != nil || unix.Fchmod(int(d.Fd()), 0755) != nil {
				d.Close()
				return nil, ErrUnavailable
			}
			return d, nil
		} else if !errors.Is(e, unix.EEXIST) {
			return nil, ErrUnavailable
		}
	}
	d, e := openDirectoryAt(int(parent.Fd()), name)
	if e != nil {
		return nil, e
	}
	owner, group, mode, e := ownerOfHandle(d)
	if e != nil || owner != 0 || mode&0002 != 0 || (mode&0020 != 0 && group != 0) {
		d.Close()
		return nil, ErrUnavailable
	}
	return d, nil
}

func (n *linuxSystem) WriteSiteRealms(ctx context.Context, site string, files map[string][]byte) error {
	if ctx == nil || ctx.Err() != nil || n.webUID <= 0 {
		return ErrUnavailable
	}
	if !siteDirPattern.MatchString(site) || len(files) == 0 || len(files) > olsweb.MaxFoldersPerSite {
		return ErrInvalid
	}
	want := map[string][]byte{}
	for path, data := range files {
		name, ok := realmFileName(site, path)
		if !ok || len(data) == 0 || len(data) > maxOLSFile {
			return ErrInvalid
		}
		want[name] = data
	}
	dir, e := n.openSiteRealms(site)
	if e != nil {
		return e
	}
	defer dir.Close()
	// Only root writes here; anything else in the directory is an old file
	// of this site or a temporary name a stopped write left.
	names, e := dir.Readdirnames(-1)
	if e != nil {
		return ErrUnavailable
	}
	for _, name := range names {
		if _, keep := want[name]; !keep && !strings.HasPrefix(name, ownRealmPrefix) {
			if e := removeTreeAt(ctx, int(dir.Fd()), name, 0); e != nil {
				return e
			}
		}
	}
	for name, data := range want {
		if e := writeRealmFile(dir, name, data, n.webUID); e != nil {
			return e
		}
	}
	return nil
}

// openSiteRealms opens the site's directory for its user files, making what
// is missing: root:root 0750, which the web server user may cross and list.
func (n *linuxSystem) openSiteRealms(site string) (*os.File, error) {
	root, e := openRealmRoot(true)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	if e := unix.Mkdirat(int(root.Fd()), site, 0750); e != nil && !errors.Is(e, unix.EEXIST) {
		return nil, ErrUnavailable
	}
	dir, e := openDirectoryAt(int(root.Fd()), site)
	if e != nil {
		return nil, ErrUnavailable
	}
	if unix.Fchown(int(dir.Fd()), 0, 0) != nil || unix.Fchmod(int(dir.Fd()), 0750) != nil ||
		unix.Fsetxattr(int(dir.Fd()), aclXattr, webACL(n.webUID, 5), 0) != nil {
		dir.Close()
		return nil, ErrUnavailable
	}
	return dir, nil
}

// ownRealmPrefix starts the name of each user file of a folder a person
// protected on the site's page (olsweb.OwnRealmFile), and of the temporary
// file it is written as. It sets them apart from a converted folder's.
const ownRealmPrefix = "own-"

// ownRealmNames are the files' names in the site's directory.
func ownRealmNames(site string, files map[string][]byte) (map[string][]byte, bool) {
	out := map[string][]byte{}
	for path, data := range files {
		name, ok := strings.CutPrefix(path, olsweb.RealmRoot+"/"+site+"/")
		if !ok || !olsweb.IsOwnRealmName(name) || len(data) == 0 || len(data) > maxOLSFile {
			return nil, false
		}
		out[name] = data
	}
	return out, siteDirPattern.MatchString(site) && len(files) <= olsweb.MaxFoldersPerSite
}

func (n *linuxSystem) WriteOwnRealms(ctx context.Context, site string, files map[string][]byte) error {
	if ctx == nil || ctx.Err() != nil || n.webUID <= 0 {
		return ErrUnavailable
	}
	want, ok := ownRealmNames(site, files)
	if !ok || len(want) == 0 {
		return ErrInvalid
	}
	dir, e := n.openSiteRealms(site)
	if e != nil {
		return e
	}
	defer dir.Close()
	for name, data := range want {
		if e := writeRealmFile(dir, name, data, n.webUID); e != nil {
			return e
		}
	}
	return nil
}

func (n *linuxSystem) KeepOwnRealms(ctx context.Context, site string, files map[string][]byte) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	want, ok := ownRealmNames(site, files)
	if !ok {
		return ErrInvalid
	}
	root, e := openRealmRoot(false)
	if e != nil {
		if errors.Is(e, ErrRecovery) {
			return nil // no RealmRoot, as in RemoveSiteRealms
		}
		return e
	}
	defer root.Close()
	return keepOwnRealms(ctx, root, site, want)
}

// keepOwnRealms is KeepOwnRealms below the open RealmRoot.
func keepOwnRealms(ctx context.Context, root *os.File, site string, want map[string][]byte) error {
	var st unix.Stat_t
	if e := unix.Fstatat(int(root.Fd()), site, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(e, unix.ENOENT) {
		return nil
	} else if e != nil {
		return ErrUnavailable
	}
	dir, e := openDirectoryAt(int(root.Fd()), site)
	if e != nil {
		return ErrUnavailable
	}
	defer dir.Close()
	names, e := dir.Readdirnames(-1)
	if e != nil {
		return ErrUnavailable
	}
	left := len(names)
	for _, name := range names {
		if _, keep := want[name]; keep || !strings.HasPrefix(name, ownRealmPrefix) {
			continue
		}
		if e := removeTreeAt(ctx, int(dir.Fd()), name, 0); e != nil {
			return e
		}
		left--
	}
	if left == 0 {
		return removeTreeAt(ctx, int(root.Fd()), site, 0)
	}
	return nil
}

func writeRealmFile(dir *os.File, name string, data []byte, webUID int) error {
	if old, meta, ok, e := readAt(dir, name); e == nil && ok && bytes.Equal(old, data) && meta.uid == 0 && meta.gid == 0 && meta.mode == 0640 {
		return grantRealmFile(dir, name, webUID)
	}
	suffix, e := randomID()
	if e != nil {
		return e
	}
	temp := name + ".tmp-" + suffix
	fd, e := unix.Openat(int(dir.Fd()), temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), temp)
	_, werr := io.Copy(f, bytes.NewReader(data))
	ok := werr == nil && f.Sync() == nil && unix.Fchown(fd, 0, 0) == nil && unix.Fchmod(fd, 0640) == nil &&
		unix.Fsetxattr(fd, aclXattr, realmFileACL(webUID), 0) == nil
	if f.Close() != nil {
		ok = false
	}
	if !ok || unix.Renameat(int(dir.Fd()), temp, int(dir.Fd()), name) != nil {
		_ = unix.Unlinkat(int(dir.Fd()), temp, 0)
		return ErrUnavailable
	}
	if unix.Fsync(int(dir.Fd())) != nil {
		return ErrUnavailable
	}
	return nil
}

// GrantSiteRealms gives the web server user of now the site's realm files:
// the site's directory and the files in it get the ACLs WriteSiteRealms
// gives new ones. A site without the directory has none.
func (n *linuxSystem) GrantSiteRealms(ctx context.Context, site string) error {
	if ctx == nil || ctx.Err() != nil || n.webUID <= 0 {
		return ErrUnavailable
	}
	if !siteDirPattern.MatchString(site) {
		return ErrInvalid
	}
	root, e := openRealmRoot(false)
	if e != nil {
		if errors.Is(e, ErrRecovery) {
			return nil // no RealmRoot, as in RemoveSiteRealms
		}
		return e
	}
	defer root.Close()
	return grantRealms(root, site, n.webUID)
}

// grantRealms is GrantSiteRealms below the open RealmRoot. Only root writes
// there, so anything in the site's directory that is not root's own regular
// file with one name stops it.
func grantRealms(root *os.File, site string, webUID int) error {
	var st unix.Stat_t
	if e := unix.Fstatat(int(root.Fd()), site, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(e, unix.ENOENT) {
		return nil
	} else if e != nil {
		return ErrUnavailable
	}
	dir, e := openDirectoryAt(int(root.Fd()), site)
	if e != nil {
		return ErrUnavailable
	}
	defer dir.Close()
	if owner, group, mode, e := ownerOfHandle(dir); e != nil || owner != 0 || group != 0 || mode != 0750 {
		return ErrUnavailable
	}
	names, e := dir.Readdirnames(-1)
	if e != nil {
		return ErrUnavailable
	}
	for _, name := range names {
		if e := grantRealmFile(dir, name, webUID); e != nil {
			return e
		}
	}
	return setACL(dir, webACL(webUID, 5))
}

func grantRealmFile(dir *os.File, name string, webUID int) error {
	fd, e := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != 0 || st.Gid != 0 || st.Mode&0007 != 0 {
		return ErrUnavailable
	}
	return setACL(f, realmFileACL(webUID))
}

func (n *linuxSystem) RemoveSiteRealms(ctx context.Context, site string) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	if !siteDirPattern.MatchString(site) {
		return ErrInvalid
	}
	root, e := openRealmRoot(false)
	if e != nil {
		if errors.Is(e, ErrRecovery) {
			// openDirectoryAt reports a missing RealmRoot this way: nothing
			// was ever written.
			return nil
		}
		return e
	}
	defer root.Close()
	return removeTreeAt(ctx, int(root.Fd()), site, 0)
}
