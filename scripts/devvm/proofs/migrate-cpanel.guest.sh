#!/usr/bin/env bash
# Migration v1 proof, guest side (proof.sh migrate-cpanel copies it in).
# Runs as root in the dev VM:  migrate-cpanel.guest.sh DIR PORT [whm|cert|archive|php]
# (and directadmin, cyberpanel and plesk, which proof.sh passes itself).
# DIR holds the panel (sifruno, dist.tgz, state.tgz); the panel listens on
# 127.0.0.1:PORT as sifpanel with the broker and the MariaDB option file.
# With whm, the SSH path's sections are left out and the WHM login path
# runs instead (whm_proof below). With cert, the old sites serve https with
# certificates from a throwaway CA and the moves copy them (cert_proof
# below). With php, four more old sites run PHP 7.4, 8.0, 8.1 and 8.2, and
# the moves install their versions or run the nearest installed one
# (php_proof below). With directadmin (proof.sh migrate-directadmin), a
# DirectAdmin-layout backup file is moved (directadmin_proof below). With
# cyberpanel (proof.sh migrate-cyberpanel), a CyberPanel-layout one is
# (cyberpanel_proof below). With plesk (proof.sh migrate-plesk), a
# Plesk-layout one is (plesk_proof below).
# KEEP_STANDIN=1 keeps the stand-in
# container running afterwards, for screenshots; remove it with
# podman rm -f NAME.
#
# THE OLD SERVER HERE IS A STAND-IN, NOT cPANEL. cPanel's software is
# licensed and is not installed or analysed. A Podman container (AlmaLinux
# 9.6, pinned by digest) plays a cPanel server: sshd for root, MariaDB,
# Apache with PHP-FPM serving /home/<user>/public_html, cronie's crontab,
# and two small scripts at /usr/local/cpanel/bin/whmapi1 and
# /usr/local/cpanel/bin/uapi that print the JSON shapes cPanel's public API
# documentation gives for listaccts, domainuserdata,
# php_get_vhost_versions, export_zone_files, Mysql list_databases and
# list_users, for exactly the accounts this script makes. Six accounts:
#   shop<id>   WordPress with the .htaccess blocks of WP Rocket, Wordfence,
#              Solid Security and the hardening guide (<Files> rules for
#              wp-config.php, xmlrpc.php, .user.ini ...), cPanel's PHP
#              handler block, an ErrorDocument and two redirects, which
#              move Native, the CORS and X-Robots-Tag headers as notes to
#              accept, a backup index.php.bak the copy refuses, cPanel's
#              MultiPHP INI block of php_value and php_flag lines, which
#              the copy carries into its vhost's phpIniOverride (each
#              setting reads back the same through PHP on both servers),
#              a .user.ini with the same settings and Wordfence's
#              auto_prepend_file, whose note keeps the gate closed until
#              accepted, and the
#              stock Akismet plugin, whose .htaccess
#              (deny all, a <FilesMatch> allow-list, Apache 2.2 and 2.4
#              branches) the converter turns into an OpenLiteSpeed rule: the
#              full path, from discovery to the DNS records, with the closed
#              folder and its open files checked
#   staff<id>  a password-protected folder (.htaccess + a user file in
#              .htpasswds, as cPanel's Directory Privacy keeps it) and a
#              folder closed with Deny from all, two address-list folders
#              and root rewrite rules into the closed folders: all converted
#              or kept, so the site moves and answers 401 without the
#              password, 200 with it, 403 for the closed folder, the lists
#              by client address, and every other spelling of the paths
#   odd<id>    an .htaccess with a directive the converter does not know:
#              refused before anything is created, naming its file and line;
#              then Wordfence's mod_php block, whose php_value
#              auto_prepend_file line is refused the same way
#   trig<id>   a PHP site whose database has a trigger: the copy fails at
#              the database and the job removes what it created
#   race<id>   a tenant that swaps a folder for a link to /root while the
#              copy runs: the old server reads the home as the account,
#              so nothing of /root reaches this server
#   hard<id>   a tenant holding a hard link to a root-only file: the copy
#              stops on what the account may not read; nothing arrives
# Every check prints PASS or FAIL; the exit status is the number of FAILs.
set -uo pipefail

DIR="${1:?usage: migrate-cpanel.guest.sh DIR PORT [whm|cert|archive|php]}"
PORT="${2:?usage: migrate-cpanel.guest.sh DIR PORT [whm|cert|archive|php]}"
MODE="${3:-ssh}"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
# Where an uploaded backup file lies, beside the state that updates copy.
UPLOADED=/var/lib/sifruno-mailfile
LSWS=/usr/local/lsws
WPCLI=/usr/local/lib/sifruno/wp-cli-3.0.1.phar
# docker.io/library/almalinux:9.6, linux/amd64, pushed 2025-11-17.
IMAGE=docker.io/library/almalinux@sha256:1d06c00a6025b4faf042d3827d9ea8dc6b7a75278cacc1c1399dcc7a89c07a01
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
CTR="sifruno-cpanel-standin-$RUNID"
SHOP="shop$RUNID" STAFF="staff$RUNID" TRIG="trig$RUNID" RACE="race$RUNID" HARD="hard$RUNID" ODD="odd$RUNID"
SHOP_DOMAIN="$SHOP.proof.test" STAFF_DOMAIN="$STAFF.proof.test" TRIG_DOMAIN="$TRIG.proof.test" RACE_DOMAIN="$RACE.proof.test" HARD_DOMAIN="$HARD.proof.test" ODD_DOMAIN="$ODD.proof.test"
# Only root may read these on the stand-in; neither may reach this server.
ROOT_MARK="root-only-$RUNID-$(head -c 8 /dev/urandom | od -An -tx1 | tr -d ' \n')"
TITLE="Stand-in cPanel site $RUNID"
API="http://127.0.0.1:$PORT"
WORK="$(mktemp -d /root/migrate-cpanel.XXXXXX)"
chmod 0700 "$WORK"
JAR="$WORK/cookies"
fails=0

# A function or program that is not there ends the run: without this a mode
# whose section is missing would end with "every check passed". Fd 3, since
# check discards the output of what it runs.
exec 3>&1
command_not_found_handle() {
  printf 'FAIL  no such command or function: %s\nRESULT: the run stopped\n' "$1" >&3
  kill -TERM $$
  exit 127
}

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
in_ctr() { podman exec "$CTR" bash -c "$1"; }
secret() { head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20; }
json() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2], {'d': d}))" "$1" "$2" 2>/dev/null; }
verify_differences() { # what the comparison in $WORK/job.json names, when it did not pass
  test "$(json "$WORK/job.json" "d['job']['migration']['verify']['cutover_allowed']")" = True && return
  python3 -c "import json,sys; [print('    ' + l) for l in json.load(open(sys.argv[1]))['job']['migration']['verify']['lines'] if not l.startswith('PASS')]" "$WORK/job.json"
}
# call METHOD PATH [BODYFILE]: the answer goes to $WORK/answer.json, the
# status to $code. Bodies go through files, never arguments.
call() {
  local data=()
  [ -n "${3:-}" ] && data=(--data "@$3")
  code="$(curl -s -o "$WORK/answer.json" -w '%{http_code}' -b "$JAR" -c "$JAR" -H "Origin: $API" -H "X-CSRF-Token: ${CSRF:-}" \
    -H 'Content-Type: application/json' -X "$1" "${data[@]}" "$API$2")"
}
body() { printf '%s' "$2" > "$WORK/$1.json"; echo "$WORK/$1.json"; }
sample_start() { ( while :; do ps -eo args >> "$WORK/ps-samples.txt"; sleep 0.5; done ) & sampler=$!; }
sample_stop() { kill "$sampler" 2>/dev/null; wait "$sampler" 2>/dev/null; }
# shellcheck disable=SC2317 # called by the EXIT trap below
cleanup() {
  sample_stop 2>/dev/null
  if [ -n "${ANCHOR:-}" ] && [ -e "$ANCHOR" ]; then
    rm -f "$ANCHOR" && update-ca-trust extract
  fi
  if [ "${KEEP_STANDIN:-0}" = 1 ]; then
    echo "# kept: the stand-in $CTR and its /etc/hosts lines"
    return
  fi
  podman rm -f "$CTR" >/dev/null 2>&1
  sed -i "/ # sifruno-migrate-proof-$RUNID\$/d" /etc/hosts
}
trap cleanup EXIT

echo "# Migration v1: one website account from a cPanel stand-in over root SSH"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed mariadb-server podman rsync openssh-clients | paste -sd ' ')"
echo "# accounts $SHOP, $STAFF, $ODD, $TRIG, $RACE, $HARD; container $CTR from $IMAGE"

# cert mode: a throwaway CA, root and intermediate, and certificates for
# the old sites: shop and staff valid for 90 days, race expired on
# 2026-10-01. The root stands for a public CA: it joins this server's trust
# store for the run (cleanup removes it), so the broker's check and the
# comparison trust it as they would a public one. The panel gets website
# certificates on (--acme-email) with an ACME directory nothing answers at,
# so it records the copied certificates and orders none.
CA="$WORK/ca"
ACME_ARGS=""
ca_leaf() { # ca_leaf NAME DOMAIN [START END]: an RSA 2048 key and a leaf from the intermediate
  openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$CA/$1.key" 2>/dev/null
  openssl req -new -key "$CA/$1.key" -subj "/CN=$2" -out "$CA/$1.csr" 2>/dev/null
  printf 'basicConstraints=critical,CA:false\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:%s,DNS:www.%s,DNS:mail.%s\n' "$2" "$2" "$2" > "$CA/$1.ext"
  if [ -n "${3:-}" ]; then
    openssl ca -batch -config "$CA/ca.cnf" -cert "$CA/inter.pem" -keyfile "$CA/inter.key" -in "$CA/$1.csr" -out "$CA/$1.pem" \
      -startdate "$3" -enddate "$4" -extfile "$CA/$1.ext" -notext -md sha256 >/dev/null 2>&1
  else
    openssl x509 -req -in "$CA/$1.csr" -CA "$CA/inter.pem" -CAkey "$CA/inter.key" -set_serial "0x$(openssl rand -hex 8)" -days 90 -sha256 -extfile "$CA/$1.ext" -out "$CA/$1.pem" 2>/dev/null
  fi
}
fingerprint_of() { openssl x509 -noout -fingerprint -sha256 -in "$1" 2>/dev/null | sed 's/.*=//'; }
if [ "$MODE" = cert ]; then
  echo
  echo "## 0. A throwaway certificate authority (the proof's, not public)"
  install -d -m 0700 "$CA" "$CA/new"
  : > "$CA/index.txt"
  echo 1000 > "$CA/serial"
  printf '[ ca ]\ndefault_ca = proof\n[ proof ]\ndatabase = %s/index.txt\nnew_certs_dir = %s/new\nserial = %s/serial\ndefault_md = sha256\npolicy = any\nunique_subject = no\n[ any ]\ncommonName = supplied\n' "$CA" "$CA" "$CA" > "$CA/ca.cnf"
  openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$CA/root.key" 2>/dev/null
  openssl req -x509 -new -key "$CA/root.key" -subj "/CN=Sifruno proof root $RUNID" -days 30 -sha256 \
    -addext basicConstraints=critical,CA:true -addext keyUsage=critical,keyCertSign,cRLSign -out "$CA/root.pem" 2>/dev/null
  openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$CA/inter.key" 2>/dev/null
  openssl req -new -key "$CA/inter.key" -subj "/CN=Sifruno proof intermediate $RUNID" -out "$CA/inter.csr" 2>/dev/null
  printf 'basicConstraints=critical,CA:true,pathlen:0\nkeyUsage=critical,keyCertSign,cRLSign\n' > "$CA/inter.ext"
  openssl x509 -req -in "$CA/inter.csr" -CA "$CA/root.pem" -CAkey "$CA/root.key" -set_serial 2 -days 30 -sha256 -extfile "$CA/inter.ext" -out "$CA/inter.pem" 2>/dev/null
  ca_leaf shop "$SHOP_DOMAIN"
  ca_leaf staff "$STAFF_DOMAIN"
  ca_leaf race "$RACE_DOMAIN" 20260801000000Z 20261001000000Z
  for leaf in shop staff race; do
    echo "  $leaf: $(openssl x509 -noout -subject -enddate -ext subjectAltName -in "$CA/$leaf.pem" 2>/dev/null | tr '\n' ' ' | tr -s ' ' | sed 's/ *$//')"
  done
  check "the shop and staff certificates chain to the proof's root through the intermediate" bash -c "openssl verify -CAfile $CA/root.pem -untrusted $CA/inter.pem $CA/shop.pem $CA/staff.pem"
  check "the race certificate expired on 2026-10-01" bash -c "! openssl x509 -checkend 0 -noout -in $CA/race.pem && openssl x509 -noout -enddate -in $CA/race.pem | grep -q 'Oct  1 00:00:00 2026 GMT'"
  ANCHOR="/etc/pki/ca-trust/source/anchors/sifruno-proof-$RUNID.pem"
  cp "$CA/root.pem" "$ANCHOR" && update-ca-trust extract
  check "this server's trust store holds the proof's root for the run" grep -q "$(sed -n 2p "$CA/root.pem")" /etc/pki/tls/certs/ca-bundle.crt
  ACME_ARGS="--acme-email proof@example.com --acme-directory https://127.0.0.1:9/directory"
fi

echo
echo "## 1. The broker and the panel"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
VMIP="$(ip -4 -o route get 192.0.2.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker runs with the web operation on" test -S "$SOCKET"
cd "$DIR" || exit 1
tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$DIR" && chmod 0755 sifruno
restorecon -R "$DIR" 2>/dev/null
pkill -x sifruno 2>/dev/null
# The panel outlives this script: with fd 3 open, ssh would wait for it.
runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
  --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf --dns-ip $VMIP $ACME_ARGS > panel.log 2>&1 3>&- &"
for _ in $(seq 1 90); do curl -fs -o /dev/null "$API/" && break; sleep 2; done
check "the panel answers on 127.0.0.1:$PORT as sifpanel, its DNS address $VMIP" curl -fs -o /dev/null "$API/"
for tool in /usr/bin/rsync /usr/bin/ssh /usr/bin/ssh-keyscan /usr/bin/cp /usr/bin/mariadb; do
  check "$tool is a root-owned program the broker admits" test "$(stat -c '%U' "$tool" 2>/dev/null)" = root
done

echo
echo "## 2. The cPanel stand-in (Podman, not cPanel)"
podman pull -q "$IMAGE" >/dev/null 2>&1
check "the stand-in's base image is the pinned digest" test "$(podman image inspect -f '{{.Digest}}' "$IMAGE" 2>/dev/null)" = "${IMAGE#*@}"
# AUDIT_WRITE: EL9's sshd fails a public-key sign-in when it cannot write
# the audit record ("linux_audit_write_entry failed"), and Podman's default
# capabilities leave it out, so without it every key is refused.
podman run -d --name "$CTR" --cap-add AUDIT_WRITE --hostname cpanel-standin "$IMAGE" sleep infinity >/dev/null
# Certificates an admin added to this server's trust store (a proxy that
# signs with its own CA) go to the stand-in too, or its dnf reaches nothing.
tar -C /etc/pki/ca-trust/source/anchors --exclude 'sifruno-proof-*' -cf - . |
  podman exec -i "$CTR" tar -xf - -C /etc/pki/ca-trust/source/anchors && in_ctr "update-ca-trust extract"
CIP="$(podman inspect -f '{{.NetworkSettings.IPAddress}}' "$CTR")"
echo "  stand-in address: ${CIP:-none}"
in_ctr "dnf -y -q module enable php:8.3 >/dev/null 2>&1 || dnf -y -q module enable php:8.2 >/dev/null 2>&1; \
  dnf -y -q install openssh-server rsync mariadb-server httpd php-fpm php-cli php-mysqlnd php-json php-gd php-xml php-mbstring php-pecl-zip cronie procps-ng python3 openssl >/dev/null 2>&1"
PHPXY="$(in_ctr "php -r 'echo PHP_MAJOR_VERSION.PHP_MINOR_VERSION;'" 2>/dev/null)"
echo "  stand-in PHP: ${PHPXY:-none} (reported to Sifruno as ea-php$PHPXY)"
check "the stand-in has sshd, MariaDB, Apache, PHP-FPM, rsync and crontab" in_ctr "test -x /usr/sbin/sshd -a -x /usr/sbin/httpd -a -x /usr/sbin/php-fpm -a -x /usr/bin/rsync -a -x /usr/bin/crontab -a -n '$PHPXY'"
# This server runs that PHP for the copy.
if [ -n "$PHPXY" ] && [ ! -x "$LSWS/lsphp$PHPXY/bin/lsphp" ]; then
  dnf -y -q install "lsphp$PHPXY" "lsphp$PHPXY-common" "lsphp$PHPXY-mysqlnd" >/dev/null 2>&1
fi
check "this server has LSPHP $PHPXY for the copy" test -x "$LSWS/lsphp$PHPXY/bin/lsphp"
# OpenSSH 9.8 and later (the stand-in's packages now bring 9.9) block a
# source address for a while after refused sign-ins (PerSourcePenalties:
# authfail 5 s each, enforced from 15 s). The stand-in keeps OpenSSH's
# defaults, as real servers run it: finishing a move proves the key gone
# in the sign-in that removed it, so no move's finish is refused.
in_ctr "ssh-keygen -A >/dev/null; mkdir -p /root/.ssh && chmod 700 /root/.ssh && : > /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys; \
  sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin prohibit-password/' /etc/ssh/sshd_config; /usr/sbin/sshd -E /var/log/sshd-proof.log; \
  mariadb-install-db --user=mysql >/dev/null 2>&1; (mysqld_safe --user=mysql >/dev/null 2>&1 &); \
  mkdir -p /run/php-fpm && php-fpm -D; httpd -k start" >/dev/null 2>&1
for _ in $(seq 1 30); do in_ctr "mysql -e 'select 1'" >/dev/null 2>&1 && break; sleep 1; done
check "the stand-in's MariaDB, sshd and Apache run" in_ctr "mysql -e 'select 1' && pgrep -x sshd && pgrep httpd"
penalties="$(in_ctr "/usr/sbin/sshd -T 2>/dev/null | grep -i '^persourcepenalties '")"
echo "  stand-in sshd: $(in_ctr 'rpm -q openssh-server'); ${penalties:-no PerSourcePenalties line}"
check "the stand-in's sshd keeps OpenSSH's penalties on, at their defaults (PerSourcePenalties is not in its sshd_config)" \
  bash -c "[ -n \"\$1\" ] && [ \"\$1\" != 'persourcepenalties no' ] && ! podman exec $CTR grep -qi '^ *PerSourcePenalties' /etc/ssh/sshd_config" _ "$penalties"

podman cp "$WPCLI" "$CTR:/usr/local/bin/wp-cli.phar"
SHOP_PW="$(secret)" STAFF_PW="$(secret)" TRIG_PW="$(secret)" HT_PW="$(secret)"
printf '%s' "$SHOP_PW" > "$WORK/shop.pw"
{
  echo "set -e"
  # cPanel's layout: public_html is the user's with the web server's group
  # (nobody there, apache here), 0750; inside it, folders are 0755 and files
  # 0644, the user's own, so the web server reads them as anyone may. The
  # shop site is the exception: a hardened site its web server reads through
  # the group alone (D-0001, below).
  for u in "$SHOP" "$STAFF" "$TRIG" "$RACE" "$HARD" "$ODD"; do
    echo "useradd -m -d /home/$u $u; chmod 0711 /home/$u; install -d -o $u -g apache -m 0750 /home/$u/public_html"
  done
  echo "cat > /etc/httpd/conf.d/standin.conf <<'CONF'"
  for pair in "$SHOP:$SHOP_DOMAIN" "$STAFF:$STAFF_DOMAIN" "$TRIG:$TRIG_DOMAIN" "$RACE:$RACE_DOMAIN" "$HARD:$HARD_DOMAIN" "$ODD:$ODD_DOMAIN"; do
    u="${pair%%:*}" d="${pair#*:}"
    printf '<VirtualHost *:80>\n  ServerName %s\n  ServerAlias www.%s\n  DocumentRoot /home/%s/public_html\n  <Directory /home/%s/public_html>\n    AllowOverride All\n    Require all granted\n  </Directory>\n</VirtualHost>\n' "$d" "$d" "$u" "$u"
  done
  echo "CONF"
  # Databases and users as cPanel makes them: prefixed, a grant on the
  # escaped name, mysql_native_password.
  echo "mysql <<'SQL'"
  echo "CREATE DATABASE ${SHOP}_wp; CREATE USER '${SHOP}_wpu'@'localhost' IDENTIFIED BY '$SHOP_PW'; GRANT ALL PRIVILEGES ON \`${SHOP}\\_wp\`.* TO '${SHOP}_wpu'@'localhost';"
  echo "CREATE DATABASE ${STAFF}_db; CREATE USER '${STAFF}_u'@'localhost' IDENTIFIED BY '$STAFF_PW'; GRANT ALL PRIVILEGES ON \`${STAFF}\\_db\`.* TO '${STAFF}_u'@'localhost';"
  echo "CREATE DATABASE ${TRIG}_app; CREATE USER '${TRIG}_appu'@'localhost' IDENTIFIED BY '$TRIG_PW'; GRANT ALL PRIVILEGES ON \`${TRIG}\\_app\`.* TO '${TRIG}_appu'@'localhost';"
  echo "CREATE TABLE ${TRIG}_app.orders (id INT PRIMARY KEY, total INT); CREATE TABLE ${TRIG}_app.audit (id INT);"
  echo "CREATE TRIGGER ${TRIG}_app.orders_audit AFTER INSERT ON ${TRIG}_app.orders FOR EACH ROW INSERT INTO ${TRIG}_app.audit VALUES (NEW.id);"
  echo "SQL"
  echo "httpd -k graceful"
} > "$WORK/standin-setup.sh"
podman cp "$WORK/standin-setup.sh" "$CTR:/root/standin-setup.sh"
check "the stand-in's four accounts, sites and databases are made" in_ctr "bash /root/standin-setup.sh"
in_ctr "rm -f /root/standin-setup.sh"
# WP-CLI unpacks the WordPress archive in memory: PHP's default 128M runs out.
WPRUN="php -d memory_limit=512M /usr/local/bin/wp-cli.phar --no-color"
wp() { in_ctr "cd /home/$SHOP/public_html && runuser -u $SHOP -- $WPRUN $*"; }
# WordPress 7.1.5, the current release on 2026-11-24, whose Akismet
# .htaccess the converter's test pins.
# WP-CLI 3 unpacks it with PHP's zip extension. It prints only what went wrong.
wp "core download --version=7.1.5 --quiet" 2>&1 | sed 's/^/  /'
# WordPress ships Akismet with an .htaccess of access rules (deny all, a
# <FilesMatch> allow-list, in Apache 2.2 and 2.4 branches). It stays: the
# converter must carry it to OpenLiteSpeed.
AKISMET="/home/$SHOP/public_html/wp-content/plugins/akismet"
check "the stand-in WordPress keeps the stock Akismet .htaccess (deny all, <FilesMatch>, both branches)" in_ctr "grep -q 'Require all denied' $AKISMET/.htaccess && grep -q 'Deny from all' $AKISMET/.htaccess && grep -q '<FilesMatch' $AKISMET/.htaccess"
echo "  Akismet $(in_ctr "sed -n 's/^ \* Version: //p' $AKISMET/akismet.php" 2>/dev/null), .htaccess sha256 $(in_ctr "sha256sum $AKISMET/.htaccess" 2>/dev/null | cut -d' ' -f1) (the converter's test pins WordPress 7.1.5's: 63553e7f...)"
podman cp "$WORK/shop.pw" "$CTR:/root/shop.pw"
in_ctr "cd /home/$SHOP/public_html && runuser -u $SHOP -- $WPRUN config create --dbname=${SHOP}_wp --dbuser=${SHOP}_wpu --prompt=dbpass < /root/shop.pw && rm -f /root/shop.pw" >/dev/null 2>&1
secret > "$WORK/admin.pw"
podman cp "$WORK/admin.pw" "$CTR:/root/admin.pw"
in_ctr "cd /home/$SHOP/public_html && runuser -u $SHOP -- $WPRUN core install --url=http://$SHOP_DOMAIN --title='$TITLE' --admin_user=standin --admin_email=standin@proof.test --skip-email --prompt=admin_password < /root/admin.pw && rm -f /root/admin.pw" >/dev/null 2>&1
wp "post create --post_title='Moved with Sifruno' --post_status=publish" >/dev/null 2>&1
# Pretty permalinks, so WordPress's rewrite block serves the post's address.
wp "rewrite structure '/%postname%/'" >/dev/null 2>&1
# A WordPress .htaccess with the blocks plugins write on cPanel:
# internal/htaccess/testdata/wordpress-plugins.htaccess (WP Rocket with
# its CDN fonts block, Solid Security's protected files and disabled
# XML-RPC, WordPress's rewrite block, Wordfence's .user.ini rule and the
# hardening guide's wp-config.php rule), then cPanel's PHP handler block,
# the common xmlrpc.php rule, an X-Robots-Tag header for PDFs, an
# ErrorDocument and two redirects. The access rules close names at the
# root; the redirects and error page move into the vhost; the CORS and
# X-Robots-Tag headers cannot be carried and are notes to accept.
podman cp "$BIN/wordpress-plugins.htaccess" "$CTR:/root/wordpress-plugins.htaccess"
# The site's PHP settings, as cPanel's MultiPHP INI Editor writes them into
# the root .htaccess for the DSO and LSAPI handlers. The stand-in runs
# PHP-FPM, for which those <IfModule> blocks are inert: it reads the same
# settings from the document root's .user.ini, where Wordfence's
# extended protection adds its auto_prepend_file (its "cgi" case). So the
# old site's PHP has these settings and runs wordfence-waf.php first; the
# copy gets the settings from the converted .htaccess lines, and the note
# says the firewall file does not run there.
{
  echo '# BEGIN cPanel-generated php ini directives, do not edit'
  echo '# Manual editing of this file may result in unexpected behavior.'
  for module in php8_module lsapi_module; do
    printf '<IfModule %s>\n' "$module"
    printf '   php_flag display_errors Off\n   php_value max_execution_time 300\n   php_value max_input_time 600\n   php_value max_input_vars 3000\n'
    printf '   php_value memory_limit 512M\n   php_value post_max_size 128M\n   php_value session.gc_maxlifetime 7200\n'
    printf '   php_value session.save_path "/var/cpanel/php/sessions/ea-php%s"\n' "$PHPXY"
    printf '   php_value upload_max_filesize 128M\n   php_flag zlib.output_compression Off\n</IfModule>\n'
  done
  echo '# END cPanel-generated php ini directives, do not edit'
} > "$WORK/php-ini.htaccess"
{
  echo '; cPanel-generated php ini directives, do not edit'
  printf 'display_errors = Off\nmax_execution_time = 300\nmax_input_time = 600\nmax_input_vars = 3000\nmemory_limit = 512M\n'
  printf 'post_max_size = 128M\nsession.gc_maxlifetime = 7200\nupload_max_filesize = 128M\nzlib.output_compression = Off\n\n'
  printf '; Wordfence WAF\nauto_prepend_file = '"'"'/home/%s/public_html/wordfence-waf.php'"'"'\n; END Wordfence WAF\n' "$SHOP"
} > "$WORK/user.ini"
# Stand-ins for Wordfence's loader and a page that prints the settings.
printf '<?php\ndefine("SIFRUNO_PROOF_WAF", true);\n' > "$WORK/wordfence-waf.php"
cat > "$WORK/sifruno-ini.php" <<'PHP'
<?php
header('Content-Type: application/json');
$out = ['sapi' => PHP_SAPI, 'waf' => defined('SIFRUNO_PROOF_WAF')];
foreach (['display_errors', 'max_execution_time', 'max_input_time', 'max_input_vars', 'memory_limit', 'post_max_size', 'session.gc_maxlifetime', 'upload_max_filesize', 'zlib.output_compression'] as $k) {
    $v = ini_get($k);
    // A flag reads back as "", "0" or "Off" when off: compare its meaning.
    $out[$k] = in_array($k, ['display_errors', 'zlib.output_compression'], true) ? (filter_var($v, FILTER_VALIDATE_BOOLEAN) ? 'on' : 'off') : $v;
}
echo json_encode($out);
PHP
for file in php-ini.htaccess user.ini wordfence-waf.php sifruno-ini.php; do podman cp "$WORK/$file" "$CTR:/root/$file"; done
in_ctr "{ cat /root/wordpress-plugins.htaccess; cat <<'HT'
# php -- BEGIN cPanel-generated handler, do not edit
# Set the \"ea-php$PHPXY\" package as the default \"PHP\" programming language.
<IfModule mime_module>
  AddHandler application/x-httpd-ea-php$PHPXY .php .php${PHPXY:0:1} .phtml
