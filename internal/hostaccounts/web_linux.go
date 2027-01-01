//go:build linux

package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"sifruno/internal/olsweb"
)

// The web operation's root effects, each a fixed program or a direct call:
//   - web server access: a POSIX ACL written with fsetxattr on directory
//     handles opened without following links and matched to the identities
//     recorded at create (setfacl follows a symlink given as its argument);
//   - disk quota: xfs_quota on the homes filesystem, by numeric UID;
//   - config: every path below the OpenLiteSpeed root is reached through
//     directory handles opened with O_NOFOLLOW, one component at a time, and
//     files are created with O_EXCL|O_NOFOLLOW and renamed into place, so an
//     account that owns one of those directories cannot redirect a root
//     write with a symlink. The config is tested with `openlitespeed -t`,
//     restored on failure, and applied with `systemctl reload lsws`, whose
//     reload is OpenLiteSpeed's graceful restart (`lswsctrl restart`; the
//     broker does not run lswsctrl itself, which packages install as a
//     symlink). New files take their SELinux label from the directory they
//     are created in, so no relabelling is needed.

const (
	olsBinary  = olsweb.ServerRoot + "/bin/openlitespeed"
	systemctl  = "/usr/bin/systemctl"
	olsService = "lsws.service"
	// OpenLiteSpeed's config test and graceful restart are slow on a busy
	// host: one restart took 18 s on the dev VM, past the 15 s every other
	// command gets. Both fit inside webApplyTimeout with the quota commands.
	olsTestTimeout   = 60 * time.Second
	olsReloadTimeout = 120 * time.Second
	xfsQuota         = "/usr/sbin/xfs_quota"
	// The installer adds this line to httpd_config.conf; the broker only
	// checks for it and never edits the server-wide file.
	olsInclude = "include " + olsweb.ServerRoot + "/" + olsweb.ServerConfigPath
	// And this one for webmail's vhost.
	olsWebmailInclude = "include " + olsweb.ServerRoot + "/" + olsweb.WebmailConfigPath
	maxOLSFile        = 1 << 20
)

var webUtilities = []string{xfsQuota, olsBinary, systemctl}

// POSIX ACL extended attribute format (include/uapi/linux/posix_acl_xattr.h).
const (
	aclVersion   = 2
	aclUserObj   = 0x01
	aclUser      = 0x02
	aclGroupObj  = 0x04
	aclMask      = 0x10
	aclOther     = 0x20
	aclUndefined = 0xffffffff
	aclXattr     = "system.posix_acl_access"
)

// enableWeb admits the web tools and resolves the OpenLiteSpeed user.
func (n *linuxSystem) enableWeb(web *WebOptions) error {
	if !ValidPanelHosts(web.PanelHosts) || !ValidWebmailHost(web.WebmailHost) {
		return ErrInvalid
	}
	n.panelHosts, n.webmailHost = slices.Clone(web.PanelHosts), web.WebmailHost
	n.offersContainers = web.Containers
	n.offersFirewall = web.Firewall
	for _, p := range webUtilities {
		info, e := trustedFile(p, false)
		if e != nil || info.Mode().Perm()&0111 == 0 {
			return ErrUnavailable
		}
		n.tools[p] = info
	}
	users, e := systemUsers()
	if e != nil {
		return ErrUnavailable
	}
	groups, e := systemGroups()
	if e != nil {
		return ErrUnavailable
	}
	uid, group, ok := webIdentity(users, groups, web.ServerUser)
	if !ok {
		return ErrUnavailable
	}
	n.webUID, n.webUser, n.webGroup = uid, web.ServerUser, group
	if e := n.ensureChallengeDir(olsweb.ACMEChallengeDir, users); e != nil {
		return e
	}
	if e := ensureEmptyRootDir(olsweb.SuspendedDocRoot); e != nil {
		return e
	}
	return ensureEmptyRootDir(siteHome)
}

// webIdentity finds the web server's user, named once in users and not
// root: its UID, which the ACLs grant read access, and the name of its
// primary group, which with the user's name the panel's challenge vhost
// names (olsweb.Server.ChallengeUser).
func webIdentity(users []nativeUser, groups []nativeGroup, name string) (int, string, bool) {
	found := -1
	for i, u := range users {
		if u.Username == name {
			if found != -1 {
				return 0, "", false
			}
			found = i
		}
	}
	if found < 0 || users[found].UID <= 0 {
		return 0, "", false
	}
	for _, g := range groups {
		if g.GID == users[found].GID {
			return users[found].UID, g.Name, true
		}
	}
	return 0, "", false
}

