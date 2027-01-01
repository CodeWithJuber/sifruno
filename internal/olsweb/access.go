package olsweb

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A site's protected folders, converted from the Apache .htaccess rules of a
// migrated site (internal/htaccess, convert.go), are written by the root
// broker into the site's vhconf.conf, never read from the tenant's files.
// Each folder is one regex context ("exp:") because OpenLiteSpeed 1.9.4
// drops a plain context whose location is missing when the config loads,
// which would open the folder once it came back, while a regex context is
// never checked that way and is matched before every other context
// (src/http/httpvhost.cpp configContext, src/http/httpreq.cpp
// processContext). The context has no location line: a regex context's
// default, "$DOC_ROOT$0", maps the whole matched URI under the document
// root. Its rewrite block has enable 0, so no rewrite rule runs for a path
// below the folder before the access check. Behind it stand closed contexts
// with a location of their own, so that an address of the folder meets its
// rule or nothing (writeFolderContext).
//
//	folder closed to all:      allowBrowse 0 and deny ALL (403)
//	  with names open to all:  the regex leaves those names out (negative
//	                           lookahead), so they get the site's normal
//	                           handling; a name is matched only below
//	                           folders whose names have no dot
//	hosts only / except:       accessControl allow/deny lists
//	realm:                     realm, authName, required, and a realm block
//	                           whose userDB is RealmFile(site, n)
//	names closed to all:       one more regex context, closed the same way
//	                           (403), for a path part with one of the names
//	                           or endings and everything below it, written
//	                           ahead of every folder's context
//
// A page in the cache meets these rules too: the cache module looks a page up
// once the context is chosen, and every request passes that context's access
// check before it is answered. Folders whose rule covers them are kept out of
// the cache as well (uncachedFolders).
//
// Every value is checked against an alphabet with no character the config
// grammar or the regex treats specially, apart from '.', which is written
// as [.].
//
// OpenLiteSpeed sorts the contexts by name and takes the first regex that
// matches (src/http/httpvhost.cpp configVHContextList,
// src/http/httpcontext.cpp HttpContext::match), and the names carry the order
// (leadingGroups): the names' contexts answer 403 before the context of any
// folder around them admits a client. The regex sees the decoded, cleaned path
// (src/http/httpreq.cpp normalizeDecodedReqPath). A names context at the
// site root leaves out the certificate challenge path
// (/.well-known/acme-challenge/ and a token of base64url characters), which
// the vhost serves from ACMEChallengeDir, never from the site. Names that
// include an index file (indexFiles) also close every folder's own address
// below Path: OpenLiteSpeed would answer it with that file, as Apache's
// mod_dir would have refused it.

// RealmRoot holds one root-owned directory per site with the user files of
// its realms, outside every home: OpenLiteSpeed reads them as the web server
// user when a request needs them, so the broker gives that user read access
// and no tenant can put a link there.
const RealmRoot = "/var/lib/sifruno-realms"

// Bounds for protected folders.
const (
	MaxFoldersPerSite  = 32
	MaxFolderNetworks  = 64
	MaxFolderNames     = 64
	MaxFolderUsers     = 64
	maxFolderPathBytes = 200
)

// Folder kinds of client address rule.
const (
	HostsAll    = "all"
	HostsNone   = "none"
	HostsOnly   = "only"
	HostsExcept = "except"
)

// Folder is one protected folder of an active site: Path (a URL path below
// the site root with a leading and trailing slash) and everything below it.
// Hosts is all, none, only or except; Networks are canonical prefixes for
// only and except. Allow names files open to every client in a folder
// whose Hosts is none. Realm asks for a password after the address check.
// Deny closes names below Path to every client whatever the rest says; a
// folder with Deny, hosts all and no realm closes only those names, and
// may be the site root "/".
type Folder struct {
	Path     string       `json:"path"`
	Hosts    string       `json:"hosts"`
	Networks []string     `json:"networks,omitempty"`
	Allow    []string     `json:"allow,omitempty"`
	Realm    *FolderRealm `json:"realm,omitempty"`
	Deny     *DenyNames   `json:"deny,omitempty"`
}

// DenyNames are the names a folder closes: a path part named one of Names
// or ending with one of Endings, and everything below it. Each list is
// sorted, each name once.
type DenyNames struct {
	Names   []string `json:"names,omitempty"`
	Endings []string `json:"endings,omitempty"`
}

