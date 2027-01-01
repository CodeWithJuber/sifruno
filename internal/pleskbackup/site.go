package pleskbackup

import (
	"bytes"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
	"sifruno/internal/sitesource"
)

// where names the settings file in the plan.
const where = "backup_info.xml"

func owned(account, name string) bool {
	return cpsource.DatabasePattern.MatchString(name) && strings.HasPrefix(name, account+"_") && len(name) > len(account)+1
}

// archive puts the model together once every entry is read.
func (rd *reader) archive() (*cpmove.Archive, error) {
	w := rd.site
	if !rd.public {
		return nil, &Refusal{"The backup holds no httpdocs folder of " + clip(w.domain) + ", so no website. Make the backup again on the old server with the website's files included."}
	}
	if w.judged.statistics && rd.statistics {
		return nil, closedSite(w.domain, "a password-protected folder (/plesk-stat)")
	}
	if err := rd.linkOldName(); err != nil {
		return nil, err
	}
	links, err := rd.model.Links(rd.ctx)
	if err != nil {
		return nil, err
	}
	s := &sitemodel.Site{Source: sitemodel.SourcePlesk, Account: w.account, Domain: w.domain, WWW: w.dom.attr("www") != "false" && !strings.HasPrefix(w.domain, "www."),
		Home: w.home, DocRoot: "public_html", Aliases: []string{}, Databases: []sitemodel.Database{}, Users: []sitemodel.User{},
		Cron: []cpsource.CronLine{}, PHP: sitemodel.PHP{Settings: []sitemodel.Setting{}},
		Rules: sitemodel.Rules{Redirects: []sitemodel.Redirect{}, Folders: []string{}, Rewrites: []string{}}, NotCarried: []sitemodel.Item{}}
	a := &cpmove.Archive{Users: []cpsource.DatabaseUser{}, HomeBytes: rd.homeBytes, Links: links}
	if err := rd.closedFiles(s); err != nil {
		return nil, err
	}
	if w.taken != "" {
		s.Skip("info", "An account named "+w.taken+" is on this server already, so this website's account is "+w.account+".", "")
	}
	// Databases first: their notes are the ones to see.
	if err := rd.databases(a, s); err != nil {
		return nil, err
	}
	s.Skip("files", "The website's folder was "+clip(s.Home)+"/httpdocs on the old server and is /home/"+s.Account+"/public_html here, which httpdocs beside it leads to. The move changes no file that names the old path: search PHP files, .user.ini and .htaccess for "+clip(s.Home)+" and change it to /home/"+s.Account+". Password files that .htaccess names with AuthUserFile are found at the new place.", "")
	rd.php(s)
	if rd.htaccess != nil {
		s.HtaccessSettings("public_html/.htaccess", rd.htaccess)
	}
	if rd.bigHtaccess {
		s.Skip("php", "The website's .htaccess is larger than "+strconv.Itoa(htaccess.MaxFileBytes>>20)+" MiB, so its PHP settings were not read. Set the ones the website needs again here.", "public_html/.htaccess")
	}
	s.DiskUsedMiB = (rd.homeBytes + 1<<20 - 1) >> 20
	if err := rd.certificate(a, s); err != nil {
		return nil, err
	}
	aliases(s, w.dom)
	if err := rd.jobs(s); err != nil {
		return nil, err
	}
	rd.others(s)
	rd.notCarried(s)
	if err := s.Check(); err != nil {
		return nil, err
	}
	a.Site = *s
	return a, nil
}

// siteFolder is the folder of the backup that a site's own parts are in:
// its name, cut to 47 characters ([structure]).
func siteFolder(name string) string { return name[:min(len(name), 47)] }

// closedFiles refuses a backup in which a person's own web server settings
// file limits who may see the website, or serves another folder.
func (rd *reader) closedFiles(s *sitemodel.Site) error {
	for _, folder := range slices.Sorted(maps.Keys(rd.closed)) {
		what := "a settings file of its own (" + rd.closed[folder] + ") that limits who may see it, serves another folder, or includes another file"
		if folder == "" {
			return closedSite(s.Domain, what)
		}
		name, known := strings.TrimPrefix(folder, "sites/"), false
		// Two long names may be cut to one folder: it counts for both.
		for i := range rd.site.sites {
			o := &rd.site.sites[i]
			if siteFolder(o.name) != siteFolder(name) {
				continue
			}
			if known = true; o.inPublic() {
				return closedSite(o.name, what)
			}
			if o.closed == "" {
				o.closed = what
			}
		}
		if !known {
			return closedSite(name, what)
		}
	}
	return nil
}

