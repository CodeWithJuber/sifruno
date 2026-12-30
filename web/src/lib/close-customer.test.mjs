// Closing a customer (close-customer.ts): the websites and their defaults,
// the plan's order, the run that stops on a refusal or an outcome not
// known, Try again that never sends a done step again, and the report.
// Synthetic values only (example.com, "a".repeat(32)); no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const formatURL = moduleURL(read("./format.ts"));
const deleteURL = moduleURL(read("./delete-website.ts").replace('"./format"', JSON.stringify(formatURL)));
const ownersURL = moduleURL(read("./website-customers.ts"));
const resellersURL = moduleURL(read("./resellers.ts"));
const c = await import(moduleURL(read("./close-customer.ts").replace('"./delete-website"', JSON.stringify(deleteURL)).replace('"./website-customers"', JSON.stringify(ownersURL)).replace('"./resellers"', JSON.stringify(resellersURL))));
const d = await import(deleteURL);
const table = JSON.parse(read("./customer-routes.json"));

const id = (letter) => letter.repeat(32);
const site = (letter, domain, state = "active") => ({ account_id: id(letter), domain, state });
const sites = new Map([site("a", "alpha.example.com"), site("b", "bravo.example.com", "suspended"), site("c", "charlie.example.com"), site("s", "shared.example.com")].map((s) => [s.account_id, s]));
const siteOf = (key) => sites.get(key);
const logins = [
  { username: "alice", websites: [id("c"), id("a"), id("b"), id("s"), id("z")] },
  { username: "bob", websites: [id("s")] },
  { username: "carol", websites: [id("s")] },
  { username: "empty", websites: [] },
];

// ---- Who and what ---------------------------------------------------------------

test("an admin's own session with the remove-login and list routes; never a customer or a view-as", () => {
  const can = (routes) => (route) => routes.includes(route);
  const all = ["POST /api/v1/session/customers/{username}/delete", "GET /api/v1/session/customers"];
  assert.equal(c.canCloseCustomer({ restricted: false, can: can(all) }), true);
  assert.equal(c.canCloseCustomer({ restricted: true, can: can(all) }), false);
  assert.equal(c.canCloseCustomer({ restricted: false, can: can(all.slice(1)) }), false);
  // The server's customer table keeps every route the run uses to admins.
  for (const route of [c.removeLoginRoute, c.deleteRoute, c.startBackupRoute]) assert.equal(table[route], "adminOnly", route);
});

test("rows: the customer's websites in domain order, the shared one with its other logins, a missing one counted", () => {
  const { rows, missing } = c.rowsFor("alice", logins, siteOf);
  assert.deepEqual(rows.map((r) => r.domain), ["alpha.example.com", "bravo.example.com", "charlie.example.com", "shared.example.com"]);
  assert.deepEqual(rows.find((r) => r.domain === "shared.example.com").others, ["bob", "carol"]);
  assert.deepEqual(rows.find((r) => r.domain === "alpha.example.com").others, []);
  assert.equal(missing, 1);
  assert.deepEqual(c.rowsFor("empty", logins, siteOf), { rows: [], missing: 0 });
  assert.deepEqual(c.rowsFor("nobody", logins, siteOf), { rows: [], missing: 0 });
});

test("every website starts as keep, the shared one too, and the shared one says why", () => {
  const { rows } = c.rowsFor("alice", logins, siteOf);
  assert.deepEqual([...c.defaultChoices(rows).values()], ["keep", "keep", "keep", "keep"]);
  assert.equal(c.sharedNote(["bob", "carol"]), "Also opened by bob and carol. Deleting it takes it from each of them too, so it is kept unless you choose Delete.");
  assert.equal(c.sharedNote(["bob"]), "Also opened by bob. Deleting it takes it from them too, so it is kept unless you choose Delete.");
  assert.equal(c.sharedNote([]), "");
});

test("what a deleted website leaves is deleteLists' own words, with the logins that stay after the close", () => {
  const { rows } = c.rowsFor("alice", logins, siteOf);
  const shared = rows.find((r) => r.domain === "shared.example.com");
  const own = rows.find((r) => r.domain === "alpha.example.com");
  const lists = (row) => d.deleteLists({ ...row, account_id: row.id, username: "acct", aliases: [], redirect_count: 0 }, { logins: c.loginsAfter(row), backups: true, snapshots: 2 });
  assert.ok(lists(shared).stays.includes("The customer logins bob and carol, without this website"));
  // The login being closed is not named as staying.
  assert.ok(!lists(own).stays.some((line) => line.includes("customer login")));
});

// ---- The plan ---------------------------------------------------------------------

const rowsAll = c.rowsFor("alice", logins, siteOf).rows;
const choose = (map) => new Map(rowsAll.map((r) => [r.id, map[r.domain.split(".")[0]] ?? "keep"]));

test("plan: backups first, then deletes in list order, the login last", () => {
  const steps = c.planClose("alice", rowsAll, choose({ alpha: "delete", charlie: "delete", bravo: "keep" }), new Set([id("c"), id("a"), id("b")]));
  assert.deepEqual(steps.map(c.stepLabel), [
    "Back up alpha.example.com", "Back up charlie.example.com",
    "Delete alpha.example.com", "Delete charlie.example.com",
    "Remove the login alice",
  ]);
});

