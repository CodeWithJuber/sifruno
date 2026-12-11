# Point a domain at this server (ux-plain-words, u01)

A website's Domains and SSL tab said "Points to: This server's public IP
address" and never gave the address, so a person had to find it on their
own before their domain could reach the website. Now:

- a website's read carries `point_to` (record type A or AAAA, and the
  address) when the panel was given a public address with `--dns-ip`. It
  is left out for loopback, private, unspecified, link-local, shared,
  multicast and reserved addresses, the same rule as the installer's
  `public_ip_literal`, so the panel never names an address visitors
  cannot reach;
- the Main domain's card sits under Domains and starts open while the
  website has no certificate of its own or its www is waiting for DNS. It
  lists the records to set: the domain, and www when it is one of the
  website's domains, each name and address with its own Copy button;
- then where to set them, the record of the other type with the same
  name, that a change takes a few hours, and a short email check (an MX
  record that names the domain, or an alias of it, sends new email here)
  with a link to the Email page;
- without an address the card says the panel does not know it. An admin
  is told to run `install.sh` again with `--public-ip`; a customer is told
  to ask their host, by name when the host has one;
- the end of New website shows the same card for the new website.

**Rules, in tests.** `web/src/lib/dns-help.test.mjs` covers every state
(IPv4, IPv6, unknown, unread, loading; customer and admin; host named or
not; with and without www). `site-domains-api.test.mjs` refuses a
`point_to` in any other form. In Go, `websites_domains_test.go` and
`websites_test.go` check that an admin's read, the website's own
customer's read and a domain change carry it for a public address and
leave it out for the others.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node point-domain-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
Every `/api/` request is answered in the browser with synthetic JSON. No
panel server, root broker or dev VM is involved, and **no DNS was
changed or looked up**. Addresses are from the documentation ranges
203.0.113.0/24 and 2001:db8::/32.

- the unit's build: 247 PASS, 0 FAIL;
- on this branch, with the other two units and root's changes:
  `integrated-transcript.txt`, 247 PASS, 0 FAIL.

The checks cover, as an admin and as a customer, at 390 and 1440 px: the
records for an IPv4 and an IPv6 address, the unknown address (each
reader's next step), a refused clipboard, the email check's link, that a
customer makes no request the route table refuses, and no horizontal
scroll.

Screenshots from the run on this branch:
`domains-customer-390-ipv4.png`, `domains-customer-1440-ipv6.png`,
`domains-admin-1440-unknown.png` and `new-website-admin-1440-ipv4.png`.
In the long 390 px screenshot the sticky header is drawn part way down:
that is how a full-page screenshot places a sticky element, not the page.

Not run: a real server, real DNS, the AlmaLinux 9 dev VM.
