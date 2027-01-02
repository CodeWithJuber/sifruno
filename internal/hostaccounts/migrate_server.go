package hostaccounts

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
	"sifruno/internal/sitesource"
)

// A migration from another Linux server (docs/migration-design.md, adapter
// 3): Plesk, DirectAdmin, HestiaCP, VestaCP or a plain server with Apache or nginx
// and PHP-FPM, and CyberPanel's OpenLiteSpeed with LSPHP. The broker signs
// in with the migration's key exactly as for cPanel (the same key, host
// key pin, expiry and removal), but asks the web server itself what it
// serves: nginx -T and httpd -S name the virtual hosts, OpenLiteSpeed's
// httpd_config.conf and virtual host files are read as they are, and
// internal/sitesource reads them. Every command is one of
// sitesource's fixed ones. Each step reads the site again by the account's
// domain, so the panel names only the migration, the domain and the
// account name here. The copy is the cPanel copy's from the staged files
// on: the document root lands as the account's public_html, nginx's rules
// arrive as the .htaccess files the scan converts, and a WordPress
// database keeps its password under the account's own prefix, with
// wp-config.php pointed at the new names on the root-only staged copy. The
// database of a site that is not WordPress moves the same way when the
// admin types its name, user and password in the panel
// (typedServerDatabase); that site's own configuration is not changed, and
// the plan names the new names for the admin to put in it.

// ViaServer is a migration from another Linux server.
const ViaServer = "server"

// MigrationSite is one website another Linux server's web server serves,
// as the broker read it. Account is the name it gets here unless the admin
// picks another; Database the one its wp-config.php names, or in a plan the
// one the admin typed in. It never holds a password, a hash or a key.
type MigrationSite struct {
	Domain      string           `json:"domain"`
	Aliases     []string         `json:"aliases"`
	WWW         bool             `json:"www"`
	Server      string           `json:"server"`
	Where       string           `json:"where"`
	DocRoot     string           `json:"doc_root"`
	Owner       string           `json:"owner"`
	Account     string           `json:"account"`
	PHPSource   string           `json:"php_source"`
	PHP         string           `json:"php"`
	WordPress   bool             `json:"wordpress"`
	Database    string           `json:"database"`
	Certificate bool             `json:"certificate"`
	Movable     bool             `json:"movable"`
	Refused     []sitemodel.Item `json:"refused"`
	NotCarried  []sitemodel.Item `json:"not_carried"`
}

// maxWordPressReads bounds the wp-config.php files a listing reads; past
// it a site's database is read when its move starts.
const maxWordPressReads = 32

// serverSite is one site as a step reads it: the web server's block, its
// owner, and the database its wp-config.php names.
type serverSite struct {
	site  sitesource.ServerSite
	owner sitesource.Owner
	// wp is set when the document root holds a wp-config.php.
	wp *serverDatabase
}

// serverDatabase is a WordPress site's database: its names on the old
// server and here, and the mysql_native_password hash of the password
// wp-config.php gives, so the user here has the same password without
// the broker keeping it. Problem says why it does not move.
type serverDatabase struct {
	source, sourceUser string
	name, user         string
	hash               string
	problem            string
}

func (d *serverDatabase) moves() bool { return d != nil && d.problem == "" && d.name != "" }

// serverFailure is a source command that failed: ssh's own failure, or the
// command's exit with what it printed on its error output.
func (s *store) serverCommand(ctx context.Context, m migrationRecord, command string, max int) ([]byte, int, []byte, error) {
	stdout := &limitBuffer{max: max}
	out, code, err := s.migrate.Remote(ctx, m, command, nil, stdout, migrateRemoteTimeout)
	if err != nil {
		return nil, 0, nil, err
	}
	if code == 255 {
		return nil, 0, nil, sshFailure("connect", out)
	}
	return stdout.b, code, out, nil
}

// serverSites reads the old server's websites from its web servers' own
// view of their configuration, then the PHP-FPM pools for their versions,
// and for a site whose PHP ran in Apache's mod_php the package that
// installed the module (modPHPPackages).
// A server with none of nginx, Apache and OpenLiteSpeed, or with no
// website one of them names, is a source error that says so.
func (s *store) serverSites(ctx context.Context, m migrationRecord) ([]sitesource.ServerSite, error) {
	out, code, errOut, err := s.serverCommand(ctx, m, sitesource.NginxDumpCommand, cpsource.MaxOutput)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, &MigrationError{Step: "source", Detail: "nginx on the old server says its own configuration has an error (nginx -T failed), so Sifruno cannot tell which websites it serves. Fix it there (nginx -t names the line).", Output: installDetail(errOut)}
	}
	nginx, err := sitesource.ParseNginxDump(out)
	if err != nil {
		return nil, &MigrationError{Step: "source", Detail: installDetail([]byte("nginx's configuration could not be read: "+err.Error())) + "."}
	}
	hasNginx := len(nginx) > 0
	out, code, errOut, err = s.serverCommand(ctx, m, sitesource.ApacheVhostsCommand, 1<<20)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, &MigrationError{Step: "source", Detail: "Apache on the old server says its own configuration has an error (httpd -S failed), so Sifruno cannot tell which websites it serves. Fix it there (apachectl configtest names the line).", Output: installDetail(append(out, errOut...))}
	}
	files, err := sitesource.ApacheFiles(out)
	if err != nil {
		return nil, &MigrationError{Step: "source", Detail: "Apache on the old server names its virtual hosts in more than 64 files, more than this version reads."}
	}
	// httpd -S also prints the Define variables Apache holds once it has
	// read its whole configuration (DUMP_RUN_CFG), which apacheMain reads
	// a variable from where its own walk cannot.
	defines := sitesource.ParseApacheDefineTable(out)
	hasApache := len(bytes.TrimSpace(out)) > 0
	var apache []sitesource.ApacheSite
	var mods sitesource.ApacheModules
	if hasApache {
		if mods, err = s.apacheModules(ctx, m); err != nil {
			return nil, err
		}
	}
	for _, file := range files {
		command, err := sitesource.ConfigFileCommand(file)
		if err != nil {
			return nil, &MigrationError{Step: "source", Detail: installDetail([]byte("Apache reads virtual hosts from " + file + ", outside the folders this version reads (/etc/httpd, /etc/apache2, DirectAdmin's users' folders)."))}
		}
		data, code, errOut, err := s.serverCommand(ctx, m, command, sitesource.MaxConfigBytes+1)
		if errors.Is(err, ErrUnavailable) {
			return nil, &MigrationError{Step: "source", Detail: installDetail([]byte(file + " is larger than 1 MiB, more than this version reads."))}
		}
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, &MigrationError{Step: "source", Detail: installDetail([]byte(file + " could not be read on the old server.")), Output: installDetail(errOut)}
		}
		sites, err := sitesource.ParseApacheLoaded(file, data, mods)
		if err != nil {
			return nil, &MigrationError{Step: "source", Detail: installDetail([]byte("Apache's configuration could not be read: "+err.Error())) + "."}
		}
		apache = append(apache, sites...)
	}
	out, code, errOut, err = s.serverCommand(ctx, m, sitesource.OLSConfigCommand, sitesource.MaxOLSAnswer+1)
	if errors.Is(err, ErrUnavailable) {
		return nil, &MigrationError{Step: "source", Detail: "OpenLiteSpeed's configuration files on the old server come to more than 16 MiB, more than this version reads."}
	}
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, &MigrationError{Step: "source", Detail: "OpenLiteSpeed's configuration files on the old server could not be read.", Output: installDetail(errOut)}
	}
	ols, err := sitesource.ParseOLS(out)
	if err != nil {
		return nil, &MigrationError{Step: "source", Detail: installDetail([]byte("OpenLiteSpeed's configuration could not be read: "+err.Error())) + "."}
	}
	var lib sitesource.ModPHPLibrary
	if hasApache {
		main, err := s.apacheMain(ctx, m, mods, defines)
		if err != nil {
			return nil, err
		}
		main.Inherit(apache)
		lib = main.PHPLibrary()
	}
	hasOLS := len(bytes.TrimSpace(out)) > 0
	if !hasNginx && !hasApache && !hasOLS {
		return nil, &MigrationError{Step: "source", Detail: "The old server runs none of nginx (/usr/sbin/nginx), Apache (/usr/sbin/httpd or apache2ctl) and OpenLiteSpeed (/usr/local/lsws), so this way of moving does not apply to it. A cPanel server moves with the cPanel answer."}
	}
	sites := sitesource.ServerSites(nginx, apache, ols)
	if len(sites) == 0 {
		return nil, &MigrationError{Step: "source", Detail: "The old server's web server names no website by its domain: no server_name or ServerName that is a plain domain."}
	}
	pools, versions := s.serverPHP(ctx, m)
	if lib.Files, err = s.modPHPPackages(ctx, m, lib, sites); err != nil {
		return nil, err
	}
	for i := range sites {
		sites[i].ModPHPPackage(lib)
		sites[i].ResolvePHP(pools, versions)
	}
	return sites, nil
}