// ensureEmptyRootDir makes sure a directory exists, root's own and empty:
// the one every suspended vhost uses as its vhRoot and docRoot, so a
// suspended site's config test depends on nothing its tenant controls, and
// siteHome, the HOME of what the broker runs as a site's user, so no tenant
// file is read from there. Like the challenge directory it is made in
// /var/lib with mkdirat (root, 0755), so it takes that directory's SELinux
// label, which OpenLiteSpeed may read. An existing one must be root's,
// writable by no one else and empty; otherwise the broker refuses to start
// the web operation.
func ensureEmptyRootDir(dir string) error {
	if authority(filepath.Dir(dir)) != nil {
		return ErrUnavailable
	}
	parent, e := openRootDir(filepath.Dir(dir))
	if e != nil {
		return ErrUnavailable
	}
	defer parent.Close()
	name := filepath.Base(dir)
	created := false
	if e := unix.Mkdirat(int(parent.Fd()), name, 0755); e == nil {
		created = true
	} else if !errors.Is(e, unix.EEXIST) {
		return ErrUnavailable
	}
	d, e := openDirectoryAt(int(parent.Fd()), name)
	if e != nil {
		return ErrUnavailable
	}
	defer d.Close()
	if created && (unix.Fchown(int(d.Fd()), 0, 0) != nil || unix.Fchmod(int(d.Fd()), 0755) != nil) {
		return ErrUnavailable
	}
	owner, group, mode, e := ownerOfHandle(d)
	if e != nil || owner != 0 || mode&0002 != 0 || (mode&0020 != 0 && group != 0) {
		return ErrUnavailable
	}
	if names, e := d.Readdirnames(1); len(names) != 0 || !errors.Is(e, io.EOF) {
		return ErrUnavailable
	}
	return nil
}

// maxTreeDepth bounds how deep removeTreeAt goes. A site's LSCache store is
// a few levels deep (its own directory, priv/, and the hash's directories).
const maxTreeDepth = 16

// RemoveSiteCache removes a deleted site's LSCache store,
// CacheRoot/sifruno-u<id>, which OpenLiteSpeed made as root and gave to the
// web user. CacheRoot must be root's and writable by no one else along its
// whole path, so neither a tenant nor the web user can put a link in place
// of the store's name. The installer makes it root's 0711, and OpenLiteSpeed
// never changes it (olsweb's doc.go has the source lines).
func (n *linuxSystem) RemoveSiteCache(ctx context.Context, id string) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	if authority(olsweb.CacheRoot) != nil {
		return ErrUnavailable
	}
	root, e := openRootDir(olsweb.CacheRoot)
	if e != nil {
		return e
	}
	defer root.Close()
	return removeTreeAt(ctx, int(root.Fd()), olsweb.NamePrefix+siteName(id), 0)
}

// EmptySiteCache removes the pages in a live site's LSCache store, so the
// site makes each one again. OpenLiteSpeed looks at a page's file before it
// serves it, at most once a second, and takes a missing one as not cached; a
// page it is still writing (.tmp) is then not kept either
// (src/modules/cache/dirhashcachestore.cpp at v1.9.6: isChanged,
// getCacheEntry, renameDiskEntry). The store's folders stay, and so do the
// server's own files in it, whose names start with a dot (.cacheman.shm,
// .cacheman.lock): the running server has them open.
func (n *linuxSystem) EmptySiteCache(ctx context.Context, id string) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	if authority(olsweb.CacheRoot) != nil {
		return ErrUnavailable
	}
	root, e := openRootDir(olsweb.CacheRoot)
	if e != nil {
		return e
	}
	defer root.Close()
	return emptyStoreAt(ctx, int(root.Fd()), olsweb.NamePrefix+siteName(id), 0)
}

// emptyStoreAt removes what is not a directory in the directory name and
// below it, but for names that start with a dot. As in removeTreeAt every
// directory is opened relative to its parent's handle without following a
// link, and a link is removed itself. A name that is not there is no error.
func emptyStoreAt(ctx context.Context, parent int, name string, depth int) error {
	if ctx.Err() != nil || depth > maxTreeDepth || name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') {
		return ErrUnavailable
	}
	fd, e := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil
	}
	if e != nil {
		return ErrUnavailable
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	for {
		names, e := dir.Readdirnames(1024)
		for _, child := range names {
			if strings.HasPrefix(child, ".") {
				continue
			}
			switch e := unix.Unlinkat(fd, child, 0); {
			case e == nil, errors.Is(e, unix.ENOENT):
			case errors.Is(e, unix.EISDIR):
				if e := emptyStoreAt(ctx, fd, child, depth+1); e != nil {
					return e
				}
			default:
				return ErrUnavailable
			}
		}
		if errors.Is(e, io.EOF) {
			return nil
		}
		if e != nil {
			return ErrUnavailable
		}
	}
}

// removeTreeAt removes name in the directory parent and, when it is a
// directory, everything in it. A file or a link is removed by name with
// unlinkat; a directory (unlinkat answers EISDIR) is opened relative to its
// parent's handle with O_NOFOLLOW|O_DIRECTORY and emptied the same way. So a
// link anywhere in the tree is removed itself, never followed, and nothing
// outside the tree is touched. A name that is not there is no error.
func removeTreeAt(ctx context.Context, parent int, name string, depth int) error {
	if ctx.Err() != nil || depth > maxTreeDepth || name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') {
		return ErrUnavailable
	}
	switch e := unix.Unlinkat(parent, name, 0); {
	case e == nil, errors.Is(e, unix.ENOENT):
		return nil
	case !errors.Is(e, unix.EISDIR):
		return ErrUnavailable
	}
	fd, e := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil
	}
	if e != nil {
		return ErrUnavailable
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	for {
		names, e := dir.Readdirnames(1024)
		for _, child := range names {
			if e := removeTreeAt(ctx, fd, child, depth+1); e != nil {
				return e
			}
		}
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return ErrUnavailable
		}
	}
	if e := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); e != nil && !errors.Is(e, unix.ENOENT) {
		return ErrUnavailable
	}
	return nil
}

