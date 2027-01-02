# Sifruno

Sifruno is a hosting control panel for one server: the websites it hosts, the admins who run it, and the customers who own those websites. The panel, the docs and reviews use these words.

## People

**Admin**:
A person who runs the **Server** and signs in to the **Panel** with full rights over every **Website** and **Customer**. A panel can have up to 16; all are equal, and each can add, reset or remove the others.
_Avoid_: owner, operator, local operator, root

**Customer**:
A person or business whose **Websites** an **Admin** hosts on the **Server**.
_Avoid_: client, user, account

**Customer login**:
A **Customer**'s own sign-in to the **Panel**, limited to that Customer's **Websites**.
_Avoid_: customer account, user

**Person** (of a Customer):
Someone who signs in for a **Customer** beside its own **Customer login**, with a login of their own, such as `bakery.ali`. They reach the same **Websites**.
_Avoid_: sub-user, sub-account, team member, collaborator

**Reseller**:
A **Customer** an **Admin** lets have customers of its own: it gives each a **Customer login** for some of its own **Websites**, and looks after those logins. An Admin can let it make **Websites** too, up to a number and on **Plans** the Admin chooses. A reseller's customer is a **Customer** like any other.
_Avoid_: sub-admin, partner, agency (except as an example)

**Your host**:
What the **Panel** calls the **Admin**'s side when it speaks to a **Customer**: the person or business that gave the Customer its **Customer login** and can change what the Customer cannot. A **Reseller** is the host of its own customers, and the Admin is its host.
_Avoid_: whoever runs this server, whoever gave you this login, your hosting provider, the server's owner

**Account**:
The signed-in person's own sign-in details: password, **Authenticator app** and **Passkeys**.
_Avoid_: profile; bare "account" for a **Hosting account**

## Websites

**Plan**:
A named set of limits (disk, processes, memory, CPU, disk speed) an **Admin** gives **Websites**, and the tools their **Customers** can use. A Website on no plan is "Custom" and leaves no tool out.
_Avoid_: package

**Website**:
A site the **Panel** hosts, with its files, **Databases**, **Domains** and **Certificates**, running as one **Hosting account**.
_Avoid_: site, vhost, app

**Server panel**:
What an **Admin** sees of the **Panel** outside a **Website**: the list of **Websites**, the **Customers**, the **Server** and the Panel's own settings. Its menu is dark.
_Avoid_: admin area, backend, WHM

**Website panel**:
The pages of one **Website**, with a menu of their own, which is light: its files, **Databases**, **Domains**, email and the rest. Its **Customer** and the **Admin** open the same one.
_Avoid_: customer area, client area, cPanel, account

**Static site (old)**:
A site made with Sifruno's earlier static-file model, kept for existing data and not offered for new work.
_Avoid_: site, legacy website

**Hosting account**:
The Linux account a **Website** runs as, with its own home folder, files and limits.
_Avoid_: account, Linux account, user

**Domain**:
A name that shows a **Website**: its **Main domain** or an **Alias**.

**Main domain**:
The **Domain** a **Website** was created with and is listed by.
_Avoid_: primary domain

**Alias**:
Another **Domain** that shows the same **Website** as its **Main domain**.
_Avoid_: parked domain, addon domain, domain pointer

**Redirect**:
A rule that sends visitors from a path or a **Domain** of a **Website** to another address.

**Test copy**:
A second WordPress **Website** made from one that is there, to try a change on. It is a Website like any other, with its own **Hosting account** and **Domain**, and it says which Website it was made from. Nothing leads back from it to that Website by itself: it is **put live** when someone chooses to, and the Website is then filled from it after a backup.
_Avoid_: staging, clone, sandbox, dev site; push, deploy or merge for putting one live

**Protected folder**:
A folder of a **Website** that the browser asks a visitor a user name and a password for, as it does for all that lies in it. Its users are not **Database users** and have no sign-in to the **Panel**.
_Avoid_: directory privacy, password-protected directory

**Blocked address**:
An IPv4 address or network whose visitors get an error page on a whole **Website**.
_Avoid_: IP blocker, banned IP, deny rule

**Certificate**:
What lets browsers open a **Domain** over HTTPS without a warning. The **Panel** gets a free one and renews it, unless the **Website** has a certificate of its own that someone installed. The "Domains and SSL" page keeps "SSL" in its name only because owners look for that word.
_Avoid_: SSL certificate, TLS certificate (in panel text)

**Database**:
A MySQL database that belongs to one **Website**.
_Avoid_: DB, schema

**Database user**:
The name and password a program uses to reach one **Database** of a **Website**. It is not a sign-in to the **Panel**.
_Avoid_: DB user, MySQL user

**Suspend**:
Taking a **Website** offline until it is resumed: visitors see an error page, its PHP, **Cron jobs** and open **SFTP access** stop, and its **Hosting account** cannot sign in. Nothing is deleted, and a **Customer login** keeps working.
_Avoid_: turn off, disable, pause

