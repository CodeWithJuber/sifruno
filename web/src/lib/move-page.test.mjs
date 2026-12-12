// What the Move a website here pages say from the server's answers: the steps, the comparison in plain words, a move's status line, a stopped move, a problem said once, folded Steps and notes by part; no server or state.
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
  // Every page matches but the move's notes keep the gate shut: never "matches" beside "locked".
  assert.deepEqual(page.comparisonResult(verify(), "closed"), { tone: "warning", title: "The pages match, but Cutover waits for the notes below.", counts: "12 pages compared, 2 closed URLs checked" });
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

// runner.go fail() saves the failed step, the later steps skipped and the
// error while the move still says "running"; it says "failed" only after
// undo() has removed what the move made here, which may take 3 minutes
// (runner.go undoLimit).
test("a move that failed but still says running is told as failed, never as finishing", () => {
  const error = { step: "files", what: "The website's files could not be copied.", why: "The old server stopped answering.", next: "Start again.", technical: "" };
  const undoing = { state: "running", error, steps: [step("source", "done"), step("files", "failed"), step("verify", "skipped"), step("key", "skipped")] };
  const said = "The move failed. The server is removing what it made here; the old website still runs as before.";
  assert.equal(page.undoing(undoing), true);
  assert.equal(page.moveStatus(undoing, "closed"), said);
  // The failed step alone is enough: the same save carries both.
  assert.equal(page.undoing({ ...undoing, error: null }), true);
  assert.equal(page.moveStatus({ ...undoing, error: null }, "closed"), said);
  // Its route shows the copy stopped, not a copy still under way.
  assert.deepEqual(page.moveRoute(undoing, { source_host: "old.example.com", gate: "closed", verify: null }).map((p) => `${p.key}:${p.state}:${p.detail}`).slice(1),
    ["copy:failed:Stopped", "compare:next:", "cutover:next:"]);
  // Its folded Steps show the failed step, counted as where it stopped.
  assert.deepEqual(page.stepsInView(undoing, false), { focus: 1, line: "stopped at step 2 of 4" });
  // A move that runs is not undoing, nor a copied one whose comparison or key step failed.
  assert.equal(page.undoing({ state: "running", error: null, steps: [step("source", "done"), step("files", "running")] }), false);
  assert.equal(page.undoing({ state: "succeeded", error: null, steps: [step("verify", "failed"), step("key", "failed")] }), false);
  assert.equal(page.undoing({ state: "failed", error, steps: [step("files", "failed")] }), false);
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


test("stopping a move says where its key went", () => {
  assert.equal(page.stoppedMessage({ removed_from_source: true, detail: "" }), "Stopped. The old server no longer accepts the move's key. This server deleted its copy of the key.");
  assert.equal(page.stoppedMessage({ removed_from_source: true, detail: "WHM removed the key." }), "Stopped. WHM removed the key. This server deleted its copy of the key.");
  assert.equal(page.stoppedMessage({ removed_from_source: false, detail: "" }), "Stopped. This server deleted the move's key.");
  assert.equal(page.stoppedMessage({ removed_from_source: false, detail: "Remove its line from /root/.ssh/authorized_keys there." }), "Stopped. This server deleted the move's key. Remove its line from /root/.ssh/authorized_keys there.");
});

// The maintainer's error on a real server (base e08b136): the heading from runner.go's stepWhat, the body from migrate.go's ExplainMigration.
const sourceWhat = "The website on the old server cannot be moved as it is.";
const sourceWhy = "The old server's account cannot be moved as it is. a database name lacks the account's prefix: the database \"becoming_backup-5.26.2024_17-48-04_thinkli1.tar\" does not carry the account's becoming_ prefix. Rename it on the old server to start with the account's name and _ first.";

test("a problem says its heading once: a first sentence that says it again in other words is dropped", () => {
  assert.equal(page.problemBody(sourceWhat, sourceWhy),
    "A database name lacks the account's prefix: the database \"becoming_backup-5.26.2024_17-48-04_thinkli1.tar\" does not carry the account's becoming_ prefix. Rename it on the old server to start with the account's name and _ first.");
  // A move that stopped at its databases: "The databases could not be copied." over "A database could not be copied. <detail>".
  assert.equal(page.problemBody("The databases could not be copied.", "A database could not be copied. The dump of shop_wp stopped part-way."), "The dump of shop_wp stopped part-way.");
  // The same sentence word for word, and a body that is only the heading again.
  assert.equal(page.problemBody("The move was not started.", "The move was not started. The server is busy."), "The server is busy.");
  assert.equal(page.problemBody("The databases could not be copied.", "A database could not be copied."), "");
  // A name keeps its own case; only a plain word gets its capital.
  assert.equal(page.problemBody("The databases could not be copied.", "A database could not be copied. shop_wp has a table with no primary key."), "shop_wp has a table with no primary key.");
  assert.equal(page.problemBody("The databases could not be copied.", "A database could not be copied. wp-config.php names another server."), "wp-config.php names another server.");
});

test("a body that adds to its heading is left as the server wrote it", () => {
  // Each pair is a heading and a body the Go side sends together (runner.go stepWhat, migrate.go migrationCases).
  const kept = [
    [sourceWhat, "Sifruno could not reach the old server: nothing answered on its SSH port, or the connection was refused or cut. Check the address."],
    [sourceWhat, "The site's .htaccess rules cannot be moved to this server as they are. tools/.htaccess line 2"],
    ["The website's files could not be copied.", "The website's files could not be copied from the old server. rsync: connection unexpectedly closed"],
    ["The website's files could not be copied.", "The website's files could not be put into the new account. disk quota exceeded"],
    ["The databases could not be copied.", "A database could not be copied: the old server's dump tool stopped. mysqldump: error 2013"],
    ["Sifruno could not connect to the old server's WHM.", "Sifruno could not reach WHM on the old server: nothing answered at that address and port, or the connection was cut."],
    // A host name's dots do not end a sentence, and a short first fragment never counts as a repeat.
    [sourceWhat, "srv1.my-cloud-server.example.com refused the key. Add it again."],
    [sourceWhat, "See e.g. the account's databases first."],
  ];
  for (const [heading, body] of kept) assert.equal(page.problemBody(heading, body), body, body);
  assert.equal(page.problemBody("", "Something."), "Something.");
  assert.equal(page.problemBody(sourceWhat, "  "), "");
  assert.equal(page.repeatsHeading("The old server's account cannot be moved as it is.", sourceWhat), true);
  assert.equal(page.repeatsHeading("The site's .htaccess rules cannot be moved to this server as they are.", sourceWhat), false);
});

test("a failed move's Technical details name the step once, then the job", () => {
  const job = "b".repeat(32);
  assert.equal(page.failureTechnical(job, { step: "source", technical: "step source" }), `step source\nJob: ${job}`);
  assert.equal(page.failureTechnical(job, { step: "database", technical: "step database; the old server printed: mysqldump: error 2013" }), `step database; the old server printed: mysqldump: error 2013\nJob: ${job}`);
  assert.equal(page.failureTechnical(job, { step: "source", technical: "tier compat; causes unknown" }), `Step: source\nJob: ${job}\ntier compat; causes unknown`);
  assert.equal(page.failureTechnical(job, { step: "source", technical: "step sources listed" }), `Step: source\nJob: ${job}\nstep sources listed`);
  assert.equal(page.failureTechnical(job, { step: "", technical: "" }), `Job: ${job}`);
  assert.equal(page.failureTechnical(job, null), `Job: ${job}`);
});

test("folded Steps show the failed step, else the running one, and count only what a stopped move reached", () => {
  const states = (list) => list.map((s, i) => step(`s${i}`, s));
  const stopped = { state: "failed", steps: states(["failed", ...Array(8).fill("skipped"), "done"]) };
  assert.deepEqual(page.stepsInView(stopped, true), { focus: 0, line: "stopped at step 1 of 10" });
  assert.deepEqual(page.stepsInView({ state: "failed", steps: states(["done", "skipped", "done", "done", "done", "failed", "skipped", "skipped", "skipped", "done"]) }, true), { focus: 5, line: "stopped at step 6 of 10" });
  assert.deepEqual(page.stepsInView({ state: "running", steps: states(["done", "skipped", "running", "pending"]) }, false), { focus: 2, line: "step 3 of 4" });
  // Between two steps nothing runs: the next one is where the move is.
  assert.deepEqual(page.stepsInView({ state: "running", steps: states(["done", "done", "pending", "pending"]) }, false), { focus: 2, line: "step 3 of 4" });
  assert.deepEqual(page.stepsInView({ state: "succeeded", steps: states(["done", "skipped", "done"]) }, true), { focus: -1, line: "3 of 3 done" });
  // A copied move whose comparison failed points at it; one whose comparison runs again points at that.
  assert.deepEqual(page.stepsInView({ state: "succeeded", steps: states(["done", "failed", "done"]) }, true), { focus: 1, line: "2 of 3 done" });
  assert.deepEqual(page.stepsInView({ state: "succeeded", steps: states(["done", "running", "done"]) }, false), { focus: 1, line: "2 of 3 done" });
  // A step left running on a move that ended was cut short: nothing to point at but a failure.
  assert.equal(page.stepsInView({ state: "succeeded", steps: states(["done", "running", "done"]) }, true).focus, -1);
});

test("a move's notes are grouped by part, databases first and open, the rest folded", () => {
  // Notes in the Go side's own words (sitemodel.go, migrate.go, cpsource.go LeftOut.Text, migrate_archive.go).
  const notes = {
    database: [
      "The database \"shop_backup-5.26.2024_17-48-04_shop.tar\" stays on the old server and is not copied: its name holds characters other than letters, digits and _, which a database name here cannot hold. The rest of the website moves without it.",
      "The database user \"shop-legacy\" is not copied, nor its grants: its name holds characters other than letters, digits and _. If a website signs in with it, make a database user on the website's Databases tab.",
      "A database grant was not copied: GRANT SELECT ON `other_db`.* TO 'shop_wp'@'localhost'.",
      "3 table(s) have a different number of rows on the old server than in the copy. The old site may have changed during the copy; check them.",
      "The site has no wp-config.php, so Sifruno cannot tell which database it uses, and none is copied.",
    ],
    domain: [
      "The site's other domains (shop-old.example.com, shop.example.net) were not added; this version moves the main domain. Add them on the website's Domains tab.",
      "www.shop.example.com was not added to the website's Domains, so the certificate this server gets for the website will not name it.",
    ],
    rule: [
      "Check before cutover: .htaccess line 12 (Header always set X-Frame-Options SAMEORIGIN): this server sends the header itself.",
      "The old server sent every http request to https. Turn on Always use HTTPS on the website's page once it has a certificate.",
      "The folder /private answered 404 there; here it is closed and answers 403.",
    ],
    php: [
      "The old server runs PHP \"ea-php56\"; this server offers 7.4 to 8.4, so the copy runs PHP 7.4. Check the preview for errors.",
      "The PHP setting memory_limit in the website's .htaccess is not carried: OpenLiteSpeed does not read PHP settings from .htaccess files.",
      "This fastcgi_param PHP_VALUE is not carried: no location of the site hands requests to PHP.",
    ],
    cron: [
      "A scheduled-job line was not copied: MAILTO=\"ops@example.com\".",
      "A scheduled job calls a program path from cPanel (such as /usr/local/bin/php or /opt/cpanel). It was copied as it is; change the path on the website's Jobs tab.",
    ],
    link: ["The move leaves out 2 link(s) outside public_html: nodevenv/app/20 (to /opt/alt/alt-nodejs20/root). Set that app up again on this server once the website is here."],
    other: ["Email, DNS and FTP accounts stay on the old server; this moves the website's files, its database and its jobs.", "More things do not move than this list shows."],
  };
  for (const [part, texts] of Object.entries(notes)) for (const text of texts) assert.equal(page.notePart(text), part, text);
  // The plan's own part wins over the words; the archive's "files" part is its links.
  assert.equal(page.notePart("Anything at all", "database"), "database");
  assert.equal(page.notePart("The move leaves out 1 link(s)", "files"), "link");
  assert.equal(page.notePart("The database x becomes shop_x", "info"), "other");
  assert.equal(page.notePart("Email, DNS and FTP accounts stay", "mail"), "other");

  const all = Object.values(notes).flat().reverse();
  const groups = page.groupNotes(all, (text) => page.notePart(text));
  assert.deepEqual(groups.map((g) => [g.part, g.label, g.open, g.items.length]), [
    ["database", "Databases", true, 5], ["domain", "Domains", false, 2], ["rule", "Web server rules", false, 3], ["php", "PHP", false, 3],
    ["cron", "Cron jobs", false, 2], ["link", "Files and links", false, 1], ["other", "Other notes", false, 2],
  ]);
  // Every note is in exactly one group, in the order the server gave.
  assert.equal(groups.reduce((n, g) => n + g.items.length, 0), all.length);
  assert.deepEqual(groups[0].items, [...notes.database].reverse());
  assert.deepEqual(page.groupNotes([], () => "other"), []);
  assert.deepEqual(page.groupNotes(["x"], () => "cron").map((g) => g.part), ["cron"]);
});
