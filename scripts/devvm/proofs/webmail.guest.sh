#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh webmail copies it in).
#   webmail.guest.sh start DIR        run the installer's webmail step twice, start the broker with
#                                     --webmail-host, make two websites with two mailboxes each
#   webmail.guest.sh mail DIR         what a mail program sees of the mail sent in the browser; the logs
#   webmail.guest.sh limit DIR        the limit on wrong passwords, one by one and 20 at once; it
#                                     leaves the limit reached
#   webmail.guest.sh rewind DIR       move the counted tries back in time, as if a day had passed
#   webmail.guest.sh certificate DIR  the broker replaces the mail host's certificate
#   webmail.guest.sh foreign DIR      webmail is given another certificate than the mail server shows
#   webmail.guest.sh own DIR          and the right one again
#   webmail.guest.sh clean DIR        the daily clean-up, by hand
#   webmail.guest.sh delete DIR       delete the mailbox info of the first website
#   webmail.guest.sh again DIR        and make it again with another password
#   webmail.guest.sh late DIR         the first owner's session is saved again after that
#   webmail.guest.sh check DIR        what the web must not serve, turning email off, secrets, SELinux
#   webmail.guest.sh finish DIR       put the server back, remove DIR
# Run proof.sh email first: it installs Stalwart for mail.proof.test. The
# steps from mail to late are run by webmail.qa.mjs between its own. DIR
# holds the mailboxes' passwords, made on the host. The installer's step is
# this release's install.sh, in /opt/sifruno-proof/install with the files it
# needs beside it. No mail leaves the VM. Prints PASS/FAIL per check; fails
# when one of them did.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
INSTALL=$BIN/install/install.sh
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
HOST=mail.proof.test
PANEL_HOST=panel.proof.test
MAILPEM=/etc/stalwart/tls/mail.pem
WEBMAIL=/usr/local/lib/sifruno/webmail
SETTINGS=/etc/sifruno/webmail
PINNED=$SETTINGS/mail-cert.pem
DATA=/var/lib/sifruno-webmail
ACME=/var/lib/sifruno-acme
CLEAN=sifruno-webmail-clean
# Wrong passwords one visitor may try in 15 minutes.
LIMIT=10
# Every program started on the server, with its arguments.
AUDIT_RULE=("always,exit" -F arch=b64 -S execve -k sifruno-webmail-proof)
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
# refused WHAT WORDS COMMAND...: the command is refused, saying WORDS.
refused() {
  local what="$1" words="$2" out
  shift 2
  if out="$("$@" 2>&1)"; then
    fail "$what (it was accepted)"
  elif grep -qF -- "$words" <<<"$out"; then
    pass "$what: $(tail -1 <<<"$out")"
  else
    fail "$what (it said: $(tail -1 <<<"$out"))"
  fi
}
done_now() { exit "$((fails > 0))"; }
# within SECONDS COMMAND...: the command succeeds before that many seconds.
within() {
  local until=$((SECONDS + $1))
  shift
  while ! "$@" >/dev/null 2>&1; do
    [ "$SECONDS" -lt "$until" ] || return 1
    sleep 1
  done
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
field() { python3 -c "import json,sys; print(json.load(sys.stdin)$1)"; }
client() { python3 "$BIN/email.client.py" --host "$HOST" "$@"; }
listening() { ss -Hlnt "sport = :$1" | awk '{print $4}' | sort | paste -sd ' ' -; }
port_open() { [ -n "$(listening "$1")" ]; }
mail_answers() { within 120 port_open 18054 && within 120 port_open 993; }
# ols_test: OpenLiteSpeed's config test ran, did not end with 2 (an error) and
# names nothing of Sifruno in one; prints those lines. It ends with 1 when it
# said anything at all.
ols_test() {
  local said code=0
  said="$("$LSWS/bin/openlitespeed" -t 2>&1)" || code=$?
  said="$(grep -F '[ERROR]' <<<"$said" | grep -iE 'sifruno|webmail')"
  [ -z "$said" ] || sed 's/^/  openlitespeed -t: /' <<<"$said"
  [ "$code" -lt 2 ] && [ -z "$said" ]
}
http() { curl -s --max-time 120 --resolve "$HOST:80:127.0.0.1" "$@"; }

# shown PORT [NAME]: the SHA-256 of the certificate the port shows for NAME.
shown() { python3 "$BIN/email.client.py" --host "${2:-$HOST}" certificate --port "$1" 2>/dev/null; }
# leaf FILE: the SHA-256 of a file's first certificate.
leaf() { openssl x509 -in "$1" -outform der 2>/dev/null | sha256sum | cut -d' ' -f1; }
# key_pin FILE: the SHA-256 of its key, as curl and Chromium are told to trust it.
key_pin() { openssl x509 -in "$1" -noout -pubkey | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | base64; }
# visit PATH [CURL OPTION...]: webmail over https, from a server that has the
# key of one of this run's two certificates and from no other.
visit() {
  local path="$1"
  shift
  curl -sS --path-as-is --max-time 120 -k --pinnedpubkey "$(cat "$dir/pins")" --resolve "$HOST:443:127.0.0.1" "$@" "https://$HOST$path"
}
sign_in_page() { grep -qF 'id="rcmloginpwd"' <<<"$(visit /)"; }

# open_page JAR: opens the sign-in page in a browser session of its own and
# keeps the word its form sends back.
open_page() {
  rm -f -- "$1" "$1.token"
  visit / -c "$1" | grep -o 'name="_token" value="[^"]*"' | head -1 | cut -d'"' -f4 >"$1.token"
  [ -s "$1.token" ]
}
# try JAR ADDRESS PASSWORDFILE [CURL OPTION...]: sends the form of that page;
# prints "in", or what the page says.
try() {
  local answer
  answer="$(visit '/?_task=login' -b "$1" -c "$1" -o "$1.page" -w '%{http_code} %{redirect_url}' \
    -d _task=login -d _action=login -d "_token=$(cat "$1.token")" --data-urlencode "_user=$2" --data-urlencode "_pass@$3" "${@:4}")"
  case "$answer" in
    "302 https://$HOST/"*_task=mail*) echo in ;;
    *) python3 -I -c 'import json, re, sys
