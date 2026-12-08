package sitesource

import (
	"bytes"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
)

// Another Linux server, read over the migration's SSH (docs/migration-design.md,
// adapter 3): the broker runs these fixed commands as root there and hands
// their output to the parsers below. Every value put into a command passes
// a strict pattern first, so the old server's root shell sees fixed words
// and plain paths only. The commands name the programs where RHEL-family
// and Debian-family servers keep them (merged /usr): util-linux's runuser,
// coreutils' head, stat and du, cronie's or cron's crontab.
const (
	runuserPath = "/usr/sbin/runuser"
	headPath    = "/usr/bin/head"
	statPath    = "/usr/bin/stat"
	duPath      = "/usr/bin/du"
	crontabPath = "/usr/bin/crontab"
)

// NginxDumpCommand prints nginx's whole configuration as nginx reads it:
// nginx -T tests the configuration and dumps every file it read, each after
// a line "# configuration file NAME:" (nginx.org/en/docs/switches.html). It
// prints nothing on a server without /usr/sbin/nginx. nginx's own messages
// go to its error output, which the broker keeps apart.
const NginxDumpCommand = "if [ -x /usr/sbin/nginx ]; then exec /usr/sbin/nginx -T; fi; exit 0"

// ApacheVhostsCommand lists Apache's virtual hosts with the file and line
// of each (httpd -S, "show the settings as parsed from the config file":
// httpd.apache.org/docs/2.4/programs/httpd.html). Debian-family servers run
// it through apache2ctl, which reads the environment apache2 needs. It
// prints nothing on a server with neither.
const ApacheVhostsCommand = "if [ -x /usr/sbin/httpd ]; then exec /usr/sbin/httpd -S 2>&1; elif [ -x /usr/sbin/apache2ctl ]; then exec /usr/sbin/apache2ctl -S 2>&1; fi; exit 0"

// FPMPoolsCommand prints, after a line "== FILE", each PHP-FPM pool file's
// section, prefix, listen and PHP setting lines (php_value, php_flag,
// php_admin_value and php_admin_flag), each after its line number
// ("12:listen = /run/php-fpm/www.sock"). It reads the distributions'
// folders and the hosting panels' own:
//
//   - RHEL's /etc/php-fpm.d, Debian's /etc/php/X.Y/fpm/pool.d and Remi's
//     /etc/opt/remi/phpXY/php-fpm.d. HestiaCP writes its pools into
//     Debian's folder, one DOMAIN.conf each (func/domain.sh's
//     prepare_web_backend, github.com/hestiacp/hestiacp), and Plesk the
//     pools of the distribution's own PHP into the distribution's folder
//     (stackoverflow.com/questions/39818999).
//   - Plesk's own PHP builds: one pool per domain in
//     /opt/plesk/php/X.Y/etc/php-fpm.d/DOMAIN.conf, which
//     /opt/plesk/php/X.Y/etc/php-fpm.conf includes
//     (support.plesk.com/hc/en-us/articles/13499258674327,
//     talk.plesk.com/threads/migration-error-with-subscription.361621).
//   - DirectAdmin's CustomBuild PHP: one pool per user in
//     /usr/local/directadmin/data/users/USER/php/php-fpmXY.conf, which
//     /usr/local/phpXY/etc/php-fpm.conf includes with
//     "include=/usr/local/directadmin/data/users/*/php/php-fpmXY.conf"
//     (forum.directadmin.com/threads/error-in-php-fpm-conf-70.52984,
//     docs.directadmin.com/webservices/php/php-fpm.html). That folder
//     may belong to the user
//     (forum.directadmin.com/threads/multi-php-selection-all-on-php-fpm.60600),
//     so a file there that is a link is skipped: root would read whatever
//     the user pointed it at. A user who swaps the file for a link between
//     the test and grep wins only a pool named for that user, as
//     ParseFPMPools keeps no other from that folder.
const FPMPoolsCommand = `for f in /etc/php-fpm.d/*.conf /etc/php/*/fpm/pool.d/*.conf /etc/opt/remi/php*/php-fpm.d/*.conf /opt/plesk/php/*/etc/php-fpm.d/*.conf /usr/local/directadmin/data/users/*/php/php-fpm[0-9][0-9].conf; do [ -f "$f" ] || continue; case "$f" in /usr/local/directadmin/*) [ -L "$f" ] && continue;; esac; printf '== %s\n' "$f"; /usr/bin/grep -nE '^[[:space:]]*(\[|listen[[:space:]]*=|prefix[[:space:]]*=|php_(admin_)?(value|flag)[[:space:]]*\[)' -- "$f"; done; exit 0`

// FPMVersionsCommand prints each PHP-FPM program's path and the first line
// of its -v: "== /usr/sbin/php-fpm PHP 8.2.13 (fpm-fcgi) ...". Besides the
// distributions' and Remi's programs it runs Plesk's
// /opt/plesk/php/X.Y/sbin/php-fpm ("plesk bin php_handler --list",
// talk.plesk.com/threads/php-version-for-customers.393224) and
// DirectAdmin's /usr/local/phpXY/sbin/php-fpmXY (the php-fpmXY.service
// CustomBuild installs,
// forum.directadmin.com/threads/unknown-lvalue-in-php-fpm-service.68065).
const FPMVersionsCommand = `for b in /usr/sbin/php-fpm /usr/sbin/php-fpm[0-9]* /opt/remi/php[0-9]*/root/usr/sbin/php-fpm /opt/plesk/php/[0-9]*/sbin/php-fpm /usr/local/php[0-9][0-9]/sbin/php-fpm[0-9][0-9]; do [ -x "$b" ] || continue; v=$("$b" -v 2>/dev/null | /usr/bin/head -n 1); printf '== %s %s\n' "$b" "$v"; done; exit 0`

