# Sifruno customer role (the cPanel-user equivalent): workflows, gaps, naming, proposed structure

## What became of it

The audit below is of 2026-12-08 and is kept as written; "today" in it means that day. This table is of 2027-01-02 and was checked in the code of release 0.9.8. The gaps' numbers are those of section 2.

| Gap | Now |
| --- | --- |
| 1 Home, 12 several websites | Built: a Home of its own, and a switcher between websites |
| 2 Who the host is | Built: name and contact, set by the admin under Settings › Your business |
| 3 Links that lead nowhere, 13 admin advice | Built: a page shows only what this login may do, and names the host for the rest |
| 4 Restore | Built: a whole website, its files, its databases, or one file or folder |
| 5 Pointing a domain | Built: the address to point at, a check of where the domain points, and the DNS records when the zone is on this server |
| 6 PHP settings | Built, as far as the admin allows. The PHP version stays the admin's |
| 7 File manager | Built: extract, compress, copy, move and find. No trash |
| 8 SFTP | A guide for each app is built. Keys only, by design |
| 9 Sessions and recovery | Sessions are built. There is no "forgot password": the host makes a new setup link |
| 10 First sign-in | Built: a welcome that names the panel's address, and the link by email |
| 11 Usage and limits | Built: use beside each limit with a warning from 80%, and CPU, memory, disk and traffic over time |
| 14 Email | Built: mailboxes, forwarders, a catch-all, automatic replies and spam settings on a server that hosts email, with a link to webmail |
| 15 WordPress tools | Partly: WordPress admin opens signed in for the customer too. Updates are for the admin only. A test copy is for the admin, and for a reseller that makes websites |
| 16 Another website by itself | Partly: a reseller makes websites when an admin lets it. Any other customer asks its host |
| 17 Cron output, log statistics | Open |

