// Websites client checks with synthetic sessions and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const api = await import(moduleURL(readFileSync(new URL("./websites-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const site = (change = {}) => ({
  account_id: accountId, username: "example", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-21T12:30:00Z" }, php_version: "8.3", wordpress_version: "7.1.5",
  url: "https://example.com/", admin_url: "https://example.com/wp-admin/", created_at: "2026-11-23T10:00:00Z", revision: 7, site_folder_changed: false,
  aliases: [], redirect_count: 0, ...change,
});
// One site as its page reads it, and a signed-in session for its changes.
const detail = (change = {}) => site({ php_versions: ["8.2", "8.3"], php_installable: ["7.4", "8.0", "8.1", "8.4"], ...change });
const session = { authenticated: true, csrf_token: "synthetic-csrf-token", expires_at: "2026-11-23T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("parsing accepts the contract, with Huma's $schema key and an old job's empty PHP version", () => {
  const list = api.parseWebsiteList({ $schema: "http://127.0.0.1/schemas/WebsiteListBody.json", sites: [site(), site({ account_id: "f".repeat(32), state: "suspended", https: { on: false, not_after: "" }, php_version: "", url: "http://old.example/", admin_url: "http://old.example/wp-admin/" })] });
  assert.equal(list.length, 2);
  assert.deepEqual(list[0], site());
  assert.equal(list[1].php_version, "");
  assert.deepEqual(list[1].https, { on: false, not_after: "" });
  assert.deepEqual(api.parseWebsiteList({ sites: [] }), []);
  // Unknown keys are dropped, not passed on.
  assert.equal("extra" in api.parseWebsite(site({ extra: "x" })), false);
});

test("parsing refuses anything outside the contract", () => {
  for (const bad of [
    site({ account_id: "A".repeat(32) }), site({ account_id: "abc" }), site({ username: "" }), site({ username: "Root" }),
    site({ domain: "" }), site({ domain: "a.example\n" }), site({ state: "" }), site({ state: 3 }),
    site({ https: { on: "yes", not_after: "" } }), site({ https: { on: true, not_after: "soon" } }), site({ https: null }),
    site({ url: "javascript:alert(1)" }), site({ admin_url: "ftp://example.com/" }), site({ url: "not a url" }),
    site({ php_version: 8.3 }), site({ wordpress_version: undefined }), site({ created_at: "yesterday" }),
    site({ revision: 0 }), site({ revision: "7" }), site({ revision: 1.5 }), site({ revision: undefined }), site({ revision: 2 ** 60 }),
    site({ site_folder_changed: undefined }), site({ site_folder_changed: "true" }), site({ site_folder_changed: 1 }),
  ]) assert.equal(api.parseWebsite(bad), undefined, JSON.stringify(bad));
  assert.equal(api.parseWebsite(site({ site_folder_changed: true })).site_folder_changed, true);
  // One site also names the PHP versions installed on the server.
  assert.deepEqual(api.parseWebsiteDetail(detail()), detail());
  assert.deepEqual(api.parseWebsiteDetail(detail({ php_versions: [] })).php_versions, []);
  // A server from before PHP versions names none it can install.
  assert.deepEqual(api.parseWebsiteDetail(detail({ php_installable: undefined })).php_installable, []);
  for (const bad of [site(), detail({ php_versions: "8.3" }), detail({ php_versions: ["8.3", 8.4] }), detail({ php_versions: ["latest"] }), detail({ php_versions: Array(11).fill("8.3") }), detail({ revision: 0 }),
    detail({ php_installable: "7.4" }), detail({ php_installable: ["7.4; rm"] }), detail({ php_installable: [7.4] })]) {
    assert.equal(api.parseWebsiteDetail(bad), undefined, JSON.stringify(bad));
  }
  for (const bad of [null, [], { sites: {} }, { items: [] }, { sites: [site(), { ...site(), url: "data:text/html,x" }] }]) {
    assert.equal(api.parseWebsiteList(bad), undefined, JSON.stringify(bad));
  }
});

test("a site's access rules from its .htaccess files are read with their files and reasons", () => {
  const access = (change = {}) => ({
    changed_at: "2026-12-02T10:00:00Z",
    applied: [{ file: "public_html/wp-content/plugins/akismet/.htaccess", path: "/wp-content/plugins/akismet/", rule: "closed to everyone (403)" }],
    not_applied: [{ file: "public_html/wp-content/plugins/odd/.htaccess", line: 2, directive: "Frobnicate on", reason: "a directive this panel does not know" }, { reason: "a folder reached through a link, which the check does not follow" }],
    ...change,
  });
  assert.equal(api.parseWebsiteDetail(detail()).access_rules, undefined, "a server that has not checked the site sends none");
  const got = api.parseWebsiteDetail(detail({ access_rules: access() })).access_rules;
  assert.deepEqual(got.applied, access().applied);
  assert.deepEqual(got.not_applied[1], { file: "", line: 0, directive: "", reason: "a folder reached through a link, which the check does not follow" });
  for (const bad of [access({ changed_at: "yesterday" }), access({ applied: "none" }), access({ applied: Array(33).fill(access().applied[0]) }),
    access({ applied: [{ file: "x", path: "no-slash", rule: "r" }] }), access({ not_applied: [{ file: "x", reason: "line\u0007" }] }), access({ not_applied: [{ file: "x", line: -1, reason: "r" }] }),
    access({ not_applied: [{ file: "x", reason: "" }] })]) {
    assert.equal(api.parseWebsiteDetail(detail({ access_rules: bad })), undefined, JSON.stringify(bad));
  }
});

