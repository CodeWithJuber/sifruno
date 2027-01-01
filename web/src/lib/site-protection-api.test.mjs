// Protection page client checks with synthetic sessions and answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const api = await import(moduleURL(read("./site-protection-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const url = `/api/v1/websites/sites/${accountId}/protection`;
const typedSecret = "correct horse battery 9";
const view = (change = {}) => ({
  account_id: accountId, revision: 7, folders: [{ path: "/members/", users: ["anna", "bo@example.com"] }, { path: "/shop/Private/", users: ["carl"] }],
  blocked: [{ address: "198.51.100.0/24", note: "Scraper" }, { address: "203.0.113.7" }],
  file_rules: [{ path: "/old/", rule: "closed to everyone (403)", source: "move" }, { path: "/", rule: "closed to 192.0.2.1", source: "htaccess", file: "public_html/.htaccess" }],
  container: false, folders_left: 28, users_left: 61, blocked_left: 62, your_address: "192.0.2.10", ...change,
});
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2027-01-24T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const problem = (status, detail, errors) => json({ title: "Problem", status, detail, ...(errors ? { errors } : {}) }, status);

async function withFetch(answer, operation) {
  const original = globalThis.fetch, calls = [];
  globalThis.fetch = async (address, init) => {
    if (address === "/api/v1/session") return json(session);
    calls.push({ url: address, method: init.method, headers: init.headers, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    return answer();
  };
  try { await operation(calls); } finally { globalThis.fetch = original; }
}
const failure = async (work) => { try { await work(); } catch (error) { return error; } return assert.fail("it did not fail"); };

test("the lists are read as the server gives them, with its schema key and without what the page does not know", async () => {
  await withFetch(() => json({ $schema: "http://127.0.0.1/schemas/WebsiteProtection.json", ...view(), extra: 1 }), async (calls) => {
    const read = await api.getSiteProtection(accountId);
    assert.deepEqual(read.folders, view().folders);
    assert.deepEqual(read.blocked, [{ address: "198.51.100.0/24", note: "Scraper" }, { address: "203.0.113.7", note: "" }]);
    assert.deepEqual(read.file_rules, [{ path: "/old/", rule: "closed to everyone (403)" }, { path: "/", rule: "closed to 192.0.2.1", file: "public_html/.htaccess" }]);
    assert.deepEqual([read.revision, read.container, read.folders_left, read.users_left, read.blocked_left, read.your_address], [7, false, 28, 61, 62, "192.0.2.10"]);
    assert.equal("extra" in read, false);
    assert.deepEqual(calls.map((c) => [c.method, c.url, c.body]), [["GET", url, undefined]]);
  });
  assert.equal(api.parseSiteProtection(view({ your_address: undefined })).your_address, undefined);
  assert.deepEqual(api.parseSiteProtection(view({ folders: [], blocked: [], file_rules: [] })).folders, []);
});

test("an answer that is not this contract is refused whole", async () => {
  for (const change of [
    { account_id: "x" }, { revision: 0 }, { revision: "7" }, { folders: null }, { folders: [{ path: "/members", users: ["anna"] }] }, { folders: [{ path: "//", users: ["anna"] }] }, { folders: [{ path: "/members/", users: [] }] },
    { folders: [{ path: "/members/", users: ["an na"] }] }, { blocked: [{ address: "2001:db8::1" }] }, { blocked: [{ address: "203.0.113.256" }] }, { blocked: [{ address: "203.0.113.0/32" }] }, { blocked: [{ address: "10.0.0.0/7" }] },
    { blocked: [{ address: "203.0.113.7", note: "a\nb" }] }, { file_rules: [{ path: "/", rule: "x", source: "other" }] }, { container: undefined }, { folders_left: -1 }, { your_address: "::1" },
  ]) assert.equal(api.parseSiteProtection(view(change)), undefined, JSON.stringify(change));
  await withFetch(() => json(view({ account_id: "f".repeat(32) })), async () => {
    const error = await failure(() => api.getSiteProtection(accountId));
    assert.match(error.why, /not in the form/);
  });
});

test("each change is one POST with its own fields and the revision the page read", async () => {
  const changes = [
    { change: "protect_folder", folder: "members", user: "anna", password: typedSecret },
    { change: "add_user", folder: "/members/", user: "bo", password: typedSecret },
    { change: "set_password", folder: "/members/", user: "bo", password: typedSecret },
    { change: "remove_user", folder: "/members/", user: "bo" },
    { change: "unprotect_folder", folder: "/members/" },
    { change: "block_address", address: "203.0.113.7", note: "Scraper" },
    { change: "block_address", address: "192.0.2.10", confirm_own_address: true },
    { change: "unblock_address", address: "203.0.113.7" },
  ];
  for (const change of changes) await withFetch(() => json(view({ revision: 8 })), async (calls) => {
    assert.equal((await api.changeSiteProtection(view(), change)).revision, 8);
    assert.deepEqual(calls.map((c) => [c.method, c.url, c.body]), [["POST", url, { ...change, expected_revision: 7 }]]);
    assert.equal(calls[0].headers["X-CSRF-Token"], session.csrf_token);
  });
  // The names and fields are the server's own.
  const server = read("../../../internal/api/website_protection.go");
  const names = /json:"change" enum:"([a-z_,]+)"/.exec(server)[1].split(",");
  assert.deepEqual([...new Set(changes.map((c) => c.change))].sort(), [...names].sort());
  for (const field of new Set(changes.flatMap((c) => Object.keys(c)))) assert.ok(server.includes(`json:"${field}`), field);
  assert.equal(api.maxNote, Number(/MaxBlockedNote = (\d+)/.exec(read("../../../internal/hostaccounts/protection.go"))[1]));
  for (const route of Object.values(api.protectionRoutes)) assert.ok(route in JSON.parse(read("./customer-routes.json")), route);
});

test("what the server says of a field goes to that field, and nowhere is the password", async () => {
  const change = { change: "protect_folder", folder: "Members", user: "an na", password: typedSecret };
  await withFetch(() => problem(422, "Nothing was saved. Correct what is marked, then try again.", [{ location: "body.user", message: "Use 1 to 64 letters." }, { location: "body.password", message: "Use 8 to 72 characters." }, { location: "body.change", message: "x" }]), async () => {
    const error = await failure(() => api.changeSiteProtection(view(), change));
    assert.deepEqual(error.fields, { user: "Use 1 to 64 letters.", password: "Use 8 to 72 characters." });
    assert.equal(error.message, "The folder was not protected.");
    assert.ok(!JSON.stringify([error.message, error.why, error.next, error.technical, error.fields]).includes(typedSecret));
  });
  const text = "This website has no folder Members. Make it in Files first.";
  await withFetch(() => problem(409, `Nothing was changed. ${text}`, [{ location: "body.folder", message: text }]), async () => {
    const error = await failure(() => api.changeSiteProtection(view(), change));
    // The sentence has its own next step, so the page adds none.
    assert.deepEqual([error.status, error.fields, error.why, error.next], [409, { folder: text }, text, ""]);
  });
  const own = "This would block 192.0.2.10, the address you are using now, and you could not open the website from here.";
  await withFetch(() => problem(409, `Nothing was changed. ${own}`, [{ location: "body.confirm_own_address", message: own }]), async () => {
    assert.deepEqual((await failure(() => api.changeSiteProtection(view(), { change: "block_address", address: "192.0.2.0/24" }))).fields, { confirm_own_address: own });
  });
});

test("other failures say what happened, why and what to do, each with the request under the details", async () => {
  const change = { change: "unblock_address", address: "203.0.113.7" };
  await withFetch(() => problem(409, "The website changed."), async () => {
    const error = await failure(() => api.changeSiteProtection(view(), change));
    assert.deepEqual([error.message, error.why, error.fields], ["The address is still blocked.", "The website changed.", {}]);
    assert.match(error.next, /reads them again/);
    assert.match(error.technical, /^POST \/api\/v1\/websites\/sites\/[a-f0-9]{32}\/protection returned HTTP 409/);
  });
  await withFetch(() => problem(503, "The server has an unfinished change.", [{ message: "account service: recovery" }]), async () => {
    const error = await failure(() => api.getSiteProtection(accountId));
    assert.match(error.next, /Sifruno services/);
    assert.ok(error.customerNext && !/services|log/.test(error.customerNext), "a customer's step names nothing of the server");
    assert.match(error.technical, /account service: recovery/);
  });
  // The change can be saved and only the new list be missing, so no heading
  // says that it was not made.
  const saved = "The change was saved, but the server did not answer with the new list. Reload the page to see it.";
  await withFetch(() => problem(503, saved), async () => {
    const error = await failure(() => api.changeSiteProtection(view(), { change: "protect_folder", folder: "members", user: "anna", password: "correct horse 7" }));
    assert.deepEqual([error.status, error.message, error.why], [503, "The panel could not confirm the change.", saved]);
    assert.match(error.next, /reads them again/);
  });
  await withFetch(() => problem(503, "Busy."), async () => assert.equal((await failure(() => api.getSiteProtection(accountId))).message, api.whatFailed.read));
  await withFetch(() => { throw new TypeError("gone"); }, async () => {
    const error = await failure(() => api.changeSiteProtection(view(), change));
    assert.deepEqual([error.status, error.message], [0, "The panel could not confirm the change."]);
    assert.match(error.why, /may still finish/);
  });
  await withFetch(() => json({ ok: true }), async () => assert.equal((await failure(() => api.changeSiteProtection(view(), change))).message, "The panel could not confirm the change."));
  await withFetch(() => json(view()), async (calls) => {
    assert.equal((await failure(() => api.getSiteProtection("../x"))).status, 404);
    assert.equal(calls.length, 0);
  });
});

test("only an empty field is found before anything is sent", () => {
  assert.deepEqual(Object.keys(api.emptyFields({ folder: " ", user: "", password: "" })), ["folder", "user", "password"]);
  assert.deepEqual(api.emptyFields({ folder: "%2e%2e", user: "an na", password: "short" }), {}, "the server judges the rest");
  assert.deepEqual(api.emptyFields({ address: "x", note: "" }), {}, "a note may be left out");
});
