#!/usr/bin/env bash
# Runs the scratch hostaccounts check (inherit_hostaccounts_test.go.txt)
# in the worktree given, then removes it again.
set -u
wt=${1:?worktree}
here=$(cd "$(dirname "$0")" && pwd)
dst="$wt/internal/hostaccounts/proof_inherit_test.go"
trap 'rm -f "$dst"' EXIT
umask 022
cp "$here/inherit_hostaccounts_test.go.txt" "$dst"
cd "$wt"
echo "date: $(date -u +%FT%TZ)"
echo "commit: $(git rev-parse --short HEAD) ($(git status --short | grep -v proof_inherit_test.go | wc -l) other changed files)"
GOTOOLCHAIN=go1.27.1 go test -count=1 -run '^TestProof' -v ./internal/hostaccounts
code=$?
rm -f "$dst"
echo "exit: $code"
echo "left in repo: $(git status --short --untracked-files=all | grep -c proof_inherit_test.go)"
exit $code
