// Home's Get started list: each step's state, status and button from what
// the API reports. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
// get-started.ts takes the words for a customer's host from your-host.ts,
// and the installer's step and whether certificates are set up from
// dns-help.ts, as the Domains tab and Home say them.
const hostURL = moduleURL(read("./your-host.ts"));
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const dns = await import(dnsURL);
const gs = await import(moduleURL(read("./get-started.ts").replace('"./your-host"', JSON.stringify(hostURL)).replaceAll('"./dns-help"', JSON.stringify(dnsURL))));

const id = (n) => n.toString(16).padStart(32, "0");
const site = (change = {}) => ({
  account_id: id(1), username: "example", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-01T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://example.com/", admin_url: "https://example.com/wp-admin/", created_at: "2026-11-27T00:00:00Z", revision: 3,
  site_folder_changed: false, aliases: [], redirect_count: 0, ...change,
});
const storage = (change = {}) => ({
  ready: true, public_key: "ssh-ed25519 AAAA sifruno-backup", configured: true, target: null, password_saved: true,
  nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null, ...change,
});
const drill = (passed, change = {}) => ({ account_id: id(1), domain: "example.com", passed, checked_at: "2026-11-27T00:22:00Z", files: 10, message: "", ...change });
const backup = { kind: "backup", status: "succeeded", started_at: "2026-11-27T02:30:00Z", finished_at: "2026-11-27T02:31:00Z", actor: "scheduler", message: "Backed up." };
const migration = (gate) => ({ source: id(9), source_host: "old.example.net", source_user: "root", tier: "", php_source: "", wordpress: true, databases: [], database_users: [],
  tables: [], notes: [], verify: null, gate, accepted: null, address: "", dns: [], key_removed: false, activity: [] });
const job = (change = {}) => ({ id: id(7), kind: "migration", domain: "shop.example", username: "shop", php_version: "", state: "running", steps: [],
  error: null, result: null, actor: "", created_at: "2026-11-27T00:00:00Z", updated_at: "2026-11-27T00:00:00Z", migration: migration("closed"), ...change });