</IfModule>
# php -- END cPanel-generated handler, do not edit

# Block WordPress xmlrpc.php requests
<Files xmlrpc.php>
order deny,allow
deny from all
</Files>
<FilesMatch \"\\.pdf\$\">
Header set X-Robots-Tag \"noindex, nofollow\"
</FilesMatch>
ErrorDocument 403 /403.html
Redirect 301 /old-page /moved-with-sifruno
RedirectMatch 302 ^/archive/([0-9]+)/?\$ /?m=\$1
HT
} > /home/$SHOP/public_html/.htaccess; rm -f /root/wordpress-plugins.htaccess
cat /root/php-ini.htaccess >> /home/$SHOP/public_html/.htaccess; rm -f /root/php-ini.htaccess
mv /root/user.ini /home/$SHOP/public_html/.user.ini; mv /root/wordfence-waf.php /root/sifruno-ini.php /home/$SHOP/public_html/
echo '<?php echo 1; // sifruno-phtml-source' > /home/$SHOP/public_html/info.phtml
cp /home/$SHOP/public_html/index.php /home/$SHOP/public_html/index.php.bak
echo '<!doctype html><title>Forbidden</title><p>sifruno-error-page-403' > /home/$SHOP/public_html/403.html
install -d /home/$SHOP/public_html/wp-content/uploads/fonts
echo 'font' > /home/$SHOP/public_html/wp-content/uploads/fonts/proof.woff2
chown -R $SHOP:apache /home/$SHOP/public_html
find /home/$SHOP/public_html -type d -exec chmod 0750 {} +; find /home/$SHOP/public_html -type f -exec chmod 0640 {} +"
in_ctr "echo '*/15 * * * * php /home/$SHOP/public_html/wp-cron.php >/dev/null 2>&1' | crontab -u $SHOP -"
# staff: a password folder (the password file outside public_html, as
# cPanel's Directory Privacy keeps it, with a subfolder and a PHP page in
# it), a folder closed with Apache 2.2's Deny from all, a folder open to
# 127.0.0.2 only and one closed to it only (this server's copy is asked
# from 127.0.0.2 and 127.0.0.1; the old server sees neither), and root
# rewrite rules into the closed folders, which must not open them.
in_ctr "set -e; install -d -o $STAFF -g $STAFF -m 0755 /home/$STAFF/public_html/private /home/$STAFF/public_html/private/sub /home/$STAFF/public_html/backups /home/$STAFF/public_html/office /home/$STAFF/public_html/lobby
install -d -o $STAFF -g apache -m 0750 /home/$STAFF/.htpasswds /home/$STAFF/.htpasswds/public_html /home/$STAFF/.htpasswds/public_html/private
echo '<?php echo \"Staff site\";' > /home/$STAFF/public_html/index.php
echo 'Payroll' > /home/$STAFF/public_html/private/index.html
echo 'Payroll archive' > /home/$STAFF/public_html/private/sub/index.html
echo '<?php echo \"Payroll from PHP\";' > /home/$STAFF/public_html/private/report.php
printf '# Directory Privacy\nstaff:%s\n' \"\$(openssl passwd -apr1 '$HT_PW')\" > /home/$STAFF/.htpasswds/public_html/private/passwd
printf 'AuthType Basic\nAuthName \"Staff area\"\nAuthUserFile /home/$STAFF/.htpasswds/public_html/private/passwd\nRequire valid-user\n' > /home/$STAFF/public_html/private/.htaccess
printf 'Order Deny,Allow\nDeny from all\n' > /home/$STAFF/public_html/backups/.htaccess
echo 'dump' > /home/$STAFF/public_html/backups/backup.sql
echo 'notes' > /home/$STAFF/public_html/backups/notes.txt
printf 'Order Deny,Allow\nDeny from all\nAllow from 127.0.0.2\n' > /home/$STAFF/public_html/office/.htaccess
echo 'Office' > /home/$STAFF/public_html/office/index.html
printf 'Order Allow,Deny\nAllow from all\nDeny from 127.0.0.2\n' > /home/$STAFF/public_html/lobby/.htaccess
echo 'Lobby' > /home/$STAFF/public_html/lobby/index.html
printf 'RewriteEngine On\nRewriteRule ^pub/(.*)\$ /private/\$1 [L]\nRewriteRule ^old-backups/(.*)\$ /backups/\$1 [L]\n' > /home/$STAFF/public_html/.htaccess
chown -R $STAFF:$STAFF /home/$STAFF/public_html; chgrp apache /home/$STAFF/public_html
chown $STAFF:apache /home/$STAFF/.htpasswds/public_html/private/passwd; chmod 0640 /home/$STAFF/.htpasswds/public_html/private/passwd"
# odd: a directive the converter does not know.
in_ctr "set -e; echo 'Odd site' > /home/$ODD/public_html/index.html; install -d -o $ODD -g apache -m 0750 /home/$ODD/public_html/tools
printf 'Deny from all\nSifrunoProofUnknown On\n' > /home/$ODD/public_html/tools/.htaccess
chown -R $ODD:apache /home/$ODD/public_html"
in_ctr "echo '<?php echo \"Orders\";' > /home/$TRIG/public_html/index.php; chown -R $TRIG:apache /home/$TRIG/public_html"
in_ctr "set -e; printf '%s\n' '$ROOT_MARK' > /root/standin-secret.txt; chmod 0600 /root/standin-secret.txt
printf '%s\n' '$ROOT_MARK' > /root/standin-linked.txt; chmod 0600 /root/standin-linked.txt
ln /root/standin-linked.txt /home/$HARD/public_html/linked.txt
echo '<?php echo \"Hard\";' > /home/$HARD/public_html/index.php; chown $HARD:apache /home/$HARD/public_html/index.php
install -d -o $RACE -g apache -m 0750 /home/$RACE/public_html/assets
echo '<?php echo \"Race\";' > /home/$RACE/public_html/index.php; echo 'a' > /home/$RACE/public_html/assets/a.css
chown $RACE:apache /home/$RACE/public_html/index.php /home/$RACE/public_html/assets/a.css"

# php mode: four more sites, each on its own PHP version as cPanel's
# MultiPHP runs them (ea-php74, ea-php80, ea-php81, ea-php82), here with
# Remi's PHP-FPM builds for EL9 side by side (Remi's safe repository: the
# same 7.4.33, 8.0.30, 8.1.34 and 8.2.36 LiteSpeed builds lsphp from). Each
# virtual host hands .php to its own version's PHP-FPM socket. The sites
# print the same page on any version, and phpinfo.php says which runs.
EXTRA_ACCOUNTS=""
if [ "$MODE" = php ]; then
  echo
  echo "## 2b. Four more sites on the stand-in run PHP 7.4, 8.0, 8.1 and 8.2 (Remi's PHP-FPM)"
  in_ctr "dnf -y -q install epel-release >/dev/null 2>&1; dnf -y -q install https://rpms.remirepo.net/enterprise/remi-release-9.rpm >/dev/null 2>&1; \
    dnf -y -q install php74-php-fpm php80-php-fpm php81-php-fpm php82-php-fpm >/dev/null 2>&1"
  echo "  $(in_ctr "rpm -q php74-php-fpm php80-php-fpm php81-php-fpm php82-php-fpm" 2>/dev/null | paste -sd ' ')"
  : > "$WORK/standin-php.conf"
  {
    echo "set -e"
    for v in 74 80 81 82; do
      u="old$v$RUNID" d="old$v$RUNID.proof.test"
      sock="$(in_ctr "sed -n 's/^listen = //p' /etc/opt/remi/php$v/php-fpm.d/www.conf" 2>/dev/null)"
      echo "useradd -m -d /home/$u $u; chmod 0711 /home/$u; install -d -o $u -g apache -m 0750 /home/$u/public_html"
      echo "echo '<?php echo \"Hello from $d\";' > /home/$u/public_html/index.php"
      echo "echo '<?php phpinfo();' > /home/$u/public_html/phpinfo.php"
      echo "chown $u:apache /home/$u/public_html/index.php /home/$u/public_html/phpinfo.php"
      echo "mkdir -p $(dirname "${sock:-/run/none/x}"); /opt/remi/php$v/root/usr/sbin/php-fpm -D"
      printf '<VirtualHost *:80>\n  ServerName %s\n  ServerAlias www.%s\n  DocumentRoot /home/%s/public_html\n  <Directory /home/%s/public_html>\n    AllowOverride All\n    Require all granted\n  </Directory>\n  <FilesMatch "\\.php$">\n    SetHandler "proxy:unix:%s|fcgi://php%s"\n  </FilesMatch>\n</VirtualHost>\n' \
        "$d" "$d" "$u" "$u" "$sock" "$v" >> "$WORK/standin-php.conf"
      EXTRA_ACCOUNTS="$EXTRA_ACCOUNTS$u $d $v"$'\n'
    done
    # Remi's packages each add a global .php handler for their own version
    # (phpXX-php.conf), and the last one would take every other site; the
    # virtual hosts above set it per site instead.
    echo "rm -f /etc/httpd/conf.d/php74-php.conf /etc/httpd/conf.d/php80-php.conf /etc/httpd/conf.d/php81-php.conf /etc/httpd/conf.d/php82-php.conf"
    echo "cp /root/standin-php.conf /etc/httpd/conf.d/standin-php.conf; httpd -t; httpd -k graceful"
  } > "$WORK/standin-php.sh"
  podman cp "$WORK/standin-php.sh" "$CTR:/root/standin-php.sh"
  podman cp "$WORK/standin-php.conf" "$CTR:/root/standin-php.conf"
  check "the stand-in makes the four sites, each handing .php to its own version's PHP-FPM" in_ctr "bash /root/standin-php.sh"
  in_ctr "rm -f /root/standin-php.sh /root/standin-php.conf"
fi

# The cPanel API stand-ins: the documented JSON shapes for these accounts.
cat > "$WORK/whmapi1" <<'STUB'
#!/bin/bash
# STAND-IN for cPanel's whmapi1 in the migration proof: not cPanel. It
# prints the JSON shapes cPanel's public API documentation gives, for the
# accounts in /etc/standin-accounts (user domain per line, and the PHP
# version as ea-php names it when the site runs its own).
fn="$2"; arg="${3#domain=}"
php=$(php -r 'echo PHP_MAJOR_VERSION.PHP_MINOR_VERSION;')
case "$fn" in
listaccts)
  sep=""; printf '{"data":{"acct":['
  while read -r u d _; do
    used=$(du -sm "/home/$u" | cut -f1)
    printf '%s{"user":"%s","domain":"%s","diskused":"%sM","disklimit":"unlimited","suspended":0,"partition":"home","plan":"default"}' "$sep" "$u" "$d" "$used"; sep=,
  done < /etc/standin-accounts
  printf ']},"metadata":{"command":"listaccts","reason":"OK","result":1,"version":1}}\n' ;;
domainuserdata)
  while read -r u d _; do
    [ "$d" = "$arg" ] && printf '{"data":{"userdata":{"documentroot":"/home/%s/public_html","servername":"%s","serveralias":"www.%s","user":"%s","homedir":"/home/%s","ip":"10.0.0.1","port":80}},"metadata":{"command":"domainuserdata","result":1,"reason":"Obtained userdata.","version":1}}\n' "$u" "$d" "$d" "$u" "$u" && exit 0
  done < /etc/standin-accounts
  exit 1 ;;
php_get_vhost_versions)
  sep=""; printf '{"data":{"versions":['
  while read -r u d v; do
    printf '%s{"account":"%s","vhost":"%s","version":"ea-php%s","documentroot":"/home/%s/public_html","homedir":"/home/%s","main_domain":1,"php_fpm":1}' "$sep" "$u" "$d" "${v:-$php}" "$u" "$u"; sep=,
  done < /etc/standin-accounts
  printf ']},"metadata":{"command":"php_get_vhost_versions","reason":"OK","result":1,"version":1}}\n' ;;
fetch_vhost_ssl_components)
  want=""
  for a in "$@"; do case "$a" in api.filter.a.arg0=*) want="${a#api.filter.a.arg0=}" ;; esac; done
  python3 - "$want" <<'PY'
import json, os, sys
want, root, comps = sys.argv[1], '/etc/standin-ssl', []
for d in sorted(os.listdir(root)) if os.path.isdir(root) else []:
    if want and d != want:
        continue
    part = lambda n: open(os.path.join(root, d, n)).read()
    comps.append({'servername': d, 'certificate': part('cert.pem'), 'key': part('key.pem'), 'cabundle': part('cabundle.pem'),
                  'certificate_id': d.replace('.', '_'), 'key_id': d.replace('.', '_'), 'cabundle_id': 'proof'})
print(json.dumps({'data': {'components': comps}, 'metadata': {'command': 'fetch_vhost_ssl_components', 'reason': 'OK', 'result': 1, 'version': 1}}))
PY
  ;;
export_zone_files)
  zone="${3#zone=}"
  if [ -f "/etc/standin-zones/$zone.db" ]; then
    printf '{"data":{"payload":[{"text_b64":"%s","zone":"%s"}]},"metadata":{"command":"export_zone_files","reason":"OK","result":1,"version":1}}\n' "$(base64 -w0 "/etc/standin-zones/$zone.db")" "$zone"
  else
    printf '{"metadata":{"command":"export_zone_files","reason":"The stand-in has no zone %s","result":0,"version":1}}\n' "$zone"
  fi ;;
*) echo "stand-in whmapi1: $fn is not part of the proof" >&2; exit 1 ;;
esac
STUB
cat > "$WORK/uapi" <<'STUB'
#!/bin/bash
# STAND-IN for cPanel's uapi in the migration proof: not cPanel. It prints
# the JSON shapes cPanel's public API documentation gives for Mysql
# list_databases and list_users, read from this container's MariaDB.
user="${2#--user=}"; fn="$3 $4"
q() { mysql -N -B -e "$1"; }
sep=""
case "$fn" in
"Mysql list_databases")
  printf '{"apiversion":3,"func":"list_databases","module":"Mysql","result":{"data":['
  for db in $(q "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '${user}\\_%'"); do
    users=$(q "SELECT DISTINCT CONCAT('\"',User,'\"') FROM mysql.db WHERE REPLACE(Db,'\\\\','')='$db'" | paste -sd,)
    printf '%s{"database":"%s","disk_usage":0,"users":[%s]}' "$sep" "$db" "$users"; sep=,
  done
  printf '],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}\n' ;;
"Mysql list_users")
  printf '{"apiversion":3,"func":"list_users","module":"Mysql","result":{"data":['
  for u in $(q "SELECT User FROM mysql.user WHERE User LIKE '${user}\\_%' AND Host='localhost'"); do
    printf '%s{"user":"%s","shortuser":"%s","databases":[]}' "$sep" "$u" "${u#${user}_}"; sep=,
  done
  printf '],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}\n' ;;
*) echo "stand-in uapi: $fn is not part of the proof" >&2; exit 1 ;;
esac
STUB
printf '%s %s\n' "$SHOP" "$SHOP_DOMAIN" "$STAFF" "$STAFF_DOMAIN" "$TRIG" "$TRIG_DOMAIN" "$RACE" "$RACE_DOMAIN" "$HARD" "$HARD_DOMAIN" "$ODD" "$ODD_DOMAIN" > "$WORK/accounts"
printf '%s' "$EXTRA_ACCOUNTS" >> "$WORK/accounts"
COUNT="$(wc -l < "$WORK/accounts")"
COUNT_WORD="$(case "$COUNT" in 6) echo six ;; 10) echo ten ;; *) echo "$COUNT" ;; esac)"
in_ctr "install -d -m 0755 /usr/local/cpanel/bin"
podman cp "$WORK/whmapi1" "$CTR:/usr/local/cpanel/bin/whmapi1"
podman cp "$WORK/uapi" "$CTR:/usr/local/cpanel/bin/uapi"
podman cp "$WORK/accounts" "$CTR:/etc/standin-accounts"
in_ctr "chmod 0755 /usr/local/cpanel/bin/whmapi1 /usr/local/cpanel/bin/uapi"
# Each old site's DNS zone, as cPanel writes one: whmapi1 answers it and a
# backup file holds it. race has none, as on a server whose DNS role is off.
OLD_DNS_IP=192.0.2.10
install -d -m 0755 "$WORK/standin-zones"
while read -r _ d _; do
  [ "$d" = "$RACE_DOMAIN" ] && continue
  cat > "$WORK/standin-zones/$d.db" <<ZONE
; cPanel first:110.0.12 (update_time):1766570000 11.110.0.12: Cpanel::ZoneFile::VERSION:1.3 hostname:old.example.net latest:110.0.12
; Zone file for $d
\$TTL 14400
$d.	86400	IN	SOA	ns1.example.net.	root.old.example.net.	( 2026120304 3600 1800 1209600 86400 )
$d.	86400	IN	NS	ns1.example.net.
$d.	14400	IN	A	$OLD_DNS_IP
$d.	14400	IN	MX	0	$d.
mail	14400	IN	CNAME	$d.
www	14400	IN	CNAME	$d.
$d.	14400	IN	TXT	"v=spf1 +a +mx ~all"
blog	14400	IN	A	$OLD_DNS_IP
ZONE
done < "$WORK/accounts"
podman cp "$WORK/standin-zones" "$CTR:/etc/standin-zones"
# old_zone SITE: what the panel kept of the old zone with the website's
# move, asked as its DNS records section does; $code and $WORK/answer.json.
old_zone() { call GET "/api/v1/websites/sites/$1/dns/import/old"; }
# same_zone DOMAIN: the last answer is that domain's zone, byte for byte.
# shellcheck disable=SC2317 # called through check
same_zone() { python3 -c "import json,sys; sys.exit(json.load(open(sys.argv[1]))['text'] != open(sys.argv[2]).read())" "$WORK/answer.json" "$WORK/standin-zones/$1.db"; }
check "the stand-in whmapi1 prints listaccts JSON for the $COUNT_WORD accounts" bash -c "podman exec $CTR /usr/local/cpanel/bin/whmapi1 --output=json listaccts | python3 -c 'import json,sys; assert len(json.load(sys.stdin)[\"data\"][\"acct\"]) == $COUNT'"
# The old site is reached by its domain, as DNS would reach it.
for d in "$SHOP_DOMAIN" "$STAFF_DOMAIN" "$TRIG_DOMAIN" "$RACE_DOMAIN" "$HARD_DOMAIN" "$ODD_DOMAIN" $(awk '{print $2}' <<< "$EXTRA_ACCOUNTS"); do echo "$CIP $d www.$d # sifruno-migrate-proof-$RUNID" >> /etc/hosts; done
check "the old WordPress site answers with its title" bash -c "curl -s http://$SHOP_DOMAIN/ | grep -q '$TITLE'"
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
check "the old staff site closes /private/ with 401" test "$(status "http://$STAFF_DOMAIN/private/")" = 401
check "the old staff site opens /private/ with the password (200)" test "$(status -u "staff:$HT_PW" "http://$STAFF_DOMAIN/private/")" = 200
check "the old staff site denies /backups/backup.sql and /backups/notes.txt with 403" test "$(status "http://$STAFF_DOMAIN/backups/backup.sql")" = 403 -a "$(status "http://$STAFF_DOMAIN/backups/notes.txt")" = 403
check "the old staff site answers 401 for /pub/index.html, rewritten into /private/" test "$(status "http://$STAFF_DOMAIN/pub/index.html")" = 401
check "the old staff site answers 403 for /old-backups/backup.sql, rewritten into /backups/" test "$(status "http://$STAFF_DOMAIN/old-backups/backup.sql")" = 403
check "the old staff site closes /office/ to this server (403) and opens /lobby/ (200)" test "$(status "http://$STAFF_DOMAIN/office/")" = 403 -a "$(status "http://$STAFF_DOMAIN/lobby/")" = 200
check "the old WordPress denies Akismet's folder with 403" test "$(status "http://$SHOP_DOMAIN/wp-content/plugins/akismet/akismet.php")" = 403
check "the old WordPress serves Akismet's allow-listed akismet.css with 200" test "$(status "http://$SHOP_DOMAIN/wp-content/plugins/akismet/_inc/akismet.css")" = 200
# The plugin blocks on Apache: what the copy must answer the same.
for path in /wp-config.php /xmlrpc.php /xmlrpc.php/x /readme.html /.user.ini /.htaccess; do
  check "the old WordPress answers 403 for $path (<Files> rules)" test "$(status "http://$SHOP_DOMAIN$path")" = 403
done
check "the old WordPress serves the post at its pretty address (200)" bash -c "curl -s http://$SHOP_DOMAIN/moved-with-sifruno/ | grep -q 'Moved with Sifruno'"
check "the old WordPress answers its 403 with the ErrorDocument page" bash -c "curl -s http://$SHOP_DOMAIN/wp-config.php | grep -q sifruno-error-page-403"
old_redirect="$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' "http://$SHOP_DOMAIN/old-page/sub?x=1")"
old_match="$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' "http://$SHOP_DOMAIN/archive/2026/")"
echo "  old: /old-page/sub?x=1 -> $old_redirect; /archive/2026/ -> $old_match"
check "the old WordPress redirects /old-page (Redirect 301) and /archive/2026/ (RedirectMatch 302)" bash -c "[ '${old_redirect%% *}' = 301 ] && [ '${old_match%% *}' = 302 ]"
old_cors="$(curl -s -o /dev/null -D - "http://$SHOP_DOMAIN/wp-content/uploads/fonts/proof.woff2" | tr -d '\r' | grep -i '^access-control-allow-origin:')"
echo "  old: fonts/proof.woff2 sends '$old_cors'"
check "the old WordPress sends the CORS header on a font (WP Rocket)" test -n "$old_cors"
check "the old WordPress serves the backup index.php.bak with its PHP source (200): the leak the copy closes" bash -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' http://$SHOP_DOMAIN/index.php.bak)\" = 200 ] && curl -s http://$SHOP_DOMAIN/index.php.bak | grep -q wp-blog-header"
old_ini="$(curl -s "http://$SHOP_DOMAIN/sifruno-ini.php")"
echo "  old: sifruno-ini.php says $old_ini"
check "the old WordPress's PHP (PHP-FPM) has the site's settings (memory_limit 512M, upload_max_filesize 128M ...) and ran Wordfence's file before the script" \
  python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['sapi']=='fpm-fcgi' and d['waf'] is True and d['memory_limit']=='512M' and d['upload_max_filesize']=='128M' and d['max_input_vars']=='3000' and d['session.gc_maxlifetime']=='7200'" "$old_ini"

