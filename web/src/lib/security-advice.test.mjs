// "How safe is this server" (security-advice.ts): a sentence for every
// finding of every check, held against the server's own list
// (internal/securityadvice/checks.go), where each button leads, the score,
// and the requests. Synthetic answers; no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const i18nURL = moduleURL(read("./i18n.ts"));
const sa = await import(moduleURL(read("./security-advice.ts").replace('"@/lib/i18n"', JSON.stringify(i18nURL))));
const i18n = await import(i18nURL);
const routes = JSON.parse(read("./customer-routes.json"));
const goChecks = read("../../../internal/securityadvice/checks.go");

const site = (n) => ({ account_id: String(n).repeat(32), domain: `site${n}.example.com` });
const check = (id, state, code, more = {}) => ({ id, state, code, count: 0, total: 0, websites: [], aside: null, ...more });
const answer = (checks, more = {}) => {
  const counted = checks.filter((c) => !c.aside);
  const of = (state) => counted.filter((c) => c.state === state).length;
  return { $schema: "http://127.0.0.1/SecurityAdvice.json", checked_at: "2027-01-01T10:00:00Z", good: of("good"), counted: of("good") + of("bad"), unknown: of("unknown"), checks, revision: 3, ...more };
};
const aside = { reason: "Only I can reach it.", at: "2027-01-01T09:00:00Z", by: "zubair" };

async function withFetch(status, body, work) {
  const old = globalThis.fetch, calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], body: init.body === undefined ? undefined : JSON.parse(init.body) });
    if (body instanceof Error) throw body;
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
  try { return { ...await work().then((ok) => ({ ok }), (error) => ({ error })), calls }; } finally { globalThis.fetch = old; }
}

test("every route is an admin's only", () => {
  for (const route of Object.values(sa.adviceRoutes)) assert.equal(routes[route], "adminOnly", route);
});

test("the checks and their findings are the server's", () => {
  const constants = Object.fromEntries([...goChecks.matchAll(/^\t(\w+)\s+= "(\w+)"$/gm)].map((m) => [m[1], m[2]]));
  const ids = goChecks.match(/^var IDs = \[\]string\{([^}]+)\}/m)[1].split(", ").map((name) => constants[name]);
  assert.deepEqual([...sa.checkIds], ids);
  // good(ID, "code"), bad(…) and unknown(…) are the only ways to make one.
  const server = new Set([...goChecks.matchAll(/\b(good|bad|unknown)\((\w+), "(\w+)"\)/g)].map((m) => `${constants[m[2]]} ${m[1]} ${m[3]}`));
  const panel = new Set(sa.checkIds.flatMap((id) => sa.findingCodes(id).filter((f) => f.code !== "unread").map((f) => `${id} ${f.state} ${f.code}`)));
  assert.ok(server.size > 40, String(server.size));
  assert.deepEqual([...panel].sort(), [...server].sort());
});

test("every finding has a sentence, in each language", () => {
  for (const code of ["en", "hi", "ur-Latn", "ar"]) {
    i18n.setCatalog(code, code === "en" ? {} : JSON.parse(read(`../locales/${code}.json`)));
    for (const id of sa.checkIds) for (const f of sa.findingCodes(id)) for (const count of [1, 3]) {
      const c = check(id, f.state, f.code, { count, total: 4, version: "7.4" });
      for (const words of [sa.checkTitle(id), sa.checkWhy(id), sa.checkFound(c), sa.checkAction(c).label]) {
        assert.ok(words && !/[{}]|undefined/.test(words), `${code} ${id} ${f.code}: ${words}`);
      }
    }
  }
  i18n.setCatalog("en");
});

test("a button leads to the screen that puts it right", () => {
  const go = (c) => { const { to, hash } = sa.checkAction(c); return to + (hash ? `#${hash}` : ""); };
  assert.equal(go(check("admins", "bad", "no_admin")), "/security/admins");
  assert.equal(go(check("signin_blocking", "bad", "off")), "/security/firewall");
  assert.equal(go(check("web_firewall", "bad", "off")), "/security#firewall");
  assert.equal(go(check("malware_scanner", "bad", "not_weekly")), "/security#malware-scanner-heading");
  assert.equal(go(check("web_server", "bad", "old")), "/server");
  assert.equal(go(check("updates", "bad", "newer")), "/updates");
  assert.equal(go(check("backups", "bad", "no_storage")), "/server/backups");
  assert.equal(go(check("alerts", "bad", "off")), "/settings#alerts");
  assert.equal(go(check("panel_certificate", "bad", "self_signed")), "/settings#panel-address");
  // A finding about websites opens the first of them, and names the others.
  const c = check("malware_found", "bad", "found", { count: 7, total: 9, websites: [1, 2, 3].map(site) });
  assert.equal(go(c), `/websites/sites/${"1".repeat(32)}/protection#malware-scan`);
  assert.equal(sa.checkAction(c).label, "Open site1.example.com");
  assert.deepEqual(sa.otherWebsites(c), { named: [site(2), site(3)], more: 4 });
  assert.equal(go(check("php_versions", "bad", "ended", { count: 1, websites: [site(1)] })), `/websites/sites/${"1".repeat(32)}/settings#php-version`);
  assert.equal(go(check("website_certificates", "bad", "ended", { count: 1, websites: [site(1)] })), `/websites/sites/${"1".repeat(32)}/domains#certificate`);
  assert.equal(go(check("backups", "bad", "failed", { count: 1, websites: [site(1)] })), `/websites/sites/${"1".repeat(32)}/backups`);
  // Each part of a page a button names is there.
  for (const [file, id] of [["../firewall/ServerFirewall.tsx", 'id="firewall"'], ["../MalwareScanner.tsx", '"malware-scanner-heading"'], ["../websites/malware-scan.tsx", 'id="malware-scan"'], ["../WebsitesPage.tsx", 'id="php-version"'], ["../shell/Alerts.tsx", 'id="alerts"']]) assert.ok(read(file).includes(id), `${file} ${id}`);
});

