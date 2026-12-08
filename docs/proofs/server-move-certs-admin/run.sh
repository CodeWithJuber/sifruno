#!/usr/bin/env bash
# Proof: three things a move from another Linux server now carries, on
# real servers where this container has them.
#   1. nginx's fastcgi_param PHP_ADMIN_VALUE: PHP-FPM applies it after
#      PHP_VALUE and locks it; Sifruno carries it locked, by nginx's own
#      rules for which level's lines reach PHP. A [PATH=...] section in
#      PHP_VALUE does not limit the lines after it.
#   2. A chain named in Apache's SSLCertificateChainFile or
#      SSLCACertificateFile: what Apache sends, beside what Sifruno reads
#      and what the copy would serve.
#   3. A certificate in VestaCP's older home layout is read from VestaCP's
#      own copy, and only once real stat shows root alone can change the
#      way to it.
# Run as root in a throwaway Ubuntu 24.04 container or VM with nginx 1.24,
# PHP-FPM 8.3 (php8.3-fpm), Apache 2.4 with mod_ssl (apache2), openssl,
# curl and Go, with nginx, PHP-FPM and Apache stopped, from the repository
# root:
#   bash docs/proofs/server-move-certs-admin/run.sh /path/to/empty/work/dir
# It runs nginx, PHP-FPM and Apache from configuration in the work folder
# on 127.0.0.1:8199, 127.0.0.1:9199 and 127.0.0.1:8443, with a website's
# file in /srv/sifruno-proof-certs-admin and certificates in
# /etc/ssl/sifruno-proof-certs-admin; makes /usr/local/vesta and
# /home/vproof and removes them; and copies test files into the
# repository for the run.
set -euo pipefail
work=$(realpath -m "${1:?a work folder}")
proof=$PWD/docs/proofs/server-move-certs-admin
WWW=/srv/sifruno-proof-certs-admin
for b in /usr/sbin/nginx /usr/sbin/php-fpm8.3 /usr/sbin/apache2 /usr/bin/openssl /usr/bin/curl; do
  [ -x $b ] || { echo "$b is not installed" >&2; exit 1; }
done
if pgrep -x 'nginx|php-fpm8.3|apache2' >/dev/null; then echo "nginx, PHP-FPM or Apache is running already" >&2; exit 1; fi
C=/etc/ssl/sifruno-proof-certs-admin
for p in $WWW $C /usr/local/vesta /home/vproof; do
  [ ! -e $p ] || { echo "$p is there already" >&2; exit 1; }
done
mkdir -p "$work"
NG=$work/nginx FPM=$work/fpm AP=$work/apache TLS=$work/tls
cleanup() {
  set +e
  rm -f internal/sitesource/zz_proof_test.go internal/hostaccounts/zz_proof_test.go
  [ -f $NG/nginx.pid ] && nginx -p $NG/ -c $NG/conf/nginx.conf -s quit 2>/dev/null
  [ -f $FPM/php-fpm.pid ] && kill -QUIT "$(cat $FPM/php-fpm.pid)" 2>/dev/null
  [ -f $AP/httpd.pid ] && apache2 -f $AP/httpd.conf -k stop 2>/dev/null
  sleep 1
  rm -rf $WWW $C /usr/local/vesta /usr/local/vesta.away /home/vproof
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; else say "FAIL  $3 (got $1, want $2)"; fi; }
gotest() { # package test-file test-name, with PROOF_* in the environment
  cp "$proof/$2" "internal/$1/zz_proof_test.go"
  (umask 022; go test "./internal/$1" -run "$3" -count=1 -v 2>&1) | grep -E '^(SITE|NOTE|REFUSED|READS|RUNS|STAT|VERDICT|HOST|SENDS|CHAIN|COPY) ' | sed "s|$work|\$WORK|g"
  rm -f "internal/$1/zz_proof_test.go"
}

