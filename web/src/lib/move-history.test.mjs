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
const sitesURL = moduleURL(read("./sites-api.ts"));
const api = await import(moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL))));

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
  assert.match(h.moveLine(move(9, "succeeded", { steps: steps(9, "pending"), migration: record({ source_host: "a DirectAdmin backup file" }) })).detail, /uploaded backup file/);
  assert.match(h.moveLine(move(9, "succeeded", { steps: steps(9, "pending"), migration: record({ source_host: "a CyberPanel backup file" }) })).detail, /uploaded backup file/);
  // A move that stopped before the domain was read says that instead.
  assert.equal(h.moveLine(move(9, "failed", { domain: "" })).nameNote, "It stopped before the website's domain was read.");
});

test("a running move with its domain says which step of how many it is at", () => {
  const line = h.moveLine(move(10, "running"));
  assert.equal(line.title, "shop.example.com");
  // The hosting account is the one the move makes here (it keeps the old account's name).
  assert.equal(line.origin, "From old.example.com into hosting account alpha");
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
  // The 20 are the server's newest attempts of every kind, failed ones and
  // websites deleted since included (job.go maxListed), not 20 websites.
  assert.equal(lead, "Moves under way and recent ones, among the server's 20 newest attempts to create or move a website (failed ones included). An older move is not listed.");
  assert.doesNotMatch(lead, internal);
  // Fewer than 20 answered: nothing older was left out.
  assert.deepEqual(h.emptyHistory(0), { title: "No recent moves", text: "Moves you start below are listed here while they run and after they end." });
  assert.deepEqual(h.emptyHistory(7), h.emptyHistory(0));
  // A full answer of other websites: an older move may exist.
  assert.deepEqual(h.emptyHistory(20), { title: "No recent moves", text: "None of the server's 20 newest attempts to create or move a website was a move, so an older move is not listed. Moves you start below are listed here." });
});

test("a read that failed says what, why and what next, in the panel's words", () => {
  const p = h.historyReadProblem({ what: "Recent website setups could not be loaded.", why: "Website creation is not set up on this server", next: "Try again in a minute. The setup keeps running on the server.", technical: "GET /api/v1/websites/jobs returned HTTP 503 (Service Unavailable)", status: 503 });
  assert.equal(p.what, "The recent moves could not be read.");
  assert.equal(p.why, "Website creation is not set up on this server");
  // The server sends 503 when website creation is not set up (internal/api
  // wordpress.go): no move can start then, so the page does not offer one.
  assert.equal(p.next, "Moves cannot start on this server until website creation is set up. The page tries again by itself; press Try again once it is.");
  assert.equal(p.technical, "GET /api/v1/websites/jobs returned HTTP 503 (Service Unavailable)");
  assert.equal(p.status, 503);
  const signedOut = h.historyReadProblem({ what: "x", why: "Your sign-in has ended.", next: "x", technical: "t", status: 401 });
  assert.equal(signedOut.next, "Sign in again. A move that is running goes on on the server.");
  // A lost connection often means the panel restarted, and a move runs
  // inside the panel (migrate.go), so a restart stops it (job.go interrupted).
  const lost = h.historyReadProblem({ what: "x", why: "The panel could not reach its server.", next: "x", technical: "GET /api/v1/websites/jobs: network error", status: 0 });
  assert.equal(lost.next, "If the panel restarted, a move that was running has stopped. Press Try again to see where each move is; the page also tries again by itself.");
  const other = h.historyReadProblem({ what: "x", why: "The server answered with an error (HTTP 500).", next: "x", technical: "t", status: 500 });
  assert.equal(other.next, "Press Try again; the page also tries again by itself. A move that is running goes on on the server.");
  for (const q of [p, lost, other]) assert.doesNotMatch(q.next, /start a move below/);
  const websites = h.movesReadProblem({ what: "x", why: "The panel could not reach its server.", next: "x", technical: "GET /api/v1/websites/jobs: network error", status: 0 });
  // The rows keep the marks their websites came with: only a move still
  // being copied, which has no row yet, is missing.
  assert.deepEqual([websites.what, websites.why, websites.next], ["Moves still being copied could not be read.", "The panel could not reach its server.", "If the panel restarted, a move that was running has stopped. Press Try again to see where it is; the page also tries again by itself. Every website is still listed."]);
  assert.equal(h.movesReadProblem({ ...websites, status: 503 }).next, "Moves cannot start on this server until website creation is set up. Every website is still listed.");
  // Each website's mark comes with the website itself; what the failed read
  // leaves out is a move still copying, which has no row yet.
  assert.equal(h.movesReadProblem({ ...websites, status: 500 }).next, "Press Try again; the page also tries again by itself. Every website is still listed; only a move that is still copying is not shown.");
  assert.equal(h.movesReadProblem({ ...websites, status: 401 }).next, "Sign in again.");
  for (const words of [p.what, p.next, signedOut.next, lost.next, other.next, websites.what, websites.next]) assert.doesNotMatch(words, internal);
});

