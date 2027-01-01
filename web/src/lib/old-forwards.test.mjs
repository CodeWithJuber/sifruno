// The part "Forwarders on the old server" (old-forwards.ts, and the reading of
// it in mail-move.ts): what the broker says is read strictly without spoiling
// the mailboxes, every row says what became of the address here or what
// stands in the way, the ticked ones are made one after the other through the
// routes for forwarders and the catch-all, and what is missing when the
// domain's mail is switched is said only as far as it is known. The answers
// have the Go types' shape, which are read here (hostaccounts/mailforwards.go).
// No browser, no server.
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
const o = await import(moduleURL("old-forwards")), m = await import(moduleURL("mail-move"));
// All that notHere says, as one text.
const notHereWords = (...of) => { const { first, lead, list, rest } = o.notHere(...of); return [first, lead, ...list, rest].filter(Boolean).join(" "); };

const id = "0123456789abcdef0123456789abcdef", domain = "shop.test";
const box = (name) => ({ name, status: "free", used_bytes: 1, quota_bytes: 0, size_mb: 1024, password: "old" });
const there = (forwarding, mailboxes = []) => m.parseMailMoveLook({ domain, source_host: "old.example.net", source_user: "shop", mailboxes: mailboxes.map(box), others: [], account_bytes: 0, passwords_unread: false, forwarding });
const none = { status: "none", to: [] };
const forwarding = (forwarders = [], change = {}) => ({ unread: [], forwarders, default: none, autoresponders: [], lists: [], ...change });
const f = (name, to, why) => ({ name, status: "free", to, ...(why && { why }) });
const here = (change = {}) => ({ domain, mailboxes: [], forwarders: [], catch_all: "", forwarders_off: false, ...change });
const named = (...names) => names.map((name) => ({ name }));
const row = (rows, name) => rows.find((one) => one.name === name);
const all = ["forwarders", "default", "domain", "autoresponders", "lists"];

// ---- Reading --------------------------------------------------------------------

