#!/usr/bin/env bash
# Lab: does OpenLiteSpeed's ModSecurity module with the OWASP Core Rule Set
# inspect request bodies, and do the directives olsweb renders (waf.go) do
# what they say? Run as root on a throwaway Linux machine or container (it
# was run on Ubuntu 24.04) with curl, bsdtar, python3 and util-linux's
# unshare, from the repository root:
#   bash docs/proofs/security-waf-lab/run.sh /path/to/empty/work/dir
# It downloads the official AlmaLinux 9 packages openlitespeed 1.9.6-2 and
# ols-modsecurity 1.9.6-1 from LiteSpeed's repository and CRS 4.32.0 and
# the WordPress exclusion plugin 1.2.0 from GitHub (about 23 MB), checks
# their SHA-256, unpacks them in the work folder, and runs OpenLiteSpeed on
# 127.0.0.1:18080 in its own mount and PID namespaces: /usr/local,
# /etc/sifruno, /var/log/sifruno-waf, /tmp/lshttpd and /dev/shm are empty
# tmpfs there, so nothing outside the work folder changes. A small Python
# program on 127.0.0.1:18081 stands in for the application. limits.sh then
# measures the audit log's size per request and large bodies (about 100 MB
# of bodies in a tmpfs).
set -euo pipefail
work=$(realpath -m "${1:?a work folder}")
repo=$PWD
[ -f "$repo/scripts/install/waf/sifruno-waf.conf" ] || { echo "run this from the repository root" >&2; exit 1; }
mkdir -p "$work/dl" "$work/pkg" "$work/out"
get() { # get URL FILE SHA256
  [ -f "$work/dl/$2" ] || curl -fsSL -o "$work/dl/$2" "$1"
  echo "$3  $work/dl/$2" | sha256sum --check --strict --quiet
}
get http://rpms.litespeedtech.com/centos/9/update/x86_64/RPMS/openlitespeed-1.9.6-2.el9.x86_64.rpm openlitespeed.rpm 9801eb6052f36bf2eb5e57bd329c0c023cd6444e4382dd5d7e36d745da4dac28
get http://rpms.litespeedtech.com/centos/9/x86_64/RPMS/ols-modsecurity-1.9.6-1.el9.x86_64.rpm ols-modsecurity.rpm 6768dc66dacfdd1e47197e246bcbe764857d405c6728046c79fdc76330278644
get https://github.com/coreruleset/coreruleset/releases/download/v4.32.0/coreruleset-4.32.0-minimal.tar.gz crs.tar.gz becbc0aee4c02ef34916127292805b6cc0fcb3f6335dbf1cfa82dbf8e0576f9c
get https://github.com/coreruleset/wordpress-rule-exclusions-plugin/archive/refs/tags/v1.2.0.tar.gz wp.tar.gz 8a1fc80dcf6030b13f856dcaa72dcac898b4375fe5a41689ed96d6e895929439
for f in openlitespeed ols-modsecurity; do bsdtar -xf "$work/dl/$f.rpm" -C "$work/pkg"; done
mkdir -p "$work/waf"
bsdtar -xf "$work/dl/crs.tar.gz" -C "$work/waf"
bsdtar -xf "$work/dl/wp.tar.gz" -C "$work/waf"
cp "$work/waf/coreruleset-4.32.0/crs-setup.conf.example" "$work/waf/coreruleset-4.32.0/crs-setup.conf"
cp "$repo/scripts/install/waf/sifruno-waf.conf" "$work/waf/"
for mode in block detect; do
  unshare -m -p -f --mount-proc bash "$repo/docs/proofs/security-waf-lab/lab.sh" "$work" "$mode" </dev/null
done
# The mode switch at a graceful restart.
unshare -m -p -f --mount-proc bash "$repo/docs/proofs/security-waf-lab/lab.sh" "$work" switch </dev/null
# What one request writes, large and broken bodies, and what a record keeps.
unshare -m -p -f --mount-proc bash "$repo/docs/proofs/security-waf-lab/limits.sh" "$work" </dev/null
