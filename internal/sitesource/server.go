package sitesource

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"path"
	"regexp"
	"slices"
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

// ApacheIncludesCommand lists the files Apache reads, in the order it
// opens them: httpd -t -D DUMP_INCLUDES ("show all included configuration
// files" in httpd's usage, server/main.c of github.com/apache/httpd, which
// has it at 2.4.23 and not at 2.4.20). Apache 2.4.58 printed, for a main
// file whose line 14 is "Include conf.d/*.conf", where 10-one.conf has
// "Include sub/x.conf" at its line 2, and whose line 15 is
// "Include conf.d/20-two.conf":
//
//	Included configuration files:
//	  (*) /etc/httpd/conf/httpd.conf
//	    (14) /etc/httpd/conf.d/10-one.conf
//	      (2) /etc/httpd/sub/x.conf
//	    (2) /etc/httpd/conf.d/20-two.conf
//	    (15) /etc/httpd/conf.d/20-two.conf
//
// Each file stands two spaces further in than the file that includes it,
// after the line of that file that does: the last line of an Include
// continued over several lines with a backslash. That line is right for
// the first file of each Include only. Apache keeps one line number for
// the list (ap_include_lineno, set by include_config in server/core.c), so
// a second file of the same pattern carries the line of the last Include
// Apache read before it, here 10-one.conf's line 2 (an IncludeOptional
// that names nothing sets it too); ApacheMain places such files by the
// pattern. A file included twice is named twice, a file included inside a
// <VirtualHost> like any other, a folder's files and its folders' files,
// in name order, below the line that names the folder; the files of an
// Include in a section Apache skipped (an <IfModule> for a module it has
// not loaded) or of an IncludeOptional pattern that names nothing are not
// named. Apache stops at an Include 128 files deep, and a configuration
// error ends the command with an exit status of 1, as it ends httpd -S.
// The command runs Apache as ApacheVhostsCommand does, and prints nothing
// on a server without it; an Apache older than 2.4.23 does not know the
// define and prints no list either. Apache's own messages go to the error
// output, which the broker keeps apart.
const ApacheIncludesCommand = "if [ -x /usr/sbin/httpd ]; then exec /usr/sbin/httpd -t -D DUMP_INCLUDES; elif [ -x /usr/sbin/apache2ctl ]; then exec /usr/sbin/apache2ctl -t -D DUMP_INCLUDES; fi; exit 0"

// ApacheModulesCommand lists the modules Apache loads: httpd -M, which is
// -t -D DUMP_MODULES (httpd.apache.org/docs/2.4/programs/httpd.html).
// Once Apache has read its whole configuration, mod_so's
// dump_loaded_modules (modules/core/mod_so.c of github.com/apache/httpd,
// 2.4.x) prints "Loaded Modules:", then each module built into httpd as
// " NAME (static)" and each a LoadModule line loaded as " NAME (shared)",
// NAME being the name that LoadModule line gave it. Apache 2.4.58 on
// Ubuntu 24.04 with libapache2-mod-php8.3 printed " php_module (shared)"
// among its 28 modules. A configuration error ends the command with an
// exit status of 1 and no list, as it ends httpd -S. The command runs
// Apache as ApacheVhostsCommand does, and prints nothing on a server
// without it; Apache's own messages go to the error output, which the
// broker keeps apart.
const ApacheModulesCommand = "if [ -x /usr/sbin/httpd ]; then exec /usr/sbin/httpd -M; elif [ -x /usr/sbin/apache2ctl ]; then exec /usr/sbin/apache2ctl -M; fi; exit 0"

