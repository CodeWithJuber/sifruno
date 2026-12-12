# Hosting control panels compared, for Sifruno's admin and customer UX

Study date: 2026-12-09. Repository read: `/home/user/sifruno`, `origin/main` at **b9780fa** (2026-12-09). The study began on 09babd1 with the UX branches `claude/ux-nav-search` and `claude/ux-customer-admin-flows` (worktree `/home/user/sifruno-uxb`); those were merged into main as PR #72 during the study, and sections 8 to 10 use the merged state. I changed nothing in the repository.

## How to read this

- **[E]** is a documented fact, with a source number. Sources are listed at the end.
- **[3P]** is a fact from a third party, such as a host's knowledge base or a review. It carries less weight than the vendor's own docs.
- **[O]** is someone's opinion, from a forum, Reddit or a review. Opinions are kept apart from facts and are never used as evidence of a feature.
- **[I]** is my own inference or judgement.
- **n.c.** means not confirmed. I did not find a public source, so I left the cell empty rather than fill it from memory.
- The leads the maintainer pasted (three AI-written overviews) are checked in section 4 and section 10. They are treated as claims to verify, not as facts.

Contents:

1. Latest versions
2. The maintainer's angle: licence, stack, mail, UX style and cPanel import
3. Panel by panel
4. Checking the pasted overview against official sources
5. Words: the same thing under different names
6. (a) Cross-panel workflow table
7. (b) Navigation and role patterns that work best
8. Sifruno today: the baseline
9. (c) Gap list by role
10. Blueprint check: the pasted blueprint and the "context-switching shell"
11. What could not be confirmed, and why
12. Sources

---

## 1. Latest versions (as of 2026-12-09)

| Panel | Latest release | Date | Source | Notes |
| --- | --- | --- | --- | --- |
| cPanel & WHM | 138.0.37 (RELEASE tier) | 2026-12-05 | [1] | LTS line: 134.0.86, also 2026-12-05 [2]. Version 138 became available on 2026-09-16 [4]. The release notes mention 139 and a "140 LTS line" [5]. 139 is probably the EDGE tier, but that is n.c. |
| Plesk Obsidian | 18.0.83 | 2026-12-08 | [6] | Adds PHP 8.6, a Node.js deployment wizard, an AI Support Assistant (on by default for retail licences), and "Ask AI" on failed tasks [6]. 18.0.82 Update 6 shipped on the same day [6]. New versions come about every 6 weeks [8]. |
| DirectAdmin | 1.716 | 2026-12-01 | [9] | The 1.717 page says "Released: 2026-12-??" [10]. It is not out yet; a third-party site claims otherwise (n.c.). 1.715 (2026-11-23) added a certificate overview for admins and resellers [11]. |
| CyberPanel | 3.0.22 (build 22) | 2026-12-04, with additions on 2026-12-06 | [12] | 3.0.10 added Automatic Updates and 3.0.11 a Multi-Server Manager add-on [12]. 2.4.8 (2026-05-30) was the navigation overhaul [75]. |
| HestiaCP | 1.10.10 | 2026-11-24 | [13] | Security fixes, PHP 8.6, and optional deletion of a user's backups [13]. |
| aaPanel | 8.0.8 stable; 8.29.0 beta | 2026-11-23; 2026-12-02 | [14], [15] | The beta adds a show/hide toggle for Global Search, security checks on Home, and Docker Compose from Git [15]. |
| Webmin | 2.680 | 2026-11-21 | [16] | 2.681 "(December, 2026)" is in progress [17]. |
| Virtualmin | 8.3.0 | 2026-09-29 | [18], [125] | Fixed bugs in migration from cPanel, DirectAdmin and Plesk [18]. |
| CloudPanel | 2.5.4 | 2026-07-01 | [19] | Node.js 24, MariaDB 12.3, Ubuntu 26.04 [19]. |
| Enhance | 12.29.2 | 2026-12-06 | [20] | 12.29.0 (2026-11-30) reorganised the customer menu into a "PHP" page and an "SSH and cron" page, and imports cPanel backups that use the mdbox mail format [20]. |
| RunCloud | SaaS, no version number | agent packages 2026-12-03 | [22], [23] | Announcements: Web Terminal (agent 2.19.0, Sep 2026) and Docker Stacks beta (Oct 2026) [23]. |
| OpenPanel | 2.0.32 | 2026-12-02 | [24] | 2.0.33 is planned for 2026-12-23 [24]. |
| 1Panel | v2.5.1 | 2026-11-12 | [25], [26] | v2.5.0 (2026-11-11) added management of 1Panel's own MCP service and rebuilt GPU and vLLM management [25]. |

---

## 2. The maintainer's angle

### 2.1 Licence, web stack, native mail and UX style

| Panel | Licence and price model | Web stack | Native mail | UX style and learning curve |
| --- | --- | --- | --- | --- |
| cPanel & WHM | Proprietary. Per server, in tiers by number of accounts [136] [3P]. Prices rise again for 2027 [165] [O]. | Apache; NGINX through EasyApache 4; LiteSpeed through a plugin [136] [3P] | Yes: Email Accounts [S10]. Mail server software n.c. | Two separate apps, WHM for the server and cPanel for the account. cPanel has an icon-group page (Jupiter) and a new hub-based theme (Meridian) [28] [32]. Well known to end users [166] [O]. |
| Plesk Obsidian | Proprietary [6] | n.c. in this study | Yes: Mail section [44] | One app with two admin views: Service Provider and Power User [42]. "Websites & Domains" cards [44]. Called "the most polished" [161] [O]. |
| DirectAdmin | Proprietary [9] | n.c. | Yes. Mailman lists are not converted on import [68] | One login with three access levels. The Evolution skin has four layouts, Icons Grid among them [61]. |
| CyberPanel | Free core. WordPress Manager and other add-ons cost $59 a year [88]. Licence n.c. | OpenLiteSpeed [88] | Yes: Email hub [76]. Mail server software n.c. | Flat sidebar of hubs, Ctrl/⌘-K palette, a workspace per site [75] [76]. "Rough edges" [161] [O]. |
| HestiaCP | Free and open source [99]. Exact licence n.c. in this study. | Apache2 and NGINX with PHP-FPM. PHP 5.6 to 8.5, 8.5 by default [99]. DNS: BIND [99] | Yes: POP/IMAP/SMTP, ClamAV, SpamAssassin, Roundcube [99] | Top tabs (USER, WEB, DNS, MAIL, DB, CRON, BACKUP) [101] [3P]. Lists with icons that appear on hover [91]. Some call it simple, others complicated [162] [O]. |
| aaPanel | Free edition plus Pro. Sub-accounts need Pro, up to 30 [110] | Nginx, Apache or OpenLiteSpeed [104] | Mail Server app from the App Store [107] | Server-centric sidebar, pop-up forms, an App Store [104]. "From China, some don't like it" [160] [O]. |
| Webmin / Virtualmin | GPL and Professional. Resellers need Pro [115] [122] | Apache. Nginx as a plugin [123] | Yes: Mail/FTP users [116] | Two-pane layout with a Webmin/Virtualmin switch and a domain list [115]. "Steeper learning curve" [167] (written by a vendor, low weight). |
| CloudPanel | Free [178] | NGINX [128] | None listed among its features [128] [I]; "no email" [161] [O] | A simple site list, a separate Admin Area, and per-site settings [126] [128] |
| Enhance | Commercial, paid per website per month [136] [3P] | LiteSpeed, OpenLiteSpeed, Apache or NGINX [136] [3P]. OpenLiteSpeed and Nginx appear in the release notes [20] | Yes: an email server role running Postfix [20] | Customers, then websites. Impersonation shows a banner [134] [3P]. Reported as intuitive [162] [O] and also criticised [162] [O]. |
| RunCloud | SaaS subscription (price n.c.) | NGINX, NGINX + Apache hybrid, or OpenLiteSpeed [140] [145] | None found (n.c.) | A cloud dashboard that manages servers through an agent [22] [139] |
| OpenPanel | Community edition free (3 users, 50 websites). Enterprise €14.95 per server per month [148] | Chosen per user: Nginx, Apache, OpenResty, LiteSpeed or OpenLiteSpeed, optionally behind Varnish [151] [152] | Enterprise edition only [148] | Separate OpenAdmin (admin) and OpenPanel (user) panels, plus `opencli` [149] |
| 1Panel | Community, Professional and Enterprise editions [155]. Licence n.c. | OpenResty and containerised runtimes [153] [156] | None found (n.c.) | A server and DevOps panel with an App Store, containers and AI models [25] |

### 2.2 How each panel's cPanel import answers three questions

The questions: how many accounts move at once, whether local email moves, and whether you need root SSH on the old server.

| Panel | How many accounts | Local email | Root SSH on the old server | How it reports what it could not carry |
| --- | --- | --- | --- | --- |
| cPanel (Transfer Tool) | Many accounts, plus packages and configuration [36] | Moved: mailbox data [36] | Needed: root, or sudo/su. Without root, use "Transfer or Restore a cPanel Account" [36] | The doc says to "manually configure what isn't automatically transferred"; how results are reported is n.c. [36] |
| Plesk Migrator | Many: chosen by subscription, customer, reseller or plan [49] | Moved [48] | Needed: a root login or an SSH key [49]. Without root, use Website Migration and Import Mail [50] | A pre-migration check report, then a status per subscription (success, with errors, failed) with [Details] [49] |
| DirectAdmin (cPanel Import) | Up to 20 at once [67] | Moved, but Mailman lists are not converted [68] | Needed: root SSH credentials [66] | "WARNING!" lines in the script output, for example for database user renames [68] |
| CyberPanel | Every `.tar.gz` in a folder, by CLI only [80] | Moved, with passwords [81] | Not needed: you copy the backups over [I] | A log to search with `grep Failed`. DKIM records are skipped with a log line [80] [81] |
| HestiaCP (`v-import-cpanel`) | One backup per run, CLI only [94] | Moved. Password hashes come from cPanel's shadow file. Users report passwords failing until reset [94] [95] | Not needed: you copy the backup [I] | Terminal output. The script's own header warns that certificates and DKIM are not imported [94] |
| aaPanel (Other Panel Migrate) | Choose accounts from a list [109] | n.c. | The source's "SSH credentials". Whether root is required is n.c. [109] | A migration checklist before it starts [109]. The report format is n.c. |
| Virtualmin (Migrate Virtual Server) | One domain per backup file [118] | Moved: mailboxes and aliases [119] | Not needed: you upload a cPanel backup [120] | Step-by-step progress lines, for example ".. failed", in the migration output [119] |
| CloudPanel | No cPanel import. It has a best-practice guide for PHP sites [126] | n/a | n/a | n/a |
| Enhance | One account per upload (under 10 GB) [132] [137]. "Mass migration" streams hundreds using root credentials [133] | Moved, with passwords. Catch-alls, autoresponders, calendars and contacts are not [137] [3P] | Upload: not needed. Mass migration: needed [133] | Conflicts that block the import are shown in red before it starts. A fixed list of what is not imported [135] [3P] |
| RunCloud | None. WordPress sites move through a plugin such as Migrate Guru [140] | No | n/a | n/a |
| OpenPanel | One backup per import, Enterprise edition only [146] | n.c. | Not needed: you upload or pick a backup [146] | "The import log lists anything the importer couldn't bring over" [146] |
| 1Panel | None found (n.c.) | n/a | n/a | n/a |
| **Sifruno today** | One website at a time; moves run one after another [S10 admin.md] | Not moved: "Mail and DNS stay on the old server" [S4] | Root SSH or the WHM login; or a cPanel backup file; or SSH to another Linux server [S7] | A "Not carried" list, each item with a plain reason and the line or file it came from [S7] |

---
## 3. Panel by panel

Each panel has five parts: **Roles**, **Navigation**, **Workflows**, **Words** and **UX opinion**. A workflow that is not listed was not confirmed. Section 6 gathers them all in one table.

### 3.1 cPanel & WHM (the baseline)

**Roles.**
- WHM serves root and resellers. cPanel serves the account (the end user) [33] [32].
- **How you know which one you are in:** they are separate apps with separate interfaces, and cPanel's General Information shows "Current User" [32].
- **Entering a customer's view:** in WHM's List Accounts, the cPanel logo in each row logs you in to that user's cPanel. Tweak Settings can turn this off [35].
- **Getting back:** how you return to WHM is not described (n.c.).
- **Switching accounts in cPanel:** resellers and root can switch accounts from General Information [32].

**Navigation.**
- **WHM menus:** a side menu of collapsed categories: Account Functions, Account Information, Backup, DNS Functions, Email, Packages, Resellers, Security Center, Server Configuration, Software, SSL/TLS, System Health, Transfers and more [34].
- **WHM menu tools:** Expand/Collapse, a filter box that narrows the tools, and Favorites [33].
- **WHM search:** the top-bar search finds features *and* cPanel accounts, by username or primary domain. The "/" key opens it and results are ranked [33].
- **WHM header:** shows the cPanel version. Clicking it opens "Upgrade to Latest Version" [33].
- **WHM Home:** Important next steps, Favorites, Statistics, Server Monitoring and Tools [33].
- **cPanel (Jupiter):**
  - A navigation-bar search with the "/" shortcut, and a Tools page of feature groups you can reorder [32].
  - General Information shows Primary Domain with its SSL status, Shared IP, Home Directory, Last Login IP and Theme [32].
  - Statistics warn at 80% and offer Upgrade buttons [32].
- **cPanel (Meridian, new in v138, opt-in):**
  - Six hubs: Websites & Apps, Email, Files, Databases, Security and Performance [27] [28].
  - The Dashboard shows "Action Required" (with "Fix It"), "Suggested Next Actions", Resource Usage and Account Overview [28].
  - The header search opens a command palette with ⌘/Ctrl-K or "/" [28]. It finds actions as well as pages: typing "backup" offers "Create Backup" [41] [3P].
  - Each website has its own page with tabs: Overview, SSL, Email, DNS, Files, Backups, Aliases, Settings [41] [3P].
  - The admin chooses the theme per package in WHM. Accounts created on Meridian cannot switch to Jupiter themselves [29].

**Workflows.**
- **Create an account:**
  - WHM "Create a New Account" is one form: Domain, Username, Password, Email, Choose a Package [169].
  - Packages give an account its plan and limits.
  - Meridian's Guided Setup offers Sitejet, WordPress, Nova, Node.js and Custom Code, with "Move an Existing Website" and "Expert Mode" as other ways in [27] [30].
