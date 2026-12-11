// Moving several hosting accounts as one list: the filter, the ticks, the combined review, each account's line, Stop, the report, and what the browser keeps; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const q = await import(moduleURL(readFileSync(new URL("./move-queue.ts", import.meta.url), "utf8")));

const php = (change = {}) => ({ php: "8.1", php_exact: true, php_installed: true, php_nearest: "8.1", ...change });
const account = (user, change = {}) => ({ user, domain: `${user}.example.com`, disk_used_mib: 10, disk_limit_mib: 0, suspended: false, problem: "", php_source: "ea-php81", php_plan: php(), ...change });
const step = (name, state) => ({ name, title: `Step ${name}`, state, message: "", technical: "", started_at: "", finished_at: "" });
const job = (id, state, change = {}) => ({
  id, kind: "migration", domain: "a.example.com", username: "alpha", state, error: null, result: null, created_at: "2026-12-01T10:05:00Z", updated_at: "2026-12-01T10:06:00Z",
  steps: state === "running" ? [step("source", "done"), step("files", "running"), step("key", "pending")] : [step("source", "done"), step("files", state === "failed" ? "failed" : "done"), step("key", "done")],
  migration: { source: "e".repeat(32), source_host: "old.example.com", source_user: "alpha", notes: [], gate: "closed" }, ...change,
});
const queue = (items, change = {}) => ({ host: "old.example.com", address: "old.example.com:2087", ssh_port: "2222", started: "2026-12-01T10:00:00Z", stopping: false, items, ...change });

test("the filter matches the name or the domain, in any case, as plain text", () => {
  const list = [account("alpha"), account("beta", { domain: "Shop.Example.NET" }), account("gamma")];
  assert.deepEqual(q.filterAccounts(list, "").map((a) => a.user), ["alpha", "beta", "gamma"]);
  assert.deepEqual(q.filterAccounts(list, "  SHOP ").map((a) => a.user), ["beta"]);
  assert.deepEqual(q.filterAccounts(list, "amm").map((a) => a.user), ["gamma"]);
  // Characters a regular expression would read are only text here.
  assert.deepEqual(q.filterAccounts(list, ".*").map((a) => a.user), []);
  // A long hostile value against a long name finishes at once.
  const long = account("x".repeat(30), { domain: `${"a".repeat(240)}.com` });
  const t = performance.now();
  assert.equal(q.matchesAccount(long, "*".repeat(5) + "a".repeat(5000)), false);
  assert.ok(performance.now() - t < 200, "one pass, no backtracking (a time limit: depends on the machine's load)");
});

test("select all shown ticks only what the filter shows, and unticks it again", () => {
  const list = ["a1x", "b2x", "c3y", "d4y"].map((u) => account(u));
  const shown = q.filterAccounts(list, "y");
  const ticked = q.toggleShown(list, ["a1x"], shown);
  assert.deepEqual(ticked, ["a1x", "c3y", "d4y"]);
  assert.equal(q.shownState(ticked, shown), "all");
  assert.deepEqual(q.toggleShown(list, ticked, shown), ["a1x"]);
  assert.equal(q.shownState(["c3y"], shown), "some");
  assert.equal(q.shownState([], shown), "none");
  assert.equal(q.listCount(200, 200, 0), "200 hosting accounts");
  assert.equal(q.listCount(200, 12, 5), "12 of 200 hosting accounts shown, 5 selected");
  assert.equal(q.listCount(1, 1, 1), "1 hosting account, 1 selected");
  assert.equal(q.selectionProblem(0), "Tick at least one hosting account.");
  assert.equal(q.selectionProblem(50), undefined);
  assert.match(q.selectionProblem(51), /at most 50/);
});