// modPHPPackages asks the old server which PHP each mod_php library in its
// module folders is (sitesource.ModPHPPackagesCommand, a fixed read-only
// command): which package installed it, in RHEL's folders, and which
// version PHP built into it, there and in Debian's. It asks only when
// Apache loads mod_php from a file Sifruno knows (lib.File) and a site
// whose PHP ran in mod_php has no version yet:
// sitesource.ServerSite.ModPHPPackage takes the version from the package
// that installed that file, or else from the version built into it. A
// server without the files, or without /usr/bin/readlink, answers
// nothing; a command that fails, or an answer over
// sitesource.MaxModPHPAnswer, is no answer either, and the site's version
// falls back on its PHP-FPM's, as the plan's note says.
func (s *store) modPHPPackages(ctx context.Context, m migrationRecord, lib sitesource.ModPHPLibrary, sites []sitesource.ServerSite) ([]sitesource.ModPHPFile, error) {
	modPHP := func(site sitesource.ServerSite) bool {
		return site.Server == "apache" && (site.ModPHP != "" || site.PHPValue.ModPHP) && site.PHPSource == ""
	}
	if lib.File == "" || !slices.ContainsFunc(sites, modPHP) {
		return nil, nil
	}
	out, code, _, err := s.serverCommand(ctx, m, sitesource.ModPHPPackagesCommand, sitesource.MaxModPHPAnswer)
	switch {
	case errors.Is(err, ErrUnavailable) || err == nil && code != 0:
		return nil, nil
	case err != nil:
		return nil, err
	}
	return sitesource.ParseModPHPPackages(out), nil
}

// apacheModules reads the modules the old server's Apache loads, and which
// PHP module among them, from its own list of loaded modules (httpd -M).
// An Apache that does not list them, or a list that cannot be read, leaves
// that unknown: the PHP lines in its virtual hosts' <IfModule> sections
// for PHP's module are then judged without it (sitesource.ParseApache),
// and the main server's <IfModule> sections are not decided
// (sitesource.ParseApacheMain).
func (s *store) apacheModules(ctx context.Context, m migrationRecord) (sitesource.ApacheModules, error) {
	out, code, _, err := s.serverCommand(ctx, m, sitesource.ApacheModulesCommand, 64<<10)
	switch {
	case errors.Is(err, ErrUnavailable) || err == nil && code != 0:
		return sitesource.ApacheModules{}, nil
	case err != nil:
		return sitesource.ApacheModules{}, err
	}
	return sitesource.ParseApacheModules(out), nil
}

// apacheMain reads what Apache's main server sets outside its virtual
// hosts, which a virtual host that sets none inherits
// (sitesource.ApacheMain): the certificate and key of one that turns TLS
// on without its own, the chain and CA lines, the ServerRoot that a
// relative path is read below, and the handler it hands PHP files to. It
// reads the files Apache lists it reads (httpd -t -D DUMP_INCLUDES), then
// those of them in its configuration folders, and decides their
// <IfModule> sections from Apache's list of loaded modules (mods, from
// apacheModules; sitesource.ParseApacheMainLoaded). An Apache that does
// not list its files, a list or files that cannot be read, or files over
// 16 MiB in all do not stop the listing: Inherit then notes, on each site
// with a certificate and no chain of its own, that an inherited chain is
// not known, and on each relative path that its ServerRoot is not known,
// and leaves each site's PHP as its virtual host alone shows it. A list
// of modules that could not be read leaves the <IfModule> sections not
// known, as before the list was read. defines is the table of Define
// variables the virtual hosts' listing (httpd -S) printed
// (sitesource.ParseApacheDefineTable): a variable the walk through the
// files cannot give a value takes the table's where no line can have
// changed it since (sitesource.ParseApacheMainDefined). It asks the old
// server nothing more.
func (s *store) apacheMain(ctx context.Context, m migrationRecord, mods sitesource.ApacheModules, defines sitesource.ApacheDefineTable) (*sitesource.ApacheMain, error) {
	out, code, _, err := s.serverCommand(ctx, m, sitesource.ApacheIncludesCommand, 4<<20)
	switch {
	case errors.Is(err, ErrUnavailable) || err == nil && code != 0:
		out = nil
	case err != nil:
		return nil, err
	}
	inc, err := sitesource.ParseApacheIncludes(out)
	if err != nil {
		inc = nil
	}
	var files []byte
	if command, ok := inc.FilesCommand(); ok {
		data, code, _, err := s.serverCommand(ctx, m, command, sitesource.MaxApacheMainAnswer+1)
		switch {
		case errors.Is(err, ErrUnavailable): // each file is noted as not read
		case err != nil:
			return nil, err
		case code == 0:
			files = data
		}
	}
	main, err := sitesource.ParseApacheMainDefined(inc, files, mods, defines)
	if err != nil {
		return sitesource.ParseApacheMainLoaded(nil, nil, mods)
	}
	return main, nil
}

// serverPHP reads the PHP-FPM pools and versions; a server whose answer
// cannot be read leaves the sites' versions unknown, which the plan notes.
// The pools' answer may come to maxFPMPoolsAnswer: up to
// sitesource.MaxFPMFiles files of pool lines, then the ExecStart lines of
// up to sitesource.MaxFPMUnits units Plesk starts its domains' own
// PHP-FPMs with, which on a large Plesk server pass 1 MiB together.
func (s *store) serverPHP(ctx context.Context, m migrationRecord) ([]sitesource.FPMPool, map[string]string) {
	var pools []sitesource.FPMPool
	versions := map[string]string{}
	if out, code, _, err := s.serverCommand(ctx, m, sitesource.FPMPoolsCommand, maxFPMPoolsAnswer); err == nil && code == 0 {
		pools = sitesource.ParseFPMPools(out)
	}
	if out, code, _, err := s.serverCommand(ctx, m, sitesource.FPMVersionsCommand, 64<<10); err == nil && code == 0 {
		versions = sitesource.ParseFPMVersions(out)
	}
	return pools, versions
}

// maxFPMPoolsAnswer bounds the answer serverPHP reads to
// sitesource.FPMPoolsCommand.
const maxFPMPoolsAnswer = 4 << 20

// serverOwner reads who owns the site's document root, which must be a
// folder.
func (s *store) serverOwner(ctx context.Context, m migrationRecord, root string) (sitesource.Owner, error) {
	command, err := sitesource.StatCommand(root)
	if err != nil {
		return sitesource.Owner{}, &MigrationError{Step: "source", Detail: installDetail([]byte("The website's folder " + root + " is not one this version copies."))}
	}
	out, code, errOut, err := s.serverCommand(ctx, m, command, 4096)
	if err != nil {
		return sitesource.Owner{}, err
	}
	if code != 0 {
		return sitesource.Owner{}, &MigrationError{Step: "source", Detail: installDetail([]byte("The website's folder " + root + " is not on the old server.")), Output: installDetail(errOut)}
	}
	owner, err := sitesource.ParsePath(out, root)
	var changeable *sitesource.PathError
	switch {
	case errors.Is(err, sitesource.ErrNotFolder):
		return sitesource.Owner{}, &MigrationError{Step: "source", Detail: installDetail([]byte("The website's folder " + root + ", or a folder on its way, is a link or not a folder. Point the web server at the real folder, or move the files there."))}
	case errors.As(err, &changeable):
		return sitesource.Owner{}, &MigrationError{Step: "source", Detail: installDetail([]byte("The folder " + changeable.Folder + " on the way to " + root + " belongs to another user than the website's folder, or others may write it, so it could lead somewhere else by the time Sifruno copies. Give it to root (and take others' write away) or to the folder's owner on the old server."))}
	case err != nil:
		return sitesource.Owner{}, &MigrationError{Step: "source", Detail: installDetail([]byte("The owner of " + root + " could not be read: a user without a name, or a name this version does not take."))}
	}
	if owner.UID == 0 {
		if err := s.serverRootTree(ctx, m, root); err != nil {
			return sitesource.Owner{}, err
		}
	}
	return owner, nil
}

// serverRootTree refuses a root-owned document root holding anything
// another user could change: Sifruno reads such a folder as root, and a
// folder swapped for a link meanwhile would lead root to other files.
func (s *store) serverRootTree(ctx context.Context, m migrationRecord, root string) error {
	command, err := sitesource.RootTreeCommand(root)
	if err != nil {
		return ErrInvalid
	}
	out, code, errOut, err := s.serverCommand(ctx, m, command, 8192)
	switch {
	case err != nil:
		return err
	case code != 0:
		return &MigrationError{Step: "source", Detail: installDetail([]byte("The website's folder " + root + " could not be checked on the old server.")), Output: installDetail(errOut)}
	case len(bytes.TrimSpace(out)) > 0:
		return &MigrationError{Step: "source", Detail: installDetail([]byte("The website's folder " + root + " belongs to root, but " + string(bytes.TrimSpace(out)) + " in it can be changed by another user. Sifruno reads a folder as root only when nobody else can change what is in it. Give the folder to the website's own user on the old server (chown -R), then try again."))}
	}
	return nil
}