- **Suspend:** "Manage Account Suspension" has a reason box and can stop resellers from unsuspending [170].
- **Change an account:** List Accounts has per-row Change Password, Change Contact Email, Change Quota, Change Plan, Suspend/Unsuspend and Modify Account. It filters by Suspended and searches by Username, Domain, Owner, Package or IP [35].
- **Migration:** see section 2.2 [36]. Live Transfer updates A, NS and MX records and suspends the source [36].
- **Customer tools:** File Manager, Email Accounts, Zone Editor, SSL/TLS Status (AutoSSL), MultiPHP Manager and MultiPHP INI Editor, Cron Jobs, Backup, File and Directory Restoration, Errors, and WP Toolkit. These are the cPanel docs cited in Sifruno's own audit [S10 customer.md].
- **Updating the panel:**
  - "Upgrade to Latest Version", then "Click to Upgrade", or `/scripts/upcp` [37] [174].
  - Update Preferences sets the tier (LTS, STABLE, RELEASE, CURRENT, EDGE), daily automatic updates and hourly security updates. Errors are emailed [38].
- **Security:**
  - CSF is now packaged by WebPros as `cpanel-csf` and needs firewalld removed [39] [175].
  - ImunifyAV is installed free [40]. ClamAV is available [176].
  - 2FA is available [S10].
- **Notices:** Contact Manager sends notices (account changes, backup failures, disk warnings, expiring SSL, cPHulk, service failures) by email, Slack, Pushbullet or URL [171].

**Words.** Account, Package, Reseller, Addon Domain, Subdomain, Parked/Alias, AutoSSL, Zone Editor, MultiPHP, Transfer Tool, WP Toolkit.

**UX opinion [O].**
- **Jupiter:**
  - "The user must scroll, and scroll, and scroll… there is a search field at the top, but it doesn't work" (2022) [163].
  - "cPanel can be used by a toddler, whereas DA and other stuff a bit pokey", but "Jupiter theme looks dogshit" [166].
- **Meridian:** a host's review finds it "more user-friendly and faster than Jupiter" for email, domains and SSL. But WP Toolkit, Backup & Restore, Cron jobs, Select PHP Version and Terminal still need the classic theme [41] [3P].
- **Price:** complaints about price rises [164] [165], and a rumour that third-party plugins may not be supported in the new UI [165].

### 3.2 Plesk Obsidian

**Roles.**
- Three panels: Server Administration, Reseller and Customer [42].
- The admin can use the Service Provider view (customers, subscriptions, plans) or the Power User view (no customers or plans). Switch with "Change View" or in Interface Management [42] [43].
- **Entering a customer's view:** Customers › "Log In as Customer" [46].
- **Getting back:** a reseller session returns with "Back to Administrator" [47].
- 18.0.82 warns that the AI chat stays visible while impersonating [7].

**Navigation.**
- **Customer Panel sections:** Websites & Domains, Mail, Applications, Files, Databases, Statistics, Users, Account. Docker and WordPress appear when installed [44].
- **Customer Panel search and scope:** a Search field finds "domains, extensions, options and more". A subscription selector at the top scopes the panel [44].
- **Reseller sections:** Home, Customers, Domains, Subscriptions, Service Plans, Tools & Utilities, WordPress, Profile [45].
- **Each domain** gets a card with "Hosting & DNS" and "Dashboard" tabs [58].

**Workflows.**
- **Accounts:** "Add a Customer" can create a subscription with a service plan on the same form [S10 admin.md].
- **Customer tools:**
  - Scheduled Tasks [56].
  - Backup Manager, with backup and restore at customer level and error details per task [57].
  - DNS Settings, PHP Settings and "Configuring PHP for Virtual Directories" (per folder) [59].
  - Log Browser, Web Statistics, SSL It! and Let's Encrypt [59].
- **Migration:** Extensions › Plesk Migrator › Start a New Migration, then:
  1. Prepare Migration.
  2. Choose what to move.
  3. Read the pre-check report.
  4. Migrate.
  5. Check the status per subscription and Re-sync if needed.
  6. Finish migration [49].
  - It does not carry customers without domains or service settings, and you cannot pick single domains [48].
- **Updates:**
  - Automatic by default and checked daily. Shown on Home under "System Overview" and in notifications [51].
  - Tools & Settings › Updates, or `plesk installer`, and email notices [51].
- **Security:**
  - MFA extension [52].
  - A built-in brute-force limit and Fail2Ban "IP Address Banning" [53].
  - Firewall extension [54].
  - The Imunify extension replaces ImunifyAV, and the Google Authenticator extension is removed [55].
- **AI:** 18.0.83 turns the AI Support Assistant on by default for retail licences, and adds "Ask AI" to failed tasks and toasts [6].

**Words.** Subscription (what cPanel calls an account), Service Plan (Package), Customer, Reseller, Websites & Domains, Scheduled Tasks (Cron), Power User view.

**UX opinion [O].** "The most polished… also the priciest" [161].

### 3.3 DirectAdmin

**Roles.**
- Admin, Reseller and User. One account can exist at all three levels, switched with a dropdown at the top of Evolution [60].
- Since 1.673, each access level can have its own theme colour (a visual role cue). "Login as" shows a black impersonation header, and one domain selector sits next to the breadcrumbs [62].
- **Entering a customer's view:** Show All Users › user › "Login as" [65] [3P].

**Navigation.**
- **Evolution layouts:** Standard, Sidebar, Icons Grid and Refreshed. Admins can recolour it, reshape menus, and forbid layout changes [61].
- **Icons Grid:** has a "Merge Access Levels" option [64] [3P forum].
- **Search:** since 1.670, a backend search for users and domains, with a search bar on the dashboard in every layout [63].

**Workflows.**
- **Backups:** at three levels: Admin Backup/Transfer, Manage User Backups, and Site Backup [74].
- **cPanel import:** see section 2.2 [66] [67] [68]. The restore progress shows a "cpmove-to-DA conversion" phase [69].
- **Coming in 1.717:** a column chooser on the Users page with a Package column, and a PHP column on PHP Settings [10].
- **Updates:**
  - Channels current, stable and alpha, with autoupdate on.
  - The "Licensing / Updates" section has an "Update DirectAdmin" button. The command is `da update` [70].
- **Security:** Brute Force Monitor with CSF [71], Two-Step Authentication with scratch codes [72], ModSecurity and ClamAV [73].

**Words.** User, Reseller, Admin ("access levels"), User Package, Domain Setup (n.c.), CustomBuild (stack builder).

**UX opinion [O].**
- "Closest to 'cPanel but cheaper'… boring in the good way" [161].
- "Constant changes to the appearance and icons, which annoy users" [164].
- "The same bricky panel since ages" [164].

### 3.4 CyberPanel

**Roles.**
- Administrator, Reseller and Website owner/user. Items a role cannot use are hidden, and ACLs live under Users & Plans [76].
- **Entering a customer's view:** none was found. Users have asked for "Login as User" since 2018 [89].

**Navigation (since 2.4.8).**
- **Menu:**
  - The nested sidebar became a flat list: HOSTING (Dashboard, Websites, WordPress, Email, Databases & FTP, Backups, Build Services), ACCOUNT (Users & Plans), ADMINISTRATION (Server, Security, Settings; admins only) and HELP. Its words: "no more accordions" [75] [76].
  - Hubs show tiles filtered by permission [76].
- **Search:** a Ctrl/⌘-K palette, filtered to what the account can open. Since 2.4.7 there is also a quick filter in the sidebar [75].
- **Home:** an action-first dashboard with Quick Actions (Create Website, Deploy WordPress, Add Email, Back Up), a getting-started checklist, and an Activity board for admins [76].
- **Per site:** a Site Workspace with tabs Files, SSL, DNS, Email, Databases, Backups and Advanced [76]. The KB's Website Home lists Overview, Files, SSL & Domains, DNS, Email, Databases, Backups, and Advanced (Git Deployment, Staging, Web Server Config, Modify Website, Suspend Website, Delete Website) [77].

**Workflows.**
- **Create Website:** one form with Package, Owner, Domain, Email and PHP, plus SSL, DKIM, open_basedir and Create Mail Domain checkboxes [78] [3P] [79].
- **Backups:** One-Click, Incremental, Schedule, Destinations and Restore [84].
- **cPanel import:** CLI only, see section 2.2 [80] [81]. JetBackup files are not supported [82].
- **Updates:**
  - Version Management offers "Upgrade CyberPanel to selected branch", shows progress and rolls back on failure [83].
  - The Automatic Updates card (3.0.10+) offers "Do nothing", "Tell me by e-mail" or "Install it automatically" [83] [12].
- **2FA:** in Modify User [85]. The Security hub has AI Scanner, Firewall, Secure SSH, ModSecurity and Imunify [76] [86].
- **WordPress Manager (paid add-on):** LSCache, staging, plugin and theme updates, backups, and WP Login [87] [88].

**Words.** Website, Package, ACL, Users & Plans, Hubs, Site Workspace, Build Services.

**UX opinion [O].**
- "Fantastic price (zero)… but the UI has rough edges and the occasional upgrade adventure" [161].
- "Cyberpanel is a joke, not even fit for hobbyist" [160].
- **Documented fact, not opinion:** in October 2024 about 22,000 instances were mass-exploited through unauthenticated RCE flaws and hit by ransomware [90].

### 3.5 HestiaCP

**Roles.**
- An administrator and users. A user's Role dropdown can make them an Administrator. Users can be blocked from the panel [91].
- **Entering a customer's view:** in Users, hover over the user, then click the "login as" icon. "You are now logged in as the user" [91].
- **Getting back:** how you return is n.c.

**Navigation.**
- **Tabs:** USER, WEB, DNS, MAIL, DB, CRON and BACKUP [101] [3P]. The official docs say "navigate to the Users tab" and the "Web" tab [91] [93].
- **Top right:** a Server icon (server settings), the user button (account) and a notification bell [96] [97] [102].
- **Search:** a search results page exists in the source tree (`list_search.php`) [100] [3P]. Where the field sits is n.c.

**Workflows.**
- **Users and packages:** Add User, then choose a Package. Packages set quota, bandwidth, web domains, aliases, DNS and mail limits, databases, cron jobs and shell [91] [92].
- **Add Web Domain:**
  - Enter the domain and tick DNS zone and mail [93].
  - SSL is set later, by editing the domain: Enable SSL, then Let's Encrypt, then optional HTTPS redirect and HSTS [93].
  - The PHP version is picked by "backend template" [93].
  - Quick Install App is inside the domain's edit page [93].
  - Logs and suspend are icons that appear on hover [93].
- **Firewall:** Server › Firewall › Add Rule, plus IPset blacklists and whitelists [96].
- **Account:** 2FA, IP allowlist, security logs and login history [97].
- **Updates:**
  - Automatic updates are on by default, managed in Server Settings › Updates, or with apt [99].
  - After an update, the admin gets a panel notice, "Upgrade complete" [103].
- **cPanel import:** see section 2.2 [94].
- **CLI:** every function has a `v-*` command, including `v-search-object` [98].

**Words.** User, Package, Web Domain, Mail Domain, Backend Template, Proxy Template, Quick Install App.

**UX opinion [O].**
- "Simple to use… quite simple to understand how to fix things", against "I still wouldn't use it due to the complicated interface" [162].
- Users cannot see their own CPU and RAM use in the GUI [158].

### 3.6 aaPanel

**Roles.**
- One admin. Pro can add "Sub aaPanel" accounts (up to 30), each with its own panel and resource package [107] [110].
- The "aaPanel user Manager" plugin adds panel users with menu permissions [112].
- **Entering a customer's view:** click the username, or "Login Sub aaPanel" [107].

**Navigation.**
- A left sidebar of sections: Website, FTP, Database, Docker, App Store, Security, Settings and more [104] [111].
- The 8.29 beta adds a show/hide toggle for **Global Search** [15].
- The Sub aaPanel menu: Overview, Website, WP Toolkit, FTP, Database, Mail Server, File, PHP, Cron [113].
- On first login, aaPanel prompts you to install a LNMP or LAMP stack [106] [3P].

**Workflows.**
- **Add site:** Domain, Website Path, FTP (optional), Database (optional), PHP version, category, and "Apply for SSL". Batch create takes one line per site [104].
- **Site settings ("Conf"):** Domain Manager, Subdirectory binding, Site directory (open_basedir through `.user.ini`), Limit access, Traffic control, URL rewrite, Config file, SSL, PHP version, Composer, Redirect, Reverse proxy, Hotlink protection, and Logs with a log security analysis [104].
- **Migration:** Settings › Migrate offers Backup Restore, aaPanel Migrate (to another server) and "Other Panel Migrate". The last supports cPanel only: you enter the source's SSH credentials, choose accounts, then confirm a checklist [109].
- **Updates:** an "Update" or "Fix" button at the upper right of Home, or `bt 16` [108].
- **Security:**
  - A page with a security score, Firewall, Fail2ban SSH protection and a free website scan (webshells, file leaks, weak passwords) [111].
  - Nginx and Apache WAF are paid [112].
  - Google Authenticator 2FA [109].

**Words.** Site, Sub aaPanel, Resource Package, App Store, WP Toolkit, "Conf".

**UX opinion [O].**
- "aapanel is good. however it's from China, i know someone don't like it" [160].
- **Documented fact:** CVE-2026-113507, an IP-restriction bypass up to 8.25.0, now fixed [114].

### 3.7 Webmin with Virtualmin

**Roles.**
- Master administrator, Reseller (Pro only), Virtual server owner, and Mail/FTP users [116].
- **How you know which one you are in:** only the master admin sees the Webmin/Virtualmin switch at the top of the left menu. Domain owners see the Virtualmin side only [123].
- **Entering a customer's view:** "Manage Virtual Server ⇾ Switch To Server's Admin". The FAQ says there is no way back: "for security reasons" you must log in again [117].
- **Also:** a `create-login-link` API command logs in as a domain owner [121].

**Navigation.**
- A left menu and a right content pane. Under the Virtualmin tab, a list of domains at the top of the menu chooses which virtual server the menu acts on.
- The menu's search bar divides it: items for the chosen server are above it, server-wide settings (Account Plans, Server Templates, Migration, Backup and Restore) below [115].

**Workflows.**
- **Accounts:** create a virtual server (top-level), with sub-servers and aliases under it. Account plans and server templates set its defaults [115] [116].
- **Backups:** per domain, and they can move domains between Virtualmin servers [124].
- **Migration:** "Migrate Virtual Server" takes a backup file from cPanel, Plesk or DirectAdmin, one domain per file [117] [118] [120].
- **8.0.0:** phpMyAdmin integration, and a row that shows when and why a domain was disabled [125].

**Words.**
- Virtual Server (what cPanel calls an account or domain), Sub-server (roughly an addon domain), Alias (parked domain), Account Plan, Server Template [117].
- The FAQ itself maps cPanel's words to Virtualmin's [117].

