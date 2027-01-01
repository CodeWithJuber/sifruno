// Suspending or resuming all of one customer's websites (customer-websites.ts):
// which websites are offered and ticked, what is sent, the run with Stop and
// conflicts, and the report's words. Synthetic values; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const hostURL = moduleURL(read("./your-host.ts"));
const reasonURL = moduleURL(read("./suspend-reason.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const ownersURL = moduleURL(read("./website-customers.ts"));
const cw = await import(moduleURL(read("./customer-websites.ts").replace('"./suspend-reason"', JSON.stringify(reasonURL)).replace('"./website-customers"', JSON.stringify(ownersURL))));
const table = JSON.parse(read("./customer-routes.json"));

const id = (letter) => letter.repeat(32);
const site = (letter, domain, state, extra = {}) => ({ account_id: id(letter), domain, state, revision: 3, ...extra });
const sites = [
  site("a", "alpha.example.com", "active"),
  site("b", "bravo.example.com", "active"),
  site("c", "charlie.example.com", "active"),
  site("d", "delta.example.com", "suspended", { suspension: { reason: "Invoice 1042 is unpaid", suspended_at: "2026-12-01T10:00:00Z" } }),
  site("e", "echo.example.com", "active"),
  site("f", "foxtrot.example.com", "recovery_required"),
];
const byId = new Map(sites.map((s) => [s.account_id, s]));
const siteOf = (key) => byId.get(key);
const logins = [
  { username: "alice", websites: [id("e"), id("a"), id("b"), id("c"), id("d"), id("z")] },
  { username: "bob", websites: [id("e")] },
  { username: "carol", websites: [] },
  { username: "dan", websites: [id("f")] },
];

test("the routes it is gated on are ones the server's customer table names, admin only", () => {
  assert.equal(table[cw.stateRoute], "adminOnly");
  assert.equal(table[cw.customersRoute], "adminOnly");
});

test("only an admin's own session with both routes sees it", () => {
  assert.equal(cw.canChangeCustomerWebsites({ restricted: false, can: () => true }), true);
  assert.equal(cw.canChangeCustomerWebsites({ restricted: true, can: () => true }), false);
  assert.equal(cw.canChangeCustomerWebsites({ restricted: false, can: (r) => r !== cw.stateRoute }), false);
  assert.equal(cw.canChangeCustomerWebsites({ restricted: false, can: (r) => r !== cw.customersRoute }), false);
});

test("the row offers Suspend for live websites and Resume for suspended ones", () => {
  assert.deepEqual(cw.jobsFor("alice", logins, siteOf), { suspend: 4, resume: 1 });
  assert.deepEqual(cw.jobsFor("carol", logins, siteOf), { suspend: 0, resume: 0 });
  assert.deepEqual(cw.jobsFor("dan", logins, siteOf), { suspend: 0, resume: 0 });
  assert.deepEqual(cw.jobsFor("nobody", logins, siteOf), { suspend: 0, resume: 0 });
  assert.equal(cw.menuLabel("suspend", 4), "Suspend websites…");
  assert.equal(cw.menuLabel("suspend", 1), "Suspend website…");
  assert.equal(cw.menuLabel("resume", 1), "Resume website…");
});

test("offers list the customer's websites in domain order with their group, sharers and reason", () => {
  const { offers, missing } = cw.offersFor("suspend", "alice", logins, siteOf);
  assert.equal(missing, 1);
  assert.deepEqual(offers.map((o) => [o.domain, o.group]), [
    ["alpha.example.com", "change"], ["bravo.example.com", "change"], ["charlie.example.com", "change"], ["delta.example.com", "already"], ["echo.example.com", "change"],
  ]);
  assert.deepEqual(offers.find((o) => o.domain === "echo.example.com").others, ["bob"]);
  const delta = offers.find((o) => o.domain === "delta.example.com");
  assert.equal(delta.reason, "Invoice 1042 is unpaid");
  assert.equal(delta.since, "2026-12-01T10:00:00Z");
  const resume = cw.offersFor("resume", "alice", logins, siteOf).offers;
  assert.deepEqual(resume.filter((o) => o.group === "change").map((o) => o.domain), ["delta.example.com"]);
  assert.equal(cw.offersFor("suspend", "dan", logins, siteOf).offers[0].group, "other");
});

test("a website listed twice on a login is offered once", () => {
  const twice = [{ username: "alice", websites: [id("a"), id("a")] }];
  assert.equal(cw.offersFor("suspend", "alice", twice, siteOf).offers.length, 1);
  assert.deepEqual(cw.jobsFor("alice", twice, siteOf), { suspend: 1, resume: 0 });
});

test("Suspend ticks the live websites no one else opens; the shared and the suspended stay unticked", () => {
  const { offers } = cw.offersFor("suspend", "alice", logins, siteOf);
  assert.deepEqual([...cw.defaultTicks("suspend", offers)].sort(), [id("a"), id("b"), id("c")]);
  const resume = cw.offersFor("resume", "alice", logins, siteOf).offers;
  assert.deepEqual([...cw.defaultTicks("resume", resume)], [id("d")]);
  // A shared suspended website is ticked for Resume: it goes back to both.
  const shared = [{ username: "alice", websites: [id("d")] }, { username: "bob", websites: [id("d")] }];
  assert.deepEqual([...cw.defaultTicks("resume", cw.offersFor("resume", "alice", shared, siteOf).offers)], [id("d")]);
});

test("the plan sends one step per ticked website in list order, with the reason", () => {
  const { offers } = cw.offersFor("suspend", "alice", logins, siteOf);
  const ticked = new Set([id("c"), id("a"), id("d")]);
  const steps = cw.planFor("suspend", offers, ticked, "  Invoice 2001 is unpaid ", false);
  assert.deepEqual(steps, [
    { id: id("a"), domain: "alpha.example.com", state: "suspended", reason: "Invoice 2001 is unpaid", again: false },
    { id: id("c"), domain: "charlie.example.com", state: "suspended", reason: "Invoice 2001 is unpaid", again: false },
  ]);
  // No reason: nothing is sent for it, as on the website's own page.
  assert.deepEqual(cw.planFor("suspend", offers, new Set([id("a")]), "  ", false), [{ id: id("a"), domain: "alpha.example.com", state: "suspended", again: false }]);
});

test("the already suspended get the new reason only by choice and only with a reason", () => {
  const { offers } = cw.offersFor("suspend", "alice", logins, siteOf);
  const delta = offers.find((o) => o.group === "already");
  assert.equal(cw.tickable("suspend", delta, false), false);
  assert.equal(cw.tickable("suspend", delta, true), true);
  assert.equal(cw.tickable("resume", delta, true), false);
  assert.equal(cw.canGiveReasonAgain("suspend", ""), false);
  assert.equal(cw.canGiveReasonAgain("suspend", "a".repeat(201)), false);
  assert.equal(cw.canGiveReasonAgain("suspend", "Unpaid"), true);
  assert.deepEqual(cw.againTicks(offers), [id("d")]);
  const ticked = new Set([id("d")]);
  assert.deepEqual(cw.planFor("suspend", offers, ticked, "", true), []);
  assert.deepEqual(cw.planFor("suspend", offers, ticked, "Unpaid", true), [{ id: id("d"), domain: "delta.example.com", state: "suspended", reason: "Unpaid", again: true }]);
  assert.deepEqual(cw.planFor("suspend", offers, ticked, "Unpaid", false), []);
});

test("Resume sends no reason; nothing ticked or a bad reason stops the start", () => {
  const resume = cw.offersFor("resume", "alice", logins, siteOf).offers;
  const steps = cw.planFor("resume", resume, new Set([id("d"), id("a")]), "ignored", false);
  assert.deepEqual(steps, [{ id: id("d"), domain: "delta.example.com", state: "active", again: false }]);
  assert.equal(cw.planProblem("resume", steps, ""), "");
  assert.equal(cw.planProblem("resume", [], ""), "Tick at least one website to resume.");
  assert.equal(cw.planProblem("suspend", [], ""), "Tick at least one website to suspend.");
  assert.equal(cw.planProblem("suspend", steps, "a".repeat(200)), "");
  assert.equal(cw.planProblem("suspend", steps, "a".repeat(201)), "The reason is 201 letters long; it can be at most 200. Shorten it. Nothing changed.");
  assert.match(cw.planProblem("suspend", steps, "two\nlines"), /line break/);
});

test("a long hostile reason is checked in one pass", () => {
  const start = Date.now();
  assert.match(cw.planProblem("suspend", [{}], "*".repeat(200000)), /200000 letters/);
  assert.ok(Date.now() - start < 1000, "one pass over a long reason (a time limit: depends on the machine)");
});

test("the dialog's words count websites with the right plural", () => {
  assert.equal(cw.dialogTitle("suspend", "alice", 5), "Suspend alice's websites?");
  assert.equal(cw.dialogTitle("suspend", "solo", 1), "Suspend solo's website?");
  assert.equal(cw.confirmLabel("suspend", 1), "Suspend 1 website");
  assert.equal(cw.confirmLabel("resume", 3), "Resume 3 websites");
  assert.equal(cw.alreadyHeading("suspend", 1), "Already suspended, so left out");
  assert.equal(cw.alreadyHeading("suspend", 2), "Already suspended (2), so left out");
  assert.equal(cw.againLabel(1), "Also give this reason to the website already suspended");
  assert.equal(cw.againLabel(3), "Also give this reason to the 3 websites already suspended");
  assert.match(cw.againHint(" "), /Write a reason first/);
  assert.equal(cw.tickedLine(2, 5), "2 of 5 ticked");
  assert.equal(cw.tickedLine(1, 1), "Ticked");
  for (const n of [0, 1, 2, 40]) for (const job of ["suspend", "resume"]) {
    assert.doesNotMatch(`${cw.confirmLabel(job, n)} ${cw.dialogTitle(job, "x", n)} ${cw.menuLabel(job, n)}`, /all 1 |1 websites/);
  }
});

test("a shared website says who else opens it", () => {
  assert.equal(cw.sharedNote("suspend", []), "");
  assert.equal(cw.sharedNote("suspend", ["bob"]), "Also opened by bob: suspending it takes it from them too, so it is not ticked.");
  assert.equal(cw.sharedNote("suspend", ["bob", "carol", "dan"]), "Also opened by bob and 2 more: suspending it takes it from each of them too, so it is not ticked.");
  assert.equal(cw.sharedNote("resume", ["bob"]), "Also opened by bob: resuming it gives it back to them too.");
});

test("sign-in is named as the other control, by its state", () => {
  assert.match(cw.signInLine("suspend", "alice", false), /^This suspends websites, not the sign-in: alice can still sign in/);
  assert.match(cw.signInLine("suspend", "alice", true), /already off/);
  assert.equal(cw.signInLine("resume", "alice", false), "This does not change sign-in.");
  assert.match(cw.signInLine("resume", "alice", true), /Sign-in stays off/);
});

test("Resume says when the reasons differ", () => {
  const offer = (reason) => ({ group: "change", state: "suspended", reason });
  assert.equal(cw.reasonsDiffer([offer("Unpaid"), offer("Unpaid")]), false);
  assert.equal(cw.reasonsDiffer([offer("Unpaid"), offer("Abuse report")]), true);
  assert.equal(cw.reasonsDiffer([offer("Unpaid"), offer("")]), true);
  assert.equal(cw.suspendedSince({ since: "2026-12-01T10:00:00Z" }, (iso) => iso.slice(0, 10)), "Suspended since 2026-12-01");
  assert.equal(cw.suspendedSince({}, String), "Suspended");
});

test("other states say why they are left out", () => {
  assert.match(cw.otherNote("recovery_required"), /needs review/);
  assert.match(cw.otherNote("partly_deleted"), /already deleted/);
  assert.match(cw.otherNote("weird"), /unknown/);
});

// ---- The run ----

const steps = ["a", "b", "c", "d", "e"].map((l) => ({ id: id(l), domain: `${l}.example.com`, state: "suspended", reason: "Unpaid", again: false }));
const problem = (status, technical = "x") => ({ what: "The website was not suspended.", why: `server words ${status}`, next: "next", technical, status });
const deps = (fail = {}, extra = {}) => {
  const sent = [];
  return {
    sent,
    send: async (step) => { sent.push(step.id); if (fail[step.id]) throw fail[step.id]; return { state: "suspended", site: { account_id: step.id }, ...(extra[step.id] ?? {}) }; },
    reread: async () => ({ state: "active" }),
    problemOf: (error) => error,
    stopped: () => false,
  };
};

test("every step is sent in order and a refusal in the middle does not stop the rest", async () => {
  const d = deps({ [id("b")]: problem(422) });
  const end = await cw.runSteps("suspend", steps, d);
  assert.deepEqual(d.sent, steps.map((s) => s.id));
  assert.deepEqual(end.results.map((r) => r.result), ["done", "failed", "done", "done", "done"]);
  assert.equal(end.results[1].problem.why, "server words 422");
  const t = cw.tallyOf(end, steps.length);
  assert.equal(cw.runTone(t), "partial");
  assert.equal(cw.runSummary("suspend", "alice", t), "Suspended 4 of alice's 5 websites. 1 was not suspended; it is listed below with why.");
  assert.equal(cw.reportTitle("suspend", t), "Suspended 4 of 5");
});

test("a conflict is read again once, said, and nothing is sent again", async () => {
  const d = deps({ [id("c")]: problem(409) });
  let reread = 0;
  d.reread = async () => { reread += 1; return { state: "suspended" }; };
  const end = await cw.runSteps("suspend", steps, d);
  assert.equal(reread, 1);
  assert.equal(d.sent.filter((s) => s === id("c")).length, 1);
  const c = end.results[2];
  assert.equal(c.result, "changed");
  assert.equal(c.now, "suspended");
  assert.equal(cw.changedNow("suspend", c.now), "Read again just now: it is suspended already, by another change. Nothing was sent again.");
  assert.equal(cw.changedNow("suspend", "active"), "Read again just now: it is live. Nothing was sent again.");
  assert.match(cw.changedNow("suspend", undefined), /could not read it again/);
  assert.equal(cw.changedNext("suspend"), "Open Suspend websites… again: it lists the websites as they are now.");
  // A reread that fails leaves now unknown.
  const e = deps({ [id("a")]: problem(409) });
  e.reread = async () => { throw new Error("down"); };
  assert.equal((await cw.runSteps("suspend", steps.slice(0, 1), e)).results[0].now, undefined);
});

test("Stop finishes the request in flight and sends no more", async () => {
  let stop = false;
  const d = deps();
  const send = d.send;
  d.send = async (step) => { const answer = await send(step); if (d.sent.length === 2) stop = true; return answer; };
  d.stopped = () => stop;
  const end = await cw.runSteps("suspend", steps, d);
  assert.equal(d.sent.length, 2);
  assert.equal(end.stopped, true);
  assert.deepEqual(end.untried.map((s) => s.domain), ["c.example.com", "d.example.com", "e.example.com"]);
  const t = cw.tallyOf(end, steps.length);
  assert.equal(cw.runSummary("suspend", "alice", t), "Suspended 2 of alice's 5 websites. 3 were not tried because you pressed Stop.");
  assert.equal(cw.runTone(t), "partial");
});

test("an ended sign-in, a 503 or a lost connection stops the rest and says why", async () => {
  // Review fix: a 503 the handler gives before any change, and an answer
  // that leaves the outcome unknown, each stop with words that fit them.
  const recovery = { ...problem(503), why: "The Panel helper has an unfinished change and refuses every other change until someone has checked it. Nothing changed." };
  for (const [p, why] of [[problem(401), "your sign-in ended"], [recovery, "the server refuses every website change until someone has checked it"], [problem(0, "POST /x: network error"), "the panel could not tell whether the change to b.example.com was made"], [problem(0, "POST /x: no answer within 60 s; expected revision 3"), "the panel could not tell whether the change to b.example.com was made"]]) {
    const d = deps({ [id("b")]: p });
    const end = await cw.runSteps("suspend", steps, d);
    assert.equal(d.sent.length, 2);
    assert.equal(end.halted, why);
    assert.equal(end.stopped, false);
    assert.equal(end.untried.length, 3);
    assert.match(cw.runSummary("suspend", "alice", cw.tallyOf(end, 5)), new RegExp(`3 were not tried because ${why}\\.$`));
  }
  assert.equal(cw.stopsTheRun(problem(0, "POST /x: cancelled")), false);
  assert.equal(cw.stopsTheRun(problem(404)), false);
});

test("a reason that could not be kept is a warning, not done", async () => {
  const d = deps({}, { [id("a")]: { suspension_warning: "The website is suspended, but the panel could not keep the reason you gave." } });
  const end = await cw.runSteps("suspend", steps.slice(0, 2), d);
  assert.equal(end.results[0].warning, "The website is suspended, but the panel could not keep the reason you gave.");
  const t = cw.tallyOf(end, 2);
  assert.equal(cw.runTone(t), "partial");
  assert.equal(cw.runSummary("suspend", "alice", t), "Suspended all 2 of alice's websites. 1 needs a look: what is left to do is listed below.");
});

test("summaries: all, one, none, resume", async () => {
  const all = await cw.runSteps("resume", steps.slice(0, 3), deps());
  const t = cw.tallyOf(all, 3);
  assert.equal(cw.runTone(t), "done");
  assert.equal(cw.runSummary("resume", "alice", t), "Resumed all 3 of alice's websites.");
  assert.equal(cw.reportTitle("resume", t), "Resumed all 3");
  const one = cw.tallyOf(await cw.runSteps("suspend", steps.slice(0, 1), deps()), 1);
  assert.equal(cw.runSummary("suspend", "solo", one), "Suspended solo's website.");
  assert.equal(cw.reportTitle("suspend", one), "Suspended the website");
  const none = cw.tallyOf(await cw.runSteps("suspend", steps.slice(0, 1), deps({ [id("a")]: problem(422) })), 1);
  assert.equal(cw.runTone(none), "none");
  assert.equal(cw.runSummary("suspend", "solo", none), "No website of solo was suspended. 1 was not suspended; it is listed below with why.");
  for (const s of [cw.runSummary("suspend", "solo", one), cw.runSummary("suspend", "solo", none)]) assert.doesNotMatch(s, /all 1|1 websites/);
});

test("progress and the page's websites after a run", () => {
  assert.equal(cw.progressLine("suspend", 1, 5), "Suspending 2 of 5");
  assert.equal(cw.progressLine("resume", 0, 1), "Resuming 1 of 1");
  const before = [{ account_id: id("a"), state: "active" }, { account_id: id("b"), state: "active" }];
  const after = cw.mergeSites(before, [{ account_id: id("b"), state: "suspended" }]);
  assert.deepEqual(after.map((s) => s.state), ["active", "suspended"]);
  assert.notEqual(cw.mergeSites(before, []), before);
});

// ---- Review fixes: an unknown outcome, the reason store, the notice after ----
//
// The server's own sentences, read from the handler (internal/api/websites.go)
// and the client (websites-api.ts), so a test fails if either changes them.
const goSource = readFileSync(new URL("../../../internal/api/websites.go", import.meta.url), "utf8");
const goText = (name) => {
  const m = new RegExp(`\\b${name}\\s*=\\s*"((?:[^"\\\\]|\\\\.)*)"`).exec(goSource);
  assert.ok(m, `${name} is in internal/api/websites.go`);
  return m[1];
};
const apiSource = read("./websites-api.ts");
const notConfirmed = /const notConfirmed = "([^"]+)"/.exec(apiSource)[1];
const serverProblem = (status, detail, what = "The website was not suspended.") => ({ what, why: detail, next: "Reload the page to see the website as it is now before you try again. If it keeps failing, check the Sifruno services on this server.", technical: `POST /api/v1/websites/sites/x/state returned HTTP ${status} (Service Unavailable); expected revision 3`, status });
const noAnswer = () => serverProblem(503, goText("websiteNoAnswer"));
const noStore = () => serverProblem(503, goText("websiteReasonNoStore"));
const lost = () => ({ what: notConfirmed, why: "The panel lost its connection to the server before it answered. The change may still finish.", next: "Reload the page to see the website as it is now before you try again.", technical: "POST /api/v1/websites/sites/x/state: network error; expected revision 3", status: 0 });

