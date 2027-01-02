package api

import (
	"net/http"
	"path"
	"slices"
	"strings"

	"sifruno/internal/operator"
)

// What a customer may do, in one place. A customer's session, and an admin's
// while it views the panel as a customer, are restricted (operator.Principal):
// they reach a route only when this table allows it, and a route whose
// address names a website only for that customer's own websites. Every
// route the panel registers has an entry, adminOnly included;
// TestCustomerRouteTableCoversEveryRoute fails when a route is added
// without a decision, or an entry names a route that does not exist.
//
// A customer may list and open its websites, change their domains,
// redirects, Always use HTTPS, their own certificate (or go back to a free
// one), protected folders and blocked addresses,
// scan them for malware and move what a scan found to quarantine, keep it
// or put it back (website_malware.go),
// databases (phpMyAdmin included), open its WordPress admin signed in
// (website_wordpress_login.go), check its WordPress for updates and install
// them, after a backup (website_wordpress_updates.go), files,
// the SSH keys that open those files over SFTP, and scheduled jobs, read
// and change their PHP settings, read their logs, usage and CPU and memory use,
// check where their domains point, read
// their domain's DNS zone here and change the records the host does not
// keep, one by one or from a zone file (website_dns.go and
// website_dns_import.go, issue #159), the zone file a move kept included,
// see and restore their backups, and download their website as a cPanel
// backup file, read
// their website's email, make and change its mailboxes and forwarders, set a
// mailbox's automatic reply and spam handling, choose
// its catch-all and write its mail's records into its zone
// (website_email.go, issue #158), check whether its mail should reach
// inboxes (website_mail_health.go), read the host's name and contact, and
// ask its host for more disk space, mailboxes or another PHP version
// (customer_requests.go), which changes nothing by itself. It
// may not turn email on or off or change its allowance, change the host's contact, turn DNS hosting on or off, change a
// zone's name servers or the records the host keeps, create, suspend,
// resume or delete a website, change its PHP version, folder, plan or limits,
// install the malware scanner or turn on the weekly scan, see or change the named plans,
// take a backup by itself (the one before a restore or a WordPress update is the
// server's), set up backup storage, see the
// server, use API tokens, see other customers, run the New website wizard,
// move a website here from another server, or use the older static sites.
// One exception: a reseller an admin lets make websites runs the wizard, on
// its own plans and up to its number, and reads its own jobs
// (reseller_websites.go), and makes test copies of its own websites
// (website_copy.go); the routes for that are resellerMakes and resellerOwn.
// It changes PHP settings only as far as the admin allows on Settings, and
// uses a website's tools only as far as the website's plan has them
// (plan_tools.go).
// (PHP version and the folder repair stay admin-only: Jev, 0.82.)

type customerAccess int

const (
	// adminOnly: a restricted session is refused (403).
	adminOnly customerAccess = iota
	// customerOpen: no website in the address and nothing about anyone
	// else: the panel page itself, and the session's own sign-in routes.
	customerOpen
	// ownWebsite: the {account_id} in the address must be one of the
	// customer's websites; any other ID, real or not, gets one answer (404).
	ownWebsite
	// ownWebsites: the handler answers with the customer's websites only.
	ownWebsites
	// resellerMakes: refused as adminOnly is, but for the login of a
	// reseller that makes websites (operator.Principal.MakesWebsites), and an
	// admin viewing as it. The handler holds it to its own plans, number and
	// jobs, and lets the viewing admin start nothing.
	resellerMakes
	// resellerOwn: both resellerMakes and ownWebsite.
	resellerOwn
)

const websiteID = "account_id"