test("after a read that failed, the page reads again by itself, less often while it keeps failing, but not after a sign-in ended", () => {
  // Never sooner than the 5 seconds it reads while a move runs; twice as long
  // after each failure (move-queue.ts readDelay), at most a minute.
  assert.deepEqual([1, 2, 3, 4, 5, 6, 9].map((n) => h.rereadDelay(0, n)), [5000, 8000, 16000, 32000, 60000, 60000, 60000]);
  assert.equal(h.rereadDelay(503, 1), 5000);
  assert.equal(h.rereadDelay(401, 1), 0);
});

// A website's own move, as the Websites list sends it (websites.go WebsiteMove).
const siteMove = (id, state, gate = "closed") => ({ job_id: id, state, gate });

test("on the Websites list, a website being moved in is marked on its row from its own move, and a move with no row yet is said above the table", () => {
  const sites = [
    { account_id: "a".repeat(32), domain: "shop.example.com", move: siteMove(hex(29), "copied") },
    { account_id: "b".repeat(32), domain: "blog.example.com", move: siteMove(hex(27), "ready", "ready") },
    { account_id: hex(1026), domain: "new26.example.com" },
  ];
  const jobs = [
    move(30, "running", { domain: "", steps: steps(0), username: "gamma", migration: record({ source_user: "gamma" }) }),
    move(29, "succeeded"),
    move(28, "failed", { result: null }),
    move(27, "succeeded", { domain: "blog.example.com", result: { url: "https://blog.example.com/", admin_url: "", wordpress_version: "", account_id: "b".repeat(32), database: "" }, migration: record({ gate: "ready" }) }),
    create(26),
  ];
  const into = h.movesIntoWebsites(sites, jobs);
  // The copied move waits for Cutover: its website is still being moved in.
  assert.deepEqual([...into.rows.keys()], ["a".repeat(32)]);
  const row = into.rows.get("a".repeat(32));
  assert.equal(row.id, hex(29));
  assert.equal(row.to, `/websites/move/${hex(29)}`);
  assert.equal(h.rowMoveText(row), "Being moved here. Next: check the differences with the old website.");
  // Marked ready: the panel's part is done, so the row is not marked.
  assert.equal(into.rows.has("b".repeat(32)), false);
  // A website made with New website carries no move.
  assert.equal(into.rows.has(hex(1026)), false);
  // The running move has no row yet: one line above the table, not a made-up row.
  assert.deepEqual(into.arriving.map((l) => l.id), [hex(30)]);
  assert.equal(h.arrivingText(into.arriving[0]), "Moving hosting account gamma here from old.example.com: step 1 of 10. It is listed below once it is copied.");
  assert.equal(h.arrivingText(h.moveLine(move(31, "running"))), "Moving shop.example.com here from old.example.com: step 5 of 10. It is listed below once it is copied.");
  // A failed move is not a website being moved in, and makes no line above the table.
  const failedOnly = h.movesIntoWebsites([{ account_id: "a".repeat(32) }], [move(34, "failed")]);
  assert.equal(failedOnly.rows.size, 0);
  assert.equal(failedOnly.arriving.length, 0);
  // Website creations are not moves.
  assert.equal(h.movesIntoWebsites(sites, [create(35, "running")]).arriving.length, 0);
});

