// Outgoing email: the form's checks, the bodies sent, the answers' shape and
// what is said when an answer is lost, with synthetic values and fetch
// answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./outmail-api.ts", import.meta.url), "utf8");
const om = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const csrf = "c".repeat(43);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const account = (over = {}) => ({ set: true, server: "smtp.example.test", port: 587, security: "starttls", username: "u@example.test", password_saved: true, from_name: "Panel", from_address: "panel@example.test", revision: 2, ...over });

const delivery = (over = {}) => ({ address: "a@example.test", at: "2026-01-01T00:00:00Z", delivered: false, unknown: false, reason: "Not sent.", technical: "", next: "again", ...over });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the saved password is asked for again with another server or user name", () => {
  const saved = account();
  const values = om.valuesOf(saved);
  assert.equal(values.password, "");
  assert.deepEqual(om.accountProblems(values, saved), {});
  assert.equal(om.passwordNeeded({ ...values, server: "SMTP.example.test " }, saved), false);
  for (const change of [{ server: "other.example.test" }, { username: "v@example.test" }]) {
    assert.match(om.accountProblems({ ...values, ...change }, saved).password, /again/);
  }
  assert.equal("password" in om.accountBody(values, 2), false);
  assert.equal(om.accountBody({ ...values, password: "p w" }, 2).password, "p w");
});

test("an empty form says what is missing; the port follows the encryption", () => {
  const none = account({ set: false, password_saved: false, server: "", port: 0, security: "", username: "", from_name: "", from_address: "", revision: 0 });
  assert.deepEqual(om.valuesOf(none), om.emptyAccount);
  assert.deepEqual(Object.keys(om.accountProblems(om.emptyAccount, none)), ["server", "username", "password", "from_address"]);
  assert.equal(om.withSecurity(om.emptyAccount, "tls").port, "465");
  assert.equal(om.withSecurity({ ...om.emptyAccount, port: "2525" }, "tls").port, "2525");
});

test("recipients are at most five different addresses", () => {
  assert.deepEqual(om.recipientList(" a@example.test,\n b@example.test ;\n\n"), ["a@example.test", "b@example.test"]);
  assert.equal(om.recipientsProblem(["a@example.test"], true), "");
  assert.equal(om.recipientsProblem([], false), "");
  assert.match(om.recipientsProblem([], true), /Add an address/);
  assert.match(om.recipientsProblem(["nobody"], false), /not an email address/);
  assert.match(om.recipientsProblem(["a@example.test", "A@example.test"], false), /twice/);
  assert.match(om.recipientsProblem(Array.from({ length: 6 }, (_, i) => `${i}@example.test`), false), /At most 5/);
});

test("answers with an unknown key, such as a password, are refused", () => {
  assert.deepEqual(om.parseAccount({ $schema: "x", ...account() }), account());
  assert.equal(om.parseAccount({ ...account(), password: "x" }), undefined);
  const state = { enabled: true, recipients: ["a@example.test"], deliveries: [delivery()], account_set: true, revision: 1 };
  assert.deepEqual(om.parseAlertEmail(state), state);
  assert.deepEqual(om.parseAlertEmail({ ...state, deliveries: [] }).deliveries, []);
  for (const wrong of [{ recipients: [1] }, { deliveries: null }, { deliveries: [{ ...delivery(), next: "never" }] }, { deliveries: [{ ...delivery(), reported: [] }] }]) {
    assert.equal(om.parseAlertEmail({ ...state, ...wrong }), undefined);
  }
});

