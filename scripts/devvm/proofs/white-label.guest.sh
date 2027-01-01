#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh white-label copies it in), after
# customer-login.guest.sh start and while the browser's part has left a brand
# of the server and one of the reseller. Looks at what the panel kept.
#   white-label.guest.sh check DIR
set -uo pipefail
fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() { local name="$1"; shift; if "$@"; then pass "$name"; else fail "$name"; fi; }

case "${1:-}" in
  check)
    brand="${2:?usage: white-label.guest.sh check DIR}/state/brand"
    check "the brand folder is the panel's and private (0700)" test "$(stat -c '%U %a' "$brand" 2>/dev/null)" = "sifpanel 700"
    for file in server.json reseller; do
      path="$(find "$brand" -maxdepth 1 -type f -name "$file*" | head -1)"
      check "$file is the panel's and private (0600)" test "$(stat -c '%U %a' "$path" 2>/dev/null)" = "sifpanel 600"
    done
    # The logo was chosen as a WebP and named as one; what is kept is a PNG
    # the panel drew again, as base64 in the record.
    check "the kept logo is a PNG" grep -q '"logo": *"iVBORw0KGgo' "$brand/server.json"
    check "no record holds an SVG" bash -c "! grep -rqi 'PHN2Zy\|<svg' '$brand'"
    exit "$fails"
    ;;
  *)
    echo "usage: white-label.guest.sh check DIR" >&2
    exit 2
    ;;
esac