// whole reports a folder whose rule covers the folder itself, not only
// names in it: its context takes the folder and everything below it.
func (f Folder) whole() bool { return f.Hosts != HostsAll || f.Realm != nil }

// indexFiles are the files every vhost serves for a folder's own address
// (renderVhost's index block).
var indexFiles = []string{"index.php", "index.html"}

func (d DenyNames) match(name string) bool {
	if slices.Contains(d.Names, name) {
		return true
	}
	for _, e := range d.Endings {
		if strings.HasSuffix(name, e) {
			return true
		}
	}
	return false
}

// FolderRealm is a folder's Basic password check. UserFile must be
// RealmFile(site name, n), n being the folder's place in the site's sorted
// list counted from 1. Users empty means any user in the file.
type FolderRealm struct {
	Name     string   `json:"name"`
	UserFile string   `json:"user_file"`
	Users    []string `json:"users,omitempty"`
}

// RealmFile is the user file of a site's nth folder (counted from 1).
func RealmFile(site string, n int) string {
	return RealmRoot + "/" + site + "/realm" + strconv.Itoa(n) + ".htpasswd"
}

var (
	folderPart       = regexp.MustCompile(`^[A-Za-z0-9_@~-][A-Za-z0-9._@~-]{0,126}$`)
	folderName       = regexp.MustCompile(`^[A-Za-z0-9_@-][A-Za-z0-9._@-]{0,126}$`)
	folderRealmName  = regexp.MustCompile(`^[A-Za-z0-9._,:()!?@-]([A-Za-z0-9 ._,:()!?@-]{0,62}[A-Za-z0-9._,:()!?@-])?$`)
	folderUserName   = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	staticFileSuffix = map[string]bool{
		"css": true, "js": true, "mjs": true, "map": true, "json": true, "txt": true, "xml": true,
		"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "avif": true, "svg": true,
		"ico": true, "bmp": true, "woff": true, "woff2": true, "ttf": true, "otf": true, "eot": true,
		"pdf": true, "mp3": true, "mp4": true, "webm": true, "ogg": true, "wav": true,
	}
)

// ValidFolderPath reports whether p can be a protected folder's path: '/',
// then folder names of letters, digits and . _ @ ~ -, none starting with a
// dot, each followed by '/', at most 200 bytes; never the site root.
func ValidFolderPath(p string) bool {
	if len(p) < 3 || len(p) > maxFolderPathBytes || p[0] != '/' || !strings.HasSuffix(p, "/") {
		return false
	}
	for _, part := range strings.Split(p[1:len(p)-1], "/") {
		if !folderPart.MatchString(part) {
			return false
		}
	}
	return true
}

// openName reports a file name a folder closed to all may open: a static
// file type, which OpenLiteSpeed never hands to a script handler.
func openName(name string) bool {
	dot := strings.LastIndexByte(name, '.')
	return folderName.MatchString(name) && dot > 0 && staticFileSuffix[strings.ToLower(name[dot+1:])]
}

// canonicalNetwork reports a prefix in netip's canonical form with no host
// bits set, not the whole address space.
func canonicalNetwork(s string) bool {
	p, err := netip.ParsePrefix(s)
	return err == nil && p.String() == s && p == p.Masked() && p.Bits() > 0 && !p.Addr().Is4In6() && p.Addr().Zone() == ""
}

func sortedOnce(list []string) bool {
	for i := 1; i < len(list); i++ {
		if list[i-1] >= list[i] {
			return false
		}
	}
	return true
}

// CheckFolders validates the protected folders of the site named name
// exactly as Validate does, so a caller can refuse them before it stores
// them. A FieldError names the field as site.folders[i]...
func CheckFolders(name string, folders []Folder) error {
	if !siteNamePattern.MatchString(name) {
		return fieldErr("site.name", "must match %s", siteNamePattern)
	}
	return checkFolders("site", name, folders)
}

