#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh mail-auto copies it in).
#   mail-auto.guest.sh start DIR PORT  a mail server as an older release set it up, website B with mailboxes, the panel
#   mail-auto.guest.sh mailboxes DIR   email for website A, which the panel has made
#   mail-auto.guest.sh upgrade DIR     run the installer's email steps again, as an update does
#   mail-auto.guest.sh shown DIR       what the mail server has for the mailbox info, as JSON
#   mail-auto.guest.sh reply DIR       real mail, and who gets the automatic reply
#   mail-auto.guest.sh spam DIR        where real mail goes, by folder and by sender
#   mail-auto.guest.sh keys DIR        what the broker's two keys open, and what they do not
#   mail-auto.guest.sh finish DIR      put the server back, remove DIR
# Run proof.sh email first: it installs Stalwart for mail.proof.test.
# Website A, which the panel makes, has the mailboxes info, which gets the settings, and quiet, which
# gets none; website B, which the broker makes, has anna and bert, who write to info as signed-in mail
# programs do, so their mail is not judged as spam. Mail from elsewhere comes
# from outside.example.org, which mail-auto.outside.py stands in for: for the
# run Stalwart asks it for every name, so no mail leaves the VM.
# shellcheck disable=SC2317,SC2329 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
SECRETS=/etc/sifruno/mail
HOST=mail.proof.test
OUTSIDE=someone@outside.example.org
# What Stalwart 1.4.0 takes for spam whatever else is in the letter: this, as
# the whole subject (crates/spam-filter/src/analysis/subject.rs).
GTUBE='XJS*C4JDBQADN1.NSBN3*2IDNEN*GTUBE-STANDARD-ANTI-UBE-TEST-EMAIL*C.34X'
NS=sifmailauto
NEAR=192.0.2.1
FAR=192.0.2.2
KEEP=/run/sifruno-mail-auto # root's alone: a key, and the mail server's DNS
DROPIN=/run/systemd/system/stalwart.service.d/mail-auto-proof.conf
SETTLE=12 # seconds after a letter has come in which a reply would have too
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
keys() { python3 "$BIN/mail-auto.keys.py" "$@"; }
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
answers() { # answers PORT: something listens there within two minutes
  local _
  for _ in $(seq 1 120); do [ -n "$(ss -Hlnt "sport = :$1")" ] && return 0; sleep 1; done
  return 1
}
mail_answers() { answers 18054 && answers 993 && answers 25 && answers 465; }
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
stop_panel() { # it finishes what it is doing first, which takes a while
  local _
  pkill -x sifruno 2>/dev/null
  for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || return 0; sleep 0.5; done
  return 1
}
start_panel() { # start_panel DIR PORT
  local _
  stop_panel || return 1
  cd "$1" || exit 1
  runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$2 --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --https-listen 127.0.0.1:18443 --panel-host panel.proof.test >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$2/" && return 0; sleep 2; done
  return 1
}
revision() { drive list | python3 -c 'import json,sys
print(next(a["revision"] for a in json.load(sys.stdin) if a["id"] == sys.argv[1]))' "$1"; }

dir="${2:-}"
[ -n "$dir" ] || { echo "usage: mail-auto.guest.sh start DIR PORT | mailboxes|upgrade|shown|reply|spam|keys|finish DIR" >&2; exit 2; }
# id_of DOMAIN: the website's id, and nothing when there is none.
id_of() { drive list | python3 -c 'import json,sys
print(next((a["id"] for a in json.load(sys.stdin) if a["domain"] == sys.argv[1]), ""))' "$1"; }
if [ "${1:-}" != start ] && [ -f "$dir/websites" ]; then
  read -r A B <"$dir/websites"
  a_id="$(id_of "$A")" b_id="$(id_of "$B")"
fi
mail_a() { local c="$1"; shift; drive "$c" --id "$a_id" --revision "$(revision "$a_id")" "$@"; }
mail_b() { local c="$1"; shift; drive "$c" --id "$b_id" --revision "$(revision "$b_id")" "$@"; }
settings() { drive mailbox-settings --id "$a_id" --mailbox info; }
at() { case "$1" in info | quiet) echo "$1@$A" ;; *) echo "$1@$B" ;; esac; }
# got NAME FOLDER SUBJECT: how many letters whose subject begins so are in
# that folder of the mailbox. Prints "?" when it could not be read, which is
# no number: a check for none must not pass on that.
got() {
  client letters "$(at "$1")" "$dir/$1.password" 2>/dev/null | python3 -c 'import json,sys
lines = sys.stdin.read().splitlines()
letters = [json.loads(l) for l in lines[:-1]]
print(sum(m["folder"] == sys.argv[1] and m["subject"].startswith(sys.argv[2]) for m in letters) if lines[-1:] == ["end"] else "?")' "$2" "$3"
}
# last NAME SUBJECT FIELD...: these of the newest such letter.
last() {
  client letters "$(at "$1")" "$dir/$1.password" 2>/dev/null | python3 -c 'import json,sys
found = [m for m in map(json.loads, (l for l in sys.stdin if l.startswith("{"))) if m["subject"].startswith(sys.argv[1])]
print(" ".join(f"{k}=[{found[-1][k]}]" for k in sys.argv[2:]) if found else "none")' "${@:2}"
}
within() { # within NAME FOLDER SUBJECT N: N such letters are there within a minute, and no more
  local _ n
  for _ in $(seq 20); do
    n="$(got "$1" "$2" "$3")"
    if [ "$n" -ge "$4" ] 2>/dev/null; then [ "$n" -eq "$4" ]; return; fi
    sleep 3
  done
  return 1
}
# write NAME SUBJECT [OPTIONS]: a letter from this mailbox of B to info, until it is there.
write() {
  local who="$1" subject="$2" said
  shift 2
  if ! said="$(client submit "$(at "$who")" "$dir/$who.password" "info@$A" --subject "$subject" "$@" 2>&1)"; then
    fail "$who's letter \"$subject\" is sent (it said: $(tail -1 <<<"$said"))"
  elif ! within info INBOX "$subject" 1; then
    fail "$who's letter \"$subject\" is in info's inbox"
  fi
}
# outside N SUBJECT [TO]: a letter from the other server's address 127.0.9.N.
outside() {
  client deliver "$OUTSIDE" "${3:-info@$A}" --servers 1 --first "$1" --subject "$2" \
    --header 'MIME-Version: 1.0' --header 'Content-Type: text/plain; charset=utf-8'
}
# lands WHAT FOLDER NAME SUBJECT COMMAND...: the letter that the command sends
# to this mailbox is in this folder within a minute, and not in the other.
lands() {
  local what="$1" folder="$2" name="$3" subject="$4" inbox junk now="" said _
  shift 4
  inbox="$(got "$name" INBOX "$subject")" junk="$(got "$name" "Junk Mail" "$subject")"
  if ! said="$("$@" 2>&1)"; then
    fail "$what (the letter was not taken: $(tail -1 <<<"$said"))"
    return
  fi
  for _ in $(seq 20); do
    if [ "$(got "$name" INBOX "$subject")" -gt "$inbox" ] 2>/dev/null; then now=INBOX; break; fi
    if [ "$(got "$name" "Junk Mail" "$subject")" -gt "$junk" ] 2>/dev/null; then now="Junk Mail"; break; fi
    sleep 3
  done
  if [ "$now" = "$folder" ]; then pass "$what"; else fail "$what (it is in: ${now:-neither}; $(last "$name" "$subject" spam status why))"; fi
}
# unsaid ACTION: the newest of the website's email events, this kind among
# them, hold nothing that a person typed.
unsaid() {
  local said
  said="$(drive email-show --id "$a_id" | python3 -c 'import json,sys; print(json.dumps(json.load(sys.stdin)["recent"]))')"
  echo "  note  the broker's journal: $(python3 -c 'import json,sys; print(" ".join(e["action"] for e in json.loads(sys.argv[1])))' "$said")"
  check "the journal of the website's email has what was changed ($1)" grep -qF "\"$1\"" <<<"$said"
  check "and nothing that was typed" bash -c "! grep -qE 'Away|[?]utf-8[?]|hello|Reply [0-9]|outside[.]example' <<<\"\$0\"" "$said"
}
by_hand() { client submit "$(at "$1")" "$dir/$1.password" "info@$A" --subject "$2"; }
# queued: how many automatic replies the mail server has sent, by its own log.
queued() { journalctl -b -u stalwart --no-pager -o cat "MESSAGE=Queued autogenerated message for delivery" 2>/dev/null | grep -c Queued; }
# What a person types and no mail server or mail program may take for anything
# but text: the end looks like a part that is encoded.
subject_of() { printf 'Away %s: "back" on Monday; غائب \\ <b> =?utf-8?q?x?=' "$1"; }
reply_on() { # reply_on N [DAYS...]: the N-th reply, with a text of its own, which every sender may get once
  local n="$1"
  shift
  { printf 'Reply %s of this proof.\n' "$n"; cat "$dir/text"; } >"$dir/text.$n"
  chmod 0644 "$dir/text.$n"
  mail_a mailbox-reply --mailbox info --reply-on --subject "$(subject_of "$n")" --text-file "$dir/text.$n" "$@" >/dev/null || fail "reply $n is turned on"
}
none() { # none WHAT NAME N: a while after the last letter this sender has no reply N
  local n
  sleep "$SETTLE"
  n="$(got "$2" INBOX "Away $3:")"
  if [ "$n" = 0 ]; then pass "$1"; else fail "$1 (there are: $n)"; fi
}
one() { # one WHAT NAME N
  if within "$2" INBOX "Away $3:" 1; then pass "$1"; else fail "$1 (there are: $(got "$2" INBOX "Away $3:"))"; fi
}
no_denials() {
  local all denials
  # shellcheck disable=SC2046 # a date and a time
  if ! all="$(LC_ALL=C ausearch --input-logs -m AVC,USER_AVC -ts $(cat "$dir/started") 2>&1)" && ! grep -qF '<no matches>' <<<"$all"; then
    # It answers 1 also when it cannot search.
    fail "the audit log is searched for what SELinux denied: $(tail -1 <<<"$all")"
    return
  fi
  denials="$(grep 'denied' <<<"$all" | grep -E 'stalwart|sifruno|hostbroker')"
  [ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
  check "SELinux is enforcing, and denied nothing to the mail server or the broker" test "$(getenforce)/$denials" = "Enforcing/"
}

case "${1:-}" in
  start)
    port="$3"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    # In the form ausearch takes in the C locale it is run in.
    LC_ALL=C date '+%x %X' >"$dir/started"
    check "Stalwart runs (run proof.sh email first)" systemctl is-active --quiet stalwart
    # finish starts what ran before, and nothing else.
    for unit in sifruno-broker sifruno; do
      if systemctl is-active --quiet "$unit"; then echo "$unit"; fi
    done >"$dir/running"
    systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null

    echo "## The installer's email steps, this release's"
    installer || fail "the installer's email steps run"
    check "there are two keys for the broker, root's alone" test "$(stat -c '%n %U:%G %a' "$SECRETS/api.key" "$SECRETS/settings.key" | paste -sd ' ' -)" = "$SECRETS/api.key root:root 600 $SECRETS/settings.key root:root 600"
    check "and they are not the same" bash -c "! cmp -s $SECRETS/api.key $SECRETS/settings.key"
    second="$(installer 2>&1)" || fail "the installer's email steps run a second time"
    check "a second run changes nothing" bash -c "! grep '^  changed' <<<\"\$0\"" "$second"
    # As a release before this one left it: everything but the second key.
    install -d -m 0700 "$KEEP"
    mv -- "$SECRETS/settings.key" "$KEEP/settings.key"
    sha256sum "$SECRETS/api.key" >"$KEEP/api.sum"

    echo "## The world outside"
    ip netns add "$NS" && ip link add sifma0 type veth peer name sifma1 && ip link set sifma1 netns "$NS" &&
      ip addr add "$NEAR/30" dev sifma0 && ip link set sifma0 up &&
      ip netns exec "$NS" ip addr add "$FAR/30" dev sifma1 && ip netns exec "$NS" ip link set sifma1 up &&
      ip netns exec "$NS" ip link set lo up
    nohup ip netns exec "$NS" python3 "$BIN/mail-auto.outside.py" "$FAR" "$dir/outside.mail" >"$dir/outside.log" 2>&1 </dev/null &
    for _ in $(seq 60); do [ -n "$(ip netns exec "$NS" ss -Hlnt 'sport = :25')" ] && break; sleep 1; done
    check "its DNS is reached from here" timeout 5 bash -c "</dev/tcp/$FAR/53"
    check "and its mail server" timeout 5 bash -c "</dev/tcp/$FAR/25"
    printf 'nameserver %s\noptions timeout:2 attempts:2\n' "$FAR" >"$KEEP/resolv.conf"
    chmod 0644 "$KEEP/resolv.conf"
    chcon --reference /etc/resolv.conf "$KEEP/resolv.conf" 2>/dev/null
    install -d -m 0755 "$(dirname "$DROPIN")"
    printf '[Service]\nBindReadOnlyPaths=%s/resolv.conf:/etc/resolv.conf\n' "$KEEP" >"$DROPIN"
    systemctl daemon-reload
    systemctl restart stalwart
    check "Stalwart runs with that DNS" mail_answers
    check "and with no other" test "$(nsenter -t "$(systemctl show -P MainPID stalwart)" -m grep '^nameserver' /etc/resolv.conf)" = "nameserver $FAR"

    echo "## The broker, website B and the panel"
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker runs" test -S "$SOCKET"
    run="$(date +%s)"
    run="${run: -5}"
    A="ma$run.proof.test" B="mb$run.proof.test"
    printf '%s %s\n' "$A" "$B" >"$dir/websites"
    printf '%s\n' "$A" >"$dir/domain"
    for name in info quiet anna bert; do
      tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24 >"$dir/$name.password"
      chmod 0644 "$dir/$name.password"
    done
    drive create --username "mb$run" --domain "$B" --reason 'Automatic reply proof' >/dev/null || fail "the broker creates website B"
    b_id="$(id_of "$B")"
    mail_b email-enable --allowance-mib 100 >/dev/null || fail "email is turned on for B"
    for name in anna bert; do
      check "without the second key a mailbox is made as before: $name" mail_b mailbox-create --mailbox "$name" --password-file "$dir/$name.password" --mailbox-mib 50
    done

    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir/state" "$dir/dist" && chmod 0755 sifruno "$dir"
    restorecon -R "$dir" 2>/dev/null
    touch panel.log && chown sifpanel:sifpanel panel.log
    check "the panel answers on 127.0.0.1:$port" start_panel "$dir" "$port"
    exit "$fails"
    ;;
  mailboxes)
    check "the panel has made website A" test -n "$a_id"
    mail_a email-enable --allowance-mib 100 >/dev/null || fail "email is turned on for A"
    for name in info quiet; do
      check "without the second key a mailbox is made as before: $name" mail_a mailbox-create --mailbox "$name" --password-file "$dir/$name.password" --mailbox-mib 50
    done
    check "and a forwarder" mail_a forwarder-create --mailbox team --forward-to "anna@$B"
    refused "the settings are not read with the first key instead" "older than automatic replies" settings
    refused "nor set" "older than automatic replies" mail_a mailbox-spam --mailbox info --spam-folder inbox --email-version "$(printf '0%.0s' {1..32})"
    check "and the list of mailboxes says so" test "$(drive email-show --id "$a_id" | field '["settings_off"]')" = True
    exit "$fails"
    ;;
  upgrade)
    echo "## The installer runs again, as an update of the panel does"
    installer || fail "the installer's email steps run"
    check "the second key is there again, root's alone" test "$(stat -c '%U:%G %a' "$SECRETS/settings.key" 2>/dev/null)" = "root:root 600"
    check "it is a new one" bash -c "test -s $KEEP/settings.key && ! cmp -s $KEEP/settings.key $SECRETS/settings.key"
    check "the first key is as it was" sha256sum --status -c "$KEEP/api.sum"
    check "Stalwart answers again" mail_answers
    keys dead "$KEEP/settings.key" || fails=$((fails + 1))
    rm -f -- "$KEEP/settings.key"
    check "and the settings are read" settings
    second="$(installer 2>&1)" || fail "the installer's email steps run once more"
    check "once more changes nothing" bash -c "! grep '^  changed' <<<\"\$0\"" "$second"
    exit "$fails"
    ;;
  shown)
    settings
    ;;
  reply)
    today="$(settings | field '["today"]')"
    tomorrow="$(date -d "$today + 1 day" +%F)" later="$(date -d "$today + 9 days" +%F)" yesterday="$(date -d "$today - 1 day" +%F)"
    echo "## What is refused (today is $today, $(settings | field '["timezone"]'))"
    any="$(printf '0%.0s' {1..32})"
    # shellcheck disable=SC2016 # the text has a dollar sign
    printf '%s\n' 'He said "hello", and '"'"'goodbye'"'"'.' . .. 'text:' . 'stop; discard; redirect "x@example.net";' '${subject} \ \" %s &amp; <b>' \
      '' 'Subject: not a line of the head' '{"json": ["yes", null]}' 'عربي 中文 é' "$(printf 'long %.0s' {1..80})" >"$dir/text"
    printf 'x%.0s' {1..2048} >"$dir/text.long"
    : >"$dir/text.empty"
    chmod 0644 "$dir/text.long" "$dir/text.empty" "$dir/text"
    a_reply() { mail_a mailbox-reply --mailbox info --reply-on --subject "${SUBJECT-Away}" --text-file "$dir/${TEXT:-text}" "$@"; }
    refused "another website does not read the mailbox" "no such mailbox" mail_b mailbox-settings --mailbox info
    refused "nor set its reply" "no such mailbox" mail_b mailbox-reply --mailbox info --reply-on --subject x --text-file "$dir/text" --email-version "$any"
    refused "nor its spam settings" "no such mailbox" mail_b mailbox-spam --mailbox info --email-version "$any"
    refused "a forwarder has none" "no such mailbox" mail_a mailbox-settings --mailbox team
    refused "a reply that ends before it begins" "would end before it begins" a_reply --first-day "$tomorrow" --last-day "$today"
    refused "one that has ended already" "would end before it begins" a_reply --last-day "$yesterday"
    refused "a day that is none" "invalid" a_reply --first-day 2027-02-30
    SUBJECT=$'Away\r\nBcc: victim@example.net' refused "a subject of two lines" "invalid" a_reply
    TEXT=text.empty refused "no text" "invalid" a_reply
    TEXT=text.long refused "a text that is too long" "invalid" a_reply
    refused "a change for settings that are not these any more" "changed since it was read" a_reply --email-version "$any"
    check "after all that there is still no reply" test "$(settings | field '["reply"]["on"]')" = False

    echo "## One reply to each sender"
    reply_on 1 --first-day "$today" --last-day "$later"
    write anna "anna writes"
    one "anna gets the reply" anna 1
    write anna "anna writes again"
    sleep "$SETTLE"
    one "and not a second one when she writes again" anna 1
    client letters "anna@$B" "$dir/anna.password" >"$dir/anna.letters"
    check "it is from the mailbox, marked as automatic, with the subject and the text as they were typed" python3 -c 'import json,sys
