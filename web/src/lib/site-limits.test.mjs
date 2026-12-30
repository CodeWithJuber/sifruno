// Website limits checks with synthetic sites, sessions and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const source = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(source("./sites-api.ts"));
const websitesURL = moduleURL(source("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const api = await import(moduleURL(source("./site-limits.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const limits = { processes: 100, memory_mib: 1024, cpu_percent: 100 };
const site = (change = {}) => ({
  account_id: accountId, username: "example", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-21T12:30:00Z" }, php_version: "8.3", wordpress_version: "7.1.5",
  url: "https://example.com/", admin_url: "https://example.com/wp-admin/", created_at: "2026-11-23T10:00:00Z", revision: 7, site_folder_changed: false,
  limits, aliases: [], redirect_count: 0, php_versions: ["8.3"], php_installable: [], ...change,
});
const account = (change = {}) => ({ id: accountId, username: "example", domain: "example.com", plan: "default", state: "active", revision: 7, limits, ...change });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-23T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the state line says the limits in force in limitsSummary's words", () => {
  assert.equal(api.limitsInForce(limits), "Up to 100 processes, 1 GB of memory and 1 CPU at one time.");
  assert.equal(api.limitsInForce(undefined), "Not reported by the server.");
});

test("limits can change for a live or suspended website only", () => {
  assert.deepEqual(api.limitsChange({ state: "active" }), { kind: "ready" });
  assert.deepEqual(api.limitsChange({ state: "suspended" }), { kind: "ready" });
  assert.equal(api.limitsChange({ state: "partly_deleted" }).kind, "blocked");
  assert.match(api.limitsChange({ state: "partly_deleted" }).why, /already deleted/);
  assert.match(api.limitsChange({ state: "recovery_required" }).why, /until the hosting account has been checked/);
  assert.equal(api.limitsChange({ state: "something_new" }).kind, "blocked");
});

test("the effect sentence names the PHP restart only for a website with PHP", () => {
  assert.match(api.limitsEffect({ php_version: "8.3" }), /restarts its PHP/);
  assert.doesNotMatch(api.limitsEffect({ php_version: "" }), /PHP/);
});

test("the form shows plain units and reads them back exactly", () => {
  assert.deepEqual(api.draftOf(limits), { processes: "100", memory: "1", cpu: "1" });
  assert.deepEqual(api.draftOf({ processes: 32, memory_mib: 1536, cpu_percent: 50 }), { processes: "32", memory: "1.5", cpu: "0.5" });
  // 1000 MiB shows as 0.98 GB; untouched, it is sent back as 1000.
  const odd = { processes: 100, memory_mib: 1000, cpu_percent: 150 };
  assert.deepEqual(api.readDraft(api.draftOf(odd), odd), { limits: odd, errors: {} });
  assert.deepEqual(api.readDraft({ processes: "200", memory: "2", cpu: "2" }, limits).limits, { processes: 200, memory_mib: 2048, cpu_percent: 200 });
  assert.deepEqual(api.readDraft({ processes: " 200 ", memory: "0,5", cpu: ".25" }, limits).limits, { processes: 200, memory_mib: 512, cpu_percent: 25 });
});

test("each field says its range when it is outside it, and nothing is read then", () => {
  const edges = [
    [{ processes: "31", memory: "1", cpu: "1" }, ["processes"]],
    [{ processes: "4097", memory: "1", cpu: "1" }, ["processes"]],
    [{ processes: "100.5", memory: "1", cpu: "1" }, ["processes"]],
    [{ processes: "", memory: "1", cpu: "1" }, ["processes"]],
    [{ processes: "100", memory: "0.2", cpu: "1" }, ["memory"]],
    [{ processes: "100", memory: "64.1", cpu: "1" }, ["memory"]],
    [{ processes: "100", memory: "-1", cpu: "1" }, ["memory"]],
    [{ processes: "100", memory: "1", cpu: "0.09" }, ["cpu"]],
    [{ processes: "100", memory: "1", cpu: "64.01" }, ["cpu"]],
    [{ processes: "abc", memory: "1e3", cpu: "1x" }, ["processes", "memory", "cpu"]],
  ];
  for (const [draft, wrong] of edges) {
    const read = api.readDraft(draft, limits);
    assert.equal(read.limits, undefined, JSON.stringify(draft));
    assert.deepEqual(Object.keys(read.errors).sort(), [...wrong].sort(), JSON.stringify(draft));
    for (const name of wrong) assert.equal(read.errors[name], api.fieldRange[name]);
  }
  for (const draft of [{ processes: "32", memory: "0.25", cpu: "0.1" }, { processes: "4096", memory: "64", cpu: "64" }]) {
    const read = api.readDraft(draft, limits);
    assert.deepEqual(read.errors, {});
    assert.ok(read.limits);
  }
  assert.deepEqual(api.readDraft({ processes: "32", memory: "0.25", cpu: "0.1" }, limits).limits, { processes: 32, memory_mib: 256, cpu_percent: 10 });
  assert.deepEqual(api.readDraft({ processes: "4096", memory: "64", cpu: "64" }, limits).limits, { processes: 4096, memory_mib: 65536, cpu_percent: 6400 });
  assert.match(api.fieldRange.processes, /32 to 4096/);
  assert.match(api.fieldRange.memory, /0\.25 GB.*64 GB/);
  assert.match(api.fieldRange.cpu, /0\.1 to 64/);
});