test("a website whose move is older than the server's 20 newest jobs is still marked, from its own move", () => {
  // Twenty websites made since: the jobs list (job.go maxListed) no longer
  // names the move, and the website carries it all the same.
  const jobs = Array.from({ length: h.listedJobs }, (_, i) => create(100 + i));
  assert.equal(jobs.some((job) => job.id === hex(5)), false);
  const sites = [{ account_id: "a".repeat(32), domain: "shop.example.com", move: siteMove(hex(5), "copied") }, ...jobs.map((job) => ({ account_id: job.result.account_id, domain: job.domain }))];
  const shown = h.websiteMoves(true, sites, jobs, undefined);
  assert.deepEqual([...shown.rows.keys()], ["a".repeat(32)]);
  assert.deepEqual([shown.rows.get("a".repeat(32)).id, shown.rows.get("a".repeat(32)).to], [hex(5), `/websites/move/${hex(5)}`]);
  assert.equal(shown.arriving.length, 0);
});

test("each place a move can be in marks its row in the words of the move's own line", () => {
  const mark = (m, state = "active") => h.siteMoveLine({ account_id: "a".repeat(32), state, move: m });
  const comparing = mark(siteMove(hex(1), "comparing"));
  assert.deepEqual([comparing.state, comparing.busy, h.rowMoveText(comparing)], ["comparing", true, "Being moved here. Comparing the copy with the old website."]);
  // The same words the Move page's list gives the same move.
  assert.equal(comparing.detail, h.moveLine(move(16, "succeeded", { steps: steps(8) })).detail);
  const finishing = mark(siteMove(hex(2), "finishing", "open"));
  assert.deepEqual([finishing.state, finishing.busy, h.rowMoveText(finishing)], ["finishing", true, "Being moved here. Copied; its last step is running."]);
  const closed = mark(siteMove(hex(3), "copied"));
  assert.deepEqual([closed.state, closed.busy, h.rowMoveText(closed)], ["copied", false, "Being moved here. Next: check the differences with the old website."]);
  assert.equal(closed.detail, h.moveLine(move(11, "succeeded")).detail);
  for (const gate of ["open", "accepted"]) assert.equal(h.rowMoveText(mark(siteMove(hex(4), "copied", gate))), "Being moved here. Next: mark it ready for Cutover.");
  assert.equal(h.rowMoveText(mark(siteMove(hex(4), "copied", "open"))), `Being moved here. ${h.moveLine(move(12, "succeeded", { migration: record({ gate: "open" }) })).detail}`);
  // Marked ready for Cutover: only the DNS change is left, so no mark.
  assert.equal(mark(siteMove(hex(5), "ready", "ready")), undefined);
  // A partly deleted website is not being moved in; a website made here has no move.
  assert.equal(mark(siteMove(hex(6), "copied"), "partly_deleted"), undefined);
  assert.equal(mark(undefined), undefined);
  for (const line of [comparing, finishing, closed]) assert.doesNotMatch(h.rowMoveText(line), internal);
});

test("a move the websites answer already lists is not said above the table as well", () => {
  // The websites were read after the jobs: the move is copied and has its row.
  const into = h.movesIntoWebsites([{ account_id: "a".repeat(32), move: siteMove(hex(60), "comparing") }], [move(60, "running")]);
  assert.deepEqual([...into.rows.keys()], ["a".repeat(32)]);
  assert.equal(into.arriving.length, 0);
});

test("while a row's move still compares or ends its last step, that move is read again", () => {
  const rows = (...states) => h.websiteMoves(true, states.map((state, i) => ({ account_id: hex(500 + i), move: siteMove(hex(70 - i), state, "open") })), [], undefined).rows;
  assert.deepEqual(h.busyRowMoves(rows("comparing")), [hex(70)]);
  assert.deepEqual(h.busyRowMoves(rows("finishing")), [hex(70)]);
  assert.deepEqual(h.busyRowMoves(rows("copied")), []);
  assert.deepEqual(h.busyRowMoves(rows("ready")), []);
  assert.deepEqual(h.busyRowMoves(new Map()), []);
  // Only the busy rows' moves, each once, in one order however the rows came.
  assert.deepEqual(h.busyRowMoves(rows("copied", "comparing", "finishing")), [hex(68), hex(69)]);
});

