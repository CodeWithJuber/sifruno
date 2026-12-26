#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh migrate-mail copies it in).
#   migrate-mail.guest.sh start DIR PORT   start the broker, the panel and the stand-in
#   migrate-mail.guest.sh fact NAME        user, domain, address or fingerprint of the stand-in
#   migrate-mail.guest.sh old-root         run the line on stdin as root on the stand-in
#   migrate-mail.guest.sh mail ID          the mailboxes brought for the website ID: who can
#                                          sign in and who cannot, and where no password or
#                                          hash may be; the password given to the locked
#                                          mailbox comes on stdin
#   migrate-mail.guest.sh disconnected ID  what is left of the connection ID to the old
#                                          server once the panel has disconnected
#   migrate-mail.guest.sh deleted ID       what is left once the website is deleted
#   migrate-mail.guest.sh finish           stop all of it and remove the stand-in
#
# THE OLD SERVER HERE IS A STAND-IN, NOT cPANEL, as in
# migrate-cpanel.guest.sh: a Podman container (AlmaLinux 9.6, pinned by
# digest) with sshd for root, Apache and cron, and two small scripts,
# whmapi1 and uapi, that print the JSON shapes of cPanel's public API
# documentation for the one account made here. cPanel documents the list of
# mailboxes (Email list_pops_with_disk) but not the file with their password
# hashes: ~/etc/DOMAIN/shadow has the form that people who run cPanel
# servers describe. The account has these mailboxes:
#   info     a password as cPanel's own generator makes them, SHA-512 crypt
#   sales    a password that is easy to guess, kept as MD5 crypt, as an old
#            account has it; one read message in its Maildir
#   former   suspended: "!!" before its hash, so nobody can sign in there
#   old      of a second domain of the account, which stays
# and the account's own mailbox, which cPanel calls Main Account.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
WORK=/root/migrate-mail
# docker.io/library/almalinux:9.6, linux/amd64, pushed 2025-11-17.
IMAGE=docker.io/library/almalinux@sha256:1d06c00a6025b4faf042d3827d9ea8dc6b7a75278cacc1c1399dcc7a89c07a01
CTR=sifruno-mail-standin
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
in_ctr() { podman exec "$CTR" bash -c "$1"; }
kept() { cat "$WORK/$1"; }
mail_host() { awk '{print $2}' /etc/sifruno/mail/setup 2>/dev/null; }
client() { python3 "$BIN/email.client.py" --host "$(mail_host)" "$@"; }
# refused WHAT COMMAND...: the mail server says no; no answer is no proof.
# shellcheck disable=SC2329 # called by the parts below
refused() {
  local what="$1" out status
  shift
  out="$("$@" 2>&1)"
  status=$?
  if [ "$status" -eq 1 ]; then pass "$what"; else fail "$what (exit $status: $(tail -1 <<<"$out"))"; fi
}

