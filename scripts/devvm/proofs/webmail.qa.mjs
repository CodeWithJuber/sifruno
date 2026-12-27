// Browser checks for webmail, run by `proof.sh webmail` against Roundcube,
// OpenLiteSpeed and Stalwart in the dev VM. Two people on two websites write
// to each other, with an attachment and an Arabic subject; a contact stays
// after signing out; the page in Arabic from right to left; the sign-in
// limit, a new certificate and a deleted mailbox as a person sees them.
//   node webmail.qa.mjs <mail-host> <port> <spki[,spki]> <out-dir> <password-dir> <domain-a> <domain-b> <guest-command> [chrome-executable]
// The browser opens https://<mail-host>/ as a visitor does; only the name is
// led to the tunnel on 127.0.0.1:<port>, and every other name to nowhere.
// The mail server's certificates (the one it has and the one it gets on the
// way) are trusted by the SHA-256 of their keys and nothing else is: another
// certificate stops the page. <guest-command> STEP runs webmail.guest.sh's
// STEP in the VM; it prints its own checks and fails when one of them does.
// The passwords are read from files and never printed.
import { execFileSync } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [host, port, spki, outDir, passwordDir, domainA, domainB, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const password = (name) => readFileSync(join(passwordDir, name), "utf8").trim();
const run = `r${randomBytes(3).toString("hex")}`;
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const section = (title) => console.log(`\n## ${title}`);
function guest(step) {
  try {
    execFileSync(guestCommand, [step], { stdio: ["ignore", "inherit", "inherit"] });
  } catch {
    check(`the server's step "${step}" passes`, false);
  }
}

const browser = await chromium.launch({
  headless: true,
  ...(chrome ? { executablePath: chrome } : {}),
  args: ["--no-proxy-server", `--host-resolver-rules=MAP ${host}:443 127.0.0.1:${port}, MAP * ~NOTFOUND`, `--ignore-certificate-errors-spki-list=${spki}`],
});

// Everything every page asked for, and everything that went wrong in one.
let asked = 0;
const elsewhere = new Set();
const trouble = [];
// A refused sign-in is answered 401, which Chromium also writes to the
// console. Each one that a check asked for may do so once.
let refusals = 0;
const isRefusal = (t) => t.status === 401 && t.path.startsWith("/?_task=login");
async function person(name, options = {}) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB", ...options });
  // The VM runs under software emulation: a first PHP page can take 20 s.
  context.setDefaultTimeout(120_000);
  context.on("request", (r) => {
    const url = new URL(r.url());
    if (!/^(https?|wss?):$/.test(url.protocol)) return;
    if (url.host === host && url.protocol === "https:") asked++;
    else elsewhere.add(url.origin);
  });
  context.on("response", (r) => {
    const url = new URL(r.url());
    if (r.status() >= 400) trouble.push({ kind: "answer", who: name, status: r.status(), path: url.pathname + url.search });
  });
  context.on("console", (m) => {
    if (m.type() !== "error") return;
    const status = Number(m.text().match(/the server responded with a status of (\d+)/)?.[1] ?? 0);
    const at = m.location().url;
    trouble.push({ kind: "console", who: name, status, path: at ? new URL(at).pathname + new URL(at).search : "", text: m.text() });
  });
  context.on("weberror", (e) => trouble.push({ kind: "script", who: name, status: 0, path: "", text: e.error().message }));
  return { name, context, page: await context.newPage() };
}

const shot = async (p, name) => {
  // Notices fade after a few seconds, and would hide what is under them.
  await p.page.waitForTimeout(600);
  await p.page.screenshot({ path: join(outDir, `${name}.png`) });
};
const at390 = { width: 390, height: 844 };
const at1440 = { width: 1440, height: 900 };
async function phone(p, name, what) {
  await p.page.setViewportSize(at390);
  await shot(p, name);
  const wide = await p.page.evaluate(() => document.documentElement.scrollWidth);
  check(`${what} fits a 390 px screen`, wide <= 390, `${wide} px wide`);
}

