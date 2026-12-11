// The Email page's words: what this panel does for email today, where a
// customer's email lives, which DNS records keep it working, and who to
// ask. Sifruno hosts no mailboxes yet, so the page only explains; it has no
// control. One page for both roles: a customer (or an admin viewing as one)
// reads the customer's view, an admin the host's side of the same facts.
// Pure, so node tests check the words without a browser
// (email-page.test.mjs).
//
// Every sentence here is meant to be true of this version's code. Where a
// sentence rests on the code, the comment above it names the place:
// - no mail route or screen: customer-routes.json lists none, and pages.ts
//   has no other email page;
// - no mail server: scripts/install/install.sh's PACKAGES has none, and its
//   firewall step (firewall_wanted) opens http, https and, with
//   --panel-host, the panel's port only;
// - the panel sends no email: no Go code uses net/smtp, and alerts go to a
//   webhook (internal/alerts/alerts.go);
// - a website needs one A record (components/dns-help.tsx); a move's
//   Cutover says to leave the MX and other email records as they are
//   (MoveWebsite.tsx);
// - what a move leaves out: internal/hostaccounts/migrate.go (a cPanel
//   server), internal/cpmove/read.go (a cPanel backup file),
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

// What the page needs to know about the host's contact (Settings, Your
// business): its name when set, and whether it has a way to reach the host
// (an email address, a phone number or a support page). The caller reads
// them with contactView in host-contact.ts.
export interface HostFacts { name?: string; reachable: boolean }

// The page's view: a restricted session (a customer's, or an admin's while
// viewing as one) reads the customer's view.
export function emailViewFor(restricted: boolean): EmailView {
  return restricted ? "customer" : "admin";
}

// ---- Shared facts -----------------------------------------------------------------

// No mail route, screen or server in this version (see the list above).
const noMailboxes = "This panel does not create mailboxes, forwarders or webmail, and it has no email settings to change.";

// The records that carry a domain's email. General DNS knowledge, said in
// plain words; nothing in the panel changes them (it asks for one A record).
export const mailRecords: readonly string[] = [
  "MX records: they say which server receives email for the domain.",
  "TXT records for email, such as SPF, DKIM and DMARC: they help mail from the domain reach inboxes.",
  "Records for mail names, such as mail, webmail or autodiscover, where the domain has them.",
];

// ---- A customer's view --------------------------------------------------------------

function whoToAsk(host: HostFacts): EmailBlock[] {
  const mailbox: EmailBlock = { kind: "p", text: "About your mailboxes, a lost email or an email password: ask your email provider, or your old host while your email is still there.", testId: "email-ask-provider" };
  if (host.reachable) return [
    mailbox,
    { kind: "p", text: `About this panel and your website: contact ${hostLabel(host.name)}.`, testId: "email-ask-host" },
    { kind: "contact" },
  ];
  // The same words as a website's Backups tab when no contact is set.
  const none = host.name
    ? `${hostLabelStart(host.name)} has not put an email address, phone number or support page in the panel.`
    : "The panel has no email address, phone number or support page for your host.";
  return [
    mailbox,
    { kind: "p", text: `About this panel and your website: contact ${hostLabel(host.name)}.`, testId: "email-ask-host" },
    { kind: "p", text: `${none} Use the contact details you were given with your login.`, testId: "email-no-contact" },
  ];
}

function customerPage(host: HostFacts): EmailPage {
  return {
    view: "customer",
    lead: {
      title: "This panel does not handle email",
      text: "Your mailboxes and the mail in them stay where they are now: with your email provider, or with your old host. Pointing your website at this server does not move them.",
    },
    sections: [
      {
        id: "email-here",
        heading: "What this panel does for email",
        blocks: [
          { kind: "p", text: noMailboxes, testId: "email-no-mailboxes" },
          { kind: "p", text: "You keep reading and sending email the way you do now, with the same addresses and passwords.", testId: "email-keep-using" },
        ],
      },
      {
        id: "email-dns",
        heading: "Keep your email working",
        blocks: [
          // components/dns-help.tsx: the one record a website needs.
          { kind: "p", text: "Your website needs one DNS record: an A record for its domain, pointing at this server. Change only that record.", testId: "email-dns-a" },
          { kind: "list", lead: "Leave these records as they are, wherever your domain's DNS is managed:", items: mailRecords, testId: "email-dns-keep" },
          { kind: "p", text: "If you move your domain's DNS to another company, copy these records across first, or email to your addresses stops arriving.", testId: "email-dns-move" },
        ],
      },
      {
        id: "email-website",
        heading: "Email sent by your website",
        blocks: [
          { kind: "p", text: "A website sends email of its own: a contact form's messages, or WordPress's password reset.", testId: "email-website-sends" },
          // install.sh sets up no mail server; delivery was not checked.
          { kind: "p", text: "This panel does not set up a way to send that email, so it may not arrive. Nothing on this panel shows whether it did.", testId: "email-website-not-set-up" },
          { kind: "p", text: "To send it reliably, add an SMTP plugin to your website and connect it to your email provider. Your provider gives you the SMTP server's name, its port and a login.", testId: "email-website-smtp" },
        ],
      },
      { id: "email-ask", heading: "Who to ask", blocks: whoToAsk(host) },
    ],
  };
}

