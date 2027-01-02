# What Sifruno can do

Every feature of release 0.9.12, sorted by the job it is for: what it does, where it is in the panel, who can use it, and whether you have to turn it on. To look at it by page and by step instead, read [Workflows](ux-workflows.md).

- [Websites](#websites)
- [WordPress](#wordpress)
- [Apps and code](#apps-and-code)
- [Files](#files)
- [Databases](#databases)
- [Domains and certificates](#domains-and-certificates)
- [DNS](#dns)
- [Email](#email)
- [Backups](#backups)
- [Security](#security)
- [Moving websites here](#moving-websites-here)
- [Customers, resellers and plans](#customers-resellers-and-plans)
- [Alerts, notices and the status page](#alerts-notices-and-the-status-page)
- [The server](#the-server)
- [Several servers](#several-servers)
- [AI](#ai)
- [API, billing and command line](#api-billing-and-command-line)
- [Signing in](#signing-in)
- [Look and language](#look-and-language)
- [Install, update and remove](#install-update-and-remove)
- [What Sifruno does not do](#what-sifruno-does-not-do)

## How to read the tables

**Where.** There are two panels. The **server panel** has the dark menu and is the admin's: Websites, Customers, Server, Security, Settings. A **website's panel** has the light menu and is about one website: Files, Databases, Email and so on. An admin opens it with **Open panel** in the list of Websites. "Website, Files" below means the page Files in a website's panel. Ctrl+K searches for any of it by name.

**Who.**

- **Admin** runs the server and can do everything on this page.
- **Customer** signs in to its own websites and no others. People it adds can do the same as it on those websites.
- **Reseller** is a customer with customers of its own. It can do all that a customer can, and what its row names.

What a customer can use also depends on its website's [plan](#customers-resellers-and-plans), which can leave tools out.

**Turn it on.** "On" means that it works after the install. Anything else says what to do first. A word such as `--dns` is an option of the installer: run the installer again with your old options and this one added ([how](installation.md#from-the-command-line)).

**† means: built and tested, and not yet run on a whole AlmaLinux 9 test server with a saved record.** The [roadmap](roadmap.md) keeps that list, and links the record of everything else it calls done.

## Websites

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Make a website.** A form makes a WordPress website, an empty PHP website, or Joomla or Nextcloud under **Another app**, each with its own Linux user and a certificate. [The apps](installation.md#websites-with-joomla-or-nextcloud) | Websites, **New website** | Admin; reseller, when an admin lets it | On. Certificates need `--acme-email` |
| **The list of websites.** Search, filter by customer, plan or what needs a look, and put the fullest, the busiest or the oldest PHP version first. The list downloads as a CSV file. | Websites | Everyone, for their own; customer and plan are the admin's | On |
| **Change several websites at once.** Tick them, then suspend, resume, or choose another plan or PHP version. Each says how it went. | Websites, the bar under the list | Admin | On |
| **A panel for each website.** Its first page shows what needs attention, every tool, and its use of disk, traffic, CPU and memory. [The pages](ux-workflows.md#two-panels) | Website, Overview | Everyone | On |
| **Suspend and resume.** Visitors of a suspended website see an error page, and nothing is deleted. You can give a reason, which the customer reads. | Website, Settings; Websites | Admin | On |
| **Delete a website.** The page says what goes for good and what stays, and offers a last backup. | Website, Settings | Admin | On |
| **PHP version.** Each website has its own, and a missing version is installed from the same place. The lists mark the versions that get no more security fixes, a new website does not start with one, and a website that runs one is told so on its Overview. | Website, Settings, **PHP** | Admin | On |
| **PHP settings.** Memory, upload size, run time and form fields for one website. | Website, Settings, **PHP settings** | Admin; customer, up to what the admin allows under Settings, **What customers may change** | On |
| **Limits.** Disk space, memory, CPU, processes and disk speed, which the system itself enforces. | Website, Settings, **Plan and limits** | Admin; the customer sees its use | On |
| **Disk and traffic over time**, by day and by month. | Website, Overview | Everyone | On |
| **CPU and memory over time**, beside the website's limits, with a mark when a limit held it back. | Website, Overview | Everyone | On |
| **Cron jobs.** Commands that run at set times, as the website's own user. | Website, Cron jobs | Everyone | On |
| **How a cron job's last run went.** When it ran, whether it worked, its exit code, and the last lines of one that failed. The website's Overview names a job that failed. [Guide](installation.md#how-a-websites-cron-jobs-went) | Website, Cron jobs and Overview | Everyone | On |
| **Run a cron job now.** One saved job, once, with its result on the page; at most 15 minutes. [Guide](installation.md#run-a-cron-job-now) | Website, Cron jobs | Admin; customer where the plan has cron jobs | On |
| **Logs.** The last lines of the access log and the error log. | Website, Logs | Everyone | On |
| **Terminal.** A command line in the browser, as the website's own user and never as root. [Guide](installation.md#terminal-on-a-website) | Website, Terminal | Admin | Settings, **Terminals on websites** |
| **Note.** A few words about a website for the other admins. No customer or reseller sees it. | Website, Settings; Websites, the row's menu | Admin | On |
| **The visitor's real address** when a website is behind Cloudflare. [Guide](installation.md#which-visitors-address-a-website-sees) | Nowhere to set | | On |

## WordPress

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **WordPress admin in one press.** wp-admin opens in a new tab, signed in, with no WordPress password. With several administrators the panel asks which one. | **WordPress admin**, beside the website's name | Everyone | On. A plan can leave it out |
| **WordPress updates.** Shows which updates WordPress, its plugins and its themes have, and installs all of them after a backup. [Guide](installation.md#update-wordpress-from-the-panel) | Website, Overview, **WordPress updates** | Everyone | On; installing needs [backups](#backups). A plan can leave it out |
| **Test copy.** A second website with the same pages, plugins and users, to try a change on. Search engines are asked to stay away and its mail is held. [Guide](installation.md#a-test-copy-of-a-wordpress-website) | Website, Overview, **Test copy** | Admin; reseller, when an admin lets it make websites | On |
| **Put a test copy live.** † The website is backed up, then filled from its copy: everything, or the files only. If a step fails, it goes back by itself. [Guide](installation.md#put-a-test-copy-live) | The copy's or the website's Overview, **Put this copy live** | Admin; reseller and customer who have both websites and [backups](#backups) in their plan | Needs [backups](#backups) |
| **Rules that plugins write in `.htaccess`.** Access rules of security and cache plugins are carried to the web server by themselves. [What is carried](../internal/hostaccounts/README.md#access-rules-from-htaccess) | Nowhere to set | | On |

## Apps and code

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Deploy from Git.** A website takes its files from a branch of a public or private repository, when someone presses **Deploy now** or by itself within minutes of a new commit. [How it works](../internal/hostaccounts/README.md#deploy-from-git) | Website, Files, **Deploy from Git** | Everyone | Connect a repository on that page |
| **Previews of pull requests.** Each pull request from a branch of the same repository gets an address of its own behind a password. One from a fork never does. [Guide](installation.md#previews-of-pull-requests) | Website, Files, **Deploy from Git** | The admin turns it on; the customer sees them | The switch on that page |
| **App in a container.** A program in Node.js, Python, Go or another language, from a container image, answers at a PHP website's domain. [Guide](installation.md#apps-in-containers) | Website, Settings, **App in a container** | Admin; the customer sees whether it runs and its last lines | `--containers` |

## Files

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **File manager.** Upload, edit, copy, move, rename, find, delete, compress and extract, one or many at once. Delete moves to a trash, with **Put back**, unless you choose **Delete for good**. [Guide](installation.md#deleted-files-and-the-trash) | Website, Files | Everyone | On |
| **SFTP access.** Copy files with a program such as FileZilla or Cyberduck. The page has the steps for each. It takes SSH keys only, no password. | Website, Files, **SFTP access** | Everyone | Add a key on that page |

## Databases

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Databases and their users** on MariaDB: make one, see its size, give a user a new password, delete. **Connect an app** shows what to type into a program. | Website, Databases | Everyone | On |
| **Download a database** as one compressed SQL file (`NAME-DATE.sql.gz`), with its views, triggers, procedures and events. It goes straight to the browser, and no copy stays on the server. A view that MariaDB cannot read is left out, and the page names it. Three at a time on a server, one for each website. | Website, Databases, the menu beside a database | Everyone | On |
| **phpMyAdmin**, signed in with one press, with this website's databases only. | Website, Databases | Everyone | `--panel-host`, and TCP port 8444 open in the firewall |

## Domains and certificates

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **More domains** for one website: the same website under other names. [Guide](installation.md#more-domains-on-a-website) | Website, Domains and SSL | Everyone | On |
| **Redirects** from one address to another. | Website, Domains and SSL | Everyone | On |
| **Does the domain point here?** The page shows the address to set, and checks what the domain answers now. | Website, Domains and SSL | Everyone | On |
| **Free certificates** from Let's Encrypt, got and renewed by themselves. **Always use HTTPS** sends visitors from http to https. | Website, Domains and SSL | Everyone | Needs `--acme-email` |
| **Your own certificate.** † Use one you bought, with its key. The panel tells you before it ends; it cannot renew it. [Guide](installation.md#a-websites-own-certificate) | Website, Domains and SSL | Everyone | On |
| **All certificates on one page**: when each ends, and why one is missing. | Server, Certificates | Admin | On |

## DNS

Without this, domains stay at the DNS host they are at now, and the panel shows which records to set there.

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **DNS zones on this server.** Add, change and remove a domain's records here. The customer cannot change the records that keep the website and the server working. [Guide](installation.md#dns-hosting) | Website, Domains and SSL, **DNS zone** | The admin makes the zone; then everyone | `--dns`, then **Host DNS here** |
| **Import records** from a zone file of cPanel, Cloudflare or BIND, or from the old server after a move. You see each change and tick what you want. | The same place | Everyone | With `--dns` |
| **Check the name servers**: does the domain use this server yet? | The same place | Everyone | With `--dns` |
| **DNSSEC.** Signs a zone, and shows the DS record for the registrar. [Read this first](installation.md#dns-hosting) | The same place | Admin | **Sign this zone (DNSSEC)** |
| **All zones on one page**, with this server's name servers. | Server, DNS | Admin | With `--dns` |
| **Second name server.** A small second machine answers for the same zones, so domains can be looked up while this server is down. [Guide](installation.md#second-name-server) | Server, Health shows whether it is in step | Admin | `--dns-second` |

## Email

Without this, mail stays at the mail provider a domain has now.

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Mailboxes** for a website's domain, with a size for each and the settings for a phone or mail program. [Guide](installation.md#email-hosting) | Website, Email | The admin turns email on for the website; then everyone | `--email` and `--mail-host` |
| **Make several mailboxes at once** from a list or a CSV file. The panel makes the passwords you leave out, and shows them once. | Website, Email, **Make several** | Everyone | With `--email` |
| **Forwarders and a catch-all.** Pass mail on to another address, or collect the mail for names that do not exist. | Website, Email | Everyone | With `--email` |
| **Automatic reply** between two dates, for each mailbox. | Website, Email, the mailbox's menu | Everyone | With `--email` |
| **Spam settings** for each mailbox: where spam goes, and senders who are never or always spam. | Website, Email, the mailbox's menu | Everyone | With `--email` |
| **Webmail** (Roundcube) at the mail server's own name, such as `https://mail.example.com/`. [Guide](installation.md#webmail) | Linked from Website, Email | Anyone with a mailbox | With `--email` |
| **Mail DNS records and mail health.** The records that make mail arrive and be trusted (MX, SPF, DKIM, DMARC), whether each is right, and how to put it right. | Website, Email | Everyone | With `--email` |
| **Mail queue.** † The messages that wait to leave, why, and who sends most of them. Try them now or remove them. [Guide](installation.md#email-hosting) | Server, Mail queue | Admin | With `--email` |
| **Bring mailboxes from the old server**: names, passwords, old mail and forwarders, then the last new mail. | Website, Email | Admin | After a move from cPanel |

Mail to and from the internet has not been tried in a saved run: the test server cannot send it.

## Backups

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Backups on another machine**, every night, encrypted. Seven days and four weeks are kept. [Guide](installation.md#what-is-backed-up-and-where) | Server, Backups | Admin | Set up a storage server on that page |
| **Back up now.** | Website, Backups | Admin | After the same set-up |
| **Restore** a whole website, or one file or folder of it. | Website, Backups | Everyone | After the same set-up |
| **Restore test.** Once a week the panel restores one website in private, and compares it. | Server, Backups | Admin | After the same set-up |
| **Backups this server cannot delete.** † Storage that this server can only add to. The panel tries to delete there every night, and says **Locked**, **Not locked** or **Not known**. [Guide](installation.md#backups-this-server-cannot-delete) | Server, Backups | Admin | Choose **Storage this server can only add to** at set-up |
| **Bring back a deleted website or a lost server.** Websites come back from the same storage. [Guide](installation.md#rebuild-on-a-new-server) | Server, Backups | Admin | After the same set-up |
| **A copy of the panel's own settings**, for a new server. [Guide](installation.md#rebuild-on-a-new-server) | Server, Backups | Admin | After the same set-up |
| **Download a website as a cPanel backup file**, to keep it or to take it elsewhere. | Website, Backups | Everyone | On |

Mailboxes and DNS zones are not in these backups: [what is backed up, and where](installation.md#what-is-backed-up-and-where).

## Security

![The server's firewall lets in only the open ports, and sign-in blocking has it shut out an address after five wrong sign-ins. The web application firewall looks at each request before a website gets it. A malware scan reads a website's files as that website's user, and a person moves what it finds to quarantine. An admin decides in the panel; the Panel helper does the part that needs root.](diagrams/security-layers.svg)

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **How safe is this server.** † A score, and the checks that need work first, each with the page that puts it right. [Guide](installation.md#how-safe-is-this-server) | Security | Admin | On |
| **Firewall.** Lets in only what this server uses. SSH always stays open. [Guide](installation.md#the-firewall) | Security, Firewall | Admin | **Turn on**, unless firewalld runs already |
| **Sign-in blocking.** Blocks an address after repeated failed sign-ins to SSH or the panel, with **Unblock** and a list of addresses that are never blocked. [Guide](installation.md#sign-in-blocking) | Security, Firewall | Admin | **Install**, then **Turn on**; or `--protect-signins` |
| **Web application firewall.** Looks for attacks in the requests to websites, and only reports them or also blocks them. [Guide](installation.md#the-web-application-firewall) | Security for the server; Website, Protection for one website | Admin; the customer for its own website | `--waf`, then turn it on |
| **Malware scan.** † Scans a website's files, and moves what it finds to a quarantine when you say so. A weekly scan can do every website. [Guide](installation.md#scan-websites-for-malware) | Website, Protection; the weekly scan is on Security | Everyone for a website; the weekly scan is the admin's | Security, **Install ClamAV** |
| **Protected folders.** † Visitors of a folder need a user name and a password. [Guide](installation.md#a-password-for-a-folder-and-blocked-addresses) | Website, Protection | Everyone | On |
| **Blocked addresses.** † Visitors from an address or a network are refused. [Guide](installation.md#a-password-for-a-folder-and-blocked-addresses) | Website, Protection | Everyone | On |
| **Activity.** Who changed what, on which website, and how it ended; and who signed in, when and from where. It also lists the recovery checkpoints made with `panelctl trail`: copies of files before a change. | Activity | Admin | On |
| **One customer's activity.** The changes and sign-ins of one customer and its people, and what others changed on its logins and websites. | Customers, the customer's username, **All activity** | Admin | On |

Each website runs as its own Linux user and cannot read another's files. [Architecture](architecture.md) says how the parts are kept apart.

## Moving websites here

All of it starts at Websites, **Move a website here**, and is the admin's. The old website keeps running, the panel names what cannot move before it copies, and visitors stay on the old server until you change the DNS. [How a move works](migration-design.md)

| Feature | Turn it on |
| --- | --- |
| **From a cPanel server**, with its WHM login or over SSH: one website, or several as a list that is copied one at a time. | On |
| **From a backup file** of cPanel, DirectAdmin, CyberPanel or Plesk. | On |
| **From another Linux server** over SSH, with Apache, nginx or OpenLiteSpeed. | On |
| **Compare before the switch.** The copy is compared with the old website, and you can look at it before visitors do. | On |
| **Email from cPanel** comes along afterwards: mailboxes, passwords, old mail and forwarders. | `--email` |

Every saved run of a move was against a stand-in for the old server, never against a real cPanel, Plesk, DirectAdmin or CyberPanel server.

## Customers, resellers and plans

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Customers.** A login with a name and an email address, for 1 to 64 websites. The customer chooses its password through a setup link, which you copy or the panel emails. | Customers, **New customer** | Admin; a reseller for its own | On. Sending needs [outgoing email](#alerts-notices-and-the-status-page) |
| **A page for one customer.** Its details, sign-in, when it last signed in, websites with state, plan and disk, people, its last ten changes and, for a reseller, its customers, with every action of its row. | Customers, the customer's username | Admin | On |
| **View as customer.** See the panel as one customer does, and go back with one press. | Customers, the row's menu | Admin | On |
| **Suspend, resume or close a customer.** All its websites at once, with a reason. Closing asks for each website whether to keep or delete it. | Customers, the row's menu | Admin | On |
| **People who can sign in.** A customer gives up to 10 people, such as a web designer, a login of their own for the same websites. | Account | Customer | On |
| **Resellers.** A customer with up to 100 customers of its own, each for some of its websites. | Customers | The admin makes one; then the reseller | On |
| **A reseller makes websites**, up to a number and on the plans the admin chose. | Websites, **New website** | Reseller | Customers, the reseller's row |
| **Plans.** Limits under a name such as Starter, for as many websites as you like. A changed limit reaches websites when you press **Apply**. | Customers, **Plans** | Admin | On |
| **What its customers can use.** A plan can leave out tools, such as Email or Cron jobs. | The plan's form | Admin | On |
| **How many its customers can have on a website**: mailboxes, databases and extra domains. An empty field is no limit. | The plan's form | Admin | On |
| **Traffic a month** that a plan is meant for. Alerts tell at 80% and when it is used up. Nothing is cut off. | The plan's form | Admin | On |
| **Your business.** Your name and how to reach you. Customers read it where only you can help. | Settings, **Your business** | Admin | Fill it in |
| **Your own brand.** † Your name, logo, support link and colour in place of Sifruno, for customers and on the sign-in page. A reseller's own brand is for its customers only. | Settings, **Brand customers see**; for a reseller, Account | Admin, reseller | Fill it in |
| **Ask your host.** A customer asks for more disk space, mailboxes, another PHP version or something else for one of its websites, and reads the answer there. The admin has every open request on one page, and an email for a new one while alerts by email are on; the customer can get an email that there is an answer. † A reseller's customers ask their reseller, which answers them on a Requests page of its own. [Guide](installation.md#what-customers-ask-you-for) | Website, Overview, **Ask your host**; **Requests** of the admin or the reseller | Customer, reseller; the admin answers, and a reseller its own customers | On |

## Alerts, notices and the status page

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Alerts.** A full disk, a failed backup, a certificate about to end, or a stopped web, database, DNS or mail server. | Home; by email or webhook from Settings, **Alerts** | Admin | On Home it is on. Email and webhook: fill them in |
| **Your own limits for alerts.** From which percent a disk, a website's disk space or its traffic needs attention. | Settings, **Alerts**, **Change limits** | Admin | On, at 85%, 80% and 80% |
| **Outgoing email** through an SMTP account of yours, for alerts, setup links and the emails below. | Settings, **Alerts** | Admin | Fill it in |
| **Emails to customers about disk space**, at 80% and when the website is full. | Settings, **Alerts** | Admin | Turn it on there; needs outgoing email |
| **Emails to customers about failed cron jobs.** One email for a website naming the jobs that began to fail, with schedule, time and exit code, never command or output; at most one a day. [Guide](installation.md#how-a-websites-cron-jobs-went) | Settings, **Alerts** | Admin | Turn it on there; needs outgoing email |
| **Tell other programs.** Your billing, chat or automation program gets a signed message when a website is created, suspended, resumed, deleted or gets another plan, when a customer is added, turned off or on, or removed, and when a backup or restore fails or a restore finishes. Up to 5 addresses. [Guide](installation.md#tell-other-programs-what-happened) | Settings, **Tell other programs** | Admin | Add a program there |
| **Notice to customers.** A message that every customer reads in its panel, until a time you choose. | Settings, **Notice to customers** | Admin | Write one |
| **Status page.** Anyone can see, without signing in, whether websites, email, databases, DNS and the panel work now, and what you write about a problem or planned maintenance. [Guide](installation.md#the-status-page) | Settings, **Status page**; visitors open `/status` | Admin | Turn it on there |

## The server

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Home.** What needs attention, and the first steps on a new server. | Home | Admin | On |
| **Health.** CPU, memory, disks, network, and whether each service runs. | Server, Health | Admin | On |
| **Restart a service**, such as the web server or the database server. | Server, Health | Admin | On |
| **Server logs.** The last lines of each service, with a search. | Server, Health, **Logs** | Admin | On |
| **Hosting accounts.** The Linux accounts behind the websites, and ones without a website. | More, Hosting accounts | Admin | On |
| **Static sites (old)** and their backups, from the first releases. Make new websites under Websites. | More | Admin | On |

## Several servers

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **See your other Sifruno servers**: whether each answers, its disk and memory, and its websites. [Guide](installation.md#see-your-other-servers) | Servers; the first one from Settings, **Other settings** | Admin | Add a server, with a **Look only** token made there |
| **Manage websites there.** † Suspend, resume, and make a WordPress website. What each server runs is shown too. Deleting stays with that server's own panel. [Guide](installation.md#manage-websites-on-another-server) | Servers | Admin | Add a second token, **Websites only**, for that server |

## AI

Nothing here is on until an admin turns it on, and nothing here is for customers or resellers.

| Feature | Where | Turn it on |
| --- | --- | --- |
| **AI help.** Explains a website's error log, and can suggest a PHP setting or version. You read what is sent before it goes, and you make the change. [Guide](installation.md#ai-help) | Website, Logs | Settings, **AI help**: choose a service and give its key |
| **Let AI help raise PHP limits by itself.** For one website, up to a ceiling you set. Error lines are then sent without anyone reading them first. [Guide](installation.md#let-ai-help-raise-php-limits-by-itself) | Website, Settings, **PHP settings** | There, after AI help is on |
| **AI assistants.** An assistant that speaks MCP connects with an API token and asks about the websites and the server. It only reads. [Guide](installation.md#connect-an-ai-assistant) | Settings, **AI assistants** | There, then make a token |

Settings also has **AI spending**. It counts only paid work that somebody recorded with `panelctl budget`, not AI help: set a limit for AI help with the service itself.

AI help was run with stand-ins for the AI service, not yet with a real one.

## API, billing and command line

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **API tokens** for other programs, for up to a year, with one of four kinds of access: **Websites only**, **Websites and client sign-in**, **Look only** or **Full admin access**. | Security, API tokens | Admin | Make one |
| **The panel's API.** Most of what the panel does, a program can do with a token. Its description is at `/openapi.json`, for a signed-in admin. | | Admin | On |
| **WHMCS module.** Creates, suspends, resumes, changes and deletes websites for orders, signs clients in, and reads disk and traffic use. [Guide](../integrations/whmcs/README.md) | In WHMCS | Admin | Install the module there |
| **FOSSBilling server manager.** Creates, suspends, resumes, changes and deletes websites for orders, and signs clients in. [Guide](../integrations/fossbilling/README.md) | In FOSSBilling | Admin | Install it there |
| **WHM-compatible API** for older programs that talk to cPanel's WHM. It gets fixes only. [Guide](installation.md#the-whm-compatible-api) | | Admin | Make a token with `panelctl whm-token create` |
| **`panelctl`.** Websites and customers from the command line, and a way back in for an admin who lost the sign-in. [Websites](installation.md#websites-from-the-command-line), [customers](installation.md#customers-from-the-command-line). `panelctl --help` lists the rest, such as `htaccess scan`, which says what a website's `.htaccess` files need, and `migrate verify`, which compares an old and a new website. | On the server | Root | On |

Neither billing module has run inside a real WHMCS or FOSSBilling yet; each was run against the real panel with a stand-in for the billing program.

## Signing in

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Password and authenticator app**, or a **passkey**. | Account | Everyone | On. A passkey: add it on that page |
| **Where you are signed in.** See your sessions, and sign one out. | Account | Everyone | On |
| **Several admins**, up to 16, each with a login of its own. | Security, Admins | Admin | Add one |
| **An admin who lost the sign-in** gets a new setup link from another admin, or from the server's command line: `panelctl admin reset`. | Security, Admins | Admin | On |
| **A customer who forgot the password** gets a link by email and chooses a new one, with a code from its authenticator app. [Guide](installation.md#when-a-customer-forgot-the-password) | The sign-in page, **Forgot your password?** | Customers with an email address | Settings, **Alerts**; needs outgoing email and a panel address |

Who lost the phone with the authenticator app asks its host for a new setup link.

## Look and language

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Search.** Finds pages, websites, customers, tools and settings by name, also by other words for them, such as "ssl" or "ftp". | Ctrl+K, or the field at the top | Everyone | On |
| **Light and dark theme.** | The sun or moon button at the foot of the menu | Everyone | On |
| **Language.** Roman Urdu, Hindi and Arabic † beside English. Arabic is laid out from right to left. The sign-in screen, the menus, a customer's Home and the Websites list are translated, and a few newer parts; the other pages are in English. [What is translated](translations.md#what-is-translated) | Account | Everyone | Choose it there |
| **On a phone.** The panel fits a narrow screen. | | Everyone | On |

## Install, update and remove

| Feature | Where | Who | Turn it on |
| --- | --- | --- | --- |
| **Install with one command** on a fresh AlmaLinux 9 server. `--dry-run` shows the plan and changes nothing. [Guide](installation.md#install-with-one-command) | On the server | Root | |
| **The panel at its own name** over HTTPS, with a certificate it renews. [Guide](installation.md#first-run) | Settings, **Panel address**, shows it | Root changes it | `--panel-host` and `--acme-email` |
| **Update from the panel.** Websites keep running, and a release that does not work is taken back by itself. [Guide](installation.md#update-sifruno) | Updates | Admin | On |
| **Go back** to one of the last three releases on this server. [Guide](installation.md#go-back-to-the-previous-release) | On the server: `sifruno-rollback` | Root | On |
| **Rebuild on a new server** after losing one. [Guide](installation.md#rebuild-on-a-new-server) | On the new server | Root and admin | Needs [backups](#backups) |
| **Take the panel off and keep the websites.** † [Guide](installation.md#uninstall-sifruno-and-keep-the-data) | On the server: `sifruno-uninstall` | Root | On |

## What Sifruno does not do

So that nobody looks for it:

- Back up mailboxes or DNS zones to the storage server.
- Use S3 as backup storage. It is a server of yours, reached over SSH.
- Let a customer change the PHP version by itself.
- Let anyone sign in, or replace a lost authenticator app, from an email alone.
- Take a password for SFTP.
- Run on another system than AlmaLinux 9 on x86_64.

[Workflows](ux-workflows.md#still-open) lists what is still open in the panel, and the [roadmap](roadmap.md) what is planned.
