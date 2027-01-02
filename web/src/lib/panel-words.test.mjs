// The panel's own sentences use the glossary's words (GLOSSARY.md;
// docs/ux-workflows.md, "Words"). This reads the sources of the screens a
// person can still reach and of the modules whose sentences they show, takes
// every string and JSX text a person reads, and fails when one holds a
// retired word. Words under "Technical details" may name internal parts.
//
// What counts as read: JSX text, and string or template text that is not an
// import, a type, an object key, a compared code (=== "x"), a JSX attribute
// no one reads (className, data-testid, id …), or a single token that is not
// a capitalised word (codes, ids, paths). Path-like tokens (with a "/") are
// left out of the check: an API route or a file path is not a sentence.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";
import { parseSync } from "vite";

const read = (name) => readFileSync(new URL(`../${name}`, import.meta.url), "utf8");

// The screens a person can reach (router.tsx, shell/AppShell.tsx,
// shell/views.tsx) and the modules whose words they show. The reach map is
// in the unit's evidence; Static sites (old), its files and backups, and
// Hosting accounts are admin-only, under More.
const sources = [
  "Access.tsx", "Accounts.tsx", "Admins.tsx", "ApiTokens.tsx", "BackupParts.tsx", "BackupSchedule.tsx", "BackupStorage.tsx", "Backups.tsx", "OldWebsites.tsx", "ServerCopy.tsx",
  "Dashboard.tsx", "FileManager.tsx", "MoveFromServer.tsx", "SiteBackups.tsx", "SiteDatabases.tsx", "SiteExport.tsx",
  "SiteFiles.tsx", "SiteTools.tsx", "WebsiteLayout.tsx", "Websites.tsx", "WebsitesPage.tsx", "account/own-sessions.tsx", "CustomerLogin.tsx",
  "lib/access-api.ts", "lib/accounts-api.ts", "lib/admins-api.ts", "lib/accounts-web-preview.ts", "lib/archiveRestore.ts", "lib/backupCopy.ts", "lib/backupSchedule.ts", "lib/customer-websites.ts",
  "lib/customers-api.ts", "lib/databases-api.ts", "lib/delete-website.ts", "lib/files-api.ts", "lib/move-queue.ts",
  "lib/new-customer.ts", "lib/own-sessions.ts", "lib/restoreHandoff.ts", "lib/site-backups-api.ts", "lib/site-limits.ts", "lib/site-page.ts",
  "lib/site-tools-api.ts", "lib/sites-api.ts", "lib/ssh-keys.ts", "lib/updates-api.ts", "lib/websites-api.ts", "lib/wordpress-api.ts",
  "lib/site-domains-api.ts", "lib/auth-api.ts", "shell/AppShell.tsx", "shell/home-model.ts",
  "SiteDomains.tsx", "SiteProtection.tsx", "lib/site-protection-api.ts", "websites/use-site-protection.ts", "components/dns-help.tsx", "lib/dns-help.ts", "lib/dns-check-api.ts", "lib/dnssec.ts", "lib/setup-welcome.ts",
  "websites/PhpSettingsSection.tsx", "lib/php-settings-api.ts", "shell/CustomersPhp.tsx", "lib/php-limits-api.ts", "websites/LimitsSection.tsx",
  "websites/SiteGit.tsx", "lib/site-git.ts", "websites/GitPreviews.tsx", "lib/git-previews.ts", "websites/ContainerSection.tsx", "lib/website-container.ts",
  "lib/website-email.ts", "websites/ChangeCustomersDialog.tsx",
];

