package cyberbackup

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// databasePrefix is how CyberPanel's database pages start the name of a
// website's databases and users (doc.go, [prefix]).
func databasePrefix(domain string) string {
	label, _, _ := strings.Cut(strings.ReplaceAll(domain, "-", ""), ".")
	if len(label) > 5 {
		label = label[:4]
	}
	return label
}

// account picks the account name the website keeps here, and the name it
// would have kept when another account here has that one. A database here
// is named after its account, and a website's settings name its database,
// so the name the old databases start with comes first: they move
// unrenamed. The old Linux account is the next best.
func account(domain, externalApp string, databases []database, names Names) (name, taken string, err error) {
	prefix := databasePrefix(domain)
	named := slices.ContainsFunc(databases, func(d database) bool { return strings.HasPrefix(d.name, prefix+"_") })
	candidates := []string{externalApp, strings.ToLower(externalApp), strings.ToLower(prefix)}
	if named {
		candidates = append([]string{prefix}, candidates...)
	}
	candidates = slices.DeleteFunc(candidates, func(c string) bool {
		return !cpsource.UserPattern.MatchString(c) || names.Valid != nil && !names.Valid(c)
	})
	if len(candidates) == 0 {
		return "", "", &Refusal{"Neither the website's account on the old server nor its domain gives a name this server can use (3 to 32 lowercase letters, digits or _, starting with a letter, and not one the system keeps), so Sifruno does not move this backup."}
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

func owned(account, name string) bool {
	return cpsource.DatabasePattern.MatchString(name) && strings.HasPrefix(name, account+"_") && len(name) > len(account)+1
}

// databaseUser is one account of a database, at one host.
type databaseUser struct{ name, host, hash string }

type database struct {
	name  string
	users []databaseUser
}

// databases reads meta.xml's list, refusing a database or an account of one
// that is listed twice.
func databases(meta *element) ([]database, error) {
	list, err := meta.list("Databases", "database")
	if err != nil {
		return nil, err
	}
	if len(list) > maxDumps {
		return nil, cpmove.ErrLimit
	}
	out := make([]database, 0, len(list))
	names, total := map[string]bool{}, 0
	for _, e := range list {
		// An older release put one user straight in the database.
		v, err := e.values("dbName", "dbUser", "password")
		if err != nil {
			return nil, err
		}
		if v[1] != "" || v[2] != "" {
			return nil, older()
		}
		if v[0] == "" || names[v[0]] {
			return nil, badMeta()
		}
		names[v[0]] = true
		d, seen := database{name: v[0]}, map[string]bool{}
		for _, u := range e.all("databaseUsers") {
			v, err := u.values("dbUser", "dbHost", "password")
			if err != nil {
				return nil, err
			}
			key := v[0] + "@" + v[1]
			if total++; total > 4*maxDumps {
				return nil, cpmove.ErrLimit
			}
			if v[0] == "" || seen[key] {
				return nil, badMeta()
			}
			seen[key] = true
			d.users = append(d.users, databaseUser{v[0], v[1], v[2]})
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b database) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

var (
	nativeHash = regexp.MustCompile(`^\*[0-9A-F]{40}$`)
	// phpSelection is "PHP 8.3", or an older spelling of it (doc.go, [php]).
	phpSelection = regexp.MustCompile(`^(?:[Pp][Hh][Pp] ?)?([0-9])\.?([0-9])$`)
)

// archive puts the model together once every entry is read.
func (rd *reader) archive() (*cpmove.Archive, error) {
	if rd.meta == nil {
		return nil, ErrNotCyberPanel
	}
	meta, err := parseMeta(rd.meta)
	if err != nil {
		return nil, err
	}
	v, err := meta.values("BackupWholeDir", "masterDomain", "externalApp", "phpSelection")
	if err != nil {
		return nil, err
	}
	// CyberPanel does not lower a domain's case: its folder, its files and
	// its databases' prefix keep the spelling, and only the name here is
	// lower case.
	wholeHome, written, externalApp, selection := v[0], v[1], v[2], v[3]
	domain := strings.ToLower(written)
	switch {
	case !cpsource.ValidDomain(domain):
		return nil, &Refusal{"The backup's meta.xml names no domain this server can use (masterDomain). Upload the file as CyberPanel made it."}
	case wholeHome != "1":
		return nil, older()
	case !rd.public && rd.publicLink:
		return nil, &Refusal{"The website's public_html folder is a link, not a folder, and Sifruno does not move such a website. On the old server, put the files in a real public_html folder, then make the backup again."}
	case !rd.public:
		return nil, &Refusal{"The backup holds no public_html folder of " + clip(domain) + ", so no website. Make the backup again on the old server."}
	}
	listed, err := databases(meta)
	if err != nil {
		return nil, err
	}
	name, taken, err := account(written, externalApp, listed, rd.names)
	if err != nil {
		return nil, err
	}
	children, err := childDomains(meta)
	if err != nil {
		return nil, err
	}
	links, err := rd.model.Links(rd.ctx)
	if err != nil {
		return nil, err
	}
	s := &sitemodel.Site{Source: sitemodel.SourceCyberPanel, Account: name, Domain: domain, WWW: !strings.HasPrefix(domain, "www."),
		Home: "/home/" + written, DocRoot: "public_html", Aliases: []string{}, Databases: []sitemodel.Database{}, Users: []sitemodel.User{},
		Cron: []cpsource.CronLine{}, PHP: sitemodel.PHP{Settings: []sitemodel.Setting{}},
		Rules: sitemodel.Rules{Redirects: []sitemodel.Redirect{}, Folders: []string{}, Rewrites: []string{}}, NotCarried: []sitemodel.Item{}}
	a := &cpmove.Archive{Users: []cpsource.DatabaseUser{}, HomeBytes: rd.homeBytes, Links: links}

	if err := rd.protection(s, children); err != nil {
		return nil, err
	}
	if err := rd.checkServed(s, written, children); err != nil {
		return nil, err
	}
	if taken != "" {
		s.Skip("info", "An account named "+taken+" is on this server already, so this website's account is "+name+".", "")
	}

	// Databases first: their notes are the ones to see.
	if err := rd.databases(a, s, listed); err != nil {
		return nil, err
	}
	s.Skip("files", "The website's folder was "+s.Home+" on the old server and is /home/"+s.Account+" here. The move changes no file that names the old path: search PHP files, .user.ini and .htaccess for "+s.Home+" and change it (Wordfence's auto_prepend_file and WP Super Cache's WPCACHEHOME are such lines). Password files that .htaccess names with AuthUserFile are found at the new place.", "")
	s.Skip("files", "CyberPanel leaves every file and folder named logs, backup, incbackup, incrementalbackups, lscache or .wp-cli out of its backups, at any depth. If the website keeps files under such a name (a plugin's folder, say), copy them from the old server.", "")
	if rd.htaccess != nil {
		s.HtaccessSettings("public_html/.htaccess", rd.htaccess)
	}
	if rd.bigHtaccess {
		s.Skip("php", "The website's .htaccess is larger than "+strconv.Itoa(htaccess.MaxFileBytes>>20)+" MiB, so its PHP settings were not read. Set the ones the website needs again here.", "public_html/.htaccess")
	}
	s.DiskUsedMiB = (rd.homeBytes + 1<<20 - 1) >> 20

	rd.certificates(a, s, written)

	rd.php(s, selection)
	if err := aliases(s, meta, children); err != nil {
		return nil, err
	}
	if err := notCarried(s, meta, children, rd.mail); err != nil {
		return nil, err
	}
	s.Skip("cron", "A CyberPanel backup holds no scheduled jobs, so none are carried. If the old website had jobs, add them on the website's Cron jobs page.", "")
	s.Skip("rule", "The web server settings CyberPanel keeps outside .htaccess (vhost.conf and apache.conf: rewrite rules, redirects, headers, PHP limits) are not carried, so those rules are lost: set the ones the website needs again here. Password protection, access rules and rules that answer an error (403, 404, 410) there stop the move instead.", "")
	rd.leftOut(s)
	if rd.hardLinkCount > 0 {
		s.Skip("files", "Second names (hard links) of other files were not copied ("+strconv.Itoa(rd.hardLinkCount)+"): "+strings.Join(rd.hardLinks, ", ")+". Copy those the website needs from the old server.", "")
	}
	if rd.odd {
		s.Skip("files", "A device, pipe or other special file was not copied.", "")
	}
	if err := s.Check(); err != nil {
		return nil, err
	}
	a.Site = *s
	return a, nil
}

// certificates takes the main domain's certificate and key, and names any
// other the backup holds.
// The files are named with the domain as the old server wrote it.
func (rd *reader) certificates(a *cpmove.Archive, s *sitemodel.Site, written string) {
	full, key, leaf := written+".fullchain.pem", written+".privkey.pem", written+".cert.pem"
	switch {
	case len(rd.pems[full]) > 0:
		a.Certificate(s, slices.Concat(rd.pems[full], []byte("\n"), rd.pems[key]), full)
	case rd.pems[key] != nil || rd.pems[leaf] != nil:
		s.Skip("certificate", "The backup holds no full chain for "+s.Domain+"'s certificate, so it was not carried. The website gets a new one once its domain points here.", full)
	}
	others := 0
	for name := range rd.pems {
		if name != full && name != key && name != leaf {
			others++
		}
	}
	if others > 0 {
		s.Skip("certificate", "Certificates and keys of other names than "+s.Domain+" are not carried ("+strconv.Itoa(others)+" file(s)).", "")
	}
}

// leftOut names the parts of the backup that are not the website.
func (rd *reader) leftOut(s *sitemodel.Site) {
	if len(rd.left) > 0 {
		s.Skip("files", "Left out of the home folder, as logs, other backups, caches and old keys: "+strings.Join(slices.Sorted(maps.Keys(rd.left)), ", ")+".", "")
	}
	if rd.others > 0 {
		s.Skip("files", "The backup holds "+strconv.Itoa(rd.others)+" file(s) beside the website that CyberPanel is not known to put there; they were not carried.", "")
	}
	s.Skip("domain", "The website owner's CyberPanel sign-in, package and limits are not carried.", "meta.xml")
}

// databases takes the account's own databases, their dumps and their users.
func (rd *reader) databases(a *cpmove.Archive, s *sitemodel.Site, listed []database) error {
	users := map[string]*cpsource.DatabaseUser{}
	order := []string{}
	// hashes are each user's hash at localhost and at 127.0.0.1.
	hashes := map[string]string{}
	inMeta := map[string]bool{}
	carry, why := rd.wordPress(s.Account, listed)
	if why != "" {
		s.Skip("database", why+" See what is said of each database below, or write the names plainly on the old server and make the backup again.", "public_html/wp-config.php")
	}
	// It comes first, so no limit below leaves it out.
	if carry != nil {
		s.Databases = append(s.Databases, sitemodel.Database{Name: carry.name, SourceName: carry.source, Dump: "mysql/" + carry.source + ".sql"})
		users[carry.user] = &cpsource.DatabaseUser{Name: carry.user, Grants: []cpsource.Grant{{Database: carry.name, Privileges: []string{"ALL PRIVILEGES"}}}}
		order = append(order, carry.user)
		hashes[carry.user+"@localhost"] = carry.hash
		becomes := " becomes " + carry.user
		if carry.user == carry.sourceUser {
			becomes = " keeps its name"
		}
		s.Skip("info", "The database "+carry.source+" becomes "+carry.name+" and its user "+carry.sourceUser+becomes+", with the password wp-config.php gives: names here start with the account's name. wp-config.php is changed to the new names.", "public_html/wp-config.php")
	}
	for _, d := range listed {
		inMeta[d.name] = true
		empty, dumped := rd.dumps[d.name]
		if carry != nil && d.name == carry.source {
			continue
		}
		if !owned(s.Account, d.name) {
			why := "is not named after the account (" + s.Account + "_ and a suffix)"
			if !cpsource.DatabasePattern.MatchString(d.name) {
				why = "has a name this server cannot use (letters, digits and _, at most 64)"
			}
			advice := "if the website uses it (see wp-config.php for WordPress), import its dump, the file of its name ending in .sql, into a new database here and put the new name and password in the website's settings."
			if !dumped || empty {
				advice = "the backup holds no dump of it either. If the website uses it, make the backup again and check that CyberPanel's main log names no failed dump."
			}
			s.Skip("database", "The database "+clip(d.name)+" "+why+", so neither it nor its users were carried. CyberPanel's one-click installers make such names, and only the one a plain wp-config.php names is renamed: "+advice, "meta.xml")
			continue
		}
		if !dumped || empty {
			return &Refusal{"The backup names the database " + d.name + " but holds no dump of it (" + d.name + ".sql). Make the backup again, and check CyberPanel's main log if the database is left out again."}
		}
		if len(s.Databases) == sitemodel.MaxDatabases {
			s.Skip("database", "The website has more databases than one move carries; "+d.name+" was not carried.", d.name+".sql")
			continue
		}
		s.Databases = append(s.Databases, sitemodel.Database{Name: d.name, Dump: "mysql/" + d.name + ".sql"})
		found := false
		for _, u := range d.users {
			switch {
			case !owned(s.Account, u.name):
				s.Skip("database", "The database user "+clip(u.name)+" is not named after the account, so it was not carried.", "meta.xml")
				continue
			case u.host != "localhost" && u.host != "127.0.0.1":
				s.Skip("database", "A sign-in of "+u.name+" from hosts other than this server was not carried: the website reaches its database on this server only.", "meta.xml")
				continue
			}
			user := users[u.name]
			if user == nil {
				if len(order) == sitemodel.MaxUsers {
					s.Skip("database", "The website has more database users than one move carries.", "meta.xml")
					continue
				}
				user = &cpsource.DatabaseUser{Name: u.name, Grants: []cpsource.Grant{}}
				users[u.name] = user
				order = append(order, u.name)
			}
			found = true
			// The renamed database's user has the password wp-config.php
			// gives, also where another database names it.
			if nativeHash.MatchString(u.hash) && (carry == nil || u.name != carry.user) {
				// One account at one host has one password.
				key := u.name + "@" + u.host
				if old, ok := hashes[key]; ok && old != u.hash {
					return badMeta()
				}
				hashes[key] = u.hash
			}
			if !slices.ContainsFunc(user.Grants, func(g cpsource.Grant) bool { return g.Database == d.name }) {
				user.Grants = append(user.Grants, cpsource.Grant{Database: d.name, Privileges: []string{"ALL PRIVILEGES"}})
			}
		}
		if !found {
			s.Skip("database", "The backup names no user for the database "+d.name+" on the old server itself. Its data moves; make a user for it on the website's Databases page.", "meta.xml")
		}
	}
	for _, db := range slices.Sorted(maps.Keys(rd.dumps)) {
		if !inMeta[db] {
			s.Skip("database", "The backup holds a dump that meta.xml does not list, so it was not carried.", db+".sql")
		}
	}
	if rd.badDumps > 0 {
		s.Skip("database", "The backup holds "+strconv.Itoa(rd.badDumps)+" dump(s) whose file names are not database names this server can use; they were not carried.", "")
	}
	for _, name := range order {
		u := *users[name]
		if u.Hash = hashes[name+"@localhost"]; u.Hash == "" {
			u.Hash = hashes[name+"@127.0.0.1"]
		}
		if u.Hash == "" {
			u.Problem = "The backup keeps no mysql_native_password hash for " + u.Name + " (it uses another sign-in method), so its password cannot move as it is."
		}
		a.Users = append(a.Users, u)
		s.Users = append(s.Users, sitemodel.User{Name: u.Name, HasHash: u.Hash != "", Grants: u.Grants})
	}
	if len(order) > 0 {
		s.Skip("database", "Each database user gets all privileges on its database, from this server only. If the old server limited one, that is not carried.", "")
	}
	return nil
}

func (rd *reader) php(s *sitemodel.Site, selection string) {
	if m := phpSelection.FindStringSubmatch(selection); m != nil {
		// One spelling, which cpsource.PHPVersion reads again for the move.
		s.PHP.Source = "PHP " + m[1] + "." + m[2]
		s.PHP.Version, s.PHP.Exact = cpsource.PHPVersion(s.PHP.Source)
		return
	}
	s.PHP.Version = cpsource.DefaultPHP
	s.Skip("php", "The backup does not name a PHP version Sifruno reads, so the copy runs PHP "+s.PHP.Version+". Check its pages, and change the version on the website's page if it needs another.", "meta.xml")
}

// childDomain is a child domain of meta.xml.
type childDomain struct {
	name, path string
	suspended  bool
}

func childDomains(meta *element) ([]childDomain, error) {
	list, err := meta.list("ChildDomains", "domain")
	if err != nil {
		return nil, err
	}
	out := make([]childDomain, 0, len(list))
	for _, c := range list {
		v, err := c.values("domain", "path", "state")
		if err != nil {
			return nil, err
		}
		if v[1] != "" {
			v[1] = path.Clean(v[1])
		}
		// A backup of an older release names no state: the child runs.
		out = append(out, childDomain{v[0], v[1], v[2] != "" && v[2] != "1"})
	}
	return out, nil
}

// sameRoot says that a child domain serves the website's own folder, as
// the other names made on CyberPanel's create-domain page do.
func (c childDomain) sameRoot(s *sitemodel.Site) bool { return c.path == s.Home+"/public_html" }

// inPublic says that a child domain's folder is one the website serves.
func (c childDomain) inPublic(s *sitemodel.Site) bool {
	return c.path == s.Home+"/public_html" || strings.HasPrefix(c.path, s.Home+"/public_html/")
}

// checkServed refuses a backup whose settings cannot be checked, or serve
// another folder than public_html, or a program: what no visitor saw there
// would be open here.
// CyberPanel leaves a vhost.conf out without a word (doc.go, [backup]).
func (rd *reader) checkServed(s *sitemodel.Site, written string, children []childDomain) error {
	missing := func(domain string) error {
		return &Refusal{"The backup holds no web server settings (vhost.conf) of " + clip(domain) + ", so whether it has password protection, and which folder it serves, could not be checked. On the old server, check that /usr/local/lsws/conf/vhosts/" + clip(domain) + "/vhost.conf exists, then make the backup again."}
	}
	allowed := []string{"$VH_ROOT/public_html", "$DOC_ROOT", "/home/" + written + "/public_html"}
	check := func(domain, file string) error {
		if rd.served[file].program {
			return &Refusal{"CyberPanel gives every visitor of " + clip(domain) + " to a program (a proxy in " + clip(file) + "). Sifruno would serve the files in public_html instead, so the program would not run and its files would be open to everyone. Such a website is not moved."}
		}
		for _, root := range rd.served[file].roots {
			if !slices.Contains(allowed, root) {
				return &Refusal{"CyberPanel serves " + clip(domain) + " from " + clip(root) + " (" + clip(file) + "), and Sifruno serves public_html only, so files above that folder would be open to everyone. On the old server, serve the website from public_html, then make the backup again."}
			}
		}
		return nil
	}
	if _, ok := rd.served["vhost.conf"]; !ok {
		return missing(s.Domain)
	}
	if !rd.served["vhost.conf"].main {
		return &Refusal{"CyberPanel's settings of " + clip(s.Domain) + " (vhost.conf) name no document root, so which folder it serves could not be checked. On the old server, set docRoot to $VH_ROOT/public_html, then make the backup again."}
	}
	for _, file := range []string{"vhost.conf", "apache.conf"} {
		if err := check(s.Domain, file); err != nil {
			return err
		}
	}
	for _, c := range children {
		if !c.inPublic(s) {
			continue
		}
		file := ""
		for name := range rd.served {
			if strings.EqualFold(name, c.name+".vhost.conf") {
				file = name
			}
		}
		if file == "" {
			return missing(c.name)
		}
		// Only a child that becomes another name of the website has its
		// folder taken from here.
		if !c.sameRoot(s) || c.suspended {
			continue
		}
		for name := range rd.served {
			if strings.EqualFold(name, c.name+".vhost.conf") || strings.EqualFold(name, c.name+".apache.conf") {
				if err := check(c.name, name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// protection refuses a backup whose website, or a folder in it, only some
// may see: nothing here would keep the others out. A child domain's own
// settings count when its folder is one the website serves.
func (rd *reader) protection(s *sitemodel.Site, children []childDomain) error {
	for _, file := range rd.protected {
		who := s.Domain
		if name, ok := strings.CutSuffix(file, ".vhost.conf"); ok {
			who = name
		} else if name, ok := strings.CutSuffix(file, ".apache.conf"); ok {
			who = name
		}
		if who != s.Domain {
			i := slices.IndexFunc(children, func(c childDomain) bool { return strings.EqualFold(c.name, who) })
			if i >= 0 && children[i].path != "" && !strings.HasPrefix(children[i].path+"/", s.Home+"/public_html/") {
				s.Skip("rule", "The child domain "+clip(who)+" has password protection or an access rule, which is not carried. Its files come along but are not served; protect it before you serve it here.", clip(file))
				continue
			}
		}
		return &Refusal{"CyberPanel's settings of " + clip(who) + " (" + clip(file) + ") have password protection, an access rule, a rule that answers an error such as 403, or an included file. Sifruno does not carry these, so the website could be open here. Remove it in CyberPanel, make the backup again, and protect the website here before its domain points here."}
	}
	return nil
}

// aliases are the website's other domain names, carried as a cPanel
// account's parked domains are.
func aliases(s *sitemodel.Site, meta *element, children []childDomain) error {
	list, err := meta.list("Aliases", "alias")
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range list {
		names = append(names, string(e.text))
	}
	for _, c := range children {
		switch {
		case !c.sameRoot(s):
		case c.suspended:
			s.Skip("domain", "The other name "+clip(c.name)+" is suspended on the old server, so it is not carried. Add it on the website's Domains and SSL page if it should answer again.", "meta.xml")
		default:
			names = append(names, c.name)
		}
	}
	seen := map[string]bool{}
	for _, name := range names {
		alias := strings.ToLower(strings.TrimSpace(name))
		switch {
		case alias == "www."+s.Domain:
			s.WWW = true
		case alias == s.Domain || seen[alias]:
		case cpsource.ValidDomain(alias) && len(s.Aliases) < sitemodel.MaxAliases:
			seen[alias] = true
			s.Aliases = append(s.Aliases, alias)
		default:
			s.Skip("domain", "The other name "+clip(alias)+" of the website was not carried. Add it on the website's Domains and SSL page.", "meta.xml")
		}
	}
	return nil
}

// notCarried names what the backup holds beyond the main website. Of mail it
// says only that it is there: meta.xml's list has the mailboxes' hashes.
func notCarried(s *sitemodel.Site, meta *element, children []childDomain, mailFolder bool) error {
	for _, c := range children {
		switch {
		case c.sameRoot(s):
			continue
		case strings.EqualFold(c.name, "mail."+s.Domain):
			s.Skip("domain", "CyberPanel made "+clip(c.name)+" for email. It is not set up here, and nothing needs to be done for this website.", "meta.xml")
			continue
		}
		where := "Its folder is outside the website's home, so its files are not in the backup."
		if rel, ok := strings.CutPrefix(c.path, s.Home+"/"); ok {
			where = "Its files come along where they lie, in " + clip(rel) + "."
		}
		s.Skip("domain", "The child domain "+clip(c.name)+" is not set up as a website. "+where+" Its web server settings and certificate are not carried. Add it as a website of its own.", "meta.xml")
	}
	emails, err := meta.list("emails", "emailAccount")
	if err != nil {
		return err
	}
	if len(emails) > 0 || mailFolder {
		s.Skip("mail", "Email accounts and their mail are not carried: this moves the website. Until they are moved too, point the domain's MX records where the mail is.", "")
	}
	records, err := meta.list("dnsrecords", "dnsrecord")
	if err != nil {
		return err
	}
	if len(records) > 0 {
		s.Skip("dns", "The backup's DNS records ("+strconv.Itoa(len(records))+") are not carried. Note the ones you need before the old server is turned off.", "meta.xml")
	}
	return nil
}
