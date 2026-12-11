# The SFTP guide no longer tells an admin about "your host"

On a website's Files tab, the SFTP guide's app steps said, for every reader,
"type the one your host gave you" (FileZilla), "change it only if your host
gave you another" (WinSCP), "Another port from your host" (Cyberduck and the
terminal). An admin is the host, so those steps were wrong for an admin.

The app steps now say the same true thing to both readers: "If this server's
SSH uses another port, type that one." The Port line above the steps already
differs by reader. An admin reads "If SSH was moved to another port on this
server, give that one instead", and a customer reads "ask your host which port
to use". That line is unchanged.

The earlier-proofs run after the plain-words batch (#90) found this:
`docs/proofs/ux-flows-a/u03-website-page/website-page-proof.mjs` failed its
check "the admin is not told about "your host"" on the admin's Files tab, 4
times. The text came in with the SFTP guide (ux-customer-help, #88).

## The two older proofs, brought up to date

- `ux-flows-a/u03-website-page/website-page-proof.mjs`: the Port line has
  been always shown, in the SFTP guide, since ux-customer-help. The proof
  clicked a `<details>` that no longer exists and stopped there. It now reads
  the line and checks its current words.
- `ux-flows-a/u02-admin-lists/u02-proof.mjs`: the shell asks for the host's
  contact (`GET /api/v1/host-contact`, ux-customer-help), and the proof's
  stand-in did not answer it. That showed as 10 "unexpected request" failures.
  The stand-in now answers with no contact set.

## Evidence

All three runs were made in this container against `vite preview` of this
branch's build, with stand-in API answers in the browser. There was no panel
server, no account service and no dev VM.

| Proof | Result | Transcript |
|---|---|---|
| website-page (ux-flows-a/u03) | 500 PASS, 0 FAIL | `website-page-transcript.txt` |
| SFTP guide (ux-customer-help/u02) | 242 passed, 0 failed | `sftp-guide-transcript.txt` |
| admin lists (ux-flows-a/u02) | 232 passed, 0 failed | `admin-lists-transcript.txt` |

The same runs on main before this change (ec8fcd9, with the plain-words
batch) gave these results:

- website-page: 488 PASS and 4 FAIL, the four "your host" checks above. The
  run then stopped at the old port `<details>`.
- admin lists: 222 passed and 10 failed, all `GET /api/v1/host-contact`.

Screenshots:

- `admin-files-1440.png`: the admin's Files tab. FileZilla's step 3 reads
  "Port: leave it empty for the usual port, 22. If this server's SSH uses
  another port, type that one."
- `customer-terminal-390.png`: a customer's terminal steps at 390 px. They
  read "If this server's SSH uses another port, add -P and the port."

`web/src/lib/sftp-guide.test.mjs` also checks that no app's steps say "your
host".

Not run: the dev VM and a real SFTP client.
