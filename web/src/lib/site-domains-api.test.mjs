// Domains page client checks with synthetic sessions and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const hostURL = moduleURL(readFileSync(new URL("./your-host.ts", import.meta.url), "utf8"));
const host = await import(hostURL);
const dnsURL = moduleURL(readFileSync(new URL("./dns-help.ts", import.meta.url), "utf8").replace('"./your-host"', JSON.stringify(hostURL)));
const websitesURL = moduleURL(readFileSync(new URL("./websites-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL)));
const websites = await import(websitesURL);
const api = await import(moduleURL(readFileSync(new URL("./site-domains-api.ts", import.meta.url), "utf8").replace('"./dns-help"', JSON.stringify(dnsURL)).replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./your-host"', JSON.stringify(hostURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const detail = (change = {}) => ({
  $schema: "http://127.0.0.1/schemas/WebsiteDetail.json",
  account_id: accountId, username: "example", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-21T12:30:00Z" }, php_version: "8.3", wordpress_version: "7.1.5",
  url: "https://example.com/", admin_url: "https://example.com/wp-admin/", created_at: "2026-11-23T10:00:00Z", revision: 7, site_folder_changed: false, always_https: true,
  php_versions: ["8.3"], aliases: [{ name: "www.example.com", https: "on" }, { name: "nodns.example.com", https: "waiting_for_dns" }],
  redirect_count: 1, redirects: [{ from: "/old-page", to: "https://example.com/new-page", status: 301 }], ...change,
});
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-23T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("parsing keeps the domains contract and refuses anything else", () => {
  const site = api.parseSiteDomains(detail());
  assert.deepEqual(site.aliases, [{ name: "www.example.com", https: "on" }, { name: "nodns.example.com", https: "waiting_for_dns" }]);
  assert.deepEqual(site.redirects, [{ from: "/old-page", to: "https://example.com/new-page", status: 301 }]);
  assert.equal(site.redirect_count, 1);
  // The server could not read the redirects: the count says there are more.
  assert.equal(api.parseSiteDomains(detail({ redirect_count: 3, redirects: [] })).redirect_count, 3);
  for (const bad of [
    { aliases: null },
    { aliases: [{ name: "Bad Domain", https: "on" }] },
    { aliases: [{ name: "www.example.com", https: "maybe" }] },
    { redirects: [{ from: "/a", to: "javascript:alert(1)", status: 301 }] },
    { redirects: [{ from: "/a", to: "https://example.com/", status: 307 }] },
    { redirects: [{ from: "www.example.com", to: "https://example.com/path", status: 301 }] },
    { redirect_count: 0 },
    { revision: 0 },
    { account_id: "nope" },
    { always_https: undefined },
    { always_https: "false" },
    { always_https: 0 },
    { always_https: null },
  ]) assert.equal(api.parseSiteDomains(detail(bad)), undefined, JSON.stringify(bad));
  assert.equal(site.always_https, true);
  assert.equal(api.parseSiteDomains(detail({ always_https: false })).always_https, false);
});

// Finding 2: the tab says why a certificate is not renewed when the
// website's folder was changed, so it keeps site_folder_changed, which the
// server always sends (Website in internal/api/websites.go).
test("parsing keeps whether the website's folder was changed", () => {
  assert.equal(api.parseSiteDomains(detail()).site_folder_changed, false);
  assert.equal(api.parseSiteDomains(detail({ site_folder_changed: true })).site_folder_changed, true);
  for (const bad of [undefined, null, "true", 1]) {
    assert.equal(api.parseSiteDomains(detail({ site_folder_changed: bad })), undefined, JSON.stringify(bad));
  }
});

// Finding 1: with no certificate manager the server marks every alias its
// certificate does not cover "off" (websiteAliases in
// internal/api/websites_domains.go); that is the read's only sign of it.
test("certificates are not set up on this server when an alias says off", () => {
  const site = api.parseSiteDomains(detail());
  assert.equal(api.certificatesNotSetUp(site), false);
  assert.equal(api.certificatesNotSetUp({ ...site, aliases: [{ name: "www.example.com", https: "on" }, { name: "shop.example.com", https: "off" }] }), true);
  for (const https of ["on", "pending", "waiting_for_dns"]) assert.equal(api.certificatesNotSetUp({ ...site, aliases: [{ name: "www.example.com", https }] }), false, https);
  // Without aliases the read cannot tell.
  assert.equal(api.certificatesNotSetUp({ ...site, aliases: [] }), false);
});

// The server says whether it has a certificate manager
// (certificates_set_up, Website in internal/api/websites.go), the same for
// every website, so a website with no other domain is told too. A server
// before the field sends none: its aliases tell it, as above.
test("certificates not set up, as the server says it, with the aliases of an older server as the fallback", async () => {
  const site = api.parseSiteDomains(detail());
  assert.equal("certificates_set_up" in site, false, "an older server sends none");
  assert.equal(api.parseSiteDomains(detail({ certificates_set_up: false })).certificates_set_up, false);
  assert.equal(api.parseSiteDomains(detail({ certificates_set_up: true })).certificates_set_up, true);
  for (const bad of [null, "false", 0, 1, {}]) assert.equal(api.parseSiteDomains(detail({ certificates_set_up: bad })), undefined, JSON.stringify(bad));
  const off = api.parseSiteDomains(detail({ certificates_set_up: false, aliases: [] }));
  assert.equal(api.certificatesNotSetUp(off), true, "no alias, and the server says so");
  assert.equal(api.certificatesNotSetUp({ ...off, certificates_set_up: true, aliases: [{ name: "www.example.com", https: "off" }] }), false, "the server's word wins");
  assert.equal(api.certificatesNotSetUp({ ...site, aliases: [{ name: "www.example.com", https: "off" }] }), true, "an older server: its alias");
  // Always use HTTPS: no certificate, and none coming, for a website with no other domain.
  const now = new Date("2026-11-26T12:00:00Z");
  const none = { ...off, https: { on: false, not_after: "" } };
  const admin = api.alwaysHttps(none, now, true);
  assert.equal(admin.kind, "no-certificates-here");
  assert.equal(admin.why, "Certificates are not set up on this server, so the website has none and stays on http://.");
  const dns = await import(dnsURL);
  // The step in a sentence, then the installer's own step as the tab's
  // notice shows it: its command in a block of its own (SiteDomains.tsx).
  assert.equal(admin.next, "Set up certificates on this server.");
  assert.deepEqual(admin.install, dns.certificatesSetUp);
  // A customer's words name "your website's server", as its Home does.
  const customer = api.alwaysHttps(none, now, false, "HostLelo");
  assert.equal(customer.why, "Certificates are not set up on your website's server, so the website has none and stays on http://.");
  assert.equal(customer.next, "Only HostLelo (your host) can set up certificates on your website's server.");
  assert.equal(customer.install, undefined);
  // An expired certificate is not renewed either: no promise of a new one.
  const expired = { ...off, https: { on: true, not_after: "2026-11-20T00:00:00Z" } };
  const ended = api.alwaysHttps(expired, now, true);
  const changed = { ...expired, certificates_set_up: true, site_folder_changed: true };
  assert.match(api.alwaysHttps(changed, now, true).next, /Settings/);
  const blocked = api.alwaysHttps(changed, now, false, "HostLelo");
  assert.match(blocked.why, /public_html/);
  assert.match(blocked.next, /HostLelo/);
  assert.doesNotMatch(blocked.next, /Files/);
  assert.match(api.alwaysHttps(changed, now, false, "HostLelo", true).next, /Files.*HostLelo/);
  assert.doesNotMatch(api.alwaysHttps({ ...changed, certificates_set_up: false }, now, false, "HostLelo", true).next, /Files/);
  assert.doesNotMatch(blocked.next, /every few hours|Settings/);
  assert.equal(ended.kind, "expired");
  assert.equal(ended.why, "This website's certificate has expired, so visitors stay on http:// until a new one is in force. Certificates are not set up on this server, so the panel cannot renew it.");
  assert.equal(ended.next, "Set up certificates on this server.");
  assert.deepEqual(ended.install, dns.certificatesSetUp);
  const endedCustomer = api.alwaysHttps(expired, now, false);
  assert.equal(endedCustomer.why, "This website's certificate has expired, so visitors stay on http:// until a new one is in force. Certificates are not set up on your website's server, so the panel cannot renew it.");
  assert.equal(endedCustomer.next, host.onlyYourHostCan("set up certificates on your website's server"));
  assert.equal(endedCustomer.install, undefined);
  for (const words of [ended, endedCustomer]) assert.doesNotMatch(`${words.why} ${words.next}`, /every few hours|points at/);
  for (const words of [customer, endedCustomer]) assert.doesNotMatch(`${words.why} ${words.next}`, /this server/);
  assert.match(api.alwaysHttps({ ...expired, certificates_set_up: true }, now, true).next, /journalctl/);
  assert.equal(api.alwaysHttps({ ...expired, certificates_set_up: true }, now, true).install, undefined);
});

// The setting is the server's, so Home asks it of every website it lists
// (certificatesOffOn in dns-help.ts): one website's "off" alias tells it for
// a website without aliases too. The same rule as the Domains tab's.
test("Home reads certificates not set up by the Domains tab's rule, over every website", async () => {
  const dns = await import(dnsURL);
  const site = api.parseSiteDomains(detail());
  const states = ["on", "pending", "waiting_for_dns", "off"];
  for (const a of states) for (const b of states) {
    const one = { ...site, aliases: [{ name: "www.example.com", https: a }, { name: "shop.example.com", https: b }] };
    assert.equal(dns.certificatesOffOn([one]), api.certificatesNotSetUp(one), `${a} ${b}`);
    assert.equal(dns.certificatesOffOn([{ ...site, aliases: [] }, one]), api.certificatesNotSetUp(one), `with a website without aliases: ${a} ${b}`);
  }
  assert.equal(dns.certificatesOffOn([]), false);
  assert.equal(dns.certificatesOffOn([{ aliases: [] }, { aliases: [] }]), false, "no website has an alias: it cannot be told");
});

test("a changed folder blocks a first certificate too, unless setup needs attention first", () => {
  const site = api.parseSiteDomains(detail({ https: { on: false, not_after: "" }, site_folder_changed: true, certificates_set_up: true }));
  const admin = api.alwaysHttps(site, undefined, true);
  assert.equal(admin.kind, "no-certificate");
  assert.match(admin.why, /public_html/);
  assert.match(admin.next, /Settings/);
  const customer = api.alwaysHttps(site, undefined, false, "HostLelo");
  assert.match(customer.next, /HostLelo/);
  assert.doesNotMatch(customer.next, /Files|Settings|journalctl/);
  assert.match(api.alwaysHttps(site, undefined, false, "HostLelo", true).next, /Files.*HostLelo/);
  for (const certificates_set_up of [false, undefined]) {
    const off = { ...site, certificates_set_up, aliases: [{ name: "www.example.com", https: "off" }] };
    assert.equal(api.alwaysHttps(off).kind, "no-certificates-here");
    assert.equal(api.alwaysHttps(off, undefined, true).next, "Set up certificates on this server.");
  }
});

test("the Domains tab's not-renewed notice is told when certificates are off and when the folder changed", () => {
  const screen = readFileSync(new URL("../SiteDomains.tsx", import.meta.url), "utf8");
  const notice = /function RenewalMissed[^]*?\n}\n/.exec(screen)?.[0] ?? "";
  assert.ok(notice, "SiteDomains.tsx has RenewalMissed");
  assert.match(notice, /renewalNotice\(\{[^}]*certificatesOff: certificatesNotSetUp\(site\)/);
  assert.match(notice, /renewalNotice\(\{[^}]*folderChanged: site\.site_folder_changed/);
  assert.match(notice, /renewalNotice\(\{[^}]*address: addressFrom\(site\.point_to\)/);
  // A suspended website, or one that needs a check, is not renewed at all
  // (Run in internal/acme/acme.go skips an account that is not active), so
  // the notice is told the website's state.
  assert.match(notice, /renewalNotice\(\{[^}]*state: site\.state/);
  // A customer's step for a changed folder is Files when its login can
  // open Files (siteTab's needs, as Home links it), else its host.
  assert.match(notice, /renewalNotice\(\{[^}]*canFiles\b/);
  assert.match(screen, /const canFiles = siteTab\("files"\)\.needs\.every\(viewer\.can\)/);
  assert.match(notice, /go\?\.to === "files" && <Link to="\/websites\/sites\/\$accountId\/files"/);
  // Always use HTTPS reads certificates being off by the same rule.
  assert.match(readFileSync(new URL("./site-domains-api.ts", import.meta.url), "utf8"), /function alwaysHttps[^]*?if \(certificatesNotSetUp\(site\)\)/);
});

test("point_to is kept when the server names this server's address, and is optional", () => {
  assert.equal("point_to" in api.parseSiteDomains(detail()), false, "left out: the panel was not given a public address");
  assert.deepEqual(api.parseSiteDomains(detail({ point_to: { type: "A", address: "203.0.113.10" } })).point_to, { type: "A", address: "203.0.113.10" });
  assert.deepEqual(api.parseSiteDomains(detail({ point_to: { type: "AAAA", address: "2001:db8::10" } })).point_to, { type: "AAAA", address: "2001:db8::10" });
  for (const bad of [
    null, "203.0.113.10", [], {},
    { type: "A", address: "2001:db8::10" },
    { type: "AAAA", address: "203.0.113.10" },
    { type: "A", address: "203.0.113.256" },
    { type: "A", address: "203.0.113.010" },
    { type: "A", address: "203.0.113.10", extra: true },
    { type: "CNAME", address: "example.com" },
    { type: "AAAA", address: "2001:db8:::10" },
    { type: "AAAA", address: "<b>2001:db8::10</b>" },
  ]) assert.equal(api.parseSiteDomains(detail({ point_to: bad })), undefined, JSON.stringify(bad));
});

test("a domain is checked as the server checks it", () => {
  const site = api.parseSiteDomains(detail());
  assert.equal(api.checkDomain(" Shop.Example.com ", site), undefined);
  assert.equal(api.normalizeDomain(" Shop.Example.com "), "shop.example.com");
  for (const [value, part] of [
    ["", "Enter the domain"],
    ["localhost", "two or more parts"],
    ["192.0.2.1", "two or more parts"],
    ["*.example.com", "two or more parts"],
    ["a b.example.com", "two or more parts"],
    ["www.www.example.com", "two or more parts"],
    ["-x.example.com", "two or more parts"],
    ["example.com", "already this website's main domain"],
    ["www.example.com", "already a domain of this website"],
  ]) assert.match(api.checkDomain(value, site) ?? "", new RegExp(part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")), value);
  const full = { ...site, aliases: Array.from({ length: 15 }, (_, i) => ({ name: `a${i}.example.com`, https: "pending" })) };
  assert.match(api.checkDomain("b.example.com", full), /at most 15/);
});

test("the form hints' example domain never says www.www.", () => {
  assert.equal(api.exampleOtherDomain("example.com"), "www.example.com");
  assert.equal(api.exampleOtherDomain("shop.example.com"), "www.shop.example.com");
  // A site whose domain starts with www. gets the domain without it.
  assert.equal(api.exampleOtherDomain("www.example.com"), "example.com");
  assert.equal(api.exampleOtherDomain("www.shop.example.co.uk"), "shop.example.co.uk");
  // Nothing sensible is left without the www.: a plain example instead.
  assert.equal(api.exampleOtherDomain("www.example"), "example.net");
});

test("a redirect's source and target are checked, with no way into the server's config", () => {
  const site = api.parseSiteDomains(detail());
  assert.equal(api.redirectKind("/x"), "path");
  assert.equal(api.redirectKind("www.example.com"), "domain");
  assert.equal(api.checkRedirectFrom("/new/page_1.html", site), undefined);
  assert.equal(api.checkRedirectFrom("www.example.com", site), undefined);
  assert.match(api.checkRedirectFrom("/old-page", site), /already a redirect/);
  assert.match(api.checkRedirectFrom("/a.*", site), /must start with \//);
  assert.match(api.checkRedirectFrom("/.well-known/acme-challenge/x", site), /must start with \//);
  assert.match(api.checkRedirectFrom("other.example", site), /not a path or a domain of this website/);
  assert.equal(api.checkRedirectTo("https://example.org/new?x=1&y=2", "/a", site), undefined);
  assert.equal(api.checkRedirectTo("http://example.org:8080/", "/a", site), undefined);
  for (const to of [
    "https://example.com/\nRewriteRule .* - [F]", "https://example.com/ [R=302,L]", "https://example.com/$1",
    "https://example.com/%{HTTP_COOKIE}", "https://example.com/#x", "https://example.com/\"x", "javascript:alert(1)",
    "/relative", "//example.com/", "HTTPS://example.com/", "https://user@example.com/", "https://192.0.2.1/",
    "https://example.com:70000/", `https://example.com/${"a".repeat(260)}`,
  ]) assert.match(api.checkRedirectTo(to, "/a", site) ?? "", /must start with http/, to);
  assert.match(api.checkRedirectTo("https://www.example.com/a/", "/a", site), /loop/);
  assert.equal(api.checkRedirectTo("https://other.example/a", "/a", site), undefined);
  // A whole domain goes to another domain's address, its path kept.
  assert.equal(api.checkRedirectTo("https://example.com/", "www.example.com", site), undefined);
  assert.match(api.checkRedirectTo("https://example.com/start", "www.example.com", site), /give only the address/);
  assert.deepEqual(api.redirectBody(" WWW.example.com ", "https://example.com/", 302), { from: "www.example.com", to: "https://example.com", status: 302 });
  assert.deepEqual(api.redirectBody("/a/", "https://example.org/b/", 301), { from: "/a/", to: "https://example.org/b/", status: 301 });
});

test("each alias's HTTPS is said in words", () => {
  assert.equal(api.aliasHttps("on").label, "https");
  assert.match(api.aliasHttps("waiting_for_dns").detail, /DNS record/);
  assert.match(api.aliasHttps("pending").detail, /No certificate covers/);
  for (const state of ["waiting_for_dns", "pending"]) {
    assert.doesNotMatch(api.aliasHttps(state).detail, /every few hours|asking for one|few minutes/);
  }
  assert.match(api.aliasHttps("off").detail, /not set up/);
  const customer = api.aliasHttps("off", false, "HostLelo");
  assert.match(customer.detail, /not set up.*HostLelo/);
  assert.doesNotMatch(customer.detail, /this server/);
  assert.equal(api.statusLabel(301), "301, moved for good");
});

test("a change sends the revision with the session's CSRF token and reads the answer", async () => {
  const site = api.parseSiteDomains(detail());
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, method: init.method ?? "GET", body: init.body, csrf: init.headers["X-CSRF-Token"] });
    if (url === "/api/v1/session") return json(session);
    return json(detail({ revision: 8, aliases: [...detail().aliases, { name: "shop.example.com", https: "pending" }] }));
  }, async () => {
    const next = await api.addDomain(site, " Shop.Example.com ");
    assert.equal(next.revision, 8);
    assert.equal(next.aliases.at(-1).name, "shop.example.com");
  });
  assert.equal(calls[1].url, `/api/v1/websites/sites/${accountId}/domain-add`);
  assert.equal(calls[1].method, "POST");
  assert.equal(calls[1].csrf, "c".repeat(43));
  assert.deepEqual(JSON.parse(calls[1].body), { domain: "shop.example.com", expected_revision: 7 });

  calls.length = 0;
  await withFetch(async (url, init) => {
    calls.push({ url, body: init.body });
    return url === "/api/v1/session" ? json(session) : json(detail({ revision: 8 }));
  }, async () => {
    await api.addRedirect(site, "www.example.com", "https://example.com/", 301);
    await api.removeRedirect(site, "/old-page");
    await api.removeDomain(site, "nodns.example.com");
  });
  assert.deepEqual(calls.filter((c) => c.url !== "/api/v1/session").map((c) => [c.url.split("/").at(-1), JSON.parse(c.body)]), [
    ["redirect-add", { from: "www.example.com", to: "https://example.com", status: 301, expected_revision: 7 }],
    ["redirect-remove", { from: "/old-page", expected_revision: 7 }],
    ["domain-remove", { domain: "nodns.example.com", expected_revision: 7 }],
  ]);
});

test("a refusal says what happened, why and what next, with the request under Technical details", async () => {
  const site = api.parseSiteDomains(detail());
  await withFetch(async (url) => url === "/api/v1/session" ? json(session)
    : json({ title: "Conflict", status: 409, detail: "www.other.example already belongs to another website on this server, other.example.", errors: [{ message: "account service: domain belongs to another account" }] }, 409), async () => {
    await assert.rejects(api.addDomain(site, "www.other.example"), (error) => {
      assert.equal(error.message, "The domain was not added.");
      assert.match(error.why, /already belongs to another website/);
      assert.match(error.next, /Reload the page/);
      assert.match(error.technical, /returned HTTP 409 \(Conflict\); account service: domain belongs to another account; expected revision 7/);
      return true;
    });
  });
  // An answer in another form leaves the outcome unknown.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ odd: true }), async () => {
    await assert.rejects(api.removeDomain(site, "www.example.com"), (error) => error.message === "The panel could not confirm the change.");
  });
  // A signed-out session sends nothing.
  let posted = false;
  await withFetch(async (url) => { if (url !== "/api/v1/session") posted = true; return json({ authenticated: false }); }, async () => {
    await assert.rejects(api.addRedirect(site, "/a", "https://example.org/", 302), (error) => error.status === 401);
  });
  assert.equal(posted, false);
  await assert.rejects(api.getSiteDomains("../x"), (error) => error.status === 404);
});

test("Always use HTTPS says when the switch can change, why not, and what to do next", () => {
  const now = new Date("2026-11-26T12:00:00Z");
  const site = api.parseSiteDomains(detail());
  assert.deepEqual(api.alwaysHttps(site, now), { kind: "ready" });
  // A certificate with no date reads as in force, as the site list says.
  assert.equal(api.alwaysHttps({ ...site, https: { on: true, not_after: "" } }, now).kind, "ready");

  const none = api.alwaysHttps({ ...site, https: { on: false, not_after: "" } }, now);
  assert.equal(none.kind, "no-certificate");
  assert.match(none.why, /no certificate yet/);
  assert.match(none.next, /^Get a certificate on this page first: point example\.com at this server/);
  assert.match(none.next, /If no certificate comes within a day, contact your host\.$/);

  const expired = api.alwaysHttps({ ...site, https: { on: true, not_after: "2026-11-26T11:59:59Z" } }, now);
  assert.equal(expired.kind, "expired");
  assert.match(expired.why, /certificate has expired/);
  assert.match(expired.next, /example\.com still points at this server/);

  const noManager = api.alwaysHttps({ ...site, https: { on: false, not_after: "" }, aliases: [{ name: "www.example.com", https: "off" }] }, now);
  assert.equal(noManager.kind, "no-certificates-here");
  assert.equal(noManager.next, "Only your host can set up certificates on your website's server.");

  // A customer's suspended website: its host suspended it, and only its
  // host can resume it. Nothing sends the customer to Settings.
  const suspended = api.alwaysHttps({ ...site, state: "suspended" }, now);
  assert.equal(suspended.kind, "not-live");
  assert.equal(suspended.why, `This website was suspended by ${host.yourHost}, so its domains answer with an error page.`);
  assert.equal(suspended.next, host.onlyYourHostCan("resume it"));
  const review = api.alwaysHttps({ ...site, state: "recovery_required" }, now);
  assert.equal(review.kind, "not-live");
  assert.equal(review.next, "Only your host can run that check.");

  // Every state, as a customer reads it: one name for the host, and no
  // screen, command or log that only an admin has.
  const states = (admin) => [
    api.alwaysHttps({ ...site, https: { on: false, not_after: "" } }, now, admin),
    api.alwaysHttps({ ...site, https: { on: false, not_after: "" }, aliases: [{ name: "www.example.com", https: "off" }] }, now, admin),
    api.alwaysHttps({ ...site, state: "recovery_required" }, now, admin),
    api.alwaysHttps({ ...site, state: "suspended" }, now, admin),
    api.alwaysHttps({ ...site, https: { on: true, not_after: "2026-11-26T11:59:59Z" } }, now, admin),
  ];
  for (const state of states(false)) {
    assert.doesNotMatch(`${state.why} ${state.next}`, /whoever|Settings|Hosting accounts|install|journalctl|as root/i, state.kind);
  }
  for (const state of states(false).slice(0, 4)) assert.match(`${state.why} ${state.next}`, /your host/, state.kind);

  // An admin runs the server: never told to ask its host, but what to
  // check on the server and where.
  const forAdmin = states(true);
  for (const state of forAdmin) assert.doesNotMatch(`${state.why} ${state.next}`, /your host|whoever runs this server/i, state.kind);
  assert.match(forAdmin[0].next, /keep port 80 open.*journalctl -u sifruno \| grep acme$/);
  assert.equal(forAdmin[1].next, "Set up certificates on this server.");
  for (const state of [...forAdmin, ...states(false)]) assert.doesNotMatch(state.next, /every few hours|by itself|by themselves/);
  assert.match(states(false)[4].next, /contact your host/);
  assert.match(forAdmin[1].install.command, /^sudo bash \/usr\/local\/lib\/sifruno\/bin\/get\.sh .* --acme-email YOUR-ADDRESS$/);
  for (const state of states(false)) assert.equal(state.install, undefined, state.kind);
  assert.match(forAdmin[2].next, /Hosting accounts, under Advanced/);
  assert.equal(forAdmin[3].why, "This website is suspended, so its domains answer with an error page.");
  assert.equal(forAdmin[3].next, "Resume the website on its Settings page to change this.");

  assert.match(api.alwaysHttpsOutcome(site, now), /is on\. Visitors on http:\/\/ now go to https:\/\//);
  assert.match(api.alwaysHttpsOutcome({ ...site, https: { on: false, not_after: "" } }, now), /starts once a valid certificate is in force/);
  assert.match(api.alwaysHttpsOutcome({ ...site, always_https: false }, now), /is off/);
});

test("the switch sends exactly always_https and the revision, with the session's CSRF token", async () => {
  const site = api.parseSiteDomains(detail());
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, method: init.method ?? "GET", body: init.body, csrf: init.headers["X-CSRF-Token"] });
    if (url === "/api/v1/session") return json(session);
    return json(detail({ revision: 8, always_https: false }));
  }, async () => {
    const next = await api.setAlwaysHttps(site, false);
    assert.equal(next.always_https, false);
    assert.equal(next.revision, 8);
  });
  assert.deepEqual(calls.map((c) => `${c.method} ${c.url}`), ["GET /api/v1/session", `POST /api/v1/websites/sites/${accountId}/always-https`]);
  assert.equal(calls[1].csrf, "c".repeat(43));
  assert.deepEqual(JSON.parse(calls[1].body), { always_https: false, expected_revision: 7 });

  calls.length = 0;
  await withFetch(async (url, init) => {
    calls.push({ url, body: init.body });
    return url === "/api/v1/session" ? json(session) : json(detail({ revision: 8 }));
  }, async () => {
    assert.equal((await api.setAlwaysHttps(site, true)).always_https, true);
  });
  assert.deepEqual(JSON.parse(calls[1].body), { always_https: true, expected_revision: 7 });

  // An answer without the switch leaves the outcome unknown.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(detail({ always_https: undefined })), async () => {
    await assert.rejects(api.setAlwaysHttps(site, true), (error) => error.message === "The panel could not confirm the change." && /Reload the page/.test(error.next));
  });
});

