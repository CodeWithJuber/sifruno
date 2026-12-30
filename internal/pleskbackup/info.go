package pleskbackup

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/idna"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/cyberbackup"
)

// overSSH is the way out when a backup file cannot be read.
const overSSH = "Move the website over SSH instead: Move a website here, Another Linux server."

// website is what the settings file says of the one website that moves.
type website struct {
	domain, account string
	// taken is the account name it would have had, when another account here
	// has that one.
	taken string
	// home is the subscription's folder on the old server.
	home string
	// dom is the domain's element and host its web hosting's.
	dom, host *element
	databases []database
	// dumps are the databases by the name of their dump in the backup.
	dumps map[string]string
	sites []otherSite
	// notes are what the web server's settings lose, for the plan.
	judged settings
}

// database is one database of the subscription. dump is its dump's name in
// the backup, "" for none.
type database struct {
	name, kind, dump string
	users            []string
}

// otherSite is another website of the subscription, with its folder in the
// subscription's, "" when the backup does not say.
type otherSite struct {
	name, root string
	// closed says what keeps visitors out of it, "" for nothing.
	closed string
}

// inPublic says that the site's folder is one the main website serves, or
// may be.
func (o otherSite) inPublic() bool {
	return o.root == "" || o.root == "httpdocs" || strings.HasPrefix(o.root, "httpdocs/")
}

// settings is what a site's own web server settings mean for a move.
type settings struct {
	// closed says, in a few words, what limits who may see the site or
	// serves it from elsewhere; "" for nothing.
	closed string
	// statistics says that Plesk's own statistics folder is protected.
	statistics bool
	// nginxOnly says that nginx served the site alone, without Apache.
	nginxOnly bool
	// lost are the names of settings that are set and not carried, unknown
	// those Sifruno has no name for, and seen says that any were there.
	lost, unknown []string
	seen          bool
}

// asciiDomain is a domain as DNS has it: the settings file writes names in
// their own letters.
func asciiDomain(name string) (string, bool) {
	out, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimSpace(name), "."))
	out = strings.ToLower(out)
	return out, err == nil && cpsource.ValidDomain(out)
}

// folder is a document root as the settings file gives it, relative to the
// subscription's folder; "" for one that is not there or leads out of it.
func folder(root string) string {
	root = strings.Trim(root, "/")
	if root == "" || path.Clean(root) != root || root == ".." || strings.HasPrefix(root, "../") {
		return ""
	}
	return root
}

// website reads the settings file and refuses what this server does not
// move, before any of the website's files are read.
func (c *contents) website(names cyberbackup.Names) (*website, error) {
	root, err := parseInfo(c.info)
	clear(c.info)
	if err != nil {
		return nil, err
	}
	about, err := root.one("dump-info")
	if err != nil {
		return nil, err
	}
	for _, os := range about.all("os-description") {
		if strings.EqualFold(os.attr("type"), "windows") {
			return nil, &Refusal{"The backup is from Plesk on Windows, and Sifruno does not move websites from Windows."}
		}
	}
	switch domains := root.all("domain"); {
	case len(about.all("related-dumps/related-dump")) > 0:
		return nil, incremental()
	case root.attr("content-included") == "false":
		return nil, configurationOnly()
	case len(root.all("client"))+len(root.all("reseller"))+len(root.all("server")) > 0 || len(domains) > 1:
		return nil, whole()
	case len(domains) == 0:
		return nil, &Refusal{"The backup names no website. In Plesk, open the subscription's Backup & Restore, make a full backup there, and upload that file."}
	}
	w := &website{dom: root.all("domain")[0], dumps: map[string]string{}}
	domain, ok := asciiDomain(w.dom.attr("name"))
	if !ok {
		return nil, &Refusal{"The backup names no domain this server can use (" + clip(w.dom.attr("name")) + "). Upload the file as Plesk made it."}
	}
	w.domain = domain
	if w.host, err = w.dom.one("phosting"); err != nil {
		return nil, err
	}
	if w.host == nil {
		return nil, &Refusal{clip(domain) + " has no web hosting in Plesk (it forwards to another address, or has none), so there is no website to move. Make the backup of a subscription whose main domain has a website."}
	}
	switch folder(w.host.attr("www-root")) {
	case "httpdocs":
	case "":
		return nil, &Refusal{"The backup does not say which folder " + clip(domain) + " is served from, so files that no visitor could see might be open here. " + overSSH}
	default:
		return nil, &Refusal{"Plesk serves " + clip(domain) + " from the folder " + clip(w.host.attr("www-root")) + ", and this server serves httpdocs only, so files outside that folder would be open to everyone. In Plesk, set the website's document root to httpdocs with its files there, then make the backup again."}
	}
	if !c.has("user-data") {
		return nil, configurationOnly()
	}
	others := map[*element]bool{}
	for _, e := range w.siteElements() {
		others[e] = true
	}
	w.judged = judge(w.dom, others)
	if w.judged.closed != "" {
		return nil, closedSite(domain, w.judged.closed)
	}
	if err := w.otherSites(); err != nil {
		return nil, err
	}
	if err := c.databases(w); err != nil {
		return nil, err
	}
	user, err := w.host.one("preferences/sysuser")
	if err != nil {
		return nil, err
	}
	w.home = oldHome(about, user, domain)
	w.account, w.taken, err = accountName(user.attr("name"), domain, names)
	return w, err
}

