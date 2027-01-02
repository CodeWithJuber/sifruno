# Security policy

Sifruno manages a server as root. The panel (`sifruno.service`, running as the
unprivileged `sifpanel` user) asks the root broker (`sifruno-broker.service`,
`hostbroker`) to make every change to the host, through a fixed list of typed
operations over a local Unix socket. A flaw in that boundary can give a website
owner, a panel user or a visitor root on the server or access to another
customer's sites. Please report such flaws privately.

## Report a vulnerability

Use GitHub's private vulnerability reporting: open the repository's
**Security** tab and choose **Report a vulnerability**, or go to
<https://github.com/CodeWithJuber/sifruno/security/advisories/new>. Only the
maintainers can read the report. Do not open a public issue, pull request or
discussion for a vulnerability.

Include what you can of:

- the commit or release you tested, and the operating system;
- the component and the steps to reproduce, with a proof of concept if you
  have one;
- what an attacker gains, and what they need first (an account, a website, a
  network position).

We aim to acknowledge a report within 7 days and to agree a disclosure date
with you. We credit reporters in the advisory unless they ask us not to.

## Supported versions

Sifruno is in Phase 1, and its releases so far are early 0.x versions. Security
fixes go to the `main` branch and reach servers with the next release; only the
latest release is supported. The root broker,
sign-in and permissions code has not yet had an outside review; do not use
Sifruno for paying customers' sites yet.

## In scope

- `hostbroker`, the root broker: any way to run a command, read or write a
  file, or change an account, as root or as another account, outside its typed
  operations; path, symlink and race tricks against account homes, websites,
  backups, restores, file manager actions and migrations.
- The panel and its API (`sifruno`, `internal/api`, `internal/operator`):
  authentication, sessions and cookies, TOTP, passkeys and passwords, the
  access key, setup links, API tokens and their scopes, CSRF, authorization
  between admins, resellers, customers and their people, and anything that
  reaches the broker with arguments it should not accept.
- Configuration Sifruno writes: OpenLiteSpeed virtual hosts, PHP, DNS zones
  and the PowerDNS server, mailboxes and the Stalwart mail server,
  certificates, cron jobs, phpMyAdmin sign-on and database grants, where a
  customer's input could reach another customer or the server.
- DNS zone transfers: with a second name server, a copy of a zone given
  without the transfer key, from the server itself (websites share loopback)
  or from outside, or a way to read that key without being root on either
  server.
- What arrives from outside and is read here: a Git repository, a DNS zone
  file, a cPanel, DirectAdmin, CyberPanel or Plesk backup file, and the answers of an
  old server during a move, or what another panel answers to the Servers page.
- The second token of the Servers page: a way to use it without an admin's own
  session, to send it anywhere but to the address it was saved for, or to have
  this panel send the other one a request that is not on its fixed list.
- AI help. A website's log is written by strangers and reaches a model, so its
  answer is treated as hostile. In scope: an answer that changes anything
  without an admin's press, or gets a change offered or made that is not a
  higher value of a listed PHP limit or another installed PHP version within
  the rules in [AI help](docs/installation.md#ai-help). A log line that
  persuades the model to suggest a change inside those rules is a known limit,
  not a vulnerability: a person still decides.
- AI help that raises PHP limits by itself, where an admin turned that on. In
  scope: anything sent or changed for another website, or while it is off; a
  raise above the admin's ceiling, of a limit the new log lines do not name,
  or more often than [the guide](docs/installation.md#let-ai-help-raise-php-limits-by-itself)
  says; the same change made twice; and anyone but an admin's own sign-in
  turning it on. That a visitor who can write into the log can cause requests
  and raises within those bounds is a known limit, which the guide and the
  switch say.
- AI assistants at `/mcp`. In scope: an assistant that reads what its token may
  not read through the API, or that changes anything; an answer while it is
  off, or to a browser's session or another site's page; and a password, key or
  visitor's address in an error log line that the cleaning should know. That
  text in a log can mislead the assistant's model is a known limit, which the
  guide and the page say.
- Previews of pull requests: a preview for a pull request from a fork; code of
  a pull request that reads the website's files, database or keys, or runs as
  any user but the preview's own; a preview that opens without its password; and
  anyone but an admin turning them on.
- What people without a sign-in reach: the status page at `/status` and the
  brand on the sign-in page. In scope: a name of a website, customer, program
  or address on the status page; an answer while it is off; and a logo or
  support link that does more than show a picture or open a page.
- The firewall, sign-in blocking and the web application firewall: a way for a
  customer or visitor to turn them off, to have another address blocked, to see
  another website's matched requests, or to keep an admin out of SSH. An attack
  that the web application firewall's rules do not know is not one.
- The malware scan and its quarantine: a file moved, put back or read outside
  the website it belongs to, or a scan that runs a file it looks at.
- The terminal on a website's page: a shell for anyone but an admin's own
  sign-in, as any user but that website's, or with more rights than the
  website has; another sign-in that reads or types in it; one that goes on
  after its end; what was typed kept anywhere; and output of a website's
  program that does more in the panel than draw in the terminal. That the
  website's own programs can read a terminal of the same website is a known
  limit, which the page says.
- Backups: a way to read, change or lose them, or the backup password, other
  than by being root on the server.
- The installer and release build (`scripts/install/`): files or services left
  with unsafe owners or modes, unchecked downloads, and secrets written where
  others can read them.
- The WHMCS module in `integrations/whmcs/`, the FOSSBilling server manager in
  `integrations/fossbilling/` and the frozen WHM API layer in
  `internal/whmapi/`.
- Secrets in this repository or in its GitHub Actions workflows.

## Out of scope

- Vulnerabilities in software Sifruno installs (OpenLiteSpeed, LSPHP,
  MariaDB, PowerDNS, Stalwart, Roundcube, restic, phpMyAdmin, WordPress,
  WP-CLI, ClamAV, fail2ban, the OWASP Core Rule Set, AlmaLinux packages), unless the way
  Sifruno configures or calls it causes them. Report those upstream.
- Anything that already needs root on the server or a signed-in panel admin,
  unless it lets one customer reach another.
- The test harnesses in `lab/` and `scripts/devvm/`, which are not shipped.
- Denial of service by traffic volume, missing rate limits without a shown
  impact, reports from automated scanners without a working attack, and
  social engineering.

## Testing

Test only on servers you own, such as a fresh AlmaLinux 9 virtual machine
(`scripts/devvm/` builds one). Do not test against servers, accounts or data
that belong to others, including HostLelo's.