// FPMPoolsCommand prints the PHP-FPM pools' section, prefix, listen, PHP
// setting (php_value, php_flag, php_admin_value and php_admin_flag) and
// include lines, each after its line number
// ("12:listen = /run/php-fpm/www.sock"), from the files each PHP-FPM
// reads, in the order it reads them.
//
// PHP-FPM reads its main configuration and, at each include line, every
// file the line's glob(3) pattern names before the next line
// (fpm_conf_load_ini_file and fpm_conf_ini_parser_include in php-src
// sapi/fpm/fpm/fpm_conf.c, PHP-8.3):
//
//   - include may stand anywhere: in [global], in a pool's section, and in
//     an included file ("This directive can be used everywhere in the
//     file", sapi/fpm/php-fpm.conf.in).
//   - glob runs with GLOB_ERR | GLOB_MARK and without GLOB_NOSORT, so the
//     names come sorted, and a folder (marked with a "/") is skipped. PHP
//     sets only LC_CTYPE (zend_reset_lc_ctype_locale in main.c), so the
//     sort is C's, byte by byte. A pattern that names nothing is a warning
//     only.
//   - a name that does not start with "/" is put below the -p prefix, or
//     else below the folder PHP was built for (PHP_PREFIX):
//     fpm_evaluate_full_path, called with no pool.
//   - a sixth file deep stops PHP-FPM ("failed to include more than 5
//     files recursively"), so a running PHP-FPM read at most five deep.
//   - the pool lines go to one current pool, which neither an included
//     file nor the return from it resets: a line before an included file's
//     first section belongs to the pool open at the include line, and a
//     line after the include line to the last section the included files
//     opened. A section named like an earlier pool, in any case, brings
//     that pool back (fpm_conf_ini_parser_section, strcasecmp), and
//     [global] leaves every pool. PHP-FPM 8.3.6 showed both, in php-fpm
//     -tt and in requests: with [a] including a file that sets
//     upload_max_filesize before opening [b], a got that setting, and a
//     php_admin_value line after the include line set b's and locked it.
//
// The main configurations, where the distributions and panels keep them
// and what they include as installed:
//
//   - RHEL: /etc/php-fpm.conf, "include=/etc/php-fpm.d/*.conf" after
//     [global] (php-fpm.conf in src.fedoraproject.org/rpms/php), PHP built
//     for /usr (%configure in php.spec), started without -p
//     (php-fpm.service: "/usr/sbin/php-fpm --nodaemonize").
//   - Debian and Ubuntu: /etc/php/X.Y/fpm/php-fpm.conf,
//     "include=/etc/php/X.Y/fpm/pool.d/*.conf" (debian/rules.d/prepare-fpm-pools.mk
//     and debian/patches/0012-fpm-config.patch, salsa.debian.org/php-team/php),
//     PHP built for /usr, started with --fpm-config and without -p
//     (debian/php-fpm.service). HestiaCP writes its pools into pool.d,
//     one DOMAIN.conf each (func/domain.sh's prepare_web_backend,
//     github.com/hestiacp/hestiacp), and Plesk the pools of the
//     distribution's own PHP into the distribution's folder
//     (stackoverflow.com/questions/39818999).
//   - Remi's collections: /etc/opt/remi/phpXY/php-fpm.conf, Fedora's file
//     with /etc made the collection's folder, so
//     "include=/etc/opt/remi/phpXY/php-fpm.d/*.conf"; PHP built for
//     /opt/remi/phpXY/root/usr, started without -p (php.spec and
//     php-fpm.service, git.remirepo.net/cgit/rpms/scl-php83/php.git).
//   - Plesk's own PHP builds: /opt/plesk/php/X.Y/etc/php-fpm.conf, with
//     "include=/opt/plesk/php/X.Y/etc/php-fpm.d/*.conf", one pool per
//     domain (the file as Plesk's staff printed it in
//     talk.plesk.com/threads/customize-global-section-of-system-domain-etc-php-fpm-conf.364493;
//     support.plesk.com/hc/en-us/articles/13499258674327,
//     talk.plesk.com/threads/migration-error-with-subscription.361621).
//     Its program is /opt/plesk/php/X.Y/sbin/php-fpm, so PHP was built for
//     /opt/plesk/php/X.Y, whose etc is the default configuration folder.
//   - Plesk's dedicated PHP-FPM, the "Dedicated FPM application" among a
//     domain's PHP handlers
//     (docs.plesk.com/en/administrator-documentation/website-management/web-hosting/php-management/choosing-the-php-handler/):
//     a PHP-FPM of the domain's own, which reads
//     /var/www/vhosts/system/DOMAIN/etc/php-fpm.conf instead of the file
//     above. Its unit, plesk-phpXY-fpm_DOMAIN_N.service, runs
//     "/opt/plesk/php/X.Y/sbin/php-fpm -c
//     /var/www/vhosts/system/DOMAIN/etc/php.ini --fpm-config
//     /var/www/vhosts/system/DOMAIN/etc/php-fpm.conf --nodaemonize"
//     (talk.plesk.com/threads/is-there-a-way-to-restart-reset-opcache-periodically-or-invalidate-not-accessed-files-dedicated-fpm-handler.363837),
//     and ps names its master "php-fpm: master process
//     (/var/www/vhosts/system/DOMAIN/etc/php-fpm.conf)" and its pool
//     "php-fpm: pool DOMAIN"
//     (talk.plesk.com/threads/opcache-preloading.370363). So PHP was built
//     for /opt/plesk/php/X.Y here too, started without -p, but the file's
//     path does not say which X.Y. Plesk generates the file: [global] with
//     error_log and log_level, then one pool named for the domain with
//     "prefix = /var/www/vhosts/system/$pool", "listen = php-fpm.sock" and
//     the domain's php_value lines, and no include line, as Plesk's staff
//     printed it from Plesk Obsidian 18.0.69
//     (talk.plesk.com/threads/plesk-does-not-generate-the-dedicated-phpfpm8-1-pool-serverd-by-nginx-it-fails-silently-leaving-a-broken-stack-behind.377920)
//     and a user from 18.0.42 (the thread above). Its header sends changes
//     to the panel's PHP settings or to the [php-fpm-pool-settings]
//     section of /var/www/vhosts/system/DOMAIN/conf/php.ini, and Plesk's
//     staff say the same ("Plesk allows changing only settings specified
//     under [php-fpm-pool-settings] section for both shared and dedicated
//     php-fpm pools",
//     talk.plesk.com/threads/customize-global-section-of-php-fpm-conf-in-php-fpm-dedicated-mode.364621);
//     Plesk writes them into the pool's generated file (php_settings -u
//     does so for a shared pool's,
//     talk.plesk.com/threads/access-system-environment-variables-with-php-fpm.360423,
//     and the same for this file is inferred). So the file holds what Plesk
//     last wrote for the pool, which PHP-FPM runs from its last start or
//     reload; conf/php.ini is not among the files the unit above hands
//     PHP-FPM. Plesk's table of a domain's system folders gives
//     /var/www/vhosts/system/DOMAIN to root with group psaserv and its etc
//     to root alone, mode 755
//     (docs.plesk.com/en/for-hosters-and-providers/advanced-admin-linux/virtual-hosts-configuration/website-directory-structure/virtual-host-structure-linux/),
//     and the ls -la in the 18.0.69 thread shows the same owners and
//     php-fpm.conf root's, mode 644: the website's user, the pool's, owns none
//     of them. The unit file is in the folder systemd reads the packages'
//     units from: /lib/systemd/system on Debian and Ubuntu, root's, mode 644
//     (the ls -l in the opcache thread above shows
//     plesk-php73-fpm_DOMAIN.COM_144.service there with its ExecStart), and
//     /usr/lib/systemd/system on CentOS
//     (talk.plesk.com/threads/the-new-function-dedicated-fpm-application-served-by-apache.362526
//     lists plesk-php74-fpm_domain.com_0.service there), which is the same
//     folder where /lib is a link to usr/lib. The number after the domain is
//     Plesk's own (plesk-php83-fpm_domain.tld_370 in
//     talk.plesk.com/threads/restarting-dedicated-php-fpm-for-all-the-domains.385306).
//     A unit of the same name in /etc/systemd/system overrides it
//     (systemd.unit(5), "Unit File Load Path"). So the X.Y its ExecStart line
//     runs is the domain's PHP version, which the command reads below. The
//     drop-in folders beside a unit are not read (Plesk's shared units' hold
//     limit_nofile.conf and respawn.conf, as their status in
//     talk.plesk.com/threads/php-fpm-service-failed.373593 shows; what a
//     domain's unit's hold is not confirmed), so an ExecStart one of them
//     would set is not seen. The php.ini the unit names with -c is not read
//     either. Plesk copies the PHP handler's php.ini to it when it makes the
//     domain and applies the service plan's and the domain's settings to it
//     (talk.plesk.com/threads/where-is-the-default-php-ini.321522): it
//     "contains merged settings from different sources, including /etc/php.ini
//     (or corresponding global config ...), database values for the
//     corresponding domain, service plan and etc."
//     (talk.plesk.com/threads/how-can-i-hide-php-version-in-http-headers.339622),
//     and the one printed in
//     talk.plesk.com/threads/error-loading-php-info.355671 is a whole php.ini,
//     one directive per line in name order, with the domain's open_basedir
//     among the server's values. Beside the 18.0.69 php-fpm.conf above it is
//     2763 bytes, while that pool's php_value lines carry the domain's
//     settings ("; php.ini custom configuration directives"). PHP-FPM 8.3.6,
//     started as the unit starts it with a php.ini and a pool of those shapes,
//     applied a setting only in php.ini, took a pool's php_value over
//     php.ini's, and took and locked a pool's php_admin_value over it (the
//     live check in this change's commit message). So the domain's own lines
//     in that php.ini cannot be told from the server's defaults, and the site
//     carries the pool's lines only, with a note that names the php.ini
//     (ServerSite.ResolvePHP).
//   - DirectAdmin's CustomBuild PHP: /usr/local/phpXY/etc/php-fpm.conf,
//     which includes one pool per user with
//     "include=/usr/local/directadmin/data/users/*/php/php-fpmXY.conf"
//     (forum.directadmin.com/threads/error-in-php-fpm-conf-70.52984,
//     docs.directadmin.com/webservices/php/php-fpm.html); its program is
//     /usr/local/phpXY/sbin/php-fpmXY, so PHP was built for
//     /usr/local/phpXY. A user's folder may belong to the user
//     (forum.directadmin.com/threads/multi-php-selection-all-on-php-fpm.60600).
//
// The command reads each main configuration that is there as PHP-FPM
// does: it prints "=> FILE", the file's lines, and at each include line
// the files it names, each the same way, then "<=". So the answer nests as
// PHP-FPM read the files, and ParseFPMPools follows its current pool
// through them. The include lines are the only text read from the files
// that the shell does more with than print, and only once it has checked
// them:
//
//   - the value (after "=", up to a ";" comment, without spaces around it
//     or one pair of quotes) must be made of letters, digits and the
//     characters . _ / @ + - * ? only, with no part that starts with "."
//     and no "//". The shell then expands it unquoted, which does field
//     splitting (on new lines, which it cannot hold) and pathname
//     expansion and nothing else: no $, quote, backquote, bracket, brace,
//     space or backslash reaches it.
//   - a relative value is put below the main configuration's PHP_PREFIX,
//     as above, and the value must then be below a folder only root writes
//     on such servers: /etc, /opt/plesk/php or /usr/local/phpXY, or be
//     DirectAdmin's users' php-fpmXY.conf files. In the files a Plesk
//     domain's own PHP-FPM reads, whose PHP_PREFIX is
//     /opt/plesk/php/X.Y for an X.Y no path names, a relative value is not
//     followed ("!! prefix").
//   - each file it names must be a regular file named in plain characters.
//     In DirectAdmin's users' folders it must be USER/php/php-fpmXY.conf
//     itself, and not a link: root would read whatever the user pointed it
//     at. A user who swaps the file for a link between the test and grep
//     wins only a pool named for that user, as ParseFPMPools keeps no
//     other from that folder. An include line in such a file, which its
//     user may write, is never followed.
//   - at most five files deep, as PHP-FPM, and MaxFPMFiles files in all,
//     main configurations among them.
//
// A Plesk domain's php-fpm.conf is read as a main configuration of its
// own, after the others, only when DOMAIN is made of letters, digits, "."
// and "-" and does not start with "."; when neither the domain's folder,
// its etc nor the file is a link; and when all three are root's (test -O,
// as the command runs as root), as Plesk lays them out above. Its PHP's
// version is not known from it. Past MaxFPMFiles the command reads no
// further main configuration and prints "!! limit" outside any file;
// ParseFPMPools has no pool to name it on, so a site whose pool was not
// read gets the note of a handler no pool listens at.
//
// After the main configurations the command reads the unit files Plesk
// starts its domains' own PHP-FPMs with: each plesk-php*-fpm_*.service in
// /etc/systemd/system, /usr/lib/systemd/system and /lib/systemd/system
// whose folder, and each folder on its way, is a folder, not a link, and
// root's (so /lib/systemd/system is skipped where /lib is a link, its
// units read through /usr/lib), and that is itself a regular file, not a
// link, root's and named in plain characters. It prints "~> FILE" and the
// file's ExecStart lines, numbered, at most maxUnitExecStart of them,
// and MaxFPMUnits files in all, then "!! limit". The unit's name and the
// ExecStart line are text root wrote; the shell only prints them, and
// ParseFPMPools reads the program, -c and --fpm-config from the line
// (FPMUnit).
//
// An include line that is not followed is followed by "!! WHY" ("!! link
// FILE" for a link), which ParseFPMPools turns into a note on that
// PHP-FPM's pools, naming the line; past maxFPMUnread such lines, the
// last note counts the rest. Nothing else of any file is printed: grep
// prints the lines above, as before.
//
// A pool folder above whose main configuration is not where its
// distribution keeps it is read file by file as before: "== FILE" and its
// lines. ParseFPMPools reads such a file on its own and notes its include
// lines, which it cannot place.
//
// The answer is one fixed command, so the broker runs it as it runs the
// others and reads one answer, with no command built from what the old
// server says. R is the old server's root, empty: a test sets it to a
// folder to run the same command on files it lays out.
const FPMPoolsCommand = `R=; export LC_ALL=C; N=$(printf '\n_'); N=${N%_}; n=0; ` +
	`P='^[[:space:]]*(\[|listen[[:space:]]*=|prefix[[:space:]]*=|php_(admin_)?(value|flag)[[:space:]]*\[|include[[:space:]]*=)'; ` +
	// fpm_read FILE DEPTH PREFIX prints FILE's lines and reads each
	// include where it stands.
	`fpm_read() { printf '=> %s\n' "${1#"$R"}"; IFS=$N; set -f; ` +
	`for l in $(/usr/bin/grep -nE "$P" -- "$1"); do printf '%s\n' "$l"; ` +
	`v=${l#*:}; v=${v#"${v%%[![:space:]]*}"}; case $v in include*) ;; *) continue;; esac; ` +
	`case $1 in "$R"/usr/local/directadmin/*) printf '!! tenant\n'; continue;; esac; ` +
	`[ "$2" -lt 5 ] || { printf '!! depth\n'; continue; }; ` +
	`v=${v#*=}; v=${v%%;*}; v=${v#"${v%%[![:space:]]*}"}; v=${v%"${v##*[![:space:]]}"}; ` +
	`case $v in \"?*\"|\'?*\') v=${v#?}; v=${v%?};; esac; case $v in ''|/*) ;; *) [ -n "$3" ] || { printf '!! prefix\n'; continue; }; v=$3/$v;; esac; ` +
	`case $v in ''|*[!A-Za-z0-9._/@+*?-]*|*/.*|*//*) printf '!! pattern\n'; continue;; esac; ` +
	`case $v in /etc/*|/opt/plesk/php/*|/usr/local/php[0-9][0-9]/*|/usr/local/directadmin/data/users/*/php/php-fpm[0-9][0-9].conf) ;; *) printf '!! outside\n'; continue;; esac; ` +
	`set +f; for m in $R$v; do [ -f "$m" ] || continue; f=${m#"$R"}; ` +
	`case $f in *[!A-Za-z0-9._/@+-]*) printf '!! pattern\n'; continue;; /usr/local/directadmin/data/users/*/*/*/*) printf '!! outside\n'; continue;; ` +
	`/usr/local/directadmin/*) [ -L "$m" ] && { printf '!! link %s\n' "$f"; continue; };; esac; ` +
	`[ $n -lt 1000 ] || { printf '!! limit\n'; break; }; n=$((n+1)); fpm_read "$m" $(($2+1)) "$3"; done; done; printf '<=\n'; }; ` +
	// Each PHP-FPM's main configuration, with the folder PHP was built for,
	// and each Plesk domain's own, whose folder is not known ("").
	`for c in $R/etc/php-fpm.conf $R/etc/php/*/fpm/php-fpm.conf $R/etc/opt/remi/php*/php-fpm.conf $R/opt/plesk/php/*/etc/php-fpm.conf $R/usr/local/php[0-9][0-9]/etc/php-fpm.conf $R/var/www/vhosts/system/*/etc/php-fpm.conf; do ` +
	`[ -f "$c" ] || continue; f=${c#"$R"}; case $f in /etc/opt/remi/*) p=${f%/php-fpm.conf}; p=/opt/remi/${p##*/}/root/usr;; /etc/*) p=/usr;; ` +
	`/var/www/*) p=; d=${c%/etc/php-fpm.conf}; case ${d##*/} in .*|*[!A-Za-z0-9.-]*) continue;; esac; ` +
	`{ [ -L "$d" ] || [ -L "$d/etc" ] || [ -L "$c" ]; } && continue; [ -O "$d" ] && [ -O "$d/etc" ] && [ -O "$c" ] || continue;; ` +
	`*) p=${f%/etc/php-fpm.conf};; esac; ` +
	`[ $n -lt 1000 ] || { printf '!! limit\n'; break; }; n=$((n+1)); fpm_read "$c" 1 "$p"; done; ` +
	// The units systemd starts Plesk's domains' own PHP-FPMs with, from the
	// unit folders that are root's with no link on the way, each with its
	// ExecStart lines.
	`k=0; for s in /etc/systemd/system /usr/lib/systemd/system /lib/systemd/system; do q=$R; IFS=/; set -f; ` +
	`for w in ${s#/}; do q=$q/$w; [ -d "$q" ] && [ ! -L "$q" ] && [ -O "$q" ] || continue 2; done; unset IFS; set +f; ` +
	`for u in $q/plesk-php*-fpm_*.service; do [ -f "$u" ] && [ ! -L "$u" ] && [ -O "$u" ] || continue; ` +
	`case ${u##*/} in *[!A-Za-z0-9._-]*) continue;; esac; [ $k -lt 1000 ] || { printf '!! limit\n'; break 2; }; k=$((k+1)); ` +
	`printf '~> %s\n' "${u#"$R"}"; /usr/bin/grep -n -m 4 -E '^[[:space:]]*ExecStart[[:space:]]*=' -- "$u"; done; done; ` +
	// The pool folders whose main configuration is not there.
	`set +f; unset IFS; for f in $R/etc/php-fpm.d/*.conf $R/etc/php/*/fpm/pool.d/*.conf $R/etc/opt/remi/php*/php-fpm.d/*.conf $R/opt/plesk/php/*/etc/php-fpm.d/*.conf $R/usr/local/directadmin/data/users/*/php/php-fpm[0-9][0-9].conf; do ` +
	`[ -f "$f" ] || continue; case $f in "$R"/usr/local/directadmin/*) [ -L "$f" ] && continue; c=${f##*/php-fpm}; c=$R/usr/local/php${c%.conf}/etc/php-fpm.conf;; ` +
	`"$R"/etc/php-fpm.d/*) c=$R/etc/php-fpm.conf;; "$R"/etc/php/*) c=${f%/pool.d/*}/php-fpm.conf;; *) c=${f%/php-fpm.d/*}/php-fpm.conf;; esac; ` +
	`[ -f "$c" ] && continue; printf '== %s\n' "${f#"$R"}"; /usr/bin/grep -nE "$P" -- "$f"; done; exit 0`

