// Package dabackup reads a DirectAdmin user backup file,
// user.ADMIN.NAME.tar.zst or .tar.gz, into the same website model and the same Sink as a
// cPanel backup file (internal/cpmove, docs/migration-design.md). No backup
// from a real DirectAdmin server has been read yet: the layout below comes
// from public pages alone, all read 2026-12-26. DirectAdmin's programs were
// neither fetched nor analysed, and no code of another importer is used here.
//
// Where the facts come from:
//
//	[backups] https://docs.directadmin.com/directadmin/backup-restore-migration/backups.html
//	[1.30.1]  https://docs.directadmin.com/changelog/version-1.30.1.html
//	[1.45.0]  https://docs.directadmin.com/changelog/version-1.45.0.html
//	[1.55.0]  https://docs.directadmin.com/changelog/version-1.55.0.html
//	[userconf] https://docs.directadmin.com/developer/config_files/user_conf.html
//	[conf]    https://docs.directadmin.com/directadmin/general-usage/all-directadmin-conf-values.html
//	[lab]     https://srvscripts.com/guides/migrate-directadmin-to-directadmin/ (a test of DirectAdmin 1.712)
//	[php]     https://docs.directadmin.com/webservices/php/multiple-php.html
//	[home]    https://forum.directadmin.com/threads/exclude-folder-when-creating-user-backup.42082/
//	[ssl]     https://forum.directadmin.com/threads/move-ssl-certificates.48995/
//	[layout]  https://forum.directadmin.com/threads/user-domain-directory-structure.52286/
//	[virtualmin] https://github.com/virtualmin/virtualmin-gpl/blob/master/migration-directadmin.pl (GPL)
//	[skamasle] https://github.com/Skamasle/sk_da_importer (GPL-3.0)
//
// The facts:
//
//   - The file is user.ADMIN.NAME.tar.zst, as DirectAdmin makes it unless
//     told otherwise, or .tar.gz with backup_gzip 1, or .tar with 0 [conf,
//     lab]. The file's first bytes say which, not its name.
//   - It holds the folders backup, non_readable_files, domains and imap,
//     with no folder around them [1.30.1]; domains holds each domain's
//     folder with its public_html [skamasle, virtualmin, home].
//   - A domain's folder holds public_html, private_html, public_ftp, logs
//     and stats [layout].
//   - backup/user.conf has KEY=value lines: username, domain (the default
//     domain) and quota in MiB or "unlimited" [userconf; skamasle,
//     virtualmin read it there].
//   - backup/DOMAIN/domain.conf is a domain's settings [virtualmin,
//     skamasle]; its php1_select picks one of the old server's PHP versions
//     by number, not by version [php].
//   - backup/DOMAIN/subdomain.list names the subdomains, one a line
//     [virtualmin, skamasle]; domain.cert, domain.key and domain.cacert
//     there are the certificate [virtualmin, ssl].
//   - backup/DATABASE.sql is a database's dump and backup/DATABASE.conf its
//     users, one line each: the user's name, "=", and URL-encoded pairs
//     among which passwd is its password hash [virtualmin, skamasle].
//   - backup/crontab.conf holds lines "N=" and a crontab line, beside
//     MAILTO= and PATH= lines [1.55.0; virtualmin and skamasle find the file
//     in backup/].
//   - backup/home.tar.gz holds the rest of the home, without domains and
//     the backup folders [home, 1.45.0]; in a .tar.zst it is home.tar.zst
//     [lab].
//   - non_readable_files holds copies of files of the domains that the user
//     could not read [1.30.1 names the folder]. How they lie in it is not
//     confirmed, so a backup with files there is refused.
//
// The website moves from domains/DOMAIN/public_html to public_html, where
// this panel serves a website from; it takes no public_html that is a link,
// so it cannot stay where it was. A relative link that left public_html is
// written anew for the new place; PHP code is not rewritten, and the plan
// says to check it.
//
// Assumed, with no public page that says it:
//
//   - the account's home is /home/USER;
//   - the website answers as www.DOMAIN too;
//   - backup/user.conf comes before domains/ in the file (Open does not
//     depend on it; Read does).
//
// What is not confirmed is not read: DNS zones, mail, FTP accounts, domain
// pointers and DirectAdmin's own redirects are only named as not carried,
// and the privileges of a database user are not read (each gets all of them
// on its database, which the plan says).
package dabackup
