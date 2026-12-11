// The Email page's words (lib/email-page.ts) and its place in the menu
// (shell/pages.ts): a customer's view and an admin's, with and without the
// host's contact, and nothing that promises mail this panel does not run.
// Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const yourHostURL = moduleURL(read("./your-host.ts"));
const email = await import(moduleURL(read("./email-page.ts").replace('"./your-host"', JSON.stringify(yourHostURL))));
const pages = await import(moduleURL(noIcons(read("../shell/pages.ts"))));
const table = JSON.parse(read("./customer-routes.json"));

const text = (page) => email.emailSentences(page).join("\n");
const none = { reachable: false };
const named = { name: "HostLelo", reachable: true };

test("a restricted session reads the customer's view, an admin the host's", () => {
  assert.equal(email.emailViewFor(true), "customer");
  assert.equal(email.emailViewFor(false), "admin");
  assert.equal(email.emailPage("customer", none).view, "customer");
  assert.equal(email.emailPage("admin", none).view, "admin");
});

test("the customer's view: where email lives, the records to keep, website email, who to ask", () => {
  const page = email.emailPage("customer", named);
  assert.deepEqual(page.sections.map((s) => s.heading), ["What this panel does for email", "Keep your email working", "Email sent by your website", "Who to ask"]);
  const all = text(page);
  assert.match(all, /stay where they are now: with your email provider, or with your old host/);
  assert.match(all, /Pointing your website at this server does not move them\./);
  assert.match(all, /an A record for its domain, pointing at this server/);
  for (const record of ["MX records", "SPF, DKIM and DMARC"]) assert.ok(all.includes(record), record);
  assert.match(all, /SMTP plugin/);
  // The host by name, and a place for its own contact lines.
  assert.match(all, /contact HostLelo \(your host\)\./);
  const ask = page.sections.find((s) => s.id === "email-ask");
  assert.ok(ask.blocks.some((b) => b.kind === "contact"));
  // A customer is never sent to an admin's screen.
  assert.ok(page.sections.every((s) => s.blocks.every((b) => b.kind !== "link")));
  assert.doesNotMatch(all, /Settings|Customers|installer|webhook/);
});

test("without a contact the customer is told so, with the generic words or the name", () => {
  const generic = email.emailPage("customer", none);
  const ask = generic.sections.find((s) => s.id === "email-ask");
  assert.ok(!ask.blocks.some((b) => b.kind === "contact"), "no empty contact box");
  assert.match(text(generic), /contact your host\./);
  assert.match(text(generic), /The panel has no email address, phone number or support page for your host\./);
  const nameOnly = text(email.emailPage("customer", { name: "HostLelo", reachable: false }));
  assert.match(nameOnly, /HostLelo \(your host\) has not put an email address, phone number or support page in the panel\./);
});

test("the admin's view: the server's side, what customers see, what a move leaves out", () => {
  const page = email.emailPage("admin", none);
  assert.deepEqual(page.sections.map((s) => s.heading), ["What this server does for email", "What your customers see", "What a move leaves out"]);
  const all = text(page);
  assert.match(all, /The installer sets up no mail server\./);
  assert.match(all, /The panel itself sends no email\. Its alerts go to a webhook\./);
  assert.match(all, /Settings, Your business is empty/);
  for (const left of ["mail folder", "email forwarders and autoresponders", "mailing lists", "email, DNS and FTP accounts"]) assert.ok(all.includes(left), left);
  assert.match(all, /leave the MX and other email records as they are/);
  // Links go to Settings' own sections, by the ids that page gives them.
  const links = page.sections.flatMap((s) => s.blocks.filter((b) => b.kind === "link"));
  assert.deepEqual(links.map((l) => `${l.to}#${l.hash}`), ["/settings#alerts", "/settings#your-business"]);
  assert.match(read("../shell/Alerts.tsx"), /<section id="alerts"/);
  assert.match(read("../shell/HostContact.tsx"), /<section id="your-business"/);
  // With a contact, the admin is told what customers see.
  assert.match(text(email.emailPage("admin", named)), /They are told to contact HostLelo \(your host\), with the contact details from Settings, Your business\./);
  assert.match(text(email.emailPage("admin", { name: "HostLelo", reachable: false })), /no email address, phone number or support page/);
});

test("no sentence promises mail, a date or a control the panel does not have", () => {
  for (const view of ["customer", "admin"]) for (const host of [none, named]) {
    const all = text(email.emailPage(view, host));
    assert.doesNotMatch(all, /\b(coming soon|soon|next (month|release|version)|20\d\d|will (be|host|send|create))\b/i, `${view}`);
    assert.doesNotMatch(all, /\b(click|press|button|create a mailbox|add a mailbox)\b/i, `${view}`);
    // No name of another panel's product in the words.
    assert.doesNotMatch(all, /\b(Roundcube|Horde|SquirrelMail|Exim|Dovecot|Postfix)\b/);
  }
});

test("Email is in both menus, named for the job, and needs only a route customers may use", () => {
  const page = pages.pageById("email");
  assert.equal(page.label, "Email");
  assert.equal(page.path, "/email");
  assert.equal(page.menu, "main");
  assert.ok(pages.customerPage(page));
  assert.ok(pages.visiblePages(false, "admin").some((p) => p.id === "email"));
  assert.ok(pages.visiblePages(false, "customer").some((p) => p.id === "email"));
  assert.ok(!pages.visiblePages(true, "admin").some((p) => p.id === "email"), "not in the public preview");
  for (const route of page.needs) assert.equal(table[route], "customerOpen", route);
  // The words people search for it with, none of which pull it into other searches the menu tests pin.
  assert.match(page.keywords, /mailbox/);
  assert.match(page.keywords, /webmail/);
  for (const word of ["back", "cpanel", "disk", "passkey"]) assert.ok(!`${page.label} ${page.keywords}`.toLowerCase().includes(word), word);
});