test("plan: a website kept is never backed up or deleted; all kept or no websites is the login alone", () => {
  assert.deepEqual(c.planClose("alice", rowsAll, choose({}), new Set([id("a")])), [{ kind: "login", username: "alice" }]);
  assert.deepEqual(c.planClose("empty", [], new Map(), new Set()), [{ kind: "login", username: "empty" }]);
  const shared = c.planClose("alice", rowsAll, choose({ shared: "delete" }), new Set());
  assert.deepEqual(shared.map(c.stepLabel), ["Delete shared.example.com", "Remove the login alice"]);
});

test("words of the question", () => {
  assert.equal(c.confirmLabel(0), "Remove login");
  assert.equal(c.confirmLabel(1), "Delete 1 website and remove login");
  assert.equal(c.confirmLabel(3), "Delete 3 websites and remove login");
  assert.equal(c.confirmProblem("", "alice"), "Type alice to confirm.");
  assert.equal(c.confirmProblem("alic", "alice"), "That is not alice. Type the sign-in name exactly as it is shown.");
  assert.equal(c.confirmProblem("alice", "alice"), "");
  assert.equal(c.orderLine(0, 0), "Every website stays as it is.");
  assert.match(c.orderLine(2, 3), /^In this order: the backups you asked for, then each website, one at a time, then the login last\. If a step fails/);
  assert.match(c.orderLine(0, 1), /^In this order: the website, then the login last\./);
  assert.equal(c.domainsLine(0), "");
  assert.equal(c.domainsLine(1), "");
  assert.match(c.domainsLine(2), /One confirmation deletes all of them/);
  assert.equal(c.keptWho({ others: [] }, "alice", true), "No customer login can open it now.");
  assert.equal(c.keptWho({ others: ["bob"] }, "alice", true), "bob can still open it.");
  assert.equal(c.keptWho({ others: [] }, "alice", false), "alice can still open it.");
  // Only the state the page shows; nothing about whether visitors reach it.
  assert.equal(c.keptState("Suspended"), "Stays as it is: Suspended.");
  assert.equal(c.keptState("Live"), "Stays as it is: Live.");
});

// ---- Telling the answers apart -----------------------------------------------------

test("status 0: a POST that was sent is not known; a failure before it sent nothing", () => {
  assert.equal(c.outcomeKind("delete", { status: 0, why: "", technical: `POST /api/v1/websites/sites/${id("a")}/delete: no answer within 690 s; expected revision 3` }), "unknown");
  assert.equal(c.outcomeKind("delete", { status: 0, why: "", technical: `POST /api/v1/websites/sites/${id("a")}/delete: network error; expected revision 3` }), "unknown");
  assert.equal(c.outcomeKind("login", { status: 0, why: "", technical: "POST /api/v1/session/customers/alice/delete: response did not match the customer logins contract" }), "unknown");
  assert.equal(c.outcomeKind("backup", { status: 0, why: "", technical: `POST /api/v1/websites/sites/${id("a")}/backups: network error` }), "unknown");
  assert.equal(c.outcomeKind("delete", { status: 0, why: "", technical: "GET /api/v1/session: network error" }), "refused");
  assert.equal(c.outcomeKind("delete", { status: 0, why: "", technical: "account id is not 32 lowercase hex characters; nothing was sent" }), "refused");
});

test("5xx: 500, 502 and 504 are not known; a delete's 503 is told by the server's own words", () => {
  for (const status of [500, 502, 504]) assert.equal(c.outcomeKind("delete", { status, why: "", technical: "" }), "unknown");
  const delete503 = (why) => c.outcomeKind("delete", { status: 503, why, technical: "" });
  assert.equal(delete503("The account service did not answer. Nothing was removed."), "refused");
  assert.equal(delete503("The account still had running processes after 3 attempts, so nothing was removed. Suspend the site first (that stops its processes and keeps the site off), then delete it again."), "refused");
  assert.equal(delete503("The database server did not remove the database acct_wp. Removed before that: the hosting account acct with its files and its site on the web server. Still on the server: the database acct_wp. The hosting account is gone, so Websites lists this website as partly deleted. Delete it again to remove the rest."), "partly");
  assert.equal(delete503("The account service did not answer, so the panel cannot tell whether the hosting account was deleted. Nothing was removed before that. May still be on the server: the hosting account acct with its files and its site on the web server."), "unknown");
  assert.equal(delete503("The panel could not delete the website. Reload the page to see what is left of it."), "unknown");
  assert.equal(delete503("The account service or the website setup service is not available right now."), "unknown");
  assert.equal(c.outcomeKind("login", { status: 503, why: "The change could not be saved on the server, so nothing changed. Check the panel's disk, then try again.", technical: "" }), "refused");
  assert.equal(c.outcomeKind("login", { status: 503, why: "The server could not save or read the logins right now.", technical: "" }), "unknown");
  assert.equal(c.outcomeKind("backup", { status: 503, why: "Backups are not set up on this server.", technical: "" }), "refused");
});

test("4xx are the server's no", () => {
  for (const status of [400, 401, 403, 404, 409, 413, 415, 422, 429]) {
    for (const kind of ["backup", "delete", "login"]) assert.equal(c.outcomeKind(kind, { status, why: "", technical: "" }), "refused", `${kind} ${status}`);
  }
});