test("status names the state in words: Live, Suspended, or needing attention", () => {
  assert.deepEqual(api.siteStatus("active"), { label: "Live", tone: "live" });
  assert.deepEqual(api.siteStatus("suspended"), { label: "Suspended", tone: "suspended" });
  assert.deepEqual(api.siteStatus("recovery_required"), { label: "Needs review", tone: "attention" });
  assert.deepEqual(api.siteStatus("partly_deleted"), { label: "Partly deleted", tone: "attention" });
  assert.deepEqual(api.siteStatus("something_new"), { label: "Unknown status", tone: "attention" });
});

test("https is on until the certificate's date, expired after it, and off without one", () => {
  const now = new Date("2026-11-24T00:00:00Z");
  const on = api.httpsState({ on: true, not_after: "2027-02-21T12:30:00Z" }, now);
  assert.equal(on.kind, "on"); assert.equal(on.until.toISOString(), "2027-02-21T12:30:00.000Z");
  const expired = api.httpsState({ on: true, not_after: "2026-11-01T00:00:00Z" }, now);
  assert.equal(expired.kind, "expired"); assert.equal(expired.since.toISOString(), "2026-11-01T00:00:00.000Z");
  assert.deepEqual(api.httpsState({ on: false, not_after: "" }, now), { kind: "off" });
  assert.deepEqual(api.httpsState({ on: true, not_after: "" }, now), { kind: "on" });
  assert.equal(api.dayLabel("2027-02-21T12:30:00Z", "en-GB"), "21 Feb 2027");
  assert.equal(api.dayLabel("not a date", "en-GB"), "Date unavailable");
});

test("listWebsites reads GET /api/v1/websites/sites with the session cookie and no body", async () => {
  let seen;
  await withFetch(async (url, init) => { seen = { url, init }; return json({ sites: [site()] }); }, async () => {
    const sites = await api.listWebsites();
    assert.equal(sites.length, 1); assert.equal(sites[0].domain, "example.com");
  });
  assert.equal(seen.url, "/api/v1/websites/sites");
  assert.equal(seen.init.method, "GET"); assert.equal(seen.init.credentials, "same-origin"); assert.equal(seen.init.cache, "no-store");
  assert.equal(seen.init.body, undefined);
});

test("errors say what happened, why and what next, with the request under technical details", async () => {
  const notSetUp = "WordPress websites are not set up on this server. The panel needs the Panel helper and the database service for them.";
  await withFetch(async () => json({ title: "Service Unavailable", status: 503, detail: notSetUp }, 503), async () => {
    await assert.rejects(api.listWebsites(), (error) => {
      assert.ok(error instanceof api.WebsitesApiError);
      assert.equal(error.status, 503);
      assert.equal(error.message, "Your websites could not be loaded.");
      assert.equal(error.why, notSetUp);
      assert.match(error.next, /Try again in a minute/);
      assert.equal(error.technical, "GET /api/v1/websites/sites returned HTTP 503 (Service Unavailable)");
      return true;
    });
  });
  await withFetch(async () => json({ title: "Unauthorized", status: 401, detail: "Sign in to the panel to continue. Your session has ended or was never started." }, 401), async () => {
    await assert.rejects(api.listWebsites(), (error) => error.status === 401 && error.why === "Your sign-in has ended." && /Sign in again/.test(error.next));
  });
  await withFetch(async () => { throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.listWebsites(), (error) => error.status === 0 && error.why === "The panel could not reach its server." && error.technical === "GET /api/v1/websites/sites: network error");
  });
  await withFetch(async () => json({ sites: [site({ url: "javascript:alert(1)" })] }), async () => {
    await assert.rejects(api.listWebsites(), (error) => error.status === 0 && /not in the form the panel expects/.test(error.why) && /websites contract/.test(error.technical));
  });
  // With no detail from the server, the sentence a person reads names no
  // internal service; the service's name goes under technical details.
  await withFetch(async () => json({ title: "Service Unavailable" }, 503), async () => {
    await assert.rejects(api.listWebsites(), (error) => error.why === "A part of the server that this needs is not available right now."
      && !/account service|[Pp]anel helper/.test(`${error.why} ${error.next}`) && /HTTP 503 \(Service Unavailable\); no detail from the server; .*account service/.test(error.technical));
  });
  // A control character in the server's detail is not shown as is.
  await withFetch(async () => json({ title: "Service Unavailable", detail: "line one\nline two" }, 503), async () => {
    await assert.rejects(api.listWebsites(), (error) => error.why === "line one line two");
  });
});

test("getWebsite asks for one account and checks the answer is that account", async () => {
  const urls = [];
  await withFetch(async (url) => { urls.push(url); return json({ $schema: "x", ...detail() }); }, async () => {
    const one = await api.getWebsite(accountId);
    assert.equal(one.account_id, accountId); assert.deepEqual(one.php_versions, ["8.2", "8.3"]); assert.equal(one.revision, 7);
    await assert.rejects(api.getWebsite("f".repeat(32)), (error) => /not in the form/.test(error.why));
  });
  assert.deepEqual(urls, [`/api/v1/websites/sites/${accountId}`, `/api/v1/websites/sites/${"f".repeat(32)}`]);
  // An id that cannot be an account is refused without a request.
  await withFetch(async () => { throw new Error("must not be called"); }, async () => {
    for (const bad of ["", "../jobs", "A".repeat(32), "a".repeat(31)]) {
      await assert.rejects(api.getWebsite(bad), (error) => error.status === 404 && /nothing was sent/.test(error.technical));
    }
  });
  await withFetch(async () => json({ title: "Not Found", status: 404, detail: "That website was not found. It may have been removed, or it was not made with New website." }, 404), async () => {
    await assert.rejects(api.getWebsite(accountId), (error) => error.status === 404 && error.message === "This website could not be loaded." && /may have been removed/.test(error.why) && /Go back to Websites/.test(error.next));
  });
});