// ensureChallengeDir makes sure the directory every vhost maps
// /.well-known/acme-challenge/ to exists and only the panel can write it.
// OpenLiteSpeed refuses a context whose location is missing, and every web
// change rewrites every vhost, so without it every change would be
// rejected: the broker makes it (owner the controller, 0755) or refuses to
// start the web operation.
func (n *linuxSystem) ensureChallengeDir(dir string, users []nativeUser) error {
	if authority(filepath.Dir(dir)) != nil {
		return ErrUnavailable
	}
	uid := int(n.opts.ControllerUID)
	gid := -1
	for _, u := range users {
		if u.UID == uid {
			gid = u.GID
		}
	}
	if gid < 0 {
		return ErrUnavailable
	}
	parent, e := openRootDir(filepath.Dir(dir))
	if e != nil {
		return ErrUnavailable
	}
	defer parent.Close()
	name := filepath.Base(dir)
	if e := unix.Mkdirat(int(parent.Fd()), name, 0755); e == nil {
		d, e := openDirectoryAt(int(parent.Fd()), name)
		if e != nil {
			return ErrUnavailable
		}
		defer d.Close()
		if unix.Fchown(int(d.Fd()), uid, gid) != nil || unix.Fchmod(int(d.Fd()), 0755) != nil {
			return ErrUnavailable
		}
		return nil
	} else if !errors.Is(e, unix.EEXIST) {
		return ErrUnavailable
	}
	d, e := openDirectoryAt(int(parent.Fd()), name)
	if e != nil {
		return ErrUnavailable
	}
	defer d.Close()
	owner, group, mode, e := ownerOfHandle(d)
	if e != nil || (owner != uid && owner != 0) || mode&0002 != 0 || (mode&0020 != 0 && group != 0) {
		return ErrUnavailable
	}
	return nil
}

// webACL is the access ACL for a 0750 directory with one named entry for
// the web server: perm 1 (traverse) on the home, 5 (read and traverse) on
// public_html. The mask equals the group bits, so the mode stays 0750.
func webACL(webUID int, perm uint16) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint32(aclVersion))
	entry := func(tag, p uint16, id uint32) {
		_ = binary.Write(&b, binary.LittleEndian, tag)
		_ = binary.Write(&b, binary.LittleEndian, p)
		_ = binary.Write(&b, binary.LittleEndian, id)
	}
	entry(aclUserObj, 7, aclUndefined)
	entry(aclUser, perm, uint32(webUID))
	entry(aclGroupObj, 5, aclUndefined)
	entry(aclMask, 5, aclUndefined)
	entry(aclOther, 0, aclUndefined)
	return b.Bytes()
}

// setACL makes an open file's access ACL exactly want and reads it back.
// One that is right already is left alone.
func setACL(f *os.File, want []byte) error {
	got := make([]byte, 256)
	if size, e := unix.Fgetxattr(int(f.Fd()), aclXattr, got); e == nil && bytes.Equal(got[:size], want) {
		return nil
	}
	if unix.Fsetxattr(int(f.Fd()), aclXattr, want, 0) != nil {
		return ErrUnavailable
	}
	if size, e := unix.Fgetxattr(int(f.Fd()), aclXattr, got); e != nil || !bytes.Equal(got[:size], want) {
		return ErrUnavailable
	}
	return nil
}

// GrantWebAccess sets the ACLs on the home and public_html handles that
// match the identities recorded when the account was created.
func (n *linuxSystem) GrantWebAccess(_ context.Context, r record) error {
	if n.webUID <= 0 {
		return ErrUnavailable
	}
	homes, e := openRootDir(n.opts.HomesDir)
	if e != nil {
		return ErrRecovery
	}
	defer homes.Close()
	device, e := heldDevice(homes)
	if e != nil {
		return ErrRecovery
	}
	home, e := openDirectoryAt(int(homes.Fd()), r.Account.Username)
	if e != nil {
		return ErrRecovery
	}
	defer home.Close()
	if id, e := heldIdentity(home, r.Account.UID, r.Account.GID, 0750); e != nil || !r.Ownership.Home.sameObject(id, device) {
		return ErrRecovery
	}
	public, e := openDirectoryAt(int(home.Fd()), "public_html")
	if e != nil {
		return ErrRecovery
	}
	defer public.Close()
	if id, e := heldIdentity(public, r.Account.UID, r.Account.GID, 0750); e != nil || !r.Ownership.Public.sameObject(id, device) {
		return ErrRecovery
	}
	for _, d := range []struct {
		f    *os.File
		perm uint16
	}{{home, 1}, {public, 5}} {
		if e := setACL(d.f, webACL(n.webUID, d.perm)); e != nil {
			return e
		}
		if _, e := heldIdentity(d.f, r.Account.UID, r.Account.GID, 0750); e != nil {
			return ErrRecovery
		}
	}
	return nil
}

