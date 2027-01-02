#!/usr/bin/env bash
# Sifruno's installer for a fresh AlmaLinux 9 server (x86_64). Run it as root
# from the extracted release, where it sits next to bin/, ui/ and SHA256SUMS:
#
#   ./install.sh [--panel-host NAME] [--acme-email ADDR] [--dns] [--no-start] [--no-firewall] [--protect-signins] [--dry-run]
#
# It checks the server first and changes nothing when a check fails. Running
# it again keeps a recovery copy of the installed release. It never changes the
# SELinux mode. When firewalld runs, it opens the web ports in it
# (--no-firewall leaves firewalld alone); it installs and starts a firewall
# only with --protect-signins, which also turns sign-in blocking on. The dev VM's provisioning (scripts/devvm/provision.sh) runs this
# same file.
set -euo pipefail
umask 022

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

readonly PREFIX=/usr/local/lib/sifruno
readonly BIN_DIR="$PREFIX/bin"
readonly UI_DIR="$PREFIX/ui"
# sifruno-files is the file manager's helper: the broker runs it as a site's
# own user and checks it before each run (root's, 0755, one link, in these
# root-owned folders). sifruno-mailcopy adds the old mail of a mailbox that
# was moved here: the broker starts it in a unit of its own, as a user that
# exists only while it runs. sifruno-update and get.sh update the server from
# the panel: the broker's update operation starts sifruno-update, which runs
# this release's get.sh for the release the panel's admin chose. The broker
# checks each of these the same way before it starts it.
readonly PROGRAMS=(sifruno hostbroker hostsetup panelctl sifruno-files sifruno-mailcopy sifruno-update sifruno-rollback sifruno-uninstall get.sh nameserver.sh)
readonly BROKER_STATE=/var/lib/sifruno-broker
# The options this run was given, which an update from the panel passes to
# the next release's install.sh, and sifruno-update's status and log.
readonly INSTALL_OPTIONS=/etc/sifruno/install-options
readonly UPDATE_STATE=/var/lib/sifruno-update
readonly BROKER_SOCKET=/run/sifruno-broker/control.sock
readonly HOMES=/home
readonly PANEL_USER=sifpanel
readonly PANEL_HOME=/var/lib/sifpanel
readonly PANEL_STATE="$PANEL_HOME/state"
readonly DB_ADMIN_CNF="$PANEL_HOME/db-admin.cnf"
readonly ACME_DIR=/var/lib/sifruno-acme
# Each live site's LSCache store, CACHE_DIR/sifruno-u<id> (olsweb.CacheRoot).
readonly CACHE_DIR=/var/lib/sifruno-lscache
readonly PANEL_LISTEN=127.0.0.1:8080
readonly PANEL_HTTPS_LISTEN=0.0.0.0:8443
# phpMyAdmin's own origin: the panel's host names and certificate on the
# next port, so a phpMyAdmin page can never act on the panel's API.
readonly PMA_HTTPS_LISTEN=0.0.0.0:8444
readonly LSWS=/usr/local/lsws
readonly OLS_CONF="$LSWS/conf/httpd_config.conf"
# OpenLiteSpeed's WebAdmin console. Sifruno writes OpenLiteSpeed's config
# itself, so the console listens on loopback only.
readonly OLS_ADMIN_CONF="$LSWS/admin/conf/admin_config.conf"
# MariaDB listens on loopback only. The installer owns this drop-in; its
# name sorts after the package's mariadb-server.cnf, so it is read later.
readonly MARIADB_DROPIN=/etc/my.cnf.d/sifruno.cnf
readonly NSSWITCH=/etc/nsswitch.conf
readonly SSHD_CONFIG=/etc/ssh/sshd_config
readonly SSHD_INCLUDE='Include /etc/ssh/sshd_config.d/*.conf'
readonly SSHD_DROPIN=/etc/ssh/sshd_config.d/40-sifruno.conf
readonly BROKER_UNIT=sifruno-broker.service
readonly PANEL_UNIT=sifruno.service
readonly UNIT_DIR=/etc/systemd/system
readonly LIMITS_FILE=/etc/security/limits.d/90-sifruno-accounts.conf
# git-core and openssh-clients: a website's "Deploy from Git" runs both.
readonly PACKAGES=(openlitespeed
  lsphp83 lsphp83-common lsphp83-mysqlnd lsphp83-gd lsphp83-mbstring lsphp83-xml
  lsphp83-opcache lsphp83-intl lsphp83-zip lsphp83-process lsphp83-bcmath lsphp83-pdo
  mariadb-server git-core openssh-clients rsync tar unzip bzip2 policycoreutils-python-utils xfsprogs quota
  cronie httpd httpd-tools)
# --containers: rootless Podman for a website's app in a container, and
# util-linux's nsenter and unshare, which the broker's units use with it.
readonly CONTAINER_PACKAGES=(podman util-linux-core)
# --waf: the web application firewall. OpenLiteSpeed's ModSecurity module
# (libmodsecurity 3) from the LiteSpeed repository, and the OWASP Core Rule
# Set with its WordPress exclusion plugin, each download checked against the
# sha256 pinned here. To move to a new version:
#   curl -fsSLO https://github.com/coreruleset/coreruleset/releases/download/v4.32.0/coreruleset-4.32.0-minimal.tar.gz
#   curl -fsSL -o wordpress-rule-exclusions-plugin-1.2.0.tar.gz \
#     https://github.com/coreruleset/wordpress-rule-exclusions-plugin/archive/refs/tags/v1.2.0.tar.gz
#   sha256sum coreruleset-4.32.0-minimal.tar.gz wordpress-rule-exclusions-plugin-1.2.0.tar.gz
# The plugin publishes no release file of its own, so its tag's archive is
# pinned. waf/sifruno-waf.conf names both folders, with their versions.
# Each run also checks the installed folders against the *_TREE_SHA256 of
# what the archives unpack to (crs-setup.conf made from its .example), and
# puts the pinned rules back when they differ; waf_tree_sha256 makes it:
#   tar -xzf coreruleset-4.32.0-minimal.tar.gz && cd coreruleset-4.32.0 &&
#   cp crs-setup.conf.example crs-setup.conf &&
#   find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum
readonly WAF_PACKAGE=ols-modsecurity
readonly WAF_MODULE=/usr/local/lsws/modules/mod_security.so
readonly WAF_DIR=/etc/sifruno/waf
readonly WAF_LOG_DIR=/var/log/sifruno-waf
readonly WAF_LOGROTATE=/etc/logrotate.d/sifruno-waf
readonly WAF_CRS_VERSION=4.32.0
readonly WAF_CRS_SHA256=becbc0aee4c02ef34916127292805b6cc0fcb3f6335dbf1cfa82dbf8e0576f9c
readonly WAF_WP_VERSION=1.2.0
readonly WAF_WP_SHA256=8a1fc80dcf6030b13f856dcaa72dcac898b4375fe5a41689ed96d6e895929439
readonly WAF_CRS_TREE_SHA256=66f3a9db4518a215e6c6f0d64d55dc279aaa9c67379e7f4212c3eea1805912b4
readonly WAF_WP_TREE_SHA256=df4857444a1c5b623a32a7a6bd609647ab1984ccc625bdf0e42571393046eaa4
# The broker runs this file only while its bytes match the sha512 pinned in
# internal/hostaccounts/wordpress_linux.go (WP-CLI 3.0.1's published one).
readonly WPCLI_VERSION=3.0.1
# restic for website backups. The download is checked against the sha256 in
# the release's SHA256SUMS; the decompressed binary against the one pinned in
# internal/hostaccounts/backup.go, which the broker checks before every run.
readonly RESTIC_VERSION=0.20.0
readonly RESTIC_BZ2_SHA256=0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7
readonly RESTIC_SHA256=c109579d3a1a4d26094bef5400ac5645fceb1043414c05f51b8fb48272001c72
readonly WPCLI_SHA512=1483f4d6e463633adf961044b8dee3d231e74a5b44351cc37705ae42d48314262bd8f026218347211fab8b515d270f678d9665b97359de90c050403c70b6b66d
# phpMyAdmin for the panel's one-click sign-in. 5.2.3 is the release of
# 2025-10-08 and fixes every advisory up to PMASA-2025-3. The pins below are
# the trust root, as for restic and WP-CLI: the installer checks the
# download against PMA_TARBALL_SHA256 and the unpacked tree, without setup/
# and examples/, against PMA_TREE_SHA256 (pma_tree_sha256). It runs no gpg.
#
# The pins were made on 2026-11-24 from a tarball whose OpenPGP signature
# was verified then. The signer is Isaac Bennetch, phpMyAdmin's release
# manager, primary key fingerprint 3D06A59ECE730EB71B511C17CE752F178259BD92.
# To check the pins again, in an empty folder:
#   base=https://files.phpmyadmin.net/phpMyAdmin/5.2.3/phpMyAdmin-5.2.3-english.tar.gz
#   curl -fsSLO "$base" && curl -fsSLO "$base.asc" && curl -fsSLO "$base.sha256"
#   curl -fsSL -o phpmyadmin.keyring https://files.phpmyadmin.net/phpmyadmin.keyring
#   gpg --import phpmyadmin.keyring
#   gpg --verify phpMyAdmin-5.2.3-english.tar.gz.asc phpMyAdmin-5.2.3-english.tar.gz
#     (expect "Good signature from Isaac Bennetch" and the fingerprint above)
#   sha256sum phpMyAdmin-5.2.3-english.tar.gz; cat phpMyAdmin-5.2.3-english.tar.gz.sha256
#     (both must equal PMA_TARBALL_SHA256)
#   mkdir tree && tar -xzf phpMyAdmin-5.2.3-english.tar.gz -C tree --strip-components=1 --no-same-owner --no-same-permissions
#   rm -rf tree/setup tree/examples
#   (cd tree && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum)
#     (must equal PMA_TREE_SHA256)
readonly PMA_VERSION=5.2.3
readonly PMA_TARBALL_SHA256=03de2640bb25c9a6f96bc94eae316080b5fd5bd58d769e1318ba9dd94c83364c
readonly PMA_TREE_SHA256=dd0f2c288f080c4bdd1468e178f6f5f49ee8227187bd017d7a4f2459444fcdb8
readonly PMA_DIR="$PREFIX/phpmyadmin"
readonly PMA_USER=sifpma
readonly PMA_STATE=/var/lib/sifruno-phpmyadmin
readonly PMA_ETC=/etc/sifruno/phpmyadmin
readonly PMA_LISTEN=127.0.0.1:8090
readonly PMA_VHOST=sifruno_phpmyadmin
readonly PMA_OLS_CONF="$LSWS/conf/sifruno-phpmyadmin.conf"
readonly PMA_VHCONF_DIR="$LSWS/conf/vhosts/$PMA_VHOST"
readonly PMA_LOG_DIR="$LSWS/logs/$PMA_VHOST"
# Webmail, with --email: Roundcube at the mail server's own name. The pins
# are the trust root, as phpMyAdmin's: of the download, and of the unpacked
# tree without what webmail_files leaves out (webmail_tree_sha256).
#
# They were made on 2026-12-26 from a tarball with a good OpenPGP signature
# of "Roundcube Developers <devs@roundcube.net>", primary key fingerprint
# F3E4C04BB3DB5D4215C45F7F5AB2BAA141C4F7D5. To check them again, in an empty
# folder:
#   base=https://github.com/roundcube/roundcubemail/releases/download/1.7.7/roundcubemail-1.7.7-complete.tar.gz
#   curl -fsSLO "$base" && curl -fsSLO "$base.asc"
#   curl -fsSL https://roundcube.net/download/pubkey.asc | gpg --import
#   gpg --verify roundcubemail-1.7.7-complete.tar.gz.asc roundcubemail-1.7.7-complete.tar.gz
#     (expect a good signature and the fingerprint above)
#   sha256sum roundcubemail-1.7.7-complete.tar.gz
#     (must equal WEBMAIL_TARBALL_SHA256)
#   mkdir tree && tar -xzf roundcubemail-1.7.7-complete.tar.gz -C tree --strip-components=1 --no-same-owner --no-same-permissions
#   rm -rf tree/installer tree/public_html/installer.php
#   (cd tree/plugins && ls | grep -vxE 'archive|filesystem_attachments|jqueryui|markasjunk|zipdownload' | xargs rm -rf)
#   (cd tree && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum)
#     (must equal WEBMAIL_TREE_SHA256)
readonly WEBMAIL_VERSION=1.7.7
readonly WEBMAIL_TARBALL_SHA256=cc9358a27cda7b3e62c4b6758897bc0f132fe58420d02b2e842be7e10a1dd3fb
readonly WEBMAIL_TREE_SHA256=1505f5a3d3718ed0440b7dca8f3c08b633a350420a6b925968537e51199aa661
# The plugins that work without more setup; Roundcube itself needs
# filesystem_attachments and jqueryui.
readonly WEBMAIL_PLUGINS=(archive filesystem_attachments jqueryui markasjunk zipdownload)
# Sifruno's own files in the release's webmail folder (webmail_own_files).
readonly WEBMAIL_OWN_FILES=(config.inc.php forget.php database.php
  sifruno_signin/sifruno_signin.php sifruno_signin/attempts.php sifruno_signin/localization/en_US.inc)
readonly WEBMAIL_DIR="$PREFIX/webmail"
readonly WEBMAIL_USER=sifwebmail
readonly WEBMAIL_STATE=/var/lib/sifruno-webmail
# The mail host's name, Roundcube's secret, and the mail server's public
# certificate, mail-cert.pem, which the broker writes.
readonly WEBMAIL_ETC=/etc/sifruno/webmail
# While this is there, webmail's pages say that it is being updated.
readonly WEBMAIL_PAUSED="$WEBMAIL_ETC/paused"
readonly WEBMAIL_VHOST=sifruno_webmail
readonly WEBMAIL_OLS_CONF="$LSWS/conf/sifruno-webmail.conf"
readonly WEBMAIL_VHCONF_DIR="$LSWS/conf/vhosts/$WEBMAIL_VHOST"
readonly WEBMAIL_LOG_DIR="$LSWS/logs/$WEBMAIL_VHOST"
readonly WEBMAIL_CLEAN_UNIT=sifruno-webmail-clean
readonly WEBMAIL_PHP="$LSWS/lsphp83/bin/php"
# systemd makes it for the panel (RuntimeDirectory); phpMyAdmin's sign-in
# script redeems its codes on the socket inside.
readonly PANEL_RUN=/run/sifruno-panel
# firewalld's own client, run by this path with fixed arguments, and only
# while firewalld runs.
readonly FIREWALL_CMD=/usr/bin/firewall-cmd
# With --protect-signins: firewalld and fail2ban (EPEL's fail2ban-server and
# its firewalld action, without the fail2ban package, which pulls in
# sendmail), firewalld's offline client to open ports before it starts, and
# sshd to read the ports SSH listens on.
readonly FIREWALL_OFFLINE_CMD=/usr/bin/firewall-offline-cmd
readonly SSHD_BIN=/usr/sbin/sshd
readonly SS_BIN=/usr/sbin/ss
readonly PROTECT_PACKAGES=(firewalld fail2ban-server fail2ban-firewalld)
# With --dns: PowerDNS Authoritative 5.1 from PowerDNS's own repository
# (EL9 has no PowerDNS of its own), its zones in LMDB, and its HTTP API on
# loopback only. The API key goes to root's 0600 file for the broker, and
# PowerDNS's config holds only its scrypt hash.
readonly PDNS_REPO=/etc/yum.repos.d/powerdns-auth-51.repo
readonly PDNS_GPG_KEY=/etc/pki/rpm-gpg/RPM-GPG-KEY-powerdns
readonly PDNS_PACKAGES=(pdns pdns-backend-lmdb)
readonly PDNS_CONF=/etc/pdns/pdns.conf
readonly PDNS_API_LISTEN=127.0.0.1:18053
readonly PDNS_KEY=/etc/sifruno/pdns-api.key
readonly PDNS_KEY_HASH=/etc/sifruno/pdns-api.hash
# With --dns-second: the key (TSIG) a second name server copies the zones
# with, made once. The broker and nameserver.sh use the same key name.
readonly DNS_TRANSFER_KEY=/etc/sifruno/dns-transfer.key
readonly DNS_TRANSFER_KEY_NAME=sifruno-transfer
# With --email: the Stalwart mail server as a service of its own. The two
# sums are of the release's tarball, checked before it is unpacked, and of
# the program in it, which says whether the installed one is this one.
readonly STALWART_VERSION=1.4.0
readonly STALWART_X86_64_SHA256=e58c4731a9825bb2e0d0a63108c055cc809d8130558592602ff8068750027f52
readonly STALWART_X86_64_PROGRAM_SHA256=0a4c9c71c1eea1a8c0974c791f7b172be897faee595c7f329b0318c80b862858
readonly STALWART_AARCH64_SHA256=d8d558b280e809d80ceffa411dd0fa5317c6b26da389fdd42c9f82202b1b7ceb
readonly STALWART_AARCH64_PROGRAM_SHA256=de8519b8be7799f851224619319fc9991e109fd3d10067ab9dcaf6bdff7bea8e
# The spam filter's rules. Stalwart would fetch the newest ones from GitHub
# by itself; it gets this checked file instead (stalwart-setup.py).
readonly STALWART_RULES_VERSION=3.0.8
readonly STALWART_RULES_SHA256=32d1f4da4851ad312fd47c803a0735094d664aa6ab240eca3e748d182f8f1735
readonly STALWART_USER=stalwart
readonly STALWART_BIN="$PREFIX/stalwart"
readonly STALWART_BACKUPS_BIN="$PREFIX/stalwart-backups"
readonly STALWART_ETC=/etc/stalwart
readonly STALWART_TLS="$STALWART_ETC/tls"
readonly STALWART_RULES="$STALWART_ETC/spam-filter-rules-$STALWART_RULES_VERSION.json.gz"
readonly STALWART_DATA=/var/lib/stalwart
readonly STALWART_BACKUPS=/var/lib/stalwart-backups
readonly STALWART_UNIT=stalwart.service
readonly STALWART_BACKUPS_UNIT=sifruno-mail-backups
# Stalwart's management port, for the broker only: it asks for the client
# certificate in MAIL_ETC, and the API key there.
readonly STALWART_API_LISTEN=127.0.0.1:18054
readonly MAIL_ETC=/etc/sifruno/mail
readonly MAIL_PORTS=(25 465 587 993)
# Where the certificates are made: memory, not disk.
readonly STALWART_WORK=/run/sifruno-mail
# An update to a newer Stalwart: the program and the mail as they were
# before it, and a file that is there while the update is not finished.
readonly STALWART_OLD_BIN="$STALWART_BIN.previous"
readonly STALWART_OLD_DATA="$STALWART_DATA.before-upgrade"
readonly STALWART_UPGRADING="$STALWART_BIN.upgrading"
# Stalwart holds about 180 MB when idle and may use half of the memory
# (stalwart_unit). A server sold with 2 GB shows a little less.
readonly MAIL_MIN_RAM_MIB=1700
readonly MAIL_MIN_FREE_MIB=512
STAMP="$(date +%Y%m%d-%H%M)"
readonly STAMP

PANEL_HOST=""
ACME_EMAIL=""
PUBLIC_IP=""
PUBLIC_IP_FROM=""
START=yes
DRY_RUN=no
REFUSALS=0
PLAN_STEP=0
CHANGES=()
RESTART_NEEDED=no
PANEL_WAITS=no # whether step_start stopped the panel and has yet to start it
UNITS_WRITTEN=no
NSS_BACKUP=""
SSHD_BACKUP=""
SSHD_CHANGE=unchanged
SSH_ADMIN=""
OLS_BACKUP=""
OLS_ADMIN_BACKUP=""
MARIADB_BACKUP=""
MARIADB_CHANGE=unchanged
FIREWALL=yes
PROTECT_SIGNINS=no
DNS=no
DNS_NS1=""
DNS_NS2=""
DNS_SECOND=""
# The second name server an earlier run recorded, when this run has none.
DNS_SECOND_WAS=""
PDNS_BACKUP=""
PDNS_CHANGE=unchanged
PDNS_RESTART=no
CONTAINERS=no
WAF=no
EMAIL=no
MAIL_HOST=""
STALWART_CHANGE=unchanged
STALWART_RESTART=no
# firewalld as the installer found it: on (it runs), off (it does not) or
# skipped (--no-firewall); and the zone it opened the ports in.
FIREWALL_STATE=""
FIREWALL_ZONE=""
FIREWALL_CHANGE=unchanged

usage() {
  cat <<'USAGE'
usage: install.sh [--panel-host NAME] [--acme-email ADDR] [--public-ip ADDR] [--dns [--dns-ns1 NAME --dns-ns2 NAME [--dns-second ADDR]]] [--email --mail-host NAME] [--containers] [--waf] [--no-start] [--no-firewall] [--protect-signins] [--dry-run]
  --panel-host NAME   also serve the panel over HTTPS on 0.0.0.0:8443 for this
                      host name or IP (several: comma-separated), and
                      phpMyAdmin on 0.0.0.0:8444. Without it the panel
                      answers on 127.0.0.1:8080 only, without phpMyAdmin.
  --acme-email ADDR   contact address for Let's Encrypt. It turns on website
                      certificates and accepts the certificate authority's
                      terms of service.
  --public-ip ADDR    this server's public IPv4 address. DNS records the panel
                      writes point at it, and a moved website can be marked
                      ready for cutover only once the panel knows it.
                      Websites are served over IPv4 only, so an IPv6 address
                      is refused. Without it the installer uses the address
                      of the default route when that address is public,
                      leaves it unset behind NAT, and stops when the server
                      has no IPv4 address on its default route.
  --dns               also host DNS zones on this server: PowerDNS
                      Authoritative 5.1 from PowerDNS's repository, its
                      API on 127.0.0.1 only, and with firewalld running,
                      DNS (port 53) opened in its default zone. It stops
                      when another program already holds port 53.
  --dns-ns1 NAME      with --dns, the two name servers the zones name, such
  --dns-ns2 NAME      as ns1.example.com and ns2.example.com: give both, and
                      point both names at this server. Without them the
                      panel hosts no zone until both are given.
  --dns-second ADDR   with --dns and both names: the public IPv4 address of a
                      second server that answers for the zones too, at the
                      name of --dns-ns2. It gets every zone by itself after
                      nameserver.sh (in this release) has run there.
  --email             also host email on this server: the Stalwart mail
                      server on ports 25, 465, 587 and 993, its management
                      port on 127.0.0.1 only, and with firewalld running,
                      the four ports opened in its default zone. It needs
                      --mail-host and 2 GB of memory, and stops when another
                      mail server holds one of the ports. Webmail (Roundcube)
                      comes with it, at https:// and the mail host.
  --mail-host NAME    with --email, the mail server's own host name, such as
                      mail.example.com: what other mail servers and mail
                      apps connect to. Point it at this server, and have
                      your provider set the address's reverse name to it.
                      With one of the --panel-host names there is no webmail.
  --containers        also let an admin run an app in a container on a
                      website, such as one in Node, Python or Go: Podman
                      from AlmaLinux's own repository. It runs as the
                      website's user, never as root, and nothing of it runs
                      until an app is set up on a website's page.
  --waf               also install the web application firewall:
                      OpenLiteSpeed's ModSecurity module and the OWASP Core
                      Rule Set (paranoia level 1) with its WordPress
                      exclusions. It stays off until an admin turns it on
                      on the panel's Security page, in Detect only or Block.
  --no-start          install everything, but do not enable or start the two
                      Sifruno units.
  --no-firewall       leave firewalld as it is. Without it, when firewalld
                      runs, the installer opens http and https (TCP 80 and
                      443) in its default zone, and with --panel-host the
                      panel's port 8443, for good, then reloads firewalld.
  --protect-signins   block an address for an hour after 5 failed sign-ins to
                      SSH or the panel within 10 minutes. Installs firewalld
                      and fail2ban, opens the ports above and the ports SSH
                      listens on, starts firewalld if it does not run, and
                      the Panel helper turns sign-in blocking on at its
                      first start. Not with --no-firewall. It is not
                      recorded for updates: an update never turns it on.
  --dry-run           check the server and print the plan; change nothing.
USAGE
}

log() { printf '== %s %s\n' "$(date -u +%FT%TZ)" "$*"; }

# An error says what happened, why, and what to do next.
die() { # die WHAT WHY TODO
  printf '\ninstall.sh: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
  exit 1
}

refuse() { # refuse WHAT WHY TODO
  REFUSALS=$((REFUSALS + 1))
  printf 'REFUSED: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
}

warn() { # warn WHAT WHY TODO: something to know; the install goes on
  printf 'WARNING: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
}

changed() { CHANGES+=("$1"); }

step() { # step DESCRIPTION FUNCTION
  PLAN_STEP=$((PLAN_STEP + 1))
  if [ "$DRY_RUN" = yes ]; then
    printf '  %2d. %s\n' "$PLAN_STEP" "$1"
    return 0
  fi
  log "$1"
  "$2"
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --panel-host)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        PANEL_HOST="$2"
        shift 2
        ;;
      --acme-email)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        ACME_EMAIL="$2"
        shift 2
        ;;
      --public-ip)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        PUBLIC_IP="$2"
        PUBLIC_IP_FROM=option
        shift 2
        ;;
      --no-start) START=no; shift ;;
      --no-firewall) FIREWALL=no; shift ;;
      --protect-signins) PROTECT_SIGNINS=yes; shift ;;
      --dns) DNS=yes; shift ;;
      --dns-ns1 | --dns-ns2)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        # An empty value (an unset variable, say) would silently leave
        # the server without its own name servers, and the panel hosts no zone.
        [ -n "$2" ] || die "$1 was given with no name." \
          "It names one of the two name servers of the DNS zones this server hosts; without both, the panel hosts no zone." \
          "Give both names, such as --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com, or leave both options out."
        if [ "$1" = --dns-ns1 ]; then DNS_NS1="$2"; else DNS_NS2="$2"; fi
        shift 2
        ;;
      --dns-second)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        [ -n "$2" ] || die "--dns-second was given with no address." \
          "It is the public IPv4 address of the second name server." \
          "Give it, such as --dns-second 198.51.100.20, or leave --dns-second out."
        DNS_SECOND="$2"
        shift 2
        ;;
      --containers) CONTAINERS=yes; shift ;;
      --waf) WAF=yes; shift ;;
      --email) EMAIL=yes; shift ;;
      --mail-host)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        [ -n "$2" ] || die "--mail-host was given with no name." \
          "It is the mail server's own host name, which other mail servers and mail apps connect to." \
          "Give it, such as --email --mail-host mail.example.com, or leave --email and --mail-host out."
        MAIL_HOST="$2"
        shift 2
        ;;
      --dry-run) DRY_RUN=yes; shift ;;
      -h | --help) usage; exit 0 ;;
      *) usage >&2; exit 2 ;;
    esac
  done
  if [ "$PROTECT_SIGNINS" = yes ] && [ "$FIREWALL" = no ]; then
    die "--protect-signins and --no-firewall were both given." \
      "Sign-in blocking works through firewalld, which --no-firewall tells the installer to leave alone." \
      "Leave out one of them: --protect-signins to install and start firewalld and block repeated failed sign-ins, or --no-firewall to keep your own firewall."
  fi
  # Both values go into a unit file, so they admit only the characters a
  # host name, an IP address or an email address needs.
  if [ -n "$PANEL_HOST" ] && ! [[ "$PANEL_HOST" =~ ^[A-Za-z0-9]([A-Za-z0-9.:-]*[A-Za-z0-9])?(,[A-Za-z0-9]([A-Za-z0-9.:-]*[A-Za-z0-9])?)*$ ]]; then
    die "--panel-host is not a host name or IP address: $PANEL_HOST" \
      "The value becomes the panel's --panel-host option in its systemd unit." \
      "Give a name such as panel.example.com or an IP address; separate several with commas."
  fi
  if [ -n "$ACME_EMAIL" ] && ! [[ "$ACME_EMAIL" =~ ^[A-Za-z0-9._+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$ ]]; then
    die "--acme-email is not an email address: $ACME_EMAIL" \
      "It becomes the contact address of the panel's Let's Encrypt account, so it must be one plain address." \
      "Type an address you read, at a domain you own, such as the one you use for your business. Put nothing else in it."
  fi
  # --public-ip is this server's public IPv4 address: websites are served
  # over IPv4 only (preflight_public_ip says why). An empty one would be
  # recorded in install-options, which sifruno-update refuses. An update
  # from the panel runs this with the --public-ip recorded at the last
  # install, so on a server installed with an IPv6 one it stops here, before
  # anything changes, and the words say how to record an IPv4 one.
  if [ "$PUBLIC_IP_FROM" = option ] && [ -z "$PUBLIC_IP" ]; then
    die "--public-ip was given with no address." \
      "It is the public IPv4 address that DNS records and a moved website's cutover point at, and the installer records it for updates from the panel, which refuse an empty one." \
      "Run this again with --public-ip and this server's public IPv4 address, such as --public-ip 203.0.113.10, or leave --public-ip out to use the address of the default route."
  fi
  if [[ "$PUBLIC_IP" == *:* && "$PUBLIC_IP" =~ ^[0-9A-Fa-f:.]+$ ]]; then
    die "--public-ip is an IPv6 address: $PUBLIC_IP" \
      "Sifruno serves websites over IPv4 only, so DNS records must point at this server's public IPv4 address. An update from the panel passes the --public-ip recorded at the last install, so on a server installed with an IPv6 address it stops here too, before it changes anything." \
      "Run the installer once from the command line, as root, with --public-ip and this server's public IPv4 address, such as --public-ip 203.0.113.10, and the other options you use (an update's command and options are in docs/installation.md, \"Update Sifruno\"). That run records the address, so updates from the panel use it from then on. If the server has no IPv4 address, ask your provider for one first."
  fi
  if [ -n "$PUBLIC_IP" ] && ! public_ip_literal "$PUBLIC_IP"; then
    die "--public-ip is not a public IPv4 address: $PUBLIC_IP" \
      "It becomes the panel's --dns-ip option: the address DNS records point at when a moved website is ready for cutover, so a loopback, private or unspecified address would send visitors nowhere." \
      "Give this server's public IPv4 address, such as --public-ip 203.0.113.10."
  fi
  check_dns_nameservers
  check_mail_host
  recall_dns_second "$INSTALL_OPTIONS" "$PDNS_CONF"
  check_dns_second
  local refused
  refused="$(acme_email_refused)"
  if [ -n "$refused" ]; then
    die "--acme-email is at a domain Let's Encrypt refuses: $ACME_EMAIL" \
      "$refused. Let's Encrypt refuses such a contact address when the panel registers its account, so neither the panel nor any website would get a certificate." \
      "Type an address you read, at a domain you own, such as the one you use for your business, and run the installer again."
  fi
}

# check_dns_nameservers refuses --dns-ns1 and --dns-ns2 unless both are
# given, with --dns, as two different host names the broker takes as a
# zone's name servers (validDNSHost in internal/hostaccounts/dns.go):
# lowercase labels of letters, digits and hyphens, no hyphen at either end,
# two labels or more, and a last label that is not a number. The broker
# also takes underscores, which no host name has and sifruno-update's
# read_options refuses. Each becomes a panel option in its systemd unit.
check_dns_nameservers() {
  [ -n "$DNS_NS1$DNS_NS2" ] || return 0
  if [ "$DNS" = no ]; then
    die "--dns-ns1 and --dns-ns2 were given without --dns." \
      "They name the name servers of the DNS zones this server hosts, and only --dns installs PowerDNS to host them." \
      "Run this again with --dns as well, or leave --dns-ns1 and --dns-ns2 out."
  fi
  if [ -z "$DNS_NS1" ] || [ -z "$DNS_NS2" ]; then
    die "Only one of --dns-ns1 and --dns-ns2 was given." \
      "Every zone names two name servers, and the panel takes both or neither." \
      "Give both, such as --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com."
  fi
  local ns label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
  for ns in "$DNS_NS1" "$DNS_NS2"; do
    if [ "${#ns}" -gt 253 ] || ! [[ "$ns" =~ ^$label(\.$label)+$ ]] || [[ "${ns##*.}" =~ ^[0-9]+$ ]]; then
      die "This is not a name server host name: $ns" \
        "A zone's name server is a host name of two labels or more, in lowercase, without a final dot, such as ns1.example.com." \
        "Give each name server's host name in lowercase, such as --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com."
    fi
  done
  if [ "$DNS_NS1" = "$DNS_NS2" ]; then
    die "--dns-ns1 and --dns-ns2 are the same name: $DNS_NS1" \
      "A zone names two different name servers, so resolvers have a second to ask." \
      "Give two names, such as ns1.example.com and ns2.example.com, and point both at this server."
  fi
}

# recall_dns_second keeps a second name server that the options no longer
# name. Going back to a release without the option puts back that release's
# install-options and leaves PowerDNS's config as it was, so the next update
# would turn the option off without a word. A run that takes it away has it
# in install-options; this one finds it in PowerDNS's config only.
recall_dns_second() { # recall_dns_second INSTALL_OPTIONS PDNS_CONF
  local address
  [ "$DNS" = yes ] && [ -z "$DNS_SECOND" ] && [ -n "$DNS_NS2" ] || return 0
  ! grep -q '^dns_second=' "$1" 2>/dev/null || return 0
  address="$(sed -n 's/^also-notify=//p' "$2" 2>/dev/null)" || return 0
  [ -n "$address" ] || return 0
  DNS_SECOND="$address"
  printf 'Kept the second name server %s: PowerDNS still sends it the zones, though the options did not name it (after going back to an older release). To take it away, run this again without --dns-second.\n' "$address"
}

# check_dns_second refuses --dns-second unless it is another server's public
# IPv4 address and --dns-ns2 is a name of its own: that name's address becomes
# the second server's.
check_dns_second() {
  [ -n "$DNS_SECOND" ] || return 0
  if [ "$DNS" = no ] || [ -z "$DNS_NS1" ]; then
    die "--dns-second needs --dns, --dns-ns1 and --dns-ns2." \
      "The second name server answers for this server's zones at the name of --dns-ns2." \
      "Run this again with all of them, or leave --dns-second out."
  fi
  if [[ "$DNS_SECOND" == *:* ]] || ! public_ip_literal "$DNS_SECOND"; then
    die "--dns-second is not a public IPv4 address: $DNS_SECOND" \
      "Zones are sent to it, and the name of --dns-ns2 points visitors' resolvers at it." \
      "Give the second server's public IPv4 address, such as --dns-second 198.51.100.20."
  fi
  local name
  for name in ${PANEL_HOST//,/ } $MAIL_HOST; do
    if [ "${name,,}" = "$DNS_NS2" ]; then
      die "--dns-ns2 is also this server's name: $DNS_NS2" \
        "With --dns-second, that name is the second server and points there." \
        "Give the second name server a name of its own, such as ns2.example.com."
    fi
  done
}

# check_mail_host refuses --email without --mail-host and the other way
# round, and a mail host that is not a plain host name in lowercase, as for
# the name servers above. It may be a --panel-host too. It becomes an option
# in two systemd units, Stalwart's own name and its certificate's.
check_mail_host() {
  local label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
  if [ "$EMAIL" = no ]; then
    [ -z "$MAIL_HOST" ] || die "--mail-host was given without --email." \
      "It names the mail server, and only --email installs one." \
      "Run this again with --email as well, or leave --mail-host out."
    return 0
  fi
  [ -n "$MAIL_HOST" ] || die "--email was given without --mail-host." \
    "The mail server needs a host name of its own, which other mail servers and mail apps connect to." \
    "Run this again with both, such as --email --mail-host mail.example.com."
  if [ "${#MAIL_HOST}" -gt 253 ] || ! [[ "$MAIL_HOST" =~ ^$label(\.$label)+$ ]] ||
    [[ "${MAIL_HOST##*.}" =~ ^[0-9]+$ ]] || [[ "$MAIL_HOST" = *.sifruno.internal ]]; then
    die "--mail-host is not a host name the mail server can use: $MAIL_HOST" \
      "It is one host name of two labels or more, in lowercase, without a final dot, such as mail.example.com. An IP address does not do, and names under sifruno.internal are the panel's own." \
      "Give one such name, such as --mail-host mail.example.com."
  fi
}

# acme_email_refused prints why Let's Encrypt refuses ACME_EMAIL's domain as
# a contact, or nothing: the domains RFC 2606 keeps for documentation
# (example.com, .net and .org), the top-level names kept for tests,
# examples and local networks (RFC 2606, 6761, 6762, 7686, ICANN's
# .internal), and an IP address. On 2026-11-27 Let's Encrypt answered
# admin@example.com with invalidContact, "contact email has forbidden
# domain", and the panel then got no certificate at all.
acme_email_refused() {
  local domain="${ACME_EMAIL##*@}" top
  domain="${domain,,}"
  top="${domain##*.}"
  case "$domain" in
    example.com | *.example.com | example.net | *.example.net | example.org | *.example.org)
      printf '%s is kept for examples in documentation and receives no mail' "$domain"
      return 0
      ;;
  esac
  case "$top" in
    test | example | invalid | localhost | local | onion | arpa | internal)
      printf '.%s names are kept for tests, examples or local networks and receive no mail from the internet' "$top"
      return 0
      ;;
  esac
  if [[ "$top" =~ ^[0-9]+$ ]]; then
    printf '%s is an IP address, not a domain' "$domain"
  fi
  return 0
}

