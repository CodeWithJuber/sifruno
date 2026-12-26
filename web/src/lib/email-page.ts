// The Email page's words: what this panel does for email today, where a
// customer's email lives, what to check in DNS before pointing a website
// here, and who to ask. These are the words of a server that hosts no email
// (installed without --email), so the page only explains and has no control;
// with email hosting, Email.tsx shows the website's mailboxes instead. One page for both roles: a customer (or an
// admin viewing as one) reads the customer's view, an admin the host's side
// of the same facts. Pure, so node tests check the words without a browser
// (email-page.test.mjs, which also reads the code the facts rest on).
//
// Every sentence here is meant to be true of this version's code. Where a
// sentence rests on the code, the comment above it names the place:
// - hosting email: install.sh --email --mail-host NAME, without which the
//   broker answers that email is off; the WHM-compatible API's email calls
//   (internal/mailhost, wired in cmd/sifruno/main.go) are admin-only and
//   write the panel's own files;
// - no mail server: scripts/install/install.sh's PACKAGES has none; its
//   firewall step opens firewall_wanted (http, https and, with
//   --panel-host, the panel's port) only while firewalld runs and
//   --no-firewall was not given;
// - the panel's own email is its alerts, through an account the admin gives
//   it: only internal/outmail uses net/smtp, and internal/alerts is its
//   only user besides the test message;
// - pointing a website here: an A record per domain
//   (components/dns-help.tsx), and at Cutover www too
//   (internal/wizard/migrate.go). Websites are served over IPv4 only (the
//   web server's listeners on 80 and 443 are "*", which binds IPv4 only:
//   internal/hostaccounts/web.go; why at the top of lib/dns-help.ts), so an
//   AAAA record is removed, never pointed here; a cPanel-style zone has its
//   MX at the domain itself and SPF "+a +mx" (internal/dnshost/zone.go
//   NewDefaultZone), so pointing the domain here can carry its mail along;
// - what a move carries and leaves out: internal/hostaccounts/migrate.go (a
//   cPanel server), internal/cpmove/read.go (a cPanel backup file),
//   internal/hostaccounts/migrate_server.go (another server), and
//   lib/site-backups-api.ts exportLeaves (a website's own download).

import { hostLabel, hostLabelStart } from "./your-host";

export type EmailView = "customer" | "admin";

// One piece of a section, in reading order. "contact" is where the host's
// own lines go (shell/HostContact.tsx HostContactLines); "link" is a link
// to a panel page, with a hash for one of its sections.
export type EmailBlock =
  | { kind: "p"; text: string; testId?: string }
  | { kind: "list"; lead: string; items: readonly string[]; testId?: string }
  | { kind: "contact" }
  | { kind: "link"; text: string; to: string; hash?: string; testId?: string };

export interface EmailSection { id: string; heading: string; blocks: readonly EmailBlock[] }

export interface EmailPage { view: EmailView; lead: { title: string; text: string }; sections: readonly EmailSection[] }

// What the page knows about the host's contact (Settings, Your business).
// known: false while it is being read and when the read failed; then the
// page says nothing about whether one is set. Otherwise its name when set,
// and whether it has a way to reach the host (an email address, a phone
// number or a support page).
export type HostFacts = { known: false } | { known: true; name?: string; reachable: boolean };

// The host's record as the page has it: still loading, the read failed, or
// read, with the parts that pass the server's checks (host-contact.ts
// contactView).
export interface ContactParts { name?: string; email?: unknown; phone?: unknown; url?: unknown }
export type ContactRead<V extends ContactParts = ContactParts> =
  | { state: "loading" }
  | { state: "failed" }
  | { state: "read"; view: V };

export function hostFactsOf(read: ContactRead): HostFacts {
  if (read.state !== "read") return { known: false };
  const v = read.view;
  return { known: true, name: v.name, reachable: Boolean(v.email || v.phone || v.url) };
}

// The page's view: a restricted session (a customer's, or an admin's while
// viewing as one) reads the customer's view.
export function emailViewFor(restricted: boolean): EmailView {
  return restricted ? "customer" : "admin";
}

const nameOf = (host: HostFacts) => (host.known ? host.name : undefined);

// ---- Email a website sends ----------------------------------------------------------