// Bounds of what the commands read.
const (
	maxConfigRead = MaxConfigBytes + 1
	// MaxConfigFiles bounds the Apache files read for one server.
	MaxConfigFiles = 64
	maxTLSRead     = 64 << 10
	maxNginxFiles  = 500
)

// ErrServer means an answer from the old server is not in the form the
// command prints.
var ErrServer = errors.New("the old server's answer could not be read")

var (
	// safePath is an absolute path of plain characters: no space, quote,
	// $, backslash or anything else the old server's shell reads.
	safePath = regexp.MustCompile(`^(/[A-Za-z0-9._@+-]+)+$`)
	// apacheConfigDirs are where Apache configuration is read from: the
	// distributions' own folders, and DirectAdmin's per-user files. Plesk
	// needs no folder of its own: Apache includes each domain's virtual
	// host as /etc/httpd/conf/plesk.conf.d/vhosts/DOMAIN.conf
	// (/etc/apache2/plesk.conf.d/vhosts/ on Debian), a link to
	// /var/www/vhosts/system/DOMAIN/conf/last_httpd.conf
	// (docs.plesk.com/en-US/obsidian/administrator-guide/web-servers/apache-and-nginx-web-servers-linux/plesk-for-linux-apache-and-nginx-configuration-files.68678/),
	// and httpd -S names the file by the link, as Apache opened it
	// ("port 7081 namevhost domain.tld
	// (/etc/httpd/conf/plesk.conf.d/vhosts/domain.tld.conf:10)",
	// talk.plesk.com/threads/lets-encrypt-extension.336954/page-8). So no
	// folder below /var/www, where the websites' own files are, is read
	// as configuration.
	apacheConfigDirs = []string{"/etc/httpd/", "/etc/apache2/", "/usr/local/directadmin/data/users/", "/usr/local/apache/conf/"}
	// webRoots are where a document root may be: a site's files, never a
	// system folder the copy would hand to a tenant.
	webRoots = []string{"/var/www/", "/srv/", "/home/", "/usr/share/nginx/html"}
	// tlsDirs are where a certificate or key may be read from, at any
	// depth: the distributions' and the web servers' own folders.
	tlsDirs = []string{"/etc/letsencrypt/", "/etc/pki/", "/etc/ssl/", "/etc/httpd/", "/etc/nginx/", "/etc/apache2/"}
	// pleskTLSDirs are Plesk's certificate folder, var/certificates below
	// its product folder: /usr/local/psa on RHEL-family servers
	// (talk.plesk.com/threads/ssl-certificate-files-location.336076),
	// /opt/psa on Debian-family ones
	// (talk.plesk.com/threads/error-when-removing-ssl-cert.339837/post-810902).
	// Plesk keeps each certificate there as one file with a generated name
	// (cert-XXXXXX, scfXXXXXX) holding its private key, the certificate and
	// the CA's certificates, which its nginx template names in both
	// ssl_certificate and ssl_certificate_key (nginxDomainVirtualHost.php
	// as gist.github.com/tzkmx/d3922b0c2feeac1fe8d7249ac0b5e3ae copies it;
	// the generated lines in the first thread above) and its Apache
	// virtual host in SSLCertificateFile alone. The folder is root's, mode
	// 755, and its files root's, mode 400 (the ls -l in the second thread),
	// so no website's user can change what is there. Only a file directly
	// in it is read.
	pleskTLSDirs = []string{"/usr/local/psa/var/certificates/", "/opt/psa/var/certificates/"}
	// daTLSFile is a file DirectAdmin keeps a user's domain's certificate
	// in: DOMAIN.cert, DOMAIN.key, DOMAIN.cacert and DOMAIN.cert.combined
	// (the certificate followed by DOMAIN.cacert), which its templates name
	// in Apache's SSLCertificateFile (DOMAIN.cert.combined, or DOMAIN.cert
	// when there is none), SSLCertificateKeyFile and SSLCACertificateFile (a
	// generated httpd.conf, forum.directadmin.com/goto/post?id=306996) and in
	// nginx's ssl_certificate and ssl_certificate_key (a generated
	// nginx.conf,
	// forum.directadmin.com/threads/ssl-not-working-with-my-setup-apache-nginx.56825).
	// DirectAdmin's documentation also names DOMAIN.ca and DOMAIN.combined
	// (docs.directadmin.com/webservices/ssl/service-ssls-and-le.html). The
	// domains folder is diradmin's, mode 711, and a key in it diradmin's
	// with the group access, mode 640 (the getfacl output in
	// forum.directadmin.com/goto/post?id=367090): the website's user owns
	// neither, so root reads them as it reads /etc/letsencrypt. Only a file
	// directly in a user's domains folder is read.
	daTLSFile = regexp.MustCompile(`^/usr/local/directadmin/data/users/[a-z_][a-z0-9_-]{0,31}/domains/[a-z0-9][a-z0-9.-]*\.(?:cert|key|cacert|ca|combined|cert\.combined)$`)
	// hestiaTLSFile is a file HestiaCP's web templates name for a domain of
	// USER: /home/USER/conf/web/DOMAIN/ssl/DOMAIN.crt, .key, .pem (the
	// certificate and the CA's, which nginx's ssl_certificate names) and
	// .ca (prepare_web_domain_values in func/domain.sh,
	// github.com/hestiacp/hestiacp). Root never reads it there: see
	// TLSRead.
	hestiaTLSFile = regexp.MustCompile(`^/home/([a-z_][a-z0-9_-]{0,31})/conf/web/([^/]+)/ssl/([^/]+)\.(crt|key|pem|ca)$`)
	// vestaTLSFile is a file VestaCP's web templates name for a domain of
	// USER, in the older layout HestiaCP forked:
	// /home/USER/conf/web/ssl.DOMAIN.crt, .key, .pem (the certificate and
	// the CA's) and .ca (prepare_web_domain_values in func/domain.sh,
	// github.com/serghey-rodin/vesta). Its nginx templates name the .pem
	// in ssl_certificate and the .key in ssl_certificate_key
	// (install/rhel/7/templates/web/nginx/default.stpl), its Apache
	// templates the .crt, the .key and, in SSLCertificateChainFile, the .ca
	// (install/rhel/7/templates/web/httpd/basedir.stpl,
	// install/debian/9/templates/web/apache2/default.stpl). The name holds
	// the domain once, after "ssl.", and no folder names it again. Root
	// never reads it there: see TLSRead.
	vestaTLSFile = regexp.MustCompile(`^/home/([a-z_][a-z0-9_-]{0,31})/conf/web/ssl\.([^/]+)\.(crt|key|pem|ca)$`)
	// systemUser is a Linux user name as useradd takes it on both
	// families: www-data has a dash.
	systemUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

// cleanPath reports an absolute path of plain characters, with no empty,
// "." or ".." part.
func cleanPath(p string) bool {
	if len(p) > 4096 || !safePath.MatchString(p) || path.Clean(p) != p {
		return false
	}
	for _, part := range strings.Split(p[1:], "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func under(p string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasSuffix(d, "/") {
			if strings.HasPrefix(p, d) && len(p) > len(d) {
				return true
			}
		} else if p == d {
			return true
		}
	}
	return false
}