**UX opinion [O].**
- "Little credit is given to Virtualmin" [160].
- "Steeper learning curve for newcomers" [167], from a vendor's comparison.

### 3.8 CloudPanel

**Roles.**
- Admin (full access), Site Manager (all sites, no Admin Area) and User (only the sites assigned) [127].
- **Entering a customer's view:** none found. Access is by assigned sites instead [127].

**Navigation.**
- Two areas: the site area, and an **Admin Area** for Users, Events (an audit log), Security (firewall rules, Basic Auth), Cloud features for backups, and a custom domain for the panel [128].
- Each site has Site Settings, Vhost, Databases, Let's Encrypt, SSH/FTP, File Manager, Cron Jobs, Logs and security (IP and bot blocking, Basic Auth, Cloudflare-only traffic) [128].

**Workflows.**
- **Add Site:** choose WordPress, PHP, Node.js, Static HTML, Python or Reverse Proxy. Each site has its own SSH "Site User" [126].
- **PHP Settings:** version, memory_limit, max_execution_time, upload_max_filesize, and "Additional Configuration Directives" [130].
- **Remote backups:** to S3, Wasabi, DO Spaces, Dropbox, Google Drive, SFTP or rclone [19].
- **CLI:** `clpctl` covers sites, databases, certificates, users and Basic Auth [129].
- **Updates:** n.c.

**Words.** Site, Site User, Site Manager, Vhost, Admin Area.

**UX opinion [O].**
- "Simple, minimal and easy to use" [159].
- "Nginx only" [160]. "Great for PHP/NVMe stacks, no email" [161].

### 3.9 Enhance

**Roles.**
- An admin (in a host's words, the "Primary Panel"), customers, and users inside a customer [134] [3P].
- **Entering a customer's view:** "Impersonate". A yellow banner confirms you are inside the customer's account, and "Return to Admin" sits at the top right [134] [3P].

**Navigation.** The customer menu: Websites, Emails, Logs, Packages, Users, Integrations [134] [3P]. 12.29.0 added a standalone "PHP" page and an "SSH and cron" page [20].

**Workflows.**
- **New customer:** three steps (customer, package, website). The host calls this "more flexible" than WHM's single form [134] [3P].
- **Import:** Websites › Website importer › New import › cPanel › upload › review conflicts › Import [132] [137].
- **One control panel over many servers:** servers take roles (application, database, email, backup, DNS) [136] [3P]. The release notes mention "website role transfer" and server roles [20].
- **Customer pages:** historic resource use per website (12.28.0) [20].

**Words.** Customer, Organisation, Package, Website, Mapped domain, Impersonate, Server role.

**UX opinion [O].**
- "Very intuitive… it wouldn't surprise me if it takes over" against "TOSSING customer features like proper cron editing… the containerization is a disaster" [162].
- Heavy disk I/O from `du` checks [159].
- Paying per account is praised [157].

### 3.10 RunCloud

**Roles.** A team on the SaaS side (details n.c.). Each web application runs under a system user [139].

**Navigation.** In the cloud dashboard, choose a server › Web Application › "Deploy New Web App" [139].

**Workflows.**
- **New web app:** One-Click (WordPress, phpMyAdmin), Script Installer, Git Repository or Empty Web App. Then name, system user, domain (or a test domain), SSL with AutoSSL, database, backup and PHP version [139].
- **Git:** deploys through GitHub, GitLab or Bitbucket, with auto-deploy and atomic deployment [141].
- **The web server stack is fixed per server:** to switch between NGINX and OpenLiteSpeed you need a new server [142].
- **Backups:** to S3, Google Drive, B2, DO Spaces or SFTP [143].
- **Moving in:** WordPress only, through plugins [140].

**Words.** Web Application, System User, Stack (native NGINX, hybrid, OLS), RunCloud Hub.

**UX opinion.** None gathered (n.c.).

### 3.11 OpenPanel

**Roles.**
- Admins and resellers in OpenAdmin. Users in OpenPanel. "OpenPanel has a single user role named User" [147].
- **Entering a customer's view:** "Log in as user" on the user's page, or the "Impersonate" button. `opencli user-login` makes a login link [147] [151].

**Navigation.**
- OpenAdmin: Users, Hosting plans, Import from cPanel, Firewall, WAF, Notifications, Multi-server.
- OpenPanel (user): Domains and DNS, WordPress, Email, MySQL, PHP versions, File manager, Cron jobs, Backups [149].

**Workflows.**
- **Create user:** account, package, then server options (web server, database type, owning reseller) [147].
- **Containers:** every user runs rootless Podman with a `docker-compose.yml` and limits [150].
- **Import Account:** takes cPanel, CyberPanel, DirectAdmin or OpenPanel backups (Enterprise) [146].
- **Updates:** automatic, or `opencli update --force` [24].
- **Malware scanning:** real time, coming in 2.0.33 [24].

**Words.** OpenAdmin, OpenPanel, Plan, opencli, Impersonate.

**UX opinion.** None gathered beyond a passing mention [159] (n.c.).

### 3.12 1Panel

**Roles.**
- A server administrator. The Enterprise edition has permissions to view and manage websites [155].
- There are no hosting customers or reseller accounts (n.c.; none found).

**Navigation.** A left menu that includes App Store, Websites, Containers, Models and Agents, MCP, Cron, Firewall and Multi-Node [25] [156].

**Workflows.**
- **Create Website:** One-click deployment (from an App Store app), Runtime (PHP, Java, Node.js, Go, Python, .NET), Reverse proxy, Static, Sub-website, or a TCP/UDP proxy. "Create FTP" and "Create Database" are on the same form [153] [155].
- **Per-site settings:** domains, directory, HTTPS, rewrite, PHP runtime switch and more [154].
- **App store:** a one-click deployment proxies to the app's local port (`127.0.0.1:<port>`), according to the source code [179]. Whether container ports are also published is n.c.

**Words.** Website, Runtime, App Store, Node, Agents, MCP.

**UX opinion [O].** "Dont really know about 'shared hosting friendly', but overall this is a good panel" [160].

---
## 4. Checking the pasted overview against official sources

The maintainer pasted a third-party overview (and later one on OpenPanel and 1Panel). Each claim was checked against the vendor's docs. "Disagrees" means the official docs say something else.

| Panel | Claim in the paste | Verdict | What the sources say |
| --- | --- | --- | --- |
| HestiaCP | Horizontal top tabs: WEB, DNS, MAIL, DB | Confirmed | The docs say "Users tab" and "Web tab" [91] [93]. Guides list USER, WEB, DNS, MAIL, DB, CRON, BACKUP [101] [3P]. |
| HestiaCP | The admin adds a user with a package | Confirmed | [91] [92] |
| HestiaCP | "Log in as [user]" from the user list | Confirmed | Hover over the user, then the login-as icon [91]. |
| HestiaCP | Add Web Domain has DNS, Mail and **SSL** checkboxes | **Partly disagrees** | Add has DNS and mail only. SSL is turned on later, by editing the domain [93]. |
| HestiaCP | Quick Install App is inside the domain's settings | Confirmed | Edit the domain, then "Quick install App" [93]. |
| CyberPanel | Sidebar **accordion** and an icon-grid dashboard | **Disagrees** | Since 2.4.8 the navigation is flat and object-based ("no more accordions"), with hubs and a ⌘K palette [75] [76]. |
| CyberPanel | Packages; Create Website is one form (domain, owner, PHP, SSL, DKIM, open_basedir) | Confirmed | [76] [78] [3P] [79] |
| CyberPanel | List Websites › Manage opens a per-site card (vhost, Git, SSL, WordPress with LSCache) | Partly | Manage opens Website Home with tabs. Git and Web Server Config are under Advanced [77]. WordPress and LSCache live in WordPress Manager, a paid add-on [87] [88]. |
| aaPanel | A stack-install popup on first login | Third-party only | A host's guide says aaPanel prompts for LNMP or LAMP on first login [106] [3P]. Official docs: n.c. |
| aaPanel | An App Store for Redis, Memcached, mail and PM2 | Partly | The App Store and the Mail Server app are confirmed [104] [107]. Redis, Memcached and PM2 are n.c. |
| aaPanel | Add Site creates FTP and a database in the same popup | Confirmed | [104] |
| aaPanel | A site's settings hold SSL, rewrite, reverse proxy, PHP version and config | Confirmed | [104] |
| Virtualmin | A sidebar toggle between Virtualmin and Webmin | Confirmed, for the master admin only | Domain owners do not see it [115] [123]. |
| Virtualmin | Create Virtual Server | Confirmed | [116] |
| Virtualmin | A domain selector at the top left scopes the sidebar | Confirmed | A list of domains at the top of the menu [115]. |
| CloudPanel | An Admin Area separate from the site dashboard | Confirmed | [127] [128] |
| CloudPanel | + Add Site asks for the type first (WordPress, PHP, Node.js, Python, Reverse Proxy) | Confirmed | Also Static HTML, which the paste leaves out [126]. |
| CloudPanel | Per-site horizontal tabs | Partly | The sections are confirmed [128]. Their layout is n.c. |
| CloudPanel | No local email | Not contradicted | No mail feature is listed [128] [I]. A forum says so too [161] [O]. |
| DirectAdmin | Evolution, with a cPanel-style icon-grid option | Confirmed | [61] |
| DirectAdmin | One login with an Admin/Reseller/User switcher at the top right | Partly | The switcher is confirmed, "at the top" [60]. That it sits at the right is n.c. |
| DirectAdmin | A domain dropdown at user level | Confirmed | One domain selector next to the breadcrumbs (1.673) [62]. |
| DirectAdmin | CustomBuild UI | n.c. | CustomBuild exists and sends update emails [70]. Its UI is n.c. |
| Plesk | Power User view versus Service Provider view | Confirmed | [42] [43] |
| Plesk | Websites & Domains cards | Confirmed | [44] [58] |
| Plesk | WordPress Toolkit across many sites | n.c. in this study | A WordPress menu appears when it is installed [44]. |
| Plesk | Plesk Migrator for cPanel | Confirmed | [48] [49] |
| Enhance | One control panel over many servers, with server roles | Confirmed | [20] [136] [3P] |
| Enhance | Organisations and packages | Confirmed | Packages [134] [3P]. "Organisation name" in the customer docs, as cited in [S10]. |
| Enhance | Add Website, or import a cpmove backup and choose the server | Partly | The import is confirmed [132]. Choosing the server is n.c. |
| RunCloud | A SaaS dashboard with an agent on the VPS | Confirmed | [22] [139] |
| RunCloud | Web Applications › Create New, each under its own system user | Confirmed | The button is "Deploy New Web App". A system user is chosen or created [139]. |
| RunCloud | Git deploys | Confirmed | [141] |
| RunCloud | No panel port on the server | n.c. | |
| OpenPanel | Rootless Podman or Docker per user | Confirmed, as Podman | Rootless Podman per user. The folder is still named `docker-data` for older installs [150]. |
| OpenPanel | opencli has a command for each UI action | Confirmed | "Anything you can click in OpenAdmin, you can also run from the terminal with opencli" [148]. |
| OpenPanel | cPanel import | Confirmed, Enterprise only | [146] |
| 1Panel | Written in Go and Vue | Go confirmed, Vue n.c. | The agent code is Go [179]. |
| 1Panel | App store, Docker/compose UI, AI/LLM app hosting | Confirmed | App Store [156]. Compose, containers, Models, vLLM, Ollama and Agents [25]. |
| 1Panel | Its own network, so container ports are not public | n.c. | Websites proxy to `127.0.0.1:<port>` in the code. Whether ports are published is n.c. |

---

## 5. Words: the same thing under different names

| What it is | cPanel/WHM | Plesk | DirectAdmin | Virtualmin | Others | Sifruno (today, and proposed) |
| --- | --- | --- | --- | --- | --- | --- |
| The unit a customer buys | Account | Subscription | User | Virtual server | Enhance: Website under a Customer. CloudPanel: Site. aaPanel: Sub account | Hosting account (1:1 with a website). The proposal says "Website" [S10] |
| A set of limits | Package | Service Plan | User Package | Account Plan or Template | HestiaCP: Package. aaPanel: Resource Package. OpenPanel: Plan | "Plan" in the broker (`SetPlan`) [S4]. No UI name yet |
| The person who pays | (contact email on the account) | Customer | User | Virtual server owner | Enhance: Customer or Organisation | Customer login (a username only) [S3] |
| Entering a customer's view | Log in to cPanel (logo per row) | Log In as Customer | Login as | Switch To Server's Admin | HestiaCP: login as. Enhance: Impersonate. OpenPanel: Impersonate. aaPanel: Login Sub aaPanel | View as customer [S3] |
| Another domain on the same site | Alias (Parked) | Domain alias | Domain pointer | Alias | Enhance: Mapped domain | Other domains [S1] |
| A second site in the same account | Addon domain | Additional domain | Additional domain (n.c.) | Sub-server | 1Panel: Sub-website | Not offered to customers [S10] |
| Scheduled commands | Cron Jobs | Scheduled Tasks | Cron Jobs (n.c.) | Scheduled Cron Jobs (n.c.) | Enhance: SSH and cron | Cron jobs [S1] |
| Automatic certificates | AutoSSL | SSL It! / Let's Encrypt | Let's Encrypt (n.c.) | Let's Encrypt (n.c.) | RunCloud: AutoSSL | Let's Encrypt [S1] |
| Move from another panel | Transfer Tool | Plesk Migrator | cPanel Import | Migrate Virtual Server | Enhance: Website importer. aaPanel: Other Panel Migrate | Move a website here [S9] |
| The admin side of the panel | WHM | Server Administration Panel | Admin level | Webmin + Virtualmin (master admin) | CloudPanel: Admin Area. OpenPanel: OpenAdmin. Enhance: (admin dashboard) | The admin's menu (no separate name) [S9] |

[I] Where words differ, the job-named word reads best for a newcomer: "Websites", "Move a website here", "Plan". cPanel's "Addon domain" and Plesk's "Subscription" both have to be learned.

---
## 6. (a) Cross-panel workflow table

One row per workflow and one column per panel. "n.c." means not confirmed (no source found). "none" means the source shows the panel does not have it, or none was found where it would be documented. Numbers refer to section 12.

| Workflow | cPanel & WHM | Plesk | DirectAdmin | CyberPanel | HestiaCP | aaPanel | Virtualmin | CloudPanel | Enhance | RunCloud | OpenPanel | 1Panel | Sifruno now |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Create account and plan | One form plus package [169] | Customer + subscription + plan [S10] | Add New User + package [S10] | Create Website: package and owner [78] | Add User + package [91][92] | Add site; Pro sub-accounts with packages [104][107] | Virtual server + account plan [115][116] | Add Site, no plans [126] | Customer › package › website [134] | Deploy New Web App [139] | User + plan [147] | Create Website, no customers [153] | New website wizard; separate customer login [S1][S10] |
| Domain, subdomain, alias | Domains [S10]; Meridian Add Website [41] | Websites & Domains [44] | n.c. | SSL & Domains tab [77] | Add Web Domain; aliases [93][98] | Domain Manager; subdirectory binding [104] | Sub-server, alias [116] | Domain settings [130] | Mapped domains [137] | Domain at create [139] | Domains and DNS [149] | Domain settings [154] | Other domains and redirects [S1] |
| Automatic SSL | AutoSSL [S10] | SSL It! [59] | n.c. | SSL at create [78] | Let's Encrypt on edit [93] | Apply for SSL [104] | n.c. | Let's Encrypt [128] | Let's Encrypt [20] | AutoSSL [139] | n.c. | HTTPS [154] | Let's Encrypt in wizard [S1] |
| Email accounts | Email Accounts [S10] | Mail [44] | Yes [68] | Email hub [76] | Mail domains [99] | Mail Server app [107] | Mail/FTP users [116] | none [128] | Emails [134] | none (n.c.) | Enterprise [148] | none (n.c.) | none; Stalwart planned [S2] |
| Databases and phpMyAdmin | n.c. | Databases [44] | n.c. | Databases & FTP [76] | DB tab [101] | Database at create [104] | phpMyAdmin (8.0) [125] | phpMyAdmin [128] | n.c. | DB at create [139] | phpMyAdmin auto-login [152] | DB at create [153] | MariaDB + one-click phpMyAdmin [S1] |
| File manager | File Manager [S10] | Files [44] | n.c. | Files tab [77] | File Manager [101] | File [113] | n.c. | Zip/unzip, chmod [131] | Per site [134] | Zip/unzip, bulk [23] | No upload limit [152] | File Browser [25] | Browse/edit/upload; no zip [S10] |
| Backups and restore | Backup; file restore [S10][172] | Backup Manager, customer [57] | 3 levels [74] | One-click, incremental [84] | Nightly per user [101] | Backup Restore [109] | Per domain [124] | Remote to S3 and others [19] | Incremental, granular [136] | Scheduled to cloud [143] | Self-service [152] | Backup accounts [25] | restic off-server + restore drill; admin restores [S1][S10] |
| cPanel import | Transfer Tool [36] | Migrator [49] | cPanel Import [66] | CLI script [80] | CLI script [94] | Other Panel Migrate [109] | Migrate Virtual Server [118] | none | Website importer [132] | WP plugin only [140] | Import Account [146] | none | Move a website here [S7] |
| PHP version and settings | MultiPHP Manager / INI [S10] | PHP Settings, per folder [59] | PHP Settings [10] | n.c. | Backend template [93] | Per site; `.user.ini` [104] | n.c. | Version + ini values [130] | PHP page [20] | Per app [139] | Per domain [152] | Runtime switch [154] | 7.4–8.4 per site, admin only [S6][S10] |
| Cron | Cron Jobs [S10] | Scheduled Tasks [56] | n.c. | n.c. | CRON tab [98] | Cron [113] | n.c. | Cron Jobs [128] | SSH and cron [20] | n.c. | Cron jobs [149] | Cron [25] | Cron jobs tab [S1] |
| DNS | Zone Editor [S10] | DNS Settings [59] | n.c. | DNS tab [77] | DNS tab, templates [92] | DNS API only [105] | n.c. | Cloudflare [128] | MX/SPF only on import [135] | Cloudflare [139] | Domains and DNS [149] | n.c. | none; PowerDNS planned [S2] |
| Logs and statistics | Errors [S10] | Log Browser, Web Statistics [59] | n.c. | Logs tab [76] | Logs icon; awstats [93] | Logs + security analysis [104] | n.c. | Logs [128] | Logs; usage history [134][20] | Searchable logs [23] | n.c. | Website monitoring [25] | Logs and usage [S1] |
| One-click WordPress and tools | WP Toolkit [S10] | WordPress menu [44] | n.c. | WordPress Manager, paid [87][88] | Quick Install App [93] | WP Toolkit [177] | n.c. | WordPress site type [126] | Toolkit [136] | 1-Click + Hub [143] | WP manager [152] | App Store [153] | WordPress in wizard; WP admin link [S1] |
| Suspend and unsuspend | With reason [170] | n.c. | n.c. | Suspend Website [77] | Hover icon [91] | Disable account [107] | Disabled-reason row [125] | n.c. | n.c. | n.c. | opencli [151] | n.c. | Per website; WHMCS [S1][S10] |
| Panel update | Button + `upcp`; tiers [37][38] | Auto daily; Updates [51] | Button + `da update` [70] | Version Management; auto card [83] | Auto; Server › Updates [99] | Update/Fix button [108] | n.c. | n.c. | Release notes [20] | SaaS agent [22] | Auto or `opencli update` [24] | n.c. | Re-run installer [S1] |
| Firewall | CSF [39] | Firewall extension [54] | CSF + BFM [71] | CSF, firewall [86] | Firewall + IPsets [96] | Firewall, Fail2ban [111] | Webmin tab [115] | Admin Area rules [128] | ModSecurity [136] | n.c. | Firewall, WAF [149] | Firewall, WAF [25] | Installer opens ports; no page [S1] |
| 2FA | Yes [S10] | MFA extension [52] | Two-Step [72] | Per user [85] | Per account [97] | Google Authenticator [109] | n.c. | Yes [128] | Yes [136] | n.c. | Passkeys + 2FA [148] | Yes [25] | TOTP + passkeys [S3] |
| Malware scan | ImunifyAV free [40] | Imunify [55] | ClamAV [73] | AI Scanner, Imunify [76] | ClamAV (mail) [99] | Website scan [111] | n.c. | n.c. | n.c. | n.c. | Real-time (2.0.33) [24] | n.c. | none |
| Admin enters customer view | Logo per row [35] | Log In as Customer [46] | Login as; black header [62][65] | none [89] | Login-as icon [91] | Login Sub aaPanel [107] | Switch, no return [117] | none [127] | Impersonate + banner [134] | n.c. | Impersonate [147] | n/a | View as customer + banner [S3][S8] |
| Search | Features + accounts [33]; ⌘K in Meridian [28] | Domains, options [44] | Users, domains [63] | ⌘K palette [75] | Search page [100] | Global Search (beta) [15] | Menu search [115] | n.c. | n.c. | n.c. | n.c. | App Store search [156] | Ctrl+K: pages, websites, actions; search boxes on Websites and Customers [S8][S16] |

---
## 7. (b) Navigation and role patterns that work best, and why

The maintainer's complaint has three parts: no search box, a long scroll, and no way to tell admin from customer. Each pattern below answers one of them. The "why" is my judgement [I], built on the documented facts cited.

**1. Two shells, one sign-in, and a cue that says which one you are in.**
- cPanel and WHM are two separate apps, so nobody confuses them [32] [33]. The cost is two logins and two products to learn.
- DirectAdmin keeps one login with an access-level switcher at the top [60], and since 1.673 can give each level its own colour [62].
- Virtualmin shows the Webmin/Virtualmin switch only to the master admin; a domain owner never sees it [123].
- Why it works: the role is visible all the time, not inferred from which menu items are missing. **For Sifruno:** keep one sign-in (it has one [S3]) but make the role visible: a role label next to the user name, and the customer shell's menu limited to its own jobs (Sifruno already limits it to Home, Websites, Files and Account [S9]).

**2. "Log in as" from each customer row, a banner while inside, and one click back.**
- Enhance: "Impersonate", a yellow banner, "Return to Admin" at the top right [134] [3P].
- DirectAdmin: "Login as" with a black header [62] [65]. Plesk: "Log In as Customer" [46]; a reseller returns with "Back to Administrator" [47]. HestiaCP: a login-as icon per user [91]. WHM: the cPanel logo in each List Accounts row [35].
- Anti-pattern: Virtualmin's "Switch To Server's Admin" has no way back; you must log in again [117].
- Why it works: support starts from "my site is broken"; the admin needs to see what the customer sees in one click, and must never forget they are inside someone else's account. **For Sifruno:** this exists ("View as customer", a banner and "Back to admin view") [S8]. What is missing is the entry from the Websites list row (it is on Customers and on a website's page today) [S16].