# ---------------------------------------------------------------- preflight

# True when PATH is absent or an empty folder. A folder this user cannot
# read counts as not empty.
dir_fresh() {
  [ -e "$1" ] || return 0
  [ -d "$1" ] && [ -r "$1" ] || return 1
  [ -z "$(find "$1" -mindepth 1 -maxdepth 1 -print -quit 2>/dev/null)" ]
}

# True when the broker has never run here.
broker_state_fresh() { dir_fresh "$BROKER_STATE"; }

# The --panel-host names the panel asks Let's Encrypt for, comma-separated:
# with --acme-email, the DNS names (lower case, two labels or more, each a
# plain label) outside the names kept for tests, examples and local
# networks, once each, as panelcert.PublicNames picks them. The broker
# serves them on port 80 for the panel's certificate challenge only. An IP
# address is left out: it keeps the self-signed certificate, and no vhost
# maps it.
panel_cert_names() {
  local h out="" label ok
  local -a hosts labels
  [ -n "$ACME_EMAIL" ] || return 0
  IFS=, read -r -a hosts <<<"$PANEL_HOST"
  for h in "${hosts[@]}"; do
    h="${h,,}"
    [[ "$h" == *.* && ! "$h" =~ ^[0-9.]+$ && "$h" != *:* ]] || continue
    case "$h" in
      *.test | *.example | *.invalid | *.localhost | *.local | *.onion | *.arpa | *.internal) continue ;;
      example.com | *.example.com | example.net | *.example.net | example.org | *.example.org) continue ;;
    esac
    ok=yes
    IFS=. read -r -a labels <<<"$h"
    for label in "${labels[@]}"; do
      [[ "$label" =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]] || ok=no
    done
    [[ "$ok" = yes && ",$out," != *",$h,"* ]] && out="${out:+$out,}$h"
  done
  printf '%s' "$out"
}

sshd_policy() {
  # Deny by default: every login is SFTP-only and uses the key file the
  # broker writes, unless it is root or in wheel. An account the broker
  # forgot to classify therefore still cannot get a shell or forward a port.
  cat <<'SSHD'
# Managed by the Sifruno installer (install.sh). Hosting accounts are
# SFTP-only with broker-managed keys; root and wheel sign in as before,
# with a key.
AuthorizedKeysFile /etc/sifruno/ssh/authorized_keys/%u
ForceCommand internal-sftp
PasswordAuthentication no
KbdInteractiveAuthentication no
AllowTcpForwarding no
AllowAgentForwarding no
AllowStreamLocalForwarding no
X11Forwarding no
PermitTunnel no
PermitTTY no
PermitUserRC no

Match User root
    AuthorizedKeysFile .ssh/authorized_keys
    ForceCommand none
    AllowTcpForwarding yes
    AllowAgentForwarding yes
    PermitTTY yes

Match Group wheel
    AuthorizedKeysFile .ssh/authorized_keys
    ForceCommand none
    AllowTcpForwarding yes
    AllowAgentForwarding yes
    PermitTTY yes
SSHD
}

sshd_policy_current() { sshd_policy | cmp -s - "$SSHD_DROPIN" 2>/dev/null; }

# Builds, in a new private temporary folder, a copy of sshd's configuration
# as it will be with the Sifruno drop-in in place, and prints the folder.
# sshd checks and evaluates the copy (-t and -T with -f) before anything
# on the server changes. Fails when sshd_config does not include its
# drop-in folder the way AlmaLinux 9 does.
sshd_candidate() {
  local dir file ok=yes
  # Callers run this inside a condition, where set -e does not apply, so
  # each step is checked; on a failure the folder is removed again.
  grep -qxF "$SSHD_INCLUDE" "$SSHD_CONFIG" || return 1
  dir="$(mktemp -d)" || return 1
  mkdir "$dir/sshd_config.d" || ok=no
  for file in /etc/ssh/sshd_config.d/*.conf; do
    if [ "$ok" = yes ] && [ -e "$file" ] && [ "$file" != "$SSHD_DROPIN" ]; then
      cp -L -- "$file" "$dir/sshd_config.d/" || ok=no
    fi
  done
  if [ "$ok" = yes ] && sshd_policy > "$dir/sshd_config.d/${SSHD_DROPIN##*/}" &&
    awk -v inc="$SSHD_INCLUDE" -v new="Include $dir/sshd_config.d/*.conf" \
      '$0 == inc { print new; next } { print }' "$SSHD_CONFIG" > "$dir/sshd_config"; then
    printf '%s' "$dir"
    return 0
  fi
  rm -rf -- "$dir"
  return 1
}

# The connection sshd -T judges Match rules for: the SSH connection this
# installer runs in, when SSH_CONNECTION names one, so a Match Address or
# Match Host rule is judged for the admin's own way in. Prints the -C
# fields after user=, or nothing when there is no such connection.
ssh_connection_spec() {
  local client cport server sport
  read -r client cport server sport <<<"${SSH_CONNECTION:-}" || true
  if [[ "$client" =~ ^[0-9A-Fa-f.:]+$ && "$server" =~ ^[0-9A-Fa-f.:]+$ && "$sport" =~ ^[0-9]+$ && "$cport" =~ ^[0-9]+$ ]]; then
    printf 'host=%s,addr=%s,laddr=%s,lport=%s' "$client" "$client" "$server" "$sport"
  fi
}

# Whether the sshd configuration CONFIG, with the drop-ins next to it, has
# a Match rule that depends on where a connection comes from or arrives.
sshd_has_address_match() { # sshd_has_address_match CONFIG
  local files=("$1")
  local file
  for file in "$(dirname -- "$1")"/sshd_config.d/*.conf; do
    [ -e "$file" ] && files+=("$file")
  done
  grep -Eiqs '^[[:space:]]*Match[[:space:]].*\b(Address|Host|LocalAddress|LocalPort|RDomain)\b' -- "${files[@]}"
}

# The value sshd -T prints for KEYWORD, its lines joined by spaces.
sshd_value() {
  awk -v k="$1" '$1 == k { $1 = ""; sub(/^ /, ""); out = out (out == "" ? "" : " ") $0 } END { print out }'
}

# Whether sshd, under StrictModes, reads the key file PATH of the user with
# UID and HOME: the file and every folder above it, up to HOME (or to / for
# a file outside HOME), belong to the user or root and are not writable by
# group or others. sshd checks the resolved path, so this does too.
key_file_secure() { # key_file_secure PATH UID HOME
  local path owner mode
  path="$(realpath -e -- "$1" 2>/dev/null)" || return 1
  while :; do
    read -r owner mode < <(stat -c '%u %a' -- "$path") || return 1
    [ "$owner" = "$2" ] || [ "$owner" = 0 ] || return 1
    [ $((8#$mode & 8#022)) -eq 0 ] || return 1
    if [ "$path" = "$3" ] || [ "$path" = / ]; then
      return 0
    fi
    path="$(dirname -- "$path")"
  done
}

# Whether USER can sign in over SSH with a key under the sshd configuration
# CONFIG, looking the user up in the local files only, as the server will
# once nsswitch names only files. That needs a login shell; public-key
# sign-in on, no ForceCommand and no AuthenticationMethods beyond a key;
# for root, a PermitRootLogin that allows keys; and a key file sshd accepts
# holding at least one valid key. AllowUsers, AllowGroups, DenyUsers and
# DenyGroups are read in their simplest form only: the user must be named
# in AllowUsers when it is set, and no group or deny rule may be set. Match
# rules are judged for the SSH connection the installer runs in; without
# one, a Match rule on addresses or hosts cannot be judged and fails this.
ssh_admin_ok() { # ssh_admin_ok CONFIG USER
  local config="$1" user="$2" entry uid home shell eff allow file files strict where
  entry="$(getent -s files passwd "$user")" || return 1
  IFS=: read -r _ _ uid _ _ home shell <<<"$entry"
  case "$shell" in "" | */nologin | */false) return 1 ;; esac
  grep -qxF "$shell" /etc/shells || return 1
  where="$(ssh_connection_spec)"
  if [ -z "$where" ]; then
    ! sshd_has_address_match "$config" || return 1
    where="host=localhost,addr=127.0.0.1"
  fi
  eff="$(sshd -T -f "$config" -C "user=$user,$where" 2>/dev/null)" || return 1
  [ "$(sshd_value pubkeyauthentication <<<"$eff")" = yes ] || return 1
  [ "$(sshd_value forcecommand <<<"$eff")" = none ] || return 1
  case "$(sshd_value authenticationmethods <<<"$eff")" in any | publickey) ;; *) return 1 ;; esac
  if [ "$user" = root ]; then
    case "$(sshd_value permitrootlogin <<<"$eff")" in yes | prohibit-password | without-password) ;; *) return 1 ;; esac
  fi
  [ -z "$(sshd_value denyusers <<<"$eff")$(sshd_value denygroups <<<"$eff")$(sshd_value allowgroups <<<"$eff")" ] || return 1
  allow="$(sshd_value allowusers <<<"$eff")"
  if [ -n "$allow" ] && [[ " $allow " != *" $user "* ]]; then
    return 1
  fi
  strict="$(sshd_value strictmodes <<<"$eff")"
  read -ra files <<<"$(sshd_value authorizedkeysfile <<<"$eff")"
  for file in "${files[@]}"; do
    file="${file//%%/$'\x01'}"
    file="${file//%u/$user}"
    file="${file//%U/$uid}"
    file="${file//%h/$home}"
    file="${file//$'\x01'/%}"
    [[ "$file" == /* ]] || file="$home/$file"
    if [ -f "$file" ] && ssh-keygen -l -f "$file" >/dev/null 2>&1 &&
      { [ "$strict" = no ] || key_file_secure "$file" "$uid" "$home"; }; then
      return 0
    fi
  done
  return 1
}

# Prints the first of root and wheel's members (as /etc/group lists them)
# who can sign in with a key under the sshd configuration CONFIG.
ssh_admin() { # ssh_admin CONFIG
  local user members
  members="$(getent -s files group wheel | cut -d: -f4)"
  for user in root ${members//,/ }; do
    if ssh_admin_ok "$1" "$user"; then
      printf '%s' "$user"
      return 0
    fi
  done
  return 1
}

# Local users with a login shell who are neither root, nor in wheel, nor a
# hosting account (home in $HOMES): the policy would make them SFTP-only.
other_login_users() {
  local wheel
  wheel=",$(getent -s files group wheel | cut -d: -f4),"
  getent -s files passwd | awk -F: -v homes="$HOMES/" -v wheel="$wheel" '
    $3 >= 1000 && $3 < 60000 && $7 !~ /(nologin|false)$/ && index($6, homes) != 1 && index(wheel, "," $1 ",") == 0 { print $1 }' |
    paste -sd ' '
}

# Checks the sshd policy before anything changes: sshd must accept the whole
# configuration with it, someone must still be able to sign in with a key,
# and no other local login may lose its shell. Prints why on refusal.
preflight_sshd() {
  local candidate others out
  if ! candidate="$(sshd_candidate)"; then
    refuse "$SSHD_CONFIG does not have the line '$SSHD_INCLUDE'." \
      "The installer's sshd policy is a drop-in in that folder, and it checks the policy on a copy of the full configuration before any change." \
      "Put that line back near the top of $SSHD_CONFIG, where AlmaLinux 9 has it, then run this again."
    return 0
  fi
  if ! out="$(sshd -t -f "$candidate/sshd_config" 2>&1)"; then
    printf '%s\n' "$out" | sed 's/^/  sshd: /' >&2
    refuse "sshd rejects its configuration with the installer's policy added." \
      "sshd checked a copy of its configuration with the drop-in $SSHD_DROPIN in place (lines above)." \
      "Run sshd -t, fix what it reports in the other files, then run this again."
  elif SSH_ADMIN="$(ssh_admin "$candidate/sshd_config")"; then
    echo "ok: $SSH_ADMIN can still sign in over SSH with a key once the policy is in place"
  else
    refuse "Nobody could sign in over SSH once the installer's policy is in place." \
      "The policy turns password sign-in off. No root or wheel member in /etc/passwd has a login shell, a valid key in a key file sshd accepts (owner and mode), and nothing in the way: PermitRootLogin no for root, a ForceCommand, AuthenticationMethods, an Allow or Deny rule, or a Match rule on addresses or hosts while the installer does not run over SSH." \
      "Add your public key to /root/.ssh/authorized_keys or a local wheel user's, sign in with it once in a second session, then run this again over SSH (with sudo, keep SSH_CONNECTION: sudo --preserve-env=SSH_CONNECTION ./install.sh). To see what sshd would apply: sshd -T -C user=root,host=localhost,addr=127.0.0.1"
  fi
  rm -rf -- "$candidate"
  others="$(other_login_users)"
  if [ -n "$others" ]; then
    refuse "These local users have a login shell but are neither root nor in wheel: $others." \
      "The installer's sshd policy makes such users SFTP-only and reads their keys from /etc/sifruno/ssh/authorized_keys, so their SSH access as it is now would stop." \
      "Add each one who needs a shell to wheel (usermod -aG wheel NAME), or give the others /usr/sbin/nologin, then run this again."
  fi
}

preflight() {
  local os_id os_version os_name arch home_fs home_opts home_meta home_entry selinux
  log "Preflight: nothing is changed until every check passes"

  if [ "$(id -u)" -ne 0 ]; then
    refuse "This is not running as root (you are $(id -un))." \
      "The installer adds packages, a system user, systemd units and host policy, which only root can do." \
      "Run it as root, for example: sudo ./install.sh"
  else
    echo "ok: running as root"
  fi

  # shellcheck disable=SC1091
  os_id="$(. /etc/os-release 2>/dev/null; printf '%s' "${ID:-}")"
  # shellcheck disable=SC1091
  os_version="$(. /etc/os-release 2>/dev/null; printf '%s' "${VERSION_ID:-}")"
  # shellcheck disable=SC1091
  os_name="$(. /etc/os-release 2>/dev/null; printf '%s' "${PRETTY_NAME:-}")"
  if [ "$os_id" != almalinux ] || [ "${os_version%%.*}" != 9 ]; then
    refuse "This server runs ${os_name:-an unknown system}, not AlmaLinux 9." \
      "Sifruno's repositories, packages and host policy are built and tested for AlmaLinux 9 only." \
      "Install on a fresh AlmaLinux 9 server."
  else
    echo "ok: $os_name"
  fi

  arch="$(uname -m)"
  if [ "$arch" != x86_64 ]; then
    refuse "This machine is $arch, not x86_64." \
      "The release holds linux-amd64 programs and LiteSpeed's repository is x86_64." \
      "Use an x86_64 (amd64) server."
  else
    echo "ok: x86_64"
  fi

  home_fs="$(findmnt -n -o FSTYPE --mountpoint "$HOMES" 2>/dev/null | tail -n 1 || true)"
  home_opts="$(findmnt -n -o OPTIONS --mountpoint "$HOMES" 2>/dev/null | tail -n 1 || true)"
  if [ "$home_fs" != xfs ] || [[ ",$home_opts," != *,usrquota,* ]]; then
    if [ -z "$home_fs" ]; then
      home_fs="not a filesystem of its own"
    else
      home_fs="$home_fs, mounted with $home_opts"
    fi
    refuse "$HOMES is not an XFS filesystem with user quota enforced (it is $home_fs)." \
      "Each website's disk limit is an XFS user quota on $HOMES, and XFS turns quota on only when the filesystem is mounted." \
      "Put $HOMES on its own XFS filesystem, mount it with usrquota,grpquota in /etc/fstab, and run this again. docs/installation.md has the commands."
  else
    echo "ok: $HOMES is XFS with user quota enforced"
    # The broker takes an empty /home as its own on first start. Later runs
    # find its accounts there, which is as it should be.
    if broker_state_fresh; then
      home_meta="$(stat -c '%U:%G %a' "$HOMES")"
      home_entry="$(find "$HOMES" -mindepth 1 -maxdepth 1 -print -quit 2>/dev/null || true)"
      if [ "$home_meta" != "root:root 755" ]; then
        refuse "$HOMES is $home_meta, not root:root 755." \
          "The account broker accepts only a root-owned $HOMES that others cannot write." \
          "Run: chown root:root $HOMES && chmod 0755 $HOMES"
      elif [ -n "$home_entry" ]; then
        refuse "$HOMES is not empty (it holds $home_entry)." \
          "On first start the account broker takes $HOMES as its own, so every home in it must be one the broker made." \
          "Move other users' homes out of $HOMES, for example to /var/home, or remove them, then run this again. docs/installation.md, \"Set up /home\", has the commands, with the SELinux labels a new place needs."
      else
        echo "ok: $HOMES is empty and root's"
      fi
    fi
  fi

  if ! sshd_policy_current; then
    if [ "$(id -u)" -ne 0 ]; then
      echo "not checked without root: who can still sign in over SSH once the policy is in place"
    else
      preflight_sshd
    fi
  fi

  if command -v getenforce >/dev/null 2>&1; then
    selinux="$(getenforce 2>/dev/null || true)"
    echo "SELinux is ${selinux:-unknown}; the installer leaves the SELinux mode as it is"
  fi
  preflight_dns
  preflight_containers
  preflight_waf
  preflight_email
  preflight_protect_signins
  preflight_firewall
  preflight_panel_host
  preflight_public_ip
}

# What the installer opens in firewalld, one "KIND NAME" per line, as
# firewall-cmd's --add-KIND=NAME takes it: http and https for websites and
# Let's Encrypt's checks on port 80, and with --panel-host the panel's HTTPS
# port, with --dns the dns service (TCP and UDP 53), and with --email the
# four mail ports. phpMyAdmin's port is left to the admin.
firewall_wanted() {
  printf 'service http\nservice https\n'
  [ -z "$PANEL_HOST" ] || printf 'port %s/tcp\n' "${PANEL_HTTPS_LISTEN##*:}"
  [ "$DNS" = no ] || printf 'service dns\n'
  [ "$EMAIL" = no ] || printf 'port %s/tcp\n' "${MAIL_PORTS[@]}"
}

# Joins the lines on stdin as words: "a", "a and b", "a, b and c".
join_words() {
  awk '{ n[NR] = $0 } END { for (i = 1; i <= NR; i++) printf "%s%s", n[i], (i == NR ? "" : (i == NR - 1 ? " and " : ", ")) }'
}

# firewall_wanted in words: "http and https", "http, https and 8443/tcp".
firewall_words() { firewall_wanted | cut -d' ' -f2 | join_words; }

# Says what the firewall step will do; changes nothing.
preflight_firewall() {
  if [ "$FIREWALL" = no ]; then
    FIREWALL_STATE=skipped
    echo "firewalld: left as it is (--no-firewall)"
  elif systemctl is-active --quiet firewalld; then
    FIREWALL_STATE=on
    echo "firewalld runs; the installer opens $(firewall_words) in its default zone"
  else
    FIREWALL_STATE=off
    echo "firewalld does not run; the installer opens no ports and does not start it"
  fi
}

# ssh_ports prints the TCP ports sshd listens on, one a line, as sshd
# itself reads its config and the files it includes (sshd -T): each port
# line, and the port of each listenaddress line ("0.0.0.0:2222",
# "[::]:22"), since "ListenAddress 0.0.0.0:2222" makes sshd listen on 2222
# whatever Port says; and the ports the running sshd listens on
# (sshd_live_ports), such as one a -p in /etc/sysconfig/sshd added, which
# sshd -T does not see. The Panel helper reads all three too. It fails
# when sshd -T names none: opening the firewall without them could lock
# the admin out.
ssh_ports() {
  local ports live
  ports="$("$SSHD_BIN" -T 2>/dev/null | awk '
    { p = "" }
    $1 == "port" { p = $2 }
    $1 == "listenaddress" { p = $2; sub(/.*:/, "", p) }
    p ~ /^[0-9]+$/ && p >= 1 && p <= 65535 { print p }' | sort -un)" || return 1
  [ -n "$ports" ] || return 1
  live="$(sshd_live_ports)" || return 1
  ports="$(printf '%s\n%s\n' "$ports" "$live" | grep -E '^[0-9]+$' | sort -un)" || return 1
  [ -n "$ports" ] || return 1
  printf '%s\n' "$ports"
}

# stop_firewalld_again WHAT WHY TODO: --protect-signins started firewalld
# and it must not stay on. It stops and disables it, checks that it no
# longer runs, and stops the install with WHAT and whether it stopped; when
# it did not, it says so and what to do, rather than "stopped again".
stop_firewalld_again() {
  systemctl disable --now firewalld.service || true
  if ! systemctl is-active --quiet firewalld; then
    die "$1, so the installer stopped it again." "$2" "$3"
  fi
  die "$1, and the installer could not stop it again: firewalld may still be running and shutting SSH out." "$2" \
    "Keep this SSH session open and run systemctl disable --now firewalld.service; check that systemctl is-active firewalld says inactive, then run this again."
}

# sshd_live_ports prints the TCP ports the running sshd listens on, one a
# line, from ss: each listening socket of a process that runs $SSHD_BIN as
# root. A process named sshd that is another program, or not root's, is
# left out, so a website's program cannot get a port opened. Without ss,
# or with no sshd running, it prints nothing.
sshd_live_ports() {
  local _ address process pid
  command -v "$SS_BIN" >/dev/null || return 0
  "$SS_BIN" -Hltnp 2>/dev/null | while read -r _ _ _ address _ process; do
    [[ "$process" =~ \(\"sshd\",pid=([0-9]+), ]] || continue
    pid="${BASH_REMATCH[1]}"
    [ "$(readlink "/proc/$pid/exe" 2>/dev/null)" = "$SSHD_BIN" ] || continue
    [ "$(stat -c %u "/proc/$pid" 2>/dev/null)" = 0 ] || continue
    [[ "${address##*:}" =~ ^[0-9]+$ ]] && printf '%s\n' "${address##*:}"
  done
  return 0
}

# Says what --protect-signins will do, and refuses when the SSH ports
# cannot be read; changes nothing.
preflight_protect_signins() {
  local ports
  [ "$PROTECT_SIGNINS" = yes ] || return 0
  if [ "$(id -u)" -ne 0 ]; then
    echo "sign-in blocking (--protect-signins): not checked without root: the ports SSH listens on"
    return 0
  fi
  if ! ports="$(ssh_ports)"; then
    refuse "--protect-signins: the installer could not read which ports SSH listens on." \
      "It runs $SSHD_BIN -T to read them, and it opens them before it starts firewalld, so that you keep your way in." \
      "Run $SSHD_BIN -t and put right what it reports, then run this again; or leave out --protect-signins."
    return 0
  fi
  echo "sign-in blocking (--protect-signins): installs ${PROTECT_PACKAGES[*]}; opens $(firewall_words) and SSH on TCP $(printf '%s\n' "$ports" | join_words); starts firewalld if it does not run; the Panel helper turns blocking on at its first start"
}

# preflight_containers refuses a kernel set to give nobody a user namespace,
# as some hardening guides have it: a container that is not root's needs one.
preflight_containers() {
  local spaces
  if [ "$CONTAINERS" = no ]; then
    echo "apps in containers: off (they need --containers)"
    return 0
  fi
  spaces="$(cat /proc/sys/user/max_user_namespaces 2>/dev/null || echo 0)"
  if [ "$spaces" = 0 ]; then
    refuse "This server's kernel gives programs no user namespaces (user.max_user_namespaces is 0)." \
      "A website's container runs as the website's own user, not as root, and that needs one." \
      "Find the file that sets it with grep -r max_user_namespaces /etc/sysctl.d /etc/sysctl.conf, take the line out, reboot, then run this again; or leave out --containers."
    return 0
  fi
  echo "apps in containers: on, with Podman"
}

# preflight_waf says what --waf adds. Nothing of it needs a check before
# the install: the module comes from the LiteSpeed repository the
# installer adds, and the rule set is checked against its pin.
preflight_waf() {
  if [ "$WAF" = no ]; then
    echo "web application firewall: not installed (it needs --waf)"
    return 0
  fi
  echo "web application firewall: installed, off until an admin turns it on in Security"
}

# preflight_dns refuses a server where another program already listens on
# port 53, such as systemd-resolved's stub or dnsmasq: PowerDNS could not
# start there. A PowerDNS an earlier run installed may hold it: sockets the
# pdns user owns are its.
preflight_dns() {
  local holders uid
  if [ "$DNS" = no ]; then
    echo "DNS hosting: not installed (it needs --dns)"
    return 0
  fi
  if ! command -v ss >/dev/null; then
    refuse "ss is missing, so the installer cannot tell whether port 53 is free." \
      "PowerDNS needs port 53, and its API port must be its own; ss (from iproute) shows who listens on them." \
      "Run dnf install iproute, then run this again; or leave out --dns."
    return 0
  fi
  uid="$(id -u pdns 2>/dev/null)" || uid=none
  holders="$(ss -Hlnptue 'sport = :53' 2>/dev/null | grep -v " uid:$uid " || true)"
  if [ -n "$(pdns_api_squatters)" ]; then
    refuse "Another program listens on PowerDNS's API port ${PDNS_API_LISTEN##*:}: $(pdns_api_squatters | awk '{print $4, $6}' | paste -sd ';' -)." \
      "The installer and the broker send PowerDNS's API key to that port, so it must be PowerDNS's alone." \
      "Stop that program or move it to another port, then run this again; or leave out --dns."
  fi
  if [ -n "$holders" ]; then
    refuse "Another program listens on port 53: $(printf '%s\n' "$holders" | awk '{print $1, $5, $7}' | paste -sd ';' -)." \
      "PowerDNS answers DNS on port 53 on every address, and only one program can hold that port." \
      "Stop that program (for systemd-resolved's stub: DNSStubListener=no in /etc/systemd/resolved.conf, then restart it), then run this again; or leave out --dns."
  else
    echo "ok: port 53 is free for PowerDNS"
  fi
  [ -n "$DNS_SECOND" ] || return 0
  if [ "$DNS_SECOND" = "$PUBLIC_IP" ]; then
    refuse "--dns-second is this server's own address: $DNS_SECOND" \
      "A second name server on the same machine is not a second one." \
      "Give the other server's public IPv4 address, or leave --dns-second out."
  fi
  if [ "$(timedatectl show -p NTPSynchronized --value 2>/dev/null)" != yes ]; then
    warn "This server's clock is not synchronized." \
      "The second name server's transfer key signs with the time: with clocks more than five minutes apart, no zone is copied." \
      "Turn time synchronization on: dnf install chrony, then systemctl enable --now chronyd."
  fi
}

# mail_port_squatters: the TCP listeners on the mail ports and on Stalwart's
# management port whose socket the stalwart user does not own (all of them
# while there is no such user). ss -e gives each socket's owner.
mail_port_squatters() {
  local uid port filter=""
  uid="$(id -u "$STALWART_USER" 2>/dev/null)" || uid=none
  for port in "${MAIL_PORTS[@]}" "${STALWART_API_LISTEN##*:}"; do
    filter="${filter:+$filter or }sport = :$port"
  done
  ss -Hltnpe "( $filter )" 2>/dev/null | grep -v " uid:$uid " || true
}

# mail_foreign says which Stalwart that Sifruno did not set up is on this
# server, or nothing. The first step of a run with --email makes MAIL_ETC,
# so with it the rest is this installer's own.
mail_foreign() {
  [ ! -d "$MAIL_ETC" ] || return 0
  if systemctl cat "$STALWART_UNIT" >/dev/null 2>&1; then
    printf 'the service %s' "$STALWART_UNIT"
  elif ! dir_fresh "$STALWART_ETC"; then
    printf 'the folder %s' "$STALWART_ETC"
  elif ! dir_fresh "$STALWART_DATA"; then
    printf 'the folder %s' "$STALWART_DATA"
  fi
}

# stalwart_back_begun: whether a run was cut off while it put the older mail
# server back: step_stalwart_files finishes that.
stalwart_back_begun() {
  [ -e "$STALWART_UPGRADING" ] && [ -d "$STALWART_OLD_DATA" ] && dir_fresh "$STALWART_DATA"
}

# stalwart_beside prints the folders with mail that the installer and the
# commands in docs/installation.md leave beside the data folder.
stalwart_beside() {
  local folder
  for folder in "$STALWART_DATA".{before-upgrade,before-upgrade-*,newer-*,failed-*,aside-*,older}; do
    dir_fresh "$folder" || printf '%s\n' "$folder"
  done
}

mem_mib() { awk -v key="$1:" '$1 == key { print int($2 / 1024) }' /proc/meminfo; }

# preflight_email refuses a server that cannot host email beside what it
# runs: another mail server on one of the ports, which is somebody's and is
# never stopped here, a Stalwart that is not Sifruno's, one newer than this
# release's, mail that is only beside its folder, or too little memory. What
# the internet must do for mail to work is only warned about, as it is often
# set after the install.
preflight_email() {
  local holders total free installed foreign beside state
  if [ "$EMAIL" = no ]; then
    echo "Email hosting: not installed (it needs --email)"
    if [ -d "$MAIL_ETC" ] && [ -e "$UNIT_DIR/$STALWART_UNIT" ]; then
      warn "This server hosts email, but this run has no --email." \
        "The mail server keeps running, but the panel no longer knows its host name, so it stops renewing the mail certificate, webmail closes, and updates from the panel leave email out." \
        "Run this again with --email --mail-host NAME, unless you are ending email hosting here."
    fi
    return 0
  fi
  if ! command -v ss >/dev/null; then
    refuse "ss is missing, so the installer cannot tell whether the mail ports are free." \
      "The mail server needs ports ${MAIL_PORTS[*]} and its own management port; ss (from iproute) shows who listens on them." \
      "Run dnf install iproute, then run this again; or leave out --email."
    return 0
  fi
  holders="$(mail_port_squatters)"
  if [ -n "$holders" ]; then
    refuse "Another program listens on a port the mail server needs: $(printf '%s\n' "$holders" | awk '{print $4, $6}' | paste -sd ';' -)." \
      "Stalwart needs ports $(printf '%s\n' "${MAIL_PORTS[@]}" | join_words) for mail and $STALWART_API_LISTEN for the panel. The installer never stops or removes a mail server that is already here." \
      "If nobody uses that program, turn it off yourself (for Postfix: systemctl disable --now postfix), then run this again. If its mailboxes are in use, move them first; or leave out --email."
  else
    echo "ok: the mail ports are free for Stalwart"
  fi
  foreign="$(mail_foreign)"
  if [ -n "$foreign" ]; then
    refuse "This server already has a Stalwart that Sifruno did not set up ($foreign)." \
      "It may hold somebody's mail, and the installer would change its settings." \
      "Leave out --email to keep it; or move its mail elsewhere and remove it and its folders yourself, then run this again."
  fi
  if dir_fresh "$STALWART_DATA" && ! stalwart_back_begun; then
    beside="$(stalwart_beside | join_words)"
    if [ -n "$beside" ]; then
      state=missing
      [ ! -e "$STALWART_DATA" ] || state=empty
      refuse "The mail's folder $STALWART_DATA is $state, but mail of this server is beside it: $beside." \
        "The installer would set up a new mail server, without any mailbox. A power cut in the middle of the commands that put older mail back leaves a server like this." \
        "Run those commands again, all at once (docs/installation.md: \"Going back to the older mail server\", or \"To put the newest copy back\"); they go on from here. If that mail is really not wanted, move these folders away first, then run this again."
    fi
  fi
  if [ -x "$STALWART_BIN" ] && [ "$(id -u)" -eq 0 ]; then
    installed="$("$STALWART_BIN" --version 2>/dev/null)" || installed=""
    if [ -n "$installed" ] && [ "$installed" != "$STALWART_VERSION" ] &&
      [ "$(printf '%s\n%s\n' "$installed" "$STALWART_VERSION" | LC_ALL=C sort -V | tail -n 1)" = "$installed" ]; then
      refuse "The mail server here is Stalwart $installed, newer than this release's $STALWART_VERSION." \
        "An older Stalwart may not read what a newer one has written, so going back could lose mail." \
        "Install the Sifruno release that came with it, or a newer one."
    fi
  fi
  total="$(mem_mib MemTotal)"
  free="$(mem_mib MemAvailable)"
  if [ "$total" -lt "$MAIL_MIN_RAM_MIB" ]; then
    refuse "This server has $total MiB of memory, too little to host email beside websites." \
      "The mail server holds about 180 MB when idle and several hundred when busy, and MariaDB and the websites need the rest." \
      "Use a server with 2 GB of memory or more; or leave out --email."
  elif [ "$free" -lt "$MAIL_MIN_FREE_MIB" ] && ! systemctl is-active --quiet "$STALWART_UNIT"; then
    refuse "Only $free of this server's $total MiB of memory is available now." \
      "The mail server needs $MAIL_MIN_FREE_MIB MiB, or websites and the database would be stopped for lack of memory." \
      "Add memory or stop what uses it (ps -eo rss,comm --sort=-rss | head), then run this again; or leave out --email."
  else
    echo "ok: $total MiB of memory, $free MiB available"
  fi
  preflight_mail_dns
  preflight_webmail
}

# webmail_on: whether this server gets webmail: with --email, at a name that
# is not the panel's. Browsers send a name's cookies to all its ports, so at
# the panel's name they would send webmail the panel's sign-in cookie.
webmail_on() {
  [ "$EMAIL" = yes ] && [[ ",${PANEL_HOST,,}," != *",$MAIL_HOST,"* ]]
}

webmail_off_words() {
  echo "Webmail: not installed, because the mail server's name $MAIL_HOST is also the panel's (--panel-host), and browsers would send the panel's sign-in cookie to webmail as well. To get webmail, give the mail server a name of its own, such as --mail-host mail.example.com."
}

preflight_webmail() {
  local conf="$LSWS/conf/sifruno.conf" vhost installed
  if ! webmail_on; then
    webmail_off_words
    return 0
  fi
  # A name and its www. form are one to the web server; the broker's own
  # vhosts for the panel and for webmail are not websites.
  vhost=""
  if [ -r "$conf" ]; then
    vhost="$(awk -v host="${MAIL_HOST#www.}" -v own="$WEBMAIL_VHOST" '
      $1 == "map" && $2 != "sifruno-panel" && $2 != own {
        for (i = 3; i <= NF; i++) { d = $i; sub(/,$/, "", d); sub(/^www\./, "", d); if (d == host) { print $2; exit } } }' "$conf")"
  fi
  if [ -n "$vhost" ]; then
    warn "--mail-host $MAIL_HOST is also the domain of a website on this server (OpenLiteSpeed vhost $vhost)." \
      "The website keeps that name on ports 80 and 443, so webmail does not open there." \
      "Move that website to another domain, or give the mail server another name. The install goes on."
    return 0
  fi
  installed="$(webmail_installed)"
  if version_newer "$installed" "$WEBMAIL_VERSION"; then
    echo "ok: webmail stays Roundcube $installed, which is newer than this release's $WEBMAIL_VERSION"
  else
    echo "ok: webmail opens at https://$MAIL_HOST/"
  fi
}

# version_newer A B: whether version A is newer than B.
version_newer() {
  [ -n "$1" ] && [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | LC_ALL=C sort -V | tail -n 1)" = "$1" ]
}

# preflight_mail_dns looks up, in DNS only, what other mail servers look at:
# the mail host's address and that address's reverse name.
preflight_mail_dns() {
  local found name
  echo "Note: many providers block outgoing port 25 until you ask them to open it; mail from here to other servers waits in the queue until then."
  if [ -z "$PUBLIC_IP" ]; then
    echo "not checked: where $MAIL_HOST points, because this server's public address is not known (--public-ip)"
    return 0
  fi
  found="$(timeout 15 getent -s dns ahostsv4 "$MAIL_HOST" 2>/dev/null | awk '{ print $1 }' | sort -u | paste -sd ' ' -)" || found=""
  if [[ " $found " != *" $PUBLIC_IP "* ]]; then
    [ -z "$found" ] || found="points at $found, not at this server ($PUBLIC_IP)"
    warn "$MAIL_HOST ${found:-does not resolve in DNS}." \
      "Other mail servers and mail apps connect to that name, and its certificate is issued only once it points here." \
      "Add an A record for $MAIL_HOST with $PUBLIC_IP where that domain's DNS is managed. The install goes on."
  else
    echo "ok: $MAIL_HOST points at $PUBLIC_IP"
  fi
  name="$(timeout 15 getent -s dns hosts "$PUBLIC_IP" 2>/dev/null | awk 'NR == 1 { print tolower($2) }')" || name=""
  if [ "${name%.}" != "$MAIL_HOST" ]; then
    warn "The reverse name (PTR) of $PUBLIC_IP is ${name:-not set}, not $MAIL_HOST." \
      "Many mail servers refuse mail, or file it as spam, when the sending address's reverse name is not the mail server's own name." \
      "Ask the provider this address comes from to set its reverse name to $MAIL_HOST; it is often a field in their control panel. The install goes on."
  else
    echo "ok: the reverse name of $PUBLIC_IP is $MAIL_HOST"
  fi
}

# preflight_panel_host warns when a --panel-host name is already a
# website's domain (or its www. form), as the web server's Sifruno config
# maps it. The panel refuses new websites and domains with its own name,
# but one made before stays the website's.
preflight_panel_host() {
  local conf="$LSWS/conf/sifruno.conf" h vhost domain
  local -a hosts
  [ -n "$PANEL_HOST" ] && [ -r "$conf" ] || return 0
  IFS=, read -r -a hosts <<<"${PANEL_HOST,,}"
  # Each map line is "map VHOST d1, d2, ..."; sifruno-panel is the panel's
  # own challenge vhost. A name and its www. form are one to the web server.
  while read -r vhost domain; do
    for h in "${hosts[@]}"; do
      [ "${h#www.}" = "$domain" ] || continue
      warn "--panel-host $h is also the domain of a website on this server (OpenLiteSpeed vhost $vhost)." \
        "The website keeps that name on ports 80 and 443, so the name opens the website there and the panel only on port ${PANEL_HTTPS_LISTEN##*:}. The panel refuses new websites with its own name for this reason." \
        "Give the panel a name of its own, such as panel.${h#www.}, and run this again with it; or move the website to another domain. The install goes on."
    done
  done < <(awk '$1 == "map" && $2 != "sifruno-panel" { for (i = 3; i <= NF; i++) { d = $i; sub(/,$/, "", d); sub(/^www\./, "", d); print $2, d } }' "$conf" | LC_ALL=C sort -u)
}

verify_release() {
  local listed present odd name
  log "Checking the release in $HERE against its SHA256SUMS"
  [ -f "$HERE/SHA256SUMS" ] || die "There is no SHA256SUMS next to install.sh in $HERE." \
    "The installer installs only files whose checksums it can verify." \
    "Run install.sh from the folder the release tarball unpacks to."
  odd="$(cd "$HERE" && find . ! -type f ! -type d -print -quit)"
  [ -z "$odd" ] || die "The release holds something that is neither a file nor a folder: $odd" \
    "A release has plain files only, so this copy was changed after it was built." \
    "Unpack the release tarball again and run its install.sh."
  if ! (cd "$HERE" && sha256sum --check --strict --quiet SHA256SUMS); then
    die "A file in the release does not match SHA256SUMS." \
      "The download or the copy is damaged, or a file was changed after the build." \
      "Check the tarball against its .sha256 file, unpack it again, and run its install.sh."
  fi
  listed="$(cut -c67- "$HERE/SHA256SUMS" | LC_ALL=C sort)"
  present="$(cd "$HERE" && find . -type f ! -path ./SHA256SUMS -printf '%P\n' | LC_ALL=C sort)"
  [ "$listed" = "$present" ] || die "The release holds files that SHA256SUMS does not list." \
    "Every file the installer copies must be a verified one." \
    "Unpack the release tarball into an empty folder and run its install.sh."
  for name in "${PROGRAMS[@]/#/bin/}" ui/index.html phpmyadmin/config.inc.php phpmyadmin/sifruno-signon.php \
    email/stalwart-setup.py email/stalwart-backups waf/sifruno-waf.conf "${WEBMAIL_OWN_FILES[@]/#/webmail/}"; do
    [ -f "$HERE/$name" ] || die "The release has no $name." \
      "The release is incomplete." \
      "Build it again with scripts/install/build-release.sh."
  done
  echo "ok: every file in the release matches SHA256SUMS"
}

# -------------------------------------------------------------------- tools

ensure_dir() { # ensure_dir OWNER GROUP MODE PATH
  local owner="$1" group="$2" mode="$3" path="$4"
  [ ! -L "$path" ] || die "$path is a symbolic link." \
    "The installer creates this folder itself and does not follow links." \
    "Remove the link, then run this again."
  if [ -d "$path" ] && [ "$(stat -c '%U:%G %a' "$path")" = "$owner:$group ${mode#0}" ]; then
    return 0
  fi
  install -d -o "$owner" -g "$group" -m "$mode" "$path"
  changed "folder $path set to $owner:$group $mode"
}

relabel() { # relabel PATH...: restore the default SELinux labels
  local out lines
  out="$(restorecon -v "$@" 2>&1)" || true
  if [ -n "$out" ]; then
    # It has a line for each file of a folder that was just unpacked.
    lines="$(wc -l <<<"$out")"
    head -n 5 <<<"$out"
    [ "$lines" -le 5 ] || echo "and $((lines - 5)) more like these"
    changed "SELinux labels restored on: $*"
  fi
}

# Copies PATH to PATH.bak-YYYYMMDD-HHMM and prints the backup's name. An
# earlier backup from the same minute is the older original, so it stays.
backup_file() {
  local backup="$1.bak-$STAMP"
  if [ ! -e "$backup" ] && [ ! -L "$backup" ]; then
    cp -a -- "$1" "$backup"
  fi
  printf '%s\n' "$backup"
}

latest_backup() { # the newest PATH.bak-* by name, or nothing
  local file last=""
  for file in "$1".bak-*; do
    if [ -e "$file" ] || [ -L "$file" ]; then
      last="$file"
    fi
  done
  printf '%s' "$last"
}

# OpenLiteSpeed's user (the 'user' line of its config): it owned everything
# before 1.9.6, and still the folders the workers' own ones sit in.
ols_user() {
  local user=""
  if [ -r "$OLS_CONF" ]; then
    user="$(awk '$1=="user"{print $2; exit}' "$OLS_CONF")"
  fi
  printf '%s' "${user:-nobody}"
}

# The user OpenLiteSpeed's workers run as, which reads the websites' files:
# the 'workerUser' line, new in 1.9.6, whose package makes the user lswrkr
# for it and names it in a new config (dist/conf/httpd_config.conf.in and
# ServerProcessConfig::configWorkerUser in its source). Without the line,
# as in every config made before, the workers run as 'user'.
ols_worker() {
  local user=""
  if [ -r "$OLS_CONF" ]; then
    user="$(awk 'tolower($1)=="workeruser"{print $2; exit}' "$OLS_CONF")"
  fi
  printf '%s' "${user:-$(ols_user)}"
}

# -------------------------------------------------------------------- steps

step_repositories() {
  if [ ! -f /etc/yum.repos.d/litespeed.repo ]; then
    # Same key and repositories LiteSpeed's own repo.litespeed.sh writes.
    curl -fsS -o /etc/pki/rpm-gpg/RPM-GPG-KEY-litespeed https://rpms.litespeedtech.com/centos/RPM-GPG-KEY-litespeed
    cat > /etc/yum.repos.d/litespeed.repo <<'REPO'
[litespeed]
name=LiteSpeed Tech Repository for CentOS 9 - x86_64
baseurl=http://rpms.litespeedtech.com/centos/9/x86_64/
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-litespeed
[litespeed-update]
name=LiteSpeed Tech Update Repository for CentOS 9 - x86_64
baseurl=http://rpms.litespeedtech.com/centos/9/update/x86_64/
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-litespeed
REPO
    changed "LiteSpeed repository added"
  fi
  if ! rpm -q epel-release >/dev/null 2>&1; then
    dnf -y -q install epel-release
    changed "EPEL repository added"
  fi
  if ! dnf -q repolist --enabled | awk '{print $1}' | grep -qx crb; then
    dnf config-manager --set-enabled crb
    changed "CRB repository enabled"
  fi
  # LiteSpeed's lsphp extension packages link against oniguruma, ICU and gd
  # builds that EL9 only gets from Remi. Without it the install fails with
  # "nothing provides libonig.so.105", so LiteSpeed's setup script adds it too.
  if ! rpm -q remi-release >/dev/null 2>&1; then
    dnf -y -q install https://rpms.remirepo.net/enterprise/remi-release-9.rpm
    changed "Remi repository added"
  fi
  [ "$DNS" = no ] || pdns_repository
}

# PowerDNS's repository for Authoritative 5.1, as its el-auth-51.repo file
# has it (repo.powerdns.com), with its key saved beside LiteSpeed's, and one
# fix: that file says includepkg, which dnf ignores, so here it is
# includepkgs, which keeps the repository to PowerDNS's own packages. EPEL,
# added above, has what they need besides.
pdns_repository() {
  [ ! -f "$PDNS_REPO" ] || return 0
  curl -fsS -o "$PDNS_GPG_KEY" https://repo.powerdns.com/FD380FBB-pub.asc
  cat > "$PDNS_REPO" <<'REPO'
[powerdns-auth-51]
name=PowerDNS repository for PowerDNS Authoritative Server - version 5.1.X (stable)
baseurl=https://repo.powerdns.com/el/$basearch/$releasever/auth-51
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-powerdns
gpgcheck=1
enabled=1
priority=90
module_hotfixes=1
includepkgs=pdns*
REPO
  changed "PowerDNS repository added"
}

step_packages() {
  local package missing=() wanted=("${PACKAGES[@]}")
  [ "$DNS" = no ] || wanted+=("${PDNS_PACKAGES[@]}")
  [ "$CONTAINERS" = no ] || wanted+=("${CONTAINER_PACKAGES[@]}")
  [ "$WAF" = no ] || wanted+=("$WAF_PACKAGE")
  for package in "${wanted[@]}"; do
    rpm -q "$package" >/dev/null 2>&1 || missing+=("$package")
  done
  if [ "${#missing[@]}" -gt 0 ]; then
    dnf -y -q module enable mariadb:10.11
    # The missing ones alone: dnf would also upgrade the others it is given,
    # and an update of the panel must not restart MariaDB for a new version.
    dnf -y -q install "${missing[@]}"
    changed "packages installed: ${missing[*]}"
  fi
  rpm -q openlitespeed lsphp83 mariadb-server httpd | sed 's/^/installed: /'
  [ "$DNS" = no ] || rpm -q "${PDNS_PACKAGES[@]}" | sed 's/^/installed: /'
  [ "$CONTAINERS" = no ] || rpm -q podman | sed 's/^/installed: /'
  [ "$WAF" = no ] || rpm -q "$WAF_PACKAGE" | sed 's/^/installed: /'
}

step_host_folders() {
  # A new XFS filesystem's top folder has no SELinux label of its own yet.
  relabel "$HOMES"
  # The controller is the unprivileged user the panel runs as. It is the
  # only peer the broker's socket admits. Its home stays root's, which
  # hostsetup requires of the folder above the panel's state: the panel
  # writes inside state/ only.
  if ! id "$PANEL_USER" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "$PANEL_HOME" --no-create-home --shell /usr/sbin/nologin "$PANEL_USER"
    changed "system user $PANEL_USER created"
  fi
  ensure_dir root root 0711 "$PANEL_HOME"
  ensure_dir root root 0755 /etc/sifruno
  ensure_dir root root 0755 /etc/sifruno/ssh
  # 0711: sshd, running as the account, can open its own key file by name
  # but cannot list the folder; the broker requires exactly this mode.
  ensure_dir root root 0711 /etc/sifruno/ssh/authorized_keys
  ensure_dir root root 0700 "$UPDATE_STATE"
  relabel "$PANEL_HOME" /etc/sifruno /etc/sifruno/ssh /etc/sifruno/ssh/authorized_keys "$UPDATE_STATE"
}

# The broker accepts local files as the only passwd, group and shadow
# authority: each of the three is named once and says exactly "files".
nss_files_only() {
  awk '
    { line = $0; sub(/#.*/, "", line) }
    line ~ /^[[:space:]]*(passwd|group|shadow)[[:space:]]*:/ {
      key = line; sub(/:.*/, "", key); gsub(/[[:space:]]/, "", key)
      value = substr(line, index(line, ":") + 1); gsub(/^[[:space:]]+|[[:space:]]+$/, "", value)
      seen[key]++
      if (value != "files") bad = 1
    }
    END { exit !(seen["passwd"] == 1 && seen["group"] == 1 && seen["shadow"] == 1 && !bad) }
  ' "$1"
}