// MaxFPMFiles bounds the files FPMPoolsCommand reads through PHP-FPM's
// main configurations, and maxFPMDepth how deep, as PHP-FPM does: the
// command holds both numbers.
const (
	MaxFPMFiles = 1000
	maxFPMDepth = 5
)

// FPMVersionsCommand prints each PHP-FPM program's path and the first line
// of its -v: "== /usr/sbin/php-fpm PHP 8.2.13 (fpm-fcgi) ...". Besides the
// distributions' and Remi's programs it runs Plesk's
// /opt/plesk/php/X.Y/sbin/php-fpm ("plesk bin php_handler --list",
// talk.plesk.com/threads/php-version-for-customers.393224) and
// DirectAdmin's /usr/local/phpXY/sbin/php-fpmXY (the php-fpmXY.service
// CustomBuild installs,
// forum.directadmin.com/threads/unknown-lvalue-in-php-fpm-service.68065).
const FPMVersionsCommand = `for b in /usr/sbin/php-fpm /usr/sbin/php-fpm[0-9]* /opt/remi/php[0-9]*/root/usr/sbin/php-fpm /opt/plesk/php/[0-9]*/sbin/php-fpm /usr/local/php[0-9][0-9]/sbin/php-fpm[0-9][0-9]; do [ -x "$b" ] || continue; v=$("$b" -v 2>/dev/null | /usr/bin/head -n 1); printf '== %s %s\n' "$b" "$v"; done; exit 0`