**3. Object first: a list of websites, then one page per website with tabs.**
- Meridian: a page per website with tabs Overview, SSL, Email, DNS, Files, Backups, Aliases, Settings [41] [3P].
- CyberPanel 2.4.8: a Site Workspace with tabs, and a flat sidebar ("no more accordions") [75] [76]. Plesk: a card per domain [58]. CloudPanel: per-site sections [128].
- Anti-pattern: an icon wall of 60 tools, reached by scrolling. Jupiter users complain that they "scroll, and scroll, and scroll" [163] [O].
- Why it works: people think "my website", not "the MultiPHP INI Editor". **For Sifruno:** already done: a page per website with 8 tabs [S1].

**4. A short menu that names jobs.**
- CyberPanel cut its sidebar to four groups of plain words [75]. Meridian has six hubs [27]. Enhance's customer menu has six items [134] [3P].
- WHM's menu is long (a dozen or more collapsed categories [34]) but makes it usable with a filter box, Favorites and Expand/Collapse [33].
- Why it works: a menu of 7–9 jobs fits on one screen without scrolling. **For Sifruno:** done: 8 jobs, older screens under More [S9]. Keep it from growing: new admin tools go inside a job (Server, Security, Settings), not as new top-level items.

**5. One search that finds things *and* actions, and only what you may open.**
- WHM's search finds features and accounts by username or domain, opens with "/" and ranks results [33].
- Meridian's ⌘K palette finds actions ("backup" offers "Create Backup") [28] [41] [3P]. CyberPanel's ⌘K is filtered by permission [75]. DirectAdmin searches users and domains from the dashboard [63].
- Why it works: it answers "no search box" for both roles at once, and it is the fastest path for experts. **For Sifruno:** Ctrl+K finds pages, websites by domain or alias, services and eight actions [S8]; the Websites and Customers lists now have their own search boxes [S16]. Not yet: Ctrl+K does not find customers by name, and its actions only open pages.

**6. A home that says what to do next.**
- Meridian: "Action Required" with "Fix It", then "Suggested Next Actions" [28]. WHM: "Important next steps" [33]. CyberPanel: Quick Actions and a getting-started checklist [76].
- Why it works: the first screen answers "is anything wrong, and what do I do?", not "here are 60 tools". **For Sifruno:** done for both roles: the admin Home has "This server" with status lights, what needs attention and Get started; the customer Home has its websites, what needs attention and usage [S16].

**7. A create form that keeps the customer, the plan and the website apart, but lets you do all three in one sitting.**
- WHM: one form with Domain, Username, Password, Email and Package [169]. Plesk "Add a Customer" can create the subscription on the same form [S10].
- Enhance: three steps, customer then package then website, which a host calls "more flexible" than WHM's one form [134] [3P].
- Why it works: a host thinks "new customer", and should not need two screens and a copied link to do it. **For Sifruno:** not yet. A website is made first, then a login is given access to it [S16].

**8. An import that checks first and reports per item.**
- Plesk Migrator: pre-check report, then status per subscription with Re-sync [49]. Enhance: "review conflicts" before Import [132]. aaPanel: a checklist before it starts [109].
- Why it works: a move is trusted only if the host learns *before* cutover what will not come across. **For Sifruno:** the design has a "Not carried" list with reasons [S7]; the move now explains PHP settings it does not carry [S16]. Missing: many accounts in one run.

**9. Updates that tell you, and a button.**
- WHM: the version in the header opens "Upgrade to Latest Version" [33] [37]; Update Preferences picks a tier and emails errors [38].
- DirectAdmin: "Update DirectAdmin" button and `da update` [70]. CyberPanel: "Tell me by e-mail" or "Install it automatically" [83]. HestiaCP: a notice after an update [103]. Plesk: shown on Home under System Overview [51].
- Why it works: the admin learns about an update without reading GitHub. **For Sifruno:** upgrade means re-running the installer [S1]; nothing in the panel says an update exists.

---

## 8. Sifruno today: the baseline

**Note on timing.** `origin/main` moved during this study, from 09babd1 to **b9780fa** (2026-12-09). The new commits merge PR #72, "ux-customer-admin-flows": a customer Home, search on the admin lists, and a website page that names its customer [S16]. The baseline below is b9780fa. I read the code and the CHANGELOG; I did not run the panel or look at its proof screenshots, so these are documented facts from the source [E], not observed behaviour.

**The stack** [S1] [S2] [S6] [S14]:
- Go backend, React panel (shadcn/ui on Base UI, Tailwind 4). AGPL-3.0-only.
- A root broker (`hostbroker`) makes every host change through a fixed list of typed operations.
- OpenLiteSpeed with LSPHP 7.4 to 8.4 by default. Apache + PHP-FPM is a Compat tier (`hostweb`), built but not switched on.
- MariaDB, restic, XFS quotas, AlmaLinux 9. Each hosting account is its own Linux user in a systemd slice with task, memory and CPU limits; the broker's `SetPlan` sets them [S4].
- Stalwart (mail), PowerDNS (DNS), lego (certificates) and restic (backups) replace older internal packages [S2].
- Status: Phase 1, not for paying customers, no published release [S1]. Resellers and plans are Phase 2 [S3].

**Roles** [S3] [S5] [S8]:
- Admin: one admin; there is no second admin or reseller yet [S3].
- Customer login: a username that can manage 1 to 64 websites. It is made from Customers › "New customer login", after its website exists [S16].
- "View as customer": the admin's own session carries the customer's name, a banner says "Viewing as <customer>: only this customer's websites. Changes are recorded as yours (<admin>)", and "Back to admin view" returns [S8]. Entry points: the Customers list and the Customer line on a website's page [S16].
- A permission matrix with ServerAdmin, Reseller and AccountUser exists in `accesspolicy` but is not wired to HTTP [S5].

**Navigation** [S9] [S8] [S16]:
- Admin sidebar: Home, Websites, Files, Customers, Backups, Server, Security, Settings. More: Activity, Hosting accounts, and two "(old)" static-site screens. Account at the foot.
- Customer sidebar: Home, Websites, Files, Account.
- Search: a "Search…" button with Ctrl K in the header. It finds pages, websites (by domain or alias, with Files and Backups), services and actions: New website, Move a website here, Give a customer a login, Create an API token, Set up or check backups, theme, refresh, sign out [S8]. It does not find customers.
- The Websites list has a search box (domain or customer), Status and Customer filters, and a Customer column. The Customers list searches by username or website and has "View as customer" per row [S16].
- Admin Home: "This server" with status lights (websites up, certificates, backups, disk), what needs attention with one button each, a one-line Get started, and your websites [S16].
- Customer Home: what needs attention, the website (or a list when there are several) with Manage website, Visit website, WordPress admin and links to Files, Databases, Backups and Domains and SSL; usage against the limit with a warning from 80%; and "Contact your host." [S16].
- A website's page: a header with state, certificate, last backup, PHP version and disk; tabs Overview, Domains and SSL, Files, Databases, Backups, Cron jobs, Logs, Settings [S1] [S16].

