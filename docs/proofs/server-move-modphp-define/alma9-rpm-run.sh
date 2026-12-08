#!/bin/bash
# Live run, on AlmaLinux 9 (a throwaway OpenSandbox container, run as
# root there, never on a real server), of how the move reads mod_php's
# PHP version on a RHEL server, against Remi's real EL9 packages: the
# modular php 8.2 (libphp.so) and the php82 collection (php82-php,
# libphp82.so), installed with dnf from rpms.remirepo.net. Then a real
# Apache under the prefork MPM serves a page from each library.
#
#   bash alma9-rpm-run.sh REPO WORK EVIDENCE
#
# REPO is a checkout of the commit under test. WORK gets the two helpers
# built from rpm-extract.go.txt and rpm-livecheck.go.txt (this folder's
# server-move-modphp-version proof), each copied into a main package
# inside REPO and removed again. EVIDENCE gets command.txt (the command
# exactly as server.go holds it) and the command's answers.
R=$(realpath "${1:?REPO}")
T=$(realpath "${2:?WORK}")
E=$(realpath "${3:?EVIDENCE}")
P=$R/docs/proofs/server-move-modphp-version
run() { echo "\$ $*"; "$@"; echo "[exit $?]"; }

echo "# $(date -u +%FT%TZ) on $(. /etc/os-release; echo "$PRETTY_NAME"), kernel $(uname -r), $(rpm --version), uid $(id -u)"
echo "# commit under test: $(git -C "$R" log -1 --format='%h %s')"

echo; echo "## 1. The packages, the libraries they own and RHEL's modules link"
run rpm -q httpd php php-cli php82-php
run sh -c "rpm -ql php php82-php | grep -E 'httpd/modules|conf.modules.d|conf.d/php'"
run ls -l /etc/httpd/modules
run sh -c 'ls -l /usr/lib64/httpd/modules/ | grep -i php'
run cat /etc/httpd/conf.modules.d/00-mpm.conf
for f in /etc/httpd/conf.modules.d/*php*.conf; do run cat "$f"; done

echo; echo "## 2. Build the helpers from this proof folder's sources"
mkdir -p "$R/cmd/zzextract" "$R/cmd/zzlivecheck" "$T"
cp "$P/rpm-extract.go.txt" "$R/cmd/zzextract/main.go"
cp "$P/rpm-livecheck.go.txt" "$R/cmd/zzlivecheck/main.go"
(cd "$R" && go build -o "$T/extract" ./cmd/zzextract && go build -o "$T/livecheck" ./cmd/zzlivecheck) || { echo "build failed"; exit 1; }
rm -r "$R/cmd/zzextract" "$R/cmd/zzlivecheck"
run sh -c "cd '$R' && git status --short"
(cd "$R" && "$T/extract" internal/sitesource/server.go ModPHPPackagesCommand) > "$E/command.txt" || { echo "extract failed"; exit 1; }
CMD=$(cat "$E/command.txt")

echo; echo "## 3. The command, exactly as server.go holds it (sha256 $(sha256sum < "$E/command.txt" | cut -c1-64)), run with bash -c as root"
echo "\$ bash -c \"\$(cat command.txt)\" > modphp-answer.txt 2> modphp-answer.err"
bash -c "$CMD" > "$E/modphp-answer.txt" 2> "$E/modphp-answer.err"
echo "[exit $?]"
echo "--- stdout ($(wc -c < "$E/modphp-answer.txt") bytes, bound 16384):"; cat "$E/modphp-answer.txt"
echo "--- stderr ($(wc -c < "$E/modphp-answer.err") bytes):"; cat "$E/modphp-answer.err"
echo "--- rpm -qf on each library path, for comparison (not part of the command):"
for f in /etc/httpd/modules/libphp.so /etc/httpd/modules/libphp82.so /usr/lib64/httpd/modules/libphp82.so; do run rpm -qf --qf '%{NAME} %{VERSION}\n' -- "$f"; done

echo; echo "## 4. The commit's Go code reads the live answer with the packages' own Apache files"
echo "### Remi's modular php: its conf.modules.d file and conf.d/php.conf"
run "$T/livecheck" "$E/modphp-answer.txt" /etc/httpd/conf.modules.d/20-php.conf /etc/httpd/conf.d/php.conf
if [ -e /etc/httpd/conf.modules.d/20-php82-php.conf ]; then
	echo "### Remi's php82 collection: its conf.modules.d file"
	run "$T/livecheck" "$E/modphp-answer.txt" /etc/httpd/conf.modules.d/20-php82-php.conf /etc/httpd/conf.d/php.conf
fi

echo; echo "## 5. A real Apache under prefork serves PHP from each library (port 8080, then everything put back)"
cp -a /etc/httpd/conf.modules.d/00-mpm.conf "$T/00-mpm.conf.orig"
cp -a /etc/httpd/conf/httpd.conf "$T/httpd.conf.orig"
sed -i 's/^LoadModule mpm_event_module/#LoadModule mpm_event_module/; s/^#LoadModule mpm_prefork_module/LoadModule mpm_prefork_module/' /etc/httpd/conf.modules.d/00-mpm.conf
sed -i 's/^Listen 80$/Listen 8080/' /etc/httpd/conf/httpd.conf
mkdir -p /var/www/blog
printf '<?php echo "PHP ", PHP_VERSION, " via ", PHP_SAPI, "\\n";\n' > /var/www/blog/index.php
printf '<VirtualHost *:8080>\nServerName blog.example.test\nDocumentRoot /var/www/blog\n</VirtualHost>\n' > /etc/httpd/conf.d/zz-blog.conf
serve() {
	run httpd -t
	run sh -c 'httpd -M 2>/dev/null | grep -E "mpm|php"'
	httpd -k start; sleep 2
	run curl -sS -D - -H 'Host: blog.example.test' http://127.0.0.1:8080/index.php
	httpd -k stop; sleep 2
}
echo "### 5a. 20-php.conf loads modules/libphp.so (Remi's php $(rpm -q --qf '%{VERSION}' php))"
serve
if [ -e /etc/httpd/conf.modules.d/20-php82-php.conf ]; then
	echo "### 5b. Only 20-php82-php.conf: modules/libphp82.so, the collection's library"
	mv /etc/httpd/conf.modules.d/20-php.conf "$T/20-php.conf.aside"
	serve
	mv "$T/20-php.conf.aside" /etc/httpd/conf.modules.d/20-php.conf
fi

echo; echo "## 6. Put back: the MPM file, Listen, and remove the page and its vhost"
cp -a "$T/00-mpm.conf.orig" /etc/httpd/conf.modules.d/00-mpm.conf
cp -a "$T/httpd.conf.orig" /etc/httpd/conf/httpd.conf
run rm -- /etc/httpd/conf.d/zz-blog.conf /var/www/blog/index.php
run rmdir /var/www/blog
run sh -c 'pgrep -c httpd || echo "no httpd running"'
