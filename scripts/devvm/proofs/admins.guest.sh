#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh admins copies it in).
#   admins.guest.sh start DIR PORT HTTPS_PORT   start the panel
#   admins.guest.sh reset DIR PORT NAME         panelctl admin reset, as root
#   admins.guest.sh check DIR PORT HTTPS_PORT   check what is stored, then start again
#   admins.guest.sh stop DIR                    end this run's panel
# The panel runs as sifpanel with throwaway state in DIR, on loopback only.
# Its certificate for panel.sifruno.test comes from a throwaway authority that
# only this process trusts, so it offers passkeys as with a public one.
set -uo pipefail

fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
run_panel() { # run_panel DIR PORT HTTPS_PORT
  runuser -u sifpanel -- sh -c "cd '$1' || exit 1; SSL_CERT_FILE='$1/ca.crt' nohup ./sifruno --listen 127.0.0.1:$2 --sites-listen '' --state ./state --ui ./dist \
    --https-listen 127.0.0.1:$3 --panel-host panel.sifruno.test --tls-cert ./panel.crt --tls-key ./panel.key >> panel.log 2>&1 & echo \$! > '$1/panel.pid'"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$2/" && return 0; sleep 1; done
  return 1
}
stop_panel() { # stop_panel DIR: this run's panel only, and wait for its end
  pkill -F "$1/panel.pid" -x sifruno || return 1
  for _ in $(seq 1 30); do pgrep -F "$1/panel.pid" -x sifruno >/dev/null || return 0; sleep 1; done
  return 1
}

case "${1:-}" in
  start)
    dir="$2"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno panelctl && chmod 0600 panel.key
    restorecon -R "$dir" 2>/dev/null
    check "the panel answers as sifpanel" run_panel "$dir" "$3" "$4"
    check "it runs as sifpanel" bash -c "[ \"\$(ps -o user= -p \$(cat '$dir/panel.pid'))\" = sifpanel ]"
    check "it offers passkeys at its name" bash -c "curl -fs --cacert '$dir/ca.crt' --resolve 'panel.sifruno.test:$4:127.0.0.1' 'https://panel.sifruno.test:$4/api/v1/session/passkey-login' | grep -q '\"available\":true'"
    exit "$fails"
    ;;
  reset)
    # The answer holds a setup link: it goes to the browser script, which hides it.
    exec "$2/panelctl" --panel-url "http://127.0.0.1:$3" --state "$2/state" admin reset --username "$4"
    ;;
  check)
    dir="$2"
    file="$dir/state/operator/admins.json"
    check "admins.json is the panel's and private (0600)" test "$(stat -c '%U %a' "$file" 2>/dev/null)" = "sifpanel 600"
    check "it keeps hashes, never a password or a setup link" bash -c "grep -q '\"algorithm\": \"argon2id\"' '$file' && ! grep -q 'setup#' '$file'"
    check "no other file of the state holds a setup link" bash -c "! grep -rqa 'setup#' '$dir/state'"
    check "the panel's log holds no setup link" bash -c "! grep -q 'setup#' '$dir/panel.log'"
    admins() { grep -c '"username"' "$file"; }
    before="$(admins)"
    check "the panel stops" stop_panel "$dir"
    check "it starts again with several admins, one of them waiting" run_panel "$dir" "$3" "$4"
    check "all $before are still there" test "$(admins)" = "$before"
    check "SELinux denied the panel nothing" bash -c '! ausearch -m avc -ts recent 2>/dev/null | grep -q "comm=\"\(sifruno\|panelctl\)\""'
    exit "$fails"
    ;;
  stop)
    stop_panel "$2"
    ;;
  *)
    echo "usage: admins.guest.sh start DIR PORT HTTPS_PORT | reset DIR PORT NAME | check DIR PORT HTTPS_PORT | stop DIR" >&2
    exit 2
    ;;
esac
