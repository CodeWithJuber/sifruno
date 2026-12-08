import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { spawnSync } from "node:child_process";
import worker, { handle, readConfig, errorScript, SCRIPT_PATH } from "../deploy/cloudflare/get-hostlelo/worker.mjs";

// The Worker that serves get.sh at get.hostlelo.com (deploy/cloudflare/get-hostlelo),
// run against a stand-in for GitHub: no network, no Cloudflare account.
const script = await readFile(new URL("install/get.sh", import.meta.url));
const scriptSha = createHash("sha256").update(script).digest("hex");
const commit = "0123456789abcdef0123456789abcdef01234567";
const env = { GITHUB_REPO: "CodeWithJuber/sifruno", GET_SH_REF: "v0.1.0", GET_SH_SHA256: "", DOCS_URL: "https://github.com/CodeWithJuber/sifruno/blob/main/docs/installation.md" };

function github(answer) {
  const calls = [];
  const fetchImpl = async (url, init) => { calls.push({ url, init }); return typeof answer === "function" ? answer(url) : answer.clone(); };
  return { calls, fetchImpl };
}
const ok = () => new Response(script, { status: 200, headers: { "content-type": "text/plain; charset=utf-8" } });
const get = (path, method = "GET") => new Request("https://get.hostlelo.com" + path, { method });
const runs = (body) => spawnSync("sh", ["-s"], { input: body, encoding: "utf8" });

test("serves get.sh from the pinned tag as plain text, with its ref and SHA-256", async () => {
  for (const path of ["/", "/get.sh"]) {
    const { calls, fetchImpl } = github(ok());
    const res = await handle(get(path), env, fetchImpl);
    assert.equal(res.status, 200);
    assert.deepEqual(Buffer.from(await res.arrayBuffer()), script);
    assert.equal(res.headers.get("content-type"), "text/plain; charset=utf-8");
    assert.equal(res.headers.get("x-content-type-options"), "nosniff");
    assert.equal(res.headers.get("cache-control"), "public, max-age=300");
    assert.equal(res.headers.get("x-sifruno-get-ref"), "v0.1.0");
    assert.equal(res.headers.get("x-sifruno-get-sha256"), scriptSha);
    assert.equal(calls.length, 1);
    assert.equal(calls[0].url, `https://raw.githubusercontent.com/CodeWithJuber/sifruno/v0.1.0/${SCRIPT_PATH}`);
    assert.deepEqual(calls[0].init.cf, { cacheEverything: true, cacheTtl: 300 });
  }
});

test("a full commit pin and a matching GET_SH_SHA256 serve; a wrong SHA-256 serves the error script", async () => {
  let { calls, fetchImpl } = github(ok());
  let res = await handle(get("/"), { ...env, GET_SH_REF: commit, GET_SH_SHA256: scriptSha.toUpperCase() }, fetchImpl);
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("x-sifruno-get-sha256"), scriptSha);
  assert.equal(calls[0].url, `https://raw.githubusercontent.com/CodeWithJuber/sifruno/${commit}/${SCRIPT_PATH}`);
  ({ fetchImpl } = github(ok()));
  res = await handle(get("/"), { ...env, GET_SH_SHA256: "f".repeat(64) }, fetchImpl);
  const body = await res.text();
  assert.equal(res.headers.get("x-sifruno-get-error"), "unavailable");
  assert.match(body, /does not have the SHA-256 the Worker was set to serve/);
  assert(!body.includes("set -euo pipefail"), "the error script must not carry get.sh");
});

test("HEAD answers the headers without a body", async () => {
  const { fetchImpl } = github(ok());
  const res = await handle(get("/", "HEAD"), env, fetchImpl);
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("x-sifruno-get-sha256"), scriptSha);
  assert.equal((await res.arrayBuffer()).byteLength, 0);
});