test("problemOf reads any of the panel's API errors", () => {
  class ApiError extends Error { constructor() { super("The website was not deleted."); this.status = 409; this.why = "This website changed after the page loaded it. Nothing was removed."; this.next = "Reload."; this.technical = "POST … returned HTTP 409"; } }
  assert.deepEqual(c.problemOf(new ApiError(), "x"), { what: "The website was not deleted.", why: "This website changed after the page loaded it. Nothing was removed.", next: "Reload.", technical: "POST … returned HTTP 409", status: 409 });
  assert.equal(c.problemOf("odd", "What.").what, "What.");
});

// ---- The run --------------------------------------------------------------------

const job = { kind: "backup", started_at: "2026-12-11T10:00:00Z", actor: "admin" };
const backups = (change = {}) => ({ configured: true, ready: true, running: null, last_backup: null, snapshots: [], snapshots_error: "", ...change });
const apiError = (status, why, technical = "") => Object.assign(new Error("failed"), { status, why, next: "", technical });

// A fake server: answers by id, records every request in order.
function fake({ deleteAnswers = {}, loginAnswer, backupStart = {}, backupEnds = {}, running = {}, readFails = {} } = {}) {
  const sent = [];
  let stop = false;
  const state = { running: { ...running }, started: {}, reads: {} };
  const deps = {
    sent, stopNow: () => { stop = true; },
    startBackup: async (key) => {
      sent.push(`backup ${key}`);
      if (backupStart[key]) throw backupStart[key];
      state.started[key] = 2; // two reads running, then the result
      state.running[key] = job;
      return job;
    },
    readBackups: async (key) => {
      sent.push(`read ${key}`);
      state.reads[key] = (state.reads[key] ?? 0) + 1;
      if (readFails[key] && state.reads[key] <= readFails[key]) throw apiError(503, "The account service did not answer.");
      if (state.started[key] !== undefined) {
        if (state.started[key] > 0) { state.started[key] -= 1; return backups({ running: job }); }
        delete state.running[key];
        const status = backupEnds[key] ?? "succeeded";
        return backups({ last_backup: { kind: "backup", status, started_at: job.started_at, finished_at: "2026-12-11T10:01:00Z", message: status === "failed" ? "The storage server did not accept the connection, so nothing was backed up." : "Backed up.", ...(status === "failed" ? { step: "connect" } : {}) } });
      }
      if (state.running[key]) { const r = state.running[key]; if (r.left-- <= 0) { delete state.running[key]; return backups(); } return backups({ running: r.job }); }
      return backups();
    },
    deleteSite: async (key) => {
      sent.push(`delete ${key}`);
      const answer = deleteAnswers[key];
      if (answer) { const next = Array.isArray(answer) ? answer.shift() : answer; if (next) throw next; }
      return { detail: `Removed: the hosting account of ${key}.` };
    },
    removeLogin: async () => { sent.push("login"); if (loginAnswer) { const a = Array.isArray(loginAnswer) ? loginAnswer.shift() : loginAnswer; if (a) throw a; } },
    sleep: async () => {},
    stopped: () => stop,
    now: () => new Date("2026-12-11T09:59:00Z"),
    pollMs: 5000,
  };
  return deps;
}

const steps = (map, backUp = []) => c.planClose("alice", rowsAll, choose(map), new Set(backUp));

test("run: backups, deletes, then the login, each sent once, in order", async () => {
  const deps = fake();
  const plan = steps({ alpha: "delete", charlie: "delete" }, [id("a"), id("c")]);
  const end = await c.runClose(plan, [], deps);
  assert.equal(end.at, undefined);
  assert.deepEqual(end.outcomes.map((o) => o.result), ["done", "done", "done", "done", "done"]);
  const sentOnly = deps.sent.filter((s) => !s.startsWith("read"));
  assert.deepEqual(sentOnly, [`backup ${id("a")}`, `backup ${id("c")}`, `delete ${id("a")}`, `delete ${id("c")}`, "login"]);
  // Every backup has ended (its result read) before the first delete is sent.
  const firstDelete = deps.sent.indexOf(`delete ${id("a")}`);
  assert.ok(deps.sent.slice(0, firstDelete).filter((s) => s === `read ${id("c")}`).length >= 3, deps.sent.join(", "));
  const report = c.reportOf("alice", plan, end, 2);
  assert.equal(report.title, "Closed alice");
  assert.equal(report.summary, "Deleted 2 websites and kept 2 websites, and removed alice's login.");
  assert.deepEqual(report.deleted.map((x) => x.domain), ["alpha.example.com", "charlie.example.com"]);
});

test("run: zero websites, or all kept, removes the login alone", async () => {
  const deps = fake();
  const end = await c.runClose([{ kind: "login", username: "empty" }], [], deps);
  assert.deepEqual(deps.sent, ["login"]);
  assert.equal(c.reportOf("empty", [{ kind: "login", username: "empty" }], end, 0).summary, "Removed empty's login.");
  const all = fake();
  const kept = await c.runClose(steps({}), [], all);
  assert.deepEqual(all.sent, ["login"]);
  assert.equal(c.reportOf("alice", steps({}), kept, 4).summary, "Kept 4 websites, and removed alice's login.");
});

