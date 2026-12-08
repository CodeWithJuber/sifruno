#!/usr/bin/env bash
# Proof that a virtual host with SSLEngine on and no certificate gets the
# main server's, and that relative certificate, key, chain and CA paths are
# read below the last ServerRoot, on a real Apache 2.4 (/usr/sbin/apache2,
# as on Debian and Ubuntu). Run from the repository's root, or give it as
# the first argument. The test (maincert_test.go.txt) makes a test root
# and intermediate per case, starts Apache from a configuration of its own
# on a free loopback port in a folder of its own, reads what Apache sends
# over TLS, stops it and checks its processes are gone, then reads the same
# files the way the move does (sitesource.ParseApacheMain, Inherit).
# Nothing outside the test's folders changes.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "${1:-.}" && pwd)
cleanup() { rm -f "$repo/internal/sitesource/proof_maincert_test.go"; }
trap cleanup EXIT
echo "# $(date -u +%Y-%m-%dT%H:%M:%SZ), $(/usr/sbin/apache2 -v | sed -n 's/^Server version: //p'), $(openssl version | cut -d' ' -f1-2), $(. /etc/os-release && echo "$PRETTY_NAME"), commit $(git -C "$repo" rev-parse --short HEAD)"
cp "$here/maincert_test.go.txt" "$repo/internal/sitesource/proof_maincert_test.go"
cd "$repo"
umask 022
GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test ./internal/sitesource -run '^TestProofMainCertificateOnApache$' -count=1 -v 2>&1 \
  | grep -v -e '^=== RUN' -e '^ok ' -e '^PASS$' | sed -E -e 's/^ +proof_maincert_test.go:[0-9]+: //'
echo "# after the run: apache2 processes started from this proof's folders: $(pgrep -f 'TestProofMainCertificateOnApache' | wc -l)"