if [ "$MODE" = cert ]; then
  echo
  echo "## 2b. The old sites serve https: shop, staff and race with the proof CA's certificates"
  # As cPanel keeps a virtual host's certificate: the certificate, its key and
  # the CA bundle, which the stand-in whmapi1 prints as
  # fetch_vhost_ssl_components does. mod_ssl's own ssl.conf (a localhost
  # certificate made at boot) is replaced by these virtual hosts.
  in_ctr "dnf -y -q install mod_ssl >/dev/null 2>&1; rm -f /etc/httpd/conf.d/ssl.conf; install -d -m 0700 /etc/standin-ssl"
  {
    echo "Listen 443 https"
    for pair in "shop:$SHOP:$SHOP_DOMAIN" "staff:$STAFF:$STAFF_DOMAIN" "race:$RACE:$RACE_DOMAIN"; do
      IFS=: read -r leaf u d <<<"$pair"
      in_ctr "install -d -m 0700 /etc/standin-ssl/$d"
      podman cp "$CA/$leaf.pem" "$CTR:/etc/standin-ssl/$d/cert.pem"
      podman cp "$CA/$leaf.key" "$CTR:/etc/standin-ssl/$d/key.pem"
      podman cp "$CA/inter.pem" "$CTR:/etc/standin-ssl/$d/cabundle.pem"
      printf '<VirtualHost *:443>\n  ServerName %s\n  ServerAlias www.%s\n  DocumentRoot /home/%s/public_html\n  SSLEngine on\n  SSLCertificateFile /etc/standin-ssl/%s/cert.pem\n  SSLCertificateKeyFile /etc/standin-ssl/%s/key.pem\n  SSLCertificateChainFile /etc/standin-ssl/%s/cabundle.pem\n  CustomLog /var/log/httpd/ssl_access_log "%%h %%{SSL_PROTOCOL}x %%r %%>s %%{User-Agent}i"\n  <Directory /home/%s/public_html>\n    AllowOverride All\n    Require all granted\n  </Directory>\n</VirtualHost>\n' "$d" "$d" "$u" "$d" "$d" "$d" "$u"
    done
  } > "$WORK/standin-ssl.conf"
  podman cp "$WORK/standin-ssl.conf" "$CTR:/etc/httpd/conf.d/standin-ssl.conf"
  in_ctr "chmod 0600 /etc/standin-ssl/*/key.pem; httpd -t && httpd -k graceful" >/dev/null 2>&1
  for _ in $(seq 1 20); do curl -s -o /dev/null --cacert "$CA/root.pem" "https://$SHOP_DOMAIN/" && break; sleep 1; done
  check "the old shop site answers https with its certificate, which this server trusts" bash -c "curl -s --cacert $CA/root.pem https://$SHOP_DOMAIN/ | grep -q '$TITLE' && curl -s -o /dev/null https://$SHOP_DOMAIN/"
  check "the old staff site answers https with its certificate" bash -c "curl -s https://$STAFF_DOMAIN/ | grep -q 'Staff site'"
  check "the old race site serves its expired certificate (curl refuses it)" bash -c "! curl -s -o /dev/null https://$RACE_DOMAIN/ && curl -sk https://$RACE_DOMAIN/ | grep -q Race"
  echo "  the old servers' certificates (SHA-256): shop $(fingerprint_of "$CA/shop.pem"), staff $(fingerprint_of "$CA/staff.pem"), race $(fingerprint_of "$CA/race.pem")"
  check "the stand-in whmapi1 prints shop's certificate, key and bundle for fetch_vhost_ssl_components, filtered to its virtual host" bash -c "podman exec $CTR /usr/local/cpanel/bin/whmapi1 --output=json fetch_vhost_ssl_components api.filter.enable=1 api.filter.a.field=servername api.filter.a.arg0=$SHOP_DOMAIN api.filter.a.type=eq | python3 -c 'import json,sys; c=json.load(sys.stdin)[\"data\"][\"components\"]; assert [x[\"servername\"] for x in c] == [\"$SHOP_DOMAIN\"] and \"PRIVATE KEY\" in c[0][\"key\"]'"
fi


# ---- The WHM login path (D-0005) ------------------------------------------------
# With "whm" as the third argument, sections 3 to 9 (the SSH path) are left
# out and this runs instead: the stand-in's whmapi1 and uapi refuse when run
# over SSH, as cPanel's preload protection did on the owner's server, and a
# small WHM API 1 stub on port 2087 (Python over HTTPS with a self-signed
# certificate; not cPanel) answers listaccts, domainuserdata,
# php_get_vhost_versions, export_zone_files, uapi_cpanel and the key calls (importsshkey,
# authorizesshkey, deletesshkey, listsshkeys) as cPanel's public API
# documentation gives them, for root's API token only (whm-standin.py).
whm_standin() { # whm_standin SECTION: starts the WHM API stub; STUB_FP
  echo
  echo "## $1. The WHM API stand-in on port 2087 (Python; not cPanel)"
  secret > "$WORK/whm.token"
  chmod 0600 "$WORK/whm.token"
  podman cp /opt/sifruno-proof/whm-standin.py "$CTR:/usr/local/cpanel/whm-standin.py"
  in_ctr "install -d -m 0700 /etc/standin-whm"
  podman cp "$WORK/whm.token" "$CTR:/etc/standin-whm/token"
  in_ctr "chmod 0600 /etc/standin-whm/token; openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=cpanel-standin -keyout /etc/standin-whm/key.pem -out /etc/standin-whm/cert.pem >/dev/null 2>&1"
  podman exec -d "$CTR" python3 /usr/local/cpanel/whm-standin.py
  for _ in $(seq 1 20); do curl -sk -o /dev/null "https://$CIP:2087/" && break; sleep 1; done
  STUB_FP="$(in_ctr "openssl x509 -noout -fingerprint -sha256 -in /etc/standin-whm/cert.pem" | sed 's/.*=//')"
  echo "  WHM stand-in: https://$CIP:2087, certificate SHA-256 $STUB_FP (self-signed)"
  check "the WHM stand-in answers on port 2087 over HTTPS" bash -c "curl -sk -o /dev/null -w '%{http_code}' https://$CIP:2087/json-api/listaccts?api.version=1 | grep -qx 403"
}

whm_proof() {
  whm_standin 3
  # As on the owner's server: cPanel's own tools refuse when started over
  # SSH. The stand-in scripts print what the owner's screen showed.
  cat > "$WORK/preload-guard" <<'GUARD'
if [ -n "${SSH_CONNECTION:-}" ]; then
  echo "$(date '+%Y/%m/%d %H:%M:%S') LD_Preload detected, refusing to run" >&2
  echo "$(date '+%Y/%m/%d %H:%M:%S') libinjected.so.1 The subprocess reported error number 3 when it ended. at bin/apitool.pl line 369." >&2
  exit 3
fi
GUARD
  podman cp "$WORK/preload-guard" "$CTR:/root/preload-guard"
  # shellcheck disable=SC2016 # expanded in the container
  in_ctr 'for t in whmapi1 uapi; do f=/usr/local/cpanel/bin/$t; { head -n 1 $f; cat /root/preload-guard; tail -n +2 $f; } > /root/$t.new && cat /root/$t.new > $f && rm -f /root/$t.new; done; rm -f /root/preload-guard'
  check "the stand-in's whmapi1 refuses over SSH (exit 3, the preload message)" bash -c "podman exec -e SSH_CONNECTION='192.0.2.1 1 192.0.2.2 22' $CTR /usr/local/cpanel/bin/whmapi1 --output=json listaccts 2>&1 >/dev/null | grep -q 'LD_Preload detect'"

  # Sign in.
  python3 -c "import json,sys; print(json.dumps({'access_key': open(sys.argv[1]).read().strip()}))" "$DIR/state/operator/access.key" > "$WORK/login.json"
  CSRF=""
  call POST /api/v1/session/login "$WORK/login.json"
  CSRF="$(json "$WORK/answer.json" "d['csrf_token']")"
  check "the panel signs in with the server's access key" test "$code" = 200 -a -n "$CSRF"
  explain() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); [print('    %s: %s' % (k, d.get(k, ''))) for k in ('detail', 'next', 'technical')]" "$WORK/answer.json"; }

  echo
  echo "## 4. The SSH path on that server: the classified cPanel-tool failure (D-0006)"
  call POST /api/v1/websites/migrations/sources "$(body open "{\"host\":\"$CIP\",\"port\":22}")"
  SRC="$(json "$WORK/answer.json" "d['source']['id']")"
  cp "$WORK/answer.json" "$WORK/source-ssh.json"
  fp="$(in_ctr "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub" | awk '{print $2}')"
  call POST "/api/v1/websites/migrations/sources/$SRC/host-key" "$(body fp "{\"fingerprint\":\"$fp\"}")"
  in_ctr "$(json "$WORK/source-ssh.json" "d['source']['install_command']")"
  call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
  echo "  GET .../accounts over SSH answered $code:"; explain
  check "listing over SSH fails with 422" test "$code" = 422
  check "it says cPanel's own tools did not answer properly, and why" grep -q "cPanel's own tools on the old server did not answer properly. This happens when something injects a preload library into them" "$WORK/answer.json"
  check "its next step offers checking the server and the WHM login, then Try again" grep -q "Check the old server's security and cPanel (cPanel support can help), or connect with the WHM login, then press Try again." "$WORK/answer.json"
  check "the old server's words are under technical only" test "$(json "$WORK/answer.json" "('LD_Preload' in d['technical']) and ('LD_Preload' not in d['detail'] + d['next'])")" = True
  check "the generic \"Fix the value\" step is gone" bash -c "! grep -q 'Fix the value' $WORK/answer.json"
  call POST "/api/v1/websites/migrations/sources/$SRC/cancel" "$(body empty '{}')"
  check "stopping that connection removes its key line" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"

  echo
  echo "## 5. Connect with the WHM login: a WHM that prints no JSON, a wrong token"
  whm_body() { # whm_body TOKENFILE PIN: the form, built from files, never arguments
    python3 -c "import json,sys; b={'address': 'https://' + sys.argv[1] + ':2087', 'token': open(sys.argv[2]).read().strip()}
if sys.argv[3]: b['tls_fingerprint'] = sys.argv[3]
print(json.dumps(b))" "$CIP" "$1" "$2" > "$WORK/whm.json"
    echo "$WORK/whm.json"
  }
  in_ctr "touch /etc/standin-whm/broken"
  # The stand-in logs every request; none may come with the first POST.
  seen="$(in_ctr "wc -l < /var/log/whm-standin.log")"
  call POST /api/v1/websites/migrations/whm "$(whm_body "$WORK/whm.token" "")"
  echo "  first POST .../whm answered $code: certificate $(json "$WORK/answer.json" "d.get('certificate', {}).get('fingerprint')")"
  check "an untrusted certificate is a step to confirm first (200, no source), with its fingerprint" test "$code" = 200 -a "$(json "$WORK/answer.json" "d.get('confirm_certificate') is True and 'source' not in d and d['certificate']['fingerprint']")" = "$STUB_FP"
  check "no request, so no login, reached WHM before the certificate was confirmed" test "$(in_ctr "wc -l < /var/log/whm-standin.log")" = "$seen"
  call POST /api/v1/websites/migrations/whm "$(whm_body "$WORK/whm.token" "$STUB_FP")"
  echo "  POST .../whm with a WHM that prints no JSON answered $code:"; explain
  check "a WHM that prints no JSON fails with 422" test "$code" = 422
  check "it says WHM did not answer with the data cPanel documents, and what to do" grep -q "WHM on the old server did not answer with the data cPanel documents" "$WORK/answer.json"
  check "what WHM printed is under technical only" test "$(json "$WORK/answer.json" "('LD_Preload' in d['technical']) and ('LD_Preload' not in d['detail'] + d['next'])")" = True
  in_ctr "rm -f /etc/standin-whm/broken"
  secret > "$WORK/wrong.token"
  call POST /api/v1/websites/migrations/whm "$(whm_body "$WORK/wrong.token" "$STUB_FP")"
  echo "  POST .../whm with a wrong token answered $code:"; explain
  check "a wrong token: WHM refused the login (422), the token not echoed" bash -c "[ $code = 422 ] && grep -q 'refused the login' $WORK/answer.json && ! grep -qF \"\$(cat $WORK/wrong.token)\" $WORK/answer.json"

  echo
  echo "## 6. Connect with the WHM login, confirm the SSH key once, choose"
  sample_start
  call POST /api/v1/websites/migrations/whm "$(whm_body "$WORK/whm.token" "$STUB_FP")"
  cp "$WORK/answer.json" "$WORK/source-whm.json"
  SRC="$(json "$WORK/answer.json" "d['source']['id']")"
  echo "  POST .../whm answered $code: migration $SRC via $(json "$WORK/answer.json" "d['source']['via']"), accounts $(json "$WORK/answer.json" "' '.join(a['user'] for a in d['accounts'])")"
  check "WHM's login connects (200): the source is via whm and lists the six accounts" test "$code" = 200 -a "$(json "$WORK/answer.json" "d['source']['via']")" = whm -a "$(json "$WORK/answer.json" "len(d['accounts'])")" = 6
  check "the token is not in the answer" bash -c "! grep -qF \"\$(cat $WORK/whm.token)\" $WORK/answer.json"
  check "WHM added the migration key for root with restrict (one line)" in_ctr "grep -c '^restrict ssh-ed25519 [A-Za-z0-9+/=]* sifruno-migration-$SRC\$' /root/.ssh/authorized_keys | grep -qx 1"
  check "no command was copied to the old server: the key came through WHM's importsshkey and authorizesshkey" in_ctr "grep -qx importsshkey /var/log/whm-standin.log && grep -qx authorizesshkey /var/log/whm-standin.log"
  shown="$(json "$WORK/source-whm.json" "[k['fingerprint'] for k in d['source']['host_keys'] if k['type']=='ssh-ed25519'][0]")"
  own="$(in_ctr "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub" | awk '{print $2}')"
  echo "  SSH key shown once: ssh-ed25519 $shown (the old server's own: $own)"
  call POST "/api/v1/websites/migrations/sources/$SRC/host-key" "$(body fp "{\"fingerprint\":\"$shown\"}")"
  check "one confirm pins it (200), the old server's own ed25519 key" test "$code" = 200 -a "$shown" = "$own"
  call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
  check "listing again goes through WHM (200, six accounts)" test "$code" = 200 -a "$(json "$WORK/answer.json" "len(d['accounts'])")" = 6

  echo
  echo "## 7. Move $SHOP_DOMAIN with cPanel's tools refusing over SSH"
  call POST /api/v1/websites/migrations "$(body start "{\"source\":\"$SRC\",\"username\":\"$SHOP\"}")"
  JOB="$(json "$WORK/answer.json" "d['job']['id']")"
  for _ in $(seq 1 450); do
    call GET "/api/v1/websites/jobs/$JOB"
    cp "$WORK/answer.json" "$WORK/job.json"
    state="$(json "$WORK/job.json" "d['job']['state']")"
    [ "$state" != running ] && break
    sleep 2
  done
  for _ in $(seq 1 120); do
    [ "$(json "$WORK/job.json" "(d['job']['migration'].get('verify') or {}).get('running')")" = False ] && break
    sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
  done
  sample_stop
  echo "  job $JOB: $state"
  python3 -c "import json,sys; [print('    %-8s %-8s %s' % (s['name'], s['state'], s['message'][:240])) for s in json.load(open(sys.argv[1]))['job']['steps']]" "$WORK/job.json"
  [ "$state" = failed ] && python3 -c "import json,sys; e=json.load(open(sys.argv[1]))['job']['error']; [print('    %s: %s' % (k, e[k])) for k in ('why','next','technical')]" "$WORK/job.json"
  echo "  WHM calls: $(in_ctr "sort /var/log/whm-standin.log | uniq -c | tr -s ' ' | paste -sd ',' -")"
  check "the move succeeded" test "$state" = succeeded
  check "the job is via whm" test "$(json "$WORK/job.json" "d['job']['migration'].get('via')")" = whm
  check "WHM answered what the copy asked of cPanel (domainuserdata, php_get_vhost_versions, uapi_cpanel)" in_ctr "grep -qx domainuserdata /var/log/whm-standin.log && grep -qx php_get_vhost_versions /var/log/whm-standin.log && grep -qx uapi_cpanel /var/log/whm-standin.log"
  src_sum="$(in_ctr "sha256sum /home/$SHOP/public_html/wp-config.php" | cut -d' ' -f1)"
  dst_sum="$(sha256sum "/home/$SHOP/public_html/wp-config.php" 2>/dev/null | cut -d' ' -f1)"
  check "wp-config.php arrived unchanged (same sha256), over SSH with the pinned key" test -n "$src_sum" -a "$src_sum" = "$dst_sum"
  src_hash="$(in_ctr "mysql -N -e \"SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'\"")"
  dst_hash="$(mysql --protocol=socket -uroot -N -e "SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'" 2>/dev/null)"
  check "the database user ${SHOP}_wpu has the same password hash" test -n "$src_hash" -a "$src_hash" = "$dst_hash"
  src_posts="$(in_ctr "mysql -N -e 'SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts'")"
  dst_posts="$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts" 2>/dev/null)"
  check "the database ${SHOP}_wp has the same rows (wp_posts $src_posts = $dst_posts)" test -n "$src_posts" -a "$src_posts" = "$dst_posts"
  check "the copy answers with the site's title on this server" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/ | grep -q '$TITLE'"
  echo "  verify: $(json "$WORK/job.json" "d['job']['migration']['verify']['verdict']")"
  check "WHM was asked for the DNS zone too" in_ctr "grep -qx export_zone_files /var/log/whm-standin.log"
  old_zone "$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  check "the panel keeps the old DNS zone with the website, as WHM gave it" same_zone "$SHOP_DOMAIN"
  # The job ends before its last step, the key's removal, has run.
  for _ in $(seq 1 60); do
    case "$(json "$WORK/job.json" "d['job']['steps'][-1]['state']")" in pending | running) ;; *) break ;; esac
    sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
  done
  key="$(json "$WORK/job.json" "d['job']['steps'][-1]['message']")"
  echo "  key step: $key"
  check "the key step says how the key went" bash -c "grep -q 'authorized_keys there no longer holds it' <<< \"\$1\" && grep -q 'WHM' <<< \"\$1\"" _ "$key"
  check "the old server no longer has the key line" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"
  check "WHM deleted the key's file from /root/.ssh" in_ctr "test ! -e /root/.ssh/sifruno-migration-$SRC.pub"
  check "this server deleted the migration's private key" test ! -e "$STATE/migrate/$SRC"

  echo
  echo "## 8. The WHM login is nowhere but in the panel's memory"
  tokfile="$WORK/whm.token"
  check "not in the panel's state or log" bash -c "! grep -rqF \"\$(cat $tokfile)\" $DIR/state $DIR/panel.log"
  check "not in the broker's state" bash -c "! grep -rqaF \"\$(cat $tokfile)\" $STATE"
  check "not in any process's arguments while it ran" bash -c "! grep -qF \"\$(cat $tokfile)\" $WORK/ps-samples.txt"
  check "not in the job record" bash -c "! grep -qF \"\$(cat $tokfile)\" $WORK/job.json"
  check "the connection's login is forgotten: listing it again is refused" bash -c "code=\$(curl -s -o /dev/null -w '%{http_code}' -b $JAR -H 'Origin: $API' $API/api/v1/websites/migrations/sources/$SRC/accounts); [ \$code != 200 ]"
}

# ---- A cPanel backup file (archive mode) ----------------------------------------
# With "archive" as the third argument, sections 3 to 9 (the SSH path) are
# left out and this runs instead: the stand-in makes a backup file of the
# shop and staff accounts in the layout cPanel's public "Backup Tarball
# Contents" page describes (mkcpmove.sh below stands in for pkgacct; it is
# not cPanel), the admin uploads each through the panel, and the move is
# the same job as over SSH: files, the database with the same user and
# hash, PHP, cron, the converted .htaccess rules, verify against the old
# site, ready. Then two hostile files are refused before anything is made.
cat > "$WORK/mkcpmove.sh" <<'MK'
#!/bin/bash
# STAND-IN for pkgacct in the migration proof: not cPanel. Makes
# /root/cpmove-USER.tar.gz with cp/, userdata/, cron/, mysql/ (dumps and
# CREATE statements), mysql.sql (SHOW GRANTS, as MariaDB prints them) and
# homedir/, as cPanel's "Backup Tarball Contents" page lists them.
set -euo pipefail
u="$1" d="$2" php="$3"
T="/root/pkg/cpmove-$u"
rm -rf /root/pkg
mkdir -p "$T/cp" "$T/userdata" "$T/cron" "$T/mysql" "$T/homedir" "$T/dnszones"
printf 'pkgacct version: 10\narchive version: 4\n' > "$T/version"
printf 'DNS=%s\nUSER=%s\nPLAN=default\n' "$d" "$u" > "$T/cp/$u"
printf -- '---\naddon_domains: {}\nmain_domain: %s\nparked_domains: []\nsub_domains: []\n' "$d" > "$T/userdata/main"
printf -- '---\ndocumentroot: /home/%s/public_html\ngroup: %s\nhomedir: /home/%s\nphpversion: ea-php%s\nserveralias: www.%s\nservername: %s\nuser: %s\n' "$u" "$u" "$u" "$php" "$d" "$d" "$u" > "$T/userdata/$d"
cp "/etc/standin-zones/$d.db" "$T/dnszones/$d.db"
crontab -l -u "$u" > "$T/cron/$u" 2>/dev/null || :
for db in $(mysql -N -B -e "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '${u}\\_%'"); do
  mysqldump --single-transaction "$db" > "$T/mysql/$db.sql"
  printf 'CREATE DATABASE `%s`;\n' "$db" > "$T/mysql/$db.create"
done
: > "$T/mysql.sql"
for user in $(mysql -N -B -e "SELECT User FROM mysql.user WHERE User LIKE '${u}\\_%' AND Host='localhost'"); do
  mysql -N -B -r -e "SHOW GRANTS FOR '$user'@'localhost'" | sed 's/$/;/' >> "$T/mysql.sql"
