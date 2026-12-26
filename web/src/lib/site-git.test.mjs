// Deploy from Git's pure pieces: the form's rules against the server's, the
// answers it reads, and every sentence. No server, no state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const formatURL = moduleURL(read("./format.ts"));
const sitesURL = moduleURL('export const validSession = (v) => typeof v === "object" && v !== null && typeof v.csrf_token === "string";');
const websitesURL = moduleURL('export const validAccountId = (v) => /^[a-f0-9]{32}$/.test(v);');
const g = await import(moduleURL(read("./site-git.ts").replace('"./format"', JSON.stringify(formatURL)).replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));
const routes = JSON.parse(read("./customer-routes.json"));

const id = "a".repeat(32);
const key = `ssh-ed25519 ${"A".repeat(68)} example.com`;
const source = (change = {}) => ({ url: "git@github.com:owner/site.git", branch: "main", folder: "", into: "public_html", ...change });
const last = (change = {}) => ({ commit: "abcdef0123456789abcdef0123456789abcdef01", subject: "First", author: "A Person", committed: "2026-12-26T10:00:00Z", deployed: "2026-12-26T10:01:00Z", files: 2, source: source(), ...change });
const git = (change = {}) => ({ connected: true, source: source(), public_key: key, host_key: "", last: last(), ...change });
const run = (change = {}) => ({ placed: true, added: 0, changed: 0, removed: 0, taken: 0, taken_names: [], edited: 0, edited_names: [], submodules: 0, lfs: false, ...change });
const off = { connected: false, source: { url: "", branch: "", folder: "", into: "" }, public_key: "", host_key: "" };

// The tables of internal/sitefiles/git_test.go, read from there: the form
// must accept what the server accepts, and refuse what it refuses.
const goTable = (name) => {
  const body = new RegExp(`func ${name}\\([\\s\\S]*?\\n}\\n`).exec(read("../../../internal/sitefiles/git_test.go"))?.[0];
  assert.ok(body, name);
  return body;
};

test("the address rules are the server's", () => {
  const body = goTable("TestGitAddress");
  const [accepted, refused] = body.split("range []string{");
  const good = [...accepted.matchAll(/^\t\t"([^"]+)":\s+"(https|ssh) (\S+) /gm)];
  assert.ok(good.length >= 10, `${good.length} good addresses`);
  for (const [, url, transport, host] of good) assert.deepEqual(g.gitAddress(url), { transport, host }, url);
  const bad = [...refused.split("\n\t} {")[0].matchAll(/"(?:[^"\\]|\\.)*"/g)].map((m) => JSON.parse(m[0]));
  assert.ok(bad.length >= 30, `${bad.length} bad addresses`);
  for (const url of [...bad, `https://github.com/${"a".repeat(500)}`]) assert.equal(g.gitAddress(url), undefined, url);
});

