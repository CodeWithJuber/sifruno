# Alerts: what needs attention, sent to one webhook (ux-alerts, u01)

Two kinds of proof.

**The server, in Go tests** (`internal/alerts/*_test.go`,
`internal/api/alerts_test.go`), run with
`go test ./internal/alerts/ ./internal/hostcontact/ ./internal/api/ -race -count=1 -skip 'TestRootOnly|TestNative'`:

- the three checks: a disk volume 85% full or more, a certificate that
  ends within 14 days or has ended, a last backup that failed; only
  active websites made by the wizard are looked at (`TestDiskCheck`,
  `TestCertificateCheck`, `TestBackupCheck`, `TestAccountWebsites`);
- the evaluator sends one message when something starts needing
  attention and one when it is resolved, and nothing in between; nothing
  while alerts are off; a failed delivery is tried again at the next run;
  a source that cannot be read keeps its earlier findings; a changed
  address is told what needs attention now (`TestEvaluator…`, `TestSendTest`,
  `TestRunStops`);
- the sender: HTTPS only, no redirect followed, a 10-second limit, the
  answer read up to 4 KiB and dropped; loopback, link-local, multicast
  and the cloud metadata addresses outside link-local (`fd00:ec2::254`,
  `fd20:ce::254`, `100.100.100.200`) are refused when the connection is
  made, so a name that resolves to one is refused too (`TestDelivery…`,
  `TestAllowedIP`);
- one delivery end to end to a local HTTPS test server
  (`TestDeliveryEndToEnd`);
- the store: a 0600 file in a 0700 folder; the webhook address must be
  an `https://` URL without a user name or password; a damaged file is
  kept and not overwritten; of 16 saves at once each either wins its
  revision or is told it is stale (`TestStore…`, `TestWebhookShape`,
  `TestDamagedFileIsKept`, `TestConcurrentSaves`);
- the three routes through `api.New`: an admin reads, saves and sends a
  test; a customer and an admin viewing as a customer are refused (403);
  no session is 401; a valid API token is refused; a save or a test
  without the CSRF header or from another origin is refused; a stale
  save is 409 and changes nothing; a body with an unknown key is
  refused; a test with no address saved is 422; no store is 503; a
  damaged file is 503 and is not overwritten (`TestAlerts…`). The answer
  never carries the address, only whether one is saved and its host
  name.

Two changes made at integration each have a test that fails without it:
with `store.go` and `deliver.go` put back as the unit left them,
`TestAllowedIP` (on `fd00:ec2::254`) and
`TestEvaluatorTellsANewAddressWhatNeedsAttention` fail.

The unit's agent also ran the route tests with the new block in the
request gate turned off: seven of the eight fail. That run was not
repeated at integration.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node alerts-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept. No panel server, root
broker or dev VM is involved, and no message leaves the browser.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 159 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 159 PASS, 0 FAIL, 0 page errors.

The checks cover, at 390 and 1440 px:

- Settings shows Alerts after Your business: what needs attention now,
  each with a link to the screen that fixes it, or "Nothing needs
  attention" with when it was last checked;
- after a save the address field is gone and the page holds the address
  nowhere (text, attributes, inputs): only its host name shows, with
  Replace and Remove;
- a save sends exactly `enabled`, `expected_revision` and, only when it
  was typed or removed, `webhook`, with the CSRF header; an address that
  is not `https://` is named under the field before anything is sent;
- a stale save changes nothing and offers to load what is saved now;
- "Send a test alert" says in words whether it arrived, and why not when
  it did not;
- when the settings cannot be read it says why, with the file's path
  under Technical details, and the rest of Settings still shows;
- an admin viewing as a customer gets no Alerts section, and the page
  asks its routes for nothing;
- nothing overflows the page.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `alerts-findings-390.png`: three findings with their links.
- `alerts-fine-390.png`: nothing needs attention.
- `alerts-saved-1440.png`: after a save, the host name only.
- `alerts-stale-390.png`: someone else saved first.
- `alerts-test-refused-390.png`: a test the receiver did not accept.
- `viewing-as-settings-1440.png`: an admin viewing as a customer.

Changed at integration:

- the sender also refuses the three cloud metadata addresses that are not
  link-local (AWS over IPv6, Google Compute Engine over IPv6, Alibaba
  Cloud), each taken from its provider's own documentation;
- a changed address is told everything that needs attention at the next
  run, where it used to hear only of changes after it was saved;
- times are written in the panel's date style ("Dec 11, 2026, 2:45 AM").

Not run: the dev VM and its QA scripts, the real `sifruno` binary with
its evaluator on a state folder, a real webhook receiver on the internet
(a chat service or an on-call tool), dark theme, right-to-left layout
and a screen reader.

For the maintainer:

- the package, the routes and the two integration fixes are four commits
  marked "needs human review": the sender is the panel's first outbound
  request to an address an admin types;
- private network addresses (10/8, 172.16/12, 192.168/16, fc00::/7 other
  than the two metadata addresses) are allowed on purpose, for a chat
  server the host runs itself. An admin can therefore make the panel POST
  a fixed JSON body to a host on the server's own network, and sees only
  whether it answered 2xx;
- the findings show on Settings only. Showing them on the admin's Home is
  a follow-up, and so is navigation inside Settings, which is now long;
- an API token cannot read the findings. A monitoring system that wants
  them would need the read route added to the token areas.