// serverDatabaseOf reads the site's wp-config.php as the folder's owner.
// No wp-config.php is no WordPress (nil). One whose database is not named
// plainly, or is on another server, or whose names do not fit here, has a
// problem: the site moves without its database, and the plan says why.
func (s *store) serverDatabaseOf(ctx context.Context, m migrationRecord, root string, owner sitesource.Owner, account string) (*serverDatabase, error) {
	command, err := sitesource.WPConfigCommand(root, owner)
	if err != nil {
		return nil, ErrInvalid
	}
	out, code, errOut, err := s.serverCommand(ctx, m, command, 256<<10+1)
	if errors.Is(err, ErrUnavailable) {
		return &serverDatabase{problem: "Its wp-config.php is larger than 256 KiB, more than Sifruno reads, so its database is not copied."}, nil
	}
	if err != nil {
		return nil, err
	}
	if code != 0 {
		if bytes.Contains(errOut, []byte("No such file")) {
			return nil, nil
		}
		return &serverDatabase{problem: "Its wp-config.php could not be read as the folder's owner (" + owner.Name + "), so its database is not copied."}, nil
	}
	defer clear(out)
	c, err := sitesource.ParseWPConfig(out)
	if err != nil {
		return &serverDatabase{problem: "Its wp-config.php does not name the database with plain text (a value built from code or the environment), so its database is not copied. Copy it by hand, or write the names plainly there first."}, nil
	}
	d := &serverDatabase{source: c.Name, sourceUser: c.User, hash: c.NativeHash()}
	if !c.LocalDatabase() {
		d.problem = "Its database is on another server (DB_HOST " + clipText(c.Host, 80) + "), so it is not copied; wp-config.php keeps pointing there."
		return d, nil
	}
	if !cpsource.DatabasePattern.MatchString(c.Name) {
		d.problem = "Its database name " + clipText(c.Name, 64) + " has characters this version does not copy."
		return d, nil
	}
	var ok bool
	if d.name, ok = sitesource.HereName(account, c.Name, 64); !ok {
		d.problem = "Its database name " + c.Name + " is too long to take the account's prefix here."
		return d, nil
	}
	if d.user, ok = sitesource.HereName(account, c.User, 47); !ok {
		d.problem = "Its database user " + clipText(c.User, 64) + " is too long to take the account's prefix here, or has characters this version does not take."
		return d, nil
	}
	if d.problem, err = s.serverDatabaseOwned(ctx, m, c, false); err != nil {
		return nil, err
	}
	return d, nil
}

// typedServerDatabase is the database the admin typed in for a website
// that is not WordPress, under the account's name here. Its name and user
// pass the rules a wp-config.php's do (serverDatabaseOf), the user's
// stricter, as SignInOptions takes it, and it moves only when the website
// proves it is its own as a WordPress site does (serverDatabaseOwned): not
// one of the server's own schemas, not root, and the typed user signs in
// with the typed password and has a grant on it. The password goes to the
// old server's database on standard input only, and into the hash the user
// here is made with; problem says why the database does not move, and
// never holds the password.
func (s *store) typedServerDatabase(ctx context.Context, m migrationRecord, account string, t TypedDatabase) (*serverDatabase, error) {
	c := sitesource.WPConfig{Name: t.Name, User: t.User, Password: t.Password, Host: "localhost"}
	d := &serverDatabase{source: t.Name, sourceUser: t.User, hash: c.NativeHash()}
	switch {
	case t.Name == "" || t.User == "" || t.Password == "":
		d.problem = "The database's name, its user or the user's password was left empty. Sifruno signs in to the old server's database with all three to check that the database is the website's own, so type the ones the website's configuration gives."
	case !cpsource.DatabasePattern.MatchString(t.Name):
		d.problem = "The database name typed in, " + clipText(t.Name, 64) + ", is not 1 to 64 letters, digits or _, the names this version copies, so it is not copied."
	case !cpsource.DatabasePattern.MatchString(t.User):
		d.problem = "The database user typed in, " + clipText(t.User, 64) + ", is not 1 to 64 letters, digits or _, the names this version takes, so the database " + t.Name + " is not copied."
	}
	if d.problem != "" {
		return d, nil
	}
	var ok bool
	if d.name, ok = sitesource.HereName(account, t.Name, 64); !ok {
		d.problem = "The database name " + t.Name + " is too long to take the account's prefix here (" + account + "_): database names here are at most 64 characters. Rename the database on the old server, or choose a shorter account name."
		return d, nil
	}
	if d.user, ok = sitesource.HereName(account, t.User, 47); !ok {
		d.problem = "The database user " + t.User + " is too long to take the account's prefix here (" + account + "_): database users here are at most 47 characters. Rename the user on the old server, or choose a shorter account name."
		return d, nil
	}
	var err error
	if d.problem, err = s.serverDatabaseOwned(ctx, m, c, true); err != nil {
		return nil, err
	}
	return d, nil
}

// typedWordPress refuses a database typed in for a WordPress site: the
// move reads that site's database from its wp-config.php, and points the
// copy's wp-config.php at the new names.
func typedWordPress(domain string) error {
	return &MigrationError{Step: "database", Detail: "The website " + domain + " has a wp-config.php, so it moves as a WordPress site, with the database its wp-config.php names; a database is typed in only for a website that is not WordPress. Start the move again without one."}
}

// typedDatabaseItem is the plan's line for a database typed in: its names
// here, and the website's own configuration, which Sifruno does not change.
// When a name takes the account's prefix, the website must be given the
// new names before cutover, or it cannot reach its database here.
func typedDatabaseItem(d *serverDatabase) sitemodel.Item {
	if d.name == d.source && d.user == d.sourceUser {
		return sitemodel.Item{Part: "info", Text: "The database " + d.name + " and its user " + d.user + " keep their names here, with the same password, as both start with the account's name already. Sifruno does not change the website's own configuration, which needs no change for its database if it names localhost as the database server."}
	}
	return sitemodel.Item{Part: "database", Text: "Sifruno does not change the website's own configuration. Here its database is " + d.name + " and its user " + d.user + ", with the same password (on the old server " + d.source + " and " + d.sourceUser + "): names here start with the account's name. Before cutover, put " + d.name + " and " + d.user + " where the website's configuration names its database and user, with localhost as the database server, or the website cannot reach its database here."}
}

// systemDatabases are the database server's own schemas. No website owns
// one, whatever its wp-config.php says.
var systemDatabases = []string{"mysql", "information_schema", "performance_schema", "sys"}

// serverDatabaseOwned proves the database wp-config.php names is the
// site's own before it is copied: on the old server, the user it names
// signs in with the password it gives and has a grant on that database.
// The folder's owner writes wp-config.php and the dump runs as the
// database's root, so without this a site could name another site's
// database, or the server's own, and have it copied into the account
// here. typed says the admin typed the names and the password in the
// panel (typedServerDatabase), which the reasons then name instead of
// wp-config.php. It returns why the database does not move, or "".
func (s *store) serverDatabaseOwned(ctx context.Context, m migrationRecord, c sitesource.WPConfig, typed bool) (string, error) {
	for _, system := range systemDatabases {
		if strings.EqualFold(c.Name, system) {
			if typed {
				return "The database typed in, " + c.Name + ", is the database server's own database, not a website's, so it is not copied. Type the database the website's configuration names.", nil
			}
			return "Its wp-config.php names " + c.Name + ", the database server's own database, not a website's, so no database is copied.", nil
		}
	}
	// The sign-in runs as root, whom MariaDB's unix_socket and MySQL's
	// auth_socket let in as the database's root with any password.
	if strings.EqualFold(c.User, "root") {
		if typed {
			return "The user typed in is root, the database server's administrator, not a user of the website's own, so Sifruno cannot tell that the database " + c.Name + " is this site's. It is not copied. Type the user the website's configuration signs in with.", nil
		}
		return "Its wp-config.php signs in to the database as root, the database server's administrator, not a user of the website's own, so Sifruno cannot tell that the database " + c.Name + " is this site's. It is not copied.", nil
	}
	if problem, err := s.serverSignIn(ctx, m, c, typed); problem != "" || err != nil {
		return problem, err
	}
	sql, err := cpsource.GrantsSQL([]string{c.User})
	if err != nil {
		return "Its database user " + clipText(c.User, 64) + " has characters this version does not take, so its database is not copied.", nil
	}
	out, err := s.remote(ctx, m, cpsource.SQLCommand(), strings.NewReader(sql), "database")
	var failed *MigrationError
	if errors.As(err, &failed) && failed.Step == "database" {
		return "The old server's database did not tell root the grants of the user " + c.User + " (root cannot sign in to the database there), so Sifruno cannot tell that the database " + c.Name + " is this site's. It is not copied.", nil
	}
	if err != nil {
		return "", err
	}
	users, _, err := cpsource.ParseUsers(out, []string{c.User}, []string{c.Name})
	if err != nil {
		return "The old server's answer about the grants of the database user " + c.User + " could not be read, so Sifruno cannot tell that the database " + c.Name + " is this site's. It is not copied.", nil
	}
	for _, g := range users[0].Grants {
		if g.Database == c.Name {
			return "", nil
		}
	}
	return "The database user " + c.User + " has no grant on the database " + c.Name + " on the old server, so Sifruno cannot tell that the database is this site's. It is not copied.", nil
}

