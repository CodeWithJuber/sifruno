// Cron jobs, logs and usage client checks with synthetic answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const formatURL = moduleURL(readFileSync(new URL("./format.ts", import.meta.url), "utf8"));
const websitesURL = moduleURL(readFileSync(new URL("./websites-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL)));
const api = await import(moduleURL(readFileSync(new URL("./site-tools-api.ts", import.meta.url), "utf8")
  .replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL))));
const websites = await import(websitesURL);

const accountId = "0123456789abcdef0123456789abcdef";
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-23T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const cron = (change = {}) => ({
  jobs: [{ schedule: "*/5 * * * *", command: "php ~/public_html/wp-cron.php > /dev/null 2>&1", next_run: "2026-11-24T10:10:00+04:00" }],
  max_jobs: 50, server_time: "2026-11-24T10:07:30+04:00", revision: 7, state: "active", ...change,
});

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("schedules follow the account service's grammar", () => {
  for (const s of ["* * * * *", "*/5 * * * *", "0 3 * * 1-5", "0,30 9-17 * * 1,3,5", "59 23 31 12 7", "1-59/2 * * * *", "  0   3 * * *  "]) {
    assert.equal(api.scheduleProblem(s), undefined, s);
  }
  for (const s of ["", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "5/10 * * * *", "5-1 * * * *", "1,,2 * * * *", "@daily", "* * * jan *", "0~30 * * * *", "100 * * * *"]) {
    assert.ok(api.scheduleProblem(s), s);
  }
  assert.match(api.scheduleProblem("60 * * * *"), /minute field "60"/);
  assert.equal(api.normalizeSchedule(" 0\t3  * * * "), "0 3 * * *");
  for (const preset of api.cronPresets) assert.equal(api.scheduleProblem(preset.schedule), undefined, preset.id);
  assert.equal(api.scheduleLabel("0 3 * * *"), "Every day at 03:00");
  assert.equal(api.scheduleLabel("1 2 3 4 5"), undefined);
});

test("plain schedules are said in words, and the rest are not guessed at", () => {
  const said = {
    "* * * * *": "Every minute", "*/5 * * * *": "Every 5 minutes", "*/10 * * * *": "Every 10 minutes", "0 * * * *": "Every hour", "15 * * * *": "Every hour at minute 15",
    "0 */4 * * *": "Every 4 hours", "30 */2 * * *": "Every 2 hours at minute 30", "0 3 * * *": "Every day at 03:00", "5 17 * * *": "Every day at 17:05",
    "0 3 * * 0": "Every Sunday at 03:00", "15 3 * * 1": "Mondays at 03:15", "0 9 * * 1,4": "Mondays and Thursdays at 09:00", "0 9 * * 0,1,6": "Mondays, Saturdays and Sundays at 09:00",
    "0 9 * * 7": "Sundays at 09:00", "30 2 * * 1-5": "Monday to Friday at 02:30", "0 6 * * 5-7": "Friday to Sunday at 06:00",
    "0 3 1 * *": "On the 1st of every month at 03:00", "45 1 22 * *": "On the 22nd of every month at 01:45", "0 0 31 * *": "On the 31st of each month that has one, at 00:00", "0 4 2 3 *": "Every year on 2 March at 04:00",
    "*/1 * * * *": "Every minute", "0 0 * * 0-7": "Every day at 00:00", "0 0 31 12 *": "Every year on 31 December at 00:00", "0 0 28 2 *": "Every year on 28 February at 00:00",
  };
  for (const [schedule, words] of Object.entries(said)) assert.equal(api.scheduleWords(schedule), words, schedule);
  for (const schedule of ["*/7 * * * *", "0 */5 * * *", "0 9-17 * * *", "0,30 * * * *", "0 3 1 * 1", "0 3 * 1 *", "0 3 * * 1-5/2", "* 3 * * *", "0 0 31 4 *", "0 0 29 2 *", "@daily", "nonsense"]) {
    assert.equal(api.scheduleWords(schedule), undefined, schedule);
  }
});

test("a log's line says what it is for and how much is shown", () => {
  const log = (change) => ({ kind: "error", lines: [], truncated: false, size_bytes: 0, missing: false, ...change });
  assert.equal(api.logSummary("error", log({ missing: true })), "What went wrong, such as PHP errors. No error log yet.");
  assert.equal(api.logSummary("access", log()), "Every request to the website. The access log is empty.");
  assert.equal(api.logSummary("error", log({ lines: ["a"] })), "What went wrong, such as PHP errors. The newest line.");
  assert.equal(api.logSummary("access", log({ lines: ["a", "b"] })), "Every request to the website. The newest 2 lines, last at the bottom.");
  assert.match(api.logSummary("access", log({ lines: ["a", "b"], truncated: true, size_bytes: 2048 })), /last at the bottom, of 2\u00a0KB\.$/);
});

test("commands are one line without %", () => {
  assert.equal(api.commandProblem("php artisan schedule:run >> ~/cron.log 2>&1"), undefined);
  assert.equal(api.commandProblem("x".repeat(1024)), undefined);
  for (const c of ["", " true", "true ", "-n true", "* true", "echo a\n* * * * * id", "echo a\rb", "date +%s", "a\tb", "a\u2028b", "é".repeat(513)]) {
    assert.ok(api.commandProblem(c), JSON.stringify(c));
  }
});

test("values read in plain words", () => {
  // bytesLabel is lib/format's formatBytes now (format.test.mjs covers it).
  const point = (n) => new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(n);
  assert.equal(api.bytesLabel(0), "0\u00a0B");
  assert.equal(api.bytesLabel(1536), `${point(1.5)}\u00a0KB`);
  assert.equal(api.bytesLabel(200 * 1024 * 1024), "200\u00a0MB");
  assert.equal(api.bytesLabel(1.25 * 1024 ** 3), `${point(1.3)}\u00a0GB`);
  assert.equal(api.serverZone("2026-11-24T10:07:30+04:00"), "UTC+04:00");
  assert.equal(api.serverZone("2026-11-24T10:07:30Z"), "UTC");
  // The run time is shown on the server's clock, whatever the reader's zone.
  assert.equal(api.serverClock("2026-11-24T10:10:00+04:00", "en-GB"), "24 Nov 2026, 10:10");
  assert.match(api.serverClock(""), /^Never/);
  assert.deepEqual(api.diskUse({ disk_used_bytes: 50 * 1024 * 1024, disk_limit_bytes: 200 * 1024 * 1024, traffic_month: "2026-11", traffic_bytes: 0, traffic_complete: true }), { used: "50\u00a0MB", limit: "200\u00a0MB", percent: 25, near: false, full: false });
  assert.deepEqual(api.diskUse({ disk_used_bytes: 10, disk_limit_bytes: 0, traffic_month: "2026-11", traffic_bytes: 0, traffic_complete: true }), { used: "10\u00a0B", near: false, full: false });
  assert.equal(api.monthLabel("2026-11", "en-GB"), "November 2026");
});

test("answers are checked against the contract", () => {
  assert.deepEqual(api.parseWebsiteCron({ $schema: "x", ...cron() }), { ...cron(), recorded: true });
  assert.equal(api.parseWebsiteCron(cron({ jobs: [{ schedule: "@reboot", command: "x", next_run: "" }] })), undefined);
  assert.equal(api.parseWebsiteCron(cron({ max_jobs: 10 })), undefined);
  assert.equal(api.parseWebsiteCron(cron({ revision: 0 })), undefined);
  assert.equal(api.parseWebsiteCron(cron({ jobs: Array.from({ length: 51 }, () => cron().jobs[0]) })), undefined);
  const log = { kind: "access", lines: ['1.2.3.4 - - [24/Nov/2026:10:00:00 +0400] "GET /<script> HTTP/1.1" 200 5'], truncated: true, size_bytes: 4096, missing: false };
  assert.deepEqual(api.parseWebsiteLog(log, "access"), log);
  assert.equal(api.parseWebsiteLog(log, "error"), undefined);
  assert.equal(api.parseWebsiteLog({ ...log, lines: [1] }, "access"), undefined);
  const usage = { disk_used_bytes: 1, disk_limit_bytes: 0, traffic_month: "2026-11", traffic_bytes: 5, traffic_complete: false };
  assert.deepEqual(websites.parseWebsiteUsage(usage), usage);
  assert.equal(websites.parseWebsiteUsage({ ...usage, traffic_month: "2026-13" }), undefined);
  assert.equal(websites.parseWebsiteUsage({ ...usage, disk_used_bytes: -1 }), undefined);
  // The list takes usage when it is there, and refuses a malformed one.
  const site = { account_id: accountId, username: "example", domain: "example.com", kind: "php", state: "active", https: { on: false, not_after: "" }, php_version: "8.3", wordpress_version: "", url: "http://example.com/", admin_url: "", created_at: "2026-11-23T10:00:00Z", revision: 7, site_folder_changed: false };
  assert.deepEqual(websites.parseWebsite({ ...site, usage }).usage, usage);
  assert.equal(websites.parseWebsite({ ...site, usage: { ...usage, traffic_bytes: "5" } }), undefined);
});

test("saving sends the whole list with the revision and the session's CSRF token", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    return json(cron({ revision: 8, jobs: [] }));
  }, async () => {
    const saved = await api.saveCron(accountId, 7, [{ schedule: "0 3 * * *", command: "~/nightly.sh" }]);
    assert.equal(saved.revision, 8);
  });
  assert.equal(calls.length, 2);
  const post = calls[1];
  assert.equal(post.url, `/api/v1/websites/sites/${accountId}/cron`);
  assert.equal(post.init.method, "POST");
  assert.equal(post.init.headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(JSON.parse(post.init.body), { jobs: [{ schedule: "0 3 * * *", command: "~/nightly.sh" }], expected_revision: 7 });
});

