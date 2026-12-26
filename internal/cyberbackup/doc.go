// Package cyberbackup reads a CyberPanel website backup,
// backup-DOMAIN-MM.DD.YYYY_HH-MM-SS.tar.gz, into the same website model and
// the same Sink as a cPanel backup file (internal/cpmove,
// docs/migration-design.md). No backup from a real CyberPanel server has
// been read yet: the layout below comes from CyberPanel's public source
// (GPL-3.0) and pages, all read 2026-12-26. None of its code was run,
// installed or copied.
//
// Where the facts come from. [src] is
// https://github.com/usmannasir/cyberpanel/blob/26a89ca30e45ef5062b3270f8257f17802d1ae44/
// (the stable branch, version 3.0 build 22):
//
//	[backup]  [src]plogical/backupUtilities.py
//	[start]   [src]backup/backupManager.py
//	[records] [src]plogical/backupMetadataBuilder.py
//	[child]   [src]plogical/childDomainState.py
//	[exclude] [src]plogical/backupExcludes.py
//	[mysql]   [src]plogical/mysqlUtilities.py
//	[dbuser]  [src]backup/models.py
//	[prefix]  [src]databases/databaseManager.py
//	[install] [src]plogical/applicationInstaller.py
//	[account] [src]plogical/websiteAccount.py
//	[php]     [src]managePHP/phpConfig.py
//	[vhost]   [src]plogical/vhostConfs.py
//	[docs]    https://cyberpanel.net/KnowledgeBase/home/1-backup-restore/
//	[live]    https://cyberpanel.net/blog/cyberpanel-backup-restore-live-test
//
// The facts:
//
//   - The file is a gzip TAR made with "tar -czf FILE -C FOLDER .", so its
//     names start with "./" and there is no folder around them [start,
//     backup; live lists the parts of one].
//   - meta.xml is XML with the root metaFile: VERSION, BUILD,
//     BackupWholeDir, masterDomain, phpSelection, externalApp (the
//     website's Linux account), the owner's sign-in, ChildDomains/domain
//     (domain, phpSelection, path, state), Databases/database (dbName and
//     databaseUsers with dbUser, dbHost, password), Aliases/alias,
//     dnsrecords/dnsrecord and emails/emailAccount [backup, records,
//     child]. It is written as ASCII, other characters dropped [backup].
//   - A database user's password there is the Password column of the
//     database server's mysql.user table, a mysql_native_password hash
//     [backup, dbuser].
//   - public_html/ is a copy of the whole home, /home/DOMAIN, so the
//     website is public_html/public_html. BackupWholeDir 1 says so [backup].
//     Files and folders named logs, backup, incbackup, incrementalbackups,
//     lscache or .wp-cli are left out at every depth [exclude].
//   - DATABASE.sql is a database's mysqldump, or DATABASE.sql.gz with
//     compression turned on (off by default), beside DATABASE.backup.json
//     [backup, mysql]. A failed dump does not stop the backup [backup].
//   - DOMAIN.fullchain.pem and DOMAIN.privkey.pem are the certificate and
//     its key, DOMAIN.cert.pem the certificate alone; vhost.conf and
//     apache.conf the web server's settings; child domains have the same
//     under their own names; vmail/ is the main domain's mail [backup].
//   - The database pages name a website's databases and users PREFIX_NAME,
//     where PREFIX is the domain's first label without "-", cut to four
//     characters when it is longer than five [prefix]. The one-click
//     installers give random names instead [install].
//   - A new website's account is up to five letters of its domain and four
//     digits [account].
//   - phpSelection is "PHP 8.3"; older releases also wrote "8.3" or "83"
//     [php].
//   - A website answers for www. and its domain [vhost].
//
// The website keeps its layout: /home/DOMAIN is the account's home here,
// and /home/DOMAIN/public_html, the document root CyberPanel writes
// ("docRoot $VH_ROOT/public_html", "vhRoot /home/$VH_NAME" [vhost]), is its
// public_html. So a relative link leads where it did. An absolute path in
// .htaccess (AuthUserFile) or in a link names the old home, the model's
// Home, /home/DOMAIN, whose last part is the domain and not the account: a
// move must rewrite such paths from that Home. A .htaccess in the home
// above public_html is handed on as home/.htaccess, as the cPanel reader
// hands on its own, for the move's tier check to see.
//
// Assumptions, which no source read states:
//
//   - The TAR is GNU tar's, which names what "-C FOLDER ." holds "./...".
//     No order of the entries is assumed.
//   - A password in mysql.user's Password column is a mysql_native_password
//     hash; anything else in it is treated as no hash.
//   - A database user gets all privileges on its database, as the database
//     pages grant; the backup lists none.
//
// CyberPanel does not lower a domain's case, so the folder, the certificate
// files and the database prefix keep the spelling meta.xml has. The other
// names made on the create-domain page are child domains whose folder is the
// website's own public_html [child]; they are carried as aliases, unless
// suspended (state 0).
//
// Every database in the website's own meta.xml belongs to that website. The
// installers' names have no account prefix [install]. One of them moves: the
// one a plain public_html/wp-config.php names, under a name with the
// account's prefix, which the move writes into wp-config.php. The others are
// named as not carried.
//
// Password protection and access rules are lines of vhost.conf or
// apache.conf [vhost], which are not carried, so such a website would arrive
// open. These refuse the backup, for a folder the website serves: password
// protection (realm, authorizer, Auth*), access rules (accessControl, Allow,
// Deny, Order, Require), accessDenyDir, a closed context (allowBrowse other
// than 1), a client certificate, a rewrite rule or redirect that answers an
// error (403, 404, 410), and an include, whose file the backup does not hold. CyberPanel's
// own denials of its sensitive files are not counted, as its templates write
// them [vhost]. Every other rule is named as lost.
//
// The web server's settings can also name another document root, and then
// public_html holds files no visitor saw: the backup is refused unless
// docRoot (vhost.conf), DocumentRoot (apache.conf) and the location of a
// context for every page name the website's public_html, and when a proxy
// gives every page to a program other than CyberPanel's own Apache. CyberPanel leaves vhost.conf out without a word [backup], so a
// backup without it, or without that of a child domain whose folder is inside
// public_html, is refused too.
//
// What is not confirmed is refused or named as not carried: a backup
// without BackupWholeDir 1 (older releases laid it out another way),
// compressed dumps, DNS records, mail, child domains as websites of their
// own, and the other settings of vhost.conf. The backup lists no database
// privileges (each user gets all of them on its database, which the plan
// says), no scheduled jobs and no FTP accounts. A dump that mysqldump left
// half written cannot be told from a whole one; an empty one is refused.
// CyberPanel's other backups (incremental, cloud) are other formats and are
// not read.
package cyberbackup
