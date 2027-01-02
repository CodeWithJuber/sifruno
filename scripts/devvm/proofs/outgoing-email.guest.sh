#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh outgoing-email copies it in).
#   outgoing-email.guest.sh start DIR PORT    make the website and mailboxes, start the panel
#   outgoing-email.guest.sh restart DIR PORT  restart the panel
#   outgoing-email.guest.sh link DIR [password]  print the setup link that arrived, or the one for a new password
#   outgoing-email.guest.sh fill DIR MIB      write MIB into the customer's website, or up to its limit
#   outgoing-email.guest.sh check DIR         check what arrived and what was kept
#   outgoing-email.guest.sh finish DIR        put the server back, remove DIR
# Run proof.sh email first: it installs Stalwart for mail.proof.test. The
# panel runs as sifpanel and sends through that Stalwart, as a mailbox of a
# website made for this run. MariaDB is stopped for the run, so that there is
# something to alert about. Stalwart shows a certificate of a throwaway CA,
# which only this panel trusts (SSL_CERT_FILE), and the name resolves to the
# server's network address, because the panel connects to no loopback one.
# No mail leaves the VM.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
HOST=mail.proof.test
MAILPEM=/etc/stalwart/tls/mail.pem
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
field() { python3 -c "import json,sys; print(json.load(sys.stdin)$1)"; }
client() { python3 "$BIN/email.client.py" --host "$HOST" "$@"; }

listening() { ss -Hlnt "sport = :$1" | awk '{print $4}' | sort | paste -sd ' ' -; }
answers() { # answers PORT: something listens there within two minutes
  local _
  for _ in $(seq 1 120); do [ -n "$(listening "$1")" ] && return 0; sleep 1; done
  return 1
}
mail_answers() { answers 18054 && answers 993; }

stop_panel() { # it finishes what it is doing first, which takes a while
  local _
  pkill -x sifruno 2>/dev/null
  for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || return 0; sleep 0.5; done
  return 1
}
start_panel() { # start_panel DIR PORT
  local dir="$1" port="$2"
  stop_panel || return 1
  cd "$dir" || exit 1
  runuser -u sifpanel -- sh -c "SSL_CERT_FILE=$dir/ca.pem nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --https-listen 127.0.0.1:18443 --panel-host panel.proof.test >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && return 0; sleep 2; done
  return 1
}

dir="${2:-}"
[ -n "$dir" ] || { echo "usage: outgoing-email.guest.sh start|restart DIR PORT | fill DIR MIB | link DIR [password] | check|finish DIR" >&2; exit 2; }
case "${1:-}" in
  start)
    port="$3"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    check "Stalwart runs (run proof.sh email first)" systemctl is-active --quiet stalwart
    run="$(date +%s)"
    user="om${run: -5}"
    domain="$user.proof.test"
    # finish starts what ran before, and nothing else.
    for unit in mariadb sifruno-broker sifruno; do
      if systemctl is-active --quiet "$unit"; then echo "$unit"; fi
    done >"$dir/running"
    systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker runs" test -S "$SOCKET"
    a="$(drive create --username "$user" --domain "$domain" --reason 'Outgoing email proof')" || fail "the broker creates the website"
    id="$(field '["id"]' <<<"$a")" rev="$(field '["revision"]' <<<"$a")"
    printf '%s %s %s\n' "$id" "$rev" "$domain" >"$dir/website"
    drive email-enable --id "$id" --revision "$rev" --allowance-mib 100 >/dev/null || fail "email is turned on"
    tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24 >"$dir/recipient.password"
    chmod 0644 "$dir/mail.password" "$dir/recipient.password"
    drive mailbox-create --id "$id" --revision "$rev" --mailbox panel --password-file "$dir/mail.password" --mailbox-mib 50 >/dev/null || fail "the panel's mailbox is made"
    drive mailbox-create --id "$id" --revision "$rev" --mailbox admin --password-file "$dir/recipient.password" --mailbox-mib 50 >/dev/null || fail "the admin's mailbox is made"

    work="$(mktemp -d)"
    (
      cd "$work" || exit 1
      openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.pem -days 30 -subj "/CN=Outgoing email proof CA" \
        -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign
      openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout mail.key -out mail.csr -subj "/CN=$HOST"
      printf 'subjectAltName=DNS:%s\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' "$HOST" >mail.ext
      openssl x509 -req -in mail.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 30 -extfile mail.ext -out mail.pem
      chmod 0644 ./*.pem ./*.key
    ) >/dev/null 2>&1 || fail "test certificates are made"
    chmod 0755 "$work"
    install -m 0600 "$MAILPEM" "$dir/mail.pem.before" # holds the key
    drive mail-certificate --cert-file "$work/mail.pem" --key-file "$work/mail.key" >/dev/null || fail "Stalwart takes the certificate"
    install -m 0644 "$work/ca.pem" "$dir/ca.pem"
    rm -rf -- "$work"

    address="$(ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
    cp -p /etc/hosts "$dir/hosts.before"
    sed -i "/[[:space:]]$HOST\([[:space:]]\|\$\)/d" /etc/hosts
    printf '%s %s\n' "$address" "$HOST" >>/etc/hosts
    check "$HOST resolves to the server's network address $address" bash -c "getent ahostsv4 $HOST | grep -q '^$address '"
    systemctl stop mariadb
    check "MariaDB is stopped, so there is something to alert about" bash -c "! systemctl is-active --quiet mariadb"
    printf '%s\n' "panel@$domain" >"$dir/username"
    printf '%s\n' "admin@$domain" >"$dir/recipient"

    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir/state" "$dir/dist" && chmod 0755 sifruno "$dir"
    restorecon -R "$dir" 2>/dev/null
    touch panel.log && chown sifpanel:sifpanel panel.log
    check "the panel answers on 127.0.0.1:$port" start_panel "$dir" "$port"
    exit "$fails"
    ;;
  restart)
    start_panel "$dir" "$3"
    ;;
  link) # the link that reached the admin's mailbox; never into a transcript
    kept=link.token subject='Set up your website panel login'
    [ "${3:-}" != password ] || { kept=password.token; subject='Choose a new password'; }
    read -r _ _ domain <"$dir/website"
    for _ in $(seq 20); do
      found="$(client link "admin@$domain" "$dir/recipient.password" --subject "$subject" 2>/dev/null)"
      case "$found" in
        https://*/setup#* | https://*/new-password#*)
          # Kept for "check", which looks for it in the panel's files.
          (umask 077 && printf '%s\n' "${found##*#}" >"$dir/$kept")
          printf '%s\n' "$found"
          exit 0
          ;;
      esac
      sleep 3
    done
    exit 1
    ;;
  fill) # as the website's own user, so that its disk limit counts
    read -r _ _ domain <"$dir/website"
    made="$(drive list | python3 -c 'import json,sys