test("a refused switch says what happened, why and what next; a 409 says the server's reason", async () => {
  const site = api.parseSiteDomains(detail());
  const stale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
  const suspended = "This website is suspended, so Always use HTTPS cannot change. Whoever runs this server can resume it.";
  // The server's reason is the why, for both readers: a suspended website
  // says so, and a customer reads its host where the server hands the step
  // to whoever runs it. Only the request and the revision are technical.
  for (const [said, customer] of [[stale, stale], [suspended, "This website is suspended, so Always use HTTPS cannot change. HostLelo (your host) can resume it."]]) {
    await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail: said }, 409), async () => {
      await assert.rejects(api.setAlwaysHttps(site, false), (error) => {
        assert.equal(error.status, 409);
        assert.equal(error.message, "Always use HTTPS did not change.");
        assert.equal(error.why, said);
        assert.equal(host.serverWordsForCustomer(error.why, "HostLelo"), customer);
        assert.equal(error.next, "The page has read the website again and shows it as it is now.");
        assert.equal(error.customerNext, undefined, "one next step for both readers");
        assert.doesNotMatch(error.technical, /the server said/);
        assert.match(error.technical, /always-https returned HTTP 409 \(Conflict\); expected revision 7$/);
        return true;
      });
    });
  }
  // A 409 without the server's words: the panel's own reason.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409 }, 409), async () => {
    await assert.rejects(api.setAlwaysHttps(site, false), (error) => {
      assert.match(error.why, /changed after the page read it, or another change to it was still running, so nothing changed/);
      assert.match(error.next, /^The page has read the website again and shows it as it is now\. Check the switch/);
      return true;
    });
  });
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Unprocessable Entity", status: 422, detail: "always_https must be true or false." }, 422), async () => {
    await assert.rejects(api.setAlwaysHttps(site, true), (error) => {
      assert.equal(error.why, "always_https must be true or false.");
      assert.match(error.next, /try again/);
      assert.doesNotMatch(error.technical, /the server said/);
      return true;
    });
  });
  // Another change's 409 keeps the server's words.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail: stale }, 409), async () => {
    await assert.rejects(api.removeDomain(site, "www.example.com"), (error) => error.why === stale && /Reload the page/.test(error.next));
  });
  // A signed-out session sends nothing.
  let posted = false;
  await withFetch(async (url) => { if (url !== "/api/v1/session") posted = true; return json({ authenticated: false }); }, async () => {
    await assert.rejects(api.setAlwaysHttps(site, false), (error) => error.status === 401);
  });
  assert.equal(posted, false);
});

