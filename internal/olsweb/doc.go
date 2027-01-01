// Package olsweb renders OpenLiteSpeed (OLS) configuration for Sifruno sites
// from a typed spec. It is pure: Render validates the spec and returns file
// bytes, MakePlan compares two rendered sets, and nothing here reads or
// writes the host, starts a process or restarts the server.
//
// # What it renders
//
// Paths are relative to ServerRoot (/usr/local/lsws):
//
//   - conf/sifruno.conf: one virtualhost block per site (vhRoot is the
//     user's home, or SuspendedDocRoot when suspended, setUIDMode 2 with
//     user and group set to the account, restrained 1, enableScript 0 when
//     suspended) and the Sifruno listeners
//     with their map lines. httpd_config.conf includes it with one line at
//     the top level, so Sifruno never rewrites the administrator's file.
//     A plain listener maps every site. A secure listener maps the sites
//     with their own certificate and, of those, only the domains the
//     certificate covers (TLS.Domains), so a domain it does not cover is
//     served over http only. A site without a certificate that sets
//     ListenerTLS is mapped with all its domains and no vhssl, so it is
//     answered with the listener's own certificate; such a site is never
//     redirected to https. The listener is left out while it maps no site.
//   - conf/vhosts/sifruno-NAME/vhconf.conf: docRoot, index files, error and
//     access logs in LogRoot/NAME/, the optional vhssl certificate, the
//     site's own lsphp extprocessor (lsapi over uds://tmp/lshttpd/
//     sifruno-NAME.sock, started through the CGI daemon as extUser/extGroup =
//     the account, with rlimits and LSAPI children), the php script handler
//     that uses it, the PHP settings a migration carried from the site's
//     root .htaccess as a phpIniOverride block (phpini.go), namespace 2 and
//     cgroups 2 when an active site asks for
//     them, a static context that maps /.well-known/acme-challenge/ to
//     ACMEChallengeDir, an active site's protected folders, converted
//     (access.go) and made in the panel (protect.go), one
//     plain static context with its own phpIniOverride for each PHP folder
//     a migration carried that no protected folder covers (phpfolders.go),
//     a "module cache" block, and a rewrite
//     block with .htaccess autoload plus one rule that refuses the site's
//     blocked addresses (protect.go) and the vhost-level deny rules, then the
//     site's redirects (redirect.go: a domain redirect is two RewriteCond
//     lines, on the Host header and leaving the challenge path alone, and a
//     RewriteRule; a path redirect is one RewriteRule; each [R=301|302,L]),
//     then, for a site with AlwaysHTTPS and its own certificate, one rule
//     per domain the certificate covers that sends plain http to the same
//     address on https (redirect.go httpsRules: RewriteCond lines on
//     %{HTTPS}, the Host header and leaving the challenge path alone, then
//     [R=301,L]). The cache
//     block turns LSCache on with the site's own store in
//     CacheRoot/sifruno-NAME and the stock values written out, enableCache
//     0 among them: a page is cached only when the site's response asks.
//     A suspended
//     site has no extprocessor or handler, the cache module off with nothing
//     to look up, autoLoadHtaccess 0 and one rule
//     answering 403 to everything, challenges included. Its docRoot is
//     SuspendedDocRoot, so no path it names is under the tenant's home and
//     the tenant cannot make its config test fail; SuspendedDocRoot must
//     exist before such a render is tested.
//   - The panel's own host names (Server.ChallengeHosts), when one is not a
//     site's: one more virtualhost, NamePrefix+PanelChallengeName, mapped
//     on the plain listeners only, in a suspended site's form (vhRoot and
//     docRoot SuspendedDocRoot, no scripts, no symlinks, the cache module
//     off, autoLoadHtaccess 0, one rule answering 403 to everything, and
//     the web server's own user and group, Server.ChallengeUser and
//     ChallengeGroup) with the challenge context, so the panel gets its own
//     certificate over HTTP-01 and port 80 serves nothing else at that
//     name. A name a site serves stays with the site, whose vhost serves
//     the same folder.
//   - The mail server's own name for webmail (Server.WebmailHost), when it
//     is not a site's: one map line on every listener, plain and secure, to
//     WebmailVhost. That vhost is the installer's (WebmailConfigPath) and
//     nothing of it is rendered here.
//   - An active site's protected folders (access.go), converted from a
//     migrated site's .htaccess by internal/htaccess: one "realm" block per
//     password folder, whose userDB is RealmFile(site, n) in RealmRoot
//     outside every home, and one "context exp:" regex context per folder,
//     with allowBrowse 0 for a folder closed to all (its <Files> names left
//     out of the regex), or accessControl lists and the realm, and always a
//     rewrite block with enable 0; one with lists or a realm is followed by
//     closed ones, for whatever it does not match and for addresses that
//     spell the folder in percent codes; before them, one more regex context
//     with allowBrowse 0 per folder that closes file names (Folder.Deny),
//     which may be the site root. The redirect and ErrorDocument lines of the
//     migrated site's root .htaccess (moved.go) follow the https rules in
//     the rewrite block and are errorPage blocks. A suspended site renders
//     none of them.
//   - The web application firewall (waf.go), while Server.WAF is set: a
//     "module mod_security" block in conf/sifruno.conf with the engine's
//     mode and the installer's WAFConfigFile, and in the vhconf.conf of a
//     site that is not suspended, after the cache module, a module block of
//     its own when its WAF is off ("modsecurity off") or it leaves rules out
//     (one SecRuleRemoveById line, WAFWordPressRule first for a WordPress
//     website). Without Server.WAF nothing of it is rendered.
//
// # Certificates
//
// Render only names files; it never reads them. The paths it accepts are
// fixed by TLSRoot: a listener's certificate and key are files directly in
// TLSRoot, and a site's are files directly in TLSRoot/NAME/, so one site
// cannot name another's key. The root broker (internal/hostaccounts) writes
// them, root-owned 0600 in root-owned 0700 directories: TLSRoot/listener.crt
// and listener.key are the secure listener's self-signed default (CN
// "sifruno", ECDSA P-256), and TLSRoot/NAME/cert.pem (full chain, leaf
// first) and key.pem are the site's own. certChain 1 makes OpenLiteSpeed
// send the whole chain. The challenge context gives ACME HTTP-01 one shared
// directory outside every home: the panel writes one random-named file per
// token there and removes it after validation. The context is static only
// (forceType text/plain, autoIndex 0, its own rewrite block with enable 0),
// and the deny rules for other dot paths stay as they are.
//
// Server-level settings stay with the administrator: namespace containers
// need "namespace 1" (or 2) in httpd_config.conf, cgroups need "cgroups 1"
// (or 2) inside its CGIRLimit block, and LSCache needs the stock
// "module cache" block, which the installer adds when it is missing. A
// second server-level definition in the included file would compete with
// the administrator's, so none is emitted; each vhost's own block overrides
// it for that site.
//
// # Config grammar (OLS v1.9.4 src/main/plainconf.cpp)
//
// Lines are trimmed; a line starting with '#' is a comment. A line starting
// with "include" (any case) loads a file, a directory of *.conf files or a
// wildcard. "{" opens a block only as the last character of a line and "}"
// closes one only as the first. "<<<MARK" anywhere after the first character
// starts a heredoc value that ends at a line whose first word is MARK. A
// trailing backslash joins the next line. A line of 8192 bytes or more
// aborts the rest of the file. The key is everything before the first space
// or tab. Validation therefore refuses whitespace, braces, quotes, '$', '#',
// '<', '\', newline and NUL in every value, and Render checks line lengths.
//
// # Sources (all read 2026-11-22)
//
// Official documentation, docs.openlitespeed.org (page date in brackets):
//
//   - /config/advanced/includes/ [2024-07-27]: include is supported in the
//     config files but not by WebAdmin, only at the top level, with
//     wildcards. Quote: "Technically, you can use include files in the OLS
//     configuration, however this is not currently supported by the WebAdmin
//     Console." and "Include files are specified at the highest level and can
//     contain wildcards at any point in the specification."
//   - /config/advanced/namespaces/ [2026-11-18]: server "namespace" is 0 not
//     set (disabled), 1 off, 2 enabled; vhost "namespace" is 0 inherit,
//     1 off, 2 enabled, and cannot override a disabled server; namespaceConf
//     and namespaceConfVhAdd name template files; the default template binds
//     $HOMEDIR, read-only system directories and a private /tmp in
//     $HOMEDIR/.lsns/tmp and writes a minimal /etc/passwd; containers persist
//     in /var/lsns/<uid> until a graceful restart or unmount_ns; lsphp must be
//     killed after a configuration change. On lsphp, quote: "Note that
//     specifying a system program like PHP (lsphp) as a vhost namespace
//     container program can be done, however it is quite complex because you
//     must remove it from the overall configuration, both as an external app
//     and a script handler and define it specifically for each vhost you will
//     be using it for." This package defines both per vhost.
//   - /config/advanced/bubblewrap/ [2025-08-12]: bubbleWrap is 0 disabled,
//     1 off, 2 on, with bubbleWrapCmd; it is separate from namespace.
//   - /config/advanced/cgroups/ [2024-08-28]: cgroups v2 on kernel 5.2+ with
//     the unified hierarchy; applies only to apps started by the CGI daemon,
//     PHP included; the server setting lives in CGIRLimit; lssetup prepares
//     the host. Its value tables contradict each other (see Unverified).
//   - /config/php/externalapp/ [2024-07-12]: suEXEC per vhost via "External
//     App Set UID Mode: DocRoot UID" with suEXEC user and group; a vhost-level
//     lsphp needs a unique name and address such as
//     uds://tmp/lshttpd/lsphp-example.sock, Run As User/Group, and a script
//     handler pointing at the vhost-level app.
//   - /config/php/ [2025-03-20]: the plain-text extprocessor block,
//     lsphp83 at /usr/local/lsws/lsphp83/bin/lsphp, "Start By Server: Yes
//     (Through CGI Daemon)" (autoStart 2), "Run On Startup: Yes (Detached
//     mode)" as the default.
//   - /config/php/detached/ [2024-07-12]: detached lsphp survives server
//     restarts until it idles out or .lsphp_restart.txt is touched.
//   - /config/rewriterules/ [2024-07-29]: rewrite { enable 1,
//     autoLoadHtaccess 1 }; restart after changing rules. Nothing here
//     restarts: the root broker restarts gracefully after each web change,
//     and after a tenant's .htaccess changes (internal/hostaccounts
//     htaccess_watch.go).
//   - /security/access/ [2026-04-28]: "OpenLiteSpeed only supports .htaccess
//     for rewrite rules, and not for directives"; deny with RewriteRule [F,L].
//   - /config/lscache/ [2024-07-29]: "module cache" is registered at server
//     level with ls_enabled 1; enableCache is not offered at server level;
//     the WordPress plugin turns caching on per response.
//   - /security/ssl/ [2026-05-11]: vhost certificates override the
//     listener's; "Chained Certificate: Yes" for a full-chain file.
//   - /commands/ [2024-04-25]: "systemctl restart lsws" is described as a
//     zero-downtime graceful restart; "openlitespeed -t" checks the config.
//
// OLS v1.9.4 source (github.com/litespeedtech/openlitespeed, tag v1.9.4):
//
//   - src/main/plainconf.cpp: the grammar above.
//   - src/http/httpvhost.cpp: virtualhost keys allowSymbolLink, enableScript,
//     restrained, setUIDMode (0 server, 1 CGI file, 2 DocRoot UID), user and
//     group (which force DocRoot UID mode); vhost namespace and cgroups are
//     read from vhconf.conf; a vhost may not use another vhost's handler.
//   - src/main/httpserver.cpp: the server namespace setting is read only
//     when bubbleWrap is 0 or 1; httpdWorkers defaults to the CPU count
//     capped at 8.
//   - src/http/httpserverconfig.h, src/http/serverprocessconfig.h,
//     src/extensions/cgi/cgidworker.cpp: namespace 0/1/2 = disabled/off/on;
//     cgroups 0/1/2 = disallow/default off/default on, read from CGIRLimit
//     (serverprocessconfig.h:48-50, cgidworker.cpp:409-416); the vhost
//     value is 1 off or 2 on, and counts only when CGIRLimit's is not 0
//     (httpvhost.cpp:3401-3405). With it on, lscgid writes the new process
//     into user-<uid>.slice/litespeed-exec.scope and starts the slice
//     (src/extensions/cgi/lscgid.cpp:471-529, called at 620-622). Read, not
//     yet run.
//   - src/extensions/extworkerconfig.h, registry/extappregistry.cpp:
//     autoStart 0 off, 1 by the server, 2 through the CGI daemon (lscgid).
//   - src/extensions/localworkerconfig.cpp: PHP_LSAPI_CHILDREN or
//     LSAPI_CHILDREN mark lsphp self-managed and cap maxConns; runOnStartUp
//     defaults to 3 (detached); a process limit below
//     (3*maxConns+50)*httpdWorkers is raised with a notice; extUser and
//     extGroup set the suEXEC identity.
//   - src/util/rlimits.cpp: memSoftLimit/memHardLimit set RLIMIT_AS,
//     procSoftLimit/procHardLimit set RLIMIT_NPROC.
//   - src/http/vhostmap.cpp: mapping strips one leading "www."; lookup of
//     www.<host> falls back to <host>.
//   - src/http/httplogsource.cpp, src/main/configctx.cpp: "useServer 0" gives
//     the vhost its own log file; its directory must exist and be writable.
//   - src/http/rewriterule.cpp: [F] answers 403 and implies [L]; [NC] is
//     accepted on RewriteRule.
//   - src/main/lshttpdmain.cpp: "openlitespeed -t" parses and configures
//     without opening listeners; exit 1 if anything was logged (warnings
//     included), 2 if an [ERROR] was logged.
//   - dist/bin/lswsctrl: "restart" sends SIGUSR1 (graceful); "reload" is
//     the same.
//   - dist/conf/httpd_config.conf.in: stock "module cache" with ls_enabled 1
//     and enableCache 0, stock server-level lsphp, Example vhost.
//   - dist/admin/html.open/lib/LSWebAdmin: WebAdmin refuses root and lsadm
//     as extUser, root, sudo, wheel, shadow and lsadm as extGroup.
//
// Read 2026-11-23, same tag, for the challenge context:
//
//   - src/http/httpvhost.cpp configContext: a context without "type" is
//     static ("null"); "allowBrowse" defaults to 1 and 0 makes the context
//     inaccessible; a location that does not exist is an [ERROR] ("path is
//     not accessible"), so ACMEChallengeDir must exist before a render is
//     tested; with autoLoadHtaccess the context loads LOCATION/.htaccess.
//   - src/http/httpcontext.cpp config: a context reads autoIndex,
//     forceType and a rewrite block with enable, inherit and rules.
//   - src/http/httpsession.cpp processContextRewrite: vhost-level rules run
//     first; then the matched context's rules, or those of the nearest parent
//     with its own rewrite settings, run only if that context enables them.
//   - src/http/httpreq.cpp checkSymLink: restrained refuses only a path that
//     goes through a symlink to a target outside vhRoot and outside the
//     context's location, so a context outside the home is served.
//   - dist/conf/mime.properties: txt is text/plain, so forceType text/plain
//     names a known type.
//
// Read 2026-11-24, same tag and docs, for the cache module:
//
//   - /config/lscache/ [2024-07-29]: the vhost-level sample "module cache {
//     ls_enabled 1 storagePath ... enableCache 0 ... }", and "the most
//     important virtual host cache setting should be storagePath", so each
//     user purges only their own cache.
//   - src/modules/prelinkedmods.cpp: cache is built in, not a .so.
//   - src/main/plainconf.cpp: in a module block every key but ls_enabled
//     (and the block's own keys) becomes a line of its "param" value.
//   - src/http/httpvhost.cpp, src/lsiapi/modulemanager.cpp: vhconf.conf's
//     module blocks are parsed at vhost level over the server's; ls_enabled
//     0 turns the module's hooks off for that vhost.
//   - src/modules/cache/cache.cpp: the keys and their ranges; purges act on
//     the config's own store; a POST is never cached; the lookup runs after
//     the vhost's rewrite rules and the choice of the context
//     (checkAssignHandler at LSI_HKPT_URI_MAP; the earlier
//     LSI_HKPT_RCVD_REQ_HEADER is compiled only with
//     USE_RECV_REQ_HEADER_HOOK, which the source leaves out).
//   - src/http/httpcgitool.cpp: every LSAPI request gets X-LSCACHE
//     "on,crawler", which the WordPress plugin reads as LSCache being there.
//   - openlitespeed-1.9.4-3.el9.x86_64.rpm (rpms.litespeedtech.com, unpacked,
//     not installed): httpd_config.conf has the stock "module cache" block
//     with ls_enabled 1 and enableCache 0, and cachedata is root-owned 0755.
//
// Read 2026-11-25, same tag, for where the stores live (CacheRoot):
//
//   - src/modules/cache/cache.cpp parseStoragePath (273-362): a vhost's
//     storagePath is used as written when it starts with "/" (310), else
//     under the server root. createCachePath (248-256) makes a missing store
//     with GPath::createMissingPath(path, 0770), which makes each missing
//     directory of the path in turn and chowns none of them
//     (src/util/gpath.cpp 613-635). Then matchDirectoryPermissions
//     (240-245, called at 342) chowns the store alone to the server user and
//     group and sets it to 2770, at every config load. The store's own
//     shared-memory files and hash directories go inside it
//     (shmcachemanager.cpp 984-997, dirhashcachestore.cpp 394-407).
//   - src/main/lshttpdmain.cpp: main sets umask 022 (1323), config() (1232)
//     runs before changeUserChroot (1301), and a graceful restart execs a
//     new instance (gracefulRestart, 1802-1846), so the stores are made as
//     root. A missing CacheRoot would be made root's 0750, which the server
//     user cannot cross, so the installer makes it 0711 first.
//   - src/main/httpserver.cpp configServerBasics: testAndFixDirs("cachedata",
//     server uid, gid, 0755) (4280; 3503-3537) chowns the server root's
//     cachedata to the server user at every start. That is why cachedata is
//     nobody:nobody 755 on a running server, and why the stores are not in
//     it: the root broker would remove them in a directory the server user
//     can write.
//   - src/modules/cache/cache.cpp verifyStoreReady (539-558): a config with
//     no storagePath uses the server root's cachedata/; the stock server
//     block has none, so the server-level store stays there.
//   - SELinux (selinux-policy-targeted-38.1.86-1.el9, file_contexts and
//     policy.33 read with sesearch and seinfo): lshttpd under
//     /usr/local/lsws/bin is bin_t, "type_transition init_t bin_t:process
//     unconfined_service_t" runs it as unconfined_service_t, which is in
//     files_unconfined_type and may write any file type. So CacheRoot keeps
//     /var/lib's var_lib_t (cachedata's own label is usr_t, from "/usr/.*")
//     and needs no file-context rule.
//
// Read 2026-11-25, same tag and docs, for the https redirect:
//
//   - /config/rewriterules/ [2024-07-29]: its "Redirect to HTTPS" example
//     tests %{SERVER_PORT} 80; the page lists no server variables.
//   - src/http/requestvars.cpp: "HTTPS" is a built-in variable (ServerVarNames,
//     REF_HTTPS 152 in requestvars.h, below REF_END, so SubstItem::
//     parseServerVar2 accepts it in a rewrite condition at 246), and its
//     value is "on" when HttpSession::isHttps, else "off" (840-842).
//   - src/http/httpreq.h isHttps (735-736): the request came over TLS
//     (httpsession.cpp 246-249 and 567-570 set the crypto and the flag for a
//     TLS connection), or it carries X-Forwarded-Proto: https or
//     X-Forwarded-Scheme: https (httpreq.cpp 1609-1624). So a proxy that ends
//     TLS in front of the site and says so gets no redirect loop, and a
//     client that sends the header itself only keeps itself on http.
//
// Read 2026-11-26, same tag, for the panel's names (ChallengeHosts):
//
//   - src/http/vhostmap.cpp: a host name with no map line of its own falls
//     back to the listener's catch-all ("map NAME *") only (wildMatch, 95-104),
//     and none is rendered; findDedicated (269-297) serves one vhost for
//     every name only when the catch-all is the listener's only map.
//   - src/http/httpsession.cpp: a request whose host matches no vhost is
//     answered 404 (1648-1661). So port 80 does not answer the panel's name
//     until a vhost maps it, and Let's Encrypt's HTTP-01 check would fail.
//
// Seen 2026-11-26 on a real server (OpenLiteSpeed 1.9.4-3.el9, user and
// group nobody): `openlitespeed -t` with the challenge vhost and no user or
// group lines warns in its context "Uid of /var/lib/sifruno-suspended/ is
// 0, smaller than minimum requirement 11, use server uid!" and the same for
// its Gid, and the broker refuses a config with a warning for a vhost it
// wrote, so the panel's name was never served. With "user nobody" and
// "group nobody" in the virtualhost block the test prints no line for it.
//
// Read 2026-11-24, same tag and docs, for protected folders (internal/htaccess
// doc.go, "Converting access rules", has the Apache side):
//
//   - /security/access/ and /security/realms/ [2026-04-28]: context
//     Accessible (allowBrowse), Access Allowed and Denied, a realm's user DB
//     file readable by the web server user; the stock Example vhconf.conf
//     (dist/conf/vhosts/Example) shows the plain-text realm, required,
//     authName and accessControl keys.
//   - src/http/httpvhost.cpp configContext, configContextAuth and
//     configRealm; src/http/httpcontext.cpp set (an "exp:" URI is a PCRE
//     regex) and inherit; src/http/httpreq.cpp processContext (regex
//     contexts first, location default "$DOC_ROOT$0"), processMatchedURI
//     (allowBrowse 0 is 403), processPath and setMimeBySuffix;
//     src/http/httpsession.cpp processContextAuth (403 before 401);
//     src/util/accesscontrol.cpp (the most specific entry wins, ALL sets the
//     default, parseNetmask refuses /32 and /128); src/lsr/ls_pcreg.c
//     ls_pcresub_compile (a location template never fails to compile).
//
// Read 2027-01-01, tag v1.9.6, for the panel's protected folders and blocked
// addresses; the files named here say the same in v1.9.4 where the notes
// above name it:
//
//   - src/http/httpsession.cpp smProcessReq: the order of a request, the
//     vhost's rewrite rules, the context, the context's rules, the modules'
//     URI_MAP hook, the file, the access check and the handler; an address
//     changed on the way goes back to the choice of the context.
//   - src/http/httpvhost.cpp configVHContextList and compareContext: the
//     contexts are sorted by name before they are read, whatever their order
//     in the file, so the name carries the order (leadingGroups).
//   - src/http/httpreq.cpp processNewReqData: the vhost's accessControl is
//     asked before the address is known, the challenge path included, and
//     contexts of the challenge path skip rewriting (SKIP_REWRITE).
//   - src/http/httpsession.cpp, WebSocket: an upgrade is handed on once its
//     context's access check has passed, without the rewrite rules.
//   - src/http/requestvars.cpp: REMOTE_ADDR is the session's peer address
//     (getPeerAddrString), which useIpInProxyHeader has replaced by the
//     visitor's when the connection is a trusted proxy's, as for the log.
//   - src/modules/cache/cache.cpp: the lookup runs at the URI_MAP hook here
//     too; noCacheUrl is read at server and vhost level, one part of an
//     address a line, looked for in the decoded address after rewriting, and
//     a match is neither looked up nor stored (isUrlExclude,
//     bypassUrimapHook). A module takes 300 settings
//     (src/lsiapi/modulemanager.h MAX_MODULE_CONFIG_LINES).
//   - src/http/httpsession.cpp processContextAuth: every request passes its
//     context's access check, one that the cache answers too.
//     src/main/configctx.cpp configSecurity: the allowed list is read before
//     the denied one, ALL has the value read last, and a list without an
//     allowed one is a warning, with which the config test fails.
//
// Seen 2027-01-01 with the program of the official 1.9.6 package, on the
// vhosts Render wrote, with a FastCGI program in the place of lsphp: the
// config test passes, and protected and converted folders, in each other
// too, answer 401, 403 and 200 as access.go and protect.go expect, for
// addresses up to 32 KB, for index files and scripts, and for the names
// closed below a folder with a rule, protected or converted. The empty groups
// before an expression change nothing but the order. Pages cached while no folder had a rule meet
// the rules afterwards: 403 in a folder closed to everyone, for a closed name
// and behind a folder's own context, 401 without the password, 403 for an
// address outside the list, and never an answer from the cache in a folder
// whose rule covers it; with 32 folders of 200-byte paths too. A blocked
// address is refused for every length of address and for a cached page, and
// the challenge path answers.
//
// # Unverified
//
// Not confirmed on an official page or by running a server:
//
//   - That OpenLiteSpeed loads the contexts and realms of every protected
//     folder without a warning, with lsphp behind them; the migrate-cpanel
//     and folder-guard dev VM proofs run them. When the config loads,
//     OpenLiteSpeed stats the regex context's location template,
//     "$DOC_ROOT$0", as root: a tenant who makes a "$0"
//     folder in its public_html can turn its own protected files into 404s,
//     never open them. For a folder with a realm or an address list it also
//     reads "$DOC_ROOT$0.htaccess" as root if the tenant made one, as it
//     already reads public_html/.htaccess (HttpContext::config); the
//     context's rewriting is off, so no rule from it runs. A closed
//     context's location is SuspendedDocRoot, so neither happens for it.
//   - That the access lists of an app's context do what protect.go says.
//   - The exact bytes Render produces have not been loaded by OpenLiteSpeed
//     from this package's tests; the tests check them against the grammar
//     above, not against a server.
//   - The cgroups docs give server values as 0 off, 1 on, 2 disabled and
//     vhost values as 1 on, 0 off; v1.9.4 source and WebAdmin use 0
//     disabled, 1 off, 2 on, and vhost 1 off, 2 on. This package follows the
//     source.
//   - What cgroups 2 does on a systemd cgroups-v2 host without lssetup and
//     lscgctl limits; Proof 1 does not need it.
//   - That runOnStartUp 0 makes a graceful restart replace running lsphp
//     processes; the docs say attached PHP restarts with the server.
//   - That the default namespace template is enough for WordPress and that
//     OLS namespaces need no SELinux change; the namespace page names no
//     SELinux or kernel prerequisite.
//   - That OLS matches vhost rewrite rules against the decoded,
//     normalised path, so that "%2e" spellings cannot bypass the deny rules.
//     The rules were tested only with Go's regexp.
//   - That a vhost-level RewriteCond on %{HTTP_HOST} with [NC] and one on
//     %{REQUEST_URI} work as in Apache, and that a substitution without "?"
//     keeps the query string; the site-domains dev VM proof runs them.
//   - Whether a WebAdmin save keeps the include line; the 1.9.4 WebAdmin
//     parser has include handling, the docs say it is unsupported.
//   - That 256 MiB of address space is enough for lsphp 8.x with OPcache.
//   - HTTP/3: a secure listener serves QUIC when the stock quicEnable 1 is
//     set; nothing here configures it.
//   - That OpenLiteSpeed serves a challenge file through this context, and
//     that it loads root-only 0600 keys on a graceful restart; the source
//     reading above says so, and the dev VM proof is where it is run.
//   - That "openlitespeed -t" reports no warning for the vhost cache block,
//     that ls_enabled 0 keeps a suspended site's earlier cached pages from
//     being served, and that a WordPress page with the plugin answers
//     "X-LiteSpeed-Cache: hit"; the php-site dev VM proof checks the last
//     one.
package olsweb
