#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh files copies it in).
# Proves the file manager at the broker: the helper runs as the site's user
# in its slice, an upload lands owned by that user and counts against its
# quota, a link to /etc/shadow in the home cannot be read through it, an
# edit of index.php changes what the site serves, and a delete of a folder
# with links inside leaves the links' targets alone. A folder is packed into
# a .zip, unpacked and copied. What is deleted into the trash is put back,
# never over a name that is there, and emptied. Archives made to climb out of
# their folder, to go through a link or to fill the disk get nowhere. Prints
# PASS/FAIL per check.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
HELPER=/usr/local/lib/sifruno/bin/sifruno-files
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
SITE_USER="fil${RUNID}"
DOMAIN="${SITE_USER}.proof.test"
HOME_DIR="/home/$SITE_USER"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
# A change answers either the account or {"account": ...}.
revision() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('account', d)['revision'])"; }
field() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d$1)"; }
code() { curl -s -o /dev/null -w '%{http_code}' -H "Host: $DOMAIN" "http://127.0.0.1$1"; }
# The first request after a change starts lsphp cold; under emulation that
# can take minutes, so wait for the answer the change should give.
wait_for() { # wait_for PATH CODE [TEXT]
  local _
  for _ in $(seq 1 150); do
    if [ "$(code "$1")" = "$2" ] && { [ -z "${3:-}" ] || grep -q "$3" <<<"$(curl -s -H "Host: $DOMAIN" "http://127.0.0.1$1")"; }; then
      return 0
    fi
    sleep 2
  done
  return 1
}
# refused CODE COMMAND...: the broker refused with this file error code.
refused() {
  local want="$1" out
  shift
  out="$("$@" 2>&1)" && return 1
  printf '%s\n' "$out" | grep -q "file operation failed: $want"
}
# conflict COMMAND... and invalid COMMAND...: the account's state, or the
# request itself, is what was refused.
conflict() { said 'native account identity or revision conflict' "$@"; }
invalid() { said 'invalid native account input' "$@"; }
said() {
  local want="$1" out
  shift
  out="$("$@" 2>&1)" && return 1
  printf '%s\n' "$out" | grep -qF "broker refused: $want"
}
# not COMMAND...: the command failed.
not() { ! "$@"; }
# Used blocks (KiB) of the site user on the homes filesystem.
used_kib() { xfs_quota -x -c "quota -u -N -b $uid" /home 2>/dev/null | awk 'NR==1{print $2}'; }

work="$(mktemp -d /tmp/files-proof.XXXXXX)"
chown sifpanel "$work"
chmod 0700 "$work"
trap 'rm -rf -- "$work"' EXIT
as_panel() { install -o sifpanel -m 0600 /dev/stdin "$work/$1"; }

echo "# File manager at the broker: the helper as the site's user"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed lsphp83 systemd | paste -sd ' ')  SELinux $(getenforce)"
echo "# site user $SITE_USER, domain $DOMAIN"

echo
echo "## 1. The helper is where the release installs it, and the broker runs with the web operation"
install -d -o root -g root -m 0755 /usr/local/lib/sifruno /usr/local/lib/sifruno/bin
install -o root -g root -m 0755 "$BIN/sifruno-files" "$HELPER"
restorecon "$HELPER" 2>/dev/null
echo "  $(stat -c '%U:%G %a, %h link(s)' "$HELPER") $HELPER, SELinux $(stat -c %C "$HELPER" 2>&1)"
check "the helper is root's, 0755, one link" bash -c "[ \"\$(stat -c '%U:%G %a %h' $HELPER)\" = 'root:root 755 1' ]"
check "the helper refuses to run as root" bash -c "! echo '{\"op\":\"list\",\"path\":\"\"}' | (cd /tmp && $HELPER)"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
ols_user="${ols_user:-nobody}"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$ols_user"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started with --web-user $ols_user" test -S "$SOCKET"

