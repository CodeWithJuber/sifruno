package dabackup

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
)

// keyValues reads the KEY=value lines of a DirectAdmin configuration file.
func keyValues(data []byte) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && k != "" {
			out[k] = v
		}
	}
	return out
}

func owned(account, name string) bool {
	return cpsource.DatabasePattern.MatchString(name) && strings.HasPrefix(name, account+"_") && len(name) > len(account)+1
}

// archive turns what was read into the model.
func (rd *reader) archive() (*cpmove.Archive, error) {
	conf := keyValues(rd.meta["user.conf"])
	user, domain := conf["username"], strings.ToLower(conf["domain"])
	switch {
	case user == "":
		return nil, ErrNotDirectAdmin
	case !cpsource.UserPattern.MatchString(user):
		return nil, &Refusal{"The account name " + clip(user) + " cannot be used here: it must be 3 to 32 lowercase letters, digits or _, starting with a letter. Rename the account on the old server and make a new backup."}
	case !cpsource.ValidDomain(domain):
		return nil, &Refusal{"The backup names no default domain (backup/user.conf, domain=). Make the backup of an account that has a domain."}
	case rd.main != "" && rd.main != domain:
		return nil, cpmove.ErrArchive
	case rd.unreadable > 0:
		return nil, &Refusal{"The backup keeps " + strconv.Itoa(rd.unreadable) + " file(s) apart, in non_readable_files, which Sifruno cannot put back. On the old server, make every file under domains readable by the account (files 644, folders 755), then make a new backup."}
	case !rd.public:
		return nil, &Refusal{"The backup holds no domains/" + clip(domain) + "/public_html folder, so no website. Make the backup again with the domain's files (Domains Directory) included."}
	}
	rd.main = domain
	if err := rd.linkOldPath(); err != nil {
		return nil, err
	}
	links, err := rd.model.Links(rd.ctx)
	if err != nil {
		return nil, err
	}
	php, exact := cpsource.PHPVersion("")
	s := &sitemodel.Site{Source: sitemodel.SourceDirectAdmin, Account: user, Domain: domain, WWW: !strings.HasPrefix(domain, "www."),
		Home: "/home/" + user, DocRoot: "public_html", Aliases: []string{}, Databases: []sitemodel.Database{}, Users: []sitemodel.User{},
		Cron: []cpsource.CronLine{}, PHP: sitemodel.PHP{Version: php, Exact: exact, Settings: []sitemodel.Setting{}},
		Rules: sitemodel.Rules{Redirects: []sitemodel.Redirect{}, Folders: []string{}, Rewrites: []string{}}, NotCarried: []sitemodel.Item{}}
	a := &cpmove.Archive{Users: []cpsource.DatabaseUser{}, HomeBytes: rd.homeBytes, Links: links}

	// Databases first: their notes are the ones to see.
	if err := rd.databases(a, s); err != nil {
		return nil, err
	}
	rd.cron(s)
	rd.domainNotes(s)
	if rd.htaccess != nil {
		s.HtaccessSettings("public_html/.htaccess", rd.htaccess)
	}
	// user.conf's quota is in MiB, or "unlimited".
	if q, err := strconv.ParseInt(conf["quota"], 10, 64); err == nil && q > 0 && q < 1<<40 {
		s.DiskLimitMiB = q
	}
	s.DiskUsedMiB = (rd.homeBytes + 1<<20 - 1) >> 20

	prefix := domain + "/domain."
	certificate := slices.Concat(rd.meta[prefix+"cert"], []byte("\n"), rd.meta[prefix+"cacert"], []byte("\n"), rd.meta[prefix+"key"])
	if len(rd.meta[prefix+"cert"]) > 0 {
		a.Certificate(s, certificate, "backup/"+prefix+"cert")
	}

	if rd.mail {
		s.Skip("mail", "Email accounts, their mail, forwarders and autoresponders are not carried: this moves the website. Until they are moved too, point the domain's MX records where the mail is.", "")
	}
	if rd.ftp {
		s.Skip("ftp", "FTP accounts are not carried: this server gives the website SFTP with keys.", "backup/"+domain+"/ftp.passwd")
	}
	if rd.zone {
		s.Skip("domain", "The DNS zone is not carried: Sifruno does not read DirectAdmin's zone files. Note the records you need before the old server is turned off.", "backup/"+domain+"/"+domain+".db")
	}
	if !rd.homeTar {
		s.Skip("files", "The backup holds no archive of the home (backup/home.tar.zst or .gz), so files of the account outside the domains' folders are not carried.", "")
	}
	if rd.homePublic {
		s.Skip("files", "The old home has files in a public_html folder outside the domains' folders. They are not carried: the website is domains/"+domain+"/public_html.", "backup/home.tar.gz")
	}
	if rd.private > 0 {
		s.Skip("files", "private_html holds "+strconv.Itoa(rd.private)+" file(s) of its own, which DirectAdmin can serve over https. This server serves public_html for http and https. The files come along to domains/"+domain+"/private_html.", "")
	}
	if len(rd.beside) > 0 {
		names := slices.Sorted(maps.Keys(rd.beside))
		for i, n := range names {
			names[i] = clip(n)
		}
		s.Skip("php", "The old website's folder domains/"+domain+" also holds "+strings.Join(names, ", ")+". The website is now in public_html, one folder below the home instead of three, so check PHP code that opens files above the website (such as __DIR__.'/../'): it has to name domains/"+domain+" now.", "domains/"+domain)
	}
	if rd.privateElsewhere {
		s.Skip("files", "private_html is a link to another folder than public_html; the link is not carried, and https is served from public_html.", "")
	}
	if rd.hardLinkCount > 0 {
		s.Skip("files", "Second names (hard links) of other files were not copied ("+strconv.Itoa(rd.hardLinkCount)+"): "+strings.Join(rd.hardLinks, ", ")+". Copy those the website needs from the old server.", "")
	}
	if rd.odd {
		s.Skip("files", "A device, pipe or other special file was not copied.", "")
	}
	s.Skip("rule", "Redirects set in DirectAdmin itself are not read; only those in .htaccess files move.", "")
	if err := s.Check(); err != nil {
		return nil, err
	}
	a.Site = *s
	return a, nil
}