test("the panel tells a refusal from an answer that does not say whether the change was made", () => {
  assert.equal(cw.notConfirmedWhat, notConfirmed);
  assert.equal(cw.outcomeKind(noAnswer()), "unknown");
  assert.equal(cw.outcomeKind(lost()), "unknown");
  assert.equal(cw.outcomeKind({ ...lost(), why: "The server did not answer within 6 minutes.", technical: "POST /x: no answer within 360 s" }), "unknown");
  assert.equal(cw.outcomeKind({ ...lost(), why: "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", technical: "POST /x: response did not match the websites contract" }), "unknown");
  assert.equal(cw.outcomeKind(noStore()), "noReasonStore");
  // 503s the handler answers before it changes anything are refusals.
  for (const name of ["websiteRecovery", "websitesNotSetUp", "websitesNoBroker", "websitesListRecovery"]) assert.equal(cw.outcomeKind(serverProblem(503, goText(name))), "refused", name);
  assert.equal(cw.outcomeKind(serverProblem(422, goText("websiteRefused"))), "refused");
  // An error thrown before anything was sent (problemFrom's fallback).
  assert.equal(cw.outcomeKind({ what: "The website was not suspended.", why: "Something unexpected went wrong in the panel.", next: "x", technical: "Error", status: 0 }), "refused");
});