// ModPHPPackagesCommand asks the old server which PHP each mod_php library
// in its module folders is, whose name does not always give PHP's version
// (RHEL's modules/libphp.so): the package manager, which package installed
// it, in RHEL's folders (modPHPDirs), and the file itself, which version
// PHP built into it, there and in Debian's (debianModPHPDir). For each
// libphp*.so in those folders, at most maxModPHPFiles, it prints a line
// "== FILE REAL", FILE as the folder's pattern found it and REAL the file
// it is once readlink -f has followed every link on the way; then, for a
// file in RHEL's folders on a server with /usr/bin/rpm, rpm's answer for
// REAL: "NAME VERSION" for each package that owns it, at most
// maxModPHPOwners lines; then each different "X-Powered-By: PHP/VERSION"
// REAL holds, VERSION the digits and dots that follow, at most 16, in at
// most maxModPHPVersions lines. A name with anything but plain characters
// is passed over, so each line reads one way, and a version line is never
// a package line: its first word holds a colon, which ParseModPHPPackages
// takes in no package name (rpmWord). It reads nothing else, changes
// nothing, and prints nothing on a server without /usr/bin/readlink (one
// without a merged /usr keeps it in /bin) or without the files.
// ParseModPHPPackages reads the answer.
//
// What the command meets from the package manager (each package's header
// read with rpm -qp, its files with rpm -qpl):
//
//   - httpd links /etc/httpd/modules to ../..%{_libdir}/httpd/modules
//     (httpd.spec of gitlab.com/redhat/centos-stream/rpms/httpd, branch
//     c9s, and of src.fedoraproject.org/rpms/httpd), and its httpd.conf
//     sets ServerRoot "/etc/httpd", so "LoadModule php_module
//     modules/libphp.so" loads /usr/lib64/httpd/modules/libphp.so on a
//     64-bit server.
//   - The php package owns the module and the conf.modules.d file that
//     loads it: CentOS 7's php 5.4.16 /usr/lib64/httpd/modules/libphp5.so
//     (vault.centos.org/7.9.2009/os/x86_64/Packages); AlmaLinux 8's
//     php:7.4 stream, php 7.4.33, libphp7.so, and its php:8.2 stream, php
//     8.2.31, libphp.so (repo.almalinux.org/almalinux/8/AppStream);
//     Remi's modular php 8.2.36 for EL9 libphp.so
//     (rpms.remirepo.net/enterprise/9/modular). Remi's software
//     collections own a link there with the version in its name:
//     php82-php 8.2.36 owns libphp82.so, a link to
//     /opt/remi/php82/root/usr/lib64/httpd/modules/libphp.so, which it
//     owns too, and php74-php 7.4.33 libphp74.so, to
//     /opt/remi/php74/root/usr/lib64/httpd/modules/libphp7.so
//     (rpms.remirepo.net/enterprise/9/safe).
//   - AlmaLinux 9's php (8.0.30, and 8.2.36 and 8.3.37 of its streams)
//     holds no files: RHEL 9 and Fedora build no mod_php (%bcond_with
//     modphp in php.spec of gitlab.com/redhat/centos-stream/rpms/php,
//     branch c9s, and of src.fedoraproject.org/rpms/php;
//     fedoraproject.org/wiki/Changes/drop_mod_php), so a RHEL 9 server
//     with mod_php runs Remi's.
//
// rpm -qf ("query package owning installed FILE", rpm.org/docs/latest/
// man/rpm.8) takes an absolute path as given and finds the packages whose
// file list holds it, matching the folder by the device and inode stat
// gives it, so through a linked folder, and the last name as written
// (RPMQV_PATH in lib/query.c, rpmdbFindByFile in lib/rpmdb.c and
// doLookupId in lib/fprint.c of github.com/rpm-software-management/rpm,
// 4.16.1.3, RHEL 9's). The command asks about REAL all the same: the file
// Apache loads, which a package installed. For a file no package owns rpm
// prints "file FILE is not owned by any package" on its output, and for
// one it cannot find an error on its error output, which the command
// drops. --qf prints each owner as the format says, \n a new line
// (rpm.org/docs/latest/man/rpm-queryformat.7).
//
// Run as root on a test machine with rpm 4.18.2 (Ubuntu 24.04's, not
// RHEL's), with test packages php 8.2.27 and php82-php 8.2.36 laid out as
// above and the /etc/httpd/modules link, the command's earlier form (rpm
// alone) printed each file twice, through the link and in
// /usr/lib64/httpd/modules, with its owner, and rpm's "not owned" line for
// a libphp7.so no package owned. It printed nothing and exited 0 with
// /usr/bin/rpm hidden, and without the folders. Not confirmed: rpm on a
// real RHEL, CentOS or AlmaLinux server (4.11 on 7, 4.14 on 8, 4.16 on 9),
// a 32-bit server's /usr/lib/httpd/modules, and mod_php packaged by others
// (IUS, Amazon Linux).
//
// The version PHP builds into the file: main/SAPI.h defines
// SAPI_PHP_VERSION_HEADER as "X-Powered-By: PHP/" PHP_VERSION, one string
// literal, and main/main.c's php_request_startup hands it to
// sapi_add_header, so the library holds it as one string. Both read the
// same at the php-src release tags php-5.4.0 and 5.4.45, 5.5.0 and
// 5.5.38, 5.6.0 and 5.6.40, 7.0.0 and 7.0.33, 7.1.0 and 7.1.33, 7.2.0
// and 7.2.34, 7.3.0 and 7.3.33, 7.4.0 and 7.4.33, 8.0.0 and 8.0.30, 8.1.0
// and 8.1.31, 8.2.0 and 8.2.27, 8.3.0 and 8.3.6, 8.4.0 and 8.4.1
// (github.com/php/php-src); up to 7.2 main.c holds two
// php_request_startup, one for APACHE_HOOKS, each with the same literal.
// PHP_VERSION is MAJOR.MINOR.RELEASE followed by PHP_EXTRA_VERSION
// (configure.in up to 7.1, then configure.ac), which distributions may
// set, so the command prints the digits and dots only (X.Y.Z).
//
// Read with grep from the packages' files (rpm2archive or dpkg-deb -x,
// nothing run), each library held the string once: CentOS 7's php 5.4.16
// libphp5.so "PHP/5.4.16" (vault.centos.org); AlmaLinux 8's php 7.4.33
// libphp7.so "PHP/7.4.33" and php 8.2.36 libphp.so "PHP/8.2.36"
// (repo.almalinux.org); Debian 8's libapache2-mod-php5
// 5.6.33+dfsg-0+deb8u1 libphp5.so "PHP/5.6.33-0+deb8u1" and Debian 9's
// libapache2-mod-php7.0 7.0.33-0+deb9u8 libphp7.0.so
// "PHP/7.0.33-0+deb9u8" (archive.debian.org); Ubuntu 24.04's
// libapache2-mod-php8.3 8.3.6-0ubuntu0.24.04.14 libphp8.3.so
// "PHP/8.3.6". A PHP built from source installs libphp.so (libphp7.so,
// libphp5.so) where apxs -q LIBEXECDIR says Apache's modules are
// (INSTALL_IT in sapi/apache2handler/config.m4): /usr/lib/apache2/modules
// on Debian (exp_libexecdir in apache2-dev's config_vars.mk), whose own
// packages name the version in the file's name since PHP 7.0
// (libphp7.0.so; modPHPLib) but not before (libphp5.so). So the command
// reads that folder's files for their built-in version too; no rpm
// package installed them, so it does not ask rpm about them.
//
// Run as root on Ubuntu 24.04 with rpm 4.18.2, a copy of its libphp8.3.so
// as /usr/lib64/httpd/modules/libphp.so and the /etc/httpd/modules link,
// the command printed each RHEL path with rpm's "not owned" line and
// "X-Powered-By: PHP/8.3.6", and Debian's libphp8.3.so with its version
// and no rpm line; with /usr/bin/rpm hidden, the same without rpm's
// lines. Not confirmed: grep on a real RHEL or Debian server, and a PHP
// built with a PHP_VERSION of another form.
const ModPHPPackagesCommand = `export LC_ALL=C; [ -x /usr/bin/readlink ] || exit 0; n=0; for f in /etc/httpd/modules/libphp*.so /usr/lib64/httpd/modules/libphp*.so /usr/lib/httpd/modules/libphp*.so /usr/lib/apache2/modules/libphp*.so; do [ -f "$f" ] || continue; r=$(/usr/bin/readlink -f -- "$f") || continue; case $f$r in *[!A-Za-z0-9._/@+-]*) continue;; esac; n=$((n+1)); [ "$n" -gt 16 ] && break; printf '== %s %s\n' "$f" "$r"; case $f in /usr/lib/apache2/modules/*) ;; *) [ -x /usr/bin/rpm ] && /usr/bin/rpm -qf --qf '%{NAME} %{VERSION}\n' -- "$r" 2>/dev/null | /usr/bin/head -n 4;; esac; [ -x /usr/bin/grep ] && /usr/bin/grep -a -o -e 'X-Powered-By: PHP/[0-9][0-9.]\{0,15\}' -- "$r" 2>/dev/null | /usr/bin/sort -u | /usr/bin/head -n 2; done; exit 0`

// Bounds of ModPHPPackagesCommand's answer: the command holds the first
// three numbers, and the broker reads at most MaxModPHPAnswer bytes, so a
// larger answer is no answer.
const (
	maxModPHPFiles    = 16
	maxModPHPOwners   = 4
	maxModPHPVersions = 2
	MaxModPHPAnswer   = 16 << 10
)

// modPHPDirs are the folders ModPHPPackagesCommand asks rpm about, as its
// patterns name them, and debianModPHPDir the folder whose libraries it
// reads only for the version PHP built into them.
var modPHPDirs = []string{"/etc/httpd/modules", "/usr/lib64/httpd/modules", "/usr/lib/httpd/modules"}

const debianModPHPDir = "/usr/lib/apache2/modules"

// modPHPHeader is the start of the string PHP builds its version into
// (SAPI_PHP_VERSION_HEADER), as ModPHPPackagesCommand prints it, and
// builtVersion what may follow it there: the digits and dots grep takes.
const modPHPHeader = "X-Powered-By: PHP/"

var builtVersion = regexp.MustCompile(`^[0-9][0-9.]{0,15}$`)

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