func configurationOnly() error {
	return &Refusal{"The backup holds the settings only, not the website's files. In Plesk, make a full backup with the website's files and databases included, and upload that file."}
}

func closedSite(domain, what string) error {
	return &Refusal{"In Plesk, " + clip(domain) + " has " + what + ". Sifruno does not carry this, so the website could be open here to people who could not see it before. Remove it in Plesk, make the backup again, and protect the website here before its domain points here."}
}

// has says that the backup holds that part of the subscription itself.
func (c *contents) has(what string) bool {
	for name, p := range c.parts {
		if p.what == what && p.kind != "xml" && path.Dir(name)+"/" == path.Clean("./"+c.base)+"/" {
			return true
		}
	}
	return false
}

// oldHome is the subscription's folder on the old server, where its files
// name themselves by a full path.
func oldHome(about, user *element, domain string) string {
	if home := user.attr("home"); path.IsAbs(home) && path.Clean(home) == home && home != "/" {
		return home
	}
	for _, d := range about.all("cp-description/directories") {
		if vhosts := d.attr("vhosts"); path.IsAbs(vhosts) && path.Clean(vhosts) == vhosts && vhosts != "/" {
			return vhosts + "/" + domain
		}
	}
	return "/var/www/vhosts/" + domain
}

// accountName picks the account name the website keeps here, and the name
// it would have kept when another account here has that one: the old Linux
// user's, in the letters a name may have here, or the domain's first label.
func accountName(user, domain string, names cyberbackup.Names) (name, taken string, err error) {
	clean := func(s string, other rune) string {
		s = strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
				return r
			}
			return other
		}, strings.ToLower(s))
		return strings.TrimRight(s[:min(len(s), 32)], "_")
	}
	label, _, _ := strings.Cut(domain, ".")
	candidates := slices.DeleteFunc([]string{clean(user, '_'), clean(user, -1), clean(label, -1)}, func(c string) bool {
		return !cpsource.UserPattern.MatchString(c) || names.Valid != nil && !names.Valid(c)
	})
	if len(candidates) == 0 {
		return "", "", &Refusal{"Neither the website's system user on the old server nor its domain gives a name this server can use (3 to 32 lowercase letters, digits or _, starting with a letter, and not one the system keeps), so Sifruno does not move this backup."}
	}
	for _, c := range candidates {
		if names.Taken == nil || !names.Taken(c) {
			if c != candidates[0] {
				taken = candidates[0]
			}
			return c, taken, nil
		}
	}
	// Every name is taken: the move says so when it makes the account.
	return candidates[0], "", nil
}

// siteElements are the elements of the subscription's other websites.
func (w *website) siteElements() []*element {
	return slices.Concat(w.host.all("sites/site"), w.host.all("subdomains/subdomain"))
}

