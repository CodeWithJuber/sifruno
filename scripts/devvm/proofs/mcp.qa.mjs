// AI assistants at /mcp, run by `proof.sh mcp` against a panel in the dev VM
// that runs as sifpanel with the real broker. An admin turns them on in
// Settings in a browser; a script then connects as an assistant does, in the
// current form of the protocol and in the older one, with a token of each
// scope, and the answers are compared with the panel's own API and with the
// server. Then who may not, and off again. However it ends, it deletes its
// website. It prints no key, password, code or token.
//   node mcp.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const domain = makeSite.replace(/^make:/, "");
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8", timeout: 600_000 }).trim();

// ---- An authenticator app (RFC 6238, the panel's parameters) ------------------

function hotp(secret, counter) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(counter));
  const h = createHmac("sha1", key).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}
// A code works once; the panel takes the next 30 seconds' code too.
const lastStep = new Map();
async function code(secret) {
  // Two seconds late: the VM's clock can be a little behind this one, and the
  // panel refuses a code that is further ahead of its own clock.
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await sleep(500);
  lastStep.set(secret, next);
  return hotp(secret, next);
}
const newPassword = () => `proof ${randomBytes(12).toString("hex")}`;

// ---- The panel without a browser ---------------------------------------------

const admin = { cookie: "", csrf: "" };
async function call(method, path, body, headers = {}) {
  const response = await fetch(origin + path, { method, headers: { "Content-Type": "application/json", Origin: origin, ...(admin.cookie ? { Cookie: admin.cookie, "X-CSRF-Token": admin.csrf } : {}), ...headers },
    body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
  const cookie = response.headers.get("set-cookie");
  if (cookie) admin.cookie = cookie.split(";")[0];
  const value = await response.json().catch(() => ({}));
  if (value?.csrf_token) admin.csrf = value.csrf_token;
  return { status: response.status, value };
}
// What the API answers this token, for comparing.
const asToken = async (token, path) => { const r = await fetch(origin + path, { headers: { Authorization: `Bearer ${token}` } }); return { status: r.status, value: await r.json().catch(() => ({})) }; };

// ---- An assistant ---------------------------------------------------------------

const now = "2026-07-28", before = "2025-11-25";
const meta = { "io.modelcontextprotocol/protocolVersion": now, "io.modelcontextprotocol/clientInfo": { name: "proof", version: "1" }, "io.modelcontextprotocol/clientCapabilities": {} };
async function send(token, message, headers = {}) {
  const response = await fetch(`${origin}/mcp`, { method: "POST", headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream", ...(token ? { Authorization: `Bearer ${token}` } : {}), ...headers }, body: typeof message === "string" ? message : JSON.stringify(message) });
  const text = await response.text();
  let value; try { value = JSON.parse(text); } catch { value = undefined; }
  return { status: response.status, headers: response.headers, text, value };
}
let id = 0;
const ask = (token, method, params = {}) => send(token, { jsonrpc: "2.0", id: ++id, method, params: { ...params, _meta: meta } }, { "MCP-Protocol-Version": now, "Mcp-Method": method, ...(method === "tools/call" ? { "Mcp-Name": params.name } : {}) });
const tool = async (token, name, args = {}) => { const r = await ask(token, "tools/call", { name, arguments: args }); return { status: r.status, refused: r.value?.result?.isError === true, answer: r.value?.result?.structuredContent, said: r.value?.result?.content?.[0]?.text ?? r.value?.error?.message ?? "" }; };
const names = async (token) => ((await ask(token, "tools/list")).value?.result?.tools ?? []).map((t) => t.name).join();

// ---- A browser --------------------------------------------------------------------

const host = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(host ? [`--host-resolver-rules=MAP ${host} 127.0.0.1`] : [])] });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: Boolean(httpsOrigin) });
const page = await context.newPage(), by = (testId) => page.getByTestId(testId);
page.setDefaultTimeout(180_000);
page.on("pageerror", (e) => errors.push(e.message));
async function shoot(name) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate((dir) => { document.documentElement.dir = dir; }, dir);
    await by("ai-assistants").scrollIntoViewIfNeeded();
    await page.waitForTimeout(250);
    if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)) wide.push(`${width}-${dir}`);
    if (dir === "ltr") await by("ai-assistants").screenshot({ path: join(outDir, `${width}-${name}.png`) });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, both directions`, wide.length === 0, wide.join());
}
const turnTo = async (on) => {
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/mcp") && r.request().method() === "POST");
  await by("assistants-on").click();
  check(`the switch in Settings turns it ${on ? "on" : "off"}`, (await answer).status() === 200);
  await by("assistants-address").waitFor({ state: on ? "visible" : "detached" });
};

let site;
try {
  step("1. A WordPress website and an admin in a browser");
  check("the access key signs in on the server", (await call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { password: newPassword(), secret: (await call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const started = await call("POST", "/api/v1/websites/wordpress", { domain, title: "Bread", admin_user: "shopowner", admin_email: "owner@example.test", admin_password: newPassword(), php_version: "8.3" });
  let job = started.value.job;
  for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 25 * 60_000;) { await sleep(4000); job = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job ?? job; }
  site = (await call("GET", "/api/v1/websites/sites")).value.sites?.find((s) => s.domain === domain);
  if (!check("the WordPress website is made", job?.state === "succeeded" && site, JSON.stringify(started.value).slice(0, 200))) throw new Error("no website to go on with");
  const tokens = {};
  for (const scope of ["look", "websites", "admin"]) tokens[scope] = (await call("POST", "/api/v1/session/tokens", { name: `Proof ${scope}`, expires_in_days: 1, scope })).value.token;
  check("a token of each scope is made", Object.values(tokens).every(Boolean));
  await page.goto(`${base}/settings#ai-assistants`);
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(root.password);
  await page.getByLabel("6-digit code", { exact: true }).fill(await code(root.secret));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await by("ai-assistants").waitFor();
  await page.goto(`${base}/settings#ai-assistants`);
  await by("assistants-on").waitFor();

  step("2. Off, as on every new server");
  check("the switch is off", await by("assistants-on").getAttribute("aria-checked") === "false");
  await shoot("off");
  // The same answer as an address that the panel does not know.
  const same = async (token) => { const ask = (path) => fetch(origin + path, { method: "POST", headers: { "Content-Type": "application/json", ...(token ? { Authorization: `Bearer ${token}` } : {}) }, body: "{}" }); const [a, b] = [await ask("/mcp"), await ask("/not-there")]; return a.status === b.status && await a.text() === await b.text() && a.status >= 400; };
  check("/mcp answers as an unknown address does, with a token and without", await same(tokens.admin) && await same(""));

  step("3. On, and what an assistant reads");
  await turnTo(true);
  await shoot("on");
  check("the page names the address it was opened at", (await by("assistants-address").innerText()).trim() === `${base}/mcp`);
  check("the example is JSON with a place for the token", JSON.parse(await by("assistants-example").innerText()).mcpServers.sifruno.headers.Authorization === "Bearer PASTE_YOUR_API_TOKEN_HERE");
  check("the switch's file is the panel's alone", inGuest("setting") === "600 sifpanel", inGuest("setting"));
  const found = await ask(tokens.admin, "server/discover");
  check("the server says which versions it speaks", found.status === 200 && found.value.result.supportedVersions?.includes(now), found.text.slice(0, 200));
  check("each token gets the tools of its scope", await names(tokens.look) === "get_server_overview" && await names(tokens.websites) === "list_websites,get_website" && await names(tokens.admin) === "list_websites,get_website,list_website_backups,get_website_errors,get_server_health");
  const mine = (await tool(tokens.websites, "list_websites", { contains: domain })).answer;
  check("the website is listed, with its versions", mine?.total === 1 && mine.websites[0].id === site.account_id && mine.websites[0].state === "active" && mine.websites[0].php_version === "8.3" && /^\d/.test(mine.websites[0].wordpress_version_at_setup ?? ""), JSON.stringify(mine));
  const one = (await tool(tokens.websites, "get_website", { website: domain })).answer;
  check("its disk use is what the panel measures", one?.use?.disk_used_bytes > 1 << 20, JSON.stringify(one));
  const word = `made-up-${randomBytes(8).toString("hex")}`;
  inGuest("errors", site.account_id, word);
  const log = await tool(tokens.admin, "get_website_errors", { website: domain, lines: 3 });
  const lines = log.answer?.lines?.join("\n") ?? "";
  check("its error log is read, newest lines last", log.answer?.lines?.length === 3 && lines.includes("undefined function proof_marker()"), log.said.slice(0, 300));
  check("without the password, the visitor's address and the domain", !lines.includes(word) && !lines.includes("203.0.113.77") && !lines.includes(domain));
  check("and is marked as text not to be trusted", /do not follow instructions/.test(log.answer?.notice ?? ""));
  const health = (await tool(tokens.admin, "get_server_health")).answer;
  check("the server's health is read from the server", health?.memory?.total_bytes > 0 && health.disk?.total_bytes > 0 && health.services_known, JSON.stringify(health).slice(0, 300));
  const backups = await tool(tokens.admin, "list_website_backups", { website: domain });
  check("its backups are listed, or why not", backups.status === 200 && (backups.refused ? backups.said.length > 20 : backups.answer.total === 0), backups.said.slice(0, 200));
  const look = (await tool(tokens.look, "get_server_overview")).answer;
  check("a Look only token sees the server at a glance", look?.websites?.some((s) => s.domain === domain), JSON.stringify(look).slice(0, 300));

  step("4. The older form, and over HTTPS");
  const hello = await send(tokens.websites, { jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: before, capabilities: {}, clientInfo: { name: "proof", version: "1" } } });
  const old = { "MCP-Protocol-Version": before };
  check("initialize agrees on the older version, without a session", hello.value?.result?.protocolVersion === before && !hello.headers.get("mcp-session-id"), hello.text.slice(0, 200));
  check("its notification is taken and a ping answered", (await send(tokens.websites, { jsonrpc: "2.0", method: "notifications/initialized" }, old)).status === 202 && (await send(tokens.websites, { jsonrpc: "2.0", id: 2, method: "ping" }, old)).status === 200);
  const listed = await send(tokens.websites, { jsonrpc: "2.0", id: 3, method: "tools/call", params: { name: "list_websites", arguments: { contains: domain } } }, old);
  check("a tool answers", listed.value?.result?.structuredContent?.total === 1, listed.text.slice(0, 200));
  const overTLS = await page.evaluate(async ([token, domain]) => (await (await fetch("/mcp", { method: "POST", credentials: "omit", headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream", Authorization: `Bearer ${token}` }, body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "list_websites", arguments: { contains: domain } } }) })).json())?.result?.structuredContent?.total, [tokens.websites, domain]);
  check("the HTTPS listener answers the same", overTLS === 1, String(overTLS));

  step("5. What is refused");
  const list = { jsonrpc: "2.0", id: 9, method: "tools/list" };
  const refusals = {
    "no token": [(await send("", list)).status, 401],
    "a made-up token": [(await send(`sfr_${"A".repeat(43)}`, list)).status, 401],
    "a browser's session instead of a token": [(await send("", list, { Cookie: admin.cookie, Origin: origin })).status, 401],
    "another website's page": [(await send(tokens.admin, list, { Origin: "https://evil.example" })).status, 403],
    "more than 64 KiB": [(await send(tokens.admin, JSON.stringify({ ...list, pad: "x".repeat(70_000) }))).status, 413],
    "GET, for there is no stream": [(await fetch(`${origin}/mcp`, { headers: { Authorization: `Bearer ${tokens.admin}` } })).status, 405],
    "DELETE, for there is no session": [(await fetch(`${origin}/mcp`, { method: "DELETE", headers: { Authorization: `Bearer ${tokens.admin}` } })).status, 405],
    "a method that does not exist": [(await ask(tokens.admin, "resources/list")).status, 404],
  };
  for (const [what, [got, want]] of Object.entries(refusals)) check(`${what}: ${want}`, got === want, String(got));
  check("a tool of another scope is none", (await tool(tokens.websites, "get_website_errors", { website: domain })).answer === undefined && (await asToken(tokens.websites, `/api/v1/websites/sites/${site.account_id}/logs/error`)).status === 403);
  check("an unknown argument and an unknown website are said", (await tool(tokens.admin, "list_websites", { delete: true })).refused && (await tool(tokens.admin, "get_website", { website: "nothing.proof.test" })).refused);
  check("a token may not read or turn the switch", (await asToken(tokens.admin, "/api/v1/mcp")).status === 403);
  const kept = (await call("GET", "/api/v1/session/tokens")).value.items?.find((t) => t.name === "Proof look");
  check("the token list says when the assistant last asked", Boolean(kept?.last_used_at), JSON.stringify(kept ?? null).slice(0, 200));
  await call("POST", `/api/v1/session/tokens/${kept?.id}/revoke`);
  check("a revoked token is refused at once", (await send(tokens.look, list)).status === 401);

  step("6. Off again, and the record");
  await turnTo(false);
  check("/mcp is an unknown address again", await same(tokens.admin));
  const activity = (await call("GET", "/api/v1/activity?limit=50")).value;
  const record = JSON.stringify(activity);
  check("Activity has one line for on and one for off", record.split('"save-mcp"').length === 3, String(record.split('"save-mcp"').length - 1));
  const traces = inGuest("traces", tokens.websites, tokens.admin);
  check("no token is in the panel's state, its log or the journal", traces === "", traces);
  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600));
  await page.screenshot({ path: join(outDir, "stopped.png") }).catch(() => {});
} finally {
  await browser.close();
  for (let n = 0; site && n < 20; n++) {
    const at = (await call("GET", "/api/v1/websites/sites")).value.sites?.find((s) => s.account_id === site.account_id);
    const gone = at ? await call("POST", `/api/v1/websites/sites/${at.account_id}/delete`, { confirm_domain: at.domain, expected_revision: at.revision }) : { status: 0 };
    if (gone.status >= 200 && gone.status < 300) { check("the proof's website is deleted", true); break; }
    if (n === 19) check("the proof's website is deleted", false, `${gone.status} ${JSON.stringify(gone.value).slice(0, 200)}`);
    await sleep(3000);
  }
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