// The retired words, each with the glossary's word.
const retired = [
  { word: /\bwhoever (runs|gave)\b|\byour hosting provider\b|\bthe server's owner\b/i, use: "your host (lib/your-host.ts) for a customer; the admin's own step for an admin" },
  { word: /\baccount service\b|\bbroker\b|\brestic\b/i, use: "plain words first; the internal name under Technical details" },
  { word: /\boperators?\b/i, use: "admin, or your session / sign-in" },
  { word: /\bnative\b/i, use: "static site ZIP (made by Sifruno)" },
  { word: /\binventory\b/i, use: "list" },
  { word: /\bscheduled (jobs?|tasks?)\b/i, use: "cron job" },
  { word: /\bturn(ed)? off\b/i, use: "a word that is not confused with Suspend" },
  // "site" alone is Website; "static site" is the glossary's Static site
  // (old); "site title" is WordPress's own setting name.
  { word: /(?<!\bstatic[ -])\bsites?\b(?! title)/i, use: "website (or static site, on the old screens)" },
];

// Sentences that keep a retired word, each with its reason. A stale entry
// fails the test, so the list stays true.
const allowed = [
  { file: "Dashboard.tsx", text: "Turned off", why: "a service's start mode on the Server page (systemd 'disabled'), not a website or a login" },
  { file: "WebsiteLayout.tsx", text: "(login turned off)", why: "names Customers.tsx's menu item 'Turn off sign-in', which this list does not own; both change together" },
  { file: "lib/customers-api.ts", text: "Sign-in turned off", why: "the state of Customers.tsx's 'Turn off sign-in'; both change together" },
  { file: "lib/customer-websites.ts", text: "Turn off sign-in, in this row's menu", why: "names the menu item in Customers.tsx by its label" },  { file: "lib/updates-api.ts", text: "systemctl reset-failed sifruno-broker; systemctl restart sifruno-broker", why: "a command to copy, which has to name the service as systemd knows it" },
  { file: "lib/updates-api.ts", text: "journalctl -u sifruno-broker -n 20 --no-pager", why: "a command to copy, which has to name the service as systemd knows it" },
];

const readable = /^(aria-label|aria-description|title|placeholder|alt|label|summary|description|what|why|next|note|hint|busyLabel|retryLabel)$/;
const codeAttr = /^(className|class|id|key|htmlFor|name|type|href|to|variant|size|role|autoComplete|inputMode|value|defaultValue|rel|target|method|accept|pattern|lang|dir|translate|side|align|testId|form|spellCheck|enterKeyHint|tabIndex|src|as|mode|tone|state|kind|icon|orientation|from|search|params)$|^data-|^aria-(labelledby|describedby|controls|current|live|haspopup|owns|activedescendant)$|(Id|ClassName)$/;
const technicalName = /technical|internal/i;

const nameOf = (node) => node?.type === "Identifier" ? node.name : node?.type === "Literal" ? String(node.value) : node?.type === "JSXIdentifier" ? node.name : node?.type === "JSXMemberExpression" ? nameOf(node.property) : "";

// Every piece of text a person reads in one file, with its line.
function texts(file) {
  const source = read(file);
  const program = parseSync(file, source, { lang: file.endsWith(".tsx") ? "tsx" : "ts" }).program;
  const lineOf = (pos) => source.slice(0, pos).split("\n").length;
  const found = [];
  // stack: the nodes above the one visited, with the key it sits under.
  const visit = (node, stack) => {
    if (!node || typeof node.type !== "string") return;
    const parent = stack.at(-1)?.node;
    const key = stack.at(-1)?.key;
    const technical = stack.some(({ node: n, key: k }) =>
      (n.type === "Property" && k === "value" && technicalName.test(nameOf(n.key)))
      || (n.type === "VariableDeclarator" && k === "init" && technicalName.test(nameOf(n.id)))
      || (n.type === "JSXElement" && /^(TechnicalDetails|code)$/.test(nameOf(n.openingElement.name))));
    const add = (text) => {
      const shown = text.replace(/\s+/g, " ").trim();
      if (shown && !technical) found.push({ file, line: lineOf(node.start), text: shown });
    };
    if (node.type === "JSXText") { add(node.value); return; }
    if ((node.type === "Literal" && typeof node.value === "string") || node.type === "TemplateLiteral") {
      const text = node.type === "Literal" ? node.value : node.quasis.map((q) => q.value.cooked ?? q.value.raw).join("…");
      const attr = parent?.type === "JSXAttribute" ? nameOf(parent.name) : parent?.type === "JSXExpressionContainer" && stack.at(-2)?.node.type === "JSXAttribute" ? nameOf(stack.at(-2).node.name) : "";
      const skip = ["ImportDeclaration", "ExportNamedDeclaration", "ExportAllDeclaration", "ImportExpression", "TSLiteralType", "TSImportType"].includes(parent?.type)
        || (attr && !readable.test(attr) && codeAttr.test(attr))
        || (parent?.type === "BinaryExpression" && /^[!=]==?$/.test(parent.operator))
        || (parent?.type === "SwitchCase" && key === "test")
        || (["Property", "PropertyDefinition", "TSPropertySignature"].includes(parent?.type) && key === "key")
        || (parent?.type === "MemberExpression" && key === "property")
        || (!/\s/.test(text) && !/^[A-Z][a-z]/.test(text));
      if (!skip) add(text);
      if (node.type === "TemplateLiteral") node.expressions.forEach((e) => visit(e, [...stack, { node, key: "expressions" }]));
      return;
    }
    for (const [k, v] of Object.entries(node)) {
      if (Array.isArray(v)) v.forEach((child) => child && typeof child === "object" && visit(child, [...stack, { node, key: k }]));
      else if (v && typeof v === "object" && typeof v.type === "string") visit(v, [...stack, { node, key: k }]);
    }
  };
  visit(program, []);
  return found;
}

// A path or route is not a sentence: drop every token with a "/" in it.
const words = (text) => text.split(/\s+/).filter((token) => !token.includes("/")).join(" ");

test("the extractor finds sentences, and leaves out codes, paths and technical details", () => {
  const all = texts("BackupStorage.tsx");
  assert.ok(all.some((t) => t.text === "The backup program is missing, or is not the version the panel needs."));
  assert.ok(!all.some((t) => /restic/.test(t.text)), "the Technical details text is not counted");
  assert.ok(texts("lib/websites-api.ts").some((t) => t.text === "A part of the server that this needs is not available right now."));
  assert.ok(!texts("lib/files-api.ts").some((t) => /account service|[Pp]anel helper/.test(t.text)), "an internal: note is technical");
  assert.equal(words("GET /api/v1/websites/sites/{account_id} and the site"), "GET and the site");
});

test("the sentences a person reads use the glossary's words", () => {
  const used = new Set();
  const found = [];
  for (const file of sources) for (const t of texts(file)) for (const { word, use } of retired) {
    if (!word.test(words(t.text))) continue;
    const entry = allowed.find((a) => a.file === t.file && t.text.includes(a.text));
    if (entry) { used.add(entry); continue; }
    found.push(`${t.file}:${t.line}: "${t.text}" (${word.source}: use ${use})`);
  }
  assert.deepEqual(found, [], `retired words in sentences a person reads:\n${found.join("\n")}`);
  const stale = allowed.filter((a) => !used.has(a)).map((a) => `${a.file}: "${a.text}"`);
  assert.deepEqual(stale, [], "allow-list entries that no longer match a sentence");
});

// The sign-in's own words are read before anyone is known to be signed in,
// by an admin or a customer: a lost connection says why in words true for
// both, with no step only an admin can take (each form adds its next step),
// and an answer with a blank reason still says why.
test("the sign-in says why it failed in words for both readers", async () => {
  const source = stripTypeScriptTypes(read("lib/auth-api.ts"), { mode: "transform" });
  const auth = await import(`data:text/javascript;base64,${Buffer.from(source).toString("base64")}`);
  const original = globalThis.fetch;
  const failure = async (answer) => {
    globalThis.fetch = answer;
    try { await auth.signInAdmin("bakery", "a long password", "123456"); } catch (error) { return error; } finally { globalThis.fetch = original; }
    assert.fail("the sign-in did not fail");
  };
  const lost = await failure(async () => { throw new TypeError("fetch failed"); });
  assert.equal(lost.code, "connection_failed");
  assert.equal(lost.message, "The panel could not reach its server. This device may be offline, or the server may be down or restarting.");
  assert.doesNotMatch(lost.message, /Sifruno|check that|is running|whoever|your host/i);
  for (const blank of ["", "   "]) {
    const refused = await failure(async () => new Response(JSON.stringify({ error: "invalid_credentials", detail: blank }), { status: 401 }));
    assert.equal(refused.code, "invalid_credentials");
    assert.equal(refused.message, "The server did not accept the request. Try again.", JSON.stringify(blank));
  }
  // The server's own reason is shown as it comes.
  const said = await failure(async () => new Response(JSON.stringify({ error: "invalid_credentials", detail: "The username, password or code is wrong." }), { status: 401 }));
  assert.equal(said.message, "The username, password or code is wrong.");
});

// A field's description is read with the field on every focus
// (aria-describedby), so it stays short and holds words only: a link in it
// would be read each time, and one that leaves New website would lose every
// entry, the typed password too (the leave guard asks first, and OK loses
// them). New website is the admin's (a customer may not run it:
// internal/api/customer_routes.go), so its email field has the admin's
// words; the website's Overview links to the Email page.
test("New website's WordPress email field says what the address is for and that email may not arrive, in two short sentences without a link", async () => {
  const source = read("NewWebsite.tsx");
  const program = parseSync("NewWebsite.tsx", source, { lang: "tsx" }).program;
  let hint;
  const find = (node) => {
    if (!node || typeof node !== "object" || hint) return;
    if (node.type === "JSXElement" && nameOf(node.openingElement.name) === "Hint"
      && node.openingElement.attributes.some((a) => a.type === "JSXAttribute" && nameOf(a.name) === "name" && a.value?.value === "admin_email")) { hint = node; return; }
    for (const v of Object.values(node)) Array.isArray(v) ? v.forEach(find) : find(v);
  };
  find(program);
  assert.ok(hint, "New website has the admin email field's Hint");
  const elements = [];
  const collect = (node) => {
    if (!node || typeof node !== "object") return;
    if (node.type === "JSXElement" && node !== hint) elements.push(nameOf(node.openingElement.name));
    for (const v of Object.values(node)) Array.isArray(v) ? v.forEach(collect) : collect(v);
  };
  collect(hint);
  assert.deepEqual(elements, ["span"], "only the words, in one span, and no link");
  const inner = source.slice(hint.start, hint.end);
  assert.match(inner, /^<Hint name="admin_email"><span data-testid="admin-email-hint">\{emailHint\(maker \? "customer" : "admin"\)\}<\/span><\/Hint>$/);
  // The words: what the address is for, then the Email page's own sentence
  // for this reader (websiteEmail in email-page.ts): an admin, or a reseller
  // that makes websites.
  assert.match(source, /const emailHint = \(view: "admin" \| "customer"\) => `WordPress sends password resets to this address\. \$\{websiteEmail\[view\]\.notSent\}`;/);
  const hostURL = `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(read("lib/your-host.ts"), { mode: "transform" })).toString("base64")}`;
  const email = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(read("lib/email-page.ts").replace('"./your-host"', JSON.stringify(hostURL)), { mode: "transform" })).toString("base64")}`);
  const words = (view) => `WordPress sends password resets to this address. ${email.websiteEmail[view].notSent}`;
  assert.equal(words("admin"), "WordPress sends password resets to this address. Sifruno does not set up a way for websites to send email, so it may not arrive.");
  for (const view of ["admin", "customer"]) assert.equal(words(view).split(/(?<=\.)\s+/).length, 2, view);
});