test("a cancelled read says so", async () => {
  const controller = new AbortController();
  await withFetch((_, init) => new Promise((_, reject) => init.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")))), async () => {
    const pending = api.listWebsites({ signal: controller.signal });
    controller.abort();
    await assert.rejects(pending, (error) => error.why === "The request was cancelled." && /cancelled$/.test(error.technical));
  });
});

test("the PHP action offers only other installed versions, and only for a live site", () => {
  assert.deepEqual(api.phpChange(detail({ php_versions: ["8.1", "8.2", "8.3"] })), { kind: "ready", versions: ["8.1", "8.2"] });
  assert.deepEqual(api.phpChange(detail({ php_version: "", php_versions: ["8.3"] })), { kind: "ready", versions: ["8.3"] });
  assert.match(api.phpChange(detail({ php_versions: ["8.3"] })).why, /PHP 8\.3 is the only version installed/);
  assert.match(api.phpChange(detail({ php_versions: [] })).why, /found no PHP versions/);
  assert.match(api.phpChange(detail({ state: "suspended" })).why, /Resume the website/);
  assert.match(api.phpChange(detail({ state: "recovery_required" })).why, /has been checked/);
  assert.match(api.phpChange(detail({ state: "partly_deleted" })).why, /already deleted/);
  assert.match(api.phpChange(detail({ site_folder_changed: true })).why, /Fix the folder first/);
});

test("the folder notice shows for a changed folder or an account needing a check, never for a partly deleted site", () => {
  assert.equal(api.folderNotice(site()), undefined);
  assert.equal(api.folderNotice(site({ state: "suspended" })), undefined);
  const changed = api.folderNotice(site({ site_folder_changed: true }));
  assert.equal(changed.kind, "changed");
  assert.match(changed.why, /renamed, replaced or removed/);
  assert.match(changed.why, /Other websites are not affected/);
  assert.match(changed.next, /put the old public_html back/);
  assert.equal(api.folderNotice(site({ site_folder_changed: true, state: "suspended" })).kind, "changed");
  const review = api.folderNotice(site({ state: "recovery_required" }));
  assert.equal(review.kind, "review");
  assert.match(review.next, /use the account's current public_html/);
  assert.equal(api.folderNotice(site({ state: "partly_deleted", site_folder_changed: true })), undefined);
});

test("using the current folder and applying a suspension again post their own bodies", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    return json(detail({ revision: 8, state: url.endsWith("/state") ? "suspended" : "active" }));
  }, async () => {
    const adopted = await api.adoptCurrentFolder(detail({ site_folder_changed: true }));
    assert.equal(adopted.site_folder_changed, false); assert.equal(adopted.revision, 8);
    assert.equal((await api.setWebsiteState(detail({ state: "suspended" }), "suspended")).state, "suspended");
  });
  const posts = calls.filter((call) => call.init.method === "POST");
  assert.deepEqual(posts.map((call) => [call.url, JSON.parse(call.init.body)]), [
    [`/api/v1/websites/sites/${accountId}/folder`, { expected_revision: 7 }],
    [`/api/v1/websites/sites/${accountId}/state`, { state: "suspended", expected_revision: 7 }],
  ]);
  for (const post of posts) assert.equal(post.init.headers["X-CSRF-Token"], session.csrf_token);

  const refused = "The Panel helper did not use the folder, so nothing changed. public_html is missing, is a link or a file, or does not belong to the hosting account; or the account was busy with another change.";
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail: refused, errors: [{ message: "account service: native account identity or revision conflict" }] }, 409), async () => {
    await assert.rejects(api.adoptCurrentFolder(detail({ site_folder_changed: true })), (error) => error.status === 409 && error.message === "The current public_html was not used."
      && error.why === refused && /Reload the page/.test(error.next) && /folder returned HTTP 409 \(Conflict\); account service: .*; expected revision 7$/.test(error.technical));
  });
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Unprocessable Entity", status: 422, detail: "The web server's configuration test failed, so the suspension was not applied again and nothing changed." }, 422), async () => {
    await assert.rejects(api.setWebsiteState(detail({ state: "suspended" }), "suspended"), (error) => error.status === 422 && error.message === "The suspension was not applied again." && /after the web server has been checked/.test(error.next));
  });
});

const removedAll = ["the database example_wp", "the hosting account example with its files and its site on the web server"];

test("a delete that suspended the website first says so before what it removed", () => {
  const done = api.parseWebsiteDeleted({ domain: "example.com", removed: removedAll, kept: [], suspended_first: true });
  assert.deepEqual(done, { domain: "example.com", removed: removedAll, kept: [], suspended_first: true });
  assert.equal(api.deletedSummary(done), `The website's processes kept running, so the panel suspended the website first, then deleted it. Removed: ${removedAll.join(", ")}.`);
  assert.deepEqual(api.parseWebsiteDeleted({ domain: "example.com", removed: removedAll, kept: [], suspended_first: false }), { domain: "example.com", removed: removedAll, kept: [] });
  for (const bad of ["true", 1, null]) {
    assert.equal(api.parseWebsiteDeleted({ domain: "example.com", removed: removedAll, kept: [], suspended_first: bad }), undefined, String(bad));
  }
});