nss_rewrite() {
  awk '
    /^[[:space:]]*(passwd|group|shadow)[[:space:]]*:/ {
      key = $0; sub(/:.*/, "", key); gsub(/[[:space:]]/, "", key)
      if (!(key in done)) { printf "%s:     files\n", key; done[key] = 1 }
      next
    }
    { print }
    END {
      n = split("passwd group shadow", want, " ")
      for (i = 1; i <= n; i++) if (!(want[i] in done)) printf "%s:     files\n", want[i]
    }
  ' "$1"
}

step_nsswitch() {
  local new
  # A stock AlmaLinux 9 lists sss and systemd too, which the broker refuses.
  # A link (authselect makes one) is replaced too: the broker reads a
  # regular file only.
  if [ ! -L "$NSSWITCH" ] && nss_files_only "$NSSWITCH"; then
    return 0
  fi
  # cp -a keeps a symbolic link a link, so the backup is what was there.
  NSS_BACKUP="$(backup_file "$NSSWITCH")"
  new="$(mktemp "$NSSWITCH.XXXXXX")"
  nss_rewrite "$NSSWITCH" > "$new"
  chown root:root "$new"
  chmod 0644 "$new"
  if ! nss_files_only "$new"; then
    rm -f -- "$new"
    die "$NSSWITCH could not be rewritten to name only files for passwd, group and shadow." \
      "Its layout is not one the installer knows. Nothing was changed; a copy is in $NSS_BACKUP." \
      "Edit the three lines by hand so each reads 'files', then run this again."
  fi
  # The label is set before the move and checked after it: under SELinux
  # enforcing, sshd and others confined cannot read a mislabelled file,
  # which the lookups below, run as unconfined root, would not notice.
  if ! restorecon "$new"; then
    rm -f -- "$new"
    die "The new $NSSWITCH could not be given its SELinux label." \
      "Confined services such as sshd could not read it. Nothing was changed." \
      "Run restorecon -v $NSSWITCH to see the error, fix it, then run this again."
  fi
  mv -f -- "$new" "$NSSWITCH"
  # SSH_ADMIN is the user preflight found able to sign in with a key; it was
  # looked up in the local files only, so it must resolve now too.
  if ! restorecon "$NSSWITCH" || ! getent passwd root >/dev/null || ! getent group root >/dev/null ||
    ! getent passwd "$PANEL_USER" >/dev/null || { [ -n "$SSH_ADMIN" ] && ! getent passwd "$SSH_ADMIN" >/dev/null; }; then
    # cp -a keeps the backup's own label, which was the original's.
    cp -a -- "$NSS_BACKUP" "$NSSWITCH"
    die "After the change to $NSSWITCH, its SELinux label could not be set or the system could not look up root, $PANEL_USER or ${SSH_ADMIN:-root} (who signs in over SSH)." \
      "The new file was rejected and the previous one was put back from $NSS_BACKUP." \
      "Check that root, $PANEL_USER and your SSH admin are in /etc/passwd and /etc/group, and that restorecon -v $NSSWITCH works, then run this again."
  fi
  changed "$NSSWITCH: passwd, group and shadow set to files (backup: $NSS_BACKUP)"
}

sshd_put_back() {
  if [ -n "$SSHD_BACKUP" ]; then
    cp -a -- "$SSHD_BACKUP" "$SSHD_DROPIN"
  else
    rm -f -- "$SSHD_DROPIN"
  fi
}

step_sshd() {
  local candidate admin
  if sshd_policy_current; then
    return 0
  fi
  sshd -t || die "sshd's configuration is already invalid, before any change by the installer." \
    "The installer checks its own change with sshd -t, which needs a valid starting point." \
    "Run sshd -t, fix what it reports, then run this again."
  # The whole configuration as it will be is checked on a copy first, so a
  # run cut short after the move below leaves only a policy sshd accepts and
  # an admin can sign in under.
  candidate="$(sshd_candidate)" || die "$SSHD_CONFIG does not have the line '$SSHD_INCLUDE'." \
    "The policy is a drop-in in that folder and is checked on a copy of the full configuration. Nothing was changed." \
    "Put that line back near the top of $SSHD_CONFIG, then run this again."
  if ! sshd -t -f "$candidate/sshd_config" || ! admin="$(ssh_admin "$candidate/sshd_config")"; then
    rm -rf -- "$candidate"
    die "With the new policy, sshd would reject its configuration or nobody could sign in with a key." \
      "The installer checked a copy of the configuration with $SSHD_DROPIN in place. Nothing was changed." \
      "Run this again to see the preflight's reason, or run sshd -T -C user=root,host=localhost,addr=127.0.0.1"
  fi
  install -o root -g root -m 0600 -- "$candidate/sshd_config.d/${SSHD_DROPIN##*/}" "$SSHD_DROPIN.new"
  rm -rf -- "$candidate"
  # Labelled before the move and checked after it, as for nsswitch.conf:
  # sshd cannot read a mislabelled drop-in under SELinux enforcing.
  if ! restorecon "$SSHD_DROPIN.new"; then
    rm -f -- "$SSHD_DROPIN.new"
    die "The new $SSHD_DROPIN could not be given its SELinux label." \
      "sshd could not read it. Nothing was changed." \
      "Run restorecon -v /etc/ssh/sshd_config.d to see the error, fix it, then run this again."
  fi
  if [ -e "$SSHD_DROPIN" ]; then
    SSHD_BACKUP="$(backup_file "$SSHD_DROPIN")"
    SSHD_CHANGE=replaced
  else
    SSHD_CHANGE=created
  fi
  mv -f -- "$SSHD_DROPIN.new" "$SSHD_DROPIN"
  # The live files again, before applying: they are what a reload loads.
  # Reload rather than restart, so the session running this script stays up.
  if ! restorecon "$SSHD_DROPIN" || ! sshd -t || ! ssh_admin_ok "$SSHD_CONFIG" "$admin"; then
    sshd_put_back
    die "The new policy in $SSHD_DROPIN could not be labelled for SELinux, sshd rejected it, or $admin could no longer sign in with a key under it." \
      "The change was undone and sshd was not reloaded, so sign-in works as before." \
      "Run sshd -t and sshd -T -C user=$admin,host=localhost,addr=127.0.0.1 to see what sshd applies, then run this again."
  fi
  echo "ok: $admin can sign in over SSH with a key under the new policy"
  if ! systemctl reload sshd; then
    sshd_put_back
    systemctl reload sshd || true
    die "sshd did not reload with the new policy in $SSHD_DROPIN." \
      "The change was undone and sshd was asked to reload once more with the earlier files." \
      "Check systemctl status sshd, and keep this session open until a second sign-in works."
  fi
  changed "sshd policy $SSHD_DROPIN $SSHD_CHANGE and sshd reloaded"
}

# The server-level cache module block exactly as the openlitespeed 1.9.4
# package's httpd_config.conf ships it: the module on, nothing cached by
# default. Each Sifruno vhost has its own block over it (its own store, or
# the module off while suspended); the WordPress plugin asks for each page.
ols_cache_module() {
  cat <<'BLOCK'

module cache {
    ls_enabled          1

    checkPrivateCache   1
    checkPublicCache    1
    maxCacheObjSize     10000000
    maxStaleAge         200
    qsCache             1
    reqCookieCache      1
    respCookieCache     1
    ignoreReqCacheCtrl  1
    ignoreRespCacheCtrl 0

    enableCache         0
    expireInSeconds     3600
    enablePrivateCache  0
    privateExpireInSeconds 3600

}
BLOCK
}

step_openlitespeed() {
  local include="include $LSWS/conf/sifruno.conf" has_include=no has_cache=no
  # The broker writes conf/sifruno.conf and the vhosts but never edits the
  # server-wide file; the installer adds the include once, and the cache
  # module block when the file has none. A vhost's namespace setting
  # applies only when the server-level one is not 0.
  if grep -qxF "$include" "$OLS_CONF"; then
    has_include=yes
  fi
  if grep -qE '^[[:space:]]*module[[:space:]]+cache[[:space:]]*\{[[:space:]]*$' "$OLS_CONF"; then
    has_cache=yes
  fi
  if [ "$has_include" = yes ] && [ "$has_cache" = yes ]; then
    return 0
  fi
  OLS_BACKUP="$(backup_file "$OLS_CONF")"
  if [ "$has_cache" = no ]; then
    ols_cache_module >> "$OLS_CONF"
    changed "OpenLiteSpeed: the stock cache module block added for LSCache (backup: $OLS_BACKUP)"
  fi
  if [ "$has_include" = yes ]; then
    return 0
  fi
  if grep -qE '^namespace[[:space:]]' "$OLS_CONF"; then
    sed -i -E 's/^namespace[[:space:]].*/namespace                 1/' "$OLS_CONF"
  else
    printf '%s\n' 'namespace                 1' >> "$OLS_CONF"
  fi
  touch "$LSWS/conf/sifruno.conf"
  chown --reference="$OLS_CONF" "$LSWS/conf/sifruno.conf"
  chmod 0600 "$LSWS/conf/sifruno.conf"
  printf '%s\n' "$include" >> "$OLS_CONF"
  changed "OpenLiteSpeed: Sifruno's include and namespace isolation added (backup: $OLS_BACKUP)"
}

# Prints OpenLiteSpeed's config (file $1) with "cgroups 1" in its CGIRLimit
# block: a "cgroups 0" line (OpenLiteSpeed's default, disallowed) replaced
# where it is, a line added before the block's closing brace (indented or
# not) when there is none, or a block appended when there is no block. Any
# other value an administrator set stays as it is. Read from the OpenLiteSpeed
# 1.9.4 source, not yet run: the server value is 0 disallowed, 1 allowed and
# off unless a vhost turns it on, 2 allowed and on (serverprocessconfig.h:48-50,
# cgidworker.cpp:409-416); a vhost's 2 turns it on when the server's is not 0
# (httpvhost.cpp:3401-3405), as the broker's vhosts do. lscgid then puts the
# site's PHP in its account's user-<uid>.slice (lscgid.cpp:471-529), under
# the limits the broker writes there.
ols_with_cgroups() {
  awk '
    /^[[:space:]]*CGIRLimit[[:space:]]*\{/ { inblock = 1; seen = 1; print; next }
    inblock && /^[[:space:]]*cgroups[[:space:]]/ {
      if (!done && $2 == "0") { print "  cgroups                 1"; done = 1; next }
      done = 1; print; next
    }
    inblock && /^[[:space:]]*\}/ { if (!done) print "  cgroups                 1"; done = 1; inblock = 0; print; next }
    { print }
    END { if (!seen) { print ""; print "CGIRLimit  {"; print "  cgroups                 1"; print "}" } }
  ' "$1"
}

# The cgroups value in the CGIRLimit block of the config on stdin.
ols_cgroups_value() {
  awk '
    /^[[:space:]]*CGIRLimit[[:space:]]*\{/ { inblock = 1; next }
    inblock && /^[[:space:]]*\}/ { inblock = 0 }
    inblock && $1 == "cgroups" { print $2; exit }
  '
}

# The [ERROR] lines of `openlitespeed -t`, without their time and process
# ID, sorted, so two runs compare. -t exits 1 after a warning and 2 after an
# error, which is not a failure here.
ols_test_errors() {
  local out
  out="$("$LSWS/bin/openlitespeed" -t 2>&1)" || true
  printf '%s\n' "$out" | awk '{ for (i = 1; i <= NF; i++) if ($i == "[ERROR]") { line = ""; for (j = i + 2; j <= NF; j++) line = line " " $j; print line; break } }' | sort -u
}

step_ols_cgroups() {
  local next value before after added
  next="$(ols_with_cgroups "$OLS_CONF")"
  value="$(printf '%s\n' "$next" | ols_cgroups_value)"
  if [ "$value" != 1 ] && [ "$value" != 2 ]; then
    log "Note: OpenLiteSpeed's CGIRLimit has cgroups $value, which the installer leaves as it is; with it, each site's PHP runs outside its account's user slice. Set it to 1 to put it there, then run this again."
  fi
  if [ "$next" = "$(cat "$OLS_CONF")" ]; then
    return 0
  fi
  [ -n "$OLS_BACKUP" ] || OLS_BACKUP="$(backup_file "$OLS_CONF")"
  # `openlitespeed -t` reads only the server root's conf/httpd_config.conf
  # (it takes no file argument), so the new file goes in place and is tested
  # before OpenLiteSpeed is reloaded; a new [ERROR] puts the old one back.
  before="$(ols_test_errors)"
  cp -a -- "$OLS_CONF" "$OLS_CONF.old"
  printf '%s\n' "$next" > "$OLS_CONF.new"
  chown --reference="$OLS_CONF" "$OLS_CONF.new"
  chmod --reference="$OLS_CONF" "$OLS_CONF.new"
  mv -f -- "$OLS_CONF.new" "$OLS_CONF"
  relabel "$OLS_CONF"
  after="$(ols_test_errors)"
  added="$(comm -13 <(printf '%s\n' "$before") <(printf '%s\n' "$after"))"
  if [ -n "$added" ]; then
    mv -f -- "$OLS_CONF.old" "$OLS_CONF"
    relabel "$OLS_CONF"
    printf '%s\n' "$added" | sed 's/^/  openlitespeed -t:/' >&2
    die "OpenLiteSpeed's config test reports a new error with cgroups 1 in CGIRLimit, so the installer put the old $OLS_CONF back." \
      "The installer changes the server-wide file only when OpenLiteSpeed accepts the result; the errors are above." \
      "Fix what they name in $OLS_CONF, check it with $LSWS/bin/openlitespeed -t, then run this again."
  fi
  rm -f -- "$OLS_CONF.old"
  # A running OpenLiteSpeed reads it at its graceful restart.
  if systemctl is-active --quiet lsws; then
    systemctl reload lsws
  fi
  changed "OpenLiteSpeed: cgroups 1 in CGIRLimit, so each site's PHP runs in its account's user slice (backup: $OLS_BACKUP)"
}

# Prints the WebAdmin console's config (file $1) with every listener's
# address on 127.0.0.1, at the same port. The package's listener is
# "adminListener{" on *:7080. Every other line stays as it is.
ols_admin_loopback() {
  awk '
    tolower($1) == "listener" { inblock = 1; print; next }
    inblock && /^[[:space:]]*\}/ { inblock = 0 }
    inblock && tolower($1) == "address" && NF == 2 {
      port = $2
      sub(/^.*:/, "", port)
      if (port ~ /^[0-9]+$/ && $2 != "127.0.0.1:" port) {
        sub(/[^[:space:]]+[[:space:]]*$/, "127.0.0.1:" port)
      }
    }
    { print }
  ' "$1"
}

# Prints OpenLiteSpeed's config (file $1) without the package's sample site:
# the "virtualHost Example" block, the "listener Default" block that serves
# it on *:8088, and the "listeners Default" line of each vhTemplate block.
# Without that last part OpenLiteSpeed logs "Listener [Default] does not
# exist" as an [ERROR] for each of the two stock templates at every start,
# which openlitespeed -t does not show. Everything else stays as it is.
ols_without_example() {
  awk '
    function depth(s,   open) { open = gsub(/\{/, "", s); return open - gsub(/\}/, "", s) }
    skip { level += depth($0); if (level <= 0) skip = 0; next }
    {
      key = tolower($1)
      name = $2
      sub(/\{$/, "", name)
    }
    (key == "listener" && name == "Default") || (key == "virtualhost" && name == "Example") {
      level = depth($0)
      skip = level > 0
      next
    }
    key == "vhtemplate" { template = 1 }
    template && /^[[:space:]]*\}/ { template = 0 }
    template && key == "listeners" && NF == 2 && $2 == "Default" { next }
    { print }
  ' "$1"
}

# What a running OpenLiteSpeed still serves from before the change below:
# its TCP listeners, not on 127.0.0.1, on a WebAdmin console port or on
# 8088, the sample site's port.
ols_old_listeners() {
  local ports
  ports="$(awk 'tolower($1) == "address" { p = $2; sub(/^.*:/, "", p); if (p ~ /^[0-9]+$/) print p }' "$OLS_ADMIN_CONF" | paste -sd '|')"
  ss -Hltnp | awk -v want="^(${ports:+$ports|}8088)\$" '
    /"litespeed"/ { port = $4; sub(/^.*:/, "", port); if (port ~ want && $4 !~ /^127\.0\.0\.1:/) print $4 }
  ' | sort -u
}

# A listener that moves or goes needs OpenLiteSpeed stopped and started
# again. Its graceful restart (systemctl reload lsws; also systemctl
# restart lsws, as the package's unit stops it gracefully with
# KillMode=none and its start then finds the old server still running)
# starts the new server while the old one still holds the old address; the
# new one exits with "Address already in use" and the old one keeps serving
# the old listeners, even though systemctl answers success. Seen with
# openlitespeed 1.9.4 on AlmaLinux 9. The websites are down for the few
# seconds it takes.
ols_stop_start() {
  local waited=0
  systemctl stop lsws
  # The old processes end once their requests are done.
  while pgrep -x litespeed >/dev/null && [ "$waited" -lt 60 ]; do
    sleep 1
    waited=$((waited + 1))
  done
  if pgrep -x litespeed >/dev/null; then
    # As lswsctrl's own restart does when the server does not come back.
    log "OpenLiteSpeed's processes did not end within 60 s of the stop; ending them"
    pkill -TERM -x litespeed || true
    sleep 5
    pkill -KILL -x litespeed || true
    sleep 1
  fi
  if ! systemctl start lsws; then
    unit_failed lshttpd "OpenLiteSpeed did not start again after the installer stopped it to put the WebAdmin console on 127.0.0.1 and remove the sample site on 8088; the websites are down."
  fi
  # The unit says started before the server has read its listeners; one
  # that cannot listen exits a moment later.
  sleep 3
  waited=0
  while ! systemctl is-active --quiet lsws && [ "$waited" -lt 30 ]; do
    sleep 1
    waited=$((waited + 1))
  done
  systemctl is-active --quiet lsws || unit_failed lshttpd "OpenLiteSpeed did not stay up after its start with the listeners on loopback; the websites are down."
}

# Puts CONTENT in place of the OpenLiteSpeed config FILE, with its owner and
# mode, and keeps the old one as FILE.old.
ols_replace() { # ols_replace FILE CONTENT
  cp -a -- "$1" "$1.old"
  printf '%s\n' "$2" > "$1.new"
  chown --reference="$1" "$1.new"
  chmod --reference="$1" "$1.new"
  mv -f -- "$1.new" "$1"
  relabel "$1"
}

step_ols_listeners() {
  local conf_next admin_next before after added name old wrote=no
  local replaced=()
  conf_next="$(ols_without_example "$OLS_CONF")"
  admin_next="$(ols_admin_loopback "$OLS_ADMIN_CONF")"
  if [ "$conf_next" != "$(cat "$OLS_CONF")" ] || [ "$admin_next" != "$(cat "$OLS_ADMIN_CONF")" ]; then
    before="$(ols_test_errors)"
    # The new files go in place before the test, which reads the server
    # root's own files only; a new [ERROR] puts the old ones back.
    if [ "$conf_next" != "$(cat "$OLS_CONF")" ]; then
      [ -n "$OLS_BACKUP" ] || OLS_BACKUP="$(backup_file "$OLS_CONF")"
      ols_replace "$OLS_CONF" "$conf_next"
      replaced+=("$OLS_CONF")
    fi
    if [ "$admin_next" != "$(cat "$OLS_ADMIN_CONF")" ]; then
      OLS_ADMIN_BACKUP="$(backup_file "$OLS_ADMIN_CONF")"
      ols_replace "$OLS_ADMIN_CONF" "$admin_next"
      replaced+=("$OLS_ADMIN_CONF")
    fi
    after="$(ols_test_errors)"
    added="$(comm -13 <(printf '%s\n' "$before") <(printf '%s\n' "$after"))"
    if [ -n "$added" ]; then
      for name in "${replaced[@]}"; do
        mv -f -- "$name.old" "$name"
        relabel "$name"
      done
      printf '%s\n' "$added" | sed 's/^/  openlitespeed -t:/' >&2
      die "OpenLiteSpeed's config test reports a new error without the sample site or with the WebAdmin console on 127.0.0.1, so the installer put the old files back." \
        "The installer changes OpenLiteSpeed's config only when OpenLiteSpeed accepts the result; the errors are above." \
        "Fix what they name in $OLS_CONF or $OLS_ADMIN_CONF, check with $LSWS/bin/openlitespeed -t, then run this again."
    fi
    for name in "${replaced[@]}"; do
      rm -f -- "$name.old"
    done
    wrote=yes
  fi
  # A running OpenLiteSpeed that still serves the old listeners (after this
  # change, or after a run that stopped before the start) starts again once.
  old=""
  if systemctl is-active --quiet lsws; then
    old="$(ols_old_listeners)"
  fi
  if [ -n "$old" ]; then
    ols_stop_start
    if [ -n "$(ols_old_listeners)" ]; then
      die "OpenLiteSpeed still listens beyond loopback after its restart: $(ols_old_listeners | paste -sd ' ')." \
        "Its config files have the WebAdmin console on 127.0.0.1 and no sample site, yet the running server listens elsewhere too." \
        "Check $OLS_CONF, $OLS_ADMIN_CONF and ss -ltnp, put the cause right, then run this again."
    fi
  fi
  if [ "$wrote" = yes ]; then
    changed "OpenLiteSpeed: the WebAdmin console on 127.0.0.1 only, and the package's sample site (virtualHost Example and its listener Default on *:8088) removed (backups: $(printf '%s\n' "$OLS_BACKUP" "$OLS_ADMIN_BACKUP" | sed '/^$/d' | paste -sd ' '))"
  fi
  if [ -n "$old" ]; then
    changed "OpenLiteSpeed stopped and started to drop its old listeners on $(printf '%s' "$old" | paste -sd ' ')"
  fi
}