say "## 1. nginx's PHP_ADMIN_VALUE, on nginx and PHP-FPM"
say "# PHP-FPM applies a request's PHP_VALUE, then its PHP_ADMIN_VALUE, which locks what it sets"
say "# (init_request_info in sapi/fpm/fpm/fpm_main.c); nginx hands a PHP location the fastcgi_param"
say "# lines of the nearest level that sets any (ngx_http_fastcgi_merge_loc_conf)."
nginx -v 2>&1 | sed 's/^/  /'
php-fpm8.3 -v | sed -n 1p | sed 's/^/  /'
mkdir -p $NG/conf/sites $NG/logs $NG/tmp $FPM $WWW/www
cp /etc/nginx/fastcgi.conf $NG/conf/fastcgi.conf
cat > $WWW/www/index.php <<'PHP'
<?php
foreach (['memory_limit' => '64M', 'max_execution_time' => '5'] as $n => $v) {
    $before = ini_get($n);
    echo $n, '=', $before, ' ', ini_set($n, $v) !== false ? 'took' : 'refused', ' ';
}
echo "\n";
PHP
chmod 755 $WWW $WWW/www && chmod 644 $WWW/www/index.php
cat > $NG/conf/nginx.conf <<'CONF'
user nobody nogroup;
worker_processes 1;
pid @NG@/nginx.pid;
error_log @NG@/logs/error.log;
events { worker_connections 64; }
http {
    access_log off;
    client_body_temp_path @NG@/tmp/body;
    fastcgi_temp_path @NG@/tmp/fastcgi;
    proxy_temp_path @NG@/tmp/proxy;
    uwsgi_temp_path @NG@/tmp/uwsgi;
    scgi_temp_path @NG@/tmp/scgi;
    include fastcgi.conf;
    fastcgi_param PHP_ADMIN_VALUE "memory_limit=155M";
    include @NG@/conf/sites/*.conf;
}
CONF
site() { # name server-lines location-lines
  cat <<SITE
server {
    listen 127.0.0.1:8199;
    server_name $1.example.test;
    root $WWW/www;
$2
    location ~ \.php\$ {
        fastcgi_pass 127.0.0.1:9199;
$3
    }
}
SITE
}
site a "" "        include fastcgi.conf;
        fastcgi_param PHP_ADMIN_VALUE \"memory_limit=222M\";
        fastcgi_param PHP_VALUE \"memory_limit=111M
max_execution_time=17\";" > $NG/conf/sites/a.conf
site b "    include fastcgi.conf;
    fastcgi_param PHP_ADMIN_VALUE \"max_execution_time=33\";" "" > $NG/conf/sites/b.conf
site c "    include fastcgi.conf;
    fastcgi_param PHP_ADMIN_VALUE \"max_execution_time=44\";" "        include fastcgi.conf;" > $NG/conf/sites/c.conf
site d "" "" > $NG/conf/sites/d.conf
site e "" "        include fastcgi.conf;
        fastcgi_param PHP_VALUE \"[PATH=/nowhere/at/all]
memory_limit=333M\";" > $NG/conf/sites/e.conf
sed -i "s|@NG@|$NG|g" $NG/conf/nginx.conf
cat > $FPM/php-fpm.conf <<CONF
[global]
pid = $FPM/php-fpm.pid
error_log = $FPM/error.log
[proof]
user = nobody
group = nogroup
listen = 127.0.0.1:9199
pm = static
pm.max_children = 2
; A fresh worker for each request: a worker keeps the PHP_VALUE and
; PHP_ADMIN_VALUE a request set, and its lock, for the requests after it.
pm.max_requests = 1
CONF
php-fpm8.3 -y $FPM/php-fpm.conf
nginx -p $NG/ -c $NG/conf/nginx.conf
sleep 1
ini=/etc/php/8.3/fpm/php.ini
dmem=$(sed -n 's/^memory_limit *= *//p' $ini) dmet=$(sed -n 's/^max_execution_time *= *//p' $ini)
say "  PHP-FPM's own memory_limit and max_execution_time ($ini): $dmem, $dmet"
nginx -T -p $NG/ -c $NG/conf/nginx.conf 2>/dev/null > "$work/nginx-T.txt"
say "  nginx -T's answer, without fastcgi.conf's own lines and the temp paths:"
awk '/^# configuration file /{skip = /fastcgi\.conf:$/; print; next} !skip && !/_temp_path/' "$work/nginx-T.txt" |
  sed "s|$work|\$WORK|g; s/^/    /; s/ *$//" | grep -v '^ *$'
say
say "  Each site's index.php prints memory_limit and max_execution_time and tries ini_set on each."
say "  What PHP-FPM did, beside what Sifruno carries, read from that nginx -T answer by the broker's"
say "  own code (nginx_test.go.txt); a carried setting's value and lock should match PHP-FPM's:"
PROOF_DUMP="$work/nginx-T.txt" gotest sitesource nginx_test.go.txt TestProofNginxPHPAdminValue > "$work/sifruno.txt"
for s in a b c d e; do
  live=$(curl -s -H "Host: $s.example.test" http://127.0.0.1:8199/index.php | sed 's/ *$//')
  want=
  for n in memory_limit max_execution_time; do
    line=$(grep "^SITE $s.example.test carries $n=" "$work/sifruno.txt" || true)
    if [ -n "$line" ]; then
      v=$(sed "s/^SITE [^ ]* carries $n=\([^ ]*\) .*/\1/" <<<"$line")
      if grep -q " locked " <<<"$line"; then l=refused; else l=took; fi
    else
      if [ $n = memory_limit ]; then v=$dmem; else v=$dmet; fi
      l=took
    fi
    want="$want$n=$v $l "
  done
  want=${want% }
  say "  $s.example.test: PHP-FPM: $live"
  grep -E "^(SITE|NOTE|REFUSED) $s\.example\.test " "$work/sifruno.txt" | cut -d' ' -f3- | sed 's/^/      Sifruno: /; s/ *$//'
  check "$live" "$want" "$s.example.test: the copy gets what PHP-FPM applied, locked where it was"
done
nginx -p $NG/ -c $NG/conf/nginx.conf -s quit 2>/dev/null
kill -QUIT "$(cat $FPM/php-fpm.pid)"
sleep 1

say
say "## 2. A chain named in Apache's SSLCertificateChainFile or SSLCACertificateFile"
say "# mod_ssl sends the chain file's certificates when SSLCertificateChainFile is set, even over a chain"
say "# in the certificate file (it then reads only that file's first certificate); without a chain file,"
say "# the certificate file's own chain; without that, the chain OpenSSL builds from SSLCACertificateFile"
say "# (ssl_engine_init.c, ssl_init_server_certs). Sifruno reads the files by that rule and installs the"
say "# shortest chain that verifies, without the root."
apache2 -v | sed -n 1p | sed 's/^/  /'
openssl version | sed 's/^/  /'
mkdir -p $C $AP/logs $AP/run $TLS $work/copy
ca() { # name subject issuer-cert issuer-key extensions-file out-cert
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout $TLS/$1.key -out $TLS/$1.csr -subj "$2" 2>/dev/null
  openssl x509 -req -in $TLS/$1.csr -CA $3 -CAkey $4 -CAserial $TLS/serial -CAcreateserial -days 30 -extfile $5 -out $6 2>/dev/null
}
printf 'basicConstraints=critical,CA:true\nkeyUsage=critical,keyCertSign,cRLSign\nsubjectKeyIdentifier=hash\n' > $TLS/root.ext
printf 'basicConstraints=critical,CA:true,pathlen:0\nkeyUsage=critical,keyCertSign,cRLSign\n' > $TLS/int.ext
printf 'basicConstraints=CA:false\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:blog.example.test,DNS:www.blog.example.test,DNS:*.example.test\n' > $TLS/leaf.ext
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout $TLS/root.key -out $TLS/root.csr -subj "/CN=Sifruno Proof Root" 2>/dev/null
openssl x509 -req -in $TLS/root.csr -signkey $TLS/root.key -days 30 -extfile $TLS/root.ext -out $C/root.pem 2>/dev/null
ca int "/CN=Sifruno Proof Intermediate" $C/root.pem $TLS/root.key $TLS/int.ext $C/int.pem
ca leaf "/CN=blog.example.test" $C/int.pem $TLS/int.key $TLS/leaf.ext $C/leaf.pem
mv $TLS/leaf.key $C/leaf.key && chmod 600 $C/leaf.key
cat $C/leaf.pem $C/int.pem > $C/leafchain.pem
cat $C/int.pem $C/root.pem > $C/cafile.pem
say "  Made in $C, a folder Sifruno reads certificates from:"
say "    root.pem: Sifruno Proof Root; int.pem: Sifruno Proof Intermediate, from the root;"
say "    leaf.pem and leaf.key: blog.example.test, from the intermediate;"
say "    leafchain.pem: the leaf, then the intermediate; cafile.pem: the intermediate, then the root."
vh() { # site, then its TLS lines
  printf '<VirtualHost 127.0.0.1:8443>\n    ServerName %s.example.test\n    SSLEngine on\n' $1
  shift
  for l in "$@"; do printf '    %s\n' "$l"; done
  printf '</VirtualHost>\n'
}
{
  cat <<CONF
ServerRoot $AP
PidFile $AP/httpd.pid
ErrorLog $AP/logs/error.log
LogLevel warn
LoadModule mpm_event_module /usr/lib/apache2/modules/mod_mpm_event.so
LoadModule authz_core_module /usr/lib/apache2/modules/mod_authz_core.so
LoadModule socache_shmcb_module /usr/lib/apache2/modules/mod_socache_shmcb.so
LoadModule ssl_module /usr/lib/apache2/modules/mod_ssl.so
User nobody
Group nogroup
Listen 127.0.0.1:8443
ServerName localhost
DocumentRoot $WWW/www
SSLSessionCache shmcb:$AP/run/ssl_scache(51200)
CONF
  vh a "SSLCertificateFile $C/leaf.pem" "SSLCertificateKeyFile $C/leaf.key" "SSLCertificateChainFile $C/int.pem"
  vh b "SSLCertificateFile $C/leaf.pem" "SSLCertificateKeyFile $C/leaf.key" "SSLCACertificateFile $C/cafile.pem"
  vh c "SSLCertificateFile $C/leafchain.pem" "SSLCertificateKeyFile $C/leaf.key" "SSLCertificateChainFile $C/root.pem"
  vh d "SSLCertificateFile $C/leaf.pem" "SSLCertificateKeyFile $C/leaf.key"
  vh e "SSLCertificateFile $C/leaf.pem" "SSLCertificateKeyFile $C/leaf.key" "SSLCertificateChainFile $C/int.pem" "SSLCACertificateFile $C/root.pem"
  vh f "SSLCertificateFile $C/leafchain.pem" "SSLCertificateKeyFile $C/leaf.key" "SSLCACertificateFile $C/root.pem"
  vh g "SSLCertificateFile $C/leaf.pem" "SSLCertificateKeyFile $C/leaf.key" "SSLCACertificateFile $C/root.pem"
} > $AP/httpd.conf
apache2 -f $AP/httpd.conf -k start
sleep 1
say "  The virtual hosts, on Apache at 127.0.0.1:8443:"
sed -n '/^<VirtualHost/,$p' $AP/httpd.conf | grep -Ev '^(<VirtualHost .*|</VirtualHost>|    SSLEngine on)$' |
  sed "s|$C/||g; s|^    ServerName |  - |; s|^    SSL|      SSL|"
cns() { # the common names of a PEM file's certificates, in order
  openssl crl2pkcs7 -nocrl -certfile "$1" 2>/dev/null | openssl pkcs7 -print_certs -noout | sed -n 's/^subject=.*CN *= *//p' | paste -sd, | sed 's/,/, /g'
}
verifies() { # a PEM file of a chain, leaf first: whole if it reaches the proof root, else broken
  awk '/BEGIN CERT/{n++} n==1' "$1" > $work/v-leaf.pem
  awk '/BEGIN CERT/{n++} n>1' "$1" > $work/v-rest.pem
  local u=()
  [ -s $work/v-rest.pem ] && u=(-untrusted $work/v-rest.pem)
  if openssl verify -no-CApath -no-CAstore -CAfile $C/root.pem "${u[@]}" $work/v-leaf.pem >/dev/null 2>&1; then echo whole; else echo broken; fi
}
say
say "  What Apache sends (openssl s_client -showcerts), beside what Sifruno reads and installs, by the"
say "  broker's own read commands run here on the same files (chain_test.go.txt); verified against the"
say "  proof root with openssl verify. Where Apache's chain is whole, the copy should install it without"
say "  the root; where it is broken, the copy should install a whole chain from the files the virtual"
say "  host names if they hold one, and otherwise refuse the certificate as untrusted:"
PROOF_CONF=$AP/httpd.conf PROOF_ROOT=$C/root.pem PROOF_SITES="a b c d e f g" PROOF_OUT=$work/copy \
  gotest hostaccounts chain_test.go.txt TestProofApacheChain > "$work/chain.txt"
for s in a b c d e f g; do
  echo | openssl s_client -connect 127.0.0.1:8443 -servername $s.example.test -showcerts 2>/dev/null |
    awk '/-----BEGIN CERTIFICATE-----/,/-----END CERTIFICATE-----/' > $work/sent-$s.pem
  sent=$(cns $work/sent-$s.pem) sentv=$(verifies $work/sent-$s.pem)
  named=$(sed -n "/ServerName $s.example.test/,/<\/VirtualHost>/p" $AP/httpd.conf | sed -n 's/^ *SSL\(CertificateFile\|CertificateChainFile\|CACertificateFile\) //p')
  cat $named > $work/named-$s.pem
  namedv=$(verifies $work/named-$s.pem)
  say "  $s.example.test: Apache sends $sent ($sentv)"
  grep -E "^(READS|COPY|REFUSED) $s\.example\.test " "$work/chain.txt" | cut -d' ' -f1,3- | sed 's/^/      Sifruno: /'
  copy=$(sed -n "s/^COPY $s\.example\.test installs \(.*\) (issuer .*/\1/p" "$work/chain.txt")
  if [ -n "$copy" ]; then got="installs $copy ($(verifies $work/copy/$s.pem))"; else got="refused $(sed -n "s/^REFUSED $s\.example\.test \([a-z_]*\):.*/\1/p" "$work/chain.txt")"; fi
  if [ $sentv = whole ]; then
    want="installs $(sed 's/, Sifruno Proof Root$//' <<<"$sent") (whole)"
    check "$got" "$want" "$s.example.test: the copy serves the chain Apache sends, without the root"
  elif [ $namedv = whole ]; then
    check "${got##* }" "(whole)" "$s.example.test: Apache's chain is broken; the copy serves a whole chain from the files the virtual host names"
  else
    check "$got" "refused untrusted" "$s.example.test: Apache's chain is broken and the files hold no whole chain; the copy is refused"
  fi
done
apache2 -f $AP/httpd.conf -k stop
sleep 1

say
say "## 3. A certificate in VestaCP's older layout is read from VestaCP's own copy"
say "# VestaCP's templates name /home/USER/conf/web/ssl.DOMAIN.EXT, a copy root makes in the user's"
say "# own home. Root reads VestaCP's copy /usr/local/vesta/data/users/USER/ssl/DOMAIN.EXT instead,"
say "# once stat shows every folder on the way root's, no link, and written by root alone."
say "# Made here as VestaCP's installer and v-add-user make it (modes 755, 755, 750, 770, 770, 660):"
V=/usr/local/vesta/data/users/vproof/ssl
mkdir -p $V /home/vproof/conf/web
chmod 755 /usr/local/vesta /usr/local/vesta/data && chmod 750 /usr/local/vesta/data/users
chmod 770 /usr/local/vesta/data/users/vproof $V
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout $V/vsite.example.test.key \
  -out $V/vsite.example.test.crt -days 2 -subj "/CN=vsite.example.test" 2>/dev/null
chmod 660 $V/vsite.example.test.*
printf 'not the key: a file the website user could have put in its home\n' > /home/vproof/conf/web/ssl.vsite.example.test.key
copy=$(sha256sum $V/vsite.example.test.key | cut -d' ' -f1)
decoy=$(sha256sum /home/vproof/conf/web/ssl.vsite.example.test.key | cut -d' ' -f1)
say "  VestaCP's copy of the key: sha256 $copy"
say "  the file of that name in the home: sha256 $decoy"
vesta() { # label; leaves the answer in $work/vesta.txt
  say "  $1:"
  PROOF_FILE=/home/vproof/conf/web/ssl.vsite.example.test.key gotest sitesource vesta_test.go.txt TestProofVestaCopy > "$work/vesta.txt"
  sed 's/^/    /' "$work/vesta.txt"
}
vesta "the way as VestaCP makes it"
check "$(sed -n 's/^VERDICT read [0-9]* bytes, sha256 //p' "$work/vesta.txt")" "$copy" "root reads VestaCP's copy, not the file in the home"
chgrp nogroup $V
vesta "the ssl folder's group changed to nogroup (mode 770: nogroup may write in it)"
check "$(grep -c '^VERDICT not read: refused at /usr/local/vesta/data/users/vproof/ssl$' "$work/vesta.txt")" 1 "a folder another group may write in stops the read, naming it"
chgrp root $V
mv $V $V.real && ln -s $V.real $V
vesta "the ssl folder swapped for a link to a folder of the same files"
check "$(grep -c '^VERDICT not read: refused at /usr/local/vesta/data/users/vproof/ssl$' "$work/vesta.txt")" 1 "a link on the way stops the read, naming it"
rm $V && mv $V.real $V
mv /usr/local/vesta /usr/local/vesta.away
vesta "no /usr/local/vesta (not a VestaCP server)"
check "$(grep -c '^VERDICT not read: stat failed' "$work/vesta.txt")" 1 "without VestaCP's copy nothing is read"
mv /usr/local/vesta.away /usr/local/vesta
