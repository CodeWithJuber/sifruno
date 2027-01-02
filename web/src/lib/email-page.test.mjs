// The Email page's words (lib/email-page.ts), the code its facts rest on,
// its place in the menu (shell/pages.ts) and in search (shell/palette.ts):
// a customer's view and an admin's, with the host's contact set, empty,
// still loading or not read. Synthetic data only.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const repo = (path) => readFileSync(new URL(`../../../${path}`, import.meta.url), "utf8");
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const yourHostURL = moduleURL(read("./your-host.ts"));
const email = await import(moduleURL(read("./email-page.ts").replace('"./your-host"', JSON.stringify(yourHostURL))));
const pages = await import(moduleURL(noIcons(read("../shell/pages.ts"))));
const toolsURL = moduleURL(noIcons(read("../shell/tools.ts")));
const palette = await import(moduleURL(read("../shell/palette.ts").replace('"./tools"', JSON.stringify(toolsURL))));
const hostContact = await import(moduleURL(read("./host-contact.ts")));
const table = JSON.parse(read("./customer-routes.json"));

const text = (page) => email.emailSentences(page).join("\n");
const empty = { known: true, reachable: false };
const named = { known: true, name: "HostLelo", reachable: true };
const unknown = { known: false };

test("a restricted session reads the customer's view, an admin the host's", () => {
  assert.equal(email.emailViewFor(true), "customer");
  assert.equal(email.emailViewFor(false), "admin");
  assert.equal(email.emailPage("customer", empty).view, "customer");
  assert.equal(email.emailPage("admin", empty).view, "admin");
});

