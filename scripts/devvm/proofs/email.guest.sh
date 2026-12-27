#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh email copies it in). Proves email
# with the real Stalwart: the installer's --email steps under enforcing
# SELinux, the broker's mailbox operations, and mail itself, delivered and
# read by a mail program (email.client.py). Prints PASS/FAIL per check, and
# what the servers said. The names are under proof.test: no mail leaves the
# VM, and nothing outside it is written to.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
SECRETS=/etc/sifruno/mail
KEY="$SECRETS/api.key"
MAILPEM=/etc/stalwart/tls/mail.pem
HOST=mail.proof.test
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
A_USER="ema${RUNID}"
B_USER="emb${RUNID}"
A="${A_USER}.proof.test"
B="shop.${A}"
OUTSIDE=someone@outside.example.org
WORK="$(mktemp -d)"
fails=0
# An installed Sifruno holds the broker's state and socket: it is stopped
# for the proof and started again after it.
installed=()
for unit in sifruno.service sifruno-broker.service; do
  if systemctl is-active --quiet "$unit"; then installed+=("$unit"); systemctl stop "$unit"; fi
done
put_back() {
  systemctl stop sifruno-broker-proof 2>/dev/null
  [ "${#installed[@]}" -eq 0 ] || systemctl start "${installed[@]}"
  rm -rf -- "$WORK"
}
trap put_back EXIT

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
as_user() { # as_user USER COMMAND...
  local uid
  uid="$(id -u "$1")"
  setpriv --reuid="$uid" --regid="$uid" --clear-groups -- "${@:2}"
}
password() { # password NAME: a new password in a file the panel's user reads
  tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24 >"$WORK/$1"
  chmod 0644 "$WORK/$1"
}
# arrives USER PASSWORDFILE SUBJECT: the message is in the mailbox within a minute.
arrives() {
  local _
  for _ in $(seq 1 20); do
    grep -qF -- "$3" <<<"$(client read "$1" "$2" 2>/dev/null)" && return 0
    sleep 3
  done
  return 1
}
# locked USER PASSWORDFILE: within three minutes the mailbox refuses the sign-in.
locked() {
  local _
  for _ in $(seq 1 60); do
    # Not a pipe: with pipefail the refused client's exit status would win.
    grep -qF IMAP <<<"$(client read "$1" "$2" 2>&1)" && return 0
    sleep 3
  done
  return 1
}
revision() { drive list | python3 -c 'import json,sys
v = json.load(sys.stdin)
print(next(a["revision"] for a in (v if isinstance(v, list) else v["accounts"]) if a["id"] == sys.argv[1]))' "$1"; }
listening() { ss -Hlnt "sport = :$1" | awk '{print $4}' | sort | paste -sd ' ' -; }
answers() { # answers PORT: something listens there within two minutes
  local _
  for _ in $(seq 1 120); do [ -n "$(listening "$1")" ] && return 0; sleep 1; done
  return 1
}
installer() { # the installer's email steps, as main runs them with --email
  # In a bash of its own: in a function called with || or in a check, bash
  # would ignore the errexit that install.sh stops on.
  bash -c 'SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$1/install.sh"
    EMAIL=yes
    MAIL_HOST="$2"
    step_stalwart_files
    step_stalwart_tls
    step_stalwart_setup
    step_stalwart_start
    for change in ${CHANGES[@]+"${CHANGES[@]}"}; do echo "  changed: $change"; done' installer "$BIN" "$HOST"
}
chmod 0755 "$WORK"

echo "# Email with Stalwart"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  kernel $(uname -r)  SELinux $(getenforce)"
echo "# account A $A_USER ($A), account B $B_USER ($B), mail host $HOST"

echo
echo "## 1. The installer's --email steps"
check "SELinux is enforcing" test "$(getenforce)" = Enforcing
installer || fail "the installer's email steps run"
pid="$(systemctl show -P MainPID stalwart)"
echo "  pid $pid, $(ps -o user=,label=,rss= -p "$pid" | awk '{printf "%s %s, %d MiB in memory", $1, $2, $3/1024}')"
check "stalwart is enabled and active" bash -c 'systemctl is-enabled --quiet stalwart && systemctl is-active --quiet stalwart'
check "it runs as its own user, not as root" test "$(ps -o user= -p "$pid" | tr -d ' ')" = stalwart
for port in 25 465 587 993 18054; do echo "  port $port: $(listening "$port")"; done
for port in 25 465 587 993; do check "mail port $port listens for the network" bash -c "ss -Hlnt 'sport = :$port' | grep -qv '127.0.0.1:'"; done
check "the management port listens on 127.0.0.1 and nowhere else" test "$(listening 18054)" = 127.0.0.1:18054
check "nothing else of Stalwart's listens" test "$(ss -Hlntp | grep -F "pid=$pid," | awk '{n=split($4,p,":"); print p[n]}' | sort -un | paste -sd ' ' -)" = "25 465 587 993 18054"
check "the broker's mail secrets are root's alone" test "$(stat -c '%U:%G %a' "$SECRETS" "$SECRETS"/* | sort -u | paste -sd ' ' -)" = "root:root 600 root:root 700"
check "the mail host's certificate is root:stalwart, 0640" test "$(stat -c '%U:%G %a' "$MAILPEM")" = "root:stalwart 640"
check "the broker's key is in no process's arguments" bash -c "! ps -eo args= | grep -vF 'ps -eo' | grep -qF -f $KEY"
check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qF -f $KEY"
second="$(installer 2>&1)"
check "a second run changes nothing" bash -c "! grep '^  changed' <<<\"\$0\"" "$second"
check "and leaves Stalwart running as it was" test "$(systemctl show -P MainPID stalwart)" = "$pid"

echo
echo "## 2. The broker turns email on for a website"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started" test -S "$SOCKET"
a="$(drive create --username "$A_USER" --domain "$A" --reason 'Email proof, account A')" || fail "broker creates account A"
b="$(drive create --username "$B_USER" --domain "$B" --reason 'Email proof, account B')" || fail "broker creates account B"
a_id="$(field '["id"]' <<<"$a")" a_rev="$(field '["revision"]' <<<"$a")"
b_id="$(field '["id"]' <<<"$b")" b_rev="$(field '["revision"]' <<<"$b")"
for name in info sales weak new; do password "$name"; done
printf 'password1' >"$WORK/weak"
mail_a() { local c="$1"; shift; drive "$c" --id "$a_id" --revision "$a_rev" "$@"; }
mail_b() { local c="$1"; shift; drive "$c" --id "$b_id" --revision "$b_rev" "$@"; }
check "before that email is off" test "$(drive email-show --id "$a_id" | field '["hosted"]')" = False
refused "and has no mailboxes to make" "email is off" mail_a mailbox-create --mailbox info --password-file "$WORK/info" --mailbox-mib 50
refused "mail for the domain is not taken in" "550" client deliver "$OUTSIDE" "info@$A"
shown="$(mail_a email-enable --allowance-mib 100)" || fail "the broker turns email on for A"
echo "  DNS records it needs:"
python3 -c 'import json,sys
for s in json.load(sys.stdin)["records"]:
    for v in s["values"]: print("   ", s["name"], s["type"], v if len(v) < 90 else v[:87] + "...")' <<<"$shown"
check "MX, SPF, DMARC and two DKIM keys are named" python3 -c 'import json,sys
sets = json.loads(sys.argv[1])["records"]
have = [(s["name"], s["type"], " ".join(s["values"])) for s in sets]
assert any(t == "MX" and sys.argv[2] in v for _, t, v in have)
assert any(t == "TXT" and "v=spf1" in v for _, t, v in have)
assert any("_dmarc" in n for n, _, _ in have)
assert sum("_domainkey" in n for n, _, _ in have) == 2' "$shown" "$HOST"
mail_a mailbox-create --mailbox info --password-file "$WORK/info" --mailbox-mib 50 >/dev/null || fail "mailbox info is made"
refused "a second mailbox of the same name" "the mailbox exists" mail_a mailbox-create --mailbox info --password-file "$WORK/sales" --mailbox-mib 50
refused "a password that is easy to guess" "easy to guess" mail_a mailbox-create --mailbox sales --password-file "$WORK/weak" --mailbox-mib 50
printf '{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g=' >"$WORK/weak"
refused "one that the mail server would store as another one's hash" "invalid" mail_a mailbox-create --mailbox sales --password-file "$WORK/weak" --mailbox-mib 50
refused "a mailbox past the website's allowance" "allowance" mail_a mailbox-create --mailbox sales --password-file "$WORK/sales" --mailbox-mib 51
shown="$(mail_a mailbox-create --mailbox sales --password-file "$WORK/sales" --mailbox-mib 50)" || fail "mailbox sales is made"
check "the website has the two mailboxes" test "$(field '["mailboxes"][0]["name"]' <<<"$shown") $(field '["mailboxes"][1]["name"]' <<<"$shown")" = "info sales"
refused "another account's website under this domain does not get its mail" "" mail_b mailbox-create --mailbox info --password-file "$WORK/info" --mailbox-mib 50
check "no password reached the broker's records or the journal" bash -c "! grep -rqFf '$WORK/info' '$STATE' && ! journalctl -b --no-pager -o cat | grep -qFf '$WORK/info'"

echo
echo "## 3. Mail"
check "a message from outside is accepted" client deliver "$OUTSIDE" "info@$A" --subject "from outside"
check "and is in the mailbox" arrives "info@$A" "$WORK/info" "from outside"
refused "a mailbox that does not exist" "550" client deliver "$OUTSIDE" "nobody@$A"
refused "mail for elsewhere is not passed on (no open relay)" "550" client deliver "$OUTSIDE" victim@example.net
refused "nor with a hosted address as its sender" "50" client deliver "info@$A" victim@example.net
refused "the panel's own mail account takes nothing" "550" client deliver "$OUTSIDE" sifruno-broker@panel.sifruno.internal
offers="$(client before-tls)"
echo "  587 before TLS offers: $offers"
check "587 offers no sign-in before TLS" bash -c "! grep -qw auth <<<'$offers'"
check "a mail program signs in on 465 and sends" client submit "info@$A" "$WORK/info" "sales@$A" --subject "by 465"
check "and on 587 with STARTTLS" client submit "info@$A" "$WORK/info" "sales@$A" --subject "by 587" --port 587
check "both arrive" bash -c "$(declare -f arrives client); BIN=$BIN HOST=$HOST; arrives sales@$A $WORK/sales 'by 465' && arrives sales@$A $WORK/sales 'by 587'"
check "signed with the domain's DKIM key" bash -c "python3 $BIN/email.client.py --host $HOST read sales@$A $WORK/sales --headers | grep -q 'd=$A;'"
refused "one mailbox cannot send as another" "50" client submit "info@$A" "$WORK/info" "sales@$A" --sender "sales@$A"
refused "a wrong password" "535" client submit "info@$A" "$WORK/sales" "sales@$A"

echo
echo "## 4. A new password, a full mailbox and a suspended website"
mail_a mailbox-password --mailbox info --password-file "$WORK/new" >/dev/null || fail "the password is changed"
refused "the old password stops at once" "IMAP" client read "info@$A" "$WORK/info"
check "the new one works, and the mail is still there" arrives "info@$A" "$WORK/new" "from outside"
for n in 1 2; do check "20 MiB message $n is accepted" client deliver "$OUTSIDE" "info@$A" --subject "large $n" --mib 20; done
check "both are in the mailbox" arrives "info@$A" "$WORK/new" "large 2"
check "a third, past the mailbox's 50 MiB, is taken in all the same" client deliver "$OUTSIDE" "info@$A" --subject "large 3" --mib 20
sleep 20
check "and is not put in the mailbox: it waits" bash -c "! grep -q 'large 3' <<<'$(client read "info@$A" "$WORK/new")'"
used="$(drive email-show --id "$a_id" | field '["mailboxes"][0]["used_bytes"]')"
echo "  the panel shows $((used / 1024 / 1024)) MiB used"
check "the space shown is what the messages take" test "$used" -gt $((40 * 1024 * 1024)) -a "$used" -lt $((50 * 1024 * 1024))
mail_a email-allowance --allowance-mib 200 >/dev/null || fail "the allowance is raised"
mail_a mailbox-quota --mailbox info --mailbox-mib 100 >/dev/null || fail "the mailbox is made larger"
# Stalwart tries again after 2, 5, 10 and 15 minutes, and so on for 3 days.
waited=no
for _ in $(seq 12); do if arrives "info@$A" "$WORK/new" "large 3"; then waited=yes; break; fi; done
check "once the mailbox is larger, the waiting message arrives" test "$waited" = yes
suspended="$(drive state --id "$a_id" --revision "$a_rev" --state suspended --reason 'Email proof')" || fail "account A is suspended"
a_rev="$(field '["account"]["revision"]' <<<"$suspended" 2>/dev/null || field '["revision"]' <<<"$suspended")"
refused "a suspended website's mailbox cannot sign in" "IMAP" client read "sales@$A" "$WORK/sales"
refused "nor send" "not authorized" client submit "sales@$A" "$WORK/sales" "info@$A"
check "mail to it is still taken in" client deliver "$OUTSIDE" "sales@$A" --subject "while suspended"
resumed="$(drive state --id "$a_id" --revision "$a_rev" --state active --reason 'Email proof')" || fail "account A is resumed"
a_rev="$(field '["account"]["revision"]' <<<"$resumed" 2>/dev/null || field '["revision"]' <<<"$resumed")"
check "and is there after it is resumed" arrives "sales@$A" "$WORK/sales" "while suspended"
# The mail server answers four of the broker's requests at once; many open
# Email pages must not keep a suspend from reaching the mailboxes.
readers=()
for _ in $(seq 20); do
  drive email-show --id "$a_id" >/dev/null 2>&1 &
  readers+=($!)
done
suspended="$(drive state --id "$a_id" --revision "$a_rev" --state suspended --reason 'Email proof')" || fail "account A is suspended among 20 reads"
check "a suspend among 20 reads of the Email page reaches the mailboxes at once" bash -c "! grep -q mailboxes_pending <<<'$suspended'"
refused "and the mailbox is locked" "IMAP" client read "sales@$A" "$WORK/sales"
wait "${readers[@]}" || true
resumed="$(drive state --id "$a_id" --revision "$(revision "$a_id")" --state active --reason 'Email proof')" || fail "account A is resumed after the reads"
a_rev="$(revision "$a_id")"
systemctl stop stalwart
suspended="$(drive state --id "$a_id" --revision "$a_rev" --state suspended --reason 'Email proof')" || fail "account A is suspended while the mail server is stopped"
check "a suspend while the mail server is stopped says that its mailboxes do not follow yet" grep -q '"mailboxes_pending": *true' <<<"$suspended"
a_rev="$(revision "$a_id")"
systemctl start stalwart
answers 993
check "once it runs again, the broker locks them by itself" locked "sales@$A" "$WORK/sales"
resumed="$(drive state --id "$a_id" --revision "$a_rev" --state active --reason 'Email proof')" || fail "account A is resumed again"
a_rev="$(revision "$a_id")"
check "and a resume opens them" arrives "sales@$A" "$WORK/sales" "while suspended"

echo
echo "## 5. Forwarders and the catch-all"
# Both websites are on this server, so no mail leaves the VM here either.
password box
password temp
mail_b email-enable --allowance-mib 50 >/dev/null || fail "the broker turns email on for B"
mail_b mailbox-create --mailbox box --password-file "$WORK/box" --mailbox-mib 50 >/dev/null || fail "mailbox box is made for B"
shown="$(mail_a forwarder-create --mailbox team --forward-to "info@$A" --forward-to "box@$B")" || fail "forwarder team is made"
echo "  $(python3 -c 'import json,sys; print("; ".join(f["name"] + " to " + ", ".join(f["to"]) for f in json.load(sys.stdin)["forwarders"]))' <<<"$shown")"
check "the website has the forwarder with both addresses" python3 -c 'import json,sys
assert [(f["name"], sorted(f["to"])) for f in json.loads(sys.argv[1])["forwarders"]] == [("team", sorted(sys.argv[2:]))]' "$shown" "info@$A" "box@$B"
# named_by ID MAILBOX: the websites whose forwarders lead to the mailbox.
named_by() { drive email-show --id "$1" | python3 -c 'import json,sys
print(", ".join(next(m for m in json.load(sys.stdin)["mailboxes"] if m["name"] == sys.argv[1]).get("named_by", {}).get("domains", [])))' "$2"; }
check "the other website's mailbox says whose forwarder leads to it" test "$(named_by "$b_id" box)" = "$A"
check "the website's own does not" test -z "$(named_by "$a_id" info)"
check "mail to it from outside is accepted" client deliver "$OUTSIDE" "team@$A" --subject "for the team"
check "and is in the website's mailbox" arrives "info@$A" "$WORK/new" "for the team"
check "and in the other website's" arrives "box@$B" "$WORK/box" "for the team"
refused "nobody signs in as a forwarder" "IMAP" client read "team@$A" "$WORK/new"
refused "nor asks the mail server where it leads" "252" client expand "box@$B" "$WORK/box" "team@$A"
refused "a mailbox under a forwarder's name" "the forwarder exists" mail_a mailbox-create --mailbox team --password-file "$WORK/temp" --mailbox-mib 50
refused "a forwarder under a mailbox's name" "the mailbox exists" mail_a forwarder-create --mailbox info --forward-to "box@$B"
refused "a second forwarder of the same name" "the forwarder exists" mail_a forwarder-create --mailbox team --forward-to "box@$B"
refused "a forwarder to a misspelled address of the website" "does not exist" mail_a forwarder-create --mailbox typo --forward-to "inof@$A"
refused "or of another website here" "does not exist" mail_a forwarder-create --mailbox typo --forward-to "bxo@$B"
refused "a forwarder to itself" "invalid" mail_a forwarder-create --mailbox self --forward-to "self@$A"
refused "a forwarder to a forwarder" "the address is a forwarder" mail_a forwarder-create --mailbox chain --forward-to "team@$A"
refused "or to another website's, which is not told" "does not exist" mail_b forwarder-create --mailbox chain --forward-to "team@$A"
refused "an address with an ending the mail server does not know" "(anna@outside.example.con)" mail_a forwarder-create --mailbox typo --forward-to "info@$A" --forward-to anna@outside.example.con
refused "an address that does not exist takes no mail" "550" client deliver "$OUTSIDE" "guess@$A"
refused "a catch-all must be a mailbox of the website" "no such mailbox" mail_a catch-all --mailbox team
mail_a catch-all --mailbox info >/dev/null || fail "the catch-all is set"
check "with a catch-all it does" client deliver "$OUTSIDE" "guess@$A" --subject "for guess"
check "and the mail is in that mailbox" arrives "info@$A" "$WORK/new" "for guess"
mail_a mailbox-create --mailbox temp --password-file "$WORK/temp" --mailbox-mib 50 >/dev/null || fail "mailbox temp is made"
mail_a forwarder-create --mailbox only --forward-to "temp@$A" >/dev/null || fail "forwarder only is made"
mail_a forwarder-change --mailbox team --forward-to "temp@$A" --forward-to "box@$B" >/dev/null || fail "forwarder team is changed"
seen="$(drive email-show --id "$a_id" | field '["version"]')"
mail_a catch-all --mailbox temp >/dev/null || fail "the catch-all is changed"
refused "a change for what was there before that" "changed since it was read" mail_a mailbox-delete --mailbox temp --email-version "$seen"
shown="$(mail_a mailbox-delete --mailbox temp)" || fail "mailbox temp is deleted"
last="$(python3 -c 'import json,sys; print(", ".join((e["action"] + " " + e.get("mailbox", "")).strip() for e in json.load(sys.stdin)["recent"][-4:]))' <<<"$shown")"
echo "  the journal: $last"
check "deleting a mailbox first takes it out of the catch-all and the forwarders" test "$last" = "catch_all_off, forwarder_deleted only, forwarder_changed team, mailbox_deleted temp"
refused "so mail that led only there is refused, not lost" "550" client deliver "$OUTSIDE" "only@$A"
refused "nor does an address that does not exist take mail" "550" client deliver "$OUTSIDE" "guess@$A"
check "and the forwarder with another address goes on" client deliver "$OUTSIDE" "team@$A" --subject "after the delete"
check "to that address" arrives "box@$B" "$WORK/box" "after the delete"
mail_a forwarder-create --mailbox extra --forward-to "box@$B" >/dev/null || fail "forwarder extra is made"
mail_a catch-all --mailbox info >/dev/null || fail "the catch-all is set again"
suspended="$(drive state --id "$a_id" --revision "$a_rev" --state suspended --reason 'Email proof')" || fail "account A is suspended"
a_rev="$(revision "$a_id")"
check "a suspended website's forwarder still takes mail" client deliver "$OUTSIDE" "team@$A" --subject "forwarded while suspended"
check "and passes it on" arrives "box@$B" "$WORK/box" "forwarded while suspended"
refused "and cannot be changed" "conflict" mail_a forwarder-change --mailbox team --forward-to "info@$A"
check "but a forwarder can be deleted" mail_a forwarder-delete --mailbox extra
check "and the catch-all turned off" mail_a catch-all
refused "after which they take no mail" "550" client deliver "$OUTSIDE" "extra@$A"
resumed="$(drive state --id "$a_id" --revision "$a_rev" --state active --reason 'Email proof')" || fail "account A is resumed"
a_rev="$(revision "$a_id")"
# told LOST MISSING: the addresses website A's forwarder team loses mail to,
# and those that website B's email names as missing, with whose forwarders
# lead to them.
told() {
  local lost missing
  lost="$(drive email-show --id "$a_id" | python3 -c 'import json,sys; print(" ".join(next(f for f in json.load(sys.stdin)["forwarders"] if f["name"] == "team").get("lost", [])))')"
  missing="$(drive email-show --id "$b_id" | python3 -c 'import json,sys; print(" ".join(m["address"] + " from " + ",".join(m["named_by"]["domains"]) for m in json.load(sys.stdin).get("missing", [])))')"
  [ "$lost|$missing" = "$1|$2" ]
}
check "neither website is told of a lost address while all exist" told "" ""
mail_b mailbox-delete --mailbox box >/dev/null || fail "mailbox box is deleted"
check "after B deletes its mailbox, A is told which mail is lost and B which address is missing" told "box@$B" "box@$B from $A"
refused "a forwarder of B under that name" "($A)" mail_b forwarder-create --mailbox box --forward-to "$OUTSIDE"
mail_b email-disable --domain "$B" >/dev/null || fail "email is turned off for B"
check "with B's email off its mail goes elsewhere, and B is still told" told "" "box@$B from $A"
mail_b email-enable --allowance-mib 50 >/dev/null || fail "email is on for B again"
check "from the moment it is on that mail is lost, and both are told" told "box@$B" "box@$B from $A"
mail_b mailbox-create --mailbox box --password-file "$WORK/box" --mailbox-mib 50 >/dev/null || fail "mailbox box is made again"
check "until B makes the mailbox" told "" ""
check "which then gets the forwarder's mail" client deliver "$OUTSIDE" "team@$A" --subject "box again"
check "as before" arrives "box@$B" "$WORK/box" "box again"
mail_a forwarder-delete --mailbox team >/dev/null || fail "forwarder team is deleted"
refused "a deleted forwarder takes no mail" "550" client deliver "$OUTSIDE" "team@$A"
mail_b forwarder-create --mailbox away --forward-to "$OUTSIDE" >/dev/null || fail "forwarder away is made for B"
mail_b mailbox-delete --mailbox box >/dev/null || fail "mailbox box is deleted"
refused "an account with only a forwarder left is not deleted" "still hosted" drive delete --id "$b_id" --revision "$b_rev" --reason 'Email proof'
shown="$(mail_b email-disable --domain "$B")" || fail "email is turned off for B"
check "turning email off takes the forwarder along" test "$(field '["hosted"]' <<<"$shown") $(field '["forwarders"]' <<<"$shown")" = "False []"
# A new Stalwart takes 25 messages an hour from one sender's domain to one
# address, over all sending servers. The installer turns that off.
password busy
mail_a mailbox-create --mailbox busy --password-file "$WORK/busy" --mailbox-mib 50 >/dev/null || fail "mailbox busy is made"
# all_there SUBJECT: its 30 messages are in the mailbox within four minutes.
all_there() {
  local _
  for _ in $(seq 80); do
    [ "$(client read "busy@$A" "$WORK/busy" 2>/dev/null | grep -cF -- "$1")" = 30 ] && return 0
    sleep 3
  done
  return 1
}
check "30 messages of one provider, from three of its servers, are taken in" client deliver anna@provider.example.org "busy@$A" --servers 3 --count 10 --subject "by a provider"
check "30 of the website's contact form too" client submit "sales@$A" "$WORK/sales" "busy@$A" --count 30 --subject "by the form"
check "30 bounces from six servers too" client deliver "" "busy@$A" --servers 6 --count 5 --first 11 --subject "a bounce"
check "a stranger names the address 200 times as another provider" client deliver x@other.example.org "busy@$A" --servers 1 --count 200 --first 21 --name-only
refused "his server is then told to wait" "452" client deliver x@other.example.org "busy@$A" --servers 1 --first 21 --name-only
check "and 30 messages of that provider are taken in" client deliver bob@other.example.org "busy@$A" --servers 3 --count 10 --first 31 --subject "by the other one"
for subject in "by a provider" "by the form" "a bounce" "by the other one"; do check "all 30 are in the mailbox: $subject" all_there "$subject"; done

echo
echo "## 6. What a website's own processes can reach"
for path in "$KEY" "$SECRETS/client.key" "$MAILPEM" /etc/stalwart/config.json /etc/stalwart/tls/mgmt.key; do
  check "the site's user cannot read $path" bash -c "[ -e '$path' ] && ! setpriv --reuid=$(id -u "$A_USER") --regid=$(id -g "$A_USER") --clear-groups -- cat '$path'"
done
check "nor list the mail store" bash -c "! setpriv --reuid=$(id -u "$A_USER") --regid=$(id -g "$A_USER") --clear-groups -- ls /var/lib/stalwart"
said="$(as_user "$A_USER" curl -sS -k --max-time 20 https://127.0.0.1:18054/jmap/session 2>&1)"
echo "  the management port says to it: $said"
check "the management port refuses a caller without the broker's certificate" bash -c "grep -qiE 'certificate|alert' <<<\"\$0\"" "$said"

echo
echo "## 7. The mail host's certificate"
cert="$(drive mail-certificate-show)"
echo "  now: $(python3 -c 'import json,sys; c=json.load(sys.stdin); print(c["host"], "self-signed" if c.get("self_signed") else "issued", c["fingerprint"])' <<<"$cert")"
check "it is for $HOST" test "$(field '["host"]' <<<"$cert")" = "$HOST"
check "the mail ports show it" test "$(client certificate)" = "$(field '["fingerprint"]' <<<"$cert")"
(
  cd "$WORK" || exit 1
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.pem -days 30 -subj "/CN=Email proof CA" \
    -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign
  for name in "$HOST" other.proof.test; do
    openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$name.key" -out "$name.csr" -subj "/CN=$name"
    printf 'subjectAltName=DNS:%s\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' "$name" >"$name.ext"
    openssl x509 -req -in "$name.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -days 30 -extfile "$name.ext" -out "$name.pem"
  done
  chmod 0644 ./*.pem ./*.key
) >/dev/null 2>&1 || fail "test certificates are made"
before="$(sha256sum "$MAILPEM")"
pid="$(systemctl show -P MainPID stalwart)"
refused "a certificate for another host" "certificate" drive mail-certificate --cert-file "$WORK/other.proof.test.pem" --key-file "$WORK/other.proof.test.key"
refused "a certificate with another one's key" "invalid" drive mail-certificate --cert-file "$WORK/$HOST.pem" --key-file "$WORK/other.proof.test.key"
check "neither changed the file" test "$(sha256sum "$MAILPEM")" = "$before"
set="$(drive mail-certificate --cert-file "$WORK/$HOST.pem" --key-file "$WORK/$HOST.key")" || fail "the broker replaces the certificate"
check "the mail server confirmed that it reads the new one" test "$(field '["reloaded"]' <<<"$set")" = True
new="$(field '["certificate"]["fingerprint"]' <<<"$set")"
echo "  new: $new"
check "993 and 465 show it" test "$(client certificate) $(client certificate --port 465)" = "$new $new"
check "without a restart" test "$(systemctl show -P MainPID stalwart)" = "$pid"
check "a mail program that checks certificates signs in" client --ca "$WORK/ca.pem" read "sales@$A" "$WORK/sales"
check "the file is still root:stalwart, 0640" test "$(stat -c '%U:%G %a' "$MAILPEM")" = "root:stalwart 640"
kept="$(installer 2>&1)"
check "the installer run again keeps it" bash -c "[ \"\$(sha256sum <$MAILPEM)\" = \"\$(cat '$WORK/$HOST.pem' - <'$WORK/$HOST.key' | sha256sum)\" ] || ! grep '^  changed' <<<\"\$0\"" "$kept"

echo
echo "## 8. A restart, and deleting"
systemctl restart stalwart
answers 18054 && answers 993
check "after a restart the mail is there" arrives "info@$A" "$WORK/new" "from outside"
check "and the new certificate is shown" test "$(client certificate)" = "$new"
refused "an account is not deleted while its email is hosted" "still hosted" drive delete --id "$a_id" --revision "$a_rev" --reason 'Email proof'
systemctl stop stalwart
refused "nor while the mail server cannot say" "did not say" drive delete --id "$a_id" --revision "$a_rev" --reason 'Email proof'
systemctl start stalwart
answers 18054 && answers 993
mail_a mailbox-delete --mailbox sales >/dev/null || fail "mailbox sales is deleted"
refused "a deleted mailbox takes no mail" "550" client deliver "$OUTSIDE" "sales@$A"
mail_a mailbox-create --mailbox sales --password-file "$WORK/sales" --mailbox-mib 50 >/dev/null || fail "a mailbox is made under the old name"
check "one made again under its name is empty" test "$(client read "sales@$A" "$WORK/sales")" = "no messages"
refused "turning email off for a domain typed wrong" "" mail_a email-disable --domain "x$A"
mail_a email-disable --domain "$A" >/dev/null || fail "email is turned off"
refused "after that no mail is taken in" "550" client deliver "$OUTSIDE" "info@$A"
refused "and no one signs in" "IMAP" client read "info@$A" "$WORK/new"
shown="$(drive email-show --id "$a_id")"
echo "  journal: $(python3 -c "import json,sys; print(', '.join(e['action'] for e in json.load(sys.stdin)['recent']))" <<<"$shown")"
check "the account can then be deleted" drive delete --id "$a_id" --revision "$a_rev" --reason 'Email proof done'
check "and the other one" drive delete --id "$b_id" --revision "$b_rev" --reason 'Email proof done'

echo
echo "## 9. SELinux and secrets"
# shellcheck disable=SC2086 # a date and a time
denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $STARTED 2>/dev/null | grep 'denied' | grep -E 'stalwart|sifruno|hostbroker' || true)"
[ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
check "no denial for Stalwart or the broker during this proof" test -z "$denials"
check "the broker's key is still nowhere in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qF -f $KEY"

systemctl stop sifruno-broker-proof
echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
exit "$((fails > 0))"