test("an unknown outcome is read again once, said as it is now, and never counted as not suspended", async () => {
  for (const [now, said, summary] of [
    ["suspended", "Read again just now: it is suspended after all. Nothing was sent again.", "All 2 of alice's websites are suspended now."],
    ["active", "Read again just now: it is still live, so it was not suspended. Nothing was sent again.", "Suspended 1 of alice's 2 websites. 1 was not suspended; it is listed below with why."],
  ]) {
    const d = deps({ [id("b")]: noAnswer() });
    let reads = 0;
    d.reread = async () => { reads += 1; return { state: now }; };
    const end = await cw.runSteps("suspend", steps.slice(0, 2), d);
    assert.equal(reads, 1);
    assert.equal(d.sent.length, 2);
    const b = end.results[1];
    assert.equal(b.result, "unknown");
    assert.equal(b.now, now);
    assert.equal(b.problem.what, notConfirmed);
    assert.doesNotMatch(b.problem.why, /account service|[Pp]anel helper/);
    assert.match(b.problem.technical, /HTTP 503/);
    assert.match(b.problem.technical, /cannot tell whether the change was made/);
    assert.equal(cw.unknownNow("suspend", b.now), said);
    const t = cw.tallyOf(end, 2);
    assert.equal(cw.runSummary("suspend", "alice", t), summary);
    assert.equal(cw.runTone(t), "partial");
  }
});