// within are the elements of that name anywhere in e, but not in others.
func (e *element) within(name string, others map[*element]bool) (out []*element) {
	for _, c := range e.inner {
		switch {
		case others[c]:
		case c.name == name:
			out = append(out, c)
		default:
			out = append(out, c.within(name, others)...)
		}
	}
	return out
}

// setting reads one <setting>: its name and value are elements in it, or
// attributes of its own. ok is false for one that cannot be read.
func (e *element) setting() (name, value []byte, ok bool) {
	name, value, ok = []byte(e.attr("name")), []byte(e.attr("value")), true
	for _, part := range e.inner {
		text, readable := part.value()
		switch part.name {
		case "name":
			name, ok = text, ok && readable
		case "value":
			value, ok = text, ok && readable
		default:
			ok = false
		}
	}
	return name, value, ok && len(name) > 0
}

// switchedOff are the values of a setting that does nothing.
var switchedOff = []string{"", "false", "0", "off", "no", "none"}

// guards are the words in a setting's name that say it may keep someone out.
var guards = []string{"deny", "denied", "allow", "access", "auth", "restrict", "protect", "password", "block", "forbid"}

// judge reads a site's web server settings: its protected folders, and the
// values of the page "Apache & nginx Settings" ([websettings]). They count
// wherever in the site's element they stand, since only posts of people show
// where Plesk puts some of them; others are the elements of other sites,
// which are judged by themselves. What it cannot read counts as closed.
func judge(site *element, others map[*element]bool) settings {
	var s settings
	for _, dir := range site.within("pdir", others) {
		if name := strings.Trim(dir.attr("name"), "/"); name == "plesk-stat" || strings.HasPrefix(name, "plesk-stat/") {
			// Plesk's own statistics, which are not in httpdocs.
			s.statistics = true
			continue
		}
		s.closed = "a password-protected folder (" + clip("/"+strings.Trim(dir.attr("name"), "/")) + ")"
		return s
	}
	var set []*element
	for _, e := range site.within("web-settings", others) {
		s.seen = true
		set = append(set, e.inner...)
	}
	for _, e := range set {
		name, value, readable := e.setting()
		kind, custom := customSettings[string(name)]
		lower := strings.ToLower(string(name))
		switch {
		case e.name != "setting" || !readable:
			s.closed = "a web server setting that could not be read (Apache & nginx Settings)"
			return s
		case len(value) == 0:
		case string(name) == "deny":
			s.closed = "a list of addresses that may not see it (Apache & nginx Settings, Deny access)"
			return s
		case custom:
			if restricted, elsewhere := closes(kind, value); restricted || elsewhere {
				what := "limit who may see it, or include another file"
				if !restricted {
					what = "serve another folder, or give it to a program"
				}
				s.closed = "additional web server directives that " + what + " (Apache & nginx Settings)"
				return s
			}
			s.lost = append(s.lost, "additional directives")
		case string(name) == "nginxProxyMode":
			s.nginxOnly = bytes.EqualFold(value, []byte("false"))
		case lostSettings[string(name)] != "":
			s.lost = append(s.lost, lostSettings[string(name)])
		case slices.Contains(switchedOff, strings.ToLower(string(value))), string(name) == "restrictFollowSymLinks":
		case slices.ContainsFunc(guards, func(word string) bool { return strings.Contains(lower, word) }):
			s.closed = "a web server setting that may limit who sees it (" + clip(string(name)) + ", Apache & nginx Settings)"
			return s
		case strings.HasPrefix(string(name), "nginx"):
			// What nginx passes on to Apache, serves itself and caches, which
			// means nothing here.
		default:
			s.unknown = append(s.unknown, clip(string(name)))
		}
	}
	slices.Sort(s.lost)
	s.lost = slices.Compact(s.lost)
	slices.Sort(s.unknown)
	s.unknown = slices.Compact(s.unknown)
	return s
}

// lostSettings are the settings a person sets to change what visitors get,
// by what the page calls them.
var lostSettings = map[string]string{
	"mimeTypes": "MIME types", "handlers": "Apache handlers", "directoryIndex": "index files",
}