# A backstop for every hosting account's UID (the broker allocates 20000 to
# 60000) in any PAM session: SFTP, cron, su or runuser. pam_limits sets
# RLIMIT_NPROC, which the kernel counts over all of the UID's tasks on the
# host. Each account's own bound is its plan's TasksMax on its user slice,
# which the broker writes and which covers PAM sessions too (pam_systemd puts
# them in that slice), so this file is the largest plan the broker allows,
# 4096: it never cuts below a plan and still stops a fork loop that runs
# outside the slice. A per-account file would count the same tasks a second
# time under a second limit that had to follow every plan change.
limits_policy() {
  cat <<'POLICY'
# Written by Sifruno's installer: a backstop of 4096 processes (threads
# count) for each hosting account's UID in every PAM session, the largest
# plan Sifruno allows. Each account's own limit is its user slice's TasksMax,
# which the account broker writes from the account's plan.
20000:60000  soft  nproc  4096
20000:60000  hard  nproc  4096
POLICY
}

step_limits() {
  if limits_policy | cmp -s - "$LIMITS_FILE" 2>/dev/null; then
    return 0
  fi
  limits_policy > "$LIMITS_FILE.new"
  chown root:root "$LIMITS_FILE.new"
  chmod 0644 "$LIMITS_FILE.new"
  mv -f -- "$LIMITS_FILE.new" "$LIMITS_FILE"
  relabel "$LIMITS_FILE"
  changed "process limit for hosting accounts written to $LIMITS_FILE (new sessions get it)"
}

# The version is in the file's name. The WP-CLI of the release before (up to
# 0.9.2: wp-cli.phar) stays, because that release's broker runs only its own:
# until this update has finished, and again after a sifruno-rollback.
step_wpcli() {
  local target="$PREFIX/wp-cli-$WPCLI_VERSION.phar" tmp
  ensure_dir root root 0755 "$PREFIX"
  if [ "$(sha512sum "$target" 2>/dev/null | cut -d' ' -f1)" = "$WPCLI_SHA512" ]; then
    return 0
  fi
  tmp="$(mktemp)"
  curl -fsSL -o "$tmp" "https://github.com/wp-cli/wp-cli/releases/download/v${WPCLI_VERSION}/wp-cli-${WPCLI_VERSION}.phar"
  if [ "$(sha512sum "$tmp" | cut -d' ' -f1)" != "$WPCLI_SHA512" ]; then
    rm -f -- "$tmp"
    die "The WP-CLI ${WPCLI_VERSION} download does not match its pinned sha512." \
      "The broker runs only the exact WP-CLI file it was built for, so a different file is never installed." \
      "Check the server's connection to github.com and run this again."
  fi
  install -o root -g root -m 0644 "$tmp" "$target"
  rm -f -- "$tmp"
  changed "WP-CLI ${WPCLI_VERSION} installed at $target"
}

step_restic() {
  local target="$PREFIX/restic" work
  ensure_dir root root 0755 "$PREFIX"
  if [ "$(sha256sum "$target" 2>/dev/null | cut -d' ' -f1)" = "$RESTIC_SHA256" ] &&
    [ "$(stat -c '%U:%G %a' "$target")" = "root:root 755" ]; then
    return 0
  fi
  work="$(mktemp -d)"
  curl -fsSL -o "$work/restic.bz2" \
    "https://github.com/restic/restic/releases/download/v${RESTIC_VERSION}/restic_${RESTIC_VERSION}_linux_amd64.bz2"
  if [ "$(sha256sum "$work/restic.bz2" | cut -d' ' -f1)" != "$RESTIC_BZ2_SHA256" ]; then
    rm -rf -- "$work"
    die "The restic ${RESTIC_VERSION} download does not match the sha256 its release publishes." \
      "Backups run only the exact restic the panel was built for, so a different file is never installed." \
      "Check the server's connection to github.com and run this again."
  fi
  bunzip2 -c -- "$work/restic.bz2" > "$work/restic"
  if [ "$(sha256sum "$work/restic" | cut -d' ' -f1)" != "$RESTIC_SHA256" ]; then
    rm -rf -- "$work"
    die "The decompressed restic ${RESTIC_VERSION} does not match its pinned sha256." \
      "The broker runs only the exact restic binary it was built for." \
      "Run this again; if it fails the same way, report it with the installer's output."
  fi
  install -o root -g root -m 0755 "$work/restic" "$target"
  rm -rf -- "$work"
  changed "restic ${RESTIC_VERSION} installed at $target"
}

# ------------------------------------------------- web application firewall

# waf_unpack URL SHA256 TOP WORK: downloads URL into WORK, checks it against
# SHA256, and unpacks it in WORK/tree, where it must make the one folder TOP
# of plain files and folders. Nothing is written outside WORK.
waf_unpack() {
  local url="$1" sum="$2" top="$3" work="$4" odd
  curl -fsSL -o "$work/download.tar.gz" "$url" || die "The download of $top failed: $url" \
    "The firewall's rules come from the OWASP Core Rule Set's releases on github.com." \
    "Check the server's connection to github.com and run this again, or leave out --waf."
  if [ "$(sha256sum "$work/download.tar.gz" | cut -d' ' -f1)" != "$sum" ]; then
    die "The download of $top does not match its pinned sha256." \
      "The firewall loads only the exact rules this release was built and tested with." \
      "Check the server's connection to github.com and run this again; if it fails the same way, report it with the installer's output."
  fi
  mkdir -- "$work/tree"
  tar -xzf "$work/download.tar.gz" -C "$work/tree" --no-same-owner --no-same-permissions
  odd="$(find "$work/tree" -mindepth 1 ! -type f ! -type d -print -quit)"
  if [ -n "$odd" ] || [ "$(ls -A -- "$work/tree")" != "$top" ]; then
    die "The download of $top does not hold the folder the installer expects." \
      "It matched its sha256, so the pin and the folder's name here disagree." \
      "Report it with the installer's output; leave out --waf until then."
  fi
  find "$work/tree" -type d -exec chmod 0755 {} + && find "$work/tree" -type f -exec chmod 0644 {} +
}

# The server's error log at NOTICE: OpenLiteSpeed writes each firewall rule
# message there at INFO, and the package ships logLevel DEBUG, so one
# request with many arguments would add close to 1 MB to it (lab,
# docs/proofs/security-waf-lab). A level of NOTICE or quieter stays as it is.
ols_error_log_notice() { # ols_error_log_notice FILE
  awk '
    /^errorlog[[:space:]]/ { inblock = 1; print; next }
    inblock && /^[[:space:]]*\}/ { inblock = 0 }
    inblock && $1 == "logLevel" && ($2 == "DEBUG" || $2 == "INFO") { sub(/logLevel[[:space:]]+[A-Z]+/, "logLevel             NOTICE") }
    { print }
  ' "$1"
}

waf_quiet_error_log() {
  local next before after added
  [ -f "$OLS_CONF" ] || return 0
  next="$(ols_error_log_notice "$OLS_CONF")"
  [ "$next" != "$(cat "$OLS_CONF")" ] || return 0
  [ -n "$OLS_BACKUP" ] || OLS_BACKUP="$(backup_file "$OLS_CONF")"
  # As step_ols_cgroups: in place, tested, the old file back on a new error.
  before="$(ols_test_errors)"
  cp -a -- "$OLS_CONF" "$OLS_CONF.old"
  printf '%s\n' "$next" > "$OLS_CONF.new"
  chown --reference="$OLS_CONF" "$OLS_CONF.new"
  chmod --reference="$OLS_CONF" "$OLS_CONF.new"
  mv -f -- "$OLS_CONF.new" "$OLS_CONF"
  relabel "$OLS_CONF"
  after="$(ols_test_errors)"
  added="$(comm -13 <(printf '%s\n' "$before") <(printf '%s\n' "$after"))"
  if [ -n "$added" ]; then
    mv -f -- "$OLS_CONF.old" "$OLS_CONF"
    relabel "$OLS_CONF"
    printf '%s\n' "$added" | sed 's/^/  openlitespeed -t:/' >&2
    die "OpenLiteSpeed's config test reports a new error with the server's error log at NOTICE, so the installer put the old $OLS_CONF back." \
      "The installer changes the server-wide file only when OpenLiteSpeed accepts the result; the errors are above." \
      "Fix what they name in $OLS_CONF, check it with $LSWS/bin/openlitespeed -t, then run this again."
  fi
  rm -f -- "$OLS_CONF.old"
  if systemctl is-active --quiet lsws; then
    systemctl reload lsws
  fi
  changed "OpenLiteSpeed: the server's error log at NOTICE, so the firewall's rule messages do not fill it (backup: $OLS_BACKUP)"
}

# waf_tree_sha256 DIR: the sha256 of the sorted sha256sum list of every
# file in DIR, or "odd" when DIR is a link or holds anything but plain files
# and folders, or "none" when it is not there.
waf_tree_sha256() {
  if [ -L "$1" ] || { [ -e "$1" ] && [ ! -d "$1" ]; }; then echo odd; return 0; fi
  [ -d "$1" ] || { echo none; return 0; }
  if [ -n "$(find "$1" -mindepth 1 ! -type f ! -type d -print -quit)" ]; then echo odd; return 0; fi
  (cd "$1" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 -r sha256sum | sha256sum | cut -d' ' -f1)
}

# waf_put_tree URL SHA256 TREE_SHA256 TOP [SETUP]: downloads and unpacks
# TOP and puts it in WAF_DIR, unless the folder there already holds exactly
# the pinned files. SETUP, if given, runs in the unpacked folder first.
# Answers true when it wrote.
waf_put_tree() {
  local url="$1" sum="$2" tree="$3" top="$4" setup="${5:-}" work
  [ "$(waf_tree_sha256 "$WAF_DIR/$top")" != "$tree" ] || return 1
  work="$(mktemp -d)"
  waf_unpack "$url" "$sum" "$top" "$work"
  if [ -n "$setup" ]; then (cd "$work/tree/$top" && "$setup"); fi
  if [ "$(waf_tree_sha256 "$work/tree/$top")" != "$tree" ]; then
    rm -rf -- "$work"
    die "The unpacked $top does not hold the files the installer pins." \
      "Its download matched its sha256, so the two pins here disagree." \
      "Report it with the installer's output; leave out --waf until then."
  fi
  rm -rf -- "${WAF_DIR:?}/$top"
  mv -- "$work/tree/$top" "$WAF_DIR/$top"
  rm -rf -- "$work"
  return 0
}

# The rule set's settings, as it ships them: paranoia level 1, anomaly
# scoring.
waf_crs_setup() { cp -- crs-setup.conf.example crs-setup.conf; }

# step_waf puts the rule set and its WordPress exclusions in WAF_DIR, each
# in a folder named with its version, and the base file that reads them;
# root's and read-only for the web server. The ModSecurity module came with
# the packages. The firewall stays off until an admin turns it on: the
# broker (--waf) writes the web server's module block then. Each run checks
# the installed rules against their pins and puts them back if a file was
# changed, added or taken away.
step_waf() {
  local crs="coreruleset-$WAF_CRS_VERSION" wp="wordpress-rule-exclusions-plugin-$WAF_WP_VERSION" rotate had
  [ -f "$WAF_MODULE" ] || die "OpenLiteSpeed's ModSecurity module is not at $WAF_MODULE." \
    "The package $WAF_PACKAGE puts it there, and the firewall needs it." \
    "Run dnf install $WAF_PACKAGE and look at what it says, then run this again; or leave out --waf."
  ensure_dir root root 0755 "$WAF_DIR"
  had="$(waf_tree_sha256 "$WAF_DIR/$crs")"
  if waf_put_tree "https://github.com/coreruleset/coreruleset/releases/download/v${WAF_CRS_VERSION}/coreruleset-${WAF_CRS_VERSION}-minimal.tar.gz" \
    "$WAF_CRS_SHA256" "$WAF_CRS_TREE_SHA256" "$crs" waf_crs_setup; then
    if [ "$had" = none ]; then changed "OWASP Core Rule Set $WAF_CRS_VERSION installed in $WAF_DIR/$crs"
    else changed "OWASP Core Rule Set $WAF_CRS_VERSION put back in $WAF_DIR/$crs: its files differed from the pinned ones"; fi
  fi
  had="$(waf_tree_sha256 "$WAF_DIR/$wp")"
  if waf_put_tree "https://github.com/coreruleset/wordpress-rule-exclusions-plugin/archive/refs/tags/v${WAF_WP_VERSION}.tar.gz" \
    "$WAF_WP_SHA256" "$WAF_WP_TREE_SHA256" "$wp"; then
    if [ "$had" = none ]; then changed "the rule set's WordPress exclusions $WAF_WP_VERSION installed in $WAF_DIR/$wp"
    else changed "the rule set's WordPress exclusions $WAF_WP_VERSION put back in $WAF_DIR/$wp: their files differed from the pinned ones"; fi
  fi
  if put_file root root 0644 "$HERE/waf/sifruno-waf.conf" "$WAF_DIR/sifruno-waf.conf"; then
    changed "the firewall's base file $WAF_DIR/sifruno-waf.conf written"
  fi
  # Only root enters the log's folder: the web server opens the log before
  # it drops to its worker user, and the panel reads it through the broker.
  ensure_dir root root 0700 "$WAF_LOG_DIR"
  rotate="$(mktemp)"
  cat > "$rotate" <<ROTATE
# Written by the Sifruno installer (install.sh --waf); a new run rewrites it.
# The web server keeps the log open, so it is copied and emptied in place.
# The broker already moves it to audit.log.1 at 16 MiB; this is the backstop.
$WAF_LOG_DIR/audit.log {
    weekly
    rotate 4
    maxsize 20M
    compress
    delaycompress
    missingok
    notifempty
    copytruncate
}
ROTATE
  if put_file root root 0644 "$rotate" "$WAF_LOGROTATE"; then changed "$WAF_LOGROTATE written"; fi
  rm -f -- "$rotate"
  relabel -R "$WAF_DIR" "$WAF_LOG_DIR"
  waf_quiet_error_log
  echo "web application firewall: rules in $WAF_DIR, off until an admin turns it on in Security"
}

# ---------------------------------------------------------------- phpMyAdmin

# The sha256 of phpMyAdmin's own files in DIR, Sifruno's config.inc.php and
# sign-in script left out: the sorted sha256sum list of every file, hashed.
pma_tree_sha256() { # pma_tree_sha256 DIR
  (cd "$1" && find . \( -path ./config.inc.php -o -path ./sifruno-signon.php \) -prune -o -type f -print0 |
    LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1)
}

# put_file OWNER GROUP MODE SOURCE TARGET: puts SOURCE at TARGET unless TARGET
# already has those bytes, that owner and mode, and is not a link. Answers
# true when it wrote.
put_file() {
  local owner="$1" group="$2" mode="$3" source="$4" target="$5"
  if [ ! -L "$target" ] && cmp -s "$source" "$target" &&
    [ "$(stat -c '%U:%G %a' "$target")" = "$owner:$group ${mode#0}" ]; then
    return 1
  fi
  install -o "$owner" -g "$group" -m "$mode" "$source" "$target.new"
  mv -f -- "$target.new" "$target"
  return 0
}

# Sifruno's two files in phpMyAdmin's folder DIR: its configuration, which
# only root and phpMyAdmin's user can read, and the sign-in script.
pma_own_files() { # pma_own_files DIR
  local wrote=no
  if put_file root "$PMA_USER" 0640 "$HERE/phpmyadmin/config.inc.php" "$1/config.inc.php"; then wrote=yes; fi
  if put_file root root 0644 "$HERE/phpmyadmin/sifruno-signon.php" "$1/sifruno-signon.php"; then wrote=yes; fi
  [ "$wrote" = yes ]
}

pma_user() {
  local uid
  if ! id "$PMA_USER" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "$PMA_STATE" --no-create-home --shell /usr/sbin/nologin "$PMA_USER"
    changed "system user $PMA_USER created for phpMyAdmin's PHP"
  fi
  uid="$(id -u "$PMA_USER")"
  if [ "$uid" -eq 0 ] || { [ "$uid" -ge 20000 ] && [ "$uid" -le 60000 ]; } || [ "$(id -G "$PMA_USER")" != "$(id -g "$PMA_USER")" ]; then
    die "The user $PMA_USER (ID $uid, groups: $(id -Gn "$PMA_USER")) cannot run phpMyAdmin." \
      "phpMyAdmin's PHP runs as its own system user: not root, outside the hosting accounts' IDs 20000 to 60000, and in no other group, so it can open no website's files." \
      "Remove that user, or give it only its own group, then run this again."
  fi
}

# phpMyAdmin's files: root's, read-only, exactly the pinned release.
pma_files() {
  local work
  ensure_dir root root 0755 "$PREFIX"
  if [ -d "$PMA_DIR" ] && [ ! -L "$PMA_DIR" ] && [ "$(pma_tree_sha256 "$PMA_DIR")" = "$PMA_TREE_SHA256" ] &&
    [ -z "$(find "$PMA_DIR" \( -type l -o ! -user root -o -perm /022 \) -print -quit)" ]; then
    if pma_own_files "$PMA_DIR"; then
      changed "phpMyAdmin's config.inc.php and sign-in script written in $PMA_DIR"
    fi
    return 0
  fi
  work="$(mktemp -d)"
  curl -fsSL -o "$work/phpmyadmin.tar.gz" \
    "https://files.phpmyadmin.net/phpMyAdmin/${PMA_VERSION}/phpMyAdmin-${PMA_VERSION}-english.tar.gz"
  if [ "$(sha256sum "$work/phpmyadmin.tar.gz" | cut -d' ' -f1)" != "$PMA_TARBALL_SHA256" ]; then
    rm -rf -- "$work"
    die "The phpMyAdmin ${PMA_VERSION} download does not match the sha256 phpmyadmin.net publishes." \
      "The panel serves only the exact phpMyAdmin release it was built for, so a different file is never installed." \
      "Check the server's connection to files.phpmyadmin.net and run this again."
  fi
  mkdir -- "$work/tree"
  tar -xzf "$work/phpmyadmin.tar.gz" -C "$work/tree" --strip-components=1 --no-same-owner --no-same-permissions
  # The setup wizard and the examples (an example sign-in page among them)
  # are never served.
  rm -rf -- "$work/tree/setup" "$work/tree/examples"
  if [ "$(pma_tree_sha256 "$work/tree")" != "$PMA_TREE_SHA256" ] || [ -n "$(find "$work/tree" ! -type f ! -type d -print -quit)" ]; then
    rm -rf -- "$work"
    die "The unpacked phpMyAdmin ${PMA_VERSION} does not match its pinned list of files." \
      "The panel serves only the exact files it was built for." \
      "Run this again; if it fails the same way, report it with the installer's output."
  fi
  rm -rf -- "$PMA_DIR.new" "$PMA_DIR.old"
  mv -- "$work/tree" "$PMA_DIR.new"
  rm -rf -- "$work"
  chown -R root:root "$PMA_DIR.new"
  chmod -R u=rwX,go=rX "$PMA_DIR.new"
  # The configuration goes in before the folder is swapped in, so phpMyAdmin
  # never runs without it.
  pma_own_files "$PMA_DIR.new" || true
  if [ -e "$PMA_DIR" ]; then
    mv -- "$PMA_DIR" "$PMA_DIR.old"
  fi
  mv -- "$PMA_DIR.new" "$PMA_DIR"
  rm -rf -- "$PMA_DIR.old"
  relabel -R "$PMA_DIR"
  changed "phpMyAdmin ${PMA_VERSION} installed in $PMA_DIR (root's, read-only)"
}

# The blowfish secret, made once, and phpMyAdmin's private folders.
pma_settings() {
  local secret target="$PMA_ETC/secret.inc.php"
  ensure_dir root "$PMA_USER" 0750 "$PMA_ETC"
  if [ ! -s "$target" ] || [ -L "$target" ]; then
    # 32 random bytes as hex. printf is bash's own, so the secret is never
    # a command argument.
    secret="$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')"
    rm -f -- "$target.new"
    install -o root -g "$PMA_USER" -m 0640 /dev/null "$target.new"
    printf "<?php\n// Made by Sifruno's installer: phpMyAdmin's blowfish secret. Root and %s only.\n\$cfg['blowfish_secret'] = hex2bin('%s');\n" "$PMA_USER" "$secret" > "$target.new"
    unset secret
    mv -f -- "$target.new" "$target"
    changed "phpMyAdmin's blowfish secret made in $target"
  elif [ "$(stat -c '%U:%G %a' "$target")" != "root:$PMA_USER 640" ]; then
    chown root:"$PMA_USER" "$target"
    chmod 0640 "$target"
    changed "$target set to root:$PMA_USER 640"
  fi
  ensure_dir root root 0755 "$PMA_STATE"
  ensure_dir "$PMA_USER" "$PMA_USER" 0700 "$PMA_STATE/sessions"
  ensure_dir "$PMA_USER" "$PMA_USER" 0700 "$PMA_STATE/tmp"
  # PHP's errors go to a log here, which only sifpma can write (and root read).
  ensure_dir "$PMA_USER" "$PMA_USER" 0700 "$PMA_STATE/logs"
  relabel "$PMA_ETC" "$target" "$PMA_STATE" "$PMA_STATE/sessions" "$PMA_STATE/tmp" "$PMA_STATE/logs"
}

# The server-level fragment httpd_config.conf includes: phpMyAdmin's vhost
# and a listener on loopback only. Its names have no "sifruno-" prefix, so
# the broker, which owns every sifruno-* vhost, never touches them.
pma_ols_server() {
  cat <<CONF
# Written by Sifruno's installer (install.sh); a new run puts it back.
# phpMyAdmin for the panel, whose phpMyAdmin origin (HTTPS on its own
# port) proxies to this loopback listener for a browser it admitted.

virtualhost $PMA_VHOST {
  vhRoot                  $PMA_DIR/
  configFile              $PMA_VHCONF_DIR/vhconf.conf
  allowSymbolLink         0
  enableScript            1
  restrained              1
  setUIDMode              2
  user                    $PMA_USER
  group                   $PMA_USER
}

listener $PMA_VHOST {
  address                 $PMA_LISTEN
  secure                  0
  map                     $PMA_VHOST *
}
CONF
}

# The web application firewall off in a vhost of the installer's own:
# phpMyAdmin's and webmail's. Both are signed-in tools whose forms carry SQL
# and HTML by design (an SQL query, a message's body), which the rule set
# would refuse, and neither is a customer's website with its own Protection
# page to switch rules off. They keep their own sign-in, and phpMyAdmin is
# reached only through the panel's one-time link. OpenLiteSpeed reads the
# block with or without the server's module block, and with mod_security.so
# moved away (lab,
# docs/proofs/security-waf-lab).
waf_off_block() {
  cat <<'BLOCK'
module mod_security {
  modsecurity             off
  ls_enabled              1
}
BLOCK
}

# phpMyAdmin's vhost: its own lsphp 8.3 run as $PMA_USER through the CGI
# daemon, PHP held to phpMyAdmin's folders and its errors logged to a file
# only $PMA_USER writes (never shown on a page), no access log (a sign-in link's
# code is in its query string), and phpMyAdmin at the root without its
# libraries, templates, vendor code or dot files, and nothing under /api
# (the panel's API path on the panel's own port).
pma_ols_vhost() {
  cat <<CONF
# Written by Sifruno's installer (install.sh); a new run puts it back.
docRoot                   $PMA_DIR/

index  {
  useServer               0
  indexFiles              index.php
  autoIndex               0
}

errorlog $PMA_LOG_DIR/error.log {
  useServer               0
  logLevel                WARN
  rollingSize             10M
  keepDays                30
}

accesslog $PMA_LOG_DIR/access.log {
  useServer               2
}

extprocessor $PMA_VHOST {
  type                    lsapi
  address                 uds://tmp/lshttpd/$PMA_VHOST.sock
  maxConns                4
  env                     PHP_LSAPI_CHILDREN=4
  env                     LSAPI_AVOID_FORK=200M
  initTimeout             60
  retryTimeout            0
  persistConn             1
  respBuffer              0
  autoStart               2
  path                    $LSWS/lsphp83/bin/lsphp
  backlog                 100
  instances               1
  runOnStartUp            0
  extUser                 $PMA_USER
  extGroup                $PMA_USER
  priority                0
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           500
  procHardLimit           500
}

scripthandler  {
  add                     lsapi:$PMA_VHOST php
}

phpIniOverride  {
php_admin_value open_basedir "$PMA_DIR/:$PMA_STATE/:$PMA_ETC/:$PANEL_RUN/:/var/lib/mysql/mysql.sock"
php_admin_value session.save_path "$PMA_STATE/sessions"
php_admin_value upload_tmp_dir "$PMA_STATE/tmp"
php_admin_value sys_temp_dir "$PMA_STATE/tmp"
php_admin_flag mysqli.allow_local_infile off
php_admin_flag allow_url_fopen off
php_admin_value upload_max_filesize 64M
php_admin_value post_max_size 64M
php_admin_value max_execution_time 600
php_admin_flag display_errors off
php_admin_flag display_startup_errors off
php_admin_flag log_errors on
php_admin_value error_log "$PMA_STATE/logs/php-error.log"
}

rewrite  {
  enable                  1
  autoLoadHtaccess        0
  rules                   <<<END_rules
RewriteRule ^/?api(/|$) - [F,L,NC]
RewriteRule (^|/)\. - [F,L]
RewriteRule ^/?(libraries|templates|vendor|sql|setup|examples|test)(/|$) - [F,L]
RewriteRule ^/?(config\.inc\.php|composer\.(json|lock)|package\.json|yarn\.lock|babel\.config\.json|ChangeLog|README|LICENSE|CONTRIBUTING\.md|RELEASE-DATE-.*)$ - [F,L]
  END_rules
}
$(waf_off_block)
CONF
}

# ols_own_vhost WHAT CONF VHCONF_DIR LOG_DIR SERVER VHOST: puts a vhost of the
# installer's own in place: the server-level fragment SERVER, its vhost VHOST,
# the include line in httpd_config.conf (backup first), a config test that
# puts the old files back on a new error, and a graceful reload.
ols_own_vhost() {
  local what="$1" conf="$2" vhconf_dir="$3" log_dir="$4" include="include $2"
  local conf_owner log_owner work before after added name has_include=no
  conf_owner="$(stat -c '%U %G' "$LSWS/conf")"
  log_owner="$(stat -c '%U %G' "$LSWS/logs")"
  # Folders as the broker makes a site's: the owner of their parent, 0750.
  ensure_dir "${conf_owner% *}" "${conf_owner#* }" 0750 "$vhconf_dir"
  ensure_dir "${log_owner% *}" "${log_owner#* }" 0750 "$log_dir"
  # A run that was cut off after it wrote these files and before the web
  # server accepted them left this mark. The line goes out again, so that the
  # test below still compares with a config without it.
  if [ -e "$conf.untested" ]; then
    sed -i "\\|^$include\$|d" "$OLS_CONF"
  fi
  grep -qxF "$include" "$OLS_CONF" && has_include=yes
  work="$(mktemp -d)"
  printf '%s\n' "$5" > "$work/server.conf"
  printf '%s\n' "$6" > "$work/vhconf.conf"
  if [ ! -L "$conf" ] && [ ! -L "$vhconf_dir/vhconf.conf" ] &&
    cmp -s "$work/server.conf" "$conf" && cmp -s "$work/vhconf.conf" "$vhconf_dir/vhconf.conf" && [ "$has_include" = yes ]; then
    rm -rf -- "$work"
    return 0
  fi
  before="$(ols_test_errors)"
  for name in "$conf" "$vhconf_dir/vhconf.conf"; do
    if [ -e "$name" ]; then cp -a -- "$name" "$name.old"; fi
  done
  [ -n "$OLS_BACKUP" ] || OLS_BACKUP="$(backup_file "$OLS_CONF")"
  cp -a -- "$OLS_CONF" "$OLS_CONF.old"
  : > "$conf.untested"
  install -o "${conf_owner% *}" -g "${conf_owner#* }" -m 0600 "$work/server.conf" "$conf.new"
  install -o "${conf_owner% *}" -g "${conf_owner#* }" -m 0600 "$work/vhconf.conf" "$vhconf_dir/vhconf.conf.new"
  rm -rf -- "$work"
  mv -f -- "$conf.new" "$conf"
  mv -f -- "$vhconf_dir/vhconf.conf.new" "$vhconf_dir/vhconf.conf"
  if [ "$has_include" = no ]; then
    printf '%s\n' "$include" >> "$OLS_CONF"
  fi
  relabel "$conf" "$vhconf_dir" "$vhconf_dir/vhconf.conf" "$log_dir" "$OLS_CONF"
  after="$(ols_test_errors)"
  added="$(comm -13 <(printf '%s\n' "$before") <(printf '%s\n' "$after"))"
  if [ -n "$added" ]; then
    mv -f -- "$OLS_CONF.old" "$OLS_CONF"
    for name in "$conf" "$vhconf_dir/vhconf.conf"; do
      if [ -e "$name.old" ]; then mv -f -- "$name.old" "$name"; else rm -f -- "$name"; fi
    done
    rm -f -- "$conf.untested"
    relabel "$OLS_CONF"
    printf '%s\n' "$added" | sed 's/^/  openlitespeed -t:/' >&2
    die "OpenLiteSpeed's config test reports a new error with $what, so the installer put the old files back." \
      "The installer changes OpenLiteSpeed's config only when OpenLiteSpeed accepts the result; the errors are above." \
      "Fix what they name, check with $LSWS/bin/openlitespeed -t, then run this again."
  fi
  rm -f -- "$OLS_CONF.old" "$conf.old" "$vhconf_dir/vhconf.conf.old"
  if systemctl is-active --quiet lsws; then
    systemctl reload lsws
  fi
  rm -f -- "$conf.untested"
  changed "OpenLiteSpeed: $what ($conf, included from $OLS_CONF; backup: $OLS_BACKUP)"
}

pma_openlitespeed() {
  ols_own_vhost "phpMyAdmin's vhost and its listener on $PMA_LISTEN" "$PMA_OLS_CONF" "$PMA_VHCONF_DIR" "$PMA_LOG_DIR" \
    "$(pma_ols_server)" "$(pma_ols_vhost)"
}

step_phpmyadmin() {
  pma_user
  pma_files
  pma_settings
  pma_openlitespeed
}

# MariaDB's drop-in. Every client of MariaDB is on this server: the websites
# connect to 127.0.0.1 over TCP (a site's PHP runs in an OpenLiteSpeed
# namespace container, which does not see the socket), and the panel's
# dbhost, the broker's backups, restores and migration imports and
# phpMyAdmin use the socket. bind-address, not skip-networking, keeps the
# websites' loopback TCP.
mariadb_policy() {
  cat <<'CNF'
# Managed by the Sifruno installer (install.sh); a new run puts it back.
# MariaDB answers on loopback only. The websites reach it at 127.0.0.1, and
# the panel, the broker and phpMyAdmin through its socket, all on this server.
[mysqld]
bind-address=127.0.0.1
CNF
}

# The bind-address mariadbd starts with: the last one its option files set,
# or nothing when none does (then it listens on every address).
mariadb_bind_address() {
  my_print_defaults --mysqld | sed -n 's/^--bind[-_]address=//p' | tail -n 1
}

# The addresses a running mariadbd listens on over TCP, one per line, that
# are not 127.0.0.1.
mariadb_public_listeners() {
  ss -Hltnp | awk '/"mariadbd"/ && $4 !~ /^127\.0\.0\.1:/ { print $4 }'
}

mariadb_put_back() {
  if [ -n "$MARIADB_BACKUP" ]; then
    cp -a -- "$MARIADB_BACKUP" "$MARIADB_DROPIN"
  else
    rm -f -- "$MARIADB_DROPIN"
  fi
}

step_mariadb() {
  local policy bind public
  policy="$(mktemp)"
  mariadb_policy > "$policy"
  if [ -L "$MARIADB_DROPIN" ] || ! cmp -s "$policy" "$MARIADB_DROPIN" ||
    [ "$(stat -c '%U:%G %a' "$MARIADB_DROPIN")" != "root:root 644" ]; then
    if [ -e "$MARIADB_DROPIN" ] || [ -L "$MARIADB_DROPIN" ]; then
      MARIADB_BACKUP="$(backup_file "$MARIADB_DROPIN")"
      MARIADB_CHANGE=replaced
    else
      MARIADB_CHANGE=created
    fi
    put_file root root 0644 "$policy" "$MARIADB_DROPIN" || true
    relabel "$MARIADB_DROPIN"
  fi
  rm -f -- "$policy"
  bind="$(mariadb_bind_address)"
  if [ "$bind" != 127.0.0.1 ]; then
    [ "$MARIADB_CHANGE" = unchanged ] || changed "MariaDB: $MARIADB_DROPIN $MARIADB_CHANGE${MARIADB_BACKUP:+ (backup: $MARIADB_BACKUP)}"
    warn "MariaDB would listen on ${bind:-every address}, not on 127.0.0.1 only, so the installer did not restart it." \
      "An option file MariaDB reads after $MARIADB_DROPIN sets bind-address (my_print_defaults --mysqld lists what MariaDB starts with)." \
      "Take that bind-address line out, then run this again."
    return 0
  fi
  # bind-address is read at start only. A running MariaDB that still
  # listens beyond loopback restarts once: after this change, or after a
  # run that stopped before its restart.
  public=""
  if systemctl is-active --quiet mariadb; then
    public="$(mariadb_public_listeners)"
  fi
  if [ -z "$public" ]; then
    [ "$MARIADB_CHANGE" = unchanged ] || changed "MariaDB: bind-address 127.0.0.1 in $MARIADB_DROPIN ($MARIADB_CHANGE${MARIADB_BACKUP:+; backup: $MARIADB_BACKUP}), read when MariaDB starts"
    return 0
  fi
  if ! systemctl restart mariadb; then
    # Only a drop-in this run wrote goes back; one already in place stays.
    if [ "$MARIADB_CHANGE" != unchanged ]; then
      mariadb_put_back
      systemctl restart mariadb || true
      die "MariaDB did not start again with bind-address 127.0.0.1 from $MARIADB_DROPIN." \
        "The installer put the earlier file back and started MariaDB once more." \
        "Read journalctl -u mariadb, put the cause right, then run this again."
    fi
    die "MariaDB did not start again with bind-address 127.0.0.1 from $MARIADB_DROPIN, which an earlier run wrote." \
      "It was restarted because it still listened beyond loopback, and the restart failed; the file was left as it is." \
      "Read journalctl -u mariadb, put the cause right, then run this again."
  fi
  if [ -n "$(mariadb_public_listeners)" ]; then
    die "MariaDB still listens beyond loopback after its restart: $(mariadb_public_listeners | paste -sd ' ')." \
      "MariaDB's option files give bind-address 127.0.0.1, yet the running server listens elsewhere too." \
      "Check what my_print_defaults --mysqld and ss -ltnp show, put the cause right, then run this again."
  fi
  changed "MariaDB: bind-address 127.0.0.1 in $MARIADB_DROPIN ($MARIADB_CHANGE${MARIADB_BACKUP:+; backup: $MARIADB_BACKUP}); restarted, it now listens on loopback only (it listened on $(printf '%s' "$public" | paste -sd ' '))"
}

step_services() {
  local unit
  # crond runs the sites' scheduled jobs, which the broker writes to
  # /var/spool/cron as each site's own user.
  for unit in mariadb lsws crond; do
    if ! systemctl is-enabled --quiet "$unit" 2>/dev/null || ! systemctl is-active --quiet "$unit"; then
      systemctl enable --now "$unit"
      changed "$unit enabled and started"
    fi
  done
  systemctl is-active mariadb lsws crond | sed 's/^/service: /'
}