test("run: a delete refused stops there; the login is never sent", async () => {
  const deps = fake({ deleteAnswers: { [id("a")]: apiError(409, "This website changed after the page loaded it. Nothing was removed.") } });
  const plan = steps({ alpha: "delete", charlie: "delete" });
  const end = await c.runClose(plan, [], deps);
  assert.equal(end.at, 0);
  assert.equal(end.outcomes[0].result, "refused");
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`]);
  assert.ok(!deps.sent.includes("login"));
  const report = c.reportOf("alice", plan, end, 2);
  assert.equal(report.finished, false);
  assert.equal(report.loginRemoved, false);
  assert.equal(report.summary, "A step was refused. No website was deleted. 2 websites still to delete. The login alice was not removed.");
});

test("run: a delete not known midway stops; Try again re-reads and never repeats a done step", async () => {
  const lost = apiError(0, "The panel lost its connection to the server before it answered.", `POST /api/v1/websites/sites/${id("c")}/delete: network error; expected revision 3`);
  const deps = fake({ deleteAnswers: { [id("c")]: [lost] } });
  const plan = steps({ alpha: "delete", charlie: "delete", bravo: "delete" });
  const first = await c.runClose(plan, [], deps);
  assert.equal(first.at, 2);
  assert.equal(first.outcomes[2].result, "unknown");
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`, `delete ${id("b")}`, `delete ${id("c")}`]);
  assert.equal(c.reportOf("alice", plan, first, 1).summary, "The panel could not tell whether the last step happened. Deleted 2 websites so far. 1 website still to delete. The login alice was not removed.");

  // The read shows charlie gone after all: its delete is done, not sent again.
  const gone = c.reconcile(plan, first.outcomes, { siteIds: new Set([id("s")]), usernames: new Set(["alice", "bob"]) });
  assert.deepEqual(gone.map((o) => o?.result), ["done", "done", "done", undefined]);
  assert.equal(gone[2].checked, true);
  const second = await c.runClose(plan, gone, deps);
  assert.equal(second.at, undefined);
  const sends = deps.sent.filter((s) => !s.startsWith("read"));
  assert.deepEqual(sends, [`delete ${id("a")}`, `delete ${id("b")}`, `delete ${id("c")}`, "login"]);
  for (const s of new Set(sends)) assert.equal(sends.filter((x) => x === s).length, 1, s);
});

