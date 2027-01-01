// "Switch website" in a website's header: which websites are offered, in
// what order, with which words, and which tab opens. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const toolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const backupsURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const pageURL = moduleURL(read("./site-page.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)));
const viewURL = moduleURL(read("./website-view.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(pageURL)));
const sw = await import(moduleURL(read("./website-switcher.ts").replaceAll('"./website-view"', JSON.stringify(viewURL)).replaceAll('"./site-page"', JSON.stringify(pageURL))));

const id = (n) => `${"a".repeat(31)}${n}`;
const site = (n, domain, state = "active", aliases = []) => ({ account_id: id(n), domain, state, aliases: aliases.map((name) => ({ name })) });
const sites = [
  site(1, "alpha.example.com"),
  site(2, "shop.example.com", "suspended", ["store.example.net"]),
  site(3, "blog.example.org", "partly_deleted"),
  site(4, "example.net", "recovery_required"),
];

test("the current website is not offered; the others are listed by domain", () => {
  const choices = sw.switchChoices(sites, id(1), "");
  assert.deepEqual(choices.rows.map((r) => r.domain), ["blog.example.org", "example.net", "shop.example.com"]);
  assert.equal(choices.others, 3);
  assert.equal(choices.matched, 3);
});

test("a row says the state in the Websites list's words only when the website is not live", () => {
  const rows = sw.switchChoices(sites, id(3), "").rows;
  assert.equal(rows.find((r) => r.domain === "alpha.example.com").state, undefined);
  assert.equal(rows.find((r) => r.domain === "shop.example.com").state, "Suspended");
  assert.equal(rows.find((r) => r.domain === "example.net").state, "Needs review");
  assert.equal(sw.switchChoices(sites, id(1), "").rows.find((r) => r.domain === "blog.example.org").state, "Partly deleted");
});

test("typing filters by Main domain, case ignored, prefix matches first", () => {
  const choices = sw.switchChoices(sites, id(1), "  EXAMPLE.N ");
  // shop.example.com is there by its other domain, after the Main domain match.
  assert.deepEqual(choices.rows.map((r) => [r.domain, r.alias]), [["example.net", undefined], ["shop.example.com", "store.example.net"]]);
  const ex = sw.switchChoices([...sites, site(5, "zz-example.com")], id(1), "ex");
  assert.equal(ex.rows[0].domain, "example.net", "a domain that starts with the words comes first");
});

test("typing matches another domain of a website and says which", () => {
  const choices = sw.switchChoices(sites, id(1), "store");
  assert.deepEqual(choices.rows, [{ account_id: id(2), domain: "shop.example.com", state: "Suspended", alias: "store.example.net" }]);
});

test("at most the limit is drawn, and the count says how many match", () => {
  const many = Array.from({ length: 200 }, (_, i) => ({ account_id: `${"b".repeat(29)}${String(i).padStart(3, "0")}`, domain: `site${String(i).padStart(3, "0")}.example.com`, state: "active", aliases: [] }));
  const all = sw.switchChoices(many, many[0].account_id, "");
  assert.equal(all.rows.length, sw.switchRowLimit);
  assert.equal(all.matched, 199);
  assert.equal(sw.switchCountText(all, ""), "Showing 50 of 199. Type part of a domain to narrow the list.");
  const narrow = sw.switchChoices(many, many[0].account_id, "site19");
  assert.equal(narrow.matched, 10);
  assert.equal(sw.switchCountText(narrow, "site19"), "10 websites match.");
  assert.equal(sw.switchCountText(sw.switchChoices(many, many[0].account_id, "nothing"), "nothing"), "No other website matches “nothing”.");
});

test("count words for a short list", () => {
  assert.equal(sw.switchCountText(sw.switchChoices(sites.slice(0, 2), id(1), ""), ""), "1 other website.");
  assert.equal(sw.switchCountText(sw.switchChoices(sites, id(1), ""), ""), "3 other websites.");
  assert.equal(sw.switchCountText(sw.switchChoices(sites, id(1), "shop"), "shop"), "1 website matches.");
  assert.equal(sw.switchCountText(sw.switchChoices(sites.slice(0, 1), id(1), ""), ""), "There is no other website.");
});

test("the same tab opens when the chosen website has it, else Overview", () => {
  assert.equal(sw.switchTab("files", "active", true), "files");
  assert.equal(sw.switchTab("databases", "suspended", false), "databases");
  assert.equal(sw.switchTab("terminal", "active", true), "terminal");
  assert.equal(sw.switchTab("terminal", "partly_deleted", true), "overview");
  assert.equal(sw.switchTab("files", "partly_deleted", true), "overview");
  assert.equal(sw.switchTab("cron", "partly_deleted", false), "overview");
  assert.equal(sw.switchTab("settings", "partly_deleted", true), "settings");
  // A customer's login on Settings: the page shows it while it is the current tab.
  assert.equal(sw.switchTab("settings", "active", false), "settings");
  assert.equal(sw.switchTab("overview", "partly_deleted", false), "overview");
  // A page the chosen website's plan leaves out.
  assert.equal(sw.switchTab("databases", "active", false, ["databases"]), "overview");
  assert.equal(sw.switchTab("databases", "active", false, ["email"]), "databases");
});

test("the switcher shows only when there is another website, or when the read failed", () => {
  assert.equal(sw.showSwitcher({ kind: "reading" }, id(1)), false);
  assert.equal(sw.showSwitcher({ kind: "failed" }, id(1)), true);
  assert.equal(sw.showSwitcher({ kind: "read", sites: [site(1, "alpha.example.com")] }, id(1)), false);
  assert.equal(sw.showSwitcher({ kind: "read", sites: sites.slice(0, 2) }, id(1)), true);
  assert.equal(sw.showSwitcher({ kind: "read", sites: [] }, id(1)), false);
});

test("a kept read is used for the same viewer and refresh within its age", () => {
  const key = sw.switchViewerKey({ username: "admin1" }, false);
  const cache = { viewer: key, revision: 2, at: 1000 };
  assert.equal(sw.switchCacheFresh(cache, key, 2, 1000 + 59_999), true);
  assert.equal(sw.switchCacheFresh(cache, key, 2, 1000 + 60_000), false);
  assert.equal(sw.switchCacheFresh(cache, key, 3, 1001), false, "the shell's refresh reads again");
  assert.equal(sw.switchCacheFresh(cache, sw.switchViewerKey({ username: "admin1", view_as: "cust1" }, true), 2, 1001), false, "viewing as a customer reads again");
  assert.equal(sw.switchCacheFresh(undefined, key, 2, 1001), false);
  assert.equal(sw.switchCacheFresh(cache, key, 2, 999), false, "a clock that went back reads again");
});
