#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh translations copies it in), after
# customer-login.guest.sh start. Looks at the translation catalogs from
# outside the browser, as a visitor who has not signed in.
#   translations.guest.sh check PORT
set -uo pipefail
fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }

case "${1:-}" in
  check)
    base="http://127.0.0.1:${2:?usage: translations.guest.sh check PORT}"
    page="$(curl -fs "$base/")"
    script="$(printf '%s' "$page" | grep -o '/assets/index-[A-Za-z0-9_-]*\.js' | head -1)"
    main="$(curl -fs "$base$script")"
    # Each language is its own file, fetched only when chosen.
    for code in ur-Latn hi ar; do
      name="$(printf '%s' "$main" | grep -o "$code-[A-Za-z0-9_-]*\.js" | head -1)"
      if [ -n "$name" ] && curl -fs "$base/assets/$name" | grep -q 'Websites'; then
        pass "the $code catalog is a file of its own"
      else
        fail "the $code catalog is a file of its own"
      fi
    done
    if printf '%s' "$main" | grep -q 'वेबसाइट और ग्राहक'; then fail "the Hindi words are not in the first script"; else pass "the Hindi words are not in the first script"; fi
    if printf '%s' "$main" | grep -q 'المواقع والعملاء'; then fail "the Arabic words are not in the first script"; else pass "the Arabic words are not in the first script"; fi
    # A visitor who has not signed in gets no list, whatever the language.
    status="$(curl -s -o /dev/null -w '%{http_code}' -H 'Accept-Language: hi' "$base/api/v1/websites/sites")"
    if [ "$status" = 401 ]; then pass "a visitor is refused the websites (401)"; else fail "a visitor is refused the websites (got $status)"; fi
    exit "$fails"
    ;;
  *)
    echo "usage: translations.guest.sh check PORT" >&2
    exit 2
    ;;
esac