// ApacheDefineTable is the table of Define variables Apache holds once it
// has read its whole configuration, as ApacheVhostsCommand's answer prints
// it (ParseApacheDefineTable). ParseApacheMainDefined reads a variable from
// it where its own walk through the files does not know the value and no
// line can have changed it since the line being read (apacheDefines). The
// zero ApacheDefineTable is an Apache that printed none: the walk then
// reads as ParseApacheMainLoaded does.
//
// How httpd -S prints it (github.com/apache/httpd, 2.4.58):
//
//   - -S pushes DUMP_VHOSTS and DUMP_RUN_CFG onto the names -D gives
//     (ap_server_config_defines), in the command line's order, and -D NAME
//     pushes its whole word as a name (main in server/main.c): -D A=B is a
//     name "A=B" with no value.
//   - Define NAME [VALUE] pushes NAME when no name on the list is NAME
//     (set_define in server/core.c; ap_exists_config_define, strcmp) and
//     sets VALUE in a table of values (server_config_defined_vars, an
//     apr_table, so the name's case does not count). A Define line whose
//     value is "" sets none (TAKE12 in invoke_cmd, server/config.c, passes
//     an empty second word as none). UnDefine NAME takes the value away and
//     moves the last name of the list into the place of NAME (unset_define),
//     so a name only ever moves towards the start of the list.
//   - Once the whole configuration is read, core_dump_config (server/core.c,
//     a test_config hook DUMP_RUN_CFG turns on) prints for each name of the
//     list, in its order, "Define: NAME=VALUE" when the table holds a value
//     for it, else "Define: NAME". The value is printed as Apache holds it,
//     without quotes or escapes, and a name that holds "=" prints the same
//     way as a name and a value.
//   - ap_resolve_env (server/core.c) warns "AH00111: Config variable
//     ${NAME} is not defined" where it finds no value for a variable, in
//     the table or in its environment; the command keeps Apache's error
//     output with the rest. Variables of Apache's environment are not in
//     the table.
//
// core_dump_config's loop over the names is the same text in each of the
// 28 releases from 2.4.0 to 2.4.66 read for this (and on trunk); 2.3.0 and
// 2.2.34 have no such function. Before 2.4.20 unset_define put a pointer
// into the list in the place of the name it took off (PR 59019), so the
// list could lose a name and print a garbled one; the table of values was
// right all the same, and the reading below never takes a name's absence
// from the list for anything.
//
// Apache 2.4.58, run from a configuration of its own as
// "apache2 -D CLIBARE -D CLIVAL=fromcli -S", printed (with others):
//
//	Define: CLIBARE
//	Define: CLIVAL=fromcli
//	Define: DUMP_VHOSTS
//	Define: DUMP_RUN_CFG
//	Define: PLAIN=/srv/www/blog
//	Define: SPACED=/srv/www/my blog
//	Define: QUOTED=a"b
//	Define: BACKS=a\b
//	Define: EQ=a=b
//	Define: NAMEEQ=x
//	Define: NAME2=y=z
//	Define: EMPTY
//	Define: Mixed=two
//	Define: MIXED=two
//
// for Define SPACED "/srv/www/my blog", Define QUOTED "a\"b", Define BACKS
// "a\\b", Define EQ a=b, Define NAMEEQ=x, Define NAME2=y z, Define EMPTY ""
// and Define Mixed one before Define MIXED two; ${CLIVAL} and ${NAMEEQ}
// had no value there (AH00111).
//
// So a line is read as NAME=VALUE at its first "=", and a name's value is
// taken only where its lines say it for certain: no line names it without a
// value (then Apache holds none), every line for it prints the same value,
// none stands before the "Define: DUMP_RUN_CFG" line (the names -D gives,
// where -D A=B prints like a value), and Apache did not warn that it had no
// value for it (AH00111), as it does at a ${NAME} where the line is a name
// that holds "=". A Define line whose name holds "=" in a file the move did
// not read prints like a value all the same, and Apache warns of it only
// where it has no such variable in its environment either and logs
// warnings (the default; -e on the command line can raise that level).
type ApacheDefineTable struct {
	// vars are the names printed, by the part before the first "=" in
	// lower case (asciiLower).
	vars map[string]apacheTableVar
}

// apacheTableVar is what httpd -S prints for one name: the value of its
// first line with one (valued) and that line ("NAME=VALUE", for notes), and
// bare, the first line that names it without a value ("NAME"), when one
// does; doubt, when not "", says why its lines do not say its value for
// certain.
type apacheTableVar struct {
	value, line, bare, doubt string
	valued                   bool
}

// apacheWarned is the name in Apache's warning that it found no value for a
// variable (ap_resolve_env, server/core.c).
var apacheWarned = regexp.MustCompile(`AH00111: Config variable \$\{([^}]*)\} is not defined`)

// ParseApacheDefineTable reads the Define lines of ApacheVhostsCommand's
// answer (ApacheDefineTable). An answer with none, or none for
// DUMP_RUN_CFG, which -S always defines, is an Apache that printed no
// table.
func ParseApacheDefineTable(out []byte) ApacheDefineTable {
	text := string(out)
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, "Define: "); ok {
			lines = append(lines, v)
		}
	}
	cfg := slices.IndexFunc(lines, func(l string) bool {
		name, _, _ := strings.Cut(l, "=")
		return name == "DUMP_RUN_CFG"
	})
	if cfg < 0 {
		return ApacheDefineTable{}
	}
	t := ApacheDefineTable{vars: map[string]apacheTableVar{}}
	for i, l := range lines {
		name, value, valued := strings.Cut(l, "=")
		key := asciiLower(name)
		if key == "" {
			continue
		}
		v := t.vars[key]
		switch {
		case !valued:
			v.bare = cmp.Or(v.bare, l)
		case !utf8.ValidString(name):
			v.doubt = cmp.Or(v.doubt, "its name is not UTF-8 text, which Sifruno does not match")
		case !v.valued:
			v.value, v.line, v.valued = value, l, true
		case value != v.value:
			v.doubt = cmp.Or(v.doubt, "httpd -S prints Define: "+clip(l)+" for it too, and a name that holds = prints as if it were a name and a value")
		}
		if valued && i < cfg {
			v.doubt = cmp.Or(v.doubt, "it stands among the names Apache's command line gives, before Define: DUMP_RUN_CFG, where -D NAME=VALUE names a variable that holds = and has no value")
		}
		t.vars[key] = v
	}
	for _, m := range apacheWarned.FindAllStringSubmatch(text, -1) {
		if v, ok := t.vars[asciiLower(m[1])]; ok && v.valued && v.doubt == "" {
			v.doubt = "Apache warned, as it read its configuration, that it had no value for ${" + clip(m[1]) + "} at a line (AH00111): either a line took it in before a Define line gave it a value, or the line httpd -S prints is a name that holds = and has no value, and Sifruno cannot tell which"
			t.vars[asciiLower(m[1])] = v
		}
	}
	return t
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ApacheIncludes is ApacheIncludesCommand's list as a tree: each file
// Apache read, in the order it opened them, below the file that includes
// it.
type ApacheIncludes struct {
	roots []*apacheInclude
	// clipped says the list named more than maxApacheIncludes files, and
	// the rest are left out.
	clipped bool
}

// apacheInclude is one file of the list: its name, the line in brackets
// before it (0 for a main file) and the files it includes.
type apacheInclude struct {
	file     string
	line     int
	children []*apacheInclude
}

// Bounds of the Apache files read for the main server's lines.
const (
	// maxApacheIncludes bounds the files of ApacheIncludesCommand's list,
	// a file named twice counted twice.
	maxApacheIncludes = 8192
	// maxApacheIncludeDepth is the deepest Include Apache follows: 2.4.58
	// listed 128 files below the main file and stopped with an error at
	// the next.
	maxApacheIncludeDepth = 128
	// MaxApacheMainFiles bounds the files ApacheIncludes.FilesCommand
	// reads, and MaxApacheMainAnswer its answer: the broker reads at most
	// that and a byte, so a larger answer is seen as larger.
	MaxApacheMainFiles  = 512
	MaxApacheMainAnswer = 16 << 20
)

// apacheIncludeEntry is a line of ApacheIncludesCommand's list: two spaces
// for each level and two more, the line in brackets ("*" for the main
// file, dump_config_name in server/config.c) and the file's name, which
// may hold spaces.
var apacheIncludeEntry = regexp.MustCompile(`^((?:  )+)\((\*|[0-9]{1,7})\) (/.*)$`)

// ParseApacheIncludes reads ApacheIncludesCommand's answer. Lines that are
// not files of the list (its title) are passed over; a file deeper than
// the one before it allows, or an answer that is not UTF-8 text, is
// ErrServer. An empty answer is an empty list: no Apache, or one older
// than 2.4.23.
func ParseApacheIncludes(out []byte) (*ApacheIncludes, error) {
	if !utf8.Valid(out) {
		return nil, ErrServer
	}
	inc := &ApacheIncludes{}
	var stack []*apacheInclude
	count := 0
	for _, line := range strings.Split(string(out), "\n") {
		m := apacheIncludeEntry.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		if count == maxApacheIncludes {
			inc.clipped = true
			break
		}
		count++
		depth := len(m[1])/2 - 1
		f := &apacheInclude{file: m[3]}
		if m[2] == "*" {
			if depth != 0 {
				return nil, ErrServer
			}
			inc.roots = append(inc.roots, f)
			stack = []*apacheInclude{f}
			continue
		}
		if depth < 1 || depth > len(stack) || depth > maxApacheIncludeDepth {
			return nil, ErrServer
		}
		f.line, _ = strconv.Atoi(m[2])
		parent := stack[depth-1]
		parent.children = append(parent.children, f)
		stack = append(stack[:depth], f)
	}
	return inc, nil
}

// readable lists the files FilesCommand reads: each file of the list once,
// in the list's order, that ConfigFileCommand would read (a plain path in
// the configuration folders), at most MaxApacheMainFiles.
func (inc *ApacheIncludes) readable() []string {
	var files []string
	seen := map[string]bool{}
	var walk func([]*apacheInclude)
	walk = func(list []*apacheInclude) {
		for _, f := range list {
			if !seen[f.file] && len(files) < MaxApacheMainFiles && cleanPath(f.file) && under(f.file, apacheConfigDirs) {
				files = append(files, f.file)
			}
			seen[f.file] = true
			walk(f.children)
		}
	}
	if inc != nil {
		walk(inc.roots)
	}
	return files
}

// FilesCommand reads, in one command, the files of the list that
// ConfigFileCommand would read, each at most 1 MiB and a byte as
// ConfigFileCommand reads it: a line "== FILE", then the file as one line
// of base64, as OLSConfigCommand prints them. A name that is no longer a
// file is passed over. Every name passed the strict path pattern
// (cleanPath), so the old server's shell sees plain words. ok is false
// when the list names no such file. ParseApacheMain reads the answer.
func (inc *ApacheIncludes) FilesCommand() (command string, ok bool) {
	files := inc.readable()
	if len(files) == 0 {
		return "", false
	}
	return "for f in " + strings.Join(files, " ") + `; do [ -f "$f" ] || continue; printf '== %s\n' "$f"; ` + headPath + " -c " + strconv.Itoa(maxConfigRead) + ` -- "$f" | /usr/bin/base64 -w 0; printf '\n'; done; exit 0`, true
}

