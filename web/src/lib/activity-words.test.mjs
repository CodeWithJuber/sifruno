// The Activity page's words: who, what, how it ended, what it was about,
// the search, and the times, with synthetic entries; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./activity-words.ts", import.meta.url), "utf8");
const aw = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const siteId = "a".repeat(32);
const gone = "b".repeat(32);
const domains = new Map([[siteId, "bakery.example.com"]]);
const entry = (over = {}) => ({ id: 1, at: "2026-12-11T12:00:00Z", actor: "local-operator", token: false, operation: "set-website-state", method: "POST", route: "/api/v1/websites/sites/{account_id}/state", ids: { account_id: siteId }, variant: "", status: 200, count: 1, since: "2026-12-11T12:00:00Z", skipped: 0, ...over });

test("who made a change, in a person's words", () => {
  assert.equal(aw.who(entry()), "Admin");
  assert.equal(aw.who(entry({ actor: "customer:bakery" })), "Customer bakery");
  assert.equal(aw.who(entry({ actor: "automatic" })), "Automatic deploy");
  assert.equal(aw.who(entry({ actor: "admin:local-operator as customer:bakery" })), "Admin, viewing as bakery");
  assert.equal(aw.who(entry({ actor: "admin:jev as customer:bakery" })), "Admin jev, viewing as bakery");
  assert.equal(aw.who(entry({ actor: "admin:local-operator as customer:bakery", access_key: true })), "Access key, viewing as bakery");
  assert.equal(aw.who(entry({ actor: "admin:jev" })), "Admin jev");
  assert.equal(aw.who(entry({ actor: "admin:admin" })), "Admin");
  assert.equal(aw.who(entry({ actor: "local-operator", admin: "admin" })), "Admin");
  assert.equal(aw.who(entry({ token: true })), "An API token");
  // "An API token" only when a token acted as the admin; otherwise the actor.
  assert.equal(aw.who(entry({ token: true, actor: "customer:bakery" })), "Customer bakery");
  assert.equal(aw.who(entry({ actor: "something-new" })), "something-new");
});