test("a row's move read on its own says whether its mark still changes, by the server's rule", () => {
  // websites.go websiteMove: comparing while the comparison runs, finishing
  // while any step runs or the key step has not ended.
  const copied = move(80, "succeeded");
  assert.equal(h.moveStillChanging(copied), false);
  assert.equal(h.moveStillChanging({ ...copied, migration: record({ gate: "ready" }) }), false);
  assert.equal(h.moveStillChanging({ ...copied, migration: record({ verify: { running: true } }) }), true);
  assert.equal(h.moveStillChanging({ ...copied, migration: record({ verify: { running: false } }) }), false);
  assert.equal(h.moveStillChanging({ ...copied, steps: steps(8) }), true);
  assert.equal(h.moveStillChanging({ ...copied, steps: steps(9) }), true);
  for (const state of ["pending", "skipped", "running"]) assert.equal(h.moveStillChanging({ ...copied, steps: steps(9, state) }), true, state);
  // A key step that failed has ended: the server removed what it could.
  assert.equal(h.moveStillChanging({ ...copied, steps: steps(9, "failed") }), false);
  assert.equal(h.moveStillChanging({ ...copied, steps: steps(6, "running", "done") }), true);
  // Not a move, or a move without its record: no mark to change.
  assert.equal(h.moveStillChanging(create(81)), false);
  assert.equal(h.moveStillChanging({ ...copied, migration: null }), false);
  assert.equal(h.moveStillChanging({ ...copied, kind: "php", steps: steps(8) }), false);
});

test("the list's answer carries each website's move; one the page cannot read leaves the website listed, unmarked", () => {
  const entry = (id, extra = {}) => ({
    account_id: id, username: "shopone", domain: `${id.slice(0, 4)}.example.com`, kind: "php", state: "active", https: { on: false, not_after: "" }, always_https: true,
    php_version: "8.3", wordpress_version: "", url: "https://shop.example.com/", admin_url: "", created_at: at(1), revision: 2, site_folder_changed: false, aliases: [], redirect_count: 0, ...extra,
  });
  const list = api.parseWebsiteList({ sites: [
    entry("a".repeat(32), { move: siteMove(hex(5), "copied", "open") }),
    entry("b".repeat(32)),
    // A word this page does not know, from a newer server.
    entry("c".repeat(32), { move: { job_id: hex(6), state: "cut_over", gate: "ready" } }),
    entry("d".repeat(32), { move: { job_id: "not-an-id", state: "copied", gate: "open" } }),
    entry("e".repeat(32), { move: { job_id: hex(7), state: "copied", gate: "half" } }),
  ] });
  assert.equal(list.length, 5);
  assert.deepEqual(list.map((site) => site.move), [siteMove(hex(5), "copied", "open"), undefined, undefined, undefined, undefined]);
  assert.deepEqual([...h.websiteMoves(true, list, [], undefined).rows.keys()], ["a".repeat(32)]);
});

// fail() saves the failed step, the later steps skipped and the error with
// the state still "running" (runner.go fail); it saves "failed" only after
// undo() has removed the hosting account, which may take 3 minutes
// (runner.go undoLimit).
const filesError = { step: "files", what: "The website's files were not copied.", why: "The website's files were not copied. The old server stopped answering.", next: "Check that the old server is online, then start again.", technical: "step files: rsync exit 12" };
const undoingSteps = () => steps(4, "failed", "skipped");

