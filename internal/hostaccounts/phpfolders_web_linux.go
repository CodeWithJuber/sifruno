//go:build linux

package hostaccounts

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
	"sifruno/internal/olsweb"
)

// A site's PHP folders (the PHP settings a move carried for single folders)
// become plain OpenLiteSpeed contexts (olsweb phpfolders.go), and
// OpenLiteSpeed refuses a plain context whose folder is not there:
// `openlitespeed -t` prints an [ERROR] and exits 2. A tenant who removed
// one such folder would then hold up every web change for every account.
// So the broker writes a PHP folder only when it is there, checked as root
// just before the config is written (installWith):
//
//   - The site's document root must be the public_html the broker
//     recorded: the store's VerifySiteFiles found it unchanged (tenantBroken
//     does not name the vhost), it is <homes>/<user>/public_html, and it
//     opens from the homes folder one component at a time without following
//     a link, a directory of the home's owner and group with mode 0750 on
//     the home's filesystem, in a home with mode 0750 (the rules
//     VerifySiteFiles and AdoptPublicHTML apply). Otherwise every PHP folder
//     of the site is left out.
//   - Each folder is opened below that handle with openat2, O_PATH (nothing
//     is read, and only search permission is needed on the way) and
//     RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS, so a
//     missing folder, a file in its place and a link at any component of
//     its path all count as not there.
//
// A folder left out is logged by site and path with the class of the
// reason, never a setting, and is written again at the first web change
// after it is back. A suspended site's folders are not checked: olsweb
// renders none for it. The tenant can still remove a folder between this
// check and the config test; olsTestPasses accepts exactly OpenLiteSpeed's
// line for that (phpFolderGoneLines).

// presentPHPFolders returns sites with each active site's PHP folders that
// are not there left out. sites itself is not changed. With no PHP folder
// in any active site it returns sites as given and opens nothing.
func (n *linuxSystem) presentPHPFolders(sites []olsweb.Site, tenantBroken map[string]bool) []olsweb.Site {
	if !slices.ContainsFunc(sites, func(s olsweb.Site) bool { return !s.Suspended && len(s.PHPFolders) > 0 }) {
		return sites
	}
	var homes *os.File
	if authority(n.opts.HomesDir) == nil {
		homes, _ = openRootDir(n.opts.HomesDir)
	}
	if homes != nil {
		defer homes.Close()
	}
	return keepPresentPHPFolders(homes, n.opts.HomesDir, sites, tenantBroken)
}

// keepPresentPHPFolders is presentPHPFolders below homes, the homes folder
// homesDir opened; nil when that folder is not root's alone, which leaves
// every PHP folder out.
func keepPresentPHPFolders(homes *os.File, homesDir string, sites []olsweb.Site, tenantBroken map[string]bool) []olsweb.Site {
	out := slices.Clone(sites)
	for i, s := range out {
		if s.Suspended || len(s.PHPFolders) == 0 {
			continue
		}
		var docRoot *os.File
		var cause error
		why := whyDocRootChanged
		switch {
		case homes == nil:
			cause, why = ErrUnavailable, whyHomesUntrusted
		case tenantBroken[olsweb.NamePrefix+s.Name]:
			cause = ErrRecovery
		default:
			docRoot, cause = openSiteDocRoot(homes, homesDir, s)
		}
		var kept []olsweb.PHPFolder
		for _, f := range s.PHPFolders {
			e, reason := cause, why
			if e == nil {
				e, reason = phpFolderThere(docRoot, f.Path), whyFolderNotThere
			}
			if e != nil {
				logPHPFolderLeftOut(s, f.Path, reason, e)
				continue
			}
			kept = append(kept, f)
		}
		if docRoot != nil {
			_ = docRoot.Close()
		}
		out[i].PHPFolders = kept
	}
	return out
}

// openSiteDocRoot opens a site's document root from homes without
// following a link, when it is where the broker made it and held as
// VerifySiteFiles wants it: <homes>/<user>/public_html, a directory of the
// home's owner and group with mode 0750 on the home's filesystem, in a home
// with mode 0750. ErrRecovery otherwise.
func openSiteDocRoot(homes *os.File, homesDir string, s olsweb.Site) (*os.File, error) {
	if !validUsername(s.Username) || s.DocRoot != filepath.Join(homesDir, s.Username, "public_html") {
		return nil, ErrRecovery
	}
	home, e := openDirectoryAt(int(homes.Fd()), s.Username)
	if e != nil {
		return nil, ErrRecovery
	}
	defer home.Close()
	uid, gid, _, e := ownerOfHandle(home)
	if e != nil {
		return nil, ErrRecovery
	}
	homeID, e := heldIdentity(home, uid, gid, 0750)
	if e != nil {
		return nil, ErrRecovery
	}
	public, e := openDirectoryAt(int(home.Fd()), "public_html")
	if e != nil {
		return nil, ErrRecovery
	}
	if id, e := heldIdentity(public, uid, gid, 0750); e != nil || id.Dev != homeID.Dev {
		_ = public.Close()
		return nil, ErrRecovery
	}
	return public, nil
}

// phpFolderThere answers nil when path, a PHP folder such as
// "/blog/wp-admin/", is a folder below docRoot reached without a link, and
// otherwise why not: ENOENT (missing), ENOTDIR (a file in its place, or on
// its way), ELOOP (a link at any component), or ErrInvalid for a path that
// is not a folder path.
func phpFolderThere(docRoot *os.File, path string) error {
	if !olsweb.ValidFolderPath(path) {
		return ErrInvalid
	}
	how := unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	}
	fd, e := unix.Openat2(int(docRoot.Fd()), strings.Trim(path, "/"), &how)
	if e != nil {
		return e
	}
	return unix.Close(fd)
}

// Why a PHP folder is left out, and what brings it back, as the log says it.
const (
	whyFolderNotThere = "the folder is missing from the website's public_html, or a file or a link is in its place or on its way; they apply again at the first web change after the folder is back"
	whyDocRootChanged = "the website's public_html is not the folder the broker recorded; they apply again at the first web change after the recorded public_html is back in place"
	whyHomesUntrusted = "the homes folder is not root's alone; they apply again at the first web change after it is root's alone again"
)

// logPHPFolderLeftOut says that a site's PHP folder is not in the config
// this change writes, why, and when it comes back. It names the site, its
// user, the folder's path as recorded and the class of the error, never a
// setting.
func logPHPFolderLeftOut(s olsweb.Site, path, why string, cause error) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: php folders: site=%s user=%s path=%q: its PHP settings are left out of the web server's config (error=%q), because %s\n", s.Name, s.Username, path, errorClass(cause), why)
}

// phpFolderGoneLines is, for each active site, the line `openlitespeed -t`
// prints for each PHP folder the site was rendered with when the folder is
// gone by the time the test reads the config: an [ERROR] in the context's
// own context, naming the folder's path as the vhost's docRoot followed by
// the folder (OpenLiteSpeed's default location for a plain context with no
// location of its own). olsTestPasses accepts these lines and no other.
func phpFolderGoneLines(sites []olsweb.Site) map[olsLine]bool {
	lines := map[olsLine]bool{}
	for _, s := range sites {
		if s.Suspended {
			continue
		}
		for _, f := range s.PHPFolders {
			context := "[config:server:vhosts:vhost:" + olsweb.NamePrefix + s.Name + ":context:" + f.Path + "]"
			lines[olsLine{isError: true, context: context, text: olsContextGone + s.DocRoot + f.Path}] = true
		}
	}
	return lines
}
