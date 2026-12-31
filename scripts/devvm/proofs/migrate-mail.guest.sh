#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh migrate-mail copies it in).
#   migrate-mail.guest.sh start DIR PORT [whm|file]
#                                          start the broker, the panel and the stand-in, with
#                                          whm its WHM API too (whm-standin.py): whmapi1 and
#                                          uapi there then refuse to run over SSH; with file
#                                          less mail and what a backup file has besides
#   migrate-mail.guest.sh fact NAME        user, domain, address or fingerprint of the
#                                          stand-in, or its WHM's certificate or token
#   migrate-mail.guest.sh old-root         run the line on stdin as root on the stand-in
#   migrate-mail.guest.sh mail ID          the mailboxes brought for the website ID: who can
#                                          sign in and who cannot, and where no password or
#                                          hash may be; the password given to the locked
#                                          mailbox comes on stdin
#   migrate-mail.guest.sh copied ID CONNECTION
#                                          the old mail that the page has copied, message
#                                          by message against a count on the old server
#   migrate-mail.guest.sh cut-off ID CONNECTION
#                                          more old mail, copied through the broker's
#                                          socket: the program and its unit, Stop, and a
#                                          broker that is killed while it copies
#   migrate-mail.guest.sh new-mail ID      afterwards a message comes to info on the old
#                                          server and one to former, which had none, and a
#                                          mail program deletes one of info's here that was
#                                          copied from there; the copy keys still work
#   migrate-mail.guest.sh brought ID ADDED
#                                          what "Copy new mail" made of that: ADDED is how
#                                          many messages it has to have brought to info and
#                                          to former each, 1 or 0; to sales it is always 0
#   migrate-mail.guest.sh old-dns ID       this server takes the domain's zone, in which its
#                                          mail still goes to the old server
#   migrate-mail.guest.sh mx old|here      where the domain's mail goes, for the resolver
#                                          that the panel asks
#   migrate-mail.guest.sh finished ID CONNECTION
#                                          once the page has finished the move: the copy keys
#                                          open nothing, nothing is kept but the reports,
#                                          the mailboxes and their mail are as they were
#   migrate-mail.guest.sh another          makes one more mailbox on the old server and
#                                          prints its name
#   migrate-mail.guest.sh another-copied ID CONNECTION
#                                          it was brought and copied after the others were
#                                          finished
#   migrate-mail.guest.sh forwarded ID     mail to the forwarders and the catch-all that the
#                                          page made after those of the old server, and what
#                                          the old server was asked for in all this time
#   migrate-mail.guest.sh disconnected ID  what is left of the connection ID to the old
#                                          server once the panel has disconnected
#   migrate-mail.guest.sh deleted ID       what is left once the website is deleted
#   migrate-mail.guest.sh restart          ends the panel and starts it again
#   migrate-mail.guest.sh signed-in CONNECTION
#                                          after someone signed in to WHM again: the old
#                                          server has the key of that connection alone
#   migrate-mail.guest.sh asked            what the old server's WHM was asked for, and that
#                                          none of cPanel's tools was run over SSH
#   migrate-mail.guest.sh old-server-off   nobody can sign in to the old server any more
#   migrate-mail.guest.sh backup           prints a backup file of the old account as it is now
#   migrate-mail.guest.sh unpacked ID CONNECTION
#                                          what the broker took out of the backup file
#   migrate-mail.guest.sh nothing-kept     and that nothing of it is left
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
#   info     a password as cPanel's own generator makes them, SHA-512 crypt;
#            2,000 messages in five folders, one of 25 MB, one over 50 MB, one
#            with a header no mail server takes, and besides them links to
#            /etc/shadow and /etc and a pipe
#   sales    a password that is easy to guess, kept as MD5 crypt, as an old
#            account has it; one read message in its Maildir, three in Junk
#   former   suspended: "!!" before its hash, so nobody can sign in there; no
#            mail until new-mail puts one message in
#   old      of a second domain of the account, which stays
#   desk     made only when another asks for it, with six messages
# and the account's own mailbox, which cPanel calls Main Account. Besides them
# it has these forwarders, in the form that forwards.go in internal/cpsource
# assumes where cPanel's documentation says nothing:
#   team     to info and to sales, a line for each
#   all      to team
#   robot    to a program, with a token in its command
#   sales    the mailbox of that name also passes its mail on to info
#   partner  to old, of the second domain, which this server does not have
#   gone     refuses its mail
# and mail to addresses that do not exist goes to info. It refuses to show its
# mailing lists.
#
# With file, info has 201 messages, one of them copied to another folder as
# Dovecot does that (one file with two names, which tar stores as a file and a
# hard link), and a backup file of the account is made by GNU tar in the layout
# of cPanel's page "Backup Tarball Contents" (read 2026-12-26): cp/USER,
# homedir, homedir_paths, va and vad. former is locked with "*LOCKED*", as
# cPanel's page on suspension writes it. That va has a file for each domain, in
# the form of an Exim alias file, is an assumption. The second domain's mailbox
# and the account's own have a message each then. sales has two more messages
# then, which are files with two names as well: one is info's too, and one is the
# second domain's, whose text is not taken out of the backup file. That two
# mailboxes share a file on a cPanel server is an assumption.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
# Where the mail out of a backup file waits, beside what updates copy.
UNPACKED=/var/lib/sifruno-mailfile
# With file: where sales has the message that is the second domain's too, and the
# one that is info's too, in its drafts: new-mail deletes one of info's inbox.
ONLY_NAMED="sales/cur/1766570004.M4P9.old:2,"
SHARED="sales/cur/1766570005.M5P9.old:2,S"
LSWS=/usr/local/lsws
WORK=/root/migrate-mail
# docker.io/library/almalinux:9.6, linux/amd64, pushed 2025-11-17.
IMAGE=docker.io/library/almalinux@sha256:1d06c00a6025b4faf042d3827d9ea8dc6b7a75278cacc1c1399dcc7a89c07a01
CTR=sifruno-mail-standin
# The panel's name servers and the public address it was started with.
NS1=ns1.proof.test
NS2=ns2.proof.test
ADDRESS=203.0.113.10
# Where the release installs the program that copies old mail.
HELPER=/usr/local/lib/sifruno/bin/sifruno-mailcopy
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
bare() { sed 's/^[^$]*//' "$1"; } # a hash without what locks it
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

# absent WHAT WORDS PLACE...: no line of the file WORDS is in any of the places.
# A place is a file, a folder with all in it, "journal" (this boot's) or
# "old-log" (what the old server's sshd logged). A search that does not work, or
# looks at nothing, is no proof: WHAT fails and says so. What was found is not
# printed.
absent() {
  local what="$1" words="$2" place said="" out status
  shift 2
  [ -s "$words" ] || said="there is nothing to look for in $words"
  for place in "$@"; do
    out=""
    case "$place" in
      journal)
        journalctl -b --no-pager -o cat 2>/dev/null | grep -qFf "$words" 2>/dev/null
        status="${PIPESTATUS[*]}"
        ;;
      old-log)
        podman exec "$CTR" cat /var/log/sshd-proof.log 2>/dev/null | grep -qFf "$words" 2>/dev/null
        status="${PIPESTATUS[*]}"
        ;;
      *)
        out="$(LC_ALL=C grep -rqFf "$words" -- "$place" 2>&1)"
        status="0 $?"
        # A file may go while grep looks. It says 2 then, as for an error, but
        # what is gone holds nothing.
        if [ "$status" = "0 2" ] && [ -d "$place" ] && ! grep -qv ': No such file or directory$' <<<"$out"; then status="0 1"; fi
        if [ -f "$place" ] && [ ! -s "$place" ]; then out="it is empty" status=empty; fi
        ;;
    esac
    case "$status" in
      "0 1") ;;
      *" 0") said="it is in $place" ;;
      *) said="the search of $place did not work ($status) $(head -1 <<<"$out")" ;;
    esac
    [ -z "$said" ] || break
  done
  if [ -z "$said" ]; then pass "$what"; else fail "$what: $said"; fi
}