echo
echo "## 2. A live site with the smallest quota, 64 MiB"
created="$(drive create --username "$SITE_USER" --domain "$DOMAIN" --reason 'Files proof')" || fail "broker creates the account"
id="$(printf '%s' "$created" | field "['id']")"
uid="$(printf '%s' "$created" | field "['uid']")"
rev="$(printf '%s' "$created" | revision)"
live="$(drive web --id "$id" --revision "$rev" --php 8.3 --quota-mib 64 --reason 'Go live')" || fail "the site goes live"
rev="$(printf '%s' "$live" | revision)"
check "the account is live with UID $uid" test -n "$uid"

echo
echo "## 3. The helper runs as the site's user, in its slice, with no new privileges"
mkfifo "$work/slow"
chown sifpanel "$work/slow"
# The upload's bytes arrive once the helper was looked at, or after 30 seconds.
(for _ in $(seq 1 150); do [ -e "$work/seen" ] && break; sleep 0.2; done; head -c 1048576 /dev/urandom) > "$work/slow" &
writer=$!
drive files-upload --id "$id" --file-path slow.bin --from "$work/slow" --size 1048576 > "$work/slow.json" 2>&1 &
upload=$!
pid=""
for _ in $(seq 1 60); do
  pid="$(pgrep -u "$SITE_USER" -x sifruno-files | head -n 1)"
  [ -n "$pid" ] && break
  sleep 0.2
done
if [ -n "$pid" ]; then
  cgroup="$(cut -d: -f3- "/proc/$pid/cgroup")"
  unit="${cgroup##*/}"
  echo "  pid $pid: user $(ps -o user= -p "$pid"), uid $(ps -o uid= -p "$pid" | tr -d ' '), groups $(ps -o supgrp= -p "$pid")"
  echo "  exe $(readlink "/proc/$pid/exe"), cwd $(readlink "/proc/$pid/cwd")"
  echo "  cgroup $cgroup"
  echo "  $(awk '/^(NoNewPrivs|Cap[A-Za-z]+|Seccomp):/{printf "%s %s  ", $1, $2}' "/proc/$pid/status")"
  echo "  unit: $(systemctl show "$unit" -p Slice -p TasksMax -p RuntimeMaxUSec -p KillMode -p KillSignal -p Description 2>&1 | paste -sd ' ')"
  check "it runs as $SITE_USER" test "$(ps -o user= -p "$pid" | tr -d ' ')" = "$SITE_USER"
  check "it runs from the release path" test "$(readlink "/proc/$pid/exe")" = "$HELPER"
  check "it starts in the home, $HOME_DIR" test "$(readlink "/proc/$pid/cwd")" = "$HOME_DIR"
  check "it is in user-$uid.slice, in its own sifruno-site scope" bash -c "printf '%s' '$cgroup' | grep -Eq '/user.slice/user-$uid.slice/sifruno-site-$uid-[0-9a-f]{16}\\.scope$'"
  check "NoNewPrivs is set and it holds no capability, not even in its bounding set" bash -c "grep -q '^NoNewPrivs:[[:space:]]*1' /proc/$pid/status && for c in CapInh CapPrm CapEff CapBnd CapAmb; do grep -q \"^\$c:[[:space:]]*0000000000000000\" /proc/$pid/status || exit 1; done"
else
  fail "the helper was seen running"
fi
touch "$work/seen"
wait "$writer"
wait "$upload"
check "the paused upload finished" bash -c "grep -q '\"name\": \"slow.bin\"' $work/slow.json"
check "no helper is left running" bash -c "! pgrep -u $SITE_USER -x sifruno-files"