step_db_admin() {
  local dbadmin_password
  # The panel runs as sifpanel and creates site databases through dbhost
  # with this option file. The password is made here, goes to MariaDB on
  # stdin and into the 0600 file, and is never a command argument. Kept
  # once made.
  if [ ! -s "$DB_ADMIN_CNF" ]; then
    dbadmin_password="$(head -c 24 /dev/urandom | base64 | tr -d '/+=' | head -c 32)"
    mysql --protocol=socket -uroot <<SQL
CREATE USER IF NOT EXISTS 'sifpanel_dbadmin'@'localhost' IDENTIFIED BY '$dbadmin_password';
ALTER USER 'sifpanel_dbadmin'@'localhost' IDENTIFIED BY '$dbadmin_password';
GRANT ALL PRIVILEGES ON *.* TO 'sifpanel_dbadmin'@'localhost' WITH GRANT OPTION;
SQL
    install -o "$PANEL_USER" -g "$PANEL_USER" -m 0600 /dev/null "$DB_ADMIN_CNF"
    printf '[client]\nuser=sifpanel_dbadmin\npassword=%s\n' "$dbadmin_password" > "$DB_ADMIN_CNF"
    unset dbadmin_password
    changed "MariaDB admin user for the panel created, with its option file $DB_ADMIN_CNF"
  fi
  stat -c 'panel database option file: %U %a %n' "$DB_ADMIN_CNF"
}

# PowerDNS's API key, made once and kept, like the MariaDB admin password
# above: the key in root's 0600 file, which the broker reads, and its
# scrypt hash, which is all PowerDNS's config holds. The hash is kept too,
# as pdnsutil salts it afresh each time and a new one would rewrite the
# config and restart PowerDNS on every run. The key reaches pdnsutil on
# stdin only, never as a command argument. pdnsutil reads from the terminal
# when the session has one, as an admin's SSH session does, so setsid runs
# it without one and it reads stdin instead.
step_pdns_key() {
  local key hash
  if [ -s "$PDNS_KEY" ] && [ -s "$PDNS_KEY_HASH" ]; then
    stat -c 'PowerDNS API key file: %U %a %n' "$PDNS_KEY"
    return 0
  fi
  key="$(head -c 48 /dev/urandom | base64 | tr -d '/+=\n' | head -c 40)"
  hash="$(printf '%s\n' "$key" | setsid -w pdnsutil hash-password)" || hash=""
  [[ "$hash" =~ ^\$scrypt\$[^[:space:]]+$ ]] || die "pdnsutil hash-password did not give a scrypt hash for PowerDNS's API key." \
    "PowerDNS's config holds only the hash of its API key, which pdnsutil makes." \
    "Run pdnsutil hash-password by hand to see its message, put the cause right, then run this again."
  install -o root -g root -m 0600 /dev/null "$PDNS_KEY.new"
  printf '%s\n' "$key" > "$PDNS_KEY.new"
  install -o root -g root -m 0600 /dev/null "$PDNS_KEY_HASH.new"
  printf '%s\n' "$hash" > "$PDNS_KEY_HASH.new"
  unset key
  mv -f -- "$PDNS_KEY.new" "$PDNS_KEY"
  mv -f -- "$PDNS_KEY_HASH.new" "$PDNS_KEY_HASH"
  relabel "$PDNS_KEY" "$PDNS_KEY_HASH"
  changed "PowerDNS API key made: $PDNS_KEY (root, 0600), its hash in $PDNS_KEY_HASH"
}

# pdns_conf HASH: PowerDNS's whole config. Zones live in LMDB, whose default
# sync mode is the crash-safe one; the API answers on loopback only and
# admits loopback callers only; and PowerDNS does not say its version.
# Loopback is shared with every website's own processes, so two defaults are
# not kept: PowerDNS would give a whole zone to any loopback caller that asks
# for a transfer (disable-axfr), and webserver=yes would add its statistics
# pages, which ask for no key. api=yes starts the API without them.
pdns_conf() {
  cat <<CONF
# Written by Sifruno's install.sh (--dns). The installer writes this file
# again on each run; a copy of the one it replaced is kept beside it.
setuid=pdns
setgid=pdns
launch=lmdb
lmdb-filename=/var/lib/pdns/pdns.lmdb
api=yes
webserver-address=${PDNS_API_LISTEN%:*}
webserver-port=${PDNS_API_LISTEN##*:}
webserver-allow-from=127.0.0.1,::1
CONF
  if [ -z "$DNS_SECOND" ]; then
    echo "disable-axfr=yes"
  else
    # A transfer now takes the transfer key, and no address alone, loopback
    # included; word of a change goes to the second server only.
    cat <<CONF
disable-axfr=no
allow-axfr-ips=
primary=yes
also-notify=$DNS_SECOND
only-notify=
xfr-cycle-interval=10
CONF
  fi
  cat <<CONF
version-string=anonymous
CONF
  # The hash holds $ signs, so it is printed, not put in the here-document.
  printf 'api-key=%s\n' "$1"
}

# label_pdns_port lets PowerDNS open its API port under SELinux. EL9's policy
# has PowerDNS (pdns_t) listen on DNS ports and on ports of the type
# transproxy_port_t only, which is 8081, PowerDNS's own default for the API,
# so its attempt at another port is denied; PowerDNS logs that and carries on
# without an API. The port gets that same type, once. PowerDNS opens the port
# at its start only, so one that runs already is restarted.
label_pdns_port() {
  local port="${PDNS_API_LISTEN##*:}"
  command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled || return 0
  if ! semanage port -l -C 2>/dev/null | awk -v p="$port" '$1 == "transproxy_port_t" && $2 == "tcp" { for (i = 3; i <= NF; i++) { gsub(",", "", $i); if ($i == p) found = 1 } } END { exit !found }'; then
    semanage port -a -t transproxy_port_t -p tcp "$port" ||
      die "SELinux did not take TCP port $port as PowerDNS's API port." \
        "semanage failed (its message is above). Without that, SELinux keeps PowerDNS from opening its API, which the broker manages zones through." \
        "If semanage port -l -C shows port $port under another type, remove that line with semanage port -d -p tcp $port, then run this again."
    PDNS_RESTART=yes
    changed "SELinux port type transproxy_port_t recorded for TCP $port, PowerDNS's API"
  fi
}

# pdns_api_squatters: the TCP listeners on PowerDNS's API port whose socket
# the pdns user does not own (all of them while there is no pdns user). Any
# local user may listen on a port above 1024, and one that got there first
# would be handed the key. ss -e gives each socket's owner from the kernel,
# which ss -p's process names need more privilege to see.
pdns_api_squatters() {
  local uid
  uid="$(id -u pdns 2>/dev/null)" || uid=none
  ss -Hltne "sport = :${PDNS_API_LISTEN##*:}" 2>/dev/null | grep -v " uid:$uid " || true
}

# pdns_api_answers: whether PowerDNS's API takes the saved key. It sends the
# key only once the pdns user, and nobody else, listens on the API port.
# curl reads the header from stdin, so the key is never a command argument.
pdns_api_answers() {
  ss -Hltne "sport = :${PDNS_API_LISTEN##*:}" 2>/dev/null | grep -q " uid:$(id -u pdns) " || return 1
  [ -z "$(pdns_api_squatters)" ] || die "Another program listens on PowerDNS's API port ${PDNS_API_LISTEN##*:}: $(pdns_api_squatters | awk '{print $4, $6}' | paste -sd ';' -)." \
    "The installer sends PowerDNS's API key there only while the pdns user alone holds the port, so the key was not sent." \
    "Stop that program, then run this again."
  printf 'header = "X-API-Key: %s"\n' "$(cat "$PDNS_KEY")" |
    curl -fsS -o /dev/null -K - "http://$PDNS_API_LISTEN/api/v1/servers/localhost" 2>/dev/null
}

# pdns_api METHOD PATH OUT [BODY]: one call of PowerDNS's API, printing the
# HTTP status. Call it only after pdns_api_answers; the key goes through
# curl's standard input and a body through a file, never an argument.
pdns_api() {
  printf 'header = "X-API-Key: %s"\n' "$(cat "$PDNS_KEY")" |
    curl -sS -K - -X "$1" -o "$3" -w '%{http_code}' ${4:+-H 'Content-Type: application/json' --data-binary "@$4"} \
      "http://$PDNS_API_LISTEN/api/v1/servers/localhost$2"
}

# step_dns_second makes the transfer key once and puts it in PowerDNS, which
# signs and checks with it. The broker ties the zones to it by its name.
step_dns_second() {
  local key body out status
  if [ ! -s "$DNS_TRANSFER_KEY" ]; then
    key="$(head -c 32 /dev/urandom | base64 -w 0)"
    install -o root -g root -m 0600 /dev/null "$DNS_TRANSFER_KEY.new"
    printf '%s\n' "$key" > "$DNS_TRANSFER_KEY.new"
    mv -f -- "$DNS_TRANSFER_KEY.new" "$DNS_TRANSFER_KEY"
    relabel "$DNS_TRANSFER_KEY"
    changed "DNS transfer key made: $DNS_TRANSFER_KEY (root, 0600)"
  fi
  key="$(cat "$DNS_TRANSFER_KEY")"
  body="$(mktemp)"
  out="$(mktemp)"
  printf '{"name":"%s","algorithm":"hmac-sha256","key":"%s"}\n' "$DNS_TRANSFER_KEY_NAME" "$key" > "$body"
  status="$(pdns_api GET "/tsigkeys/$DNS_TRANSFER_KEY_NAME." "$out")" || status=000
  if [ "$status" = 200 ] && grep -qF -f <(printf '"%s"\n' "$key") "$out"; then
    echo "PowerDNS has the transfer key"
  else
    if [ "$status" = 200 ]; then
      status="$(pdns_api PUT "/tsigkeys/$DNS_TRANSFER_KEY_NAME." "$out" "$body")" || status=000
    else
      status="$(pdns_api POST /tsigkeys "$out" "$body")" || status=000
    fi
    case "$status" in
      200 | 201) changed "PowerDNS given the DNS transfer key" ;;
      *)
        rm -f -- "$body" "$out"
        die "PowerDNS did not take the DNS transfer key (HTTP $status)." \
          "The second name server can copy no zone without it." \
          "Read journalctl -u pdns, then run this again."
        ;;
    esac
  fi
  rm -f -- "$body" "$out"
}

step_pdns() {
  local conf try
  conf="$(mktemp)"
  pdns_conf "$(cat "$PDNS_KEY_HASH")" > "$conf"
  if [ -L "$PDNS_CONF" ] || ! cmp -s "$conf" "$PDNS_CONF" ||
    [ "$(stat -c '%U:%G %a' "$PDNS_CONF")" != "root:pdns 640" ]; then
    if [ -e "$PDNS_CONF" ] || [ -L "$PDNS_CONF" ]; then
      PDNS_BACKUP="$(backup_file "$PDNS_CONF")"
      PDNS_CHANGE=replaced
    else
      PDNS_CHANGE=created
    fi
    if ! put_file root pdns 0640 "$conf" "$PDNS_CONF"; then :; fi
    [ "$(cat "$PDNS_CONF")" = "$(cat "$conf")" ] || die "The installer could not write $PDNS_CONF." \
      "Copying its new config into place failed (the message is above)." \
      "Check that /etc/pdns exists and the disk has room, then run this again."
    relabel "$PDNS_CONF"
  fi
  rm -f -- "$conf"
  if ! runuser -u pdns -- /usr/sbin/pdns_server --config=check; then
    if [ -n "$PDNS_BACKUP" ]; then
      cp -a -- "$PDNS_BACKUP" "$PDNS_CONF"
    elif [ "$PDNS_CHANGE" = created ]; then
      rm -f -- "$PDNS_CONF"
    fi
    die "PowerDNS refused the config the installer wrote to $PDNS_CONF." \
      "pdns_server --config=check failed (its message is above), so the installer put back what was there before." \
      "Put right what it reports (dnf reinstall ${PDNS_PACKAGES[*]} if a backend is missing), then run this again."
  fi
  label_pdns_port
  # PowerDNS reads its config, and opens its API port, at start only.
  if { [ "$PDNS_CHANGE" != unchanged ] || [ "$PDNS_RESTART" = yes ]; } && systemctl is-active --quiet pdns; then
    systemctl restart pdns
  fi
  if ! systemctl is-enabled --quiet pdns 2>/dev/null || ! systemctl is-active --quiet pdns; then
    systemctl enable --now pdns
    changed "pdns enabled and started"
  fi
  for try in 1 2 3 4 5 6 7 8 9 10; do
    pdns_api_answers && break
    if [ "$try" = 10 ]; then
      [ -n "$(ss -Hltn "sport = :${PDNS_API_LISTEN##*:}" 2>/dev/null)" ] || die "PowerDNS runs, but its API does not listen on $PDNS_API_LISTEN." \
        "The broker manages zones through that API. PowerDNS keeps answering DNS when it cannot open the API's port, and says why only in its log." \
        "Read journalctl -u pdns, and ausearch -m AVC -c pdns_server for a refusal by SELinux, put the cause right, then run this again."
      die "PowerDNS's API on $PDNS_API_LISTEN does not take the key in $PDNS_KEY." \
        "The broker manages zones through that API with that key, and after 10 seconds the API still refused it." \
        "Read journalctl -u pdns. If the key and its hash no longer match, remove $PDNS_KEY and $PDNS_KEY_HASH, then run this again to make a new pair."
    fi
    sleep 1
  done
  [ "$PDNS_CHANGE" = unchanged ] || changed "PowerDNS: $PDNS_CONF $PDNS_CHANGE${PDNS_BACKUP:+ (backup: $PDNS_BACKUP)}"
  echo "PowerDNS answers DNS on port 53, and its API on $PDNS_API_LISTEN takes the saved key"
}

# ----------------------------------------------------------------- Stalwart

# The user Stalwart runs as: a system user of its own, in no other group, so
# it can open no website's files.
stalwart_user() {
  local uid
  if ! id "$STALWART_USER" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "$STALWART_DATA" --no-create-home --shell /usr/sbin/nologin "$STALWART_USER"
    changed "system user $STALWART_USER created for the mail server"
  fi
  uid="$(id -u "$STALWART_USER")"
  if [ "$uid" -eq 0 ] || { [ "$uid" -ge 20000 ] && [ "$uid" -le 60000 ]; } || [ "$(id -G "$STALWART_USER")" != "$(id -g "$STALWART_USER")" ]; then
    die "The user $STALWART_USER (ID $uid, groups: $(id -Gn "$STALWART_USER")) cannot run the mail server." \
      "The mail server runs as its own system user: not root, outside the hosting accounts' IDs 20000 to 60000, and in no other group, so it can open no website's files." \
      "Remove that user, or give it only its own group, then run this again."
  fi
}

# Downloads WHAT to WORK/FILE and checks it, or removes WORK and stops.
stalwart_fetch() { # stalwart_fetch WORK URL SHA256 FILE WHAT
  if ! curl -fsSL -o "$1/$4" "$2"; then
    rm -rf -- "$1"
    die "$5 could not be downloaded." \
      "curl could not fetch $2 (its message is above). Nothing of the mail server was changed." \
      "Check the server's connection to github.com and the free space in $PREFIX, then run this again."
  fi
  if [ "$(sha256sum "$1/$4" | cut -d' ' -f1)" != "$3" ]; then
    rm -rf -- "$1"
    die "The download of $5 does not match its pinned sha256." \
      "The installer uses only the exact file this release was built and tested with. Nothing of the mail server was changed." \
      "Run this again; if it fails the same way, report it with the installer's output."
  fi
}

# Stalwart's user, folders, first config, spam rules and program.
step_stalwart_files() {
  local work conf
  ensure_dir root root 0755 "$PREFIX"
  # What a run that was cut off had downloaded.
  rm -rf -- "$PREFIX"/.stalwart.*
  ensure_dir root root 0700 "$MAIL_ETC"
  stalwart_user
  ensure_dir root "$STALWART_USER" 0750 "$STALWART_ETC"
  ensure_dir root "$STALWART_USER" 0750 "$STALWART_TLS"
  if stalwart_back_begun; then
    # Or the run would set up a new mail server without any mailbox.
    stalwart_back_rest
    changed "the mail server's older version and its data are back, which an earlier run had begun"
  fi
  ensure_dir "$STALWART_USER" "$STALWART_USER" 0700 "$STALWART_DATA"
  # stalwart-backups may have closed the folder for a night (0500).
  if [ "$(stat -c '%U:%G %a' "$STALWART_BACKUPS" 2>/dev/null)" != "$STALWART_USER:$STALWART_USER 500" ]; then
    ensure_dir "$STALWART_USER" "$STALWART_USER" 0700 "$STALWART_BACKUPS"
  fi
  # All other settings are in Stalwart's database (stalwart-setup.py).
  conf="$(mktemp)"
  printf '{"@type":"RocksDb","path":"%s/"}\n' "$STALWART_DATA" > "$conf"
  if put_file root "$STALWART_USER" 0640 "$conf" "$STALWART_ETC/config.json"; then
    changed "$STALWART_ETC/config.json written"
    STALWART_RESTART=yes
  fi
  rm -f -- "$conf"
  if [ "$(sha256sum "$STALWART_RULES" 2>/dev/null | cut -d' ' -f1)" != "$STALWART_RULES_SHA256" ]; then
    work="$(mktemp -d "$PREFIX/.stalwart.XXXXXX")"
    stalwart_fetch "$work" "https://github.com/stalwartlabs/spam-filter/releases/download/v$STALWART_RULES_VERSION/spam-filter-rules.json.gz" \
      "$STALWART_RULES_SHA256" rules.json.gz "The spam filter's rules $STALWART_RULES_VERSION"
    if put_file root "$STALWART_USER" 0640 "$work/rules.json.gz" "$STALWART_RULES"; then
      changed "spam filter rules $STALWART_RULES_VERSION saved in $STALWART_RULES"
    fi
    rm -rf -- "$work"
  fi
  stalwart_program
  if put_file root root 0755 "$HERE/email/stalwart-backups" "$STALWART_BACKUPS_BIN"; then
    changed "program $STALWART_BACKUPS_BIN installed"
  fi
  label_stalwart
  relabel -R "$STALWART_ETC" "$MAIL_ETC"
  relabel "$STALWART_DATA" "$STALWART_BACKUPS"
}

# stalwart_program installs the pinned Stalwart. The tarball holds one file,
# without its exec bit. Where another version runs already, or has left its
# data, that is an update: stalwart_keep_old first keeps the program and the
# mail as they are.
stalwart_program() {
  local triple tarball_sum program_sum have work
  case "$(uname -m)" in
    aarch64) triple=aarch64; tarball_sum="$STALWART_AARCH64_SHA256"; program_sum="$STALWART_AARCH64_PROGRAM_SHA256" ;;
    *) triple=x86_64; tarball_sum="$STALWART_X86_64_SHA256"; program_sum="$STALWART_X86_64_PROGRAM_SHA256" ;;
  esac
  have="$(sha256sum "$STALWART_BIN" 2>/dev/null | cut -d' ' -f1)" || have=""
  if [ "$have" = "$program_sum" ] && [ "$(stat -c '%U:%G %a' "$STALWART_BIN")" = "root:root 755" ]; then
    return 0
  fi
  # In $PREFIX, not /tmp: the program is 170 MB, and /tmp may be memory.
  work="$(mktemp -d "$PREFIX/.stalwart.XXXXXX")"
  stalwart_fetch "$work" "https://github.com/stalwartlabs/stalwart/releases/download/v$STALWART_VERSION/stalwart-$triple-unknown-linux-gnu.tar.gz" \
    "$tarball_sum" stalwart.tar.gz "Stalwart $STALWART_VERSION"
  tar -xzf "$work/stalwart.tar.gz" -C "$work" --no-same-owner --no-same-permissions stalwart
  if [ "$(sha256sum "$work/stalwart" | cut -d' ' -f1)" != "$program_sum" ]; then
    rm -rf -- "$work"
    die "The unpacked Stalwart $STALWART_VERSION does not match its pinned sha256." \
      "The installer uses only the exact program this release was built and tested with. Nothing of the mail server was changed." \
      "Check the free space in $PREFIX and run this again; if it fails the same way, report it with the installer's output."
  fi
  # Without a program, as after email hosting was ended here, the last setup
  # says which version the data is of.
  if [ "$have" != "$program_sum" ] && ! dir_fresh "$STALWART_DATA" &&
    { [ -n "$have" ] || [ "$(cut -d' ' -f1 "$MAIL_ETC/setup" 2>/dev/null)" != "$STALWART_VERSION" ]; }; then
    stalwart_keep_old "$work"
  fi
  install -o root -g root -m 0755 "$work/stalwart" "$STALWART_BIN.new"
  # On the disk before it takes the name: after a power cut within the next
  # half minute or so, XFS can have the name on an empty file otherwise.
  sync -- "$STALWART_BIN.new"
  mv -f -- "$STALWART_BIN.new" "$STALWART_BIN"
  stalwart_written
  rm -rf -- "$work"
  STALWART_RESTART=yes
  changed "Stalwart $STALWART_VERSION installed at $STALWART_BIN"
}

# stalwart_stop stops the mail server for a change. systemd starts it again
# only at the next boot, so until the change has worked (step_stalwart_start)
# or was settled (stalwart_settle), stalwart_left does when the run ends: at
# an error no step expected, such as a full disk, or a lost SSH connection.
STALWART_UNSETTLED=no
stalwart_stop() {
  trap stalwart_left EXIT
  STALWART_UNSETTLED=yes
  # A first install that was cut off has no unit yet; systemctl fails then.
  [ ! -e "$UNIT_DIR/$STALWART_UNIT" ] || systemctl stop "$STALWART_UNIT"
}

# stalwart_written waits until the disks have the last step of an update, or of
# its way back, before the next. The programs and the mail may be on two
# disks, such as /usr and /var, and after a power cut one could have a later
# step without an earlier one of the other: the older program with mail the
# newer one has changed.
stalwart_written() {
  sync -f "$PREFIX" || true
  sync -f "${STALWART_DATA%/*}" || true
}

# stalwart_start starts it, also after a program that crashed over and over:
# systemd then refuses every start of the unit until its five minutes are over
# (StartLimitBurst in stalwart_unit), also with the older program put back.
stalwart_start() {
  systemctl start "$STALWART_UNIT" && return 0
  systemctl reset-failed "$STALWART_UNIT" || true
  systemctl start "$STALWART_UNIT"
}

