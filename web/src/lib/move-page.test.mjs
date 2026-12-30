// What the Move a website here pages say from the server's answers: the steps, the comparison in plain words, a move's status line, a stopped move, a problem said once, folded Steps and notes by part; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const page = await import(moduleURL(readFileSync(new URL("./move-page.ts", import.meta.url), "utf8")));
// migration-api.ts, its imports from data URLs as wordpress-api.test.mjs loads it: the move's own read.
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const recordURL = moduleURL(read("./migration-record.ts"));
const wordpressURL = moduleURL(read("./wordpress-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./migration-record"', JSON.stringify(recordURL)));
const phpURL = moduleURL(read("./migration-php.ts"));
const withPhp = (source) => source.replaceAll('"./migration-php"', JSON.stringify(phpURL));
const archiveURL = moduleURL(withPhp(read("./migration-archive.ts")).replaceAll('"./format"', JSON.stringify(moduleURL(read("./format.ts")))));
const serverURL = moduleURL(withPhp(read("./migration-server.ts")));
const api = await import(moduleURL(withPhp(read("./migration-api.ts")).replace('"./wordpress-api"', JSON.stringify(wordpressURL)).replaceAll('"./migration-archive"', JSON.stringify(archiveURL)).replaceAll('"./migration-server"', JSON.stringify(serverURL))));

const verify = (change = {}) => ({
  running: false, ran: true, cutover_allowed: true, verdict: "CUTOVER ALLOWED: every compared page and closed URL matches the old site",
  pages_compared: 12, pages_pass: 12, pages_warn: 0, pages_fail: 0, probes_pass: 2, probes_fail: 0, pages_timed_out: 0, probes_timed_out: 0, problems: [], lines: [], finished_at: "2026-12-01T10:00:00Z", why: "", next: "", ...change,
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
  assert.deepEqual(page.comparisonResult(verify(), "closed"), { tone: "warning", title: "The pages match, but cutover waits for the notes below.", counts: "12 pages compared, 2 closed URLs checked" });
  assert.deepEqual(page.comparisonResult(verify({ cutover_allowed: false, verdict: "CUTOVER LOCKED: 3 failed check(s)", pages_pass: 10, pages_fail: 2, probes_pass: 1, probes_fail: 1 }), "closed"),
    { tone: "warning", title: "2 pages and 1 closed URL differ from the old website.", counts: "12 pages compared, 2 closed URLs checked" });
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_fail: 1, pages_pass: 11, probes_pass: 0, probes_fail: 0 }), "closed").title, "1 page differs from the old website.");
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_warn: 1, pages_pass: 11 }), "closed").title, "1 page to check by hand.");
  // A page that did not answer in time was not compared, so it does not "differ".
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_compared: 3, pages_pass: 3, pages_fail: 7, pages_timed_out: 7 }), "closed").title, "7 pages did not answer in time and were not compared.");
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, probes_pass: 1, probes_fail: 1, probes_timed_out: 1 }), "closed").title, "1 closed URL did not answer in time and was not compared.");
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false, pages_pass: 9, pages_fail: 3, pages_timed_out: 1 }), "closed").title, "2 pages differ from the old website. 1 page did not answer in time and was not compared.");
  // A warning that is not a page (a cut-short crawl) still keeps the gate shut, and says so.
  assert.equal(page.comparisonResult(verify({ cutover_allowed: false }), "closed").title, "Some checks need a look before cutover.");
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
  // A copied move whose steps have all ended (one still running its last steps is below).
  const copied = { ...running, state: "succeeded", steps: [step("source", "done"), step("files", "done"), step("verify", "done")] };
  assert.equal(page.moveStatus(copied, "ready"), "Next: change the domain's DNS records.");
  assert.equal(page.moveStatus(copied, "open"), "Next: mark it ready for cutover.");
  assert.equal(page.moveStatus(copied, "accepted"), "Next: mark it ready for cutover.");
  assert.equal(page.moveStatus(copied, "closed"), "Next: check the differences with the old website.");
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
  assert.deepEqual(Object.fromEntries(Object.entries(page.gateBadge).map(([k, v]) => [k, v.label])), { closed: "Cutover locked", open: "Cutover allowed", accepted: "Cutover allowed", ready: "Ready for cutover" });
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