// serverSignIn signs in to the old server's database as wp-config.php's
// user with its password, or the ones the admin typed in (typed), over the
// move's SSH, as root on the old server, the password on standard input
// only: whatever way the user signs in (MySQL 8's caching_sha2_password
// too), the database itself says whether the password is that user's. It
// returns why the database does not move, or "".
func (s *store) serverSignIn(ctx context.Context, m migrationRecord, c sitesource.WPConfig, typed bool) (string, error) {
	from := "in wp-config.php"
	if typed {
		from = "typed in"
	}
	options, err := c.SignInOptions()
	if err != nil {
		return "The password " + from + " has a control character or is longer than 1 KiB, so Sifruno cannot hand it to the old server's database to check it. The database " + c.Name + " is not copied.", nil
	}
	defer clear(options)
	stdout := &limitBuffer{max: 256}
	out, code, err := s.migrate.Remote(ctx, m, sitesource.DatabaseSignInCommand, bytes.NewReader(options), stdout, migrateRemoteTimeout)
	switch {
	case err != nil && !errors.Is(err, ErrUnavailable):
		return "", err
	case code == 255:
		return "", sshFailure("connect", out)
	case (err != nil || code != 0 || !c.SignedIn(stdout.b)) && typed:
		return "The password typed in does not sign in to the old server's database as the user " + c.User + " at localhost (a wrong password, no such user there, or a database that does not answer), so Sifruno cannot tell that the database " + c.Name + " is this site's. It is not copied; type the user and password the website's configuration gives.", nil
	case err != nil || code != 0 || !c.SignedIn(stdout.b):
		return "The password in wp-config.php does not sign in to the old server's database as the user " + c.User + " at localhost (a wrong password, no such user there, or a database that does not answer), so Sifruno cannot tell that the database " + c.Name + " is this site's. It is not copied; check that the site works on the old server.", nil
	}
	return "", nil
}

func clipText(s string, n int) string {
	s = installDetail([]byte(s))
	if len(s) > n {
		s = s[:n]
	}
	return s
}

// serverSiteFor reads one site again, by its domain, with its owner and,
// for WordPress, its database under the account name here.
func (s *store) serverSiteFor(ctx context.Context, m migrationRecord, domain, account string) (serverSite, error) {
	sites, err := s.serverSites(ctx, m)
	if err != nil {
		return serverSite{}, err
	}
	i := slices.IndexFunc(sites, func(x sitesource.ServerSite) bool { return x.Domain == domain })
	if i < 0 {
		return serverSite{}, &MigrationError{Step: "account_missing", Detail: "The old server's web server no longer names " + domain + "."}
	}
	out := serverSite{site: sites[i]}
	if !out.site.Movable() {
		return out, nil
	}
	if out.owner, err = s.serverOwner(ctx, m, out.site.DocRoot); err != nil {
		return serverSite{}, err
	}
	if out.wp, err = s.serverDatabaseOf(ctx, m, out.site.DocRoot, out.owner, account); err != nil {
		return serverSite{}, err
	}
	return out, nil
}

// serverItems are a site's refusals and notes as the plan lists them.
func serverItems(list []sitemodel.Item) []string {
	out := []string{}
	for _, item := range list {
		if len(out) == maxTierLines {
			break
		}
		where := "the site"
		if item.Where != "" {
			where = item.Where
		}
		out = append(out, installDetail([]byte(where+": "+item.Text)))
	}
	return out
}

// migrationSites lists the old server's websites for the admin to pick
// one: each with what moves and what does not, before anything is made.
func (s *store) migrationSites(ctx context.Context, id string) ([]MigrationSite, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	m, err := s.lockedMigration(id)
	if err != nil {
		return nil, err
	}
	if m.Via != ViaServer {
		return nil, ErrInvalid
	}
	work, cancel := backupContext(ctx, 2*migrateRemoteTimeout)
	defer cancel()
	sites, err := s.serverSites(work, m)
	if err != nil {
		return nil, err
	}
	out := make([]MigrationSite, 0, len(sites))
	reads := 0
	for _, x := range sites {
		v := MigrationSite{Domain: x.Domain, Aliases: slices.Clone(x.Aliases), WWW: x.WWW, Server: x.Server, Where: x.Where, DocRoot: x.DocRoot, PHPSource: x.PHPSource,
			Certificate: x.TLS != nil, Refused: slices.Clone(x.Refused), NotCarried: slices.Clone(x.Notes)}
		v.PHP, _ = sitesource.PHPVersion(x.PHPSource)
		if v.Refused == nil {
			v.Refused = []sitemodel.Item{}
		}
		if v.NotCarried == nil {
			v.NotCarried = []sitemodel.Item{}
		}
		if x.Movable() {
			owner, err := s.serverOwner(work, m, x.DocRoot)
			var failed *MigrationError
			switch {
			case errors.As(err, &failed) && failed.Step == "source":
				v.Refused = append(v.Refused, sitemodel.Item{Part: "file", Text: failed.Detail, Where: x.Where})
			case err != nil:
				return nil, err
			default:
				v.Owner, v.Account = owner.Name, sitesource.AccountName(owner, x.Domain)
				if reads < maxWordPressReads {
					reads++
					wp, err := s.serverDatabaseOf(work, m, x.DocRoot, owner, v.Account)
					if err != nil {
						return nil, err
					}
					v.WordPress = wp != nil
					if wp.moves() {
						v.Database = wp.source
					} else if wp != nil {
						v.NotCarried = append(v.NotCarried, sitemodel.Item{Part: "database", Text: wp.problem, Where: x.DocRoot + "/wp-config.php"})
					}
				}
			}
		}
		v.Movable = x.Movable() && len(v.Refused) == len(x.Refused) && v.Account != ""
		v.NotCarried = append(v.NotCarried, serverNotCarried(x)...)
		out = append(out, v)
	}
	return out, nil
}

// serverNotCarried is what never moves from another server in this
// version, for every site.
func serverNotCarried(x sitesource.ServerSite) []sitemodel.Item {
	items := []sitemodel.Item{{Part: "mail", Text: "Email, DNS and FTP accounts stay on the old server; this moves the website's files, its database and its jobs."}}
	if len(x.Aliases) > 0 {
		items = append(items, sitemodel.Item{Part: "domain", Text: "The site's other domains (" + strings.Join(x.Aliases, ", ") + ") are not added; this version moves the main domain. Add them on the website's Domains and SSL page.", Where: x.Where})
	}
	switch x.Server {
	case "nginx":
		items = append(items, sitemodel.Item{Part: "info", Text: ".htaccess files in the website's folder are left out: nginx does not read them, so they were not in force there. Its own rules come over instead."})
	case "openlitespeed":
		items = append(items, sitemodel.Item{Part: "rule", Text: "OpenLiteSpeed applied only the rewrite rules of the website's .htaccess files. This server also applies the other .htaccess lines it converts (access rules, headers, error pages and redirects), so such lines, which did nothing on the old server, act here: check the converted lines before you move the website."})
	}
	return items
}

// validMigrationSite is a plan's site: a domain, and the account name it
// gets here.
func validServerPlan(in MigrationPlanInput) bool {
	return cpsource.ValidDomain(in.Site) && in.CPanel == nil
}