**Rules that shape any proposal** [S2]:
- Menus name the job. An error says what happened, why and what to do next, with hashes and revisions under "Technical details".
- Logical CSS properties (start and end).
- The dependencies in `package.json` and `web/package.json` are the approved list; anything else needs the maintainer [S13].
- The broker, login, permissions, credentials and cutover are read by a person before merge.

**Not built yet** (from the READMEs and the merged workflow docs; there is no single "not built" list in `README.md`):
- No email, DNS zones or firewall page [S10] [S1].
- No customer restore; the Backups tab says only the host can restore [S16].
- Limits are shown, not edited, in the panel; `POST /api/v1/accounts/{id}/plan` is admin-only and has no screen [S16] [S4].
- No audit log ("Activity" is a file-checkpoint list) [S3] [S10].
- No alerts or email to the admin or the customer [S10].
- Moves run one website at a time; mail, DNS, FTP and addon domains are not carried [S10] [S4].
- No PHP settings; PHP version is admin-only [S10].
- File manager: no extract, compress, copy, move or search [S10].
- Upgrade means re-running the installer [S1].
- "Your host" is a fixed phrase; the host's own name and contact cannot be set [S16].

---

## 9. (c) Gap list by role

Measured against `origin/main` b9780fa (section 8). PR #72 closed four gaps from the earlier audit, so they are **not** on this list: a customer Home, search and a Customer column on the admin lists, a website page that names its customer, and customer errors that sent people to admin-only screens [S16].

★n marks the top 15, in priority order (the same list is in `summary.md`). Priority is my judgement [I]: **must** means needed before the panel can stand in for WHM and cPanel with a first paying customer; **should** means it makes daily work much easier; **later** means a later phase or a maintainer decision.

### 9.1 Server admin (the WHM side)

| ★ | Gap | Sifruno now | What the best panels do | Menu name (plain words) | Priority and why |
| --- | --- | --- | --- | --- | --- |
| ★1 | One "New customer" job | Make a website first, then Customers › New customer login and copy a 24-hour link; no contact email [S16] [S10] | WHM: one form with domain, username, password, email and package [169]. Plesk: Add a Customer can create the subscription too [S10]. Enhance: customer, package, website in three steps [134] [3P] | Customers › **New customer** (name, email, first website, limits) | **must**: it is the first job a host does, and today it takes two screens and a hand-copied link |
| ★2 | Change a website's limits | Limits are shown on Overview; disk starts at 1024 MiB; `SetPlan` exists in the API with no screen [S4] [S16] | WHM: Change Quota and Modify Account per row [35]. HestiaCP: package per user [92]. OpenPanel: plan per user [147] | Websites › [site] › Settings › **Limits** (disk, memory, CPU, processes) | **must**: a host cannot sell a bigger disk without SSH; the broker operation already exists |
| ★3 | Suspend with a reason, and per customer | Suspend per website with no reason; "Turn off sign-in" per login, which does not suspend websites [S16] | WHM: a reason box, and resellers can be stopped from unsuspending [170]. Virtualmin: a row saying when and why [125]. HestiaCP: suspend per user [91] | Websites › row › **Suspend…** (with reason); Customers › row › **Suspend customer** | **must**: billing and abuse cases need a reason on record; WHMCS already suspends [S1] |
| ★4 | Email the sign-in link and the admin's alerts | Setup link copied by hand; problems shown on Home only [S10] | WHM Contact Manager: backup failed, disk, SSL expiring, service down, by email, Slack or URL [171]. HestiaCP: notification bell [102]. CyberPanel: update email [83] | Settings › **Notifications**; "Email the link" on New customer | **must**: a failed backup or expiring certificate goes unseen until someone opens Home. Needs an outside SMTP server until Stalwart [I] |
| ★5 | Move many websites from one cPanel server | One website per move [S10] | WHM Transfer Tool: many accounts at once [36]. Plesk Migrator: pre-check, then status per subscription [49]. aaPanel: choose accounts from a list [109] | Websites › **Move websites here** (pick several, one report) | **must**: the README's own Phase 1 gate is moving HostLelo's cPanel servers [S1] |
| ★8 | Activity as an audit log | "Activity" lists file checkpoints; the actor is `local-operator` [S3] [S10] | CloudPanel: Events, which user changed what [128]. Plesk: Action Log [S10] | **Activity** (who, what, when; filter by website, customer, admin) | **should**: "who deleted this website?" has no answer. Touches sign-in and tokens, so needs human review [S2] |
| ★9 | Panel updates in the panel | Re-run the installer [S1] | WHM: version in the header, a button, tiers, emailed errors [33] [37] [38]. DirectAdmin: button and `da update` [70]. CyberPanel: email or auto-install [83] | Server › **Updates** ("Version 0.x. Update available. [Update now]") | **should**: the admin should not need GitHub to learn of a security fix |
| ★13 | Search finds customers and runs actions; View as from the Websites row | Ctrl+K finds websites, pages and eight "open page" actions; no customers; View as is on Customers and the website page only [S8] [S16] | WHM: search finds accounts by username or domain [33]. Meridian: actions in ⌘K [41] [3P]. WHM/HestiaCP: login-as per row [35] [91] | Ctrl+K: **Customers** group; actions **View as customer**, **Suspend…** (asks first) | **should**: makes "no search box" fully solved for support work |
| ★15 | Panel address and its certificate in the panel | Set by the installer's options; changed by re-running it [S1] [S10] | CloudPanel: custom domain for the panel with Let's Encrypt [128] | Settings › **Panel address** | **should**: a first-day job that today leaves the browser |
| | Say what deleting a website does to its backups | Typed confirmation; what happens to backups is not said [S10] | WHM: "Backups are not removed for you" [S10]. Enhance: soft delete first [S10] | Websites › [site] › Settings › **Delete website** | **should**: avoids losing the only copy |
| | A second admin, and recovery for a lost phone | One admin; recovery means editing files as root [S3] [S10] | CloudPanel: Admin and Site Manager roles [127]. HestiaCP: Role dropdown [91] | Settings › **Admins** | **should**: a lost phone locks the business out. Login code: human review [S2] |
| | WHMCS makes the customer login and maps a plan | The module creates, suspends and terminates accounts only [S1] [S10] | (WHMCS modules for cPanel and others; not compared in detail) | Security › API tokens › **WHMCS** | **later**: needs plans, which are Phase 2 [S3] |
| | Plans (named sets of limits) | None; limits per account [S4] | WHM packages [169], Plesk service plans [44], HestiaCP packages [92] | Customers › **Plans** | **later**: Phase 2 in the operator README [S3] |
| | Resellers | `accesspolicy` has a Reseller role, not wired [S5] | WHM, Plesk, DirectAdmin, CyberPanel, OpenPanel [33] [45] [60] [76] [147] | Customers › **Resellers** | **later**: Phase 2 [S3] |
| | Security page: firewall, brute force, malware scan | Installer opens ports in firewalld; sign-in rate limits [S1] [S3] | HestiaCP Firewall and IPsets [96]. DirectAdmin BFM [71]. cPanel ImunifyAV free [40]. aaPanel security score [111] | **Security** › Firewall, Blocked addresses, Malware scan | **later**: new broker operations each; firewall rules belong to the owner [S2] |
| | Email hosting | None [S1] | Most panels [44] [76] [99] [134] | **Email** | **later**: Stalwart is the chosen replacement [S2]. Meanwhile say "Email stays with your current provider" [S10] |
| | DNS zones | None [S1] | cPanel Zone Editor [S10], HestiaCP DNS tab [92] | **DNS** (inside Domains) | **later**: PowerDNS is the chosen replacement [S2] |

### 9.2 Customer (the cPanel side)