**Limits**:
How many processes, how much memory and CPU, and how much disk speed a **Website** may use at one time, set on its Settings page; disk space is set separately. A **Plan** sets them all at once.
_Avoid_: package, quota plan

**Cron job**:
A command a **Website** runs on a repeating schedule.
_Avoid_: scheduled job, scheduled task

**Deploy**:
Bringing the files of a **Website** to the newest commit of its Git branch, when someone presses "Deploy now" or by itself after a new commit.
_Avoid_: publish, release, push

**Preview** (of a pull request):
The files of one pull request at an address of its own, behind a password, until its branch is gone. It is not a **Website** and in no list of them.
_Avoid_: review app, staging, test copy (that is a **Website**)

**App in a container**:
A program in another language than PHP that a **Website** shows at its **Domain** in place of its own files. An **Admin** names its **Image**; **Back to PHP** takes it away again. "Another app" in New website is something else: Joomla or Nextcloud, which run on PHP.
_Avoid_: Docker, Podman, service, workload

**Image**:
What an **App in a container** is made of: a file that its author publishes on Docker Hub, `ghcr.io` or `quay.io`, named like `node:24-alpine`.
_Avoid_: build, package, artifact

**Terminal**:
A command line in the browser on a **Website**'s page, as that **Website**'s own Linux user. Only an **Admin** has it, and only once an **Admin** turned it on.
_Avoid_: shell, console, SSH

**SFTP access**:
Opening a **Website**'s files from an SFTP app, such as FileZilla, with one of its **SSH keys**. It reaches the files only, never a shell. The Files page says where to connect.
_Avoid_: FTP, SSH access, shell access

**SSH key**:
A key pair made on a person's own computer. Its public half, added to a **Website**, gives that person **SFTP access**; the private half never leaves the computer.
_Avoid_: SFTP key, public key, authorized key

## DNS and email

**DNS zone**:
The list of records that says where a **Domain**'s website and mail are, kept on this **Server** if the **Admin** hosts it here.
_Avoid_: nameserver zone, DNS hosting (except in "Turn off DNS hosting")

**Name server**:
A server that answers for a **DNS zone**. A **Domain** uses the zone here once its registrar names this Server's name servers.
_Avoid_: nameserver, DNS server

**Second name server**:
Another machine that answers for the same **DNS zones** as this **Server**, from a copy that follows every change here.
_Avoid_: slave, secondary DNS, DNS cluster

**Mailbox**:
An address of a **Website**'s **Main domain** with its own password, whose mail is kept on this **Server**.
_Avoid_: email account, mail account

**Forwarder**:
An address that passes its mail on to other addresses.
_Avoid_: alias (that is a **Domain**), redirect

**Catch-all**:
Where mail goes that is sent to an address of the **Domain** that does not exist.
_Avoid_: default address

**Automatic reply**:
The answer a **Mailbox** gives by itself to who writes to it, once in 30 days for each, and again after it or the spam settings are changed.
_Avoid_: autoresponder, vacation message, out-of-office

**Mail queue**:
The messages that wait to leave this **Server**, each with why it was not delivered yet.
_Avoid_: outbox, spool

**Webmail**:
Reading and writing a **Mailbox**'s mail in the browser, at the mail server's own name.
_Avoid_: Roundcube (outside Technical details)

## Moving websites in

**Move**:
Copying a **Website** onto this **Server** from a **Source**, then comparing the copy with the original. From cPanel its **Mailboxes** and **Forwarders** can follow.
_Avoid_: migration, import, transfer

**Source**:
The server or **cPanel backup file** a **Move** copies from; in panel text, "the old server".
_Avoid_: origin, remote

**Cutover**:
Pointing a moved **Website**'s **Domains** at this **Server** once its copy matches the **Source**. Until then, visitors still reach the **Source**.
_Avoid_: switch-over, go-live

**cPanel backup file**:
One archive in cPanel's own backup format, holding a **Hosting account**'s files and **Databases**. A **Move** can start from one, and any **Website** can be downloaded as one.
_Avoid_: cpmove, pkgacct file, export

## Backups

**Backup**:
A copy of a **Website** kept on **Backup storage**.
_Avoid_: snapshot, archive

**Backup storage**:
The place off this **Server** where **Backups** are kept.
_Avoid_: repository, repo, destination

**Storage this server can only add to**:
**Backup storage** where this **Server** can add **Backups** and not delete them, so whoever breaks in here cannot either.
_Avoid_: immutable storage, append-only repository, WORM

**Restore**:
Putting a **Website**, or one file or folder of it, back as it was in a **Backup**.
_Avoid_: archive restore, rollback

**Restore test**:
Restoring a **Backup** into a throwaway place, never over the live **Website**, to prove the **Backup** works.
_Avoid_: restore drill, drill

**Copy of the server's settings**:
The panel's own records (customers, sign-ins, settings) and its account records, copied to **Backup storage** each night so a new **Server** can be set up from them. It holds no **Website**.
_Avoid_: server backup, state copy, server snapshot

## Signing in