// databases takes the database the website's wp-config.php names, under a
// name of the account's, and those that have the account's name already. The
// passwords of the others are written so that only the old server reads them
// (doc.go), so their users are not carried.
func (rd *reader) databases(a *cpmove.Archive, s *sitemodel.Site) error {
	listed := rd.site.databases
	carry, why, err := rd.wordPress(s.Account)
	if err != nil {
		return err
	}
	if why != "" {
		s.Skip("database", why+" See what is said of each database below.", "public_html/wp-config.php")
	}
	// It comes first, so no limit below leaves it out.
	if carry != nil {
		s.Databases = append(s.Databases, sitemodel.Database{Name: carry.name, SourceName: carry.source, Dump: "mysql/" + carry.source + ".sql"})
		u := cpsource.DatabaseUser{Name: carry.user, Hash: carry.hash, Grants: []cpsource.Grant{{Database: carry.name, Privileges: []string{"ALL PRIVILEGES"}}}}
		a.Users = append(a.Users, u)
		here := sitemodel.User{Name: u.Name, HasHash: true, Grants: u.Grants}
		if carry.user != carry.sourceUser {
			here.SourceName = carry.sourceUser
		}
		s.Users = append(s.Users, here)
		database := " becomes " + carry.name
		if carry.name == carry.source {
			database = " keeps its name"
		}
		user := " becomes " + carry.user
		if carry.user == carry.sourceUser {
			user = " keeps its name"
		}
		s.Skip("info", "The database "+carry.source+database+" and its user "+carry.sourceUser+user+", with the password wp-config.php gives: names here start with the account's name. wp-config.php is changed to any new name.", "public_html/wp-config.php")
		s.Skip("database", "The database user gets all privileges on its database, from this server only. If the old server limited it, that is not carried.", "")
	}
	for _, d := range listed {
		if carry != nil && d.name == carry.source && d.kind == "mysql" {
			continue
		}
		empty, dumped := rd.dumps[d.name]
		dumped = dumped && !empty && d.kind == "mysql"
		if !owned(s.Account, d.name) || d.kind != "mysql" {
			reason := "is not named after the account (" + s.Account + "_ and a suffix)"
			switch {
			case d.kind != "mysql":
				reason = "is not a MySQL or MariaDB database"
			case !cpsource.DatabasePattern.MatchString(d.name):
				reason = "has a name this server cannot use (letters, digits and _, at most 64)"
			}
			advice := "The backup holds no dump of it either. If the website uses it, make the backup again."
			if dumped || d.dump != "" {
				advice = "If the website uses it, export it on the old server, import it into a new database here, and put the new name and password in the website's settings."
			}
			s.Skip("database", "The database "+clip(d.name)+" "+reason+", so neither it nor its users were carried. "+advice, where)
			continue
		}
		if !dumped {
			return &Refusal{"The backup names the database " + d.name + " but holds no dump of it. In Plesk, make a full backup with the databases included, and upload that file."}
		}
		if len(s.Databases) == sitemodel.MaxDatabases {
			s.Skip("database", "The website has more databases than one move carries; "+d.name+" was not carried.", where)
			continue
		}
		s.Databases = append(s.Databases, sitemodel.Database{Name: d.name, Dump: "mysql/" + d.name + ".sql"})
		s.Skip("database", "The data of "+d.name+" moves, but not its users: Plesk writes their passwords so that only the old server can read them. Make a user for it on the website's Databases page, and put its name and password in the website's settings.", where)
	}
	lost := 0
	for name, p := range rd.files.parts {
		inside, ok := strings.CutPrefix(name, rd.files.base+"databases/")
		if ok && strings.Contains(inside, "/") && p.kind != "xml" && !slices.ContainsFunc(listed, func(d database) bool { return d.dump == name }) {
			lost++
		}
	}
	if lost > 0 {
		s.Skip("database", "The backup holds "+strconv.Itoa(lost)+" dump(s) that its settings file does not tie to a database, so they were not carried. Compare the old server's list of databases with what is here.", "databases/")
	}
	return nil
}