test("disk increases require an active website with a positive existing quota and a larger total", async () => {
  assert.equal(api.parseWebsiteDetail(detail({ quota_mib: 0 })).quota_mib, 0);
  const current = api.parseWebsiteDetail(detail({ quota_mib: 1024 }));
  assert.equal(current.quota_mib, 1024);
  for (const quota_mib of [-1, null, 1.5, "10", 2 ** 60]) assert.equal(api.parseWebsiteDetail(detail({ quota_mib })), undefined);
  let requests = 0;
  await withFetch(async () => { requests++; }, async () => {
    for (const quota_mib of [undefined, 0, 63, 1048576, 1048577]) assert.equal(api.canIncreaseDisk(detail({ quota_mib })), false);
    for (const invalid of [{ site_folder_changed: true }, { quota_mib: 63 }, { php_version: "" }, { php_version: "8.5", php_versions: ["8.5"] }]) {
      assert.equal(api.canIncreaseDisk({ ...current, ...invalid }), false);
      await assert.rejects(api.increaseDisk({ ...current, ...invalid }, "2"));
    }
    for (const php_version of ["7.4", "8.0", "8.1", "8.2", "8.3", "8.4"])
      assert.equal(api.canIncreaseDisk(detail({ quota_mib: 64, php_version })), true);
    for (const state of ["suspended", "recovery_required", "partly_deleted"]) await assert.rejects(api.increaseDisk({ ...current, state }, "2"));
    for (const value of ["", "0.9", "1", "1.0001", "1e4", "0x10", "-2", "2 GB", "1024.5", "1025"]) await assert.rejects(api.increaseDisk(current, value));
  });
  assert.equal(requests, 0);
});

test("a disk limit is typed in GB and sent in whole MiB", () => {
  for (const [typed, mib] of [["2", 2048], ["1.5", 1536], [" 1,5 ", 1536], ["0.01", 10], ["1024", 1048576]]) assert.equal(api.diskGBToMiB(typed), mib, typed);
  for (const typed of ["", "a", "-1", "1.", ".5", "1.234", "2,048", "1.2345", "1 000", "1e3"]) assert.equal(api.diskGBToMiB(typed), undefined, typed);
  assert.deepEqual([512, 1024, 1536, 20480, 1048576].map(api.diskLimitText), ["512 MB", "1 GB", "1.5 GB", "20 GB", "1024 GB"]);
  const site = detail({ quota_mib: 20480 });
  assert.equal(api.diskProblem(site, "20"), "Enter more than 20 GB, up to 1024 GB.");
  assert.equal(api.diskProblem(site, "25"), undefined);
});

test("disk posts the new total and revision, checks the response and offers reload on conflict", async () => {
  const current = detail({ quota_mib: 1024 });
  const updated = detail({ quota_mib: 1048576, revision: 8 });
  await withFetch(async (url, init) => {
    if (url === "/api/v1/session") return json(session);
    assert.equal(url, `/api/v1/websites/sites/${accountId}/disk`);
    assert.equal(init.method, "POST");
    assert.equal(init.headers["X-CSRF-Token"], session.csrf_token);
    assert.deepEqual(JSON.parse(init.body), { quota_mib: 1048576, expected_revision: 7 });
    return json(updated);
  }, async () => assert.deepEqual(await api.increaseDisk(current, "1024"), updated));
  for (const bad of [current, detail(), { ...updated, account_id: "a".repeat(32) }, { ...updated, php_version: "8.2" }, { ...updated, revision: 7 }]) {
    await withFetch(async url => json(url === "/api/v1/session" ? session : bad),
      async () => assert.rejects(api.increaseDisk(current, "1024"), error => error.status === 0));
  }
  await withFetch(async url => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409 }, 409),
    async () => assert.rejects(api.increaseDisk(current, "1,5"), error => error.status === 409 && /Reload/.test(error.next)));
});

test("a change reads the session token, then posts its own field and the page's revision with CSRF", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    if (url.endsWith("/delete")) return json({ $schema: "x", domain: "example.com", removed: removedAll, kept: [] });
    const body = JSON.parse(init.body);
    return json(detail({ revision: 8, ...(body.php_version ? { php_version: body.php_version } : { state: body.state }) }));
  }, async () => {
    const php = await api.changePhpVersion(detail(), "8.2");
    assert.equal(php.php_version, "8.2"); assert.equal(php.revision, 8);
    assert.equal((await api.setWebsiteState(detail(), "suspended")).state, "suspended");
    assert.equal((await api.setWebsiteState(detail({ state: "suspended" }), "active")).state, "active");
    const done = await api.deleteWebsite(detail(), "example.com");
    assert.deepEqual(done, { domain: "example.com", removed: removedAll, kept: [] });
    assert.equal(api.deletedSummary(done), `Removed: ${removedAll.join(", ")}.`);
    assert.equal(api.deletedSummary({ domain: "example.com", removed: ["the hosting account example"], kept: ["the database example_wp"] }),
      "Removed: the hosting account example. Left on the server, because it is not registered to this website: the database example_wp.");
  });
  const posts = calls.filter((call) => call.init.method === "POST");
  assert.equal(calls.filter((call) => call.url === "/api/v1/session").length, 4);
  assert.deepEqual(posts.map((call) => [call.url, JSON.parse(call.init.body)]), [
    [`/api/v1/websites/sites/${accountId}/php`, { php_version: "8.2", expected_revision: 7 }],
    [`/api/v1/websites/sites/${accountId}/state`, { state: "suspended", expected_revision: 7 }],
    [`/api/v1/websites/sites/${accountId}/state`, { state: "active", expected_revision: 7 }],
    [`/api/v1/websites/sites/${accountId}/delete`, { confirm_domain: "example.com", expected_revision: 7 }],
  ]);
  for (const post of posts) {
    assert.equal(post.init.headers["X-CSRF-Token"], session.csrf_token);
    assert.equal(post.init.headers["Content-Type"], "application/json");
    assert.equal(post.init.credentials, "same-origin");
  }
});

