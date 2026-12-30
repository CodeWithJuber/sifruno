// The steps that switch a domain's mail over, and Finish (mail-finish.ts):
// what DNS says of new mail is read strictly and never said better than it
// is, a step gets no tick for what was not looked up, and nobody finishes a
// move without hearing what stays behind. The answers have the shape of the
// Go handlers' types, which are read here
// (internal/api/website_email_move_arrival.go and .._finish.go). No browser,
// no server.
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
const f = await import(moduleURL("mail-finish")), m = await import(moduleURL("mail-move"));

const id = "0123456789abcdef0123456789abcdef", host = "mail.example.net", domain = "shop.test";
const at = "2026-12-20T10:05:00Z", later = "2026-12-20T14:30:00Z";
const session = [200, { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2027-12-27T10:15:00Z" }];

// ---- The Go types ---------------------------------------------------------------

const go = { arrival: read("../../../internal/api/website_email_move_arrival.go"), check: read("../../../internal/api/dns_check.go"), finish: read("../../../internal/api/website_email_move_finish.go") };
function fields(source, type) {
  const [, body] = source.match(new RegExp(`type ${type} struct \\{\\n([\\s\\S]*?)\\n\\}`)) ?? [];
  assert.ok(body, type);
  return Object.fromEntries([...body.matchAll(/`json:"([a-z_]+)(?:,omitempty)?"(?: enum:"([a-z_,]+)")?/g)].map(([, name, of]) => [name, of?.split(",")]));
}
const types = { arrival: fields(go.arrival, "WebsiteMailArrival"), record: fields(go.arrival, "WebsiteMXRecord"), name: fields(go.check, "WebsiteDNSName") };

const leads = (name, state, addresses = { points_here: ["192.0.2.1"], partly_here: ["192.0.2.1", "198.51.100.7"], points_elsewhere: ["198.51.100.7"], no_record: [], not_checked: [] }[state]) =>
  ({ name, state, addresses, ...(state === "not_checked" && { problem: "timeout", technical: `A record: lookup ${name}. i/o timeout` }) });
const mx = (name, preference, state, local = false) => ({ host: name, preference, ours: name === host, local, ...(state && { address: leads(name, state) }) });
const wire = (state, records = [], change = {}) => ({ checked_at: at, mail_host: host, state, records, ...change });
const arrival = (...of) => { const got = f.parseMailArrival(wire(...of)); assert.ok(got, JSON.stringify(of)); return got; };
const says = (...of) => f.arrivalWords(arrival(...of), domain);

const copy = (state, change = {}) => ({ state, problem: "", found: 10, copied: 10, not_copied: 0, doubled: 0, added: 10, later: false, up_to: state === "done" ? at : "", from_file: false, newest: "", last_from_file: false, changed_at: at, ...change });
const box = (name, of, change = {}) => ({ name, state: "ready", password: "old", problem: "", again: false, copy_until: "", finish: "", ...(of && { copy: of }), ...change });
const move = (mailboxes, on) => ({ account_id: id, revision: 7, domain, offered: true, source_host: "old.example.net", mailboxes, ...(on && { copy: on }) });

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

// ---- Where new mail arrives -------------------------------------------------------

test("the answer is read as the server writes it, every field and every state", () => {
  const whole = wire("no_record", [mx("a.test", 5, "points_here")], { address: leads(domain, "not_checked"), problem: "failed", technical: "SERVFAIL" });
  assert.deepEqual(Object.keys(whole).sort(), Object.keys(types.arrival).sort(), "the stand-in has all of the Go type's fields");
  assert.deepEqual(Object.keys(whole.records[0]).sort(), Object.keys(types.record).sort());
  // point_to is set on the second name server's name only, never here.
  assert.deepEqual(Object.keys(whole.address).sort(), Object.keys(types.name).filter((key) => key !== "point_to").sort());
  const got = f.parseMailArrival(whole);
  assert.deepEqual(got.records, [{ host: "a.test", preference: 5, ours: false, local: false, address: { name: "a.test", state: "points_here", addresses: ["192.0.2.1"], technical: "" } }]);
  assert.deepEqual([got.address.technical, got.problem, got.technical], ["A record: lookup shop.test. i/o timeout", "failed", "SERVFAIL"]);
  assert.equal(f.arrivalTechnical(got), "SERVFAIL\nA record: lookup shop.test. i/o timeout");
  assert.equal(types.arrival.state.length, 6);
  for (const state of types.arrival.state) assert.ok(f.parseMailArrival(wire(state, state === "here" ? [mx(host, 10)] : [])), state);
  for (const state of types.name.state) assert.ok(f.parseMailArrival(wire("no_record", [], { address: leads(domain, state) })), state);
  for (const problem of types.arrival.problem) assert.ok(f.parseMailArrival(wire("not_checked", [], { problem })), problem);
  for (const wrong of [null, [], {}, wire("somewhere"), wire("here", null), wire("elsewhere", [{ host: "a.test", preference: -1, ours: false }]), wire("elsewhere", [{ host: "", preference: 1, ours: false }]), wire("elsewhere", [{ host: "a.test", preference: 1 }]), wire("elsewhere", [{ ...mx("a.test", 1), local: "yes" }]),
    wire("elsewhere", [{ ...mx("a.test", 1), address: { name: "a.test", state: "here", addresses: [] } }]), wire("no_record", [], { address: null }), wire("not_checked", [], { problem: "slow" }), { ...wire("no_mail"), mail_host: "" }])
    assert.equal(f.parseMailArrival(wrong), undefined, JSON.stringify(wrong));
  // A tick stands on it.
  assert.equal(f.parseMailArrival(wire("here", [mx(host, 10), mx("old.test", 20)])), undefined);
  assert.equal(f.parseMailArrival(wire("here", [])), undefined);
});

test("mail is said to arrive here only when every record leads to this server", () => {
  const where = (...of) => f.lands(arrival(...of));
  assert.equal(where("here", [mx(host, 10, "points_here")]), "here");
  assert.equal(where("here", [mx(host, 10, "points_here"), mx(host, 20, "points_here")]), "here");
  assert.equal(where("elsewhere", [mx(domain, 0, "points_here")]), "here", "cPanel's own record names the domain, whose website is here");
  assert.equal(where("no_record", [], { address: leads(domain, "points_here") }), "here");
  // Its A record is here by now, and its AAAA record is still the old server's.
  assert.equal(where("elsewhere", [mx(domain, 0, "partly_here")]), "partly");
  assert.equal(where("no_record", [], { address: leads(domain, "partly_here") }), "partly");
  assert.equal(where("elsewhere", [mx(domain, 0, "not_checked")]), "elsewhere", "one of the two was not looked up");
  assert.equal(where("here", [mx(host, 10, "not_checked", true)]), "unsure", "from this server's hosts file");
  // The right name, and it leads somewhere else or nowhere, or nobody knows.
  assert.equal(where("here", [mx(host, 10, "points_elsewhere")]), "elsewhere");
  assert.equal(where("here", [mx(host, 10, "partly_here")]), "partly");
  assert.equal(where("here", [mx(host, 10, "no_record")]), "nowhere");
  assert.equal(where("here", [mx(host, 10, "not_checked")]), "unsure");
  assert.equal(where("here", [mx(host, 10)]), "unsure", "the panel does not know this server's public address");
  assert.equal(where("partly_here", [mx(host, 10, "points_here"), mx("old.test", 20, "points_elsewhere")]), "partly");
  assert.equal(where("partly_here", [mx(host, 10), mx("old.test", 20)]), "partly");
  assert.equal(where("partly_here", [mx(host, 10, "points_here"), mx("old.test", 20, "not_checked")]), "partly");
  assert.equal(where("elsewhere", [mx("old.test", 10, "points_elsewhere")]), "elsewhere");
  assert.equal(where("elsewhere", [mx("old.test", 10, "not_checked")]), "elsewhere", "another server's name, until it is known to lead here");
  assert.equal(where("elsewhere", [mx("old.test", 10, "points_elsewhere"), mx("gone.test", 20, "no_record")]), "elsewhere");
  assert.equal(where("no_record", [], { address: leads(domain, "points_elsewhere") }), "elsewhere");
  assert.equal(where("no_record", [], { address: leads(domain, "no_record") }), "nowhere");
  assert.equal(where("no_record"), "unsure");
  assert.equal(where("no_mail"), "nowhere");
  assert.equal(where("not_checked", [], { problem: "timeout" }), "unknown");
});

test("the words say where new mail goes, and only what was looked up", () => {
  assert.equal(says("here", [mx(host, 10, "points_here")]).words, `New mail arrives here: the MX record names ${host}, and that name leads to this server.`);
  assert.equal(says("elsewhere", [mx("old.test", 10, "points_elsewhere")]).words, "New mail arrives at old.test, not here.");
  assert.equal(says("elsewhere", [mx("a.test", 10), mx("b.test", 20), mx("c.test", 30)]).words, "New mail arrives at a.test, b.test and c.test, not here.");
  assert.match(says("elsewhere", [mx(domain, 0, "points_here")]).words, /^New mail arrives here: the MX record names shop\.test, and that name leads to this server\. Put mail\.example\.net there all the same/);
  const half = says("partly_here", [mx(host, 10, "points_here"), mx("old.test", 20, "points_elsewhere")]);
  assert.match(half.words, /^Only a part of new mail arrives here: the MX records name mail\.example\.net, and also old\.test\./);
  assert.match(half.next, /^Take out every MX record that names another server\./);
  for (const both of [says("elsewhere", [mx(domain, 0, "partly_here")]), says("no_record", [], { address: leads(domain, "partly_here", ["192.0.2.1", "2001:db8::7"]) })]) {
    assert.match(both.words, /^Only a part of new mail arrives here: .* this server and (to )?another one \(192\.0\.2\.1, (198\.51\.100\.7|2001:db8::7)\)\.$/);
    assert.equal(both.next, "Take the other address out of the A and AAAA records of shop.test, where the domain's DNS is hosted.");
  }
  const wrong = says("here", [mx(host, 10, "points_elsewhere")]);
  assert.match(wrong.words, /^New mail does not arrive here: .*, but that name leads to another server \(198\.51\.100\.7\)\.$/);
  assert.match(wrong.next, /^Point mail\.example\.net to this server/);
  assert.match(says("here", [mx(host, 10, "no_record")]).words, /^New mail arrives nowhere: .* that name has no address\.$/);
  assert.match(says("here", [mx(host, 10)]).words, /does not know this server's public address, so it cannot tell/);
  assert.match(says("here", [mx(host, 10)]).next, /--public-ip/);
  assert.match(says("here", [mx(host, 10, "not_checked")]).words, /could not be looked up just now\.$/);
  const local = says("here", [mx(host, 10, "not_checked", true)]);
  assert.match(local.words, /as it should\. Sifruno cannot tell where that name leads for other mail servers, because this server has a local address for it\.$/);
  assert.equal(local.next, `Look ${host} up on another computer. It has to lead to this server's public address.`);
  assert.match(says("no_record", [], { address: leads(domain, "points_here") }).words, /^New mail arrives here: the domain has no MX record, so it goes where shop\.test itself leads, and that is this server\. Add the MX record/);
  assert.match(says("no_record", [], { address: leads(domain, "points_elsewhere") }).words, /^New mail does not arrive here: the domain has no MX record/);
  assert.match(says("no_mail").words, /says that it takes no mail/);
  assert.match(says("not_checked", [], { problem: "timeout" }).words, /could not be looked up just now: DNS did not answer in time\.$/);
  assert.match(says("not_checked", [], { problem: "failed" }).words, /the lookup failed\.$/);
  // Every state, with every place a name can lead to.
  const all = [undefined, ...types.name.state].flatMap((to) => [["here", [mx(host, 10, to)]], ["elsewhere", [mx("old.test", 10, to)]], ["partly_here", [mx(host, 10, to), mx("old.test", 20, to)]], ["no_record", [], to ? { address: leads(domain, to) } : {}]]).concat([["no_mail"], ["not_checked", [], { problem: "failed" }]]);
  for (const of of all) {
    const { where, words, next } = says(...of), what = JSON.stringify(of);
    assert.match(words, /^[A-Z].*\.$/, what);
    assert.match(next, /^$|\.$/, what);
    assert.equal(/^New mail arrives here/.test(words), where === "here", what);
    if (where === "unsure" || where === "unknown") assert.match(next, /press Look again\.$|^Press Look again\.$/, what);
  }
});

test("the MX record is changed where the domain's DNS is, and what to do says where", () => {
  const record = (change = {}) => ({ name: "@", type: "MX", value: `10 ${host}.`, state: "different", current: ["10 old.test."], after: [`10 ${host}.`], blocked: "", ...change });
  const page = (state, change) => ({ domain, dns: { state }, records: [{ ...record(), type: "TXT" }, record(change)] });
  const old = arrival("elsewhere", [mx("old.test", 10, "points_elsewhere")]);
  assert.equal(f.mxFix(page("hosted"), old), "write");
  assert.equal(f.mxFix(page("hosted", { state: "ok" }), old), "waits");
  assert.equal(f.mxFix(page("hosted", { blocked: "Two records." }), old), "blocked");
  assert.equal(f.mxFix(page("elsewhere", { state: "unknown" }), old), "copy");
  assert.equal(f.mxFix(page("unread", { state: "unknown" }), old), "copy");
  // It is right, though its name may lead somewhere else.
  assert.equal(f.mxFix(page("hosted"), arrival("here", [mx(host, 10, "points_elsewhere")])), "");
  assert.equal(f.mxFix(page("hosted"), arrival("not_checked", [], { problem: "failed" })), "");
  assert.equal(f.mxFix(page("elsewhere"), arrival("no_record", [], { address: leads(domain, "points_here") })), "copy");
  assert.deepEqual(f.mxToCopy(page("elsewhere")), { host: domain, value: `10 ${host}.` });
  assert.match(f.mxFixWords.write, /Press Write these records, further down/);
  assert.match(read("../email/records.tsx"), /id="email-write-records" data-testid="open-write-dns">Write these records</);
  // Said before the change, in the same part.
  const part = read("../email/MailFinishPart.tsx");
  assert.match(f.ttlWords, /^A day before the change, .* to 5 minutes/);
  assert.ok(part.indexOf("{ttlWords}") < part.indexOf("{mxFixWords[fix]}") && part.indexOf("{ttlWords}") > 0);
});

test("what this server will refuse is said before the MX record is changed", () => {
  const look = (...statuses) => ({ mailboxes: statuses.map((status, i) => ({ name: `m${i}`, status })) }), none = { catch_all: "" };
  assert.equal(f.refusedWords(none, undefined), "Once new mail arrives here, this server refuses mail to every address that it does not have. The old server may have addresses that are not here: mailboxes that were not brought, forwarders, and the default address. Before that, make here what people still write to.");
  // Those that are here in one way or another are not refused.
  assert.match(f.refusedWords(none, look("free", "moved", "name", "mailbox", "forwarder", "unfinished", "free")), /: mailboxes that were not brought \(3 in the last look\), forwarders, and the default address\./);
  assert.match(f.refusedWords(none, look("moved")), /: mailboxes that were not brought \(none in the last look\), /);
  const kept = f.refusedWords({ catch_all: "info@shop.test" }, look("free"));
  assert.ok(/ goes to info@shop\.test, the catch-all here\. .* \(1 in the last look\), forwarders, and the default address\. /.test(kept) && !/refuses/.test(kept), kept);
  // What the look read of the forwarders and the default address is named
  // apart (old-forwards.ts), and no kind that may be missing.
  const looked = (unread, ...statuses) => ({ ...look(...statuses), domain, forwarding: { unread, forwarders: [], domain_to: "", autoresponders: [], lists: [] } });
  assert.match(f.refusedWords(none, looked([], "free")), / are not here: mailboxes that were not brought \(1 in the last look\)\. Before that, /);
  assert.match(f.refusedWords(none, looked(["forwarders"], "moved")), / are not here: mailboxes that were not brought \(none in the last look\) and forwarders\. /);
  assert.equal(f.refusedWords(none, looked([], "moved")), "Once new mail arrives here, this server refuses mail to every address that it does not have. Before that, make here what people still write to.");
  // It stands before the record to change, and until mail is known to come.
  const part = read("../email/MailFinishPart.tsx"), state = read("../email/mail-move-state.ts");
  assert.ok(part.indexOf("{refusedWords(") > 0 && part.indexOf("{refusedWords(") < part.indexOf("{mxFixWords[fix]}"));
  assert.match(part, /\{\(problem \|\| found\?\.where !== "here"\) && <p [^>]*data-testid="mail-refused">/);
  // The look outlives its connection.
  const [leave] = state.match(/const leave = .*/);
  assert.ok(/setSeen\(undefined\)/.test(leave) && !/setLast/.test(leave));
});

test("a look that comes too soon waits and asks again by itself", async () => {
  const soon = [429, { status: 429, title: "Too Many Requests", detail: "This website's domain was checked a moment ago. Wait a few seconds, then check again." }], good = [200, wire("here", [mx(host, 10, "points_here")])];
  let calls = server(soon, soon, good);
  assert.equal((await f.getMailArrival(id, { pauseMs: 1 })).state, "here");
  assert.deepEqual(calls.map((call) => [call.method, call.url]), Array(3).fill(["GET", `/api/v1/websites/sites/${id}/email/move/arrival`]));
  calls = server(soon, soon, soon, soon, good);
  await assert.rejects(f.getMailArrival(id, { pauseMs: 1 }), (error) => error.status === 429 && /a moment ago/.test(error.detail) && error.next === "Wait a few seconds, then press Look again.");
  assert.equal(calls.length, 4);
  const gone = new AbortController();
  calls = server(soon, good);
  const asked = f.getMailArrival(id, { pauseMs: 60_000, signal: gone.signal });
  setTimeout(() => gone.abort(), 20);
  await assert.rejects(asked);
  assert.equal(calls.length, 1, "nobody waits for the next one any more");
  calls = server([503, { status: 503, detail: "Off.", next: "Start it." }]);
  await assert.rejects(f.getMailArrival(id, { pauseMs: 1 }), (error) => error.next === "Start it.");
  assert.equal(calls.length, 1);
  server([200, wire("here", [])]);
  await assert.rejects(f.getMailArrival(id), /could not be looked up/);
});

// ---- The steps ----------------------------------------------------------------------

test("a move is under way while a copy is on or a brought mailbox is not finished", () => {
  assert.ok(!f.moveUnderWay(move([])));
  assert.ok(!f.moveUnderWay(move([box("a", undefined, { finish: "done" })])));
  assert.ok(f.moveUnderWay(move([box("a")])));
  assert.ok(f.moveUnderWay({ ...move([]), copy: { mailboxes: ["a"] } }));
});

test("the steps come once old mail is here, and go when every move is finished", () => {
  const steps = (...boxes) => { const got = f.stepsOf(move(boxes)); return got && Object.fromEntries(Object.entries(got).map(([part, of]) => [part, of.map((b) => b.name).join()])); };
  assert.equal(f.stepsOf(undefined), undefined);
  assert.equal(steps(), undefined);
  assert.equal(steps(box("new")), undefined);
  assert.equal(steps(box("a", copy("running", { copied: 3 }))), undefined, "the first copy is still on");
  assert.equal(steps(box("a", copy("stopped", { problem: "no_key" })), box("b")), undefined);
  assert.deepEqual(steps(box("a", copy("done")), box("b"), box("c", undefined, { state: "needs_password" })), { here: "a", rest: "b", stuck: "", begun: "", notReady: "c" });
  // Copied again, and that is not over: what was here stays here.
  assert.deepEqual(steps(box("a", copy("running", { up_to: at })), box("b", copy("stopped", { up_to: at, problem: "no_key" }))), { here: "a,b", rest: "", stuck: "", begun: "", notReady: "" });
  assert.deepEqual(steps(box("a", copy("done", { up_to: "" }))), { here: "a", rest: "", stuck: "", begun: "", notReady: "" }, "a record from before there was up_to");
  assert.deepEqual(steps(box("a", copy("stopped", { problem: "both_forms" }))), { here: "", rest: "", stuck: "a", begun: "", notReady: "" });
  assert.deepEqual(steps(box("a", copy("done"), { finish: "begun" })), { here: "", rest: "", stuck: "", begun: "a", notReady: "" });
  assert.equal(steps(box("a", copy("done"), { finish: "done" })), undefined);
  assert.equal(steps(box("a", copy("done"), { finish: "done" }), box("b")), undefined, "another one was brought later");
  assert.deepEqual(steps(box("a", copy("done"), { finish: "done" }), box("b", copy("done"))), { here: "b", rest: "", stuck: "", begun: "", notReady: "" });
  assert.ok(f.allFinished(move([box("a", undefined, { finish: "done" }), box("b", copy("done"), { finish: "done" })])));
  // The old server is still needed for one that was not brought to the end.
  for (const state of ["making", "needs_password"]) assert.ok(!f.allFinished(move([box("a", undefined, { finish: "done" }), box("b", undefined, { state })])), state);
  assert.ok(!f.allFinished(move([])) && !f.allFinished(move([box("a", undefined, { finish: "done" }), box("b")])) && !f.allFinished(move([box("a", undefined, { finish: "begun" })])));
});

test("the first step says up to when the old mail is here, and has its tick only for all of it", () => {
  const old = (...boxes) => f.hereWords(f.stepsOf(move(boxes)), domain);
  // The earliest of them is the one that holds for all.
  assert.deepEqual(old(box("a", copy("done", { up_to: later })), box("b", copy("done"))), { done: true, words: "What had arrived on the old server before Dec 20, 2026, 10:05 AM is here." });
  assert.match(old(box("a", copy("done", { not_copied: 2, copied: 8 })), box("b", copy("done", { not_copied: 1 }))).words, / is here, but for 3 messages that could not be copied\.$/);
  const none = box("a", copy("done", { up_to: "" })), known = box("b", copy("done"));
  for (const boxes of [[none, known], [known, none]]) assert.deepEqual(old(...boxes), { done: true, words: "The old mail is here." }, "no time for all while one has none");
  const rest = old(box("a", copy("done")), box("b"), box("c", copy("stopped", { problem: "mailbox_full" })));
  assert.ok(!rest.done && rest.words.endsWith("Not yet the old mail of b@shop.test and c@shop.test: copy it first, in the list above."), rest.words);
  const stuck = old(box("a", copy("done")), box("b", copy("stopped", { problem: "both_forms" })));
  assert.ok(!stuck.done && /Sifruno cannot copy the old mail of b@shop\.test: /.test(stuck.words), stuck.words);
  // One that was not brought to the end has nothing here at all.
  for (const state of ["making", "needs_password"]) assert.deepEqual(old(box("a", copy("done")), box("b", undefined, { state })),
    { done: false, words: "What had arrived on the old server before Dec 20, 2026, 10:05 AM is here. b@shop.test is not finished here, and nothing was copied for it: the list above says why, and what to do." });
  assert.match(old(box("a", copy("done")), box("b", undefined, { state: "making" }), box("c", undefined, { state: "making" })).words, / b@shop\.test and c@shop\.test are not finished here, and nothing was copied for them: /);
  assert.match(old(box("x", copy("done")), ...["a", "b", "c", "d", "e"].map((name) => box(name))).words, /of a@shop\.test, b@shop\.test, c@shop\.test and 2 more: /);
});

test("no step has a tick for what this server cannot see", () => {
  const part = read("../email/MailFinishPart.tsx"), steps = [...part.matchAll(/<Step n=\{(\w+)\} title="([^"]+)"([^>]*?)testId="([a-z-]+)">/g)].map(([, , title, rest, testId]) => [testId, title, /done=/.test(rest)]);
  assert.deepEqual(steps.sort(), [["mail-step-finish", "Finish", false], ["mail-step-mx", "Point the domain's mail to this server", true], ["mail-step-new", "Copy new mail", false], ["mail-step-old", "Copy the old mail", true], ["mail-step-routing", "Change Email Routing on the old server", false]]);
  assert.match(part, /testId="mail-step-routing">[\s\S]*?Once new mail arrives here, [\s\S]*?Remote Mail Exchanger[\s\S]*?Sifruno cannot see whether this was done\./);
  assert.match(part, /done=\{known !== undefined && found\?\.where === "here"\}/);
});

test("an answer from before is not taken for how it is now", () => {
  // The age is this browser's own: the server's clock can be another.
  const now = new Date("2026-12-20T12:00:00Z"), old = (seconds) => f.lookedUpLongAgo(new Date(now.getTime() - seconds * 1000), now);
  assert.deepEqual([0, 59, 61, 3600, -1, -3600].map(old), [false, false, true, true, true, true]);
  assert.ok(f.lookedUpLongAgo(undefined, now));
  const state = read("../email/mail-finish-state.ts"), part = read("../email/MailFinishPart.tsx"), card = read("../email/MailMoveCard.tsx");
  assert.match(state, /setLast\(\{ arrival: next, at: new Date\(\) \}\)/);
  assert.match(state, /known: looking \|\| problem \? undefined : last\?\.arrival,/);
  // The last answer is there to be read, with its time, and for nothing else.
  assert.ok(!/arriving\.arrival/.test(part + card) && !/checked_at/.test(part + card + state));
  assert.match(part, /finishArrival\(known, email\.domain\)/);
  assert.match(part, /disabled=\{names\.length === 0 \|\| looking\}/);
  assert.match(part, /The last answer, of \{formatDateTime\(at, "auto"\)\}, was: /);
  assert.match(f.finishArrival(undefined, domain).words, /not known: it could not be looked up\.$/);
});

test("what the last copy found is said for all only when it was for all", () => {
  const again = (added, change = {}) => copy("done", { added, later: true, copied: 40, found: 40, ...change }), came = (...boxes) => [f.cameAt(move(boxes)), f.notAllNew(move(boxes))];
  assert.deepEqual(came(box("a", copy("done")), box("b", copy("done"))), ["", ""], "the first copy is not new mail");
  assert.deepEqual(came(box("a", again(3, { up_to: later })), box("b", again(1))), ["The last copy brought 4 new messages (looked at Dec 20, 2026, 10:05 AM).", ""]);
  assert.deepEqual(came(box("a", again(1))), ["The last copy brought 1 new message (looked at Dec 20, 2026, 10:05 AM).", ""]);
  assert.deepEqual(came(box("a", again(0)), box("b", again(0))), ["Nothing new on the old server (looked at Dec 20, 2026, 10:05 AM).", ""]);
  // A person finishes the move on that word, so one that broke off is named.
  assert.deepEqual(came(box("a", again(0)), box("b", copy("stopped", { up_to: at, added: 0, problem: "interrupted" }))),
    ["Nothing new for a@shop.test (looked at Dec 20, 2026, 10:05 AM).", "The last copy did not get to the end for b@shop.test. The list above says why."]);
  assert.deepEqual(came(box("a", again(0)), box("b", again(0)), box("c"), box("d", copy("stopped", { problem: "both_forms" }))), ["Nothing new for a@shop.test and b@shop.test (looked at Dec 20, 2026, 10:05 AM).", ""]);
  assert.deepEqual(came(box("a", copy("stopped", { up_to: at, problem: "no_key" }))), ["", "The last copy did not get to the end for a@shop.test. The list above says why."]);
  assert.deepEqual(came(box("a", again(5), { finish: "done" }), box("b", again(0))), ["Nothing new on the old server (looked at Dec 20, 2026, 10:05 AM).", ""], "a finished one is not asked for any more");
  assert.deepEqual(came(box("a", again(0)), box("b", undefined, { state: "needs_password" })), ["Nothing new for a@shop.test (looked at Dec 20, 2026, 10:05 AM).", "Nothing is copied for b@shop.test: that mailbox is not finished here."]);
  assert.deepEqual(came(box("a", again(2)), box("b", copy("stopped", { up_to: at })), box("c", undefined, { state: "making" }), box("d", undefined, { state: "making" })), ["The last copy brought 2 new messages (looked at Dec 20, 2026, 10:05 AM).",
    "The last copy did not get to the end for b@shop.test. The list above says why. Nothing is copied for c@shop.test and d@shop.test: those mailboxes are not finished here."]);
  assert.match(came(box("a", again(5), { finish: "begun" }), box("b", again(0)))[0], /^Nothing new for b@shop\.test \(/, "one whose finish broke off is not finished");
});

test("mail that is new is never taken for none, whatever the numbers of the mailbox are", () => {
  // found, copied, added, and whether an earlier copy got to the end.
  const of = (name, found, copied, added, later) => box(name, copy("done", { found, copied, not_copied: 0, added, later }));
  const info = of("info", 40, 40, 0, true), at_ = " (looked at Dec 20, 2026, 10:05 AM)", came = (...boxes) => f.cameAt(move(boxes));
  // The mailbox was empty the first time, or was emptied since.
  for (const [n, words] of [[1, "1 new message"], [3, "3 new messages"], [2, "2 new messages"], [5, "5 new messages"]]) {
    assert.equal(came(of("a", n, n, n, true)), `The last copy brought ${words}${at_}.`);
    assert.equal(came(of("a", n, n, n, true), info), `The last copy brought ${words}${at_}.`);
  }
  // Copied for the first time beside it, also with a message that was there twice.
  assert.equal(came(info, of("sales", 3, 3, 3, false)), `Nothing new for info@shop.test${at_}. Copied for the first time: sales@shop.test (3 messages).`);
  assert.equal(came(info, of("sales", 8, 8, 7, false)), `Nothing new for info@shop.test${at_}. Copied for the first time: sales@shop.test (8 messages).`);
  assert.equal(came(info, of("sales", 0, 0, 0, false)), `Nothing new for info@shop.test${at_}. Copied for the first time: sales@shop.test (0 messages).`);
  assert.equal(came(info, of("a", 1, 1, 1, false), of("b", 2, 2, 2, false)), `Nothing new for info@shop.test${at_}. Copied for the first time: a@shop.test (1 message) and b@shop.test (2 messages).`);
  assert.match(came(of("info", 41, 41, 1, true), ...["a", "b", "c", "d"].map((name) => of(name, 2, 2, 2, false))), /^The last copy brought 1 new message .*\. Copied for the first time: 4 mailboxes \(8 messages\)\.$/);
  assert.equal(came(of("sales", 8, 8, 7, false)), "", "a first copy alone brought nothing new");
  // The time is that of the mailboxes it speaks of.
  assert.equal(came(box("info", copy("done", { added: 0, later: true, up_to: later })), of("sales", 3, 3, 3, false)), "Nothing new for info@shop.test (looked at Dec 20, 2026, 2:30 PM). Copied for the first time: sales@shop.test (3 messages).");
  // An account service from before there was the field never says "nothing new".
  const older = m.parseMailMove({ ...move([]), mailboxes: [{ name: "info", state: "ready", password: "old", copy: { state: "done", found: 40, copied: 40, not_copied: 0, added: 0, up_to: at, changed_at: at } }] });
  assert.equal(f.cameAt(older), "");
});

test("that the key ends is said a week before, and once it has", () => {
  const now = new Date("2026-12-20T12:00:00Z"), ends = (...untils) => f.keyEnds(move(untils.map((copy_until, i) => box("abcdef"[i], undefined, { copy_until }))), now);
  assert.equal(ends("2026-12-27T12:00:00Z"), "", "a week and not less");
  assert.equal(ends(""), "");
  assert.equal(ends("2026-12-27T11:59:00Z"), "Old mail can be copied into this mailbox until Dec 27, 2026, 11:59 AM: then Sifruno's key for it ends. Copy what is new and finish the move before that.");
  assert.match(ends("2026-12-25T12:00:00Z", "2026-12-23T12:00:00Z"), /^Old mail can be copied into these mailboxes until Dec 23, 2026, 12:00 PM: then the first of/);
  assert.match(ends("2026-12-25T12:00:00Z", "2027-01-23T12:00:00Z"), /^Old mail can be copied into a@shop\.test until Dec 25/);
  assert.match(ends("2026-12-20T12:00:00Z"), /^Old mail can no longer be copied into this mailbox: Sifruno's key for that has ended\./);
  assert.match(ends("2026-12-19T12:00:00Z", "2026-12-25T12:00:00Z"), /^Old mail can no longer be copied into a@shop\.test: .* Old mail can be copied into b@shop\.test until /);
  assert.equal(f.keyEnds(move([box("a", copy("done"), { copy_until: "2026-12-21T12:00:00Z", finish: "done" })]), now), "", "its key is gone");
});

// ---- Finish ---------------------------------------------------------------------------

test("the dialog says of each mailbox what is here and what stays behind", () => {
  const of = (b) => f.finishBoxes(move([b]))[0], dialog = (b) => { const { ticked, words, loses } = of(b); return [ticked, words, loses]; };
  assert.deepEqual(dialog(box("a", copy("done"))), [true, "Old mail is here up to Dec 20, 2026, 10:05 AM.", false]);
  assert.deepEqual(dialog(box("a", copy("done", { up_to: "" }))), [true, "Its old mail was copied by Dec 20, 2026, 10:05 AM.", false]);
  assert.deepEqual(dialog(box("a", copy("done", { copied: 8, not_copied: 2 }))), [true, "Old mail is here up to Dec 20, 2026, 10:05 AM. 2 messages could not be copied and stay on the old server.", true]);
  // Never copied: a person has to tick it, and hears why.
  assert.deepEqual(dialog(box("a")), [false, "Its old mail is not here yet.", true]);
  assert.deepEqual(dialog(box("a", copy("stopped", { problem: "asked", copied: 4 }))), [false, "Its old mail is not here yet.", true]);
  assert.deepEqual(dialog(box("a", copy("stopped", { problem: "both_forms" }))), [true, "Its old mail could not be copied, or not all of it.", true]);
  assert.deepEqual(dialog(box("a", copy("stopped", { problem: "mailbox_full", copied: 7, up_to: at }))), [true, "Old mail is here up to Dec 20, 2026, 10:05 AM. Its last copy did not get to the end: 3 messages are still to come.", true]);
  assert.deepEqual(dialog(box("a", copy("running", { copied: 7, up_to: at }))), [true, "Old mail is here up to Dec 20, 2026, 10:05 AM. A copy of it is on and is stopped first.", true]);
  assert.deepEqual(dialog(box("a", copy("done"), { finish: "begun" })), [true, "Finishing it did not get to the end the last time. Old mail is here up to Dec 20, 2026, 10:05 AM.", false]);
  assert.deepEqual(f.finishBoxes(move([box("a", copy("done"), { finish: "done" }), box("b", undefined, { state: "needs_password" }), box("c", undefined, { state: "making" })])), [], "finished, or not made to the end");
});

test("the dialog says before what ends, and where new mail goes if not here", () => {
  assert.match(f.finishEnds, /removes its keys for copying old mail, and its lists of what was copied\. After that, mail that is still on the old server can no longer be copied\./);
  const to = (...of) => f.finishArrival(arrival(...of), domain);
  assert.deepEqual(f.finishArrival(undefined, domain), { words: "Where new mail arrives now is not known: it could not be looked up.", alarm: true });
  const here = to("here", [mx(host, 10, "points_here")]);
  assert.ok(!here.alarm && !/copied/.test(here.words));
  for (const of of [["elsewhere", [mx("old.test", 10)]], ["partly_here", [mx(host, 10, "points_here"), mx("old.test", 20, "points_elsewhere")]], ["here", [mx(host, 10, "points_elsewhere")]]]) {
    const { words, alarm } = to(...of);
    assert.ok(alarm && /What arrives there after the last copy stays there/.test(words), words);
  }
  for (const of of [["here", [mx(host, 10)]], ["no_mail"], ["not_checked", [], { problem: "failed" }]]) assert.ok(to(...of).alarm, of[0]);
});

test("what came from a backup file goes up to its newest message, and no further", () => {
  const newest = "2026-12-19T08:00:00Z", day = "Dec 19, 2026, 8:00 AM", file = (change = {}) => copy("done", { up_to: "", from_file: true, last_from_file: true, newest, ...change });
  const words = (...boxes) => f.hereWords(f.stepsOf(move(boxes)), domain);
  assert.deepEqual(words(box("info", file())), { done: true, words: `The mail that the backup file has is here. The newest message in it is from ${day}. What came to the old server after the backup was made is not in it.` });
  // The newest of all of them is the newest in the file.
  assert.ok(words(box("info", file({ newest: at })), box("sales", file({ not_copied: 2, copied: 8 }))).words.startsWith("What could be copied out of the backup file is here. The newest message in it is from Dec 20, 2026"));
  assert.ok(words(box("info", copy("done")), box("sales", file())).words.startsWith("What had arrived on the old server before Dec 20, 2026, 10:05 AM is here. The mail that the backup file has of sales@shop.test is here. The newest message in it is from Dec 19"));
  // After a connection the old claim stays true, and is not made newer.
  assert.equal(words(box("info", copy("done", { from_file: true, newest: later }))).words, "What had arrived on the old server before Dec 20, 2026, 10:05 AM is here.");
  // A second file that did not get to the end takes nothing of the first away.
  const cut = file({ state: "stopped", problem: "connection_ended", later: true });
  assert.equal(f.stepsOf(move([box("info", cut)])).here.length, 1);
  assert.match(f.notAllNew(move([box("info", cut)])), /^The last copy did not get to the end for info@shop\.test\./);
  assert.equal(f.stepsOf(move([box("info", { ...cut, later: false })])), undefined, "the first one");
  // The dialog.
  const [box1] = f.finishBoxes(move([box("info", file())])), [none] = f.finishBoxes(move([box("info", file({ found: 0, copied: 0, newest: "" }))]));
  assert.deepEqual(box1, { name: "info", ticked: true, loses: false, words: `The mail that the backup file has of it is here. Its newest message in the file is from ${day}. What came later is not in it.` });
  assert.equal(none.words, "The backup file has no mail of it. What came later is not in it.");
  // Its time is the file's, not when somebody looked.
  assert.doesNotMatch(f.cameAt(move([box("info", copy("done", { from_file: true, newest, later: true, added: 0 }))])), /looked at|Nothing new on the old server/);
  assert.equal(f.dayWords(true, true), "Other mail servers may go on delivering to the old server for up to a day after the MX record changed. Make one more backup there after that day, copy what is new out of it, and finish the move after that.");
  assert.equal(f.dayWords(false, true), f.dayWords(false));
  // The step says how newer mail comes, and closing says nothing of a key there.
  assert.match(f.newMailWords(true), /make a new backup in cPanel on the old server\. Connect with that file further down, and copy again\. Only what is not here yet is added\. Do it once more after a day/);
  assert.match(f.newMailWords(true, true), /make a new backup in cPanel on the old server\. Press Disconnect further down, connect with that file, and copy again\./);
  // A connection worked before: then it is not a file that has what is newer.
  assert.equal(f.newMailWords(false), "Once new mail arrives here, copy what came to the old server until then. Do it once more after a day, before you finish.");
  assert.equal(f.newMailWords(false, false), f.newMailWords(false));
  assert.equal(f.newMailWords(false, true), `${f.newMailWords(false)} Connected now is a backup file, which has only what came before it was made. For what came later, press Disconnect further down and connect to the old server.`);
  const part = read("../email/MailFinishPart.tsx");
  assert.match(part, /\{unpacked \? "Also delete what this server unpacked of the backup file, with the scrambled old passwords in it\." : "Also close the connection to the old server\. Sifruno's key/);
});

test("a copy over a connection that is on or did not get to the end takes no warning about the file away", () => {
  const newest = "2026-12-19T08:00:00Z", day = "Dec 19, 2026, 8:00 AM", warning = "What came to the old server after the backup was made is not in it.";
  const from = (state, change = {}) => copy(state, { up_to: "", from_file: true, newest, later: true, added: 0, changed_at: later, ...change });
  for (const over of [from("running"), from("running", { found: 0, copied: 0 }), from("paused"), from("stopped", { problem: "asked" }), from("stopped", { problem: "old_server" }), from("stopped", { problem: "old_mailbox" }), from("stopped", { problem: "old_server", found: 12 })]) {
    const mail = move([box("info", over)]), what = `${over.state} ${over.problem} ${over.found}`;
    assert.equal(f.hereWords(f.stepsOf(mail), domain).words, `The mail that the backup file has is here. The newest message in it is from ${day}. ${warning}`, what);
    const [{ words, loses }] = f.finishBoxes(mail);
    assert.ok(words.startsWith(`The mail that the backup file has of it is here. Its newest message in the file is from ${day}. What came later is not in it. `) && loses, `${what}: ${words}`);
    assert.match(words, over.state === "running" ? / A copy of it is on and is stopped first\.$/ : / Its last copy did not get to the end/, what);
    assert.doesNotMatch(words, /was copied by/, what);
    assert.match(f.notAllNew(mail), /^The last copy did not get to the end for info@shop\.test\./, what);
    assert.equal(f.cameAt(mail), "", what);
  }
  // What it could not copy is the old server's. What a file left counts for the
  // file, and can be the server's too.
  const file = (change) => copy("done", { up_to: "", from_file: true, last_from_file: true, newest, copied: 8, ...change }), over = from("stopped", { problem: "old_server", copied: 8, not_copied: 1 });
  const here = (...boxes) => f.hereWords(f.stepsOf(move(boxes)), domain).words, rest = `The newest message in it is from ${day}. ${warning}`;
  assert.equal(here(box("info", over)), `The mail that the backup file has is here. ${rest} 1 message could not be copied and stays on the old server.`);
  assert.equal(here(box("info", file({ not_copied: 2 }))), `What could be copied out of the backup file is here. ${rest} 2 messages could not be copied.`);
  assert.equal(here(box("info", over), box("sales", file({ not_copied: 2 })), box("a", copy("done", { up_to: at, not_copied: 3 }))),
    `What had arrived on the old server before Dec 20, 2026, 10:05 AM is here, but for 3 messages that could not be copied. What could be copied out of the backup file for info@shop.test and sales@shop.test is here. ${rest} 2 messages could not be copied. 1 message could not be copied and stays on the old server.`);
  const dialog = (of) => f.finishBoxes(move([box("info", of)]))[0].words;
  assert.match(dialog(over), /^The mail that the backup file has of it is here\. .* 1 message could not be copied and stays on the old server\.$/);
  assert.match(dialog(file({ not_copied: 2 })), /^What could be copied of it out of the backup file is here\. .* What came later is not in it\. 2 messages could not be copied\.$/);
  // Once it did, all is here up to then, and the file is of no more interest.
  assert.equal(f.hereWords(f.stepsOf(move([box("info", copy("done", { later: true }))])), domain).words, "What had arrived on the old server before Dec 20, 2026, 10:05 AM is here.");
});

test("step 5 and the dialog say that mail may still go to the old server for a day", () => {
  assert.equal(f.dayWords(true), "Other mail servers may go on delivering to the old server for up to a day after the MX record changed. Copy new mail once more after that day, and finish the move after that.");
  assert.match(f.dayWords(false), /^Other mail servers may go on delivering to the old server for up to a day after the MX record changed\. Sifruno can no longer copy what arrives there: /);
  const part = read("../email/MailFinishPart.tsx"), [dialog] = part.match(/function FinishDialog[\s\S]*?\n\}\n/), steps = part.slice(part.indexOf(dialog) + dialog.length);
  // Of its own, under no condition: a look that says "here" does not take it away.
  assert.match(dialog, /\n {4}<p className="text-foreground" data-testid="mail-finish-day">\{dayWords\(again, file\)\}<\/p>\n/);
  assert.match(steps, /\{going && <>\n {6}<p className="text-foreground" data-testid="mail-step-day">\{dayWords\(/);
  assert.ok(steps.indexOf('data-testid="mail-step-day"') < steps.indexOf('data-testid="mail-finish"'));
});

test("Finish sends the names, and a lost answer is not a no", async () => {
  let calls = server(session, [200, move([box("info", copy("done"), { finish: "done" })])]);
  const next = await f.finishMailMove(id, 7, ["info"]);
  assert.equal(next.mailboxes[0].finish, "done");
  assert.deepEqual([calls[1].method, calls[1].url, calls[1].body, calls[1].csrf], ["POST", `/api/v1/websites/sites/${id}/email/move/finish`, { expected_revision: 7, names: ["info"] }, session[1].csrf_token]);
  // The words of the Go handler, with its code.
  const code = go.finish.match(/const emailMoveCopying = "([a-z]+)"/)[1];
  server(session, [409, { status: 409, detail: "The old mail of these mailboxes is still being copied, so nothing was finished.", next: "Press Stop.", code }]);
  const busy = await f.finishMailMove(id, 7, ["info"]).catch((error) => m.mailMoveProblem(error, f.mailFinishFailed.finish));
  assert.deepEqual([busy.what, busy.why, busy.next, busy.code, busy.status], [f.mailFinishFailed.finish, "The old mail of these mailboxes is still being copied, so nothing was finished.", "Press Stop.", "copying", 409]);
  for (const answer of ["cut", [502, {}], [200, { half: true }]]) {
    server(session, answer);
    const lost = await f.finishMailMove(id, 7, ["info"]).catch((error) => m.mailMoveProblem(error, f.mailFinishFailed.finish));
    assert.equal(lost.code, "stopped", JSON.stringify(answer));
  }
  const still = m.mailMoveProblem(f.stillCopying(), f.mailFinishFailed.finish);
  assert.ok(still.code === "copying" && /has not stopped yet, so nothing was finished/.test(still.why) && /press Finish again/.test(still.next));
});

test("what a finished move says, and when its connection is of no more use", () => {
  assert.equal(f.finishedWords(["info"], domain, undefined), "The move of info@shop.test is finished. Sifruno's key for copying old mail into it is gone.");
  assert.equal(f.finishedWords(["info", "sales"], domain, arrival("here", [mx(host, 10, "points_here")])), "The move of 2 mailboxes is finished. Sifruno's keys for copying old mail into them are gone.");
  assert.match(f.finishedWords(["info"], domain, arrival("elsewhere", [mx("old.test", 10)])), /is gone\. New mail arrives at old\.test, not here\./);
  const both = move([box("a", copy("done"), { finish: "done" }), box("b", copy("done"))]);
  assert.ok(f.finished(both, ["a"]) && !f.finished(both, ["a", "b"]) && !f.finished(both, ["gone"]) && !f.finished(undefined, []));
  assert.ok(!f.nothingLeft(move([box("a", copy("done")), box("b", copy("done"))]), ["a"]), "b may still get mail");
  assert.ok(f.nothingLeft(both, ["b"]) && !f.nothingLeft(both, []) && !f.nothingLeft(move([box("a"), box("c", undefined, { state: "needs_password" })]), ["a"]));
});

test("Finish stops a copy first, reads the record after whatever went wrong, and closes the connection last", () => {
  const state = read("../email/mail-move-state.ts"), [body] = state.match(/finish: \(names[\s\S]*?\n {4}\}\),/) ?? [""];
  const order = ["await stopMailCopy(id)", "throw stillCopying()", "await finishMailMove(", "if (!finished(await refresh(undefined, true), names)) throw error;", "await closeSource(source.id)"].map((step) => body.indexOf(step));
  assert.deepEqual(order, [...order].sort((a, b) => a - b));
  assert.ok(order[0] > 0, String(order));
});