// maxWPConfig is the largest wp-config.php read, as sitesource reads it.
const maxWPConfig = 256 << 10

// renamed is the database the website's wp-config.php names, with its name
// here: names here start with the account's, and Plesk's are free. hash is
// that of the password the website signs in with.
type renamed struct{ source, name, sourceUser, user, hash string }

// wordPress decides whether wp-config.php names a database that moves with
// its user. why is set, for the plan to say, when the website has a
// wp-config.php and it does not. No database is ever taken on the word of
// wp-config.php alone: it must be one of the subscription's.
func (rd *reader) wordPress(account string) (r *renamed, why string, err error) {
	if rd.wpConfig == nil {
		return nil, "", nil
	}
	defer clear(rd.wpConfig)
	c, err := sitesource.ParseWPConfig(rd.wpConfig)
	if err != nil {
		return nil, "The website's wp-config.php does not name its database in plain text, so no database is taken for it.", nil
	}
	i := slices.IndexFunc(rd.site.databases, func(d database) bool { return d.name == c.Name && d.kind == "mysql" })
	switch {
	case !c.LocalDatabase():
		return nil, "The website's wp-config.php uses a database on another server, so that one does not move. Check that this server may reach it.", nil
	case i < 0:
		return nil, "The database the website's wp-config.php names is not in this backup, so WordPress will not find it here.", nil
	case !cpsource.DatabasePattern.MatchString(c.Name) || !cpsource.DatabasePattern.MatchString(c.User):
		return nil, "The database or user the website's wp-config.php names has characters this server does not take, so WordPress will not find its database here.", nil
	}
	if empty, dumped := rd.dumps[c.Name]; !dumped || empty {
		return nil, "", &Refusal{"The backup holds no dump of the database " + c.Name + ", which the website's wp-config.php uses. In Plesk, make a full backup with the databases included, and upload that file."}
	}
	// The panel asks whether the new name is free as a user's name too, and
	// a user's has at most 47 characters.
	name, ok := sitesource.HereName(account, c.Name, 47)
	user, userOK := sitesource.HereName(account, c.User, 47)
	if !ok || !userOK {
		return nil, "The database or user the website's wp-config.php names is too long to take the account's prefix here, so WordPress will not find its database.", nil
	}
	// The new name must not be another database's of this backup.
	if name != c.Name && slices.ContainsFunc(rd.site.databases, func(d database) bool { return d.name == name }) {
		return nil, "The new name of the database the website's wp-config.php names is in the backup already, so that database is not renamed.", nil
	}
	return &renamed{c.Name, name, c.User, user, c.NativeHash()}, "", nil
}

func (rd *reader) php(s *sitemodel.Site) {
	host := rd.site.host
	handler, off := "", false
	for _, e := range host.all("limits-and-permissions/scripting") {
		handler, off = e.attr("php_handler_id"), e.attr("php") == "false"
	}
	if m := handlerVersion.FindStringSubmatch(handler); m != nil {
		// One spelling, which cpsource.PHPVersion reads again for the move.
		s.PHP.Source = "PHP " + m[1] + "." + m[2]
		s.PHP.Version, s.PHP.Exact = cpsource.PHPVersion(s.PHP.Source)
	} else {
		s.PHP.Version = cpsource.DefaultPHP
		s.Skip("php", "The backup does not say which PHP version the website ran (Plesk names one only for the PHP versions it installs itself), so the copy runs PHP "+s.PHP.Version+". Check its pages, and change the version on the website's page if it needs another.", where)
	}
	if off {
		s.Skip("php", "PHP was turned off for the website in Plesk. Here it is on: a PHP file in the website runs when someone opens it.", where)
	}
	unread := 0
	for _, e := range host.all("php-settings/setting") {
		name, value, ok := e.setting()
		switch {
		case !ok:
			unread++
		case len(value) > 0:
			s.AddSetting(string(name), string(value), where)
		}
	}
	if unread > 0 {
		s.Skip("php", "PHP settings that could not be read were not carried ("+strconv.Itoa(unread)+"). Compare the website's PHP settings in Plesk with those here.", where)
	}
}