// checkFolders validates a site's protected folders: sorted by path, each
// once, none inside another (their regex contexts would overlap), each with
// one consistent rule.
func checkFolders(field string, name string, folders []Folder) error {
	if len(folders) > MaxFoldersPerSite {
		return fieldErr(field+".folders", "at most %d protected folders", MaxFoldersPerSite)
	}
	for i, f := range folders {
		ff := fmt.Sprintf("%s.folders[%d]", field, i)
		// Only a folder that closes names alone may be the site root: its
		// context takes those names, not every path.
		if !ValidFolderPath(f.Path) && (f.Path != "/" || f.whole() || f.Deny == nil) {
			return fieldErr(ff+".path", "must be / then folder names of letters, digits and . _ @ ~ -, none starting with a dot, each ending in /")
		}
		if i > 0 && folders[i-1].Path >= f.Path {
			return fieldErr(ff+".path", "folders must be sorted by path, each once")
		}
		// Two folders' contexts must not overlap; a names context may, as
		// it only answers 403 and comes first.
		for j := range i {
			if f.whole() && folders[j].whole() && strings.HasPrefix(f.Path, folders[j].Path) {
				return fieldErr(ff+".path", "is inside folders[%d]", j)
			}
		}
		if err := checkDenyNames(ff, f); err != nil {
			return err
		}
		switch f.Hosts {
		case HostsAll, HostsNone:
			if len(f.Networks) != 0 {
				return fieldErr(ff+".networks", "only for hosts only or except")
			}
		case HostsOnly, HostsExcept:
			if len(f.Networks) == 0 || len(f.Networks) > MaxFolderNetworks || !sortedOnce(f.Networks) {
				return fieldErr(ff+".networks", "must list 1 to %d networks, sorted, each once", MaxFolderNetworks)
			}
			for k, n := range f.Networks {
				if !canonicalNetwork(n) {
					return fieldErr(fmt.Sprintf("%s.networks[%d]", ff, k), "must be a canonical IPv4 or IPv6 network")
				}
			}
		default:
			return fieldErr(ff+".hosts", "must be all, none, only or except")
		}
		if len(f.Allow) > 0 {
			if f.Hosts != HostsNone || f.Realm != nil {
				return fieldErr(ff+".allow", "only for a folder closed to all, without a realm")
			}
			if len(f.Allow) > MaxFolderNames || !sortedOnce(f.Allow) {
				return fieldErr(ff+".allow", "must list at most %d names, sorted, each once", MaxFolderNames)
			}
			for k, n := range f.Allow {
				if !openName(n) {
					return fieldErr(fmt.Sprintf("%s.allow[%d]", ff, k), "must be a static file name")
				}
			}
		}
		if f.Realm == nil {
			if f.Hosts == HostsAll && f.Deny == nil {
				return fieldErr(ff, "opens the folder to everyone: nothing to protect")
			}
			continue
		}
		if f.Hosts == HostsNone {
			return fieldErr(ff+".realm", "a folder closed to all never asks for a password")
		}
		if !folderRealmName.MatchString(f.Realm.Name) || strings.Contains(f.Realm.Name, "  ") {
			return fieldErr(ff+".realm.name", "must be 1 to 64 letters, digits, single spaces and . _ , : ( ) ! ? @ -")
		}
		if f.Realm.UserFile != RealmFile(name, i+1) {
			return fieldErr(ff+".realm.user_file", "must be %s", RealmFile(name, i+1))
		}
		if len(f.Realm.Users) > MaxFolderUsers || !sortedOnce(f.Realm.Users) {
			return fieldErr(ff+".realm.users", "must list at most %d users, sorted, each once", MaxFolderUsers)
		}
		for k, u := range f.Realm.Users {
			if !folderUserName.MatchString(u) {
				return fieldErr(fmt.Sprintf("%s.realm.users[%d]", ff, k), "must be 1 to 64 letters, digits and . _ @ -")
			}
		}
	}
	return nil
}

// denyName is a name or name ending a folder may close: letters, digits
// and . _ @ ~ -, not "." or "..".
var denyName = regexp.MustCompile(`^[A-Za-z0-9._@~-]{1,127}$`)