done
cp -a "/home/$u/." "$T/homedir/"
mkdir -p "$T/homedir/mail" && echo 'mail stays with the old host' > "$T/homedir/mail/inbox"
cd /root/pkg && tar -czf "/root/cpmove-$u.tar.gz" "cpmove-$u"
rm -rf /root/pkg
MK
# archive_tools signs in and defines what both backup file proofs use.
archive_tools() {
  jm() { json "$WORK/job.json" "d['job']['migration']$1"; }
  archive_move() { # archive_move USER: the move of $SRC and its comparison; JOB and $WORK/job.json
    call POST /api/v1/websites/migrations "$(body start "{\"source\":\"$SRC\",\"username\":\"$1\"}")"
    JOB="$(json "$WORK/answer.json" "d['job']['id']")"
    [ "$code" = 202 ] || echo "  start answered $code: $(head -c 400 "$WORK/answer.json")"
    for _ in $(seq 1 450); do
      call GET "/api/v1/websites/jobs/$JOB"
      cp "$WORK/answer.json" "$WORK/job.json"
      state="$(json "$WORK/job.json" "d['job']['state']")"
      [ "$state" != running ] && break
      sleep 2
    done
    [ "$state" = failed ] || archive_compared # a move that stopped compares nothing
    echo "  job $JOB: $state"
    python3 -c "import json,sys; [print('    %-8s %-8s %s' % (s['name'], s['state'], s['message'][:400].rstrip())) for s in json.load(open(sys.argv[1]))['job']['steps']]" "$WORK/job.json"
    # A slow emulated server can miss the comparison's 20 s for a page that
    # starts PHP for the first time. The panel then says to press Compare
    # again, so this does, but only when no page and no closed URL differed in
    # any other way. The proof still needs one comparison with nothing in it.
    local again
    for again in 1 2 3 4 5; do
      archive_only_slow || break
      echo "  the comparison: $(jm "['verify']['verdict']"); gate $(jm "['gate']")"
      python3 -c "import json,sys; [print('    ' + l) for l in json.load(open(sys.argv[1]))['job']['migration']['verify']['lines'] if l.startswith('FAIL')]" "$WORK/job.json"
      call POST "/api/v1/websites/migrations/$JOB/verify" "$(body verify '{}')"
      echo "  Compare again ($again): $code"
      sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
      archive_compared
    done
  }
  archive_compared() { # waits until the comparison has ended; $WORK/job.json
    for _ in $(seq 1 150); do
      [ "$(json "$WORK/job.json" "(d['job']['migration'].get('verify') or {}).get('running')")" = False ] && break
      sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
    done
  }
  # Every difference is a page that took too long, and there is one. Go words
  # the same 20 s in two ways, whichever of its two timers rings first.
  # The same line names what the copy answered meanwhile. Only an answer that
  # the page or the rule allows counts as slow: a copy that opens a closed file
  # or fails is a difference.
  archive_only_slow() {
    python3 -I - "$WORK/job.json" <<'PY'
import json, re, sys
slow = r"(context deadline exceeded|net/http: timeout awaiting response headers)"
said = r"( \(the new site answered (%s)\))?$"
kinds = [r"^FAIL page .*" + slow + said % r"[23]\d\d",
         r"^FAIL closed URL \S+ \(allow\) .*" + slow + said % "200",
         r"^FAIL closed URL \S+ \((?!allow\))\S+\) .*" + slow + said % "401|403"]
lines = json.load(open(sys.argv[1]))["job"]["migration"]["verify"]["lines"]
fails = [line for line in lines if line.startswith("FAIL")]
sys.exit(not (fails and all(any(re.search(kind, line) for kind in kinds) for line in fails)))
PY
  }
  python3 -c "import json,sys; print(json.dumps({'access_key': open(sys.argv[1]).read().strip()}))" "$DIR/state/operator/access.key" > "$WORK/login.json"
  CSRF=""
  call POST /api/v1/session/login "$WORK/login.json"
  CSRF="$(json "$WORK/answer.json" "d['csrf_token']")"
  check "the panel signs in with the server's access key" test "$code" = 200 -a -n "$CSRF"
  upload() { # upload FILE: sends the backup file; $SRC and $WORK/answer.json
    code="$(curl -s -o "$WORK/answer.json" -w '%{http_code}' -b "$JAR" -c "$JAR" -H "Origin: $API" -H "X-CSRF-Token: $CSRF" \
      -H 'Content-Type: application/octet-stream' --data-binary "@$1" "$API/api/v1/websites/migrations/archive")"
    SRC="$(json "$WORK/answer.json" "d['source']['id']")"
  }
  # The folder goes beside the answer, which can take a moment.
  # shellcheck disable=SC2317,SC2329 # called by check
  uploaded_gone() {
    [ -n "$SRC" ] && [ ! -e "$UPLOADED/$SRC" ] || return 1
    for _ in $(seq 20); do [ -e "$UPLOADED/.forgotten-$SRC" ] || return 0; sleep 1; done
    return 1
  }
  # kept_folders: how many folders of migrations there are, once what is being
  # deleted is gone.
  kept_folders() {
    for _ in $(seq 20); do [ -n "$(find "$UPLOADED" -mindepth 1 -maxdepth 1 -name '.forgotten-*' 2>/dev/null)" ] || break; sleep 1; done
    find "$STATE/migrate" "$UPLOADED" -mindepth 1 -maxdepth 1 2>/dev/null | wc -l
  }
  # lost_rules PANEL: a small backup file in the layout of cpanel or
  # directadmin whose .htaccess the move cannot bring along. Its rules
  # protected a folder on the old server, so the move has to stop.
  lost_rules() {
    local user="lost$RUNID" before
    before="$(kept_folders)"
    python3 - "$1" "$user" "$WORK" <<'PY'
import io, sys, tarfile
panel, user, work = sys.argv[1:]
domain = user + ".proof.test"
if panel == "cpanel":
    top, web = "cpmove-" + user + "/", "homedir/public_html/"
    files = {"cp/" + user: "DNS=%s\nUSER=%s\n" % (domain, user),
             "userdata/main": "---\nmain_domain: %s\nparked_domains: []\nsub_domains: []\n" % domain,
             "userdata/" + domain: "---\ndocumentroot: /home/%s/public_html\nhomedir: /home/%s\nphpversion: ea-php83\nservername: %s\n" % (user, user, domain)}
    above = "homedir/.htaccess"
else:
    top, web = "", "domains/" + domain + "/public_html/"
    files = {"backup/user.conf": "username=%s\ndomain=%s\n" % (user, domain)}
    above = "domains/" + domain + "/.htaccess"
files[web + "index.html"] = "the old website\n"
files[web + "staff/list.html"] = "for staff only\n"
def pack(name, kind, member, target):
    with tarfile.open(work + "/" + name, "w:gz") as t:
        for path, body in files.items():
            i = tarfile.TarInfo(top + path); i.size = len(body); t.addfile(i, io.BytesIO(body.encode()))
        i = tarfile.TarInfo(top + member); i.type, i.linkname = kind, target
        t.addfile(i)
pack("rules-hard.tar.gz", tarfile.LNKTYPE, web + "staff/.htaccess", top + web + "index.html")
pack("rules-above.tar.gz", tarfile.SYMTYPE, above, "/etc/shared/rules")
PY
    upload "$WORK/rules-hard.tar.gz"
    echo "  why: $(json "$WORK/answer.json" "d['detail']")"
    check "a folder's .htaccess that is a hard link stops the upload (422), named, and nothing is kept" test "$code" = 422 -a "$(json "$WORK/answer.json" "'public_html/staff/.htaccess as a second name (hard link)' in d['detail']")" = True -a "$(kept_folders)" = "$before"
    upload "$WORK/rules-above.tar.gz"
    check "the same website with a .htaccess link above it is read (200)" test "$code" = 200
    archive_move "$user"
    echo "  why: $(json "$WORK/job.json" "d['job']['error']")"
    check "its move stops, naming the link and where it leads" test "$state" = failed -a "$(json "$WORK/job.json" "'.htaccess leads to /etc/shared/rules' in str(d['job']['error'])")" = True
    check "no account $user was created" bash -c "! getent passwd $user"
  }
}
archive_proof() {
  archive_tools
  echo
  echo "## 3. Backup files of $SHOP and $STAFF, in the layout cPanel documents"
  podman cp "$WORK/mkcpmove.sh" "$CTR:/root/mkcpmove.sh"
  for u in "$SHOP:$SHOP_DOMAIN" "$STAFF:$STAFF_DOMAIN"; do
    in_ctr "bash /root/mkcpmove.sh ${u%%:*} ${u#*:} $PHPXY" && podman cp "$CTR:/root/cpmove-${u%%:*}.tar.gz" "$WORK/cpmove-${u%%:*}.tar.gz"
  done
  check "the stand-in made cpmove-$SHOP.tar.gz with cp/, userdata/, cron/, mysql/ and homedir/" bash -c "tar -tzf $WORK/cpmove-$SHOP.tar.gz | grep -qx 'cpmove-$SHOP/cp/$SHOP' && tar -tzf $WORK/cpmove-$SHOP.tar.gz | grep -qx 'cpmove-$SHOP/homedir/public_html/wp-config.php' && tar -tzf $WORK/cpmove-$SHOP.tar.gz | grep -qx 'cpmove-$SHOP/mysql/${SHOP}_wp.sql'"
  check "its mysql.sql holds the user's grants as MariaDB prints them, with the hash" bash -c "tar -xzOf $WORK/cpmove-$SHOP.tar.gz cpmove-$SHOP/mysql.sql | grep -q 'TO \`${SHOP}_wpu\`@\`localhost\` IDENTIFIED BY PASSWORD'"
  echo "  cpmove-$SHOP.tar.gz: $(stat -c %s "$WORK/cpmove-$SHOP.tar.gz") bytes, $(tar -tzf "$WORK/cpmove-$SHOP.tar.gz" | wc -l) entries; cpmove-$STAFF.tar.gz: $(stat -c %s "$WORK/cpmove-$STAFF.tar.gz") bytes"
  code="$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" -H "Origin: $API" -H 'Content-Type: application/octet-stream' --data-binary "@$WORK/cpmove-$SHOP.tar.gz" "$API/api/v1/websites/migrations/archive")"
  check "an upload without the CSRF token is refused (403)" test "$code" = 403

  echo
  echo "## 4. Move $SHOP_DOMAIN from its backup file"
  upload "$WORK/cpmove-$SHOP.tar.gz"
  echo "  answer: $(json "$WORK/answer.json" "{k: d['source']['archive'][k] for k in ('user','domain','databases','home_bytes')}")"
  echo "  not carried: $(json "$WORK/answer.json" "[i['text'][:60] for i in d['source']['archive']['not_carried']]")"
  check "the upload is read: account $SHOP, $SHOP_DOMAIN, the database ${SHOP}_wp" test "$code" = 200 -a "$(json "$WORK/answer.json" "d['source']['archive']['user']+' '+d['source']['archive']['domain']+' '+','.join(d['source']['archive']['databases'])")" = "$SHOP $SHOP_DOMAIN ${SHOP}_wp"
  # Since 11f4a13 the shop's root .htaccess holds cPanel's MultiPHP INI
  # block, whose session.save_path (in both its IfModule branches) is
  # cPanel's own folder. PHP here keeps sessions in its own folder, so that
  # line needs no word (CarryPHP in internal/htaccess).
  check "it says that mail does not move and what happens to the DNS zone, and nothing about cPanel's own session.save_path" test "$(json "$WORK/answer.json" "sorted(i['part'] for i in d['source']['archive']['not_carried'])")" = "['info', 'mail']"
  check "the file is root's 0600 in the migration's own 0700 folder" test "$(stat -c '%U %a' "$UPLOADED/$SRC/archive" "$UPLOADED/$SRC" "$UPLOADED" 2>/dev/null | paste -sd ' ')" = "root 600 root 700 root 700"
  check "no file as large is in the broker's state, which an update and a rollback copy whole" test -d "$STATE" -a ! -e "$STATE/migrate/$SRC" -a -z "$(find "$STATE" -type f -size "$(stat -c %s "$WORK/cpmove-$SHOP.tar.gz")c")"
  check "the file is the one uploaded (same sha256)" test "$(sha256sum < "$UPLOADED/$SRC/archive" | cut -d' ' -f1)" = "$(sha256sum < "$WORK/cpmove-$SHOP.tar.gz" | cut -d' ' -f1)"
  check "no migration key was made for a backup file" test ! -e "$UPLOADED/$SRC/ssh_key"
  call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
  check "the source lists the file's one account" test "$code" = 200 -a "$(json "$WORK/answer.json" "[a['user'] for a in d['accounts']]")" = "['$SHOP']"
  sample_start
  archive_move "$SHOP"
  sample_stop
  check "the move succeeded" test "$state" = succeeded
  check "its first and last steps name the backup file" test "$(json "$WORK/job.json" "[s['title'] for s in d['job']['steps'] if s['name'] in ('source','key')]")" = "['Read the website from the backup file', 'Delete the uploaded backup file']"
  # The same shop as over SSH (section 4 there): since f80526b and 11f4a13
  # its root .htaccess also holds the plugin blocks and PHP settings.
  check "the tier is Native (rewrite rules kept; the <Files> rules, Akismet's access rules, redirects and error page converted)" test "$(jm "['tier']")" = native
  check "the job names the root .htaccess's closed names, Akismet's folder, the two redirects, the error page and nine PHP settings as converted" test "$(json "$WORK/job.json" "[(x['file'], x['path']) for x in d['job']['migration']['converted']]")" = "[('.htaccess', '/'), ('wp-content/plugins/akismet/.htaccess', '/wp-content/plugins/akismet/'), ('.htaccess', '/old-page'), ('.htaccess', '^/archive/([0-9]+)/?\$'), ('.htaccess', '/403.html'), ('.htaccess', 'display_errors'), ('.htaccess', 'max_execution_time'), ('.htaccess', 'max_input_time'), ('.htaccess', 'max_input_vars'), ('.htaccess', 'memory_limit'), ('.htaccess', 'post_max_size'), ('.htaccess', 'session.gc_maxlifetime'), ('.htaccess', 'upload_max_filesize'), ('.htaccess', 'zlib.output_compression')]"
  check "the account has the same name and /home/$SHOP/public_html" test "$(stat -c %U "/home/$SHOP/public_html" 2>/dev/null)" = "$SHOP"
  src_sum="$(in_ctr "sha256sum /home/$SHOP/public_html/wp-config.php" | cut -d' ' -f1)"
  dst_sum="$(sha256sum "/home/$SHOP/public_html/wp-config.php" 2>/dev/null | cut -d' ' -f1)"
  check "wp-config.php arrived unchanged (same sha256) and is the site user's" test -n "$src_sum" -a "$src_sum" = "$dst_sum" -a "$(stat -c %U "/home/$SHOP/public_html/wp-config.php" 2>/dev/null)" = "$SHOP"
  check "the backup's mail folder was left out" test ! -e "/home/$SHOP/mail"
  src_hash="$(in_ctr "mysql -N -e \"SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'\"")"
  dst_hash="$(mysql --protocol=socket -uroot -N -e "SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'" 2>/dev/null)"
  check "the database user ${SHOP}_wpu has the same password hash as in the backup" test -n "$src_hash" -a "$src_hash" = "$dst_hash"
  src_posts="$(in_ctr "mysql -N -e 'SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts'")"
  dst_posts="$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts" 2>/dev/null)"
  check "the database ${SHOP}_wp has the same rows (wp_posts $src_posts = $dst_posts)" test -n "$src_posts" -a "$src_posts" = "$dst_posts"
  check "the site's own user signs in to its database with the old password (wp-config unchanged)" bash -c "mysql --protocol=socket -u${SHOP}_wpu -p\"\$(cat $WORK/shop.pw)\" -N -e 'SELECT 1' ${SHOP}_wp 2>/dev/null | grep -qx 1"
  echo "  database step: $(json "$WORK/job.json" "[s['message'] for s in d['job']['steps'] if s['name']=='database'][0]")"
  account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  vhconf="$LSWS/conf/vhosts/sifruno-u${account:0:31}/vhconf.conf"
  check "the copy runs PHP ${PHPXY:0:1}.${PHPXY:1} (lsphp$PHPXY), the backup's version" grep -q "lsphp$PHPXY/bin/lsphp" "$vhconf"
  new() { status -H "Host: $1" "http://127.0.0.1$2" "${@:3}"; }
  for path in /wp-content/plugins/akismet/ /wp-content/plugins/akismet/akismet.php; do
    check "the copy answers 403 for $path, as the old site" test "$(new "$SHOP_DOMAIN" "$path")" = 403
  done
  check "the copy answers 200 for the allow-listed akismet.css, as the old site" test "$(new "$SHOP_DOMAIN" /wp-content/plugins/akismet/_inc/akismet.css)" = 200
  check "the scheduled job arrived in the site user's crontab" grep -q "wp-cron.php" "/var/spool/cron/$SHOP"
  old_zone "$account"
  check "the panel keeps the backup's DNS zone with the website" same_zone "$SHOP_DOMAIN"
  check "the preview (this server, the site's Host header) serves the site's title" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/ | grep -q '$TITLE'"
  check "the preview serves the moved post" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' 'http://127.0.0.1/?s=Moved' | grep -q 'Moved with Sifruno'"
  echo "  verify: $(jm "['verify']['verdict']")"
  echo "  pages $(jm "['verify']['pages_compared']") compared, $(jm "['verify']['pages_pass']") pass, $(jm "['verify']['pages_fail']") fail; notes: $(jm "['notes']")"
  verify_differences
  check "verify compared the copy with the old site and found no difference" test "$(jm "['verify']['cutover_allowed']")" = True
  gate="$(jm "['gate']")"
  if [ "$gate" = closed ]; then
    call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the notes were read and accepted"}')"
    cp "$WORK/answer.json" "$WORK/job.json"; gate="$(jm "['gate']")"
  fi
  check "the cutover gate is open (gate: $gate)" test "$gate" = open -o "$gate" = accepted
  call POST "/api/v1/websites/migrations/$JOB/ready" "$(body ready '{}')"
  cp "$WORK/answer.json" "$WORK/job.json"
  check "marked ready, the panel names A records for the domain at $VMIP" test "$(jm "['dns'][0]['value']")" = "$VMIP" -a "$(jm "['gate']")" = ready
  check "the uploaded file is deleted from this server, its folder too" uploaded_gone
  check "the job says the file was deleted" test "$(jm "['key_removed']")" = True
  check "no password or hash was in any process's arguments during the upload and the move" bash -c "! grep -qF -e \"$(cat "$WORK/shop.pw")\" -e '$src_hash' $WORK/ps-samples.txt"
  check "the job record holds no password or hash" bash -c "! grep -qF -e \"$(cat "$WORK/shop.pw")\" -e '$src_hash' $DIR/state/wizard/jobs.json"

  echo
  echo "## 5. Move $STAFF_DOMAIN from its backup file: a password folder, a closed folder and address lists, converted"
  upload "$WORK/cpmove-$STAFF.tar.gz"
  check "the staff backup is read" test "$code" = 200 -a "$(json "$WORK/answer.json" "d['source']['archive']['user']")" = "$STAFF"
  archive_move "$STAFF"
  check "the move succeeded" test "$state" = succeeded
  echo "  converted: $(jm "['converted']")"
  check "the copy closes /private/ with 401" test "$(new "$STAFF_DOMAIN" /private/)" = 401
  check "the copy opens /private/ with the password from the backup's user file (200)" test "$(new "$STAFF_DOMAIN" /private/ -u "staff:$HT_PW")" = 200
  check "the copy denies /backups/backup.sql with 403" test "$(new "$STAFF_DOMAIN" /backups/backup.sql)" = 403
  check "the copy answers 401 for /pub/index.html, rewritten into /private/" test "$(new "$STAFF_DOMAIN" /pub/index.html)" = 401
  check "the uploaded staff file is deleted" uploaded_gone

  echo
  echo "## 6. Hostile and wrong files are refused before anything is made"
  before="$(kept_folders)"
  python3 - "$WORK/evil.tar.gz" "$RUNID" <<'PY'
import io, sys, tarfile
out, runid = sys.argv[1], sys.argv[2]
with tarfile.open(out, "w:gz") as t:
    for name, body in [("cpmove-evil%s/cp/evil%s" % (runid, runid), b"DNS=evil.proof.test\n"),
                       ("cpmove-evil%s/homedir/../../../../tmp/sifruno-evil-%s" % (runid, runid), b"escaped\n")]:
        i = tarfile.TarInfo(name); i.size = len(body); t.addfile(i, io.BytesIO(body))
PY
  upload "$WORK/evil.tar.gz"
  check "a file with a name that climbs out of its folder is refused (422)" test "$code" = 422
  echo "  why: $(json "$WORK/answer.json" "d['detail']")"
  check "and says it is damaged or in a form Sifruno does not read" grep -q "damaged or in a form Sifruno does not read" "$WORK/answer.json"
  check "nothing was written outside, nor kept" test ! -e "/tmp/sifruno-evil-$RUNID" -a "$(kept_folders)" = "$before"
  head -c 200000 /dev/urandom | gzip > "$WORK/random.tar.gz"
  upload "$WORK/random.tar.gz"
  check "a file that is not a backup is refused (422) and nothing is kept" test "$code" = 422 -a "$(kept_folders)" = "$before"
  lost_rules cpanel
}
if [ "$MODE" = archive ]; then
  archive_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

# ---- A DirectAdmin backup file (directadmin mode) --------------------------------
# With "directadmin" (proof.sh migrate-directadmin), the same stand-in plays
# the old server and mkda.sh makes a user backup of the shop account in the
# layout internal/dabackup takes from public pages. The stand-in is not
# DirectAdmin, and no backup from a real DirectAdmin server has been read.
cat > "$WORK/mkda.sh" <<'MK'
#!/bin/bash
# STAND-IN for DirectAdmin's user backup in the migration proof: not
# DirectAdmin. Makes /root/user.admin.USER.tar.zst with backup/, domains/ and
# imap/, the dump by mysqldump from the stand-in's MariaDB. Both archives are
# written by tar and the zstd program, as DirectAdmin's default does.
set -euo pipefail
u="$1" d="$2"
T=/root/pkg
rm -rf "$T"
mkdir -p "$T/backup/$d" "$T/domains/$d" "$T/imap/$d/info"
printf 'username=%s\ndomain=%s\nquota=unlimited\n' "$u" "$d" > "$T/backup/user.conf"
printf 'domain=%s\nphp1_select=1\n' "$d" > "$T/backup/$d/domain.conf"
n=0
{ echo 'MAILTO=""'; crontab -l -u "$u" | while IFS= read -r line; do n=$((n + 1)); printf '%s=%s\n' "$n" "$line"; done; } > "$T/backup/crontab.conf"
for db in $(mysql -N -B -e "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '${u}\\_%'"); do
  mysqldump --single-transaction "$db" > "$T/backup/$db.sql"
  : > "$T/backup/$db.conf"
  for user in $(mysql -N -B -e "SELECT User FROM mysql.user WHERE User LIKE '${u}\\_%' AND Host='localhost'"); do
    hash="$(mysql -N -B -e "SELECT authentication_string FROM mysql.user WHERE User='$user' AND Host='localhost'")"
    printf '%s=passwd=%%2A%s\n' "$user" "${hash#\*}" >> "$T/backup/$db.conf"
  done
done
cp -a "/home/$u/public_html" "$T/domains/$d/public_html"
mkdir -p /root/rest/scripts && echo "kept in the home" > /root/rest/scripts/marker.txt
tar --zstd -cf "$T/backup/home.tar.zst" -C /root/rest .
echo 'mail stays with the old host' > "$T/imap/$d/info/inbox"
cd "$T" && tar --zstd -cf "/root/user.admin.$u.tar.zst" backup domains imap
rm -rf "$T" /root/rest
MK
directadmin_proof() {
  archive_tools
  local file="user.admin.$SHOP.tar.zst"
  echo
  echo "## 3. A DirectAdmin-layout backup file of $SHOP (made by the stand-in, not by DirectAdmin)"
  podman cp "$WORK/mkda.sh" "$CTR:/root/mkda.sh"
  rpm -q zstd >/dev/null 2>&1 || dnf -y -q install zstd >/dev/null 2>&1
  in_ctr "rpm -q zstd >/dev/null 2>&1 || dnf -y -q install zstd >/dev/null 2>&1; bash /root/mkda.sh $SHOP $SHOP_DOMAIN" && podman cp "$CTR:/root/$file" "$WORK/$file"
  check "the file is zstd and holds user.conf, the dump, the website and the home archive" bash -c "zstd -q -t $WORK/$file && tar --zstd -tf $WORK/$file > $WORK/list && for f in backup/user.conf backup/${SHOP}_wp.sql backup/${SHOP}_wp.conf backup/home.tar.zst domains/$SHOP_DOMAIN/public_html/wp-config.php; do grep -qx \"\$f\" $WORK/list || exit 1; done"
  echo "  $file: $(stat -c %s "$WORK/$file") bytes"

  echo
  echo "## 4. Move $SHOP_DOMAIN from it"
  upload "$WORK/$file"
  echo "  not carried: $(json "$WORK/answer.json" "[i['text'][:60] for i in d['source']['archive']['not_carried']]")"
  check "the upload is read as DirectAdmin's: account $SHOP, $SHOP_DOMAIN, the database ${SHOP}_wp" test "$code" = 200 -a "$(json "$WORK/answer.json" "' '.join([d['source']['archive'].get('panel',''), d['source']['archive']['user'], d['source']['archive']['domain'], ','.join(d['source']['archive']['databases'])])")" = "directadmin $SHOP $SHOP_DOMAIN ${SHOP}_wp"
  check "it says that mail does not move and that the file names no PHP version, and speaks of no cPanel" test "$(json "$WORK/answer.json" "(lambda n: str(any(i['part']=='mail' for i in n) and any(i['part']=='php' for i in n) and not any('cPanel' in i['text'] for i in n)))(d['source']['archive']['not_carried'])")" = True
  check "the file is root's 0600 and the one uploaded" test "$(stat -c '%U %a' "$UPLOADED/$SRC/archive")" = "root 600" -a "$(sha256sum < "$UPLOADED/$SRC/archive")" = "$(sha256sum < "$WORK/$file")"
  sample_start
  archive_move "$SHOP"
  sample_stop
  check "the move succeeded" test "$state" = succeeded
  check "the job names the DirectAdmin backup file" test "$(jm "['source_host']")" = "a DirectAdmin backup file"
  check "the tier is Native" test "$(jm "['tier']")" = native
  local src_sum dst_sum
  src_sum="$(in_ctr "sha256sum /home/$SHOP/public_html/wp-config.php" | cut -d' ' -f1)"
  dst_sum="$(sha256sum "/home/$SHOP/public_html/wp-config.php" 2>/dev/null | cut -d' ' -f1)"
  check "wp-config.php arrived unchanged and is the site user's" test -n "$src_sum" -a "$src_sum" = "$dst_sum" -a "$(stat -c %U "/home/$SHOP/public_html/wp-config.php" 2>/dev/null)" = "$SHOP"
  check "the old path domains/$SHOP_DOMAIN/public_html leads to public_html" test "$(readlink -f "/home/$SHOP/domains/$SHOP_DOMAIN/public_html")" = "/home/$SHOP/public_html"
  check "what backup/home.tar.zst held is in the home" grep -qx "kept in the home" "/home/$SHOP/scripts/marker.txt"
  check "no mail came" test ! -e "/home/$SHOP/imap"
  local src_hash dst_hash src_posts dst_posts
  src_hash="$(in_ctr "mysql -N -e \"SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'\"")"
  dst_hash="$(mysql --protocol=socket -uroot -N -e "SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'" 2>/dev/null)"
  check "the database user has the password hash of the backup" test -n "$src_hash" -a "$src_hash" = "$dst_hash"
  src_posts="$(in_ctr "mysql -N -e 'SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts'")"
  dst_posts="$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts" 2>/dev/null)"
  check "the database has the same rows (wp_posts $src_posts = $dst_posts)" test -n "$src_posts" -a "$src_posts" != 0 -a "$src_posts" = "$dst_posts"
  check "the scheduled job arrived in the site user's crontab" grep -q "wp-cron.php" "/var/spool/cron/$SHOP"
  check "the preview serves the site's title" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/ | grep -q '$TITLE'"
  echo "  verify: $(jm "['verify']['verdict']"); notes: $(jm "['notes']")"
  verify_differences
  check "verify compared the copy with the old site and found no difference" test "$(jm "['verify']['cutover_allowed']")" = True
  gate="$(jm "['gate']")"
  if [ "$gate" = closed ]; then
    call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the notes were read and accepted"}')"
    cp "$WORK/answer.json" "$WORK/job.json"; gate="$(jm "['gate']")"
  fi
  call POST "/api/v1/websites/migrations/$JOB/ready" "$(body ready '{}')"
  cp "$WORK/answer.json" "$WORK/job.json"
  check "marked ready" test "$(jm "['gate']")" = ready
  check "the uploaded file is deleted from this server, its folder too" uploaded_gone
  check "no password or hash was in any process's arguments" bash -c "test -s $WORK/ps-samples.txt && ! grep -qF -e \"$(cat "$WORK/shop.pw")\" -e '$src_hash' $WORK/ps-samples.txt"

  echo
  echo "## 5. What is refused, before anything is made"
  local before
  before="$(kept_folders)"
  python3 - "$WORK/evil.tar.gz" "$RUNID" <<'PY'
import io, sys, tarfile
out, runid = sys.argv[1], sys.argv[2]
with tarfile.open(out, "w:gz") as t:
    for name, body in [("backup/user.conf", b"username=evil\ndomain=evil.proof.test\n"),
                       ("domains/../../../../tmp/sifruno-evil-%s" % runid, b"escaped\n")]:
        i = tarfile.TarInfo(name); i.size = len(body); t.addfile(i, io.BytesIO(body))
PY
  upload "$WORK/evil.tar.gz"
  check "a name that climbs out of the file is refused (422), and nothing is written or kept" test "$code" = 422 -a ! -e "/tmp/sifruno-evil-$RUNID" -a "$(kept_folders)" = "$before"
  head -c "$(($(stat -c %s "$WORK/$file") / 2))" "$WORK/$file" > "$WORK/half.tar.zst"
  upload "$WORK/half.tar.zst"
  check "half of the same file is refused (422) as damaged" test "$code" = 422 -a "$(json "$WORK/answer.json" "'damaged' in d['detail']")" = True
  head -c 200000 /dev/urandom | gzip > "$WORK/random.tar.gz"
  upload "$WORK/random.tar.gz"
  check "a file of neither kind is refused (422), naming both" bash -c "test $code = 422 && grep -q cPanel $WORK/answer.json && grep -q DirectAdmin $WORK/answer.json"
  check "none of the refused files was kept" test "$(kept_folders)" = "$before"
  lost_rules directadmin
}
if [ "$MODE" = directadmin ]; then
  directadmin_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

