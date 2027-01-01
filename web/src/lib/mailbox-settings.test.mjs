// One mailbox's automatic reply and spam settings (mailbox-settings.ts): the
// answer is read strictly, what a person typed is checked by the helper's
// rules and sent as it is, and each change stands on the version the person
// saw. The answers have the Go handler's shape
// (internal/api/website_email_settings.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const emailURL = moduleURL(read("./website-email-api.ts").replace('"./sites-api"', JSON.stringify(moduleURL(read("./sites-api.ts")))).replace('"./your-host"', JSON.stringify(moduleURL(read("./your-host.ts")))));
const api = await import(moduleURL(read("./mailbox-settings.ts").replaceAll('"./website-email-api"', JSON.stringify(emailURL))));
const go = readFileSync(new URL("../../../internal/hostaccounts/mailsettings.go", import.meta.url), "utf8");

const id = "0123456789abcdef0123456789abcdef";
const answer = {
  $schema: "http://127.0.0.1/schemas/WebsiteMailboxSettings.json",
  account_id: id, revision: 7, domain: "example.com", name: "info",
  reply: { on: true, subject: "Away", text: "Back on Monday.\nAnna", last_day: "2027-01-12" },
  spam: { folder: "junk", never: ["@partner.test"], always: [] },
  today: "2027-01-01", timezone: "Europe/Berlin", version: "0a".repeat(16),
};
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2027-01-01T10:15:00Z" };
const january = new Date("2027-01-01T12:00:00Z");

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
  const got = api.parseMailboxSettings(answer);
  assert.deepEqual(got.reply, { on: true, subject: "Away", text: "Back on Monday.\nAnna", first_day: "", last_day: "2027-01-12" });
  assert.deepEqual([got.spam, got.others, got.timezone], [answer.spam, 0, "Europe/Berlin"]);
  assert.equal(api.parseMailboxSettings({ ...answer, others: 3 }).others, 3);
  assert.deepEqual(api.parseMailboxSettings({ ...answer, reply: { on: false } }).reply, { on: false, subject: "", text: "", first_day: "", last_day: "" });
  for (const wrong of [
    null, { ...answer, account_id: "x" }, { ...answer, name: "Info" }, { ...answer, today: "" }, { ...answer, today: "2027-02-30" }, { ...answer, timezone: "" }, { ...answer, version: "1" }, { ...answer, version: undefined },
    { ...answer, reply: undefined }, { ...answer, reply: { on: "yes" } }, { ...answer, reply: { on: true, text: ["a"] } }, { ...answer, reply: { on: true, last_day: "12 January" } }, { ...answer, reply: { on: true, first_day: null } },
    { ...answer, spam: { ...answer.spam, folder: "refuse" } }, { ...answer, spam: { folder: "junk", never: null, always: [] } }, { ...answer, spam: { ...answer.spam, always: [""] } }, { ...answer, others: -1 },
  ]) assert.equal(api.parseMailboxSettings(wrong), undefined, JSON.stringify(wrong)?.slice(0, 90));
});

test("the form starts with what goes on, and with the words of the last reply", () => {
  const settings = api.parseMailboxSettings(answer);
  assert.deepEqual(api.replyDraft(settings), settings.reply);
  // On its last day it still replies; the day after it has ended.
  assert.equal(api.replyEnded({ ...settings, today: "2027-01-12" }), false);
  const over = { ...settings, today: "2027-01-13" };
  assert.equal(api.replyEnded(over), true);
  assert.deepEqual(api.replyDraft(over), { on: false, subject: "Away", text: "Back on Monday.\nAnna", first_day: "", last_day: "" });
  assert.deepEqual(api.replyDraft({ ...settings, reply: { ...settings.reply, on: false } }), { on: false, subject: "Away", text: "Back on Monday.\nAnna", first_day: "", last_day: "" });
});