**Access key**:
The key on the **Server** that lets the first **Admin** set up their sign-in, and lets an Admin who lost it back in from the Server itself.
_Avoid_: operator key, setup token

**Setup link**:
A link an **Admin** makes for a **Customer login** or for another Admin, a **Reseller** for its customers, and a **Customer** for a **Person**, where the one who opens it chooses a password and an **Authenticator app**. It works once, for 24 hours. A new one ends the old password, code and **Sessions**.
_Avoid_: invite link, reset link, setup token

**Link for a new password**:
A link the panel emails to a **Customer login** whose password was forgotten. It works once, for an hour, and changes the password only together with a code from the login's **Authenticator app**. Off until an Admin turns it on.
_Avoid_: reset link, magic link, recovery link

**Authenticator app**:
The phone app that shows the six-digit code a person types when signing in.
_Avoid_: TOTP, 2FA device, OTP

**Passkey**:
A sign-in kept on the person's own device that replaces the password and the code.
_Avoid_: security key, WebAuthn credential

**Session**:
One browser where someone is signed in. Ending a **Session** signs that browser out.
_Avoid_: login, token

**API token**:
A secret a program, such as a billing system, uses to work with the **Panel** for an **Admin**. Its access is one of four: "Websites only", "Websites and client sign-in", "Look only" or "Full admin access". It cannot sign in.
_Avoid_: API key, access key

## The server

**Server**:
The one Linux machine Sifruno runs on, with everything it hosts. An **Admin** can look at other Sifruno machines from here, and with a second **API token** suspend, resume and make **Websites** there, but each has its own **Admins** and settings.
_Avoid_: host, box, node

**Panel**:
Sifruno's web interface on the **Server**, where **Admins** and **Customers** sign in.
_Avoid_: dashboard, console

**Activity**:
The record of what changed on the **Server**, who changed it and when.
_Avoid_: trail, change trail, audit log

**Sign-ins**:
The record beside **Activity** of who signed in to the **Panel**, when, how and from where.
_Avoid_: login history, access log

**Alert**:
A problem on the **Server** that the **Panel** tells the **Admin** about by email or webhook, such as a full disk or a failed **Backup**, and tells again when it is over.
_Avoid_: notification, warning, monitoring event

**Tell other programs**:
What the **Panel** does for a program of the **Admin**'s own, such as billing or chat: it sends it a signed message when something happened to a **Website** or a **Customer**. An **Alert** is for a person and about a problem; this is for a program.
_Avoid_: event webhook, outgoing webhook, integration, subscription

**Notice to customers**:
A message an **Admin** writes that every **Customer** reads in its **Panel**, until a time the Admin chose.
_Avoid_: announcement, banner, broadcast

**Request**:
What a **Customer** asks its host for about one of its **Websites** from the **Panel**, such as more disk space. An **Admin** marks it done or declined.
_Avoid_: ticket, case, message

**Status page**:
A page anyone can open without signing in, which says whether what this **Server** offers works now, and what an **Admin** wrote about a problem or planned maintenance. Off until an **Admin** turns it on.
_Avoid_: uptime page, health page (**Health** is the **Admin**'s)

**Brand**:
The name, logo, support link and colour that **Customers** and the sign-in page show in place of Sifruno's. A **Reseller**'s own is for its customers only. **Admins** always see Sifruno.
_Avoid_: white label, theme

**Firewall**:
What lets connections from outside reach only the programs this **Server** uses. SSH always stays open.
_Avoid_: firewalld (outside Technical details)

**Sign-in blocking**:
Refusing an address for a while after repeated failed sign-ins to SSH or the **Panel**.
_Avoid_: brute-force protection, fail2ban, ban

**Web application firewall**:
What looks for attacks in the requests to **Websites**, and reports them ("Detect only") or refuses them ("Block"). It is not the **Firewall**.
_Avoid_: WAF, ModSecurity (outside Technical details)

**Quarantine**:
A place outside a **Website** where a file goes that the malware scan found, when someone moves it there. It can be put back.
_Avoid_: trash, vault

**Trash**:
Where the file manager puts what is deleted, inside the **Website**'s own home, until it is put back or deleted for good. It is not the **Quarantine**.
_Avoid_: recycle bin, bin

**AI help**:
What explains a **Website**'s error log and suggests a PHP limit or version, with the service and key the **Admin** chose. Off until an **Admin** turns it on. On a **Website** where an **Admin** allows it, it also raises one PHP limit by itself.
_Avoid_: assistant (that is an **AI assistant**), copilot, chatbot

**AI assistant**:
A program of the **Admin**'s own, outside the **Panel**, that connects with an **API token** and asks about the **Websites** and the **Server**. It only reads. Off until an **Admin** turns it on.
_Avoid_: bot, agent, MCP client (outside the guide)

**Panel helper**:
What the **Panel** calls, to an **Admin**, the service on the **Server** that makes changes to **Hosting accounts** (`sifruno-broker`). A **Customer** is never told about it.
_Avoid_: broker, account service (outside Technical details)
