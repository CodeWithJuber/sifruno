# Sifruno: account model, naming and cross-role flows (UX audit)

## What became of it

The audit below is of 2026-12-08 and is kept as written; "today" in it means that day. This table is of 2027-01-02 and was checked in the code of release 0.9.8. The numbers are those of section 2.

| Finding | Now |
| --- | --- |
| D1 No name or contact, D3 no owner on screen | Built: name and email on the login; the customer on Websites and on the website's page |
| D2 Website before login | Built: New customer can make the website first and come back to the login |
| D4 One website on several logins | Still so. One owner for each website is not built |
| D5 Hosting accounts that are not websites | Still so; the page is under More |
| D6, D7, D8 Suspending | Built: suspend a customer with a reason, and corrected words |
| D9 Limits and plans | Built: limits with their use, and named plans, which also say what customers can use and how many mailboxes, databases and extra domains they can have |
| D12 WHMCS | Built: a client's login, sign-in, plans and use |
| D13 A move brings no customer | Still so: the admin gives the moved website to a customer afterwards. Mailboxes and forwarders can come along |
| Several logins for one customer | Built: People who can sign in, on Account |
| Resellers | Built: a customer gives logins to customers of its own, and makes websites for them when an admin lets it. A reseller cannot suspend, delete or move a website |

