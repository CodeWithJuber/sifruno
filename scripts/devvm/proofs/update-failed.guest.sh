#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh update-failed copies it in, with a
# newer release beside it). Proves that an update whose release does not start
# ends on the release from before: once with a Panel helper that does not
# start, once with a panel that does not. The updater, its systemd unit, the
# installer and the units are the real ones; only get.sh, which would download
# from GitHub, is a stand-in that starts the release copied in. Then the
# release as it is must install. Prints PASS/FAIL per check.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
NEW="$BIN/release/sifruno-linux-amd64"
INSTALLED=/usr/local/lib/sifruno
SOCKET=/run/sifruno-broker/control.sock
STATUS=/var/lib/sifruno-update/status
LOG=/var/lib/sifruno-update/update.log
TAG=v9.9.9
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
version() { "$INSTALLED/bin/sifruno" --version; }
sums() { (cd "$INSTALLED" && find bin ui -type f -print0 | sort -z | xargs -0 sha256sum; sha256sum /etc/systemd/system/sifruno.service /etc/systemd/system/sifruno-broker.service /etc/sifruno/install-options) | sha256sum; }
accounts() { drive list | python3 -c "import json,sys; print(sorted((a['username'], a['state']) for a in json.load(sys.stdin)))"; }
works() {
  systemctl is-active --quiet sifruno && systemctl is-active --quiet sifruno-broker && drive list >/dev/null &&
    curl -q --noproxy '*' --max-time 10 -fsS -o /dev/null http://127.0.0.1:8080/
}
wait_works() { for _ in $(seq 60); do works 2>/dev/null && return 0; sleep 2; done; return 1; }

# broken NAME PROGRAM: the new release with a PROGRAM that answers questions
# but does not stay running.
broken() {
  local dir="$BIN/$1"
  rm -rf -- "$dir"
  cp -a -- "$NEW" "$dir"
  mv -- "$dir/bin/$2" "$BIN/real-$2"
  cat >"$dir/bin/$2" <<SH
#!/usr/bin/bash
case "\${1:-}" in --version | --check-*) exec $BIN/real-$2 "\$@" ;; esac
echo "$2 of the proof does not start" >&2
exit 1
SH
  chmod 0755 "$dir/bin/$2" "$BIN/real-$2"
  (cd "$dir" && cut -c67- SHA256SUMS >"$BIN/files" && xargs -d '\n' sha256sum <"$BIN/files" >SHA256SUMS)
}

# update DIR: what the Panel helper starts for Update now.
update() {
  cat >"$INSTALLED/bin/get.sh" <<SH
[ "\$1 \$2 \$3" = "--version $TAG --" ] || exit 9
shift 3
bash $1/install.sh "\$@"
SH
  BEFORE="$(sums)" # with the stand-in, which the kept copy has too
  systemd-run --quiet --no-ask-password --collect --unit=sifruno-update.service --property=Type=exec \
    --property=RuntimeMaxSec=1h -- "$INSTALLED/bin/sifruno-update" "$TAG"
  while [ "$(systemctl show -P ActiveState sifruno-update.service)" != inactive ]; do sleep 2; done
}

exec 2>&1
echo "# An update that does not start goes back by itself"
echo "# $(date -u +%FT%TZ)  $(cat /etc/redhat-release)  kernel $(uname -r)  SELinux $(getenforce)"
echo
echo "## 1. The installed release, running"
systemctl start sifruno-broker sifruno
check "the panel and the Panel helper answer" wait_works
OLD="$(version)"
NEXT="$("$NEW/bin/sifruno" --version)"
echo "installed: $OLD; the newer one: $NEXT"
if [ "$OLD" = "$NEXT" ]; then
  echo "update-failed: both are the same version, so nothing would be proved" >&2
  exit 1
fi
cp -a "$INSTALLED/bin/get.sh" "$BIN/get.sh.real"
trap 'if [ "$(version)" = "$OLD" ]; then cp -a "$BIN/get.sh.real" "$INSTALLED/bin/get.sh"; fi' EXIT
ACCOUNTS="$(accounts)"

round=1
for part in "hostbroker:the Panel helper" "sifruno:the panel"; do
  round=$((round + 1))
  echo
  echo "## $round. An update to a release whose ${part#*:} does not start"
  broken "broken-${part%%:*}" "${part%%:*}"
  : >"$BIN/seen"
  (while sleep 1; do curl -q --noproxy '*' --max-time 5 -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1/ >>"$BIN/seen"; done) &
  watch=$!
  started="$(date +%s)"
  update "$BIN/broken-${part%%:*}"
  kill "$watch"
  echo "the update took $(($(date +%s) - started)) seconds; the web server answered $(sort "$BIN/seen" | uniq -c | xargs)"
  cat "$STATUS"
  check "the updater says it failed, with the status for going back" grep -qx exit=20 "$STATUS"
  check "its log names the cause" grep -q "${part%%:*} of the proof does not start" "$LOG"
  check "its log says that the server is back on $OLD" grep -q "this server is back on $OLD" "$LOG"
  check "$OLD is installed" test "$(version)" = "$OLD"
  check "its programs, UI, units and options are what they were" test "$(sums)" = "$BEFORE"
  check "the panel and the Panel helper answer" wait_works
  check "the hosting accounts are what they were" test "$(accounts)" = "$ACCOUNTS"
  check "the web server answered every second" test "$(grep -c '^000$' "$BIN/seen")" = 0
done

echo
echo "## 4. The release as it is, after both"
update "$NEW"
cat "$STATUS"
check "the updater says it succeeded" grep -qx state=succeeded "$STATUS"
check "$NEXT is installed" test "$(version)" = "$NEXT"
check "the panel and the Panel helper answer" wait_works
check "the hosting accounts are what they were" test "$(accounts)" = "$ACCOUNTS"
[ "$fails" = 0 ] || tail -60 "$LOG"
echo
echo "$fails check(s) failed"
[ "$fails" = 0 ]