test("a reply is checked as the helper checks it", () => {
  const draft = { on: true, subject: "Away", text: "Back soon", first_day: "", last_day: "" }, today = "2027-01-01";
  const check = (part) => api.checkReply({ ...draft, ...part }, today);
  assert.deepEqual(check({}), {});
  assert.deepEqual(check({ first_day: "2026-12-20", last_day: "2027-01-01" }), {});
  assert.match(check({ subject: " \n" }).subject, /^Enter a subject/);
  assert.deepEqual(check({ subject: "م".repeat(120) }), {});
  assert.match(check({ subject: "x".repeat(121) }).subject, /at most 120 characters\. There are 121/);
  // A subject in a script such as Chinese is over the mail server's bytes first.
  assert.deepEqual(check({ subject: "日".repeat(98) }), {});
  assert.match(check({ subject: "日".repeat(100) }).subject, /too long by 2 characters\. Shorten it/);
  assert.match(check({ subject: "👋".repeat(74) }).subject, /too long by 1 character\./);
  assert.match(check({ text: " \n\t" }).text, /^Enter what/);
  // The bounds are the mail server's, in bytes, a line's end as two of them.
  assert.deepEqual(check({ text: "x".repeat(2047) }), {});
  assert.match(check({ text: "x".repeat(2048) }).text, /too long by 1 character\./);
  assert.deepEqual(check({ text: "م".repeat(1023) }), {});
  assert.match(check({ text: "م".repeat(1030) }).text, /too long by 7 characters/);
  assert.deepEqual(check({ text: `a${"\nb".repeat(682)}` }), {});
  assert.match(check({ text: `a${"\nb".repeat(683)}` }).text, /too long by 2 characters/);
  assert.match(check({ last_day: "2026-12-31" }).last, /is over/);
  assert.match(check({ first_day: "2027-01-05", last_day: "2027-01-04" }).last, /first day or a later one/);
  assert.match(check({ first_day: "12027-01-05" }).first, /year/);
  assert.match(check({ last_day: "2127-01-05" }).last, /year/);
  assert.match(check({ last_day: "2027-13-01" }).last, /^Enter a/);
  for (const [name, bound] of Object.entries({ maxReplySubject: api.maxReplySubject, maxReplySubjectBytes: api.maxReplySubjectBytes, maxReplyText: api.maxReplyBytes, maxSenders: api.maxSenders })) assert.match(go, new RegExp(`\\t${name} += ${bound}\\n`), name);
  // Signs that nobody sees are left out; what a person typed stays.
  assert.equal(api.cleanText("\u0007Hello,\r\n\r\n.\rtext:\t\"x\"; \u0000\u200bمرحبا 🌴 \n"), "Hello,\n\n.\ntext:\t\"x\"; \u200bمرحبا 🌴");
  assert.equal(api.cleanSubject(" Away\r\nBcc: x@evil.test "), "Away Bcc: x@evil.test");
});

test("senders are read as people write them, and checked as the helper checks them", () => {
  assert.deepEqual(api.senderList(" Anna@Example.net, *@shop.test\nshop.test;@SHOP.test\n\nspam.test "), ["anna@example.net", "@shop.test", "@spam.test"]);
  assert.deepEqual(api.senderList(" \n"), []);
  assert.deepEqual(api.checkSpam(["a@b.test", "@c.test"], ["d@e.test"]), { never: undefined, always: undefined });
  for (const bad of ["anna", "@", "@localhost", "a@b", "a@@b.test", "*", "a b@c_d.test".replace(" ", ""), "@-b.test", "<a@b.test>", "news*@b.test"]) assert.ok(api.checkSpam([bad], []).never?.startsWith(`“${bad}” is not a sender. `), bad);
  // Typed with spaces, each word is an entry, and the sentence names the first
  // that is none.
  assert.equal(api.checkSpam(api.senderList("not a sender!"), []).never, "“not” is not a sender. Enter a whole address, such as name@example.com, or @example.com for everyone there.");
  assert.match(api.checkSpam([], ["@münchen.test"]).always, /plain letters/);
  const many = Array.from({ length: 101 }, (_, i) => `a${i}@b.test`);
  assert.deepEqual(api.checkSpam(many.slice(1), many.slice(0, 1)), { never: undefined, always: undefined });
  assert.match(api.checkSpam(many, []).never, /at most 100 senders\. There are 101/);
  assert.match(api.checkSpam(["a@b.test", "@c.test"], ["@c.test"]).always, /^“@c\.test” is on both lists/);
});

