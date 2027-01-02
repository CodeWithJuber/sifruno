// Tell other programs: the words, the rules and the requests, without a
// browser. What the server answers is the real handler's own
// (internal/api/testdata, written by TestWebhookAnswersFile), not one made up
// here. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const api = await import(moduleURL(read("./webhooks-api.ts").replace('"./alerts-api"', JSON.stringify(moduleURL(read("./alerts-api.ts"))))));
const answers = JSON.parse(read("../../../internal/api/testdata/webhooks-answers.json"));
const body = (name) => api.parsePrograms(answers[name].body);
const at = (iso) => iso.slice(11, 16);

function serve(t, answer) {
  const asked = [];
  t.mock.method(globalThis, "fetch", async (url, init) => {
    asked.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], body: init.body && JSON.parse(init.body) });
    if (answer instanceof Error) throw answer;
    return new Response(JSON.stringify(answer.body), { status: answer.status, headers: { "Content-Type": "application/json" } });
  });
  return asked;
}

test("the server's real answers are read; the secret only where one was made", () => {
  for (const [name, secret] of [["empty", ""], ["added", "whsec_EXAMPLE"], ["tested", ""], ["replaced", "whsec_EXAMPLE"], ["failing", ""]]) {
    assert.equal(body(name)?.secret, secret, name);
  }
  assert.deepEqual([body("empty").webhooks, body("empty").most, body("empty").revision], [[], 5, 0]);
  const broken = (change) => api.parsePrograms({ ...answers.failing.body, ...change });
  assert.ok(broken({}));
  for (const change of [{ revision: -1 }, { secret: "x" }, { webhooks: [{}] }, { deliveries: [{}] }, { events: [1] }, { queue_saved: null }]) assert.equal(broken(change), undefined, JSON.stringify(change));
});

test("each event the server can send has words, in the form and in the list", () => {
  const events = body("empty").events;
  const shown = api.groupsFor(events).flatMap((group) => group.events.map(([event]) => event));
  assert.deepEqual([...shown].sort(), [...events].sort());
  for (const event of [...events, "webhook.test"]) assert.notEqual(api.eventName(event), event);
  assert.equal(api.eventName("constructor"), "constructor");
  // One of a newer server is offered by its own name; one this server does not have is not offered.
  assert.deepEqual(api.groupsFor(["website.created", "mail.full"]), [{ label: "Websites", events: [["website.created", "Created"]] }, { label: "Others", events: [["mail.full", "mail.full"]] }]);
});

test("what a program's row says", () => {
  const { webhooks: [billing, chat], events, most_waiting: most } = body("failing");
  assert.equal(api.programState(billing, events), "On: crm.example.com is told of 2 events.");
  assert.equal(api.programState({ ...billing, events }, events), "On: crm.example.com is told of every event.");
  assert.equal(api.programState(chat, events), "Off. Nothing is sent to chat.example.net.");
  const notes = (p, now) => api.programNotes(p, most, new Date(now), at).map((n) => [n.bad, n.text]);
  assert.deepEqual(notes(billing, "2027-01-01T11:00:00Z"), [
    [false, "The last message did not arrive. It is tried again."], [false, "2 events wait to be sent."], [false, "Messages are signed with the old secret too until 10:02."]]);
  // A day of nothing but failures.
  assert.deepEqual(notes({ ...billing, old_secret_until: null }, "2027-01-02T10:02:00Z")[0],
    [true, "Nothing has arrived since 10:02. The panel keeps trying. Check that the program runs and that its address is still right, then send a test."]);
  assert.ok(!notes({ ...billing, waiting: 0 }, "2027-01-02T10:02:00Z")[0][1].includes("keeps trying"));
  assert.deepEqual(notes({ ...chat, dropped: 3, dropped_at: "2027-01-01T09:30:00Z" }, "2027-01-01T11:00:00Z"),
    [[true, "3 events were thrown away because more than 500 waited, the last 09:30. The program was never told of them."]]);
  assert.deepEqual(notes(chat, "2027-01-01T11:00:00Z"), []);
});

test("a message in words", () => {
  const { deliveries } = body("failing");
  const words = deliveries.map((d) => api.deliveryWords(d, at));
  assert.deepEqual(words, [
    { state: "waiting", result: "Waiting to be sent.", next: "" },
    { state: "waiting", result: "Not delivered: the receiver answered HTTP 500.", next: "Tried once. Next try 10:03." },
    { state: "failed", result: "Not delivered: the receiver answered HTTP 500.", next: "A test is not tried again." },
    { state: "arrived", result: "Delivered: the receiver answered HTTP 204.", next: "" }]);
  assert.equal(api.deliveryWords({ ...deliveries[1], tries: 6, next_try: null }, at).next, "Given up after 6 tries.");
  const id = body("tested").webhooks[0].id;
  assert.deepEqual(api.testWords(body("tested"), id), { arrived: true, text: "The test arrived: the program answered HTTP 204." });
  assert.deepEqual(api.testWords(body("test that failed"), id), { arrived: false, text: "Not delivered: the receiver answered HTTP 500." });
});