// ValidDocRoot reports a document root the copy may read: a plain path
// below /var/www, /srv or /home, or nginx's own /usr/share/nginx/html. A
// site whose files are elsewhere (/, /etc, /root) is refused: its copy
// would hand system files to the moved site.
func ValidDocRoot(p string) bool { return cleanPath(p) && under(p, webRoots) }

// ValidSystemUser reports a Linux user name a command may name.
func ValidSystemUser(name string) bool { return systemUser.MatchString(name) }

// ConfigFileCommand reads one Apache configuration file httpd -S named,
// at most 1 MiB and a byte (so a larger one is seen as larger), from the
// configuration folders only.
func ConfigFileCommand(file string) (string, error) {
	if !cleanPath(file) || !under(file, apacheConfigDirs) {
		return "", ErrServer
	}
	return headPath + " -c " + strconv.Itoa(maxConfigRead) + " -- " + file, nil
}

// StatCommand prints, for every folder on the document root's path and
// the root itself, its path, what it is, its owner's name and number and
// its mode: "/var/www/blog|directory|apache|48|755". stat does not follow
// the link it is asked about, so a folder on the path that is a link says
// "symbolic link" (ParsePath refuses it).
func StatCommand(root string) (string, error) {
	if !ValidDocRoot(root) {
		return "", ErrServer
	}
	return statPath + " -c '%n|%F|%U|%u|%a' -- " + strings.Join(pathFolders(root), " "), nil
}

// pathFolders are the folders a path goes through, from the first below /
// to the path itself.
func pathFolders(p string) []string {
	var out []string
	for i := 1; i <= len(p); i++ {
		if i == len(p) || p[i] == '/' {
			out = append(out, p[:i])
		}
	}
	return out
}

// RootTreeCommand prints the first entry below a root-owned document root
// that someone other than root could change: owned by another user, or a
// folder others or the group may write. find -P never follows a link.
func RootTreeCommand(root string) (string, error) {
	if !ValidDocRoot(root) {
		return "", ErrServer
	}
	return "/usr/bin/find -P " + root + ` -xdev \( ! -uid 0 -o -type d \( -perm -0002 -o -perm -0020 \) \) -print -quit`, nil
}

// DiskCommand prints the MiB the document root holds on its own
// filesystem.
func DiskCommand(root string) (string, error) {
	if !ValidDocRoot(root) {
		return "", ErrServer
	}
	return duPath + " -s -m -x -- " + root, nil
}

// asOwner runs a command as the files' owner, never as root unless root
// owns them: what a tenant swaps in (a link to /root) then gives only what
// the owner may read itself. runuser -u runs the program directly, not
// through the owner's shell, so a nologin shell does not stop it.
func asOwner(owner Owner, command string) (string, bool) {
	if owner.UID == 0 {
		return command, owner.Name == "root"
	}
	if owner.UID < 0 || owner.Name == "root" || !ValidSystemUser(owner.Name) {
		return "", false
	}
	return runuserPath + " -u " + owner.Name + " -- " + command, true
}