test("a certificate copied from the old server says so, with its date", () => {
  const copied = api.parseSiteDomains(detail({ https: { on: true, not_after: "2027-02-22T15:44:09Z", source: "copied" } }));
  assert.deepEqual(copied.https, { on: true, not_after: "2027-02-22T15:44:09Z", source: "copied" });
  const said = api.certificateOrigin(copied, "en-GB");
  assert.equal(said, "Copied from the old server when the website moved here. Expiry date: 22 Feb 2027.");
  // Any other certificate, or none, has no such line.
  assert.equal(api.certificateOrigin(api.parseSiteDomains(detail()), "en-GB"), undefined);
  assert.equal(api.parseSiteDomains(detail()).https.source, undefined);
  assert.equal(api.certificateOrigin(api.parseSiteDomains(detail({ https: { on: false, not_after: "", source: "copied" } })), "en-GB"), undefined);
  for (const source of ["", "lets_encrypt", 1, null]) {
    assert.equal(api.parseSiteDomains(detail({ https: { on: true, not_after: "2027-02-22T15:44:09Z", source } })), undefined, JSON.stringify(source));
  }
});

// Finding 6: the copied certificate's line and the not-renewed notice name
// one certificate on one tab, so they say one day: the reader's, as
// dayLabel (websites-api.ts) gives it. 03:00 UTC on 22 December is still 21
// December in Los Angeles. Run this file with TZ=America/Los_Angeles too.
test("a copied certificate's day is the reader's day, as the not-renewed notice says it", () => {
  const before = process.env.TZ;
  process.env.TZ = "America/Los_Angeles";
  try {
    const copied = api.parseSiteDomains(detail({ https: { on: true, not_after: "2026-12-22T03:00:00Z", source: "copied" } }));
    const day = websites.dayLabel(copied.https.not_after, "en-US");
    assert.equal(day, "Dec 21, 2026", "the reader's day in Los Angeles");
    const said = api.certificateOrigin(copied, "en-US");
    assert.equal(said, `Copied from the old server when the website moved here. Expiry date: ${day}.`);
    // And the same day as the screen's notice, which formats with dayLabel.
    assert.match(readFileSync(new URL("../SiteDomains.tsx", import.meta.url), "utf8"), /renewalNotice\(\{ domain: site\.domain, day: dayLabel\(missed\.until\)/);
  } finally {
    if (before === undefined) delete process.env.TZ; else process.env.TZ = before;
  }
});

// What only an admin can do: look at the server, its services and its logs.
const adminSteps = /Sifruno|this server|server's load|service log|different versions/;

test("a failed server: the admin's step names the server, and a customer's own step does not", async () => {
  const site = api.parseSiteDomains(detail());
  // HTTP 503 without the server's words: the internal name is technical only.
  await withFetch(async () => json({}, 503), async () => {
    await assert.rejects(api.getSiteDomains(accountId), (error) => {
      assert.equal(error.why, "A part of the server that this needs is not available right now.");
      assert.match(error.technical, /returned HTTP 503; .*account service/);
      assert.equal(error.next, "Try again in a minute. If it keeps failing, check the Sifruno services on this server.");
      assert.equal(error.customerNext, "Try again in a minute.");
      return true;
    });
  });
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({}, 503), async () => {
    await assert.rejects(api.addDomain(site, "new.example.com"), (error) => {
      assert.match(error.next, /^Reload the page to see the website as it is now before you try again\. If it keeps failing, check the Sifruno services on this server\.$/);
      assert.equal(error.customerNext, "Reload the page to see the website as it is now before you try again.");
      return true;
    });
  });
  await withFetch(async () => json({}, 500), async () => {
    await assert.rejects(api.getSiteDomains(accountId), (error) => /check the Sifruno service log\.$/.test(error.next) && error.customerNext === "Try again.");
  });
  await withFetch(async () => { throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.getSiteDomains(accountId), (error) => error.status === 0 && /Check that Sifruno is running/.test(error.next) && error.customerNext === "Check that this computer is online, then try again.");
  });
  await withFetch(async () => json({ nothing: true }), async () => {
    await assert.rejects(api.getSiteDomains(accountId), (error) => /different versions/.test(error.next) && error.customerNext === "Reload the page.");
  });
});

