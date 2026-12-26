# Workflows for the two roles: Admin and Customer

Status: proposal, 2026-12-08. This is about what each role can do, in what order, and in which words. It is not a visual redesign: the design system stays as `DESIGN.md` and `docs/design-system.md` describe it.

Sifruno has two roles. The **Admin** runs the server, as a WHM user does. The **Customer** owns websites on it, as a cPanel user does. Three audits read every job each role does today, compared it with cPanel/WHM's public documentation and with Plesk, DirectAdmin, HestiaCP, CloudPanel, CyberPanel and Enhance, and proposed changes:

- [ux-workflows/admin.md](ux-workflows/admin.md): 18 Admin jobs, 14 gaps, 25 naming fixes, 19 proposals;
- [ux-workflows/customer.md](ux-workflows/customer.md): 19 Customer jobs, 17 gaps, 19 proposals;
- [ux-workflows/model.md](ux-workflows/model.md): the records behind both roles, the words, and seven flows that cross the roles.

The audits were made by reading the code at `195ae50` and public documentation. Nothing in them was run in a browser or on the dev VM, so each finding is a claim until a slice confirms it. "Confirmed so far" below lists what has been checked since.

## What is wrong today, in one page

1. **A customer has no Home of its own.** At "/" a customer gets the Websites list under the heading "Home" (`HomeView` in `web/src/shell/views.tsx` sends a restricted viewer there before `HomeScreen` is asked): no word on what needs its attention, its usage or who to ask. The audit had this as the admin's Home; a browser run in batch ux-flows-a showed the list.
2. **A customer is sent where it cannot go.** "Resume the website in Settings" is said to a customer who has no Settings. Fix links and error next steps point into admin screens. The audit counts at least nine such dead ends.
3. **Nobody owns a website.** A customer login holds a list of websites; a website can sit on several logins or on none. No screen says whose website it is, and the Websites list has no search, no filter and no Customer column.
4. **There is no "New customer" job.** The Admin makes a website, then a login, then pastes a 24-hour link into its own email. WHM, Plesk and DirectAdmin do this on one form.
5. **A customer is only a username.** No name, no email, so the panel cannot say who the customer is or write to them.
6. **Suspending is split.** Turning a login off leaves its websites running; suspending a website leaves the login working; there is no reason field and no "suspend this customer".
7. **Limits are a dead end.** Every new website gets a fixed 1 GiB disk quota. An error says to raise it, and no screen can. Processes, memory and CPU limits change only through an API call.
8. **The host has no name.** Customers read "whoever runs this server", "whoever gave you this login" and "your hosting provider", and have no way to reach that person.
9. **Nothing is ever sent.** No welcome email, no alert for a failed backup or certificate. Home shows a problem only while someone looks at it.
10. **Activity is not an audit log.** It lists file checkpoints, not who suspended or deleted what.

## The model

Today three records face people: the Admin, the Customer login (a username with 1 to 64 website IDs) and the Hosting account (one per website, kept by the broker). None is a customer in the business sense.

Proposed, for Phase 1:

```
Admin
  Customer        name, email, state (active, or suspended with a reason)
    Customer login   one in Phase 1, on the same record as today
    Website 0..n     each website has one Customer, or "No customer" (the admin's own)
      Hosting account 1:1   limits and disk quota, set per website
```

- A website has zero or one Customer. A login sees every website of its Customer.
- Suspending a Customer suspends its websites and remembers which, so Resume undoes exactly that.
- Ownership stays panel-side, in the operator's data. The broker's record does not change.
- Existing installs: each login becomes a Customer with the same username and websites. A website on two logins keeps its access and is flagged for the Admin to choose an owner. Nobody is signed out.

Built in Phase 2: named Plans (Customers, Plans; a plan is put on a website, and a change to a plan reaches a website only when an Admin applies it). Several logins for one Customer (Account, People who can sign in; an Admin does it from Customers): each person has a login of their own and reaches the Customer's websites. Resellers, a first part: an Admin lets a Customer have customers of its own (Customers, Make a reseller), and it gives each a login for some of its own websites on a Customers page of its own. A Reseller an Admin lets make websites, up to a number in all and on the Plans the Admin chose for it, has New website: for itself or for one of its customers.

Later, and it needs the maintainer's decision first: a Reseller that suspends, deletes or moves websites, changes their Plan, or shows its own name to its customers.

## The Admin's menu and jobs

```
Home        what needs attention, and Get started
Websites    search, filter by status and customer, a Customer column
            New website · Move websites here
Customers   name, contact, websites, disk used, sign-in, status
            New customer: who, their website, their access, send
            One customer: Overview · Websites · Sign-in · Activity
Backups     storage, schedule, last result per website, restore test
Server      services, storage, network
Activity    who did what, and when
Security    sessions, API tokens, admins
Settings    panel address and certificates, email and alerts
```

The jobs, as the Admin should be able to do them:

| Job | Today | Proposed |
|---|---|---|
| New customer | Three screens and a pasted link | One flow: who (name, email, sign-in name), their first website or existing ones, then "Their sign-in link" with **Copy message** |
| Whose website is this | Open Customers and read each row | A Customer column and filter on Websites; "Customer: alice · View as customer" on the website's page |
| Suspend for non-payment | About four clicks per website, then "Turn off" the login | **Suspend customer** with a reason; the customer can still sign in to see why, unless "Also block sign-in" is ticked |
| Give more disk or memory | Not possible (disk), or an API call | Website > Settings > **Limits**, each value shown against its use |
| Help a customer | View as customer exists | Keep it; add it to the customer's page and the website's page; return to where it started |
| Close a customer | Remove the login, then delete each website | **Close customer**: keep a final backup or not, choose the websites, remove the sign-in, one typed confirmation |
| Know something broke | Look at Home | Alerts by email for a failed backup, an expiring certificate, a full disk |

