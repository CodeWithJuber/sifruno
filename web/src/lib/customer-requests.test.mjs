// What a customer asks its host for (customer-requests.ts): the texts'
// rules, which are the server's (internal/customerrequests TestTexts has the
// same cases), the answers against the Go handlers' own fields, the admin's
// two lists and the requests. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const cr = await import(moduleURL(read("./customer-requests.ts").replace('"./website-note"', JSON.stringify(moduleURL(read("./website-note.ts"))))));
const handlers = read("../../../internal/api/customer_requests.go");
const store = read("../../../internal/customerrequests/store.go");

const id = (n) => String(n).repeat(32);
const open = { id: id(1), kind: "disk", text: "5 GB more", state: "open", sent_at: "2027-01-02T08:00:00Z", sent_by: "bakery" };
const done = { ...open, id: id(2), kind: "php", text: "", state: "done", answered_at: "2027-01-02T09:00:00Z", note: "PHP 8.4 runs now." };
const forAdmin = (r, more = {}) => ({ ...r, account_id: id("a"), domain: "bakery.example.com", customer: "bakery", customer_name: "The Bakery", customer_there: true, customer_reads: true, email: "bakery@example.com", revision: r.state === "open" ? 1 : 2, ...(r.state === "open" ? {} : { answered_by: "admin", told: "waiting", told_why: "No connection." }), ...more });