test("each field says what is wrong with it", () => {
  assert.equal(g.gitSourceProblems(source()).any, false);
  assert.equal(g.gitSourceProblems(source({ folder: "web/site", into: "public_html/shop", branch: "feature/تجربة" })).any, false);
  const url = (v) => g.gitSourceProblems(source({ url: v })).url;
  assert.match(url(""), /^Give the repository's address/);
  for (const v of ["https://user:token@github.com/a/b", "https://token@github.com/a/b", "ssh://git:secret@host/a"]) assert.match(url(v), /Leave the user name, password or token out/, v);
  assert.doesNotMatch(url("https://user:token@github.com/a/b"), /token@/, "a token typed here is not repeated");
  assert.match(url("http://github.com/a/b"), /Use the repository's https/);
  assert.match(url("github.com/a/b"), /Use the address your Git host shows/);
  for (const v of ["", "-x", "a..b", "a b", "a.lock", "/a", "a/", "@", "a@{1}", "a~1", ".a", "x".repeat(201)]) assert.ok(g.gitSourceProblems(source({ branch: v })).branch, `branch ${v}`);
  for (const v of ["../x", "a//b", ".git", "a/.GIT/b", "/a"]) assert.ok(g.gitSourceProblems(source({ folder: v })).folder, `folder ${v}`);
  for (const v of ["", "..", "/public_html", ".lsns", ".lsns/x", ".sifruno-git", ".sifruno-git/a"]) assert.ok(g.gitSourceProblems(source({ into: v })).into, `into ${v}`);
});

test("what is typed is cleaned before it is sent", () => {
  assert.deepEqual(g.cleanSource({ url: " https://github.com/a/b ", branch: " main", folder: "/public/", into: "/public_html/" }), { url: "https://github.com/a/b", branch: "main", folder: "public", into: "public_html" });
  assert.equal(g.sameSource(source(), source()), true);
  assert.equal(g.sameSource(source(), source({ into: "x" })), false);
});

test("an answer outside the contract is refused", () => {
  assert.deepEqual(g.parseSiteGit(off), off);
  assert.deepEqual(g.parseSiteGit(git()), git());
  for (const bad of [null, [], {}, git({ public_key: "" }), git({ source: source({ url: "x" }) }), git({ last: last({ commit: "abc" }) }), git({ last: last({ files: -1 }) }), git({ last: last({ deployed: "soon" }) }), git({ last: null })]) {
    assert.equal(g.parseSiteGit(bad), undefined, JSON.stringify(bad));
  }
  assert.ok(g.parseGitDeployed({ git: git(), run: run() }));
  assert.ok(g.parseGitDeployed({ git: git({ last: undefined }), run: run({ placed: false, taken: 1, taken_names: ["a"] }) }));
  for (const bad of [{ git: off, run: run() }, { git: git({ last: undefined }), run: run() }, { git: git(), run: run({ placed: false }) }, { git: git(), run: run({ placed: false, taken: 2, taken_names: ["a"] }) }, { git: git(), run: run({ added: 1.5 }) }, { git: git() }]) {
    assert.equal(g.parseGitDeployed(bad), undefined, JSON.stringify(bad));
  }
});

test("the line after a deploy says what changed", () => {
  const line = (change, of = {}) => g.deploySummary({ git: git(of), run: run(change) });
  assert.equal(line({ added: 3, changed: 2, removed: 1 }), "Deployed commit abcdef0 to public_html: 3 files added, 2 changed and 1 removed.");
  assert.equal(line({ added: 1 }), "Deployed commit abcdef0 to public_html: 1 file added.");
  assert.equal(line({}), "Nothing to change: public_html already has commit abcdef0.");
  assert.equal(line({ added: 2, taken: 1, taken_names: ["a"], edited: 2, edited_names: ["b", "c"] }), "Deployed commit abcdef0 to public_html: 2 files added. It replaced 1 file that did not come from Git and replaced or removed 2 files that were changed on the website.");
  assert.equal(line({ edited: 1, edited_names: ["b"] }), "Deployed commit abcdef0 to public_html. It replaced or removed 1 file that was changed on the website.");
});

test("what a deploy leaves out is said", () => {
  assert.equal(g.deployLeftOut(run()), undefined);
  assert.match(g.deployLeftOut(run({ submodules: 1 })), /^1 submodule \(another repository inside this one\) was left out/);
  assert.match(g.deployLeftOut(run({ submodules: 2 })), /^2 submodules \(other repositories inside this one\) were left out/);
  assert.match(g.deployLeftOut(run({ lfs: true })), /^The repository keeps large files in Git LFS, which is not fetched/);
});

test("the files in the way are named, with how many more", () => {
  const names = Array.from({ length: 10 }, (_, i) => `f${i}`);
  assert.deepEqual(g.inTheWay(run({ placed: false, taken: 12, taken_names: names, edited: 1, edited_names: ["x"] })), [
    { text: "12 files are already there and did not come from Git:", names, more: 2 },
    { text: "1 file came from Git and was changed on the website since:", names: ["x"], more: 0 },
  ]);
});

test("the key's way there is the Git host's own", () => {
  assert.equal(g.needsKey(source()), true);
  assert.equal(g.needsKey(source({ url: "https://github.com/a/b" })), false);
  assert.match(g.keySteps(source()), /^On GitHub/);
  assert.match(g.keySteps(source({ url: "ssh://git@gitlab.com/a/b.git" })), /^On GitLab/);
  assert.match(g.keySteps(source({ url: "git@bitbucket.org:a/b.git" })), /^On Bitbucket/);
  assert.match(g.keySteps(source({ url: "git@git.example.com:a/b.git" })), /^On your Git host/);
});

test("the routes are ones a customer's own website has", () => {
  const list = JSON.stringify(routes);
  for (const action of ["connect", "deploy", "disconnect"]) assert.ok(list.includes(JSON.stringify(g.gitRoute(action))), action);
});

// ---- The requests -------------------------------------------------------------------------

async function withFetch(answers, work) {
  const sent = [];
  const real = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    sent.push({ url, method: options.method, body: options.body && JSON.parse(options.body), csrf: options.headers["X-CSRF-Token"] });
    const next = answers.shift();
    if (next === undefined) throw new TypeError("network");
    return new Response(JSON.stringify(next.body), { status: next.status ?? 200, headers: { "Content-Type": "application/json" } });
  };
  try { return { value: await work().then((v) => ({ ok: v }), (error) => ({ error })), sent }; } finally { globalThis.fetch = real; }
}
const session = { body: { authenticated: true, csrf_token: "token" } };

test("a change sends the session's token and only its own fields", async () => {
  const { value, sent } = await withFetch([session, { body: { git: git(), run: run({ added: 1 }) } }], () => g.deployGit(id, false));
  assert.equal(value.ok.run.added, 1);
  assert.deepEqual(sent[1], { url: `/api/v1/websites/sites/${id}/git/deploy`, method: "POST", body: { overwrite: false }, csrf: "token" });
  const connect = await withFetch([session, { body: git({ last: undefined }) }], () => g.connectGit(id, source()));
  assert.deepEqual(connect.sent[1].body, source());
  const disconnect = await withFetch([session, { body: off }], () => g.disconnectGit(id));
  assert.deepEqual(disconnect.sent[1].body, {});
  assert.equal(disconnect.value.ok.connected, false);
});

test("the server's words are shown, and what Git said goes under Technical details", async () => {
  const { value } = await withFetch([session, { status: 422, body: { detail: "The Git host did not accept this website's key.", errors: [{ message: "account service: refused" }, { message: "git: Permission denied (publickey)." }] } }], () => g.deployGit(id, false));
  assert.equal(value.error.message, "The deploy did not finish.");
  assert.equal(value.error.why, "The Git host did not accept this website's key.");
  assert.equal(value.error.next, "");
  assert.match(value.error.technical, /HTTP 422\naccount service: refused\ngit: Permission denied/);
});

test("a deploy without an answer may still be running, and the page says so", async () => {
  const { value } = await withFetch([session], () => g.deployGit(id, false));
  assert.equal(value.error.status, 0);
  assert.equal(value.error.message, "The panel could not confirm the change.");
  assert.match(value.error.next, /^The deploy may still be running/);
  // Told to replace, the server cannot answer that files are in the way.
  const odd = await withFetch([session, { body: { git: git(), run: run({ placed: false, taken: 1, taken_names: ["a"] }) } }], () => g.deployGit(id, true));
  assert.match(odd.value.error.technical, /did not match the Git contract/);
});

test("nothing is sent without a session or a website", async () => {
  const out = await withFetch([{ body: { authenticated: false, csrf_token: "" } }], () => g.disconnectGit(id));
  assert.equal(out.value.error.status, 401);
  assert.equal(out.sent.length, 1);
  const nowhere = await withFetch([], () => g.getSiteGit("x"));
  assert.equal(nowhere.value.error.status, 404);
  assert.equal(nowhere.sent.length, 0);
});