var customerRoutes = map[string]customerAccess{
	// The panel page and its assets hold no data. The catch-all also answers
	// 404 for any /api/ or /openapi path no other route serves.
	"/": customerOpen,

	// Sign-in, the session itself, and a customer's own setup link.
	"POST /api/v1/session/login":                 customerOpen,
	"GET /api/v1/session":                        customerOpen,
	"POST /api/v1/session/logout":                customerOpen,
	"GET /api/v1/session/setup":                  customerOpen,
	"POST /api/v1/session/customer-setup/begin":  customerOpen,
	"POST /api/v1/session/customer-setup/finish": customerOpen,

	// A sign-in link an admin made for one website's customer
	// (internal/operator/sign_in_link.go): the link is the proof, as a
	// setup link is.
	"POST /api/v1/session/sign-in-link/finish": customerOpen,

	// A new password for a customer who forgot the old one
	// (internal/operator/password_reset.go): the emailed link and a code from
	// the login's own app are the proof, and nobody is signed in yet.
	"GET /api/v1/session/password-reset":          customerOpen,
	"POST /api/v1/session/password-reset/request": customerOpen,
	"POST /api/v1/session/password-reset/open":    customerOpen,
	"POST /api/v1/session/password-reset/finish":  customerOpen,

	// An admin viewing as a customer must be able to go back.
	"POST /api/v1/session/view-as/end": customerOpen,
	// The signed-in person's own password and authenticator app. The
	// operator refuses an admin viewing as a customer: the login is the
	// customer's.
	"POST /api/v1/session/password":             customerOpen,
	"POST /api/v1/session/authenticator/begin":  customerOpen,
	"POST /api/v1/session/authenticator/finish": customerOpen,
	// Signing in with a passkey needs no session; the person's own passkeys
	// are its own, and the operator refuses an admin viewing as a customer.
	"GET /api/v1/session/passkey-login":         customerOpen,
	"POST /api/v1/session/passkey-login/begin":  customerOpen,
	"POST /api/v1/session/passkey-login/finish": customerOpen,
	"GET /api/v1/session/passkeys":              customerOpen,
	"POST /api/v1/session/passkeys/begin":       customerOpen,
	"POST /api/v1/session/passkeys/finish":      customerOpen,
	"POST /api/v1/session/passkeys/{id}/remove": customerOpen,
	// Where the person is signed in, and signing other browsers out. The
	// operator gives a customer the sessions of its own login only, answers
	// another person's session as one that does not exist, and refuses an
	// admin viewing as a customer: the customer's sessions are its own.
	"GET /api/v1/session/sessions":              customerOpen,
	"POST /api/v1/session/sessions/{id}/revoke": customerOpen,
	"POST /api/v1/session/revoke-others":        customerOpen,
	// Who else signs in for the customer. The operator admits the customer's
	// own login only, to its own people only, and each change needs its
	// password and code or its passkey: not a person it added, and not an
	// admin viewing as the customer (internal/operator/customer_people.go).
	"GET /api/v1/session/people":                        customerOpen,
	"POST /api/v1/session/people/{username}/add":        customerOpen,
	"POST /api/v1/session/people/{username}/setup-link": customerOpen,
	"POST /api/v1/session/people/{username}/remove":     customerOpen,
	// A reseller's own customers. The operator admits the login of a customer
	// an admin made a reseller, to the customers it added and its own
	// websites only: not a person it added, not any other customer, and an
	// admin viewing as the reseller to the list alone
	// (internal/operator/customer_resellers.go).
	"GET /api/v1/session/my-customers":                        customerOpen,
	"POST /api/v1/session/my-customers":                       customerOpen,
	"POST /api/v1/session/my-customers/{username}/websites":   customerOpen,
	"POST /api/v1/session/my-customers/{username}/profile":    customerOpen,
	"POST /api/v1/session/my-customers/{username}/state":      customerOpen,
	"POST /api/v1/session/my-customers/{username}/setup-link": customerOpen,
	"POST /api/v1/session/my-customers/{username}/delete":     customerOpen,
	// What another Sifruno's Servers page reads (look.go).
	"GET /api/v1/look": adminOnly,
	// The other servers, and their tokens (servers.go).
	"GET /api/v1/servers":              adminOnly,
	"GET /api/v1/servers/readings":     adminOnly,
	"POST /api/v1/servers":             adminOnly,
	"POST /api/v1/servers/{id}":        adminOnly,
	"POST /api/v1/servers/{id}/remove": adminOnly,
	// A second token, and websites on that server with it (servers_manage.go).
	"POST /api/v1/servers/{id}/manage":                      adminOnly,
	"POST /api/v1/servers/{id}/manage/remove":               adminOnly,
	"GET /api/v1/servers/{id}/websites":                     adminOnly,
	"POST /api/v1/servers/{id}/websites":                    adminOnly,
	"GET /api/v1/servers/{id}/websites/{website_id}":        adminOnly,
	"POST /api/v1/servers/{id}/websites/{website_id}/state": adminOnly,
	"GET /api/v1/servers/{id}/jobs/{job_id}":                adminOnly,
	"POST /api/v1/servers/{id}/changes/{change_id}/dismiss": adminOnly,

	// The panel's own management: admins only. A customer's name and
	// contact email (profile) are the admin's records: the customer neither
	// reads nor changes them.
	"POST /api/v1/session/setup/totp":                      adminOnly,
	"POST /api/v1/session/setup/admin":                     adminOnly,
	"GET /api/v1/session/tokens":                           adminOnly,
	"POST /api/v1/session/tokens":                          adminOnly,
	"POST /api/v1/session/tokens/{id}/revoke":              adminOnly,
	"GET /api/v1/session/customers":                        adminOnly,
	"POST /api/v1/session/customers":                       adminOnly,
	"POST /api/v1/session/customers/{username}/websites":   adminOnly,
	"POST /api/v1/session/customers/{username}/profile":    adminOnly,
	"POST /api/v1/session/customers/{username}/state":      adminOnly,
	"POST /api/v1/session/customers/{username}/setup-link": adminOnly,
	"POST /api/v1/session/customers/{username}/delete":     adminOnly,
	"POST /api/v1/session/customers/{username}/people":     adminOnly,
	"POST /api/v1/session/customers/{username}/reseller":   adminOnly,
	"POST /api/v1/session/view-as":                         adminOnly,
	"POST /api/v1/session/admins/{username}/reset":         adminOnly,
	"GET /api/v1/session/admins":                           adminOnly,
	"POST /api/v1/session/admins/{username}/add":           adminOnly,
	"POST /api/v1/session/admins/{username}/setup-link":    adminOnly,
	"POST /api/v1/session/admins/{username}/reset-sign-in": adminOnly,
	"POST /api/v1/session/admins/{username}/remove":        adminOnly,

	// Websites: the list and one website's page. dns-check is the Main
	// domain card's "Check now": a read that looks up only the website's
	// own domain and its www, limited per website (dns_check.go). Only an
	// admin makes a sign-in link for a website's customer, or that customer's
	// login (the WHMCS client area), never a customer.
	"GET /api/v1/websites/sites":                               ownWebsites,
	"GET /api/v1/websites/sites/{account_id}":                  ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/domain-add":      ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/domain-remove":   ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/redirect-add":    ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/redirect-remove": ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/always-https":    ownWebsite,
	// A website's own certificate and going back to a free one
	// (own_certificate.go): the customer's certificate for its own
	// website. Its key reaches the Panel helper only.
	"POST /api/v1/websites/sites/{account_id}/own-certificate":  ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/free-certificate": ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/protection":        ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/protection":       ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/dns-check":         ownWebsite,
	// The web application firewall (firewall.go): a customer turns it off
	// for its own website, leaves rules out and sees what it matched there.
	// The server's setting and every website's matched requests are the
	// admin's.
	"GET /api/v1/websites/sites/{account_id}/firewall":        ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/firewall":       ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/firewall/events": ownWebsite,
	"GET /api/v1/websites/firewall":                           adminOnly,
	"POST /api/v1/websites/firewall":                          adminOnly,
	"GET /api/v1/websites/firewall/events":                    adminOnly,
	"POST /api/v1/websites/sites/{account_id}/php":            adminOnly,
	"POST /api/v1/websites/sites/{account_id}/disk":           adminOnly,
	"POST /api/v1/websites/sites/{account_id}/plan":           adminOnly,
	"GET /api/v1/websites/dns-zones":                          adminOnly,     // every website's
	"GET /api/v1/websites/plans":                              resellerMakes, // its own plans
	"POST /api/v1/websites/plans":                             adminOnly,
	"POST /api/v1/websites/plans/{id}":                        adminOnly,
	"POST /api/v1/websites/plans/{id}/delete":                 adminOnly,
	"GET /api/v1/websites/sites/{account_id}/php-settings":    ownWebsite,
	// A customer changes only the PHP settings an admin allows, up to the
	// admin's limit for each (php_limits.go); until then none.
	"POST /api/v1/websites/sites/{account_id}/php-settings":                    ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/state":                           adminOnly,
	"POST /api/v1/websites/sites/{account_id}/folder":                          adminOnly,
	"POST /api/v1/websites/sites/{account_id}/delete":                          adminOnly,
	"POST /api/v1/websites/sites/{account_id}/note":                            adminOnly, // and never in a customer's answer
	"POST /api/v1/websites/sites/{account_id}/sign-in-link":                    adminOnly,
	"POST /api/v1/websites/sites/{account_id}/customer-login":                  adminOnly,
	"GET /api/v1/websites/sites/{account_id}/wordpress-updates":                ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/dns":                              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/wordpress-updates":               ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/wordpress-login":                 ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/dns/enable":                      adminOnly,
	"POST /api/v1/websites/sites/{account_id}/dns/records":                     ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/dns/import/old":                   ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/dns/import/preview":              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/dns/import":                      ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/dns/nameservers":                 adminOnly,
	"POST /api/v1/websites/sites/{account_id}/dns/sign":                        adminOnly,
	"POST /api/v1/websites/sites/{account_id}/dns/unsign":                      adminOnly,
	"POST /api/v1/websites/sites/{account_id}/dns/disable":                     adminOnly,
	"GET /api/v1/websites/sites/{account_id}/email":                            ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/enable":                    adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/allowance":                 adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/disable":                   adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes":                 ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/password":        ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/quota":           ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/delete":          ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/email/mailboxes/{name}/settings":  ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/reply":           ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/mailboxes/spam":            ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/forwarders":                ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/forwarders/change":         ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/forwarders/delete":         ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/catch-all":                 ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/email/dns":                       ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/email/health":                     ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/email/move":                       adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/move/look":                 adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/move/file":                 adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/move/mailboxes":            adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/move/copy":                 adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/move/stop":                 adminOnly,
	"GET /api/v1/websites/sites/{account_id}/email/move/report/{name}":         adminOnly,
	"GET /api/v1/websites/sites/{account_id}/email/move/arrival":               adminOnly,
	"POST /api/v1/websites/sites/{account_id}/email/move/finish":               adminOnly,
	"GET /api/v1/websites/sites/{account_id}/databases":                        ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/databases":                       ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/databases/users":                 ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/databases/{name}/delete":         ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/databases/users/{user}/password": ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/databases/users/{user}/delete":   ownWebsite,
	// phpMyAdmin opens on its own origin, signed in as a temporary user
	// limited to this website's databases (internal/phpmyadmin).
	"POST /api/v1/websites/sites/{account_id}/databases/phpmyadmin": ownWebsite,
	// A copy of one of this website's databases.
	"POST /api/v1/websites/sites/{account_id}/databases/{name}/download": ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/databases/{name}/download":  ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/files":                      ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/files/content":              ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/files/download":             ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/save":                ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/folder":              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/rename":              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/delete":              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/mode":                ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/upload":              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/extract":             ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/compress":            ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/copy":                ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/files/trash":                ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/put-back":            ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/purge":               ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/files/empty-trash":         ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/git":                        ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/git/connect":               ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/git/deploy":                ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/git/automatic":             ownWebsite,
	// A preview is a hosting account of its own, beyond the website's plan.
	"POST /api/v1/websites/sites/{account_id}/git/previews":   adminOnly,
	"POST /api/v1/websites/sites/{account_id}/git/disconnect": ownWebsite,
	// An app in a container: its customer sees whether it runs and what it
	// wrote, and only an admin sets it up or changes it.
	"GET /api/v1/websites/sites/{account_id}/container":         ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/container/log":     ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/container":        adminOnly,
	"POST /api/v1/websites/sites/{account_id}/container/start":  adminOnly,
	"POST /api/v1/websites/sites/{account_id}/container/stop":   adminOnly,
	"POST /api/v1/websites/sites/{account_id}/container/newest": adminOnly,
	"POST /api/v1/websites/sites/{account_id}/container/remove": adminOnly,
	"GET /api/v1/websites/sites/{account_id}/sftp-keys":         ownWebsite,
	"PUT /api/v1/websites/sites/{account_id}/sftp-keys":         ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/cron":              ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/cron":             ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/cron/run":         ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/logs/{kind}":       ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/usage":             ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/resource-use":      ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/usage-history":     ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/backups":           ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/backups":          adminOnly,
	// A customer's restore backs the website up as it is first, and waits
	// while the website is suspended (backups.go).
	"POST /api/v1/websites/sites/{account_id}/backups/restore":      ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/backups/files":         ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/backups/restore-file": ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/backups/drill":        adminOnly,
	// A test copy over the website it was made of, which is a restore from
	// another place. The login must have the copy too (website_put_live.go).
	"GET /api/v1/websites/sites/{account_id}/put-live":       ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/put-live":      ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/put-live-undo": ownWebsite,
	"GET /api/v1/websites/backup-storage":                    adminOnly,
	"POST /api/v1/websites/backup-storage":                   adminOnly,
	"POST /api/v1/websites/backup-storage/password":          adminOnly,
	"POST /api/v1/websites/backup-storage/password-saved":    adminOnly,
	"POST /api/v1/websites/backup-storage/server-copy":       adminOnly,
	"POST /api/v1/websites/backup-storage/lock-check":        adminOnly,
	// Backups of websites that are not on this server: other people's.
	"POST /api/v1/websites/backup-storage/open":                 adminOnly,
	"GET /api/v1/websites/backup-storage/old-websites":          adminOnly,
	"POST /api/v1/websites/backup-storage/old-websites/restore": adminOnly,

	// The way back: the site as a cPanel backup file. It holds what the
	// customer's own Files and Databases pages already give it.
	"GET /api/v1/websites/sites/{account_id}/backups/export":          ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/backups/export":         ownWebsite,
	"GET /api/v1/websites/sites/{account_id}/backups/export/download": ownWebsite,

	// The New website wizard and its jobs. An admin's list has every
	// website's, a reseller's its own.
	"POST /api/v1/websites/wordpress": resellerMakes,
	"POST /api/v1/websites/php":       resellerMakes,
	"GET /api/v1/websites/apps":       resellerMakes,
	"POST /api/v1/websites/apps":      resellerMakes,
	// A test copy is a new website, of one the login has.
	"POST /api/v1/websites/sites/{account_id}/copy": resellerOwn,
	// Installing a PHP version changes the server, not one website; the
	// list of versions is read by New website.
	"GET /api/v1/websites/php-versions":  resellerMakes,
	"POST /api/v1/websites/php-versions": adminOnly,
	"GET /api/v1/websites/php-limits":    adminOnly,
	"POST /api/v1/websites/php-limits":   adminOnly,
	// Malware scanning (website_malware.go): installing the scanner and the
	// weekly scan of every website change the server; a customer scans its
	// own website, moves what a scan found to quarantine, keeps it or puts
	// it back.
	"GET /api/v1/websites/malware-scanner":                        adminOnly,
	"POST /api/v1/websites/malware-scanner":                       adminOnly,
	"POST /api/v1/websites/malware-weekly":                        adminOnly,
	"GET /api/v1/websites/sites/{account_id}/malware":             ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/malware-scan":       ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/malware-quarantine": ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/malware-keep":       ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/malware-put-back":   ownWebsite,
	// A shell on the server, as a website's user (website_terminal.go): an
	// admin's own sign-in only, and never while it views as a customer.
	"GET /api/v1/websites/terminals":                                         adminOnly,
	"POST /api/v1/websites/terminals":                                        adminOnly,
	"POST /api/v1/websites/sites/{account_id}/terminals":                     adminOnly,
	"GET /api/v1/websites/sites/{account_id}/terminals/{terminal_id}/output": adminOnly,
	"POST /api/v1/websites/sites/{account_id}/terminals/{terminal_id}/input": adminOnly,
	"POST /api/v1/websites/sites/{account_id}/terminals/{terminal_id}/close": adminOnly,
	"GET /api/v1/websites/jobs":                                              resellerMakes,
	"GET /api/v1/websites/jobs/{id}":                                         resellerMakes,
	"GET /api/v1/websites/allowance":                                         resellerMakes,

	// Updating Sifruno on the server (updates.go).
	"GET /api/v1/updates":         adminOnly,
	"POST /api/v1/updates":        adminOnly,
	"POST /api/v1/updates/helper": adminOnly,

	// The services websites run on, their logs and a restart
	// (hosting_services.go): the whole server's.
	"GET /api/v1/hosting-services":                    adminOnly,
	"GET /api/v1/hosting-services/{service}/log":      adminOnly,
	"POST /api/v1/hosting-services/{service}/restart": adminOnly,
	// The messages that wait to leave the server (mail_queue.go): every
	// customer's.
	"GET /api/v1/mail-queue":         adminOnly,
	"POST /api/v1/mail-queue/retry":  adminOnly,
	"POST /api/v1/mail-queue/remove": adminOnly,
	// The firewall and sign-in blocking (security.go): the whole server's.
	"GET /api/v1/security":                  adminOnly,
	"POST /api/v1/security/install":         adminOnly,
	"POST /api/v1/security/signin-blocking": adminOnly,
	"POST /api/v1/security/unblock":         adminOnly,
	"POST /api/v1/security/never-block":     adminOnly,
	"POST /api/v1/security/firewall/start":  adminOnly,
	// How safe the server is, and the checks set aside (security_advice.go).
	"GET /api/v1/security/advice":             adminOnly,
	"POST /api/v1/security/advice/dismiss":    adminOnly,
	"POST /api/v1/security/advice/bring-back": adminOnly,

	// The host's name and support contact (host_contact.go): every customer
	// reads it, since it names who runs the server and how to reach them;
	// nothing in it is about one customer. Only an admin saves it.
	"GET /api/v1/host-contact":  customerOpen,
	"POST /api/v1/host-contact": adminOnly,

	// The brand in place of Sifruno's: every session reads the one it sees,
	// and the sign-in page the server's. An admin sets the server's. The
	// handler admits a reseller's own login to its own, and an admin viewing
	// as it to reading that (myBrandOwner in brand.go).
	"GET /api/v1/brand":               customerOpen,
	"GET /api/v1/session/brand":       customerOpen,
	"GET /api/v1/brand/server":        adminOnly,
	"POST /api/v1/brand/server":       adminOnly,
	"POST /api/v1/brand/server/reset": adminOnly,
	"GET /api/v1/brand/mine":          customerOpen,
	"POST /api/v1/brand/mine":         customerOpen,
	"POST /api/v1/brand/mine/reset":   customerOpen,

	// The admin's notice to every customer (customer_notice.go): it is
	// written for them, and says nothing about one of them. The route gives a
	// customer only a notice that is shown now. Only an admin writes it.
	"GET /api/v1/customer-notice":  customerOpen,
	"POST /api/v1/customer-notice": adminOnly,

	// What the customer asks its host for about the website, its own requests
	// only. The handlers refuse an admin's own session, and let an admin
	// viewing as a customer send nothing (customer_requests.go).
	"GET /api/v1/websites/sites/{account_id}/requests":          ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/request-send":     ownWebsite,
	"POST /api/v1/websites/sites/{account_id}/request-withdraw": ownWebsite,
	// Every customer's requests to the host, and the answers.
	"GET /api/v1/customer-requests":                      adminOnly,
	"POST /api/v1/customer-requests/{request_id}/answer": adminOnly,
	// What a reseller's own customers asked it for, and its answers. The
	// handlers admit the reseller's own login, to its customers' only, as the
	// operator does for my-customers, and an admin viewing as the reseller to
	// the list alone (reseller_requests.go).
	"GET /api/v1/my-customer-requests":                      customerOpen,
	"POST /api/v1/my-customer-requests/{request_id}/answer": customerOpen,

	// The status page's settings (status_page.go). The page itself is for
	// everyone and is not in this table: the gate answers it before it asks
	// who is there, and only while the page is on.
	"GET /api/v1/status-page/settings":         adminOnly,
	"POST /api/v1/status-page/settings":        adminOnly,
	"POST /api/v1/status-page/messages":        adminOnly,
	"POST /api/v1/status-page/messages/update": adminOnly,
	"POST /api/v1/status-page/messages/close":  adminOnly,
	"POST /api/v1/status-page/messages/remove": adminOnly,

	// Alerts (alerts.go): what needs attention names every website on the
	// server, and the settings hold the webhook address, a secret. Admin
	// only, reading included.
	"GET /api/v1/alerts":         adminOnly,
	"POST /api/v1/alerts":        adminOnly,
	"POST /api/v1/alerts/test":   adminOnly,
	"GET /api/v1/alerts/limits":  adminOnly,
	"POST /api/v1/alerts/limits": adminOnly,

	// Event webhooks (webhooks.go): the addresses and secrets of an admin's
	// other programs, and what they were told of every customer. Admin only,
	// reading included.
	"GET /api/v1/webhooks":                      adminOnly,
	"POST /api/v1/webhooks":                     adminOnly,
	"POST /api/v1/webhooks/{webhook_id}":        adminOnly,
	"POST /api/v1/webhooks/{webhook_id}/remove": adminOnly,
	"POST /api/v1/webhooks/{webhook_id}/secret": adminOnly,
	"POST /api/v1/webhooks/{webhook_id}/test":   adminOnly,

	// Outgoing email and alerts by email (outgoing_email.go): the account
	// holds a password. Admin only, reading included.
	"GET /api/v1/outgoing-email":             adminOnly,
	"POST /api/v1/outgoing-email":            adminOnly,
	"POST /api/v1/outgoing-email/test":       adminOnly,
	"POST /api/v1/outgoing-email/setup-link": adminOnly,
	// AI help (ai_help.go): the settings hold a key, and a website's log
	// lines leave through preview and send, and by themselves where an admin
	// turned automatic on (ai_help_auto_routes.go).
	"GET /api/v1/ai-help":                                  adminOnly,
	"POST /api/v1/ai-help":                                 adminOnly,
	"POST /api/v1/ai-help/models":                          adminOnly,
	"POST /api/v1/ai-help/websites/{account_id}/preview":   adminOnly,
	"POST /api/v1/ai-help/websites/{account_id}/send":      adminOnly,
	"GET /api/v1/ai-help/websites/{account_id}/automatic":  adminOnly,
	"POST /api/v1/ai-help/websites/{account_id}/automatic": adminOnly,
	// AI assistants (mcp.go): whether one may connect at /mcp.
	"GET /api/v1/mcp":           adminOnly,
	"POST /api/v1/mcp":          adminOnly,
	"GET /api/v1/alerts/email":  adminOnly,
	"POST /api/v1/alerts/email": adminOnly,
	// Emails to customers about disk space (space_mail.go): the answer names
	// customers' addresses.
	"GET /api/v1/alerts/customers":       adminOnly,
	"POST /api/v1/alerts/customers":      adminOnly,
	"GET /api/v1/alerts/customers/cron":  adminOnly,
	"POST /api/v1/alerts/customers/cron": adminOnly,
	// Links for a forgotten password: the answer names customers and their
	// addresses.
	"GET /api/v1/alerts/customers/password":  adminOnly,
	"POST /api/v1/alerts/customers/password": adminOnly,

	// The record of changes (activity.go): it names every customer and
	// website on the server. Admin only.
	"GET /api/v1/activity": adminOnly,

	// Settings, Panel address (panel_address.go): how people reach the
	// panel and the certificate it serves there. It is about the server,
	// not a customer's websites. Admin only.
	"GET /api/v1/settings/panel-address": adminOnly,

	// Hosting accounts: create, suspend, plans, delete, previews.
	"GET /api/v1/accounts":              adminOnly,
	"POST /api/v1/accounts":             adminOnly,
	"GET /api/v1/accounts/capability":   adminOnly,
	"POST /api/v1/accounts/{id}/state":  adminOnly,
	"POST /api/v1/accounts/{id}/plan":   adminOnly,
	"POST /api/v1/accounts/{id}/delete": adminOnly,
	"/api/v1/accounts/web-preview":      adminOnly,
	// An unfinished create's leftovers, removed so other accounts unblock.
	"POST /api/v1/accounts/{id}/abandon-create": adminOnly,
	// An unfinished delete's leftovers, removed so other accounts unblock.
	"POST /api/v1/accounts/{id}/finish-delete": adminOnly,

	// The older static sites, which are the server's, not a customer's.
	"GET /api/v1/sites":                                  adminOnly,
	"POST /api/v1/sites":                                 adminOnly,
	"POST /api/v1/sites/import":                          adminOnly,
	"GET /api/v1/sites/{id}":                             adminOnly,
	"DELETE /api/v1/sites/{id}":                          adminOnly,
	"PUT /api/v1/sites/{id}/name":                        adminOnly,
	"POST /api/v1/sites/{id}/rename":                     adminOnly,
	"PUT /api/v1/sites/{id}/domain":                      adminOnly,
	"POST /api/v1/sites/{id}/state":                      adminOnly,
	"GET /api/v1/sites/{id}/files":                       adminOnly,
	"GET /api/v1/sites/{id}/file":                        adminOnly,
	"PUT /api/v1/sites/{id}/file":                        adminOnly,
	"DELETE /api/v1/sites/{id}/file":                     adminOnly,
	"PUT /api/v1/sites/{id}/upload":                      adminOnly,
	"POST /api/v1/sites/{id}/upload":                     adminOnly,
	"GET /api/v1/sites/{id}/files/download":              adminOnly,
	"GET /api/v1/sites/{id}/backups":                     adminOnly,
	"POST /api/v1/sites/{id}/backups":                    adminOnly,
	"GET /api/v1/sites/{id}/backups/{backupID}/download": adminOnly,
	"POST /api/v1/sites/{id}/remove-backup":              adminOnly,
	"POST /api/v1/sites/{id}/restore":                    adminOnly,
	"POST /api/v1/sites/{id}/restore-preview":            adminOnly,
	"POST /api/v1/sites/{id}/restore-file":               adminOnly,
	"POST /api/v1/sites/{id}/restore-file-preview":       adminOnly,
	"POST /api/v1/sites/{id}/archive-restore":            adminOnly,
	"POST /api/v1/sites/{id}/archive-restore-preview":    adminOnly,
	"GET /api/v1/sites/{id}/backup-schedule":             adminOnly,
	"PUT /api/v1/sites/{id}/backup-schedule":             adminOnly,

	// The server, the panel's settings, and the API description.
	"GET /api/v1/server":             adminOnly,
	"GET /api/v1/second-name-server": adminOnly,
	"GET /api/v1/services":           adminOnly,
	"GET /api/v1/status":             adminOnly,
	"GET /api/v1/platform":           adminOnly,
	"GET /api/v1/trail":              adminOnly,
	"GET /api/v1/budget":             adminOnly,
	"GET /openapi.json":              adminOnly,
	"GET /openapi.yaml":              adminOnly,
	"GET /openapi-3.0.json":          adminOnly,
	"GET /openapi-3.0.yaml":          adminOnly,

	// Moving a website here from another server: it needs root on the old
	// server and makes a hosting account, so it is the operator's.
	"POST /api/v1/websites/migrations/sources":                  adminOnly,
	"POST /api/v1/websites/migrations/whm":                      adminOnly,
	"POST /api/v1/websites/migrations/archive":                  adminOnly,
	"GET /api/v1/websites/migrations/sources/{id}":              adminOnly,
	"POST /api/v1/websites/migrations/sources/{id}/login":       adminOnly,
	"POST /api/v1/websites/migrations/sources/{id}/host-key":    adminOnly,
	"GET /api/v1/websites/migrations/sources/{id}/accounts":     adminOnly,
	"GET /api/v1/websites/migrations/sources/{id}/sites":        adminOnly,
	"POST /api/v1/websites/migrations/sources/{id}/install-key": adminOnly,
	"POST /api/v1/websites/migrations/sources/{id}/cancel":      adminOnly,
	"POST /api/v1/websites/migrations":                          adminOnly,
	"POST /api/v1/websites/migrations/{id}/verify":              adminOnly,
	"POST /api/v1/websites/migrations/{id}/accept":              adminOnly,
	"POST /api/v1/websites/migrations/{id}/ready":               adminOnly,
	// Key lines a migration could not prove removed from an old server.
	"GET /api/v1/websites/migrations/stale-keys":               adminOnly,
	"POST /api/v1/websites/migrations/stale-keys/{id}/cleared": adminOnly,

	// The WHM compatibility transport and cPanel paths.
	"/json-api/":         adminOnly,
	"/execute/":          adminOnly,
	"/cpsess":            adminOnly,
	"/scripts/":          adminOnly,
	"/usr/local/cpanel/": adminOnly,
}

