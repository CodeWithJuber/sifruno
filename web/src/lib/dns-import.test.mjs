// Importing a zone file (dns-import.ts, and its requests in
// website-dns-api.ts): the preview is read strictly, sorted into what is
// ticked, what needs a decision and what is left out, and the write sends
// the same text, serial, revision and plan. The answers have the Go handler's
// shape (internal/api/dns_import_plan.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const api = await import(moduleURL(read("./website-dns-api.ts").replace('"./sites-api"', JSON.stringify(moduleURL(read("./sites-api.ts")))).replace('"./your-host"', JSON.stringify(moduleURL(read("./your-host.ts"))))));
const di = await import(moduleURL(read("./dns-import.ts")));

const id = "0123456789abcdef0123456789abcdef";
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-25T10:15:00Z" };
const row = (over = {}) => ({ name: "blog", outside: false, type: "A", ttl: 3600, state: "new", file: ["198.51.100.7"], current: [], after: ["198.51.100.7"], take: true, ...over });
const rows = [
  row({ name: "@", state: "left_out", after: [], take: false, note: "The website is on this server now, so its address here stays." }),
  row({ name: "@", type: "MX", file: ["0 example.com"], after: ["0 mail.example.com"], note: "In the file, mail goes to the domain's own address." }),
  row(),
  row({ name: "b", state: "replaces", current: ["192.0.2.9"], take: false, note: "The zone has other values here. Tick it to replace them." }),
  row({ name: "@", type: "TXT", state: "adds", file: ["new=1"], current: ["old=1"], after: ["old=1", "new=1"] }),
  row({ name: "same", state: "same", current: ["198.51.100.7"], after: [], take: false }),
  row({ name: "other.test", outside: true, state: "left_out", after: [], take: false, note: "This name is not part of the website's domain." }),
];
const preview = { $schema: "http://127.0.0.1/schemas/WebsiteDNSImportPreview.json", account_id: id, revision: 7, domain: "example.com", serial: 2026122501, plan: "5e".repeat(32), records: rows, ttl_limited: false, has_mx: false };
const zone = { account_id: id, revision: 7, available: true, domain: "example.com", hosted: true, serial: 2026122501, record_sets: [], recent: [], nameservers: [], address: "", ready: false, signed: false, keys: [] };

