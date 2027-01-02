# Workflows for the two roles: Admin and Customer

Proposed on 2026-12-08 and mostly built since; checked against the code of release 0.9.8 on 2027-01-02. This is about what each role can do, in what order, and in which words. For a list of every feature with who can use it and how to turn it on, read [Features](features.md). It is not a visual redesign: the design system stays as [DESIGN.md](../DESIGN.md) and [design-system.md](design-system.md) describe it.

Sifruno has two roles. The **Admin** runs the server, as a WHM user does. The **Customer** has websites on it, as a cPanel user does. A **Reseller** is a Customer with customers of its own, and a **Person** signs in beside the Customer that added them ([GLOSSARY.md](../GLOSSARY.md)). Three audits read every job each role does today, compared it with cPanel/WHM's public documentation and with Plesk, DirectAdmin, HestiaCP, CloudPanel, CyberPanel and Enhance, and proposed changes:

- [ux-workflows/admin.md](ux-workflows/admin.md): 18 Admin jobs, 14 gaps, 25 naming fixes, 19 proposals;
- [ux-workflows/customer.md](ux-workflows/customer.md): 19 Customer jobs, 17 gaps, 19 proposals;
- [ux-workflows/model.md](ux-workflows/model.md): the records behind both roles, the words, and seven flows that cross the roles.

The audits were made by reading the code at `195ae50` and public documentation. Each keeps its findings as written, with a table at its top that says what became of them.

## Still open

1. **A website can sit on several customer logins, or on none.** The panel shows whose it is and the Admin changes it, but no single Customer owns it, so nothing says who pays when two logins have it.
2. **The panel's name and certificate are shown, not changed, in Settings.** Changing them means running the installer again as root; the page gives the command.
3. **Who loses the phone cannot get back in alone.** A Customer with an email address chooses a new password from an emailed link where the Admin turned that on, but it needs the authenticator app; without it, the host makes a new setup link.
4. **SFTP takes keys only**, no password.

## Fixed since

The audits' ten problems, and where each was fixed. The proofs are pictures and transcripts of a browser run, most of them with a stand-in for the server.

| Was wrong on 2026-12-08 | Now | Where |
| --- | --- | --- |
| A customer had no Home of its own | Its Home shows what needs attention, its websites, its tools and who its host is | `web/src/shell/CustomerHome.tsx`; [proof](proofs/ux-flows-a/u01-customer-home) |
| A customer was sent to screens it cannot open | A page asks the server's own table what this login may do, and hides the rest; a step only the host can do names the host | `web/src/lib/customer-routes.json`, `web/src/lib/your-host.ts`; [proof](proofs/ux-flows-a/u03-website-page) |
| No screen said whose website it is; no search | Websites has a search, a filter and a Customer column; a website's page names its customers and changes them | `web/src/WebsitesPage.tsx`, `web/src/websites/ChangeCustomersDialog.tsx`; [proof](proofs/ux-flows-a/u02-admin-lists) |
| No "New customer" job | One flow: who, which websites or a new one, then the setup link, to copy or to send by email | `web/src/Customers.tsx`; [proof](proofs/ux-admin-jobs/u02-new-customer) |
| A customer was only a username | A name and an email address, kept by the Admin | `web/src/lib/customers-api.ts`; [proof](proofs/ux-own-account) |
| Suspending was split, without a reason | Suspend or resume all of a customer's websites with one reason, which the customer reads | `web/src/customers/CustomerWebsites.tsx`, `internal/suspendnote`; [proof](proofs/ux-customer-jobs/u02-customer-websites) |
| Limits were a dead end | Disk, processes, memory, CPU and disk speed on a website's Settings page, or a named plan | `web/src/websites/LimitsSection.tsx`, `web/src/Plans.tsx`; [limits](proofs/ux-admin-jobs/u01-site-limits), [plans](proofs/README.md#plans-for-websites-on-the-dev-vm) |
| The host had no name | The Admin sets a name and contact in Settings, and customers read it | `web/src/shell/HostContact.tsx`; [proof](proofs/ux-daily-tools/u03-your-host) |
| Nothing was ever sent | Alerts by webhook or email, and setup links by email, through an SMTP account of the Admin's | `internal/alerts`, `internal/outmail`; [webhook](proofs/ux-alerts/u01-alerts), [email](proofs/README.md#alerts-and-setup-links-by-email-on-the-dev-vm) |
| Activity listed file checkpoints | Who changed what, on which website, and how it ended, with a tab for sign-ins | `internal/activitylog`; [proof](proofs/ux-activity/u03-activity-log) |

