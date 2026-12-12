// The admin's recent moves (move-history.ts): which of the server's recent
// website jobs are moves, each one's line in plain words, what the page says
// about the server's limits, and which websites of the Websites list are
// being moved in. Synthetic jobs only; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const queueURL = moduleURL(read("./move-queue.ts"));
const pageURL = moduleURL(read("./move-page.ts"));
const h = await import(moduleURL(read("./move-history.ts").replace('"./move-queue"', JSON.stringify(queueURL)).replace('"./move-page"', JSON.stringify(pageURL))));
const { restartWhat } = await import(queueURL);

const hex = (n) => n.toString(16).padStart(32, "0");
const titles = [
  ["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"], ["web", "Put the site live with PHP"],
  ["files", "Copy the website's files"], ["database", "Copy the databases"], ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"],
  ["verify", "Compare the copy with the old site"], ["key", "Remove the migration key from the old server"],
];
// The migration's ten steps: the first `done` done, the next `now`, the rest pending.
const steps = (done, now = "running", rest = "pending") => titles.map(([name, title], i) => ({ name, title, state: i < done ? "done" : i === done ? now : rest, message: "", technical: "", started_at: "", finished_at: "" }));
// A failure saves "failed" with the later steps skipped, then its key step
// runs (migrate.go removeKey): once it has ended, the move holds nothing.
const failedSteps = () => steps(4, "failed", "skipped").map((s) => s.name === "key" ? { ...s, state: "done" } : s);
const record = (change = {}) => ({
  source: "e".repeat(32), source_host: "old.example.com", source_user: "alpha", tier: "", php_source: "ea-php81", wordpress: true, databases: [], database_users: [], tables: [], notes: [],
  verify: null, gate: "closed", accepted: null, address: "203.0.113.10", dns: [], key_removed: false, activity: [], certificate: null, ...change,
});
const at = (minutes) => new Date(Date.UTC(2026, 11, 12, 10, 0) + minutes * 60_000).toISOString().replace(".000", "");
const move = (n, state, change = {}) => ({
  id: hex(n), kind: "migration", domain: "shop.example.com", username: "alpha", php_version: "", state, actor: "local-operator", created_at: at(n), updated_at: at(n + 1),
  steps: state === "running" ? steps(4) : state === "succeeded" ? steps(10) : failedSteps(),
  error: state === "failed" ? { step: "files", what: "The website's files were not copied.", why: "The website's files were not copied. The old server stopped answering.", next: "Check that the old server is online, then start again.", technical: "step files: rsync exit 12" } : null,
  result: state === "succeeded" ? { url: "https://shop.example.com/", admin_url: "", wordpress_version: "", account_id: "a".repeat(32), database: "" } : null,
  migration: record(), ...change,
});
const create = (n, state = "succeeded", kind = "wordpress") => ({
  id: hex(n), kind, domain: `new${n}.example.com`, username: `new${n}`, php_version: "8.3", state, actor: "local-operator", created_at: at(n), updated_at: at(n + 1),
  steps: [{ name: "account", title: "Create the hosting account", state: state === "running" ? "running" : "done", message: "", technical: "", started_at: "", finished_at: "" }],
  error: null, result: state === "succeeded" ? { url: `https://new${n}.example.com/`, admin_url: kind === "wordpress" ? `https://new${n}.example.com/wp-admin/` : "", wordpress_version: kind === "wordpress" ? "6.9" : "", account_id: hex(1000 + n), database: "" } : null,
  migration: null,
});
// What the person reads that is the panel's own: never a word of the server's internals.
const own = (line) => [line.title, line.origin, line.label, line.detail, line.open, line.nameNote, line.problem?.next ?? ""].join(" | ");
const internal = /\bjobs?\b|\bmigrations?\b|\bkind\b/i;

test("only moves are listed, newest first, each with its own page", () => {
  const jobs = [create(1), move(2, "succeeded"), create(3, "succeeded", "php"), move(4, "failed"), create(5, "failed"), move(6, "running")];
  const lines = h.recentMoves(jobs);
  assert.deepEqual(lines.map((l) => l.id), [hex(6), hex(4), hex(2)]);
  assert.deepEqual(lines.map((l) => l.to), [`/websites/move/${hex(6)}`, `/websites/move/${hex(4)}`, `/websites/move/${hex(2)}`]);
  // The server answers newest first; a list that is not is put in order.
  assert.deepEqual(h.recentMoves([...jobs].reverse()).map((l) => l.id), [hex(6), hex(4), hex(2)]);
  // The time is when the move started, for the page to show on the reader's clock.
  assert.equal(lines[0].started, at(6));
  for (const line of lines) assert.doesNotMatch(own(line), internal, own(line));
});