// certificate takes the certificate the website uses, with its key.
func (rd *reader) certificate(a *cpmove.Archive, s *sitemodel.Site) error {
	all := rd.site.dom.all("certificates/certificate")
	used := rd.site.host.attr("certificate")
	var mine *element
	for _, c := range all {
		if used == "" || c.attr("name") != used {
			continue
		}
		if mine != nil {
			return &Refusal{"The website uses the certificate " + clip(used) + ", and the subscription has two of that name, so nothing says which is the website's. In Plesk, delete or rename the one the website does not use, then make the backup again."}
		}
		mine = c
	}
	others := len(all)
	if mine != nil {
		others--
		var pem []byte
		for _, name := range []string{"certificate-data", "ca-certificate", "private-key"} {
			part, err := mine.one(name)
			if err != nil {
				return err
			}
			if text, ok := part.value(); ok {
				pem = slices.Concat(pem, text, []byte("\n"))
			}
		}
		if pem = bytes.TrimSpace(pem); len(pem) > 0 {
			a.Certificate(s, pem, where)
		} else {
			s.Skip("certificate", "The certificate the website used could not be read, so it was not carried. The website gets a new one once its domain points here.", where)
		}
	}
	if others > 0 {
		s.Skip("certificate", "The subscription's other certificates are not carried ("+strconv.Itoa(others)+"). A website here gets one once its domain points here.", where)
	}
	return nil
}

// aliases are the website's other names that Plesk serves it under.
func aliases(s *sitemodel.Site, dom *element) {
	seen := map[string]bool{}
	for _, e := range dom.all("preferences/domain-alias") {
		alias, ok := asciiDomain(e.attr("name"))
		off := len(e.all("status")) == 0 || len(e.all("status/disabled-by")) > 0
		switch {
		case alias == s.Domain || seen[alias]:
		case ok && alias == "www."+s.Domain:
			s.WWW = true
		case ok && e.attr("web") == "true" && !off && len(s.Aliases) < sitemodel.MaxAliases:
			seen[alias] = true
			s.Aliases = append(s.Aliases, alias)
			if e.attr("seo-redirect") == "true" {
				s.Skip("domain", "Plesk sent visitors of the other name "+alias+" on to "+s.Domain+". Here it shows the website under its own name. Add a redirect if search engines should see one name only.", where)
			}
		default:
			s.Skip("domain", "The other name "+clip(e.attr("name"))+" was off or did not show the website, or cannot be used here, so it was not carried. Add it on the website's Domains and SSL page if it should.", where)
		}
	}
}

// field is one field of a schedule, as cron takes it.
var field = regexp.MustCompile(`^[0-9A-Za-z*,/-]{1,64}$`)

// jobs takes the system user's scheduled commands. A command may hold a
// secret, so no note quotes one.
func (rd *reader) jobs(s *sitemodel.Site) error {
	user, err := rd.site.host.one("preferences/sysuser")
	if err != nil {
		return err
	}
	add := func(line string) {
		found, skipped, err := cpsource.ParseCrontab([]byte(line))
		if err != nil {
			s.Skip("cron", "A scheduled task could not be read, so it was not carried.", where)
			return
		}
		for _, j := range found {
			if len(s.Cron) == sitemodel.MaxCron {
				s.Skip("cron", "The website has more scheduled tasks than one move carries.", where)
				return
			}
			j.Command = movedPaths(j.Command, s.Home, "/home/"+s.Account)
			s.Cron = append(s.Cron, j)
		}
		for _, why := range skipped {
			s.Skip("cron", "A scheduled task was not carried: "+why+".", where)
		}
	}
	tasks := user.all("scheduled-tasks/scheduled-task")
	other, off := 0, 0
	for _, t := range tasks {
		line := strings.TrimSpace(t.attr("command") + " " + t.attr("arguments"))
		schedule := []string{t.attr("minute"), t.attr("hour"), t.attr("day-of-month"), t.attr("month"), t.attr("day-of-week")}
		login := t.attr("sys-user-login")
		switch {
		case t.attr("is-active") == "false":
			off++
		case t.attr("type") != "exec" || t.attr("is-active") != "true" || login != "" && login != user.attr("name") || line == "" || strings.ContainsAny(line, "\r\n") ||
			slices.ContainsFunc(schedule, func(f string) bool { return !field.MatchString(f) }):
			other++
		default:
			add(strings.Join(schedule, " ") + " " + line)
		}
	}
	if off > 0 {
		s.Skip("cron", "Scheduled tasks that were turned off in Plesk are not carried ("+strconv.Itoa(off)+").", where)
	}
	if other > 0 {
		s.Skip("cron", "Scheduled tasks that fetch an address, run a PHP script, or are written in a way Sifruno does not read are not carried ("+strconv.Itoa(other)+"). Look them up in Plesk under Scheduled Tasks and add them on the website's Cron jobs page.", where)
	}
	if len(tasks) == 0 {
		// An older Plesk wrote the user's crontab whole.
		cron, err := user.one("cron")
		if err != nil {
			return err
		}
		if text, ok := cron.value(); !ok {
			s.Skip("cron", "The scheduled tasks could not be read, so none were carried.", where)
		} else if len(text) > 0 {
			add(string(text))
		}
	}
	if len(s.Cron) > 0 {
		s.Skip("cron", "Plesk could run a scheduled task inside a closed folder, where the website's folder is / itself. Check on the website's Cron jobs page that each command names its files by a path that is here.", "")
	}
	return nil
}