test("the live result reads like the Overview", () => {
  assert.equal(api.limitsPreview({ processes: 200, memory_mib: 2048, cpu_percent: 200 }), "This website may use: Up to 200 processes, 2 GB of memory and 2 CPUs at one time.");
  assert.match(api.limitsPreview(undefined), /Fix the marked fields/);
  assert.equal(api.sameLimits(limits, { ...limits }), true);
  assert.equal(api.sameLimits(limits, { ...limits, cpu_percent: 200 }), false);
  assert.equal(api.sameLimits(limits, undefined), false);
  assert.deepEqual(api.defaultLimits, { processes: 100, memory_mib: 1024, cpu_percent: 100, io_mib_per_second: 50, iops: 2000 });
});

const withDisk = { ...limits, io_mib_per_second: 50, iops: 2000 };

test("disk speed is said, edited and sent only when the server limits it", () => {
  const speed = "Disk speed: up to 50 MB and 2000 operations a second, for reading and for writing each.";
  assert.equal(api.limitsInForce(withDisk), `Up to 100 processes, 1 GB of memory and 1 CPU at one time. ${speed}`);
  assert.equal(api.limitsPreview(withDisk), `This website may use: Up to 100 processes, 1 GB of memory and 1 CPU at one time. ${speed}`);
  assert.equal(api.changedSentence("example.com", withDisk), `The limits of example.com changed. It may now use: Up to 100 processes, 1 GB of memory and 1 CPU at one time. ${speed}`);
  assert.deepEqual(api.draftOf(withDisk), { processes: "100", memory: "1", cpu: "1", speed: "50", operations: "2000" });
  assert.deepEqual(api.readDraft({ processes: "100", memory: "1", cpu: "1", speed: "120", operations: " 8000 " }, withDisk).limits, { ...limits, io_mib_per_second: 120, iops: 8000 });
  assert.equal(api.sameLimits(withDisk, { ...withDisk }), true);
  assert.equal(api.sameLimits(withDisk, { ...withDisk, iops: 2001 }), false);
  assert.equal(api.sameLimits(withDisk, { ...withDisk, io_mib_per_second: 51 }), false);
  assert.deepEqual(api.planBody("p", withDisk, 1, "n").limits, withDisk);
  assert.deepEqual(api.defaultsFor(withDisk), withDisk);
  assert.match(api.defaultsSentence(withDisk), /50 MB and 2000 operations a second/);
  // An older server: no fields, no defaults and nothing sent for it.
  assert.equal(api.hasDiskSpeed(limits), false);
  assert.deepEqual(api.defaultsFor(limits), limits);
  assert.deepEqual(api.defaultsFor(undefined), limits);
  assert.doesNotMatch(api.defaultsSentence(limits), /disk/i);
  assert.deepEqual(api.readDraft({ processes: "200", memory: "1", cpu: "1", speed: "7", operations: "7" }, limits), { limits: { ...limits, processes: 200 }, errors: {} });
});

test("disk speed out of its range is refused in its own field", () => {
  const read = (change) => api.readDraft({ processes: "100", memory: "1", cpu: "1", speed: "50", operations: "2000", ...change }, withDisk);
  for (const speed of ["0", "10241", "1.5", "", "fast", "-1"]) {
    assert.deepEqual(read({ speed }), { errors: { speed: api.fieldRange.speed } }, speed);
  }
  for (const operations of ["99", "1000001", "100.5", "", undefined]) {
    assert.deepEqual(read({ operations }), { errors: { operations: api.fieldRange.operations } }, String(operations));
  }
  assert.deepEqual(read({ speed: "1", operations: "100" }).limits, { ...limits, io_mib_per_second: 1, iops: 100 });
  assert.deepEqual(read({ speed: "10240", operations: "1000000" }).limits, { ...limits, io_mib_per_second: 10240, iops: 1000000 });
  assert.match(api.fieldRange.speed, /1 to 10240/);
  assert.match(api.fieldRange.operations, /100 to 1000000/);
});