test("a move still reading the old server has no domain yet, so it is named by its hosting account and says why", () => {
  const line = h.moveLine(move(7, "running", { domain: "", steps: steps(0) }));
  assert.equal(line.state, "running");
  assert.equal(line.domain, "");
  assert.equal(line.title, "Hosting account alpha");
  assert.equal(line.account, "alpha");
  assert.equal(line.origin, "From old.example.com");
  assert.equal(line.label, "Copying");
  assert.equal(line.detail, "Step 1 of 10: Read the website on the old server");
  assert.equal(line.nameNote, "Its domain shows once the website has been read.");
  assert.equal(line.tone, "info");
  assert.equal(line.open, "Open the move");
  // A move from a backup file names the file, in the server's words.
  assert.equal(h.moveLine(move(8, "running", { domain: "", steps: steps(0), migration: record({ source_host: "a cPanel backup file" }) })).origin, "From a cPanel backup file");
  // A move that stopped before the domain was read says that instead.
  assert.equal(h.moveLine(move(9, "failed", { domain: "" })).nameNote, "It stopped before the website's domain was read.");
});

test("a running move with its domain says which step of how many it is at", () => {
  const line = h.moveLine(move(10, "running"));
  assert.equal(line.title, "shop.example.com");
  assert.equal(line.origin, "From old.example.com, hosting account alpha");
  assert.equal(line.detail, "Step 5 of 10: Copy the website's files");
  assert.equal(line.nameNote, "");
  assert.equal(line.problem, undefined);
  assert.equal(line.accountId, "");
  assert.ok(h.underWay(line));
});

test("a copied move says what it waits for; marked ready, it waits for the DNS change only", () => {
  const closed = h.moveLine(move(11, "succeeded"));
  assert.deepEqual([closed.state, closed.label, closed.detail, closed.tone, closed.open], ["copied", "Copied", "Next: check the differences with the old website.", "success", "Its last steps"]);
  assert.equal(closed.accountId, "a".repeat(32));
  assert.ok(!h.underWay(closed));
  assert.equal(h.moveLine(move(12, "succeeded", { migration: record({ gate: "open" }) })).detail, "Next: mark it ready for Cutover.");
  const ready = h.moveLine(move(13, "succeeded", { migration: record({ gate: "ready" }) }));
  assert.deepEqual([ready.state, ready.label, ready.detail, ready.open], ["ready", "Ready for Cutover", "Next: change the domain's DNS records.", "Open the move"]);
});

test("a copied move whose last step still runs is finishing; one being compared again is comparing", () => {
  const finishing = h.moveLine(move(14, "succeeded", { steps: steps(9) }));
  assert.deepEqual([finishing.state, finishing.label, finishing.detail, finishing.tone], ["finishing", "Finishing", "Copied. Its last step removes the move's key from the old server.", "info"]);
  assert.ok(h.underWay(finishing));
  const file = h.moveLine(move(15, "succeeded", { steps: steps(9, "pending"), migration: record({ source_host: "a cPanel backup file" }) }));
  assert.equal(file.detail, "Copied. Its last step deletes the uploaded backup file.");
  // The comparison runs before the key step (migrate.go saves "succeeded" first).
  const comparing = h.moveLine(move(16, "succeeded", { steps: steps(8) }));
  assert.deepEqual([comparing.state, comparing.label, comparing.detail], ["comparing", "Comparing", "Comparing the copy with the old website."]);
  // Compare again on a copied move.
  assert.equal(h.moveLine(move(17, "succeeded", { migration: record({ verify: { running: true, ran: false, cutover_allowed: false, verdict: "", pages_compared: 0, pages_pass: 0, pages_warn: 0, pages_fail: 0, probes_pass: 0, probes_fail: 0, problems: [], lines: [], finished_at: "", why: "", next: "" } }) })).state, "comparing");
});