test("the review groups the selection: cannot be moved with the reason, needs a choice, ready", () => {
  const list = [
    account("alpha"),
    account("beta", { problem: "The account is suspended on the old server. Unsuspend it there first." }),
    account("gamma", { php_plan: php({ php: "7.4", php_installed: false, php_nearest: "8.1" }) }),
    account("delta"),
  ];
  const r = q.reviewSelection(list, ["delta", "beta", "gamma", "alpha", "gone"]);
  assert.deepEqual(r.ready.map((a) => a.user), ["alpha", "delta"]);
  assert.deepEqual(r.choose.map((a) => a.user), ["gamma"]);
  assert.deepEqual(r.cannot, [
    { user: "beta", domain: "beta.example.com", why: "The account is suspended on the old server. Unsuspend it there first." },
    { user: "gone", domain: "", why: "The old server no longer lists this hosting account." },
  ]);
  assert.equal(q.reviewTitle(r), "Move 3 websites from the old server");
  assert.equal(q.reviewTitle({ cannot: r.cannot, choose: [], ready: [] }), "None of the selected accounts can be moved");
  // Not carried: email and DNS first, a nearest PHP named per website, and what is read later.
  const lines = q.notCarriedBefore(r.choose, { gamma: "nearest" });
  assert.match(lines[0], /^Email and DNS stay on the old server/);
  assert.equal(lines[1], "gamma.example.com runs PHP 8.1 here instead of PHP 7.4, and may not work the same.");
  assert.match(lines.at(-1), /report lists it/);
  assert.equal(q.notCarriedBefore(r.choose, {}).length, 2, "install is the default and changes nothing");
});

test("a start sends a PHP choice only when the version is missing", () => {
  assert.equal(q.startChoice(undefined, "nearest"), undefined);
  assert.equal(q.startChoice(php(), "nearest"), undefined);
  assert.equal(q.startChoice(php({ php_installed: false }), undefined), "install");
  assert.equal(q.startChoice(php({ php_installed: false }), "nearest"), "nearest");
  assert.equal(q.startChoice(php({ php_installed: false, php_nearest: "" }), "nearest"), "install");
});

test("each account's line follows its job; a list runs one at a time and Stop starts no more", () => {
  const jobs = { ["1".repeat(32)]: job("1".repeat(32), "succeeded"), ["2".repeat(32)]: job("2".repeat(32), "running") };
  const list = queue([
    { user: "alpha", domain: "alpha.example.com", state: "waiting", job: "1".repeat(32) },
    { user: "beta", domain: "beta.example.com", state: "waiting", job: "2".repeat(32) },
    { user: "gamma", domain: "gamma.example.com", state: "waiting" },
    { user: "delta", domain: "delta.example.com", state: "skipped", why: "The account is suspended on the old server." },
  ]);
  assert.deepEqual(q.queueLine(list.items[0], jobs["1".repeat(32)]), { state: "copied", label: "Copied", detail: "Ready for its last steps.", tone: "success" });
  assert.deepEqual(q.queueLine(list.items[1], jobs["2".repeat(32)]), { state: "copying", label: "Copying", detail: "Step 2 of 3: Step files", tone: "info" });
  assert.equal(q.queueLine(list.items[2], undefined, true).label, "Next");
  assert.equal(q.queueLine(list.items[3], undefined).detail, "The account is suspended on the old server.");
  assert.equal(q.runningIndex(list, jobs), 1);
  assert.equal(q.nextIndex(list), 2);
  assert.equal(q.queueOver(list, jobs), false);
  const stopped = q.stopQueue(list);
  assert.equal(stopped.items[2].state, "stopped");
  assert.equal(stopped.items[1].state, "waiting", "the running one goes on");
  assert.equal(q.nextIndex(stopped), -1);
  assert.equal(q.queueOver(stopped, jobs), false, "the running one finishes first");
  const finished = { ...jobs, ["2".repeat(32)]: job("2".repeat(32), "failed", { error: { step: "files", what: "The website was not moved.", why: "The copy of the files stopped.", next: "", technical: "" } }) };
  assert.equal(q.queueOver(stopped, finished), true);
  assert.deepEqual(q.queueLine(stopped.items[1], finished["2".repeat(32)]).detail, "The copy of the files stopped.");
  assert.equal(q.queueLine(list.items[0], "missing").state, "unknown");
  assert.equal(q.queueLine({ user: "x", domain: "", state: "refused", why: "Another website is being created right now." }, undefined).state, "failed");
});

test("the report is green only when every website was copied, and names what was left", () => {
  const ok = { ["1".repeat(32)]: job("1".repeat(32), "succeeded", { migration: { source: "e".repeat(32), source_host: "old.example.com", source_user: "alpha", notes: ["A scheduled-job line was not copied."], gate: "closed" } }) };
  const one = queue([{ user: "alpha", domain: "alpha.example.com", state: "waiting", job: "1".repeat(32) }]);
  assert.deepEqual(q.queueSummary(one, ok), { tone: "success", title: "The website was copied.", left: "" });
  const mixed = queue([...one.items, { user: "beta", domain: "beta.example.com", state: "stopped" }, { user: "gamma", domain: "", state: "skipped", why: "gone" }]);
  assert.deepEqual(q.queueSummary(mixed, ok), { tone: "warning", title: "1 of 3 websites copied.", left: "1 left out, 1 not started." });
  assert.deepEqual(q.reportNotCarried(mixed, ok), [{ user: "alpha", domain: "a.example.com", notes: ["A scheduled-job line was not copied."] }]);
});