// customerAllowedRoutes lists the routes the table lets a restricted session
// use, sorted. The session routes hand it to the panel
// (operator.Manager.SetCustomerRoutes), which shows a restricted viewer only
// the controls these allow, so the panel and this table cannot disagree. An
// ownWebsite route is listed too: its website must still be the customer's.
func customerAllowedRoutes() []string {
	var allowed []string
	for pattern, access := range customerRoutes {
		if access != adminOnly && access != resellerMakes && access != resellerOwn {
			allowed = append(allowed, pattern)
		}
	}
	slices.Sort(allowed)
	return allowed
}

// resellerRoutes are the ones a login that makes websites may use beyond
// those, for the same list.
func resellerRoutes() []string {
	var routes []string
	for pattern, access := range customerRoutes {
		if access == resellerMakes || access == resellerOwn {
			routes = append(routes, pattern)
		}
	}
	return routes
}

// customerAdmitted applies the table to a restricted principal and answers
// the request when it is refused. The route is the one the mux will serve:
// a path the mux would clean or redirect, or one with escaped characters,
// is refused first, so the address the table reads is the one the handler
// gets.
func customerAdmitted(w http.ResponseWriter, r *http.Request, mux *routeMux, p operator.Principal) bool {
	if r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path {
		refuseCustomerRoute(w)
		return false
	}
	_, pattern := mux.Handler(r)
	access := customerRoutes[pattern]
	if (access == resellerMakes || access == resellerOwn) && !p.MakesWebsites() {
		refuseCustomerRoute(w)
		return false
	}
	switch access {
	case customerOpen, ownWebsites, resellerMakes:
		return true
	case ownWebsite, resellerOwn:
		id, ok := patternValue(pattern, r.URL.Path, websiteID)
		if ok && p.Owns(id) {
			return true
		}
		// Not this customer's, or no such website: one answer for both.
		operator.WriteError(w, 404, "website_not_found", websiteNotFound)
		return false
	default:
		refuseCustomerRoute(w)
		return false
	}
}

