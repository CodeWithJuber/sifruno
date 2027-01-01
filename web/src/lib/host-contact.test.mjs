// The host contact's checks, what a customer sees, and the two requests,
// with synthetic values and fetch answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./host-contact.ts", import.meta.url), "utf8");
const hc = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const filled = { name: "HostLelo", email: "support@example.com", phone: "+1 (555) 010-0199", url: "https://example.com/support" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const csrf = "c".repeat(43);

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("each field at its limit and shape, as the server checks it", () => {
  const cases = [
    ["name", "a".repeat(80), true], ["name", "a".repeat(81), false],
    ["name", "é".repeat(40), true], ["name", "é".repeat(41), false],
    ["name", "Host\nLelo", false], ["name", "Host\tLelo", false], ["name", "Host\u0085Lelo", false], ["name", "HostLelo ", false], ["name", " HostLelo", false],
    ["name", "HostLelo﻿", true], // Go's TrimSpace keeps U+FEFF, so the server takes it.
    ["email", `${"a".repeat(63)}@${"b".repeat(185)}.test`, true], ["email", `${"a".repeat(64)}@${"b".repeat(185)}.test`, false],
    ["email", "support.example.com", false], ["email", "a@b@example.com", false], ["email", "sup port@example.com", false], ["email", "@example.com", false], ["email", "support@", false],
    ["phone", "1".repeat(40), true], ["phone", "1".repeat(41), false], ["phone", "+1 555 CALL", false], ["phone", "+ ( ) - .", false], ["phone", "+44 (0)20 7946.0000", true],
    ["url", "https://example.com/support?topic=a#b", true],
    ["url", `https://example.com/${"a".repeat(2048 - 20)}`, true], ["url", `https://example.com/${"a".repeat(2049 - 20)}`, false],
    ["url", "http://example.com/support", false], ["url", "javascript:alert(1)", false], ["url", "data:text/html,hi", false], ["url", "/support", false],
    ["url", "https://user:pass@example.com/", false], ["url", "https://user@example.com/", false], ["url", "https://@example.com/", false],
    ["url", "https:///support", false], ["url", "HTTPS://example.com/", false], ["url", "https://example.com\\@evil.example/", false],
    ["url", "https://example.com/a b", false], ["url", "https://example.com/\u007f", false],
  ];
  for (const [field, value, ok] of cases) assert.equal(hc.fieldProblem(field, value) === "", ok, `${field} ${JSON.stringify(value).slice(0, 60)}`);
  assert.equal(hc.fieldProblem("name", ""), "", "an empty field clears it");
  assert.equal(hc.fieldProblem("name", "a".repeat(81)), "The business name is longer than 80 bytes.");
  assert.equal(hc.fieldProblem("url", "http://example.com"), "The support page must be a whole https:// address, such as https://example.com/support, without a user name or password.");
  assert.deepEqual(hc.contactProblems({ ...filled, phone: "call us" }), { phone: "The support phone may hold only digits, spaces and + - ( ) ." });
});

test("a customer sees only the parts that pass, as safe links", () => {
  assert.deepEqual(hc.contactView({ ...filled }), {
    name: "HostLelo",
    email: { text: "support@example.com", href: "mailto:support@example.com" },
    phone: { text: "+1 (555) 010-0199", href: "tel:+15550100199" },
    url: { text: "example.com/support", href: "https://example.com/support" },
  });
  assert.deepEqual(hc.contactView({ name: "", email: "", phone: "", url: "https://example.com/" }).url, { text: "example.com", href: "https://example.com/" });
  // Stored values that fail the checks never become links.
  // (An http:// page is one: a brand's may be, lib/brand.ts. The form takes none.)
  for (const url of ["javascript:alert(1)", "data:text/html,hi", "https://user:pass@example.com/", "//example.com/"]) {
    assert.equal(hc.contactView({ ...filled, url }).url, undefined, url);
  }
  assert.equal(hc.contactView({ ...filled, email: "support" }).email, undefined);
  assert.equal(hc.contactView({ ...filled, email: "a?subject=x@example.com" }).email.href, "mailto:a%3Fsubject%3Dx@example.com");
  assert.equal(hc.contactView({ ...filled, phone: "555 HOST" }).phone, undefined);
  assert.equal(hc.contactView({ ...filled, name: "Host\nLelo" }).name, undefined);
  // Nothing set, or nothing that can be shown: nothing to show.
  for (const c of [undefined, { name: "", email: "", phone: "", url: "" }, { name: "", email: "x", phone: "x", url: "x" }]) {
    const view = hc.contactView(c);
    assert.equal(hc.hasContact(view), false);
    assert.ok(!JSON.stringify(view).includes("undefined"));
  }
  assert.equal(hc.hasWayToReach(hc.contactView({ name: "HostLelo", email: "", phone: "", url: "" })), false);
  assert.equal(hc.hasContact(hc.contactView({ name: "HostLelo", email: "", phone: "", url: "" })), true);
});

test("the server's answer is read strictly", () => {
  const answer = { $schema: "http://127.0.0.1:8080/HostContact.json", ...filled, revision: 3 };
  assert.deepEqual(hc.parseHostContact(answer), { ...filled, revision: 3 });
  for (const change of [
    (v) => { v.extra = 1; }, (v) => { delete v.name; }, (v) => { v.url = 5; }, (v) => { v.revision = -1; }, (v) => { v.revision = "3"; }, (v) => { v.revision = 1.5; }, (v) => { v.name = "a".repeat(4097); },
  ]) { const value = { ...answer }; change(value); assert.equal(hc.parseHostContact(value), undefined, change.toString()); }
  // A value the checks refuse still parses; contactView leaves it out.
  assert.equal(hc.parseHostContact({ ...answer, url: "http://example.com/" }).url, "http://example.com/");
});

test("a save sends the trimmed values and the revision, with the CSRF header", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, method: init.method, headers: init.headers, credentials: init.credentials, body: JSON.parse(init.body) });
    return json({ ...filled, revision: 4 });
  }, async () => {
    const saved = await hc.saveHostContact({ name: "  HostLelo ", email: "support@example.com\n", phone: "+1 (555) 010-0199", url: "https://example.com/support" }, 3, csrf);
    assert.deepEqual(saved, { ...filled, revision: 4 });
  });
  assert.deepEqual(calls, [{ url: "/api/v1/host-contact", method: "POST", credentials: "same-origin",
    headers: { Accept: "application/json", "Content-Type": "application/json", "X-CSRF-Token": csrf },
    body: { name: "HostLelo", email: "support@example.com", phone: "+1 (555) 010-0199", url: "https://example.com/support", expected_revision: 3 } }]);
});

