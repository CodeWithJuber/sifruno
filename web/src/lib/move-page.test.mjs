// What the Move a website here pages say from the server's answers: the steps, the comparison in plain words, a move's status line and a stopped move; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const page = await import(moduleURL(readFileSync(new URL("./move-page.ts", import.meta.url), "utf8")));

const verify = (change = {}) => ({
  running: false, ran: true, cutover_allowed: true, verdict: "CUTOVER ALLOWED: every compared page and closed URL matches the old site",
  pages_compared: 12, pages_pass: 12, pages_warn: 0, pages_fail: 0, probes_pass: 2, probes_fail: 0, problems: [], lines: [], finished_at: "2026-12-01T10:00:00Z", why: "", next: "", ...change,
});
const step = (name, state, change = {}) => ({ name, title: name, state, message: "", technical: "", started_at: "", finished_at: "", ...change });

test("every kind of move ends with Copy and compare, then Cutover, and says so in a line each", () => {
  for (const [path, steps] of Object.entries(page.moveSteps)) {
    assert.deepEqual(steps.slice(-2).map((s) => s.title), ["Copy and compare", "Cutover"], path);
    for (const s of steps) {
      assert.ok(s.title.split(" ").length <= 3, `${path}: "${s.title}" is a short title`);
      assert.ok(s.what.length > 0 && s.what.length <= 140, `${path}: "${s.title}" has one line`);
      assert.doesNotMatch(`${s.title} ${s.what}`, /migration|cpmove|\bsite\b/i, `${path}: glossary words`);
    }
  }
  // Only the moves that add a key say it leaves the old server.
  assert.match(page.moveSteps.whm.at(-2).what, /key then leaves the old server/);
  assert.doesNotMatch(page.moveSteps.archive.at(-2).what, /key/);
});

test("the comparison's result is a sentence, never the tool's capitals", () => {
  assert.deepEqual(page.comparisonResult(verify(), "open"), { tone: "success", title: "The copy matches the old website.", counts: "12 pages compared, 2 closed URLs checked" });
  assert.deepEqual(page.comparisonResult(verify({ cutover_allowed: false, verdict: "CUTOVER LOCKED: 3 failed check(s)", pages_pass: 10, pages_fail: 2, probes_pass: 1, probes_fail: 1 }), "closed"),
    { tone: "warning", title: "2 pages and 1 closed URL differ from the old website.", counts: "12 pages compared, 2 closed URLs checked" });
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_fail: 1, pages_pass: 11, probes_pass: 0, probes_fail: 0 }), "closed").title, "1 page differs from the old website.");
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_warn: 1, pages_pass: 11 }), "closed").title, "1 page to check by hand.");
  // A warning that is not a page (a cut-short crawl) still keeps the gate shut, and says so.
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false }), "closed").title, "Some checks need a look before Cutover.");
  assert.equal(page.comparisonResult(verify({ pages_warn: 2, pages_pass: 10 }), "accepted").title, "No check failed. The differences were accepted.");
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_compared: 0, pages_pass: 0, probes_pass: 0 }), "closed").title, "No page could be compared.");
  assert.equal(page.comparisonResult(verify({ ran: false, verdict: "The comparison could not run: timeout" }), "closed").title, "The comparison could not run.");
  assert.equal(page.comparisonResult(verify({ running: true }), "closed").title, "Comparing the copy with the old website…");
  assert.equal(page.comparisonResult(null, "closed").tone, "muted");
  assert.equal(page.comparisonResult(verify({ probes_pass: 0 }), "open").counts, "12 pages compared");
  for (const v of [verify(), verify({ cutover_allowed: false, pages_fail: 3 })]) assert.doesNotMatch(page.comparisonResult(v, "closed").title, /[A-Z]{4}/);
});

test("the comparison step says the result in plain words and keeps the tool's line under Technical details", () => {
  const v = verify();
  const steps = [step("files", "done", { message: "Copied the files." }), step("verify", "done", { message: v.verdict, technical: "verify report" })];
  const [files, compared] = page.plainSteps(steps, v, "open");
  assert.equal(files, steps[0]);
  assert.equal(compared.message, "The copy matches the old website. 12 pages compared, 2 closed URLs checked.");
  assert.equal(compared.technical, `${v.verdict}\nverify report`);
  // A comparison that could not run keeps the server's own words.
  const failed = verify({ ran: false, verdict: "The comparison could not run: no route" });
  assert.equal(page.plainSteps([step("verify", "failed", { message: failed.verdict })], failed, "closed")[0].message, failed.verdict);
});

