// Admins page client checks with synthetic sessions and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const authURL = moduleURL(readFileSync(new URL("./auth-api.ts", import.meta.url), "utf8"));
const { AuthError } = await import(authURL);
const api = await import(moduleURL(readFileSync(new URL("./admins-api.ts", import.meta.url), "utf8").replace('"./auth-api"', JSON.stringify(authURL))));

const csrf = "c".repeat(43);
// Synthetic values in the right shape; none opens anything.
const code = { current_password: "a synthetic phrase", totp_code: "000000" };
const passkey = { ceremony: "d".repeat(43), credential: { id: "synthetic", type: "public-key" } };
const secret = "x".repeat(43);
const ready = (username, extra = {}) => ({ username, setup: "done", setup_expires_at: null, created_at: "2026-12-26T09:00:00.123456789Z", ...extra });
const waiting = (username, extra = {}) => ready(username, { setup: "pending", setup_expires_at: "2026-12-27T09:00:00Z", ...extra });
const linked = (username, extra = {}) => waiting(username, { setup_link: `/setup#${secret}`, ...extra });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(answer, operation) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init) => { calls.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], credentials: init.credentials, body: init.body === undefined ? undefined : JSON.parse(init.body) }); return answer(url); };
  try { return await operation(calls); } finally { globalThis.fetch = original; }
}
const failure = (promise) => promise.then(() => assert.fail("it did not fail"), (error) => error);

test("a username is checked as the server checks it, and one given already is named", () => {
  for (const ok of ["ravi", "a-1", "x.y_z", "a".repeat(32)]) assert.equal(api.checkAdminName(ok, []), undefined, ok);
  for (const bad of ["", "  ", "ab", "a".repeat(33), "Ravi", "1abc", "a b c", "ravi@example.com", "../remove"]) assert.equal(typeof api.checkAdminName(bad, []), "string", bad);
  assert.match(api.checkAdminName("ravi", ["root", "ravi"]), /already has this username/);
});

test("the list keeps to the server's form and is refused otherwise", async () => {
  const list = { items: [ready("root"), waiting("ravi"), waiting("old", { setup: "expired" })], capacity: 16 };
  assert.deepEqual(await withFetch(() => json(list), () => api.listAdmins()), list);
  for (const bad of [
    { ...list, more: 1 }, { items: list.items }, { items: [ready("root"), ready("root")], capacity: 16 }, { items: list.items, capacity: 2 },
    { items: [ready("root", { setup_expires_at: "2026-12-27T09:00:00Z" })], capacity: 16 }, { items: [waiting("ravi", { setup_expires_at: null })], capacity: 16 },
    // A server that sent a secret with the list is not read.
    { items: [ready("root", { password_hash: "x" })], capacity: 16 }, { items: [linked("ravi")], capacity: 16 },
  ]) assert.equal((await withFetch(() => json(bad), () => failure(api.listAdmins()))).code, "invalid_response", JSON.stringify(bad));
});

test("each change sends the confirmation, and nothing else, to its own route", async () => {
  for (const [change, action, answer] of [[api.addAdmin, "add", linked("ravi")], [api.newAdminLink, "setup-link", linked("ravi")], [api.resetAdmin, "reset-sign-in", linked("ravi")], [api.removeAdmin, "remove", ready("ravi")]]) {
    for (const confirmation of [code, passkey]) await withFetch(() => json(answer), async (calls) => {
      assert.deepEqual(await change(csrf, "ravi", confirmation), answer);
      assert.deepEqual(calls, [{ url: `/api/v1/session/admins/ravi/${action}`, method: "POST", csrf, credentials: "same-origin", body: confirmation }]);
    });
  }
  // A name that could change the address is never sent.
  await withFetch(() => json({}), async (calls) => {
    for (const bad of ["../customers/x", "ravi/remove", "", "Ravi"]) assert.equal((await failure(api.removeAdmin(csrf, bad, code))).code, "invalid_username");
    assert.equal(calls.length, 0);
  });
});

test("an answer that is not this change's answer is not taken as done", async () => {
  for (const answer of [linked("other"), waiting("ravi"), linked("ravi", { setup_link: `javascript:${secret}` }), linked("ravi", { setup_link: "/setup#short" }), linked("ravi", { setup: "done", setup_expires_at: null }), { ok: true }]) {
    const error = await withFetch(() => json(answer), () => failure(api.addAdmin(csrf, "ravi", code)));
    assert.equal(api.outcomeUnknown(error), true, JSON.stringify(answer));
  }
  assert.equal((await withFetch(() => json(linked("ravi", { setup_link: `https://panel.example.com:2083/setup#${secret}` })), () => api.addAdmin(csrf, "ravi", code))).username, "ravi");
});