# standin DIR USER DOMAIN SECOND LOCK: writes what the stand-in answers, and the
# secrets it answers with, to DIR. LOCK is what a suspended mailbox's hash has
# in front.
standin() {
  local dir="$1" user="$2" domain="$3" second="$4" lock="$5"
  head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > "$dir/info"
  printf 'summer2019' > "$dir/sales"
  openssl passwd -6 -stdin < "$dir/info" > "$dir/info.hash"
  openssl passwd -1 -stdin < "$dir/sales" > "$dir/sales.hash"
  head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > "$dir/former"
  { printf '%s' "$lock"; openssl passwd -6 -stdin < "$dir/former"; } > "$dir/former.hash"
  { for name in info sales former; do printf '%s:%s:20812::::::\n' "$name" "$(cat "$dir/$name.hash")"; done; } > "$dir/shadow"
  head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > "$dir/token"
  python3 - "$dir" "$user" "$domain" "$second" <<'PY'
import html, json, sys, urllib.parse
dir, user, domain, second = sys.argv[1:]
rows = [("team", f"info@{domain}"), ("team", f"sales@{domain}"), ("all", f"team@{domain}"), ("sales", f"info@{domain}"),
        ("partner", f"old@{second}"), ("gone", ":fail: No such person here"),
        ("robot", f"|/usr/bin/php -q /home/{user}/tickets.php --token {open(f'{dir}/token').read()}")]
def answer(call, data, errors=None):
    with open(f"{dir}/{call}.json", "w") as f:
        json.dump({"apiversion": 3, "func": call, "module": "Email", "result": {"data": data, "errors": errors, "messages": None, "metadata": {"transformed": 1}, "status": 0 if errors else 1, "warnings": None}}, f)
answer("list_forwarders", [{f"{form}{part}": write(text) for part, text in (("dest", f"{name}@{domain}"), ("forward", to))
                            for form, write in (("", str), ("html_", html.escape), ("uri_", urllib.parse.quote_plus))} for name, to in rows])
answer("list_default_address", [{"domain": domain, "defaultaddress": f"info@{domain}"}])
for call in ("list_domain_forwarders", "list_auto_responders"):
    answer(call, [])
answer("list_lists", None, ["The stand-in does not show its mailing lists."])
PY
  printf '%s %s\n' "$user" "$domain" > "$dir/accounts"
  cat > "$dir/pops.json" <<JSON
{"apiversion":3,"func":"list_pops_with_disk","module":"Email","result":{"data":[
{"email":"Main Account","login":"Main Account","_diskused":"4096","_diskquota":0,"suspended_login":0,"suspended_incoming":0},
{"email":"info@$domain","login":"info@$domain","_diskused":"53477376","_diskquota":"1073741824","suspended_login":0,"suspended_incoming":0},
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
. /etc/standin/no-ssh "$2"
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
# the JSON shapes cPanel's public API documentation gives: no database, the
# mailboxes in /etc/standin/pops.json, and the forwarders and the default
# address of the account's domain, each for that account alone. It notes what
# it was asked for.
. /etc/standin/no-ssh "$3 $4"
read -r u d < /etc/standin/accounts
echo "$2 ${*:3}" >> /var/log/uapi-proof.log
[ "$1 $2" = "--output=json --user=$u" ] || { echo "stand-in uapi: not asked for its account" >&2; exit 1; }
case "$3 $4" in
"Mysql list_databases" | "Mysql list_users") printf '{"apiversion":3,"func":"%s","module":"Mysql","result":{"data":[],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}\n' "$4" ;;
"Email list_pops_with_disk") cat /etc/standin/pops.json ;;
"Email list_forwarders" | "Email list_default_address" | "Email list_domain_forwarders" | "Email list_auto_responders" | "Email list_lists")
  needs="domain=$d"
  [ "$4" != list_default_address ] || needs="$needs user=$u"
  [ "$(printf '%s\n' "${@:5}" | sort | paste -sd ' ')" = "$needs" ] || { echo "stand-in uapi: $4 was not asked for this domain" >&2; exit 1; }
  cat "/etc/standin/$4.json" ;;
*) echo "stand-in uapi: $3 $4 is not part of the proof" >&2; exit 1 ;;
esac
STUB
  # With WHM's API here (whm_standin), cPanel's tools refuse over SSH, as they
  # did on a server whose preload protection was on.
  cat > "$dir/no-ssh" <<'STUB'
if [ -n "${SSH_CONNECTION:-}" ] && [ -e /etc/standin-whm ]; then
  echo "$1" >> /var/log/over-ssh.log
  echo "LD_Preload detected, refusing to run" >&2
  exit 3
fi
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

# whm_standin: starts WHM's API on the stand-in, for the login of a token alone.
whm_standin() {
  local guard its
  head -c 200 /dev/urandom | base64 | tr -dc 'A-Z0-9' | head -c 32 > "$WORK/token"
  { cat "$WORK/token"; echo; } >> "$WORK/secrets"
  in_ctr "install -d -m 0700 /etc/standin-whm; dnf -y -q install openssl >/dev/null 2>&1"
  podman cp "$BIN/whm-standin.py" "$CTR:/usr/local/cpanel/whm-standin.py"
  podman exec -i "$CTR" sh -c 'umask 077; cat > /etc/standin-whm/token' < "$WORK/token"
  in_ctr "openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=cpanel-standin -addext subjectAltName=DNS:cpanel-standin -keyout /etc/standin-whm/key.pem -out /etc/standin-whm/cert.pem >/dev/null 2>&1"
  in_ctr "openssl x509 -noout -fingerprint -sha256 -in /etc/standin-whm/cert.pem" | sed 's/.*=//' | tr -d '\n' > "$WORK/certificate"
  podman exec -d "$CTR" python3 /usr/local/cpanel/whm-standin.py >/dev/null
  in_ctr "cat /etc/standin-whm/cert.pem" > "$WORK/whm.pem"
  its=(--max-time 20 --cacert "$WORK/whm.pem" --resolve "cpanel-standin:2087:$(kept address)" -o /dev/null)
  for _ in $(seq 20); do curl -s "${its[@]}" https://cpanel-standin:2087/ && break; sleep 1; done
  check "its WHM answers over HTTPS, and refuses who has no login" test "$(curl -s "${its[@]}" -w '%{http_code}' 'https://cpanel-standin:2087/json-api/listaccts?api.version=1')" = 403
  guard="$(podman exec -e SSH_CONNECTION='192.0.2.1 1 192.0.2.2 22' "$CTR" /usr/local/cpanel/bin/whmapi1 --output=json listaccts 2>&1)"
  check "cPanel's tools there refuse to run over SSH" test "$? $guard" = "3 LD_Preload detected, refusing to run"
  in_ctr "rm -f /var/log/over-ssh.log; : > /var/log/whm-standin.log"
}

# file_standin: what a backup file has and cPanel's tools above do not say: the
# forwarders in the folders that va and vad are copies of, and mail that is not
# the domain's.
# shellcheck disable=SC2317,SC2329 # called by the parts below
file_standin() {
  local user domain second
  user="$(kept user)"
  domain="$(kept domain)"
  second="second-$domain"
  python3 - "$WORK/old" "$domain" > "$WORK/old/valiases" <<'PY'
import json, sys
dir, domain = sys.argv[1:]
data = lambda call: json.load(open(f"{dir}/{call}.json"))["result"]["data"]
to = {}
for row in data("list_forwarders"):
    to.setdefault(row["dest"], []).append(f'"{row["forward"]}"' if row["forward"][0] == "|" else row["forward"])
for name, places in to.items():
    print(f"{name}: {','.join(places)}")
print(f"*: {data('list_default_address')[0]['defaultaddress']}")
PY
  head -c 18 /dev/urandom | base64 | openssl passwd -6 -stdin > "$WORK/old/second.hash"
  cat "$WORK/old/second.hash" >> "$WORK/secrets"
  podman exec -i "$CTR" sh -c "install -d -m 0755 /etc/valiases /etc/vdomainaliases && cat > /etc/valiases/$domain && : > /etc/vdomainaliases/$domain && echo '*: :fail: No such address' > /etc/valiases/$second" < "$WORK/old/valiases" &&
    podman exec -i "$CTR" sh -c "mkdir -p /home/$user/etc/$second && sed 's/^/old:/; s/\$/:20812::::::/' > /home/$user/etc/$second/shadow" < "$WORK/old/second.hash" &&
    in_ctr "cd /home/$user/mail && mkdir -p {.,$second/old}/{cur,new,tmp} &&
      printf 'From: a@outside.example.org\nSubject: kept with the second domain\n\nhello\n' > $second/old/cur/1766570000.M1P2.old:2,S &&
      printf 'From: a@outside.example.org\nSubject: kept with the account\n\nhello\n' > cur/1766570000.M1P3.old:2,S &&
      ln $second/old/cur/1766570000.M1P2.old:2,S '$domain/$ONLY_NAMED' &&
      ln \"\$(find $domain/info/.Drafts/cur -type f | sort | head -1)\" '$domain/$SHARED' &&
      chown -R $user:$user /home/$user/mail /home/$user/etc"
}

