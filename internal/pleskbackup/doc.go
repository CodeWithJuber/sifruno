// Package pleskbackup reads a backup of one Plesk subscription, the .tar file
// Plesk's Backup Manager hands out, into the same website model and the same
// Sink as a cPanel backup file (internal/cpmove, docs/migration-design.md).
// No backup from a real Plesk server has been read yet: the layout below
// comes from Plesk's public pages and published XML schemas, all read
// 2026-12-30. None of Plesk's programs was downloaded, run or looked into,
// and no other importer's code was used.
//
// Where the facts come from:
//
//	[structure] https://support.plesk.com/hc/en-us/articles/12377966554135-Local-backup-structure-in-Plesk-for-Linux
//	[files]     https://support.plesk.com/hc/en-us/articles/12377245154583-What-files-are-created-during-backup-procedure
//	[layout]    https://docs.plesk.com/en-US/obsidian/advanced-administration-guide-linux/backing-up-restoring-and-migrating-data/restoring-data/defining-objects-for-restoration/backup-file-structure.68850/
//	[extract]   https://support.plesk.com/hc/en-us/articles/12376927199895-How-to-extract-files-from-a-Plesk-backup-archive
//	[onedb]     https://support.plesk.com/hc/en-us/articles/12377479818135-How-to-restore-a-user-database-from-a-Plesk-backup
//	[upload]    https://support.plesk.com/hc/en-us/articles/12377454652823-How-to-upload-a-Plesk-xml-tar-xml-zip-backup-file-to-Plesk-Backup-Manager
//	[tail]      https://talk.plesk.com/threads/plesk-backups-corrupt.364715/
//	[sql]       https://talk.plesk.com/threads/how-to-restore-a-users-database-without-plesk.366406/
//	[xsd12]     https://installer.plesk.com/PSA_12.0.18/microupdates/MU76/common/PMM/plesk.xsd
//	            and .../MU46/common/PMM/pmm-common.xsd
//	[xsd17]     https://installer-win.plesk.com/PANEL-WIN_17.8.11/microupdates/MU22/panel/common/plesk-utils/PMM/pmm-common.xsd
//	[handlers]  https://docs.plesk.com/en/for-hosters-and-providers/cli-linux/using-command-line-utilities/php_handler-php-handlers/
//	[websettings] https://talk.plesk.com/threads/where-is-the-nginx-apache-settings-in-the-backup.342410/
//	            and https://talk.plesk.com/threads/after-migration-403-forbidden.342717/
//	[apache]    https://docs.plesk.com/en/administrator-documentation/website-management/web-servers/apache-and-nginx-webservers/apache-and-nginx-settings/
//	[vhost]     https://docs.plesk.com/en/for-hosters-and-providers/advanced-admin-linux/virtual-hosts-configuration/website-directory-structure/virtual-host-structure-linux/
//	[conf]      https://docs.plesk.com/en/for-hosters-and-providers/advanced-admin-linux/virtual-hosts-configuration/virtual-hosts-and-hosting-types/virtual-host-configuration-files/
//
// The facts:
//
//   - A downloaded backup is one plain TAR; Plesk on Windows makes a ZIP
//     [upload]. Plesk writes data of its own behind the TAR's end, which its
//     staff call normal [tail].
//   - Its files are named backup_WHAT_DATE.EXT, DATE being ten digits. Two
//     dates mean an incremental backup. A split one adds .tar1, .tzst1 and so
//     on [files, structure, upload].
//   - A subscription's backup holds backup_info_DATE.xml, the settings of all
//     of it; backup_user-data_DATE, the subscription's folder; the same
//     folder's files that Apache owns in backup_apache-files_DATE;
//     backup_domainmail_DATE, backup_conf_DATE and more; and the folders
//     databases/NAME, sites/NAME and .discovered [structure, files]. In a
//     backup of a customer or a server it lies in domains/DOMAIN,
//     clients/LOGIN/domains/DOMAIN or resellers/LOGIN/... [structure, layout].
//   - Folder names in it are cut to 47 characters for domains and sites, and
//     to 25 for everything else [structure].
//   - The archives inside are TARs in zstd (.tzst), or in gzip (.tgz) before
//     Plesk 18.0.40, or bare [files, extract].
//   - A database's dump is an archive with one SQL text file in it, whose
//     name has no extension [onedb, sql].
//   - The settings file's root is migration-dump. domain holds the main
//     domain, its aliases, databases and certificates, and in phosting its
//     web hosting: the system user with its scheduled tasks, protected
//     folders (pdir), PHP and web server settings, and the other websites of
//     the subscription [xsd12, xsd17]. A value may be written in base64.
//   - The passwords there are encrypted with a key of the old server's, or of
//     the person's own (encryption-type) [xsd12, xsd17].
//   - /var/www/vhosts/DOMAIN is the subscription's folder: httpdocs is the
//     main website, a subdomain or another website has a folder beside it,
//     and the folders of a chroot, logs and error pages are there too
//     [vhost].
//   - A PHP handler named plesk-phpNN-... is PHP N.N from Plesk; cgi, fastcgi,
//     fpm and module are the system's own PHP, of a version the name does not
//     say [handlers].
//   - conf/vhost.conf, vhost_ssl.conf and vhost_nginx.conf hold a person's own
//     directives; the page "Apache & nginx Settings" keeps its own in
//     web-settings [conf, apache, websettings].
//
// The website's httpdocs becomes public_html, and httpdocs is a link to it,
// so that a program that names the old folder finds it. The folders beside
// it stay where they were, so a relative link leads where it did. The old
// home, the model's Home, is /var/www/vhosts/DOMAIN: from it a move finds the
// password files that .htaccess names, and judges links that name a full
// path. No file's text is changed but wp-config.php's, and the plan says so.
//
// Assumptions, which no source read states:
//
//   - phosting's www-root is the document root, written from the
//     subscription's folder. It is in the settings files people have posted
//     and not in the schemas; without it a backup is refused.
//   - A file that Apache owns may be in one of the two archives of the folder
//     or in both. In both it must have the same size, and is taken once.
//   - A scheduled task's command and arguments are one line, joined with a
//     space.
//   - web-settings' deny lists addresses that may not see the website.
//
// The databases have no prefix of the account's. The one a plain
// httpdocs/wp-config.php names moves under a name with the prefix, with the
// password that file gives, which the move writes into it. One that starts
// with the account's name and _ moves without its users, whose passwords only
// the old server can read. The others are named as not carried.
//
// Password protection and access rules outside .htaccess are not carried, so
// such a website would arrive open. These refuse the backup, for a folder
// the website serves: a protected folder other than Plesk's own statistics,
// addresses denied, and a person's own directives that restrict access,
// include another file, serve another folder or hand the website to a
// program. They count wherever in the domain's element they stand. A setting
// that cannot be read counts as one of them, and so does one that Sifruno
// does not know whose name says that it may keep someone out; any other
// unknown one is named in the plan. The same on another website of the
// subscription, whose folder is not served here, is said in the plan.
//
// What is not confirmed is refused or named as not carried: incremental and
// split backups, settings without files, a backup of more than one
// subscription, Plesk on Windows, the layout before Plesk 12, mail, DNS, FTP
// and web users, tasks that fetch an address or run a PHP script, what
// Plesk's extensions keep, and every part of the backup not described here.
package pleskbackup
