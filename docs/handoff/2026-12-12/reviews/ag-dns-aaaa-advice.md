# Review of a576c69..b5f8b18 (dual-stack DNS, unit b31001d) - reviewer notes

Files here:
- go-vet.txt, go-test.txt: go vet / go test ./internal/api ./cmd/... (umask 022, go1.27.1): all ok
- node-tests.txt: node 24.22.3 --test web/src/lib/*.test.mjs: 884/0
- tsc.txt: web tsc --noEmit: exit 0
- shellcheck.txt / shellcheck-base.txt: install.sh new and base: clean
- xcheck/: Go publicIPv6 vs shell public_ipv6_literal over 3063 inputs: 3 disagreements, all shell-stricter
  (2001:4860::1.2.3.4, leading/trailing space)
- compat/base.json vs compat/new.json: 33 single-stack answers (3 --dns-ip values x read + 10 checks),
  identical except created_at wall clock -> byte-compatible
- compat/dual.json: 26 dual-stack answers from the real handler (overlay test)
- panel/compat-results.txt: new and OLD (a576c69) panel parsers fed those answers:
  old panel rejects both-here, AAAA-only-here, A-elsewhere+AAAA-here (6 of 24 check answers)
- shell/entry-results.txt: install.sh main path in an empty netns (unshare -n, real ip):
  base and new exit 2 silently without --public-ip (pre-existing bug confirmed)
- shell/agent-installer-test-rerun.txt: agent's installer test re-run: 84/0
- layout/: built CSS + replicated record markup at 390/320px LTR/RTL, 37-char IPv6: no overflow

Key finding: websites are served on IPv4 only (internal/hostaccounts/web.go:218-221 "*" listeners;
internal/olsweb/access.go:456-459; docs/proofs/real-server-2026-11-25/migrate-cpanel.txt:156
"port 80 listens on IPv4 only"), yet the slice tells customers to add an AAAA record and the
check calls an AAAA-only name "Points here".
