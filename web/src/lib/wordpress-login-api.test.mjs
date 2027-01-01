// "WordPress admin", signed in: the request, the answer and the words
// (wordpress-login-api.ts), and the tab that waits for it (new-tab.ts).
// Synthetic answers and made-up secrets; no server and no browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const api = await import(moduleURL(read("./wordpress-login-api.ts")));
const tabs = await import(moduleURL(read("./new-tab.ts")));

const site = "a".repeat(32), csrf = "c".repeat(43), secret = "made-up_secret".padEnd(43, "0");
const url = `https://shop.example.com/sifruno-login-${"0123456789abcdef".repeat(2)}.php#${secret}`;
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": status === 200 ? "application/json" : "application/problem+json" } });
async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { return await operation(); } finally { globalThis.fetch = original; }
}
const failed = (answer, signal) => withFetch(typeof answer === "function" ? answer : async () => answer, () => api.openWordPressAdmin(site, csrf, undefined, { signal }).then(() => assert.fail("no error"), (e) => e));

test("the customer of a website has the route for that website", () => {
  assert.equal(JSON.parse(read("./customer-routes.json"))[api.wordPressLoginRoute], "ownWebsite");
});

test("one press asks for the only administrator, or for the one chosen", async () => {
  const sent = [];
  await withFetch(async (to, init) => { sent.push([init.method, to, init.headers["X-CSRF-Token"], JSON.parse(init.body), init.credentials, init.cache]); return json({ url, login: "ada", link_expires_at: "2027-01-01T00:00:00Z", $schema: "x" }); }, async () => {
    assert.deepEqual(await api.openWordPressAdmin(site, csrf), { kind: "link", url, login: "ada" });
    await api.openWordPressAdmin(site, csrf, 7);
  });
  const path = `/api/v1/websites/sites/${site}/wordpress-login`;
  assert.deepEqual(sent, [["POST", path, csrf, {}, "same-origin", "no-store"], ["POST", path, csrf, { user_id: 7 }, "same-origin", "no-store"]]);
});

test("several administrators come as a list to choose from", () => {
  const two = [{ id: 1, login: "ada" }, { id: 2, login: "<b>bo</b> b" }];
  assert.deepEqual(api.parseWordPressSignIn({ administrators: two }), { kind: "choose", administrators: two, more: false });
  assert.equal(api.parseWordPressSignIn({ administrators: two, more_administrators: true }).more, true);
  const list = (n) => ({ administrators: Array.from({ length: n }, (_, i) => ({ id: i + 1, login: `admin${i}` })) });
  assert.ok(api.parseWordPressSignIn(list(100)));
  for (const bad of [list(0), list(1), list(101), { administrators: [two[0], { id: 0, login: "x" }] }, { administrators: [two[0], { id: 1.5, login: "x" }] }, { administrators: [two[0], { id: 2, login: "" }] }, { administrators: [two[0], { id: 2, login: "a\u0000b" }] }, { administrators: [two[0], { id: 2, login: "x".repeat(241) }] }, { administrators: two, url, login: "ada" }]) assert.equal(api.parseWordPressSignIn(bad), undefined, JSON.stringify(bad).slice(0, 120));
});

test("only a one-time sign-in page is opened, never another address", () => {
  for (const good of [url, url.replace("https:", "http:"), url.replace("shop.example.com", "xn--bcher-kva.example")]) assert.ok(api.parseWordPressSignIn({ url: good, login: "ada" }), good);
  for (const bad of ["", url.replace(`#${secret}`, ""), url.replace("#", "?code="), url.slice(0, -1), `${url}0`, url.replace("https:", "javascript:"), url.replace("https://", "//"), url.replace("shop.example.com", "shop.example.com:8443"), url.replace("shop.example.com", "ada@shop.example.com"), url.replace("/sifruno-login", "/wp/sifruno-login"), ` ${url}`, `${url}\n`, 7, null]) assert.equal(api.parseWordPressSignIn({ url: bad, login: "ada" }), undefined, String(bad));
  for (const login of [undefined, "", "a\nb"]) assert.equal(api.parseWordPressSignIn({ url, login }), undefined);
  for (const other of [undefined, null, [], "x", {}]) assert.equal(api.parseWordPressSignIn(other), undefined);
});