# make_backup: a backup file of the account on the standard output, and nothing
# else there. tar has a file with two names once, under the one that it comes to
# first. The second domain's mail goes before the first one's, so that the
# message they share is there with the second domain's.
make_backup() {
  podman exec -i "$CTR" bash -s -- "$(kept user)" "$(kept domain)" <<'MK'
# STAND-IN for cPanel's full account backup in the mailbox proof: not cPanel.
set -euo pipefail
u="$1" d="$2" top="$(mktemp -d)"
trap 'rm -rf -- "$top"' EXIT
T="$top/cpmove-$u"
mkdir -p "$T"/{cp,va,vad,homedir}
printf 'pkgacct version: 10\narchive version: 4\n' > "$T/version"
printf 'DNS=%s\nDNS1=second-%s\nUSER=%s\nPLAN=default\n' "$d" "$d" "$u" > "$T/cp/$u"
printf '/home/%s\n' "$u" > "$T/homedir_paths"
cp /etc/valiases/* "$T/va/"
cp /etc/vdomainaliases/* "$T/vad/"
cp -a "/home/$u/." "$T/homedir/"
cd "$top"
mail="cpmove-$u/homedir/mail"
{
  find "cpmove-$u" -path "$mail" -prune -o -print0
  find "$mail/second-$d" -print0
  find "$mail" -path "$mail/second-$d" -prune -o -print0
} | tar --null --no-recursion -T - -czf -
MK
}

# start_panel: the panel of this checkout, with the state it had before.
# shellcheck disable=SC2317,SC2329 # called by the parts below
start_panel() {
  local dir port
  dir="$(kept dir)"
  port="$(kept port)"
  unshare --mount sh -c "mount --bind '$WORK/resolv.conf' /etc/resolv.conf && mount --bind '$WORK/hosts' /etc/hosts && exec runuser -u sifpanel -- sh -c \"cd $dir || exit 1; nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf --dns-ns1 $NS1 --dns-ns2 $NS2 --dns-ip $ADDRESS --mail-host $(mail_host) >> panel.log 2>&1 &\""
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 2; done
  curl -fs -o /dev/null "http://127.0.0.1:$port/"
}

# step WHAT: a part of the proof begins; says how long the one before took.
step() {
  [ -z "${step_began:-}" ] || echo "  (took $((SECONDS - step_began)) s)"
  step_began=$SECONDS
  [ -z "${1:-}" ] || echo "# $1"
}

# start_broker: the broker of this checkout, as the installed one runs, with
# a folder for its socket that goes when it ends, also when it was killed.
start_broker() {
  local ols_user
  ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
  systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  systemd-run --quiet --unit sifruno-broker-proof --collect --property=RuntimeDirectory=sifruno-broker --property=RuntimeDirectoryMode=0755 \
    "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
  # The broker answers the panel's user alone, and hangs up on everybody else.
  for _ in $(seq 1 120); do runuser -u sifpanel -- curl -s -o /dev/null --max-time 10 --unix-socket "$SOCKET" http://unix/ && return; sleep 1; done
  return 1
}

# old_mail BOX first|few|more|late|desk: puts mail into a mailbox of the old server, as
# Dovecot keeps it there: one file for each message, lines ending with LF.
old_mail() {
  podman exec -i "$CTR" python3 - "/home/$(kept user)/mail/$(kept domain)/$1" "$2" "$(kept user)" <<'PY'
import base64, email.utils, os, pwd, random, sys, time
base, part, user = sys.argv[1:]
rand, owner, made = random.Random(part), pwd.getpwnam(user), 0
words = "invoice meeting garden project winter ticket report holiday contract boat lamp order".split()

def text(lines):
    return "".join(" ".join(rand.choice(words) for _ in range(12)) + "\n" for _ in range(lines)).encode()

def folder(name):
    for path in [f"{base}/{name}"] + [f"{base}/{name}/{sub}" for sub in ("cur", "new", "tmp")]:
        if not os.path.isdir(path):
            os.mkdir(path, 0o750)
        os.chown(path, owner.pw_uid, owner.pw_gid)

def put(name, sub, flags, at, body, header=""):
    global made
    made += 1
    raw = (f"From: Sender {made} <s{made}@outside.example.org>\nTo: someone@example.org\nSubject: {rand.choice(words)} {made}\n"
           f"Message-ID: <{part}.{made}@outside.example.org>\nDate: {email.utils.formatdate(at)}\n{header}\n").encode() + body
    path = f"{base}/{name}/{sub}/{at}.M{made}P{part}.old,S={len(raw)}" + (f":2,{flags}" if sub == "cur" else "")
    with open(path, "wb") as f:
        f.write(raw)
    os.chown(path, owner.pw_uid, owner.pw_gid)
    os.utime(path, (at, at))

if part in ("first", "few") and base.endswith("/info"):
    # "Café" in the form IMAP has for it.
    many = {"": 900, ".Sent": 500, ".Caf&AOk-": 300, ".Work.2024": 200, ".Drafts": 100}
    if part == "few":
        many = {name: count // 10 for name, count in many.items()}
    # The message of 25 MB, the one over 50 MB and the one with the long header.
    big, too_big, odd = (300, 1500, 1000) if part == "first" else (None, 150, 100)
    order = [name for name, count in many.items() for _ in range(count)]
    for name in many:
        folder(name)
    with open(f"{base}/.Work.2024/dovecot-keywords", "w") as f:
        f.write("0 $Label1\n1 NonJunk\n")
    os.chown(f"{base}/.Work.2024/dovecot-keywords", owner.pw_uid, owner.pw_gid)
    rand.shuffle(order)
    for n, name in enumerate(order):
        at = 1420070400 + n * 86000
        flags = rand.choice(["S", "S", "RS", "", "FS", "PS"]) + ("ab" if name == ".Work.2024" and n % 3 == 0 else "")
        sub = "new" if name == "" and n > len(order) - 50 else "cur"
        if n == big:
            put(name, sub, flags, at, (b"x" * 999 + b"\n") * 25000)
        elif n == too_big:
            # In a backup file it does not get smaller, so that the upload is a real one.
            put(name, sub, flags, at, (b"y" * 999 + b"\n") * 53000 if part == "first" else base64.encodebytes(rand.randbytes(40_000_000)))
        elif n == odd:
            put(name, sub, flags, at, text(3), "X-Long: " + ("z" * 70 + "\n ") * 8000 + "end\n")
        else:
            put(name, sub, flags, at, text(rand.randrange(5, 90)))
    if part == "few":
        # One of Sent that somebody copied to Café: the same file, unread there.
        one = min(os.listdir(f"{base}/.Sent/cur"))
        os.link(f"{base}/.Sent/cur/{one}", f"{base}/.Caf&AOk-/cur/1766570003.M3P9.old:2,")
        made += 1
    # None of these is a message, though each has the name of one.
    os.symlink("/etc/shadow", f"{base}/cur/1766570001.M1P9.old:2,S")
    os.symlink("/etc", f"{base}/.Etc")
    os.mkfifo(f"{base}/cur/1766570002.M2P9.old:2,S", 0o644)
elif part == "first":
    folder(".spam")
    for n in range(3):
        put(".spam", "cur", "S", int(time.time()) - 86400 - n, text(20))
elif part == "late":
    put("", "new", "", int(time.time()), text(20))
elif part == "desk":
    for name in ("", ".Sent"):
        folder(name)
        for n in range(3):
            put(name, "cur", "S", int(time.time()) - 86400 * (n + 2), text(20))
else:
    for n in range(1500):
        put(rand.choice(["", ".Sent"]), "cur", "S", 1735689600 + n * 20000, text(150))
print(made, "messages")
PY
}

# old_list BOX: a line for each message of the old server's mailbox that
# this one can take: folder, SHA-256 with the line ends of a mail program,
# flags, date. Made there with find, sed and sha256sum; the message whose
# header is too long is left out by its number, and by its name the one whose
# text is with the second domain's in a backup file.
old_list() {
  podman exec -i "$CTR" bash -s -- "/home/$(kept user)/mail/$(kept domain)/$1" <<'OLD'
set -euo pipefail
cd "$1"
copy="$(mktemp -d)"
trap 'rm -rf -- "$copy"' EXIT
messages() { find . -type f \( -path '*/cur/*' -o -path '*/new/*' \) -size -52428801c ! -name '*.M1001Pfirst.*' ! -name '*.M101Pfew.*' ! -name '*.M4P9.*' "$@"; }
messages -print0 | tar --null -T - -cf - | tar -xf - -C "$copy"
messages -printf '%Ts %P\n' | sort -k2 > /tmp/dates
cd "$copy"
find . -type f -print0 | xargs -0 -r sed -i 's/\r\?$/\r/'
find . -type f -print0 | xargs -0 -r sha256sum | sed 's/^\([0-9a-f]*\) .\.\//\1 /' | sort -k2 > /tmp/sums
join -1 2 -2 2 /tmp/dates /tmp/sums | awk '{
  path = $1; date = $2; sum = $3; folder = "INBOX"; flags = ""
  if (path ~ /^\./) { folder = substr(path, 2); sub(/\/.*/, "", folder) }
  if (folder == "Sent") folder = "Sent Items"
  if (folder == "spam") folder = "Junk Mail"
  gsub(/\./, "/", folder)
  if (path ~ /:2,/) flags = substr(path, index(path, ":2,") + 3)
  print folder "\t" sum "\t" flags "\t" date
}'
OLD
}

# same BOX OTHERS: what the old server has of the mailbox and what a mail
# program reads here are the same, but for what new-mail deleted here, and
# OTHERS messages here are not from there.
same() {
  local box="$1" others="$2"
  old_list "$box" > "$WORK/$box.list" || { fail "$box is read on the old server"; return; }
  grep -vFf "$WORK/deleted" "$WORK/$box.list" > "$WORK/$box.old"
  client dump "$box@$(kept domain)" "$(password_of "$box")" > "$WORK/$box.here"
  tail -1 "$WORK/$box.here" | grep -qx end || { fail "$box is read here"; return; }
  if python3 - "$WORK/$box.old" "$WORK/$box.here" "$others" <<'PY'; then pass "$box: each message is here once, whole, in its folder, with its flags and date"; else fail "$box: each message is here once, whole, in its folder, with its flags and date"; fi
import collections, sys
known = {"S": "\\seen", "R": "\\answered", "F": "\\flagged", "D": "\\draft", "T": "\\deleted", "P": "$forwarded", "a": "$label1"}
def read(path, flags):
    folders = collections.defaultdict(collections.Counter)
    for line in open(path, encoding="utf-8").read().splitlines():
        if "\t" in line:
            folder, digest, said, date = line.split("\t")
            folders[folder][digest, flags(said), int(date)] += 1
    return folders
old = read(sys.argv[1], lambda letters: " ".join(sorted(known[c] for c in letters if c in known)))
# Stalwart notes these two itself.
here = read(sys.argv[2], lambda words: " ".join(w for w in words.split() if w not in ("\\recent", "$hasattachment", "$hasnoattachment")))
others, right = 0, True
for folder in sorted(set(old) | set(here)):
    there, now = old.get(folder, collections.Counter()), here.get(folder, collections.Counter())
    texts = {key[0] for key in there}
    ours = collections.Counter({key: n for key, n in now.items() if key[0] in texts})
    more = sum(now.values()) - sum(ours.values())
    others += more
    right &= ours == there
    print(f"  {folder}: {sum(there.values())} there, {sum(ours.values())} here" + (f" and {more} from elsewhere" if more else "") + ("" if ours == there else f"; {sum((there - ours).values())} missing or changed, {sum((ours - there).values())} too many or changed"))
if others != int(sys.argv[3]):
    right = False
    print(f"  {others} messages are not from the old server, and {sys.argv[3]} were made here")
sys.exit(not right)
PY
}
password_of() { if [ "$1" = former ]; then echo "$WORK/given"; else echo "$WORK/old/$1"; fi; }