// setQuota sets the disk limit; 0 removes it. There is no soft limit under
// it: once a user is above one for the filesystem's grace time, which is
// seven days unless someone changed it, XFS refuses every write, as if the
// limit itself were reached.
func (n *linuxSystem) setQuota(ctx context.Context, uid, hardMiB int) error {
	_, e := n.command(ctx, xfsQuota, setQuotaArgs(uid, hardMiB, n.opts.HomesDir)...)
	return e
}

// setQuotaArgs is xfs_quota's argument list for setQuota.
func setQuotaArgs(uid, hardMiB int, homes string) []string {
	return []string{"-x", "-c", fmt.Sprintf("limit -u bsoft=0 bhard=%dm %d", hardMiB, uid), homes}
}

// softQuotaBatch is how many users one xfs_quota removes the soft limit of.
const softQuotaBatch = 200

// RemoveSoftQuotas takes the soft limit off each user and leaves the disk
// limit as it is: xfs_quota changes only the limits a command names. A
// failure does not keep it from the users after it; the first one is told.
func (n *linuxSystem) RemoveSoftQuotas(ctx context.Context, uids []int) error {
	var first error
	for _, args := range removeSoftQuotasArgs(uids, n.opts.HomesDir) {
		if _, e := n.command(ctx, xfsQuota, args...); e != nil && first == nil {
			first = e
		}
	}
	return first
}

// removeSoftQuotasArgs is the argument list of each xfs_quota that
// RemoveSoftQuotas runs.
func removeSoftQuotasArgs(uids []int, homes string) [][]string {
	var runs [][]string
	for batch := range slices.Chunk(uids, softQuotaBatch) {
		args := []string{"-x"}
		for _, uid := range batch {
			args = append(args, "-c", fmt.Sprintf("limit -u bsoft=0 %d", uid))
		}
		runs = append(runs, append(args, homes))
	}
	return runs
}

func (n *linuxSystem) quotaEnforced(ctx context.Context) bool {
	out, e := n.command(ctx, xfsQuota, "-x", "-c", "state -u", n.opts.HomesDir)
	return e == nil && userQuotaOn(out)
}

// userQuotaOn reads xfs_quota's "state -u" report.
func userQuotaOn(out []byte) bool {
	accounting, enforcement := false, false
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		switch strings.Join(strings.Fields(sc.Text()), " ") {
		case "Accounting: ON":
			accounting = true
		case "Enforcement: ON":
			enforcement = true
		}
	}
	return accounting && enforcement
}

func includesSifruno(main []byte) bool { return includesLine(main, olsInclude) }

// includesLine is whether a line of httpd_config.conf is include, however it
// is spaced.
func includesLine(main []byte, include string) bool {
	sc := bufio.NewScanner(bytes.NewReader(main))
	for sc.Scan() {
		if strings.Join(strings.Fields(sc.Text()), " ") == include {
			return true
		}
	}
	return false
}

// openRootDir opens a fixed absolute directory without following a final
// link. Its parents are system directories only root can change.
func openRootDir(path string) (*os.File, error) {
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, ErrUnavailable
	}
	return os.NewFile(uintptr(fd), path), nil
}

func ownerOfHandle(f *os.File) (uid, gid int, mode os.FileMode, err error) {
	info, e := f.Stat()
	if e != nil {
		return 0, 0, 0, ErrUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, ErrUnavailable
	}
	return int(st.Uid), int(st.Gid), info.Mode().Perm(), nil
}

// fileMeta is a config file's owner and permission bits, put back with its
// bytes when a change is undone.
type fileMeta struct {
	uid, gid int
	mode     os.FileMode
}

