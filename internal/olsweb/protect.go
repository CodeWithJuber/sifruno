package olsweb

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// Protected folders and blocked addresses are the access rules a person
// makes in the panel, beside the ones converted from a moved website's
// .htaccess (access.go). Root writes them into the site's vhconf.conf; no
// file of the website holds or changes them. What is said of OpenLiteSpeed
// here was read in its 1.9.6 source; the dev VM proof is folder-guard.
//
// A protected folder is a regex context as a converted password folder is,
// with a realm of its own. What that means for one request:
//
//   - The context is matched on the decoded, cleaned path (HttpReq::parseURI,
//     GPath::clean), so /a/%62/, /a//b/ and /a/c/../b/ are all /a/b/. The
//     comparison tells capitals apart, and so does the disk: /A/b/ is another
//     folder or none. An address of the folder that its context does not
//     match is closed, and so is one that still spells the folder in percent
//     codes once it is decoded (writeFolderContext). Somebody who knows the
//     password gets 403 there as well.
//   - The vhost's own rules run before the context is chosen
//     (HSPS_VHOST_REWRITE, then HSPS_CONTEXT_MAP): a redirect made in the
//     panel still answers first, with a 301 or 302 and nothing of the folder.
//     The website's .htaccess runs after (HSPS_CONTEXT_REWRITE), and not at
//     all in this context, whose rewriting is off: an address such a rule
//     would have made up below the folder is a 404 after signing in. A rule
//     elsewhere that leads into the folder asks for the password too, as the
//     context is chosen again for the new address (HSPS_AUTH_DONE back to
//     HSPS_CONTEXT_MAP), and so is one a script hands on (redirectEx).
//   - The password is asked before the answer for a name that is not there
//     is given (HSPS_CHECK_AUTH_ACCESS, then the 404 of HSPS_AUTH_DONE), so
//     401 says nothing of what the folder holds.
//   - A page in the cache goes through the same check, but the cache is kept
//     out of it as well: noCacheUrl makes the module neither look up nor
//     keep an address that holds the folder's path, so a page cached before
//     the folder was protected is not used again (uncachedFolders).
//   - An error page for 401 is shown without the password, as the website
//     set it (HttpSession::sendHttpError, KEEP_AUTH_INFO).
//   - A path whose name starts with a dot cannot be protected, so the
//     certificate challenge path never asks for a password.
//
// A whole website can ask for a password too (WholeSite), as the previews of
// pull requests do. Its context is the plain one of "/", not a regex: a regex
// context would take every address and run no .htaccess, and the document root
// is always there when the config loads. A plain context keeps the vhost's
// rewriting, and the contexts below it, a folder's PHP settings and the
// certificate challenge among them, take its password over
// (HttpContext::inherit). A regex context does not, so each of those asks for
// it itself, as in a protected folder (renderFolders). The challenge path is
// the one address that stays open: OpenLiteSpeed asks nobody for a password
// there (HttpSession::processContextAuth, isChallenge).
//
// Blocked addresses are the first rewrite rule of the vhost, in the form
// every suspended site's 403 has. OpenLiteSpeed's own list for a whole vhost
// (accessControl) is asked before it knows what is requested
// (HttpReq::processNewReqData), so a certificate authority that checks from
// an address in a blocked network would be refused, and the certificate
// would run out. Rewrite rules are left out for the challenge path
// (SKIP_REWRITE), and run before redirects, contexts and the cache's lookup.
// A WebSocket goes straight to its context's access check, past every
// rewrite rule, so a site whose app answers gets the list there too
// (renderApp).
//
// The address is the one OpenLiteSpeed has settled on for the request, as in
// the site's access log and for a converted address rule: the connection's
// own, or the visitor's that a trusted proxy such as Cloudflare names.

// ProtectedFolder is one folder that asks for a password: Path as a
// Folder's, or WholeSite, and then the only one. UserFile is OwnRealmFile of its users.
type ProtectedFolder struct {
	Path     string `json:"path"`
	UserFile string `json:"user_file"`
}