test("a refused change says what happened, why and what next, with the revision under technical details", async () => {
  const refuse = (status, title, body) => async (url) => url === "/api/v1/session" ? json(session) : json({ title, status, ...body }, status);
  const rejected = "The web server's configuration test failed with PHP 8.4, so the site kept PHP 8.3. PHP 8.4 may not be installed on this server.";
  await withFetch(refuse(422, "Unprocessable Entity", { detail: rejected, errors: [{ message: "account service: web configuration rejected" }] }), async () => {
    await assert.rejects(api.changePhpVersion(detail(), "8.4"), (error) => {
      assert.ok(error instanceof api.WebsitesApiError);
      assert.equal(error.status, 422);
      assert.equal(error.message, "The PHP version was not changed.");
      assert.equal(error.why, rejected);
      assert.match(error.next, /Choose another PHP version/);
      assert.equal(error.technical, `POST /api/v1/websites/sites/${accountId}/php returned HTTP 422 (Unprocessable Entity); account service: web configuration rejected; expected revision 7`);
      return true;
    });
  });
  const stale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
  await withFetch(refuse(409, "Conflict", { detail: stale }), async () => {
    await assert.rejects(api.setWebsiteState(detail(), "suspended"), (error) => error.status === 409 && error.message === "The website was not suspended." && error.why === stale && /Reload the page to see the website as it is now/.test(error.next));
    await assert.rejects(api.setWebsiteState(detail({ state: "suspended" }), "active"), (error) => error.message === "The website was not resumed.");
  });
  // A stopped delete names what went and what is left, in the server's words.
  const left = "The database server did not remove the database example_wp. Removed before that: the database user example_wp. Still on the server: the database example_wp, the hosting account example with its files and its site on the web server.";
  await withFetch(refuse(503, "Service Unavailable", { detail: left, errors: [{ message: "ERROR 1010: database directory not empty" }] }), async () => {
    await assert.rejects(api.deleteWebsite(detail(), "example.com"), (error) => error.status === 503 && error.message === "The website was not deleted." && error.why === left && /Reload the page/.test(error.next) && /ERROR 1010/.test(error.technical));
  });
  await withFetch(refuse(422, "Unprocessable Entity", { detail: "The domain you typed is not this website's domain, example.com. Nothing was removed." }), async () => {
    await assert.rejects(api.deleteWebsite(detail(), "example.org"), (error) => error.status === 422 && /Type the website's domain exactly/.test(error.next));
  });
});

test("a change whose answer is lost is not reported as not made", async () => {
  // The session is read; the POST then fails on the network.
  await withFetch(async (url) => { if (url === "/api/v1/session") return json(session); throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.changePhpVersion(detail(), "8.2"), (error) => error.status === 0 && error.message === "The panel could not confirm the change." && /may still finish/.test(error.why)
      && /Reload the page to see the website as it is now/.test(error.next) && /network error; expected revision 7$/.test(error.technical));
  });
  // An answer for another site, or one outside the contract.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(detail({ account_id: "f".repeat(32) })), async () => {
    await assert.rejects(api.setWebsiteState(detail(), "suspended"), (error) => error.message === "The panel could not confirm the change." && /cannot tell whether the change was made/.test(error.why));
  });
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ domain: "other.example", removed: [], kept: [] }), async () => {
    await assert.rejects(api.deleteWebsite(detail(), "example.com"), (error) => error.message === "The panel could not confirm the change.");
  });
});

test("a change is not sent without a session", async () => {
  const urls = [];
  await withFetch(async (url) => { urls.push(url); return json({ authenticated: false }); }, async () => {
    await assert.rejects(api.deleteWebsite(detail(), "example.com"), (error) => error.status === 401 && error.message === "The website was not deleted." && error.why === "Your sign-in has ended." && /Sign in again/.test(error.next));
  });
  await withFetch(async (url) => { urls.push(url); return json({ title: "Unauthorized", status: 401, detail: "Sign in to the panel to continue. Your session has ended or was never started." }, 401); }, async () => {
    await assert.rejects(api.changePhpVersion(detail(), "8.2"), (error) => error.status === 401 && error.message === "The PHP version was not changed.");
  });
  // The session could not be read at all: nothing was sent, so nothing changed.
  await withFetch(async (url) => { urls.push(url); throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.setWebsiteState(detail(), "suspended"), (error) => error.message === "The website was not suspended." && error.why === "The panel could not reach its server.");
  });
  assert.deepEqual(urls, ["/api/v1/session", "/api/v1/session", "/api/v1/session"]);
});

test("a site's kind: WordPress links to its admin, a PHP site has no WordPress", () => {
  const php = site({ kind: "php", wordpress_version: "", admin_url: "" });
  assert.deepEqual(api.parseWebsite(php), php);
  assert.equal(api.parseWebsite(site()).kind, "wordpress");
  for (const bad of [
    site({ kind: undefined }), site({ kind: "static" }), site({ kind: "PHP" }),
    site({ admin_url: "" }), site({ kind: "php", admin_url: "https://example.com/wp-admin/", wordpress_version: "" }),
    site({ kind: "php", admin_url: "", wordpress_version: "7.1.5" }), site({ kind: "php", admin_url: "javascript:alert(1)", wordpress_version: "" }),
  ]) assert.equal(api.parseWebsite(bad), undefined, JSON.stringify(bad));
  assert.deepEqual(api.parseWebsiteList({ sites: [site(), php] }).map((s) => s.kind), ["wordpress", "php"]);
});

