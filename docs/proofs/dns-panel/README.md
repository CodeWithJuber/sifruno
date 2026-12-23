# DNS zone section on Domains and SSL (#159, part 3b)

`proof.mjs` opens a website's Domains and SSL tab as an admin at 1440 and
390 px wide and drives the DNS zone section: turning DNS hosting on, the
not-ready state (no public `--dns-ip`), adding an MX record (first refused
in the form, then sent), a change refused because the zone changed, removing
a record, and turning hosting off.

Evidence: `transcript.txt`, 42 PASS and 0 FAIL, with the screenshots in
`shots/`. The panel was built from this branch and served by `vite preview`
in the `mcr.microsoft.com/playwright:v1.66.0-noble` image.

What this does not show: every `/api/` answer is a stand-in shaped like
`internal/api/website_dns.go`, so no panel server, broker or PowerDNS ran.
The Go handler is covered by `internal/api/website_dns_test.go` and the
broker by `internal/hostaccounts/dns_test.go`. The run on the AlmaLinux 9
dev VM with a real PowerDNS is still to do (#159, part 4).
