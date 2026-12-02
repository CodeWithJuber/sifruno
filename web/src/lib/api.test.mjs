// lib/api checks: a reading that fails is worded in the panel's words at its
// source (what happened, why, what to do), with the request and the
// browser's or server's own words kept for "Technical details".
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
// api.ts takes its hooks from react, which a data: module cannot load.
const source = readFileSync(new URL("./api.ts", import.meta.url), "utf8").replace(/^import \{([^}]+)\} from "react";$/m, (_, names) => `const {${names}} = {};`);
const api = await import(moduleURL(source));

const url = "/api/v1/server?range_seconds=60";

test("a dropped request says the panel could not reach the server, and what to do", () => {
  const p = api.readProblem(url, { kind: "network", detail: "TypeError: Failed to fetch" });
  assert.match(p.error, /^The panel could not reach the server\./);
  assert.match(p.error, /offline|stopped/);
  assert.match(p.error, /try again\.$/);
  assert.doesNotMatch(p.error, /Failed to fetch|TypeError|NetworkError/);
  assert.equal(p.technical, `GET ${url}: TypeError: Failed to fetch`);
});

test("no answer in time, an HTTP error and a wrong answer each say why in plain words", () => {
  const late = api.readProblem(url, { kind: "timeout" });
  assert.match(late.error, /did not answer within 10 seconds/);
  assert.equal(late.technical, `GET ${url}: no answer within 10 s`);

  const ended = api.readProblem(url, { kind: "status", status: 401 });
  assert.match(ended.error, /sign-in has ended/);
  assert.equal(ended.technical, `GET ${url}: HTTP 401`);

  const refused = api.readProblem(url, { kind: "status", status: 403 });
  assert.match(refused.error, /refused/);

  const broken = api.readProblem(url, { kind: "status", status: 503 });
  assert.match(broken.error, /HTTP 503/);
  assert.match(broken.error, /Try again/);
  assert.doesNotMatch(broken.error, /server service/);

  const wrong = api.readProblem(url, { kind: "contract" });
  assert.match(wrong.error, /not in the form the panel expects/);
  assert.equal(wrong.technical, `GET ${url}: the answer did not match the data contract`);
});

test("every failure is worded: no raw browser words and nothing empty", () => {
  for (const failure of [{ kind: "network", detail: "" }, { kind: "timeout" }, { kind: "status", status: 500 }, { kind: "contract" }]) {
    const p = api.readProblem(url, failure);
    assert.ok(p.error.length > 20 && p.error.endsWith("."), p.error);
    assert.ok(p.technical.startsWith(`GET ${url}: `), p.technical);
  }
  assert.equal(api.readProblem(url, { kind: "network", detail: "" }).technical, `GET ${url}: the request did not reach the server`);
});
