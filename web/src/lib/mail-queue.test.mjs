// The mail queue: words, checks and requests, with synthetic answers; no
// server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./mail-queue.ts", import.meta.url), "utf8");
const api = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const account = "a".repeat(32);
const owner = { kind: "mailbox", account_id: account, website: "shop.example", name: "info" };
const recipient = (change = {}) => ({ address: "ann@gone.example", attempts: 3, next_try: "2027-01-01T08:00:00Z", why: "answer", server: "mx.gone.example", code: 451, enhanced: "4.7.1", answer: "Try later", ...change });
const message = (id, change = {}) => ({ id, sender: "info@shop.example", owner, bytes: 2048, since: "2027-01-01T05:00:00Z", next_try: "2027-01-01T08:00:00Z", attempts: 3, to: [recipient()], ...change });
const sender = (change = {}) => ({ sender: "info@shop.example", owner, messages: 2, recipients: 2, bytes: 4096, oldest: "2027-01-01T05:00:00Z", ...change });
const queue = (change = {}) => ({ $schema: "http://127.0.0.1/MailQueueReport.json", available: true, total: 2, read: 2, matching: 2, offset: 0, page_size: 50, senders: [sender()], messages: [message("a1"), message("b2")], ids: ["a1", "b2"], ...change });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const read = (change) => api.parseMailQueue(queue(change));
const one = (change) => read({ messages: [message("a1", change)] }).messages[0];

async function withFetch(answer, work) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init) => { calls.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], body: init.body }); return answer(url, init); };
  try { await work(); } finally { globalThis.fetch = original; }
  return calls;
}

test("the server's answer is read strictly", () => {
  const got = read();
  assert.equal(got.messages[0].to[0].gave_up, false);
  assert.equal(got.messages[0].to_more, 0);
  assert.deepEqual(read({ senders: [sender({ sender: "<>", owner: { kind: "notice" } })] }).senders[0].owner, { kind: "notice" });
  for (const wrong of [{ total: -1 }, { ids: ["A1"] }, { ids: ["a".repeat(14)] }, { messages: [message("a/b")] }, { messages: [message("a1", { since: "soon" })] }, { messages: [message("a1", { owner: { kind: "admin" } })] },
    { messages: [message("a1", { owner: { ...owner, account_id: "../x" } })] }, { messages: [message("a1", { to: [{}] })] }, { senders: [sender({ oldest: 1 })] }, { page_size: 0 }, { senders: null }]) assert.equal(read(wrong), undefined, JSON.stringify(wrong));
  for (const wrong of [null, [], {}]) assert.equal(api.parseMailQueue(wrong), undefined);
  assert.equal(api.parseQueueChange({ done: 1, gone: 0, failed: 0 }, 2), undefined, "it has to add up");
});

test("every reason the Panel helper gives has its own sentence, with no number in it", () => {
  const broker = readFileSync(new URL("../../../internal/hostaccounts/mailqueue.go", import.meta.url), "utf8").match(/mailQueueReasons = map\[string\]string\{([^}]+)\}/)[1];
  const words = new Set([...broker.matchAll(/: +"(\w+)"/g)].map((m) => m[1]));
  assert.ok(words.size >= 6);
  const other = api.whyText(recipient({ why: "other" }));
  for (const why of words) {
    const text = api.whyText(api.parseMailQueue(queue({ messages: [message("a1", { to: [recipient({ why })] })] })).messages[0].to[0]);
    assert.notEqual(text, other, why);
    assert.match(text, /^[A-Z].*\.$/, why);
    assert.doesNotMatch(text, /\d|SMTP|MX|TLS/, why);
  }
  const answer = (enhanced, gave_up = false) => api.whyText({ ...recipient({ enhanced }), gave_up });
  assert.match(answer("4.2.2"), /is full/);
  assert.match(answer("5.1.1"), /does not accept this address/);
  assert.match(answer("4.7.1"), /its own rules/);
  assert.match(answer(""), /try again later/);
  assert.match(answer("", true), /refused it/);
  assert.match(api.whyText(recipient({ why: "", attempts: 0 })), /not been tried/);
});

test("a message's reasons, recipients and technical details", () => {
  const m = one({ to: [recipient({ address: "a@far.example", why: "connection", code: undefined, enhanced: undefined }), recipient(), recipient({ address: "bob@gone.example" })], to_more: 2, delivered: 1 });
  assert.deepEqual(api.reasons(m).map((r) => r.recipients), [2, 1]);
  assert.equal(api.moreRecipients(m), "and 2 more addresses");
  assert.equal(api.deliveredText(m), "1 other address has it already.");
  const technical = api.technicalText(m).split("\n");
  assert.equal(technical[1], "ann@gone.example: mx.gone.example: 451 4.7.1 Try later; attempts 3; next try 2027-01-01T08:00:00Z");
  assert.equal(technical.at(-1), "Message a1, since 2027-01-01T05:00:00Z");
  assert.match(api.technicalText(one({ to: [recipient({ gave_up: true, next_try: undefined })] })), /no further try/);
  assert.deepEqual([0, 1, 2, 9].map(api.attemptsText), ["Not tried yet", "Tried once", "Tried twice", "Tried 9 times"]);
});