test("a refusal says what happened, why and what next, with the server's detail", async () => {
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Unprocessable Entity", status: 422, detail: "Job 1: The command contains %, which cron turns into a new line." }, 422), async () => {
    await assert.rejects(api.saveCron(accountId, 7, [{ schedule: "* * * * *", command: "x" }]), (error) => {
      assert.equal(error.name, "SiteToolsApiError");
      assert.equal(error.message, "The cron jobs were not saved.");
      assert.match(error.why, /^Job 1: The command contains %/);
      assert.match(error.technical, /HTTP 422/);
      return true;
    });
  });
  await withFetch(async () => json({ title: "Unauthorized", status: 401 }, 401), async () => {
    await assert.rejects(api.saveCron(accountId, 7, []), (error) => error.status === 401 && /nothing was sent/.test(error.technical));
  });
  await assert.rejects(api.getCron("not-an-id"), (error) => error.status === 404 && /nothing was sent/.test(error.technical));
});

test("reads go to the site's own routes and check the answer", async () => {
  const seen = [];
  await withFetch(async (url) => {
    seen.push(url);
    if (url.endsWith("/cron")) return json(cron());
    if (url.endsWith("/logs/error")) return json({ kind: "error", lines: [], truncated: false, size_bytes: 0, missing: true });
    if (url.endsWith("/usage")) return json({ disk_used_bytes: 1024, disk_limit_bytes: 2048, traffic_month: "2026-11", traffic_bytes: 99, traffic_complete: true });
    return json({}, 404);
  }, async () => {
    assert.equal((await api.getCron(accountId)).jobs.length, 1);
    assert.equal((await api.getLog(accountId, "error")).missing, true);
    assert.equal((await api.getUsage(accountId)).traffic_bytes, 99);
  });
  assert.deepEqual(seen, [`/api/v1/websites/sites/${accountId}/cron`, `/api/v1/websites/sites/${accountId}/logs/error`, `/api/v1/websites/sites/${accountId}/usage`]);
  await withFetch(async () => json({ kind: "access", lines: "not a list" }), async () => {
    await assert.rejects(api.getLog(accountId, "access"), (error) => /did not match the contract/.test(error.technical));
  });
});

