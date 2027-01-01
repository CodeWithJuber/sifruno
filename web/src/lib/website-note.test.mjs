// The admin's note of a website (website-note.ts): its rules and words. The
// cases are the server's (internal/adminnote/store_test.go textCases): both
// sides clean and refuse alike, with the same words. Synthetic text only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const words = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(read("./website-note.ts"), { mode: "transform" })).toString("base64")}`);

const tooLong = (n) => `The note is ${n} letters long; it can be at most 1000. Shorten it. Nothing changed.`;
const hidden = "The note has a hidden control character. Write it again without it. Nothing changed.";
const cases = [
  ["plain", "Pays by bank transfer", "Pays by bank transfer", ""],
  ["spaces around", " \n Pays by bank transfer \t\n", "Pays by bank transfer", ""],
  ["empty", "", "", ""],
  ["only spaces", " \t\r\n ", "", ""],
  ["only letters nobody can see", "\u200b \u2060\n\ufeff", "", ""],
  ["an emoji of several joined", "👩\u200d💻", "👩\u200d💻", ""],
  ["lines and a tab", "Plan\tStarter\n\nAsk before an update", "Plan\tStarter\n\nAsk before an update", ""],
  ["new lines from Windows", "one\r\ntwo\r\nthree", "one\ntwo\nthree", ""],
  ["every other new line", "a\rb\vc\fd\u0085e\u2028f\u2029g", "a\nb\nc\nd\ne\nf\ng", ""],
  ["markup stays text", "<b>Unpaid</b> & <script>x</script>", "<b>Unpaid</b> & <script>x</script>", ""],
  ["Arabic", "يدفع كل شهر", "يدفع كل شهر", ""],
  ["1000 letters of four bytes", "😀".repeat(1000), "😀".repeat(1000), ""],
  ["1001 letters", "a".repeat(1001), "", tooLong(1001)],
  ["NUL", "a\u0000b", "", hidden],
  ["escape", "a\u001b[31m", "", hidden],
];

test("cleans and refuses exactly as the server does, with its words", () => {
  for (const [name, input, out, why] of cases) {
    assert.equal(words.noteProblem(input), why, name);
    if (!why) assert.equal(words.cleanNote(input), out, name);
  }
  assert.equal(words.noteProblem("bad \ud800 text"), "The note is not valid text. Nothing changed.");
  // The server's file holds the same cases by name, and the same limit.
  const server = read("../../../internal/adminnote/store_test.go");
  for (const [name] of cases) assert.ok(server.includes(`{"${name}",`), name);
  assert.equal(Number(/MaxText = (\d+)/.exec(read("../../../internal/adminnote/store.go"))?.[1]), words.noteLimit);
});

test("counts letters, not bytes, and says by how much a note is too long", () => {
  assert.equal(words.noteCount(" Ask first\n"), "9 of 1000 letters");
  assert.equal(words.noteCount("😀".repeat(3)), "3 of 1000 letters");
  assert.equal(words.noteCount("a".repeat(1005)), "1005 of 1000 letters: 5 too many");
});

test("a website takes the note it has now, and a saved note is a known one", () => {
  const note = { text: "Ask first", changed_at: "2027-01-01T10:00:00Z", revision: 4 };
  const site = { account_id: "a", note: { ...note, revision: 3 }, note_unknown: true };
  assert.deepEqual(words.withNote(site, note), { account_id: "a", note });
  assert.deepEqual(words.withNote(site, undefined), { account_id: "a" });
  assert.equal(site.note.revision, 3);
});

test("a list shows a short note whole and a long one from what was searched", () => {
  assert.equal(words.notePreview("Pays by card\n\tAsk first"), "Pays by card Ask first");
  const long = `${"word ".repeat(60)}invoice 1042 ${"more ".repeat(60)}`;
  const start = words.notePreview(long);
  assert.ok(start.startsWith("word word") && start.endsWith("…") && [...start].length <= 91 && /word…$/.test(start), start);
  const found = words.notePreview(long, "INVOICE");
  assert.ok(found.startsWith("…") && found.includes("invoice 1042") && found.endsWith("…"), found);
  // A word of the search that is the website's name, not the note's.
  assert.equal(words.notePreview(long, "example.com"), start);
  // Emoji before the place do not shift it.
  assert.ok(words.notePreview(`${"😀".repeat(300)} invoice`, "invoice").endsWith("invoice"));
  assert.ok(!/[\uD800-\uDBFF]…|…[\uDC00-\uDFFF]/.test(words.notePreview("😀".repeat(300), "")));
});

test("the words say who wrote it, and who reads it", () => {
  assert.equal(words.noteChanged({ changed_by: "amina" }, "1 Jan 2027"), "By amina, 1 Jan 2027.");
  assert.equal(words.noteChanged({}, "1 Jan 2027"), "Written with the access key, 1 Jan 2027.");
  assert.equal(words.noteSaved("shop.example.com", { text: "x" }), "The note of shop.example.com was saved.");
  assert.equal(words.noteSaved("shop.example.com", undefined), "The note of shop.example.com was removed.");
  for (const text of [words.noteWho, words.noNote]) assert.match(text, /customer never/);
});

// The screens draw a note only for an admin's own view. The server leaves it
// out for anyone else; this is the second lock.
test("no customer's screen draws a note", () => {
  const page = read("../WebsitesPage.tsx"), layout = read("../WebsiteLayout.tsx"), dialog = read("../websites/NoteDialog.tsx");
  assert.match(page, /\{column && site\.note && <RowNote /);
  assert.match(page, /const showCustomers = !viewer\.restricted && /);
  assert.match(page, /note: !viewer\.restricted && viewer\.can\(noteRoute\),/);
  assert.match(layout, /if \(viewer\.restricted \|\| !viewer\.can\(noteRoute\)/);
  assert.match(dialog, /export const noteRoute = "POST \/api\/v1\/websites\/sites\/\{account_id\}\/note";/);
  for (const source of [page, layout, dialog]) assert.doesNotMatch(source, /dangerouslySetInnerHTML/);
});