test("a move that failed while the server removes what it made reads as failed, never Copying or Finishing", () => {
  const line = h.moveLine(move(40, "running", { steps: undoingSteps(), error: filesError }));
  assert.deepEqual([line.state, line.label, line.tone, line.open], ["failed", "Failed", "danger", "See what happened"]);
  assert.equal(line.detail, "The server is removing what the move made here.");
  assert.deepEqual(line.problem, { what: "The website's files were not copied.", why: "The old server stopped answering.", next: "Check that the old server is online, then start again.", technical: `step files: rsync exit 12\nJob: ${hex(40)}` });
  // It still holds the server's one slot, so the page reads again until it ends.
  assert.ok(h.underWay(line));
  assert.ok(h.serverBusy([move(40, "running", { steps: undoingSteps(), error: filesError })]));
  // The failed step alone is enough: the same save carries both.
  assert.equal(h.moveLine(move(41, "running", { steps: undoingSteps(), error: null })).state, "failed");
  // Without a domain yet, it stopped before the domain was read.
  assert.equal(h.moveLine(move(42, "running", { domain: "", steps: steps(0, "failed", "skipped"), error: filesError })).nameNote, "It stopped before the website's domain was read.");
  // On the Websites list it is not "being moved here", and makes no line above the table.
  const into = h.movesIntoWebsites([{ account_id: "a".repeat(32) }], [move(40, "running", { steps: undoingSteps(), error: filesError })]);
  assert.equal(into.arriving.length, 0);
  assert.equal(into.rows.size, 0);
});

test("a moved website deleted since says so, and its last steps are not offered", () => {
  // job.go RemovedAt: the website was deleted from its page; the server
  // then refuses the move's last steps (migrate.go migrationJob, 409).
  const line = h.moveLine({ ...move(43, "succeeded"), removed_at: at(90) });
  assert.deepEqual([line.state, line.label, line.tone, line.open], ["removed", "Website deleted", "info", "Open the move"]);
  assert.equal(line.detail, "The website was deleted from this server after the move, so its last steps no longer apply.");
  assert.equal(h.moveLine({ ...move(44, "succeeded", { migration: record({ gate: "ready" }) }), removed_at: at(90) }).state, "removed");
  assert.doesNotMatch(own(line), internal);
  // Not a website being moved in either.
  assert.equal(h.movesIntoWebsites([{ account_id: "a".repeat(32) }], [{ ...move(43, "succeeded"), removed_at: at(90) }]).rows.size, 0);
});

test("the list's answer keeps what the panel's job reader leaves out: when the website was deleted, and a server move's domain", () => {
  const withSite = (job, site) => ({ ...job, migration: { ...job.migration, source_site: site } });
  const raw = { jobs: [{ ...move(45, "succeeded"), removed_at: at(90) }, withSite(move(46, "running", { domain: "", steps: steps(0) }), "news.example.org"), move(47, "failed")] };
  // What wordpress-api.ts parseJobList gives: neither field.
  const parsed = raw.jobs.map(({ removed_at: _r, ...job }) => ({ ...job, migration: (({ source_site: _s, ...m }) => m)(job.migration) }));
  const jobs = h.withExtras(raw, parsed);
  assert.deepEqual(jobs.map((j) => [j.id, j.removed_at, j.source_site]), [[hex(45), at(90), ""], [hex(46), "", "news.example.org"], [hex(47), "", ""]]);
  // Anything that is not a date or a domain is left out, as is a raw entry for another job.
  assert.deepEqual(h.withExtras({ jobs: [{ ...raw.jobs[0], removed_at: "yesterday" }] }, [parsed[0]]).map((j) => j.removed_at), [""]);
  assert.deepEqual(h.withExtras({ jobs: [withSite(raw.jobs[2], "<b>x</b>")] }, [parsed[2]]).map((j) => j.source_site), [""]);
  assert.deepEqual(h.withExtras({ jobs: [raw.jobs[0]] }, [parsed[1]]).map((j) => [j.removed_at, j.source_site]), [["", ""]]);
  assert.deepEqual(h.withExtras(undefined, [parsed[0]]).map((j) => j.removed_at), [""]);
});