# ---- A CyberPanel backup file (cyberpanel mode) ---------------------------------
# With "cyberpanel" (proof.sh migrate-cyberpanel), the stand-in plays the old
# server and mkcyber.sh makes a website backup of the shop site in the layout
# internal/cyberbackup takes from CyberPanel's public source. The site's
# database and user get a random name first, as a one-click installer makes
# them. The stand-in is not CyberPanel, and no backup from a real CyberPanel
# server has been read.
cat > "$WORK/mkcyber.sh" <<'MK'
#!/bin/bash
# STAND-IN for CyberPanel's website backup in the migration proof: not
# CyberPanel. Makes /root/backup-DOMAIN.tar.gz with meta.xml, public_html/
# (the whole home), the dump and the vhost.conf files, after giving the site's database
# a random name. /root/db.pw is the new database user's password.
set -euo pipefail
u="$1" d="$2" db="$3" app="$4" alias="$5" child="$6" php="$7"
T=/root/pkg
rm -rf "$T"
mkdir -p "$T/public_html"
pw="$(cat /root/db.pw)"
mysqldump --single-transaction "${u}_wp" > "$T/$db.sql"
mysql -e "CREATE DATABASE \`$db\`"
mysql "$db" < "$T/$db.sql"
printf "CREATE USER '%s'@'localhost' IDENTIFIED BY '%s';\nGRANT ALL PRIVILEGES ON \`%s\`.* TO '%s'@'localhost';\n" "$db" "$pw" "$db" "$db" | mysql
# The password goes to sed from a file, never an argument.
printf "s/\\(define( *'DB_NAME', *'\\)[^']*'/\\\\1%s'/\ns/\\(define( *'DB_USER', *'\\)[^']*'/\\\\1%s'/\ns/\\(define( *'DB_PASSWORD', *'\\)[^']*'/\\\\1%s'/\n" "$db" "$db" "$pw" > /root/names.sed
sed -i -f /root/names.sed "/home/$u/public_html/wp-config.php"
rm -f /root/names.sed /root/db.pw
hash="$(mysql -N -B -e "SELECT authentication_string FROM mysql.user WHERE User='$db' AND Host='localhost'")"
cp -a "/home/$u/public_html" "$T/public_html/public_html"
mkdir -p "$T/public_html/$child"
echo "the second domain's page" > "$T/public_html/$child/index.html"
home="/home/$d"
{
  printf '<?xml version="1.0" ?>\n<metaFile><BackupWholeDir>1</BackupWholeDir><masterDomain>%s</masterDomain>' "$d"
  printf '<phpSelection>PHP %s.%s</phpSelection><externalApp>%s</externalApp>' "${php:0:1}" "${php:1}" "$app"
  printf '<ChildDomains><domain><domain>%s</domain><path>%s/public_html</path></domain>' "$alias" "$home"
  printf '<domain><domain>%s</domain><path>%s/%s</path></domain></ChildDomains>' "$child" "$home" "$child"
  printf '<Databases><database><dbName>%s</dbName><databaseUsers><dbUser>%s</dbUser><dbHost>localhost</dbHost><password>%s</password></databaseUsers></database></Databases></metaFile>\n' "$db" "$db" "$hash"
} > "$T/meta.xml"
cat > "$T/vhost.conf" <<'CONF'
docRoot                   $VH_ROOT/public_html
vhDomain                  $VH_NAME
index  {
  useServer               0
  indexFiles              index.php, index.html
}
CONF
# The child domain that serves the website's own folder has its own.
printf 'docRoot                   %s/public_html\n' "$home" > "$T/$alias.vhost.conf"
tar -czf "/root/backup-$d.tar.gz" -C "$T" .
rm -rf "$T"
MK
# all_users: the database accounts of this server, one a line.
all_users() { mysql --protocol=socket -uroot -N -e "SELECT CONCAT(User,'@',Host) FROM mysql.user ORDER BY 1"; }
cyberpanel_proof() {
  archive_tools
  local file="backup-$SHOP_DOMAIN.tar.gz" app="cyb$RUNID" db alias="also$RUNID.proof.test" child="second$RUNID.proof.test"
  db="k$(secret | cut -c1-13)"
  local new_db="${app}_$db"
  echo
  echo "## 3. A CyberPanel-layout backup file of $SHOP_DOMAIN (made by the stand-in, not by CyberPanel)"
  secret > "$WORK/db.pw"
  podman cp "$WORK/db.pw" "$CTR:/root/db.pw"
  podman cp "$WORK/mkcyber.sh" "$CTR:/root/mkcyber.sh"
  in_ctr "bash /root/mkcyber.sh $SHOP $SHOP_DOMAIN $db $app $alias $child $PHPXY" && podman cp "$CTR:/root/$file" "$WORK/$file"
  check "the file holds meta.xml, the dump, vhost.conf, the website and the second domain's folder" bash -c "tar -tzf $WORK/$file > $WORK/list && for f in ./meta.xml ./$db.sql ./vhost.conf ./public_html/public_html/wp-config.php ./public_html/$child/index.html; do grep -qx \"\$f\" $WORK/list || exit 1; done"
  check "the old site's wp-config.php names the random database" in_ctr "grep -q \"'DB_NAME', *'$db'\" /home/$SHOP/public_html/wp-config.php"
  echo "  $file: $(stat -c %s "$WORK/$file") bytes"

  echo
  echo "## 4. Move $SHOP_DOMAIN from it"
  upload "$WORK/$file"
  echo "  not carried: $(json "$WORK/answer.json" "[i['text'][:60] for i in d['source']['archive']['not_carried']]")"
  check "the upload is read as CyberPanel's: account $app, $SHOP_DOMAIN, the database $new_db" test "$code" = 200 -a "$(json "$WORK/answer.json" "' '.join([d['source']['archive'].get('panel',''), d['source']['archive']['user'], d['source']['archive']['domain'], ','.join(d['source']['archive']['databases'])])")" = "cyberpanel $app $SHOP_DOMAIN $new_db"
  check "it says the database takes a new name, and names the second domain as not set up" test "$(json "$WORK/answer.json" "(lambda n: str(any('becomes $new_db' in t for t in n) and any('$child' in t and 'not set up' in t for t in n)))([i['text'] for i in d['source']['archive']['not_carried']])")" = True
  local users_before
  users_before="$(all_users)"
  sample_start
  archive_move "$app"
  sample_stop
  check "the move succeeded" test "$state" = succeeded
  check "the job names the CyberPanel backup file" test "$(jm "['source_host']")" = "a CyberPanel backup file"
  check "the tier is Native" test "$(jm "['tier']")" = native
  check "the job says the website's other domain $alias was not added" grep -qF "other domains ($alias) were not added" "$WORK/job.json"
  local config="/home/$app/public_html/wp-config.php"
  check "wp-config.php is the site user's and names the new database and user" bash -c "test \"\$(stat -c %U $config)\" = $app && grep -q \"'DB_NAME', *'$new_db'\" $config && grep -q \"'DB_USER', *'$new_db'\" $config"
  in_ctr "cat /home/$SHOP/public_html/wp-config.php" > "$WORK/old-config.php"
  check "nothing else of wp-config.php changed" python3 -c "import sys; a=open(sys.argv[1]).read().splitlines(); b=open(sys.argv[2]).read().splitlines(); d=[(x,y) for x,y in zip(a,b) if x!=y]; assert len(a)==len(b) and len(d)==2 and all('DB_NAME' in x or 'DB_USER' in x for x,y in d), d" "$WORK/old-config.php" "$config"
  check "the second domain's files are in the home" test -f "/home/$app/$child/index.html"
  local src_hash dst_hash src_posts dst_posts
  src_hash="$(in_ctr "mysql -N -e \"SELECT authentication_string FROM mysql.user WHERE User='$db' AND Host='localhost'\"")"
  dst_hash="$(mysql --protocol=socket -uroot -N -e "SELECT authentication_string FROM mysql.user WHERE User='$new_db' AND Host='localhost'" 2>/dev/null)"
  check "the database user $new_db has the password hash of the backup" test -n "$src_hash" -a "$src_hash" = "$dst_hash"
  src_posts="$(in_ctr "mysql -N -e 'SELECT COUNT(*) FROM $db.wp_posts'")"
  dst_posts="$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM $new_db.wp_posts" 2>/dev/null)"
  check "the database has the same rows (wp_posts $src_posts = $dst_posts)" test -n "$src_posts" -a "$src_posts" != 0 -a "$src_posts" = "$dst_posts"
  check "no database has the old random name here" test "$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='$db'" 2>/dev/null)" = 0
  check "the only database account that was added is $new_db: the move's own is gone" test "$(comm -13 <(echo "$users_before") <(all_users))" = "$new_db@localhost"
  check "the preview serves the site's title and its post" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/ | grep -q '$TITLE' && curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/moved-with-sifruno/ | grep -q 'Moved with Sifruno'"
  echo "  verify: $(jm "['verify']['verdict']"); notes: $(jm "['notes']")"
  verify_differences
  check "verify compared the copy with the old site and found no difference" test "$(jm "['verify']['cutover_allowed']")" = True
  gate="$(jm "['gate']")"
  if [ "$gate" = closed ]; then
    call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the notes were read and accepted"}')"
    cp "$WORK/answer.json" "$WORK/job.json"; gate="$(jm "['gate']")"
  fi
  call POST "/api/v1/websites/migrations/$JOB/ready" "$(body ready '{}')"
  cp "$WORK/answer.json" "$WORK/job.json"
  check "marked ready" test "$(jm "['gate']")" = ready
  check "the uploaded file is deleted from this server, its folder too" uploaded_gone
  check "no password or hash was in any process's arguments" bash -c "test -s $WORK/ps-samples.txt && ! grep -qF -e \"$(cat "$WORK/db.pw")\" -e '$src_hash' $WORK/ps-samples.txt"

  echo
  echo "## 5. A protected website is refused, before anything is made"
  local before accounts_before
  before="$(kept_folders)"
  users_before="$(all_users)"
  accounts_before="$(getent passwd | wc -l)"
  python3 - "$WORK/protected.tar.gz" <<'PY'
import io, sys, tarfile
files = {
    "meta.xml": b'<?xml version="1.0" ?><metaFile><BackupWholeDir>1</BackupWholeDir><masterDomain>private.proof.test</masterDomain>'
                b'<phpSelection>PHP 8.3</phpSelection><externalApp>privacct</externalApp></metaFile>',
    "public_html/public_html/index.html": b"members only\n",
    "vhost.conf": b"docRoot $VH_ROOT/public_html\nrealm members {\n  userDB  {\n    location  /home/private.proof.test/.htpasswd\n  }\n}\ncontext / {\n  realm  members\n}\n",
}
with tarfile.open(sys.argv[1], "w:gz") as t:
    for name, body in files.items():
        i = tarfile.TarInfo("./" + name); i.size = len(body); t.addfile(i, io.BytesIO(body))
PY
  upload "$WORK/protected.tar.gz"
  echo "  why: $(json "$WORK/answer.json" "d['detail']")"
  check "a backup with password protection is refused (422), saying so" test "$code" = 422 -a "$(json "$WORK/answer.json" "'password protection' in d['detail']")" = True
  check "nothing of it was kept or made: no upload, no account, no database account" test "$(kept_folders)" = "$before" -a "$(getent passwd | wc -l)" = "$accounts_before" -a "$(all_users)" = "$users_before"
}
if [ "$MODE" = cyberpanel ]; then
  cyberpanel_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

# ---- A Plesk backup file (plesk mode) -------------------------------------------
# With "plesk" (proof.sh migrate-plesk), the stand-in plays the old server and
# mkplesk.sh makes a subscription backup of the shop site in the layout
# internal/pleskbackup takes from Plesk's public pages and schemas. The site's
# database and user get names without the account's first, as Plesk's have.
# The stand-in is not Plesk, and no backup from a real Plesk server has been
# read.
cat > "$WORK/mkplesk.sh" <<'MK'
#!/bin/bash
# STAND-IN for Plesk's subscription backup in the migration proof: not Plesk.
# Makes /root/backup_DOMAIN_DATE.tar: backup_info_DATE.xml, the subscription's
# folder in two archives (the person's files and Apache's), the dumps, the web
# server's settings and the mail, each in zstd, and data behind the end of the
# TAR as Plesk writes it. /root/db.pw is the new database user's password.
set -euo pipefail
u="$1" d="$2" db="$3" user="$4" app="$5" alias="$6" blog="$7" php="$8" date=2612291730
T=/root/pkg H=/root/vhost
rm -rf "$T" "$H"
mkdir -p "$T/databases/$db" "$T/databases/${app}_stats" "$T/.discovered/backup_info_$date" "$H/$blog" "$H/private" "$H/logs" "$H/etc" /root/one
pw="$(cat /root/db.pw)"
# The website's folder has the path it has on a Plesk server, and a folder
# whose password file is named by that path.
mkdir -p "/var/www/vhosts/$d"
ln -sfn "/home/$u/public_html" "/var/www/vhosts/$d/httpdocs"
install -d -o "$u" -g "$u" "/home/$u/public_html/staff"
echo "staff only" > "/home/$u/public_html/staff/index.html"
printf 'staff:%s\n' "$(openssl passwd -apr1 -stdin < /root/ht.pw)" > "/home/$u/public_html/staff/.htpasswd"
printf 'AuthType Basic\nAuthName "Staff area"\nAuthUserFile /var/www/vhosts/%s/httpdocs/staff/.htpasswd\nRequire valid-user\n' "$d" > "/home/$u/public_html/staff/.htaccess"
chown -R "$u:$u" "/home/$u/public_html/staff"
mysqldump --single-transaction "${u}_wp" > /root/one/wp.sql
mysql -e "CREATE DATABASE \`$db\`; CREATE DATABASE \`${app}_stats\`; CREATE TABLE \`${app}_stats\`.seen (n int); INSERT INTO \`${app}_stats\`.seen VALUES (7)"
mysql "$db" < /root/one/wp.sql
printf "CREATE USER '%s'@'localhost' IDENTIFIED BY '%s';\nGRANT ALL PRIVILEGES ON \`%s\`.* TO '%s'@'localhost';\n" "$user" "$pw" "$db" "$user" | mysql
# The password goes to sed from a file, never an argument.
printf "s/\\(define( *'DB_NAME', *'\\)[^']*'/\\\\1%s'/\ns/\\(define( *'DB_USER', *'\\)[^']*'/\\\\1%s'/\ns/\\(define( *'DB_PASSWORD', *'\\)[^']*'/\\\\1%s'/\n" "$db" "$user" "$pw" > /root/names.sed
sed -i -f /root/names.sed "/home/$u/public_html/wp-config.php"
rm -f /root/names.sed /root/db.pw /root/ht.pw
cp -a "/home/$u/public_html" "$H/httpdocs"
mkdir -p "$H/httpdocs/wp-content/uploads"
echo "uploaded through the website" > "$H/httpdocs/wp-content/uploads/by-apache.txt"
chown apache:apache "$H/httpdocs/wp-content/uploads/by-apache.txt"
echo "the second website's page" > "$H/$blog/index.html"
echo "kept beside the website" > "$H/private/marker.txt"
echo "not the website's" > "$H/logs/access_log"; echo "a chroot's" > "$H/etc/passwd"
(cd "$H" && tar --zstd -cf "$T/backup_user-data_$date.tzst" --exclude=by-apache.txt -- *)
(cd "$H" && tar --zstd -cf "$T/backup_apache-files_$date.tzst" httpdocs/wp-content/uploads/by-apache.txt)
for name in "$db" "${app}_stats"; do
  mysqldump --single-transaction "$name" > "/root/one/backup_sqldump_$date"
  tar --zstd -cf "$T/databases/$name/backup_sqldump_$date.tzst" -C /root/one "backup_sqldump_$date"
done
rm -rf /root/one; mkdir -p /root/one/conf /root/one/info/Maildir/cur
echo 'ExpiresActive On' > /root/one/conf/vhost.conf
echo 'mail stays with the old host' > /root/one/info/Maildir/cur/1
tar --zstd -cf "$T/backup_conf_$date.tzst" -C /root/one/conf .
tar --zstd -cf "$T/backup_domainmail_$date.tzst" -C /root/one info
b64() { printf %s "$1" | base64 -w0; }
cat > "$T/backup_info_$date.xml" <<XML
<?xml version="1.0" encoding="UTF-8"?>
<migration-dump agent-name="stand-in, not Plesk" dump-version="18.0.70" content-included="true" encryption-type="panel-key">
 <dump-info><description/><os-description type="unix"/><cp-description><directories vhosts="/var/www/vhosts"/></cp-description></dump-info>
 <domain name="$d" www="true">
  <preferences><domain-alias name="$alias" web="true"><status><enabled/></status></domain-alias></preferences>
  <properties><status><enabled/></status><dns-zone/></properties>
  <mailsystem><mailusers><mailuser name="info"/></mailusers></mailsystem>
  <databases>
   <database name="$db" type="mysql"><dbuser name="$user"><password type="sym">unreadable-here</password></dbuser></database>
   <database name="${app}_stats" type="mysql"><dbuser name="${app}_s"><password type="sym">unreadable-here</password></dbuser></database>
  </databases>
  <phosting https="true" www-root="httpdocs">
   <preferences><sysuser name="$app" home="/var/www/vhosts/$d"><scheduled-tasks>
     <scheduled-task sys-user-login="$app" is-active="true" type="exec" command="/usr/bin/php /var/www/vhosts/$d/httpdocs/wp-cron.php" arguments="" minute="17" hour="*" day-of-month="*" month="*" day-of-week="*"/>
     <scheduled-task sys-user-login="$app" is-active="true" type="http" command="https://$d/secret-address" arguments="" minute="5" hour="*" day-of-month="*" month="*" day-of-week="*"/>
    </scheduled-tasks></sysuser><pdir name="plesk-stat"/></preferences>
   <limits-and-permissions><scripting php="true" php_handler_id="plesk-php$php-fpm"/></limits-and-permissions>
   <php-settings><setting><name>memory_limit</name><value>256M</value></setting></php-settings>
   <web-settings vhost-name="$d"><setting><name>additionalSettings</name><value encoding="base64">$(b64 'Header set X-Old one')</value></setting></web-settings>
   <sites><site name="$blog"><phosting www-root="$blog"/></site></sites>
  </phosting>
 </domain>
</migration-dump>
XML
echo x > "$T/.discovered/backup_info_$date/props"
(cd "$T" && tar -cf "/root/backup_${d}_$date.tar" .discovered backup_* databases)
printf 'what Plesk keeps behind the end of its files\n%.0s' $(seq 40) >> "/root/backup_${d}_$date.tar"
rm -rf "$T" "$H" /root/one
MK
plesk_proof() {
  archive_tools
  local file="backup_${SHOP_DOMAIN}_2612291730.tar" app="plk$RUNID" db user alias="also$RUNID.proof.test" blog="blog$RUNID.proof.test" ht
  db="wp_$(secret | cut -c1-6)"; user="wpu_$(secret | cut -c1-6)"
  local new_db="${app}_$db" new_user="${app}_$user"
  echo
  echo "## 3. A Plesk-layout backup file of $SHOP_DOMAIN (made by the stand-in, not by Plesk)"
  secret > "$WORK/db.pw"; secret > "$WORK/ht.pw"; ht="$(cat "$WORK/ht.pw")"
  podman cp "$WORK/db.pw" "$CTR:/root/db.pw"
  podman cp "$WORK/ht.pw" "$CTR:/root/ht.pw"
  podman cp "$WORK/mkplesk.sh" "$CTR:/root/mkplesk.sh"
  rpm -q zstd >/dev/null 2>&1 || dnf -y -q install zstd >/dev/null 2>&1
  in_ctr "rpm -q zstd >/dev/null 2>&1 || dnf -y -q install zstd >/dev/null 2>&1; bash /root/mkplesk.sh $SHOP $SHOP_DOMAIN $db $user $app $alias $blog $PHPXY" && podman cp "$CTR:/root/$file" "$WORK/$file"
  check "the file holds the settings, both archives of the folder, the dumps and the mail, with data behind its end" bash -c "tar -tf $WORK/$file > $WORK/list 2>/dev/null; for f in backup_info_2612291730.xml backup_user-data_2612291730.tzst backup_apache-files_2612291730.tzst backup_domainmail_2612291730.tzst databases/$db/backup_sqldump_2612291730.tzst; do grep -qx \"\$f\" $WORK/list || exit 1; done; tail -c 45 $WORK/$file | grep -q 'behind the end'"
  check "the old site's wp-config.php names the database without the account's name" in_ctr "grep -q \"'DB_NAME', *'$db'\" /home/$SHOP/public_html/wp-config.php"
  check "the old site asks for a password in /staff/" test "$(in_ctr "curl -s -o /dev/null -w '%{http_code}' -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/staff/")" = 401
  echo "  $file: $(stat -c %s "$WORK/$file") bytes"

  echo
  echo "## 4. Move $SHOP_DOMAIN from it"
  upload "$WORK/$file"
  python3 -c "import json,sys; [print('  not carried, %s: %s' % (i['part'], i['text'])) for i in json.load(open(sys.argv[1]))['source']['archive']['not_carried']]" "$WORK/answer.json"
  check "the upload is read as Plesk's: account $app, $SHOP_DOMAIN, the databases $new_db and ${app}_stats" test "$code" = 200 -a "$(json "$WORK/answer.json" "' '.join([d['source']['archive'].get('panel',''), d['source']['archive']['user'], d['source']['archive']['domain'], ','.join(d['source']['archive']['databases'])])")" = "plesk $app $SHOP_DOMAIN $new_db,${app}_stats"
  check "it says the database takes a new name, whose users stay behind, and which other website is not set up" test "$(json "$WORK/answer.json" "(lambda n: str(any('becomes $new_db' in t for t in n) and any('${app}_stats moves, but not its users' in t for t in n) and any('$blog' in t and 'not set up' in t for t in n)))([i['text'] for i in d['source']['archive']['not_carried']])")" = True
  check "it names the task that fetched an address, and not the address" test "$(json "$WORK/answer.json" "(lambda t: str('fetch an address' in t and 'secret-address' not in t and 'unreadable-here' not in t))(str(d))")" = True
  local users_before
  users_before="$(all_users)"
  sample_start
  archive_move "$app"
  sample_stop
  check "the move succeeded" test "$state" = succeeded
  check "the job names the Plesk backup file" test "$(jm "['source_host']")" = "a Plesk backup file"
  check "the tier is Native" test "$(jm "['tier']")" = native
  check "the job says the website's other domain $alias was not added" grep -qF "other domains ($alias) were not added" "$WORK/job.json"
  local config="/home/$app/public_html/wp-config.php"
  check "wp-config.php is the site user's and names the new database and user" bash -c "test \"\$(stat -c %U $config)\" = $app && grep -q \"'DB_NAME', *'$new_db'\" $config && grep -q \"'DB_USER', *'$new_user'\" $config"
  check "httpdocs leads to public_html, and the folder beside it is there" test "$(readlink -f "/home/$app/httpdocs")" = "/home/$app/public_html" -a "$(cat "/home/$app/private/marker.txt")" = "kept beside the website"
  check "the file that Apache owned on the old server is the site user's here" test "$(stat -c %U "/home/$app/public_html/wp-content/uploads/by-apache.txt")" = "$app"
  check "the second website's files are in the home, and logs, the chroot and the mail are not" test -f "/home/$app/$blog/index.html" -a ! -e "/home/$app/logs" -a ! -e "/home/$app/etc" -a ! -e "/home/$app/info"
  local src_hash dst_hash src_posts dst_posts
  src_hash="$(in_ctr "mysql -N -e \"SELECT authentication_string FROM mysql.user WHERE User='$user' AND Host='localhost'\"")"
  dst_hash="$(mysql --protocol=socket -uroot -N -e "SELECT authentication_string FROM mysql.user WHERE User='$new_user' AND Host='localhost'" 2>/dev/null)"
  check "the database user $new_user has the password wp-config.php gives" test -n "$src_hash" -a "$src_hash" = "$dst_hash"
  src_posts="$(in_ctr "mysql -N -e 'SELECT COUNT(*) FROM $db.wp_posts'")"
  dst_posts="$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM $new_db.wp_posts" 2>/dev/null)"
  check "the database has the same rows (wp_posts $src_posts = $dst_posts)" test -n "$src_posts" -a "$src_posts" != 0 -a "$src_posts" = "$dst_posts"
  check "the second database's data moved" test "$(mysql --protocol=socket -uroot -N -e "SELECT n FROM ${app}_stats.seen" 2>/dev/null)" = 7
  check "the only database account that was added is $new_user: the move's own is gone" test "$(comm -13 <(echo "$users_before") <(all_users))" = "$new_user@localhost"
  check "the scheduled job names the file by its new path, which leads to it" bash -c "grep -qF '17 * * * *' /var/spool/cron/$app && grep -qF '/home/$app/httpdocs/wp-cron.php' /var/spool/cron/$app && test -f /home/$app/httpdocs/wp-cron.php && ! grep -q secret-address /var/spool/cron/$app"
  check "the preview serves the site's title and its post" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/ | grep -q '$TITLE' && curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/moved-with-sifruno/ | grep -q 'Moved with Sifruno'"
  # The password goes to curl in a file, never an argument.
  (umask 077; printf 'user = "staff:%s"\n' "$ht" > "$WORK/staff.curl")
  check "/staff/ asks for the password here too, and takes the old one" test "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $SHOP_DOMAIN" http://127.0.0.1/staff/) $(curl -s -K "$WORK/staff.curl" -H "Host: $SHOP_DOMAIN" http://127.0.0.1/staff/)" = "401 staff only"
  echo "  verify: $(jm "['verify']['verdict']"); notes: $(jm "['notes']")"
  verify_differences
  check "verify compared the copy with the old site and found no difference" test "$(jm "['verify']['cutover_allowed']")" = True
  gate="$(jm "['gate']")"
  if [ "$gate" = closed ]; then
    call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the notes were read and accepted"}')"
    cp "$WORK/answer.json" "$WORK/job.json"; gate="$(jm "['gate']")"
  fi
  call POST "/api/v1/websites/migrations/$JOB/ready" "$(body ready '{}')"
  cp "$WORK/answer.json" "$WORK/job.json"
  check "marked ready" test "$(jm "['gate']")" = ready
  check "the uploaded file is deleted from this server, its folder too" uploaded_gone
  check "no password or hash was in any process's arguments" bash -c "test -s $WORK/ps-samples.txt && ! grep -qF -e \"$(cat "$WORK/db.pw")\" -e '$src_hash' $WORK/ps-samples.txt"

  echo
  echo "## 5. What is refused, before anything is made"
  local before accounts_before kind want
  before="$(kept_folders)"
  users_before="$(all_users)"
  accounts_before="$(getent passwd | wc -l)"
  python3 - "$WORK" <<'PY'
import io, sys, tarfile
work = sys.argv[1]
info = ('<migration-dump content-included="true"><domain name="private.proof.test"><phosting www-root="%s"><preferences>'
        '<sysuser name="privacct"/>%s</preferences></phosting></domain></migration-dump>')
def inner(files):
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w:gz") as t:
        for name, body in files.items():
            i = tarfile.TarInfo(name); i.size = len(body); t.addfile(i, io.BytesIO(body))
    return out.getvalue()
