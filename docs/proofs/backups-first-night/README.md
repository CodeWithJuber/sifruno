# A website waits for its first nightly backup by the server's own answer (backups-first-night)

Decision D-0013 in `.forge/decisions.md`. Built on `claude/backups-list-state`
(#111), whose proof (`docs/proofs/backups-list-state/`) left three gaps open:

- "New (first backup tonight)" was a 48-hour guess;
- the page re-derived the nightly rule from `state`;
- right after backup storage was set up, every website read as never backed up.

## What changes

**Server** (`internal/sitebackups/manager.go`, `internal/api`).

- `WaitsFirstNightly` answers per website whether one with no backup waits for its first nightly backup. All of these must hold:
  - the nightly backup takes it (`TakesNightly`: active or suspended, with a PHP version);
  - no backup of it has ended, nightly or Back up now;
  - the last night did not find backup storage missing (`no_storage_night` in the state file);
  - the nights are not late. "Late" means neither the night due last nor the one before it has finished, on the server's clock.
- Why this needs no creation time: a night ends only when every website in its last listing has a result. So a website the nightly takes that has no record came after that listing, or the nights stopped.
- The answer is sent as `waits_first_nightly` in three places:
  - each website of the Backups list (`backup_websites.go`, beside the new `nightly`);
  - a website's backups answer (`backups.go`);
  - each website of the Websites list (`websites.go`, list only). It is left out there when the panel runs without backups and for a partly deleted website, as `last_backup` is.
- The admin's Backup storage answer has `last_nightly_started_at`: when the last nightly backup that finished first listed the websites with storage set up. It is recorded in the state file, so it is right on the nights the clocks change (Europe/Berlin, 2026-10-25 and 2026-03-29, tested). An older state file falls back to 02:30 on that night's date.
- A website's backups answer does not carry this timestamp: it comes from every website's nights.

**Panel.**

- `awaitsFirstNightly(createdAt, waits, now)` in `web/src/lib/site-page.ts` returns the server's flag. With an older server (no flag) it falls back to the 48-hour rule.
- These places use it, so they name the same websites:
  - the Backups page (`backup-status.ts`);
  - admin Home and customer Home (`shell/home-model.ts`);
  - the website's Overview, light and checklist, admin and customer (`website-view.ts`, `site-page.ts`).
- Before, customer Home kept the 48-hour rule while the customer's Overview used the new one, so they could disagree.
- The Backups page and Backup storage say "No nightly backup has finished since backup storage was set up. The next one starts at …" until a night finishes. It said "has run", which was wrong while the first night was running.
- A website whose hosting account needs a check (`recovery_required`) is not promised a nightly backup. Its Overview says "No backup yet. The nightly backup skips this website until its hosting account is checked." An admin also gets "Its Settings tab says what to do." with a link. A customer gets "Only <host> can run that check."

## Fixed after the review against the Go server

The first unit (`2675a2e`, `fa39c05`, merged as `0f09cca`) compared each website's creation time with `last_nightly_started_at`. A read-only review against `internal/sitebackups`, `internal/api` and `internal/wizard` found that this was wrong in several cases. The fixes are `ea61e99`, `3355806` and `0c83966`, written test-first:

1. No time limit: if nights stopped, a website waited in neutral tone forever. Now it waits only while the nights are not late.
2. On the nights the clocks change, the reported start was up to an hour late, so a website made in between read as "not backed up yet". Now the real moment of the listing is stored.
3. A move's `created_at` is its job's start, but its hosting account can appear minutes later. A move started at 02:25 read as made before the night, and was called not backed up for a day. The flag never reads `created_at`.
4. Customer Home and the customer's Overview disagreed. Both now read the flag.
5. A customer could read a server-wide fact (`last_nightly_started_at`). It is gone from the website's backups answer.
6. Wording: "has run" became "has finished", and "the first one runs" became "the next one starts".
7. The field descriptions promised more than the server does. They were reworded.
8. A website that needs a check was promised a first nightly backup. It no longer is.
9. Test nits:
   - the five test accounts shared one ID, and the order check passed only by luck of the sort;
   - a comment claimed more than its check tested.

The fix also adds the `no_storage_night` marker. Without it, a server without backup storage would count every night as finished, and every website would wait forever. Setting up storage, or a night that finds it, clears the marker.

## What ran, and what it shows

**The built panel, driven in Chromium.** Root ran this on `0c83966`. It is `transcript.txt`: 444 passed, 0 failed, at 1440 and 390 px. Every API request got a stand-in answer shaped like the Go handlers above.

The proof covers five situations (`proof.mjs`, header):

- **fresh:** storage just set up, no night finished. The three websites without a backup wait and nothing is named. The page says no nightly backup has finished yet and when the next one starts.
- **night:** a night finished. The website made after it waits.
- **stopped:** the last night that finished began three days ago. Every website without a backup is named "no backup yet", including one made hours ago.
- **older:** a server without the new fields. The 48-hour rule applies, as before.
- **check:** a website that needs a check. No nightly backup is promised, and the page says what to do.

In every situation, the Backups page, both Homes and both Overviews name the same websites.

**The same proof on the first unit (`0f09cca`).** This is `transcript-pre-fix.txt`: 376 passed, 68 failed. All 68 are the new cases:

- the fresh wording;
- customer Home against the Overview;
- nights stopped;
- the website that needs a check.

**The first unit's own proof.** `proof-u01-first.mjs` and `transcript-u01-first.txt`: 282 passed, 0 failed, on the merged unit, rerun by root.

**Tests written first.**

- Go. `go-fail-first.txt` holds the first unit's failures and the fix's stages:
  - `TestWaitsFirstNightly`;
  - `TestNightsAreLateOnTheServersClock`;
  - `TestTheNightBeganWhenItWasListedOnTheNightsTheClocksChange` (01:30Z against 00:30Z and 01:00Z before the fix);
  - `TestAWebsiteThatAppearsAfterTheListingWaitsWhateverItsCreatedAt`;
  - the two no-storage tests;
  - the API tests.
- Panel. `node-fail-first.txt`: 15 changed tests failed against the first unit's panel code.

**Full checks** (`full-checks.txt`, on `0c83966`). Every check exited 0:

- typecheck;
- panel library tests: 896 passed;
- scripts tests: 99 passed;
- the public-repo guard;
- `git diff --check`;
- `go vet`;
- `go test` (62 packages ok; the 12 root-only tests are skipped, as they fail as root in this container on `main` too);
- the panel build;
- the Python suites.

## Not done here

- A brand-new panel on which no night has ever finished is never "late". If its first night never ends (for example, the broker's list never answers), websites wait in neutral tone. Not tested.
- A panel upgraded in the middle of a night records that night's start as its first listing after the upgrade, so later than the real start.
- Lateness on the nights the clocks change is not tested. Only UTC against UTC+4 is.
- A customer whose website needs a check and whose last backup failed is still told to run a backup now.
- Not run: the AlmaLinux 9 dev VM (the OpenSandbox expired on 2026-12-09), a real panel server or broker, a real nightly backup, and a person's review. Every panel answer here is a stand-in.