said = re.search(r"display_message\((\"(?:[^\"\\]|\\.)*\")", open(sys.argv[1], encoding="utf-8").read())
print(json.loads(said.group(1)) if said else "no message, only " + sys.argv[2])' "$1.page" "$answer" 2>/dev/null || echo "no page, only $answer" ;;
  esac
}
sign_in() { # sign_in ADDRESS PASSWORDFILE
  local jar="$dir/work/one"
  open_page "$jar" && try "$jar" "$1" "$2"
}
signs_in() { [ "$(sign_in "$1" "$2")" = in ]; }
# A refusal names the minutes left, which go down.
alike() { sed 's/[0-9]\+/N/g' <<<"$1"; }

# journal OPTION...: the journal since this run began, each record with all its
# fields: Stalwart writes an address in a field of its own.
journal() {
  journalctl --sync
  journalctl --since "$(cat "$dir/since")" -o verbose --all --no-pager "$@"
}
# named ADDRESS: how many lines of the mail server's journal name it. Each
# sign-in it accepts adds at least one.
named() { journal -u stalwart | grep -cF -- "$1"; }

# data FILE SQL [VALUE...]: runs SQL in one of webmail's databases as
# webmail's user, so that no file beside it becomes root's.
data() {
  local file="$1"
  shift
  runuser -u sifwebmail -- python3 -I -c 'import sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=30)
for row in db.execute(sys.argv[2], sys.argv[3:]):
    print(*row, sep="\t")
db.commit()' "$file" "$@"
}
BOOK=$DATA/db/roundcube.db
user_id() { data "$BOOK" 'SELECT user_id FROM users WHERE lower(username) = ?' "$1"; }
# kept ID: the rows of every table that belong to a user of webmail.
kept() {
  runuser -u sifwebmail -- python3 -I -c 'import sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=30)
tables = [t for (t,) in db.execute("SELECT name FROM sqlite_master WHERE type = \"table\"") if any(c[1] == "user_id" for c in db.execute(f"PRAGMA table_info({t})"))]
assert "users" in tables and "contacts" in tables
print(sum(db.execute(f"SELECT count(*) FROM {t} WHERE user_id = ?", (sys.argv[2],)).fetchone()[0] for t in tables))' "$BOOK" "$1"
}
# open_sessions ID: the open sessions of a user of webmail, as lines that
# put_back writes into its database again, over what stands there by now: the
# browser goes on with the same cookie on the sign-in page.
open_sessions() {
  runuser -u sifwebmail -- python3 -I -c 'import base64, json, sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=30)
for row in db.execute("SELECT sess_id, expires_at, ip, vars FROM session"):
    if f"user_id|i:{sys.argv[2]};".encode() in base64.b64decode(row[3]):
        print(json.dumps(row))' "$BOOK" "$1"
}
put_back() {
  runuser -u sifwebmail -- python3 -I -c 'import json, sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=30)
rows = [json.loads(line) for line in sys.stdin]
db.executemany("INSERT OR REPLACE INTO session (sess_id, expires_at, ip, vars) VALUES (?, ?, ?, ?)", rows)
db.commit()
print(len(rows))' "$BOOK"
}
# rewind: moves every time in the plugin's database 25 hours back, past the
# longest limit; prints how many. It names no table, so that it does not
# depend on how the plugin keeps them.
rewind() {
  runuser -u sifwebmail -- python3 -I -c 'import sqlite3, sys, time
db, now, moved = sqlite3.connect(sys.argv[1], timeout=30), time.time(), 0
for (table,) in db.execute("SELECT name FROM sqlite_master WHERE type = \"table\" AND name NOT LIKE \"sqlite_%\"").fetchall():
    for column in db.execute(f"PRAGMA table_info(\"{table}\")").fetchall():
        c = f"\"{column[1]}\""
        moved += db.execute(f"UPDATE \"{table}\" SET {c} = {c} - 90000 WHERE typeof({c}) IN (\"integer\", \"real\") AND {c} BETWEEN ? AND ?", (now - 86400, now + 86400)).rowcount
db.commit()
print(moved)' "$DATA/db/signin.db"
}

# revision ID: the website's revision now, which each change of it names.
revision() { drive list | python3 -c 'import json, sys; print(next(x["revision"] for x in json.load(sys.stdin) if x["id"] == sys.argv[1]))' "$1"; }