echo
echo "## 4. An upload lands owned by the site's user and counts against its quota"
before="$(used_kib)"
head -c $((20 * 1024 * 1024)) /dev/urandom | as_panel big.bin
drive files-upload --id "$id" --file-path public_html/big.bin --from "$work/big.bin" >/dev/null || fail "the broker uploads 20 MiB"
after="$(used_kib)"
echo "  $(stat -c '%U:%G %a %s bytes' "$HOME_DIR/public_html/big.bin" 2>&1) public_html/big.bin; quota use ${before:-?} KiB -> ${after:-?} KiB"
check "the file is the site user's, 0644" bash -c "[ \"\$(stat -c '%U:%G %a' $HOME_DIR/public_html/big.bin)\" = '$SITE_USER:$SITE_USER 644' ]"
check "the bytes arrived whole" cmp -s "$work/big.bin" "$HOME_DIR/public_html/big.bin"
check "the account's quota use grew by at least 20 MiB" test "$(( ${after:-0} - ${before:-0} ))" -ge 20480
head -c $((50 * 1024 * 1024)) /dev/urandom | as_panel huge.bin
check "50 MiB more is refused at the quota" refused quota drive files-upload --id "$id" --file-path public_html/huge.bin --from "$work/huge.bin"
check "the refused upload left nothing behind" bash -c "[ ! -e $HOME_DIR/public_html/huge.bin ] && [ -z \"\$(find $HOME_DIR -name '.sifruno-*.tmp' -print -quit)\" ]"
echo "  quota use after the refusal: $(used_kib) KiB"
drive files-delete --id "$id" --file-path public_html/big.bin >/dev/null || fail "the big file is deleted"
rm -f -- "$work/big.bin" "$work/huge.bin"

echo
echo "## 5. A link to /etc/shadow cannot be read through the file manager"
runuser -u "$SITE_USER" -- ln -s /etc/shadow "$HOME_DIR/public_html/shadow.txt"
runuser -u "$SITE_USER" -- ln -s /etc "$HOME_DIR/public_html/etc"
links_listed() {
  drive files-list --id "$id" --file-path public_html |
    python3 -c "import json,sys; e={x['name']:x['type'] for x in json.load(sys.stdin)['entries']}; sys.exit(0 if e.get('shadow.txt')=='link' and e.get('etc')=='link' else 1)"
}
check "the links are listed as links" links_listed
check "reading the link is refused" refused is_link drive files-read --id "$id" --file-path public_html/shadow.txt
check "downloading the link is refused" refused is_link drive files-download --id "$id" --file-path public_html/shadow.txt --to "$work/shadow.out"
check "reading through a linked folder is refused" refused is_link drive files-read --id "$id" --file-path public_html/etc/shadow
printf x | as_panel x.txt
check "writing through the link is refused" refused is_link drive files-write --id "$id" --file-path public_html/shadow.txt --content-file "$work/x.txt"
check "a path out of the home is refused before it is sent" not drive files-read --id "$id" --file-path ../../etc/shadow
check "nothing of /etc/shadow reached the proof" bash -c "[ ! -e $work/shadow.out ] && ! grep -rqs '^root:' $work"
check "the link is still a link to /etc/shadow" test "$(readlink "$HOME_DIR/public_html/shadow.txt")" = /etc/shadow

echo
echo "## 6. An edit of index.php changes what the site serves"
printf '<?php echo "files proof one %s";\n' "$RUNID" | as_panel one.php
drive files-write --id "$id" --file-path public_html/index.php --content-file "$work/one.php" >/dev/null || fail "the broker writes index.php"
check "the site serves the first text" wait_for / 200 "files proof one $RUNID"
version="$(drive files-read --id "$id" --file-path public_html/index.php | field "['file']['version']")"
printf '<?php echo "files proof two %s";\n' "$RUNID" | as_panel two.php
drive files-write --id "$id" --file-path public_html/index.php --content-file "$work/two.php" --file-version "$version" >/dev/null || fail "the broker saves the edit at its version"
check "the site serves the edited text" wait_for / 200 "files proof two $RUNID"
check "a save at the old version is refused as changed" refused changed drive files-write --id "$id" --file-path public_html/index.php --content-file "$work/one.php" --file-version "$version"
check "the site still serves the edited text" wait_for / 200 "files proof two $RUNID"
echo "  $(stat -c '%U:%G %a' "$HOME_DIR/public_html/index.php") public_html/index.php"

