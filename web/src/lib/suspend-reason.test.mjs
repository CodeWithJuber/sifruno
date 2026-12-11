// The suspension reason's words and rules (suspend-reason.ts). The cases
// are the server's (internal/suspendnote/store_test.go reasonCases): both
// sides trim and refuse alike, with the same words. Synthetic text only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const hostURL = moduleURL(read("./your-host.ts"));
const words = await import(moduleURL(read("./suspend-reason.ts").replace('"./your-host"', JSON.stringify(hostURL))));

const tooLong = (n) => `The reason is ${n} letters long; it can be at most 200. Shorten it. Nothing changed.`;
const broken = "The reason has a line break. Write it on one line. Nothing changed.";
const controlled = "The reason has a control character, such as a tab. Remove it. Nothing changed.";
const cases = [
  ["plain", "Invoice 1042 is unpaid", "Invoice 1042 is unpaid", ""],
  ["spaces around", "  Invoice 1042 is unpaid  ", "Invoice 1042 is unpaid", ""],
  ["empty", "", "", ""],
  ["only spaces", " \t ", "", ""],
  ["markup stays text", "<b>Unpaid</b> & <script>x</script>", "<b>Unpaid</b> & <script>x</script>", ""],
  ["Arabic", "الفاتورة 1042 غير مدفوعة", "الفاتورة 1042 غير مدفوعة", ""],
  ["200 letters", "a".repeat(200), "a".repeat(200), ""],
  ["200 letters of two bytes", "é".repeat(200), "é".repeat(200), ""],
  ["200 letters of four bytes", "😀".repeat(200), "😀".repeat(200), ""],
  ["201 letters", "a".repeat(201), "", tooLong(201)],
  ["a very long one", "a".repeat(100000), "", tooLong(100000)],
  ["line feed", "Unpaid\ninvoice", "", broken],
  ["carriage return", "Unpaid\rinvoice", "", broken],
  ["line separator", "Unpaid invoice", "", broken],
  ["tab", "Unpaid\tinvoice", "", controlled],
  ["NUL", "Unpaid\u0000invoice", "", controlled],
  ["escape", "Unpaid\u001b[31m", "", controlled],
];

test("trims and refuses exactly as the server does, with its words", () => {
  for (const [name, input, out, why] of cases) {
    assert.equal(words.reasonProblem(input), why, name);
    if (!why) assert.equal(words.trimReason(input), out, name);
  }
  assert.equal(words.reasonProblem("bad \ud800 text"), "The reason is not valid text. Nothing changed.");
});

test("trims Go's spaces, not JavaScript's", () => {
  assert.equal(words.trimReason("\u0085Unpaid　"), "Unpaid");
  // U+FEFF is not a space to Go, so it stays (and counts as a letter).
  assert.equal(words.trimReason("﻿Unpaid"), "﻿Unpaid");
});

test("counts letters, not bytes or UTF-16 units, quickly for a long paste", () => {
  assert.equal(words.reasonLetters("😀".repeat(200)), 200);
  assert.equal(words.reasonLetters("é".repeat(3)), 3);
  assert.equal(words.reasonCount(" Invoice 1042 "), "12 of 200 letters");
  assert.equal(words.reasonCount("a".repeat(200)), "200 of 200 letters");
  assert.equal(words.reasonCount("a".repeat(205)), "205 of 200 letters: 5 too many");
  const started = Date.now();
  assert.equal(words.reasonProblem("😀".repeat(500000)), tooLong(500000));
  assert.ok(Date.now() - started < 2000, "a long paste is checked in one pass (time limit depends on the machine's load)");
  // The limit is said in letters, never in bytes.
  assert.ok(!/byte/i.test(words.reasonHint + words.reasonCount("a") + tooLong(201)));
});

test("a first suspend sends a reason only when one is typed; a change always sends one", () => {
  assert.deepEqual(words.reasonBody("", false), {});
  assert.deepEqual(words.reasonBody("   ", false), {});
  assert.deepEqual(words.reasonBody(" Invoice 1042 is unpaid ", false), { reason: "Invoice 1042 is unpaid" });
  assert.deepEqual(words.reasonBody("", true), { reason: "" });
  assert.deepEqual(words.reasonBody(" Abuse report 77 ", true), { reason: "Abuse report 77" });
});

test("the field says who reads the reason and who does not", () => {
  assert.equal(words.reasonLabel, "Reason, shown to the customer");
  assert.match(words.reasonHint, /Invoice 1042 is unpaid/);
  assert.match(words.reasonHint, /visitors of the website do not/);
  assert.match(words.changeReasonHint, /Leave it empty to remove the reason/);
  for (const text of [words.reasonLabel, words.reasonHint, words.changeReasonHint, words.noReasonGiven]) assert.ok(!/\bnote\b/i.test(text), text);
});

test("a customer reads who suspended it, the reason in quotes, and who to contact, with and without a host name", () => {
  assert.equal(words.customerSuspendedLine("HostLelo"), "Suspended by HostLelo (your host): visitors get an error page instead of the website.");
  assert.equal(words.customerSuspendedLine(), "Suspended by your host: visitors get an error page instead of the website.");
  assert.equal(words.reasonSentence("Invoice 1042 is unpaid"), "Reason: “Invoice 1042 is unpaid”");
  assert.equal(words.customerSuspendedNext("HostLelo"), "Only HostLelo (your host) can resume it. Contact HostLelo (your host).");
  assert.equal(words.customerSuspendedNext(""), "Only your host can resume it. Contact your host.");
  // Never sends a customer to a screen it cannot open.
  for (const screen of ["Settings", "Server", "Customers", "Security"]) assert.ok(!words.customerSuspendedNext("HostLelo").includes(screen));
});

test("the admin's Settings row says since when, who, and what a save did", () => {
  assert.equal(words.adminSuspendedState("11 Dec 2026"), "Suspended since 11 Dec 2026: visitors see an error page.");
  assert.equal(words.adminSuspendedState(), "Suspended: visitors see an error page.");
  // The journal's own name for the panel's admin names no person.
  assert.deepEqual(["local-operator", "admin:sam", "sam"].map(words.suspendedBy), ["By an admin", "By admin sam", "By sam"]);
  assert.equal(words.reasonSaved("example.com", "Abuse report 77"), "The reason was saved. example.com stays suspended, and its customer sees the new reason.");
  assert.equal(words.reasonSaved("example.com", ""), "The reason was removed. example.com stays suspended.");
});