Fixed since those ten: a customer could only read how to reach its host, and now asks for more from its website's Overview (`web/src/websites/AskHost.tsx`, `web/src/customers/RequestsPage.tsx`, `internal/customerrequests`).

## The model

```
Admin (up to 16)
  Customer login    name, email, on or off, 1 to 64 websites
    People          up to 10, each with a login of their own, the same websites
    Customers       only for a Reseller: up to 100 logins, each for some of its websites
  Website           on no login, on one, or on several
    Hosting account 1:1; limits and disk space, its own or from a plan
```

- Who has a website is kept by the panel, on the login. The broker's record does not know customers.
- Suspending a customer suspends its websites one by one, each with the reason; the sign-in stays on, so that the customer can read it. Turning the sign-in off is a control of its own.
- A change to a plan's limits reaches a website only when an Admin applies it. What the plan lets customers use counts at once, for every website on it: it is the panel's own rule and changes nothing on the server.

The audits proposed one owner for each website. That is not built: see "Still open".

A Reseller that an Admin lets make websites, up to a number in all and on the Plans the Admin chose for it, has New website: for itself or for one of its customers. Its customers see its own name and logo once it sets them on Account. A Reseller that suspends, deletes or moves websites, or changes their Plan would need the maintainer's decision first. [The roadmap](roadmap.md) keeps track.

## Two panels

What an Admin does for the whole server and what is done on one Website are in two places, so neither menu is long and nobody has to guess whose thing a page shows:

- **The server panel**, with the dark menu, is the Admin's: the list of Websites, the Customers, and everything about the Server and the Panel. It changes no website's files, databases or email.
- **A website panel**, with the light menu, is one Website's: its files, databases, domains, email and the rest. Its first page, Overview, lists every tool under its own heading, and its menu has the pages. The Admin and the Customer open the same panel; each sees only the tools they may use.

The address decides which one is shown: everything under `/websites/sites/ID` is that website's panel. The Admin goes there with **Open panel** in the list of Websites, and back with **Back to the server panel** at the top of the menu. The website's name there is also the switch to another one.

A Customer with one website is always in its panel, from signing in on. One with several starts at Home, which lists them with what needs attention.

## The Admin's menu and jobs

```
Home
Websites and customers
  Websites    New website, Move a website here; Open panel on each
  Customers   Plans
  Requests    what customers asked for, with the number of open ones
Server
  Backups
  DNS
  Certificates
  Mail queue
  Health      its tabs: Server health, Storage, Network, Logs
  Servers     your other Sifruno servers: what each runs, and with a second token suspend, resume
              and make websites there; in the menu once there is one, before that from Settings
This panel
  Security    how safe this server is, sessions, the web application firewall, malware scanning;
              Admins, API tokens, Firewall
  Settings    your business, the brand customers see, the notice to customers, the status page, alerts,
              which other programs are told, AI help, AI assistants, what customers may change, terminals, the panel's address, AI spending
  Updates
  Activity
More          Hosting accounts, Static sites (old), Static site backups (old)
Account       at the foot
```

