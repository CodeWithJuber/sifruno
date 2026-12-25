// Hosting accounts that run no website are marked on the Hosting accounts
// page. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
// The preview read is another module's and not under test.
const previewURL = moduleURL("export const fetchAccountsWebPreview = () => {};");
const accounts = await import(moduleURL(read("./accounts-api.ts").replaceAll('"@/lib/sites-api"', JSON.stringify(sitesURL)).replace('"./accounts-web-preview"', JSON.stringify(previewURL))));

test("an account without a website is told apart by what the list already answers", () => {
  assert.equal(accounts.hasNoWebsite({ state: "active" }), true);
  assert.equal(accounts.hasNoWebsite({ state: "suspended", web: {} }), true);
  assert.equal(accounts.hasNoWebsite({ state: "active", web: { php_version: "8.3", quota_mib: 512 } }), false);
  assert.equal(accounts.hasNoWebsite({ state: "suspended", web: { php_version: "8.3" } }), false);
  // Not said of an account whose record is not settled.
  assert.equal(accounts.hasNoWebsite({ state: "recovery_required" }), false);
  const page = read("../Accounts.tsx");
  assert.match(page, /hasNoWebsite\(account\) && [^\n]*Not a website/);
  assert.match(page, /hasNoWebsite\(selected\) && [^\n]*Not a website/);
});
