#!/usr/bin/env bash
# Builds the release that scripts/install/install.sh installs on a fresh
# AlmaLinux 9 server:
#
#   artifacts/release/sifruno-linux-amd64.tar.gz
#   artifacts/release/sifruno-linux-amd64.tar.gz.sha256
#
# The tarball unpacks to sifruno-linux-amd64/ with bin/ (sifruno, hostbroker,
# hostsetup, panelctl, sifruno-files, sifruno-mailcopy, sifruno-rollback,
# sifruno-uninstall and sifruno-update with the get.sh it runs), ui/ (the built panel), phpmyadmin/
# (phpMyAdmin's configuration and sign-in script), email/ (the mail
# server's setup and its nightly copies), webmail/ (Roundcube's configuration
# and Sifruno's files beside it; the installer downloads Roundcube itself),
# waf/ (the firewall's base file; install.sh --waf downloads the rule set),
# install.sh, the licences (LICENSE, NOTICE, LICENSING.md, LICENSES/ and
# third-party/) and a SHA256SUMS of those files. Set SIFRUNO_RELEASE_OUT to
# write somewhere else.
#
# The programs say which Sifruno they are (sifruno --version, the panel's
# Updates page). A release is built from its tag: SIFRUNO_RELEASE_TAG=v1.2.3,
# or a clean checkout whose HEAD carries a vMAJOR.MINOR.PATCH tag. Any other
# build is a development build and says "dev (<commit>)". SIFRUNO_RELEASE_TAG
# is taken as given, also in a checkout with changes the tag's commit does
# not hold, so set it only when building that tag's commit.
set -euo pipefail
umask 022

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
OUT="${SIFRUNO_RELEASE_OUT:-$REPO/artifacts/release}"
NAME=sifruno-linux-amd64

die() {
  echo "build-release.sh: $*" >&2
  exit 1
}

for tool in go node npm tar sha256sum; do
  command -v "$tool" >/dev/null 2>&1 || die "missing program: $tool"
done
if [ ! -d "$REPO/node_modules" ] || [ ! -d "$REPO/web/node_modules" ]; then
  die "the npm packages are not installed. Run these in $REPO first:
  npm ci --ignore-scripts --no-audit --no-fund
  npm --prefix web ci --ignore-scripts --no-audit --no-fund"
fi

# The release tag must be vMAJOR.MINOR.PATCH: the panel compares it with
# GitHub's latest release, and the broker's update operation accepts no
# other form.
release_tag='^v[0-9]{1,4}[.][0-9]{1,4}[.][0-9]{1,4}$'
tag="${SIFRUNO_RELEASE_TAG:-}"
if [ -n "$tag" ]; then
  [[ "$tag" =~ $release_tag ]] || die "SIFRUNO_RELEASE_TAG must look like v1.2.3, not: $tag"
elif git -C "$REPO" rev-parse --git-dir >/dev/null 2>&1 &&
  [ -z "$(git -C "$REPO" status --porcelain --untracked-files=no 2>/dev/null)" ]; then
  for candidate in $(git -C "$REPO" tag --points-at HEAD 2>/dev/null); do
    if [[ "$candidate" =~ $release_tag ]]; then
      tag="$candidate"
      break
    fi
  done
fi
if [ -n "$tag" ]; then
  stamp="-X sifruno/internal/version.Tag=$tag"
  echo "Version: $tag"
elif commit="$(git -C "$REPO" rev-parse --short=7 HEAD 2>/dev/null)"; then
  if [ -n "$(git -C "$REPO" status --porcelain --untracked-files=no 2>/dev/null)" ]; then
    commit="$commit-dirty"
  fi
  stamp="-X sifruno/internal/version.Commit=$commit"
  echo "Version: dev ($commit), a development build: no release tag"
else
  stamp=""
  echo "Version: unknown (not a Git checkout and no SIFRUNO_RELEASE_TAG)"
fi

stage="$(mktemp -d)"
trap 'rm -rf -- "$stage"' EXIT
root="$stage/$NAME"
mkdir -p "$root/bin"

echo "Building the programs (linux/amd64, CGO off, -trimpath)"
# sifruno-files is the file manager's helper, which the broker runs as a
# site's user (internal/sitefiles), and sifruno-mailcopy the program that adds
# old mail to a mailbox that was moved here (internal/mailcopy).
programs=(sifruno hostbroker hostsetup panelctl sifruno-files sifruno-mailcopy)
for program in "${programs[@]}"; do
  (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
    go build -mod=readonly -trimpath -buildvcs=false -ldflags "$stamp" -o "$root/bin/$program" "./cmd/$program")
done

echo "Building the panel UI"
(cd "$REPO" && npm run --silent panel:build)
[ -f "$REPO/web/dist/index.html" ] || die "npm run panel:build left no web/dist/index.html"
cp -R -- "$REPO/web/dist" "$root/ui"
cp -- "$HERE/install.sh" "$root/install.sh"
# Install the updater, the rollback and uninstall commands and the one-line
# installer together.
cp -- "$HERE/sifruno-update" "$HERE/sifruno-rollback" "$HERE/sifruno-uninstall" "$HERE/get.sh" "$HERE/nameserver.sh" "$root/bin/"
# phpMyAdmin's configuration and Sifruno's sign-in script for it; the
# installer downloads phpMyAdmin itself and checks it against its pin.
mkdir -p "$root/phpmyadmin"
cp -- "$HERE/phpmyadmin/config.inc.php" "$HERE/phpmyadmin/sifruno-signon.php" "$root/phpmyadmin/"
# What install.sh --email runs to set Stalwart up, and the program it
# installs for the mail's nightly copies; it downloads Stalwart itself.
mkdir -p "$root/email"
cp -- "$HERE/email/stalwart-setup.py" "$HERE/email/stalwart-backups" "$root/email/"
mkdir -p "$root/webmail"
cp -R -- "$HERE/webmail/." "$root/webmail/"
# What install.sh --waf puts beside the rule set it downloads.
mkdir -p "$root/waf"
cp -- "$HERE/waf/sifruno-waf.conf" "$root/waf/"
echo "Copying the licences"
node "$HERE/release-licenses.mjs" "$root" "${programs[@]}"

# Fixed modes, whatever the build machine's umask or checkout made them.
chmod -R u=rwX,go=rX "$root"
chmod 0755 "$root/install.sh" "$root"/bin/*
find "$root/ui" "$root/phpmyadmin" "$root/email" "$root/webmail" "$root/waf" "$root/LICENSE" "$root/NOTICE" "$root/LICENSING.md" "$root/LICENSES" "$root/third-party" -type f -exec chmod 0644 {} +

(cd "$root" && find bin ui phpmyadmin email webmail waf install.sh LICENSE NOTICE LICENSING.md LICENSES third-party -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum > SHA256SUMS)

mkdir -p "$OUT"
# Root owns every file in the archive, so unpacking as root on the server
# does not hand them to whatever user ID built the release.
tar -C "$stage" --sort=name --owner=0 --group=0 --numeric-owner -czf "$OUT/$NAME.tar.gz" "$NAME"
(cd "$OUT" && sha256sum "$NAME.tar.gz" > "$NAME.tar.gz.sha256")

echo "Built from $(cd "$REPO" && git rev-parse --short HEAD 2>/dev/null || echo 'an unversioned tree')"
echo "Release: $OUT/$NAME.tar.gz"
echo "SHA-256: $(cut -d' ' -f1 "$OUT/$NAME.tar.gz.sha256")  (also in $NAME.tar.gz.sha256)"