// WholeSite is the Path of a website that asks for a password everywhere.
const WholeSite = "/"

const (
	// MaxBlockedNetworks bounds a site's blocked addresses and networks.
	MaxBlockedNetworks = 64
	// MinBlockedBits is the widest network that can be blocked: a /8.
	MinBlockedBits = 8
	// ProtectedRealmName is what the browser is told it asks a password for.
	ProtectedRealmName = "Protected folder"
	// WholeSiteRealmName is the same for a whole website.
	WholeSiteRealmName = "Protected website"
)

var ownRealmFile = regexp.MustCompile(`^own-[0-9a-f]{32}[.]htpasswd$`)

// OwnRealmFile is the user file of a protected folder whose file holds
// users. Its name is made of the folder and the bytes, so a changed password
// is another file: the one in use stays until the config that names the new
// one has passed its test, and no cache can take one for the other.
func OwnRealmFile(site, path string, users []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", path)
	h.Write(users)
	return RealmRoot + "/" + site + "/own-" + hex.EncodeToString(h.Sum(nil)[:16]) + ".htpasswd"
}

// IsOwnRealmName reports whether name is the name of an OwnRealmFile, and
// not of a converted folder's file (RealmFile).
func IsOwnRealmName(name string) bool { return ownRealmFile.MatchString(name) }

// CheckProtected validates a site's protected folders beside its converted
// ones exactly as Validate does. A FieldError names the field as
// site.protected[i]...
func CheckProtected(name string, folders []Folder, protected []ProtectedFolder) error {
	if !siteNamePattern.MatchString(name) {
		return fieldErr("site.name", "must match %s", siteNamePattern)
	}
	return checkProtected("site", name, folders, protected)
}

// checkProtected: sorted by path, each once, none inside another, each with
// a user file of its own. A converted folder may be the same one, above or
// below (renderFolders says what each does then).
func checkProtected(field, name string, folders []Folder, protected []ProtectedFolder) error {
	if len(protected) > 0 && len(folders)+len(protected) > MaxFoldersPerSite {
		return fieldErr(field+".protected", "at most %d protected folders, converted ones included", MaxFoldersPerSite)
	}
	dir := RealmRoot + "/" + name + "/"
	files := map[string]bool{}
	for i, p := range protected {
		fp := fmt.Sprintf("%s.protected[%d]", field, i)
		if p.Path != WholeSite && !ValidFolderPath(p.Path) {
			return fieldErr(fp+".path", "must be / then folder names of letters, digits and . _ @ ~ -, none starting with a dot, each ending in /")
		}
		if i > 0 && protected[i-1].Path >= p.Path {
			return fieldErr(fp+".path", "folders must be sorted by path, each once")
		}
		for j := range i {
			if strings.HasPrefix(p.Path, protected[j].Path) {
				return fieldErr(fp+".path", "is inside protected[%d]", j)
			}
		}
		base, ok := strings.CutPrefix(p.UserFile, dir)
		if !ok || !IsOwnRealmName(base) || files[base] {
			return fieldErr(fp+".user_file", "must be a user file of its own in %s", dir)
		}
		files[base] = true
	}
	return nil
}

// CheckBlocked validates a site's blocked networks exactly as Validate
// does. A FieldError names the field as site.blocked[i].
func CheckBlocked(networks []string) error { return checkBlocked("site", networks) }

func checkBlocked(field string, networks []string) error {
	if len(networks) > MaxBlockedNetworks || !sortedOnce(networks) {
		return fieldErr(field+".blocked", "must list at most %d networks, sorted, each once", MaxBlockedNetworks)
	}
	for i, n := range networks {
		p, err := netip.ParsePrefix(n)
		if err != nil || !canonicalNetwork(n) || !p.Addr().Is4() || p.Bits() < MinBlockedBits {
			return fieldErr(fmt.Sprintf("%s.blocked[%d]", field, i), "must be a canonical IPv4 network of /%d or smaller", MinBlockedBits)
		}
	}
	return nil
}