// A website's own email, such as WordPress's password reset. The panel sets
// up no way to send it, also where the server hosts email (PHP's mail() has
// no server to hand it to; delivery was not checked), so it may not arrive;
// it arrives when the website sends it through a mailbox's SMTP server,
// whoever hosts that mailbox. The Email page says so in full,
// in its section named here; a WordPress website's Overview and New
// website say it short with the same sentences (website-email.ts), so the
// copies cannot disagree. A customer is told the step to take, an admin
// what to tell customers.
export const websiteEmail: Record<EmailView, { notSent: string; step: string; section: string }> = {
  customer: {
    notSent: "This panel does not set up a way for your website to send email, so it may not arrive.",
    step: "To send it reliably, send it through the SMTP server your mailbox is on.",
    section: "email-website",
  },
  admin: {
    notSent: "Sifruno does not set up a way for websites to send email, so it may not arrive.",
    step: "Tell customers to send it through the SMTP server their mailbox is on: their Email page says how.",
    section: "email-server",
  },
};

// ---- A customer's view --------------------------------------------------------------

function whoToAsk(host: HostFacts): EmailBlock[] {
  const mailbox: EmailBlock = { kind: "p", text: "About your mailboxes, a lost email or an email password: ask your email provider, or your old host while your email is still there.", testId: "email-ask-provider" };
  const dns: EmailBlock = { kind: "p", text: "About your domain's DNS records: ask whoever manages your domain's DNS, often the company you registered the domain with.", testId: "email-ask-dns" };
  const panel: EmailBlock = { kind: "p", text: `About this panel and your website: contact ${hostLabel(nameOf(host))}.`, testId: "email-ask-host" };
  if (!host.known) return [mailbox, dns, panel];
  if (host.reachable) return [mailbox, dns, panel, { kind: "contact" }];
  // Read, and nothing to reach the host by: the same words as a website's
  // Backups tab.
  const none = host.name
    ? `${hostLabelStart(host.name)} has not put an email address, phone number or support page in the panel.`
    : "The panel has no email address, phone number or support page for your host.";
  return [mailbox, dns, panel, { kind: "p", text: `${none} Use the contact details you were given with your login.`, testId: "email-no-contact" }];
}

function customerPage(host: HostFacts): EmailPage {
  return {
    view: "customer",
    lead: {
      title: "This panel does not handle email",
      text: "Your host can turn email hosting on for this server. Until then your mailboxes and the mail in them stay where they are now: with your email provider, or with your old host. Moving your website here does not move them, but changing your domain's DNS can change where new email goes. Check it first, as below.",
    },
    sections: [
      {
        id: "email-here",
        heading: "What this panel does for email",
        blocks: [
          { kind: "p", text: "This panel does not create mailboxes, forwarders or webmail, and it has no email settings to change.", testId: "email-no-mailboxes" },
          { kind: "p", text: "You read and send email where you do today, with the same addresses and passwords.", testId: "email-keep-using" },
          { kind: "p", text: `If your mailboxes are with your old host, they end when that hosting account is closed. Move them to an email provider before then, and ask your old host, or ${hostLabel(nameOf(host))} if they moved your website, when it closes.`, testId: "email-old-host-closes" },
        ],
      },
      {
        id: "email-dns",
        heading: "Before you point your domain here",
        blocks: [
          // dns-help.tsx (one A record per domain); migrate.go (www); web.go
          // (IPv4 only, so AAAA records go).
          { kind: "p", text: "Pointing your website here means changing your domain's A record to this server's address, and the A record of www when your website uses it. If the domain has AAAA records (IPv6), remove them, because this server serves websites over IPv4 only.", testId: "email-dns-a" },
          // zone.go NewDefaultZone: MX "0 <domain>.", SPF "+a +mx".
          { kind: "p", text: "That change can also send your email here, because a domain's email record often names the domain itself. This server takes mail only for a website whose email is on here; otherwise mail sent to you would not arrive.", testId: "email-dns-risk" },
          { kind: "list", lead: "Before you change anything, look at your domain's MX record, or ask whoever manages your DNS to:", items: [
            "If the MX record names your email provider's own server (a name ending in your provider's domain), leave it as it is.",
            "If it names your domain itself (such as example.com), or a name that is an alias (CNAME) of it, first give your mail server a name of its own: for example mail.example.com, with an A record holding the address of the server your email is on now. Point the MX record at that name. Only then change the website's records.",
            "If your domain has an SPF record (a TXT record starting with v=spf1) that says a or mx, it trusts the servers those records name. After the change, those include this server, so ask your email provider what the SPF record should say.",
            // General DNS: an alias (CNAME) of the domain resolves to wherever the domain points.
            "Names your email programs or webmail use, such as mail.example.com, webmail.example.com or autodiscover.example.com, can be aliases (CNAME) of your domain as well. An alias follows your domain to this server, so change each one you use to an A record holding the address of the server your email is on now.",
            "Leave the other email records as they are, such as DKIM and DMARC (TXT records).",
          ], testId: "email-dns-check" },
          { kind: "p", text: "This page cannot see your DNS, so it cannot tell you whether your email keeps arriving. If you are unsure, send this section to whoever manages your DNS, or ask your email provider.", testId: "email-dns-unsure" },
          { kind: "p", text: "If you move your domain's DNS to another company, copy the MX and TXT records across first.", testId: "email-dns-move" },
        ],
      },
      {
        id: websiteEmail.customer.section,
        heading: "Email sent by your website",
        blocks: [
          { kind: "p", text: "A website sends email of its own: a contact form's messages, or WordPress's password reset.", testId: "email-website-sends" },
          // install.sh sets up no mail server; delivery was not checked.
          { kind: "p", text: `${websiteEmail.customer.notSent} Nothing on this panel shows whether it did.`, testId: "email-website-not-set-up" },
          { kind: "list", lead: `${websiteEmail.customer.step} Your provider gives you the server's name, its port and a login.`, items: [
            "WordPress: add an SMTP plugin and enter those details in it.",
            "Another PHP website: set its mail settings, or its mail library, to send through that SMTP server. Whoever built the website can do this.",
          ], testId: "email-website-smtp" },
        ],
      },
      { id: "email-ask", heading: "Who to ask", blocks: whoToAsk(host) },
    ],
  };
}