test("Try again after a lost delete that did not happen: sent again once, the done ones not", async () => {
  const lost = apiError(504, "The server answered with an error (HTTP 504).");
  const deps = fake({ deleteAnswers: { [id("c")]: [lost] } });
  const plan = steps({ alpha: "delete", charlie: "delete" });
  const first = await c.runClose(plan, [], deps);
  const still = c.reconcile(plan, first.outcomes, { siteIds: new Set([id("c"), id("b"), id("s")]), usernames: new Set(["alice"]) });
  // The lost answer is kept, so a 404 on the resend can be read as done.
  assert.deepEqual(still.map((o) => o?.result), ["done", "unknown", undefined]);
  assert.equal(c.firstOpen(still, plan.length), 1);
  await c.runClose(plan, still, deps);
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`, `delete ${id("c")}`, `delete ${id("c")}`, "login"]);
});

test("reconcile: a refused step is cleared; a website gone meanwhile is gone with its backup; a login gone after a lost answer is done", () => {
  const plan = steps({ alpha: "delete", charlie: "delete" }, [id("a")]);
  const refused = { result: "refused", problem: { what: "", why: "", next: "", technical: "", status: 409 } };
  const out = c.reconcile(plan, [{ result: "done" }, refused, undefined, undefined], { siteIds: new Set([id("a")]), usernames: new Set(["alice"]) });
  assert.deepEqual(out.map((o) => o?.result), ["done", undefined, "gone", undefined]);
  const login = [{ result: "done" }, { result: "done" }, { result: "done" }, { result: "unknown", problem: refused.problem }];
  assert.deepEqual(c.reconcile(plan, login, { siteIds: new Set(), usernames: new Set(["bob"]) })[3], { result: "done", checked: true });
  // A backup whose answer was lost keeps what is known of it.
  const lostBackup = { result: "unknown", problem: refused.problem, job };
  assert.equal(c.reconcile(plan, [lostBackup], { siteIds: new Set([id("a"), id("c")]), usernames: new Set(["alice"]) })[0], lostBackup);
});

test("run: a backup that fails stops before any delete; its words are the Delete dialog's", async () => {
  const deps = fake({ backupEnds: { [id("a")]: "failed" } });
  const plan = steps({ alpha: "delete" }, [id("a")]);
  const end = await c.runClose(plan, [], deps);
  assert.equal(end.at, 0);
  assert.equal(end.outcomes[0].result, "refused");
  assert.equal(end.outcomes[0].ran, true);
  assert.equal(end.outcomes[0].problem.what, "The backup failed.");
  assert.equal(c.reportOf("alice", plan, end, 3).summary, "A backup failed. No website was deleted. 1 website still to delete. The login alice was not removed.");
  assert.equal(end.outcomes[0].problem.why, "The storage server did not accept the connection, so nothing was backed up.");
  assert.ok(!deps.sent.some((s) => s.startsWith("delete") || s === "login"));
});

test("run: a backup that cannot start is refused with the server's words; nothing is deleted", async () => {
  const deps = fake({ backupStart: { [id("a")]: apiError(409, "Backup storage is not set up, so nothing was started. Set it up under Backups first.") } });
  const end = await c.runClose(steps({ alpha: "delete" }, [id("a")]), [], deps);
  assert.equal(end.outcomes[0].result, "refused");
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`backup ${id("a")}`]);
});

test("run: a lost backup start, then Try again takes the job's own result instead of starting another", async () => {
  const lost = apiError(0, "The panel could not reach its server.", `POST /api/v1/websites/sites/${id("a")}/backups: network error`);
  const deps = fake({ backupStart: { [id("a")]: lost } });
  const plan = steps({ alpha: "delete" }, [id("a")]);
  const first = await c.runClose(plan, [], deps);
  assert.equal(first.outcomes[0].result, "unknown");
  assert.equal(first.outcomes[0].at, "2026-12-11T09:59:00.000Z");
  // The job did start on the server and has ended.
  deps.readBackups = async () => backups({ last_backup: { kind: "backup", status: "succeeded", started_at: "2026-12-11T09:59:01Z", finished_at: "2026-12-11T10:01:00Z", message: "Backed up." } });
  deps.startBackup = async () => { throw new Error("must not start a second backup"); };
  const again = c.reconcile(plan, first.outcomes, { siteIds: new Set([id("a")]), usernames: new Set(["alice"]) });
  const second = await c.runClose(plan, again, deps);
  assert.equal(second.at, undefined);
  assert.deepEqual(second.outcomes[0], { result: "done", checked: true });
});

test("run: a backup whose checks keep failing is not known; the delete is not sent", async () => {
  const deps = fake({ readFails: { [id("a")]: 99 } });
  const end = await c.runClose(steps({ alpha: "delete" }, [id("a")]), [], deps);
  // The first read (waiting for a running job) fails: the server decides; then three checks fail.
  assert.equal(end.outcomes[0].result, "unknown");
  assert.equal(end.outcomes[0].job, job);
  assert.ok(!deps.sent.some((s) => s.startsWith("delete")));
});

test("run: a delete waits while a job runs for the website", async () => {
  const deps = fake({ running: { [id("a")]: { job: { kind: "restore", started_at: job.started_at, actor: "x" }, left: 2 } } });
  await c.runClose(steps({ alpha: "delete" }), [], deps);
  assert.deepEqual(deps.sent, [`read ${id("a")}`, `read ${id("a")}`, `read ${id("a")}`, `delete ${id("a")}`, "login"]);
});

test("run: Stop between steps sends no more; the login stays", async () => {
  const deps = fake();
  const plan = steps({ alpha: "delete", charlie: "delete" });
  deps.onOutcome = (index) => { if (index === 0) deps.stopNow(); };
  const end = await c.runClose(plan, [], deps);
  assert.equal(end.stopped, true);
  assert.equal(end.at, 1);
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`]);
  assert.match(c.reportOf("alice", plan, end, 2).summary, /^You pressed Stop\. Deleted 1 website so far\. 1 website still to delete\. The login alice was not removed\.$/);
});