test("who is signed in by the panel, and who gets WordPress's own sign-in page", () => {
  const can = (route) => route === api.wordPressLoginRoute;
  const admin = { restricted: false, can }, customer = { restricted: true, can };
  const wordpress = { account_id: site, domain: "shop.example.com", kind: "wordpress", state: "active" };
  const without = { ...wordpress, plan: { tools_off: ["files", "wordpress"] } };
  for (const viewer of [admin, customer]) {
    assert.equal(api.opensSignedIn(wordpress, viewer), true);
    assert.equal(api.opensSignedIn({ ...wordpress, state: undefined }, viewer), true, "a website just made");
    assert.equal(api.opensSignedIn({ ...wordpress, state: "suspended" }, viewer), true, "the server says why it does not open");
    for (const kind of ["php", "app", undefined]) assert.equal(api.opensSignedIn({ ...wordpress, kind }, viewer), false);
    assert.equal(api.opensSignedIn({ ...wordpress, state: "partly_deleted" }, viewer), false);
    assert.equal(api.opensSignedIn(wordpress, { ...viewer, can: () => false }), false);
  }
  assert.equal(api.opensSignedIn(without, customer), false);
  assert.equal(api.opensSignedIn(without, admin), true, "a plan does not hold an admin");
});

test("a refusal is in the server's own words, which already say what to do", async () => {
  const detail = "This website is suspended or not set up yet, so its WordPress admin cannot be opened. Whoever runs this server can resume it.";
  const e = await failed(json({ title: "Conflict", status: 409, detail, errors: [{ message: "website: suspended" }] }, 409));
  assert.deepEqual([e.status, e.message, e.why, e.next, e.customerNext], [409, "WordPress admin did not open.", detail, "", undefined]);
  assert.match(e.technical, /HTTP 409; website: suspended$/);
});

test("without the server's words the panel has its own, and a customer is not sent to the server", async () => {
  for (const status of [403, 404, 429, 500, 502]) {
    const e = await failed(json({}, status));
    assert.ok(e.why && e.next, String(status));
    if (status >= 500) assert.equal(e.customerNext, "Try again.");
  }
  assert.match((await failed(json({ detail: "x" }, 401))).why, /sign-in has ended/);
  const offline = await failed(async () => { throw new TypeError("fetch failed"); });
  assert.match(offline.why, /could not reach its server/);
  assert.doesNotMatch(offline.customerNext, /Sifruno/);
  const leaving = new AbortController(); leaving.abort();
  assert.match((await failed(async (_, init) => { init.signal.throwIfAborted(); }, leaving.signal)).why, /cancelled/);
  const slow = await withFetch((_, init) => new Promise((_, reject) => { init.signal.addEventListener("abort", () => reject(new Error("aborted"))); }), () => api.openWordPressAdmin(site, csrf, undefined, { timeoutMs: 5 }).then(() => assert.fail("no error"), (e) => e));
  assert.match(slow.why, /did not answer in time/);
});

test("the sign-in is in no error, whatever the answer looks like", async () => {
  const e = await failed(json({ url: `${url}x`, login: "ada" }));
  assert.match(e.why, /not in the form/);
  assert.ok(!JSON.stringify({ ...e, message: e.message, stack: e.stack }).includes(secret.slice(0, 14)));
});

test("an address that names no website is not asked for", async () => {
  await withFetch(async () => assert.fail("sent"), () => assert.rejects(api.openWordPressAdmin("../session", csrf), { status: 0 }));
});

test("the waiting tab loses its opener before anything else comes into it", () => {
  const original = globalThis.window;
  const tab = { opener: "the panel", document: { title: "", body: { textContent: "" } }, blur() {} };
  const opened = [];
  try {
    globalThis.window = { open: (...args) => { opened.push(args); return tab; } };
    assert.equal(tabs.openWaitingTab("Opening <b>…"), tab);
    assert.deepEqual([tab.opener, tab.document.title, tab.document.body.textContent], [null, "Opening <b>…", "Opening <b>…"]);
    assert.deepEqual(opened, [["", "_blank"]]);
    globalThis.window = { open: () => null };
    assert.equal(tabs.openWaitingTab("x"), undefined);
  } finally { globalThis.window = original; }
});