// movedPaths writes the new home where a command names the old one or a
// file in it.
func movedPaths(command, from, to string) string {
	part := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
	}
	var out strings.Builder
	for {
		i := strings.Index(command, from)
		if i < 0 {
			out.WriteString(command)
			return out.String()
		}
		end := i + len(from)
		before := i > 0 && (part(command[i-1]) || command[i-1] == '/')
		after := end < len(command) && part(command[end])
		out.WriteString(command[:i])
		if before || after {
			out.WriteString(from)
		} else {
			out.WriteString(to)
		}
		command = command[end:]
	}
}

// maxSites is how many of the subscription's other websites get a note of
// their own; one says how many more there are.
const maxSites = 40

// others names the subscription's other websites, those that kept someone
// out first.
func (rd *reader) others(s *sitemodel.Site) {
	sites := slices.Clone(rd.site.sites)
	slices.SortStableFunc(sites, func(a, b otherSite) int {
		switch {
		case (a.closed != "") == (b.closed != ""):
			return 0
		case a.closed != "":
			return -1
		}
		return 1
	})
	for i, o := range sites {
		if i == maxSites {
			more := strconv.Itoa(len(sites)-i) + " more websites of the same subscription are not set up here, " + o.name + " among them. Compare the old server's list with what is here."
			if o.closed != "" {
				more += " Some of them limited who may see them in Plesk: look before you serve one here."
			}
			s.Skip("domain", more, where)
			return
		}
		files, advice := "Its files come along where they lie, in "+clip(o.root)+".", " Add it as a website of its own."
		switch {
		case o.root == "httpdocs":
			files, advice = "It showed the same folder as "+s.Domain+": add it on the website's Domains and SSL page if it should here too.", ""
		case rd.apart[siteFolder(o.name)]:
			files = "Its files are in a part of the backup of their own (sites/" + clip(siteFolder(o.name)) + "), which was not carried."
		case o.root == "":
			files = "The backup does not say which folder its files are in."
		}
		text := "The website " + o.name + " of the same subscription is not set up here. " + files + advice
		if o.closed != "" {
			text += " In Plesk it has " + o.closed + ": protect it before you serve it here."
		}
		s.Skip("domain", text, where)
	}
}

// few joins the first names, and says how many more there are.
func few(names []string) string {
	const most = 8
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:most], ", ") + " and " + strconv.Itoa(len(names)-most) + " more"
}