test("nothing is sent for a field that fails, or without a session", async () => {
  let sent = 0;
  await withFetch(async () => { sent++; return json({}); }, async () => {
    await assert.rejects(hc.saveHostContact({ ...filled, url: "http://example.com" }, 0, csrf), (e) => e.field === "url" && e.status === 422 && /https:\/\//.test(e.why));
    await assert.rejects(hc.saveHostContact(filled, 0, ""), (e) => e.status === 401);
  });
  assert.equal(sent, 0);
});

test("the server's refusals, in words", async () => {
  const cases = [
    [409, { detail: "Someone saved the host's details after this page loaded them, so nothing was changed." }, (e) => e.stale && /Load what is saved now/.test(e.next)],
    [422, { detail: "The support email must be one email address, such as support@example.com. Nothing was saved. Correct it, then save again.", errors: [{ message: "hostcontact: email must be one email address", location: "body.email" }] },
      (e) => e.field === "email" && e.why.startsWith("The support email") && e.technical.includes("hostcontact: email")],
    [403, { error: "customer_not_allowed", detail: "Your login cannot use this part of the panel." }, (e) => /Only an admin/.test(e.why)],
    [503, { detail: "The host's details could not be read: the file that keeps them is damaged.", errors: [{ message: "/state/host-contact/contact.json: invalid" }] }, (e) => /damaged/.test(e.why) && e.technical.includes("contact.json")],
    [401, { error: "unauthorized", detail: "Sign in to the panel to continue. Your session has ended or was never started." }, (e) => /sign-in has ended/.test(e.why)],
  ];
  for (const [status, body, check] of cases) {
    await withFetch(async () => json({ title: "x", status, ...body }, status), async () => {
      await assert.rejects(hc.saveHostContact(filled, 1, csrf), (e) => e instanceof hc.HostContactError && e.status === status && e.message === hc.whatFailed.save && check(e));
    });
  }
  await withFetch(async () => json({ name: 1 }), async () => {
    await assert.rejects(hc.getHostContact(), (e) => e.status === 0 && /not in the form/.test(e.why));
  });
  await withFetch(async () => { throw new TypeError("offline"); }, async () => {
    await assert.rejects(hc.getHostContact(), (e) => e.message === hc.whatFailed.read && /could not reach/.test(e.why));
  });
});

test("the read asks once with the session's cookie and no body", async () => {
  const calls = [];
  await withFetch(async (url, init) => { calls.push({ url, method: init.method, body: init.body, credentials: init.credentials }); return json({ ...filled, revision: 1 }); }, async () => {
    assert.deepEqual(await hc.getHostContact(), { ...filled, revision: 1 });
  });
  assert.deepEqual(calls, [{ url: "/api/v1/host-contact", method: "GET", body: undefined, credentials: "same-origin" }]);
});

test("the routes are the server's", () => {
  const table = JSON.parse(readFileSync(new URL("./customer-routes.json", import.meta.url), "utf8"));
  assert.equal(table[hc.readRoute], "customerOpen");
  assert.equal(table[hc.saveRoute], "adminOnly");
});