test("a switch that cannot reach the server gives the admin its step and a customer its own", async () => {
  const site = api.parseSiteDomains(detail());
  // The session read before the change fails: nothing was sent.
  await withFetch(async () => { throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.setAlwaysHttps(site, true), (error) => {
      assert.equal(error.status, 0);
      assert.equal(error.message, "Always use HTTPS did not change.");
      assert.equal(error.why, "The panel could not reach its server.");
      assert.equal(error.next, "Check that Sifruno is running and this computer is online, then try again.");
      assert.equal(error.customerNext, "Check that this computer is online, then try again.");
      assert.match(error.technical, /GET \/api\/v1\/session: network error/);
      return true;
    });
  });
  // The change itself loses its answer: it may still finish, for both readers.
  await withFetch(async (url) => { if (url === "/api/v1/session") return json(session); throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.setAlwaysHttps(site, true), (error) => {
      assert.equal(error.message, "The panel could not confirm the change.");
      assert.match(error.why, /lost its connection .* The change may still finish\./);
      assert.doesNotMatch(`${error.next} ${error.customerNext}`, adminSteps);
      return true;
    });
  });
});

test("a customer's own step never names the server, and a step for the person's own mistake suits both", async () => {
  for (const status of [400, 415, 500, 502, 503, 504]) {
    await withFetch(async () => json({}, status), async () => {
      await assert.rejects(api.getSiteDomains(accountId), (error) => {
        assert.equal(typeof error.customerNext, "string", `HTTP ${status}`);
        assert.doesNotMatch(error.customerNext, adminSteps, `HTTP ${status}`);
        return true;
      });
    });
  }
  for (const status of [401, 403, 404, 409, 422, 429]) {
    await withFetch(async () => json({}, status), async () => {
      await assert.rejects(api.getSiteDomains(accountId), (error) => {
        assert.equal(error.customerNext, undefined, `HTTP ${status}: one step for both readers`);
        assert.doesNotMatch(error.next, adminSteps, `HTTP ${status}`);
        return true;
      });
    });
  }
});