test("what was done comes from the table, else the method and path", () => {
  assert.equal(aw.what(entry()), "Suspended or resumed a website");
  assert.equal(aw.what(entry({ operation: "operator-create-customer" })), "Created a customer login");
  assert.equal(aw.what(entry({ operation: "save-alerts" })), "Changed the alert settings");
  assert.equal(aw.what(entry({ operation: "brand-new-thing", method: "POST", route: "/api/v1/new/{id}" })), "POST /api/v1/new/{id}");
  assert.equal(aw.what(entry({ operation: "toString", method: "POST", route: "/x" })), "POST /x");
  assert.equal(aw.known(entry()), true);
  assert.equal(aw.known(entry({ operation: "brand-new-thing" })), false);
  // Every sentence reads as a sentence: a capital, no full stop, no internal name.
  for (const [op, sentence] of Object.entries(aw.sentences)) {
    assert.match(sentence, /^[A-Z]/, op);
    assert.doesNotMatch(sentence, /\.$|broker|restic|account service|panel helper/i, op);
  }
  assert.equal(Object.keys(aw.sentences).length, 316);
  assert.deepEqual(aw.targets(entry({ operation: "dismiss-security-check", route: "/api/v1/security/advice/dismiss", ids: { check: "signin_blocking" } }), undefined), [{ kind: "named", label: "Check", value: "signin blocking" }]);
  const restart = entry({ operation: "restart-hosting-service", route: "/api/v1/hosting-services/{service}/restart", ids: { service: "database" } });
  assert.deepEqual(aw.targets(restart, domains), [{ kind: "named", label: "Service", value: "database" }]);
  const queue = entry({ operation: "remove-mail-queue", route: "/api/v1/mail-queue/remove", ids: { messages: "12" } });
  assert.equal(aw.what(queue), "Removed messages from the mail queue");
  assert.deepEqual(aw.targets(queue, domains), [{ kind: "named", label: "Messages", value: "12" }]);
  const note = entry({ operation: "set-website-note", route: "/api/v1/websites/sites/{account_id}/note" });
  assert.equal(aw.what(note), "Changed the admin's note of a website");
  assert.deepEqual(aw.targets(note, domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  const disk = entry({ operation: "set-website-disk", route: "/api/v1/websites/sites/{account_id}/disk" });
  assert.equal(aw.what(disk), "Increased a website's disk quota");
  assert.deepEqual(aw.targets(disk, domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  // A compress reads apart from an extract, about the website by its domain.
  const compress = entry({ operation: "compress-website-files", route: "/api/v1/websites/sites/{account_id}/files/compress" });
  assert.equal(aw.what(compress), "Compressed files in a website");
  assert.deepEqual(aw.targets(compress, domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  const copied = entry({ operation: "copy-website-files", route: "/api/v1/websites/sites/{account_id}/files/copy" });
  assert.equal(aw.what(copied), "Copied files in a website");
  assert.deepEqual(aw.targets(copied, domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  // A website's PHP settings (Settings page): named by the change, about the website by its domain.
  const php = entry({ operation: "set-website-php-settings", route: "/api/v1/websites/sites/{account_id}/php-settings" });
  assert.equal(aw.what(php), "Changed the PHP settings of a website");
  assert.equal(aw.known(php), true);
  assert.deepEqual(aw.targets(php, domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  assert.ok(aw.matches(php, "php settings bakery", domains));
  assert.notEqual(aw.what(php), aw.what(entry({ operation: "set-website-php", route: "/api/v1/websites/sites/{account_id}/php" })), "the PHP version and the PHP settings read apart");
  // A variant's sentence wins; an unknown variant falls back.
  assert.equal(aw.what(entry({ variant: "suspended" })), "Suspended a website");
  assert.equal(aw.what(entry({ variant: "active" })), "Resumed a website");
  assert.equal(aw.what(entry({ variant: "deleted" })), "Suspended or resumed a website");
  assert.equal(aw.what(entry({ operation: "set-account-state", variant: "active" })), "Resumed a hosting account");
  // An email the panel could not send is answered 200; the sentence says it.
  assert.match(aw.what(entry({ operation: "email-setup-link", variant: "not-sent" })), /was not sent/);
});

test("the outcome shows only when the change was not done", () => {
  assert.equal(aw.outcome(entry({ status: 200 })), undefined);
  assert.equal(aw.outcome(entry({ status: 204 })), undefined);
  assert.equal(aw.outcome(entry({ status: 401 })), "Refused");
  assert.equal(aw.outcome(entry({ status: 403 })), "Refused");
  assert.equal(aw.outcome(entry({ status: 404 })), "Failed");
  assert.equal(aw.outcome(entry({ status: 409 })), "Failed");
  assert.equal(aw.outcome(entry({ status: 503 })), "Failed");
  const unsure = entry({ operation: "set-server-website-state", variant: "suspended-unknown", status: 503, route: "/api/v1/servers/{id}/websites/{website_id}/state", ids: { id: siteId, website_id: siteId, server: "web2.example.com", server_domain: "shop.example.com" } });
  assert.equal(aw.outcome(unsure), "Not known");
  assert.match(aw.what(unsure), /may not have been done/);
  // A website of another server is never linked as one of this server's.
  assert.deepEqual(aw.targets(unsure, domains), [{ kind: "named", label: "Website there", value: "shop.example.com" }, { kind: "named", label: "Server", value: "web2.example.com" }]);
});

test("what a change was about: a website by its domain, a deleted one, named ids", () => {
  assert.deepEqual(aw.targets(entry(), domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  assert.deepEqual(aw.targets(entry({ ids: { account_id: gone } }), domains), [{ kind: "gone", accountId: gone }]);
  assert.equal(aw.targetText(aw.targets(entry({ ids: { account_id: gone } }), domains)[0]), "a deleted website");
  // An entry carries the domain the server had when the change was made: a website deleted since is still named, without a link.
  assert.deepEqual(aw.targets(entry({ ids: { account_id: gone, domain: "old.example.com" } }), domains), [{ kind: "domain", domain: "old.example.com" }]);
  assert.deepEqual(aw.targets(entry({ ids: { account_id: gone, domain: "old.example.com" } }), undefined), [{ kind: "domain", domain: "old.example.com" }]);
  // The list's own name wins while the website exists (its domain may have changed since).
  assert.deepEqual(aw.targets(entry({ ids: { account_id: siteId, domain: "before.example.com" } }), domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  // A create names no account yet: the website that has the domain now is linked, else the domain is plain text.
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/websites/wordpress", ids: { domain: "bakery.example.com" } }), domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/websites/wordpress", ids: { domain: "new.example.com" } }), domains).map(aw.targetText), ["new.example.com"]);
  assert.ok(aw.matches(entry({ ids: { account_id: gone, domain: "old.example.com" } }), "old.example", domains));
  // A test copy: the website it is of, and the copy's own domain.
  assert.deepEqual(aw.targets(entry({ operation: "copy-website", route: "/api/v1/websites/sites/{account_id}/copy", ids: { account_id: siteId, domain: "bakery.example.com", copy_domain: "test.bakery.example.com" } }), domains).map(aw.targetText), ["bakery.example.com", "Test copy test.bakery.example.com"]);
  // WordPress opened as somebody: by name, or by number when the record could not keep the name ("bo b", "عالم").
  const opened = (ids) => aw.targets(entry({ route: "/api/v1/websites/sites/{account_id}/wordpress-login", ids: { account_id: siteId, ...ids } }), domains).map(aw.targetText);
  assert.deepEqual(opened({ wordpress_user: "ada", wordpress_user_id: "1" }), ["bakery.example.com", "WordPress user ada"]);
  assert.deepEqual(opened({ wordpress_user_id: "2" }), ["bakery.example.com", "WordPress user ID 2"]);
  // The list could not be read: not called deleted.
  assert.deepEqual(aw.targets(entry(), undefined), [{ kind: "unlisted", accountId: siteId }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/accounts/{id}/state", ids: { id: siteId } }), domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/session/customers/{username}/delete", ids: { username: "bakery" } }), domains), [{ kind: "named", label: "Customer login", value: "bakery" }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/websites/sites/{account_id}/databases/{name}/delete", ids: { account_id: siteId, name: "shop_db" } }), domains).map(aw.targetText), ["bakery.example.com", "Database shop_db"]);
  // A session's number is for Technical details only.
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/session/sessions/{id}/revoke", ids: { id: "c".repeat(32) } }), domains), []);
  assert.equal(aw.technical(entry({ status: 403 })), `HTTP 403\nPOST /api/v1/websites/sites/{account_id}/state\nOperation set-website-state\nEntry 1\nAt 2026-12-11T12:00:00Z\naccount_id ${siteId}`);
  assert.equal(aw.technical(entry({ variant: "suspended", count: 3, since: "2026-12-11T11:00:00Z", skipped: 2 })),
    `HTTP 200\nPOST /api/v1/websites/sites/{account_id}/state\nOperation set-website-state (suspended)\nEntry 1\n3 times, 2026-12-11T11:00:00Z to 2026-12-11T12:00:00Z\nNot listed before it: 2\naccount_id ${siteId}`);
});

test("a sign-in: how, from where, who, and its words", () => {
  const signIn = (over = {}) => entry({ operation: "operator-login", route: "/api/v1/session/login", ids: {}, admin: "alex", access_key: false, address: "203.0.113.9", ...over });
  assert.equal(aw.how(signIn()), "Signed in with a password and a code");
  assert.equal(aw.how(signIn({ admin: "", access_key: true })), "Signed in with the server's access key");
  assert.equal(aw.how(signIn({ operation: "operator-passkey-login-finish" })), "Signed in with a passkey");
  assert.equal(aw.how(signIn({ operation: "operator-customer-setup-finish" })), "Signed in by setting up the login from its link");
  assert.equal(aw.how(signIn({ operation: "operator-sign-in-link-finish" })), "Signed in from a sign-in link");
  assert.equal(aw.how(signIn({ operation: "operator-password-reset-finish" })), "Signed in by choosing a new password from an emailed link");
  // One this page does not know is still shown.
  assert.equal(aw.how(signIn({ operation: "new", method: "POST", route: "/api/v1/session/new" })), "POST /api/v1/session/new");
  assert.equal(aw.whereFrom("203.0.113.9"), "from 203.0.113.9");
  assert.equal(aw.whereFrom("2001:db8::1"), "from 2001:db8::1");
  for (const own of ["127.0.0.1", "::1"]) assert.equal(aw.whereFrom(own), "from the server itself");
  for (const none of ["", undefined]) assert.equal(aw.whereFrom(none), "from an unknown address");
  assert.ok(aw.technical(signIn()).includes("\nAddress 203.0.113.9"));
  for (const typed of ["alex", "203.0.113", "password alex", "from 203.0.113.9"]) assert.equal(aw.matches(signIn(), typed, undefined, "signIns"), true, typed);
  assert.equal(aw.matches(signIn({ address: "127.0.0.1" }), "127.0.0.1", undefined, "signIns"), true);
  assert.equal(aw.matches(signIn(), "passkey", undefined, "signIns"), false);
  assert.equal(aw.countLine(1, 1, false, "signIns"), "1 sign-in loaded");
  assert.equal(aw.countLine(2, 60, true, "signIns"), "2 of 60 match");
  assert.equal(aw.skippedText(3, "en-US", "signIns"), "3 more sign-ins by this login were not listed: too many in a short time.");
  assert.equal(aw.skippedText(1, "en-US", "signIns"), "1 more sign-in by this login was not listed: too many in a short time.");
});

test("the search matches who, what and the domain, every word, ignoring case", () => {
  assert.equal(aw.matches(entry(), "", domains), true);
  assert.equal(aw.matches(entry(), "  ", domains), true);
  assert.equal(aw.matches(entry(), "BAKERY", domains), true);
  assert.equal(aw.matches(entry(), "admin suspended", domains), true);
  assert.equal(aw.matches(entry({ actor: "customer:bakery" }), "customer", domains), true);
  assert.equal(aw.matches(entry(), "customer", domains), false);
  assert.equal(aw.matches(entry({ ids: { account_id: gone } }), "deleted", domains), true);
  // Typed text is never a pattern.
  assert.equal(aw.matches(entry(), ".*", domains), false);
  assert.equal(aw.matches(entry(), "(", domains), false);
});

test("a long hostile search answers at once", () => {
  const long = entry({ actor: `customer:${"a".repeat(200)}` });
  const typed = `${"*".repeat(5)}${"a*".repeat(100)} ${"(a+)+$".repeat(30)}`;
  const start = performance.now();
  for (let i = 0; i < 1000; i++) aw.matches(long, typed, domains);
  // Generous for a busy machine; a pattern built from the text would not finish.
  assert.ok(performance.now() - start < 2000);
});

test("times and the count line", () => {
  const now = new Date("2026-12-11T15:00:00Z");
  assert.equal(aw.ago("2026-12-11T14:59:30Z", now), "just now");
  assert.equal(aw.ago("2026-12-11T14:59:00Z", now), "1 minute ago");
  assert.equal(aw.ago("2026-12-11T13:00:00Z", now), "2 hours ago");
  assert.equal(aw.ago("2026-12-08T15:00:00Z", now), "3 days ago");
  assert.equal(aw.ago("nonsense", now), "at an unknown time");
  assert.equal(aw.when("nonsense"), "an unknown time");
  assert.equal(aw.when("2026-12-11T12:00:00Z", "en-GB").includes("2026"), true);
  assert.equal(aw.countLine(60, 60, false), "60 changes loaded");
  assert.equal(aw.countLine(1, 1, false), "1 change loaded");
  assert.equal(aw.countLine(1, 60, true), "1 of 60 matches");
  assert.equal(aw.countLine(3, 60, true), "3 of 60 match");
  assert.equal(aw.emptyText, "No changes recorded yet. Changes made from now on appear here.");
});

test("repeats, what was not listed, and what is kept", () => {
  assert.equal(aw.repeatText(entry()), undefined);
  // Same local day: the time only. Another day: the date too.
  const local = (h, m, day = 11) => new Date(2026, 11, day, h, m).toISOString();
  assert.match(aw.repeatText(entry({ count: 312, since: local(14, 2), at: local(15, 0) }), "en-US"), /^312 times, since 2:02\sPM$/);
  assert.match(aw.repeatText(entry({ count: 2, since: local(23, 0, 10), at: local(1, 0) }), "en-US"), /^2 times, since Dec 10, 2026/);
  assert.equal(aw.skippedText(0), undefined);
  assert.equal(aw.skippedText(1), "1 more change by this login was not listed: too many in a short time.");
  assert.equal(aw.skippedText(40, "en-US"), "40 more changes by this login were not listed: too many in a short time.");
  assert.equal(aw.endText, "The record starts here. Older changes are not kept.");
  const kept = aw.keptText.join(" ");
  assert.match(kept, /5,000 to 10,000/);
  assert.doesNotMatch(kept, /every change/i);
});

test("day headings and the time of a row", () => {
  const now = new Date(2026, 11, 11, 15, 0);
  const at = (day, h) => new Date(2026, 11, day, h, 30).toISOString();
  assert.equal(aw.dayHeading(at(11, 1), now), "Today");
  assert.equal(aw.dayHeading(at(10, 23), now), "Yesterday");
  assert.match(aw.dayHeading(at(8, 12), now, "en-US"), /Tuesday, December 8, 2026/);
  assert.equal(aw.dayHeading("nonsense", now), "An unknown day");
  assert.match(aw.timeOf(at(11, 14), "en-US"), /^2:30\sPM$/);
  // The first of a month and the turn of a year count as yesterday too.
  assert.equal(aw.dayHeading(new Date(2026, 11, 31, 20).toISOString(), new Date(2027, 0, 1, 9)), "Yesterday");
  const groups = aw.byDay([entry({ id: 4, at: at(11, 14) }), entry({ id: 3, at: at(11, 2) }), entry({ id: 2, at: at(10, 9) }), entry({ id: 1, at: at(7, 9) })], now, "en-US");
  assert.deepEqual(groups.map((g) => [g.heading.split(",")[0], g.items.map((e) => e.id)]), [["Today", [4, 3]], ["Yesterday", [2]], ["Monday", [1]]]);
});

test("a reset names the admin, not a customer login", () => {
  const reset = entry({ operation: "operator-reset-admin-sign-in", route: "/api/v1/session/admins/{username}/reset", ids: { username: "root" } });
  assert.equal(aw.what(reset), "Reset an admin's sign-in");
  assert.deepEqual(aw.targets(reset, domains), [{ kind: "named", label: "Admin", value: "root" }]);
});

test("who added, reset or removed which admin is said in full", () => {
  for (const [operation, action, sentence] of [["operator-add-admin", "add", "Added an admin"], ["operator-admin-setup-link", "setup-link", "Made a new setup link for an admin"],
    ["operator-reset-other-admin", "reset-sign-in", "Reset another admin's sign-in"], ["operator-remove-admin", "remove", "Removed an admin"]]) {
    const e = entry({ operation, admin: "asha", route: `/api/v1/session/admins/{username}/${action}`, ids: { username: "ravi" } });
    assert.equal(aw.who(e), "Admin asha");
    assert.equal(aw.what(e), sentence);
    assert.deepEqual(aw.targets(e, domains), [{ kind: "named", label: "Admin", value: "ravi" }]);
  }
});

test("which admin or token is shown and searchable, and old entries read as before", () => {
  const token = entry({ token: true, token_name: "Billing", token_id: "0123456789abcdef0123456789abcdef" });
  assert.equal(aw.who(token), "API token Billing");
  assert.equal(aw.who(entry({ admin: "root" })), "Admin root");
  assert.equal(aw.who(entry({ access_key: true })), "Access key");
  assert.equal(aw.who(entry({ admin: "", access_key: false, token_name: "" })), "Admin");
  assert.equal(aw.who(entry({ token: true, token_name: "" })), "An API token");
  assert.ok(aw.matches(token, "billing", domains));
  assert.ok(aw.matches(entry({ admin: "root" }), "root", domains));
  assert.match(aw.technical(token), /^API token ID 0123456789abcdef0123456789abcdef$/m);
});

test("an AI help request says which website, how many lines and which service", () => {
  const asked = entry({ operation: "send-ai-help", route: "/api/v1/ai-help/websites/{account_id}/send", ids: { account_id: siteId, lines: "12", service: "api.anthropic.com" } });
  assert.equal(aw.what(asked), "Asked AI help to explain an error log");
  assert.deepEqual(aw.targets(asked, domains).map(aw.targetText), ["bakery.example.com", "Log lines 12", "AI service api.anthropic.com"]);
  assert.match(aw.what({ ...asked, variant: "not-answered" }), /without an answer/);
});

test("a limit AI help raised by itself names no person, and says which limit", () => {
  const raised = entry({ actor: "ai-help", admin: "", access_key: false, operation: "set-website-php-settings", variant: "raised", route: "/api/v1/websites/sites/{account_id}/php-settings", ids: { account_id: siteId, domain: "bakery.example.com", setting: "memory_limit", from: "128M", to: "256M" } });
  assert.equal(aw.who(raised), "AI help");
  assert.equal(aw.what(raised), "Raised a website's PHP limit by itself");
  assert.deepEqual(aw.targets(raised, domains).map(aw.targetText), ["bakery.example.com", "memory_limit from 128M to 256M"]);
  const both = { ...raised, ids: { ...raised.ids, setting: "post_max_size", from: "8M", to: "64M", memory: "512M" } };
  assert.deepEqual(aw.targets(both, domains).map(aw.targetText), ["bakery.example.com", "post_max_size from 8M to 64M", "memory_limit from 512M to the website's memory"]);
  // Who turned it on is a line of its own, a person's.
  const on = entry({ admin: "amina", operation: "set-website-ai-help-automatic", variant: "on", route: "/api/v1/ai-help/websites/{account_id}/automatic", ids: { account_id: siteId, service: "api.anthropic.com" } });
  assert.equal(aw.who(on), "Admin amina");
  assert.equal(aw.what(on), "Let AI help raise a website's PHP limits by itself");
  assert.deepEqual(aw.targets(on, domains).map(aw.targetText), ["bakery.example.com", "AI service api.anthropic.com"]);
});

test("one customer's part of the record: who signed in, and what an empty one says", () => {
  assert.equal(aw.signedIn(entry({ actor: "customer:bakery.ali" })), "bakery.ali");
  assert.equal(aw.signedIn(entry()), "");
  // The record has an end, so nothing found is not "never".
  for (const record of ["changes", "signIns"]) {
    const [title, line] = aw.emptyWords(record, false, true);
    assert.match(title, /in the record$/);
    assert.match(line, /this customer.*are not kept\.$/);
  }
  assert.deepEqual(aw.emptyWords("changes", true, true), ["Nothing failed", "Nothing recorded for this customer failed or was refused."]);
  // Without a customer the words are what they were.
  assert.deepEqual(aw.emptyWords("changes", false, false), ["No changes yet", aw.emptyText]);
  assert.deepEqual(aw.emptyWords("signIns", false, false), ["No sign-ins yet", aw.noSignInsText]);
  assert.deepEqual(aw.emptyWords("changes", true, false), ["Nothing failed", aw.noFailuresText]);
  assert.match(aw.aboutCustomerText, /websites it has now/);
  assert.match(aw.aboutCustomerText, /Not shown: websites it no longer has/);
});