func refuseCustomerRoute(w http.ResponseWriter) {
	operator.WriteError(w, 403, "customer_not_allowed", "Your login cannot use this part of the panel. It manages your own websites; ask your host for anything else.")
}

// patternValue reads the path segment a pattern's {name} matched. Patterns
// in the table have one segment per wildcard and no {name...} wildcards.
func patternValue(pattern, urlPath, name string) (string, bool) {
	if _, p, found := strings.Cut(pattern, " "); found {
		pattern = p
	}
	want, got := strings.Split(pattern, "/"), strings.Split(urlPath, "/")
	if len(want) != len(got) {
		return "", false
	}
	for i, segment := range want {
		if segment == "{"+name+"}" {
			return got[i], true
		}
	}
	return "", false
}

// customerScope is the gate every request meets first: a request carrying a
// restricted session is held to the table even on routes loopback serves
// without a session. Authorize checks the table again (admit), because an
// admin's session can start or stop viewing as a customer between the two.
func customerScope(w http.ResponseWriter, r *http.Request, mux *routeMux, o Options) bool {
	if o.Operator == nil {
		return true
	}
	p, restricted, ok := o.Operator.Scope(r)
	switch {
	case !restricted:
		return true
	case !ok:
		operator.WriteError(w, 401, "login_disabled", "Your panel session ended: the login was turned off or removed, or the customer you were viewing was removed. Reload the page.")
		return false
	}
	// A change this table refuses is still recorded, by this principal.
	noteActivity(r, p)
	return customerAdmitted(w, r, mux, p) && planAdmits(w, r, mux, o)
}
