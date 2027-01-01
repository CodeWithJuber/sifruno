// Several mailboxes from a list (several-mailboxes.ts): what a CSV line and a
// title line are, every wrong line said at once, and what is left after a run
// that stopped. No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts")), hostURL = moduleURL(read("./your-host.ts"));
const mailURL = moduleURL(read("./website-email-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./your-host"', JSON.stringify(hostURL)));
const mail = await import(mailURL);
const list = await import(moduleURL(read("./several-mailboxes.ts").replaceAll('"./website-email-api"', JSON.stringify(mailURL))));

const email = { domain: "example.com", allowance_mb: 2048, mailboxes: [{ name: "info", quota_mb: 1024 }], forwarders: [{ name: "sales", to: ["info@example.com"] }] };
const readList = (text, mb = 100) => list.readMailboxList(text, email, mb, () => "made-by-the-panel");

test("a line's cells: commas, semicolons or tabs, and quotes as a spreadsheet writes them", () => {
  assert.deepEqual(list.cellsOf("anna, pass word ,200"), ["anna", "pass word", "200"]);
  assert.deepEqual(list.cellsOf("anna;a,b;200"), ["anna", "a,b", "200"]);
  assert.deepEqual(list.cellsOf("anna\ta;b,c"), ["anna", "a;b,c"]);
  assert.deepEqual(list.cellsOf('anna,"a,""b""; c",200'), ["anna", 'a,"b"; c', "200"]);
  assert.deepEqual(list.cellsOf('anna,pa"ss'), ["anna", 'pa"ss']);
  assert.deepEqual(list.cellsOf("anna"), ["anna"]);
});

test("names, whole addresses, passwords and sizes; the panel makes what is left out", () => {
  const { mailboxes, problems } = readList("\uFEFFanna\r\n\r\nBen@Example.com, his own word, 250\r\ncarl,,300\r\n");
  assert.deepEqual(problems, []);
  assert.deepEqual(mailboxes, [
    { line: 1, name: "anna", password: "made-by-the-panel", generated: true, mb: 100 },
    { line: 3, name: "ben", password: "his own word", generated: false, mb: 250 },
    { line: 4, name: "carl", password: "made-by-the-panel", generated: true, mb: 300 },
  ]);
  assert.equal(list.countListed("anna\n\nben\n"), 2);
  assert.equal(list.countListed("  \n"), 0);
});

test("a first line that names the columns is no mailbox, and a mailbox called accounts is", () => {
  assert.deepEqual(readList("Email,Password,Quota\nanna,hers-and-hers,100").mailboxes.map((m) => m.name), ["anna"]);
  assert.deepEqual(readList("Email address\nanna@example.com").mailboxes.map((m) => m.name), ["anna"]);
  assert.deepEqual(readList("accounts\nanna").mailboxes.map((m) => m.name), ["accounts", "anna"]);
  assert.deepEqual(readList("accounts").mailboxes.map((m) => m.name), ["accounts"]);
  assert.deepEqual(readList("name, secret-word-1\nanna").mailboxes.map((m) => m.name), ["name", "anna"]);
});

test("every wrong line is said, by its number, and never with its password", () => {
  const { mailboxes, problems } = readList(["info", "sales", "anna", "anna", "ben@other.test", "carl,short", "dora,long enough,10", "not ok", ",long enough", "emma,$not-this-one"].join("\n"));
  assert.deepEqual(mailboxes.map((m) => m.name), ["anna"]);
  assert.deepEqual(problems.map((p) => p.line), [1, 2, 4, 5, 6, 7, 8, 9, 10]);
  const said = problems.map((p) => p.text);
  assert.match(said[0], /info@example\.com exists already, as a mailbox/);
  assert.match(said[1], /sales@example\.com exists already, as a forwarder/);
  assert.equal(said[2], "anna@example.com stands on line 3 already.");
  assert.equal(said[3], "ben@other.test is not an address of example.com.");
  assert.match(said[4], /at least 8 characters/);
  assert.match(said[5], /^The size, in MB: Choose from 50 MB/);
  assert.doesNotMatch(said.join(" "), /short|long enough|not-this-one/);
});

test("the whole list: how many fit, by the server's limit or the plan's, and the allowance", () => {
  const sizeOf = (mb) => `${mb} MB`, of = (n, mb = 1) => Array.from({ length: n }, () => ({ mb }));
  assert.equal(list.listProblem(of(3, 300), email, sizeOf), undefined);
  assert.equal(list.listProblem(of(1024, 1).slice(0, 99), email, sizeOf), undefined);
  assert.match(list.listProblem(of(100), email, sizeOf), /^The list has 100 mailboxes, and 99 more fit: this website has 1 of the 100/);
  assert.match(list.listProblem(of(3), email, sizeOf, 2), /and 1 more fits: this website has 1 of the 2/);
  assert.match(list.listProblem(of(1), email, sizeOf, 1), /no more fit/);
  assert.equal(list.listProblem(of(31, 1), { ...email, mailboxes: [] }, sizeOf), undefined);
  assert.equal(list.listProblem(of(30, 1), { ...email, mailboxes: [] }, sizeOf, undefined, true), undefined);
  assert.equal(list.listProblem(of(31, 1), { ...email, mailboxes: [] }, sizeOf, undefined, true), "The list has 31 mailboxes, and 30 changes to a website's email can be made in 10 minutes. Make the first 30 now and the others after 10 minutes.");
  assert.match(list.listProblem(of(2, 600), email, sizeOf), /^These mailboxes need 1200 MB, and 1024 MB of the website's 2048 MB is left/);
});

test("after a run that stopped, only the lines not made are left", () => {
  assert.equal(list.linesLeft("Email,Password\r\nanna,one-long-word\r\n\r\nben\r\ncarl", new Set([2, 4])), "Email,Password\ncarl");
  assert.equal(list.linesLeft("anna\nben", new Set([1, 2])), "");
  assert.equal(list.madeText(3, 3), "Made 3 mailboxes.");
  assert.equal(list.madeText(1, 1), "Made 1 mailbox.");
  assert.equal(list.madeText(2, 5), "Made 2 of 5 mailboxes.");
  assert.equal(list.madeText(0, 5), "No mailbox was made.");
});

test("the file of passwords, and a file that is no list", () => {
  assert.equal(list.passwordsFile([{ name: "anna", password: "=1+1" }, { name: "ben", password: "x" }], "example.com"), "anna@example.com\t=1+1\r\nben@example.com\tx\r\n");
  assert.equal(list.passwordsFileName("example.com"), "mailboxes-example.com.txt");
  assert.equal(list.notAList("anna"), undefined);
  assert.match(list.notAList(undefined), /larger than 256 KB/);
  assert.match(list.notAList("PK\u0003\u0004\0"), /save the list as/);
});
