#!/bin/bash
# b10 u01's ModPHPPackagesCommand (72e39ba), exactly as its server.go holds it, on AlmaLinux 9 as root
# with Remi's real php 8.2.36 and php82-php 8.2.36, then with a copy of libphp.so no package owns.
E=/root/alma-evidence
run() { echo "\$ $*"; "$@"; echo "[exit $?]"; }
echo "# $(date -u +%FT%TZ) on $(. /etc/os-release; echo "$PRETTY_NAME"), $(rpm --version), $(grep --version | head -n 1), uid $(id -u)"
echo "# command sha256 $(sha256sum < $E/command-u01.txt | cut -c1-64)"
echo; echo "## 1. The real packages only"
run sh -c 'ls -l /etc/httpd/modules/libphp* /usr/lib64/httpd/modules/libphp* /usr/lib/apache2/modules 2>&1'
echo '$ bash -c "$(cat command-u01.txt)"'
bash -c "$(cat $E/command-u01.txt)" > $E/u01-answer-real.txt 2>$E/u01-answer-real.err; echo "[exit $?]"
cat $E/u01-answer-real.txt; echo "--- stderr: $(wc -c < $E/u01-answer-real.err) bytes"
echo; echo "## 2. Plus a copy of libphp.so that no package owns (/usr/lib64/httpd/modules/libphpcustom.so)"
[ -e /usr/lib64/httpd/modules/libphpcustom.so ] && { echo "REFUSED: exists"; exit 1; }
run cp /usr/lib64/httpd/modules/libphp.so /usr/lib64/httpd/modules/libphpcustom.so
bash -c "$(cat $E/command-u01.txt)" > $E/u01-answer-custom.txt 2>$E/u01-answer-custom.err; echo "[exit $?]"
cat $E/u01-answer-custom.txt; echo "--- stderr: $(wc -c < $E/u01-answer-custom.err) bytes, answer $(wc -c < $E/u01-answer-custom.txt) bytes (bound 16384)"
run rm -- /usr/lib64/httpd/modules/libphpcustom.so
run sh -c 'ls /usr/lib64/httpd/modules/ | grep -c libphp'