test("the customer's view: where email lives, what to check in DNS first, website email, who to ask", () => {
  const page = email.emailPage("customer", named);
  assert.deepEqual(page.sections.map((s) => s.heading), ["What this panel does for email", "Before you point your domain here", "Email sent by your website", "Who to ask"]);
  const all = text(page);
  assert.match(all, /stay where they are now: with your email provider, or with your old host/);
  // A1: the MX record is checked before the website's records change, and nothing promises mail keeps arriving.
  assert.match(all, /Before you change anything, look at your domain's MX record/);
  assert.match(all, /If it names your domain itself \(such as example\.com\), or a name that is an alias \(CNAME\) of it, first give your mail server a name of its own/);
  assert.match(all, /Point the MX record at that name\. Only then change the website's records\./);
  // A name email programs use that is an alias of the domain follows it too.
  assert.match(all, /such as mail\.example\.com, webmail\.example\.com or autodiscover\.example\.com, can be aliases \(CNAME\) of your domain as well\. An alias follows your domain to this server, so change each one you use to an A record/);
  assert.match(email.emailSentences(email.emailPage("admin", named)).join("\n"), /such as mail or webmail, follows the domain too when it is an alias \(CNAME\) of it; it needs an A record with the mail server's address instead\./);
  assert.match(read("../MoveWebsite.tsx"), /follows the domain here as well when it is an alias \(CNAME\) of it: give it an A record with that address instead\./);
  assert.match(all, /SPF record .* that says a or mx/);
  assert.match(all, /cannot tell you whether your email keeps arriving/);
  assert.doesNotMatch(all, /Change only that record|needs one DNS record|leave (the )?MX/i);
  // A2: www and AAAA, not "one record". Websites are served over IPv4 only
  // (the DNS card says the same), so an AAAA record is removed, never
  // pointed here.
  assert.match(all, /the A record of www when your website uses it/);
  const dnsA = page.sections.find((s) => s.id === "email-dns").blocks.find((b) => b.testId === "email-dns-a");
  assert.equal(dnsA.text, "Pointing your website here means changing your domain's A record to this server's address, and the A record of www when your website uses it. If the domain has AAAA records (IPv6), remove them, because this server serves websites over IPv4 only.");
  assert.doesNotMatch(all, /point here too|need to point here/);
  // A3: mailboxes on an old host end with that account.
  assert.match(all, /If your mailboxes are with your old host, they end when that hosting account is closed\. Move them to an email provider before then/);
  // Website email: WordPress and other PHP websites.
  assert.match(all, /WordPress: add an SMTP plugin/);
  assert.match(all, /Another PHP website: set its mail settings, or its mail library, to send through that SMTP server/);
  // The host by name, and a place for its own contact lines.
  assert.match(all, /contact HostLelo \(your host\)\./);
  assert.ok(page.sections.find((s) => s.id === "email-ask").blocks.some((b) => b.kind === "contact"));
  // A customer is never sent to an admin's screen.
  assert.ok(page.sections.every((s) => s.blocks.every((b) => b.kind !== "link")));
  assert.doesNotMatch(all, /Settings|Customers|installer|webhook/);
});

test("an empty contact is said only after a read found it empty (A4)", () => {
  // Read, and empty: said, with the generic words or the name.
  const generic = email.emailPage("customer", empty);
  assert.ok(!generic.sections.find((s) => s.id === "email-ask").blocks.some((b) => b.kind === "contact"), "no empty contact box");
  assert.match(text(generic), /The panel has no email address, phone number or support page for your host\./);
  assert.match(text(email.emailPage("customer", { known: true, name: "HostLelo", reachable: false })), /HostLelo \(your host\) has not put an email address, phone number or support page in the panel\./);
  assert.match(text(email.emailPage("admin", empty)), /Settings, Your business is empty/);
  // Loading, or the read failed: nothing about whether one is set.
  for (const state of ["loading", "failed"]) {
    const facts = email.hostFactsOf({ state });
    assert.deepEqual(facts, { known: false }, state);
    const customer = email.emailPage("customer", facts);
    const words = text(customer);
    assert.match(words, /About this panel and your website: contact your host\./, state);
    assert.doesNotMatch(words, /has no email address|has not put|Use the contact details you were given/, state);
    assert.ok(!customer.sections.find((s) => s.id === "email-ask").blocks.some((b) => b.kind === "contact"), state);
    const admin = text(email.emailPage("admin", facts));
    assert.doesNotMatch(admin, /is empty|has none|no way to reach you/, state);
    assert.match(admin, /with what Settings, Your business holds/, state);
  }
  // A read: from what contactView passed.
  const view = hostContact.contactView({ name: "HostLelo", email: "support@example.com", phone: "", url: "" });
  assert.deepEqual(email.hostFactsOf({ state: "read", view }), { known: true, name: "HostLelo", reachable: true });
  assert.deepEqual(email.hostFactsOf({ state: "read", view: hostContact.contactView({ name: "", email: "", phone: "", url: "" }) }), { known: true, name: undefined, reachable: false });
  // A stored value that fails the server's checks is not a way to reach the host.
  assert.deepEqual(email.hostFactsOf({ state: "read", view: hostContact.contactView({ name: "", email: "not an address", phone: "", url: "" }) }), { known: true, name: undefined, reachable: false });
});

test("the admin's view: the server's side, the DNS trap, what customers see, what a move leaves out", () => {
  const page = email.emailPage("admin", empty);
  assert.deepEqual(page.sections.map((s) => s.heading), ["What this server does for email", "Before a domain points here", "What your customers see", "What a move leaves out"]);
  const all = text(page);
  assert.match(page.lead.text, /^To host email here, run install\.sh again on the server, as root, with --email --mail-host NAME\./);
  assert.match(email.emailPage("customer", empty).lead.text, /^Your host can turn email hosting on for this server\./);
  assert.match(all, /Without --email, the installer sets up no mail server and opens no mail port\. When firewalld runs and you did not choose --no-firewall/);
  assert.match(all, /otherwise it opens nothing/);
  assert.match(all, /The panel itself sends email only for its alerts, through an account you give it, and never to your customers\./);
  assert.match(all, /older cPanel-compatible API \(WHM API 1\), for admins only/);
  assert.match(all, /the MX record names the domain itself and SPF says \+a \+mx/);
  assert.match(all, /one database \(the one WordPress names, or one you type in\)/);
  assert.match(all, /If that server also runs the domain's DNS, move the DNS first/);
  for (const left of ["mail folder", "email forwarders and autoresponders", "mailing lists", "email, DNS and FTP accounts"]) assert.ok(all.includes(left), left);
  // Links go to Settings' own sections, by the ids that page gives them.
  const links = page.sections.flatMap((s) => s.blocks.filter((b) => b.kind === "link"));
  assert.deepEqual(links.map((l) => `${l.to}#${l.hash}`), ["/settings#alerts", "/settings#your-business"]);
  assert.match(read("../shell/Alerts.tsx"), /<section id="alerts"/);
  assert.match(read("../shell/HostContact.tsx"), /<section id="your-business"/);
  assert.match(text(email.emailPage("admin", named)), /They are told to contact HostLelo \(your host\), with the contact details from Settings, Your business\./);
  assert.match(text(email.emailPage("admin", { known: true, name: "HostLelo", reachable: false })), /no email address, phone number or support page/);
});

test("no sentence promises mail, a date or a control the panel does not have", () => {
  for (const view of ["customer", "admin"]) for (const host of [empty, named, unknown]) {
    const all = text(email.emailPage(view, host));
    assert.doesNotMatch(all, /\b(coming soon|soon|next (month|release|version)|20\d\d|will (be|host|send|create|keep))\b/i, view);
    assert.doesNotMatch(all, /\b(click|press|button|create a mailbox|add a mailbox)\b/i, view);
    assert.doesNotMatch(all, /keeps? (your )?(e)?mail (working|arriving)/i, view);
    assert.doesNotMatch(all, /\b(Roundcube|Horde|SquirrelMail|Exim|Dovecot|Postfix)\b/);
  }
});

// ---- The code the facts rest on -----------------------------------------------------

test("without --email the installer sets up no mail server and opens only web ports, and only while firewalld runs", () => {
  const install = repo("scripts/install/install.sh");
  const packages = /readonly PACKAGES=\(([\s\S]*?)\)/.exec(install)?.[1].split(/\s+/).filter(Boolean) ?? [];
  assert.ok(packages.includes("openlitespeed") && packages.length > 10, "PACKAGES was read");
  for (const name of packages) assert.doesNotMatch(name, /postfix|exim|sendmail|dovecot|opensmtpd|msmtp|ssmtp|stalwart|cyrus|courier/, name);
  // The mail ports are opened only with --email, on lines that test for it.
  const wanted = (/firewall_wanted\(\) \{([\s\S]*?)\n\}/.exec(install)?.[1] ?? "").split("\n").filter((line) => !/\$\{?(EMAIL|MAIL_HOST)\b/.test(line)).join("\n");
  assert.match(wanted, /printf 'service http\\nservice https\\n'/);
  assert.match(wanted, /\[ -z "\$PANEL_HOST" \] \|\| printf 'port %s\/tcp\\n' "\$\{PANEL_HTTPS_LISTEN##\*:\}"/);
  // DNS (TCP and UDP 53, no mail port) only with --dns, which hosts DNS zones.
  assert.match(wanted, /\[ "\$DNS" = no \] \|\| printf 'service dns\\n'/);
  assert.equal((wanted.match(/printf/g) ?? []).length, 3, "nothing else is opened");
  assert.match(install, /^readonly MAIL_PORTS=\(25 465 587 993\)$/m);
  assert.match(install, /\n  \[ "\$EMAIL" = no \] \|\| printf 'port %s\/tcp\\n' "\$\{MAIL_PORTS\[@\]\}"\n\}/);
  // step_firewall returns before opening anything when firewalld does not run, and runs only without --no-firewall.
  assert.match(install, /if ! systemctl is-active --quiet firewalld; then\n\s+FIREWALL_STATE=off[\s\S]{0,120}return 0/);
  assert.match(install, /if \[ "\$FIREWALL" = yes \]; then\n\s+step "[^"]*" step_firewall/);
});

test("the panel's own email is alerts, setup links, disk space, cron jobs, malware found, customers' requests and forgotten passwords: only internal/outmail uses net/smtp", () => {
  const root = new URL("../../../", import.meta.url);
  const goFiles = ["internal", "cmd"].flatMap((dir) => readdirSync(new URL(`${dir}/`, root), { recursive: true }).filter((f) => f.endsWith(".go")).map((f) => `${dir}/${f}`));
  assert.ok(goFiles.length > 100, "the Go files were read");
  for (const file of goFiles) if (!file.startsWith("internal/outmail/")) assert.ok(!repo(file).includes('"net/smtp"'), file);
  const senders = goFiles.filter((f) => !f.endsWith("_test.go") && !f.startsWith("internal/outmail/") && repo(f).includes("outmail.Message{"));
  assert.deepEqual(senders.sort(), ["internal/alerts/email.go", "internal/api/outgoing_email.go", "internal/cronmail/sender.go", "internal/customerrequests/mail.go", "internal/customerrequests/resellers.go", "internal/malwareweekly/weekly.go", "internal/resetmail/sender.go", "internal/spacemail/sender.go"]);
});

test("what each kind of move leaves out, and what a cPanel zone does with MX", () => {
  const migrate = repo("internal/hostaccounts/migrate.go");
  const excludes = /var migrateExcludes = \[\]string\{([\s\S]*?)\}/.exec(migrate)?.[1] ?? "";
  assert.ok(excludes.includes('"/mail/"') && excludes.includes('"/etc/"'), "a cPanel server's mail folder and settings stay");
  const cpmove = repo("internal/cpmove/read.go");
  for (const line of ["Email accounts and their mail stay with the old host", "Email forwarders and autoresponders are not carried.", "Mailing lists are not carried."]) assert.ok(cpmove.includes(line), line);
  assert.match(text(email.emailPage("admin", empty)), /the Email page of a website that came from a cPanel server can move its email too/);
  assert.match(cpmove, /rd\.meta\["cron\/"\+rd\.user\]/, "a backup file's cron jobs are read");
  assert.ok(repo("internal/hostaccounts/migrate_server.go").includes("Email, DNS and FTP accounts stay on the old server; this moves the website's files, its database and its jobs."));
  assert.match(read("./site-backups-api.ts"), /"Email accounts and mail: this file holds none/);
  // The cPanel-style default zone: MX at the domain itself, SPF +a +mx.
  const zone = repo("internal/dnshost/zone.go");
  assert.match(zone, /\{Name: "@", Type: "MX", Value: "0 " \+ d \+ "\."\}/);
  assert.match(zone, /v=spf1 \+a \+mx ~all/);
  // Cutover: www as a second record.
  const wizard = repo("internal/wizard/migrate.go");
  assert.match(wizard, /Name: "www\." \+ job\.Domain/);
  // IPv4 only: the web server's listeners on 80 and 443 are "*", which binds
  // IPv4 only, so an AAAA record cannot reach a website here.
  const web = repo("internal/hostaccounts/web.go");
  assert.match(web, /\{Name: "http", Address: "\*", Port: 80\}/);
  assert.match(web, /\{Name: "https", Address: "\*", Port: 443, Secure: true/);
  // The move's own Cutover step asks for the MX check first.
  const moveScreen = read("../MoveWebsite.tsx");
  assert.ok(moveScreen.indexOf('data-testid="move-dns-mail"') < moveScreen.indexOf("change these records:"), "the MX check comes before the records");
  assert.ok(!moveScreen.includes("Leave the MX and other email records as they are"));
  // The WHM-compatible API's email calls are admin-only.
  assert.equal(table["/json-api/"], "adminOnly");
  assert.match(repo("cmd/sifruno/main.go"), /whmServer\.SetMailService\(&mailhost\.LocalService\{/);
});

// ---- Menu and search ------------------------------------------------------------------

test("Email is a page of each website's panel; its address without a website is open to all, in nobody's menu", () => {
  const page = pages.pageById("email");
  assert.equal(page.label, "Email");
  assert.equal(page.path, "/email");
  assert.ok(pages.customerPage(page));
  // docs/ux-workflows.md: a website's email is in its own panel.
  const own = pages.pageById("site-email");
  assert.deepEqual([own.label, own.path], ["Email", "/websites/sites/$accountId/email"]);
  for (const role of ["admin", "customer", "reseller"]) assert.ok(pages.opensFor(own, role), role);
  for (const role of ["admin", "customer", "reseller"]) assert.ok(!pages.sidebarMenu(role).main.some((p) => p.id === "email"), role);
  assert.ok(pages.visiblePages("admin").some((p) => p.id === "email"), "open to an admin by its address and search");
  assert.match(read("../shell/views.tsx"), /\["email", "Where customers' email lives, and what this panel does for it"\]/);
  for (const route of page.needs) assert.ok(table[route] && table[route] !== "adminOnly", route);
  for (const word of ["back", "cpanel", "disk", "passkey"]) assert.ok(!`${page.label} ${page.keywords}`.toLowerCase().includes(word), word);
});

test("search: what an admin and a customer get first for email words", () => {
  const first = (role, query) => {
    const groups = palette.paletteGroups({ pages: pages.visiblePages(role), placeLabel: (p) => pages.pagePlace(p, role), admin: role === "admin", signedIn: true, theme: "light", websites: [], services: [], query });
    return groups.flatMap((g) => g.items).find((c) => palette.paletteMatch(c.search, query));
  };
  // The admin's own settings stay first for their words.
  assert.equal(first("admin", "email")?.label, "Settings › Your business");
  assert.equal(first("admin", "support email")?.label, "Settings › Your business");
  assert.equal(first("admin", "alerts")?.label, "Settings › Alerts");
  assert.equal(first("admin", "webhook")?.label, "Settings › Alerts");
  // The page is still found by an admin.
  assert.equal(first("admin", "mailbox")?.to, "/email");
  assert.equal(first("admin", "webmail")?.to, "/email");
  // A customer's "email" opens the page.
  assert.equal(first("customer", "email")?.to, "/email");
  assert.equal(first("customer", "mx")?.to, "/email");
});

test("a website whose email is off keeps the section the DNS help links to", () => {
  const page = read("../Email.tsx");
  assert.match(page, /!email\.hosted && <Explaining only=\{viewer\.restricted \? "email-dns" : "email-dns-admin"\} \/>/);
  const ids = (view) => email.emailPage(view, { known: false }).sections.map((s) => s.id);
  assert.ok(ids("customer").includes("email-dns") && ids("admin").includes("email-dns-admin"));
});