// planServer reads one site for the move: everything the copy needs, the
// tier its rules get, and what does not move. A site whose rules are
// refused answers a plan that is not Native, with each line, as an Apache
// site whose .htaccess is refused does: nothing is made.
func (s *store) planServer(ctx context.Context, m migrationRecord, in MigrationPlanInput) (MigrationPlan, error) {
	if !validServerPlan(in) {
		return MigrationPlan{}, ErrInvalid
	}
	x, err := s.serverSiteFor(ctx, m, in.Site, in.Username)
	if err != nil {
		return MigrationPlan{}, err
	}
	site := x.site
	plan := MigrationPlan{Username: in.Username, Domain: site.Domain, Aliases: slices.Clone(site.Aliases), WWW: site.WWW, PHPSource: site.PHPSource,
		Databases: []cpsource.Database{}, Users: []cpsource.DatabaseUser{}, GrantsSkipped: []string{}, Cron: []cpsource.CronLine{}, CronSkipped: []string{}, Probes: []MigrationProbe{}, TierCauses: []string{},
		Converted: []MigrationFolder{}, TierRefusals: []string{}, TierFix: []string{}, TierWarnings: []string{}, NotCarried: slices.Clone(site.Notes),
		Site: &MigrationSite{Domain: site.Domain, Aliases: slices.Clone(site.Aliases), WWW: site.WWW, Server: site.Server, Where: site.Where, DocRoot: site.DocRoot, Owner: x.owner.Name, Account: in.Username,
			PHPSource: site.PHPSource, Certificate: site.TLS != nil, Movable: site.Movable(), Refused: slices.Clone(site.Refused), NotCarried: []sitemodel.Item{}}}
	plan.Site.PHP, _ = sitesource.PHPVersion(site.PHPSource)
	if plan.Aliases == nil {
		plan.Aliases = []string{}
	}
	if plan.NotCarried == nil {
		plan.NotCarried = []sitemodel.Item{}
	}
	plan.NotCarried = append(plan.NotCarried, serverNotCarried(site)...)
	if !site.Movable() {
		plan.Tier, plan.TierCauses = string(htaccess.VerdictCompat), []string{"not_converted"}
		plan.TierRefusals = serverItems(site.Refused)
		for _, item := range site.Refused {
			if item.Where != "" && len(plan.TierFix) < maxTierLines {
				plan.TierFix = append(plan.TierFix, installDetail([]byte(item.Where)))
			}
		}
		return plan, nil
	}
	if command, err := sitesource.DiskCommand(site.DocRoot); err == nil {
		if out, code, _, err := s.serverCommand(ctx, m, command, 4096); err == nil && code == 0 {
			plan.DiskUsedMiB, _ = sitesource.ParseDiskMiB(out)
		}
	}
	if d := x.wp; d != nil {
		if in.TypedDatabase != nil {
			return MigrationPlan{}, typedWordPress(site.Domain)
		}
		plan.Site.WordPress = true
		if d.moves() {
			plan.Site.Database = d.source
			plan.Databases = append(plan.Databases, cpsource.Database{Name: d.name, Users: []string{d.user}})
			plan.Users = append(plan.Users, cpsource.DatabaseUser{Name: d.user, Hash: d.hash,
				Grants: []cpsource.Grant{{Database: d.name, Privileges: []string{"ALL PRIVILEGES"}}}})
			plan.NotCarried = append(plan.NotCarried, sitemodel.Item{Part: "info", Text: "The database " + d.source + " becomes " + d.name + " and its user " + d.sourceUser + " becomes " + d.user + " with the same password: names here start with the account's name. wp-config.php is changed to the new names."})
		} else {
			plan.NotCarried = append(plan.NotCarried, sitemodel.Item{Part: "database", Text: d.problem, Where: site.DocRoot + "/wp-config.php"})
		}
	} else if in.TypedDatabase != nil {
		d, err := s.typedServerDatabase(ctx, m, in.Username, *in.TypedDatabase)
		if err != nil {
			return MigrationPlan{}, err
		}
		if !d.moves() {
			return MigrationPlan{}, &MigrationError{Step: "database", Detail: d.problem}
		}
		plan.Site.Database = d.source
		plan.Databases = append(plan.Databases, cpsource.Database{Name: d.name, Users: []string{d.user}})
		plan.Users = append(plan.Users, cpsource.DatabaseUser{Name: d.user, Hash: d.hash,
			Grants: []cpsource.Grant{{Database: d.name, Privileges: []string{"ALL PRIVILEGES"}}}})
		plan.NotCarried = append(plan.NotCarried, typedDatabaseItem(d))
	} else {
		plan.NotCarried = append(plan.NotCarried, sitemodel.Item{Part: "database", Text: "The site has no wp-config.php, so Sifruno cannot tell which database it uses, and none is copied. If it has one, move the website again and type the database's name, its user and the user's password, as the website's configuration gives them, or copy it by hand (the Databases page makes one here)."})
	}
	if x.owner.UID > 0 {
		if err := s.serverCron(ctx, m, x.owner, &plan); err != nil {
			return MigrationPlan{}, err
		}
	}
	plan.ClientAddress = s.sourceClient(ctx, m)
	src := serverSource{site: x.site, owner: x.owner}
	// A link the move cannot carry stops it here, before anything is made
	// or staged, by the rule every Source's links meet; the files step
	// checks again what it staged.
	links, err := s.migrate.ServerLinks(ctx, m, src)
	if err != nil {
		return MigrationPlan{}, err
	}
	moved, err := archiveLinks(links, site.DocRoot, fromServerSite)
	if err != nil {
		return MigrationPlan{}, err
	}
	plan.NotCarried = moved.notCarried(plan.NotCarried)
	if err := s.planTier(ctx, m, "", &src, &plan); err != nil {
		return MigrationPlan{}, err
	}
	return plan, nil
}

// serverCron reads the folder owner's crontab: the jobs a site on a plain
// server runs. Root's is the server's own and is never read for a site.
func (s *store) serverCron(ctx context.Context, m migrationRecord, owner sitesource.Owner, plan *MigrationPlan) error {
	command, err := sitesource.CrontabCommand(owner)
	if err != nil {
		return nil
	}
	out, code, errOut, err := s.serverCommand(ctx, m, command, 256<<10)
	switch {
	case err != nil:
		return err
	case code == 1 && bytes.Contains(errOut, []byte("no crontab for")):
		return nil
	case code != 0:
		return migrationFailed("source", errOut)
	}
	// A server that runs Sifruno has its jobs in lines that record them.
	jobs, skipped, err := cpsource.ParseCrontab(plainCrontab(out))
	if err != nil {
		return &MigrationError{Step: "source", Detail: "The scheduled jobs of " + owner.Name + " on the old server could not be read."}
	}
	plan.Cron, plan.CronSkipped = jobs, skipped
	return nil
}

// serverSource is what the engine's copy of a site from another server
// needs: the folder, who owns it, how its rules arrive, and the names
// wp-config.php gets here.
type serverSource struct {
	site  sitesource.ServerSite
	owner sitesource.Owner
	// dbName and dbUser are set when wp-config.php is to name them.
	dbName, dbUser string
}

// stagedHome is the source home placeFiles reads password files under:
// the document root's parent when it is a public_html folder, as the copy
// stages it there. Any other document root has no home in the copy, so
// a password folder there is refused rather than read from the wrong file.
func (src serverSource) stagedHome() string {
	if path.Base(src.site.DocRoot) == "public_html" {
		return path.Dir(src.site.DocRoot)
	}
	return "/nonexistent/sifruno-no-home"
}

// serverCopySite reads the account's site from the old server for a copy
// step: it must be there under the account's domain, movable.
func (s *store) serverCopySite(ctx context.Context, m migrationRecord, r record) (serverSite, error) {
	x, err := s.serverSiteFor(ctx, m, r.Account.Domain, r.Account.Username)
	if err != nil {
		return serverSite{}, err
	}
	if !x.site.Movable() {
		return serverSite{}, &MigrationError{Step: "tier", Detail: "The old server's configuration for " + r.Account.Domain + " now has lines this server does not convert."}
	}
	return x, nil
}

// serverFiles copies a site from another server into the account.
func (s *store) serverFiles(ctx context.Context, m migrationRecord, r record) (serverSource, int64, error) {
	x, err := s.serverCopySite(ctx, m, r)
	if err != nil {
		return serverSource{}, 0, err
	}
	src := serverSource{site: x.site, owner: x.owner}
	if x.wp.moves() {
		src.dbName, src.dbUser = x.wp.name, x.wp.user
	}
	var need int64
	if command, err := sitesource.DiskCommand(x.site.DocRoot); err == nil {
		if out, code, _, err := s.serverCommand(ctx, m, command, 4096); err == nil && code == 0 {
			need, _ = sitesource.ParseDiskMiB(out)
		}
	}
	return src, need, nil
}

// serverSourceDatabase names the old server's database the account's
// database is copied from: the one the site's wp-config.php names, or for
// a site that is not WordPress the one the admin typed in, proved the
// site's again (typedServerDatabase); its name here is the one asked for.
func (s *store) serverSourceDatabase(ctx context.Context, m migrationRecord, r record, db string, typed *TypedDatabase) (string, error) {
	x, err := s.serverCopySite(ctx, m, r)
	if err != nil {
		return "", err
	}
	d := x.wp
	switch {
	case d != nil && typed != nil:
		return "", typedWordPress(r.Account.Domain)
	case typed != nil:
		if d, err = s.typedServerDatabase(ctx, m, r.Account.Username, *typed); err != nil {
			return "", err
		}
		if !d.moves() {
			return "", &MigrationError{Step: "database", Detail: d.problem}
		}
	}
	if !d.moves() || d.name != db {
		return "", &MigrationError{Step: "database", Detail: "The old server's website " + r.Account.Domain + " names no database that becomes " + db + " here."}
	}
	return d.source, nil
}

// serverCertificate reads the certificate and key files the site's block
// names, as root (keys are root's alone), from the certificate folders and
// the panels' own (sitesource.TLSRead), and parts them as the web server
// read them (serverTLS). A file named as both, as Plesk names one, is read
// once. The CA bundle is the chain or CA file an Apache virtual host names
// apart from them, when mod_ssl sent the chain from it (serverTLSChain).
func (s *store) serverCertificate(ctx context.Context, m migrationRecord, r record) (cpsource.VhostSSL, error) {
	x, err := s.serverCopySite(ctx, m, r)
	if err != nil {
		return cpsource.VhostSSL{}, err
	}
	tls := x.site.TLS
	if tls == nil || tls.Certificate == "" || tls.Key == "" {
		return cpsource.VhostSSL{}, cpsource.ErrNoCertificate
	}
	cert, err := s.serverTLSFile(ctx, m, tls.Certificate)
	if err != nil {
		return cpsource.VhostSSL{}, err
	}
	defer clear(cert)
	key := cert
	if tls.Key != tls.Certificate {
		if key, err = s.serverTLSFile(ctx, m, tls.Key); err != nil {
			return cpsource.VhostSSL{}, err
		}
		defer clear(key)
	}
	ssl, err := serverTLS(tls.Certificate, cert, tls.Key, key)
	if err != nil {
		return cpsource.VhostSSL{}, err
	}
	if ssl.CABundle, err = s.serverTLSChain(ctx, m, *tls, len(certificateBlocks(cert)) > 1); err != nil {
		return cpsource.VhostSSL{}, err
	}
	return ssl, nil
}