`internal/accesspolicy`, which section 6 meant for resellers, is not used by the panel. What is still open for both roles is in [ux-workflows.md](../ux-workflows.md#still-open).

## Summary (15 lines)

1. Read-only audit of commit 195ae50. Nothing was run on the dev VM or in a browser.
2. Three records face people today, and none is a "customer" in the business sense. They are the Admin (admins.json); the Customer login (customers.json: a username, 1 to 64 website IDs, credentials, but no name, email or plan); and the Hosting account (kept by the broker, one per Website).
3. A Website exists only when a New website or Move job made its hosting account. Accounts made on Hosting accounts, or through WHM createacct, never appear as Websites and cannot be given to a customer.
4. No one owns a website. The link is a list on each login, so one website can sit on several logins. Removing a login leaves its sites running with no owner, and no website screen says whose it is.
5. Phase 1 update: admins can increase the disk quota under Website Settings → Disk space. Processes, memory and CPU have a separate Limits editor. WHM packages are not connected to limits.
6. Suspending is split in two, and there is no "suspend customer". Turning a login off leaves its sites up; suspending a site leaves the login working. Two texts are also wrong: the Hosting accounts suspend dialog says sites keep running (the broker README says they answer 403), and a suspended customer is told to "Resume the website in Settings", which they cannot do.
7. WHMCS creates one website per service, but it cannot create a customer login (those routes need an admin's own session, not a token). It changes packages and imports usage daily, but has no single sign-on.
8. Words: the admin role has at least five names, and "account service" appears 69 times in API messages. Old screens still say "operator session", "native" and "inventory".
9. cPanel/WHM, Plesk, Enhance, HestiaCP and DirectAdmin all make the customer a record that owns sites and holds a plan. CloudPanel, the closest to Sifruno today, restricts a login to a list of sites. Plesk and Enhance also keep the login separate from the customer. Plesk and CloudPanel run each subscription or site as its own system user, as Sifruno does.
10. Recommended model: a Customer (name, email, state) owns 0 or more Websites. Each Website keeps its own Hosting account and its own limits, copied from a Plan. Customer logins belong to one Customer and see all of its Websites.
11. Phase 1 (the README already promises per-account limits, customer logins and WHMCS): name and email on the customer, one owner per website, the owner shown on Websites, a "Who is it for?" step in New website and Move, Suspend and Resume for a customer, a limits and disk editor for each website, and the wording fixes.
12. Later (internal/operator/README.md:120 says "Resellers and plans (Phase 2)"): named Plans, several logins per customer, WHMCS package mapping with single sign-on and usage, an "Ask for more" request, and Resellers.
13. Migration: each existing login becomes a Customer with the same username and websites. A website on several logins keeps that access but is flagged for the admin to choose an owner. Websites on no login show "No customer", and current limits stay as each site's own values.
14. Needs human review: any change to customers.json, sessions, customer_routes.go, token scope for WHMCS, and any broker operation for disk quota. The plan-name and wording changes do not.
15. Not checked: running behaviour; whether two logins can really share a site (read from the code, no test covers it); WHMCS docs beyond search results; DirectAdmin and Enhance details that came from secondary pages.

---

## 0. Method, sources and limits

- Code: commit 195ae50, read from a `git archive` extract. The repository was not changed. Every `file:line` below refers to that tree.
- Roadmap: README.md:9 says "Status: Phase 1, not yet for paying customers", and the Phase 1 list includes "per-account limits, ... customer logins, a WHMCS module". internal/operator/README.md:117-121 is headed "Not done yet" and lists "More than one admin" (119), "Resellers and plans (Phase 2)" (120), and "Token scopes: every token has full admin API access" (121).
- Glossary terms used: GLOSSARY.md, Admin 7, Customer 11, Customer login 15, Account 19, Website 25, Hosting account 33, Database 55, Cron job 59, Move 73, Backup 91, API token 125, Server 131, Panel 135.
- cPanel facts come from docs.cpanel.net only. No cPanel binary was looked at.
- Evidence is marked **Evidence** and cites `file:line` or a URL. Anything marked **Inference** or **Proposal** is my reasoning.

---

## 1. The model as it is

### 1.1 Entities

| Entity | Stored where / fields | Created by whom, from where | Evidence |
|---|---|---|---|
| **Admin** | admins.json: username, password hash, authenticator, passkeys | Made once, at first-run setup, from a session using the access key. That works only on the server itself and only while no admin exists. The file allows 16 admins, but nothing can add a second one. | internal/operator/setup.go:187-204 ("An admin account already exists"); admins.go:15 (maxAdmins=16); internal/operator/README.md:111, 119 |
| **Access key** | A file read with sudo on the server | Made by the installer. It signs in locally as the admin, and its actor is `local-operator`. | web/src/Accounts.tsx:326; internal/operator/principal.go:58-60 |
| **Customer** (= **Customer login**; one record) | customers.json `customerRecord`: Username, Websites []string (hosting account IDs), Password, TOTP, Setup (link hash and expiry), Disabled, CreatedAt, passkeys. **There is no name, email, company, plan, or ID apart from the username.** | Made by an admin's own session only, on the Customers page with "New customer login" (`POST /api/v1/session/customers`). Must name 1 to 64 websites. API tokens, the CLI and WHMCS cannot make one. | customers.go:50-60, 30 (max 500), 33 (max 64 sites), 36 (24 h link); customer_admin.go:13-17 (managementAuthorization), 105, 179-223; web/src/Customers.tsx:225, 392 |
| **Setup link** | A SHA-256 of a 256-bit secret, kept on the customer record | Made when the login is created, or with "New setup link". A new link resets the password, authenticator and passkeys and ends the login's sessions. | customer_admin.go:289-325; internal/operator/README.md:35-38 |
| **View as** | A field on the admin's own session (`viewAs`) | The admin clicks "View as customer". The broker then records actions as `admin:<name> as customer:<customer>`. | viewas.go:7-13, 43-69; Customers.tsx:365; internal/operator/README.md:40-41 |
| **Hosting account** | Broker record `hostaccounts.Account`: ID, Username, Domain, **Plan (string)**, Home, PublicHTML, State, UID, GID, Revision, Certificate, **Limits**, PlainHTTP, **Web {PHPVersion, QuotaMiB}**, SiteDomains. **There is no owner field.** | (a) The New website or Move wizard, as the step "Create the hosting account", with no plan given. (b) More > Hosting accounts > "New hosting account": username, domain and reason only. (c) WHM API `createacct` (frozen layer). (d) `panelctl accounts create`. | internal/hostaccounts/types.go:55-105, 106-112 ("Plan is reserved package metadata (WHM package name)"); wizard/runner.go:411; api/accounts.go:365-366 (a plan is refused at create); web/src/Accounts.tsx:385, 432-433; whmapi/handlers.go:121-134; cmd/panelctl/accounts.go:48-54 |
| **Website** | **Not stored as its own record.** It is worked out from a hosting account plus a finished wizard or Move job that names it. API type: account_id, domain, state ("The hosting account's state"), PHP and so on. It has **no customer field and no plan field**. | Only through New website or Move. | api/websites.go:25-52, 30, 473-509 (listWebsites); wizard/job.go:49-51, 509-519; api/websites.go:164 ("...or it was not made with New website.") |
| **Limits** | `AccountLimits{Processes, MemoryMiB, CPUPercent, IOMiBPerSecond, IOPS}` on the hosting account, written to a systemd user-slice drop-in. The default is {100, 1024 MiB, 100 %, 50 MiB a second, 2000 operations a second}. | Settings → Limits calls `POST /api/v1/accounts/{id}/plan` with `limits`. | hostaccounts/limits.go:10-28, 38, 43-50; api/accounts.go:146-155, 292-307; web/src/lib/site-limits.ts |
| **Disk quota** | `Web.QuotaMiB`, 64 MiB to 1 TiB | New website accepts 1024 to 1048576 MiB (default 1024). A Move uses `migrationQuota`. Admins can increase it under Settings → Disk space (F4). Changing PHP preserves the quota. | hostaccounts/web.go; wizard/input.go; wizard/runner.go; wizard/migrate.go; api/websites.go |
| **Plan / package** | (a) `Account.Plan`, a free string. (b) WHM `packages.json` through hostpkgs, which mirrors cPanel getpkginfo. They are **not linked to each other or to Limits**. | (a) The /plan API. (b) WHM API addpkg and changepackage. changepackage only sets the plan name. | types.go:118-124; hostpkgs/hostpkgs.go:1-5; whmapi/lifecycle.go:97-101, 323-350; whmapi/hostadapter.go:145-183 |
| **Database** | dbhost `Database{Name, Owner (hosting account), Users}` | Made in the wizard ("Named after the hosting account") or on a website's Databases tab. Each database user may hold 25 connections at once, unless an admin chose another number or MariaDB has its own `max_user_connections`. | dbhost/types.go; dbhost/limits.go; web/src/NewWebsite.tsx:125 |
| **Domains** | Main domain on the hosting account; Aliases and redirects in `SiteDomains` per website | The wizard, and the Domains tab | types.go:55-105; GLOSSARY.md:40, 44 |
| **Backup** | Per website: nightly, plus admin-started jobs and a weekly restore test. Customers can view backups and export a cPanel backup file, but cannot take or restore one. | Admin, or a schedule | sitebackups/manager.go:1-6; api/customer_routes.go:139-143 |
| **API token** | Full admin API access. It cannot use customer-login routes. | Admin | internal/operator/README.md:121; customer_admin.go:13-17 |
| **Owner model (not wired in)** | `accesspolicy`: the roles ServerAdmin, Reseller and AccountUser, and "Each account has exactly one registered admin or reseller owner". "Existing hostaccounts.Account records contain no owner field." | Not connected to HTTP | internal/accesspolicy/README.md:1-70, matrix 38-45 |
| **WHMCS service** | Custom fields "Sifruno account ID" and "Sifruno job ID" | WHMCS `CreateAccount` starts the wizard. The client's WHMCS email becomes the WordPress admin email, and the client gets the **WordPress** username and password as the service login. | integrations/whmcs/README.md:3-14, 42, 44; sifruno.php:55-56, 744-801 |

### 1.2 Relations

**Evidence-backed:**

- Admin to everything: there is one admin in practice (setup.go:187-204).
- Customer login to Website: each login holds a list of 1 to 64 hosting account IDs (customers.go:50-60, 33). `validate` (customers.go:124-162) checks that the IDs exist (customer_admin.go checkWebsites; accounts.go:237-255). It does **not** check whether another customer already holds a website.
- Website to Hosting account: one to one. The Website *is* the hosting account plus a job record (api/websites.go:473-509).
- Hosting account to Database: one to many, through `Owner` (dbhost/types.go:25-29).
- Hosting account to Limits and disk quota: one to one (types.go:55-105).
- Hosting account to Plan: one to one, as a free-text name with no meaning (types.go:118-124).
- WHMCS service to Website: one to one (whmcs/README.md:3-11). WHMCS client to Sifruno: **no relation**.

**Inference:** because no uniqueness check exists, Customer login to Website is many-to-many. No test proves or refutes this.

### 1.3 Diagram (today)

```
                Admin (1 in practice; admins.json)
                 |  makes / turns off / removes / views as
                 v
   Customer login  (customers.json; username only, no name/email/plan)
                 |  Websites []hosting-account-ID   (1..64, NOT unique across logins)
                 v
   Website  ==  Hosting account (+ a wizard/move job)    <- WHMCS service (1:1, by account ID)
     |              |-- Limits {processes, memory, CPU}   (API only)
     |              |-- Web {PHP, QuotaMiB}               (admin increases only)
     |              |-- Plan "free text"                  (shown nowhere)
     |              |-- Databases 1:N (Owner)
     |              '-- Main domain; Aliases/redirects; Certificate
     '-- Backups (per website)

   Hosting account WITHOUT a job (Hosting accounts page, WHM createacct, panelctl)
     -> not a Website; cannot be given to a login; visible only under More.

   WHM packages.json (frozen)  --x-- not connected to Limits or to Plan meaning
   accesspolicy (owner, reseller) --x-- not wired in
```

### 1.4 What a customer can do (evidence)

api/customer_routes.go:20-29 is the authoritative summary, and the table is at 48-235. A customer can read and work on their own websites: files, databases, domains, cron, logs, and a cPanel-file export (139-143). They **cannot** create, suspend, resume or delete a website, change PHP, the folder, the plan or limits, or take or restore a backup (24-25; for example the state routes at 103 and 177 are `adminOnly`). Hosting accounts, including `/plan`, are adminOnly (155-166). A refused route answers: "Your login cannot use this part of the panel. It manages your own websites; ask whoever runs this server for anything else." (282).

---

## 2. Where the model and the screens disagree or confuse

Each item gives the evidence (quoted, with file:line), then why it matters (inference).

**D1. "Customers" is really "Customer logins".**
- Evidence: the menu says "Customers", with the subtitle "Who can sign in to manage which websites." (web/src/shell/pages.ts:67). The page heading says "Customer logins" (Customers.tsx:399), and the button says "New customer login" (225, 392). The column "Customer" shows the username (335, 347).
- Inference: the admin cannot record who the customer is (name, business, email). A list of usernames such as `bakeryowner` does not scale past a few customers.

**D2. A website can only be given after it exists.**
- Evidence: "Make a website first, then give a login to it." (Customers.tsx:134); "Choose at least one website for this login." (customer_admin.go:105). The wizard has no customer field (wizard/input.go:21-31; NewWebsite.tsx ends with "Manage this website", 626).
- Inference: the natural order is "new customer, then their website" (cPanel's create account asks for both at once). The panel forces the reverse order and two separate trips.

**D3. Websites have no owner on screen, and removal orphans them.**
- Evidence: there is no "customer" in WebsitesPage, WebsiteLayout, NewWebsite or the Move screens. "Removed X. Its websites stay on the server." (Customers.tsx:111); "Remove": "...Their websites stay on the server." (248-253); deleteCustomer "Its websites stay." (customer_admin.go:327-354).
- Inference: after a removal, nothing tells the admin which running sites belong to nobody, or who to bill or contact about them.

**D4. One website on several logins.**
- Evidence: validate (customers.go:124-162) has no uniqueness check, and the WebsitePicker offers every website to every login (Customers.tsx:131-139).
- Inference: this is useful for "agency plus client", but it breaks "suspend customer", "close customer" and WHMCS client mapping, because there is no single owner.

**D5. Accounts that are not Websites.**
- Evidence: a Website needs a wizard or Move job (api/websites.go:473-509). "New hosting account: With its own home folder. No website, DNS or email is set up." (Accounts.tsx:433). WHM `createacct` makes hosting accounts too (whmapi/handlers.go:121-134). websiteNotFound says "...or it was not made with New website." (websites.go:164).
- Inference: the admin can make something that looks like hosting but can never show it on Websites or give it to a customer. Hosting accounts is the Linux-level view, and it is correctly placed under More (pages.ts:78), but the screen does not say that these accounts are not Websites.

**D6. Two half-suspends, and no customer suspend.**
- Evidence:
  - Website suspend: "Visitors see an error page and the hosting account cannot sign in. Nothing is deleted; Resume brings it back." (WebsitesPage.tsx:384). The customer login keeps working.
  - Login "Turn off": "...Their websites keep running." (Customers.tsx:248-253). It ends the login's sessions (customer_admin.go:253-287).
  - WHMCS Suspend acts on the website only (whmcs/README.md:3-11).
- Inference: "the customer did not pay" needs N+1 actions and leaves no reason recorded.

**D7. The Hosting accounts suspend text contradicts the broker.**
- Evidence: Accounts.tsx:462 says "New sign-ins to it are blocked. Running websites, email and databases keep running." But hostaccounts/README.md:231-234 says suspend sets account expiry and a live site stops serving. README.md:321 says suspend ends every process, and 598 and 646-649 say a suspended site gets `ls_enabled 0` and answers 403.
- Inference: this is a factual error in a destructive-action dialog. It is the highest-priority wording fix.

**D8. A suspended customer is told to do something they cannot do.**
- Evidence: SiteDomains.tsx:242 says "Resume the website in Settings to change them.", and SiteFiles.tsx:190 says the same. Neither checks the role, yet resume is `adminOnly` (customer_routes.go:103, 177). The same customer's Settings tab says "Only whoever runs this server can change these settings." (WebsiteLayout.tsx:311).
- Inference: the customer is sent to a button they do not have. They should instead be told the site is suspended by their host, and how to reach the host.

**D9. Limits are shown to customers, but only as "Technical details", and there is no plan.**
- Evidence: "Resource limits" sits under Technical details on the website page, and customers see it (WebsiteLayout.tsx:292-293). The website type has no plan (api/websites.go:25-52). The plan name is never shown, and there is no limits UI anywhere in web/src.
- Inference: a customer cannot tell what they are paying for, or that they are near a limit.

**D10. Two usernames for one person.**
- Evidence: the customer login username (Customers.tsx:230) is not the hosting account username. The hosting account name comes from the domain, up to 12 characters (wizard/input.go:179-206), and the website Details show "Hosting account: <username>" (WebsiteLayout.tsx:286).
- Inference: in cPanel these are the same name. Here a customer sees one name to sign in with and another name for SFTP, databases and file paths, with no explanation.

**D11. The customer's Home uses admin wording.**
- Evidence: a customer's Home is the Websites list (views.tsx:75-76), and its subtitle is "The WordPress and PHP websites on this server." (pages.ts:49).
- Inference: a customer should read "Your websites".

**D12. WHMCS cannot reach the customer model.**
- Evidence: customer routes need an admin's own session, not an API token (customer_admin.go:13-17). The WHMCS module has only MetaData, ConfigOptions (PHP version and disk limit), TestConnection, CreateAccount, Suspend, Unsuspend, ChangePackage, Terminate, UsageUpdate and AdminServicesTabFields. The README says "Package mapping, single sign-on and password change come later." (whmcs/README.md:16), and the client's login is the **WordPress** login (44).
- Inference: a WHMCS client never gets a panel login unless the admin makes one by hand.

**D13. A Move does not bring over the cPanel account's identity.**
- Evidence: `SourceAccount{user, domain, disk_used_mib, disk_limit_mib, suspended, ...}` (web/src/lib/migration-api.ts:36-49) carries no package, contact email or owner. Addon and sub-domains with their own document roots are not carried (docs/migration-design.md:1009). The quota becomes max(1024, used×2+256) (migrate.go:801), not the source's limit.
- Inference: after a Move, the admin has to recreate the customer, their access and their limits by hand.

**D14. The error that names a field the admin cannot see.**
- Evidence: the WHMCS error table says "Open the website in the panel, copy the account ID from its page into the field" (whmcs/README.md:81). The ID appears only in the URL; WebsiteLayout shows the hosting account username, not the ID.
- Inference: the instruction points at something the page does not show.

---

## 3. Terminology sweep

This sweep covers user-facing strings and API error messages. "Proposed" follows GLOSSARY.md unless the change is marked as a GLOSSARY change, and the reason for each GLOSSARY change follows the tables.

### 3.1 The admin role as customers read it (five names for one role)

| String | file:line | Proposed |
|---|---|---|
| "ask whoever runs this server for anything else" | api/customer_routes.go:282 | "Ask your host for anything else." (new term, G1) |
| "Ask whoever gave you the login to turn it on again or send you a new setup link." | operator/principal.go:88 | "Ask your host to turn it on again or send you a new setup link." |
| "...Ask whoever sent it for a new link." | operator/customer_setup.go:28; CustomerLogin.tsx:40, 44, 156 | "Ask your host for a new link." |
| "Lost your phone or password? Ask whoever gave you this login for a new setup link." | CustomerLogin.tsx:521 | "Lost your phone or password? Ask your host for a new setup link." |
| "No websites yet. Ask whoever gave you this login to add yours." | CustomerLogin.tsx:565; WebsitesPage.tsx:179 | "No websites yet. Your host adds them." |
| "tell whoever runs this server" | CustomerLogin.tsx:224 | "tell your host" |
| "Whoever runs this server can delete the rest." | WebsiteLayout.tsx:208 | "Your host can delete the rest." (customer). An admin needs no such sentence. |
| "Only whoever runs this server can change these settings." | WebsiteLayout.tsx:311 | "Your host manages these settings." |
| "The hosting account needs a check by whoever runs this server (first)." | WebsitesPage.tsx:365; SiteDomains.tsx:242 | Admin: "The hosting account needs a check: open Technical details." Customer: "Your host needs to check this website first." |
| "Ask whoever runs this server to set it up / to fix it." | SiteBackups.tsx:146, 165 | "Ask your host to ..." |
| "Ask whoever gave you the login" | SiteFiles.tsx:806 | "Ask your host" |
| "Ask your hosting provider to give the panel a certificate browsers trust." | lib/get-started.ts:120 | "Ask your host to ..." (the same term everywhere) |
| actor "local-operator" shown as "an admin" | lib/site-backups-api.ts:183-186; operator/principal.go:14-19, 63 | Keep "an admin" on screen. The actor ID is internal, and per-admin names come with the audit log (operator/README.md:41). |

### 3.2 Customer versus login versus account

| String | file:line | Problem | Proposed |
|---|---|---|---|
| "Customer logins" (heading) vs "Customers" (menu) | Customers.tsx:399; pages.ts:67 | Two names for one page | Page "Customers". Each row is a Customer, with a "Login" column for its status (GLOSSARY Customer 11, Customer login 15). |
| "New customer login" | Customers.tsx:225, 392 | The admin's real intent is to add a customer | "New customer" (the dialog asks for name, email and login name) |
| "Customer" column shows the username | Customers.tsx:335, 347 | | "Customer" shows the name, plus a "Sign-in name" column |
| "The customer manages these websites, never the server." | Customers.tsx:226 | OK | Keep |
| "Removed X. Its websites stay on the server." | Customers.tsx:111 | Hides the orphaning | "Removed X. Their 3 websites now have no customer: assign them on Websites." |
| "Turn off" (login) | Customers.tsx:248-253, 311-316 | Easily read as "suspend" | "Block sign-in". Add a separate "Suspend customer" (D6). |
| "Who can sign in to manage which websites." | pages.ts:67 | Describes logins, not customers | "The people and businesses you host, their websites and sign-ins." |
| "Create admin account" | shell/AuthGate.tsx:466 | "account" is avoided (GLOSSARY Account 19 is your own profile) | "Create the admin" or "Set up your admin sign-in" |
| "An admin account already exists" | operator/setup.go:187-204 | Same | "This panel already has an admin." |
| "Give a customer their own login" | lib/get-started.ts:190-191 | OK, but should come after "Add your first customer" | "Add your first customer" |
| "A website is what your customers pay for. The wizard sets up the hosting account..." | lib/get-started.ts:148 | Good, and it supports a Plan in the model | Keep |

### 3.3 The "account service", broker and native-Linux leakage

| String | file:line | Proposed |
|---|---|---|
| "The account service did not answer, so the panel could not check the websites..." | operator/customer_admin.go:117 | "The server did not answer, so the panel could not check the websites. Nothing changed. Try again in a minute." Put "sifruno-broker" under Technical details. |
| "The account service ..." (69 occurrences in internal/api strings, for example websites.go:161-188, 164 with `journalctl -u sifruno-broker`) | api/websites.go:161-188 and others | "The server ..." in What/Why. Put the service name and journalctl command in Technical details (AGENTS.md UI rule). |
| "The account service is not available right now." | lib/databases-api.ts:200; files-api.ts:280; site-backups-api.ts:341; site-domains-api.ts:305; site-tools-api.ts:220; ssh-keys.ts:269; websites-api.ts:318, 394 | "The server's helper is not answering. Try again in a minute; if it keeps happening, restart Sifruno (Technical details)." For a customer: "...ask your host." |
| "The part of the server that creates accounts or databases" | lib/wordpress-api.ts:335 | Same as above |
| "Invalid native account request", "Account identity, domain or revision changed...", "Account recovery requires operator review...", "Linux account broker unavailable..." | api/accounts.go:54-71, 75-96, 183, 210; lib/accounts-api.ts:72-79 | "This hosting account request is not valid: <field>." / "This hosting account changed since you opened it. Reload and try again." / "This hosting account needs a check by an admin (Technical details)." / "The server did not answer." |
| "native Linux identity", "local operator" (OpenAPI text) | api/session_spec.go:118-131, 279 | "hosting account", "admin" |
| "Native web preview..." | api/web_preview.go:24-80; lib/accounts-web-preview.ts:37-63 | "Web server settings preview" |
| "Profile SHA-256", "Snapshot accounts", "Snapshot fingerprints" | Accounts.tsx:342-361 | Move them all under Technical details |
| "Search: User, domain, UID or home…" | Accounts.tsx:393 | "Name, domain, UID or home folder…" |
| "Domain: A label only; DNS and the website are not changed." | Accounts.tsx:444 | "Main domain (a note only: no website or DNS is made)" |
| "Reason: 1 to 500 bytes" | Accounts.tsx:260, 276, 450 | "Reason (up to 500 characters)", or say "letters" |
| "Sifruno broker" | shell/server-model.ts:40 | "Server helper (sifruno-broker)" |
| "Linux accounts on this server and their home folders." | pages.ts:78 | "Hosting accounts: the Linux users websites run as. Most are made by New website." |

### 3.4 Old operator-era screens (to replace, not reword)

| String | file:line | Proposed |
|---|---|---|
| "operator session", "Sign out locally", "native ZIP", "inventory", "identity" | FileManager.tsx:207, 254, 436-453; Websites.tsx:197-658; lib/access-api.ts:37, 40; Backups.tsx; PanelPreview.tsx | These Astryx-era screens are replaced per AGENTS.md (UI). Until they are, "admin session", "Sign out", "ZIP (old format)", "list", "hosting account". |
| "Sign in to the panel to continue. Your session has ended or was never started." (API) | operator/sessions.go:106, 143, 182 | "Only an admin can do this. Sign in as an admin." |

### 3.5 Other terms

| String | file:line | Proposed (GLOSSARY) |
|---|---|---|
| "Turn on https" (job step) | wizard/job.go:124-140 | "Turn on HTTPS" |
| "Copy the scheduled jobs" | wizard/migrate.go:40-50 | "Copy the cron jobs" (Cron job 59 avoids "scheduled job") |
| "Remove the migration key from the old server" | wizard/migrate.go:40-50 | "Remove the move key from the old server" (Move 73 avoids "migration") |
| "Enter the account name the website gets here." | lib/migration-server.ts:66 | "Enter the cPanel username of the website to move." (the source side) |
| "Reserved package/plan metadata" (CLI flag help) | cmd/panelctl/accounts.go:26 | "Plan name (shown to the admin; does not change limits yet)" until Plans exist |
| "Sifruno account ID" (WHMCS field) | sifruno.php:53-54; whmcs/README.md:39 | "Sifruno website ID", shown on the website's Details with Copy |
| Database "user" | SiteDatabases.tsx:177-392 | Fine on screen. Add the GLOSSARY term "Database user" (G3). |
| Customer states "Turned off", "Ready", "Waiting for setup", "Setup link expired" | lib/customers-api.ts:62-66 | "Sign-in blocked", "Active", "Waiting for setup", "Setup link expired". Add "Suspended" (customer). |

### 3.6 Proposed GLOSSARY changes (argued)

- **G1. Add "Your host".** Definition: what a customer's screens call the admin. Avoid: whoever runs this server, whoever gave you this login, hosting provider, operator.
  - Reason: GLOSSARY "Admin" (7) is right for the admin's own screens, but a customer does not think of "the admin". Today five phrasings exist (3.1). "Your host" is short, matches what a hosting customer says, and translates well.
  - Phase 2 option: an admin-set display name and contact, so text can read "Ask HostName support (support@...)".
- **G2. Add "Plan".** Definition: the limits a website gets (disk, processes, memory, CPU) and, later, a named template of them. Avoid: package, product, tier.
  - Reason: the code already says "plan" (types.go:118-124, the /plan route). WHM's word "package" stays only inside the frozen WHM API. WHMCS calls its own thing a "product", which maps to a Plan.
- **G3. Add "Database user".** Definition: a MariaDB sign-in for one or more Databases of the same Website. Avoid: DB user, MySQL user.
- **G4. Change "Customer" (11).** Add: "has a name and an email, owns its Websites, and has a Customer login." Today's definition treats the customer and the login as the same thing, which is the root of D1 to D3.
- **G5. Add "Suspend" versus "Block sign-in".**
  - Suspend: a Website or a Customer stops serving visitors and stops running, and nothing is deleted.
  - Block sign-in: a Customer login cannot sign in, and the websites keep running.
  - Avoid: turn off, disable.

---

## 4. Comparison with WHM/cPanel and peers, and the recommendation

### 4.1 Peers (evidence: URLs)

| Product | Roles | What "the customer" is | Plan | Unit of isolation | Admin acts as customer | Suspend scope | Source |
|---|---|---|---|---|---|---|---|
| **WHM / cPanel** | root (WHM), reseller, cPanel user | A cPanel **account**: one username, main domain, contact email and package, all required at create. A reseller owns the accounts it creates. | **Package**: a "reusable template" of disk, bandwidth, email, databases, subdomains, parked and addon domains. Changed with "Upgrade/Downgrade an Account". | One Linux user per account; many domains inside it | List Accounts: log in to the user's cPanel through single sign-on | The account: sites, mail and login | https://docs.cpanel.net/whm/account-functions/create-a-new-account/ ; https://docs.cpanel.net/whm/packages/add-a-package/ ; https://docs.cpanel.net/whm/account-functions/upgrade-downgrade-an-account/ ; https://docs.cpanel.net/whm/account-information/list-accounts/ |
| **Plesk** | admin, reseller, customer | A **customer account** (contact and login) that holds **subscriptions** | **Service plan**: "a template that contains resources and permissions". A subscription is "a copy of a service plan assigned to a customer account". | One system user per subscription. Removing a subscription removes its websites. | (not checked on these pages) | (not checked) | https://docs.plesk.com/en-US/obsidian/reseller-guide/managing-subscriptions.65732/ ; https://docs.plesk.com/en-US/12.5/administrator-guide/70727/ |
| **Enhance** | admin, reseller, customer | An **organisation** ("Sometimes referred to as a customer") owns websites and subscribes to packages. "A user is a login" and can belong to several organisations. | **Package**. A customer "can be subscribed to multiple packages". | Per website (not checked in depth) | "Impersonate" a customer | (not checked) | https://enhance.com/docs/technical-guidance/enhance-terminology ; https://enhance.com/docs/customers/ ; https://enhance.com/docs/packages/overview |
| **HestiaCP** | admin, user | A **user** (the admin adds it). It has a Package dropdown. | **Package**: web domains, quota, bandwidth, databases, mail, backups and cron limits | One Linux user per user | "Login as" | Suspend user | https://hestiacp.com/docs/user-guide/users.html ; https://hestiacp.com/docs/user-guide/packages.html |
| **DirectAdmin** | "3 access levels: Admin, Reseller, User" | A user | Reseller packages and user packages | One Linux user per user | (not checked) | (not checked) | https://directadmin.com/features_list.php |
| **CloudPanel** | admin, site-manager, user (`--sites` restriction) | A login restricted to a list of sites. **This is closest to Sifruno today.** | None found on the page read | One site user per site | (not checked) | (not checked) | https://cloudpanel.io/docs/v2/cloudpanel-cli/root-user-commands |
| **WHMCS cPanel module** (for comparison with Sifruno's module) | n/a | WHMCS client maps to a cPanel account | WHMCS product maps to a cPanel package; Change Package | n/a | Client Area Link | Suspend, Unsuspend | https://docs.whmcs.com/CPanel/WHM (search result only; the page was not fetched) |

**Inference from the table:**

1. Every peer except CloudPanel has a customer record that is more than a login, with a plan or package attached to it.
2. The two newest designs, Plesk (subscription as a copy of a plan, with a system user per subscription) and Enhance (organisation separate from login), fit Sifruno's one-hosting-account-per-website design better than cPanel's "one account, many domains" does.
3. "Log in as" or "impersonate" is universal, and Sifruno already has it as View as.

### 4.2 Options considered

- **A. Keep logins with website lists; only rename.**
  - Cost: S.
  - Leaves D3, D4, D6 and D12 unsolved: no owner, no customer suspend, and nothing for WHMCS to map to.
  - Rejected.
- **B. cPanel shape: Customer = one Hosting account with many websites.**
  - Matches the owner's "WHM/cPanel" picture exactly. It would also let a Move carry a cPanel account's addon domains (migration-design.md:1009).
  - But the broker, backups, PHP version, quota, limits, databases, Moves and WHMCS are all built one hosting account per website (types.go:55-105; api/websites.go:473-509; whmcs/README.md:3-11). Changing that rewrites the root broker (needs human review, effort L) and loses per-site isolation, which Sifruno shares with Plesk and CloudPanel.
  - Rejected for now. Note it as the option to revisit if Moves of multi-site cPanel accounts become common.
- **C (recommended). Customer owns Websites. Each Website keeps its own Hosting account. A Plan's values are copied onto a Website. Logins belong to a Customer.**
  - This is Plesk's "subscription = copy of a plan" and Enhance's "organisation vs login", applied to Sifruno's existing per-site isolation.
  - In customer-facing words it still reads like cPanel: "my account with my host, my websites, my plan".

### 4.3 The recommended model (C)

```
Admin (1..16; more admins later)            [Reseller: later, from accesspolicy]
  |
  +-- Plan (later: named template)  { disk MiB, processes, memory MiB, CPU % ; later: max websites, databases }
  |
  +-- Customer  { id, name, email, state: active | suspended(reason), created }
        |-- Customer login 1..n   { sign-in name, password, authenticator, passkeys, setup link, blocked }
        |                          Phase 1: exactly one, kept on the same record as today
        '-- Website 0..n  (each website has at most ONE customer, or "No customer" = the admin's own)
              '-- Hosting account 1:1 { limits + disk quota (copied from a Plan or set by hand), plan name }
                    |-- Databases 1:N, Domains, Certificate, Cron jobs
                    '-- Backups
```

**Rules (proposal):**

1. A website has zero or one Customer.
2. A login sees every website of its Customer (no list per login in Phase 1).
3. Suspending a Customer suspends all of its websites, and Resume undoes exactly what that suspend changed.
4. A Plan's values are copied onto a Website when it is applied, so changing a plan never changes live sites silently. Plan edits offer "Apply to the N websites on this plan".
5. Hosting accounts that are not Websites stay on More > Hosting accounts, labelled "Not a website".

### 4.4 Changes the model needs

**Data**

| Change | Where | Phase |
|---|---|---|
| `customerRecord` gains `ID` (random, stable), `Name`, `Email` (optional), `Note` (optional), `Suspended {reason, at, websites it suspended}`. Username, credentials and `Websites` stay. | internal/operator/customers.go:50-60, plus validate 124-162 | 1 |
| A website ID may appear on **at most one** customer (checked in validate, and on create and change). Existing duplicates are tolerated and flagged (see Migration). | customers.go:124-162; customer_admin.go:225-251 | 1 |
| Zero websites allowed on a customer (create the customer first) | customer_admin.go:105 checkWebsites | 1 |
| Ownership stays panel-side (operator data). **No owner field in the broker record**, so no broker change. | none in hostaccounts | 1 |
| `plans.json` (id, name, limits, disk), plus plan ID and a "changed by hand" flag per website | new, operator or a new `internal/plans` | later |
| Logins split from customers (`logins[]` with `customer_id`) | customers.go | later |

**API**

| Change | Where | Phase |
|---|---|---|
| Customer create and change take `name`, `email`. GET returns them, with website names. | operator/customer_admin.go:179-251; api/session_spec.go | 1 |
| `POST /api/v1/session/customers/{id}/suspend` and `/resume` (reason; suspends each website through the existing website state route, and optionally blocks sign-in) | new in customer_admin.go, calling api/websites.go:334-366 logic | 1 |
| Website list and detail include `customer {id, name}` for admins | api/websites.go:25-52, 473-509 | 1 |
| Wizard and Move input take an optional `customer` (existing ID, or new {name, email, sign-in name}). On success the website is added to that customer. | wizard/input.go:21-31; wizard/runner.go; wizard/migrate.go | 1 |
| Disk increases use the website's `/disk` route; the panel calls `/plan` for processes, memory, CPU and disk speed | api/websites.go; api/accounts.go; web/src/lib/websites-api.ts; web/src/lib/site-limits.ts | 1 |
| `panelctl accounts plan` accepts `--processes`, `--memory` and `--cpu` together, and with them `--io` and `--iops`. `panelctl accounts disk` accepts `--disk` separately. | cmd/panelctl/accounts.go | 1 |
| Allow an **API token** on customer create, change and suspend, so WHMCS can make customers. The README says tokens already have full admin access (operator/README.md:121). | operator/sessions.go, customer_admin.go:13-17 | 1 (needs human review) or later |
| One-time sign-in link for WHMCS "Log in to panel" | operator (new credential) | later |
| Plans CRUD, apply plan | new | later |

**UI**

| Change | Where | Phase |
|---|---|---|
| Customers page: rows are Customers (name, email, websites, sign-in status, state). "New customer" asks name, email, sign-in name (prefilled) and websites (optional), and offers "Create their first website". | web/src/Customers.tsx; lib/customers-api.ts; lib/people.ts | 1 |
| Customer detail (`/customers/{id}`): websites, sign-in (new setup link, block), View as, Suspend or Resume, Close customer | new route under web/src/shell/pages.ts | 1 |
| New website and Move: first step "Who is it for?" (No customer / existing / new) | web/src/NewWebsite.tsx; Move* screens | 1 |
| Websites list: "Customer" column and filter. Website Details: "Customer: X" (admin only), and "Website ID" with Copy. | WebsitesPage.tsx; WebsiteLayout.tsx:286 | 1 |
| Website Settings (admin): "Limits" with disk, processes, memory and CPU, against usage | WebsiteLayout.tsx (Settings); new SiteLimits.tsx | 1 |
| Customer view: "Your plan" card (limits and usage, no Technical details wrapper); Home titled "Your websites" | WebsiteLayout.tsx:292-293; pages.ts:49 (customer variant) | 1 |
| Suspended notices by role (D8) | SiteDomains.tsx:242; SiteFiles.tsx:190 | 1 |
| Hosting accounts: a "Website" column ("Not a website"), and the corrected suspend text (D7) | Accounts.tsx:462 | 1 |
| Plans page, "Change plan" | new | later |

**WHMCS mapping**

| WHMCS | Today | Proposed Phase 1 | Proposed later |
|---|---|---|---|
| Client | none | A Sifruno Customer, created on the first CreateAccount and kept by ID in a client custom field "Sifruno customer ID". Never matched by email guess. | Client details sync (name, email) |
| Service | Website (account ID field) | The same, and the website is assigned to that customer | |
| Product | PHP version and initial disk limit in MiB on WordPress creation | Config options for processes, memory and CPU | Product maps to a Plan; `ChangePackage` |
| Service login | The WordPress login (whmcs/README.md:41) | Keep the WordPress login, and add "Panel sign-in: setup link sent by your host" (the link handed over in the admin area, not emailed, until reviewed) | `ServiceSingleSignOn` through a one-time sign-in link |
| Suspend / Unsuspend | Website only | Website only (no change). A customer-level suspend stays a panel action. | Option: suspend the customer when every service is suspended |
| Terminate | Deletes the website | Same. When the customer's last website goes, mark the customer "No websites". | |
| Usage | none | | `UsageUpdate` (disk) |

### 4.5 Migration for existing installs

1. When the new panel first reads customers.json, each record gets a random `ID` and `Name = Username`. `Email` stays empty, and the Customers page shows "Add a name and email" for those customers. Usernames, credentials, passkeys and sessions are unchanged, so nobody is signed out.
2. A website listed on more than one customer **keeps its current access** (no silent permission change on upgrade). The Customers page and the website both show "This website is on 2 customers: choose its owner". The one-owner rule applies to every change made afterwards, and a website cannot be added to a second customer.
3. Websites on no customer show "No customer" (the admin's own). Nothing changes on the server.
4. Limits are not migrated. Each hosting account's current limits and quota show as its own values. When Plans arrive, every existing website starts as "Custom".
5. Hosting accounts without a wizard job stay as they are, with a "Not a website" label. Turning one into a Website is out of scope here (it needs a job record and, probably, web state).
6. Downgrade: an older panel reading a customers.json with new fields. **Not checked**: whether operator's JSON decoding refuses unknown fields. If it does, keep the new fields in a side file or bump a format version with a refusal message.
7. This is a change to permission data, not the Move cutover. It still needs human review because it decides who reaches which websites.

### 4.6 Trade-offs

- **One hosting account per website.** A customer with five sites has five Linux users, five quotas and five SFTP identities. That is unlike cPanel's single login. A "customer total" limit means adding per-site figures together (later), and showing "SFTP user for this website" clearly on each site is the mitigation.
- **One owner per website** removes the possibility of two separate customers sharing a site, for example an agency and its client. Several logins per customer (later) covers the common case, an agency with staff.
- **Storing name and email** makes Sifruno hold personal data. That brings export and erase duties, and the email must stay out of logs.
- **Copying Plan values** (rather than linking them) means a plan edit does not reach sites until "Apply". This is safer and matches Plesk's "copy of a service plan", but it needs a visible "differs from plan" marker.
- **The wizard gains a step.** "No customer" is the default, so a solo admin is not slowed.
- **WHMCS token scope.** Letting tokens make customers widens what a leaked token can do. Tokens already have full admin access (operator/README.md:121), so the real fix is token scopes (later).

---

## 5. Cross-role flows: today and proposed

### F1. Admin creates a customer and sends the sign-in

Today (evidence):

1. Websites > New website. The wizard has no customer field (input.go:21-31). Its steps include "Create the hosting account" (job.go:124-140), and it ends with "Manage this website" (NewWebsite.tsx:626).
2. Customers > "New customer login" (Customers.tsx:225, 392): enter a username (hint at 230) and tick websites (131-139). With no websites the dialog only says "Make a website first, then give a login to it." (134).
3. A dialog shows "Send this link to {username}" / "It works once, until ... Send it privately." (171-172). The link holds the panel address (operator/README.md:35) and lasts 24 hours (customers.go:36).
4. The admin sends the link by their own means. Customers.tsx has no send or email action (inference: none was found there).

Proposed:

1. Customers > **New customer**: enter name, email, and a sign-in name (prefilled from the email). Websites are optional.
2. Either pick existing websites or choose **Create their first website**. That opens New website with "Who is it for? = this customer" filled in. The other way round also works: New website > "Who is it for?" > New customer, inline.
3. At the end: **Their sign-in link**, with Copy link and **Copy message**. The message reads: panel address, "this link works once until <time>", "you'll need a phone with an authenticator app", and who to contact.
4. Later: Sifruno emails it (once mail exists), and WHMCS shows the link in its admin area.

### F2. Customer finishes setup

Today (evidence):

1. The customer opens the link. `customer-setup/begin` issues an authenticator secret for 10 minutes and shows a QR code, "Open in authenticator app", and a manual key (customer_setup.go:116-146; CustomerLogin.tsx:48-79, 195).
2. They enter a password (12 or more characters) and a code. `finish` saves them and starts a session (customer_setup.go:151-205; operator/README.md:36).
3. They land on the Websites list as Home (views.tsx:75-76), whose subtitle is "The WordPress and PHP websites on this server." (pages.ts:49).
4. Passkeys can be added later on Account. A lost phone means asking for a new link (CustomerLogin.tsx:521; operator/README.md:53).

Proposed:

1. The setup page first says who invited them ("<host name> set up a panel sign-in for <customer name>") and what they need (a phone authenticator, or a passkey).
2. After finishing, they land on **Your websites**. A first-visit card shows their websites, "Your plan" (limits and usage) and "Need help? Contact your host" with the admin-set contact.
3. Later, and only with human review because it changes sign-in: passkey-first setup.

### F3. Admin views as a customer

Today (evidence):

1. Customers row > "View as customer" (Customers.tsx:365).
2. The admin's session carries `viewAs` (viewas.go:7-13) and goes to /websites (AppShell.tsx:187).
3. A banner says "Viewing as X: only this customer's websites. Changes are recorded as yours (admin)." (AppShell.tsx:409-416).
4. "Back to admin view" goes to /customers (AppShell.tsx:191). Changes are recorded as `admin:<name> as customer:<c>` (operator/README.md:41).

Proposed: keep the mechanism; it works and matches cPanel "log in to cPanel", HestiaCP "login as" and Enhance "impersonate". Add these entry points:

- Customer detail > View as.
- Website Overview > "View as its customer".

Leaving View as should return to the page it started from. The banner should use the customer's **name**.

### F4. Admin changes the plan or limits

Today (evidence):

- Phase 1 update: **Settings → Limits** uses `POST /api/v1/accounts/{id}/plan` with `plan` and `limits` (accounts.go:146-155, 292-307).
- `panelctl accounts plan` keeps the current limits unless you supply all three: `--processes` (tasks), `--memory` (MiB) and `--cpu` (percent). With them, `--io` (MiB a second) and `--iops` set the disk limits; left out, those stay. To increase disk space, use `panelctl accounts disk --id ID --revision N --disk MiB` with the new total. Read the current revision with `panelctl accounts list` before each change.
- **Settings → Disk space** sends `quota_mib` (the new total in whole MiB) and `expected_revision` to `POST /api/v1/websites/sites/{account_id}/disk`. Only admins can increase an active website's existing quota, up to 1048576 MiB. The folder must be confirmed and PHP supported. A stale revision requires a fresh read. Older servers that omit `quota_mib` show no control.
- WHM `changepackage` changes the name only (hostadapter.go:145-183).
- The customer sees "Resource limits" under Technical details (WebsiteLayout.tsx:292-293).
- docs/proofs/real-server-2026-11-25/account-limits.txt proves that a plan change through the API moves the limits.

Proposed:

- Later: a **Plans** page; Website or Customer > **Change plan** (pick a plan); Plan edit > "Apply to N websites".

### F5. Admin suspends

Today (evidence):

- Three separate switches:
  1. Website suspend (WebsitesPage.tsx:384). The login keeps working.
  2. Login "Turn off" (Customers.tsx:248-253). The sites keep running.
  3. Hosting accounts suspend, whose text is wrong (Accounts.tsx:462).
- WHMCS suspends the website only.
- No reason is recorded. A suspended customer sees "Resume the website in Settings to change them." (SiteDomains.tsx:242; SiteFiles.tsx:190), a button they do not have.

Proposed:

1. Customer detail > **Suspend customer**: choose a reason (Unpaid / Abuse / Other, with an optional note shown to the customer). An option "Also block sign-in" is off by default, so the customer can sign in to see why and download their data.
2. This suspends each website and records exactly which ones it suspended.
3. **Resume customer** resumes only those websites.
4. The customer sees a banner: "Your websites are suspended by your host: <reason>. Contact <host>."

### F6. Customer upgrades or asks for more

Today (evidence):

- No plan is shown. Limits sit under Technical details (WebsiteLayout.tsx:292-293).
- "Only whoever runs this server can change these settings." (311).
- There is no request path. WHMCS has no ChangePackage (sifruno.php function list).

Proposed:

- Phase 1: a **Your plan** card with limits and usage bars, showing a warning at 80 %, and "Need more? Contact your host" with the contact the admin sets in Settings (a new setting).
- Later: an **Ask for more** button that sends a request into the admin's Activity, or the host's WHMCS upgrade link when WHMCS is connected. WHMCS `ChangePackage` then applies the Plan.

### F7. Customer leaves (export and close)

Today (evidence):

- The customer can export each website as a cPanel backup file (customer_routes.go:139-143; SiteBackups.tsx with ExportDialog).
- The customer cannot close anything.
- The admin removes the login ("Its websites stay on the server", Customers.tsx:111) and deletes each website separately (WebsitesPage.tsx:374, 400).
- WHMCS Terminate deletes one website (whmcs/README.md:3-11).

Proposed:

- Customer: **Download all my websites** (one export per website, listed together). Later: **Ask to close**.
- Admin: Customer detail > **Close customer**:
  1. Optionally keep a final backup of each website for N days.
  2. Choose which websites to delete (all by default; others can be kept as "No customer").
  3. Remove the sign-in.
  4. Confirm once, by typing the customer's name.
- The result lists each website as done or failed.

---

## 6. Proposals: files, review, effort, phase

"Review" means the change touches the broker, sign-in, permissions, credentials or migration cutover, so under AGENTS.md it goes in its own commit marked "needs human review".

| # | Proposal | Files that change | Review | Effort | Phase |
|---|---|---|---|---|---|
| P1 | Fix the wrong suspend text on Hosting accounts (D7) | web/src/Accounts.tsx:462 | No | S | 1 |
| P2 | Role-aware suspended notices (D8) | web/src/SiteDomains.tsx:242; SiteFiles.tsx:190 | No | S | 1 |
| P3 | One customer-facing name for the admin ("your host"), plus the GLOSSARY entries G1 to G5 | GLOSSARY.md; the strings in 3.1 (CustomerLogin.tsx, WebsiteLayout.tsx, WebsitesPage.tsx, SiteBackups.tsx, SiteFiles.tsx, get-started.ts); operator/principal.go:88; customer_setup.go:28; api/customer_routes.go:282 | Strings in operator/*.go are in the sign-in package, so keep them in their own commit and mark it for review (text only) | S | 1 |
| P4 | Replace "account service", native and operator wording in API errors; put service names under Technical details | api/*.go (websites.go:161-188, accounts.go:54-96, 183, 210, session_spec.go, web_preview.go); operator/sessions.go:106, 143, 182; web/src/lib/*-api.ts (3.3) | sessions.go is sign-in, so that part is reviewed separately | M | 1 |
| P5 | Customers page wording and columns ("Customers", "New customer", "Block sign-in"), and the customer Home title "Your websites" | web/src/Customers.tsx; lib/customers-api.ts:62-66; lib/people.ts; shell/pages.ts:49, 67 | No | S | 1 |
| P6 | Name, email, ID on the customer record; zero websites allowed; one owner per website; migration with duplicates flagged (4.5) | internal/operator/customers.go:50-60, 124-162; customer_admin.go:105, 179-251; api/session_spec.go; web/src/Customers.tsx; lib/customers-api.ts | **Yes** (permissions data, customer records) | M | 1 |
| P7 | Owner on Websites (list column, filter, Details), plus Website ID with Copy | api/websites.go:25-52, 473-509 (join with operator snapshot); web/src/WebsitesPage.tsx; WebsiteLayout.tsx:286 | Reading ownership only: No. If the website list's filtering for customers changes: Yes. | S-M | 1 |
| P8 | "Who is it for?" in New website and Move; assign on success | internal/wizard/input.go:21-31, runner.go, migrate.go; web/src/NewWebsite.tsx; Move* screens; operator (assign call) | **Yes** (grants a customer access) | M | 1 |
| P9 | Customer detail page, with View as, setup link, and View as from a website | web/src/ (new CustomerDetail.tsx); shell/pages.ts; shell/AppShell.tsx:187-191 | No (UI only; it uses existing routes) | M | 1 |
| P10 | Suspend and Resume customer, with a reason and a customer banner | operator/customer_admin.go (new routes); api/customer_routes.go (adminOnly entries); api/websites.go:334-366 reuse; web/src | **Yes** (permissions; optional session ending is sign-in) | M | 1 |
| P11 | Limits editor per website (processes, memory, CPU through the existing /plan route) | web/src (new SiteLimits.tsx, WebsiteLayout.tsx Settings); lib/accounts-api.ts; cmd/panelctl/accounts.go:26, 63-70 | No for UI and CLI (the route is adminOnly already) | S-M | 1 |
| P12 | Disk quota change for an existing website | api/websites.go or accounts.go; hostaccounts/web.go:48-66; possibly a broker operation | **Yes if the broker op changes** (root broker). Not verified whether the existing web-state op takes a new quota. | M | 1 |
| P13 | Customer "Your plan" card (limits and usage) and a host contact setting | WebsiteLayout.tsx:292-293; new settings field; api | No | S-M | 1 |
| P14 | Hosting accounts: a "Not a website" label, and the search and field wording | web/src/Accounts.tsx:385-462; api/accounts.go (add a has-website flag) | No | S | 1 |
| P15 | Wizard step and job wording ("HTTPS", "cron jobs", "move key") | internal/wizard/job.go:124-140; migrate.go:40-50 | No | S | 1 |
| P16 | WHMCS: create or find the Customer by stored ID, assign the website, config options for limits; API tokens allowed on customer routes | integrations/whmcs/sifruno.php:607-695; whmcs/README.md; operator/sessions.go; customer_admin.go:13-17 | **Yes** (credentials and permissions: token scope) | M | 1 (if the reviewer agrees) or later |
| P17 | Close customer (final backup, delete websites, remove sign-in) and Download all | web/src; operator/customer_admin.go:327-354; api/websites.go delete; sitebackups | **Yes** (removes credentials) | M | later (after P6) |
| P18 | Named Plans (plans.json, a Plans page, Change plan, Apply to N) | new package; api; web/src; WHMCS ChangePackage | No for the plan data. Applying a plan uses the existing /plan route (P12 decides quota). | L | later (operator/README.md:120) |
| P19 | Several logins per customer (split the login from the customer) | operator/customers.go, sessions.go, principal.go, viewas.go; api/customer_routes.go | **Yes** (sign-in, permissions) | L | later |
| P20 | WHMCS single sign-on (a one-time sign-in link), UsageUpdate, "Ask for more" request | operator (new credential); sifruno.php; api | **Yes** (credentials and sign-in) | M-L | later |
| P21 | Reseller (wire in accesspolicy) | internal/accesspolicy; operator; api | **Yes** | L | later (Phase 2) |
| P22 | Moves carry the source contact email and limits (prefill the customer, keep the source disk limit) | wizard/migrate.go:801; lib/migration-api.ts:36-49; Move screens | Touches the Move flow but not its cutover step. Mark it for review if any cutover code changes. | M | later |

**Suggested Phase 1 order (inference):**

1. P1, P2, P15 and P5 (wording only, safe).
2. P6, then P7, then P9 (the model itself).
3. P8 and P10.
4. P11, P13 and P14.
5. P12.
6. P16 once the token-scope decision is made.

P3 and P4 can run alongside these. Each is a thin slice that can be shown on the dev VM.

---

## 7. Not checked

- Nothing was run: no dev VM, no browser, no tests. All behaviour comes from reading code and saved proofs, and the screens were not seen running at 195ae50.
- The customer Home finding (docs/proofs/ux-people/transcript.txt:216-217) was not re-run. The code (views.tsx:75-76) says the customer's Home is the Websites list.
- I inferred from customers.go:124-162 that two logins can share a website. No test covers it, and I did not try it.
- Whether the broker's web-state operation can change `QuotaMiB` on an existing account without a new broker op (P12) was not verified.
- Whether operator's JSON reading refuses unknown fields (needed for downgrade safety in 4.5) was not verified.
- WHMCS: the "CPanel/WHM" module page was reached only as a search result (Change Package, Usage Updates, Client Area Link). The module SSO and ChangePackage function docs were not read.
- DirectAdmin details come from its features list only. Enhance details come from its terminology, customers and packages pages. Plesk's behaviour for "log in as" and for suspend was not checked. For CloudPanel only the CLI page was read.
- Effort sizes are estimates. No impact analysis or substrate check was run, because this was a read-only task.