func readAt(dir *os.File, name string) ([]byte, fileMeta, bool, error) {
	fd, e := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		return nil, fileMeta{}, false, nil
	}
	if e != nil {
		return nil, fileMeta{}, false, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	uid, gid, mode, e := ownerOfHandle(f)
	if e != nil {
		return nil, fileMeta{}, false, ErrUnavailable
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > maxOLSFile {
		return nil, fileMeta{}, false, ErrUnavailable
	}
	b, e := io.ReadAll(io.LimitReader(f, maxOLSFile+1))
	if e != nil || len(b) > maxOLSFile {
		return nil, fileMeta{}, false, ErrUnavailable
	}
	return b, fileMeta{uid, gid, mode}, true, nil
}

// writeAt replaces dir/name atomically: a new private file created beside it
// (never through a link), given the owner and mode, synced, then renamed
// over it.
func writeAt(dir *os.File, name string, data []byte, meta fileMeta) error {
	tmp := name + ".sifruno-new"
	_ = unix.Unlinkat(int(dir.Fd()), tmp, 0)
	fd, e := unix.Openat(int(dir.Fd()), tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, e = f.Write(data)
	if e == nil {
		e = f.Chown(meta.uid, meta.gid)
	}
	if e == nil {
		e = f.Chmod(meta.mode)
	}
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e == nil {
		e = unix.Renameat(int(dir.Fd()), tmp, int(dir.Fd()), name)
	}
	if e != nil {
		_ = unix.Unlinkat(int(dir.Fd()), tmp, 0)
		return ErrUnavailable
	}
	_ = dir.Sync()
	return nil
}

// configTxn is one config install: the handles it holds and what it changed,
// so a failed test can put everything back.
type configTxn struct {
	handles []*os.File
	files   []fileChange
	dirs    []dirChange
}
type fileChange struct {
	dir     *os.File
	name    string
	old     []byte
	oldMeta fileMeta
	existed bool
}
type dirChange struct {
	parent *os.File
	name   string
}

func (t *configTxn) close() {
	for i := len(t.handles) - 1; i >= 0; i-- {
		_ = t.handles[i].Close()
	}
}

// subdir opens parent/name without following a link, creating it (0750,
// owned as given) if needed; restore removes a directory it created. An
// existing directory keeps its owner and mode and must pass safe, when given.
func (t *configTxn) subdir(parent *os.File, name string, uid, gid int, safe func(uid, gid int, mode os.FileMode) bool) (*os.File, error) {
	created := false
	if e := unix.Mkdirat(int(parent.Fd()), name, 0750); e == nil {
		created = true
	} else if !errors.Is(e, unix.EEXIST) {
		return nil, ErrUnavailable
	}
	d, e := openDirectoryAt(int(parent.Fd()), name)
	if e != nil {
		return nil, ErrUnavailable
	}
	t.handles = append(t.handles, d)
	if created {
		t.dirs = append(t.dirs, dirChange{parent, name})
		if unix.Fchown(int(d.Fd()), uid, gid) != nil || unix.Fchmod(int(d.Fd()), 0750) != nil {
			return nil, ErrUnavailable
		}
		return d, nil
	}
	if safe != nil {
		if u, g, mode, e := ownerOfHandle(d); e != nil || !safe(u, g, mode) {
			return nil, ErrUnavailable
		}
	}
	return d, nil
}

// write replaces dir/name with data (owner and mode from meta) and returns
// whether the bytes changed.
func (t *configTxn) write(dir *os.File, name string, data []byte, meta fileMeta) (bool, error) {
	old, oldMeta, existed, e := readAt(dir, name)
	if e != nil {
		return false, e
	}
	if existed && bytes.Equal(old, data) {
		return false, nil
	}
	t.files = append(t.files, fileChange{dir, name, old, oldMeta, existed})
	return true, writeAt(dir, name, data, meta)
}

func (t *configTxn) remove(dir *os.File, name string) error {
	old, oldMeta, existed, e := readAt(dir, name)
	if e != nil || !existed {
		return e
	}
	t.files = append(t.files, fileChange{dir, name, old, oldMeta, true})
	if unix.Unlinkat(int(dir.Fd()), name, 0) != nil {
		return ErrUnavailable
	}
	return nil
}

// restore undoes the changes in reverse order and reports any it could not.
func (t *configTxn) restore() error {
	var failed error
	for i := len(t.files) - 1; i >= 0; i-- {
		c := t.files[i]
		var e error
		if c.existed {
			e = writeAt(c.dir, c.name, c.old, c.oldMeta)
		} else if e = unix.Unlinkat(int(c.dir.Fd()), c.name, 0); errors.Is(e, unix.ENOENT) {
			e = nil
		}
		if e != nil {
			failed = ErrRecovery
		}
	}
	for i := len(t.dirs) - 1; i >= 0; i-- {
		if e := unix.Unlinkat(int(t.dirs[i].parent.Fd()), t.dirs[i].name, unix.AT_REMOVEDIR); e != nil && !errors.Is(e, unix.ENOENT) {
			failed = ErrRecovery
		}
	}
	return failed
}

// configDirSafe reports whether the web server's user cannot change a config
// directory: it does not own it, others cannot write it, and its group may
// write only if that group is root's.
func (n *linuxSystem) configDirSafe(uid, gid int, mode os.FileMode) bool {
	return uid != n.webUID && mode&0002 == 0 && (mode&0020 == 0 || gid == 0)
}

// renderedServer is what writeSites renders for sites, and whether that has
// the HTTPS listener, which needs its own certificate. Webmail's name is
// mapped only while its vhost is in the config, that is, main includes the
// installer's file and the file is there: a map line to a vhost that is not
// there would fail every website's change. So is the firewall's module
// block only while its files are there (FirewallReady): a block that names
// a missing rule file would fail every website's change too, and the
// Security page says the firewall is on but not ready.
func (n *linuxSystem) renderedServer(sites []olsweb.Site, main []byte, fragment bool) (server olsweb.Server, secure bool) {
	server = webServer(sites)
	server.ChallengeHosts, server.ChallengeUser, server.ChallengeGroup = n.panelHosts, n.webUser, n.webGroup
	if waf := n.firewallSetting(); waf != nil && n.FirewallReady() == nil {
		server.WAF = waf
	}
	if fragment && includesLine(main, olsWebmailInclude) {
		server.WebmailHost = n.webmailHost
	}
	return server, server.WebmailHost != "" || anyCertificate(sites)
}

// writeSites renders the site list and installs it below the OpenLiteSpeed
// root as part of t: changed files are replaced atomically and broker vhosts
// no longer listed lose their config file. When the list renders the HTTPS
// listener it first makes sure that listener's own certificate exists. It
// returns the vhosts whose config bytes changed, so the test can tell this change's
// problems from a tenant's. On an error the caller restores t.
func (n *linuxSystem) writeSites(t *configTxn, sites []olsweb.Site) (map[string]bool, error) {
	changed := map[string]bool{}
	fail := func(err error) (map[string]bool, error) { return nil, err }
	root, e := openRootDir(olsweb.ServerRoot)
	if e != nil {
		return fail(ErrUnavailable)
	}
	t.handles = append(t.handles, root)
	if uid, _, mode, e := ownerOfHandle(root); e != nil || uid != 0 || mode&0022 != 0 {
		return fail(ErrUnavailable)
	}
	conf, e := openDirectoryAt(int(root.Fd()), "conf")
	if e != nil {
		return fail(ErrUnavailable)
	}
	t.handles = append(t.handles, conf)
	confUID, confGID, confMode, e := ownerOfHandle(conf)
	// The web server's user must not be able to change the server config.
	if e != nil || !n.configDirSafe(confUID, confGID, confMode) {
		return fail(ErrUnavailable)
	}
	private := fileMeta{confUID, confGID, 0600}
	main, _, ok, e := readAt(conf, "httpd_config.conf")
	if e != nil || !ok || !includesSifruno(main) {
		return fail(ErrWebRejected)
	}
	_, _, fragment, e := readAt(conf, strings.TrimPrefix(olsweb.WebmailConfigPath, "conf/"))
	server, secure := n.renderedServer(sites, main, e == nil && fragment)
	if missing := server.WebmailHost != n.webmailHost; missing != n.webmailMissing {
		n.webmailMissing = missing
		if missing {
			logFailure("webmail", "-", "serve webmail at the mail host's name: its vhost is not in the web server's config (run install.sh again)", ErrNotFound)
		} else {
			logFailure("webmail", "-", "webmail's vhost is in the web server's config again", nil)
		}
	}
	files, e := olsweb.Render(server)
	if e != nil {
		return fail(ErrWebRejected)
	}
	if secure {
		if e := n.ensureListenerCertificate(t); e != nil {
			return fail(e)
		}
	}
	logs, e := openDirectoryAt(int(root.Fd()), "logs")
	if e != nil {
		return fail(ErrUnavailable)
	}
	t.handles = append(t.handles, logs)
	logUID, logGID, _, e := ownerOfHandle(logs)
	if e != nil {
		return fail(ErrUnavailable)
	}
	vhosts, e := t.subdir(conf, "vhosts", confUID, confGID, n.configDirSafe)
	if e != nil {
		return fail(e)
	}
	// Log directories are not checked: OpenLiteSpeed may own its own, and
	// the broker writes no file in them, only makes the directories.
	logRoot, e := t.subdir(logs, strings.TrimPrefix(olsweb.LogRoot, olsweb.ServerRoot+"/logs/"), logUID, logGID, nil)
	if e != nil {
		return fail(e)
	}
	want := map[string]bool{}
	for _, s := range sites {
		dir := olsweb.NamePrefix + s.Name
		want[dir] = true
		vhost, e := t.subdir(vhosts, dir, confUID, confGID, n.configDirSafe)
		if e != nil {
			return fail(e)
		}
		if _, e := t.subdir(logRoot, s.Name, logUID, logGID, nil); e != nil {
			return fail(e)
		}
		wrote, e := t.write(vhost, "vhconf.conf", files[olsweb.VhostConfigPath(s.Name)], private)
		if e != nil {
			return fail(e)
		}
		changed[dir] = wrote
	}
	// The panel's challenge-only vhost, when the render has one: it names
	// no log folder and no tenant path.
	if data, ok := files[olsweb.VhostConfigPath(olsweb.PanelChallengeName)]; ok {
		dir := olsweb.NamePrefix + olsweb.PanelChallengeName
		want[dir] = true
		vhost, e := t.subdir(vhosts, dir, confUID, confGID, n.configDirSafe)
		if e != nil {
			return fail(e)
		}
		wrote, e := t.write(vhost, "vhconf.conf", data, private)
		if e != nil {
			return fail(e)
		}
		changed[dir] = wrote
	}
	entries, e := vhosts.ReadDir(-1)
	if e != nil {
		return fail(ErrUnavailable)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), olsweb.NamePrefix) && !want[entry.Name()] && entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		stale, e := openDirectoryAt(int(vhosts.Fd()), name)
		if e != nil {
			return fail(ErrUnavailable)
		}
		t.handles = append(t.handles, stale)
		if e := t.remove(stale, "vhconf.conf"); e != nil {
			return fail(e)
		}
	}
	// The server fragment that names the vhosts goes last.
	if _, e := t.write(conf, strings.TrimPrefix(olsweb.ServerConfigPath, "conf/"), files[olsweb.ServerConfigPath], private); e != nil {
		return fail(e)
	}
	return changed, nil
}