test("run: the login refused at the end, after the deletes; Try again sends only the login", async () => {
  const refused = apiError(503, "The change could not be saved on the server, so nothing changed. Check the panel's disk, then try again.");
  const deps = fake({ loginAnswer: [refused] });
  const plan = steps({ alpha: "delete" });
  const first = await c.runClose(plan, [], deps);
  assert.equal(first.at, 1);
  assert.equal(first.outcomes[1].result, "refused");
  const again = c.reconcile(plan, first.outcomes, { siteIds: new Set([id("c")]), usernames: new Set(["alice"]) });
  const second = await c.runClose(plan, again, deps);
  assert.equal(second.at, undefined);
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`, "login", "login"]);
});

test("the words at a stop", () => {
  const step = { kind: "delete", id: id("a"), domain: "alpha.example.com" };
  const problem = { what: "", why: "", next: "Sign in again, then try again.", technical: "", status: 401 };
  assert.equal(c.stopNext({ result: "unknown", problem }, step), "Press Try again: the panel first reads the websites and logins again, to see whether “Delete alpha.example.com” happened, and does not send again a step that is done.");
  assert.equal(c.stopNext({ result: "refused", problem }, step), "Sign in again, then try again. Put right what the message says, then press Try again: it reads the websites and logins again and continues from “Delete alpha.example.com”. Nothing already done is sent again.");
  assert.equal(c.stopNext({ result: "refused", problem: { ...problem, status: 409 } }, step).startsWith("Put right"), true);
  assert.equal(c.outcomeWord(undefined, false), "Not sent");
  assert.equal(c.outcomeWord({ result: "done", checked: true }, true), "Done (seen when read again)");
  assert.equal(c.kindLine({ result: "refused", problem }), "Refused: the server said no, and why.");
  assert.equal(c.kindLine({ result: "unknown", problem }), "Not known: the panel cannot tell whether this step happened.");
  // A backup that ran and failed is not a refusal.
  assert.equal(c.kindLine({ result: "refused", ran: true, problem }), "Failed: the backup ran and did not succeed.");
  assert.equal(c.outcomeWord({ result: "refused", ran: true, problem }, false), "Failed");
  assert.equal(c.kindLine({ result: "partly", problem }), "Partly deleted: the server removed part of the website, then a later step failed.");
  assert.equal(c.kindLine({ result: "blocked", problem }), "Not sent: the panel could not check that it was safe to send.");
});

// ---- After the review: partial deletes, 404s, changes, unreadable backups --------

const removedBefore = "The database server did not remove the database acct_wp. Removed before that: the hosting account acct with its files and its site on the web server. Still on the server: the database acct_wp. The hosting account is gone, so Websites lists this website as partly deleted. Delete it again to remove the rest.";

test("a delete that removed part of the website is partly deleted, whatever its status; never 'no website was deleted'", async () => {
  for (const status of [409, 422, 503]) assert.equal(c.outcomeKind("delete", { status, why: removedBefore, technical: "" }), "partly", String(status));
  // "Nothing was removed before that" is not a partial removal.
  assert.equal(c.outcomeKind("delete", { status: 409, why: "The hosting account changed or was busy, so the account service did not delete it. Nothing was removed before that.", technical: "" }), "refused");
  // Something removed and the next step unsure is still partly.
  assert.equal(c.outcomeKind("delete", { status: 503, why: "X. Removed before that: the database acct_wp. May still be on the server: the hosting account.", technical: "" }), "partly");
  const deps = fake({ deleteAnswers: { [id("a")]: apiError(503, removedBefore) } });
  const plan = steps({ alpha: "delete", charlie: "delete" });
  const end = await c.runClose(plan, [], deps);
  assert.equal(end.at, 0);
  assert.equal(end.outcomes[0].result, "partly");
  // Never "was not deleted": part of it was.
  assert.equal(end.outcomes[0].problem.what, "alpha.example.com was only partly deleted.");
  assert.ok(!deps.sent.includes("login"));
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`]);
  const report = c.reportOf("alice", plan, end, 2);
  assert.deepEqual(report.partly.map((x) => x.domain), ["alpha.example.com"]);
  assert.deepEqual(report.notDeleted.map((x) => x.domain), ["charlie.example.com"]);
  assert.equal(report.loginRemoved, false);
  assert.equal(report.summary, "A website was only partly deleted. 1 website partly deleted. 1 website still to delete. The login alice was not removed.");
  assert.doesNotMatch(report.summary, /No website was deleted/);
  assert.equal(c.outcomeWord(end.outcomes[0], false), "Partly deleted");
  assert.match(c.stopNext(end.outcomes[0], plan[0]), /shows alpha\.example\.com as it is now/);
});

test("a 404 on a delete sent again after a lost answer is done once the list confirms it; on a first send it is gone; still listed, it is refused", async () => {
  const notFound = apiError(404, "That website was not found. It may have been removed already, or it was not made with New website. Nothing was removed.");
  const lost = apiError(0, "lost", `POST /api/v1/websites/sites/${id("a")}/delete: network error; expected revision 3`);
  const plan = steps({ alpha: "delete" });
  const deps = fake({ deleteAnswers: { [id("a")]: [lost, notFound] } });
  deps.listed = async () => false;
  const first = await c.runClose(plan, [], deps);
  assert.equal(first.outcomes[0].result, "unknown");
  // The first delete is still running when the list is read again: still listed.
  const again = c.reconcile(plan, first.outcomes, { siteIds: new Set([id("a")]), usernames: new Set(["alice"]) });
  const second = await c.runClose(plan, again, deps);
  assert.deepEqual(second.outcomes[0], { result: "done", checked: true });
  assert.equal(second.at, undefined);
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), [`delete ${id("a")}`, `delete ${id("a")}`, "login"]);
  assert.equal(c.reportOf("alice", plan, second, 3).deleted.length, 1);

  const fresh404 = fake({ deleteAnswers: { [id("a")]: notFound } });
  fresh404.listed = async () => false;
  assert.deepEqual((await c.runClose(plan, [], fresh404)).outcomes[0], { result: "gone" });
  const still = fake({ deleteAnswers: { [id("a")]: notFound } });
  still.listed = async () => true;
  assert.equal((await c.runClose(plan, [], still)).outcomes[0].result, "refused");
  const unread = fake({ deleteAnswers: { [id("a")]: notFound } });
  unread.listed = async () => { throw apiError(503, "no answer"); };
  const end = await c.runClose(plan, [], unread);
  assert.equal(end.outcomes[0].result, "refused");
  assert.ok(!unread.sent.includes("login"));
});

test("the login: 404 customer_not_found once the list confirms it is gone; removed by someone else is said as already removed", async () => {
  const notFound = apiError(404, "That customer is not on the list. It may have been removed. Reload the page.");
  const plan = steps({});
  const deps = fake({ loginAnswer: notFound });
  deps.listed = async (step) => { assert.equal(step.kind, "login"); return false; };
  const end = await c.runClose(plan, [], deps);
  assert.deepEqual(end.outcomes[0], { result: "gone" });
  const report = c.reportOf("alice", plan, end, 4);
  assert.equal(report.loginGone, true);
  assert.equal(report.summary, "Kept 4 websites, and alice's login was already removed.");
  assert.equal(c.reportOf("empty", [{ kind: "login", username: "empty" }], { outcomes: [{ result: "gone" }], stopped: false }, 0).summary, "The login empty was already removed.");
  // Sent before with a lost answer, then 404: done by this run.
  const lost = { result: "unknown", problem: { what: "", why: "", next: "", technical: "", status: 0 } };
  const again = fake({ loginAnswer: notFound });
  again.listed = async () => false;
  const second = await c.runClose(plan, [lost], again);
  assert.deepEqual(second.outcomes[0], { result: "done", checked: true });
  assert.equal(c.reportOf("alice", plan, second, 4).loginGone, false);
  // Gone when read again before Try again, never sent: already removed.
  assert.deepEqual(c.reconcile(plan, [undefined], { siteIds: new Set(), usernames: new Set() })[0], { result: "gone" });
});

