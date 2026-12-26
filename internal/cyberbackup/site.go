package cyberbackup

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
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

// account picks the account name the website keeps here. A database here is
// named after its account, and a website's settings name its database, so
// the name the old databases start with comes first: they move unrenamed.
// The old Linux account is the next best.
func account(domain, externalApp string, databases []database) (string, error) {
	prefix := databasePrefix(domain)
	named := slices.ContainsFunc(databases, func(d database) bool { return strings.HasPrefix(d.name, prefix+"_") })
	switch {
	case named && cpsource.UserPattern.MatchString(prefix):
		return prefix, nil
	case cpsource.UserPattern.MatchString(externalApp):
		return externalApp, nil
	case cpsource.UserPattern.MatchString(prefix):
		return prefix, nil
	}
	return "", &Refusal{"Neither the website's account on the old server nor its domain gives a name this server can use (3 to 32 lowercase letters, digits or _, starting with a letter), so Sifruno does not move this backup."}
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
	wholeHome, domain, externalApp, selection := v[0], strings.ToLower(v[1]), v[2], v[3]
	switch {
	case !cpsource.ValidDomain(domain):
		return nil, &Refusal{"The backup's meta.xml names no domain this server can use (masterDomain). Upload the file as CyberPanel made it."}
	case wholeHome != "1":
		return nil, older()
	case !rd.public:
		return nil, &Refusal{"The backup holds no public_html folder of " + clip(domain) + ", so no website. Make the backup again on the old server."}
	}
	listed, err := databases(meta)
	if err != nil {
		return nil, err
	}
	name, err := account(domain, externalApp, listed)
	if err != nil {
		return nil, err
	}
	links, err := rd.model.Links(rd.ctx)
	if err != nil {
		return nil, err
	}
	s := &sitemodel.Site{Source: sitemodel.SourceCyberPanel, Account: name, Domain: domain, WWW: !strings.HasPrefix(domain, "www."),
		Home: "/home/" + domain, DocRoot: "public_html", Aliases: []string{}, Databases: []sitemodel.Database{}, Users: []sitemodel.User{},
		Cron: []cpsource.CronLine{}, PHP: sitemodel.PHP{Settings: []sitemodel.Setting{}},
		Rules: sitemodel.Rules{Redirects: []sitemodel.Redirect{}, Folders: []string{}, Rewrites: []string{}}, NotCarried: []sitemodel.Item{}}
	a := &cpmove.Archive{Users: []cpsource.DatabaseUser{}, HomeBytes: rd.homeBytes, Links: links}

	// Databases first: their notes are the ones to see.
	if err := rd.databases(a, s, listed); err != nil {
		return nil, err
	}
	s.Skip("files", "CyberPanel leaves every file and folder named logs, backup, incbackup, incrementalbackups, lscache or .wp-cli out of its backups, at any depth. If the website keeps files under such a name (a plugin's folder, say), copy them from the old server.", "")
	if rd.htaccess != nil {
		s.HtaccessSettings("public_html/.htaccess", rd.htaccess)
	}
	s.DiskUsedMiB = (rd.homeBytes + 1<<20 - 1) >> 20

	rd.certificates(a, s)

	rd.php(s, selection)
	if err := aliases(s, meta); err != nil {
		return nil, err
	}
	if err := notCarried(s, meta, rd.mail); err != nil {
		return nil, err
	}
	s.Skip("cron", "A CyberPanel backup holds no scheduled jobs, so none are carried. If the old website had jobs, add them on the website's Jobs tab.", "")
	if rd.vhost {
		s.Skip("rule", "The web server settings CyberPanel keeps outside .htaccess (vhost.conf and apache.conf: rewrite rules, redirects, PHP limits) are not read. Set the ones the website needs again here.", "")
	}
	rd.leftOut(s)
	if rd.hardLink {
		s.Skip("files", "A second name (hard link) for another file was not copied; the file itself was.", "")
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
func (rd *reader) certificates(a *cpmove.Archive, s *sitemodel.Site) {
	full, key, leaf := s.Domain+".fullchain.pem", s.Domain+".privkey.pem", s.Domain+".cert.pem"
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
	for _, d := range listed {
		inMeta[d.name] = true
		empty, dumped := rd.dumps[d.name]
		if !owned(s.Account, d.name) {
			why := "is not named after the account (" + s.Account + "_ and a suffix)"
			if !cpsource.DatabasePattern.MatchString(d.name) {
				why = "has a name this server cannot use (letters, digits and _, at most 64)"
			}
			s.Skip("database", "The database "+clip(d.name)+" "+why+", so neither it nor its users were carried. CyberPanel's one-click installers make such names: if the website uses it (see wp-config.php for WordPress), import its dump, the file of its name ending in .sql, into a new database here and put the new name and password in the website's settings.", "meta.xml")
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
			if nativeHash.MatchString(u.hash) {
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
			s.Skip("database", "The backup names no user for the database "+d.name+" on the old server itself. Its data moves; make a user for it on the website's Databases tab.", "meta.xml")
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
		s.PHP.Source = selection
		s.PHP.Version, s.PHP.Exact = cpsource.OnList(m[1] + "." + m[2])
		return
	}
	s.PHP.Version = cpsource.DefaultPHP
	s.Skip("php", "The backup does not name a PHP version Sifruno reads, so the copy runs PHP "+s.PHP.Version+". Check its pages, and change the version on the website's page if it needs another.", "meta.xml")
}

// aliases are the website's other domain names, carried as a cPanel
// account's parked domains are.
func aliases(s *sitemodel.Site, meta *element) error {
	list, err := meta.list("Aliases", "alias")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range list {
		alias := strings.ToLower(strings.TrimSpace(string(e.text)))
		switch {
		case alias == "www."+s.Domain:
			s.WWW = true
		case alias == s.Domain || seen[alias]:
		case cpsource.ValidDomain(alias) && len(s.Aliases) < sitemodel.MaxAliases:
			seen[alias] = true
			s.Aliases = append(s.Aliases, alias)
		default:
			s.Skip("domain", "The other name "+clip(alias)+" of the website was not carried. Add it on the website's Domains tab.", "meta.xml")
		}
	}
	return nil
}

// notCarried names what the backup holds beyond the main website. Of mail it
// says only that it is there: meta.xml's list has the mailboxes' hashes.
func notCarried(s *sitemodel.Site, meta *element, mailFolder bool) error {
	children, err := meta.list("ChildDomains", "domain")
	if err != nil {
		return err
	}
	for _, c := range children {
		v, err := c.values("domain", "path")
		if err != nil {
			return err
		}
		where := "Its folder is outside the website's home, so its files are not in the backup."
		if rel, ok := strings.CutPrefix(v[1], s.Home+"/"); ok {
			where = "Its files come along where they lie, in " + clip(rel) + "."
		}
		s.Skip("domain", "The child domain "+clip(v[0])+" is not set up as a website. "+where+" Its web server settings and certificate are not carried. Add it as a website of its own.", "meta.xml")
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