function server(...answers) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    const [status, body] = answers.shift() ?? [500, {}];
    return new Response(body === undefined ? "" : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("a preview sends the text and the website's revision, and reads every row", async () => {
  const calls = server([200, session], [200, preview]);
  const got = await api.previewDnsImport(zone, "blog A 198.51.100.7\n");
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/dns/import/preview`);
  assert.equal(calls[1].init.headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, text: "blog A 198.51.100.7\n" });
  assert.equal(got.records.length, 7);
  assert.equal(got.records[2].note, "");
  assert.equal(got.plan, preview.plan);
});

test("a preview in another form is refused, and says that nothing was read", async () => {
  for (const bad of [
    { ...preview, serial: 0 }, { ...preview, plan: undefined }, { ...preview, plan: "" }, { ...preview, plan: "5E".repeat(32) }, { ...preview, records: undefined }, { ...preview, has_mx: "no" }, { ...preview, account_id: "a".repeat(32) },
    ...[{ state: "gone" }, { take: "yes" }, { after: [] }, { state: "left_out" }, { type: "SRV" }, { name: "" }, { name: "a b" }, { outside: true }, { file: [1] }, { note: 3 }].map((over) => ({ ...preview, records: [row(over)] })),
  ]) {
    server([200, session], [200, bad]);
    await assert.rejects(api.previewDnsImport(zone, "x"), (error) => error.message === "The zone file was not read." && error.next.startsWith("Reload the page"));
  }
  server([200, session], [422, { title: "Unprocessable Entity", detail: 'Line 2 of this text is not a DNS record, near "x", so nothing was read. Correct or remove that line, then try again.' }]);
  await assert.rejects(api.previewDnsImport(zone, "x"), (error) => error.message === "The zone file was not read." && error.why.startsWith("Line 2") && error.next === "");
  // A preview changes nothing, so an answer that never came says so.
  globalThis.fetch = async (url) => { if (url === "/api/v1/session") return new Response(JSON.stringify(session)); throw new TypeError("network"); };
  await assert.rejects(api.previewDnsImport(zone, "x"), (error) => error.message === "The zone file was not read." && !/may still finish/.test(error.why));
});

test("the old server's zone file is read for this website, and nothing else is taken for it", async () => {
  const kept = { $schema: "x", account_id: id, domain: "example.com", read_at: "2026-12-25T10:15:00Z", text: "blog A 198.51.100.7\n" };
  const calls = server([200, kept]);
  assert.deepEqual(await api.readOldZone(id), { read_at: kept.read_at, text: kept.text });
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/dns/import/old`);
  assert.equal(calls[0].init.method, "GET");
  for (const bad of [{ ...kept, account_id: "a".repeat(32) }, { ...kept, text: "" }, { ...kept, text: 3 }, { ...kept, read_at: "soon" }]) {
    server([200, bad]);
    await assert.rejects(api.readOldZone(id), (error) => error.message === "The old server's records were not read." && error.next.startsWith("Reload the page"));
  }
  server([404, { title: "Not Found", detail: "No DNS records of the old server are kept for this website. Download the zone file from the domain's old DNS host and import that." }]);
  await assert.rejects(api.readOldZone(id), (error) => error.why.startsWith("No DNS records of the old server") && error.next === "");
  await assert.rejects(api.readOldZone("../x"), (error) => error.why === "This address does not point to a website.");
  // The zone says whether there is one; most websites have none.
  assert.equal(api.parseWebsiteDns(zone).old_records, "");
  assert.equal(api.parseWebsiteDns({ ...zone, old_records: kept.read_at }).old_records, kept.read_at);
  assert.equal(api.parseWebsiteDns({ ...zone, old_records: "soon" }), undefined);
  assert.match(di.oldZoneWords("Dec 25, 2026"), /old server's own DNS had on Dec 25, 2026.*another DNS host/);
});

test("the write names the preview's serial, revision and plan, the same text and only names and types", async () => {
  const calls = server([200, session], [200, { ...zone, serial: 2026122503 }]);
  const next = await api.importDnsRecords({ ...zone, serial: 1, revision: 3 }, preview, "the text", [rows[1], rows[2]]);
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/dns/import`);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_serial: 2026122501, expected_plan: preview.plan, text: "the text", take: [{ name: "@", type: "MX" }, { name: "blog", type: "A" }] });
  assert.equal(next.serial, 2026122503);
});

test("a write that stopped half way is not titled as if nothing was written", async () => {
  const detail = "Not every record was written. Stopped at A of b.example.com: the DNS zone changed meanwhile. Reload the page to see the records as they are now, then try again. Written: A of a.example.com.";
  server([200, session], [409, { title: "Conflict", detail }]);
  await assert.rejects(api.importDnsRecords(zone, preview, "x", [rows[2]]), (error) => error.message === "The import did not finish." && error.why === detail && error.next === "");
  server([200, session], [503, { title: "Service Unavailable", detail: `Not every record was written. Stopped at A of b.example.com: the DNS server did not confirm it, so the panel cannot tell whether it was written. Reload the page to see the records as they are now, then try again. Written: ${"A of a-long-name.example.com, ".repeat(40)}` }]);
  // What is longer than the page keeps is cut at the lists, not at why.
  await assert.rejects(api.importDnsRecords(zone, preview, "x", [rows[2]]), (error) => error.message === "The panel could not confirm the change." && error.why.length === 900 && error.why.includes("then try again. Written: A of a-long"));
});

test("each look at a file starts with its own ticks, also when the zone and the number of rows are the same", () => {
  const first = di.lookedAt(undefined, "x", preview);
  const again = di.lookedAt(first, "x", { ...preview, records: rows.map((r) => ({ ...r, take: false })) });
  assert.deepEqual([first.text, first.preview, first.look], ["x", preview, 1]);
  assert.equal(again.look, 2);
  assert.equal(di.lookedAt(again, "y", preview).look, 3);
});

test("rows are sorted by what the person has to do, and stay there while ticked", () => {
  const g = di.importGroups(rows);
  assert.deepEqual([g.ready, g.ask, g.same, g.leftOut].map((list) => list.map(di.importKey)), [["MX @", "A blog", "TXT @"], ["A b"], ["A same"], ["A @", "A other.test"]]);
  assert.deepEqual([...di.firstTicks(rows)], ["MX @", "A blog", "TXT @"]);
});

test("a reason that several rows share is said once, in the file's order", () => {
  const cpanel = ["ftp", "cpanel"].map((name) => row({ name, take: false, note: "cPanel's own" }));
  assert.deepEqual(di.byReason([cpanel[0], rows[3], cpanel[1]]), [{ note: "cPanel's own", records: cpanel }, { note: rows[3].note, records: [rows[3]] }]);
});

test("a row shows what is there, what it becomes, and the file's words when they differ", () => {
  assert.deepEqual(di.importLines(rows[2]), [{ label: "", values: ["198.51.100.7"] }]);
  assert.deepEqual(di.importLines(rows[1]).map((l) => l.label), ["In the file", "After the import"]);
  assert.deepEqual(di.importLines(rows[3]).map((l) => l.label), ["In the zone now", "After the import"]);
  assert.deepEqual(di.importLines(rows[4]), [{ label: "In the zone now", values: ["old=1"] }, { label: "After the import", values: ["old=1", "new=1"] }]);
  // One that is there already, but for a value the server leaves out.
  assert.deepEqual(di.importLines(rows[5]), [{ label: "", values: ["198.51.100.7"] }]);
  assert.deepEqual(di.importLines(row({ name: "@", type: "TXT", state: "same", file: ["keep=1", "v=spf1 include:a.test ~all"], current: ["keep=1", "v=spf1 mx -all"], after: [], take: false, note: "The Email page keeps the SPF record." })),
    [{ label: "In the file", values: ["keep=1", "v=spf1 include:a.test ~all"] }, { label: "In the zone now", values: ["keep=1", "v=spf1 mx -all"] }]);
  // One the file does not have is not said to come from it.
  assert.deepEqual(di.importLines(row({ file: [] })), [{ label: "", values: ["198.51.100.7"] }]);
  assert.equal(di.importStateWords(rows[3]), "Replaces what is there");
  assert.equal(di.importStateWords(rows[2]), "");
  assert.equal(di.shortValue("x".repeat(1000)).length, 383);
  assert.equal(di.shortValue("v=DKIM1; p=abc"), "v=DKIM1; p=abc");
});

test("a zone that would have no MX record says what happens to mail", () => {
  assert.match(di.mailWarning(preview, new Set()), /mail to example\.com goes to this server .* Tick the MX record below/);
  assert.match(di.mailWarning({ ...preview, records: [rows[2]] }, new Set(["A blog"])), /Add an MX record/);
  assert.equal(di.mailWarning(preview, new Set(["MX @"])), "");
  assert.equal(di.mailWarning({ ...preview, has_mx: true }, new Set()), "");
});

test("a text is checked before it is sent, by the server's bound in bytes", () => {
  assert.match(di.zoneTextProblem(" \n", 10), /Choose the zone file/);
  assert.equal(di.zoneTextProblem("é".repeat(5), 10), undefined);
  assert.match(di.zoneTextProblem("é".repeat(131073), api.maxZoneFileBytes), /larger than 256 KiB/);
  const go = read("../../../internal/zonefile/zonefile.go");
  assert.match(go, /MaxBytes = 256 << 10/);
  assert.equal(api.maxZoneFileBytes, 256 << 10);
});