test("each address's last alert is told apart, and only what happens next is promised", () => {
  const entries = (...list) => om.deliveryEntries(list.map(delivery), () => "today, 10:00");
  assert.deepEqual(entries(), []);
  // The same outcome for several is one entry; another outcome is its own.
  const [sent, later, ...none] = entries({ delivered: true, next: "" }, { address: "b@example.test", delivered: true, next: "" }, { address: "c@example.test", reason: "Not sent: for now." });
  assert.equal(none.length, 0);
  assert.equal(sent.headline, "Last alert to a@example.test, b@example.test, today, 10:00: sent.");
  assert.equal(sent.reason + sent.next, "");
  assert.equal(later.headline, "Last alert to c@example.test, today, 10:00: not sent.");
  assert.equal(later.reason, "Not sent: for now.");
  assert.match(later.next, /tries again, after 5 minutes/);
  // Nothing left to send, or alerts off: no further try is promised.
  assert.equal(entries({ next: "" })[0].next, "");
  assert.match(entries({ next: "refused" })[0].next, /does not send this alert there again\. Correct the address/);
  // Handed over and never answered for: neither sent nor "not sent".
  const [once] = entries({ unknown: true });
  assert.equal(once.headline, "Last alert to a@example.test, today, 10:00: it is not known whether it arrived.");
  assert.match(once.next, /once more, so it may arrive twice/);
  assert.match(entries({ unknown: true, next: "" })[0].next, /does not send it again\. Look in the inbox/);
});

test("a test without the mail server's answer is said to be unknown", () => {
  const answer = { at: "2026-01-01T00:00:00Z", delivered: false, unknown: true, reason: "r", technical: "" };
  assert.deepEqual(om.parseTest({ $schema: "x", ...answer }), answer);
  const { unknown, ...without } = answer;
  assert.equal(om.parseTest(without), undefined);
  assert.match(om.testHeadline(answer), /not known .* Look in the inbox/);
  assert.equal(om.testHeadline({ delivered: false, unknown: false }), "The test email was not sent.");
  assert.equal(om.testHeadline({ delivered: true, unknown: false }), "Test email sent.");
});

test("a refused field is named, and a lost answer is not claimed either way", async () => {
  await withFetch(async () => json({ detail: "The password is needed again.", errors: [{ location: "body.password", message: "outmail: password failed the check" }] }, 422), async () => {
    await assert.rejects(om.saveAccount(om.valuesOf(account()), 2, csrf), (e) => e.field === "password" && e.why === "The password is needed again.");
  });
  await withFetch(async () => { throw new TypeError("offline"); }, async () => {
    await assert.rejects(om.sendTest("a@example.test", csrf), (e) => e.message === "It is not known whether the test email was sent" && /inbox/.test(e.next));
    await assert.rejects(om.saveAlertEmail(false, [], 0, csrf), (e) => /could not confirm/.test(e.message));
  });
  await withFetch(async () => assert.fail("sent"), async () => {
    await assert.rejects(om.sendTest("a@example.test", ""), (e) => e.status === 401);
  });
});

const secret = "s".repeat(43);

test("a setup link is emailed with its secret, only from a panel that has an address", async () => {
  assert.equal(om.linkToken(`https://panel.example.test:2083/setup#${secret}`), secret);
  assert.equal(om.linkToken(`/setup#${secret}`), undefined);
  assert.equal(om.linkToken("https://panel.example.test/setup"), undefined);
  const real = globalThis.fetch;
  const sent = [];
  try {
    globalThis.fetch = async (url, init) => { sent.push([url, init]); return json({ at: "2026-12-26T10:00:00Z", delivered: true, unknown: false, reason: "Sent.", technical: "" }); };
    const result = await om.emailSetupLink("alice", secret, " alice@example.test ", csrf);
    assert.equal(sent[0][0], "/api/v1/outgoing-email/setup-link");
    assert.deepEqual(JSON.parse(sent[0][1].body), { username: "alice", token: secret, to: "alice@example.test" });
    assert.deepEqual(om.linkOutcome(result, "alice@example.test"), { headline: "Sent to alice@example.test.", next: "" });
    // The link ran out or was used meanwhile.
    globalThis.fetch = async () => json({ title: "Not Found", status: 404, detail: "The link was not sent, because it does not work any more." }, 404);
    await assert.rejects(om.emailSetupLink("alice", secret, "alice@example.test", csrf), (error) => error.message === "The setup link was not emailed" && /make a new link/.test(error.next) && !JSON.stringify(error).includes(secret));
    globalThis.fetch = async () => { throw new TypeError("offline"); };
    await assert.rejects(om.emailSetupLink("alice", secret, "alice@example.test", csrf), (error) => error.message === "It is not known whether the setup link was emailed" && /Ask them whether it arrived/.test(error.next));
  } finally { globalThis.fetch = real; }
  assert.match(om.linkOutcome({ delivered: false, unknown: false }, "a@example.test").next, /copy the link/);
  assert.match(om.linkOutcome({ delivered: false, unknown: true }, "a@example.test").headline, /not known/);
});