const login = (change = {}) => ({ username: "bakery", websites: [id(1)], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z", ...change });
const day = (iso) => iso.slice(0, 10);

const ok = (data) => ({ data });
const origin = "https://panel.example.com:8443";

test("the panel's address: trusted, no name, wrong place, name without a certificate", () => {
  const done = gs.panelAddressStep(ok({ available: true, address: origin }), origin);
  assert.equal(done.state, "done");
  assert.match(done.status, /panel\.example\.com:8443 with a certificate browsers trust/);
  assert.equal(done.action, undefined);

  const none = gs.panelAddressStep(ok({ available: false, detail: "no name" }), "http://127.0.0.1:8080");
  assert.equal(none.state, "todo");
  assert.equal(none.action.kind, "how");
  // The installer again, as the guide runs it (dns-help.ts): the get.sh on
  // the server, with the options it was installed with, the name and an
  // address the admin reads; never ./install.sh, which a server installed
  // the main way does not have, nor an address Let's Encrypt refuses.
  const install = none.action.lines.filter((line) => typeof line !== "string");
  assert.deepEqual(install, [dns.panelNameSetUp]);
  assert.match(install[0].command, /^sudo bash \/usr\/local\/lib\/sifruno\/bin\/get\.sh --version RELEASE -- OPTIONS --panel-host PANEL-NAME --acme-email YOUR-ADDRESS$/);
  assert.doesNotMatch(JSON.stringify(none.action.lines), /\.\/install\.sh|you@example\.com|as root/);

  const elsewhere = gs.panelAddressStep(ok({ available: false, address: origin }), "http://127.0.0.1:8080");
  assert.equal(elsewhere.state, "todo");
  assert.deepEqual(elsewhere.action, { kind: "address", label: "Open panel.example.com:8443", href: `${origin}/` });

  const untrusted = gs.panelAddressStep(ok({ available: false, address: origin }), "https://PANEL.example.com:8443");
  assert.equal(untrusted.state, "waiting");
  assert.match(untrusted.status, /certificate is not in place yet/);
  assert.equal(untrusted.action.kind, "how");
  assert.ok(untrusted.action.lines.some((line) => line.includes("journalctl -u sifruno")));
});

test("a step the panel could not read says so and offers nothing", () => {
  const loading = gs.firstWebsiteStep({ loading: true });
  assert.deepEqual([loading.state, loading.status, loading.action], ["unknown", "Checking…", undefined]);
  const failed = gs.customerLoginStep({ error: "Your sign-in has ended." });
  assert.equal(failed.state, "unknown");
  assert.match(failed.status, /could not check this: Your sign-in has ended\./);
});

test("the first website", () => {
  const empty = gs.firstWebsiteStep(ok([]));
  assert.equal(empty.state, "todo");
  assert.deepEqual(empty.action, { kind: "page", label: "Create a website", to: "/websites/new" });
  const two = gs.firstWebsiteStep(ok([site(), site({ account_id: id(2), domain: "two.example" })]));
  assert.equal(two.state, "done");
  assert.equal(two.status, "2 websites on this server.");
});

test("moving a website is optional and follows the latest move", () => {
  const none = gs.moveWebsiteStep(ok([{ ...job(), kind: "wordpress", migration: null }]));
  assert.equal(none.optional, true);
  assert.equal(none.state, "todo");
  assert.deepEqual(none.action, { kind: "page", label: "Move a website", to: "/websites/move" });

  const running = gs.moveWebsiteStep(ok([job()]));
  assert.equal(running.state, "todo");
  assert.match(running.status, /shop\.example is being moved/);
  assert.equal(running.action.to, `/websites/move/${id(7)}`);

  const failed = gs.moveWebsiteStep(ok([job({ state: "failed" })]));
  assert.match(failed.status, /stopped/);

  const ready = gs.moveWebsiteStep(ok([job({ id: id(8), migration: migration("open") }), job({ state: "succeeded", migration: migration("ready") })]));
  assert.equal(ready.state, "done");
  assert.equal(ready.action.to, `/websites/move/${id(7)}`);
});

test("backups: storage, password, restore test", () => {
  const sites = ok([site()]);
  const none = gs.backupsStep(ok(storage({ configured: false })), sites, day);
  assert.equal(none.state, "todo");
  assert.deepEqual(none.action, { kind: "page", label: "Set up backup storage", to: "/server/backups" });

  const unsaved = gs.backupsStep(ok(storage({ password_saved: false })), sites, day);
  assert.equal(unsaved.state, "todo");
  assert.deepEqual(unsaved.action, { kind: "page", label: "Save the backup password", to: "/server/backups" });

  const untested = gs.backupsStep(ok(storage()), sites, day);
  assert.equal(untested.state, "todo");
  assert.deepEqual(untested.action, { kind: "page", label: "Open site backups", to: `/websites/sites/${id(1)}/backups` });
  assert.doesNotMatch(untested.status, /every night/);
  assert.match(untested.status, /Back up now.*listed.*Test a restore/);

  const failed = gs.backupsStep(ok(storage({ last_drill: drill(false) })), sites, day);
  assert.equal(failed.state, "todo");
  assert.deepEqual(failed.action, { kind: "page", label: "See why it failed", to: "/server/backups" });

  const passed = gs.backupsStep(ok(storage({ last_drill: drill(true) })), sites, day);
  assert.equal(passed.state, "done");
  assert.match(passed.status, /restore test passed on 2026-11-27 for example\.com/);
  assert.equal(passed.action, undefined);
});

test("backups: prefer an eligible website with a successful backup, but check what is still listed", () => {
  const sites = [
    site({ state: "partly_deleted" }),
    site({ account_id: id(2), state: "recovery_required", last_backup: backup }),
    site({ account_id: id(3), waits_first_nightly: true }),
    site({ account_id: id(4), last_backup: { ...backup, status: "failed" } }),
    site({ account_id: id(5), domain: "shop.example", state: "suspended", last_backup: backup }),
  ];
  const step = gs.backupsStep(ok(storage()), ok(sites), day);
  assert.equal(step.state, "todo");
  assert.equal(step.action.to, `/websites/sites/${id(5)}/backups`);
  assert.match(step.status, /shop\.example/);
  assert.match(step.status, /if .*listed/i);
  assert.match(step.status, /Test a restore/);
  assert.match(step.status, /Back up now/);
});

test("backups: an older website list can use the storage summary only for a matching eligible account", () => {
  const summary = { status: "succeeded", finished_at: backup.finished_at, actor: "scheduler", reason: "", next: "", technical: "" };
  const websites = [2, 3, 4].map((n) => ({ ...summary, account_id: id(n), domain: `site${n}.example` }));
  const sites = [site(), site({ account_id: id(3), state: "recovery_required" }), site({ account_id: id(4), domain: "site4.example" })];
  const step = gs.backupsStep(ok(storage({ websites })), ok(sites), day);
  assert.equal(step.action.to, `/websites/sites/${id(4)}/backups`);
  assert.match(step.status, /site4\.example/);
});

test("backups: without a successful record, show how to make a backup before testing", () => {
  for (const change of [{}, { waits_first_nightly: false }, { last_backup: { ...backup, status: "failed" } }]) {
    const sites = [site({ state: "recovery_required" }), site({ account_id: id(2), domain: "new.example", ...change })];
    const step = gs.backupsStep(ok(storage()), ok(sites), day);
    assert.equal(step.state, "todo");
    assert.equal(step.action.to, `/websites/sites/${id(2)}/backups`);
    assert.doesNotMatch(step.action.label, /Test a restore/i);
    assert.match(step.status, /new\.example/);
    assert.match(step.status, /Back up now.*Test a restore/);
    assert.doesNotMatch(step.status, /no backups? (exist|available)|every night|02:30/i);
  }
  const waiting = gs.backupsStep(ok(storage()), ok([site({ waits_first_nightly: true })]), day);
  assert.match(waiting.status, /every night at 02:30 \(UTC\)/);
  assert.match(waiting.status, /Back up now/);
  assert.match(waiting.status, /listed.*Test a restore/i);
});

test("backups: distinguish no websites, blocked accounts and a missing backup program", () => {
  const noSites = gs.backupsStep(ok(storage()), ok([]), day);
  assert.equal(noSites.state, "waiting");
  assert.equal(noSites.action.to, "/websites/new");

  const blocked = gs.backupsStep(ok(storage()), ok(["partly_deleted", "recovery_required", "unknown"].map((state, i) => site({ account_id: id(i), state }))), day);
  assert.equal(blocked.state, "todo");
  assert.equal(blocked.action.to, "/websites");
  assert.match(blocked.status, /active or suspended/);

  const unavailable = gs.backupsStep(ok(storage({ ready: false })), ok([site({ last_backup: backup })]), day);
  assert.equal(unavailable.state, "todo");
  assert.equal(unavailable.action.to, "/server/backups");
  assert.match(unavailable.status, /backup program/i);
});

test("backups: unread website or storage data is not an empty website list", () => {
  for (const reading of [{ loading: true }, { error: "Timed out." }]) {
    for (const step of [gs.backupsStep(ok(storage()), reading), gs.backupsStep(reading, ok([site()]))]) {
      assert.equal(step.state, "unknown");
      assert.equal(step.action, undefined);
      assert.match(step.status, reading.error ? /Timed out/ : /Checking/);
    }
  }
});

test("backups: a failed test opens the server's explanation even if the tested website was removed", () => {
  const failed = ok(storage({ last_drill: drill(false) }));
  for (const sites of [ok([site()]), ok([site({ account_id: id(2) })]), ok([]), { error: "Timed out." }]) {
    const step = gs.backupsStep(failed, sites, day);
    assert.equal(step.state, "todo");
    assert.equal(step.action.to, "/server/backups");
    assert.match(step.status, /example\.com.*failed/);
    assert.match(step.status, /Last restore test/);
  }
});

test("backups: a passing test completes the step without claiming every website is backed up", () => {
  const passed = ok(storage({ last_drill: drill(true) }));
  for (const sites of [ok([site(), site({ account_id: id(2), state: "recovery_required" })]), { loading: true }]) {
    const step = gs.backupsStep(passed, sites, day);
    assert.equal(step.state, "done");
    assert.equal(step.action, undefined);
    assert.match(step.status, /restore test passed on 2026-11-27/);
    assert.doesNotMatch(step.status, /every website/i);
  }
});

test("customer logins: none, waiting, expired, set up", () => {
  const none = gs.customerLoginStep(ok({ items: [], capacity: 500 }));
  assert.deepEqual([none.state, none.action.label, none.action.to], ["todo", "Give a customer a login", "/customers"]);
  const waiting = gs.customerLoginStep(ok({ items: [login({ setup: "pending" })], capacity: 500 }));
  assert.equal(waiting.state, "waiting");
  assert.match(waiting.status, /Waiting for bakery/);
  const expired = gs.customerLoginStep(ok({ items: [login({ setup: "expired" })], capacity: 500 }));
  assert.equal(expired.action.label, "Make a new setup link");
  const off = gs.customerLoginStep(ok({ items: [login({ disabled: true })], capacity: 500 }));
  assert.equal(off.state, "todo");
  const done = gs.customerLoginStep(ok({ items: [login(), login({ username: "florist" })], capacity: 500 }));
  assert.equal(done.state, "done");
  assert.equal(done.status, "2 customer logins are set up.");
});

test("Always use HTTPS: after a certificate, every certified site on", () => {
  const none = gs.alwaysHttpsStep(ok([]));
  assert.equal(none.state, "waiting");
  const noCert = gs.alwaysHttpsStep(ok([site({ https: { on: false, not_after: "" } })]));
  assert.equal(noCert.state, "waiting");
  assert.equal(noCert.action.to, `/websites/sites/${id(1)}/domains`);
  const off = gs.alwaysHttpsStep(ok([site(), site({ account_id: id(2), domain: "plain.example", always_https: false })]));
  assert.deepEqual([off.state, off.action.label, off.action.to], ["todo", "Turn it on", `/websites/sites/${id(2)}/domains`]);
  assert.match(off.status, /plain\.example still answers on plain http/);
  const old = gs.alwaysHttpsStep(ok([site({ always_https: undefined })]));
  assert.equal(old.state, "unknown");
  const done = gs.alwaysHttpsStep(ok([site(), site({ account_id: id(2), https: { on: false, not_after: "" } }), site({ account_id: id(3), state: "suspended", always_https: false })]));
  assert.equal(done.state, "done");
  assert.equal(done.status, "1 website sends visitors to https://. 1 website follows once its certificate comes.");
  // The server says certificates are set up: as before.
  assert.deepEqual(gs.alwaysHttpsStep(ok([site({ certificates_set_up: true }), site({ account_id: id(2), https: { on: false, not_after: "" }, certificates_set_up: true })])).status, done.status);
});

// Certificates not set up on this server (certificates_set_up false, or on
// an older server an alias that says off: certificatesOffOn in
// dns-help.ts, the rule Home's own items use): a website without a
// certificate gets none, so the step is not done and never says one comes.
// It opens that website's Domains and SSL page, which shows the installer's
// step.
test("Always use HTTPS while certificates are not set up: a website without one gets none, and the step says so", () => {
  const off = { certificates_set_up: false };
  const noCert = { https: { on: false, not_after: "" } };
  const one = gs.alwaysHttpsStep(ok([site({ ...noCert, ...off })]));
  assert.equal(one.state, "todo");
  assert.equal(one.status, "No website has a certificate. Certificates are not set up on this server, so the panel cannot get one.");
  assert.ok(one.status.endsWith(dns.certificatesOffNone()));
  assert.deepEqual(one.action, { kind: "page", label: "Open Domains and SSL", to: `/websites/sites/${id(1)}/domains` });
  const two = gs.alwaysHttpsStep(ok([site({ ...noCert, ...off }), site({ account_id: id(2), ...noCert, ...off })]));
  assert.equal(two.status, "No website has a certificate. Certificates are not set up on this server, so the panel cannot get any.");
  // Some have one: they send visitors to https://, and the rest get none.
  const some = gs.alwaysHttpsStep(ok([site(off), site({ account_id: id(2), domain: "bare.example", ...noCert, ...off }), site({ account_id: id(3), state: "suspended", always_https: false, ...off })]));
  assert.equal(some.state, "todo");
  assert.equal(some.status, "1 website sends visitors to https://. 1 website has no certificate. Certificates are not set up on this server, so the panel cannot get one.");
  assert.deepEqual(some.action, { kind: "page", label: "Open Domains and SSL", to: `/websites/sites/${id(2)}/domains` });
  const many = gs.alwaysHttpsStep(ok([site(off), site({ account_id: id(2), ...noCert, ...off }), site({ account_id: id(4), ...noCert, ...off })]));
  assert.equal(many.status, "1 website sends visitors to https://. 2 websites have no certificate. Certificates are not set up on this server, so the panel cannot get any.");
  // An older server: any website's alias that says off tells it for all.
  const older = gs.alwaysHttpsStep(ok([site({ aliases: [{ name: "www.example.com", https: "off" }] }), site({ account_id: id(2), domain: "bare.example", ...noCert })]));
  assert.deepEqual([older.state, older.status], [some.state, some.status]);
  // Every certified website on, and none without: done, as before.
  assert.equal(gs.alwaysHttpsStep(ok([site(off)])).state, "done");
  // A website that still answers on plain http:// is the step to take first.
  assert.equal(gs.alwaysHttpsStep(ok([site({ ...off, always_https: false }), site({ account_id: id(2), ...noCert, ...off })])).status, "example.com still answers on plain http://.");
  for (const step of [one, two, some, many, older]) assert.doesNotMatch(step.status, /once its certificate comes|by itself|points at/);
});

test("progress counts the required steps, and the next step is the first one the owner can act on", () => {
  const fresh = gs.getStartedSteps({
    address: ok({ available: false }), websites: ok([]), jobs: ok([]), backups: ok(storage({ configured: false })),
    customers: ok({ items: [], capacity: 500 }), origin: "http://127.0.0.1:8080", day,
  });
  assert.deepEqual(fresh.map((s) => s.id), ["panel-address", "first-website", "move-website", "backups", "customer-login", "always-https"]);
  assert.deepEqual(gs.getStartedProgress(fresh), { done: 0, total: 5, complete: false });
  // The panel's name needs the server, so its "how" is not the next button.
  assert.equal(gs.nextStep(fresh), "first-website");

  const ready = gs.getStartedSteps({
    address: ok({ available: true, address: origin }), websites: ok([site()]), jobs: ok([]), backups: ok(storage({ last_drill: drill(true) })),
    customers: ok({ items: [login()], capacity: 500 }), origin, day,
  });
  // Complete without the optional move; then the move is the next step.
  assert.deepEqual(gs.getStartedProgress(ready), { done: 5, total: 5, complete: true });
  assert.equal(gs.nextStep(ready), "move-website");
});

test("a customer's login, or an admin viewing as one, gets no steps", () => {
  // The same server state that gives the admin six steps.
  const state = {
    address: ok({ available: false }), websites: ok([]), jobs: ok([]), backups: ok(storage({ configured: false })),
    customers: ok({ items: [], capacity: 500 }), origin: "http://127.0.0.1:8080", day,
  };
  assert.equal(gs.getStartedSteps(state).length, 6);
  assert.equal(gs.getStartedSteps({ ...state, restricted: false }).length, 6);
  const none = gs.getStartedSteps({ ...state, restricted: true });
  assert.deepEqual(none, []);
  // No step, so no button that leads to a screen only the admin can open.
  assert.equal(gs.nextStep(none), undefined);
  assert.deepEqual(gs.getStartedProgress(none), { done: 0, total: 0, complete: true });
  // Sources a customer is refused do not turn into steps either.
  const refused = { error: "Your login cannot use this part of the panel." };
  assert.deepEqual(gs.getStartedSteps({ ...state, jobs: refused, backups: refused, customers: refused, restricted: true }), []);
});

test("the note beside a setup link and Open phpMyAdmin follows the panel's certificate", () => {
  const trusted = { available: true, address: origin };
  assert.equal(gs.panelTrustNote(trusted, origin, "setup-link"), undefined);
  assert.equal(gs.panelTrustNote(trusted, origin, "phpmyadmin"), undefined);

  // At the name without a trusted certificate: both warn, and say what the
  // browser shows and where the next step is.
  const untrusted = { available: false, address: origin, detail: "Passkeys need a certificate browsers trust." };
  const link = gs.panelTrustNote(untrusted, origin, "setup-link");
  assert.equal(link.state, "untrusted");
  assert.match(link.what, /panel\.example\.com:8443/);
  assert.match(link.what, /Your connection is not private/);
  assert.match(link.next, /Give the panel its own address/);
  const pma = gs.panelTrustNote(untrusted, origin, "phpmyadmin");
  assert.equal(pma.state, "untrusted");
  assert.match(pma.what, /phpMyAdmin/);
  assert.match(pma.next, /Get started/);
  // A customer cannot act on Get started: it is told who can, in the words
  // the panel uses for a customer's host, and is not sent to Get started.
  const customer = gs.panelTrustNote(untrusted, origin, "phpmyadmin", false);
  assert.equal(customer.next, "Ask your host to give the panel a certificate browsers trust.");
  assert.doesNotMatch(customer.next, /Get started|hosting provider|whoever runs/);
  const customerElsewhere = gs.panelTrustNote(untrusted, "http://127.0.0.1:8080", "phpmyadmin", false);
  assert.equal(customerElsewhere.next, "Ask your host to give the panel a certificate browsers trust.");

  // No name: the link cannot be opened safely; phpMyAdmin is not served.
  const none = { available: false, detail: "no name" };
  assert.equal(gs.panelTrustNote(none, "http://127.0.0.1:8080", "setup-link").state, "no-name");
  assert.equal(gs.panelTrustNote(none, "http://127.0.0.1:8080", "phpmyadmin"), undefined);

  // Opened elsewhere (through an SSH tunnel): it cannot tell, and says so.
  // A person a customer adds: the customer cannot change the panel's address.
  for (const [status, at] of [[none, "http://127.0.0.1:8080"], [untrusted, origin], [untrusted, "http://127.0.0.1:8080"]]) {
    const theirs = gs.panelTrustNote(status, at, "person-link", false, "Example Hosting");
    assert.doesNotMatch(Object.values(theirs).join(" "), /[Yy]our customer|Get started/);
    assert.match(theirs.next, /[Aa]sk Example Hosting \(your host\) to give the panel/);
    assert.doesNotMatch(Object.values(gs.panelTrustNote(status, at, "person-link", true)).join(" "), /[Yy]our customer/);
  }

  const elsewhere = gs.panelTrustNote(untrusted, "http://127.0.0.1:8080", "setup-link");
  assert.equal(elsewhere.state, "unknown");
  assert.equal(elsewhere.href, `${origin}/`);
  assert.equal(gs.panelTrustNote(untrusted, "http://127.0.0.1:8080", "phpmyadmin").state, "unknown");
});

test("a customer's note names the host when a name is set", () => {
  const untrusted = { available: false, address: origin, detail: "Passkeys need a certificate browsers trust." };
  assert.equal(gs.panelTrustNote(untrusted, origin, "phpmyadmin", false, "HostLelo").next, "Ask HostLelo (your host) to give the panel a certificate browsers trust.");
  assert.equal(gs.panelTrustNote(untrusted, origin, "phpmyadmin", false, "").next, "Ask your host to give the panel a certificate browsers trust.");
  // The admin's step is its own, name or not.
  assert.equal(gs.panelTrustNote(untrusted, origin, "phpmyadmin", true, "HostLelo").next, gs.panelTrustNote(untrusted, origin, "phpmyadmin").next);
});
