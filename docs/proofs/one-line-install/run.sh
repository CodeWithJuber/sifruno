#!/usr/bin/env bash
# Live proof of scripts/install/get.sh, the one-line installer, in a throwaway
# Linux container as root (not the dev VM): Ubuntu first, then AlmaLinux 9.
# From the repository root, with Go 1.27.1, Node.js 24, curl, openssl,
# python3 and runuser:
#
#   SIFRUNO_RELEASE_OUT=/some/dir scripts/install/build-release.sh
#   bash docs/proofs/one-line-install/run.sh /some/dir 2>&1 | tee transcript.txt
#
# RELEASE_DIR may also hold a release built elsewhere, with its .sha256 file.
# On AlmaLinux 9 the machine's own os-release is accepted where another
# system's is refused, and with SIFRUNO_PROOF_REAL_DNF=1 (a throwaway
# machine only: it removes the tar package) the real dnf installs tar again.
#
# It never runs the real install.sh. get.sh runs a stand-in install.sh that
# prints its arguments, inside a stand-in release: the real release from
# build-release.sh with only install.sh replaced, then summed and packed by
# build-release.sh's own commands. A Python HTTPS server on 127.0.0.1 serves
# it with a throwaway CA, which curl takes from CURL_CA_BUNDLE, so get.sh's
# HTTPS-only download runs unchanged. get.sh reads a stand-in AlmaLinux 9
# os-release (SIFRUNO_GET_OS_RELEASE, its test-only setting) except where
# the OS check itself is tested. Two cases ask the real GitHub. Each PASS or
# FAIL line with two spaces is one check; the run passes with no FAIL line.
#
# The checks pass their values to bash -c '...' as arguments, so its
# single quotes are meant (SC2016); /etc/os-release is the machine's own.
# shellcheck disable=SC2016,SC1091
set -uo pipefail
umask 022

REAL="${1:?usage: run.sh RELEASE_DIR (where build-release.sh wrote sifruno-linux-amd64.tar.gz)}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
GET="$REPO_ROOT/scripts/install/get.sh"
NAME=sifruno-linux-amd64
T="$(mktemp -d)"
SERVER_PID=""
PASSES=0
FAILS=0

finish() {
  if [ -n "$SERVER_PID" ] && kill -0 "$SERVER_PID" 2>/dev/null; then kill "$SERVER_PID"; fi
  rm -rf -- "$T"
}
trap finish EXIT

pass() { PASSES=$((PASSES + 1)); echo "PASS  $*"; }
fail() { FAILS=$((FAILS + 1)); echo "FAIL  $*"; }
check() { if "${@:2}"; then pass "$1"; else fail "$1"; fi; }
# Paths in the output are shortened: $T is this run's temporary folder.
show() { sed -e "s#$T#\$T#g" -e "s#$REPO_ROOT#.#g"; }
heading() { printf '\n### %s\n' "$*"; }
tmp_empty() { [ -z "$(ls -A "$T/tmp")" ]; }
logged() { grep -qF -- "$1" "$T/log"; }
not_logged() { ! grep -qF -- "$1" "$T/log"; }
rc_is() { [ "$RC" = "$1" ]; }
# Whether this machine itself is AlmaLinux 9, as get.sh reads os-release.
alma9_host() { (. /etc/os-release && [ "${ID:-}" = almalinux ] && [ "${VERSION_ID%%.*}" = 9 ]); }

