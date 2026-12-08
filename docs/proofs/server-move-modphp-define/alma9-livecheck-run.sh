#!/bin/bash
# How alma9-livecheck-transcript.txt was made, on the Ubuntu build
# container, from files copied off the AlmaLinux 9 machine (alma9-files/):
# u01-answer-custom.txt (the command's answer there, with a copy of
# libphp.so no package owns), Remi's conf.d/php.conf, and Remi's
# 20-php.conf changed to load modules/libphpcustom.so (20-phpcustom.conf).
#
#   bash alma9-livecheck-run.sh U01 BASE FILES OUT
#
# U01 is a checkout of 72e39ba (batch 10's u01) and BASE an export of its
# base f5189c6. Each gets batch 8's rpm-livecheck
# (docs/proofs/server-move-modphp-version/rpm-livecheck.go.txt) copied in as
# a main package, built, and removed again. FILES is alma9-files; OUT gets
# the transcript.
set -e
U=$(realpath "${1:?U01}"); B=$(realpath "${2:?BASE}"); F=$(realpath "${3:?FILES}"); O=$(realpath "${4:?OUT}")
L=$U/docs/proofs/server-move-modphp-version/rpm-livecheck.go.txt
T=$(mktemp -d)
for R in "$U" "$B"; do
	mkdir -p "$R/cmd/zzlivecheck" && cp "$L" "$R/cmd/zzlivecheck/main.go"
	(cd "$R" && GOTOOLCHAIN=go1.27.1 go build -o "$T/livecheck-$(basename "$R")" ./cmd/zzlivecheck)
	rm -r "$R/cmd/zzlivecheck"
done
{
	echo "# batch 8's rpm-livecheck (docs/proofs/server-move-modphp-version/rpm-livecheck.go.txt), built from 72e39ba (u01) and from its base f5189c6,"
	echo "# reading u01's real AlmaLinux 9 answer (u01-answer-custom.txt) with Remi's 20-php.conf changed to load modules/libphpcustom.so,"
	echo "# a copy of libphp.so (PHP 8.2.36) that no package owns, and Remi's conf.d/php.conf; the stand-in old server's only PHP-FPM is 8.3."
	echo; echo "## 72e39ba (u01)"; "$T/livecheck-$(basename "$U")" "$F/u01-answer-custom.txt" "$F/20-phpcustom.conf" "$F/php.conf"; echo "[exit $?]"
	echo; echo "## f5189c6 (base)"; "$T/livecheck-$(basename "$B")" "$F/u01-answer-custom.txt" "$F/20-phpcustom.conf" "$F/php.conf"; echo "[exit $?]"
} > "$O/alma9-livecheck-transcript.txt" 2>&1
rm -r -- "$T"