// tlsFileName names a certificate or key file in a refusal: the file the
// block names, and the panel's copy read instead when there is one.
func tlsFileName(file, read string) string {
	if read != "" && read != file {
		return sitesource.TLSCopyPanel(read) + "'s copy " + read + " of " + file
	}
	return file
}

// serverTLSFile reads one certificate or key file the site's block names,
// at most sitesource.MaxTLSFile, from the file sitesource.TLSRead names for
// it, once the path a check must pass first (HestiaCP's or VestaCP's copy)
// has passed.
func (s *store) serverTLSFile(ctx context.Context, m migrationRecord, file string) ([]byte, error) {
	read, check, err := sitesource.TLSRead(file)
	if err != nil {
		return nil, &MigrationError{Step: "source", Detail: installDetail([]byte("The certificate file " + file + " is outside the folders Sifruno reads certificates from: /etc/letsencrypt, /etc/pki, /etc/ssl, the web server's own, Plesk's var/certificates, DirectAdmin's users' domains folders, HestiaCP's users' conf/web/DOMAIN/ssl and VestaCP's users' conf/web/ssl.DOMAIN files."))}
	}
	if check {
		if err := s.serverTLSPath(ctx, m, file, read); err != nil {
			return nil, err
		}
	}
	command, err := sitesource.TLSFileCommand(file)
	if err != nil {
		return nil, ErrInvalid
	}
	name := tlsFileName(file, read)
	out, code, errOut, err := s.serverCommand(ctx, m, command, sitesource.MaxTLSFile+1)
	if errors.Is(err, ErrUnavailable) {
		return nil, &MigrationError{Step: "source", Detail: installDetail([]byte(name + " is larger than a certificate file is."))}
	}
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, &MigrationError{Step: "source", Detail: installDetail([]byte(name + " could not be read on the old server.")), Output: installDetail(errOut)}
	}
	return out, nil
}

// serverTLSPath checks the way to HestiaCP's or VestaCP's own copy of a
// certificate or key file before root reads it: sitesource.TLSRead says why that copy is
// read, and ParseTLSPath what passes.
func (s *store) serverTLSPath(ctx context.Context, m migrationRecord, file, read string) error {
	command, err := sitesource.TLSPathCommand(file)
	if err != nil {
		return ErrInvalid
	}
	name := tlsFileName(file, read)
	out, code, errOut, err := s.serverCommand(ctx, m, command, 8192)
	switch {
	case err != nil:
		return err
	case code != 0:
		return &MigrationError{Step: "source", Detail: installDetail([]byte(name + ", or a folder on its way, is not on the old server.")), Output: installDetail(errOut)}
	}
	var changeable *sitesource.PathError
	switch err := sitesource.ParseTLSPath(out, file); {
	case errors.As(err, &changeable):
		return &MigrationError{Step: "source", Detail: installDetail([]byte(changeable.Folder + ", on the way to " + sitesource.TLSCopyPanel(read) + "'s copy of " + file + ", is a link, is not a plain folder or file, or a user other than root may change it, so it could lead root to another file. Give it to root and take others' write away on the old server, then try again."))}
	case err != nil:
		return &MigrationError{Step: "source", Detail: installDetail([]byte("The owners of the folders on the way to " + name + " could not be read: a user without a name, or a name this version does not take."))}
	}
	return nil
}

// isPrivateKey reports a PEM block of a private key: PKCS #8 (plain or
// encrypted), PKCS #1 or SEC 1.
func isPrivateKey(b *pem.Block) bool { return strings.HasSuffix(b.Type, "PRIVATE KEY") }

// serverTLS parts the certificate and key files a site's block names as
// the web server's OpenSSL read them. OpenSSL's PEM reader passes over
// blocks of another kind than the one it reads (pem_bytes_read_bio_flags
// in crypto/pem/pem_lib.c, github.com/openssl/openssl), so the
// certificate is the certificate file's CERTIFICATE blocks, the leaf and
// its chain, and the key the key file's private key. One file holding
// both, as Plesk's does, then gives the certificate step the certificates
// and the key apart, as copiedCertificate takes them, and the DH or EC
// parameters Apache reads from the certificate file
// (httpd.apache.org/docs/2.4/mod/mod_ssl.html#sslcertificatefile) are left
// out. A file whose text is not PEM blocks alone is handed on as it is,
// and the certificate step refuses it as it refuses any. A certificate
// file without a certificate, or a key file without a private key or with
// more than one, is a source error that names the file.
func serverTLS(certFile string, cert []byte, keyFile string, key []byte) (cpsource.VhostSSL, error) {
	var ssl cpsource.VhostSSL
	if blocks, ok := pemBlocks(cert); !ok {
		ssl.Certificate = string(cert)
	} else {
		var certs bytes.Buffer
		for _, b := range blocks {
			if b.Type == "CERTIFICATE" {
				certs.Write(pem.EncodeToMemory(b))
			} else if isPrivateKey(b) {
				clear(b.Bytes)
			}
		}
		if certs.Len() == 0 {
			return cpsource.VhostSSL{}, &MigrationError{Step: "source", Detail: installDetail([]byte("The certificate file " + certFile + " holds no certificate (no CERTIFICATE block), so it is not copied."))}
		}
		ssl.Certificate = certs.String()
	}
	if blocks, ok := pemBlocks(key); !ok {
		ssl.Key = string(key)
	} else {
		var keys []*pem.Block
		for _, b := range blocks {
			if isPrivateKey(b) {
				keys = append(keys, b)
			}
		}
		defer func() {
			for _, b := range keys {
				clear(b.Bytes)
			}
		}()
		where := "The key file " + keyFile
		if keyFile == certFile {
			where = "The certificate file " + keyFile + ", which is also its key file,"
		}
		switch len(keys) {
		case 0:
			return cpsource.VhostSSL{}, &MigrationError{Step: "source", Detail: installDetail([]byte(where + " holds no private key, so the certificate is not copied."))}
		case 1:
			text := pem.EncodeToMemory(keys[0])
			ssl.Key = string(text)
			clear(text)
		default:
			return cpsource.VhostSSL{}, &MigrationError{Step: "source", Detail: installDetail([]byte(where + " holds " + strconv.Itoa(len(keys)) + " private keys, so Sifruno cannot tell which one is the certificate's. Keep only the certificate's key in it on the old server, then try again."))}
		}
	}
	return ssl, nil
}

// certificateBlocks are the CERTIFICATE blocks of a certificate, chain or
// CA file, in order, as OpenSSL's PEM reader finds them: text and blocks
// of another kind around them are passed over (pem_bytes_read_bio_flags,
// as serverTLS cites). A private key passed over is cleared from the
// decoded copy.
func certificateBlocks(data []byte) []*pem.Block {
	var out []*pem.Block
	for rest := data; ; {
		b, next := pem.Decode(rest)
		if b == nil {
			return out
		}
		if b.Type == "CERTIFICATE" {
			out = append(out, b)
		} else if isPrivateKey(b) {
			clear(b.Bytes)
		}
		rest = next
	}
}

// serverTLSChain is the CA bundle the certificate step gets beside the
// certificate file's own certificates: those of the file mod_ssl sent the
// certificate's chain from, as sitesource's apacheSite cites. own says the
// certificate file holds a chain of its own (more than one CERTIFICATE
// block). SSLCertificateChainFile (tls.Chain) is read whenever it is set,
// as Apache sends it even over the certificate file's own chain; the
// certificate step verifies the leaf against both and installs only the
// shortest path to a root it trusts, so the certificate file's chain does
// no harm beside it. SSLCACertificateFile (tls.CA) is read only without a
// chain file and when the certificate file holds the leaf alone: otherwise
// OpenSSL never builds a chain from it. A chain file that is the
// certificate file adds only that file's own chain, as mod_ssl reads it
// past its first certificate (ssl_init_ctx_cert_chain), so it counts as no
// chain file; a CA file that is the certificate file adds nothing.
//
// A chain or CA file that cannot be used (outside the folders TLSRead
// allows, on a way to a panel's copy that root alone does not hold, not
// on the old server, larger than sitesource.MaxTLSFile, without a
// CERTIFICATE block, or with more certificates than the certificate step
// reads, maxBundleCertificates) is a source error that names it and says what to do
// when the certificate file holds the leaf alone: the certificate step
// could then only refuse the leaf as untrusted, which would hide why. A
// system CA bundle named as SSLCACertificateFile
// (/etc/pki/tls/certs/ca-bundle.crt, about 200 KiB) is too large, so it is
// such a file; as a rule it holds roots, not the leaf's intermediate, so
// Apache built no chain from it either, and the refusal says to put the
// chain in the certificate file. When the certificate file holds a chain of its own,
// the copy goes on with that chain instead: the certificate step installs
// it only if it verifies, so a site keeps working where it can, and a
// chain that does not verify is refused, never installed. Any other error
// (the old server did not answer) is returned as it is.
//
// This replaces the DirectAdmin DOMAIN.cacert that this function once
// guessed beside DOMAIN.cert. DirectAdmin's Apache names that file in
// SSLCACertificateFile (the generated httpd.conf sitesource's daTLSFile
// cites), which the parser now carries, and its nginx names
// DOMAIN.cert.combined, the certificate followed by the CA's, when the
// domain has a CA certificate (a DirectAdmin moderator's post with the
// generated line,
// forum.directadmin.com/threads/howto-custom-if-cacert-check-for-ssl-template-in-nginx.51661),
// so no DirectAdmin configuration leaves the file to be guessed.
func (s *store) serverTLSChain(ctx context.Context, m migrationRecord, tls sitesource.TLSFiles, own bool) (string, error) {
	chain := tls.Chain
	if chain == tls.Certificate {
		chain = ""
	}
	file, directive, from := chain, "SSLCertificateChainFile, for the certificate's chain", tls.ChainFrom
	if file == "" {
		if own {
			return "", nil
		}
		file, directive, from = tls.CA, "SSLCACertificateFile, which Apache builds the certificate's chain from", tls.CAFrom
	}
	if file == "" || file == tls.Certificate {
		return "", nil
	}
	bundle, err := s.serverChainFile(ctx, m, file)
	var unusable *MigrationError
	switch {
	case err == nil:
		return bundle, nil
	case !errors.As(err, &unusable) || unusable.Step != "source":
		return "", err
	case own:
		return "", nil
	}
	named := "the virtual host names in " + directive
	if from != "" {
		// A line outside the virtual host's own: the main server's, or a
		// file it includes (sitesource.ApacheMain).
		named = "named in " + directive + ", at " + from + ", outside the virtual host's own lines, which Apache applies to it"
	}
	return "", &MigrationError{Step: "source", Detail: unusable.Detail + " It is the file " + named + ", and the certificate file holds no chain of its own, so the certificate is not copied. Put the chain after the certificate in the certificate file on the old server, then try again.", Output: unusable.Output}
}