test("an unknown outcome that cannot be read again says so and what to do", async () => {
  const d = deps({ [id("a")]: lost() });
  d.reread = async () => { throw new Error("down"); };
  const end = await cw.runSteps("suspend", steps.slice(0, 1), d);
  assert.equal(end.results[0].result, "unknown");
  assert.equal(end.results[0].now, undefined);
  assert.equal(cw.unknownNow("suspend", undefined), "It could not be checked: open the website to see its state. Nothing was sent again.");
  assert.match(cw.unknownNext("suspend", undefined), /^Open the website to see its state\. If it is still live, open Suspend websites… again/);
  const t = cw.tallyOf(end, 1);
  const s = cw.runSummary("suspend", "solo", t);
  assert.doesNotMatch(s, /was not suspended/);
  assert.equal(s, "No website of solo is known to be suspended now. 1 could not be checked: open it to see its state; it is listed below.");
  assert.equal(cw.reportTitle("suspend", t), "0 of 1 known to be suspended");
  assert.equal(cw.runTone(t), "none");
});

test("an unknown outcome stops the rest and says why", async () => {
  const d = deps({ [id("b")]: noAnswer() });
  d.reread = async () => ({ state: "suspended" });
  const end = await cw.runSteps("suspend", steps, d);
  assert.equal(d.sent.length, 2);
  assert.equal(end.halted, "the panel could not tell whether the change to b.example.com was made");
  assert.equal(cw.runSummary("suspend", "alice", cw.tallyOf(end, 5)), "2 of alice's 5 websites are suspended now. 3 were not tried because the panel could not tell whether the change to b.example.com was made.");
  assert.equal(cw.reportTitle("suspend", cw.tallyOf(end, 5)), "2 of 5 suspended now");
});

