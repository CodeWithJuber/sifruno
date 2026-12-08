#!/usr/bin/env bash
# Proof that a moved Apache site gets the chain its main server sets, on a
# real Apache 2.4 (/usr/sbin/apache2, as on Debian and Ubuntu): run from the
# repository's root. The test (mainchain_test.go.txt) makes a test root
# and intermediate, starts Apache on a loopback port in a folder of its
# own with the chain named only at the main server's level, reads what
# Apache sends over TLS, then runs the broker's listing and certificate
# step on Apache's own answers. Nothing outside the test's folder changes.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../.." && pwd)
cleanup() { rm -f "$repo/internal/hostaccounts/proof_mainchain_test.go"; }
trap cleanup EXIT
echo "# $(date -u +%Y-%m-%dT%H:%M:%SZ), $(/usr/sbin/apache2 -v | sed -n 's/^Server version: //p'), $(openssl version | cut -d' ' -f1-2), $(. /etc/os-release && echo "$PRETTY_NAME")"
cp "$here/mainchain_test.go.txt" "$repo/internal/hostaccounts/proof_mainchain_test.go"
cd "$repo"
umask 022
GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test ./internal/hostaccounts -run '^TestProofMainServerChainOnApache$' -count=1 -v 2>&1 \
  | grep -v -e '^=== RUN' -e '^ok ' -e '^PASS$' | sed -E -e 's/^    proof_mainchain_test.go:[0-9]+: //' -e 's/^        //'
echo "== apache2 processes left from the proof's folders: $(pgrep -fc 'apache2 -f /tmp/TestProofMainServerChainOnApache' || true)"