// notCarried names what the backup holds, or the old server did, beyond the
// website itself and the lists above. These notes are few and each says
// something of its own, so when there are too many in all, the lists give
// way to them.
func (rd *reader) notCarried(s *sitemodel.Site) {
	lists := s.NotCarried
	s.NotCarried = []sitemodel.Item{}
	defer func() {
		if room := sitemodel.MaxNotCarried - len(s.NotCarried); len(lists) > room {
			lists = append(lists[:room-1], sitemodel.Item{Part: "more", Text: "More things do not move than this list shows."})
		}
		s.NotCarried = append(lists, s.NotCarried...)
	}()
	w := rd.site
	if rd.mail || len(w.dom.all("mailsystem/mailusers/mailuser")) > 0 {
		s.Skip("mail", "Email accounts and their mail are not carried: this moves the website. Until they are moved too, point the domain's MX records where the mail is.", "")
	}
	if len(w.dom.all("properties/dns-zone")) > 0 {
		s.Skip("dns", "The DNS zone is not carried. Note the records you need before the old server is turned off.", where)
	}
	if len(w.host.all("ftpusers/ftpuser"))+len(w.host.all("webusers/webuser")) > 0 {
		s.Skip("ftp", "Additional FTP users and web users are not carried: this server gives the website SFTP with keys.", where)
	}
	if len(w.dom.all("properties/status/disabled-by"))+len(w.dom.all("properties/webspace-status/disabled-by")) > 0 {
		s.Skip("domain", "The website was suspended or turned off in Plesk. Here it is on once it has moved.", where)
	}
	if w.host.attr("maintenance-mode") == "true" {
		s.Skip("domain", "The website was in maintenance mode in Plesk, where visitors saw a notice. Here they see the website.", where)
	}
	if w.host.attr("shared-content") == "false" {
		s.Skip("files", "Plesk could serve another folder (httpsdocs) over https. This server serves public_html for http and https.", where)
	}
	if !w.judged.seen && !rd.settings {
		s.Skip("rule", "The backup says nothing of the website's settings in Plesk's web server (Apache & nginx Settings). If they kept anyone out, protect the website here before its domain points here.", "")
	}
	if len(w.judged.unknown) > 0 {
		s.Skip("rule", "The website had web server settings that Sifruno does not know: "+few(w.judged.unknown)+". They are not carried: look at them in Plesk under Apache & nginx Settings.", where)
	}
	if w.judged.nginxOnly {
		s.Skip("rule", "nginx alone served the website in Plesk, so its .htaccess files were never read. Here they are: check the website's pages, and its .htaccess files if one does not open.", where)
	}
	lost := slices.Clone(w.judged.lost)
	if rd.custom {
		lost = append(lost, "settings files of your own (vhost.conf, vhost_nginx.conf)")
	}
	if slices.ContainsFunc(w.host.all("preferences/hotlink-protection"), func(e *element) bool { return e.attr("enabled") != "false" }) {
		lost = append(lost, "hotlink protection")
	}
	if len(lost) > 0 {
		s.Skip("rule", "The website had settings in Plesk's web server that are not carried: "+strings.Join(lost, ", ")+". Set the ones it needs again here.", where)
	}
	s.Skip("rule", "Redirects, expiry times and other rules that Plesk keeps outside .htaccess are not carried. Password protection and access rules there stop the move instead.", "")
	if len(w.dom.all("pmm-extension-package"))+len(w.host.all("applications/sapp-installed")) > 0 {
		s.Skip("rule", "What Plesk's own extensions and applications keep (such as Node.js, Git, Docker or WordPress Toolkit) is not carried. If one of them ran the website, set that up here again.", where)
	}
	if len(rd.left) > 0 {
		s.Skip("files", "Left out of the subscription's folder, as logs, statistics, Plesk's error pages, caches, old keys and the old server's own programs: "+strings.Join(slices.Sorted(maps.Keys(rd.left)), ", ")+". If one of them is a folder of your own, copy it from the old server.", "")
	}
	if rd.cgi {
		s.Skip("files", "The files in cgi-bin come along, but this server does not run them as CGI programs.", "")
	}
	if len(rd.lost) > 0 {
		s.Skip("files", "Parts of the backup that Sifruno does not carry: "+few(slices.Sorted(maps.Keys(rd.lost)))+".", "")
	}
	if rd.files.otherDates > 0 {
		s.Skip("info", "The backup's files do not all carry the date of its settings file ("+strconv.Itoa(rd.files.otherDates)+" do not). Check that the website and its database are as new as you expect.", "")
	}
	if rd.files.others > 0 {
		s.Skip("files", "The backup holds "+strconv.Itoa(rd.files.others)+" file(s) that Plesk is not known to put there; they were not carried.", "")
	}
	s.Skip("domain", "The subscription's plan, limits and owner are not carried.", where)
	if rd.hardLinkCount > 0 {
		s.Skip("files", "Second names (hard links) of other files were not copied ("+strconv.Itoa(rd.hardLinkCount)+"): "+strings.Join(rd.hardLinks, ", ")+". Copy those the website needs from the old server.", "")
	}
	if rd.odd {
		s.Skip("files", "A device, pipe or other special file was not copied.", "")
	}
}