for a in json.load(sys.stdin):
    if a["domain"] == "made-" + sys.argv[1]: print(a["username"])' "$domain")"
    [ -n "$made" ] || exit 1
    file="$(mktemp -u "/home/$made/fill-XXXXXX")"
    runuser -u "$made" -- head -c "$(($3 << 20))" /dev/zero 2>/dev/null | runuser -u "$made" -- sh -c "cat >'$file'" 2>/dev/null
    sync "$file"
    test -s "$file"
    ;;
  check)
    read -r _ _ domain <"$dir/website"
    # "1 thing needs attention", "2 things need attention": a stopped broker
    # unit is a finding too.
    alert='Sifruno on .* needs? attention'
    listed=""
    for _ in $(seq 20); do
      listed="$(client read "admin@$domain" "$dir/recipient.password" 2>&1)"
      grep -qE "$alert" <<<"$listed" && break
      sleep 3
    done
    check "the test message is in the admin's mailbox" grep -qF 'Test email from Sifruno' <<<"$listed"
    check "and the alert" grep -qE "$alert" <<<"$listed"
    # Each of the two once: the panel looked at the full website twice.
    for what in "has used [0-9]*% of its disk space" "has used all of its disk space"; do
      check "one email to the customer: its website $what" test "$(grep -cE "made-$domain $what" <<<"$listed")" = 1
    done
    # The job goes on failing every minute, through the restarts since.
    letter="$(client letters "admin@$domain" "$dir/recipient.password" | python3 -c 'import json,sys