test("a site's resource limits are read when present and said in plain words", () => {
  const limits = { processes: 100, memory_mib: 1024, cpu_percent: 100 };
  assert.deepEqual(api.parseWebsite(site({ limits })).limits, limits);
  assert.equal("limits" in api.parseWebsite(site()), false);
  for (const bad of [null, [], "100", { processes: 100, memory_mib: 1024 }, { processes: 0, memory_mib: 1024, cpu_percent: 100 }, { processes: 1.5, memory_mib: 1024, cpu_percent: 100 }, { processes: "100", memory_mib: 1024, cpu_percent: 100 }]) {
    assert.equal(api.parseWebsite(site({ limits: bad })), undefined, JSON.stringify(bad));
  }
  assert.equal(api.limitsSummary(limits), "Up to 100 processes, 1 GB of memory and 1 CPU");
  // Disk speed came later: both numbers or neither.
  const disk = { ...limits, io_mib_per_second: 50, iops: 2000 };
  assert.deepEqual(api.parseWebsite(site({ limits: disk })).limits, disk);
  for (const bad of [{ iops: undefined }, { io_mib_per_second: undefined }, { iops: 0 }, { io_mib_per_second: 1.5 }, { iops: "2000" }]) {
    assert.equal(api.parseWebsite(site({ limits: { ...disk, ...bad } })), undefined, JSON.stringify(bad));
  }
  assert.equal(api.diskSpeedSummary(limits), "");
  assert.equal(api.diskSpeedSummary(disk), "Disk speed: up to 50 MB and 2000 operations a second, for reading and for writing each.");
  assert.equal(api.limitsSummary({ processes: 200, memory_mib: 1536, cpu_percent: 200 }), "Up to 200 processes, 1.5 GB of memory and 2 CPUs");
  assert.equal(api.limitsSummary({ processes: 32, memory_mib: 512, cpu_percent: 50 }), "Up to 32 processes, 512 MB of memory and 50% of one CPU");
});

// The browser proofs of the Overview read these two apart (docs/proofs:
// ux-admin-jobs/u01-site-limits, ux-flows-a/u03-website-page).
test("the Overview says the limits and the disk speed in elements of their own", () => {
  const source = readFileSync(new URL("../WebsiteLayout.tsx", import.meta.url), "utf8");
  assert.ok(source.includes('<span data-testid="usage-limits">{limitsSummary(site.limits)} at one time, shared by its PHP, SFTP sessions and cron jobs</span>'));
  assert.ok(source.includes('{diskSpeed && <>. <span data-testid="usage-disk-speed">{diskSpeed}</span></>}'));
});

test("a site's other domains and redirect count are read, and a server before them sends neither", () => {
  const listed = api.parseWebsite(site({ aliases: [{ name: "www.example.com", https: "on" }, { name: "example.net", https: "waiting_for_dns" }], redirect_count: 2 }));
  assert.deepEqual(listed.aliases, [{ name: "www.example.com", https: "on" }, { name: "example.net", https: "waiting_for_dns" }]);
  assert.equal(listed.redirect_count, 2);
  const { aliases: _a, redirect_count: _r, ...older } = site();
  const old = api.parseWebsite(older);
  assert.deepEqual([old.aliases, old.redirect_count], [[], 0]);
  for (const bad of [{ aliases: null }, { aliases: [{ name: "", https: "on" }] }, { aliases: [{ name: "x.example", https: "On Now" }] }, { redirect_count: -1 }, { redirect_count: "2" }]) {
    assert.equal(api.parseWebsite(site(bad)), undefined, JSON.stringify(bad));
  }
});

test("the install part offers the versions the server can still install, whatever the site's state", () => {
  assert.deepEqual(api.phpInstall(detail({ php_installable: ["8.4", "7.4", "8.0"] })), { kind: "ready", versions: ["7.4", "8.0", "8.4"] });
  assert.deepEqual(api.phpInstall(detail({ state: "suspended" })).kind, "ready");
  assert.match(api.phpInstall(detail({ php_installable: [] })).why, /Every PHP version this server can install is installed/);
});

test("installing a PHP version posts only the version, with CSRF, and reads what is installed now", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    return json({ $schema: "x", version: "7.4", installed: ["7.4", "8.3"], installable: ["8.0", "8.1", "8.2", "8.4"] });
  }, async () => {
    assert.deepEqual(await api.installPhpVersion("7.4"), { version: "7.4", installed: ["7.4", "8.3"], installable: ["8.0", "8.1", "8.2", "8.4"] });
  });
  const post = calls.find((call) => call.init.method === "POST");
  assert.equal(post.url, "/api/v1/websites/php-versions");
  assert.deepEqual(JSON.parse(post.init.body), { version: "7.4" });
  assert.equal(post.init.headers["X-CSRF-Token"], session.csrf_token);
  // An answer that does not name the version as installed is not a success.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ version: "7.4", installed: ["8.3"], installable: [] }), async () => {
    await assert.rejects(api.installPhpVersion("7.4"), (error) => error.message === "The panel could not confirm the change.");
  });
  // A version that is not X.Y is not sent at all.
  const sent = [];
  await withFetch(async (url) => { sent.push(url); return json(session); }, async () => {
    await assert.rejects(api.installPhpVersion("5.6; reboot"), (error) => error.status === 422 && error.message === "The PHP version was not installed.");
  });
  assert.deepEqual(sent, []);
});

test("a refused install says what happened, why and what next, in the server's words", async () => {
  const refuse = (status, title, body) => async (url) => url === "/api/v1/session" ? json(session) : json({ title, status, ...body }, status);
  const unlisted = "version must be one of 7.4, 8.0, 8.1, 8.2, 8.3, 8.4: the PHP versions this server can install.";
  await withFetch(refuse(422, "Unprocessable Entity", { detail: unlisted }), async () => {
    await assert.rejects(api.installPhpVersion("5.6"), (error) => error.status === 422 && error.message === "The PHP version was not installed." && error.why === unlisted && /put the cause right/.test(error.next) && /php-versions returned HTTP 422.*version 5\.6$/.test(error.technical));
  });
  const busy = "Another PHP version is being installed on this server, and one install runs at a time, so nothing was installed. Wait a few minutes, reload the page, then try again.";
  await withFetch(refuse(409, "Conflict", { detail: busy }), async () => {
    await assert.rejects(api.installPhpVersion("8.1"), (error) => error.status === 409 && error.why === busy && /Reload the page/.test(error.next));
  });
});