test("a new connection re-checks the account, and only the same SSH key is confirmed again", () => {
  const item = { user: "gamma", domain: "gamma.example.com", state: "waiting", php: "nearest" };
  assert.deepEqual(q.checkBeforeStart(item, []), { skip: "The old server no longer lists this hosting account." });
  assert.deepEqual(q.checkBeforeStart(item, [account("gamma", { problem: "suspended" })]), { skip: "suspended" });
  assert.deepEqual(q.checkBeforeStart(item, [account("gamma", { php_plan: php({ php: "7.4", php_installed: false }) })]), { php: "nearest" });
  assert.deepEqual(q.checkBeforeStart(item, [account("gamma")]), { php: undefined }, "installed meanwhile: nothing to choose");
  assert.equal(q.sameHostKey("SHA256:abc", "SHA256:abc"), true);
  assert.equal(q.sameHostKey("SHA256:abc", "SHA256:abd"), false);
  assert.equal(q.sameHostKey("", undefined), false);
});

test("the browser keeps names, domains, choices and job ids only, and reads back only that", () => {
  const list = queue([
    { user: "alpha", domain: "alpha.example.com", state: "waiting", job: "1".repeat(32), php: "install" },
    { user: "beta", domain: "beta.example.com", state: "waiting" },
  ]);
  const withSecret = { ...list, token: "A".repeat(32), password: "x", tls_fingerprint: "AB:".repeat(31) + "AB", items: list.items.map((i) => ({ ...i, token: "A".repeat(32) })) };
  const raw = q.storeQueue(withSecret);
  assert.doesNotMatch(raw, /token|password|fingerprint|AAAAAAAA/);
  assert.deepEqual(q.readQueue(raw), list);
  for (const bad of [null, "", "{", "[]", JSON.stringify({ ...JSON.parse(raw), items: [] }), JSON.stringify({ ...JSON.parse(raw), address: "a b" }), JSON.stringify({ ...JSON.parse(raw), ssh_port: "22; x" }),
    JSON.stringify({ ...JSON.parse(raw), items: [{ user: "Alpha", domain: "", state: "waiting" }] }),
    JSON.stringify({ ...JSON.parse(raw), items: [{ user: "alpha", domain: "", state: "copying" }] }),
    JSON.stringify({ ...JSON.parse(raw), items: [{ user: "alpha", domain: "", state: "waiting", job: "../x" }] })]) {
    assert.equal(q.readQueue(bad), undefined, String(bad).slice(0, 60));
  }
});

test("after a reload, a move started but not noted is found in the server's list; the note says what only the browser knew", () => {
  const list = queue([
    { user: "alpha", domain: "alpha.example.com", state: "waiting", job: "1".repeat(32) },
    { user: "beta", domain: "beta.example.com", state: "waiting" },
    { user: "gamma", domain: "gamma.example.com", state: "waiting" },
  ]);
  const server = [
    job("3".repeat(32), "running", { migration: { source: "f".repeat(32), source_host: "old.example.com", source_user: "beta", notes: [], gate: "closed" } }),
    job("4".repeat(32), "succeeded", { created_at: "2026-11-30T10:00:00Z", migration: { source: "f".repeat(32), source_host: "old.example.com", source_user: "gamma", notes: [], gate: "closed" } }),
    job("5".repeat(32), "succeeded", { migration: { source: "f".repeat(32), source_host: "other.example.com", source_user: "gamma", notes: [], gate: "closed" } }),
  ];
  const adopted = q.adoptJobs(list, server);
  assert.equal(adopted.items[1].job, "3".repeat(32));
  assert.equal(adopted.items[2].job, undefined, "older, or from another server: not this list's");
  assert.equal(q.adoptJobs(adopted, server), adopted);
  assert.equal(q.resumeNote(adopted), "2 moves read back from the server. The account still waiting was kept by this browser only, with its PHP choice; the server does not know it yet. Sign in to WHM again to go on.");
  assert.equal(q.resumeNote(queue([{ user: "beta", domain: "", state: "waiting" }, { user: "gamma", domain: "", state: "waiting" }])),
    "No move had started yet. The 2 accounts still waiting were kept by this browser only, with their PHP choice; the server does not know them yet. Sign in to WHM again to go on.");
});