test("who a sender is, and when it stands out", () => {
  assert.deepEqual([api.ownerText(owner), api.ownerAddress(owner)], ["Mailbox of", "shop.example"]);
  const forwarder = { ...owner, kind: "forwarder", name: "sales" };
  assert.deepEqual([api.ownerText(forwarder), api.ownerAddress(forwarder)], ["Came from outside to the forwarder", "sales@shop.example"]);
  assert.equal(api.ownerAddress({ kind: "other" }), "");
  assert.equal(api.senderName("<>"), "The mail server itself");
  assert.equal(api.senderCount(sender({ messages: 1, recipients: 1200 })), `1 message to ${(1200).toLocaleString()} addresses`);
  const q = read({ total: 90, read: 90 });
  assert.equal(api.standsOut(sender({ messages: 60 }), q), true);
  assert.equal(api.standsOut(sender({ messages: 40 }), q), false, "a few are no alarm");
  assert.equal(api.standsOut(sender({ messages: 60, owner: { kind: "forwarder" } }), q), false);
});

test("the address, the pages and the sentence over the list", () => {
  assert.deepEqual(api.queueView({ from: "info@shop.example", page: "3" }), { sender: "info@shop.example", page: 3 });
  for (const page of ["0", "-1", "1.5", "x", "42", undefined]) assert.equal(api.queueView({ page }).page, 1);
  assert.deepEqual(api.queueSearch({ sender: "", page: 1 }), { from: undefined, page: undefined });
  const long = read({ total: 3000, read: 2000, matching: 120, offset: 50 });
  assert.deepEqual([api.pageCount(long), api.shownPage(long)], [3, 2]);
  assert.match(api.queueText(long), /looks at the 2,?000 that are tried next/);
  assert.equal(api.queueText(read({ total: 1, read: 1 })), "1 message waits to leave this server.");
});

test("what is ticked, and what the dialog and the outcome say", () => {
  const q = read({ matching: 3, total: 3, read: 3, ids: ["a1", "b2", "c3"] });
  const ticked = api.stillTicked(new Set(["a1", "gone", "c3"]), q);
  assert.deepEqual(ticked, ["a1", "c3"]);
  assert.equal(api.pageTicked(ticked, q.messages), "some");
  assert.equal(api.tickAllText(ticked, q, ""), "");
  assert.equal(api.tickAllText(["a1", "b2"], q, "info@shop.example"), "Tick all 3 from this sender");
  assert.equal(api.tickAllText(["a1", "b2"], { ...q, matching: 900 }, ""), "Tick the first 3");
  assert.equal(api.tickAllText(["a1", "b2", "c3"], q, ""), "");
  assert.equal(api.removeQuestion(12), "Remove 12 messages from the queue?");
  for (const n of [1, 12]) assert.match(api.removeWords(n), /not told.*cannot be undone/);
  assert.equal(api.changeWords("remove", { done: 2, gone: 1, failed: 0 }), "2 messages removed. 1 message was not in the queue any more.");
  assert.match(api.changeWords("retry", { done: 0, gone: 0, failed: 2 }), /^2 messages were being sent at that moment and stay as they are\. Try again in a few minutes\.$/);
});

test("the requests name ids only, and a change needs a session", async () => {
  const calls = await withFetch((url) => json(url.includes("/re") ? { done: 1, gone: 1, failed: 0 } : queue()), async () => {
    await api.getMailQueue({ sender: "", page: 1 });
    await api.getMailQueue({ sender: "<>", page: 3 });
    await api.changeMailQueue("retry", ["a1", "b2"], "token");
    await api.changeMailQueue("remove", ["a1", "b2"], "token");
    await assert.rejects(api.changeMailQueue("remove", ["a1"], ""), { status: 401 });
  });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.csrf, c.body]), [
    ["GET", "/api/v1/mail-queue", undefined, undefined],
    ["GET", "/api/v1/mail-queue?sender=%3C%3E&offset=100", undefined, undefined],
    ["POST", "/api/v1/mail-queue/retry", "token", '{"ids":["a1","b2"]}'],
    ["POST", "/api/v1/mail-queue/remove", "token", '{"ids":["a1","b2"]}'],
  ]);
});

test("an error says what happened, why, and what to do next, and never an address", async () => {
  const answer = (status, body) => () => json(body, status);
  const view = { sender: "info@shop.example", page: 1 };
  await withFetch(answer(409, { detail: "Set up before.", error: "mail_queue_old", errors: [{ message: "run\ninstall.sh" }] }), () =>
    assert.rejects(api.getMailQueue(view), { old: true, why: "Set up before.", technical: "GET /api/v1/mail-queue returned HTTP 409; run install.sh" }));
  await withFetch(answer(503, { detail: "No answer." }), () => assert.rejects(api.changeMailQueue("remove", ["a1"], "t"), { message: "The panel could not confirm that the messages were removed.", old: false }));
  await withFetch(answer(500, {}), () => assert.rejects(api.getMailQueue(view), { message: "The mail queue could not be loaded.", why: "The server answered with an error (HTTP 500)." }));
  await withFetch(answer(200, { done: 5, gone: 0, failed: 0 }), () => assert.rejects(api.changeMailQueue("retry", ["a1"], "t"), { message: "The panel could not confirm that the messages are tried again." }));
  await withFetch(() => { throw new TypeError("network"); }, () => assert.rejects(api.getMailQueue(view), { why: "The panel could not reach its server." }));
});
