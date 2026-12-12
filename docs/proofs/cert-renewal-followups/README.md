# Certificate renewal follow-ups: resume on Hosting accounts, and an alias left out for a day

Two follow-ups to `claude/cert-renewal-fixes` (decision D-0007 in
`.forge/decisions.md`), built in one unit, `u01-internal-acme`, from that
branch's head `d91e933`, one commit each:

- `df2ae08`: **resuming an account on the Hosting accounts screen asks
  for its certificate at once.** Resuming the website on its own page
  already did (`78eb376`); both now share one rule, `refreshResumed` in
  `internal/api/websites.go`. The account screen's state change does not
  say whether the account was active before, nor whether its site folder
  changed, so for a resume with certificates set up the panel first reads
  the account list at the revision the change expects (`accountAt` in
  `internal/api/accounts.go`). The broker refuses a change at any other
  revision, so if the change succeeds that read is the account as it was.
  A suspend reads nothing extra. If the list cannot be read, the resume
  still happens and one log line says the certificate was not asked for
  now.
- `67dac49`: **an alias that stops a certificate order is left out for a
  day.** Before, once an alias's CAA record or a name the authority
  refuses stopped the order for all of a website's domains, every check
  (every 12 hours) and every domain change ordered the full set again and
  failed, one failed validation each time against Let's Encrypt's limits.
  Now the panel remembers the aliases that stopped it (those the
  authority's error names, or every alias asked for when it names none),
  why, and until when (`aliasRetryEvery`, 24 hours), and asks without them
  until then. After the day it asks for the full set once; a change of the
  website's aliases asks at once. The main domain is never left out, an
  expiring certificate still falls back to it alone, and a rate limit, a
  refused install or an authority that did not answer leaves nothing out
  (`fallsBack`). An alias the installed certificate still names keeps
  https until that certificate is due: the panel does not order a
  certificate without it before then. A left-out alias shows as waiting on
  the website's page.
  - Where it is kept: `certificates-left-out.json`, beside
    `certificates.json` and not in it. Versions 0.1.0 and 0.2.0 read
    `certificates.json` refusing fields they do not know and would set the
    whole list aside after a downgrade, so that file is unchanged. A
    missing file means nothing is left out; an unusable one is said once in
    the log, every alias is asked for again, and the file is replaced at
    the next change.

Neither commit touches the broker, sign-in, permissions, credentials or
cutover.

## What ran, and what it shows

All of these ran in this container as root, under `umask 022` and
`GOTOOLCHAIN=go1.27.1`. The certificate authority, the account service and
the clock are fakes; no real authority or Pebble was used.

- **Before and after** (`before-after.txt`): the unit's run of each new
  or changed test on the old code (failing) and on its fix (passing).
  `TestResumingAnAccountAsksForItsCertificate` failed with no refresh
  after the resume. The renewal tests failed because each check ordered
  the full set again. `TestLeftOutAliasStaysOnTheInstalledCertificate`
  failed on the old code and on the unit's first version, which ordered
  a certificate without an alias the installed one still named.
- **The renewal loop over several checks** (`transcript-left-out.txt`,
  rerun by root on the merged branch `dc99366`, exit 0).
  `TestLoopLeavesAStoppedAliasOutForADay`:
  1. the full order fails on a CAA record for `shop.example.net`, the
     main domain is installed alone, and the left-out file is written;
  2. 12 hours later only `example.com` and `www.example.com` are ordered,
     and both are installed;
  3. a day after the failure the full set is tried once, fails, and a new
     day starts;
  4. after a restart the alias is still left out and nothing is ordered;
  5. once the CAA record is fixed, the full set is installed and the entry
     removed.

  A second story removes the alias on the website's domains page: the
  entry ends at once and the new set is ordered. `TestLoopTranscript`
  from the first batch runs beside it with its third check now asking for
  the full set again after a day.
- **Tests** on `dc99366`, all exit 0: `go test ./...` skipping
  `TestRootOnly|TestNative` (62 packages ok, 0 failed; those 12 tests fail
  as root in this container on `main` too); `go vet ./...`; the panel's
  typecheck, library tests (736 passed), lab and scripts tests (99
  passed), `npm run check:workflows`, `git diff --check`, the build and the
  Python suites. The unit also ran the 13 new and related tests 20 times
  each (all passed) and `go test -race` on `internal/acme` and the api's
  resume, suspend and domain tests (ok).

## Not done here

- Not run against a real certificate authority or Pebble, nor on the
  AlmaLinux 9 dev VM.
- How a real authority names the failing alias in its error is read from
  lego's error format, not seen; when it names none, every alias asked
  for is left out for the day.
- Someone who fixes a CAA record outside the panel waits up to a day and
  a half (the day, plus up to 12 hours to the next check) unless they
  change the website's aliases.
- An alias whose DNS starts to reach this server while another alias is
  left out and still named by the installed certificate waits until that
  certificate is due, or until the left-out alias works.
- The website page shows a left-out alias with the same "waiting" label
  as an alias whose DNS does not point here yet.