# drive ID CONNECTION PART: copies the old mail of info through the broker's
# socket, as the panel's user does.
#   stop   copies until 100 more messages are here, asks it to stop, and says
#          how long the program stayed after that
#   leave  copies until 300 more are here and comes back, with the copy running
#   state  prints how far it is
#   end    copies until it is done, or stops for another reason than its time
#   try    asks for a copy once, and prints the status and the error it got
# Each prints the longest time that a question for the state took meanwhile.
drive() {
  runuser -u sifpanel -- python3 - "$SOCKET" "$@" <<'PY'
import http.client, json, os, socket, sys, threading, time
path, account, connection, part = sys.argv[1:]

class Broker(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(1500)
        self.sock.connect(path)

def ask(method, where, input=None):
    c = Broker("unix")
    body = None if method == "GET" else json.dumps({"input": input or {}, "actor": "proof"})
    c.request(method, "/v1/accounts" + where, body, {} if body is None else {"Content-Type": "application/json"})
    r = c.getresponse()
    return r.status, json.loads(r.read())

def info(answer):
    return next(m for m in answer["mailboxes"] if m["name"] == "info").get("copy") or {}

slowest = 0
def state():
    global slowest
    began = time.monotonic()
    status, answer = ask("GET", f"/{account}/mail-move")
    slowest = max(slowest, time.monotonic() - began)
    return info(answer) if status == 200 else {}

def say(**facts):
    print(json.dumps(facts), flush=True)

revision = next(a for a in ask("GET", "")[1]["items"] if a["id"] == account)["revision"]
answers = []
def copy():
    answers.append(ask("POST", f"/{account}/mail-move/copy", {"migration": connection, "expected_revision": revision, "name": "info"}))

def programs():
    n = 0
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            n += open(f"/proc/{pid}/comm").read().startswith("sifruno-mailcop")
        except OSError:
            pass
    return n

began = state()
if part == "state":
    say(**began)
elif part == "try":
    copy()
    say(status=answers[0][0], error=answers[0][1].get("error"))
elif part == "end":
    for _ in range(10):
        copy()
        now = info(answers[-1][1]) if answers[-1][0] == 200 else {"state": answers[-1]}
        if now["state"] != "paused":
            break
    say(**now)
else:
    want = {"stop": 100, "leave": 300}[part]
    copying = threading.Thread(target=copy, daemon=True)
    copying.start()
    while copying.is_alive():
        now = state()
        if now.get("state") == "running" and began.get("copied", 0) + want <= now["copied"] < now["found"] - 100:
            break
        time.sleep(0.05)
    say(met=copying.is_alive(), copied=now.get("copied"), found=now.get("found"), slowest_get=round(slowest, 2), programs=programs())
    if part == "stop":
        asked = time.monotonic()
        ask("POST", f"/{account}/mail-move/stop")
        answered = time.monotonic() - asked
        while programs() and time.monotonic() - asked < 60:
            time.sleep(0.05)
        gone = time.monotonic() - asked
        after = state()
        time.sleep(5)
        say(answered=round(answered, 1), gone=round(gone, 1), stopped=after, later=state() == after)
sys.stdout.flush()
os._exit(0)
PY
}
# fact LINE NAME: a value of what drive printed in $WORK/driven.
# shellcheck disable=SC2317,SC2329 # called by the parts below
under() { python3 -c 'import sys; sys.exit(not float(sys.argv[1]) < float(sys.argv[2]))' "$@"; }
ask() { runuser -u sifpanel -- curl -s --max-time 60 --unix-socket "$SOCKET" "http://unix/v1/accounts${1:+/$1}"; }
fact() { sed -n "$1p" "$WORK/driven" | python3 -c 'import json,sys; v=json.load(sys.stdin)
for name in sys.argv[1].split("."): v = v.get(name) if isinstance(v, dict) else None
print(v)' "$2" 2>/dev/null; }
# units: the units of sifruno-mailcopy, or that they are not known: most ask
# for this to find that there is none.
units() {
  local all
  all="$(systemctl list-units --all --plain --no-legend 'sifruno-mailcopy-*')" || { echo "systemctl does not say"; return; }
  awk '{print $1}' <<<"$all"
}

# watch_program: notes in $WORK/program what root can see of each run of
# sifruno-mailcopy, until it is ended. It looks four times a second, and a run
# lasts for seconds; fifty times took a third of one of the emulated VM's two
# CPUs, while the answers of the panel are timed.
watch_program() {
  cat > "$WORK/watch.py" <<'PY'
import json, os, subprocess, time
seen = set()
def read(pid, name):
    with open(f"/proc/{pid}/{name}", "rb") as f:
        return f.read().replace(b"\0", b" ").decode("utf-8", "replace").strip()
while True:
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            if pid in seen or not read(pid, "comm").startswith("sifruno-mailcop"):
                continue
            status = dict(line.split(":", 1) for line in read(pid, "status").splitlines() if ":" in line)
            uid = int(status["Uid"].split()[0])
            unit = read(pid, "cgroup").rsplit("/", 1)[1]
            mount = [line.split() for line in read(pid, "mountinfo").splitlines() if " /run/sifruno-mail " in line]
            one = {"uid": uid, "unit": unit, "args": read(pid, "cmdline"), "environment": read(pid, "environ"),
                   "capabilities": status["CapEff"].strip(), "no_new_privileges": status["NoNewPrivs"].strip(), "groups": status["Groups"].split(),
                   "selinux": read(pid, "attr/current"), "folder": sorted(os.listdir(f"/proc/{pid}/root/run/sifruno-mail")), "mount": mount[0][5] if mount else ""}
            seen.add(pid)
            print(json.dumps(one), flush=True)
            shown = subprocess.run(["systemctl", "show", unit, "-p", "DynamicUser,MemoryMax,TasksMax,LimitCORE,RuntimeMaxUSec,IPAddressAllow,IPAddressDeny,RestrictAddressFamilies"], capture_output=True, text=True).stdout
            print(json.dumps({"unit": unit, "shown": shown.split()}), flush=True)
        except (OSError, IndexError):
            pass # it has ended meanwhile
    time.sleep(0.25)
PY
  setsid nohup python3 "$WORK/watch.py" > "$WORK/program" 2>&1 < /dev/null &
  echo "$!" > "$WORK/watcher"
}
# program_facts ID: says what watch_program saw, and whether that is right.
# shellcheck disable=SC2329 # called by the parts below
program_facts() {
  python3 - "$WORK/program" "$STATE/mailmove/$1/info/stage" "$HELPER" <<'PY'
import json, pwd, re, sys
lines = [json.loads(line) for line in open(sys.argv[1])]
runs, shown = [one for one in lines if "uid" in one], {one["unit"]: dict(f.split("=", 1) for f in one["shown"] if "=" in f) for one in lines if "shown" in one}
one = runs[-1]
print(f"{len(runs)} runs, the last as user {one['uid']} in {one['unit']}, SELinux {one['selinux']}, with {' '.join(one['folder'])} in its folder ({one['mount']})")
print(f"its unit: {' '.join(f'{k}={v}' for k, v in sorted(shown.get(one['unit'], {}).items()))}")
users = {account.pw_uid for account in pwd.getpwall()}
for one in runs:
    assert 61184 <= one["uid"] <= 65519 and one["uid"] not in users, one["uid"]
    assert re.fullmatch(r"sifruno-mailcopy-[0-9a-f]{16}\.service", one["unit"]), one["unit"]
    assert one["args"] == sys.argv[3], "its arguments"
    assert one["capabilities"] == "0" * 16 and one["no_new_privileges"] == "1", one["capabilities"]
    assert set(one["folder"]) <= {"list", "kept", "round", "files"} and "ro" in one["mount"].split(","), one["mount"]
limits = [s for s in shown.values() if s.get("DynamicUser") == "yes"]
assert limits, "no unit was seen"
for s in limits:
    assert s["MemoryMax"] == str(512 << 20) and s["TasksMax"] == "32" and s["LimitCORE"] == "0" and s["RuntimeMaxUSec"] != "infinity", s
PY
}

# php_looks SITE_USER: a PHP script of the website looks for the stage, the
# unit's folder and the program, again and again while mail is copied. What it
# saw while a program ran is in $WORK/php.
php_looks() {
  local page="/home/$1/public_html/sifruno-proof.php"
  cat > "$page" <<PHP
<?php
error_reporting(0);
\$saw = [];
foreach (['/run/sifruno-mail', '$STATE', '$STATE/mailmove', '$STATE/mailmove/$2/info', '$STATE/mailmove/$2/info/stage'] as \$dir) {
  if (\$names = array_diff(scandir(\$dir) ?: [], ['.', '..'])) \$saw[] = \$dir . ': ' . implode(' ', \$names);
}
foreach (['list', 'round', 'kept'] as \$file) if (file_get_contents('$STATE/mailmove/$2/info/stage/' . \$file) !== false) \$saw[] = \$file;
foreach (glob('/proc/[0-9]*') ?: [] as \$proc) {
  if (strncmp((string) file_get_contents(\$proc . '/comm'), 'sifruno-mailcop', 15)) continue;
  foreach (['environ', 'root/run/sifruno-mail/list', 'cwd/list', 'mem'] as \$file) if (file_get_contents(\$proc . '/' . \$file, false, null, 0, 1) !== false) \$saw[] = \$proc . '/' . \$file;
  if (scandir(\$proc . '/fd')) \$saw[] = \$proc . '/fd';
}
file_put_contents(__DIR__ . '/sifruno-proof.out', 'x');
echo 'looked and saw: ', \$saw ? implode(', ', \$saw) : 'nothing';
PHP
  chown "$1:$1" "$page"
  : > "$WORK/php"
  setsid nohup bash -c "while :; do
      before=\"\$(systemctl list-units --plain --no-legend 'sifruno-mailcopy-*' | cut -d' ' -f1)\"
      answer=\"\$(curl -s --max-time 30 --resolve '$(kept domain):80:127.0.0.1' 'http://$(kept domain)/sifruno-proof.php')\"
      after=\"\$(systemctl list-units --plain --no-legend 'sifruno-mailcopy-*' | cut -d' ' -f1)\"
      if [ -n \"\$before\" ] && [ \"\$before\" = \"\$after\" ]; then echo \"\$answer\" >> '$WORK/php'; fi
      sleep 1
    done" > /dev/null 2>&1 < /dev/null &
  echo "$!" > "$WORK/looker"
}

# imap_as USER PASSWORD_FILE: runs the Python on stdin, signed in as a mail
# program with the connection box; the words after it are sys.argv[3:]. The
# mail server's certificate is the one this server gave it.
imap_as() {
  { cat <<'PY'; cat; } | python3 - "$(mail_host)" "$@"
import hashlib, imaplib, socket, ssl, sys
real = socket.getaddrinfo
socket.getaddrinfo = lambda host, *a, **k: real("127.0.0.1", *a, **k)
tls = ssl.create_default_context(cafile="/etc/stalwart/tls/mail.pem")
tls.verify_flags |= 0x80000 # X509_V_FLAG_PARTIAL_CHAIN: that certificate itself is trusted
box = imaplib.IMAP4_SSL(sys.argv[1], 993, ssl_context=tls, timeout=120)
box.login(sys.argv[2], open(sys.argv[3], encoding="utf-8").read().rstrip("\n"))
PY
}
# key_opens NAME, key_refused NAME: whether the mail server takes the copy
# key that the mailbox had when it was brought. Its own word for a wrong
# password is waited for: a key that works is refused much, but not that.
# shellcheck disable=SC2317,SC2329 # called by the parts below
key_opens() { client read "$1@$(kept domain)" "$WORK/key-$1" > "$WORK/said" 2>&1; [ "$?" -lt 2 ] && [ "$(grep -c AUTHENTICATIONFAILED "$WORK/said")" = 0 ]; }
# shellcheck disable=SC2317,SC2329 # called by the parts below
key_refused() { client read "$1@$(kept domain)" "$WORK/key-$1" > "$WORK/said" 2>&1; [ "$?" -eq 1 ] && grep -q AUTHENTICATIONFAILED "$WORK/said"; }
# keep_key ID NAME: notes the mailbox's copy key, to try it later.
keep_key() {
  python3 -c 'import json,sys; sys.stdout.write(json.load(open(sys.argv[1]))["secret"])' "$STATE/mailmove/$1/$2/key" > "$WORK/key-$2"
  { cat "$WORK/key-$2"; echo; } >> "$WORK/keys"
}
# got BOX SUBJECT [SECONDS]: prints yes once such a message is among the
# newest of the mailbox, in its inbox or in Junk, and no when it is not there
# after that time.
# shellcheck disable=SC2329 # called by the parts below
got() {
  imap_as "$1@$(kept domain)" "$(password_of "$1")" "$2" "${3:-60}" <<'PY'
import time
until = time.monotonic() + float(sys.argv[5])
def here():
    for folder in ("INBOX", "Junk Mail"):
        ok, count = box.select(f'"{folder}"', readonly=True)
        if ok == "OK" and int(count[0]) > 0:
            newest = box.fetch(f"{max(1, int(count[0]) - 19)}:{int(count[0])}", "(BODY.PEEK[HEADER.FIELDS (SUBJECT)])")[1]
            if any(isinstance(part, tuple) and part[1].decode().split() == ["Subject:", *sys.argv[4].split()] for part in newest):
                return True
    return False
found = here()
while not found and time.monotonic() < until:
    time.sleep(2)
    found = here()
print("yes" if found else "no")
box.logout()
PY
}
# left_for ADDRESS [SECONDS]: the mail server took a message for this address of
# another server into its queue of outgoing mail, by its own log. No server
# answers for the address: names under .test do not exist.
# shellcheck disable=SC2317,SC2329 # called by the parts below
left_for() {
  local last=$((SECONDS + ${2:-20}))
  while ! journalctl -b -u stalwart --no-pager -o cat "MESSAGE=Queued message for delivery" "TO=[$1]" 2>/dev/null | grep Queued >/dev/null; do
    [ "$SECONDS" -lt "$last" ] || return 1
    sleep 1
  done
}
# cut_loose CONNECTION: the way to the old server is gone, on both ends.
cut_loose() {
  check "the old server's root has none of Sifruno's keys" in_ctr "test \"\$(grep -c sifruno-migration /root/.ssh/authorized_keys)\" = 0"
  check "and this server keeps nothing of that connection" test ! -e "$STATE/migrate/$1" -a ! -e "$UNPACKED/$1"
}
# open_moves names what the broker keeps of open connections and backup files.
open_moves() {
  local dir
  for dir in "$STATE/migrate" "$UNPACKED"; do [ ! -e "$dir" ] || ls -A "$dir" 2>&1; done
}
# new_moves names those that this run opened. A run that was stopped before its
# end leaves its connection for 24 hours.
new_moves() { open_moves | LC_ALL=C sort | LC_ALL=C comm -13 "$WORK/open-before" -; }

# only_named ID: the message of sales whose text a backup file has with the second
# domain's is counted and named.
# shellcheck disable=SC2317,SC2329 # called by the parts below
only_named() {
  ask "$1/mail-move/report/sales" > "$WORK/report"
  check "the report of sales names the message whose text is with the second domain's, and why it is not here" python3 -c '
import json, sys
left = json.load(open(sys.argv[1]))["not_copied"]
assert [(m["reason"], m["bytes"]) for m in left] == [("not_in_file", 0)]' "$WORK/report"
}

# zone ID PART...: asks the broker about the website's DNS zone, as the
# panel's user.
#   make NS1 NS2 ADDRESS   makes the zone
#   set NAME TYPE VALUE    sets one record
# shellcheck disable=SC2317,SC2329 # called by the parts below
zone() {
  runuser -u sifpanel -- python3 - "$SOCKET" "$@" <<'PY'
import http.client, json, socket, sys
path, account, part, *words = sys.argv[1:]

class Broker(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(120)
        self.sock.connect(path)

def ask(method, where, input=None):
    c = Broker("unix")
    c.request(method, "/v1/accounts" + where, None if input is None else json.dumps({"input": input, "actor": "proof"}), {"Content-Type": "application/json"} if input else {})
    r = c.getresponse()
    answer = json.loads(r.read())
    if r.status != 200:
        sys.exit(f"{where}: {r.status} {answer.get('error')}")
    return answer

change = {"expected_revision": next(a for a in ask("GET", "")["items"] if a["id"] == account)["revision"]}
if part == "make":
    ask("POST", f"/{account}/dns/enable", {**change, "nameservers": words[:2], "address": words[2]})
else:
    name, kind, value = words
    serial = ask("GET", f"/{account}/dns")["serial"]
    ask("POST", f"/{account}/dns/records", {**change, "expected_serial": serial, "name": name, "type": kind, "ttl": 300, "values": [value]})
PY
}
# seen TYPE NAME: what the panel's resolver answers, asked where the panel
# runs, which has an /etc/resolv.conf of its own.
seen() { nsenter -t "$(pgrep -x sifruno | head -1)" -m -- dig +short +time=5 +tries=2 "$1" "$2" | sort | paste -sd ' ' -; }

# no_denials: SELinux denied nothing to what is ours since the proof began,
# nor to systemd what it was to take from a service (mailCopyWire).
no_denials() {
  local all denials
  # shellcheck disable=SC2046 # a date and a time
  if ! all="$(LC_ALL=C ausearch --input-logs -m AVC,USER_AVC -ts $(kept started) 2>&1)" && ! grep -qF '<no matches>' <<<"$all"; then
    # It answers 1 also when it cannot search.
    fail "the audit log is searched for what SELinux denied: $(tail -1 <<<"$all")"
    return
  fi
  denials="$(grep 'denied' <<<"$all" | grep -E 'stalwart|sifruno|hostbroker|tcontext=[a-z_]+:system_r:(initrc|unconfined_service)_t')"
  [ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
  check "SELinux is enforcing, and denied nothing to the mail server, the broker or sifruno-mailcopy" test "$(getenforce)/$denials" = "Enforcing/"
}

# nowhere: none of the secrets in $WORK/secrets is where it may not be. The
# mail server's own database is left out: keeping the hashes is its work. So is
# the file that a backup file's hashes wait in while it is connected, which is
# not in the broker's state: an update keeps copies of that.
# shellcheck disable=SC2329 # called by the parts below
nowhere() {
  local dir places=() hashes
  dir="$(kept dir)"
  hashes="$(find "$UNPACKED" -mindepth 2 -maxdepth 2 -name shadow 2>/dev/null)"
  if [ -n "$hashes" ]; then
    check "the hashes of the backup file are in one file, which is root's alone" test "$(kept mode) $(stat -c '%U:%G %a' "$hashes")" = "file root:root 600"
    mapfile -d '' places < <(find "$UNPACKED" -type f -size +0 ! -path "$hashes" -print0)
  fi
  check "the search finds the hashes where they are, on the old server" bash -c "podman exec $CTR cat '/home/$(kept user)/etc/$(kept domain)/shadow' | grep -qFf '$WORK/secrets'"
  absent "no password and no hash is in the broker's state" "$WORK/secrets" "$STATE" "${places[@]}" /run/sifruno-broker /etc/sifruno
  absent "nor in the panel's state and log" "$WORK/secrets" "$dir"
  absent "nor in the journal and the logs, the mail server's too" "$WORK/secrets" journal /var/log
  absent "nor in a temporary file" "$WORK/secrets" /tmp /var/tmp
  absent "nor in what the old server logged" "$WORK/secrets" old-log
}

case "${1:-}" in
  start)
    dir="$2"
    port="$3"
    mode="${4:-}"
    rm -rf -- "$WORK"
    install -d -m 0700 "$WORK" "$WORK/old"
    printf '%s' "$mode" > "$WORK/mode"
    echo "# guest: $(cat /etc/almalinux-release), SELinux $(getenforce), $(rpm -q openlitespeed podman openssh-clients | paste -sd ' ')"
    if [ -z "$(mail_host)" ] || ! systemctl is-active --quiet stalwart; then
      fail "the mail server runs: run proof.sh email first, it sets it up"
      exit 1
    fi
    if ! systemctl is-active --quiet pdns; then
      fail "PowerDNS runs: run proof.sh dns first, it installs it"
      exit 1
    fi
    # In the form that ausearch takes in this locale (no_denials).
    LC_ALL=C date '+%x %X' > "$WORK/started"
    step "The stand-in for the old server"
    # An installed Sifruno holds the broker's state and socket: it is
    # stopped for the proof and started again by finish.
    for unit in sifruno.service sifruno-broker.service; do
      if systemctl is-active --quiet "$unit"; then echo "$unit" >> "$WORK/installed"; systemctl stop "$unit"; fi
    done
    run="$(date +%s)"
    run="${run: -5}"
    printf '%s' "$dir" > "$WORK/dir"
    printf '%s' "$port" > "$WORK/port"
    printf 'mm%s' "$run" > "$WORK/user"
    printf 'mm%s.proof.test' "$run" > "$WORK/domain"
    lock='!!' part=first wanted=2000
    if [ "$mode" = file ]; then lock='*LOCKED*' part=few wanted=201; fi
    standin "$WORK/old" "$(kept user)" "$(kept domain)" "second-$(kept domain)" "$lock"
    # What is searched for: the hashes, and the passwords but the one that
    # is a common word, which other files may hold.
    cat "$WORK/old/info.hash" "$WORK/old/sales.hash" "$WORK/old/info" > "$WORK/secrets"
    { echo; bare "$WORK/old/former.hash"; } >> "$WORK/secrets"
    # And the token in the command of the forwarder to a program.
    { cat "$WORK/old/token"; echo; } >> "$WORK/secrets"
    : > "$WORK/deleted"
    open_moves | LC_ALL=C sort > "$WORK/open-before"
    echo "  connections of earlier runs that are still open: $(wc -l < "$WORK/open-before")"

    podman rm -f "$CTR" >/dev/null 2>&1
    podman pull -q "$IMAGE" >/dev/null 2>&1
    check "the stand-in's base image is the pinned digest" test "$(podman image inspect -f '{{.Digest}}' "$IMAGE" 2>/dev/null)" = "${IMAGE#*@}"
    # AUDIT_WRITE and this server's own trust store: see migrate-cpanel.guest.sh.
    podman run -d --name "$CTR" --cap-add AUDIT_WRITE --hostname cpanel-standin "$IMAGE" sleep infinity >/dev/null
    tar -C /etc/pki/ca-trust/source/anchors --exclude 'sifruno-proof-*' -cf - . |
      podman exec -i "$CTR" tar -xf - -C /etc/pki/ca-trust/source/anchors && in_ctr "update-ca-trust extract"
    in_ctr "dnf -y -q install openssh-server rsync httpd cronie procps-ng findutils python3 >/dev/null 2>&1; install -d -m 0755 /etc/standin"
    for file in accounts pops.json list_{forwarders,default_address,domain_forwarders,auto_responders,lists}.json shadow whmapi1 uapi no-ssh setup.sh; do podman cp "$WORK/old/$file" "$CTR:/etc/standin/$file"; done
    check "the stand-in has its account, website, mailboxes and sshd" in_ctr "bash /etc/standin/setup.sh"
    echo "  info: $(old_mail info "$part"); sales: $(old_mail sales first)"
    have="$(in_ctr "cd /home/$(kept user)/mail/$(kept domain) && for box in info sales; do find \$box -type f \\( -path '*/cur/*' -o -path '*/new/*' \\) | wc -l; done" | paste -sd ' ')"
    check "with $wanted old messages for info, and 4 for sales" test "$have" = "$wanted 4"
    [ "$mode" != file ] || check "and with forwarders, a second domain's mail and its own as a backup file has them" file_standin
    podman inspect -f '{{.NetworkSettings.IPAddress}}' "$CTR" | tr -d '\n' > "$WORK/address"
    [ "$mode" != whm ] || whm_standin
    in_ctr "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub" | awk '{printf "%s", $2}' > "$WORK/fingerprint"
    # The old site is reached by its domain, as DNS would reach it.
    echo "$(kept address) $(kept domain) www.$(kept domain) # sifruno-mail-proof" >> /etc/hosts
    check "the old website answers" bash -c "curl -s --max-time 20 'http://$(kept domain)/' | grep -q 'Moved with its mailboxes'"

    step "The broker and the panel"
    install -d -o root -g root -m 0755 "${HELPER%/bin/*}" "${HELPER%/*}"
    [ -e "$HELPER" ] || touch "$WORK/helper"
    install -o root -g root -m 0755 "$BIN/sifruno-mailcopy" "$HELPER"
    restorecon "$HELPER" 2>/dev/null
    start_broker
    check "the broker runs" test -S "$SOCKET"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
    restorecon -R "$dir" 2>/dev/null
    # The panel's own /etc/resolv.conf asks this server's PowerDNS first, as
    # the world does once the domain's name servers are this server's. It
    # refuses names of other zones, which the VM's resolver then answers.
    { echo "nameserver 127.0.0.1"; cat /etc/resolv.conf; } > "$WORK/resolv.conf"
    # And its own /etc/hosts gives the mail host the server's public address,
    # as DNS would. Nothing connects to it: the mail programs of this proof
    # and the broker are not in this mount namespace.
    { grep -vwF "$(mail_host)" /etc/hosts; echo "$ADDRESS $(mail_host)"; } > "$WORK/hosts"
    check "the panel answers, with the mail host $(mail_host)" start_panel
    # Every process and control group of this server, the stand-in's too,
    # every two seconds or so until the mailboxes are made: without a pause
    # that took one of the emulated VM's two CPUs.
    setsid nohup bash -c 'while :; do ps -eo args; systemd-cgls --no-pager -l; sleep 1.5; done' > "$WORK/samples" 2>/dev/null < /dev/null &
    echo "$!" > "$WORK/sampler"
    step
    ;;
  fact)
    case "${2:-}" in user | domain | address | fingerprint | certificate | token) kept "$2" ;; *) exit 2 ;; esac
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
    bare "$WORK/old/former.hash" > "$WORK/bare"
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
    absent "no password and no hash was in a process's arguments or in systemd-cgls" "$WORK/secrets" "$WORK/samples"
    nowhere

    check "each mailbox has a key for its old mail, root's alone" test "$(stat -c '%U:%G %a' "$STATE/mailmove/$id"/{info,sales,former}/key 2>/dev/null | sort -u)" = "root:root 600"
    for name in info sales former; do keep_key "$id" "$name"; done
    cp "$WORK/key-info" "$WORK/copy-key"
    did="$(client add "info@$domain" "$WORK/copy-key" --subject "an old message")"
    echo "  with that key: $did"
    check "the key can add a message, and neither read nor delete one" test "$did" = "add OK, read refused, delete refused"
    refused "it cannot send mail" client submit "info@$domain" "$WORK/copy-key" "sales@$domain"
    check "the person sees the added message" bash -c "grep -qF 'an old message' <<<\"\$0\"" "$(client read "info@$domain" "$WORK/old/info")"
    check "with the person's own password the same three work" test "$(client add "info@$domain" "$WORK/old/info" --subject "a newer message")" = "add OK, read OK, delete OK"
    absent "the key is in no process's arguments and in no log" "$WORK/copy-key" "$WORK/samples" journal "$(kept dir)" /var/log
    no_denials
    ;;
  copied)
    id="$2"
    step "What came of info, whose links and pipe look like messages"
    drive "$id" "$3" state > "$WORK/driven"
    if [ "$(fact 1 state)" != "done" ]; then
      # Without the page's copy the proof goes on, with one of its own.
      echo "  the page did not copy it to the end; copied now: $(drive "$id" "$3" end)"
    fi
    box="/home/$(kept user)/mail/$(kept domain)/info"
    check "the old mailbox has a link to /etc/shadow, one to /etc and a pipe" in_ctr "test -L $box/cur/1766570001.M1P9.old:2,S -a -L $box/.Etc -a -p $box/cur/1766570002.M2P9.old:2,S"
    same info 2
    ask "$id/mail-move/report/info" > "$WORK/report"
    check "the report names two: one over 50 MB, one that the mail server does not take" python3 -c '
