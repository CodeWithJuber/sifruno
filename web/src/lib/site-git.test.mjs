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
const yourHostURL = moduleURL(read("./your-host.ts"));
const i18nURL = moduleURL(read("./i18n.ts"));
const previewsURL = moduleURL(read("./git-previews.ts").replace('"@/lib/format"', JSON.stringify(formatURL)).replace('"@/lib/i18n"', JSON.stringify(i18nURL)));
const gp = await import(previewsURL);
const g = await import(moduleURL(read("./site-git.ts").replace('"./git-previews"', JSON.stringify(previewsURL)).replace('"@/lib/i18n"', JSON.stringify(i18nURL)).replace('"./format"', JSON.stringify(formatURL)).replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL)).replace('"./your-host"', JSON.stringify(yourHostURL))));
const routes = JSON.parse(read("./customer-routes.json"));

const id = "a".repeat(32);
const question = "c".repeat(64);
const manual = { available: true, on: false, minutes: 5, checked: "" };
const automatic = (change = {}) => ({ available: true, on: true, minutes: 5, checked: "2026-12-26T12:00:00Z", ...change });
const noPreviews = { available: true, unavailable: "", on: false, minutes: 5, days: 14, most: 3, daily: 10, private: false, user: "", password: "", checked: "", list: [], waiting: [], until: "", ended: [], unknown: [] };
const key = `ssh-ed25519 ${"A".repeat(68)} example.com`;
const source = (change = {}) => ({ url: "git@github.com:owner/site.git", branch: "main", folder: "", into: "public_html", ...change });
const last = (change = {}) => ({ commit: "abcdef0123456789abcdef0123456789abcdef01", subject: "First", author: "A Person", committed: "2026-12-26T10:00:00Z", deployed: "2026-12-26T10:01:00Z", files: 2, source: source(), ...change });
const git = (change = {}) => ({ connected: true, source: source(), public_key: key, host_key: "", automatic: manual, previews: noPreviews, last: last(), ...change });
const run = (change = {}) => ({ placed: true, added: 0, changed: 0, removed: 0, restored: 0, taken: 0, taken_names: [], edited: 0, edited_names: [], submodules: 0, lfs: false, question: "", ...change });
const stopped = (change = {}) => run({ placed: false, taken: 1, taken_names: ["a"], question, ...change });
const off = { connected: false, source: { url: "", branch: "", folder: "", into: "" }, public_key: "", host_key: "", automatic: manual, previews: noPreviews };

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
  for (const bad of [null, [], {}, git({ public_key: "" }), git({ source: source({ url: "x" }) }), git({ last: last({ commit: "abc" }) }), git({ last: last({ files: -1 }) }), git({ last: last({ deployed: "soon" }) }), git({ last: null }), git({ automatic: undefined }), { ...off, automatic: automatic() }]) {
    assert.equal(g.parseSiteGit(bad), undefined, JSON.stringify(bad));
  }
  assert.ok(g.parseGitDeployed({ git: git(), run: run() }));
  assert.ok(g.parseGitDeployed({ git: git({ last: undefined }), run: stopped() }));
  assert.equal(g.parseGitDeployed({ git: git(), run: { ...run(), question: undefined } }).run.question, "", "the server leaves an empty question out");
  for (const bad of [{ git: off, run: run() }, { git: git({ last: undefined }), run: run() }, { git: git(), run: run({ placed: false }) }, { git: git(), run: stopped({ question: "" }) }, { git: git(), run: stopped({ question: "yes" }) }, { git: git(), run: run({ question }) }, { git: git(), run: run({ restored: -1 }) }, { git: git(), run: stopped({ taken: 2 }) }, { git: git(), run: run({ added: 1.5 }) }, { git: git() }]) {
    assert.equal(g.parseGitDeployed(bad), undefined, JSON.stringify(bad));
  }
});

test("the line after a deploy says what changed", () => {
  const line = (change, of = {}) => g.deploySummary({ git: git(of), run: run(change) });
  assert.equal(line({ added: 3, changed: 2, removed: 1 }), "Deployed commit abcdef0 to public_html: 3 files added, 2 changed and 1 removed.");
  assert.equal(line({ added: 1 }), "Deployed commit abcdef0 to public_html: 1 file added.");
  assert.equal(line({ restored: 1 }), "Deployed commit abcdef0 to public_html: 1 missing file put back.");
  assert.equal(line({ changed: 1, restored: 2 }), "Deployed commit abcdef0 to public_html: 1 changed and 2 missing files put back.");
  assert.equal(line({}), "Nothing to change: public_html already has commit abcdef0.");
  assert.equal(line({ added: 2, taken: 1, taken_names: ["a"], edited: 2, edited_names: ["b", "c"] }), "Deployed commit abcdef0 to public_html: 2 files added. It replaced 1 file that did not come from Git and replaced or removed 2 files that were changed on the website.");
  assert.equal(line({ edited: 1, edited_names: ["b"] }), "Deployed commit abcdef0 to public_html. It replaced or removed 1 file that was changed on the website.");
});

