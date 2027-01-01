// The website email client (website-email-api.ts): it reads the server's
// answer strictly, checks what a person typed by the broker's rules, makes
// passwords, names the revision and the zone serial in every change, and
// turns every refusal into what happened, why and what to do next, without
// ever putting a password in it. The answers have the Go handler's shape
// (internal/api/website_email.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const hostURL = moduleURL(read("./your-host.ts"));
const api = await import(moduleURL(read("./website-email-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./your-host"', JSON.stringify(hostURL))));

const id = "0123456789abcdef0123456789abcdef";
const on = {
  $schema: "http://127.0.0.1/schemas/WebsiteEmail.json",
  account_id: id, revision: 7, live: true, available: true, domain: "example.com", hosted: true, mail_host: "mail.host.test", allowance_mb: 2048,
  mailboxes: [{ name: "info", quota_mb: 1024, used_bytes: 5, created_at: "2026-12-25T10:00:00Z" }],
  forwarders: [{ name: "sales", to: ["info@example.com", "o'neil+shop@example.net"] }], catch_all: "info@example.com", version: "0a".repeat(16),
  records: [
    { name: "@", type: "MX", value: "10 mail.host.test", state: "different", current: ["10 other.test"], after: ["10 mail.host.test"] },
    { name: "@", type: "TXT", value: "v=spf1 mx -all", state: "ok" },
    { name: "_dmarc", type: "TXT", value: "v=DMARC1; p=quarantine", state: "missing", blocked: "Your host keeps this name, so it is left as it is." },
  ],
  dns: { state: "hosted", serial: 12 },
  recent: [{ sequence: 1, account_id: id, domain: "example.com", action: "enabled", size_mb: 2048, actor: "local-operator", recorded_at: "2026-12-25T10:00:00Z" }],
};
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-25T10:15:00Z" };

function server(...answers) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    const [status, body] = answers.shift() ?? [500, {}];
    return new Response(body === undefined ? "" : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("the answer is read strictly", () => {
  const got = api.parseWebsiteEmail(on);
  assert.equal(got.mailboxes[0].name, "info");
  assert.deepEqual(got.records[1].after, []);
  assert.deepEqual(got.written, []);
  assert.deepEqual(got.forwarders, [{ ...on.forwarders[0], lost: [] }]);
  assert.deepEqual([got.missing, got.missing_more, got.version], [[], 0, on.version]);
  assert.equal("named_by" in got.mailboxes[0], false);
  assert.equal(got.catch_all, "info@example.com");
  assert.equal(got.forwarders_off, false);
  // Who replies automatically, and until when.
  const replies = (reply) => api.parseWebsiteEmail({ ...on, mailboxes: [{ ...on.mailboxes[0], reply }] });
  assert.equal("reply" in replies(null).mailboxes[0], false);
  assert.deepEqual(replies({}).mailboxes[0].reply, {});
  assert.deepEqual(replies({ from: "2027-01-05", until: "2027-01-12" }).mailboxes[0].reply, { from: "2027-01-05", until: "2027-01-12" });
  for (const wrong of [true, "2027-01-12", { until: "12 January" }, { until: "2027-02-30" }, { from: null }]) assert.equal(replies(wrong), undefined, JSON.stringify(wrong));
  assert.deepEqual([got.settings_off, got.replies_unread], [false, false]);
  const older = api.parseWebsiteEmail({ ...on, settings_off: true, replies_unread: true });
  assert.deepEqual([older.settings_off, older.replies_unread], [true, true]);
  for (const wrong of [{ ...on, settings_off: "yes" }, { ...on, replies_unread: 1 }]) assert.equal(api.parseWebsiteEmail(wrong), undefined);
  // A server set up before forwarders has none, and says so.
  assert.equal(api.parseWebsiteEmail({ ...on, forwarders: [], catch_all: undefined, forwarders_off: true }).forwarders_off, true);
  const dead = api.parseWebsiteEmail({ ...on, forwarders: [{ ...on.forwarders[0], lost: ["info@example.com"] }], missing: [{ address: "shop@example.com" }], missing_more: 12 });
  assert.deepEqual([dead.forwarders[0].lost, dead.missing, dead.missing_more], [["info@example.com"], [{ address: "shop@example.com" }], 12]);
  // Whose forwarders lead to an address: an admin gets domains, a customer
  // only that there is one.
  const by = { domains: ["a.test", "b.test"], more: 3 };
  const named = (named_by) => api.parseWebsiteEmail({ ...on, mailboxes: [{ ...on.mailboxes[0], named_by }], missing: [{ address: "shop@example.com", named_by }] });
  assert.deepEqual([named(by).mailboxes[0].named_by, named(by).missing[0].named_by], [by, by]);
  assert.deepEqual(named({}).mailboxes[0].named_by, { domains: [], more: 0 });
  assert.deepEqual(named({ domains: ["a.test"] }).mailboxes[0].named_by, { domains: ["a.test"], more: 0 });
  for (const wrong of [null, "a.test", { domains: "a.test" }, { domains: ["<b>"] }, { more: 2 }, { domains: ["a.test"], more: -1 }, { domains: Array(11).fill("a.test") }]) assert.equal(named(wrong), undefined, JSON.stringify(wrong));
  const off = { ...on, version: undefined, available: false, hosted: false, mail_host: undefined, allowance_mb: undefined, mailboxes: [], forwarders: [], catch_all: undefined, records: [], dns: { state: "elsewhere" }, recent: [] };
  assert.equal(api.parseWebsiteEmail(off).available, false);
  // Forwarders may name the domain's addresses before its email is on.
  assert.deepEqual(api.parseWebsiteEmail({ ...off, available: true, missing: [{ address: "shop@example.com" }] }).missing, [{ address: "shop@example.com" }]);
  for (const wrong of [
    { ...on, account_id: "x" }, { ...on, mail_host: "" }, { ...on, dns: { state: "hosted" } }, { ...on, dns: { state: "maybe" } },
    { ...on, mailboxes: [{ ...on.mailboxes[0], name: "Info" }] }, { ...on, mailboxes: null },
    { ...on, forwarders: undefined }, { ...on, forwarders: [{ name: "sales", to: [] }] }, { ...on, forwarders: [{ name: "Sales", to: ["a@b.test"] }] },
    { ...on, forwarders: [{ name: "sales", to: ["not an address"] }] }, { ...on, forwarders: Array(51).fill(on.forwarders[0]) },
    { ...on, forwarders: [{ ...on.forwarders[0], lost: ["bob@example.net"] }] }, { ...on, forwarders: [{ ...on.forwarders[0], lost: "info@example.com" }] },
    { ...on, missing: [{ address: "shop@example.net" }] }, { ...on, missing: [{ address: "shop" }] }, { ...on, missing: ["shop@example.com"] }, { ...on, missing: Array(101).fill({ address: "shop@example.com" }) }, { ...on, missing_more: "12" }, { ...on, version: undefined }, { ...on, version: "1" }, { ...off, version: on.version },
    { ...on, catch_all: "info" }, { ...on, forwarders_off: true }, { ...on, forwarders_off: "no" }, { ...off, forwarders: on.forwarders }, { ...off, catch_all: "info@example.com" },
    { ...on, records: [{ ...on.records[0], state: "fine" }] }, { ...off, mailboxes: on.mailboxes }, { ...on, recent: [{ ...on.recent[0], action: "read" }] },
  ]) assert.equal(api.parseWebsiteEmail(wrong), undefined, JSON.stringify(wrong).slice(0, 80));
});

test("a day is one of the calendar's, and anything else is an answer of no", () => {
  for (const day of ["2026-12-31", "2028-02-29", "2000-01-01", "2099-12-31"]) assert.equal(api.validDay(day), true, day);
  for (const day of ["2026-13-01", "2026-00-10", "2026-12-32", "2026-12-00", "2027-02-29", "2026-02-30", "2126-01-01", "2026-1-1", "2026-12-31T00:00:00Z", "", 20261231, null, undefined]) assert.equal(api.validDay(day), false, String(day));
});

test("names, passwords and sizes are checked as the broker checks them", () => {
  assert.equal(api.mailboxName(" Info@Example.com ", "example.com"), "info");
  for (const good of ["info", "a", "first.last", "a_b-c"]) assert.equal(api.checkMailboxName(good, "example.com"), undefined, good);
  for (const bad of ["", ".a", "a.", "a..b", "a b", "a+b", "x".repeat(65), "info@other.test"]) assert.ok(api.checkMailboxName(bad, "example.com"), bad);
  assert.match(api.checkMailboxName("info", "example.com", on.mailboxes), /info@example\.com exists already/);
  assert.equal(api.checkPassword("correct horse"), undefined);
  for (const bad of ["short", "x".repeat(129), "tab\there now", "non\u00a0breaking", "$ecret horses", "{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g="]) assert.ok(api.checkPassword(bad), bad);
  assert.deepEqual(api.checkSize("1.5", "GB"), { mb: 1536 });
  assert.deepEqual(api.checkSize("50", "MB"), { mb: 50 });
  for (const [value, unit] of [["49", "MB"], ["51", "GB"], ["", "GB"], ["1e3", "MB"], ["-1", "GB"]]) assert.ok(api.checkSize(value, unit).problem, `${value} ${unit}`);
  assert.match(api.checkSize("2000", "GB", api.maxAllowanceMb).problem, /to 1 TB/);
  assert.deepEqual(api.sizeFields(2048), { value: "2", unit: "GB" });
  assert.deepEqual(api.sizeFields(500), { value: "500", unit: "MB" });
  assert.equal(api.startingMb({ allowance_mb: 1500, mailboxes: [{ quota_mb: 1024 }] }), 476);
  assert.equal(api.startingMb({ allowance_mb: 1024, mailboxes: [{ quota_mb: 1024 }] }), 50);
  // The bounds are the broker's.
  const go = readFileSync(new URL("../../../internal/hostaccounts/email.go", import.meta.url), "utf8");
  assert.match(go, /\^\[a-z0-9\]\(\?:\[a-z0-9\._-\]\{0,62\}\[a-z0-9\]\)\?\$/);
});

test("a forwarder is checked as the broker checks it, and the sentence names the address", () => {
  const email = { ...api.parseWebsiteEmail(on), mailboxes: [{ name: "info" }, { name: "anna" }] };
  assert.match(api.checkMailboxName("sales", "example.com", email.mailboxes, email.forwarders), /sales@example\.com exists already, as a forwarder/);
  assert.match(api.checkMailboxName("Info", "example.com", email.mailboxes, email.forwarders), /info@example\.com exists already, as a mailbox/);
  assert.deepEqual(api.forwardAddresses(" Anna@Example.net,\nbob@example.org; anna@example.net\n\n"), ["anna@example.net", "bob@example.org"]);
  assert.deepEqual(api.forwardAddresses(" \n"), []);
  const check = (...to) => api.checkForwardTo(to, "team", email);
  assert.equal(check("info@example.com", "info+shop@example.com", "someone@example.net"), undefined);
  assert.equal(check(...Array.from({ length: 10 }, (_, i) => `a${i}@example.net`)), undefined);
  assert.match(check(...Array.from({ length: 11 }, (_, i) => `a${i}@example.net`)), /at most 10 addresses\. There are 11/);
  assert.match(check(), /at least one/);
  assert.match(check("someone@example.net", "example.net"), /^example\.net is not a whole address/);
  for (const bad of ["a@b", "@example.net", "a@", "a..b@example.net", ".a@example.net", "a@-b.test", "a@b_c.test", `${"x".repeat(65)}@example.net`, '"a"@example.net', "a@[192.0.2.1]", "a@@example.net"]) assert.ok(check(bad), bad);
  assert.match(check("ünal@example.net"), /ünal@example\.net has a letter that mail servers may not know/);
  assert.match(check("team@example.com"), /own address/);
  assert.match(check("team+x@example.com"), /own address/);
  assert.match(check("inof@example.com"), /^inof@example\.com does not exist/);
  assert.match(check("info@example.com", "sales+x@example.com"), /^sales\+x@example\.com is a forwarder itself.*Enter the addresses that it goes to\.$/);
  assert.deepEqual(api.elsewhere(["info@example.com", "a@sub.example.com", "b@example.net", "half"], "example.com"), ["a@sub.example.com", "b@example.net"]);
  // The bounds and the pattern are the broker's.
  const go = readFileSync(new URL("../../../internal/hostaccounts/email.go", import.meta.url), "utf8");
  assert.equal(Number(/maxForwarders = (\d+)/.exec(go)[1]), api.maxForwarders);
  assert.equal(Number(/maxForwardTo\s+= (\d+)/.exec(go)[1]), api.maxForwardTo);
  assert.ok(go.includes("^[a-z0-9!#$%&'*+/=?^_`{|}~-]+(?:\\\\.[a-z0-9!#$%&'*+/=?^_`{|}~-]+)*$"));
});

test("what goes too when a mailbox is deleted", () => {
  const email = {
    domain: "example.com", catch_all: "info@example.com",
    forwarders: [{ name: "sales", to: ["info@example.com", "anna@example.net"] }, { name: "only", to: ["info+x@example.com", "info@example.com"] }, { name: "other", to: ["info@example.net"] }],
  };
  assert.deepEqual(api.goesToo(email, "info"), { catchAll: true, changed: ["sales"], deleted: ["only"] });
  assert.deepEqual(api.goesToo(email, "nobody"), { catchAll: false, changed: [], deleted: [] });
  assert.deepEqual(api.goesToo({ ...email, catch_all: "" }, "anna"), { catchAll: false, changed: [], deleted: [] });
});

test("a generated password comes from the random source, evenly, and passes the check", () => {
  const made = api.generatePassword();
  assert.equal(made.length, api.passwordLength);
  assert.equal(api.checkPassword(made), undefined);
  assert.notEqual(made, api.generatePassword());
  // A byte at or above the last whole multiple of the alphabet is drawn again.
  let calls = 0;
  const same = api.generatePassword((into) => { calls += 1; into.fill(calls === 1 ? 255 : 0); });
  assert.equal(same, "a".repeat(api.passwordLength));
  assert.equal(calls, 2);
});

test("a change names the revision, the DNS one the zone serial too, and those someone else may cross the version", async () => {
  const email = api.parseWebsiteEmail(on);
  let calls = server([200, session], [200, on]);
  await api.createMailbox(email, "Sales@example.com", "correct horse", 512);
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/email/mailboxes`);
  assert.equal(calls[1].init.headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, name: "sales", password: "correct horse", quota_mb: 512 });
  const sent = async (work) => { const all = server([200, session], [200, on]); await work(); return [all[1].url.split("/email/")[1], JSON.parse(all[1].init.body)]; };
  assert.deepEqual(await sent(() => api.createForwarder(email, " Team@example.com", ["info@example.com"])), ["forwarders", { expected_revision: 7, name: "team", to: ["info@example.com"] }]);
  assert.deepEqual(await sent(() => api.changeForwarder(email, "sales", ["a@example.net"])), ["forwarders/change", { expected_revision: 7, expected_version: on.version, name: "sales", to: ["a@example.net"] }]);
  assert.deepEqual(await sent(() => api.deleteForwarder(email, "sales")), ["forwarders/delete", { expected_revision: 7, expected_version: on.version, name: "sales" }]);
  assert.deepEqual(await sent(() => api.setCatchAll(email, "")), ["catch-all", { expected_revision: 7, expected_version: on.version, name: "" }]);
  assert.deepEqual(await sent(() => api.deleteMailbox(email, "info")), ["mailboxes/delete", { expected_revision: 7, expected_version: on.version, name: "info" }]);
  calls = server([200, session], [200, { ...on, written: [{ name: "@", type: "MX" }] }]);
  assert.equal((await api.writeEmailDns(email)).written.length, 1);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_serial: 12 });
  assert.deepEqual(api.dnsChanges(email), [{ name: "@", type: "MX", now: ["10 other.test"], after: ["10 mail.host.test"] }]);
});

test("a refusal says what happened and why; a lost answer is not called a failure; no password is in either", async () => {
  const email = api.parseWebsiteEmail(on);
  const why = "A mailbox with this name already exists, so nothing was made. Choose another name, or use that mailbox.";
  server([200, session], [409, { title: "Conflict", detail: why }]);
  const taken = await api.createMailbox(email, "info", "Sup3r-secret", 512).catch((e) => e);
  assert.equal(taken.message, "The mailbox was not made.");
  assert.equal(taken.why, why);
  for (const answer of [[502, undefined], [200, { nonsense: true }], [503, { detail: "The mail server did not confirm the change, so the panel cannot tell whether it was made." }]]) {
    server([200, session], answer);
    const lost = await api.setMailboxPassword(email, "info", "Sup3r-secret").catch((e) => e);
    assert.equal(lost.message, "The panel could not confirm the change.", String(answer[0]));
    assert.doesNotMatch(JSON.stringify([lost.message, lost.why, lost.next, lost.technical]), /Sup3r/);
  }
  server([200, { authenticated: false }]);
  assert.equal((await api.deleteMailbox(email, "info").catch((e) => e)).why, "Your sign-in has ended.");
});

test("words for events and for who did them", () => {
  const size = (mb) => `${mb} MB`;
  const row = (sequence, action, mailbox = "", size_mb = 0) => ({ sequence, action, mailbox, size_mb, actor: "you", recorded_at: "2026-12-25T10:00:00Z" });
  const words = (...rows) => api.recentChanges(rows, "example.com", size).map((c) => c.words);
  assert.deepEqual(words(row(1, "enabled", "", 1024), row(2, "mailbox_created", "info", 50), row(3, "mailbox_password", "info"), row(4, "mailbox_quota", "info", 60), row(5, "allowance", "", 200), row(6, "mailbox_deleted", "info"), row(7, "disabled")), [
    "Turned off email and deleted its mail", "Deleted info@example.com", "Changed the allowance to 200 MB", "Changed the size of info@example.com to 60 MB",
    "Gave info@example.com a new password", "Made info@example.com (50 MB)", "Turned on email with 1024 MB",
  ]);
  assert.deepEqual(words(row(1, "forwarder_created", "sales"), row(2, "forwarder_changed", "sales"), row(3, "catch_all_set", "info"), row(4, "catch_all_off"), row(5, "forwarder_deleted", "sales"), row(6, "refused", "sales")), [
    "Tried to delete the forwarder sales@example.com; the mail server refused it", "Turned off the catch-all", "Made info@example.com the catch-all",
    "Changed where the forwarder sales@example.com passes mail on to", "Made the forwarder sales@example.com",
  ]);
  // What the mail server refused, or did not confirm, is one line that does not say it was done.
  assert.deepEqual(words(row(1, "mailbox_created", "info", 50), row(2, "refused", "info"), row(3, "mailbox_deleted", "info"), row(4, "failed", "info"), row(5, "enabled", "", 1024), row(6, "refused")), [
    "Tried to turn on email with 1024 MB; the mail server refused it", "Tried to delete info@example.com; the mail server did not confirm it", "Tried to make info@example.com (50 MB); the mail server refused it",
  ]);
  // Turning email off, the allowance and the catch-all have no mailbox to name.
  assert.deepEqual(words(row(1, "allowance", "", 200), row(2, "failed"), row(3, "disabled"), row(4, "failed"), row(5, "catch_all_off"), row(6, "refused")), [
    "Tried to turn off the catch-all; the mail server refused it", "Tried to turn off email and delete its mail; the mail server did not confirm it", "Tried to change the allowance to 200 MB; the mail server did not confirm it",
  ]);
  // A suspend whose mailboxes did not follow says nothing about the change before it, nor does another person's row.
  assert.deepEqual(words(row(1, "enabled", "", 1024), { ...row(2, "failed"), recorded_at: "2026-12-25T10:03:00Z" }), ["The mail server did not confirm a change", "Turned on email with 1024 MB"]);
  assert.deepEqual(words(row(1, "disabled"), { ...row(2, "failed"), actor: "host" }), ["The mail server did not confirm a change", "Turned off email and deleted its mail"]);
  // The change of the oldest row shown is not shown itself.
  assert.deepEqual(words(row(9, "refused", "info")), ["The mail server refused a change to info@example.com"]);
  assert.equal(api.actorWords("local-operator", false), "local-operator");
  assert.equal(api.actorWords("you", true), "you");
  assert.match(api.actorWords("host", true, "HostLelo"), /HostLelo/);
});

test("webmail's address is read only as the mail host's own, and a mailbox's link fills in its address and no password", () => {
  const withWebmail = api.parseWebsiteEmail({ ...on, webmail_url: "https://mail.host.test/" });
  assert.equal(withWebmail.webmail_url, "https://mail.host.test/");
  assert.equal("webmail_url" in api.parseWebsiteEmail(on), false);
  assert.equal(api.parseWebsiteEmail({ ...on, webmail_url: "https://elsewhere.test/" }), undefined);
  assert.equal(api.parseWebsiteEmail({ ...on, webmail_url: "http://mail.host.test/" }), undefined);
  assert.equal(api.parseWebsiteEmail({ ...on, webmail_url: 7 }), undefined);
  assert.equal(api.webmailSignIn(undefined, "info@example.com"), undefined);
  assert.equal(api.webmailSignIn("", "info@example.com"), undefined);
  assert.equal(api.webmailSignIn("https://mail.host.test/", "info@example.com"), "https://mail.host.test/?_user=info%40example.com");
  assert.equal(api.webmailSignIn("https://mail.host.test/", "anna+sales@example.com"), "https://mail.host.test/?_user=anna%2Bsales%40example.com");
  assert.doesNotMatch(api.webmailSignIn("https://mail.host.test/", "info@example.com"), /pass/i);
});

test("the first line of the page says how the DNS records stand", () => {
  const record = (name, state) => ({ name, state });
  const at = (records, state = "hosted") => api.dnsSummary({ records, dns: { state } });
  const signed = record("sifruno._domainkey", "ok");
  assert.deepEqual(at([record("@", "ok"), signed]), { tone: "success", words: "All 2 DNS records are right in this server's zone" });
  assert.equal(at([record("@", "ok"), record("sifruno._domainkey", "missing")]).words, "1 of 2 DNS records is missing");
  assert.equal(at([record("@", "different"), record("_dmarc", "missing"), signed]).words, "2 of 3 DNS records are not right");
  assert.equal(at([record("@", "ok")]).words, "One DNS record is still being made");
  // A DMARC record that points at another service is not one to fix.
  assert.deepEqual(at([record("@", "ok"), record("_dmarc", "unknown"), signed]), { tone: "neutral", words: "2 of 3 DNS records are right, and 1 is kept elsewhere", action: "Show the records" });
  assert.equal(at([record("@", "missing"), record("_dmarc", "unknown"), signed]).words, "1 of 3 DNS records is missing");
  for (const state of ["elsewhere", "unread"]) assert.equal(at([record("@", "unknown")], state).tone, "neutral", state);
});
