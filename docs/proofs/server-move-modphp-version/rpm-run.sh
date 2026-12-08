#!/bin/bash
# Live run of sitesource.ModPHPPackagesCommand against packages installed
# with rpm on a throwaway test machine (run as root there, never on a real
# server), then their removal. Refuses to start if any folder it makes is
# already there.
#
#   bash rpm-run.sh WORK EVIDENCE
#
# WORK holds: specs/ (rpm-specs/ of this folder), livecheck (built from
# rpm-livecheck.go.txt, copied into a main package inside the repository),
# remi-conf/etc/httpd/{conf.modules.d/20-php.conf,conf.d/php.conf} and
# remi82-conf/etc/httpd/conf.modules.d/20-php82-php.conf, taken as data
# (rpm2cpio | cpio -id, nothing run) from Remi's EL9 php 8.2.36 and
# php82-php 8.2.36 packages (rpms.remirepo.net/enterprise/9/modular and
# /safe); those files are Remi's and are not in this repository.
# EVIDENCE holds command.txt, the command exactly as server.go holds it
# (rpm-extract.go.txt, run as a main package inside the repository:
# go run ./cmd/zzextract internal/sitesource/server.go
# ModPHPPackagesCommand), and gets the command's answers. rpm-transcript.txt is this script's
# output on the batch's commit, with the two folders written WORK and
# EVIDENCE.
T=$(realpath "${1:?WORK}")
E=$(realpath "${2:?EVIDENCE}")
CMD=$(cat "$E/command.txt")
run() { echo "\$ $*"; "$@"; echo "[exit $?]"; }

echo "# $(date -u +%FT%TZ) on $(. /etc/os-release; echo "$PRETTY_NAME"), $(rpm --version), uid $(id -u)"
echo "## 1. Before: none of the folders this run makes exists, no php package is installed"
for d in /etc/httpd /usr/lib64/httpd /usr/lib/httpd /opt/remi; do
	if [ -e "$d" ] || [ -L "$d" ]; then echo "REFUSED: $d exists already"; exit 1; fi
	echo "$d: absent"
done
run rpm -q php php82-php
run ls -l /usr/lib64

echo; echo "## 2. Build the two test packages (rpmbuild, noarch, stand-in files)"
rm -rf "$T/rpmbuild"
for spec in php php82-php; do
	rpmbuild -bb --quiet --define "_topdir $T/rpmbuild" "$T/specs/$spec.spec" >/dev/null 2>"$T/rpmbuild-$spec.err" || { echo "rpmbuild $spec failed:"; cat "$T/rpmbuild-$spec.err"; exit 1; }
done
PHP_RPM=$T/rpmbuild/RPMS/noarch/php-8.2.27-1.sifrunotest.noarch.rpm
SCL_RPM=$T/rpmbuild/RPMS/noarch/php82-php-8.2.36-1.sifrunotest.noarch.rpm
run rpm -qp --qf '%{NAME} %{VERSION}-%{RELEASE}\n' "$PHP_RPM" "$SCL_RPM"
run rpm -qplv "$PHP_RPM" "$SCL_RPM"

echo; echo "## 3. Install them, add RHEL's /etc/httpd/modules link (httpd.spec: ../..%{_libdir}/httpd/modules) and a libphp7.so no package owns"
run rpm -i --nodeps "$PHP_RPM" "$SCL_RPM"
run mkdir /etc/httpd
run ln -s ../../usr/lib64/httpd/modules /etc/httpd/modules
run sh -c 'printf "stand-in, owned by no package\n" > /usr/lib64/httpd/modules/libphp7.so'
run rpm -qa
run ls -l /etc/httpd /usr/lib64/httpd/modules /opt/remi/php82/root/usr/lib64/httpd/modules

echo; echo "## 4. The command, exactly as server.go holds it (sha256 $(sha256sum < "$E/command.txt" | cut -c1-64)), run with bash -c as root"
echo "\$ bash -c \"\$(cat command.txt)\" > modphp-answer.txt 2> modphp-answer.err"
bash -c "$CMD" > "$E/modphp-answer.txt" 2> "$E/modphp-answer.err"
echo "[exit $?]"
echo "--- stdout ($(wc -c < "$E/modphp-answer.txt") bytes, bound 16384):"; cat "$E/modphp-answer.txt"
echo "--- stderr ($(wc -c < "$E/modphp-answer.err") bytes):"; cat "$E/modphp-answer.err"
echo "--- rpm -qf on each path as the folder pattern meets it, for comparison (not part of the command):"
for f in /etc/httpd/modules/libphp.so /etc/httpd/modules/libphp82.so /usr/lib64/httpd/modules/libphp82.so; do run rpm -qf --qf '%{NAME} %{VERSION}\n' -- "$f"; done

echo; echo "## 5. The same command with /usr/bin/rpm hidden (a private mount namespace binds /dev/null over it): no output, exit 0"
echo "\$ unshare -m bash -c 'mount --bind /dev/null /usr/bin/rpm && bash -c \"\$CMD\"'"
CMD="$CMD" unshare -m bash -c 'mount --bind /dev/null /usr/bin/rpm && bash -c "$CMD"' > "$E/modphp-norpm.txt" 2>&1
echo "[exit $?] output: $(wc -c < "$E/modphp-norpm.txt") bytes"; cat "$E/modphp-norpm.txt"

echo; echo "## 6. This commit's Go code reads the live answer, with the conf.modules.d and php.conf files of Remi's packages"
echo "### Remi's modular php 8.2.36: 20-php.conf loads modules/libphp.so"
run "$T/livecheck" "$E/modphp-answer.txt" "$T/remi-conf/etc/httpd/conf.modules.d/20-php.conf" "$T/remi-conf/etc/httpd/conf.d/php.conf"
echo "### Remi's php82 collection: 20-php82-php.conf loads modules/libphp82.so, a link into /opt/remi/php82"
run "$T/livecheck" "$E/modphp-answer.txt" "$T/remi82-conf/etc/httpd/conf.modules.d/20-php82-php.conf" "$T/remi-conf/etc/httpd/conf.d/php.conf"

echo; echo "## 7. Clean up: remove the packages, the hand-made file, the link and the folders this run made (rmdir: empty folders only)"
run rpm -e php php82-php
run rm -- /usr/lib64/httpd/modules/libphp7.so
run rm -- /etc/httpd/modules
run rmdir /etc/httpd
run rmdir /usr/lib64/httpd/modules /usr/lib64/httpd
run rmdir /opt/remi/php82/root/usr/lib64/httpd/modules /opt/remi/php82/root/usr/lib64/httpd /opt/remi/php82/root/usr/lib64 /opt/remi/php82/root/usr /opt/remi/php82/root /opt/remi/php82 /opt/remi

echo; echo "## 8. After: all gone"
for d in /etc/httpd /usr/lib64/httpd /usr/lib/httpd /opt/remi; do
	if [ -e "$d" ] || [ -L "$d" ]; then echo "STILL THERE: $d"; else echo "$d: absent"; fi
done
run rpm -q php php82-php
echo "\$ rpm -qa | wc -l"; rpm -qa | wc -l
run ls -l /usr/lib64
echo "\$ bash -c \"\$(cat command.txt)\"   # on this server without the folders"
bash -c "$CMD" > "$E/modphp-after.txt" 2>&1
echo "[exit $?] output: $(wc -c < "$E/modphp-after.txt") bytes"
