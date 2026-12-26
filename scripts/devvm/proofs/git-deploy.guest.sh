#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh git-deploy copies it in): a Git
# server of its own on 127.0.0.1:2222, as a Git host is one for a website,
# and what the proof looks at on the server.
#   git-deploy.guest.sh start                  install git and the file helper, make the
#                                              repository, serve it over SSH
#   git-deploy.guest.sh commit SUBJECT NAME TEXT [NAME TEXT]...
#                                              one commit; -NAME removes NAME
#   git-deploy.guest.sh key KEY                let this public key read the repository
#   git-deploy.guest.sh new-host-key           the Git server shows another host key
#   git-deploy.guest.sh page DOMAIN PATH       the status and the page a website serves
#   git-deploy.guest.sh watch UID              say ready, wait for the website's git
#                                              process and say who runs it, and where
#   git-deploy.guest.sh look UID               what a deploy keeps in the website's home
#   git-deploy.guest.sh gone UID               whether that is gone
#   git-deploy.guest.sh stop                   end the Git server and remove its user
# The address is ssh://sifproofgit@127.0.0.1:2222/srv/sifproof-git/site.git.
set -uo pipefail

GIT_USER=sifproofgit
ROOT=/srv/sifproof-git
HELPER=/usr/local/lib/sifruno/bin/sifruno-files

as_git() { runuser -u "$GIT_USER" -- "$@"; }
stop_sshd() {
  [ ! -s "$ROOT/sshd.pid" ] || kill "$(cat "$ROOT/sshd.pid")" 2>/dev/null
  for _ in $(seq 1 20); do ss -Hltn 'sport = :2222' | grep -q . || return 0; sleep 0.5; done
  echo "FAIL  the Git server's port is free"
  return 1
}
start_sshd() {
  setsid nohup /usr/sbin/sshd -D -f "$ROOT/sshd_config" -E "$ROOT/sshd.log" >/dev/null 2>&1 < /dev/null &
  for _ in $(seq 1 30); do ss -Hltn 'sport = :2222' | grep -q . && return 0; sleep 0.5; done
  tail -5 "$ROOT/sshd.log"
  echo "FAIL  the Git server listens on 127.0.0.1:2222"
  return 1
}
home_of() { getent passwd "$1" | cut -d: -f6; }

case "${1:-}" in
  start)
    install -d -o root -g root -m 0755 /usr/local/lib/sifruno /usr/local/lib/sifruno/bin
    install -o root -g root -m 0755 /opt/sifruno-proof/sifruno-files "$HELPER"
    restorecon "$HELPER" 2>/dev/null
    # The package the installer adds.
    rpm -q git-core >/dev/null 2>&1 || dnf -y -q install git-core >/dev/null 2>&1
    if ! rpm -q git-core openssh-clients; then echo "FAIL  git and ssh are installed"; exit 1; fi
    "$0" stop
    useradd --home-dir "$ROOT" --create-home --shell /usr/bin/git-shell "$GIT_USER"
    # No password, but not locked: sshd without PAM refuses a locked login.
    usermod -p '*' "$GIT_USER"
    chmod 0755 "$ROOT"
    as_git git init -q --bare -b main "$ROOT/site.git"
    as_git git init -q -b main "$ROOT/work"
    as_git git -C "$ROOT/work" remote add origin "$ROOT/site.git"
    : > "$ROOT/keys"
    ssh-keygen -q -t ed25519 -N '' -f "$ROOT/host"
    cat > "$ROOT/sshd_config" <<SSHD
ListenAddress 127.0.0.1:2222
HostKey $ROOT/host
PidFile $ROOT/sshd.pid
AuthorizedKeysFile $ROOT/keys
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
AllowUsers $GIT_USER
SSHD
    start_sshd || exit 1
    echo "PASS  a Git server of its own answers on 127.0.0.1:2222, $(ssh -V 2>&1 | cut -d, -f1), $(git --version)"
    ;;
  commit)
    subject="$2"
    shift 2
    cd "$ROOT/work" || exit 1
    while [ $# -ge 2 ]; do
      case "$1" in
        -*) as_git git rm -q -- "${1#-}" ;;
        *)
          as_git mkdir -p -- "$(dirname "$1")"
          printf '%s' "$2" | as_git tee -- "$1" >/dev/null
          as_git git add -- "$1"
          ;;
      esac
      shift 2
    done
    as_git git -c user.name='Proof Author' -c user.email=proof@example.test commit -q -m "$subject"
    as_git git push -q origin main
    as_git git rev-parse HEAD
    ;;
  key)
    [[ "$2" == ssh-ed25519\ * ]] || exit 2
    printf 'restrict %s\n' "$2" > "$ROOT/keys"
    ;;
  new-host-key)
    stop_sshd || exit 1
    rm -f -- "$ROOT/host" "$ROOT/host.pub"
    ssh-keygen -q -t ed25519 -N '' -f "$ROOT/host"
    start_sshd
    ;;
  page) curl -s --max-time 60 -w '\nstatus %{http_code}\n' -H "Host: $2" "http://127.0.0.1/$3" ;;
  watch)
    echo ready
    for _ in $(seq 1 1200); do
      pid="$(pgrep -u "$2" -x git | head -n 1)"
      if [ -n "$pid" ]; then
        where="$(cut -d: -f3- "/proc/$pid/cgroup" 2>/dev/null)"
        rights="$(awk '/^(NoNewPrivs|CapEff):/{printf "%s %s ", $1, $2}' "/proc/$pid/status" 2>/dev/null)"
        if [ -n "$where" ] && [ -n "$rights" ]; then echo "git runs as uid $2 in $where ${rights% }"; exit 0; fi
      fi
      sleep 0.05
    done
    echo "no git process was seen"
    ;;
  look)
    home="$(home_of "$2")"
    find "$home/.sifruno-git" -maxdepth 1 -printf '%P %U %m\n' | sort
    echo "inside public_html: $(find "$home/public_html" -name '.git*' | wc -l) of Git's own files"
    echo "not the website's: $(find "$home/public_html" ! -uid "$2" | wc -l)"
    echo "left running: $(pgrep -u "$2" -x 'git|ssh|sifruno-files' | wc -l)"
    ;;
  gone) [ ! -e "$(home_of "$2")/.sifruno-git" ] && echo gone ;;
  stop)
    [ ! -d "$ROOT" ] || stop_sshd
    if id "$GIT_USER" >/dev/null 2>&1; then
      pkill -u "$GIT_USER" 2>/dev/null
      userdel "$GIT_USER"
    fi
    rm -rf -- "$ROOT"
    ;;
  *)
    echo "usage: git-deploy.guest.sh start | commit SUBJECT NAME TEXT... | key KEY | new-host-key | page DOMAIN PATH | watch UID | look UID | gone UID | stop" >&2
    exit 2
    ;;
esac