site = inner({"httpdocs/index.html": b"members only\n"})
def write(name, files):
    with tarfile.open(work + "/" + name, "w") as t:
        for n, body in files.items():
            i = tarfile.TarInfo(n); i.size = len(body); t.addfile(i, io.BytesIO(body))
whole = {"backup_info_2612291730.xml": (info % ("httpdocs", "")).encode(), "backup_user-data_2612291730.tgz": site}
write("plesk-protected.tar", {**whole, "backup_info_2612291730.xml": (info % ("httpdocs", '<pdir name="/"/>')).encode()})
write("plesk-folder.tar", {**whole, "backup_info_2612291730.xml": (info % ("httpdocs/public", "")).encode()})
write("plesk-incremental.tar", {"backup_info_2612291730_2612281730.xml": whole["backup_info_2612291730.xml"], "backup_user-data_2612291730_2612281730.tgz": site})
write("plesk-climbs.tar", {**whole, "backup_user-data_2612291730.tgz": inner({"httpdocs/../../../tmp/sifruno-plesk-evil": b"escaped\n"})})
write("plesk-part.tar", {"httpdocs/index.html": b"members only\n"})
PY
  for kind in "protected:password-protected folder" "folder:from the folder httpdocs/public" "incremental:incremental backup" "part:one part of a Plesk backup" "climbs:damaged"; do
    want="${kind#*:}"; kind="${kind%%:*}"
    upload "$WORK/plesk-$kind.tar"
    echo "  $kind: $(json "$WORK/answer.json" "d['detail']")"
    check "$kind: refused (422), saying \"$want\"" test "$code" = 422 -a "$(json "$WORK/answer.json" "'$want' in d['detail']")" = True
  done
  check "nothing of them was kept or made: no upload, no account, no database account, no file outside" test "$(kept_folders)" = "$before" -a "$(getent passwd | wc -l)" = "$accounts_before" -a "$(all_users)" = "$users_before" -a ! -e /tmp/sifruno-plesk-evil
}
if [ "$MODE" = plesk ]; then
  plesk_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

if [ "$MODE" = whm ]; then
  whm_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

echo
echo "## 3. Sign in, connect, confirm the host key"
# The access key goes in a file, never an argument.
python3 -c "import json,sys; print(json.dumps({'access_key': open(sys.argv[1]).read().strip()}))" "$DIR/state/operator/access.key" > "$WORK/login.json"
CSRF=""
call POST /api/v1/session/login "$WORK/login.json"
CSRF="$(json "$WORK/answer.json" "d['csrf_token']")"
check "the panel signs in with the server's access key" test "$code" = 200 -a -n "$CSRF"
connect() { # connect NAME: opens a source and leaves its id in $SRC
  call POST /api/v1/websites/migrations/sources "$(body open "{\"host\":\"$CIP\",\"port\":22}")"
  SRC="$(json "$WORK/answer.json" "d['source']['id']")"
  cp "$WORK/answer.json" "$WORK/source-$1.json"
}
connect shop
echo "  migration $SRC; key line ends $(json "$WORK/source-shop.json" "d['source']['key_line'].split()[-1]")"
check "connecting makes a key for this migration only" test -n "$SRC" -a -d "$STATE/migrate/$SRC"
check "its private key is root's, mode 0600, in a 0700 folder" test "$(stat -c '%U %a' "$STATE/migrate/$SRC/ssh_key" "$STATE/migrate/$SRC" 2>/dev/null | paste -sd ' ')" = "root 600 root 700"
call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
check "the old server is not read before its host key is confirmed (422)" test "$code" = 422
call POST "/api/v1/websites/migrations/sources/$SRC/host-key" "$(body fp '{"fingerprint":"SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}')"
check "a fingerprint the server did not offer is refused (422)" test "$code" = 422
pin() { # pin NAME: confirms the fingerprint the stand-in's own key has
  local fp
  fp="$(in_ctr "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub" | awk '{print $2}')"
  call POST "/api/v1/websites/migrations/sources/$SRC/host-key" "$(body fp "{\"fingerprint\":\"$fp\"}")"
  pinned="$(json "$WORK/answer.json" "d['source']['pinned_fingerprint']")"
  [ "$code" = 200 ] && [ "$pinned" = "$fp" ]
}
check "the fingerprint ssh-keygen shows on the old server is confirmed" pin shop
check "known_hosts holds only that key, under the migration alias" bash -c "[ \$(wc -l < $STATE/migrate/$SRC/known_hosts) = 1 ] && grep -q '^sifruno-migration-source ssh-ed25519 ' $STATE/migrate/$SRC/known_hosts"
call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
check "without the key line on the old server, the sign-in is refused (422)" test "$code" = 422
install_key() { in_ctr "$(json "$WORK/source-$1.json" "d['source']['install_command']")"; }
install_key shop
check "the admin's command adds one restricted key line to root's authorized_keys" in_ctr "grep -c ' sifruno-migration-$SRC\$' /root/.ssh/authorized_keys | grep -qx 1 && grep -q '^restrict ssh-ed25519 ' /root/.ssh/authorized_keys"
call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
echo "  accounts listed: $(json "$WORK/answer.json" "' '.join(a['user'] for a in d['accounts'])")"
check "discovery lists the $COUNT_WORD accounts with whmapi1 listaccts" test "$(json "$WORK/answer.json" "len(d['accounts'])")" = "$COUNT"

# ---- Certificates (cert mode) -------------------------------------------------
# With "cert" as the third argument, after section 3 this runs instead of
# the SSH path's own moves: shop moves over SSH and its certificate is
# copied, so the copy answers https at once with the old site's certificate
# and is compared with the old site over https; race's certificate expired,
# so it is not copied and the move still finishes; staff moves with the
# WHM login (the WHM stand-in, started here) and its certificate comes
# through WHM's API.
cert_move() { # cert_move USER: the move and its comparison; JOB and $WORK/job.json
  call POST /api/v1/websites/migrations "$(body start "{\"source\":\"$SRC\",\"username\":\"$1\"}")"
  JOB="$(json "$WORK/answer.json" "d['job']['id']")"
  [ "$code" = 202 ] || echo "  start answered $code: $(head -c 400 "$WORK/answer.json")"
  for _ in $(seq 1 450); do
    call GET "/api/v1/websites/jobs/$JOB"
    cp "$WORK/answer.json" "$WORK/job.json"
    state="$(json "$WORK/job.json" "d['job']['state']")"
    [ "$state" != running ] && break
    sleep 2
  done
  cert_compared
  echo "  job $JOB: $state"
  python3 -c "import json,sys; [print('    %-8s %-8s %s' % (s['name'], s['state'], s['message'][:400].rstrip())) for s in json.load(open(sys.argv[1]))['job']['steps']]" "$WORK/job.json"
  # A slow emulated server can miss the comparison's 20 s for a page right
  # after the copy. The panel then says to press Compare again, so this does.
  local again
  for again in 1 2; do
    [ "$(jm "['verify']['cutover_allowed']")" = True ] && break
    echo "  the comparison: $(jm "['verify']['verdict']"); gate $(jm "['gate']")"
    python3 -c "import json,sys; [print('    ' + l) for l in json.load(open(sys.argv[1]))['job']['migration']['verify']['lines'] if l.startswith('FAIL')]" "$WORK/job.json"
    call POST "/api/v1/websites/migrations/$JOB/verify" "$(body verify '{}')"
    echo "  Compare again ($again): $code"
    sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
    cert_compared
  done
}
cert_compared() { # waits until the comparison has ended; $WORK/job.json
  for _ in $(seq 1 150); do
    [ "$(json "$WORK/job.json" "(d['job']['migration'].get('verify') or {}).get('running')")" = False ] && break
    sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
  done
}
cert_same() { # the comparison found no difference
  verify_differences
  check "verify compared the copy with the old site and found no difference" test "$(jm "['verify']['cutover_allowed']")" = True
}
jm() { json "$WORK/job.json" "d['job']['migration']$1"; }
ssl_step() { json "$WORK/job.json" "[s for s in d['job']['steps'] if s['name']=='ssl'][0]['$1']"; }
served() { # served DOMAIN HOST:PORT: the SHA-256 fingerprint of the certificate served there for DOMAIN
  openssl s_client -connect "$2" -servername "$1" </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256 2>/dev/null | sed 's/.*=//'
}
cert_ready() { # accepts notes, never a difference, when they keep the gate closed, then marks the website ready
  if [ "$(jm "['gate']")" = closed ] && [ "$(jm "['verify']['cutover_allowed']")" = True ]; then
    call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the notes were read and accepted"}')"
    cp "$WORK/answer.json" "$WORK/job.json"
  fi
  call POST "/api/v1/websites/migrations/$JOB/ready" "$(body ready '{}')"
  cp "$WORK/answer.json" "$WORK/job.json"
  echo "  marked ready: gate $(jm "['gate']"), DNS records $(jm "['dns']")"
}
site_https() { # site_https ACCOUNT: the website's https as the panel's API answers it
  call GET "/api/v1/websites/sites/$1"
  json "$WORK/answer.json" "d['https']"
}
key_line() { sed -n 2p "$1"; } # a line of a key's base64, to look for it elsewhere

cert_proof() {
  echo
  echo "## 4. $SHOP_DOMAIN over SSH: its certificate is copied"
  sample_start
  cert_move "$SHOP"
  sample_stop
  check "the move succeeded" test "$state" = succeeded
  echo "  certificate step: $(ssl_step state): $(ssl_step message)"
  check "the certificate step copied the old server's certificate, issued by the proof's intermediate" bash -c "[ '$(ssl_step state)' = done ] && grep -q 'Copied the old server.s certificate for $SHOP_DOMAIN, issued by Sifruno proof intermediate $RUNID, valid until' <<< \"\$1\"" _ "$(ssl_step message)"
  account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  site="u${account:0:31}"
  echo "  job record: certificate $(jm "['certificate']"); links $(json "$WORK/job.json" "d['job']['result']['url']") $(json "$WORK/job.json" "d['job']['result']['admin_url']")"
  check "the job's links use https" test "$(json "$WORK/job.json" "d['job']['result']['url']")" = "https://$SHOP_DOMAIN/"
  old_fp="$(fingerprint_of "$CA/shop.pem")"
  new_fp="$(served "$SHOP_DOMAIN" 127.0.0.1:443)"
  echo "  this server serves $SHOP_DOMAIN on 443 with SHA-256 $new_fp (the old server's: $old_fp)"
  check "this server serves the old site's own certificate for $SHOP_DOMAIN" test -n "$new_fp" -a "$new_fp" = "$old_fp"
  check "curl --resolve $SHOP_DOMAIN:443:127.0.0.1 with the proof's CA gets the moved site over https" bash -c "curl -s --cacert $CA/root.pem --resolve $SHOP_DOMAIN:443:127.0.0.1 https://$SHOP_DOMAIN/ | grep -q '$TITLE'"
  check "and www.$SHOP_DOMAIN, which the certificate also names, the same way" bash -c "curl -s -o /dev/null --cacert $CA/root.pem --resolve www.$SHOP_DOMAIN:443:127.0.0.1 https://www.$SHOP_DOMAIN/"
  check "plain http on the copy goes to https (Always use HTTPS, on by default)" bash -c "[ \"\$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/)\" = '301 https://$SHOP_DOMAIN/' ]"
  tls="/etc/sifruno/tls/$site"
  echo "  the broker's certificate path: $(stat -c '%U:%G %a %n' "$tls" "$tls"/* 2>/dev/null | paste -sd ';' -)"
  check "the key is in the broker's certificate path only: root's, 0600, and it matches the certificate" bash -c "[ \"\$(stat -c '%U %a' $tls/key.pem)\" = 'root 600' ] && [ \"\$(openssl pkey -in $tls/key.pem -pubout | sha256sum)\" = \"\$(openssl x509 -in $tls/cert.pem -noout -pubkey | sha256sum)\" ]"
  needle="$(key_line "$CA/shop.key")"
  check "the key is in no panel state, panel log, broker state, job record or process argument" bash -c "! grep -rqaF -- '$needle' $DIR/state $DIR/panel.log $STATE $WORK/job.json $WORK/ps-samples.txt"
  check "nor in the broker's journal or any answer the panel saw" bash -c "! journalctl -u sifruno-broker-proof --no-pager 2>/dev/null | grep -qF -- '$needle' && ! grep -qF -- '$needle' $WORK/answer.json"
  echo "  verify: $(jm "['verify']['verdict']")"
  echo "  pages $(jm "['verify']['pages_compared']") compared, $(jm "['verify']['pages_pass']") pass, $(jm "['verify']['pages_fail']") fail"
  check "the comparison ran over https on both sides (the old server's https log has its requests)" bash -c "[ '$(jm "['verify']['ran']")' = True ] && podman exec $CTR grep -q 'Sifruno-MigrationVerify' /var/log/httpd/ssl_access_log"
  cert_same
  https="$(site_https "$account")"
  echo "  the Domains tab's record: https $https"
  check "the website's https says the certificate was copied from the old server, with its expiry" test "$(json "$WORK/answer.json" "d['https'].get('source')")" = copied -a "$(json "$WORK/answer.json" "d['https']['not_after']")" = "$(date -u -d "$(openssl x509 -noout -enddate -in "$CA/shop.pem" | cut -d= -f2)" +%FT%TZ)"
  echo "  the certificate manager's record: $(python3 -c "import json,sys; print([s for s in json.load(open(sys.argv[1]))['sites'] if s['account_id']==sys.argv[2]])" "$DIR/state/acme/certificates.json" "$account")"
  check "the certificate manager records it as copied, so the renewal loop replaces it before it runs out" test "$(python3 -c "import json,sys; print([s.get('copied') for s in json.load(open(sys.argv[1]))['sites'] if s['account_id']==sys.argv[2]])" "$DIR/state/acme/certificates.json" "$account")" = "[True]"
  check "the panel logged the copy, with no key" bash -c "grep -q 'certificate copied from the old server, valid until' $DIR/panel.log"
  cert_ready
  check "the move is ready for cutover" test "$(jm "['gate']")" = ready

  echo
  echo "## 5. $RACE_DOMAIN over SSH: its certificate expired, so it is not copied and the move finishes"
  connect race; pin race >/dev/null 2>&1; install_key race
  cert_move "$RACE"
  check "the move succeeded" test "$state" = succeeded
  echo "  certificate step: $(ssl_step state): $(ssl_step message)"
  check "the step says plainly that the expired certificate was not copied, what https does now and that the real one follows the DNS" bash -c "[ '$(ssl_step state)' = skipped ] && grep -q \"The old server's certificate was not copied. It expired on 2026-10-01. https works on this server with a temporary certificate that browsers warn about. The real one comes by itself after $RACE_DOMAIN points here.\" <<< \"\$1\"" _ "$(ssl_step message)"
  echo "  job record: certificate $(jm "['certificate']")"
  race_account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  check "the copy answers over http" bash -c "curl -s -H 'Host: $RACE_DOMAIN' http://127.0.0.1/ | grep -q Race"
  race_fp="$(served "$RACE_DOMAIN" 127.0.0.1:443)"
  check "this server does not serve the expired certificate ($race_fp)" test "$race_fp" != "$(fingerprint_of "$CA/race.pem")"
  check "it serves the listener's self-signed certificate for $RACE_DOMAIN before DNS changes" test -n "$race_fp" -a "$race_fp" = "$(fingerprint_of /etc/sifruno/tls/listener.crt)"
  check "the copy answers over https, to a client that accepts that certificate" bash -c "curl -sk --resolve $RACE_DOMAIN:443:127.0.0.1 https://$RACE_DOMAIN/ | grep -q Race"
  check "a note says that its DNS zone is not kept, with the old server's own answer, and what to do" bash -c "grep -qF 'The stand-in has no zone $RACE_DOMAIN' <<< \"\$1\" && grep -qF 'download the zone file' <<< \"\$1\"" _ "$(jm "['notes']")"
  old_zone "$race_account"
  check "and the website offers no records from the old server (404)" test "$code" = 404
  check "plain http is not sent to https" test "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $RACE_DOMAIN" http://127.0.0.1/)" = 200
  check "the broker staged and installed nothing for it" test ! -e "/etc/sifruno/tls/u${race_account:0:31}/cert.pem" -a ! -e "/etc/sifruno/tls/u${race_account:0:31}/key.pem"
  echo "  the Domains tab's record: https $(site_https "$race_account")"
  check "the website has no certificate yet, only a temporary one" test "$(json "$WORK/answer.json" "d['https']['on']")" = False -a "$(json "$WORK/answer.json" "d['https'].get('temporary')")" = True
  check "the comparison ran over http, as before" test "$(jm "['verify']['ran']")" = True
  cert_same
  cert_ready
  check "the move is ready for cutover all the same" test "$(jm "['gate']")" = ready

  whm_standin 6
  echo
  echo "## 7. $STAFF_DOMAIN with the WHM login: its certificate comes through WHM's API"
  python3 -c "import json,sys; print(json.dumps({'address': 'https://' + sys.argv[1] + ':2087', 'token': open(sys.argv[2]).read().strip(), 'tls_fingerprint': sys.argv[3]}))" "$CIP" "$WORK/whm.token" "$STUB_FP" > "$WORK/whm.json"
  call POST /api/v1/websites/migrations/whm "$WORK/whm.json"
  SRC="$(json "$WORK/answer.json" "d['source']['id']")"
  check "WHM's login connects (200)" test "$code" = 200 -a "$(json "$WORK/answer.json" "d['source']['via']")" = whm
  shown="$(json "$WORK/answer.json" "[k['fingerprint'] for k in d['source']['host_keys'] if k['type']=='ssh-ed25519'][0]")"
  call POST "/api/v1/websites/migrations/sources/$SRC/host-key" "$(body fp "{\"fingerprint\":\"$shown\"}")"
  check "the old server's SSH key is confirmed (200)" test "$code" = 200
  sample_start
  cert_move "$STAFF"
  sample_stop
  check "the move succeeded" test "$state" = succeeded
  echo "  certificate step: $(ssl_step state): $(ssl_step message)"
  check "the certificate step copied the old server's certificate" bash -c "[ '$(ssl_step state)' = done ] && grep -q 'Copied the old server.s certificate for $STAFF_DOMAIN' <<< \"\$1\"" _ "$(ssl_step message)"
  check "WHM was asked for it: fetch_vhost_ssl_components" in_ctr "grep -qx fetch_vhost_ssl_components /var/log/whm-standin.log"
  echo "  WHM calls: $(in_ctr "sort /var/log/whm-standin.log | uniq -c | tr -s ' ' | paste -sd ',' -")"
  check "this server serves the old site's own certificate for $STAFF_DOMAIN" test "$(served "$STAFF_DOMAIN" 127.0.0.1:443)" = "$(fingerprint_of "$CA/staff.pem")"
  check "curl --resolve $STAFF_DOMAIN:443:127.0.0.1 with the proof's CA gets the moved site over https" bash -c "curl -s --cacert $CA/root.pem --resolve $STAFF_DOMAIN:443:127.0.0.1 https://$STAFF_DOMAIN/ | grep -q 'Staff site'"
  check "its password folder answers 401 over https without the password, 200 with it" bash -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' --cacert $CA/root.pem --resolve $STAFF_DOMAIN:443:127.0.0.1 https://$STAFF_DOMAIN/private/)\" = 401 ] && [ \"\$(curl -s -o /dev/null -w '%{http_code}' -u 'staff:$HT_PW' --cacert $CA/root.pem --resolve $STAFF_DOMAIN:443:127.0.0.1 https://$STAFF_DOMAIN/private/)\" = 200 ]"
  staff_account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  echo "  verify: $(jm "['verify']['verdict']")"
  cert_same
  echo "  the Domains tab's record: https $(site_https "$staff_account")"
  check "the website's https says the certificate was copied" test "$(json "$WORK/answer.json" "d['https'].get('source')")" = copied
  needle="$(key_line "$CA/staff.key")"
  check "the key is in no panel state, panel log, broker state, job record or process argument" bash -c "! grep -rqaF -- '$needle' $DIR/state $DIR/panel.log $STATE $WORK/job.json $WORK/ps-samples.txt"
  check "the key went to the broker's certificate path" bash -c "[ \"\$(openssl pkey -in /etc/sifruno/tls/u${staff_account:0:31}/key.pem -pubout | sha256sum)\" = \"\$(openssl pkey -in $CA/staff.key -pubout | sha256sum)\" ]"
  check "the WHM login is in no panel state or log" bash -c "! grep -rqF \"\$(cat $WORK/whm.token)\" $DIR/state $DIR/panel.log"
  echo
  echo "## 8. The proof's root leaves this server's trust store"
  rm -f "$ANCHOR" && update-ca-trust extract
  check "the trust store no longer holds the proof's root" bash -c "! grep -q '$(sed -n 2p "$CA/root.pem")' /etc/pki/tls/certs/ca-bundle.crt"
}

if [ "$MODE" = cert ]; then
  cert_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

# ---- PHP versions (php mode) ---------------------------------------------------
# With "php" as the third argument, after section 3 this runs instead of the
# SSH path's own moves (docs/migration-design.md, PHP versions). The
# installer leaves LSPHP 8.3 only; the old sites run 7.4, 8.0, 8.1 and 8.2.
# The summary says so before anything is made; old74 moves with php
# install, old81 with no choice sent (the default installs), old80 with
# php nearest, and old82 stays on the old server for the screenshots.
broker_php() { runuser -u sifpanel -- curl -s --unix-socket "$SOCKET" "$@"; }
php_move() { # php_move USER [install|nearest]: the move and its comparison; JOB and $WORK/job.json
  local choice=""
  [ -n "${2:-}" ] && choice=",\"php\":\"$2\""
  call POST /api/v1/websites/migrations "$(body start "{\"source\":\"$SRC\",\"username\":\"$1\"$choice}")"
  JOB="$(json "$WORK/answer.json" "d['job']['id']")"
  [ "$code" = 202 ] || echo "  start answered $code: $(head -c 400 "$WORK/answer.json")"
  for _ in $(seq 1 450); do
    call GET "/api/v1/websites/jobs/$JOB"
    cp "$WORK/answer.json" "$WORK/job.json"
    state="$(json "$WORK/job.json" "d['job']['state']")"
    [ "$state" != running ] && break
    sleep 2
  done
  for _ in $(seq 1 150); do
    [ "$(json "$WORK/job.json" "(d['job']['migration'].get('verify') or {}).get('running')")" = False ] && break
    sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
  done
  echo "  job $JOB: $state"
  python3 -c "import json,sys; [print('    %-8s %-8s %s' % (s['name'], s['state'], s['message'][:400].rstrip())) for s in json.load(open(sys.argv[1]))['job']['steps']]" "$WORK/job.json"
}
php_step() { json "$WORK/job.json" "[s for s in d['job']['steps'] if s['name']=='php'][0]['$1']"; }
# phpinfo_version URL [HOST]: the version phpinfo() prints there.
phpinfo_version() {
  local host=()
  [ -n "${2:-}" ] && host=(-H "Host: $2")
  curl -s "${host[@]}" "$1" | grep -o 'PHP Version [0-9][0-9.]*' | head -1 | awk '{print $3}'
}
plan_of() { # plan_of USER: the summary's PHP plan for the account, from $WORK/accounts.json
  json "$WORK/accounts.json" "[(a.get('php_source'), a['php'], a['php_exact'], a['php_installed'], a['php_nearest']) for a in d['accounts'] if a['user']=='$1'][0]"
}
journal() { # journal VERSION: this run's rows of the broker's PHP journal for VERSION, as (status, reason)
  broker_php http://unix/v1/php > "$WORK/php-status.json"
  json "$WORK/php-status.json" "[(r['status'], r['reason']) for r in d['recent'] if r['version']=='$1' and r['sequence'] > ${JOURNAL_FROM:-0}]"
}
# reconnect NAME: each move ends by removing its key, so the next one opens
# a new source, confirms its fingerprint and adds its key, as an admin does.
reconnect() { connect "$1"; pin "$1" >/dev/null 2>&1; install_key "$1"; }
lsphp_set() { # lsphp_set XY: the fixed package set the broker installs for that version
  local set="lsphp$1" e
  for e in common mysqlnd gd mbstring xml opcache intl zip process bcmath pdo; do set="$set lsphp$1-$e"; done
  [ "$1" = 74 ] && set="$set lsphp74-json"
  echo "$set"
}
# kept_version USER XY: a move that installed the site's own version; the
# copy answers and phpinfo() says the old site's version.
kept_version() {
  local u="$1" xy="$2" d="$1.proof.test" v="${2:0:1}.${2:1}" old_v new_v tx
  old_v="$(phpinfo_version "http://$d/phpinfo.php")"
  echo "  the old site's phpinfo(): PHP $old_v"
  check "the move succeeded" test "$state" = succeeded
  echo "  php step: $(php_step state): $(php_step message)"
  check "the php step installed PHP $v through the Panel helper, before the account was made" bash -c "[ '$(php_step state)' = done ] && [ \"\$1\" = \"Installed PHP $v on this server through the Panel helper (LiteSpeed's lsphp$xy packages), so the site keeps its version.\" ] && [ \"$(json "$WORK/job.json" "[s['name'] for s in d['job']['steps']][:3]")\" = \"['source', 'php', 'account']\" ]" _ "$(php_step message)"
  # shellcheck disable=SC2046 # one package name per word
  check "lsphp$xy and its fixed package set are installed" rpm -q $(lsphp_set "$xy")
  tx="$(dnf history list "lsphp$xy" 2>/dev/null | awk '$1 ~ /^[0-9]+$/ {print $1; exit}')"
  dnf history info "$tx" 2>/dev/null | grep -E '^(Command Line|User|Return-Code)' | sed 's/^/  dnf history: /'
  check "dnf ran with the broker's fixed arguments: --assumeyes --quiet install and that set" test "$(dnf history info "$tx" 2>/dev/null | sed -n 's/^Command Line *: //p')" = "--assumeyes --quiet install $(lsphp_set "$xy")"
  echo "  the broker's journal for $v: $(journal "$v")"
  check "the broker journaled it: an intent, then success, with the move's reason" test "$(journal "$v")" = "[('intended', 'Move $d, which runs PHP $v'), ('succeeded', 'Move $d, which runs PHP $v')]"
  account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  vhconf="$LSWS/conf/vhosts/sifruno-u${account:0:31}/vhconf.conf"
  check "the copy's vhost runs lsphp$xy" grep -q "lsphp$xy/bin/lsphp" "$vhconf"
  new_v="$(phpinfo_version http://127.0.0.1/phpinfo.php "$d")"
  echo "  the copy's phpinfo(): PHP $new_v"
  check "the copy answers 200 for / and /phpinfo.php" test "$(status -H "Host: $d" http://127.0.0.1/)" = 200 -a "$(status -H "Host: $d" http://127.0.0.1/phpinfo.php)" = 200
  check "phpinfo() on the copy says PHP $old_v, the old site's version" test -n "$old_v" -a "$new_v" = "$old_v" -a "${old_v%.*}" = "$v"
  echo "  verify: $(jm "['verify']['verdict']")"
  check "the comparison allows cutover (gate open)" test "$(jm "['gate']")" = open
}