const freshSites = (change = {}) => [...sites.values()].map((s) => ({ ...s, revision: 3, ...(change[s.account_id] ?? {}) }));
const revRows = () => c.rowsFor("alice", logins, (key) => { const s = sites.get(key); return s && { ...s, revision: 3 }; }).rows;
const words = (state) => ({ active: "Live", suspended: "Suspended", partly_deleted: "Partly deleted" })[state] ?? "Status unknown";

test("changes: a website to delete given to another login, taken off the customer, in another state, or changed; nothing else counts", () => {
  const rows = revRows();
  const plan = c.planClose("alice", rows, choose({ alpha: "delete", charlie: "delete", bravo: "delete" }), new Set());
  const same = c.changesFor("alice", rows, plan, [], { sites: freshSites(), logins }, words);
  assert.deepEqual(same, []);
  const moved = [{ ...logins[0], websites: logins[0].websites.filter((x) => x !== id("c")) }, { username: "bob", websites: [id("s"), id("a")] }, logins[2], logins[3]];
  const found = c.changesFor("alice", rows, plan, [], { sites: freshSites({ [id("b")]: { state: "partly_deleted", revision: 4 } }), logins: moved }, words);
  assert.deepEqual(found.map((x) => [x.domain, x.what]), [
    ["alpha.example.com", ["It is now also opened by bob."]],
    ["bravo.example.com", ["Its state is now Partly deleted (it was Suspended)."]],
    ["charlie.example.com", ["It is no longer given to alice."]],
  ]);
  assert.equal(found[0].now, "Now: Live. Other customer logins that open it: bob.");
  // Only the revision moved (a 409's cause): still a change, shown as it is now.
  const rev = c.changesFor("alice", rows, plan, [], { sites: freshSites({ [id("a")]: { revision: 5 } }), logins }, words);
  assert.deepEqual(rev.map((x) => x.what), [["It was changed after the page read it."]]);
  // A delete already done, a website gone, and a kept website are not checked.
  const done = c.changesFor("alice", rows, plan, [{ result: "done" }], { sites: freshSites({ [id("a")]: { revision: 9 } }).filter((s) => s.account_id !== id("b")), logins: [...logins.slice(0, 1), { username: "bob", websites: [id("s"), id("a"), id("b")] }] }, words);
  assert.deepEqual(done, []);
  const kept = c.planClose("alice", rows, choose({ alpha: "delete" }), new Set());
  assert.deepEqual(c.changesFor("alice", rows, kept, [], { sites: freshSites(), logins: [logins[0], { username: "bob", websites: [id("s"), id("c")] }] }, words), []);
});

test("run: the check runs before the first backup and again before the first delete; a change stops it with nothing sent", async () => {
  const change = [{ id: id("a"), domain: "alpha.example.com", what: ["It is now also opened by bob."], now: "" }];
  const plan = steps({ alpha: "delete", charlie: "delete" }, [id("a")]);
  const deps = fake();
  const answers = [[], change];
  deps.check = async () => { deps.sent.push("check"); return answers.shift(); };
  const end = await c.runClose(plan, [], deps);
  assert.deepEqual(end.changes, change);
  assert.equal(end.at, 1);
  assert.equal(end.outcomes[1], undefined);
  assert.deepEqual(deps.sent.filter((s) => !s.startsWith("read")), ["check", `backup ${id("a")}`, "check"]);
  const report = c.reportOf("alice", plan, end, 2);
  assert.match(report.summary, /^A website chosen for deletion changed since the page read it, so nothing more was sent\. No website was deleted\./);
  // Changed before Start: nothing at all is sent.
  const early = fake();
  early.check = async () => change;
  const stopped = await c.runClose(steps({ alpha: "delete" }), [], early);
  assert.deepEqual(stopped.changes, change);
  assert.deepEqual(early.sent, []);
  // The check cannot read: not sent, and the login is not removed.
  const unread = fake();
  unread.check = async () => { throw apiError(503, "The server could not save or read the logins right now."); };
  const blocked = await c.runClose(steps({ alpha: "delete" }), [], unread);
  assert.equal(blocked.outcomes[0].result, "blocked");
  assert.deepEqual(unread.sent, []);
  // No website to delete: no check, the login alone.
  const only = fake();
  only.check = async () => { throw new Error("must not check"); };
  await c.runClose(steps({}), [], only);
  assert.deepEqual(only.sent, ["login"]);
});

