# Sifruno Admin UX audit (the WHM side): jobs, gaps, naming, menu, workflows

## What became of it

The audit below is of 2026-12-08 and is kept as written; "today" in it means that day. This table is of 2027-01-02 and was checked in the code of release 0.9.8. The gaps' numbers are those of section 2.

| Gap | Now |
| --- | --- |
| G1 New customer, G5 sending login details | Built: one flow on Customers, a name and email on the login, the setup link to copy or to send by email |
| G2 Limits | Built: Settings › Plan and limits on a website's page, and named plans under Customers › Plans |
| G3 Suspend a customer | Built, with a reason the customer reads |
| G4 Search and filter, G8 whose website | Built: Websites has both and a Customer column; the website's page names its customers and has "View as customer" |
| G6 Alerts | Built: webhook and email, under Settings › Alerts, with limits an admin sets |
| G7 Activity | Built: who changed what, and a Sign-ins tab |
| G9 Deleting | Built: says what remains and offers a last backup |
| G10 Panel address and certificate | Open. Settings › Panel address shows both and gives the installer command that changes them |
| G11 One admin only | Built: up to 16 under Security › Admins, and `panelctl admin reset` on the server |
| G12 WHMCS | Built: a client's login on the first click, plans, package change, disk and traffic. Its API token can be limited to websites |
| G13 Moving many | Built: tick several on the old server's list; one copy runs at a time |
| G14 Mail, DNS | Built, each for a server installed with it (`--email`, `--dns`). The mail that waits to leave is under Server › Mail queue. The firewall is under Security › Firewall, which opens what this server uses and blocks who guesses passwords; rules of your own are not in the panel. Updates of the operating system are not either |
| G15 Search knows the tools | Built |