echo
echo "## 7. Deleting a folder with links inside leaves the links' targets alone"
runuser -u "$SITE_USER" -- mkdir -p "$HOME_DIR/keep" "$HOME_DIR/public_html/old/sub"
runuser -u "$SITE_USER" -- sh -c "printf 'keep me\n' > '$HOME_DIR/keep/data.txt' && printf x > '$HOME_DIR/public_html/old/sub/a.txt'"
runuser -u "$SITE_USER" -- ln -s "$HOME_DIR/keep" "$HOME_DIR/public_html/old/keep-folder"
runuser -u "$SITE_USER" -- ln -s "$HOME_DIR/keep/data.txt" "$HOME_DIR/public_html/old/sub/keep-file"
runuser -u "$SITE_USER" -- ln -s /etc "$HOME_DIR/public_html/old/etc"
hostname_sum="$(sha256sum /etc/hostname)"
drive files-delete --id "$id" --file-path public_html/old >/dev/null || fail "the broker deletes the folder"
check "the folder is gone" test ! -e "$HOME_DIR/public_html/old"
check "the linked folder and its file are untouched" bash -c "[ \"\$(cat $HOME_DIR/keep/data.txt)\" = 'keep me' ]"
check "/etc is untouched" bash -c "[ \"\$(sha256sum /etc/hostname)\" = '$hostname_sum' ]"

echo
echo "## 8. A folder is packed into a .zip, without what its links point to"
as_user() { runuser -u "$SITE_USER" -- "$@"; }
SHOP="$HOME_DIR/public_html/shop"
as_user mkdir -p "$SHOP/img" "$SHOP/empty"
printf '<?php echo "files proof shop %s";\n' "$RUNID" | as_user tee "$SHOP/index.php" >/dev/null
head -c 204800 /dev/urandom | as_user tee "$SHOP/img/logo.bin" >/dev/null
printf '#!/bin/sh\necho run\n' | as_user tee "$SHOP/run.sh" >/dev/null
as_user chmod 0644 "$SHOP/index.php" "$SHOP/img/logo.bin"
as_user chmod 0755 "$SHOP" "$SHOP/img" "$SHOP/empty" "$SHOP/run.sh"
as_user ln -s /etc/shadow "$SHOP/shadow"
as_user ln -s /etc "$SHOP/etc"
as_user mkfifo "$SHOP/pipe"
# holds FILE NAME...: the archive holds exactly these names.
holds() {
  python3 -I -c "import sys,zipfile; sys.exit(sorted(zipfile.ZipFile(sys.argv[1]).namelist()) != sorted(sys.argv[2:]))" "$@"
}
# answer FILE EXPRESSION: the saved answer holds this.
answer() { python3 -I -c "import json,sys; d=json.load(open(sys.argv[1])); sys.exit(not eval(sys.argv[2]))" "$work/$1" "$2"; }
no_leftover() { [ -d "$HOME_DIR/keep" ] && [ -z "$(find "$HOME_DIR" -name '.sifruno-*' -print -quit)" ]; }
drive files-compress --id "$id" --file-path public_html/shop --file-to public_html/shop.zip > "$work/zip.json" 2>&1
echo "  $(tr -d ' \n' < "$work/zip.json")"
check "it packed three files and two folders, and left out two links and a pipe" answer zip.json "(d['files'],d['folders'],d['links'],d['special'])==(3,2,2,1)"
check "the .zip holds those names and no other" holds "$HOME_DIR/public_html/shop.zip" index.php run.sh img/ img/logo.bin empty/
check "the .zip is the site user's, and private to it (0600)" test "$(stat -c '%U:%G %a' "$HOME_DIR/public_html/shop.zip")" = "$SITE_USER:$SITE_USER 600"
zip_code="$(code /shop.zip)"
check "the site does not serve it ($zip_code)" test "$zip_code" = 403
zip_sum="$(sha256sum < "$HOME_DIR/public_html/shop.zip")"
check "a second .zip of the same name is refused" refused exists drive files-compress --id "$id" --file-path public_html/shop --file-to public_html/shop.zip
check "and the first is as it was" test "$(sha256sum < "$HOME_DIR/public_html/shop.zip")" = "$zip_sum"
drive files-compress --id "$id" --file-path public_html/shop --file-name index.php --file-name img --file-to public_html/shop/part.zip >/dev/null || fail "the broker packs two ticked names"
check "two ticked names make a .zip of those two" holds "$SHOP/part.zip" index.php img/ img/logo.bin
as_user rm -f "$SHOP/part.zip"
check "packing a linked folder is refused" refused is_link drive files-compress --id "$id" --file-path public_html/etc --file-to public_html/etc.zip
check "and made no .zip" test ! -e "$HOME_DIR/public_html/etc.zip"