// checkDenyNames validates a folder's closed names: at least one, at most
// MaxFolderNames in all, each list sorted with each name once, and only
// beside a rule that does not close the whole folder already.
func checkDenyNames(ff string, f Folder) error {
	if f.Deny == nil {
		return nil
	}
	d := f.Deny
	if f.Hosts == HostsNone || len(f.Allow) > 0 {
		return fieldErr(ff+".deny", "only for a folder not closed to all")
	}
	n := len(d.Names) + len(d.Endings)
	if n == 0 || n > MaxFolderNames || !sortedOnce(d.Names) || !sortedOnce(d.Endings) {
		return fieldErr(ff+".deny", "must list 1 to %d names and endings, each list sorted, each once", MaxFolderNames)
	}
	for k, name := range append(slices.Clone(d.Names), d.Endings...) {
		if !denyName.MatchString(name) || name == "." || name == ".." {
			return fieldErr(fmt.Sprintf("%s.deny[%d]", ff, k), "must be 1 to 127 letters, digits and . _ @ ~ -")
		}
	}
	return nil
}

// regexQuote writes a checked folder or file name for PCRE: '.' is the only
// character of those alphabets with a meaning there.
func regexQuote(s string) string { return strings.ReplaceAll(s, ".", "[.]") }

// acmeToken is the certificate challenge path with a token (RFC 8555
// section 8.3: base64url characters) and nothing after it, for a names
// context at the site root to leave out.
const acmeToken = `[.]well-known/acme-challenge/[-_A-Za-z0-9]+(?!.)`

// denyPattern is the context regex of a folder's closed names: below the
// folder, a path part with one of the names or endings and everything
// below it, which covers a script's path info. Names that include an index
// file also close every folder address (ending in '/') below the folder.
// The end is (?!.) after an optional control character: Apache's
// <FilesMatch> '$' also matches before a final newline, and a '$' or '\'
// outside the rewrite rules is a character the config is never given.
func denyPattern(f Folder) string {
	var alts []string
	for _, n := range f.Deny.Names {
		alts = append(alts, regexQuote(n))
	}
	for _, e := range f.Deny.Endings {
		alts = append(alts, "[^/]*"+regexQuote(e))
	}
	p := "(?s)^" + regexQuote(f.Path)
	if f.Path == "/" {
		p += "(?!" + acmeToken + ")"
	}
	p += "(?:(?:.*/)?(?:" + strings.Join(alts, "|") + ")(?:/.*)?"
	if slices.ContainsFunc(indexFiles, f.Deny.match) {
		p += "|(?:.*/)?"
	}
	return p + ")[[:cntrl:]]?(?!.)"
}

// folderPattern is the folder's context regex. (?s) lets '.' match a newline
// too, so a file name with one cannot slip past the folder; (?!.) is the end
// of the URI. A closed folder with open names leaves out exactly those
// names, below folders whose names have no dot.
func folderPattern(f Folder) string {
	p := "(?s)^" + regexQuote(f.Path)
	if len(f.Allow) > 0 {
		names := make([]string, len(f.Allow))
		for i, n := range f.Allow {
			names[i] = regexQuote(n)
		}
		p += "(?!(?:[^/.]+/)*(?:" + strings.Join(names, "|") + ")(?!.))"
	}
	return p + ".*"
}

// singleAddress writes a one-address network as the address alone:
// OpenLiteSpeed's parseNetmask refuses /32 and /128.
func singleAddress(n string) string {
	p := netip.MustParsePrefix(n)
	if p.Bits() == p.Addr().BitLen() {
		return p.Addr().String()
	}
	return n
}

func addressList(networks []string) string {
	out := make([]string, len(networks))
	for i, n := range networks {
		out[i] = singleAddress(n)
	}
	return strings.Join(out, ", ")
}

// folderRealm is the password check a folder's context names: a realm block
// of the vhost, what the browser is told, and who may pass.
type folderRealm struct{ block, name, required string }

// realmBlock writes one realm of the vhost.
func realmBlock(b *bytes.Buffer, name, userFile string) {
	fmt.Fprintf(b, "\nrealm %s {\n", name)
	b.WriteString("  userDB  {\n")
	fmt.Fprintf(b, "    %-21s %s\n", "location", userFile)
	b.WriteString("  }\n")
	b.WriteString("}\n")
}