// domainNotes names the account's other domains, and the main domain's
// subdomains, pointers and PHP choice.
func (rd *reader) domainNotes(s *sitemodel.Site) {
	others := []string{}
	for d := range rd.domains {
		if d != s.Domain {
			others = append(others, d)
		}
	}
	slices.Sort(others)
	slices.Sort(rd.badDomains)
	for _, d := range rd.badDomains {
		s.Skip("domain", "The folder domains/"+clip(d)+" is not carried: its name is not a domain name in lowercase letters. If it holds a website, move those files yourself.", "domains/"+clip(d))
	}
	for _, d := range others {
		s.Skip("domain", "The domain "+d+" is not set up as a website: a move brings the account's default domain, "+s.Domain+". Its files come along to domains/"+d+". Add it as a website of its own.", "")
	}
	for line := range strings.SplitSeq(string(rd.meta[s.Domain+"/subdomain.list"]), "\n") {
		if sub := strings.TrimSpace(line); sub != "" {
			s.Skip("domain", "The subdomain "+clip(sub)+" of "+s.Domain+" is not set up here. Its files come along where they lie in public_html; add it on the website's Domains and SSL page.", "backup/"+s.Domain+"/subdomain.list")
		}
	}
	if rd.pointers {
		s.Skip("domain", "The domain pointers (other names for this website) are not carried. Add them on the website's Domains and SSL page.", "backup/"+s.Domain+"/domain.pointers")
	}
	s.Skip("php", "A DirectAdmin backup does not say which PHP version the website ran, so the copy runs PHP "+s.PHP.Version+". Check its pages, and change the version on the website's page if it needs another.", "")
}

// crontabNumber is the "N=" DirectAdmin puts before each job.
var crontabNumber = regexp.MustCompile(`^[0-9]{1,6}=`)

func (rd *reader) cron(s *sitemodel.Site) {
	const where = "backup/crontab.conf"
	data, ok := rd.meta["crontab.conf"]
	if !ok {
		s.Skip("cron", "The backup holds no list of scheduled jobs, so none are carried. If the old account had jobs, add them on the website's Cron jobs page.", "")
		return
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		lines[i] = crontabNumber.ReplaceAllString(strings.TrimSpace(line), "")
	}
	jobs, skipped, err := cpsource.ParseCrontab([]byte(strings.Join(lines, "\n")))
	if err != nil {
		s.Skip("cron", "The account's scheduled jobs could not be read, so none were carried.", where)
		return
	}
	s.Cron = append(s.Cron, jobs...)
	for _, why := range skipped {
		s.Skip("cron", "A scheduled-job line was not copied: "+why+".", where)
	}
}