test("the list and the outcome say when a mailbox replies", () => {
  const line = (days) => api.replyLine(days, january, "en-GB");
  assert.equal(line({}), "Replies automatically");
  assert.equal(line({ until: "2027-01-12" }), "Replies automatically until 12 January");
  assert.equal(line({ from: "2027-01-05", until: "2028-01-12" }), "Replies automatically from 5 January until 12 January 2028");
  const settings = api.parseMailboxSettings(answer), says = (part) => api.replyOutcome({ ...settings, reply: { ...settings.reply, ...part } }, january, "en-GB");
  assert.equal(says({}), "info@example.com replies automatically until 12 January.");
  assert.equal(says({ first_day: "2027-01-01", last_day: "" }), "info@example.com replies automatically.");
  assert.equal(says({ first_day: "2027-01-02", last_day: "" }), "info@example.com replies automatically from 2 January.");
  assert.equal(says({ on: false }), "info@example.com no longer replies automatically.");
});

test("a change names what the person saw, and its answer is the mail server's", async () => {
  let calls = server([200, answer]);
  const shown = await api.getMailboxSettings(id, "info");
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/email/mailboxes/info/settings`);
  calls = server([200, session], [200, { ...answer, reply: { on: false, subject: "Away" } }]);
  assert.equal((await api.setReply(shown, { ...shown.reply, on: false })).reply.on, false);
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/email/mailboxes/reply`);
  assert.equal(calls[1].init.headers["X-CSRF-Token"], session.csrf_token);
  // Off, nothing that was typed goes with it.
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_version: answer.version, name: "info", on: false });
  calls = server([200, session], [200, answer]);
  const hostile = "\"; redirect \"x@evil.test\";\n.\ntext:\n.\n{\"on\":false}";
  await api.setReply(shown, { on: true, subject: 'He said "no"', text: hostile, first_day: "2027-01-02", last_day: "" });
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_version: answer.version, name: "info", on: true, subject: 'He said "no"', text: hostile, first_day: "2027-01-02", last_day: "" });
  calls = server([200, session], [200, answer]);
  await api.setSpam(shown, { folder: "inbox", never: ["a@b.test"], always: [] });
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/email/mailboxes/spam`);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_version: answer.version, name: "info", folder: "inbox", never: ["a@b.test"], always: [] });
});

test("a refusal and a lost answer say what happened and what to do", async () => {
  const shown = api.parseMailboxSettings(answer);
  const refused = async (work, ...answers) => { server(...answers); try { await work(); } catch (error) { return error; } assert.fail("no error"); };
  const gone = "There is no mailbox with this name. It may have been deleted. Reload the page to see the mailboxes as they are now.";
  let e = await refused(() => api.getMailboxSettings(id, "info"), [404, { title: "Not Found", detail: gone }]);
  assert.deepEqual([e.message, e.why, e.next], ["This mailbox's settings could not be loaded.", gone, ""]);
  e = await refused(() => api.getMailboxSettings(id, "info"), [200, { ...answer, name: "sales" }]);
  assert.match(`${e.message} ${e.why}`, /could not be loaded\. The server's answer was not in the form/);
  e = await refused(() => api.setReply(shown, shown.reply), [200, session], [409, { detail: "It changed. Open it again." }]);
  assert.deepEqual([e.message, e.why, e.next], ["The automatic reply was not changed.", "It changed. Open it again.", ""]);
  e = await refused(() => api.setSpam(shown, shown.spam), [200, session], [503, { detail: "The mail server did not confirm the change, so the panel cannot tell whether it was made." }]);
  assert.equal(e.message, "The panel could not confirm the change.");
  e = await refused(() => api.setReply(shown, shown.reply), [200, session], [200, { ...answer, version: "1" }]);
  assert.match(`${e.message} ${e.why}`, /could not confirm the change\. .*cannot tell whether/);
  e = await refused(() => api.setReply({ ...shown, account_id: "x" }, shown.reply));
  assert.equal(e.status, 404);
  // What a reply says is in no error.
  for (const answers of [[[500, undefined]], [[200, session], [500, undefined]], [[200, session], [422, { detail: "No." }]]]) {
    e = await refused(() => api.setReply(shown, { ...shown.reply, text: "Sentinel-Word" }), ...answers);
    assert.doesNotMatch(JSON.stringify([e.message, e.why, e.next, e.technical]), /Sentinel/);
  }
});