test("a failed move says what happened, why and the next step, with its ids under Technical details", () => {
  const line = h.moveLine(move(18, "failed"));
  assert.deepEqual([line.state, line.label, line.tone, line.open, line.detail], ["failed", "Failed", "danger", "See what happened", ""]);
  // The why's first sentence repeats the heading, so it is said once.
  assert.deepEqual(line.problem, { what: "The website's files were not copied.", why: "The old server stopped answering.", next: "Check that the old server is online, then start again.", technical: `step files: rsync exit 12\nJob: ${hex(18)}` });
  // A failure the server did not explain still says what and what next.
  const bare = h.moveLine(move(19, "failed", { error: null }));
  assert.deepEqual(bare.problem, { what: "The website was not moved.", why: "", next: "Start again from Move a website here.", technical: `Job: ${hex(19)}` });
  // A failed move whose key step still runs holds the server, and says so.
  const removing = h.moveLine(move(20, "failed", { steps: steps(4, "failed", "skipped").map((s) => s.name === "key" ? { ...s, state: "running" } : s) }));
  assert.equal(removing.detail, "The server is still removing its key from the old server.");
  assert.ok(h.underWay(removing));
  // A move from a backup file has no key: its last step deletes the file.
  const deleting = h.moveLine(move(22, "failed", { steps: steps(4, "failed", "skipped"), migration: record({ source_host: "a cPanel backup file" }) }));
  assert.equal(deleting.detail, "The server is still deleting the uploaded backup file.");
});

test("a move the panel's restart cut short is stopped, not failed, told as a move", () => {
  const line = h.moveLine(move(21, "failed", { error: { step: "files", what: restartWhat, why: "The panel stopped before the job finished, so it does not know how far the last step got.", next: "Check Websites and Accounts, remove what was left, then create it again.", technical: "job was running when the panel stopped; nothing was undone" } }));
  assert.deepEqual([line.state, line.label, line.tone], ["stopped", "Stopped", "warning"]);
  // The server's restart words are the same for every website job ("being
  // created", "the job", "create it again"): the list says them for a move.
  assert.equal(line.problem.what, "The panel restarted while this website was being moved.");
  assert.equal(line.problem.why, "The panel stopped before the move ended, so it does not know how far the last step got.");
  assert.equal(line.problem.next, "Check Websites and Accounts, remove what was left, then start the move again.");
  // The server's own words stay under Technical details, with the ids.
  assert.equal(line.problem.technical, `Step: files\nJob: ${hex(21)}\njob was running when the panel stopped; nothing was undone`);
});

test("the server makes one website at a time, and the page says so while it is busy", () => {
  assert.equal(h.serverBusy([move(1, "succeeded"), create(2)]), false);
  assert.equal(h.slotNote([move(1, "succeeded"), create(2)]), "");
  assert.equal(h.serverBusy([move(3, "running")]), true);
  assert.equal(h.slotNote([move(3, "running")]), "This server moves or creates one website at a time, so a new move can start once this one has ended.");
  assert.equal(h.serverBusy([create(4, "running")]), true);
  assert.equal(h.slotNote([create(4, "running"), move(3, "succeeded")]), "A website is being created on this server right now. It makes one website at a time, so a new move can start once that has ended.");
  // A comparison run again does not hold the server, but the page still reads again until it ends.
  const comparing = move(5, "succeeded", { migration: record({ verify: { running: true, ran: false, cutover_allowed: false, verdict: "", pages_compared: 0, pages_pass: 0, pages_warn: 0, pages_fail: 0, probes_pass: 0, probes_fail: 0, problems: [], lines: [], finished_at: "", why: "", next: "" } }) });
  assert.equal(h.serverBusy([comparing]), true);
  assert.equal(h.slotNote([comparing]), "");
  // The move that holds the server, for the note's link: a running copy, or a
  // copied move still comparing or ending its last step; never a creation.
  assert.equal(h.slotMove([move(3, "running"), move(1, "succeeded")])?.id, hex(3));
  assert.equal(h.slotMove([move(6, "succeeded", { steps: steps(8) })])?.id, hex(6));
  assert.equal(h.slotMove([create(4, "running")]), undefined);
  assert.equal(h.slotMove([comparing]), undefined);
});

test("the list says it is the server's recent ones, not every move ever made", () => {
  assert.equal(h.listedJobs, 20);
  const lead = h.historyLead();
  assert.match(lead, /20 most recent websites created or moved on this server/);
  assert.match(lead, /older move is not listed/);
  assert.doesNotMatch(lead, internal);
  // Fewer than 20 answered: nothing older was left out.
  assert.deepEqual(h.emptyHistory(0), { title: "No recent moves", text: "Moves you start below are listed here while they run and after they end." });
  assert.deepEqual(h.emptyHistory(7), h.emptyHistory(0));
  // A full answer of other websites: an older move may exist.
  assert.deepEqual(h.emptyHistory(20), { title: "No recent moves", text: "None of the 20 most recent websites created or moved on this server was a move; an older move is not listed. Moves you start below are listed here." });
});

