# Certificate renewal: a served website, the main domain alone, and resume

Three server fixes in `internal/acme` and `internal/api`. A read of the Go
server for the website page's "certificate not renewed" notice (branch
`claude/ux-site-warnings`) found them. One unit, `u01-internal-acme`,
built them in its own worktree from `main` (`2fae06e`), one commit each:

- `c68b8b3`: **a website that is not served is not renewed until it is.**
  The renewal check now leaves a website alone while the web server does
  not serve it (its PHP is off, or its folder was changed), as the first
  certificate already did. An order then would end in a refused install,
  and a refused install holds the website back a week
  (`installRetryEvery`). Nothing is recorded for it. The panel logs once
  why it waits, and the first check after the website is served again
  renews it.
  - The panel's own certificate is renewed by a manager alongside, whose
    site never sets `Live` (`internal/panelcert`). A plain check on `Live`
    would have stopped it renewing (`before-1-panel-regression` in
    `before-after.txt`). `Alongside` now counts each of its sites as live.
- `c657637`: **an alias the authority refuses no longer stops the main
  domain renewing.**
  - Before, an expiring certificate with aliases fell back to the main
    domain alone only on a failed validation. A CAA record for another
    authority on one alias let the website's own certificate run out.
  - Now it falls back on any failure except three, where asking again
    cannot help: a rate limit, a refused install, and an authority that
    did not answer (`fallsBack`).
  - A new log line names the alias that stopped it and says that the
    aliases left out are served over http until a later check gets a
    certificate that names them.
- `78eb376`: **resuming a website asks for its certificate at once.**
  Resuming a website on its page now starts the same background refresh
  a domain change does, while the website is served. Before, the renewal
  check had skipped it while suspended, and the next check could be 12
  hours away.

None of the three touches the broker, sign-in, permissions, credentials
or cutover.

## What ran, and what it shows

All of these ran in this container as root, under `umask 022` and
`GOTOOLCHAIN=go1.27.1`.

- **Before and after** (`before-after.txt`): each new test failed before
  its fix and passes after it. That includes the panel's own certificate,
  which fails under the plain `Live` check.
- **The renewal loop, three checks** (`loop-transcript.txt`,
  `TestLoopTranscript`). The check runs as `Run` drives it, waiting the
  time it returns between checks. The issuer, the account service and the
  clock are fakes; no real certificate authority was used.
  1. `folder.example` is not served: one log line, and no order.
     `example.com`'s alias has a CAA record for another authority: the
     full order fails, the panel asks for `example.com` alone, and that
     certificate is installed. The next check is in 12 hours.
  2. Nothing changed.
  3. `folder.example`'s folder was put back, and its certificate is
     renewed.
- **Tests**: `go test ./...` skipping `TestRootOnly|TestNative` gave 62
  packages ok and none failing. The new acme and api tests passed 20 runs
  in 20. `go test -race` on acme and on the api's suspend, resume and
  domain tests passed. `go vet ./...` exit 0.
  - `TestResumingAWebsiteAsksForItsCertificate` covers the cases where
    the resume makes no refresh: a suspend, a resume of a website that is
    already active, and a resume with PHP off or a changed folder.

## Not done here

- Not run against a real certificate authority or Pebble, nor on the
  AlmaLinux 9 dev VM.
- The second check in the transcript still orders the full set while the
  alias fails: one failed order per check, as a waiting alias did before.
- A resume from the account page (`set-account-state`) does not ask yet.
- `internal/panelcert` could set `Live` on its own site. The `Alongside`
  wrapper is then redundant but harmless.
- Records written before this fix that say "refused install" still wait
  out the week from that refusal.