test("other paths redirect to the guide, other methods get 405, neither asks GitHub", async () => {
  const { calls, fetchImpl } = github(ok());
  for (const path of ["/install.sh", "/docs", "/favicon.ico", "/get.sh/../etc"]) {
    const res = await handle(get(path), env, fetchImpl);
    assert.equal(res.status, 302, path);
    assert.equal(res.headers.get("location"), env.DOCS_URL);
  }
  for (const method of ["POST", "PUT", "DELETE"]) {
    const res = await handle(get("/", method), env, fetchImpl);
    assert.equal(res.status, 405);
    assert.equal(res.headers.get("allow"), "GET, HEAD");
  }
  assert.equal(calls.length, 0);
});

test("a branch, a missing ref or a bad setting serves nothing from GitHub", async () => {
  for (const change of [{ GET_SH_REF: "main" }, { GET_SH_REF: "" }, { GET_SH_REF: "v1" }, { GET_SH_REF: commit.slice(0, 12) },
    { GITHUB_REPO: "../evil" }, { GET_SH_SHA256: "abc" }]) {
    const { calls, fetchImpl } = github(ok());
    const res = await handle(get("/"), { ...env, ...change }, fetchImpl);
    assert.equal(res.headers.get("x-sifruno-get-error"), "unavailable", JSON.stringify(change));
    assert.equal(res.headers.get("cache-control"), "no-store");
    assert.equal(calls.length, 0, JSON.stringify(change));
  }
  assert.equal(readConfig({ ...env, DOCS_URL: "javascript:alert(1)" }).docs, env.DOCS_URL);
});

test("GitHub's 404, 5xx, a network error, an HTML page or an oversized file give the error script", async () => {
  const cases = [
    [new Response("Not Found", { status: 404 }), /no installer at v0\.1\.0.*no published release yet/],
    [new Response("oops", { status: 503 }), /GitHub answered HTTP 503/],
    [() => { throw new TypeError("network"); }, /did not answer/],
    [new Response("<!DOCTYPE html><p>moved</p>", { status: 200 }), /not the installer script/],
    [new Response("#!" + "x".repeat(256 * 1024), { status: 200 }), /not the installer script/],
    [new Response("", { status: 200 }), /not the installer script/],
  ];
  for (const [answer, reason] of cases) {
    const { fetchImpl } = github(answer);
    const res = await handle(get("/"), env, fetchImpl);
    assert.equal(res.status, 200);
    assert.equal(res.headers.get("cache-control"), "no-store");
    const body = await res.text();
    assert.match(body, reason);
    assert(body.startsWith("#!/bin/sh\n"));
  }
});

test("the error script says why on stderr, runs nothing else and exits 1", () => {
  const ran = runs(errorScript("GitHub answered HTTP 503 for the installer.", env.DOCS_URL));
  assert.equal(ran.status, 1);
  assert.equal(ran.stdout, "");
  assert.match(ran.stderr, /^get\.hostlelo\.com: Sifruno's installer is not available right now, so nothing was installed\.\n  Why: GitHub answered HTTP 503/);
  assert.match(ran.stderr, /What to do: .*docs\/installation\.md describes\.\n$/);
});

test("the default export hands requests to handle, and wrangler.toml's settings are ones it serves", async () => {
  assert.equal(typeof worker.fetch, "function");
  const toml = await readFile(new URL("../deploy/cloudflare/get-hostlelo/wrangler.toml", import.meta.url), "utf8");
  const vars = Object.fromEntries([...toml.split("[vars]")[1].matchAll(/^([A-Z0-9_]+) = "([^"]*)"$/gm)].map((m) => [m[1], m[2]]));
  const config = readConfig(vars);
  assert.equal(config.ok, true, config.reason);
  assert.equal(config.scriptURL, `https://raw.githubusercontent.com/CodeWithJuber/sifruno/${vars.GET_SH_REF}/${SCRIPT_PATH}`);
  assert.match(toml, /^main = "worker\.mjs"$/m);
  assert.match(toml, /^pattern = "get\.hostlelo\.com"\ncustom_domain = true$/m);
  assert.doesNotMatch(toml, /account_id|api_token|zone_id/);
});