letters, text, subject, sender = sys.argv[1:]
m = next(m for m in map(json.loads, (l for l in open(letters) if l.startswith("{"))) if m["subject"].startswith("Away 1:"))
assert m["subject"] == subject, m["subject"]
assert sender in m["from"], m["from"]
assert m["auto"].startswith("auto-replied"), m["auto"]
assert not {"bcc", "cc"} & set(m["headers"]), m["headers"]
lines = lambda s: [l.rstrip() for l in s.replace("\r\n", "\n").strip().split("\n")]
assert lines(m["text"]) == lines(open(text, encoding="utf-8").read()), m["text"]' "$dir/anna.letters" "$dir/text.1" "$(subject_of 1)" "info@$A"
    write bert "bert writes"
    one "another sender gets one too" bert 1
    # Stalwart remembers who got a reply for one version of its script, and the
    # spam settings are in the same script.
    mail_a mailbox-spam --mailbox info --never "$OUTSIDE" >/dev/null || fail "the spam settings are changed"
    write anna "anna after the spam settings changed"
    check "after a change of the spam settings alone anna gets it again, as the page says" within anna INBOX "Away 1:" 2
    write anna "anna once more"
    sleep "$SETTLE"
    check "and not a third time when she writes once more" within anna INBOX "Away 1:" 2
    check "a forwarder to the mailbox is made" mail_a forwarder-create --mailbox office --forward-to "info@$A"
    client submit "bert@$B" "$dir/bert.password" "office@$A" --subject "bert writes to office" >/dev/null || fail "bert's letter to the forwarder is sent"
    check "who writes to a forwarder on this server gets one too, as the page says" within bert INBOX "Away 1:" 2
    check "from the mailbox's own address" grep -qF "<info@$A>" <<<"$(last bert "Away 1:" from)"
    mail_a catch-all --mailbox info >/dev/null || fail "the mailbox takes in mail for addresses that do not exist"
    client submit "quiet@$A" "$dir/quiet.password" "nobody.here@$A" --subject "quiet writes to nobody" >/dev/null || fail "a letter to an address that does not exist is sent"
    check "who writes to an address that only the catch-all takes gets one" within quiet INBOX "Away 1:" 1
    check "from that address, as the docs say" grep -qF "nobody.here@$A" <<<"$(last quiet "Away 1:" from)"
    mail_a catch-all >/dev/null || fail "the catch-all is off again"
    mail_a mailbox-spam --mailbox info >/dev/null || fail "the spam settings are as before"

    echo "## Lists, programs, bounces and spam"
    reply_on 2
    write bert "news from a list" --header "List-Id: News <news.$B>" --header "List-Unsubscribe: <mailto:leave@$B>"
    none "a list message gets no reply" bert 2
    write anna "a program writes" --header "Auto-Submitted: auto-generated"
    none "nor does one that a program sent by itself" anna 2
    write bert "passed on by another server" --names sales@elsewhere.example
    none "nor one that names another address, as mail that another server passed on does" bert 2
    write bert "bert himself"
    one "the sender of the list message gets one when he writes himself" bert 2
    write anna "anna herself"
    one "and so does the other" anna 2
    before="$(queued)"
    check "the mail server's log has the replies so far" test "$before" -ge 4
    # A bounce has no sender to answer: what counts is that none is made.
    client deliver '' "info@$A" --subject "Undelivered mail" >/dev/null || fail "a bounce is taken in"
    came=no
    for _ in $(seq 20); do
      if [ "$(got info INBOX "Undelivered mail")/$(got info "Junk Mail" "Undelivered mail")" != 0/0 ]; then came=yes; break; fi
      sleep 3
    done
    check "a bounce is in the mailbox" test "$came" = yes
    sleep "$SETTLE"
    check "and no reply was made" test "$(queued)" = "$before"
    lands "a letter that is spam is in Junk" "Junk Mail" info "$GTUBE" outside 1 "$GTUBE"
    sleep "$SETTLE"
    check "and no reply was made" test "$(queued)" = "$before"
    lands "a plain letter from the same server is in the inbox" INBOX info "a plain letter" outside 1 "a plain letter"
    echo "  note  $(last info "a plain letter" spam why)"
    for _ in $(seq 20); do [ -s "$dir/outside.mail" ] && break; sleep 3; done
    check "its sender, who sent the spam before, gets one reply there" python3 -c 'import email, email.policy, json, sys
