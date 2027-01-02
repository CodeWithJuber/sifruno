# Changelog

## [Unreleased]

### Added

- **Tell other programs.** Under Settings, an admin can add up to 5 addresses of
  their own programs, such as billing, chat or automation. The panel sends each a
  signed message when a website is created, suspended, resumed, deleted or gets
  another plan, when a customer is added, turned off or on, or removed, when a
  backup or restore fails, and when a restore finishes. Messages are signed as the
  Standard Webhooks specification says, and are tried again for about 11 hours.
  See [Tell other programs what happened](docs/installation.md#tell-other-programs-what-happened).
- **Old PHP versions are marked.** New website, a website's Settings, **Change PHP
  version** for several websites and the New website form for another server mark
  the versions that get no more security fixes, such as 8.1 and 8.2. New website
  starts with one that still gets them, and installs it first when the server has
  only old ones. The old ones stay a choice for a website that needs them. The
  Overview of a website that runs one says so, to its customer too.
- **A reseller's customers can ask their host in the panel.** They have "Ask your
  host" on a website's Overview, as your own customers do. The request goes to the
  reseller, which has a Requests page of its own to read and answer it, with the
  number of open ones in its menu and an email for a new one. The admin's page has
  none of them, and the customers are not told that their host is a reseller. See
  [What customers ask you for](docs/installation.md#what-customers-ask-you-for).

### Fixed

- **A backup storage that answers is no longer called "not reached".** Now and
  then, the nightly look at whether this server could delete its own backups
  gave up between two questions and showed **Not known** until the next night.
- **A busy server says that it is busy.** While a long job held the websites, a
  page that had waited too long said that the hosting accounts wait for a check,
  or that somebody changed them outside Sifruno, and sent you to a log that named
  no fault. It now says that the server was busy, that nothing was changed, and
  to try again in a minute.
- **A slow server knows which services start with it.** Systemd can take some
  seconds to list them, and the panel stopped waiting after three: Services then
  showed no start type, and an AI assistant was told that the services are not
  known. The panel now waits up to 20 seconds, beside its other readings.
- **A restart no longer delays the certificate of a new domain.** A domain added
  within an hour of a website's last certificate request gets its own when that
  hour is over. A panel that restarted in between forgot this and came back up to
  12 hours later; now it keeps to the time its log named.
- **Move a website says more when a proxy gives up.** When a proxy in front of the
  panel ended the wait for a slow old server, the page sent you to the log of this
  server. It now says to check the old server's address, port and firewall.

## [0.9.12] - 2027-01-02

A customer who forgot the password can choose a new one, a database can be
downloaded, and updates and backups recover from more kinds of interruption.

### Added

- **Download a database.** The menu beside each database on a website's Databases
  page has "Download database", which saves it as one compressed SQL file with its
  views, triggers, procedures and events. The file goes straight to the browser,
  and no copy stays on the server. Activity notes each download.
- **A customer who forgot the password can choose a new one.** The sign-in page
  has "Forgot your password?", which emails a link to the address you keep for
  that customer. The link works once, for an hour, and the new password is saved
  only with a code from the customer's own authenticator app, so the email alone
  lets nobody in. It is off until you turn on **Links for a forgotten password**
  in Settings, Alerts. See
  [When a customer forgot the password](docs/installation.md#when-a-customer-forgot-the-password).

### Fixed

- **An update whose new version starts and then stops goes back by itself.** The
  update took the first answer of the Panel helper and the panel for success.
  A helper that ended a moment later left the server without one. Now both have
  to stay up for 10 seconds, or the version from before comes back.
  `sifruno-rollback` checks the same before it says that it worked.
- **A restart of the panel no longer delays an alert.** An alert that was on its
  way by email or to the webhook when the panel stopped was noted as the mail
  server's or the receiver's fault, and the email waited at least 5 minutes. The
  panel now sends it at its next start.
- **A setup link opens when somebody is signed in to the same browser.** The
  page took the secret out of the address, and then said that it needs the whole
  link once the panel had found out who is signed in. The one-click sign-in link
  from a billing system had the same fault.
- **A server that stopped in the middle of the weekly clean-up or restore test
  goes on making backups.** The run that was cut off left its lock on an SFTP
  backup storage. Until the next weekly clean-up no backup was made then, and a
  website's list of backups did not open. The Panel helper now takes such a lock
  away the first time it uses the storage after its start. A lock that a running
  program holds stays.
- **The weekly clean-up and restore test run again after they were cut off.** They
  were noted as done when they began, so a restart in the middle left them out
  until the week after. The next night now runs them, three times in one week at
  most.
- **A deleted website no longer holds up the backups of the others.** When
  putting a test copy live had stopped halfway and the website was then deleted,
  every start of the Panel helper in the next eight hours kept all backups,
  restores and changes to the backup storage waiting for ten minutes.
- **Restoring one file says why it could not look at the website.** The dialog
  shows what the website has now beside what the backup has. When that could not
  be read it said only "The panel could not look", until you opened it again. It
  now asks a few more times by itself, then gives the reason and a "Look again"
  button.

## [0.9.11] - 2027-01-02

A deleted file can be put back, a cron job can be started at once, and the panel
has a button for a Panel helper that stopped.

### Added

- **Run now for a cron job.** Each saved job has a button that starts it once,
  as the website's own user, without waiting for its time. The page shows that it
  runs and then how it went. A job that runs is not started a second time, and a
  run started this way ends after 15 minutes. In the API:
  `POST /api/v1/websites/sites/{account_id}/cron/run`. See
  [Run a cron job now](docs/installation.md#run-a-cron-job-now).
- **The file manager has a trash.** Deleting a file or folder moves it to the
  website's trash, from where **Put back** returns it to its place, never over a
  file that is there now. **Delete for good** is the second choice. The trash
  counts against the website's disk quota, and what is in it for more than 30 days
  is removed when the file manager is next used on that website. Programs that
  call the API still delete for good unless they send `"trash": true`. See
  [Deleted files and the trash](docs/installation.md#deleted-files-and-the-trash).

### Changed

- **A stopped Panel helper can be started from the Updates page.** When it does
  not answer for 3 minutes, the page has a button, **Start the Panel helper**: the
  panel restarts, and the server starts the helper with it. The page also shows the
  command that does it on the server, and the one that shows why a helper does not
  start, each with a button that copies it. In the API:
  `POST /api/v1/updates/helper`.

## [0.9.10] - 2027-01-02

Customers can do more by themselves, and ask you for the rest from inside the
panel. If 0.9.8 is on a server whose panel opens from other computers, its Update
button cannot work: follow
[Going on from 0.9.8](docs/installation.md#going-on-from-098) first.

### Added

- **Customers can check their own WordPress website for updates** and install
  them from its Overview, after a backup. Plans have a new entry, **WordPress
  updates**, which is on for every plan, also existing ones. Before going back to
  an older release, tick it on each plan.
- **A page for one customer.** On **Customers**, a customer's username opens a page
  of its own: details, last sign-in, websites with their state, plan and disk, the
  people who sign in for it, a reseller's customers, and the last ten changes.
  Every action of the customer's row is in the menu at the top.
- **Activity for one customer.** **All activity** on that page opens **Activity**
  with that customer's changes and sign-ins alone. In the API,
  `GET /api/v1/activity` takes `customer=USERNAME`. It starts with the making of
  its login, and of the websites it has when they were made with **New website**,
  and has each time an admin started to view the panel as it. What an earlier
  release recorded of the login and the viewing does not name the customer, and so
  is not in it.
- **An old web server shows on the Security page.** "How safe is this server" now
  also looks at the version of OpenLiteSpeed. One with known security holes needs
  work, and the check names the command that updates it. Sifruno leaves a web
  server that was installed before it, or long ago, at its version.
- **A website's cron jobs say how their last run went.** The **Cron jobs** page
  shows when each job last ran and whether it worked, failed (with its exit
  code and the last lines it printed), was stopped or still runs, and the
  website's **Overview** names a job that failed. Jobs saved before this
  update run on as before: press **Save them again** on that page once, and results are kept from each job's next run on. What a failed job
  printed can hold a password, and everyone who can open the page can read it.
  Going back to an earlier release keeps the jobs running and keeps no results.
- **Customers can ask their host for more.** On a website's **Overview**, **Ask
  your host** sends a short request: more disk space, more mailboxes, another PHP
  version or something else. The admin finds it on the new page **Requests** and
  answers done or declined with a note, and the customer reads it in the same
  place. While alerts by email are on, a new request is emailed, at most once an
  hour. The customer can be emailed that there is an answer. A reseller's customers
  still use the reseller's contact details.
- **Customers can be emailed when a cron job of their website fails.** Turn it on
  in **Settings**, **Alerts**; it is off at first and needs the outgoing email
  account. One email names the jobs of a website that began to fail, with their
  schedule, time and exit code, at most one a day for a website. The command and
  what it printed are never in it, because they can hold passwords.

### Changed

- Choosing a customer in the search opens its page, no longer the filtered list.

### Fixed

- When the websites cannot be read on **Customers**, an admin no longer reads
  "Your websites could not be loaded", which is meant for a customer.
- **Put this copy live** no longer shows its button before both websites are read.
  Pressed that early, it did nothing and said nothing.
- **Putting a test copy live, files only, names the link that stops it.** When the
  uploads folder, or something in it, is a link that leads elsewhere, nothing is
  changed, as before; the page now says which link.
- **Update all** for WordPress says that the update is starting until the server
  has taken it. It said "Backing up the website" from the press on, although
  reloading the page at once meant that no update ran.

## [0.9.9] - 2027-01-02

A repair of 0.9.8 for servers whose panel opens from other computers, those
installed with `--panel-host`. Update to this release, not to 0.9.8. If 0.9.8 is
on such a server already, follow [Going on from 0.9.8](docs/installation.md#going-on-from-098)
first: until then its Update button cannot work.

### Added

- **An update that does not work goes back by itself.** When the new release's
  Panel helper or panel does not start, the installer puts the release from before
  back: programs, units and options. Websites keep running and the panel's records
  stay. **Updates** says that the server went back and what stopped the update.
  Before, the server stayed on the release that did not work until somebody signed
  in over SSH.

### Fixed

- **The Panel helper starts again after the update.** 0.9.8 gave the helper a new
  start option on servers with `--panel-host`, and the helper refused to start
  because its records did not have it. The panel opened, but websites could not
  be listed or changed ("The server did not answer with the hosting accounts")
  and **Updates** waited for the Panel helper. Websites and their files were not
  touched and kept running.
- **Search finds a website's malware scan.** Typing "malware" or "virus" with a
  website's name opens the scan on its **Protection** page. Before, only the
  server's Security page came up.
- **`get.sh --help` names every option** of the installer: `--dns-second`,
  `--containers`, `--waf` and `--protect-signins` were missing from the list.
- `sifruno-rollback`, and running the installer again, work right after a release
  that did not start. systemd refused the start for up to five minutes because of
  the failed ones before.
- **Updates** no longer says that the new release "is installed" while the update
  is still going on, and it shows an update that ended with an error also when the
  panel already is the new release.

## [0.9.8] - 2027-01-02

**Do not install this release on a server with `--panel-host`: its Panel helper
does not start there. Take 0.9.9.**

A status page, previews of pull requests, a test copy that can go live, your own
brand, AI assistants that can ask about your websites, the panel in Arabic, and
the firewall on AlmaLinux 9.9.
After an update the **Security** page shows its score and **Server** has the mail
queue; everything else waits until somebody turns it on. There is nothing to do
before you update. With 0.9.7 on AlmaLinux 9.9, update first and turn the
firewall or sign-in blocking on afterwards.

### Added

- **Put a test copy live.** A test copy's page and its website's page have
  **Put this copy live**: the website is filled from the copy. Choose
  **Everything**, files and database, or **Files only**, which leaves the
  website's database and uploads alone. The dialog says what is lost on the live
  website with each: with Everything, every order, comment and post that came
  since the copy was made. The website is backed up first, so backup storage must
  be set up; it reads "being updated" (503) only while it is filled, and keeps its
  domains, certificates, database password, protected folders, PHP version, email
  and DNS. When a step fails, or the panel restarts, the website is put back by
  itself: its files from that backup, and its database with every order that came
  until it was closed. If that cannot be done yet, the panel goes on trying, and
  the page has **Put the website back**. A website that somebody has opened
  meanwhile is never changed by itself: you put it back, or choose **Keep it as it
  is**. Afterwards the page leads to that backup, which is the way back. Whoever
  has both websites can do it, customers too. It is tested, but it has not run on a
  whole server with a real website yet: try it first on a website that may break.
- **The panel in Arabic, laid out from right to left.** Choose العربية as the
  language on your account page. The menu moves to the right, and lists, forms,
  menus and arrows follow. The same screens are translated as in Roman Urdu and
  Hindi: the sign-in screen, the menus, the customer's Home, the Websites list
  and the names of actions in search. The other screens are still in English and
  read correctly in the right-to-left page; domains, paths, commands and log
  lines stay from left to right. Counts take the right Arabic plural, and search
  takes Arabic words with or without the hamza. No native speaker has checked
  the Arabic yet ([docs/translations.md](docs/translations.md)).
- **Your own brand.** Under **Settings**, **Brand customers see**, an admin sets
  a name, a PNG or WebP logo, where customers get help and an accent colour.
  Customers and the sign-in page then show it in place of Sifruno, and the
  email with a setup link names it; admins keep seeing Sifruno. A reseller sets
  its own on **Account**, which only its customers see, in place of yours. One
  press removes a brand again. With none set, nothing changes.
- **Mail queue.** Under **Server**, **Mail queue**, an admin sees the messages
  that wait to leave the server: from, to, whose mailbox or website, size, since
  when, the next try, and in plain words why each was not delivered yet. Who
  sends most is at the top, so a mailbox somebody broke into is found without
  SSH. An admin can have messages tried now or removed, one or many at once, and
  open the website's Email page to give the mailbox a new password. Subjects and
  texts are never read. On a server that hosts email, the update gives Sifruno
  the right to manage the queue.
- **Previews of pull requests.** For a website that takes its files from Git, an
  admin can turn on previews under **Files**, **Deploy from Git**. Each pull
  request from a branch of the same repository then gets its files at an address
  of its own, behind a password, with no DNS record to make. It follows the
  branch, and goes when the branch is deleted or after 14 days without a commit.
  A pull request from a fork never gets one. A preview has its own Linux user
  and cannot read the website's files; it has no database. Before going back to
  an older release, turn previews off: `sifruno-rollback` refuses a release
  whose Panel helper could not read this server's records, and changes nothing.
- **Manage websites on your other servers.** The **Servers** page now says what
  each server runs: websites, email and DNS, as that server reads it from its
  own services. With a second token, **Websites only** access, an admin can also
  suspend a website there with a reason, resume it, and make a new WordPress
  website and follow it to its end. It is off for each server until an admin
  saves that token, and the page says first what the token allows and what it
  means if somebody breaks into this server. A change whose answer is lost is
  never sent again by itself: the page says that the outcome is not known and
  looks at the website there. A change goes on when the page is closed, and the
  server's row keeps a note of it until it is known to be done. Deleting a
  website stays with that server's own panel. A server with an older Sifruno
  goes on being shown.
- **AI assistants.** An assistant such as Claude or Cursor can connect to the
  panel over MCP with an API token and ask about the server's websites: their
  state, versions, certificates, disk space, traffic, backups and error logs,
  and the server's health. It only reads, and sees no more than its token may
  read in the API. Off until an admin turns it on under **Settings**, **AI
  assistants**.
- **Backups this server cannot delete.** When you set up backup storage you can
  now choose storage this server can only add to. Whoever breaks into this
  server then cannot delete the backups there. The storage server needs rclone
  and one line for this server's key, which the page shows. The panel does not
  take that on trust: at set-up, every night and with **Check now** it tries to
  delete a small file of its own there, and says **Locked**, **Not locked** or
  **Not known**. Old backups are then removed by the storage server, with the
  lines the page gives for it, and the page shows how much is stored. The
  backups need a folder of their own there: not the backup user's home, and no
  folder above one. The page gives the lines that make it, and the panel
  refuses a folder that may be a home. SFTP
  storages stay as they are. Before you go back to 0.9.7 with such a storage,
  read [Backups this server cannot
  delete](docs/installation.md#backups-this-server-cannot-delete) and the part
  on going back.
- **A status page.** Under **Settings**, **Status page**, an admin turns on a
  page that anyone can open at `/status` without signing in. It says whether
  websites, email, databases, DNS and the control panel work now, have a problem
  or are not known, and shows what the admin writes about a problem or planned
  maintenance, with updates; what is over stays for 7 days. It carries your
  brand, in English, Arabic, Hindi or Roman Urdu, and names no program, address, website
  or customer. It is off until you turn it on. It runs on the same server, so it
  is down when the whole server is; the installation guide says what to put
  outside.
- **Your own limits for alerts.** Under **Settings**, **Alerts**, **Change
  limits**, an admin sets from which percent on the server's disk, a website's
  disk space and a website's traffic for the month need attention: any from 50
  to 99. Until then they stay at 85%, 80% and 80%. A website that is full, or
  used all its traffic, is an alert at any limit, and what customers see and are
  emailed does not change.
- **How safe is this server.** The **Security** page opens with a score, such as
  "7 of 10 checks are good", and the checks that need work first. Each says what
  was found, why it matters, and opens the screen that puts it right: two-step
  sign-in for admins, the firewall, sign-in blocking, suspicious files, old PHP
  versions, updates, the web application firewall, certificates, backups, the
  weekly malware scan, unused API tokens and alerts. What the panel could not
  read, or cannot be sure of, such as a clean malware scan of more than two weeks
  ago, is "Not known" and counts neither way. An admin can set a check aside
  with a reason, and bring it back. Nothing new is asked of the server or of
  the internet for it.

### Fixed

- **The firewall turns on on a fresh AlmaLinux 9.9.** `install.sh
  --protect-signins`, and **Turn on** under **Security**, **Firewall**, stopped
  with "did not list its zones" where firewalld had never run: its list there
  does not mark the default zone. Sifruno now asks firewalld for that zone by
  name. Nothing had been changed on a server where this stopped.
- **Sign-in blocking starts on a stock AlmaLinux 9.9.** In 0.9.7 the panel could
  not read which ports SSH uses there, because one of AlmaLinux's own files that
  the SSH settings include has two names on the disk. So sign-in blocking did not
  turn on, neither with `--protect-signins` nor on the **Firewall** page, and
  failed sign-ins were not blocked. If you turned it on in 0.9.7, look at
  **Security**, **Firewall** after this update to see that it is on.
- **Arrows and switches in Roman Urdu.** With the panel in Roman Urdu, arrows
  pointed the wrong way and a switch that was on lost its knob, because the
  browser was told to lay out Roman Urdu from right to left like Urdu script.
- **A Git host cannot fill the memory of a website.** For **Deploy from Git**,
  the panel reads a repository's list of branches with a limit of 40 MB, which
  did not work: a Git host that went on answering could take all the memory the
  website's plan allows, for up to a minute. The limits on what the panel reads
  from the server's own services had the same fault, and work now too.
- **A second press on Update follows the update that runs.** The **Updates** page
  showed an error when an update was started again while one was running, or when
  the page was opened in the middle of one. It now shows the running update and
  its result.
- **A new website on a very busy server.** When the server was too slow to start
  making the account, the panel said the details were invalid and to check them.
  It now says that the Panel helper did not answer in time, and to look whether
  the website is there before trying again.
- **Files a malware scan found stay listed.** In 0.9.7 they disappeared from the
  website's **Protection** page as soon as the next scan was asked for, and
  stayed away when that scan failed. Now they stay until a scan has finished.
- **The Firewall page opens on AlmaLinux 9.9.** With the firewall running there,
  the page could not be read, sign-in blocking did not turn on, and **Turn on**
  stopped the firewall again right after it had started it, because the
  firewall's list does not mark its default zone there. Sifruno now asks for
  that zone by name here too.
- **Sign-in blocking stays on after it is turned on.** Where fail2ban had not
  run before, as on a new server, Sifruno sent it a command seconds before it
  was ready. That failed, and sign-in blocking was turned off again. Sifruno now
  waits for fail2ban's first answer.
- **Failed sign-ins to the panel are blocked however you open it.** Where the
  panel is opened by the server's IP address, or by a name without a Let's
  Encrypt certificate, only failed SSH sign-ins were blocked, and **Turn on**
  for the firewall did not open the panel's port 8443, so the panel could no
  longer be reached. If that happened to you, run
  `firewall-cmd --permanent --add-port=8443/tcp` and `firewall-cmd --reload` on
  the server.

## [0.9.7] - 2027-01-01

Security tools and a panel in Roman Urdu and Hindi. An update turns none of the
new security tools on: the firewall, sign-in blocking, the web application
firewall and malware scanning each wait for an admin. There is nothing to do
before you update. Once a malware scan has moved a file to quarantine, going
back to 0.9.6 or earlier with `sifruno-rollback` is refused until that folder is
moved away, as the installation guide explains.

### Added

- **Firewall and sign-in blocking.** Under **Security**, **Firewall**, an admin
  sees what the firewall lets in and turns it on, with the ports SSH uses always
  opened first. Sign-in blocking, off until you turn it on, blocks an address
  for an hour after 5 failed sign-ins to SSH or the panel within 10 minutes; the
  page lists blocked addresses, unblocks one after a confirmation, and keeps a
  list of addresses that are never blocked. The installer's `--protect-signins`
  turns it on at install; an update never does. The firewall opens SSH in every
  zone in use, on every port sshd_config names or sshd listens on, and says so
  plainly if it cannot be stopped again. Email sign-ins are not covered yet, and
  only IPv4 addresses are blocked.
- **A web application firewall, opt-in with `install.sh --waf`.** It is
  OpenLiteSpeed's ModSecurity module with the OWASP Core Rule Set 4.32.0, pinned
  by checksum, and stays off until an admin turns it on under **Security**. There
  you choose **Detect only**, which logs what the rules match, or **Block**, which
  refuses those requests, and see the last matched requests on every website: the
  time, the website, the address, the rule and what it found in plain words. On a
  website's **Protection** page its admin or customer can turn the firewall off
  for that website or switch off single rules, and sees that website's matched
  requests only. WordPress websites get the rule set's WordPress exclusions.
  `sifruno-uninstall` removes the rules and the log once the firewall is off, and
  leaves the module. An admin can stop customers from changing it with
  **Customers may change the firewall on their websites**. The log holds only
  requests a rule matched, at most about 80 KB each, and is moved aside at 16 MiB;
  the panel keeps the last 100 matches (50 a website) and shows `[hidden]` for
  passwords, cookies and credential headers. A large form or JSON body is not
  refused for its size. The firewall is off in phpMyAdmin and webmail, and each
  installer run checks the rule files against the pinned version. If its files go
  missing while it is on, the Security page says so and website changes keep
  working. Turning it on, for the server or one website, or switching it to
  Block, empties the page cache of each website it now checks, so pages kept
  before are checked again.
- **Scan a website for malware, with a quarantine.** An admin installs ClamAV on
  the **Security** page; its signatures then download once a day. On a website's
  **Protection** page, the admin or the website's customer presses **Scan for
  malware**: the scan reads only that website's files, as the website's own user,
  and lists each file that matches a signature, with the signature's name and the
  file's path in the website. Each file can be moved to quarantine, or kept once
  it is checked, for as long as it stays the same. The quarantine lies outside
  the website, counts toward its disk space, can put a file back where it was
  with its permissions, and deletes a file after 30 days. A scan runs inside the
  website's own limits for at most 20 minutes, and is the first thing stopped
  when memory runs out. One scan runs at a time on the server, customers taking
  turns, and a customer scans a website at most every 30 minutes; one asked for
  while the server has too little free memory is refused with a plain message.
  Files the website's user cannot read, and files ClamAV could not scan, are
  listed as not scanned, also when the scan finds malware, and a scan that did
  not finish never shows as clean. Because a scan runs as the website's own
  user, the page says to scan a backup copy when an account may have been taken
  over. A weekly scan of every website, off until an admin turns it on, emails
  the admin and the customer when it finds something. Nothing is cleaned or
  deleted on its own. Built, not yet run on the dev VM.
- **Mail health on a website's Email page.** One line says whether mail from the
  domain should reach inboxes, may land in spam or is refused by big providers.
  Under it, a line each for where mail comes (MX), whether this server may send
  for the domain (SPF), the domain's signature (DKIM), what providers do with
  fakes (DMARC) and the reverse name of this server's address, each OK, needing
  fixing or not checked, with the problems first. When the domain's DNS is hosted
  here, "Write the records" puts the missing ones in, and the page checks again;
  otherwise it lists each record to add, with Copy buttons. A missing reverse
  name tells a customer to ask the host, and the admin what to set at the company
  that runs the server. The domain's own name server is asked, so a change shows
  at once.
- **The panel in Roman Urdu and Hindi.** Everyone who signs in can choose the
  panel's language on their account page, and it is kept for that browser. This
  first part covers the sign-in screen, the menus, the customer's Home, the
  Websites list and the names of actions in search. Search also takes Roman Urdu
  and Hindi words, such as "email banao", whatever the language. Domain, Email,
  Backup, SSL, DNS, PHP and WordPress keep their names. Every other screen, and
  the server's error messages, are still in English. To add or fix a line, see
  [docs/translations.md](docs/translations.md).
- **Make several mailboxes at once.** On a website's Email page, **Make several**
  takes a list with a name on each line, typed, pasted or opened from a CSV file,
  as cPanel's Address Importer does. A line can also give a password and a size
  in MB. Every wrong line is said before anything is made; the panel makes a
  password for each line without one and shows them until you have saved them.
  If a mailbox cannot be made, the ones after it wait in the box for another try.
- **Websites in the order of this month's traffic.** The Websites list has the
  order **Most traffic this month**, and each row then says its traffic.
- **The Websites list names each website's hosting account**, as WHM's list of
  accounts does, finds a website by it, and has it in the downloaded list.
- **A plan can say how many mailboxes, databases and extra domains** its customers
  can have on a website, as WHM's packages do. Set them in the plan's form; an
  empty field is no limit, and the plans you have now have none. It counts at once
  for every website on the plan: the customer's Email, Databases and Domains pages
  say "3 of the 5 mailboxes", and when the plan is full, what to do. Admins can
  always add more, and a website that already has more keeps them.
- **A plan can name the traffic of a website for a month.** Set **Traffic a month**
  in the plan's form, and each website's page shows "42 GB of 50 GB in January".
  Nothing is cut off when it is used up: the alerts tell the admins at 80% and at
  100%, so you can offer a larger plan.
- **Restart a service from the panel.** Server health has **Restart…** beside the
  web server, databases, email, DNS and cron jobs, and says first what stops for
  those seconds. A service that is stopped has **Start…**. While a backup, a copy or
  another change needs the service, nothing is restarted unless you choose
  **Restart anyway**, and a web server whose settings have an error is left
  running.
- **The server's logs in the panel**, on the new **Logs** tab of Server health: the
  last 300 lines of the web server, databases, email, DNS, cron, SSH, the panel or
  the Panel helper, or the warnings and errors of every program on the server.
  Find a word in them, or copy them. Only admins see them: a log can name mail
  addresses and visitors' IP addresses.
- **`sifruno-uninstall` takes the panel off a server and keeps what it hosts.**
  Without an option it only says what goes, what goes on working, what stops
  (such as certificate renewals, with the date of the first that ends) and what
  stays. With `--yes` it removes the panel and its two services; while work runs
  or a move is not finished it refuses. Websites, databases, mail and backups
  stay, and the command it prints at the end installs the panel again with them.
- **WordPress admin opens signed in.** Press **WordPress admin** on a website and a
  new tab opens its wp-admin, signed in as its administrator, with no WordPress
  password. With more than one administrator the panel asks which one. Admins, the
  website's customer and its reseller can use it. The link works once and for a
  minute, no WordPress password is changed and no plugin stays behind. Activity
  says who opened it and as which WordPress user. When WordPress is broken, too
  slow or uses an address that is not the website's, the panel says so and what to
  do. Every plan has it, also the ones you have now: untick **WordPress admin
  sign-in** in a plan's form to take it away from its customers, whose button then
  opens WordPress's own sign-in page. WordPress has to be in the website's
  public_html folder, not in a folder below it.
- **A test copy of a WordPress website.** Press **Make a test copy** on a
  website's Overview, choose its domain (the form suggests `test.` and the
  website's own), and get a second WordPress website with the same pages,
  pictures, plugins, themes, users and settings, to try an update or a new design
  on. The website stays up and is not changed. The copy is a new website like any
  other, on the same plan, and counts as one. It is made not to act as the
  original: search engines are asked to stay away, the mail WordPress would send
  is held, its timed jobs do not run, and it has a database login and keys of its
  own. What still can go out is an order or a payment, and a plugin that sends
  through a service of its own: turn those off on the copy first. Admins have it,
  and resellers who may make websites. Cron jobs, email, Deploy from Git and other
  databases are not copied. A network of websites (multisite), a WordPress that
  does not start and a website too large for the disk are refused before anything
  is made. A copy that takes too long stops, says which step and what to do, and
  the next copy of that website can start after 5 minutes. Putting a copy live in
  place of the website is not in this version.
  cPanel's WP Toolkit calls this Clone or Staging.
- **Protected folders.** On a website's new **Protection** page, name a folder of
  it and a user name and password, and the browser asks every visitor for them
  before it opens the folder or anything in it, PHP included. Add more users, give
  one a new password, remove one, or take the protection off again. cPanel calls
  it Directory Privacy.
- **Blocked addresses.** On the same page, block an IPv4 address or a network such
  as `203.0.113.0/24`, with a note if you like: its visitors get an error page
  (403) on the whole website. Behind Cloudflare too, it is the visitor's own
  address that counts. The panel asks before you block yourself, and refuses this
  server's own addresses. cPanel calls it IP Blocker. Customers have both where
  their plan has more domains and redirects. The page also lists the rules that
  came with a website's `.htaccess` files, to read only.
- **The Websites list can show one plan only**, or the websites without a plan, and
  a plan on the Plans page leads to its websites there, where several can be changed
  at once or downloaded as a list.
- **A reading guide for a person who reviews the code** (`docs/review-guide.md`).
- **A website's own certificate.** On a website's **Domains and SSL** page, its
  admin or customer pastes or chooses a certificate bought elsewhere and its
  private key, and the page then shows what it names, who issued it and when it
  ends. The panel checks the chain, the names and the key first and says in plain
  words what is wrong; the key goes to the web server only, and the panel keeps
  only the certificate's fingerprint. Let's Encrypt is not asked for that website
  while it is in use, even when it ends soon: the Certificates page and the alert
  say it is yours to renew. A domain added later that it does not name is said to
  be not in your certificate. **Go back to a free certificate** asks Let's Encrypt
  for one, and the own certificate stays until it comes. Wildcard certificates are
  not taken yet. cPanel has this under SSL/TLS.

### Fixed

- **Going back to a release from before malware scanning no longer stops the
  Panel helper.** Once a scan has moved a file away, the quarantine folder is in
  `/home`, and the Panel helper of an older release will not start beside a
  folder that is no website's home. `sifruno-rollback` now checks this before it
  stops anything, refuses such a release, and says how to move the folder away
  and back.
- **Updates waits for the Panel helper instead of giving up.** When the helper
  did not answer once, the page said that the state of an update could not be
  read, stopped asking, and offered Update now again, also while an update ran.
  Now it asks again by itself, keeps showing the update that runs, and lets you
  update as soon as the helper answers. After three minutes it says what to look
  at on the server. An update from 0.9.6 to this release still shows the old page.
- **A move no longer calls a slow page different.** When a page does not answer in
  time, on the old server or here, the comparison says that it was not compared,
  and what to do: press Compare again. The website is still not ready to switch
  until every page was compared and is equal.
- **Forms look the same in Safari as in Chrome.** Safari left an empty stretch
  above some groups of fields. The status dot stays with the first line of its
  words, and the Copy button of a command sits next to its heading on a phone.
- **Folders that a website's own `.htaccess` closes or protects hold more
  firmly.** Their rule now holds however the address is written, their pages are
  kept out of the page cache, and a file name closed in a subfolder stays closed
  inside a folder with a password or an address list. This came with websites
  moved from another panel. Existing websites get it when the Panel helper starts
  after the update.

## [0.9.6] - 2027-01-01

A panel for each website, apart from the server's, and a newer mail server.
On a server with email the update also brings the newer mail server: it makes a
copy of the mail first, so it needs that much free disk space, and email does not
answer for about half a minute. Senders try again by themselves. Otherwise there
is nothing to do before you update.

### Added

- **Each website has a panel of its own.** Its first page shows every tool under
  a heading: files and backups, domains and SSL, email, databases, software and
  scripts, statistics and logs. Each opens the very part of the page it names,
  such as Redirects, Forwarders or the Error log. Beside them stand the disk,
  memory, CPU and traffic it uses. The admin and the customer open the same
  panel, and each sees only the tools they may use: PHP version, Terminal, plan,
  limits and Suspend or delete are the admin's.
- **Open panel** on every row of Websites goes straight there, and **Back to the
  server panel** goes back. The website's name in the menu is the switch to
  another website.
- **Email is a page of the website's panel**, beside its files and databases. An
  old link to the Email page still leads there.
- **Websites shows each website's plan.**
- **Several websites at once.** Tick them in the Websites list, then suspend or
  resume them or change their plan or PHP version from the bar under it. Each
  website is changed by itself, one after another, with its result beside its name, and you can stop
  in between. Ticks stay while you search, so you can gather websites from several
  searches.
- **The Websites list can be put in order:** newest, name, most disk space used,
  closest to its disk limit or oldest PHP version. **Download this list** gives it as a CSV file with the
  customers, plan, disk use and traffic of each website.
- **A DNS page for the whole server**, under Server in the menu. It shows the two
  name servers a registrar has to name, and every website's domain with whether
  its DNS is hosted here, how many records it has and whether it is signed. Search
  it, or show only the domains that need attention: a zone that names other name
  servers, or one that could not be read. Each row opens that website's records.
- **A Certificates page for the whole server**, under Server in the menu. It lists
  every website with its HTTPS certificate: whether it is valid, which of its
  domains it covers, when it ends, and whether visitors are always sent to https.
  What needs attention comes first and says why: no certificate yet, one that was
  not renewed or has ended, or a domain whose DNS the panel could not confirm.
  Search it by domain, or show only those. Each row opens the page where it is put
  right.
- **An admin's own note of a website**, such as "pays by bank transfer" or "ask
  before an update". Write it from the website's row, its panel or its Settings.
  The list shows it under the name, its search finds it, and the CSV file has it.
  Every admin of the panel sees it; customers and resellers never do, not even
  with **View as customer**.
- **A notice to every customer**, such as planned maintenance or a holiday. Write
  it on Settings, under **Notice to customers**, and choose how long it stays: a
  day, three days, a week, 30 days or until you take it down. Customers and
  resellers read it at the top of their Home and of each website's Overview. It
  is shown in the panel only; no email is sent.
- **Disk and traffic over time.** Each website's Overview shows, as bars, what the
  website sent and how its disk use grew: each of the last 30 days, or each of the
  last 12 months, with the numbers in a table. The customer sees it too. Recording
  starts when this version runs; for the first month you get the traffic since the
  month began, and for the days only from then on. What a website sends after the
  server was last asked in a month is missing: minutes as a rule, more if the
  panel was off then.
- **An email to the customer whose website is almost full.** Turn it on in
  Settings, under Alerts: **Emails to customers about disk space**. A website at
  80% of its disk space brings its customer one email, and a full one brings one
  more; a reseller gets those of its customers' websites. Nobody is written to
  again until the website was below that, and then no sooner than a week later, or
  a day for a full one. It is off until an admin turns it on, and it says first
  how many websites it will write about. It goes through the email account that
  sends the alerts. The page shows the last emails and any that failed.
- **A plan says what its customers can use.** Untick Files and SFTP, Deploy from
  Git, Backups, more domains and redirects, DNS records, Email, Databases, Cron
  jobs or Logs in the plan's form, and its websites' customers no longer find them
  in their panel, and the server refuses them. Without more domains and redirects
  they still see the ones they have. It counts as soon as you save, for every
  website on the plan; only a phpMyAdmin that is open already stays open for up to
  an hour. What is set up already keeps working, the nightly backups go on, and an
  admin keeps every tool. Plans you have now leave nothing out.
- **A mailbox can answer by itself.** In its menu on the Email page, turn on an
  automatic reply with a subject, a text and, if you like, a first and a last day.
  Each sender gets it once in 30 days, and again after you change it or the
  mailbox's spam settings; mailing lists, bounces, spam and other automatic
  replies never do. The list of mailboxes says when one is on.
- **Each mailbox has its own spam settings.** Mail that looks like spam goes to
  its Junk folder, as today, or to the inbox. Name up to 100 senders, by address
  or by domain, who are never spam, and 100 who always are. A mail server set up
  before this release gets both when it is updated. Needs human review: the root
  broker, and a second key for the mail server that the installer makes.

### Changed

- **The mail server is Stalwart 1.4.0** (was 1.3.2). Mailboxes, mail, forwarders
  and passwords stay, and so does the older mail server with its mail, until the
  next such update, so that you can go back.
- **New WordPress websites get LiteSpeed Cache 7.9.6** (was 7.9.5). Websites that
  have it update it as they update their other plugins.
- **The admin's menu is about the server only:** websites, customers, backups,
  health and the panel itself. Files is gone from it, because files belong to one
  website and are in its panel. The server's menu is dark and a website's is
  light, so you see at once where you are.
- **A customer with one website is taken to its panel** after signing in, with
  that website's pages as the menu. One with several starts at Home, which lists
  them.
- **View as customer, started from a website, opens that website** as its
  customer sees it, and **Back to admin view** returns to where you were.
- **Search finds a website's tools by more names**, such as "phpMyAdmin",
  "redirect", "error log" or "mailbox", and opens the part itself.
- Messages that named a website's "tab" now say "page".
- **Applying a plan to several websites stops** when your sign-in ends or the
  server cannot say whether a change was made. The report then says how many were
  not tried, and never calls an unknown result "not changed".
- **Leaving the page while websites are being suspended or resumed asks first**,
  because the websites after the one being sent would be left as they are.

### Fixed

- **An update that is cut off no longer leaves email stopped or empty.** When the
  installer ends while the mail server is stopped, such as when the SSH connection
  is lost or the disk is full, it puts the older mail server back and starts it.
  After a power cut, the next run finishes that first. Mail kept from an earlier
  email hosting is copied before the newer mail server opens it. Needs human
  review: what moves the mail as root in `install.sh`.
- **The room for the copy of the mail is measured on the disk the copy goes to**,
  and half a copy from a run that was cut off no longer counts against it.
- **An update no longer ends without a word when a file goes away while the
  installer measures the size of the mail or of the panel's own state.** The
  nightly copy of the mail had the same fault.
- **The commands to go back to the older mail server**, and to put a copy of the
  mail back, stop where a line fails. Paste all of them at once.
- **A website above 90% of its disk limit keeps working.** Sifruno set a warning
  limit a tenth under every website's disk limit. Linux refuses every new file of
  a website that stays above such a warning limit for seven days, so uploads
  failed while the panel showed space left. Now there is only the disk limit
  itself. Updating the server puts every website right, also one that was stuck.
  A smaller plan is refused only when the website already uses all the disk space
  it gives. Needs human review: the root broker.
- **A website whose disk is full is now called full**, on its page, on Home and in
  the alerts. Its use stops just short of the limit, because the server refuses
  the write that would pass it, so the panel said "100%" but never "full".
- **On a slow server, typing in Switch website is no longer interrupted.** When the
  website's own page had been read, it took the focus out of the open list.

## [0.9.5] - 2026-12-30

A calmer panel in which each page has one next step, and moving a website here
from a Plesk backup file. Nothing to do before you update.

### Added

- **Move a website here from a Plesk backup file.** Upload the backup of one
  subscription (`backup_DOMAIN_DATE.tar`) on the same page as cPanel's: files,
  databases, `.htaccess`, cron jobs and the PHP version come along, and what
  does not is listed first. Plesk encrypts database passwords, so a WordPress
  site keeps the one in its own `wp-config.php`, and another database needs a
  new user. A website Plesk protects with a password is refused, because it
  would arrive open. Made from Plesk's public documentation: no backup from a
  real Plesk server has been read yet.

### Changed

- **The panel is calmer and says less.** The sidebar starts with the search
  and shows the whole menu without scrolling on a usual screen; who is signed
  in, the theme and Sign out are at its foot. The empty bar over every page is
  gone on wide screens: a page's name, when it was last read, Refresh and its
  buttons are one row. Lines that only said a heading again are gone, sizes
  read GB and MB everywhere, and Home lists the setup steps that are left
  before the ones that are done. Activity is in the menu, no longer under More.
- **Every page is laid out the same way.** A setting is one line with what it is
  now and one button; its form opens in that place. The seldom used actions of a
  row are in its menu, and explanations and technical details open when you want
  them. A first form asks only what it needs, and the rest is under More options.
- **One next step.** Home on a new server starts with Get started. Moving a
  website, a new customer, backup storage and a finished website each show one
  main button, and an error names the page and the button that fix it.
- **The service that changes websites has one name, "Panel helper".** Messages
  and alerts called it the account service or the Sifruno broker. On the server
  it is still `sifruno-broker`.
- **On a phone** nothing runs off the side of a page any more: tables become
  short rows, a website's tabs are one menu, and charts keep readable text.

### Fixed

- **A move says which cron jobs came along.** It no longer says that they were
  copied when the old account had none or the backup file holds none.
- **A cron job's times are shown in words**, and a date that never comes, such as
  31 April, is not made to look like one that does.
- **Backups that could not be read are no longer shown as "Not backed up yet"**,
  and Server health no longer calls a server fine whose services it could not
  read.
- **A DMARC record that points at another service** is no longer counted as one
  to fix on the Email page.
- **An app in a container starts on a slow server too.** The Panel helper gave
  systemd 15 seconds to take in the change and then gave up, with the app left
  stopped. It now waits a minute, as it does elsewhere. Needs human review: the
  root broker.

## [0.9.4] - 2026-12-29

Two security fixes, and what a full test of 0.9.3 on real servers found. Update
if your server restarted and its websites can no longer be changed: they can be
again after this update.

### Security

- **A revoked WHM API token stops working at the next request.** When root ran
  `panelctl whm-token`, the list of tokens became root's file. The panel could
  no longer read it, said nothing, and went on with the tokens it knew: a
  revoked one kept working, a new one was refused, and at its next start the
  panel did not come up. The list now stays the panel's file. While the panel
  cannot read it, no token is accepted, the panel itself works, and its log
  says what to do. On a server where this has happened, run
  `panelctl whm-token list` as root once after the update. Affects v0.9.3 and
  earlier. Needs human review: credentials.
- **A program on the server can no longer name another address as its own.**
  OpenLiteSpeed believed a request from the server itself when it said on whose
  behalf it came. A website on the server could so give another website, or
  its app in a container, a made-up visitor's address. It now gets the address
  the request came from. Visitors through Cloudflare are recognised as before.
  If you run a proxy or a tunnel of your own on the server, see "Which
  visitor's address a website sees" in the installation guide before you
  update. Affects v0.9.3 and earlier. Needs human review: the web server's
  configuration.

### Fixed

- **A restart of the server no longer locks every website against changes.**
  Sifruno knew each website's home by its number on the disk and by the disk's
  own number. Linux may give the disk another number at the next start; then
  the panel took every home for a different one and refused every change, for
  good. It now goes by the home's number on whatever disk `/home` is. A server
  that is stuck this way comes back by itself with this update, and websites
  whose home or marker really is another one are still refused. The broker's
  log says when such a lock is over. If you go back to 0.9.3 on that server,
  it locks the websites again until the next update. Affects v0.9.3 and
  earlier. Needs human review: the root broker.
- **A website's traffic is no longer counted twice after such a restart.**
- **A domain added within an hour of the site's last certificate request** gets
  its certificate when that hour is over, as the log said. It could take up to
  12 hours. Until then the domain works over `http://`.
- **A website changed while its certificate was being made keeps that
  certificate.** Two domains added within the same minute could end with no
  certificate for a week: the first one's was made for the website as it had
  been. It now goes on the website as it is by then, if it still fits.
- **Git deploy: coming back to a folder asks nothing about Git's own files.**
  After a website had deployed into another folder for a while, the first one
  asked about every file that Git itself had put there. The last 8 folders are
  now remembered. A file changed by hand is still asked about.
- **"Try again" shows that it is trying, on every screen.** 0.9.3 did this for
  most lists and settings. Now it is so wherever the panel offers the button:
  the setup link, passkeys and the people on Account, files, logs, cron jobs,
  backups, updates, moves from an old server, email and AI help. The button
  shows a spinner until there is an answer or an error, the keyboard focus
  stays on it, and a second press starts nothing.
- **A setup step that expired says so.** When a person waited too long on their
  setup link, the panel wrote "The setup step expired" and took it away again
  at once, so the entry in their app stopped working without a word. The
  message now stands beside the new entry for the app. And when finishing the
  setup fails for another reason, "Finish setup" is the way to try again: the
  "Try again" that was there asked for another entry, which made the one just
  added useless. Needs human review: the sign-in screens.
- **A list of moves keeps the WHM login you typed.** When the old server did
  not answer, the form for the next website came back empty. It now stays, with
  what you typed, and says "Connecting…" while it tries.
- **A move from a cPanel server that could not be opened again** offers "Try
  again", as a move from another Linux server does. Before, the page only had
  the empty form for a new connection.

### Removed

- **`panelpreview`**, a program that showed a read-only copy of the panel
  without a sign-in, with the panel's part for it and its tour page. It was
  never in a release. Needs human review: sign-in.

### Documentation

- The installation guide says what the WHM-compatible API answers and how it
  is called, which visitor's address a website sees, how long a new domain
  waits for its certificate, and what SELinux needs on a backup server whose
  user's home is not under `/home`.

## [0.9.3] - 2026-12-28

Two fixes in the panel, and newer versions of WP-CLI and of the LiteSpeed Cache
plugin.

### Changed

- **WP-CLI 3.0.1 and LiteSpeed Cache 7.9.5.** Sifruno installs WordPress and
  looks for its updates with WP-CLI 3.0.1 (it was 2.12.0), and a new WordPress
  website gets the LiteSpeed Cache plugin 7.9.5 (it was 7.9.3; a website that
  already has the plugin finds the update under "WordPress updates", as
  before). Two things that WP-CLI 3 does differently are kept as they were: a
  plugin or theme that is a Git checkout is updated when you choose it, and a
  website without an administrator can be checked. In the **Terminal**, `wp`
  has no memory limit but the website's own, as before. Needs human review:
  the root broker.
- **Going back to the release before finds its own WP-CLI.** The file's name
  now has the version (`/usr/local/lib/sifruno/wp-cli-3.0.1.phar`), and the
  `wp-cli.phar` of 0.9.2 and older stays beside it. The broker runs only the
  exact WP-CLI it was built for, so with one name for both, WordPress installs
  and updates would have stopped after `sifruno-rollback`, and for the minutes
  an update takes.

### Fixed

- **"Try again" shows that it is trying.** When a website's page could not be
  read, the button looked the same after a press, and a second press started
  the reading over, so on a busy server an impatient person waited longer. The
  button now shows a spinner until there is an answer or an error, and a
  second press does nothing. The same goes for most other lists and settings
  that the panel reads.
- **The panel no longer opens without its design now and then.** While the
  panel has its own self-signed certificate, before Let's Encrypt or with an IP
  address, Chrome opens a new connection for nearly every file of the page and
  starts its style sheet over for each. Sometimes that was once too often:
  Chrome gave up on it, and the page came up bare until it was loaded again.
  The panel and phpMyAdmin now speak HTTP/2, which sends all files over one
  connection. A program that speaks only HTTP/1.1 is answered as before.

## [0.9.2] - 2026-12-28

One fix in the installer, for new servers that are to host email.

### Fixed

- **A new server can be installed with `--email` again.** The installer
  stopped at webmail with "path is not accessible: /var/lib/sifruno-acme/",
  and a second run stopped there too, because it made that folder only after
  webmail. A server that had Sifruno already, and got `--email` later, was not
  affected. Affects v0.6.0 through v0.9.1; there, install without `--email`
  and `--mail-host` first, then run the installer again with them.

## [0.9.1] - 2026-12-28

One fix in the root broker, for websites that are restored from a backup.

### Fixed

- **A restore no longer leaves pages from before it in the page cache.** After
  a restore of the database alone, visitors went on getting the page as it
  was before the restore, for up to a week, because the web server does not
  see that the database changed. Every restore of a live website now empties
  that website's page cache. Affects v0.9.0 and earlier. Needs human review:
  the root broker.

## [0.9.0] - 2026-12-27

A security release. Two faults that were found by review, each needing a
person's reading of the code, are fixed. Both are hard to reach: the first
needs a WHM API token, which only a server administrator holds; the second
needs a deleted website's leftover files outside its home. Servers should
update.

### Security

- **The WHM-compatible API no longer hands one account's database, or its
  record of a database user, to another account.** Account names may hold
  `_` and a database is `<account>_<suffix>`, so account `abc` asking for
  `d_shop` gets `abc_d_shop`, which can already belong to account `abc_d`.
  `create_database`, `create_user` and `setup_db_and_user` ran
  `CREATE ... IF NOT EXISTS` and then wrote the caller as the owner without
  checking who held the name, and `rename_user` accepted a name inside
  another account's prefix. One account could then reach another's database
  or database user. It needs a WHM API token (any token already controls
  every account); the panel's own pages always refused these names.
  Affects v0.1.0 through v0.8.0. Needs human review: the frozen
  WHM-compatible API and credentials.
- **A deleted website's Linux user number is no longer given to the next
  website at once.** It was the lowest free number, so a deleted account's,
  and files that account had left outside its home (in `/tmp`, say) then
  belonged to the next customer. The next free number after the highest ever
  used is taken now, and an older one only once the range is spent. Affects
  v0.1.0 through v0.8.0. Needs human review: the root broker.

## [0.8.0] - 2026-12-27

This is a Phase 1 test release. Before hosting paying customers, the changes
below marked "Needs human review" need it, and website moves need testing on
HostLelo's own cPanel servers. [The roadmap](docs/roadmap.md) says what each
part's saved run shows and what it does not.

New for people who run a server, each off until you turn it on: an app in a
container on a website's domain, a terminal on a website's page, a second name
server, and AI help that raises a PHP limit by itself.

Before you go back to 0.7.0 or earlier, press **Back to PHP** on each website
with an app in a container: an older release leaves the app running, also on a
website you suspend or delete there. `docs/installation.md` says what else to
do before going back.

### Added

- An app in a container on a PHP website, for apps in Node.js, Python, Go and
  other languages. An admin enters an image from Docker Hub, `ghcr.io` or
  `quay.io`, the port it listens on, a command and variables; the app then
  answers at the website's domain with its certificate, runs as the
  website's own user under its limits, and comes back after a restart of the
  server. The customer sees whether it runs and its last lines. Off until the
  server is installed with `--containers`. New operations in the root broker,
  and variables that it keeps in a file of root's: needs human review.
- **Let AI help raise PHP limits by itself**, under **PHP settings** of a
  website, off until an admin turns it on for that website. When PHP says in
  the website's error log that it hit a limit, the panel sends those new
  lines, cleaned but **without anyone reading them first**, to the AI service
  you chose, and may raise that one limit up to a ceiling you set. At most 3
  requests and one raise a day for a website. Each raise is in Activity, among
  the alerts and on the website's page with **Put it back**. It stops when the
  home page no longer answers, after 3 raises that did not help, and when
  anyone changes the PHP settings or the AI help settings. A visitor who can
  make a website write to its log can cause those requests and raises, no
  more; the guide says what that means. AI does nothing else by itself. For
  the API: `GET` and `POST /api/v1/ai-help/websites/{account_id}/automatic`,
  an admin's own session only; `raised_by_ai` in a website's PHP settings.
  Needs human review: permissions.
- A second name server. `install.sh --dns-second ADDR` and `nameserver.sh`,
  run once on a small AlmaLinux 9 server, make that server answer for every
  zone hosted here, by itself and within about a minute. Zones are copied only
  with a transfer key (TSIG). **Server health** says whether it is in step,
  behind or not answering, with an alert. Off unless asked for. The broker's
  and the key's parts need human review.
- **Terminal**, a tab of each website for admins, off until one turns it on
  under **Settings > Terminals on websites**: a command line in the browser as
  the website's own Linux user, in its files, with its PHP version, `wp` and
  its limits. Never root, and not for customers, resellers or API tokens. It
  ends with the page, the sign-in, 15 minutes without a key pressed, or a
  suspend. When a program stops reading in the middle of a paste, the rest is
  thrown away and the page says so. Activity says who opened one, never what
  was typed. New packages in the panel's pages: xterm.js and its fit add-on
  (MIT), loaded when a terminal is opened. Needs human review: root broker,
  sign-in and permissions.

### Changed

- The installer no longer puts Podman on a server without `--containers`:
  nothing used it. A server that has it keeps it.

### Fixed

- **New website** opens the setup when a busy server started it but answered
  too late. The page stayed on the form and said the website could not be
  confirmed, while the server was making it.
- **Settings > AI spending** said that paid AI work stops at this month's
  limit. AI help was never counted there, and the page now says so.
- **Activity** and **Settings** no longer vanish for a moment when they are
  opened first and their last part is still loading.

## [0.7.0] - 2026-12-27

This is a Phase 1 test release. Before hosting paying customers, the changes
below marked "Needs human review" need it, and website moves need testing on
HostLelo's own cPanel servers. [The roadmap](docs/roadmap.md) says what each
part's saved run shows and what it does not.

This release closes a security hole in every release before it: see
"Security" below. New for people who run a server: AI help that explains a
website's error log, other Sifruno servers on one page, and Joomla or
Nextcloud in **New website**.

Before you update:

- If a website had a hidden file with a password or a token inside
  `public_html`, such as `.npmrc`, change that password or token.
- An older release shows a Joomla or Nextcloud website as a PHP website, and
  refuses **Look only** tokens. It leaves AI help's key on the disk: turn AI
  help off first if you want it gone. `docs/installation.md` says what else to
  do before going back.

### Added

- AI help may suggest a change to the website whose errors it explains: a
  higher PHP memory, size, time or form-field limit, or another installed PHP
  version. A card under the answer opens a review, and nothing is ever changed
  without an admin's press on **Change it**, which uses the website's own
  Settings routes. The text sent now also holds those limits and the versions
  on offer.
- AI help, off until an admin turns it on under **Settings > AI help**. A
  website's error log gets **Explain these errors**: the panel shows the
  exact text first, with secrets, addresses and names taken out, and sends it
  to Claude (Anthropic) or another service that speaks the OpenAI chat format
  only when the admin presses **Send**. The service key is new
  to the panel's state: needs human review.
- Servers. An admin can see other Sifruno servers beside this one: whether
  each answers, its version and whether an update waits, disk, memory, and one
  list of all websites with what needs attention. It changes nothing on them,
  and **Open** leads to each server's own panel. On the other server, make an
  API token with the new **Look only** access, which reads that one thing and
  is refused everywhere else. Needs human review: permissions and kept
  credentials.
- **New website** can install Joomla or Nextcloud: "Another app", from a fixed
  list of two, each downloaded from its own project and checked against a
  SHA-512. The app is updated from its own admin pages, not from the panel.
  The broker's part needs human review.

### Fixed

- A customer can no longer add a domain to their website that lies under or
  above a domain of somebody else's website, or of the server itself, such as
  `shop.example.com` beside another customer's `example.com`. Such a page could
  pass for the other website and set cookies for it. Names below the customer's
  own domains stay free, an admin may still add any, and domains added earlier
  stay as they are. (Needs human review: permissions.)
- A website's **Errors** log shows what its PHP writes: warnings, fatal errors
  and `error_log()`. OpenLiteSpeed files those as notices, and Sifruno asked
  for warnings and up, so they reached only the server's own log. Existing
  websites get this by themselves after the update.
- A Nextcloud on a PHP website takes files with names such as `dump.sql` or
  `.config`, and uploads of 100 MiB and more. The web server's rules for hidden
  files and backup copies refused them, though they are a person's own files
  that Nextcloud keeps. (Needs human review: root broker.)

### Security

- A visitor could read a website's hidden files, such as `.npmrc` or
  `.bash_history`, by asking for them through `/.well-known/../`. This needs a
  hidden file inside `public_html`; `.env`, `.git`, `.htaccess`, `.user.ini`
  and `wp-config.php` have rules of their own and stayed closed. Every release
  up to 0.6.0 has this. The update closes it for all websites by itself; if
  such a file held a password or a token, change that. (Needs human review:
  root broker.)

## [0.6.0] - 2026-12-27

This is a Phase 1 test release. Before hosting paying customers, the changes
below marked "Needs human review" need it, and website moves need testing on
HostLelo's own cPanel servers. [The roadmap](docs/roadmap.md) says what each
part's saved run shows and what it does not.

New for people who run a server: webmail, websites and customers from the
command line, resellers who make websites themselves, and moves from
DirectAdmin and CyberPanel backup files.

Before you update:

- A server with email gets webmail at the mail server's own name, on ports 80
  and 443, unless that name is also one of the panel's. There is no option to
  leave it out; `docs/installation.md` says how to close it. If Cloudflare
  holds that name's DNS, its record must be "DNS only".
- An older release does not start while a reseller may make websites, and it
  cannot read a move from a DirectAdmin or CyberPanel backup file.
  `docs/installation.md` says what to do before going back.

### Added

- Webmail. A server with email (`--email`) has Roundcube at the mail server's
  own name, such as `https://mail.example.com/`, on port 443 with the mail
  server's certificate. A person signs in with the mailbox's address and
  password, and a website's Email page links to it. The next run of the
  installer adds it to a server that has email. It opens no new port, runs as a
  system user of its own, and limits wrong passwords by address and by mailbox.
  What it keeps of a mailbox (contacts, settings, open sign-ins) goes when the
  mailbox does. It stays off when the mail server's name is also one of the
  panel's (`--panel-host`), and a website that has that name keeps it. No new
  website and no alias can take it. (Needs human review: root broker and
  webmail's sign-in.)
- `panelctl customers`: on the server, list the customers, add one and get the
  setup link to send to them, change which websites they manage and what name
  and email you keep, make a new setup link, turn a login off and on, and
  delete it. What takes a working sign-in away asks for the username twice.
- `panelctl websites restore`, `suspend`, `resume` and `delete`. A restore and
  a delete need the domain a second time with `--confirm`, as the panel's own
  dialogs do, and a restore backs the website up as it is first unless
  `--no-backup-first` is given. `websites backups` also says how the last
  restore ended.
- `panelctl websites`: on the server, list the websites, create a WordPress or
  PHP website and follow its job with `--wait`, back a website up and list its
  backups. It uses the panel's own routes and access key. A password comes
  from a file only its owner can read or from standard input, never from an
  argument, and is never printed.
- A reseller can make websites. "Make a reseller" and "Change reseller limit"
  also ask how many websites it may have in all, up to 64, and which plans it
  may use. The reseller then has New website: a domain, WordPress or an empty
  PHP website, the PHP version, one of its plans, and one of its customers if
  it likes. It watches it being made, and when it is ready it is on its list
  and on that customer's. At its number the page says how many it has and to
  ask the host. It is refused a name this server uses and one above or below a
  name that is not its own, without being told whose that is, and at most 10
  starts an hour. If its login was turned off or removed meanwhile, the website
  stays with the admin and the job says so. A person the reseller added, its
  customers and other customers make none. New route: GET
  `/api/v1/websites/allowance`; the two that create a website take `customer`,
  and a reseller's login gains `websites` and `plans` in `reseller`. While a
  reseller may make websites, an older release does not start:
  `docs/installation.md` says what to do before going back. (Needs human
  review: permissions.)
- "Move a website here" takes a DirectAdmin user backup file
  (`user.ADMIN.NAME.tar.zst`, as DirectAdmin makes it unless told otherwise,
  or `.tar.gz`) as well as a cPanel one, on the same card: the
  website's files, databases with their data and password hashes, cron jobs,
  certificate and `.htaccess` rules. The plan names what does not move
  (email, FTP, DNS, other domains as websites) and that the file names no PHP
  version. zstd files are read with a new module, `klauspost/compress`. The
  layout comes from public pages: no backup from a real DirectAdmin server has been
  read yet. Before going back to a release without this, finish or stop each
  move from a DirectAdmin backup file: an older release cannot read its
  record, and every move there fails until it is gone. (Needs human review:
  the broker and migration cutover.)
- "Move a website here" takes a CyberPanel website backup
  (`backup-DOMAIN-DATE.tar.gz`) on the same card: the website's files and
  its databases with their data and password hashes, the certificate and
  `.htaccess`. The database a WordPress `wp-config.php` names by the random
  name of a one-click installer takes a name with the account's prefix, and
  `wp-config.php` is changed to it. A website with password protection, an
  access rule, a rule that answers an error (403, 404, 410) or an included
  file in CyberPanel's web server settings is refused, and so is one served
  from another folder than `public_html` or by a program, or whose backup does not hold those
  settings. The plan names what does not move (email, DNS, scheduled jobs,
  other domains as websites, rewrite rules in those settings) and the old
  path `/home/DOMAIN` that files may still name.
  The layout comes from CyberPanel's public source: no backup from a real
  CyberPanel server has been read yet. Before going back to a release without
  this, finish or stop each move from a CyberPanel backup file, as for a
  DirectAdmin one. (Needs human review: the broker and migration cutover.)

### Changed

- Stopping or updating the panel first finishes a new website that is being
  made, for up to a minute, so it does not leave half of one for an admin to
  clear up.

### Fixed

- "Update all" says what it updated. After an update of the plugins alone the
  page said that WordPress was updated, with the version it already had. The
  website's header also shows the backup made before the update without a reload.
- A file upload that the website's disk quota stops, or whose name is taken,
  says so. The page often said only that the service was not available, because
  the server closed the connection while the file was still being sent. The same
  goes for a backup file that this server has no room for.
- Move a website from a cPanel or DirectAdmin backup file: a `.htaccess` that
  the file holds as a second name (hard link) of another file, or one above the
  website that is a link out of the account's home, was left out with a note,
  so a folder it protected could arrive open. The move is refused now and says
  what to change on the old server.
- A move from a DirectAdmin backup file names the second names (hard links) it
  left out. The note did not say which, and said the file itself was copied even
  when it was not. The note of a cPanel backup file's move no longer claims that
  either.
- Move a website from a backup file: after an upload that failed, the next step
  says to press Upload, the button that is there, not "Try again".
- A PHP website's database that the New website form made was marked "Used by
  WordPress" on the Databases page, and deleting it warned about WordPress. It
  says "Made with the website" now.
- A move of a WordPress website whose first `DB_NAME` or `DB_USER` define in
  `wp-config.php` is not a plain string no longer reads or rewrites a later
  one in its place, and a define written inside a string or heredoc is not
  read.
- Customers: while a slow server still reads the websites, a row says that it
  is reading their names and disk use, not that they were not read.
- The site backups route answers `"snapshots": []`, never `null`, which the
  Backups tab could not read.
- `panelctl` builds for Windows and macOS again, without the `accounts`,
  `websites` and `whm-token` commands, which are for the Linux server.
- New website: when the server refused a website, the reason could be hidden
  behind the buttons at the bottom of the page. It is now at the field it is
  about, and a reason about no field is scrolled into view.

## [0.5.0] - 2026-12-26

This is a Phase 1 test release. Before hosting paying customers, the changes
below marked "Needs human review" need it, and website moves need testing on
HostLelo's own cPanel servers. [The roadmap](docs/roadmap.md) says which parts
have a saved run on a server and which do not yet.

New for people who run a server: email and DNS hosting, both only when the
installer is asked for them, more than one admin, plans, resellers, alerts by
email and deploys from Git.

Before you update:

- Two limits reach websites you already have: disk speed for each account, and
  25 connections for each database user. Both are under "Added".
- An older release does not start while an admin waits to set up, or while a
  customer has people or customers of its own. `docs/installation.md` says
  what to do before going back.
- The update installs the package `git-core`, which deploys from Git need.

### Added

- A release file carries Sifruno's licence and those of the Go modules and
  npm packages it was built from: `LICENSE`, `NOTICE`, `LICENSES/` and
  `third-party/`, with a list in `third-party/index.json`.
- An alert when the DNS server (PowerDNS) or the mail server (Stalwart) has
  stopped, on a server that has one. Server health lists both with the hosting
  services, so a stopped one shows as a problem there too.
- Deploy from Git, on a website's Files page: it takes its files from one
  branch of a public repository over HTTPS, or of a private one over SSH
  with a key made for that website alone, which its page shows to add as a
  deploy key. All of the repository or one folder of it goes into
  public_html or a folder the person picks. A deploy adds, changes and
  removes only files that came from Git; it asks before it replaces one of
  the website's own, or one changed on the website since, names them, and
  asks again when others are in the way by the time of the answer. It stops
  when the Git server shows another host key. Customers can do it for their
  own websites. With "Deploy new commits automatically" on, the panel looks
  at the branch every five minutes, less often after a look that took long or
  failed, and deploys a new commit by itself; such
  a deploy never replaces a file it would have to ask about, and the page
  says that the commit waits. The Git host needs no webhook and no way to
  reach the panel. Git runs as the website's user, never as root, in the file
  helper (`git_status`, `git_connect`, `git_deploy`, `git_disconnect`). It
  puts files in place as they are: it runs no build and no Composer or npm,
  and leaves out submodules and Git LFS files, and says so. The installer
  adds the package `git-core`; a server that is updated gets it with the
  update. `GET /websites/sites/{id}/git`, and `POST` `/git/connect`,
  `/git/deploy`, `/git/automatic` and `/git/disconnect`. Proof: `proof.sh git-deploy`.
- A server manager for FOSSBilling (`integrations/fossbilling`): activating a
  hosting order makes a WordPress website on the panel, and suspend,
  unsuspend, change of hosting plan and cancel act on it, over verified HTTPS
  with a "Websites only" API token. It changes or deletes a website only when
  its own record for the order, the order's domain and the panel's website
  agree, and never picks one by domain. With a client sign-in token, clients
  open the panel from FOSSBilling's client area. See its README.
- A website's page shows its CPU and memory use beside its limits, now and
  over the last day and week, to an admin and to the website's customer,
  and says when the CPU limit held it back or a process was stopped for
  memory (by its own limit, or by a server that ran short), with what to do
  next. The list of websites marks one at its limit
  in the last hour. It counts the website's PHP, cron jobs and SFTP
  sessions, not the web server, database or email. The panel reads the
  cgroup files itself, so the broker gains no operation.
- `install.sh --dns` installs PowerDNS Authoritative 5.1 from PowerDNS's
  repository to host DNS zones on the server (#159, part 1): zones in LMDB,
  the HTTP API on `127.0.0.1:18053` only, its key made once in
  `/etc/sifruno/pdns-api.key` (root, 0600) with only its scrypt hash in
  `/etc/pdns/pdns.conf`, and firewalld's `dns` service opened when firewalld
  runs. It stops before changing anything when another program holds port
  53. DNS is opt-in: install-options records `dns=yes`, so an update from
  the panel adds nothing to a server installed without `--dns`.
- The broker hosts an account's DNS zone in PowerDNS (#159, part 2): it
  reads the zone, makes it for the account's own domain (SOA, the server's
  two name servers, and A for the domain and www), replaces or removes one
  A, AAAA, CNAME, MX or TXT record set, and removes the zone. A change
  names the zone serial it was made from, so two edits never overwrite each
  other unseen. The zone is refused when PowerDNS has it, or a zone around
  or inside it, or when another account's domain is under it. The broker
  sends the API key only while the pdns user alone listens on the API's
  port.
- The broker refuses to delete an account while PowerDNS still hosts its
  DNS zone, or when PowerDNS does not answer whether it does, so no zone
  outlives its account and keeps answering for the domain (#159, part 3a).
  Nothing is removed and the account is unchanged; removing the zone first
  lets the delete go ahead. New broker error codes: `dns_zone_hosted` (409)
  and `dns_unchecked` (503). Zone changes now wait for their turn before
  they read the account, as the delete does.
- A website's Domains and SSL tab hosts its DNS zone, for an admin (#159,
  part 3b): "Host DNS here" makes the zone with the panel's own name
  servers (`--dns-ns1`, `--dns-ns2`) and address (`--dns-ip`), and says
  why it cannot when the address is not a public IPv4 one. The zone's
  records are listed with an edit and a remove each for A, AAAA, CNAME, MX
  and TXT; a record is checked in the form before it is sent, and every
  change names the zone serial the page showed. The section shows the name
  servers to set at the registrar, the zone's recent changes, and "Turn off
  DNS hosting" with a confirmation. New routes: GET
  `/api/v1/websites/sites/{account_id}/dns` and POST `.../dns/enable`,
  `.../dns/records` and `.../dns/disable`. Only an admin hosts a zone or
  turns it off; a customer who may open the website reads its zone and
  changes its own records (below).
- `install.sh --dns --dns-ns1 NAME --dns-ns2 NAME` names the two name
  servers of the DNS zones this server hosts (#159). Both or neither, with
  `--dns`, as two different lowercase host names; they become the panel's
  `--dns-ns1` and `--dns-ns2`, install-options keeps them, and an update
  from the panel passes them on. Without both, the panel hosts no new zone, and the
  installer's summary says so.
- "Update all" after a WordPress update check: the panel backs the website
  up, updates every part the check listed with WP-CLI as the website's own
  user, then asks for the home page again. Nothing is updated when the
  backup fails, and when the home page answered before but not after, the
  result says so and points to the backup taken just before. The job holds
  the website's backup slot, so no other backup or restore runs beside it.
  New routes: the broker's `POST /v1/accounts/{id}/wordpress-update` and the
  panel's `POST /api/v1/websites/sites/{account_id}/wordpress-updates`
  (admins only); the website's backups gain `last_update`.
- "Check for updates" on a WordPress website's Overview: which WordPress
  core, plugin and theme updates wordpress.org offers, with the installed
  and newer versions. The check runs WP-CLI as the website's own user,
  without loading its plugins or themes, and changes nothing. New routes: the broker's
  `POST /v1/accounts/{id}/wordpress-updates` and the panel's
  `GET /api/v1/websites/sites/{account_id}/wordpress-updates` (admins only).
- Client-area sign-in from WHMCS: "Login to Panel" signs a website's
  customer in to the panel with a one-time link (one use, 60 seconds). It
  needs one customer login for the website, and an API token with the new
  "Websites and client sign-in" access, which can open those customers'
  websites with their full access; Websites only tokens are refused.
- The WHMCS client's customer login is made by the panel on the client's
  first "Login to Panel" click (whmcs-<client ID>, one per client, shared
  by the client's services), and that click opens its setup. The new
  route, `POST /api/v1/websites/sites/{account_id}/customer-login`, is for
  "Websites and client sign-in" tokens only and only adds websites to a
  login the same token made.

- The WHMCS module changes a service's package: it sets the new
  product's PHP version and then its disk limit on the panel. It refuses
  a smaller disk limit before sending anything, and a blank disk limit
  leaves the disk alone.

- The WHMCS module imports usage every day. For each active or suspended
  service it saves the website's disk use, disk limit and this month's
  traffic in WHMCS. It makes one read of the panel per server, and finds
  each service's website by its saved account ID, never by domain.
- **Files › Copy to** copies a file, a folder or a selection into another
  folder of the same website, for admins and the website's customers.
  Choose the folder the same way as for Move. A copy never replaces
  anything: if a name is already there, nothing is copied and the panel
  says which name. Links, devices, pipes and sockets are left out, and
  permissions are kept without setuid, setgid or sticky bits. If a copy
  cannot finish (a full disk, the quota, a limit), nothing is left behind.
- Customers read their website's DNS zone on its Domains and SSL tab and add,
  edit and remove its records (#159). The host keeps the records the website
  and the server depend on: the addresses of the domain, its www and its
  other domains; every record at or below a name server or the panel's own
  name inside the domain; the records a CNAME at one of those names leads
  to; and any record, such as a wildcard, that changes what one of them
  answers. The page marks those rows with the reason, and the broker refuses
  a customer's change to them (`dns_name_kept`, 409). A domain added after
  the zone was made may be given this server's address, and no other. A
  website takes one customer change at a time and 30 in 10 minutes. (Needs
  human review: root broker, permissions.)
- "Check the name servers", under a hosted zone, says whether the domain uses
  them yet: all, some, others or none, what DNS gives instead, and which of
  them do not lead to this server, with the next step for each (#159).
- An admin puts a hosted zone's name servers right when they are not the
  panel's any more: "Use this panel's name servers" rewrites the zone's NS
  records and the address of a name server inside the domain, and leaves
  every other record alone (#159). New admin-only route: POST
  `/api/v1/websites/sites/{account_id}/dns/nameservers`. (Needs human
  review: root broker, permissions.)
- `panelctl admin reset --username NAME` gets an admin back in who lost the
  password or the authenticator app, over SSH, without stopping the panel or
  moving `admins.json`. Run as root, it ends that admin's password,
  authenticator, passkeys and sessions and prints a setup link that works
  once, for 24 hours. Other admins, customers and API tokens are not touched.
  It is refused over the HTTPS address and for anyone but the access key, and
  Activity lists it. Finish the setup before going back to an older release:
  while a reset waits for its link, such a release refuses `admins.json` and
  does not start. (Needs human review: sign-in.)
- Each hosting account has two disk limits beside processes, memory and CPU:
  50 MiB and 2000 operations a second by default, for reading and again for
  writing. **After the update they apply to existing accounts too**, from the
  root broker's next start. A normal WordPress website should not notice
  them; a large copy, scan or import runs slower instead of holding up every
  other website. Raise them for one website under Settings › Limits, or with
  `panelctl accounts plan` (`--io` and `--iops`, together with `--processes`,
  `--memory` and `--cpu`). Where systemd finds no disk under the homes (NFS,
  for example), those limits are skipped and the others hold. (Needs human
  review: root broker.)
- Every database user the panel makes may hold 25 connections at once, so one
  website can no longer take every connection of the server. An admin can
  choose another number, 1 to 1000, when making the user. **Existing database
  users of Sifruno's accounts that have no limit get 25 once, at the panel's
  first start after the update**; a limit that is already set stays, and one
  an admin takes away later is not put back. If MariaDB has its own
  `max_user_connections`, users without a limit follow that instead. A
  website that needs more sees MariaDB error 1226: as MariaDB's admin, run
  `ALTER USER 'name'@'localhost' WITH MAX_USER_CONNECTIONS 60` with the
  number it needs. (Needs human review: permissions.)
- A website's page changes which customers can open it, for an admin, and
  Hosting accounts marks the accounts that have no website.
- Search (Ctrl+K) views the panel as a customer, and suspends or resumes a
  website after a confirmation.
- The sign-in form says what to do after losing the password or the phone: a
  customer asks the host for a new setup link; an admin uses the access key
  on the server or resets the sign-in there.
- A website moved without its old certificate answers https on this server
  before the DNS changes, with a temporary certificate that browsers warn
  about. The real certificate replaces it after the domain points here, when
  certificates are set up. The Move page, Domains and SSL and the Overview say
  so, and when the old website sends its visitors to https, the comparison
  says why its pages could not be compared. (Needs human review: root broker,
  migration cutover.)
- A website whose database has views, triggers, stored functions or
  procedures, or events is backed up and restored; until now it had no
  backup at all. A restore makes each one as the website's own database
  user, never as root, through a second password that user has for that
  moment only. A restore that cannot make them is refused before anything
  changes: no database user with the rights, a MariaDB that lets only
  administrators make triggers, or an event in a time zone it does not
  know, with the command that fills its time zone tables. A database with
  an Oracle-mode package, or a view that no longer works, is not backed up,
  and the result says why. (Needs human review: root broker, credentials.)
- Bring back a lost server's websites from the Backups page: "Open old
  backups" takes the storage's details and the backup password saved when
  it was set up, "Find old websites" lists the backups of websites that are
  not on this server, and Restore puts one into a website here, its
  databases included. A WordPress website's `wp-config.php` is pointed at
  its new database, and a trigger, routine, event or view that names the
  old database is changed to name the new one; one where that is not
  certain is left out and named. A customer login brought back from the
  copy can be given its websites again: the lost server's drop out of it
  when the change is saved. New routes, admins only and not for API tokens:
  POST `/api/v1/websites/backup-storage/open`, GET `.../old-websites` and
  POST `.../old-websites/restore`; the broker's `POST /v1/backup/open`,
  `GET /v1/backup/old-websites` and `POST /v1/accounts/{id}/restore-old`.
  (Needs human review: root broker, permissions, credentials.)
- The server's own settings go off the server too: each night, before the
  websites, the panel's state (customers, sign-ins, settings, activity) and
  the broker's records are copied to the backup storage, and "Copy now" on
  the Backups page does it at once. A failed copy is an alert. The backup
  password is not in the copy: without it nothing in the storage can be
  opened, so keep it somewhere else. `hostbroker --list-server-copies` and
  `--fetch-server-copy` bring a copy back, and docs/installation.md has the
  steps ("Rebuild on a new server"). (Needs human review: root broker,
  credentials.)
- A website's DNS zone can take records from a zone file (#159): one that
  cPanel, Cloudflare or BIND wrote, pasted or chosen from the computer, by
  the admin or the website's customer. The page shows which records are
  new, which are there already, what each one replaces and what is left out
  with the reason, and writes only what is ticked, MX last. The website's
  own address, the name servers and the names the host keeps are never
  taken from the file. Mail goes on to the old server: an MX record that
  names the domain itself gets a name with the old address, and one whose
  server would have no address is refused. When anything changed since the
  person looked, nothing is written. New routes: POST
  `/api/v1/websites/sites/{account_id}/dns/import/preview` and
  `.../dns/import`, GET `.../dns/import/old`. API tokens are refused.
- A move from cPanel keeps the old server's DNS zone file with the
  website, read over SSH, with the WHM login or from the backup file, and
  the website's Domains and SSL page offers its records under "Records from
  the old server" (#159). The move itself changes no DNS record. A zone
  that the old server does not give is a note of the move and never stops
  it; a backup file that holds none says so.
- DNSSEC for a website's DNS zone hosted here (#159), for an admin: "Sign
  this zone" makes a key and signs every answer, and the page shows the DS
  record and the DNSKEY for the domain's registrar. It says when to enter
  them: two days after the last of the name servers' change and the signing,
  since resolvers that still have the answers from before would refuse the
  domain. "Stop signing", and "Turn off DNS hosting" for a signed zone, look
  the DS record up first and are refused while the registrar has one, or
  when the panel cannot tell, unless the admin types the domain. The key is
  on this server only and in no backup. New routes: POST
  `/api/v1/websites/sites/{account_id}/dns/sign` and `.../dns/unsign`; the
  zone's answer has `signed` and `keys`. API tokens are refused. After going
  back to an older release, the DNS part of a website that was signed does
  not open, while its zone still answers.
- "Check the name servers" looks up the domain's DS record too, for signed
  and unsigned zones, and warns when it would stop the domain working, such
  as one left from the DNS host before.
- `install.sh --email --mail-host NAME` sets up the Stalwart 1.3.2 mail
  server as a service of its own, as its own user (#158): ports 25, 465, 587
  and 993 over IPv4, its management port on `127.0.0.1:18054` only for a
  caller with the broker's client certificate and API key, a spam filter
  whose rules come with the pinned download, at most 300 messages an hour
  from one domain, and a copy of the mail every night, of which two stay. It
  stops before changing anything when another program holds a mail port, when
  there is a Stalwart that Sifruno did not set up, and with too little
  memory. An update to a newer Stalwart keeps the older program and a copy
  of the mail, and puts both back when the newer one does not work. Email is
  opt-in: install-options records `email=yes` and `mail_host`, so an update
  from the panel keeps it, and adds nothing to a server installed without
  it. (Needs human review: root installer, credentials.)
- Email hosting for a website's own domain, on a server installed with
  `--email` (#158). An admin turns email on or off for a website and sets
  how much room its mailboxes may take together; the admin or the website's
  customer makes mailboxes, gives them a new password or another size, and
  deletes them. The Email page shows the settings for a mail program and
  the MX, SPF, DKIM and DMARC records, and says how the zone on this server
  stands to them. "Write these records" shows what each one replaces and
  then writes them there, the MX record last: an SPF record already there
  keeps its other senders, a DMARC record there stays, and two SPF records,
  one that already asks for ten DNS lookups, or a CNAME at the name are left
  alone with the reason. New routes: GET
  `/api/v1/websites/sites/{account_id}/email` and eight POSTs under it. An
  API token may use none of them, and a mailbox's password is in no answer,
  log line or activity entry. A mailbox password may not begin with `$` or
  `{`, which the mail server would take for another password's stored hash.
- The broker's email operations (#158), over Stalwart's management port on
  `127.0.0.1:18054` with a client certificate and an API key of its own. It
  changes only the account's own domain and journals each change before it
  asks for it. Suspending an account stops its mailboxes signing in and
  sending while mail keeps arriving, and resuming opens them again. When
  the mail server is stopped at that moment, the website's change stands,
  its answer says that the mailboxes do not follow yet (the new
  `mailboxes_pending`, which the panel shows as a warning), and the broker
  tries again every minute, also after a restart of its own, until they
  do. (Needs human review: root broker, credentials.)
- The panel gets the mail host's certificate from Let's Encrypt and renews
  it, as it does for its own name, and the broker gives it to the mail
  server, which reads it without a restart (#158). A certificate for another
  name, or one that its key does not fit, is refused. (Needs human review:
  root broker, credentials.)
- Forwarders and a catch-all for a website's email (#158), for the admin and
  the website's customer. A forwarder passes the mail of an address on to one
  to ten mailboxes or outside addresses, never to another forwarder, with up
  to 50 for each website. One mailbox can take in the mail for addresses that
  do not exist; without that, such mail is refused. The Email page names the
  addresses whose mail is lost because they do not exist here. Deleting a
  mailbox takes it out of the website's own forwarders and catch-all, and the
  page says beforehand when another website's forwarder leads to it: whose it
  is only to the admin. While a website is suspended, an admin can still
  delete a forwarder or turn the catch-all off. A change made from an
  outdated page is refused. (Needs human review: root broker, permissions.)
- What the mail server lets through is set for a server that many websites
  share (#158). Off is Stalwart's limit of 25 messages an hour from one
  sender's domain to one address, which held up a provider's, a contact
  form's and bounce mail. The server's own address, from which all websites
  send, cannot be shut out by one of them, and one website or address can use
  only a part of the queue. One outside server may send 200 messages an hour
  to one address, and forwarders pass on 1,000 an hour from outside to one
  receiving domain; the rest waits. A signed-in mailbox cannot ask where a
  forwarder leads (EXPN is off). `docs/installation.md` lists the limits.
  (Needs human review: root installer.)
- An admin can make a moved website's old mailboxes here with the passwords
  people use now (#158). On the website's Email page, "Bring mailboxes from
  the old server" connects to the cPanel server as root over SSH, lists the
  mailboxes of the website's domain and makes the ticked ones. A mailbox
  whose password cannot come along needs a new one. The broker keeps, for each
  mailbox, a key that can only add mail, for 30 days, readable by root alone;
  it goes when the website is deleted. The routes are
  `GET /api/v1/websites/sites/{id}/email/move`, `POST .../move/look` and
  `POST .../move/mailboxes`, for admins only. (Needs human review: root
  broker, credentials, permissions.)
- An admin can copy the old mail of these mailboxes from the cPanel server
  (#158): "Copy the old mail" on the same card. Folders, dates and flags are
  kept, and nothing changes on the old server. The copy goes on with the page
  closed and after a restart, can be stopped, goes on where it stopped, and
  lists each message that could not be copied and why. A copy that was cut
  off can leave a message twice, and the page says how many at most. The
  messages are read by a new program without privileges, `sifruno-mailcopy`,
  which can reach only this server's mail server, with a key that can add
  mail and not read it.
  The routes are `POST /api/v1/websites/sites/{id}/email/move/copy`,
  `POST .../move/stop` and `GET .../move/report/{name}`, for admins only.
  (Needs human review: root broker, root installer, credentials,
  permissions.)
- The same card leads through moving the domain's new mail from the cPanel
  server to this one (#158): it looks up where new mail arrives now, says
  what to do about the MX record and Email Routing, and "Copy new mail"
  brings what came since, with the number of new messages and up to when the
  old mail is here. "Finish" then ends the move: each mailbox's key for
  adding old mail is removed at the mail server and what was kept for the
  copy is deleted. The mailboxes, their mail and passwords stay, and so does
  the list of what was not copied. The dialog says before what stays on the
  old server. The routes are
  `GET /api/v1/websites/sites/{id}/email/move/arrival` and
  `POST .../move/finish`, for admins only. (Needs human review: root broker,
  credentials, permissions.)
- Looking at the old server's mailboxes also shows the domain's forwarders and
  its default address there (#158), and "Make them here" makes the ticked
  ones. What cannot come along is listed with why and what to do: a forwarder
  that leads to a program, one with more than ten addresses, an address that
  is a mailbox there too, automatic replies and mailing lists. Of a program
  only that there is one is told, never its command. Nothing that is already
  here is replaced. Before the domain's mail is switched, and before the move
  is finished, the page names the forwarders that are not here and what else
  changes for mail to the domain. (Needs human review: root broker.)
- The old server's WHM login brings a moved website's mailboxes, old mail and
  forwarders too (#158), not only root SSH. The panel asks WHM and has WHM
  allow the move's own key, so nobody runs a command on the old server; its
  SSH port still has to be reachable. The login is in the panel's memory
  alone. After a restart, copying, Copy new mail and Finish go on, and the
  page asks to sign in to WHM again before it lists or brings more. That
  gives the open connection its login back: no second key is made, and a copy
  that is on goes on. The login is kept only when WHM lists the connection's
  own key for root. The new route is
  `POST /api/v1/websites/migrations/sources/{id}/login`, for admins only.
  (Needs human review: root broker, credentials.)
- A cPanel backup file brings a moved website's mailboxes, their passwords, the
  forwarders and the old mail too (#158), for when nobody can sign in to the
  old server any more. The Email page uploads it, up to 32 GiB. The broker
  unpacks only what belongs to the website's own domain while the file
  arrives, into `/var/lib/sifruno-mailfile`, for root alone, and deletes that
  with Disconnect, with Finish or after 24 hours. Updates, rollbacks and server
  backups do not copy it. The page says from when the newest message is, since
  later mail is not in the file; a newer file adds what is not here yet. A
  message that lies in two folders, or in two mailboxes of the domain, comes in
  both. One of which the file has only a link into another domain's mail is
  counted and named as not copied. The new route is
  `POST /api/v1/websites/sites/{id}/email/move/file`, for admins only. Before
  going back to an older release press Disconnect, and wait until
  `/var/lib/sifruno-mailfile` is empty: its broker refuses every move while a
  backup file is connected. (Needs human review: root broker, credentials.)
- A customer restores its own website from a backup, on the website's
  Backups tab: the files, the databases or both, after typing the domain.
  The website is first backed up as it is: restoring that backup, which the
  list marks, puts back what the restore replaced, while files and tables the
  restore added stay. When that backup fails, nothing is restored. The
  weekly clean-up now keeps every backup from the last 7 days, not one a day,
  so a second restore on the same day does not cost the first one's.
  While the website is suspended its customer restores nothing and is
  offered to ask its host. Running a backup by hand and the restore test
  stay the admin's, and an admin's own restore is as before. The website's
  backups gain `suspended`, and a restore's result `before` and
  `before_failed`. (Needs human review: permissions.)
- Bring back one file or folder from a backup, for a website's customer and
  for an admin. **Browse files** beside a backup on the Backups tab opens its
  folders as they were that night. A file or folder is shown beside what the
  website has under that name now, then restored in one of two ways. Restore
  here puts it back where it was, after a backup of the website as it is now,
  whoever asks; files added to a folder since stay. Restore as a copy puts it
  beside the original under a free name, and replaces nothing. A copy gets its
  name when it is whole: one that stops part way, when the disk is full, is
  removed again. A file put back that stops part way is said to be
  incomplete, with the backup that has it. The server lists three folders of
  backups at once, one for each website, and says when it is busy. A file
  never replaces a folder, or a folder a file, and `public_html` itself comes
  back with a whole restore only. The website's Recent activity names the
  file or folder, and the copy. An API token may list a backup's files, as it
  may list a website's, and restores nothing. The new routes are
  `GET /api/v1/websites/sites/{id}/backups/files` and
  `POST /api/v1/websites/sites/{id}/backups/restore-file`; the broker's are
  `POST /v1/accounts/{id}/backup-files` and
  `POST /v1/accounts/{id}/restore-file`. (Needs human review: root broker,
  permissions.)
- A customer changes the PHP settings of its own website, as far as an
  admin allows (decision D-0001). On Settings, under "What customers may
  change", the admin gives each of the six settings the highest value a
  customer may set, or leaves it empty and stays the only one who changes
  it; until one is saved nothing changes for customers. The website's page
  shows a customer its limits, and `memory_limit` never goes above the
  website's memory. A setting the old server locked stays the admin's, and
  a higher value a website has already stays until its customer changes that
  setting. It clears a setting only when what the move brought is within the
  limit too. What the admin set apart from that is kept. New routes, for an
  admin's own session only: GET and POST `/api/v1/websites/php-limits`; the
  answer of `.../php-settings` gains `limits` and, for a customer,
  `limits_revision`, which its change sends back. The panel keeps the record
  as `php-limits/limits.json` in its state. (Needs human review:
  permissions.)
- Alerts by email. On Settings, under Alerts, an admin gives the panel one
  SMTP account (TLS from the start or STARTTLS, never without encryption, and
  only a server whose certificate is trusted), sends a test, and names up to
  five addresses that are told when something starts or stops needing
  attention. It works beside the webhook or alone, and each is told by itself.
  An email that fails is tried again after 5, 10, 20 and 40 minutes, then
  every hour, for that address only. One whose address the mail server refuses
  for good is not, and one the server took without an answer is sent once
  more, as it may have arrived. The password is kept in the panel's state, is
  never shown again, and is asked for again when the server or user name
  changes. New routes, for an admin's own session only:
  `/api/v1/outgoing-email` with `/test`, and `/api/v1/alerts/email`. Addresses
  are plain ASCII. (Needs human review: permissions, credentials.)
- Setup links by email. Once that account is saved, the page that shows an
  admin a customer's new setup link, or that of a person of a customer, can
  email it: the address on the customer's record is filled in, and the
  message is the one "Copy message" copies. The server writes it, sends only
  a link that still works, and only from a panel with an HTTPS address of its
  own. An admin's own link is never emailed, and Activity names the login,
  not the address. When the mail server refuses it, Activity says that the
  link was not sent, and says the same of a test email and a test alert.
  Nothing is sent by itself. New route, for an admin's own session only:
  `POST /api/v1/outgoing-email/setup-link`. (Needs human review: sign-in,
  credentials.)
- Named plans. On Customers, Plans, an admin names a set of limits (disk,
  processes, memory, CPU, disk speed), such as Starter or Business. A plan is
  chosen when a website is made or moved here, or on its Settings tab; one on
  no plan is "Custom". Changing a plan changes no website by itself: the page
  lists the websites that still have the old limits, and those whose limits
  were changed on the website itself, and the admin says which get the new
  ones. A plan in use cannot be deleted. In WHMCS a product can name a plan instead of its
  limits. New routes, admins only: GET and POST `/api/v1/websites/plans`, POST
  `.../plans/{id}` and `.../plans/{id}/delete`; a website's `.../plan` takes a
  plan's id. The panel keeps them in `plans/` in its state. (Needs human
  review: root broker, for the soft disk limit's rule and for waiting for a
  plan change to end.)
- More than one admin. Security › Admins adds another admin with a setup link
  that works once and for 24 hours, sends a new link, resets another admin's
  sign-in, or removes an admin. Each change asks for your own password and
  code, or your passkey, and Activity names who did it to whom. Removing or
  resetting an admin also ends the setup links of admins who are still
  waiting, because whoever is removed may have made or seen one; the dialog
  names them. The last admin cannot be removed. `panelctl admin reset` takes
  the username when there are several. While an admin waits to set up, an
  older release does not start: `docs/installation.md` says what to do before
  going back. (Needs human review: sign-in, permissions.)
- Security shows whose session each one is, and an admin can end another
  admin's.
- Several logins for one customer. On Account, under "People who can sign
  in", a customer adds up to 10 people, such as a web designer, sends each a
  setup link, resets a sign-in or removes someone; each change asks for the
  customer's password and code, or its passkey. An admin does the same from
  the customer's menu on Customers, and can turn one off. A person signs in
  as `bakery.ali` with their own password and authenticator app, reaches the
  customer's websites and no others, and is named in Activity. Turning the
  customer off stops its people too. New routes: `/api/v1/session/people` and
  its `/{username}/add`, `/setup-link` and `/remove`, and POST
  `/api/v1/session/customers/{username}/people`; a customer login gains
  `people` and `of`, a person's session `person`. While a person exists, an
  older release does not start: `docs/installation.md` says what to do before
  going back. (Needs human review: sign-in, permissions.)
- A customer can be a reseller. On Customers, "Make a reseller" in a login's
  menu says how many customers it may have, 1 to 100. The reseller signs in as
  before and has a Customers page: it gives its customers logins for its own
  websites, sends each a setup link, changes their websites, name and email,
  resets a sign-in, turns one off or on, and removes it. Its customers see
  their websites only, and it sees no other customer. It does not make,
  suspend or delete websites, or choose plans. The admin's list says who is a
  reseller and who is under one, and its search finds them together. A website
  one of a reseller's customers has cannot be taken from the reseller, and a
  reseller with customers cannot be removed: the panel names the customer to
  change first. Turning a reseller off does not stop its customers; the dialog
  says so. A billing system's sign-in link for a website of a reseller's
  customer opens the reseller, who is its client. A reseller cannot use a
  username with a dot or one that starts with `whmcs-`. New routes: POST
  `/api/v1/session/customers/{username}/reseller`,
  and `/api/v1/session/my-customers` with its `/{username}/websites`,
  `/profile`, `/state`, `/setup-link` and `/delete`; a customer login gains
  `reseller` and `under`, a reseller's session `reseller`. While a reseller
  exists, an older release does not start: `docs/installation.md` says what to
  do before going back. (Needs human review: sign-in, permissions.)
- Activity has a second tab, "Sign-ins": who signed in to the panel, how (a
  password and a code, a passkey, a setup link, a sign-in link or the
  server's access key), when, and from which internet address. A sign-in
  that was refused is not listed. The newest 5,000 to 10,000 are kept, apart
  from the changes, so neither pushes the other out. They start with this
  version; an older release after a rollback ignores them and adds none.

### Changed

- Activity says who made a change: the admin's username, "Access key", or the
  API token's name (its ID is under Technical details), also while an admin
  views as a customer, and its search finds them. Entries made before this
  read "Admin" or "An API token" as before. A release without this still
  reads the new entries. (Needs human review: permissions.)
- Activity names a website that was deleted. Its line said "a deleted website".
- A new DNS zone carries every name that already works on this server: besides
  the domain and its www, the website's other domains, and a name server or
  the panel's own name inside the domain (#159). "At the domain's registrar,
  set its name servers to" lists the zone's own name servers, not the panel's
  options, which may have changed since.
- The panel hosts new DNS zones only when `--dns-ns1` and `--dns-ns2` were
  both given, and the tab says how to set them (#159). Zones already hosted
  keep working, and the WHM API keeps its defaults.
- The Files menu opens the only website there is. The steps of a new or moved
  website say HTTPS, cron jobs and move key, and the Customers page says what
  it is for.
- An account cannot be deleted while its email is hosted, or while the mail
  server does not say whether it is (#158). Nothing is removed; turning
  email off first lets the delete go ahead. New broker error codes:
  `email_hosted` (409) and `email_unchecked` (503).
- The mail server's own name is kept for this server as the panel's is
  (#158): no website may take it as a domain, and in a zone hosted here its
  address record cannot be changed away from this server.
- The DNS help, a move's cutover step and a website's download say when this
  server takes a domain's email, now that it can.

### Fixed

- Moving a website says that its files and databases are copied once, and
  what to do when something changed on the old website after the copy.
- A folder in `/home` that is no website's, such as the home of a Linux user
  an admin adds, made the server refuse every change, and the panel only said
  that an account needs a check. The panel now names the folder under
  **Hosting accounts** and in **Needs attention** (and so in an alert), with
  what to do, and so does the broker's log. (Needs human review: root broker.)
- A phpMyAdmin that a person had open went on for up to an hour after their
  panel login was reset, turned off or removed, had lost the website, or had a
  new password. It now ends at once: its next page asks for a new sign-in, its
  unused link is refused, and the panel removes its temporary database user.
  That is so too when a billing system gives the website to another client's
  login. Signing out of the panel still leaves it to run out by itself. (Needs
  human review: sign-in.)
- A backup file that is uploaded to move a website is no longer in the copies
  that an update and a rollback keep. It lay in the broker's state for up to 24
  hours, and those copies take the state whole: up to 32 GiB, with the
  website's databases, stayed until three newer copies had come. It now lies
  in `/var/lib/sifruno-mailfile`, for root alone, and is deleted as before. A
  move that is open during the update goes on. A copy made before this can
  still hold such a file: as root, look with
  `ls -l /var/lib/sifruno-rollback/*/sifruno-broker/migrate/*/archive`. (Needs
  human review: root broker.)
- "Move a website here" asks for the WHM login again after a panel restart.
  The panel keeps that login in memory only, so a restart loses it. The page
  then said "Press Stop and remove the key" on a form without that button.
  It now has a step to sign in to WHM again for the connection that is open,
  and goes on to the list of accounts: nothing is made or closed on the old
  server. The same step comes when WHM refuses the login it took before, and
  when a move cannot start for want of it. The server names it with the code
  `signed_out` in the answer to `GET .../sources/{id}/accounts`. (Needs human
  review: credentials.)
- A website moves from a cPanel backup file whose account holds many
  messages. Mail does not move, but each message counted as one of the
  100,000 files a website may have, so a backup with that many was refused
  whole. Mail, logs and the other parts that stay behind have a limit of
  their own now, two million files. (Needs human review: migration, root
  broker.)
- A move copies the old server's certificate also when that server takes more
  than 45 seconds to answer. Until now the move then went on without it and
  said that the account service did not answer. (Needs human review: root
  broker, migration cutover.)
- The list of a website's backups is no longer cut off after a minute when
  the storage answers slowly; it may take three.
- Deleting a website removes its access and error logs, with their rotated
  copies, and its folder in OpenLiteSpeed's configuration, with the copies
  OpenLiteSpeed keeps there. Until now both stayed on the server for good. The
  delete's confirmation says that the logs go. (Needs human review: root
  broker.)
- Websites answer on a server installed with OpenLiteSpeed 1.9.6 (released
  2026-12-11). Its workers run as a user of their own, `lswrkr`, and Sifruno
  gave read access to `nobody`, so every website answered 403 Forbidden. The
  installer now gives the broker the user the workers really run as, and the
  broker gives that user every website at each start, so an update repairs a
  server installed since then without touching the websites. Servers with an
  older OpenLiteSpeed config are unchanged. (Needs human review: root broker,
  permissions.)
- `sifruno-rollback --restore-state` works on a real server. Until now it left
  every account waiting for recovery, and with an account made since the copy
  the broker did not start at all. The command now checks the saved records
  against the server's accounts before it stops anything, also in a dry run,
  names each account that does not match, and makes the restored records
  ready before they go into place. (Needs human review: root broker.)
- `install.sh --dns` works with SELinux enforcing: PowerDNS could not open its
  API port, so no zone could be made. The installer now gives port 18053 the
  label PowerDNS may use, and PowerDNS copies no zone to anyone. (Needs human
  review: credentials.)
- One DNS record set is bounded to 16 KiB, with its own refusal
  (`dns_set_too_large`, 422), instead of growing too large for one DNS answer
  (#159).
- When the DNS server does not confirm a change, the panel says it cannot tell
  whether the change was made and to reload the page, instead of saying that
  nothing was changed (#159).
- The website download's list no longer says that Sifruno does not host the
  DNS zone (#159). It says that no backup holds the zone yet, and turning DNS
  hosting off warns to copy the records you still need first.
- Messages only an admin reads give the next step on the server instead of
  "ask whoever runs this server": what to check when the database server is
  down, `openlitespeed -t` for a refused web server change, and Settings ›
  Panel address for phpMyAdmin. A customer whose sign-in cannot be saved is
  told to tell the host.
- The broker logs why a restore could not give the web server access again,
  and why an export could not read or write a file.
- The certificate renewal notice fits a phone.

- The WHMCS usage import no longer stops at one service it cannot read,
  and writes nothing to services that share one account ID: it names
  them so you can fix the data.
- Extracting an archive and Copy to… no longer flush the whole disk. They
  now make durable only the files and folders they wrote, so one site
  extracting or copying many small files no longer slows other sites, and
  another site's disk error can no longer make an extract or a copy fail.
- The file manager's helper, not only the panel, now refuses to write,
  upload, make a folder, delete, change permissions or rename in a
  website's `.lsns` folder (OpenLiteSpeed's working folder), and to move
  anything into it. Listing, reading and downloading it still work.

- On a filesystem that cannot rename without the risk of replacing a file,
  Rename, Move, Compress, Copy and Extract into a new folder now stop and
  say so, and an extract into an existing folder counts those files as not
  placed. Before, the helper checked the name and then renamed, which could
  replace a file another process made in between. Nothing is replaced.
- API tokens have an access scope. **Websites only** (`scope: websites`)
  reaches only the calls the WHMCS module makes: listing and reading
  websites, reading a creation job, creating a WordPress website, and
  suspending, resuming, changing PHP, resizing or deleting a website.
  Everything else answers 403 `token_scope`. **Full admin access**
  (`scope: admin`) is the old behaviour. Security › API tokens preselects
  Websites only and shows each token's access. Existing tokens, and
  creates that leave `scope` out, stay admin. Tokens made after upgrading
  record their scope, so an older panel can no longer open the token file
  (it reports the file as invalid) rather than read a Websites only token
  as admin.

### Security

- The panel on the server itself (127.0.0.1:8080) now asks for sign-in
  before it answers any `/api/` or `/openapi` request, as it does over
  HTTPS. Before, server readings, services, status, platform, the change
  journal (`/api/v1/trail`), the AI budget and the API description
  answered anyone on the server, including a customer's PHP or cron job.
  An admin's session, an API token (on the parts of the API tokens may
  use) or a customer's session (on its own routes) still work. Home and
  Server health on the server now show the sign-in form first.

- When a request needs a sign-in, the answer (401 `unauthorized`) now says
  "Sign in to the panel to continue. Your session has ended or was never
  started." Before, it said "Operator session required", which gave no
  next step.

## [0.4.0] - 2026-12-13

This is a Phase 1 test release. Before hosting paying customers, the
root broker, sign-in and permissions changes need human review, and
website moves need testing on HostLelo's own cPanel servers.

### Added

- Admins can set the disk limit when creating a WordPress or PHP website.
  The panel, creation API (`quota_mib`) and WHMCS WordPress module accept
  1024 to 1048576 MiB. Leaving it out keeps the 1 GiB default.

- To give a running website more room, open **Settings › Disk space** and
  enter the new total in MiB. Only an admin can raise the limit. The
  website keeps its PHP settings. If someone changed the website in the
  meantime, reload it before trying again.

- `panelctl accounts plan` can set process, memory and CPU limits together.
  Omit all three to keep the current limits. `panelctl accounts disk` takes
  the new total in MiB for a disk increase. Each change needs the current
  revision from `panelctl accounts list`.

- On the Databases tab, **Connect an app** copies the host, database name
  and username for a user who has access to that database. The password
  is not included.

- When creating a MariaDB user, admins can set **Connection limit** to
  any whole number from 1 to 1000. It limits simultaneous connections
  for that user. Leave it blank to use the server default. Existing users
  keep their limits.

- **Files › Compress** makes a ZIP beside a folder or a selection of
  files and folders. Compressing a folder from its menu puts its contents
  at the top of the ZIP. Ticking the folder includes the folder itself.
  The ZIP never replaces an existing file. The panel reports skipped
  entries, including links.

- **Files › Extract** unpacks `.zip`, `.tar`, `.tar.gz` and `.tgz` files
  for admins and the website's customers. Choose a new folder or extract
  here. In an existing folder, replacing files is optional. Replaced
  files keep their permissions.

  The website's own user unpacks the archive in a hidden folder. Links
  and devices are skipped. The panel refuses paths outside the destination,
  files over 1 GiB and archives over 4 GiB unpacked. It checks available
  space before unpacking.

  A new folder goes into place all at once. In an existing folder, a
  change to a name or permissions during extraction can leave only some
  files in place. The panel reports how many files and folders it could
  not place and why. A timeout or a change to permissions can leave a
  temporary folder behind.

  On a live site, extractions that may have put files in place queue a
  web server restart for `.htaccess` changes. Several requests can share
  one restart.

- **Settings › Panel address** shows admins where the panel answers,
  which certificate it serves and when it expires. For Let's Encrypt,
  it shows when renewal is due and whether it is overdue. For a
  self-signed certificate, it explains why the panel uses one. To change
  the panel names over SSH, the page gives the `get.sh` command for a
  published release or `./install.sh` for an untagged development build.

- **Settings › Alerts** and the webhook, when enabled, now report active
  websites using 80% or more of their disk limit, hosting accounts that
  need a check and failed restore tests. Reaching the disk limit triggers
  a separate alert.

- Home, Settings › Alerts and the webhook, when enabled, report when
  systemd shows OpenLiteSpeed, MariaDB or the Sifruno broker has stopped.
  A missing reading keeps the last alert until the service is seen
  running again.

- Admins can copy a website's account ID from Overview › Details ›
  Technical details to reconnect a WHMCS service to its website.

- Before replacing an installation, the installer briefly stops the panel
  and broker to save a recovery copy. It keeps the last three complete
  copies. As root, run `/usr/local/lib/sifruno/bin/sifruno-rollback` to
  list them. Add `--dry-run NAME` to preview or `NAME` to restore a
  release. Rollback keeps current panel and broker state by default.
  It does not restore websites or databases or undo package upgrades.

### Changed

- Home › Get started opens an eligible website's Backups tab. If no backup
  is listed, choose **Back up now** before **Test a restore**. A failed
  test links to its result on Server › Backups, even for a deleted website.

- A website's Backups tab offers **Download as a cPanel backup** even
  before nightly backup storage is set up. If the panel loses track of
  the file, **Try again** checks its status without starting a new export.

- When certificates are not set up on the server, Home, Get started,
  Websites, Overview and Domains and SSL explain what is missing. The
  website list and detail API responses include `certificates_set_up`.
  Admins get a command to run the installer again and a reminder to keep
  the options in `/etc/sifruno/install-options`. Customers are directed
  to their host.

- When a changed `public_html` blocks certificate renewal, the panel
  explains when to move or rename the folder back in Files and when to
  contact the host. HTTP-only aliases explain when certificates are off.

### Fixed

- After the first admin finishes setup, the confirmation includes the admin
  role immediately, so role-dependent controls stay available instead of
  appearing only after the next session refresh. (Needs human review:
  `internal/operator/setup.go`.)

- The Backups tab only gives a first nightly backup time when the server
  confirms the website is waiting for that run. After a failed backup,
  customers are told to contact their host without a promise of a retry.

- Panel certificate warnings use the time of the server's response when
  available. When the recorded IPv6 address cannot be compared, renewal
  guidance points to the IPv4 record.

- The Databases tab shows phpMyAdmin setup instructions only when it is
  not set up.

- A late reply to a website change no longer overwrites newer settings
  or makes a partly deleted website look active again. **Copy account ID**
  stays hidden while the website is refreshing and after a failed refresh.

## [0.3.0] - 2026-12-12

### Changed

- The DNS help says that this server serves websites over IPv4 only: a
  domain needs its A record, and an AAAA record (IPv6) must be removed,
  or visitors on IPv6 may reach another server or fail to connect. It
  says so on a website's Domains and SSL tab, at the end of New website
  and on the Email page, which used to say AAAA records "need to point
  here too". Check now explains an AAAA address beside this server's
  address as visitors on IPv6 being sent elsewhere, and says to remove
  the AAAA record; its other steps say "A record" or "A records" by
  their count. When the panel's recorded address is IPv6, no website is
  reached at it: the card lists A records with no value, Check now shows
  "Cannot be compared" instead of a green "Points here", and both say
  why, telling an admin to run `install.sh` again with the server's
  public IPv4 address and a customer to ask their host.
  Why: OpenLiteSpeed listens on 80 and 443 on IPv4 only, on purpose (an
  IPv6 listener sees IPv4 visitors as `::ffff:` addresses that a
  folder's deny list misses), so an AAAA record pointing here sent IPv6
  visitors to a port where nothing listens. Serving websites over IPv6
  needs a change to the root broker and to folder access lists; it is
  not in this change.

- `install.sh` refuses an IPv6 or empty `--public-ip`, and stops with a
  plain message, where it exited with status 2 and no word, on a server
  with no IPv4 address on its default route. Without the `ip` command it
  says to install `iproute` or give `--public-ip`, instead of naming the
  wrong cause. An update from the panel on a server installed with an
  IPv6 `--public-ip` stops for that reason before it changes anything:
  update once from the command line with the IPv4 address (see "Update
  Sifruno" in `docs/installation.md`).

- Pressing a button on a website's Limits form no longer loses the
  click: the field it leaves is no longer marked first, so a message
  appearing under that field cannot move the button away. Save still
  checks every field.

- A customer's setup ends on a welcome instead of jumping to Websites.
  "Your login is ready" shows the panel's address in full with Copy
  address and a line to bookmark it, what each sign-in needs (the
  username, the password and the authenticator app's code; a passkey can
  be added on Account), who to ask when the phone or password is lost
  (the host, by name when set), and buttons to Websites and Account. A
  reload or Back in that tab shows it again; a new setup link, another
  login or signing out ends it. Setup refusals name the host. (Needs
  human review: the setup page, `web/src/CustomerLogin.tsx`, and the
  sign-out in `web/src/shell/AppShell.tsx`.)

- A customer whose login was turned off or removed while signed in is
  told to ask its host to turn it on again or to send a new setup link.
  It used to say "whoever gave you the login". (Needs human review:
  `internal/operator/principal.go`.)

- An admin's Home warns before something runs out. "Needs attention"
  lists a website at or past 80% of its own disk limit (a problem once
  it is full), an API token that ends within 14 days or has ended, with
  its name and the day, and a customer login whose setup link expired
  (a turned-off login is left out). Several websites near their limit
  are one item, fullest first, linking to Websites; each token opens API
  tokens; each expired setup link says to make a new one on Customers.
  "Nothing needs attention" now waits for the customer logins and, when
  the admin may read them, the API tokens. A customer's Home is
  unchanged.

- A failed backup or restore on a website's Backups tab says what
  happened in plain words for both readers. It used to show the admin's
  step ("check the storage server's address, user and host key under
  Backups"), which a customer cannot take. That step and the account
  service's own words now sit under Technical details, an admin is told
  to open them, and a customer is told to wait for tonight's backup or
  ask its host to restore again. Only what the panel shows changes; the
  stored record keeps its words.

- A failed cPanel backup file says what to do next for each problem,
  such as waiting for the file being made, making the file again without
  the certificate, or making a website that is too large smaller, in a
  new optional `next` field of the problem. The message keeps to what
  happened and why, and a step only an admin can take is handed to
  whoever runs the server, which the panel words as the customer's host.

- When Always use HTTPS is refused because the website was suspended
  or changed meanwhile, the panel shows the server's reason instead of
  a general sentence, and says it has read the website again.

- When the panel cannot reach its server while checking the sign-in, it
  says why in words true for an admin and a customer ("This device may
  be offline, or the server may be down or restarting") and gives a
  step either can take. It used to tell everyone to check that Sifruno
  is running. A customer's page load no longer asks for the server's
  readings before the sign-in check answers, so it sends none of the
  requests the server refuses a customer. (Needs human review: the
  sign-in wording in `web/src/lib/auth-api.ts`.)

- A failure to list a website's backups says why in plain words, such as
  "The backup storage server could not be reached, so the backups cannot
  be listed." It used to name `journalctl` and `restic` and send the
  reader to the installer or to "Set it up under Backups", which a
  customer cannot open. The step, the admin's next step and the account
  service's own words now sit under Technical details
  (`snapshots_error_technical`), and a customer is told to try again and
  then contact their host. Refusals to add or remove a domain or a
  redirect, to change Always use HTTPS, and to make a cPanel backup file
  say what happened in the same plain words; the admin's step (update
  Sifruno and restart the account service, or resume the website on its
  Settings tab) moved under Technical details.

- A failed change on Account (the password, the authenticator app or a
  passkey) ends with the reader's own next step: a customer is told to
  contact their host, by name when the admin has set one, and an admin
  to check the Sifruno services on this server. It used to say "tell
  whoever runs this server" to both.

- A customer reads its own line under the page title: "Your websites on
  this server." on Websites, and "Your password, authenticator app,
  passkeys and where you are signed in." on Account.

- A customer's Home lists the customer's own website whose last backup
  failed under "Needs attention", with "Open Backups", and each
  website's name on Home opens that website. Before, the name was a
  picker and the failure showed only on the website's own page. Each
  website in the Websites list carries its last backup from the panel's
  own record (`last_backup`), so Home makes no read of its own and lists
  nothing in the backup storage.

- The menu entry under the Server heading is Health, not Server again,
  and its pages are headed Server health, so the menu, the browser tab
  and the page agree. API tokens is listed under Security.

- A suspended website whose last backup failed is in the admin's "Needs
  attention" and in Alerts, as an active one is. The nightly backup backs
  up suspended websites too, but the check left them out, so a failed
  backup of one went unseen. A suspended website's certificate is still
  left out: it is not renewed on purpose.

### Added

- Move a website here lists the moves in progress and the recent ones,
  newest first. It shows the moves among the server's 20 newest attempts
  to create or move a website, failed ones included, and says that an
  older move is not listed. Each line names the website and where it
  comes from, and says where the move is: copying (step N of M),
  comparing, finishing, copied, ready for Cutover, failed, stopped by a
  panel restart, or website deleted since. It links to the move's own
  page; a failed or stopped move says what happened, why and what to do
  next. A move that failed while the server is still removing what it
  made here now says so, on the list and on the move's page, instead of
  "Copying". While the server makes or moves a website, the page says it
  does one at a time and links to the move that runs.

- The Websites list marks a website that is being moved in, with a link
  to its move, and shows a move whose website has no row yet as one line
  above the list. A partly deleted website gets no mark. Customers, and
  admins viewing as a customer, never see the admin's moves.

- A move's own page no longer offers Compare again, Accept the
  differences or Mark ready for Cutover when they cannot apply. When the
  website the move made was deleted since, the page says so, when, why
  its last steps no longer apply and what to do next (start a new move),
  with the job and the server's 409 under Technical details. When it was
  partly deleted (its hosting account is gone), the page says so and
  links to the website's page to delete the rest; it reads the website
  once, only for a move a delete was asked for. While a copied move still
  runs its own last steps (its comparison, then removing its key or the
  uploaded backup file), the page says which step runs and that the
  actions come once every step has ended, and reads the move again by
  itself until then. A failed move's key removal reads in progress
  instead of "Stopped". In the list of several websites being moved, a
  failed move that the server is still undoing reads Failed, and the next
  website still waits for the server.

- When the moves cannot be read, both pages say why and what to do next:
  after a panel restart, a move that was running has stopped; when
  website creation is not set up, no move can start. The Move page keeps
  the last answer without spinners and marks each move it can no longer
  follow as "Not known now". Both pages read again by themselves, every
  5 seconds at first and then less often.

- A moved website keeps its mark on the Websites list however old its
  move is. Each website in the list's answer carries the move that made
  it, with where that move is (comparing, finishing, copied or ready for
  Cutover), read from the move's own record, so a website is still
  marked once its move is older than the server's 20 newest jobs. A
  website marked ready for Cutover gets no mark. While a row's move
  compares the copy or ends its last step, the page reads that move again
  every 5 seconds, and the list once the move has ended, instead of
  reading the whole list each time. Customers, and admins viewing as a
  customer, are not sent the move.

- A website's Settings tab has PHP settings. An admin sets
  `memory_limit` (up to the website's memory), `upload_max_filesize` and
  `post_max_size` (1 MB to 2 GB), `max_execution_time` and
  `max_input_time` (1 to 3600 seconds) and `max_input_vars` (100 to
  100000), each by name with its range, or clears one to fall back to
  the value the move brought or PHP's default. Settings a move brought
  are listed with where they came from, and a setting the old server
  locked stays locked. A wrong value is named by its field, and the
  section says that `php_value` lines in `.htaccess` and `.user.ini`
  files are ignored on this server. A customer reads the same list on
  its own website's Settings tab, with "Only your host can change
  these". Customer editing waits for its own review (decision D-0001).
  (Needs human review: the new `php_settings` account-service and
  broker operation in `internal/hostaccounts`, and the customer route
  table, `internal/api/customer_routes.go`.)

- "Check now" on a website's Main domain card, for an admin and the
  website's customer: the panel asks DNS, from this server, where the
  website's domain and its www point right now and says, under each
  record, Points here, Points here and somewhere else, Points somewhere
  else (with the addresses), No record yet, or Could not be checked
  (why under Technical details), with the time. Only the website's own
  names are looked up, never one from the request; a website may check
  once every 5 seconds and the server runs at most 8 at once (429 with
  Retry-After). `GET /api/v1/websites/sites/{account_id}/dns-check`.
  (Needs human review: the customer route table.)

- "Copy message" on the setup link step of New customer, New setup link
  and Reset sign-in: a message ready to send to the customer, with a
  greeting by name, the setup link on its own line, that it works once
  and for 24 hours, to have an authenticator app ready, the username,
  and where to sign in afterwards. The link's own Copy still copies the
  link alone.

- A name and a contact email on a customer login, for the admin's
  records. New customer asks for both, optional, beside the username (its
  first step is now "Customer"), and a customer's row in Customers offers
  "Edit name and email". The list shows the name beside the username and
  the email under it; the filter and the search (Ctrl+K) find a customer
  by either. The panel sends no email to the address, and the customer
  never sees either value. Once a login has one, a panel older than this
  one refuses its customer logins file at start; remove the `name` and
  `email` fields to go back. (Needs human review: customer login data and
  the admin-only route `POST /api/v1/session/customers/{username}/profile`.)

- Where you are signed in, on a customer's Account. A customer sees each
  browser its login is signed in on (this browser first, when each signed
  in, and which are kept signed in), signs one out, or signs out
  everywhere else, while this browser stays signed in. It was an admin's
  list only; a customer could end its other sessions only by changing its
  password. A customer sees and ends only its own sessions, and its login
  keeps at most 4 of them, as before. An admin's Account points to
  Security, where its own sessions are; an admin viewing as a customer
  reads that the sessions are the customer's own, and the panel does not
  ask for them. (Needs human review: the session routes are open to a
  customer's login, each scoped to the caller's own sessions.)

- A customer's website page has a Settings tab, with the website's PHP
  settings to read. Before, a customer could not reach them at all. The
  customer's search finds them by "php settings", "upload size",
  "memory_limit" or "php.ini".

- The admin's header search finds each website's tools: its tabs (File
  manager, Databases, Domains and SSL, Backups, Cron jobs, Logs) and the
  parts of its Settings tab (PHP version, PHP settings, Limits), by the
  tool's words and the website's domain in any order, as "bakery ssl".
  Before, "ssl", "dns" and "cron" found nothing or a server service.
  "plan" or "package" says that each website has its own limits, where
  they are and how to find them. Opening PHP settings or Limits keeps
  that section in view while the sections above it load.

- The admin's Backups page lists each website with its last backup:
  failed first, with when it failed, why, the next step and a link to
  that website's Backups tab; then websites never backed up; then those
  that succeeded. A website whose last backup succeeded more than 2 days
  ago is named as not backed up for over 2 days, not as fine. The list
  comes from the panel's own record, so the page reads nothing from the
  backup storage for it. When the list of websites does not come within
  5 seconds (a change to a website is still running), the page still
  shows the storage and its schedule, and says why the list is missing
  and to reload in a minute.

- A website whose certificate has not renewed (14 days or fewer left)
  says so at the top of its Domains and SSL tab: the day it ends, why,
  and the next step, with a button to it. When certificates are not set
  up on this server, an admin is told to run the installer again with
  `--acme-email` and a customer to contact the host. When the website's
  folder was changed, an admin is sent to the website's Settings tab and
  a customer is told to contact the host and say that `public_html` was
  changed, since Files cannot change that folder itself. Otherwise the
  most common cause is named as that (the domain does not point here),
  the step is Check now on the Main domain's card, which then starts
  open, and the panel tries again within 6 hours, or within a week if it
  could not install the last certificate; if the domain already
  points here, an admin gets the log command for that domain and a
  customer is told to contact the host now. A certificate copied from
  the old server gets its own words. The Overview's checklist, its
  header light and this tab now use one rule, so 13.5 and 14 days left
  warn in all three.

- A WordPress website's Overview says under Details that the panel sets
  up no way for the website to send email, so password resets may not
  arrive, with a link to the Email page; a customer is told to send it
  through their email provider's SMTP server. New website's WordPress
  admin email field says what the address is for and that the email may
  not arrive, in two sentences and without a link that would leave the
  form.

- Home names a website not backed up for over 2 days, with how old the
  last backup is and when it ran, and a website older than 2 days that
  the panel has no record of a backup of. An admin sees them while backup
  storage is set up: one website links to its Backups tab, several to the
  Backups page. A customer sees them for their own websites, with a link
  to the website's Backups tab and the words that only the host can back
  it up now; for one with no record, the customer is told to check that
  tab and to contact the host if no backup is listed there. A customer's
  Home no longer says "Nothing needs attention" while nothing is backed
  up. A website whose hosting account needs a check is left out, as the
  nightly backup skips it and it has its own item. The Backups page links
  each website it names as not backed up yet, or not for over 2 days, to
  its Backups tab, as it does the failed ones.

- The Backups page names only the websites the nightly backup takes. A
  website made less than 2 days ago and not backed up yet is counted as
  "new (first backup tonight)", the rule Home and the website's Overview
  use, instead of being named as not backed up. One made earlier and
  never backed up is named in warning tone, with "Back it up from its
  Backups tab". A website whose hosting account needs a check is left out
  of the failed, old and not-backed-up lines and named on its own line,
  "Waiting for a check", which links to its Settings tab: until it is
  checked the panel does not back it up and Back up now refuses it. A
  state the panel does not know is counted, not named. The Backup storage
  answer's websites carry each website's `state` and `created_at`, as the
  Websites list sends them; a partly deleted website stays off that list.
  An answer from an older server, without those fields, names the same
  websites as before.

- Whether a website with no backup waits for its first nightly backup is
  now the server's answer, so the Backups page, admin and customer Home,
  and the website's Overview name the same websites. A website the nightly
  backup takes waits until a backup of it ends, however it was made (a
  moved-in website too), unless the nightly backups have stopped: when
  neither of the last two nights finished, every website without a backup
  is named "No backup yet". On a server without backup storage no website
  waits. A website whose hosting account needs a check is no longer
  promised a first nightly backup; its Overview says the nightly backup
  skips it until it is checked. Until a night finishes after backup
  storage is set up, the Backups page says "No nightly backup has finished
  since backup storage was set up" and when the next one starts. The
  Websites list, the Backups list and a website's backups answer carry
  `waits_first_nightly`, and the Backups list `nightly`; the Backup storage
  answer's `last_nightly_started_at` is when the last finished night first
  listed the websites, recorded so it stays right on the nights the clocks
  change. A panel talking to an older server keeps the 48-hour rule.

- Home's "certificate not renewed" item and the HTTPS line on a
  website's Overview give the cause in the Domains and SSL notice's
  words. They no longer say the panel renews a month before the end or
  tries every few hours. The causes are, in order: certificates not set
  up on the server, which any website's alias shows (an admin is pointed
  to Domains and SSL, which shows the installer's command; a customer is
  told only the host can set them up); a suspended website, or one whose
  hosting account needs a check, which the panel does not renew until it
  runs again or is checked (shown on the Overview, with Settings for an
  admin and what only the host can do for a customer); the website's
  folder; and otherwise the most common cause, that the domain does not
  point here. A website whose own aliases cannot show that certificates
  are off gets the usual cause on its Overview. The Main domain's card on
  Domains and SSL starts closed when certificates are not set up, since
  pointing the domain does not renew it then.

### Fixed

- On Move a website here, Mark ready, Accept and Compare again no longer
  get lost when they are pressed while the move is still running its last
  steps (comparing the copy, or removing its key from the old server).
  The move saves "copied" before those steps end and used to write its
  older record over the action: the page said ready or accepted, and on
  the next read the cutover gate was back to open or closed and the DNS
  records were gone. A website deleted during those steps came back in
  Websites the same way. Now the panel refuses the three actions while
  the move's steps still run, says that nothing was changed and to wait
  until every step has ended, and keeps a delete's marks. Two actions
  pressed together no longer drop each other's change, and pressing
  Compare again twice starts one comparison. Mark ready waits for a
  running comparison, whose result decides whether the gate stays open.

- The SFTP guide on a website's Files tab no longer tells an admin to
  use "the port your host gave you". Its app steps now say, to every
  reader, to type another port only if this server's SSH uses one; the
  Port line above them still says who to ask.

- Moves from Apache: a website whose folder or names use a
  `${VARIABLE}` set by a `Define` in a file the move does not read now
  moves with the value Apache itself prints in `httpd -S`, where nothing
  Apache reads later can change it. Where that is not certain, the
  plan's note says what Apache printed and why the move did not take it.
  `Define NAME ""` now counts as no value, as it does in Apache.
- Moves: a `php_value` or `php_flag` line in a folder's `.htaccess` no
  longer keeps a website off OpenLiteSpeed. A move from
  another Linux server carries it into that folder's own PHP settings
  where the old server's PHP module applied it, merged with the virtual
  host's lines in Apache's order. Where it did nothing on the old server
  (PHP-FPM, another PHP version's `<IfModule>`), or gave Apache's
  "Invalid command" error, the plan says so and carries nothing. A move
  from cPanel names each such file in its plan, because the move does not
  read which PHP handler ran the website.
- Moves: a folder's `.htaccess` PHP lines carry only where the old
  server's Apache read them. A move from another Linux server reads
  Apache's `AllowOverride` and `AllowOverrideList` for each folder. Where
  `AllowOverride None` held, Apache never read the file, so nothing from
  it carries and the plan says why; if the file holds other rules, the
  plan warns that the copy would apply them. Where the file was read but
  `Options` was not allowed, Apache answered that folder with an error,
  and the plan warns. Where Sifruno cannot tell, the lines carry as
  before, with a note.

- Moves: the root `.htaccess`'s `php_value` and `php_flag` lines are
  judged as a folder's are. A move from another Linux server used to
  carry them always. Now they carry only where the old server's Apache
  read the file, let it hold them, and applied them through mod_php.
  Under PHP-FPM, inside an `<IfModule>` for another PHP version's
  module, or where `AllowOverride` kept Apache from reading them, they
  carry nothing and the plan says why. Where Apache answered the website
  with an error because of such a line, the plan warns. Where Sifruno
  cannot tell (an unknown PHP handler, a module list it could not
  read), they carry as before, with a note. A move from cPanel is
  unchanged.

- Moves from another Linux server: the plan now warns about a folder's
  or the website's `.htaccess` whose other rules the old server's
  Apache did not let it hold. Examples are a `RewriteRule` under
  `AllowOverride AuthConfig`, and an `ExpiresActive` line where
  mod_expires was not loaded. Apache answered that folder with 500,
  and the copy applies the rules. A line that `Nonfatal` made Apache
  skip did nothing there, and gets a warning too. Each warning names
  the line and the `AllowOverride` line that held, and asks for a
  check before cutover. What the move carries is unchanged.

- Certificate renewal no longer orders a certificate for a website the
  web server does not serve (its PHP is off or its folder was changed).
  Such an order ended in a refused install and held the website back a
  week; the panel now logs once why it waits, and renews at the first
  check after the website is served again.

- An alias the certificate authority refuses (a CAA record for another
  authority, a name it will not issue for) no longer lets the website's
  own certificate run out. When a renewal for the domain and its aliases
  fails for any reason other than a rate limit, a refused install or no
  answer from the authority, the panel asks for the main domain alone
  and logs which alias stopped it.

- Resuming a suspended website on its page asks for its certificate at
  once, instead of waiting up to 12 hours for the next renewal check.

- Resuming an account on the Hosting accounts screen now asks for its
  website's certificate at once, as resuming the website on its own page
  does. A suspend, an account that is already active and a change that
  failed ask for nothing.

- When a website's alias stops the certificate order for all of its
  domains (a CAA record for another authority, a name the authority
  refuses, a validation that fails), the panel leaves that alias out of
  the certificate for a day instead of failing an order at every check.
  After the day it asks for all of the domains again once, or at once if
  the website's aliases change. The main domain keeps renewing, and an
  alias the installed certificate still names keeps https until that
  certificate is due. The log says which alias is left out, why and until
  when. The list is kept in its own file, `certificates-left-out.json`,
  so older panels still read `certificates.json` after a downgrade.

- A list that was being read when a change answered no longer puts back
  what the change replaced: suspending or resuming a website on the
  Websites list, saving PHP settings, alerts or the host's contact
  details. The read starts again instead.

## [0.2.0] - 2026-12-12

### Changed

- A website's Domains and SSL tab shows how to point a domain at this
  server. It used to say "This server's public IP address" without the
  address. The Main domain's card now lists the records to set (the
  domain, and its www when the website has it), with the record type (A,
  or AAAA for an IPv6 address) and this server's address, each with a
  Copy button. It says where to set them, to remove or change an old
  record of the other type, that a change takes a few hours, and to check
  the domain's MX record first, with a link to the Email page. The card
  starts open while the website has no certificate yet. The end of New
  website shows the same card. The address comes from `--dns-ip`
  (`install.sh --public-ip`); when the panel was given none, or one that
  visitors cannot reach, the card says so and an admin is told to run
  `install.sh` again with `--public-ip`, while a customer is told to ask
  their host.

- The panel's sentences no longer use the words of how it is built.
  "Operator", "native ZIP", "inventory" and "broker" are gone from the
  text a person reads, "site" is "website" where it means one, and an
  internal service's name sits under Technical details. A test keeps
  these words out of the screens.

- When a customer's request is refused, the reason says what happened in
  plain words. It used to name "the account service", its command-line
  flags, `journalctl` and `install.sh`, and to tell a customer to take
  steps only an admin can take. Those now sit under Technical details,
  and a step only the admin can take is handed to "your host" (by name
  when the admin has set one) for a customer. Status codes and error
  codes are unchanged.

- Delete website says what it does before it does it. The dialog lists
  what is deleted for good (the files and hosting account, the database
  made with the website, its other domains and redirects, its
  certificate, cron jobs and SFTP keys) and what stays (its backups on
  the backup storage when it has some, the customer logins that opened
  it, its Activity entries and its DNS records), with the website's other
  domains, disk use and newest backup. "Back up first" makes a backup
  from the dialog; the delete waits while it runs and a failed backup
  says why. After the delete, the page says that any backups the website
  had are still on the backup storage and that the panel no longer lists
  them. On a phone the dialog opens at its top.

- A website's Files tab has an SFTP guide in place of "How SFTP works".
  Under SFTP access, "Connect with an SFTP app" has a tab for FileZilla,
  WinSCP, Cyberduck and Terminal. Each tab goes from finding or making an
  SSH key, to adding its public half to the website, to the app's own
  fields, with the website's server address and username in the steps
  and a Copy button on each. The steps look for a key you already have
  before making one, and say to answer "n" if `ssh-keygen` asks to
  overwrite it. The port is given as "usually 22", because the panel
  cannot see a moved SSH port, with who to ask. "If it does not connect"
  covers a refused key, a refused or timed-out connection, the host key
  question, a password prompt and where the files are. Each app's steps
  follow its own documentation; no SFTP connection was made to test
  them.

- At a move's Cutover step, the move page asks for a look at the
  domain's MX record before the domain's records change. It used to say
  "Leave the MX and other email records as they are". In a zone made the
  cPanel way the MX record names the domain itself, so pointing the
  domain here would send its email to this server, which receives none.
  The step now says to give the mail server a name of its own first, and
  the line a move writes in its history says the same.

- The full-disk alert no longer says "email cannot be received": this
  server receives no email.

- The admin's Home lists what the server's checks found. "Needs
  attention" now includes a website whose last backup failed, beside the
  disk and certificate problems Home already showed, each once and with a
  link to the screen that fixes it. When the checks cannot be read, one
  line says the list may be missing something, with Try again, and
  "Nothing needs attention" is not shown.

- Settings has a list of its sections: Your business, Alerts, AI
  spending, Other settings. Choosing one jumps to it and writes it in the
  address (`/settings#alerts`), so Back and a shared link work, and the
  search (Ctrl+K) finds a section by its name or by what is in it
  ("Webhook", "Support email").

- A phone shows a website's whole name on Home; a long domain used to
  break in the middle of a word.

- A customer's sentences name its host once the admin has entered a
  business name (Settings, Your business): "Only HostLelo (your host) can
  resume this website" where the panel said "Only your host can …", on
  Home, a website's Overview, Settings, Domains and SSL, Backups, Cron
  jobs, Files, the Websites list, the phpMyAdmin security note and each
  "If it keeps failing, contact …" step. Without a name, or when it
  cannot be read, the words are as before.

- Files offers only what the login may do. Upload, New folder, New file,
  Rename, Move, Permissions, Delete, Save and the SFTP keys' Add and
  Remove are shown only when the login may call them, and a login that
  lacks some of them is told so in one line, with who can change it. A
  file opened where it cannot be saved has no Save and says it is read
  only. "Find in this folder" is kept in the address (`?find=`), so a
  reload or a shared link shows the same list.

- **New customer** is one job. Customers' "New customer login" button is
  now "New customer", with its three steps named: Username, Websites,
  Setup link. The websites that have no customer come first, and each
  other one says who it already opens for. With none free, "Make a new
  website for this customer" opens New website for that username and
  brings the admin back with the website picked and the username kept; a
  new website's ready page also offers "Give a customer a login to it".
  The last step says what the setup link is for, that it works once for
  24 hours, and what to tell the customer. A username taken, a website
  given to someone else meanwhile, the 500-login limit, a website removed
  meanwhile and a login made whose link was lost each say what happened,
  why and the next step.

- An admin acts on a website from its row in Websites. The row's menu is
  grouped as Open, Customer and Change: "View as customer" (straight in
  with one login, Customers filtered on the website with several), "Give
  a customer a login" for a website with none, "Suspend…" with the
  Settings tab's own question, and "Resume". The outcome or the refusal
  shows above the list. A customer's menu is unchanged.

- Search (Ctrl+K) finds a customer login by its username and by the
  domains of the websites it opens, for an admin who may list customers.

- A move's page is shorter and says a failure once. The old server's
  name stays on one line in the route, with the whole name beside Steps.
  A stopped move's error card no longer repeats its heading in its first
  sentence, and "Start a new move" sits inside the card under "Next
  step". Steps shows the step that failed or is running, with "Show all
  10 steps", and says "stopped at step 1 of 10" where it said "9 of 10
  steps done". "Check before Cutover" and the wizards' "What will not
  move" lists group their notes as Databases, Domains, Web server rules,
  PHP, Cron jobs, Files and links and Other notes, with Databases open.

- The sidebar says who is signed in ("Server admin" or "Customer", with
  one line on what that login covers) and has a search field at its top.
  Typing filters the menu, and for a customer also lists its tools; `/`
  goes to the field, Enter opens the full search with the words typed.
  On a wide screen this is the one search box: the top bar's Search button
  shows only on a phone, where the sidebar is a drawer, and Ctrl+K still
  opens the full search.

- A customer's Home is laid out as a hosting control panel's home: its
  websites as cards (state, HTTPS, kind and PHP version, with Visit and
  WordPress admin or Files), its tools in groups with "Search your
  tools", and its account at a glance (login, each website's disk space
  against its limit and traffic this month, and "Your host"). With several
  websites, the card picked is the website the tools open, and this
  browser remembers the pick. A tool the login may not open is not shown.

- A customer's login opens on its own Home: its websites with their state,
  what needs its attention, and the jobs it can do, in words about "your
  host" (never the server's internals). An admin's Home is unchanged.

- The admin's Websites and Customers lists each have a search box, show
  whose website it is, and say before a click what Suspend and Turn off
  sign-in really do (a suspended website stops serving; its files,
  databases and mail stay).

- One website's page shows the admin whose website it is (each customer
  login, with View as customer), shows both roles "Usage and limits" with
  a warning from 80% full, and gives a customer a step it can take
  wherever only the host can act ("Only your host can …"), with no button
  to a screen it cannot open. "Open site" is now "Visit website".

- The menu names jobs, with the older screens folded under More and your
  Account at its foot. An admin's sit under three headings: "Websites and
  customers" (Websites, with New website and Move a website here under
  it, Files, Customers), "Server" (Backups, Server) and "This panel"
  (Security, Settings, Updates). A customer's are Home, Websites and
  Files. Home opens on "This server" (websites up,
  certificates, backups and disk, each with a status light), then what
  needs attention with one button each (a failed website job, a disk
  getting full, a certificate that ended), a one-line Get started and your
  websites. Ctrl+K finds websites by domain and actions such as New
  website. Server leads with its hosting services and folds the rest of the
  system's services away; Storage and Network say what each reading means.

### Added

- Suspend or resume all of one customer's websites. A customer's row in
  Customers offers "Suspend websites…" and "Resume websites…". The dialog
  lists the customer's websites with the live ones ticked, leaves a
  website another customer login also opens unticked and says who else
  opens it, and takes one reason for all of them. The panel changes them
  one after another and reports each: a website the server refused is
  named with the server's words and what to do next, Stop ends the run
  after the request in flight, and the rest are listed as not tried.
  When the panel cannot tell whether a change was made, the run stops
  there, reads the website again and reports what it found, or says the
  website could not be checked; it does not call that "refused". A run
  that stops says why it stopped.
  Turning a customer's sign-in off still leaves their websites as they
  are, and now says so. The search (Ctrl+K) finds the job.

- Close customer. A customer's row in Customers offers "Close
  customer…", for server admins. One dialog lists the customer's
  websites with Keep or Delete for each (Keep to start with; a website
  another login also opens says so), shows what a delete removes and
  what stays, offers a last backup of each website to delete, and asks
  for the sign-in name typed in full. The panel then makes the backups,
  deletes the chosen websites one after another and removes the login
  last. It stops at the first refusal or unclear answer and never
  removes the login after one; a website that was only partly deleted is
  reported as that. Before it deletes anything it reads the websites and
  logins again, and when a website to delete has changed since the
  dialog opened it sends nothing and asks again. Try again never sends a
  finished step twice.

- Email in a customer's menu. Sifruno hosts no mailboxes yet, and the
  page says so: where the customer's email lives, what this panel does
  and does not do for it, what to check in the domain's DNS before it
  points here so that email keeps arriving (the MX record, SPF, and mail
  or webmail names that are aliases of the domain), how a website sends
  email, and who to ask, with the host's contact when it is set. An
  admin reaches the page from Settings, Other settings, and from the
  search, and sees the server's side: no mail server is installed, what
  customers are told, and what each kind of move leaves out.

- Move several websites from one cPanel server as one list. After signing
  in to WHM, an admin filters the accounts, ticks up to 50 and reads one
  review for all: what will not be carried, which accounts cannot be
  moved and why, and which need a PHP choice. The list copies one account
  at a time and asks for the WHM login again before each next account,
  because the server makes one website at a time and each move ends its
  own connection. It ends with one report; a failed account is named and
  the list goes on. No website is switched over by the list: compare,
  mark ready and the DNS change stay on each move's own page. Stop
  finishes the running copy, and a reload brings the list back. The list
  waits for each move's last steps before it starts the next account;
  when the server is still busy it waits and asks again by itself. When
  the server no longer accepts a connection, the list says why and asks
  for the WHM login again. A read of the moves that fails is said and
  tried again less often, and an ended sign-in offers "Sign in again"
  with the list kept. With the list open in two tabs, one tab runs it
  and the other follows.

- A reason for a suspension. When an admin suspends a website, the
  dialog asks for a "Reason, shown to the customer" (up to 200 letters,
  optional). The customer reads it in the admin's own words on Home, on
  the website's Overview and in its list, with who can resume the
  website; the admin sees it with since when on the Websites list and the
  website's Settings, where "Change the reason" saves a new one or
  removes it. The reason goes when the website is resumed or deleted.

- Activity: who changed what on this panel, and when. The Activity page
  lists the changes made through the panel by an admin, a customer or an
  API token, newest first under "Today", "Yesterday" and a date, with
  what was done, the website or login it was about, who did it, and
  "Refused" or "Failed" when it did not work. A search, "Only what
  failed" and "Show older" narrow and extend the list. The panel keeps
  the newest 5,000 to 10,000 changes in its own state folder; the same
  change made again within an hour is one line with a count, and a
  customer's login that makes more than 300 changes in a short time has
  the rest counted, not listed. It keeps no passwords, file contents,
  file names or settings: only that a change was made and how it ended.
  Sign-ins and reads are not recorded. Only an admin's own session can
  read it (`GET /api/v1/activity`); a customer, an admin viewing as a
  customer and an API token are refused.

- Alerts, on Settings: the panel checks the server every 5 minutes and
  lists what needs attention, each with a link to the screen that fixes
  it: a disk volume 85% full or more, a website's certificate that ends
  within 14 days or has ended, and a website whose last backup failed. An
  admin can save one webhook address (a chat channel's incoming webhook,
  an automation or on-call tool) and turn "Send alerts" on: the panel
  then sends one message when something starts needing attention and one
  when it is resolved. "Send a test alert" says in words whether the
  message arrived. Once saved, the address is never shown again, only its
  host name, with Replace and Remove; a replaced address is told what
  needs attention now. Customers get neither the section nor its API.

  The settings, the findings and the last delivery are one private file
  in the panel's state folder (`alerts/alerts.json`). `GET /api/v1/alerts`,
  `POST /api/v1/alerts` and `POST /api/v1/alerts/test` take an admin's own
  session only; an API token is refused on all three. A message goes out
  as an HTTPS POST of JSON with a 10-second limit and no redirects, never
  through a proxy, and never to this server itself, a link-local
  address, a cloud metadata service or a multicast address; private
  network addresses are allowed, for a chat server the host runs itself.

- Ask your host to restore a backup. On a website's Backups tab a
  customer, who cannot restore a backup itself, gets "Ask … to restore
  this" on each backup. It writes the request (the website, the backup's
  time, the backup's id under Technical details and an optional note of
  what went wrong) and offers the ways to send it that the host entered
  under Your business: an email with the subject and text filled in, the
  support page, the phone number, and always "Copy the request". It says
  that it restores nothing by itself. Nothing is sent to the server, and
  who may restore does not change.

- Several files at once. On a website's Files page every entry has a tick
  box, and one box above the list ticks everything shown (only the
  matches while a search is typed). With a selection the page says how
  many are selected and offers Move, Delete and Clear. Move asks for the
  destination once and says, by name and before anything is sent, which
  entries cannot go there; Delete asks once, with how many files and
  folders and the first five names. The work is one request per entry,
  one after another, with its progress and a Stop. The report says how
  many were done and, for each one that was not, its name, why and what
  to do next, with a button that ticks just those again. Nothing is
  overwritten, and a lost connection or an ended sign-in stops the rest.

- Your business, on Settings: an admin enters the business name, a
  support email, a support phone and an https:// support page, and sees
  what customers will see while typing. Every customer then sees "Your
  host" with that name and working links (email, phone, support page) on
  Home and at the foot of the menu on every page. A field the server
  refuses is named under the field; a save over someone else's newer
  save changes nothing and offers "Load what is saved now". With nothing
  set, customers see what they saw before. The record is one private
  file in the panel's state folder (`host-contact/contact.json`), read
  with `GET /api/v1/host-contact` by any signed-in session and saved
  with `POST /api/v1/host-contact` by an admin's own session only; an
  API token is refused on both.

- Switch website, in a website's header: opens a list of the other
  websites with a filter (by name or by another domain of the website)
  and their state, and opens the chosen one on the same tab (Files,
  Databases, Backups and so on), or on its Overview when it has no such
  tab. It shows for anyone with two or more websites.

- Find and Move in the file manager. "Find in this folder" filters the
  open folder's list as you type, with `*` and `?` as wildcards, and
  says how many of the entries match; a folder too large to list in
  full says the search covers only the entries shown. "Move" sends a
  file or folder to another folder of the same website, chosen by
  browsing or by typing the path, never over an existing name, and
  links to the folder it went to.

- Limits on a website's Settings: an admin changes how many processes,
  how much memory (in GB) and how many CPUs a website may use at one
  time. The form shows the result in words as it is typed, puts the
  defaults one click away, gives a field's range when its value is
  outside it, takes an optional note for the server's history, and says
  what saving does to the running website. The Overview's Limits line
  links to it. A customer sees the limits and cannot change them.

- Releases are built and published by a workflow. When the maintainer
  pushes a version tag such as `v0.2.0`, GitHub runs every source check on
  that commit, builds the release with the pinned Go and Node versions,
  checks that its programs say they are that version, and publishes the
  tarball with its SHA-256 and this changelog's section as notes. A tag
  that is not a commit of `main`, is not newer than the last release, or
  has no changelog section, or a commit with entries still under
  "Unreleased", is refused before anything is built. The publish step
  waits for the maintainer's approval in the `release` environment, and
  checks that the tag still names the commit that was built.
  CONTRIBUTING.md ("Releases") has the steps and the repository settings
  to turn on first. Until now a release was built and uploaded by hand.

- Updates: an admin opens **Updates** and sees which Sifruno the server
  runs and the latest release on GitHub, with a link to what's new.
  **Update now** asks first (the panel restarts and may not answer for a
  minute or two; websites keep running), then follows the update and says
  how it went: "Sifruno v1.3.0 is installed", or what failed, why and
  what to do, with the log's last lines under Technical details. With no
  release published, or one that is not newer, it says so and offers
  Check again. Customers get neither the page nor its API.

  The panel asks GitHub's latest release with a 10-second timeout, a
  1 MiB limit and a 5-minute cache (`GET /api/v1/updates`, admins only).
  The broker's one update operation takes a validated release tag and
  starts `/usr/local/lib/sifruno/bin/sifruno-update` in the transient
  unit `sifruno-update.service`, one at a time. The updater runs that
  release's get.sh with the options `install.sh` recorded in
  `/etc/sifruno/install-options` and keeps its state and log in
  `/var/lib/sifruno-update`. `sifruno --version` prints the release, which
  `build-release.sh` stamps from the tag. docs/installation.md (Update
  Sifruno) covers updating from the panel and from the command line.

- A website moved from another Linux server keeps the PHP settings the old
  server gave single folders below its document root:
  - an Apache `<Directory>` section for a folder, when the site's PHP ran in
    mod_php;
  - a `.user.ini` in a folder, when the site's PHP read `.user.ini` files
    (PHP-FPM, or LSPHP with `LSPHP_ENABLE_USER_INI=on`);
  - an OpenLiteSpeed context that only sets PHP.

  They are laid together as the old server applied them. A deeper folder
  wins, and a `php_admin` line or nginx's `PHP_ADMIN_VALUE` keeps its lock;
  each line that did nothing or does not carry is named in the plan. The
  plan lists each folder's settings ("PHP setting 512M for the folder /sub/
  and the folders below it"). The copy writes them as one OpenLiteSpeed
  context per folder, at most 16 folders and 128 settings, and only while
  the folder exists. Live runs on Apache with mod_php, on nginx with
  PHP-FPM and on OpenLiteSpeed are in `docs/proofs/folder-php`. A folder's
  `.htaccess` PHP lines are still not converted, as before.

### Fixed

- On a phone, an error with a long line under Technical details no
  longer pushes the page sideways.

- A development build is no longer told that a release is an update.
  The Updates page offered "Update available: v0.1.0" to any server that
  runs a build made from source, even one far ahead of that release, and
  Update now would have installed the older release over it. A build's
  commit cannot be ordered against a release offline, so the page now
  says that, keeps the build and commit under Technical details, and
  offers the latest release as its own choice, "Install vX instead",
  whose question says the release may be older than this build. The API
  refuses that install unless the request says
  `replace_development_build: true`.

- In Files, the Move form keeps the keyboard where it belongs when a
  folder is opened by keyboard. Some of the time focus used to jump back
  to the dialog itself, or away from a control the person had already
  tabbed to (such as "Move here"). It now waits on "Destination" while
  the folder is read, then goes to the first folder inside, and focus
  the person has moved meanwhile stays where they put it.

- Restoring a backup, or moving a website here, no longer fails on a
  database dump that has no `SET NAMES` line and holds a 4-byte character
  such as an emoji (`ERROR 1366 Incorrect string value`). The dump is now
  read as utf8mb4, the character set Sifruno writes its own dumps in. A
  dump that names its own character set is read as before.

- A panel restart while a website move was in its last steps (comparing
  the copy with the old site, or removing the migration key) no longer
  leaves that step shown as running for ever, with "Compare again" greyed
  out for good. When the panel starts, such a step is recorded as not
  done, with what to do next: press Compare again, or remove the key line
  the message names (the account service also ends the migration 24 hours
  after you connected). The copy and the move's own result stay as they
  were.

- On a phone, an error's Technical details no longer run past the error
  box and widen the page when they hold a long URL or path: the text now
  wraps inside the box, on every page.

- Moving a website from a cPanel server no longer stops when one of the
  account's databases has a name Sifruno cannot hold, such as
  `user_backup-5.26.2024_17-48-04_x.tar`, which cPanel's "Restore a MySQL
  Database" makes when it is given a whole backup file. That database (or
  database user) stays on the old server, the plan says so with what to do,
  and the rest of the website moves. Before, the whole move failed with "a
  database name lacks the account's prefix", although the name had the
  prefix.

## [0.1.0] - 2026-12-08

### Changed

- A move's plan now says what a PHP setting it does not carry did and
  what to do: an extension or Zend extension (such as ionCube Loader)
  the site names, `allow_url_fopen`, uploads, the character set, OPcache
  and settings PHP removed. For `short_open_tag` it warns that this
  server's PHP has it off, so a file that opens with `<?` may show its
  code. An Off line for `asp_tags`, which PHP 7.0 removed, is no longer
  refused: it does nothing on either server.
- Every website now refuses every hidden file and folder (a name that
  starts with a dot, such as `.npmrc` or `.DS_Store`), as HestiaCP does
  for its sites; `/.well-known/` stays open for certificates and
  `security.txt`. Before, only `.ht*`, `.git*`, `.svn*`, `.hg*`, `.env*` and
  `.user.ini` were refused.
- Every website now refuses `.inc` files with 403, as it does `.phtml`,
  `.phar` and PHP's other suffixes: DirectAdmin's servers run `.inc` files
  as PHP, so a moved site's would otherwise be sent with their source
  code. A folder or a name such as `/inc/` or `a.inc.txt` is still served.
- The menu names eight jobs (Home, Websites, Files, Customers, Backups,
  Server, Security, Settings), with the older screens folded under More
  and your Account at its foot. Home opens on "This server" (websites up,
  certificates, backups and disk, each with a status light), then what
  needs attention with one button each (a failed website job, a disk
  getting full, a certificate that ended), a one-line Get started and your
  websites. Ctrl+K finds websites by domain and actions such as New
  website. Server leads with its hosting services and folds the rest of the
  system's services away; Storage and Network say what each reading means.
- First-run setup opened over HTTPS shows the SSH tunnel command that
  reaches the server, instead of only saying it must be done there. The
  sign-in and setup forms keep their button enabled, say what is missing
  at the field and move focus to it, and offer to copy the access key
  command and the authenticator key.
- The panel loads faster on a slow line: its scripts, styles and icons go
  out gzip-compressed and the browser keeps the hashed ones for a year, so
  on Slow 3G the Websites list's first paint fell from 16.7 s to 5.8 s, and
  to 0.7 s on the next visit. An unknown or off status light is now a ring,
  told apart from Live in the dark theme; reduced motion no longer starts a
  transition on every change, and a focus ring no longer fades in; outline
  links show their border.
- Websites act first: a website's page opens on a header with its state,
  certificate, last backup, PHP version and disk, and every section
  (Cron jobs and Logs included) is a tab, with one Section button on a
  phone. Adding a domain, redirect, database, user or cron job opens a
  dialog instead of a form under the list, rows keep one action menu,
  Create website stays in view, and suspending asks first.
- Move a website here acts first: one press says where the website is
  now; each step is one card with a step bar, at most one short line and
  How this works folded, so its main action is in view on a phone and a
  desktop. A move's page draws the Move's route (old server, copy,
  compare with its numbers, Cutover) with a status light, says the
  comparison in a sentence instead of the tool's capitals, and once ready
  lists the DNS records to change first, numbered, with a Copy button. A
  stopped move puts Start a new move under its status line. Errors stay at
  the field and take focus, the status line announces the step that runs,
  a reload comes back to the open move, a comparison started with Compare
  again is followed to its result, and leaving asks first while a backup
  file uploads.
- The panel uses one design system: 8px corners on every control and card,
  three elevations, one type scale on Inter, a visible focus outline on
  every control, tinted surfaces for success, warning and danger, larger
  touch targets on phones, and dark-theme values that pass WCAG AA
  (`docs/design-system.md`).
- Move a website here, Customers, Backup storage, Hosting accounts and the
  old static-site screens use that design system. Stopping a move asks
  first and names what goes; after a failed connect the one button reads
  Try again; a failed move shows what happened, why and the next step; on
  a phone the old server's accounts are rows with their own Move button;
  removing a customer login focuses "Keep the login"; suspending is a
  danger action; and keyboard focus moves to the WHM certificate check
  when it appears.
- The website screens (the list, New website and its result, and a
  website's Overview, Domains and SSL, Files, Databases, Backups and
  Settings) use the design system: status badges in their tones, one
  primary action per view, and controls that size themselves on phones.
  Removing a redirect or a scheduled job now asks first and names what
  goes; after a remove, and when Files opens from the tab bar, focus goes
  to the right heading. A finished PHP site points to Upload files instead
  of asking for an SFTP key the panel cannot add yet.
- The panel shell, sign-in and first-run setup, Home with Get started,
  the Server pages, Security, API tokens, Account, Activity, Settings,
  the customer's view and the public tour use that design system. Errors
  there say what happened, why and what to do next, with technical
  details folded away; destructive buttons and their confirmations name
  what goes and focus the safe choice; and when a link inside a page
  opens another page, keyboard focus moves to the new page instead of
  being lost.
- Tick boxes look the same in every browser and theme: a square box with
  the panel's teal fill and a tick (a dash when only some are ticked),
  instead of the browser's own checkbox. File pickers show their "Choose
  file" button as a panel button with the file's name beside it. On a
  phone, a confirmation's safe button ("Keep the website") sits above the
  danger button, and the menu has a visible close button. Sizes read in
  binary units (KiB, MiB, GiB) and backup times in your browser's own
  date format.
- Customers, customer setup, Account, Security, API tokens, Backup storage
  and the old Hosting accounts and static-site screens lead with their
  state and one main action, with forms in dialogs: a new customer login
  shows its setup link with Copy link, setup takes two steps, sessions
  are named by when they signed in, a WHMCS token is one dialog, and
  Backup storage shows the last restore test with "Test a restore now".
- When firewalld runs, the installer opens `http` and `https` (TCP 80 and
  443) in its default zone, and with `--panel-host` the panel's port 8443,
  so websites, the panel and its Let's Encrypt certificate work from
  outside on a fresh AlmaLinux 9 server. A second run changes nothing
  there; `--no-firewall` leaves firewalld alone, and the rollback steps
  close the ports again. A server without firewalld is left as it is.
- Finishing a move proves the migration key gone from the old server in
  the same SSH sign-in that removed it, by counting the lines of root's
  `authorized_keys` that still hold the key, instead of signing in again
  and expecting a refusal. OpenSSH 9.8 and later hold each refused sign-in
  against the address it came from, so after a few moves an old server
  could refuse this panel for a while (needs human review).
- A move that runs the nearest installed PHP version says in its first
  step which version the old site runs and which the copy runs ("PHP 8.0
  (ea-php80) on the old site and PHP 8.1 on the copy"), instead of "PHP
  8.1 (ea-php80)", which read as if the old site ran 8.1.
- A certificate that Let's Encrypt did not issue is explained by its real
  cause: a refused contact address, a rate limit, a name it does not issue
  for, a CAA record, no DNS record, port 80 closed, another server
  answering, or Let's Encrypt not answering, each with what to do. The
  new website's last screen and its "Turn on https" step show it, with
  Let's Encrypt's own words under Technical details, and so does the
  panel's "Panel certificate:" log line. A refused contact address used to
  read as "could not be reached".
- The installer stops, before it changes anything, when `--acme-email` is
  at a domain Let's Encrypt refuses (example.com, .net and .org, .test,
  .invalid, .localhost and other names kept for examples and tests, or an
  IP address), and says to type an address at a domain you own.
- While browsers do not trust the panel's own certificate, a customer's
  setup link and "Open phpMyAdmin" carry a short warning: that the browser
  will show "Your connection is not private" first, why, and that Get
  started's step for the panel's address shows what to check.
- A website's Files show OpenLiteSpeed's `.lsns` folder as locked, with
  why, and the server refuses to rename, move, delete or change it or
  anything in it, or to move anything into it. Permissions read in words
  beside the mode, such as "Owner can read and write; others can read".
- Home opened on the server itself without a sign-in says "Sign in to see
  what is next", with a Sign in button, instead of showing the readings
  with no next step.
- Moving a website from cPanel no longer refuses `.htaccess` lines
  OpenLiteSpeed can safely ignore or that Sifruno handles: cPanel's PHP
  handler block, Expires, compression, caching and security headers,
  `FileETag`, `Options -Indexes`, `AddType` and `AddDefaultCharset`. A
  refusal names the file, line and directive, says a folder would open only
  when an access rule is the reason, and names the lines to change on the
  old server; `panelctl htaccess scan --details` shows the same.
- Moving a website from cPanel carries the root `.htaccess`'s `php_value`
  and `php_flag` lines for memory and upload sizes, time and input limits,
  error display and reporting, output buffering, session cookies and the
  time zone into the site's web server config, so the copy's PHP runs with
  the old site's settings; `memory_limit` stays within the account's
  memory. Settings that name a file (such as `auto_prepend_file`),
  `open_basedir`, `disable_functions`, `php_admin_*` lines and settings in
  a folder's `.htaccess` refuse the move, naming the line. A `.user.ini`
  that loads a file before every script, such as Wordfence's firewall, is
  a note to accept before cutover: this server's PHP does not read
  `.user.ini` files. `proof.sh migrate-cpanel` shows it on a real server
  (`docs/proofs/real-server-2026-11-25/migrate-php-settings.txt`).
- Moving a website from cPanel carries the `.htaccess` lines WordPress
  plugins write: `<Files>` and `<FilesMatch>` rules that close
  `wp-config.php`, `xmlrpc.php`, Wordfence's `.user.ini` and other names
  answer 403 on the new server, at the root or in a folder, and the root
  `.htaccess`'s `Redirect` and `RedirectMatch` (301 and 302) and
  `ErrorDocument` pages move into the site's web server config. CORS and
  `X-Robots-Tag` headers, which this server cannot send yet, are notes to
  accept before cutover. What still cannot move is refused, naming the
  line. `proof.sh migrate-cpanel` shows it on a real server
  (`docs/proofs/real-server-2026-11-25/migrate-htaccess-wp.txt`).
- Every website answers 403 for PHP files under `.phtml`, `.php3` to `.php8`,
  `.phar`, `.pht` and `.phps` instead of sending their source: only `.php`
  runs as PHP here.
- Every website answers 403 for backup copies and database dumps (names
  ending in `.bak`, `.orig`, `.save`, `~` or `.sql`, such as
  `index.php.bak`) instead of sending them: they can hold source code and
  passwords.
- A session ends after 30 minutes without use and at 12 hours, instead of
  15 minutes after sign-in. Before sign-in the panel shows only the sign-in
  form.
- Each way a website move can fail says what happened and what to do next;
  the old server's own output is only under Technical details.
- MariaDB listens on 127.0.0.1 only, OpenLiteSpeed's WebAdmin console on
  127.0.0.1:7080, and the stock Example listener on port 8088 is removed.
- The installed programs get the SELinux type `bin_t`, so the broker can
  create accounts on an enforcing system.
- The repository is public. CI runs only on GitHub-hosted `ubuntu-24.04`
  runners: `source-checks.yml` runs Go vet and tests, the UI build, every
  Node test file, the Python fixture tests and `reuse lint` on pull requests
  and pushes to `main`. `scripts/ci/public-repo-guard.sh` replaces
  `no-github-billing.sh` and fails on self-hosted or larger runners, unpinned
  actions, missing permissions, checkouts that keep credentials, and
  `pull_request_target` workflows that check out pull request code. The
  nightly fresh-install test needs approval in the `nightly` environment and
  keeps its transcripts as a run artifact.
- The product plan replaces the zero-edit cPanel compatibility target.
  Earlier delivery notes were archived, the README is one page, and
  `internal/whmapi` is frozen.
- The account broker creates regular Linux users with subordinate ID ranges
  instead of system users, and the 100-account bound is now 2000.
- `--dns-reload-cmd` runs without a shell: give an absolute program and plain
  arguments, for example `/usr/sbin/rndc reload`. Shell syntax is refused at
  startup.

### Removed

- Material that is not for a public repository: the internal product plan,
  the archived delivery notes, the cPanel reference captures and API
  inventories (`docs/reference/`, `lab/reference/`), stale binaries in
  `dist/`, the operator's mobile preview scripts and an internal strategy
  review config. Test hosts and server addresses that remain use
  `example.com` and documentation addresses.
- The verbatim captures in `internal/whmapi`'s tests; `contract_test.go`
  uses synthetic fixtures with the same fields.
- The Compatibility and Platforms screens and the "hosting engine in
  development" notice. Their API routes remain.
- The Ghidra and REA analysis tooling and the `rea-agents` dev dependency.

### Added

- Install with one command: `curl -fsSL https://get.hostlelo.com | sudo bash`
  runs `scripts/install/get.sh` on a fresh AlmaLinux 9 server. It checks
  the server, then downloads the latest release (or the tag `--version`
  names) from GitHub Releases over HTTPS only. It checks the tarball's
  SHA-256 before unpacking it and every file against the release's
  `SHA256SUMS`, then runs the release's `install.sh` with the options
  given and removes what it downloaded. A download cut off part-way runs
  nothing.

  `deploy/cloudflare/get-hostlelo` is the Cloudflare Worker that serves
  get.sh at `get.hostlelo.com`, from a pinned release tag or commit, with
  an optional SHA-256 pin. When it cannot serve the script, it answers
  with one that says why and exits 1. It has no dependencies and holds no
  secret; its README says how to deploy it.

  The one-liner works once the first release is published and the Worker
  is deployed. The README is rewritten around it.
- Move a website here, from another Linux server: a website that is not
  WordPress can move with its database. The Move page asks for the
  database's name, user and password; Sifruno signs in to the old
  server's database with them to check that the database is the
  website's, copies it under the account's name, and names the new
  database and user to put in the website's configuration before
  cutover. The password is sent once and kept nowhere.
- Move a website here, from another Linux server: an Apache website whose
  certificate chain is set once for the whole server, outside its virtual
  host, now moves with that chain, as Apache sends it. Before, its
  certificate was refused as untrusted. If that chain file cannot be
  read, the move says which line of Apache's configuration names it.
- Move a website here, from another Linux server: an Apache website whose
  PHP ran in mod_php now keeps the PHP settings in its virtual host's
  section for its folder and in a section for the PHP module Apache
  loads. Sifruno asks Apache which PHP module it loads, so lines written
  for an older PHP that the server no longer runs are not carried, and
  the plan says they did nothing there.
- Move a website here, from another Linux server: an Apache website that
  uses the certificate set once for the whole server now moves with it,
  and a certificate named by a path relative to Apache's folder is found
  there. If Apache's folder is not known, the plan names the line to
  change.
- Move a website here, from another Linux server: an Apache website now
  keeps the PHP settings of the PHP that really ran it. Sifruno reads which
  PHP the server's own Apache configuration hands PHP files to, such as
  Debian's PHP-FPM configuration enabled beside mod_php, RHEL's
  `php.conf` or DirectAdmin's. Where that was PHP-FPM, the website keeps
  that PHP-FPM's settings, and the plan says the virtual host's mod_php
  lines did nothing there. Before, those lines were carried. Where that
  was mod_php, the website keeps mod_php's PHP version, from the module
  file Apache loads, and the plan asks you to check it where that file
  does not name it.
- Move a website here, from another Linux server: a Plesk website with a
  PHP-FPM of its own keeps that PHP-FPM's PHP settings. Plesk's files do
  not say which PHP version runs it, so on a server with several the plan
  asks you to check it in Plesk.
- Move a website here, from another Linux server: a Plesk website with a
  PHP-FPM of its own now keeps its PHP version on a server with several.
  Sifruno reads it from the service Plesk starts that PHP-FPM with, which
  runs `/opt/plesk/php/X.Y`. The domain's own `php.ini` is not carried:
  Plesk writes it as a whole `php.ini` with the server's settings merged
  in, and the domain's settings are in the PHP-FPM settings the move
  carries. The plan names that file.
- Move a website here, from another Linux server: an Apache website whose
  PHP ran in mod_php now keeps the PHP settings Apache's own configuration
  gave every website, such as a `php_admin_value memory_limit` in
  `apache2.conf`, under the website's own as mod_php applied them. A
  setting the server locked stays locked. Lines that point PHP at the old
  server's own session or cache folders, as RHEL's `php.conf` does, are
  named and not carried. `AddType application/x-httpd-php .php` is now
  read as mod_php, in the server's configuration or the website's, and a
  website's such line is no longer refused.
- Move a website here, from another Linux server: an Apache website whose
  PHP ran in mod_php on RHEL, AlmaLinux, Rocky or CentOS now keeps its PHP
  version. RHEL's `modules/libphp.so` does not name it, so the move asks
  the old server's rpm which PHP package installed that file, Remi's
  `phpXY-php` collections included, instead of guessing from PHP-FPM. When
  rpm names none, the plan's note says why and asks to check the version.
- Move a website here, from another Linux server: an Apache website whose
  PHP ran in mod_php now keeps the PHP settings of its virtual host's
  `<Directory>` sections for a folder above its document root, such as
  `<Directory /var/www/blog>` for `/var/www/blog/public`, merged with the
  main server's sections as Apache merges them.
- Move a website here, from another Linux server: an Apache website whose
  PHP ran in mod_php only because its virtual host sets PHP settings now
  keeps the PHP version Debian or Ubuntu names in the module's file
  (`libphp8.3.so`). Before, it took the server's only PHP-FPM, which may
  be another version.
- Move a website here, from another Linux server: a virtual host's
  `<Directory>` section whose path is written with `//`, `/./` or `..`
  now counts as the folder Apache reads it as, so its PHP settings for
  the website's folder or a folder above it are carried. A section that
  names folders with a wildcard or a regular expression is no longer
  said to apply "there only": the plan says whether it applied to the
  website is not known and asks you to set the setting again if needed.
- Move a website here, from another Linux server: an Apache website whose
  PHP ran in mod_php from a library no package installed, such as a PHP
  built from source or a copied `libphp.so`, now keeps its PHP version:
  the move reads the version PHP built into that file. Before, with no
  package to ask, it took the old server's PHP-FPM of that major version,
  which may be another one.
- Move a website here, from another Linux server: an Apache website
  whose configuration uses variables, such as `Define SITE /var/www/blog`
  with `DocumentRoot ${SITE}/public` and `<Directory ${SITE}>`, now moves
  with its folder, its names and its PHP settings. The move puts in each
  variable's value as Apache does, from the `Define` lines Apache read
  before the line. Before, such a website was listed as `${blogname}`,
  its folder was refused, and the PHP lines under `<Directory ${SITE}>`
  were left behind. Where the move cannot know a value (the variable is
  set after the line, taken away by `UnDefine`, or set only in Apache's
  environment), it guesses nothing: the plan names the line and the
  variable, and a website whose folder depends on one does not move
  until the old server's line is changed.
- SFTP keys: a website's Files tab has an SFTP access section with the
  server, username and website folder to copy, and its SSH keys (type,
  comment, fingerprint). Add SSH key takes a pasted public key and says
  what is wrong with it at the field; a private key pasted by mistake is
  cleared and never sent or shown. Remove takes effect at once, with
  Undo. The website's own customer manages its keys too; an API token
  cannot.
- Download as a cPanel backup: a website's Backups tab makes the whole
  website into one `cpmove-USER.tar.gz` (its files, databases with their
  users and rights, cron jobs, domain and other domains, PHP version, and
  the certificate with its key only when ticked), shows how far it got,
  and offers it once over the panel's HTTPS; the server removes it after
  that download or after 24 hours. The page says what the file does not
  hold: mail, the DNS zone, and this server's keys, backups and logs. The
  website's own customer can make and download it too; an API token
  cannot. Sifruno's own "Move a website here" takes the file back.
- PHP 7.4, 8.0, 8.1, 8.2 and 8.4 besides the installer's 8.3. A moved
  website keeps its own version: before anything is made, the move's
  summary says which version the old site runs and whether this server
  has it, and when it does not, asks whether to install it first (the
  default) or run the nearest installed version, with a warning that the
  site may break and cutover locked until someone accepts it. The account
  service installs one version at a time from that fixed list, with
  LiteSpeed's packages, and journals each install; the move checks the
  version again before the site goes live, so a missing version no
  longer stops a move for recovery. A website's Settings page lists the
  installed versions, and an admin can install another there. A site can
  change to 7.4 or 8.0 once installed. cPanel's `ea-php74` and `ea-php80`
  now move as 7.4 and 8.0, not 8.1. `proof.sh migrate-cpanel php` shows
  it on a real server
  (`docs/proofs/real-server-2026-11-25/migrate-php-versions.txt`).
- Move a website here from another Linux server whose websites Apache or
  nginx serves with PHP-FPM (a plain server, DirectAdmin, or Plesk or
  HestiaCP running one web server): connect over SSH, confirm the
  fingerprint, let Sifruno's move key in by a command run as root there or
  with root's password or a private key (used once, never kept), pick a
  website the web server names, and see what moves and what will not
  before anything is made. Its files come as their owner, nginx's rules
  (redirects, closed folders, rewrites, try_files) become rules
  OpenLiteSpeed acts on, a WordPress database moves under the account's
  name with the same password and wp-config.php pointed at it, and the
  PHP version, the owner's cron jobs and the certificate come too. A site
  with a line Sifruno does not convert, such as `proxy_pass`, is refused
  with the file and line, and nothing is made. A database moves only when
  the user and password in wp-config.php are that database's own on the
  old server (they sign in to it there, so a MySQL 8 user with
  `caching_sha2_password` moves too; the database's root user never
  counts), and a website folder another user could point elsewhere with
  a link is refused.
- A website moved from another Linux server keeps the PHP settings
  PHP-FPM applied there: nginx's `fastcgi_param PHP_VALUE` and the
  website folder's `.user.ini` (`memory_limit`, upload sizes,
  `error_reporting` and the rest of the list a `.htaccess` carries), in
  the order PHP applied them, so a value both set comes from the
  `.user.ini`. A setting this server does not carry is named with its file
  and line, a `.user.ini` the old server's PHP never read is not carried,
  and a `PHP_VALUE` that ran a firewall before every script is a warning
  to check before cutover. `docs/proofs/server-php-settings/transcript.txt`
  compares every carried value with what nginx and PHP-FPM 8.3 applied.
- A website moved from another Linux server also keeps what its PHP-FPM
  pool set: the pool's `php_value`, `php_flag`, `php_admin_value` and
  `php_admin_flag` lines, read as PHP-FPM applies them. The first line of
  a kind wins, and a `php_admin` line wins over a `php_value` one.
  nginx's `PHP_VALUE` goes over the pool. The `.user.ini` goes over both,
  but not over a setting the pool set with `php_admin`, which it could
  not change there. The plan names the pool file and line of each
  setting. A line that does not carry is named, with the reason. Where the
  old server kept its logs and sessions gets one note.
  `docs/proofs/server-fpm-pool-settings/transcript.txt` runs a pool
  through nginx and PHP-FPM 8.3 with all four layers, and checks the
  reader line by line against PHP-FPM.
- Move a website here from a Plesk, HestiaCP or DirectAdmin server that
  runs nginx in front of Apache, and from a CyberPanel server's
  OpenLiteSpeed. A domain nginx passes on to Apache moves as Apache's
  site, with its folder, PHP, `.htaccess` files and certificate. A line in
  nginx's block that answered visitors before Apache saw them (a redirect,
  a closed folder, PHP run by nginx) stops the move and is named with its
  file and line; the rest are notes. The PHP-FPM pool settings now come
  from Plesk's and DirectAdmin's pool folders too. A CyberPanel website
  brings its PHP version, folder, names, certificate and the PHP settings
  of its virtual host, read as OpenLiteSpeed applied them; the
  `.htaccess` PHP lines OpenLiteSpeed never read are named, not carried.
  `docs/proofs/server-panel-servers/transcript.txt` runs a Plesk-shaped
  nginx, Apache and PHP-FPM 8.3: the site is listed as Apache's, and every
  PHP setting the plan carries is the one PHP-FPM applied.
  `docs/proofs/server-openlitespeed/transcript.txt` runs CyberPanel-shaped
  sites on a real OpenLiteSpeed 1.9.5 and LSPHP 8.3.37: every PHP setting
  the plan carries is the one LSPHP applied. An `error_reporting` line
  such as `E_ALL & ~E_NOTICE`, which LSPHP passes to PHP unread, is named
  as not carried with what it did there: PHP read it as 0, so the website
  reported no errors.
- A website moved from another Linux server keeps a PHP setting locked
  where the old server locked it: a `php_admin_value` or `php_admin_flag`
  line in its PHP-FPM pool or OpenLiteSpeed virtual host is written as one
  here too, so the website's own code cannot change the setting, and the
  plan says so. Before, the copy wrote it as `php_value`, which the site's
  `ini_set` could change. A `PHP_VALUE` from nginx over such a setting
  changes its value and keeps the lock, as PHP-FPM does.
- A `fastcgi_param PHP_VALUE` in nginx's `http` block now moves with the
  websites it reached: those whose PHP location and server block set no
  `fastcgi_param` of their own. One replaced by a later line there, or
  that a website's own `fastcgi_param` lines kept out, is named as not
  carried. `docs/proofs/server-move-leftovers/transcript.txt` runs both on
  real servers: six websites on nginx 1.24 and PHP-FPM 8.3 each carry the
  `memory_limit` PHP-FPM applied, and on OpenLiteSpeed 1.9.5 with LSPHP
  8.3.37 the locked settings refused the website's `ini_set`.
- Move a website whose certificate is in Plesk's, DirectAdmin's or
  HestiaCP's own folder. Plesk's one file holding the key, the
  certificate and its CA's is parted as the web server read it, a
  DirectAdmin certificate takes the chain its Apache names (the
  `.cacert`) or its nginx's `.cert.combined` holds, and HestiaCP's
  is read from HestiaCP's own copy outside the user's home, after a check
  that only root could have changed the way to it. A Plesk nginx site
  whose certificate has a CA file no longer stops at its
  `ssl_client_certificate` line. No real panel server was run for this;
  unit tests cover it.
- A website moved from another Linux server keeps a PHP setting its nginx
  locked: a `fastcgi_param PHP_ADMIN_VALUE` that reached the website's PHP
  is carried as a locked setting, over its `PHP_VALUE` and pool, as
  PHP-FPM applied it, and a `.user.ini` line for that setting, which did
  nothing there, is named as not carried. Before, the plan named
  `PHP_ADMIN_VALUE` and left it behind. The lines after a `[PATH=...]` or
  `[HOST=...]` line in nginx's `PHP_VALUE` now move too: PHP-FPM applied
  them to every request. `docs/proofs/server-move-certs-admin/transcript.txt`
  runs five websites on nginx 1.24 and PHP-FPM 8.3: each carries the
  value PHP-FPM applied, locked where PHP-FPM refused the website's
  `ini_set`.
- Move a website whose Apache names its certificate's chain in
  `SSLCertificateChainFile` or `SSLCACertificateFile`: the step reads the
  file mod_ssl sent the chain from and installs the shortest chain that
  verifies. A chain file it needs but cannot use, such as a system CA
  bundle or a file outside the certificate folders, stops the step and
  names the file. Before, a certificate file with the leaf alone was
  refused as untrusted. The same
  proof runs seven such sites on Apache 2.4.58: where Apache's chain was
  whole, the copy installs it without the root.
- Move a website whose certificate is in VestaCP's older home layout
  (`/home/USER/conf/web/ssl.DOMAIN.crt`): root reads VestaCP's own copy
  in `/usr/local/vesta`, after the same check as HestiaCP's. No VestaCP
  server was run; the proof made its folders with VestaCP's modes.
- Move a website here from a DirectAdmin server that runs OpenLiteSpeed:
  the move reads `/etc/openlitespeed` and each user's
  `openlitespeed.conf`, follows their `include` lines, and lists a
  domain's http and https virtual hosts as one website served from
  public_html. The server's own pages in `/var/www/html` and a shared
  address's virtual host are not moved; DirectAdmin's web applications and
  its `http://dainternal/` rules are named and left behind. The layout
  comes from DirectAdmin's and LiteSpeed's public documentation; no real
  DirectAdmin server was run. `docs/proofs/server-move-modphp-pools`
  writes such a layout on OpenLiteSpeed 1.9.5: the plan carries what LSPHP
  applied, `.user.ini` included.
- A website moved from an Apache server where its PHP ran in mod_php keeps
  its virtual host's `php_value`, `php_flag`, `php_admin_value` and
  `php_admin_flag` lines as mod_php applied them: the last line for a name
  wins, a `php_admin` line locks the setting, and the root `.htaccess`
  goes over the virtual host's `php_value` but not its `php_admin` line.
  A line inside a section such as `<Directory>` or `<IfModule>` is named,
  not carried. Before, the plan named every such line and left it
  behind.
- A website moved from another Linux server keeps the settings of a
  PHP-FPM pool kept in a file an `include` line names: the move reads each
  PHP-FPM's main configuration and follows its `include` lines as PHP-FPM
  does, below the folders only root writes, and names each line it does
  not follow. The same proof runs both on Apache 2.4.58 with mod_php 8.3
  and PHP-FPM 8.3: every setting the plan carries is the value and lock
  PHP applied.
- A QR code to scan with the authenticator app, on the first-run setup, on
  a customer's setup page and where Account changes the app. The panel
  draws it in the browser from the app's link (our own encoder, no new
  dependency), so the key goes nowhere; the key and the link stay beside
  it.
- Move a website here from a cPanel backup file: "Move a website here" now
  asks where the website is, and for a backup file (cpmove-USER.tar.gz,
  USER.tar.gz or backup-…_USER.tar.gz, up to 32 GiB) shows what it holds
  and what will not move before anything is made, then moves its files,
  databases with the same users and passwords, PHP version, cron and
  certificate as a move from a cPanel server does. The file is read with
  bounded sizes and refused when a name climbs out of its folder; it is
  kept only for the move and deleted at its end or after 24 hours.
- Get started on Home: the panel's own address and certificate, the first
  website, moving a website (optional), backups with one restore test, a
  customer login and Always use HTTPS, each read from the server's state,
  with why it matters and one button to the screen that does it. It can be
  hidden once done. From a UX audit of every journey on a real server
  (`docs/ux-audit.md`), whose top fixes also land: first-run setup on
  every page until an admin exists, job names on Home's tiles, the old
  static-site screens and Linux accounts in an Advanced menu group, the
  certificate's state on Domains and SSL, "Manage" and "Move a website
  here" on Websites, "Manage this website" after the wizard, "restore
  test" for drill, and plain words on Backups and Security.
- A website moved from cPanel keeps its https: the move copies the
  certificate the old site serves, with its key, so the copy answers https
  before the DNS changes. It is copied only when it is not self-signed, is
  valid for 7 more days, covers the site's domain and comes from an
  authority this server trusts; otherwise the step says why and the move
  goes on over http. The panel replaces a copied certificate with a Let's
  Encrypt one before it runs out, once the domain points here, and the
  Domains tab says where the certificate came from.
- Passkeys. An admin or customer adds one on Account, with the current
  password and a code, and then signs in with it alone. They work when the
  panel is opened by its name over a trusted certificate.
- "Keep me signed in on this device" at sign-in: 24 hours without use and
  7 days at most. Password and passkey sessions now survive a panel restart;
  access-key sessions still end with it.
- The panel gets its own Let's Encrypt certificate for `--panel-host` when
  `--acme-email` is set, and renews it without a restart.
- "Always use HTTPS" on a website's Domains tab, on by default: http answers
  with a redirect once a valid certificate is in force.
- Every live website without a certificate gets one requested once its name
  points at this server, at most three new websites an hour.
- Move a website from cPanel with the old server's WHM login (an API token or
  the root password, kept in memory only). Copying over SSH stays as "Use SSH
  instead".

- Files for an open-source project: `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`
  (Contributor Covenant 2.1), `SECURITY.md` (private vulnerability
  reporting), `NOTICE`, and `CLA.md`, an individual contributor licence
  agreement that supports the dual-licence plan in `LICENSING.md`, checked
  on pull requests by `cla.yml`. `REUSE.toml` and `LICENSES/` record every
  file's copyright and licence. Issue forms, a pull request template,
  `CODEOWNERS` and Dependabot (Go modules, npm, GitHub Actions).
- Supply-chain checks: dependency review on pull requests, gitleaks on pull
  requests and pushes (`.gitleaks.toml` allows the known false positives),
  and the OpenSSF Scorecard on pushes to `main` and weekly.
- WordPress install broker operation (needs human review): `InstallWordPress`
  runs WP-CLI 2.12.0, checked against its pinned sha512, with the site's
  LSPHP as the account's user, passwords on stdin. It runs outside the
  broker lock and blocks only a delete of that account meanwhile.
  `brokerdrive wordpress`, `dbdrive` and `proof.sh broker-wordpress` prove
  it on the dev VM; provisioning installs WP-CLI.
- Broker web operation (needs human review): `SetWeb` (`hostbroker
  --web-user`) gives OpenLiteSpeed read access to an account's site through
  an ACL written on no-follow directory handles, sets an XFS quota, renders
  the account's vhost with olsweb, tests it with `openlitespeed -t` and
  reloads gracefully. A config that fails its test is restored and
  journaled as rejected, leaving the account unchanged; delete takes the
  site out before removing the user. `proof.sh broker-web` proves it on the
  dev VM.
- The panel over HTTPS beyond loopback (needs human review):
  `--https-listen` with `--panel-host`, and `--tls-cert`/`--tls-key` or a
  self-signed certificate kept in the state directory (fingerprint printed
  at start). Over that listener only admin sign-in works, every API route
  needs an admin session, and the access key and first-run setup are
  refused. Loopback behaviour is unchanged.
- Admin sign-in with a password and a 6-digit authenticator code (needs
  human review). A new panel asks for first-run setup on its first private
  page: the server's access key, then a username and password, then an
  authenticator app. Passwords are Argon2id hashes in the private state
  directory; each code works once; each account allows five tries, then one a
  minute. The access key still signs in locally. New dependency:
  golang.org/x/crypto v0.57.0, approved by the owner.
- Phase 1 panel shell: a shadcn/ui sidebar and top bar, Ctrl+K search over
  pages and actions, and a URL for every page (TanStack Router). The menu
  names the job: Home, Websites (Files, Backups), Activity, and under
  Administration: Customers, Server, Security, Settings. Panel colours come
  from the brand tokens.
- Broker-managed SFTP keys: `SetSSHKeys` writes a root-owned key file per
  account, each key restricted to `internal-sftp`.
- `panelctl htaccess scan`: classifies every `.htaccess` directive and sorts
  sites into Native, Convertible or Compat for OpenLiteSpeed.
- `panelctl migrate verify`: compares an old site with its new copy, pages
  and closed (401/403) URLs, and keeps the cutover gate closed on any failure
  or unaccepted warning.
- `internal/olsweb`: renders OpenLiteSpeed config for a site from a typed spec.
- `scripts/devvm`: a disposable AlmaLinux 9 dev VM, the Phase 0 proofs and
  the Phase 1 panel shell proof (`proof.sh panel-shell`).

- Recovery archive v1 (`recovery-2026-10-11-v1`) for the Windows-server handoff:
  all 270 original dirty source paths, 130 recovery branches, an offline Git
  bundle and 11,995 additional artifact paths with checksums and a tested restore
  helper. User-selected secrets/runtime-state exclusions are explicit in
  `docs/server-recovery.md`. This is an archival prerelease, not a product release.

- Combined native static website lifecycle from reviewed PR62–67: display-name
  editing, sequential multiple-file upload, saved-file HTTP preview, single-file
  snapshot restore, snapshot recovery as a separate website and exact-confirmed
  website removal. Original feature evidence and combined browser evidence are
  linked in `docs/website-lifecycle-integration.md`.

- Confirmed removal of a selected saved native ZIP, freeing backup capacity while
  preserving the website's served files and remaining snapshots.
- Preview and explicitly restore a downloaded native Sifruno ZIP into an existing
  static website, preserving its identity, domain, backup history and schedule.
- Confirmed rename/move of a saved website file in File Manager, preserving
  bytes and refusing stale revisions, changed checksums and occupied paths.
- Download a saved text or binary file from File Manager, verified against the
  displayed revision, byte count and SHA-256 while retaining unsaved drafts.
- Main integration of the reviewed website domain-routing update, selected-site
  File Manager/Backups navigation and downloaded native ZIP recovery workflow.
- Local static-file upload and confirmed replacement bound to a file checksum
  and site revision, with existing backup restoration for recovery.

### Fixed

- The panel sends its scripts as `text/javascript` on every server. Its
  file server took the type from the host's MIME table, and AlmaLinux 9's
  `/etc/mime.types` (from `mailcap`, which Apache installs) says
  `application/javascript`, so the same build went out with another type
  there than on Ubuntu. Scripts, stylesheets, SVG and JSON now carry the
  panel's own types, whatever the host's table says.
- A move's comparison lines keep the site's own words: a page title in any
  script, an accented letter or a typographic dash, and the arrow in
  "status 200 → 404", where they used to lose every character that was not
  plain ASCII, so two different titles could read the same. Control and
  direction-changing characters are still removed.
- A move's comparison follows the old site's home page when it redirects to
  the same site with or without `www.`, or from http to https, and compares
  both sites there (the copy on port 443 where it was reached on port 80);
  the home page it left is compared too, so a copy that does not send
  visitors on the same way fails. It follows one redirect only. One to
  another host or port, from https to http, or a second one no longer
  allows Cutover: a warning says the pages there were not compared, and the
  gate stays locked until a person accepts it (`panelctl migrate verify`
  too).
- The first click on "Sign in with the server's access key instead" works
  after typing in a sign-in field; a 253-character domain no longer pushes
  the Domains tab or its dialogs sideways; connecting Move to a WHM whose
  certificate is self-signed no longer logs a 409 in the browser; a status
  light shows the date of a time that is not today, with a word chosen for
  the event; every time from the server is on your own clock, naming your
  zone where the server's differs; and choosing the wrong file for a move
  says "This is not a cPanel backup file".
- Failure texts say what to do next: a database with views or triggers
  names them in words ("has views and triggers", was "has trigger") and
  says what to do in a move, a backup and an export; a site that needs
  Apache says it needs the Compat tier (Apache with PHP-FPM); New website,
  Move and Delete name the check on the server instead of "ask whoever
  runs this server", and Hosting accounts under More instead of a menu
  that is gone. Stopping a move from another Linux server before its SSH
  key is confirmed no longer lists a key line to remove that was never
  added there.
- New website says which PHP versions the server has, and a version it
  does not have is installed first instead of failing the setup. A fresh
  server has only PHP 8.3: choosing 8.1, 8.2 or 8.4 failed at "Put the site
  live" and sent you to a Settings page that a server with no website does
  not have. Now 8.3 is the default, the others read "(installs first)",
  one being installed reads "(installing now)", and the setup installs the
  chosen version before the site goes live.
- The browser proofs `proof.sh panel-shell`, `customer-login`,
  `wordpress-wizard` and `phpmyadmin` follow the redesigned menu, words and
  dialogs again and pass every check on a real server
  (`docs/proofs/qa-scripts/`).
- Small follow-ups: the top bar's breadcrumb names the website you are in
  (Websites › its domain › the section); the sign-in page no longer leaves
  failed requests in the browser's console, because "nobody signed in" is
  now an answer (HTTP 200) rather than an error; on the sign-in form Tab
  goes Username, Password, then Show password, and the first click on
  "Sign in with the server's access key instead" always lands; a reading
  that cannot reach the server says so in plain words; the panel's shared
  formatter turns 2000 rows of sizes and dates into text in about 40 ms
  instead of 650 ms; and the old Static sites screen asks before you leave
  only when closing the tab would lose a draft.
- Every website now applies the access rules its plugins ship in
  `.htaccess`, as moved websites already did, a website made with New
  website too. The rules are checked again whenever a `.htaccess` changes (a
  plugin installed, updated or removed) and once when Sifruno starts, so
  websites made before this release get them too. A `.htaccess` whose rules
  cannot be converted, or that is too large, keeps its old behaviour and is
  named, with the reason, in the website's Recent activity.
- A moved website keeps `www.<domain>` in its Domains whenever the old site
  answered for it, from every kind of old server and from a backup file, so
  the certificate this server gets names it and `https://www.<domain>` works
  after cutover. Before, only the main domain was there, and the www. form
  failed over https once a copied certificate was replaced.
- A move from a cPanel server, over SSH or with the WHM login, now judges
  the old home's links at its first step by the backup file's rule, so a
  link the move cannot carry stops it before the hosting account is made,
  with its name, where it leads and what to do; a link to a folder in
  public_html with no .htaccess rules behind it moves as a link. Before, a
  folder link stopped the move at the copy, after the account was made.
- A move from another Linux server (Apache or nginx) now uses the same
  link rule as the other kinds of old server: the website folder's links
  are judged at its first step, before the hosting account is made, and
  again at the copy, with the same plain refusal; a link to a folder
  inside the website's folder moves as a link, and one that leads out of
  that folder is refused. Before, its links came as they were,
  and a link to a folder stopped the move at the copy with a note about
  .htaccess rules, after the account was made.
- An app's links outside public_html that lead out of the home, such as
  the links to /opt/alt in CloudLinux's virtualenv/ and nodevenv/ folders,
  no longer stop a move: they are left out, and one note names them and
  says to set the app up again on this server.
- A cPanel backup file of long or deep names can no longer hold the server
  for many seconds while it is read: that work now counts towards the same
  limit as following its links.
- Installed servers can mark a moved website ready for cutover. The installer
  never told the panel the server's public address, so the panel refused
  every cutover and new DNS zones pointed at 127.0.0.1. It now uses
  `--public-ip`, or the default route's address when that address is
  public, and says what to do behind NAT.
- A move from a cPanel backup file now judges the file's links at its first
  step, before anything is made: a link that stays inside the home moves as
  a link, a link to a folder in public_html included (when that folder holds
  no .htaccess rules), and a link that leads out of the home, round a loop
  or to nothing the file holds stops the move with its name, where it leads
  and what to do. Before, a link to a folder stopped the move only after the
  account was made, and a link out of the home was left out. The file's
  www. alias now comes back as the site's www form, and the summary says the
  site also answers for it. A backup file the panel exports keeps its
  entries' owner at 0/0, and the code says why.
- A WordPress site with LiteSpeed Cache now moves: its
  `wp-content/plugins/litespeed-cache/data/.htaccess` no longer stops the
  move at line 5 (`RewriteEngine on`). Rewrite lines that can only refuse
  a request are kept beside a rule that closes the folder to everyone.
- The hosts file line for previewing a moved website no longer says
  www.www. for a site whose domain starts with www..
- phpMyAdmin no longer answers "Token mismatch": the panel's proxy now passes
  phpMyAdmin's own `__Secure-` session cookies, which it uses over HTTPS.
- The database tools sent each SQL statement to the mysql client as an
  argument, so a statement that sets a password exposed it to every local
  user; the SQL now goes on stdin (needs human review).
- Websites' saved ZIP restore now uses Backups' verified file comparison and
  explicit confirmation, retaining editor drafts and rejecting stale targets.
- Websites can display saved binary-asset details when the first or only file
  cannot be opened as UTF-8 text. Text editing, File Manager navigation and
  backup recovery remain available in the same website workflow.

Earlier deliveries and their original evidence are recorded in
the delivery plan (an internal document, not published). This section is an unreleased source
change, not a production release or hosting-compatibility qualification.
