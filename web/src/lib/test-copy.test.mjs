// A test copy of a WordPress website: what the list and both websites' pages
// say, the domain the form starts with, the request that starts one and its
// refusals, and the job it answers with. Synthetic answers; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const words = await import(moduleURL(read("./test-copy.ts")));
const websites = await import(moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL))));
const jobs = await import(moduleURL(read("./wordpress-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./migration-record"', JSON.stringify(moduleURL(read("./migration-record.ts"))))));
const auth = await import(moduleURL(read("./auth-api.ts")));

const id = (c) => c.repeat(32);
const site = (change = {}) => ({
  account_id: id("a"), username: "example", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-21T12:30:00Z" }, php_version: "8.3", wordpress_version: "7.2",
  url: "https://example.com/", admin_url: "https://example.com/wp-admin/", created_at: "2026-12-23T10:00:00Z", revision: 7, site_folder_changed: false,
  aliases: [], redirect_count: 0, ...change,
});
const job = (change = {}) => ({
  id: id("1"), kind: "wordpress", domain: "test.example.com", username: "testexam", php_version: "8.3", state: "running",
  steps: [{ name: "account", title: "Check the website and create the hosting account", state: "running", message: "" }],
  error: null, result: null, actor: "admin", created_at: "2026-12-26T10:00:00Z", updated_at: "2026-12-26T10:00:05Z",
  copy_of: { account_id: id("a"), domain: "example.com" }, ...change,
});
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const session = { authenticated: true, csrf_token: "fixture-csrf", expires_at: "2026-12-26T10:15:00Z" };
async function withFetch(answer, operation) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    calls.push({ url, csrf: init.headers["X-CSRF-Token"], body: init.body && JSON.parse(init.body) });
    return answer(url, init);
  };
  try { return await operation(calls); } finally { globalThis.fetch = original; }
}
const caught = (promise) => promise.then(() => assert.fail("it did not fail"), (error) => error);

test("both websites say what they are to each other", () => {
  const of = (copy_of) => words.copyLines({ copy_of });
  assert.deepEqual(of({ account_id: id("a"), domain: "example.com", deleted: false }), ["Test copy of example.com"]);
  assert.deepEqual(of({ account_id: id("a"), domain: "example.com", deleted: true }), ["Test copy of example.com (deleted)"]);
  // A reader who may not see that website is not told its name.
  assert.deepEqual(of({ account_id: "", domain: "", deleted: false }), ["Test copy"]);
  const has = (...domains) => words.copyLines({ copies: domains.map((domain) => ({ account_id: id("b"), domain })) });
  assert.deepEqual(has("test.example.com"), ["Has a test copy: test.example.com"]);
  assert.deepEqual(has("a.example", "b.example", "c.example"), ["Has 3 test copies: a.example, b.example and 1 more"]);
  assert.deepEqual(words.copyLines({}), []);
  // A copy can have a copy of its own.
  assert.equal(words.copyLines({ copy_of: { account_id: id("a"), domain: "example.com", deleted: true }, copies: [{ account_id: id("b"), domain: "test2.example.com" }] }).length, 2);
});

test("the form starts with a free subdomain of the website's own domain", () => {
  const suggest = (domain, ...copies) => words.suggestedCopyDomain({ domain, copies: copies.map((name) => ({ account_id: id("b"), domain: name })) });
  assert.equal(words.suggestedCopyDomain({ domain: "example.com" }), "test.example.com");
  assert.equal(suggest("www.example.com"), "test.example.com");
  assert.equal(suggest("example.com", "test.example.com"), "test2.example.com");
  assert.equal(suggest("test.example.com"), "test.test.example.com");
  const long = `${"a.".repeat(124)}abcd`;
  assert.equal(suggest(long), "");
  for (const domain of ["example.com", "www.example.com"]) assert.equal(jobs.checkDomain(suggest(domain)), undefined);
});

test("a website's copies are read, and one the page cannot read hides no website", () => {
  const copy_of = { account_id: id("b"), domain: "example.com", deleted: false }, copies = [{ account_id: id("c"), domain: "test.example.com" }];
  assert.deepEqual(websites.parseWebsite(site({ copy_of, copies })), site({ copy_of, copies }));
  const hidden = { account_id: "", domain: "", deleted: false };
  assert.deepEqual(websites.parseWebsite(site({ copy_of: hidden })).copy_of, hidden);
  for (const bad of [{ copy_of: "x" }, { copy_of: { account_id: "../", domain: "x", deleted: false } }, { copy_of: { account_id: id("b"), domain: "example.com" } }, { copies: "x" }, { copies: [{ account_id: id("c") }, null] }]) {
    assert.deepEqual(websites.parseWebsite(site(bad)), site(), JSON.stringify(bad));
  }
});

test("a test copy is asked for with the domain and the website's revision alone", async () => {
  await withFetch(() => json({ job: job() }, 202), async (calls) => {
    const made = await jobs.createTestCopy(site(), "test.example.com");
    assert.deepEqual(made.copy_of, { account_id: id("a"), domain: "example.com", note: "" });
    assert.deepEqual(calls, [{ url: `/api/v1/websites/sites/${id("a")}/copy`, csrf: "fixture-csrf", body: { domain: "test.example.com", expected_revision: 7 } }]);
  });
  // The route the page asks for is the one a login's own list names.
  assert.equal(auth.copyWebsiteRoute, "POST /api/v1/websites/sites/{account_id}/copy");
});

test("a refusal says that no copy was made, and a domain's goes to its field", async () => {
  await withFetch(() => assert.fail("nothing is sent"), async () => {
    const error = await caught(jobs.createTestCopy(site(), "http://test"));
    assert.deepEqual([error.status, error.message, jobs.refusedField(error)], [422, "No test copy was made.", "domain"]);
  });
  const answers = [
    [409, { detail: "This domain is already in use.", errors: [{ location: "body.domain", message: "in use" }] }, "domain"],
    [409, { detail: "You have as many websites as you may have." }, undefined],
    [404, { detail: "This website was not found." }, undefined],
    [503, { detail: "The panel could not read its plans." }, undefined],
  ];
  for (const [status, body, field] of answers) await withFetch(() => json(body, status), async () => {
    const error = await caught(jobs.createTestCopy(site(), "test.example.com"));
    assert.deepEqual([error.status, error.message, error.why, jobs.refusedField(error)], [status, "No test copy was made.", body.detail, field]);
    assert.ok(error.next);
    assert.doesNotMatch(error.next, /Create website|New website/);
  });
  const original = globalThis.fetch;
  globalThis.fetch = async () => json({}, 401);
  try {
    const error = await caught(jobs.createTestCopy(site(), "test.example.com"));
    assert.deepEqual([error.status, error.message, error.next], [401, "No test copy was made.", "Sign in again, then make the test copy again."]);
  } finally { globalThis.fetch = original; }
});

test("a job that makes a copy names its website; any other job names none", () => {
  const note = "The customer bakery has 50 websites.";
  assert.equal(jobs.parseJob(job({ copy_of: { account_id: id("a"), domain: "example.com", note } })).copy_of.note, note);
  assert.equal(jobs.parseJob(job({ copy_of: undefined })).copy_of, null);
  for (const bad of ["x", { account_id: "1", domain: "example.com" }, { account_id: id("a"), domain: "" }, { account_id: id("a"), domain: "example.com", note: 1 }]) assert.equal(jobs.parseJob(job({ copy_of: bad })), undefined, JSON.stringify(bad));
  assert.equal(jobs.parseJob(job({ kind: "php" })), undefined, "only a WordPress website is a test copy");
});

test("the pages say what is held on a copy, what can still go out, and that a copy is not put live", () => {
  for (const [name, used] of [["../websites/TestCopy.tsx", ["heldOnCopy", "stillGoesOut", "notCopied", "notPutLive"]], ["../NewWebsite.tsx", ["heldOnCopy", "stillGoesOut", "notPutLive"]]]) {
    const source = read(name);
    for (const word of used) assert.ok(source.includes(`{${word}}`), `${name}: ${word}`);
  }
  assert.match(words.heldOnCopy, /Mail the website sends is held on the copy/);
  assert.match(words.stillGoesOut, /order or a payment/);
});