# standin DIR USER DOMAIN SECOND: writes what the stand-in answers, and the
# secrets it answers with, to DIR.
standin() {
  local dir="$1" user="$2" domain="$3" second="$4"
  head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > "$dir/info"
  printf 'summer2019' > "$dir/sales"
  openssl passwd -6 -stdin < "$dir/info" > "$dir/info.hash"
  openssl passwd -1 -stdin < "$dir/sales" > "$dir/sales.hash"
  head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > "$dir/former"
  { printf '!!'; openssl passwd -6 -stdin < "$dir/former"; } > "$dir/former.hash"
  { for name in info sales former; do printf '%s:%s:20812::::::\n' "$name" "$(cat "$dir/$name.hash")"; done; } > "$dir/shadow"
  printf '%s %s\n' "$user" "$domain" > "$dir/accounts"
  cat > "$dir/pops.json" <<JSON
{"apiversion":3,"func":"list_pops_with_disk","module":"Email","result":{"data":[
{"email":"Main Account","login":"Main Account","_diskused":"4096","_diskquota":0,"suspended_login":0,"suspended_incoming":0},
{"email":"info@$domain","login":"info@$domain","_diskused":"0","_diskquota":"1073741824","suspended_login":0,"suspended_incoming":0},
{"email":"sales@$domain","login":"sales@$domain","_diskused":"318","_diskquota":0,"suspended_login":0,"suspended_incoming":0},
{"email":"former@$domain","login":"former@$domain","_diskused":"0","_diskquota":"262144000","suspended_login":1,"suspended_incoming":0},
{"email":"old@$second","login":"old@$second","_diskused":"0","_diskquota":0,"suspended_login":0,"suspended_incoming":0}
],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}
JSON
  cat > "$dir/whmapi1" <<'STUB'
#!/bin/bash
# STAND-IN for cPanel's whmapi1 in the mailbox proof: not cPanel. It prints
# the JSON shapes cPanel's public API documentation gives, for the account
# in /etc/standin/accounts (user domain).
fn="$2"; arg="${3#*=}"
read -r u d < /etc/standin/accounts
ok() { printf '{"data":%s,"metadata":{"command":"%s","reason":"OK","result":1,"version":1}}\n' "$1" "$fn"; }
case "$fn" in
listaccts) ok "{\"acct\":[{\"user\":\"$u\",\"domain\":\"$d\",\"diskused\":\"1M\",\"disklimit\":\"unlimited\",\"suspended\":0,\"partition\":\"home\",\"plan\":\"default\"}]}" ;;
domainuserdata)
  [ "$arg" = "$d" ] || { printf '{"metadata":{"command":"%s","reason":"The stand-in has no domain %s","result":0,"version":1}}\n' "$fn" "$arg"; exit 0; }
  ok "{\"userdata\":{\"documentroot\":\"/home/$u/public_html\",\"servername\":\"$d\",\"serveralias\":\"www.$d\",\"user\":\"$u\",\"homedir\":\"/home/$u\",\"ip\":\"192.0.2.10\",\"port\":80}}" ;;
php_get_vhost_versions) ok "{\"versions\":[{\"account\":\"$u\",\"vhost\":\"$d\",\"version\":\"ea-php83\",\"documentroot\":\"/home/$u/public_html\",\"homedir\":\"/home/$u\",\"main_domain\":1,\"php_fpm\":1}]}" ;;
fetch_vhost_ssl_components) ok '{"components":[]}' ;;
*) printf '{"metadata":{"command":"%s","reason":"The stand-in has no %s","result":0,"version":1}}\n' "$fn" "$fn" ;;
esac
STUB
  cat > "$dir/uapi" <<'STUB'
#!/bin/bash
# STAND-IN for cPanel's uapi in the mailbox proof: not cPanel. It prints
# the JSON shapes cPanel's public API documentation gives: no database, and
# the mailboxes in /etc/standin/pops.json.
case "$3 $4" in
"Mysql list_databases" | "Mysql list_users") printf '{"apiversion":3,"func":"%s","module":"Mysql","result":{"data":[],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}\n' "$4" ;;
"Email list_pops_with_disk") cat /etc/standin/pops.json ;;
*) echo "stand-in uapi: $3 $4 is not part of the proof" >&2; exit 1 ;;
esac
STUB
  cat > "$dir/setup.sh" <<SETUP
