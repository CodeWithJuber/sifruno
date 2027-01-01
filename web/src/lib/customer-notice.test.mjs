// The notice to every customer (customer-notice.ts): the text's rules, which
// are the server's (internal/customernotice TestClean has the same cases),
// how long it stays, the words an admin reads, and the two requests.
// Synthetic text only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const cn = await import(moduleURL(read("./customer-notice.ts").replace('"./website-note"', JSON.stringify(moduleURL(read("./website-note.ts"))))));

const none = { text: "", until: "", shown: false, revision: 0 };
const live = { text: "Maintenance on Friday.", until: "2027-01-04T10:00:00Z", shown: true, changed_at: "2027-01-01T10:00:00Z", changed_by: "zubair", revision: 3 };
const stays = { ...live, until: "" };
const ended = { ...live, shown: false };
const now = Date.parse("2027-01-02T08:30:15.250Z");

// Answers the next requests, one after the other, and records them.
async function withFetch(answers, work) {
  const calls = [], old = globalThis.fetch;
  globalThis.fetch = async (url, init) => {
    calls.push({ url, method: init.method, headers: init.headers, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    const answer = answers.shift();
    if (answer instanceof Error) throw answer;
    return new Response(JSON.stringify(answer[1]), { status: answer[0], headers: { "Content-Type": "application/json" } });
  };
  try { return { value: await work().then((ok) => ({ ok }), (error) => ({ error })), calls }; } finally { globalThis.fetch = old; }
}

test("the text: the server's rules and words, and a notice has to say something", () => {
  for (const [name, text, why] of [
    ["a line", "  We are closed on Friday. \n", ""],
    ["1000 letters of two units", "😀".repeat(1000), ""],
    ["1001 letters", "a".repeat(1001), "The notice is 1001 letters long; it can be at most 1000. Shorten it. Nothing changed."],
    ["a hidden control character", "A\u0007B", "The notice has a hidden control character. Write it again without it. Nothing changed."],
    ["half a letter", "A\ud800B", "The notice is not valid text. Nothing changed."],
    ["only spaces", " \n\t ", "Write the notice first."],
    ["only letters nobody sees", "\u200b\u200d", "Write the notice first."],
  ]) assert.equal(cn.noticeProblem(text), why, name);
  const go = read("../../../internal/customernotice/notice.go");
  for (const words of ["The notice is not valid text.", "The notice has a hidden control character. Write it again without it.", "The notice is %d letters long; it can be at most %d. Shorten it."]) assert.ok(go.includes(words), words);
  assert.ok(go.includes(`MaxText  = ${cn.noticeLimit}`));
});

test("how long it stays: three days at first, and a change keeps the end it has", () => {
  assert.deepEqual([undefined, none, ended, live, stays].map(cn.firstStay), ["3", "3", "3", "keep", "always"]);
  assert.deepEqual(cn.stayChoices(none, "").map((c) => c.label), ["1 day", "3 days", "1 week", "30 days", "Until I take it down"]);
  assert.deepEqual(cn.stayChoices(ended, "4 Jan").map((c) => c.value), ["1", "3", "7", "30", "always"], "an end that has passed cannot be kept");
  assert.deepEqual(cn.stayChoices(live, "4 Jan")[0], { value: "keep", label: "Until 4 Jan, as now" });
  assert.equal(cn.untilFor("keep", live, now), live.until);
  assert.equal(cn.untilFor("always", live, now), "");
  assert.equal(cn.untilFor("3", live, now), "2027-01-05T08:30:15Z");
  assert.equal(cn.untilFor("30", none, now), "2027-02-01T08:30:15Z");
});

test("the words for the admin: what customers see now, and who wrote it", () => {
  assert.equal(cn.noticeState(none, ""), "There is none now.");
  assert.equal(cn.noticeState(live, "4 Jan"), "Customers see it until 4 Jan.");
  assert.equal(cn.noticeState(stays, ""), "Customers see it until you take it down.");
  assert.equal(cn.noticeState(ended, "4 Jan"), "It ended on 4 Jan. Customers no longer see it.");
  assert.equal(cn.noticeWritten(live), "Written by zubair.");
  assert.equal(cn.noticeWritten({ ...live, changed_by: undefined }), "Written with the access key.");
  assert.equal(cn.noticeWritten(none), "");
});

test("an answer that is not a notice is none", () => {
  assert.deepEqual(cn.parseCustomerNotice({ ...live, $schema: "x" }), live);
  assert.deepEqual(cn.parseCustomerNotice(none), none);
  for (const wrong of [null, [], "a", {}, { ...live, text: 5 }, { ...live, shown: "yes" }, { ...live, until: "Friday" }, { ...live, until: undefined }, { ...live, changed_at: 1 }, { ...live, changed_by: {} }, { ...live, revision: -1 }, { ...live, text: "a".repeat(2001) }]) assert.equal(cn.parseCustomerNotice(wrong), undefined, JSON.stringify(wrong)?.slice(0, 80));
});

test("the requests: a save sends the cleaned text, its end and the revision it replaces", async () => {
  const got = await withFetch([[200, live]], () => cn.getCustomerNotice());
  assert.deepEqual(got.value.ok, live);
  assert.deepEqual([got.calls[0].method, got.calls[0].url, got.calls[0].body], ["GET", "/api/v1/customer-notice", undefined]);
  const saved = await withFetch([[200, live]], () => cn.saveCustomerNotice(" One\r\nTwo ", "", 2, "csrf"));
  assert.deepEqual(saved.calls[0].body, { text: "One\nTwo", until: "", expected_revision: 2 });
  assert.equal(saved.calls[0].headers["X-CSRF-Token"], "csrf");
  const removed = await withFetch([[200, { ...none, revision: 4 }]], () => cn.removeCustomerNotice(3, "csrf"));
  assert.deepEqual(removed.calls[0].body, { text: "", until: "", expected_revision: 3 });
});

test("nothing is sent for an empty text or without a session", async () => {
  for (const work of [() => cn.saveCustomerNotice(" ", "", 0, "csrf"), () => cn.saveCustomerNotice("a", "", 0, ""), () => cn.removeCustomerNotice(1, "")]) {
    const { value, calls } = await withFetch([], work);
    assert.ok(value.error instanceof cn.CustomerNoticeError);
    assert.equal(calls.length, 0);
  }
});

test("a failure says what happened, why and what next; someone else's save can be loaded", async () => {
  const stale = (await withFetch([[409, { detail: "x" }]], () => cn.saveCustomerNotice("a", "", 1, "csrf"))).value.error;
  assert.deepEqual([stale.message, stale.why, stale.next, stale.stale], ["The notice was not saved.", "Someone changed it after this page loaded it.", "Load what is saved now, then make your change again.", true]);
  const damaged = (await withFetch([[503, { detail: "The file is damaged.", errors: [{ message: "/state/customer-notice/notice.json: x" }] }]], () => cn.getCustomerNotice())).value.error;
  assert.deepEqual([damaged.message, damaged.why, damaged.stale], ["The notice could not be loaded.", "The file is damaged.", false]);
  assert.match(damaged.technical, /HTTP 503; \/state\/customer-notice/);
  // The server's own sentence says what to do about a damaged file, so no second step is added.
  const moved = (await withFetch([[503, { detail: "It is damaged. Move the file named under Technical details out of the way, then write the notice again." }]], () => cn.getCustomerNotice())).value.error;
  assert.deepEqual([moved.why, moved.next], ["It is damaged. Move the file named under Technical details out of the way, then write the notice again.", ""]);
  const refused = (await withFetch([[429, {}]], () => cn.removeCustomerNotice(1, "csrf"))).value.error;
  assert.equal(refused.next, "Wait a minute, then try again.");
  const lost = (await withFetch([new TypeError("network")], () => cn.removeCustomerNotice(1, "csrf"))).value.error;
  assert.equal(lost.message, "The panel could not confirm the change.");
  assert.equal(lost.next, "Reload the page to see what customers see now.");
  const odd = (await withFetch([[200, { hello: 1 }]], () => cn.saveCustomerNotice("a", "", 1, "csrf"))).value.error;
  assert.equal(odd.message, "The panel could not confirm the change.");
});