taken = [json.loads(l) for l in open(sys.argv[1])]
assert len(taken) == 1 and taken[0]["to"] == [sys.argv[2]], [t["to"] for t in taken]
m = email.message_from_string(taken[0]["letter"], policy=email.policy.default)
assert str(m["subject"]) == sys.argv[3] and str(m["auto-submitted"]).startswith("auto-replied"), m.items()' "$dir/outside.mail" "$OUTSIDE" "$(subject_of 2)"
    # That server never said that it takes anything else (SMTPUTF8).
    check "all of it in plain ASCII, the Arabic subject too" python3 -c 'import json, sys
taken = [json.loads(l) for l in open(sys.argv[1])]
assert taken and all(t["letter"].isascii() for t in taken), taken' "$dir/outside.mail"
    check "which the log counts" test "$(queued)" = "$((before + 1))"

    echo "## The first and the last day"
    reply_on 3 --first-day "$tomorrow"
    check "the list says from when" test "$(drive email-show --id "$a_id" | field '["mailboxes"][0]["reply"]["from"]')" = "$tomorrow"
    write anna "before the first day"
    none "before its first day there is no reply" anna 3
    reply_on 3 --first-day "$today" --last-day "$today"
    write anna "on the day"
    one "on the day there is one, also for who wrote before" anna 3
    keys end-reply "info@$A" || fails=$((fails + 1))
    write bert "after the last day"
    none "after its last day there is none" bert 3
    check "the mailbox says that it ended yesterday" test "$(settings | field '["reply"]["last_day"]')" = "$yesterday"
    check "and the list names no reply" bash -c "! grep -q '\"reply\"' <<<\"\$0\"" "$(drive email-show --id "$a_id")"
    reply_on 3 --first-day "$today" --last-day "$today"
    write bert "on the day too"
    one "with today as its day he gets one" bert 3

    echo "## Off, and a suspended website"
    reply_on 4
    mail_a mailbox-reply --mailbox info >/dev/null || fail "the reply is turned off"
    check "turned off, it keeps what it said" test "$(settings | python3 -c 'import json,sys; r = json.load(sys.stdin)["reply"]; print(r["on"], r["subject"][:7])')" = "False Away 4:"
    write anna "while it is off"
    none "turned off, it sends nothing" anna 4
    reply_on 4
    drive state --id "$a_id" --revision "$(revision "$a_id")" --state suspended --reason 'Automatic reply proof' >/dev/null || fail "website A is suspended"
    check "mail to a suspended website is taken in" by_hand anna "while suspended"
    sleep "$SETTLE"
    drive state --id "$a_id" --revision "$(revision "$a_id")" --state active --reason 'Automatic reply proof' >/dev/null || fail "website A is resumed"
    check "the letter is there afterwards" within info INBOX "while suspended" 1
    none "and got no reply" anna 4
    write bert "after it is resumed"
    one "and the reply works again by itself" bert 4

    echo "## A Sieve script of the mailbox's own"
    mail_a mailbox-reply --mailbox info >/dev/null || fail "the reply is turned off"
    keys own-script "info@$A" "$dir/info.password"
    made=$?
    if [ "$made" = 0 ]; then
      check "it is the active one" grep -qxP 'mine\tactive' <<<"$(keys scripts "info@$A" "$dir/info.password")"
      reply_on 5
      have="$(keys scripts "info@$A" "$dir/info.password")"
      paste -sd ';' <<<"$have" | sed 's/^/  note  /'
      check "turning a reply on stops it and does not delete it, as the docs say" grep -qxP 'mine\toff' <<<"$have"
      write anna "with a script there"
      one "and the reply works" anna 5
    elif [ "$made" != 3 ]; then
      fails=$((fails + 1))
    fi
    mail_a mailbox-reply --mailbox info >/dev/null || fail "the reply is turned off"
    unsaid reply_on
    exit "$fails"
    ;;
  spam)
    echo "## What is refused"
    many=()
    for n in $(seq 101); do many+=(--never "n$n@example.org"); done
    refused "101 senders" "invalid" mail_a mailbox-spam --mailbox info "${many[@]}"
    refused "a sender on both lists" "invalid" mail_a mailbox-spam --mailbox info --never "anna@$B" --always "anna@$B"
    refused "a sender that is a pattern" "invalid" mail_a mailbox-spam --mailbox info --never "*@$B"
    refused "a folder that is none" "invalid" mail_a mailbox-spam --mailbox info --spam-folder 'INBOX"; discard; #'

    set_spam() { mail_a mailbox-spam --mailbox info "$@" >/dev/null || fail "the spam settings are set: $*"; }
    echo "## The folder"
    lands "at first spam goes to Junk" "Junk Mail" info "$GTUBE" outside 1 "$GTUBE"
    set_spam --spam-folder inbox
    lands "with \"inbox\" it goes to the inbox" INBOX info "$GTUBE" outside 1 "$GTUBE"
    lands "and another mailbox's still to its Junk" "Junk Mail" quiet "$GTUBE" outside 1 "$GTUBE" "quiet@$A"
    set_spam --spam-folder junk
    lands "with \"junk\" it goes to Junk again" "Junk Mail" info "$GTUBE" outside 1 "$GTUBE"

    echo "## Senders that always are spam"
    lands "before, anna's letters are in the inbox" INBOX info "a word from anna" by_hand anna "a word from anna"
    set_spam --always "anna@$B"
    lands "always spam, they go to Junk" "Junk Mail" info "a word from anna" by_hand anna "a word from anna"
    lands "and bert's do not" INBOX info "a word from bert" by_hand bert "a word from bert"
    set_spam --spam-folder inbox --always "anna@$B"
    lands "also when other spam goes to the inbox" "Junk Mail" info "a word from anna" by_hand anna "a word from anna"
    set_spam --always "@$B" --never "bert@$B"
    lands "a whole domain is always spam" "Junk Mail" info "a word from anna" by_hand anna "a word from anna"
    lands "but for the one address of it that never is" INBOX info "a word from bert" by_hand bert "a word from bert"

    echo "## Senders that never are"
    set_spam --never "$OUTSIDE"
    lands "a letter the filter takes for spam is in the inbox" INBOX info "$GTUBE" outside 1 "$GTUBE"
    echo "  note  $(last info "$GTUBE" spam status)"
    lands "one that only says it is from that sender goes to Junk" "Junk Mail" info "$GTUBE" outside 2 "$GTUBE"
    set_spam --never "@outside.example.org"
    lands "a whole domain never is" INBOX info "$GTUBE" outside 1 "$GTUBE"
    check "the mail server has what was set, and no more" python3 -c 'import json,sys