// apacheMainAnswer splits FilesCommand's answer into its files. A name the
// command did not ask for, one named twice, or a line that is not base64
// is ErrServer.
func apacheMainAnswer(out []byte, asked []string) (map[string][]byte, error) {
	files := map[string][]byte{}
	lines := strings.Split(string(out), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		if line == "" {
			continue
		}
		name, ok := strings.CutPrefix(line, "== ")
		if _, seen := files[name]; !ok || seen || !slices.Contains(asked, name) || i+1 == len(lines) {
			return nil, ErrServer
		}
		i++
		data, err := base64.StdEncoding.DecodeString(strings.TrimRight(lines[i], "\r"))
		if err != nil {
			return nil, ErrServer
		}
		files[name] = data
	}
	return files, nil
}

// FPMPool is one PHP-FPM pool, its [name] section: the file that section
// first stands in, where it listens, the PHP version its PHP-FPM is ("" for
// RHEL's, whose version is /usr/sbin/php-fpm's, and for the one Plesk runs
// for a domain from /var/www/vhosts/system/DOMAIN/etc/php-fpm.conf, which
// names no version), and its PHP setting lines
// in the order PHP-FPM read them, each line from another file naming that
// file (htaccess.PoolLine.File). Clipped says it had more than
// MaxPoolPHPLines of them, and PHP is not all it sets. After them come the
// include lines its PHP-FPM read but Sifruno did not follow, at most
// maxFPMUnread and the last counting any more, each with its Reason: a
// file they name may hold more of the pool's lines.
//
// A pool PHP-FPM reads through its main configuration is every section of
// that name the configuration's files hold. A pool file read on its own,
// whose main configuration is not where its distribution keeps it, gives
// a pool per section, and one named "" for lines before any; its version
// is its folder's.
//
// Listen holds each listen value as PHP-FPM opens it: $pool replaced by
// the pool's name, and a socket named relative to the pool's prefix put
// below it, so Plesk's "listen = php-fpm.sock" under "prefix =
// /var/www/vhosts/system/$pool" in pool [example.com] is
// /var/www/vhosts/system/example.com/php-fpm.sock. Through a main
// configuration it is the pool's last listen line, the one PHP-FPM keeps
// (fpm_conf_set_string). Prefix is the pool's prefix with $pool replaced.
// A relative socket in a pool without an absolute prefix stays as written:
// PHP-FPM puts it below its global prefix, which no pool file names.
//
// Units are, for a pool of the PHP-FPM Plesk runs for a domain, the
// systemd units FPMPoolsCommand read whose name is that domain's or whose
// ExecStart runs that pool's file, at most maxPoolUnits; UnitsClipped says
// there were more.
type FPMPool struct {
	File         string
	Name         string
	Listen       []string
	Prefix       string
	Version      string
	PHP          []htaccess.PoolLine
	Clipped      bool
	Units        []FPMUnit
	UnitsClipped bool
}

// FPMUnit is a systemd unit file Plesk writes to start a domain's own
// PHP-FPM (FPMPoolsCommand): the file, and from the one ExecStart line
// systemd runs (Line), the program it runs and the php.ini (-c or
// --php-ini; "" with -n, which reads none) and PHP-FPM configuration
// (--fpm-config or -y) it hands that program. A unit whose ExecStart could
// not be read as one plain command has no Program: systemd's quoting,
// specifiers and variables are not taken, nor more than one ExecStart,
// which systemd refuses for a service that is not Type=oneshot
// (systemd.service(5)).
type FPMUnit struct {
	File    string
	Line    int
	Program string
	INI     string
	Config  string
}

// MaxFPMPools bounds the pools read from one server, and MaxPoolPHPLines
// the PHP setting lines read from one pool. MaxFPMUnits bounds the unit
// files FPMPoolsCommand reads (the command holds the number),
// maxUnitExecStart the ExecStart lines it prints from one (grep -m), and
// maxPoolUnits the units one pool keeps.
const (
	MaxFPMPools      = 256
	MaxPoolPHPLines  = 128
	MaxFPMUnits      = 1000
	maxUnitExecStart = 4
	maxPoolUnits     = 8
)

// maxFPMUnread bounds the include lines one PHP-FPM read that Sifruno did
// not follow, named on each of its pools; the last one named counts the
// rest.
const maxFPMUnread = 8

// maxPoolPath bounds a prefix or listen value once $pool is replaced in
// it, as cleanPath bounds a path.
const maxPoolPath = 4096

var (
	debianPool = regexp.MustCompile(`^/etc/php/([5-8])\.([0-9])/fpm/pool\.d/`)
	remiPool   = regexp.MustCompile(`^/etc/opt/remi/php([5-8])([0-9])/php-fpm\.d/`)
	pleskPool  = regexp.MustCompile(`^/opt/plesk/php/([5-8])\.([0-9])/etc/php-fpm\.d/`)
	// daPool is a DirectAdmin user's pool file: the user's folder and the
	// version its name carries.
	daPool = regexp.MustCompile(`^/usr/local/directadmin/data/users/([^/]+)/php/php-fpm([5-8])([0-9])\.conf$`)
	// fpmMains are the main configurations FPMPoolsCommand reads that name
	// their PHP's version: Debian's, Remi's, Plesk's and DirectAdmin's.
	fpmMains = []*regexp.Regexp{
		regexp.MustCompile(`^/etc/php/([5-8])\.([0-9])/fpm/php-fpm\.conf$`),
		regexp.MustCompile(`^/etc/opt/remi/php([5-8])([0-9])/php-fpm\.conf$`),
		regexp.MustCompile(`^/opt/plesk/php/([5-8])\.([0-9])/etc/php-fpm\.conf$`),
		regexp.MustCompile(`^/usr/local/php([5-8])([0-9])/etc/php-fpm\.conf$`),
	}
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
	// fpmUnitFile is a unit file FPMPoolsCommand reads, and pleskUnitName
	// the domain the name Plesk gives it carries:
	// plesk-phpXY-fpm_DOMAIN_N.service.
	fpmUnitFile   = regexp.MustCompile(`^/(?:etc|usr/lib|lib)/systemd/system/plesk-php[A-Za-z0-9._-]*-fpm_[A-Za-z0-9._-]*\.service$`)
	pleskUnitName = regexp.MustCompile(`^plesk-php[0-9]+-fpm_([A-Za-z0-9][A-Za-z0-9.-]*)_[0-9]+\.service$`)
)

// fpmUnread says why FPMPoolsCommand did not read the files an include
// line names, by the word it prints after "!! ".
var fpmUnread = map[string]string{
	"pattern": "its value is not a plain path (letters, digits and . _ / @ + -, with * and ? to match names), or a file it matched has another character in its name",
	"outside": "it names files outside the folders only root writes PHP-FPM's configuration in (/etc, /opt/plesk/php, /usr/local/phpXY, and DirectAdmin's users' php-fpmXY.conf files); a relative name is read below the folder PHP was built for, as PHP-FPM reads it",
	"depth":   "PHP-FPM follows include lines at most five files deep and does not start when one leads deeper, and Sifruno reads no deeper either",
	"tenant":  "it stands in a DirectAdmin user's own file, which that user may change, so Sifruno does not follow it",
	"link":    "a file it names is a link in a DirectAdmin user's folder, which that user may change, so Sifruno does not read it",
	"limit":   "Sifruno reads at most " + strconv.Itoa(MaxFPMFiles) + " PHP-FPM configuration files from one server, and the files before it came to that",
	"nomain":  "no PHP-FPM main configuration (php-fpm.conf) is where its distribution keeps it for this pool's folder, so Sifruno does not know how PHP-FPM reads the line",
	"prefix":  "its value is a relative name, which PHP-FPM reads below the folder its PHP was built for, and the PHP-FPM Plesk runs for one domain is /opt/plesk/php/X.Y/sbin/php-fpm for an X.Y its configuration does not name, so Sifruno does not know which folder that is",
}

// unreadReason is the reason an include line that was not followed does
// not carry: why (fpmUnread), and the link's file for "link".
func unreadReason(word, file string) string {
	why, ok := fpmUnread[word]
	if !ok {
		why = "Sifruno could not follow it"
	}
	if word == "link" && cleanPath(file) {
		why = file + ", which it names, is a link in a DirectAdmin user's folder, which that user may change, so Sifruno does not read it"
	}
	return "PHP-FPM also reads the files this line names, and Sifruno did not: " + why + ". A PHP setting they give the pool is not carried; if the site needs it, set it again in the website's PHP settings"
}