for line in sys.stdin:
    if line.startswith("{"):
        m = json.loads(line)
        if m["subject"] == "A cron job of made-" + sys.argv[1] + " failed": print("LETTER", m["text"], sep="\n")' "$domain")"
    check "one email to the customer: a cron job failed" test "$(grep -cx LETTER <<<"$letter")" = 1
    sed 's/^/    /' <<<"$letter"
    check "it gives the schedule and the exit code" grep -qF 'Schedule * * * * *: exit code 3, in the run that started ' <<<"$letter"
    check "the command and its output are in no email, log or file about it" \
      bash -c "! grep -qF proof-cron-secret <<<\"\$1\" && ! grep -qF proof-cron-secret '$dir/panel.log' '$dir/state/customer-mail/cron.json'" _ "$letter"
    check "one email to the customer: its request is answered" test "$(grep -cF "Your host answered your request: made-$domain" <<<"$listed")" = 1
    letters="$(client letters "admin@$domain" "$dir/recipient.password" 2>/dev/null)"
    check "it says what was asked for and that it is done" grep -qF "answered your request for more disk space about the website made-$domain. It is done." <<<"$letters"
    check "and no email has the words of the customer or the admin" bash -c '! grep -qF "words for the panel only"' <<<"$letters"
    for file in outmail/settings.json alerts/email.json alerts/limits.json customer-mail/space.json customer-mail/cron.json customer-mail/password.json; do
      check "$file is sifpanel's and private (0600)" test "$(stat -c '%U %a' "$dir/state/$file" 2>/dev/null)" = "sifpanel 600"
    done
    check "the mail password is in no log of the panel" bash -c "! grep -qFf '$dir/mail.password' '$dir/panel.log'"
    # A link's secret is 43 characters; without one the two checks after it
    # would pass on nothing.
    check "the setup link's secret is here to look for, and the panel wrote a log" bash -c "grep -qxE '[A-Za-z0-9_-]{43}' '$dir/link.token' && test -s '$dir/panel.log'"
    check "the emailed setup link is in no log of the panel" bash -c "! grep -qF -f '$dir/link.token' '$dir/panel.log'"
    check "no file of the panel holds it" bash -c "! grep -rqF -f '$dir/link.token' '$dir/state'"
    check "one email to the customer: its password was changed" test "$(grep -cF 'Your password was changed' <<<"$listed")" = 1
    check "the secret of the link for a new password is here to look for" grep -qxE '[A-Za-z0-9_-]{43}' "$dir/password.token"
    check "it is in no log of the panel, no file of the panel and not in the journal" \
      bash -c "! grep -qF -f '$dir/password.token' '$dir/panel.log' && ! grep -rqF -f '$dir/password.token' '$dir/state' && ! journalctl -b --no-pager -o cat | grep -qF -f '$dir/password.token'"
    check "the mail password is not in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qFf '$dir/mail.password'"
    check "nor in the arguments of a process" bash -c "! ps -eo args= | grep -v grep | grep -qFf '$dir/mail.password'"
    holds="$(grep -rlFf "$dir/mail.password" "$dir/state" 2>&1)"
    check "of the panel's files only the account's holds it" test "$holds" = "$dir/state/outmail/settings.json"
    [ "$holds" = "$dir/state/outmail/settings.json" ] || printf '  it is in: %s\n' "${holds:-no file}"
    exit "$fails"
    ;;
  finish)
    # proof.sh calls this again when it exits, in case it did not get here.
    [ -d "$dir" ] || exit 0
    check "the proof's panel has stopped" stop_panel
    if grep -qx mariadb "$dir/running" 2>/dev/null; then systemctl start mariadb || fail "MariaDB runs again"; fi
    [ ! -f "$dir/hosts.before" ] || cat "$dir/hosts.before" >/etc/hosts
    if [ -f "$dir/mail.pem.before" ]; then
      cat "$dir/mail.pem.before" >"$MAILPEM"
      systemctl restart stalwart
      # The restart returns before the ports are open, and the broker, which
      # turns email off below, does not ask a second time.
      check "Stalwart answers again" mail_answers
    fi
    if [ -f "$dir/website" ]; then
      read -r id rev domain <"$dir/website"
      if said="$(drive email-disable --id "$id" --revision "$rev" --domain "$domain" 2>&1)"; then pass "email is turned off again"; else fail "email is turned off again for $domain (it said: $(tail -1 <<<"$said"))"; fi
      if said="$(drive delete --id "$id" --revision "$rev" --reason 'Outgoing email proof done' 2>&1)"; then pass "the website is deleted again"; else fail "the website $domain, $id, is deleted again (it said: $(tail -1 <<<"$said"))"; fi
      # The website the panel made for its new customer.
      made="$(drive list | python3 -c 'import json,sys
for a in json.load(sys.stdin):
    if a["domain"] == "made-" + sys.argv[1]: print(a["id"], a["revision"])' "$domain")"
      if [ -n "$made" ]; then
        if said="$(drive delete --id "${made% *}" --revision "${made#* }" --reason 'Outgoing email proof done' 2>&1)"; then pass "and the one the panel made"; else fail "and the one the panel made, $made (it said: $(tail -1 <<<"$said"))"; fi
      fi
    fi
    systemctl stop sifruno-broker-proof 2>/dev/null
    for unit in sifruno-broker sifruno; do
      if grep -qx "$unit" "$dir/running" 2>/dev/null; then systemctl start "$unit" || fail "$unit runs again"; fi
    done
    # It holds both mailboxes' passwords and the certificate's key.
    case "$dir" in /var/lib/sifpanel/outmail-?*) rm -rf -- "$dir" ;; esac
    check "the run's folder is removed" test ! -e "$dir"
    exit "$fails"
    ;;
  *)
    echo "usage: outgoing-email.guest.sh start|restart DIR PORT | fill DIR MIB | link|check|finish DIR" >&2
    exit 2
    ;;
esac