// WPConfigCommand reads the document root's wp-config.php as its owner, at
// most 256 KiB and a byte.
func WPConfigCommand(root string, owner Owner) (string, error) {
	if !ValidDocRoot(root) {
		return "", ErrServer
	}
	command, ok := asOwner(owner, headPath+" -c "+strconv.Itoa(maxWPConfig+1)+" -- "+root+"/wp-config.php")
	if !ok {
		return "", ErrServer
	}
	return command, nil
}

// CrontabCommand prints the owner's crontab (crontab -l -u). Root's is the
// server's own and is never read for a site.
func CrontabCommand(owner Owner) (string, error) {
	if owner.UID <= 0 || !ValidSystemUser(owner.Name) {
		return "", ErrServer
	}
	return crontabPath + " -l -u " + owner.Name, nil
}

// inFolder reports a path directly in one of dirs, each ending in "/".
func inFolder(p string, dirs []string) bool {
	for _, d := range dirs {
		if rest, ok := strings.CutPrefix(p, d); ok && rest != "" && !strings.Contains(rest, "/") {
			return true
		}
	}
	return false
}

// hestiaData is where HestiaCP keeps its users' data, its own copy of
// their certificates among it: $HESTIA/data/users/USER, $HESTIA being
// /usr/local/hestia (USER_DATA in func/main.sh, HESTIA in
// install/hst-install-debian.sh, github.com/hestiacp/hestiacp).
const hestiaData = "/usr/local/hestia/data/users/"

// vestaData is where VestaCP keeps its users' data, its own copy of their
// certificates among it: $VESTA/data/users/USER, $VESTA being
// /usr/local/vesta (USER_DATA in func/main.sh, VESTA in
// install/vst-install-rhel.sh and install/vst-install-debian.sh,
// github.com/serghey-rodin/vesta).
const vestaData = "/usr/local/vesta/data/users/"

// TLSRead names the file root reads for a certificate or key file a
// virtual host or server block names, and whether TLSPathCommand's answer
// must pass ParseTLSPath before it is read. A file in the certificate
// folders (tlsDirs), or directly in Plesk's or in a DirectAdmin user's
// (pleskTLSDirs, daTLSFile), is read as it is. Any other file is
// ErrServer.
//
// HestiaCP's file below a home is read from HestiaCP's own copy instead,
// once that copy's path is checked. Root's head follows links, and the
// home is the user's own (rebuild_user_conf in func/rebuild.sh chowns
// $HOMEDIR/$user to the user), so the user may rename conf and put a
// folder of links in its place: root would then read whatever they point
// at, another user's key or /etc/shadow. conf is root's and made immutable
// with chattr +i, but only where the filesystem allows it (bin/v-add-user
// discards chattr's error), and stat does not show the flag, so the folders
// on that path cannot be shown to be root's alone, the rule ParsePath
// holds a document root to. Nor can the file be read as the user, as
// WPConfigCommand reads wp-config.php: HestiaCP copies it there as root
// (cp -f, from a file of mode 660), so it is root's and its user may not
// read it. HestiaCP writes each certificate first to
// $HESTIA/data/users/USER/ssl/DOMAIN.EXT and copies it from there to the
// home, when the certificate is added (bin/v-add-web-domain-ssl) and
// again whenever the domain's configuration is rebuilt
// (rebuild_web_domain_conf in func/rebuild.sh). Root makes every folder
// on that path and owns it: data/users is mode 750
// (install/hst-install-debian.sh), USER and ssl mode 770 (bin/v-add-user),
// the files mode 660. So that copy is read, after TLSPathCommand shows
// that the folders on its way and the file are root's, no link, and
// written by root alone.
//
// VestaCP's file below a home (vestaTLSFile) is read from VestaCP's own
// copy, for the same reasons, as VestaCP's source shows them alike
// (github.com/serghey-rodin/vesta): the home is the user's (useradd -m in
// bin/v-add-user; rebuild_user_conf in func/rebuild.sh chowns it to the
// user), conf is root's and made immutable with chattr +i, whose failure
// bin/v-add-user does not check, and the file is a copy root makes (cp
// -f). VestaCP writes each certificate first to
// $VESTA/data/users/USER/ssl/DOMAIN.EXT and copies it from there to the
// home as ssl.DOMAIN.EXT, when the certificate is added
// (bin/v-add-web-domain-ssl) or changed (bin/v-change-web-domain-sslcert)
// and whenever the domain's configuration is rebuilt
// (rebuild_web_domain_conf in func/rebuild.sh). Root makes every folder on
// that path: data/users mode 750 (install/vst-install-rhel.sh,
// install/vst-install-debian.sh), USER and ssl mode 770 (bin/v-add-user),
// the files mode 660 (bin/v-add-web-domain-ssl). A domain VestaCP keeps
// in Unicode (v-add-web-domain-ssl puts it through idn -u) is refused, as
// cleanPath takes plain characters only.
//
// HestiaCP named the same home files before 1.0.1, with its copy below
// /usr/local/hestia (func/domain.sh and bin/v-add-web-domain-ssl at tag
// 0.9.8-28, github.com/hestiacp/hestiacp). Its 1.0 upgrade moved them to
// conf/web/DOMAIN/ssl: at tag 1.0.1, install/upgrade/versions/1.00.0-190618.sh
// updates the configuration "to support new file structure" and runs
// bin/v-update-web-templates, which rebuilds every user's web domains
// (CHANGELOG.md, 1.0.1: "Re-organised file system structure for domain
// configuration files"). So a block names the older layout on VestaCP, or
// on a HestiaCP pre-release no one upgraded, and that layout is read from
// VestaCP's copy alone. Root never chooses between two copies: each file
// a block names has one read path, so the path TLSPathCommand checks is
// the path TLSFileCommand reads. On a server without /usr/local/vesta,
// stat finds no copy and nothing is read.
func TLSRead(file string) (read string, check bool, err error) {
	if !cleanPath(file) {
		return "", false, ErrServer
	}
	if under(file, tlsDirs) || inFolder(file, pleskTLSDirs) || daTLSFile.MatchString(file) {
		return file, false, nil
	}
	if m := hestiaTLSFile.FindStringSubmatch(file); m != nil {
		if m[2] != m[3] || !ValidSystemUser(m[1]) || !cpsource.ValidDomain(m[2]) {
			return "", false, ErrServer
		}
		return hestiaData + m[1] + "/ssl/" + m[2] + "." + m[4], true, nil
	}
	if m := vestaTLSFile.FindStringSubmatch(file); m != nil && ValidSystemUser(m[1]) && cpsource.ValidDomain(m[2]) {
		return vestaData + m[1] + "/ssl/" + m[2] + "." + m[3], true, nil
	}
	return "", false, ErrServer
}