// maxBundleCertificates is the most certificates the certificate step
// reads from a CA bundle (pemCertificates).
const maxBundleCertificates = 16

// serverChainFile reads a chain or CA file as serverTLSFile reads a
// certificate file, and keeps its certificates.
func (s *store) serverChainFile(ctx context.Context, m migrationRecord, file string) (string, error) {
	out, err := s.serverTLSFile(ctx, m, file)
	if err != nil {
		return "", err
	}
	defer clear(out)
	blocks := certificateBlocks(out)
	switch {
	case len(blocks) == 0:
		return "", &MigrationError{Step: "source", Detail: installDetail([]byte("The file " + file + " holds no certificate (no CERTIFICATE block)."))}
	case len(blocks) > maxBundleCertificates:
		return "", &MigrationError{Step: "source", Detail: installDetail([]byte("The file " + file + " holds " + strconv.Itoa(len(blocks)) + " certificates, more than the " + strconv.Itoa(maxBundleCertificates) + " of a certificate's chain Sifruno reads: it is a bundle of many authorities."))}
	}
	var bundle bytes.Buffer
	for _, b := range blocks {
		bundle.Write(pem.EncodeToMemory(b))
	}
	return bundle.String(), nil
}

// serverPHPSettings lays the PHP settings a site from another server sets
// outside its root .htaccess over the ones the scan converted from it, in
// the order PHP-FPM applies them (php-src sapi/fpm/fpm, PHP-8.3): the
// site's pool, when a worker starts (fpm_php_apply_defines); nginx's
// PHP_VALUE and then its PHP_ADMIN_VALUE, at the start of each request
// (init_request_info), which site.PHPValue holds together; then the
// document root's .user.ini, which PHP reads later in the request
// (php_request_startup), except for a setting the pool set with a
// php_admin line or nginx handed PHP in PHP_ADMIN_VALUE: both lock it
// (ZEND_INI_SYSTEM), and a .user.ini cannot change it. The .user.ini carries
// only for a site whose PHP reads it (ServerSite.ReadsUserINI): PHP-FPM
// does, mod_php does not. An OpenLiteSpeed site's virtual host lines take
// the pool's place, as LSPHP applies them before its .user.ini (php-src
// sapi/litespeed/lsapi_main.c), and its root .htaccess's PHP lines carry
// nothing: OpenLiteSpeed reads only the rewrite rules of a .htaccess.
// A pool or PHP_VALUE line that made PHP run a file before or after every
// script becomes one of the conversion's warnings, which the plan lists
// for a person to check before cutover; the .user.ini's come from the scan
// already (UserINIWarnings). It returns what the plan lists as not
// carried; the pool's and PHP_VALUE's own are the site's notes already. A
// conversion that is not Native carries nothing, so it is left as it is.
// An Apache site whose PHP was mod_php lays its virtual host's settings
// instead (modPHPSettings). The root .htaccess's php_value and php_flag
// lines are judged first, as the folders' are (sitesource.HtaccessRootPHP):
// they carry only where the old server's Apache read the file, let it hold
// them and applied them through mod_php, so under PHP-FPM, inside an
// <IfModule> for another PHP version's module, or where AllowOverride did
// not let Apache read them, they carry nothing, and the plan says why or
// warns of a website Apache answered with an error; where Sifruno cannot
// tell (the main server's configuration not read, a handler it does not
// know), they carry as written, as they always have, with a note that says
// so. The php_value and php_flag lines of the folders' .htaccess files
// carry for their folders only where mod_php applied them
// (sitesource.HtaccessFolderPHP); the plan names the others and why, and
// warns of a folder the old server's Apache answered with an error
// because it could not read such a line, or because its AllowOverride did
// not let the folder's .htaccess hold one. A .htaccess the old server's
// Apache never read (AllowOverride None) is a warning too
// (sitesource.UnreadHtaccess): its lines did nothing there, and the copy
// applies the ones the move carries. So is one Apache read whose other
// lines its AllowOverride did not let it hold, or no module it loaded
// declares (sitesource.RefusedHtaccess): Apache answered that folder with
// 500, or under Nonfatal skipped the line, and the copy applies the rules
// the move carries from it; it carries them as before.
func serverPHPSettings(conv *htaccess.SiteConversion, scanned htaccess.SiteResult, site sitesource.ServerSite) []sitemodel.Item {
	if !conv.Native {
		return nil
	}
	// An OpenLiteSpeed site's root lines keep their own notes below.
	var rootNotes []sitemodel.Item
	if site.Server != "openlitespeed" {
		rootApplied, notes, rootWarnings := sitesource.HtaccessRootPHP(site, conv.RootLines)
		conv.PHPSettings = htaccess.RootPHPSettings(rootApplied)
		conv.Warnings = append(conv.Warnings, rootWarnings...)
		rootNotes = notes
	}
	applied, folderNotes, folderWarnings := sitesource.HtaccessFolderPHP(site, conv.FolderLines)
	conv.Warnings = append(conv.Warnings, folderWarnings...)
	conv.Warnings = append(conv.Warnings, sitesource.UnreadHtaccess(site, scanned.Files)...)
	conv.Warnings = append(conv.Warnings, sitesource.RefusedHtaccess(site, scanned.Files, conv.RootLines, conv.FolderLines)...)
	if site.Server == "apache" && site.PHPValue.ModPHP {
		return modPHPSettings(conv, scanned, site, rootNotes, applied, folderNotes)
	}
	items := rootNotes
	source := "PHP-FPM pool"
	if site.Server == "openlitespeed" {
		source = "OpenLiteSpeed virtual host"
		for _, p := range conv.PHPSettings {
			items = append(items, sitemodel.Item{Part: "php", Text: "The PHP setting " + p.Name + " in the website's .htaccess is not carried: OpenLiteSpeed does not read PHP settings from .htaccess files, so the line did nothing on the old server.", Where: fmt.Sprintf("%s line %d", settingFile(p), p.Line)})
		}
		conv.PHPSettings = nil
	}
	pool := site.PoolPHP
	conv.Warnings = append(conv.Warnings, pool.Warnings...)
	conv.Warnings = append(conv.Warnings, site.PHPValue.Warnings...)
	conv.Warnings = append(conv.Warnings, site.PHPFolderWarnings...)
	later := [][]htaccess.PHPSetting{pool.Settings, site.PHPValue.Settings}
	ini := scanned.UserINIPHP
	iniSets := len(ini.Settings) > 0 || len(ini.NotCarried) > 0 || len(scanned.UserINIFolders) > 0 || scanned.UserINIFoldersOver > 0
	what, it := userINIWhat(scanned)
	switch {
	case site.ReadsUserINI():
		var read []htaccess.PHPSetting
		for _, s := range ini.Settings {
			if slices.Contains(pool.Locked, s.Name) {
				items = append(items, sitemodel.Item{Part: "php", Text: "The PHP setting " + s.Name + " in the website's .user.ini is not carried: the website's " + source + " on the old server sets it with a php_admin line, which a .user.ini cannot change, so the line did nothing there.", Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
				continue
			}
			if slices.ContainsFunc(site.PHPValue.Settings, func(p htaccess.PHPSetting) bool { return p.Admin && p.Name == s.Name }) {
				items = append(items, sitemodel.Item{Part: "php", Text: "The PHP setting " + s.Name + " in the website's .user.ini is not carried: the old server's nginx hands the website's PHP-FPM that setting in fastcgi_param PHP_ADMIN_VALUE, which a .user.ini cannot change, so the line did nothing there.", Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
				continue
			}
			read = append(read, s)
		}
		later = append(later, read)
		for _, w := range ini.NotCarried {
			text := "A line of the website's .user.ini is not carried: " + w.Reason + "."
			if w.Directive != "" {
				text = "The PHP setting " + clipText(w.Directive, 64) + " in the website's .user.ini is not carried: " + strings.TrimSuffix(w.Reason, ".") + "."
			}
			items = append(items, sitemodel.Item{Part: "php", Text: text, Where: fmt.Sprintf("%s line %d", w.File, w.Line)})
		}
		// The .user.ini files below the document root carry for their own
		// folders, under the same locks; an OpenLiteSpeed site's contexts
		// are laid under them as LSPHP applies both.
		locked := map[string]string{}
		for _, n := range pool.Locked {
			locked[n] = "the website's " + source + " on the old server sets it with a php_admin line, which a .user.ini cannot change, so the line did nothing there"
		}
		for _, p := range site.PHPValue.Settings {
			if p.Admin {
				locked[p.Name] = "the old server's nginx hands the website's PHP-FPM that setting in fastcgi_param PHP_ADMIN_VALUE, which a .user.ini cannot change, so the line did nothing there"
			}
		}
		fr := htaccess.UserINIFolderPHP(scanned.UserINIFolders, scanned.UserINIFoldersOver, locked)
		conv.Warnings = append(conv.Warnings, fr.Warnings...)
		folders, laid := htaccess.LayFolderPHP(site.PHPFolders, fr.Folders, read)
		conv.PHPFolders = folders
		items = append(items, folderItems(fr.Notes)...)
		items = append(items, folderItems(laid)...)
	case iniSets && site.Server == "openlitespeed":
		items = append(items, sitemodel.Item{Part: "php", Text: what + ", but the old server's LSPHP reads " + it + " only when its program's environment sets LSPHP_ENABLE_USER_INI to on, which the website's does not, so the settings did nothing there and are not carried.", Where: ".user.ini"})
	case iniSets:
		items = append(items, sitemodel.Item{Part: "php", Text: what + ", but the old server's configuration names no PHP-FPM for the site, and only PHP-FPM reads " + it + ", so they are not carried. If the site needs them, set them again in the website's PHP settings.", Where: ".user.ini"})
	}
	if !site.ReadsUserINI() {
		folders, notes := htaccess.LayFolderPHP(site.PHPFolders, nil, nil)
		conv.PHPFolders = folders
		items = append(items, folderItems(notes)...)
	}
	conv.PHPSettings = htaccess.MergePHPSettings(conv.PHPSettings, later...)
	return append(items, folderNotes...)
}

// userINIWhat opens a plan note on the .user.ini files a site's PHP did
// not read, the document root's or those below it too, and names them
// again later in the note.
func userINIWhat(scanned htaccess.SiteResult) (what, it string) {
	if len(scanned.UserINIFolders) > 0 || scanned.UserINIFoldersOver > 0 {
		return "The website's .user.ini files (in its document root or folders below it) set PHP settings", "those files"
	}
	return "The website's .user.ini sets PHP settings", "that file"
}

// folderItems are the plan's notes on PHP settings the old server gave
// single folders that do not carry.
func folderItems(notes []htaccess.FolderNote) []sitemodel.Item {
	items := make([]sitemodel.Item, 0, len(notes))
	for _, n := range notes {
		items = append(items, sitemodel.Item{Part: "php", Text: n.Text, Where: n.Where})
	}
	return items
}

// modPHPSettings lays the PHP settings an Apache virtual host sets for a
// site whose PHP was mod_php (sitesource's apacheSite decides that) under
// the ones the scan converted from the root .htaccess: Apache merges the
// root .htaccess over the virtual host, and mod_php takes the .htaccess's
// php_value over the virtual host's php_value but keeps the virtual host's
// php_admin line over it (htaccess.ApachePHPSettings cites php-src). So a
// .htaccess line for a setting the virtual host locked did nothing there
// and is not carried, and the copy's phpIniOverride holds every other one
// over the virtual host's, locked ones as php_admin lines. A php_admin line
// that does not carry still locked its setting. mod_php reads no PHP-FPM
// pool and no .user.ini, so neither carries; the plan says the site's PHP
// was taken to be mod_php, and why: the old server's own Apache
// configuration hands PHP files to it (site.ModPHP, read where Apache
// reads it), or the virtual host alone shows it, which a person can check.
// The virtual host's lines that do not carry are the site's notes already,
// and the root .htaccess's those mod_php did not apply (rootNotes, from
// sitesource.HtaccessRootPHP, which left conv.PHPSettings with the ones it
// did). The folders' settings merge the virtual host's <Directory> lines
// with the lines of the folders' .htaccess files mod_php applied
// (htaccessLines), after the notes on those it did not (htaccessNotes).
func modPHPSettings(conv *htaccess.SiteConversion, scanned htaccess.SiteResult, site sitesource.ServerSite, rootNotes []sitemodel.Item, htaccessLines []htaccess.FolderPHPLine, htaccessNotes []sitemodel.Item) []sitemodel.Item {
	vhost := site.PHPValue
	items := []sitemodel.Item{{Part: "info", Text: "The website's PHP ran in Apache's mod_php on the old server: its virtual host hands PHP files to no other handler, and Apache took the virtual host's PHP lines, which it takes only with a PHP module loaded. So the PHP settings Apache gave it are carried: its virtual host's and those of Apache's main server that held for it, merged as Apache merged them, under the root .htaccess's as mod_php applied them, and no PHP-FPM pool's or .user.ini's. If the old server's own configuration hands PHP to PHP-FPM all the same (Debian's php8.x-fpm.conf enabled beside mod_php does), those lines did nothing there: check the carried PHP settings before cutover.", Where: site.Where}}
	if site.ModPHP != "" {
		items[0].Text = "The website's PHP ran in Apache's mod_php on the old server: the old server's own Apache configuration hands PHP files to it (" + site.ModPHP + "), and the virtual host to no other handler. So the PHP settings Apache gave it are carried: its virtual host's and those of Apache's main server that held for it, merged as Apache merged them, under the root .htaccess's as mod_php applied them, and no PHP-FPM pool's or .user.ini's."
	}
	lockedAt := func(name string) (string, bool) {
		for _, p := range vhost.Settings {
			if p.Admin && p.Name == name {
				return fmt.Sprintf("%s line %d", p.File, p.Line), true
			}
		}
		for _, w := range vhost.AdminNotCarried {
			if w.Directive == name {
				return fmt.Sprintf("%s line %d", w.File, w.Line), true
			}
		}
		return "", false
	}
	items = append(items, rootNotes...)
	var kept []htaccess.PHPSetting
	for _, p := range conv.PHPSettings {
		if where, locked := lockedAt(p.Name); locked {
			items = append(items, sitemodel.Item{Part: "php", Text: "The PHP setting " + p.Name + " in the website's .htaccess is not carried: Apache on the old server sets it for the website with a php_admin line (" + where + "), which a .htaccess line cannot change, so the line did nothing there.", Where: fmt.Sprintf("%s line %d", settingFile(p), p.Line)})
			continue
		}
		kept = append(kept, p)
	}
	conv.Warnings = append(conv.Warnings, vhost.Warnings...)
	conv.PHPSettings = htaccess.MergePHPSettings(vhost.Settings, kept)
	// The PHP settings the old server gave single folders below the
	// document root, over the site's own as the copy carries them.
	lines := append(slices.Clone(site.FolderPHP), htaccessLines...)
	folders, notes, warnings := sitesource.ModPHPFolders(lines, conv.PHPSettings, vhost.AdminNotCarried)
	conv.PHPFolders = folders
	conv.Warnings = append(conv.Warnings, warnings...)
	items = append(items, htaccessNotes...)
	items = append(items, notes...)
	if site.Pool != "" {
		items = append(items, sitemodel.Item{Part: "php", Text: "The PHP-FPM pool " + clipText(site.Pool, 256) + " did not run this website's PHP on the old server, mod_php did, so the pool's PHP settings are not carried.", Where: clipText(site.Pool, 256)})
	}
	if ini := scanned.UserINIPHP; len(ini.Settings) > 0 || len(ini.NotCarried) > 0 || len(scanned.UserINIFolders) > 0 || scanned.UserINIFoldersOver > 0 {
		what, it := userINIWhat(scanned)
		items = append(items, sitemodel.Item{Part: "php", Text: what + ", but the old server ran the website's PHP in Apache's mod_php, which does not read " + it + ", so they did nothing there and are not carried.", Where: ".user.ini"})
	}
	return items
}

// leftOutItems names the .htaccess files an nginx site holds, which the
// copy leaves out, five at most and then how many more.
func leftOutItems(files []string) []sitemodel.Item {
	if len(files) == 0 {
		return nil
	}
	shown := files[:min(len(files), 5)]
	text := "These .htaccess files are left out, as nginx never read them: " + strings.Join(shown, ", ")
	if more := len(files) - len(shown); more > 0 {
		text += " and " + strconv.Itoa(more) + " more"
	}
	return []sitemodel.Item{{Part: "info", Text: installDetail([]byte(text)) + "."}}
}
