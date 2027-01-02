# Architecture

How Sifruno is put together: the programs and what each may do, the way a change takes, who reaches what, and where everything is kept. For a new contributor, and for the person who reviews the root broker.

Two rules shape the rest:

- **One program runs the changes that need root, from a fixed list.** Everything else asks it.
- **The server decides.** The pages hide what a login may not do; the panel's API and the broker refuse it, whatever a page sends.

## The parts

The program that runs as root has two names: the **root broker** in the code and in this guide, and the **Panel helper** in the panel and in the pictures.

![The panel runs without root and asks the Panel helper, the root broker, for one of a fixed list of actions; the helper sets up the web server, the websites, DNS, email and backups. A browser signs in to the panel, a billing system comes with an API token, and backups go to another server over SSH.](diagrams/architecture.svg)

| Program | Runs as | What it may do |
| --- | --- | --- |
| `sifruno`, the panel | `sifpanel`, no root, no capabilities | Serves the pages and the API, signs people in, decides who may do what, makes databases as a MariaDB admin, plans the nightly backups, asks Let's Encrypt for certificates, scans every website for malware once a week if an admin turned that on, and, only while an admin has turned AI help on, sends cleaned error log lines, with the website's PHP limits and versions, to the service the admin chose. What the model answers runs nothing: it may suggest a change, which an admin makes through the website's own routes. On a website where an admin turned that on, the panel sends such lines and raises a PHP limit by itself, within a ceiling, through the same broker operation. It can write only its own state and the folder for certificate checks |
| `hostbroker`, the root broker | root | Runs one of its fixed operations when the panel asks. It has no network port and no shell |
| `sifruno-files` | the website's own user | Started by the broker for the file manager, deploy from Git and reading `.htaccess`. Root opens no path inside a website for it |
| `sifruno-mailcopy` | a user that exists only while it runs | Started by the broker to add a mailbox's old mail. It reaches `127.0.0.1` only |
| `hostsetup` | root, by hand or from the installer | Prepares the folders the broker insists on, and checks them |
| `panelctl` | whoever runs it | The command line. It talks to the panel on the server itself, or works on files |
| `sifruno-update`, `sifruno-rollback`, `sifruno-uninstall` | root | Install a release, put the one before back, and take the panel off and keep the data |

The services beside them come from their own projects: OpenLiteSpeed with LSPHP, MariaDB, and restic, which is a program the broker starts, not a service. The firewall is AlmaLinux's own, firewalld. fail2ban, which blocks addresses after wrong sign-ins, and ClamAV, which looks for malware, are installed when an admin asks for them on the **Security** page. phpMyAdmin and Roundcube are PHP programs that OpenLiteSpeed runs, each as a system user of its own that no website and no other program shares. PowerDNS and Stalwart are there only on a server installed with `--dns` or `--email`, and Roundcube, the webmail, comes with Stalwart. A server installed with `--dns-second` has one more machine beside it, a [second name server](installation.md#second-name-server) that runs PowerDNS only and copies the zones with a key.

Without `--panel-host` the panel answers on `127.0.0.1:8080` only. With it, it also answers over HTTPS on port 8443, and phpMyAdmin on 8444, as an address of its own that shares nothing with the panel's. PowerDNS's API (`127.0.0.1:18053`) and Stalwart's (`127.0.0.1:18054`) are not reachable from outside, and only the broker holds their keys ([the two for Stalwart](#the-two-keys-for-the-mail-server)).

Webmail has an address of its own too: the mail server's name, on ports 80 and 443 with the mail server's certificate, served by OpenLiteSpeed beside the websites. It signs in to Stalwart as the mailbox, with the password the person typed, and has no key of Sifruno's. When the mail server's name is also a name of the panel's, webmail stays off, because a browser would send it the panel's cookies.

Beside DNS questions, the panel makes connections of its own only to what an admin set up: Let's Encrypt, GitHub for the latest release, the alert webhook, the programs that are told what happened, the email server, the service that AI help uses, the old server of a move, and the other Sifruno servers of the **Servers** page.

### Your other servers