test("a panel that cannot keep reasons stops at the first website with the true cause and the next step", async () => {
  const d = deps({ [id("a")]: noStore() });
  const end = await cw.runSteps("suspend", steps, d);
  assert.equal(d.sent.length, 1);
  const a = end.results[0];
  assert.equal(a.result, "failed");
  assert.equal(a.problem.what, "The website was not suspended.");
  assert.equal(a.problem.why, "This panel cannot keep a suspension's reason, so the server refused the suspension and nothing changed.");
  assert.equal(a.problem.next, "Empty the reason and open Suspend websites… again to suspend them without one (the customer then reads no reason), or check the panel's state folder on the server so it can keep suspension reasons (Technical details).");
  assert.match(a.problem.technical, /suspend-notes/);
  assert.equal(end.halted, "the panel cannot keep a suspension's reason, so each website would be refused the same way");
  assert.equal(cw.runSummary("suspend", "alice", cw.tallyOf(end, 5)), "No website of alice was suspended. 1 was not suspended; it is listed below with why. 4 were not tried because the panel cannot keep a suspension's reason, so each website would be refused the same way.");
  assert.doesNotMatch(end.halted, /not answering/);
  // Other 503s still stop the run, with words that fit them.
  assert.equal(cw.haltReason(serverProblem(503, goText("websiteRecovery"))), "the server refuses every website change until someone has checked it");
  assert.equal(cw.haltReason(serverProblem(503, goText("websitesNotSetUp"))), "the server cannot change websites right now, and each would get the same answer");
});

