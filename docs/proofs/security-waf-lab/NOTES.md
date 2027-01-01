# Web application firewall lab: notes

Evidence (seen): transcript.txt, from `bash docs/proofs/security-waf-lab/run.sh <work>`
in the Sifruno build container (Ubuntu 24.04.5, not AlmaLinux) at 2027-01-01T13:26Z,
with the official AlmaLinux 9 packages openlitespeed 1.9.6-2 and ols-modsecurity
1.9.6-1 (libmodsecurity 3.0.18), OWASP CRS 4.32.0 (the release's minimal
tarball) and the CRS WordPress exclusion plugin 1.2.0 (the tag's archive),
each checked against the SHA-256 in run.sh. The server's module block and
each vhost's are the bytes olsweb renders (internal/olsweb/waf.go,
testdata/golden/waf); the base file is scripts/install/waf/sifruno-waf.conf
unchanged.

What it shows:

- Request bodies are inspected. With `SecRequestBodyAccess On` and the JSON
  body processor rule in sifruno-waf.conf, an SQL injection in a form body,
  a JSON body and a multipart body is refused with 403 like one in the query
  string (rule 942100, then 949110). The forum report that CRS misses request
  bodies on OpenLiteSpeed matches a config without those lines.
- Block refuses with 403; Detect only (`SecRuleEngine DetectionOnly`) lets
  every request through with 200 and logs the same rules, one native record
  each, with "ModSecurity: Warning." messages and no "Access denied" line.
- `modsecurity off` in one vhost turns the firewall off for that website only.
- `SecRuleRemoveById` with four IDs on one line in one vhost leaves those
  rules out for that website only; the others still refuse.
- The WordPress exclusion plugin: off for every website by sifruno-waf.conf,
  kept on where the vhost removes rule 9507099. WordPress's sign-in with
  `pwd=<script>` passes there and is refused on the plain website.
- The module block in an included file (conf/sifruno.conf) loads the rule
  set; a changed `SecRuleEngine` line takes effect at a graceful restart
  (SIGUSR1), as the panel's apply does.
- The audit log opens in a folder only root may enter (0700): OpenLiteSpeed
  opens it before it drops to the worker user.
- Two attacks never reach the module: a path that climbs above the root
  (`invalid decoded request URI`) and Shellshock in a header (OpenLiteSpeed's
  own CVE-2014-6271 check) get 400 from OpenLiteSpeed itself, with the
  firewall off too.
- At paranoia level 1 the rule set does not look for a shell command in the
  User-Agent, nor for `; /bin/cat /etc/passwd` in the Referer (rules 932161,
  932237 and 932239 are paranoia level 2 and up). `|whoami` in the Referer
  (932340) and a shell command in a cookie are refused.

Found on the way (earlier runs, same container, transcripts not kept as proof):

- A `SecAuditLog` line in a vhost's rules stopped that website's requests from
  being logged anywhere, in its own file or the server's. So the audit log is
  the server's only, and a website's entries are told apart by host name.
- `SecAuditLogParts ABHZ` writes the request's headers, cookies included. AHZ
  keeps the host name and the address and leaves the headers out.

`openlitespeed -t` printed [ERROR] lines in the lab only, for its missing
`share/autoindex` folder and `/dev/shm/ols` (the namespace has neither); none
is about the module or a Sifruno line.