php_proof() {
  local u v
  echo
  echo "## 4. Before: this server has LSPHP 8.3 only, as the installer leaves it"
  # A server an earlier run used starts again as a fresh install leaves it.
  for v in 74 80 81 82 84; do
    if rpm -q "lsphp$v" >/dev/null 2>&1; then echo "  removing lsphp$v, left by an earlier run"; dnf -y -q remove "lsphp$v" "lsphp$v-*" >/dev/null 2>&1; fi
  done
  broker_php http://unix/v1/php > "$WORK/php-status.json"
  echo "  GET /v1/php: installed $(json "$WORK/php-status.json" "d['installed']"), the list $(json "$WORK/php-status.json" "d['installable']")"
  JOURNAL_FROM="$(json "$WORK/php-status.json" "max([r['sequence'] for r in d['recent']] or [0])")"
  echo "  the broker's PHP journal ends at row ${JOURNAL_FROM:-0}; this run's rows come after it"
  check "the broker says PHP 8.3 is installed, from the list 7.4 to 8.4" test "$(json "$WORK/php-status.json" "(d['installed'], d['installable'])")" = "(['8.3'], ['7.4', '8.0', '8.1', '8.2', '8.3', '8.4'])"
  for v in 74 80 81 82; do
    echo "  old$v$RUNID.proof.test: phpinfo() on the old server says PHP $(phpinfo_version "http://old$v$RUNID.proof.test/phpinfo.php")"
  done
  check "each old site runs its own version (phpinfo: 7.4, 8.0, 8.1, 8.2)" test "$(for v in 74 80 81 82; do phpinfo_version "http://old$v$RUNID.proof.test/phpinfo.php" | cut -d. -f1,2; done | paste -sd ' ')" = "7.4 8.0 8.1 8.2"

  echo
  echo "## 5. The summary, before anything is made"
  call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
  cp "$WORK/answer.json" "$WORK/accounts.json"
  for v in 74 80 81 82; do echo "  old$v$RUNID: (php_source, php, exact, installed, nearest) = $(plan_of "old$v$RUNID")"; done
  echo "  $SHOP: $(plan_of "$SHOP")"
  for v in 74 80 81 82; do
    check "old$v: ea-php$v is PHP ${v:0:1}.${v:1} exactly, not installed here; the summary offers to install it, or run 8.3, the nearest installed" \
      test "$(plan_of "old$v$RUNID")" = "('ea-php$v', '${v:0:1}.${v:1}', True, False, '8.3')"
  done
  check "the stand-in's other sites (ea-php83) run an installed version" test "$(plan_of "$SHOP")" = "('ea-php83', '8.3', True, True, '8.3')"
  check "listing installed nothing" bash -c "! rpm -q lsphp74 lsphp80 lsphp81 lsphp82"

  echo
  echo "## 6. old74$RUNID.proof.test: install PHP 7.4 first (php install), so the site keeps it"
  php_move "old74$RUNID" install
  kept_version "old74$RUNID" 74
  OLD74_ACCOUNT="$account"

  echo
  echo "## 7. old81$RUNID.proof.test: no choice sent, and the default installs PHP 8.1"
  reconnect old81
  php_move "old81$RUNID"
  kept_version "old81$RUNID" 81

  echo
  echo "## 8. old80$RUNID.proof.test: run the nearest installed version (php nearest), with a warning"
  u="old80$RUNID"
  reconnect old80
  call GET "/api/v1/websites/migrations/sources/$SRC/accounts"
  cp "$WORK/answer.json" "$WORK/accounts.json"
  echo "  $u: $(plan_of "$u")"
  check "the summary now names PHP 8.1 as the nearest installed version: the oldest installed one newer than 8.0" test "$(plan_of "$u")" = "('ea-php80', '8.0', True, False, '8.1')"
  php_move "$u" nearest
  check "the move succeeded" test "$state" = succeeded
  echo "  php step: $(php_step state): $(php_step message)"
  check "the php step installed nothing and says the copy runs PHP 8.1, as chosen" bash -c "[ '$(php_step state)' = skipped ] && [ \"\$1\" = 'Not installed: as chosen before the move, the copy runs PHP 8.1, the nearest installed version.' ]" _ "$(php_step message)"
  check "lsphp80 is still not installed" bash -c "! rpm -q lsphp80"
  echo "  notes:"
  json "$WORK/job.json" "'\n'.join('    ' + n for n in d['job']['migration']['notes'])"
  check "a note warns that the site may not work the same, and says how to keep PHP 8.0" test "$(json "$WORK/job.json" "sum(n.startswith('The old site runs PHP 8.0, which is not installed here. As chosen before the move, the copy runs PHP 8.1, the nearest installed version, so the site may not work the same:') and 'install PHP 8.0' in n for n in d['job']['migration']['notes'])")" = 1
  account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
  check "the copy's vhost runs lsphp81" grep -q "lsphp81/bin/lsphp" "$LSWS/conf/vhosts/sifruno-u${account:0:31}/vhconf.conf"
  echo "  phpinfo(): the old site PHP $(phpinfo_version "http://$u.proof.test/phpinfo.php"), the copy PHP $(phpinfo_version http://127.0.0.1/phpinfo.php "$u.proof.test")"
  check "the copy answers 200, on PHP 8.1 as warned" test "$(status -H "Host: $u.proof.test" http://127.0.0.1/)" = 200 -a "$(phpinfo_version http://127.0.0.1/phpinfo.php "$u.proof.test" | cut -d. -f1,2)" = 8.1
  echo "  verify: $(jm "['verify']['verdict']")"
  check "the note keeps cutover locked (gate closed) until someone accepts it" test "$(jm "['gate']")" = closed
  call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the site runs PHP 8.1 instead of 8.0, as chosen"}')"
  cp "$WORK/answer.json" "$WORK/job.json"
  check "accepting the note opens it (gate accepted)" test "$(jm "['gate']")" = accepted

  echo
  echo "## 9. A website's Settings: the installed versions, and an install from the same list"
  call GET "/api/v1/websites/sites/$OLD74_ACCOUNT"
  echo "  php_versions $(json "$WORK/answer.json" "d['php_versions']"), php_installable $(json "$WORK/answer.json" "d['php_installable']")"
  check "the site's page lists 7.4, 8.1 and 8.3 as installed, and 8.0, 8.2 and 8.4 as installable" test "$(json "$WORK/answer.json" "(d['php_versions'], d['php_installable'])")" = "(['7.4', '8.1', '8.3'], ['8.0', '8.2', '8.4'])"
  revision="$(json "$WORK/answer.json" "d['revision']")"
  call POST "/api/v1/websites/sites/$OLD74_ACCOUNT/php" "$(body change "{\"php_version\":\"8.0\",\"expected_revision\":$revision}")"
  echo "  change to 8.0: $code $(json "$WORK/answer.json" "d['detail']")"
  check "the site cannot change to PHP 8.0, which is not installed: 409, and it keeps 7.4" bash -c "[ '$code' = 409 ] && grep -q 'PHP 8.0 is not installed on this server, so the site kept PHP 7.4' $WORK/answer.json && grep -q lsphp74/bin/lsphp $LSWS/conf/vhosts/sifruno-u${OLD74_ACCOUNT:0:31}/vhconf.conf"
  call POST /api/v1/websites/php-versions "$(body install '{"version":"8.4"}')"
  echo "  install 8.4: $code $(head -c 300 "$WORK/answer.json")"
  check "an admin installs PHP 8.4 on the Settings route (200), which says what is installed now" test "$code" = 200 -a "$(json "$WORK/answer.json" "(d['version'], d['installed'], d['installable'])")" = "('8.4', ['7.4', '8.1', '8.3', '8.4'], ['8.0', '8.2'])"
  check "the broker journaled it with the Settings page's reason" test "$(journal 8.4)" = "[('intended', \"PHP version installed on a website's Settings page\"), ('succeeded', \"PHP version installed on a website's Settings page\")]"
  # shellcheck disable=SC2046 # one package name per word
  check "lsphp84 and its fixed package set are installed" rpm -q $(lsphp_set 84)

  echo
  echo "## 10. A version off the list is refused, and nothing is installed or journaled"
  rows="$(journal 8.5)$(journal 5.6)"
  call POST /api/v1/websites/php-versions "$(body install '{"version":"8.5"}')"
  echo "  8.5: $code $(json "$WORK/answer.json" "d['detail']")"
  check "the panel refuses PHP 8.5, which LiteSpeed's repository has but the list does not (422)" test "$code" = 422
  call POST /api/v1/websites/php-versions "$(body install '{"version":"5.6"}')"
  check "and PHP 5.6 (422)" test "$code" = 422
  call POST /api/v1/websites/php-versions "$(body install '{"version":"7.4"}')"
  echo "  7.4 again: $code $(json "$WORK/answer.json" "d['detail']")"
  check "PHP 7.4, installed already, is not installed again (409)" test "$code" = 409
  printf '%s' '{"input":{"version":"8.5","reason":"proof: off the list"},"actor":"proof"}' > "$WORK/broker-85.json"
  broker_answer="$(runuser -u sifpanel -- curl -s -w ' HTTP %{http_code}' --unix-socket "$SOCKET" -X POST -H 'Content-Type: application/json' --data-binary @- http://unix/v1/php/install < "$WORK/broker-85.json" | tr -d '\n')"
  echo "  the broker itself, asked for 8.5: $broker_answer"
  check "the broker itself refuses 8.5 as invalid before anything runs" grep -qE '^\{"error":"invalid"\}.* HTTP 4[0-9][0-9]$' <<< "$broker_answer"
  check "no lsphp85 or lsphp56 is installed, and the journal holds no row for either" bash -c "! rpm -q lsphp85 && ! rpm -q lsphp56 && [ '$(journal 8.5)$(journal 5.6)' = '$rows' ] && [ '$rows' = '[][]' ]"
  reconnect old82
  call POST /api/v1/websites/migrations "$(body start "{\"source\":\"$SRC\",\"username\":\"old82$RUNID\",\"php\":\"newest\"}")"
  check "a move started with php other than install or nearest is refused (422) and makes nothing" test "$code" = 422 -a ! -e "/home/old82$RUNID"
}

if [ "$MODE" = php ]; then
  php_proof
  echo
  if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
  exit "$fails"
fi

echo
echo "## 4. Move $SHOP_DOMAIN"
run_job() { # run_job USER: starts the move and waits for its end; JOB and $WORK/job.json
  call POST /api/v1/websites/migrations "$(body start "{\"source\":\"$SRC\",\"username\":\"$1\"}")"
  JOB="$(json "$WORK/answer.json" "d['job']['id']")"
  [ "$code" = 202 ] || echo "  start answered $code: $(head -c 400 "$WORK/answer.json")"
  for _ in $(seq 1 450); do
    call GET "/api/v1/websites/jobs/$JOB"
    cp "$WORK/answer.json" "$WORK/job.json"
    state="$(json "$WORK/job.json" "d['job']['state']")"
    [ "$state" != running ] && break
    sleep 2
  done
  echo "  job $JOB: $state"
  python3 -c "import json,sys; [print('    %-8s %-8s %s' % (s['name'], s['state'], s['message'][:150])) for s in json.load(open(sys.argv[1]))['job']['steps']]" "$WORK/job.json"
  # Each move's job, for section 8b.
  echo "$JOB" >> "$WORK/move-jobs.txt"
}
sample_start
run_job "$SHOP"
# The comparison runs after the copy; wait for it too.
for _ in $(seq 1 120); do
  [ "$(json "$WORK/job.json" "(d['job']['migration'].get('verify') or {}).get('running')")" = False ] && break
  sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
done
sample_stop
m() { json "$WORK/job.json" "d['job']['migration']$1"; }
check "the move succeeded" test "$state" = succeeded
check "the tier is Native (rewrite rules kept; the <Files> rules, Akismet's access rules, redirects and error page converted)" test "$(m "['tier']")" = native
echo "  notes:"
json "$WORK/job.json" "'\n'.join('    ' + n for n in d['job']['migration']['notes'])"
check "the notes are what the copy does not do as the old site: WP Rocket's SetEnvIf and two CORS headers, the X-Robots-Tag header, and the .user.ini's auto_prepend_file" test "$(json "$WORK/job.json" "len(d['job']['migration']['notes']) == 5 and sum('CORS header' in n for n in d['job']['migration']['notes']) == 2 and sum('X-Robots-Tag' in n for n in d['job']['migration']['notes']) == 1")" = True
check "a note names .user.ini line 13 (auto_prepend_file): Wordfence's firewall file does not run on the copy" test "$(json "$WORK/job.json" "sum(n.startswith('Check before cutover: .user.ini line 13 (auto_prepend_file):') and 'Wordfence' in n and 'firewall' in n for n in d['job']['migration']['notes'])")" = 1
echo "  converted: $(m "['converted']")"
check "the job names the root .htaccess's closed names, Akismet's folder, the two redirects, the error page and nine PHP settings as converted" test "$(json "$WORK/job.json" "[(x['file'], x['path']) for x in d['job']['migration']['converted']]")" = "[('.htaccess', '/'), ('wp-content/plugins/akismet/.htaccess', '/wp-content/plugins/akismet/'), ('.htaccess', '/old-page'), ('.htaccess', '^/archive/([0-9]+)/?\$'), ('.htaccess', '/403.html'), ('.htaccess', 'display_errors'), ('.htaccess', 'max_execution_time'), ('.htaccess', 'max_input_time'), ('.htaccess', 'max_input_vars'), ('.htaccess', 'memory_limit'), ('.htaccess', 'post_max_size'), ('.htaccess', 'session.gc_maxlifetime'), ('.htaccess', 'upload_max_filesize'), ('.htaccess', 'zlib.output_compression')]"
check "the account has the same name and /home/$SHOP/public_html" test "$(stat -c %U "/home/$SHOP/public_html" 2>/dev/null)" = "$SHOP"
src_ht="$(in_ctr "sha256sum /home/$SHOP/public_html/.htaccess" | cut -d' ' -f1)"
check "the copy's .htaccess is the old site's, byte for byte" test -n "$src_ht" -a "$src_ht" = "$(sha256sum "/home/$SHOP/public_html/.htaccess" 2>/dev/null | cut -d' ' -f1)"
if [ -x "$BIN/panelctl" ]; then
  echo "  panelctl htaccess scan --details of the copy's public_html (as the panel decides the move):"
  "$BIN/panelctl" htaccess scan --root "/home/$SHOP/public_html" --layout single --details 2>&1 | sed -n '/^site /,$p' | sed 's/^/    /'
fi
src_sum="$(in_ctr "sha256sum /home/$SHOP/public_html/wp-config.php" | cut -d' ' -f1)"
dst_sum="$(sha256sum "/home/$SHOP/public_html/wp-config.php" 2>/dev/null | cut -d' ' -f1)"
check "wp-config.php arrived unchanged (same sha256) and is the site user's" test -n "$src_sum" -a "$src_sum" = "$dst_sum" -a "$(stat -c %U "/home/$SHOP/public_html/wp-config.php" 2>/dev/null)" = "$SHOP"
check "mail, .ssh and logs folders of the old home were left out" test ! -e "/home/$SHOP/mail" -a ! -e "/home/$SHOP/.ssh"
src_hash="$(in_ctr "mysql -N -e \"SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'\"")"
dst_hash="$(mysql --protocol=socket -uroot -N -e "SELECT authentication_string FROM mysql.user WHERE User='${SHOP}_wpu' AND Host='localhost'" 2>/dev/null)"
check "the database user ${SHOP}_wpu has the same password hash as on the old server" test -n "$src_hash" -a "$src_hash" = "$dst_hash"
src_posts="$(in_ctr "mysql -N -e 'SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts'")"
dst_posts="$(mysql --protocol=socket -uroot -N -e "SELECT COUNT(*) FROM ${SHOP}_wp.wp_posts" 2>/dev/null)"
check "the database ${SHOP}_wp has the same rows (wp_posts $src_posts = $dst_posts)" test -n "$src_posts" -a "$src_posts" = "$dst_posts"
check "the site's own user signs in to its database with the old password (wp-config unchanged)" bash -c "mysql --protocol=socket -u${SHOP}_wpu -p\"\$(cat $WORK/shop.pw)\" -N -e 'SELECT 1' ${SHOP}_wp 2>/dev/null | grep -qx 1"
account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
vhconf="$LSWS/conf/vhosts/sifruno-u${account:0:31}/vhconf.conf"
check "the copy runs PHP ${PHPXY:0:1}.${PHPXY:1} (lsphp$PHPXY), the old site's version" grep -q "lsphp$PHPXY/bin/lsphp" "$vhconf"
check "the vhost has Akismet's folder as a regex context closed to all" grep -q '^context exp:(?s)^/wp-content/plugins/akismet/(?!' "$vhconf"
echo "  the vhost's phpIniOverride:"
sed -n '/^phpIniOverride/,/^}/p' "$vhconf" | sed 's/^/    /'
check "the vhost carries the nine settings as php_value and php_flag lines (session.save_path, cPanel's own folder, left to this server)" \
  test "$(sed -n '/^phpIniOverride/,/^}/p' "$vhconf" | grep -c '^php_')" = 9 -a "$(sed -n '/^phpIniOverride/,/^}/p' "$vhconf" | grep -cE '^php_value memory_limit 512M$|^php_value upload_max_filesize 128M$|^php_flag display_errors off$')" = 3 -a "$(grep -c session.save_path "$vhconf")" = 0
new_ini="$(curl -s -H "Host: $SHOP_DOMAIN" http://127.0.0.1/sifruno-ini.php)"
echo "  copy: sifruno-ini.php says $new_ini"
check "each PHP setting reads back the same through PHP on both servers" \
  python3 -c "import json,sys; a=json.loads(sys.argv[1]); b=json.loads(sys.argv[2]); keys=[k for k in a if k not in ('sapi','waf')]; assert len(keys)==9 and all(a[k]==b[k] for k in keys), [(k,a[k],b.get(k)) for k in keys if a[k]!=b.get(k)]" "$old_ini" "$new_ini"
# shellcheck disable=SC2016 # PHP's own variables, for PHP
defaults="$(runuser -u "$SHOP" -- "$LSWS/lsphp$PHPXY/bin/php" -r 'foreach (["memory_limit","upload_max_filesize","post_max_size","max_input_vars","max_input_time","session.gc_maxlifetime"] as $k) echo $k, "=", ini_get($k), " ";' 2>/dev/null)"
echo "  this server's PHP defaults (lsphp$PHPXY php.ini): $defaults"
check "the copy's values are the old site's, not this server's defaults" python3 -c "import json,sys; b=json.loads(sys.argv[1]); d=dict(x.split('=',1) for x in sys.argv[2].split()); assert d and all(b[k]!=d[k] for k in d), d" "$new_ini" "$defaults"
check "the copy's PHP is LSPHP, and Wordfence's file ran on the old site but not on the copy, as the note says" python3 -c "import json,sys; a=json.loads(sys.argv[1]); b=json.loads(sys.argv[2]); assert b['sapi']=='litespeed' and a['waf'] is True and b['waf'] is False" "$old_ini" "$new_ini"
new() { status -H "Host: $1" "http://127.0.0.1$2" "${@:3}"; }
for path in /wp-content/plugins/akismet/ /wp-content/plugins/akismet/akismet.php /wp-content/plugins/akismet/readme.txt /wp-content/plugins/akismet/_inc/ /wp-content/plugins/akismet/akismet.php/akismet.css; do
  check "the copy answers 403 for $path, as the old site" test "$(new "$SHOP_DOMAIN" "$path")" = 403
done
for path in /wp-content/plugins/akismet/_inc/akismet.css /wp-content/plugins/akismet/_inc/akismet-frontend.js /wp-content/plugins/akismet/_inc/img/logo-a-2x.png; do
  check "the copy answers 200 for the allow-listed $path, as the old site ($(status "http://$SHOP_DOMAIN$path"))" test "$(new "$SHOP_DOMAIN" "$path")" = 200
done
echo "  probes: $(m "['probes']")"
check "verify checked Akismet's closed folder and its open files, all passing" test "$(m "['verify']['probes_fail']")" = 0 -a "$(m "['verify']['probes_pass']")" -ge 2
# The plugin blocks on this server: the <Files> rules close the same names,
# a script's path info and the spellings OpenLiteSpeed cleans included.
check "the vhost closes the root .htaccess's names in a regex context ahead of Akismet's" bash -c "grep -n '^context exp:' $vhconf | head -1 | grep -q 'wp-config\[.\]php|xmlrpc\[.\]php'"
check "verify asked for the closed files on both servers and both answered 403" test "$(json "$WORK/job.json" "sorted(p['path'] for p in d['job']['migration']['probes'] if p['kind'] == 'deny' and p['path'] in ('/wp-config.php', '/xmlrpc.php', '/readme.html', '/.user.ini', '/.htaccess'))")" = "['/.htaccess', '/.user.ini', '/readme.html', '/wp-config.php', '/xmlrpc.php']"
for path in /wp-config.php /xmlrpc.php /xmlrpc.php/x /readme.html /readme.txt /.user.ini /.htaccess /wp-admin/wp-config.php //wp-config.php /./xmlrpc.php /%77p-config.php /x/../wp-config.php; do
  check "the copy answers 403 for $path (the old site: $(status --path-as-is "http://$SHOP_DOMAIN$path"))" test "$(new "$SHOP_DOMAIN" "$path" --path-as-is)" = 403
done
echo "  the copy answers $(new "$SHOP_DOMAIN" /WP-CONFIG.PHP) for /WP-CONFIG.PHP (the old site $(status "http://$SHOP_DOMAIN/WP-CONFIG.PHP"))"
check "the copy answers its 403 with the ErrorDocument page, as the old site" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/wp-config.php | grep -q sifruno-error-page-403"
check "the copy serves the post at its pretty address: WordPress's rewrite block still runs after WP Rocket's" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/moved-with-sifruno/ | grep -q 'Moved with Sifruno'"
new_redirect="$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' --resolve "$SHOP_DOMAIN:80:127.0.0.1" "http://$SHOP_DOMAIN/old-page/sub?x=1")"
new_match="$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' --resolve "$SHOP_DOMAIN:80:127.0.0.1" "http://$SHOP_DOMAIN/archive/2026/")"
echo "  copy: /old-page/sub?x=1 -> $new_redirect; /archive/2026/ -> $new_match"
echo "  copy's Location header for /old-page/sub?x=1: $(curl -s -o /dev/null -D - --resolve "$SHOP_DOMAIN:80:127.0.0.1" "http://$SHOP_DOMAIN/old-page/sub?x=1" | tr -d '\r' | grep -i '^location:')"
check "the copy's Redirect answers 301 to the same address as the old site" test "$new_redirect" = "$old_redirect"
check "the copy's RedirectMatch answers 302 to the same address as the old site" test "$new_match" = "$old_match"
new_cors="$(curl -s -o /dev/null -D - -H "Host: $SHOP_DOMAIN" "http://127.0.0.1/wp-content/uploads/fonts/proof.woff2" | tr -d '\r' | grep -i '^access-control-allow-origin:')"
echo "  copy: fonts/proof.woff2 sends '${new_cors:-no CORS header}'"
check "the copy does not send the CORS header, and the job's notes say so for a person to accept" bash -c "[ -z '$new_cors' ] && python3 -c \"import json,sys; n=json.load(open('$WORK/job.json'))['job']['migration']['notes']; sys.exit(0 if any('Access-Control-Allow-Origin' in x and 'CORS header' in x for x in n) else 1)\""
check "the copy answers 403 for the backup index.php.bak, and its source is not sent" bash -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/index.php.bak)\" = 403 ] && ! curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/index.php.bak | grep -q wp-blog-header"
token="proofToken$RUNID"
install -d -m 0755 /var/lib/sifruno-acme && echo "$token.challenge" > "/var/lib/sifruno-acme/$token" && chmod 0644 "/var/lib/sifruno-acme/$token"
check "the certificate challenge path is still served (200) beside the root's closed names" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/.well-known/acme-challenge/$token | grep -qx '$token.challenge'"
rm -f "/var/lib/sifruno-acme/$token"
# D-0001: the stand-in's Apache read this site through the group alone
# (0640 files, 0750 folders, group apache). The copy keeps those modes with
# the site's own group, and this server's web server reads them through one
# ACL entry each; the home and public_html keep GrantWebAccess's own.
css="/home/$SHOP/public_html/wp-content/plugins/akismet/_inc/akismet.css"
check "a moved 0640 file of group apache keeps its mode, has the site's group, and ${ols_user:-nobody} reads it through its ACL" bash -c "[ \"\$(stat -c '%a %G' $css)\" = '640 $SHOP' ] && getfacl -p $css 2>/dev/null | grep -qx 'user:${ols_user:-nobody}:r--' && getfacl -p $css 2>/dev/null | grep -qx 'mask::r--'"
check "a moved 0750 folder of group apache keeps its mode, and ${ols_user:-nobody} reads and enters it through its ACL" bash -c "[ \"\$(stat -c '%a' /home/$SHOP/public_html/wp-content)\" = 750 ] && getfacl -p /home/$SHOP/public_html/wp-content 2>/dev/null | grep -qx 'user:${ols_user:-nobody}:r-x'"
check "the home and public_html keep the web server's own ACL entries (--x, r-x)" bash -c "getfacl -p /home/$SHOP 2>/dev/null | grep -qx 'user:${ols_user:-nobody}:--x' && getfacl -p /home/$SHOP/public_html 2>/dev/null | grep -qx 'user:${ols_user:-nobody}:r-x'"
# D-0002: below the closed Akismet folder verify also asks for its first
# subfolder, expecting 403.
check "verify probed Akismet's _inc/ subfolder as closed (403)" test "$(json "$WORK/job.json" "[p['kind'] for p in d['job']['migration']['probes'] if p['path'] == '/wp-content/plugins/akismet/_inc/']")" = "['deny']"
check "the scheduled job arrived in the site user's crontab" grep -q "wp-cron.php" "/var/spool/cron/$SHOP"
page="$(curl -s -H "Host: $SHOP_DOMAIN" http://127.0.0.1/)"
check "the preview (this server, the site's Host header) serves the site's title" grep -q "$TITLE" <<<"$page"
check "the preview serves the moved post" bash -c "curl -s -H 'Host: $SHOP_DOMAIN' 'http://127.0.0.1/?s=Moved' | grep -q 'Moved with Sifruno'"
# cPanel's handler block maps .phtml to PHP; only .php runs here, so the
# copy refuses a .phtml file rather than send its source.
check "the copy answers 403 for info.phtml, and its source is not sent" bash -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/info.phtml)\" = 403 ] && ! curl -s -H 'Host: $SHOP_DOMAIN' http://127.0.0.1/info.phtml | grep -q sifruno-phtml-source"
echo "  verify: $(m "['verify']['verdict']")"
echo "  pages $(m "['verify']['pages_compared']") compared, $(m "['verify']['pages_pass']") pass, $(m "['verify']['pages_fail']") fail; notes: $(m "['notes']")"
check "verify ran and found no difference (cutover allowed by verify)" test "$(m "['verify']['cutover_allowed']")" = True
gate="$(m "['gate']")"
check "with verify green but notes to check (the .user.ini's among them), the cutover gate stays closed until a person accepts them (gate: $gate)" test "$gate" = closed
if [ "$gate" = closed ]; then
  # Only notes (such as a PHP version this server maps) close it; the
  # proof accepts them on purpose, as an admin would, with a reason.
  call POST "/api/v1/websites/migrations/$JOB/accept" "$(body accept '{"reason":"Proof run: the notes were read and accepted"}')"
  cp "$WORK/answer.json" "$WORK/job.json"; gate="$(m "['gate']")"
  check "the accepted red lines are in the activity log with the reason" bash -c "python3 -c \"import json; a=json.load(open('$WORK/job.json'))['job']['migration']['activity']; assert any('Proof run' in x['what'] for x in a)\""