test("the disk is near its limit from 80% of it, by the bytes and not the rounded share", () => {
  const mib = 1024 * 1024;
  const use = (used, limit) => api.diskUse({ disk_used_bytes: used * mib, disk_limit_bytes: limit * mib, traffic_month: "2026-11", traffic_bytes: 0, traffic_complete: true });
  assert.equal(api.usageWarningPercent, 80);
  assert.deepEqual([use(799, 1000).near, use(800, 1000).near, use(900, 1000).near], [false, true, true]);
  // 79.6% shows as 80% but is not at the line yet, as on the gauge.
  assert.deepEqual([use(796, 1000).percent, use(796, 1000).near], [80, false]);
  assert.deepEqual([use(1000, 1000).near, use(1000, 1000).full], [true, true]);
  // The file system refuses the write that would pass the limit, so a full
  // website stops just short of it; 100% is said of a full one only.
  assert.deepEqual([use(199.2, 200).percent, use(199.2, 200).full], [100, true]);
  assert.deepEqual([use(999, 1000).percent, use(999, 1000).full], [99, false]);
  assert.deepEqual([use(5000, 0).near, use(5000, 0).full], [false, false], "no limit, nothing to be near");
});

// What only an admin can do: look at the server, its services and its logs.
const adminSteps = /Sifruno|this server|server's load|service log|different versions/;

