# Workflows for the two roles: Admin and Customer

Proposed on 2026-12-08 and mostly built since; checked against the code on 2026-12-30. This is about what each role can do, in what order, and in which words. It is not a visual redesign: the design system stays as [DESIGN.md](../DESIGN.md) and [design-system.md](design-system.md) describe it.

Sifruno has two roles. The **Admin** runs the server, as a WHM user does. The **Customer** has websites on it, as a cPanel user does. A **Reseller** is a Customer with customers of its own, and a **Person** signs in beside the Customer that added them ([GLOSSARY.md](../GLOSSARY.md)). Three audits read every job each role does today, compared it with cPanel/WHM's public documentation and with Plesk, DirectAdmin, HestiaCP, CloudPanel, CyberPanel and Enhance, and proposed changes:

- [ux-workflows/admin.md](ux-workflows/admin.md): 18 Admin jobs, 14 gaps, 25 naming fixes, 19 proposals;
- [ux-workflows/customer.md](ux-workflows/customer.md): 19 Customer jobs, 17 gaps, 19 proposals;
- [ux-workflows/model.md](ux-workflows/model.md): the records behind both roles, the words, and seven flows that cross the roles.

The audits were made by reading the code at `195ae50` and public documentation. Each keeps its findings as written, with a table at its top that says what became of them.

## Still open

1. **A website can sit on several customer logins, or on none.** The panel shows whose it is and the Admin changes it, but no single Customer owns it, so nothing says who pays when two logins have it.
2. **No page for one Customer.** What an Admin does for a Customer is in its row on Customers and in dialogs. There is no page with its details, websites, sign-in and activity together.
3. **The panel's name and certificate are shown, not changed, in Settings.** Changing them means running the installer again as root; the page gives the command.
4. **A Customer cannot ask for more** disk, a mailbox allowance or a PHP version from inside the panel. It reads who its host is and how to reach them.
5. **A Customer cannot get back in by itself.** Who loses the password or phone asks the host for a new setup link.
6. **A Customer cannot update WordPress from the panel.** "Check for updates" and "Update all" are the Admin's; WordPress's own admin pages still do it.
7. **Nobody hears of a failed cron job.** Alerts watch the server's own programs, among them the web, database, DNS and mail server, not what a website runs. Logs show their last lines without statistics.
8. **SFTP takes keys only**, no password.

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
| Limits were a dead end | Disk, processes, memory, CPU and disk speed on a website's Settings tab, or a named plan | `web/src/websites/LimitsSection.tsx`, `web/src/Plans.tsx`; [limits](proofs/ux-admin-jobs/u01-site-limits), [plans](proofs/README.md#plans-for-websites-on-the-dev-vm) |
| The host had no name | The Admin sets a name and contact in Settings, and customers read it | `web/src/shell/HostContact.tsx`; [proof](proofs/ux-daily-tools/u03-your-host) |
| Nothing was ever sent | Alerts by webhook or email, and setup links by email, through an SMTP account of the Admin's | `internal/alerts`, `internal/outmail`; [webhook](proofs/ux-alerts/u01-alerts), [email](proofs/README.md#alerts-and-setup-links-by-email-on-the-dev-vm) |
| Activity listed file checkpoints | Who changed what, on which website, and how it ended, with a tab for sign-ins | `internal/activitylog`; [proof](proofs/ux-activity/u03-activity-log) |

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
- A change to a plan reaches a website only when an Admin applies it.

The audits proposed one owner for each website. That is not built: see "Still open".

A Reseller that an Admin lets make websites, up to a number in all and on the Plans the Admin chose for it, has New website: for itself or for one of its customers. A Reseller that suspends, deletes or moves websites, changes their Plan, or shows its own name to its customers would need the maintainer's decision first. [The roadmap](roadmap.md) keeps track.

## The Admin's menu and jobs

```
Home
Websites and customers
  Websites    New website, Move a website here
  Files
  Customers   Plans
Server
  Backups
  Health
  Servers     your other Sifruno servers; in the menu once there is one, before that from Settings
This panel
  Security    Admins, API tokens
  Settings    your business, the panel's address, alerts, what customers may change, terminals, AI help
  Updates
  Activity
More          Hosting accounts, Static sites (old), Static site backups (old)
Account       at the foot
```

| Job | How it is done today |
|---|---|
| New customer | Customers > New customer: who, their websites, or **New website** and then the login, then the setup link with **Copy message**, or sent by email |
| Whose website is this | The Customer column and filter on Websites, and the website's page |
| Suspend for non-payment | Customers > the row's menu: suspend the websites, with a reason. The customer still signs in and reads it |
| Give more disk or memory | The website's Settings, Plan and limits: **Disk limit**, **Limits**, or another **Plan** |
| Help a customer | View as customer, from Customers or the website's page |
| Close a customer | Customers > the row's menu > Close customer: keep or delete each website, a last backup, one typed confirmation, the login last |
| Install Joomla or Nextcloud | New website > **Another app** |
| Run an app in Node.js, Python or another language | A PHP website's **App in a container**: name its image. The server needs `install.sh --containers` first |
| Look around as the website's own user | The website's **Terminal** tab, once **Terminals on websites** is on in Settings |
| Find out why a website fails | The website's Logs, and **AI help** there once it is on in Settings: the Admin reads what is sent before it goes |
| Keep DNS on two machines | `install.sh --dns-second` on the other machine; Server > Health shows the second name server, and an alert says when it falls behind |
| See every server at once | Servers: whether each answers, its disk and memory, and its websites. It changes nothing there |
| Move several websites | Move a website here: tick them on the old server's list; one copy runs at a time |
| Know something broke | Home, and alerts by email or webhook |
| Who did that | Activity |

## The Customer's menu and jobs

```
Home        what needs your attention, your websites, your tools, your host
Websites    the list; each opens the website's page
Files       the file manager of the only website, or the last one used
Email       mailboxes, forwarders, the catch-all and webmail, where the server hosts email; where it does not, who to ask
Customers   only for a Reseller
Account     password, authenticator app, passkeys, sessions, people who can sign in
```

A website's page has its tabs for the rest: Domains and SSL (with the DNS records, when the zone is here), Files (with SFTP and deploy from Git), Databases, Backups with a restore, Cron jobs, Logs, and Settings with PHP as far as the host allows. There is no Terminal tab and no AI help for a Customer. Where the website runs an app in a container, the Customer sees whether it runs and its last lines; the Admin sets it up.

Principles:

- The customer sees its own websites, never the server.
- Every place where only the Admin can act says so in one phrase, **your host**, and never names a screen the customer cannot open.
- One website gets the shortest path. Several get an overview first, and a switcher.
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
4. Whether a Reseller may show its own name to its customers.

## How this page is kept

It says what the panel does today, so it changes in the pull request that changes a menu or a job. The audits are dated and keep their findings. The line numbers in them are of `195ae50` and do not match today's files.