// TLSCopyPanel names the hosting panel whose own copy read is, for a path
// TLSRead names with check set: "HestiaCP" or "VestaCP". Any other path
// is "". A refusal names the copy by it ("VestaCP's copy ... of ...").
func TLSCopyPanel(read string) string {
	switch {
	case strings.HasPrefix(read, hestiaData):
		return "HestiaCP"
	case strings.HasPrefix(read, vestaData):
		return "VestaCP"
	}
	return ""
}

// TLSFileCommand reads, as root (keys are root's alone), at most
// MaxTLSFile and a byte of the file TLSRead names for a certificate or key
// file a virtual host or server block names.
func TLSFileCommand(file string) (string, error) {
	read, _, err := TLSRead(file)
	if err != nil {
		return "", err
	}
	return headPath + " -c " + strconv.Itoa(maxTLSRead+1) + " -- " + read, nil
}

// TLSPathCommand prints, for a file TLSRead says to check first, every
// folder on the way to the file TLSFileCommand reads and that file, as
// StatCommand prints them but with the group's number before the mode:
// "/usr/local/hestia/data/users/admin/ssl|directory|root|0|0|770". stat
// does not follow the link it is asked about. A file that needs no check
// is ErrServer.
func TLSPathCommand(file string) (string, error) {
	read, check, err := TLSRead(file)
	if err != nil || !check {
		return "", ErrServer
	}
	return statPath + " -c '%n|%F|%U|%u|%g|%a' -- " + strings.Join(pathFolders(read), " "), nil
}

// ParseTLSPath reads TLSPathCommand's answer for file. Each folder on the
// way must be a folder and the file a regular file, none a link, each
// root's and written by nobody else: no write for others, and none for its
// group unless that is root's group. The first part that fails is a
// *PathError naming it; an answer not in the form the command prints is
// ErrServer. Like ParsePath, it judges the modes only.
func ParseTLSPath(out []byte, file string) error {
	read, check, err := TLSRead(file)
	if err != nil || !check {
		return ErrServer
	}
	text, ok := strings.CutSuffix(string(out), "\n")
	parts := pathFolders(read)
	lines := strings.Split(text, "\n")
	if !ok || len(lines) != len(parts) {
		return ErrServer
	}
	var changeable error
	for i, line := range lines {
		f := strings.Split(line, "|")
		if len(f) != 6 || f[0] != parts[i] || !ValidSystemUser(f[2]) {
			return ErrServer
		}
		uid, uidErr := strconv.Atoi(f[3])
		gid, gidErr := strconv.Atoi(f[4])
		mode, modeErr := strconv.ParseInt(f[5], 8, 32)
		if uidErr != nil || gidErr != nil || modeErr != nil || strconv.Itoa(uid) != f[3] || strconv.Itoa(gid) != f[4] ||
			uid < 0 || gid < 0 || uid > 1<<31-2 || gid > 1<<31-2 || (uid == 0) != (f[2] == "root") || mode < 0 || mode > 07777 {
			return ErrServer
		}
		kind := f[1] == "directory"
		if i == len(lines)-1 {
			kind = f[1] == "regular file" || f[1] == "regular empty file"
		}
		if changeable == nil && (!kind || uid != 0 || mode&0002 != 0 || mode&0020 != 0 && gid != 0) {
			changeable = &PathError{Folder: parts[i]}
		}
	}
	return changeable
}

// MaxTLSFile is the largest certificate or key file read.
const MaxTLSFile = maxTLSRead