test("an address is sent to in plain letters", () => {
  assert.equal(om.plainAddress("name@example.com"), "name@example.com");
  assert.equal(om.plainAddress("Name+a@Example.com"), "Name+a@Example.com");
  assert.equal(om.plainAddress("name@m\u00fcnchen.example"), "name@xn--mnchen-3ya.example");
  assert.equal(om.plainAddress("j\u00fcrgen@example.com"), undefined);
  for (const domain of ["\u00fc b.example", "\u00fc/c.example", "\u00fc:25", "\u00fc?x.example", "\u00fc#.example", "\u00fc%2ex"]) assert.equal(om.plainAddress(`name@${domain}`), undefined, domain);
});

const customers = (over = {}) => ({ enabled: false, account_set: true, percent: 80, checked: true, websites: 0, reachable: 0, sent: [], revision: 0, ...over });
const told = (over = {}) => ({ at: "2026-01-01T00:00:00Z", domain: "shop.example.test", address: "a@example.test", full: false, delivered: true, unknown: false, again: false, reason: "Sent.", technical: "", ...over });

test("the emails to customers are read strictly", () => {
  const whole = customers({ enabled: true, websites: 2, reachable: 1, sent: [told(), told({ full: true, delivered: false, again: true, reason: "Not sent.", technical: "421 later" })], revision: 3 });
  assert.deepEqual(om.parseCustomerEmails(whole), whole);
  assert.deepEqual(om.parseCustomerEmails({ ...whole, $schema: "x" }), whole);
  for (const bad of [null, [], customers({ enabled: "yes" }), customers({ websites: -1 }), customers({ sent: null }), customers({ password: "x" }), customers({ checked: undefined }),
    customers({ sent: [told({ full: 1 })] }), customers({ sent: [told({ domain: "x".repeat(300) })] }), customers({ sent: [told({ username: "x" })] }), customers({ sent: Array.from({ length: 201 }, () => told()) })]) {
    assert.equal(om.parseCustomerEmails(bad), undefined, JSON.stringify(bad)?.slice(0, 120));
  }
});

test("how the emails to customers are set, and whom they reach", () => {
  assert.equal(om.customersState({ enabled: false }, true), "Off");
  assert.equal(om.customersState({ enabled: true }, true), "On");
  assert.match(om.customersState({ enabled: true }, false), /nothing is sent: no email account/);
  const now = (over, on = false) => om.customersNow(customers(over), on);
  assert.match(now({ checked: false, websites: 3 }), /has not looked .* yet/);
  assert.equal(now({}), "No website has used 80% of its disk space now.");
  assert.equal(now({ websites: 1, reachable: 1 }), "1 website has used 80% or more of its disk space now. An email about it goes out as soon as you turn this on.");
  assert.equal(now({ websites: 1 }), "1 website has used 80% or more of its disk space now. It has no customer with an email address, so nobody is told.");
  assert.equal(now({ websites: 3 }, true), "3 websites have used 80% or more of their disk space now. They have no customer with an email address, so nobody is told.");
  assert.equal(now({ websites: 3, reachable: 3, sent: [told()] }), "3 websites have used 80% or more of their disk space now. Emails about them go out as soon as you turn this on, except to those told before.");
  assert.equal(now({ websites: 3, reachable: 2 }), "3 websites have used 80% or more of their disk space now. Emails about 2 of them go out as soon as you turn this on. 1 of them has no customer with an email address.");
  assert.equal(now({ websites: 3, reachable: 1 }), "3 websites have used 80% or more of their disk space now. Emails about 1 of them go out as soon as you turn this on. 2 of them have no customer with an email address.");
  assert.equal(now({ websites: 3, reachable: 3 }, true), "3 websites have used 80% or more of their disk space now.");
  assert.equal(now({ websites: 3, reachable: 2 }, true), "3 websites have used 80% or more of their disk space now. 1 of them has no customer with an email address.");
});

