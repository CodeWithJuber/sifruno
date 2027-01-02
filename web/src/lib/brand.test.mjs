// The brand in place of Sifruno (lib/brand.ts, lib/product.ts): its checks,
// which are the server's (internal/brand), what becomes a link or a picture,
// the requests, and where the panel names itself. Synthetic data only.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";
import { deflateSync } from "node:zlib";

const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const moduleURL = (name) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(read(name), { mode: "transform" })).toString("base64")}`;
const brand = await import(moduleURL("./brand.ts"));
const product = await import(moduleURL("./product.ts"));
const contact = await import(moduleURL("./host-contact.ts"));

// A PNG's header is all the page reads.
function png(width, height) {
  const head = Buffer.alloc(25);
  head.write("\x89PNG\r\n\x1a\n", 0, "latin1"); head.writeUInt32BE(13, 8); head.write("IHDR", 12); head.writeUInt32BE(width, 16); head.writeUInt32BE(height, 20); head[24] = 8;
  return Buffer.concat([head, deflateSync(Buffer.alloc(8))]).toString("base64");
}

test("a name is one line of visible text, as the server takes it", () => {
  for (const ok of ["North Hosting", "शॉप", "क्\u200dष", "شمال", "a".repeat(80), "<b>"]) assert.equal(brand.nameProblem(ok), "", ok);
  for (const bad of ["", "North\u202eHosting", "North\u200bHosting", "a\nb", "a\u2028b", "a".repeat(81), "é".repeat(41), "--"]) assert.notEqual(brand.nameProblem(bad), "", JSON.stringify(bad));
});

test("help is an http or https page or one email address, and nothing that runs", () => {
  for (const ok of ["", "https://help.example.test/a?b#c", "http://help.example.test", "help@example.test", "mailto:help@example.test"]) assert.equal(brand.supportProblem(ok), "", ok);
  for (const bad of ["javascript:alert(1)", "data:text/html,x", "//example.test", "/help", "https://", "https://a:b@example.test", "https://a@example.test", "https://example.test\\@evil.test", "https://ex ample.test", "mailto:a@example.test?subject=x", "a#b@example.test", "ftp://example.test", "help"]) assert.notEqual(brand.supportProblem(bad), "", bad);
  assert.equal(brand.supportValue("help@example.test"), "mailto:help@example.test");
  assert.deepEqual(brand.supportLink("mailto:help@example.test"), { href: "mailto:help@example.test", text: "help@example.test", mail: true });
  assert.equal(brand.supportLink("javascript:alert(1)"), undefined);
  assert.equal(brand.supportLink(""), undefined);
});

test("an accent stands 3:1 on the panel's own surfaces, light and dark", () => {
  const tokens = read("../../../assets/design-tokens.json").toLowerCase();
  for (const s of [...brand.lightSurfaces, ...brand.darkSurfaces]) assert.ok(tokens.includes(`"${s}"`), s);
  assert.equal(brand.accentProblem(""), "");
  assert.equal(brand.accentProblem("#E8590C"), "");
  assert.match(brand.accentProblem("#ffd43b"), /too light/);
  assert.match(brand.accentProblem("#087f6f"), /too dark/);
  for (const bad of ["orange", "#e50", "#e8590c;x", "url(x)"]) assert.match(brand.accentProblem(bad), /six digits/, bad);
  assert.equal(brand.accentColour("red"), undefined);
});

test("the sentences are the server's, so both say the same of one value", () => {
  const go = read("../../../internal/brand/brand.go") + read("../../../internal/brand/look.go");
  for (const why of [brand.nameProblem(""), brand.nameProblem("a\u200b"), brand.nameProblem("--"), brand.supportProblem("x"), brand.accentProblem("x"), brand.accentProblem("#ffffff"), brand.accentProblem("#000000")]) assert.ok(go.includes(why), why);
});

test("a picture is known by its first bytes, never by its name", () => {
  const bytes = (s) => new Uint8Array(Buffer.from(s, "latin1"));
  assert.equal(brand.pictureKind(bytes("\x89PNG\r\n\x1a\nrest")), "png");
  assert.equal(brand.pictureKind(bytes("RIFF\x10\0\0\0WEBPVP8 ")), "webp");
  for (const svg of ["<svg onload=alert(1)>", "<?xml version='1.0'?><svg>", "\n <SVG xmlns='x'>"]) assert.equal(brand.pictureKind(bytes(svg)), "svg", svg);
  for (const other of ["GIF89a", "\xff\xd8\xff", "<html>", "", "RIFF\x10\0\0\0WAVE"]) assert.equal(brand.pictureKind(bytes(other)), "other", other);
  // A script that starts as a PNG does is still sent only as pixels (readLogo draws it).
  assert.match(read("./brand.ts"), /createImageBitmap\(file\)[\s\S]*drawLogo\(picture, size\)/);
});

test("a logo is shrunk to fit and never enlarged", () => {
  assert.deepEqual(brand.logoFit(2000, 500), { width: 640, height: 160 });
  assert.deepEqual(brand.logoFit(64, 64), { width: 64, height: 64 });
  assert.equal(brand.logoFit(10000, 100), undefined);
  assert.equal(brand.logoFit(15, 15), undefined);
  assert.deepEqual(brand.logoSize(png(200, 50)), { width: 200, height: 50 });
  assert.equal(brand.logoSize(png(5000, 50)), undefined);
  assert.equal(brand.logoSize(Buffer.from("<svg onload=alert(1)></svg>").toString("base64")), undefined);
  assert.equal(brand.logoSource("not base64!"), undefined);
  assert.ok(brand.logoHoldsName(png(200, 50)));
  assert.ok(!brand.logoHoldsName(png(64, 64)));
});

test("the tab's icon is the square logo, else the first letter, escaped", () => {
  const b = { name: "  <north>", logo: "", support: "", accent: "" };
  const icon = decodeURIComponent(brand.tabIcon(b));
  assert.match(icon, />N<\/text>/);
  assert.doesNotMatch(icon, /<north>/);
  assert.match(brand.tabIcon({ ...b, logo: png(64, 64) }), /^data:image\/png/);
  assert.match(brand.tabIcon({ ...b, logo: png(200, 50) }), /^data:image\/svg/);
});

test("an answer that is no brand is refused, and one without a name is none", () => {
  const good = { name: "North", logo: "", support: "", accent: "" };
  assert.deepEqual(brand.parseBrand({ ...good, $schema: "x" }), good);
  assert.deepEqual(brand.parseBrand({ ...good, name: "" }), { ...good, name: "" });
  // The server's own copy of a logo may be larger than the one that was sent.
  assert.ok(brand.parseBrand({ ...good, logo: "A".repeat(340 * 1024) }));
  for (const bad of [null, [], {}, { ...good, name: 5 }, { ...good, name: "a\u202eb" }, { ...good, name: " North" }, { ...good, logo: "<svg>" }, { ...good, logo: "A".repeat(400 * 1024) }]) assert.equal(brand.parseBrand(bad), undefined);
  assert.equal(brand.parseSavedBrand(good), undefined);
  assert.equal(brand.parseSavedBrand({ ...good, revision: 2 }).revision, 2);
});

async function answered(status, body, work) {
  const calls = [];
  const before = globalThis.fetch;
  globalThis.fetch = async (url, init) => { calls.push({ url, ...init }); if (status === 0) throw new TypeError("x"); return new Response(JSON.stringify(body), { status }); };
  try { return { calls, value: await work().then((v) => v, (e) => e) }; } finally { globalThis.fetch = before; }
}

test("requests: who reads which route, what a save sends, and what an error says", async () => {
  const shown = { name: "North", logo: "", support: "", accent: "" };
  assert.equal((await answered(200, shown, () => brand.getShownBrand(false))).calls[0].url, "/api/v1/session/brand");
  assert.equal((await answered(200, shown, () => brand.getShownBrand(true))).calls[0].url, "/api/v1/brand");
  // A server from before brands.
  assert.equal((await answered(404, {}, () => brand.getShownBrand(true))).value.name, "");
  assert.equal((await answered(503, { detail: "No." }, () => brand.getShownBrand(true))).value.status, 503);

  const values = { name: " North ", support: "help@example.test", accent: "#E8590C" };
  const save = await answered(200, { ...shown, revision: 4 }, () => brand.saveBrand("mine", values, undefined, 3, "csrf"));
  assert.equal(save.calls[0].url, "/api/v1/brand/mine");
  assert.equal(save.calls[0].headers["X-CSRF-Token"], "csrf");
  assert.deepEqual(JSON.parse(save.calls[0].body), { name: "North", support: "mailto:help@example.test", accent: "#e8590c", expected_revision: 3 });
  assert.equal(brand.saveBody(values, "", 3).logo, "");
  const reset = await answered(200, { ...shown, name: "", revision: 5 }, () => brand.resetBrand("server", 4, "csrf"));
  assert.equal(reset.calls[0].url, "/api/v1/brand/server/reset");
  assert.deepEqual(JSON.parse(reset.calls[0].body), { expected_revision: 4 });

  const refused = (await answered(422, { detail: "The name is too long.", errors: [{ location: "body.name", message: "brand: name" }] }, () => brand.saveBrand("server", values, undefined, 1, "c"))).value;
  assert.equal(refused.field, "name");
  assert.equal(refused.why, "The name is too long.");
  assert.ok((await answered(409, { detail: "Someone saved." }, () => brand.saveBrand("server", values, undefined, 1, "c"))).value.stale);
  const lost = (await answered(0, null, () => brand.saveBrand("server", values, undefined, 1, "c"))).value;
  assert.match(lost.next, /reload the page to see what is saved/);
});

test("the panel's own name: in titles and sentences, and never while it is unknown", () => {
  assert.equal(product.titleOf("Home"), "Home · Sifruno");
  assert.equal(product.brandWords("Check that Sifruno is running."), "Check that Sifruno is running.");
  let told = 0;
  const stop = product.subscribeProductName(() => { told++; });
  product.setProductName("North $& Co");
  assert.equal(product.titleOf("Home"), "Home · North $& Co");
  assert.equal(product.brandWords("Check that Sifruno is running, or sifruno.service."), "Check that North $& Co is running, or sifruno.service.");
  product.setProductName("");
  assert.equal(product.titleOf("Home"), "Home");
  assert.equal(product.brandWords("Ask Sifruno."), "Ask this panel.");
  product.setProductName(undefined);
  assert.equal(product.titleOf("Home"), "Home · Sifruno");
  assert.equal(told, 3);
  stop();
});

test("no page names the tab Sifruno by itself", () => {
  const src = new URL("../", import.meta.url);
  for (const name of readdirSync(src, { recursive: true }).filter((f) => f.endsWith(".tsx"))) {
    assert.doesNotMatch(readFileSync(new URL(name.replaceAll("\\", "/"), src), "utf8"), /document\.title = .*Sifruno/, name);
  }
});

test("a brand's http page is a link where a customer sees its host", () => {
  const c = { name: "North", email: "", phone: "", url: "http://help.example.test/a" };
  assert.deepEqual(contact.contactView(c).url, { text: "help.example.test/a", href: "http://help.example.test/a" });
  assert.equal(contact.contactView({ ...c, url: "http://a:b@example.test" }).url, undefined);
  assert.notEqual(contact.fieldProblem("url", "http://help.example.test"), "");
});