// ParseNginxDump splits nginx -T's output into the files it names and
// reads each with ParseNginx. Text before the first file line is nginx's
// own and is skipped.
func ParseNginxDump(out []byte) ([]*NginxFile, error) {
	if !utf8.Valid(out) {
		return nil, &ParseError{File: "nginx -T", Reason: "the answer is not plain text"}
	}
	var files []*NginxFile
	name, start := "", -1
	flush := func(end int) error {
		if start < 0 {
			return nil
		}
		if len(files) == maxNginxFiles {
			return &ParseError{File: "nginx -T", Reason: "nginx read more than 500 files"}
		}
		f, err := ParseNginx(name, out[start:end])
		if err != nil {
			return err
		}
		files = append(files, f)
		return nil
	}
	pos := 0
	for pos < len(out) {
		end := bytes.IndexByte(out[pos:], '\n')
		next := len(out)
		if end >= 0 {
			next = pos + end + 1
		}
		line := strings.TrimRight(string(out[pos:next]), "\r\n")
		if rest, ok := strings.CutPrefix(line, "# configuration file "); ok && strings.HasSuffix(rest, ":") {
			if err := flush(pos); err != nil {
				return nil, err
			}
			name, start = strings.TrimSuffix(rest, ":"), next
		}
		pos = next
	}
	if err := flush(len(out)); err != nil {
		return nil, err
	}
	return files, nil
}

// apacheVhostLine is a line of httpd -S that names where a virtual host is:
// "... name (/etc/httpd/conf.d/site.conf:1)".
var apacheVhostLine = regexp.MustCompile(`\((/[^()\s]+):([0-9]{1,7})\)\s*$`)

// ApacheFiles lists, in the order httpd -S names them and each once, the
// files that hold virtual hosts. More than MaxConfigFiles is ErrServer.
func ApacheFiles(out []byte) ([]string, error) {
	var files []string
	for _, line := range strings.Split(string(out), "\n") {
		m := apacheVhostLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		file := m[1]
		if !slicesContains(files, file) {
			if len(files) == MaxConfigFiles {
				return nil, ErrServer
			}
			files = append(files, file)
		}
	}
	return files, nil
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// FPMPool is one pool of a PHP-FPM pool file, its [name] section ("" for
// lines before any): where it listens, the PHP version its folder names
// ("" for RHEL's /etc/php-fpm.d, whose version is /usr/sbin/php-fpm's),
// and its PHP setting lines in the order they stand. Clipped says it had
// more than MaxPoolPHPLines of them, and PHP is not all it sets.
//
// Listen holds each listen value as PHP-FPM opens it: $pool replaced by
// the pool's name, and a socket named relative to the pool's prefix put
// below it, so Plesk's "listen = php-fpm.sock" under "prefix =
// /var/www/vhosts/system/$pool" in pool [example.com] is
// /var/www/vhosts/system/example.com/php-fpm.sock. Prefix is the pool's
// prefix with $pool replaced. A relative socket in a pool without an
// absolute prefix stays as written: PHP-FPM puts it below its global
// prefix, which no pool file names.
type FPMPool struct {
	File    string
	Name    string
	Listen  []string
	Prefix  string
	Version string
	PHP     []htaccess.PoolLine
	Clipped bool
}

// MaxFPMPools bounds the pools read from one server, and MaxPoolPHPLines
// the PHP setting lines read from one pool.
const (
	MaxFPMPools     = 256
	MaxPoolPHPLines = 128
)

// maxPoolPath bounds a prefix or listen value once $pool is replaced in
// it, as cleanPath bounds a path.
const maxPoolPath = 4096

var (
	debianPool = regexp.MustCompile(`^/etc/php/([5-8])\.([0-9])/fpm/pool\.d/`)
	remiPool   = regexp.MustCompile(`^/etc/opt/remi/php([5-8])([0-9])/php-fpm\.d/`)
	pleskPool  = regexp.MustCompile(`^/opt/plesk/php/([5-8])\.([0-9])/etc/php-fpm\.d/`)
	// daPool is a DirectAdmin user's pool file: the user's folder and the
	// version its name carries.
	daPool     = regexp.MustCompile(`^/usr/local/directadmin/data/users/([^/]+)/php/php-fpm([5-8])([0-9])\.conf$`)
	fpmVersion = regexp.MustCompile(`PHP ([5-8])\.([0-9]{1,2})\.`)
	// fpmPrograms name the version in a program's path, for a program
	// whose -v said none: Remi's, Plesk's and DirectAdmin's.
	fpmPrograms = []*regexp.Regexp{
		regexp.MustCompile(`^/opt/remi/php([5-8])([0-9])/`),
		regexp.MustCompile(`^/opt/plesk/php/([5-8])\.([0-9])/sbin/php-fpm$`),
		regexp.MustCompile(`^/usr/local/php([5-8])([0-9])/sbin/php-fpm[0-9]{2}$`),
	}
	// fpmSource is a site's PHP-FPM as ServerSite.PHPSource names it,
	// "php8.2-fpm", or an OpenLiteSpeed site's LSPHP, "lsphp82".
	fpmSource = regexp.MustCompile(`^(?:php([5-9])\.([0-9])-fpm|lsphp([5-8])([0-9]))$`)
)

// ParseFPMPools reads FPMPoolsCommand's answer. PHP-FPM's [global]
// section is no pool, so its lines are left out. A DirectAdmin user's
// file gives only the pool named for that user: DirectAdmin writes one
// "[|USER|]" pool there (its php-fpm.conf template, quoted in
// forum.directadmin.com/threads/php-setting-override-working-or-not.66772),
// so any other section, or a line before the first, would be a user's file
// speaking for another pool.
func ParseFPMPools(out []byte) []FPMPool {
	var pools []FPMPool
	var cur *FPMPool // the pool the lines read now belong to; nil past the bound or in [global]
	file, version, owner := "", "", ""
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if f, ok := strings.CutPrefix(line, "== "); ok {
			file, version, owner = f, "", ""
			if m := debianPool.FindStringSubmatch(file); m != nil {
				version = m[1] + "." + m[2]
			} else if m := remiPool.FindStringSubmatch(file); m != nil {
				version = m[1] + "." + m[2]
			} else if m := pleskPool.FindStringSubmatch(file); m != nil {
				version = m[1] + "." + m[2]
			} else if m := daPool.FindStringSubmatch(file); m != nil {
				owner, version = m[1], m[2]+"."+m[3]
			}
			cur = nil
			if owner == "" && len(pools) < MaxFPMPools {
				pools = append(pools, FPMPool{File: file, Version: version})
				cur = &pools[len(pools)-1]
			}
			continue
		}
		if file == "" {
			continue
		}
		at, text := numbered(line)
		if section, ok := strings.CutPrefix(text, "["); ok {
			name, _, _ := strings.Cut(section, "]")
			name = strings.TrimSpace(name)
			// cur is the last pool read, and an empty one before any
			// section is the file's first: it takes this section's name.
			empty := cur != nil && cur.File == file && cur.Name == "" && len(cur.Listen) == 0 && cur.Prefix == "" && len(cur.PHP) == 0
			switch {
			case name == "global" || owner != "" && name != owner:
				if empty {
					pools = pools[:len(pools)-1]
				}
				cur = nil
			case empty:
				cur.Name = name
			case len(pools) < MaxFPMPools:
				pools = append(pools, FPMPool{File: file, Name: name, Version: version})
				cur = &pools[len(pools)-1]
			default:
				cur = nil
			}
			continue
		}
		if cur == nil {
			continue
		}
		if l, ok := poolPHPLine(at, text); ok {
			if len(cur.PHP) < MaxPoolPHPLines {
				cur.PHP = append(cur.PHP, l)
			} else {
				cur.Clipped = true
			}
			continue
		}
		name, value, ok := strings.Cut(text, "=")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(name) {
		case "listen":
			if value != "" && len(cur.Listen) < 8 {
				cur.Listen = append(cur.Listen, value)
			}
		case "prefix":
			// PHP-FPM keeps a directive's last value.
			cur.Prefix = value
		}
	}
	for i := range pools {
		pools[i].resolveListen()
	}
	return pools
}