// renderFolders writes an active site's realms, converted folders and
// protected folders (protect.go).
func renderFolders(b *bytes.Buffer, v site) {
	for i, f := range v.Folders {
		if f.Realm != nil {
			realmBlock(b, fmt.Sprintf("%srealm%d", NamePrefix, i+1), f.Realm.UserFile)
		}
	}
	for i, p := range v.Protected {
		realmBlock(b, ownRealm(i), p.UserFile)
	}
	// The first regex context that matches answers, by name (leadingGroups).
	if len(v.Protected) > 0 || slices.ContainsFunc(v.Folders, func(f Folder) bool { return f.whole() && f.Hosts != HostsNone }) {
		writeClosedContext(b, leadingGroups(leadCoded)+codedDots)
	}
	for _, f := range v.Folders {
		if f.Deny == nil {
			continue
		}
		writeClosedContext(b, leadingGroups(leadDenied)+denyPattern(f))
	}
	for i, f := range v.Folders {
		if !f.whole() {
			continue
		}
		var realm folderRealm
		if f.Realm != nil {
			realm = folderRealm{block: fmt.Sprintf("%srealm%d", NamePrefix, i+1), name: f.Realm.Name, required: "valid-user"}
			if len(f.Realm.Users) > 0 {
				realm.required = "user " + strings.Join(f.Realm.Users, " ")
			}
		}
		lead := leadAround
		if own, ok := protectedAt(v.Protected, f.Path); ok {
			if v.Protected[own].Path == f.Path {
				continue // renderProtected writes one context for both
			}
			// A converted folder inside a protected one keeps its rule, and
			// asks for the protected folder's password unless it has its own.
			lead = leadInside
			if f.Realm == nil {
				realm = folderRealm{block: ownRealm(own), name: ProtectedRealmName, required: "valid-user"}
			}
		}
		writeFolderContext(b, v, leadingGroups(lead), f, realm)
	}
	renderProtected(b, v)
}

// closedTwin ends the name of the context that closes a folder behind the
// one with its rule. The empty group leaves what the name matches as it is,
// and no other name of a vhost can sort between the two
// (HttpVHost::configVHContextList).
const closedTwin = "(?:)"

// writeFolderContext writes a folder whose rule covers the folder itself: the
// context with its rule and, unless that one is closed already, two closed
// ones. The first has the same addresses and comes directly after it:
// OpenLiteSpeed takes the first that matches, so whatever the rule's context
// cannot match stays closed. The second has the addresses that are not the
// folder's but spell it in percent codes (codedPattern).
func writeFolderContext(b *bytes.Buffer, v site, lead string, f Folder, realm folderRealm) {
	if f.Hosts == HostsNone {
		writeClosedContext(b, lead+folderPattern(f))
		return
	}
	b.WriteString("\ncontext exp:" + lead + folderPattern(f) + " {\n")
	kv(b, "allowBrowse", "1")
	if realm.block != "" {
		kv(b, "realm", realm.block)
		kv(b, "authName", realm.name)
		kv(b, "required", realm.required)
	}
	b.WriteString("  accessControl  {\n")
	switch f.Hosts {
	case HostsAll:
		fmt.Fprintf(b, "    %-21s %s\n", "allow", "ALL")
	case HostsOnly:
		fmt.Fprintf(b, "    %-21s %s\n", "allow", addressList(f.Networks))
		fmt.Fprintf(b, "    %-21s %s\n", "deny", "ALL")
	case HostsExcept:
		fmt.Fprintf(b, "    %-21s %s\n", "allow", "ALL")
		fmt.Fprintf(b, "    %-21s %s\n", "deny", addressList(f.Networks))
	}
	b.WriteString("  }\n")
	b.WriteString("  rewrite  {\n")
	fmt.Fprintf(b, "    %-21s %s\n", "enable", "0")
	b.WriteString("  }\n")
	// The regex context inherits only the vhost's PHP settings, and wins
	// over a plain context for the same paths, so it carries what every PHP
	// folder at or above it gives (phpfolders.go).
	writeContextPHPIni(b, mergedPHPSettings(v.PHPFolders, f.Path))
	b.WriteString("}\n")
	writeClosedContext(b, lead+folderPattern(f)+closedTwin)
	writeClosedContext(b, leadingGroups(leadCoded)+codedPattern(f.Path))
}

// codedDots matches a folder name of one or two dots, or a slash next to
// one, that is still written in percent codes. OpenLiteSpeed has decoded and
// cleaned the address by then, so none is left in plain writing. A folder
// that really has the name "%2e" is closed with it.
const codedDots = `(?s)^.*(?:/|%2[Ff])(?:[.]|%2[Ee])(?:[.]|%2[Ee])?(?:/|%2[Ff]|(?!.))`