test("the answer's disk speed is the website's, and out of bounds is not read", () => {
  const next = { ...limits, io_mib_per_second: 80, iops: 4000 };
  assert.deepEqual(api.siteAfter(site(), account({ revision: 8, limits: next })), site({ revision: 8, limits: next }));
  for (const bad of [{ iops: 99 }, { io_mib_per_second: 0 }, { iops: undefined }, { io_mib_per_second: "80" }]) {
    assert.equal(api.siteAfter(site(), account({ revision: 8, limits: { ...next, ...bad } })), undefined, JSON.stringify(bad));
  }
});

test("an empty note sends the fixed reason; a note is trimmed and bounded", () => {
  assert.equal(api.reasonOf(""), api.defaultReason);
  assert.equal(api.reasonOf("   "), api.defaultReason);
  assert.equal(api.reasonOf("  More traffic in December "), "More traffic in December");
  assert.equal(api.noteProblem(""), undefined);
  assert.equal(api.noteProblem("é".repeat(250)), undefined);
  assert.match(api.noteProblem("é".repeat(251)), /500/);
  assert.match(api.noteProblem("a\u0007b"), /letters/);
  // The default itself is what the server takes: trimmed, short, no control characters.
  assert.equal(api.defaultReason.trim(), api.defaultReason);
  assert.equal(api.noteProblem(api.defaultReason), undefined);
});

test("the plan name is read from the account list and never guessed", () => {
  assert.deepEqual(api.accountPlan({ items: [account({ id: "f".repeat(32), plan: "other" }), account({ plan: "Business" })] }, accountId), { kind: "plan", plan: "Business", revision: 7 });
  assert.deepEqual(api.accountPlan({ items: [account({ id: "f".repeat(32) })] }, accountId), { kind: "missing" });
  for (const bad of ["", " default", "default ", "a\nb", "x".repeat(65), 3, null, undefined]) {
    assert.equal(api.accountPlan({ items: [account({ plan: bad })] }, accountId).kind, "unreadable", JSON.stringify(bad));
  }
  assert.equal(api.accountPlan({ items: [account({ revision: 0 })] }, accountId).kind, "unreadable");
  assert.equal(api.accountPlan({ sites: [] }, accountId).kind, "unreadable");
  assert.equal(api.validPlanName("x".repeat(64)), true);
  const missing = api.planProblem({ kind: "missing" });
  assert.equal(missing.status, 404);
  assert.match(missing.message, /plan could not be read/);
  assert.match(api.planProblem({ kind: "unreadable", detail: "d" }).why, /does not guess/);
});

test("the body is exactly what the plan route takes", () => {
  assert.deepEqual(api.planBody("default", { processes: 200, memory_mib: 2048, cpu_percent: 200, extra: 1 }, 7, ""), {
    plan: "default", limits: { processes: 200, memory_mib: 2048, cpu_percent: 200 }, expected_revision: 7, reason: api.defaultReason,
  });
  assert.deepEqual(Object.keys(api.planBody("p", limits, 1, "n")), ["plan", "limits", "expected_revision", "reason"]);
});

test("the answer gives the website its new limits and revision, or nothing", () => {
  const next = { processes: 200, memory_mib: 2048, cpu_percent: 200 };
  const after = api.siteAfter(site(), account({ revision: 8, limits: next, plan: "default" }));
  assert.deepEqual(after, site({ revision: 8, limits: next }));
  assert.equal(api.siteAfter(site(), account({ id: "f".repeat(32), revision: 8, limits: next })), undefined);
  assert.equal(api.siteAfter(site(), account({ revision: 8, limits: undefined })), undefined);
  assert.equal(api.siteAfter(site(), account({ revision: 8, limits: { ...next, cpu_percent: 9 } })), undefined);
  assert.equal(api.siteAfter(site(), account({ revision: 0, limits: next })), undefined);
  assert.equal(api.siteAfter(site(), "nope"), undefined);
  assert.equal(api.changedSentence("example.com", next), "The limits of example.com changed. It may now use: Up to 200 processes, 2 GB of memory and 2 CPUs at one time.");
});