import json, sys
left = json.load(open(sys.argv[1]))["not_copied"]
assert sorted(m["reason"] for m in left) == ["refused", "too_large"]
assert all(set(m) == {"folder", "date", "bytes", "reason"} for m in left)' "$WORK/report"
    step "What came of sales, with mail in Junk, and of former, which had none"
    [ "$(kept mode)" != file ] || only_named "$id"
    same sales 1
    same former 0
    step
    ;;
  cut-off)
    id="$2"
    connection="$3"
    site_user="$(ask "" | python3 -c 'import json,sys; print(next(a["username"] for a in json.load(sys.stdin)["items"] if a["id"]==sys.argv[1]))' "$id")"
    step "Stop, while 1,500 more messages are copied"
    check "no copy runs" test -z "$(units)"
    # The broker answers one request at a time from its records, and its list of
    # accounts looks at each website's folders. The panel asks for that list
    # while the time of the answers is taken, so websites that another proof left
    # here make them slower.
    echo "  websites on this server: $(ask "" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["items"]))')"
    old_mail info more
    watch_program
    php_looks "$site_user" "$id"
    drive "$id" "$connection" stop | tee "$WORK/driven" | sed 's/^/  /'
    check "it was met in the middle" test "$(fact 1 met)" = True
    check "a question for the state took under a second meanwhile" under "$(fact 1 slowest_get)" 1
    check "after Stop the program was gone within 10 s" under "$(fact 2 gone)" 10
    check "and its unit" test -z "$(units)"
    check "the copy says that it was asked to" test "$(fact 2 stopped.state)/$(fact 2 stopped.problem)" = stopped/asked
    check "and nothing was added after it" test "$(fact 2 later)" = True

    step "Copying again, and the broker is killed meanwhile"
    broker="$(systemctl show -P MainPID sifruno-broker-proof)"
    drive "$id" "$connection" leave > "$WORK/driven"
    kill -KILL "$broker"
    sed 's/^/  /' "$WORK/driven"
    check "it was met in the middle, with its program" test "$(fact 1 met)/$(fact 1 programs)" = True/1
    for _ in $(seq 40); do [ -n "$(units)" ] || break; sleep 0.25; done
    check "the program and its unit do not outlive the broker" test -z "$(units)"
    start_broker
    check "the broker is back" test -S "$SOCKET"
    drive "$id" "$connection" state > "$WORK/driven"
    sed 's/^/  /' "$WORK/driven"
    check "the copy says that it was interrupted" test "$(fact 1 state)/$(fact 1 problem)" = stopped/interrupted
    check "and its stage is empty" test ! -e "$STATE/mailmove/$id/info/stage"
    drive "$id" "$connection" end | tee "$WORK/driven" | sed 's/^/  /'
    check "copied again it is done, but for the two" test "$(fact 1 state)/$(fact 1 found)/$(fact 1 copied)/$(fact 1 not_copied)" = done/3500/3498/2
    kill "$(kept watcher)" "$(kept looker)" 2>/dev/null
    same info 2

    step "Who read the old mail, and who could not"
    check "sifruno-mailcopy ran as a user of its own, in a unit of its own, with no more than it needs" program_facts "$id"
    program_facts "$id" 2>&1 | sed 's/^/  /'
    seen="$(sort "$WORK/php" | uniq -c | sed 's/^ */  /')"
    echo "  a PHP script of the website, while the program ran:"
    printf '%s\n' "$seen" | cut -c1-300 | head -5 | sed 's/^/  /'
    check "the script ran as the website's user" test "$(stat -c %U "/home/$site_user/public_html/sifruno-proof.out")" = "$site_user"
    check "and saw neither the stage nor the unit's folder nor into the program" test "$(sort -u "$WORK/php")" = "looked and saw: nothing"
    # shellcheck disable=SC2016 # the shell that check starts expands them
    check "on this server the unit's folder holds nothing" bash -c '[ ! -e /run/sifruno-mail ] || { held="$(ls -A /run/sifruno-mail)" && [ -z "$held" ]; }'
    rm -f "/home/$site_user/public_html/sifruno-proof.php" "/home/$site_user/public_html/sifruno-proof.out"
    absent "the copy key is not in the program's arguments or environment, nor in any log" "$WORK/copy-key" "$WORK/program" journal "$(kept dir)" /var/log
    nowhere
    no_denials
    step
    ;;
  new-mail)
    id="$2"
    domain="$(kept domain)"
    step "A message comes to info and one to former on the old server, and one that was copied is deleted here"
    # It is one of the inbox's that the old server still has.
    grep '^INBOX' "$WORK/info.old" | cut -f 2 > "$WORK/inbox"
    imap_as "info@$domain" "$WORK/old/info" "$WORK/inbox" > "$WORK/deleted" <<'PY' || fail "a mail program deletes a message"