test("a move's status line says where it is and what comes next", () => {
  const running = { state: "running", error: null, steps: [step("source", "done"), step("files", "running", { title: "Copy the files" }), step("verify", "pending")] };
  assert.equal(page.moveStatus(running, "closed"), "Step 2 of 3: Copy the files. You can leave this page; the move goes on.");
  assert.equal(page.moveStatus({ ...running, steps: [step("source", "done")] }, "closed"), "Finishing…");
  assert.equal(page.moveStatus({ ...running, state: "failed" }, "closed"), "The old website still runs as before.");
  assert.equal(page.moveStatus({ ...running, state: "succeeded" }, "ready"), "Next: change the domain's DNS records.");
  assert.equal(page.moveStatus({ ...running, state: "succeeded" }, "open"), "Next: mark it ready for Cutover.");
  assert.equal(page.moveStatus({ ...running, state: "succeeded" }, "accepted"), "Next: mark it ready for Cutover.");
  assert.equal(page.moveStatus({ ...running, state: "succeeded" }, "closed"), "Next: check the differences with the old website.");
});

test("the gate's badge names Cutover and is calm until it is ready", () => {
  assert.deepEqual(Object.fromEntries(Object.entries(page.gateBadge).map(([k, v]) => [k, v.label])), { closed: "Cutover locked", open: "Cutover allowed", accepted: "Cutover allowed", ready: "Ready for Cutover" });
  assert.equal(page.gateBadge.ready.tone, "default");
});

test("the Move's route lights the point the move is at and carries the comparison's numbers", () => {
  const route = (job, m) => page.moveRoute(job, { source_host: "old.example.com", gate: "closed", verify: null, ...m }).map((p) => `${p.key}:${p.state}:${p.detail}`);
  const steps = (states) => states.map(([name, state]) => step(name, state));
  assert.deepEqual(route({ state: "running", steps: steps([["source", "done"], ["files", "running"], ["verify", "pending"]]) }, {}),
    ["source:done:old.example.com", "copy:current:Step 2 of 3", "compare:next:", "cutover:next:"]);
  assert.deepEqual(route({ state: "running", steps: steps([["source", "done"], ["files", "done"], ["verify", "running"]]) }, { verify: verify({ running: true }) }),
    ["source:done:old.example.com", "copy:done:Done", "compare:current:Comparing…", "cutover:next:"]);
  assert.deepEqual(route({ state: "succeeded", steps: steps([["files", "done"], ["verify", "done"]]) }, { gate: "open", verify: verify({ pages_pass: 11, pages_compared: 12, pages_warn: 1, probes_pass: 2 }) }),
    ["source:done:old.example.com", "copy:done:Done", "compare:done:11/12 pages · 2/2 closed URLs", "cutover:current:Mark it ready"]);
  assert.deepEqual(route({ state: "succeeded", steps: steps([["verify", "done"]]) }, { gate: "closed", verify: verify({ cutover_allowed: false, pages_fail: 1, pages_pass: 11, probes_pass: 0, probes_fail: 0 }) }).slice(2),
    ["compare:locked:11/12 pages", "cutover:locked:Locked"]);
  assert.deepEqual(route({ state: "succeeded", steps: steps([["verify", "done"]]) }, { gate: "ready", verify: verify() }).at(-1), "cutover:current:Point DNS here");
  assert.deepEqual(route({ state: "failed", steps: steps([["source", "done"], ["files", "failed"], ["verify", "pending"]]) }, {}).slice(1),
    ["copy:failed:Stopped", "compare:next:", "cutover:next:"]);
  assert.deepEqual(route({ state: "succeeded", steps: steps([["verify", "failed"]]) }, { verify: verify({ ran: false }) })[2], "compare:locked:Did not run");
});

test("a status light's time has hours and minutes, and the date only when it is not today", () => {
  // Local times, so the test means the same in every time zone.
  const now = new Date(2026, 11, 1, 18, 0);
  assert.equal(page.timeLabel(new Date(2026, 11, 1, 17, 5, 42).toISOString(), now, "en-GB"), "17:05");
  assert.equal(page.timeLabel(new Date(2026, 10, 29, 7, 5).toISOString(), now, "en-GB"), "29 Nov, 07:05");
  assert.equal(page.timeLabel("not a date", now), "");
});

test("stopping a move says where its key went", () => {
  assert.equal(page.stoppedMessage({ removed_from_source: true, detail: "" }), "Stopped. The old server no longer accepts the move's key. This server deleted its copy of the key.");
  assert.equal(page.stoppedMessage({ removed_from_source: true, detail: "WHM removed the key." }), "Stopped. WHM removed the key. This server deleted its copy of the key.");
  assert.equal(page.stoppedMessage({ removed_from_source: false, detail: "" }), "Stopped. This server deleted the move's key.");
  assert.equal(page.stoppedMessage({ removed_from_source: false, detail: "Remove its line from /root/.ssh/authorized_keys there." }), "Stopped. This server deleted the move's key. Remove its line from /root/.ssh/authorized_keys there.");
});