s = json.loads(sys.argv[1])
assert s["spam"] == {"folder": "junk", "never": ["@outside.example.org"], "always": []} and not s.get("others"), s' "$(settings)"

    echo "## Without the mail server, and a mailbox made again"
    systemctl stop stalwart
    refused "while the mail server is stopped the settings are not read" "unavailable" settings
    refused "nor set" "unavailable" mail_a mailbox-spam --mailbox info --email-version "$(printf '0%.0s' {1..32})"
    systemctl start stalwart
    check "it answers again" mail_answers
    check "and has them still" bash -c "grep -q '@outside.example.org' <<<\"\$0\"" "$(settings)"
    mail_a mailbox-delete --mailbox info >/dev/null || fail "the mailbox is deleted"
    mail_a mailbox-create --mailbox info --password-file "$dir/info.password" --mailbox-mib 50 >/dev/null || fail "a mailbox of that name is made again"
    check "one made again under its name has no reply and no spam settings" python3 -c 'import json,sys
s = json.loads(sys.argv[1])
assert not s["reply"]["on"] and not s["reply"].get("subject") and not s["reply"].get("text"), s
assert s["spam"] == {"folder": "junk", "never": [], "always": []}, s' "$(settings)"
    exit "$fails"
    ;;
  keys)
    # The mailbox may have been made again just now, and a download needs a letter.
    by_hand anna "one letter" >/dev/null || fail "a letter is sent"
    check "there is a letter to ask for" within info INBOX "one letter" 1
    before="$(drive email-show --id "$a_id" | python3 -c 'import json,sys; e = json.load(sys.stdin); print([m["name"] for m in e["mailboxes"]], [f["name"] for f in e["forwarders"]])')"
    keys limits "info@$A" "$dir/info.password" || fails=$((fails + 1))
    check "the website's mailboxes and forwarders are as before" test "$(drive email-show --id "$a_id" | python3 -c 'import json,sys; e = json.load(sys.stdin); print([m["name"] for m in e["mailboxes"]], [f["name"] for f in e["forwarders"]])')" = "$before"
    echo "# Where the keys are not"
    for key in api.key settings.key; do
      check "$key is there to look for" test "$(tr -d '\n' <"$SECRETS/$key" | wc -c)" -ge 20
      check "$key is in no process's arguments" bash -c "! ps -eo args= | grep -vF 'ps -eo' | grep -qF -f $SECRETS/$key"
      check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qF -f $SECRETS/$key"
      check "nor in the panel's files and log" bash -c "test -s '$dir/panel.log' && ! grep -rqF -f $SECRETS/$key '$dir/state' '$dir/panel.log'"
    done
    unsaid spam_set
    echo "# Exchange on, with which the second key could open every mailbox"
    systemctl stop stalwart
    touch "$KEEP/exchange-on"
    unshare --net -- python3 "$BIN/mail-auto.keys.py" exchange-on "$BIN/email/stalwart-setup.py" || fails=$((fails + 1))
    systemctl start stalwart
    check "the mail server answers again" mail_answers
    refused "the broker does not read a mailbox's settings then" "Exchange is on in the mail server" settings
    refused "nor set them" "Exchange is on in the mail server" mail_a mailbox-spam --mailbox info --email-version "$(printf '0%.0s' {1..32})"
    check "the mailboxes are still listed, without their replies" test "$(drive email-show --id "$a_id" | python3 -c 'import json,sys; e = json.load(sys.stdin); print(len(e["mailboxes"]), e.get("replies_unread"))')" = "2 True"
    installer || fail "the installer's email steps run"
    check "the installer has turned it off: the settings are read again" settings
    rm -f -- "$KEEP/exchange-on"
    no_denials
    exit "$fails"
    ;;
  finish)
    # proof.sh calls this again when it exits, in case it did not get here.
    [ -d "$dir" ] || exit 0
    check "the proof's panel has stopped" stop_panel
    ip netns pids "$NS" 2>/dev/null | xargs -r kill
    ip netns del "$NS" 2>/dev/null # takes both ends of the link with it
    if [ -f "$DROPIN" ]; then
      rm -f -- "$DROPIN"
      rmdir "$(dirname "$DROPIN")" 2>/dev/null
      systemctl daemon-reload
    fi
    # A run that stopped before "upgrade" leaves no second key, and one that
    # stopped in "keys" may leave Exchange on.
    { [ -s "$SECRETS/settings.key" ] && [ ! -e "$KEEP/exchange-on" ]; } || installer || fail "the installer makes the mail server's setup good again"
    systemctl restart stalwart
    # The restart returns before the ports are open, and the broker, which
    # turns email off below, does not ask a second time.
    check "Stalwart answers again, with the server's own DNS" mail_answers
    if [ -f "$dir/websites" ]; then
      for domain in "$A" "$B"; do
        id="$(id_of "$domain")"
        [ -n "$id" ] || continue
        if said="$(drive email-disable --id "$id" --revision "$(revision "$id")" --domain "$domain" 2>&1)"; then pass "email is turned off again for $domain"; else fail "email is turned off again for $domain (it said: $(tail -1 <<<"$said"))"; fi
        if said="$(drive delete --id "$id" --revision "$(revision "$id")" --reason 'Automatic reply proof done' 2>&1)"; then pass "and the website is deleted"; else fail "the website $domain, $id, is deleted again (it said: $(tail -1 <<<"$said"))"; fi
      done
    fi
    systemctl stop sifruno-broker-proof 2>/dev/null
    for unit in sifruno-broker sifruno; do
      if grep -qx "$unit" "$dir/running" 2>/dev/null; then systemctl start "$unit" || fail "$unit runs again"; fi
    done
    check "the network namespace is gone" bash -c "! ip netns list | grep -q '^$NS'"
    rm -rf -- "$KEEP"
    # It holds the mailboxes' passwords.
    case "$dir" in /var/lib/sifpanel/mail-auto-?*) rm -rf -- "$dir" ;; esac
    check "the run's folder is removed" test ! -e "$dir"
    exit "$fails"
    ;;
  *)
    echo "usage: mail-auto.guest.sh start DIR PORT | mailboxes|upgrade|shown|reply|spam|keys|finish DIR" >&2
    exit 2
    ;;
esac