test("what a deploy leaves out is said", () => {
  assert.equal(g.deployLeftOut(run()), undefined);
  assert.match(g.deployLeftOut(run({ submodules: 1 })), /^1 submodule \(another repository inside this one\) was left out/);
  // A customer whose plan has no SFTP and no file manager is not sent there.
  assert.doesNotMatch(g.deployLeftOut(run({ submodules: 1 }), false), /SFTP|file manager/);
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

test("a changed file that left the repository is said to be removed", () => {
  assert.doesNotMatch(g.replacingMeans(stopped()), /removed/);
  assert.match(g.replacingMeans(stopped({ taken: 0, taken_names: [], edited: 1, edited_names: ["a"] })), /A changed file that the repository no longer has is removed\./);
});

test("automatic deploys: what the server says, and the words", () => {
  const since = "2026-12-26T11:00:00Z";
  const waiting = { commit: "b".repeat(40), taken: 1, edited: 0, since };
  const problem = { detail: "The Git host did not answer.", technical: "", since };
  const parse = (change) => g.parseSiteGit(git({ automatic: change }))?.automatic;
  assert.deepEqual(parse(automatic()), automatic());
  assert.deepEqual(parse(automatic({ waiting })), automatic({ waiting }));
  assert.deepEqual(parse(automatic({ problem })), automatic({ problem }));
  assert.deepEqual(parse({ available: false, on: false, minutes: 0, checked: "" }), { available: false, on: false, minutes: 0, checked: "" });
  for (const bad of [null, {}, automatic({ on: "yes" }), automatic({ checked: "soon" }), automatic({ minutes: -5 }), automatic({ waiting: { ...waiting, taken: 0 } }), automatic({ waiting: { ...waiting, commit: "b" } }), automatic({ waiting: null }), automatic({ problem: { ...problem, detail: "" } }), automatic({ problem: { ...problem, since: "" } })]) {
    assert.equal(parse(bad), undefined, JSON.stringify(bad));
  }
  assert.match(g.automaticHint(manual), /^The panel looks at the branch every 5 minutes and deploys a new commit by itself\. It never replaces a file that did not come from Git/);
  assert.equal(g.automaticHint(automatic({ checked: "" })), "No look at the branch has finished yet. The panel looks every 5 minutes, and less often after a look that took long or failed.");
  assert.match(g.automaticHint(automatic({ checked: new Date(Date.now() - 120_000).toISOString() })), /^Last looked at the branch 2 minutes ago\. The panel looks every 5 minutes, and less often/);
  assert.match(g.automaticHint(automatic({ checked: "" }), true), /^This website is suspended, so nothing is deployed\./);
  assert.match(g.automaticHint(manual, true), /^The panel looks at the branch every 5 minutes/);
  assert.match(g.automaticUnavailable(false), /needs Deploy now\. The panel could not read its list/);
  assert.match(g.automaticUnavailable(true, "Example Hosting"), /needs Deploy now\. Ask Example Hosting \(your host\) to look at it\.$/);
  assert.equal(g.automaticWaits(waiting), "Commit bbbbbbb was not deployed: 1 file is already there and did not come from Git. Press Deploy now to see them and choose.");
  assert.equal(g.automaticWaits({ ...waiting, taken: 2, edited: 1 }), "Commit bbbbbbb was not deployed: 2 files are already there and did not come from Git, and 1 file was changed on the website. Press Deploy now to see them and choose.");
});

const pull = (number, change = {}) => ({ number, branch: `topic-${number}`, state: "ready", url: `https://pr${number}-abcdef.203-0-113-9.sslip.io/`, secure: true, commit: "b".repeat(40), live: "b".repeat(40), subject: "New menu", updated: "2026-12-26T11:00:00Z", submodules: 0, lfs: false, links: 0, ...change });
const previews = (change = {}) => ({ ...noPreviews, on: true, user: "preview", password: "abcdefghjkmnpqrstuvw", checked: "2026-12-26T12:00:00Z", list: [pull(2), pull(1)], waiting: [], ...change });

test("previews: what the server says, and nothing else", () => {
  const parse = (v) => g.parseSiteGit(git({ previews: v }))?.previews;
  const problem = { detail: "The Git host did not answer.", technical: "", since: "2026-12-26T11:00:00Z" };
  for (const good of [previews(), previews({ problem }), previews({ waiting: [{ number: 9, branch: "late" }], until: "2026-12-27T12:00:00Z" }), previews({ private: true, ended: [{ number: 4, branch: "old", why: "age" }, { number: 3, branch: "b", why: "hand" }], unknown: ["pr1-abcdef.203-0-113-9.sslip.io"] }), previews({ list: [pull(1, { state: "failed", live: "", updated: "", subject: "", secure: false, url: "http://pr1-abcdef.203-0-113-9.sslip.io/", problem })] })]) assert.deepEqual(parse(good), good);
  // What the server leaves out when it is empty.
  const { unavailable: _, user: _u, password: _p, checked: _c, until: _t, ...short } = noPreviews;
  assert.deepEqual(parse(short), noPreviews);
  const row = (change) => previews({ list: [pull(1, change)] });
  for (const bad of [undefined, null, {}, previews({ password: "" }), previews({ list: null }), previews({ daily: "10" }), previews({ private: undefined }), previews({ until: "soon" }), previews({ ended: [{ number: 4, branch: "old", why: "odd" }] }), previews({ unknown: [""] }), previews({ checked: "soon" }), previews({ waiting: [{ number: 0, branch: "x" }] }), row({ state: "odd" }), row({ commit: "b" }), row({ live: undefined }), row({ links: -1 }), row({ problem: {} }),
    row({ url: "javascript:alert(1)" }), row({ url: "https://example.com/x" }), row({ url: "http://pr1.example.com/" }), row({ url: "https://user:pass@example.com/" })]) {
    assert.equal(parse(bad), undefined, JSON.stringify(bad));
  }
});

test("previews: the words for each state", () => {
  const problem = { detail: "x", technical: "git: no", since: "2026-12-26T11:00:00Z" };
  const label = (change) => gp.previewStateWords(pull(1, change));
  assert.deepEqual(label(), { tone: "success", label: "Ready" });
  assert.deepEqual(label({ state: "failed" }), { tone: "warning", label: "Not up to date" });
  assert.deepEqual(label({ state: "failed", live: "" }), { tone: "danger", label: "Not made" });
  for (const state of ["making", "updating", "removing"]) assert.equal(gp.previewsMoving(previews({ list: [pull(1, { state })] })), true, state);
  assert.equal(gp.previewsMoving(previews()), false);
  assert.equal(gp.previewsMoving(previews({ checked: "", list: [] })), true, "the first look");
  assert.equal(gp.previewsMoving(previews({ checked: "", list: [], problem })), false, "a first look that failed");
  assert.match(gp.previewsHint(previews({ checked: "", problem })), /^A preview goes/);
  assert.match(gp.previewsHint(noPreviews), /\(forks\) never do\.$/);
  assert.match(gp.previewsHint(previews()), /every 5 minutes\. A preview goes when its branch is deleted, or after 14 days without a new commit\. Turning this off removes them all\.$/);
  assert.doesNotMatch(gp.previewsHint(previews(), false, false), /Turning this off/, "a customer has no switch");
  assert.match(gp.previewsHint(previews(), true), /^This website is suspended/);
  assert.equal(gp.previewLeftOut(pull(1)), "");
  assert.equal(gp.previewLeftOut(pull(1, { submodules: 1, lfs: true, links: 2 })), "1 submodule is not in it. Large files in Git LFS are not in it. 2 links of the repository are not in it.");
  assert.match(gp.previewsWaiting(previews({ waiting: [{ number: 9, branch: "late" }] })), /^Waiting for room: #9 \(late\)\. A website has at most 3 previews/);
  const day = gp.previewsWaiting(previews({ waiting: [{ number: 9, branch: "late" }], until: "2026-12-27T12:00:00Z" }));
  assert.match(day, /^Waiting: #9 \(late\)\. A website gets at most 10 new previews in 24 hours\. The next one can be made from .*2026/);
  assert.doesNotMatch(day, /branch to make room/);
  assert.deepEqual(gp.previewsEnded(previews()), []);
  assert.deepEqual(gp.previewsEnded(previews({ ended: [{ number: 9, branch: "c", why: "age" }, { number: 4, branch: "old", why: "age" }, { number: 3, branch: "b", why: "hand" }] })), [
    "Removed after 14 days without a new commit: #9 (c), #4 (old). The next commit on a branch brings its preview back.",
    "Somebody deleted the hosting account of the preview: #3 (b). The next commit on a branch brings its preview back.",
  ]);
  assert.equal(gp.previewProblem(pull(4, { problem, state: "removing" }), "Why.").what, "The preview of pull request 4 could not be removed");
  assert.equal(gp.previewsUnknown(previews()), undefined);
  const lost = gp.previewsUnknown(previews({ unknown: ["pr1-abcdef.203-0-113-9.sslip.io"] }));
  assert.match(lost.why, /pr1-abcdef\.203-0-113-9\.sslip\.io/);
  assert.match(lost.next, /Hosting accounts/);
  assert.equal(gp.previewProblem(pull(4, { problem }), "Why.").what, "The preview of pull request 4 could not be updated");
  assert.equal(gp.previewProblem(pull(4, { problem, live: "" }), "Why.").what, "The preview of pull request 4 could not be made");
  assert.match(gp.previewProblem(pull(4, { problem }), "Why.").technical, /^Since .*\ngit: no$/s);
});

test("only an admin has the switch for previews", async () => {
  assert.equal(routes[g.gitRoute("previews")], "adminOnly");
  const on = await withFetch([session, { body: git({ previews: previews() }) }], () => g.setGitPreviews(id, true));
  assert.deepEqual(on.sent[1], { url: `/api/v1/websites/sites/${id}/git/previews`, method: "POST", body: { on: true }, csrf: "token" });
  const not = await withFetch([session, { body: git() }], () => g.setGitPreviews(id, true));
  assert.match(not.value.error.technical, /did not match the Git contract/);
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
  for (const action of ["connect", "deploy", "automatic", "disconnect"]) assert.ok(list.includes(JSON.stringify(g.gitRoute(action))), action);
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
  const { value, sent } = await withFetch([session, { body: { git: git(), run: run({ added: 1 }) } }], () => g.deployGit(id, ""));
  assert.equal(value.ok.run.added, 1);
  assert.deepEqual(sent[1], { url: `/api/v1/websites/sites/${id}/git/deploy`, method: "POST", body: { replace: "" }, csrf: "token" });
  const connect = await withFetch([session, { body: git({ last: undefined }) }], () => g.connectGit(id, source()));
  assert.deepEqual(connect.sent[1].body, source());
  const disconnect = await withFetch([session, { body: off }], () => g.disconnectGit(id));
  assert.deepEqual(disconnect.sent[1].body, {});
  assert.equal(disconnect.value.ok.connected, false);
  const on = await withFetch([session, { body: git({ automatic: automatic() }) }], () => g.setGitAutomatic(id, true));
  assert.deepEqual(on.sent[1], { url: `/api/v1/websites/sites/${id}/git/automatic`, method: "POST", body: { on: true }, csrf: "token" });
  assert.equal(on.value.ok.automatic.on, true);
  const not = await withFetch([session, { body: git() }], () => g.setGitAutomatic(id, true));
  assert.match(not.value.error.technical, /did not match the Git contract/);
});

test("an answered question can come back as a new one", async () => {
  const again = await withFetch([session, { body: { git: git(), run: stopped({ question: "d".repeat(64) }) } }], () => g.deployGit(id, question));
  assert.deepEqual(again.sent[1].body, { replace: question });
  assert.equal(again.value.ok.run.question, "d".repeat(64));
});

test("the server's words are shown, and what Git said goes under Technical details", async () => {
  const { value } = await withFetch([session, { status: 422, body: { detail: "The Git host did not accept this website's key.", errors: [{ message: "account service: refused" }, { message: "git: Permission denied (publickey)." }] } }], () => g.deployGit(id, ""));
  assert.equal(value.error.message, "The deploy did not finish.");
  assert.equal(value.error.why, "The Git host did not accept this website's key.");
  assert.equal(value.error.next, "");
  assert.match(value.error.technical, /HTTP 422\naccount service: refused\ngit: Permission denied/);
});

test("a deploy without an answer may still be running, and the page says so", async () => {
  const { value } = await withFetch([session], () => g.deployGit(id, ""));
  assert.equal(value.error.status, 0);
  assert.equal(value.error.message, "The panel could not confirm the change.");
  assert.match(value.error.next, /^The deploy may still be running/);
  const odd = await withFetch([session, { body: { git: git(), run: stopped({ question: "" }) } }], () => g.deployGit(id, ""));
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
