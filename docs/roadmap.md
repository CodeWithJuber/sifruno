# Roadmap

What is planned and how far it is. [Features](features.md) says what each part is for and how to turn it on. Three words are used in one way here:

- **Done:** built, and a saved run on the AlmaLinux 9 dev VM or a real AlmaLinux 9 server shows it working. The link goes to that run.
- **Built:** in the code, with tests, and not yet run on the dev VM, or run without a saved transcript.
- **Now, waiting, later, not planned:** not built.

The latest release is v0.9.12, of 2027-01-02. What came after it is in `main` and in the "Unreleased" part of the [changelog](../CHANGELOG.md), and reaches servers with the next release.

## Before the first paying customer

Sifruno is in Phase 1 and not yet for paying customers. Two things come first, and no code of ours can stand in for them:

1. **A person reviews the root broker, sign-in, permissions, credentials and the switch of a moved website:** the commits marked "needs human review". [Architecture](architecture.md#for-a-reviewer) says where to start.
2. **Moves are proven on HostLelo's own cPanel servers.** Every saved move from cPanel so far was from a stand-in that answers as cPanel's public documentation says.

## Phase 0: prove the ground

| Part | State |
| --- | --- |
| A WordPress website on OpenLiteSpeed, its PHP running as its own user | Done: [run](proofs/phase0-proof1-wordpress-ols.txt) |
| The root broker makes a Linux user that signs in over SFTP and has no shell | Done: [run](proofs/phase0-proof2-broker-sftp.txt) |
| A moved website compared with the original | Rehearsed: [run](proofs/phase0-proof3-rehearsal-migrate-verify.txt). Open: the same with a website on a real cPanel server |

## Phase 1: host WordPress and PHP websites

| Part | State |
| --- | --- |
| New website wizard, WordPress and PHP | Done: [dev VM](proofs/phase1-wordpress-wizard.txt), [a real server](proofs/README.md#phase-1-on-a-real-server-2026-11-25) |
| Domains, redirects, certificates, "Always use HTTPS" | Done: [domains](proofs/real-server-2026-11-25/site-domains.txt), [certificates](proofs/real-server-2026-11-25/auto-certificates.txt), [HTTPS](proofs/real-server-2026-11-25/always-https.txt) |
| A website's own certificate: install a bought certificate and its key on Domains and SSL, left alone by the renewal, shown as the website's own on Certificates, and back to a free one | Built, not yet run on the dev VM (`proof.sh own-certificate`) |
| Protected folders (a password for a folder) and blocked addresses | Done: [run](proofs/release-0.9.7-vm/folder-guard.txt) |
| A web application firewall (ModSecurity with the OWASP Core Rule Set), opt-in with `--waf` and off until an admin turns it on: Detect only or Block, matched requests in Security, and a website's own switch and rules off on its Protection page | Done: [run](proofs/release-0.9.7-vm/security-waf.txt) |
| Files, cron jobs, logs, disk and traffic | Done: [files](proofs/README.md#the-file-manager-on-the-dev-vm), [the rest](proofs/real-server-2026-11-25/site-tools.txt) |
| A trash for deleted files: put back, delete for good, empty | Done: [run](proofs/after-0.9.10-vm/files-trash.txt), and [its page](proofs/release-0.9.11-vm/trash-and-run-now.txt) |
| How each cron job's last run went, on its page and on the website's Overview. The customer's Home and the list of websites do not name it | Done: [run](proofs/release-0.9.10-vm/site-tools.txt), at the Panel helper; the two pages with stand-in answers |
| Run now: a saved cron job started once from its page | Done: [run](proofs/after-0.9.10-vm/site-tools-run-now.txt), and [its page](proofs/release-0.9.11-vm/trash-and-run-now.txt) |
| An email to the customer when a cron job of its website fails, off until an admin turns it on | Done: [run](proofs/release-0.9.10-vm/outgoing-email.txt) |
| A customer who forgot the password gets a link by email and chooses a new one with a code from its authenticator app. Off until an admin turns it on | Done: [run](proofs/forgotten-password-vm/outgoing-email.txt) |
| Temporary HTTPS for a moved website before its DNS changes | Done: [run](proofs/README.md#temporary-https-and-what-a-deleted-website-leaves-on-the-dev-vm) |
| Limits: processes, memory, CPU, disk speed, disk space | Done: [run](proofs/README.md#process-memory-cpu-and-disk-limits-on-the-dev-vm) |
| Backups off the server, restore, restore test | Done: [run](proofs/README.md#website-backups-and-restore-on-the-dev-vm) |
| Backups this server cannot delete: storage it can only add to, checked at set-up and every night by trying, and the clean-up for the storage server | Built, not yet run on the dev VM (`proof.sh locked-backups`) |
| A lost server's websites and settings on a new one | Done: [websites](proofs/README.md#a-lost-servers-website-on-a-new-one-on-the-dev-vm), [settings](proofs/README.md#the-panels-newer-screens-against-the-real-broker-on-the-dev-vm) |
| Taking the panel off a server with its websites kept (`sifruno-uninstall`) | Built, not yet run on the dev VM (`proof.sh uninstall`) |
| Updates from the panel, and going back | Done: [going back](proofs/README.md#going-back-after-an-update-on-the-dev-vm), [from 0.4.0 to 0.5.0, from 0.8.0 to 0.9.0 and from 0.9.0 to 0.9.1](proofs/README.md#a-release-in-use-is-updated-on-a-new-dev-vm), and with DNS, email and an app in a container on the server from 0.8.0 and 0.9.0 to 0.9.1, from 0.9.1 to 0.9.2, from 0.9.2 to 0.9.3, from 0.9.3 to 0.9.4, from 0.9.4 to 0.9.5, from 0.9.5 to 0.9.6 and [from 0.9.7 to 0.9.9](proofs/release-0.9.9-vm/update-release.txt), [from a repaired 0.9.8 to 0.9.9](proofs/release-0.9.9-vm/repaired-0.9.8.txt), [from 0.9.9 and from a repaired 0.9.8 to the published 0.9.10](proofs/release-0.9.10-vm/published-0.9.10.txt), and [from 0.9.10 to the published 0.9.11](proofs/release-0.9.11-vm/published-0.9.11.txt) |
| An update that does not start goes back by itself | Done: [run](proofs/release-0.9.12-vm/update-failed.txt) |
| A stopped Panel helper is started from the Updates page | Done: [run](proofs/after-0.9.10-vm/helper-button.txt) |
| An admin who lost the sign-in | Done: [run](proofs/README.md#an-admin-who-lost-the-sign-in-on-the-dev-vm) |
| Moving a website from another Linux server | Done: [run](proofs/README.md#phase-1-on-a-real-server-2026-11-25), against stand-ins |
| Moving a website from a cPanel server, over SSH, with its WHM login or from a backup file | Done against a stand-in: [runs](proofs/README.md#phase-1-on-a-real-server-2026-11-25). See above for real cPanel servers |
| Moving a website from a DirectAdmin user backup file | Done: [run](proofs/README.md#a-website-from-a-directadmin-backup-file-on-the-dev-vm), with a file made in the documented layout. No backup from a real DirectAdmin server has been read |
| Moving a website from a CyberPanel website backup file | Done against a stand-in: [run](proofs/README.md#a-website-from-a-cyberpanel-backup-file-on-the-dev-vm). No backup from a real CyberPanel server has been read |
| Moving a website from a Plesk backup file of one subscription | Done against a stand-in: [run](proofs/README.md#a-website-from-a-plesk-backup-file-on-the-dev-vm), in the layout of Plesk's public pages and schemas. No backup from a real Plesk server has been read |
| A website leaves as a cPanel backup file, and another Sifruno takes it in | Done: [run](proofs/README.md#phase-1-on-a-real-server-2026-11-25). cPanel itself has not opened such a file |
| DNS zones, zone file import, DNSSEC ([#159](https://github.com/CodeWithJuber/sifruno/issues/159)) | Done, all of it: [zones](proofs/README.md#dns-zones-with-powerdns-on-the-dev-vm), [import](proofs/README.md#importing-a-zone-file-on-the-dev-vm), [DNSSEC](proofs/README.md#dnssec-for-a-dns-zone-on-the-dev-vm), [a customer's own login](proofs/README.md#a-customers-own-login-for-dns-and-email-on-the-dev-vm). Not shown: a real registrar and a public domain |
| A second name server, so that a zone does not hang on one machine (`install.sh --dns-second`) | Done: [run](proofs/README.md#a-second-name-server-on-the-dev-vm). Not shown: two real servers |
| Email: mailboxes, forwarders, catch-all, records ([#158](https://github.com/CodeWithJuber/sifruno/issues/158)) | Done: [run](proofs/README.md#email-with-the-stalwart-mail-server-on-the-dev-vm), [a customer's own login](proofs/README.md#a-customers-own-login-for-dns-and-email-on-the-dev-vm). Not shown: mail to and from the internet |
| Several mailboxes at once, from a list or a CSV file | Done: [run](proofs/release-0.9.7-vm/panel-screens.txt) |
| A mailbox's automatic reply, where its spam goes, and senders who are never or always spam | Done: [run](proofs/release-0.9.7-vm/mail-auto.txt) |
| Old mailboxes, their passwords, mail and forwarders come along | Done against a stand-in: [SSH](proofs/README.md#a-moved-websites-old-mailboxes-on-the-dev-vm), [WHM login](proofs/README.md#mailboxes-that-come-with-the-old-servers-whm-login-on-the-dev-vm), [backup file](proofs/README.md#mailboxes-out-of-a-cpanel-backup-file-on-the-dev-vm) |
| FOSSBilling server manager | Done against stand-ins of FOSSBilling's classes: [run](proofs/README.md#the-fossbilling-server-manager-on-the-dev-vm) |
| WHMCS module: create, suspend, unsuspend, terminate | Done: [run](proofs/real-server-2026-11-25/whmcs-module.txt), driven without a WHMCS installation |
| WHMCS module: change package, client sign-in, usage | Done: [run](proofs/README.md#the-whmcs-module-with-plans-and-client-sign-in-on-the-dev-vm), driven without a WHMCS installation |
| A customer restores its own website, a file or a folder | Done: [run](proofs/README.md#a-customer-restores-a-website-and-changes-its-php-settings-on-the-dev-vm) |
| A customer changes PHP settings, as far as the admin allows | Done: [run](proofs/README.md#a-customer-restores-a-website-and-changes-its-php-settings-on-the-dev-vm) |
| One-click phpMyAdmin | Done: [run](proofs/README.md#phpmyadmin-for-customers-on-the-dev-vm) |
| Download a database as one SQL file, from the website's Databases page | Done: [run](proofs/database-download-vm/phpmyadmin.txt) |
| WordPress admin opens signed in, in one press | Done: [run](proofs/release-0.9.7-vm/wordpress-login.txt) |
| The panel in Roman Urdu and Hindi: sign-in, menus, the customer's Home, the Websites list ([translations](translations.md)) | Done: [run](proofs/release-0.9.7-vm/translations.txt) |
| The same screens in Arabic, and the whole panel laid out from right to left ([translations](translations.md#a-right-to-left-language)) | Built, not yet run on the dev VM (`proof.sh translations`) |
| A test copy of a WordPress website | Done: [run](proofs/release-0.9.7-vm/staging.txt). Putting the copy live, over its website: Built, not yet run on the dev VM (`proof.sh copy-live`) |
| WordPress "Check for updates" and "Update all" | Done for admins: [run](proofs/README.md#wordpress-updates-from-the-websites-page-on-the-dev-vm). For customers, on their own website: [run](proofs/release-0.9.10-vm/wordpress-updates.txt) |
| Webmail, at the mail server's own name | Done: [run](proofs/README.md#webmail-on-the-dev-vm). Not shown: mail to and from the internet |
| Mail health on a website's Email page: MX, SPF, DKIM, DMARC and the reverse name, with the way to fix each | Done: [run](proofs/release-0.9.7-vm/email-health.txt) |
| Scan a website for malware with ClamAV, move what it finds to a quarantine or keep it, and a weekly scan of every website | Built, not yet run on the dev VM (`proof.sh security-malware`) |

## Phase 2: run a hosting business

| Part | State |
| --- | --- |
| Named plans | Done: [run](proofs/README.md#plans-for-websites-on-the-dev-vm) |
| Several admins, and a record of sign-ins | Done: [run](proofs/README.md#several-admins-and-the-record-of-sign-ins-on-the-dev-vm) |
| Several people for one customer | Done: [run](proofs/README.md#several-people-for-one-customer-on-the-dev-vm) |
| A page for one customer with its websites, people, last sign-in and recent activity, and Activity for one customer, from the making of its login, and of its websites with New website, on | Done: [run](proofs/release-0.9.10-vm/customer-login.txt) |
| Resellers: a customer with customers of its own | Done: [run](proofs/README.md#resellers-on-the-dev-vm) |
| Alerts by email and setup links by email, through your SMTP account | Done: [run](proofs/README.md#alerts-and-setup-links-by-email-on-the-dev-vm) |
| Your own limits for alerts: from which percent a disk, a website's disk space or its traffic needs attention | Done, with a website's disk space: [run](proofs/forgotten-password-vm/outgoing-email.txt) |
| A reseller makes websites for its customers | Done: [run](proofs/README.md#a-reseller-makes-websites-on-the-dev-vm) |
| A panel for each website, with all its tools on one page, apart from the admin's server panel. The admin and the customer open the same one | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| Several websites at once in the Websites list: suspend, resume, another plan or PHP version; its order, and the list as a file | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| PHP versions without security fixes are marked where a version is chosen and on the website's Overview | Done: [run](proofs/php-end-of-support-vm/several-websites.txt) |
| A DNS page for the server: its name servers, and every website's zone in one list | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| A Certificates page for the server: every website's certificate, when it ends and why one is missing | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| An admin's own note of a website, which no customer or reseller is sent | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| A plan says which tools its websites' customers can use | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| A plan says how many mailboxes, databases and extra domains its customers can have on a website, and names its traffic for a month | Done: [run](proofs/release-0.9.7-vm/plans.txt) |
| Your own brand in place of Sifruno: a name, logo, support link and accent colour that customers and the sign-in page show, and a reseller's own for its customers | Built, not yet run on the dev VM (`proof.sh white-label`) |
| A notice from the admin that every customer reads in its panel, with an end | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| Customers ask their host for more from a website's Overview, and the admin answers on Requests, with an email to the customer if the admin likes | Done: [run](proofs/release-0.9.12-vm/customer-login.txt) |
| A reseller's customers ask the reseller the same way, and it answers on a Requests page of its own | Done: [run](proofs/reseller-requests-vm/customer-resellers.txt) |
| A status page that anyone can open without signing in: whether websites, email, databases, DNS and the panel work now, and what the admin writes about a problem or planned maintenance | Done: [run](proofs/status-page-vm/status-page.txt) |
| Disk use and traffic of each website by day and by month | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| An email to the customer whose website is almost full, off until the admin turns it on | Done: [run](proofs/README.md#a-panel-for-each-website-and-the-servers-own-on-the-dev-vm) |
| Mail queue: the messages that wait to leave the server and why, who sends most of them, try now and remove | Built, not yet run on the dev VM (`proof.sh mail-queue`) |
| An admin restarts a service of the server and reads its log in the panel | Done: [run](proofs/release-0.9.7-vm/services.txt) |
| Security, Firewall: turn firewalld on with SSH kept open, and block an address after repeated failed sign-ins to SSH or the panel (fail2ban), with Unblock and a never-block list | Done: [run](proofs/release-0.9.7-vm/security-ban.txt) |
| Security, "How safe is this server": a score, the checks that need work first with the screen that puts each right, and a check set aside with a reason | Built, not yet run on the dev VM (`proof.sh security-advice`) |

## Phase 3: tools for developers

| Part | State |
| --- | --- |
| Deploy from Git, by hand and automatically | Done: [run](proofs/git-deploy-vm/transcript.txt) |
| Previews of pull requests: a pull request from a branch of a website's own repository gets a website of its own behind a password, kept up to date and removed with its branch. A fork's never does | Done: [run](proofs/git-previews-vm/git-previews.txt) |
| CPU and memory use of each website | Done: [run](proofs/README.md#a-websites-cpu-and-memory-use-on-the-dev-vm) |
| Websites from the command line: list, create, follow the job, back up, restore, suspend, delete | Done: [run](proofs/README.md#websites-and-customers-from-the-command-line-on-the-dev-vm) |
| Customers from the command line: list, add, change their websites, a new setup link, turn off, delete | Done: [run](proofs/README.md#websites-and-customers-from-the-command-line-on-the-dev-vm) |
| AI help explains: a model you choose explains a website's error log, when you press a button and after you have read what is sent. Off until an admin turns it on | Done with stand-ins, not yet against a real service: [run](proofs/README.md#ai-help-on-a-websites-error-log-on-the-dev-vm) |
| AI help may suggest a change to a website's PHP settings or version; an admin makes it | Done with stand-ins: [run](proofs/README.md#ai-help-on-a-websites-error-log-on-the-dev-vm) |
| AI help raises one website's PHP limits by itself, up to a ceiling an admin sets, when its error log says PHP hit one. There, error lines are sent without anyone reading them first. AI does nothing else by itself. Off until an admin turns it on for a website | Done with a stand-in: [run](proofs/README.md#ai-help-raises-a-php-limit-by-itself-on-the-dev-vm) |
| See your other Sifruno servers in one panel. It shows them; it changes nothing there | Done: [run](proofs/README.md#your-other-sifruno-servers-in-one-panel-on-the-dev-vm) |
| What each of your servers runs, and with a second token: suspend, resume and make websites on another server. Deleting one stays with that server's own panel | Built, not yet run on the dev VM (`proof.sh servers`) |
| An app in a container on a website, for other languages than PHP: an admin names an image, and it answers at the website's domain. Opt-in with `--containers` | Done: [run](proofs/README.md#an-app-in-a-container-on-the-dev-vm) |
| Joomla or Nextcloud in "New website": two apps from a fixed list, each updated from its own admin pages | Done: [run](proofs/README.md#joomla-and-nextcloud-from-new-website-on-the-dev-vm) |
| AI assistants (MCP): one connects with an API token and asks about the server's websites. It only reads. Off until an admin turns it on | Done: [run](proofs/ai-assistants-vm/mcp.txt) |
| Signed messages to an admin's own programs when a website, customer, backup or restore changes (Settings, Tell other programs) | Done: [run](proofs/tell-other-programs-vm/webhooks.txt) |
| A terminal in the browser, on a website's page and as its own user, for admins | Done, off until an admin turns it on: [run](proofs/README.md#a-terminal-on-a-website-on-the-dev-vm) |

## Waiting for a decision

Nothing waits now. A part that adds a program to every server, widens what may be done as root, or makes a promise that is hard to take back needs the maintainer's yes before work starts, and stands here until then.

## Later

Nothing is listed now.

## Not planned

- **S3 as backup storage.** Backups go to a server of yours over SSH.
- **Replacing cPanel without changing a line** of what talks to it. The WHM-compatible API stays as it is and gets fixes only.

## How this page stays true

It changes in the pull request that changes the thing: the one that builds a part moves its line to "Built", and the one that saves a run in [docs/proofs](proofs/README.md) moves it to "Done" with the link. A line without a link is not "Done". A new idea starts as an [issue](https://github.com/CodeWithJuber/sifruno/issues), not as a line here.