// resolveListen puts the pool's listen values as PHP-FPM opens them
// (php-src sapi/fpm/fpm/fpm_conf.c, PHP-8.3): fpm_conf_set_string replaces
// $pool in every value with the pool's name as it reads the line, and
// fpm_conf_process_all_pools puts a unix socket that does not start with
// "/" below the pool's prefix (fpm_evaluate_full_path, which joins them
// with a "/"). A value with a ":" or of digits only is an address or a
// port, not a socket (fpm_sockets_domain_from_address in fpm_sockets.c).
// php-fpm's own pool file says so too: "the variable $pool can be used in
// any directive" and the prefix "only applies on ... 'listen' (unixsocket)"
// (sapi/fpm/www.conf.in).
func (p *FPMPool) resolveListen() {
	p.Prefix = expandPool(p.Prefix, p.Name)
	prefix := strings.HasPrefix(p.Prefix, "/") && !strings.Contains(p.Prefix, "$pool")
	for i, l := range p.Listen {
		l = expandPool(l, p.Name)
		socket := !strings.Contains(l, ":") && strings.Trim(l, "0123456789") != ""
		if socket && prefix && !strings.HasPrefix(l, "/") && len(p.Prefix)+1+len(l) <= maxPoolPath {
			l = path.Join(p.Prefix, l)
		}
		p.Listen[i] = l
	}
}

// expandPool replaces $pool with the pool's name. A value in no named pool
// (PHP-FPM refuses it) or one that would grow past maxPoolPath stays as
// written.
func expandPool(value, name string) string {
	n := strings.Count(value, "$pool")
	if n == 0 || name == "" || len(value)+n*(len(name)-len("$pool")) > maxPoolPath {
		return value
	}
	return strings.ReplaceAll(value, "$pool", name)
}

// numbered splits grep -n's "12:text" into the line number and the text;
// a line without a number keeps it all, as line 0.
func numbered(line string) (int, string) {
	n, text, ok := strings.Cut(line, ":")
	if !ok || n == "" || len(n) > 7 || strings.Trim(n, "0123456789") != "" {
		return 0, line
	}
	at, _ := strconv.Atoi(n)
	return at, strings.TrimSpace(text)
}

// poolPHPLine reads "php_value[name] = value" and the other three PHP
// directives: the name between the brackets as written, and the text
// after "=", which the INI reader reads.
func poolPHPLine(at int, text string) (htaccess.PoolLine, bool) {
	directive, rest, ok := strings.Cut(text, "[")
	directive = strings.TrimSpace(directive)
	if !ok || directive != "php_value" && directive != "php_flag" && directive != "php_admin_value" && directive != "php_admin_flag" {
		return htaccess.PoolLine{}, false
	}
	name, rest, ok := strings.Cut(rest, "]")
	value, isSet := strings.CutPrefix(strings.TrimSpace(rest), "=")
	if !ok || !isSet || len(name) > 128 {
		return htaccess.PoolLine{}, false
	}
	return htaccess.PoolLine{Line: at, Directive: directive, Name: name, Value: value}, true
}

