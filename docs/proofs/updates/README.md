# Proof: Updates page and Update now

What this shows: an admin sees which Sifruno the server runs and the
latest release, presses **Update now**, and the page follows the update to
"installed" or to a failure that says what happened, why and what to do.
A customer gets neither the page nor its API. The broker's update operation
starts one updater in its own systemd unit with a validated tag.

## Evidence (what ran)

| What | Where it ran | Result | File |
| --- | --- | --- | --- |
| Updates API against a stand-in GitHub: newer, same, no release (404), unreachable, rate limited; no broker (POST 503); customer 403, no session 401 | Cloud container, real panel binary | 41 PASS, 0 FAIL | `api-transcript.txt` (`api-proof.py`, `github-standin.py`) |
| Browser: admin at 1440 and 390 px, available, confirm, running, restart, succeeded, failed, up to date, none, unreachable; customer refused | Cloud container, real panel binaries stamped v1.2.3 and v1.3.0, stand-in GitHub and a stand-in broker that runs no updater | 58 PASS, 0 FAIL | `browser-transcript.txt` (`updates-browser.mjs`, `broker-standin.py`) |
| The updater (`scripts/install/sifruno-update`): success, get.sh failing, no options file, a bad options line, `--no-firewall` only, refused arguments, SIGTERM, SIGKILL | Cloud container | 8 cases as expected | `updater-container-transcript.txt` |
| The same updater on AlmaLinux 9.9 (bash 5.1.8) with a stand-in get.sh: options passed as separate arguments, status and log root:root 0600 in a 0700 folder, a failing get.sh recorded as failed with its exit status, a line with `;id` refused, a missing options file, a bad tag (exit 2), a link in place of the state folder refused | OpenSandbox AlmaLinux 9.9 (SELinux disabled; PID 1 is not systemd) | all as expected | `updater-almalinux9-transcript.txt` |
| The broker's real update operation where PID 1 is not systemd: it refuses with the next step | Cloud container | refused as written | `broker-without-systemd.txt` |
| A failed update's Technical details on a phone | Cloud container, stand-in API answers | before the fix: the text ran to 637 px on a 390 px screen (1 FAIL); after: 8 PASS, 0 FAIL | `wrap-before.txt`, `wrap-after.txt`, `wrap-proof.mjs`, `08-failed-details-open-390-before-fix.png`, `08-failed-details-open-390.png` |

The AlmaLinux transcript merges the remote command's standard output and
standard error, so the two lines the updater writes to standard error (case
5's usage line and case 6's link refusal) appear out of place; each case's
own log file, printed under it, is what the updater wrote. Its last exit
status (2) is `ls` confirming the cleanup removed every path.

Exact broker commands are pinned by Go unit tests
(`internal/hostaccounts/update_test.go`, `update_linux_test.go`):

    /usr/bin/systemd-run --quiet --no-ask-password --collect --unit=sifruno-update.service --description=Sifruno update --property=Type=exec --property=RuntimeMaxSec=1h -- /usr/local/lib/sifruno/bin/sifruno-update vX.Y.Z
    /usr/bin/systemctl show --property=ActiveState --value -- sifruno-update.service

both with `PATH=/usr/sbin:/usr/bin:/sbin:/bin LANG=C LC_ALL=C`, from `/`.

Screenshots: `01-available-1440.png`, `02-confirm-390.png`,
`03-running-1440.png`, `06-succeeded-1440.png`, `12-customer-390.png`.

## Not run

- A real transient unit: no systemd as PID 1 in the container or the
  AlmaLinux sandbox. The dev VM (`scripts/devvm/README.md`) was not used.
- SELinux labels for `sifruno-update` and its unit (the sandbox has SELinux
  disabled).
- A real update end to end (broker, systemd-run, get.sh downloading from
  github.com): no release is published yet, and the browser run used a
  stand-in broker.
- The real api.github.com (stand-in only).
- CI's exact Node 24.19.0 (Node 24.22.3 here; CI runs the pinned one).

## Open questions for the maintainer

- Signing beyond SHA-256: the tarball's checksum and SHA256SUMS come from
  the same GitHub release, so they catch a damaged download, not a
  compromised account. A pinned-key signature (minisign or cosign) needs a
  tool outside the approved list.
- A command-line rerun of `install.sh` without options drops
  `--panel-host` and `--acme-email` (the docs warn). Should it fall back to
  `/etc/sifruno/install-options`?
- Where Updates sits in the redesigned menu (main, or under Settings).