test("refusals say why and what next, with the server's words under Technical details", () => {
  assert.match(api.explainLimits("change", 409).why, /changed after this page was loaded/);
  assert.match(api.explainLimits("change", 409).next, /Reload this website/);
  assert.match(api.explainLimits("change", 422, "The web server's configuration test failed with this change, so the server kept its old configuration and the account is unchanged").why, /kept the old ones/);
  assert.match(api.explainLimits("change", 422, "Invalid native account request").why, /did not accept/);
  for (const status of [0, 400, 401, 403, 404, 409, 422, 429, 503, 500]) {
    for (const op of ["plan", "change"]) {
      const { why, next } = api.explainLimits(op, status, "Linux account broker unavailable");
      assert.ok(why && next, `${op} ${status}`);
      assert.doesNotMatch(`${why} ${next}`, /broker|restic|account service|panel helper/i, `${op} ${status}`);
    }
  }
});

test("a change reads the plan, sends the body with the CSRF token and returns the website", async () => {
  const seen = [];
  const next = { processes: 200, memory_mib: 2048, cpu_percent: 200 };
  await withFetch(async (url, init = {}) => {
    seen.push({ url: String(url), method: init.method ?? "GET", headers: init.headers, body: init.body });
    if (url === "/api/v1/accounts") return json({ items: [account({ plan: "Business" })] });
    if (url === "/api/v1/session") return json(session);
    if (url === `/api/v1/accounts/${accountId}/plan`) return json(account({ plan: "Business", revision: 8, limits: next }));
    return json({}, 404);
  }, async () => {
    const plan = await api.readAccountPlan(accountId);
    assert.deepEqual(plan, { plan: "Business", revision: 7 });
    const after = await api.changeSiteLimits(site(), plan.plan, next, "");
    assert.deepEqual(after, site({ revision: 8, limits: next }));
  });
  const post = seen.find((r) => r.method === "POST");
  assert.equal(post.url, `/api/v1/accounts/${accountId}/plan`);
  assert.equal(post.headers["X-CSRF-Token"], session.csrf_token);
  assert.equal(post.headers["Content-Type"], "application/json");
  assert.deepEqual(JSON.parse(post.body), { plan: "Business", limits: next, expected_revision: 7, reason: api.defaultReason });
});

test("a stale revision is a 409 with the next step; nothing is sent for bad input", async () => {
  let posts = 0;
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    posts += 1;
    return json({ title: "Conflict", status: 409, detail: "Account identity, domain or revision changed; refresh and review before retrying" }, 409);
  }, async () => {
    await assert.rejects(api.changeSiteLimits(site(), "default", { processes: 200, memory_mib: 2048, cpu_percent: 200 }, ""), (error) => {
      assert.equal(error.status, 409);
      assert.equal(error.message, "The limits were not changed.");
      assert.match(error.next, /Reload this website/);
      assert.match(error.technical, /HTTP 409.*expected revision 7/);
      return true;
    });
    assert.equal(posts, 1);
    await assert.rejects(api.changeSiteLimits(site(), "default", { processes: 1, memory_mib: 2048, cpu_percent: 200 }, ""), /not changed/);
    await assert.rejects(api.changeSiteLimits(site(), " default", limits, ""), /not changed/);
    await assert.rejects(api.changeSiteLimits(site(), "default", limits, "a\u0000b"), /not changed/);
    assert.equal(posts, 1);
  });
});

test("an answer without the account's limits makes the page read the website again", async () => {
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ id: accountId, revision: 8 }), async () => {
    assert.equal(await api.changeSiteLimits(site(), "default", { processes: 200, memory_mib: 2048, cpu_percent: 200 }, ""), undefined);
  });
});

test("a plan that cannot be read says so and what to do", async () => {
  await withFetch(async () => json({ title: "Service Unavailable", status: 503, detail: "Linux account broker unavailable" }, 503), async () => {
    await assert.rejects(api.readAccountPlan(accountId), (error) => {
      assert.equal(error.status, 503);
      assert.match(error.message, /plan could not be read/);
      assert.doesNotMatch(error.why, /broker/);
      assert.match(error.technical, /broker/);
      return true;
    });
  });
  await withFetch(async () => json({ items: [] }), async () => {
    await assert.rejects(api.readAccountPlan(accountId), (error) => error.status === 404 && /may have been deleted/.test(error.next));
  });
});
