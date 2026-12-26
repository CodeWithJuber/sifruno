// "Copy the old mail" (mail-copy.ts): it reads the server's answers strictly,
// ticks what is not copied to the end, waits longer than the panel, and says
// of every state of a copy, of every cause and of every message what is so
// and what to do. The answers have the Go handler's shape
// (internal/api/website_email_move_copy.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

process.env.TZ = "UTC";
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const urls = new Map();
// A module of lib/ with the modules it imports from there.
function moduleURL(name) {
  if (!urls.has(name)) {
    const source = stripTypeScriptTypes(read(`./${name}.ts`), { mode: "transform" }).replaceAll(/from "\.\/([a-z-]+)"/g, (_, other) => `from ${JSON.stringify(moduleURL(other))}`);
    urls.set(name, `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`);
  }
  return urls.get(name);
}
const c = await import(moduleURL("mail-copy")), m = await import(moduleURL("mail-move")), f = await import(moduleURL("mail-finish"));

const id = "0123456789abcdef0123456789abcdef", migration = "f".repeat(32);
const at = "2026-12-26T10:05:00Z";
const wire = (state, change = {}) => ({ state, found: 10, copied: 4, not_copied: 1, added: 0, started_at: "2026-12-26T09:00:00Z", changed_at: at, ...change });
const copy = (state, change = {}) => ({ state, problem: "", found: 10, copied: 4, not_copied: 1, doubled: 0, added: 0, later: false, up_to: "", from_file: false, newest: "", last_from_file: false, changed_at: at, ...change });
const box = (name, of, change = {}) => ({ name, state: "ready", password: "old", problem: "", again: false, copy_until: "", finish: "", ...(of && { copy: of }), ...change });
const job = (mailboxes, change = {}) => ({ mailboxes, waiting: "", problem: "", retry_at: "", stopping: false, ...change });
const move = (mailboxes, on) => ({ account_id: id, revision: 7, domain: "shop.test", offered: true, source_host: "old.example.net", mailboxes, ...(on && { copy: on }) });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-27T10:15:00Z" };

