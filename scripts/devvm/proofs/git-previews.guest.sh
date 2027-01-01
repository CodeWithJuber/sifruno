#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh git-previews copies it in, beside
# git-deploy.guest.sh, whose Git server it uses): pull requests as a Git host
# keeps them, and what the proof looks at on the server.
#   git-previews.guest.sh start | commit … | key KEY | stop
#                                   as in git-deploy.guest.sh
#   git-previews.guest.sh branch NAME SUBJECT FILE TEXT
#                                   one commit on a branch, which begins at main
#   git-previews.guest.sh pull NUMBER NAME
#                                   the branch's pull request, as GitHub keeps it
#   git-previews.guest.sh fork NUMBER FILE TEXT
#                                   a pull request from a fork: a commit that no
#                                   branch of the repository has
#   git-previews.guest.sh drop NAME delete a branch; its pull request's ref stays
#   git-previews.guest.sh page HOST PATH
#                                   the status and the page; a line "user:password"
#                                   on standard input is sent with it
#   git-previews.guest.sh accounts  the accounts previews have
#   git-previews.guest.sh apart TEXT UID
#                                   what the user of the preview whose page holds
#                                   the text can read of the website
#   git-previews.guest.sh rollback DIR
#                                   what sifruno-rollback's own check says of
#                                   going back to the older helper, and to this
#                                   one, with a copy of the records as they are;
#                                   DIR is the panel's folder
#   git-previews.guest.sh has TEXT  whether a file of a preview holds the text
set -uo pipefail

HERE="$(dirname "$(readlink -f "$0")")"
GIT_USER=sifproofgit
ROOT=/srv/sifproof-git

as_git() { runuser -u "$GIT_USER" -- "$@"; }
in_work() { as_git git -C "$ROOT/work" -c user.name='Proof Author' -c user.email=proof@example.test "$@"; }
previews() { getent passwd | grep -E '^pv[0-9a-f]{8}:'; }
add() {
  printf '%s' "$2" | as_git tee -- "$ROOT/work/$1" >/dev/null
  in_work add -- "$1"
}

case "${1:-}" in
  start | commit | key | stop) exec "$HERE/git-deploy.guest.sh" "$@" ;;
  branch)
    in_work checkout -q "$2" 2>/dev/null || in_work checkout -q -b "$2" main
    add "$4" "$5"
    in_work commit -q -m "$3"
    in_work push -q origin "$2"
    in_work rev-parse HEAD
    in_work checkout -q main
    ;;
  pull) as_git git -C "$ROOT/site.git" update-ref "refs/pull/$2/head" "refs/heads/$3" ;;
  fork)
    in_work checkout -q --detach main
    add "$3" "$4"
    in_work commit -q -m "From a fork"
    in_work push -q origin "HEAD:refs/pull/$2/head"
    in_work rev-parse HEAD
    in_work checkout -q main
    ;;
  drop) in_work push -q origin --delete "$2" ;;
  page)
    login=""
    [ -t 0 ] || IFS= read -r -t 5 login
    { [ -z "$login" ] || printf 'user = "%s"\n' "$login"; } |
      curl -s --max-time 60 -K - -w '\nstatus %{http_code}\n' -H "Host: $2" "http://127.0.0.1/$3"
    ;;
  accounts) echo "previews: $(previews | wc -l)" ;;
  apart)
    user="$(previews | cut -d: -f1 | while read -r name; do
      home="$(getent passwd "$name" | cut -d: -f6)"
      if grep -qs -- "$2" "$home/public_html/index.php"; then echo "$name"; fi
    done | head -n 1)"
    [ -n "$user" ] || { echo "no preview has that page"; exit 0; }
    own="$(getent passwd "$user" | cut -d: -f6)" site="$(getent passwd "$3" | cut -d: -f6)"
    reads() { if runuser -u "$user" -- cat -- "$1" >/dev/null 2>&1; then echo yes; else echo no; fi; }
    echo "reads its own page: $(reads "$own/public_html/index.php")"
    # The file is there for root, so "no" is the permission's word.
    [ -f "$site/public_html/index.php" ] && echo "reads the website's page: $(reads "$site/public_html/index.php")"
    [ -f "$site/.sifruno-git/key" ] && echo "reads the website's key: $(reads "$site/.sifruno-git/key")"
    echo "has a Git folder: $([ -e "$own/.sifruno-git" ] && echo yes || echo no)"
    echo "packed branch left behind: $(find "$site/.sifruno-git" "$own" -maxdepth 2 -name '*.zip' | wc -l)"
    ;;
  rollback)
    [ -x "$HERE/hostbroker-old" ] || { echo "older helper: not given"; exit 0; }
    # shellcheck source=/dev/null
    . "$HERE/sifruno-rollback"
    [ -e "$RB_STORE" ] || install -d -m 0700 "$RB_STORE"
    # Names that sifruno-rollback does not list. The copy holds secrets, as its
    # own copies do, and goes on every way out.
    rb_name="proof-$$"
    selected="$(mktemp -d)"
    trap 'rm -rf -- "${RB_STORE:?}/$rb_name" "$selected"' EXIT
    mkdir "$selected/bin"
    for which in older this; do
      if [ "$which" = older ]; then cp "$HERE/hostbroker-old" "$selected/bin/hostbroker"; else cp "$HERE/hostbroker" "$selected/bin/hostbroker"; fi
      rm -rf -- "${RB_STORE:?}/$rb_name"
      install -d -m 0700 "$RB_STORE/$rb_name"
      cp -a /var/lib/sifruno-broker "$RB_STORE/$rb_name/sifruno-broker"
      cp -a "$2/state" "$RB_STORE/$rb_name/state"
      if said="$( (rb_readable) 2>&1)"; then echo "$which helper: accepted"; else echo "$which helper: refused"; fi
      [ -z "$said" ] || printf '%s\n' "$said"
    done
    ;;
  has)
    found=no
    for home in $(previews | cut -d: -f6); do
      if grep -rqs -- "$2" "$home"; then found=yes; fi
    done
    echo "$found"
    ;;
  *)
    echo "usage: git-previews.guest.sh start | commit … | key KEY | stop | branch NAME SUBJECT FILE TEXT | pull NUMBER NAME | fork NUMBER FILE TEXT | drop NAME | page HOST PATH | accounts | apart TEXT UID | rollback DIR | has TEXT" >&2
    exit 2
    ;;
esac