set -e
useradd -m -d /home/$user $user
chmod 0711 /home/$user
install -d -o $user -g apache -m 0750 /home/$user/public_html
echo '<h1>Moved with its mailboxes</h1>' > /home/$user/public_html/index.html
install -d -o $user -g $user -m 0750 /home/$user/etc /home/$user/etc/$domain /home/$user/mail /home/$user/mail/$domain
for box in info sales former; do for folder in cur new tmp; do install -d -o $user -g $user -m 0750 /home/$user/mail/$domain/\$box/\$folder; done; done
install -o $user -g $user -m 0640 /etc/standin/shadow /home/$user/etc/$domain/shadow
rm -f /etc/standin/shadow
printf 'From: a@outside.example.org\r\nTo: sales@$domain\r\nSubject: kept on the old server\r\n\r\nhello\r\n' > /home/$user/mail/$domain/sales/cur/1766570000.M1P1.old:2,S
chown -R $user:$user /home/$user/mail /home/$user/public_html/index.html
printf '<VirtualHost *:80>\n  ServerName $domain\n  DocumentRoot /home/$user/public_html\n  <Directory /home/$user/public_html>\n    Require all granted\n  </Directory>\n</VirtualHost>\n' > /etc/httpd/conf.d/standin.conf
install -d -m 0755 /usr/local/cpanel/bin
install -m 0755 /etc/standin/whmapi1 /etc/standin/uapi /usr/local/cpanel/bin/
ssh-keygen -A
install -d -m 0700 /root/.ssh
install -m 0600 /dev/null /root/.ssh/authorized_keys
sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin prohibit-password/' /etc/ssh/sshd_config
/usr/sbin/sshd -E /var/log/sshd-proof.log
httpd -k start
SETUP
}

# nowhere: none of the secrets in $WORK/secrets is where it may not be. The
# mail server's own database is left out: keeping the hashes is its work.
# shellcheck disable=SC2329 # called by the parts below
nowhere() {
  local dir
  dir="$(kept dir)"
  check "the search finds the hashes where they are, on the old server" bash -c "podman exec $CTR cat '/home/$(kept user)/etc/$(kept domain)/shadow' | grep -qFf '$WORK/secrets'"
  check "no password and no hash is in the broker's state" bash -c "! grep -rqsFf '$WORK/secrets' '$STATE' /run/sifruno-broker /etc/sifruno"
  check "nor in the panel's state and log" bash -c "! grep -rqsFf '$WORK/secrets' '$dir'"
  check "nor in the journal and the logs, the mail server's too" bash -c "! journalctl -b --no-pager -o cat | grep -qFf '$WORK/secrets' && ! grep -rqsFf '$WORK/secrets' /var/log"
  check "nor in a temporary file" bash -c "! grep -rqsFf '$WORK/secrets' /tmp /var/tmp"
  check "nor in what the old server logged" bash -c "! podman exec $CTR cat /var/log/sshd-proof.log | grep -qFf '$WORK/secrets'"
}