# stalwart_keep_old stops the mail server and keeps its program and a copy
# of its data for the way back: a newer Stalwart may write what the older
# one cannot read. On XFS, AlmaLinux's own file system, the copy shares its
# blocks with the original and takes little room at first.
stalwart_keep_old() { # stalwart_keep_old WORK
  local need free when now="The mail is as it was."
  # The way back gives the data folder another name, and the kernel does not
  # rename a mount point.
  if mountpoint -q -- "$STALWART_DATA"; then
    rm -rf -- "$1"
    die "The mail's folder $STALWART_DATA is a mount point, so an update to Stalwart $STALWART_VERSION would have no way back." \
      "When a newer version does not work, the installer puts the older one's mail back by renaming this folder, and a folder that a disk is mounted on cannot be renamed. Nothing of the mail was changed. The mail server runs on as it was.$(stalwart_older)" \
      "Bring the mail into an ordinary folder, as root: systemctl stop $STALWART_UNIT && cp -a $STALWART_DATA $STALWART_DATA.aside-copy && umount $STALWART_DATA && mv -fT $STALWART_DATA.aside-copy $STALWART_DATA && systemctl start $STALWART_UNIT. If mv says that the folder is not empty, all of the mail is in $STALWART_DATA.aside-copy: move away what was under the disk, and run the commands from that mv on again. Take the disk out of /etc/fstab as well, then run this again."
  fi
  # The mail server runs on here, and du ends with an error, its total all
  # the same, when a file goes while it counts.
  need="$(du -sm -- "$STALWART_DATA" 2>/dev/null | cut -f1)" || true
  need=$((${need:-0} + 1024))
  # What takes the room of the new copy goes first: a copy that was cut off,
  # and the whole one of an earlier update that was finished, or that ended
  # before the newer program had its place.
  rm -rf --one-file-system -- "$STALWART_OLD_DATA.partial"
  if ! stalwart_cut_off; then
    rm -f -- "$STALWART_UPGRADING"
    rm -rf --one-file-system -- "$STALWART_OLD_DATA"
  fi
  # The copy is made beside the data, in this folder.
  free="$(df -Pm -- "${STALWART_OLD_DATA%/*}" | awk 'NR == 2 { print $4 }')"
  if [ "$free" -lt "$need" ]; then
    rm -rf -- "$1"
    die "There is no room for a copy of the mail before the update to Stalwart $STALWART_VERSION." \
      "${STALWART_OLD_DATA%/*} has $free MiB free on its disk, and the copy, the only way back to the older version, may need $need MiB. The mail server runs on as it was.$(stalwart_older)" \
      "Free some space on that disk, then run this again."
  fi
  stalwart_stop
  if stalwart_cut_off; then
    # That newer version may never have worked, and then only this older
    # program can read this mail: both stay, out of the way of the new copy.
    # The date is that update's, so after a cut here the next run uses it too.
    when="$(date -r "$STALWART_UPGRADING" +%Y%m%d-%H%M%S)"
    [ ! -d "$STALWART_OLD_DATA" ] || mv -T -- "$STALWART_OLD_DATA" "$STALWART_OLD_DATA-$when"
    if [ -d "$STALWART_OLD_DATA-$when" ]; then
      [ ! -e "$STALWART_OLD_BIN" ] || mv -T -- "$STALWART_OLD_BIN" "$STALWART_OLD_BIN-$when"
      changed "the mail from before an earlier update that did not finish renamed to $STALWART_OLD_DATA-$when$([ ! -e "$STALWART_OLD_BIN-$when" ] || printf ', and its program to %s' "$STALWART_OLD_BIN-$when")"
    fi
    stalwart_written
    rm -f -- "$STALWART_UPGRADING"
  fi
  [ -e "$STALWART_BIN" ] || rm -f -- "$STALWART_OLD_BIN"
  if ! cp -a --reflink=auto -- "$STALWART_DATA" "$STALWART_OLD_DATA.partial" ||
    { [ -e "$STALWART_BIN" ] && ! install -o root -g root -m 0755 "$STALWART_BIN" "$STALWART_OLD_BIN"; }; then
    rm -rf --one-file-system -- "$STALWART_OLD_DATA.partial" "$1"
    if stalwart_start; then now="The older version was started again."; fi
    STALWART_UNSETTLED=no
    die "The mail could not be copied before the update to Stalwart $STALWART_VERSION." \
      "The copy is the only way back to the older version, so the update did not go on. $now$(stalwart_older)" \
      "Read the message above, put the cause right (df -h ${STALWART_OLD_DATA%/*}), then run this again."
  fi
  sync -f "$STALWART_OLD_DATA.partial"
  [ ! -e "$STALWART_OLD_BIN" ] || sync -- "$STALWART_OLD_BIN"
  mv -- "$STALWART_OLD_DATA.partial" "$STALWART_OLD_DATA"
  stalwart_written
  : > "$STALWART_UPGRADING"
  STALWART_BEGUN=yes
  stalwart_setup_due
  STALWART_CHANGE=updated
  changed "the mail server stopped for an update; its data kept in $STALWART_OLD_DATA$([ ! -e "$STALWART_OLD_BIN" ] || printf ' and its program in %s' "$STALWART_OLD_BIN")"
}

# stalwart_back puts the update this run began back: the older program with
# its own data. What the newer version left is moved aside, never deleted.
# Answers false for one an earlier run began (stalwart_cut_off): the newer
# version may have served mail since, whether it listens now or not, and the
# older data is without that mail. STALWART_NEWER is where the newer
# version's data is, however far this comes.
STALWART_BEGUN=no
STALWART_NEWER="$STALWART_DATA"
stalwart_back() {
  local aside="$STALWART_DATA.failed-$STAMP" state="back and running, with the mail it had before the update"
  [ "$STALWART_BEGUN" = yes ] || return 1
  [ -e "$STALWART_UPGRADING" ] && [ -d "$STALWART_OLD_DATA" ] && [ -f "$STALWART_OLD_BIN" ] || return 1
  systemctl stop "$STALWART_UNIT" || true
  [ ! -e "$aside" ] || aside="$aside-$$"
  mv -- "$STALWART_DATA" "$aside" || return 1
  STALWART_NEWER="$aside"
  stalwart_written
  stalwart_back_rest || return 1
  # The unit's environment carries over to the older program, so a recovery
  # variable that made the newer version unsafe makes it unsafe too: do not
  # leave it running, as nowhere else does with one.
  if [ "$STALWART_UNSAFE" = yes ]; then
    systemctl stop "$STALWART_UNIT" 2>/dev/null || true
    state="back, but the mail server is left stopped. ${STALWART_WRONG:-Its environment opens an administrator past every check.}"
  elif ! stalwart_start; then
    systemctl stop "$STALWART_UNIT" || true
    state="back, with the mail it had before the update, but it did not start: the mail server is stopped"
  fi
  STALWART_PUT_BACK="The older version is $state. What the newer one left is in $aside; remove it once you do not need it."
}

# stalwart_back_rest is stalwart_back once the newer version's data is out of
# the way. The data comes last: until then there is none, and without it the
# unit does not start, so wherever a power cut comes, neither version opens
# the other's data. step_stalwart_files finishes one that was cut off.
stalwart_back_rest() {
  if [ -f "$STALWART_OLD_BIN" ]; then
    mv -f -- "$STALWART_OLD_BIN" "$STALWART_BIN" || return 1
    stalwart_written
  fi
  [ ! -d "$STALWART_DATA" ] || rmdir -- "$STALWART_DATA" || return 1
  mv -- "$STALWART_OLD_DATA" "$STALWART_DATA" || return 1
  stalwart_written
  rm -f -- "$STALWART_UPGRADING"
  stalwart_setup_due
  relabel "$STALWART_BIN"
}

# stalwart_cut_off: whether an earlier run was cut off in an update once the
# newer program had its place.
stalwart_cut_off() {
  [ -e "$STALWART_UPGRADING" ] && ! cmp -s -- "$STALWART_BIN" "$STALWART_OLD_BIN"
}

# stalwart_older says for a message where the mail from before such an
# update is, or nothing: beside the data, or under a name with a date once a
# later update began (stalwart_keep_old). Then it names the mail that is set
# aside, but for this run's own, which its message has: what set it aside may
# have been cut off before it could say so.
stalwart_older() {
  local data program aside
  if [ "$STALWART_BEGUN" = no ] && stalwart_cut_off && [ -d "$STALWART_OLD_DATA" ]; then
    printf ' %s' "An earlier run was cut off in its update. The newer version may have taken in mail since, so the mail that is in use stays: $STALWART_DATA. The mail as it was before that update is in $STALWART_OLD_DATA"
    [ ! -e "$STALWART_OLD_BIN" ] ||
      printf ', and the older program in %s. "Going back to the older mail server" in docs/installation.md has the commands to put both back' "$STALWART_OLD_BIN"
    printf .
  fi
  for data in "$STALWART_OLD_DATA"-*; do
    [ -d "$data" ] || continue
    program="$STALWART_OLD_BIN${data#"$STALWART_OLD_DATA"}"
    printf ' The mail from before an earlier update that did not finish is in %s' "$data"
    [ ! -e "$program" ] ||
      printf ', and its program in %s: "Going back to the older mail server" in docs/installation.md says how to put them back' "$program"
    printf '. Remove what you do not need of it.'
  done
  aside="$(for data in "$STALWART_DATA".{failed-*,newer-*,aside-*}; do
    [ "$data" = "$STALWART_NEWER" ] || dir_fresh "$data" || printf '%s\n' "$data"
  done | join_words)"
  [ -z "$aside" ] ||
    printf ' %s' "Mail that was set aside before is in $aside. The mail server does not use it; remove it once you do not need it."
}

# stalwart_settle ends a change that did not work, and STALWART_NOW says how:
# with the older version back if this run began an update, and with the mail
# server running if its settings were complete once. Without them it must
# not run: Stalwart would open its own default ports to everyone. No signal
# ends it half way; the run ends after it anyway.
STALWART_PUT_BACK=""
STALWART_UNSAFE=no
STALWART_NOW=""
stalwart_settle() {
  trap '' HUP INT TERM PIPE
  STALWART_UNSETTLED=no
  if stalwart_back; then
    STALWART_NOW="$STALWART_PUT_BACK"
  elif [ "$STALWART_BEGUN" = yes ]; then
    [ ! -e "$UNIT_DIR/$STALWART_UNIT" ] || systemctl stop "$STALWART_UNIT" || true
    STALWART_NOW="The mail server is stopped: its older version could not be put back. The mail as it was before is safe in $STALWART_OLD_DATA$([ ! -e "$STALWART_OLD_BIN" ] || printf ', and the older program in %s' "$STALWART_OLD_BIN"); do not remove it. What the newer one left is in $STALWART_NEWER."
  elif [ "$STALWART_UNSAFE" = no ] && [ -e "$MAIL_ETC/setup" ] && [ -e "$UNIT_DIR/$STALWART_UNIT" ] &&
    stalwart_start; then
    STALWART_NOW="The mail server runs with the settings it has."
  else
    [ ! -e "$UNIT_DIR/$STALWART_UNIT" ] || systemctl stop "$STALWART_UNIT" || true
    STALWART_NOW="The mail server is stopped. No mail was deleted."
  fi
  STALWART_NOW="$STALWART_NOW$(stalwart_older)"
}

# stalwart_failed WHAT WHY DETAILS stops the installer after a failed setup
# or start.
stalwart_failed() {
  stalwart_settle
  die "$1" "$2 $STALWART_NOW" \
    "Read the details below and journalctl -u $STALWART_UNIT, put the cause right, then run this again; it continues where this run stopped.
  Technical details:
$(printf '%s\n' "$3" | sed 's/^/    /')"
}

# stalwart_end ends every Stalwart, also the one of a setup that still runs
# after a signal that only ended the installer: nothing may write to the data
# while it moves. The setup itself has the same words in its arguments.
stalwart_end() {
  local words="$STALWART_BIN --config"
  [ ! -e "$UNIT_DIR/$STALWART_UNIT" ] || systemctl stop "$STALWART_UNIT"
  pkill -TERM -f -- "$words"
  for _ in $(seq 1 120); do
    pgrep -f -- "$words" >/dev/null || return 0
    sleep 1
  done
  pkill -KILL -f -- "$words"
}

# stalwart_left is the EXIT trap of a run that stopped the mail server. It
# goes on when the terminal it writes to is gone.
stalwart_left() {
  [ "$STALWART_UNSETTLED" = yes ] || return 0
  set +e
  trap '' HUP INT TERM PIPE
  stalwart_end
  # Up to 400 MB, if it was a full disk that ended the run.
  rm -rf -- "$PREFIX"/.stalwart.* "$STALWART_BIN.new"
  stalwart_settle
  printf '\ninstall.sh: %s\n  Why: %s\n  What to do: %s\n' "This run ended while the mail server was stopped for a change." \
    "An error (its message is above) or a signal, such as that of a lost SSH connection, ended it. $STALWART_NOW" \
    "Put the cause right (for a full disk: df -h $PREFIX $STALWART_DATA), then run this again." >&2
  rm -rf --one-file-system -- "$STALWART_OLD_DATA.partial"
}

# label_stalwart gives both programs the SELinux type bin_t, for the reason
# label_programs gives: systemd would run them in its own domain otherwise.
label_stalwart() {
  local spec="$STALWART_BIN(-backups)?"
  if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled &&
    ! semanage fcontext -l -C 2>/dev/null | awk '{print $1}' | grep -qxF -- "$spec"; then
    semanage fcontext -a -t bin_t "$spec"
    changed "SELinux file type bin_t recorded for the mail server's programs"
    STALWART_RESTART=yes
  fi
  relabel "$STALWART_BIN" "$STALWART_BACKUPS_BIN"
}

# stalwart_openssl_config: the extensions of each certificate below. The
# mail host is a checked host name (check_mail_host).
stalwart_openssl_config() {
  cat <<CONF
[req]
distinguished_name = name
prompt = no
[name]
CN = Sifruno mail server
[ca]
basicConstraints = critical,CA:TRUE,pathlen:0
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
[mgmt]
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = DNS:stalwart.sifruno.internal
[client]
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature
extendedKeyUsage = clientAuth
subjectAltName = DNS:broker.sifruno.internal
[mail]
basicConstraints = critical,CA:FALSE
keyUsage = critical,digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = DNS:$MAIL_HOST
CONF
}

# stalwart_pair CERT KEY PURPOSE: whether the certificate is signed by the
# CA in MAIL_ETC, fits the key, and lasts another year.
stalwart_pair() {
  openssl verify -CAfile "$MAIL_ETC/ca.pem" -purpose "$3" "$1" >/dev/null 2>&1 &&
    openssl x509 -in "$1" -noout -checkend 31536000 >/dev/null 2>&1 &&
    [ "$(openssl x509 -in "$1" -noout -pubkey 2>/dev/null)" = "$(openssl pkey -in "$2" -pubout 2>/dev/null)" ]
}

# The management port's certificates: a CA made for it alone, Stalwart's
# server certificate and the broker's client certificate, for ten years. The
# CA's key signs those two and is then gone with the folder it was made in
# (memory, not disk): nobody can make a second client certificate from a copy
# of this server's disk. A renewal needs no key either, as both ends are on
# this server: a run in the last year, or one that finds a file missing or
# not fitting, makes all of them again.
step_stalwart_tls() {
  local work name
  # A run that was cut off here left the CA's key behind.
  rm -rf -- "$STALWART_WORK".*
  if cmp -s "$MAIL_ETC/ca.pem" "$STALWART_TLS/ca.pem" &&
    stalwart_pair "$STALWART_TLS/mgmt.pem" "$STALWART_TLS/mgmt.key" sslserver &&
    stalwart_pair "$MAIL_ETC/client.pem" "$MAIL_ETC/client.key" sslclient &&
    openssl x509 -in "$MAIL_ETC/ca.pem" -noout -checkend 31536000 >/dev/null 2>&1; then
    echo "The management port's certificates are in place"
  else
    work="$(mktemp -d "$STALWART_WORK.XXXXXX")"
    if ! stalwart_make_certs "$work"; then
      rm -rf -- "$work"
      die "The mail server's management certificates could not be made." \
        "openssl failed (its message is above). They are what lets the broker, and nobody else, manage the mail server." \
        "Put right what openssl reports, then run this again."
    fi
    for name in mgmt.pem mgmt.key ca.pem; do
      if put_file root "$STALWART_USER" 0640 "$work/$name" "$STALWART_TLS/$name"; then :; fi
    done
    for name in client.pem client.key ca.pem; do
      if put_file root root 0600 "$work/$name" "$MAIL_ETC/$name"; then :; fi
    done
    rm -rf -- "$work"
    # The broker may hold the old ones.
    STALWART_RESTART=yes
    RESTART_NEEDED=yes
    changed "certificates made for the mail server's management port (10 years; the CA's key was not kept)"
  fi
  stalwart_mail_cert
  relabel -R "$STALWART_TLS" "$MAIL_ETC"
}

stalwart_make_certs() { # stalwart_make_certs WORK
  local work="$1" name
  (
    umask 077
    stalwart_openssl_config > "$work/openssl.cnf"
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -sha256 -days 3650 \
      -config "$work/openssl.cnf" -extensions ca -subj "/CN=Sifruno mail management CA" \
      -keyout "$work/ca.key" -out "$work/ca.pem" 2>&1 || exit 1
    for name in mgmt:stalwart client:broker; do
      openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -sha256 \
        -config "$work/openssl.cnf" -subj "/CN=${name#*:}.sifruno.internal" \
        -keyout "$work/${name%:*}.key" -out "$work/${name%:*}.csr" 2>&1 || exit 1
      openssl x509 -req -in "$work/${name%:*}.csr" -CA "$work/ca.pem" -CAkey "$work/ca.key" \
        -set_serial "0x$(openssl rand -hex 16)" -sha256 -days 3650 \
        -extfile "$work/openssl.cnf" -extensions "${name%:*}" -out "$work/${name%:*}.pem" 2>&1 || exit 1
    done
  ) > "$work/log" || { cat "$work/log" >&2; return 1; }
}

# The mail host's certificate: one file, the chain and then its key. The
# first one is self-signed; the panel replaces it with one from Let's
# Encrypt, so a file that covers the mail host is never touched here.
stalwart_mail_cert() {
  local work file="$STALWART_TLS/mail.pem"
  if [ -f "$file" ] && [ ! -L "$file" ] && openssl pkey -in "$file" -noout 2>/dev/null &&
    openssl x509 -in "$file" -noout -checkhost "$MAIL_HOST" 2>/dev/null | grep -q ' does match certificate'; then
    if [ "$(stat -c '%U:%G %a' "$file")" != "root:$STALWART_USER 640" ]; then
      chown "root:$STALWART_USER" "$file"
      chmod 0640 "$file"
      changed "owner and mode of $file put right"
    fi
    echo "The mail host's certificate covers $MAIL_HOST and is kept"
    return 0
  fi
  work="$(mktemp -d "$STALWART_WORK.XXXXXX")"
  if ! (
    umask 077
    stalwart_openssl_config > "$work/openssl.cnf"
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -sha256 -days 3650 \
      -config "$work/openssl.cnf" -extensions mail -subj "/CN=Sifruno mail server (self-signed)" \
      -keyout "$work/key" -out "$work/cert" 2> "$work/log" || { cat "$work/log" >&2; exit 1; }
    cat "$work/cert" "$work/key" > "$work/mail.pem"
  ); then
    rm -rf -- "$work"
    die "The mail server's first certificate could not be made." \
      "openssl failed (its message is above). Without one, mail apps cannot connect." \
      "Put right what openssl reports, then run this again."
  fi
  if put_file root "$STALWART_USER" 0640 "$work/mail.pem" "$file"; then :; fi
  rm -rf -- "$work"
  STALWART_RESTART=yes
  changed "a self-signed certificate made for $MAIL_HOST in $file, until the panel has one from Let's Encrypt"
}

# What the settings in Stalwart's database came from. The file MAIL_ETC/setup
# holds this line once they are all in place, so a run that finds it there
# leaves the mail server alone, and one that does not (a first run, one that
# was cut off, another mail host, another address, another release) sets
# them. The file is there, with or without the line, once they were complete
# a first time.
stalwart_setup_id() {
  printf '%s %s %s %s %s\n' "$STALWART_VERSION" "$MAIL_HOST" "$STALWART_RULES_SHA256" \
    "$(sha256sum "$HERE/email/stalwart-setup.py" | cut -d' ' -f1)" "$(own_ips)"
}

# own_ips prints the addresses the websites' own mail reaches the mail server
# from, with commas between them: the default route's, and the public one
# (--public-ip) where that is another, as behind NAT.
own_ips() {
  local route
  route="$(ip -4 -o route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p')" || route=""
  if [ -z "$route" ] || [ "$route" = "$PUBLIC_IP" ]; then
    printf '%s\n' "$PUBLIC_IP"
  else
    printf '%s\n' "$route${PUBLIC_IP:+,$PUBLIC_IP}"
  fi
}

# stalwart_setup_due has the settings looked at again.
stalwart_setup_due() {
  [ ! -e "$MAIL_ETC/setup" ] || : > "$MAIL_ETC/setup"
}

step_stalwart_setup() {
  # The settings are gone with the data folder, whatever the file says.
  if dir_fresh "$STALWART_DATA"; then
    rm -f -- "$MAIL_ETC/setup"
  fi
  if [ -s "$MAIL_ETC/api.key" ] && [ -s "$MAIL_ETC/settings.key" ] && [ "$(cat "$MAIL_ETC/setup" 2>/dev/null)" = "$(stalwart_setup_id)" ]; then
    echo "The mail server's settings are this release's; not touched"
    return 0
  fi
  stalwart_setup
}

# stalwart_setup [--new-key] stops the mail server and runs stalwart-setup.py
# in a network namespace of its own (that file says why).
stalwart_setup() {
  local out
  stalwart_setup_due
  stalwart_stop
  if ! out="$(unshare --net -- /usr/bin/python3 -I "$HERE/email/stalwart-setup.py" setup \
    --binary "$STALWART_BIN" --config "$STALWART_ETC/config.json" --user "$STALWART_USER" --tls "$STALWART_TLS" \
    --mail-host "$MAIL_HOST" --rules "$STALWART_RULES" --backups "$STALWART_BACKUPS" \
    --own-ips "$(own_ips)" --settings-key-file "$MAIL_ETC/settings.key" --key-file "$MAIL_ETC/api.key" "$@" 2>&1)"; then
    stalwart_failed "The mail server's settings could not be set." \
      "Stalwart did not start for its setup, or refused a setting." "$out"
  fi
  if [ -n "$out" ]; then
    printf '%s\n' "$out"
    # The broker may hold the old key.
    RESTART_NEEDED=yes
  fi
  relabel -R "$MAIL_ETC"
  install -o root -g root -m 0600 /dev/null "$MAIL_ETC/setup.new"
  stalwart_setup_id > "$MAIL_ETC/setup.new"
  mv -f -- "$MAIL_ETC/setup.new" "$MAIL_ETC/setup"
  STALWART_RESTART=yes
  [ "$STALWART_CHANGE" != unchanged ] || STALWART_CHANGE="set up"
  changed "the mail server's settings set for $MAIL_HOST"
}

# The mail server's unit. It may open ports below 1024 and nothing else that
# needs a privilege, sees no home folder, and writes its two folders only.
# MemoryHigh makes it give memory back before MemoryMax ends it, so a flood
# of mail cannot take the websites' and the database's memory; Stalwart
# sizes its caches by the same limit.
stalwart_unit() {
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Stalwart mail server (Sifruno's email hosting)
After=network-online.target
Wants=network-online.target
# On an empty folder Stalwart would start with its own default ports.
AssertDirectoryNotEmpty=$STALWART_DATA
StartLimitIntervalSec=300
StartLimitBurst=5

[Service]
Type=simple
User=$STALWART_USER
Group=$STALWART_USER
WorkingDirectory=$STALWART_DATA
ExecStart=$STALWART_BIN --config $STALWART_ETC/config.json
Restart=on-failure
RestartSec=5
TimeoutStopSec=120
LimitNOFILE=65536
TasksMax=1024
MemoryHigh=40%
MemoryMax=50%
UMask=0077
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=$STALWART_DATA $STALWART_BACKUPS
InaccessiblePaths=-/etc/sifruno -$BROKER_STATE -$PANEL_HOME
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectProc=invisible
ProtectHostname=yes
ProtectClock=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
RemoveIPC=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources

[Install]
WantedBy=multi-user.target
UNIT
}

# Before Stalwart's own nightly copy at 03:00 (server time).
stalwart_backups_service() {
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Make room for the nightly copy of the mail

[Service]
Type=oneshot
User=$STALWART_USER
Group=$STALWART_USER
ExecStart=$STALWART_BACKUPS_BIN $STALWART_DATA $STALWART_BACKUPS
Nice=10
UMask=0077
CapabilityBoundingSet=
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=$STALWART_BACKUPS
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
PrivateNetwork=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native
UNIT
}

stalwart_backups_timer() {
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Make room for the nightly copy of the mail, before 03:00

[Timer]
OnCalendar=*-*-* 02:30:00
AccuracySec=1min

[Install]
WantedBy=timers.target
UNIT
}

# stalwart_ports_missing prints the ports the stalwart user does not listen
# on yet, and those another user listens on.
stalwart_ports_missing() {
  local uid port sockets
  uid="$(id -u "$STALWART_USER")"
  sockets="$(ss -Hltne 2>/dev/null)" || sockets=""
  for port in "${MAIL_PORTS[@]/#/0.0.0.0:}" "$STALWART_API_LISTEN"; do
    printf '%s\n' "$sockets" | awk -v at="$port" -v uid="uid:$uid" \
      '$4 == at { for (i = 5; i <= NF; i++) if ($i == uid) found = 1 } END { exit !found }' || printf '%s\n' "$port"
  done
  mail_port_squatters | awk '{ print $4 " (held by another program)" }'
}

# stalwart_check waits for the ports and then asks as the broker does.
# Answers 0 when all is well, 3 when only the API key is refused, and 1 with
# the reason in STALWART_WRONG otherwise.
STALWART_WRONG=""
stalwart_check() {
  local pid missing variables status=0
  for _ in $(seq 1 120); do
    missing="$(stalwart_ports_missing)"
    [ -n "$missing" ] || break
    ! systemctl is-failed --quiet "$STALWART_UNIT" || break
    sleep 1
  done
  if [ -n "$missing" ]; then
    STALWART_WRONG="It does not listen on: $(printf '%s\n' "$missing" | join_words).
$(journalctl -u "$STALWART_UNIT" -n 20 --no-pager -o cat 2>&1)"
    return 1
  fi
  pid="$(systemctl show -p MainPID --value "$STALWART_UNIT")"
  # An administrator from the environment would pass every check, on every port.
  if ! variables="$(tr '\0' '\n' < "/proc/$pid/environ")"; then
    STALWART_WRONG="It stopped right after its start."
    return 1
  fi
  if [[ $'\n'"$variables" == *$'\n'STALWART_RECOVERY* ]]; then
    STALWART_UNSAFE=yes
    STALWART_WRONG="Its environment has a STALWART_RECOVERY variable, which opens an administrator past every check. Take it out of the unit's drop-ins (systemctl cat $STALWART_UNIT)."
    return 1
  fi
  STALWART_WRONG="$(/usr/bin/python3 -I "$HERE/email/stalwart-setup.py" check --mail-dir "$MAIL_ETC" 2>&1)" || status=$?
  return "$status"
}

stalwart_run() {
  if ! systemctl is-active --quiet "$STALWART_UNIT"; then
    stalwart_start || return 1
    changed "$STALWART_UNIT started"
  elif [ "$STALWART_RESTART" = yes ]; then
    systemctl restart "$STALWART_UNIT" || stalwart_start || return 1
    changed "$STALWART_UNIT restarted with the new files"
  fi
  STALWART_RESTART=no
}

step_stalwart_start() {
  local units="$UNITS_WRITTEN" unit holders older status=0 again=()
  # UNITS_WRITTEN restarts the panel and the broker, which these do not need.
  UNITS_WRITTEN=no
  write_unit "$STALWART_UNIT" "$(stalwart_unit)"
  [ "$UNITS_WRITTEN" = no ] || STALWART_RESTART=yes
  write_unit "$STALWART_BACKUPS_UNIT.service" "$(stalwart_backups_service)"
  write_unit "$STALWART_BACKUPS_UNIT.timer" "$(stalwart_backups_timer)"
  [ "$UNITS_WRITTEN" = no ] || systemctl daemon-reload
  UNITS_WRITTEN="$units"
  for unit in "$STALWART_UNIT" "$STALWART_BACKUPS_UNIT.timer"; do
    if ! systemctl is-enabled --quiet "$unit" 2>/dev/null; then
      systemctl enable "$unit"
      changed "$unit enabled"
    fi
  done
  systemctl is-active --quiet "$STALWART_BACKUPS_UNIT.timer" || systemctl start "$STALWART_BACKUPS_UNIT.timer"
  holders="$(mail_port_squatters)"
  [ -z "$holders" ] || die "Another program took a port the mail server needs: $(printf '%s\n' "$holders" | awk '{print $4, $6}' | paste -sd ';' -)." \
    "The installer never stops a program it did not install, and the mail server was not started." \
    "Stop that program, then run this again."
  if stalwart_run; then stalwart_check || status=$?; else status=1; fi
  if [ "$status" -eq 3 ] || [ "$status" -eq 4 ]; then
    # 3: a saved key is not one this Stalwart knows: make new ones, once.
    # 4: somebody turned Exchange on, with which the key for the mailboxes'
    # settings would open every mailbox: set the settings again, once.
    if [ "$status" -eq 3 ]; then again=(--new-key); else echo "$STALWART_WRONG. It is turned off again."; fi
    status=0
    stalwart_setup "${again[@]}"
    if stalwart_run; then stalwart_check || status=$?; else status=1; fi
  fi
  if [ "$status" -ne 0 ]; then
    stalwart_failed "The mail server does not work as it must." \
      "After its start, its ports, its management port's certificate check, Exchange or the broker's API keys were not right." \
      "${STALWART_WRONG:-systemctl could not start $STALWART_UNIT}"
  fi
  STALWART_UNSETTLED=no
  if [ -e "$STALWART_UPGRADING" ]; then
    rm -f -- "$STALWART_UPGRADING"
    echo "The mail server runs Stalwart $STALWART_VERSION.$([ ! -d "$STALWART_OLD_DATA" ] || printf ' %s' "The older version's data stays in $STALWART_OLD_DATA$([ ! -e "$STALWART_OLD_BIN" ] || printf ' and its program in %s' "$STALWART_OLD_BIN") until the next update; remove them earlier if you need the room.")"
  fi
  older="$(stalwart_older)"
  [ -z "$older" ] || echo "${older# }"
  echo "The mail server listens on $(printf '%s\n' "${MAIL_PORTS[@]}" | join_words) as $STALWART_USER; $STALWART_API_LISTEN takes the broker's certificate and keys, and nobody without them"
}

# ------------------------------------------------------------------ webmail

# The Roundcube version in the webmail folder, or nothing.
webmail_installed() {
  sed -n "s/^define('RCMAIL_VERSION', '\([0-9.]*\)');.*/\1/p" "$WEBMAIL_DIR/program/include/iniset.php" 2>/dev/null || true
}

# The sha256 of Roundcube's own files in DIR, Sifruno's left out, as for
# phpMyAdmin (pma_tree_sha256).
webmail_tree_sha256() { # webmail_tree_sha256 DIR
  (cd "$1" && find . \( -path ./config/config.inc.php -o -path ./sifruno -o -path ./plugins/sifruno_signin \) -prune -o -type f -print0 |
    LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1)
}

webmail_user() {
  local uid
  if ! id "$WEBMAIL_USER" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "$WEBMAIL_STATE" --no-create-home --shell /usr/sbin/nologin "$WEBMAIL_USER"
    changed "system user $WEBMAIL_USER created for webmail's PHP"
  fi
  uid="$(id -u "$WEBMAIL_USER")"
  if [ "$uid" -eq 0 ] || { [ "$uid" -ge 20000 ] && [ "$uid" -le 60000 ]; } || [ "$(id -G "$WEBMAIL_USER")" != "$(id -g "$WEBMAIL_USER")" ]; then
    die "The user $WEBMAIL_USER (ID $uid, groups: $(id -Gn "$WEBMAIL_USER")) cannot run webmail." \
      "Webmail's PHP runs as its own system user: not root, outside the hosting accounts' IDs 20000 to 60000, and in no other group, so it can open no website's files." \
      "Remove that user, or give it only its own group, then run this again."
  fi
}

# Webmail's folders, the mail host's name and Roundcube's secret.
webmail_settings() {
  local folder name key="$WEBMAIL_ETC/des_key"
  ensure_dir root "$WEBMAIL_USER" 0750 "$WEBMAIL_ETC"
  if [ ! -s "$key" ] || [ -L "$key" ]; then
    # 32 random bytes as hex, never a command argument. It encrypts the
    # passwords of open sessions, so a new one only ends those.
    rm -f -- "$key.new"
    install -o root -g "$WEBMAIL_USER" -m 0640 /dev/null "$key.new"
    od -An -tx1 -N32 /dev/urandom | tr -d ' \n' > "$key.new"
    mv -f -- "$key.new" "$key"
    changed "webmail's secret made in $key"
  elif [ "$(stat -c '%U:%G %a' "$key")" != "root:$WEBMAIL_USER 640" ]; then
    chown root:"$WEBMAIL_USER" "$key"
    chmod 0640 "$key"
    changed "$key set to root:$WEBMAIL_USER 640"
  fi
  name="$(mktemp)"
  printf '%s\n' "$MAIL_HOST" > "$name"
  if put_file root "$WEBMAIL_USER" 0640 "$name" "$WEBMAIL_ETC/mail_host"; then
    changed "webmail's name $MAIL_HOST written in $WEBMAIL_ETC/mail_host"
  fi
  rm -f -- "$name"
  ensure_dir root root 0755 "$WEBMAIL_STATE"
  for folder in db tmp logs backups; do
    ensure_dir "$WEBMAIL_USER" "$WEBMAIL_USER" 0700 "$WEBMAIL_STATE/$folder"
  done
  relabel "$WEBMAIL_ETC" "$key" "$WEBMAIL_ETC/mail_host" "$WEBMAIL_STATE" "$WEBMAIL_STATE"/{db,tmp,logs,backups}
}

# Sifruno's files in Roundcube's folder DIR. Answers true when it wrote one.
webmail_own_files() { # webmail_own_files DIR
  local file target folder wrote=no
  for folder in sifruno plugins/sifruno_signin plugins/sifruno_signin/localization; do
    [ -d "$1/$folder" ] || install -d -o root -g root -m 0755 "$1/$folder"
  done
  for file in "${WEBMAIL_OWN_FILES[@]}"; do
    case "$file" in
      config.inc.php) target="$1/config/$file" ;;
      sifruno_signin/*) target="$1/plugins/$file" ;;
      *) target="$1/sifruno/$file" ;;
    esac
    if put_file root root 0644 "$HERE/webmail/$file" "$target"; then wrote=yes; fi
    # Bash does not stop at an error in a function that an "if" calls.
    cmp -s "$HERE/webmail/$file" "$target" || die "$target could not be written." \
      "Webmail does not run safely without each of Sifruno's files (the message above says what went wrong)." \
      "Check that the disk has room (df -h $1), then run this again."
  done
  [ "$wrote" = yes ]
}

# Makes and brings up to date the databases for the Roundcube in DIR, as
# webmail's user. Its last line says why when it fails, and then the
# databases are as they were.
webmail_database() { # webmail_database DIR
  local what said line
  for what in make upgrade; do
    said="$(cd / && setpriv --reuid="$WEBMAIL_USER" --regid="$WEBMAIL_USER" --clear-groups --no-new-privs \
      env -i PATH=/usr/bin:/bin "$WEBMAIL_PHP" "$1/sifruno/database.php" "$what")" || return 1
    while IFS= read -r line; do
      [ -z "$line" ] || changed "webmail: $line"
    done <<<"$said"
  done
}

# Whether the databases in place are not yet of the Roundcube in DIR.
webmail_database_old() { # webmail_database_old DIR
  local file newest=0 schema
  [ -e "$WEBMAIL_STATE/db/roundcube.db" ] || return 1
  for file in "$1"/SQL/sqlite/*.sql; do
    file="$(basename "$file" .sql)"
    [ "$file" -le "$newest" ] || newest="$file"
  done
  schema="$(cd / && setpriv --reuid="$WEBMAIL_USER" --regid="$WEBMAIL_USER" --clear-groups --no-new-privs \
    env -i PATH=/usr/bin:/bin "$WEBMAIL_PHP" "$1/sifruno/database.php" schema)" || return 0
  [ "$schema" != "$newest" ]
}

# Closes webmail for the change of its files and database. A page that is
# being made gets a few seconds to finish, so nothing it saves is lost.
webmail_pause() {
  install -o root -g "$WEBMAIL_USER" -m 0640 /dev/null "$WEBMAIL_PAUSED"
  sleep 5
}

webmail_database_failed() { # webmail_database_failed
  rm -rf -- "$WEBMAIL_DIR.new"
  rm -f -- "$WEBMAIL_PAUSED"
  die "Webmail's database could not be made or changed for Roundcube $WEBMAIL_VERSION." \
    "Roundcube's own program for it failed (its message is above). Webmail's files and its database are as they were before this run." \
    "Check that the disk has room (df -h $WEBMAIL_STATE), then run this again; if it fails the same way, report it with the installer's output."
}

# Roundcube's files: root's, read-only, exactly the pinned release. A new
# release is put together beside the old one, the database is changed on a
# copy, and both take the old ones' places only when all of it worked.
webmail_files() {
  local work plugin from had=no
  ensure_dir root root 0755 "$PREFIX"
  if [ -d "$WEBMAIL_DIR" ] && [ ! -L "$WEBMAIL_DIR" ] && [ "$(webmail_tree_sha256 "$WEBMAIL_DIR")" = "$WEBMAIL_TREE_SHA256" ] &&
    [ -z "$(find "$WEBMAIL_DIR" \( -type l -o ! -user root -o -perm /022 \) -print -quit)" ]; then
    # Left by a run that was cut off after the new files took its place.
    rm -rf -- "$WEBMAIL_DIR.old"
    if webmail_own_files "$WEBMAIL_DIR"; then
      relabel -R "$WEBMAIL_DIR"
      changed "Sifruno's files for webmail written in $WEBMAIL_DIR"
    fi
    return 0
  fi
  from="https://github.com/roundcube/roundcubemail/releases/download/${WEBMAIL_VERSION}/roundcubemail-${WEBMAIL_VERSION}-complete.tar.gz"
  work="$(mktemp -d)"
  if ! curl -fsSL -o "$work/roundcube.tar.gz" "$from"; then
    rm -rf -- "$work"
    die "Roundcube $WEBMAIL_VERSION could not be downloaded for webmail." \
      "curl could not fetch $from (its message is above). Nothing of webmail was changed." \
      "Check the server's connection to github.com, then run this again."
  fi
  if [ "$(sha256sum "$work/roundcube.tar.gz" | cut -d' ' -f1)" != "$WEBMAIL_TARBALL_SHA256" ]; then
    rm -rf -- "$work"
    die "The download of Roundcube $WEBMAIL_VERSION does not match its pinned sha256." \
      "The installer uses only the exact file this release was built and tested with. Nothing of webmail was changed." \
      "Run this again; if it fails the same way, report it with the installer's output."
  fi
  mkdir -- "$work/tree"
  tar -xzf "$work/roundcube.tar.gz" -C "$work/tree" --strip-components=1 --no-same-owner --no-same-permissions
  # Roundcube's own installer is a web page that shows and writes settings.
  rm -rf -- "$work/tree/installer" "$work/tree/public_html/installer.php"
  for plugin in "$work"/tree/plugins/*; do
    [[ " ${WEBMAIL_PLUGINS[*]} " == *" ${plugin##*/} "* ]] || rm -rf -- "$plugin"
  done
  if [ "$(webmail_tree_sha256 "$work/tree")" != "$WEBMAIL_TREE_SHA256" ] || [ -n "$(find "$work/tree" ! -type f ! -type d -print -quit)" ]; then
    rm -rf -- "$work"
    die "The unpacked Roundcube $WEBMAIL_VERSION does not match its pinned list of files." \
      "Webmail runs only the exact files this release was built for. Nothing of webmail was changed." \
      "Run this again; if it fails the same way, report it with the installer's output."
  fi
  rm -rf -- "$WEBMAIL_DIR.new" "$WEBMAIL_DIR.old"
  mv -- "$work/tree" "$WEBMAIL_DIR.new"
  rm -rf -- "$work"
  chown -R root:root "$WEBMAIL_DIR.new"
  chmod -R u=rwX,go=rX "$WEBMAIL_DIR.new"
  webmail_own_files "$WEBMAIL_DIR.new" || true
  if [ -e "$WEBMAIL_DIR" ]; then
    had=yes
    webmail_pause
  fi
  webmail_database "$WEBMAIL_DIR.new" || webmail_database_failed
  if [ "$had" = yes ]; then
    mv -- "$WEBMAIL_DIR" "$WEBMAIL_DIR.old"
  fi
  mv -- "$WEBMAIL_DIR.new" "$WEBMAIL_DIR"
  relabel -R "$WEBMAIL_DIR"
  rm -f -- "$WEBMAIL_PAUSED"
  rm -rf -- "$WEBMAIL_DIR.old"
  changed "webmail: Roundcube $WEBMAIL_VERSION installed in $WEBMAIL_DIR (root's, read-only)"
}

# The server-level fragment httpd_config.conf includes. It has no listener:
# the broker maps the mail host to this vhost on its listeners for 80 and 443,
# while its unit has --webmail-host.
webmail_ols_server() {
  cat <<CONF
# Written by Sifruno's installer (install.sh); a new run puts it back.
# Webmail (Roundcube). The host broker maps the mail server's name to it.

virtualhost $WEBMAIL_VHOST {
  vhRoot                  $WEBMAIL_DIR/
  configFile              $WEBMAIL_VHCONF_DIR/vhconf.conf
  allowSymbolLink         0
  enableScript            1
  restrained              1
  setUIDMode              2
  user                    $WEBMAIL_USER
  group                   $WEBMAIL_USER
}
CONF
}

# Webmail's vhost: Roundcube's public_html alone, with a PHP of its own as
# $WEBMAIL_USER that is held to webmail's folders and opens no URL as a file
# (its connections to the mail server are sockets, which that leaves alone).
# Only index.php and static.php run; every other path is refused. There is no
# access log: a search and a message's number are in the query string.
#
# Every rewrite rule comes after the one for the certificate's challenge,
# which is answered over plain http; everything else goes to https.
#
# The content policy lets Roundcube run (it has scripts in its pages and
# uses eval) and shows pictures of a message once the reader asks for them.
# It is added, not set, so the stricter one Roundcube sends with an
# attachment counts too. It may hold no comma: OpenLiteSpeed splits there.
webmail_ols_vhost() {
  cat <<CONF
# Written by Sifruno's installer (install.sh); a new run puts it back.
docRoot                   $WEBMAIL_DIR/public_html/

index  {
  useServer               0
  indexFiles              index.php
  autoIndex               0
}

errorlog $WEBMAIL_LOG_DIR/error.log {
  useServer               0
  logLevel                WARN
  rollingSize             10M
  keepDays                30
}

accesslog $WEBMAIL_LOG_DIR/access.log {
  useServer               2
}

vhssl  {
  keyFile                 $STALWART_TLS/mail.pem
  certFile                $STALWART_TLS/mail.pem
  certChain               1
}

extprocessor $WEBMAIL_VHOST {
  type                    lsapi
  address                 uds://tmp/lshttpd/$WEBMAIL_VHOST.sock
  maxConns                8
  env                     PHP_LSAPI_CHILDREN=8
  env                     LSAPI_AVOID_FORK=200M
  initTimeout             60
  retryTimeout            0
  persistConn             1
  respBuffer              0
  autoStart               2
  path                    $LSWS/lsphp83/bin/lsphp
  backlog                 100
  instances               1
  runOnStartUp            0
  extUser                 $WEBMAIL_USER
  extGroup                $WEBMAIL_USER
  priority                0
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           500
  procHardLimit           500
}

scripthandler  {
  add                     lsapi:$WEBMAIL_VHOST php
}

phpIniOverride  {
php_admin_value open_basedir "$WEBMAIL_DIR/:$WEBMAIL_STATE/:$WEBMAIL_ETC/"
php_admin_value upload_tmp_dir "$WEBMAIL_STATE/tmp"
php_admin_value sys_temp_dir "$WEBMAIL_STATE/tmp"
php_admin_flag allow_url_fopen off
php_admin_value upload_max_filesize 25M
php_admin_value post_max_size 30M
php_admin_value memory_limit 256M
php_admin_value max_execution_time 300
php_admin_flag display_errors off
php_admin_flag display_startup_errors off
php_admin_flag log_errors on
php_admin_value error_log "$WEBMAIL_STATE/logs/php-error.log"
}

context /.well-known/acme-challenge/ {
  location                $ACME_DIR/
  allowBrowse             1
  autoIndex               0
  forceType               text/plain
  rewrite  {
    enable                0
  }
}

context / {
  location                \$DOC_ROOT/
  allowBrowse             1
  extraHeaders            <<<END_extraHeaders
Header set X-Content-Type-Options nosniff
Header set Referrer-Policy same-origin
Header set X-Robots-Tag noindex
Header unset X-Powered-By
Header add Content-Security-Policy "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; media-src 'self' data: blob: https: http:; font-src 'self' data:; frame-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"
  END_extraHeaders
}

rewrite  {
  enable                  1
  autoLoadHtaccess        0
  rules                   <<<END_rules
RewriteRule ^/?\.well-known/acme-challenge/ - [L]
RewriteCond %{HTTPS} !on
RewriteRule ^/?(.*)$ https://$MAIL_HOST/\$1 [R=301,L]
RewriteRule (^|/)\. - [F,L]
RewriteRule ^/?((index\.php)?|static\.php/.+)$ - [L]
RewriteRule .* - [F,L]
  END_rules
}
$(waf_off_block)
CONF
}

webmail_openlitespeed() {
  ols_own_vhost "webmail's vhost for $MAIL_HOST" "$WEBMAIL_OLS_CONF" "$WEBMAIL_VHCONF_DIR" "$WEBMAIL_LOG_DIR" \
    "$(webmail_ols_server)" "$(webmail_ols_vhost)"
}

# The daily work: a copy of the address books, which exist nowhere else, then
# Roundcube's own clean-up of ended sessions, caches and deleted entries.
webmail_clean_service() {
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Copy webmail's address books and remove what it no longer needs
# The installer is changing the database.
ConditionPathExists=!$WEBMAIL_PAUSED

[Service]
Type=oneshot
User=$WEBMAIL_USER
Group=$WEBMAIL_USER
ExecStart=$WEBMAIL_PHP $WEBMAIL_DIR/sifruno/database.php daily
ExecStart=$WEBMAIL_PHP $WEBMAIL_DIR/bin/gc.sh
ExecStart=$WEBMAIL_PHP $WEBMAIL_DIR/bin/cleandb.sh 7
Nice=10
UMask=0077
CapabilityBoundingSet=
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=$WEBMAIL_STATE
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
PrivateNetwork=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictNamespaces=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native
UNIT
}

webmail_clean_timer() {
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Copy webmail's address books and clean up every day at 03:40

[Timer]
OnCalendar=*-*-* 03:40:00
# A server that was off then makes the copy after its start.
Persistent=true

[Install]
WantedBy=timers.target
UNIT
}

webmail_timer() {
  local units="$UNITS_WRITTEN" timer="$WEBMAIL_CLEAN_UNIT.timer"
  # UNITS_WRITTEN restarts the panel and the broker, which these do not need.
  UNITS_WRITTEN=no
  write_unit "$WEBMAIL_CLEAN_UNIT.service" "$(webmail_clean_service)"
  write_unit "$timer" "$(webmail_clean_timer)"
  [ "$UNITS_WRITTEN" = no ] || systemctl daemon-reload
  UNITS_WRITTEN="$units"
  if ! systemctl is-enabled --quiet "$timer" 2>/dev/null; then
    systemctl enable "$timer"
    changed "$timer enabled"
  fi
  systemctl is-active --quiet "$timer" || systemctl start "$timer"
}

step_webmail() {
  local missing installed
  missing="$(comm -23 <(printf '%s\n' ctype dom fileinfo filter iconv intl json mbstring openssl pdo pdo_sqlite session | sort) \
    <("$WEBMAIL_PHP" -m | tr '[:upper:]' '[:lower:]' | sort) | join_words)"
  [ -z "$missing" ] || die "The PHP for webmail lacks: $missing." \
    "Webmail runs on $WEBMAIL_PHP and keeps its address books in SQLite, so it needs each of these PHP extensions." \
    "Run dnf reinstall 'lsphp83*', check with $WEBMAIL_PHP -m, then run this again."
  webmail_user
  webmail_settings
  installed="$(webmail_installed)"
  if version_newer "$installed" "$WEBMAIL_VERSION"; then
    # After going back to an earlier Sifruno release. The database has the
    # newer Roundcube's schema, and nothing changes it back.
    log "Note: webmail stays Roundcube $installed with its database, which is newer than this release's $WEBMAIL_VERSION: an older Roundcube cannot work with it."
  else
    webmail_files
    # The files are right; an older database can be a copy that was put back.
    if webmail_database_old "$WEBMAIL_DIR"; then webmail_pause; fi
    webmail_database "$WEBMAIL_DIR" || webmail_database_failed
  fi
  # A run that was cut off can have left it.
  rm -f -- "$WEBMAIL_PAUSED"
  webmail_openlitespeed
  webmail_timer
  echo "Webmail is Roundcube $(webmail_installed), for https://$MAIL_HOST/"
}

