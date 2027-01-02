// One customer's page: its address, who may open it, and that it offers every
// action the customer's row does.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(`../${name}`, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const pages = await import(moduleURL(read("shell/pages.ts").replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`)));

// As the shell finds the page of an address (AppShell.tsx).
const at = (path) => pages.pages.find((p) => p.path === path || p.pattern?.test(path))?.id;

test("a customer's page has an address no username can take from another page", () => {
  assert.equal(at("/customers/logins/alice"), "customer");
  // A customer called plans or accounts still has its page, and the pages
  // under Customers stay theirs.
  assert.equal(at("/customers/logins/plans"), "customer");
  assert.equal(at("/customers/plans"), "plans");
  assert.equal(at("/customers/accounts"), "hosting-accounts");
  assert.equal(at("/customers/logins"), undefined);
  assert.equal(at("/customers/logins/alice/more"), undefined);
  assert.ok(read("router.tsx").includes('path: "/customers/logins/$username"'));
});

test("only an admin has a customer's page, under Customers", () => {
  const page = pages.pageById("customer");
  assert.equal(pages.opensFor(page, "admin"), true);
  assert.equal(pages.opensFor(page, "customer"), false);
  assert.equal(pages.opensFor(page, "reseller"), false);
  assert.equal(pages.menuEntry(page), "customers");
  assert.ok(!pages.visiblePages("admin").some((p) => p.id === "customer"), "not a search result of its own");
});

// common.ts without its imports: what the model says of a websites list that
// cannot be read.
const common = await import(moduleURL(`const createContext = () => ({});\n${read("customers/common.ts").replace(/^import .*$/gm, "")}`));

test("an admin reads that the websites could not be loaded, a reseller its own", () => {
  const problem = { what: "Your websites could not be loaded.", why: "The panel could not reach its server.", next: "Try again.", technical: "GET /x", status: 0 };
  assert.deepEqual(common.sitesUnread(problem, false), { ...problem, what: "The websites could not be loaded." });
  assert.deepEqual(common.sitesUnread(problem, true), problem);
  assert.match(read("customers/model.ts"), /setSitesProblem\(sitesUnread\(/);
});

test("the page offers every action of the row's menu, through the same dialogs", () => {
  const menu = read("customers/LoginMenu.tsx");
  const signature = /export function LoginMenu\(\{ ([^}]+) \}/.exec(menu)[1].split(", ");
  const page = read("customers/CustomerPage.tsx");
  const used = /<LoginMenu [\s\S]*?\/>\n/.exec(page)[0];
  for (const prop of signature) assert.ok(used.includes(` ${prop}=`), `the page's menu passes ${prop}`);
  for (const screen of ["Customers.tsx", "customers/CustomerPage.tsx"]) {
    assert.match(read(screen), /useLoginActions\(model, /, screen);
    assert.match(read(screen), /\{actions\.dialogs\}/, screen);
  }
});

test("the page shows its activity with the Activity page's own rows and words", () => {
  const part = read("customers/CustomerActivity.tsx"), page = read("customers/CustomerPage.tsx"), activity = read("shell/Activity.tsx");
  // One drawing of an entry, used by both; no sentence of its own.
  assert.match(part, /import \{ EntryDays \} from "@\/shell\/Activity";/);
  assert.match(part, /<EntryDays record="changes" /);
  assert.equal(activity.match(/<EntryDays /g)?.length, 1);
  assert.match(part, /export const recentChanges = 10;/);
  // Read for this customer alone, and again for another one.
  assert.match(part, /getActivity\(\{ customer: username, signIns, limit, signal \}\)/);
  for (const name of ["LastSignIn", "RecentActivity"]) assert.match(page, new RegExp(`<${name} key=\\{login\\.username\\} username=\\{login\\.username\\}`));
  // The link carries the filter, and the Activity page keeps it in its address.
  assert.match(part, /to="\/activity" search=\{\{ customer: username \}\}/);
  assert.match(read("shell/views.tsx"), /useSearchParam\("customer"\)/);
  assert.equal(activity.match(/signIns, customer, signal/g)?.length, 2, "the newest page and the older ones");
});

test("the list names each customer with a link to its page, except a reseller's list", () => {
  assert.match(read("Customers.tsx"), /\{mine \? <bdi [^>]*data-testid="login-name">[^\n]*\n\s*: <Link to="\/customers\/logins\/\$username"/);
});