old = set(open(sys.argv[4]).read().split())
box.select("INBOX")
for uid in box.uid("SEARCH", "ALL")[1][0].split():
    digest = hashlib.sha256(box.uid("FETCH", uid, "(BODY.PEEK[])")[1][0][1]).hexdigest()
    if digest in old:
        # This one alone: another may still have the mark of "client add".
        box.uid("STORE", uid, "+FLAGS", "(\\Deleted)")
        box.uid("EXPUNGE", uid)
        print(digest)
        break
box.logout()
PY
    check "a mail program deleted one message that was copied" test "$(grep -cE '^[0-9a-f]{64}$' "$WORK/deleted")" = 1
    client dump "info@$domain" "$WORK/old/info" > "$WORK/info.here"
    check "the mailbox is read here again" test "$(tail -1 "$WORK/info.here")" = end
    absent "it is gone here" "$WORK/deleted" "$WORK/info.here"
    old_list info > "$WORK/info.old"
    check "and is still on the old server" grep -qFf "$WORK/deleted" "$WORK/info.old"
    date +%s > "$WORK/since"
    sleep 1
    echo "  on the old server, for info: $(old_mail info late), and for former: $(old_mail former late)"
    for name in info sales former; do check "the copy key of $name still opens the mailbox" key_opens "$name"; done
    step
    ;;
  brought)
    id="$2"
    step "What the copy after that brought"
    ask "$id/mail-move" > "$WORK/brought"
    # A backup file goes up to its newest message, and says nothing of a time.
    until="up to a time after the new mail came"
    [ "$(kept mode)" != file ] || until="and the date of the newest message in the file, not up to when all is here"
    # former had no mail at its first copy, so all it has now is new.
    for expected in "info $3" "former $3" "sales 0"; do
      read -r name added <<<"$expected"
      check "$name: it is done, and says that it added $added since a copy before, $until" python3 -c '