step_acme() {
  # The panel (sifpanel) writes each challenge token here and every vhost
  # the broker renders serves /.well-known/acme-challenge/ from it. One
  # folder outside every home is safe to share: tokens are random. It keeps
  # /var/lib's SELinux label, which OpenLiteSpeed may read.
  ensure_dir "$PANEL_USER" "$PANEL_USER" 0755 "$ACME_DIR"
  relabel "$ACME_DIR"
  stat -c 'ACME challenge folder: %U %a %n' "$ACME_DIR"
}

step_lscache() {
  # OpenLiteSpeed makes each site's store here as root when it loads the
  # config and gives that folder alone to its user (2770). It never changes
  # this folder, unlike its own cachedata, which it gives to its user at
  # every start. So the folder stays root's and the broker can remove a
  # deleted site's store in it without following a link. 0711 lets
  # OpenLiteSpeed's user reach a store by name but not list them; a folder
  # OpenLiteSpeed made itself would be 0750, which its user cannot cross.
  # It keeps /var/lib's SELinux label: OpenLiteSpeed runs as
  # unconfined_service_t, which may write it.
  ensure_dir root root 0711 "$CACHE_DIR"
  relabel "$CACHE_DIR"
  stat -c 'LSCache stores folder: %U %a %n' "$CACHE_DIR"
  remove_old_cache_stores
}

# Earlier releases kept each site's store in OpenLiteSpeed's own cachedata,
# which belongs to OpenLiteSpeed's user. A store there that no config names
# any more is removed as that user, never as root, so a link put in its
# place reaches nothing that user could not delete anyway. A store a vhost
# still names is in use until the next website change rewrites every vhost
# with its store in CACHE_DIR; a later run removes it. The stores are listed
# before the config is read, so a store made meanwhile is left alone.
remove_old_cache_stores() {
  local old="$LSWS/cachedata" web_user named store
  local stores=() kept=0 removed=0 failed=0
  [ -d "$old" ] && [ ! -L "$old" ] || return 0
  for store in "$old"/sifruno-u*; do
    if [[ "${store##*/}" =~ ^sifruno-u[0-9a-f]{31}$ ]]; then
      stores+=("$store")
    fi
  done
  [ "${#stores[@]}" -gt 0 ] || return 0
  web_user="$(ols_user)"
  if ! id "$web_user" >/dev/null 2>&1; then
    log "Note: ${#stores[@]} cache store(s) of earlier releases are left in $old, because OpenLiteSpeed's user '$web_user' (from $OLS_CONF) is not a user on this server and they are removed only as that user. Fix the 'user' line in $OLS_CONF, then run this again."
    return 0
  fi
  # Every storagePath in OpenLiteSpeed's config, as an absolute path. A
  # config that cannot be read removes nothing: a store it names may be in
  # use.
  if ! named="$(find "$LSWS/conf" -type f -name '*.conf' -exec awk -v root="$LSWS" '
    $1 == "storagePath" {
      p = $2; sub(/^\$SERVER_ROOT/, root, p)
      if (p !~ /^\//) p = root "/" p
      sub(/\/+$/, "", p); print p
    }' {} +)"; then
    log "Note: ${#stores[@]} cache store(s) of earlier releases are left in $old, because OpenLiteSpeed's config in $LSWS/conf could not be read to see which are still in use (the error is above). Fix that, then run this again."
    return 0
  fi
  for store in "${stores[@]}"; do
    if printf '%s\n' "$named" | grep -qxF -- "$store"; then
      kept=$((kept + 1))
    elif (cd / && setpriv --reuid="$web_user" --regid="$(id -g "$web_user")" --clear-groups \
      --no-new-privs --inh-caps=-all --bounding-set=-all -- /usr/bin/rm -rf --one-file-system -- "$store"); then
      removed=$((removed + 1))
    else
      failed=$((failed + 1))
    fi
  done
  if [ "$removed" -gt 0 ]; then
    changed "$removed cache store(s) of deleted or moved sites removed from $old (as $web_user)"
  fi
  if [ "$kept" -gt 0 ]; then
    log "Note: $kept site(s) still use their cache store in $old. Their stores move to $CACHE_DIR at the next website change (any site's settings, a new site or a delete). Run this again after it to remove the old ones."
  fi
  if [ "$failed" -gt 0 ]; then
    log "Note: $failed cache store(s) in $old could not be removed as $web_user (the errors are above). They hold only cached pages of sites no config names. Check that $old and the stores belong to $web_user, then run this again."
  fi
}

KEPT_RELEASE=""
# Whether both services ran on the kept release when this run began. Only then
# is it known to work here, and a run that fails puts it back.
KEPT_WORKED=no
INTERRUPTED=no
# The exit status of a run that failed and went back to the kept release. The
# panel's Updates page knows it (web/src/lib/updates-api.ts).
readonly WENT_BACK=20
keep_previous_release() {
  [ -f "$BIN_DIR/sifruno" ] || return 0
  # A fresh install copies programs before layout and writes the panel unit
  # last. Never skip the copy if either writer has already saved data.
  if [[ ! -e $UNIT_DIR/$PANEL_UNIT && ! -L $UNIT_DIR/$PANEL_UNIT &&
        ! -e $INSTALL_OPTIONS && ! -L $INSTALL_OPTIONS &&
        ! -L $PANEL_STATE && ! -L $BROKER_STATE ]] &&
     broker_state_fresh && dir_fresh "$PANEL_STATE"; then
    log "Continuing an unfinished first install; no previous release to keep."
    return 0
  fi
  # Load only after verify_release checks the script against SHA256SUMS.
  # shellcheck source=/dev/null
  source "$HERE/bin/sifruno-rollback"
  step "Keep programs, UI, units, install options and panel and broker state in $RB_STORE (not websites, homes, databases or mail)" step_keep_release
}

step_keep_release() {
  local target rb_name=""
  # get.sh can unpack onto a noexec filesystem.
  target="$("$HERE/bin/sifruno" --version 2>/dev/null)" || target=unknown
  rb_lock
  if systemctl is-active --quiet "$BROKER_UNIT" && [ -S "$BROKER_SOCKET" ] &&
    systemctl is-active --quiet "$PANEL_UNIT" &&
    runs_installed "$BROKER_UNIT" hostbroker && runs_installed "$PANEL_UNIT" sifruno; then
    KEPT_WORKED=yes
  fi
  # shellcheck disable=SC2034 # read by the sourced rb_copy
  rb_worked=$KEPT_WORKED
  rb_snapshot "$target" update
  KEPT_RELEASE="$RB_STORE/${rb_name:?}"
  rb_prune
}

# runs_installed UNIT PROGRAM: whether UNIT runs the PROGRAM that is on disk.
# After a run that was stopped half way, or one with --no-start, the services
# still run the release from before while the files are the new one's, which
# has not shown that it starts.
runs_installed() {
  local pid
  pid="$(systemctl show -p MainPID --value "$1")" || return 1
  [[ $pid =~ ^[1-9][0-9]*$ ]] && cmp -s "/proc/$pid/exe" "$BIN_DIR/$2"
}

# room_for_programs refuses while nothing has changed when the disk cannot
# hold the new programs beside the old ones, and the old ones once more
# should this run have to put them back.
room_for_programs() {
  local need free
  need="$(du -scm -- "$HERE/bin" "$HERE/ui" | awk 'END { print $1 * 2 + 50 }')"
  free="$(df -Pm -- "$(dirname "$PREFIX")" | awk 'NR == 2 { print $4 }')"
  [ "$free" -ge "$need" ] || die "Only $free MiB are free where the programs go; this needs $need." \
    "The new programs stand beside the old ones for a moment, and the old ones must fit again if the new release does not start. Nothing was replaced." \
    "Free some space (df -h $(dirname "$PREFIX")), then run this again."
}

# go_back_when_it_fails: from here to the end of step_start the server has
# parts of two releases, so a run that fails there puts the kept one back
# instead of leaving a panel that cannot change anything. A run that somebody
# stops is left as it is, to be run again.
go_back_when_it_fails() {
  [ "$KEPT_WORKED" = yes ] && [ "$START" = yes ] || return 0
  trap update_failed EXIT
  trap 'INTERRUPTED=yes; exit 129' HUP
  trap 'INTERRUPTED=yes; exit 130' INT
  trap 'INTERRUPTED=yes; exit 143' TERM
}

update_works() { trap - EXIT HUP INT TERM; }

update_failed() {
  local status=$? name="${KEPT_RELEASE##*/}" old words
  trap - EXIT
  [ "$status" -ne 0 ] || return 0
  set +e
  # Nothing ends the way back half way, and it does not need the terminal.
  trap '' HUP INT TERM PIPE
  if [ "$INTERRUPTED" = yes ]; then
    # step_start may have stopped it for the broker's restart.
    if [ "$PANEL_WAITS" = yes ]; then systemctl start --no-block "$PANEL_UNIT" || true; fi
    printf '\ninstall.sh: %s\n  Why: %s\n  What to do: %s\n' "The update was stopped before it finished." \
      "A signal ended it, so the server has parts of two releases." \
      "Run this again to finish the update, or go back with $BIN_DIR/sifruno-rollback $name." >&2
    exit "$status"
  fi
  old="$("$KEPT_RELEASE/bin/sifruno" --version 2>/dev/null)"
  printf '\n==> Going back to %s, the release from before this update\n' "${old:-$name}"
  # The command takes the lock itself.
  exec 9<&-
  if words="$(/usr/bin/bash "$HERE/bin/sifruno-rollback" --after-failed-update "$name" 2>&1)"; then
    printf '%s\n' "$words"
    printf '\ninstall.sh: %s\n  Why: %s\n  What to do: %s\n' "The update failed, and this server is back on ${old:-the release from before it}." \
      "The new release could not be put in place or did not start; the messages above say what stopped it. Websites kept running, and the panel's records stayed." \
      "Nothing now. Report the messages above at https://github.com/CodeWithJuber/sifruno/issues, and update again once their cause is put right." >&2
    exit "$WENT_BACK"
  fi
  printf '%s\n' "$words" >&2
  printf '\ninstall.sh: %s\n  Why: %s\n  What to do: %s\n' "The update failed, and so did going back to ${old:-the release from before it}." \
    "The messages above say what stopped each. Websites keep running without the panel." \
    "Put the cause right, then go back with $BIN_DIR/sifruno-rollback $name. If that release cannot read the records the new one wrote, add --restore-state before the name: it also puts back the records from just before this update." >&2
  # A command that ended with the same status does not mean that it went back.
  [ "$status" -ne "$WENT_BACK" ] || status=1
  exit "$status"
}

step_programs() {
  local name
  room_for_programs
  go_back_when_it_fails
  ensure_dir root root 0755 "$PREFIX"
  ensure_dir root root 0755 "$BIN_DIR"
  for name in "${PROGRAMS[@]}"; do
    if cmp -s "$HERE/bin/$name" "$BIN_DIR/$name" && [ "$(stat -c '%U:%G %a' "$BIN_DIR/$name")" = "root:root 755" ]; then
      continue
    fi
    # install unlinks the old file first, so a running program keeps its
    # copy until the unit restarts.
    install -o root -g root -m 0755 "$HERE/bin/$name" "$BIN_DIR/$name"
    changed "program $BIN_DIR/$name installed"
    RESTART_NEEDED=yes
  done
  if [ ! -d "$UI_DIR" ] || ! diff -rq "$HERE/ui" "$UI_DIR" >/dev/null 2>&1; then
    # Built asset names change with every build, so the folder is swapped
    # whole instead of copied over.
    rm -rf -- "$UI_DIR.new" "$UI_DIR.old"
    cp -R -- "$HERE/ui" "$UI_DIR.new"
    chown -R root:root "$UI_DIR.new"
    chmod -R u=rwX,go=rX "$UI_DIR.new"
    if [ -e "$UI_DIR" ]; then
      mv -- "$UI_DIR" "$UI_DIR.old"
    fi
    mv -- "$UI_DIR.new" "$UI_DIR"
    rm -rf -- "$UI_DIR.old"
    changed "panel UI installed in $UI_DIR"
    RESTART_NEEDED=yes
  fi
  label_programs
  relabel -R "$PREFIX"
}

# label_programs gives the programs' folder the SELinux type bin_t. Under
# /usr/local/lib they would be lib_t, which has no domain transition, so
# systemd would run both units as init_t, its own domain. init_t may not
# set a process group (an AVC for setpgid), which the broker does before
# every command it runs, so groupadd and useradd never started and every
# account create answered 503. As bin_t the units run as
# unconfined_service_t, like OpenLiteSpeed and MariaDB.
label_programs() {
  local spec="$BIN_DIR(/.*)?"
  command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled || return 0
  if ! semanage fcontext -l -C 2>/dev/null | awk '{print $1}' | grep -qxF -- "$spec"; then
    semanage fcontext -a -t bin_t "$spec"
    changed "SELinux file type bin_t recorded for $BIN_DIR"
    # Running units keep the domain they started in until they restart.
    RESTART_NEEDED=yes
  fi
}

step_check_host() {
  local report
  if ! report="$("$BIN_DIR/hostbroker" --check-host)"; then
    die "The account broker does not accept this host's account policy." \
      "It needs its account tools, files-only nsswitch and the stock useradd defaults; one of them is not as it expects." \
      "Read the report below, put the refused item right, then run this again.
  Technical details: $report"
  fi
  echo "host policy: supported"
}

step_layout() {
  local uid report
  uid="$(id -u "$PANEL_USER")"
  # hostsetup admits a fresh layout only: every folder absent or empty. Once
  # the broker or the panel has run, the layout exists and is left alone;
  # the broker checks its own folders at every start.
  if broker_state_fresh && dir_fresh "$PANEL_STATE"; then
    if ! report="$("$BIN_DIR/hostsetup" --apply --state "$BROKER_STATE" --socket "$BROKER_SOCKET" \
      --homes "$HOMES" --controller-state "$PANEL_STATE" --controller-uid "$uid")"; then
      die "hostsetup refused to prepare the broker's and the panel's folders." \
        "It prepares only a fresh layout: $BROKER_STATE, $(dirname "$BROKER_SOCKET") and $PANEL_STATE absent or empty, and an empty root-owned $HOMES." \
        "Read the report below; the refused check or folder names what to put right. Then run this again.
  Technical details: $report"
    fi
    case "$report" in
      *'"action":"created"'*) changed "hostsetup created the broker's and the panel's folders" ;;
    esac
    echo "hostsetup: layout ready"
  else
    echo "The broker or the panel already has state; hostsetup prepares a fresh layout only, so the folders are left as they are."
  fi
  # The panel's unit needs its state folder whichever way the layout came
  # about. This is the owner and mode hostsetup gives it.
  if [ ! -d "$PANEL_STATE" ]; then
    install -d -o "$PANEL_USER" -g root -m 0700 "$PANEL_STATE"
    changed "folder $PANEL_STATE created"
  fi
}

# broker_panel_names: the names the panel asks Let's Encrypt for, once each:
# its own (panel_cert_names) and, with --email, the mail host.
broker_panel_names() {
  local names
  names="$(panel_cert_names)"
  if [ "$EMAIL" = yes ] && [[ ",$names," != *",$MAIL_HOST,"* ]]; then
    names="${names:+$names,}$MAIL_HOST"
  fi
  printf '%s' "$names"
}

broker_unit() { # broker_unit CONTROLLER_UID WEB_USER
  local panel names
  # The broker answers these names' HTTP-01 challenge on port 80, and
  # nothing else at them there.
  names="$(broker_panel_names)"
  panel="${names:+ --panel-host $names}"
  if webmail_on; then
    panel="$panel --webmail-host $MAIL_HOST"
  fi
  if [ -n "$DNS_SECOND" ]; then
    panel="$panel --dns-second $DNS_SECOND --dns-second-name $DNS_NS2"
  fi
  [ "$CONTAINERS" = no ] || panel="$panel --containers"
  [ "$WAF" = no ] || panel="$panel --waf"
  # With any --panel-host, an IP address too, the panel listens for other
  # computers: sign-in blocking and the firewall must know.
  [ -z "$PANEL_HOST" ] || panel="$panel --panel-public"
  # Sign-in blocking turns on at the broker's first start with it, once:
  # the broker keeps the choice, and a later run without it changes nothing.
  [ "$PROTECT_SIGNINS" = no ] || panel="$panel --protect-signins"
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Sifruno account broker (root; the panel's only way to change the host)
After=local-fs.target
RequiresMountsFor=$HOMES $BROKER_STATE
StartLimitIntervalSec=300
StartLimitBurst=5

[Service]
Type=simple
ExecStart=$BIN_DIR/hostbroker --state $BROKER_STATE --socket $BROKER_SOCKET --homes $HOMES --controller-uid $1 --web-user $2$panel
# systemd makes /run/sifruno-broker (root, 0755) at start and removes it at
# stop, so a socket left by a crash never blocks the next start.
RuntimeDirectory=sifruno-broker
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
# The broker runs useradd, xfs_quota, OpenLiteSpeed's config test and WP-CLI,
# and writes /etc, $HOMES and OpenLiteSpeed's config, so its file system
# view, capabilities and SELinux transitions stay as they are. These options
# only close kernel interfaces it never uses.
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
RestrictRealtime=yes
LockPersonality=yes
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
UNIT
}

panel_unit() { # panel_unit PHPMYADMIN_UID
  local remote=""
  if [ -n "$PANEL_HOST" ]; then
    # phpMyAdmin needs an HTTPS origin of its own, so it comes with the
    # panel's HTTPS listener.
    remote="$remote --https-listen $PANEL_HTTPS_LISTEN --panel-host $PANEL_HOST --phpmyadmin-listen $PMA_HTTPS_LISTEN --phpmyadmin-upstream $PMA_LISTEN --phpmyadmin-uid $1"
  fi
  if [ -n "$ACME_EMAIL" ]; then
    remote="$remote --acme-email $ACME_EMAIL"
  fi
  # The address DNS records point at, and the one a moved website's
  # cutover names: without it the panel refuses to mark a move ready.
  if [ -n "$PUBLIC_IP" ]; then
    remote="$remote --dns-ip $PUBLIC_IP"
  fi
  # The name servers a new DNS zone names; without them the panel's own.
  if [ -n "$DNS_NS1" ]; then
    remote="$remote --dns-ns1 $DNS_NS1 --dns-ns2 $DNS_NS2${DNS_SECOND:+ --dns-second $DNS_SECOND}"
  fi
  # The mail server's name: MX records name it, and the panel asks Let's
  # Encrypt for its certificate.
  if [ "$EMAIL" = yes ]; then
    remote="$remote --mail-host $MAIL_HOST"
  fi
  if webmail_on; then
    remote="$remote --webmail"
  fi
  cat <<UNIT
# Written by the Sifruno installer (install.sh); a new run rewrites it.
[Unit]
Description=Sifruno panel
After=network.target mariadb.service $BROKER_UNIT
Wants=$BROKER_UNIT
StartLimitIntervalSec=300
StartLimitBurst=5

[Service]
Type=simple
User=$PANEL_USER
Group=$PANEL_USER
WorkingDirectory=$PANEL_STATE
ExecStart=$BIN_DIR/sifruno --listen $PANEL_LISTEN --sites-listen= --state $PANEL_STATE --ui $UI_DIR --accounts-socket $BROKER_SOCKET --db-defaults-file $DB_ADMIN_CNF$remote
# With phpMyAdmin on, its sign-in script redeems one-time codes on a socket
# here; the panel answers only phpMyAdmin's user (ID $1) on it.
RuntimeDirectory=${PANEL_RUN#/run/}
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
# Longer than the panel waits for a new website that is being made, whatever
# the server's own default is.
TimeoutStopSec=90
# The panel reaches the host only through the broker's socket. It writes its
# own state and the ACME challenge folder and nothing else.
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=$PANEL_STATE $ACME_DIR
PrivateTmp=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
CapabilityBoundingSet=

[Install]
WantedBy=multi-user.target
UNIT
}

write_unit() { # write_unit NAME CONTENT
  local path="$UNIT_DIR/$1"
  printf '%s\n' "$2" > "$path.new"
  chmod 0644 "$path.new"
  if cmp -s "$path.new" "$path"; then
    rm -f -- "$path.new"
    return 0
  fi
  mv -f -- "$path.new" "$path"
  restorecon "$path"
  changed "$path written"
  UNITS_WRITTEN=yes
}

# install_options_text prints install-options' text for this run.
install_options_text() {
  echo "# Written by Sifruno's install.sh: the options of its last run. An update"
  echo "# from the panel runs the next release's install.sh with the same ones."
  [ -z "$PANEL_HOST" ] || printf 'panel_host=%s\n' "$PANEL_HOST"
  [ -z "$ACME_EMAIL" ] || printf 'acme_email=%s\n' "$ACME_EMAIL"
  [ "$PUBLIC_IP_FROM" != option ] || printf 'public_ip=%s\n' "$PUBLIC_IP"
  [ "$FIREWALL" = yes ] || echo "firewall=no"
  [ "$DNS" = no ] || echo "dns=yes"
  [ -z "$DNS_NS1" ] || printf 'dns_ns1=%s\ndns_ns2=%s\n' "$DNS_NS1" "$DNS_NS2"
  [ -z "$DNS_SECOND" ] || printf 'dns_second=%s\n' "$DNS_SECOND"
  [ "$CONTAINERS" = no ] || echo "containers=yes"
  [ "$WAF" = no ] || echo "waf=yes"
  [ "$EMAIL" = no ] || printf 'email=yes\nmail_host=%s\n' "$MAIL_HOST"
}

# write_install_options records the options this run was given, one
# key=value line each, root's and 0600: an update from the panel
# (sifruno-update) runs the next release's install.sh with the same ones, so
# the panel keeps its host name, Let's Encrypt address and public address.
# --public-ip is recorded only when it was given; without it each run finds
# the address again.
write_install_options() {
  local path="$INSTALL_OPTIONS"
  install_options_text > "$path.new"
  chmod 0600 "$path.new"
  if cmp -s "$path.new" "$path" && [ "$(stat -c '%U:%G %a' "$path")" = "root:root 600" ]; then
    rm -f -- "$path.new"
    return 0
  fi
  mv -f -- "$path.new" "$path"
  relabel "$path"
  changed "$path written"
}

step_units() {
  local uid web_user pma_uid
  uid="$(id -u "$PANEL_USER")"
  pma_uid="$(id -u "$PMA_USER")"
  web_user="$(ols_worker)"
  id "$web_user" >/dev/null 2>&1 || die "OpenLiteSpeed's workers run as '$web_user' (from $OLS_CONF), which is not a user on this server." \
    "The broker gives exactly that user read access to each website's files." \
    "Check the 'workerUser' and 'user' lines in $OLS_CONF, then run this again."
  write_unit "$BROKER_UNIT" "$(broker_unit "$uid" "$web_user")"
  write_unit "$PANEL_UNIT" "$(panel_unit "$pma_uid")"
  write_install_options
  if [ "$UNITS_WRITTEN" = yes ]; then
    systemctl daemon-reload
    RESTART_NEEDED=yes
  fi
}

unit_failed() { # unit_failed UNIT WHAT
  # step_start stopped it for the broker's restart. Without the broker it
  # still opens and says what is wrong.
  if [ "$PANEL_WAITS" = yes ]; then systemctl start --no-block "$PANEL_UNIT" || true; fi
  die "$2" \
    "The unit did not come up in time. Its last log lines are below." \
    "Read them (journalctl -u $1), put the cause right, then run this again.
  Technical details:
$(journalctl -u "$1" -n 20 --no-pager 2>&1 | sed 's/^/    /')"
}

start_unit() { # start_unit UNIT
  if ! systemctl is-enabled --quiet "$1" 2>/dev/null; then
    systemctl enable "$1"
    changed "$1 enabled"
  fi
  # systemd counts the failed starts of the release before, too, and after five
  # it refuses to start the unit for minutes.
  systemctl reset-failed "$1" 2>/dev/null || true
  if ! systemctl is-active --quiet "$1"; then
    systemctl start "$1" || unit_failed "$1" "$1 did not start."
    changed "$1 started"
  elif [ "$RESTART_NEEDED" = yes ]; then
    systemctl restart "$1" || unit_failed "$1" "$1 did not restart."
    changed "$1 restarted with the new files"
  fi
}

# stays_up: whether the broker and the panel go on running for ten seconds. A
# program can answer once and end a moment later, and systemd starts it again in
# between, so the process has to be the same one all the time.
stays_up() {
  local broker panel
  broker="$(systemctl show -p MainPID --value "$BROKER_UNIT")" || return 1
  panel="$(systemctl show -p MainPID --value "$PANEL_UNIT")" || return 1
  for _ in $(seq 1 10); do
    sleep 1
    systemctl is-active --quiet "$BROKER_UNIT" && systemctl is-active --quiet "$PANEL_UNIT" || return 1
    [ "$(systemctl show -p MainPID --value "$BROKER_UNIT")" = "$broker" ] || return 1
    [ "$(systemctl show -p MainPID --value "$PANEL_UNIT")" = "$panel" ] || return 1
  done
}

# One that ended once may have put its own cause right, so it gets a minute or
# two. One that keeps ending is a release that does not work here, and the
# update goes back.
both_stay_up() {
  for _ in $(seq 1 12); do
    stays_up && return 0
    if systemctl is-failed --quiet "$BROKER_UNIT"; then break; fi
    if systemctl is-failed --quiet "$PANEL_UNIT"; then
      unit_failed "$PANEL_UNIT" "The panel started and then stopped again."
    fi
    sleep 2
  done
  if systemctl is-active --quiet "$BROKER_UNIT" && ! systemctl is-active --quiet "$PANEL_UNIT"; then
    unit_failed "$PANEL_UNIT" "The panel does not stay up."
  fi
  unit_failed "$BROKER_UNIT" "The account broker does not stay up."
}

step_start() {
  local uid report
  uid="$(id -u "$PANEL_USER")"
  # The startup check admits a fresh setup only, and reads the same paths
  # the broker is about to take. A broker that has run keeps state, and
  # then its own start is the check.
  if ! systemctl is-active --quiet "$BROKER_UNIT" && broker_state_fresh && [ ! -e "$BROKER_SOCKET" ]; then
    if ! report="$("$BIN_DIR/hostbroker" --check-startup --state "$BROKER_STATE" --socket "$BROKER_SOCKET" \
      --homes "$HOMES" --controller-uid "$uid")"; then
      die "The account broker's startup check refused this server." \
        "The broker starts only when its user, tools, policy files and folders are exactly as it expects." \
        "Read the report below; the refused check names what to put right. Then run this again.
  Technical details: $report"
    fi
    echo "broker startup check: supported"
  else
    echo "broker startup check: not run (it admits a fresh setup only; this broker is running or has state)"
  fi

  # A new website that is being made needs the broker. The panel finishes it
  # before it stops, so the panel stops first and starts after the broker.
  if [ "$RESTART_NEEDED" = yes ] && systemctl is-active --quiet "$PANEL_UNIT"; then
    systemctl stop "$PANEL_UNIT" || unit_failed "$PANEL_UNIT" "$PANEL_UNIT did not stop."
    PANEL_WAITS=yes
  fi

  # A unit that gave up (five failed starts) ends the wait early. With many
  # websites the broker has minutes of work before it listens.
  start_unit "$BROKER_UNIT"
  for _ in $(seq 1 300); do
    [ -S "$BROKER_SOCKET" ] && break
    systemctl is-failed --quiet "$BROKER_UNIT" && break
    sleep 1
  done
  [ -S "$BROKER_SOCKET" ] || unit_failed "$BROKER_UNIT" "The account broker's socket $BROKER_SOCKET did not appear."

  PANEL_WAITS=no
  start_unit "$PANEL_UNIT"
  for _ in $(seq 1 90); do
    curl -fsS -o /dev/null "http://$PANEL_LISTEN/" 2>/dev/null && break
    systemctl is-failed --quiet "$PANEL_UNIT" && break
    sleep 2
  done
  curl -fsS -o /dev/null "http://$PANEL_LISTEN/" || unit_failed "$PANEL_UNIT" "The panel did not answer on http://$PANEL_LISTEN/."
  echo "the panel answers on http://$PANEL_LISTEN/"
  both_stay_up
  echo "both services stayed up for 10 seconds"
  update_works
}

# Opens firewall_wanted in firewalld's default zone, the one a fresh
# AlmaLinux 9 puts its network interface in: each one missing from the
# saved (--permanent) rules is added there, then firewalld reloads so the
# saved rules apply. It reloads only when something is missing, because a
# reload drops rules added without --permanent, fail2ban's blocks among
# them, so fail2ban, if it runs, restarts after it. A firewalld that does not
# run is left as it is: the installer never installs, enables or starts it.
step_firewall() {
  local kind name zone services ports reload=no
  local -a added=()
  if ! systemctl is-active --quiet firewalld; then
    FIREWALL_STATE=off
    echo "firewalld does not run here: no port was opened, and firewalld was not started"
    return 0
  fi
  FIREWALL_STATE=on
  [ -x "$FIREWALL_CMD" ] || die "firewalld runs, but its client $FIREWALL_CMD is missing." \
    "The installer opens the web ports through that program only." \
    "Run dnf reinstall firewalld, then run this again; or run it with --no-firewall and open TCP 80 and 443 yourself."
  if ! zone="$("$FIREWALL_CMD" --get-default-zone)" || ! [[ "$zone" =~ ^[A-Za-z0-9_-]+$ ]]; then
    die "firewalld did not name its default zone (it answered: ${zone:-nothing})." \
      "The installer opens the web ports in that zone, the one firewalld puts a network interface in when no other is set." \
      "Check firewall-cmd --state and firewall-cmd --get-default-zone, then run this again; or run it with --no-firewall and open TCP 80 and 443 yourself."
  fi
  FIREWALL_ZONE="$zone"
  while read -r kind name; do
    if ! "$FIREWALL_CMD" --permanent --zone="$zone" "--query-$kind=$name" >/dev/null; then
      "$FIREWALL_CMD" --permanent --zone="$zone" "--add-$kind=$name" >/dev/null ||
        die "firewalld did not save $name in zone $zone." \
          "The installer adds it with firewall-cmd --permanent --zone=$zone --add-$kind=$name, which failed (its message is above)." \
          "Put right what firewall-cmd reports, then run this again; or run it with --no-firewall and open the ports yourself."
      added+=("$name")
    fi
    "$FIREWALL_CMD" --zone="$zone" "--query-$kind=$name" >/dev/null || reload=yes
  done < <(firewall_wanted)
  [ "${#added[@]}" -eq 0 ] || reload=yes
  if [ "$reload" = yes ]; then
    "$FIREWALL_CMD" --reload >/dev/null || die "firewalld did not reload." \
      "The ports are saved in zone $zone, but they apply only after a reload, which failed (its message is above)." \
      "Run firewall-cmd --check-config and firewall-cmd --reload, put right what they report, then run this again."
    while read -r kind name; do
      "$FIREWALL_CMD" --zone="$zone" "--query-$kind=$name" >/dev/null || die "firewalld does not admit $name in zone $zone after its reload." \
        "The installer saved it there with --permanent and reloaded firewalld, yet the running rules leave it out." \
        "Check firewall-cmd --zone=$zone --list-all and firewall-cmd --get-active-zones, then run this again."
    done < <(firewall_wanted)
    FIREWALL_CHANGE=opened
    # The reload also dropped fail2ban's blocks, which are runtime rules
    # (firewallcmd-rich-rules); fail2ban still thinks them in place. A
    # restart blocks again every address its database still holds.
    if systemctl is-active --quiet fail2ban; then
      if systemctl try-restart fail2ban.service; then
        changed "fail2ban restarted, so the addresses it blocked are blocked again after firewalld's reload"
      else
        warn "fail2ban did not restart after firewalld reloaded." \
          "firewalld's reload dropped the addresses fail2ban blocked, and only a restart of fail2ban blocks them again." \
          "Run systemctl restart fail2ban.service and check journalctl -u fail2ban."
      fi
    fi
    if [ "${#added[@]}" -gt 0 ]; then
      changed "firewalld: $(printf '%s\n' "${added[@]}" | join_words) opened in zone $zone (--permanent), then reloaded"
    else
      changed "firewalld reloaded: its saved $(firewall_words) in zone $zone apply now"
    fi
  else
    echo "firewalld already admits $(firewall_words) in zone $zone; nothing changed"
  fi
  services="$("$FIREWALL_CMD" --zone="$zone" --list-services)" || services="(not listed)"
  ports="$("$FIREWALL_CMD" --zone="$zone" --list-ports)" || ports="(not listed)"
  echo "firewalld zone $zone admits: services ${services:-none}; ports ${ports:-none}"
}

# firewall_zones_in_use CLIENT prints each firewalld zone that traffic can
# reach, one a line, from CLIENT --list-all-zones (firewall-cmd while
# firewalld runs, firewall-offline-cmd's saved settings before it starts):
# the default zone, which takes every interface bound to no other, each
# zone firewalld calls active, and each one an interface or a source is
# bound to. The default zone is the one CLIENT --get-default-zone names:
# firewalld 1.3's offline client (AlmaLinux 9.9) marks none in its list.
# It fails when the client fails, or the default zone is not in the list.
firewall_zones_in_use() {
  local listing default zones
  listing="$("$1" --list-all-zones)" || return 1
  default="$("$1" --get-default-zone)" || return 1
  [[ "$default" =~ ^[A-Za-z0-9][A-Za-z0-9_.+-]*$ ]] || return 1
  awk -v want="$default" '/^[A-Za-z0-9]/ && $1 == want { found = 1 } END { exit !found }' <<< "$listing" || return 1
  zones="$(awk -v default_zone="$default" '
    /^[A-Za-z0-9]/ { zone = $1; if (zone == default_zone || $0 ~ /\((.*, )?(default|active)(, .*)?\)$/) print zone; next }
    /^  (interfaces|sources):/ && NF > 1 && zone != "" { print zone }' <<< "$listing" | sort -u)"
  ! grep -Eqv '^[A-Za-z0-9][A-Za-z0-9_.+-]*$' <<< "$zones" || return 1
  printf '%s\n' "$zones"
}

# With --protect-signins, before the broker starts: installs firewalld and
# fail2ban, and when firewalld does not run, opens the ports the server
# needs (firewall_wanted) and the ports SSH listens on in every zone in use
# (firewall_zones_in_use) with the offline client, then starts it, and
# checks that every zone in use then lets SSH in; when one does not,
# firewalld is stopped again and the install stops. When firewalld runs
# already, the SSH ports and the panel's are added to the saved and running
# rules of every zone in use. fail2ban is started by the broker when it
# turns blocking on.
step_protect_signins() {
  local package ports port zone zones saved kind name missing=() added=()
  for package in "${PROTECT_PACKAGES[@]}"; do
    rpm -q "$package" >/dev/null 2>&1 || missing+=("$package")
  done
  if [ "${#missing[@]}" -gt 0 ]; then
    dnf -y -q install "${missing[@]}"
    changed "packages installed: ${missing[*]}"
  fi
  ports="$(ssh_ports)" || die "The installer could not read which ports SSH listens on." \
    "It opens them in firewalld before it starts it, so that you keep your way in; $SSHD_BIN -T named none." \
    "Run $SSHD_BIN -t and put right what it reports, then run this again; or run it without --protect-signins."
  if systemctl is-active --quiet firewalld; then
    zones="$(firewall_zones_in_use "$FIREWALL_CMD")" || die "firewalld did not list its zones." \
      "The installer opens SSH's ports in every zone a network connection or a source is in; firewall-cmd --list-all-zones or --get-default-zone failed, or the default zone is not in the list." \
      "Check firewall-cmd --state and firewall-cmd --list-all-zones, then run this again."
    while read -r zone; do
      while read -r port; do
        if ! "$FIREWALL_CMD" --permanent --zone="$zone" --query-port="$port/tcp" >/dev/null; then
          { "$FIREWALL_CMD" --permanent --zone="$zone" --add-port="$port/tcp" >/dev/null &&
            "$FIREWALL_CMD" --zone="$zone" --add-port="$port/tcp" >/dev/null; } ||
            die "firewalld did not open port $port/tcp in zone $zone." \
              "The installer adds it with firewall-cmd --permanent --zone=$zone --add-port=$port/tcp, which failed (its message is above)." \
              "Put right what firewall-cmd reports, then run this again."
          added+=("$port/tcp in zone $zone")
        fi
      done < <(printf '%s\n' "$ports"; [ -z "$PANEL_HOST" ] || printf '%s\n' "${PANEL_HTTPS_LISTEN##*:}")
    done <<< "$zones"
    [ "${#added[@]}" -eq 0 ] || changed "firewalld: $(printf '%s\n' "${added[@]}" | join_words) opened"
    echo "firewalld runs and lets SSH in on TCP $(printf '%s\n' "$ports" | join_words) in zone $(printf '%s\n' "$zones" | join_words)"
    return 0
  fi
  zones="$(firewall_zones_in_use "$FIREWALL_OFFLINE_CMD")" || die "firewalld's offline client did not list its zones." \
    "The installer opens the ports in every zone a network connection or a source is in before it starts firewalld; $FIREWALL_OFFLINE_CMD --list-all-zones or --get-default-zone failed, or the default zone is not in the list." \
    "Check $FIREWALL_OFFLINE_CMD --list-all-zones, then run this again; or run it without --protect-signins."
  while read -r zone; do
    while read -r kind name; do
      "$FIREWALL_OFFLINE_CMD" --zone="$zone" "--add-$kind=$name" >/dev/null ||
        die "firewalld's offline client did not open $name in zone $zone." \
          "The installer opens each port the server needs before it starts firewalld; this one failed (its message is above). firewalld was not started." \
          "Put right what firewall-offline-cmd reports, then run this again; or run it without --protect-signins."
    done < <(firewall_wanted; while read -r port; do printf 'port %s/tcp\n' "$port"; done <<< "$ports")
  done <<< "$zones"
  saved="$zones"
  systemctl enable --now firewalld.service ||
    stop_firewalld_again "firewalld did not start" \
      "systemctl enable --now firewalld.service failed (its message is above)." \
      "Check journalctl -u firewalld, then run this again; or run it without --protect-signins."
  # Every zone in use as firewalld runs it: NetworkManager may put an
  # interface in a zone the saved settings do not name.
  if ! zones="$(firewall_zones_in_use "$FIREWALL_CMD")"; then
    stop_firewalld_again "firewalld started, but did not list its zones" \
      "The installer checks that every zone in use lets SSH in, and firewall-cmd --list-all-zones failed; keeping firewalld on could lock you out." \
      "Check firewall-cmd --list-all-zones, then run this again; or run it without --protect-signins."
  fi
  while read -r zone; do
    while read -r port; do
      if ! "$FIREWALL_CMD" --zone="$zone" --query-port="$port/tcp" >/dev/null && ! { [ "$port" = 22 ] && "$FIREWALL_CMD" --zone="$zone" --query-service=ssh >/dev/null; }; then
        stop_firewalld_again "firewalld started without letting SSH in on port $port in zone $zone" \
          "The installer opened the port in every zone in use before the start, yet the running rules of zone $zone leave it out (NetworkManager may have put a network connection there), and keeping firewalld on could lock you out." \
          "Check firewall-cmd --zone=$zone --list-all and firewall-cmd --get-active-zones; open port $port/tcp in zone $zone or move the connection to the default zone, then run this again; or run it without --protect-signins."
      fi
    done <<< "$ports"
  done <<< "$zones"
  FIREWALL_CHANGE=opened
  changed "firewalld: $(firewall_words) and SSH's TCP $(printf '%s\n' "$ports" | join_words) opened in zone $(printf '%s\n' "$saved" | join_words), then firewalld enabled and started"
}

# ------------------------------------------------------------------ summary

print_units() {
  local uid web_user pma_uid
  uid="$(id -u "$PANEL_USER" 2>/dev/null || true)"
  pma_uid="$(id -u "$PMA_USER" 2>/dev/null || true)"
  web_user="$(ols_worker)"
  [ -r "$OLS_CONF" ] || web_user="<the user OpenLiteSpeed's workers run as>"
  printf '\n%s\n' "--- $UNIT_DIR/$BROKER_UNIT"
  broker_unit "${uid:-<user ID of $PANEL_USER>}" "$web_user"
  printf '\n%s\n' "--- $UNIT_DIR/$PANEL_UNIT"
  panel_unit "${pma_uid:-<user ID of $PMA_USER>}"
  if [ "$EMAIL" = yes ]; then
    printf '\n%s\n' "--- $UNIT_DIR/$STALWART_UNIT"
    stalwart_unit
  fi
}

# What the firewall step did to the ports PORTS, for the first-run steps.
print_firewall_note() { # print_firewall_note PORTS
  case "$FIREWALL_STATE" in
    on)
      echo "     firewalld on this server admits $1${FIREWALL_ZONE:+ (zone $FIREWALL_ZONE)}. A firewall in"
      echo "     front of the server, such as your provider's, must admit them too."
      ;;
    off)
      echo "     firewalld does not run here, so the installer opened no port. Open"
      echo "     $1 in the firewall that guards the server, such as your provider's."
      ;;
    *)
      echo "     With --no-firewall the installer left firewalld as it is. Open $1"
      echo "     there yourself, and in any firewall in front of the server."
      ;;
  esac
}