| Job | How it is done today |
|---|---|
| New customer | Customers > New customer: who, their websites, or **New website** and then the login, then the setup link with **Copy message**, or sent by email |
| One customer at a glance | Customers > the customer's username: details, last sign-in, websites, people, reseller, recent activity, with the row's actions |
| Whose website is this | The Customer column and filter on Websites, and the website's page |
| Suspend for non-payment | Customers > the row's menu: suspend the websites, with a reason. The customer still signs in and reads it |
| Answer what a customer asks for | **Requests**: the open ones are on top, each with a link to where it is changed. Make the change there, then **Answer**: done or declined, with a note the customer reads and, if you like, an email that there is an answer |
| Give more disk or memory | The website's Settings, Plan and limits: **Disk limit**, **Limits**, or another **Plan** |
| See whether a website's cron jobs work | The website's **Cron jobs**: when each last ran, whether it worked, and the last lines of one that failed. The Overview names a job whose last run failed |
| Try a cron job without waiting for its time | The website's **Cron jobs**: **Run now** on the job. The page says that it runs, and then how it went |
| Work on a website's files, databases, domains or email | Websites > **Open panel** |
| Get back a file deleted by mistake | The website's Files, **Trash**: **Put back**, for 30 days. It replaces nothing: rename or move what is there now first |
| Get into a website's WordPress | **WordPress admin**, beside the website's name or in its row's menu: wp-admin opens in a new tab, signed in. With several administrators the panel asks which one |
| Help a customer | View as customer, from Customers or the website's panel; **Back to admin view** returns to where it began |
| Close a customer | Customers > the row's menu > Close customer: keep or delete each website, a last backup, one typed confirmation, the login last |
| Install Joomla or Nextcloud | New website > **Another app** |
| Run an app in Node.js, Python or another language | A PHP website's **App in a container**: name its image. The server needs `install.sh --containers` first |
| Look around as the website's own user | The website's **Terminal** page, once **Terminals on websites** is on in Settings |
| Find out why a website fails | The website's Logs, and **AI help** there once it is on in Settings: the Admin reads what is sent before it goes |
| See or find a domain's DNS records | Server > DNS: every website's zone, with a search; the row opens its records |
| See which websites have no certificate, or one that ends soon | Server > Certificates: they come first, with the reason; the row opens the page where it is put right |
| Keep DNS on two machines | `install.sh --dns-second` on the other machine; Server > Health shows the second name server, and an alert says when it falls behind |
| See every server at once | Servers: whether each answers, its disk and memory, what it runs, and its websites |
| Suspend, resume or make a website on another server | Servers, once that server has a second token, **Websites only**. Deleting stays with that server's own panel |
| Find out why mail does not leave, or which mailbox sends spam | Server > Mail queue: who sends most is at the top. **Try now** or remove messages there, and give the mailbox a new password on the website's Email |
| Restart the web server or the mail server, or read its log | Server > Health: the menu beside the service, and the **Logs** tab |
| See what makes this server safer | Security: the score, and the checks that need work first. Each opens the page that puts it right |
| Keep out who guesses passwords | Security > **Firewall**: turn the firewall on, then sign-in blocking. **Unblock** lets an address in again |
| Look for attacks in visitors' requests | Security, **Web application firewall**: **Detect only** first, then **Block**. The server needs `install.sh --waf` first |
| Scan every website for malware each week | Security, **Malware scanning**: **Install ClamAV**, then the weekly scan |
| Try a change to a WordPress website first | The website's Overview, **Test copy** |
| Put that change live over the website | The copy's or the website's Overview, **Put this copy live**. Needs backup storage |
| Show a change in Git before it goes live | The website's Files, **Deploy from Git**: **Previews of pull requests** |
| Let an AI assistant read about the websites | Settings, **AI assistants**: turn it on, then make an API token for it |
| Leave a tool out for some customers, such as Email or Cron jobs | Customers, Plans: the plan's form, **What its customers can use** |
| Say how many mailboxes, databases and extra domains a customer can have on a website | Customers, Plans: the plan's form, **How many its customers can have on a website** |
| Know which websites serve more than their plan is meant for | Customers, Plans: the plan's form, **Traffic a month, in GB**. Alerts tell at 80% and when it is used up; nothing is cut off |
| Be told earlier, or less often, about disk space and traffic | Settings, **Alerts**, **What is checked**, **Change limits**: a percent for the server's disk, a website's disk space and its traffic. What customers are told stays at 80% |
| Suspend, resume or change the plan or PHP version of several websites | Websites: tick them, then the bar under the list. Each is changed by itself and says how it went |
| Find the websites that are nearly full | Websites, in the order **Closest to its disk limit** |
| Tell a customer before its website is full | Settings, **Alerts**, **Emails to customers about disk space**: turn it on once. The panel emails each customer at 80% and when it is full |
| Tell a customer that a cron job of its website failed | Settings, **Alerts**, **Emails to customers about failed cron jobs**: turn it on once. The panel emails the schedule, the time and the exit code, and the customer reads what it printed on the website's Cron jobs page |
| Find the websites that serve the most | Websites, in the order **Most traffic this month**: each row then says its traffic |
| Make the mailboxes of a whole office | The website's Email > **Make several**: a name a line, or a CSV file with name, password and size in MB. The panel makes the passwords that are left out and shows them once |
| Find the websites on an old PHP version | Websites, in the order **Oldest PHP version**: tick them there and choose **Change PHP version**. Each list of versions marks those that get no more security fixes, and so do the Overview and Settings of a website that runs one |
| Give the list to someone | Websites > **Download this list (CSV)**. It has the admins' notes too |
| Write down something about a website for the other admins | Websites > the row's menu > **Add a note**, or the website's Settings. The list's search finds it. No customer or reseller sees it |
| Show customers your own name and logo | Settings, **Brand customers see**: a name, a PNG or WebP logo, where they get help and an accent colour. Customers and the sign-in page show it; admins keep Sifruno. A reseller sets its own on Account, for its customers only. **Remove the brand** brings back the usual one |
| Tell every customer something, such as planned maintenance | Settings, **Notice to customers**. They read it in their own panels until the time you choose, or until you take it down |
| Let customers see whether the server works, and why not | Settings, **Status page**: turn it on, and give customers its address. Write a problem or planned maintenance there, add updates, and close it when it is over |
| Move several websites | Move a website here: tick them on the old server's list; one copy runs at a time |
| Know something broke | Home, and alerts by email or webhook |
| Have a billing, chat or automation program know what happened | Settings, **Tell other programs**: **Add a program**, its address, and what it is told of; put the secret into it, then **Send a test** |
| Who did that | Activity |
| What one customer did, and what was done for it | Customers > the customer's username > **Recent activity**, then **All activity** for the rest |