var nativeHash = regexp.MustCompile(`^\*[0-9A-F]{40}$`)

// databases takes the account's own dumps and, from each database's .conf,
// its users.
func (rd *reader) databases(a *cpmove.Archive, s *sitemodel.Site) error {
	// A .conf that describes a database (it has a user's line with a
	// password) whose dump is not there would lose the data without a word.
	for name, data := range rd.meta {
		db, ok := strings.CutSuffix(name, ".conf")
		if ok && owned(s.Account, db) && !rd.dumps[db] && len(data) > 0 {
			return &Refusal{"The backup names the database " + db + " but holds no dump of it (backup/" + db + ".sql). Make the backup again with the databases' data included."}
		}
	}
	dbs := []string{}
	for db := range rd.dumps {
		dbs = append(dbs, db)
	}
	slices.Sort(dbs)
	slices.Sort(rd.badDumps)
	for _, name := range rd.badDumps {
		s.Skip("database", "backup/"+clip(name)+" is a database dump whose name this server cannot use (letters, digits and _, at most 64), so that database was not carried. If the website uses it, make a database here and import the dump into it.", "backup/"+clip(name))
	}
	users := map[string]*cpsource.DatabaseUser{}
	order := []string{}
	for _, db := range dbs {
		where := "backup/" + db + ".conf"
		if !owned(s.Account, db) {
			s.Skip("database", "The database "+db+" is not named after the account ("+s.Account+"_ and a suffix), so it was not carried.", "backup/"+db+".sql")
			continue
		}
		if len(s.Databases) == sitemodel.MaxDatabases {
			s.Skip("database", "The website has more databases than one move carries; "+db+" was not carried.", "backup/"+db+".sql")
			continue
		}
		s.Databases = append(s.Databases, sitemodel.Database{Name: db, Dump: "mysql/" + db + ".sql"})
		// named says a user's line was there, carried or with its own note.
		named := false
		for line := range strings.SplitSeq(string(rd.meta[db+".conf"]), "\n") {
			name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok || name == "db_collation" {
				continue
			}
			// A part ParseQuery cannot read (one with a ";") is left out, and
			// the other pairs still say the password.
			pairs, err := url.ParseQuery(value)
			if !pairs.Has("passwd") {
				if err != nil && (owned(s.Account, name) || name == s.Account) {
					named = true
					s.Skip("database", "The line of the database user "+clip(name)+" could not be read, so the user was not carried. Make one on the website's Databases page.", where)
				}
				continue
			}
			if !owned(s.Account, name) {
				named = true
				why := "is not named after the account"
				if name == s.Account {
					why = "has the account's own name, with no suffix (" + s.Account + "_ and more), which this server does not make"
				}
				s.Skip("database", "The database user "+clip(name)+" "+why+", so it was not carried. Make a user on the website's Databases page and give the website its name and password.", where)
				continue
			}
			u := users[name]
			if u == nil {
				if len(order) == sitemodel.MaxUsers {
					s.Skip("database", "The website has more database users than one move carries.", where)
					continue
				}
				u = &cpsource.DatabaseUser{Name: name, Grants: []cpsource.Grant{}}
				users[name] = u
				order = append(order, name)
			}
			named = true
			if hash := pairs.Get("passwd"); nativeHash.MatchString(hash) {
				u.Hash = hash
			}
			if !slices.ContainsFunc(u.Grants, func(g cpsource.Grant) bool { return g.Database == db }) {
				u.Grants = append(u.Grants, cpsource.Grant{Database: db, Privileges: []string{"ALL PRIVILEGES"}})
			}
		}
		if !named {
			s.Skip("database", "The backup names no user with a password for the database "+db+". Its data moves; make a user for it on the website's Databases page.", where)
		}
	}
	for _, name := range order {
		u := *users[name]
		if u.Hash == "" {
			u.Problem = "The backup keeps no mysql_native_password hash for " + u.Name + " (it uses another sign-in method), so its password cannot move as it is."
		}
		a.Users = append(a.Users, u)
		s.Users = append(s.Users, sitemodel.User{Name: u.Name, HasHash: u.Hash != "", Grants: u.Grants})
	}
	if len(order) > 0 {
		s.Skip("database", "Each database user gets all privileges on its database, from this server only. If the old server limited one, or let it sign in from elsewhere, that is not carried.", "")
	}
	return nil
}