echo
echo "## 9. An archive is unpacked as the site's user, and a hostile one gets nowhere"
drive files-extract --id "$id" --file-path public_html/shop.zip --file-to public_html/shop2 > "$work/unzip.json" 2>&1
echo "  $(tr -d ' \n' < "$work/unzip.json")"
NEW="$HOME_DIR/public_html/shop2"
check "it made a new folder with three files and two folders" answer unzip.json "(d['new_folder'],d['files'],d['folders'])==(True,3,2)"
check "the files are the same bytes" bash -c "cmp '$SHOP/index.php' '$NEW/index.php' && cmp '$SHOP/img/logo.bin' '$NEW/img/logo.bin' && cmp '$SHOP/run.sh' '$NEW/run.sh'"
check "all of it is the site user's" test "$(find "$NEW" -printf '%u:%g\n' | sort -u)" = "$SITE_USER:$SITE_USER"
check "a file is 0644, a program 0755 and a folder 0755" test "$(stat -c %a "$NEW/index.php" "$NEW/run.sh" "$NEW/img" "$NEW" | paste -sd ' ')" = "644 755 755 755"
check "the site serves the unpacked page" wait_for /shop2/index.php 200 "files proof shop $RUNID"
printf 'changed\n' | as_user tee "$NEW/run.sh" >/dev/null
printf 'mine\n' | as_user tee "$NEW/mine.txt" >/dev/null
check "unpacking over files that are there is refused" refused exists drive files-extract --id "$id" --file-path public_html/shop.zip --file-to public_html/shop2
check "and changed nothing" test "$(cat "$NEW/run.sh")" = changed
drive files-extract --id "$id" --file-path public_html/shop.zip --file-to public_html/shop2 --overwrite > "$work/again.json" 2>&1
check "with leave to replace, three files are replaced" answer again.json "d['replaced']==3"
check "a file the archive does not have stays" test "$(cat "$NEW/mine.txt")" = mine
# The hostile archives are made here and uploaded as anyone's would be.
python3 -I - "$work" <<'MAKE'
import io, os, sys, tarfile, zipfile
os.chdir(sys.argv[1])
with zipfile.ZipFile("climb.zip", "w") as z:
    z.writestr("good.txt", "good")
    z.writestr("../../climbed.txt", "climbed")
with zipfile.ZipFile("absolute.zip", "w") as z:
    z.writestr("/etc/sifruno-files-proof.txt", "absolute")
def add(t, name, data=None, **kw):
    i = tarfile.TarInfo(name)
    i.mode, i.uid, i.gid, i.uname, i.gname = 0o644, 0, 0, "root", "root"
    for k, v in kw.items():
        setattr(i, k, v)
    i.size = len(data or b"")
    t.addfile(i, io.BytesIO(data) if data is not None else None)
