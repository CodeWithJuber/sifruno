// The short word about a WordPress website's own email (lib/website-email.ts):
// on the website's Overview and beside New website's WordPress email field,
// for a customer and an admin. Holds it to the Email page's own sentences
// (lib/email-page.ts) in the same view, and to the screens that show it.
// No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const hostURL = moduleURL(read("./your-host.ts"));
const emailURL = moduleURL(read("./email-page.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const email = await import(emailURL);
const note = await import(moduleURL(read("./website-email.ts").replace('"./email-page"', JSON.stringify(emailURL))));

const host = { known: true, name: "HostLelo", reachable: true };
const pageText = (view) => email.emailSentences(email.emailPage(view, host)).join("\n");

test("a customer is told that its WordPress email may not arrive, and to send it through its email provider's SMTP server", () => {
  assert.deepEqual(note.wordpressEmailNote("customer"), {
    title: "WordPress password resets may not arrive",
    text: "This panel does not set up a way for your website to send email, so it may not arrive. To send it reliably, send it through the SMTP server your mailbox is on.",
    link: { text: "How to send it, on the Email page", to: "/email", hash: "email-website" },
  });
});

test("an admin is told the same, and what to tell customers", () => {
  assert.deepEqual(note.wordpressEmailNote("admin"), {
    title: "WordPress password resets may not arrive",
    text: "Sifruno does not set up a way for websites to send email, so it may not arrive. Tell customers to send it through the SMTP server their mailbox is on: their Email page says how.",
    link: { text: "More on the Email page", to: "/email", hash: "email-server" },
  });
});

test("New website's WordPress email field says what the address is for, and that the email may not arrive", () => {
  for (const view of ["customer", "admin"]) {
    const hint = note.adminEmailHint(view);
    const short = note.wordpressEmailNote(view);
    assert.equal(hint.text, `WordPress sends password resets to this address. ${short.text}`, view);
    assert.deepEqual(hint.link, short.link, view);
  }
  assert.equal(note.adminEmailHint("admin").text, "WordPress sends password resets to this address. Sifruno does not set up a way for websites to send email, so it may not arrive. Tell customers to send it through the SMTP server their mailbox is on: their Email page says how.");
});

test("the note repeats the Email page's own sentences, in the same view, and links to the section that holds them", () => {
  for (const view of ["customer", "admin"]) {
    const short = note.wordpressEmailNote(view);
    const words = email.websiteEmail[view];
    const all = pageText(view);
    for (const sentence of [words.notSent, words.step]) {
      assert.ok(short.text.includes(sentence), `${view}: the note says "${sentence}"`);
      assert.ok(all.includes(sentence), `${view}: the Email page says "${sentence}"`);
    }
    const section = email.emailPage(view, host).sections.find((s) => s.id === short.link.hash);
    assert.ok(section, `${view}: the Email page has a section #${short.link.hash}`);
    const there = email.emailSentences({ lead: { title: "", text: "" }, sections: [section] }).join("\n");
    assert.ok(there.includes(words.notSent) && there.includes(words.step), `${view}: #${short.link.hash} holds both sentences`);
    assert.match(there, /WordPress/, `${view}: #${short.link.hash} names WordPress`);
  }
  // The customer's section has the WordPress step in full.
  assert.match(pageText("customer"), /WordPress: add an SMTP plugin and enter those details in it\./);
  // The admin's Email page tells its customers the same step.
  assert.match(pageText("admin"), /that this panel does not set up a way for their website to send email, and how to send it through their provider/);
});

test("each reader gets its own words: a customer is never sent to the admin's side, an admin never told to use its own provider", () => {
  const customer = JSON.stringify(note.wordpressEmailNote("customer"));
  const admin = JSON.stringify(note.wordpressEmailNote("admin"));
  assert.doesNotMatch(customer, /Sifruno|Tell customers|their Email page|Settings|installer|server's log/);
  assert.match(customer, /the SMTP server your mailbox is on/);
  assert.doesNotMatch(admin, /your email provider|your website/);
  assert.match(admin, /Tell customers to send it through the SMTP server their mailbox is on/);
  // The page picks its view the same way: a restricted session reads the customer's.
  assert.equal(email.emailViewFor(true), "customer");
  assert.equal(email.emailViewFor(false), "admin");
});

test("the words follow the glossary and promise nothing", () => {
  for (const view of ["customer", "admin"]) {
    const short = note.wordpressEmailNote(view);
    for (const text of [short.title, short.text, short.link.text, note.adminEmailHint(view).text]) {
      assert.doesNotMatch(text, /\bsites?\b|whoever runs|hosting provider|\bwill\b|soon|keeps? (your )?(e)?mail (working|arriving)/i, text);
    }
  }
});

test("the screens show it: New website's email field and a WordPress website's Overview, in the viewer's view", () => {
  const wizard = read("../NewWebsite.tsx");
  assert.doesNotMatch(wizard, />For password resets</, "the old hint is gone");
  // New website's email field holds the reader's sentence (an admin's, or a
  // reseller's), short and without a link that would leave the form
  // (panel-words.test.mjs checks the field's description).
  assert.match(wizard, /const emailHint = \(view: "admin" \| "customer"\) => `WordPress sends password resets to this address\. \$\{websiteEmail\[view\]\.notSent\}`;/);
  assert.match(wizard, /<Hint name="admin_email"><span data-testid="admin-email-hint">\{emailHint\(maker \? "customer" : "admin"\)\}<\/span><\/Hint>/);
  const layout = read("../WebsiteLayout.tsx");
  // Not on a test copy: its mail is held, and its own section says that.
  assert.match(layout, /\{site\.kind === "wordpress" && site\.state !== "partly_deleted" && !site\.copy_of && <WordPressEmail accountId=\{site\.account_id\} restricted=\{viewer\.restricted\} page=\{!toolsOff\.includes\("email"\)\} \/>\}/);
  // On the Overview the website is known, so its link stays in that website's panel.
  assert.match(layout, /<Link to="\/websites\/sites\/\$accountId\/email" params=\{\{ accountId \}\} hash=\{note\.link\.hash\}/);
  assert.match(layout, /const note = wordpressEmailNote\(emailViewFor\(restricted\)\);/);
  // The Email page gives each section its id, which the link's hash names.
  assert.match(read("../Email.tsx"), /<section key=\{section\.id\} id=\{section\.id\}/);
});
