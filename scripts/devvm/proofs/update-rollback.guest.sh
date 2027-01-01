#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh update-rollback copies it in,
# with a newer release beside it). Proves going back after an update with
# the real programs, units and state: install.sh keeps the old release,
# sifruno-rollback puts it back and undoes that, the panel's and the
# broker's records stay unless --restore-state asks for the old ones, and a
# kept release that cannot start leaves a way out, and a release from
# before malware scanning is refused while files are in quarantine. Prints PASS/FAIL per
# check, and what it read.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
NEW="$BIN/release/sifruno-linux-amd64"
INSTALLED=/usr/local/lib/sifruno
ROLLBACK="$INSTALLED/bin/sifruno-rollback"
STORE=/var/lib/sifruno-rollback
SOCKET=/run/sifruno-broker/control.sock
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
A_USER="rba${RUNID}"
B_USER="rbb${RUNID}"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
running() { systemctl is-active --quiet sifruno && systemctl is-active --quiet sifruno-broker; }
answers() { curl -q --noproxy '*' --max-time 10 -fsS -o /dev/null http://127.0.0.1:8080/; }
version() { "$INSTALLED/bin/sifruno" --version; }
known() { grep -q "\"username\": \"$1\"" <<<"$(drive list)"; }
account() { drive list | python3 -c "import json,sys; print(*next((a['id'], a['revision']) for a in json.load(sys.stdin) if a['username'] == '$1'))"; }
remove() {
  local id rev
  read -r id rev < <(account "$1")
  drive delete --id "$id" --revision "$rev" --reason 'Remove a proof account' >/dev/null
}
kept() { find "$STORE" -mindepth 1 -maxdepth 1 -name '2*' -printf '%f\n' | sort; }
newest() { kept | tail -1; }
# The rollback command is left out: it stays this one when the older release's
# cannot restore records.
sums() { (cd "$INSTALLED" && find bin ui -type f ! -name sifruno-rollback -print0 | sort -z | xargs -0 sha256sum | sha256sum); }

exec 2>&1
echo "# Going back after an update"
echo "# $(date -u +%FT%TZ)  $(cat /etc/redhat-release)  kernel $(uname -r)  SELinux $(getenforce)"

echo
echo "## 1. The installed release, running"
systemctl stop sifruno-broker-proof 2>/dev/null
if ! systemctl start sifruno-broker sifruno; then
  journalctl -u sifruno-broker -u sifruno -n 30 --no-pager
  exit 1
fi
# The broker's unit is Type=simple, so "started" does not mean it answers
# yet; a list through its socket does.
for _ in $(seq 60); do answers 2>/dev/null && drive list >/dev/null 2>&1 && break; sleep 1; done
if ! { answers 2>/dev/null && drive list >/dev/null; }; then
  echo "After 60 tries the panel or the account broker still does not answer." >&2
  journalctl -u sifruno-broker -u sifruno -n 30 --no-pager
  exit 1
fi
OLD="$(version)"
OLD_SUMS="$(sums)"
echo "  installed: $OLD; brought: $("$NEW/bin/sifruno" --version)"
if [ "$OLD" = "$("$NEW/bin/sifruno" --version)" ]; then
  echo "Both releases are the same version: build one from another commit first." >&2
  exit 1
fi
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
drive create --username "$A_USER" --domain "$A_USER.proof.test" >/dev/null || exit 1
check "an account made before the update is recorded" known "$A_USER"

echo
echo "## 2. The update keeps the old release"
before="$(kept 2>/dev/null)"
bash "$NEW/install.sh" --no-firewall >"$BIN/update.log" 2>&1
status=$?
grep -E '^(Kept|To preview going back)|sifruno-rollback' "$BIN/update.log" | sed 's/^/  /'
check "install.sh ends well" test "$status" -eq 0
[ "$status" -eq 0 ] || tail -20 "$BIN/update.log"
NEWER="$(version)"
NEW_SUMS="$(sums)"
KEPT="$(newest)"
check "it installed the newer release: $NEWER" test "$NEWER" != "$OLD"
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
# Three are kept at most, so the number does not grow on a server that has three.
check "the old release is kept, as a new copy" bash -c '! grep -qxF "$1" <<<"$2"' _ "$KEPT" "$before"
check "the store and the copy are root's alone" test "$(stat -c '%u:%a' "$STORE" "$STORE/$KEPT" | sort -u)" = 0:700
sed 's/^/  /' "$STORE/$KEPT/manifest"
drive create --username "$B_USER" --domain "$B_USER.proof.test" >/dev/null || fail "an account after the update"

echo
echo "## 3. A preview changes nothing, and what is refused"
"$ROLLBACK" | sed 's/^/  /'
"$ROLLBACK" --dry-run "$KEPT" | sed 's/^/  /'
check "the preview changed no program" test "$(sums)" = "$NEW_SUMS"
check "the preview kept no copy" test "$(newest)" = "$KEPT"
for name in ../etc "$KEPT/." 20000101-000000-000000000; do
  check "the name $name is refused" bash -c '! "$0" "$1" 2>/dev/null' "$ROLLBACK" "$name"
done
check "a user who is not root is refused" bash -c '! runuser -u sifpanel -- "$0" 2>/dev/null' "$ROLLBACK"

echo
echo "## 4. Going back"
"$ROLLBACK" "$KEPT" | sed 's/^/  /'
check "the old programs and UI are back, byte for byte" test "$(sums)" = "$OLD_SUMS"
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
check "the running panel is the old one" bash -c 'cmp /proc/$(systemctl show -p MainPID --value sifruno)/exe "$0/bin/sifruno"' "$INSTALLED"
check "the account made after the update is still recorded" known "$B_USER"
UNDO="$(newest)"
check "the newer release was kept first" test "$UNDO" != "$KEPT"

echo
echo "## 5. Undoing it"
"$ROLLBACK" "$UNDO" | sed 's/^/  /'
check "the newer programs and UI are back, byte for byte" test "$(sums)" = "$NEW_SUMS"
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
check "at most three releases are kept" test "$(kept | wc -l)" -le 3

echo
echo "## 6. With the records of that time, and back"
# works USER: the broker takes a change of the account and carries it out.
works() {
  local id rev
  read -r id rev < <(account "$1")
  drive plan --id "$id" --revision "$rev" --plan "proof-$RANDOM" >/dev/null
}
out="$("$ROLLBACK" --restore-state "$KEPT" 2>&1)"
status=$?
sed 's/^/  /' <<<"$out"
check "refused while an account made since is here" test "$status" -ne 0
check "it names that account" grep -q "^$B_USER: made after" <<<"$out"
check "nothing was stopped or changed" bash -c "$(declare -f running answers); running && answers"
check "the newer programs are still in place" test "$(sums)" = "$NEW_SUMS"
remove "$B_USER"
check "account $B_USER is deleted" bash -c '! id "$0"' "$B_USER"
"$ROLLBACK" --dry-run --restore-state "$KEPT" | sed 's/^/  /'
"$ROLLBACK" --restore-state "$KEPT" | sed 's/^/  /'
check "the old programs are back" test "$(sums)" = "$OLD_SUMS"
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
check "the old release's broker works on the account" works "$A_USER"
BACK="$(newest)"
"$ROLLBACK" --restore-state "$BACK" | sed 's/^/  /'
check "the newer programs are back" test "$(sums)" = "$NEW_SUMS"
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
check "the newer release's broker works on the account" works "$A_USER"

echo
echo "## 7. A kept release whose broker cannot start"
BROKEN=20000101-000000-000000001
cp -a "$STORE/$(newest)" "$STORE/$BROKEN"
printf '#!/bin/false\n' >"$STORE/$BROKEN/bin/hostbroker"
out="$("$ROLLBACK" "$BROKEN" 2>&1)"
status=$?
tail -4 <<<"$out" | sed 's/^/  /'
check "it ends with an error" test "$status" -ne 0
retry="$(grep -oE 'Retry with [0-9-]+' <<<"$out" | awk '{print $3}')"
check "it names the release to go back to" test -d "$STORE/${retry:-none}"
"$ROLLBACK" "${retry:-none}" | sed 's/^/  /'
check "that brings the newer release back" test "$(sums)" = "$NEW_SUMS"
check "both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
rm -rf -- "${STORE:?}/$BROKEN"

echo
echo "## 8. A release from before malware scanning, with files in quarantine"
# The quarantine folder of malware scanning is in /home. The Panel helper of a
# release from before it will not start beside it, so the release is refused
# before anything stops.
OLDER=20000101-000000-000000002
QUARANTINE=/home/.sifruno-quarantine
made=
if [ ! -e "$QUARANTINE" ]; then install -d -m 0700 "$QUARANTINE"; made=yes; fi
LAST="$(newest)"
cp -a "$STORE/$LAST" "$STORE/$OLDER"
printf '#!/bin/false\n' >"$STORE/$OLDER/bin/hostbroker"
out="$("$ROLLBACK" "$OLDER" 2>&1)"
status=$?
sed 's/^/  /' <<<"$out"
check "it is refused" test "$status" -ne 0
check "it says why and what to do" grep -q "before malware scanning" <<<"$out"
check "nothing was stopped: both services run and the panel answers" bash -c "$(declare -f running answers); running && answers"
check "the newer programs are still in place" test "$(sums)" = "$NEW_SUMS"
check "the current release was not kept again" test "$(newest)" = "$LAST"
rm -rf -- "${STORE:?}/$OLDER"
[ -z "$made" ] || rmdir "$QUARANTINE"

echo
echo "## 9. Labels, and tidying up"
check "the programs have the label bin_t" bash -c '! ls -Z "$0"/bin | grep -v :bin_t:' "$INSTALLED"
# shellcheck disable=SC2086 # a date and a time
denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $STARTED 2>/dev/null </dev/null | grep 'denied' | grep -E 'sifruno|hostbroker|rollback' || true)"
[ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
check "no denial for Sifruno's programs during this proof" test -z "$denials"
remove "$A_USER"
check "account $A_USER is deleted" bash -c '! id "$0"' "$A_USER"
# The other proofs start their own broker on this socket.
systemctl stop sifruno sifruno-broker

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
[ "$fails" -eq 0 ]
