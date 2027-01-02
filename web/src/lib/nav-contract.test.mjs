// The contract of batch ux-nav-search: the admin's sidebar headings
// (shell/pages.ts sidebarSections), the customer's tools (shell/tools.ts)
// and the role names (shell/roles.ts). Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const pagesURL = moduleURL(noIcons(read("../shell/pages.ts")));
const pages = await import(pagesURL);
const tools = await import(moduleURL(noIcons(read("../shell/tools.ts"))));
const roles = await import(moduleURL(read("../shell/roles.ts").replace('"./pages"', JSON.stringify(pagesURL))));

test("the admin's sidebar has Home on top, then its jobs under three headings", () => {
  const sections = pages.sidebarSections("admin");
  assert.deepEqual(sections.map((s) => [s.id, s.label, s.pages.map((p) => p.id)]), [
    ["top", "", ["home"]],
    ["hosting", "Websites and customers", ["websites", "customers", "requests"]],
    ["server", "Server", ["backup-storage", "dns", "certificates", "mail-queue", "server"]],
    ["panel", "This panel", ["security", "settings", "updates", "activity"]],
  ]);
  // Every main-menu page is in exactly one section, so none is lost.
  const shown = sections.flatMap((s) => s.pages.map((p) => p.id)).sort();
  assert.deepEqual(shown, pages.sidebarMenu("admin").main.map((p) => p.id).sort());
});

test("a customer's menu has no headings", () => {
  const sections = pages.sidebarSections("customer");
  assert.equal(sections.length, 1);
  assert.equal(sections[0].label, "");
  assert.ok(sections[0].pages.every((p) => pages.customerPage(p)));
});

test("each website tool has a group, a unique id and words to be found by", () => {
  const groups = new Set(tools.toolGroups.map((g) => g.id));
  const ids = new Set();
  for (const tool of tools.websiteTools) {
    assert.ok(groups.has(tool.group), tool.id);
    assert.ok(!ids.has(tool.id), tool.id);
    ids.add(tool.id);
    assert.ok(tool.label && tool.description && tool.keywords, tool.id);
  }
  const text = (id) => tools.toolSearchText(tools.websiteTools.find((t) => t.id === id)).toLowerCase();
  assert.match(text("files"), /ftp/);
  assert.match(text("certificate"), /ssl/);
  assert.match(text("phpmyadmin"), /sql/);
});

test("a tool opens one place for one website", () => {
  const segment = (tab) => (tab === "overview" ? "" : tab);
  const wp = { account_id: "a".repeat(32), kind: "wordpress", url: "https://shop.example.com/", admin_url: "https://shop.example.com/wp-admin/" };
  const php = { ...wp, kind: "php", admin_url: "" };
  const tool = (id) => tools.websiteTools.find((t) => t.id === id);
  assert.equal(tools.toolHref(tool("files"), wp, segment), `/websites/sites/${wp.account_id}/files`);
  assert.equal(tools.toolHref(tool("overview"), wp, segment), `/websites/sites/${wp.account_id}`);
  assert.equal(tools.toolHref(tool("visit"), wp, segment), wp.url);
  assert.equal(tools.toolHref(tool("wordpress-admin"), wp, segment), wp.admin_url);
  assert.equal(tools.toolHref(tool("wordpress-admin"), php, segment), undefined);
  assert.equal(tools.toolHref(tool("account"), php, segment), "/account");
  assert.equal(tools.toolExternal(tool("visit")), true);
  assert.equal(tools.toolExternal(tool("files")), false);
});

test("each role has a name a person reads", () => {
  assert.equal(roles.roleLabel.admin, "Server admin");
  assert.equal(roles.roleLabel.customer, "Customer");
  assert.equal(roles.roleLabel.reseller, "Reseller");
  assert.ok(roles.roleScope.admin && roles.roleScope.customer && roles.roleScope.reseller);
});