test("the form says what is missing before it sends", () => {
  const good = { name: "Billing", address: "https://crm.example.com/x", events: ["website.created"], on: true };
  assert.deepEqual(api.draftProblems(good, false), {});
  assert.deepEqual(Object.keys(api.draftProblems({ name: " ", address: "", events: [], on: true }, false)), ["name", "address", "events"]);
  assert.deepEqual(api.draftProblems({ ...good, address: "" }, true), {}, "a change keeps the saved address");
  assert.ok(api.draftProblems({ ...good, address: "http://crm.example.com" }, true).address);
  assert.ok(api.draftProblems({ ...good, name: "a".repeat(61) }, false).name);
});

test("what each change sends", async (t) => {
  const asked = serve(t, answers.added);
  const draft = { name: " Billing ", address: " https://crm.example.com/x ", events: ["website.created"], on: true };
  await api.getPrograms();
  await api.addProgram(draft, 0, "token");
  await api.changeProgram("wh_1111111111111111", { ...draft, address: "" }, 1, "token");
  await api.replaceSecret("wh_1111111111111111", 2, "token");
  await api.sendTest("wh_1111111111111111", "token");
  await api.removeProgram("wh_1111111111111111", 3, "token");
  assert.deepEqual(asked.map((r) => [r.method, r.url, r.body]), [
    ["GET", "/api/v1/webhooks", undefined],
    ["POST", "/api/v1/webhooks", { name: "Billing", address: "https://crm.example.com/x", events: ["website.created"], on: true, expected_revision: 0 }],
    ["POST", "/api/v1/webhooks/wh_1111111111111111", { name: "Billing", events: ["website.created"], on: true, expected_revision: 1 }],
    ["POST", "/api/v1/webhooks/wh_1111111111111111/secret", { expected_revision: 2 }],
    ["POST", "/api/v1/webhooks/wh_1111111111111111/test", {}],
    ["POST", "/api/v1/webhooks/wh_1111111111111111/remove", { expected_revision: 3 }]]);
  assert.ok(asked.slice(1).every((r) => r.csrf === "token"));
});

test("a refusal says what happened, why and what to do, with the server's own sentence", async (t) => {
  for (const [name, want] of [["refused, stale", { stale: true }], ["refused, gone", { stale: true }], ["refused, the address", { stale: false, field: "address" }]]) {
    serve(t, answers[name]);
    await assert.rejects(api.changeProgram("wh_1111111111111111", { name: "a", address: "", events: [], on: true }, 1, "token"), (e) => {
      assert.equal(e.message, "The change was not saved");
      assert.equal(e.why, answers[name].body.detail);
      assert.deepEqual([e.stale, e.field], [want.stale, want.field], name);
      return true;
    });
  }
  // The answer with the new secret was lost: say that it cannot be read again.
  serve(t, new TypeError("network"));
  await assert.rejects(api.addProgram({ name: "a", address: "https://a.example.com", events: ["website.created"], on: true }, 0, "token"), (e) => e.status === 0 && /replace its secret/.test(e.next));
  const asked = serve(t, answers.added);
  await assert.rejects(api.sendTest("wh_1111111111111111", ""), (e) => e.status === 401);
  assert.equal(asked.length, 0);
});

// The example in docs/installation.md, as it is printed there, on the vector
// the specification's own libraries are tested with. internal/webhooks signs
// the same vector in TestSignatureVector.
test("the guide's example takes a signed message and refuses any other", async () => {
  const guide = read("../../../docs/installation.md");
  const example = /webhooks-api\.test\.mjs runs this example\. -->\n```js\n([\s\S]*?)```/.exec(guide)[1];
  const { isFromMyPanel } = await import(`data:text/javascript;base64,${Buffer.from(example).toString("base64")}`);
  const vector = read("../../../internal/webhooks/webhooks_test.go");
  const part = (pattern) => pattern.exec(vector)[1];
  const secret = part(/"(whsec_[^"]+)"/), id = part(/"(msg_p5[^"]+)"/), time = part(/, (1614265330), /), signature = part(/"(v1,g0hM9[^"]+)"/);
  const body = '{"test": 2432232314}';
  const headers = { "webhook-id": id, "webhook-timestamp": time, "webhook-signature": signature };
  const now = Number(time) * 1000;
  assert.equal(isFromMyPanel(secret, headers, body, now), true);
  assert.equal(isFromMyPanel(secret, headers, Buffer.from(body), now), true);
  assert.equal(isFromMyPanel(secret, { ...headers, "webhook-signature": `v1,AAAA ${signature}` }, body, now), true, "one of two signatures");
  for (const [what, ...args] of [
    ["another body", secret, headers, `${body} `, now],
    ["another secret", `whsec_${Buffer.from("another").toString("base64")}`, headers, body, now],
    ["another id", secret, { ...headers, "webhook-id": "msg_other" }, body, now],
    ["an old one", secret, headers, body, now + 301000],
    ["no headers", secret, {}, body, now],
    ["no time", secret, { ...headers, "webhook-timestamp": "x" }, body, now],
    ["no signature", secret, { ...headers, "webhook-signature": undefined }, body, now],
  ]) assert.equal(isFromMyPanel(...args), false, what);
});