| ★ | Gap | Sifruno now | What the best panels do | Menu name (plain words) | Priority and why |
| --- | --- | --- | --- | --- | --- |
| ★6 | Restore from a backup | The Backups tab lists backups; restore is admin-only and the page says so [S16] | cPanel: Backup plus File and Directory Restoration [S10]. Plesk: customer Backup Manager [57]. OpenPanel: self-service backups [152] | Website › Backups › **Restore** (files, database or both), or **Ask your host to restore** | **must**: a customer who broke their site needs it back now, not after a support ticket |
| ★7 | The host's name and how to reach it | Every dead end says "Contact your host." with no name or link [S16] | cPanel: Contact Information [S10]. DirectAdmin: an integrated ticket system [S10] | Admin sets it in Settings › **Your business**; the customer sees "Contact <name>" with an email or link | **must**: without it, "Contact your host" is still a dead end |
| ★10 | PHP version and settings | PHP version is admin-only; no PHP settings [S10] | Plesk: PHP Settings, per folder too [59]. CloudPanel: version and common values [130]. cPanel: MultiPHP Manager and INI Editor [S10] | Website › Settings › **PHP** (version, memory, upload size, run time) | **should**: the most common customer request after "my site is down" [I] |
| ★11 | File manager: extract, compress, copy, move, search | Browse, edit, upload [S10] | cPanel File Manager [S10]. CloudPanel zip/unzip [131]. RunCloud bulk actions [23] | Website › Files › **Extract**, **Compress**, **Copy to**, **Move to**, **Search** | **should**: uploading a site as a ZIP is the normal way in |
| ★12 | A website switcher | Several websites are listed on Home; inside a website there is no switcher [S16] | DirectAdmin: one domain selector by the breadcrumbs [62]. Virtualmin: a domain list at the top of the menu [115]. Plesk: a subscription selector [44] | A **website name menu** in the website header | **should**: a customer with 5 sites goes back to Home to change site |
| ★14 | Point a domain at the server | No IP and no records shown to the customer [S10] | cPanel: Shared IP on the home page [32]. Enhance: MX and SPF on import [135] | Website › Domains and SSL › **How to point this domain** (the records to set, with Copy) | **should**: a new site cannot go live until the domain points here |
| | SFTP with a password, or a key made in the browser | Keys only; the guide is one terminal command [S10] | cPanel FTP accounts and SSH key generation [S10] | Website › Files › **SFTP access** | **should**: many customers have no SSH key |
| | Own sessions, recovery and contact email | None for customers [S3] [S10] | cPanel: password reset by contact email [S10] | **Account** | **should**: login code, human review [S2] |
| | A welcome after the setup link | A cold start [S10] | (host's welcome email in cPanel) [S10] | "Welcome. Sign in here next time." | **should**: small, removes a support call |
| | CPU and memory use per website | Disk and traffic on Home; limits only for CPU and memory [S16] | Enhance: usage history per website [20]. A HestiaCP user complaint: no CPU/RAM view [158] [O] | Website › Overview › **Usage** | **later**: needs a reading from the systemd slice [I] |
| | Email accounts | None [S1] | cPanel Email Accounts [S10] | **Email** | **later**: Stalwart [S2] |
| | WordPress tools (updates, staging, cache) | Install and WP admin link [S1] | cPanel WP Toolkit [S10], CyberPanel WordPress Manager [87] | Website › **WordPress** | **later** |
| | Add a subdomain or another site with its own folder | Not offered [S10] | cPanel Domains [S10], DirectAdmin Subdomains [S10] | Website › Domains and SSL › **Add subdomain** | **later**: a roadmap decision (one website per account today) [S10] |
| | Cron output by email; full logs; statistics | Last lines only [S10] | cPanel Cron Email and Errors [S10]; HestiaCP awstats [93] | Website › Cron jobs / Logs | **later**: needs mail for the cron email |

---

## 10. Blueprint check

The maintainer pasted a blueprint (13 items) and then a "unified context-switching shell" (11 items). Each item below gets three parts:

1. **Who ships it today**: which studied panels really have it, with sources.
2. **Sifruno now**: what the repository has (section 8).
3. **Verdict**, with one line on why. There are three verdicts:
   - **Fits now (UX)**: fits the current phase as UX work, inside today's architecture.
   - **Later phase**: a feature that belongs to a later phase of the roadmap.
   - **Architecture change**: changes how Sifruno is built; the maintainer decides.

Items judged "Later phase" or "Architecture change" have an issue draft in `issue-drafts.md`. The UX items that fit now become screen proposals in 10.4.

### 10.1 The blueprint (B1–B13)

**B1. Three tiers (admin, reseller, user) with billing hooks (WHMCS, Blesta, FOSSBilling, HostBill).**
1. Three tiers: WHM/cPanel (root, reseller, account) [33] [32]; Plesk (administrator, reseller, customer) [42]; DirectAdmin (admin, reseller, user) [60]; CyberPanel [76]; OpenPanel (admins and resellers in OpenAdmin, users) [147]; Virtualmin, resellers in Pro only [116] [122]. Billing: FOSSBilling lists CWP, DirectAdmin, HestiaCP, Plesk and WHM/cPanel as supported server managers [183]. WHMCS documents a cPanel server module [185]. OpenPanel's WHMCS module needs Enterprise [184]. Blesta and HostBill: n.c.
2. Sifruno: one admin and customer logins [S3]. A Reseller role is in the `accesspolicy` matrix but not wired to HTTP [S5]. A WHMCS module creates, suspends, unsuspends and terminates [S1]. "Resellers and plans (Phase 2)" [S3].
3. **Later phase.** The operator README already puts resellers and plans in Phase 2 [S3]; FOSSBilling support is a small module once plans exist [I].

**B2. A one-click importer for cpmove, Plesk, CyberPanel and DirectAdmin backup files.**
1. OpenPanel: Import Account takes cPanel, CyberPanel, DirectAdmin and OpenPanel backups (Enterprise) [146]. Virtualmin: Migrate Virtual Server takes cPanel, Plesk and DirectAdmin backup files, one domain per file [117] [118]. cPanel file only: Enhance [132], DirectAdmin [66], HestiaCP (CLI) [94], CyberPanel (CLI) [80].
2. Sifruno: Move a website here, from a cPanel server with WHM, a cPanel backup file, or another Linux server over SSH [S1]. The design reads Plesk, DirectAdmin, CyberPanel and HestiaCP servers live over SSH, not their backup files [S7].
3. **Later phase** for Plesk, DirectAdmin and CyberPanel *files*: each is a new adapter into the same model with its own "Not carried" list [S7]. **Fits now (UX)**: one "Move a website here" chooser that names every source (P4).

**B3. Containerised mail (Postfix, Dovecot, Rspamd) and PowerDNS.**
1. PowerDNS: cPanel's Nameserver Selection offers BIND, PowerDNS or Disabled, and "the system defaults to PowerDNS" [181]. HestiaCP uses BIND [99]. Rspamd: DirectAdmin documents it as a drop-in for SpamAssassin, `da build set spamd rspamd` [180]. Postfix: Enhance's email server role [20]. Mail *in containers*: n.c. in any studied panel (OpenPanel runs user services in Podman [150], but its mail stack is n.c.).
2. Sifruno: Stalwart (mail) and PowerDNS (DNS) are the chosen replacements; `mailhost` and `dnshost` take bug fixes only [S2].
3. PowerDNS: **Later phase**, already decided. Postfix + Dovecot + Rspamd in containers: **Architecture change**, because it reverses the Stalwart decision and adds a container runtime [S2].

**B4. Per-user rootless containers with cgroup v2 limits.**
1. OpenPanel: every user runs rootless Podman with a `docker-compose.yml` and limits [150]. Enhance: a forum user calls its containerisation "a disaster" [162] [O]; Enhance's own docs on it: n.c.
2. Sifruno: each account is a Linux user in a systemd `user-<uid>.slice` with task, memory and CPU limits (cgroup v2 through systemd), set by `SetPlan` [S4]; OpenLiteSpeed has its own `Isolation{Namespace, CGroups}` setting [S6]. No container runtime.
3. **Architecture change** for containers. The *limits UI* is **Fits now (UX)**: the slices already exist (gap ★2, P6).

**B5. Legacy PHP 5.x next to modern versions.**
1. HestiaCP: "Multiple PHP versions (5.6 - 8.5, 8.5 as default)" [99]. Others: n.c.
2. Sifruno: LSPHP 7.4 to 8.4 [S6]. A move says which PHP settings it does not carry and what to do [S16].
3. **Later phase**, after a maintainer **security policy**: PHP 5.6 reached end of life on 31 Dec 2018 and 7.4 on 28 Nov 2022 [182]. Offering 5.6 to customers is a support and security promise, not a UI choice [I].

**B6. Switching web server per domain.**
1. OpenPanel: the web server is chosen per user when the user is created [147]. RunCloud: the stack is fixed per server; switching needs a new server [142]. Enhance: LiteSpeed, OpenLiteSpeed, Apache or NGINX [136] [3P]; per website or per server: n.c. Per domain in any studied panel: n.c.
2. Sifruno: OpenLiteSpeed is the default; Apache + PHP-FPM is a Compat tier, built and not switched on [S2] [S14].
3. **Architecture change.** Two web servers on ports 80 and 443 need a front proxy or one server per host; the Compat tier is designed per server [I] [S14].

**B7. Git and Nixpacks deploys.**
1. Git: RunCloud (GitHub, GitLab, Bitbucket, auto-deploy, atomic) [141]; CyberPanel (Git Deployment under Advanced) [77]; Enhance [20]; aaPanel Docker Compose from Git (beta) [15]; Plesk 18.0.83 Node.js deployment wizard [6]. Nixpacks: n.c. in all twelve.
2. Sifruno: a stated goal, "a developer deploys an app in any language with `git push`" [S1]. Not built.
3. **Later phase.** It is on the README's goal list, not in Phase 1's status [S1]. "Any language" (Nixpacks) also needs app runtimes beyond PHP, which ties it to B8 [I].

**B8. An app store with a compose editor.**
1. 1Panel: App Store, compose, containers [25] [156]. aaPanel: App Store and Docker, Compose from Git in beta [15] [104]. OpenPanel: a compose file per user [150]. RunCloud: Docker Stacks beta [23].
2. Sifruno: none. Every root action is a fixed, typed broker operation [S2].
3. **Architecture change.** A compose file is free-form root-level configuration; running it breaks the "fixed typed operations" rule unless a container runtime is added and fenced [S2] [I].

**B9. An AI copilot over MCP ("Ask AI to fix" on 500 errors, a legacy migrator, a log/WAF analyst).**
1. cPanel AI in v138 [4] [41] [3P]. Plesk 18.0.83: AI Support Assistant on by default for retail licences, "Ask AI" on failed tasks and toasts [6]. 1Panel 2.5.0: manages its own MCP service [25]. CyberPanel: AI Scanner (malware) [76]. Panel-as-MCP-server for outside agents: n.c.
2. Sifruno: `internal/budget` is a local AI spending guard [S11]. Goal: "an AI agent can do the same through the API" [S1]. Errors already split what, why, next and Technical details [S2]. Every API token has full admin access; scopes are not done [S3].
3. Read-only help ("Explain this error", log summary): **Later phase**. AI that *changes* the host: **Architecture change**: it must go through the broker's typed operations, scoped tokens and human review [S2] [S3].

**B10. A command bar first (Ctrl+K) that runs actions.**
1. Meridian: ⌘/Ctrl-K, finds actions [28] [41] [3P]. CyberPanel: ⌘K filtered by permission [75]. WHM: search with "/" finds features and accounts [33]. aaPanel: Global Search (beta) [15].
2. Sifruno: Ctrl+K with pages, websites, services and eight actions; actions open pages [S8].
3. **Fits now (UX).** Add customers and a few real actions with confirmation (P7).

**B11. A "+ New project" wizard with four cards (App/CMS, Upload code or cPanel backup, Git repo, Docker/compose).**
1. Meridian Guided Setup: Sitejet, WordPress, Nova, Node.js, Custom Code, "Move an Existing Website", "Expert Mode" [27] [30]. CloudPanel: WordPress, PHP, Node.js, Static HTML, Python, Reverse Proxy [126]. RunCloud: One-Click, Script Installer, Git, Empty [139]. 1Panel: app, runtime, proxy, static [153].
2. Sifruno: "New website" (WordPress or PHP) and "Move a website here" are separate pages [S9].
3. **Fits now (UX)** with the cards Sifruno can do today: WordPress, PHP, Move from cPanel, Move from another server (P4). Git and Docker cards wait for B7 and B8.

**B12. One domain card with six tabs (Overview, Files & Git, Database, Containers & Stack, Security & SSL, Backups with a restore timeline).**
1. Meridian: Overview, SSL, Email, DNS, Files, Backups, Aliases, Settings [41] [3P]. CyberPanel Site Workspace [76] [77]. Plesk: a card per domain with "Hosting & DNS" and "Dashboard" [58].
2. Sifruno: 8 tabs: Overview, Domains and SSL, Files, Databases, Backups, Cron jobs, Logs, Settings, under a header with state, certificate, last backup, PHP and disk [S1] [S16].
3. **Fits now (UX)**, as it is: keep the 8 job-named tabs (Cron jobs and Logs are jobs customers look for) rather than merge them into 6. Add the restore timeline (P5). "Containers & Stack" has nothing to show until B8 [I].

**B13. CLI parity with the UI.**
1. OpenPanel: "Anything you can click in OpenAdmin, you can also run from the terminal with opencli" [148]. HestiaCP: a `v-*` command per function [98]. CloudPanel: `clpctl` [129]. CyberPanel: a CLI [79].
2. Sifruno: `panelctl` covers accounts, sites (backups, restore, export, import, create, files), WHMCS token, migrate, htaccess and status [S12]; not every panel action.
3. **Later phase.** Parity as a rule needs a list of panel actions and a test that each has an API route and a `panelctl` command [I].

### 10.2 The context-switching shell (U1–U11)

**U1. One login for every role, with a role or workspace selector at the top left.**
1. DirectAdmin: one account at three access levels with a switcher at the top [60], each level with its own colour [62]. Virtualmin: a domain list at the top of the menu scopes it [115]. Plesk: a subscription selector at the top [44].
2. Sifruno: one sign-in for admin and customers; the customer's menu shows only its jobs [S3] [S9]. No website selector.
3. **Fits now (UX)** as a website switcher in a website's header (P10) and a role word beside the name at the sidebar's foot. A *reseller* workspace waits for Phase 2 [S3].
- **Does it best:** DirectAdmin (level switcher with colour) [60] [62].

**U2. An impersonation banner, "Viewing as client: acme.com — [Exit to WHM]", with no new sign-in.**
1. Enhance: yellow banner, "Return to Admin" [134] [3P]. DirectAdmin: a black header [62]. Plesk: "Log In as Customer" [46], "Back to Administrator" [47]. HestiaCP: login-as icon [91]; WHM: logo per row [35] (for both, how you return: n.c.).
2. Sifruno: done: "Viewing as <customer>: only this customer's websites. Changes are recorded as yours (<admin>)" and "Back to admin view", with no new sign-in [S8].
3. **Fits now (UX)**, as polish only: add the customer's website names, and keep Sifruno's words ("customer", "Back to admin view") rather than "client" and "WHM", which Sifruno does not use (P3).
- **Does it best:** Enhance (banner plus a fixed "Return to Admin") [134] [3P].

**U3. A Simple/Dev pill.**
1. Plesk: Service Provider and Power User views [42] [43], but these switch business model (customers and plans or none), not detail level. Meridian: "Expert Mode" as one way into setup [27] [30].
2. Sifruno: "Technical details" under each error, and raw values under Technical details on Overview [S2] [S16].
3. **Fits now (UX)** as per-item "Technical details", not a global pill. A global mode hides things the person then cannot find, and support cannot tell which mode a customer is in [I]. P9 makes the disclosure consistent.
- **Does it best:** Plesk has the closest documented switch [43]; for this need Sifruno's per-item rule is the better pattern [I].

**U4. Slide-over drawers on the right for terminal, logs, AI and quick DNS edits.**
1. Drawers: n.c. in every studied panel's docs. Web terminals: RunCloud (agent 2.19.0) [23]; cPanel Terminal (classic theme) [41] [3P].
2. Sifruno: a Logs tab per website [S1]; the design system has a Sheet (drawer) component [S13]. No terminal, AI chat or DNS.
3. Logs drawer: **Fits now (UX)** (P8). Terminal: **Architecture change** (a shell in the browser runs commands outside the typed operations, and needs a new dependency) [S2] [S13]. AI drawer: **Later phase** (B9). DNS drawer: **Later phase** (PowerDNS) [S2]. Note that a drawer should open from the *end* side (logical CSS), which is the left in right-to-left languages [S2].
- **Does it best:** n.c. for drawers; RunCloud for the web terminal [23].

**U5. A Cmd/Ctrl+K bar centred in the header that runs actions.**
1. Meridian [28] [41] [3P]; CyberPanel [75]; WHM's search [33].
2. Sifruno: a "Search…" button with the shortcut in the header's end group [S8].
3. **Fits now (UX)** (P7). Centring is optional: what matters is that it is always in the same place and shows its shortcut, which it does [I].
- **Does it best:** Meridian (finds actions, not just pages) [41] [3P].

**U6. An admin sidebar of about 7 grouped items (cluster/WHM, stack and AI, billing), health cards, and an accounts table with "Login" per row.**
1. WHM: Home with Server Monitoring and Statistics [33]; List Accounts with per-row actions and the cPanel login [35]. CyberPanel: four labelled groups [75]. Enhance: impersonate per customer [134] [3P].
2. Sifruno: 8 items [S9]; Home opens on "This server" with status lights [S16]; Customers has "View as customer" per row [S16]. No groups (8 items need none), no cluster (one server), AI budget sits in Settings [S9].
3. **Fits now (UX)**, mostly done. Add "View as customer" to the Websites row menu (P2). Cluster and billing groups: **Later phase** (multi-server is not on the roadmap; billing is B1) [I].
- **Does it best:** WHM (List Accounts row actions and search) [33] [35].

**U7. A customer home with project cards (status, SSL, stack badges, CPU/RAM, quick buttons such as WP Admin and Logs) and a "quick hosting tools" strip (Add email, Databases, File manager, Cron, Firewall, Backups).**
1. Meridian: Dashboard with Action Required, Suggested Next Actions, Resource Usage [28]. CyberPanel: Quick Actions [76]. cPanel Jupiter: statistics with an 80% warning [32].
2. Sifruno: done in part: state, HTTPS, Manage website, Visit website, WordPress admin, links to Files, Databases, Backups and Domains and SSL, and disk and traffic with an 80% warning [S16].
3. **Fits now (UX)** for the missing pieces that exist elsewhere in the panel: the PHP version as a badge, Cron jobs and Logs links (P1). No "Add email" or "Firewall" tiles until those exist: a tile that leads nowhere is the dead end PR #72 removed [S16] [I]. CPU and memory use: **Later phase** (gap list 9.2).
- **Does it best:** Meridian [28].

**U8. A "+ New project" intent wizard.** Same as B11. **Fits now (UX)** with the four cards Sifruno can do (P4). **Does it best:** Meridian's Guided Setup [27] [30].

**U9. A six-tab project view.** Same as B12. **Fits now (UX)** as the existing 8 tabs plus P5. **Does it best:** Meridian [41] [3P].

**U10. Reseller white-label branding, and package sliders for cgroup limits.**
1. Branding: DirectAdmin Evolution can be recoloured and its menus reshaped by the admin [61]; WHM sets the theme per package [29]. Limits per plan: OpenPanel plans [147] [150]; HestiaCP packages [92]; aaPanel resource packages [110]. Sliders as such: n.c.
2. Sifruno: no resellers [S3]; limits shown, not edited [S16]; "your host" is a fixed phrase [S16].
3. Limit editor: **Fits now (UX)** (P6). The host's own name and contact: **Fits now (UX)** (gap ★7). Reseller white-label: **Later phase**, with resellers (Phase 2) [S3]. Use number fields with units rather than sliders: a slider cannot hit "2 GB" exactly on a phone, and needs a stated range [I].
- **Does it best:** DirectAdmin for branding [61]; OpenPanel for limits per plan [147] [150].

**U11. React Flow topology, Monaco editor, xterm.js and SSE telemetry.**
1. No studied panel documents these libraries (n.c.).
2. Sifruno: none are in `web/package.json` [S13]. A text search of `web/src`, `internal` and `cmd` found no server-sent events (`EventSource`, `text/event-stream`) [I].
3. **Architecture change** (a dependency and design decision). New dependencies need the maintainer's approval [S2]. A topology graph says little on a single server [I]. SSE for live job progress is the one with a clear use (moves and backups) [I].
- **Does it best:** n.c.

### 10.3 All verdicts at a glance

| Item | Verdict | Issue draft |
| --- | --- | --- |
| B1 Resellers and billing | Later phase | Yes |
| B2 Archive importer (Plesk, DirectAdmin, CyberPanel files) | Later phase; the chooser fits now | Yes |
| B3 PowerDNS | Later phase (decided) | Yes |
| B3 Containerised Postfix, Dovecot, Rspamd | Architecture change | Yes |
| B4 Per-user containers | Architecture change; limits UI fits now | Yes |
| B5 PHP 5.x | Later phase, after a security policy | Yes |
| B6 Web server per domain | Architecture change | Yes |
| B7 Git and Nixpacks | Later phase | Yes |
| B8 App store and compose | Architecture change | Yes |
| B9 AI copilot | Later phase (read-only); architecture change (acting) | Yes |
| B10 Ctrl+K that runs actions | Fits now | P7 |
| B11 / U8 New project wizard | Fits now (4 cards) | P4 |
| B12 / U9 Website page tabs | Fits now (keep 8, add restore timeline) | P5 |
| B13 CLI parity | Later phase | Yes |
| U1 Role and website selector | Fits now (website switcher, role word) | P10 |
| U2 Impersonation banner | Done; polish fits now | P3 |
| U3 Simple/Dev pill | Fits now as per-item Technical details | P9 |
| U4 Drawers | Logs fits now; terminal architecture change; AI and DNS later | P8; terminal draft |
| U5 Centred Ctrl+K | Fits now | P7 |
| U6 Admin sidebar, health cards, Login per row | Mostly done; View as on Websites rows fits now | P2, P11 |
| U7 Customer home cards and tools | Mostly done; additions fit now | P1 |
| U10 White-label and limit sliders | Limits fit now; white-label later | P6; white-label draft |
| U11 React Flow, Monaco, xterm.js, SSE | Architecture change (dependencies) | Yes |

### 10.4 Screen proposals for the next build batch

Plain words, for a later build batch. Each fits the current phase and today's architecture. Each says who sees it, where it lives, what it shows, what it does, and what it touches. Where a proposal touches permissions or credentials, it says so: that code is read by a person before merge [S2]. Evidence was gathered from docs and code only; none of this has been built or run.

**P1. Customer Home: a few more facts and jobs** (U7)
- **Who:** a customer, and an admin viewing as one.
- **Where:** Home, the website card (one website) or each row (several).
- **Shows:** today's card [S16], plus the PHP version as a small badge ("PHP 8.3") next to "WordPress website", and two more job links: **Cron jobs** and **Logs** (the website's own tabs, which a customer can already open [S9]).
- **Help line:** "Need help? Contact <your host's name>" with their email or link, once P12's setting exists (gap ★7). Until then, today's "Contact your host."
- **Not shown:** tiles for Email, DNS or Firewall. Where a customer would look for email, one line: "Email for this domain stays with your current provider."
- **Touches:** `CustomerHome.tsx`, `home-model.ts`. No API change [I].