test("the kinds, the parts and the fields are the broker's", () => {
  const go = read("../../../internal/hostaccounts/mailforwards.go"), source = read("../../../internal/cpsource/forwards.go");
  const constants = (text, prefix) => [...text.matchAll(new RegExp(`^\\t${prefix}[A-Z][A-Za-z]* += "([a-z_]+)"`, "gm"))].map(([, value]) => value);
  const statuses = ["free", "here", "other", "mailbox", "taken", "needs_mailbox", "stays", "none"];
  assert.deepEqual([...m.oldWhys].sort(), [...constants(source, "Forward"), ...constants(go, "OldForward").filter((one) => !statuses.includes(one))].sort());
  assert.deepEqual([...m.oldParts], constants(go, "OldPart"));
  const fields = (type) => [...go.match(new RegExp(`type ${type} struct \\{\\n([\\s\\S]*?)\\n\\}`))[1].matchAll(/`json:"([a-z_]+)/g)].map(([, name]) => name);
  assert.deepEqual(fields("OldForwarding"), ["unread", "forwarders", "default", "domain_to", "autoresponders", "lists"]);
  assert.deepEqual([fields("OldForwarder"), fields("OldDefault")], [["name", "status", "to", "why"], ["status", "name", "to", "why"]]);
});

test("forwarders are read strictly, and never spoil the mailboxes", () => {
  const full = forwarding([f("team", ["a@b.test"]), { name: "ticket", status: "stays", to: [], why: "program" }], { default: { status: "needs_mailbox", name: "info", to: [] }, domain_to: "new.test", autoresponders: ["away"], lists: ["news"], unread: [] });
  assert.deepEqual(there(full).forwarding, { unread: [], forwarders: [{ name: "team", to: ["a@b.test"], why: "" }, { name: "ticket", to: [], why: "program" }], default: { none: false, name: "info", to: [], why: "" }, domain_to: "new.test", autoresponders: ["away"], lists: ["news"] });
  // An older broker says nothing, and so does the page.
  assert.equal("forwarding" in there(undefined), false);
  assert.deepEqual([o.oldRows(there(undefined), here()), o.extraWords(there(undefined)), o.nothingThere(there(undefined))], [[], [], false]);
  // A newer broker's kind is one the page does not know, and stays.
  assert.equal(there(forwarding([f("x", [], "carrier_pigeon")])).forwarding.forwarders[0].why, "unknown");
  for (const wrong of [null, "x", [], {}, { ...full, unread: null }, { ...full, unread: ["mail"] }, { ...full, forwarders: null }, { ...full, forwarders: [f("", ["a@b.test"])] }, { ...full, forwarders: [f("x", [])] },
    { ...full, forwarders: [f("x", "a@b.test")] }, { ...full, forwarders: [f("x", Array(11).fill("a@b.test"))] }, { ...full, forwarders: [f("x", ["a@b.test"], "<b>")] }, { ...full, forwarders: Array(1001).fill(f("x", ["a@b.test"])) },
    { ...full, autoresponders: undefined }, { ...full, lists: [7] }, { ...full, domain_to: 7 }, { ...full, default: undefined }, { ...full, unread: ["default"] }, { ...full, default: { status: "free", to: [] } }, { ...full, default: { status: "stays", to: "x", why: "user" } }]) {
    const look = there(wrong, ["info"]);
    assert.equal(look.mailboxes.length, 1, JSON.stringify(wrong));
    assert.deepEqual(look.forwarding, { unread: all, forwarders: [], domain_to: "", autoresponders: [], lists: [] }, JSON.stringify(wrong));
  }
});

// ---- The rows --------------------------------------------------------------------

test("a row is what can be done now, by the page's own list", () => {
  const look = there(forwarding([f("team", ["a@b.test", "info@shop.test"])], { default: { status: "free", name: "info", to: [] } }), ["info"]);
  const at = (change) => { const rows = o.oldRows(look, here(change)); return [row(rows, "team").status, row(rows, "").status]; };
  assert.deepEqual(at(), ["needs", "needs"]);
  assert.match(row(o.oldRows(look, here()), "team").note, /^Bring the mailbox info@shop\.test first\.$/);
  // The note goes once the mailbox is here, and the row can be made.
  assert.deepEqual(at({ mailboxes: named("info") }), ["free", "free"]);
  assert.equal(row(o.oldRows(look, here({ mailboxes: named("info") })), "team").note, "");
  assert.deepEqual(at({ mailboxes: named("info"), forwarders: [{ name: "team", to: ["info@shop.test", "a@b.test"] }], catch_all: "info@shop.test" }), ["here", "here"]);
  assert.deepEqual(at({ mailboxes: named("info", "x"), forwarders: [{ name: "team", to: ["a@b.test"] }], catch_all: "x@shop.test" }), ["other", "other"]);
  assert.deepEqual(at({ mailboxes: named("team") }), ["taken", "needs"]);
  const other = o.oldRows(look, here({ mailboxes: named("info", "x"), forwarders: [{ name: "team", to: ["a@b.test"] }], catch_all: "x@shop.test" }));
  assert.match(row(other, "team").note, /is here already, and it leads to a@b\.test\. If that is not right, change it under Forwarders/);
  // Only a part of where it leads can be made, so what is made by hand is not
  // the same.
  assert.equal(row(o.oldRows(there(forwarding([f("team", ["a@b.test"], "program")])), here({ forwarders: [{ name: "team", to: ["a@b.test"] }] })), "team").status, "other");
  assert.match(row(other, "").note, /^Here it goes to x@shop\.test\. If that is not right, change it/);
});

test("the mailbox that is missing is named, with what to do", () => {
  const look = there(forwarding([f("a", ["info@shop.test", "sales@shop.test", "gone@shop.test"]), f("b", ["info+x@shop.test"]), f("c", ["old@shop.test"])]), ["Info", "sales"]);
  const rows = o.oldRows(look, here({ mailboxes: named("sales"), forwarders: [{ name: "old", to: ["a@b.test"] }] }));
  assert.equal(row(rows, "a").note, "Bring the mailbox info@shop.test first. Make the mailbox gone@shop.test first: it is neither here nor on the old server.");
  assert.equal(row(rows, "b").note, "Bring the mailbox info@shop.test first.");
  // What is a forwarder here can never be a mailbox to bring.
  assert.match(row(rows, "c").note, /^old@shop\.test is a forwarder here, and a forwarder cannot lead to another one\. Make this one by hand/);
});

test("a mailbox that also passes its mail on says that this stops", () => {
  const look = there(forwarding([f("Boss".toLowerCase(), ["a@b.test"]), f("desk", ["c@d.test"], "program")]), ["Boss", "desk"]);
  const rows = o.oldRows(look, here()), boss = row(rows, "boss");
  assert.equal(boss.status, "mailbox");
  assert.match(boss.note, /also passes its mail on to a@b\.test\. Here an address is one or the other\. The mailbox can come along, and its mail is then no longer passed on\. Tell whoever/);
  assert.match(row(rows, "desk").note, /to c@d\.test and a program on the old server\./);
  assert.match(row(o.oldRows(look, here({ mailboxes: named("boss") })), "boss").note, /The mailbox is here, so its mail is not passed on here\./);
  assert.equal(o.canMake(boss, here()), false);
});

test("whatever cannot come along says what it is and what to do", () => {
  const to = ["a@b.test"], nobody = ["fail", "blackhole", "defer"], look = there(forwarding(m.oldWhys.map((why) => f(why, nobody.includes(why) ? [] : to, why))));
  const rows = o.oldRows(look, here()), notes = rows.filter((one) => one.name).map((one) => one.note);
  for (const one of rows.filter((one) => one.name)) {
    assert.equal(one.status, "stays", one.name);
    assert.ok(one.note.length > 40 && !one.note.includes("undefined"), one.name);
    assert.equal(o.canMake(one, here()), false);
  }
  // address and domain are of the default address alone.
  assert.equal(new Set(notes).size, m.oldWhys.length - 2);
  assert.match(row(rows, "program").note, /^It leads to a program on the old server, and Sifruno has nothing like that\. .* over IMAP\. You can make a forwarder to a@b\.test by hand\.$/);
  assert.match(row(rows, "fail").note, /refused here too, so there is nothing to do/);
  assert.match(row(rows, "blackhole").note, /refused and the sender is told/);
  assert.match(row(rows, "many").note, /more than 10 addresses/);
});

test("the default address comes along to a mailbox, and says why it stays otherwise", () => {
  const note = (d, change, now) => { const one = row(o.oldRows(there(forwarding([], { default: d, ...change })), here(now)), ""); return [one.status, one.note]; };
  assert.deepEqual(note(none), ["refused", "The old server refuses it, as this one does. There is nothing to do."]);
  assert.match(note(none, {}, { catch_all: "x@shop.test" })[1], /^The old server refuses it\. Here it goes to the catch-all x@shop\.test\. If that is not right, change it under /);
  assert.match(note({ status: "stays", to: [], why: "user" })[1], /hosting account's own mailbox, which does not come along\. Here it is refused and the sender is told\. To keep it, choose a mailbox under “Mail for addresses/);
  assert.match(note({ status: "stays", to: [], why: "blackhole" })[1], /there is nothing to do/);
  assert.match(note({ status: "stays", to: ["a@b.test"], why: "address" })[1], /^It goes to a@b\.test, and here only a mailbox of this website can take it in\./);
  assert.match(note({ status: "stays", to: [], why: "domain" }, { domain_to: "new.test" })[1], /goes to new\.test\.$/);
  assert.match(note({ status: "stays", to: [], why: "program" })[1], /a program on the old server, and Sifruno has nothing like that/);
  assert.deepEqual(note({ status: "free", name: "info", to: [] }, {}, { mailboxes: named("info") }), ["free", "That mailbox then also gets the spam sent to guessed addresses, as it does now."]);
  // Another catch-all here is not replaced by a tick.
  const [status] = note({ status: "stays", to: [], why: "user" }, {}, { mailboxes: named("x"), catch_all: "x@shop.test" });
  assert.equal(status, "other");
});

test("of a program or a path nothing but the kind is said", () => {
  const look = there(forwarding([{ name: "ticket", status: "stays", to: [], why: "program", command: "|/bin/mail --token s3cret" }]));
  assert.equal(JSON.stringify([look, o.oldRows(look, here())]).includes("s3cret"), false);
  assert.equal(o.kindWords(look, "ticket"), "A program");
  assert.deepEqual([o.kindWords(look, ""), o.kindWords(there(forwarding([f("a", ["a@b.test"], "circle")])), "a")], ["Refused", ""]);
});

test("rows start ticked as far as they fit, and a person's own ticks stay", () => {
  const look = there(forwarding([...Array(52)].map((_, i) => f(`n${i}`, ["a@b.test"])), { default: { status: "free", name: "info", to: [] } }));
  const now = here({ mailboxes: named("info"), forwarders: [{ name: "x", to: ["a@b.test"] }] }), rows = o.oldRows(look, now);
  const names = (own) => o.tickedRows(rows, own, now).map((one) => one.name);
  assert.equal(names({}).length, 50);
  assert.deepEqual([names({}).includes("n48"), names({}).includes("n49"), names({}).includes("")], [true, false, true]);
  assert.equal(o.checkRows(o.tickedRows(rows, {}, now), now), "");
  assert.deepEqual([names({ n51: true }).includes("n51"), names({ n51: true }).length, names({ n0: false }).includes("n0"), names({ "": false }).includes("")], [true, 50, false, false]);
  assert.match(o.checkRows(rows.filter((one) => one.name), now), /at most 50 forwarders, and with these it would have 53\. Tick fewer\./);
  assert.equal(o.checkRows([], now), "Tick at least one row.");
  // A mail server without forwarders can still have a catch-all.
  assert.deepEqual(o.tickedRows(rows, {}, { ...now, forwarders_off: true }).map((one) => one.name), [""]);
});

// ---- Making them ------------------------------------------------------------------

// The website's email on a server that keeps what it is told. answer(call) can
// take over: a status and body, or "cut" for an answer that is lost.
function website(change = {}, answer = () => undefined) {
  const state = { account_id: id, revision: 7, domain, available: true, live: true, hosted: true, mail_host: "mail.example.net", allowance_mb: 1024, mailboxes: [], forwarders: [], records: [], dns: { state: "elsewhere" }, recent: [], version: "a".repeat(32), ...change };
  const calls = [];
  globalThis.fetch = async (url, init) => {
    const body = init.body && JSON.parse(init.body), action = url.split("/").pop();
    const json = (status, value) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
    if (action === "session") return json(200, { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2027-12-25T10:15:00Z" });
    const call = body ? `${action} ${body.name}${body.to ? ` ${body.to}` : ""}` : "read";
    calls.push(call);
    const said = answer(call, state);
    if (said === "cut") throw new TypeError("fetch failed");
    if (said) return json(...said);
    if (action === "forwarders") state.forwarders = [...state.forwarders, { name: body.name, to: body.to }];
    if (action === "catch-all") { assert.equal(body.expected_version, state.version); state.catch_all = `${body.name}@${domain}`; }
    if (body) state.version = String(calls.length).padStart(32, "0");
    return json(200, state);
  };
  return { calls, state };
}
const api = await import(moduleURL("website-email-api"));
const mailbox = { name: "info", quota_mb: 100, used_bytes: 0, created_at: "2026-12-20T10:00:00Z" };
const three = there(forwarding([f("a", ["x@b.test"]), f("b", ["info@shop.test"]), f("c", ["y@b.test"])], { default: { status: "free", name: "info", to: [] } }), ["info"]);
async function making(site, look = three, took = () => true) {
  const email = await api.getWebsiteEmail(id);
  site.calls.length = 0;
  return o.makeRows([...o.tickedRows(o.oldRows(look, email), {}, email)].reverse(), look, email, took);
}

test("the ticked rows are made one after the other, the default address last", async () => {
  const site = website({ mailboxes: [mailbox] }), seen = [];
  const result = await making(site, three, (email, done) => { seen.push([email.forwarders.length, done]); return true; });
  assert.deepEqual(site.calls, ["forwarders c y@b.test", "forwarders b info@shop.test", "forwarders a x@b.test", "catch-all info"]);
  assert.deepEqual(seen, [[1, 1], [2, 2], [3, 3], [3, 4]]);
  assert.deepEqual([result.made.length, result.refused, result.problem], [4, {}, undefined]);
  assert.equal(o.doneWords(result, domain), "Made 3 forwarders. Mail to addresses of shop.test that do not exist now goes to info@shop.test.");
  // Nothing more is sent once the page is left.
  const left = website({ mailboxes: [mailbox] });
  await making(left, three, () => false);
  assert.equal(left.calls.length, 1);
});

test("a refusal is about its row, and the others are made", async () => {
  const site = website({ mailboxes: [mailbox] }, (call) => call.startsWith("forwarders b") ? [409, { status: 409, detail: "b@shop.test is named elsewhere. Choose another name." }] : undefined);
  const result = await making(site);
  assert.deepEqual(result.refused, { b: "b@shop.test is named elsewhere. Choose another name." });
  assert.deepEqual([result.made.map((one) => one.name).sort(), result.problem], [["", "a", "c"], undefined]);
  assert.match(o.doneWords(result, domain), /1 could not be made: the row below says why\.$/);
  // The next ones go by what the page's read says now: another person made one.
  const raced = website({ mailboxes: [mailbox] }, (call, state) => { if (call.startsWith("forwarders c")) { state.forwarders = [{ name: "a", to: ["other@b.test"] }]; return [409, { status: 409, detail: "It changed." }]; } });
  await making(raced);
  assert.equal(raced.calls.some((call) => call.startsWith("forwarders a")), false);
});

test("a lost answer is none for a row that is here, and else it ends there", async () => {
  // Made, and the answer lost on its way.
  const done = website({ mailboxes: [mailbox] }, (call, state) => { if (call.startsWith("forwarders b") && !state.forwarders.some((one) => one.name === "b")) { state.forwarders = [...state.forwarders, { name: "b", to: ["info@shop.test"] }]; return "cut"; } });
  const result = await making(done);
  assert.deepEqual([result.made.length, result.problem], [4, undefined]);
  // Not made, as far as the page can see.
  for (const [said, status] of [["cut", 0], [[503, { status: 503, detail: "The mail server does not answer. Try again." }], 503], [[401, { status: 401 }], 401], [[429, { status: 429, detail: "Wait." }], 429]]) {
    const site = website({ mailboxes: [mailbox] }, (call) => call.startsWith("forwarders b") ? said : undefined), stopped = await making(site);
    assert.equal(stopped.problem.status, status);
    assert.deepEqual([stopped.made.map((one) => one.name), stopped.refused], [["c"], {}]);
    assert.equal(site.calls.some((call) => call.startsWith("forwarders a") || call.startsWith("catch-all")), false);
    assert.match(o.stoppedProblem(stopped.problem, stopped.made.length, 4).why, /1 of 4 is here\.$/);
  }
  // A refusal after which the page cannot be read is no refusal of one row.
  let reads = 0;
  const blind = website({ mailboxes: [mailbox] }, (call) => call === "read" ? reads++ > 0 ? [503, {}] : undefined : call.startsWith("forwarders b") ? [409, { status: 409, detail: "No." }] : undefined);
  assert.equal((await making(blind)).problem.status, 409);
});

// ---- What else to say --------------------------------------------------------------

test("what was not read is never said to be none", () => {
  const some = there(forwarding([], { unread: ["forwarders", "lists"] }));
  assert.equal(o.nothingThere(some), false);
  assert.equal(o.unreadWords(some.forwarding), "The old server did not show its forwarders and its mailing lists, so nobody can tell from here whether there are any. Press Look again, or look in cPanel there, under Email.");
  assert.deepEqual([o.unreadMatters(some.forwarding), o.unreadMatters(there(forwarding([], { unread: ["lists"] })).forwarding)], [true, false]);
  for (const part of all) assert.equal(o.nothingThere(there(forwarding([], { unread: [part], ...(part === "default" && { default: undefined }) }))), false, part);
  assert.equal(o.nothingThere(there(forwarding())), true);
  for (const change of [{ autoresponders: ["a"] }, { lists: ["a"] }, { domain_to: "new.test" }, { default: { status: "stays", to: [], why: "user" } }]) assert.equal(o.nothingThere(there(forwarding([], change))), false, JSON.stringify(change));
  assert.equal(o.nothingThere(there(forwarding([f("a", ["a@b.test"])]))), false);
});

test("a backup file does not show all of it either, and nobody is told that the old server hid it", () => {
  const file = { ...there(forwarding([], { unread: ["autoresponders", "lists"] })), file: { newest: "", left_out: 0 } };
  assert.equal(o.unreadWords(file.forwarding, true), "Sifruno could not read the domain's autoresponders and mailing lists out of the backup file, so nobody can tell from here whether there are any. Look in cPanel on the old server, under Email.");
  const words = notHereWords(file, here());
  assert.match(words, /Sifruno could not read the domain's autoresponders and mailing lists out of the backup file, so nobody can tell from here what else changes\./);
  assert.doesNotMatch(words, /did not show/);
  // Nor what a domain forwarder would change.
  const unsure = { ...there(forwarding([], { unread: ["domain"], default: { status: "free", name: "info", to: [] } })), file: { newest: "", left_out: 0 } };
  assert.match(o.oldRows(unsure, here({ mailboxes: named("info") })).find((one) => one.name === "").note, /The backup file does not say whether a domain forwarder sends this mail elsewhere instead\. Before you make it here, look in cPanel on the old server, under /);
  assert.match(notHereWords(unsure, here()), /unless a domain forwarder sends it elsewhere: the backup file does not say that, so look in cPanel there/);
});

test("what there is no such thing for here is named", () => {
  const words = o.extraWords(there(forwarding([], { domain_to: "new.test", autoresponders: ["away"], lists: ["news", "team"] })));
  assert.equal(words.length, 3);
  assert.match(words[0], /goes to the same names at new\.test/);
  assert.match(words[1], /^away@shop\.test answers by itself on the old server\. Automatic replies do not come along\. Once the mailbox is here, turn one on in its menu on this page\.$/);
  assert.match(words[2], /^news@shop\.test and team@shop\.test are mailing lists on the old server, and Sifruno has none\./);
  assert.deepEqual(o.extraWords(there(forwarding())), []);
  assert.deepEqual([o.leadsAway([{ to: ["info@shop.test"] }], domain), o.leadsAway([{ to: ["info@shop.test", "a@b.test"] }], domain)], [false, true]);
});

const refusedThere = [f("gone", [], "fail"), f("trash", [], "blackhole"), f("later", [], "defer")];
const toInfo = { default: { status: "free", name: "info", to: [] } }, info = { mailboxes: named("info") }, taking = { ...info, catch_all: "info@shop.test" };

test("what the old server refuses goes to a catch-all here, and the rows say it beforehand", () => {
  const look = there(forwarding(refusedThere, toInfo)), note = (now, ticked, name) => row(o.oldRows(look, here(now), ticked), name).note;
  // Refused here as well, as long as nothing takes in such mail.
  assert.match(note(info, [], "gone"), /^The old server refuses its mail\. An address that does not exist is refused here too, so there is nothing to do\.$/);
  // With the tick it is not, and the row with the tick names them.
  const ticked = o.tickedRows(o.oldRows(look, here(info)), {}, here(info));
  assert.deepEqual(ticked.map((one) => one.name), [""]);
  assert.equal(note(info, ticked, "gone"), "The old server refuses its mail. Here it goes to info@shop.test with the tick at “Addresses that do not exist”.");
  assert.match(note(info, ticked, "trash"), /^The old server throws its mail away and tells nobody\. Here it goes to info@shop\.test with the tick/);
  assert.match(note(info, ticked, "later"), /^The old server puts its mail off and delivers none\. Here it goes to info@shop\.test with the tick/);
  assert.equal(note(info, ticked, ""), "That mailbox then also gets the spam sent to guessed addresses, as it does now. Mail to gone@shop.test, trash@shop.test and later@shop.test, which the old server refuses, throws away or puts off, then goes there as well.");
  // The same with a catch-all that is here.
  assert.equal(note(taking, [], "gone"), "The old server refuses its mail. Here it goes to the catch-all info@shop.test. If that is not right, change it under “Mail for addresses that do not exist” further down.");
  // One that has a place of its own here is not among them.
  assert.equal(note({ mailboxes: named("info", "gone"), forwarders: [{ name: "trash", to: ["a@b.test"] }] }, [], "").match(/Mail to (.*), which/)[1], "later@shop.test");
  assert.equal(row(o.oldRows(there(forwarding([], toInfo)), here(info)), "").note, "That mailbox then also gets the spam sent to guessed addresses, as it does now.");
  // One that is refused in part still reaches somebody there.
  for (const now of [{}, taking]) assert.equal(row(o.oldRows(there(forwarding([f("part", ["a@b.test"], "fail")])), here(now)), "part").note, "On the old server one of the places it leads to takes no mail. You can make a forwarder to a@b.test by hand.");
  // The page asks with its ticks.
  assert.match(read("../email/old-forwards-state.ts"), /chosen = look \? tickedRows\(oldRows\(look, email\), own, email\) : \[\], rows = look \? oldRows\(look, email, chosen\) : \[\];/);
});

test("a mailbox whose mail a forwarder refuses there takes it in here", () => {
  const look = there(forwarding([f("boss", [], "fail"), f("desk", [], "blackhole"), f("new", [], "fail"), f("both", ["a@b.test"], "fail")]), ["boss", "desk", "both"]);
  const note = (now, name, ticked) => row(o.oldRows(look, here(now), ticked), name).note;
  assert.equal(note({}, "boss"), "It is a mailbox on the old server, and a forwarder there refuses its mail. The mailbox can come along, and takes that mail in then. If nobody should get it, leave the mailbox there.");
  assert.equal(note({ mailboxes: named("desk") }, "desk"), "It is a mailbox on the old server, and a forwarder there throws its mail away and tells nobody. Here the mailbox takes that mail in. Tell whoever uses it.");
  assert.equal(note({ mailboxes: named("new") }, "new"), "The old server refuses its mail. It is a mailbox here, which takes that mail in. Tell whoever uses it.");
  // A catch-all gets it when the mailbox is left there.
  assert.doesNotMatch(note(taking, "boss"), /leave the mailbox there/);
  // What also leads somewhere is passed on there.
  assert.match(note({}, "both"), /also passes its mail on to a@b\.test\./);
  assert.equal(notHereWords(look, here({ mailboxes: named("boss", "desk", "new", "both") })), "Once new mail arrives here, mail to both@shop.test is no longer passed on as on the old server, and mail to boss@shop.test, desk@shop.test and new@shop.test, which the old server refuses or throws away, is accepted.");
});

test("mail to a name with a + arrives at the address before it", () => {
  const look = there(forwarding([f("info+shop", ["a@b.test"], "name"), f("info+own", ["info@shop.test"], "name"), f("info+no", [], "fail"), f("team+x", ["c@d.test"], "name"), f("team", ["c@d.test"]), f("other+x", ["a@b.test"], "name")]), ["info"]);
  const note = (now, name) => row(o.oldRows(look, here(now)), name).note, both = { mailboxes: named("info"), forwarders: [{ name: "team", to: ["c@d.test"] }] };
  assert.equal(note(both, "info+shop"), "Here mail to it arrives at info@shop.test, because what follows a + does not count. It is not passed on as it is there. Tell whoever got it until now.");
  assert.equal(note(both, "info+own"), "Here mail to it arrives at info@shop.test, because what follows a + does not count. There is nothing to do.");
  assert.equal(note(both, "info+no"), "The old server refuses its mail. Here mail to it arrives at info@shop.test, because what follows a + does not count.");
  assert.match(note(both, "team+x"), /^Here mail to it arrives at team@shop\.test, .* There is nothing to do\.$/);
  // Before the address is here, the row says what will be.
  for (const name of ["info+shop", "team+x"]) assert.equal(note({}, name), `Once ${name.split("+")[0]}@shop.test is here, mail to this address arrives there too, because what follows a + does not count.`);
  assert.match(note(both, "other+x"), /^Its name is one this server does not take/);
  // Nothing of it is said to be refused, and what changes nothing is not named.
  assert.equal(notHereWords(look, here(both)), "1 forwarder of the old server is not here: other+x@shop.test. Mail to it will be refused once new mail arrives here. Then mail to info+shop@shop.test and info+no@shop.test arrives at the address before the +.");
  assert.match(notHereWords(look, here()), /^5 forwarders of the old server are not here: .* Mail to them will be refused/);
  // Nor does a catch-all get it.
  assert.doesNotMatch(notHereWords(look, here({ ...both, catch_all: "info@shop.test" })), /info\+no@shop\.test, which/);
  // A mailbox of such a name cannot come along.
  const odd = there(forwarding([f("a+b", ["a@b.test"], "name"), f("info+c", ["a@b.test"], "name")]), ["info"]);
  odd.mailboxes.push({ ...box("a+b"), status: "name" }, { ...box("info+c"), status: "name" });
  assert.match(row(o.oldRows(odd, here()), "a+b").note, /one or the other\. This server does not take its name, so the mailbox cannot come along\. Tell whoever/);
  assert.match(row(o.oldRows(odd, here(info)), "info+c").note, /one or the other\. Mail to it arrives at info@shop\.test here, because .*, and is not passed on\. Tell whoever/);
  assert.equal(notHereWords(odd, here(info)), "Once new mail arrives here, mail to a+b@shop.test is no longer passed on as on the old server, and mail to info+c@shop.test arrives at the address before the +.");
});

test("a default address that a domain forwarder may override has no tick beforehand", () => {
  const look = there(forwarding([f("a", ["x@b.test"])], { ...toInfo, unread: ["domain"] })), rows = o.oldRows(look, here(info));
  assert.deepEqual(o.tickedRows(rows, {}, here(info)).map((one) => one.name), ["a"]);
  assert.deepEqual(o.tickedRows(rows, { "": true }, here(info)).map((one) => one.name), ["a", ""]);
  assert.equal(row(rows, "").note, "That mailbox then also gets the spam sent to guessed addresses. The old server did not show whether a domain forwarder sends this mail elsewhere instead. Before you make it here, look in cPanel there, under Email, Forwarders.");
  // One sentence says both, and none says that it was not shown where it goes.
  assert.equal(notHereWords(look, here({ ...info, forwarders: [{ name: "a", to: ["x@b.test"] }] })), "Mail to addresses that do not exist will be refused here. On the old server it goes to info@shop.test, unless a domain forwarder sends it elsewhere: the old server did not show that, so look in cPanel there, under Email, Forwarders.");
});

test("before the switch: which forwarders are not here, and what becomes of their mail", () => {
  const look = there(forwarding([f("a", ["x@b.test"]), f("b", ["info@shop.test"]), f("c", [], "program"), f("d", [], "blackhole"), f("e", [], "fail")], { default: { status: "needs_mailbox", name: "info", to: [] } }), ["info"]);
  assert.equal(notHereWords(look, here()), "3 forwarders of the old server are not here: a@shop.test, b@shop.test and c@shop.test. Mail to them will be refused once new mail arrives here. Mail to addresses that do not exist goes to info@shop.test on the old server, and will be refused here.");
  // With a catch-all none is refused, and what the old server refuses goes there too.
  assert.equal(notHereWords(look, here({ mailboxes: named("info", "c"), forwarders: [{ name: "a", to: ["x@b.test"] }], catch_all: "info@shop.test" })), "1 forwarder of the old server is not here: b@shop.test. Mail to it will go to the catch-all info@shop.test once new mail arrives here. Then mail to c@shop.test is no longer passed on as on the old server, and mail to d@shop.test and e@shop.test, which the old server throws away or refuses, goes to the catch-all info@shop.test.");
  assert.match(notHereWords(look, here({ mailboxes: named("info", "c"), catch_all: "info@shop.test" }), true), /Mail to them goes to the catch-all info@shop\.test\. Here, mail to c@shop\.test is no longer passed on/);
  assert.match(notHereWords(look, here(), true), /Mail to them is refused\. .* and is refused here\.$/);
  // One that refuses and also leads somewhere reaches somebody today.
  assert.match(notHereWords(there(forwarding([f("a", ["x@b.test"], "fail"), f("b", [], "fail")])), here()), /^1 forwarder of the old server is not here: a@shop\.test\./);
  assert.match(notHereWords(undefined, here()), /was not looked up since this page was opened\. .*cPanel there has them under Email, Forwarders\.$/);
  const many = notHereWords(there(forwarding([...Array(14)].map((_, i) => f(`n${i}`, ["a@b.test"])))), here());
  assert.match(many, /^14 forwarders of the old server are not here: n0@shop\.test, n1@shop\.test, n2@shop\.test, .*, n9@shop\.test and 4 more\. /);
});

test("before the switch: what stops though the address is here", () => {
  const look = there(forwarding([f("boss", ["x@b.test"]), f("new", ["x@b.test"]), f("hand", ["x@b.test"]), f("same", ["x@b.test"])], { autoresponders: ["away"], lists: ["news"] }), ["boss"]);
  const now = here({ mailboxes: named("boss", "new"), forwarders: [{ name: "hand", to: ["else@b.test"] }, { name: "same", to: ["x@b.test"] }] });
  // Three changes or more are a list; an address keeps its first letter.
  const list = ["Mail to boss@shop.test and new@shop.test is no longer passed on as on the old server.", "Mail to hand@shop.test is passed on, but not to the same places as on the old server.", "The mailing list news@shop.test does not go on.", "away@shop.test no longer answers by itself."];
  assert.deepEqual(o.notHere(look, now), { first: "", lead: "Once new mail arrives here:", list, rest: "" });
  assert.deepEqual(o.notHere(look, now, true), { first: "", lead: "Here:", list, rest: "" });
  assert.equal(notHereWords(look, now), `Once new mail arrives here: ${list.join(" ")}`);
  assert.match(notHereWords(look, now, true), /^Here: Mail to boss@shop\.test and /);
  // It follows what is not here, and comes before where to look.
  const all = there(forwarding([f("boss", ["x@b.test"]), f("free", ["x@b.test"])], { ...toInfo, unread: ["domain"] }), ["boss"]);
  assert.match(notHereWords(all, here()), /^1 forwarder of the old server is not here: free@shop\.test\. .* once new mail arrives here\. Then mail to boss@shop\.test is no longer passed on as on the old server\. Mail to addresses that do not exist will be refused here\./);
  // Each kind alone, several of it, and at most ten names.
  const only = (change, forwarders = []) => notHereWords(there(forwarding(forwarders, change)), here());
  assert.equal(only({ autoresponders: ["a", "b"] }), "Once new mail arrives here, a@shop.test and b@shop.test no longer answer by themselves.");
  assert.equal(only({ lists: ["a", "b"] }), "Once new mail arrives here, the mailing lists a@shop.test and b@shop.test do not go on.");
  assert.match(only({ lists: [..."abcdefghijkl"] }), /, i@shop\.test, j@shop\.test and 2 more do not go on\.$/);
  // Made by hand here for a program there, or with an address more: it is passed on.
  for (const old of [f("hand", [], "program"), f("hand", ["else@b.test", "x@b.test"])]) assert.equal(notHereWords(there(forwarding([old])), here({ forwarders: [{ name: "hand", to: ["else@b.test"] }] })), "Once new mail arrives here, mail to hand@shop.test is passed on, but not to the same places as on the old server.");
  // A catch-all here that is another than the one there.
  const another = { ...info, catch_all: "x@shop.test" };
  assert.equal(notHereWords(there(forwarding([], toInfo)), here(another)), "Once new mail arrives here, mail to addresses that do not exist goes to x@shop.test, not to info@shop.test as on the old server.");
  // Whether that is where it goes nobody knows when a domain forwarder may override it.
  assert.equal(notHereWords(there(forwarding([], { ...toInfo, unread: ["domain"] })), here(another)), "Once new mail arrives here, mail to addresses that do not exist goes to x@shop.test, while the old server's default address leads to info@shop.test. The old server did not show its domain forwarders, so nobody can tell from here what else changes. Look in cPanel there, under Email, Forwarders.");
  // Nothing changes for anybody.
  assert.equal(notHereWords(there(forwarding([f("same", ["x@b.test"])], toInfo)), here({ ...taking, forwarders: [{ name: "same", to: ["x@b.test"] }] })), "");
  assert.equal(notHereWords(there(forwarding(refusedThere)), here(info)), "");
});

test("before the switch: where mail to addresses that do not exist goes there, unless something takes it in here", () => {
  const goes = (of, change = {}, now = {}) => notHereWords(there(forwarding([], { default: of, ...change })), here(now)).match(/^Mail to addresses that do not exist goes to (.*) on the old server, and will be refused here\.$/)?.[1];
  const stays = (why, ...to) => ({ status: "stays", to, why });
  assert.equal(goes({ status: "needs_mailbox", name: "info", to: [] }), "info@shop.test");
  assert.equal(goes(stays("user")), "a hosting account");
  assert.equal(goes(stays("address", "a@b.test", "c@d.test")), "a@b.test and c@d.test");
  assert.equal(goes(stays("program")), "a program");
  assert.equal(goes(none, { domain_to: "new.test" }), "the same names at new.test");
  assert.equal(goes(stays("fail", "a@b.test")), "a@b.test", "it reaches somebody there");
  // It reaches nobody there: nothing changes, unless a catch-all here takes it in.
  for (const [nobody, does] of [[none, "refuses"], [stays("blackhole"), "throws away"], [stays("defer"), "puts off"]]) {
    const said = (change, now) => notHereWords(there(forwarding([], { default: nobody, ...change })), here(now));
    assert.equal(said({}, {}), "");
    assert.equal(said({}, taking), `Once new mail arrives here, mail to addresses that do not exist, which the old server ${does}, goes to the catch-all info@shop.test.`);
    assert.match(said({ unread: ["domain"] }, taking), new RegExp(`^Once new mail arrives here, mail to addresses that do not exist, which the old server's default address ${does}, goes to `));
    assert.doesNotMatch(said({ domain_to: "new.test" }, taking), /which the old server/);
  }
  assert.equal(goes(stays("user"), {}, { catch_all: "info@shop.test" }), undefined);
});

test("before the switch: what nobody has looked up or shown is said, and where cPanel has it", () => {
  const unread = (...parts) => notHereWords(there(forwarding([], { unread: parts, ...(parts.includes("default") && { default: undefined }) })), here());
  assert.equal(unread("forwarders"), "The old server did not show its forwarders, so nobody can tell from here what else changes. Look in cPanel there, under Email, Forwarders.");
  assert.equal(unread("domain"), "The old server did not show its domain forwarders, so nobody can tell from here what else changes. Look in cPanel there, under Email, Forwarders.");
  assert.equal(unread("forwarders", "default", "domain", "lists"), "The old server did not show its forwarders, its default address, its domain forwarders and its mailing lists, so nobody can tell from here what else changes. Look in cPanel there, under Email: Forwarders, Default Address and Mailing Lists.");
  // Also with a catch-all: somebody else may get that mail there.
  assert.match(notHereWords(there(forwarding([], { unread: ["default"], default: undefined })), here(taking)), /did not show its default address/);
  // An account service that knows nothing of it has not looked.
  assert.equal(notHereWords(there(undefined), here()), "The old server's forwarders and default address were not looked up, because the Panel helper on this server is older than this panel. cPanel there has them under Email: Forwarders and Default Address.");
});

test("what nobody has read is named as a kind, and nothing else is", () => {
  const both = ["forwarders", "the default address"];
  assert.deepEqual([o.notRead(undefined), o.notRead(there(undefined)), o.notRead(there(forwarding()))], [both, both, []]);
  const kinds = (...unread) => o.notRead(there(forwarding([], { unread, ...(unread.includes("default") && { default: undefined }) })));
  assert.deepEqual([kinds("forwarders"), kinds("default"), kinds("domain"), kinds("autoresponders", "lists")], [["forwarders"], ["the default address"], ["the default address"], []]);
});

test("the step about the MX record and the Finish dialog say it, the dialog without a look too", () => {
  const part = read("../email/MailFinishPart.tsx"), [dialog] = part.match(/function FinishDialog[\s\S]*?\n}\n/), [step] = part.match(/function PointHere[\s\S]*?\n}\n/);
  assert.match(step, /= seen && notHere\(seen, email, known !== undefined && found\?\.where === "here"\);/);
  assert.match(step, /\{forwarders && <NotHereText of=\{forwarders\} /);
  assert.match(dialog, /= notHere\(look, email, known !== undefined && lands\(known\) === "here"\);/);
  assert.match(dialog, /<NotHereText of=\{forwarders\} /);
  const [drawn] = part.match(/function NotHereText[\s\S]*?\n}\n/);
  for (const piece of ["first", "lead", "rest"]) assert.match(drawn, new RegExp(`<p className="text-foreground">\\{${piece}\\}</p>`));
  assert.match(drawn, /<ul [^>]*>\{list\.map\(/);
  assert.doesNotMatch(drawn, /join\(/, "each fact is a paragraph of its own");
  assert.match(part, /<FinishDialog [^>]* look=\{look\}/);
});

test("with no mailbox left the card says that forwarders are, and does not send anyone away", () => {
  const [line] = read("../email/MailMoveCard.tsx").match(/.*data-testid="mail-move-none".*/);
  assert.match(line, /"No mailbox is left to bring\."/);
  assert.match(line, /\{move\.forwards\.chosen\.length > 0 && "What can come along besides is below\. "\}/);
  assert.match(line, /: move\.forwards\.chosen\.length === 0 && \(look\.file \? "Press Disconnect to delete what was unpacked of the file\." : "Press Disconnect/);
});
