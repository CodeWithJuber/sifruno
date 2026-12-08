#!/bin/bash
# Live check of the Content-Type the panel sends with its own built files,
# on the host it runs on. The panel's handler (api.New, built from REPO with
# serve.go.txt) serves a small built panel from WORK/ui on 127.0.0.1:PORT;
# curl prints the status, type and encoding of a script, a stylesheet and an
# SVG, with and without gzip. Then the static-file tests run against the
# host's own mime.types. The server is stopped by its process number.
#
#   bash run.sh REPO WORK [PORT]
R=$(realpath "${1:?REPO}")
T=$(realpath "${2:?WORK}")
PORT=${3:-18931}
run() { echo "\$ $*"; "$@"; echo "[exit $?]"; }
export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=${GOTOOLCHAIN:-local}
umask 022

echo "# $(date -u +%FT%TZ) on $(. /etc/os-release; echo "$PRETTY_NAME"), $(go version), uid $(id -u)"
echo "# code: $(git -C "$R" log -1 --format='%h %s')$(git -C "$R" diff --quiet || echo " + working tree: $(git -C "$R" diff --stat | tail -n 1)")"
echo; echo "## 1. The host's MIME table"
run sh -c 'rpm -qf /etc/mime.types 2>/dev/null || dpkg -S /etc/mime.types 2>/dev/null || echo "no package owns /etc/mime.types"'
run sh -c "grep -E '\\s(js|mjs|css|svg|json)(\\s|\$)' /etc/mime.types"

echo; echo "## 2. Build the panel's handler"
[ -e "$R/cmd/zzserve" ] && { echo "REFUSED: $R/cmd/zzserve exists"; exit 1; }
mkdir -p "$R/cmd/zzserve" "$T"
cp "$(dirname "$(realpath "$0")")/serve.go.txt" "$R/cmd/zzserve/main.go"
(cd "$R" && go build -o "$T/serve" ./cmd/zzserve); built=$?
rm -r "$R/cmd/zzserve"
[ "$built" = 0 ] || { echo "build failed"; exit 1; }

echo; echo "## 3. A built panel in miniature, served on 127.0.0.1:$PORT"
U=$T/ui
mkdir -p "$U/assets" "$U/brand"
printf '<!doctype html><html><head><meta charset="utf-8"><script type="module" src="/assets/index-AbC123.js"></script></head><body></body></html>\n' > "$U/index.html"
for i in $(seq 1 200); do echo "export function render$i(){return document.createElement('div')}"; done > "$U/assets/index-AbC123.js"
for i in $(seq 1 200); do echo ".card$i{border:1px solid var(--border)}"; done > "$U/assets/index-DeF456.css"
{ echo '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">'; for i in $(seq 1 100); do echo '<path d="M0 0h24v24H0z"/>'; done; echo '</svg>'; } > "$U/brand/logo.svg"
"$T/serve" "$U" "127.0.0.1:$PORT" 2> "$T/serve.log" &
PID=$!
for i in $(seq 1 50); do curl -s -o /dev/null "http://127.0.0.1:$PORT/" && break; sleep 0.2; done
for p in /assets/index-AbC123.js /assets/index-DeF456.css /brand/logo.svg; do
	for enc in gzip none; do
		echo "\$ curl -s -o /dev/null -D - $( [ $enc = gzip ] && echo "-H 'Accept-Encoding: gzip' ")http://127.0.0.1:$PORT$p"
		if [ $enc = gzip ]; then h=$(curl -s -o /dev/null -D - -H 'Accept-Encoding: gzip' "http://127.0.0.1:$PORT$p"); else h=$(curl -s -o /dev/null -D - "http://127.0.0.1:$PORT$p"); fi
		echo "$h" | tr -d '\r' | grep -iE '^(HTTP/|content-type:|content-encoding:)' | sed 's/^/  /'
	done
done
run kill "$PID"
wait "$PID" 2>/dev/null
if kill -0 "$PID" 2>/dev/null; then echo "serve ($PID) is still running"; else echo "serve ($PID) stopped"; fi
run sh -c 'pgrep -x serve || echo "no process named serve"'

echo; echo "## 4. The static-file tests, with this host's mime.types"
(cd "$R" && go test ./internal/api -run 'TestStatic' -count=1 -v > "$T/test.log" 2>&1; echo "[exit $?]" >> "$T/test.log")
grep -E '^(--- |ok|FAIL|\[exit)|static_files_test' "$T/test.log"
