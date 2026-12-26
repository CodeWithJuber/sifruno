// The card "Bring mailboxes from the old server" (mail-move.ts): it reads
// the server's answers strictly, starts from the right ticks, counts what
// fits, sends what a person chose in batches, and says of every address and
// every refusal what happened and what to do. The answers have the Go
// handler's shape (internal/api/website_email_move.go). No browser, no
// server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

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
const m = await import(moduleURL("mail-move"));

const id = "0123456789abcdef0123456789abcdef", migration = "f".repeat(32);
const MiB = 1024 * 1024;
const size = (mb) => `${mb / 1024} GiB`;
const record = (mailboxes = [], change = {}) => ({ $schema: "x", account_id: id, revision: 7, domain: "shop.test", offered: true, source_host: "old.example.net", mailboxes, ...change });
const box = (name, change = {}) => ({ name, status: "free", used_bytes: 100 * MiB, quota_bytes: 0, size_mb: 1024, password: "old", ...change });
const answer = (mailboxes, change = {}) => ({ domain: "shop.test", source_host: "old.example.net", source_user: "shop", mailboxes, others: [], account_bytes: 0, passwords_unread: false, ...change });
const look = (mailboxes, change) => m.parseMailMoveLook(answer(mailboxes, change));
const email = (change = {}) => ({ allowance_mb: 20 * 1024, mailboxes: [], forwarders: [], ...change });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-25T10:15:00Z" };