## The Customer's menu and jobs

```
Home        your websites, what needs your attention, usage, your host
Websites    the list; each opens the website's page
Files       the file manager of the only website, or the last one used
Databases   the same, for databases and phpMyAdmin
Backups     the same; download, and ask for a restore
Email       an honest page until mailboxes exist
Account     password, authenticator app, passkeys, sessions
```

Principles:

- The customer sees its own websites, never the server.
- Every place where only the Admin can act says so in one phrase, **your host**, and never names a screen the customer cannot open.
- One website gets the shortest path. Several get an overview first, and a switcher.
- Usage and limits are shown in plain words, with a warning from 80%.

## Words

One new glossary term, **Your host**: what the panel calls the Admin's side when it speaks to a Customer. It replaces "whoever runs this server", "whoever gave you this login" and "your hosting provider".

Other fixes the audits list, with file and line: "site" where the glossary says Website; "scheduled jobs" where it says Cron job; "Turn off" beside "Suspend"; "account service", "broker" and "restic" in sentences a person reads first (they belong under Technical details); "operator", "native" and "inventory" on the older screens.

## What to build, in order

Slices that change only the panel's screens, over the API as it is:

| Slice | For | State |
|---|---|---|
| A customer's own Home | Customer | built in batch ux-flows-a |
| Search, filter and a Customer column on Websites; a clearer Customers list; correct suspend wording | Admin | in batch ux-flows-a |
| One website's page: whose it is and View as customer for the Admin; no dead ends, "your host", usage against limits for the Customer | both | in batch ux-flows-a |
| New customer as one flow over the existing calls, with Copy message | Admin | built in batch ux-admin-jobs |
| Files, Databases and Backups open the only or last website; a website switcher | Customer | built in batch ux-daily-tools |
| An honest Email page; the SFTP guide with steps per app. The real SSH port and the host key fingerprint need a server route and are not shown | Customer | built in batch ux-customer-help |
| Delete website: say what remains, offer a final backup | Admin | built in batch ux-customer-jobs |
| Suspend or resume all of one customer's websites with one reason, one request per website over the website's own state route | Admin | built in batch ux-customer-jobs |
| Move several websites from one cPanel server as one guided list, one copy at a time | Admin | built in batch ux-customer-jobs |
| Close customer: keep or delete each website, a last backup, one typed confirmation, the login removed last, over the existing calls | Admin | built in batch ux-customer-help |

Slices that touch sign-in, permissions, credentials or the root broker. Each goes in its own commit marked "needs human review":

| Slice | Why it needs review |
|---|---|
| Name and email on a Customer; one owner per website | changes the data that decides who reaches which website |
| Suspend and Resume a customer, with a reason | a new admin route |
| Limits per website, disk quota included | a new route; a broker change if the quota of an existing account cannot be set today (not verified) |
| "Your host" contact, set by the Admin and readable by its customers | a new route a customer can read; text on the sign-in page |
| A customer's own sessions: list, and sign out the others | sign-in and permissions |
| Setup welcome and "sign in here next time" | the setup page is sign-in code |

## Decisions for the maintainer

These are new features, not fixes to what Phase 1 already promises. Per `AGENTS.md` each starts as an issue and is not built until the maintainer agrees:

1. Outgoing email and alerts (failed backup, certificate, disk), and a welcome email with the setup link.
   Built: an SMTP account under Settings, Alerts, a test message, and alerts by email to up to five addresses. The welcome email is not built.
2. A real Activity: an audit log of admin, customer and API-token actions.
3. The panel address and certificates in Settings, in place of running the installer again.
4. A second Admin, and Admin recovery without moving files on the server. Built: Security › Admins, and `panelctl admin reset`.
5. WHMCS: create the Customer with the website, map a product to limits, single sign-on.
6. Customer self-restore of a file, a folder or a database; extract and compress in Files; PHP settings per website. (Built since: a customer restores its website's files, databases or both, or one file or folder; extract and compress; PHP settings, for the admin and, up to the limits the admin sets, the customer.)
7. Named Plans, several logins per Customer, Resellers (the operator's README places plans and resellers in Phase 2). (Built since: named plans, several logins per Customer, and Resellers that give their own websites to their customers and make new ones on the Plans they may use.)
8. Whether a Customer may change its PHP version or add a website itself. A recorded decision says the PHP version is admin-only.

## Confirmed so far

Checked in the code at `19487b1` on 2026-12-08, by reading, not in a browser:

- `web/src/shell/Home.tsx` and `views.tsx`: a customer at "/" got the Websites list, not the admin's Home (seen in a browser with stand-in API answers in batch ux-flows-a; the audit had said the admin's Home).
- `web/src/SiteFiles.tsx` and `web/src/SiteDomains.tsx`: "Resume the website in Settings to change them." has no role check.
- `web/src/Accounts.tsx`: the suspend dialog says "Running websites, email and databases keep running."; whether that is true is being checked against the broker's README in batch ux-flows-a.
- "whoever runs this server" and its two variants appear in 16 files under `web/src` and `internal`.

Not checked: every other line reference in the three audits, the peers' behaviour beyond the pages the audits cite, and anything on the dev VM.