**P2. Websites list: View as customer, and Suspend with a reason, from the row** (U6, gaps ★3 and ★13)
- **Who:** the admin.
- **Where:** Websites, each row's action menu.
- **Shows:** today's list with search, filters and Customer column [S16]. The row menu adds **View as customer** (when one login holds the website; with several, a short list of logins).
- **Suspend…** opens a dialog: "Suspend example.com?", a **Reason** field (Billing, Abuse, Asked by customer, Other with text), and the existing words on what suspending does. The reason shows on the website's header while it is suspended: "Suspended on 9 Dec 2026: Billing."
- **Touches:** `WebsitesPage.tsx`; the reason needs the suspend route to accept and store it (an API change; the broker's `state` operation [S12] is unchanged if the reason is kept by the panel) [I]. View as uses the existing route [S16].

**P3. The view-as banner names the websites** (U2)
- **Who:** an admin viewing as a customer.
- **Shows:** "Viewing as **acme**: acme.com and shop.acme.com. Changes are recorded as yours (admin). [Back to admin view]". With more than three websites: "acme.com and 4 more".
- **Keeps:** today's colour, place and button [S8]. The banner never scrolls away.
- **Touches:** `AppShell.tsx`. Session and permission code are not changed [I].

**P4. "Add a website" asks what you are bringing** (B11, U8, B2)
- **Who:** the admin.
- **Where:** the "New website" button on Websites and in Ctrl+K opens a first step with four cards:
  1. **WordPress website**: "A new WordPress site, installed and ready to sign in to."
  2. **PHP website**: "An empty site for your own PHP code."
  3. **Move from cPanel**: "From a cPanel server with WHM, or a cPanel backup file."
  4. **Move from another server**: "From Plesk, DirectAdmin, CyberPanel, HestiaCP or any Linux server, over SSH."
- Cards 1 and 2 open today's New website form with the type chosen; 3 and 4 open today's Move a website here with the source chosen [S9].
- **Not shown:** "Git repository" and "Docker" cards, until B7 and B8 exist. No "coming soon" cards [I].
- **Touches:** `pages.ts`, the New website and Move pages. No API change.

**P5. Backups tab: a restore timeline** (B12, U9, gap ★6)
- **Who:** the admin; and the customer, in the form the maintainer chooses (see below).
- **Shows:** backups as a list by day, newest first: "Today 03:10", "Yesterday 03:10", then by date, each with its size and whether a restore test passed. A **Restore…** button per row opens today's dialog (files, database or both, typed confirmation) [S16]. "Restore one file" sits in the same menu (the route exists [S16]).
- **For a customer:** either the same button (the maintainer opens the restore routes to customers for their own websites), or **Ask your host to restore this backup**, which sends the request by email once alerts exist (gap ★4) and until then shows the host's contact.
- **Touches:** `SiteBackups.tsx`. Opening restore to customers changes the customer route table, a **permissions** change for human review [S2] [S16].

**P6. Limits on a website's Settings tab** (B4, U10, gap ★2)
- **Who:** the admin. A customer sees the same values read-only on Overview (today) [S16].
- **Where:** Website › Settings › **Limits**.
- **Shows:** four fields with units and today's use beside each: **Disk space** (GB), **Memory** (MB or GB), **CPU** (number of CPUs or % of one), **Processes**. "Save limits".
- **Lowering below today's use** asks first: "This website uses 1.4 GB. A 1 GB limit stops uploads and new files until it is under the limit."
- **Touches:** memory, CPU and processes use the existing `SetPlan` route, `POST /api/v1/accounts/{id}/plan` [S4] [S16]. The disk limit uses the broker's `SetWeb`, which takes a quota from 64 MiB to 1 TiB [S4]; a panel route to change only the quota was not found (n.c.), so it may need a small API route, not a new broker operation [I].

**P7. Ctrl+K finds customers and runs a few actions** (B10, U5, gap ★13)
- **Who:** the admin (the customer's palette stays as it is).
- **Shows:** a **Customers** group: typing "acme" lists the login, with "View as customer" and "Open in Customers". Per website: "example.com › View as customer", "example.com › Suspend…".
- **Rule:** an action that changes something opens the same confirmation dialog as on the page; nothing runs from the palette without it.
- **Touches:** `palette.ts`, `CommandPalette.tsx`, `AppShell.tsx`. The customers list is the existing admin-only route [S16].

**P8. A logs drawer** (U4)
- **Who:** admin and customer, for websites they can open.
- **Where:** "Logs" in a website's header opens a drawer from the end side (the Sheet component [S13]) over the current tab, showing the last lines of the error log, with "Open the Logs tab" for the full view.
- **Why:** someone fixing a setting on Settings or Files can watch the error log without leaving the tab [I].
- **Touches:** `WebsiteLayout.tsx`, the existing logs route. No API change.

**P9. One "Technical details" disclosure everywhere** (U3)
- **Rule:** every error and every raw value sits under the same closed "Technical details" control, in the same place under the message, with a Copy button. Today the rule exists [S2]; this makes the control one shared component and checks every screen uses it [I].
- **Touches:** the shared problem alert component and its callers.

**P10. A website switcher in the website header** (U1, gap ★12)
- **Who:** anyone with more than one website (a customer with several, or the admin).
- **Where:** the website's name in its header becomes a menu: the other websites (searchable above 10), and "All websites".
- **Keeps** the current tab: from example.com › Backups to shop.example.com › Backups.
- **Touches:** `WebsiteLayout.tsx`. No API change.

**P11. Admin Home: health cards say what to do** (U6)
- **Who:** the admin.
- **Shows:** today's "This server" status lights [S16], each a card with one number and one next step: "Backups: last run failed 2 h ago. [Open Backups]", "Disk: 82% full. [Open Storage]", "Certificates: 1 ends in 6 days. [Open example.com]".
- **Adds** one card once gap ★9 exists: "Sifruno 0.x. Update available. [Open Updates]".
- **Touches:** `Home.tsx`, `home-model.ts`. No API change for the first three.

**P12. Settings › Your business** (gap ★7)
- **Who:** the admin.
- **Shows:** **Business name** ("HostLelo"), **Support email**, **Support page** (a link), and an optional **Logo**. A preview line: "Your customers see: Need help? Contact HostLelo."
- **Used by:** every place that says "your host" today [S16] and the view-as banner.
- **Touches:** `your-host.ts` and a small settings route. Not white-label per reseller (B1, later) [I].

---

## 11. What could not be confirmed, and why

Each line says what is missing and why. Nothing here was filled from memory.

**Versions and releases**
- **cPanel 139.** The release notes mention 139 and a "140 LTS line" [5], but no 139 change log was published as of 2026-12-09. That it is the EDGE tier is a guess.
- **DirectAdmin 1.717.** Its change-log page says "Released: 2026-12-??" [10]. A third-party site says it is out; the vendor page does not, so 1.716 is listed.
- **RunCloud** has no version number: it is a SaaS. Agent package dates come from its package pool [22].

**Sources I could not read**
- **Enhance's own docs** were refused by the research tool I used (Exa returned SOURCE_NOT_AVAILABLE for several enhance.com pages). The release notes were read with a plain fetch [20]. The impersonation banner, the customer menu and the three-step "new customer" come from hosts' knowledge bases [134] [135] [137], marked [3P].
- **Plesk's "Add a Customer"** form is cited through Sifruno's own audit [S10], which read it; I did not re-read it.

**Roles and navigation**
- **How you get back** after logging in as a customer in **WHM** and **HestiaCP**: not described on the pages read.
- **Where HestiaCP's search box sits**: a search results page exists in the code [100] [3P]; the field's place is n.c.
- **CloudPanel's per-site layout** (tabs or a list): the sections are documented [128], the layout is not.
- **RunCloud's team roles, firewall and 2FA**: no pages found.
- **DirectAdmin's customer tool names** (Domain Setup and others): many pages are written for admins.

**Workflows**
- **PHP per folder**: confirmed for Plesk only [59]. aaPanel's per-site `.user.ini` is per site [104]. Others n.c.
- **CloudPanel updates**: no update page found in its docs.
- **phpMyAdmin** details for cPanel, DirectAdmin and Enhance: not on the pages read.
- **Mail server software** for cPanel, DirectAdmin and CyberPanel: not named on the pages read. (HestiaCP's README names ClamAV, SpamAssassin and Roundcube, not the MTA [99].)
- **OpenPanel's import and email**: whether a cPanel import carries mailboxes is n.c. [146].
- **aaPanel's Other Panel Migrate**: whether the source login must be root is n.c. [109].

**Licences and stacks**
- **CyberPanel's and HestiaCP's exact licences** and **1Panel's licence**: not stated on the pages read.
- **1Panel**: that the frontend is Vue, and whether app containers publish ports to the internet (the website proxy targets `127.0.0.1:<port>` [179]).
- **Plesk's and DirectAdmin's web stacks**: not checked in this study.

**Blueprint items**
- **Nixpacks**: no studied panel documents it.
- **Mail in containers** (Postfix, Dovecot, Rspamd): no studied panel documents it as containers.
- **Blesta and HostBill** modules for the studied panels: not checked.
- **Drawers** for logs or terminals, and **React Flow, Monaco, xterm.js or SSE**: no studied panel documents them.

**Sifruno**
- I read the code and docs on `origin/main` b9780fa. I did not run the panel, the dev VM or the proof scripts, and did not look at the proof screenshots. Claims about Sifruno are from the source.
- A panel route to change only a website's disk quota was not found; the broker's `SetWeb` takes one [S4].

---

## 12. Sources

All fetched between 2026-12-08 and 2026-12-09. [3P] marks a third-party source; [O] marks opinion.

**Versions**
1. https://docs.cpanel.net/changelogs/138-change-log/
2. https://docs.cpanel.net/changelogs/134-change-log/
3. https://docs.cpanel.net/knowledge-base/cpanel-product/product-versions-and-the-release-process/ (consulted; not cited above)
4. https://www.cpanel.net/blog/products/introducing-cpanel-ai-in-cpanel-whm-v138/
5. https://docs.cpanel.net/release-notes/release-notes/
6. https://docs.plesk.com/en/release-notes/
7. https://www.plesk.com/blog/plesk-news-announcements/plesk-obsidian-18-0-82-now-available/
8. https://endoflife.date/plesk
9. https://docs.directadmin.com/changelog/version-1.716.html
10. https://docs.directadmin.com/changelog/version-1.717.html
11. https://docs.directadmin.com/changelog/version-1.715.html
12. https://cyberpanel.net/KnowledgeBase/home/change-logs/
13. https://github.com/hestiacp/hestiacp/releases/
14. https://www.aapanel.com/forum/d/26355-aapanel-808-released-on-23-nov-2026
15. https://www.aapanel.com/forum/d/26383-aapanel-8290-beta-released-on-02-dec-2026
16. https://webmin.com/changelog/webmin-2.680-and-usermin-2.580-released/
17. https://github.com/webmin/webmin/blob/master/CHANGELOG.md
18. https://github.com/virtualmin/virtualmin-gpl/releases
19. https://www.cloudpanel.io/docs/v2/changelog/
20. https://enhance.com/support/release-notes
21. https://whatsnew.fyi/product/enhance [3P] (consulted; not cited above)
22. https://release.runcloud.io/pool/main/r/
23. https://community.runcloud.io/latest
24. https://openpanel.com/docs/changelog/intro/
25. https://1panel.pro/docs/v2/changelog/
26. https://github.com/1Panel-dev/1Panel/releases/tag/v2.5.0

**cPanel & WHM**
27. https://docs.cpanel.net/cpanel/meridian/getting-started/welcome-to-meridian/
28. https://docs.cpanel.net/cpanel/meridian/getting-started/navigating-meridian/
29. https://docs.cpanel.net/knowledge-base/cpanel-product/how-to-enable-the-meridian-theme/
30. https://www.cpanel.net/blog/products/meridian-a-new-cpanel-user-experience/
31. https://docs.cpanel.net/release-notes/meridian-release-notes/ (consulted; not cited above)
32. https://docs.cpanel.net/cpanel/the-cpanel-interface/the-cpanel-interface/
33. https://docs.cpanel.net/whm/the-whm-interface/the-whm-interface/
34. https://docs.cpanel.net/whm/
35. https://docs.cpanel.net/whm/account-information/list-accounts/
36. https://docs.cpanel.net/whm/transfers/transfer-tool/
37. https://docs.cpanel.net/whm/cpanel/upgrade-to-latest-version/
38. https://docs.cpanel.net/whm/server-configuration/update-preferences/
39. https://docs.cpanel.net/release-notes/configserver-security-firewall-csf-release-notes/
40. https://docs.cpanel.net/knowledge-base/third-party/how-to-install-imunifyav/
41. https://www.awh.hu/en/blog/meridian-introducing-the-new-cpanel-interface [3P]

**Plesk**
42. https://docs.plesk.com/en-US/obsidian/administrator-guide/about-plesk/the-plesk-gui.70562/
43. https://docs.plesk.com/en-US/obsidian/administrator-guide/customizing-the-plesk-interface/appearance-and-branding/interface-preferences.69012/
44. https://docs.plesk.com/en-US/obsidian/customer-guide/quick-start-with-plesk/overview-of-plesk-interface.74282/
45. https://docs.plesk.com/en-US/obsidian/reseller-guide/becoming-familiar-with-plesk/acquainting-yourself-with-the-plesk-interface.65101/
46. https://docs.plesk.com/en-US/obsidian/administrator-guide/website-management.70741/
47. https://docs.plesk.com/en-US/obsidian/administrator-guide/customers-and-resellers/reseller-plans/helping-resellers-manage-their-subscriptions.73506/
48. https://docs.plesk.com/en/for-hosters-and-providers/migration-guide/migration-guide-introduction/
49. https://docs.plesk.com/en/for-hosters-and-providers/migration-guide/migrating-from-supported-hosting-platforms/migrating-via-the-plesk-interface/
50. https://support.plesk.com/hc/en-us/articles/12377957202327
51. https://docs.plesk.com/en-US/obsidian/administrator-guide/plesk-updates.59215/
52. https://docs.plesk.com/en/administrator-documentation/account-administration/plesk-administration/securing-plesk/setting-up-multi-factor-authentication-in-plesk/
53. https://docs.plesk.com/en-US/obsidian/administrator-guide/server-administration/protection-against-brute-force-attacks.73381/
54. https://docs.plesk.com/en/administrator-documentation/account-administration/plesk-administration/plesk-for-linux-the-plesk-firewall/
55. https://docs.plesk.com/release-notes/obsidian/deprecation-plan/
56. https://docs.plesk.com/en-US/obsidian/customer-guide/scheduling-tasks.65207/
57. https://docs.plesk.com/en-US/obsidian/customer-guide/backing-up-and-restoring-websites/creating-backups.78954/
58. https://docs.plesk.com/en-US/obsidian/quick-start-guide/plesk-tutorial.74376/
59. https://docs.plesk.com/en/customer-documentation/

**DirectAdmin**
60. https://docs.directadmin.com/getting-started/first-steps/
61. https://docs.directadmin.com/directadmin/skins-and-templates/evolution.html
62. https://docs.directadmin.com/changelog/version-1.673.html
63. https://docs.directadmin.com/changelog/version-1.670.html
64. https://forum.directadmin.com/threads/icons-grid-layout.58075/ [3P]
65. https://kb.ipserverone.com/knowledge-base/how-to-move-from-admin-level-to-user-level-in-directadmin/ [3P]
66. https://docs.directadmin.com/changelog/version-1.642.html
67. https://docs.directadmin.com/changelog/version-1.648.html
68. https://docs.directadmin.com/directadmin/backup-restore-migration/migration-to-da.html
69. https://docs.directadmin.com/directadmin/backup-restore-migration/restore.html
70. https://docs.directadmin.com/directadmin/general-usage/updating-da.html
71. https://docs.directadmin.com/directadmin/general-usage/securing-with-bfm.html
72. https://docs.directadmin.com/directadmin/general-usage/securing-da-panel.html
73. https://docs.directadmin.com/getting-started/first-steps/what-makes-da-unique.html
74. https://docs.directadmin.com/directadmin/backup-restore-migration/

**CyberPanel**
75. https://github.com/usmannasir/cyberpanel/blob/v3.0.5-dev/CHANGELOG.md
76. https://github.com/usmannasir/cyberpanel/blob/stable/docs/UI-Guide.md
77. https://cyberpanel.net/KnowledgeBase/home/website-management-2/
78. https://azdigi.com/en/blog/webserver-panel/cyberpanel/how-to-add-a-website-on-cyberpanel [3P]
79. https://community.cyberpanel.net/t/30683-cyberpanel-command-line-interface
80. https://cyberpanel.net/KnowledgeBase/home/auto-import-cpanel-sites-to-cyberpanel/
81. https://github.com/usmannasir/cyberpanel/blob/stable/plogical/cPanelImporter.py
82. https://community.cyberpanel.net/t/auto-import-script-cpanel-to-cyberpanel-backup-type/33686
83. https://cyberpanel.net/KnowledgeBase/home/upgrading-cyberpanel/
84. https://cyberpanel.net/KnowledgeBase/home/1-backup-restore/
85. https://community.cyberpanel.net/t/130-two-factor-authentication-in-cyberpanel
86. https://cyberpanel.net/KnowledgeBase/
87. https://cyberpanel.net/KnowledgeBase/home/wordpress-manager-cyberpanel/
88. https://cyberpanel.net/cyberpanel-wordpress-manager
89. https://community.cyberpanel.net/t/login-as-user/15292
90. https://www.bleepingcomputer.com/news/security/massive-psaux-ransomware-attack-targets-22-000-cyberpanel-instances/

**HestiaCP**
91. https://hestiacp.com/docs/user-guide/users
92. https://hestiacp.com/docs/user-guide/packages
93. https://hestiacp.cn/en/docs/user-guide/web-domains.html (a mirror; the official page is https://hestiacp.com/docs/user-guide/web-domains)
94. https://github.com/hestiacp/hestiacp/blob/main/bin/v-import-cpanel
95. https://forum.hestiacp.com/t/v-import-cpanel-v2/12819
96. https://hestiacp.com/docs/server-administration/firewall
97. https://hestiacp.com/docs/user-guide/account
98. https://hestiacp.com/docs/reference/cli
99. https://github.com/hestiacp/hestiacp
100. https://deepwiki.com/hestiacp/hestiacp/4.2-user-interface [3P]
101. https://weasel.cloud/en/kb/how-to-install-hestiacp-free-panel [3P]
102. https://hestiacp.com/docs/user-guide/notifications
103. https://github.com/hestiacp/hestiacp/blob/0f10ed18/func/upgrade.sh

**aaPanel**
104. https://www.aapanel.com/docs/Function/php.html
105. https://www.aapanel.com/docs/SubaaPanel/Website.html
106. https://docs.underhost.com/article/aapanel-create-site/ [3P]
107. https://www.aapanel.com/docs/Function/Account.html
108. https://www.aapanel.com/docs/faq/Panel_Related.html
109. https://www.aapanel.com/docs/Function/Settings.html
110. https://www.aapanel.com/new/feature/account.html
111. https://www.aapanel.com/docs/Function/Security.html
112. https://www.aapanel.com/docs/Function/Professional.html
113. https://www.aapanel.com/docs/SubaaPanel/Overview.html
114. https://github.com/advisories/GHSA-vvxf-x39h-gvfp

**Webmin and Virtualmin**
115. https://www.virtualmin.com/docs/getting-started/how-to-navigate-in-virtualmin/
116. https://www.virtualmin.com/docs/getting-started/understanding-virtual-server-and-account-types/
117. https://www.virtualmin.com/docs/faq/
118. https://www.virtualmin.com/docs/development/api-programs/migrate-domain/
119. https://github.com/virtualmin/virtualmin-gpl/blob/master/migration-cpanel.pl
120. https://forum.virtualmin.com/t/import-virtual-server-question/119951
121. https://github.com/virtualmin/virtualmin-gpl/blob/master/CHANGELOG.md
122. https://www.virtualmin.com/docs/professional-features/
123. https://forum.virtualmin.com/t/webmin-virtualmin-is-there-a-tab-for-each-when-using-the-gpl-version/137785
124. https://www.virtualmin.com/docs/backup-and-migration/how-to-backup-virtual-servers/
125. https://webmin.com/tags/virtualmin-changelog/

**CloudPanel**
126. https://www.cloudpanel.io/docs/v2/frontend-area/add-site/
127. https://www.cloudpanel.io/docs/v2/admin-area/users/
128. https://www.cloudpanel.io/features/
129. https://www.cloudpanel.io/docs/v2/cloudpanel-cli/root-user-commands/
130. https://www.cloudpanel.io/docs/v2/frontend-area/settings/
131. https://www.cloudpanel.io/blog/cloudpanel-version-2-is-released/

**Enhance**
132. https://enhance.com/docs/migrations/cpanel-importer
133. https://enhance.com/product/migrate-from-cpanel
134. https://kb.hosting.com/docs/from-cpanel-to-enhance-everything-you-need-to-know [3P]
135. https://sharedgrid.com/blog/cpanel-to-enhance-migration/ [3P]
136. https://sharedgrid.com/enhance-vs-cpanel/ [3P]
137. https://www.sirstevehq.com/knowledgebase/742/Importing-a-cPanel-backup--Enhance-Hosting.html [3P]
138. https://enhance.com/product/features (consulted; not cited above)

**RunCloud**
139. https://runcloud.io/docs/create-a-web-application
140. https://runcloud.io/docs/migrating-to-runcloud
141. https://runcloud.io/docs/deploy-web-applications-via-git
142. https://runcloud.io/docs/openlitespeed-faq
143. https://runcloud.io/docs/beginner-guide-to-runcloud
144. https://runcloud.io/docs/api/web-application (consulted; not cited above)
145. https://runcloud.io/docs/deploy-openlitespeed-server

**OpenPanel**
146. https://openpanel.com/docs/admin/backups/cpanel/
147. https://openpanel.com/docs/admin/accounts/users/
148. https://openpanel.com/
149. https://openpanel.com/docs/
150. https://openpanel.com/docs/articles/containers/context/
151. https://openpanel.com/docs/articles/opencli/user/
152. https://openpanel.com/features/

**1Panel**
153. https://1panel.pro/docs/v2/user_manual/websites/website_create/
154. https://1panel.pro/docs/v2/user_manual/websites/website_config_basic/
155. https://docs.fit2cloud.com/1panel/user_manual/websites/
156. https://1panel.pro/docs/v2/user_manual/appstore/openresty/

**Opinion and reviews** (all [O] unless marked)
157. https://www.webhostingtalk.com/showthread.php?t=1911442
158. https://lowendtalk.com/discussion/205141/looking-for-low-cost-or-free-hosting-panel-with-per-user-cpu-ram-limits-and-gui-usage-view
159. https://www.webhostingtalk.com/showthread.php?p=10474883&t=1936382
160. https://lowendtalk.com/discussion/204091/which-self-hosted-controlpanel-are-lightweight-but-also-performance-oriented
161. https://forum.webhostingbenchmark.com/d/19-cpanel-got-pricey-cyberpanel-vs-plesk-vs-directadmin-honestly-compared
162. https://hostingdiscussion.com/threads/alternative-to-cpanel-software.85151/
163. https://lowendtalk.com/discussion/180436/cpanel-user-interface-the-jupiter-theme-buggy-and-painful-to-use
164. https://lowendtalk.com/discussion/210458/2026-cpanel-price-increase/p2
165. https://lowendtalk.com/discussion/221656/cpanel-price-increase-2027
166. https://lowendtalk.com/discussion/204764/cpanel-still-worth-it-for-small-hosting-providers-in-2025
167. https://xcloud.host/top-10-cpanel-alternatives-for-server-management/ (written by a vendor)
168. https://lowendtalk.com/discussion/158632/directadmin-feedback-thread-feedback-wanted-to-help-improve-the-product/p45 (consulted; not cited above)

**Added in the gap list and blueprint check**
169. https://docs.cpanel.net/whm/account-functions/create-a-new-account/
170. https://docs.cpanel.net/whm/account-functions/manage-account-suspension/
171. https://docs.cpanel.net/whm/server-contacts/contact-manager/
172. https://docs.cpanel.net/whm/backup/backup-configuration/
173. (number not used)
174. https://docs.cpanel.net/whm/scripts/the-upcp-script/
175. https://docs.cpanel.net/knowledge-base/third-party/how-to-install-csf/
176. https://docs.cpanel.net/whm/plugins/configure-clamav-scanner/
177. https://www.aapanel.com/docs/Function/WPToolkit-Local.html
178. https://www.cloudpanel.io/docs/v2/introduction/
179. https://github.com/1Panel-dev/1Panel/blob/dev-v2/agent/app/service/website_utils.go (1Panel's source, read as text)
180. https://docs.directadmin.com/other-hosting-services/preventing-spam/incoming-spam.html
181. https://docs.cpanel.net/whm/service-configuration/nameserver-selection/
182. https://www.php.net/eol.php
183. https://docs.fossbilling.org/admin-guide/server-managers/others/
184. https://openpanel.com/docs/articles/extensions/openpanel-and-whmcs/
185. https://docs.whmcs.com/9-1/servers/server-modules/cpanel/ (listed as a server module in the WHMCS docs; its page text was not read)

**Sifruno** (repository `/home/user/sifruno`, read only)
- S1. `README.md` (origin/main b9780fa)
- S2. `AGENTS.md`
- S3. `internal/operator/README.md`
- S4. `internal/hostaccounts/README.md`
- S5. `internal/accesspolicy/README.md`
- S6. `internal/olsweb/types.go`
- S7. `docs/migration-design.md`
- S8. `web/src/shell/palette.ts`, `CommandPalette.tsx`, `AppShell.tsx`
- S9. `web/src/shell/pages.ts`
- S10. `docs/ux-workflows.md` and `docs/ux-workflows/admin.md`, `customer.md`, `model.md` (first read on the unmerged branch `claude/ux-nav-search`; merged into main by b9780fa with the same text)
- S11. `internal/budget/budget.go`
- S12. `cmd/panelctl`
- S13. `web/package.json` and `web/src/components/ui/`
- S14. `internal/hostweb` and `internal/hostwebruntime` READMEs
- S15. `docs/ux-audit.md`
- S16. PR #72 as merged in b9780fa: `CHANGELOG.md` ([Unreleased]), `web/src/shell/CustomerHome.tsx`, `web/src/WebsitesPage.tsx`, `web/src/Customers.tsx`, `web/src/WebsiteLayout.tsx`, `web/src/SiteBackups.tsx`, `web/src/lib/your-host.ts`, `web/src/lib/customer-routes.json`