function server(...answers) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, body: init.body && JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] });
    const next = answers.shift() ?? [500, {}];
    if (next === "cut") throw new TypeError("fetch failed");
    return new Response(JSON.stringify(next[1]), { status: next[0], headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("the record is read strictly", async () => {
  const calls = server([200, record([{ name: "info", state: "ready", password: "old" }, { name: "sales", state: "needs_password", password: "old", problem: "hash_refused", again: true }])]);
  const move = await m.getMailMove(id);
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/email/move`);
  assert.deepEqual(move.mailboxes, [{ name: "info", state: "ready", password: "old", problem: "", again: false, copy_until: "", finish: "" }, { name: "sales", state: "needs_password", password: "old", problem: "hash_refused", again: true, copy_until: "", finish: "" }]);
  // Neither host nor mailboxes: a website that did not come from cPanel.
  assert.equal(m.parseMailMove(record([], { source_host: undefined, offered: false })).source_host, "");
  for (const wrong of [null, [], {}, record([{ name: "info", state: "done", password: "old" }]), record([{ name: "", state: "ready", password: "old" }]), record([], { offered: undefined }), record([], { account_id: "x" }), record(undefined, { mailboxes: null })])
    assert.equal(m.parseMailMove(wrong), undefined, JSON.stringify(wrong));
  server([200, record([], { account_id: "a".repeat(32) })]);
  await assert.rejects(m.getMailMove(id), /could not be loaded/);
  server([503, { status: 503, detail: "Older.", next: "Restart it." }]);
  await assert.rejects(m.getMailMove(id), (error) => error.why === "Older." && error.next === "Restart it." && error.status === 503);
});

test("a look is read strictly", () => {
  const got = look([box("info"), box("alt", { password: "new", suspended: true, format: "mdbox" })], { others: [{ domain: "shop2.test", mailboxes: 4 }], account_bytes: 9 });
  assert.deepEqual(got.mailboxes[0], { name: "info", status: "free", used_bytes: 100 * MiB, quota_bytes: 0, size_mb: 1024, password: "old", problem: "", suspended: false, format: "", missing: 0 });
  assert.deepEqual(look([box("info", { status: "unfinished", password: "new", problem: "hash_refused" })]).mailboxes[0].problem, "hash_refused");
  assert.deepEqual([got.mailboxes[1].suspended, got.mailboxes[1].format, got.others, got.account_bytes], [true, "mdbox", [{ domain: "shop2.test", mailboxes: 4 }], 9]);
  for (const wrong of [box("info", { status: "maybe" }), box("info", { password: "hash" }), box("info", { used_bytes: -1 }), box(""), box("info", { format: "mbox" }), box("info", { problem: "cut off" }), box("info", { missing: -1 })]) assert.equal(m.parseMailMoveLook(answer([wrong])), undefined, JSON.stringify(wrong));
  assert.equal(m.parseMailMoveLook(answer([], { passwords_unread: "no" })), undefined);
});

test("a look into a backup file says up to when its mail goes, and what was left out", () => {
  const newest = "2026-12-20T08:00:00Z", of = (file, change = {}) => m.parseMailMoveLook(answer([box("info")], { source_host: "", file, ...change }));
  assert.deepEqual(of({ newest, left_out: 2 }).file, { newest, left_out: 2 });
  assert.deepEqual(of({}).file, { newest: "", left_out: 0 });
  assert.ok(!("file" in look([box("info")])), "a look at the old server");
  for (const wrong of [{ newest: 5 }, { left_out: -1 }]) assert.equal(of(wrong), undefined, JSON.stringify(wrong));
  const said = (newest, ...boxes) => m.fileWords({ newest }, of({ newest }, { mailboxes: boxes }).mailboxes), empty = box("sales", { used_bytes: 0 });
  assert.match(said(newest, box("info"), empty), /^The newest message in it is from .*2026.*\. Mail that came to the old server after the backup was made is not in it\.$/);
  assert.equal(said("", empty), "It has no mail of this domain.");
  assert.equal(said(""), "It has no mail of this domain.");
  // Mail that nobody can date here is mail all the same.
  const undated = "It has mail of this domain, but no date that says up to when. Mail that came to the old server after the backup was made is not in it.";
  for (const mail of [box("info", { used_bytes: 4000, format: "mdbox" }), box("info", { used_bytes: 0, format: "mdbox" }), box("info"), box("info", { used_bytes: 0, missing: 1 })]) assert.equal(said("", empty, mail), undated, JSON.stringify(mail));
  assert.match(said(newest, box("info"), box("alt", { format: "mdbox" })), /^The newest message that Sifruno can read in it is from .*2026/);
  assert.equal(m.leftOutWords(0), "");
  // All that the server counts there (cpmove's Mail.LeftOut), and not links alone.
  const why = "That happens to links that are no messages of their own, to special files, and to what lies too deep or in a folder whose name no mailbox can have. If a message is missing here, that can be why.";
  assert.equal(m.leftOutWords(1), `1 entry among its mail was left out. ${why}`);
  assert.equal(m.leftOutWords(1200), `1,200 entries among its mail were left out. ${why}`);
  // Nothing on an old server was taken away, so no word of it.
  assert.equal(m.disconnectedWords({ removed_from_source: true, detail: "What was unpacked was deleted." }, true), "Disconnected. What was unpacked was deleted.");
});

test("an upload without its good end claims only what the page can know", () => {
  const problem = (change = {}) => ({ what: "x", why: "The server's words.", next: "Do this.", technical: "t", status: 422, code: "", ...change }), says = (p, all) => { const { what, why, next } = m.uploadProblem(p, all); return `${what} ${why} ${next}`; };
  const cannotTell = /^This page cannot tell whether the server took the backup file\. /, kept = /What the server unpacked all the same is deleted after 24 hours\.$/;
  // A refusal is one, whenever it came. A line that broke on the way too.
  for (const [p, all] of [[problem(), true], [problem(), false], [problem({ status: 503 }), true], [problem({ status: 0 }), false], [problem({ status: 504 }), false]]) assert.equal(says(p, all), "The backup file was not taken. The server's words. Do this.");
  for (const status of [0, 502, 504]) assert.ok(cannotTell.test(says(problem({ status }), true)) && kept.test(says(problem({ status }), true)) && !says(problem({ status }), true).includes("The server's words."), String(status));
  // The panel's own word that it does not know.
  for (const all of [true, false]) assert.equal(says(problem({ status: 503, code: "stopped" }), all), "This page cannot tell whether the server took the backup file. The server's words. Do this.");
  assert.equal(m.uploadStopped(false), "The upload was stopped. Nothing of the file was kept.");
  assert.ok(!/[Nn]othing/.test(m.uploadStopped(true)) && kept.test(m.uploadStopped(true)));
  // Once all is sent there is no Stop that could come too late.
  const card = read("../email/MailMoveCard.tsx"), state = read("../email/mail-move-state.ts");
  assert.match(card, /\{!sent \? buttons : sent\.sent < sent\.total && <Button [^>]*onClick=\{move\.stopUpload\}/);
  assert.match(state, /\(sent, total\) => \{ all = sent >= total; /);
  assert.match(state, /if \(!controller\.signal\.aborted\) throw error;\n {10}if \(mounted\.current\) setNotice\(uploadStopped\(all\)\);/);
  assert.match(state, /\(problem\) => uploadProblem\(problem, all\)\);/);
});

test("what comes along with its old password starts ticked, and choices stay after another look", () => {
  const first = look([box("info"), box("locked", { password: "new", size_mb: 50 }), box("here", { status: "mailbox" })]);
  const choices = m.choicesOf(first, {});
  assert.deepEqual(choices, { info: { ticked: true, size_mb: 1024, password: "" }, locked: { ticked: false, size_mb: 50, password: "" } });
  const own = { info: { ticked: false, size_mb: 2048, password: "" }, locked: { ticked: true, size_mb: 50, password: "a new one" } };
  assert.deepEqual(m.choicesOf(first, own), own);
  // Its old password can come along after all: the typed one is not sent.
  assert.deepEqual(m.choicesOf(look([box("locked")]), own), { locked: { ticked: true, size_mb: 50, password: "" } });
  // A mailbox may be named like something every object has.
  assert.deepEqual(m.choicesOf(look([box("constructor")]), {}).constructor, { ticked: true, size_mb: 1024, password: "" });
});

test("a look follows what has happened here since", () => {
  const seen = look([box("new"), box("made"), box("cut", { status: "free" }), box("own"), box("pass"), box("gone", { status: "moved" }), box("kept"), box("x y", { status: "name" })]);
  const now = m.lookNow(seen, email({ mailboxes: [{ name: "own", quota_mb: 1 }, { name: "cut", quota_mb: 1 }, { name: "kept", quota_mb: 1 }], forwarders: [{ name: "pass" }] }),
    [{ name: "made", state: "ready", password: "old", problem: "", again: false }, { name: "cut", state: "needs_password", password: "old", problem: "interrupted", again: true }, { name: "kept", state: "needs_password", password: "old", problem: "interrupted", again: false }]);
  assert.deepEqual(now.mailboxes.map((b) => [b.name, b.status]), [["new", "free"], ["made", "moved"], ["cut", "unfinished"], ["own", "mailbox"], ["pass", "forwarder"], ["gone", "free"], ["kept", "mailbox"], ["x y", "name"]]);
  // One the mail server did not take the old password of, or that was to get
  // a new one, needs a new one now, whatever the look said before.
  const again = (change) => { const b = m.lookNow(look([box("info")]), email({ mailboxes: [{ name: "info", quota_mb: 1 }] }), [{ name: "info", state: "needs_password", password: "old", problem: "interrupted", again: true, ...change }]).mailboxes[0]; return [b.status, b.password, b.problem]; };
  assert.deepEqual(again({}), ["unfinished", "old", "interrupted"]);
  assert.deepEqual(again({ problem: "hash_refused" }), ["unfinished", "new", "hash_refused"]);
  assert.deepEqual(again({ password: "new" }), ["unfinished", "new", "interrupted"]);
});

test("a newer look wins over the record until that is read again", () => {
  // The record says that info is here; the look found that it is gone.
  const page = email(), old = record([{ name: "info", state: "ready", password: "old", problem: "", again: false }]);
  const seen = { look: look([box("info")]), email: page, record: old };
  assert.equal(m.lookOf(seen, page, old).mailboxes[0].status, "free");
  assert.equal(m.lookOf(seen, page, { ...old }).mailboxes[0].status, "moved", "read again since");
  assert.equal(m.lookOf(seen, email({ forwarders: [{ name: "info" }] }), record([])).mailboxes[0].status, "forwarder");
});

test("what does not fit is said before anything is sent", () => {
  const two = look([box("a", { size_mb: 12 * 1024 }), box("b", { size_mb: 12 * 1024 })]);
  const check = (e, l, own = {}) => m.checkChoices(e, l, m.choicesOf(l, own), size);
  assert.deepEqual(check(email(), two), { no_password: [], problem: "The mailboxes need 24 GiB and this website may use 20 GiB. Raise the email allowance, or make some smaller.", allowance: true });
  assert.equal(check(email({ allowance_mb: 24 * 1024 }), two).problem, "", "exactly all of it fits");
  assert.match(check(email({ allowance_mb: 24 * 1024, mailboxes: [{ name: "old", quota_mb: 1024 }] }), two).problem, /^With these, the mailboxes need 25 GiB/);
  // One that is brought again is in the count already.
  const again = look([box("a", { status: "unfinished", size_mb: 1024 })]);
  assert.equal(check(email({ allowance_mb: 1024, mailboxes: [{ name: "a", quota_mb: 1024 }] }), again).problem, "");
  assert.equal(check(email(), look([box("a", { password: "new" })])).problem, "Tick at least one mailbox.");
  const many = Array.from({ length: 99 }, (_, i) => ({ name: `m${i}`, quota_mb: 1 }));
  assert.equal(check(email({ allowance_mb: 1e6, mailboxes: many }), look([box("a")])).problem, "");
  assert.match(check(email({ allowance_mb: 1e6, mailboxes: many }), look([box("a"), box("b")])).problem, /at most 100 mailboxes, and with these it would have 101/);
  const lacking = look([box("a", { password: "new" }), box("b", { password: "new" }), box("c", { password: "new" })]);
  assert.deepEqual(check(email(), lacking, { a: { ticked: true, size_mb: 50, password: "" }, b: { ticked: true, size_mb: 50, password: "long enough" } }).no_password, ["a"]);
});

test("the ticked mailboxes are sent ten at a time, a new password only where one is needed", async () => {
  const seen = look([...Array.from({ length: 11 }, (_, i) => box(`m${i}`)), box("left"), box("locked", { password: "new" })]);
  const parts = m.batches(seen, m.choicesOf(seen, { left: { ticked: false, size_mb: 1, password: "" }, m0: { ticked: true, size_mb: 77, password: "never" }, locked: { ticked: true, size_mb: 50, password: "a new one" } }));
  assert.deepEqual(parts.map((p) => p.length), [10, 2]);
  assert.deepEqual(parts[0][0], { name: "m0", size_mb: 77, password: "old" });
  assert.deepEqual(parts[1], [{ name: "m10", size_mb: 1024, password: "old" }, { name: "locked", size_mb: 50, password: "new", new_password: "a new one" }]);
  const calls = server([200, session], [200, record([{ name: "m0", state: "ready", password: "old" }], { revision: 8 })]);
  const made = await m.bringMailboxes(id, 7, migration, parts[1]);
  assert.equal(made.revision, 8);
  assert.deepEqual([calls[1].url, calls[1].csrf, calls[1].body], [`/api/v1/websites/sites/${id}/email/move/mailboxes`, session.csrf_token, { expected_revision: 7, migration, mailboxes: parts[1] }]);
  const looked = server([200, session], [200, answer([box("info")])]);
  assert.equal((await m.lookMailMove(id, 7, migration)).mailboxes.length, 1);
  assert.deepEqual([looked[1].url, looked[1].body], [`/api/v1/websites/sites/${id}/email/move/look`, { expected_revision: 7, migration }]);
});

test("a refusal keeps the server's words and its code, and no password", async () => {
  const problem = async (work, what = "It failed.") => { try { await work(); } catch (error) { return m.mailMoveProblem(error, what); } assert.fail("it did not fail"); };
  const secret = [{ name: "a", size_mb: 50, password: "new", new_password: "S3cret-typed-here" }];
  for (const code of ["ended", "signed_out", "changed", "stopped"]) {
    server([200, session], [409, { status: 409, title: "Conflict", detail: "Why.", next: "Next.", technical: "tech", code }]);
    const got = await problem(() => m.bringMailboxes(id, 7, migration, secret));
    assert.deepEqual([got.what, got.why, got.next, got.status, got.code], ["It failed.", "Why.", "Next.", 409, code]);
    assert.match(got.technical, /returned HTTP 409 \(Conflict\)\ntech/);
    assert.ok(!JSON.stringify(got).includes("S3cret"));
  }
  server([200, session], [409, { status: 409, detail: "Why.", next: "Next.", code: "constructor" }]);
  assert.equal((await problem(() => m.lookMailMove(id, 7, migration))).code, "");
  // No answer to a change is not a no.
  server([200, session], "cut");
  const lost = await problem(() => m.bringMailboxes(id, 7, migration, secret));
  assert.deepEqual([lost.code, lost.why, lost.next], ["stopped", "The server's answer did not arrive, so the panel cannot tell which mailboxes were made.", "Look at the list of mailboxes, then bring the ones that are missing."]);
  assert.ok(!JSON.stringify(lost).includes("S3cret"));
  server([200, session], [200, { half: true }]);
  assert.equal((await problem(() => m.bringMailboxes(id, 7, migration, secret))).code, "stopped");
  // Nor is a proxy's or a crash's. The server's own refusal has a next step.
  server([200, session], [502, {}]);
  assert.equal((await problem(() => m.bringMailboxes(id, 7, migration, secret))).code, "stopped");
  server([200, session], [503, { status: 503, detail: "Why.", next: "Next." }]);
  assert.deepEqual(await problem(() => m.bringMailboxes(id, 7, migration, secret)).then((got) => [got.why, got.code]), ["Why.", ""]);
  // Nothing was sent without a session.
  server("cut");
  assert.equal((await problem(() => m.bringMailboxes(id, 7, migration, secret))).code, "");
  server([401, {}]);
  assert.equal((await problem(() => m.bringMailboxes(id, 7, migration, secret))).next, "Sign in again, then open this page again.");
  assert.equal(m.mailMoveProblem(new TypeError("x"), "It failed.").why, "Something unexpected went wrong in the panel.");
});

// ---- The connection --------------------------------------------------------------

test("without the WHM login the card asks for it again, and mail goes on over the connection that is open", () => {
  const at = (change) => m.stageOf({ source: true, asked: false, signedOut: false, looked: false, looking: false, ...change });
  assert.equal(at({ source: false }), "closed");
  assert.equal(at({ source: false, asked: true, signedOut: true }), "connect");
  assert.equal(at({}), "confirm");
  assert.equal(at({ looking: true }), "looking");
  assert.equal(at({ looked: true, looking: true }), "choose");
  assert.equal(at({ signedOut: true }), "sign_in");
  assert.equal(at({ signedOut: true, looked: true }), "sign_in");
  // The login is back, and the look that shows it is on its way.
  assert.equal(at({ signedOut: true, looking: true }), "looking");
  assert.equal(at({ signedOut: true, looked: true, looking: true }), "choose");
  assert.equal(m.copyOver("one", { looked: false, signedOut: false }), undefined, "nobody knows yet whether its key works");
  assert.equal(m.copyOver("one", { looked: true, signedOut: false }), "one");
  assert.equal(m.copyOver("one", { looked: false, signedOut: true }), "one");
  assert.equal(m.copyOver(undefined, { looked: false, signedOut: true }), undefined);
  // What is pressed before a mailbox that was not found is copied again.
  assert.equal(m.lookFirst("whm", { looked: true, signedOut: false }), "look");
  assert.equal(m.lookFirst("whm", { looked: true, signedOut: true }), "sign_in");
  assert.equal(m.lookFirst("whm", { looked: false, signedOut: false }), undefined, "neither is on the page");
  for (const via of ["", "mail_file", undefined]) assert.equal(m.lookFirst(via, { looked: true, signedOut: false }), undefined);
});

test("with the WHM login one key is confirmed with one button; over SSH a person picks the one the old server prints", () => {
  const source = (change) => ({ via: "whm", pinned_fingerprint: "", host_keys: [{ type: "ssh-rsa", fingerprint: "SHA256:r" }, { type: "ssh-ed25519", fingerprint: "SHA256:e" }], ...change });
  assert.equal(m.keyToConfirm(source()), "SHA256:e");
  assert.equal(m.keyToConfirm(source({ via: "" })), "");
  assert.equal(m.keyToConfirm(source({ via: "", pinned_fingerprint: "SHA256:r" })), "SHA256:r");
  assert.equal(m.keyToConfirm(source({ pinned_fingerprint: "SHA256:r" })), "SHA256:r");
  assert.equal(m.keyToConfirm(source({ host_keys: [] })), "");
});

test("the card offers the ways to connect as the page that moves a website does, and keeps no login", () => {
  const card = read("../email/MailMoveCard.tsx"), page = read("../MoveWebsite.tsx"), state = read("../email/mail-move-state.ts");
  for (const words of ["No WHM login? Use SSH", "Use the WHM login instead"]) for (const file of [card, page]) assert.ok(file.includes(words), words);
  for (const part of ["WHMLoginForm", "ConfirmHostKey", "AddKeyLine", "SSHAddressFields"]) for (const file of [card, page]) assert.ok(file.includes(`<${part} `), part);
  // A fingerprint is compared by eye, also on a page that reads right to left.
  for (const id of ["move-certificate-fingerprint", "move-fp"]) assert.match(read("../MoveParts.tsx"), new RegExp(`<code dir="ltr"[^>]*data-testid="${id}"`));
  // What was typed goes with the form, whichever way that is left.
  assert.match(card, /last\.current = stage;[\s\S]*?empty\(\);[^\n]*\n[\s\S]*?\}, \[stage\]\);/);
  assert.match(card, /const switchWay = [^\n]*whm\.empty\(\)/);
  assert.match(card, /onConnect=\{\(login\) => void move\.connectWHM\(login, whm\.secret, whm\.empty\)\}/);
  assert.doesNotMatch(card + state + read("../MoveParts.tsx"), /(local|session)Storage/);
});

test("signing in again gives the open connection its login, and makes and closes none", () => {
  const state = read("../email/mail-move-state.ts"), card = read("../email/MailMoveCard.tsx");
  assert.match(state, /if \(problem\.code === "signed_out" \|\| step === "look"\) setSignedOut\(problem\.code === "signed_out"\);/);
  const signIn = state.match(/\n    signIn: async [\s\S]*?\n    \},/)[0];
  assert.match(signIn, /await signInWHM\(source\.id, login, kind\);/);
  assert.doesNotMatch(signIn, /connectWHM\(|openSource|cancelSource|closeSource|take\(|setSourceId/);
  // Only Disconnect and Finish close a connection, and only the one shown.
  assert.deepEqual(state.match(/(cancelSource|closeSource)\([^)]*\)/g), ["cancelSource(migration)", "closeSource(source.id)", "closeSource(source.id)"]);
  // There, nothing on the card makes another connection.
  const form = card.match(/stage === "sign_in" && source && <>[\s\S]*?\n    <\/>\}/)[0];
  assert.match(form, /<WHMLoginForm form=\{whm\} server=\{source\.host\}[^\n]*move\.signIn\(login, whm\.secret, whm\.empty\)[^\n]*>\{disconnect\}<\/WHMLoginForm>/);
  assert.doesNotMatch(form, /connectForm|switchWay|move\.connect/);
  assert.match(state, /if \(opened\.via === "server"\) \{ leave\(\); return; \}/, "that is no cPanel server");
  // What an upload brought is looked through at once.
  assert.match(state, /void lookThrough\(received\.id\);/);
  // The guard of an upload would ask before the connection goes into the address.
  assert.match(state, /if \(!received \|\| upload\) return;\n[\s\S]{0,60}take\(received\);/);
});

test("the look and bringing wait longer than the server does, which asks WHM first", () => {
  const minutes = (name) => Number(read("./mail-move.ts").match(new RegExp(`const ${name} = (\\d+) \\* 60 \\* 1000;`))?.[1]);
  const seconds = (file, name) => { const [, n, unit] = read(`../../../${file}`).match(new RegExp(`${name}\\s*=[^\\n]*?(\\d+) ?\\* ?time\\.(Second|Minute)`)); return Number(n) * (unit === "Minute" ? 60 : 1); };
  const source = seconds("internal/whmsource/mail.go", "mailTimeout"), forwards = seconds("internal/whmsource/mail.go", "forwardsTimeout"), old = seconds("internal/hostaccounts/mailmove.go", "mailMoveSourceTimeout");
  assert.ok(minutes("lookTimeoutMs") * 60 > source + forwards + old);
  assert.ok(minutes("bringTimeoutMs") * 60 > source + old + seconds("internal/hostaccounts/mailmove.go", "mailMoveTimeout"));
});

test("a refusal says how many mailboxes the requests before it made", () => {
  const why = (code, done, total) => m.notMade({ what: "It failed.", why: "Why.", next: "", technical: "", status: 409, code }, done, total).why;
  assert.equal(why("changed", 0, 12), "Why. No mailbox was made.");
  assert.equal(why("changed", 10, 12), "Why. 10 of 12 mailboxes are here, and the others were not made.");
  assert.equal(why("ended", 1, 2), "Why. 1 of 2 mailboxes is here, and the others were not made.");
  assert.equal(why("stopped", 10, 12), "Why.", "some of this request's own may be here");
});

test("the words for what was made", () => {
  const ready = (n, password) => Array.from({ length: n }, () => ({ state: "ready", password }));
  assert.equal(m.madeWords([]), "");
  assert.equal(m.madeWords([{ state: "needs_password", password: "old" }]), "");
  assert.equal(m.madeWords(ready(1, "old")), "1 mailbox is here, with its old password");
  assert.equal(m.madeWords([...ready(3, "old"), { state: "making", password: "old" }]), "3 mailboxes are here, with their old passwords");
  assert.equal(m.madeWords(ready(1, "new")), "1 mailbox is here, with a new password");
  assert.equal(m.madeWords([...ready(2, "old"), ...ready(1, "new")]), "3 mailboxes are here: 2 with their old passwords, 1 with a new one");
  const words = (change) => m.unfinishedWords({ name: "a", state: "needs_password", password: "old", problem: "interrupted", again: true, ...change });
  // A person may have typed its password, and then somebody does know it.
  assert.equal(words(), "It was not finished, and Sifruno cannot tell which password it has. Set a password for it in the list above, or connect to the old server and bring it again.");
  assert.match(words({ again: false }), /or delete it there and bring it again\.$/);
  assert.match(m.unfinishedWords({ name: "a", state: "needs_password", password: "old", problem: "interrupted", again: true }, true), /in the list above, or bring it again below\.$/);
  assert.match(words({ problem: "hash_refused" }), /^The mail server did not take its old password.* bring it again with a new one\.$/);
  assert.match(words({ state: "making" }), /Reload the page in a minute/);
  const open = { state: "needs_password", password: "old" };
  assert.equal(m.broughtWords(ready(2, "old")), "2 mailboxes are here, with their old passwords.");
  assert.equal(m.broughtWords([...ready(1, "old"), open]), "1 mailbox is here, with its old password. One mailbox is not finished.");
  assert.equal(m.broughtWords([open, open]), "2 mailboxes are not finished.", "not a full stop alone");
});

test("every address says why it stays, or what to know before it comes", () => {
  const one = (change) => look([box("info", change)]).mailboxes[0];
  assert.equal(m.staysWords(one({})), "");
  assert.equal(m.staysWords(one({ status: "unfinished" })), "");
  assert.equal(m.staysWords(one({ status: "moved" })), "", "it came along");
  assert.equal(m.staysWords(one({ status: "mailbox" })), "exists here already. Its mail is not touched.");
  for (const status of ["forwarder", "name"]) assert.match(m.staysWords(one({ status })), /\.$/, status);
  assert.deepEqual(m.boxNotes(one({}), 1024, false), []);
  assert.deepEqual(m.boxNotes(one({ password: "new" }), 1024, false), ["Its old password is in a form that cannot come along."]);
  assert.deepEqual(m.boxNotes(one({ password: "new" }), 1024, true), [], "said once for all of them");
  assert.match(m.boxNotes(one({ password: "new", suspended: true }), 1024, true)[0], /suspended on the old server/);
  assert.deepEqual(m.boxNotes(one({ status: "unfinished" }), 1024, false), ["It is here, but was not finished. Bring it again."]);
  assert.deepEqual(m.boxNotes(one({ status: "unfinished", password: "new", problem: "interrupted" }), 1024, false), ["It is here, but was not finished. Set a new password, then bring it again."]);
  assert.deepEqual(m.boxNotes(one({ status: "unfinished", password: "new", problem: "hash_refused" }), 1024, false), ["It is here, but the mail server did not take its old password. Set a new one, then bring it again."]);
  assert.match(m.boxNotes(one({}), 99, false)[0], /holds more on the old server/);
  // Messages that a backup file only names: what happened, why, and what brings them.
  const why = "in a part of the file that Sifruno does not read, such as another domain's mail. A copy from the old server over SSH or with the WHM login brings";
  assert.deepEqual(m.boxNotes(one({ missing: 1 }), 1024, false), [`The backup file only names 1 of its messages: the text of it is ${why} it.`]);
  assert.deepEqual(m.boxNotes(one({ missing: 1200 }), 1024, false), [`The backup file only names 1,200 of its messages: their text is ${why} them.`]);
  assert.equal(m.othersWords({ domain: "shop2.test", mailboxes: 4 }), "4 addresses of shop2.test stay on the old server. To bring them, first add shop2.test as a website here, then open its Email page.");
  assert.match(m.othersWords({ domain: "shop2.test", mailboxes: 1 }), /^1 address of shop2\.test stays .* bring it,/);
  const forms = look([box("a", { format: "mdbox" }), box("b", { format: "both" }), box("c", { format: "mdbox", status: "mailbox" })]);
  assert.deepEqual([m.unreadableMail(forms, "mdbox"), m.unreadableMail(forms, "both")], [["a@shop.test"], ["b@shop.test"]]);
  assert.match(m.disconnectedWords({ removed_from_source: true, detail: "x" }), /no longer accepts Sifruno's key/);
  assert.match(m.disconnectedWords({ removed_from_source: false, detail: "Remove the line yourself." }), /deleted its key\. Remove the line yourself\.$/);
});

test("the card says what is not here, and that the old account stays until the move is finished", () => {
  const card = read("../email/MailMoveCard.tsx");
  assert.match(card, /\{ready\.some\(\(m\) => m\.finish === ""\) && ready\.every\(\(m\) => !m\.copy\) && <div><strong>\{ready\.length === 1 \? "Its" : "Their"\} old mail is not here yet\./);
  assert.match(card, /New mail still arrives on the old server for as long as the domain's MX record points there/);
  assert.match(card, /Once the old mail is here, this card leads you through moving the new mail too\./);
  assert.match(card, /\{!ended && <AlertDescription[\s\S]*Keep the account on the old server until the move is finished\./);
  assert.doesNotMatch(card, /Leave the MX record|cannot do that yet/);
});

test("whoever connected can disconnect and hears when it failed, with email off and on a suspended website", () => {
  const card = read("../email/MailMoveCard.tsx"), panel = read("../email/WebsiteEmailPanel.tsx");
  assert.match(panel, /\n {4}\{allows\("move\/mailboxes"\) && <MailMoveCard /, "the card does not go with email");
  const [closed] = card.match(/\{!usable && <>[\s\S]*?<\/>\}/) ?? [""];
  assert.match(closed, /\{problem\}\s+\{source && <div>\{disconnect\}<\/div>\}/);
});

test("the page's list is read before the card says that mailboxes are here", () => {
  const state = read("../email/mail-move-state.ts"), panel = read("../email/WebsiteEmailPanel.tsx");
  assert.match(state, /await refresh\(last\);[\s\S]*?\} finally \{\s+if \(mounted\.current\) setProgress\(undefined\);/);
  // "Email is on. Make a mailbox next." is over then.
  assert.match(panel, /onBring=\{change\.reset\}/);
});

test("where a move says that mail stays, it says what the mailboxes need", () => {
  for (const file of ["../MoveWebsite.tsx", "../move/MoveQueue.tsx", "../../../internal/cpmove/read.go"]) {
    const [words] = read(file).match(/If this server hosts email[^\n]*Email page[^\n<"]*/) ?? [""];
    assert.match(words, /email is on for the website|turn it on for the website/, file);
    assert.match(words, /WHM login for root,? or root SSH/, file);
    assert.match(words, /brings (its|the) mailboxes.*old mail and (then its|the domain's) new mail/, file);
    assert.doesNotMatch(read(file), /Email[^\n.]* stay (on|with) the old (server|host)(?! for now)/, `${file}: it stays until someone moves it`);
  }
});
