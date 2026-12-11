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
import test from "node:test";
import { parseSync } from "vite";

const read = (name) => readFileSync(new URL(`../${name}`, import.meta.url), "utf8");

// The screens a person can reach (router.tsx, shell/AppShell.tsx,
// shell/views.tsx) and the modules whose words they show. The reach map is
// in the unit's evidence; Static sites (old), its files and backups, and
// Hosting accounts are admin-only, under More.
const sources = [
  "Access.tsx", "Accounts.tsx", "ApiTokens.tsx", "BackupParts.tsx", "BackupSchedule.tsx", "BackupStorage.tsx", "Backups.tsx",
  "Dashboard.tsx", "FileManager.tsx", "MoveFromServer.tsx", "PanelPreview.tsx", "SiteBackups.tsx", "SiteDatabases.tsx",
  "SiteFiles.tsx", "SiteTools.tsx", "WebsiteLayout.tsx", "Websites.tsx", "WebsitesPage.tsx",
  "lib/access-api.ts", "lib/accounts-api.ts", "lib/accounts-web-preview.ts", "lib/archiveRestore.ts", "lib/backupCopy.ts", "lib/backupSchedule.ts", "lib/customer-websites.ts",
  "lib/customers-api.ts", "lib/databases-api.ts", "lib/delete-website.ts", "lib/files-api.ts", "lib/move-queue.ts",
  "lib/new-customer.ts", "lib/restoreHandoff.ts", "lib/site-backups-api.ts", "lib/site-limits.ts", "lib/site-page.ts",
  "lib/site-tools-api.ts", "lib/sites-api.ts", "lib/ssh-keys.ts", "lib/updates-api.ts", "lib/websites-api.ts", "lib/wordpress-api.ts",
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
  { file: "lib/customer-websites.ts", text: "Turn off sign-in, in this row's menu", why: "names the menu item in Customers.tsx by its label" },
  { file: "lib/access-api.ts", text: "Your local operator session expired or was revoked.", why: "accessError is called nowhere; a candidate for removal, not a sentence anyone reads" },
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
  assert.ok(!texts("lib/files-api.ts").some((t) => /account service/.test(t.text)), "an internal: note is technical");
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
