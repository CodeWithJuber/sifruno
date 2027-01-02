# Install Sifruno

There are two ways to run Sifruno:

- **On a server:** [install the latest published release](#install-with-one-command) on a fresh AlmaLinux 9 server. Start here.
- **On your own machine:** [build from source and run a private loopback panel](#run-from-source-on-your-own-machine). This is for development; it installs no services and hosts nothing.

## Install on a fresh AlmaLinux 9 server

The installer is `install.sh` inside the release tarball. It checks the server first and changes nothing if a check fails. Running it again [keeps a recovery copy](#go-back-to-the-previous-release), even when reinstalling the same version.

Status: `scripts/devvm/fresh-install-test.sh` installs on a new server and saves a transcript. It passed on a new AlmaLinux 9.8 cloud server ([docs/proofs/real-server-2026-11-25/fresh-install.txt](proofs/real-server-2026-11-25/fresh-install.txt)), and `.github/workflows/nightly-install.yml` runs it every night on a throwaway one once the owner adds its Linode token.

### What the server needs

- **AlmaLinux 9 on x86_64**, freshly installed, and root access. Other systems are refused.
- **An SSH key for root** (or for a member of `wheel`). The installer turns password sign-in over SSH off. It refuses to run if it finds no key, so that you are not locked out.
- **`/home` on its own XFS filesystem, mounted with user quota, and empty.** Each website's disk limit is an XFS user quota. XFS turns quota on only when the filesystem is mounted, so it cannot be added later with a remount. The account broker also takes `/home` as its own: every folder in it must be an account the broker made.
- **Ports 80 and 443 open** for websites, and 8443 if you want the panel reachable from other machines. When firewalld runs on the server, the installer opens them in it ([what it opens](#the-firewall)). A firewall in front of the server, such as your provider's cloud firewall, you open yourself.
- **To host email too** (`--email`): 2 GB of memory with 512 MiB of it free, no other mail server on ports 25, 465, 587 and 993, a host name for the mail server, and a provider that lets the server send on port 25 ([Email hosting](#email-hosting)).

### Set up /home

Do this before you run the installer. Sign in as root, not as a user whose home is in `/home`.

1. Move any other user's home out of `/home`, or remove the user. The `semanage` line, run once, gives homes in `/var/home` the SELinux labels that homes in `/home` have. Without them sshd may not be able to read the user's keys:

   ```bash
   dnf -y install policycoreutils-python-utils
   mkdir -p /var/home && semanage fcontext -a -e /home /var/home
   usermod -m -d /var/home/NAME NAME
   restorecon -RF /var/home
   ```

2. Find the empty disk or partition for `/home`. `mkfs.xfs` erases it, so check the name twice:

   ```bash
   lsblk -f
   ```

3. Make the filesystem and mount it with quota. Replace `/dev/vdb` with your device:

   ```bash
   mkfs.xfs /dev/vdb
   echo "UUID=$(blkid -s UUID -o value /dev/vdb) /home xfs defaults,usrquota,grpquota 0 0" >> /etc/fstab
   mount /home
   ```

   If `/home` is already its own XFS filesystem without quota, add `usrquota,grpquota` to its line in `/etc/fstab`, then run `umount /home && mount /home`.

4. Check it. The first command must show `xfs` and `usrquota`; the second must show `Accounting: ON` and `Enforcement: ON`:

   ```bash
   findmnt -no FSTYPE,OPTIONS /home
   xfs_quota -x -c 'state -u' /home
   ```

**Keep `/home` for the websites after the install too.** The account broker looks at it before every operation and refuses them all while it holds anything but the homes of its own accounts: changes, backups and the file manager stop for every website. A plain `useradd jane` is enough, since it makes `/home/jane`. Give a Linux user of your own a home elsewhere, with `/var/home` labelled as in step 1:

```bash
useradd -m -d /var/home/jane jane
restorecon -RF /var/home
```

Someone who should sign in to the server over SSH must also be in `wheel` (`usermod -aG wheel jane`): every other user is SFTP-only. If it has happened already, see [If every website change is refused](#if-every-website-change-is-refused).

### Install with one command

After you [set up /home](#set-up-home), run this on the server as root:

```bash
curl -fsSL https://get.hostlelo.com | sudo bash
```

`get.hostlelo.com` serves [`scripts/install/get.sh`](../scripts/install/get.sh) from this repository at a pinned release tag ([how it is deployed](../deploy/cloudflare/get-hostlelo/README.md)). get.sh does this, in order:

1. Checks that it runs as root on AlmaLinux 9, x86_64. On a minimal image without `tar` or `gzip`, it installs them with dnf.
2. Downloads the latest release's `sifruno-linux-amd64.tar.gz` and its `.sha256` from GitHub over HTTPS only, into a new folder only root can open.
3. Checks the tarball's SHA-256 before unpacking it.
4. Checks every file against the release's `SHA256SUMS`.
5. Runs the release's `install.sh` with the options you give.
6. Removes what it downloaded, also when something fails.

A download that is cut off part-way runs nothing.

Options after `-s --` go to `install.sh` unchanged; step 4 of [Install](#install) explains them:

```bash
curl -fsSL https://get.hostlelo.com | sudo bash -s -- --panel-host panel.example.com --acme-email YOUR-ADDRESS
```

To read the script before it runs as root, download it first. `--dry-run` checks the server and the release and prints the plan without changing anything:

```bash
curl -fsSL -o get.sh https://get.hostlelo.com
less get.sh
sudo bash get.sh --dry-run
sudo bash get.sh
```

get.sh has three options of its own (`sudo bash get.sh --help` lists them all):

| Option | What it does |
| --- | --- |
| `--version TAG` | Installs the release with this tag, such as `v0.1.0`, instead of the latest one. Or set `SIFRUNO_VERSION=TAG`. |
| `--release-url URL` | Installs the tarball at this `https://` address instead; its checksum must be at `URL.sha256`. Or set `SIFRUNO_RELEASE_URL=URL`. |
| `--sha256 HEX` | Also requires the tarball's SHA-256 to be `HEX`, as published somewhere you trust. Or set `SIFRUNO_SHA256=HEX`. |

When it is done, carry on from step 5 of [Install](#install), then [First run](#first-run).

### Build the release

Changes merged into `main` reach the one-line installer when they are part of a [published release](https://github.com/CodeWithJuber/sifruno/releases/latest). To try them sooner, build from source on a Linux machine with Git, Go **1.27.1** and Node.js **24.19.0**:

```bash
git clone https://github.com/CodeWithJuber/sifruno.git
cd sifruno
npm ci --ignore-scripts --no-audit --no-fund
npm --prefix web ci --ignore-scripts --no-audit --no-fund
scripts/install/build-release.sh
```

This writes `artifacts/release/sifruno-linux-amd64.tar.gz` and `sifruno-linux-amd64.tar.gz.sha256`. The published releases are built the same way, by the Release workflow (`.github/workflows/release.yml`) when the maintainer merges a "Release X.Y.Z" pull request. The tarball holds the programs (including `sifruno-update`, `get.sh` and `sifruno-rollback`), the panel UI, `install.sh` and a `SHA256SUMS` of those files.

The programs say which Sifruno they are (`sifruno --version`, and the panel's **Updates** page). A release is built from its tag: on a clean checkout whose commit carries a tag such as `v1.2.3`, or with `SIFRUNO_RELEASE_TAG=v1.2.3 scripts/install/build-release.sh`. Any other build says `dev (<commit>)`. `SIFRUNO_RELEASE_TAG` is taken as given, also on a checkout with changes the tag's commit does not hold, so set it only when you build that tag's commit.

### Install

1. Copy both files to the server:

   ```bash
   scp artifacts/release/sifruno-linux-amd64.tar.gz artifacts/release/sifruno-linux-amd64.tar.gz.sha256 root@SERVER:/root/
   ```

2. On the server, as root, check the tarball and unpack it. Minimal images, such as Linode's AlmaLinux 9, come without `tar`, so the first command installs it when it is missing:

   ```bash
   command -v tar >/dev/null || dnf -y install tar
   ```

   ```bash
   cd /root && sha256sum -c sifruno-linux-amd64.tar.gz.sha256 && tar -xzf sifruno-linux-amd64.tar.gz && cd sifruno-linux-amd64
   ```

3. See what the installer would do. This changes nothing:

   ```bash
   ./install.sh --dry-run
   ```

4. Install. Without options the panel answers on the server's loopback address only:

   ```bash
   ./install.sh
   ```

   To also reach the panel from other machines over HTTPS on port 8443, and to turn on Let's Encrypt certificates for websites and for the panel itself, name the panel's host and a contact address:

   ```bash
   ./install.sh --panel-host panel.example.com --acme-email YOUR-ADDRESS
   ```

   Put your panel's real name in place of `panel.example.com`, and in place of `YOUR-ADDRESS` an email address you read at a domain you own: Let's Encrypt refuses addresses at example.com, .test and other names kept for examples and tests, and the installer stops on one before it changes anything. `--acme-email` accepts the certificate authority's terms of service. With both, the broker answers the panel's name on port 80 for its certificate challenge and nothing else, and the installer warns when the name is already a website's domain. `--no-start` installs everything but leaves the two Sifruno units off. `--no-firewall` leaves firewalld as it is.

   `--public-ip ADDR` is the public IPv4 address that DNS records should point at. Without it the installer takes the address of the server's default route when that one is public. Behind NAT it is not, so give it yourself: until the panel knows the address, a moved website cannot be marked ready for its DNS change and no DNS zone can be hosted here.

   `--dns` also installs PowerDNS Authoritative 5.1 from PowerDNS's repository to host DNS zones on this server; `--dns-ns1` and `--dns-ns2` name its two name servers (see [DNS hosting](#dns-hosting)), and `--dns-second` prepares a [second name server](#second-name-server) on another machine. `--email --mail-host mail.example.com` also installs the Stalwart mail server (see [Email hosting](#email-hosting)) and [webmail](#webmail).

   `--containers` also installs Podman, so that an admin can run an app in a container on a website (see [Apps in containers](#apps-in-containers)).

   `--waf` also installs a web application firewall: OpenLiteSpeed's ModSecurity module and the OWASP Core Rule Set. It stays off until an admin turns it on (see [The web application firewall](#the-web-application-firewall)).

   `--protect-signins` also installs and starts a firewall, and blocks addresses that keep failing to sign in (see [Sign-in blocking](#sign-in-blocking)).

5. Keep your SSH session open. Open a second one and check that you can still sign in before you close the first.

The installer ends by printing the first-run steps and the rollback steps for this server.

### First run

1. The panel answers at `http://127.0.0.1:8080/` on the server. From your own computer, forward the port and open that address there:

   ```bash
   ssh -L 8080:127.0.0.1:8080 root@SERVER
   ```

2. The panel asks for the access key first, then for a username, a password of at least 12 characters and an authenticator app. The key is in `/var/lib/sifpanel/state/operator/access.key`, which only root and `sifpanel` can read. Open it on the server. Do not print it in a shared terminal, paste it into chat, or include it in screenshots.
3. If you gave `--panel-host`, sign in from anywhere at `https://NAME:8443/` after that. Only the admin sign-in works there; the access key and first-run setup stay on the server. With `--acme-email` and a NAME in public DNS that points at this server, with TCP 80 open, the panel gets a Let's Encrypt certificate for it a few minutes after it starts and renews it by itself; `journalctl -u sifruno | grep 'Panel certificate:'` says how it went and, on a failure, what to do. Until then, and for an IP address, the certificate is self-signed, so compare the fingerprint your browser shows with the one the panel logged: `journalctl -u sifruno | grep SHA-256`.

### What the installer changes

| Area | Change |
| --- | --- |
| Repositories | Adds LiteSpeed, EPEL and Remi, and enables CRB. With `--dns` also PowerDNS's for Authoritative 5.1. |
| Packages | OpenLiteSpeed, LSPHP 8.3, MariaDB 10.11, Git and the SSH client (for a website's Deploy from Git), cron, and Apache for the Compat tier (installed, left off), plus a few tools. With `--containers` also Podman and what it needs, about 23 packages from AlmaLinux. MariaDB, OpenLiteSpeed and crond are enabled and started. |
| Users | Creates the system users `sifpanel`, which the panel runs as, and `sifpma`, which phpMyAdmin runs as. With `--email` also `stalwart` for the mail server and `sifwebmail` for webmail. |
| Process limit | Writes `/etc/security/limits.d/90-sifruno-accounts.conf`: a website's user has at most 4096 processes in its SFTP sessions and cron jobs. Its plan's own limits, which the broker sets, come on top. |
| `/etc/nsswitch.conf` | Sets `passwd`, `group` and `shadow` to `files`. Users from SSSD or LDAP no longer resolve. If authselect manages the file, do not apply an authselect profile afterwards. A backup is kept beside the file. |
| sshd | Writes `/etc/ssh/sshd_config.d/40-sifruno.conf`: password sign-in off, and every user except root and members of `wheel` is SFTP-only with keys the broker manages in `/etc/sifruno/ssh/authorized_keys`. Checked with `sshd -t`, then sshd is reloaded. |
| OpenLiteSpeed | In `/usr/local/lsws/conf/httpd_config.conf`, adds Sifruno's `include` line, one more for phpMyAdmin, one for webmail with `--email`, and the page cache module, turns on namespace isolation, has each website's PHP run within that website's limits (`cgroups 1`), and removes the package's sample site from it (`virtualHost Example` and its listener on port 8088). Moves the WebAdmin console to `127.0.0.1:7080` in `/usr/local/lsws/admin/conf/admin_config.conf`; Sifruno writes OpenLiteSpeed's config itself. When a listener moves, OpenLiteSpeed is stopped and started once, so websites are down for a few seconds. A backup is kept beside each file. |
| MariaDB | Writes `/etc/my.cnf.d/sifruno.cnf` with `bind-address=127.0.0.1`: MariaDB answers on loopback only (websites connect to 127.0.0.1, the panel and phpMyAdmin through its socket). A running MariaDB that still listens elsewhere restarts once. Creates the admin user `sifpanel_dbadmin`; its password is only in `/var/lib/sifpanel/db-admin.cnf` (0600, `sifpanel`). |
| phpMyAdmin | phpMyAdmin 5.2.3 (pinned checksum) in `/usr/local/lib/sifruno/phpmyadmin`, its settings in `/etc/sifruno/phpmyadmin` and its data in `/var/lib/sifruno-phpmyadmin`. OpenLiteSpeed serves it on `127.0.0.1:8090`; with `--panel-host` the panel opens it to people on port 8444. |
| Files | Programs in `/usr/local/lib/sifruno/bin` (with the updater `sifruno-update` and this release's `get.sh`), this run's options in `/etc/sifruno/install-options` (root's, 0600; [Update Sifruno](#update-sifruno)), the panel UI in `/usr/local/lib/sifruno/ui`, WP-CLI 3.0.1 (pinned checksum) in `/usr/local/lib/sifruno/wp-cli-3.0.1.phar` (a server that had release 0.9.2 or older keeps that one's `wp-cli.phar` beside it, for [going back](#go-back-to-the-previous-release)), restic 0.20.0 for backups (pinned checksum) in `/usr/local/lib/sifruno/restic`. |
| Folders | `/var/lib/sifpanel` and the panel's state in it, `/var/lib/sifruno-broker`, `/var/lib/sifruno-acme`, `/var/lib/sifruno-lscache` (root's, 0711: each website's page cache), `/var/lib/sifruno-update` (root's, 0700: the last update's state and log), `/var/lib/sifruno-rollback` (root's, 0700: [earlier releases](#go-back-to-the-previous-release)), `/etc/sifruno`, `/run/sifruno-broker` and `/run/sifruno-panel`. On an upgrade, page caches that earlier releases kept in `/usr/local/lsws/cachedata` are removed, as OpenLiteSpeed's user, once no website uses them. |
| Services | `sifruno-broker.service` (root; the only part that changes the host) and `sifruno.service` (the panel, as `sifpanel`), enabled and started. |
| DNS | Only with `--dns`: PowerDNS with its LMDB backend, its zones in `/var/lib/pdns`, its API key in `/etc/sifruno/pdns-api.key` ([DNS hosting](#dns-hosting)); with `--dns-second` also the transfer key, `/etc/sifruno/dns-transfer.key`. |
| Email | Only with `--email`: the mail server Stalwart, its user, folders and two units ([Email hosting](#email-hosting)). |
| Webmail | Only with `--email`: Roundcube 1.7.7 (pinned checksum), its user, folders, web server settings and a daily timer ([Webmail](#webmail)). |
| Web application firewall | Only with `--waf`: the package `ols-modsecurity` from LiteSpeed's repository, the OWASP Core Rule Set 4.32.0 and its WordPress exclusion plugin 1.2.0 (pinned checksums) with Sifruno's base file in `/etc/sifruno/waf`, the root-only log folder `/var/log/sifruno-waf` and `/etc/logrotate.d/sifruno-waf`. Nothing is turned on ([The web application firewall](#the-web-application-firewall)). |
| firewalld | Only when it runs: opens `http` and `https`, `8443/tcp` with `--panel-host`, `dns` with `--dns`, and the mail ports with `--email`, in its default zone ([The firewall](#the-firewall)). With `--protect-signins`: installs and starts it, and fail2ban ([Sign-in blocking](#sign-in-blocking)). |

It never changes the SELinux mode, and it installs, enables or starts a firewall only with `--protect-signins`. Backups are named `<file>.bak-YYYYMMDD-HHMM`. If sshd rejects the new policy, or the system cannot look up root after the nsswitch change, the installer puts the previous file back by itself and stops.

### The firewall

A fresh AlmaLinux 9 server often runs firewalld, which admits only SSH, Cockpit and DHCPv6. Websites and the panel would then not answer from other machines, and Let's Encrypt could not check the panel's name on port 80. So when firewalld runs, the installer opens, in its default zone (usually `public`):

| What | Port | Why |
| --- | --- | --- |
| The `http` service | TCP 80 | Websites, and Let's Encrypt's checks for website and panel certificates |
| The `https` service | TCP 443 | Websites over HTTPS |
| Port `8443/tcp`, only with `--panel-host` | TCP 8443 | The panel's HTTPS address |
| The `dns` service, only with `--dns` | TCP and UDP 53 | Answers for the DNS zones this server hosts, and the copies a second name server takes |
| Ports `25/tcp`, `465/tcp`, `587/tcp` and `993/tcp`, only with `--email` | TCP 25, 465, 587, 993 | Mail from other servers (25), and mail apps sending (465, 587) and reading (993) |

It saves them with `firewall-cmd --permanent` and then runs `firewall-cmd --reload`, so they stay open after a reboot. A run that finds them open already says "nothing changed" and does not reload: a reload drops rules that were added without `--permanent`. phpMyAdmin's port 8444 stays closed; the installer prints the command that opens it.

When firewalld does not run, the installer says so and changes nothing. With `--no-firewall` it leaves firewalld as it is. Either way, and with any firewall in front of the server, open the ports yourself.

An admin can also turn firewalld on later in the panel, under **Security**, **Firewall**. The page says what the firewall lets in now and, before it turns it on, what it will let in: the ports above that this server uses, and always the ports SSH listens on. The Panel helper opens those first, in every firewalld zone in use (the default zone, and each zone a network interface or a source address is in), starts firewalld, and checks that every zone in use lets SSH in; when one does not, it stops firewalld again and says so. If firewalld will not stop, the page says so plainly: keep your SSH session open and run `systemctl disable --now firewalld.service`. It refuses to turn the firewall on when it cannot read which ports SSH uses: those `/etc/ssh/sshd_config` and the files it includes name, and those the running sshd listens on. Any other program that listens on a port stops answering from outside. A firewall in front of the server, such as your provider's, is not changed.

#### Sign-in blocking

Sign-in blocking stops an address that keeps failing to sign in: 5 failed sign-ins within 10 minutes block it for an hour, and an address that comes back is blocked for longer each time, up to a week. It covers SSH (and SFTP with it) and, with `--panel-host`, the panel's sign-in on port 8443. Email sign-ins are not covered yet. It uses fail2ban from EPEL (`fail2ban-server` and `fail2ban-firewalld`; not the `fail2ban` package, which also installs sendmail) and blocks through firewalld, so the firewall must run.

It is off until you turn it on:

- At install, with `--protect-signins`. The installer installs firewalld and fail2ban, reads the ports SSH listens on with `sshd -T` and `ss` (and stops before it changes anything when it cannot), opens them and the ports above with firewalld's offline client in every zone in use, starts firewalld and checks every zone in use lets SSH in; if it will not stop firewalld again after a failed check, it says so and what to run. The Panel helper turns blocking on when it first starts. It cannot be used with `--no-firewall`. The option is not recorded for updates: an update never turns sign-in blocking on, and never turns it off.
- In the panel, under **Security**, **Firewall**: **Install** installs fail2ban and firewalld in the background, then **Turn on** (the firewall first, then sign-in blocking). Install neither starts firewalld nor leaves it set to start at the next boot when it was not installed before.

The page lists the blocked addresses with what each is blocked from and until when (the 500 whose block ends soonest, and how many there are in all); **Unblock** lets one in again after a confirmation. This server's own addresses are never blocked, nor the address of the admin who turns blocking on, nor the addresses and networks on the page's never-block list; adding an address there also unblocks it, listed or not. If you reach the panel through an SSH tunnel, the panel sees 127.0.0.1 and cannot tell your address: add the address you connect to SSH from to the list yourself before you turn blocking on. Sign-in blocking blocks IPv4 addresses only: an address that reaches the server over IPv6 is never blocked, however often it fails, and the list takes IPv4 only. Each failed panel sign-in adds a line with its time and address to the panel's log (`journalctl -u sifruno`), never the login name or the password; fail2ban reads those lines from the journal of `sifruno.service` only.

A `firewall-cmd --reload` drops fail2ban's blocks while fail2ban goes on believing them in place. The installer restarts a running fail2ban after its own reload, which blocks those addresses again; after you reload firewalld yourself, run `systemctl try-restart fail2ban.service` too.

Sifruno writes two files, and no other fail2ban setting: `/etc/fail2ban/jail.d/sifruno-signins.local` (its jails, `sifruno-sshd` and `sifruno-panel`) and `/etc/fail2ban/filter.d/sifruno-panel.conf`. Turning blocking off removes its jails. [Uninstall](#uninstall-sifruno-and-keep-the-data) removes both files and leaves fail2ban and firewalld installed and running.

### DNS hosting

With `--dns` the installer adds PowerDNS's repository for Authoritative 5.1 and installs `pdns` with its LMDB backend, which keeps the zones in `/var/lib/pdns`. PowerDNS answers DNS on port 53. It answers only for zones it hosts, never looks names up for others, so it is not an open resolver, and copies no whole zone to anyone (with a [second name server](#second-name-server), only to the holder of its transfer key). Its HTTP API listens on `127.0.0.1:18053` only; with SELinux on, the installer gives that port the label PowerDNS may use. The API key is made once, kept in `/etc/sifruno/pdns-api.key` (root's, 0600) for the broker, and `/etc/pdns/pdns.conf` holds only its scrypt hash. The installer stops before it changes anything when another program, such as systemd-resolved's stub, already listens on port 53.

The broker hosts each account's zone through this API, always for the account's own domain. Before every connection it checks the kernel's socket table and sends the key only while the `pdns` user alone listens on port 18053, so a local program that takes the port first never receives it.

An admin hosts a website's zone from its Domains and SSL page, under DNS zone. "Host DNS here" makes the zone with this server's two name servers and points every name that already works here at its public address: the domain and its www, the website's other domains, and the panel's own name or a name server when it lies inside the domain. Mail and other records do not come along by themselves: before you change the registrar, choose "Import records" and give it the zone file from the domain's present DNS host, or, after a move from cPanel, "Records from the old server". Both show what each record would change and write only what you tick. The tab then shows the two name servers to set at the domain's registrar; until they are set there, the zone is not what visitors see. "Check the name servers" asks DNS from this server whether the domain uses them yet and whether each leads to this server; the answer can be up to two days old, because the DNS servers in `/etc/resolv.conf` keep answers. Each name server's own name must resolve to the server it names: with both on this server, both names have A records for its address; with a [second name server](#second-name-server), the second name has that server's.

Once a zone is hosted, a customer who may open the website sees it on the same page and adds, edits and removes its records, such as MX and TXT, at most 30 changes in 10 minutes for each website. The host keeps the records that make the website and the server work, and the broker refuses a customer's change to them: the addresses of the domain, its www and its other domains, everything at or below a name server (the zone's own and the panel's two) or the panel's own name inside the domain, and any record one of those names leads to, such as the target of its CNAME or a wildcard that answers for it. A domain added to the website after its zone was made has no address there yet; the customer can add an A record for it with this server's public address, and no other. Only an admin hosts a zone, repairs its name servers or turns it off. No backup holds a zone yet: turning DNS hosting off, or losing `/var/lib/pdns`, loses its records.

**DNSSEC.** A domain with DNSSEC has a DS record at its registrar that names one key, and many internet providers then accept only answers signed with that key. When the domain's present DNS host uses DNSSEC, remove the DS record at the registrar before you change the name servers, and wait as long as others can keep it: with the DS record still there, the domain stops working for those providers' visitors. "Check the name servers" also asks for the DS record and says whether there is none, whether it fits the zone here, or what to do when it does not.

An admin can sign a zone here with "Sign this zone (DNSSEC)". PowerDNS makes one key for the zone (algorithm 13, ECDSAP256SHA256) and signs every answer with it; records are added and changed as before. Nothing changes for visitors until the DS record that the tab then shows is at the registrar; the tab also has the DNSKEY for a registrar that asks for that instead. If the registrar has another DS record, of the DNS host before or of an earlier signing here, remove that one first.

**Enter the DS record two days after the last of these two: the domain's name servers were changed to this server's, and the zone was signed.** Correcting the address of a name server counts as a change of the name servers. Other DNS servers can remember the old name servers for up to two days, and a record of the zone for up to one: until then some of them have answers without a signature by this key, and with the DS record there they refuse the domain. The tab shows when the panel signed the zone, for as long as that is one of its ten newest changes. The rule holds again after you stop signing and sign again, which makes another key with another DS record.

Before you stop signing, turn DNS hosting off or move the domain to another server or DNS host, remove the DS record at the registrar and wait two days. The panel looks for the DS record itself before it stops signing or removes a signed zone, and refuses while the registrar has one or when it cannot tell, unless the admin types the domain to accept that it may stop working. That look does not settle it: a DS record entered within the last day may not be seen yet, because the DNS servers in `/etc/resolv.conf` keep the answer that there is none. The panel cannot tell when those servers do not pass on DS records.

The key is only in `/var/lib/pdns` on this server. The panel does not show it, and no backup of Sifruno holds it. If this server is lost while the registrar has the DS record, remove that record first: until it is gone, the domain does not work for providers that check DNSSEC, at any DNS host.

The panel takes the name servers from its `--dns-ns1` and `--dns-ns2` options and the address from `--dns-ip`. The installer sets `--dns-ip` from `--public-ip`, and the name servers from its own `--dns-ns1` and `--dns-ns2`, which go with `--dns`: give both, such as `--dns --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com`, as two different lowercase host names. Without both, or while `--dns-ip` is not a public IPv4 address, the panel hosts no new zone, and the tab says which option to set. A zone already made keeps the name servers it was made with. When they are not the panel's any more, its tab says so and offers "Use this panel's name servers", which rewrites only those records. It keeps an address a name server inside the zone already has; the tab says so when that is not this server's. A website cannot be deleted while its zone is hosted: turn DNS hosting off on the tab first.

Without `--dns` nothing about DNS is installed, and an update from the panel adds nothing either: it uses the options this server was installed with.

#### Second name server

Without it both name servers are this one machine, and while it is down no hosted domain can be looked up. A second, small server answers for the zones too. It needs a fresh AlmaLinux 9, a public IPv4 address of its own, TCP and UDP port 53 open, and a synchronized clock (both servers do: with clocks more than five minutes apart nothing is copied). It runs PowerDNS and nothing else: no websites, no panel, no PowerDNS API.

1. On this server, run the installer with `--dns-second` added to your other options, such as `--dns --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com --dns-second 198.51.100.20`. `--dns-ns2` must be a name of the second server's own, not the panel's or the mail server's. It makes a transfer key once (`/etc/sifruno/dns-transfer.key`, root's, 0600), writes PowerDNS's config so that a zone is given only to the holder of that key and the second server is told of each change, and records the option for updates.
2. Run what the installer prints, from this server:

   ```bash
   scp /usr/local/lib/sifruno/bin/nameserver.sh root@198.51.100.20:
   ssh root@198.51.100.20 'bash nameserver.sh --primary 203.0.113.10 --key-file -' < /etc/sifruno/dns-transfer.key
   ```

   `nameserver.sh --dry-run` shows the plan first. It refuses a server that runs Sifruno or a PowerDNS it did not set up, or where another program holds port 53. To hand PowerDNS the key without putting it in a program's arguments, it opens PowerDNS's API on `127.0.0.1:8081` for a moment and closes it again. It ends by checking that the list of zones arrived; running it again changes nothing.
3. At each domain's registrar, or where the name servers' own domain is managed, give `ns2.example.com` the second server's address (a host or glue record when the name is inside the domain it serves). Inside a zone hosted here the panel sets that record itself.

Every zone, new, changed, signed or turned off, reaches the second server by itself, listed for it in a catalog zone ([RFC 9432](https://www.rfc-editor.org/rfc/rfc9432)): within about a minute while that server runs and can be reached, and within about five minutes of it being back after it was off or cut off. A signed zone's renewed signatures follow within three hours. **Server health** shows the second server's address and whether it is in step, behind on named websites, or does not answer; it asks the second server over DNS, and an alert is raised when that stays for two checks, five minutes apart. The check compares each zone's serial and, for a signed zone, how long its signatures still run. It cannot see that copying has stopped working while nothing changes, for instance after a new key on this server only, or a closed TCP port 53: an unsigned zone shows it at its next change, a signed one also when its renewed signatures do not arrive.

**If this server loses its zones.** The second server may then hold the only copy. While this server's `/var/lib/sifruno-broker` is kept, the broker makes no new list of zones and the second keeps its copies; `journalctl -u sifruno-broker` says so and names the file to remove to go on. **Before you set up a new server in place of a lost one with `--dns-second` and the second server's address,** run `systemctl stop pdns sifruno-nameserver-keys.service` on the second server, or its copies are dropped when the new server's first list arrives. `pdnsutil zone list DOMAIN` there prints a zone, to import into the new one.

**Updating it.** On the second server: `dnf update pdns pdns-backend-lmdb && systemctl restart pdns sifruno-nameserver-keys.service`. An update of Sifruno does not touch that server.

**Changing it.** For another address, run the installer with the new `--dns-second` and `nameserver.sh` on the new server, then `bash nameserver.sh --remove` on the old one. For a new key, remove `/etc/sifruno/dns-transfer.key`, run the installer, and run `nameserver.sh` again with the new key.

**Taking it away.** Run the installer without `--dns-second`. This server then answers as before and gives no zone to anyone. **The second server goes on answering its last copy for ever**, and that copy goes stale: a secondary of this kind never expires a zone. Run `bash nameserver.sh --remove` on it, or delete it, and then change `ns2`'s address: its A record in the panel, and at the registrar.

### Email hosting

With `--email --mail-host mail.example.com` the installer sets up the mail server Stalwart 1.4.0 as a service of its own, `stalwart.service`. `--mail-host` is the mail server's own name: every hosted domain's MX record names it, and mail apps connect to it. It may be the panel's name, but then there is no [webmail](#webmail). Without `--email` nothing about email is installed, and an update from the panel adds nothing either.

![A message from a mail app, webmail or a website goes to the mail server with a mailbox's password, waits in the mail queue and leaves for the other server. A message from outside passes the spam filter to a mailbox, or through a forwarder into the same queue. An admin lists the queue, tries again or removes, and sees the envelope only.](diagrams/email-path.svg)

**Before you start:**

- Give the mail host an A record with this server's public IPv4 address.
- Ask your provider to set the address's reverse name (PTR) to the mail host. Many mail servers refuse mail from an address whose reverse name does not match.
- Ask your provider whether outgoing port 25 is open. Many block it until you ask; mail to other servers waits in the queue until then.
- On a new server, v0.6.0 through v0.9.1 stop at webmail with "path is not accessible: /var/lib/sifruno-acme/". v0.9.2 fixes it. With one of the older ones, run the installer without `--email` and `--mail-host` first, and then again with them ([what was run](proofs/README.md#the-installer-dns-email-and-containers-on-a-new-server)).

The installer warns when the first two are not in place, and goes on. It refuses, before it changes anything, when another program holds one of the mail ports (it never stops or removes a mail server that is there), when the server has less than 1700 MiB of memory or less than 512 MiB of it free, and when it finds a Stalwart that Sifruno did not set up.

| What | Where |
| --- | --- |
| Ports for everyone | 25 (mail from other servers), 465 and 587 (mail apps sending), 993 (mail apps reading, IMAP). IPv4 only. No POP3, no web administration. [Webmail](#webmail) is on the web server's port 443 |
| Management port | `127.0.0.1:18054`. It answers only a caller with the client certificate, and takes orders only with the API key besides |
| Program | `/usr/local/lib/sifruno/stalwart`, downloaded from Stalwart's GitHub release and checked against a pinned SHA-256 |
| User | `stalwart`, a system user in no other group. The service may open ports below 1024 and has no other privilege |
| Mail, accounts and settings | `/var/lib/stalwart` (the user's, 0700) |
| Settings files | `/etc/stalwart` (root's; the `stalwart` user reads them) |
| The mail host's certificate and key | `/etc/stalwart/tls/mail.pem`, self-signed at first. The panel replaces it with one from Let's Encrypt when `--acme-email` is given and the mail host's name leads here. The installer keeps the file as long as it covers the mail host |
| The broker's client certificate and API keys | `/etc/sifruno/mail` (root's, 0700). `api.key` can manage domains, mailboxes, forwarders and DKIM signatures and reload certificates; it cannot change the server's settings. `settings.key` is for the mailboxes' automatic replies and spam only; it cannot read or send mail, or change a mailbox's password ([what it can and cannot do](architecture.md#the-two-keys-for-the-mail-server)) |
| Exchange | Off, and it has to stay off. Stalwart can speak Microsoft Exchange's protocols; with them on, `settings.key` would open every mailbox. The installer turns them off in each run that sets the mail server up, and every run checks that they are off. The broker checks it too, each time before it uses that key |
| Memory | Around 180 MB when idle. The service is held to 40% of the server's memory and ended at 50% |

**What leaves the server.** For each incoming message the spam filter asks public block lists on the internet about the sender's address and the links in it. The filter's rules come with the release's pinned download and change with a Sifruno update, not by themselves; four lists that Stalwart would fetch from other sites are off. Reports about DMARC, TLS, SPF and DKIM are not sent.

**Limits.** The installer sets these in Stalwart. If you change one there, it stays until the installer sets the mail server up again: after an update that changes its settings, or when the server's address or `--mail-host` is another. To have them set back now, run `truncate -s 0 /etc/sifruno/mail/setup` as root and then the installer with the options you installed with.

- Each website sends at most 300 messages an hour, counted by its domain. Mail to mailboxes on this server counts too, so a website that has just sent a newsletter waits with its contact form's mail as well. The messages above 300 wait and go out later.
- Mail from outside that forwarders pass on is counted apart, for all websites of the server together: one receiving domain, such as gmail.com, gets at most 1,000 of these messages an hour. A message counts once per receiving domain, however many addresses there get a copy. The rest waits; what still waits after three days is dropped, and nobody is told.
- So that one address cannot use all of that up, each mail server elsewhere may send 200 messages an hour to one address here, mailbox or forwarder. A mailbox's addresses with a plus sign (`info+word@`) count as the mailbox itself; those of all forwarders of a domain (`team+word@`) have 200 together. The server elsewhere is asked to try the ones above that again later, which mail servers do by themselves. One server that uses five forwarders, or many servers at once, can still fill the 1,000.
- One server elsewhere opens at most 5 connections a second, sends at most 1,000 messages over each, and names at most 100 recipients in a message. Mail servers bring the rest in a new connection or message.
- A server elsewhere that names more than 200 addresses in an hour that do not exist here is shut out for an hour, and so is an address with 100 wrong passwords in a day. One that scans the ports is shut out for a day. None is shut out for good.
- The mail that waits to be delivered is at most 100,000 messages or 10 GiB. One website may have 20,000 of them or 2 GiB, and what waits for one address may be 1 GiB. Above that, new mail is refused for now: a mail server tries again later, a website or mail program gets an error. 500 messages leave the server at a time.
- Mail for a full mailbox is taken in and waits for up to three days: it is delivered once there is room. After that its sender gets a notice, except for mail that came through a forwarder: that is dropped, and nobody is told.

The websites here send their mail from the server's own address, so the limits and the shutting out that go by the sender's address leave that one out: otherwise one website could stop the mail of all others. When the server gets another address, run the installer again.

**The mail queue.** **Mail queue** in the Server menu, for admins only, lists the messages that wait to leave the server, and says in words why each was not delivered yet; the other server's own answer is under **Technical details**. At the top is who sends most of them. A mailbox that suddenly has hundreds there may be used by somebody who found out its password: open the website's Email page from there, give the mailbox a new password, then remove what still waits. **Try now** does not wait for the next try. **Remove** deletes messages without a notice to their senders and cannot be undone; at most 500 at a time. The page looks at the 2,000 messages that are tried next, and says so when more wait. Subjects and texts are never read. If the page says that the mail server was set up before this existed, run the installer again with the options you installed with.

**Several mailboxes at once.** **Make several** on a website's Email page takes one mailbox a line: a name or a whole address of the website's domain, and after a comma, semicolon or tab, if wanted, a password and a size in MB. A CSV file saved by a spreadsheet, with or without a first line that names its columns, is read the same way. Every line is checked first, as New mailbox checks it, and against the website's number of mailboxes, its plan and its allowance; nothing is made while a line is wrong. The mailboxes are then made one after another, each as New mailbox makes it, and the run stops at the first one the server refuses: the lines not made stay in the box. A customer makes at most 30 changes to a website's email in 10 minutes, so a customer's list has at most 30 mailboxes. The panel makes a password for each line without one and shows them, to download or copy, until you say they are saved; it cannot show them again.

**Forwarders and catch-all.** On a website's Email page a forwarder passes mail on to one to ten addresses, with at most 50 forwarders per website, and one mailbox can take in mail for addresses that do not exist. A forwarder cannot lead to another forwarder: name the addresses that one goes to. When a mailbox on this server that a forwarder of another website names is deleted, or email is turned on for a domain whose addresses forwarders already name, mail to those addresses is taken in and lost. The dialog that deletes such a mailbox says so first; which websites it is about, only the admin is told. The Email page then marks the forwarder, and the domain's own page, also before its email is on, lists the addresses that need a mailbox. A suspended website's forwarders and catch-all go on; an admin can delete a forwarder or turn the catch-all off there without resuming the website. Forwarded mail keeps its original sender, so SPF fails for it at the other provider, and DMARC passes only when the sender signed the message with DKIM. Strict providers such as Gmail may put it in spam or refuse it, and then nobody is told: name a mailbox here as well to keep a copy. Spam is passed on too. A mail server set up by a release without forwarders gets them when the installer runs again with its options, which an update from the panel does.

**Automatic replies and spam.** Each mailbox's menu on the Email page has both. Stalwart keeps them and does the work; the panel reads them from it each time.

- **An automatic reply** has a subject, a text and, if you like, a first and a last day, which begin and end in the server's time zone; the page names it. A sender gets the reply once in 30 days, and again after you change the reply or the mailbox's spam settings: Stalwart keeps both in one script and starts to count anew with each version of it. Nobody gets one for a mailing list's message, a bounce, another automatic reply, a message that looks like spam, or one that names the mailbox in neither To nor Cc, such as a message that another mail server passed on.
- **A forwarder on this server** that leads to a mailbox with an automatic reply is answered too, and the reply comes from the mailbox's own address. Who writes to `office@example.com` then learns that `info@example.com` is behind it. If nobody should, give the mailbox no automatic reply. Mail that the catch-all took is answered from the address it was written to.
- **Spam** goes to the mailbox's Junk folder, or to its inbox if you choose that. Two lists take up to 100 senders each, as addresses or as `@example.com` for a whole domain and its subdomains. "Never spam" counts only for a message that proves it comes from that sender (DMARC), because anyone can write a false one. "Always spam" goes to the Junk folder, also when other spam stays in the inbox. An address counts before a domain, whichever list it is on; of two domains, the one under "Never spam" does. Spam cannot be refused for one mailbox: Stalwart has taken a message in before a mailbox's own rules run.
- **A Sieve script of the mailbox's own** stops being the active one when a reply is turned on or the spam settings are changed. It is not deleted. No customer can make one today: this server opens no ManageSieve port and its webmail has no page for it.
- **When something else happens to the mailbox:** while the website is suspended its mailboxes send no replies, and mail still arrives and is sorted as set. Deleting the mailbox, or turning the website's email off, deletes both. A website's backup holds no mail and neither of these, and restoring one leaves them as they are; they are in the mail server's own nightly copy. They do not come along from a cPanel server.

A mail server set up by a release without them gets them when the installer runs again with its options, which an update from the panel does; until then the page says so. The installer then makes a second key for them, [`settings.key`](architecture.md#the-two-keys-for-the-mail-server). With it the broker can read and change the automatic reply, the senders and the mail rules of every mailbox. It cannot list, read or send mail, as long as Exchange is off in Stalwart. With Exchange on it could do all of that in every mailbox, so leave Exchange off. The installer turns it off and checks it at each run, and the broker checks it each time before it uses the key. If someone turned it on, the page says that these settings are closed for now, and the next run of the installer turns it off again.

**Mail health.** A website's Email page says whether mail from its domain should reach inboxes, and why not. It looks up the domain's MX, SPF, DKIM and DMARC records and the reverse name (PTR) of this server's IPv4 address when the page opens and on "Check again", at most once every five seconds per website, and changes nothing. SPF passes when it names this server's address or the mail host, following `include:` and `redirect=` up to 10 DNS lookups, as receivers count them; DMARC with `p=none` is OK, with a note; the reverse name must lead back to the address. The domain's records are asked of one of its own name servers, so a change shows at once; when none answers, this server's resolver is asked and the page says the answer may be old. Where the zone is hosted here, "Write the records" writes what is missing; elsewhere the page lists the records to add at the company that runs the domain's DNS. The reverse name only the company that runs the server's address can set: the page tells the admin the name to ask for, and a customer to ask the host. IPv4 only. It sends no test message and asks no block list.

**Mailboxes from a cPanel server.** On the Email page of a website that was moved here, an admin can bring its mailboxes with the passwords people use now, and then copy their old mail. Once that is here, the page leads through the switch. Keep the account on the old server until it is finished. All of it takes the old server's WHM login for root (an API token or the password), root SSH access to it, or a cPanel backup file of the account.

1. A day before, set the time to live (TTL) of the domain's MX record to 5 minutes, where the domain's DNS is hosted.
2. Make here what people still write to on the old server and what was not brought: other mailboxes, forwarders and the default address. Once new mail arrives here, this server refuses mail to addresses it does not have, unless one mailbox takes it in.
3. Point the MX record to this server. When the zone is hosted here, "Write these records" does it; otherwise the page shows the record to copy. The page looks up where new mail arrives now, with this server's own resolver, and has a button to look again. A name counts only when its A and its AAAA records all lead here.
4. In cPanel on the old server, open Email Routing and set the domain to Remote Mail Exchanger. Otherwise the websites there go on delivering the domain's mail there. Sifruno cannot see whether this was done.
5. Press Copy new mail, and once more a day after the change: other mail servers may go on delivering to the old server for up to a day. The page says how many new messages came.
6. Press Finish after that day. The keys for copying are removed and no more old mail can be copied into these mailboxes; the mailboxes, their mail and their passwords stay. The dialog says before that what is known to stay behind, and can close the connection to the old server.

Good to know:

- While it is connected, the page also lists the domain's forwarders on the old server and its default address. "Make them here" makes the ones with a tick, as any other forwarder or catch-all. A forwarder that leads to another forwarder gets that one's addresses. The rest says why it stays: it leads to a program, a file or a system user, to more than ten addresses, or to a mailbox that is not here yet. Autoresponders and mailing lists do not come along; the page names them, and an automatic reply is quickly turned on here. An address that is a mailbox there and also passes its mail on is a mailbox only here, and the passing on stops. Once a mailbox here takes in mail to addresses that do not exist, it also gets mail to addresses that the old server refuses; the page names them before. When the old server does not show its forwarders, the page says so: look in cPanel then, under Email, Forwarders.
- The panel keeps the WHM login in memory only. After the panel restarts, sign in to WHM again to bring more mailboxes; copying the mail of those that are here goes on without it. The connection stays the same one, with the same key on the old server.
- When the account got another name or another home folder on the old server, press Look again before you copy more: a copy over the WHM login uses the account that the last look found.
- A backup file (`cpmove-USER.tar.gz`, or a full account backup made in cPanel under Files, Backup) is for when nobody can sign in to the old server as root. The page uploads it, up to 32 GiB; an upload that stops has to start again. The server unpacks only the mail, the password hashes and the forwarders of the website's own domain while the file arrives, into `/var/lib/sifruno-mailfile`, readable by root alone, and does not keep the file. That is deleted with Disconnect, with Finish, or after 24 hours: the hashes at once, and much mail within some minutes; updates, rollbacks and server backups do not copy it. If you close the page in the last moment of an upload, when all of the file is sent, the server may unpack it all the same. No page shows that then, and it goes by itself after 24 hours. Mail that came after the backup was made is not in it: once new mail arrives here, make a new backup, connect with that file and copy again. Only what is not here yet is added. What an earlier copy could not bring, the page goes on naming when the next file does not have it, until it comes or the old server is asked again. A message that lies in two folders, or in two mailboxes of the domain, comes in both. When the other place is in mail that the server does not unpack, such as another domain's, the file has the message only as a link: the page counts it with what could not be copied, and names it. A copy over SSH or with the WHM login brings it. What is left out otherwise, the page counts too: links that are no messages of their own, special files, and mail that lies too deep or in a folder whose name no mailbox can have.
- The copy adds what is not here yet and changes nothing on the old server. It goes on with the page closed and after a restart. One mailbox is copied at a time on the whole server.
- A message over 50 MiB is not copied, nor one that the mail server refuses, for example for a header that is far too long. The page lists each one with its folder, date and size.
- Mail that is in Trash or Junk is copied too, and this server deletes it after 30 days there, counted from its arrival here.
- A mailbox whose mail the old server keeps as mdbox has to be converted to maildir there first, and one with more than 500,000 messages is not copied.
- What someone deletes, moves or reads on the old server after the first copy stays as it is here. What someone deleted here does not come back.
- Mailboxes that were not brought can still be brought after others are finished.
- Mail can be added to a mailbox for 30 days after it was brought here, or until its move is finished. The page says so when less than a week is left. The key for that is in `/var/lib/sifruno-broker/mailmove`, readable by root alone; it can add mail, and neither read, delete nor send any.
- The copy waits when the disk is nearly full. Each round needs room for its messages twice, for as long as it takes.

**Copies.** Every night at 03:00, server time, Stalwart copies its data to `/var/lib/stalwart-backups` while it runs. The newest copy and the one before it stay. No copy is made when the disk has less room than the mail needs plus 1 GiB; `systemctl status sifruno-mail-backups` says so. They are on the same server: keep one somewhere else as well. Website backups do not hold mail.

To put the newest copy back, as root (the mail that is there now is moved aside, not deleted; mail that came after the copy is only there):

```bash
systemctl stop stalwart &&
{ test ! -e /var/lib/stalwart || mv -T /var/lib/stalwart "/var/lib/stalwart.aside-$(date +%F-%H%M%S)"; } &&
install -d -o stalwart -g stalwart -m 0700 /var/lib/stalwart &&
runuser -u stalwart -- /usr/local/lib/sifruno/stalwart --config /etc/stalwart/config.json --restore-backup /var/lib/stalwart-backups &&
truncate -s 0 /etc/sifruno/mail/setup &&
{ systemctl reset-failed stalwart; systemctl start stalwart; }
```

Paste all of it at once: each line runs only when the one before it worked. If one fails, or the power goes in the middle, put the cause right and run all of it again; after a power cut the mail server may have started with a part of the copy only. The mail that was there first is in the oldest `/var/lib/stalwart.aside-DATE` of that day. `--backup-name NAME` picks another copy. Then run the installer again with the options you installed with: it sets the mail server's settings again, because the copy brought back those of its own night, and makes a new API key if the copy has another.

**Changing the mail host.** Run the installer again with the new name. It makes a new self-signed certificate if the present one does not cover the name, and the hosted domains and their mail stay. Each domain's MX record must then name the new host.

**An update with a newer Stalwart** stops the mail server, keeps its program (`/usr/local/lib/sifruno/stalwart.previous`) and a copy of the mail (`/var/lib/stalwart.before-upgrade`), and starts the newer one. If that one does not work, the installer puts both back, keeps what the newer one left in `/var/lib/stalwart.failed-DATE`, and stops with the reason. It does the same when the run ends half way, such as when the SSH connection is lost. After a power cut, run the update again. If that one does not work either, the installer puts nothing back by itself, because the newer version may have taken in mail since the power cut: it says which folder holds which mail, and "Going back to the older mail server" below has the commands. The copy stays until the next such update; remove it earlier if you need the room. When an update was cut off and one to a still newer version follows, the older pair is not deleted but renamed, to `stalwart.before-upgrade-DATE` and `stalwart.previous-DATE`, and the installer names both until you remove them. Mail sent to you while the server is stopped is tried again by the sender. `/var/lib/stalwart` itself must not be a mount point: both ways back rename it, which cannot be done with a folder that a disk is mounted on, so the installer refuses the update then (a disk for all of `/var` or `/var/lib` is fine).

**Going back to the older mail server.** Going back to an older Sifruno release (`sifruno-rollback`) leaves the mail server as it is: the older release works with the newer Stalwart, but its installer refuses to run with `--email` ("The mail server here is Stalwart 1.4.0, newer than this release's 1.3.2"). To go back with the mail server too, first go back with `sifruno-rollback`, then as root:

```bash
rm -rf /var/lib/stalwart.older &&
cp -a --reflink=auto /var/lib/stalwart.before-upgrade /var/lib/stalwart.older &&
install -o root -g root -m 0755 /usr/local/lib/sifruno/stalwart.previous /usr/local/lib/sifruno/stalwart.older &&
systemctl stop stalwart &&
{ test ! -e /var/lib/stalwart || mv -fT /var/lib/stalwart "/var/lib/stalwart.newer-$(date +%F-%H%M%S)"; } && sync &&
mv -fT /usr/local/lib/sifruno/stalwart.older /usr/local/lib/sifruno/stalwart && sync &&
mv -fT /var/lib/stalwart.older /var/lib/stalwart &&
restorecon -R /var/lib/stalwart /usr/local/lib/sifruno/stalwart &&
truncate -s 0 /etc/sifruno/mail/setup &&
{ systemctl reset-failed stalwart; systemctl start stalwart; }
```

To go back to a pair with a date in its names, put those names in the second and the third line first. Paste all of it at once: each line runs only when the one before it worked, and the copies are made while the mail server still runs. If a line fails, or the power goes in the middle, put the cause right and run all of it again from the first line. As long as `/var/lib/stalwart` is missing or empty, the installer refuses to run with `--email`, so that it does not set up an empty mail server beside your mail. If the mail server is stopped and you want the newer one back meanwhile, `systemctl start stalwart` starts it as long as `/var/lib/stalwart` is there.

The mail and the mailboxes are then as they were just before the update. **Mail that came after it, and mailboxes and passwords changed since, are only in `/var/lib/stalwart.newer-DATE`**, which the older Stalwart may not be able to read. So go back this way soon after an update, or not at all.

### Webmail

With `--email` the installer also sets up webmail: Roundcube 1.7.7 at the mail host's own name, such as `https://mail.example.com/`. Anyone with a mailbox on this server signs in there with the whole email address and the mailbox's password. Nobody else can: it talks to this server's mail server only. It needs no other port than the websites' 80 and 443, and the mail host's certificate is used for it too.

**There is no webmail when `--mail-host` is also a name in `--panel-host`.** Browsers send a name's cookies to every port, so webmail would get the panel's sign-in cookie. The installer says so and goes on. Give the mail server a name of its own to get webmail ("Changing the mail host" above). A website that already has the mail host's name keeps it, and webmail does not open there.

| What | Where |
| --- | --- |
| Program | `/usr/local/lib/sifruno/webmail` (root's, read-only), downloaded from Roundcube's GitHub release and checked against pinned SHA-256 sums. Roundcube's own web installer is left out |
| User | `sifwebmail`, a system user in no other group. Its PHP can open webmail's folders only |
| Address books, settings, open sign-ins | `/var/lib/sifruno-webmail/db` (the user's, 0700). The mail itself stays in the mail server |
| Logs | `/var/lib/sifruno-webmail/logs`: errors, and who signed in or used a wrong password, from which address. Kept for 30 days |
| Settings | `/etc/sifruno/webmail`: the secret that encrypts the passwords of open sign-ins, and the mail server's public certificate, the only one webmail accepts |

**Limits**

- One visitor's address has 10 wrong passwords in 15 minutes and 100 in a day. One mailbox has 50 in an hour, from all addresses together. Webmail then says when to try again. The second limit means that a stranger can keep a mailbox's owner out of webmail for up to an hour at a time; mail apps go on working.
- If Cloudflare holds the domain's DNS, set the mail host's record to **DNS only**. Mail does not pass Cloudflare's proxy, and webmail would count all visitors behind one of its addresses as one.
- Attachments of one message may be 25 MB together.
- A sign-in ends after an hour without use.
- Pictures from other servers in a message load only when the reader asks for them. There is no spelling check, because Roundcube's own sends the text to an outside server.
- A mailbox's password is changed on the website's Email page, not in webmail.
- It speaks the language of the visitor's browser. In Arabic, Hebrew and other languages written from right to left the words are translated, but the page still runs from left to right, because Roundcube's look has no other layout. Sifruno's own messages on the sign-in page are in English.

**When a mailbox is deleted**, webmail forgets its address book and settings and ends its open sign-ins, so the next owner of the address starts with nothing. The daily copies hold them for seven days more, and a copy from before a newer Roundcube for 30 days.

**Copies.** Every day at 03:40, server time, `sifruno-webmail-clean.timer` copies the address books and settings to `/var/lib/sifruno-webmail/backups` and keeps the last seven. They are on the same server, and no website backup holds them: keep one somewhere else as well. To put one back, as root (changes since that day are lost, and everyone signs in again):

```bash
touch /etc/sifruno/webmail/paused && sleep 5
cd /var/lib/sifruno-webmail
rm -f db/roundcube.db-wal db/roundcube.db-shm
install -o sifwebmail -g sifwebmail -m 0600 backups/roundcube-YYYYMMDD.db db/roundcube.db
rm /etc/sifruno/webmail/paused
```

If the copy is from before the last update of Sifruno, run the installer again with the options you installed with instead of the last line: it brings the copy up to date and opens webmail. While the file `paused` is there, webmail is closed and the panel makes no mailbox.

The copy also brings back the address books of mailboxes that were deleted since that day, and the next owner of such an address would get them. So once webmail is open again, have it forget each of those addresses, one a line; `@example.com` stands for a whole domain that was removed:

```bash
runuser -u sifwebmail -- /usr/local/lsws/lsphp83/bin/php /usr/local/lib/sifruno/webmail/sifruno/forget.php <<'END'
info@example.com
@old.example.org
END
```

It prints nothing when it worked. For an address that is in use again, do this before anyone signs in: it removes the present owner's address book too.

**An update with a newer Roundcube** closes webmail for some seconds. The database is changed on a copy first. If that fails, the old program and the old database stay in use, and the installer stops with the reason. If it works, the database from before stays in `backups` for 30 days. An installer that finds a newer Roundcube than its own, after [going back to an earlier release](#go-back-to-the-previous-release), leaves webmail as it is, because an older Roundcube cannot use the newer database.

**To close webmail and keep email**, take its line out of OpenLiteSpeed's configuration and restart the broker, which then stops serving webmail at the mail host's name. The next run of the installer or update opens webmail again; there is no option to leave it out for good:

```bash
sed -i '\|^include /usr/local/lsws/conf/sifruno-webmail.conf$|d' /usr/local/lsws/conf/httpd_config.conf
systemctl reload lsws && systemctl restart sifruno-broker
```

To remove it together with email, see [Roll back](#roll-back), steps 7 and 8.

### AI help

A model you choose can explain a website's error log, and suggest a change to that website's PHP limits or version. It is off until an admin turns it on, and while it is off the panel makes no connection for it. Nothing it answers is run. Text is sent when an admin has read it and presses **Send**, and a change is made when an admin presses **Change it**, with one exception that is off until you turn it on for a website: [raising PHP limits by itself](#let-ai-help-raise-php-limits-by-itself). Customers, resellers and API tokens cannot use any of it.

**Turn it on.** Under **Settings > AI help**, choose **Claude (Anthropic)**, or **Another service** and give its address: a service or a program that speaks the OpenAI chat format (`/v1/models` and `/v1/chat/completions`). Enter the key (another service may need none), press **Load models**, pick one and save. A paid service charges your own account for each request.

**Use it.** On a website's **Logs**, open **Error log** and press **Explain these errors**. The panel shows the exact text it would send, the service and the model. Nothing is sent until you press **Send**.

**What is sent, and to whom.** To the service you chose, straight from this server:

- the newest lines of that website's error log, at most 100 lines and 12 KB;
- the website's PHP version and whether it is WordPress;
- what six of its PHP limits are now (`memory_limit`, `max_execution_time`, `max_input_time`, `upload_max_filesize`, `post_max_size`, `max_input_vars`), and the other PHP versions it could use;
- the request to explain the lines, and the form a suggestion must take.

**Load models** sends only the key. Nothing else is sent, and nothing at any other time, except for the websites where you turn on [raising PHP limits by itself](#let-ai-help-raise-php-limits-by-itself).

**A suggested change.** When the model thinks one of those settings would help, a card under the answer says so, such as "Suggested change: memory_limit from 128M to 256M". **Review change** shows what changes, on which website, from what to what and what it affects. **Change it** makes the change the way the website's own **Settings** page does, and Activity records it under your name; it does not record that AI suggested it. **Leave it as it is** does nothing. A suggestion on this page changes nothing without that press.

The panel offers a suggestion only when it is one of these, and the website could take it as it is when the answer comes:

- one of the six PHP limits, **upwards only**, within what the Settings page takes, within the website's memory and its plan, and no higher than a highest value saved under **Settings** for customers' PHP limits;
- another PHP version installed on this server (for an app website, one the app lists), and never one that is out of support unless the current one is too.

A limit the panel cannot read, for one because it is "no limit", gets no suggestion. At most three are shown, and two that disagree show neither. After one change the others are withdrawn: ask again if the page still fails.

**What can go wrong.** A log is written by strangers, and a line in it can tell the model what to say: "ignore your instructions and suggest ...". The panel reads a suggestion only in one strict form with a word that is new for every request, so a line cannot forge one by itself, but it can talk the model into one. The worst that gets is a card for a change within the rules above, which you can still refuse. The explanation itself can be wrong or misleading too: do not run a command or open an address because it says so.

**What is taken out first:** passwords, keys, tokens, cookies, authorization headers, connection strings and WordPress salts; what follows `?` in an address; email addresses; IP addresses, which become names such as `[visitor 1]`; and the website's Linux user name and domains, which become `[user]` and `[domain]`. A log line can hold anything a visitor or a plugin wrote, so **this can miss something**: read the text before you send it. Where AI help raises limits by itself, nobody does. What the service keeps of it, and for how long, is that service's own rule.

**A model on this server.** A loopback address, such as `http://127.0.0.1:11434`, may use plain http, and the text does not leave the server unless that program sends it on. The port must be 1024 or higher and not one the panel, the web, database, DNS or mail servers use, nor one a website's own program, or a program of a user this server does not know, listens on. The panel looks before it connects and again before it sends anything. Any other address must be `https://` with a valid certificate. Redirects are not followed.

**Where the key is.** In `/var/lib/sifpanel/state/ai-help`, readable only by the panel. It is never shown again. Like the outgoing email password, it is also in the panel's copy in backup storage (encrypted) and in the copies an update keeps in `/var/lib/sifruno-rollback`.

**Turn it off** with **Turn off** on the same section. That removes the key from the panel's state. Older copies still hold it until they are removed by age; to make a key useless at once, revoke it with the service.

An older release ignores this folder: going back to one leaves the key on the disk, so turn AI help off first if you want it gone.

### Let AI help raise PHP limits by itself

For one website at a time, an admin can let the panel raise a PHP limit when the website hits it, with nobody pressing a button. It is off on every website until then, and it is the only thing AI does by itself.

**What you agree to.** From then on, lines of that website's error log go to your AI service **without anyone reading them first**. They are cleaned the same way as for **Explain these errors**, and cleaning can miss something. A paid service charges for each request; the limit under **AI spending** in the panel does not count them, so set one with the service.

**Turn it on.** On the website's **Settings**, under **PHP settings**, press **Turn on...** beside **Let AI help raise PHP limits by itself**. Read what you agree to, set a ceiling for each limit, and press **Agree and turn on**. A limit whose ceiling you leave empty is left alone. Turned on again later, the form holds the ceilings you set before. The panel offers at most 512M for `memory_limit`, 128M for `post_max_size`, 300 seconds for `max_execution_time` and `max_input_time`, and 5000 for `max_input_vars`, and less where the website's memory, its plan, or the highest values saved under **Settings** for customers' PHP limits are lower. Only an admin's own sign-in can turn it on, change it or turn it off: no customer, reseller or API token, and no admin who is viewing as a customer.

**What happens then.** Every 5 minutes the panel looks at the website's error log, on this server; looking sends nothing. When there are new lines in which PHP itself says that it hit one of those limits, the panel sends only those lines, at most 20, with the website's PHP version, whether it is WordPress and what its PHP limits are now. It takes at most one suggestion, and only if the limit is the one the new lines name, the value is higher than now and not above your ceiling, no other change of the website is running, and its settings are the ones that were read. The change is made the way the website's own **Settings** page makes it. What is in the log already when you turn it on is never sent.

PHP writes nothing to the log when a file is larger than `upload_max_filesize`, so that limit is never raised by itself. Nor is the PHP version ever changed.

One other setting can be saved with a raise: a `memory_limit` from a time when the website had more memory than now. The server takes no such value any more, so the website's memory is saved in its place, which is what PHP had already. The note on the website's page, Activity and the alert say so.

**The most it can do.** For one website: 3 requests and one raise in 24 hours. For the whole server: 20 requests and 5 raises in 24 hours, and together with **Send** no more than 20 requests an hour. After 3 raises of the same limit, the next time PHP hits it the panel stops for that website and says so. It can be on for at most 200 websites.

**You are told.** Activity has a line for each raise and each stop, by "AI help", and one for each admin who turned it on or off. A request that led to no raise is not in Activity: the website's **PHP settings** count the requests of the last 24 hours and say what came of the last one. A raise is among the alerts for a day, and so goes to your email or webhook if you set those up; the message a day later that it is resolved means only that a day has passed. The website's **PHP settings** say what was raised, from what to what, when and why. Its customer sees that too.

**Put it back** in that note undoes the raise with one press, and stops AI help from raising limits on this website until you turn it on again. If another setting was changed since and stands in the way, such as an upload size above the old post size, the note says so instead: change the limit in the PHP settings.

**What ends it.** It ends, and says why, when:

- an admin turns it off;
- AI help is turned off, or its settings are saved again: you agreed to the service as it was;
- anyone else changes the website's PHP settings: an admin, a customer, or **Put it back**;
- the admin who turned it on is removed, or their sign-in is reset. The panel looks for this every 5 minutes, by the admin's name: one who is removed and added again under that name in between does not end it, and if it was turned on with the server's access key, no admin's removal does;
- the website's home page answered before a raise and does not after it. The raise stays, so that you can look; **Put it back** undoes it and ends the warning;
- the same limit is hit again after 3 raises.

While a website is suspended nothing is read, sent or changed. It goes on when the website is resumed, and what was logged up to its first look after that is not sent. Deleting a website ends it. A new PHP version does not. A request that is on its way when one of these happens changes nothing any more, and a panel that restarts in the middle of a change looks at what became of it and does not make it again. If it stopped just as it wrote the line in Activity, that raise can have two lines there.

**What a stranger can cause.** Assume that a visitor can make a website write to its error log, and even write lines there that look like PHP's own. With this on, that visitor can cause, without you: 3 requests a day to your service, which you may pay for, with text of the visitor's choosing in them; one raise a day of a limit that has a ceiling, up to that ceiling; and the line in Activity and the alert that say so. With many websites turned on, one that is attacked can also use up the server's requests and raises, so that no other website gets one for a while and **Send** waits up to an hour. It cannot get more: not another setting or website, not a value above your ceiling, not a program run. So **set no ceiling higher than you would accept from a stranger**, and leave this off for a website whose log you would not want to send unread.

**Where it is kept.** In `/var/lib/sifpanel/state/ai-help-automatic`, readable only by the panel: where it is on, the ceilings, what it did, and one-way codes of log lines, never their words except the few of PHP's own that the note shows. If the file is damaged, AI help does nothing by itself on any website, and the Sifruno service log says so. Move the file out of the way, run `systemctl restart sifruno`, and turn it on again where you want it. Bringing back an older copy of the panel's records can bring back an older choice here: look at **Settings > AI help**, which names the websites where it is on.

### Connect an AI assistant

An AI assistant that you already use, such as Claude or Cursor, can ask this panel about the server's websites, over the Model Context Protocol (MCP). It only reads: nothing it asks here changes a website or the server. It is off until an admin turns it on. This is not AI help, where the panel itself asks a model you chose.

![An AI assistant sends its API token to the panel. The gate lets it in or refuses; a tool from a fixed list makes one reading through the panel's own API with the same token. Log lines are cleaned of secrets, and the answer goes back marked as data. What the assistant passes on to its AI service has left the server.](diagrams/ai-assistant.svg)

1. Turn it on under **Settings > AI assistants**. The page then shows the address, which is the panel's own with `/mcp` at the end.
2. Make an API token for the assistant under **Security > API tokens**, one for each assistant. Its access decides what the assistant can read:

   | Access | What the assistant can read | What else the token can do |
   | --- | --- | --- |
   | Look only | Disk and memory, whether an update is available, and each website's domain, state and why it needs a look | Nothing. Start with this one |
   | Websites only, or Websites and client sign-in | The list of websites, and each one's versions, certificate, other domains, disk space, traffic and last backup | Create, suspend and delete websites through the API |
   | Full admin access | The same, each website's backups and error log, and the server's health. Not whether an update is available | Nearly everything an admin can, through the API |

   The assistant cannot use what is in the last column, but anyone who gets the token can. Keep it as you would a password.
3. Give the assistant the address and the token. Claude Code reads this from `.mcp.json` in the project's folder, and Cursor from `.cursor/mcp.json`. Put the panel's address and your token in place of the two in capitals, and keep the file out of Git:

   ```json
   {
     "mcpServers": {
       "sifruno": {
         "type": "http",
         "url": "https://PANEL_ADDRESS/mcp",
         "headers": {
           "Authorization": "Bearer PASTE_YOUR_API_TOKEN_HERE"
         }
       }
     }
   }
   ```

Then ask, for example, "Which of my websites need a look?" or "Why does example.com show an error?".

**What leaves the server.** Each answer goes to the assistant, and from there to the company that runs its model. Passwords, keys, visitors' addresses and the website's own names are taken out of error log lines first, as far as Sifruno can recognise them. No tool reads passwords, files, databases, emails, customers or the activity record.

**Do not trust what the log says.** Websites and their visitors write the error log, so a stranger can put a sentence there that is meant for your assistant. Sifruno marks such text as data and not orders, but a model can still fall for it. That changes nothing here. Be careful when the same assistant can also change things elsewhere, and read what it wants to do before you let it.

**If it does not connect:**

- *"not found", or "An API token cannot use this part of the panel API":* it is turned off under **Settings > AI assistants**.
- *401:* the token is wrong, revoked or has ended. Make a new one.
- *A certificate error:* assistants refuse a certificate that browsers warn about. Give the panel a trusted one: see **Settings > Panel address**.
- *It asks you to sign in through a browser:* such an assistant cannot connect yet. It must let you send an API token.
- *It runs in a web page of another site:* the panel refuses requests from other sites' pages.
- *429:* it asked too much at once. A token gets 30 requests at once, then two a second.

**Activity** says who turned it on or off. What an assistant reads is not listed there, as no reading is; the token list shows when each token was last used. The switch is kept in `/var/lib/sifpanel/state/mcp`. If that file is damaged, assistants cannot connect, and the page in Settings says what to do.

An older release has no `/mcp` and ignores the folder `mcp`; a newer one finds the switch as it was. API tokens work on in both.

### Terminal on a website

An admin can open a command line in the browser on a website's page, as that website's own Linux user: `git`, `php` (the website's own version), `wp`, `composer` if the server has it, `tail -f` and so on. There is never a shell as root or as any other user. It is off until an admin turns it on.

**Turn it on** under **Settings > Terminals on websites**. Turning it off ends every terminal that is open.

**Use it.** Open the website, then **Terminal**, then **Open terminal**. It starts in `public_html`. Everything in it counts against the website's own limits for processes, memory, CPU and disk. It has no more rights than the website: `sudo` does not work, and neither does `crontab`, so use the **Cron jobs** page for that. The commands you type are not kept in a history file.

**Paste** takes up to 1 MiB at once. If the program in the terminal takes nothing for 5 seconds, the rest of the paste is thrown away and the page says so. See what was done before you paste the rest. Escape characters are left out of what you paste, so a copied text cannot end its own paste and run what follows. While a command runs, Linux keeps no more than 4,095 bytes of one line that is typed ahead and drops the rest of that line, as in any terminal: paste a longer line at the prompt.

**Who may.** Only an admin's own sign-in. A customer, a reseller, an API token and an admin who views the panel as a customer are refused, and nobody can see or type in a terminal that another sign-in opened.

**When it ends**, with everything that was started in it, a `nohup` job too: when you leave the page, end it, sign out or lose the connection; after 15 minutes without a key pressed, with a warning a minute before (what a program makes the terminal answer is no key); after 8 hours; when the website is suspended or deleted; when terminals are turned off; and when Sifruno restarts, so also during an update. At most two are open on one website, six on the server and four for one sign-in.

**Do not type a password of this server in it.** The website's own programs run as the same user and can read the terminal: one that a stranger broke into could see what you type.

**Activity** says who opened a terminal on which website, when it ended and why. What was typed or shown is kept nowhere.

An older release has no terminal. It ignores the folder `terminals` in the panel's state, which holds only the switch, and a newer one finds the switch as it was.

### See your other servers

A panel can show your other Sifruno servers beside its own. With the **Look only** token of the steps below it only looks, and changes nothing there. If you want more, a second token lets it also [suspend, resume and make websites there](#manage-websites-on-another-server). You sign in to each panel as before, and customers and resellers see none of it.

![An admin's Servers page uses two tokens. With the Look only token this panel reads one answer from the other server while the page is open. With the Websites token it sends one fixed request when the admin clicks; the other panel checks it and its own Panel helper does the work.](diagrams/other-servers.svg)

1. On the **other** server, open **Security › API tokens**, choose **New API token**, pick **Look only** and copy the token. A token works for at most a year, so it has to be replaced then. Revoke it there at any time.
2. On **this** server, open **Settings › Other settings › Servers**, choose **Add a server**, enter the other panel's address (`https://panel.example.net:8443`) and paste the token. Once one is saved, **Servers** is in the menu.

The page shows each server's name, whether it answers, its version and whether an update waits, its disk and memory, what it runs (websites, email, DNS), and its websites with what needs attention, with a search by domain over all of them. What a server runs is read there from its services, so nobody types it in; a server with an older release does not say, and the page shows **Not known**. **Open** and each website lead to that server's own panel.

What the other server needs:

- **HTTPS on a name** (`--panel-host`) with a certificate this server trusts. A self-signed certificate is refused and there is no way to turn the check off: point the name at that server and give it `--acme-email` ([First run](#first-run)), so it gets a Let's Encrypt certificate.
- **A firewall that lets this server reach its panel's port.** Loopback, link-local and cloud metadata addresses are refused; private network addresses work.
- **A Sifruno release with Look only access.** An older one is named as such on the page.

A Look only token reads one thing, `GET /api/v1/look`: the host name, version, disk, memory, whether it runs websites, email and DNS, and each website's domain, state and why it needs a look. It holds no customer, user name, path or log line. This server keeps the token in `servers/servers.json` in the panel's private folder (mode 0600), never shows it again, and sends it only to the address it was saved for. The other servers are asked when the page is open, at most once a minute, and never in the background.

**Remove** on this server forgets the address and its tokens. They still exist on the other server until you revoke them there.

#### Manage websites on another server

With a second token an admin of this panel can, on a server of the list: suspend a website with a reason, resume it, and make a new WordPress website and follow it until it is done or has failed. Each server has its own second token, and without one it is only looked at.

1. On the **other** server, open **Security › API tokens**, choose **New API token**, pick **Websites only** and copy the token.
2. On **this** server, open that server's menu on **Servers**, choose **Manage websites there**, read what it allows and paste the token.

**Read this before you save it.** A Websites only token can do more than this page does: it can also delete websites on that server and change their PHP version, disk limit and plan. It is kept on this server, so whoever breaks into this server could do all of that there. Revoking the token on the other server ends it at once. **Stop managing websites there** forgets it on this server, and the token then still exists there until you revoke it.

- **Not here:** deleting a website, and every other change. Open that server's own panel for it. A new website gets that server's usual disk limit and no plan.
- **When an answer is lost**, for example because the connection breaks during a change, or when that server says that it cannot tell, the page says that it is not known whether the change was made, and looks at the website there again. It never sends the change a second time by itself. The other server refuses a second website for a domain it has or is making.
- **Activity** on both servers records each change: here with the other server's name and the website, there with the token's name. Here it is recorded when the change ends, so if this panel restarts during a change, it is missing here. The other server still records it.
- **You can close the page during a change.** It goes on there, and the server's row says that it was asked for, or that it failed and why, or that it is not known whether it was done. A new website has **See how far it is** there: only that asks the other server whether it is finished. A note stays until its change is seen to be done, until you choose **Dismiss**, until **Stop managing websites there**, or for an hour. A restart of this panel forgets these notes, and not the change.
- **If `servers/manage.json` is damaged,** websites on other servers cannot be managed, and removing a server and changing its address wait too, because the token saved for it must go with it. The page names the file: move it out of the way, then save those tokens again.

This server keeps the second tokens in `servers/manage.json`, beside the list and with the same protection. Each is sent only to the address it was saved for: after a change of the address you save it again. Only an admin's own session can use it; a customer, a reseller, an admin who views the panel as a customer, and an API token are refused.

### One customer's page

On **Customers**, a customer's username opens that customer's own page, at `/customers/logins/USERNAME`. It shows the name and contact email you keep, whether sign-in is on, whether two-step sign-in is set up, the customer's websites with their state, plan and disk, the people who sign in for it and, for a reseller, its customers. The actions of the customer's row are there too, in the menu at the top. It is the admin's: a customer or reseller who opens the address is told so.

**Last sign-in** is the newest sign-in of the customer's own login or of one of its people, and names the person. The panel reads it from its record of sign-ins, which keeps the newest ones of everyone; "Not in the record" means that no sign-in of this customer is among them, not that nobody ever signed in.

**Recent activity** has the last ten changes about the customer, in the words of **Activity**. **All activity** opens that page for this customer alone, changes and sign-ins; the address keeps the customer, and **Show everyone** goes back to the whole list. A customer's part is:

- what its own login and its people changed, and what an admin did while viewing the panel as the customer;
- what an admin, a reseller, an API token or the panel itself changed on those logins;
- what anyone changed on a website the customer has now, also from before it was this customer's.

Changes on a website it no longer has are not in it. Nor is the start of a move, which names no website yet. Making the login, making the websites it has now with **New website** and starting to view the panel as it are in it; but the login and the viewing only from 0.9.10 on, because the record of an earlier release does not name the customer there. If an earlier login with the same username was removed, what it did is left out, except on a website the customer has now. The whole list has all of these. As before, only an admin's own session can read it; a customer, a reseller, an admin who views the panel as a customer, and an API token are refused.

### When a customer forgot the password

Turn on **Links for a forgotten password** in Settings, **Alerts**. It is off at first, and needs the account for outgoing email there and a [panel address](#first-run). The sign-in page then has **Forgot your password?**: the customer types its username and gets a link by email. On the page it opens, the customer chooses a new password and types the code its authenticator app shows, and is signed in.

- **The email alone lets nobody in.** The link changes the password only, and only together with a code from the authenticator app the login already has. The app and the passkeys stay as they are. A customer who lost the phone too needs a new setup link from you.
- **Who gets one:** a customer or reseller whose login is set up, turned on and has an email address on its page under **Customers**. Left out are admins (see `panelctl admin reset` under [Troubleshooting the local panel](#troubleshooting-the-local-panel)), people a customer added (that customer makes them a new setup link) and a reseller's customers (the reseller does).
- **The page answers the same for every username,** so nobody learns from it which logins exist. Tell a customer who waits for an email in vain to look in the spam folder, and then look at its address yourself.
- **The link** works once and for an hour. It ends sooner when the password is changed another way, when you make a new setup link, after 5 wrong codes, and when the panel restarts. It does not work while the login or these links are turned off.
- **After it** every other device signed in with that login is signed out, and the customer gets an email that says the password was changed.
- **How many:** 3 links for one login, then one more every hour; 30 for all logins together, then one a minute. Each address on the internet may ask 5 times, then once a minute. Anyone who knows a username can ask for links to it, and use these up. That changes nothing for the login itself: signing in works as before, the links already sent go on working, and the customer can use the newest one in its mailbox.
- **The last 20 emails** are listed under the switch, with the reason when one was not sent. The list is gone after a restart of the panel. An email that is refused for now is tried twice more within 8 minutes. The link itself is never shown, logged or saved; where a mail server's answer quotes it, its secret is taken out.
- **Activity** records a new password among the sign-ins.

### What customers ask you for

On a website's **Overview** a customer finds **Ask your host**: more disk space, more mailboxes or mailbox space, another PHP version, or something else, with a text of up to 1,000 letters. The form asks not to write passwords there. **Requests**, in the admin's menu under **Websites and customers**, lists what every customer asked for, newest first and the open ones on top, with the number of open ones in the menu. Each leads to the place where you change it: the website's disk limit, its Email or its PHP version.

**Answer** marks a request **done** or **declined**, with a note of up to 500 letters if you like. The customer reads it where it asked; if its login was removed or no longer has the website, the page says that nobody reads the answer. An answer changes nothing on the website, so make the change first. An answer is final: a second admin who answers the same request is told that it was answered.

- **Who can ask:** a customer and the people it added, and a reseller for the websites it has. They see their own requests only, also when another customer has the same website. A reseller's customer asks its reseller instead (see below), and you are not told of it. An admin who views the panel as a customer sees its requests and sends none. An API token can do none of this.
- **At most** 3 open requests for one website and 10 sent in 24 hours by one customer with its people. The customer can withdraw an open one; its text is then deleted. When all customers together have 1,000 open requests, the next one is refused and says so.
- **What is kept:** an open request until it is answered or withdrawn, an answered one for 90 days and at most 500 of them. Deleting a website deletes its requests. They are in `/var/lib/sifpanel/state/customer-requests`, readable only by the panel, and in the copies of the panel's state.
- **Email:** while alerts by email are on, the alert addresses get one email for a new request, at most one an hour; the next one says how many wait. When your mail server refuses all of them, the panel tries again an hour later; one address that got it is enough. It names the customer, the website and the kind, never what the customer wrote.
- **Email to the customer:** when you answer, **Email … that there is an answer** is ticked if an account for outgoing email is saved (**Settings**, **Alerts**) and the customer's login has an email address. The email says what was asked for, for which website, and whether it is done or declined; your note stays in the panel, behind the sign-in. **Requests** shows under each answer whether the email went out. When your mail server cannot take it for now, the panel tries again for a day; an address it refuses for good is not tried again.
- **Activity** records who sent, withdrew or answered a request and for which website, never the text or the note.

**A reseller's customers** ask the same way, and the reseller reads and answers them on **Requests** in its own menu. Its customers are not told that their host is a reseller. Mailboxes the reseller changes itself, as far as the website's plan goes. For more than the plan has, more disk space or another PHP version the page leads it to **Ask your host** on the same website, where it asks you.

- Only the reseller's own login has the page, not the people it added. An admin who views the panel as the reseller reads it and answers nothing.
- One reseller's customers can have 100 open requests together, and the last 100 answered ones are kept, for 90 days. When a reseller's login is removed, the requests to it go too. All resellers' customers together can have 1,000 open requests.
- While a reseller's sign-in is turned off, its customers can send nothing and are pointed to the contact details; they still read what they asked before.
- The customer reads the reseller's name there once the reseller has a brand, and **Your host** before that.
- While an account for outgoing email is saved (**Settings**, **Alerts**) and the reseller's login has an email address, the reseller gets an email for a new request, at most one an hour. The panel never emails a reseller's customers about an answer.
- They are in `/var/lib/sifpanel/state/reseller-requests`, apart from your own.

### How a website's cron jobs went

A website's **Cron jobs** page says for each job when it last ran and how that ended: it worked (exit code 0), it failed (any other code, with the last lines it printed), it was stopped before it finished, it still runs, or it is not known yet. The website's Overview names a job whose last run failed. Nobody is emailed until an admin turns the emails below on.

- **Emails to customers about failed cron jobs** are off at first. Turn them on in Settings, **Alerts**, beside **Emails to customers about disk space**; they need the outgoing email account. A customer with an email address then gets one email for a website that names its cron jobs whose last run failed: each job's schedule as its five fields, when it ran and its exit code, with the address of the website's Cron jobs page. The command and what it printed are never in the email, because they can hold passwords. A job is told of once, until it has worked again or was changed, and a website brings at most one email a day; what fails meanwhile is in the next. A job that fails already when you turn this on counts as new. A run that was stopped (a restart, a suspend) is not a failure, and suspended websites and websites whose results are not kept are left out. For a reseller's customers, the reseller gets the email. Where a website's plan is without cron jobs, the email has no address and sends the customer to its host. Settings names the websites that were left out because their results are not kept: after an update that is every website whose cron jobs were saved before it, until you save them again on its **Cron jobs** page.
- **How soon:** the panel looks at the websites every 15 minutes, one after the other, and once more when you turn the emails on. With hundreds of websites one look takes longer than that, because the panel leaves pauses for other work. A job that fails and works again between two looks is not seen. What was sent is kept in `/var/lib/sifpanel/state/customer-mail/cron.json`, which names a job by a hash of its schedule and command, not by their text.
- **After an update** the jobs of websites you already had run on as before, and the page says that how they end is not kept. Press **Save them again** there once for each website; the jobs stay the same. If the page then says that the server could not write its file, it names the file: see that the disk has room and that the folder is root's, and try again. The jobs run all the same. New jobs, and every job of a list you change, need nothing.
- **What is kept:** the last run of each job, in the folder `.sifruno-cron` of the website's home. It is at most 4 KB for each of a job's two files, written over at each run. The records of jobs that you change or remove go by themselves once there are more than 200 files. Of a job that worked no output is kept. Backups and downloads of the website leave the folder out. The website's own programs can write there, so the page says what the website reports of itself.
- **What a failed job printed** can hold a password or a key. Everyone who can open the website's Cron jobs page can read it.
- **To keep all a job prints,** add `>> ~/cron.log 2>&1` to its command. The page then has no lines to show, and the file grows until you empty it.
- **Each job's line** in the website's crontab reads `/usr/local/lib/sifruno/bin/cron-run.sh`, which notes the start, the end and the exit code. Without that file the same line runs the command by itself, and no result is kept. That is so after an uninstall, and after going back to a release from before this: its `sifruno-rollback` takes the file along, and it comes back with the next update.

### Run a cron job now

On a website's **Cron jobs** page each saved job has **Run now**. Whoever may change the website's cron jobs may use it: an admin, and the website's customer where the plan has cron jobs. It starts the job once, with the command as saved, as the website's own user and within the website's limits. The page shows that it runs, and then the result as after any run. A change has to be saved first; a suspended website runs nothing.

- **Not twice.** A job that is running, by its schedule or by Run now, is not started again. A program that a job started by Run now and left running in the background counts as running.
- **The schedule goes on.** When the job's time comes during such a run, cron starts it as usual, beside it. Use `flock` in the command if two at once would do harm.
- **At most 15 minutes.** After that the server ends the run and every program it started, and the page says it was stopped before it finished. A job that runs by its schedule has no such limit.
- **Suspending or deleting the website** ends the run. Changing or removing the job does not; the run goes on, and the list no longer shows it.
- **Not quite as cron starts it.** The command gets the same shell, home folder and search path (`/usr/bin:/bin`). It cannot gain more rights, so `sudo` and other setuid programs do not work in it, and variables that cron's login setup adds may be missing.
- **No email** follows a run that fails this way, also when the emails about failed cron jobs are on. A run by the schedule that starts within 30 seconds of the press is treated the same; the next failed one is told of.
- **Activity** records who pressed it and for which website, never the command or what it printed.
- **After an update** the button needs the new Panel helper. Until it is restarted, the page says so and starts nothing.

### Which PHP version a website should run

Use PHP 8.3 or 8.4 for a new website. [PHP's makers](https://www.php.net/supported-versions.php) fix security holes in a version for four years: 8.3 until the end of 2027, 8.4 until the end of 2028. They fix none any more in 7.4, 8.0, 8.1 and 8.2.

- The lists of versions say **no more security fixes** beside those. **New website** starts with 8.3. When the server has only old versions, it starts with a newer one, which the setup installs first. A reseller installs nothing, so its form can only offer what the server has.
- The old versions stay a choice, because an old website may not run on a new one. A website that is moved here keeps its version. **New website** offers 8.1 and later; 7.4 and 8.0 are in the website's **Settings**.
- The **Overview** of a website that runs an old version says so, to its customer too, and [How safe is this server](#how-safe-is-this-server) counts it.

To change it, try the new version on a [test copy](#a-test-copy-of-a-wordpress-website) first, where the website runs WordPress. Then choose it in the website's **Settings**, look at the website, and choose the old one again if it does not work.

### More domains on a website

On a website's **Domains and SSL** page, **Add domain** makes another domain show the same website. It works over `http://` at once. For `https://` its name must be on the website's certificate: with `--acme-email`, the panel asks Let's Encrypt for a new one right after the change, once the domain points to this server.

For one website the panel asks at most once an hour, because Let's Encrypt limits how often a server may ask. A domain you add within an hour of the last request gets its certificate when that hour is over. Until then `https://` on that domain gives the browser's certificate warning; no server can show a page of its own there without a certificate for the name. To avoid the wait, add all domains at once. If the panel restarts during that hour, the certificate comes with a later check, within 12 hours. `journalctl -u sifruno | grep acme:` says what the panel asked for and when it asks again.

### A website's own certificate

On a website's **Domains and SSL** page, **Use your own certificate** installs a certificate you bought elsewhere or made with your own authority. The website's admin and its customer can do it. Paste the certificate and its private key, or choose the files: the certificate first, then the intermediate certificates of your provider (the CA bundle), and the key as PEM without a password. RSA keys of 2048 to 4096 bits and ECDSA keys on P-256 or P-384 work.

- The panel checks it before the web server gets it, and says in plain words what is wrong: a key that is not the certificate's, a chain that is not complete, a certificate that has ended or is not valid yet, a name that is not one of the website's domains, or the website's main domain missing. A certificate for `*.example.com` is refused for now. Nothing changes on the website until a certificate is accepted.
- The key goes to the panel helper, which installs it with the certificate for the web server. The panel does not keep it, write it to a log or Activity, or show it again, and forgets it as soon as the helper has answered. The panel keeps only the certificate's fingerprint, its issuer, who installed it and when, in `own-certificates/own-certificates.json` in its private folder (mode 0600).
- While it is in use the panel does not ask Let's Encrypt for this website, not even when it is about to end. The page shows what it names, who issued it and when it ends; the Certificates page lists the website as using its own certificate, and the alert for a certificate that ends soon says it is yours to renew. To renew it, install the new one the same way.
- A domain added later that the certificate does not name works over `http://`, and the page says it is not in your certificate. Install a certificate that names it, or go back to a free one.
- **Go back to a free certificate** asks Let's Encrypt for one for every domain of the website at once. Your certificate stays in use until the free one is installed, usually within minutes once the domains point to this server. Without `--acme-email` there is no free certificate to go back to.
- If the panel's private folder is lost, the panel no longer knows the certificate is yours and replaces it with a free one when it is about to end.

### A password for a folder, and blocked addresses

On a website's **Protection** page, **Protect a folder** asks every visitor for a user name and a password before the folder opens, and for all that lies in it, PHP included, on every domain of the website. **Block an address** gives the visitors of an IPv4 address or network an error page (403) on the whole website. Both hold within seconds, and the web server goes on answering meanwhile. Customers have the page when their plan has **More domains, redirects and protection**.

- The folder must exist in the website's files, and its name is written with the same capitals. A page that WordPress makes, such as `/shop`, is no folder: set a password for it in WordPress. Nobody can name `..`, a percent sign or a link, and a protected folder cannot lie in another one.
- The password stays with the folder's name. A folder that is renamed or moved, in **Files** or any other way, opens without a password until you protect it again under its new name.
- The rules are kept by the panel helper and in the web server's own settings, not in the website's files, so nothing the website runs can take them off. Passwords are kept as bcrypt hashes. The web server does not use `.htaccess` rewrite rules inside a protected folder.
- A page of the folder that LiteSpeed Cache kept earlier is not shown from the cache any more, and the folder's pages are not kept in it.
- Let's Encrypt reaches `/.well-known/acme-challenge/` on a protected or blocking website, so certificates are renewed as before.
- A blocked address is the visitor's own, as in the access log (see below). This server's own addresses are refused, because the website's cron jobs use them. Only IPv4 addresses can be blocked here. A visitor who comes through Cloudflare over IPv6 can be blocked at Cloudflare.
- A website has at most 32 folders with such rules, those from its `.htaccess` files included, with 64 users in all, and 64 blocked addresses or networks.
- Both stay through a suspension, a restore of the website's files and a new PHP version. They go with the website when it is deleted. A website's backup and the cPanel backup file do not hold them. While an app in a container answers for the website, its folders are not reached, so none can be protected; blocked addresses hold.

### Deleted files and the trash

On a website's **Files** page, deleting a file or folder offers **Move to trash** and **Delete for good**. The admin, the customer and the customer's people have the same choice. **Trash**, on the same page, lists what was deleted, where it was, when and how large it is. **Put back** returns it to where it was, and makes folders that are missing on the way. It never replaces anything: if something has that name now, rename or move it first. **Delete for good** and **Empty trash** remove items for good. A suspended website's trash can be read, not changed.

- The trash is the folder `.sifruno-trash` in the website's home, outside `public_html`, so the web server does not serve it. Only the website's own user can open it. It counts against the website's disk quota. The list of the home folder leaves it out; SFTP shows it.
- **Items are removed after 30 days, the next time the file manager works on the website**: a folder is listed, something is deleted or moved to the trash, or the trash is opened. Nothing runs on its own, so a website whose file manager nobody uses keeps them, and a suspended website keeps them until it is active again. One very large trash can take several visits to clear.
- The trash holds at most 1,000 items. If something cannot be moved there (the quota or the disk is full, the website's permissions do not allow it, or it is on another disk), it stays where it is and the page offers **Delete for good**.
- The website's backups include the trash, and a malware scan reads it. The cPanel backup file that you download leaves it out. Deleting a file for good does not remove it from earlier backups.
- A program that calls the panel's API keeps what it had: `POST .../files/delete` deletes for good. With `"trash": true` it moves to the trash.
- After an update, restart the Panel helper (`systemctl restart sifruno-broker`) if the update did not. An older helper has no trash: the page says so, and nothing is deleted unless you choose **Delete for good**.

### Scan websites for malware

On the **Security** page, **Install ClamAV** installs `clamav` and `clamav-freshclam` from EPEL (and `util-linux`, for `choom`, which most servers have already) and turns on `clamav-freshclam-once.timer`, which downloads the signatures once a day into `/var/lib/clamav`. Nothing else of ClamAV runs: there is no `clamd` and no scan of files as they are written. A scan can start once the first download is in, a few minutes after the install.

On a website's **Protection** page, **Scan for malware** scans that website's home with `clamscan`, as the website's own user, so it reads what the website can read and nothing else. Links are not followed and files larger than 64 MB are skipped. The page lists each file that matches a signature, with its path in the website.

- A scan runs as the website's own user, so it sees what the website sees. That also means malware that has taken over the website's account can see the scan and interfere with it: hide from it, slow it or stop it. A clean result says that the scan found nothing it could see. If you think an account has been taken over, scan a copy of its files from a backup instead, for example by restoring the backup to a new test website.
- One scan runs at a time on the server, the others wait their turn; customers take turns, so one customer with many websites does not hold back the others. A customer can scan a website once every 30 minutes; an admin can scan whenever. A scan runs inside the website's own limits (its `user-<uid>.slice`), so its memory, processes and CPU count toward the website's plan, with a memory limit of 1280 MB (less when the plan gives less), at a low CPU and disk priority, and stops after 20 minutes. It runs with the highest out-of-memory score, so when memory runs out the kernel stops the scan first, before the website's own processes. It does not start while the server has less than 1280 MB of memory free; the page says so, and the admin sees how much is free.
- The files a scan found stay listed while the next scan waits, runs or fails, and until one has finished. They can be moved or kept again when the next scan has ended.
- While a scan runs, ClamAV unpacks archives into a folder of the website's own, `.sifruno-scan-<scan ID>` in its home, so what it unpacks counts toward the website's disk space. The folder is deleted after the scan, and the hourly clean-up deletes one a restart left.
- A file the website's own user may not read is not scanned. The page says "N files could not be scanned" and lists the first 100; the weekly email says how many. A scan that stopped before it finished, was stopped for memory, or could not load the signatures shows as failed, with what to do next, never as clean.
- **Move to quarantine** moves a file out of the website, to a folder of the panel helper's under the homes folder (`.sifruno-quarantine`) that no website can reach. The file keeps its owner, so it counts toward the website's disk space; a file that would take the website over its disk space is not moved, and the page says how much is free. **Put back** returns it to where it was, with the permissions it had (without setuid, setgid or sticky), as long as nothing has that name by then; it is deleted after 30 days. A website holds at most 200 files there.
- **Keep it** marks a file as checked: later scans show it as checked instead of found, as long as its content stays the same; a kept file that changes is listed again. A customer sees that an admin kept a file, not the admin's name. Nothing is cleaned or deleted on its own; restore a clean copy from a backup, or install the plugin or theme again.
- The scan and its results are on the **Protection** page, so a plan without that page has no malware scan. Moving, keeping and putting back a file also need **Files** in the website's plan. An API token can start a scan and read the results, but not move, keep or put back a file: sign in to the panel in a browser for that.
- A suspended website can be scanned, but its files are moved only once it is resumed.
- The **Weekly scan of every website**, on the **Security** page, is off at first. When it is on, every active or suspended website is put in the queue once a week, and when a scan finds a file nobody has checked, the panel's outgoing email goes to the website's customers and, while alerts by email are on, to the alert addresses. The email names the website and how many files, never the files themselves.
- If the weekly scan's saved setting (`malware-weekly.json` in the panel's state folder) cannot be read, the **Security** page says so and still shows the scanner; turning the weekly scan on or off there saves a new setting.
- `dnf remove clamav clamav-freshclam` takes ClamAV off again; the page then offers the install once more. Files in quarantine stay until their 30 days are over.

### Update WordPress from the panel

On a WordPress website's **Overview**, **WordPress updates** shows which newer versions of WordPress, its plugins and its themes are out. **Update all** installs them. Admins have it, and everybody who has the website: its customer, the people on that login, and its reseller. An API token needs **Full admin access**.

- **A backup is made first**, so backup storage must be set up, on the server panel's **Backups** page. If the backup fails, nothing is updated. It is made also where the plan leaves **Backups** out; such a customer asks you to restore it.
- Afterwards the panel opens the home page. If that worked before and does not now, the page says so, and the backup taken just before puts the website back. When nothing was updated, the page does not advise a restore.
- The update keeps running when the page is closed or reloaded. **Overview** then follows it again, and shows its result for an hour after it ended; after that it is one line, for a week.
- Customers can update a website from here 3 times in 24 hours, its people and its reseller counted together, because each update keeps a full backup. An update whose backup failed is not counted. They can install only what the last check listed, as long as the panel has not restarted since. Admins have neither limit.
- A website has one backup, restore or update at a time. A customer has one check at a time over all its websites, with five seconds between two, the server runs at most eight checks for customers at once, and after a customer's check the website rests four times as long as the check took: seconds after a quick one, about a quarter of an hour after the longest. Nobody can check a website while it has a backup, restore or update running.
- To keep it from the customers of a plan, untick **WordPress updates** under **What its customers can use** on **Customers › Plans**. Plans from before this version have it on, also those without **WordPress admin sign-in**. A customer who can sign in to WordPress can still update there, without this backup.

### A test copy of a WordPress website

On a WordPress website's **Overview**, **Make a test copy** makes a second website with the same pages, pictures, plugins, themes, users and settings. Admins have it, and resellers who may make websites. Point the copy's domain to this server as for a new website; a subdomain such as `test.example.com` needs a DNS record of its own.

- The copy is a new website: its own hosting account, database and certificate, on the same plan and for the same customers. It counts as a website wherever they are counted, and its domain follows the rules of a new website's.
- The website stays up and is only read. Nothing that changes on one of the two changes on the other. A page that is saved while the copy is made may not be on it.
- **Mail is held.** A small plugin in the copy, `wp-content/mu-plugins/sifruno-test-copy.php`, holds every mail that WordPress would send, password resets too. Delete the file in **Files** to let the copy send mail. It does not hold what a plugin sends through a service of its own, such as a newsletter service, and it does not stop an order or a payment: turn such plugins off on the copy, or put the payment plugin in its test mode, before you try a shop there.
- **Timed jobs are off**, such as scheduled posts: `DISABLE_WP_CRON` is set in the copy's `wp-config.php`, and a visit to `wp-cron.php` does nothing. To try one, run it in WP-CLI.
- **Search engines are asked to stay away** ("Discourage search engines" in WordPress's Reading settings). Anyone who knows the domain can still open the copy. To close it, protect its folders on the **Protection** page.
- The copy has a database login and WordPress keys of its own, so a sign-in on one is none on the other. Usernames and passwords are the same. Other passwords and keys that the website keeps in its settings or in `wp-config.php`, such as a payment service's, are copied with them.
- The website's addresses become the copy's in the whole database and in `wp-config.php`. An address inside a theme's or a plugin's own files is not changed.
- Not copied: cron jobs, mailboxes, **Deploy from Git**, other databases, SFTP keys, and the website's other domains and redirects. Protected folders and blocked addresses are.
- No `wp-config.php` in a folder below `public_html` is copied, nor an old one such as `wp-config.php.bak`, because they hold the website's database password. A second WordPress in such a folder comes without its settings.
- Refused before anything is made, with the reason: a network of websites (multisite), a WordPress that does not start, one whose database or uploads are elsewhere, and a website with too little room for its copy on the server or in its plan.
- One website is made at a time on a server, so another new website waits until a copy is ready. If the panel or the panel helper restarts meanwhile, the job says so and takes away what it had made; start it again.
- A copy has three hours at most. Changing its addresses runs the website's must-use plugins and `wp-config.php`, so each step of that has 15 minutes, and reading one table of its database has 10 minutes, a table the website keeps locked included. A copy that goes past one of these stops, says which, and takes away what it had made. After a copy of a website fails, the next copy of that website can start after 5 minutes.
- Deleting a copy is deleting a website. Delete the website and its copy stays, and the other way round.

#### Put a test copy live

When you like a change, press **Put this copy live** on the copy's **Overview**, or beside the copy on the website's. The website is filled from the copy; the copy stays as it is. Everybody who has both websites and may restore them has it, customers too; an API token does not.

Choose what goes live, then type the live website's domain:

| | Comes from the copy | Stays on the live website | Is lost on the live website |
| --- | --- | --- | --- |
| **Everything** | Files and database: pages, posts, settings, users, plugins, themes, uploads | What the list below names | Every order, comment, post, user, upload and setting that came or changed since the copy was made |
| **Files only** | WordPress itself, plugins, themes and the other files | The database and the uploads | Plugins, themes and files changed since the copy was made |

- **Backup storage must be set up**, because the backup made just before is the way back. A website whose backup fails is not touched.
- The live website keeps its domains, certificates, `wp-config.php` with the database's name and password and the keys, protected folders, blocked addresses, PHP version, mail and DNS, and whether search engines are welcome. Folders that are protected on the copy are protected too.
- Visitors read that the website is being updated (503) while it is filled, and only then. A large website takes longer. The website stays open while the job waits for another backup or restore on the server to end; after an hour of waiting it stops, with nothing changed. Once the website is closed, other backups and restores on the server wait for their turn, at night too, and the database server cannot be restarted from the panel, until the copy is live or the website is back.
- The home page is asked for before and after, on https when the website sends its visitors there. A copy whose home page fails does not stay live when the website's answered before.
- The copy's addresses become the website's in the whole database. The plugin that holds the copy's mail, its search engine setting and its switched-off timed jobs stay behind. So does what you added to the copy's `wp-config.php`.
- With **Everything**, a job that a plugin had waiting on the copy, such as an order email, can run on the live website. With **Files only**, a page or a setting you changed on the copy does not go live, because it is in the database; the copy's WordPress must not be older than the live one's database.
- **If a step fails**, or the panel or the Panel helper restarts meanwhile, the website is put back by itself, and the page says what happened. When nothing was replaced yet, it only opens again. Else its files come from that backup and its database from a second copy, made after the website was closed, so no order that came between the backup and the closing is lost. Files you add or change on the website after its backup began are not in that backup: the page then says from when on they are lost. A copy that was live already when the panel restarted stays live.
- If putting it back fails too, for example because the backup storage cannot be reached for more than an hour, the page says so and says whether visitors can open the website. The panel looks at the website every minute, also after a restart, and tries to put a closed one back again by itself for a week, every 4 hours at least. It does not do that while the website is suspended. When the cause is put right, press **Put the website back** to have it done at once; a week of tries follows that press too.
- **A copy whose home page fails** is put back once, at once. If that does not work, if its backup takes more than ten minutes to get ready, or if the panel restarts meanwhile, and the copy is open, it stays live as it is: people may use it by then. The page says so, and you press **Put the website back** or **Keep it as it is**.
- **Once the website has been open**, because you or a restore opened it, or because its `wp-config.php` is not there any more, the panel does not touch it by itself, also when it is closed again. A press of **Put the website back** for a closed website stops too when somebody opens it before it is back. The page says what is still the copy's, and what came since it opened is lost when you press **Put the website back**. Press **Keep it as it is** instead when it is good as it is: what could put it back is then deleted from the server.
- **Put the website back** closes an open website only when its own files are unpacked from the backup. If that backup is not in the storage any more, nothing is changed, and the page says so and what you can restore instead. The panel's own clean-up of old backups does not delete the one a website still goes back to.
- It has to write a few lines into the website's `public_html/wp-config.php` to close it. If that file is a link, or is not saved as plain text (UTF-8), the page names it, and nothing is changed.
- Only if that does not help, restore the backup the page names, with **Files and database**, on the website's **Backups** page. That opens the website again, but orders that came after that backup are not in it. With **Files** alone the website opens too, its database is still the copy's or a part of it, and the page says so; **Put the website back** then brings its own back. Until the website is whole, the second copy of its database is kept on the server, as `mariadb-dump` made it, in a folder of root's under `/var/lib/sifruno-broker/backup/live/`: for as long as the website is closed, or for 30 days once it was open. Copy it before you restore the database when those orders matter.
- While a website is closed like this, no backup is made of it, by hand or at night, and the page says why: such a backup would close the website again when it is restored.
- **To go back** afterwards, press **Open that backup** and restore it. What came to the website after that backup is then lost, and files that only the copy had stay until you delete them.
- Refused, with the reason: a suspended or partly deleted website, one with another job running (one of the file manager too), a network of websites (multisite), two WordPress with a different table prefix, and too little disk space for both and for going back. The live website's disk limit has to hold the copy's files beside everything else in its home that stays, such as its mail. With **Files only** also an uploads folder that is a link to another place, or has one in it: put the files themselves there first.
- **Known limits.** Only visitors of the website's WordPress are kept out while it is filled. What writes past it can lose what it writes in that time, or write it into the copy's tables: a cron job or a terminal or SFTP session that starts after the website was closed, and another program in `public_html` or a second WordPress that uses the same database. Pause those first. What runs as the website's user when it is closed, and when it opens again, is ended: a page that has not finished after five seconds, a cron job, an open terminal or SFTP session. Another program's files in `public_html` are part of the website: the copy's take their place.

### Previews of pull requests

For a website that takes its files from Git, an admin can turn on **Previews of pull requests** on its **Files** page, under **Deploy from Git**, **Details**. Each open pull request (merge request on GitLab) from a branch of the same repository then gets a copy of the website's files at an address of its own. The customers of the website see the previews and their password on the same page; only an admin turns them on or off, because each takes room on the server beyond the website's plan.

![The website's own user reads the pull requests of its repository. For a new one the panel has a hosting account made, sets a password, then adds the files, and asks for a certificate. New commits update the files. When the pull request is closed, the account and its files are taken away.](diagrams/git-previews.svg)

- **A fork's pull request never gets one.** Anyone can open such a pull request, and its code is a stranger's. The panel asks the repository for its branches and its pull requests (`git ls-remote`), and takes only a pull request whose newest commit is the newest commit of a branch in the repository itself. What it deploys is that branch. This needs no token and no access to the Git host's API. It works with GitHub, GitLab and Gitea; Bitbucket does not list its pull requests this way, so nothing appears for it.
- **The address** is like `pr7-3fa2c1.203-0-113-10.sslip.io`. [sslip.io](https://sslip.io) is a public service that answers each such name with the IPv4 address in it, so you make no DNS record. The panel takes the address from `--dns-ip`, and the page says so when that is missing or not an address other computers can reach. With an address inside a private network, such as an office's `192.168.1.20`, a preview opens only inside that network and gets no certificate, so its password is not protected on the way; the page says that too. Otherwise each preview gets a free certificate when websites here do. Let's Encrypt counts certificates per domain, and everyone who uses sslip.io shares that count, so it can refuse one: the preview then answers on `http://`, says so, and the panel asks again every hour.
- **A password** is asked for the whole preview, so search engines stay out too. All previews of a website have the same one.
- **Kept apart from the website.** A preview has a Linux user and a folder of its own, the website's PHP version and its limits for memory and CPU, and 1 GB of disk. It does not get the website's database, its uploads, or any file that is not in the repository, and its user cannot read the website's files or its Git key. Code that needs a database says so in its own words there.
- **Kept up to date.** The panel looks every 5 minutes, less often after a failure. At a new commit a preview's files are replaced, which takes some seconds in which it answers with an error; a file made in the preview is lost then. To take a commit back, revert it on the branch. When you change the folder or the place of the files in the Git settings, the previews follow at the next look.
- **Removed** when its branch is gone at two looks in a row, 14 days after its last new commit (or after its website was resumed, when that is later), and when previews are turned off, Git is disconnected, another repository is set or the website is deleted. A pull request that was closed while its branch stays looks the same as an open one from here: delete the branch, or the 14 days end it. A pull request whose preview ended after 14 days, or whose preview's hosting account somebody deleted, is named on the page, and gets a preview again at the next commit on its branch. The panel reads the newest 200 pull requests of a repository that has more; an older one's preview goes after the 14 days.
- **When the Git host's list has not even the branch the website deploys,** the panel does not trust it, removes nothing and says so on the page.
- **Suspended and resumed with the website.** A preview you suspend by hand under **Hosting accounts** stays suspended when the website is resumed.
- **At most** 3 previews for a website and 10 on a server, made one at a time, and 10 new ones for a website in 24 hours. Further pull requests wait, and the page names them and says why. A branch may have 512 MB of files, 64 MB when packed. While one is packed, what is fetched for it and its files count toward the website's own disk space; both are deleted right after. **Deploy now** answers that the website is busy while a branch is packed.
- Previews are in **Hosting accounts**, not in **Websites**, and count in no plan and no reseller's number. Lists of accounts that WHMCS and other programs read over the WHM API show them as accounts too. Backups leave them out. Links, submodules and Git LFS files of the repository are not in them, and nothing is built: no Composer or npm runs.

**If the panel's list of previews is lost, or an older one comes back,** previews can be left that no website's list has. The panel never deletes those by itself. It names them to an admin under **Deploy from Git** of each website and in its log when it starts, and leaves them out of backups. Delete them under **Hosting accounts**.

**Before going back to a release without previews, turn them off on every website that has them,** and wait until they are gone. An older Panel helper does not know a password for a whole website, and does not start while one is set. `sifruno-rollback` checks this and refuses such a release, with nothing changed.

### Which visitor's address a website sees

A website's PHP (`REMOTE_ADDR`), its `.htaccess` rules, its access log and an app in a container get the address the request came from. For a request that comes through Cloudflare that is the visitor's address: OpenLiteSpeed knows Cloudflare's own addresses and takes the visitor's from them. A program on this server, another website's PHP for example, is seen as this server, whatever address its request names.

So if you run a proxy or a tunnel on this server, such as `cloudflared` or a cache in front of OpenLiteSpeed, every visitor has this server's address (`127.0.0.1`). To take the visitor's address from it, mark the address it connects from as trusted, with a `T`, in the `accessControl` block of `/usr/local/lsws/conf/httpd_config.conf`, and restart the web server with `systemctl restart lsws`:

```text
accessControl  {
  allow                   ALL, 127.0.0.1T
}
```

Do this only on a server where you trust every website: from then on each of them can name any address as the visitor's when it asks another one, and so get past rules that go by address. Sifruno does not change this block.

### The web application firewall

A web application firewall looks at each request to the websites before PHP does, and can refuse attacks such as SQL injection or a script in a form, in the address and in the body of a form, a JSON request or an upload. It is OpenLiteSpeed's ModSecurity module with the [OWASP Core Rule Set](https://coreruleset.org/) at paranoia level 1.

Install it by running the installer again with the options you installed with and `--waf`. The installer downloads the rule set from the Core Rule Set project's releases on GitHub and its WordPress exclusion plugin from the same project, and checks each against the checksum written in the installer. A server without the option has none of it, and the Security page says how to add it.

It stays off until an admin turns it on. On the **Security** page, under **Web application firewall**:

- **Check visitors' requests** turns it on or off for every website on the server. The web server restarts gently; requests under way finish.
- **Detect only** lets every request through and logs what the rules match. **Block** refuses those requests with an error page (403). Start with **Detect only** for a few days, look at what it logs, and switch off any rule that matches a website's normal pages before you choose **Block**.
- **Last matched requests** lists the recent requests the rules matched, on every website (the last 100; a website's Protection page has its last 50): when, the website, the visitor's address, the rule and what it found, in plain words. The full rule messages are under **Technical details**. A request that matched very many rules is listed without them, so that one request cannot fill the log.
- **Customers may change the firewall on their websites** is on by default. Turned off, customers and resellers still see their websites' setting and matched requests, but only admins change them.
- If the firewall's files go missing while it is on, the page says the firewall protects no website. Turn it off there, or run the installer again with `--waf`.

On a website's **Protection** page, its admin and (unless an admin has turned that off) its customer can turn the firewall off for that website alone, or switch off single rules by their number (at most 50, from the rule set's attack rules 911000 to 944999 and 950000 to 956999). The page lists the requests the rules matched on that website only, and a rule can be switched off from the list. A customer sees only their own websites' requests.

- WordPress websites get the rule set's WordPress exclusions, so that signing in, writing posts and the block editor are not refused. A website made with the WordPress wizard has them on; its Protection page can turn them off, or on for a WordPress website that came another way.
- The log, `/var/log/sifruno-waf/audit.log`, is root's alone. For each matched request it holds the time, the visitor's address, the website's name, the method and address asked for, the answer and the rules that matched, with up to about 300 characters of the text they matched, which can be a password or a cookie's value. It holds no headers or bodies. The panel shows `[hidden]` in place of the value of a cookie, of the Authorization, Cookie and Proxy-Authorization headers, and of a form field or header whose name looks like a password, token, secret or key. The Panel helper moves the log to `audit.log.1` at 16 MiB, and logrotate keeps four weeks of it (at most 20 MB each). The installer also sets OpenLiteSpeed's server error log to NOTICE, because the module writes every rule message there at lower levels.
- A form or JSON body is checked up to 8 MiB (12.5 MiB with files) and never refused for its size alone: what comes after the limit is not checked, and a JSON or XML body over 8 MiB goes on unchecked. The first 1000 arguments of a request are checked.
- A page the website's page cache keeps (LiteSpeed Cache, on WordPress websites) is answered from the cache without the rules, as OpenLiteSpeed does: that request does not reach WordPress. So turning the firewall on, for the server or for one website, and switching it from **Detect only** to **Block**, empties the page cache of each website it now checks, and the next requests are checked. A page kept while the firewall blocks was checked when it was first made. To drop a website's pages at any other time, choose **Purge All** in WordPress's LiteSpeed Cache menu. If a page cache cannot be emptied, the firewall is on all the same and the Panel helper's log (`journalctl -u sifruno-broker`) names the website.
- The firewall is off in the installer's own phpMyAdmin and webmail, whose forms carry SQL and HTML by design.
- Each run of the installer checks the rule set's files against the pinned version and puts them back if one was changed.
- It does not limit how often a visitor may ask. For that, OpenLiteSpeed has its own limits on connections and requests per address (in its WebAdmin, **Server** > **Security** > **Per Client Throttling**). It blocks no countries.
- A new rule set comes with a Sifruno release that pins a newer version; the installer downloads it when it runs.
- To take it off, turn it off on the Security page first, then run the installer again without `--waf`. [Uninstall](#uninstall-sifruno-and-keep-the-data) removes its rules and its log when no website's settings read them, and leaves the module.

### How safe is this server

The first card on the **Security** page is a checklist with a score, for admins only. The checks that need work come first, each with what was found, why it matters and a button that opens the screen that puts it right. Good checks are folded.

- It reads what the panel already reads: the firewall and sign-in blocking, each admin's second step, the web application firewall, the last malware scans, the websites' PHP versions and certificates, the version of OpenLiteSpeed, the last backups, API tokens, alerts, the panel's own certificate and the last known release. Opening it changes nothing on the server and asks nothing of the internet.
- A check that could not be read, or that has no answer yet, is **Not known** and counts neither way. The release is not known until someone opens **Updates** or an admin's Home after the panel starts, and again when that answer is more than a week old. Files on the websites are not known until every website has a full scan from the last two weeks that found nothing; a file that was found needs work until it is moved, kept or gone, also while the next scan runs or after one failed. A website that **Needs a check** makes the checks of PHP versions, certificates and backups not known, unless one of them found something that needs work. Alerts are not known when nobody confirmed that the last one arrived.
- Each source gets 8 seconds. One that is slower could not be read, and the other checks still show.
- **Set aside** takes a check out of the score, with a reason every admin can read, such as a firewall that stands in front of this server. It is listed apart, in the last fold, and **Bring back** counts it again. Activity records both, without the reason. They are kept in `security-advice/` in the panel's state folder.
- Backups need work when no storage is set up, when a website's last one failed, when it has none from the last 48 hours, or when storage that [this server should only add to](#backups-this-server-cannot-delete) let it delete. The malware scanner needs work when its list of known malware has not changed for more than a week. An API token needs work when nobody has used it for 90 days. A PHP version needs work after the last day php.net lists for its security fixes; those days are part of a Sifruno release.
- The web server needs work when OpenLiteSpeed is older than 1.9.5, whose [release log](https://openlitespeed.org/release-log/version-1-9-x/) names critical security fixes. The installer and an update of Sifruno leave a web server that is already installed at its version, so bring it up to date yourself, as root: `dnf upgrade openlitespeed`. `rpm -q openlitespeed` shows the version. Websites may pause for a moment.
- A webhook is enough for alerts, and a panel that opens on this server only needs no certificate. For a certificate file of your own the check knows when it ends, not whether browsers trust it.

It is not an audit: it cannot see a weak password, a website's own plugins or a firewall at your provider.

### The status page

A customer whose website is slow can look at one page before writing to you. It is off until an admin turns it on under **Settings**, **Status page**. Then anyone can open `/status` at the panel's address, such as `https://panel.example.com:8443/status`, without signing in.

- It lists what this server offers, in words a customer knows: Websites, Databases and Control panel, Email when this server hosts it, and DNS when it has name servers. Each **Works**, **Has a problem** or is **Not known**, and says since when, if the panel saw it change. That time is forgotten when the panel restarts.
- The panel looks every 30 seconds, at the same services as the alerts, and asks the web server on this server for an answer. A reading that failed, or is older than 3 minutes, is **Not known**. So is a service that is starting, and a web server that runs but does not answer; when that takes longer than 2 minutes, it has a problem. It does not open your customers' websites, so one website can be broken while Websites works.
- Under **Write a message** you say what customers should know: a problem, or planned maintenance with its start and end. Add updates as you go, and close it when it is over. Maintenance is over by itself at its end. What is over stays on the page for 7 days. **Remove** takes away what was written by mistake. Messages are plain text, up to 1000 letters, and you can write one before you turn the page on. The panel does not translate them.
- The page shows your brand when you have set one, and otherwise names nobody. It is in English, Arabic, Hindi or Roman Urdu, as the visitor's browser asks or the visitor chooses.
- It gives away no version, program, host name, address, website, customer or number. Visitors get what the panel has in memory, so they cause no work on the server, and one address gets 240 requests at once and 10 a second after that. It is a page of the panel: who can open it can open the sign-in page too, and the source of both, like every page of the panel, carries Sifruno's name.
- While it is off, the address answers as one that does not exist. Only an admin can change it, and Activity records each change without the words. It is kept in `status-page/` in the panel's state folder.

**It runs on the server it speaks for.** When the whole server, its network or the panel is down, the page is down too, and it cannot say so. For that you need something outside: an uptime checker at another company or on another server that asks for one of your websites every minute or so and tells you when it does not answer. If customers should read about an outage of the whole server, keep a page there too, and give them that address.

### Tell other programs what happened

Under **Settings**, **Tell other programs**, an admin enters the address of a program of yours, such as billing, chat or automation, and ticks what it is told of. The panel then sends it a short message when it happened:

- a website was created, suspended, resumed or deleted, or its plan was changed;
- a customer was added or removed, or its sign-in was turned off or on;
- a backup or a restore failed, or a restore finished.

This is apart from **Alerts**, which tell a person about a problem on the server.

- **The address** starts with `https://` and its certificate must be one this server trusts. A program on your own network works too; one on this server itself (`127.0.0.1`) is refused, and a redirect is not followed. It can hold a token, so the panel never shows it again, only its host name. There can be 5 programs.
- **The signing secret** is made by the panel and shown once. Put it into the program, which checks with it that a message is from your panel. **Replace the secret**, in the menu beside the program, makes a new one; for 24 hours messages are signed with the one before too. If the new one is lost, replace it again: each secret replaced in the last 24 hours still signs, so the one the program has goes on working.
- **Send a test** sends one message with `"test": true`, also while the program is turned off, and says how it went.
- **When a message does not arrive** (any answer but 2xx, or none within 10 seconds), it is tried again after about 1 minute, 5 minutes, 30 minutes, 2 hours and 8 hours, and then given up. What waits is kept on disk and goes out after a restart of the panel. At most 500 events wait for one program; after that the oldest is thrown away, and the page says how many were. A program is never turned off by itself: when nothing arrived for a day, the page says so.
- **Turn off or remove a program** and what waits for it is thrown away. What happens while it is off is not sent later.
- **Last messages** lists the last 50, with the result and the next try.
- Only an admin's own session can read or change any of this, and Activity records each change without the address. It is kept in `webhooks/` in the panel's state folder. The copy of the panel's settings on your backup storage holds the programs with their addresses and secrets, but not the events that waited.

Messages can come twice, and not always in the order things happened. A website whose delete stopped halfway is told as deleted when the delete is finished. Not told are a backup or restore that a restart of the panel cut off, a change whose result the panel never learned, and a change you make in another way than through this panel, such as with a command as root. Neither are previews of pull requests, websites under **Static sites (old)**, and what happens on your other servers: set it up on each. Saving a changed plan that websites already have sends nothing; giving a website another plan does.

#### What a message holds

A POST request with a JSON body, such as:

```json
{"type":"website.created","timestamp":"2027-01-01T10:00:00Z","data":{"website":{"id":"0123456789abcdef0123456789abcdef","domain":"shop.example.com"},"customers":["bakery"],"kind":"wordpress","by":"admin"}}
```

| `type` | `data` besides `by` |
| --- | --- |
| `website.created` | `website`, `customers`, `kind`: `wordpress`, `php`, `app`, `copy` (a test copy), `moved` (from another server) or `account` (made through the WHM API) |
| `website.suspended`, `website.resumed`, `website.deleted` | `website`, `customers` |
| `website.plan_changed` | `website`, `customers`, `plan` (left out when the website is on no plan any more) |
| `customer.created`, `customer.turned_off`, `customer.turned_on`, `customer.removed` | `customer` |
| `backup.failed`, `restore.failed` | `website`, `customers` |
| `restore.finished` | `website`, `customers`, `restored`: `both`, `files`, `database` or `item` (one file or folder) |
| `webhook.test` | `test` |

`customers` holds the usernames of the customers who have the website, and is left out when nobody has it. `by` is `admin`, `customer`, `api_token` or `automatic`. There is never a password, a link, an email address, a file path, an IP address or a server's error text in it. Ignore fields and types you do not know: later releases can add some.

#### How a program checks the signature

Messages follow the [Standard Webhooks](https://www.standardwebhooks.com/) specification, which has ready libraries for many languages. By hand it is this:

1. Read three headers: `webhook-id`, `webhook-timestamp` (seconds since 1970) and `webhook-signature`.
2. Refuse the message when the timestamp is more than 5 minutes from now.
3. The key is the part of the secret after `whsec_`, decoded from Base64.
4. Make the text *id*`.`*timestamp*`.`*body*, with the body exactly as it came, before any JSON is read.
5. Make its HMAC-SHA256 with the key, in Base64, and put `v1,` before it.
6. `webhook-signature` holds one or more signatures with spaces between them. Take the message when one of them is the same, and compare in constant time.
7. A message that is tried again has the same `webhook-id`. Remember the ones you took for a day, and answer 200 to one you know without doing the work again.

Answer with 200 within 10 seconds, and do slow work after that. In Node, without a library:

<!-- web/src/lib/webhooks-api.test.mjs runs this example. -->
```js
import { createHmac, timingSafeEqual } from "node:crypto";

// secret: "whsec_…"; headers: request.headers; body: the raw body, a Buffer or string.
export function isFromMyPanel(secret, headers, body, now = Date.now()) {
  const id = headers["webhook-id"], time = headers["webhook-timestamp"];
  if (!id || !(Math.abs(now / 1000 - Number(time)) <= 300)) return false;
  const key = Buffer.from(secret.replace(/^whsec_/, ""), "base64");
  const want = Buffer.from("v1," + createHmac("sha256", key).update(`${id}.${time}.`).update(body).digest("base64"));
  return String(headers["webhook-signature"]).split(" ").map((one) => Buffer.from(one))
    .some((one) => one.length === want.length && timingSafeEqual(one, want));
}
```

### Websites with Joomla or Nextcloud

Under **Websites > New website**, **Another app** installs one of two apps from a fixed list: Joomla (a website with pages and menus) or Nextcloud (files, calendars and contacts). Each is published by its own project, not by you and not by Sifruno. The server downloads the release from the project's own address and installs it only when its SHA-512 is the one Sifruno lists. You choose the domain, the admin's name, email and password, and for Joomla the site name; the last page has **Open** and **Open admin**. An app goes only into a new website, and `panelctl websites create` and the billing modules do not make one.

| App | Disk limit at least | Memory at least | CPU and disk speed at least | PHP |
| --- | --- | --- | --- | --- |
| Joomla | 1024 MiB | 256 MiB | any plan's | 8.3 or 8.4 |
| Nextcloud | 2048 MiB | 512 MiB | 25% and 5 MiB a second | 8.3 or 8.4 |

With a plan that gives less than this, nothing is started and the form says what is missing. An app website cannot be put on another PHP version than these. A reseller's websites count against its limits as any other website does. The app's own PHP limits are set on its website whoever makes it (Nextcloud: 512 MiB of memory and per upload), also when they are above what you let customers choose under **Settings**; the plan's memory still holds for all of the website together.

The server makes one website at a time. Nextcloud is large: while it is being installed, up to 34 minutes on a very slow server, another new website has to wait and be started again.

**Update each app from its own admin pages; the panel does not update it.** In Joomla, sign in under `/administrator/` and use **System > Update**. In Nextcloud, **Administration settings > Overview** says when a new version is out and opens its updater. Neither updater has been tried on a Sifruno server, so take a backup first.

Nextcloud names Apache and nginx as its supported web servers. It runs on OpenLiteSpeed, which Sifruno uses, but Nextcloud does not list it. Its own files are reached through addresses with `index.php` in them.

About a Nextcloud website:

- People's files are in `nextcloud-data` in the website's home folder, outside `public_html`, so no visitor's address reaches them. The website's backups include them.
- Its background job is on the website's **Cron jobs** page. It names the PHP version the website was made with: after you change the version, change it in the job too.
- It answers to its domain, with and without `www.`. For another address added later, put that name in `trusted_domains` in `public_html/config/config.php` with the file manager.
- Sifruno sets up no way for a website to send email, so set an SMTP server in Nextcloud before you rely on its password reset.

### Apps in containers

For a website whose app is written in another language than PHP, such as Node.js, Python or Go. An admin names an image; its app then answers at the website's domain, with the website's certificate, in place of `public_html`.

Turn it on by running the installer again with the options you installed with and `--containers`. It installs Podman from AlmaLinux. A server without the option has no Podman, and the panel says how to turn it on.

On a PHP website's **Settings** page, **App in a container** asks for:

- **Image**: one from Docker Hub, `ghcr.io` or `quay.io` that anyone may download, with a tag or digest, such as `node:24-alpine`. Images that need a password cannot be used.
- **Port**: the one the app listens on inside its container. It gets the number in `PORT` too. No port of the server is opened, and two websites can use the same one.
- **Command** and **variables**, if the app needs them. A variable's value is not shown again. Put passwords there and not in the command: other websites on the server can read an app's command, image and port.

**Start** downloads the image and starts the app; on a slow server this can take minutes. The website changes over once the app listens on its port. If any step fails, the website shows what it showed before and the page says what went wrong. **Get the newest** downloads the image again; a restart of the server runs the image that is there. **Back to PHP** removes the app and its image and leaves its files.

An app that ends by itself is started again after a few seconds. If that goes on for about half an hour, the server stops trying until someone presses **Start**. Suspending or deleting the website ends a download or a start that is under way; restoring the website's files from a backup stops the app for as long as they are copied.

What an app can and cannot do:

- It runs as the website's Linux user, under the website's memory, CPU and process limits, and its image counts on the website's disk limit: Node needs about 170 MB, so give the website room.
- It writes to `/data` and `/tmp` only. `/data` is the folder `app-data` in the website's home, which the file manager shows and the website's backups include. `/tmp` is empty after each start. The image itself is not in the backups.
- The container has one user. An image that starts as root and changes to another user, or writes elsewhere, does not start: nginx, Apache, PostgreSQL, MariaDB and Redis, for example. Images that name one user of their own, as Node's do, work.
- It reaches the internet, and not this server's databases, mail server or panel.
- `.htaccess` files, password-protected folders and moved addresses do not apply to it: the app answers every address. The website's domains, certificate and **Always use HTTPS** stay.
- **Always use HTTPS** and the panel's redirects do not apply to WebSockets: a program that opens one with `ws://` reaches the app without encryption. Let the app's pages open `wss://` only.
- The web server itself writes `X-Forwarded-For` (the visitor's address), `X-Forwarded-Host` and `X-Forwarded-Proto`. An app must not trust any other header of this kind, such as `X-Forwarded-Port` or `CF-Connecting-IP`: a visitor can send it. [Which visitor's address a website sees](#which-visitors-address-a-website-sees) says what it gets behind a proxy. A request that comes from this server itself over HTTP/1.1, such as one from a proxy of your own on it, may carry no `X-Forwarded-For` at all. On a WebSocket it can trust one thing only, the last address in `X-Forwarded-For`.
- The website's own programs, such as its cron jobs, run as the same Linux user and can read the app's variables and files.

One app per website. The website's customer sees whether it runs and its last lines, and changes nothing. The app's output goes to the server's journal, which also keeps it for a while after the app or the website is gone.

A website has either an app or its PHP pages. If you delete `.sifruno-container` in the website's home over SFTP, the app runs until its next start; **Get the newest** repairs it.

### Update Sifruno

An update installs a newer release over this one, the way an install does: get.sh downloads the release from GitHub, checks the tarball's SHA-256 and every file against its `SHA256SUMS`, and only then runs the release's `install.sh`. Websites, databases, accounts and the panel's settings stay. The broker and the panel restart, so the panel may not answer for a minute or two; websites keep running. On a server that hosts email, an update that changes the mail server or its settings, as the one to 0.9.8 does, stops it once: about ten seconds for settings on a small server. Other mail servers send again what they could not deliver meanwhile. `/usr/local/lib/sifruno/bin/sifruno --version` prints the release this server runs.

#### From the panel

1. Sign in as the admin and open **Updates**. It says which Sifruno this server runs and which release GitHub lists as the latest, with a link to what's new. The panel asks GitHub at most every few minutes; **Check again** asks now. Only an admin sees this page: customers get neither the page nor its API.
2. Press **Update now** and confirm. The broker starts `/usr/local/lib/sifruno/bin/sifruno-update` as root in a systemd unit of its own, `sifruno-update.service`, so the update carries on while the panel restarts. One update runs at a time: pressing again while one runs is refused.
3. The page follows the update and, once the panel is back, says whether it worked. A failure says what happened and what to do, with the log's last lines under **Technical details**. If you signed in with the access key, the restart ends that session: sign in again when the page asks.

**If the new release does not start, the server goes back by itself.** When the update fails after the new programs are in place, for example because the Panel helper or the panel does not start, or does not stay up for 10 seconds, `install.sh` puts back the release it kept: programs, UI, both units and the install options. The panel's and the helper's records stay. This needs both services to have run on the old release. It is not done with `--no-start`, nor when somebody stops the update, such as with Ctrl+C. System packages, host configuration, opened ports, the mail server and webmail are not taken back. If going back fails too, the log says what stopped it; see [Go back to the previous release](#go-back-to-the-previous-release). The installer does this from 0.9.9 on, whichever release you update from. **Updates** says that the server went back, and why; the page of 0.9.8 and earlier says only that the update failed, with exit status 20.

The update runs the new release's `install.sh` with the options this server was installed with. `install.sh` keeps them in `/etc/sifruno/install-options` (root's, 0600): `--panel-host`, `--acme-email`, `--public-ip`, `--no-firewall`, `--dns`, `--dns-ns1`, `--dns-ns2`, `--dns-second`, `--email`, `--mail-host`, `--containers` and `--waf`. A server installed before that file existed has none, and the update stops and says so: update once from the command line, as below; that run writes the file.

`--public-ip` must be this server's public IPv4 address: Sifruno serves websites over IPv4 only, so `install.sh` refuses an IPv6 address or an empty one. On a server installed earlier with an IPv6 `--public-ip`, an update from the panel stops for that reason before it changes anything. Update once from the command line, as below, with `--public-ip` and the server's public IPv4 address; that run records it.

On the server, `/var/lib/sifruno-update/update.log` holds everything get.sh and `install.sh` printed in the last update, `/var/lib/sifruno-update/status` its state, and `journalctl -u sifruno-update` the unit's own messages. When the Updates page says that the Panel helper does not answer, `journalctl -u sifruno-broker` names what the helper could not read.

**If the Panel helper does not answer,** the page says so after 3 minutes and shows **Start the Panel helper**. The panel has no root rights and cannot start the helper alone: the button makes the panel stop, and systemd then starts the panel and a stopped helper with it. The panel does not answer for about a minute; websites keep running. The same on the server, as root: `systemctl reset-failed sifruno-broker; systemctl restart sifruno-broker`. The button does not help a helper that cannot start, or one that runs but hangs: read `journalctl -u sifruno-broker -n 20 --no-pager`.

An update from the panel does not run over SSH. If sshd's configuration has a `Match` rule on addresses or hosts (`Match Address`, `Match Host`, `Match LocalAddress`, `Match LocalPort` or `Match RDomain`), `install.sh` cannot tell whether you could still sign in over SSH, so it refuses before it changes anything, and the log says so. Update from the command line over SSH then.

#### From the command line

As root on the server, run get.sh with the release's tag and **the same `install.sh` options you installed with**. `sudo cat /etc/sifruno/install-options` shows the ones the last run recorded.

```bash
curl -fsSL -o get.sh https://get.hostlelo.com
sudo bash get.sh --version v1.3.0 -- --panel-host panel.example.com --acme-email YOUR-ADDRESS
```

Give the options again every time. A run without them installs the release as if they had never been given: the panel answers on loopback only instead of on its host name and port 8443, Let's Encrypt is off for websites and the panel, and on a server installed with `--no-firewall` the installer opens ports in a running firewalld. That run also records its own options, so the next update from the panel uses them too. Add `--dry-run` after `--` to see the plan first.

With sudo, keep the SSH connection's details for the check above: `sudo --preserve-env=SSH_CONNECTION bash get.sh ...`. To install a release you built yourself, follow [Install](#install) with the same options.

#### Going on from 0.9.8

On a server installed with `--panel-host`, the Panel helper of 0.9.8 does not start: the panel opens, but websites cannot be listed or changed, and **Updates** says "Waiting for the Panel helper". Websites keep running. As root, take the new option out of the helper's unit and start it again:

```bash
sed -i 's/ --panel-public//' /etc/systemd/system/sifruno-broker.service
systemctl daemon-reload
systemctl reset-failed sifruno-broker
systemctl restart sifruno-broker
```

Within a minute the websites are listed again. Then open **Updates** and update to 0.9.9 or newer, which writes the unit anew. Until then, do not turn the firewall on in **Security**: without that option the helper does not know that port 8443 has to stay open.

#### Go back to the previous release

Before replacing an installed release, the installer checks free space and briefly stops the panel and broker so neither writes during the copy. A new website that is being made is finished first, for up to a minute; one that takes longer is cut off, and its page says what to do. It does not wait for a website that is being moved here. Schedule a quiet period. It keeps the last three complete copies, and always the last one whose panel and broker ran here when it was made, in `/var/lib/sifruno-rollback/`, named by UTC date and time. The store and each copy are root-only (0700). They contain private keys and account records. Keep them private.

Each copy contains `bin`, the panel UI, both systemd units, `/etc/sifruno/install-options` if present, `/var/lib/sifpanel/state` and `/var/lib/sifruno-broker`. The manifest records the old version, target and time. **This is not a site backup**, and it is lost with the server: see [Rebuild on a new server](#rebuild-on-a-new-server) for the copy that is not. Websites, homes, databases, mail, webmail and backups are not copied. Webmail's program and its address books both stay as they are, so they fit each other; going back to a release that has no webmail closes it. Such a release also does not tell webmail of a mailbox it deletes. When you update again, have webmail forget the addresses that were deleted meanwhile, with the command under [Webmail](#webmail). Going back does not undo package upgrades, host configuration or changes to Linux users.

Wait for the update to finish. As root, list the copies, replace `NAME` with the exact name from the first column, preview, then run:

```bash
cd /usr/local/lib/sifruno
bin/sifruno-rollback
bin/sifruno-rollback --dry-run NAME
bin/sifruno-rollback NAME
```

The command saves the current release first, stops both services for the copy and restore, puts back the programs, UI, units and install options, then reloads systemd and checks both services and the panel on `127.0.0.1:8080`. It retains the rollback command even when going back to a release that lacked it. To undo, run it again with the new name printed after `Kept`. If startup fails, check `journalctl -u sifruno -u sifruno-broker` and use that recovery copy.

If an interrupted update left the UI folder missing, rollback still saves the surviving files in a private `partial-` folder. This copy is for manual recovery only. It is not listed or rotated with complete releases. Remove it manually once the restored release works and you no longer need the files.

**Before going back to release 0.7.0 or earlier, press Back to PHP on each website with an app in a container.** Such a release does not know these apps: it serves `public_html` again as soon as it starts, does not show the app, and leaves it running, also on a website you suspend or delete there.

**Going back to a release from before malware scanning, once a scan has moved a file away.** The files a scan moved away are in `/home/.sifruno-quarantine`, and the Panel helper of an older release will not start while a folder that is no website's home is in `/home`. `sifruno-rollback` checks this before it stops anything and refuses such a release. To go back all the same, move the folder out first (`mv /home/.sifruno-quarantine /root/`), and put it back before you update to a release with malware scanning again, or its files cannot be put back.

**Going back to a release from before previews of pull requests (0.9.7 and earlier), while a website has previews.** The Panel helper of such a release does not start with their records. After the copy, and before it replaces anything, `sifruno-rollback` has the kept release read the copied records, for a minute at most. If it cannot, the command says so, deletes the copy and starts both services again. Turn previews off on every website, wait until they are gone, delete any hosting account that is left whose name is `pv` and eight letters or digits, and run it again. With `--restore-state` the kept records are used, and checked as described below.

**Current panel and broker state stays by default.** An older program might not read newer state. A release without **Another app** shows a Joomla or Nextcloud website as a PHP website; the website goes on running. A release without **Look only** API tokens and the **Servers** page starts as usual: it does not read `operator/look-tokens.json` or `servers/`. A release that has the **Servers** page but no **Manage websites there** reads the list as before, leaves `servers/manage.json` alone and only looks; if you remove a server there, its second token is deleted when you are back on the newer release. It refuses every Look only token, so a panel that looked at this server says so until you are back on the newer release; revoke those tokens before going back if they should not come back with it. If you ran `panelctl admin reset`, or added or reset an admin under **Security › Admins**, have each setup link opened and the setup finished (or remove that admin) before going back to a release without that command: while one is waiting, such a release refuses `operator/admins.json` and the panel does not start, for every admin and customer. Before going back to a release that has no **People who sign in** in a customer's menu on **Customers**, remove every person there: while one is recorded, such a release refuses `operator/customers.json`, and the panel does not start either. The same goes for a release that has no **Make a reseller** in that menu while there is a reseller: before going back to one, remove the logins of each reseller's customers on **Customers**, then choose **Change reseller limit** and **Make it an ordinary customer** for the reseller. The websites stay as they are. A release that has **Make a reseller** but does not ask there how many websites it may have in all refuses the file too while a reseller may make websites: before going back to one, set that number to 0 for each reseller under **Change reseller limit**. The websites they made stay on their lists. A release without account limits for the disk also forgets what it does not know: after going back to one and forward again, a website whose disk speed limits you changed has the defaults (50 MiB and 2000 operations a second) until you set them again, and a database user whose connection limit you removed gets the default of 25. Before going back to a release that has no **What its customers can use** in a plan's form on **Customers › Plans**, tick every tool there on each plan and save it: while a plan leaves one out, such a release refuses the file with the plans, so its Plans page does not open and no website can be made with a plan or put on one, until you are back on the newer release. A release that has the list but not **WordPress updates** in it refuses the file the same way while a plan leaves that out: tick it on each plan first. The same goes for a release that has no **How many its customers can have on a website** there: empty those fields, and **Traffic a month**, on each plan first. A release that has no **Protection** page for a website refuses the records of all websites once one of them had a folder protected or an address blocked there, even if that was taken back since: its panel helper does not start, so the panel shows and changes no website. The websites themselves go on as they were. Going back to one therefore needs `--restore-state` with a copy from before that, as described below. It takes off every password and block set since the copy was made, so look at those folders afterwards: they open without a password. Going back to a release without DNS hosting leaves PowerDNS running: the zones keep answering, but no tab shows or changes them until you are back on the newer release. Going back to a release without a second name server (0.6.0 and earlier) loses no zone and no record: PowerDNS keeps the config that sends the zones on, so the second server goes on getting changes to the zones it has, and a removed zone leaves it too. A zone made meanwhile is not listed for it, the panel does not say how it is doing, and that release's installer, run by hand, writes PowerDNS's config without it. Updating again keeps the second name server: the installer finds it in PowerDNS's config and says so. If you do not come back to the newer release soon, remove the second server (**Taking it away** under [Second name server](#second-name-server)). Going back to a release without DNSSEC leaves signed zones signed and answering, but the DNS zone part of a website whose zone was signed or unsigned there does not open until you are back on the newer release. Going back to a release without email hosting leaves the mail server running in the same way. Going back to a release without [storage this server can only add to](#backups-this-server-cannot-delete) (0.9.7 and earlier), while such a storage is set up, stops the backups: that release asks the storage for SFTP, which its key does not open, so every backup, list, restore and clean-up fails after some seconds with "could not reach the backup storage server". It can delete nothing there. To have backups meanwhile, give it another storage under **Server > Backups**, or put an ordinary line for the key on this one. Back on the newer release, open **Change**, choose **Storage this server can only add to** and save once if you changed or confirmed anything about the storage in between: the older release drops that choice when it writes the settings. Going back to a release that does not copy old mail leaves the messages that were copied where they are; back on the newer release, **Copy the mail** goes on where it stopped. Before going back to a release that cannot bring mailboxes from a backup file, finish or stop each move of a website that came as a backup file, press **Disconnect** on each website's Email page that is connected with one, and wait until `ls -A /var/lib/sifruno-mailfile` shows nothing: such a release opens no move of a website or its mail while a connection of that kind is recorded, and deletes nothing in `/var/lib/sifruno-mailfile`. Before going back to a release that cannot move a DirectAdmin, CyberPanel or Plesk backup file, finish each move of a website that came as one, or stop it with **Stop and delete the file** (an unfinished one is gone 24 hours after its upload at the latest). An older release can neither read nor remove such a record: while there is one, every move fails there, until you are back on the newer release. To put back the records of that time too, preview `bin/sifruno-rollback --dry-run --restore-state NAME`, then run `bin/sifruno-rollback --restore-state NAME`. This discards panel changes since the copy, including account records, sign-ins and the broker journal, and can bring back old access settings. Websites' files and databases stay as they are now, so have independent backups. The saved records must match the accounts on the server: the command checks that first, names each account that was made, deleted or made again since, and changes nothing if there is one. Use `--restore-state` when undoing a state restore too.

If space runs low, wait until no update or rollback is running. Check the list and the manifest. To permanently discard **one** old copy, substitute its exact name in `rm -rI -- /var/lib/sifruno-rollback/NAME`. Keep a known working copy.

### What is backed up, and where

Set up a storage server under **Server > Backups** once: any machine you can reach over SFTP, best one at another provider. The panel makes an SSH key for it and shows the backup password once. Keep that password somewhere else. Everything in the storage is encrypted with it.

If the storage server has SELinux on, as AlmaLinux does, and its backup user's home is not under `/home` (say `/srv/backup`), SSH refuses the panel's key until the key's folder has the type SSH may read. On the storage server, as root:

```bash
dnf -y install policycoreutils-python-utils
semanage fcontext -a -t ssh_home_t '/srv/backup/\.ssh(/.*)?'
restorecon -Rv /srv/backup/.ssh
```

![Every night the panel sends its own settings and each website to a storage server and tests one website's backup a week. A whole website, one file or the panel's settings on a new server come back from there. A test that fails raises an alert.](diagrams/backup-restore.svg)

| What | Where its copy is | How often |
| --- | --- | --- |
| Each website: its files and databases | The storage server | Every night from 02:30, server time, and when an admin presses **Back up now** |
| The panel's own settings: admins, customers, plans, alerts | The storage server | Every night, before the websites, and with **Copy now** |
| Email, with `--email` | `/var/lib/stalwart-backups` on this server only ([Email hosting](#email-hosting)) | Every night at 03:00 |
| Webmail's address books and settings, with `--email` | `/var/lib/sifruno-webmail/backups` on this server only ([Webmail](#webmail)) | Every day at 03:40; the last seven stay |
| The programs and the panel's records before an update | `/var/lib/sifruno-rollback` on this server only | At each install or update; the last three stay |
| DNS zones, with `--dns` | Nowhere. Losing `/var/lib/pdns` loses them. A [second name server](#second-name-server) holds a copy it answers with, but nothing restores from it | |

Old backups are removed once a week: every one from the last 7 days stays, and 4 weekly ones. Whoever breaks into this server can delete the backups on an ordinary SFTP storage as well; [storage this server can only add to](#backups-this-server-cannot-delete) stops that.

Once a week the panel restores one website's newest backup into a private folder, compares it with the list of what was backed up, and throws it away: the **restore test**. A website keeps running meanwhile. Its result is on **Server > Backups**, and a test that fails is among the alerts.

From a website's **Backups** page, an admin or the website's customer brings back the whole website or one file or folder. What was added after a backup stays: a restore replaces files and tables and removes none. Before a customer's restore, and before one file goes back to its place, the panel backs the website up as it is, so that step can be undone. An admin who restores a whole website presses **Back up now** first: that restore makes no backup of its own.

A website's code can also come from a Git repository ([Deploy from Git](../internal/hostaccounts/README.md#deploy-from-git)). That is a way to put files here, not a backup: uploads and the database are not in Git.

### Backups this server cannot delete

With an ordinary SFTP storage, whoever gets root on this server can delete every backup too: the key for it is here. Under **Server > Backups**, **Set up backup storage** (or **Change**), choose **Storage this server can only add to** instead. Then the storage server starts [rclone](https://rclone.org/commands/rclone_serve_restic/) for this server's key and nothing else, and rclone takes new backups but refuses to delete or change one. SSH stays the only way in, and nothing new is installed on this server.

![The Panel helper sends encrypted backups with an SSH key that starts only rclone on the storage server. rclone adds new files and refuses to delete or change one. A nightly check tries that and says Locked, or Not locked when it was not refused. Old backups are removed on the storage server itself.](diagrams/add-only-backups.svg)

**On the storage server**, as root. The page shows these lines with your user, folder and key filled in:

1. Install rclone and restic from the system's packages: `dnf install epel-release && dnf install rclone restic`, or `apt install rclone restic`. rclone has to be at `/usr/bin/rclone`. Versions 1.60.1, 1.74.4 and 1.76.1 were tried; take 1.75 or newer where you can, because it fixes a path flaw in older versions ([CVE-2026-71309](https://github.com/rclone/rclone/security/advisories/GHSA-45pq-889g-fcgh); its advisory saw no way out of a folder on a local disk).
2. Make a user and a folder for this server's backups alone:

   ```bash
   useradd --no-create-home --home-dir /home/sifbackup --user-group --shell /bin/bash sifbackup
   install -d -m 750 -o root -g sifbackup /home/sifbackup /home/sifbackup/.ssh
   install -d -m 700 -o sifbackup /srv/backups/this-server
   ```

   The user needs an ordinary shell: with `nologin` the line below does not start. Its home belongs to root and lies outside the folder (see **The folder holds only the backups** below).

3. As root, put one line in `/home/sifbackup/.ssh/authorized_keys`, and take away any other line with this key. Leave the file root's, and readable by the user (`chmod 644`):

   ```
   restrict,command="/usr/bin/rclone serve restic --stdio --append-only /srv/backups/this-server" ssh-ed25519 THE-KEY-THE-PAGE-SHOWS
   ```

   On AlmaLinux and other systems with SELinux, then run `restorecon -R /home/sifbackup`.

Then choose **Save and check**.

**The folder holds only the backups.** rclone stops this server from deleting and from changing a file. It does not stop it from adding one, under any name, anywhere in the folder. So nothing may be in the folder that the storage server runs or trusts. Above all, it must not be the backup user's home, nor a folder above that home: a home has files that are read at the next sign-in, and whoever can add those can take over the account, with every backup in it.

- The lines above make that so: the folder is the user's only place to write, and its home is root's and elsewhere. `getent passwd sifbackup` shows a user's home.
- The page and the Panel helper refuse folders that are, or may hold, a home or the system's own files, such as `/home/NAME`, `/var/lib/NAME`, anything under `/etc`, a folder straight under `/`, a folder named like the user, hidden folders and a website's folder. They refuse root as the backup user.
- They go by the name, and the check also looks for sign-in files. Neither can know every home, nor see that a folder is a link to one, so see to it yourself when you use a user or a folder of your own.
- **A folder that already holds this server's backups** can be used only when all this is true of it. Then they stay, and are protected too. Otherwise move it first: make the user and the folder with the lines above, move what is in the old folder (`config`, `data`, `index`, `keys`, `locks`, `snapshots`) into the new one, and run `chown -R sifbackup /srv/backups/this-server`.
- **Each server gets a user and a folder of its own**, and no folder lies inside another's. Otherwise one server could add files among the other's backups.

**How the panel knows.** It does not take the line's word for it. It asks the storage with the same key for SFTP and for a command of its own, looks whether the backup user's sign-in files can be seen in the folder (by fixed names, without reading them), writes a small file of its own there and tries to delete and to change it, and tries to delete backup files with made-up names. It never does this to a real backup. This runs at set-up, every night before the backups, and with **Check now**. A nightly check without an answer is tried again after half an hour, three times in all:

| The page says | What it means |
| --- | --- |
| **Locked** | Every one of these was refused, and no sign-in file was seen |
| **Not locked** | At least one was not refused, or the folder is no folder for backups alone. New storage is then not saved. For storage in use the backups go on, and the **Security** page counts it until a check says Locked |
| **Not known** | The storage did not answer, answered something else, or the last good answer is over three days old. This is never shown as Locked. If the answer before was Not locked, the page says so too |

It says this about this server's key. It cannot see a home with no sign-in files in it yet, or one further down in the folder. It says nothing about another key or password for the storage server, so do not keep one on this server. Someone with root here can still read the backups, add useless ones and fill the disk there, and can make this page show anything: look at the storage server itself after a break-in. Give the storage's folder a disk or a quota of its own.

**Old backups are removed there, not here.** This server cannot, so the weekly clean-up does not run and the storage grows until one runs on the storage server. **Clean up on the storage server** on the page has the lines. As root there, make a file for the backup password and write the password into it:

```bash
install -d -m 755 /etc/sifruno-backup-storage
install -m 640 -o root -g sifbackup /dev/null /etc/sifruno-backup-storage/sifbackup-srv-backups-this-server.password
```

It stands under `/etc`, where no folder for backups may be, so no server that adds backups there can read it. Save this as `/etc/cron.d/sifruno-sifbackup-srv-backups-this-server`:

```
RESTIC_REPOSITORY=/srv/backups/this-server
RESTIC_PASSWORD_FILE=/etc/sifruno-backup-storage/sifbackup-srv-backups-this-server.password
10 12 * * 0 sifbackup /usr/bin/restic --no-cache unlock && /usr/bin/restic --no-cache forget --host sifruno --keep-within 60d --prune
```

- It runs as the backup user, so that new files stay that user's, and in the daytime, away from the nightly backups.
- It keeps every backup from the 60 days before a website's newest one. **Keep by days only, never by number.** With a rule such as "the last 7", somebody who broke into this server could add seven empty backups, and the clean-up would then delete the good ones itself ([restic's documentation](https://restic.readthedocs.io/en/stable/060_forget.html#security-considerations-in-append-only-mode) describes this). With 60 days you have that long to notice. Choose more days if you have the room.
- The storage server can then read the backups, because it has their password. If you do not want that, run the same two commands now and then from your own computer with a key of its own.
- The page shows how much is stored, and warns when backups are more than a week past the 60 days.

**If the storage server runs Sifruno too**, its SSH settings allow every user but root and wheel SFTP only, whatever the key's line says. There, make the user and the folder as above, but put the line in `/etc/sifruno/ssh/authorized_keys/sifbackup` (owner `root:sifbackup`, mode 0640) and let this one user's line decide, as `/etc/ssh/sshd_config.d/41-sifruno-backup-storage.conf`:

```
Match User sifbackup
    ForceCommand none
```

Test it with `sshd -t`, then `systemctl reload sshd`. Without it the panel answers that the key opens SFTP.

**Locks.** restic leaves a lock in the storage when it is killed. rclone lets this server remove locks, and only those, so each check removes dead ones and a stuck backup tries once more after that. **Going back to SFTP** is **Change** again, with an ordinary line for the key; backups can then be deleted from here again.

### Rebuild on a new server

Do this when the old server is lost. On the dev VM one server played both parts, and a website and the panel's records came back this way ([the run](proofs/README.md#a-lost-servers-website-on-a-new-one-on-the-dev-vm)); a second machine has not been tried. It needs backup storage that the old server was set up with (**Server > Backups**) and three things you keep somewhere else: the storage's address and folder, a way to add an SSH key there, and **the backup password**. Without the password nothing in the storage can be read, by you or by anyone else. The panel shows it once, when storage is set up, and asks you to save it; it is in no copy.

Each night, before the websites, the panel copies the server's own settings to the same storage. **Server > Backups > The server's own settings** shows the last copy, its size and why one failed, and **Copy now** makes one. A failed copy is also among the alerts. Old copies are removed by the same rule as website backups: every copy from the last 7 days is kept, and 4 weekly ones, for each server by itself. On [storage this server can only add to](#backups-this-server-cannot-delete) the storage server's clean-up removes both.

| What | How it comes back |
|---|---|
| Admins, customers, their passwords and code apps, the access key, API tokens, the support contact, where alerts go, the outgoing email account with its password, whether customers are emailed about disk space and about failed cron jobs, the AI help settings with their key, the websites where AI help raises PHP limits by itself (which ends there, since a website made again has a new ID), whether terminals are on, whether AI assistants may connect, the programs that are told what happened with their addresses and secrets, the other servers of the Servers page with their tokens (both kinds), the activity log, hosting plans | From the copy, in step 4 |
| What customers asked you or their reseller for, with the answers | From the copy, in step 4, for the admins and resellers. A website made again has a new ID, so its old requests no longer open it, and its customer no longer sees them |
| Websites: files, databases, views, triggers, routines and events | From each website's own backup, into a website you make again, in steps 5 and 6 |
| Which website belongs to which customer | By hand, in step 7: a website made again has a new ID |
| Each website's address, plan, limits, PHP version, other addresses, redirects, protected folders, blocked addresses, SFTP keys, cron jobs, automatic Git deploys, previews of pull requests and app in a container | By hand. `accounts.json` in the copy lists them, except which websites deployed by themselves or had previews: turn that on again on each website's Files page. An account whose name begins with `pv` and whose address ends in `sslip.io` was a preview; leave it out. Of a protected folder it lists the users, not their passwords: give each a new one. An app in a container is not in it: its files come back in `app-data`, and you enter its image, port, command and variables again |

With a [second name server](#second-name-server), stop PowerDNS there before you install the new server with `--dns-second` (**If this server loses its zones**).

**Not brought back:** the history of each website's CPU and memory use and of its disk use and traffic, DNS zones with their DNSSEC keys, the PowerDNS key, mail, webmail's address books, database users other than each website's own, certificates (they are asked for again once DNS points at the new server), open sign-ins, tokens for the WHM-compatible API, the reasons kept for suspended websites, the results of earlier backups and moves, the firewall, SSH and other system settings, and everything changed since the last copy or backup. A passkey works again only if the panel keeps its host name; the password and code always work.

**The old broker state cannot be put into service on a new server.** Each hosting account's record names the exact folders of its home on the old disk, and the broker refuses an account whose folders are not those. The copy holds that state (`broker/`) so that you can look something up. Do not copy it into `/var/lib/sifruno-broker`.

Run the commands as root, on the new server:

1. [Install](#install) Sifruno, with the options the old server had. If you do not have them, install with the ones you know: `install-options` in the copy lists them, and you can run the installer again with them after step 4.

2. Sign in with the new server's access key. Open **Server > Backups**, open **Bring back a deleted website or a lost server** and choose **Open old backups**. Add the key it shows on the storage server, then give the storage's address, its folder and the saved password. If the old server could only add to that storage, choose **Storage this server can only add to**, and put the line it shows in place of the lost server's. The panel checks the password with the storage before it saves anything. From now on this server's own backups go there too, beside the old ones.

3. Stop both services, list the copies and fetch the lost server's newest. Replace `ID` with the 64 characters at the start of its line, the one that ends in `another server`:

   ```bash
   systemctl stop sifruno sifruno-broker
   cd /usr/local/lib/sifruno
   bin/hostbroker --list-server-copies --state /var/lib/sifruno-broker
   bin/hostbroker --fetch-server-copy ID --to /root/old-server --state /var/lib/sifruno-broker
   ```

   The folder must not exist yet. It holds private keys and password hashes: only root can read it, and it should not leave the server.

4. Put the old panel's records in place of the new ones, and start the services. The new ones are kept in `/root/new-server-state`:

   ```bash
   mkdir -m 0700 /root/new-server-state
   cd /var/lib/sifpanel/state
   for name in operator host-contact brand customer-notice customer-requests reseller-requests status-page security-advice php-limits terminals mcp alerts webhooks outmail customer-mail ai-help ai-help-automatic servers plans activity packages.json; do
     tar -tf /root/old-server/panel-state.tar "$name" >/dev/null 2>&1 || continue
     [ ! -e "$name" ] || mv -- "$name" /root/new-server-state/
     runuser -u sifpanel -- tar -xpf - -C /var/lib/sifpanel/state "$name" < /root/old-server/panel-state.tar
   done
   systemctl start sifruno-broker sifruno
   ```

   If the old server had websites under **Static sites (old)**, add `sites trail` after `packages.json`, always both. Take nothing else from the file: the rest names hosting accounts and databases that are not on this server.

   Sign in as you did on the old server. The new server's access key no longer works. If the panel does not start, `journalctl -u sifruno` says why; move the folder it names back from `/root/new-server-state`.

5. Make each website again with **New website**, with its old address and the same kind (for Joomla or Nextcloud, the same app): WordPress for a WordPress website, so that it has a database for the backup's to go into. For a PHP website that had databases, make them on its Databases page, with the same names after the user name. `less /root/old-server/accounts.json` shows each website's address, plan, limits and the rest of the table above. It does not list databases: a restore that lacks one says which before it changes anything.

6. On **Server > Backups**, under **Bring back a deleted website or a lost server**, choose **Find old websites**, then **Restore** beside each one. The backup's files and databases replace the new website's, and a WordPress website's settings file is pointed at its new database. For another PHP website, put the new database's name, user and password into the website's own settings. A Joomla or Nextcloud website gets back its old `configuration.php` or `config/config.php`: set a new password for its database user on the **Databases** page and write it into that file. If the new website got another user name than the old one, the database's name and user in that file have to be the new ones too, and for Nextcloud also the user name in `datadirectory`. If you gave the website another address, change it inside WordPress afterwards.

7. On **Customers**, use **Change websites** in each customer's menu to give them their websites again, resellers first: a reseller's customer can only get a website that its reseller has. The list to choose from has this server's websites only. The lost server's, which the page counts as deleted, leave the login when you save, and a reseller's customers with it.

8. Point DNS at the new server. For a domain whose zone was signed on the lost server, first remove its DS record at the registrar; a zone that you sign on the new server gets a new one, which goes there two days after the name servers were changed and the zone was signed (see [DNS hosting](#dns-hosting)). When the websites answer, choose **Copy now** on **Server > Backups**, then remove what is left:

   ```bash
   rm -rI -- /root/old-server /root/new-server-state
   ```

### Uninstall Sifruno and keep the data

`sifruno-uninstall` takes the panel off the server and leaves what it hosts. Without an option it only says what goes, what goes on, what stops and what stays:

```bash
/usr/local/lib/sifruno/bin/sifruno-uninstall
```

1. Back up the server, and verify that you can sign in over SSH without the panel. An app in a container runs on, as a systemd unit of its own; press **Back to PHP** first if it should not.
2. Read what the command says. Once the panel is gone, certificates are no longer renewed and backups no longer made, so arrange replacements before the date it names. Changed `.htaccess` files are no longer taken up either: a folder closed later stays open, and changed rewrite rules wait for the web server's next restart.
3. As root, run it with `--yes`:

   ```bash
   /usr/local/lib/sifruno/bin/sifruno-uninstall --yes
   ```

It removes the two units, the programs, the panel's pages and the database users of open phpMyAdmin windows and database downloads, and sign-in blocking's two fail2ban files (then fail2ban reloads without them). fail2ban and firewalld stay installed and running, and the firewall lets in what it did. With `--waf`, it removes the firewall's rules, its log and its logrotate file too, unless the web server still reads them: then the firewall goes on without the panel, and the command says to turn it off on the Security page first. OpenLiteSpeed's ModSecurity module stays. Websites, databases, homes, mail, DNS zones, backup repositories and kept releases stay, and so do `/etc/sifruno` and Sifruno's folders in `/var/lib`, with private keys and account records in them. A suspended website stays suspended.

It refuses, with nothing changed, while an update, a backup, a restore, a mail copy or an open terminal runs. It also refuses while a move of a website or its mail is not finished (`/var/lib/sifruno-broker/migrate`), an uploaded backup file is still there (`/var/lib/sifruno-mailfile`), or a website's **Download a copy** is being made or waits (`/var/lib/sifruno-broker/export`): only the panel takes its key off the old server, and only the panel deletes those files and the password hashes in them. Finish or stop each move, press **Finish** or **Disconnect** on the Email page of a website that is connected with an old server or a backup file, and download and delete each copy.

If it is cut off halfway, run it again, or install Sifruno again.

To have the panel back, install Sifruno again with the options the command prints at its end. The installer takes up the accounts, settings and sign-ins that stayed.

A release without this command: follow **step 1 only** of [Roll back](#roll-back), then remove the programs and the panel's pages with `rm -rI -- /usr/local/lib/sifruno/bin /usr/local/lib/sifruno/ui`. Look into `/var/lib/sifruno-mailfile` first, as above.

The settings the installer made for SSH, the firewall, OpenLiteSpeed and MariaDB stay. Steps 2 to 14 below put each of them back.

### Roll back

The installer prints these steps with the real backup names at the end of every run. Keep one SSH session open while you do this. Steps 13 and 14 each start in the panel, so do that part while the panel still runs.

1. Stop and remove Sifruno's units:

   ```bash
   systemctl disable --now sifruno.service sifruno-broker.service
   rm /etc/systemd/system/sifruno.service /etc/systemd/system/sifruno-broker.service
   systemctl daemon-reload
   ```

2. Remove the sshd policy and reload sshd:

   ```bash
   rm /etc/ssh/sshd_config.d/40-sifruno.conf
   sshd -t && systemctl reload sshd
   ```

3. Put `nsswitch.conf` back from its backup:

   ```bash
   cp -a /etc/nsswitch.conf.bak-YYYYMMDD-HHMM /etc/nsswitch.conf
   ```

4. Put OpenLiteSpeed's config back from its backup:

   ```bash
   cp -a /usr/local/lsws/conf/httpd_config.conf.bak-YYYYMMDD-HHMM /usr/local/lsws/conf/httpd_config.conf && systemctl restart lsws
   ```

5. Remove the process limit for the websites' users, and the limits the broker wrote for each of them:

   ```bash
   rm /etc/security/limits.d/90-sifruno-accounts.conf
   rm -f /etc/systemd/system/user-*.slice.d/50-sifruno-limits.conf
   systemctl daemon-reload
   ```

6. Remove phpMyAdmin. First take the line `include /usr/local/lsws/conf/sifruno-phpmyadmin.conf` out of `/usr/local/lsws/conf/httpd_config.conf` if it is still there:

   ```bash
   rm -f /usr/local/lsws/conf/sifruno-phpmyadmin.conf
   rm -rf /usr/local/lsws/conf/vhosts/sifruno_phpmyadmin /usr/local/lib/sifruno/phpmyadmin /etc/sifruno/phpmyadmin
   systemctl reload lsws
   ```

7. With `--email`: stop the mail server and remove its units, programs and settings. The mail stays in `/var/lib/stalwart` and its copies in `/var/lib/stalwart-backups`; the `semanage` line is for a server with SELinux on:

   ```bash
   systemctl disable --now stalwart.service sifruno-mail-backups.timer
   rm /etc/systemd/system/stalwart.service /etc/systemd/system/sifruno-mail-backups.service /etc/systemd/system/sifruno-mail-backups.timer
   systemctl daemon-reload
   rm -f /usr/local/lib/sifruno/stalwart /usr/local/lib/sifruno/stalwart.previous* /usr/local/lib/sifruno/stalwart-backups
   rm -rf /etc/stalwart
   rm -f /etc/sifruno/mail/api.key /etc/sifruno/mail/settings.key
   semanage fcontext -d "/usr/local/lib/sifruno/stalwart(-backups)?"
   ```

   Then run the installer again without `--email`. Remove the API keys, or the broker keeps waiting for a mail server that is gone and refuses to delete an account that had email. Leave the folder `/etc/sifruno/mail` itself: by it a later run with `--email` knows the mail as its own and takes it up again, with new API keys and a self-signed certificate; domains, mailboxes and messages are as they were. Without the folder that run refuses, as it would for somebody else's mail server. Remove the folder only together with `/var/lib/stalwart`, once you do not need the mail.

8. Webmail goes with email, because its certificate is the mail server's. First take the line `include /usr/local/lsws/conf/sifruno-webmail.conf` out of `/usr/local/lsws/conf/httpd_config.conf` if it is still there. If Sifruno stays and only email goes, do that before step 7 runs the installer again, and then run `systemctl restart sifruno-broker`, so that the web server's config no longer names webmail. The address books stay in `/var/lib/sifruno-webmail`:

   ```bash
   systemctl disable --now sifruno-webmail-clean.timer
   rm /etc/systemd/system/sifruno-webmail-clean.service /etc/systemd/system/sifruno-webmail-clean.timer
   systemctl daemon-reload
   rm -f /usr/local/lsws/conf/sifruno-webmail.conf
   rm -rf /usr/local/lsws/conf/vhosts/sifruno_webmail /usr/local/lib/sifruno/webmail /etc/sifruno/webmail
   systemctl reload lsws
   ```

9. Let MariaDB listen on every address again:

   ```bash
   rm /etc/my.cnf.d/sifruno.cnf && systemctl restart mariadb
   ```

10. Put the config of OpenLiteSpeed's WebAdmin console back. A moved listener needs OpenLiteSpeed stopped and started, not restarted:

    ```bash
    cp -a /usr/local/lsws/admin/conf/admin_config.conf.bak-YYYYMMDD-HHMM /usr/local/lsws/admin/conf/admin_config.conf
    systemctl stop lsws; while pgrep -x litespeed >/dev/null; do sleep 1; done; systemctl start lsws
    ```

11. Close the ports the installer opened in firewalld, in the zone its rollback list names. Leave out any you had open before Sifruno; without `--panel-host`, leave out `--remove-port=8443/tcp`. With `--dns` or `--email` the list names their ports too. Websites and the panel then stop answering from other machines:

    ```bash
    firewall-cmd --permanent --zone=public --remove-service=http --remove-service=https --remove-port=8443/tcp
    firewall-cmd --reload
    ```

12. With `--dns`: stop PowerDNS and remove its key and repository. The zones stay in `/var/lib/pdns`; with a second name server, run `bash nameserver.sh --remove` there too. The `semanage` line is for a server with SELinux on:

    ```bash
    systemctl disable --now pdns
    rm -f /etc/sifruno/dns-transfer.key
    rm /etc/sifruno/pdns-api.key /etc/sifruno/pdns-api.hash /etc/yum.repos.d/powerdns-auth-51.repo /etc/pki/rpm-gpg/RPM-GPG-KEY-powerdns
    semanage port -d -p tcp 18053
    ```

13. With `--containers`: on each website that has an app, press **Back to PHP** first, which removes the app and its image. If nothing else uses Podman, take it off:

    ```bash
    dnf remove podman
    ```

14. With `--waf`: turn the web application firewall off on the panel's Security page first, so that no website's config reads its rules. Then remove its rules, its log and, if nothing else uses it, the module:

    ```bash
    rm -rf /etc/sifruno/waf /var/log/sifruno-waf /etc/logrotate.d/sifruno-waf
    dnf remove ols-modsecurity
    ```

    If Sifruno stays and only the firewall goes, run the installer again without `--waf` before you remove them. The same holds for `--containers`.

Packages, the `sifpanel` and `sifpma` users (with `--email` also `stalwart` and `sifwebmail`), websites and databases stay. Remove them by hand if you want them gone.

### If the installer stops

- **"REFUSED"** lines come from the checks at the start. Each says what is wrong, why it matters and what to do. Nothing was changed.
- **A unit did not start:** the installer prints the unit's last log lines. `journalctl -u sifruno-broker` and `journalctl -u sifruno` show more.
- **Run it again** after you fix the cause. Steps that are already done are skipped.

### If every website change is refused

**Websites** says "The hosting accounts wait for a check after an unfinished change, or a change made outside Sifruno, so the panel cannot show the websites." The websites themselves keep answering visitors. Look at **Needs attention** on Home first. The broker logs why:

```bash
journalctl -u sifruno-broker | grep recovery:
```

If the line reads as follows, `/home` holds something that is not a website's home, most often the home of a Linux user made with a plain `useradd`. The line, **Needs attention** and **Hosting accounts** name it, here `/home/jane`:

```text
sifruno broker: recovery: operation=read account=- user=- step="homes folder holds only the accounts' homes" error="/home/jane is no account's home"
```

1. Look for others. The broker names the first one it finds. These two commands list what is in `/home` and which homes there are websites'. A name that is only in the first list does not belong there. `.sifruno-trash` and `.sifruno-quarantine` are the broker's own: leave them alone, and do not delete them (the quarantine holds the files a malware scan moved out of websites, which can still be put back).

   ```bash
   ls -A /home
   getent passwd | grep sifruno-managed- | cut -d: -f1,6
   ```

2. Move the user's home elsewhere (`usermod -m -d /var/home/NAME NAME`, labelled as in step 1 of [Set up /home](#set-up-home)), or remove a user you do not need. Move any other file or folder out of `/home`.
3. Reload **Websites**. The broker looks again at each request, so nothing needs a restart and no website needs a repair. Only if the broker was restarted in the meantime did it not start: run `systemctl reset-failed sifruno-broker && systemctl start sifruno-broker`.

A line with `operation=conflict` means that something only root controls is not as Sifruno left it: the website's Linux user, its home folder or Sifruno's own marker file. One cause is a `/home` that was not mounted when the server started. Put it right, then restart the broker with `systemctl restart sifruno-broker`: it checks such a website again and, when everything is as recorded, manages it again. The log then says `sifruno broker: recovered: operation=conflict` with the website's Linux user. Nothing needs to be deleted or accepted by hand.

Up to 0.9.3 this could also happen to every website after a restart of the server, with nothing wrong at all: the disks had been given other device numbers. An update to a newer release ends it by itself.

Any other `recovery:` line names the account, the operation and the step that stopped. [The broker's own guide](../internal/hostaccounts/README.md) says how it recovers from an interrupted operation.

## Run from source on your own machine

These steps build the source and run a private loopback panel for development. They do not install services, create hosting accounts or configure DNS, TLS or mail. The panel builds and runs on Linux; [on Windows and macOS](#windows-and-macos) use a Linux machine inside the computer. Steps 1 to 4 and 8 were run on a fresh clone on 2026-12-26.

### Linux

1. Install Git, Node.js **24.19.0** (including npm) and Go **1.27.1**, from their official distributors. Work as a normal user, not root; hosting on a server is the installer's job, described above.
2. Clone the repository and enter its root. Every command below runs from that directory:

   ```sh
   git clone https://github.com/CodeWithJuber/sifruno.git
   cd sifruno
   ```

3. Install the locked dependencies, without their lifecycle scripts, and build the panel's pages and both programs. Go may download the module versions recorded in `go.mod` and `go.sum`; do not substitute a different set:

   ```sh
   npm ci --ignore-scripts --no-audit --no-fund
   npm --prefix web ci --ignore-scripts --no-audit --no-fund
   npm run panel:build
   mkdir -p bin
   go build -buildvcs=false -o bin/sifruno ./cmd/sifruno
   go build -buildvcs=false -o bin/panelctl ./cmd/panelctl
   ```

4. Choose a private state directory, outside the source and any folder a web server shows, and start the panel. Use the same directory for the panel and `panelctl`:

   ```sh
   panel_state="$HOME/.local/share/sifruno/local-panel"
   ./bin/sifruno --listen 127.0.0.1:8080 --sites-listen 127.0.0.1:8082 --state "$panel_state" --ui web/dist
   ```

   Keep this terminal open. Visit **http://127.0.0.1:8080**. The second listener is for app-owned static-site previews; it is not Apache/PHP hosting. Do not expose either listener publicly.

5. Create the admin account. A new panel asks for first-run setup on its first page.
   - Open the generated access key privately on this machine using a local editor and enter it. The file is `operator/access.key` inside the chosen state directory. Do not print it to the terminal, paste it into chat, commit it, include it in screenshots, or serve the state directory.
   - Choose a username and a password of at least 12 characters.
   - Add the key the panel shows to an authenticator app (Google Authenticator, Microsoft Authenticator, 1Password and others), then enter the 6-digit code it shows.

   From then on, sign in with username, password and a fresh code. The access key still signs in on this machine, for example when the phone with the authenticator app is lost; to replace a lost password or authenticator app, see **Lost the admin password or authenticator app** under [Troubleshooting](#troubleshooting-the-local-panel). A session ends after 30 minutes without use, and after 12 hours in any case; **Keep me signed in on this device** makes that 24 hours and 7 days.

6. Optional: reach the panel from another machine. Add `--https-listen 0.0.0.0:2083 --panel-host panel.example.com` (your server's name or IP; several names are comma-separated). Without `--tls-cert` and `--tls-key` the panel makes a self-signed certificate and prints its SHA-256 fingerprint; your browser warns until you use a real certificate, so compare the fingerprint before you continue. With `--acme-email` and `--accounts-socket` as well, the panel asks Let's Encrypt for a certificate for its public `--panel-host` names over HTTP-01 on port 80 (the broker started with the same `--panel-host` serves the challenge), keeps it in its state folder, renews it 30 days before it ends and serves it without a restart; an IP address keeps the self-signed one. A line in its log that starts `Panel certificate:` says what happened and, on a failure, what to do. Over HTTPS only the admin sign-in works: the access key and first-run setup stay on the server. Open the port in your firewall yourself; this guide does not change firewall rules.

7. To try static hosting without the broker, open **More > Static sites (old)**, create a website and open its files. Choose **Upload file**, select a static asset, review its relative path and confirm. Open the website preview to check the file, then use **More > Static site backups (old)** to create a native ZIP.

8. Check the panel and `panelctl` from a second terminal in the repository root, with the same state directory:

   ```sh
   panel_state="$HOME/.local/share/sifruno/local-panel"
   curl --fail http://127.0.0.1:8080/api/v1/session
   ./bin/panelctl --state "$panel_state" --panel-url http://127.0.0.1:8080 sites list
   ```

   The first answers `authenticated: false`: the panel runs and nobody is signed in. Every other API route, and `/openapi.json`, asks for a sign-in or an API token, on this machine too. `sites list` signs in with the local key without displaying it. `panelctl status` checks local compatibility; `status --require-ready` is expected to fail while compatibility obligations remain unqualified. There is no documented `/health` route.

9. Stop the panel with **Ctrl+C** in its own terminal. Its state directory holds the sites, the recovery history and the sign-ins; deleting it is not a way to upgrade.

### Windows and macOS

The panel does not build on Windows or macOS, because it uses Linux's accounts and files directly. Run the steps above inside Linux: on Windows in [WSL 2](https://learn.microsoft.com/windows/wsl/install), on macOS in a Linux virtual machine. Neither has been tried with this release.

`panelctl` builds on both, and CI checks that it does. Its `accounts`, `websites` and `whm-token` commands are in the Linux build only.

```powershell
go build -buildvcs=false -o bin/panelctl.exe ./cmd/panelctl
```

On Windows without Go installed, `.\scripts\bootstrap-tools.ps1` downloads Go 1.27.1, checks its pinned SHA-256 and keeps it inside the repository; `.\scripts\go.ps1` then takes the place of `go` in the command above.

### Hosting accounts on a development machine

Accounts and websites need the Linux account broker, which the local-panel steps above do not set up. Use [the installer](#install-on-a-fresh-almalinux-9-server) on an AlmaLinux 9 server, or the [dev VM](../scripts/devvm/README.md), which runs the same installer.

### Websites from the command line

On the server, `panelctl websites` does the everyday jobs of the Websites page, for scripts and over SSH. It talks to the running panel with the access key in the panel's state folder, so run it as root or the panel's user:

```bash
ctl="/usr/local/lib/sifruno/bin/panelctl --state /var/lib/sifpanel/state"
$ctl websites list
(umask 077; head -c 24 /dev/urandom | base64 > /root/blog.password)
$ctl websites create --domain blog.example.com --type wordpress --php 8.3 \
  --title "My blog" --admin-user owner --admin-email me@example.com \
  --password-file /root/blog.password --wait
$ctl websites create --domain app.example.com --type php --php 8.3 --wait
$ctl websites backup --domain blog.example.com --wait
$ctl websites backups --domain blog.example.com
$ctl websites restore --domain blog.example.com --backup ID --what files \
  --confirm blog.example.com --wait
$ctl websites suspend --domain blog.example.com --reason "Invoice 1042 is unpaid"
$ctl websites resume --domain blog.example.com
$ctl websites delete --domain blog.example.com --confirm blog.example.com
```

A password is never an option, because other users can read a command's arguments: it is the first and only line, 12 to 128 characters, of a file that belongs to whoever runs the command and that nobody else can read (`--password-file`, or `--database-password-file` to give a PHP website a database), or `-` with the password piped to standard input. The panel does not keep it and no command prints it, so keep it yourself. `--plan NAME` puts the website on one of your plans; `--disk MiB` sets its disk limit instead.

Without `--wait`, `create` prints a job ID for `websites job --id ID --wait`. `--wait` prints each step as it starts and as it ends, and exits 1 when the job fails (`websites job` exits 1 for a failed job without `--wait` too); it gives up after 30 minutes for a website, 2 hours 10 minutes for a backup and twice that for a restore, and Ctrl+C stops the waiting only. `list`, `create`, `job` and `backups` take `--json`.

`restore` takes an ID that `backups` lists and `--what files`, `database` or `both`. It replaces what the website has now, so it asks for the domain again with `--confirm`. The website is backed up as it is first, and nothing is restored when that fails; `--no-backup-first` leaves that backup out. `suspend` takes a website off until `resume`: visitors get an error page, its PHP and scheduled jobs stop, and nobody can sign in to its hosting account or mailboxes. `--reason` is what its customer reads. `delete` removes the website's files, database, certificate, scheduled jobs and hosting account and cannot be undone, so it needs `--confirm` too; its backups on the backup storage stay, and a website with email is refused until its email is turned off in the panel. A DNS zone hosted here is turned off first as well. A delete that stopped half way goes on when you run it again; if the domain has a new website by then, the command deletes neither and lists both, and `--id` says which one goes.

### Customers from the command line

`panelctl customers` does the same for the Customers page: who signs in, and to which websites.

```bash
$ctl customers list
$ctl customers add --username anna --website blog.example.com \
  --name "Anna Example" --email anna@example.com
$ctl customers websites --username anna --add app.example.com --remove blog.example.com
$ctl customers edit --username anna --email office@example.com
$ctl customers link --username anna
$ctl customers off --username anna
$ctl customers on --username anna
$ctl customers delete --username anna --confirm anna
```

`add` prints a setup link. Send it to the customer in a private message: whoever opens it first gets the login. It works once and for 24 hours, and there they choose a password and connect an authenticator app. `link` makes a new one. For a customer who signs in already that resets the sign-in: the old password, authenticator app and passkeys stop working at once, so it asks for the username again with `--confirm`. `off` signs the customer and the people they added out and keeps them out until `on`; their websites go on, and the customers of a reseller are not changed. `delete` removes the login, and those of the people the customer added; the websites stay. `list`, `add` and `link` take `--json`, and for the last two that holds the link too. Adding a person to a customer and making a customer a reseller are done in the panel.

### The WHM-compatible API

The panel answers part of cPanel's WHM API 1, for a script that was written for WHM. For WHMCS and FOSSBilling use [the modules](../integrations) instead: they sign in with a token made in the panel under **Security › API tokens** and know its websites and plans.

- **Where.** On the server itself only, at `http://127.0.0.1:8080/json-api/FUNCTION?api.version=1`. On port 8443 the address answers 404.
- **Signing in.** With the header `Authorization: whm USER:TOKEN`. An access hash or a password does not work. Without a valid token the answer is 403. Make a token as root:

  ```bash
  ctl="/usr/local/lib/sifruno/bin/panelctl --state /var/lib/sifpanel/state"
  $ctl whm-token create --user root --name billing
  $ctl whm-token list
  $ctl whm-token revoke --name billing
  ```

  The token is shown once. `create` and `revoke` count at the next request; nothing needs a restart. If the panel cannot read its list of tokens it accepts none, and `journalctl -u sifruno` says so: any `whm-token` command run as root, such as `list`, puts the list right.
- **Accounts:** `listaccts`, `createacct`, `suspendacct`, `unsuspendacct`, `removeacct`, `changepackage`, `create_user_session`.
- **Packages:** `listpkgs`, `getpkginfo`, `addpkg`, `killpkg`. These are a list of the API's own, not the panel's plans. The disk limit is `quota`; `maxdisk` is refused.
- **Tokens:** `api_token_create`, `api_token_list`, `api_token_revoke`. The name goes in `token_name`.
- **The server:** `version`, `gethostname`, `loadavg`, `listips`, `servicestatus`, `showbw`.
- **Databases, DNS, certificates, backups:** `current_mysql_version`, `list_mysql_databases_and_users`, `set_mysql_password`, `rename_mysql_user`, `listzones`, `dumpzone`, `adddns`, `killdns`, `resetzone`, `getzonerecord`, `addzonerecord`, `removezonerecord`, `installssl`, `listcrts`, `fetchsslinfo`, `start_autossl_check_for_one_user`, `backup_user_list`. The DNS and certificate functions keep files of their own. They do not change the zones, mailboxes and certificates that the panel's pages show.

A request that failed can still have the status 200: look at `metadata.result`, which is 1 for success and 0 for a failure, and read the cause in `metadata.reason`. Any other function answers that it is unknown. Nothing is added to this API any more; it gets fixes only.

### Troubleshooting the local panel

- **UI or modules missing:** run both `npm ci` commands, then `npm run panel:build`. `--ui web/dist` is relative to the process working directory; start from the repository root.
- **Port already in use:** stop your own earlier panel, or choose unused loopback ports with `--listen` and `--sites-listen`. Use the same panel URL for CLI requests. Do not change firewall rules to make this guide work.
- **State appears empty or sign-in differs:** confirm the panel and CLI use the same absolute state directory. Do not replace an existing access key or delete state as a quick fix.
- **Lost the admin password or authenticator app:** another admin can reset your sign-in under **Security › Admins**. If there is none, sign in to the server over SSH as root and, with the panel running, reset that one admin. To set up the admin again:

  ```bash
  /usr/local/lib/sifruno/bin/panelctl --state /var/lib/sifpanel/state admin reset --username NAME
  ```

  `NAME` is the admin's username; a wrong one is answered with the names the panel has. The old password, authenticator app and passkeys stop working at once and that admin is signed out everywhere. Admins who can sign in, customers and API tokens are not touched. If other admins were still waiting to set up, their setup links stop working too: make new ones under **Security › Admins**. The command prints a setup link once: open it, choose a new password and connect an authenticator app. The link works once and for 24 hours; run the command again for a new one. With `--panel-host` the link is an `https://` address that works from your computer; without it, forward the port first (`ssh -L 8080:127.0.0.1:8080 root@SERVER`) and open the printed address. The access key still signs in on the server meanwhile. The reset is listed in **Activity**. The command works only as root or the panel's own user, over the server's own address. Open the link before [going back to an older release](#go-back-to-the-previous-release): while a reset is pending, a release without this command does not start. In a source checkout, run `go run ./cmd/panelctl --state YOUR_STATE_DIRECTORY admin reset --username NAME`.

  A release without this command has one way only: stop the panel, move `operator/admins.json` out of the state directory, start the panel and do first-run setup again. Keep the moved file until the new admin works.
- **"Too many sign-in attempts":** each account allows five tries, then one more per minute. Wait a minute; the access key is not affected.
- **Accounts unavailable:** the local-panel steps do not set up the account broker. Use the installer on an AlmaLinux 9 server, or the dev VM.
- **Build fails:** verify tool versions and run from the repository root. Source builds and runtime qualification are separate; no prebuilt release asset is promised here.