// idle waits until the page and the requests it makes itself are done:
// Roundcube ignores its buttons before that.
const idle = (p) => p.page.waitForFunction(() => document.readyState === "complete" && window.rcmail?.task && !window.rcmail.busy);
const idleFrame = async (p, id) => {
  const frame = await (await p.page.locator(id).elementHandle()).contentFrame();
  await frame.waitForFunction(() => document.readyState === "complete" && window.rcmail?.task && !window.rcmail.busy);
};
const press = async (p, button) => { await idle(p); await p.page.locator(button).first().click(); };
const openSignIn = async (p) => { await p.page.goto(`https://${host}/`); await p.page.locator("#rcmloginuser").waitFor(); };
// signIn answers "in", or what the page says.
async function signIn(p, address, secret) {
  await openSignIn(p);
  await p.page.fill("#rcmloginuser", address);
  await p.page.fill("#rcmloginpwd", secret);
  await p.page.click("#rcmloginsubmit");
  const said = p.page.locator("#messagestack .alert span").first();
  await said.or(p.page.locator("#messagelist")).first().waitFor({ state: "attached" });
  if (await p.page.locator("#messagelist").count()) {
    await idle(p);
    return "in";
  }
  refusals++;
  return (await said.innerText()).trim();
}
async function signOut(p) {
  await press(p, "#taskmenu a.logout");
  await p.page.locator("#rcmloginuser").waitFor();
}
const inboxRow = (p, subject) => p.page.locator("#messagelist tr.message", { hasText: subject });
// openList opens the mailbox, with the messages it has now.
async function openList(p) {
  await p.page.goto(`https://${host}/?_task=mail`);
  // The list is filled by a request of its own, which writes the count at the
  // same time. Until then "Loading..." stands there.
  await p.page.locator("#rcmcountdisplay", { hasText: /\d|empty/i }).waitFor({ state: "attached" });
  await idle(p);
}
async function arrives(p, subject) {
  for (let i = 0; i < 30; i++) {
    await openList(p);
    if (await inboxRow(p, subject).count()) return true;
    await p.page.waitForTimeout(3000);
  }
  return false;
}
// openMail opens a message beside the list and answers its frame.
async function openMail(p, subject) {
  await inboxRow(p, subject).first().locator("td.subject").click();
  const mail = p.page.frameLocator("#messagecontframe");
  await mail.locator("#message-content").waitFor();
  return mail;
}
async function send(p, what) {
  // What the page says is there for half a second before it goes back to the
  // list, so the wait for it starts before the click.
  const said = p.page.locator("#messagestack .alert:not(.loading) span").first().innerText().catch(() => "nothing");
  await press(p, "#compose-content button.send");
  const text = (await said).trim();
  check(what, /sent successfully/i.test(text), `the page says: ${text}`);
  if (/sent successfully/i.test(text)) await p.page.locator("#messagelist").waitFor({ state: "attached" });
}

const infoA = `info@${domainA}`;
const infoB = `info@${domainB}`;
const salesB = `sales@${domainB}`;
const subject = `عرض السعر للمتجر ${run}`; // "Price offer for the shop"
const answer = `Thank you ${run}`;
const attachment = { name: `offer-${run}.pdf`, mimeType: "application/pdf", buffer: Buffer.concat([Buffer.from("%PDF-1.4\n"), randomBytes(200_000)]) };
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");