// The codes and words are the server's: migrationAccountsError (internal/api/migrations.go) and StartMigration (internal/wizard/migrate.go).
test("only a missing WHM login asks to sign in again, and only a 404 ends the connection", () => {
  const error = (status, detail = "", problem = {}) => ({ status, detail, problem });
  const lost = "This panel no longer holds the WHM login for that connection: it keeps it in memory only, and the panel restarted. Sign in to WHM again, then start the move.";
  assert.ok(read("../../../internal/wizard/migrate.go").includes(lost), "the server's own words");
  assert.ok(page.needsWHMLogin(error(422, "This panel no longer holds the WHM login for this connection.", { code: "signed_out" })), "the list says it with its code");
  assert.ok(page.needsWHMLogin(error(409, lost)), "a refused start in its text");
  for (const other of [error(422, lost), error(409, "This server already has an account named alpha."), error(422, "", { code: "changed" }), error(401), error(404), new Error("x"), undefined, null, "x"]) assert.equal(page.needsWHMLogin(other), false);
  assert.deepEqual(page.signInProblem({ what: "The move was not started.", why: lost, next: "Do what the message says, then press Try again." }),
    { what: "The move was not started.", why: "This panel no longer holds the WHM login for that connection: it keeps it in memory only, and the panel restarted.", next: "Sign in to WHM again, then start the move." });
  assert.deepEqual(page.signInProblem({ why: "Refused.", next: "Sign in to WHM again." }), { why: "Refused.", next: "Sign in to WHM again." });
  assert.ok(page.connectionOver(error(404)));
  for (const other of [error(422), error(503), error(0), undefined]) assert.equal(page.connectionOver(other), false);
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
      "The site's other domains (shop-old.example.com, shop.example.net) were not added; this version moves the main domain. Add them on the website's Domains and SSL tab.",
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
      "A scheduled job calls a program path from cPanel (such as /usr/local/bin/php or /opt/cpanel). It was copied as it is; change the path on the website's Cron jobs tab.",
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

// ---- A copied move whose website is not here any more --------------------------

// GET /api/v1/websites/jobs/{id} answers { job } with the whole wizard.Job
// (internal/api wordpress.go get-website-job): removed_at and
// delete_revision ride along (job.go, both omitempty), and the panel's job
// reader drops them. getMigrationJob keeps them with withMoveExtras.
const copiedJob = (change = {}) => ({
  id: "3".repeat(32), kind: "migration", domain: "shop.example.com", username: "shopuser", state: "succeeded", error: null,
  result: { url: "http://shop.example.com/", admin_url: "", wordpress_version: "", account_id: "a".repeat(32) },
  steps: [step("files", "done"), step("verify", "done"), step("key", "done")], ...change,
});

test("a move's page keeps when its website was deleted, and the revision a delete was asked at", () => {
  const job = copiedJob();
  const raw = (change) => ({ job: { ...job, ...change } });
  assert.deepEqual(api.withMoveExtras(raw({ removed_at: "2026-12-10T15:04:00Z", delete_revision: 9 }), job), { ...job, removed_at: "2026-12-10T15:04:00Z", delete_revision: 9 });
  // Left out (omitempty), they read as not deleted and no delete asked.
  assert.deepEqual(api.withMoveExtras(raw({}), job), { ...job, removed_at: "", delete_revision: 0 });
  // A value that is not a date or a revision, or another job's, reads as none.
  for (const bad of [{ removed_at: "yesterday", delete_revision: -1 }, { removed_at: 7, delete_revision: "9" }, { removed_at: "x".repeat(80), delete_revision: 1.5 }]) {
    assert.deepEqual(api.withMoveExtras(raw(bad), job), { ...job, removed_at: "", delete_revision: 0 }, JSON.stringify(bad));
  }
  assert.deepEqual(api.withMoveExtras({ job: { ...job, id: "4".repeat(32), removed_at: "2026-12-10T15:04:00Z" } }, job), { ...job, removed_at: "", delete_revision: 0 });
  assert.deepEqual(api.withMoveExtras(undefined, job), { ...job, removed_at: "", delete_revision: 0 });
});

// The whole job as the Go handlers send it (job.go Job, migrate.go Migration), for the reads below.
const wholeJob = (change = {}) => ({
  ...copiedJob(), php_version: "8.2", actor: "admin", created_at: "2026-12-01T10:00:00Z", updated_at: "2026-12-01T10:30:00Z",
  migration: { source: "e".repeat(32), source_host: "old.example.com", source_user: "shopuser", tier: "standard", php_source: "ea-php82", wordpress: true, databases: [], database_users: [], tables: [], notes: [],
    verify: verify(), gate: "open", accepted: null, address: "203.0.113.10", dns: [], key_removed: true, activity: [], certificate: null },
  ...change,
});
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the move's own read and each Cutover answer keep removed_at and delete_revision", async () => {
  const id = "3".repeat(32);
  const asked = [];
  await withFetch(async (url, options = {}) => {
    asked.push(`${options.method ?? "GET"} ${url}`);
    if (url === "/api/v1/session") return json({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-12T00:00:00Z" });
    if (url === `/api/v1/websites/jobs/${id}`) return json({ job: wholeJob({ removed_at: "2026-12-10T15:04:00Z", delete_revision: 9 }) });
    if (url === `/api/v1/websites/migrations/${id}/verify`) return json({ job: wholeJob({ delete_revision: 4 }) });
    return json({ title: "Not Found", status: 404, detail: "no" }, 404);
  }, async () => {
    const job = await api.getMigrationJob(id);
    assert.equal(job.removed_at, "2026-12-10T15:04:00Z");
    assert.equal(job.delete_revision, 9);
    assert.equal(job.migration.gate, "open");
    const compared = await api.verifyMigration(id);
    assert.equal(compared.removed_at, "");
    assert.equal(compared.delete_revision, 4);
  });
  assert.deepEqual(asked, [`GET /api/v1/websites/jobs/${id}`, "GET /api/v1/session", `POST /api/v1/websites/migrations/${id}/verify`]);
  // A website's setup is not a move; a bad id sends nothing; a read that fails says it is the move's.
  await withFetch(async () => json({ job: { ...wholeJob(), kind: "php", migration: undefined } }), async () => {
    await assert.rejects(api.getMigrationJob(id), (e) => e.status === 404 && e.message === "This move was not found.");
  });
  await withFetch(async () => { throw new Error("must not be called"); }, async () => {
    await assert.rejects(api.getMigrationJob("not-an-id"), (e) => e.status === 404 && e.technical.includes("nothing was sent"));
  });
  await withFetch(async () => json({ title: "Service Unavailable", status: 503, detail: "Website creation is not set up on this server" }, 503), async () => {
    await assert.rejects(api.getMigrationJob(id), (e) => e.status === 503 && e.message === "The move's progress could not be loaded." && e.detail === "Website creation is not set up on this server");
  });
  await withFetch(async () => json({ job: { id } }), async () => {
    await assert.rejects(api.getMigrationJob(id), (e) => e.status === 0 && e.message === "The move's progress could not be loaded." && /did not match/.test(e.technical));
  });
});

// migrate.go migrationJob refuses compare again, accept and ready (409) for
// a job with removed_at. A partly deleted website (websites.go
// partlyDeletedWebsite: its hosting account is gone, some of its databases
// or database users are still here) keeps no removed_at, so the server would take them; the website's
// own read says it, and only a job a delete was asked for can be one.
test("a copied move whose website was deleted, or partly deleted, is told apart", () => {
  const removed = copiedJob({ removed_at: "2026-12-10T15:04:00Z", delete_revision: 9 });
  const asked = copiedJob({ removed_at: "", delete_revision: 9 });
  assert.equal(page.websiteGone(removed), "removed");
  assert.equal(page.websiteGone(removed, { state: "active" }), "removed", "removed_at is the server's own record");
  assert.equal(page.websiteGone(asked, { state: "partly_deleted" }), "partly");
  assert.equal(page.websiteGone(asked, { state: "active" }), undefined, "a delete was refused or is still under way: the website is here");
  assert.equal(page.websiteGone(asked), undefined, "not read (yet, or the read failed)");
  assert.equal(page.websiteGone(copiedJob({ removed_at: "", delete_revision: 0 }), { state: "partly_deleted" }), undefined, "partly deleted needs a delete asked for");
  assert.equal(page.websiteGone(copiedJob()), undefined, "a job read without its extras");
  assert.equal(page.websiteGone({ ...removed, state: "failed" }), undefined);
  // The page reads the website only for a copied move a delete was asked for.
  assert.equal(page.readsWebsite(asked), true);
  assert.equal(page.readsWebsite(removed), false);
  assert.equal(page.readsWebsite(copiedJob({ removed_at: "", delete_revision: 0 })), false);
  assert.equal(page.readsWebsite(copiedJob()), false);
  assert.equal(page.readsWebsite({ ...asked, result: null }), false);
  assert.equal(page.readsWebsite({ ...asked, state: "running" }), false);
});

test("a move whose website is gone says what happened, why its last steps are gone, and what to do next", () => {
  const removed = page.goneNotice("removed", copiedJob({ removed_at: "2026-12-10T15:04:00Z", delete_revision: 9 }));
  // The recent moves list's own words (move-history.ts moveLine) for the label and the line.
  assert.equal(removed.label, "Website deleted");
  assert.equal(removed.tone, "neutral");
  assert.equal(removed.status, "The website was deleted from this server after the move, so its last steps no longer apply.");
  assert.equal(removed.what, "The website was deleted from this server.");
  assert.match(removed.why, /Compare again, Accept the differences and Mark ready for cutover/);
  assert.match(removed.why, /refuses them/);
  assert.equal(removed.next, "If you still want the website here, start a new move.");
  assert.equal(removed.technical, `Job: ${"3".repeat(32)}\nWebsite deleted at 2026-12-10T15:04:00Z\nPOST /api/v1/websites/migrations/${"3".repeat(32)}/verify, accept and ready answer 409 for this move`);
  const partly = page.goneNotice("partly", copiedJob({ removed_at: "", delete_revision: 9 }));
  assert.equal(partly.label, "Partly deleted");
  assert.equal(partly.tone, "danger");
  assert.equal(partly.status, "The website was partly deleted from this server after the move, so its last steps no longer apply.");
  assert.equal(partly.what, "The website was partly deleted from this server.");
  assert.match(partly.why, /hosting account is gone/);
  // A partly deleted website may have nothing left: a delete whose removal
  // record was not saved, or whose account step was unsure, lists it the
  // same way (remove.go), so the words do not say something is left.
  assert.match(partly.why, /some of its databases or database users may still be on this server/);
  assert.match(partly.next, /^Delete it again on the website's page to remove the rest\./);
  assert.match(partly.next, /start a new move/);
  assert.equal(partly.technical, `Job: ${"3".repeat(32)}\nHosting account ${"a".repeat(32)}: partly_deleted, delete asked at revision 9`);
  for (const n of [removed, partly]) for (const words of [n.status, n.what, n.why, n.next]) assert.doesNotMatch(words, /\bmigration\b|\bjob\b|\bsite\b|\bbroker\b|\baccount service\b|\bpanel helper\b/i, words);
});

test("the route of a move whose website is gone says Cutover no longer applies", () => {
  const route = (job, gone) => page.moveRoute(job, { source_host: "old.example.com", gate: "open", verify: verify() }, gone).map((p) => `${p.key}:${p.state}:${p.detail}`);
  const job = copiedJob();
  assert.deepEqual(route(job, "removed").slice(1), ["copy:done:Done", "compare:done:12/12 pages · 2/2 closed URLs", "cutover:none:Website deleted"]);
  assert.deepEqual(route(job, "partly").at(-1), "cutover:none:Partly deleted");
  assert.deepEqual(route(job).at(-1), "cutover:current:Mark it ready");
  // A comparison that found differences is not "waiting for you" once the
  // website is gone: nothing on it can be done any more. Its numbers stay.
  const differed = (gone, v = verify({ cutover_allowed: false, pages_pass: 10, pages_fail: 2 })) =>
    page.moveRoute(job, { source_host: "old.example.com", gate: "closed", verify: v }, gone).map((p) => `${p.key}:${p.state}:${p.detail}`).slice(2);
  assert.deepEqual(differed("removed"), ["compare:none:10/12 pages · 2/2 closed URLs", "cutover:none:Website deleted"]);
  assert.deepEqual(differed("partly"), ["compare:none:10/12 pages · 2/2 closed URLs", "cutover:none:Partly deleted"]);
  assert.deepEqual(differed("removed", null), ["compare:none:Not yet", "cutover:none:Website deleted"]);
  assert.deepEqual(differed(), ["compare:locked:10/12 pages · 2/2 closed URLs", "cutover:locked:Locked"]);
});

// ---- A copied move still running its own last steps -------------------------------

// migrate.go executeMigration saves "succeeded" once the website is copied,
// then runs verifyStep (the comparison, up to 30 minutes) and removeKey (the
// key, or the uploaded backup file). A restart ends a step left pending or
// running (migrate.go closedAfterRestart), so on a copied move such a step
// is the move's own run, still live.
test("a copied move whose comparison or key step still runs is finishing, and says which", () => {
  const job = (verifyState, keyState, change = {}) => copiedJob({ steps: [step("files", "done"), step("verify", verifyState), step("key", keyState)], ...change });
  assert.equal(page.finishingStep(job("running", "pending")), "compare");
  assert.equal(page.finishingStep(job("pending", "pending")), "compare", "saved as succeeded, the comparison not begun yet");
  assert.equal(page.finishingStep(job("done", "pending")), "key", "between the two steps");
  assert.equal(page.finishingStep(job("failed", "running")), "key", "a comparison that could not run, then the key");
  assert.equal(page.finishingStep(job("done", "running")), "key");
  assert.equal(page.finishingStep(job("done", "done")), undefined);
  assert.equal(page.finishingStep(job("done", "failed")), undefined);
  assert.equal(page.finishingStep(job("running", "pending", { state: "running" })), undefined, "a move still copying is not copied yet");
  assert.equal(page.finishingStep(job("failed", "skipped", { state: "failed" })), undefined);

  const compare = "Copied. Comparing the copy with the old website; then the move removes its key from the old server.";
  assert.equal(page.moveStatus(job("running", "pending"), "closed"), compare);
  assert.equal(page.moveStatus(job("done", "running"), "open"), "Copied. Its last step removes the move's key from the old server.");
  // A cPanel backup file has no key: its last step deletes the uploaded file (migrate.go removeKey, ViaArchive).
  assert.equal(page.moveStatus(job("done", "running"), "open", true), "Copied. Its last step deletes the uploaded backup file.");
  assert.equal(page.moveStatus(job("running", "pending"), "closed", true), "Copied. Comparing the copy with the old website; then the move deletes the uploaded backup file.");
  // In place of the buttons: why they are not there, and when they come.
  assert.equal(page.finishingNote, "The move is still finishing its last steps. Compare again, Accept the differences and Mark ready for cutover come once every step has ended; this page shows them by itself.");
  // Once every step has ended, the next step is the person's again.
  assert.equal(page.moveStatus(job("done", "done"), "open"), "Next: mark it ready for cutover.");

  // The comparison says it runs while the move's own comparison step runs (Verify is saved only when it ends).
  assert.equal(page.comparisonResult(null, "closed", true).title, "Comparing the copy with the old website…");
  assert.equal(page.comparisonResult(verify(), "open", true).title, "Comparing the copy with the old website…");
  assert.equal(page.comparisonResult(verify(), "open", false).title, "The copy matches the old website.");

  // Cutover is not lit as the next thing to do while the move finishes.
  const route = (j, m) => page.moveRoute(j, { source_host: "old.example.com", gate: "closed", verify: null, ...m }).map((p) => `${p.key}:${p.state}:${p.detail}`);
  assert.deepEqual(route(job("running", "pending")).slice(2), ["compare:current:Comparing…", "cutover:next:"]);
  assert.deepEqual(route(job("done", "running"), { gate: "open", verify: verify() }).slice(2), ["compare:done:12/12 pages · 2/2 closed URLs", "cutover:next:"]);
  assert.deepEqual(route(job("done", "done"), { gate: "open", verify: verify() }).at(-1), "cutover:current:Mark it ready");

  // Its live step is not "cut short": Steps show it as running, at its place.
  assert.equal(page.stepsEnded(job("running", "pending")), false);
  assert.equal(page.stepsEnded(job("done", "running")), false);
  assert.equal(page.stepsEnded(job("done", "done")), true);
  assert.equal(page.stepsEnded(job("done", "done", { migration: { verify: verify({ running: true }) } })), false, "a comparison asked for with Compare again");
  assert.equal(page.stepsEnded(job("running", "pending", { state: "running" })), false);
  assert.equal(page.stepsEnded(job("failed", "skipped", { state: "failed" })), true);
  // A failed move is saved as failed, then removes its key (migrate.go
  // executeMigration: fail, then removeKey, up to 3 minutes): that step is
  // live, not cut short. A restart closes every open step of a move that is
  // not running (closedAfterRestart), so an open step is always live.
  assert.equal(page.stepsEnded(job("failed", "running", { state: "failed" })), false);
  assert.equal(page.stepsEnded(job("skipped", "running", { state: "failed" })), false);
  assert.equal(page.stepsEnded(job("skipped", "done", { state: "failed" })), true);
  // Nothing runs between the two steps for a moment: the page reads again by itself.
  assert.equal(page.rereadSoon(job("done", "pending")), true);
  assert.equal(page.rereadSoon(job("pending", "pending")), true);
  assert.equal(page.rereadSoon(job("done", "running")), false, "a running step keeps the page reading already");

  // While the move finishes, its comparison waits for nothing from the
  // person yet: not begun, or red with the key step still running, it is
  // not "waiting for you" (locked), since no action is offered.
  const finishingRoute = (j, v) => page.moveRoute(j, { source_host: "old.example.com", gate: "closed", verify: v }).map((p) => `${p.key}:${p.state}:${p.detail}`).slice(2);
  assert.deepEqual(finishingRoute(job("pending", "pending"), null), ["compare:next:Not yet", "cutover:next:"]);
  const red = verify({ cutover_allowed: false, pages_pass: 10, pages_fail: 2 });
  assert.deepEqual(finishingRoute(job("done", "running"), red), ["compare:next:10/12 pages · 2/2 closed URLs", "cutover:next:"]);
  assert.deepEqual(finishingRoute(job("done", "done"), red), ["compare:locked:10/12 pages · 2/2 closed URLs", "cutover:locked:Locked"], "once every step ended, it waits for the person");
  assert.equal(page.rereadSoon(job("done", "done")), false);
});

test("the move key has one name under its step", () => {
  const api = readFileSync(new URL("./migration-api.ts", import.meta.url), "utf8");
  assert.ok(api.includes('"The move key was not removed."'));
  const wizard = readFileSync(new URL("../../../internal/wizard/migrate.go", import.meta.url), "utf8");
  assert.doesNotMatch(wizard, /(accepts|deleted) the migration key|The migration key could not be removed/);
});

test("a copied move says what it put on this server, and what stayed", () => {
  const cron = (state) => [{ name: "files", state: "done" }, { name: "cron", state }];
  assert.equal(page.copiedLine([], cron("done")), "Files and cron jobs. Email and DNS are not copied.");
  assert.equal(page.copiedLine(["shop_wp"], cron("done")), "Files, cron jobs and 1 database (shop_wp). Email and DNS are not copied.");
  assert.equal(page.copiedLine(["shop_wp", "shop_log"], cron("done")), "Files, cron jobs and 2 databases (shop_wp, shop_log). Email and DNS are not copied.");
  // A CyberPanel backup holds none, and an account can have none.
  assert.equal(page.copiedLine(["shop_wp"], cron("skipped")), "Files and 1 database (shop_wp). No cron jobs were copied. Email and DNS are not copied.");
  assert.equal(page.copiedLine([], []), "Files. No cron jobs were copied. Email and DNS are not copied.");
});