test("a later read of the list settles an unknown outcome, and the summary follows it", async () => {
  const d = deps({ [id("b")]: lost() });
  d.reread = async () => { throw new Error("down"); };
  const end = await cw.runSteps("suspend", steps.slice(0, 2), d);
  const stale = { [id("a")]: { state: "suspended" }, [id("b")]: { state: "active" } };
  // The page's own copy from before the run is not a read: nothing changes.
  assert.equal(cw.settleEnd(end, () => undefined), end);
  const settled = cw.settleEnd(end, (key) => key === id("b") ? { state: "suspended" } : stale[key]);
  assert.notEqual(settled, end);
  assert.equal(settled.results[1].now, "suspended");
  assert.equal(settled.results[0], end.results[0]);
  assert.equal(cw.runSummary("suspend", "alice", cw.tallyOf(settled, 2)), "All 2 of alice's websites are suspended now.");
  // Read again with the same state: the same end comes back.
  assert.equal(cw.settleEnd(settled, () => ({ state: "suspended" })), settled);
  const outcome = cw.outcomeOf("suspend", "alice", settled, 2);
  assert.deepEqual(outcome, { summary: "All 2 of alice's websites are suspended now.", tone: "partial" });
  // The page's notice stands alone: it points to no list below it.
  const t = { total: 5, done: 2, reached: 2, notDone: 1, unchecked: 1, untried: 0, warnings: 1 };
  assert.match(cw.runSummary("suspend", undefined, t), /listed below/);
  assert.equal(cw.runSummary("suspend", undefined, t, true), "Suspended 2 of the 5 websites. 1 was not suspended. 1 could not be checked: open it to see its state. 1 needs a look.");
});
