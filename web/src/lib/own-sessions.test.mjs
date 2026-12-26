// "Where you are signed in" on a customer's Account page (own-sessions.ts):
// who reads which part, the rows and their words, the sign-out sentences,
// and each failure's three parts with the host as the customer's next step.
// Synthetic sessions; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const hostURL = moduleURL(read("./your-host.ts"));
const peopleURL = moduleURL(read("./people.ts"));
const own = await import(moduleURL(read("./own-sessions.ts").replace('"./your-host"', JSON.stringify(hostURL)).replace('"./people"', JSON.stringify(peopleURL))));
const sitesURL = moduleURL(read("./sites-api.ts"));
const access = await import(moduleURL(read("./access-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL))));
const table = JSON.parse(read("./customer-routes.json"));

const id = (letter) => letter.repeat(32);
const item = (letter, created, change = {}) => ({ id: id(letter), created_at: created, expires_at: new Date(Date.parse(created) + 12 * 3600_000).toISOString().replace(".000Z", "Z"), current: false, kept_signed_in: false, ...change });
const keptItem = (letter, created, change = {}) => item(letter, created, { expires_at: new Date(Date.parse(created) + 7 * 24 * 3600_000).toISOString().replace(".000Z", "Z"), kept_signed_in: true, ...change });
// Three sessions of one customer: this browser (kept), two others.
const inventory = () => ({
  items: [item("b", "2026-12-11T07:30:00Z"), keptItem("a", "2026-12-11T08:00:00Z", { current: true }), item("c", "2026-12-10T18:05:00Z")],
  capacity: 4, idle_seconds: 1800, kept_idle_seconds: 86400,
});
const format = (iso) => iso.replace("T", " ").replace(":00Z", "");

test("the three routes are the server's, and each reader gets its own view", () => {
  for (const route of Object.values(own.ownSessionRoutes)) assert.ok(route in table, `${route} is not in customer-routes.json`);
  assert.deepEqual([access.sessionsRoute, access.revokeRoute, access.revokeOthersRoute], [own.ownSessionRoutes.list, own.ownSessionRoutes.revoke, own.ownSessionRoutes.revokeOthers]);
  const all = () => true, none = () => false;
  const opened = (route) => Object.values(own.ownSessionRoutes).includes(route);
  assert.equal(own.ownSessionsMode({ role: "customer" }, opened), "customer");
  // A panel whose table refuses any of the three sends no request.
  assert.equal(own.ownSessionsMode({ role: "customer" }, none), "customer-without-list");
  assert.equal(own.ownSessionsMode({ role: "customer" }, (route) => route === own.ownSessionRoutes.list), "customer-without-list");
  assert.equal(own.ownSessionsMode({ role: "admin" }, all), "admin");
  assert.equal(own.ownSessionsMode({}, all), "admin", "the access key's session is an admin's");
  // An admin viewing as a customer never reads the customer's list, even
  // where the table would let the request through.
  assert.equal(own.ownSessionsMode({ role: "admin", view_as: "alice" }, all), "view-as");
  // With the table as this branch has it, a customer gets no list until the
  // three routes are opened (customer-routes-sessions.patch).
  const tableCan = (route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]);
  assert.equal(own.ownSessionsMode({ role: "customer" }, tableCan), Object.values(own.ownSessionRoutes).every(tableCan) ? "customer" : "customer-without-list");
});

test("a customer's list: up to four sessions, one of them this browser", () => {
  assert.ok(access.validOwnInventory(inventory()));
  assert.equal(access.validAccessInventory(inventory()), false, "the admin's parser keeps its 1024");
  for (const change of [
    (v) => { v.capacity = 1024; }, (v) => { v.items = []; }, (v) => { v.items[1].current = false; },
    (v) => { v.items = [...v.items, item("d", "2026-12-09T08:00:00Z"), item("e", "2026-12-09T09:00:00Z")]; },
    (v) => { v.items[0].id = id("a"); }, (v) => { v.extra = 1; }, (v) => { v.items[0].kept_signed_in = true; },
  ]) { const value = inventory(); change(value); assert.equal(access.validOwnInventory(value), false); }
  const admin = { ...inventory(), capacity: 1024 };
  assert.ok(access.validAccessInventory(admin));
  assert.equal(access.validOwnInventory(admin), false);
});

test("rows: this browser first, then the newest, each with when it started, kept or not, and when it ends", () => {
  const rows = own.ownSessionRows(inventory(), format);
  assert.deepEqual(rows.map((r) => r.name), ["This browser", "Signed in 2026-12-11 07:30", "Signed in 2026-12-10 18:05"]);
  assert.deepEqual(rows.map((r) => r.current), [true, false, false]);
  assert.deepEqual(rows.map((r) => r.kept), [true, false, false]);
  assert.deepEqual(rows.map((r) => r.idle), ["1 day", "30 minutes", "30 minutes"]);
  assert.deepEqual(rows.map((r) => r.started), ["2026-12-11T08:00:00Z", "2026-12-11T07:30:00Z", "2026-12-10T18:05:00Z"]);
  assert.equal(rows[0].endsBy, "2026-12-18T08:00:00Z");
  // Two sessions that read the same time get a number, so no two Sign out
  // buttons share a name.
  const twins = { ...inventory(), items: [...inventory().items, item("d", "2026-12-11T07:30:00Z")] };
  const names = own.ownSessionRows(twins, format).map((r) => r.name);
  assert.equal(new Set(names).size, names.length);
});

test("idle times in words", () => {
  assert.equal(own.idleWords(1800), "30 minutes");
  assert.equal(own.idleWords(60), "1 minute");
  assert.equal(own.idleWords(3600), "1 hour");
  assert.equal(own.idleWords(7200), "2 hours");
  assert.equal(own.idleWords(86400), "1 day");
  assert.equal(own.idleWords(172800), "2 days");
  assert.equal(own.idleWords(-1), "a while");
});

test("what a sign-out says, and its confirmation", () => {
  assert.equal(own.signedOutNotice("one", 1, "Signed in 11 Dec 2026, 07:30"), "Signed out the session from 11 Dec 2026, 07:30. This browser stays signed in.");
  assert.equal(own.signedOutNotice("others", 2), "Signed out 2 other sessions. This browser stays signed in.");
  assert.equal(own.signedOutNotice("others", 1), "Signed out 1 other session. This browser stays signed in.");
  assert.equal(own.signedOutNotice("others", 0), "No other browser was signed in. This browser stays signed in.");
  const one = own.confirmWords("one", 1, "Signed in 11 Dec 2026, 07:30");
  assert.equal(one.body, "The browser signed in 11 Dec 2026, 07:30 must sign in again. This browser stays signed in.");
  assert.deepEqual([one.title, one.keep, one.go], ["Sign out this session?", "Keep it signed in", "Sign it out"]);
  const others = own.confirmWords("others", 2);
  assert.deepEqual([others.title, others.body, others.keep, others.go], ["Sign out everywhere else?", "The 2 other browsers where you are signed in must sign in again. This browser stays signed in.", "Keep them signed in", "Sign them out"]);
  assert.equal(own.confirmWords("others", 1).body, "The other browser where you are signed in must sign in again. This browser stays signed in.");
});

const failure = (status, code) => Object.assign(new Error("fixture"), { status, code });

test("failures: what happened, why, the customer's own next step or its host, and the technical details", () => {
  const what = "Your sessions could not be shown";
  const cases = [
    [failure(401, "unauthorized"), /signed out from another browser/, "Reload the page and sign in again."],
    [failure(401, "login_disabled"), /^Sign-in is off for your login, or your login was removed/, "Ask HostLelo (your host) to turn sign-in on again or to send you a new setup link."],
    [failure(404, "session_not_found"), /already ended/, "Nothing else changed. The list is read again."],
    [failure(409, "current_session"), /this browser's own/, "To sign out here, use Sign out at the foot of the menu."],
    [failure(403, "customer_not_allowed"), /does not let your login/, "Change your password to sign out everywhere else. If you need this list, contact HostLelo (your host)."],
    [failure(403, "admin_only"), /does not let your login/, "Change your password to sign out everywhere else. If you need this list, contact HostLelo (your host)."],
    [failure(403, "csrf_invalid"), /did not accept/, "Reload the page, then try again."],
    [failure(429, "rate_limited"), /Too many/, "Wait a minute, then try again."],
    [failure(0, "connection_failed"), /did not answer/, "Check that this device is online, then try again."],
    [failure(0, "invalid_response"), /could not be read/, "Reload the page, then try again. If it keeps failing, contact HostLelo (your host)."],
    [failure(503, "request_failed"), /could not answer/, "Reload the page, then try again. If it keeps failing, contact HostLelo (your host)."],
    [new TypeError("boom"), /unexpected/, "Reload the page, then try again. If it keeps failing, contact HostLelo (your host)."],
  ];
  for (const [error, why, next] of cases) {
    const p = own.ownSessionsProblem(error, what, "HostLelo");
    assert.equal(p.what, what);
    assert.match(p.why, why);
    assert.equal(p.next, next);
    assert.match(p.technical, /^HTTP (none|\d{3}) \([a-zA-Z_ ]+\)$/);
    for (const text of [p.why, p.next]) assert.doesNotMatch(text, /whoever|operator|server's owner|Security|admin|\bturn(ed)? off\b/i, text);
  }
  // Without a host name, the generic words.
  assert.equal(own.ownSessionsProblem(failure(503, "request_failed"), what).next, "Reload the page, then try again. If it keeps failing, contact your host.");
  assert.equal(own.ownSessionsProblem(failure(503, "request_failed"), what).technical, "HTTP 503 (request_failed)");
  assert.equal(own.ownSessionsProblem(failure(0, "connection_failed"), what).technical, "HTTP none (connection_failed)");
});

test("the section's requests are the fixed routes with the session's CSRF token", async () => {
  const calls = [], original = globalThis.fetch;
  globalThis.fetch = async (url, options) => { calls.push({ url, options }); return Response.json(url.endsWith("/sessions") ? inventory() : { revoked_count: 1 }); };
  try {
    assert.equal((await access.getOwnInventory()).capacity, 4);
    await access.revokeAccessSession(id("b"), "fixture-csrf");
    await access.revokeOtherAccessSessions("fixture-csrf");
    assert.deepEqual(calls.map((c) => `${c.options.method} ${c.url}`), ["GET /api/v1/session/sessions", `POST /api/v1/session/sessions/${id("b")}/revoke`, "POST /api/v1/session/revoke-others"]);
    for (const { options } of calls.slice(1)) assert.equal(options.headers["X-CSRF-Token"], "fixture-csrf");
  } finally { globalThis.fetch = original; }
});