test("a lost answer is said to be not known, with how to find out", async () => {
  const lost = [() => { throw new TypeError("network"); }, () => new Response("<html>", { status: 502 }), () => json({ ok: true })];
  for (const answer of lost) for (const [change, action] of [[api.addAdmin, "add"], [api.newAdminLink, "setup-link"], [api.resetAdmin, "reset-sign-in"], [api.removeAdmin, "remove"]]) {
    const problem = api.adminProblem(await withFetch(answer, () => failure(change(csrf, "ravi", code))), action, "ravi");
    assert.equal(problem.what, "It is not known whether the change was made");
    assert.match(problem.next, /^Reload the page/);
    assert.match(problem.next, /ravi/);
  }
});

test("a refusal says what did not happen, why and what to do", async () => {
  const refuse = async (status, error, detail, action = "remove") => {
    const change = { add: api.addAdmin, "setup-link": api.newAdminLink, "reset-sign-in": api.resetAdmin, remove: api.removeAdmin }[action];
    return api.adminProblem(await withFetch(() => json({ error, detail }, status), () => failure(change(csrf, "ravi", code))), action, "ravi");
  };
  const wrong = await refuse(422, "invalid_credentials", "The password or code is not right.");
  assert.deepEqual(wrong, { what: "The admin was not removed", why: "The password or code is not right.", next: "Enter your own password and the newest code from your app, then try again.", technical: "HTTP 422 (invalid_credentials)", status: 422 });
  assert.match((await refuse(429, "rate_limited", "Login attempt limit reached")).next, /Wait a minute/);
  assert.match((await refuse(409, "admin_ready", "x", "setup-link")).next, /reset their sign-in/);
  assert.match((await refuse(409, "admin_waiting", "x", "reset-sign-in")).next, /make a new one/);
  assert.match((await refuse(403, "admin_sign_in_required", "x")).next, /admin username/);
  assert.match((await refuse(401, "unauthorized", "x")).why, /session has ended/);
  // The server said it was not saved: that is known.
  const unsaved = await refuse(503, "operator_unavailable", "x", "add");
  assert.equal(unsaved.what, "The admin was not added");
  assert.match(unsaved.why, /nothing changed/);
  // One this page does not know keeps the server's sentence.
  assert.equal((await refuse(409, "something_new", "The server's own words.")).why, "The server's own words.");
  for (const p of [wrong, unsaved]) assert.ok(!JSON.stringify(p).includes(code.current_password));
});

test("every refusal of the server's admin routes has its step here", () => {
  const go = readFileSync(new URL("../../../internal/operator/admin_manage.go", import.meta.url), "utf8");
  const codes = new Set([...go.matchAll(/WriteError\(w, \d+, "([a-z_]+)"/g)].map((m) => m[1]));
  assert.ok(codes.size > 8, `${codes.size} codes found`);
  // invalid_request is a page that sends no confirmation, which this one does
  // not; invalid_username is said at the field.
  for (const known of codes) if (known !== "invalid_request" && known !== "invalid_username") {
    assert.ok(!/^Reload the page and try again\. If it keeps failing/.test(api.adminProblem(new AuthError(409, known, "x"), "remove", "ravi").next), known);
  }
});

test("the other admins whose setup links end are named, and only those", () => {
  const admins = [ready("root"), waiting("ravi"), waiting("meera"), waiting("old", { setup: "expired" })];
  assert.deepEqual(api.waitingAdmins(admins, "root"), ["ravi", "meera"]);
  // The one the dialog is about has its own sentence.
  assert.deepEqual(api.waitingAdmins(admins, "ravi"), ["meera"]);
  assert.deepEqual(api.waitingAdmins([ready("root"), ready("ravi")], "ravi"), []);
  assert.match(api.linksEndToo, /stop working too\. Make a new one/);
});

test("the tokens that stay are named, and what is not recorded is said", () => {
  assert.match(api.tokensStay(["WHMCS"]), /does not record who made one\. This one keeps working until you revoke it:$/);
  assert.match(api.tokensStay(["WHMCS", "Backup"]), /These 2 keep working/);
  assert.match(api.tokensStay([]), /There are none now\.$/);
  assert.match(api.tokensStay(undefined), /Any token they know keeps working/);
});

test("the state of each admin in words", () => {
  assert.deepEqual([ready("a"), waiting("a"), waiting("a", { setup: "expired" })].map((a) => api.adminState(a).label), ["Can sign in", "Waiting for setup", "Setup link expired"]);
});
