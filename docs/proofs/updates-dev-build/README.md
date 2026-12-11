# A development build is not offered an older release as an update

A server that runs a build made from source (a development build) was
told "Update available" for any published release. A build of `main`
far ahead of v0.1.0 was offered v0.1.0, and **Update now** would have
installed it over the build. A build's commit cannot be ordered against
a release tag without asking GitHub, so the Updates page now:

- says that this server runs a development build and that Sifruno
  cannot tell whether a release is newer or older than it, with the
  build and commit under Technical details;
- calls no release an update for it (`update_available` is false);
- offers the latest release as its own, secondary choice, **Install vX
  instead**, when the API says `release_installable`. Its question says
  that the release replaces this build and may be older than it, and
  what the restart does.

The API refuses that install (409, with what happened, why and what to
do) unless the request says `replace_development_build: true`, which the
page sends only from that question. A server that runs a release is
unchanged: a newer release is an update, and anything else is refused.
A build that does not say which version it is is treated the same way,
and the refusal says so in words.

**Rules, in Go tests** (`internal/api/updates_test.go`, run with
`go test ./internal/api/`): the report for a development build, a build
of unknown version, a release install and no release found; the POST
without the field, with it set to false, with a value that is not true
or false, with it for a release that is not the latest, and with it on
a release install; the wording of the refusal for a development build
and for a build of unknown version. **In node tests**
(`web/src/lib/updates-api.test.mjs`): the report's new field and the
combinations it refuses, and the request body with and without the
field.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node dev-build-proof.mjs <origin> <out-dir>` with `NODE_PATH` set to
where Playwright is installed. The script answers every `/api/` request
in the browser with synthetic JSON. No panel server, root broker or dev
VM is involved, and nothing was installed. The shell's own reads that
the stand-in does not answer (platform, server, services, host contact)
get a 404; the transcript lists them, and the browser's "Failed to load
resource" line for each is not counted as a page error.

Result: `transcript.txt`, **52 PASS, 0 FAIL**, at 1440 and 390 px:

- **A development build with v0.1.0 found:** no "Update available" and
  no Update now; the plain explanation; the commit only under Technical
  details, closed; **Install v0.1.0 instead** as an outline button, with
  its label as one line; the question's words and the safe button
  focused; Not now sends nothing; confirming sends exactly
  `{"tag":"v0.1.0","replace_development_build":true}` with the CSRF
  header, and the page follows the install.
- **The server refuses it** (409): the page says what happened, why and
  what to do, with the request's detail under Technical details.
- **A release install with v0.2.0 found:** unchanged. Update now is the
  main button, there is no development-build text, the question is as
  before, and the request is exactly `{"tag":"v0.2.0"}`.
- No sideways scrolling, and no page or console errors, in every view.

Screenshots: `a1-development-build-390.png`,
`a1-development-build-1440.png`, `a3-confirm-390.png`,
`a5-refused-390.png`, `b1-release-available-1440.png`.

## Found while proving

The first build put the tag in the button as a separate item of the
button's flex row, so it read "Install  v0.1.0  instead" with wide gaps.
The label is now one run of text, and the check compares it exactly.

## Not run

- No real server, panel server, root broker or dev VM; no release was
  downloaded or installed.
- The command-line update (`docs/installation.md`, "Update Sifruno") is
  unchanged and was not run.
- A screen reader, a touch device, the dark theme and a right-to-left
  language were not tried.