with tarfile.open("through.tar.gz", "w:gz") as t:
    add(t, "out", type=tarfile.SYMTYPE, linkname="/etc")
    add(t, "out/sifruno-files-proof.txt", b"through the link")
    add(t, "hard", type=tarfile.LNKTYPE, linkname="/etc/shadow")
    add(t, "null", type=tarfile.CHRTYPE, devmajor=1, devminor=3)
    add(t, "suid", b"#!/bin/sh\nid\n", mode=0o6755)
with zipfile.ZipFile("bomb.zip", "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("zeros.bin", bytes(40 << 20))
with tarfile.open("quota.tar.gz", "w:gz", compresslevel=1) as t:
    add(t, "small.bin", os.urandom(1 << 20))
    add(t, "zeros.bin", bytes(70 << 20))
open("text.zip", "w").write("not an archive\n")
MAKE
chown sifpanel "$work"/*.zip "$work"/*.tar.gz
for name in climb.zip absolute.zip through.tar.gz bomb.zip quota.tar.gz text.zip; do
  drive files-upload --id "$id" --file-path "$name" --from "$work/$name" >/dev/null || fail "$name is uploaded"
done
unpack() { drive files-extract --id "$id" --file-path "$1" --file-to "unpacked-$1"; }
before="$(find "$HOME_DIR" | sort | sha256sum)"
check "a name that climbs out of the folder refuses the whole archive" refused unsafe_entry unpack climb.zip
check "so does a full path" refused unsafe_entry unpack absolute.zip
check "40 MiB of nothing in $(( $(stat -c %s "$work/bomb.zip") / 1024 )) KiB is refused" refused too_large unpack bomb.zip
check "71 MiB is refused at the 64 MiB quota" refused quota unpack quota.tar.gz
check "a text file named .zip is refused" refused not_archive unpack text.zip
check "none of the five left a file or a folder" test "$(find "$HOME_DIR" | sort | sha256sum)" = "$before"
check "nothing was written in /etc or beside the home" bash -c "[ ! -e /etc/sifruno-files-proof.txt ] && [ ! -e /home/climbed.txt ] && [ ! -e $HOME_DIR/climbed.txt ]"
unpack through.tar.gz > "$work/through.json" 2>&1
echo "  $(tr -d ' \n' < "$work/through.json")"
check "an archive's links and its device are left out, and counted" answer through.json "(d['files'],d['links'],d['special'])==(2,2,1)"
OUT="$HOME_DIR/unpacked-through.tar.gz"
check "a name behind its link lands in a real folder" bash -c "[ ! -L '$OUT/out' ] && [ \"\$(cat '$OUT/out/sifruno-files-proof.txt')\" = 'through the link' ]"
check "and nothing in /etc" test ! -e /etc/sifruno-files-proof.txt
check "root's setuid program in it is the site user's, 0755" test "$(stat -c '%U:%G %a' "$OUT/suid")" = "$SITE_USER:$SITE_USER 755"

echo
echo "## 10. Files and folders are copied, never over a name that is there"
as_user chmod 0640 "$SHOP/img/logo.bin"
drive files-copy --id "$id" --file-path public_html --file-name shop --file-name index.php --file-to keep > "$work/copy.json" 2>&1
echo "  $(tr -d ' \n' < "$work/copy.json")"
COPY="$HOME_DIR/keep"
check "it copied four files and three folders, and left out two links and a pipe" answer copy.json "(d['files'],d['folders'],d['links'],d['special'])==(4,3,2,1)"
check "the copies are the same bytes" bash -c "cmp '$SHOP/img/logo.bin' '$COPY/shop/img/logo.bin' && cmp '$HOME_DIR/public_html/index.php' '$COPY/index.php'"
check "with the same permissions, and the site user's" test "$(stat -c '%U %a' "$COPY/shop/img/logo.bin" "$COPY/shop/run.sh" | paste -sd ' ')" = "$SITE_USER 640 $SITE_USER 755"
check "no link and no pipe came along" test "$(find "$COPY" -printf '%y\n' | sort -u | paste -sd ' ')" = "d f"
printf 'kept\n' | as_user tee "$COPY/index.php" >/dev/null
as_user rm -r "$COPY/shop"
check "a copy over a name that is there is refused" refused exists drive files-copy --id "$id" --file-path public_html --file-name shop --file-name index.php --file-to keep
check "it replaced nothing, and copied nothing of the rest" bash -c "[ \"\$(cat '$COPY/index.php')\" = kept ] && [ ! -e '$COPY/shop' ]"
check "a copy into a linked folder is refused" refused is_link drive files-copy --id "$id" --file-path public_html --file-name index.php --file-to public_html/etc
check "a folder is not copied into itself" invalid drive files-copy --id "$id" --file-path public_html --file-name shop --file-to public_html/shop/img
head -c $((35 * 1024 * 1024)) /dev/zero | as_user tee "$HOME_DIR/public_html/half.bin" >/dev/null
check "a copy that does not fit the quota is refused" refused quota drive files-copy --id "$id" --file-path public_html --file-name half.bin --file-to keep
check "and left nothing behind" test ! -e "$COPY/half.bin"
as_user rm -f "$HOME_DIR/public_html/half.bin"

echo
echo "## 11. Permissions and names"
drive files-mode --id "$id" --file-path public_html/shop/run.sh --file-mode 0600 >/dev/null || fail "the broker sets 0600"
check "a file's permissions are set" test "$(stat -c %a "$SHOP/run.sh")" = 600
check "a setuid bit is refused" invalid drive files-mode --id "$id" --file-path public_html/shop/run.sh --file-mode 4755
check "permissions through a link are refused" refused is_link drive files-mode --id "$id" --file-path public_html/shadow.txt --file-mode 0644
drive files-rename --id "$id" --file-path public_html/shop/run.sh --file-to keep/moved.sh >/dev/null || fail "the broker moves a file"
check "a file is moved to another folder" bash -c "[ ! -e '$SHOP/run.sh' ] && [ \"\$(tail -1 '$COPY/moved.sh')\" = 'echo run' ]"
check "a rename over a name that is there is refused" refused exists drive files-rename --id "$id" --file-path keep/moved.sh --file-to keep/index.php
check "and that file stays" test "$(cat "$COPY/index.php")" = kept
check "no hidden file of an unfinished job is left in the home" no_leftover
check "no helper is left running" bash -c "! pgrep -u $SITE_USER -x sifruno-files"

echo
echo "## 12. The trash: delete into it, put back, never overwrite, empty"
TRASH="$HOME_DIR/.sifruno-trash"
# item PATH: the ID of the trash item that was at PATH.
item() { drive files-trash-list --id "$id" | python3 -c "import json,sys; print(next(i['id'] for i in json.load(sys.stdin).get('items', []) if i['path']==sys.argv[1]))" "$1"; }
in_trash() { drive files-trash-list --id "$id" | field ".get('items', []).__len__()"; }
as_user mkdir "$HOME_DIR/public_html/new"
printf 'to the trash\n' | as_user tee "$HOME_DIR/public_html/new/note.txt" >/dev/null
as_user ln -s /etc "$HOME_DIR/public_html/new/etc"
drive files-trash --id "$id" --file-path public_html/new >/dev/null || fail "the broker moves a folder to the trash"
check "the folder is gone from the site" test ! -e "$HOME_DIR/public_html/new"
check "the trash is the site user's alone, outside public_html" test "$(stat -c '%U %a' "$TRASH")" = "$SITE_USER 700"
check "the web server cannot read it" bash -c "! runuser -u $ols_user -- ls $TRASH"
check "the trash lists it" test "$(in_trash)" = 1
as_user mkdir "$HOME_DIR/public_html/new"
check "put back over a name that is there is refused" refused exists drive files-trash-restore --id "$id" --item "$(item public_html/new)"
check "and nothing was replaced" test -z "$(ls -A "$HOME_DIR/public_html/new")"
as_user rmdir "$HOME_DIR/public_html/new"
drive files-trash-restore --id "$id" --item "$(item public_html/new)" >/dev/null || fail "the broker puts it back"
check "it is back, with its file and its link" bash -c "[ \"\$(cat $HOME_DIR/public_html/new/note.txt)\" = 'to the trash' ] && [ -L $HOME_DIR/public_html/new/etc ]"
check "the trash is empty again" test "$(in_trash)" = 0
drive files-trash --id "$id" --file-path public_html/new >/dev/null || fail "the broker moves it to the trash again"
drive files-trash --id "$id" --file-path keep/moved.sh >/dev/null || fail "the broker moves a file to the trash"
drive files-trash-purge --id "$id" --item "$(item keep/moved.sh)" >/dev/null || fail "the broker deletes one item for good"
check "one item was deleted for good" test "$(in_trash)" = 1
check "emptying the trash removes the rest" test "$(drive files-trash-empty --id "$id" | field "['left']")" = 0
check "the trash folder holds nothing" test -z "$(ls -A "$TRASH")"
check "and the link's target is untouched" test -e /etc/hostname
# An item past 30 days is removed the next time the file manager lists a folder.
as_user mkdir "$TRASH/1000000000-0000000000000001"
printf '{"path":"x","type":"file","size":1}\n' | as_user tee "$TRASH/1000000000-0000000000000001/info.json" >/dev/null
printf x | as_user tee "$TRASH/1000000000-0000000000000001/data" >/dev/null
drive files-list --id "$id" --file-path public_html >/dev/null || fail "the broker lists a folder"
check "an old item is removed by a folder's listing" test ! -e "$TRASH/1000000000-0000000000000001"

echo
echo "## 13. A suspended site's files can be read, not changed"
suspended="$(drive state --id "$id" --revision "$rev" --state suspended --reason 'Files proof suspend')" || fail "the broker suspends the account"
rev="$(printf '%s' "$suspended" | revision)"
check "the files list while suspended" drive files-list --id "$id" --file-path public_html
check "so does the trash" drive files-trash-list --id "$id"
check "a move to the trash is refused while suspended" conflict drive files-trash --id "$id" --file-path public_html/shop
check "so is emptying it" conflict drive files-trash-empty --id "$id"
check "a new folder is refused while suspended" not drive files-mkdir --id "$id" --file-path public_html/new
check "so is a .zip" conflict drive files-compress --id "$id" --file-path public_html/shop --file-to public_html/late.zip
check "so is unpacking an archive" conflict drive files-extract --id "$id" --file-path public_html/shop.zip --file-to public_html/late
check "so is a copy" conflict drive files-copy --id "$id" --file-path public_html --file-name shop --file-to keep
check "and nothing was made" bash -c "[ ! -e $HOME_DIR/public_html/late.zip ] && [ ! -e $HOME_DIR/public_html/late ] && [ ! -e $HOME_DIR/keep/shop ]"
resumed="$(drive state --id "$id" --revision "$rev" --state active --reason 'Files proof resume')" || fail "the broker resumes the account"
rev="$(printf '%s' "$resumed" | revision)"
check "a new folder is made once resumed" drive files-mkdir --id "$id" --file-path public_html/new
check "the new folder is the site user's, 0755" bash -c "[ \"\$(stat -c '%U %a' $HOME_DIR/public_html/new)\" = '$SITE_USER 755' ]"

echo
echo "## 14. Nothing of this is in the account's journal, and the delete still works"
at_revision() {
  drive list | python3 -c "import json,sys; a=[x for x in json.load(sys.stdin) if x['id']=='$id']; sys.exit(0 if a and a[0]['revision']==$rev else 1)"
}
check "the account's revision moved only for the state changes" at_revision
drive delete --id "$id" --revision "$rev" --reason 'Remove the files proof site' >/dev/null || fail "the broker deletes the account"
check "the Linux user is gone" bash -c "! getent passwd $SITE_USER"

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