fi
check "the cutover gate is open (gate: $gate)" test "$gate" = open -o "$gate" = accepted
call POST "/api/v1/websites/migrations/$JOB/ready" "$(body ready '{}')"
cp "$WORK/answer.json" "$WORK/job.json"
echo "  DNS records: $(m "['dns']")"
check "marked ready, the panel names A records for the domain and www at $VMIP" test "$(m "['dns'][0]['value']")" = "$VMIP" -a "$(m "['gate']")" = ready
check "the migration key is gone from the old server's authorized_keys" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"
check "and from this server" test ! -e "$STATE/migrate/$SRC"
check "the job says the key is gone, as the old server showed in the sign-in that removed it" bash -c "[ \"\$1\" = True ] && grep -q 'authorized_keys there no longer holds it' <<< \"\$2\"" _ "$(m "['key_removed']")" "$(json "$WORK/job.json" "d['job']['steps'][-1]['message']")"
check "no password or hash was in any process's arguments during the move" bash -c "! grep -qF -e \"$(cat "$WORK/shop.pw")\" -e '$src_hash' $WORK/ps-samples.txt"
check "the job record holds no password or hash" bash -c "! grep -qF -e \"$(cat "$WORK/shop.pw")\" -e '$src_hash' $DIR/state/wizard/jobs.json"
old_zone "$account"
check "the panel keeps the old DNS zone with the website, as whmapi1 gave it" same_zone "$SHOP_DOMAIN"
check "the source step says so" bash -c "grep -qF \"The old DNS zone's records are kept too\" <<< \"\$1\"" _ "$(json "$WORK/job.json" "d['job']['steps'][0]['message']")"
check "the kept zone is the panel's own 0600 file, apart from the job records" bash -c "[ \"\$(stat -c '%U %a' $DIR/state/wizard/zones/$JOB.zone)\" = 'sifpanel 600' ] && ! grep -qF 'Cpanel::ZoneFile' $DIR/state/wizard/jobs.json"
check "the panel lists the moved site under Websites" bash -c "curl -s -b $JAR $API/api/v1/websites/sites | grep -q '\"domain\":\"$SHOP_DOMAIN\"'"

echo
echo "## 5. $STAFF_DOMAIN: a password folder, a closed folder and two address lists move, converted"
connect staff; pin staff >/dev/null 2>&1; install_key staff
run_job "$STAFF"
for _ in $(seq 1 120); do
  [ "$(json "$WORK/job.json" "(d['job']['migration'].get('verify') or {}).get('running')")" = False ] && break
  sleep 2; call GET "/api/v1/websites/jobs/$JOB"; cp "$WORK/answer.json" "$WORK/job.json"
done
echo "  converted: $(m "['converted']")"
check "the move succeeded (Native: four folders converted, the root rewrite rules kept)" test "$state" = succeeded -a "$(m "['tier']")" = native
check "the job names the four converted .htaccess files" test "$(json "$WORK/job.json" "len(d['job']['migration']['converted'])")" = 4
staff_account="$(json "$WORK/job.json" "d['job']['result']['account_id']")"
staff_site="u${staff_account:0:31}"
staff_vhconf="$LSWS/conf/vhosts/sifruno-$staff_site/vhconf.conf"
# A realm's file is numbered by its folder's place among the site's
# protected folders: /private/ is the fourth here.
realm="$(sed -n "s|^ *location  *\(/var/lib/sifruno-realms/$staff_site/realm[0-9]*\.htpasswd\)\$|\1|p" "$staff_vhconf" 2>/dev/null | head -1)"
realm="${realm:-/var/lib/sifruno-realms/$staff_site/none}"
check "the vhost has a realm whose user file is outside the home" grep -q "location  *$realm\$" "$staff_vhconf"
check "the realm file is root's, 0640, readable by the web server user ($ols_user) through its ACL" bash -c "[ \"\$(stat -c '%U:%G %a' $realm)\" = 'root:root 640' ] && getfacl -p $realm 2>/dev/null | grep -qx 'user:${ols_user:-nobody}:r--' && getfacl -p $realm 2>/dev/null | grep -qx 'group::---'"
check "the realm file holds the old user and hash, comments left out" bash -c "[ \"\$(cut -d: -f1 $realm)\" = staff ] && grep -q '^staff:\\\$apr1\\\$' $realm && ! grep -q '#' $realm"
check "the realm's folder is root's, 0750" test "$(stat -c '%U %a' "$(dirname "$realm")")" = "root 750"
check "the copy answers 401 for /private/ without the password" test "$(new "$STAFF_DOMAIN" /private/)" = 401
check "the copy answers 401 for /private/sub/ without the password" test "$(new "$STAFF_DOMAIN" /private/sub/)" = 401
check "the copy answers 401 for /private/ with a wrong password" test "$(new "$STAFF_DOMAIN" /private/ -u staff:wrong-password)" = 401
check "the copy answers 200 for /private/ with the password, and serves the page" bash -c "curl -s -u 'staff:$HT_PW' -H 'Host: $STAFF_DOMAIN' http://127.0.0.1/private/ | grep -qx Payroll"
check "the copy answers 200 for /private/sub/ with the password" test "$(new "$STAFF_DOMAIN" /private/sub/ -u "staff:$HT_PW")" = 200
check "the copy runs PHP in the password folder with the password" bash -c "curl -s -u 'staff:$HT_PW' -H 'Host: $STAFF_DOMAIN' http://127.0.0.1/private/report.php | grep -qx 'Payroll from PHP'"
check "the copy answers 403 for /backups/, /backups/backup.sql and /backups/notes.txt" test "$(new "$STAFF_DOMAIN" /backups/)" = 403 -a "$(new "$STAFF_DOMAIN" /backups/backup.sql)" = 403 -a "$(new "$STAFF_DOMAIN" /backups/notes.txt)" = 403
# Other spellings of the same paths answer exactly as the folder does. A
# folder named without its slash gets OpenLiteSpeed's redirect to the
# slash form first (which then answers 401 or 403); a name in another case
# is another, missing, path on this filesystem, as on the old server.
spelled() { # spelled PATH WANT
  local got
  got="$(status --path-as-is -H "Host: $STAFF_DOMAIN" "http://127.0.0.1$1")"
  check "the copy answers $2 for $1 without the password (got $got)" test "$got" = "$2"
}
for path in //private/index.html /./private/index.html /x/../private/index.html /%70rivate/index.html /private%2Findex.html \
  /%2e/private/index.html /private/%2e%2e/private/index.html /private/index.html/ /private/sub/ /private//index.html; do
  spelled "$path" 401
done
# notes.txt, not backup.sql: every site refuses a .sql name anyway, and
# these spellings are for the folder's own context.
for path in //backups/notes.txt /%62ackups/notes.txt /backups/./notes.txt /backups/%2e/notes.txt /backups/notes.txt/ /backups//notes.txt; do
  spelled "$path" 403
done
spelled /private 301
check "and that redirect names /private/" bash -c "curl -s -o /dev/null -w '%{redirect_url}' -H 'Host: $STAFF_DOMAIN' http://127.0.0.1/private | grep -q '/private/\$'"
spelled /backups 301
spelled /PRIVATE/index.html 404
spelled /Backups/notes.txt 404
# A rewrite from the root .htaccess into a closed folder is checked again
# in that folder's context.
check "the copy answers 401 for /pub/index.html, rewritten into /private/" test "$(new "$STAFF_DOMAIN" /pub/index.html)" = 401
check "the copy does not show /private/ content through /pub/" bash -c "! curl -s -H 'Host: $STAFF_DOMAIN' http://127.0.0.1/pub/index.html | grep -q Payroll"
check "the copy answers 200 for /pub/index.html with the password" test "$(new "$STAFF_DOMAIN" /pub/index.html -u "staff:$HT_PW")" = 200
check "the copy answers 403 for /old-backups/backup.sql, rewritten into /backups/" test "$(new "$STAFF_DOMAIN" /old-backups/backup.sql)" = 403
# Address lists, asked from two loopback addresses (curl --interface).
from() { status --interface "$1" -H "Host: $STAFF_DOMAIN" "http://127.0.0.1$2"; }
check "the copy opens /office/ to 127.0.0.2, its one allowed address (200)" test "$(from 127.0.0.2 /office/)" = 200
check "the copy closes /office/ to 127.0.0.1 (403)" test "$(from 127.0.0.1 /office/)" = 403
check "the copy closes /lobby/ to 127.0.0.2, its one denied address (403)" test "$(from 127.0.0.2 /lobby/)" = 403
check "the copy opens /lobby/ to 127.0.0.1 (200)" test "$(from 127.0.0.1 /lobby/)" = 200
check "the vhost lists the address without a prefix length (OpenLiteSpeed refuses /32)" grep -q '^ *allow  *127\.0\.0\.2$' "$staff_vhconf"
# IPv4 clients reach OpenLiteSpeed as IPv4 addresses, never as ::ffff:
# forms an IPv4 list would miss: port 80 has no IPv6 listener.
ss -Hltn 'sport = :80' > "$WORK/listen80.txt" 2>/dev/null
echo "  port 80 listeners: $(paste -sd ' ' "$WORK/listen80.txt" | tr -s ' ')"
check "port 80 listens on IPv4 only (0.0.0.0:80, no [::]:80 or *:80)" bash -c "grep -q '0\.0\.0\.0:80 ' $WORK/listen80.txt && ! grep -Eq '\[::\]:80 |[[:space:]]\*:80 ' $WORK/listen80.txt"
check "a request over IPv6 to port 80 is not answered" bash -c "! curl -s -o /dev/null -g --max-time 5 -H 'Host: $STAFF_DOMAIN' 'http://[::1]/lobby/'"
check "the site's own page is open (200)" test "$(new "$STAFF_DOMAIN" /)" = 200
echo "  probes: $(m "['probes']"); verify: $(m "['verify']['verdict']")"
check "verify probed /private/ (401) and /backups/ (403)" test "$(json "$WORK/job.json" "sorted((p['path'], p['kind']) for p in d['job']['migration']['probes'] if p['path'] in ('/private/', '/backups/'))")" = "[('/backups/', 'deny'), ('/private/', 'auth')]"
# D-0002: verify also asks for the password folder's first subfolder
# (401), and checks each address-list folder against the status its rule
# gives each side's client address: the stand-in's view of this server,
# which its sshd reported to the plan, and the copy's 127.0.0.1.
seen="$(m ".get('client_address')")"
apache_saw="$(in_ctr "awk '/Sifruno-MigrationVerify/ {ip=\$1} END {print ip}' /var/log/httpd/access_log")"
check "the job keeps the address the old server's sshd saw this server come from ($seen), the one its Apache saw verify come from ($apache_saw)" test -n "$seen" -a "$seen" = "$apache_saw"
check "verify probed /private/sub/ (auth) and /lobby/ and /office/ by their address lists" test "$(json "$WORK/job.json" "sorted((p['path'], p['kind'], p.get('hosts')) for p in d['job']['migration']['probes'] if p['path'] in ('/private/sub/', '/lobby/', '/office/'))")" = "[('/lobby/', 'hosts', 'except'), ('/office/', 'hosts', 'only'), ('/private/sub/', 'auth', None)]"
echo "  verify problems: $(m "['verify'].get('problems')")"
sub_ok="$([ "$(new "$STAFF_DOMAIN" /private/sub/)" = 401 ] && echo yes || echo no)"
lobby_ok="$([ "$(from 127.0.0.1 /lobby/)" = 200 ] && echo yes || echo no)"
office_ok="$([ "$(from 127.0.0.1 /office/)" = 403 ] && echo yes || echo no)"
check "verify allows cutover only if the copy answers /private/sub/ 401, /lobby/ 200 and /office/ 403 to 127.0.0.1 (copy: $sub_ok $lobby_ok $office_ok)" bash -c "[ '$sub_ok $lobby_ok $office_ok' = 'yes yes yes' ] || [ '$(m "['verify']['cutover_allowed']")' = False ]"
check "a folder the copy answers against its address list is named in verify's plain problems" bash -c "[ '$lobby_ok' = yes ] || grep -qF '/lobby/' <<<\"\$1\"" _ "$(m "['verify'].get('problems')")"
check "with the copy right, verify passes all five folder checks" bash -c "[ '$sub_ok $lobby_ok $office_ok' != 'yes yes yes' ] || [ '$(m "['verify']['probes_pass']") $(m "['verify']['probes_fail']")' = '5 0' ]"
check "the key is removed after the move" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"
# The password folder came with the website and stays, whatever happens to
# its .htaccess here. A file name that an .htaccess below it closes later is
# closed to everyone, also to people who know the folder's password.
staff_private="/home/$STAFF/public_html/private"
runuser -u "$STAFF" -- bash -c "umask 022; echo Salaries > '$staff_private/sub/salaries.txt' && rm -f '$staff_private/.htaccess'"
check "the password opens a new file in /private/sub/ (200)" test "$(new "$STAFF_DOMAIN" /private/sub/salaries.txt -u "staff:$HT_PW")" = 200
runuser -u "$STAFF" -- bash -c "umask 022; printf '<Files \"salaries.txt\">\nRequire all denied\n</Files>\n' > '$staff_private/sub/.htaccess'"
# The panel helper reads a changed .htaccess by itself (htaccess-reload).
for _ in $(seq 1 90); do
  [ "$(new "$STAFF_DOMAIN" /private/sub/salaries.txt -u "staff:$HT_PW")" = 403 ] && break
  sleep 2
done
check "its .htaccess closes that name later, with the password too (403)" test "$(new "$STAFF_DOMAIN" /private/sub/salaries.txt -u "staff:$HT_PW")" = 403 -a "$(new "$STAFF_DOMAIN" /private/sub/salaries.txt)" = 403
check "the rest of /private/ still asks for its password (401 and 200)" test "$(new "$STAFF_DOMAIN" /private/)" = 401 -a "$(new "$STAFF_DOMAIN" /private/sub/)" = 401 -a "$(new "$STAFF_DOMAIN" /private/sub/ -u "staff:$HT_PW")" = 200

echo
echo "## 5b. $ODD_DOMAIN: a directive the converter does not know is refused"
connect odd; pin odd >/dev/null 2>&1; install_key odd
run_job "$ODD"
echo "  why: $(json "$WORK/job.json" "d['job']['error']['why']")"
echo "  next: $(json "$WORK/job.json" "d['job']['error']['next']")"
echo "  technical: $(json "$WORK/job.json" "d['job']['error'].get('technical','')")"
check "the move stops at the old server's site, before anything is created" test "$state" = failed -a "$(json "$WORK/job.json" "d['job']['error']['step']")" = source
check "the reason names the directives this panel does not know" grep -q 'directives this panel does not know' "$WORK/job.json"
check "Technical details names the file, line and directive (tools/.htaccess line 2 (SifrunoProofUnknown On))" grep -qF 'tools/.htaccess line 2 (SifrunoProofUnknown On): a directive this panel does not know' <<<"$(json "$WORK/job.json" "d['job']['error'].get('technical','')")"
check "the next step names that line to remove or change on the old server" grep -qF 'remove or change tools/.htaccess line 2 (SifrunoProofUnknown On)' <<<"$(json "$WORK/job.json" "d['job']['error']['next']")"
check "the reason does not claim a protected folder would open: the unknown line is the cause" bash -c "! grep -q 'open to everyone' <<<\"\$1\"" _ "$(json "$WORK/job.json" "d['job']['error']['why']")"
check "no account $ODD was created" bash -c "! getent passwd $ODD"
check "the key is removed after the refusal too" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"
check "no staging folder or migration folder is left" bash -c "[ -z \"\$(ls -A /var/lib/sifruno-restore 2>/dev/null)\" ] && [ ! -e $STATE/migrate/$SRC ]"

echo
echo "## 5c. $ODD_DOMAIN again: Wordfence's mod_php block, whose php_value auto_prepend_file is refused"
# Wordfence 9's .htaccess for mod_php: its loader through php_value, and
# the <Files ".user.ini"> rule. The stand-in's Apache has no mod_php, so the
# old site serves as before; the folder rule of 5b stays, without the
# unknown line.
{
  echo '# Wordfence WAF'
  for module in mod_php7.c mod_php.c; do
    printf '<IfModule %s>\n\tphp_value auto_prepend_file '"'"'/home/%s/public_html/wordfence-waf.php'"'"'\n</IfModule>\n' "$module" "$ODD"
  done
  printf '<Files ".user.ini">\n<IfModule mod_authz_core.c>\n\tRequire all denied\n</IfModule>\n<IfModule !mod_authz_core.c>\n\tOrder deny,allow\n\tDeny from all\n</IfModule>\n</Files>\n# END Wordfence WAF\n'
} > "$WORK/odd.htaccess"
podman cp "$WORK/odd.htaccess" "$CTR:/home/$ODD/public_html/.htaccess"
in_ctr "printf 'Deny from all\n' > /home/$ODD/public_html/tools/.htaccess; chown $ODD:apache /home/$ODD/public_html/.htaccess /home/$ODD/public_html/tools/.htaccess; chmod 0644 /home/$ODD/public_html/.htaccess"
check "the old odd site still serves its page with Wordfence's block (200)" test "$(status "http://$ODD_DOMAIN/")" = 200
connect odd; pin odd >/dev/null 2>&1; install_key odd
run_job "$ODD"
echo "  why: $(json "$WORK/job.json" "d['job']['error']['why']")"
echo "  next: $(json "$WORK/job.json" "d['job']['error']['next']")"
echo "  technical: $(json "$WORK/job.json" "d['job']['error'].get('technical','')")"
check "the move stops at the old server's site, before anything is created" test "$state" = failed -a "$(json "$WORK/job.json" "d['job']['error']['step']")" = source
check "Technical details names the line and why: .htaccess line 3 (php_value auto_prepend_file), a file PHP runs before every script, often a firewall" grep -qF '.htaccess line 3 (php_value auto_prepend_file): auto_prepend_file names a file PHP runs before every script, often a security plugin' <<<"$(json "$WORK/job.json" "d['job']['error'].get('technical','')")"
check "the next step names that line to remove or change on the old server" grep -qF 'remove or change .htaccess line 3 (php_value auto_prepend_file)' <<<"$(json "$WORK/job.json" "d['job']['error']['next']")"
check "the reason does not claim a protected folder would open: the PHP line is the cause, and Wordfence's <Files> rule converts" bash -c "! grep -q 'open to everyone' <<<\"\$1\"" _ "$(json "$WORK/job.json" "d['job']['error']['why']")"
check "no account $ODD was created" bash -c "! getent passwd $ODD"
check "the key is removed after the refusal too" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"

echo
echo "## 6. $TRIG_DOMAIN: a database with a trigger fails the copy, which is undone"
connect trig; pin trig >/dev/null 2>&1; install_key trig
run_job "$TRIG"
echo "  why: $(json "$WORK/job.json" "d['job']['error']['why']")"
check "the move fails at the database step" test "$state" = failed -a "$(json "$WORK/job.json" "d['job']['error']['step']")" = database
check "the account step is marked undone" test "$(json "$WORK/job.json" "[s['state'] for s in d['job']['steps'] if s['name']=='account'][0]")" = undone
check "the created account $TRIG is gone" bash -c "! getent passwd $TRIG && [ ! -e /home/$TRIG ]"
check "the created database and user are gone" test -z "$(mysql --protocol=socket -uroot -N -e "SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='${TRIG}_app' UNION SELECT 1 FROM mysql.user WHERE User='${TRIG}_appu'" 2>/dev/null)"
check "the key is removed after the failure too" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"

echo
echo "## 7. $RACE_DOMAIN: a folder swapped for a link to /root during the copy"
connect race; pin race >/dev/null 2>&1; install_key race
# The tenant swaps assets for a link to /root and back, as fast as it can,
# for the whole copy.
in_ctr "runuser -u $RACE -- bash -c 'cd /home/$RACE/public_html; while :; do mv assets assets.real 2>/dev/null; ln -sfn /root assets; rm -f assets; mv assets.real assets 2>/dev/null; done' >/dev/null 2>&1 &"
run_job "$RACE"
in_ctr "pkill -u $RACE -f 'while :'" >/dev/null 2>&1
echo "  ended $state; why: $(json "$WORK/job.json" "(d['job'].get('error') or {}).get('why', '')")"
# Safe ends, by when the swap lands: the real folder is copied; the
# account cannot read /root through the link; or the link itself is listed
# at the plan or copied, and the link rule refuses it (before, the check of
# the copied files refused a folder reached through it).
check "the move finished, or stopped on what the account may not read or on the link" bash -c "[ $state = succeeded ] || grep -qe 'cannot be read by the account itself' -e 'a folder reached through a link, which the check does not follow' -e 'public_html/assets leads to /root, outside the account' $WORK/job.json"
check "nothing of /root reached this server (homes, staging)" bash -c "! grep -rqsF '$ROOT_MARK' /home /var/lib/sifruno-restore"
check "the key is removed afterwards" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"

echo
echo "## 8. $HARD_DOMAIN: a hard link to a root-only file"
check "the stand-in tenant holds a hard link to a root-only file" in_ctr "[ \"\$(stat -c '%U %a %h' /home/$HARD/public_html/linked.txt)\" = 'root 600 2' ]"
connect hard; pin hard >/dev/null 2>&1; install_key hard
run_job "$HARD"
echo "  why: $(json "$WORK/job.json" "(d['job'].get('error') or {}).get('why', '')")"
check "the move stops on the file the account may not read" bash -c "[ $state = failed ] && grep -q 'cannot be read by the account itself' $WORK/job.json"
check "the root-only content is nowhere on this server" bash -c "! grep -rqsF '$ROOT_MARK' /home /var/lib/sifruno-restore"
check "the failed move removed the account $HARD" bash -c "! getent passwd $HARD"
check "the key is removed after the failure too" in_ctr "! grep -q 'sifruno-migration-$SRC' /root/.ssh/authorized_keys"

echo
echo "## 8b. Seven moves in a row with OpenSSH's penalties on"
# A job ends before its last step, the key's removal, has run; read each
# move's key step once it has.
while read -r job; do
  for _ in $(seq 1 60); do
    call GET "/api/v1/websites/jobs/$job"
    last="$(json "$WORK/answer.json" "d['job']['steps'][-1]['state'] + ' ' + d['job']['steps'][-1]['message']")"
    case "$last" in pending* | running*) sleep 2 ;; *) break ;; esac
  done
  echo "$last" >> "$WORK/key-steps.txt"
  echo "  job $job: key step $last"
done < "$WORK/move-jobs.txt"
moves="$(wc -l < "$WORK/key-steps.txt")"
proved="$(grep -c "^done The old server removed the move key: root's authorized_keys there no longer holds it\." "$WORK/key-steps.txt")"
echo "  key steps that report the key proved gone in the sign-in that removed it: $proved of $moves"
check "every move's key step, after a success or a failure, reports the key proved gone ($proved of $moves)" test "$moves" -ge 7 -a "$proved" = "$moves"
echo "  the stand-in's sshd accepted $(in_ctr "grep -c 'Accepted publickey for root' /var/log/sshd-proof.log") sign-ins from this server; its lines about penalties and dropped connections:"
in_ctr "grep -i -e penalt -e 'drop connection' /var/log/sshd-proof.log | tail -5" | sed 's/^/    /'
check "the stand-in's sshd dropped no connection from this server: no penalty was enforced" in_ctr "test -s /var/log/sshd-proof.log && ! grep -q 'drop connection' /var/log/sshd-proof.log"

echo
echo "## 9. API tokens cannot move websites"
call POST /api/v1/session/tokens "$(body tok '{"name":"Proof token","expires_in_days":1}')"
token="$(json "$WORK/answer.json" "d['token']")"
printf 'Authorization: Bearer %s\n' "$token" > "$WORK/token.hdr"
tcode="$(curl -s -o "$WORK/answer.json" -w '%{http_code}' -H @"$WORK/token.hdr" -H 'Content-Type: application/json' --data "@$WORK/open.json" "$API/api/v1/websites/migrations/sources")"
check "a token's request to open a source is refused (403 token_not_allowed)" bash -c "[ $tcode = 403 ] && grep -q token_not_allowed $WORK/answer.json"

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: every check passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