function server(...answers) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, method: init.method, body: init.body && JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] });
    const next = answers.shift() ?? [500, {}];
    if (next === "cut") throw new TypeError("fetch failed");
    return new Response(JSON.stringify(next[1]), { status: next[0], headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("the record's copies are read strictly", () => {
  const got = m.parseMailMove(move([box("info", wire("stopped", { problem: "mailbox_full", doubled: 2 })), box("sales")], { mailboxes: ["info"], waiting: "retry", problem: "old_server", retry_at: at }));
  assert.deepEqual(got.mailboxes, [box("info", copy("stopped", { problem: "mailbox_full", doubled: 2 })), box("sales")]);
  assert.deepEqual(got.copy, job(["info"], { waiting: "retry", problem: "old_server", retry_at: at }));
  assert.deepEqual(m.parseMailMove(move([], { mailboxes: ["info"], stopping: true })).copy, job(["info"], { stopping: true }));
  // A Stop for a copy that the panel does not know of: it has no names.
  assert.deepEqual(m.parseMailMove(move([box("info", wire("running"))], { mailboxes: [], stopping: true })).copy, job([], { stopping: true }));
  assert.ok(!("copy" in m.parseMailMove(move([]))));
  // An older service says nothing of the later fields.
  const { added: _, ...older } = wire("done");
  assert.deepEqual(m.parseMailMove(move([{ name: "info", state: "ready", password: "old", copy: older }])).mailboxes, [box("info", copy("done"))]);
  assert.deepEqual(m.parseMailMove(move([box("info", wire("done", { added: 3, later: true, up_to: at }), { copy_until: at, finish: "done" })])).mailboxes, [box("info", copy("done", { added: 3, later: true, up_to: at }), { copy_until: at, finish: "done" })]);
  assert.equal(m.parseMailMove(move([box("info", undefined, { finish: "finished" })])), undefined);
  // Numbers that do not add up take neither the card nor its Stop away.
  const late = m.parseMailMove(move([box("info", wire("running", { copied: 11 }))], { mailboxes: ["info"] }));
  assert.equal(late.mailboxes[0].copy.copied, 11);
  assert.match(c.copyLine(late.mailboxes[0], late.copy).words, /^11 of 10 messages copied, 0 left\./);
  assert.deepEqual(c.copyLine(late.mailboxes[0], late.copy).bar, { value: 10, max: 10 });
  for (const wrong of [wire("copying"), wire("running", { copied: "4" }), wire("running", { found: -1 }), wire("running", { doubled: 0.5 }), wire("stopped", { problem: "<b>" }), wire("done", { changed_at: 5 }), wire("done", { added: -1 }), wire("done", { up_to: 5 }), wire("done", { later: "yes" }), wire("done", { from_file: "yes" }), wire("done", { newest: 5 }), wire("done", { last_from_file: 1 }), null, []])
    assert.equal(m.parseMailMove(move([box("info", undefined, { copy: wrong })])), undefined, JSON.stringify(wrong));
  for (const wrong of [{ mailboxes: [] }, { mailboxes: [], stopping: false }, { mailboxes: [1] }, { mailboxes: ["a"], waiting: "someone" }, { mailboxes: ["a"], stopping: "yes" }, null, []])
    assert.equal(m.parseMailMove({ ...move([]), copy: wrong }), undefined, JSON.stringify(wrong));
});

test("a copy from a backup file speaks of the file, and claims nothing of the old server", () => {
  const newest = "2026-12-20T08:00:00Z", day = new Date(newest).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
  const file = (state, change = {}) => copy(state, { from_file: true, last_from_file: true, newest, copied: 10, not_copied: 0, added: 10, ...change });
  assert.deepEqual(m.parseMailMove(move([box("info", wire("done", { from_file: true, last_from_file: true, newest }))])).mailboxes, [box("info", copy("done", { from_file: true, last_from_file: true, newest }))]);
  const words = (of, on) => { const l = c.copyLine(box("info", of), on); return [l.state, l.words, l.next]; };
  assert.equal(words(file("running", { found: 0, copied: 0 }), job(["info"]))[1], "The list of messages in the backup file is being read.");
  assert.match(words(file("done"))[1], /^All 10 messages that the backup file has of it were copied by [^.]*\. Its newest message in the file is from /);
  assert.ok(words(file("done"))[1].includes(day));
  assert.match(words(file("done", { copied: 9, not_copied: 1 }))[1], /^9 messages were copied by [^.]*\. Its newest message in the file is from .*\. 1 message could not be copied\.$/);
  assert.equal(words(file("done", { found: 0, copied: 0, newest: "" }))[1], "The backup file has no mail of it.");
  // The second file: what it brought, and never that the old server has
  // nothing new, which nobody asked it. up_to is an earlier connection's.
  for (const up_to of ["", at]) {
    const again = (change) => move([box("info", file("done", { later: true, up_to, ...change }))]);
    assert.equal(c.cameWords(again({ added: 2 }), "noon"), `The last copy brought 2 new messages. The newest message in the backup file is from ${day}.`);
    assert.equal(c.cameWords(again({ added: 0 }), "noon"), `The backup file has nothing that is not here already. The newest message in the backup file is from ${day}.`);
  }
  // One from the file, one over a connection: neither is said for both.
  assert.match(c.cameWords(move([box("info", file("done", { later: true, added: 0 })), box("sales", copy("done", { later: true, up_to: at }))])), /^Nothing new for info@shop\.test and sales@shop\.test\. /);
  assert.equal(c.cameWords(move([box("info", file("done"))])), "", "the first file");
  assert.ok(c.newerIsFile(move([box("info", file("done")), box("sales")])) && !c.newerIsFile(move([box("info", copy("done"))])) && !c.newerIsFile(move([box("info", file("done"), { finish: "done" })])));
  // Every cause that names the old server's doing has its own words, and what
  // to do leads to a file.
  for (const problem of ["connection_ended", "old_mailbox", "mdbox"]) {
    const { why, next } = c.copyCause(problem, undefined, true);
    assert.notEqual(why, c.copyCause(problem).why, problem);
    assert.ok(/backup file/.test(why) && /[Cc]onnect with/.test(next), problem);
  }
  // What helps over the WHM login does not with a file.
  assert.deepEqual(c.copyCause("old_mailbox", "look", true), c.copyCause("old_mailbox", undefined, true));
  for (const problem of ["both_forms", "too_many"]) assert.match(c.copyCause(problem, undefined, true).why, /^The backup file has/);
  for (const problem of ["mail_server", "disk_full", "failed", "quite_new"]) assert.deepEqual(c.copyCause(problem, undefined, true), c.copyCause(problem), problem);
  assert.match(c.jobWords(job(["info"], { waiting: "connection" }), true).next, /^Connect with the backup file again, or to the old server\./);
  const waits = (last_from_file, from_file) => c.copyNews(move([box("info", copy("running", { last_from_file, from_file }))], job(["info"])), move([box("info", copy("stopped", { last_from_file, from_file, problem: "connection_ended" }))], job(["info"], { waiting: "connection" })));
  for (const from_file of [true, false]) assert.ok(/unpacked of the backup file is deleted/.test(waits(true, from_file)) && /the connection to the old server has ended/.test(waits(false, from_file)));
});

test("a copy over a connection after one from a file is told as what it is, and the file stays what the mail is from", () => {
  const newest = "2026-12-20T08:00:00Z", earlier = "2026-12-20T09:00:00Z", over = (state, change = {}) => copy(state, { from_file: true, newest, later: true, ...change });
  const words = (of, on) => { const l = c.copyLine(box("info", of), on); return `${l.words} ${l.next}`; };
  assert.equal(words(over("running", { found: 0, copied: 0, not_copied: 0 }), job(["info"])), "The old server's list of messages is being read. ");
  assert.match(words(over("stopped", { problem: "old_server" })), /^The old server does not answer, or refused\. .* and that root there still has Sifruno's key\. Then copy it again/);
  assert.equal(c.staysThere(over("stopped", { problem: "old_server" })), "1 message could not be copied and stays on the old server.");
  // The other way round: a file after a connection.
  assert.match(words(copy("stopped", { last_from_file: true, up_to: at, later: true, problem: "old_mailbox" })), /^The backup file has no mail folder for this mailbox\. /);
  assert.equal(c.staysThere(copy("stopped", { last_from_file: true, up_to: at, problem: "asked" })), "1 message could not be copied.", "it may be one that the old server could not hand over");
  // What comes next is a newer file as before, and what is on says which it is.
  const both = move([box("info", over("stopped", { problem: "old_server" })), box("sales", copy("done", { from_file: true, last_from_file: true, newest, changed_at: earlier })), box("new")]);
  assert.ok(c.newerIsFile(both));
  // What ended under a copy, only the mailbox that it was at can say.
  const ended = (last_from_file, change = {}) => copy("stopped", { problem: "connection_ended", last_from_file, ...change }), held = (...copies) => move(copies.map((one, i) => box(`box${i}`, one)), job(["box0"], { waiting: "connection" }));
  assert.deepEqual([held(ended(true)), held(ended(false)), held(ended(false, { changed_at: earlier }), ended(true)), held(ended(true, { changed_at: earlier }), ended(false))].map(c.endedFromFile), [true, false, true, false]);
  for (const none of [held(), held(undefined), held(copy("done")), held(copy("done", { last_from_file: true })), held(ended(true, { changed_at: earlier }), copy("done"))]) {
    assert.equal(c.endedFromFile(none), undefined);
    const { words, next } = c.jobWords(none.copy, c.endedFromFile(none));
    assert.equal(`${words} ${next}`, "The copy waits, because what it was to come from is not connected any more. What was copied stays. Connect to the old server, or with a backup file. The copy then goes on where it was.");
  }
  const part = read("../email/MailCopyPart.tsx");
  assert.match(part, /job && jobWords\(job, endedFromFile\(move\)\);/);
  // Before the first copy the page does not know which of the two the person has.
  assert.match(part, /\{file \|\| !begun \? "with a backup file or" : ""\} to the old server first/);
  assert.match(part, /box\.copy\?\.last_from_file \? "These messages are not here\. Save what someone still needs from the old server/);
});

test("where the old server was reached once, nobody is sent for a newer backup file", () => {
  const newest = "2026-12-20T08:00:00Z", file = { from_file: true, last_from_file: true, newest, not_copied: 0, copied: 10 };
  const alone = copy("done", file), older = copy("done", { ...file, up_to: at, later: true }), server = copy("done", { up_to: at }), over = copy("done", { from_file: true, newest, later: true, up_to: at });
  // By what is here, by a file that is connected, and by a connection to the old server.
  const next = (...copies) => { const of = move(copies.map((one, i) => box(`box${i}`, one))); return [c.newerIsFile(of), c.newerIsFile(of, true), c.newerIsFile(of, false)]; };
  assert.deepEqual(next(alone), [true, true, false]);
  assert.deepEqual(next(undefined), [false, true, false], "nothing was copied yet");
  for (const copies of [[older], [server], [copy("stopped", { up_to: at, later: true })], [over], [alone, older], [alone, server]]) assert.deepEqual(next(...copies), [false, false, false], JSON.stringify(copies));
  assert.ok(c.newerIsFile(move([box("info", older, { finish: "done" }), box("sales", alone)])), "a move that is finished asks for nothing");
  // What can still be missing: never what came before up_to.
  const said = (...copies) => c.allCopiedWords(move(copies.map((one, i) => box(`box${i}`, one)))).replace(/^This copy is finished\. (.*) is not here yet: the steps below say what comes next\.$/, "$1");
  assert.equal(said(alone, alone), "Mail that arrived on the old server after the backup was made");
  assert.equal(said(server, server), "Mail that arrived on the old server after it");
  for (const copies of [[older], [alone, older], [alone, server], [older, server]]) assert.equal(said(...copies), "What is newer on the old server", JSON.stringify(copies));
  // A file that does not have its mail does not lead to another file then.
  const words = (of) => { const l = c.copyLine(box("info", of)); return `${l.words} ${l.next}`; };
  for (const problem of ["old_mailbox", "mdbox"]) {
    const stopped = { from_file: true, last_from_file: true, newest, problem };
    assert.match(words(copy("stopped", stopped)), /with (it|a backup file that has it)\. Then copy it again/, problem);
    assert.match(words(copy("stopped", { ...stopped, up_to: at })), /backup file .* Its mail came from the old server itself before: connect to that again\. Then copy it again/, problem);
  }
  // The three places go by one rule.
  const card = read("../email/MailMoveCard.tsx"), part = read("../email/MailCopyPart.tsx"), steps = read("../email/MailFinishPart.tsx");
  assert.match(card, /chosen \?\? \(record\.data && newerIsFile\(record\.data\) \? "file" : "whm"\)/);
  assert.match(card, /<LookNotes look=\{look\} newer=\{!record\.data \|\| newerIsFile\(record\.data, unpacked\)\} \/>/);
  assert.match(card, /unpacked=\{source && unpacked\}/);
  assert.match(part, /file = look \? look\.file !== undefined : newerIsFile\(move\);/);
  assert.match(part, /\{allCopiedWords\(move\)\}/);
  assert.match(steps, /file = newerIsFile\(move, unpacked\);/);
});

test("a copy that outlived the panel's restart goes on, and does not wait for itself", () => {
  const on = (state, change) => m.parseMailMove(move([box("info", wire(state)), box("sales")], { mailboxes: ["info", "sales"], waiting: "retry", problem: "busy", retry_at: at, ...change })).copy;
  assert.deepEqual(on("running"), job(["info", "sales"]));
  assert.deepEqual(c.jobWords(on("running")).wait, "");
  // Another website's copy, another cause, and a Stop are told as they are.
  assert.deepEqual(on("stopped", {}), job(["info", "sales"], { waiting: "retry", problem: "busy", retry_at: at }));
  assert.equal(on("running", { problem: "old_server" }).waiting, "retry");
  assert.equal(on("running", { waiting: "", stopping: true }).problem, "busy");
});

test("copy and stop send what was chosen, and no answer is not a no", async () => {
  const sent = server([200, session], [200, move([box("info")], { mailboxes: ["info"] })]);
  assert.deepEqual((await c.copyMail(id, 7, migration, ["info"])).copy.mailboxes, ["info"]);
  assert.deepEqual(sent[1], { url: `/api/v1/websites/sites/${id}/email/move/copy`, method: "POST", csrf: session.csrf_token, body: { expected_revision: 7, migration, mailboxes: ["info"] } });
  const stopped = server([200, session], [200, move([box("info")])]);
  assert.equal((await c.stopMailCopy(id)).copy, undefined);
  assert.deepEqual([stopped[1].url, stopped[1].body], [`/api/v1/websites/sites/${id}/email/move/stop`, {}]);
  const problem = async (work) => { try { await work(); } catch (error) { return m.mailMoveProblem(error, "x"); } assert.fail("it did not fail"); };
  server([200, session], "cut");
  const lost = await problem(() => c.copyMail(id, 7, migration, ["info"]));
  assert.deepEqual([lost.code, lost.status], ["stopped", 0]);
  assert.match(lost.why, /cannot tell whether the mail is being copied/);
  server([200, session], [502, {}]);
  assert.match((await problem(() => c.stopMailCopy(id))).why, /cannot tell whether the copy stopped/);
  server([200, session], [503, { status: 503, detail: "Why.", next: "Next." }]);
  const refused = await problem(() => c.stopMailCopy(id));
  assert.deepEqual([refused.why, refused.next, refused.code], ["Why.", "Next.", ""]);
  // Another website's record is no answer.
  server([200, session], [200, { ...move([]), account_id: "a".repeat(32) }]);
  assert.equal((await problem(() => c.copyMail(id, 7, migration, ["info"]))).code, "stopped");
});

test("the page waits longer than the panel, and the panel longer than the account service", () => {
  const runner = read("../../../internal/mailmove/runner.go"), broker = read("../../../internal/hostaccounts/mailcopy.go"), client = read("../../../internal/hostaccounts/client.go");
  const number = (source, pattern) => { const [, n] = source.match(pattern) ?? []; assert.ok(n, String(pattern)); return Number(n); };
  const ask = number(client, /c\.http = &http\.Client\{Timeout: (\d+) \* time\.Second/);
  const stopWait = number(runner, /StopWait = (\d+) \* time\.Second/), brokerStop = number(broker, /mailCopyStopTimeout = (\d+) \* time\.Second/);
  const extra = number(runner, /copyWait\s+= hostaccounts\.MailCopyTime \+ (\d+)\*time\.Minute/), brokerExtra = number(broker, /mailCopyTimeout = MailCopyTime \+ (\d+)\*time\.Minute/);
  assert.ok(brokerStop < stopWait && stopWait < ask, "stop");
  assert.ok(c.stopTimeoutMs > (stopWait + 3 * ask) * 1000, "the page's stop");
  assert.ok(c.copyTimeoutMs > 3 * ask * 1000 && c.reportTimeoutMs > 2 * ask * 1000);
  assert.ok(brokerExtra < extra, "copying");
  const finish = number(read("../../../internal/hostaccounts/mailfinish.go"), /mailFinishTimeout = (\d+) \* time\.Minute/), wait = number(read("../../../internal/api/website_email_move_finish.go"), /emailFinishWait = (\d+) \* time\.Minute/);
  assert.ok(finish < wait && f.finishTimeoutMs > (wait * 60 + ask) * 1000, "finish");
});

test("a read that a later one or a change overtook is not shown", () => {
  const order = c.inOrder();
  const first = order.begin(), second = order.begin();
  assert.ok(order.take(second));
  assert.ok(!order.take(first), "it was begun before the one that is shown");
  const third = order.begin();
  order.changed();
  assert.ok(!order.take(third), "it was on its way when the change was answered");
  assert.ok(order.take(order.begin()));
});

test("what was not copied to the end starts ticked, and nothing while a copy is on", () => {
  const boxes = [box("new"), box("half", copy("stopped", { problem: "asked" })), box("done", copy("done")), box("open", undefined, { state: "needs_password" })];
  const idle = move(boxes), on = move(boxes, job(["half"]));
  assert.deepEqual(c.tickedToCopy(idle, {}), ["new", "half"]);
  assert.deepEqual(c.tickedToCopy(idle, { new: false, done: true, open: true }), ["half", "done"]);
  for (const problem of ["no_key", "both_forms", "too_many"]) assert.deepEqual(c.tickedToCopy(move([box("a", copy("stopped", { problem }))]), {}), [], `${problem}: it would stop again`);
  // Once all is here nothing is ticked: "Copy new mail" is for all of them.
  const over = move([box("a", copy("done")), box("b", copy("done")), box("c", copy("stopped", { problem: "no_key" }))]);
  assert.deepEqual(c.tickedToCopy(over, {}), []);
  assert.deepEqual(c.toCopyAgain(over), ["a", "b"]);
  assert.deepEqual(c.toCopyAgain(idle), ["new", "half", "done"]);
  assert.deepEqual(c.toCopyAgain(on), ["new", "done"]);
  // Nothing comes to a mailbox whose move was ended, or began to be.
  const ended = move([box("a", copy("done"), { finish: "done" }), box("b", undefined, { finish: "begun" }), box("c")]);
  assert.deepEqual(c.tickedToCopy(ended, { a: true, b: true }), ["c"]);
  assert.deepEqual(c.toCopyAgain(ended), ["c"]);
  assert.equal(c.copyLabel(ended, ["c"]), "Copy the mail");
  assert.deepEqual(c.tickedToCopy(on, {}), []);
  assert.deepEqual(c.tickedToCopy(on, { new: true, half: true }), ["new"], "half is on the way");
  assert.deepEqual(c.tickedToCopy(move([box("a", copy("running")), box("b")]), { a: true, b: true }), ["b"], "a runs still, though the panel has no copy on");
  assert.equal(c.copyLabel(idle, ["new", "half", "done"]), "Copy the mail");
  assert.equal(c.copyLabel(idle, []), "Copy the mail");
  assert.equal(c.copyLabel(idle, ["new"]), "Copy the mail of 1 mailbox");
  assert.equal(c.copyLabel(idle, ["new", "half"]), "Copy the mail of 2 mailboxes");
  assert.ok(!c.copyIsOn(idle) && c.copyIsOn(on) && c.copyIsOn(move([box("a", copy("running"))])));
});

test("a new connection is given to a copy that waits for one, and to no other", () => {
  const boxes = [box("info"), box("sales")], waits = (change) => c.toGoOn(move(boxes, job(["info", "gone"], { waiting: "connection", ...change })));
  assert.deepEqual(waits({}), ["info"]);
  assert.deepEqual(waits({ stopping: true }), []);
  assert.deepEqual(c.toGoOn(move([box("info", undefined, { finish: "begun" }), box("sales")], job(["info", "sales"], { waiting: "connection" }))), ["sales"]);
  for (const waiting of ["", "turn", "suspended", "retry"]) assert.deepEqual(waits({ waiting }), [], waiting);
  assert.deepEqual([c.toGoOn(move(boxes)), c.toGoOn(undefined)], [[], []]);
});

test("each mailbox says how far it is", () => {
  const words = (of, on) => { const l = c.copyLine(box("info", of), on); return [l.state, l.words, l.next]; };
  const counts = "4 of 10 messages copied, 5 left. 1 cannot be copied.";
  assert.deepEqual(words(undefined), ["none", "Not copied yet.", ""]);
  // Never "0 of 0".
  assert.deepEqual(words(copy("running", { found: 0, copied: 0, not_copied: 0 }), job(["info"])), ["runs", "The old server's list of messages is being read.", ""]);
  assert.deepEqual(words(copy("running"), job(["info"])), ["runs", counts, ""]);
  assert.deepEqual(words(copy("running")), ["runs", counts, ""], "without a copy that the panel knows of");
  assert.deepEqual(words(copy("paused"), job(["info"])), ["runs", counts, ""], "between two requests");
  assert.deepEqual(words(undefined, job(["info"])), ["runs", "The copy begins.", ""]);
  assert.deepEqual(words(copy("done"), job(["info"])), ["runs", "Looking for mail that is not here yet.", ""]);
  // What an earlier copy stopped for is over while it is copied again.
  assert.deepEqual(words(copy("stopped", { problem: "mailbox_full" }), job(["info"])), ["runs", counts, ""]);
  assert.deepEqual(words(copy("stopped", { problem: "connection_ended" }), job(["info"], { waiting: "connection" })), ["waits", counts, ""]);
  assert.deepEqual(words(undefined, job(["sales", "info"])), ["waits", "Its turn comes after the ones before it.", ""]);
  // The first one waits for something else than its turn, and is not empty.
  assert.deepEqual(words(undefined, job(["info"], { waiting: "turn" })), ["waits", "Not copied yet.", ""]);
  assert.deepEqual(words(undefined, job(["sales", "info"], { stopping: true })), ["waits", "Not copied yet.", ""]);
  assert.deepEqual(words(copy("stopped", { problem: "old_server", found: 0, copied: 0, not_copied: 0 }), job(["info"], { waiting: "retry" })), ["waits", "Not copied yet.", ""]);
  assert.match(words(copy("done", { copied: 10, not_copied: 0 }), job(["info"], { waiting: "turn" }))[1], /^All 10 messages were copied by /);
  assert.deepEqual(words(copy("paused")), ["stopped", `The copy was stopped. ${counts}`, ""]);
  assert.deepEqual(words(copy("stopped", { problem: "asked" })), ["stopped", `The copy was stopped. ${counts}`, "Copy it again: it goes on where it was."]);
  assert.deepEqual(words(copy("done", { copied: 10, not_copied: 0 })), ["done", `All 10 messages were copied by ${new Date(at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}.`, ""]);
  assert.match(words(copy("done", { copied: 9 }))[1], /^9 messages were copied by .*\. 1 message could not be copied and stays on the old server\.$/);
  assert.match(words(copy("done", { found: 3, copied: 1, not_copied: 2 }))[1], /^1 message was copied by .*\. 2 messages could not be copied and stay on the old server\.$/);
  assert.match(words(copy("done", { found: 1, copied: 1, not_copied: 0 }))[1], /^Its one message was copied by /);
  assert.equal(words(copy("done", { found: 0, copied: 0, not_copied: 0 }))[1], "The old server had no mail of it.");
  // What copying again brought, once a record says it: not of a first copy.
  const again = (change) => words(copy("done", { copied: 10, not_copied: 0, later: true, up_to: at, ...change }))[1];
  assert.match(again({ added: 0 }), /^All 10 messages were copied by .*\. The last copy found nothing new\.$/);
  assert.match(again({ added: 1 }), /\. The last copy brought 1 message\.$/);
  assert.match(again({ added: 9, copied: 9, found: 10, not_copied: 1 }), /^9 messages were copied by [^.]*\. The last copy brought 9 messages\. 1 message could not be copied/, "the first one found the mailbox empty");
  for (const added of [0, 7, 10]) assert.doesNotMatch(again({ added, later: false }), /last copy/, `a first copy, ${added}`);
  assert.doesNotMatch(again({ added: 0, up_to: "" }), /last copy/, "a record from before there was added");
  // A move that was ended, or was to be.
  const finish = (state, of) => { const l = c.copyLine(box("info", of, { finish: state }), undefined); return [l.state, l.words, l.next, l.attention]; };
  assert.deepEqual(finish("begun", copy("done")), ["stopped", "Finishing its move did not get to the end. No more old mail can be copied into it, and Sifruno's key for that may still be there.", "Press Finish again.", true]);
  assert.match(finish("done", copy("done", { copied: 9 }))[1], /^9 messages were copied by .* stays on the old server\. Its move is finished\.$/);
  assert.deepEqual(finish("done", undefined), ["done", "Its old mail was not copied. Its move is finished.", "", false]);
  assert.equal(finish("done", copy("stopped", { problem: "old_server" }))[1], `${counts} Its move is finished.`);
  assert.deepEqual(c.copyLine(box("info", copy("running")), job(["info"])).bar, { value: 5, max: 10 });
  assert.equal(c.copyLine(box("info", copy("done")), undefined).bar, undefined);
  assert.equal(c.copyLine(box("info", copy("running", { found: 0, copied: 0, not_copied: 0 })), undefined).bar, undefined);
});

// Every word that the account service and the runner have for a cause.
const goProblems = [...read("../../../internal/hostaccounts/mailcopy.go").matchAll(/^\tCopy\w+\s+= "([a-z_]+)"/gm)].map(([, word]) => word).filter((word) => !["running", "paused", "stopped", "done"].includes(word));
const runnerProblems = [...read("../../../internal/mailmove/runner.go").matchAll(/^\tProblem\w+\s+= "([a-z_]+)"/gm)].map(([, word]) => word);

test("every cause has words of its own, and what to do next where a person has to", () => {
  assert.ok(goProblems.length === 18 && runnerProblems.length === 5, `${goProblems} ${runnerProblems}`);
  const general = c.copyCause("quite_new"), seen = new Set();
  assert.match(general.why, /no words/);
  for (const problem of [...goProblems, ...runnerProblems]) {
    const { why, next } = c.copyCause(problem);
    assert.notEqual(why, general.why, problem);
    assert.ok(!seen.has(why), problem);
    seen.add(why);
    assert.match(why, /\.$/, problem);
    if (!["asked", "interrupted", "connection_ended", "email_off"].includes(problem)) assert.match(next, /\.$/, problem);
  }
  // Copying again leads nowhere for these, and is not offered as the way.
  for (const problem of ["no_key", "both_forms", "too_many"]) assert.doesNotMatch(c.copyLine(box("info", copy("stopped", { problem })), undefined).next, /opy it again/, problem);
  assert.match(c.copyLine(box("info", copy("stopped", { problem: "mailbox_full" })), undefined).next, /Change size\)\. Then copy it again: it goes on where it was\.$/);
  assert.match(c.copyLine(box("info", copy("stopped", { problem: "mdbox" })), undefined).next, /Mailbox Conversion.*Then copy it again\.$/);
  // A copy with the WHM login goes by the account that the last look found.
  const gone = box("info", copy("stopped", { problem: "old_mailbox" })), next = (first) => c.copyLine(gone, undefined, first).next;
  assert.equal(next(), "Check in cPanel there that the mailbox still exists. Then copy it again: it goes on where it was.");
  assert.equal(next("look"), 'Press "Look again" first (next to Disconnect): the hosting account can have another name there now. Check in cPanel there, too, that the mailbox still exists. Then copy it again: it goes on where it was.');
  assert.match(next("sign_in"), /^Sign in to WHM again first, further down: the hosting account/);
  assert.equal(c.copyLine(box("info", copy("stopped", { problem: "mdbox" })), undefined, "look").next, c.copyLine(box("info", copy("stopped", { problem: "mdbox" })), undefined).next);
  // And so it is said to those who hear the page.
  const running = { ...move([box("info", copy("running"))]), copy: job(["info"]) };
  assert.match(c.copyNews(running, move([gone]), "look"), /Press "Look again" first/);
  assert.match(c.copyNews(running, { ...move([gone, box("sales", copy("running"))]), copy: job(["sales"]) }, "look"), /Press "Look again" first/);
  assert.ok(c.copyLine(box("info", copy("stopped", { problem: "mailbox_full" })), undefined).attention && !c.copyLine(box("info", copy("stopped", { problem: "asked" })), undefined).attention);
});

test("the copy as a whole says what it does or waits for", () => {
  const words = (change) => c.jobWords(job(["info"], change), false);
  assert.match(words({}).words, /You can close this page/);
  assert.deepEqual([words({}).wait, words({ waiting: "turn" }).wait, words({ waiting: "connection" }).wait], ["", "info", "warning"]);
  // That it waits, and not for whom.
  assert.equal(words({ waiting: "turn" }).words, "This copy waits until another website's mail is copied. It begins by itself then.");
  assert.match(words({ waiting: "connection" }).next, /^Connect to the old server again\. The copy then goes on where it was\.$/);
  assert.match(words({ waiting: "suspended" }).next, /^Resume the website\./);
  assert.match(words({ waiting: "retry", problem: "disk_full", retry_at: at }).words, /^The copy waits\. This server has no room for more mail\. Sifruno tries again by itself, next at .*10:05.*\.$/);
  assert.match(words({ waiting: "retry", problem: "disk_full" }).words, /by itself\.$/);
  assert.match(words({ waiting: "retry", problem: "disk_full" }).next, /df -h/);
  assert.equal(words({ stopping: true }).words, "The copy is stopping: the last messages are on their way.");
  const unsure = words({ stopping: true, problem: "no_answer" });
  assert.match(unsure.words, /has not confirmed it yet/);
  assert.match(unsure.next, /systemctl status sifruno-broker/);
});

test("a screen reader hears the start, a wait and the end, and no numbers that grow", () => {
  const on = (change, copied = 4) => move([box("info", copy("running", { copied }))], job(["info"], change));
  assert.match(c.copyNews(move([box("info")]), on({})), /^The old mail is being copied\./);
  assert.equal(c.copyNews(on({}), on({}, 5)), "");
  assert.match(c.copyNews(on({}), on({ waiting: "connection" })), /what it was to come from is not connected any more\..*Connect to the old server, or with a backup file/);
  assert.match(c.copyNews(on({ waiting: "connection" }), on({})), /^The old mail is being copied\./);
  const retry = c.copyNews(on({}), on({ waiting: "retry", problem: "old_server", retry_at: at }));
  assert.match(retry, /The old server does not answer/);
  assert.doesNotMatch(retry, /10:05/, "the same words each time it is tried");
  assert.equal(c.copyNews(on({ waiting: "retry", problem: "old_server" }), on({})), "", "trying again is no news");
  // The end, for all mailboxes and not only for the last one.
  const over = (...boxes) => c.copyNews(on({}), move(boxes));
  assert.equal(over(box("info", copy("done", { copied: 10, not_copied: 0 })), box("other")), "The copy is finished. 1 mailbox is copied to the end.");
  assert.equal(over(box("info", copy("done")), box("sales", copy("done", { not_copied: 2, copied: 8 }))), "The copy is finished. 2 mailboxes are copied to the end, but for 3 messages that could not be copied.");
  assert.equal(over(box("info", copy("done")), box("sales", copy("stopped", { problem: "asked" }))), "The copy has ended. 1 mailbox is copied to the end, but for 1 message that could not be copied. sales@shop.test: The copy was stopped. 4 of 10 messages copied, 5 left. 1 cannot be copied. Copy it again: it goes on where it was.");
  assert.equal(over(...["a", "b", "c", "d"].map((name) => box(name, copy("stopped", { problem: "mailbox_full" })))), "The copy has ended. 4 mailboxes are not copied to the end. The list says why.");
  assert.equal(over(), "The copy has ended.", "its mailbox was deleted");
  // What was new, of the mailboxes that were copied before.
  const again = (name, added, copied = 10, later = true) => box(name, copy("done", { found: copied, copied, not_copied: 0, added, later, up_to: at }));
  assert.equal(over(again("info", 0), again("sales", 0)), "The copy is finished. Nothing new on the old server. 2 mailboxes are copied to the end.");
  assert.equal(over(again("info", 2), again("sales", 1), again("first", 7, 7, false)), "The copy is finished. The last copy brought 3 new messages. Copied for the first time: first@shop.test (7 messages). 3 mailboxes are copied to the end.");
  assert.match(over(again("info", 1)), /brought 1 new message\./);
  assert.equal(over(again("info", 10, 10, false)), "The copy is finished. 1 mailbox is copied to the end.");
  // A mailbox that had to be left, once, while the others go on.
  const full = move([box("info", copy("stopped", { problem: "mailbox_full" })), box("sales", copy("running"))], job(["sales"]));
  assert.match(c.copyNews(move([box("info", copy("running")), box("sales")], job(["info", "sales"])), full), /^info@shop\.test: This mailbox is full\. .*Change size/);
  assert.equal(c.copyNews(full, full), "");
});

test("messages that may be here twice are said once, for the mailbox's owner", () => {
  assert.equal(c.doubledWords(copy("done")), "");
  assert.equal(c.doubledWords(undefined), "");
  assert.match(c.doubledWords(copy("done", { doubled: 1 })), /one message may be here twice\. The mailbox's owner can delete/);
  assert.match(c.doubledWords(copy("done", { doubled: 40 })), /up to 40 messages may be here twice\. The mailbox's owner can delete/);
});

test("the report names folder, date, size and reason, and never a subject", async () => {
  const report = { $schema: "x", name: "info", not_copied: [{ folder: "INBOX", date: at, bytes: 60e6, reason: "too_large" }, { folder: "Old", bytes: 0, reason: "empty", subject: "Secret" }, { folder: "Sent", bytes: 61e6, reason: "too_large" }], folders: [{ folder: "a/b", here: "Moved mail", reason: "too_deep" }] };
  const calls = server([200, report]);
  const got = await c.getCopyReport(id, "info");
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/email/move/report/info`);
  assert.deepEqual(got.not_copied[1], { folder: "Old", date: "", bytes: 0, reason: "empty" });
  assert.deepEqual(c.byReason(got.not_copied).map((g) => [g.why, g.messages.map((x) => x.folder)]), [["Larger than 50\u00a0MiB, the most the mail server here takes for one message", ["INBOX", "Sent"]], ["Its file on the old server is empty", ["Old"]]]);
  const words = ["too_large", "name_too_long", "odd_place", "empty", "compressed", "unreadable", "refused", "not_in_file"].map(c.messageReason);
  assert.equal(new Set(words).size, 8);
  for (const unknown of ["quite_new", "constructor"]) {
    assert.ok(!words.includes(c.messageReason(unknown)));
    assert.equal(c.messageReason(unknown), "It could not be copied");
    assert.equal(c.folderReason(unknown), "it could not be made here");
  }
  // What a backup file only names has no size, and there is a way to get it.
  const [large, named] = c.byReason([{ folder: "INBOX", date: at, bytes: 60e6, reason: "too_large" }, { folder: "Sent", date: at, bytes: 0, reason: "not_in_file" }]);
  assert.deepEqual([large.next, named.next], ["", "Connect to the old server over SSH or with the WHM login, and copy again."]);
  assert.match(named.why, /^The backup file only names it: its text is in a part of the file that Sifruno does not read/);
  assert.match(c.messageDetails(large.messages[0]), /2026, 57\u00a0MiB$/);
  assert.match(c.messageDetails(named.messages[0]), /2026$/);
  assert.match(c.messageDetails(got.not_copied[1]), /^Date not known, 0\u00a0B/);
  assert.equal(new Set(["too_deep", "name_unusable", "too_many", "folder_refused"].map(c.folderReason)).size, 4);
  for (const wrong of [null, { ...report, not_copied: null }, { ...report, folders: [{ folder: "a" }] }, { ...report, not_copied: [{ folder: "a", bytes: -1, reason: "empty" }] }, { ...report, unfetched: -1 }]) assert.equal(c.parseCopyReport(wrong), undefined);
  // Messages the old server listed and never handed over have no line of their own.
  assert.equal(got.unfetched, 0);
  assert.equal(c.parseCopyReport({ ...report, unfetched: 3 }).unfetched, 3);
  assert.match(c.unfetchedWords(1), /^The old server listed 1 message that .* Copy again to try it once more\.$/);
  assert.match(c.unfetchedWords(1, true), /^The old server listed 1 message that .* Connect to it over SSH or with the WHM login, and copy again to try it once more\.$/);
  assert.match(c.unfetchedWords(1200), /^The old server listed 1,200 messages that .* Copy again to try them once more\.$/);
  server([200, { ...report, name: "sales" }]);
  await assert.rejects(c.getCopyReport(id, "info"));
});

test("what happens to mail in Trash and Junk is said before a copy and after it", () => {
  for (const words of Object.values(c.trashWords)) {
    assert.match(words, /Trash (and|or) Junk/);
    assert.match(words, /30 days/);
    assert.match(words, /What someone wants to keep belongs in another folder\.$/);
  }
  const part = read("../email/MailCopyPart.tsx");
  assert.match(part, /\{\(finished \|\| ended \|\| usable && free\.size > 0 && !on\) && <p[^>]*data-testid="mail-copy-trash">\{finished \|\| ended \? trashWords\.after : trashWords\.before\}/);
  // Before the button in the order of reading.
  assert.ok(part.indexOf('data-testid="mail-copy-trash"') < part.indexOf('data-testid="mail-copy-start"'));
});

test("the card hands on what to press before a mailbox that was not found is copied again", () => {
  assert.match(read("../email/mail-move-state.ts"), /\n {4}first: lookFirst\(source\?\.via, \{ looked: look !== undefined, signedOut \}\),/);
  const state = read("../email/mail-copy-state.ts");
  assert.match(state, /copyNews\(was, record, latest\.current\.first\)/);
  assert.match(state, /\n {4}on, busy, failure, stale, connection, first, held,/);
  assert.match(read("../email/MailCopyPart.tsx"), /copyLine\(m, job, first\)/);
});

test("a copy is shown and can be stopped in every state of the connection", () => {
  const card = read("../email/MailMoveCard.tsx"), part = read("../email/MailCopyPart.tsx");
  assert.match(card, /\n {4}\{email\.hosted && record\.data && <MailCopyPart /, "the part goes with a stage of the card");
  assert.match(part, /\n {6}\{on && <BusyButton [^\n]*data-testid="mail-copy-stop">Stop</);
  assert.match(part, /\n {4}\{failure && <ProblemAlert /);
});