try {
  section("4. Webmail in a browser");
  const a = await person("info@A");
  await openSignIn(a);
  check("the address opens a sign-in page", (await a.page.locator("#rcmloginpwd").getAttribute("type")) === "password");
  const shown = await a.page.locator("body").innerText();
  check("which names no version of the program", /login|sign in/i.test(shown) && !/\d+\.\d+/.test(shown), shown.replaceAll("\n", " "));
  await shot(a, "sign-in-1440");
  await phone(a, "sign-in-390", "the sign-in page");
  await a.page.setViewportSize(at1440);
  const wrong = await signIn(a, infoA, password("wrong"));
  console.log(`  a wrong password: ${wrong}`);
  check("a wrong password is refused in plain words", /^[A-Z].{8,200}[.!]$/s.test(wrong) && !/error \d|exception|imap|127\.0\.0\.1/i.test(wrong), wrong);
  await shot(a, "sign-in-wrong-1440");
  check("the right one opens the mailbox", (await signIn(a, infoA, password("info-a"))) === "in");
  check("which is the mailbox's own", (await a.page.locator("#layout-sidebar .header .username, #layout-sidebar .header").first().innerText()).includes(infoA));
  const cookies = (await a.context.cookies()).filter((c) => /roundcube_sess(id|auth)$/.test(c.name));
  console.log(`  cookies: ${cookies.map((c) => `${c.name} ${c.secure ? "Secure" : "NOT Secure"} ${c.httpOnly ? "HttpOnly" : "NOT HttpOnly"} SameSite=${c.sameSite} for ${c.domain}`).join("; ")}`);
  check("the two cookies of the session are Secure, HttpOnly and for this name only", cookies.length === 2 && cookies.every((c) => c.secure && c.httpOnly && c.sameSite !== "None" && c.domain === host));
  // Any website under the same domain can set cookies for all of it. The
  // browser refuses that for webmail's names, and takes the same without
  // their beginning, which shows that the cookies were tried.
  await a.page.evaluate((names) => {
    for (const name of names) document.cookie = `${name}=planted; Domain=${location.hostname.replace(/^[^.]+/, "")}; Path=/; Secure`;
  }, cookies.flatMap((c) => [c.name, c.name.replace("__Host-", "")]));
  const now = await a.context.cookies();
  await openList(a);
  check("a cookie of the same name for the whole domain changes nothing", now.filter((c) => c.value === "planted").map((c) => c.name).sort().join() === "roundcube_sessauth,roundcube_sessid" && cookies.every((c) => now.some((n) => n.name === c.name && n.value === c.value)) && (await a.page.locator("#layout-sidebar .header .username, #layout-sidebar .header").first().innerText()).includes(infoA), now.map((c) => `${c.name} for ${c.domain}`).join("; "));

  // Writing, with an attachment and an Arabic subject, to the other website.
  await press(a, "#taskmenu a.compose");
  await a.page.locator("#compose-subject").waitFor();
  await idle(a);
  await a.page.locator("#compose_to .recipient-input input").fill(infoB);
  await a.page.locator("#compose_to .recipient-input input").press("Enter");
  await a.page.fill("#compose-subject", subject);
  await a.page.fill("#composebody", `Good morning,\n\nthe offer is attached.\n\n${run}`);
  await a.page.setInputFiles("#uploadformInput", attachment);
  await a.page.locator("#attachment-list li:not(.uploading):not(.loading)", { hasText: attachment.name }).waitFor();
  await shot(a, "write-1440");
  await phone(a, "write-390", "writing a mail");
  await a.page.setViewportSize(at1440);
  await send(a, "a mail with an attachment and an Arabic subject is sent");

  // The other website's owner reads it and answers.
  const b = await person("info@B");
  check("the owner of the other website's mailbox signs in", (await signIn(b, infoB, password("info-b"))) === "in");
  check("and has the mail, its Arabic subject readable", await arrives(b, subject));
  await shot(b, "inbox-1440");
  const mail = await openMail(b, subject);
  check("the mail shows what was written", (await mail.locator("#messagebody").innerText()).includes(run));
  const file = mail.locator("#attachment-list a.filename", { hasText: attachment.name });
  check("and names the attachment", (await file.count()) === 1);
  await shot(b, "mail-1440");
  const href = await file.getAttribute("href");
  const got = await b.page.evaluate(async (url) => {
    const r = await fetch(url);
    return { type: r.headers.get("content-type"), bytes: Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", await r.arrayBuffer()))) };
  }, `${new URL(href, `https://${host}/`)}&_download=1`);
  check("which downloads byte for byte", Buffer.from(got.bytes).toString("hex") === sha256(attachment.buffer), `content type ${got.type}`);
  await press(b, "#toolbar-menu a.reply");
  await b.page.locator("#compose-subject").waitFor();
  await idle(b);
  check("the answer keeps the Arabic subject", (await b.page.locator("#compose-subject").inputValue()).includes(subject));
  check("and is to the one who wrote", (await b.page.locator("#compose_to .recipient-input").innerText()).includes(infoA));
  await b.page.fill("#compose-subject", answer);
  await b.page.locator("#composebody").pressSequentially("Received, thank you.");
  await send(b, "the answer is sent");
  check("the first one gets the answer", await arrives(a, answer));
  await openMail(a, answer);

  // The same pages on a phone, where the list and the mail are screens of their own.
  const small = await person("info@B on a phone", { viewport: at390, hasTouch: true, isMobile: true });
  check("the same mailbox opens on a phone", (await signIn(small, infoB, password("info-b"))) === "in");
  await inboxRow(small, subject).first().waitFor();
  await phone(small, "inbox-390", "the inbox");
  await openMail(small, subject);
  await phone(small, "mail-390", "a mail");
  await small.context.close();

  // Contacts are the one thing webmail keeps itself.
  const friend = `Amina ${run}`;
  await press(a, "#taskmenu a.contacts");
  await a.page.locator("#contacts-table").waitFor({ state: "attached" });
  await press(a, "#toolbar-menu a.create, #layout-content a.create");
  const form = a.page.frameLocator("#contact-frame");
  await form.locator("#ff_firstname").fill("Amina");
  await form.locator("#ff_surname").fill(run);
  await form.locator("[name='_email_home[]'], [name^='_email']").first().fill(`amina-${run}@outside.example.org`);
  await idleFrame(a, "#contact-frame");
  await form.locator("button.submit, button.save").first().click();
  await a.page.locator("#contacts-table", { hasText: friend }).waitFor();
  await shot(a, "contacts-1440");
  await signOut(a);
  check("after signing out the mailbox is closed", (await a.page.goto(`https://${host}/?_task=mail`), await a.page.locator("#rcmloginuser").count()) === 1);
  check("signing in again works", (await signIn(a, infoA, password("info-a"))) === "in");
  // contacts opens the address book and answers the names in it, once the
  // page says how many there are.
  const contacts = async (p) => {
    await p.page.goto(`https://${host}/?_task=addressbook`);
    await p.page.locator("#rcmcountdisplay", { hasText: /\d|no contacts/i }).waitFor();
    return p.page.locator("#contacts-table tbody tr").allInnerTexts().then((names) => names.map((n) => n.trim()));
  };
  let names = await contacts(a);
  check("and the contact is still there", names.length === 1 && names[0].includes(friend), names.join(", ") || "no contact");

  // A person whose browser speaks Arabic.
  const arabic = await person("sales@B in Arabic", { locale: "ar" });
  const direction = () => arabic.page.evaluate(() => ({ dir: getComputedStyle(document.documentElement).direction, lang: document.documentElement.lang }));
  await openSignIn(arabic);
  const page = await direction();
  check("an Arabic browser gets the sign-in page in Arabic", page.lang.startsWith("ar") && /[\u0600-\u06ff]/.test(await arabic.page.locator("#rcmloginsubmit").innerText()), JSON.stringify(page));
  await shot(arabic, "sign-in-arabic-1440");
  check("and signs in", (await signIn(arabic, salesB, password("sales-b"))) === "in");
  const inside = await direction();
  const menu = await arabic.page.locator("#layout-menu").boundingBox();
  check("the mailbox is in Arabic", inside.lang.startsWith("ar") && /[\u0600-\u06ff]/.test(await arabic.page.locator("#mailboxlist li.inbox a").innerText()), JSON.stringify(inside));
  // Roundcube 1.7.7 translates its pages, but its skin has no layout for
  // languages written from right to left. That is said here, not checked;
  // where a page does claim one, its menu must be on that side.
  if (inside.dir === "rtl") check("and runs from right to left, its menu on the right", menu.x > 1000, `the menu is at ${menu.x} px`);
  else console.log("NOTE  its layout runs from left to right: Roundcube's skin has no right-to-left one");
  await shot(arabic, "inbox-arabic-1440");
  await phone(arabic, "inbox-arabic-390", "the Arabic inbox");
  await arabic.context.close();
  guest("mail");

  section("5. The limit on wrong passwords");
  guest("limit");
  const c = await person("a visitor past the limit");
  const refusal = await signIn(c, infoB, password("info-b"));
  console.log(`  the page says: ${refusal}`);
  check("past the limit a person is told so, and when to try again, also with the right password", refusal !== "in" && refusal !== wrong && /\b(minutes?|hours?|later|tomorrow)\b/i.test(refusal), refusal);
  await shot(c, "limit-1440");
  check("who is signed in already goes on", (await b.page.goto(`https://${host}/?_task=mail`), await b.page.locator("#messagelist").count()) === 1);
  guest("rewind");
  check("once the time has passed the right password works again", (await signIn(c, infoB, password("info-b"))) === "in");
  await c.context.close();

  section("6. The mail server's certificate");
  guest("certificate");
  const d = await person("after the new certificate");
  check("the browser is shown the new one and signs in", (await signIn(d, infoB, password("info-b"))) === "in");
  await d.context.close();
  guest("foreign");
  const e = await person("with another certificate");
  const closed = await signIn(e, infoB, password("info-b"));
  console.log(`  the page says: ${closed}`);
  check("webmail that does not know the mail server says that it cannot reach it", /(mail|imap|storage) server/i.test(closed) && closed !== wrong && closed !== refusal, closed);
  await shot(e, "mail-server-unknown-1440");
  guest("own");
  check("with the mail server's own certificate it signs in again", (await signIn(e, infoB, password("info-b"))) === "in");
  await e.context.close();

  section("7. A mailbox deleted, and made again by another person");
  guest("clean");
  names = await contacts(a);
  check("before that the first owner is signed in and sees the contact", names.some((n) => n.includes(friend)), names.join(", "));
  // The same session in another window, which asks for nothing until later.
  const late = await person("the first owner, later");
  await late.context.addCookies(await a.context.cookies());
  names = await contacts(late);
  check("in another window with the same session too", names.some((n) => n.includes(friend)), names.join(", "));
  guest("delete");
  await a.page.goto(`https://${host}/?_task=addressbook`);
  check("the open session ended with the mailbox", (await a.page.locator("#rcmloginuser").count()) === 1 && !(await a.page.content()).includes(friend));
  guest("again");
  const old = await signIn(a, infoA, password("info-a"));
  check("the old password does not open the new mailbox", old === wrong, old);
  const next = await person("the next owner");
  check("the new one does", (await signIn(next, infoA, password("again"))) === "in");
  await openList(next);
  check("no mail of the first owner is there", (await next.page.locator("#messagelist tr.message").count()) === 0 && /empty/i.test(await next.page.locator("#rcmcountdisplay").innerText()));
  names = await contacts(next);
  check("nor a contact", names.length === 0, names.join(", "));
  await shot(next, "next-owner-contacts-1440");
  guest("late");
  await late.page.goto(`https://${host}/?_task=addressbook`);
  check("the first owner's session does not become the next one's", (await late.page.locator("#rcmloginuser").count()) === 1);
  await late.context.close();
  names = await contacts(next);
  check("who stays signed in", names.length === 0 && (await next.page.locator("#rcmloginuser").count()) === 0, names.join(", "));
  await a.context.close();
  await b.context.close();
  await next.context.close();
} catch (error) {
  // The rest was not proved; the pictures so far and the reason are.
  check("the browser's steps ran to their end", false, String(error).split("\n").slice(0, 3).join(" "));
  const open = browser.contexts().flatMap((c) => c.pages());
  for (const [i, page] of open.entries()) await page.screenshot({ path: join(outDir, `stopped-${i + 1}.png`) }).catch(() => {});
}

section("What the pages asked for");
// One answer and one line in the console for each refusal a check asked for.
const left = { answer: refusals, console: refusals };
const unexpected = trouble.filter((t) => !(isRefusal(t) && left[t.kind]-- > 0));
for (const t of unexpected.slice(0, 20)) console.log(`  ${t.who}: ${t.kind} ${t.status || ""} ${t.path} ${t.text ?? ""}`);
console.log(`  ${asked} requests to https://${host}/, ${refusals} sign-ins refused on purpose`);
check("every request of every page went to the mail host", asked > 100 && elsewhere.size === 0, `also to ${[...elsewhere].join(", ") || "nowhere"}, ${asked} requests in all`);
check("no other error in a console, no script error and no failed request", unexpected.length === 0, `${unexpected.length} of them`);

await browser.close();
console.log(failed ? `${failed} browser check(s) failed.` : "Every browser check passed.");
process.exit(failed ? 1 : 0);
