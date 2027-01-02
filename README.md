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

**[Every feature](docs/features.md)** has its place in the panel, who can use it and how to turn it on. The main ones, by job:

- **Websites:** a form that makes a WordPress, PHP, Joomla or Nextcloud website with a certificate, and a panel for each website with its PHP version and settings, limits, cron jobs, logs, and its use of disk, traffic, CPU and memory. On a test server it put a WordPress site live over HTTPS in 28.9 seconds.
- **WordPress:** wp-admin opens signed in with one press, updates install after a backup, and a test copy is there to try a change on and put live when you like it.
- **Files and code:** a file manager, SFTP with keys, deploy from Git with a preview for each pull request, and an app in a container (`--containers`) for Node.js, Python, Go and other languages.
- **Databases:** MariaDB, with one-press sign-in to phpMyAdmin, and a download of each as one SQL file.
- **Domains and certificates:** more domains, redirects, free certificates that renew by themselves, or your own.
- **DNS** (`--dns`): zones on this server, import of a zone file, DNSSEC, and a second name server on another machine.
- **Email** (`--email`): mailboxes, forwarders, automatic replies, spam settings, webmail, the records that make mail arrive, and the queue of mail that waits to leave.
- **Backups:** every night to another machine, encrypted, with a restore test each week. A whole website comes back, or one file of it. The storage can be one that this server [cannot delete from](docs/installation.md#backups-this-server-cannot-delete).
- **Security:** a score with what to put right first, a firewall, blocking of addresses that keep failing to sign in, a web application firewall (`--waf`), malware scans with a quarantine, folders with a password, blocked visitors, and a record of who changed what.
- **Moving websites here:** from a cPanel server, from a cPanel, DirectAdmin, CyberPanel or Plesk backup file, or from another Linux server over SSH. From cPanel the email can follow.
- **Customers, resellers and plans:** each customer signs in to its own websites and no others. A reseller has customers of its own. A plan sets the limits, and which tools its customers see. Your own brand can stand in place of Sifruno.
- **Alerts and status page:** alerts by email or webhook, a notice to every customer, and a page where anyone sees whether the server works.
- **Several servers:** your other Sifruno servers on one page, and with a second token suspend, resume and make websites there.
- **AI**, off until an admin turns it on: help with a website's error log, and read-only access for AI assistants over MCP.
- **API, billing and command line:** API tokens, signed messages to your own programs when a website or customer changes, a [WHMCS module](integrations/whmcs/README.md), a [FOSSBilling server manager](integrations/fossbilling/README.md), and `panelctl`.
- **Languages:** the sign-in screen, the menus, a customer's Home and the Websites list are also in Roman Urdu, Hindi and Arabic, which is laid out from right to left.

This is what `main` has today. The latest release may have less: the "Unreleased" part of the [changelog](CHANGELOG.md) lists what came after it. Most of it has a saved run on an AlmaLinux 9 server in [docs/proofs/](docs/proofs/README.md). The [roadmap](docs/roadmap.md) names what is built and not yet run there, among it several things that are new in 0.9.8.

## Progress

| Phase | What it is | Where it stands |
| --- | --- | --- |
| 0 | Prove the ground: a site on OpenLiteSpeed, a user made by the root broker, a move compared with the original | Done, but for a comparison with a site on a real cPanel server |
| 1 | Host WordPress and PHP websites: the wizard, sign-in, backups, moves, DNS, email, billing | Built. The two things at the top of this page come before a paying customer |
| 2 | Run a hosting business: plans, several admins, people and resellers, email from the panel, your own brand, a status page | Built. Most parts have [a saved run](docs/roadmap.md#phase-2-run-a-hosting-business) on the dev VM; your own brand, the status page, the mail queue, the security score and your own alert limits do not yet |
| 3 | Tools for developers: deploy from Git, apps in containers, several servers, AI, websites and customers from the command line | Built. Most parts have [a saved run](docs/roadmap.md#phase-3-tools-for-developers) on the dev VM; previews of pull requests, changing websites on another server and AI assistants do not yet |

[The roadmap](docs/roadmap.md) lists every part: done and with which proof, built but not yet run on the dev VM, waiting for a decision, and not planned.

## Screenshots

From a throwaway AlmaLinux 9 test server, with its address masked.

| A website's page | New website |
| --- | --- |
| ![A WordPress website's Overview page: live, HTTPS, backed up, disk use and recent activity](docs/proofs/ux-websites/after/overview-1440-light.webp) | ![The New website form: WordPress or PHP site, domain, title, PHP version and the WordPress sign-in](docs/proofs/ux-websites/after/new-wordpress-1440-light.webp) |

More screenshots, at desktop and phone widths in light and dark, are with the [saved proof runs](docs/proofs/README.md).

## How it works

![The panel runs without root and asks the Panel helper, the root broker, for one of a fixed list of actions; the helper sets up the web server, the websites, DNS, email and backups](docs/diagrams/architecture.svg)

- **The panel** (`sifruno`) runs as a user without root. It serves the pages and the API, checks who may do what, and makes the databases.
- **The root broker** (`hostbroker`) makes the changes that need root. It accepts only a fixed list of typed operations over a local socket: create an account, give a site its web server configuration, install WordPress, back up and restore, and so on. The panel, its API and everything built on them reach root only through that list.
- **Websites** run on OpenLiteSpeed with LSPHP, each under its own Linux user with an XFS disk quota.

[Architecture](docs/architecture.md) goes on from here: the way of a change, who reaches what, where everything is kept, and which folder holds each part.

## Documentation

| Guide | What it covers |
| --- | --- |
| [Features](docs/features.md) | Every feature by job: where it is, who can use it and how to turn it on |
| [Installation](docs/installation.md) | Server requirements, `/home`, the installer, first run, each part you turn on, updates, rebuild, rollback, and running from source |
| [Architecture](docs/architecture.md) | The parts, what each may do, where state is kept, and which folder holds what |
| [Roadmap](docs/roadmap.md) | What is done, being built, waiting for a decision, and not planned |
| [Proofs](docs/proofs/README.md) | Saved runs on AlmaLinux 9, with transcripts and screenshots |
| [Dev VM](scripts/devvm/README.md) | The AlmaLinux 9 guest the hosting proofs run on |
| [Moving websites](docs/migration-design.md) | How a move from cPanel or another server works |
| [Workflows](docs/ux-workflows.md) | What an admin and a customer do in the panel, step by step |
| [Translations](docs/translations.md) | The panel's languages, and how to add or correct a line |
| [Glossary](GLOSSARY.md) | The words the panel and these guides use |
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