test("what the last emails to customers came to: what was not sent is told apart", () => {
  const when = () => "today";
  const { failed, sent } = om.customerEntries([
    told(), told({ domain: "blog.example.test", full: true }),
    told({ delivered: false, again: true, reason: "Not sent: no answer." }), told({ delivered: false, unknown: true, reason: "No answer after it." }), told({ delivered: false, reason: "Refused." }),
  ], when);
  assert.deepEqual(sent, ["shop.example.test is almost full: to a@example.test, today.", "blog.example.test is full: to a@example.test, today."]);
  assert.deepEqual(failed.map((e) => e.headline), ["shop.example.test is almost full: to a@example.test, today: not sent.", "shop.example.test is almost full: to a@example.test, today: it is not known whether it arrived.", "shop.example.test is almost full: to a@example.test, today: not sent."]);
  assert.match(failed[0].next, /tries again/); assert.match(failed[1].next, /does not send it again/); assert.match(failed[2].next, /until you save the email account again/);
});

test("turning the emails to customers on names the revision, and a lost answer is not claimed either way", async () => {
  await withFetch(async (url, init) => {
    assert.equal(url, "/api/v1/alerts/customers"); assert.equal(init.method, "POST"); assert.equal(init.headers["X-CSRF-Token"], csrf);
    assert.deepEqual(JSON.parse(init.body), { enabled: true, expected_revision: 4 });
    return json(customers({ enabled: true, revision: 5 }));
  }, async () => assert.equal((await om.saveCustomerEmails(true, 4, csrf)).revision, 5));
  await withFetch(async () => { throw new TypeError("network"); }, () => assert.rejects(om.saveCustomerEmails(false, 5, csrf), (e) => /could not confirm whether/.test(e.message) && /Reload the page/.test(e.next)));
  await withFetch(async () => json({ detail: "x" }, 409), () => assert.rejects(om.saveCustomerEmails(false, 5, csrf), (e) => e.stale && e.message === "The emails to customers were not changed"));
  await withFetch(async (url, init) => { assert.equal(url, "/api/v1/alerts/customers"); assert.equal(init.method, "GET"); return json(customers()); }, async () => assert.equal((await om.getCustomerEmails()).enabled, false));
});

const cron = (over = {}) => ({ enabled: false, account_set: true, sent: [], unrecorded: [], revision: 0, ...over });
const ran = (over = {}) => ({ at: "2027-01-02T00:00:00Z", domain: "shop.example.test", address: "a@example.test", jobs: 1, delivered: true, unknown: false, again: false, reason: "Sent.", technical: "", ...over });

test("the emails about failed cron jobs are read strictly and named by website and number of jobs", () => {
  const whole = cron({ enabled: true, sent: [ran(), ran({ jobs: 3, delivered: false, again: true, reason: "Not sent." })], unrecorded: [{ account_id: "a".repeat(32), domain: "old.example.test" }], revision: 2 });
  assert.deepEqual(om.parseCronEmails(whole), whole);
  assert.deepEqual(om.parseCronEmails({ ...whole, $schema: "x" }), whole);
  for (const bad of [null, cron({ enabled: 1 }), cron({ percent: 80 }), cron({ sent: [ran({ jobs: -1 })] }), cron({ sent: [ran({ command: "x" })] }), cron({ unrecorded: null }), cron({ unrecorded: [{ account_id: "", domain: "x.test" }] }), cron({ unrecorded: [{ account_id: "a", domain: "x.test", command: "x" }] }), cron({ sent: Array.from({ length: 201 }, () => ran()) })]) {
    assert.equal(om.parseCronEmails(bad), undefined, JSON.stringify(bad)?.slice(0, 120));
  }
  const { failed, sent } = om.cronEmailEntries(whole.sent, () => "today");
  assert.deepEqual(sent, ["shop.example.test, 1 failed cron job: to a@example.test, today."]);
  assert.deepEqual(failed.map((e) => e.headline), ["shop.example.test, 3 failed cron jobs: to a@example.test, today: not sent."]);
  assert.match(failed[0].next, /tries again/);
  // Refused for good, a later failure is still written about.
  const [refused] = om.cronEmailEntries([ran({ delivered: false, reason: "Not sent." })], () => "today").failed;
  assert.match(refused.next, /next time a cron job of the website begins to fail/);
});