case "${1:-}" in
  start)
    dir="$2"
    port="$3"
    rm -rf -- "$WORK"
    install -d -m 0700 "$WORK" "$WORK/old"
    echo "# guest: $(cat /etc/almalinux-release), SELinux $(getenforce), $(rpm -q openlitespeed podman openssh-clients | paste -sd ' ')"
    if [ -z "$(mail_host)" ] || ! systemctl is-active --quiet stalwart; then
      fail "the mail server runs: run proof.sh email first, it sets it up"
      exit 1
    fi
    date '+%m/%d/%Y %H:%M:%S' > "$WORK/started"
    # An installed Sifruno holds the broker's state and socket: it is
    # stopped for the proof and started again by finish.
    for unit in sifruno.service sifruno-broker.service; do
      if systemctl is-active --quiet "$unit"; then echo "$unit" >> "$WORK/installed"; systemctl stop "$unit"; fi
    done
    run="$(date +%s)"
    run="${run: -5}"
    printf '%s' "$dir" > "$WORK/dir"
    printf 'mm%s' "$run" > "$WORK/user"
    printf 'mm%s.proof.test' "$run" > "$WORK/domain"
    standin "$WORK/old" "$(kept user)" "$(kept domain)" "second-$(kept domain)"
    # What is searched for: the hashes, and the passwords but the one that
    # is a common word, which other files may hold.
    cat "$WORK/old/info.hash" "$WORK/old/sales.hash" "$WORK/old/info" > "$WORK/secrets"
    { echo; tr -d '!' < "$WORK/old/former.hash"; } >> "$WORK/secrets"

    podman rm -f "$CTR" >/dev/null 2>&1
    podman pull -q "$IMAGE" >/dev/null 2>&1
    check "the stand-in's base image is the pinned digest" test "$(podman image inspect -f '{{.Digest}}' "$IMAGE" 2>/dev/null)" = "${IMAGE#*@}"
    # AUDIT_WRITE and this server's own trust store: see migrate-cpanel.guest.sh.
    podman run -d --name "$CTR" --cap-add AUDIT_WRITE --hostname cpanel-standin "$IMAGE" sleep infinity >/dev/null
    tar -C /etc/pki/ca-trust/source/anchors --exclude 'sifruno-proof-*' -cf - . |
      podman exec -i "$CTR" tar -xf - -C /etc/pki/ca-trust/source/anchors && in_ctr "update-ca-trust extract"
    in_ctr "dnf -y -q install openssh-server rsync httpd cronie procps-ng findutils >/dev/null 2>&1; install -d -m 0755 /etc/standin"
    for file in accounts pops.json shadow whmapi1 uapi setup.sh; do podman cp "$WORK/old/$file" "$CTR:/etc/standin/$file"; done
    check "the stand-in has its account, website, mailboxes and sshd" in_ctr "bash /etc/standin/setup.sh"
    podman inspect -f '{{.NetworkSettings.IPAddress}}' "$CTR" | tr -d '\n' > "$WORK/address"
    in_ctr "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub" | awk '{printf "%s", $2}' > "$WORK/fingerprint"
    # The old site is reached by its domain, as DNS would reach it.
    echo "$(kept address) $(kept domain) www.$(kept domain) # sifruno-mail-proof" >> /etc/hosts
    check "the old website answers" bash -c "curl -s --max-time 20 'http://$(kept domain)/' | grep -q 'Moved with its mailboxes'"

    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    systemctl stop sifruno-broker-proof 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 120); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker runs" test -S "$SOCKET"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
    restorecon -R "$dir" 2>/dev/null
    runuser -u sifpanel -- sh -c "cd $dir || exit 1; nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
      --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf --dns-ip 203.0.113.10 --mail-host $(mail_host) >> panel.log 2>&1 &"
    for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 2; done
    check "the panel answers, with the mail host $(mail_host)" curl -fs -o /dev/null "http://127.0.0.1:$port/"
    # Every process and control group of this server, the stand-in's too,
    # five times a second until the mailboxes are made.
    setsid nohup bash -c 'while :; do ps -eo args; systemd-cgls --no-pager -l; sleep 0.2; done' > "$WORK/samples" 2>/dev/null < /dev/null &
    echo "$!" > "$WORK/sampler"
    ;;
  fact)
    case "${2:-}" in user | domain | address | fingerprint) kept "$2" ;; *) exit 2 ;; esac
    ;;
  old-root) podman exec -i "$CTR" bash -s ;;
  mail)
    id="$2"
    domain="$(kept domain)"
    cat > "$WORK/given"
    printf 'not-the-old-password' > "$WORK/wrong"
    kill "$(kept sampler)" 2>/dev/null
    for name in info sales; do
      check "a mail program signs in as $name@$domain with the old password" client read "$name@$domain" "$WORK/old/$name"
      refused "the text of its hash is refused" client read "$name@$domain" "$WORK/old/$name.hash"
      refused "and a wrong password" client read "$name@$domain" "$WORK/wrong"
    done
    check "the old mail is not here yet" test "$(client read "sales@$domain" "$WORK/old/sales" 2>/dev/null)" = "no messages"
    check "and is still on the old server" in_ctr "grep -q 'kept on the old server' /home/$(kept user)/mail/$domain/sales/cur/*"
    refused "former@$domain, suspended there, refuses its old password" client read "former@$domain" "$WORK/old/former"
    refused "and the text the old server keeps for it" client read "former@$domain" "$WORK/old/former.hash"
    tr -d '!' < "$WORK/old/former.hash" > "$WORK/bare"
    refused "and the hash in that text" client read "former@$domain" "$WORK/bare"
    check "it opens with the password given on the page" client read "former@$domain" "$WORK/given"
    check "info writes to sales with its old password" client submit "info@$domain" "$WORK/old/info" "sales@$domain" --subject "with the old password"
    for _ in $(seq 20); do
      found="$(client read "sales@$domain" "$WORK/old/sales")"
      case "$found" in *"with the old password"*) break ;; esac
      sleep 3
    done
    check "and sales reads it with its own" grep -qF "with the old password" <<<"$found"

    echo "  the old server was asked, among $(grep -c . "$WORK/samples") lines of processes and control groups:"
    grep -oE '/usr/(sbin/runuser -u [a-z0-9]+ -- /usr/bin/(head|find) .*|local/cpanel/bin/uapi .*Email.*)' "$WORK/samples" | sort -u | head -4 | cut -c1-200 | sed 's/^/    /'
    cat "$WORK/given" >> "$WORK/secrets"
    check "no password and no hash was in a process's arguments or in systemd-cgls" bash -c "test -s '$WORK/samples' && ! grep -qFf '$WORK/secrets' '$WORK/samples'"
    nowhere

    key="$STATE/mailmove/$id/info/key"
    check "each mailbox has a key for its old mail, root's alone" test "$(stat -c '%U:%G %a' "$STATE/mailmove/$id"/{info,sales,former}/key 2>/dev/null | sort -u)" = "root:root 600"
    python3 -c 'import json,sys; sys.stdout.write(json.load(open(sys.argv[1]))["secret"])' "$key" > "$WORK/copy-key"
    did="$(client add "info@$domain" "$WORK/copy-key" --subject "an old message")"
    echo "  with that key: $did"
    check "the key can add a message, and neither read nor delete one" test "$did" = "add OK, read refused, delete refused"
    refused "it cannot send mail" client submit "info@$domain" "$WORK/copy-key" "sales@$domain"
    check "the person sees the added message" bash -c "grep -qF 'an old message' <<<\"\$0\"" "$(client read "info@$domain" "$WORK/old/info")"
    check "with the person's own password the same three work" test "$(client add "info@$domain" "$WORK/old/info" --subject "a newer message")" = "add OK, read OK, delete OK"
    check "the key is in no process's arguments and in no log" bash -c "! grep -qFf '$WORK/copy-key' '$WORK/samples' && ! journalctl -b --no-pager -o cat | grep -qFf '$WORK/copy-key' && ! grep -rqsFf '$WORK/copy-key' '$(kept dir)' /var/log"
    # shellcheck disable=SC2046 # a date and a time
    denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $(kept started) 2>/dev/null | grep 'denied' | grep -E 'stalwart|sifruno|hostbroker' || true)"
    [ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
    check "SELinux denied nothing to the mail server or the broker" test -z "$denials"
    ;;
  disconnected)
    domain="$(kept domain)"
    check "the old server's root has none of Sifruno's keys" in_ctr "! grep -q sifruno-migration /root/.ssh/authorized_keys"
    check "and this server keeps nothing of that connection" test ! -e "$STATE/migrate/$2"
    check "the mailboxes still open with the old passwords" bash -c "$(declare -f client mail_host); BIN=$BIN; client read info@$domain $WORK/old/info && client read sales@$domain $WORK/old/sales"
    ;;
  deleted)
    check "the keys for the old mail went with the website" test ! -e "$STATE/mailmove/$2"
    refused "and nobody signs in any more" client read "info@$(kept domain)" "$WORK/old/info"
    nowhere
    ;;
  finish)
    [ ! -s "$WORK/sampler" ] || kill "$(kept sampler)" 2>/dev/null
    pkill -x sifruno
    systemctl stop sifruno-broker-proof 2>/dev/null
    podman rm -f "$CTR" >/dev/null 2>&1
    sed -i '/ # sifruno-mail-proof$/d' /etc/hosts
    if [ -s "$WORK/installed" ]; then xargs systemctl start < "$WORK/installed"; fi
    rm -rf -- "$WORK"
    ;;
  *)
    echo "usage: migrate-mail.guest.sh start DIR PORT | fact NAME | old-root | mail ID | disconnected ID | deleted ID | finish" >&2
    exit 2
    ;;
esac
exit "$((fails > 0))"