// ---- An admin's view ----------------------------------------------------------------

function customersSee(host: HostFacts): string {
  if (host.reachable) return `They are told to contact ${hostLabel(host.name)}, with the contact details from Settings, Your business.`;
  if (host.name) return `They see ${hostLabel(host.name)}, but no email address, phone number or support page: Settings, Your business has none.`;
  return "They are told to contact “your host”, with no name and no way to reach you: Settings, Your business is empty.";
}

function adminPage(host: HostFacts): EmailPage {
  return {
    view: "admin",
    lead: {
      title: "Sifruno does not host email",
      text: "Your customers' mailboxes stay with their email provider or their old host. Moving or pointing a website here leaves them there.",
    },
    sections: [
      {
        id: "email-server",
        heading: "What this server does for email",
        blocks: [
          { kind: "p", text: noMailboxes, testId: "email-no-mailboxes" },
          // install.sh: PACKAGES and firewall_wanted.
          { kind: "p", text: "The installer sets up no mail server. In the firewall it opens only HTTP and HTTPS, and the panel's port when you gave it a panel host name.", testId: "email-no-server" },
          // No net/smtp in the Go code; internal/alerts sends to a webhook.
          { kind: "p", text: "The panel itself sends no email. Its alerts go to a webhook.", testId: "email-panel-sends-none" },
          { kind: "link", text: "Alerts in Settings", to: "/settings", hash: "alerts", testId: "email-link-alerts" },
          { kind: "p", text: "Sifruno does not set up a way for websites to send email either, such as a WordPress password reset, so that email may not arrive. Customers are told to use an SMTP plugin with their email provider.", testId: "email-website-admin" },
        ],
      },
      {
        id: "email-customers",
        heading: "What your customers see",
        blocks: [
          { kind: "list", lead: "Customers have Email in their menu too. It tells them:", items: [
            "their mailboxes and mail stay with their email provider or old host, and pointing the website here does not move them;",
            "to change only the website's A record, and to leave the MX and other email records as they are;",
            "that this panel does not set up a way for their website to send email, and how to send it through their provider;",
            "who to ask: their email provider about mailboxes, and you about the panel.",
          ], testId: "email-customers-told" },
          { kind: "p", text: customersSee(host), testId: "email-customers-contact" },
          { kind: "link", text: "Your business in Settings", to: "/settings", hash: "your-business", testId: "email-link-business" },
        ],
      },
      {
        id: "email-move",
        heading: "What a move leaves out",
        blocks: [
          { kind: "list", lead: "A move copies the website: its files, databases and cron jobs. Email stays where it is:", items: [
            // internal/hostaccounts/migrate.go migrateExcludes: /mail/ and /etc/.
            "from a cPanel server, the account's mail folder and its email settings stay on the old server;",
            // internal/cpmove/read.go, the "mail" parts a backup file names.
            "from a cPanel backup file, email accounts and their mail, email forwarders and autoresponders, and mailing lists are not carried;",
            // internal/hostaccounts/migrate_server.go serverNotCarried.
            "from another Linux server, email, DNS and FTP accounts stay on the old server.",
          ], testId: "email-move-left" },
          // MoveWebsite.tsx, "Point the domain at this server".
          { kind: "p", text: "At Cutover, the move says to leave the MX and other email records as they are. Before you turn the old server off, make sure each customer's email has a home elsewhere: email kept on that server stops with it.", testId: "email-move-cutover" },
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
