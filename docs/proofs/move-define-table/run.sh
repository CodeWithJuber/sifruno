#!/bin/sh
# Live proof for "a move takes a Define value from httpd -S".
#
# Runs Apache's own configuration tests (apache2ctl -S, -t -D DUMP_INCLUDES,
# -M and apache2 -S) on the scratch configurations in this folder, then feeds
# their real output and files through the move's reading code with the test
# in liveproof_test.go.txt, laid over internal/sitesource with go test
# -overlay. No Apache process is started: every command here is a
# configuration test that reads, prints and exits.
#
# Needs Ubuntu's apache2 package (2.4.58 on 24.04) and Go. Set:
#   WT    a checkout of the branch to test
#   WORK  an empty scratch folder
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
WT="${WT:?set WT to a checkout of the branch}"
WORK="${WORK:?set WORK to an empty scratch folder}"
cut() { sed "s#$WORK#<work>#g"; }

echo "== Apache: $(/usr/sbin/apache2 -v | head -1)"

# 1. What httpd -S prints for Define lines (main.conf run with apache2 -f).
for c in e1 e1b; do
	mkdir -p "$WORK/$c/logs"
	sed "s#@DIR@#$WORK/$c#g" "$HERE/table-format/$c-main.conf" > "$WORK/$c/main.conf"
	env MYENV=/from/env /usr/sbin/apache2 -d "$WORK/$c" -f "$WORK/$c/main.conf" -D CLIBARE -D CLIVAL=fromcli -S > "$WORK/$c/S.out" 2>&1
	echo "== $c: MYENV=/from/env apache2 -f main.conf -D CLIBARE -D CLIVAL=fromcli -S 2>&1, rc=$?"
	cut < "$WORK/$c/S.out" | grep -v '^\['
done

# 2. Two Debian-layout servers, read the way the move reads an old server.
printf '{"Replace":{"%s":"%s"}}' "$WT/internal/sitesource/zz_liveproof_test.go" "$WORK/liveproof_test.go" > "$WORK/overlay.json"
cp "$HERE/liveproof_test.go.txt" "$WORK/liveproof_test.go"
for c in e2 e3; do
	mkdir -p "$WORK/$c/run" "$WORK/$c/lock" "$WORK/$c/log"
	cp -R "$HERE/$c" "$WORK/$c/root"
	grep -rl '@ROOT@\|@VAR@' "$WORK/$c/root" | while read -r f; do
		sed -i "s#@ROOT@#$WORK/$c/root#g; s#@VAR@#$WORK/$c#g" "$f"
	done
	conf="$WORK/$c/root/etc/apache2"
	APACHE_CONFDIR="$conf" /usr/sbin/apache2ctl -S > "$WORK/$c/ctl-S-merged.out" 2>&1
	echo "== $c: apache2ctl -S 2>&1, rc=$?"
	cut < "$WORK/$c/ctl-S-merged.out" | grep -v '^\['
	APACHE_CONFDIR="$conf" /usr/sbin/apache2ctl -t -D DUMP_INCLUDES > "$WORK/$c/ctl-tDDUMP_INCLUDES.out" 2> "$WORK/$c/ctl-tDDUMP_INCLUDES.err"
	echo "== $c: apache2ctl -t -D DUMP_INCLUDES, rc=$?"
	cut < "$WORK/$c/ctl-tDDUMP_INCLUDES.out"
	APACHE_CONFDIR="$conf" /usr/sbin/apache2ctl -M > "$WORK/$c/ctl-M.out" 2> "$WORK/$c/ctl-M.err"
	echo "== $c: apache2ctl -M, rc=$?"
	echo "== $c: the move's reading code on that output"
	(cd "$WT" && LIVE_CASE=$c LIVE_DIR="$WORK/$c" LIVE_ROOT="$WORK/$c/root" \
		go test -count=1 -run TestLiveProof -v -overlay "$WORK/overlay.json" ./internal/sitesource/ 2>&1) |
		cut | sed -E 's/ \([0-9.]+s\)$//; s/\t[0-9.]+s$//'
done

echo "== Apache processes left running:"
pgrep -a -x apache2 || echo none