![An admin's Servers page uses two tokens. With the Look only token this panel reads one answer from the other server while the page is open. With the Websites token it sends one fixed request when the admin clicks; the other panel checks it and its own Panel helper does the work.](diagrams/other-servers.svg)

An admin adds another Sifruno server with a token made there ([`internal/servers`](../internal/servers/)). The two tokens are kept apart, and the second one is never needed for looking:

| Token | What this panel sends with it | When |
| --- | --- | --- |
| Look only | One `GET /api/v1/look` | While the **Servers** page is open |
| Websites only, if the admin adds one | A few fixed, typed requests: read, find, suspend or resume a website, make a WordPress website, and read how far that is. Nothing deletes | On an admin's press |

Each request goes over HTTPS with a checked certificate and follows no redirect. No path and no body goes through from the browser, and a change is sent once: when no answer comes back, the page says that it is not known what happened and looks again. The other panel treats the request like any other with that token, and its own broker does the work. Revoking the token there ends it.

## The way of a change

![A change passes three checks in the panel and a fourth in the Panel helper, the root broker, before one fixed action runs, and Activity records it](diagrams/change-request.svg)

Say a customer changes the PHP settings of a website.

1. **Is this request ours?** It must name the panel's own host and come from the panel's own pages (`Origin`). Anything else is refused before a session is looked at.
2. **Signed in?** The session is read, and a change also carries the session's CSRF token. Without one: 401, or 403 for a wrong origin or token.
3. **Allowed?** Every route is in one table that says who may use it: admins only, any customer, or a customer for a website of its own. A route the table does not name is closed to customers. The answer is 403 for the route, and 404 for a website that is somebody else's, which is the same answer as for one that does not exist. This is checked twice, on arrival and again after the body is read, because a login can be turned off in between.
4. **Unchanged since the page loaded?** The page sends the website's revision, a number that every change raises. If it is not the current one, the answer is 409 and the page asks for a reload, so two people never overwrite each other unseen. A DNS change does the same with the zone's serial number.
5. **The broker checks again.** It answers one Linux user on its socket, the panel's, as the kernel names it. It reads strict JSON, checks every value and the revision itself, and refuses what does not fit. It does not trust the panel to have done any of this.
6. **Written down, then run.** A change to a hosting account goes into the broker's journal before it starts and again when it ends. The operation runs fixed programs by absolute path, with its own time limit, so a browser that gives up does not leave half a change.
7. **Recorded.** Activity gets one line: who, what, which website, and how it ended. A refused change is recorded too, as long as the panel knows who asked.

If the broker is stopped halfway, the journal says so at the next start. It then finishes the change, puts the old state back, or marks the account as needing recovery. Until that is settled the broker refuses further changes, to every account.

The code: [`internal/api/api.go`](../internal/api/api.go) is the gate, [`customer_routes.go`](../internal/api/customer_routes.go) the table, [`activity.go`](../internal/api/activity.go) the record, and [`internal/hostaccounts/http.go`](../internal/hostaccounts/http.go) the broker's list of operations.

### What the broker can be asked

Read from its routes. Each takes typed values, never a command:

- **Hosting accounts:** make, suspend, resume, delete, change limits, end an operation that was cut off, SFTP keys.
- **Websites:** put one live with a PHP version and disk limit, domains and redirects, folders with a password, blocked addresses, "Always use HTTPS", certificates, temporary HTTPS, PHP settings, the first page, WordPress and its updates, a test copy of one into a new website and back over the one it was made from, one sign-in to WordPress, Joomla or Nextcloud from a fixed list, an app in a container, cron jobs, logs, use.
- **Files:** the file manager, deploy from Git, both as the website's own user. A preview of a pull request is a hosting account of its own, with its own user and a password for the whole website.
- **Malware scanning:** install ClamAV, scan one website as its own user, move a file it found to quarantine, keep it, or put it back.
- **Terminal:** a shell in a live website, as its own user. The request holds the website and the size of the screen, nothing else.
- **DNS and email:** zones, records, signing; mailboxes, forwarders, room; a mailbox's automatic reply and where its spam goes; the mail queue: list what waits, try it again now, or remove it. The list holds who a message is from and to and why it waits, never its subject or text.
- **Backups:** storage, whether it refuses to delete, back up, restore, restore test, remove old ones, a copy of the server's own settings.
- **Web application firewall**, on a server installed with `--waf`: on or off for the server, Detect only or Block, and for one website off, single rule numbers off from a checked range, and the WordPress exclusions. The broker writes the module block into `conf/sifruno.conf` and the website's lines into its virtual host through `internal/olsweb`, tests them and restarts OpenLiteSpeed gently; the rules and the base file in `/etc/sifruno/waf` come from the installer. The broker reads the root-only audit log as it grows, keeps each website's recent matches with credentials and cookies hidden, and rotates the log at 16 MiB; the panel reads them through the broker, a customer's for their own websites only. An admin can keep customers from changing the firewall on their websites.
- **Firewall and sign-in blocking:** read what the firewall lets in, turn it on with the SSH port kept open, install fail2ban, turn blocking on or off for SSH and the panel, unblock an address, and the list of addresses never to block. No request names a port, a rule or a file.
- **Moves:** read an old server, copy one website, make its old mailboxes, export one as a cPanel backup file.
- **The server:** install a PHP version, start an update, restart one service of a fixed list (web server, databases, email, DNS, cron), read the end of a service's log or the server's warnings and errors. Of these services none can be stopped, turned on or off or have its settings changed here, and SSH, the panel and the broker itself have no restart.

For an app, the broker downloads one release from `update.joomla.org` or `download.nextcloud.com`, as the website's own user, over HTTPS and without following redirects, and unpacks it only when its SHA-512 is the one in [`apps.go`](../internal/hostaccounts/apps.go). A request names an app from that list and never an address.

[`internal/hostaccounts/README.md`](../internal/hostaccounts/README.md) describes each one, with its limits and what happens when it fails.

### What guards a website

![The firewall lets in only the open ports, and sign-in blocking has it shut out an address after five wrong sign-ins. The web application firewall looks at each request before a website gets it. A malware scan reads a website's files as that website's user, and a person moves what it finds to quarantine. An admin decides in the panel; the Panel helper does the part that needs root.](diagrams/security-layers.svg)

Each layer works without the others. The panel decides who may ask, and the broker does the part that needs root:

| Layer | What it does | Who may change it |
| --- | --- | --- |
| Firewall (firewalld) | Lets in only the ports opened in it, by the installer or by you. Before the broker turns it on, the SSH port is open in it; if that cannot be seen afterwards, it is turned off again | An admin |
| Sign-in blocking (fail2ban) | Five wrong sign-ins over SSH or to the panel within ten minutes shut an address out for an hour, and longer each time, up to a week. IPv4 only, and not for email, whose server has limits of its own | An admin |
| Web application firewall (ModSecurity with the OWASP Core Rule Set) | Looks at each request to a website, and writes down or blocks one that looks like an attack. Only on a server installed with `--waf`; off until an admin turns it on | An admin; a customer for its own websites, unless an admin keeps that |
| A Linux user for each website | A website that was broken into reads no other website's files | Nobody: it is how each one is made |
| Malware scan (ClamAV) | Reads one website's files as its own user, one website at a time. It only reports: a person moves a file to quarantine, which only root can open, and can put it back for 30 days | An admin; a customer for its own websites |

A scan runs with the website's own rights, so a program that controls the website can get in its way; then scan a copy from a backup. The **Security** page's "How safe is this server" goes over 14 settings, these among them, and says what to do ([`internal/securityadvice`](../internal/securityadvice/)). It reads and changes nothing.

### A terminal in the browser

The browser reads one long answer that shows what the shell prints, and sends what is typed in numbered requests, one at a time. So each keystroke passes the same gate as any other change: the session, the CSRF value, the origin and the admin rule. The panel ([`internal/siteterminal`](../internal/siteterminal)) holds the switch and the open terminals, each bound to the sign-in that opened it, and passes bytes between that answer and one connection to the broker. The broker starts bash in a scope of its own in the website's slice, with less than a cron job of the website has. Nobody in between keeps, logs or looks at the bytes. A side that is slow to read stops the shell from printing; nothing is stored for later. A program that takes nothing of what is typed for 5 seconds gets no more of it: the broker throws the rest away, says so, and types again only when the page has thrown away its own rest and answered. So nothing that follows a dropped part of a paste is typed. The page marks what a person typed apart from what the screen answers a program by itself, and only the first keeps a terminal open. When the answer is cut, for whatever reason, the terminal ends and all that ran in it.

The website's own programs can read such a terminal, and Sifruno does not claim otherwise. They run as the same Linux user: tried on Linux 6.18, another process of that user opened the terminal's `/dev/pts` file and attached to the shell with ptrace. A kernel with `kernel.yama.ptrace_scope` at 1 or higher refuses the second, never the first, and such a program can also change the `~/.bashrc` that the shell starts with. That is why the page says that no password of the server belongs in it.

What a website's program prints is not trusted by the page either: it can draw on the terminal's screen, but not make a link, change the page's title or write to the clipboard.

### AI assistants

![An AI assistant sends its API token to the panel. The gate lets it in or refuses; a tool from a fixed list makes one reading through the panel's own API with the same token. Log lines are cleaned of secrets, and the answer goes back marked as data. What the assistant passes on to its AI service has left the server.](diagrams/ai-assistant.svg)

An AI assistant asks at `/mcp`, in the Model Context Protocol ([`internal/mcp`](../internal/mcp)): the revision 2026-07-28, which has no handshake, and 2025-11-25 and 2025-06-18, which have one. Each request stands by itself: there is no session and no stream, and only tools are offered. While an admin has not turned it on, the address is one the panel does not know.

The only sign-in there is an API token. A browser's session is refused, so a web page that someone opens cannot use it, and the panel's checks of the host name and of `Origin` come first, as everywhere. Then each tool is a `GET` of the panel's own API ([`mcp_tools.go`](../internal/api/mcp_tools.go)), made inside the panel with the assistant's token and answered by the same handler from its first check on. So a token reads nothing through a tool that it cannot read through the API, a tool can make no other request, and a token is offered only the tools its scope covers. Error log lines go through the cleaning that AI help uses ([`internal/logclean`](../internal/logclean)) first.

What a website, its visitors or its domain's owner wrote is marked in every answer as data and not orders. That is a request to the model and no boundary: the boundary is that nothing here changes anything. An assistant that has other tools too can still be talked into using those.

A request may be 64 KiB, and a tool has 45 seconds and answers with 256 KiB at most. A token gets 30 requests at once and then two a second, and four tools run at a time for all tokens together.

### WordPress admin, signed in

The panel makes a secret of 32 random bytes and gives the broker only its SHA-256. The broker asks WordPress, through WP-CLI as the website's own user, for its address and its administrators, and checks that the address is one of the website's domains. Then it puts one PHP file with a random name into `public_html`, also as that user: [`wordpress_login.php`](../internal/hostaccounts/wordpress_login.php), with the SHA-256, the end of its minute and the WordPress user behind its last line. The browser opens that page with the secret behind a `#`, which no browser sends to a server, so it is in no access log and no Referer. The page takes it out of the address and posts it to itself. It takes those three away first, then compares, then starts WordPress without its theme and its ordinary plugins (those in `mu-plugins` still load) and lets WordPress make the session. The broker removes the file after three minutes, and one that it left behind when it stopped goes after it starts again.

The website's own user can read and change that file, and could catch the secret when it arrives. It gains nothing by that: the secret opens only this one WordPress, where that user can change everything already, and nothing of the panel's session goes to the website.

## Who reaches what

![An admin runs the whole server; a reseller, a customer and a customer's people reach only the websites they were given. A billing system, another Sifruno and an AI assistant come with an API token that opens only its own calls. Anyone may read the status page while it is turned on.](diagrams/people.svg)

| Who | Reaches | Made by |
| --- | --- | --- |
| Admin, up to 16, all equal | Everything | The first one with the server's access key, the others by an admin |
| Customer | Its own websites, 1 to 64 of them. Not: making, suspending or deleting them, plans, or turning DNS or email on. The website's plan can leave out more: Files and SFTP, Git, Backups, more domains, DNS records, Email, Databases, Cron jobs, Logs, the WordPress admin sign-in, WordPress updates | An admin, or the billing system on a client's first sign-in |
| Reseller | As a customer, and it gives logins to customers of its own, for some of its websites, and makes websites when an admin lets it | An admin, from a customer |
| Person | The websites of the customer it belongs to. It adds nobody | The customer or an admin, up to 10 for each customer |
| API token "Websites only" | The calls a billing module makes: list, make, suspend, resume, resize and delete websites | An admin |
| API token "Websites and client sign-in" | The same, and a sign-in link for a website's customer | An admin |
| API token "Full admin access" | The hosting parts of the API. Not: sessions, logins, settings, backup storage, restores, moves, Git, or changing a website's files | An admin |
| API token "Look only" | One reading for another Sifruno's Servers page: name, version, disk, memory, whether it runs websites, email and DNS, and each website's domain and state. Nothing else | An admin |
| An AI assistant at `/mcp`, where an admin turned that on | The readings that its API token may make, in a form for assistants. It changes nothing | An admin, with one of the tokens above |
| Anyone, without signing in | The sign-in page and its brand, a setup or sign-in link they were given, and, while an admin has it on, the status page: `GET /api/v1/status-page`, shown at `/status` | Nobody |

The status page's route is the only reading of the server that is open. The gate in `internal/api/api.go` answers it before it asks who is there (`status_page_public.go`), from memory, with a limit for each address. While the page is off the gate does not know the address.

The access key opens the panel on the server itself only: for the first admin, and to get back in. An admin can view the panel as a customer; it then has that customer's rights, and Activity names both.

[`internal/operator/README.md`](../internal/operator/README.md) has the rules: passwords, codes, passkeys, how long a session lasts, and what ends one.

### The two keys for the mail server

The broker has two API keys for Stalwart in `/etc/sifruno/mail`. The installer makes them, each for an account of its own that has no password and no mailbox's mail. Both are taken only on `127.0.0.1:18054`, only from this server, and only together with the client certificate in the same folder. The folder is root's alone. The broker uses each key for its own job, and when Stalwart refuses one it does not try the other.

| Key | For | Cannot |
| --- | --- | --- |
| `api.key` | Domains, mailboxes and their passwords, forwarders, DKIM keys; the mail queue; loading a new certificate | Read mail in a mailbox, change the server's settings, read or set a mailbox's automatic reply |
| `settings.key` | A mailbox's automatic reply, its lists of senders and its mail rules, in every mailbox | See below |

The right to list the mail queue has a second effect in Stalwart 1.4.0: with it, `api.key` could also fetch the stored text of a message that waits to leave the server. Stalwart has no narrower right. The broker never asks for it: its list names the envelope's fields one by one, without the text's id, and it has no operation that fetches one.

Stalwart lets an account change another one's reply only with the right `impersonate`. That is why the second key exists: with this right in the first role, one key could do everything. `SETTINGS_PERMISSIONS` in [`stalwart-setup.py`](../scripts/install/email/stalwart-setup.py) lists all thirteen rights it has, each with the line of Stalwart 1.4.0's source that asks for it. What follows was read in that source:

- **It can** read and change the reply, the senders and the rules of every mailbox. A rule can throw mail away, move it or answer it; it cannot pass mail on.
- **It can also**, because of `impersonate`, put a file for upload into any account, fetch a stored file whose full id it knows (nothing it may ask tells it a message's id), and read a mailbox's name and addresses over WebDAV.
- **It cannot** list or read mail or folders, send mail, sign in to IMAP, SMTP, POP3 or ManageSieve, read calendars, contacts or files, or see or change accounts, passwords, roles, keys, domains or settings. Each of these asks for a right the role does not have.
- **If Exchange were on, it could do everything a mailbox's owner can, in every mailbox:** read, send, delete. Exchange's own impersonation asks for that one right and then works with the mailbox's rights, so no right left out of the role stops it; only the setting does. Stalwart has Exchange off unless someone turns it on. The installer writes it off each time it sets the mail server up, and stops if it reads anything else; each run of it checks the running server too. The broker checks as well: before each request with this key it asks Stalwart, without the key, for Exchange's address, and uses the key only when the answer is that there is none. Otherwise it refuses, and says to run the installer again. That keeps the broker from using the key then; it does not make the key harmless. Do not turn Exchange on while this key exists.

Root can read the mail on the disk without any key. So these limits are not there against a stolen root: they are there so that a mistake in the broker's code for these settings cannot read, send or delete mail.

## How a website is laid out

A website is one hosting account:

- **A Linux user** with a number from 20000 to 60000, no password and no shell. Its home is `/home/USER`, mode 0750, and its files are in `public_html`. The web server gets read access to that folder by an ACL.
- **A systemd slice**, `user-NUMBER.slice`, that limits all its processes together: 100 processes, 1 GiB of memory, one CPU, and 50 MiB and 2,000 operations a second on the disk, unless a plan says otherwise. PHP, cron jobs and SFTP sessions count; the web server, MariaDB and email do not.
- **A disk limit**, an XFS quota for the user, 1 GiB unless chosen otherwise.
- **An OpenLiteSpeed virtual host** in `/usr/local/lsws/conf/vhosts/sifruno-uNUMBER`, with PHP of its own that runs as the user. The broker writes it from its records, tests it, and puts the old one back when the test fails. It never edits the main `httpd_config.conf`.
- **Databases** named `USER_…`, each database user limited to 25 connections. The databases are the panel's work, not the broker's.
- **An app in a container**, if an admin set one up on a server installed with `--containers`. It takes the place of PHP and `public_html` at the website's domain. Podman runs the image without root, as the website's user in its slice, from the unit `sifruno-app-NUMBER.service`, which only the broker writes. The container has one user, no capability, a read-only image and a network of its own; no port of the server leads to it. OpenLiteSpeed reaches it through a socket in `/run/sifruno-apps` that only its own user may open, and a small systemd proxy carries the request on. The web server knows the app by a random name that only root can read, because one website's `.htaccess` may send requests to any such name.
- **A certificate** in `/etc/sifruno/tls`, logs outside the home, and a page cache in `/var/lib/sifruno-lscache`.

SFTP keys lie in `/etc/sifruno/ssh/authorized_keys`, where the website's own user cannot change them.

### Making one

![The New website wizard's steps: a missing certificate leaves the site on http and is asked for again later; any other failed step removes what the job made](diagrams/new-website.svg)

The New website wizard is a job of the panel's, outside the request that asked for it. It makes the hosting account, puts the site live, asks for a certificate, makes the database, and installs WordPress, Joomla or Nextcloud or adds a first page.

A certificate that cannot be had does not stop it. The website is made on http, the step says why and what to do (most often: the domain does not point here yet), and the panel asks again by itself, at most every 6 hours. Any other failed step undoes the job: the panel removes the database, its user and the hosting account that this job made, and nothing else. What it could not remove, it names.

A test copy of a WordPress website is the same job with another last step. Before it makes the account, the broker looks whether that WordPress can be copied and how much room it takes; at the end the broker fills the new website from it. Each step there runs as one of the two websites' users: the files go through a pipe from a `tar` that reads as the one to a `tar` that writes as the other, and the database is read and loaded with two temporary MariaDB users, each for one database. Until WordPress says that it is the copy, the new website answers 503. A copy that does not finish is taken away like any other failed job; what could not be removed is tried again until it is gone, also after the panel restarts. `copy-jobs.json` beside the jobs says which website each copy was made from.

Putting a test copy live is a job of the website's backups (`internal/sitebackups/put_live.go`), because it starts with one and ends with one when it fails. It looks at both websites, makes a fresh backup of the live one, writes down in `site-backups.json` what it is about to do, and asks the broker to fill the live website. The broker adds the copy's closed folders to the website's own, makes the website answer 503 from its own `wp-config.php`, keeps a dump of its database as it is then, fills the database and the files as the two websites' users, sets the addresses, and puts that `wp-config.php` back byte for byte last. `public_html` itself stays the same folder. The broker takes the server's one backup lock before it closes the website and keeps it for that website until the job is over, so a closed website waits for no other backup. Whatever stops the filling, the job asks the broker to put the website back, and asks again for up to an hour, or for as long as the broker is still at it: what was replaced comes back, the files from the backup and the database from that dump. A panel that restarts finds the job in the file, asks the broker how far it came, and does the same, unless the copy is live by then. When the website cannot be put back, the page says so, says whether visitors can open it, and has a button to ask for it again; the panel also asks the broker every minute how the website is (`put_live_again.go`), corrects what the page says, and tries again by itself while the website is closed and has not been open since. One that has been open is put back only when a person who saw it open asks, and a live copy whose home page fails only in the first try; the broker checks both as it acts. An open one is closed for that only once its files are unpacked from the backup. Until it is whole no other copy goes over it, and while it is closed no backup is made of it. The panel's record says which website is the copy of which, and the login must have both.

The jobs a website goes through after that have pictures of their own: [moving one here](diagrams/move-website.svg), [backing up and restoring](diagrams/backup-restore.svg), [deploying from Git](diagrams/git-deploy.svg), [previews of pull requests](diagrams/git-previews.svg) and [the way of its email](diagrams/email-path.svg).

## Where state is kept

| Where | What | Who can read it |
| --- | --- | --- |
| `/var/lib/sifpanel/state` | The panel's state: `operator/` (admins, customers, tokens, sessions), `activity/`, `plans/`, `alerts/`, `webhooks/` (the programs that are told what happened with their addresses and signing secrets, and the messages that wait), `outmail/`, `customer-mail/` (whether customers are emailed about disk space and about failed cron jobs, and who was; whether they may ask for a link for a new password), `servers/` (other servers and their tokens: `servers.json` for looking, `manage.json` for managing websites there), `php-limits/`, `terminals/` (one switch), `mcp/` (one switch: AI assistants), `ai-help/` (the service and its key), `ai-help-automatic/` (where AI help raises PHP limits by itself, and what it did), `host-contact/`, `brand/` (the name, logo, support link and accent colour that customers see: the server's, and each reseller's own), `customer-notice/`, `customer-requests/` (what customers asked their host for, and the answers), `reseller-requests/` (the same for the customers of resellers), `status-page/` (whether the status page is on, and its messages), `security-advice/` (the security checks an admin set aside, and why), `suspend-notes/`, `admin-notes/`, `wizard/` (jobs, so which websites there are), `dbmap.json` (whose database is whose), `own-certificates/` (which websites use a certificate of their own, without its key), `malware-weekly/` (the weekly scan), `mail-moves/` (old mail that is being copied), `git-deploys/`, `git-previews/` (the previews of pull requests there are, and the password that opens each website's), `acme/` and `tls/` (certificates), `resource-use/` and `usage-days/` (each website's CPU and memory, and its disk use and traffic by day) | `sifpanel` |
| `/var/lib/sifpanel/db-admin.cnf` | The panel's MariaDB login | `sifpanel` |
| `/var/lib/sifruno-broker` | The broker's journal and accounts (`hostaccounts.db`), `apps/`: each app in a container, with its variables in a file of their own, and `backup/`: the storage's SSH key and the backup password | root |
| `/etc/sifruno` | `install-options`, SFTP keys, websites' certificates, the keys for PowerDNS and Stalwart and the DNS transfer key, the settings of phpMyAdmin and webmail | root, or the one service that needs a file |
| `/home/USER` | A website's files | the website's user |
| `/home/.sifruno-quarantine` | Files moved out of websites after a malware scan, for 30 days | root |
| `/var/lib/mysql` | Databases | MariaDB |
| `/var/lib/pdns`, `/var/lib/stalwart` | DNS zones; mail | PowerDNS; Stalwart |
| `/var/lib/sifruno-webmail` | What webmail keeps of a mailbox: contacts, settings, open sign-ins. No mail | `sifwebmail`, webmail's user |
| `/var/lib/sifruno-rollback` | The releases kept to go back to, with the panel's and the broker's state | root |
| The backup storage, on another server | Websites and their databases, and a nightly copy of the panel's and the broker's state, encrypted. With an ordinary SFTP storage root here can delete them; with [storage this server can only add to](installation.md#backups-this-server-cannot-delete) it cannot | whoever has the backup password |

There is no database server for Sifruno's own records: the panel keeps small files, each replaced whole, and the broker one [bbolt](https://github.com/etcd-io/bbolt) file. Website IDs and revisions come from the broker; who owns a website, what each plan holds, and Activity are the panel's.

On storage this server can only add to, the limit is the storage server's own, and the broker tests each night that it holds:

![The Panel helper sends encrypted backups with an SSH key that starts only rclone on the storage server. rclone adds new files and refuses to delete or change one. A nightly check tries that and says Locked, or Not locked when it was not refused. Old backups are removed on the storage server itself.](diagrams/add-only-backups.svg)

[Rebuild on a new server](installation.md#rebuild-on-a-new-server) says which of these come back from the backup storage and which do not.

## What runs by itself

All of these are part of the panel, so they stop with it. The ones that need root ask the broker, as a person's click does.

| Job | How often |
| --- | --- |
| Backups: the server's own settings, then every live website | 02:30 server time, every night |
| Check that storage this server should only add to refuses its deletes | Every night, before the backups |
| Remove old backups (on such storage the storage server does it, and this server cannot), and restore one website as a test | Once a week, after a complete night |
| Certificates of websites, the panel and the mail server | Looked at twice a day, renewed 30 days before they end |
| Deploy new Git commits, where a website has that on | Every 5 minutes, less often after a failure |
| Make, update and remove previews of pull requests, where a website has them on | Every 5 minutes, less often after a failure |
| Scan every website for malware and email what was found, where an admin turned that on | Once a week |
| CPU and memory of each website | Every minute |
| Disk use and traffic of each website, written down by day and by month | Every 15 minutes |
| Alerts | Every 5 minutes |
| Look at the services for the status page, where an admin turned it on. It reads the panel's own list of services and asks the web server on this server for an answer; it does not ask the broker | Every 30 seconds |
| Email customers whose website is almost full, where an admin turned that on | With the alerts |
| Look for PHP limits that were hit, on websites where an admin let AI help raise them | With the alerts |
| Copy the old mail of moved mailboxes | Until nothing is left |
| Remove temporary phpMyAdmin logins | Every minute |

The broker has some of its own, and they go on without the panel:

| Job of the broker | How often |
| --- | --- |
| Run the malware scans that wait, one at a time | When one is asked for |
| Delete files that were in quarantine for 30 days, and finish a move into or out of it that was cut off | Every hour |
| Remove the one-time pages of WordPress sign-ins | Every minute |
| Read the web application firewall's log into each website's recent events | Every 10 seconds |
| Apply the rules of changed `.htaccess` files | After a change |
| Stop "Always use HTTPS" when a certificate ends | At that time |
| End moves that were left open, with their keys, and remove export files that expired | Every 30 minutes |
| Empty the trash of deleted websites | After a delete, and again while something is left |
| Ask the mail server again when it could not turn a suspended website's mailboxes off or on | Until it has |
| Give webmail the mail server's certificate | After each change |
| Check the list of zones for the second name server | Every hour, and every 30 seconds after a failure |

Each waits for its turn like a request from the panel where it changes an account. Stalwart's nightly copy is a systemd timer.

## What is frozen or being replaced

Some code is older than the plan above. It gets bug fixes only:

| Code | State |
| --- | --- |
| `internal/whmapi`, with `hostpkgs` and `compat` | A WHM-compatible API. Frozen: bug and security fixes only. It answers on the server itself only, and nobody without a token of its own, made with `panelctl whm-token` |
| `internal/mailhost`, `dnshost`, `tlshost`, `backuphost` | Behind that API. Replaced by Stalwart, PowerDNS, lego and restic |
| `internal/hostweb`, `hostwebgeneration`, `hostwebpreview`, `hostwebruntime` | Apache with PHP-FPM, the "Compat" tier. Previews and checks, no live website |
| `internal/sites`, `trail`, `budget` | The first model: static sites with their own backups, still under **More** in the menu; file checkpoints; an AI spending limit that nothing spends from |

## Which folder holds what

| Folder | What is in it |
| --- | --- |
| [`cmd/`](../cmd) | One folder for each program |
| `internal/api` | The panel's API: routes, the gate, the customer table |
| [`internal/operator`](../internal/operator/README.md) | Sign-in, admins, customers, people, resellers, API tokens, sessions |
| [`internal/hostaccounts`](../internal/hostaccounts/README.md) | The root broker and the panel's client for it |
| `internal/olsweb`, `htaccess` | OpenLiteSpeed's configuration from typed values; `.htaccess` turned into it |
| `internal/wizard`, `acme`, `panelcert` | The New website and move jobs; websites' certificates; the panel's own |
| `internal/dbhost`, `phpmyadmin` | Databases; one-click sign-in to phpMyAdmin |
| `internal/sitefiles`, `gitauto`, `gitpreviews` | The file helper, with Git; automatic deploys; previews of pull requests |
| `internal/siteterminal`, `termwire` | Open terminals and their switch; the frames between browser, panel and broker |
| `internal/sitebackups`, `panelstate` | When backups run; the copy of the panel's state |
| `internal/cpsource`, `whmsource`, `cpmove`, `dabackup`, `cyberbackup`, `pleskbackup`, `sitesource`, `sitemodel`, `migrateverify`, `keyinstall` | Moves: reading a cPanel server, its WHM, a cPanel, DirectAdmin, CyberPanel or Plesk backup file, another Linux server; the model they share; the comparison before the switch; the move's key |
| `internal/mailmove`, `mailcopy`, `rsynclist` | Moving old mail |
| `internal/zonefile`, `dnssecond` | Reading a DNS zone file; asking the second name server whether it has the current zones |
| `internal/servers` | Your other Sifruno servers: the list, asking them for what the **Servers** page shows, and the fixed changes an admin makes to websites there |
| `internal/malwareweekly`, `owncert` | The weekly malware scan: its switch, its rounds and its emails; what the panel knows of certificates people installed themselves |
| `internal/alerts`, `outmail`, `spacemail`, `cronmail`, `resetmail`, `netguard`, `activitylog` | Alerts; email through your SMTP account; the emails to customers whose website is almost full, to those with a failed cron job and to those who forgot the password; the rule for which addresses the panel may connect to; the activity record |
| `internal/aihelp`, `aiauto`, `logclean` | AI help: its settings, the connection to the chosen service and the form of a suggested change; the record of where it raises PHP limits by itself, which log lines are new and how often it may; taking secrets, addresses and names out of log lines |
| `internal/mcp` | The protocol of AI assistants: what a request may be, the form of tools and answers, the limits, and the switch |
| `internal/plans`, `phplimits`, `hostcontact`, `brand`, `customernotice`, `customerrequests`, `statuspage`, `suspendnote`, `adminnote`, `securityadvice`, `siteuse`, `usagedays`, `serverinfo` | Plans; what customers may change in PHP; the host's contact; the brand customers see; the notice to customers; what customers ask their host for, the admin or their reseller, and the email about it; the status page and the watch of its services; suspend reasons; the admin's own notes of websites; the security checks and those set aside; CPU and memory; disk use and traffic by day and by month; the server's readings |
| `internal/platform`, `evidence` | Which systems the code is for, as `panelctl` and the API report it; reading older test captures in `panelctl`. Neither touches a website |
| [`internal/accesspolicy`](../internal/accesspolicy/README.md) | An access policy from before there were customers. No program uses it |
| `internal/updates`, `version`, `securestate` | Releases on GitHub; which version this is; private files on disk |
| [`web/`](../web/README.md) | The panel's pages |
| [`integrations/`](../integrations) | The WHMCS module and the FOSSBilling server manager |
| `scripts/install`, [`scripts/devvm`](../scripts/devvm/README.md), `scripts/ci` | The installer and release build; the dev VM and its proofs; the checks and the release |

## For a reviewer

These parts are read line by line by a person before a merge, and their commits say "needs human review":

- **the root broker:** `cmd/hostbroker` and `internal/hostaccounts`. Start at `http.go`, then follow one operation to its `store_….go` file and from there to the program it runs;
- **sign-in:** `internal/operator`;
- **permissions:** `internal/api/customer_routes.go` and `plan_tools.go` (what a website's plan leaves out), `status_page_public.go` (what anyone may read), the token rules in `internal/api/sites.go`, and `mcp.go` with `mcp_tools.go` (what an AI assistant may read);
- **credentials:** the mail server's two keys and their rights in `scripts/install/email/stalwart-setup.py`, the backup password and keys in `internal/hostaccounts/backup…`, the WHM login of a move, the SMTP account in `internal/outmail`, the AI service key in `internal/aihelp`, the tokens of other servers in `internal/servers`, and the key and the check of storage this server can only add to in `internal/hostaccounts/backup_lock….go`;
- **what an admin turns on to guard the server:** `security….go`, `malware….go` and `store_firewall.go` in `internal/hostaccounts`;
- **accounts made without a person:** `internal/gitpreviews`, which makes and deletes the accounts of previews;
- **the switch of a moved website:** `internal/migrateverify` and `internal/wizard/migrate.go`.

[Reading guide for a reviewer](review-guide.md) puts the whole code in an order to read, with what must hold at each stop.

Questions worth asking of a new broker operation: can a website's own user change what root is about to open? Is every value checked before the journal? What is left when it is stopped in the middle? Does the refusal say what to do?