test("a read that failed says what, why and what next, in the panel's words", () => {
  const p = h.historyReadProblem({ what: "Recent website setups could not be loaded.", why: "Website creation is not set up on this server", next: "Try again in a minute. The setup keeps running on the server.", technical: "GET /api/v1/websites/jobs returned HTTP 503 (Service Unavailable)", status: 503 });
  assert.equal(p.what, "The recent moves could not be read.");
  assert.equal(p.why, "Website creation is not set up on this server");
  assert.equal(p.next, "Press Try again in a moment. A move that is running goes on on the server, and you can still start a move below.");
  assert.equal(p.technical, "GET /api/v1/websites/jobs returned HTTP 503 (Service Unavailable)");
  assert.equal(p.status, 503);
  const signedOut = h.historyReadProblem({ what: "x", why: "Your sign-in has ended.", next: "x", technical: "t", status: 401 });
  assert.equal(signedOut.next, "Sign in again. A move that is running goes on on the server.");
  const websites = h.movesReadProblem({ what: "x", why: "The panel could not reach its server.", next: "x", technical: "GET /api/v1/websites/jobs: network error", status: 0 });
  assert.deepEqual([websites.what, websites.why, websites.next], ["Moves in progress could not be read.", "The panel could not reach its server.", "Press Try again. Every website is still listed; only the mark on a website being moved here is missing."]);
  for (const words of [p.what, p.next, signedOut.next, websites.what, websites.next]) assert.doesNotMatch(words, internal);
});

test("on the Websites list, a website being moved in is marked on its row, and a move with no row yet is said above the table", () => {
  const sites = [{ account_id: "a".repeat(32), domain: "shop.example.com" }, { account_id: "b".repeat(32), domain: "blog.example.com" }];
  const jobs = [
    move(30, "running", { domain: "", steps: steps(0), username: "gamma", migration: record({ source_user: "gamma" }) }),
    move(29, "succeeded"),
    // An older move of the same website: the newest one speaks for it.
    move(28, "failed", { result: null }),
    move(27, "succeeded", { domain: "blog.example.com", result: { url: "https://blog.example.com/", admin_url: "", wordpress_version: "", account_id: "b".repeat(32), database: "" }, migration: record({ gate: "ready" }) }),
    create(26),
  ];
  const into = h.movesIntoWebsites(sites, jobs);
  // The copied move waits for Cutover: its website is still being moved in.
  assert.deepEqual([...into.rows.keys()], ["a".repeat(32)]);
  const row = into.rows.get("a".repeat(32));
  assert.equal(row.id, hex(29));
  assert.equal(h.rowMoveText(row), "Being moved here. Next: check the differences with the old website.");
  // Marked ready: the panel's part is done, so the row is not marked.
  assert.equal(into.rows.has("b".repeat(32)), false);
  // The running move has no row yet: one line above the table, not a made-up row.
  assert.deepEqual(into.arriving.map((l) => l.id), [hex(30)]);
  assert.equal(h.arrivingText(into.arriving[0]), "Moving hosting account gamma here from old.example.com: step 1 of 10. It is listed below once it is copied.");
  assert.equal(h.arrivingText(h.moveLine(move(31, "running"))), "Moving shop.example.com here from old.example.com: step 5 of 10. It is listed below once it is copied.");
  // Finishing and comparing moves mark their row in their own words.
  assert.equal(h.rowMoveText(h.moveLine(move(32, "succeeded", { steps: steps(9) }))), "Being moved here. Copied; its last step is running.");
  assert.equal(h.rowMoveText(h.moveLine(move(33, "succeeded", { steps: steps(8) }))), "Being moved here. Comparing the copy with the old website.");
  // A failed move is not a website being moved in, and makes no line above the table.
  const failedOnly = h.movesIntoWebsites(sites, [move(34, "failed")]);
  assert.equal(failedOnly.rows.size, 0);
  assert.equal(failedOnly.arriving.length, 0);
  // Website creations are not moves.
  assert.equal(h.movesIntoWebsites(sites, [create(35, "running")]).arriving.length, 0);
});