// protectedAt is the protected folder that holds path, or is it.
func protectedAt(protected []ProtectedFolder, path string) (int, bool) {
	for i, p := range protected {
		if strings.HasPrefix(path, p.Path) {
			return i, true
		}
	}
	return 0, false
}

// OpenLiteSpeed sorts a vhost's contexts by their names before it reads them
// (HttpVHost::configVHContextList, compareContext) and takes the first regex
// that matches. Rules can lie in each other: a name closed below a folder with
// a rule of its own, a converted folder in a protected one or around it. So
// the name carries the order on every website: leadingGroups puts empty
// groups, which match nothing and change nothing, before the expression, and
// the context with more of them comes first.
const (
	leadCoded     = 4 // addresses that spell a folder in codes, closed
	leadDenied    = 3 // names closed to everyone
	leadInside    = 2 // a converted folder inside a protected one
	leadProtected = 1 // the protected folder
	leadAround    = 0 // every other converted folder, one around it included
)

// leadingGroups is what the expression of a context of this order starts with.
func leadingGroups(order int) string { return strings.Repeat("(?:)", order) }

func ownRealm(i int) string { return fmt.Sprintf("%sown%d", NamePrefix, i+1) }

// renderProtected writes the contexts of the protected folders. A converted
// folder at the same path or around it keeps its address rule here, and its
// password gives way: the nearest one a person set counts. One that is
// closed to everyone stays closed.
func renderProtected(b *bytes.Buffer, v site) {
	for i, p := range v.Protected {
		if p.Path == WholeSite {
			b.WriteString("\ncontext / {\n")
			kv(b, "allowBrowse", "1")
			kv(b, "realm", ownRealm(i))
			kv(b, "authName", WholeSiteRealmName)
			kv(b, "required", "valid-user")
			b.WriteString("}\n")
			continue
		}
		f := Folder{Path: p.Path, Hosts: HostsAll}
		if c, ok := coveringFolder(v.Folders, p.Path); ok {
			f.Hosts, f.Networks = c.Hosts, c.Networks
		}
		writeFolderContext(b, v, leadingGroups(leadProtected), f, folderRealm{block: ownRealm(i), name: ProtectedRealmName, required: "valid-user"})
	}
}

// blockedRules refuse every request from the networks.
func blockedRules(networks []string) []string {
	if len(networks) == 0 {
		return nil
	}
	var out []string
	for i, n := range networks {
		cond := "RewriteCond %{REMOTE_ADDR} " + addressPattern(netip.MustParsePrefix(n))
		if i < len(networks)-1 {
			cond += " [OR]"
		}
		out = append(out, cond)
	}
	return append(out, suspendedRules...)
}

// addressPattern matches the addresses of an IPv4 network as
// OpenLiteSpeed writes one in REMOTE_ADDR: four numbers without leading
// zeros.
func addressPattern(p netip.Prefix) string {
	a := p.Addr().As4()
	whole, rest := p.Bits()/8, p.Bits()%8
	out := "^"
	for i := range whole {
		out += fmt.Sprint(a[i])
		if i < 3 {
			out += `\.`
		}
	}
	switch {
	case whole == 4:
		out += "$"
	case rest > 0:
		out += "(?:" + numberPattern(int(a[whole]), int(a[whole])+1<<(8-rest)-1) + ")"
		if whole < 3 {
			out += `\.`
		} else {
			out += "$"
		}
	}
	return out
}

// numberPattern matches the whole numbers from low to high, one part for
// each ten.
func numberPattern(low, high int) string {
	var parts []string
	for ten := low / 10; ten <= high/10; ten++ {
		first, last := max(low, ten*10)%10, min(high, ten*10+9)%10
		part := fmt.Sprintf("[%d-%d]", first, last)
		if first == last {
			part = fmt.Sprint(first)
		}
		if ten > 0 {
			part = fmt.Sprint(ten) + part
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "|")
}
