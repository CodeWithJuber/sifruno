// A customer's request to restore a backup, with synthetic values; no server,
// no browser. Nothing here sends a request.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./restore-request.ts", import.meta.url), "utf8");
const r = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const id = "a".repeat(64);
const base = { domain: "shop.example.com", when: "10 Dec 2026, 02:30", time: "2026-12-10T02:30:00Z", backupId: id, note: "", login: "alice" };
const email = "mailto:support@example.com";

// The subject and body a mail program reads from the link.
function decode(href) {
  const [to, query] = href.split("?");
  const params = Object.fromEntries(query.split("&").map((pair) => { const at = pair.indexOf("="); return [pair.slice(0, at), decodeURIComponent(pair.slice(at + 1))]; }));
  return { to, subject: params.subject, body: params.body };
}

test("the request names the website, the backup as the list shows it, the login and the id under Technical details", () => {
  const p = r.prepareRequest(base);
  assert.equal(p.subject, "Please restore shop.example.com from a backup");
  assert.match(p.text, /^Hello,\n\nPlease restore my website shop\.example\.com from the backup of 10 Dec 2026, 02:30\.\n/);
  assert.match(p.text, /\nWebsite: shop\.example\.com\nBackup: 10 Dec 2026, 02:30\nCustomer login: alice\n/);
  assert.match(p.text, new RegExp(`\\nTechnical details\\nBackup id: ${id}\\nBackup time \\(UTC\\): 2026-12-10T02:30:00Z$`));
  assert.match(p.text, /replaces the website's current files and databases/);
  assert.doesNotMatch(p.text, /What went wrong/, "no note, no heading for one");
  assert.equal(p.mail, undefined, "no support email, no link");
  assert.equal(p.noteCapped, false);
});

test("greets the host by its name when one is set, and leaves the login out when unknown", () => {
  const p = r.prepareRequest({ ...base, hostName: "HostLelo", login: undefined });
  assert.match(p.text, /^Hello HostLelo,\n/);
  assert.doesNotMatch(p.text, /Customer login/);
});

test("the mailto: link decodes to the same subject and body; a note with & ? # a line break and non-Latin text survives", () => {
  const note = "Images gone & menu broken? See #main\nसाइट टूट गई — 店が壊れた 🙂";
  const p = r.prepareRequest({ ...base, note }, email);
  assert.ok(p.mail);
  assert.equal(p.mail.capped, false);
  const d = decode(p.mail.href);
  assert.equal(d.to, email);
  assert.equal(d.subject, p.subject);
  assert.equal(d.body.replace(/\r\n/g, "\n"), p.text);
  assert.ok(p.text.includes(`What went wrong:\n${note}\n`));
  // Every reserved character is escaped: one ? and one & in the whole link.
  assert.equal(p.mail.href.split("?").length, 2);
  assert.equal(p.mail.href.split("&").length, 2);
  assert.ok(!p.mail.href.includes("#"));
  assert.ok(p.mail.href.includes("%0D%0A"), "line breaks as mail writes them");
});

test("the note is cleaned: one kind of line break, no control characters, no broken halves", () => {
  assert.equal(r.cleanNote("  a\r\nb\rc\u0000\u0007d\te​  "), "a\nb\nc" + "d\te​");
  assert.equal(r.cleanNote("x\uD800y\uDC00z"), "x�y�z");
  // A cleaned note always fits in a link (encodeURIComponent throws on a lone half).
  assert.doesNotThrow(() => r.prepareRequest({ ...base, note: "\uD83D" + "a".repeat(10) }, email));
});

test("a very long note is cut at the letter limit, and the link stays well under 2,000 characters", () => {
  const p = r.prepareRequest({ ...base, note: "é".repeat(r.noteMaxLetters * 2) }, email);
  assert.equal(p.noteCapped, true);
  assert.equal(p.noteLetters, r.noteMaxLetters);
  assert.ok(p.mail.href.length <= r.linkMaxLength && r.linkMaxLength < 2000);
  assert.equal(p.mail.capped, true);
  const body = decode(p.mail.href).body.replace(/\r\n/g, "\n");
  const kept = body.match(/What went wrong:\n(.*)…\n/)[1];
  assert.equal(kept.length, p.mail.noteLetters);
  assert.ok(p.text.includes(kept), "the link holds the start of the same note");
  assert.match(r.capNotice(p), /longer than 1,000 letters.*first 1,000\..*room for the first \d+ letters.*Copy the request to send all of it\./);
});

test("letters are counted as a person counts them, and the cut never splits one", () => {
  const p = r.prepareRequest({ ...base, note: "🙂".repeat(r.noteMaxLetters + 5) });
  assert.equal(p.noteCapped, true);
  assert.equal(Array.from(p.text.match(/What went wrong:\n(.*)\n/)[1]).length, r.noteMaxLetters);
  const hindi = r.prepareRequest({ ...base, note: "साइट".repeat(200) }, email);
  assert.ok(hindi.mail.href.length <= r.linkMaxLength);
  assert.doesNotThrow(() => decodeURIComponent(hindi.mail.href.split("body=")[1]));
});

test("a short note in a link that fits is not called cut", () => {
  const p = r.prepareRequest({ ...base, note: "The shop page is blank." }, email);
  assert.equal(r.capNotice(p), "");
});

test("a hostile long value finishes quickly", () => {
  const started = Date.now();
  const p = r.prepareRequest({ ...base, note: "*%&?#\n".repeat(200000) }, email);
  assert.ok(Date.now() - started < 2000, `took ${Date.now() - started} ms`);
  assert.ok(p.mail.href.length <= r.linkMaxLength);
});

test("the subject's domain is escaped too", () => {
  const d = decode(r.prepareRequest({ ...base, domain: "xn--bcher-kva.example" }, email).mail.href);
  assert.equal(d.subject, "Please restore xn--bcher-kva.example from a backup");
});

test("the backup's time in UTC: whole seconds without .000, and a time that cannot be read stays as given", () => {
  assert.equal(r.utcTime("2026-12-10T02:30:00Z"), "2026-12-10T02:30:00Z");
  assert.equal(r.utcTime("2026-12-10T08:00:00+05:30"), "2026-12-10T02:30:00Z");
  assert.equal(r.utcTime("2026-12-10T02:30:00.250Z"), "2026-12-10T02:30:00.250Z");
  // The dialog writes this under Technical details: it must not throw.
  assert.equal(r.utcTime("not a time"), "not a time");
  assert.equal(r.utcTime(""), "");
});