test("the score counts only what is known and not set aside", () => {
  const a = sa.parseAdvice(answer([check("firewall", "bad", "off"), check("alerts", "bad", "off", { aside }), check("updates", "unknown", "not_asked"), check("backups", "good", "recent", { count: 2, total: 2 })]));
  assert.equal(sa.scoreWords(a), "1 of 2 checks are good");
  assert.equal(sa.scoreWords({ good: 1, counted: 1 }), "1 of 1 check is good");
  assert.equal(sa.scoreWords({ good: 0, counted: 0 }), "No check counts right now");
  assert.equal(sa.unknownWords(0), "");
  assert.match(sa.unknownWords(1), /^1 check has no answer yet/);
  const lists = sa.groups(a);
  assert.deepEqual([lists.work, lists.unknown, lists.good, lists.aside].map((l) => l.map((c) => c.id)), [["firewall"], ["updates"], ["backups"], ["alerts"]]);
});

test("an answer that could hide something bad is refused", () => {
  const good = [check("firewall", "good", "on")];
  assert.ok(sa.parseAdvice(answer(good)));
  for (const [name, v] of Object.entries({
    "a bad word called good": answer([check("firewall", "good", "off")]),
    "a source unread called good": answer([check("firewall", "good", "unread")]),
    "a word nobody knows": answer([check("firewall", "good", "fine")]),
    "a word of every object": answer([check("firewall", "good", "toString")]),
    "a check nobody knows": answer([check("moon", "good", "on")]),
    "the same check twice": answer([...good, ...good]),
    "a score its list does not add up to": answer(good, { good: 2, counted: 2 }),
    "an unknown one left out": answer([check("updates", "unknown", "not_asked")], { unknown: 0 }),
    "no revision": answer(good, { revision: undefined }),
    "an id that is no website's": answer([check("backups", "bad", "failed", { count: 1, websites: [{ account_id: "../x", domain: "a.example" }] })]),
    "set aside by nobody it says": answer([check("firewall", "bad", "off", { aside: { ...aside, by: undefined } })]),
    "nothing": undefined,
  })) assert.equal(sa.parseAdvice(v), undefined, name);
});

test("a reason is asked for", () => {
  assert.match(sa.reasonProblem(" \n "), /^Write a reason first/);
  assert.equal(sa.reasonProblem("x".repeat(300)), "");
  assert.match(sa.reasonProblem("x".repeat(301)), /^The reason is 301 letters long, and 300 is the most/);
  assert.equal(sa.cleanReason("  Behind the\n office   firewall "), "Behind the office firewall");
});

test("set aside and bring back", async () => {
  const after = answer([check("alerts", "bad", "off", { aside })]);
  const set = await withFetch(200, after, () => sa.dismissCheck("alerts", " Nobody\nreads them ", 2, "csrf"));
  assert.deepEqual(set.calls, [{ url: "/api/v1/security/advice/dismiss", method: "POST", csrf: "csrf", body: { check: "alerts", reason: "Nobody reads them", expected_revision: 2 } }]);
  assert.equal(set.ok.revision, 3);
  const back = await withFetch(200, answer([check("alerts", "bad", "off")]), () => sa.bringCheckBack("alerts", 3, "csrf"));
  assert.deepEqual(back.calls, [{ url: "/api/v1/security/advice/bring-back", method: "POST", csrf: "csrf", body: { check: "alerts", expected_revision: 3 } }]);
  for (const work of [() => sa.dismissCheck("alerts", "", 2, "csrf"), () => sa.dismissCheck("alerts", "x", 2, ""), () => sa.bringCheckBack("alerts", 2, "")]) assert.deepEqual((await withFetch(200, after, work)).calls, []);
});

test("an error says what happened, why and what to do next", async () => {
  const stale = await withFetch(409, { detail: "changed" }, () => sa.bringCheckBack("alerts", 1, "csrf"));
  assert.equal(stale.error.stale, true);
  assert.equal(stale.error.message, "The check was not brought back.");
  assert.match(stale.error.next, /Load them again/);
  const damaged = await withFetch(503, { detail: "The list is damaged. Move aside.json away.", errors: [{ message: "aside.json: bad" }] }, () => sa.dismissCheck("alerts", "x", 1, "csrf"));
  assert.equal(damaged.error.why, "The list is damaged. Move aside.json away.");
  assert.match(damaged.error.technical, /aside\.json: bad/);
  for (const [status, body] of [[500, {}], [429, {}], [401, {}], [403, {}], [200, { checks: [] }], [0, new TypeError("offline")]]) {
    const { error } = await withFetch(status || 200, body, () => sa.getSecurityAdvice());
    assert.ok(error instanceof sa.SecurityAdviceError && error.message && error.why && error.next && error.technical, String(status));
    assert.equal(error.message, "The security checks could not be loaded.");
  }
});
