<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/logos/sifruno-logo-on-dark.svg">
    <img src="assets/brand/logos/sifruno-logo-primary.svg" alt="Sifruno" width="240">
  </picture>
</p>

<p align="center">
  <b>An open source hosting control panel for Linux servers.</b><br>
  WordPress and PHP websites on OpenLiteSpeed, with SSL, DNS, email, backups and moves from cPanel, from one panel.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0--only-blue.svg" alt="License: AGPL-3.0-only"></a>
  <a href="https://github.com/CodeWithJuber/sifruno/actions/workflows/source-checks.yml"><img src="https://github.com/CodeWithJuber/sifruno/actions/workflows/source-checks.yml/badge.svg?branch=main" alt="Source checks"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/CodeWithJuber/sifruno"><img src="https://api.scorecard.dev/projects/github.com/CodeWithJuber/sifruno/badge" alt="OpenSSF Scorecard"></a>
</p>

Sifruno is written in Go, with a React web panel. The goal:

- a new user gets a WordPress site live in two minutes;
- a developer deploys an app in any language with `git push`;
- an AI agent can do the same through the API.

The first customer is HostLelo itself.

> [!IMPORTANT]
> **Status: Phase 1, not yet for paying customers.** Sifruno installs on a fresh AlmaLinux 9 server and hosts WordPress and PHP sites. Each [published release](https://github.com/CodeWithJuber/sifruno/releases) is a Phase 1 test release. Phase 2 and Phase 3 are built too: [Progress](#progress) says how far each is proven.
>
> Two things come before a paying customer:
>
> - a person reviews the root broker, sign-in and permissions code (the commits marked "needs human review");
> - moving websites is proven on HostLelo's own cPanel servers.

![The panel's Home page: the sidebar, and Get started with 3 of 5 steps done, on a test server](docs/proofs/ui-followups/home-1440-light.webp)

## Contents

- [Quick install](#quick-install)
- [Requirements](#requirements)
- [Features](#features)
- [Progress](#progress)
- [Screenshots](#screenshots)
- [How it works](#how-it-works)
- [Documentation](#documentation)
- [Upgrade and uninstall](#upgrade-and-uninstall)
- [Develop from source](#develop-from-source)
- [Contributing](#contributing)
- [Security](#security)
- [Licence](#licence)

## Quick install

> [!NOTE]
> The installer downloads the [latest published release](https://github.com/CodeWithJuber/sifruno/releases/latest). To try changes merged into `main` since that release, [build from source](docs/installation.md#build-the-release).

On a fresh AlmaLinux 9 server, as root, once `/home` is ready (see [Requirements](#requirements)):

```bash
curl -fsSL https://get.hostlelo.com | sudo bash
```

Without options, the panel answers only on the server itself, at `http://127.0.0.1:8080/`. To also reach it from other machines over HTTPS on port 8443, and to turn on Let's Encrypt certificates, name the panel's host and an email address at a domain you own:

```bash
curl -fsSL https://get.hostlelo.com | sudo bash -s -- --panel-host panel.example.com --acme-email you@your-domain
```

**Prefer to read it before you run it?** Download it, read it, then run it:

```bash
curl -fsSL -o get.sh https://get.hostlelo.com
less get.sh
sudo bash get.sh --dry-run   # checks the server and the release, prints the plan, changes nothing
sudo bash get.sh
```

What the installer does, in order:

1. **Checks the server:** root, AlmaLinux 9, x86_64, and the tools it needs.
2. **Downloads the release.** It fetches the latest release from [GitHub Releases](https://github.com/CodeWithJuber/sifruno/releases) over HTTPS only, into a folder only root can open.
3. **Checks the tarball** against its published SHA-256 before unpacking it.
4. **Checks every file** against the release's `SHA256SUMS`.
5. **Runs the release's own `install.sh`.** That script checks the server again, changes nothing if a check fails, and prints the first-run and rollback steps when it is done.

A download that is cut off part-way runs nothing. `get.sh --help` lists its options, including `--version TAG` to install a given release and `--sha256 HEX` to require a SHA-256 you trust.

Keep your SSH session open until you have signed in again in a second one: the installer turns off password sign-in over SSH. Then follow [First run](docs/installation.md#first-run).

`get.hostlelo.com` is a small Cloudflare Worker ([deploy/cloudflare/get-hostlelo](deploy/cloudflare/get-hostlelo/README.md)). It serves [`scripts/install/get.sh`](scripts/install/get.sh) from this repository at a pinned release tag; the release itself comes straight from GitHub.

## Requirements

- **The system:** AlmaLinux 9 on x86_64, freshly installed, with root access. Other systems are refused.
- **SSH:** a key for root, or for a member of `wheel`. The installer refuses to run without one, so you are not locked out.
- **`/home`:** on its own XFS filesystem, mounted with user quota, and empty. Each website's disk limit is an XFS quota. [Set up /home](docs/installation.md#set-up-home) shows how.
- **Ports:** 80 and 443 for websites, and 8443 for the panel from other machines. The installer opens them in firewalld when it runs; a firewall in front of the server you open yourself.

## Features

This is what `main` has today. The latest release may have less: the "Unreleased" part of the [changelog](CHANGELOG.md) lists what came after it. Most of it has a saved run on an AlmaLinux 9 server, with a transcript and screenshots, in [docs/proofs/](docs/proofs/README.md); the [roadmap](docs/roadmap.md) names what is built and not yet run there.

**Websites**

- **New website wizard.** It makes a WordPress site, installed and ready to sign in to, a Joomla or Nextcloud site, or an empty PHP site, with a Let's Encrypt certificate. On a test server it put a WordPress site live over HTTPS in 28.9 seconds.
- **A page per website.** Tabs for Overview, Domains and SSL, Protection, Files, Databases, Backups, Cron jobs, Logs, Terminal and Settings.
- **Domains and PHP:** other domains and redirects, "Always use HTTPS", and the PHP version and settings of each website.
- **WordPress admin in one press:** wp-admin opens in a new tab, signed in, for the admin and the website's customer, with no WordPress password.
- **A test copy of a WordPress website:** a second website with the same pages, plugins and users, to try a change on, closed to search engines and with its mail held. Put it live when you like the change: the website is backed up, then filled from the copy, with everything or the files only.
- **Protection:** a user name and a password for a folder of a website, and addresses whose visitors are refused.
- **WordPress updates:** which core, plugin and theme updates there are, and "Update all" after a backup.
- **Databases:** MariaDB, with one-click sign-in to phpMyAdmin.
- **Files:** a file manager in the browser, SFTP with keys, and deploy from Git: a website takes its files from a branch of a public or private repository when someone presses Deploy now, or by itself within minutes of a new commit. Pull requests of that repository can each have a preview behind a password.
- **An app in a container** (`--containers`): an app in Node.js, Python, Go or another language, from a Docker image, answers at a PHP website's domain as that website's own Linux user.
- **Terminal**, off until an admin turns it on: a command line in the browser as the website's own user, for admins only.
- **Cron jobs, logs and use:** disk and traffic by day and by month, and CPU and memory beside the website's limits.
- **The plugins' rules:** the access rules WordPress plugins ship in `.htaccess` are applied to OpenLiteSpeed automatically.

**DNS and email**, each installed only when you ask for it

- **DNS** (`--dns`): zones on this server with PowerDNS, with their records edited in the panel or taken over from a cPanel, Cloudflare or BIND zone file, a check of the domain's name servers, DNSSEC, and a second name server on another machine.
- **Email** (`--email`): mailboxes, forwarders and a catch-all for a website's domain on the Stalwart mail server, automatic replies and spam settings for each mailbox, with the settings for a mail program and the MX, SPF, DKIM and DMARC records, which the panel can write into a zone hosted here. Webmail (Roundcube) opens at the mail server's own name, `https://mail.example.com/`, with the mailbox's address and password.

**Backups and moves**

- **Backups:** off-server, every night, with restic, and a restore test of one website each week. A whole website comes back, or one file or folder of it. The panel's own settings are copied there too, for [a rebuild on a new server](docs/installation.md#rebuild-on-a-new-server). A website can also be downloaded as a cPanel backup file. On a storage server with rclone, this server can be held to adding backups, so that whoever breaks into it [cannot delete them](docs/installation.md#backups-this-server-cannot-delete); the panel tries it every night and says what it found.
- **Moving websites in:** from a cPanel server with its WHM login or over SSH, from a cPanel, DirectAdmin, CyberPanel or Plesk backup file (no backup from a real DirectAdmin, CyberPanel or Plesk server has been read yet), or from another Linux server over SSH. From a cPanel server the email can follow: the mailboxes with their passwords, their old mail, the forwarders, and then the domain's new mail.

**Customers and billing**

- **Customers:** each signs in to its own websites and no others, and can give a person such as a web designer a login too. It changes its own DNS records, mailboxes, databases, files and cron jobs, restores its own backups, and changes PHP settings as far as the admin allows.
- **Resellers:** a customer with customers of its own, who gives each a login for some of its websites and, when the admin lets it, makes new ones on the plans the admin chose.
- **Several admins**, each with a password and an authenticator app or a passkey.
- **Limits and plans:** disk, memory, CPU, processes and disk speed for each website, enforced by XFS quota and systemd, under names such as Starter or Business if you like. Each website runs under its own Linux user.
- **WHMCS:** a [provisioning module](integrations/whmcs/README.md) that creates, suspends, resumes, resizes and deletes websites, signs clients in to the panel and imports disk and traffic use.
- **FOSSBilling:** a [server manager](integrations/fossbilling/README.md) that creates, suspends, resumes, resizes and deletes websites for hosting orders, and signs clients in.

**Running the server**

- **Alerts:** a full disk, a failed backup, a certificate about to end or a stopped web, database, DNS or mail server, told by email through an SMTP account you give the panel, by webhook, or both. You set how full a disk or a website may be first.
- **A status page**, off until an admin turns it on: anyone can see, without signing in, whether websites, email, databases and DNS work now, and what the admin writes about a problem or planned maintenance.
- **Activity:** who changed what, and who signed in, when and from where.
- **AI assistants**, off until an admin turns it on: Claude, Cursor or another assistant connects over MCP with an API token and asks about the websites, their backups and error logs, and the server. It only reads.
- **AI help**, off until an admin turns it on, with the service and key the admin chooses: it explains a website's error log and suggests a PHP limit or version. Where an admin allows it, it raises one PHP limit of a website by itself, up to a ceiling.
- **Your other Sifruno servers** on one page: whether each answers, its disk and memory, what it runs, and its websites. With a second token, suspend, resume and make websites there.
- **The command line:** `panelctl` lists, creates, backs up, restores, suspends and deletes websites, and manages customers.
- **Updates from the panel**, with the release before kept to go back to.
- **The panel over HTTPS** on its own name, with a Let's Encrypt certificate it renews by itself.
- **Your language**: the sign-in screen, menus, Home and the Websites list are also in Roman Urdu, Hindi and Arabic, which is laid out from right to left ([translations](docs/translations.md)).

## Progress

| Phase | What it is | Where it stands |
| --- | --- | --- |
| 0 | Prove the ground: a site on OpenLiteSpeed, a user made by the root broker, a move compared with the original | Done, but for a comparison with a site on a real cPanel server |
| 1 | Host WordPress and PHP websites: the wizard, sign-in, backups, moves, DNS, email, billing | Built. The two things at the top of this page come before a paying customer |
| 2 | Run a hosting business: plans, several admins, people and resellers, email from the panel | Built, and each part has [a saved run](docs/roadmap.md) on the dev VM |
| 3 | Tools for developers: deploy from Git, CPU and memory use, websites and customers from the command line | Built, and each part has [a saved run](docs/roadmap.md) on the dev VM |

[The roadmap](docs/roadmap.md) lists every part: done and with which proof, built but not yet run on the dev VM, waiting for a decision, and not planned.

## Screenshots

From a throwaway AlmaLinux 9 test server, with its address masked.

| A website's page | New website |
| --- | --- |
| ![A WordPress website's Overview page: live, HTTPS, backed up, disk use and recent activity](docs/proofs/ux-websites/after/overview-1440-light.webp) | ![The New website form: WordPress or PHP site, domain, title, PHP version and the WordPress sign-in](docs/proofs/ux-websites/after/new-wordpress-1440-light.webp) |

More screenshots, at desktop and phone widths in light and dark, are with the [saved proof runs](docs/proofs/README.md).

## How it works

![The panel runs without root and asks the root broker for one of a fixed list of actions; the broker sets up the web server, the websites, DNS, email and backups](docs/diagrams/architecture.svg)

- **The panel** (`sifruno`) runs as a user without root. It serves the pages and the API, checks who may do what, and makes the databases.
- **The root broker** (`hostbroker`) makes the changes that need root. It accepts only a fixed list of typed operations over a local socket: create an account, give a site its web server configuration, install WordPress, back up and restore, and so on. The panel, its API and everything built on them reach root only through that list.
- **Websites** run on OpenLiteSpeed with LSPHP, each under its own Linux user with an XFS disk quota.

[Architecture](docs/architecture.md) goes on from here: the way of a change, who reaches what, where everything is kept, and which folder holds each part.

## Documentation

| Guide | What it covers |
| --- | --- |
| [Installation](docs/installation.md) | Server requirements, `/home`, the installer, first run, the firewall, rollback, and running from source |
| [Architecture](docs/architecture.md) | The parts, what each may do, where state is kept, and which folder holds what |
| [Roadmap](docs/roadmap.md) | What is done, being built, waiting for a decision, and not planned |
| [Proofs](docs/proofs/README.md) | Saved runs on AlmaLinux 9, with transcripts and screenshots |
| [Dev VM](scripts/devvm/README.md) | The AlmaLinux 9 guest the hosting proofs run on |
| [Moving websites](docs/migration-design.md) | How a move from cPanel or another server works |
| [Workflows](docs/ux-workflows.md) | What an admin and a customer do in the panel, step by step |
| [Design system](docs/design-system.md) and [brand](docs/brand-guidelines.md) | The panel's components, tokens and the V3 brand |
| [get.hostlelo.com](deploy/cloudflare/get-hostlelo/README.md) | The Worker that serves the one-line installer, and how to deploy it |

## Upgrade and uninstall

**Upgrade.** Run the installer again. The same one-liner installs the latest release, or a given one with `-s -- --version TAG`. It does the following:

- replaces the programs and the panel UI;
- adds what the new release needs;
- skips steps that are already done.

Websites and databases stay as they are. A saved upgrade run is in [docs/proofs/phase1-upgrade-install.txt](docs/proofs/phase1-upgrade-install.txt).

**Uninstall.** `/usr/local/lib/sifruno/bin/sifruno-uninstall` says what it would do; with `--yes` it removes Sifruno's services, programs and pages. Websites, databases, mail and backups stay, and go on without the panel. Certificates are then no longer renewed, backups no longer made, and a folder that `.htaccess` closes later stays open. [Uninstall Sifruno and keep the data](docs/installation.md#uninstall-sifruno-and-keep-the-data) has the steps, and [Roll back](docs/installation.md#roll-back) puts the server's own settings back as well.

## Develop from source

To run the panel on your own machine for development, build from source on Linux with Go 1.27.1 and Node.js 24.19.0:

```bash
git clone https://github.com/CodeWithJuber/sifruno.git
cd sifruno
npm ci --ignore-scripts --no-audit --no-fund
npm --prefix web ci --ignore-scripts --no-audit --no-fund
npm run panel:build
go build -buildvcs=false -o bin/sifruno ./cmd/sifruno
go build -buildvcs=false -o bin/panelctl ./cmd/panelctl
./bin/sifruno --listen 127.0.0.1:8080 --sites-listen 127.0.0.1:8082 --state "$HOME/.sifruno-state" --ui web/dist
```

Then open `http://127.0.0.1:8080`. This private loopback panel installs no services and hosts nothing. The [installation guide](docs/installation.md#run-from-source-on-your-own-machine) covers sign-in, the CLI, Windows, macOS and troubleshooting. To run the hosting proofs on a real AlmaLinux 9 guest, see the [dev VM guide](scripts/devvm/README.md). The checks CI runs are listed in [`.github/workflows/source-checks.yml`](.github/workflows/source-checks.yml).

### Where things are

| Path | What it holds |
| --- | --- |
| [AGENTS.md](AGENTS.md) | Working rules for people and AI agents |
| `cmd/`, `internal/` | Go server, CLI, root broker and hosting packages |
| `web/` | Panel UI (React, TypeScript, Tailwind, shadcn/ui) |
| `integrations/whmcs/` | The WHMCS provisioning module |
| `integrations/fossbilling/` | The FOSSBilling server manager |
| `scripts/install/`, `scripts/devvm/` | The one-line installer (`get.sh`), the server installer and release build, and the dev VM with its proofs |
| `deploy/cloudflare/` | The Cloudflare Worker behind `get.hostlelo.com` |
| [docs/](docs/README.md) | The guides, the architecture, the roadmap, the design and saved proof runs |
| `lab/` | Older characterization harnesses and their review receipts |

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) for setup, the checks to run and the commit style. Contributors sign the [Contributor License Agreement](CLA.md) once, on their first pull request. Everyone follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Sifruno runs as root on the servers it manages. Report vulnerabilities privately through GitHub, as [SECURITY.md](SECURITY.md) describes, never in a public issue.

## Licence

Copyright (C) 2026 Juber Shaikh (Hostlelo).

Sifruno Community is free software under the [GNU Affero General Public License version 3 only](LICENSE) (AGPL-3.0-only), with no per-account fee. If you run a modified version for users over a network, the licence requires you to offer them its source. Third-party code, fonts and icons keep their own licences: see [NOTICE](NOTICE) and [REUSE.toml](REUSE.toml). [LICENSING.md](LICENSING.md) explains the Community licence and the plan for a commercial Pro licence next to it.