// ---- An admin's view ----------------------------------------------------------------

function customersSee(host: HostFacts): string {
  // Not read, or the read failed: say nothing about whether it is set.
  if (!host.known) return "They are told to contact you, with what Settings, Your business holds: your name, and your email address, phone number or support page where you set them.";
  if (host.reachable) return `They are told to contact ${hostLabel(host.name)}, with the contact details from Settings, Your business.`;
  if (host.name) return `They see ${hostLabel(host.name)}, but no email address, phone number or support page: Settings, Your business has none.`;
  return "They are told to contact “your host”, with no name and no way to reach you: Settings, Your business is empty.";
}

function adminPage(host: HostFacts): EmailPage {
  return {
    view: "admin",
    lead: {
      title: "This server does not host email",
      text: "To host email here, run install.sh again on the server, as root, with --email --mail-host NAME. Until then your customers' mailboxes stay with their email provider or their old host. Moving a website here leaves them there, but pointing a domain here can send its new email to this server, which receives none.",
    },
    sections: [
      {
        id: websiteEmail.admin.section,
        heading: "What this server does for email",
        blocks: [
          { kind: "p", text: "The panel's screens do not create mailboxes, forwarders or webmail, and have no email settings.", testId: "email-no-mailboxes" },
          // main.go: the WHM API server with mailhost; customer-routes.json: /json-api/ adminOnly.
          { kind: "p", text: "The older cPanel-compatible API (WHM API 1), for admins only, still answers its email calls and keeps what they create in the panel's own files. Nothing connects them to a mail server, so a mailbox made that way receives no mail.", testId: "email-whm-api" },
          // install.sh: PACKAGES, firewall_wanted, step_firewall.
          { kind: "p", text: "Without --email, the installer sets up no mail server and opens no mail port. When firewalld runs and you did not choose --no-firewall, it opens HTTP and HTTPS, the panel's port when you gave a panel host name, and DNS (port 53) when you chose --dns; otherwise it opens nothing.", testId: "email-no-server" },
          // internal/outmail, used by internal/alerts/email.go.
          { kind: "p", text: "The panel itself sends email only for its alerts, through an account you give it, and never to your customers. Alerts can also go to a webhook.", testId: "email-panel-sends-none" },
          { kind: "link", text: "Alerts in Settings", to: "/settings", hash: "alerts", testId: "email-link-alerts" },
          { kind: "p", text: `Websites send email of their own, such as a WordPress password reset. ${websiteEmail.admin.notSent} ${websiteEmail.admin.step}`, testId: "email-website-admin" },
        ],
      },
      {
        id: "email-dns-admin",
        heading: "Before a domain points here",
        blocks: [
          // zone.go NewDefaultZone.
          { kind: "p", text: "In a zone made the cPanel way, the MX record names the domain itself and SPF says +a +mx. Point that domain's A record here and its incoming email follows it to this server, which takes it only once email is on for the website.", testId: "email-dns-cpanel-zone" },
          { kind: "p", text: "So before a domain points here, check where its MX record goes. If it names the domain, or an alias of it, give the mail server a name of its own with an A record holding the mail server's address, point the MX record at that name, and check SPF with whoever runs the mail. A name email programs use, such as mail or webmail, follows the domain too when it is an alias (CNAME) of it; it needs an A record with the mail server's address instead.", testId: "email-dns-admin-check" },
        ],
      },
      {
        id: "email-customers",
        heading: "What your customers see",
        blocks: [
          { kind: "list", lead: "Customers have Email in their menu. It tells them:", items: [
            "their mailboxes and mail stay with their email provider or old host, and mailboxes on an old host end when that account is closed;",
            "to check where their MX record points before they change the website's records, and to give mail a name of its own first when it points at the domain;",
            "that this panel does not set up a way for their website to send email, and how to send it through their provider;",
            "who to ask: their email provider about mailboxes, whoever manages their DNS about records, and you about the panel.",
          ], testId: "email-customers-told" },
          { kind: "p", text: customersSee(host), testId: "email-customers-contact" },
          { kind: "link", text: "Your business in Settings", to: "/settings", hash: "your-business", testId: "email-link-business" },
        ],
      },
      {
        id: "email-move",
        heading: "What a move leaves out",
        blocks: [
          { kind: "list", lead: "A move copies the website. Its email is not part of that:", items: [
            // internal/hostaccounts/migrate.go migrateExcludes: /mail/ and /etc/.
            "from a cPanel server, it copies the website's files, database and cron jobs; the account's mail folder and its email settings stay on the old server;",
            // internal/cpmove/read.go, the "mail" parts a backup file names.
            "from a cPanel backup file, it copies the website's files, databases and cron jobs; email accounts and their mail, email forwarders and autoresponders, and mailing lists are not carried;",
            // internal/hostaccounts/migrate_server.go: one database, the folder owner's cron jobs.
            "from another Linux server, it copies the website's files, one database (the one WordPress names, or one you type in) and its cron jobs; email, DNS and FTP accounts stay on the old server.",
          ], testId: "email-move-left" },
          // email/MailMoveCard.tsx, on a hosted website's Email page.
          { kind: "p", text: "Once this server hosts email, the Email page of a website that came from a cPanel server can move its email too: the mailboxes and forwarders, the old mail and then the domain's new mail. That takes the old server's WHM login for root, or root SSH access to it.", testId: "email-move-bring" },
          // MoveWebsite.tsx, "Point the domain at this server".
          { kind: "p", text: "At Cutover, the move asks you to check the domain's MX record before you change its records.", testId: "email-move-cutover" },
          { kind: "p", text: "Before you turn the old server off, make sure each customer's email has a home here or elsewhere: email kept on that server stops with it. If that server also runs the domain's DNS, move the DNS first, with its MX and TXT records.", testId: "email-move-old-server" },
          // lib/site-backups-api.ts exportLeaves.
          { kind: "p", text: "A website downloaded as a cPanel backup file holds no email accounts or mail either.", testId: "email-move-export" },
        ],
      },
    ],
  };
}

export function emailPage(view: EmailView, host: HostFacts): EmailPage {
  return view === "customer" ? customerPage(host) : adminPage(host);
}

// Every sentence the page shows, for the tests and the browser proof.
export function emailSentences(page: EmailPage): string[] {
  const out = [page.lead.title, page.lead.text];
  for (const section of page.sections) {
    out.push(section.heading);
    for (const block of section.blocks) {
      if (block.kind === "p") out.push(block.text);
      else if (block.kind === "list") out.push(block.lead, ...block.items);
      else if (block.kind === "link") out.push(block.text);
    }
  }
  return out;
}