# run_get [ENV=VALUE...] -- [GET.SH ARGS...]: runs get.sh as root with the
# stand-in AlmaLinux 9 os-release, this run's CA and its own TMPDIR.
run_get() {
  local -a envs=()
  while [ $# -gt 0 ] && [ "$1" != -- ]; do envs+=("$1"); shift; done
  shift
  printf '$ %sbash get.sh%s\n' "${envs[*]:+${envs[*]} }" "${*:+ $*}" | show
  (cd "$T" && env SIFRUNO_GET_OS_RELEASE="$T/os/alma9" TMPDIR="$T/tmp" CURL_CA_BUNDLE="$T/ca/ca.pem" \
    ${envs[@]+"${envs[@]}"} bash "$GET" "$@") >"$T/log" 2>&1
  RC=$?
  show <"$T/log"
  echo "(exit $RC)"
}

heading "Machine and inputs"
date -u +%FT%TZ
(. /etc/os-release && echo "$PRETTY_NAME, $(uname -m), kernel $(uname -r)")
bash --version | head -n 1
curl --version | head -n 1
openssl version
python3 --version
echo "get.sh sha256 $(sha256sum "$GET" | cut -d' ' -f1), $(wc -c <"$GET") bytes"
echo "real release: $(cat "$REAL/$NAME.tar.gz.sha256")"

heading "Setup: a stand-in release, a throwaway CA and an HTTPS server on 127.0.0.1"
mkdir -p "$T/tmp" "$T/os" "$T/ca" "$T/build" "$T/www" "$T/fakebin"
printf 'NAME="AlmaLinux"\nVERSION="9.6 (Sage Margay)"\nID="almalinux"\nVERSION_ID="9.6"\nPRETTY_NAME="AlmaLinux 9.6 (Sage Margay)"\n' >"$T/os/alma9"
printf 'NAME="AlmaLinux"\nID="almalinux"\nVERSION_ID="8.10"\nPRETTY_NAME="AlmaLinux 8.10 (Cerulean Leopard)"\n' >"$T/os/alma8"
printf 'NAME="Rocky Linux"\nID="rocky"\nVERSION_ID="9.6"\nPRETTY_NAME="Rocky Linux 9.6 (Blue Onyx)"\n' >"$T/os/rocky9"

tar -xzf "$REAL/$NAME.tar.gz" -C "$T/build"
root="$T/build/$NAME"
cat >"$root/install.sh" <<'STUB'
#!/usr/bin/env bash
# Stand-in for the release's install.sh in the one-line installer's proof:
# it prints how get.sh ran it and changes nothing.
printf 'stub install.sh: ran from %s as %s, umask %s\n' "$(pwd)" "$(id -un)" "$(umask)"
printf 'stub install.sh: get.sh'"'"'s folder is %s\n' "$(stat -c '%a, owner %U' ../..)"
printf 'stub install.sh: %d arguments:' "$#"; [ "$#" = 0 ] || printf ' [%s]' "$@"; printf '\n'
[ -z "${STUB_MARKER:-}" ] || : >"$STUB_MARKER"
exit "${STUB_EXIT:-0}"
STUB
# build-release.sh's own commands, from "Fixed modes" to the .sha256.
pack() { # pack STAGE OUTDIR
  local r="$1/$NAME"
  chmod -R u=rwX,go=rX "$r"
  chmod 0755 "$r/install.sh" "$r"/bin/*
  find "$r/ui" "$r/phpmyadmin" -type f -exec chmod 0644 {} +
  (cd "$r" && find bin ui phpmyadmin install.sh -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum >SHA256SUMS)
  mkdir -p "$2"
  tar -C "$1" --sort=name --owner=0 --group=0 --numeric-owner -czf "$2/$NAME.tar.gz" "$NAME"
  (cd "$2" && sha256sum "$NAME.tar.gz" >"$NAME.tar.gz.sha256")
}
pack "$T/build" "$T/www/good"
GOOD_SHA="$(cut -d' ' -f1 "$T/www/good/$NAME.tar.gz.sha256")"
FILES="$(wc -l <"$root/SHA256SUMS")"
echo "stand-in release: $GOOD_SHA, $FILES files in SHA256SUMS, install.sh replaced by the stub"
cp "$GET" "$T/www/get.sh"

# Bad releases, each with a .sha256 that matches its own tarball unless the
# case is about the .sha256 itself.
mkdir -p "$T/www/tampered" "$T/www/wrongsum" "$T/www/othername"
cp "$T/www/good/$NAME.tar.gz" "$T/www/good/$NAME.tar.gz.sha256" "$T/www/tampered/"
printf 'X' | dd of="$T/www/tampered/$NAME.tar.gz" bs=1 seek=20000000 conv=notrunc status=none
! cmp -s "$T/www/good/$NAME.tar.gz" "$T/www/tampered/$NAME.tar.gz" ||
  printf 'Y' | dd of="$T/www/tampered/$NAME.tar.gz" bs=1 seek=20000000 conv=notrunc status=none
echo "tampered copy: one byte changed at offset 20000000: $(cmp "$T/www/good/$NAME.tar.gz" "$T/www/tampered/$NAME.tar.gz" | sed "s#$T/##g")"
cp "$T/www/good/$NAME.tar.gz" "$T/www/wrongsum/"
printf '%s  %s.tar.gz\n' "$(printf 'not this release' | sha256sum | cut -d' ' -f1)" "$NAME" >"$T/www/wrongsum/$NAME.tar.gz.sha256"
cp "$T/www/good/$NAME.tar.gz" "$T/www/othername/"
printf 'a decoy file the server also hands out\n' >"$T/www/othername/decoy"
(cd "$T/www/othername" && sha256sum decoy >"$NAME.tar.gz.sha256")

cp -a "$T/build" "$T/build-inner"
printf '<!-- changed after SHA256SUMS -->\n' >>"$T/build-inner/$NAME/ui/index.html"
mkdir -p "$T/www/innerbad"
tar -C "$T/build-inner" --sort=name --owner=0 --group=0 --numeric-owner -czf "$T/www/innerbad/$NAME.tar.gz" "$NAME"
(cd "$T/www/innerbad" && sha256sum "$NAME.tar.gz" >"$NAME.tar.gz.sha256")

mkdir -p "$T/extra" "$T/www/outside"
printf 'outside the release folder\n' >"$T/extra/evil.txt"
tar --sort=name --owner=0 --group=0 --numeric-owner -czf "$T/www/outside/$NAME.tar.gz" -C "$T/build" "$NAME" -C "$T/extra" evil.txt
(cd "$T/www/outside" && sha256sum "$NAME.tar.gz" >"$NAME.tar.gz.sha256")

cp -a "$T/build" "$T/build-link"
ln -s /etc/shadow "$T/build-link/$NAME/ui/shadow"
mkdir -p "$T/www/symlink"
tar -C "$T/build-link" --sort=name --owner=0 --group=0 --numeric-owner -czf "$T/www/symlink/$NAME.tar.gz" "$NAME"
(cd "$T/www/symlink" && sha256sum "$NAME.tar.gz" >"$NAME.tar.gz.sha256")

openssl req -x509 -newkey rsa:2048 -nodes -keyout "$T/ca/ca.key" -out "$T/ca/ca.pem" -days 2 \
  -subj "/CN=Sifruno get.sh proof CA" -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign 2>/dev/null
openssl req -newkey rsa:2048 -nodes -keyout "$T/ca/server.key" -out "$T/ca/server.csr" -subj "/CN=127.0.0.1" 2>/dev/null
printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\nextendedKeyUsage=serverAuth\n' >"$T/ca/ext"
openssl x509 -req -in "$T/ca/server.csr" -CA "$T/ca/ca.pem" -CAkey "$T/ca/ca.key" -CAcreateserial \
  -out "$T/ca/server.pem" -days 2 -extfile "$T/ca/ext" 2>/dev/null
cat >"$T/server.py" <<'PY'
import functools, http.server, ssl, sys
root, port, cert, key = sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4]
class Handler(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        # /to-http/FILE answers with a redirect to plain http.
        if self.path.startswith("/to-http/"):
            self.send_response(302)
            self.send_header("Location", "http://127.0.0.1:%d/good/%s" % (port, self.path.rsplit("/", 1)[1]))
            self.end_headers()
            return
        super().do_GET()
    def log_message(self, fmt, *args):
        sys.stderr.write("server: " + (fmt % args) + "\n")
        sys.stderr.flush()
httpd = http.server.ThreadingHTTPServer(("127.0.0.1", port), functools.partial(Handler, directory=root))
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(cert, key)
httpd.socket = ctx.wrap_socket(httpd.socket, server_side=True)
httpd.serve_forever()
PY
PORT="$(python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
python3 -I "$T/server.py" "$T/www" "$PORT" "$T/ca/server.pem" "$T/ca/server.key" 2>>"$T/server.log" &
SERVER_PID=$!
for _ in $(seq 50); do
  curl -fsS --cacert "$T/ca/ca.pem" -o /dev/null "https://127.0.0.1:$PORT/get.sh" 2>/dev/null && break
  sleep 0.2
done
echo "HTTPS server: python3 http.server, pid $SERVER_PID, https://127.0.0.1:$PORT/ with the throwaway CA"
BASE="https://127.0.0.1:$PORT"
: >"$T/server.log"

heading "Syntax and help"
check "bash -n get.sh" bash -n "$GET"
printf '$ bash get.sh --help\n'
bash "$GET" --help >"$T/log" 2>&1
RC=$?
show <"$T/log"
check "--help exits 0 and names get.sh's options and install.sh's" \
  bash -c '[ "$1" = 0 ] && grep -q -- "--release-url URL" "$2" && grep -q -- "--panel-host NAME" "$2" && grep -q -- "--dry-run" "$2"' _ "$RC" "$T/log"

heading "A good run: download over HTTPS, both checksums, install.sh with the options passed through"
run_get -- --release-url "$BASE/good/$NAME.tar.gz" --panel-host panel.example.com --public-ip 203.0.113.10 --no-firewall --dry-run
check "exit 0" rc_is 0
check "the tarball's SHA-256 checked before unpacking" logged "ok: the tarball's SHA-256 is $GOOD_SHA, as its .sha256 file says"
check "every file checked against SHA256SUMS" logged "ok: all $FILES files match the release's SHA256SUMS"
check "install.sh got exactly the options get.sh did not know" logged "stub install.sh: 6 arguments: [--panel-host] [panel.example.com] [--public-ip] [203.0.113.10] [--no-firewall] [--dry-run]"
check "install.sh ran as root with umask 022 from the unpacked release" logged "as root, umask 0022"
check "get.sh's folder was root's alone (0700) while install.sh ran" logged "get.sh's folder is 700, owner root"
check "the temporary folder is gone afterwards" tmp_empty
echo "The server's log for this run:"
show <"$T/server.log"
: >"$T/server.log"

heading "The one-line form: curl ... | bash -s -- OPTIONS"
printf '$ curl -fsSL %s/get.sh | bash -s -- --release-url %s/good/%s.tar.gz --sha256 %s --no-start\n' "$BASE" "$BASE" "$NAME" "$GOOD_SHA" | show
(cd "$T" && export SIFRUNO_GET_OS_RELEASE="$T/os/alma9" TMPDIR="$T/tmp" CURL_CA_BUNDLE="$T/ca/ca.pem" &&
  curl -fsSL "$BASE/get.sh" | bash -s -- --release-url "$BASE/good/$NAME.tar.gz" --sha256 "$GOOD_SHA" --no-start) >"$T/log" 2>&1
RC=$?
show <"$T/log"
echo "(exit $RC)"
check "exit 0" rc_is 0
check "--sha256 checked as well" logged "as its .sha256 file says and as --sha256 asked"
check "install.sh got --no-start alone" logged "stub install.sh: 1 arguments: [--no-start]"
check "the temporary folder is gone afterwards" tmp_empty

heading "The release named by SIFRUNO_RELEASE_URL instead of the option"
run_get SIFRUNO_RELEASE_URL="$BASE/good/$NAME.tar.gz" --
check "exit 0, and install.sh got no options" bash -c '[ "$1" = 0 ] && grep -qF "stub install.sh: 0 arguments:" "$2"' _ "$RC" "$T/log"
check "the temporary folder is gone afterwards" tmp_empty

heading "A tampered tarball is refused before it is unpacked"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/tampered/$NAME.tar.gz"
check "exit 1" rc_is 1
check "says the tarball does not match its SHA-256" logged "The downloaded tarball does not match its SHA-256, so get.sh stopped before unpacking it."
check "names both SHA-256 values under Technical details" logged "Technical details: expected $GOOD_SHA, got"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A .sha256 with another SHA-256 is refused"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/wrongsum/$NAME.tar.gz"
check "exit 1" rc_is 1
check "says the tarball does not match its SHA-256" logged "does not match its SHA-256"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A .sha256 that names another file is refused (sha256sum -c would have checked that file instead)"
echo "\$ cat othername/$NAME.tar.gz.sha256"
cat "$T/www/othername/$NAME.tar.gz.sha256"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/othername/$NAME.tar.gz"
check "exit 1" rc_is 1
check "says the checksum file is not a release's one line" logged "is not the one line a release has"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A tarball that differs from the SHA-256 given with --sha256 is refused"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/good/$NAME.tar.gz" --sha256 "$(printf '%064d' 0)"
check "exit 1" rc_is 1
check "says it does not match the SHA-256 given with --sha256" logged "does not match the SHA-256 you gave with --sha256"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A file changed after SHA256SUMS was made is refused, though the tarball matches its .sha256"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/innerbad/$NAME.tar.gz"
check "exit 1" rc_is 1
check "says a file does not match SHA256SUMS, and which" bash -c 'grep -qF "A file in the release does not match its SHA256SUMS." "$1" && grep -qF "ui/index.html: FAILED" "$1"' _ "$T/log"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A tarball with an entry outside sifruno-linux-amd64/ is refused before it is unpacked"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/outside/$NAME.tar.gz"
check "exit 1" rc_is 1
check "says the tarball holds entries outside the folder, and names one" bash -c 'grep -qF "The tarball holds entries outside sifruno-linux-amd64/." "$1" && grep -qF "Technical details: evil.txt" "$1"' _ "$T/log"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A tarball with a link in it is refused before it is unpacked"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/symlink/$NAME.tar.gz"
check "exit 1" rc_is 1
check "says the tarball holds a link" logged "The tarball holds a link or a special file."
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "Plain http is refused, as an address and after a redirect"
run_get -- --release-url "http://127.0.0.1:$PORT/good/$NAME.tar.gz"
check "an http:// address: exit 2 before anything is downloaded" bash -c '[ "$1" = 2 ] && grep -qF "takes an https:// address" "$2"' _ "$RC" "$T/log"
run_get STUB_MARKER="$T/ran" -- --release-url "$BASE/to-http/$NAME.tar.gz"
check "a redirect to http: exit 1, curl refused to follow it" bash -c '[ "$1" = 1 ] && grep -qF "Downloading the release tarball failed (HTTP 302)." "$2" && grep -qi "protocol" "$2"' _ "$RC" "$T/log"
check "install.sh did not run" bash -c '[ ! -e "$1" ]' _ "$T/ran"
check "the temporary folder is gone afterwards" tmp_empty

heading "A download cut off part-way runs nothing"
SIZE="$(wc -c <"$GET")"
LAST="$(tail -n 1 "$GET" | wc -c)"
echo "get.sh is $SIZE bytes; its last line, the call to main, is $LAST bytes:"
tail -n 1 "$GET"
cuts=()
for ((n = 0; n < SIZE - LAST; n += 256)); do cuts+=("$n"); done
# Every cut inside the last line, up to just before its closing brace. Only
# the final newline may go: the line is then whole and runs.
for ((n = SIZE - LAST; n <= SIZE - 2; n++)); do cuts+=("$n"); done
ran=0
started=0
for n in "${cuts[@]}"; do
  rm -f "$T/ran"
  head -c "$n" "$GET" | (cd "$T" && env SIFRUNO_GET_OS_RELEASE="$T/os/alma9" TMPDIR="$T/tmp" CURL_CA_BUNDLE="$T/ca/ca.pem" STUB_MARKER="$T/ran" \
    bash -s -- --release-url "$BASE/good/$NAME.tar.gz") >"$T/log" 2>&1
  [ ! -e "$T/ran" ] || ran=$((ran + 1))
  ! grep -q '^== ' "$T/log" || started=$((started + 1))
  case "$n" in
    5120 | $((SIZE - LAST + 20)) | $((SIZE - 2)))
      echo "cut after $n bytes, ending [$(head -c "$n" "$GET" | tail -c 40 | sed -z 's/\n/\\n/g')]:"
      show <"$T/log" | sed 's/^/  /'
      ;;
  esac
done
echo "${#cuts[@]} cut points: every 256 bytes up to the last line, then every byte of the last line before its closing brace"
check "no cut ran install.sh" [ "$ran" = 0 ]
check "no cut started main (no '== ' line printed)" [ "$started" = 0 ]
check "no cut made a temporary folder" tmp_empty
rm -f "$T/ran"
head -c "$((SIZE - 1))" "$GET" | (cd "$T" && env SIFRUNO_GET_OS_RELEASE="$T/os/alma9" TMPDIR="$T/tmp" CURL_CA_BUNDLE="$T/ca/ca.pem" STUB_MARKER="$T/ran" \
  bash -s -- --release-url "$BASE/good/$NAME.tar.gz") >"$T/log" 2>&1
check "the whole script without its final newline runs, as the whole file does" bash -c '[ -e "$1" ]' _ "$T/ran"

heading "Not root: refused before anything is downloaded"
: >"$T/server.log"
printf '$ runuser -u nobody -- bash -s -- --release-url ... < get.sh\n'
(cd / && runuser -u nobody -- env TMPDIR=/tmp bash -s -- --release-url "$BASE/good/$NAME.tar.gz" <"$GET") >"$T/log" 2>&1
RC=$?
show <"$T/log"
echo "(exit $RC)"
check "exit 1, says it is not root and how to run it" bash -c '[ "$1" = 1 ] && grep -qF "This is not running as root (you are nobody)." "$2" && grep -qF "curl -fsSL https://get.hostlelo.com | sudo bash" "$2"' _ "$RC" "$T/log"
check "nothing was downloaded" bash -c '! grep -q "GET /good" "$1"' _ "$T/server.log"

if alma9_host; then
  heading "This machine's own os-release (AlmaLinux 9) is accepted; stand-ins that are not AlmaLinux 9 are refused"
else
  heading "Not AlmaLinux 9: refused (this container's own os-release, then stand-ins)"
fi
printf '$ bash get.sh --dry-run   (reading this container'"'"'s /etc/os-release)\n'
(cd "$T" && env TMPDIR="$T/tmp" bash "$GET" --dry-run) >"$T/log" 2>&1
RC=$?
show <"$T/log"
echo "(exit $RC)"
if alma9_host; then
  # What GitHub answers (no release yet, or the latest one) is not checked here.
  check "this AlmaLinux 9 is accepted, and get.sh goes on to ask GitHub" bash -c 'grep -qF "ok: running as root on AlmaLinux 9" "$1" && grep -qF "Asking GitHub for the latest Sifruno release" "$1" && ! grep -qF "not AlmaLinux 9." "$1"' _ "$T/log"
else
  check "Ubuntu refused: exit 1, names the system" bash -c '[ "$1" = 1 ] && grep -qF "This server runs Ubuntu" "$2" && grep -qF "not AlmaLinux 9." "$2"' _ "$RC" "$T/log"
fi
for os in alma8 rocky9; do
  printf '$ bash get.sh   (os-release of %s)\n' "$os"
  (cd "$T" && env SIFRUNO_GET_OS_RELEASE="$T/os/$os" TMPDIR="$T/tmp" bash "$GET") >"$T/log" 2>&1
  RC=$?
  show <"$T/log"
  echo "(exit $RC)"
  check "$os refused with exit 1" bash -c '[ "$1" = 1 ] && grep -qF "not AlmaLinux 9." "$2"' _ "$RC" "$T/log"
done
check "no temporary folder was made" tmp_empty

heading "No tar on a minimal image: a dry run stops with the command, a real run installs it with dnf"
REAL_TAR="$(command -v tar)"
for d in /usr/local/sbin /usr/local/bin /usr/sbin /usr/bin /sbin /bin; do
  for f in "$d"/*; do
    # An empty folder leaves the pattern as written.
    [ -e "$f" ] || continue
    b="${f##*/}"
    [ "$b" = tar ] || [ -e "$T/fakebin/$b" ] || ln -s "$f" "$T/fakebin/$b"
  done
done
rm -f "$T/fakebin/dnf"
cat >"$T/fakebin/dnf" <<STUB
#!/bin/bash
# Stand-in for dnf: says what it was asked and "installs" tar by linking it.
echo "stub dnf: \$*"
[ "\${*: -1}" != tar ] || ln -s "$REAL_TAR" "$T/fakebin/tar"
STUB
chmod 0755 "$T/fakebin/dnf"
run_get PATH="$T/fakebin" -- --release-url "$BASE/good/$NAME.tar.gz" --dry-run
check "dry run: exit 1, names tar and the dnf command, installs nothing" bash -c '[ "$1" = 1 ] && grep -qF "This server has no tar." "$2" && grep -qF "dnf -y install tar" "$2" && ! grep -q "stub dnf" "$2" && [ ! -e "$3" ]' _ "$RC" "$T/log" "$T/fakebin/tar"
run_get PATH="$T/fakebin" -- --release-url "$BASE/good/$NAME.tar.gz" --no-start
check "real run: dnf -y -q install tar, then the install goes on" bash -c '[ "$1" = 0 ] && grep -qF "stub dnf: -y -q install tar" "$2" && grep -qF "stub install.sh: 1 arguments: [--no-start]" "$2"' _ "$RC" "$T/log"
check "the temporary folder is gone afterwards" tmp_empty

if [ "${SIFRUNO_PROOF_REAL_DNF:-}" = 1 ] && alma9_host; then
  heading "The real dnf on this AlmaLinux 9: the tar package is removed, and get.sh has dnf install it again"
  printf '$ rpm -q tar; rpm -e --nodeps tar\n'
  rpm -q tar
  rpm -e --nodeps tar
  check "tar is gone from this machine" bash -c '! command -v tar >/dev/null 2>&1 && ! rpm -q tar >/dev/null 2>&1'
  run_get -- --release-url "$BASE/good/$NAME.tar.gz" --dry-run
  check "dry run: exit 1, names tar and the dnf command, installs nothing" bash -c '[ "$1" = 1 ] && grep -qF "This server has no tar." "$2" && grep -qF "dnf -y install tar" "$2" && ! command -v tar >/dev/null 2>&1' _ "$RC" "$T/log"
  run_get -- --release-url "$BASE/good/$NAME.tar.gz" --no-start
  printf '$ rpm -q tar\n'
  rpm -q tar
  check "real run: dnf installed tar, and the install went on with it" bash -c '[ "$1" = 0 ] && grep -qF "Installing tar with dnf" "$2" && grep -qF "stub install.sh: 1 arguments: [--no-start]" "$2" && rpm -q tar >/dev/null 2>&1 && command -v tar >/dev/null 2>&1' _ "$RC" "$T/log"
  check "the temporary folder is gone afterwards" tmp_empty
  # Whatever happened above, this machine gets its tar back.
  command -v tar >/dev/null 2>&1 || dnf -y -q install tar
fi

heading "install.sh fails: get.sh passes its exit status on, says so, and still cleans up"
run_get STUB_EXIT=3 -- --release-url "$BASE/good/$NAME.tar.gz"
check "exit 3, the stand-in's status" rc_is 3
check "says install.sh ended with exit status 3" logged "get.sh: install.sh ended with exit status 3."
check "the temporary folder is gone afterwards" tmp_empty

heading "The real GitHub: no published release yet"
printf '$ bash get.sh --dry-run   (asks https://api.github.com/repos/CodeWithJuber/sifruno/releases/latest)\n'
(cd "$T" && env SIFRUNO_GET_OS_RELEASE="$T/os/alma9" TMPDIR="$T/tmp" bash "$GET" --dry-run) >"$T/log" 2>&1
RC=$?
show <"$T/log"
echo "(exit $RC)"
check "exit 1, says there is no published release and points to the guide" bash -c '[ "$1" = 1 ] && grep -qF "Sifruno has no published release on GitHub yet." "$2" && grep -qF "docs/installation.md" "$2"' _ "$RC" "$T/log"
printf '$ bash get.sh --version v0.1.0 --dry-run\n'
(cd "$T" && env SIFRUNO_GET_OS_RELEASE="$T/os/alma9" TMPDIR="$T/tmp" bash "$GET" --version v0.1.0 --dry-run) >"$T/log" 2>&1
RC=$?
show <"$T/log"
echo "(exit $RC)"
check "a tag with no release: exit 1, HTTP 404 from GitHub's download address" bash -c '[ "$1" = 1 ] && grep -qF "There is no release tarball at https://github.com/CodeWithJuber/sifruno/releases/download/v0.1.0/sifruno-linux-amd64.tar.gz (HTTP 404)." "$2"' _ "$RC" "$T/log"
check "the temporary folder is gone afterwards" tmp_empty

heading "Functions: the tag from GitHub's answer, and the real release from build-release.sh"
printf '{\n  "url": "https://api.github.com/repos/CodeWithJuber/sifruno/releases/1",\n  "tag_name": "v0.1.0",\n  "name": "Sifruno v0.1.0"\n}\n' >"$T/pretty.json"
printf '{"url":"https://api.github.com/repos/CodeWithJuber/sifruno/releases/1","tag_name":"v0.2.0-rc.1","name":"x"}' >"$T/compact.json"
printf '{"message":"Not Found"}' >"$T/none.json"
tags="$(SIFRUNO_GET_FUNCTIONS_ONLY=1 bash -c 'source "$1"; for f in "$2" "$3" "$4"; do printf "[%s]" "$(release_tag_from_json "$f")"; done' _ "$GET" "$T/pretty.json" "$T/compact.json" "$T/none.json")"
echo "tags read: $tags"
check "tag_name read from indented and compact JSON, nothing from an answer without one" [ "$tags" = "[v0.1.0][v0.2.0-rc.1][]" ]
echo "\$ get.sh's checks on the real release (verify_tarball, check_entries, unpack, verify_tree; install.sh not run)"
SIFRUNO_GET_FUNCTIONS_ONLY=1 bash -c '
  source "$1"; settings
  WORK="$2/realcheck"; mkdir -p "$WORK"; TAR_URL="$3/$4.tar.gz"; SUM_URL="$TAR_URL.sha256"; LABEL="the release from build-release.sh"
  verify_tarball "$TAR_URL" "$SUM_URL"
  check_entries "$TAR_URL"
  unpack "$TAR_URL" "$WORK/release"
  verify_tree "$WORK/release/$4"
  echo "entries: $(wc -l <"$WORK/entries")"
' _ "$GET" "$T" "$REAL" "$NAME" >"$T/log" 2>&1
RC=$?
show <"$T/log"
check "the real release passes every check get.sh makes before install.sh" bash -c '[ "$1" = 0 ] && grep -qF "ok: all " "$2"' _ "$RC" "$T/log"

heading "Clean-up"
kill "$SERVER_PID"
wait "$SERVER_PID" 2>/dev/null
check "the HTTPS server (pid $SERVER_PID) is stopped" bash -c '! kill -0 "$1" 2>/dev/null' _ "$SERVER_PID"
# A minimal image has no ss (iproute); a connection attempt needs no tool.
check "nothing listens on port $PORT" bash -c 'if command -v ss >/dev/null 2>&1; then [ -z "$(ss -Htln "sport = :$1")" ]; else ! (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; fi' _ "$PORT"
SERVER_PID=""

printf '\n%d passed, %d failed\n' "$PASSES" "$FAILS"
[ "$FAILS" = 0 ]