// configTest runs `openlitespeed -t` and judges it with olsTestPasses.
func (n *linuxSystem) configTest(ctx context.Context, changed map[string]bool, docRootGone map[string]string, folderGone map[olsLine]bool) error {
	out, code, e := n.commandStatus(ctx, olsTestTimeout, olsBinary, "-t")
	if e != nil || !olsTestPasses(out, code, changed, docRootGone, folderGone) {
		return ErrWebRejected
	}
	return nil
}

// What OpenLiteSpeed 1.9.4 prints when a vhost's document root is missing:
// configVHost's warning in the vhost's context, and getValidPath's without
// a context, naming the path (src/http/httpvhost.cpp, src/main/configctx.cpp;
// the broker-web proof, section 6, shows both). It stops reading that vhost
// at its document root.
const (
	olsVhostFailed  = "configuration failed!"
	olsDocRootGone  = "Path for document root is not accessible: "
	olsLevelError   = "[ERROR]"
	olsLevelWarning = "[WARN]"
	// OpenLiteSpeed 1.9.5 for a plain context whose folder is missing,
	// followed by the folder's path (HttpVHost::configContext,
	// src/http/httpvhost.cpp): an [ERROR] in the context's own context.
	olsContextGone = "path is not accessible: "
)

// olsLine is one [ERROR] or [WARN] line of `openlitespeed -t`. Lines look
// like "DATE TIME [WARN] [PID] [config:server:vhosts:vhost:NAME] text", or
// without the bracketed context, which comes from the server, not from a
// tenant's files.
type olsLine struct {
	isError bool
	context string
	text    string
}