Not run: AlmaLinux 9 with SELinux enforcing, lsphp and a real WordPress (the
dev VM proof `security-waf` does), the Panel helper reading and rotating the
real log under OpenLiteSpeed (its file handling is tested on real files as
root in `internal/hostaccounts/firewall_linux_test.go`, its parsing on this
lab's records in `testdata/waf`), HTTP/2 and HTTP/3, and paranoia levels
above 1.

## After the second review (limits.sh)

`limits.sh` runs after the lab above, in the same kind of namespace, with
one website, limits.test, in Block mode and the application answering 200
(or 404, 500, 403 for some paths). Numbers from transcript.txt:

- Only requests a rule matched are logged. An application's 404, 500 and
  403 and a missing static file, with no rule matched: no record.
- What one request writes: one SQL injection in the query, 1766 bytes (3
  messages); 5 matching arguments, 7879 bytes (10 messages). From 7
  arguments the anomaly score is over 100 and rule 200031 drops the
  messages: 121 bytes for 7, 9, 10, 20 and 1000 matching arguments (the
  1000 are an 817,889-byte body, checked in 682 ms), and 121 bytes for 10
  arguments of 20,000 characters each.
- The server's error log: OpenLiteSpeed writes each rule message there at
  INFO. At the package's logLevel DEBUG it grew 935,801 bytes for the
  1000-argument request; at NOTICE, 0 bytes. install.sh --waf sets NOTICE.
- Large bodies, the SQL injection at the end: JSON and form bodies of 0.5,
  1.3 and 5 MB got 200 clean and 403 with the attack (about 0.2, 0.57 and
  2.25 s to check; the attack's record 4.7 KB). Over the 8 MiB limit (10 MB)
  both got 200 and no record: the limit is ProcessPartial, so a body is not
  refused for its size, and what comes after the limit is not checked. A
  broken JSON body still got 400 (rule 200002, 951 bytes).
- Known limit: the 1001st argument is not checked (an attack there: 200).
- What the raw log keeps (the `[data ...]` lines): the matched value, such
  as `ARGS:pwd: hunter2' OR '1'='1`, a cookie's value, and an
  Authorization or Proxy-Authorization header's value, up to 200
  characters. Newlines in a value are written as `\x0a`, so a value cannot
  start a record: 11 A and 11 Z boundaries for 11 requests, and none of the
  written "---FAKEFAKE---A--" lines starts a line. A path can copy a
  message's fields inside the same line; the Panel helper's reader takes
  only a line with exactly one field run and the record's host name. The
  Go tests read these records (`audit-limits.modsec`) and check that the
  panel gets `[hidden]` for each of those values.
- phpMyAdmin's and webmail's vhosts: with the installer's `waf_off_block`,
  an SQL injection got 200 there and 403 on limits.test; with no module
  block for the server, and with mod_security.so moved away and the server
  stopped and started, the vhost still answered 200 and no [ERROR] line
  named the module. (OpenLiteSpeed still listed mod_security among its
  modules after the .so was moved: it did not need the file to start.)

Decisions, with the reasons:

- F2, the events: the Panel helper keeps them, per website (the last 50)
  and for the server (the last 100), inside 16 MiB, rather than reading
  the log's end at each look. So one noisy website cannot push another's
  matches out, and a look costs a read of what the log gained only.
- F9, parallel reads: one feed lock, so one read at a time, and a read
  less than 3 s old answers again. A semaphore of 2 would let a second
  read of the same bytes run for nothing.
- Rotation: the Panel helper copies the log to `audit.log.1` and empties it
  at 16 MiB (it looks every 10 s); logrotate stays as a backstop at
  maxsize 20M, weekly, four kept.
- F5: the placeholder is `[hidden]`; names with pass, pwd, secret, token,
  key, auth, sess, cookie, csrf, xsrf, nonce, otp, credential, signature,
  jwt, bearer, private, card, cvv, cvc or iban in them count, in a query
  string too. The raw file is left as libmodsecurity writes it: root's
  alone.
- F4: the firewall is off in phpMyAdmin and webmail. Their forms carry SQL
  and HTML by design, they have their own sign-in, and no customer has a
  Protection page for them to switch rules off.
- F7: "Customers may change the firewall on their websites" is on by
  default, so servers that had the firewall keep what customers could do.

## The panel's screens, rendered locally (`ui/`)

`ui/look.mjs` ran the real panel binary and the built pages in this container,
signed in through the sign-in form, and answered the firewall's and one
website's API routes with stand-ins (`page.route`); no Panel helper, web
server or rule set was behind them. Seen, in headless Chrome, on 2027-01-01:

- Security: the firewall off, turned on (the switch), then Block chosen; each
  change says what it did. Four matched requests, the website named on each,
  one without a website (an address as host name), and one that matched so
  many rules that the log kept none: no rule, no status badge. The list
  says only recent matches are shown; the raw request is left to right.
  "Customers may change the firewall on their websites" turned off says so.
- The firewall on with its files missing: Security says it protects no
  website, with the next step; the switch can still turn it off, the mode
  cannot change.
- A website whose setting the one looking may not change: read-only, with
  a note.
- A WordPress website's Protection page: 949110 (a score rule) refused at the
  field; `941100 942110` switched off together; one switched on again; the
  WordPress exclusions turned off.
- At 1440 and 390 px, light and dark, left to right and right to left, the
  page never scrolled sideways. Eight of the 32 screenshots are kept here
  (22 checks passed).
- No page error.

This shows the screens, not the firewall: the dev VM proof `security-waf`
does that with the Panel helper, OpenLiteSpeed and a real WordPress.