// Answers the next requests, one after the other, and records them.
async function withFetch(answers, work) {
  const calls = [], old = globalThis.fetch;
  globalThis.fetch = async (url, init) => {
    calls.push({ url, method: init.method, headers: init.headers, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    const answer = answers.shift();
    if (answer instanceof Error) throw answer;
    return new Response(JSON.stringify(answer[1]), { status: answer[0], headers: { "Content-Type": "application/json" } });
  };
  try { return { value: await work().then((ok) => ({ ok }), (error) => ({ error })), calls }; } finally { globalThis.fetch = old; }
}

// The JSON names of a Go struct: with a star for one that may be left out.
function goFields(name) {
  const body = new RegExp(`^type ${name} struct \\{\\n([\\s\\S]*?)^\\}`, "m").exec(handlers)[1];
  return body.trim().split("\n").flatMap((line) => {
    const tag = /`json:"(\w+)(,omitempty)?"/.exec(line);
    return tag ? [tag[1] + (tag[2] ? "*" : "")] : goFields(line.trim());
  });
}

test("the texts: the server's rules and words", () => {
  for (const [name, kind, text, why] of [
    ["a kind alone is enough", "disk", " \n", ""],
    ["something else needs words", "other", " \u200b ", "Write what you need."],
    ["lines from any browser", "php", " One\r\nTwo\u2028Three ", ""],
    ["1000 letters of two units", "other", "😀".repeat(1000), ""],
    ["1001 letters", "other", "a".repeat(1001), "The text is 1001 letters long; it can be at most 1000. Shorten it. Nothing changed."],
    ["a hidden control character", "other", "A\u0007B", "The text has a hidden control character. Write it again without it. Nothing changed."],
    ["half a letter", "other", "A\ud800B", "The text is not valid text. Nothing changed."],
  ]) assert.equal(cr.textProblem(kind, text), why, name);
  assert.equal(cr.answerProblem("a".repeat(500)), "");
  assert.equal(cr.answerProblem("a".repeat(501)), "The note is 501 letters long; it can be at most 500. Shorten it. Nothing changed.");
});

test("the kinds, the states and the limits are the server's", () => {
  const go = (name) => new RegExp(`\\b${name}\\s+= (\\d+|"\\w+")`).exec(store)?.[1];
  assert.deepEqual(cr.kinds, ["KindDisk", "KindEmail", "KindPHP", "KindOther"].map((name) => JSON.parse(go(name))));
  assert.deepEqual(Object.keys(cr.stateWords), ["StateOpen", "StateDone", "StateDeclined"].map((name) => JSON.parse(go(name))));
  assert.deepEqual([cr.textLimit, cr.noteLimit, cr.mostOpen], ["MaxText", "MaxNote", "MaxOpen"].map((name) => Number(go(name))));
  assert.deepEqual([cr.mostAnswered(false), cr.mostAnswered(true)], ["MaxAnswered", "MaxResellerAnswered"].map((name) => Number(go(name))));
  assert.ok(handlers.includes('"/api/v1/customer-requests"') && read("../../../internal/api/reseller_requests.go").includes('"/api/v1/my-customer-requests"'));
  for (const kind of cr.kinds) assert.ok(cr.kindWords[kind] && cr.kindHint[kind], kind);
});

test("an answer has the handlers' fields, no more and no less", () => {
  const names = (value, optional) => Object.keys(value).map((key) => key + (optional.includes(key) ? "*" : "")).sort();
  const optional = ["answered_at", "note", "answered_by", "told", "told_why"];
  assert.deepEqual(goFields("WebsiteRequests"), ["can_ask", "host", "items"]);
  assert.deepEqual(goFields("CustomerRequests"), ["open", "mail_set", "items"]);
  assert.deepEqual(names(done, optional), goFields("WebsiteRequest").sort());
  assert.deepEqual(names(forAdmin(done), optional), goFields("CustomerRequest").sort());
  // What the parsers keep: every field, and not Huma's $schema.
  assert.deepEqual(cr.parseWebsiteRequests({ $schema: "x", can_ask: true, host: "HostCo", items: [open, done] }), { can_ask: true, host: "HostCo", items: [open, done] });
  assert.deepEqual(cr.parseCustomerRequests({ $schema: "x", open: 1, mail_set: true, items: [forAdmin(open), forAdmin(done)] }), { open: 1, mail_set: true, items: [forAdmin(open), forAdmin(done)] });
});

test("an answer of another shape is none", () => {
  for (const wrong of [null, [], {}, { ...open, id: "1" }, { ...open, kind: "money" }, { ...open, kind: "toString" }, { ...open, state: "withdrawn" }, { ...open, state: "toString" }, { ...open, text: 5 }, { ...open, sent_at: "Friday" }, { ...open, sent_by: undefined }, { ...open, note: "x" }, { ...done, answered_at: undefined }, { ...done, note: 5 }]) {
    assert.equal(cr.parseWebsiteRequests({ can_ask: true, host: "", items: [open, wrong] }), undefined, JSON.stringify(wrong));
    assert.equal(cr.parseCustomerRequest(wrong && !Array.isArray(wrong) ? forAdmin(wrong) : wrong), undefined, JSON.stringify(wrong));
  }
  for (const wrong of [{ account_id: "x" }, { domain: 1 }, { customer: null }, { customer_name: undefined }, { customer_there: "yes" }, { customer_reads: undefined }, { revision: 0 }, { answered_by: 1 }, { email: undefined }, { told: "sent" }]) assert.equal(cr.parseCustomerRequest(forAdmin(open, wrong)), undefined, JSON.stringify(wrong));
  for (const wrong of [{ host: "", items: [] }, { can_ask: "yes", host: "", items: [] }, { can_ask: true, host: "", items: null }, { can_ask: true, items: [] }]) assert.equal(cr.parseWebsiteRequests(wrong), undefined);
  for (const wrong of [{ told: "toString" }, { told: 1 }, { told_why: 5 }]) assert.equal(cr.parseCustomerRequest(forAdmin(done, wrong)), undefined, JSON.stringify(wrong));
  assert.equal(cr.parseCustomerRequests({ open: 2, mail_set: true, items: [forAdmin(open)] }), undefined, "the count is the list's");
  assert.equal(cr.parseCustomerRequests({ open: 1, items: [forAdmin(open)] }), undefined, "no word on the email account");
});

test("the admin's lists: open ones newest first, then the answered ones by their answer", () => {
  const early = forAdmin({ ...done, id: id(3), answered_at: "2027-01-02T08:30:00Z" });
  const list = { open: 2, mail_set: true, items: [forAdmin({ ...open, id: id(4) }), early, forAdmin(done), forAdmin(open)] };
  assert.deepEqual(cr.openRequests(list).map((r) => r.id), [id(4), id(1)]);
  assert.deepEqual(cr.answeredRequests(list).map((r) => r.id), [id(2), id(3)]);
  const next = cr.withAnswer(list, forAdmin({ ...done, id: id(1) }));
  assert.deepEqual([next.open, next.mail_set], [1, true]);
  assert.deepEqual(next.items.map((r) => r.state), ["open", "done", "done", "done"]);
});

test("the email about an answer: when it can go, and while the page looks again", () => {
  const go = (name) => new RegExp(`\\b${name}\\s+= "(\\w+)"`).exec(store)?.[1];
  assert.deepEqual(Object.keys(cr.toldWords), ["ToldWaiting", "ToldSent", "ToldFailed", "ToldUnknown"].map(go));
  assert.equal(cr.noEmailWhy({ mail_set: true }, forAdmin(open)), "");
  assert.match(cr.noEmailWhy({ mail_set: false }, forAdmin(open)), /no account for outgoing email/);
  assert.match(cr.noEmailWhy({ mail_set: true }, forAdmin(open, { email: "" })), /no email address, or its sign-in is off/);
  assert.match(cr.noEmailWhy({ mail_set: true }, forAdmin(open), true), /does not email your customers/);
  // The form already says that nobody reads the answer.
  assert.equal(cr.noEmailWhy({ mail_set: false }, forAdmin(open, { customer_reads: false, email: "" })), "");
  const list = (more) => ({ open: 0, mail_set: true, items: [forAdmin(done, { told_why: undefined, ...more })] });
  // The time is the page's own, whatever the server's clock says.
  const seen = new Map();
  assert.equal(cr.awaitsEmail(list(), seen, 5000), true);
  assert.equal(cr.awaitsEmail(list(), seen, 5000 + cr.tellSoon - 1), true);
  assert.equal(cr.awaitsEmail(list(), seen, 5000 + cr.tellSoon), false, "not without end");
  assert.equal(cr.awaitsEmail(list({ told: "sent" }), new Map(), 5000), false);
  assert.equal(cr.awaitsEmail(list({ told_why: "No connection." }), new Map(), 5000), false, "the next try is minutes away");
  // Said to a screen reader once, when it changes.
  assert.equal(cr.emailNews(undefined, list({ told: "sent" })), "");
  assert.equal(cr.emailNews(list(), list()), "");
  assert.equal(cr.emailNews(list(), list({ told: "sent" })), cr.toldWords.sent);
  assert.equal(cr.emailNews(list(), list({ told_why: "No connection." })), `${cr.toldWords.waiting} No connection.`);
  assert.equal(cr.emailNews(list({ told: "sent" }), list({ told: "sent" })), "");
});

test("where the admin changes what is asked for is there", () => {
  assert.deepEqual(Object.keys(cr.whereToChange), ["disk", "email", "php"]);
  assert.ok(read("../websites/LimitsSection.tsx").includes(`id="${cr.whereToChange.disk.hash}"`));
  assert.ok(read("../WebsitesPage.tsx").includes(`id="${cr.whereToChange.php.hash}"`));
  // A reseller changes the mailboxes itself, within the plan, and asks its host for the rest.
  assert.deepEqual(Object.keys(cr.whereResellerChanges), ["disk", "email", "php"]);
  for (const places of Object.values(cr.whereResellerChanges)) assert.ok(read("../websites/AskHost.tsx").includes(`id="${places.at(-1).hash}"`));
  assert.deepEqual(cr.whereResellerChanges.email.map((place) => place.label), ["Open Email", "Ask your host for it"]);
  // The email to the admins leads to the page.
  assert.match(read("../shell/pages.ts"), /\{ id: "requests", path: "\/requests"/);
  assert.ok(read("../../../internal/customerrequests/mail.go").includes("/requests"));
});

test("the requests: what each one sends", async () => {
  const site = id("a"), list = { can_ask: true, host: "", items: [open] };
  const base = `/api/v1/websites/sites/${site}`;
  const got = await withFetch([[200, list]], () => cr.getWebsiteRequests(site));
  assert.deepEqual(got.value.ok, list);
  assert.deepEqual([got.calls[0].method, got.calls[0].url, got.calls[0].body, got.calls[0].headers["X-CSRF-Token"]], ["GET", `${base}/requests`, undefined, undefined]);
  const sent = await withFetch([[200, list]], () => cr.sendRequest(site, "other", " One\r\nTwo ", "csrf"));
  assert.deepEqual([sent.calls[0].method, sent.calls[0].url, sent.calls[0].body, sent.calls[0].headers["X-CSRF-Token"]], ["POST", `${base}/request-send`, { kind: "other", text: "One\nTwo" }, "csrf"]);
  const back = await withFetch([[200, { ...list, items: [] }]], () => cr.withdrawRequest(site, open.id, "csrf"));
  assert.deepEqual([back.calls[0].url, back.calls[0].body], [`${base}/request-withdraw`, { request_id: open.id }]);
  const all = await withFetch([[200, { open: 0, mail_set: false, items: [] }]], () => cr.getCustomerRequests());
  assert.deepEqual([all.calls[0].url, all.value.ok], ["/api/v1/customer-requests", { open: 0, mail_set: false, items: [] }]);
  // A reseller's page: its own two routes, and no word of an email.
  const mine = await withFetch([[200, { open: 0, mail_set: false, items: [] }]], () => cr.getCustomerRequests({ mine: true }));
  assert.equal(mine.calls[0].url, "/api/v1/my-customer-requests");
  const byReseller = await withFetch([[200, forAdmin(done)]], () => cr.answerRequest(forAdmin(open), "declined", "", true, "csrf", true));
  assert.deepEqual([byReseller.calls[0].url, byReseller.calls[0].body], [`/api/v1/my-customer-requests/${open.id}/answer`, { state: "declined", note: "", expected_revision: 1 }]);
  const answered = await withFetch([[200, forAdmin(done)]], () => cr.answerRequest(forAdmin(open), "done", " Yes ", true, "csrf"));
  assert.deepEqual([answered.calls[0].url, answered.calls[0].body], [`/api/v1/customer-requests/${open.id}/answer`, { state: "done", note: "Yes", email: true, expected_revision: 1 }]);
});

test("nothing is sent for a text the server refuses, or without a session", async () => {
  for (const work of [() => cr.sendRequest(id("a"), "other", " ", "csrf"), () => cr.sendRequest(id("a"), "disk", "", ""), () => cr.withdrawRequest(id("a"), open.id, ""), () => cr.answerRequest(forAdmin(open), "done", "a".repeat(501), false, "csrf")]) {
    const { value, calls } = await withFetch([], work);
    assert.ok(value.error instanceof cr.CustomerRequestError);
    assert.equal(calls.length, 0);
  }
});

test("a failure says what happened, why and what next, each reader its own step", async () => {
  const fail = async (answer, work) => (await withFetch([answer], work)).value.error;
  const send = () => cr.sendRequest(id("a"), "disk", "", "csrf");
  const full = await fail([409, { detail: "You have 3 open requests for this website." }], send);
  assert.deepEqual([full.message, full.why, full.next, full.stale], ["The request was not sent.", "You have 3 open requests for this website.", "", false]);
  const stale = await fail([409, { detail: "Another admin answered this request." }], () => cr.answerRequest(forAdmin(open), "done", "", false, "csrf"));
  assert.deepEqual([stale.message, stale.why, stale.stale], ["The answer was not saved.", "Another admin answered this request.", true]);
  const gone = await fail([404, { detail: "This request is no longer here." }], () => cr.withdrawRequest(id("a"), open.id, "csrf"));
  assert.equal(gone.stale, true);
  const damaged = await fail([503, { detail: "The file is damaged.", errors: [{ message: "/state/customer-requests/requests.json: x" }] }], () => cr.getCustomerRequests());
  assert.match(damaged.technical, /HTTP 503; \/state\/customer-requests/);
  const lost = await fail(new TypeError("network"), send);
  assert.deepEqual([lost.message, lost.next, lost.customerNext], ["The panel could not confirm that the request was sent.", "Reload the page to see whether it is there.", undefined]);
  // A customer is not sent to the server's log.
  const broken = await fail([500, {}], () => cr.getWebsiteRequests(id("a")));
  assert.match(broken.next, /service log/);
  assert.equal(broken.customerNext, "Try again in a minute.");
  const odd = await fail([200, { hello: 1 }], send);
  assert.equal(odd.message, "The panel could not confirm that the request was sent.");
});