test("turning the cron emails on goes to their own address, and a lost answer is not claimed either way", async () => {
  await withFetch(async (url, init) => {
    assert.equal(url, "/api/v1/alerts/customers/cron"); assert.equal(init.method, "POST"); assert.equal(init.headers["X-CSRF-Token"], csrf);
    assert.deepEqual(JSON.parse(init.body), { enabled: true, expected_revision: 4 });
    return json(cron({ enabled: true, revision: 5 }));
  }, async () => assert.equal((await om.saveCronEmails(true, 4, csrf)).revision, 5));
  await withFetch(async () => { throw new TypeError("network"); }, () => assert.rejects(om.saveCronEmails(false, 5, csrf), (e) => /could not confirm whether/.test(e.message) && /Reload the page/.test(e.next)));
  await withFetch(async (url, init) => { assert.equal(url, "/api/v1/alerts/customers/cron"); assert.equal(init.method, "GET"); return json(cron()); }, async () => assert.equal((await om.getCronEmails()).enabled, false));
});

const links = (over = {}) => ({ enabled: false, account_set: true, address_set: true, sent: [], revision: 0, ...over });
const reset = (over = {}) => ({ at: "2027-01-02T00:00:00Z", username: "alice", address: "a@example.test", changed: false, delivered: true, unknown: false, again: false, reason: "Sent.", technical: "", ...over });

test("the emails about forgotten passwords are read strictly and named by username", () => {
  const whole = links({ enabled: true, sent: [reset({ changed: true }), reset({ delivered: false, again: true, reason: "Not sent." }), reset({ delivered: false, reason: "Not sent." })], revision: 2 });
  assert.deepEqual(om.parsePasswordEmails({ ...whole, $schema: "x" }), whole);
  for (const bad of [null, links({ enabled: 1 }), links({ address_set: undefined }), links({ token: "x" }), links({ sent: null }), links({ sent: [reset({ username: "" })] }), links({ sent: [reset({ url: "x" })] }), links({ sent: [reset({ changed: 1 })] })]) {
    assert.equal(om.parsePasswordEmails(bad), undefined, JSON.stringify(bad)?.slice(0, 120));
  }
  const { failed, sent } = om.passwordEmailEntries(whole.sent, () => "today");
  assert.deepEqual(sent, ["alice, told that the password was changed: to a@example.test, today."]);
  assert.deepEqual(failed.map((e) => e.headline), Array(2).fill("alice, a link for a new password: to a@example.test, today: not sent."));
  assert.match(failed[0].next, /tries again by itself for a few minutes/);
  assert.match(failed[1].next, /does not send it again\. Check the customer's email address/);
});

test("turning the links on goes to their own address", async () => {
  await withFetch(async (url, init) => {
    assert.equal(url, "/api/v1/alerts/customers/password"); assert.equal(init.method, "POST"); assert.equal(init.headers["X-CSRF-Token"], csrf);
    assert.deepEqual(JSON.parse(init.body), { enabled: true, expected_revision: 0 });
    return json(links({ enabled: true, revision: 1 }));
  }, async () => assert.equal((await om.savePasswordEmails(true, 0, csrf)).enabled, true));
  await withFetch(async () => json({ detail: "x" }, 409), () => assert.rejects(om.savePasswordEmails(false, 5, csrf), (e) => e.stale && e.message === "The links for a new password were not changed"));
});
