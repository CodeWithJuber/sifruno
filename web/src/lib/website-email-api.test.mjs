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
  const off = { ...on, available: false, hosted: false, mail_host: undefined, allowance_mb: undefined, mailboxes: [], records: [], dns: { state: "elsewhere" }, recent: [] };
  assert.equal(api.parseWebsiteEmail(off).available, false);
  for (const wrong of [
    { ...on, account_id: "x" }, { ...on, mail_host: "" }, { ...on, dns: { state: "hosted" } }, { ...on, dns: { state: "maybe" } },
    { ...on, mailboxes: [{ ...on.mailboxes[0], name: "Info" }] }, { ...on, mailboxes: null },
    { ...on, records: [{ ...on.records[0], state: "fine" }] }, { ...off, mailboxes: on.mailboxes }, { ...on, recent: [{ ...on.recent[0], action: "read" }] },
  ]) assert.equal(api.parseWebsiteEmail(wrong), undefined, JSON.stringify(wrong).slice(0, 80));
});

test("names, passwords and sizes are checked as the broker checks them", () => {
  assert.equal(api.mailboxName(" Info@Example.com ", "example.com"), "info");
  for (const good of ["info", "a", "first.last", "a_b-c"]) assert.equal(api.checkMailboxName(good, "example.com"), undefined, good);
  for (const bad of ["", ".a", "a.", "a..b", "a b", "a+b", "x".repeat(65), "info@other.test"]) assert.ok(api.checkMailboxName(bad, "example.com"), bad);
  assert.match(api.checkMailboxName("info", "example.com", on.mailboxes), /info@example\.com exists already/);
  assert.equal(api.checkPassword("correct horse"), undefined);
  for (const bad of ["short", "x".repeat(129), "tab\there now", "non\u00a0breaking", "$ecret horses", "{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g="]) assert.ok(api.checkPassword(bad), bad);
  assert.deepEqual(api.checkSize("1.5", "GiB"), { mb: 1536 });
  assert.deepEqual(api.checkSize("50", "MiB"), { mb: 50 });
  for (const [value, unit] of [["49", "MiB"], ["51", "GiB"], ["", "GiB"], ["1e3", "MiB"], ["-1", "GiB"]]) assert.ok(api.checkSize(value, unit).problem, `${value} ${unit}`);
  assert.match(api.checkSize("2000", "GiB", api.maxAllowanceMb).problem, /to 1 TiB/);
  assert.deepEqual(api.sizeFields(2048), { value: "2", unit: "GiB" });
  assert.deepEqual(api.sizeFields(500), { value: "500", unit: "MiB" });
  assert.equal(api.startingMb({ allowance_mb: 1500, mailboxes: [{ quota_mb: 1024 }] }), 476);
  assert.equal(api.startingMb({ allowance_mb: 1024, mailboxes: [{ quota_mb: 1024 }] }), 50);
  // The bounds are the broker's.
  const go = readFileSync(new URL("../../../internal/hostaccounts/email.go", import.meta.url), "utf8");
  assert.match(go, /\^\[a-z0-9\]\(\?:\[a-z0-9\._-\]\{0,62\}\[a-z0-9\]\)\?\$/);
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

test("a change names the revision, the DNS one the zone serial too", async () => {
  const email = api.parseWebsiteEmail(on);
  let calls = server([200, session], [200, on]);
  await api.createMailbox(email, "Sales@example.com", "correct horse", 512);
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/email/mailboxes`);
  assert.equal(calls[1].init.headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, name: "sales", password: "correct horse", quota_mb: 512 });
  calls = server([200, session], [200, { ...on, written: [{ name: "@", type: "MX" }] }]);
  assert.equal((await api.writeEmailDns(email)).written.length, 1);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_serial: 12 });
  assert.deepEqual(api.dnsChanges(email), [{ name: "@", type: "MX", now: ["10 other.test"], after: ["10 mail.host.test"] }]);
});

test("a refusal says what happened and why; a lost answer is not called a failure; no password is in either", async () => {
  const email = api.parseWebsiteEmail(on);
  const why = "A mailbox with this name already exists, so nothing was made. Choose another name, or give that mailbox a new password.";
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
  const size = (mb) => `${mb} MiB`;
  const row = (sequence, action, mailbox = "", size_mb = 0) => ({ sequence, action, mailbox, size_mb, actor: "you", recorded_at: "2026-12-25T10:00:00Z" });
  const words = (...rows) => api.recentChanges(rows, "example.com", size).map((c) => c.words);
  assert.deepEqual(words(row(1, "enabled", "", 1024), row(2, "mailbox_created", "info", 50), row(3, "mailbox_password", "info"), row(4, "mailbox_quota", "info", 60), row(5, "allowance", "", 200), row(6, "mailbox_deleted", "info"), row(7, "disabled")), [
    "Turned off email and deleted its mail", "Deleted info@example.com", "Changed the allowance to 200 MiB", "Changed the size of info@example.com to 60 MiB",
    "Gave info@example.com a new password", "Made info@example.com (50 MiB)", "Turned on email with 1024 MiB",
  ]);
  // What the mail server refused, or did not confirm, is one line that does not say it was done.
  assert.deepEqual(words(row(1, "mailbox_created", "info", 50), row(2, "refused", "info"), row(3, "mailbox_deleted", "info"), row(4, "failed", "info"), row(5, "enabled", "", 1024), row(6, "refused")), [
    "Tried to turn on email with 1024 MiB; the mail server refused it", "Tried to delete info@example.com; the mail server did not confirm it", "Tried to make info@example.com (50 MiB); the mail server refused it",
  ]);
  // A suspend whose mailboxes did not follow says nothing about the change before it.
  assert.deepEqual(words(row(1, "enabled", "", 1024), row(2, "failed")), ["The mail server did not confirm a change", "Turned on email with 1024 MiB"]);
  // The change of the oldest row shown is not shown itself.
  assert.deepEqual(words(row(9, "refused", "info")), ["The mail server refused a change to info@example.com"]);
  assert.equal(api.actorWords("local-operator", false), "local-operator");
  assert.equal(api.actorWords("you", true), "you");
  assert.match(api.actorWords("host", true, "HostLelo"), /HostLelo/);
});
