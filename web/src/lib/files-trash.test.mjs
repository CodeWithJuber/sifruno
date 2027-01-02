// A website's trash: the client and its sentences, with synthetic answers.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const filesURL = moduleURL(read("./files-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const api = await import(filesURL);
const words = await import(moduleURL(read("./files-trash.ts").replaceAll('"./files-api"', JSON.stringify(filesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const id = "1800000000-0123456789abcdef";
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2027-01-02T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const item = (change = {}) => ({ id, path: "public_html/blog", type: "folder", size: 2048, size_partial: false, deleted: "2027-01-02T10:00:00Z", removed_after: "2027-02-01T10:00:00Z", ...change });
const trash = (change = {}) => ({ $schema: "http://localhost/schemas/WebsiteTrash.json", items: [item()], skipped: 0, truncated: false, keep_days: 30, ...change });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the trash is read strictly", () => {
  assert.deepEqual(api.parseTrash(trash()).items, [item()]);
  for (const bad of [trash({ items: [item({ path: "../etc" })] }), trash({ items: [item({ path: "" })] }), trash({ items: [item({ id: "../x" })] }), trash({ items: [item(), item()] }), trash({ items: [item({ size: -1 })] }), trash({ items: null })]) {
    assert.equal(api.parseTrash(bad), undefined);
  }
});

test("delete sends trash only when it moves to the trash", async () => {
  const sent = [];
  const entry = { name: "blog", type: "folder", size: 0, mode: "0755", modified: "2027-01-02T10:00:00Z" };
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    sent.push([url, JSON.parse(init.body)]);
    return json(entry);
  }, async () => {
    await api.deleteEntry(accountId, "public_html/blog", { trash: true });
    await api.deleteEntry(accountId, "public_html/blog");
  });
  const url = `/api/v1/websites/sites/${accountId}/files/delete`;
  assert.deepEqual(sent, [[url, { path: "public_html/blog", trash: true }], [url, { path: "public_html/blog" }]]);
});

test("put back, delete for good and empty use their routes", async () => {
  const sent = [];
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    sent.push([url.slice(url.lastIndexOf("/") + 1), init.method, init.body && JSON.parse(init.body)]);
    return url.endsWith("/put-back") ? json(item()) : url.endsWith("/trash") ? json(trash()) : json({ left: 1 });
  }, async () => {
    assert.equal((await api.listTrash(accountId)).keep_days, 30);
    assert.equal((await api.putBack(accountId, id)).path, "public_html/blog");
    assert.equal(await api.purgeItem(accountId, id), 1);
    assert.equal(await api.emptyTrash(accountId), 1);
    await assert.rejects(api.purgeItem(accountId, "../x"), /Nothing was deleted/);
  });
  assert.deepEqual(sent, [["trash", "GET", undefined], ["put-back", "POST", { id }], ["purge", "POST", { id }], ["empty-trash", "POST", {}]]);
});

test("a refusal keeps the server's words", async () => {
  const detail = "Something with that name is there now, so it was not put back and nothing was replaced. Rename, move or delete what is there, then put it back.";
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail }, 409), async () => {
    await assert.rejects(api.putBack(accountId, id), (error) => error.message === "It was not put back." && error.why === detail);
  });
});

test("the trash's sentences", () => {
  assert.equal(words.itemName(item()), "blog");
  assert.equal(words.fromFolder(item()), "/public_html");
  assert.equal(words.fromFolder(item({ path: "notes.txt" })), "the home folder");
  assert.equal(words.itemSize(item()), "2\u00a0KB");
  assert.equal(words.itemSize(item({ size_partial: true })), "at least 2\u00a0KB");
  assert.equal(words.itemSize(item({ type: "link", size: 0 })), "a link");
  assert.match(words.trashRules(), /disk quota.*older than 30 days.*next time the file manager is used.*not at a set time/);
  assert.equal(words.purgeQuestion([item()]).title, "Delete blog for good?");
  assert.equal(words.purgeQuestion([item(), item()]).title, "Delete 2 items for good?");
  assert.match(words.emptyQuestion(2, 1).body, /^All 3 items in it are deleted for good\. This cannot be undone/);
  assert.equal(words.trashDone("putBack", 1, 1, "blog"), "Put back blog.");
  assert.equal(words.trashDone("purge", 2, 3), "Deleted 2 of 3 for good.");
  assert.equal(words.trashDone("purge", 0, 1, "blog"), "");
  assert.equal(words.leftSentence(0), "");
  assert.match(words.leftSentence(2), /^2 items are still in the trash/);
});