test("a failed server: the admin's step names the server, and a customer's own step does not", async () => {
  // HTTP 503 without the server's words: the internal name is technical only.
  await withFetch(async () => json({}, 503), async () => {
    await assert.rejects(api.getCron(accountId), (error) => {
      assert.equal(error.message, "The cron jobs could not be loaded.");
      assert.equal(error.why, "A part of the server that this needs is not available right now.");
      assert.doesNotMatch(error.why, /account service|[Pp]anel helper/);
      assert.match(error.technical, /returned HTTP 503; .*account service/);
      assert.equal(error.next, "Try again in a minute. If it keeps failing, check the Sifruno services on this server.");
      assert.equal(error.customerNext, "Try again in a minute.");
      return true;
    });
  });
  await withFetch(async () => json({ detail: "The website is busy." }, 500), async () => {
    await assert.rejects(api.getLog(accountId, "error"), (error) => error.why === "The website is busy." && /check the Sifruno service log\.$/.test(error.next) && error.customerNext === "Try again.");
  });
  // A change: reload first, for both; the customer is then told who to ask.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({}, 503), async () => {
    await assert.rejects(api.saveCron(accountId, 7, []), (error) => /^Reload the page to see the cron jobs/.test(error.next) && error.customerNext === error.next);
  });
  // No answer at all.
  await withFetch(async () => { throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.getUsage(accountId), (error) => error.status === 0 && /Check that Sifruno is running/.test(error.next) && error.customerNext === "Check that this computer is online, then try again.");
  });
  // An answer the panel cannot read.
  await withFetch(async () => json({ nothing: true }), async () => {
    await assert.rejects(api.getUsage(accountId), (error) => /different versions/.test(error.next) && error.customerNext === "Reload the page.");
  });
});

test("a customer's own step never names the server, and a step for the person's own mistake suits both", async () => {
  for (const status of [500, 502, 503, 504]) {
    await withFetch(async () => json({}, status), async () => {
      await assert.rejects(api.getCron(accountId), (error) => {
        assert.equal(typeof error.customerNext, "string", `HTTP ${status}`);
        assert.doesNotMatch(error.customerNext, adminSteps, `HTTP ${status}`);
        return true;
      });
    });
  }
  for (const status of [401, 403, 404, 409, 422]) {
    await withFetch(async () => json({}, status), async () => {
      await assert.rejects(api.getCron(accountId), (error) => {
        assert.equal(error.customerNext, undefined, `HTTP ${status}: one step for both readers`);
        assert.doesNotMatch(error.next, adminSteps, `HTTP ${status}`);
        return true;
      });
    });
  }
});

test("traffic stands beside what the plan names for a month", () => {
  const gib = 1024 ** 3, usage = (bytes, complete = true) => ({ disk_used_bytes: 1, disk_limit_bytes: 0, traffic_month: "2026-11", traffic_bytes: bytes, traffic_complete: complete });
  const plain = (use) => ({ ...use, words: use.words.replace(/\u00a0/g, " ") });
  assert.deepEqual(plain(api.trafficUse(usage(3 * gib, false))), { words: "3 GB in November 2026 so far", limit: 0, near: false, over: false });
  assert.deepEqual(plain(api.trafficUse(usage(3 * gib), 50)), { words: "3 GB of 50 GB in November 2026", limit: 50 * gib, near: false, over: false });
  assert.deepEqual([40 * gib - 1, 40 * gib, 50 * gib - 1, 50 * gib].map((n) => { const u = api.trafficUse(usage(n), 50); return [u.near, u.over]; }), [[false, false], [true, false], [true, false], [true, true]]);
});