// ParseFPMPools reads FPMPoolsCommand's answer. PHP-FPM's [global]
// section is no pool, so its lines are left out. A DirectAdmin user's
// file gives only the pool named for that user: DirectAdmin writes one
// "[|USER|]" pool there (its php-fpm.conf template, quoted in
// forum.directadmin.com/threads/php-setting-override-working-or-not.66772),
// so any other section, or a line before the first, would be a user's file
// speaking for another pool.
//
// Through a main configuration ("=> FILE" ... "<="), the lines go to the
// pool PHP-FPM's parser has open, as FPMPoolsCommand describes: an
// included file starts in the pool open at its include line, the lines
// after that line stay in the pool the included files left open, and a
// section named like an earlier pool of that PHP-FPM, in any case, is that
// pool again. A DirectAdmin user's file starts in no pool, and when it
// opens none, the pool open before it is open after it. When the main
// configuration is read, its include lines not followed ("!! WHY") are
// named on each of its pools. A Plesk domain's own php-fpm.conf is such a
// main configuration, its pools' version unknown; its relative listen,
// "php-fpm.sock" below "prefix = /var/www/vhosts/system/$pool", is put
// below the prefix as any pool's is. A "!! limit" outside any file names
// no line, and is left out. A file read on its own ("== FILE") keeps its
// pools to itself, as before, and names its own include lines on the pool
// they stand in.
//
// A unit file ("~> FILE" and its numbered ExecStart lines) goes to each
// pool of a Plesk domain's own php-fpm.conf whose domain the unit's name
// carries or whose file its ExecStart hands PHP-FPM (FPMPool.Units).
func ParseFPMPools(out []byte) []FPMPool {
	r := poolReader{cur: -1, unit: -1}
	for _, line := range strings.Split(string(out), "\n") {
		r.read(strings.TrimSpace(line))
	}
	r.closeMain()
	for i := range r.pools {
		r.pools[i].resolveListen()
		r.pools[i].takeUnits(r.units)
	}
	return r.pools
}

// poolReader reads FPMPoolsCommand's answer a line at a time.
type poolReader struct {
	pools []FPMPool
	// cur is the pool the lines read now belong to: -1 past the bound, in
	// [global], or in a section a DirectAdmin user's file may not open.
	cur int

	// A pool file read on its own ("== FILE"): its name, its folder's
	// version, and the DirectAdmin user whose file it is.
	file, version, owner string

	// A PHP-FPM read through its main configuration: the files open now,
	// the main configuration's first; its pools by name; its version; its
	// first pool; and its include lines that were not followed.
	open   []fpmFile
	named  map[string]int
	main   string
	first  int
	unread []htaccess.PoolLine
	// more are the include lines not followed past maxFPMUnread, counted
	// on the last one named.
	more map[htaccess.PoolLine]bool

	// The unit files read, the one whose lines are read now (-1 for
	// none), and how many of its ExecStart lines set a command and were
	// read.
	units       []FPMUnit
	unit        int
	execs, seen int
}

// fpmFile is a file of a main configuration's that is being read.
type fpmFile struct {
	name string
	// tenant is a file in DirectAdmin's users' folder, and owner the user
	// it is for ("" when the file is not USER/php/php-fpmXY.conf).
	tenant bool
	owner  string
	// before is the pool open when a tenant's file was opened, and opened
	// says the file has opened a section since.
	before int
	opened bool
	// include is the last include line read in the file.
	include htaccess.PoolLine
}

func (r *poolReader) read(line string) {
	switch {
	case strings.HasPrefix(line, "== "):
		r.closeMain()
		r.unit = -1
		r.fileAlone(line[len("== "):])
	case strings.HasPrefix(line, "=> "):
		r.unit = -1
		r.enter(line[len("=> "):])
	case line == "<=":
		r.leave()
	case strings.HasPrefix(line, "!! "):
		r.notFollowed(line[len("!! "):])
	case strings.HasPrefix(line, "~> "):
		r.closeMain()
		r.file, r.cur = "", -1
		r.unitFile(line[len("~> "):])
	case len(r.open) > 0:
		r.mainLine(line)
	case r.unit >= 0:
		r.unitLine(line)
	case r.file != "":
		r.aloneLine(line)
	}
}

// unitFile starts a unit file FPMPoolsCommand read, past MaxFPMUnits or
// outside the folders it reads none.
func (r *poolReader) unitFile(file string) {
	r.unit, r.execs, r.seen = -1, 0, 0
	if len(r.units) == MaxFPMUnits || !fpmUnitFile.MatchString(file) || !cleanPath(file) {
		return
	}
	r.units = append(r.units, FPMUnit{File: file})
	r.unit = len(r.units) - 1
}

// unitLine reads an ExecStart line of the unit file read now. An empty
// one resets the command, as systemd reads it; a second command, or a
// line grep may have stopped before (maxUnitExecStart), leaves the unit
// with no Program.
func (r *poolReader) unitLine(line string) {
	at, text := numbered(line)
	name, value, ok := strings.Cut(text, "=")
	if at == 0 || !ok || strings.TrimSpace(name) != "ExecStart" {
		return
	}
	u := &r.units[r.unit]
	r.seen++
	value = strings.TrimSpace(value)
	if value == "" {
		r.execs = 0
		*u = FPMUnit{File: u.File, Line: at}
		return
	}
	r.execs++
	*u = FPMUnit{File: u.File, Line: at}
	if r.execs > 1 || r.seen >= maxUnitExecStart {
		return
	}
	u.Program, u.INI, u.Config = execStart(value)
}

// execStart reads an ExecStart command that runs PHP-FPM: the program
// (an absolute path, with none of systemd's prefixes) and the php.ini and
// configuration its options name. php-fpm reads -c or --php-ini as the
// php.ini, -y or --fpm-config as its configuration, the last of each
// given, and -n as no php.ini (sapi/fpm/fpm/fpm_main.c, php-src PHP-8.3).
// Only these forms are read: each option a word of its own, its value the
// next word or after "=" in a long option's, and besides those only the
// options that change neither (-F, -D, -R, -O, -g, -p and their long
// names). Any other word (-d, which sets a PHP setting; options run
// together; a value joined to a short option; a word that is no option,
// where php_getopt stops reading options; main/getopt.c) leaves the
// command not read, as does a quote, backslash, "%" specifier, "$"
// variable or ";", with which systemd would split or expand the line
// otherwise (systemd.service(5), "Command lines"), or a command longer
// than four paths.
func execStart(command string) (program, ini, config string) {
	if len(command) > 4*maxPoolPath || strings.ContainsAny(command, "\"'\\%$;") {
		return "", "", ""
	}
	words := strings.Fields(command)
	if len(words) == 0 || !cleanPath(words[0]) {
		return "", "", ""
	}
	noINI := false
	for i := 1; i < len(words); i++ {
		w := words[i]
		if fpmFlags[w] {
			noINI = noINI || w == "-n" || w == "--no-php-ini"
			continue
		}
		name, value, joined := strings.Cut(w, "=")
		kind, ok := fpmValued[name]
		switch {
		case !ok || joined && !strings.HasPrefix(name, "--"):
			return "", "", ""
		case !joined:
			if i+1 == len(words) {
				return "", "", ""
			}
			i++
			value = words[i]
		}
		switch kind {
		case "ini":
			ini = value
		case "config":
			config = value
		}
	}
	if noINI {
		ini = ""
	}
	return words[0], ini, config
}

// fpmFlags are the php-fpm options execStart reads that take no value, and
// fpmValued those that take one, by what the value is ("" for neither the
// php.ini nor the configuration).
var (
	fpmFlags = map[string]bool{
		"-n": true, "--no-php-ini": true, "-F": true, "--nodaemonize": true, "-D": true, "--daemonize": true,
		"-R": true, "--allow-to-run-as-root": true, "-O": true, "--force-stderr": true,
	}
	fpmValued = map[string]string{
		"-c": "ini", "--php-ini": "ini", "-y": "config", "--fpm-config": "config",
		"-g": "", "--pid": "", "-p": "", "--prefix": "",
	}
)

// takeUnits gives a pool of the PHP-FPM Plesk runs for a domain the units
// whose name carries that domain or whose ExecStart hands PHP-FPM the
// pool's file.
func (p *FPMPool) takeUnits(units []FPMUnit) {
	domain, ok := pleskDomain(p.File)
	if !ok {
		return
	}
	for _, u := range units {
		m := pleskUnitName.FindStringSubmatch(path.Base(u.File))
		if u.Config != p.File && (m == nil || m[1] != domain) {
			continue
		}
		if len(p.Units) == maxPoolUnits {
			p.UnitsClipped = true
			return
		}
		p.Units = append(p.Units, u)
	}
}

// pleskDomain is the domain whose own PHP-FPM reads file, a Plesk
// domain's /var/www/vhosts/system/DOMAIN/etc/php-fpm.conf.
func pleskDomain(file string) (string, bool) {
	rest, ok := strings.CutPrefix(file, "/var/www/vhosts/system/")
	domain, ok2 := strings.CutSuffix(rest, "/etc/php-fpm.conf")
	if !ok || !ok2 || domain == "" || strings.Contains(domain, "/") {
		return "", false
	}
	return domain, true
}

// add appends a pool and returns its index, or -1 past MaxFPMPools.
func (r *poolReader) add(p FPMPool) int {
	if len(r.pools) == MaxFPMPools {
		return -1
	}
	r.pools = append(r.pools, p)
	return len(r.pools) - 1
}

// addLine appends a PHP setting line, or an include line's note, to the
// pool open now.
func (r *poolReader) addLine(l htaccess.PoolLine) {
	p := &r.pools[r.cur]
	if len(p.PHP) < MaxPoolPHPLines {
		p.PHP = append(p.PHP, l)
	} else {
		p.Clipped = true
	}
}