// otherSites lists the subscription's other websites, and refuses one that
// is protected and whose folder the main website serves.
func (w *website) otherSites() error {
	for _, e := range w.siteElements() {
		o := otherSite{name: clip(e.attr("name"))}
		if ascii, ok := asciiDomain(e.attr("name")); ok {
			o.name = ascii
		}
		host, err := e.one("phosting")
		if err != nil {
			return err
		}
		if host == nil {
			host = e
		}
		o.root = folder(host.attr("www-root"))
		o.closed = judge(e, nil).closed
		if o.closed != "" && o.inPublic() {
			return closedSite(o.name, o.closed)
		}
		if len(w.sites) >= maxParts {
			return cpmove.ErrLimit
		}
		w.sites = append(w.sites, o)
	}
	return nil
}

// Plesk cuts the folder a database's dump is in to 25 characters
// ([structure]).
const databaseFolder = 25

// databases reads the subscription's databases and finds each one's dump.
func (c *contents) databases(w *website) error {
	// folders are the dumps by the folder they are in.
	folders := map[string][]string{}
	for name, p := range c.parts {
		inside, ok := strings.CutPrefix(name, c.base+"databases/")
		if folder, _, below := strings.Cut(inside, "/"); ok && below && p.kind != "xml" {
			folders[folder] = append(folders[folder], name)
		}
	}
	names := map[string]bool{}
	for _, e := range w.dom.all("databases/database") {
		d := database{name: e.attr("name"), kind: e.attr("type")}
		if d.name == "" {
			return badInfo()
		}
		if names[d.kind+" "+d.name] {
			return &Refusal{"The subscription has two databases named " + clip(d.name) + ", on two database servers, and nothing in the backup tells their dumps apart. " + overSSH}
		}
		if len(w.databases) >= maxDumps {
			return cpmove.ErrLimit
		}
		names[d.kind+" "+d.name] = true
		for _, u := range e.all("dbuser") {
			if len(d.users) >= maxDumps {
				return cpmove.ErrLimit
			}
			d.users = append(d.users, u.attr("name"))
		}
		for _, cid := range e.all("content/cid") {
			for _, file := range cid.all("content-file") {
				// The path is written from the subscription's folder in the
				// backup, or from the backup's root ([xsd12]).
				tail := path.Join(cid.attr("path"), string(bytes.TrimSpace(file.text)))
				for _, name := range []string{c.base + tail, tail} {
					if p, ok := c.parts[name]; ok && p.kind != "xml" && d.dump != name {
						if d.dump != "" {
							return twoDumps(d.name)
						}
						d.dump = name
						break
					}
				}
			}
		}
		w.databases = append(w.databases, d)
	}
	for i := range w.databases {
		d := &w.databases[i]
		if d.dump != "" {
			continue
		}
		found := folders[d.name]
		if len(found) == 0 && len(d.name) > databaseFolder {
			short := d.name[:databaseFolder]
			if same := slices.IndexFunc(w.databases, func(o database) bool { return o.name != d.name && strings.HasPrefix(o.name, short) }); same < 0 {
				found = folders[short]
			}
		}
		if len(found) > 1 {
			return twoDumps(d.name)
		}
		if len(found) == 1 {
			d.dump = found[0]
		}
	}
	for _, d := range w.databases {
		if d.dump == "" {
			continue
		}
		if _, twice := w.dumps[d.dump]; twice {
			return badInfo()
		}
		if d.kind == "mysql" && cpsource.DatabasePattern.MatchString(d.name) {
			w.dumps[d.dump] = d.name
		}
	}
	return nil
}

func twoDumps(db string) error {
	return &Refusal{"The backup holds more than one dump of the database " + clip(db) + ", and nothing says which is the newest. In Plesk, make a new full backup and upload that file."}
}

// handlerVersion is the PHP version in the name of one of Plesk's own PHP
// handlers ([handlers]).
var handlerVersion = regexp.MustCompile(`^plesk-php([0-9])([0-9])-`)