What is still open for both roles is in [ux-workflows.md](../ux-workflows.md#still-open).

## Summary (15 lines)

1. Scope: the Admin role's jobs, words and workflows (not visual style), read from origin/main 195ae50. I ran nothing on the dev VM, so every finding comes from code and docs.
2. The biggest Phase 1 gap: no single "New customer" job. Today the Admin creates a website in Websites, then a login in Customers, then pastes a 24-hour link into their own email. WHM, Plesk and DirectAdmin each do this on one form.
3. A Customer is only a username plus websites. There is no name and no contact email, so the panel cannot hold who the customer is or email them.
4. Phase 1 update: admins choose the initial disk limit in New website (default 1 GiB) and can increase an active website's limit in Settings → Disk space (W4).
5. Settings → Limits changes processes, memory and CPU separately. Named plans remain Phase 2.
6. Suspend works per website only, with a fixed reason ("Suspended on the website's page"), so suspending a non-paying customer takes about 4 clicks per website plus a separate "Turn off" of their login.
7. The Websites list has no search, no filter and no Customer column. The website page does not say whose site it is and has no "View as customer" button.
8. Nothing is ever sent: no welcome email, no setup-link email, and no alerts for backup, certificate or disk trouble. Home shows problems only while someone is looking at it.
9. "Activity" shows file checkpoints ("Recorded changes"), not who suspended or deleted what. There is no audit log of admin actions, and the actor shows as "local-operator".
10. Only one Admin can exist. There is no way to add a second, and recovery means moving admins.json on the server by hand.
11. Setting the panel address and turning on certificates both mean "run the installer again as root". No Settings screen offers either.
12. WHMCS makes one WordPress site per service but no Customer login, no single sign-on and no package mapping. Its API token has full admin rights.
13. Naming: about 25 strings need changes, among them "Turn off" versus "Suspend", "New setup link", "Ask whoever runs this server" (said to the Admin), "account service", "operator" and "Linux accounts".
14. Proposed menu: Home, Websites, Customers (with a customer page), Backups, Server, Activity (promoted from More), Security (with Admins), Settings (panel address, email and alerts). Plans come later.
15. 19 proposals, each with its files, effort and phase. 9 need a person's review (sign-in, credentials, permissions, the root broker or cutover), 6 need it for one part only, and 4 are UI-only (P1 naming, P5 lists, P6 customer on the website page, P10 New customer flow), so they can ship first.

Line citations are from `main` at **195ae50**, read from a read-only extract; nothing in the repository was changed. The tags mean:

- **[E]** evidence: code at file:line, or a quoted public doc.
- **[I]** inference or proposal.
- "Not checked" lists what I could not verify.

---

## 1. Current-state map: every Admin job

The Admin's sidebar today:

- **[E]** Main menu `web/src/shell/pages.ts:46-74`: Home, Websites, Customers, Backups (`/server/backups`), Server, Security, Settings.
- **[E]** "More" `pages.ts:75-82`: Activity, Hosting accounts, Static sites (old), Static site backups (old).
- **[E]** Foot `pages.ts:85`: Account.
- **[E]** Routes: `web/src/router.tsx:88-113`.

### J1. First sign-in

| | |
|---|---|
| Route / API | `/` behind `AuthGate`; `/api/v1/session/*` |
| Steps [E] | Step 1 of 3: prove control of the server with the access key (`AuthGate.tsx:405`). Step 2 of 3: "Choose your admin login" (`:426`). Step 3 of 3: "Connect your authenticator app" (`:447`). Then "Create admin account" (`:466`). |
| Words [E] | "Set up the panel", "Choose your admin login", "Create admin account". |
| Dead-ends | [E] `docs/installation.md:118` is stale: it says "Open **Websites**. The panel asks for the operator access key". `:248` repeats "Open **Websites**". [E] The access key must be read from a root-only file (`installation.md:118`). That is acceptable, but the doc calls it the "operator access key", a word the glossary avoids. |

### J2. Panel address (the name and certificate for the panel)

| | |
|---|---|
| Route | Home → Get started, step "panel-address" (`web/src/lib/get-started.ts:222-231`) |
| Steps [E] | The step shows three instructions (`get-started.ts:68-72`): point a DNS name at the server; "On the server, as root, run the installer again with that name and your email address: ./install.sh --panel-host … --acme-email …"; open ports 80 and 8443. |
| Dead-end [E] | There is no field in Settings (`web/src/shell/views.tsx:126-145` has only "AI spending" and "Other settings" links). The Admin must SSH in as root. Installer flags: `scripts/install/install.sh:198-208`. |
| Peers [E] | CloudPanel: Settings → General → "CloudPanel Custom Domain" with a "Let's Encrypt Certificate" (cloudpanel.io/docs/v2/admin-area/settings/). WHM: Networking Setup → Change Hostname, "New Hostname" → "Change", then "Add An A Entry" (docs.cpanel.net/whm/networking-setup/change-hostname/). |

### J3. New customer + hosting account + first website (compared with WHM "Create a New Account")

| | |
|---|---|
| Route / API | `/websites/new` → `POST /api/v1/websites/wordpress` (wizard job `/websites/jobs/$jobId`), then `/customers` → `POST /api/v1/session/customers` (`web/src/lib/customers-api.ts:8-19`) |
| Steps today [E] | (1) Websites → New website. (2) Fill "Website type", "Domain", "Site title", "PHP version", "Database" (plus "Database password"), and "WordPress sign-in" (Username, Email address, Password) (`NewWebsite.tsx:110-112, 314-395`). (3) Wait on the job page; one build runs at a time (`internal/wizard/runner.go:235, 238`). (4) Customers → "New customer login" (`Customers.tsx:392`). (5) Enter "Username" and tick websites (`:225-245`). (6) "Create login". (7) A dialog shows a setup link: "It works once, until …. Send it privately." (`:172`). (8) The Admin copies it into their own email or chat. |
| Count [I] | 2 screens, about 10 fields, about 8 actions, plus an email the Admin writes by hand. Nothing records the customer's real name or email. |
| Initial limits (Phase 1 update) | The hosting-account username is derived from the domain. Both WordPress and PHP creation accept an optional `quota_mib` (1024 to 1048576 whole MiB, default 1024). `SetWeb` applies it with the PHP version. WHMCS products can set the same limit for new WordPress websites. |
| Dead-ends [E] | With no website yet, the login form says "Make a website first, then give a login to it." (`Customers.tsx:134`) and the submit button is disabled (`:241`). Limits: 500 customer logins (`internal/operator/customers.go:30`), 64 websites each (`:33`). |
| WHM [E] | One form: "Domain", "Username", "Password", "Email" (contact), "Choose a Package", optional manual resources, settings, DNS (docs.cpanel.net/whm/account-functions/create-a-new-account/). |

### J4. Plans/packages and per-account limits

| | |
|---|---|
| Model [E] | `Plan` is "reserved package metadata" (`internal/hostaccounts/types.go:109`). `PlanInput.Limits` (`:118-124`) are `AccountLimits{Processes, MemoryMiB, CPUPercent, IOMiBPerSecond, IOPS}`, defaulting to 100 / 1024 / 100 / 50 / 2000 (`internal/hostaccounts/limits.go`). The disk quota is a separate field, `WebInput.QuotaMiB` (`internal/hostaccounts/web.go:40-51`), from 64 MiB to 1 TiB (`:63-66`). |
| API (Phase 1 update) | `POST /api/v1/websites/sites/{account_id}/disk` takes `quota_mib` and `expected_revision`. Processes, memory, CPU and disk speed use `POST /api/v1/accounts/{id}/plan`. |
| UI (Phase 1 update) | Website Settings separates **Disk space** from **Limits** (`web/src/WebsiteLayout.tsx`, `web/src/websites/LimitsSection.tsx`). |
| Full disk (Phase 1 update) | Increase the disk limit if available, or remove unneeded files in Files. Changing the limit keeps the current PHP version. |
| Roadmap [E] | "Resellers and plans (Phase 2)." (`internal/operator/README.md:120`). The README status claims "per-account limits" for Phase 1 (`README.md:9`). |
| Search (ux-batch-q) | The Admin's search finds nothing for "plan" or "package", and says so: "Sifruno has no hosting plans or packages. Each website has its own limits, on its Settings tab, under Limits." "limits" (or a domain and "limits") opens that part of the website's Settings tab (`web/src/shell/palette.ts` asksForPlans, plansHelp; `web/src/shell/CommandPalette.tsx`). |

### J5. List customers and websites with usage and status

| | |
|---|---|
| Websites [E] | `/websites`. Columns: Website, Status, Certificate, PHP, Type, Disk (`WebsitesPage.tsx:212-217`). Row menu: Manage website, Open site, WordPress admin, Files, Backups (`:239-243`). There is no search, filter, sort control or Customer column (I found none in the file). |
| Customers [E] | `/customers`, heading "Customer logins" (`Customers.tsx:399`). Columns: Customer, Websites, State (`:335-337`), plus a "View as customer" button (`:365`). Row menu: Change websites, New setup link, Turn off / Turn on, Remove (`:311-316`). There is no usage, contact, last sign-in or search. |
| Hosting accounts (old) [E] | `/customers/accounts`, under More: "Linux accounts on this server and their home folders." (`pages.ts:77`). |
| WHM [E] | List Accounts: "Search By" Username/Domain, Domain, Username, Reseller/Owner, Package, IP; "Filter By" Suspended; columns include Contact Email and Package; per-row Change Password, Change Plan, Suspend, log in to cPanel, Change Quota (docs.cpanel.net/whm/account-information/list-accounts/). |

### J6. Suspend, unsuspend, terminate

| | |
|---|---|
| Suspend [E] | Website page → Settings tab → "Suspend website" → dialog "Suspend {domain}?" "Visitors see an error page and the hosting account cannot sign in. Nothing is deleted; Resume brings it back." → "Suspend website" / "Keep it live" (`WebsitesPage.tsx:362-388`). The API records a fixed reason: `websiteSuspended = "Suspended on the website's page"` (`internal/api/websites.go:179`). |
| Customer-level [E] | "Turn off {name}?": "The customer is signed out at once and cannot sign in until you turn the login on. Their websites keep running." (`Customers.tsx:251`). There is no "suspend everything for this customer". |
| Terminate [E] | "Delete website…" with the domain typed to confirm (`WebsitesPage.tsx:374-412`). "Remove {name}?": "…Their websites stay on the server." (`Customers.tsx:252`). |
| Dead-ends [I] | No reason field, no bulk action, no "Suspended" filter. Suspending a customer with N sites takes about 4N + 3 clicks. The words differ for related acts: Suspend/Resume (websites) and Turn off/Turn on (logins). |
| WHM [E] | Suspension has a reason box ("always specify a reason") and "Prevent resellers from unsuspending" (docs.cpanel.net/whm/account-functions/manage-account-suspension/). Terminate has "Keep DNS Zone" and bulk "Remove selected accounts"; backups are not removed for you (…/terminate-accounts/). |

### J7. Change a website's owner (customer) or plan

| | |
|---|---|
| Owner [E] | Only from the customer side: Customers → row menu → "Change websites" → tick boxes (`Customers.tsx:311`; "The change applies to the customer's next click." `:279`). The website page has no customer line: Overview shows "Hosting account" username (`WebsiteLayout.tsx:286`) and the word "customer" appears only in a code comment (`:56`). |
| Plan [E] | No UI (see J4). |
| WHM [E] | Modify an Account changes "Account Owner", "Contact Email", "Package", "Disk Space Quota (MB)" and more (docs.cpanel.net/whm/account-functions/modify-an-account/). Upgrade/Downgrade: pick a package, then "Upgrade/Downgrade" (…/upgrade-downgrade-an-account/). |

### J8. View as customer

| | |
|---|---|
| Today [E] | Customers row → "View as customer" (`Customers.tsx:365`). Banner: "Viewing as {customer}: only this customer's websites. Changes are recorded as yours ({admin})." with "Back to admin view" (`web/src/shell/AppShell.tsx:409-416`). Actor recorded as `admin:<name> as customer:<customer>` (`internal/operator/README.md:41`). |
| Gap [I] | It is reachable only from Customers, not from a website's page or the Websites list. This works well otherwise. |

### J9. Reset a customer's password or authenticator app

| | |
|---|---|
| Today [E] | Customers row → "New setup link" (`Customers.tsx:312`) → "The customer's password and authenticator app stop working and their sessions end. They choose new ones from the link." (`:278`). The link lasts 24 h (`internal/operator/customers.go:36`) and is copied by hand (`:172`). |
| Gap [I] | The label names the mechanism, not the job ("reset sign-in"). Delivery is manual, and the 24 h lifetime is short when the Admin must find a channel. |
| WHM [E] | Password Modification sets a new password without the old one (docs.cpanel.net/whm/account-functions/password-modification/). 2FA "Manage Users" → "Disable" a user's 2FA so they set it up again (…/security-center/two-factor-authentication-for-whm/). |

### J10. Send welcome or login details

| | |
|---|---|
| Today [E] | Since this was written the panel can email a setup link through an account saved on Settings (`email-setup-link`). Then: none, the panel sent no email. I found no SMTP or mail setting in the installer flags (`install.sh:198-208`) or in Settings (`views.tsx:126-145`). |
| Peers [E] | DirectAdmin "Send Email Notification" on Add New User, template via "CHANGE USER MESSAGE" (third-party KnownHost KB, see sources). Virtualmin sends the signup email to the "Contact email address" (Virtualmin Resellers Guide via search summary; `create-domain --email`, virtualmin.com). WHMCS's own welcome email is the documented path for WHMCS clients (`integrations/whmcs/README.md:41`). |

### J11. Billing (WHMCS)

| | |
|---|---|
| Today [E] | Each WHMCS service is one WordPress website. The module does Test Connection, Create, Suspend, Unsuspend and Terminate, plus an Admin service page (`integrations/whmcs/README.md:3-12`). "Package mapping, single sign-on, usage, password change and package change come later." (`:14`). The only product option is the PHP version (`modules/servers/sifruno/sifruno.php:607-617`). Token lifetime is 90/365 days (`README.md:27`). It runs one job at a time (`:56`). Tokens have no scopes (`:68`; `internal/operator/README.md:121` "every token has full admin API access"). |
| Gap [I] | A WHMCS client gets a WordPress login (`README.md:41`) but no Customer login, so they never see the panel. The WHMCS "client" cannot be mapped to a Sifruno Customer. |

### J12. Backups for all websites

| | |
|---|---|
| Today [E] | Backups (`/server/backups`): add the key on the storage server, set "Where the backups go" (`BackupStorage.tsx:212, 221`), then "Storage" and "Last restore test" sections (`:353, 379`). "How backups work": nightly copies of every website, SSH storage, a weekly restore of one website (`:398-404`). Retention is "7 daily and 4 weekly" (`web/src/lib/site-backups-api.ts:42`). Each website also has a Backups tab. |
| Gaps [E/I] | [E] There is no per-website list of last backup results on the server page (headings at `:212-379` only). [E] Home flags only "No website is backed up" (backups off) and "Restore test failed" (`web/src/shell/home-model.ts:211-212`). [I] A single website whose nightly backup fails is not raised anywhere server-wide. Retention is fixed. (Built since: ux-alerts raises a website's failed backup on Home and in Alerts, a suspended website's too since ux-backup-status; ux-backup-status lists each website's last backup on the Backups page, failed first with why and the next step, and names a backup older than 2 days, from the panel's own record, with its own 5-second wait for the list of websites; ux-followups names on Home a website not backed up for over 2 days, or with no backup record, while backup storage is set up. Retention is still fixed. The Backups page still names every website without a record as never backed up, a hosting account that needs a check included, because its list carries no state or creation time.) |
| WHM [E] | Backup Configuration has daily/weekly/monthly schedules, retention counts from 1 to 9999, "Select Users", "Back up Suspended Accounts", many destinations, and an email after failed destination retries (docs.cpanel.net/whm/backup/backup-configuration/). |

### J13. Moving websites in

| | |
|---|---|
| Today [E] | "Move a website here" (`/websites/move`) from a cPanel server, a cPanel backup file or another source (`pages.ts:54`). Each row has its own "Move this website" (`MoveWebsite.tsx:328, 338, 349`). "Email and DNS stay on the old server." (`:186`; "Leave the MX…" `:402`). Cutover buttons: "Mark ready for Cutover", "Check before Cutover", "Accept and allow Cutover" (`:423, 427, 441`). Mail, DNS zones, FTP and addon domains are not carried (`docs/migration-design.md:1009`). Builds run one at a time (`runner.go:235`). (Built since: the Email page of a website that came from a cPanel server brings its mailboxes with their old passwords, its forwarders and its default address, copies the old mail, leads through pointing the domain's mail here and finishes the move.) |
| Gap [I] | No "select all and queue" for a server with many accounts. The moved website gets no Customer. (Built since: ux-moves-list lists the moves in progress and the recent ones on Move a website here, each with its state and step, and marks a website being moved in on Websites. It reads the server's 20 newest website jobs, so an older move is not listed and a website still being moved in is marked only while its move is among them; a field on the Websites list would fix that.) |
| WHM [E] | Transfer Tool copies "one or more cPanel accounts, packages, and configurations", with "Live Transfer" on by default (docs.cpanel.net/whm/transfers/transfer-tool/). |

### J14. DNS, SSL, mail: what exists

- **[E] DNS:** no zone management. The Domains and SSL tab shows the record to add at the DNS provider (`web/src/lib/site-domains-api.ts:197`). `internal/dnshost` is being replaced by PowerDNS (AGENTS.md). `internal/whmapi` (frozen) has DNS and mail calls, but they are not Admin UX. (Built since, with PowerDNS and the installer's `--dns`: a website's Domains and SSL tab has a DNS zone part, where an admin hosts the domain's zone here, edits its records, sees the zone's own name servers and whether the domain uses them yet, repairs them when the panel's have changed, and turns DNS hosting off. A customer edits the records there that its host does not keep. A zone is in no backup yet.)
- **[E] SSL:** automatic Let's Encrypt per domain. If ACME is not set up, the Admin is told: "On the server, as root, run the installer again with your email address: ./install.sh --acme-email …" (`site-domains-api.ts:191`). If no certificate comes, they are told to check `journalctl` (`:197`). There is no "Try again now" button. (Built since: ux-site-warnings says at the top of Domains and SSL when a certificate has not renewed (14 days or fewer left), why where the panel can tell (certificates not set up, the website's folder changed) and otherwise the most common cause, with the next step and, for an admin, the log command for that domain. Since ux-followups, Home and the Overview give the same cause, also for a suspended website or one whose hosting account needs a check, and the retry wait says a week after a refused install. The server still does not say why a renewal failed, and there is still no "Try again now".)
- **[E] Mail:** none in the panel. There is no "Email" menu, although AGENTS.md uses "Email" as its example menu name. `internal/mailhost` is being replaced by Stalwart.

### J15. Server health, updates, security

- **[E] Server:** a read-only service list, titled "Web server", "Databases", "PHP", "Panel", "Panel helper" (the broker), "SSH", "Cron jobs", "Firewall", "Clock" (`web/src/shell/server-model.ts:34-44`), from `GET /api/v1/services` (adminOnly, `customer_routes.go:200`). There is no restart action (no "Restart" string found). (ux-batch-q: its menu entry under the Server heading is "Health", N26, and its pages are headed "Server health", so the menu, the browser tab and the page agree.) (Services slice, 2027-01: each service an admin may restart has "Restart…", or "Start…" when it is stopped, and "Log"; the question says what stops meanwhile. A Logs tab beside Storage and Network shows the end of one service's log or the warnings and errors of the whole server.)
- **[E]** Storage (`/server/storage`) and Network (`/server/network`) pages exist (`router.tsx:107-108`).
- **[E] Security:** "Sessions signed in to this panel." and API tokens (`pages.ts:72-73`). (ux-batch-q: API tokens is listed under Security in the menu, N27.)
- **[E] Missing:** no OS or panel update screen, no firewall rules view and no brute-force list (no `dnf`, update or firewall UI strings found in `web/src`).

### J16. Notifications

- **[E]** None. Home's attention list (`home-model.ts:190-216`) covers:
  - failed jobs;
  - broken websites;
  - expired and not-renewed certificates;
  - server disk ≥ 85%;
  - backups off;
  - restore test failed;
  - websites with no certificate.
- **[E]** The list is shown only on Home. It does not cover:
  - one website's quota near full, although the list data has `disk_used_bytes` and `disk_limit_bytes` (`websites-api.ts:63-74`);
  - API token expiry;
  - customer setup links pending or expired.
- **[E] WHM:** Contact Manager sends Account Creation/Removal/Suspensions, "Backup Failed To Finish", "Disk Usage Warnings", "User Disk Usage Warning", "SSL certificates expiring", "cPHulkd Brute Force" and "Service failures (ChkServd)" by Email, Slack, Pushbullet or "Post to URL" (docs.cpanel.net/whm/server-contacts/contact-manager/).

### J17. Audit and Activity

- **[E] Where:** Activity is under More (`pages.ts:75`) and loads `/api/v1/trail` (`views.tsx:119-124`).
- **[E] What it shows:** "Recorded changes" (`Tools.tsx:19`), with the raw actor string (`:28`) and the empty state "Changes made with a checkpoint on the server show here." (`:35`). It explains: "A checkpoint keeps an encrypted copy of each file before it changes… It is not a backup." (`:42-44`).
- **[E] No audit log:** "There is no audit log for admin actions yet." (`internal/operator/README.md:29`, again at `:121`).
- **[E] What does exist:** a per-account history journal (`internal/hostaccounts/journal.go`; "the broker records the actor of every change in the account's history", `operator/README.md:41`), which no Admin screen lists. The website page's "recent activity" is built from creation time, access rules and backups (`web/src/lib/site-page.ts:239-256`), not from that journal. An Admin's actor name is `local-operator` (`README.md:41`).
- **[E] GLOSSARY.md:** "Activity: The record of what changed on the Server, who changed it and when". The screen does not match this definition.
- **[E] Peers:**
  - Plesk Action Log (Tools & Settings → Action Log) records "the date and time, the IP address it came from, and the name of the Plesk user", for the UI and the API, with per-website logs (docs.plesk.com …/action-logs.59223/).
  - CloudPanel Events shows "which user has made changes in CloudPanel" (cloudpanel.io/docs/v2/admin-area/events/).

### J18. Admins (extra job: more than one person runs the server)

- **[E]** `maxAdmins = 16` (`internal/operator/admins.go:31`), but no route or screen adds an Admin. "Not done yet: More than one admin, a reset for an admin who lost its password or phone." (`operator/README.md:119`).
- **[E]** Recovery: "move `operator/admins.json` out of the state directory, and start the panel" (`docs/installation.md:317`).
- **[E] Peers:**
  - CloudPanel Users has roles "Admin", "Site Manager" and "User" (cloudpanel.io/docs/v2/admin-area/users/).
  - HestiaCP users have a "Role" dropdown (hestiacp.com/docs/user-guide/users).
  - WHM root can "Disable" another user's 2FA (docs.cpanel.net/whm/security-center/two-factor-authentication-for-whm/).

---

## 2. Gaps ranked by Phase 1 impact

The ranking is my judgement [I]. Phase 1 is "WordPress and PHP sites… customer logins, a WHMCS module, and moving a website from a cPanel server", before a paying customer (`README.md:9`).

| # | Gap | WHM [E] | Peers [E] | Sifruno [E] | Pain for the Admin [I] |
|---|---|---|---|---|---|
| G1 | **No single "new customer" job, and no customer contact record** | Create a New Account: Domain, Username, Password, Email, Package on one form (docs.cpanel.net/…/create-a-new-account/) | Plesk "Add a Customer": contact info, panel username and password, "Create subscription for the customer", domain, "Service plan" (docs.plesk.com …/subscribing-customers-to-plans.70727/). DirectAdmin: Username, E-mail, Password, Domain, User Package, "Send Email Notification" (KnownHost KB). Enhance: "Organisation name", "Owner's email account" (enhance.com/docs/customers/). Virtualmin: `--email --plan --pass` (virtualmin.com create-domain). | Two screens in the wrong order (website first, `Customers.tsx:134`). The login has only a username and websites (`customers-api.ts:8-19`). | Every sale takes 2 screens, about 10 fields and a hand-written email. The panel cannot say who a customer is or how to reach them. |
| G2 | **Per-website limits (Phase 1 update)** | Modify an Account: "Disk Space Quota (MB)" and the other limits; List Accounts: "Change Quota" | HestiaCP: package per user via Edit (hestiacp.com/docs/user-guide/users), quota per package (…/packages). CyberPanel Modify Website: "Select Package" (KB, via search summary). Plesk: "Proceed to customizing the subscription". | Website Settings supports disk increases and separate process, memory and CPU changes. | Disk reductions and named plans are outside W4. |
| G3 | **Suspend is per website, without a reason, and separate from the login** | Reason box plus "Prevent resellers from unsuspending"; filter Suspended | DirectAdmin: reasons such as `abuse`, `billing`, `inactive` (docs.directadmin.com …/domains-users-resellers.html). HestiaCP: Suspend per user. Enhance: Delete (soft) "disables their websites and emails", restorable (enhance.com/docs/customers/). | Fixed reason (`websites.go:179`). "Turn off" keeps sites running (`Customers.tsx:251`). | Non-payment means about 4 clicks per site plus the login, and no record of why. A second Admin, or the same one a month later, cannot tell billing from abuse. |
| G4 | **No search, filter or owner on the lists** | List Accounts "Search By" (owner, package, IP…) and "Filter By" Suspended | HestiaCP per-user actions Login as, Edit, Suspend, Delete (…/users) | Websites: 6 columns, no search (`WebsitesPage.tsx:212-217`). Customers: no usage (`Customers.tsx:335-337`). | Past about 30 sites the Admin scrolls. "Whose site is this?" means opening Customers and reading each row. |
| G5 | **Login details are not sent** | Contact Manager "Account Creation" notice (to the admin) | DirectAdmin "Send Email Notification"; Virtualmin signup mail to "Contact email address" | Setup link copied by hand; 24 h (`customers.go:36`). | The link expires overnight, the customer is stuck, and the Admin makes a new link. |
| G6 | **No alerts when the Admin is away** | Contact Manager: backup failed, disk, SSL expiring, brute force, service failures; Email, Slack, "Post to URL" | Plesk Action Log (not alerts). CloudPanel notifications page returned 404 (not checked). | Home list only (`home-model.ts:190-216`). | A failed backup or certificate goes unseen until someone opens Home. A host's core promise ("your backups work") is not watched. |
| G7 | **Activity is not an audit log** | Not checked in the WHM docs this session | Plesk Action Log (date, IP, user; UI and API). CloudPanel Events (which user changed what). | Checkpoint file trail (`Tools.tsx:19-44`). No admin audit (`operator/README.md:29`). | "Who deleted this website?" has no answer. The actor shows as `local-operator`. |
| G8 | **The website page does not show its customer** | List Accounts "Reseller/Owner"; Modify "Account Owner" | CyberPanel "Select Owner" on Modify Website (KB via search summary) | No customer line (`WebsiteLayout.tsx:286`). | Support calls start with the domain, and the Admin cannot see the owner or jump to "View as customer". |
| G9 | **Terminating gives no backup choice and does not say what remains** | Terminate: "Backups are not removed for you… move them" | Enhance: soft delete, then "Permanently delete… including backups" | Delete website: typed confirm (`WebsitesPage.tsx:374-412`). Backups after delete: not checked. | Risk of losing the only copy, or of keeping data the Admin thinks is gone. |
| G10 | **The panel address and certificates need SSH** | Change Hostname interface | CloudPanel "CloudPanel Custom Domain" plus Let's Encrypt | Re-run the installer (`get-started.ts:68-72`, `site-domains-api.ts:191`) | The first-day setup leaves the browser. Lower rank: it is done once. |
| G11 | **One Admin only; recovery by moving files** | Root plus 2FA "Manage Users" disable | CloudPanel roles; HestiaCP Role | `admins.go:31` has no route; `installation.md:317` | A lost phone locks the business out until someone has root. |
| G12 | **WHMCS creates no Customer login and maps no plan** | (WHMCS is a third party; cPanel's module is not compared) | — | `integrations/whmcs/README.md:14, 41` | Clients who pay in WHMCS cannot see the panel. Limits cannot follow the product. |
| G13 | **Moving many sites is one at a time** | Transfer Tool: "one or more cPanel accounts, packages" | — | Per-row Move (`MoveWebsite.tsx:328-349`); one build at a time | Migrating a 40-account cPanel server is 40 sittings. This matters for Phase 1's own goal: proving migration on HostLelo's servers. |
| G15 | **Search does not know a website's tools** (found by the ux-o audit; built in ux-batch-q) | Not checked | Not checked | The Admin's search had no Tools group: "ssl", "dns", "plan" and "package" found nothing, "limits" offered Settings › AI spending, "php" New website, "cron" and "database" the server's services. Now each website's tabs and the parts of its Settings tab (Domains and SSL, File manager, Databases, Backups, Cron jobs, Logs, PHP version, PHP settings, Limits) are found by their words and a website's domain, and lead when their name says what is typed (`web/src/shell/palette.ts` adminToolCommands; `web/src/shell/tools.ts` adminWebsiteTools). | The Admin knows the job ("SSL for bakery") but not the tab it sits on. |
| G14 | **Mail, DNS, OS updates, firewall** | Present | Present in HestiaCP, CyberPanel, DirectAdmin, Plesk | None; replacements in progress (AGENTS.md) | Expected later; not Phase 1 per the README status. Say so in the UI ("Email stays with your current provider") rather than showing nothing. |

---

## 3. Naming: Admin-facing terms to fix

The rules come from GLOSSARY.md: Admin (avoid operator, root), Customer, Customer login, Hosting account (avoid "Linux account"), Activity (avoid trail and audit log), Restore test (avoid drill), and sentence case (`docs/design-system.md:182`). Items already listed as "not changed" in `docs/ux-audit.md` are marked (ux-audit).

| # | String (as shown) | Where [E] | Problem [I] | Proposed |
|---|---|---|---|---|
| N1 | "Customer logins" (heading), "New customer login" (button and title) | `Customers.tsx:399, 392, 225` | The page and menu say "Customers", but the content is about logins. The Admin thinks "add a customer". | Heading "Customers"; button "New customer". Keep "Customer login" for the sign-in section inside a customer. |
| N2 | "Who can sign in to manage which websites." | `pages.ts:66` | Describes a permission table, not the job. | "The people and businesses whose websites you host." |
| N3 | "State" column | `Customers.tsx:337` | Vague. | "Sign-in" (values: Set up, Waiting for setup, Link expired, Blocked). |
| N4 | "Turn off" / "Turn on" (login) | `Customers.tsx:251, 313-314` | Clashes with "Suspend"/"Resume" for websites. "Turn off" sounds like the sites go offline, but the text says they keep running. | "Block sign-in" / "Allow sign-in". Add a separate "Suspend customer…" (G3). |
| N5 | "New setup link" / "New setup link for {name}?" / "Make new link" | `Customers.tsx:312, 250` | Names the mechanism; the job is a reset. "Setup link" is not in the glossary. | "Reset sign-in…" with the description from `:278`; button "Reset and make link". Add **Setup link** to the glossary. |
| N6 | "Remove login" / "Remove {name}?" vs "Delete website" vs "Revoke" (API token) vs "Sign out" (session) | `Customers.tsx:252`; `WebsitesPage.tsx:374`; `ApiTokens.tsx:70, 193`; `Access.tsx:226` | Four verbs for "take away". | Glossary verbs: **Delete** (data is gone), **Remove access** (data stays), **Sign out** (session). For tokens use "Delete token". |
| N7 | "Make a website first, then give a login to it." | `Customers.tsx:134` | Forces the order (G1). | Remove it with W1. Until then: "Create the customer's website first, then give them access to it." |
| N8 | "Ask whoever runs this server…" (in Admin-visible errors) | `internal/api/websites.go:342, 345, 351`; `site_tools.go:89`; `WebsitesPage.tsx:365` "needs a check by whoever runs this server first" | The Admin is whoever runs this server, so the next step points at themselves. | Make it depend on the role. The Admin sees the concrete step (for example "Open Server → Web server"); a Customer sees "Ask your host". |
| N9 | "…(hostbroker runs without --web-user)…" | `internal/api/site_tools.go:89` | A process and flag name in a user message. | "Logs and usage are off on this server." Next: what to run. Move the flag into "Technical details". |
| N10 | "account service" / "The local account service returned HTTP {status}" | `files-api.ts:280`, `site-tools-api.ts:220`, `site-backups-api.ts:341`, `site-domains-api.ts:305`, `databases-api.ts:200`, `accounts-api.ts:79`, `websites.go:174` ("Update and restart the account service") | Not a glossary term; the Server page calls the same component "Panel helper" [I: same broker process, not confirmed]. | Use one name everywhere: "Panel helper", with a glossary entry. Put HTTP codes in Technical details. |
| N11 | "Panel helper" (Server page; Home "check the Panel and Panel helper services") | `server-model.ts:40`; `Home.tsx:42` | Not in the glossary; its role is unexplained. | Keep it and add to the glossary: "**Panel helper**: the part of the Panel that makes changes on the Server as root." |
| N12 | "Linux accounts on this server and their home folders." | `pages.ts:77` | "Linux account" is on the glossary's avoid list for Hosting account. | "Hosting accounts (old)": "The hosting accounts websites run as, and their home folders." |
| N13 | "Activity" → page shows "Recorded changes", "checkpoint" | `pages.ts:75`; `Tools.tsx:19, 35, 42` | The glossary says Activity is who changed what. The screen is a file-checkpoint list. | Rename this screen "File checkpoints" (under More), and give "Activity" to the audit log (P13). |
| N14 | Raw actor ("local-operator", "customer:x", "admin:x as customer:y") | `Tools.tsx:28`; `operator/README.md:41` | "operator" is on the avoid list for Admin; the prefixes are internal. | "Admin", or the admin's name; "{x} (customer)"; "{x}, viewing as {y}". |
| N15 | "Your operator session expired…", "Retry operator session", "Local operator sign-in" | `web/src/FileManager.tsx:207, 438, 442` | "operator" (old screen). | "Your session ended. Sign in again."; "Try again"; "Admin sign-in". |
| N16 | "Give a reason of 1 to 500 bytes, with no control characters." | `web/src/Accounts.tsx:260, 276` | "bytes" and "control characters" are internal. | "Give a reason of up to 500 characters, on one line." |
| N17 | "Resource limits" with no Plan anywhere; the code comment says "The plan sets them" | `WebsiteLayout.tsx:292`; `websites-api.ts:18-19` | "Plan" is not in the glossary and not visible, so the Admin cannot learn where limits come from. | Label "Limits" with "Change…" (P2). Add **Limits** to the glossary now and **Plan** when Phase 2 lands. |
| N18 | "Suspended on the website's page" (recorded reason) | `websites.go:179` | Where it happened, not why. | The Admin's own reason (P4), defaulting to "Suspended by an admin". |
| N19 | "Mark ready for Cutover", "Check before Cutover", "Accept and allow Cutover" | `MoveWebsite.tsx:423, 427, 441` | Mid-sentence capital (sentence-case rule). "Accept and allow" is two verbs. | "Mark ready for cutover", "Before cutover", "Allow cutover". Keep the glossary term in lower case in sentences. |
| N20 | "Open **Websites**. The panel asks for the operator access key" | `docs/installation.md:118`, `:248` | Stale (setup is now the first screen) and uses "operator". | "Open the panel's address. Step 1 asks for the access key…" |
| N21 | "On the server, as root, run the installer again…" (certificates and panel name) | `get-started.ts:68-72`; `site-domains-api.ts:191` | Correct but heavy; it is the only path. | Keep it until P11, and add a "Copy command" control. |
| N22 | "…see why on the server: journalctl…" | `site-domains-api.ts:197` | A command in the main message. | Move it into Technical details; the main next step is "Check the DNS record above, then Try again now" (P12). |
| N23 | "AI spending" as the only Settings section (ux-audit) | `views.tsx:131-132` | Settings looks empty and unrelated to hosting. | Move it below Panel address and Email and alerts (IA). |
| N24 | "Files": "View and edit your website's files." | `pages.ts:49` | Admin-facing copy says "your website" (the subtitle is shared with customers). | For the Admin: "View and edit any website's files." |
| N25 | "Create admin account" | `AuthGate.tsx:466` | Fine under the glossary's "Account"; noted only for consistency. | Keep. |
| N26 | "Server" (menu entry) under the "Server" heading (ux-o audit) | `web/src/shell/pages.ts` server page | The entry repeats its heading and does not say what it shows. | "Health", with the pages headed "Server health" (built in ux-batch-q). Other screens' "the Server page" still finds it: it is the page under the Server heading. |
| N27 | "Security" holds only sessions; API tokens is reached from Settings › Other settings or search (ux-o audit) | `web/src/shell/pages.ts` menuActions | The Admin looks for tokens under Security. | API tokens is listed under Security in the menu (built in ux-batch-q). |

Glossary additions [I]: **Setup link**, **Suspend / Resume** (website and customer), **Block sign-in**, **Limits**, **Disk quota**, **Panel helper**, **Plan** (Phase 2), **Contact email**.

---

## 4. Proposed Admin menu and workflows

### 4.1 Menu [I]

```
Home                  attention list (+ backups per site, quotas, tokens), Get started
Websites              list: search, filter (status, customer, type), Customer column
  New website         (also reachable from a customer)
  Move websites here  (queue many)
Customers             list: name, contact email, websites, disk used, sign-in, status
  New customer        one flow: who → website → access → send
  {customer}          Overview · Websites · Sign-in · Activity
Backups               storage, schedule, last result per website, restore test
Server                Health (services) · Storage · Network   [later: Updates, Firewall]
Activity              who did what, when (audit log); filter by website/customer/admin
Security              Sessions · API tokens (listed, ux-batch-q) · Admins
Settings              Panel address and certificates · Email and alerts · AI spending
More                  Hosting accounts (old) · Static sites (old) · Static site backups (old)
                      · File checkpoints · Panel tour
Account               (foot)
[Phase 2] Plans       under Customers or Websites
```

Why [I]: each menu name says the job (AGENTS.md "Menus name the job"). Activity moves up because it answers daily questions. The customer page gives customer-level acts (suspend, reset, view as) one home. Settings gets real hosting settings.

### 4.2 Workflows (top jobs)

**W1. New customer with their first website (G1, G5)**

Today: about 8 actions over 2 screens, plus a manual email (J3).

Proposed:

1. Customers → **New customer**.
2. "Who": Name, Contact email. The Username is suggested from the name and can be edited.
3. "Website": **New website** (the existing form inline: type, domain, PHP; WordPress sign-in defaults the email to the contact email), **An existing website** (picker), or **Later**. The Disk limit shows (default 1 GiB) with "Change".
4. "Access": [x] Give them a customer login (default on).
5. **Create**. A progress page runs the wizard job, then the login.
6. Done page: the setup link with **Copy** and, once email is set up, **Email it to {contact}** (default on). Links: "Open website", "View as customer".

Compared with WHM: 1 screen with 5 core fields. Proposed: 1 flow, 3 groups, about 7 fields including the website fields WHM leaves to cPanel.

Before email exists (P8), step 6 is Copy only, and the link could stay valid for 72 h (sign-in review).

**W2. Suspend a customer for non-payment (G3)**

Today: about 4 clicks per site plus "Turn off" for the login, and no reason.

Proposed:

1. Customers → {customer} (or the row menu) → **Suspend customer…**
2. Dialog: "Suspend {name}'s 3 websites?" Reason: Billing / Abuse / Other plus a note. [x] Also block their sign-in.
3. **Suspend**.
4. The list shows "Suspended: billing, 8 Dec, by {admin}".

**Resume customer** undoes both. Per-website Suspend stays and gains the same reason field.

**W3. Change a website's customer (G8)**

- Website page → Overview "Customer: {name}" with **View as customer** and **Change…**.
- The picker lists customers, plus "No customer".
- Save calls the existing `/session/customers/{username}/websites` for the old and the new customer.

UI only, with two calls. [I] The two calls are not atomic; the UI must say what happened if the second fails.

**W4. Raise a website's disk limit (G2)**

1. As an admin, open the website's **Settings → Disk space**. Near-full (80%) and full disk alerts link to Settings.
2. Check the current limit. Enter the **new total** in whole MiB, greater than the current limit and at most 1048576 MiB (1 TiB). Choose **Increase disk limit**. You cannot reduce it here.
3. If the website changed, choose **Reload this website**, review the current limit and enter the total again.

The control requires an active website, a confirmed folder, a supported PHP version and an existing limit of at least 64 MiB and less than 1 TiB. Customers and admins viewing as customers cannot change it. If an increase is unavailable, free space in **Files**.

**W5. Reset a customer's sign-in (J9)**

- Customers → row → **Reset sign-in…**
- Text: "Their password and authenticator app stop working and they are signed out. They choose new ones from a link."
- **Reset**, then the link with Copy and Email (after P8).

**W6. Set the panel address (G10)**

- Settings → Panel address.
- Field "Address" (for example panel.example.com), shown with the DNS record to create and a live "Points here?" check, plus an email for certificates.
- **Save and get certificate**.
- Progress, then "Open the new address".

Today: three steps in a shell (`get-started.ts:68-72`).

**W7. Email and alerts (G5, G6)**

- Settings → Email and alerts.
- "Send email through": SMTP host, port, user and password (stored like other secrets), plus a "From" address. **Send a test**.
- "Alert me about": Backups failed, Restore test failed, Certificate not renewed, Server disk ≥ 85%, Website disk ≥ 90%, Move stopped, API token ends in 14 days.
- Admin email address(es).

**W8. Find out who changed something (G7)**

- Activity → filter by website, customer, admin and date.
- Each row: when, who (Admin name / customer / "{admin}, viewing as {customer}" / "API token {name}"), what ("Suspended example.com: billing"), and where from (IP).
- Clicking a row opens the website or customer.

**W9. Move many websites from a cPanel server (G13)**

- Move websites here → connect the source → the list of accounts with checkboxes and **Select all**.
- **Move 12 websites**. A queue page shows each one's progress; they still build one at a time.
- Optional step: "Give each one a customer" (match by the cPanel contact email).
- Cutover stays per website.

**W10. Add a second Admin (G11)**

- Security → Admins → **Add admin**: Name and email → setup link (as in W5).
- List the Admins with their last sign-in, plus **Reset sign-in** and **Remove**.
- An Admin cannot remove themselves or the last Admin.

---

## 5. Proposals: files, review, effort, phase

Review = touches the root broker, sign-in, permissions (`internal/api/customer_routes.go` plus `web/src/lib/customer-routes.json`), credentials, or migration cutover, so it needs a person's line-by-line review and its own commit marked "needs human review" (AGENTS.md). Effort: S ≤ 1 day, M a few days, L a week or more [I]. Per AGENTS.md, every new idea starts as an issue for the maintainer before it is built.

| # | Proposal | Files that would change | Human review | Effort | Phase |
|---|---|---|---|---|---|
| P1 | Naming fixes N1–N24 (strings only) | `web/src/Customers.tsx`, `web/src/shell/pages.ts`, `web/src/Tools.tsx`, `web/src/FileManager.tsx`, `web/src/Accounts.tsx`, `web/src/MoveWebsite.tsx`, `web/src/lib/*-api.ts` (503 texts), `internal/api/websites.go`, `internal/api/site_tools.go`, `docs/installation.md`, `GLOSSARY.md` | No (strings only). Keep `AuthGate.tsx` out of it, or put it in its own commit since it is sign-in code. | S | 1 |
| P2 | Change a website's Limits: disk quota, processes, memory, CPU (W4) | New route in `internal/api/websites.go` (quota via the existing broker SetWeb `QuotaMiB`, `internal/hostaccounts/web.go:40-51`; limits via the existing `set-account-plan`, `accounts.go:146`); `internal/api/customer_routes.go` + `web/src/lib/customer-routes.json` (adminOnly); `web/src/WebsitesPage.tsx` (Settings tab), `web/src/WebsiteLayout.tsx`, `web/src/lib/websites-api.ts` | **Yes**: permissions (new route). Broker only if SetWeb needs a change (I believe not; not verified). | M | 1 |
| P3 | Reusable Plans (packages) and "change plan" | `internal/hostaccounts/types.go`, `internal/hostpkgs` (or new), API, UI, WHMCS mapping | Yes (permissions) | L | **2** (`operator/README.md:120`); open an issue |
| P4 | Suspend with a reason; Suspend/Resume customer (W2) | `internal/api/websites.go` (accept reason; `:179`), `web/src/WebsitesPage.tsx`, `web/src/Customers.tsx` (or a new customer page), `web/src/lib/websites-api.ts` | Website reason: no. "Also block sign-in" reuses the existing login state API from the UI, so no review. Any new server-side "suspend customer" endpoint: **yes** (permissions, sign-in). | S–M | 1 |
| P5 | Websites list search, filters and Customer column; Customers list with disk used and sign-in state | `web/src/WebsitesPage.tsx`, `web/src/Customers.tsx`, `web/src/lib/customers-api.ts` (join on the client) | No | S–M | 1 |
| P6 | Customer line on the website page with View as and Change (W3) | `web/src/WebsiteLayout.tsx`, `web/src/lib/customers-api.ts` | No (existing APIs) | S | 1 |
| P7 | "Reset sign-in" wording (W5); optionally a longer setup-link lifetime | Wording: `web/src/Customers.tsx`. Lifetime: `internal/operator/customers.go:36` | Wording no. Lifetime **yes** (sign-in, credentials) | S | 1 |
| P8 | Outgoing email settings and Admin alerts (W7) | New package (for example `internal/notify`, using Go's `net/smtp` from the standard library, so no new dependency), settings route in `internal/api`, `customer_routes.go`, `web/src/shell/views.tsx` (Settings), Home links | **Yes**: credentials (the SMTP password is a secret) and permissions (new routes) | L | 1 candidate; issue first |
| P9 | Contact name and email on a Customer; welcome email with the setup link (name and email built in ux-own-account, kept for the admin's records; the panel emails the setup link when the admin asks) | `internal/operator/customers.go`, `web/src/lib/customers-api.ts`, `web/src/Customers.tsx`, session customers routes in `internal/api` | **Yes**: sign-in and credentials (operator store, setup link by email) | M | 1 candidate |
| P10 | New customer flow (W1) composing existing calls | New `web/src/NewCustomer.tsx` (or a section of `Customers.tsx`), `web/src/NewWebsite.tsx` (reuse the form), `web/src/shell/pages.ts`, `web/src/router.tsx` | No if it is UI-only over existing APIs. P9 adds the contact fields. | M | 1 |
| P11 | Panel address and ACME email in Settings (W6) | New typed broker op (panel host, certificate) in `cmd/hostbroker` / `internal/panelcert`, API route, `customer_routes.go`, `web/src/shell/views.tsx`, `web/src/lib/get-started.ts` | **Yes**: root broker, sign-in (cookie origin changes), permissions | L | 1 candidate; the interim is P1 (N21 Copy command) |
| P12 | Certificate "Try again now" for a domain | `internal/api/websites_domains.go`, `web/src/lib/site-domains-api.ts`, Domains and SSL tab | Possibly broker (if renewal is a broker op): **yes** if so | M | 1 |
| P13 | Real Activity: an audit log of Admin, customer and API-token actions (W8). Interim: a server-wide read-only list from the existing per-account journal | `internal/operator` (sign-in and token events), `internal/hostaccounts/journal.go` (read), new route, `customer_routes.go`, `web/src/Tools.tsx` / `web/src/shell/views.tsx`, `pages.ts` (move Activity to main, rename the old screen to "File checkpoints") | **Yes**: sign-in, credentials (token events), permissions | Interim M; full L | 1 (listed as not done before a paying customer, `operator/README.md:121`) |
| P14 | Home attention additions: site disk ≥ 90% (S, data already in the list), API token ending (S), setup link expired (S), per-site nightly backup failed (M, needs a server-wide backup status read) (the three S items built in ux-attention, the disk warning from 80% with 100% as a problem; a failed last backup reaches Home through the alert checks built in ux-alerts, `internal/alerts/checks.go` BackupCheck, so no separate read route is needed) | `web/src/shell/home-model.ts`, `web/src/shell/Home.tsx`; for backups also a read route in `internal/api` plus `customer_routes.go` | S items no. The backup status route: **yes** (permissions) | S / M | 1 |
| P15 | Delete website: a "Keep its backups / take a final backup first" choice, and say what remains | `web/src/WebsitesPage.tsx`, `internal/api/websites.go`, `internal/sitebackups` | No (unless backup deletion goes through the broker: check) | S–M | 1 |
| P16 | Second Admin and Admin reset (W10) | `internal/operator/admins.go`, session routes, `customer_routes.go`, new `web/src/Admins.tsx`, `pages.ts` (Security) | **Yes**: sign-in, credentials, permissions | L | 1 candidate (`operator/README.md:119`) |
| P17 | Queue many moves (W9), and assign a Customer after a move | `web/src/MoveWebsite.tsx`, `web/src/move-state.ts`, `internal/wizard/migrate.go`, `internal/wizard/runner.go` | **Yes** if cutover code is touched. A queue in front of the existing per-site start may avoid it [I]. | L | 1 (migration is Phase 1's proof) |
| P18 | WHMCS: create a Customer login per WHMCS client, single sign-on link, map the product to limits | `integrations/whmcs/modules/servers/sifruno/sifruno.php`, `integrations/whmcs/README.md`, API (SSO route), token scopes in `internal/operator` | **Yes**: sign-in (SSO), credentials (token scopes), permissions | L | Login creation 1 candidate; SSO, package and scopes later |
| P19 | Email, DNS zones, OS updates, firewall screens | Stalwart / PowerDNS replacements, broker ops | Yes (broker) | L | Later; until then show one line where people look ("Email stays with your current provider") |

Suggested batch for the next slice [I]:

- **P1 + P5 + P6 + P14 (S items)**: UI-only, no review, visible at once.
- **Then P2 and P4**: P2 is one reviewed route commit; P4's reason field is not reviewed.
- **Then P10**, with P9 behind review.
- **P8 and P13** need maintainer issues first.

---

## 6. What I could not check

- **Nothing was run on the AlmaLinux 9 dev VM**: no screenshots, no click counts measured. The step counts above come from reading the code.
- **Customer data:**
  - Whether a deleted website's backups remain on Backup storage, and whether the UI says so (G9 and P15 assume it is unclear).
  - Whether "account service" and "Panel helper" are the same process (N10).
  - Whether broker `SetWeb` can change only `QuotaMiB` without other side effects (P2).
- **Outgoing mail:** I found no SMTP or Postfix setup in the installer, but did not read the whole `install.sh`.
- **Peer docs:**
  - **Enhance:** the welcome or invite email (its add-customer page returned 404; the customers page shows only "Organisation name" and "Owner's email account").
  - **CloudPanel:** notifications (the page returned 404).
  - **Plesk Obsidian:** the "Change Subscriber" page (search found only older versions and KB posts).
  - **HestiaCP:** the official Add User fields and its "Send welcome email" option (only forum posts were found, so not used as evidence).
  - **DirectAdmin:** the Add New User fields come from a third-party KB (KnownHost), not docs.directadmin.com.
  - **CyberPanel:** "Select Package / Select Owner" and **Virtualmin**'s signup email come from search summaries of their KB and guide pages, not direct fetches.
  - **WHM:** I did not check its documented audit or action log; I also did not check its welcome email to the account's contact.
- **Not used:** cPanel binaries (excluded). No credential files or the running `.state` were read.
- **Forgekit** (substrate check, ship-guard) was not run, because this task made no repository edits.

---

## 7. Sources

**cPanel and WHM** (public docs only):

- https://docs.cpanel.net/whm/account-functions/create-a-new-account/
- https://docs.cpanel.net/whm/account-information/list-accounts/
- https://docs.cpanel.net/whm/account-functions/manage-account-suspension/
- https://docs.cpanel.net/whm/account-functions/terminate-accounts/
- https://docs.cpanel.net/whm/account-functions/modify-an-account/
- https://docs.cpanel.net/whm/account-functions/upgrade-downgrade-an-account/
- https://docs.cpanel.net/whm/account-functions/password-modification/
- https://docs.cpanel.net/whm/packages/add-a-package/
- https://docs.cpanel.net/whm/security-center/two-factor-authentication-for-whm/
- https://docs.cpanel.net/whm/server-contacts/contact-manager/
- https://docs.cpanel.net/whm/transfers/transfer-tool/
- https://docs.cpanel.net/whm/backup/backup-configuration/
- https://docs.cpanel.net/whm/networking-setup/change-hostname/

**Peers:**

- Plesk:
  - https://docs.plesk.com/en-US/obsidian/administrator-guide/customers-and-resellers/hosting-plans-and-subscriptions/subscribing-customers-to-plans.70727/
  - https://docs.plesk.com/en-US/obsidian/administrator-guide/statistics-and-monitoring/action-logs.59223/
- HestiaCP:
  - https://hestiacp.com/docs/user-guide/users
  - https://hestiacp.com/docs/user-guide/packages
- CloudPanel:
  - https://www.cloudpanel.io/docs/v2/admin-area/settings/
  - https://www.cloudpanel.io/docs/v2/admin-area/users/
  - https://www.cloudpanel.io/docs/v2/admin-area/events/
- DirectAdmin:
  - https://docs.directadmin.com/directadmin/general-usage/domains-users-resellers.html
  - https://www.knownhost.com/kb/how-to-add-a-new-user-in-directadmin/ (third party)
- Enhance:
  - https://www.enhance.com/docs/customers/
  - https://enhance.com/docs/packages/subscribe-package
- Virtualmin:
  - https://virtualmin.com/docs/development/api-programs/create-domain
  - Resellers Guide https://archive.virtualmin.com/node/40 (via search summary)
- CyberPanel: https://cyberpanel.net/KnowledgeBase/home/modify-website/ (via search summary)

**Sifruno** (all at 195ae50):

- `README.md`, `AGENTS.md`, `GLOSSARY.md`
- `docs/ux-audit.md`, `docs/installation.md`, `docs/migration-design.md`, `docs/design-system.md`
- `internal/operator/README.md`
- `integrations/whmcs/README.md`
- the files cited inline above