// fileAlone starts a pool file read on its own.
func (r *poolReader) fileAlone(file string) {
	r.file, r.version, r.owner = file, "", ""
	if m := debianPool.FindStringSubmatch(file); m != nil {
		r.version = m[1] + "." + m[2]
	} else if m := remiPool.FindStringSubmatch(file); m != nil {
		r.version = m[1] + "." + m[2]
	} else if m := pleskPool.FindStringSubmatch(file); m != nil {
		r.version = m[1] + "." + m[2]
	} else if m := daPool.FindStringSubmatch(file); m != nil {
		r.owner, r.version = m[1], m[2]+"."+m[3]
	}
	r.cur = -1
	if r.owner == "" {
		r.cur = r.add(FPMPool{File: file, Version: r.version})
	}
}

// aloneLine reads a line of a pool file read on its own.
func (r *poolReader) aloneLine(line string) {
	at, text := numbered(line)
	if name, ok := sectionName(text); ok {
		// cur is the last pool read, and an empty one before any section
		// is the file's first: it takes this section's name.
		empty := r.cur >= 0 && r.pools[r.cur].File == r.file && r.pools[r.cur].Name == "" && len(r.pools[r.cur].Listen) == 0 &&
			r.pools[r.cur].Prefix == "" && !slices.ContainsFunc(r.pools[r.cur].PHP, func(l htaccess.PoolLine) bool { return l.Reason == "" })
		switch {
		case strings.EqualFold(name, "global") || r.owner != "" && name != r.owner:
			if empty {
				r.pools = r.pools[:len(r.pools)-1]
			}
			r.cur = -1
		case empty:
			r.pools[r.cur].Name = name
		default:
			r.cur = r.add(FPMPool{File: r.file, Name: name, Version: r.version})
		}
		return
	}
	if r.cur < 0 {
		return
	}
	if value, ok := includeValue(text); ok {
		r.addLine(htaccess.PoolLine{Line: at, Directive: "include = " + value, Reason: unreadReason("nomain", "")})
		return
	}
	r.setting(at, text, "", false)
}

// setting reads a PHP setting, listen or prefix line of the pool open now,
// standing in file ("" for the pool's own). last keeps only the last
// listen value, the one PHP-FPM keeps.
func (r *poolReader) setting(at int, text, file string, last bool) {
	if l, ok := poolPHPLine(at, text); ok {
		l.File = file
		r.addLine(l)
		return
	}
	name, value, ok := strings.Cut(text, "=")
	if !ok {
		return
	}
	value = strings.Trim(strings.TrimSpace(value), `"'`)
	p := &r.pools[r.cur]
	switch strings.TrimSpace(name) {
	case "listen":
		switch {
		case value == "":
		case last:
			p.Listen = []string{value}
		case len(p.Listen) < 8:
			p.Listen = append(p.Listen, value)
		}
	case "prefix":
		// PHP-FPM keeps a directive's last value.
		p.Prefix = value
	}
}

// enter opens a file of a main configuration: the main configuration
// itself when none is open.
func (r *poolReader) enter(file string) {
	if len(r.open) == 0 {
		r.closeMain()
		r.file = ""
		r.named, r.unread, r.first, r.main, r.cur = map[string]int{}, nil, len(r.pools), "", -1
		for _, re := range fpmMains {
			if m := re.FindStringSubmatch(file); m != nil {
				r.main = m[1] + "." + m[2]
			}
		}
	}
	f := fpmFile{name: file}
	if strings.HasPrefix(file, "/usr/local/directadmin/") {
		f.tenant, f.before, r.cur = true, r.cur, -1
		if m := daPool.FindStringSubmatch(file); m != nil {
			f.owner = m[1]
		}
	}
	r.open = append(r.open, f)
}

// leave closes the file read last; the main configuration's closing
// closes its PHP-FPM.
func (r *poolReader) leave() {
	if len(r.open) == 0 {
		return
	}
	f := r.open[len(r.open)-1]
	r.open = r.open[:len(r.open)-1]
	if f.tenant && !f.opened {
		r.cur = f.before
	}
	if len(r.open) == 0 {
		r.closeMain()
	}
}

// mainLine reads a line of a file of a main configuration.
func (r *poolReader) mainLine(line string) {
	f := &r.open[len(r.open)-1]
	at, text := numbered(line)
	if name, ok := sectionName(text); ok {
		f.opened = true
		key := asciiLower(name)
		switch i, seen := r.named[key]; {
		case strings.EqualFold(name, "global") || f.tenant && name != f.owner:
			r.cur = -1
		case seen:
			r.cur = i
		default:
			r.cur = r.add(FPMPool{File: f.name, Name: name, Version: r.main})
			if r.cur >= 0 {
				r.named[key] = r.cur
			}
		}
		return
	}
	if value, ok := includeValue(text); ok {
		f.include = htaccess.PoolLine{Line: at, Directive: "include = " + value, File: f.name}
		return
	}
	if r.cur >= 0 {
		r.setting(at, text, f.name, true)
	}
}

// notFollowed notes the include line read last as not followed, for why
// ("WORD" or "link FILE").
func (r *poolReader) notFollowed(why string) {
	if len(r.open) == 0 {
		return
	}
	l := r.open[len(r.open)-1].include
	if l.Directive == "" {
		return
	}
	word, file, _ := strings.Cut(why, " ")
	l.Reason = unreadReason(word, file)
	switch {
	case slices.Contains(r.unread, l) || r.more[l]:
	case len(r.unread) < maxFPMUnread:
		r.unread = append(r.unread, l)
	default:
		if r.more == nil {
			r.more = map[htaccess.PoolLine]bool{}
		}
		r.more[l] = true
	}
}

// closeMain ends the PHP-FPM read through a main configuration: each of
// its pools names the include lines it read that Sifruno did not follow.
func (r *poolReader) closeMain() {
	if r.named == nil {
		return
	}
	if n := len(r.more); n > 0 {
		r.unread[len(r.unread)-1].Reason += ". This PHP-FPM's files hold " + strconv.Itoa(n) +
			" more include lines Sifruno did not follow, which this plan does not list; look for include lines in its files on the old server"
	}
	for i := r.first; i < len(r.pools); i++ {
		r.pools[i].PHP = append(r.pools[i].PHP, r.unread...)
	}
	r.open, r.named, r.unread, r.more, r.cur = nil, nil, nil, nil, -1
}

// sectionName reads a "[name]" line: the name between the brackets,
// without spaces around it.
func sectionName(text string) (string, bool) {
	section, ok := strings.CutPrefix(text, "[")
	if !ok {
		return "", false
	}
	name, _, _ := strings.Cut(section, "]")
	return strings.TrimSpace(name), true
}

// includeValue reads an "include = value" line: the text after "=".
func includeValue(text string) (string, bool) {
	name, value, ok := strings.Cut(text, "=")
	if !ok || strings.TrimSpace(name) != "include" {
		return "", false
	}
	return strings.TrimSpace(value), true
}

// asciiLower folds A to Z as strcasecmp does in the C locale.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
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

// ModPHPFile is one mod_php library ModPHPPackagesCommand asked the old
// server about: Path as the command's pattern found it, Real the file it
// is once every link on the way is followed, the packages rpm says own
// Real, in its order, and the versions PHP built into Real (VERSION of
// each "X-Powered-By: PHP/VERSION" it holds, SAPI_PHP_VERSION_HEADER), each
// once, at most maxModPHPVersions.
type ModPHPFile struct {
	Path, Real string
	Packages   []RPMPackage
	Versions   []string
}

// RPMPackage is a package as rpm's --qf '%{NAME} %{VERSION}' names it:
// its name and its version, without the release.
type RPMPackage struct {
	Name, Version string
}

// rpmWord is a package's name or version as ParseModPHPPackages takes
// it: plain characters, as rpm's own are.
var rpmWord = regexp.MustCompile(`^[A-Za-z0-9._+~^-]{1,128}$`)

// ParseModPHPPackages reads ModPHPPackagesCommand's answer: each line
// "== PATH REAL" whose two paths are plain absolute paths (cleanPath), at
// most maxModPHPFiles and each PATH once, with the "NAME VERSION" lines
// after it, at most maxModPHPOwners, and the "X-Powered-By: PHP/VERSION"
// lines whose VERSION is digits and dots (builtVersion), each VERSION once
// and at most maxModPHPVersions. Any other line, as rpm's "file FILE is
// not owned by any package", is passed over, and so are the lines after a
// file line passed over. An empty answer, as from a server without
// readlink, is no files.
func ParseModPHPPackages(out []byte) []ModPHPFile {
	var files []ModPHPFile
	at := -1
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, ok := strings.CutPrefix(line, "== "); ok {
			at = -1
			file, real, ok := strings.Cut(rest, " ")
			if ok && cleanPath(file) && cleanPath(real) && len(files) < maxModPHPFiles && !slices.ContainsFunc(files, func(f ModPHPFile) bool { return f.Path == file }) {
				files = append(files, ModPHPFile{Path: file, Real: real})
				at = len(files) - 1
			}
			continue
		}
		if v, ok := strings.CutPrefix(line, modPHPHeader); ok {
			if at >= 0 && builtVersion.MatchString(v) && !slices.Contains(files[at].Versions, v) && len(files[at].Versions) < maxModPHPVersions {
				files[at].Versions = append(files[at].Versions, v)
			}
			continue
		}
		name, version, ok := strings.Cut(line, " ")
		if at < 0 || !ok || !rpmWord.MatchString(name) || !rpmWord.MatchString(version) || len(files[at].Packages) == maxModPHPOwners {
			continue
		}
		files[at].Packages = append(files[at].Packages, RPMPackage{Name: name, Version: version})
	}
	return files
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