## The Customer's menu and jobs

A website's panel:

```
Overview          what needs attention, every tool, use of disk and traffic now and over time, CPU and memory,
                  Ask your host
Files             the file manager, SFTP access, deploy from Git, previews of pull requests
Databases         databases, their users, phpMyAdmin
Domains and SSL   domains, redirects, the certificate or one of your own, and the DNS records when the zone is here
Protection        folders with a password, blocked addresses, the malware scan, the web application firewall
Email             mailboxes, forwarders, the catch-all, mail health and webmail, where the server hosts email; where it does not, who to ask
Backups           what is kept, and a restore
Cron jobs         the jobs, when each last ran and how it ended
Logs
Settings          PHP, as far as the host allows
Account           at the foot: password, authenticator app, passkeys, sessions, people who can sign in
```

Above it, for a Customer with several websites and for a Reseller:

```
Home        what needs your attention, your websites, your host
Websites    the list; each opens its panel
Customers   only for a Reseller
Requests    only for a Reseller: what its customers asked for
Account     at the foot
```

Beside the website's name, **Visit website** and, for WordPress, **WordPress admin**: one press opens wp-admin in a new tab, signed in. Where the plan leaves that out, it opens WordPress's own sign-in page.

A Customer who deleted a file by mistake opens **Files**, **Trash**, and **Put back**. What was deleted stays there for 30 days and counts against the website's disk space; **Delete for good** and **Empty trash** free it.

To update WordPress, its plugins and its themes, the Customer opens **Overview**, **WordPress updates**: **Check for updates**, then **Update all**. A backup is made first. The page can be reloaded while the update runs: it follows it again, and shows the result for an hour after it ended. If the home page stops answering afterwards, the page says so and names the way back: that backup on **Backups**, or the host where the plan leaves Backups out. A plan can leave the updates out too.

To get more disk space, more mailboxes, another PHP version or something else, the Customer opens **Overview**, **Ask your host**, and **Write a request**. The answer comes to the same place. It can withdraw a request that waits. The request goes to its host: the Admin, or for a Reseller's customer the Reseller, which answers on its own **Requests**.

There is no Terminal page and no AI help for a Customer. Where the website runs an app in a container, the Customer sees whether it runs and its last lines; the Admin sets it up.

Principles:

- The customer sees its own websites, never the server.
- Every place where only the Admin can act says so in one phrase, **your host**, and never names a screen the customer cannot open.
- One website gets the shortest path: its panel, with nothing above it. Several get an overview first, and a switcher.
- Usage and limits are shown in plain words, with a warning from 80%.

## Words

One term the audits added, **Your host**: what the panel calls the Admin's side when it speaks to a Customer. It took the place of "whoever runs this server", "whoever gave you this login" and "your hosting provider".

The other words they found (such as "site" for Website, "scheduled jobs" for Cron job, "account service", "broker" and "restic" in sentences a person reads first) are corrected, and `web/src/lib/panel-words.test.mjs` fails when one comes back. [GLOSSARY.md](../GLOSSARY.md) is the list.

## Decisions for the maintainer

Of the eight the audits asked for, these are decided and built: outgoing email and alerts, Activity, a second Admin and Admin recovery, WHMCS sign-in and plans, a customer's own restore, PHP settings, named plans, several logins for one Customer, and a first part of Resellers.

Still to decide:

1. Changing the panel's address and certificate in Settings, in place of running the installer again.
2. One owner for each website, and what happens to a website that two logins have today.
3. Whether a Customer may change its website's PHP version, or add a website by itself. Both are the Admin's now.

## How this page is kept

It says what the panel does today, so it changes in the pull request that changes a menu or a job. The audits are dated and keep their findings. The line numbers in them are of `195ae50` and do not match today's files.