test("a job's last run is read strictly and said in words", () => {
  const at = "2026-11-24T10:05:00+04:00", end = "2026-11-24T10:05:09+04:00";
  const withRun = (change) => cron({ recorded: true, jobs: [{ ...cron().jobs[0], ...change }] });
  const failed = { result: "failed", started: at, ended: end, exit_code: 127, output: "sh: wp: not found <b>" };
  for (const change of [{}, { running_since: at }, { last_run: failed }, { running_since: at, last_run: { result: "worked", started: at, ended: end, exit_code: 0 } }, { last_run: { result: "stopped", started: at, exit_code: 0 } }]) {
    assert.deepEqual(api.parseWebsiteCron(withRun(change)), withRun(change), JSON.stringify(change));
  }
  assert.equal(api.parseWebsiteCron(cron({ recorded: false })).recorded, false);
  for (const change of [{ running_since: "" }, { running_since: "now" }, { last_run: null }, { last_run: { ...failed, result: "ok" } }, { last_run: { ...failed, exit_code: 256 } }, { last_run: { ...failed, started: "" } }, { last_run: { ...failed, output: ["x"] } }]) {
    assert.equal(api.parseWebsiteCron(withRun(change)), undefined, JSON.stringify(change));
  }
  assert.equal(api.parseWebsiteCron(cron({ recorded: "no" })), undefined);
  // While no record is kept, an old run is not called the last one.
  assert.deepEqual(api.parseWebsiteCron({ ...withRun({ last_run: failed, running_since: at }), recorded: false }), cron({ recorded: false }));

  // Why, and what to do: saving again helps, or the server's file is at fault.
  assert.equal(api.cronNotKept(cron({ recorded: true })), undefined);
  assert.equal(api.cronNotKept(cron({ recorded: false, jobs: [] })), undefined);
  assert.match(api.cronNotKept(cron({ recorded: false })).next, /^Save them again/);
  const fault = api.parseWebsiteCron(cron({ recorded: false, record_fault: true }));
  assert.equal(fault.record_fault, true);
  assert.match(api.cronNotKept(fault).why, /could not write the file/);
  assert.doesNotMatch(api.cronNotKept(fault).next, /[Ss]ave them again/);
  assert.equal(api.parseWebsiteCron(cron({ record_fault: "yes" })), undefined);

  const words = (change) => api.cronRunWords({ ...cron().jobs[0], ...change }, "en-GB").map((w) => [w.tone, w.text, w.when]);
  const when = "24 Nov 2026, 10:05";
  assert.deepEqual(words({}), [["neutral", "Not known yet", undefined]]);
  assert.deepEqual(words({ last_run: { result: "worked", started: at, ended: end, exit_code: 0 } }), [["success", "Worked", when]]);
  // A run that goes on does not hide that the one before it failed.
  assert.deepEqual(words({ running_since: at, last_run: failed }), [["info", "Running since", when], ["danger", "Failed with exit code 127", when]]);
  assert.deepEqual(words({ last_run: { result: "stopped", started: at, exit_code: 0 } }), [["danger", "Stopped before it finished", when]]);
  assert.match(api.cronRunWords({ ...cron().jobs[0], last_run: failed })[0].next, /whole path/);
  assert.equal(api.cronRunWords({ ...cron().jobs[0], last_run: { ...failed, exit_code: 1 } })[0].next, undefined);
});

test("Run now names the saved job, never its command, with a new value for each press", async () => {
  const id = "0123456789abcdef";
  const listed = cron({ recorded: true });
  listed.jobs[0].id = id;
  const sent = [];
  await withFetch(async (url, options) => {
    if (url === "/api/v1/session") return json(session);
    sent.push([url, options.method, options.headers["X-CSRF-Token"], JSON.parse(options.body)]);
    return json(listed);
  }, async () => {
    assert.equal((await api.runCron(accountId, 7, id)).jobs[0].id, id);
    await api.runCron(accountId, 7, id);
  });
  const [url, method, csrf, body] = sent[0];
  assert.deepEqual([url, method, csrf], [`/api/v1/websites/sites/${accountId}/cron/run`, "POST", session.csrf_token]);
  assert.deepEqual(Object.keys(body).sort(), ["expected_revision", "job", "request"]);
  assert.equal(body.job, id);
  assert.match(body.request, /^[a-f0-9]{32}$/);
  assert.notEqual(body.request, sent[1][3].request);
  // The server's own words say why nothing started.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ detail: "This job is running already." }, 409), async () => {
    await assert.rejects(api.runCron(accountId, 7, id), (e) => e.message === "The job was not started." && e.why === "This job is running already." && /Reload/.test(e.next));
  });
  assert.equal(api.parseWebsiteCron({ ...listed, jobs: [{ ...listed.jobs[0], id: "rm -rf" }] }), undefined);
});

test("a run that ended says how long it took", () => {
  const took = (ended, result = "worked") => api.cronRunWords({ ...cron().jobs[0], last_run: { result, started: "2026-11-24T10:05:00+04:00", ...(ended ? { ended } : {}), exit_code: result === "failed" ? 1 : 0 } }, "en-GB")[0].took;
  assert.equal(took("2026-11-24T10:05:00+04:00"), "Took less than 1\u00a0s");
  assert.equal(took("2026-11-24T10:06:30+04:00", "failed"), "Took 1\u00a0min 30\u00a0s");
  assert.equal(took(undefined, "stopped"), undefined);
});