test("a suspended website carries its reason and since when; anything outside the server's rule is refused", () => {
  const suspension = { reason: "Invoice 1042 is unpaid", suspended_at: "2026-12-11T09:30:00Z", suspended_by: "local-operator" };
  assert.deepEqual(api.parseWebsite(site({ state: "suspended", suspension })).suspension, suspension);
  // A customer's answer has no suspended_by; an empty reason is no reason given.
  assert.deepEqual(api.parseWebsite(site({ state: "suspended", suspension: { reason: "", suspended_at: "2026-12-11T09:30:00Z" } })).suspension, { reason: "", suspended_at: "2026-12-11T09:30:00Z" });
  assert.equal("suspension" in api.parseWebsite(site()), false);
  // 200 letters of four bytes each are within the rule; Arabic is text like any other.
  assert.equal(api.parseWebsite(site({ suspension: { reason: "😀".repeat(200), suspended_at: "2026-12-11T09:30:00Z" } })).suspension.reason.length, 400);
  assert.ok(api.parseWebsite(site({ suspension: { reason: "الفاتورة 1042 غير مدفوعة", suspended_at: "2026-12-11T09:30:00Z" } })));
  for (const bad of [
    { reason: "a".repeat(201), suspended_at: "2026-12-11T09:30:00Z" },
    { reason: "a\nb", suspended_at: "2026-12-11T09:30:00Z" },
    { reason: "a b", suspended_at: "2026-12-11T09:30:00Z" },
    { reason: 5, suspended_at: "2026-12-11T09:30:00Z" },
    { reason: "x", suspended_at: "not a date" },
    { reason: "x", suspended_at: "2026-12-11T09:30:00Z", suspended_by: 7 },
    "x", null,
  ]) assert.equal(api.parseWebsite(site({ suspension: bad })), undefined, JSON.stringify(bad));
  assert.equal(api.parseWebsiteDetail(detail({ suspension_warning: "The website is suspended, but the panel could not keep the reason you gave, so its customer sees no reason." })).suspension_warning.startsWith("The website is suspended"), true);
  assert.equal(api.parseWebsiteDetail(detail({ suspension_warning: "" })), undefined);
  assert.equal("suspension_warning" in api.parseWebsiteDetail(detail()), false);
});

const note = { text: "Pays by bank transfer\nAsk\tfirst", changed_at: "2027-01-01T10:20:30Z", changed_by: "amina", revision: 12 };

test("a website carries the admin's note; one the panel cannot read is unknown, and hides no website", () => {
  assert.deepEqual(api.parseWebsite(site({ note })).note, note);
  assert.equal("note_unknown" in api.parseWebsite(site({ note })), false);
  const { changed_by: _, ...keyed } = note;
  assert.deepEqual(api.parseWebsite(site({ note: keyed })).note, keyed);
  assert.ok(api.parseWebsite(site({ note: { ...note, text: "😀".repeat(1000) } })).note);
  assert.deepEqual(api.parseWebsite(site({ note_unknown: true })), site({ note_unknown: true }));
  for (const key of ["note", "note_unknown"]) assert.equal(key in api.parseWebsite(site()), false, key);
  for (const bad of ["x", null, {}, { ...note, text: "" }, { ...note, text: "a\u0000b" }, { ...note, text: "a".repeat(2001) }, { ...note, revision: 0 }, { ...note, changed_at: "soon" }, { ...note, changed_by: 7 }]) {
    assert.deepEqual(api.parseWebsite(site({ note: bad })), site({ note_unknown: true }), JSON.stringify(bad));
  }
});

test("saving a note names the one the admin saw, and an empty one removes it", async () => {
  const posts = [];
  let answer = { account_id: accountId, note };
  await withFetch(async (url, init) => {
    if (url === "/api/v1/session") return json(session);
    posts.push([url, JSON.parse(init.body)]);
    return json(answer);
  }, async () => {
    assert.deepEqual(await api.setWebsiteNote(site(), note.text), note);
    answer = { account_id: accountId };
    assert.equal(await api.setWebsiteNote(site({ note }), ""), undefined);
    for (answer of [{}, { account_id: "f".repeat(32) }, { account_id: accountId, note: { text: "" } }]) {
      await assert.rejects(api.setWebsiteNote(site(), "x"), (error) => error.status === 0 && error.message === "The panel could not confirm the change.");
    }
  });
  assert.deepEqual(posts.slice(0, 2), [
    [`/api/v1/websites/sites/${accountId}/note`, { note: note.text, expected_note_revision: 0 }],
    [`/api/v1/websites/sites/${accountId}/note`, { note: "", expected_note_revision: 12 }],
  ]);
  const stale = "Another admin changed this note after the page loaded it, so yours was not saved.";
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail: stale }, 409), async () => {
    await assert.rejects(api.setWebsiteNote(site({ note }), "x"), (error) => error.status === 409 && error.message === "The note was not saved." && error.why === stale && /expected note revision 12$/.test(error.technical));
  });
  // Whatever went wrong on the way, the words are still in the dialog: no
  // advice to reload the page, which would throw them away.
  const lost = [() => { throw new TypeError("network"); }, () => json({ account_id: accountId, note: { text: "" } }), () => json({ status: 502 }, 502), () => json({ status: 409 }, 409)];
  for (const answer of lost) await withFetch(async (url) => url === "/api/v1/session" ? json(session) : answer(), async () => {
    await assert.rejects(api.setWebsiteNote(site({ note }), "x"), (error) => /^Save again here: if the first save went through, nothing changes twice\./.test(error.next) && !/Reload/.test(error.next));
  });
  const damaged = "The notes could not be read: the file that keeps them is damaged. Nothing was changed.";
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Service Unavailable", status: 503, detail: damaged, errors: [{ message: "/srv/state/notes.json: damaged" }] }, 503), async () => {
    await assert.rejects(api.setWebsiteNote(site(), "x"), (error) => error.why === damaged && /^When that is put right, save the note again/.test(error.next) && error.technical.includes("notes.json"));
  });
});