// codedPattern matches the addresses at and below path in which a character
// of path is still written as a percent code after OpenLiteSpeed has decoded
// the address. They name no folder of the website; the one they spell has a
// rule, so nothing answers there.
func codedPattern(path string) string {
	var p strings.Builder
	p.WriteString("(?s)^(?!" + regexQuote(path) + ")")
	for i := range len(path) {
		if path[i] == '/' {
			p.WriteString("(?:/|%2[Ff])+")
			continue
		}
		p.WriteString("(?:" + regexQuote(path[i:i+1]) + "|%")
		for _, digit := range strings.ToUpper(hex.EncodeToString([]byte{path[i]})) {
			if digit > '9' {
				p.WriteString("[" + string(digit) + strings.ToLower(string(digit)) + "]")
			} else {
				p.WriteRune(digit)
			}
		}
		p.WriteString(")")
	}
	return p.String()
}

// writeClosedContext writes a regex context that lets nobody in, whatever
// would answer: a file, a script or the page cache. Every request passes the
// access check (HttpSession::processContextAuth), and deny ALL refuses it
// there. allow ALL stands beside it because a list without an allowed one is a
// warning, which fails the config test; it opens nothing, as the allowed list
// is read first and ALL has one value (ConfigCtx::configSecurity,
// AccessControl::addSubNetControl). The location is the empty root-owned
// SuspendedDocRoot: OpenLiteSpeed then looks for the context's .htaccess
// there, not at a name in the tenant's document root, which it would read as
// root when the config loads (HttpContext::config, configRewriteRule).
func writeClosedContext(b *bytes.Buffer, pattern string) {
	b.WriteString("\ncontext exp:" + pattern + " {\n")
	kv(b, "location", SuspendedDocRoot+"/")
	kv(b, "allowBrowse", "0")
	b.WriteString("  accessControl  {\n")
	fmt.Fprintf(b, "    %-21s %s\n", "allow", "ALL")
	fmt.Fprintf(b, "    %-21s %s\n", "deny", "ALL")
	b.WriteString("  }\n")
	b.WriteString("  rewrite  {\n")
	fmt.Fprintf(b, "    %-21s %s\n", "enable", "0")
	b.WriteString("  }\n")
	b.WriteString("}\n")
}

// checkFolderListeners refuses a folder closed to some networks only
// (except) while a listener has an IPv6 address. A "*" listener binds IPv4
// only (src/socket/gsockaddr.cpp: an address without '[' is AF_INET, "*"
// INADDR_ANY), so every client is an IPv4 address there. An IPv6 listener
// is dual-stack on Linux and sees IPv4 clients as ::ffff:a.b.c.d, which
// AccessControl::hasAccess(const in6_addr&) (src/util/accesscontrol.cpp)
// looks up in the IPv6 lists only: addIPControl and addSubNetControl store
// mapped and IPv4 entries in the IPv4 lists, so an IPv4 deny entry would
// miss and the client would be let in. A folder open to some networks only
// fails closed there (deny ALL covers both families) and is kept.
func checkFolderListeners(listeners []Listener, sites []Site) error {
	ipv6 := false
	for _, l := range listeners {
		if a, err := netip.ParseAddr(l.Address); err == nil && a.Is6() {
			ipv6 = true
		}
	}
	if !ipv6 {
		return nil
	}
	for i, s := range sites {
		if len(s.Blocked) > 0 {
			return fieldErr(fmt.Sprintf("sites[%d].blocked", i), "blocked addresses need IPv4 listeners only: an IPv6 listener sees IPv4 clients as ::ffff: addresses the rule misses")
		}
		for j, f := range s.Folders {
			if f.Hosts == HostsExcept {
				return fieldErr(fmt.Sprintf("sites[%d].folders[%d].hosts", i, j), "a folder closed to some networks needs IPv4 listeners only: an IPv6 listener sees IPv4 clients as ::ffff: addresses its deny list misses")
			}
		}
	}
	return nil
}

// FolderRealmFiles lists the user files a site's folders name, in order.
func FolderRealmFiles(folders []Folder) []string {
	var out []string
	for _, f := range folders {
		if f.Realm != nil {
			out = append(out, f.Realm.UserFile)
		}
	}
	return slices.Clip(out)
}