Several people for one customer, which the audit did not ask for, are on Account. What is still open for both roles is in [ux-workflows.md](../ux-workflows.md#still-open).

## Summary (15 lines)

1. I audited commit 195ae50, from a read-only extract. A customer is a "customer login" for 1 to 64 websites. Its menu is Home, Websites, Files, and Account at the foot.
2. These work today and are proven in saved runs: the setup link with an authenticator app, the website list and pages, domains, aliases, redirects and Always use HTTPS, databases with phpMyAdmin, the file manager, SSH keys for SFTP, cron, logs and usage, and download as a cPanel backup.
3. The top gap is that a customer's first screen is very likely the admin Home. It shows the "This server" strip, the admin "Get started" steps and "New website". This is inferred from Home.tsx:103-107 and was not run in a browser.
4. Customers are sent where they cannot go: "Resume the website in Settings", fix links into Settings, and "check the Sifruno services on this server". There are at least 9 such dead ends.
5. The host has no name or contact anywhere. There are three phrasings: "whoever runs this server" (26 times), "whoever gave you this login" (10 times) and "your hosting provider". The customer has no way to reach them.
6. A customer cannot restore anything and cannot ask for a restore. The only option is a full cPanel-format download. cPanel, HestiaCP and Plesk all let the user restore.
7. The DNS help says to point the domain at "This server's public IP address" but never shows the address, and a customer cannot read it anywhere.
8. There is no email at all (Stalwart is not wired in). Nobody can change PHP settings, because OpenLiteSpeed ignores .htaccess and .user.ini. Changing the PHP version is admin-only by decision.
9. The file manager has no extract, compress, copy, move, search or trash. SFTP takes keys only, and the only guide is one terminal command.
10. Account has no session list (that route is admin-only), no "forgot password" and no contact email. *Since built (ux-own-account): a customer sees and signs out its own sessions on Account, and an admin can keep a name and contact email on the login for its records; the customer still cannot set one, and there is still no "forgot password".* Setup lands on /websites with no welcome and no "sign in here next time".
11. Usage shows only disk and this month's traffic. Limits are hidden under Technical details, and nothing warns at 80%.
12. A customer with several websites gets no combined view, Files asks them to choose even when there is only one website, and there is no website switcher.
13. Naming problems: "scheduled jobs" where the glossary says "Cron job", "site"/"Open site"/"PHP site", "account service", "broker", "restic" and "Last jobs".
14. Proposal: a customer Home (websites, things that need attention, usage, connection details, Contact your host) and a menu of Home, Websites, Files, Databases, Backups, Email (later) and Account. There are 19 proposals; 13 are Phase 1 and S or M.
15. Needs human review: customer sessions, the setup page, the host-contact route, customer restore, PHP settings, WordPress sign-in and password features. Not run: any browser session as a customer.

---

## 0. How this was done, and what each label means

- **Commit.** The audit is of `195ae50` on `main`, read from a `git archive` extract. Nothing in any repository was changed. All `file:line` references are to `195ae50` and are relative to the repo root.
- **Sources read first.** AGENTS.md, GLOSSARY.md, DESIGN.md, docs/design-system.md, the README status line (README.md:9) and docs/ux-audit.md. The "Ranked top 15" in ux-audit.md is about the admin, and the one customer item there (the setup link opening on a browser certificate warning, ux-audit.md:78 and 117) is marked fixed. I do not report it again.
- **cPanel.** Learned only from docs.cpanel.net, plus one cpanel.net product page, which is marked as such. I used no binaries.
- **Peers.** HestiaCP, CloudPanel, CyberPanel, DirectAdmin and Plesk, from their public docs and feature pages.
- **Labels.** **[E]** is evidence: a file and line, a saved proof, or a URL. **[I]** is my inference from that evidence. **[P]** is a proposal. Rankings and effort sizes are [I].

---

## 1. What a customer can do today, job by job

The route table is the source of truth for what a customer may do [E]: `internal/api/customer_routes.go`, mirrored in `web/src/lib/customer-routes.json`.

The comment at customer_routes.go:20-29 lists the allowed jobs:
- list and open their websites;
- change domains, redirects and "Always use HTTPS";
- manage databases (phpMyAdmin included), files, SSH keys and "scheduled jobs";
- read logs and usage;
- see their backups;
- download a website as a cPanel backup file.

The same comment lists what a customer may not do: create, suspend, resume or delete a website; change its PHP version, folder, plan or limits; take or restore a backup. It adds: "(PHP version and the folder repair stay admin-only: Jev, 0.82.)"

Every refused route returns this text (customer_routes.go:282): "Your login cannot use this part of the panel. It manages your own websites; ask your host for anything else."

The menu by role [E]:
- `customerPage()` (pages.ts:105-107) allows home, websites, files, account and setup, plus `/websites/sites/*`.
- Files is a main menu item whose parent is Websites (pages.ts:50).
- An admin page reached by its address shows the AdminPageNotice: "This page is for the server's admin … Your login manages your own websites only." (AppShell.tsx:421-427).

### 1.1 First sign-in from the setup link, with 2FA

**[E] Route.** The setup page is `/setup` (CustomerLogin.tsx:122-211). Its API calls are on the `customerOpen` setup routes.

**[E] What the admin does.** Customers.tsx:225-226: "New customer login — The customer manages these websites, never the server." A login has only a username and 1-64 websites; there is no name or email. Customers.tsx:171-172 then shows "Send this link to {user} — It works once, until … Send it privately." It offers only the bare link, with no message to send alongside it. The link is valid for 24 hours (internal/operator/README.md).

**[E] Steps for the customer:**
1. Open the link. The heading is "Set up {username}".
2. "1. Add it to your authenticator app" (CustomerLogin.tsx:195). It shows a QR code, an "Open in authenticator app" button for phones (:79) and "Cannot scan? Type the key" (:58).
3. "2. Choose a password and enter the code". The password hint is "At least 12 characters." (:202). The button is "Finish setup" (:206).
4. The panel then goes to `/websites` (:172).

**[E] Errors on this page.** Bad or used links say "Ask whoever sent it…" (:40, :44, :156). Other failures say "tell whoever runs this server" (:224).

**Gaps:**
- [I] There is no welcome naming the host, no list of the customer's websites, and no "This is the address you sign in at next time; bookmark it".
- [I] The setup page sends the customer to /websites, not Home, so "first sign-in" and "Home" are two different first impressions.
- [E] The saved run docs/proofs/real-server-2026-11-25/customer-login.txt proves this flow end to end: setup, menu, isolation and refusals.

### 1.2 Signing in again, and a lost phone or password

**[E] Screen.** The sign-in form in web/src/shell/AuthGate.tsx (title "Sign in") offers "Keep me signed in on this device — Up to 7 days." (:366-367) and "Sign in with a passkey" (:377).

**[E] On failure** it says "You are not signed in — Check your username and password, enter the newest code from your authenticator app, then sign in again." (:381).

**[E] Missing.** There is no "Forgot password" link. Account says "Lost your phone or password? Ask whoever gave you this login for a new setup link." (CustomerLogin.tsx:521).

**[E] Sessions.** Up to 4 sessions per customer; a new sign-in ends the oldest (internal/operator/README.md). A session lasts at most 12 hours, up to 24 hours idle if kept, and up to 7 days (internal/operator/operator.go:40-42).

**Dead end [I].** The sign-in page says nothing about lost access. Only Account does, and a person who cannot sign in cannot reach Account. Even there, it names no one to ask.

**Comparison.** cPanel has the same rule for 2FA: "Without your smartphone, you cannot log in", so contact the host (https://docs.cpanel.net/cpanel/security/two-factor-authentication-for-cpanel/). cPanel does have a "Reset Password" link on the login page that sends a code to the contact email, if the host enables it (https://docs.cpanel.net/knowledge-base/security/how-to-reset-a-cpanel-account-password/).

### 1.3 The first screen: is there a customer Home?

**[E] Code.** In web/src/shell/Home.tsx:103-107:

```tsx
if (!shell.publicPreview && shell.viewer.session) return <AdminHome />;
```

Every signed-in viewer gets AdminHome, customers included. There is no customer branch.

**[E] What AdminHome contains:**
- A "New website" link, shown unconditionally (Home.tsx:39).
- The "This server" strip, the attention list and "Get started" (Home.tsx:65-78).
- Its data comes from use-home.ts:47-58. It reads `listWebsites`, which a customer may call. It also reads `listWebsiteJobs`, `getBackupStorage` and `listCustomers`, which are all `adminOnly` (customer_routes.go:134, :152 and the customers routes).
- AppShell.tsx:118 never fetches server readings for a limited viewer.
- When a reading is missing, the strip shows "Backups – Could not read" and "Disk in use – Reading" (home-model.ts:164-189).
- The primary action defaults to "New website" pointing to /websites/new (home-model.ts:228-230). For a customer, that leads to the AdminPageNotice.
- The "Get started" steps are written for the admin: "Give the panel its own address", "Create your first website", "Set up backups", "Give a customer their own login" (web/src/lib/get-started.ts). Its only customer wording is "Ask your hosting provider to give the panel a certificate browsers trust." (get-started.ts:120).

**[E] Proof history.**
- docs/proofs/ux-people/journeys/after/customer-view-1-customer-home.webp (2026-12-02) shows an older customer Home: "Your websites and this server at a glance", "Waiting for server data".
- The ux-people transcript (lines 216 and 264) lists the customer Home as still open.
- Home was rebuilt in e3c28a4 (2026-12-01) and 8424ecb.
- customer-login.qa.mjs never opens "/" as a customer (setup lands on /websites, line 200).

**[I] Conclusion.** A customer who clicks Home very likely sees the server-wide admin dashboard: refused reads shown as "Could not read", admin-only steps, and a "New website" button that leads to a refusal. **Not run in a browser**, so the exact strings shown are inferred. The first thing to verify is a customer visiting "/" on the dev VM.

**Comparison.**
- The cPanel home has Search, Notifications, General Information (primary domain with SSL status, shared IP address, home directory, last login IP) and Statistics (bandwidth, disk, file usage, database usage, counts of domains, email and FTP), with a warning at 80% (https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/).
- Plesk's customer panel opens on Websites & Domains, with the subscription's resources under Account (https://docs.plesk.com/en/customer-documentation/account-administration/customer-account-administration/).

### 1.4 Websites (the list)

**[E] Route.** `/websites`, from `GET /api/v1/websites/sites` (ownWebsites). The subtitle is "The WordPress and PHP websites on this server." (pages.ts:49).

**[E] Columns:** Website, Status, Certificate, PHP, Type, Disk (WebsitesPage.tsx:212-218). Traffic appears only as a tooltip (:236).

**[E] Row menu:** Manage website, Open site, WordPress admin, Files, Backups (:239-244). A customer has no create, move or static-site actions (:139-141).

**[E] Empty list:** "Ask whoever gave you this login to add your websites." (:179).

**[E] Locked account:** "The hosting account needs a check by whoever runs this server first." (:365).

**Gap [I].** "…on this server" describes the server, not the customer's own websites. The empty state and the locked state both point to a person with no name or contact.

### 1.5 One website: the page and its tabs

**[E] Tabs.** `websiteSections()` always uses "advanced" mode (website-view.ts:73-75). The tabs are listed at site-page.ts:32-43. A customer sees Overview, Domains and SSL, Files, Databases, Backups, Cron jobs and Logs. Settings is not in the tab bar, but its address still opens. (Since ux-batch-q: a customer's tab bar has Settings too, when its login may read the PHP settings. The tab shows them read-only, and says that only the host can change the PHP version, suspend or delete the website. A partly deleted website still has only Overview.)

**[E] Header:** "Open site", "WordPress admin" (WebsiteLayout.tsx:141-142) and the badges "Status / Certificate / Backup" (:147).

**[E] Overview text:**
- "PHP site" (:281).
- "Hosting account `username`" (:286).
- "SFTP: As user, with an SSH key, into public_html" (:287).
- Technical details: "Resource limits … shared by its PHP, SFTP sessions and cron jobs" (:292-293).
- Settings, reached by address: "Only whoever runs this server can change these settings." (:311).

**[E] Dead ends.** The health lines link to the Settings tab, which a customer cannot use:
- "Suspended: visitors get an error page instead of the site." links to settings (site-page.ts:141).
- "The hosting account needs a check before the site can change." links to settings (:142).
- The folder-changed line links to settings (:139).
- "…Change the site to an installed version." links to settings (:164).
- "Whoever runs this server can delete the rest." (WebsiteLayout.tsx:208).

**[E] Backup health line:** "Backup storage is not set up…" and "restic is missing or is not the expected version." (site-page.ts:190-191).

### 1.6 Files: file manager and SFTP keys

**[E] Routes.** `/files` (the picker) and the website's Files tab (`/api/v1/websites/sites/{id}/files…`, ownWebsite).

**[E] Picker.** FilesSitePicker shows "Choose a website" even when the customer has only one (SiteFiles.tsx:785-817). Its empty state is "Ask whoever gave you the login to add yours." (:806).

**[E] Actions.** Upload, new folder, new file, rename, delete, permissions, edit (files up to 1 MB) and download.

**[E] Limits.**
- 1 MiB for the editor and 64 MiB for an upload, with "Use SFTP for large files" (internal/api/website_files.go:125-126).
- A folder with more than 5000 names shows "Use SFTP" (SiteFiles.tsx:251).

**[E] Words:**
- Name hint: "Up to 255 bytes; no slash" (:420).
- Permissions: "The website's user", "Its group", "Everyone else (including the web server)" (:463), and the modes as 0644/0755 (:474).
- Error text: "text outside the files contract" (:728).

**[E] Suspended website:** "Resume the website in Settings to change them." (SiteFiles.tsx:189-190). A customer cannot resume, so this is a dead end.

**[E] SFTP:**
- Status lines include "Paused: the hosting account needs a check" (:534-537).
- Connection details: Server, Username, Website folder (:572-575).
- "Add your public key to sign in with SFTP." (:580).
- "How SFTP works" includes `ssh-keygen -t ed25519` and "22, unless it was changed" (:612-616). The API fixes the port at 22 (internal/api/sftp_keys.go:33-34).
- When the key store is damaged, the text mentions "The account service" (sftp_keys.go:66, :70).

**[E] Proof.** A customer adds its own SSH key and SFTP works (docs/proofs/sftp-keys/transcript.txt:133-138).

**Gaps [I].**
- There is no extract or compress. Uploading a site as a .zip and unpacking it is the most common way people publish one.
- There is no copy, move, search or trash.
- SFTP takes keys only. A non-technical customer must use a terminal command, and the panel gives no Windows or Mac steps.
- There are no password FTP accounts.

**Comparison.**
- cPanel File Manager has Copy, Move, Upload, Download, Delete to Trash with Restore, Rename, Extract, Compress, Edit (1 MB), Permissions, Search and Password Protect (https://docs.cpanel.net/cpanel/files/file-manager/).
- cPanel FTP Accounts have a password, a folder, a quota and client configuration files (https://docs.cpanel.net/cpanel/files/ftp-accounts/).
- cPanel SSH Access generates, imports and authorizes keys in the browser (https://docs.cpanel.net/cpanel/security/ssh-access/).
- CloudPanel's file manager zips and unzips, and it has SSH users and keys (https://cloudpanel.io/features). CloudPanel can also reset the site user's SSH password (https://www.cloudpanel.io/docs/v2/frontend-area/settings/).
- HestiaCP has extra FTP accounts with passwords (https://hestiacp.com/docs/user-guide/web-domains).
- DirectAdmin's user level has FTP Management and a File Manager (https://directadmin.com/features_list.php).

### 1.7 Databases and phpMyAdmin

**[E] Screen.** web/src/SiteDatabases.tsx: "New database" (:159, :305), "New database user — It gets full access to one database." (:183), "Change password" (:380), delete with a typed confirmation, and "Open phpMyAdmin" (:308, :317). It explains: "About phpMyAdmin … up to an hour" (:389-392).

**[I] Assessment.** The wording is clear. Missing: database sizes, remote access, and the connection details a WordPress install asks for (host `localhost`, database name, user) shown in one copyable block.

**[E] Leaked admin advice.** For an unknown error, the next step is "Try again. If it keeps failing, check the Sifruno service log." (databases-api.ts:201).

### 1.8 Domains, subdomains, aliases and redirects

**[E] Screen.** web/src/SiteDomains.tsx:
- The counter shows "N of 16" (:252), and the limit text is "The most a website can have…" (:256, :293). The limits are 15 aliases and 100 redirects (site-domains-api.ts:39-40).
- Redirect types are "Permanent (301)" and "Temporary (302)" (:178-179).
- The certificate shows "No certificate yet" (:262).
- "Always use HTTPS" is controlled by `AlwaysHttpsSection admin={!viewer.restricted}` (:245).

**[E] DNS help** (web/src/components/dns-help.tsx:11): "Points to — This server's public IP address", with no address. A customer cannot read `/api/v1/server`.

**[E] Suspended website:**
- "Resume the website in Settings to change them." (SiteDomains.tsx:239-243).
- "Resume the website in its Settings tab to change this." (site-domains-api.ts:185).
- Both are dead ends for a customer. Customer-specific versions do exist elsewhere: "Ask whoever runs this server…" (site-domains-api.ts:186, :191, :198).

**[E] Errors:** "Ask whoever runs this server to check the web server." (internal/api/websites_domains.go:274, :374; websites.go:191, :342-351).

**[E] Missing.** No subdomain or extra website with its own folder; an alias is the same website under another name. No DNS zone editor. (Built since: when this server hosts the domain's DNS zone, the Domains and SSL tab shows its records under DNS zone, and the customer adds, edits and removes the ones its host does not keep.)

**Gap [I].** The customer cannot finish the "point my domain here" job inside the panel, because the one value they need (the IP address) is never shown.

**Comparison.**
- cPanel Domains has "Create a New Domain" with its own document root and a Force HTTPS toggle (https://docs.cpanel.net/cpanel/domains/domains/).
- cPanel Zone Editor manages A, CNAME, MX and TXT records (https://docs.cpanel.net/cpanel/domains/zone-editor/).
- The cPanel home shows the "Shared IP Address" (https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/).
- HestiaCP has custom document roots and redirects per web domain (https://hestiacp.com/docs/user-guide/web-domains).
- DirectAdmin's user level has a DNS Menu and a Subdomains Menu (https://directadmin.com/features_list.php).

### 1.9 SSL

**[E] What exists.** Certificate state appears as a badge in the header (WebsiteLayout.tsx:147), as "No certificate yet" (SiteDomains.tsx:262), and as "Copied from the old server…" for migrated certificates (site-domains-api.ts:168). "Always use HTTPS" is customer-allowed (customer_routes.go:20-29).

**Gap [I].** There is no per-domain status list showing why a certificate failed (for example, "the domain does not point here yet"). The customer sees a state, not a reason and a next step. I did not run a failing certificate as a customer, so this is **not checked**. (Built since: ux-site-warnings tells a customer at the top of Domains and SSL when the certificate has not renewed, why where the panel can tell, and the next step: Check now or contacting the host (for a changed folder, with what to tell them; Files cannot change `public_html` itself). Since ux-followups, the customer's Home and the website's Overview say the same, and Home names a website not backed up for over 2 days or with no backup record. There is still no per-domain list of errors.)

**Comparison.**
- cPanel SSL/TLS Status shows each domain's certificate, AutoSSL errors and filters (https://docs.cpanel.net/cpanel/security/ssl-tls-status/).
- HestiaCP issues Let's Encrypt with an automatic HTTPS redirect (https://hestiacp.com/docs/user-guide/web-domains).
- CloudPanel issues Let's Encrypt in one click (https://cloudpanel.io/features).

### 1.10 Email and forwarders

**[E] What exists.** No customer route for email (customer-routes.json). No panel screen. internal/mailhost exists only behind the frozen WHM compatibility API (cmd/sifruno/main.go:197-201). AGENTS.md says mailhost is being replaced by Stalwart.

**[E] Export text.** The export explains what is left out: "Email accounts and mail, and the DNS zone: Sifruno does not host them, so manage them where they are now." (site-backups-api.ts:563). (Changed since: this server can host the zone, so the export now says that no backup holds it yet and where its records are.)

**[I] Effect.** There is no Email item in the menu, so a customer who comes from cPanel looks for email and finds nothing. Nothing says where their email lives.

**Not checked:** whether PHP `mail()`, or WordPress's own password-reset email, is delivered from a website.

**Comparison.**
- cPanel Email Accounts: create, quota, password, Check Email (webmail) and Connect Devices (https://docs.cpanel.net/cpanel/email/email-accounts/).
- HestiaCP mail domains: accounts, quota, aliases, forwarding, autoreply, DKIM, webmail and "Get DNS records" (https://hestiacp.com/docs/user-guide/mail-domains).
- DirectAdmin's user level has E-mail Administration (https://directadmin.com/features_list.php).

### 1.11 Backups and restores

**[E] Screen.** web/src/SiteBackups.tsx. The permission flags are at :107-114; a customer gets export only.

**[E] Words:**
- "Every night at 02:30 (tz); keeps 7 daily, 4 weekly" (:186).
- "No backups yet. The first runs tonight." (:191).
- The heading "Last jobs" (:169).
- "Download as a cPanel backup" (:159).
- "Ask whoever runs this server to set it up." (:146).
- "restic is missing…" (:165).

**[E] Refused for customers:**
- `POST …/backups`, `…/backups/restore`, `…/backups/drill` and `GET /api/v1/websites/backup-storage` are all adminOnly (customer_routes.go:131-134).
- Export is allowed (ownWebsite, :141-143). site-backups-api.ts:554-565 lists what the export holds and leaves out.

**Gap [I].** A customer who deleted a file or broke their WordPress has no path at all. They cannot restore it, there is no "ask for a restore" button, and the panel does not name the person to ask. The nightly backups are visible but cannot be used.

**Comparison.**
- cPanel Backup: full backup download, partial backups (home directory, databases, forwarders, filters), and restore by upload (https://docs.cpanel.net/cpanel/files/backup-for-cpanel/).
- cPanel File and Directory Restoration: the user restores single files and folders (https://docs.cpanel.net/cpanel/files/file-and-directory-restoration-for-cpanel/).
- HestiaCP: the user creates, downloads and restores all or selected parts of a backup (https://hestiacp.com/docs/user-guide/backups).
- Plesk: the customer restores from Backup Manager (https://docs.plesk.com/en-US/12.5/customer-guide/65200/).

### 1.12 Cron jobs

**[E] Screen.** web/src/SiteTools.tsx:
- "Add cron job" (:68, :147, :181), with presets.
- "It runs on the server's clock." (:148) and "Run as `user`, on the server's clock (zone)" (:66).
- Schedule hint: "Minute, hour, day, month, weekday. `30 2 * * 1-5` is 02:30 on weekdays." (:175).
- "Output is not kept. To keep it, add `>> ~/cron.log 2>&1` to the command." (:88).

**[E] Errors** say "scheduled jobs" (site-tools-api.ts:187-188; site_tools.go:88, :91, :92, :246), against GLOSSARY's "Cron job (avoid 'scheduled job')".

**[I] Assessment.** The flow is good. Missing compared with cPanel: an email with the output.

**Comparison.** cPanel Cron Jobs has "Cron Email" and "Common Settings" (https://docs.cpanel.net/cpanel/advanced/cron-jobs/).

### 1.13 PHP version and PHP settings

**[E] PHP version.**
- The customer sees it as a column (WebsitesPage.tsx:212-218) and on the Overview.
- Changing it is adminOnly: `…/php` (customer_routes.go:102) and `…/php-versions` (:150), recorded as "Jev, 0.82".
- When the PHP version is not installed, the fix line links to Settings (site-page.ts:164), a dead end for a customer.

**[E] PHP settings.**
- OpenLiteSpeed reads PHP settings only from the vhost `phpIniOverride`, "never from .htaccess, and Sifruno's LSPHP reads no .user.ini" (internal/olsweb/phpini.go:11-24).
- PHP settings come only from a migration; after a website is created, only .htaccess access rules are re-checked (internal/hostaccounts/folders.go:30-50).
- No panel route sets PHP settings, for an admin or a customer. (Since ux-php-settings: an admin sets six of them on a website's Settings tab, and a customer reads them there, from its tab bar since ux-batch-q, and changes those the admin allows, up to its limits; see the CHANGELOG.)

**[I] Effect.** A WordPress customer who hits "The uploaded file exceeds the upload_max_filesize directive" cannot fix it, and the usual fixes found online (.htaccess, .user.ini) do nothing on this server. Nothing in the panel says so.

**Comparison.**
- cPanel MultiPHP Manager: the user sets the PHP version per domain (https://docs.cpanel.net/cpanel/software/multiphp-manager-for-cpanel/).
- cPanel MultiPHP INI Editor: Basic and Editor modes, per domain (https://docs.cpanel.net/cpanel/software/multiphp-ini-editor-for-cpanel/).
- CloudPanel: PHP version plus memory_limit, max_execution_time, upload_max_filesize, post_max_size and extra directives (https://www.cloudpanel.io/docs/v2/frontend-area/settings/).
- HestiaCP: PHP version through the backend template, which an admin may disable (https://hestiacp.com/docs/user-guide/web-domains).
- DirectAdmin: PHP Selector at the user level (https://directadmin.com/features_list.php).

### 1.14 Logs, usage and limits

**[E] Logs.** "Access log" and "Error log", the last lines only (SiteTools.tsx:233).

**[E] Usage.** Disk used and limit, and this month's traffic (websites-api.ts:66-74). The traffic line reads "X in Month so far" (SiteTools.tsx:41-42). `limitsSummary` is at websites-api.ts:189-195. On the Overview, the limits appear only under "Technical details" (WebsiteLayout.tsx:292-293).

**[E] Missing.** No inodes, database sizes, history, plan name, or warning near a limit.

**[E] Leaked wording.** Messages say "account service" (websites-api.ts:311-319, :373).

**Comparison.**
- cPanel Statistics: bandwidth, disk, file usage, database usage, with a warning at 80% (https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/).
- cPanel Errors: the last 300 error-log entries, plus Awstats and Raw Access (https://docs.cpanel.net/cpanel/metrics/errors/).
- Plesk: disk space by service and monthly traffic (https://docs.plesk.com/en/customer-documentation/account-administration/viewing-statistics/how-to-view-statistics/).
- HestiaCP: awstats and access/error logs (https://hestiacp.com/docs/user-guide/web-domains).

### 1.15 WordPress tools

**[E] What exists.**
- The wizard is admin-only and sets the WordPress admin user, email and password (web/src/lib/wordpress-api.ts:18-20).
- `/api/v1/websites/wordpress` is adminOnly (customer_routes.go:146).
- The customer sees the WordPress version and a "WordPress admin" link (WebsiteLayout.tsx:142; WebsitesPage.tsx:239-244).

**[E] Missing.** No one-click sign-in, no updates, no staging, no password reset for the WordPress admin, and no install.

**Comparison.**
- cPanel WP Toolkit: single sign-on, mass and smart updates, cloning and staging, hardening, one-click backups (https://cpanel.net/wp-toolkit, a vendor product page, not docs.cpanel.net).
- CyberPanel WordPress Manager: WP Login, plugin and theme updates, staging, backups, debug and maintenance toggles (https://cyberpanel.net/KnowledgeBase/home/wordpress-manager-cyberpanel/).
- HestiaCP "Quick install App" (https://hestiacp.com/docs/user-guide/web-domains).

### 1.16 Password, 2FA and sessions (Account)

**[E] Screen.** CustomerAccount (CustomerLogin.tsx:459-598):
- A "Customer" badge (:519) and the "Lost your phone or password?" note (:521).
- Passkeys; Password ("Asked with a 6-digit code"); and Authenticator app ("Move to a new phone"), at :525-559. Changing the password signs other sessions out (:341).
- A "Your websites" list (:560-573) with the empty text "No websites yet. Ask whoever gave you this login to add yours." (:565).

**[E] Missing.**
- `GET /api/v1/session/sessions` and `/session/revoke-others` are adminOnly (customer_routes.go:78, :80). A customer cannot see where they are signed in or sign out other devices, short of changing the password.
- *Since built (ux-own-account):* those two routes and `POST /api/v1/session/sessions/{id}/revoke` are customerOpen, and the operator gives a customer only its own login's sessions (internal/operator/sessions.go); Account shows "Where you are signed in" with a sign-out for each other browser and for all of them (web/src/account/own-sessions.tsx).
- No contact email, no language setting, and no host contact.

**Comparison.**
- HestiaCP account: password, 2FA, SSH keys, login history, security logs, API keys and login restrictions (https://hestiacp.com/docs/user-guide/account).
- cPanel Contact Information: a contact email used for password reset, and notices for disk quota, bandwidth, password change, logins, email quota, SSL expiry and AutoSSL (https://docs.cpanel.net/cpanel/preferences/contact-information/).
- Plesk account: password and contact changes, and extra users with roles (https://docs.plesk.com/en/customer-documentation/account-administration/customer-account-administration/).

### 1.17 Support, or contacting the host

**[E] What exists.** No setting for the host's name, email, support URL or phone. I grepped web/src for "contact", "support", "company" and "brand": no such field. Customers are pointed at a person by three phrasings (see section 3).

**[I] Effect.** Every "ask whoever…" message is a dead end. The customer has to find the host's contact outside the panel, without knowing what to tell them.

**Comparison.**
- DirectAdmin lists an integrated ticket system under General (https://directadmin.com/features_list.php).
- The cPanel home has a User menu and Notifications (https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/).
- Most hosts link their own support from the panel. That is [I]; I did not check the support-link settings of each peer.

### 1.18 More than one website

**[E] What exists.**
- The list is shown on Websites and repeated on Account (CustomerLogin.tsx:560-573).
- Files asks "Choose a website" every time (SiteFiles.tsx:785-817).
- There is no switcher in a website's header, and no combined view of usage, backups or certificates.
- The website page is per-website, so the tabs work the same for each.

**[I] Effect.** A customer with 5 websites has to open each one to learn which needs attention, because Home does not show it (see 1.3). A customer with 1 website has to make an extra click in Files.

### 1.19 Admin advice that reaches customers

**[E] Messages:**
- "If it keeps failing, check the Sifruno services on this server." (files-api.ts:280; site-backups-api.ts:341; site-domains-api.ts:305; site-tools-api.ts:220).
- "check the Sifruno service log" (files-api.ts:281; databases-api.ts:201; site-backups-api.ts:342; site-domains-api.ts:306).
- "hostbroker runs without --web-user" (internal/api/site_tools.go:89).
- "…or ask whoever runs this server to check the broker." (internal/hostaccounts/store_backup.go:567).
- "The account service…" (site_tools.go:88; sftp_keys.go:66, :70; websites-api.ts:311-319).
- "check the panel's disk" (internal/operator/setup.go:161).

**[I] Effect.** DESIGN.md and design-system.md require "what happened, why, and what to do next" (ProblemAlert, design-system.md:166). For a customer, "next" is an action only the admin can take.

---

## 2. Gaps ranked by impact for Phase 1

Ranking [I]: how many customers hit the gap × how badly it blocks them × how cheaply it closes. Phase is [I], based on README.md:9 ("Phase 1, not yet for paying customers") and AGENTS.md (new ideas go to an issue; mail, DNS, TLS and backup are moving to Stalwart, PowerDNS, lego and restic).

| # | Gap | cPanel (docs) | Peers (docs) | Sifruno today [E] | Pain for the customer [I] |
|---|---|---|---|---|---|
| 1 | **No customer Home.** The admin Home is shown. | Home has General Information and Statistics, with a warning at 80% ([interface](https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/)) | Plesk opens on Websites & Domains, with resources under Account ([Plesk](https://docs.plesk.com/en/customer-documentation/account-administration/customer-account-administration/)). The DirectAdmin user level opens on user menus ([DA](https://directadmin.com/features_list.php)). | Home.tsx:103-107 returns AdminHome; it reads adminOnly routes (use-home.ts:47-58) and offers "New website" (home-model.ts:228-230) | The first screen talks about "This server", shows "Could not read", and offers an action that is refused. It undermines trust on day one. |
| 2 | **No named host and no way to contact them.** Every "ask whoever…" is a dead end. | Contact Information and Notifications ([contact](https://docs.cpanel.net/cpanel/preferences/contact-information/)) | DirectAdmin has an integrated ticket system ([DA](https://directadmin.com/features_list.php)). Plesk has a contact and account page ([Plesk](https://docs.plesk.com/en/customer-documentation/account-administration/customer-account-administration/)). | 26 non-test "whoever runs this server", 10 "whoever gave you/sent it", 1 "hosting provider"; no contact setting (grep) | The customer is told to ask someone the panel never names. |
| 3 | **Fix links lead to screens the customer cannot use** (Settings, Resume, the server's services). | n/a; cPanel shows the user only their own tools | n/a | site-page.ts:139, :141, :142, :164; SiteDomains.tsx:239-243; site-domains-api.ts:185; SiteFiles.tsx:189-190; WebsiteLayout.tsx:311; and the 503 texts in 1.19 | Clicking "fix" ends in a refusal or a page that says "Only whoever runs this server…". |
| 4 | **No restore, and no way to ask for one.** | Partial and full restore, and single-file restore ([backup](https://docs.cpanel.net/cpanel/files/backup-for-cpanel/), [file restore](https://docs.cpanel.net/cpanel/files/file-and-directory-restoration-for-cpanel/)) | HestiaCP restores all or part ([Hestia](https://hestiacp.com/docs/user-guide/backups)). Plesk Backup Manager ([Plesk](https://docs.plesk.com/en-US/12.5/customer-guide/65200/)). | Restore is adminOnly (customer_routes.go:132); a customer can only export (:141-143) | The most stressful moment (broken site, lost file) has no path in the panel. |
| 5 | **Pointing a domain cannot be finished in the panel.** No IP shown and no DNS zone. (Built since: the tab shows the IP, checks where the domain points, and has a DNS zone part when this server hosts the zone.) | The home shows the Shared IP Address ([interface](https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/)); Zone Editor ([zone](https://docs.cpanel.net/cpanel/domains/zone-editor/)) | DirectAdmin DNS Menu ([DA](https://directadmin.com/features_list.php)). HestiaCP mail "Get DNS records" ([Hestia](https://hestiacp.com/docs/user-guide/mail-domains)). | dns-help.tsx:11 "This server's public IP address", with no value | The customer has to ask the host for the IP before any domain or certificate works. |
| 6 | **No PHP settings for anyone; PHP version is admin-only.** | MultiPHP Manager and INI Editor ([manager](https://docs.cpanel.net/cpanel/software/multiphp-manager-for-cpanel/), [ini](https://docs.cpanel.net/cpanel/software/multiphp-ini-editor-for-cpanel/)) | CloudPanel PHP settings ([CloudPanel](https://www.cloudpanel.io/docs/v2/frontend-area/settings/)). DirectAdmin PHP Selector ([DA](https://directadmin.com/features_list.php)). HestiaCP backend template ([Hestia](https://hestiacp.com/docs/user-guide/web-domains)). | olsweb/phpini.go:11-24; folders.go:30-50; customer_routes.go:102, :150 | WordPress upload and memory limits cannot be raised, and the usual online fixes silently do nothing. |
| 7 | **File manager cannot unpack an upload.** No compress, copy, move, search or trash. | Extract, Compress, Copy, Move, Trash, Search ([file manager](https://docs.cpanel.net/cpanel/files/file-manager/)) | CloudPanel zip and unzip ([CloudPanel](https://cloudpanel.io/features)). DirectAdmin File Manager ([DA](https://directadmin.com/features_list.php)). | SiteFiles.tsx actions; uploads up to 64 MiB (website_files.go:125-126) | A site has to be uploaded file by file, or the customer has to learn SFTP. |
| 8 | **SFTP is keys only, and the guide is one terminal command.** | FTP accounts with passwords; SSH Access generates keys in the browser ([FTP](https://docs.cpanel.net/cpanel/files/ftp-accounts/), [SSH](https://docs.cpanel.net/cpanel/security/ssh-access/)) | HestiaCP extra FTP accounts ([Hestia](https://hestiacp.com/docs/user-guide/web-domains)). CloudPanel SSH user password and keys ([CloudPanel](https://www.cloudpanel.io/docs/v2/frontend-area/settings/)). | SiteFiles.tsx:612-616 (`ssh-keygen -t ed25519`, "22, unless it was changed"); sftp_keys.go:33-34 | Non-technical customers cannot connect FileZilla. (A key-only policy is safer; that is the maintainer's call.) |
| 9 | **Account cannot show sessions; there is no recovery and no contact email.** | Reset Password by contact email ([reset](https://docs.cpanel.net/knowledge-base/security/how-to-reset-a-cpanel-account-password/)); Contact Information ([contact](https://docs.cpanel.net/cpanel/preferences/contact-information/)) | HestiaCP login history and security logs ([Hestia](https://hestiacp.com/docs/user-guide/account)). Plesk password and contact ([Plesk](https://docs.plesk.com/en/customer-documentation/account-administration/customer-account-administration/)). | customer_routes.go:78, :80 adminOnly; AuthGate.tsx has no forgot link; CustomerLogin.tsx:521 | The customer cannot check for a stolen session, and a lost password means waiting on an unnamed person. |
| 10 | **The setup link gives a cold start.** No welcome, no "sign in here next time", and the admin gets only a bare link. | n/a (cPanel accounts come from the host's welcome email) | n/a | CustomerLogin.tsx:122-211, :172; Customers.tsx:171-172 | The customer later cannot find the panel's address, or does not trust the link. |
| 11 | **Usage and limits are thin and hidden.** | Statistics with a warning at 80% ([interface](https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/)) | Plesk statistics by service ([Plesk](https://docs.plesk.com/en/customer-documentation/account-administration/viewing-statistics/how-to-view-statistics/)) | websites-api.ts:66-74; WebsiteLayout.tsx:292-293 | The website stops working at the limit with no warning beforehand. |
| 12 | **Several websites: no overview and no switcher; Files needs an extra click.** | One home for all domains ([interface](https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/)) | Plesk Websites & Domains lists all of a subscription's sites ([Plesk](https://docs.plesk.com/en-US/obsidian/customer-guide/)) | SiteFiles.tsx:785-817; no switcher | The customer opens each website to find the one with a problem. |
| 13 | **Admin advice in customer errors.** | n/a | n/a | Section 1.19 | "Check the Sifruno service log" means nothing to a customer and offers no next step. |
| 14 | **No email.** Later, with Stalwart; Phase 1 needs only honest wording. | Email Accounts ([email](https://docs.cpanel.net/cpanel/email/email-accounts/)) | HestiaCP mail domains ([Hestia](https://hestiacp.com/docs/user-guide/mail-domains)). DirectAdmin E-mail Administration ([DA](https://directadmin.com/features_list.php)). | No route or screen; site-backups-api.ts:563 | Customers moving from cPanel look for Email first. |
| 15 | **No WordPress tools.** Later. | WP Toolkit (vendor page [cpanel.net/wp-toolkit](https://cpanel.net/wp-toolkit)) | CyberPanel WP Manager ([CyberPanel](https://cyberpanel.net/KnowledgeBase/home/wordpress-manager-cyberpanel/)). HestiaCP Quick install ([Hestia](https://hestiacp.com/docs/user-guide/web-domains)). | customer_routes.go:146; WebsiteLayout.tsx:142 | A lost WordPress admin password, or an update, needs the host. |
| 16 | **Customers cannot add a subdomain or website with its own folder.** Later, and a roadmap decision. | Create a New Domain ([domains](https://docs.cpanel.net/cpanel/domains/domains/)) | DirectAdmin Subdomains ([DA](https://directadmin.com/features_list.php)). HestiaCP add web domain ([Hestia](https://hestiacp.com/docs/user-guide/web-domains)). | Creating a website is admin-only (customer_routes.go:20-29) | "shop.example.com as a separate site" means a request to the host. |
| 17 | **Cron output is never emailed; logs show only the last lines and no statistics.** Later. | Cron Email ([cron](https://docs.cpanel.net/cpanel/advanced/cron-jobs/)); Awstats and Errors ([errors](https://docs.cpanel.net/cpanel/metrics/errors/)) | HestiaCP awstats ([Hestia](https://hestiacp.com/docs/user-guide/web-domains)) | SiteTools.tsx:88, :233 | Failed cron jobs go unnoticed. |

Notes on peer evidence:
- [E] CyberPanel documents the Admin, User and Reseller roles with ACLs (https://cyberpanel.net/KnowledgeBase/home/user-management-2/). CloudPanel documents Admin, Site Manager and User roles limited to sites (https://cloudpanel.io/features).
- **Not checked:** what CyberPanel's default "user" ACL allows. The page does not say.

---

## 3. Naming

GLOSSARY.md is the reference. Its preferred terms include Website (avoid "site"), Cron job (avoid "scheduled job"), SSH key (avoid "SFTP key"), Hosting account and Customer login. It has no term for the person or business who runs the server *as seen by a customer*. [P] Add "**your host**": the business that runs this server for you. Use it everywhere a customer is told to ask someone.

| Quoted string(s) [E] | Where [E] | Problem [I] | Proposed [P] |
|---|---|---|---|
| "ask whoever runs this server…" | 26 non-test places, e.g. customer_routes.go:282; WebsiteLayout.tsx:208, :311; site-domains-api.ts:186, :191, :198; SiteBackups.tsx:146; website_files.go:132, :152; websites.go:191; websites_domains.go:274, :374; store_backup.go:567; site_tools.go:91 | The customer may never have met "whoever runs this server" | "Contact your host" plus the host's name and contact (P2). Without a contact set: "Contact the business that hosts your website." |
| "Ask whoever gave you this login…", "Ask whoever sent it…", "Ask whoever gave you the login…" | CustomerLogin.tsx:40, :44, :156, :521, :565; WebsitesPage.tsx:179; SiteFiles.tsx:806; operator/principal.go:88 | A second phrasing for the same person | "Contact your host" |
| "Ask your hosting provider…" | get-started.ts:120 | A third phrasing | "Ask your host…" |
| "scheduled jobs" | site-tools-api.ts:187-188; site_tools.go:88, :91, :92, :246; customer_routes.go:22 (comment) | GLOSSARY: Cron job, avoid "scheduled job" | "cron jobs" ("The cron jobs could not be loaded.") |
| "Open site" | WebsiteLayout.tsx:141; WebsitesPage.tsx:239-244 | GLOSSARY: Website, avoid "site" | "Visit website" |
| "PHP site" | WebsiteLayout.tsx:281 | Same | "PHP website" |
| "Suspended: visitors get an error page instead of the site." / "The site's folder was changed…" / "Change the site to an installed version." | site-page.ts:139, :141, :164 | Same, and the line ends in an admin fix | "…instead of the website." For a customer: "Contact your host to resume it." |
| "The hosting account needs a check by whoever runs this server first." / "…before the site can change." | WebsitesPage.tsx:365; site-page.ts:142 | "Hosting account" is the Linux account behind the website; to a customer it reads as their billing account | "This website is locked until your host checks it. Contact your host." Keep the account name under Technical details. |
| "Hosting account `username`" | WebsiteLayout.tsx:286 | The customer needs this as the SFTP username, not as a concept | "SFTP username: `username`" (Technical details keeps "Hosting account") |
| "The account service is not available right now." / "account service" | files-api.ts:280; site-backups-api.ts:341; site-domains-api.ts:305; site-tools-api.ts:220; sftp_keys.go:66, :70; site_tools.go:88; websites-api.ts:311-319, :373 | An internal component name | Customer: "The server did not answer." Next: "Try again in a minute. If it keeps failing, contact your host." Admin text can keep the component name under Technical details. |
| "check the Sifruno services on this server" / "check the Sifruno service log" | files-api.ts:280-281; databases-api.ts:201; site-backups-api.ts:341-342; site-domains-api.ts:305-306; site-tools-api.ts:220 | Admin action shown to a customer | Role-aware next step: customer gets "contact your host"; admin keeps it (P4) |
| "…ask whoever runs this server to check the broker." | store_backup.go:567 | "broker" is internal | "…contact your host." |
| "hostbroker runs without --web-user" | site_tools.go:89 | A command flag shown to a person | Move under Technical details, admin only |
| "restic is missing or is not the expected version." | site-page.ts:190-191; SiteBackups.tsx:165 | A tool name and a fix the customer cannot do | Customer: "Backups are not running on this server right now. Contact your host." |
| "Last jobs" | SiteBackups.tsx:169 | "Jobs" is internal | "Recent backups" |
| "The WordPress and PHP websites on this server." | pages.ts:49 | Server-centred | Customer: "Your websites" |
| "Up to 255 bytes; no slash" | SiteFiles.tsx:420 | "bytes" is technical | "Use a shorter name with no slash (/)." Show it only on error. |
| "The website's user" / "Its group" / "Everyone else (including the web server)" and 0644/0755 | SiteFiles.tsx:463, :474 | Hard to read for non-technical users | "You", "Your group", "Everyone else". Keep the octal under Technical details. |
| "text outside the files contract" | SiteFiles.tsx:728 | Internal | "The server sent an answer the panel did not understand." |
| "22, unless it was changed" | SiteFiles.tsx:612-616; the port is fixed at 22 in sftp_keys.go:33-34 | Vague; the panel knows the port | "Port: 22" |
| "N of 16" | SiteDomains.tsx:252 | No unit | "N of 16 domains" |
| "Download as a cPanel backup" | SiteBackups.tsx:159 | Fine for movers, unclear to others | "Download a full copy (cPanel backup format)" |
| "Customer" badge | CustomerLogin.tsx:519 | The person does not think of themselves as "Customer" | "Signed in as `username`"; drop the role badge for customers |
| "Permanent (301)" / "Temporary (302)" | SiteDomains.tsx:178-179 | Fine; the codes help experts | Keep, and add a hint: "Permanent: search engines move to the new address." |

---

## 4. Proposed customer structure and workflows [P]

### 4.1 Principles

- **The customer sees their own websites, never the server.** No server strip, no admin steps, no admin-only actions offered.
- **Every dead end becomes "Contact your host"**, with the host's name, a contact link and a pre-filled message. The message names the username, the website and what happened, and attaches the Technical details.
- **One website gets the shortest path; several websites get an overview first.** Pages that are per job (Files, Databases, Backups) open the only website directly. With several, they open the last one used and have a switcher.
- **Menus name the job** (AGENTS.md "UI"), in the words a cPanel user looks for: Websites, Files, Databases, Backups, Email.

### 4.2 Menu (customer)

| Item | Opens | Phase |
|---|---|---|
| Home | Customer Home (4.3) | 1 |
| Websites | The list (cards or a table), each opening the website page | 1 (exists) |
| Files | The file manager of the only website, or of the last one used, with a switcher in its header | 1 (exists; picker change) |
| Databases | The Databases tab of the only or last website, with the switcher | 1 (new menu entry onto an existing tab) |
| Backups | The Backups tab of the only or last website, with the switcher; "Ask for a restore" | 1 (new entry plus P12) |
| Email | Phase 1: an honest page that says email is not handled by this panel yet and where the customer's email lives now. Later: Stalwart mailboxes | 1 (text) / later |
| Account (foot) | Sign-in methods, sessions, "Your host" contact card | 1 |
| Help (foot) | The host's contact and "What to tell your host" | 1 (with P2) |

The website page tabs for a customer: Overview, Domains and SSL, Files, Databases, Backups, Cron jobs, Logs and usage. Add a WordPress tab later. Settings stays hidden and does not open for a customer; its facts (PHP version, folder) move to Overview, read-only, with "To change this, contact your host". (Built otherwise in ux-batch-q: the customer's tab bar has Settings, with the PHP settings read-only and the rest said to be the host's.)

### 4.3 Customer Home

1. **Heading:** "Your websites". Subtitle: "Signed in as `username`".
2. **Needs your attention** (only when something does): a failing or missing certificate ("example.com does not point to this server yet. Point it to 203.0.113.7", with that value), a suspended website ("Contact your host"), disk above 80% of the limit, or last night's backup failed. Each line has one action the customer can take. (Built: the website's state, the website's folder, the certificate, disk space, and since ux-batch-q a last backup that failed, which the Websites list carries for each website (`last_backup`, the panel's own record), so Home makes one read. It says when it failed and why, "The nightly backup tries again tonight. If it keeps failing, contact your host.", and Open Backups; the backups kept are on the Backups tab, so Home does not say how old the newest is.)
3. **Website cards** (one per website):
   - domain, status, certificate and last backup;
   - disk used of the limit, and this month's traffic;
   - quick actions: Visit website, Files, Databases, WordPress admin (WordPress websites only).
   - (Built: the domain opens the website's page. With several websites, the rest of the card picks the website the tools open; until the customer picks one, that is the website the attention list leads with.)
4. **Connection details** (collapsed, per website): panel address (to bookmark), SFTP server, port, username and folder, and the server's IP address for DNS.
5. **Your host:** name, email or support link, and "When you contact them, mention your username `username`."

No "New website" button. "Get started" for a customer is only the certificate note that already exists (get-started.ts:120), reworded.

### 4.4 Workflows

**W1. First sign-in from the setup link**

Today [E]: open link → "Set up {username}" → authenticator → password and code → "Finish setup" → `/websites`.

Proposed:
1. The admin's Customers page shows "Copy message" next to "Copy link". The message reads: "Your website panel at {panel address}. Open this link within 24 hours to set your password and sign-in code: {link}. You will need an authenticator app on your phone. Questions: {host contact}."
2. The setup page heading is "Welcome to {host name}'s website panel", with "Set up {username}" below it. It lists the websites this login manages.
3. The two steps stay as they are.
4. A finish screen: "You're set up. Next time, sign in at {panel address}. Bookmark it." with buttons "Go to your websites" (Home) and "Add a passkey (faster sign-in)".

**W2. Cannot sign in (lost phone or password)**

Today [E]: the sign-in page has no hint; only Account (unreachable) says "Ask whoever gave you this login".

Proposed: under the sign-in form, "Lost your phone or password? Contact {host name} ({contact}) for a new setup link." Later, with a contact email and working mail: "Forgot password?" by email, following cPanel's Reset Password.

**W3. Point a domain here and get HTTPS**

Today [E]: Domains → add an alias → DNS help says "This server's public IP address" (no value) → the certificate waits.

Proposed:
1. Website → Domains and SSL → "Add domain".
2. The panel shows the record to create, with the actual IP and a Copy button: "A record: `example.com` → `203.0.113.7`. Also `www`."
3. A "Check now" button reports "Points here", "Points elsewhere (to x.x.x.x)" or "Not found yet".
4. Once the domain points here, the certificate is issued and "Always use HTTPS" is offered.
5. If issuing fails, show the reason and the next step, per domain.

**W4. Publish a website from a .zip**

Today [E]: upload files one by one (64 MiB cap), or set up SFTP with a terminal key.

Proposed (after an issue, P14):
1. Files → `public_html` → Upload `site.zip`.
2. The row menu offers "Extract here"; a progress bar runs, then "Extracted 812 files".
3. "Delete site.zip?"
4. For larger sites, a "Use SFTP" card with steps for Windows, macOS and Linux. (Generating a key in the browser is a later item.)

**W5. Add a database for an app**

Today [E]: New database → New database user → change password → phpMyAdmin. This works.

Proposed: after "Create database", show one "Connection details" block (host `localhost`, database, user, and the password just set) with Copy, and the line "WordPress asks for these in its install screen."

**W6. Get a file or the whole website back**

Today [E]: no path.

Proposed for Phase 1 (P12): Backups → list of nights (read-only, already shown) → "Ask for a restore" → choose what (a file or folder path, the database, or the whole website) and which night → the panel shows a pre-filled message for the host and a mailto or support link. The panel does not claim it was sent.

Later (P13, after an issue and review): the customer restores a file, folder or database of their own website from a chosen night, with a preview and "Restore here" or "Restore as a copy".

**W7. Raise the PHP upload limit (WordPress "file exceeds upload_max_filesize")**

Today [E]: impossible for anyone; .htaccess and .user.ini are ignored.

Proposed for Phase 1: the Overview shows "PHP 8.3 · upload up to 64 MB · memory 256 MB" read-only, plus "To change these, contact your host" with a pre-filled message. It also says that .htaccess and .user.ini settings have no effect on this server.

Later (P15): the admin sets per-website values (upload_max_filesize, post_max_size, memory_limit, max_execution_time), following CloudPanel's set. Customers may change them within a range the admin sets.

**W8. A customer with several websites**

1. Home shows the attention list for all websites at the top, then one card per website.
2. Menu → Files opens the last-used website's files. The header shows "example.com ▾"; changing it switches the website and is remembered.
3. Databases and Backups work the same way.
4. Account no longer repeats the websites list; it links to Home.
5. With one website, Files, Databases and Backups open it directly, with no picker.

**W9. Something fails**

Today [E]: a ProblemAlert whose next step may be "check the Sifruno services on this server".

Proposed: the same ProblemAlert. For a customer, the next step is "Try again in a minute. If it keeps failing, contact {host name}", with a "Copy details for your host" button that copies the title, the website, the time and the Technical details.

**W10. See what's using space**

Proposed: Logs and usage shows disk used and the limit with a bar (warning at 80%, as in cPanel's Statistics), the largest folders, database sizes, and this month's traffic. Later: history and inodes.

---

## 5. Proposals: files, review, effort, phase

"Review" means it touches the root broker, sign-in, permissions or credentials, so it needs human review per AGENTS.md "Code a person reads": its own commit, with "needs human review" in the message. AGENTS.md also says a new idea is proposed in an issue rather than built. Items marked **issue first** are new features. Items that only fix wording or dead ends in existing Phase 1 features can go straight to a slice.

| ID | Proposal | Files that would change [I] | Review? | Effort | Phase |
|---|---|---|---|---|---|
| P1 | Customer Home (4.3): branch in HomeScreen; read only ownWebsites data; no "New website" or server strip; add a customer visit to "/" in the customer QA | web/src/shell/Home.tsx, new web/src/shell/CustomerHome.tsx, use-home.ts, home-model.ts, get-started.ts; the customer-login QA script and its dev VM proof | No (UI only; calls routes customers already have). Check that no adminOnly call remains. | M | 1 |
| P2 | "Your host" contact: an admin setting (name, email or URL, optional phone), shown on customer Home, Account, sign-in, AdminPageNotice and the "contact your host" next steps | New setting store and API in internal/api (with a customerOpen read route), customer_routes.go, customer-routes.json, an admin settings or Customers screen, AuthGate.tsx, CustomerLogin.tsx, AppShell.tsx, GLOSSARY.md | **Yes**: a new customer route (permissions) and text on the sign-in page | M | 1, issue first |
| P3 | Remove dead ends: health and fix links are role-aware (no link to Settings for a customer); "Resume in Settings" becomes "Contact your host" for customers | web/src/lib/site-page.ts, SiteDomains.tsx, site-domains-api.ts, SiteFiles.tsx, WebsiteLayout.tsx, WebsitesPage.tsx | No | S | 1 |
| P4 | Role-aware error next steps (section 1.19): pass the viewer's role into the error helpers; the customer gets "contact your host"; internal names go under Technical details | web/src/lib/files-api.ts, databases-api.ts, site-backups-api.ts, site-domains-api.ts, site-tools-api.ts, websites-api.ts; internal/api/site_tools.go, sftp_keys.go, internal/hostaccounts/store_backup.go (text only) | No (text only; store_backup.go text is in hostaccounts, not the broker, but check whether it is broker-adjacent) | S | 1 |
| P5 | Show the server's public IP in DNS help, plus a "Check now" DNS lookup | web/src/components/dns-help.tsx, SiteDomains.tsx; a field on the website detail response in internal/api/websites.go (or the P2 route) | No strictly, but it adds a server value customers can read; say so in the commit | S (IP) / M (check) | 1 |
| P6 | Setup welcome and finish screen with "Sign in here next time"; admin "Copy message" | web/src/CustomerLogin.tsx (setup part); web/src/Customers.tsx (Copy message) | **Yes** for CustomerLogin.tsx setup (sign-in); Customers.tsx is a separate, non-review commit | S | 1 |
| P7 | Customer sessions: list own sessions and "Sign out other sessions" (built in ux-own-account) | customer_routes.go:78, :80 (adminOnly → customerOpen, self only), customer-routes.json, internal/operator session listing scoped to the caller, CustomerLogin.tsx Account | **Yes** (sign-in and permissions) | S | 1 |
| P8 | Usage and limits visible: on Home and Overview, with a warning at 80%; database sizes later | WebsiteLayout.tsx, home-model.ts, CustomerHome.tsx, websites-api.ts, SiteTools.tsx | No | S (show) / M (DB sizes) | 1 |
| P9 | Several websites: Files, Databases and Backups open the only or last website; a website switcher in the header; Account stops repeating the list | SiteFiles.tsx:785-817, pages.ts, AppShell.tsx, WebsiteLayout.tsx, CustomerLogin.tsx:560-573 | No | S | 1 |
| P10 | Naming fixes (section 3) and the "your host" glossary entry | GLOSSARY.md, the files listed in section 3, and their tests (e.g. get-started.test.mjs:187) | No | S | 1 |
| P11 | SFTP guide: the real port, steps for Windows, macOS and Linux, FileZilla settings | SiteFiles.tsx:572-616, sftp_keys.go (expose the port) | No (text only) | S | 1 |
| P11b | Generate a key pair in the browser, or password SFTP | SiteFiles.tsx, sftp_keys.go, hostaccounts SSH key path | **Yes** (credentials) | M | Later, issue first |
| P12 | "Ask for a restore": pick what and which night; the panel shows a pre-filled message for the host | SiteBackups.tsx, site-backups-api.ts (no new API; uses P2's contact) | No | S | 1 (after P2) |
| P13 | Customer self-restore of their own website's file, folder or database | customer_routes.go:132 and new narrower restore routes, internal/api backup handlers, the hostbroker restore operation scoped to one website, SiteBackups.tsx | **Yes** (permissions and the broker) | L | Later, issue first |
| P14 | Extract and compress (zip, tar.gz) in Files; then copy, move and search | SiteFiles.tsx, files-api.ts, internal/api/website_files.go, hostaccounts file operations (and a typed broker operation if extraction runs as root) | **Yes** if a broker operation is added; I did not trace which process performs file writes | M | 1 candidate, issue first |
| P15 | PHP settings per website (admin sets them; customer sees them read-only, and later may change them within a range); say on screen that .htaccess and .user.ini are ignored (admin editing and the customer's read-only view built in ux-php-settings; since then a customer changes those the admin allows on Settings, up to its limits: decision D-0001 in `.forge/decisions.md` asks for its own review) | internal/olsweb/phpini.go, hostaccounts vhost writer, a new broker operation, internal/api routes, customer_routes.go, a Settings/Overview UI | **Yes** (broker, permissions) | L | Read-only text: 1. Editing: issue first |
| P16 | Email: Phase 1 honest page (S); later Stalwart mailboxes, forwarders, webmail and DNS records | Phase 1: pages.ts and a small page. Later: new internal Stalwart integration, routes and UI | Phase 1: No. Later: **Yes** (credentials, broker) | S / L | 1 (text) / Later |
| P17 | WordPress tools: one-click WordPress sign-in, updates, reset the WordPress admin password | internal/api/wordpress*, wordpress-api.ts, WebsiteLayout.tsx, customer_routes.go:146 | **Yes** (credentials, permissions) | L | Later, issue first |
| P18 | Contact email and "Forgot password" by email; notices (disk, certificate expiry, sign-in) | internal/operator, AuthGate.tsx, CustomerLogin.tsx, a mail-sending path | **Yes** (sign-in, credentials) | M | Later (needs mail) |
| P19 | Customer-made subdomain or extra website; customer PHP version change | customer_routes.go (create and PHP routes), the wizard, the broker | **Yes** (permissions); the PHP version reverses the recorded decision "Jev, 0.82" | L | Later, issue first; the maintainer decides |

Count: 19 rows (P1-P19; P11b is part of P11). Phase 1 with S or M effort: P1, P2, P3, P4, P5, P6, P7, P8, P9, P10, P11, P12 and P16 (text), which is 13. P14 and P15's read-only text are Phase 1 candidates once an issue agrees them.

Suggested order [I]:
1. **Fixes, no review:** P3, P4, P10, then P1, P8, P9 and P11.
2. **Review needed, in separate commits:** P2, P6 and P7.
3. **Then:** P5 and P12.

Each slice needs a dev VM proof: a screenshot of the customer's Home and of each changed page, signed in as a customer (AGENTS.md "Slices").

---

## 6. Not checked, and limits of this audit

- **No browser session as a customer was run**, at 195ae50 or since. Everything said about what Home shows is inferred from code (Home.tsx:103-107, use-home.ts:47-58, home-model.ts:164-189, 228-230). The saved customer-Home screenshot (docs/proofs/ux-people/…/customer-view-1-customer-home.webp) predates the rebuild of Home in e3c28a4.
- I read the extracted 195ae50 tree; commits after 195ae50 were not looked at.
- Not checked:
  - whether PHP `mail()` or WordPress's password-reset email is delivered from a website;
  - how a failing certificate looks to a customer (no failing case was run);
  - which process performs file-manager writes, and whether an extract operation would need a broker operation;
  - right-to-left layouts and translation;
  - folder upload in the file manager;
  - what CyberPanel's default "user" ACL allows (its user-management page does not say);
  - each peer's support-link or branding settings;
  - whether OpenLiteSpeed applies .htaccess rewrite rules (not needed for these findings).
- **Not used:** any cPanel binary or non-public cPanel material. One cPanel source is a vendor product page (https://cpanel.net/wp-toolkit) rather than docs.cpanel.net, because the WP Toolkit docs URL tried returned 404.
- Several URLs returned 404 and were replaced with working pages, so some citations point to the current page rather than the first one found.
- Phase 1 versus later is my judgement from README.md:9 and AGENTS.md. docs/ has no roadmap file listing phases (grep for phase, roadmap, Stalwart and PowerDNS found only AGENTS.md:20).
