# Web application firewall lab: notes

Evidence (seen): transcript.txt, from `bash docs/proofs/security-waf-lab/run.sh <work>`
in the Sifruno build container (Ubuntu 24.04.5, not AlmaLinux) at 2027-01-01T11:14Z,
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
  every request through with 200 and logs the same rules, one JSON line each,
  with `secrules_engine` "DetectionOnly".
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
dev VM proof `security-waf` does), rotation of the audit log, a body larger
than its limits (1 MiB without files, 12.5 MiB with; read up to them and passed on), HTTP/2 and HTTP/3, and paranoia levels above 1.

## The panel's screens, rendered locally (`ui/`)

`ui/look.mjs` ran the real panel binary and the built pages in this container,
signed in through the sign-in form, and answered the firewall's and one
website's API routes with stand-ins (`page.route`); no Panel helper, web
server or rule set was behind them. Seen, in headless Chrome, on 2027-01-01:

- Security: the firewall off, turned on (the switch), then Block chosen; each
  change says what it did. Three matched requests, the website named on each,
  one without a website (an address as host name).
- A WordPress website's Protection page: 949110 (a score rule) refused at the
  field; `941100 942110` switched off together; one switched on again; the
  WordPress exclusions turned off.
- At 1440 and 390 px, light and dark, left to right and right to left, the
  page never scrolled sideways. Five of the 16 screenshots are kept here.
- No page error.

This shows the screens, not the firewall: the dev VM proof `security-waf`
does that with the Panel helper, OpenLiteSpeed and a real WordPress.