test("run: a reseller that got a customer since the page read it is not closed, and no website is deleted", async () => {
  const now = [...logins, { username: "bakery", websites: [id("a")], under: "alice" }, { username: "cafe", websites: [id("b")], under: "bob" }];
  assert.equal(c.staysFor("alice", logins), undefined);
  assert.equal(c.staysFor("bakery", now), undefined);
  const plan = steps({ alpha: "delete", charlie: "delete" }, [id("a")]);
  const deps = fake();
  deps.check = async () => c.staysFor("alice", now) ?? [];
  const end = await c.runClose(plan, [], deps);
  assert.deepEqual(deps.sent, []);
  assert.equal(end.at, 0);
  assert.equal(end.changes, undefined);
  const stop = end.outcomes[0];
  assert.equal(stop.problem.what, "alice still has 1 customer");
  assert.match(c.kindLine(stop), /^Not sent: a reseller's login cannot be removed while it has customers\.$/);
  assert.equal(c.stopNext(stop, plan[0]), "Remove the login of bakery first, then alice. Their websites stay on the server.");
  assert.equal(c.reportOf("alice", plan, end, 2).summary, "alice is a reseller with customers, so nothing more was sent. No website was deleted. 2 websites still to delete. The login alice was not removed.");
  // It came while the backup ran: the backup is there, and nothing is deleted.
  const late = fake();
  const answers = [[], c.staysFor("alice", now)];
  late.check = async () => answers.shift();
  const second = await c.runClose(plan, [], late);
  assert.equal(second.at, 1);
  assert.deepEqual(late.sent.filter((s) => !s.startsWith("read")), [`backup ${id("a")}`]);
  // Its customer is gone: Try again goes on, and does not back up again.
  const again = c.reconcile(plan, second.outcomes, { siteIds: new Set([id("a"), id("c")]), usernames: new Set(["alice"]) });
  assert.equal(again[1], undefined);
  late.check = async () => c.staysFor("alice", logins) ?? [];
  assert.equal((await c.runClose(plan, again, late)).at, undefined);
  assert.deepEqual(late.sent.filter((s) => !s.startsWith("read")), [`backup ${id("a")}`, `delete ${id("a")}`, `delete ${id("c")}`, "login"]);
});

test("Try again after a 409: the website's new revision is a change, so the delete is not sent again on it unseen", async () => {
  const rows = revRows();
  const plan = c.planClose("alice", rows, choose({ alpha: "delete" }), new Set());
  const deps = fake({ deleteAnswers: { [id("a")]: [apiError(409, "This website changed after the page loaded it. Nothing was removed.")] } });
  const first = await c.runClose(plan, [], deps);
  assert.equal(first.outcomes[0].result, "refused");
  const again = c.reconcile(plan, first.outcomes, { siteIds: new Set([id("a")]), usernames: new Set(["alice"]) });
  deps.check = async (outcomes) => c.changesFor("alice", rows, plan, outcomes, { sites: freshSites({ [id("a")]: { state: "suspended", revision: 4 } }), logins }, words);
  const second = await c.runClose(plan, again, deps);
  assert.deepEqual(second.changes.map((x) => x.what), [["Its state is now Suspended (it was Live)."]]);
  assert.deepEqual(deps.sent.filter((s) => s.startsWith("delete")), [`delete ${id("a")}`]);
});

test("run: when whether a backup or restore runs cannot be read, the delete is not sent", async () => {
  const deps = fake({ readFails: { [id("a")]: 99 } });
  const plan = steps({ alpha: "delete" });
  const end = await c.runClose(plan, [], deps);
  assert.equal(end.outcomes[0].result, "blocked");
  assert.match(end.outcomes[0].problem.what, /could not read whether a backup or restore of alpha\.example\.com is running, so it did not send the delete/);
  assert.equal(deps.sent.filter((s) => s === `read ${id("a")}`).length, c.readFailuresAllowed);
  assert.ok(!deps.sent.some((s) => s.startsWith("delete") || s === "login"));
  assert.equal(c.reportOf("alice", plan, end, 3).summary, "The panel could not check that the next step was safe to send, so it did not send it. No website was deleted. 1 website still to delete. The login alice was not removed.");
  // One failed read among good ones does not stop it.
  const once = fake({ readFails: { [id("a")]: 1 } });
  assert.equal((await c.runClose(plan, [], once)).at, undefined);
});

test("run: an earlier backup whose answer was lost is not started again when its state cannot be read", async () => {
  const lost = { result: "unknown", problem: { what: "", why: "", next: "", technical: "", status: 0 }, at: "2026-12-11T09:59:00.000Z" };
  const deps = fake({ readFails: { [id("a")]: 99 } });
  const plan = steps({ alpha: "delete" }, [id("a")]);
  const end = await c.runClose(plan, [lost], deps);
  assert.equal(end.outcomes[0].result, "unknown");
  assert.match(end.outcomes[0].problem.what, /did not start another/);
  assert.ok(!deps.sent.some((s) => s.startsWith("backup") || s.startsWith("delete")));
});

test("rows: a login gone from the list keeps its websites listed by the ids the page had", () => {
  const { rows } = c.rowsFor("alice", logins.slice(1), siteOf, [id("a"), id("s")]);
  assert.deepEqual(rows.map((r) => [r.domain, r.others]), [["alpha.example.com", []], ["shared.example.com", ["bob", "carol"]]]);
  assert.equal(c.typedReset, "The choices changed, so type the sign-in name again.");
});
