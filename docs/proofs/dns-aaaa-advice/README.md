# The DNS help says websites are served over IPv4 only (dns-aaaa-advice)

Decisions D-0015 and D-0018 in `.forge/decisions.md`. Built on
`claude/ux-followups` (#107).

## Why

Batch ag started (D-0014) as "dual-stack DNS": the panel would learn the
server's IPv6 address and tell people to add an AAAA record beside the A
record. A read-only review against the Go code found the premise wrong.
Sifruno serves websites over IPv4 only, on purpose:

- OpenLiteSpeed's listeners on 80 and 443 are `Address: "*"`
  (`internal/hostaccounts/web.go`), which binds IPv4 only;
- an IPv6 listener would see IPv4 visitors as `::ffff:` addresses, which
  a folder's deny list misses (`internal/olsweb/access.go`);
- the Compat tier's Apache listens on one IPv4 address
  (`internal/hostweb/compiler.go`).

So an AAAA record pointing at this server sends visitors on IPv6 to a
port where nothing listens. The dual-stack slice was not shipped: its
unit stays on the local branch `batch/dual-stack-dns/u01-cmd-sifruno` for
reference. The batch restarted as this one, which tells the truth
instead. Serving websites over IPv6 needs IPv6 listeners in the root broker and a
new rule for folder access lists. It is a proposal for the maintainer,
not built here.

## What changes

**Panel** (`web/src/lib/dns-help.ts`, `web/src/components/dns-help.tsx`,
`web/src/lib/email-page.ts`).

- The "Point a domain at this server" card asks for A records only, and
  says in one line that the A record is all a name needs. An AAAA record
  (IPv6) must be removed, or "visitors on IPv6 may reach another server
  or fail to connect". The card is on a website's Domains and SSL tab,
  for an admin and a customer, and at the end of New website.
- Check now explains an AAAA address beside this server's address as
  visitors on IPv6 being sent elsewhere, and says to remove the AAAA
  record. Earlier it said to change the records to this server's address,
  which an AAAA record cannot hold. Its other steps say "the A record
  that gives another address … change it" for one address and "the A
  records … change them" for more than one.
- With an IPv6 address recorded (a server installed with an IPv6
  `--public-ip`), no website is reached at that address:
  - The card lists A records with the value "This server's public IPv4
    address", and never shows the IPv6 address or an AAAA record.
  - Check now shows "Cannot be compared", not a green "Points here".
  - Both say why. An admin is told to run `install.sh` again with the
    server's public IPv4 address. A customer is told to ask their host.
- With no address, the card no longer offers "AAAA for an IPv6 address".
- The Email page said AAAA records "need to point here too". It now says
  to remove them, because this server serves websites over IPv4 only.

**Installer** (`scripts/install/install.sh`, `scripts/install/get.sh`).

- On a server with no IPv4 address on its default route, `install.sh`
  used to exit with status 2 and no word, because `ip` failed under
  `pipefail`. It now stops with what happened, why, and what to do.
- Without the `ip` command it says to install `iproute` or to give
  `--public-ip`. Before, the failed lookup was blamed on a missing IPv4
  route.
- It refuses an IPv6 `--public-ip`. The released installers (v0.1.0,
  v0.2.0) accepted one, and their refusal of a private address even
  suggested it.
- It refuses an empty `--public-ip ''`. That value used to be recorded
  in `install-options` as `public_ip=`, which `sifruno-update` refuses,
  so later updates failed.
- An update from the panel passes the recorded `--public-ip`. On a
  server installed with an IPv6 address, the update stops before it
  changes anything, and the Updates page shows the reason under
  Technical details. D-0018 keeps that behaviour.
  `docs/installation.md` ("Update Sifruno") says to update once from the
  command line with the IPv4 address.
- The usage text, and `get.sh`'s help, say "public IPv4 address".

## Fixed after the review against the Go server

The first unit (`4dbbf5d` panel, `efdb91c` installer, merged as
`e3b4d7a`) was reviewed read-only against `internal/api`,
`internal/wizard` and the installer. The review ran the installer's
functions with the real `/usr/sbin/ip` in an empty network namespace;
see `installer-netns-runs-u01.txt`. It found six issues. The fixes are
`dfe7f41` (installer) and `aed304b` (panel), written test-first:

1. Medium. An IPv6 `--public-ip` was accepted. The card then said to
   remove the A record and showed a green "Points here", and the
   no-address card offered "AAAA for an IPv6 address". The installer
   now refuses it, and the panel names the problem instead.
2. Medium-low. The Email page said AAAA records "need to point here
   too". It now says to remove them.
3. Low. A missing `ip` command read as "no IPv4 route". It now names
   the missing command.
4. Low. An empty `--public-ip ''` was accepted, which broke updates. It
   is now refused.
5. Nit. "Remove the A records that give another address" was used for a
   single address. The wording is now singular or plural by count.
6. "Do not reach" became "may not reach", and "cannot connect" became
   "fail to connect", because browsers fall back to IPv4.

## Evidence

All results below were run on this branch, in the cloud container:

| What | Result | File |
| --- | --- | --- |
| Browser proof, fixed build (`aed304b`), rerun by root on port 4536 | 1065 PASS, 0 FAIL, 66 screenshots | `transcript.txt`, `proof.mjs` |
| The same proof against a build of `e3b4d7a` (before the review fixes) | 693 PASS, 372 FAIL | `transcript-pre-fix.txt` |
| First unit's proof on `e3b4d7a` | 513 PASS, 0 FAIL | `transcript-u01-first.txt`, `proof-u01-first.mjs` |
| First unit's proof against its base `66c3d30` | 445 PASS, 68 FAIL | `transcript-u01-pre.txt` |
| Installer tests written first, before the fix | 18 tests: 11 pass, 7 fail | `installer-fail-first.txt` |
| Panel tests written first, before the fix | 47 tests: 37 pass, 10 fail | `node-fail-first.txt` |
| Installer's address checks with the real `ip`, in an empty network namespace (`unshare -n`) and in the container's own | IPv6 (two addresses), empty and private `--public-ip` refused; no IPv4 route refused; `--public-ip 203.0.113.10` and the container's own route address pass | `installer-netns-runs.txt` |
| Full checks on the head (the list in `.github/workflows/source-checks.yml`) | typecheck, web 887/0, scripts 117/0, workflow guard, diff check, vet, Go tests (62 packages ok, `-skip 'TestRootOnly\|TestNative'`), build, python: all exit 0 | `full-checks.txt` |

`installer-netns-runs.txt` sources `install.sh` with
`SIFRUNO_INSTALL_FUNCTIONS_ONLY=1`, under its own `set -euo pipefail`. It
then runs `parse_args`, `find_public_ip`, `preflight_public_ip` and
`print_public_ip`, as `main` runs them. A real run stops at the refusal.
The review's `main` runs, with the release check and steps replaced by
markers, showed that it stops before the release check and before every
step.

**How the browser proof works.**

- It uses stand-in API answers only. The website reads and the dns-check
  answers are the Go handlers' own: status and body, byte for byte, for
  the admin and the customer, in `go-answers.json`.
- They were captured from `internal/api`, using the package's test
  resolver, by a scratch test laid over the package with
  `go test -overlay` (`go-overlay.json`). That test is in
  `go-capture_test.go.txt`; the script's comment calls it
  `go/capture_test.go`. It is stored as `.txt` because a `.go` file under
  `docs/` would be built by `go vet ./...`.
- Every other `/api/` request gets the shapes of the earlier proofs.
- Names are `example.com`. The addresses are documentation addresses:
  203.0.113.0/24, 198.51.100.0/24 and 2001:db8::/32.

To run it:

```bash
npm run -s panel:build
(cd web && npx --no-install vite preview --host 127.0.0.1 --port 4536 --strictPort) &
NODE_PATH=/opt/node22/lib/node_modules node docs/proofs/dns-aaaa-advice/proof.mjs \
  http://127.0.0.1:4536 /tmp/out web/src/lib/customer-routes.json docs/proofs/dns-aaaa-advice/go-answers.json
```

`shots/` holds 12 of the 66 screenshots:

- the card with an IPv4 address, for an admin and a customer;
- the card with an IPv6 address recorded;
- the card with no address;
- Check now with mixed records;
- New website with an IPv6 address recorded;
- the Email page;
- two at 390 pixels wide.

## Not run, and not in this change

- Nothing ran on the AlmaLinux 9 dev VM, so there is no real install,
  update or panel run with this branch. The installer is proven by its
  hermetic harness tests (`scripts/install-public-ip.test.mjs`, 18/18 as
  root and as `nobody`) and by the namespace runs of its functions. The
  panel is proven against the Go handlers' captured answers, not a
  running panel.
- No real DNS lookups. Check now's answers come from the Go handler
  with the test resolver.
- A move's Cutover screen can still list an AAAA record on a server
  with an IPv6 `--dns-ip` (`dnsType` in `internal/wizard/migrate.go`).
  That is migration cutover code, which a person reviews, so it is left
  as it is.
- Two earlier proofs expect the old wording:
  `docs/proofs/ux-plain-words/u01-point-domain/point-domain-proof.mjs`
  and `docs/proofs/ux-first-day/u02-dns-check/dns-check-proof.mjs`.
  They record what those batches shipped and are not run by CI, so they
  are left as they were.
- `npm run -s brand:check` fails on both the base and this branch with
  "Cannot find package 'sharp'". That is the container, not this change.