func olsLines(out []byte) []olsLine {
	var lines []olsLine
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		level := slices.IndexFunc(fields, func(f string) bool { return f == olsLevelError || f == olsLevelWarning })
		if level < 0 {
			continue
		}
		line := olsLine{isError: fields[level] == olsLevelError}
		rest := fields[min(level+2, len(fields)):]
		if len(rest) > 0 && strings.HasPrefix(rest[0], "[") && strings.HasSuffix(rest[0], "]") {
			line.context, rest = rest[0], rest[1:]
		}
		line.text = strings.Join(rest, " ")
		lines = append(lines, line)
	}
	return lines
}

// olsTestPasses reads `openlitespeed -t`, which exits 2 after an [ERROR] and
// 1 after any other message, such as a warning (the package's stock Example
// vhost, which the installer removes, warns on every run).
//
// A broker vhost in changed fails on an error or a warning. A broker vhost
// in docRootGone (a rewritten vhost of another account whose tenant changed
// its folders, mapped to its document root as OpenLiteSpeed prints it)
// fails on an error, and on every warning but configVHost's, and that one
// only together with the missing-document-root warning for exactly that
// path. Any other broker vhost is skipped: its config did not change, and
// what it reports comes from its tenant's own files. Anything else fails on
// an error, and an exit status the lines do not explain fails too.
//
// One more line passes, however NAME is judged otherwise: a line of
// folderGone (phpFolderGoneLines), the [ERROR]
// "[config:server:vhosts:vhost:NAME:context:PATH] path is not accessible:
// DOCROOTPATH" for a PHP folder PATH that broker vhost NAME was rendered
// with, DOCROOT its document root as rendered. The broker writes a PHP
// folder's context only when the folder is there (phpfolders_web_linux.go),
// and its tenant can remove the folder before the test reads the config.
// OpenLiteSpeed 1.9.5 then prints exactly that line, exits 2, drops only
// that context and serves the vhost with its other settings (seen on 1.9.5
// in an Ubuntu 24.04 container: the per-folder PHP research's config test,
// and the broker's PHP-folder proof, which also started the server with the
// folder gone). The same text as a warning, for another path, another
// document root, another vhost's folder or in the vhost's own context, and
// every other line beside it, are judged as above.
func olsTestPasses(out []byte, code int, changed map[string]bool, docRootGone map[string]string, folderGone map[olsLine]bool) bool {
	if code < 0 || code > 2 {
		return false
	}
	lines := olsLines(out)
	missing := map[string]bool{}
	for _, line := range lines {
		if path, ok := strings.CutPrefix(line.text, olsDocRootGone); ok && !line.isError && line.context == "" {
			missing[path] = true
		}
	}
	errorLines := 0
	for _, line := range lines {
		if line.isError {
			errorLines++
		}
		if folderGone[line] {
			continue
		}
		vhost := olsContextVhost(line.context)
		switch {
		case !strings.HasPrefix(vhost, olsweb.NamePrefix):
			if line.isError {
				return false
			}
		case changed[vhost]:
			return false
		case docRootGone[vhost] != "":
			if line.isError || line.text != olsVhostFailed || !missing[docRootGone[vhost]] {
				return false
			}
		}
	}
	return code != 2 || errorLines > 0
}