test("Always use HTTPS names the host in a customer's words when a name is set", () => {
  const now = new Date("2026-11-26T12:00:00Z");
  const site = api.parseSiteDomains(detail());
  const cases = [{ ...site, state: "suspended" }, { ...site, state: "recovery_required" }, { ...site, https: { on: false, not_after: "" } },
    { ...site, https: { on: false, not_after: "" }, aliases: [{ name: "www.example.com", https: "off" }] }];
  for (const c of cases) {
    const plain = api.alwaysHttps(c, now);
    const named = api.alwaysHttps(c, now, false, "HostLelo");
    assert.match(`${plain.why} ${plain.next}`, /your host/);
    assert.deepEqual(named, { ...plain, why: plain.why.replaceAll("your host", "HostLelo (your host)"), next: plain.next.replaceAll("your host", "HostLelo (your host)") });
    // An admin reads its own steps, name or not.
    assert.deepEqual(api.alwaysHttps(c, now, true, "HostLelo"), api.alwaysHttps(c, now, true));
  }
});

test("a website with a temporary certificate says browsers warn about it and when the real one comes", () => {
  const temporary = api.parseSiteDomains(detail({ https: { on: false, not_after: "", temporary: true }, certificates_set_up: true }));
  assert.deepEqual(temporary.https, { on: false, not_after: "", temporary: true });
  assert.equal(api.certificateOrigin(temporary),
    "https works here with a temporary certificate that browsers warn about. The real one comes by itself after the domain points here.");
  const off = api.parseSiteDomains(detail({ https: { on: false, not_after: "", temporary: true }, certificates_set_up: false }));
  assert.equal(api.certificateOrigin(off),
    "https works here with a temporary certificate that browsers warn about. No real one replaces it, because certificates are not set up here.");
  assert.doesNotMatch(api.alwaysHttps(off).why, /stays on http/);
  assert.match(api.alwaysHttps(off).why, /so the website has none and visitors are not sent to https:\/\/\.$/);
  assert.equal(api.parseSiteDomains(detail({ https: { on: false, not_after: "", temporary: "yes" } })), undefined);
});
