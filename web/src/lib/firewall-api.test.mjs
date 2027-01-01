// Web application firewall client checks with synthetic answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const api = await import(moduleURL(read("./firewall-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const server = (change = {}) => ({ offered: true, ready: true, enabled: false, mode: "detect", rule_set: "OWASP CRS 4.32.0", customers_may_change: true, revision: 1, ...change });
const site = (change = {}) => ({ offered: true, server_enabled: true, server_mode: "block", server_ready: true, can_change: true, off: false, rules_off: [942100], wordpress: true, revision: 3, ...change });
const event = (change = {}) => ({
  at: "2027-01-01T10:00:00Z", account_id: accountId, website: "shop.example.com", host: "www.shop.example.com", address: "192.0.2.10", method: "GET",
  path: "/?id=1%27%20OR%201=1", status: 403, blocked: true, rule_id: 942100, message: "SQL Injection Attack Detected via libinjection",
  rules: [{ id: 942100, message: "SQL Injection Attack Detected via libinjection", matched: "1' OR 1=1" }, { id: 949110, message: "Inbound Anomaly Score Exceeded" }], id: "1767261600.000001", ...change,
});

test("rule IDs: only the attack and response rules, as six digits, at most 50", () => {
  assert.equal(api.ruleAllowed(942100), true);
  assert.equal(api.ruleAllowed(911100), true);
  assert.equal(api.ruleAllowed(956110), true);
  for (const id of [910000, 949110, 959100, 980170, 900000, 9507099, 942100.5, -942100]) assert.equal(api.ruleAllowed(id), false, String(id));
  assert.deepEqual(api.parseRuleIds(" 942110, 942100 942100 "), { ids: [942100, 942110] });
  assert.deepEqual(api.parseRuleIds(""), { ids: [] });
  for (const bad of ["949110", "94210", "942100a", "1e5", "0942100", "942100;rm"]) assert.ok("error" in api.parseRuleIds(bad), bad);
  const many = Array.from({ length: 51 }, (_, i) => String(941000 + i)).join(" ");
  assert.match(api.parseRuleIds(many).error, /at most 50/);
});

test("answers are read only in the form the server gives", () => {
  assert.deepEqual(api.parseFirewall(server()), server());
  for (const bad of [server({ mode: "off" }), server({ revision: 0 }), server({ enabled: "yes" }), server({ rule_set: "x\u0007" }), server({ customers_may_change: undefined }), null, []]) assert.equal(api.parseFirewall(bad), undefined);
  assert.deepEqual(api.parseSiteFirewall(site()), site());
  for (const bad of [site({ rules_off: [949110] }), site({ rules_off: ["942100"] }), site({ rules_off: Array(51).fill(942100) }), site({ server_mode: "x" }), site({ revision: -1 }), site({ server_ready: undefined }), site({ can_change: "yes" })]) assert.equal(api.parseSiteFirewall(bad), undefined);
  const events = api.parseFirewallEvents({ items: [event(), event({ account_id: undefined, website: undefined, blocked: false, status: 200 })], more: true });
  assert.equal(events.items.length, 2);
  assert.equal(events.more, true);
  assert.equal(events.items[1].account_id, undefined);
  assert.equal(events.items[0].rules[0].matched, "1' OR 1=1");
  for (const bad of [event({ account_id: "ABC" }), event({ rules: [] }), event({ at: "yesterday" }), event({ path: "/\n" }), event({ rule_id: 0 }), event({ path: "/a\u202eb" }), event({ status: 600 })]) assert.equal(api.parseFirewallEvents({ items: [bad], more: false }), undefined);
  // Too many matches: no rule, no method, path or status.
  const many = event({ summary: true, rules: [], rule_id: 0, message: "", method: "", path: "", status: 0 });
  assert.equal(api.parseFirewallEvents({ items: [many], more: false }).items[0].summary, true);
  assert.equal(api.parseFirewallEvents({ items: [event()], more: false }).items[0].summary, false);
  for (const bad of [event({ summary: true }), event({ summary: true, rules: [], rule_id: 942100 }), event({ summary: "yes" })]) assert.equal(api.parseFirewallEvents({ items: [bad], more: false }), undefined);
});

test("a rule's message in the panel's words, the rule set's own kept for the rest", () => {
  assert.match(api.plainMessage("SQL Injection Attack Detected via libinjection"), /database \(SQL injection\)/);
  assert.match(api.plainMessage("XSS Attack Detected via libinjection"), /cross-site scripting/);
  assert.equal(api.plainMessage("Something new"), "Something new");
});

test("a change sends the revision and the CSRF token of the session, and reads the answer", async () => {
  const sent = [];
  globalThis.fetch = async (url, init = {}) => {
    sent.push({ url, method: init.method, body: init.body ? JSON.parse(init.body) : undefined, csrf: init.headers?.["X-CSRF-Token"] });
    if (url === "/api/v1/session") return Response.json({ authenticated: true, csrf_token: "t".repeat(43), username: "admin", expires_at: "2027-01-02T00:00:00Z", admin: true });
    return Response.json(url.endsWith("/firewall") && url.includes("/sites/") ? site({ rules_off: [], revision: 4 }) : server({ enabled: true, revision: 2 }));
  };
  const now = await api.setFirewall({ revision: 1 }, true, "detect");
  assert.equal(now.enabled, true);
  await api.setFirewall({ revision: 2 }, true, "detect", { customersMayChange: false });
  const s = await api.setSiteFirewall(accountId, { revision: 3 }, { off: false, rules_off: [] });
  assert.equal(s.revision, 4);
  const changes = sent.filter((r) => r.method === "POST");
  assert.deepEqual(changes.map((r) => [r.url, r.body, r.csrf]), [
    ["/api/v1/websites/firewall", { enabled: true, mode: "detect", expected_revision: 1 }, "t".repeat(43)],
    ["/api/v1/websites/firewall", { enabled: true, mode: "detect", customers_may_change: false, expected_revision: 2 }, "t".repeat(43)],
    [`/api/v1/websites/sites/${accountId}/firewall`, { off: false, rules_off: [], expected_revision: 3 }, "t".repeat(43)],
  ]);
  await assert.rejects(api.getSiteFirewall("../etc"), (error) => error.status === 404);
});

test("an error says what happened, why, and what to do next", async () => {
  globalThis.fetch = async () => Response.json({ title: "Conflict", status: 409, detail: "The web application firewall is not set up on this server." }, { status: 409 });
  await assert.rejects(api.getFirewall(), (error) => error.message === "The firewall's setting could not be loaded." && /not set up/.test(error.why) && error.next !== "" && /HTTP 409/.test(error.technical));
  globalThis.fetch = async () => Response.json({ unexpected: true });
  await assert.rejects(api.getFirewallEvents(), (error) => /form the panel expects/.test(error.why));
});