# print_public_ip says which address DNS records and cutover use, and what
# to do when the installer found none.
print_public_ip() {
  case "$PUBLIC_IP_FROM" in
    option) printf '\nPublic address: %s (from --public-ip). DNS records and a moved website'"'"'s cutover use it.\n' "$PUBLIC_IP" ;;
    route) printf '\nPublic address: %s (the default route'"'"'s address). DNS records and a moved website'"'"'s cutover use it.\n  If visitors reach this server at another address, run install.sh again with --public-ip ADDR.\n' "$PUBLIC_IP" ;;
    # Only a dry run gets here: a real run stops at preflight_public_ip.
    no-ipv4) printf '\nPublic address: none. This server has no IPv4 address on its default route, so a real run stops at the refused check above.\n' ;;
    no-ip) printf '\nPublic address: not read. The ip command is not installed, so a real run stops at the refused check above.\n' ;;
    *) printf '\nPublic address: not set. This server'"'"'s own address is private (behind NAT?), so the panel cannot name DNS records,\n  and a moved website cannot be marked ready for cutover. Run install.sh again with --public-ip and the address visitors reach.\n' ;;
  esac
}

# print_dns_second says what is left to do on the second name server.
print_dns_second() {
  cat <<SECOND

Second name server: $DNS_SECOND
  Point $DNS_NS1 at this server and $DNS_NS2 at $DNS_SECOND.
  On that server (a fresh AlmaLinux 9), once, from here as root:
    scp $BIN_DIR/nameserver.sh root@$DNS_SECOND:
    ssh root@$DNS_SECOND 'bash nameserver.sh --primary ${PUBLIC_IP:-THIS_SERVERS_PUBLIC_ADDRESS} --key-file -' < $DNS_TRANSFER_KEY
  It needs TCP and UDP port 53 open both ways between the two servers, and both clocks synchronized.
  The panel says on its server page whether the second server is in step.
SECOND
}

# print_dns_second_removed: what a server that is no longer this one's second
# name server goes on doing.
print_dns_second_removed() {
  [ -n "$DNS_SECOND_WAS" ] || return 0
  cat <<REMOVED

The second name server $DNS_SECOND_WAS is off. It still answers its last copy of every zone, for ever,
and that copy goes stale. On that server, run: bash nameserver.sh --remove
Then set the A record of $DNS_NS2 back to this server in the panel, or have your registrar name other servers.
REMOVED
}

# print_dns_nameservers says which name servers new DNS zones name.
print_dns_nameservers() {
  [ "$DNS" = yes ] || return 0
  if [ -n "$DNS_SECOND" ]; then
    print_dns_second
  elif [ -n "$DNS_NS1" ]; then
    printf '\nDNS name servers: %s and %s (from --dns-ns1 and --dns-ns2). Point both names at this server.\n' "$DNS_NS1" "$DNS_NS2"
  else
    printf '\nDNS name servers: none given, so the panel hosts no DNS zone yet. To host zones,\n  run install.sh again with --dns, --dns-ns1 and --dns-ns2.\n'
  fi
}

# print_email says what the internet still needs before mail works.
print_email() {
  [ "$EMAIL" = yes ] || return 0
  cat <<TEXT

Email: the mail server is $MAIL_HOST. For mail to arrive and to be accepted elsewhere:
  - $MAIL_HOST needs an A record with this server's public address${PUBLIC_IP:+, $PUBLIC_IP}.
  - That address's reverse name (PTR) must be $MAIL_HOST. Your provider sets it.
  - Outgoing port 25 must be open. Many providers block it until you ask.
  - Each domain needs the DNS records the panel shows for it.
TEXT
  case "$FIREWALL_STATE" in
    on) echo "  - firewalld here admits $(printf '%s\n' "${MAIL_PORTS[@]}" | join_words); a firewall in front of the server must admit them too." ;;
    *) echo "  - Open TCP $(printf '%s\n' "${MAIL_PORTS[@]}" | join_words) in the firewall that guards the server; the installer opened none." ;;
  esac
  cat <<TEXT
  The mail is in $STALWART_DATA. Every night at 03:00 the mail server
  copies it to $STALWART_BACKUPS, on this server only: the newest two
  copies stay. Copy that folder to another machine as well.
TEXT
  if ! webmail_on; then
    webmail_off_words
    return 0
  fi
  cat <<TEXT
Webmail: https://$MAIL_HOST/
  A mailbox's owner signs in there with the whole address and the mailbox's
  password. It opens once $MAIL_HOST points here and TCP 80 and 443 are open.
  Address books are kept only in $WEBMAIL_STATE/db; a daily copy
  goes to $WEBMAIL_STATE/backups (seven stay). Copy that folder too.
TEXT
}

print_first_run() {
  cat <<TEXT

First run
  1. The panel answers on this server only, at http://$PANEL_LISTEN/
     To reach it from your own computer, forward the port over SSH and open
     that same address there:
       ssh -L 8080:$PANEL_LISTEN root@THIS_SERVER
  2. Open Websites. The panel asks for the operator access key, then for a
     username, a password and an authenticator app. The key is in this file,
     which only root and $PANEL_USER can read. Open it on the server; do not
     paste it into chat, tickets or screenshots:
       $PANEL_STATE/operator/access.key
TEXT
  local cert_names
  cert_names="$(panel_cert_names)"
  if [ -n "$cert_names" ]; then
    cat <<TEXT
  3. After that, sign in from anywhere at https://${PANEL_HOST%%,*}:${PANEL_HTTPS_LISTEN##*:}/
     Once it runs, the panel asks Let's Encrypt for a certificate for
     ${cert_names//,/, } over port 80 and renews it by itself. Until it has one, and
     for an IP address, the certificate is self-signed. How it went:
       journalctl -u $PANEL_UNIT | grep 'Panel certificate:'
     With a self-signed certificate, compare the fingerprint your browser
     shows with the one the panel logged:
       journalctl -u $PANEL_UNIT | grep SHA-256
TEXT
  elif [ -n "$PANEL_HOST" ]; then
    cat <<TEXT
  3. After that, sign in from anywhere at https://${PANEL_HOST%%,*}:${PANEL_HTTPS_LISTEN##*:}/
     The certificate is self-signed. Compare the fingerprint your browser
     shows with the one the panel logged:
       journalctl -u $PANEL_UNIT | grep SHA-256
TEXT
  fi
  if [ -n "$PANEL_HOST" ]; then
    cat <<TEXT
     The panel needs TCP ${PANEL_HTTPS_LISTEN##*:} open, phpMyAdmin ${PMA_HTTPS_LISTEN##*:} (its own address,
     https://${PANEL_HOST%%,*}:${PMA_HTTPS_LISTEN##*:}/, which each website's Databases page opens),
     and websites and Let's Encrypt 80 and 443.
TEXT
    print_firewall_note "80, 443 and ${PANEL_HTTPS_LISTEN##*:}"
    if [ "$FIREWALL_STATE" = on ]; then
      cat <<TEXT
     phpMyAdmin's ${PMA_HTTPS_LISTEN##*:} stays closed there until you open it:
       firewall-cmd --permanent${FIREWALL_ZONE:+ --zone=$FIREWALL_ZONE} --add-port=${PMA_HTTPS_LISTEN##*:}/tcp && firewall-cmd --reload
TEXT
    fi
  else
    echo "  3. Websites need TCP 80 and 443 open."
    print_firewall_note "80 and 443"
    cat <<TEXT
     To sign in to the panel from other machines without an SSH forward,
     and to use phpMyAdmin (it opens on the panel's HTTPS address, on port
     ${PMA_HTTPS_LISTEN##*:}), run this again with --panel-host NAME.
TEXT
  fi
  if [ "$START" = no ]; then
    cat <<TEXT

The two units are installed but not enabled or started (--no-start). Start
them with:
  systemctl enable --now $BROKER_UNIT $PANEL_UNIT
TEXT
  fi
}

print_firewall_rollback() {
  local kind name remove=""
  case "$FIREWALL_STATE" in
    on)
      while read -r kind name; do
        remove+=" --remove-$kind=$name"
      done < <(firewall_wanted)
      echo "  9. firewalld: $(firewall_words) in zone ${FIREWALL_ZONE:-<its default zone>} ($FIREWALL_CHANGE in this run)"
      echo "       firewall-cmd --permanent${FIREWALL_ZONE:+ --zone=$FIREWALL_ZONE}$remove"
      echo "       firewall-cmd --reload"
      echo "     Leave out any of them you had open before Sifruno."
      ;;
    off)
      echo "  9. firewalld: not changed, as it does not run here."
      ;;
    *)
      echo "  9. firewalld: not changed (--no-firewall)."
      ;;
  esac
}

print_pdns_rollback() {
  local backup="$PDNS_BACKUP"
  if [ "$DNS" = no ]; then
    echo " 10. PowerDNS: not installed (it needs --dns)."
    return 0
  fi
  [ -n "$backup" ] || backup="$(latest_backup "$PDNS_CONF")"
  cat <<TEXT
 10. PowerDNS ($PDNS_CHANGE in this run): stop it, then remove its key and
     repository. Its zones stay in /var/lib/pdns.
       systemctl disable --now pdns
       rm $PDNS_KEY $PDNS_KEY_HASH $PDNS_REPO $PDNS_GPG_KEY${DNS_SECOND:+ $DNS_TRANSFER_KEY}
       semanage port -d -p tcp ${PDNS_API_LISTEN##*:}   # where SELinux is on
TEXT
  if [ -n "$backup" ]; then
    echo "     The config it replaced: cp -a $backup $PDNS_CONF"
  fi
}

print_email_rollback() {
  if [ "$EMAIL" = no ]; then
    echo " 11. Email: not installed (it needs --email)."
    return 0
  fi
  cat <<TEXT
 11. Email: the Stalwart mail server ($STALWART_CHANGE in this run): stop it, then
     remove its units, programs and settings, and run the installer again
     without --email. The mail stays in $STALWART_DATA and its
     copies in $STALWART_BACKUPS. Leave the folder
     $MAIL_ETC, without the API keys: by it a later run with --email
     knows the mail as its own and takes it up again. Without the folder that
     run refuses, as it would for somebody else's mail server; and with
     api.key still in it, the broker would wait for a mail server that is gone.
       systemctl disable --now $STALWART_UNIT $STALWART_BACKUPS_UNIT.timer
       rm $UNIT_DIR/$STALWART_UNIT $UNIT_DIR/$STALWART_BACKUPS_UNIT.service $UNIT_DIR/$STALWART_BACKUPS_UNIT.timer
       systemctl daemon-reload
       rm -f $STALWART_BIN $STALWART_BIN.previous* $STALWART_BACKUPS_BIN && rm -rf $STALWART_ETC
       rm -f $MAIL_ETC/api.key $MAIL_ETC/settings.key
       semanage fcontext -d "$STALWART_BIN(-backups)?"   # where SELinux is on
     Remove $MAIL_ETC only together with $STALWART_DATA, once
     you do not need the mail.
TEXT
}

print_webmail_rollback() {
  if ! webmail_on; then
    echo " 12. Webmail: not installed (it needs --email and a mail host that is not the panel's name)."
    return 0
  fi
  cat <<TEXT
 12. Webmail comes and goes with email (step 11); its certificate is the mail
     server's. Take the line
     "include $WEBMAIL_OLS_CONF" out of $OLS_CONF.
     If Sifruno stays, do that before the installer runs without --email, and
     run "systemctl restart $BROKER_UNIT" then, so that the web server's
     config no longer names webmail. Then
       systemctl disable --now $WEBMAIL_CLEAN_UNIT.timer
       rm $UNIT_DIR/$WEBMAIL_CLEAN_UNIT.service $UNIT_DIR/$WEBMAIL_CLEAN_UNIT.timer && systemctl daemon-reload
       rm -f $WEBMAIL_OLS_CONF && rm -rf $WEBMAIL_VHCONF_DIR $WEBMAIL_DIR $WEBMAIL_ETC
       systemctl reload lsws
     Address books and settings stay in $WEBMAIL_STATE.
TEXT
}

print_containers_rollback() {
  if [ "$CONTAINERS" = no ]; then
    echo " 13. Apps in containers: off (they need --containers)."
    return 0
  fi
  cat <<TEXT
 13. Apps in containers: on each website that has one, press "Back to PHP"
     first, which removes the app and its image. Then run the installer again
     without --containers, and take Podman off if nothing else uses it:
       dnf remove podman
TEXT
}

print_waf_rollback() {
  if [ "$WAF" = no ]; then
    echo " 14. Web application firewall: not installed (it needs --waf)."
    return 0
  fi
  cat <<TEXT
 14. Web application firewall: turn it off on the panel's Security page
     first, so that no website's config reads its rules. Then run the
     installer again without --waf, and remove its rules, its log and the
     module if nothing else uses it:
       rm -rf $WAF_DIR $WAF_LOG_DIR $WAF_LOGROTATE
       dnf remove $WAF_PACKAGE
     It also set the server's error log in $OLS_CONF to logLevel NOTICE;
     the backup of $OLS_CONF that the installer names has the old level.
TEXT
}

print_rollback() {
  if [ -n "$KEPT_RELEASE" ]; then
    echo "Previous release: $KEPT_RELEASE"
    echo "To preview going back: $BIN_DIR/sifruno-rollback --dry-run ${KEPT_RELEASE##*/}"
  fi
  local nss_backup="$NSS_BACKUP" ols_backup="$OLS_BACKUP" sshd_backup="$SSHD_BACKUP"
  local admin_backup="$OLS_ADMIN_BACKUP" mariadb_backup="$MARIADB_BACKUP"
  [ -n "$nss_backup" ] || nss_backup="$(latest_backup "$NSSWITCH")"
  [ -n "$ols_backup" ] || ols_backup="$(latest_backup "$OLS_CONF")"
  [ -n "$sshd_backup" ] || sshd_backup="$(latest_backup "$SSHD_DROPIN")"
  [ -n "$admin_backup" ] || admin_backup="$(latest_backup "$OLS_ADMIN_CONF")"
  [ -n "$mariadb_backup" ] || mariadb_backup="$(latest_backup "$MARIADB_DROPIN")"
  cat <<TEXT

Rollback
  Before you close this SSH session, open a second one and check that you
  can still sign in.
  1. Sifruno's units, first: the broker does not run without the nsswitch
     change.
       systemctl disable --now $PANEL_UNIT $BROKER_UNIT
       rm $UNIT_DIR/$PANEL_UNIT $UNIT_DIR/$BROKER_UNIT
       systemctl daemon-reload
  2. sshd policy: $SSHD_DROPIN ($SSHD_CHANGE in this run)
       rm $SSHD_DROPIN
TEXT
  if [ -n "$sshd_backup" ]; then
    echo "       (or put the earlier copy back: cp -a $sshd_backup $SSHD_DROPIN)"
  fi
  echo "       sshd -t && systemctl reload sshd"
  echo "  3. nsswitch: $NSSWITCH"
  if [ -n "$nss_backup" ]; then
    echo "       cp -a $nss_backup $NSSWITCH"
  else
    echo "       No backup found: the installer has not changed this file."
  fi
  echo "  4. OpenLiteSpeed: $OLS_CONF"
  if [ -n "$ols_backup" ]; then
    echo "       cp -a $ols_backup $OLS_CONF && systemctl restart lsws"
  else
    echo "       No backup found: the installer has not changed this file."
  fi
  cat <<TEXT
  5. Process limit for hosting accounts in PAM sessions: $LIMITS_FILE
       rm $LIMITS_FILE
     The broker's per-account slice limits are in
     $UNIT_DIR/user-<uid>.slice.d/50-sifruno-limits.conf; with the broker
     stopped, remove those files and run systemctl daemon-reload.
  6. phpMyAdmin: take the line "include $PMA_OLS_CONF" out of $OLS_CONF
     (step 4's backup is from before it), then
       rm -f $PMA_OLS_CONF && rm -rf $PMA_VHCONF_DIR $PMA_DIR $PMA_ETC
       systemctl reload lsws
     The panel drops its temporary database users (SifrunoPMA_...) within
     the hour while it runs.
  7. MariaDB on loopback only: $MARIADB_DROPIN ($MARIADB_CHANGE in this run)
       rm $MARIADB_DROPIN
TEXT
  if [ -n "$mariadb_backup" ]; then
    echo "       (or put the earlier copy back: cp -a $mariadb_backup $MARIADB_DROPIN)"
  fi
  echo "       systemctl restart mariadb"
  echo "  8. OpenLiteSpeed's WebAdmin console on loopback only: $OLS_ADMIN_CONF"
  if [ -n "$admin_backup" ]; then
    echo "       cp -a $admin_backup $OLS_ADMIN_CONF"
    echo "     then stop and start OpenLiteSpeed (a restart keeps the console where it is):"
    echo "       systemctl stop lsws; while pgrep -x litespeed >/dev/null; do sleep 1; done; systemctl start lsws"
  else
    echo "       No backup found: the installer has not changed this file."
  fi
  print_firewall_rollback
  print_pdns_rollback
  print_email_rollback
  print_webmail_rollback
  print_containers_rollback
  print_waf_rollback
  cat <<TEXT
  Packages, the $PANEL_USER and $PMA_USER users (with --email also $STALWART_USER
  and $WEBMAIL_USER), websites and databases stay. Remove them by hand if you
  want them gone.
TEXT
}

# public_ip_literal ADDR succeeds for an IPv4 or IPv6 literal that the
# internet can reach: not loopback, unspecified, link-local, private
# (RFC 1918), shared (RFC 6598) or IPv6 unique-local. The panel's
# websitePointTo (internal/api/websites_domains.go) keeps the same rule.
# parse_args refuses an IPv6 --public-ip before it asks, as websites are
# served over IPv4 only.
public_ip_literal() {
  local a="$1" o1 o2 o3 o4
  # No leading zeros: Go's net.ParseIP, which reads --dns-ip, refuses them.
  if [[ "$a" =~ ^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$ ]]; then
    o1=$((10#${BASH_REMATCH[1]})); o2=$((10#${BASH_REMATCH[2]})); o3=$((10#${BASH_REMATCH[3]})); o4=$((10#${BASH_REMATCH[4]}))
    [ "$o1" -le 255 ] && [ "$o2" -le 255 ] && [ "$o3" -le 255 ] && [ "$o4" -le 255 ] || return 1
    case "$o1" in
      0 | 10 | 127) return 1 ;;
      100) [ "$o2" -ge 64 ] && [ "$o2" -le 127 ] && return 1 ;;
      169) [ "$o2" -eq 254 ] && return 1 ;;
      172) [ "$o2" -ge 16 ] && [ "$o2" -le 31 ] && return 1 ;;
      192) [ "$o2" -eq 168 ] && return 1 ;;
    esac
    [ "$o1" -lt 224 ] || return 1
    return 0
  fi
  [[ "$a" =~ ^[0-9A-Fa-f:]+$ ]] && [[ "$a" == *:* ]] || return 1
  case "${a,,}" in
    :: | ::1 | fe8* | fe9* | fea* | feb* | fc* | fd*) return 1 ;;
  esac
  return 0
}

# find_public_ip sets PUBLIC_IP from the default route's source address
# when --public-ip was not given and that address is public. Behind NAT the
# address on the server is private, so PUBLIC_IP stays empty and the end of
# the run says what to do. Without ip (the iproute package) nothing can be
# read: PUBLIC_IP_FROM is then no-ip. With no IPv4 default route, ip fails
# (under pipefail that would end the run with no word) or names no source
# address: PUBLIC_IP_FROM is then no-ipv4. preflight_public_ip refuses both.
find_public_ip() {
  [ -z "$PUBLIC_IP" ] || return 0
  local src
  if ! command -v ip >/dev/null 2>&1; then
    PUBLIC_IP_FROM=no-ip
    return 0
  fi
  src="$(ip -4 -o route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p')" || src=""
  if [ -z "$src" ]; then
    PUBLIC_IP_FROM=no-ipv4
  elif public_ip_literal "$src"; then
    PUBLIC_IP="$src"
    PUBLIC_IP_FROM=route
  fi
}

# preflight_public_ip refuses, when --public-ip was not given, a server
# with no IPv4 address on its default route, and one where the installer
# cannot look (no ip command). Sifruno serves websites over IPv4 only:
# OpenLiteSpeed's listeners on 80 and 443 are "*", which binds IPv4 only, as
# an IPv6 listener would see IPv4 visitors as ::ffff: addresses that a
# folder's deny list misses (internal/olsweb/access.go), and the Compat
# tier's Apache listens on one IPv4 address. Such a server could not serve
# a website, and the panel would have no address to name.
preflight_public_ip() {
  case "$PUBLIC_IP_FROM" in
    no-ip)
      refuse "The ip command is not installed, so the installer cannot read this server's address, and --public-ip was not given." \
        "Sifruno serves websites over IPv4 only, and without --public-ip the installer reads the public IPv4 address from the default route with ip, from the iproute package." \
        "Install it with dnf install iproute, then run this again, or run this again with --public-ip and this server's public IPv4 address, such as --public-ip 203.0.113.10."
      ;;
    no-ipv4)
      refuse "This server has no IPv4 address on its default route, and --public-ip was not given." \
        "Sifruno serves websites over IPv4 only, so it needs the public IPv4 address visitors reach this server at." \
        "Run this again with --public-ip and that address, such as --public-ip 203.0.113.10. If the server has no IPv4 address at all, ask your provider for one first."
      ;;
  esac
}

main() {
  parse_args "$@"
  find_public_ip
  preflight
  if [ "$REFUSALS" -gt 0 ] && [ "$DRY_RUN" = no ]; then
    printf '\ninstall.sh: %d check(s) refused this server. Nothing was changed.\n' "$REFUSALS" >&2
    exit 1
  fi
  verify_release

  if [ "$DRY_RUN" = yes ]; then
    printf '\nPlan (dry run: none of this is done now)\n'
  fi
  keep_previous_release
  step "Add the LiteSpeed, EPEL, CRB and Remi repositories$([ "$DNS" = no ] || printf ', and PowerDNS 5.1 (--dns)')" step_repositories
  step "Install OpenLiteSpeed, LSPHP 8.3, MariaDB 10.11, cronie and Apache (for the Compat tier; left off)$([ "$DNS" = no ] || printf ', and PowerDNS with its LMDB backend')$([ "$CONTAINERS" = no ] || printf ', and Podman (--containers)')$([ "$WAF" = no ] || printf ", and OpenLiteSpeed's ModSecurity module (--waf)")" step_packages
  step "Label $HOMES, create the system user $PANEL_USER and Sifruno's folders in /etc and /var/lib" step_host_folders
  step "Set passwd, group and shadow in $NSSWITCH to files (backup, check, automatic rollback)" step_nsswitch
  step "Write the sshd policy $SSHD_DROPIN (backup, sshd -t, automatic rollback, reload)" step_sshd
  step "Add Sifruno's include, namespace isolation and the cache module to OpenLiteSpeed's config (backup)" step_openlitespeed
  step "Let each site's PHP run in its account's user slice: cgroups 1 in OpenLiteSpeed's CGIRLimit (backup, config test)" step_ols_cgroups
  step "Bound each hosting account to 4096 processes, the largest plan, in PAM sessions: $LIMITS_FILE" step_limits
  step "Install WP-CLI $WPCLI_VERSION in $PREFIX, checked against its pinned sha512" step_wpcli
  step "Install restic $RESTIC_VERSION in $PREFIX for backups, checked against its pinned sha256" step_restic
  step "Install phpMyAdmin $PMA_VERSION in $PMA_DIR (pinned sha256), its user $PMA_USER, and its OpenLiteSpeed vhost on $PMA_LISTEN (backup, config test)" step_phpmyadmin
  # After phpMyAdmin's step: on a new server its loopback listener is the
  # only one left for OpenLiteSpeed's vhosts until the broker writes the
  # websites' listeners, and with no listener at all OpenLiteSpeed's
  # workers exit at start ("No listener is available, stop server!").
  step "Put OpenLiteSpeed's WebAdmin console on 127.0.0.1 and remove the package's sample site on 8088 (backups, config test; a stop and start when a listener moves)" step_ols_listeners
  step "Keep MariaDB on loopback: bind-address 127.0.0.1 in $MARIADB_DROPIN (backup; a running MariaDB that listens beyond loopback restarts once)" step_mariadb
  step "Enable and start MariaDB, OpenLiteSpeed and crond" step_services
  step "Create the panel's MariaDB admin user and its 0600 option file $DB_ADMIN_CNF" step_db_admin
  if [ -z "$DNS_SECOND" ] && [ -f "$INSTALL_OPTIONS" ]; then
    DNS_SECOND_WAS="$(sed -n 's/^dns_second=//p' "$INSTALL_OPTIONS")"
  fi
  if [ "$DNS" = yes ]; then
    step "Make PowerDNS's API key once: $PDNS_KEY (root, 0600) and its scrypt hash in $PDNS_KEY_HASH" step_pdns_key
    step "Write $PDNS_CONF (LMDB zones, API on $PDNS_API_LISTEN; backup, config check), enable and start PowerDNS, check its API takes the key" step_pdns
  fi
  if [ -n "$DNS_SECOND" ]; then
    step "Make the DNS transfer key once: $DNS_TRANSFER_KEY (root, 0600), and give it to PowerDNS" step_dns_second
  fi
  if [ "$EMAIL" = yes ]; then
    step "Install the mail server Stalwart $STALWART_VERSION at $STALWART_BIN (pinned sha256), its user $STALWART_USER, its folders and its spam rules" step_stalwart_files
    step "Make the certificates of the mail server's management port, and a self-signed one for $MAIL_HOST where there is none" step_stalwart_tls
    step "Set the mail server's settings and make the broker's API keys $MAIL_ETC/api.key and $MAIL_ETC/settings.key (root, 0600), with the mail server cut off from the network" step_stalwart_setup
    step "Write $STALWART_UNIT and the nightly $STALWART_BACKUPS_UNIT.timer, start them, check the mail ports, the certificate check, the keys and that Exchange is off" step_stalwart_start
  fi
  # Before webmail: its vhost serves this folder, and OpenLiteSpeed's config
  # test refuses a path that is not there.
  step "Create the ACME challenge folder $ACME_DIR" step_acme
  if webmail_on; then
    step "Install webmail for $MAIL_HOST: Roundcube $WEBMAIL_VERSION in $WEBMAIL_DIR (pinned sha256), its user $WEBMAIL_USER, its databases in $WEBMAIL_STATE, its OpenLiteSpeed vhost (backup, config test) and the daily $WEBMAIL_CLEAN_UNIT.timer" step_webmail
  elif [ "$EMAIL" = yes ] && [ "$DRY_RUN" = yes ]; then
    echo "   -- no webmail: $MAIL_HOST is also the panel's name"
  fi
  if [ "$WAF" = yes ]; then
    step "Install the web application firewall's rules in $WAF_DIR: the OWASP Core Rule Set $WAF_CRS_VERSION and its WordPress exclusions $WAF_WP_VERSION (pinned sha256), Sifruno's base file, the log folder $WAF_LOG_DIR and $WAF_LOGROTATE; the server's error log at NOTICE (backup, config test). It stays off until an admin turns it on in Security" step_waf
  elif [ "$DRY_RUN" = yes ]; then
    echo "   -- no web application firewall (it needs --waf)"
  fi
  step "Create the LSCache stores folder $CACHE_DIR and remove unused stores earlier releases left in $LSWS/cachedata (as OpenLiteSpeed's user)" step_lscache
  step "Install the programs in $BIN_DIR and the panel UI in $UI_DIR" step_programs
  step "Check the host policy with hostbroker --check-host" step_check_host
  step "Prepare the broker's and the panel's folders with hostsetup --apply" step_layout
  step "Write $BROKER_UNIT and $PANEL_UNIT in $UNIT_DIR, and this run's options in $INSTALL_OPTIONS for updates from the panel" step_units
  # Before the units start: the panel asks Let's Encrypt for its
  # certificate over port 80 soon after it starts.
  if [ "$PROTECT_SIGNINS" = yes ]; then
    step "Install firewalld and fail2ban, open $(firewall_words) and the ports SSH listens on, and start firewalld if it does not run (--protect-signins)" step_protect_signins
  fi
  if [ "$FIREWALL" = yes ]; then
    step "When firewalld runs, open $(firewall_words) in its default zone (--permanent, then a reload); otherwise change nothing" step_firewall
  elif [ "$DRY_RUN" = yes ]; then
    echo "   -- --no-firewall: firewalld is left as it is"
  fi
  if [ "$START" = yes ]; then
    step "Run the broker's startup check, enable and start both units, wait for the panel to answer" step_start
  elif [ "$DRY_RUN" = yes ]; then
    echo "   -- --no-start: the two units are not enabled or started"
  fi

  if [ "$DRY_RUN" = yes ]; then
    print_units
    print_first_run
    print_public_ip
    print_dns_nameservers
    print_dns_second_removed
    print_email
    print_rollback
    if [ "$REFUSALS" -gt 0 ]; then
      printf '\nDry run: nothing was changed. A real run stops at the %d refused check(s) above.\n' "$REFUSALS"
      exit 1
    fi
    printf '\nDry run: nothing was changed. The checks pass, so a real run would go ahead.\n'
    exit 0
  fi

  log "Sifruno is installed"
  if [ "${#CHANGES[@]}" -eq 0 ]; then
    echo "Changed in this run: nothing"
  else
    echo "Changed in this run:"
    printf '  - %s\n' "${CHANGES[@]}"
  fi
  print_first_run
  print_public_ip
  print_dns_nameservers
  print_email
  print_rollback
}

# The dev VM's installer-sshd proof loads the functions alone, to check the
# sshd pre-checks without installing anything.
[ "${SIFRUNO_INSTALL_FUNCTIONS_ONLY:-}" = 1 ] || main "$@"