# php_errors: the errors of webmail's PHP code in its logs. A run looks only at
# those that came since it began: the step foreign makes some on purpose.
php_errors() { cat "$DATA"/logs/*.log.* "$DATA"/logs/*.log 2>/dev/null | grep -E 'PHP (Fatal|Parse|Warning|Error|Notice|Deprecated)'; }

start_broker() { # start_broker FLAG...: this release's broker, until it answers
  systemctl stop sifruno-broker sifruno-broker-proof 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  systemd-run --quiet --unit sifruno-broker-proof --collect \
    "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$ols_user" "$@"
  within 180 drive list
}
installer() { # the installer's webmail step, as main runs it with --email
  # In a bash of its own: in a function called with || or in a check, bash
  # would ignore the errexit that install.sh stops on.
  bash -c 'SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$1"
    EMAIL=yes
    MAIL_HOST="$2"
    step_acme
    step_webmail
    for change in ${CHANGES[@]+"${CHANGES[@]}"}; do echo "  changed: $change"; done' installer "$INSTALL" "$HOST"
}
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
ols_user="${ols_user:-nobody}"

dir="${2:-}"
case "$dir" in
  /var/lib/sifpanel/webmail-?*) ;;
  *) echo "usage: webmail.guest.sh start|mail|limit|rewind|certificate|foreign|own|clean|delete|again|late|check|finish /var/lib/sifpanel/webmail-NAME" >&2; exit 2 ;;
esac
pw="$dir/pw"
if [ -f "$dir/websites" ]; then
  read -r a_id A b_id B <"$dir/websites"
fi

case "${1:-}" in
  start)
    echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  kernel $(uname -r)  SELinux $(getenforce)"
    echo "# $(rpm -q openlitespeed lsphp83 | paste -sd ' ')  $(/usr/local/bin/stalwart --version 2>/dev/null)"
    check "SELinux is enforcing" test "$(getenforce)" = Enforcing
    check "Stalwart runs for $HOST (run proof.sh email first)" bash -c "systemctl is-active --quiet stalwart && openssl x509 -in $MAILPEM -noout -checkhost $HOST | grep -q 'does match'"
    date '+%F %T' >"$dir/since"
    # In the form ausearch takes in this locale.
    LC_ALL=C date '+%x %X' >"$dir/since.audit"
    auditctl -D -k sifruno-webmail-proof >/dev/null 2>&1
    check "the audit log records every program started from now on" auditctl -a "${AUDIT_RULE[@]}"
    install -d -m 0700 "$dir/work"
    # finish starts what ran before, and nothing else.
    for unit in sifruno-broker sifruno; do
      if systemctl is-active --quiet "$unit"; then echo "$unit"; fi
    done >"$dir/running"
    systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
    # Both certificates of this run exist from the start, so that the browser
    # and curl can be told now which two keys to trust, and no other. The
    # third is one the mail server never shows.
    install -m 0600 "$MAILPEM" "$dir/mail.pem.before" # holds the key
    (
      cd "$dir/work" || exit 1
      openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.pem -days 30 -subj "/CN=Webmail proof CA" \
        -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign
      for name in new other; do
        openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$name.key" -out "$name.csr" -subj "/CN=$HOST"
        printf 'subjectAltName=DNS:%s\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' "$HOST" >"$name.ext"
        openssl x509 -req -in "$name.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -days 30 -extfile "$name.ext" -out "$name.pem"
        install -o sifpanel -m 0600 "$name.pem" "$name.key" "$dir"
      done
    ) >/dev/null 2>&1
    check "the proof's certificates are made" test -s "$dir/new.key" -a -s "$dir/other.pem"
    printf 'sha256//%s;sha256//%s' "$(key_pin "$MAILPEM")" "$(key_pin "$dir/new.pem")" >"$dir/pins"

    echo
    echo "## 1. The installer's webmail step"
    ss -Hlnt | awk '{print $4}' | sort -u >"$dir/work/ports.before"
    installer || fail "the installer's webmail step runs"
    ss -Hlnt | awk '{print $4}' | sort -u >"$dir/work/ports.after"
    second="$(installer 2>&1)" || fail "it runs a second time"
    printf '%s\n' "$second" | grep '^  changed'
    check "a second run changes nothing" bash -c "[ -n \"\$0\" ] && ! grep -q '^  changed' <<<\"\$0\"" "ran: $second"
    new_ports="$(comm -13 "$dir/work/ports.before" "$dir/work/ports.after" | paste -sd ' ' -)"
    check "no new port listens${new_ports:+ (but $new_ports)}" bash -c "[ -s '$dir/work/ports.before' ] && [ -s '$dir/work/ports.after' ] && [ -z '$new_ports' ]"
    echo "  $(id sifwebmail 2>&1)"
    check "sifwebmail is a system user outside the accounts' 20000 to 60000, in its own group only" bash -c 'uid="$(id -u sifwebmail)" && [ "$uid" -gt 0 ] && { [ "$uid" -lt 20000 ] || [ "$uid" -gt 60000 ]; } && [ "$(id -G sifwebmail)" = "$(id -g sifwebmail)" ]'
    check "which cannot sign in to the server" bash -c "getent passwd sifwebmail | grep -qE ':(/usr)?/s?bin/(nologin|false)\$'"
    version="$(sed -n "s/.*RCMAIL_VERSION', *'\\([^']*\\)'.*/\\1/p" "$WEBMAIL/program/include/iniset.php" 2>/dev/null)"
    files="$(find "$WEBMAIL" -type f 2>/dev/null | wc -l)"
    echo "  Roundcube ${version:-not found}, $files files in $WEBMAIL"
    check "Roundcube 1.7.7 is there" test "$version" = 1.7.7 -a "$files" -gt 1000
    check "every file of it is root's and no one else can write it" test "$files" -gt 1000 -a -z "$(find "$WEBMAIL" \( ! -user root -o -perm /022 -o -type l \) -print -quit 2>&1)"
    check "without Roundcube's own installer" test -d "$WEBMAIL/public_html" -a ! -e "$WEBMAIL/installer" -a ! -e "$WEBMAIL/public_html/installer.php"
    check "its data is sifwebmail's alone" test "$(stat -c '%U:%G %a' "$DATA" "$DATA"/{db,tmp,logs,backups} 2>&1 | paste -sd ' ')" = "root:root 755 sifwebmail:sifwebmail 700 sifwebmail:sifwebmail 700 sifwebmail:sifwebmail 700 sifwebmail:sifwebmail 700"
    check "its settings are for root and sifwebmail to read" test "$(stat -c '%U:%G %a' "$SETTINGS" "$SETTINGS/des_key" 2>&1 | paste -sd ' ')" = "root:sifwebmail 750 root:sifwebmail 640"
    check "OpenLiteSpeed's config includes its vhost once" test "$(grep -cxF "include $LSWS/conf/sifruno-webmail.conf" "$LSWS/conf/httpd_config.conf")" = 1
    if ols_test; then pass "and its config test has nothing against it"; else fail "and its config test has nothing against it"; fi
    # What an earlier run of this proof left in the counts and the logs.
    rewind >/dev/null
    php_errors | wc -l >"$dir/work/php-errors.before"
    check "the daily clean-up is planned" bash -c "systemctl is-enabled --quiet $CLEAN.timer && systemctl is-active --quiet $CLEAN.timer"

    echo
    echo "## 2. The broker serves it at the mail server's name"
    check "the broker started with --webmail-host $HOST" start_broker --panel-host "$PANEL_HOST,$HOST" --webmail-host "$HOST"
    # The broker applies the web server's config behind its answers, and the
    # first PHP page is slow on an emulated computer.
    if within 240 sign_in_page; then
      pass "https://$HOST/ opens Roundcube's sign-in page"
    else
      fail "https://$HOST/ opens Roundcube's sign-in page (it says: $(visit / 2>&1 | head -c 200 | tr '\n' ' '))"
    fi
    check "its PHP runs as sifwebmail" pgrep -u sifwebmail lsphp
    now="$(shown 443)"
    echo "  the certificate on 443: $now"
    check "with the certificate the mail server shows on 993" test "${#now}" = 64 -a "$now" = "$(shown 993)"
    # The broker asks the mail server to read its certificate again first.
    given() { [ "$(leaf "$PINNED")" = "$now" ]; }
    check "webmail was given that certificate" within 90 given
    check "its public part only, root's and 0644" bash -c "[ \"\$(stat -c '%U:%G %a' $PINNED)\" = 'root:root 644' ] && grep -q 'BEGIN CERTIFICATE' $PINNED && ! grep -q PRIVATE $PINNED && grep -q PRIVATE $MAILPEM"
    got="$(http -o /dev/null -w '%{http_code} %{redirect_url}' "http://$HOST/")"
    check "http sends the browser to https ($got)" test "$got" = "301 https://$HOST/"
    token="proof-$(basename "$dir")"
    # The panel's user writes these, as the panel does for Let's Encrypt.
    runuser -u sifpanel -- sh -c "umask 022; printf 'answer of $token' >'$ACME/$token'"
    now_open="$(ss -Hlnt | awk '{print $4}' | sort -u | comm -13 "$dir/work/ports.before" - | grep -vE ':(80|443)$' | paste -sd ' ' -)"
    check "nothing listens but the web server's 80 and 443 and what did before${now_open:+ (but $now_open)}" test -z "$now_open" -a -n "$(listening 443)"
    check "a certificate authority's question is still answered over http" test "$(http -w ' %{http_code}' "http://$HOST/.well-known/acme-challenge/$token")" = "answer of $token 200"
    rm -f -- "$ACME/$token"

    echo
    echo "## 3. Two websites with email, and their mailboxes"
    run="$(date +%s)"
    run="${run: -5}"
    A="wma$run.proof.test" B="wmb$run.proof.test"
    a="$(drive create --username "wma$run" --domain "$A" --reason 'Webmail proof')" || fail "the broker creates the website $A"
    b="$(drive create --username "wmb$run" --domain "$B" --reason 'Webmail proof')" || fail "the broker creates the website $B"
    a_id="$(field '["id"]' <<<"$a")" b_id="$(field '["id"]' <<<"$b")"
    printf '%s %s %s %s\n' "$a_id" "$A" "$b_id" "$B" >"$dir/websites"
    refused "no website gets the mail server's name" "the mail server's own" drive create --username "wmx$run" --domain "$HOST" --reason 'Webmail proof'
    refused "nor its www. form" "the mail server's own" drive create --username "wmx$run" --domain "www.$HOST" --reason 'Webmail proof'
    runuser -u "wma$run" -- sh -c "umask 022; printf 'page of $A\n' >/home/wma$run/public_html/index.html"
    drive web --id "$a_id" --revision "$(revision "$a_id")" --php 8.3 --quota-mib 200 --reason 'Go live' >/dev/null || fail "the website $A goes live"
    printf '{"aliases":["%s"],"redirects":[]}' "$HOST" >"$dir/alias.json"
    chown sifpanel: "$dir/alias.json"
    refused "nor may a website add it" "the mail server's own" drive domains --id "$a_id" --revision "$(revision "$a_id")" --input-file "$dir/alias.json" --reason 'Webmail proof'
    openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=$A" -addext "subjectAltName=DNS:$A" -addext "extendedKeyUsage=serverAuth" \
      -addext "basicConstraints=critical,CA:FALSE" -keyout "$dir/site.key" -out "$dir/site.pem" 2>/dev/null
    chown sifpanel: "$dir/site.key" "$dir/site.pem"
    drive certificate --id "$a_id" --revision "$(revision "$a_id")" --cert-file "$dir/site.pem" --key-file "$dir/site.key" --reason 'Its own certificate' >/dev/null || fail "the website $A gets a certificate"
    site_page() { curl -s --max-time 60 --cacert "$dir/site.pem" --resolve "$A:443:127.0.0.1" "https://$A/"; }
    site_answers() { [ "$(site_page)" = "page of $A" ]; }
    if within 180 site_answers; then
      pass "the website's own https name still shows the website"
    else
      fail "the website's own https name still shows the website (it says: $(site_page | head -c 200 | tr '\n' ' '))"
    fi
    check "with its own certificate" test "$(shown 443 "$A")" = "$(leaf "$dir/site.pem")" -a "$(shown 443 "$A")" != "$(shown 443)"
    for name in "$B" "unknown.proof.test"; do
      curl -sk --max-time 60 --resolve "$name:443:127.0.0.1" "https://$name/" >"$dir/work/page" 2>&1
      check "https://$name/ does not open webmail" bash -c "! grep -qi 'rcmlogin\|roundcube' '$dir/work/page'"
    done
    check "while $HOST still does" sign_in_page
    for id in "$a_id" "$b_id"; do
      drive email-enable --id "$id" --revision "$(revision "$id")" --allowance-mib 200 >/dev/null || fail "email is turned on for $id"
    done
    mailbox() { drive mailbox-create --id "$1" --revision "$(revision "$1")" --mailbox "$2" --password-file "$pw/$3" --mailbox-mib 100 >/dev/null || fail "the mailbox for $3 is made"; }
    mailbox "$a_id" info info-a
    mailbox "$a_id" sales sales-a
    mailbox "$b_id" info info-b
    mailbox "$b_id" sales sales-b
    for box in "info@$A info-a" "sales@$A sales-a" "info@$B info-b" "sales@$B sales-b"; do
      # shellcheck disable=SC2086 # an address and a file's name
      set -- $box
      check "a mail program signs in to $1" client read "$1" "$pw/$2"
    done
    # For the browser: the two domains and the two keys it may trust.
    printf '%s %s %s\n' "$A" "$B" "$(sed 's|sha256//||g; s|;|,|' "$dir/pins")" >"$dir/browser"
    done_now
    ;;

  mail)
    subject='عرض السعر للمتجر'
    client mail "info@$A" "$pw/info-a" >"$dir/work/a"
    client mail "info@$B" "$pw/info-b" >"$dir/work/b"
    # This mailbox was never opened in webmail: its folders are the mail server's own.
    client mail "sales@$A" "$pw/sales-a" >"$dir/work/untouched"
    folders() { awk -F'\t' '$1 == "folder" {print $2 "\t" $3}' "$1" | sort; }
    sent="$(awk -F'\t' '$1 == "folder" && $3 ~ /\\Sent/ {print $2}' "$dir/work/a")"
    echo "  a mail program sees: $(folders "$dir/work/a" | tr '\t' ' ' | paste -sd ';' - | sed 's/;/; /g')"
    # in_folder FILE FOLDER SUBJECT ATTACHMENT: a message with both is there.
    in_folder() { awk -F'\t' -v folder="$2" -v subject="$3" -v file="$4" '$1 == "message" && $2 == folder && index($3, subject) && $6 ~ file {found = 1} END {exit !found}' "$1"; }
    check "the mail sent in the browser is in \"$sent\", the folder a mail program puts sent mail in, with its attachment" in_folder "$dir/work/a" "$sent" "$subject" '^offer-.*[.]pdf [0-9a-f]{64}$'
    check "and in the other website's inbox" in_folder "$dir/work/b" INBOX "$subject" '^offer-.*[.]pdf [0-9a-f]{64}$'
    check "the answer is in the sent folder of the one who wrote it" in_folder "$dir/work/b" "$sent" "Thank you" '^$'
    check "webmail made no folder of its own, so there is no second one for sent mail" bash -c '[ "$(wc -l <<<"$0")" -ge 5 ] && [ "$0" = "$1" ] && [ "$0" = "$2" ]' "$(folders "$dir/work/untouched")" "$(folders "$dir/work/a")" "$(folders "$dir/work/b")"
    echo "  webmail's logs: $(ls "$DATA/logs" 2>/dev/null | paste -sd ' ' -)"
    check "webmail's log says who signed in, and from where" bash -c "grep -rhF 'info@$A' $DATA/logs | grep -qF 127.0.0.1"
    before="$(cat "$dir/work/php-errors.before")"
    php_errors | tail -n "+$((before + 1))" | cut -c1-300 | tail -n 5 | sed 's/^/  /'
    check "and no error of its PHP code" test "$(php_errors | wc -l)" = "$before"
    done_now
    ;;

  limit)
    owner="sales@$A" nobody="nobody@$A"
    # The wrong password the browser tried is counted already.
    check "the browser's wrong password was counted" test "$(rewind)" -ge 1
    before="$(named "$owner")"
    check "within the limit the owner signs in" test "$(sign_in "$owner" "$pw/sales-a")" = in
    after="$(named "$owner")"
    check "and the mail server's journal shows it" test "$after" -gt "$before"
    # Half of them for a mailbox that exists and was opened here before, half
    # for one that does not: the answers must not tell which is which.
    : >"$dir/work/said"
    for n in $(seq "$LIMIT"); do
      if [ $((n % 2)) = 1 ]; then sign_in "$owner" "$pw/wrong"; else sign_in "$nobody" "$pw/wrong"; fi >>"$dir/work/said"
    done
    wrong="$(head -1 "$dir/work/said")"
    sort "$dir/work/said" | uniq -c | sed -E 's/^ *([0-9]+) /  \1 times: /'
    check "each of $LIMIT wrong passwords is refused with the same words, for a mailbox that exists and one that does not" bash -c '[ "$(wc -l <"$0")" = "$1" ] && [ "$(sort -u "$0" | wc -l)" = 1 ] && ! grep -qE "^(in|no .*)$" "$0"' "$dir/work/said" "$LIMIT"
    stopped="$(sign_in "$owner" "$pw/wrong")"
    echo "  then: $stopped"
    check "the next one is stopped, in other words" bash -c '[ "$0" != "$1" ] && [ "$0" != in ] && [[ "$0" != no\ * ]]' "$stopped" "$wrong"
    check "which are the same for a mailbox that does not exist" test "$(alike "$(sign_in "$nobody" "$pw/wrong")")" = "$(alike "$stopped")"
    before="$(named "$owner")"
    check "and for the right password" test "$(alike "$(sign_in "$owner" "$pw/sales-a")")" = "$(alike "$stopped")"
    check "which did not get as far as the mail server" test "$(named "$owner")" = "$before" -a "$before" -gt 0
    address="$(ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
    check "the mail server itself shut nobody out: a mail program signs in from 127.0.0.1" client read "$owner" "$pw/sales-a"
    check "and from the server's own address $address" client --at "$address" read "$owner" "$pw/sales-a"

    check "a day later, by the clock of its database" test "$(rewind)" -ge "$LIMIT"
    ready=0
    for n in $(seq 20); do open_page "$dir/work/at-once-$n" && ready=$((ready + 1)); done
    tries=()
    for n in $(seq 20); do
      try "$dir/work/at-once-$n" "$owner" "$pw/wrong" >"$dir/work/at-once-$n.said" &
      tries+=($!)
    done
    wait "${tries[@]}"
    tried=0 held=0
    for n in $(seq 20); do
      said="$(cat "$dir/work/at-once-$n.said")"
      if [ "$said" = "$wrong" ]; then tried=$((tried + 1)); fi
      if [ "$(alike "$said")" = "$(alike "$stopped")" ]; then held=$((held + 1)); fi
    done
    echo "  20 wrong passwords at once, from $ready open pages: $tried were tried, $held stopped"
    check "20 at once do not get past the limit" test "$ready" = 20 -a "$tried" -ge 1 -a "$tried" -le "$LIMIT" -a $((tried + held)) = 20
    check "and the right password is stopped after them" test "$(alike "$(sign_in "$owner" "$pw/sales-a")")" = "$(alike "$stopped")"

    check "a day later, by the clock of its database" test "$(rewind)" -ge "$LIMIT"
    # As the PHP of any website on this server could ask.
    tried=0 held=0
    for n in $(seq $((LIMIT + 3))); do
      open_page "$dir/work/one"
      said="$(try "$dir/work/one" "$owner" "$pw/wrong" -H "X-Forwarded-For: 198.51.100.$n" -H "X-Real-IP: 198.51.100.$n" -H "CF-Connecting-IP: 198.51.100.$n")"
      if [ "$said" = "$wrong" ]; then tried=$((tried + 1)); fi
      if [ "$(alike "$said")" = "$(alike "$stopped")" ]; then held=$((held + 1)); fi
    done
    echo "  $((LIMIT + 3)) wrong passwords, each with another visitor's address in its headers: $tried were tried, $held stopped"
    check "who names another address with each try does not get past the limit" test "$tried" = "$LIMIT" -a "$held" = 3
    check "nor into the log" bash -c "grep -rqF 'Wrong password: $owner from 127.0.0.1' $DATA/logs && ! grep -rqF 198.51.100. $DATA/logs"
    done_now
    ;;

  rewind)
    check "a day later, by the clock of its database" test "$(rewind)" -ge 1
    done_now
    ;;

  certificate)
    old="$(shown 443)" new="$(leaf "$dir/new.pem")"
    set="$(drive mail-certificate --cert-file "$dir/new.pem" --key-file "$dir/new.key")" || fail "the broker replaces the mail host's certificate"
    check "the mail server confirmed that it reads it" test "$(field '["reloaded"]' <<<"$set")" = True
    since=$SECONDS
    shows_new() { [ "$(shown 443)" = "$new" ]; }
    if within 60 shows_new && [ "$old" != "$new" ]; then
      pass "443 shows the new one after $((SECONDS - since)) seconds"
    else
      fail "443 shows the new one within a minute (it shows $(shown 443), before it was $old, the new one is $new)"
    fi
    check "as 993 does" test "$(shown 993)" = "$new"
    check "webmail was given it, without its key" bash -c "[ \"\$0\" = '$new' ] && [ \"\$(stat -c '%U:%G %a' $PINNED)\" = 'root:root 644' ] && ! grep -q PRIVATE $PINNED" "$(leaf "$PINNED")"
    check "and signs in to the mail server with it" within 60 signs_in "sales@$A" "$pw/sales-a"
    done_now
    ;;

  foreign)
    owner="sales@$A"
    check "with the mail server's own certificate the owner signs in" test "$(sign_in "$owner" "$pw/sales-a")" = in
    wrong="$(sign_in "$owner" "$pw/wrong")"
    # The mail server shows its own as before; webmail now expects another.
    cp -- "$PINNED" "$dir/work/own.pem"
    cat "$dir/other.pem" >"$PINNED"
    before="$(named "$owner")"
    errors="$(php_errors | wc -l)"
    closed="$(sign_in "$owner" "$pw/sales-a")"
    echo "  the page says: $closed"
    says_unreachable() { grep -qiE '(mail|imap|storage) server' <<<"$1" && [ "$1" != "$wrong" ] && [ "$1" != in ]; }
    check "when the mail server shows another certificate than webmail knows, the page says it cannot be reached" says_unreachable "$closed"
    check "and the right password was not sent to it" test "$(named "$owner")" = "$before" -a "$before" -gt 0
    # Also shows that the log would have had an error before, had there been one.
    check "webmail's log has the reason for whoever runs the server" test "$(php_errors | wc -l)" -gt "$errors"
    mv -- "$PINNED" "$PINNED.proof"
    check "the same without any certificate to compare with" says_unreachable "$(sign_in "$owner" "$pw/sales-a")"
    check "and no password was sent either" test "$(named "$owner")" = "$before" -a "$before" -gt 0
    mv -- "$PINNED.proof" "$PINNED"
    done_now
    ;;

  own)
    cat "$dir/work/own.pem" >"$PINNED"
    check "with its own certificate back, signing in works" test "$(sign_in "sales@$A" "$pw/sales-a")" = in
    done_now
    ;;

  clean)
    touch "$dir/work/before-clean"
    sleep 1
    check "the daily clean-up runs" systemctl start "$CLEAN.service"
    check "as sifwebmail, and ends well" test "$(systemctl show -P User "$CLEAN.service") $(systemctl show -P Result "$CLEAN.service") $(systemctl show -P ExecMainStatus "$CLEAN.service")" = "sifwebmail success 0"
    copy="$(find "$DATA/backups" -type f -newer "$dir/work/before-clean" -printf '%s %p\n' 2>/dev/null | sort -rn | head -1 | cut -d' ' -f2-)"
    echo "  $(stat -c '%n, %U %a, %s bytes' "${copy:-none}" 2>&1)"
    check "it leaves a copy of the address books, for sifwebmail alone" bash -c '[ -n "$0" ] && [ "$(stat -c "%U %a" "$0")" = "sifwebmail 600" ]' "$copy"
    check "with the contact in it" test "$(data "${copy:-none}" "SELECT count(*) FROM contacts WHERE name LIKE 'Amina %'")" = 1
    check "and no open session, which would hold a password" test "$(data "$BOOK" 'SELECT count(*) FROM session') $(data "${copy:-none}" 'SELECT count(*) FROM session')" != "0 0" -a "$(data "${copy:-none}" 'SELECT count(*) FROM session')" = 0
    done_now
    ;;

  delete)
    id="$(user_id "info@$A")"
    held="$(kept "${id:-0}")"
    echo "  webmail keeps $held rows of info@$A"
    check "before, webmail keeps contacts of the mailbox" test "${held:-0}" -gt 1
    printf '%s\n' "$id" >"$dir/work/first-owner"
    # These hold the encrypted password: for root alone, like the rest here.
    (umask 077 && open_sessions "${id:-0}" >"$dir/work/first-sessions")
    check "the broker deletes the mailbox" drive mailbox-delete --id "$a_id" --revision "$(revision "$a_id")" --mailbox info
    check "webmail forgot it: no user and no row of theirs is left" test "$(user_id "info@$A")$(kept "${id:-0}")" = 0
    check "and kept what it has of the others" test -n "$(user_id "info@$B")"
    done_now
    ;;

  again)
    # As if webmail had not been able to forget it when it was deleted.
    data "$BOOK" "INSERT INTO users (username, mail_host, created) VALUES (?, '127.0.0.1', datetime('now'))" "info@$A"
    id="$(user_id "info@$A")"
    data "$BOOK" "INSERT INTO contacts (user_id, name, email) VALUES (?, 'Left behind', 'left@outside.example.org')" "${id:-0}"
    check "something of the first owner is still in webmail" test "$(kept "${id:-0}")" = 2
    check "the broker makes the mailbox again" drive mailbox-create --id "$a_id" --revision "$(revision "$a_id")" --mailbox info --password-file "$pw/again" --mailbox-mib 100
    check "and had webmail forget that first" test "$(user_id "info@$A")$(kept "${id:-0}")" = 0
    done_now
    ;;

  late)
    # A request of the first owner that was running while the mailbox went,
    # such as a mail with a large attachment, saves its session at its end.
    check "a request of the first owner ends only now, and saves their session again" test "$(put_back <"$dir/work/first-sessions")" -ge 1
    first="$(cat "$dir/work/first-owner")" next="$(user_id "info@$A")"
    check "the next owner has another number in webmail than the first one had" test -n "$first" -a -n "$next" -a "$first" != "$next"
    done_now
    ;;

  check)
    echo
    echo "## 8. What the web must not serve"
    # In a file, for grep to read: as an argument of the proof's own commands
    # it would be in the audit log this looks through later.
    grep -oE '[A-Za-z0-9+/=_-]{24,}' "$SETTINGS/des_key" | head -1 >"$dir/work/secret"
    check "webmail's secret is here to look for" test "$(wc -c <"$dir/work/secret")" -gt 24
    status() { visit "$1" -o "$dir/work/page" -w '%{http_code}'; }
    check "a picture of the skin is served, so the next answers are not a closed door" test "$(status /static.php/skins/elastic/images/logo.svg)" = 200
    for path in /config/config.inc.php /../config/config.inc.php /..%2fconfig/config.inc.php /%2e%2e/config/config.inc.php \
      /static.php/config/config.inc.php /static.php/../config/config.inc.php /static.php/sifruno/forget.php /static.php/plugins/sifruno_signin/sifruno_signin.php \
      /sifruno/forget.php /plugins/sifruno_signin/sifruno_signin.php /installer.php /installer/ /installer/index.php /logs/ /logs/errors.log /temp/ \
      /.htaccess /bin/ /bin/initdb.sh /SQL/ /SQL/sqlite.initial.sql /vendor/ /vendor/autoload.php /composer.json /static.php/composer.json; do
      code="$(status "$path")"
      # The page of a refusal is a few hundred bytes; one that is longer, or
      # has code, SQL, the secret or a listing in it, is content.
      if [[ "$code" == 40[034] ]] && ! grep -qFf "$dir/work/secret" "$dir/work/page" && ! grep -qE '<\?php|\$config|CREATE TABLE|Index of|RewriteRule|"require"' "$dir/work/page"; then
        pass "$path is refused ($code)"
      else
        fail "$path is refused ($code, $(stat -c %s "$dir/work/page") bytes: $(head -c 80 "$dir/work/page" | tr '\n' ' '))"
      fi
    done
    headers="$(visit / -o /dev/null -D - | tr -d '\r')"
    grep -iE '^(content-security-policy|x-frame-options|x-content-type-options|referrer-policy|x-robots-tag):' <<<"$headers" | sed 's/^/  /'
    check "no other website can show webmail in a frame" grep -qiE "^(content-security-policy:.*frame-ancestors '(self|none)'|x-frame-options: *(sameorigin|deny))" <<<"$headers"
    check "a browser does not guess types, and search engines stay out" bash -c 'grep -qi "^x-content-type-options: *nosniff" <<<"$0" && grep -qi "^x-robots-tag:.*noindex" <<<"$0"' "$headers"

    echo
    echo "## 9. Turning email off, a website's own processes, and secrets"
    # Nobody opened this website's mailboxes but the two in the browser.
    of_domain() { data "$BOOK" "SELECT count(*) FROM users WHERE username LIKE '%@' || ?" "$1"; }
    check "webmail knows mailboxes of $B" test "$(of_domain "$B")" -ge 2
    check "email is turned off for $B" drive email-disable --id "$b_id" --revision "$(revision "$b_id")" --domain "$B"
    check "webmail forgot all of that domain, and nothing of $A" test "$(of_domain "$B")" = 0 -a "$(of_domain "$A")" -ge 1
    user="${A%%.*}"
    for file in "$SETTINGS/des_key" "$BOOK" "$DATA/db/signin.db" "$DATA/logs"; do
      check "a website's user cannot read $file" bash -c "[ -e '$file' ] && id -u $user && ! setpriv --reuid=\$(id -u $user) --regid=\$(id -g $user) --clear-groups -- ls -A '$file/' && ! setpriv --reuid=\$(id -u $user) --regid=\$(id -g $user) --clear-groups -- cat '$file'"
    done
    auditctl -d "${AUDIT_RULE[@]}" >/dev/null 2>&1
    # shellcheck disable=SC2046 # the saved date and time are two words
    LC_ALL=C ausearch --input-logs -i -k sifruno-webmail-proof --start $(cat "$dir/since.audit") >"$dir/work/execs" 2>/dev/null
    execs="$(grep -c '^type=EXECVE ' "$dir/work/execs")"
    echo "  $execs programs were started since the installer ran"
    check "the broker ran webmail's forget.php among them, with no address in its arguments" bash -c "grep '^type=EXECVE ' '$dir/work/execs' | grep -F $WEBMAIL/sifruno/forget.php >'$dir/work/forget' && ! grep -qF @ '$dir/work/forget'"
    check "no program was given webmail's secret as an argument" bash -c "[ $execs -gt 100 ] && [ -s '$dir/work/secret' ] && ! grep -qFf '$dir/work/secret' '$dir/work/execs'"
    cat "$pw"/{info-a,sales-a,info-b,sales-b,again,wrong} | fold -w 24 | sort -u >"$dir/work/passwords"
    check "nor one of the mailboxes' passwords" bash -c "[ \"\$(grep -cxE '[A-Za-z0-9]{24}' '$dir/work/passwords')\" = 6 ] && ! grep -qFf '$dir/work/passwords' '$dir/work/execs'"
    check "no password is in webmail's or the web server's logs" bash -c "[ -n \"\$(find $DATA/logs -type f -size +0 -print -quit)\" ] && ! grep -rqFf '$dir/work/passwords' $DATA/logs $LSWS/logs"
    journal >"$dir/work/journal"
    check "nor in the journal, nor the secret" bash -c "grep -qF 'sales@$A' '$dir/work/journal' && ! grep -qFf '$dir/work/passwords' '$dir/work/journal' && ! grep -qFf '$dir/work/secret' '$dir/work/journal'"
    # shellcheck disable=SC2046 # the saved date and time are two words
    LC_ALL=C ausearch --input-logs -m AVC,USER_AVC -ts $(cat "$dir/since.audit") >"$dir/work/avc" 2>&1
    denials="$(grep denied "$dir/work/avc" | grep -E 'webmail|lsphp|litespeed|stalwart|sifruno|hostbroker|php')"
    [ -z "$denials" ] || head -5 <<<"$denials" | sed 's/^/  /'
    # It says so when it found nothing; without either it could not look.
    check "SELinux denied webmail, the web server, the mail server and the broker nothing" bash -c "[ -z \"\$0\" ] && grep -qE '<no matches>|type=(USER_)?AVC' '$dir/work/avc'" "$denials"
    done_now
    ;;

  finish)
    # proof.sh calls this again when it exits, in case it did not get here.
    [ -d "$dir" ] || exit 0
    echo
    echo "## 10. The server as it was"
    auditctl -D -k sifruno-webmail-proof >/dev/null 2>&1
    rm -f -- "$PINNED.proof"
    # A run that stopped early may have left the broker stopped.
    within 5 drive list || start_broker --panel-host "$PANEL_HOST,$HOST" --webmail-host "$HOST"
    if [ -f "$dir/websites" ]; then
      for site in "$a_id $A" "$b_id $B"; do
        # shellcheck disable=SC2086 # an ID and a domain
        set -- $site
        rev="$(revision "$1")"
        if [ "$(drive email-show --id "$1" 2>/dev/null | field '["hosted"]' 2>/dev/null)" = True ]; then
          check "email is turned off again for $2" drive email-disable --id "$1" --revision "$rev" --domain "$2"
        fi
        if said="$(drive delete --id "$1" --revision "$rev" --reason 'Webmail proof done' 2>&1)"; then pass "the website $2 is deleted again"; else fail "the website $2, $1, is deleted again (it said: $(tail -1 <<<"$said"))"; fi
      done
    fi
    if [ -f "$dir/mail.pem.before" ]; then
      cat "$dir/mail.pem.before" >"$MAILPEM"
      systemctl restart stalwart
      check "Stalwart answers again, with the certificate it had" bash -c "$(declare -f within port_open listening mail_answers); mail_answers && [ \"\$(python3 $BIN/email.client.py --host $HOST certificate)\" = '$(leaf "$dir/mail.pem.before")' ]"
      # Nobody told the broker, so it finds out at its start.
      start_broker --panel-host "$PANEL_HOST,$HOST" --webmail-host "$HOST"
      follows() { [ "$(shown 443)" = "$(leaf "$dir/mail.pem.before")" ] && [ "$(leaf "$PINNED")" = "$(shown 443)" ]; }
      check "a broker that starts gives webmail and 443 the mail server's certificate as it is now" within 120 follows
    fi
    # A release without webmail, or a server that turned it off.
    start_broker --panel-host "$PANEL_HOST"
    webmail_gone() { ! sign_in_page; }
    check "a broker without --webmail-host takes webmail off the web, and leaves its files" bash -c '"$@" && [ -f "$0/public_html/index.php" ]' "$WEBMAIL" true
    check "it no longer answers at $HOST" within 120 webmail_gone
    systemctl stop sifruno-broker-proof 2>/dev/null
    for unit in sifruno-broker sifruno; do
      if grep -qx "$unit" "$dir/running" 2>/dev/null; then check "$unit runs again" systemctl start "$unit"; fi
    done
    check "OpenLiteSpeed runs and answers" bash -c "systemctl is-active --quiet lsws && curl -s --max-time 60 -o /dev/null http://127.0.0.1/"
    # The installed broker writes the config of its own websites as it starts.
    if within 60 ols_test >/dev/null || ols_test; then pass "and its config test has nothing against it"; else fail "and its config test has nothing against it"; fi
    # It holds the mailboxes' passwords and the certificate's key.
    rm -rf -- "$dir"
    check "the run's folder is removed" test ! -e "$dir"
    done_now
    ;;
  *)
    echo "usage: webmail.guest.sh start|mail|limit|rewind|certificate|foreign|own|clean|delete|again|late|check|finish DIR" >&2
    exit 2
    ;;
esac
