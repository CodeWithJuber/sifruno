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
  const state = { enabled: true, recipients: ["a@example.test"], last_delivery: null, account_set: true, revision: 1 };
  assert.deepEqual(om.parseAlertEmail(state), state);
  assert.equal(om.parseAlertEmail({ ...state, recipients: [1] }), undefined);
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
