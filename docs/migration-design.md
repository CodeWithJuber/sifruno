# Moving a website here from anywhere

Status: built, except the parts under "Not built yet" and "Not in this
design yet" at the end. It was written on 2026-11-27 as the design for
Phase 1 and has grown with the code since; an entry with a date says what
was true on that day. Jev decided (1.0): one intermediate website model,
source adapters that fill it, converters from it into the OpenLiteSpeed
configuration Sifruno renders, and an export so a website can leave again.

**No website has been moved from a real cPanel, Plesk, DirectAdmin,
CyberPanel or HestiaCP server yet.** Every run below used a stand-in: a
server or container that answers in the shapes those programs document.
Moves from HostLelo's own cPanel servers come first, before paying
customers.

| Part | Built | Where it ran |
| --- | --- | --- |
| cPanel server, over root SSH or with the WHM login | Yes | [Dev VM](proofs/README.md#moves-from-cpanel-that-keep-the-old-dns-zone-on-the-dev-vm) and [rented servers](proofs/README.md#phase-1-on-a-real-server-2026-11-25), against a stand-in |
| cPanel backup file | Yes | [Dev VM](proofs/README.md#a-websites-own-backup-file-lies-beside-the-brokers-state-on-the-dev-vm) and rented servers, with files cPanel did not make |
| DirectAdmin user backup file | Yes | [Dev VM](proofs/README.md#a-website-from-a-directadmin-backup-file-on-the-dev-vm), with a file made from the documented layout. No backup from a real DirectAdmin server has been read |
| CyberPanel website backup file | Yes | [Dev VM](proofs/README.md#a-website-from-a-cyberpanel-backup-file-on-the-dev-vm), with a file a stand-in made in the layout of CyberPanel's public source. No backup from a real CyberPanel server has been read |
| Plesk backup file of one subscription | Yes | [Dev VM](proofs/README.md#a-website-from-a-plesk-backup-file-on-the-dev-vm), with a file a stand-in made in the layout of Plesk's public pages and schemas. No backup from a real Plesk server has been read |
| Another Linux server over SSH | Yes | [Rented servers](proofs/README.md#phase-1-on-a-real-server-2026-11-25): Apache and nginx with PHP-FPM, whole websites. The configurations of Plesk, HestiaCP, DirectAdmin and CyberPanel were read in containers, without a copy. Not on the dev VM |
| PHP settings and versions, `.htaccess` | Yes | Rented servers and containers |
| The old server's certificate and DNS zone | Yes | Dev VM: [certificate](proofs/README.md#a-moved-website-keeps-its-certificate-from-a-slow-server-on-the-dev-vm), [zone](proofs/README.md#moves-from-cpanel-that-keep-the-old-dns-zone-on-the-dev-vm) |
| Export, the way back | Yes | Rented servers: out of one Sifruno server and into another, never into cPanel |
| Mailboxes from a cPanel server, on the website's Email page | Yes | [Dev VM](proofs/README.md#a-moved-websites-old-mailboxes-on-the-dev-vm), against a stand-in |
| The same out of a cPanel backup file | Yes | [Dev VM](proofs/migrate-mail-file-vm/transcript.txt), with a file cPanel did not make |
| A list of websites from DirectAdmin's or CyberPanel's API | No | |

![A website moves in from a cPanel server, a backup file or another Linux server. What cannot move is named before anything is made. The rest is copied and compared with the old website. A person fixes or accepts a difference, looks at the copy and switches the DNS. Email from cPanel follows. The old server is kept for 14 days, for the way back.](diagrams/move-website.svg)

What the picture stands for:

- **Files and databases are copied once.** The old website keeps running
  during the copy, and what changes there afterwards (an order, a comment,
  an upload) does not come along. Move a website while it is quiet, or
  close it for changes on the old server first, and switch the DNS soon
  after the comparison.
- **Email has later copies.** Once the website is here, its Email page makes
  the mailboxes and brings their old mail, and "Copy new mail" brings what
  arrived on the old server since. That part has its own design, in
  `internal/hostaccounts/README.md` ("Mailboxes from the old server").
- **Before the DNS switch**, the way back is to do nothing: visitors still
  reach the old server. After it, point the DNS back while the old server
  still runs; the panel asks to keep it for 14 days. What visitors changed
  here meanwhile stays here. Later, or to leave for good, the export below
  takes the website with it.

## Why

Plesk Migrator and cPanel's Transfer Tool each import only into their own
panel, from a fixed list of source panels. A hosting company that moves to
Sifruno has websites on cPanel, Plesk, DirectAdmin, CyberPanel, HestiaCP and
plain servers. The first version moved one website from a cPanel server over
root SSH or with the WHM login (`internal/hostaccounts` README, Migration).
This design kept that path and put every other source behind the same
model, so each new source is an adapter and not a new migration engine.

## The model: `internal/sitemodel`

A `sitemodel.Site` is one website as Sifruno will host it, read from any
source. It holds no password, no private key and no file contents; those
stay where the adapter found them (the old server, the uploaded archive)
until a broker step copies them.

| Part | What it holds |
| --- | --- |
| Account | The account name the site keeps, and the disk it used and was allowed |
| Domain | The main domain, its aliases, and whether `www.` answered too |
| Files | Where the site's home and document root are on the source, relative paths only once inside the model |
| Databases | Each database's name, its users with their `mysql_native_password` hashes kept out of the model, the grants, and where its dump comes from |
| Cron | Each job's schedule and command |
| PHP | The source's version string, the version this server runs it with, and the PHP settings (`memory_limit`, `upload_max_filesize` and the like) |
| Certificate | Whether the source has one for the domain, never the key |
| Rules | Access rules and rewrite rules: the `.htaccess` files' verdict, or the nginx lines converted, and the redirects and protected folders they become |
| Not carried | Everything the adapter saw and cannot carry, each with a plain reason and the line or file it came from |

`Site.Check` refuses a model that names something Sifruno cannot host
(a domain or account name outside the rules the wizard uses, a database
name another account owns, a PHP version outside 7.4 to 8.4). An adapter
never drops something silently: what it cannot carry goes into
`NotCarried`, and the panel shows that list before anything is created.

## Adapters

Each adapter fills the model. Every root step stays one of the broker's
fixed, typed operations; adapters that run in the panel only read.

1. **cPanel server.** `internal/cpsource`, `internal/whmsource`,
   the broker's migration operations and `internal/wizard/migrate.go`. The
   wizard now builds a `sitemodel.Site` from the broker's `MigrationPlan`
   (`wizard.cpanelSite`), and the notes about aliases, grants and cron lines
   it could not carry come from the model's `NotCarried`. Its plan, over
   SSH or with the WHM login, lists the old home as the copy reads it
   (`rsync --list-only`, the sender as the account, the copy's excludes)
   into the same model of the home a backup file builds (`cpmove.Home`),
   and judges its links by the backup file's rule (`archiveLinks`, below)
   before anything is made; the files step judges what it staged again.
2. **cPanel backup file.** The person uploads a
   `cpmove-USER.tar.gz` (or `USER.tar.gz`, `backup-…_USER.tar.gz`). The
   panel streams it to the broker (`POST /v1/migrations/archive`), which
   keeps it root-only in the migration's own folder for 24 hours, the
   lifetime an SSH migration has. That folder is in
   `/var/lib/sifruno-mailfile`, beside the broker's state, so that no update
   and no rollback keeps a copy of it. `cpmove.Read` reads it once:
   - the same framing guards as `cpmove.Inspect`: one TAR stream, gzip
     checked, total, per-member and expanded sizes bounded, entry count and
     path length bounded, a context deadline;
   - every name must stay inside the archive (no `..`, no absolute path,
     no duplicate), and no entry may lie below one of the archive's own
     links; hard links, devices and FIFOs are left out, with a note. A
     `.htaccess` that was in force for the website and is a hard link stops
     the read, naming it: without its rules a folder would arrive open;
   - every link of the home is followed among the archive's own entries,
     as the kernel will follow it once the home is copied (through other
     links, `..` from where the path really is, at most 40 links). The
     plan refuses, naming the link, one that leads out of the home, round a
     loop or to nothing the copy holds, a `public_html` that is itself a
     link, and a link in `public_html` to a folder that holds `.htaccess`
     files or links to folders (the tier check converts a folder's rules at
     its own address, not through a link). A link outside `public_html`
     that leads out of the home (an app's links to `/opt/alt` from
     CloudLinux's Python and Node.js selectors) is left out, with one note
     that names it and says to set the app up again here; a `.htaccess`
     above the website is refused instead, because its rules were the
     website's and nothing here can read them. Every other link
     moves as a link, and the files step checks the same again before `cp`.
     The work of placing every name and following every link is charged to
     one budget, so a hostile file stops in bounded time;
   - metadata files (`cp/USER`, `userdata/main`, `userdata/DOMAIN`,
     `cron/USER`, `mysql.sql`, `sslcerts/`, `sslkeys/`, `apache_tls/`,
     `version`) are read into memory with a 1 MiB bound each, and the
     domain's zone file (`dnszones/DOMAIN.db`) with one of 256 KiB;
   - `homedir/` is written through an `os.Root` (Go's confined directory
     handle) into a root-only staging folder, modes without setuid, setgid
     or sticky bits; `mysql/DB.sql` dumps go to the same staging folder.
   From there the copy is the SSH path's: the `.htaccess` scan and
   conversion on the staged copy, protected folders live first, `cp` as the
   site's user, database dumps loaded as the site's user through a
   temporary MariaDB user. The "remove the key" step deletes the archive.
   The parse runs in the broker process, in Go, with no shell and no
   external `tar`; the copy that reaches the tenant's home runs as the
   tenant. A separate unprivileged extraction process is left for later
   (see below).
   **The same upload takes a DirectAdmin user backup**
   (`user.ADMIN.NAME.tar.zst` or `.tar.gz`). `dabackup.Open` tells the two apart by what
   is in the file, never by its name, and `internal/dabackup` reads this one
   into the same model through the same guards. Its package comment lists
   each fact of the layout with the public page it comes from. **No backup
   from a real DirectAdmin server has been read yet**; what two sources or
   DirectAdmin's documentation do not confirm is refused or named as not
   carried.
   - The default domain (`backup/user.conf`) is the website:
     `domains/DOMAIN/public_html` becomes `public_html`, and the old path
     stays as a link to it, so full paths in PHP files and cron jobs still
     work. It cannot stay the real folder: this panel serves `public_html`
     and takes none that is a link. A relative link that left it is written
     anew for the new place; PHP code is not rewritten, and the plan says to
     check it when the domain's folder holds anything DirectAdmin does not
     put there.
   - An `.htaccess` in `domains/` or the domain's folder applied to the old
     website, so the site moves as Compat or not at all, as with one in a
     cPanel home.
     Other domains' files come along in `domains/`, and the plan says they
     are not set up as websites. `backup/home.tar.zst` or `.gz` (the rest of the
     home) is unpacked into the home.
   - Carried: files, databases with their users' password hashes, cron jobs,
     the certificate, redirects and rules in `.htaccess`. The file names no
     PHP version, so the site runs the default one, which the plan says.
   - Not carried, and named: email, FTP accounts, the DNS zone, subdomains
     as websites, DirectAdmin's own redirects, and database privileges
     beyond all of them on the user's own database.
   - `.tar.zst`, which DirectAdmin writes unless it is told otherwise, is
     read with `github.com/klauspost/compress` (approved 2026-12-26), as is
     the `backup/home.tar.zst` in it.
   - Refused: compressed dumps, a zstd file that needs more than 128 MiB of
     memory to unpack, and a backup with files in `non_readable_files`.
   **The same upload takes a CyberPanel website backup**
   (`backup-DOMAIN-DATE.tar.gz`), read by `internal/cyberbackup`, which
   `cyberbackup.Open` tells apart by what is in the file. Its package
   comment lists each fact with the files of CyberPanel's public source it
   comes from. **No backup from a real CyberPanel server has been read yet.**
   - The home `/home/DOMAIN` becomes the account's home, so
     `public_html` stays `public_html`.
   - Carried: files, databases with their users' password hashes, the
     certificate and `.htaccess`. One database a plain `wp-config.php` names
     without the account's prefix (a one-click installer's random name)
     takes the prefix, and `wp-config.php` is changed to the new names.
   - Refused, for the folders the website serves: password protection, an
     access rule, a rule that answers an error (403, 404, 410), a client
     certificate or an included file in `vhost.conf` or `apache.conf`; a
     document root other than `public_html`, or a program that answers for
     the whole website; a backup without the `vhost.conf` that would show
     these. Also compressed dumps, and a backup from an older release laid
     out another way.
   - Not carried, and named: email, DNS, scheduled jobs, child domains as
     websites, the other web server settings (rewrite rules and redirects
     among them), databases without the prefix that no `wp-config.php`
     names, and the change of path from `/home/DOMAIN` to
     `/home/ACCOUNT`.
   **The same upload takes a Plesk backup of one subscription**
   (`backup_DOMAIN_DATE.tar`), read by `internal/pleskbackup`, which
   `pleskbackup.Open` tells apart by what is in the file. Its package comment
   lists each fact with the public page or schema of Plesk's it comes from,
   and what no source says and is assumed. **No backup from a real Plesk
   server has been read yet.**
   - The subscription's folder `/var/www/vhosts/DOMAIN` becomes the account's
     home and `httpdocs` its `public_html`, with a link by the old name.
     Folders beside it stay beside it. The files Apache owned, which Plesk
     keeps in an archive of their own, are the website's here.
   - Carried: files, databases, `.htaccess`, scheduled jobs that run a
     command, the PHP version and the certificate if its file is in the
     backup. The passwords in a Plesk backup are encrypted with a key of the
     old server's, so a database's users cannot come along. The database a
     plain `wp-config.php` names takes the account's prefix, with the
     password that file gives; the file is changed to the new names. Another
     database whose name has the account's prefix moves without its users.
   - Refused, for the folders the website serves: password protection and
     denied addresses that Plesk keeps outside `.htaccess`, and directives
     of the person's own that restrict access, include a file or hand the
     website to a program; a document root other than `httpdocs`; an
     incremental or split backup, settings without files, a backup of more
     than one subscription, and one from Plesk on Windows.
   - Not carried, and named: email, DNS, the subscription's other websites
     (their files come along), FTP and web users, tasks that fetch an address
     or run a PHP script, and other web server settings.
3. **Another Linux server over SSH.** For Plesk, DirectAdmin, CyberPanel,
   HestiaCP and bare servers. The broker signs in with the migration key
   exactly as for cPanel, but reads the web server's own files instead of
   cPanel's API: the Apache (`/etc/httpd`, `/etc/apache2`, DirectAdmin's
   users' folders), nginx (`/etc/nginx`) or OpenLiteSpeed
   (`/usr/local/lsws/conf`, as CyberPanel writes it, and `/etc/openlitespeed`
   with each user's `openlitespeed.conf`, as DirectAdmin writes it) virtual
   hosts, from a
   fixed list of directories, through `internal/sitesource`. A domain
   nginx passes on to Apache (as Plesk, HestiaCP and DirectAdmin run them)
   moves as Apache's site. It finds the domain's `server_name` or
   `ServerName`, its aliases and document root, and the owner of that root.
   WordPress sites name their database in `wp-config.php`; other PHP sites
   get their database name and credentials typed by the person, held in
   memory for the copy only. Files come with rsync, run on the source as
   the document root's owner (never as root unless root owns it); databases
   with `mysqldump` on the source, the password on standard input. Its
   plan lists the document root as the copy reads it (`rsync --list-only`,
   the sender as the owner) into the same model of a home (`cpmove.Home`),
   with an nginx site's converted rules where the copy writes them, and
   judges its links by the rule every Source's links meet (`archiveLinks`)
   before anything is made; the files step judges what it staged again.
   The copy holds that folder alone, so the model is the folder alone and
   a link that climbs out of it is refused, wherever it then leads.
4. **Panel APIs for discovery (not built).** A panel's own API would list
   its accounts and domains for the person to pick from; it would only list,
   and the copy would still go over SSH (3). It is needed less than it was:
   adapter 3 lists every website the old server's own configuration names.
   CyberPanel publishes no API that lists websites.

## Converters into OpenLiteSpeed

Sifruno's OpenLiteSpeed config (`internal/olsweb`) holds domains, the
document root, the PHP version, redirects, protected folders and the
certificate. OpenLiteSpeed reads a site's `.htaccess` rewrite rules itself.

- **Apache `.htaccess`.** `internal/htaccess` decides, file by file, what
  OpenLiteSpeed acts on, and converts the access rules it knows into
  protected folders. The converter here does not change its tiers; it
  reports the refusals in the model's `NotCarried`.
- **nginx.** `internal/sitesource.ConvertNginx` reads a `server` block and
  turns:
  - `return 301|302 URL` (in the server or an exact `location`) into an
    olsweb redirect;
  - `location /path/ { deny all; }` into a closed protected folder;
  - `rewrite REGEX REPLACEMENT [last|break|redirect|permanent]` and the
    `try_files $uri $uri/ /index.php?$args` front-controller form into
    Apache rewrite lines that OpenLiteSpeed reads from the document root's
    `.htaccess`;
  - `root`, `index`, `server_name` and the PHP `location ~ \.php$` block
    into the model's document root, domains and PHP.
  Anything else (`proxy_pass`, `if`, `alias`, `auth_basic`, regex
  locations other than PHP's, nested locations) is refused, naming the
  file, the line number and the directive, so the person sees exactly what
  does not move.
- **PHP settings.** `php_value` and `php_flag` from the root `.htaccess`
  become the site's vhost `phpIniOverride`, written by the root broker
  (below). `disable_functions`, `open_basedir`, settings that name a file
  and every `php_admin_*` line are refused, naming the line. A move from
  another Linux server also carries nginx's `fastcgi_param PHP_VALUE` and,
  for PHP-FPM, the document root's `.user.ini` (PHP settings, "From another
  Linux server"), and a folder's `.htaccess` lines for that folder where
  the old server's mod_php applied them; it carries the root `.htaccess`'s
  lines only where that mod_php applied them too.

## PHP settings

Many cPanel sites set PHP options in `.htaccess` (`php_value memory_limit
512M`), and cPanel's MultiPHP INI Editor writes a block of them for the
DSO and LSAPI handlers. PHP-FPM sites read the same from the document
root's `.user.ini`, where Wordfence's extended protection also loads its
firewall with `auto_prepend_file`.

**How PHP runs here, on a running server** (2026-11-27, a server the
nightly script made, AlmaLinux 9.8, OpenLiteSpeed 1.9.5, LSPHP 8.3.37; a
site made through the installed broker):

- The site's vhost has its own `lsapi` extprocessor,
  `/usr/local/lsws/lsphp83/bin/lsphp`, started through the CGI daemon as
  the account. PHP reports the SAPI `litespeed` and reads
  `/usr/local/lsws/lsphp83/etc/php.ini`.
- `user_ini.filename` is `.user.ini`, but the lsphp processes'
  environment has no `LSPHP_ENABLE_USER_INI` (only `PHP_LSAPI_CHILDREN`,
  `LSAPI_AVOID_FORK` and LSAPI's padding), and PHP reads a `.user.ini`
  only when it is `on` (php-src `sapi/litespeed/lsapi_main.c`). A
  `.user.ini` in the document root with `memory_limit = 77M` and an
  `auto_prepend_file` changed nothing after a restart: `memory_limit`
  stayed 128M and the file did not run.
- A `php_value upload_max_filesize 33M` line in `.htaccess` changed
  nothing (2M), as OpenLiteSpeed reads only rewrite rules there.
- A `phpIniOverride` block written into the site's `vhconf.conf` with
  `php_value` and `php_flag` lines set every value it named, read back
  through PHP: `memory_limit` 256M, `upload_max_filesize` and
  `post_max_size` 64M, `max_execution_time` 120, `max_input_vars` 3000,
  `display_errors` 1 (`php_flag ... on`), `short_open_tag` 0 (`off`),
  `date.timezone` Europe/Berlin, `error_reporting` 32767,
  `session.cookie_httponly` 1, `session.gc_maxlifetime` 7200. The site's
  code could still change `memory_limit` with `ini_set`, as with Apache's
  `.htaccess` lines.
- PHP's access levels for every setting on the list below are 6
  (`PHP_INI_PERDIR`) or 7 (`PHP_INI_ALL`); `disable_functions`,
  `sendmail_path`, `allow_url_fopen` and `file_uploads` are 4
  (`PHP_INI_SYSTEM`). The server's `maxReqBodySize` is 2047M.

**The one way:** the root broker writes the settings into the vhost's
`phpIniOverride` (`internal/olsweb` phpini.go), not a `.user.ini`.
Turning on `LSPHP_ENABLE_USER_INI` for every site would apply every
`.user.ini` in every folder of every site, with whatever it sets, outside
the settings and limits the broker checks; it is not done.

**What converts** (`internal/htaccess` phpsettings.go): a `php_value` or
`php_flag` line of the root `.htaccess`, at its top level or inside
`<IfModule>` sections Apache reads, of `memory_limit`,
`upload_max_filesize`, `post_max_size` (sizes), `max_execution_time`,
`max_input_time`, `max_input_vars`, `max_input_nesting_level`,
`max_file_uploads`, `session.gc_maxlifetime`, `session.cookie_lifetime`,
`default_socket_timeout`, `pcre.backtrack_limit`, `pcre.recursion_limit`,
`error_reporting` (whole numbers, -1 where PHP takes it),
`display_errors`, `display_startup_errors`, `log_errors`, `html_errors`,
`short_open_tag`, the session cookie flags (On, Off, 1 or 0),
`output_buffering`, `zlib.output_compression` (either) and
`date.timezone` (a time zone name). The later line for a setting wins; at
most 32 settings. cPanel's `session.save_path` for its own session folder
does nothing here (this server's PHP keeps sessions in its own), and Off
for a setting PHP 5.4 or 7.0 removed does nothing on either server; neither
refuses.

**What refuses, naming the line:** `auto_prepend_file`,
`auto_append_file`, `include_path`, `sendmail_path`, `session.save_path`
and any value that names a file or folder; `open_basedir` and
`disable_functions`; every `php_admin_value` and `php_admin_flag`; any
other setting or value; and a setting in a `<Files>` or `<If>` section,
or in an `<IfModule>` that is negated or names LiteSpeed, which applied to
part of the site only, or only when its condition held. Wordfence's
mod_php block is refused at its `php_value auto_prepend_file` line, not as
an access rule. A folder's `.htaccess` lines where the root's would
convert are the folder's (`Finding.FolderPHP`, gathered into
`SiteConversion.FolderLines`): the site stays Native for them, and the
move decides from the old server's PHP whether they carry for the folder
("PHP settings for single folders" below). The root's lines that convert
are kept as lines too, with their `<IfModule>` sections
(`SiteConversion.RootLines`): a move from cPanel carries them all, as
before, and a move from another Linux server only those its old server's
PHP applied (below).

**Limits the server keeps:** `memory_limit` is written no larger than
the account's memory, the address space each of its lsphp processes gets
(`AccountLimits.MemoryMiB`, 1024 MiB unless a plan says otherwise; -1
becomes that too), and the plan names a larger one as a note.

**On a move:** the copy puts the settings into the recorded set with the
converted redirects and error pages (`placeFiles`, `setSiteFolders`),
live before `cp` makes the files reachable. The document root's
`.user.ini` comes with the tier check: an `auto_prepend_file` or
`auto_append_file` there is a note that keeps the cutover gate closed
until a person accepts it, because the file it ran (often a firewall) does
not run on the copy. The proof reads every carried setting back through
PHP on the old server and the copy
(`docs/proofs/real-server-2026-11-25/migrate-php-settings.txt`).

**From another Linux server** (adapter 3): PHP-FPM applied more than the
root `.htaccess` there, and the copy carries it, by the same list and
refusals (`htaccess.CarryPHP`, which the model's `sitemodel.PHP` uses too):

- nginx's `fastcgi_param PHP_VALUE`, as the website's PHP location
  received it: its own last one, else the server block's when the
  location sets no `fastcgi_param` and includes none of `fastcgi_params`,
  `fastcgi.conf` and `snippets/fastcgi-php.conf`, else the `http` block's
  last one when the server block sets none either (nginx inherits array
  directives only from the nearest level that sets any,
  `ngx_http_fastcgi_merge_loc_conf`; 2026-12-08). The `http` block is read
  with the files it includes, from nginx's one top-level `http` block;
  where it cannot be read whole, or an earlier `PHP_VALUE` there is
  replaced by a later one, the plan says which line was not carried.
  PHP locations that hand PHP different values and a value with an nginx
  variable are not carried, and the plan names the line. `PHP_VALUE` that
  ran a file before or after every script is a warning, as the
  `.user.ini`'s is.
- nginx's `fastcgi_param PHP_ADMIN_VALUE`, by the same rule for which
  level's lines reach the PHP location (2026-12-08). PHP-FPM applies a
  request's `PHP_VALUE`, then its `PHP_ADMIN_VALUE`, which sets the
  setting at system level and locks it (`init_request_info` in
  `sapi/fpm/fpm/fpm_main.c`), so where both name one the admin value
  wins whatever the lines' order. The copy carries it locked, as a
  pool's `php_admin_value`, and a `.user.ini` line for that setting is
  not carried: it did nothing there. A `[PATH=...]` or `[HOST=...]` line in
  either value does not limit the lines after it: PHP-FPM drops the
  section line and applies the rest to every request, so the rest is
  carried. All of this was seen on nginx 1.24 with PHP-FPM 8.3.6
  (`docs/proofs/server-move-certs-admin`).
- The document root's `.user.ini` (`htaccess.UserINISettings`), read as
  PHP reads INI: quoted values, `;` comments, `#` lines skipped, Off and
  On words, `error_reporting` constant expressions, names exactly as
  written; a `[PATH=]` or `[HOST=]` section is not carried. Only when the
  old server's PHP for the site is PHP-FPM (`ServerSite.PHPSource` or
  `PHPPass`): mod_php never read it, so the plan then says it was not
  carried. The preflight fetches it, and every folder's `.user.ini`, with
  the `.htaccess` files.
- PHP settings for single folders below the document root (2026-12-09),
  `htaccess.FolderPHP`, one set per folder path. There are three sources:
  - mod_php: the virtual host's literal `<Directory>` sections for a folder
    and the folder's own `.htaccess` (2026-12-11), merged in Apache's
    order (`sitesource.ModPHPFolders`): shorter path first, a folder's
    sections in configuration order, then its `.htaccess`;
  - PHP-FPM, or LSPHP with `LSPHP_ENABLE_USER_INI=on`: each folder's
    `.user.ini` (`htaccess.UserINIFolderPHP`, at most 64 files read);
  - OpenLiteSpeed: a context for a folder below the document root whose
    only setting is `phpIniOverride` (`OLSSite.PHPFolders`).

  A `php_admin` line, the pool's, the virtual host's or a folder's above,
  and nginx's `PHP_ADMIN_VALUE` lock their setting. A `.user.ini` line
  for a locked setting did nothing and is noted. For OpenLiteSpeed, a
  `.user.ini` at or above a context's folder beats the context's
  `php_value` (`htaccess.LayFolderPHP`, as LSPHP applies them).
  `htaccess.BoundFolderPHP` keeps at most 16 folders and 128 settings and
  names the rest. The plan lists each folder's settings, and the copy
  writes one OpenLiteSpeed context per folder, only while the folder
  exists (`olsweb` phpfolders.go; the broker's check in
  `hostaccounts/phpfolders_web*.go`).

  A folder's `.htaccess` `php_value` and `php_flag` lines count only where
  the old server's PHP applied them (`sitesource.HtaccessFolderPHP`).
  Apache gives those two lines to a `.htaccess` only through PHP's module,
  which declares them for it, and only mod_php applies them: PHP-FPM, CGI
  and FastCGI PHP read no `.htaccess`. So:
  - from a mod_php site, a line at the top of the file, or inside
    `<IfModule>` sections that all held, carries for its folder. The
    sections are decided from Apache's list of loaded modules
    (`httpd -M`), which names every module loaded by the time Apache reads
    a `.htaccess`: `<IfModule mod_php7.c>` on a PHP 8 server, or
    `<IfModule lsapi_module>` where that module is not loaded, did nothing,
    and the plan says so; a section the move cannot decide is a note that
    whether the line applied is not known. A line that names a file PHP
    ran before or after every script is a warning, as a `<Directory>`
    line's is;
  - from a PHP-FPM site, each file is one note: the lines did nothing for
    the website's PHP. Where Apache loaded no module that reads
    `php_value` (no PHP module, no CloudLinux `lsapi_module`), a line
    outside such a section made Apache answer every request for the folder
    with 500 ("Invalid command 'php_value'"); that file is a warning
    instead, since the copy serves the folder;
  - from a site whose handler does not show which PHP ran, each file is a
    note that whether its lines applied is not known; OpenLiteSpeed and
    nginx read no PHP settings from a `.htaccess`, and the plan says so;
  - a move from cPanel, over its API or from a backup file, does not read
    which handler ran the site: Apache's PHP module (DSO), mod_lsapi and
    LiteSpeed apply the lines, and PHP-FPM, CGI, FastCGI and suPHP do not.
    None carries, and the plan names each file;
  - a `php_admin_value` or `php_admin_flag` line in a `.htaccess` is
    refused: Apache answers the folder with 500 ("php_admin_value not
    allowed here").

  Before that, a move from another Linux server works out which folders'
  `.htaccess` files Apache read, and which lines it let them hold, from
  the `AllowOverride` and `AllowOverrideList` lines of the main server's
  and the virtual host's `<Directory>` sections (`sitesource`
  apacheoverride.go). Apache merges those sections by how deep their
  folder is, the virtual host's after the main server's for the same
  folder, and the last line for a folder sets anew. A `<DirectoryMatch>`
  or `<Directory ~>` is merged after the `.htaccess` files are read, so
  it decides nothing; a `<Directory>` path with `*` or `?` is matched
  part by part. For each folder's file:
  - `AllowOverride None` and no `AllowOverrideList`: Apache never read
    the file. Its PHP lines did nothing, so none carries, and the plan
    names the file and the line that kept Apache from reading it. Its
    other rules still carry, and the plan warns of the file
    (`sitesource.UnreadHtaccess`): the copy would apply rules the old
    server ignored, so a person checks them before cutover;
  - `Options` allowed (`All`, `Options` or `Options=...`), or the list
    names the directive: the lines count as above;
  - read, but neither allows the line (`FileInfo` alone, say, or no
    `AllowOverride` line at all, which Apache 2.4 takes as allowing no
    directive): Apache answered every request for the folder with 500
    ("php_value not allowed here"). None of the file's PHP lines carries,
    and the file is a warning, as for "Invalid command". With
    `Nonfatal=Override` Apache skipped the line instead, and the plan
    names it;
  - not known: Apache's list of the files it reads was not had, a file it
    read was not, a `<Directory>` path the move does not match (with `[`
    or a variable it does not know), a condition it cannot decide (an
    `<IfDefine>`), or the site's virtual hosts disagree. The lines count
    as read, as the scan takes them, and the plan says once for each file
    that whether Apache read it is not known.

  The root `.htaccess`'s `php_value` and `php_flag` lines are judged by
  the same code on a move from another Linux server
  (`sitesource.HtaccessRootPHP`, 2026-12-12), for the website instead of
  a folder: the `AllowOverride` lines that held for the document root
  decide whether Apache read the file and let it hold the lines, the
  `<IfModule>` sections and the PHP that ran the site decide whether they
  applied, and `htaccess.RootPHPSettings` makes the site's settings from
  the lines that applied, the later line winning. So under PHP-FPM, inside
  an `<IfModule mod_php7.c>` on a PHP 8 server, or where `AllowOverride
  None` held for the document root, the lines did nothing, carry nothing,
  and the plan says why; where `AllowOverride` did not allow them
  (`FileInfo` alone, or no `AllowOverride` line at all), or no loaded
  module reads them, Apache answered every request for the website with
  500, and the plan warns of it (with `Nonfatal`, Apache skipped the line,
  and the plan says so). A top-level line and a later one for the same
  setting inside `<IfModule mod_php7.c>` carry the top-level one on PHP 8,
  as Apache applied it. Under mod_php the merge stays the virtual host's
  lines, then the root `.htaccess`'s, then the folders'.

  Two cases differ from a folder's on purpose. The root `.htaccess`'s
  lines have always been carried, while a folder's were not before
  2026-12-11, so where the move cannot tell whether a root line applied it
  keeps carrying the line as written and says it cannot tell, rather than
  drop a setting a mod_php site relied on: an Apache site whose PHP handler
  it does not know (no `proxy:` handler, nothing that shows mod_php, as
  when it did not read the main server's configuration) carries the lines
  with one note per file; a line inside an `<IfModule>` it cannot decide
  (Apache's list of loaded modules not read, or a module it cannot tell)
  carries with a note. Where it cannot tell whether Apache read the file
  (the main server's configuration not read, a `<Directory>` path with
  `[`, an `<IfDefine>`, virtual hosts that disagree), the lines carry as
  read with a note, as a folder's do. An OpenLiteSpeed site's root lines
  carry nothing, each setting a note, as before, and nginx reads no
  `.htaccess` (the move leaves the files out). A root `.htaccess` that
  holds only PHP lines is no longer an `UnreadHtaccess` warning when
  Apache never read it: the note on its lines says so.

  Seen on Apache 2.4.58 with mod_php 8.3.6, and with PHP-FPM 8.3.6 behind
  `proxy_fcgi` and no PHP module (2026-12-11); `AllowOverride` and
  `AllowOverrideList` on Apache 2.4.58 with mod_php 8.3.6 (2026-12-12);
  the root `.htaccess`'s lines on Apache 2.4.58 with mod_php 8.3.6 and
  with PHP-FPM 8.3.6 (2026-12-12).

  Seen on:
  - Apache 2.4.58 with mod_php 8.3.6;
  - nginx 1.24 with PHP-FPM 8.3.6;
  - OpenLiteSpeed 1.9.5 with LSPHP 8.3

  (`docs/proofs/folder-php`).
- The website's PHP-FPM pool's `php_value`, `php_flag`, `php_admin_value`
  and `php_admin_flag` lines (`htaccess.FPMPoolSettings`, 2026-12-08).
  The pool is the one that listens where `fastcgi_pass` or the Apache
  handler points, or the server's only pool for an Apache virtual host
  without a handler. `FPMPoolsCommand` reads each PHP-FPM's main
  configuration where its distribution or panel keeps it (RHEL's
  `/etc/php-fpm.conf`, Debian's `/etc/php/X.Y/fpm/php-fpm.conf`, Remi's
  `/etc/opt/remi/phpXY/php-fpm.conf`, Plesk's
  `/opt/plesk/php/X.Y/etc/php-fpm.conf` and DirectAdmin's
  `/usr/local/phpXY/etc/php-fpm.conf`) and follows its `include` lines as
  PHP-FPM does (2026-12-08): each line's files, sorted, before the next
  line, at most five files deep, a relative name below the folder PHP was
  built for. One pool stays open across the files: an included file's
  lines before its first section belong to the pool open at the include
  line, the lines after the include line to the last section the included
  files opened, and a section named like an earlier pool, in any case, is
  that pool again (`fpm_conf.c`). The command stays one fixed string: an
  include value is followed only when it is a plain path below `/etc`,
  `/opt/plesk/php`, `/usr/local/phpXY` or DirectAdmin's users'
  `php-fpmXY.conf` files, an include line inside a DirectAdmin user's file
  (which that user may change) is not followed, a link there is skipped,
  and at most 1000 files are read. Each include line not followed is a
  note naming its file and line. A pool folder whose main configuration
  is not where its distribution keeps it is read file by file, as
  before. A relative `listen` is read below the pool's `prefix`, with
  `$pool` replaced, as Plesk writes them. For one setting, the first line
  of its kind PHP-FPM reads wins (`fpm_conf_set_array` puts each line
  ahead of the earlier ones), and each carried setting names the file it
  stands in. A `php_admin` line wins over a
  `php_value` one, and a `.user.ini` cannot change it. The values are read
  as a `.user.ini`'s are. A `php_flag` takes only what PHP-FPM starts with.
  A name with spaces in its brackets set nothing. `$pool` and `${ENV}`
  values, and the security settings, are not carried, and the plan names
  the line. Where the old server kept its error log, sessions, caches and
  temporary files gets one note: this server's PHP keeps the site's in
  its own folders. A handler no pool file listens at gets a note that its
  settings are not known. So do several pools and a virtual host that
  names none, and two pools that listen at the address the handler names
  (only one of them can listen there).
- An OpenLiteSpeed virtual host's `phpIniOverride` (CyberPanel and
  DirectAdmin), read as
  LSPHP applies it (`htaccess.OLSPHPSettings`, 2026-12-08): `php_value`,
  `php_flag`, `php_admin_value`, then `php_admin_flag` lines, the last
  line for a name winning and taking its kind; the name lower-cased; a
  pair of surrounding quotes dropped; a flag `1` for On or 1, else `0`.
  Variables (`$VH_ROOT` and the others) are replaced first. LSPHP hands
  each value to PHP unread, so a constant expression such as
  `E_ALL & ~E_NOTICE` was not evaluated there; the values carry by the
  same rule as a pool's. A `php_admin` line locks the setting, as a
  pool's does. `engine` off refuses the site: LSPHP answered every PHP
  file with Forbidden. The `.user.ini` counts only when the LSPHP
  program's environment sets `LSPHP_ENABLE_USER_INI=on`, which
  CyberPanel's does not and DirectAdmin's `httpd-phplimits.conf` does
  (an `env` line in a file an `include` line names counts), and a
  `.htaccess` PHP line never counts:
  OpenLiteSpeed does not read them. The plan names each such line as not
  carried. PHP reads `error_reporting` with C's `atoi`, so a value that
  is not a number was the number at its start there, 0 for
  `E_ALL & ~E_NOTICE` (the website reported no errors), and its
  not-carried note says which. This reading comes from OpenLiteSpeed's
  and LSAPI's source, and was checked on a real OpenLiteSpeed 1.9.5
  with LSPHP 8.3.37 (2026-12-08, `docs/proofs/server-openlitespeed`):
  every setting the plan carries is the value LSPHP applied.
- An Apache virtual host's `php_value`, `php_flag`, `php_admin_value` and
  `php_admin_flag` lines, when the website's PHP was mod_php
  (`htaccess.ApachePHPSettings`, 2026-12-08). The site's PHP counts as
  mod_php when its virtual host hands PHP files to no PHP-FPM proxy and no
  other PHP handler, and has such a line at its top level: `httpd -S`,
  which the move runs already, exits on a line no loaded module takes, so
  Apache had a PHP module loaded. Of the virtual host's lines for one
  name the last wins, whatever its kind, and a `php_admin` line locks the
  setting (`real_value_hnd` and `merge_php_config` in php-src
  `sapi/apache2handler/apache_config.c`). The root `.htaccess`'s
  `php_value` goes over the virtual host's `php_value` but not its
  `php_admin` line, so a `.htaccess` line for a locked setting is not
  carried and the plan names both lines. A line in the virtual host's
  `<Directory>` section for its document root, or for a folder above it
  (`/` included, a plain path counted as Apache cleans it: `//`, `/./`
  and `..` as `path.Clean` reads them), applied to the whole site, over
  the virtual host's top-level lines wherever it stands and under the
  root `.htaccess` (Apache's "How the sections are merged"), so it
  carries; such sections merge with the main server's by the length of
  their path. A line inside a `<Directory>` for a folder below the
  document root, a `<Files>`, `<Location>` or `<If>` section, or their
  Match forms, applied to part of the site only and is not carried. A
  `<Directory>` with a wildcard or a regular expression, or a
  `<DirectoryMatch>`, applied to as much of the site as its pattern
  matched; the move does not match it against the site's folder, so its
  line is not carried and the plan says whether it applied is not known.
  A line inside `<IfModule>` for PHP's own module (`mod_php.c` or
  `php_module` for PHP 8, `mod_php7.c` or `php7_module`, `mod_php5.c` or
  `php5_module`, matched exactly) applied when its condition held: the
  move asks Apache which modules it loads (`httpd -M`, mod_so's
  `dump_loaded_modules`) and carries the line exactly then. A line for
  another PHP version's module, or under `!` for the loaded one, did
  nothing, and the plan says so. Where Apache lists no modules, the move
  takes the version from the virtual host's sections when they name one
  version only, with a note asking a person to check, and leaves the line
  not known otherwise. A line inside any other `<IfModule>`, `<IfDefine>`
  or `<IfVersion>` applied only if its condition held, which the move does
  not decide: it is not carried, and the plan names the line. On a site
  whose PHP is PHP-FPM the
  lines did nothing (mod_php runs only the scripts handed to it), and the
  plan says so. `php_admin_flag engine off` refuses the site: Apache sent
  its PHP files as text. For a mod_php site no PHP-FPM pool's settings and
  no `.user.ini` carry: mod_php read neither. Where a server's own
  configuration hands PHP to PHP-FPM beside a loaded mod_php (Debian's
  `php8.x-fpm.conf` enabled by hand), the lines did nothing there although
  the rule takes the site as mod_php; the plan asks a person to check the
  carried settings before cutover. On Apache 2.4.58 with mod_php 8.3.6
  and PHP-FPM 8.3.6 (`docs/proofs/server-move-modphp-pools`), every
  setting the plan carries is the value and lock PHP applied, and every
  line PHP applied that the copy does not carry is named in the plan. The
  same holds for the lines in these sections
  (`docs/proofs/server-move-apache-sections`, 39 checks): a virtual host
  written for PHP 7 on that PHP 8 carries none of its
  `<IfModule mod_php7.c>` lines, which PHP did not apply.

For one name, the later wins, in PHP-FPM's order:

1. the root `.htaccess`, only where the move cannot tell which PHP ran the
   site (an Apache site whose handler it does not know): PHP-FPM reads no
   `.htaccess`, so where the old server's Apache handed PHP to PHP-FPM
   its lines did nothing, carry nothing, and the plan names them, or warns
   where Apache, with no PHP module loaded, answered the website with 500
   ("Invalid command 'php_value'"; `sitesource.HtaccessRootPHP`);
2. the pool, when a worker starts (`fpm_php_apply_defines`);
3. `PHP_VALUE`, at the start of each request (`init_request_info`), which
   also goes over a `php_admin` line: it changes the value and leaves the
   lock (`fpm_php_zend_ini_alter_master` sets `modifiable` only for
   `ZEND_INI_SYSTEM`), so the setting carries locked with `PHP_VALUE`'s
   value;
4. `.user.ini`, which PHP reads later in the request
   (`php_request_startup`), except for a setting the pool set with a
   `php_admin` line.

The plan's list of what converts names the file each setting came from.
`docs/proofs/server-php-settings/transcript.txt` runs nginx 1.24 and
PHP-FPM 8.3.6 with `PHP_VALUE` and the `.user.ini`, and every value the
plan carries is the one PHP applied.
`docs/proofs/server-fpm-pool-settings/transcript.txt` adds a pool, with
all four layers. All ten values the plan carries are the ones PHP-FPM
applied. On 43 pool cases, Sifruno's reader and PHP-FPM's:

- agree on 30;
- differ on 7 the copy refuses on purpose;
- differ on 4 where a setting names the old server's own folders;
- differ on 2 `php_flag` values PHP-FPM 8.3.6 does not start with.
  PHP-FPM 8.2.19, 8.3.7 and later take those two, and the reader follows
  them.

A setting the pool or the OpenLiteSpeed virtual host set with a
`php_admin` line carries locked (`PHPSetting.Admin`, 2026-12-08): the
copy writes it as `php_admin_value` or `php_admin_flag` in the vhost's
`phpIniOverride`, which LSPHP sets as the administrator's, so the site's
`.user.ini` and its own `ini_set` cannot change it, as on the old server.
The plan's line for it says so. The lock adds no name or value: the
settings this server keeps for itself stay refused, and a locked
`memory_limit` is still at most the account's memory. A record written
before the lock reads as unlocked.
`docs/proofs/server-move-leftovers/transcript.txt` runs that block on
OpenLiteSpeed 1.9.5 with LSPHP 8.3.37: `ini_set` was refused for the two
locked settings and changed the two others, while the same settings
written as `php_value` and `php_flag`, as before, let it change all four.
The same proof runs a `PHP_VALUE` in nginx 1.24's `http` block against
six websites on PHP-FPM 8.3.6: each website's carried `memory_limit` is
the one PHP-FPM applied.

A PHP-FPM worker keeps the `PHP_VALUE` one request set for the requests
it serves after it: in that proof's first run, a website whose nginx
sent none answered with the 123M another had just set, until each
request had a fresh worker (`pm.max_requests = 1`). On a server where
websites share a pool, a website without `PHP_VALUE` may then have run
with another's values. The copy carries what nginx sent the website
itself.

## PHP versions

Many of the sites to move run PHP 7.4, 8.0, 8.1, 8.2 or 8.4, and the
installer ships LSPHP 8.3 only. Jev chose (0.57) to install a site's own
version rather than move every site onto 8.3.

**What happened before** (2026-11-27, a server the nightly script made,
AlmaLinux 9.8, OpenLiteSpeed 1.9.5): a PHP 8.2 site moved here went
through its account step, then stopped at the web step with the account
in `recovery_required` (the apply "differs from what the broker
recorded"), and every later change to that account was refused. It ran
only after `lsphp82` was installed by hand and the broker restarted.

**What LiteSpeed's repository offers** (read with `dnf` on the same
server, 2026-11-27): `lsphp74` 7.4.33, `lsphp80` 8.0.30, `lsphp81`
8.1.34, `lsphp82` 8.2.36, `lsphp83` 8.3.37 and `lsphp84` 8.4.28 (and
8.5 and 8.6, which are not on the list yet). One version with the
installer's extensions (common, mysqlnd, gd, mbstring, xml, opcache,
intl, zip, process, bcmath, pdo) resolves to 12 or 13 packages of 35 to
41 MB. PHP 8 has curl and json in `lsphpNN-common`; 7.4 has json in its
own `lsphp74-json`, so 7.4's set adds it. `lsphpNN-pecl-imagick` pulls
189 packages, about 600 MB (ImageMagick 6 from EPEL and 7 from Remi),
and is left out. On AlmaLinux 9 `/usr/bin/dnf` is a link to
`/usr/bin/dnf-3`, a root-owned Python script.

**Support upstream** (php.net/eol.php, read 2026-12-01): 7.4 reached its
end of life on 2022-11-28, 8.0 on 2023-11-26 and 8.1 on 2025-12-31; PHP
fixes no security problem in them any more, and LiteSpeed's 7.4.33 and
8.0.30 are their last releases. They are on the list so a moved site
keeps working while its owner updates it, not as a choice for new
websites: the New website wizard offers 8.1 to 8.4 as before.

**The one way:** the broker installs a version (`POST /v1/php/install`,
hostaccounts README, PHP versions): one of `olsweb.PHPVersions` (7.4 to
8.4) at a time, with that version's fixed package set, through
`/usr/bin/dnf-3 --assumeyes --quiet install` with no shell, a fixed
environment, its own process group and at most 10 minutes. It journals
an intent before dnf runs and the result after, in its own bucket; an
intent with no result reads as interrupted when the broker starts again.
Any other version is refused before anything is journaled or run.
`SetWeb` refuses a version whose `lsphp` is not installed (409
`php_missing`) before anything is journaled, so no path leaves an account
in recovery for this.

**On a move:**

- The summary says, before anything is made, which version the old site
  runs (cPanel's `php_get_vhost_versions` package, a backup file's
  userdata `phpversion`, or the PHP-FPM a site's virtual host names on
  another server), the version the copy keeps, and whether this server
  has it. `ea-php74` and `ea-php80` are 7.4 and 8.0 exactly; an older one
  runs on 7.4 and a newer one on 8.4, with a note.
- When the version is not installed, the summary asks:
  - **install it** (`php: "install"`, the default), so the site keeps its
    version: the move's PHP step, before the account step, installs it
    through the broker. A failed install makes nothing.
  - **use the nearest installed version** (`php: "nearest"`): the oldest
    installed version newer than the site's (code written for 8.0 more
    often runs on 8.1 than on 7.4), else the newest older one. Nothing is
    installed; a note says the site may not work the same and keeps the
    cutover gate closed until someone accepts it.
- The web step checks the version again before `SetWeb` and refuses one
  that is gone, so a site never falls into recovery for this.

**Website settings:** a site's Settings page lists the versions installed
on the server and, for an admin, installs another from the same list
(`POST /api/v1/websites/php-versions`); a site can then change to it.

The proof is `proof.sh migrate-cpanel php`
(`docs/proofs/real-server-2026-11-25/migrate-php-versions.txt`).

## The old server's DNS zone

A move changes no DNS record. It keeps the zone file the old server had for
the domain, and the person takes over the records they need later, on the
website's Domains and SSL page, once this server hosts the domain's DNS
(issue #159).

- **Where it comes from.** A backup file holds it in
  `dnszones/<domain>.db`. Over SSH the broker's plan asks WHM API 1's
  `export_zone_files`, and with the WHM login the panel asks it. cPanel's
  public page says that the function is off where the server's DNS role is,
  and a cPanel support article names it from version 96 on.
- **Where it is kept.** The panel keeps the text, at most 256 KiB, as
  `wizard/zones/<job>.zone` in its state folder (0600), beside the job
  records, not in them: a panel before this version refuses a job record
  with a field it does not know. It is deleted with the website, with the
  job, and when the move fails. The broker keeps no copy.
- **When it cannot be had** (an older server, the DNS role off, a zone past
  the bound or empty), the move goes on. A note says why and what to do, and
  keeps the cutover gate closed until someone accepts it, as every note does.
- **When a backup file holds none for the domain**, nothing went wrong:
  cPanel's `pkgacct` leaves zones out when asked to (`--skipdnszones`), and
  Sifruno's own export has none. The page says so under "What will not move,
  or moves differently", with where to get the zone file instead, and the
  move's first step says it too. It is no note, so the gate can open.
- **Taking records over.** "Records from the old server" shows the kept
  text in the same preview as any zone file: what is new, there already,
  replaces something or is left out, and why. The server judges the text
  again at the write, which goes through the broker's `SetDNSRecords`, one
  record set at a time. The website's own addresses stay here, and an MX
  record that names the domain itself, as cPanel writes it, is offered
  under a name that keeps the old server's address, so mail still arrives.
- **What it is not.** It is the old server's own zone. A domain whose name
  servers were elsewhere, such as Cloudflare's, had other records in use;
  the page says so and takes that host's export instead.

Another Linux server's zone, and the zones of a backup's other domains, are
not kept.

## Export: the way back

`cpmove.Write` writes a Sifruno website as a cPanel-format backup:
`cpmove-USER/` with `version`, `homedir_paths`, `cp/USER`, `userdata/main`,
`userdata/DOMAIN`, `homedir/` (the account's home, links as links, only the
account's own entries, no `.ssh`), `mysql/DB.sql` and `mysql/DB.create`,
`mysql.sql` (each database user's grant lines with its hash), `cron/USER`,
and, only when the person asks, `apache_tls/DOMAIN` with the certificate
and its key. The layout follows cPanel's public "Backup Tarball Contents"
page and the `restorepkg` page's accepted names. cPanel says the layout can
change and is not an integration endpoint, so a restore into a real cPanel
server is not certified until it has been tried on one. `cpmove.Read` reads
every archive `cpmove.Write` makes (the round-trip test).

The broker's export operation (`internal/hostaccounts/README.md`, Export)
writes the file in a root-only folder, dumping each database as the site's
user, within the free space margin, 32 GiB and two hours, and removes it
after one complete download or 24 hours. "Download as a cPanel backup" on a
website's Backups page starts it, shows its progress and offers the file
once over the panel's HTTPS, to an admin or the website's own customer, not
to an API token. The return test
(`docs/proofs/real-server-2026-11-25/export-return.txt`) exports a
WordPress site and a PHP site on one server and moves each file back in
through "cPanel backup file" on another: the files, rows, wp-config.php,
database user and hash, PHP version, cron and certificate arrive the same.
The www. alias in the file comes back as the site's www form: like every
moved website whose old site answered for www., the move adds
`www.<domain>` to its Domains as an alias, so the certificate this server
gets names it.

## UI

"Move a website here" (`/websites/move`) opens from the Websites page or
the command palette (Ctrl+K) and starts with one question: where is the
website now? Three cards answer it, and the choice goes into the address
(`?from=cpanel`, `archive` or `server`, and for a server `&source=<id>`
once it is connected), so a reload resumes the same step:

- **cPanel server** ("Sign in with WHM, or run one line as root"): either
  the WHM login (address, then root's API token or password; a
  certificate this server does not trust is shown with its SHA-256
  fingerprint to compare and trust first), or "No WHM login? Use SSH"
  (address and port, then one line to run as root there). Steps: Connect,
  Confirm the key (WHM) or Add the key (SSH), Choose, Copy and compare,
  Cutover.
- **Backup file** ("Upload a backup file from cPanel, DirectAdmin, CyberPanel or Plesk"):
  Upload (up to 32 GiB, with progress and Stop the upload), then Check
  what the backup file holds (website, www. alias, hosting account,
  databases, PHP, how long the file is kept, and what will not move).
  Stop and delete the file removes it. Steps: Upload, Check, Copy and
  compare, Cutover.
- **Another Linux server** ("Apache or nginx with PHP-FPM, or
  OpenLiteSpeed (CyberPanel or DirectAdmin), over SSH as root"): Connect,
  then Confirm the key (nothing is sent before), then Add the key one of
  three ways
  (run one line as root, root's password, or a private key root accepts;
  a password or key is used once and not kept),
  then Choose: each website the server's own config names, with its web
  server, files, PHP, database and certificate, "This website cannot move
  as it is" with each refused line, and what will not move. Steps:
  Connect, Confirm the key, Add the key, Choose, Copy and compare,
  Cutover.

Each step is one card: a step bar (the current step and "Step 2 of 5" on
a phone), a title, at most one line, the step's form, and "How this
works" folded at the end. Where PHP is not installed here, the choice
(install it, or run the nearest installed version) comes before the
Move button. "Stop and remove the key" asks first, then deletes the
move's key here and on the old server, and says which. Above the cards,
"Remove N move keys from old servers" lists each key line the panel
could not prove removed, with its server, port and line, and a Done
button.

A started move has its own page (`/websites/move/<job>`): a heading that
says where it stands (Moving, is copied, stopped), a status light, one
line with the next thing to do, and the move's route (Old server, Copy,
Compare, Cutover) with the point it is at lit. Once copied, the page
shows the comparison with the old website in plain words and counts,
Compare again, "Mark ready for Cutover" while Cutover is allowed, and
"Accept the differences" with a reason while it is locked; "Check before
Cutover" lists the move's notes and tables whose rows differ, and "Look
at the copy before Cutover" gives the hosts file line. Once ready, "Point
the domain at this server" lists the DNS records to change, the address
they point to, to leave email records as they are, and to keep the old
server for 14 days. Beside it, Steps (folded) and the move's Activity.
A stopped move shows what happened, why and the next step, with "Start a
new move".

Errors say what happened, why and what to do next; the old server's own
output stays under Technical details.

## Security

- Every uploaded archive and every remote answer is untrusted: each read is
  bounded in bytes and time, and every name is checked before use.
- Credentials typed by the person (database passwords for a non-WordPress
  site, the WHM login) stay in the panel's memory for that move only and
  go to the broker on standard input or in a request body, never in a
  process argument, a log, a job record or the state directory.
- Nothing new runs as root outside a typed broker operation. The broker's
  operations for this design are `POST /v1/migrations/archive`, the generic
  source's read, installing one PHP version (`POST /v1/php/install`) and the
  export (`POST /v1/accounts/{id}/export`); files and databases reach the
  account through the existing copy steps. Mailboxes have their own
  (`POST /v1/accounts/{id}/mail-move/…`).
- Commits that touch the broker, migration or credentials say
  "needs human review".

## What was built, and when

- The model (`internal/sitemodel`) and the cPanel adapter onto it.
- The backup file adapter end to end: `cpmove.Read`, the broker's
  `POST /v1/migrations/archive` and its copy steps, the panel's upload
  route, the move job, and the first question in "Move a website here".
- The nginx converter (`sitesource.ConvertNginx`), and the reading half of
  the SSH adapter: Apache virtual hosts (`ParseApache`) and wp-config.php
  (`ParseWPConfig`).
- The export writer (`cpmove.Write`), with a round trip through
  `cpmove.Read`, the broker's export operation and "Download as a cPanel
  backup" on a website's Backups page.
- PHP settings from the root `.htaccess` carried into the site's
  `phpIniOverride` on a move from a cPanel server or backup file, and the
  `.user.ini` firewall note.
- On a move from another Linux server (2026-12-08), nginx's
  `fastcgi_param PHP_VALUE`, the document root's `.user.ini` and the
  website's PHP-FPM pool's `php_value[...]` lines too (PHP settings, "From
  another Linux server").
- Panel servers on a move from another Linux server (2026-12-08): a
  domain nginx passes on to Apache moves as Apache's site, each nginx
  line in front judged (a note, or a refusal that names the line); the
  PHP-FPM pools and PHP programs in Plesk's and DirectAdmin's folders; and
  CyberPanel's OpenLiteSpeed virtual hosts (`sitesource.ParseOLS`), with
  their PHP version, folder, names, certificate and PHP settings. Every
  website here closes every hidden name but `/.well-known/`
  (`olsweb`'s `denyRules`), as HestiaCP's nginx does for every site.
  `docs/proofs/server-panel-servers/transcript.txt` runs a Plesk-shaped
  nginx 1.24, Apache 2.4.58 and PHP-FPM 8.3.6: the broker lists the site
  as Apache's and finds its pool in `/opt/plesk/php/8.3`, and all eight
  settings the plan carries are the ones PHP-FPM applied. Beside a real
  nginx with HestiaCP's hidden-file location, every name it closes is
  closed here too. `docs/proofs/server-openlitespeed/transcript.txt`
  runs CyberPanel-shaped virtual hosts on a real OpenLiteSpeed 1.9.5 and
  LSPHP 8.3.37: every PHP setting the plan carries is the one LSPHP
  applied, `engine` off and rewrite rules in the virtual host are
  refused, and the hidden-file rules close on OpenLiteSpeed the 15 paths
  of 20 their unit test closes, and no others.
- What a move from another Linux server still left behind (2026-12-08):
  a `PHP_VALUE` in nginx's `http` block, a `php_admin` lock, now kept on
  the copy, and a certificate in Plesk's, DirectAdmin's or HestiaCP's
  folder (the SSH adapter's choices, "Certificates in a panel's folder").
  `docs/proofs/server-move-leftovers/transcript.txt` runs the first two on
  nginx 1.24 with PHP-FPM 8.3.6 and on OpenLiteSpeed 1.9.5 with LSPHP
  8.3.37; the certificates are covered by unit tests only.
- PHP settings and servers a move from another Linux server read since
  (2026-12-08): an Apache virtual host's PHP lines for a mod_php site,
  PHP-FPM's main configurations and the pool files their `include` lines
  name, and DirectAdmin's OpenLiteSpeed. For DirectAdmin, `OLSConfigCommand`
  also prints `/etc/openlitespeed` (since DirectAdmin 1.690), its `conf.d`
  and each user's `/usr/local/directadmin/data/users/USER/openlitespeed.conf`,
  and `ParseOLS` follows `include` lines as OpenLiteSpeed's `plainconf.cpp`
  does, only to files the command printed. A domain's `NAME-80` virtual
  host (public_html) and `NAME-443` one (private_html, a link to
  public_html since DirectAdmin 1.650) are one website served from
  public_html, with a note to check private_html, and the https one's
  notes are said once. A virtual host that serves `/var/www/html` (the
  server's own name, DirectAdmin's pages) or answers for a shared address
  by number is refused; DirectAdmin's web-application contexts from
  `httpd-alias.conf` and a rewrite rule that proxies to
  `http://dainternal/` are named and not carried. DirectAdmin's virtual
  hosts hand `.inc` files to LSPHP; every website here now refuses `.inc`
  with 403, as PHP's other suffixes (`olsweb`'s `denyRules`), and the plan
  names them. The layout comes from DirectAdmin's and LiteSpeed's public
  documentation only, cited in `sitesource/ols.go`; no DirectAdmin file
  was read. `docs/proofs/server-move-modphp-pools/transcript.txt` runs the
  three on Apache 2.4.58 with mod_php 8.3.6, PHP-FPM 8.3.6 and a
  DirectAdmin-shaped OpenLiteSpeed 1.9.5 with LSPHP 8.3.37 written for the
  proof: every setting the plan carries is the value and lock PHP applied,
  every line PHP applied that the copy does not carry is named, including
  a pool behind an include line outside `/etc`, and `/config.inc` and
  `/includes/db.INC` answer 403 on OpenLiteSpeed with Sifruno's rules
  (41 checks). No real DirectAdmin server was run.
- PHP versions 7.4 to 8.4 (PHP versions, above): the broker's install
  from a fixed list, the summary's choice on every source, the move's PHP
  step and its check before the web step, and the install on a website's
  Settings page.
- The SSH adapter end to end (adapter 3, the third answer to "where is the
  website now?"): the broker reads the web server's own view of its
  configuration (`nginx -T`, `httpd -S` or `apache2ctl -S`, then each
  virtual host file), PHP-FPM's pools and versions, each document root's
  owner and wp-config.php, through `sitesource`'s fixed commands
  (hostaccounts README, "From another Linux server"). An nginx site's
  converted rules are written as the `.htaccess` files the copy's own scan
  converts, so they reach OpenLiteSpeed and verify as an Apache site's do;
  the `.htaccess` files nginx never read stay behind. The panel adds the
  move's key with root's password or a private key (`internal/keyinstall`)
  besides the command the admin runs, and shows each website's summary
  before anything is made.

Choices made for the SSH adapter (2026-11-27), each reversible:

- **Database names here.** Sifruno names an account's databases and users
  `<account>_...`, and a plain server's are not, so a WordPress site's
  database `wordpress` becomes `<account>_wordpress` and its user `wpuser`
  `<account>_wpuser` (`sitemodel.Database.SourceName` keeps the old name).
  The user keeps its password: the broker makes its mysql_native_password
  hash from wp-config.php's `DB_PASSWORD` and keeps neither, and the copy
  points the staged wp-config.php at the new names (`DB_NAME`, `DB_USER`,
  `DB_HOST` 'localhost'), changing nothing else.
- **Where the password is not readable.** A site with no wp-config.php
  moves its database when the person types the database's name, its user
  and the user's password on the Move page (all three or none). The panel
  holds them in memory for that move only: the page sends them once, as
  `database_name`, `database_user` and `database_password`, and clears
  them; the move job hands them to the broker's plan and to the database's
  copy as `typed_database` and drops them when the run ends, and no job
  record holds the password. The broker proves the database is the
  site's exactly as it does with wp-config.php's values (not the server's
  own schema, not root, the typed user signs in with the typed password,
  and has a grant on that database), and proves it again before the
  dump. Sifruno does not change such a site's configuration, so the plan
  names the database and user it gets here under the account's prefix,
  to put in the site's configuration before cutover, or says both names
  are kept when they start with the account's name already. Seen on
  MariaDB 10.11.14 (`docs/proofs/server-move-chain-db`). A WordPress
  site whose `DB_` values are built from code or the environment, or a
  database on another server, still moves without its database, and the
  summary says so before anything is made; the person copies it by hand.
- **Who reads the files.** rsync's sender, and the reads of wp-config.php,
  run as the document root's owner (`runuser -u`), as root only when root
  owns the folder; a document root outside `/var/www`, `/srv`, `/home` and
  `/usr/share/nginx/html` is refused, so a vhost pointed at `/` or `/etc`
  cannot hand system files to a tenant. A link on the way to the document
  root, or a folder on the way that another user could swap for one, is
  refused, and a root-owned document root holding anything another user
  can change is refused, so a tenant cannot lead root's reads elsewhere.
- **Whose database.** wp-config.php is the tenant's file, and the dump runs
  as the database's root, so the database it names moves only when the
  site proves it is its own: not one of the server's own schemas, its
  user not the database's root, and the named localhost user signs in to
  the old server's database with the password wp-config.php gives and has
  a grant on that database. The sign-in runs over the move's SSH against
  the database's local socket, the password on standard input, so it
  holds for MySQL 8's `caching_sha2_password` as for
  mysql_native_password.
- **Two web servers.** A domain nginx passes on to an Apache virtual host
  for the same name, at the address and port that host listens on
  (Plesk's proxy mode, HestiaCP, DirectAdmin's nginx_apache), moves as
  Apache's site (2026-12-08). A line in front that answered requests
  before Apache saw them refuses it, naming the line. A domain that
  OpenLiteSpeed and nginx or Apache both name is refused, since which one
  answers depends on where each listens, as are two blocks for one domain
  that serve it differently.
- **`.htaccess` from an OpenLiteSpeed server.** OpenLiteSpeed applied only
  the rewrite rules of a website's `.htaccess` files. This server also
  applies the other lines it converts (access rules, headers, error pages
  and redirects), so lines that did nothing on the old server act here.
  The plan says so, and to check the converted lines before the move.

- **Certificates in a panel's folder** (2026-12-08). Besides
  `/etc/letsencrypt`, `/etc/pki`, `/etc/ssl` and the web servers' own
  folders, root reads a certificate or key directly in Plesk's
  `/usr/local/psa/var/certificates` or `/opt/psa/var/certificates`, or in
  a DirectAdmin user's `/usr/local/directadmin/data/users/USER/domains`
  (`DOMAIN.cert`, `.key`, `.cacert`, `.ca`, `.combined`,
  `.cert.combined`); a website's user owns neither folder. Plesk keeps
  the key, the certificate and its CA's in one file: an Apache block
  without `SSLCertificateKeyFile` takes the key from the certificate
  file, as mod_ssl does, and the file is read once and parted into the
  certificates and the one private key (none, or two, refuses, naming the
  file). HestiaCP's files sit in the user's own home
  (`/home/USER/conf/web/DOMAIN/ssl`), where the user could put a link in
  root's way, so root reads HestiaCP's copy of them instead,
  `/usr/local/hestia/data/users/USER/ssl/DOMAIN.EXT`, once `stat` shows
  every folder on the way and the file root's, no link, and written by
  root alone; else the certificate step refuses, naming the part that
  failed. VestaCP's templates name the older layout
  `/home/USER/conf/web/ssl.DOMAIN.EXT`, also in the user's home, so root
  reads VestaCP's copy `/usr/local/vesta/data/users/USER/ssl/DOMAIN.EXT`
  by the same checks. A Plesk nginx
  block's `ssl_client_certificate` no longer refuses the site: nginx asks
  visitors for a certificate only under `ssl_verify_client`, which still
  refuses it. This comes from each panel's documentation, forums and
  source; no Plesk, DirectAdmin, HestiaCP or VestaCP server was run.
  VestaCP's folders were made in a container with the modes its installer
  gives them, and the broker's own `stat` read them
  (`docs/proofs/server-move-certs-admin`).
- **A chain in Apache's chain or CA file** (2026-12-08). mod_ssl sends
  the certificates of `SSLCertificateChainFile` whenever it is set, even
  over a chain in the certificate file, of which it then reads only the
  first certificate (`ssl_init_server_certs`); without one, the
  certificate file's own chain; without that, the chain OpenSSL builds
  from `SSLCACertificateFile` (`ssl_add_cert_chain`). The certificate
  step reads those files by that rule, from the same folders and with the
  same checks as the certificate, and installs the shortest chain that
  verifies, without the root. A file it needs but cannot use (outside the
  folders, missing, over 64 KiB such as a system CA bundle, with no
  certificate or more than 16) stops the step, naming the file and the
  line, and says to put the chain in the certificate file. Beside a
  certificate file with a chain of its own, the step goes on with that
  chain. Where Apache sent a broken chain, such as the root as the chain
  file over a certificate file with the leaf and the intermediate, the
  copy installs the whole chain those files hold. `SSLCACertificatePath`,
  a folder, is a note. This replaces the `DOMAIN.cacert` that was guessed
  beside a DirectAdmin `DOMAIN.cert`: DirectAdmin's Apache names it in
  `SSLCACertificateFile`, and its nginx names `DOMAIN.cert.combined`. Seen
  on Apache 2.4.58 with OpenSSL 3.0.13 (`docs/proofs/server-move-certs-admin`).
- **A chain Apache's main server sets** (2026-12-08). A virtual host
  that names no `SSLCertificateChainFile`, `SSLCACertificateFile` or
  `SSLCACertificatePath` takes the main server's, as mod_ssl merges them
  (`modssl_ctx_cfg_merge`). The listing asks Apache which files it reads
  (`httpd -t -D DUMP_INCLUDES`, Apache 2.4.23 and later), reads those in
  its configuration folders in one command, and walks them in Apache's
  order: the last main line wins, a line in `<IfModule ssl_module>` or
  `<IfModule mod_ssl.c>` counts, and a line in a `<VirtualHost>` or
  directory section does not. The certificate step then reads the file
  that line names, by the rule above, and a refusal names the line ("at
  /etc/httpd/conf/httpd.conf line 15"). A line under any other condition,
  a file that was not read, or an Apache that lists no files is a note on
  each site it may concern, and the move goes on as before. A virtual
  host's own line wins over the main server's. Seen on Apache 2.4.58 with
  OpenSSL 3.0.13 (`docs/proofs/server-move-chain-db`).
- **A certificate Apache's main server sets, and relative paths**
  (2026-12-08). A virtual host that turns TLS on (`SSLEngine on` or
  `optional`, its own or the main server's) and names no
  `SSLCertificateFile` gets the main server's last one and the
  `SSLCertificateKeyFile` in the same place of its list, as mod_ssl merges
  them by position (`modssl_ctx_cfg_merge_certkeys_array`, Apache 2.4.8
  and later); the plan's note names the lines they came from. A virtual
  host that sets no `SSLEngine` gets no certificate, and one on an https
  port while a certificate holds for it is a note. A relative certificate,
  key, chain or CA path is read below the last `ServerRoot` the
  configuration sets, as mod_ssl reads it; without one (Debian and Ubuntu
  build theirs in) the plan names the line and asks for a full path, and
  a `pkcs11:` name stays as written. Seen on Apache 2.4.58 with OpenSSL
  3.0.13 (`docs/proofs/server-move-apache-sections`).
- **The PHP handler Apache's main server sets** (2026-12-08). Which PHP
  ran an Apache website is decided by the handler its PHP files get, and
  the server's own configuration often sets that outside the virtual
  host: Debian's `php8.x-fpm.conf` hands them to PHP-FPM's socket even
  beside mod_php, RHEL's `php.conf` to `/run/php-fpm/www.sock` unless
  mod_php is loaded, and DirectAdmin's main configuration to its
  `webapps` pool. The listing reads the main server's `SetHandler` and
  `AddHandler` lines for PHP files in the files Apache reads, at the top
  level and in `<Files>`, `<FilesMatch>`, `<Directory>` and `<IfModule>`
  sections. A section for a module holds when Apache's list (`httpd -M`)
  names it and, for a shared module, its `LoadModule` line was read
  first. It merges them under the virtual host's lines as Apache does:
  the virtual host's top-level lines over the main server's, then
  `<Directory>`, then `<Files>` and `<FilesMatch>` (the main server's,
  then the virtual host's), then `<Location>`, then `<If>` last; a
  `SetHandler` wins over an `AddHandler`. Where the main server hands PHP
  to PHP-FPM, the website's pool is the one at that socket and its
  settings are carried, and the virtual host's mod_php lines are named as
  having done nothing there. Where it hands PHP to mod_php, the plan names
  that line, and the PHP version is the one the module's file names
  (Debian's `libphp8.3.so`); RHEL's `modules/libphp.so` names none, so the
  server's only PHP-FPM of the same major version is taken, with a note to
  check it. A line under a condition the listing cannot judge, or a
  pattern it cannot read, is a note, and the virtual host's own lines
  decide as before. Plesk's dedicated PHP-FPM for a domain is read from
  `/var/www/vhosts/system/DOMAIN/etc/php-fpm.conf` when root owns it and
  every folder on its way, with no link; its pool listens below its
  `prefix`. That file names no PHP version, and Plesk starts it with the
  `/opt/plesk/php/X.Y` chosen for the domain, so the site takes the
  server's only PHP version, or none with a note to check it in Plesk.
  Seen on Apache 2.4.58 with mod_php 8.3.6 and PHP-FPM 8.3.6
  (`docs/proofs/server-move-main-php`).
- **The PHP version Plesk starts a domain's own PHP-FPM with**
  (2026-12-08). Plesk starts that PHP-FPM with a systemd unit of its own,
  `plesk-phpXY-fpm_DOMAIN_N.service` in `/lib/systemd/system` on Debian
  and `/usr/lib/systemd/system` on RHEL, whose `ExecStart` runs
  `/opt/plesk/php/X.Y/sbin/php-fpm -c .../etc/php.ini --fpm-config
  .../etc/php-fpm.conf` (public Plesk forum posts; no Plesk server was
  read). The pools' read prints, from the unit folders root owns with no
  link on the way, each such unit that is root's own regular file, at most
  1000, with its `ExecStart` lines. A site takes X.Y when every unit that
  hands PHP-FPM its pool's file runs the same version; a unit whose command
  uses systemd's quoting, specifiers or variables, or several commands,
  keeps the earlier rule. Drop-in files beside a unit are not read. The
  `php.ini` the unit names is not carried: Plesk writes it as a whole
  `php.ini`, the version's own with the service plan's and the domain's
  settings merged in, so the domain's lines cannot be told from the
  server's, and the domain's settings are in the pool's `php_value` and
  `php_admin_value` lines, which win over it (seen on PHP-FPM 8.3.6
  started as the unit starts it). The plan names the file.
- **Apache's main-server PHP lines for a mod_php site, and `AddType`**
  (2026-12-08). mod_php merges a request's PHP settings from Apache's
  main server's top level, then the virtual host's top level, then the
  `<Directory>` sections in order of depth, the main server's first for
  the same folder, and a `php_admin_` line keeps its setting from any
  later line. The listing now reads the main server's `php_value`,
  `php_flag`, `php_admin_value` and `php_admin_flag` lines at the top
  level, in an `<IfModule>` that holds and in a `<Directory>` for the
  site's document root or a folder above it, at most 128, and merges
  them in that order under the virtual host's and the root `.htaccess`'s
  lines. A setting the main server locked with a `php_admin_` line is
  kept and a virtual host's or `.htaccess`'s change to it is named as not
  carried. A line that tells PHP where the old server keeps its own error
  log, sessions, caches or temporary files (RHEL's `php.conf` sets
  `session.save_path` and `soap.wsdl_cache_dir` under `/var/lib/php`) is
  named and not carried, so this server's own folders hold. A main-server section for part of
  the site, or under a condition the listing cannot judge, is a note.
  `AddType application/x-httpd-php .php`, which makes mod_php PHP's
  handler when no `SetHandler` or `AddHandler` gives one, now counts as
  mod_php in the main server and the virtual host; an `AddHandler` for
  `.php` still goes over it. Seen on Apache 2.4.58 with mod_php 8.3.6
  (`docs/proofs/server-move-main-phpvalue`).
- **mod_php's version from the package that installed it** (2026-12-08).
  RHEL's `LoadModule php_module modules/libphp.so` names no PHP version,
  and the server's only PHP-FPM of the module's major version was taken,
  with a note to check it. The move now asks the old server's package
  manager which package installed each `libphp*.so` in
  `/etc/httpd/modules`, `/usr/lib64/httpd/modules` and
  `/usr/lib/httpd/modules`, after following its links (`readlink -f`, then
  `rpm -qf --qf '%{NAME} %{VERSION}'`), and only when a mod_php site has no
  version yet. It finds the file Apache loads below the `ServerRoot` read
  before the `LoadModule` line. The website takes PHP X.Y when one package
  installed that file, the package is PHP's (`php`, or Remi's `phpXY-php`
  of the same version), its version is X.Y.Z, and its major version is the
  module's Apache lists (`httpd -M`). CentOS 7's `php` owns `libphp5.so`,
  AlmaLinux 8's `libphp7.so` or `libphp.so`, and Remi's collections a link
  such as `libphp82.so` into `/opt/remi/php82` (package headers read with
  `rpm -qp`); RHEL 9 builds no mod_php. Otherwise the earlier rule holds,
  and its note now says why the package did not decide. Seen with rpm
  4.18.2 on stand-in packages laid out as these
  (`docs/proofs/server-move-modphp-version`); no RHEL server was read.
- **A virtual host's `<Directory>` above its document root** (2026-12-08).
  A virtual host's own `<Directory>` for a folder above its document root,
  `/` included, written as a plain path, applies to every file of the
  site, as one for the document root does. Its PHP lines now carry, merged
  with the main server's `<Directory>` sections by the length of their
  path as Apache does (`ap_core_reorder_directories`): a longer path over
  a shorter one wherever each stands, and for one folder the main server's
  before the virtual host's; a `php_admin_` line in a shorter path still
  locks its setting. One for a folder below the document root stays a
  note. Seen on Apache 2.4.58 with mod_php 8.3.6
  (`docs/proofs/server-move-modphp-version`).
- **mod_php's version for a site its virtual host makes mod_php**
  (2026-12-08). A site whose PHP ran in mod_php only because its virtual
  host has `php_value` lines (no line of the main server hands PHP files
  to a handler) took the server's only PHP-FPM, and the move asked rpm,
  which knows nothing of Debian's module folder. It now takes the version
  Debian's `libphpX.Y.so` names under the same rule as a site the main
  server hands to mod_php (the name's major version is the module's
  `httpd -M` lists, or the list was not read), before the move decides to
  ask rpm, with the note naming the file and its `LoadModule` line; when
  nothing names it, it falls back as that site does. Seen on Apache 2.4.58
  with mod_php 8.3.6 (`docs/proofs/server-move-modphp-notes`).
- **A `<Directory>` path as Apache cleans it, and a pattern section's
  note** (2026-12-08). `dirsection` in httpd's `server/core.c` makes a
  `<Directory>` path canonical with `apr_filepath_merge`, which on Unix
  reads the path alone as Go's `path.Clean` does; Apache matches the
  cleaned path, not a symbolic link's target. A virtual host's
  `<Directory /var/www//>`, `<Directory /var/./www>` or
  `<Directory /var/www/blog/..>` now counts as that folder, carried and
  merged by the length of its clean path. A wildcard `<Directory>`,
  `<Directory ~>` or `<DirectoryMatch>` had a note saying it applied
  "there only"; Apache matched `/var/www/bl*` and `^/var/www/blog` to every
  page of a site at `/var/www/blog/public` and `/var/www/zz*` to none, so
  the note now says whether it applied is not known, as the main server's
  note does. Seen on Apache 2.4.58 with mod_php 8.3.6
  (`docs/proofs/server-move-modphp-notes`).
- **mod_php's version from the version PHP built into its library**
  (2026-12-08). When rpm names no PHP package for the `libphp*.so` Apache
  loads (a PHP built from source, or a copy no package owns), the move now
  reads the version PHP built into that file. PHP sends
  `X-Powered-By: PHP/X.Y.Z` from `SAPI_PHP_VERSION_HEADER` in
  `main/SAPI.h`, a string compiled into the library. The read command
  prints, for each file `readlink -f` leads to, at most two distinct such
  strings (`grep -a -o`). It also lists Debian's `/usr/lib/apache2/modules`,
  where a PHP built from source installs `libphp.so`, `libphp7.so` or
  `libphp5.so`, for this string only. rpm's package still decides first. The
  website takes PHP X.Y when the file holds exactly one string, it reads as
  X.Y.Z, and X is the major version of the module Apache lists; the note
  names the file and its `LoadModule` line. Otherwise the earlier rule
  holds, and its note says why the file did not decide. Seen on AlmaLinux
  9.9 with Remi's `php` and `php82-php` 8.2.36 and a copy of their
  `libphp.so` that no package owns; batch 8's rpm read, run on the same
  machine, named both real packages as its stand-ins did
  (`docs/proofs/server-move-modphp-define`).
- **Apache's `Define` variables** (2026-12-08). `${NAME}` in the lines a
  move reads now takes the value Apache gave it: a `<Directory>` path (the
  main server's and a virtual host's), a virtual host's `DocumentRoot`,
  `ServerName` and `ServerAlias`, the handler lines (`SetHandler`,
  `AddHandler`, `RemoveHandler`, `AddType`) with their `<Files>` and
  `<FilesMatch>` sections, and the `php_*` lines. Apache puts the value in
  as it reads each line, before it cuts the line into words
  (`ap_build_config_sub` in `server/config.c`, `ap_resolve_env` in
  `server/core.c`): one pass from the left, the name ends at the first
  `}`, its case does not count, and `Define` and `UnDefine` run as they
  are read, so a `Define` counts only for the lines after it, wherever it
  stands (`set_define` in `server/core.c`); `Define NAME ""` gives no value,
  as `Define NAME` does (`invoke_cmd` in `server/config.c` passes an empty
  second word as none). The move follows the same
  order through the files Apache read. Where it cannot know the value,
  the line is read as written, as before, and the note names the variable
  and the reason: used before its `Define`, taken away by `UnDefine`, set
  only in Apache's environment, defined in a section whose condition the
  move does not decide or inside `<Macro>`, in a file Apache read and the
  move did not, or a value Apache would split or unescape after putting it
  in. A `DocumentRoot` whose variable is not known is never guessed: the
  website does not move, and the note says which line to change on the old
  server. Seen on Apache 2.4.58 with mod_php 8.3.6 on Ubuntu 24.04 and on
  Apache 2.4.62 with mod_php 8.2.36 on AlmaLinux 9.9, 23 of 23 checks on
  each (`docs/proofs/server-move-modphp-define`).
- **`Define` values from `httpd -S`** (2026-12-11). Where the move cannot
  follow a `Define` (it stands in a file the move does not read, or a
  macro's `Use` runs it), it takes the value from the table that `httpd -S`,
  which the move already runs to list the virtual hosts, prints at its end:
  `Define: NAME=VALUE` for a name with a value and `Define: NAME` for one
  without (`core_dump_config` in `server/core.c`, the same in each of the 28
  releases from 2.4.0 to 2.4.66 read for it). The table holds the values
  Apache had once it read its whole configuration, so the move takes one
  only at a line after which nothing can change it: no `Define` or
  `UnDefine` the move read for that name, and no file or line the move could
  not read, stands at or after the line. It takes none that a
  `-D NAME=VALUE` on Apache's command line could have printed (those come
  before `Define: DUMP_RUN_CFG`), none Apache warned it had no value for
  (`AH00111`), none the table prints two values for (a name that holds `=`
  prints like a name and a value), and none that holds a space, a quote, a
  backslash Apache may read as an escape, or a `${` kept as written. A name
  the table prints without a value had none at the line either. `httpd -S`
  does not run as the service does: it adds the names `DUMP_VHOSTS` and
  `DUMP_RUN_CFG`; on RHEL it runs without the `OPTIONS` and `-DFOREGROUND`
  the systemd unit adds; and it runs with the move's SSH session's
  environment (Debian's `apache2ctl` reads `/etc/apache2/envvars` and passes
  `APACHE_ARGUMENTS` to `-S` as to `start`, so those are the same there). So
  the move decides no `<IfDefine>` from the table, and takes no value for a
  name whose `Define` stands in an `<IfDefine>` or takes in a variable the
  move does not know, nor for any name once a file it could not read stands
  in an `<IfDefine>`. Each note on a variable the table holds says what it
  prints and why that was not taken. Out of reach still: a file the move
  does not read whose lines run otherwise under the service than under
  `httpd -S` (an `<IfDefine>` on a name only the service passes, or a
  variable of the service's environment in a `Define` value), and a `Define`
  there whose name holds `=` when Apache gave no warning for it. Seen on
  Apache 2.4.58 on Ubuntu 24.04, with `apache2 -S` and `apache2ctl -S` from
  test configurations; not yet run on AlmaLinux 9.

### Not built yet

The panel API client for DirectAdmin's list of websites (CyberPanel
publishes no API for listing websites; the move reads its OpenLiteSpeed
configuration instead). PHP settings a move from another Linux server still
leaves behind, each named in the plan:

- an Apache virtual host's PHP lines in a section for part of the site
  other than a literal `<Directory>` for a folder below the document root
  (`<DirectoryMatch>`, a wildcard, `<Location>`, a section inside a
  folder's `<Directory>`), or under a condition other than PHP's module;
  the main server's `<Directory>` for a folder below the document root;
  and a folder's `.htaccess` PHP line in an `<IfModule>` for a module the
  move cannot tell from Apache's list of loaded modules;
- an Apache line whose variable the move cannot give a value: one set
  only in Apache's environment (Debian's `/etc/apache2/envvars`, RHEL's
  `/etc/sysconfig/httpd`), or by a `Define` the table `httpd -S` prints
  cannot vouch for at that line: one where a file the move does not read
  comes later, such as certbot's `options-ssl-apache.conf`, which each
  virtual host certbot set up includes, so every line before the last of
  those keeps its note; one in an `<IfDefine>`; or one the move read
  after the line;
- a pool behind an include line the move does not follow (outside the
  folders only root writes, in a DirectAdmin user's own file, or a
  relative one in Plesk's per-domain `php-fpm.conf`), and the
  `etc/php.ini` Plesk starts a domain's own PHP-FPM with, whose own lines
  cannot be told from the server's;
- PHP's version for mod_php where Apache loads it from a file without
  one (RHEL's `modules/libphp.so`), the old server's package manager
  names no PHP package for that file and the file holds no single
  version of the module's major version, on a server with several
  PHP-FPM versions of that major version.

A move from cPanel carries no folder's `.htaccess` PHP lines: it does not
read the site's PHP handler yet (whmapi1 `php_get_vhost_versions` gives
`php_fpm` for each virtual host, and `php_get_handlers` the handler of
each PHP version), and names each file in the plan; it takes every
`.htaccess` as read, since it does not read Apache's `AllowOverride`
either, and carries the root `.htaccess`'s PHP lines as written. A move
from another Linux server reads `AllowOverride` for the `.htaccess` PHP
lines only, a folder's and the root's. It still carries the other rules
of a file Apache never read, with a warning. It also judges a file's
other rules by `AllowOverride`, `AllowOverrideList` and the directives'
declarations in httpd 2.4.58, and warns of three cases. A `RewriteRule`
under `AllowOverride AuthConfig` made Apache answer the folder with 500.
A line whose module Apache did not load did the same, unless
`Nonfatal=Unknown` held. A line `Nonfatal` made Apache skip did nothing.
The move still carries the rules in each case. It does not yet judge a
line inside or after an `<IfModule>` or another conditional section, or
after a `<RequireAll>`, `<RequireAny>` or `<RequireNone>`, because the
scan does not record which section holds a line.
Where it cannot tell whether a root `.htaccess` PHP line applied (the main
server's configuration not read, a PHP handler it does not know, an
`<IfModule>` it cannot decide), it carries the line as written with a
note, as before, rather than drop a setting the site relied on; a folder's
line is not carried then.

## Not in this design yet

- Running the archive's extraction in a separate process as an unprivileged
  user. The parse is memory-safe Go, confined by `os.Root`, into a
  root-only folder; a second process would also contain a parser bug.
- A second copy of the files and databases just before the DNS switch, for
  what changed on the old website after the first.
- Mail as part of the move itself: the mailboxes of a cPanel server, or
  out of its backup file, come afterwards, on the website's Email page. Those
  of another Linux server, and those in a DirectAdmin, CyberPanel or Plesk
  file, do not come.
- FTP accounts, PostgreSQL and addon or sub-domains with their own document
  roots: listed in `NotCarried`.
- Plesk's own API and HestiaCP's API for discovery: their servers are moved
  with the SSH adapter.
