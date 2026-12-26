// The upload of a cPanel backup file for its mail alone (migration-api.ts,
// uploadMailFile), to the Email page of a website: what is sent where, how far
// it is, and what is said when it breaks off. The answer has the Go handler's
// shape (internal/api/website_email_move_file.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const urls = new Map();
function moduleURL(name) {
  if (!urls.has(name)) {
    const source = stripTypeScriptTypes(readFileSync(new URL(`./${name}.ts`, import.meta.url), "utf8"), { mode: "transform" }).replaceAll(/from "\.\/([a-z-]+)"/g, (_, other) => `from ${JSON.stringify(moduleURL(other))}`);
    urls.set(name, `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`);
  }
  return urls.get(name);
}
const api = await import(moduleURL("migration-api")), m = await import(moduleURL("mail-move"));

const account = "0123456789abcdef0123456789abcdef", id = "f".repeat(32), csrf = "c".repeat(43);
const source = (change = {}) => ({ source: { id, host: "", port: 0, key_line: "", install_command: "", host_keys: [], pinned_fingerprint: "", via: "mail_file", expires_at: "2026-12-27T10:00:00Z",
  mail_file: { user: "shop", domain: "shop.test", bytes: 5, newest: "2026-12-20T08:00:00Z", left_out: 2 }, ...change } });

// A browser's request that ends as told.
function browser(end) {
  const sent = {};
  globalThis.fetch = async () => new Response(JSON.stringify({ authenticated: true, csrf_token: csrf, expires_at: "2027-12-27T10:15:00Z" }), { status: 200, headers: { "Content-Type": "application/json" } });
  const listens = () => { const on = {}; return { on, addEventListener: (name, call) => { on[name] = call; } }; };
  globalThis.XMLHttpRequest = class {
    constructor() { Object.assign(this, listens()); this.upload = listens(); this.headers = {}; sent.request = this; }
    open(method, url) { Object.assign(sent, { method, url }); }
    setRequestHeader(name, value) { this.headers[name] = value; }
    abort() { this.on.abort(); }
    send(body) { sent.body = body; queueMicrotask(() => end(this)); }
  };
  return sent;
}
const answers = (status, value) => (request) => { request.upload.on.progress({ loaded: 3, total: 5, lengthComputable: true }); Object.assign(request, { status, responseText: JSON.stringify(value) }); request.on.load(); };
const file = { name: "cpmove-shop.tar.gz", size: 5 };

test("the file goes to the website's own address, and its answer is a connection to look through at once", async () => {
  const sent = browser(answers(200, source())), seen = [];
  const got = await api.uploadMailFile(account, file, (...at) => seen.push(at));
  assert.deepEqual([sent.method, sent.url, sent.body], ["POST", `/api/v1/websites/sites/${account}/email/move/file`, file]);
  assert.deepEqual([sent.request.headers["Content-Type"], sent.request.headers["X-CSRF-Token"]], ["application/octet-stream", csrf]);
  assert.deepEqual(seen, [[3, 5]]);
  assert.deepEqual([got.id, got.via, got.mail_file], [id, "mail_file", { user: "shop", newest: "2026-12-20T08:00:00Z", left_out: 2 }]);
  assert.ok(m.canLook(got) && m.keyToConfirm(got) === "");
  assert.ok(!m.canLook({ via: "", pinned_fingerprint: "" }) && m.canLook({ via: "", pinned_fingerprint: "SHA256:x" }));
});

test("only a source of this kind may come without a key, and it has to say what it is", () => {
  assert.equal(api.parseSource(source({ via: "" })), undefined);
  for (const mail_file of [undefined, {}, { user: "" }, { user: "shop", newest: 5 }, { user: "shop", left_out: -1 }]) assert.equal(api.parseSource(source({ mail_file })), undefined, JSON.stringify(mail_file));
});

test("a refusal keeps the server's words, and a lost connection says that nothing was kept", async () => {
  browser(answers(422, { detail: "The backup file has no mailbox of shop.test.", next: "Choose the right file, then press Upload." }));
  await assert.rejects(api.uploadMailFile(account, file, () => {}), (error) => error.status === 422 && error.detail === "The backup file has no mailbox of shop.test." && error.next === "Choose the right file, then press Upload.");
  browser(answers(200, source({ via: "whm", key_line: `x sifruno-migration-${id}` })));
  await assert.rejects(api.uploadMailFile(account, file, () => {}), /not taken/);
  browser((request) => request.on.error());
  await assert.rejects(api.uploadMailFile(account, file, () => {}), (error) => /keeps nothing of a file that did not arrive whole/.test(error.detail) && /press Upload again/.test(error.next));
  const stop = new AbortController();
  browser(() => stop.abort());
  await assert.rejects(api.uploadMailFile(account, file, () => {}, { signal: stop.signal }), /not taken/);
});

test("a file that cannot be one is not sent", async () => {
  const sent = browser(() => {});
  await assert.rejects(api.uploadMailFile(account, { name: "site.zip", size: 5 }, () => {}), (error) => /not a cPanel backup file/.test(error.detail));
  await assert.rejects(api.uploadMailFile(account, { name: "a.tar.gz", size: 33 * 1024 ** 3 }, () => {}), (error) => /larger than 32 GiB.*Connect to the old server instead\.$/.test(error.detail));
  assert.equal(sent.url, undefined);
});