import datetime, json, sys
copy = next(m for m in json.load(open(sys.argv[1]))["mailboxes"] if m["name"] == sys.argv[2])["copy"]
file, added = sys.argv[5] == "file", int(sys.argv[3])
at = datetime.datetime.strptime(copy["newest" if file else "up_to"][:19] + "+0000", "%Y-%m-%dT%H:%M:%S%z").timestamp()
assert copy["state"] == "done" and copy["added"] == added and copy["later"] is True
assert (at >= int(open(sys.argv[4]).read())) == (added > 0 or not file)
assert copy.get("from_file", False) == file and ("up_to" in copy) != file' "$WORK/brought" "$name" "$added" "$WORK/since" "$(kept mode)"
    done
    python3 -c 'import json, sys; [print("  " + m["name"] + ": " + json.dumps(m.get("copy"))) for m in json.load(open(sys.argv[1]))["mailboxes"]]' "$WORK/brought"
    same info 2
    same former 0
    absent "the message that was deleted here did not come back" "$WORK/deleted" "$WORK/info.here"
    step
    ;;
  old-dns)
    id="$2"
    domain="$(kept domain)"
    step "The domain's zone is on this server, and its mail goes to the old one"
    check "the broker makes the zone" zone "$id" make "$NS1" "$NS2" "$ADDRESS"
    check "with the old server's mail server in it" zone "$id" set mail A "$(kept address)"
    check "which gets the domain's mail" zone "$id" set @ MX "10 mail.$domain"
    step
    ;;
  mx)
    domain="$(kept domain)"
    case "${2:-}" in old) want="mail.$domain" ;; here) want="$(mail_host)" ;; *) exit 2 ;; esac
    now="$(seen MX "$domain")"
    echo "  the panel's resolver says: $domain MX $now; mail.$domain A $(seen A "mail.$domain")"
    check "for the panel's resolver $want is the domain's only mail server" test "$now" = "10 $want."
    if [ "$2" = old ]; then check "which is the old server" test "$(seen A "mail.$domain")" = "$(kept address)"; fi
    ;;
  finished)
    id="$2"
    step "What is left once the move is finished"
    ask "$id/mail-move" > "$WORK/finished"
    check "the broker says of all three that the move is over" python3 -c '
import json, sys
boxes = json.load(open(sys.argv[1]))["mailboxes"]
assert sorted(m["name"] for m in boxes) == ["former", "info", "sales"]
assert all(m["finish"] == "done" and "copy_until" not in m for m in boxes)' "$WORK/finished"
    for name in info sales former; do
      check "the mail server refuses the copy key of $name" key_refused "$name"
      echo "    it says: $(tail -1 "$WORK/said")"
    done
    echo "  the broker keeps: $(cd "$STATE/mailmove/$id" 2>/dev/null && find . -mindepth 1 -type f | sort | paste -sd ' ' -)"
    check "the broker keeps the reports of the copies, and nothing else" test "$(cd "$STATE/mailmove/$id" && find . -mindepth 2 | sort | paste -sd ' ' -)" = "./former/copy ./info/copy ./sales/copy"
    absent "no copy key is anywhere in its state, in the panel's or in a log" "$WORK/keys" "$STATE" "$(kept dir)" /var/log journal
    ask "$id/mail-move/report/info" > "$WORK/report"
    check "the report still names the two that were not copied" python3 -c '
import json, sys
assert sorted(m["reason"] for m in json.load(open(sys.argv[1]))["not_copied"]) == ["refused", "too_large"]' "$WORK/report"
    [ "$(kept mode)" != file ] || only_named "$id"
    drive "$id" "$3" try > "$WORK/driven"
    check "nothing can be copied into it any more" test "$(fact 1 status)/$(fact 1 error)" = 409/mail_copy_not_ready
    cut_loose "$3"
    same info 2
    same sales 1
    same former 0
    nowhere
    no_denials
    step
    ;;
  another)
    # Only its name goes to the standard output.
    domain="$(kept domain)"
    user="$(kept user)"
    head -c 18 /dev/urandom | base64 | tr -d '/+=\n' > "$WORK/old/desk"
    openssl passwd -6 -stdin < "$WORK/old/desk" > "$WORK/old/desk.hash"
    # Each on a line of its own, and no empty line, which is everywhere.
    [ -z "$(tail -c 1 "$WORK/secrets")" ] || echo >> "$WORK/secrets"
    { cat "$WORK/old/desk.hash" "$WORK/old/desk"; echo; } >> "$WORK/secrets"
    python3 - "$WORK/old/pops.json" "desk@$domain" <<'PY'