// olsContextVhost returns NAME from a "[...:vhost:NAME...]" context, or "".
func olsContextVhost(context string) string {
	if !strings.HasPrefix(context, "[") || !strings.HasSuffix(context, "]") {
		return ""
	}
	i := strings.LastIndex(context, ":vhost:")
	if i < 0 {
		return ""
	}
	name := context[i+len(":vhost:") : len(context)-1]
	if j := strings.IndexAny(name, ":]"); j >= 0 {
		name = name[:j]
	}
	return name
}

// installSites writes and tests the config, then reloads; a failed test puts
// the old files back and returns ErrWebRejected (ErrRecovery if that fails).
func (n *linuxSystem) installSites(ctx context.Context, sites []olsweb.Site, tenantBroken map[string]bool) error {
	return n.installWith(ctx, &configTxn{}, sites, "", tenantBroken)
}

// installWith completes t, which may already hold a site's certificate
// files, with the rendered config, tests it and reloads. A failed write or
// test puts back everything t changed and returns the error (ErrRecovery if
// that fails). touched names a vhost whose certificate t rewrote, so the
// test judges it as changed even when its vhconf.conf bytes are the same.
// tenantBroken names vhosts the test does not judge (judgedVhosts). A PHP
// folder that is not there is left out of the config first
// (presentPHPFolders), and the test excuses one that goes after that check.
func (n *linuxSystem) installWith(ctx context.Context, t *configTxn, sites []olsweb.Site, touched string, tenantBroken map[string]bool) error {
	defer t.close()
	sites = n.presentPHPFolders(sites, tenantBroken)
	changed, e := n.writeSites(t, sites)
	if e == nil {
		strict, docRootGone := judgedVhosts(changed, touched, tenantBroken, sites)
		e = n.configTest(ctx, strict, docRootGone, phpFolderGoneLines(sites))
	}
	if e != nil {
		if r := t.restore(); r != nil {
			return r
		}
		return e
	}
	if _, e = n.commandWithin(ctx, olsReloadTimeout, systemctl, "reload", olsService); e != nil {
		return ErrUnavailable
	}
	return nil
}

// judgedVhosts sorts the broker vhosts whose config this change rewrote,
// and touched, for the config test (olsTestPasses). strict: held to errors
// and warnings. docRootGone: those in tenantBroken, mapped to the document
// root their config names. The store names there the served sites of other
// accounts whose tenant changed its home or public_html: OpenLiteSpeed's
// missing-document-root warning for them comes from their tenant's files
// even when a render rewrote their config, and must not reject another
// account's change; their errors and any other warning still do. touched,
// the site a change is about, and a tenantBroken vhost not in sites are
// strict.
func judgedVhosts(changed map[string]bool, touched string, tenantBroken map[string]bool, sites []olsweb.Site) (map[string]bool, map[string]string) {
	docRoots := make(map[string]string, len(sites))
	for _, s := range sites {
		if !s.Suspended {
			// The rendered docRoot, as OpenLiteSpeed prints it back.
			docRoots[olsweb.NamePrefix+s.Name] = s.DocRoot + "/"
		}
	}
	strict := make(map[string]bool, len(changed)+1)
	docRootGone := map[string]string{}
	for name, wrote := range changed {
		switch {
		case !wrote:
		case tenantBroken[name] && name != touched && docRoots[name] != "":
			docRootGone[name] = docRoots[name]
		default:
			strict[name] = true
		}
	}
	if touched != "" {
		strict[touched] = true
	}
	return strict, docRootGone
}

func (n *linuxSystem) ApplyWeb(ctx context.Context, r record, previous, next WebState, sites []olsweb.Site, tenantBroken map[string]bool) error {
	if n.webUID <= 0 || !validWebState(next) {
		return ErrUnavailable
	}
	// Nothing has changed yet, so this refusal leaves the account as it was.
	if !n.quotaEnforced(ctx) {
		return ErrWebRejected
	}
	if e := n.setQuota(ctx, r.Account.UID, next.QuotaMiB); e != nil {
		return e
	}
	e := n.installSites(ctx, sites, tenantBroken)
	if errors.Is(e, ErrWebRejected) {
		// The broker owns its accounts' quotas: a rejected change goes back
		// to the recorded one, and a first enable to none. A quota read back
		// here could already be the new one when this is a recovery.
		if n.setQuota(ctx, r.Account.UID, previous.QuotaMiB) != nil {
			return ErrRecovery
		}
	}
	return e
}

func (n *linuxSystem) ApplySites(ctx context.Context, sites []olsweb.Site, tenantBroken map[string]bool) error {
	if n.webUID <= 0 {
		return ErrUnavailable
	}
	return n.installSites(ctx, sites, tenantBroken)
}