test("a move from another Linux server is named by its domain from the start", () => {
  // migrate.go keeps the website's domain as source_site when the move starts.
  const line = h.moveLine({ ...move(48, "running", { domain: "", steps: steps(0), migration: record({ source_host: "web1.example.net" }) }), source_site: "news.example.org" });
  assert.deepEqual([line.domain, line.title, line.nameNote, line.origin], ["news.example.org", "news.example.org", "", "From web1.example.net into hosting account alpha"]);
  assert.equal(h.arrivingText(line), "Moving news.example.org here from web1.example.net: step 1 of 10. It is listed below once it is copied.");
});

test("a partly deleted website is not marked as being moved here", () => {
  // websites.go lists a website whose delete removed its hosting account as
  // "partly_deleted", from its job; it is not arriving.
  // websites.go leaves its move out; were one sent, it is not shown.
  const into = h.movesIntoWebsites([{ account_id: "a".repeat(32), state: "partly_deleted", move: siteMove(hex(49), "copied") }], [move(49, "succeeded")]);
  assert.equal(into.rows.size, 0);
  assert.equal(h.movesIntoWebsites([{ account_id: "a".repeat(32), state: "active", move: siteMove(hex(49), "copied") }], [move(49, "succeeded")]).rows.size, 1);
});

test("after a read that failed, a move that was under way keeps no spinner and says it is what the last read found", () => {
  const running = h.staleLine(h.moveLine(move(10, "running")));
  assert.deepEqual([running.state, running.stale, running.label, running.tone], ["running", true, "Not known now", "warning"]);
  assert.equal(running.detail, "When last read: Step 5 of 10: Copy the website's files");
  const finishing = h.staleLine(h.moveLine(move(14, "succeeded", { steps: steps(9) })));
  assert.deepEqual([finishing.label, finishing.detail], ["Not known now", "When last read: Copied. Its last step removes the move's key from the old server."]);
  // A failure stays a failure; only what the server was still doing is old.
  const undoing = h.staleLine(h.moveLine(move(40, "running", { steps: undoingSteps(), error: filesError })));
  assert.deepEqual([undoing.label, undoing.stale, undoing.detail], ["Failed", true, "When last read: The server is removing what the move made here."]);
  // A move that had ended is as it was.
  const copied = h.moveLine(move(11, "succeeded"));
  assert.equal(h.staleLine(copied), copied);
  // The list: stale only while a problem is shown.
  const jobs = [move(10, "running"), move(11, "succeeded")];
  assert.deepEqual(h.historyLines(jobs, undefined).map((l) => Boolean(l.stale)), [false, false]);
  // Newest first: the copied move (11), then the running one (10).
  assert.deepEqual(h.historyLines(jobs, { status: 0 }).map((l) => [l.id, Boolean(l.stale)]), [[hex(11), false], [hex(10), true]]);
});

test("the Websites list shows moves only for the admin's own session; while the moves could not be read, rows keep their own mark", () => {
  const sites = [{ account_id: "a".repeat(32), move: siteMove(hex(29), "copied") }];
  const jobs = [move(50, "running", { domain: "", steps: steps(0), username: "gamma", migration: record({ source_user: "gamma" }) }), move(29, "succeeded")];
  const shown = h.websiteMoves(true, sites, jobs, undefined);
  assert.deepEqual([shown.rows.size, shown.arriving.length], [1, 1]);
  // Viewing as a customer: the list may stay open, with the admin's last answer in memory.
  const viewAs = h.websiteMoves(false, sites, jobs, undefined);
  assert.deepEqual([viewAs.rows.size, viewAs.arriving.length], [0, 0]);
  // A read of the moves that failed: each row's mark came with the websites,
  // which were read; only the line of a move with no row yet is missing.
  const failed = h.websiteMoves(true, sites, jobs, { status: 0 });
  assert.deepEqual([failed.rows.size, failed.arriving.length], [1, 0]);
  const neverRead = h.websiteMoves(true, sites, undefined, { status: 503 });
  assert.deepEqual([neverRead.rows.size, neverRead.arriving.length], [1, 0]);
  assert.equal(neverRead.rows.get("a".repeat(32)).id, hex(29));
  assert.deepEqual(h.websiteMoves(true, undefined, undefined, undefined).arriving, []);
  assert.equal(h.websiteMoves(true, undefined, undefined, undefined).rows.size, 0);
});