import json, sys
pops = json.load(open(sys.argv[1]))
pops["result"]["data"].append({"email": sys.argv[2], "login": sys.argv[2], "_diskused": "4096", "_diskquota": 0, "suspended_login": 0, "suspended_incoming": 0})
json.dump(pops, open(sys.argv[1], "w"))
PY
    { podman cp "$WORK/old/pops.json" "$CTR:/etc/standin/pops.json" &&
      in_ctr "for folder in cur new tmp; do install -d -o $user -g $user -m 0750 /home/$user/mail/$domain/desk/\$folder; done; chown $user:$user /home/$user/mail/$domain/desk" &&
      printf 'desk:%s:20812::::::\n' "$(cat "$WORK/old/desk.hash")" | podman exec -i "$CTR" sh -c "cat >> /home/$user/etc/$domain/shadow" &&
      old_mail desk desk; } >&2 || exit 1
    echo desk
    ;;
  another-copied)
    id="$2"
    step "The mailbox that was brought after the others were finished"
    check "a mail program signs in as desk with the old password" client read "desk@$(kept domain)" "$WORK/old/desk"
    same desk 0
    check "it has a copy key" test -s "$STATE/mailmove/$id/desk/key"
    keep_key "$id" desk
    check "which opens it" key_opens desk
    drive "$id" "$3" try > "$WORK/driven"
    check "with the same connection nothing goes into info, whose move is over" test "$(fact 1 status)/$(fact 1 error)" = 409/mail_copy_not_ready
    check "and its copy key is still refused" key_refused info
    same info 2
    nowhere
    step
    ;;
  forwarded)
    domain="$(kept domain)"
    step "Mail to the forwarders and the default address that came along"
    refused "no message has left for the second domain, which is not here" left_for "old@second-$domain" 0
    for name in team all sales robot gone partner nobody-has-this; do
      check "a message from outside to $name@$domain is taken in" client deliver someone@outside.example.org "$name@$domain" --subject "proof for $name"
    done
    for name in team all; do
      check "$name reaches info and sales, as on the old server" test "$(got info "proof for $name") $(got sales "proof for $name")" = "yes yes"
    done
    check "an address that does not exist reaches info, the old server's default address" test "$(got info "proof for nobody-has-this")" = yes
    check "and info alone" test "$(got sales "proof for nobody-has-this" 5)" = no
    check "so does the one that ran a program there, as the page said" test "$(got info "proof for robot")" = yes
    check "and gone, which the old server refuses, as the page said" test "$(got info "proof for gone")" = yes
    check "partner passes its mail on, out of this server" left_for "old@second-$domain"
    check "sales, a mailbox that passed its mail on there, keeps it to itself here" test "$(got sales "proof for sales") $(got info "proof for sales" 5)" = "yes no"
    asked="$(in_ctr "cut -d ' ' -f 2,3 /var/log/uapi-proof.log" | sort -u | paste -sd , -)"
    echo "  the old server's uapi was asked for: $asked"
    check "the old server's uapi was asked for lists alone, the forwarders among them" bash -c "[[ ',$asked,' == *',Email list_forwarders,'* ]] && test \"\$(tr , '\n' <<<'$asked' | grep -cv ' list_')\" = 0"
    nowhere
    no_denials
    step
    ;;
  restart)
    step "The panel is ended and started again"
    pkill -x sifruno
    for _ in $(seq 60); do pgrep -x sifruno >/dev/null || break; sleep 0.5; done
    check "it ended" bash -c '! pgrep -x sifruno'
    check "and answers again" start_panel
    step
    ;;
  signed-in)
    check "the old server's root has one key of Sifruno's, that of the connection" test "$(in_ctr "grep -o 'sifruno-migration-.*' /root/.ssh/authorized_keys")" = "sifruno-migration-$2"
    ;;
  asked)
    step "What the old server's WHM was asked for"
    in_ctr "sort /var/log/whm-standin.log | uniq -c; cut -d ' ' -f 2,3 /var/log/uapi-proof.log | sort | uniq -c" | sed 's/^/  /'
    check "for the domain's owner, and for the mailboxes and the forwarders by way of uapi_cpanel" in_ctr "grep -qx domainuserdata /var/log/whm-standin.log && grep -qx uapi_cpanel /var/log/whm-standin.log && grep -q 'Email list_pops_with_disk' /var/log/uapi-proof.log && grep -q 'Email list_forwarders' /var/log/uapi-proof.log"
    check "it was given two of Sifruno's keys, one for the website and one for its mailboxes" test "$(in_ctr "grep -cx importsshkey /var/log/whm-standin.log")" = 2
    check "uapi for lists alone" in_ctr "! cut -d ' ' -f 3 /var/log/uapi-proof.log | grep -qv '^list_'"
    check "none of cPanel's tools was run over SSH" in_ctr "test ! -e /var/log/over-ssh.log"
    step
    ;;
  old-server-off)
    step "Nobody can sign in to the old server any more"
    in_ctr "pkill -x sshd"
    check "its SSH port is closed" bash -c "! timeout 5 bash -c '</dev/tcp/$(kept address)/22' 2>/dev/null"
    step
    ;;
  backup) make_backup ;;
  unpacked)
    folder="$UNPACKED/$3"
    user="$(kept user)"
    step "What the broker took out of the backup file"
    echo "  $(cd "$folder" && find . -mindepth 1 -maxdepth 1 | sort | paste -sd ' ' -), $(du -sh "$folder" | cut -f 1) in all"
    check "the domain's mail, its hashes and its forwarders, and not the file" test "$(cd "$folder" && find . -mindepth 1 -maxdepth 1 | sort | paste -sd ' ' -)" = "./forwards.json ./mail ./mail.json ./shadow"
    check "it lies beside the broker's state, which updates keep copies of, in a folder that is root's alone" test "$(stat -c '%U:%G %a' "$UNPACKED")" = "root:root 700" -a ! -e "$STATE/migrate/$3"
    check "files and folders alone, all of them root's and closed to others" test "$(find "$folder" ! \( -user root -group root \( -type d -perm 0700 -o -type f -perm 0600 -o -type f -perm 0400 -size 0 \) \) 2>&1 | wc -l)" = 0
    for name in info sales former; do
      count="find $name -type f \( -path '*/cur/*' -o -path '*/new/*' \) | wc -l"
      old="$(in_ctr "cd /home/$user/mail/$(kept domain) && $count")"
      check "$name: a file for each of the $old messages of the old server" test "$old" = "$(cd "$folder/mail" && bash -c "$count" 2>/dev/null)"
    done
    twice="info/.Caf&AOk-/cur/1766570003.M3P9.old:2,"
    check "one of them is one file with two names on the old server: somebody copied it to another folder" test "$(in_ctr "stat -c %h '/home/$user/mail/$(kept domain)/$twice'")" = 2
    check "and it came with both" test "$(find "$folder/mail/info/.Sent/cur" -samefile "$folder/mail/$twice" | wc -l)" = 1
    check "so is one that info and sales share" test "$(in_ctr "stat -c %h '/home/$user/mail/$(kept domain)/$SHARED'")" = 2
    check "and it came into both mailboxes" test "$(find "$folder/mail/info/.Drafts/cur" -samefile "$folder/mail/$SHARED" | wc -l)" = 1
    check "and one that sales shares with a mailbox of the second domain" test "$(in_ctr "stat -c %h '/home/$user/mail/$(kept domain)/$ONLY_NAMED'")" = 2
    check "of which an empty file has the name, and there is no other such file" test "$(cd "$folder/mail" && find . -perm 0400 -size 0)" = "./$ONLY_NAMED"
    printf 'kept with the second domain\nkept with the account\n' > "$WORK/others"
    podman cp "$WORK/others" "$CTR:/tmp/others"
    check "the old server has mail of a second domain, under two names, and of the account itself" test "$(in_ctr "grep -rlFf /tmp/others /home/$user/mail | wc -l")" = 3
    absent "none of it was taken" "$WORK/others" "$STATE" "$UNPACKED"
    absent "nor the hash of the second domain's mailbox" "$WORK/old/second.hash" "$STATE" "$UNPACKED"
    nowhere
    step
    ;;
  nothing-kept)
    step "What is left of the backup file"
    # An upload that was cut off ends here a moment later than on the page.
    for _ in $(seq 20); do [ -n "$(new_moves)" ] || break; sleep 1; done
    check "the broker keeps nothing of any connection of this run" test -z "$(new_moves)"
    echo '@outside.example.org' > "$WORK/senders"
    podman cp "$WORK/senders" "$CTR:/tmp/senders"
    check "the search finds who wrote the old mail, on the old server" in_ctr "grep -rqFf /tmp/senders /home/$(kept user)/mail"
    absent "no old message is in the broker's state, the panel's or a temporary file" "$WORK/senders" "$STATE" "$UNPACKED" "$(kept dir)" /tmp /var/tmp
    nowhere
    step
    ;;
  disconnected)
    domain="$(kept domain)"
    cut_loose "$2"
    check "the mailboxes still open with the old passwords" bash -c "$(declare -f client mail_host); BIN=$BIN; client read info@$domain $WORK/old/info && client read sales@$domain $WORK/old/sales"
    ;;
  deleted)
    check "the keys for the old mail went with the website" test ! -e "$STATE/mailmove/$2"
    refused "and nobody signs in any more" client read "info@$(kept domain)" "$WORK/old/info"
    nowhere
    ;;
  finish)
    for one in sampler watcher looker; do [ ! -s "$WORK/$one" ] || kill "$(kept "$one")" 2>/dev/null; done
    pkill -x sifruno
    systemctl stop sifruno-broker-proof 2>/dev/null
    [ ! -e "$WORK/helper" ] || rm -f "$HELPER"
    podman rm -f "$CTR" >/dev/null 2>&1
    sed -i '/ # sifruno-mail-proof$/d' /etc/hosts
    if [ -s "$WORK/installed" ]; then xargs systemctl start < "$WORK/installed"; fi
    rm -rf -- "$WORK"
    ;;
  *)
    echo "usage: migrate-mail.guest.sh start DIR PORT [whm|file] | fact NAME | old-root | mail ID | copied ID CONNECTION | cut-off ID CONNECTION | new-mail ID | brought ID ADDED | old-dns ID | mx old\|here | finished ID CONNECTION | another | another-copied ID CONNECTION | forwarded ID | disconnected ID | deleted ID | restart | signed-in CONNECTION | asked | old-server-off | backup | unpacked ID CONNECTION | nothing-kept | finish" >&2
    exit 2
    ;;
esac
exit "$((fails > 0))"