test("a suspend sends the reason only when one is given; a resume never does", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    return json(detail({ revision: 8, state: JSON.parse(init.body).state }));
  }, async () => {
    await api.setWebsiteState(detail(), "suspended", { reason: "Invoice 1042 is unpaid" });
    await api.setWebsiteState(detail(), "suspended");
    await api.setWebsiteState(detail({ state: "suspended" }), "suspended", { reason: "" });
    await api.setWebsiteState(detail({ state: "suspended" }), "active", { reason: "ignored" });
  });
  assert.deepEqual(calls.filter((call) => call.init.method === "POST").map((call) => JSON.parse(call.init.body)), [
    { state: "suspended", reason: "Invoice 1042 is unpaid", expected_revision: 7 },
    { state: "suspended", expected_revision: 7 },
    { state: "suspended", reason: "", expected_revision: 7 },
    { state: "active", expected_revision: 7 },
  ]);
});

test("a refused change of the reason says the reason was not changed", async () => {
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ detail: "The reason has a line break. Write it on one line. Nothing changed." }, 422), async () => {
    await assert.rejects(api.setWebsiteState(detail({ state: "suspended" }), "suspended", { reason: "x" }),
      (error) => error.status === 422 && error.message === "The reason was not changed." && error.why === "The reason has a line break. Write it on one line. Nothing changed." && /save the reason again/.test(error.next));
    await assert.rejects(api.setWebsiteState(detail(), "suspended", { reason: "x" }), (error) => error.message === "The website was not suspended.");
  });
});

test("a website in the list carries its last backup as the panel recorded it, checked as a website's backups read checks it", () => {
  const failed = { kind: "backup", status: "failed", started_at: "2026-12-01T02:30:00Z", finished_at: "2026-12-01T02:31:00Z", actor: "scheduler",
    message: "The server's backup tools could not run, so nothing was backed up.", detail: "account service: account service unavailable\nrun the installer again" };
  assert.deepEqual(api.parseWebsite(site({ last_backup: failed })).last_backup, failed);
  const worked = { kind: "backup", status: "succeeded", started_at: "2026-12-01T02:30:00Z", finished_at: "2026-12-01T02:41:00Z", actor: "scheduler", snapshot: "e".repeat(64), message: "The site and its databases were backed up." };
  assert.deepEqual(api.parseWebsite(site({ last_backup: worked })).last_backup, worked);
  // None yet, and a server from before it: no key at all.
  assert.equal("last_backup" in api.parseWebsite(site()), false);
  assert.equal("last_backup" in api.parseWebsite(site({ last_backup: null })), false);
  for (const bad of [
    { ...failed, status: "never" }, { ...failed, kind: "export" }, { ...failed, finished_at: "not a time" }, { ...failed, started_at: "x".repeat(65) },
    { ...failed, message: 5 }, { ...failed, actor: null }, { ...failed, step: "s".repeat(33) }, { ...failed, detail: "d".repeat(2001) },
    { ...worked, snapshot: "e".repeat(65) }, { ...worked, what: "everything" }, "failed", [],
  ]) assert.equal(api.parseWebsite(site({ last_backup: bad })), undefined, JSON.stringify(bad).slice(0, 60));
});

// Whether the website waits for its first nightly backup, as the server
// says it in the list (waits_first_nightly, internal/api/websites.go): a
// boolean, or left out (a partly deleted website, a panel without backups,
// a server from before it), and then nothing is made up.
test("a website in the list carries whether it waits for its first nightly backup, or nothing", () => {
  assert.equal(api.parseWebsite(site({ waits_first_nightly: true })).waits_first_nightly, true);
  assert.equal(api.parseWebsite(site({ waits_first_nightly: false })).waits_first_nightly, false);
  assert.equal("waits_first_nightly" in api.parseWebsite(site()), false);
  for (const bad of ["yes", "true", 1, 0, null, {}]) assert.equal(api.parseWebsite(site({ waits_first_nightly: bad })), undefined, JSON.stringify(bad));
});

// Whether this server gets and renews websites' certificates, as the server
// says it in the list and the read (certificates_set_up,
// internal/api/websites.go): a boolean, the same for every website, or left
// out by a server from before it, and then nothing is made up.
test("a website carries whether certificates are set up on this server, or nothing", () => {
  assert.equal(api.parseWebsite(site({ certificates_set_up: true })).certificates_set_up, true);
  assert.equal(api.parseWebsite(site({ certificates_set_up: false })).certificates_set_up, false);
  assert.equal("certificates_set_up" in api.parseWebsite(site()), false);
  for (const bad of ["yes", "false", 1, 0, null, {}]) assert.equal(api.parseWebsite(site({ certificates_set_up: bad })), undefined, JSON.stringify(bad));
  // The one-site read keeps it too.
  assert.equal(api.parseWebsiteDetail(site({ certificates_set_up: false, php_versions: ["8.3"] })).certificates_set_up, false);
});

test("an app website names its app and has an admin address but no WordPress version", () => {
  const app = { id: "nextcloud", name: "Nextcloud", version: "35.0.4" };
  const good = site({ kind: "app", app, wordpress_version: "", admin_url: "https://example.com/index.php/settings/admin" });
  assert.deepEqual(api.parseWebsite(good).app, app);
  assert.equal(api.websiteKindName(api.parseWebsite(good)), "Nextcloud");
  for (const bad of [{ app: undefined }, { app: { ...app, name: "" } }, { admin_url: "" }, { wordpress_version: "7.1" }])
    assert.equal(api.parseWebsite({ ...good, ...bad }), undefined, JSON.stringify(bad));
  assert.equal(api.parseWebsite(site({ kind: "wordpress", app })).app, undefined);
});