// ParseFPMVersions reads FPMVersionsCommand's answer: each program's PHP
// version ("8.2"), by its path.
func ParseFPMVersions(out []byte) map[string]string {
	versions := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "== ")
		if !ok || len(versions) == 32 {
			continue
		}
		program, banner, _ := strings.Cut(rest, " ")
		if m := fpmVersion.FindStringSubmatch(banner); m != nil {
			versions[program] = m[1] + "." + m[2]
			continue
		}
		for _, re := range fpmPrograms {
			if m := re.FindStringSubmatch(program); m != nil {
				versions[program] = m[1] + "." + m[2]
				break
			}
		}
	}
	return versions
}

// Owner is who owns a document root on the old server.
type Owner struct {
	Name string
	UID  int
}

// ErrNotFolder means the document root is not a folder (a link, a file, or
// nothing).
var ErrNotFolder = errors.New("the document root is not a folder")

// PathError names a folder on a document root's path that another user
// than the root's owner (or root) could change, so the path could lead
// somewhere else by the time the copy reads it.
type PathError struct{ Folder string }

func (e *PathError) Error() string { return e.Folder + " can be changed by another user" }

// ParsePath reads StatCommand's answer for root. Every folder on the path
// must be a folder, not a link, and be root's without group or other write,
// or belong to the root's own owner: then nobody else can swap a part of
// the path for a link to another user's files or the server's. It returns
// who owns the root.
func ParsePath(out []byte, root string) (Owner, error) {
	text, ok := strings.CutSuffix(string(out), "\n")
	folders := pathFolders(root)
	lines := strings.Split(text, "\n")
	if !ok || len(lines) != len(folders) {
		return Owner{}, ErrServer
	}
	type entry struct {
		owner Owner
		mode  int64
	}
	entries := make([]entry, len(lines))
	for i, line := range lines {
		parts := strings.Split(line, "|")
		if len(parts) != 5 || parts[0] != folders[i] {
			return Owner{}, ErrServer
		}
		if parts[1] != "directory" {
			return Owner{}, ErrNotFolder
		}
		uid, err := strconv.Atoi(parts[3])
		if err != nil || uid < 0 || uid > 1<<31-2 || strconv.Itoa(uid) != parts[3] || !ValidSystemUser(parts[2]) || (uid == 0) != (parts[2] == "root") {
			return Owner{}, ErrServer
		}
		mode, err := strconv.ParseInt(parts[4], 8, 32)
		if err != nil || mode < 0 || mode > 07777 {
			return Owner{}, ErrServer
		}
		entries[i] = entry{Owner{Name: parts[2], UID: uid}, mode}
	}
	owner := entries[len(entries)-1].owner
	for i, e := range entries[:len(entries)-1] {
		rootsOnly := e.owner.UID == 0 && e.mode&0022 == 0
		if !rootsOnly && (owner.UID == 0 || e.owner.UID != owner.UID) {
			return Owner{}, &PathError{Folder: folders[i]}
		}
	}
	return owner, nil
}

// ParseDiskMiB reads DiskCommand's answer: "123\t/var/www/site".
func ParseDiskMiB(out []byte) (int64, error) {
	field, _, ok := strings.Cut(string(out), "\t")
	if !ok {
		return 0, ErrServer
	}
	n, err := strconv.ParseInt(field, 10, 64)
	if err != nil || n < 0 || n > 1<<40 {
		return 0, ErrServer
	}
	return n, nil
}

// PHPVersion maps a source's PHP ("php8.2-fpm", "lsphp82", or "" when
// nothing names it) to a version this server can run the copy with (7.4 to 8.4,
// cpsource.OnList). exact is false when they differ: older than 7.4
// becomes 7.4, newer than 8.4 becomes 8.4, unknown becomes 8.3.
func PHPVersion(source string) (version string, exact bool) {
	m := fpmSource.FindStringSubmatch(source)
	if m == nil {
		return cpsource.DefaultPHP, false
	}
	return cpsource.OnList(m[1] + m[3] + "." + m[2] + m[4])
}

// AccountName is the account name a site from another server gets here
// unless the person picks another: its files' owner when that is a
// person's account (a number of 1000 or more, named as accounts here are
// named), else the domain's first label in letters and digits.
func AccountName(owner Owner, domain string) string {
	if owner.UID >= 1000 && owner.Name != "nobody" && cpsource.UserPattern.MatchString(owner.Name) {
		return owner.Name
	}
	label, _, _ := strings.Cut(strings.TrimPrefix(domain, "www."), ".")
	var b strings.Builder
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	name := b.String()
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "site" + name
	}
	if len(name) < 3 {
		name += "site"
	}
	if len(name) > 16 {
		name = name[:16]
	}
	return name
}

// HereName is the name a database or database user from another server
// gets here: the account's own prefix and the old name, with any character
// other than letters, digits and _ made _, unless the old name has the
// prefix already. ok is false when that is longer than max.
func HereName(account, name string, max int) (string, bool) {
	if name == "" || len(name) > 64 || !utf8.ValidString(name) {
		return "", false
	}
	if strings.HasPrefix(name, account+"_") && len(name) > len(account)+1 && cpsource.DatabasePattern.MatchString(name) && len(name) <= max {
		return name, true
	}
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, name)
	out := account + "_" + clean
	if len(out) > max {
		return "", false
	}
	return out, true
}
