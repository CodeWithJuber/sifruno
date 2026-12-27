import { useEffect, useRef, useState } from "react";
import { ExternalLink, HardDrive, KeyRound, Plus, Trash2 } from "lucide-react";
import { CopyValue } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { websiteEmail } from "@/lib/email-page";
import type { EmailView } from "@/lib/email-page";
import { dayLabel } from "@/lib/websites-api";
import { actorWords, address, changeForwarder, createForwarder, createMailbox, deleteForwarder, deleteMailbox, disableEmail, enableEmail, givenMb, imapPort, maxMailboxes, recentChanges, setAllowance, setCatchAll, setMailboxPassword, setMailboxQuota, smtpPort, webmailSignIn, writeEmailDns } from "@/lib/website-email-api";
import type { Forwarder, Mailbox, WebsiteEmail } from "@/lib/website-email-api";
import { useShell } from "@/shell/context";
import { Outcome } from "@/WebsitesPage";
import { useAnnouncer, useChange, useHostName } from "@/websites/state";
import { AllowanceDialog, CatchAllDialog, DeleteForwarderDialog, DeleteMailboxDialog, DisableDialog, ForwarderDialog, NewMailboxDialog, PasswordDialog, SizeDialog } from "./dialogs";
import { CatchAll, Forwarders, MissingAddresses } from "./forwarders";
import { MailMoveCard } from "./MailMoveCard";
import { panel, sizeOf } from "./parts";
import { MailRecords } from "./records";

// One website's email on a server that hosts it: off, or on with its
// mailboxes, forwarders and catch-all, how to set up a mail program, the
// DNS records, and for an admin the allowance and turning it off. Every change answers with the
// email as it is now, which replaces the page's read.

type Change = "enable" | "allowance" | "disable" | "create" | "password" | "quota" | "delete" | "forward" | "forward-change" | "forward-delete" | "catch-all" | "dns";
type Open = { kind: "allowance" | "disable" | "create" | "forward" | "catch-all" } | { kind: "forward-change" | "forward-delete"; forwarder: Forwarder } | { kind: "password" | "quota" | "delete"; mailbox: Mailbox } | undefined;

const route = (action: string) => `POST /api/v1/websites/sites/{account_id}/email/${action}`;

export function WebsiteEmailPanel({ email, replace, reload }: { email: WebsiteEmail; replace: (next: WebsiteEmail) => void; reload: () => void }) {
  const { viewer } = useShell();
  const view: EmailView = viewer.restricted ? "customer" : "admin";
  const hostName = useHostName();
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<Change>(announcer);
  const [open, setOpen] = useState<Open>();
  // What the person saw when the dialog opened. After a refusal the page is
  // read again behind it, and a second press must not pass for a look at that.
  const [seen, setSeen] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const busy = Boolean(change.busy);
  const allows = (action: string) => viewer.can(route(action));
  const show = (next: Open) => {
    change.reset(); setSeen(email.version); setOpen(next);
    // Another website's forwarder may lead to the mailbox since the page was
    // read, which the version does not tell.
    if (next?.kind === "delete") reload();
  };
  const close = () => setOpen(undefined);
  const apply = (name: Change, failed: string, work: () => Promise<WebsiteEmail>, done: string) =>
    change.run(name, failed, work, (next) => { replace(next); return done; }).then((ok) => {
      if (ok) { setOpen(undefined); window.requestAnimationFrame(() => heading.current?.focus()); }
      // A refusal often means the page is behind, and a DNS write that
      // stopped midway has changed some records: read it again.
      else reload();
      return ok;
    });
  const admin = allows("enable") || allows("disable");
  const off = !email.hosted;
  // A suspended website's forwarders and catch-all go on, and the host may
  // stop them without resuming it.
  const removes = email.live || view === "admin";
  const given = givenMb(email.mailboxes);

  return <div className="flex min-w-0 flex-col gap-4" data-testid="website-email" data-hosted={String(email.hosted)} data-live={String(email.live)}>
    <div aria-live="polite" className="sr-only">{announcement}</div>
    {!email.live && <Alert variant="warning" data-testid="email-not-live">
      <AlertTitle>This website is suspended or not set up yet</AlertTitle>
      <AlertDescription>While a website is suspended, its mailboxes cannot sign in or send. Mail for them is still received and kept, and its forwarders and catch-all go on.{view === "customer"
        ? ` Its email and DNS records can be read here but not changed. Ask ${hostName ?? "your host"} to resume it.`
        : ` ${off ? "" : "You can delete a forwarder or turn the catch-all off here. "}Resume the website on its page to change anything else.`}</AlertDescription>
    </Alert>}
    <MissingAddresses email={email} />
    {change.notice && !busy && <Outcome text={change.notice} testId="email-notice" />}

    <section id="email-mailboxes" aria-labelledby="email-mailboxes-heading" className={panel}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <h2 id="email-mailboxes-heading" ref={heading} tabIndex={-1} className="outline-none">{off ? "Email" : "Mailboxes"}</h2>
          <Badge variant="outline" data-testid="email-state">{off ? "Off" : "On"}</Badge>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {!off && email.live && email.webmail_url && <a href={email.webmail_url} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline" })} data-testid="open-webmail"><ExternalLink aria-hidden="true" />Open webmail<span className="sr-only"> (opens in a new tab)</span></a>}
          {!off && email.live && allows("mailboxes") && <Button disabled={busy || email.mailboxes.length >= maxMailboxes} onClick={() => show({ kind: "create" })} data-testid="open-new-mailbox"><Plus aria-hidden="true" />New mailbox</Button>}
        </div>
      </div>
      {off && <div className="flex flex-col gap-3 text-sm" data-testid="email-off">
        <p className="wrap-anywhere">Email is not on for <bdi translate="no">{email.domain}</bdi>: it has no mailboxes here, and this server takes no mail for it. Leave the domain's MX record where it is until email is on.</p>
        {!allows("enable") && <p className="text-muted-foreground" data-testid="email-ask-to-enable">To have mailboxes here, ask {hostName ?? "your host"} to turn email on for this website.</p>}
        {allows("enable") && allows("move/mailboxes") && <p className="text-muted-foreground" data-testid="email-off-move">Are its mailboxes on a cPanel server now? Once email is on, this page can make them here with their old passwords.</p>}
        {allows("enable") && email.live && <div><Button disabled={busy} onClick={() => show({ kind: "allowance" })} data-testid="open-enable-email">Turn on email</Button></div>}
      </div>}
      {!off && <>
        <p className="text-sm text-muted-foreground" data-testid="email-allowance">{sizeOf(given)} of the {sizeOf(email.allowance_mb)} allowance is given to mailboxes.</p>
        {email.mailboxes.length === 0
          ? <div className="rounded-lg border border-dashed border-border p-6 text-center text-sm" data-testid="no-mailboxes">
            <p className="font-medium">No mailboxes yet</p>
            <p className="text-muted-foreground">Mail to an address that has no mailbox or forwarder is refused. Make one before you point the MX record here.</p>
          </div>
          : <Table data-testid="mailboxes">
            <TableHeader><TableRow>
              <TableHead>Address</TableHead>
              <TableHead className="hidden sm:table-cell">Used of size</TableHead>
              <TableHead className="text-end"><span className="sr-only">Actions</span></TableHead>
            </TableRow></TableHeader>
            <TableBody>
              {email.mailboxes.map((m) => {
                const full = address(m.name, email.domain);
                const used = `${sizeOf(m.used_bytes / (1024 * 1024))} of ${sizeOf(m.quota_mb)}`;
                // A suspended website's mailboxes cannot sign in.
                const webmail = email.live ? webmailSignIn(email.webmail_url, full) : undefined;
                return <TableRow key={m.name} data-testid="mailbox" data-name={m.name}>
                  <TableCell className="whitespace-normal">
                    <bdi translate="no" className="wrap-anywhere">{full}</bdi>
                    <span className="block text-xs text-muted-foreground sm:hidden">{used}</span>
                  </TableCell>
                  <TableCell className="hidden tabular-nums sm:table-cell">{used}</TableCell>
                  <TableCell className="text-end">
                    <span className="inline-flex justify-end gap-1">
                      {webmail && <a href={webmail} target="_blank" rel="noopener noreferrer" title="Open webmail" className={buttonVariants({ variant: "ghost", size: "icon-sm", className: "pointer-coarse:size-11" })} data-testid="open-webmail-mailbox"><ExternalLink aria-hidden="true" /><span className="sr-only">Open webmail for {full} (opens in a new tab)</span></a>}
                      {email.live && allows("mailboxes/password") && <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" disabled={busy} title="New password" onClick={() => show({ kind: "password", mailbox: m })} data-testid="open-password"><KeyRound aria-hidden="true" /><span className="sr-only">New password for {full}</span></Button>}
                      {email.live && allows("mailboxes/quota") && <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" disabled={busy} title="Change size" onClick={() => show({ kind: "quota", mailbox: m })} data-testid="open-size"><HardDrive aria-hidden="true" /><span className="sr-only">Change the size of {full}</span></Button>}
                      {email.live && allows("mailboxes/delete") && <Button type="button" variant="ghost" size="icon-sm" className="text-destructive pointer-coarse:size-11" disabled={busy} title="Delete mailbox" onClick={() => show({ kind: "delete", mailbox: m })} data-testid="open-delete-mailbox"><Trash2 aria-hidden="true" /><span className="sr-only">Delete {full}</span></Button>}
                    </span>
                  </TableCell>
                </TableRow>;
              })}
            </TableBody>
          </Table>}
      </>}
    </section>

    {allows("move/mailboxes") && <MailMoveCard email={email} replace={replace} reload={reload} announcer={announcer} onBring={change.reset} onAllowance={allows("allowance") ? () => show({ kind: "allowance" }) : undefined} />}

    {!off && <Forwarders email={email} busy={busy} host={view === "customer" ? hostName ?? "your host" : undefined} removes={removes} allows={allows}
      onNew={() => show({ kind: "forward" })} onChange={(forwarder) => show({ kind: "forward-change", forwarder })} onDelete={(forwarder) => show({ kind: "forward-delete", forwarder })} />}
    {!off && <CatchAll email={email} busy={busy} removes={removes} allows={allows} onOpen={() => show({ kind: "catch-all" })} />}

    {!off && <section id="email-setup" aria-labelledby="email-setup-heading" className={panel} data-testid="email-setup">
      <h2 id="email-setup-heading">Set up your mail program</h2>
      <p className="text-sm text-muted-foreground">Use these for incoming and outgoing mail, with the mailbox's password.</p>
      <dl className="grid min-w-0 gap-x-4 gap-y-3 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
        <dt className="text-muted-foreground">Server name</dt>
        <dd className="min-w-0"><CopyValue value={email.mail_host} label="server name" testId="mail-host" /></dd>
        <dt className="text-muted-foreground">Incoming (IMAP)</dt>
        <dd className="flex min-w-0 flex-wrap items-center gap-2">Port <CopyValue value={String(imapPort)} label="IMAP port" testId="imap-port" /> SSL/TLS</dd>
        <dt className="text-muted-foreground">Outgoing (SMTP)</dt>
        <dd className="flex min-w-0 flex-wrap items-center gap-2">Port <CopyValue value={String(smtpPort)} label="SMTP port" testId="smtp-port" /> SSL/TLS</dd>
        <dt className="text-muted-foreground">User name</dt>
        <dd className="flex min-w-0 flex-col gap-1">The full address
          {email.mailboxes[0] && <CopyValue value={address(email.mailboxes[0].name, email.domain)} label="user name" testId="user-name" />}
        </dd>
      </dl>
      <p className="text-sm text-muted-foreground">If your mail program warns about the server's certificate, do not accept it; {view === "customer" ? `tell ${hostName ?? "your host"}.` : "the server may not have a certificate for this name yet."}</p>
      {email.live && email.webmail_url && <p className="text-sm text-muted-foreground wrap-anywhere" data-testid="email-webmail">Mail can also be read in the browser at <a href={email.webmail_url} target="_blank" rel="noopener noreferrer" className="text-primary underline-offset-4 hover:underline">{email.webmail_url}<span className="sr-only"> (opens in a new tab)</span></a>, with the full address and the mailbox's password.</p>}
    </section>}

    {!off && <Alert variant="info" data-testid="email-arrival">
      <AlertTitle>Where this domain's mail arrives</AlertTitle>
      <AlertDescription className="text-foreground wrap-anywhere">Mail from elsewhere arrives here only once the domain's MX record points to <bdi translate="no">{email.mail_host}</bdi>. Mail sent from this server to <bdi translate="no">{email.domain}</bdi> arrives here as soon as email is on, even while MX still points to another provider.</AlertDescription>
    </Alert>}

    {!off && <MailRecords email={email} canWrite={email.live && allows("dns")} busy={change.busy === "dns"} disabled={busy} problem={change.failed("dns")} onOpen={change.reset}
      onWrite={() => apply("dns", "The DNS records were not all written.", () => writeEmailDns(email), "Wrote the email records into the DNS zone.")} />}

    <section id={websiteEmail[view].section} aria-labelledby="email-website-heading" className={panel} data-testid="email-website">
      <h2 id="email-website-heading">Email sent by your website</h2>
      <p className="text-sm wrap-anywhere" data-testid="email-website-sends">A contact form's messages or WordPress's password reset may not arrive unless the website is set to send them through a mailbox.{off
        ? ` ${websiteEmail[view].step} In an SMTP plugin, enter the server's name, port and login that the mailbox's provider gives.`
        : <> In an SMTP plugin, give the server <bdi translate="no">{email.mail_host}</bdi>, port {smtpPort} with SSL/TLS, and a mailbox's full address and password.</>}</p>
    </section>

    {!off && admin && <section id="email-admin" aria-labelledby="email-admin-heading" className={panel} data-testid="email-admin">
      <h2 id="email-admin-heading">For you as the host</h2>
      <p className="text-sm text-muted-foreground">The allowance is {sizeOf(email.allowance_mb)}. A website with email on cannot be deleted until email is off.</p>
      <div className="flex flex-wrap gap-2">
        {email.live && allows("allowance") && <Button variant="outline" disabled={busy} onClick={() => show({ kind: "allowance" })} data-testid="open-allowance">Change allowance</Button>}
        {allows("disable") && <Button variant="ghost" className="text-destructive" disabled={busy} onClick={() => show({ kind: "disable" })} data-testid="open-disable-email">Turn off email</Button>}
      </div>
    </section>}

    {email.recent.length > 0 && <details className="text-sm" data-testid="email-recent">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline pointer-coarse:py-3">Recent changes</summary>
      <ul role="list" className="mt-2 flex flex-col gap-1">
        {recentChanges(email.recent, email.domain, sizeOf).map((c) => <li key={c.sequence} className="flex flex-wrap gap-x-2 wrap-anywhere">
          <span>{c.words}</span>
          <span className="text-muted-foreground">{dayLabel(c.recorded_at)} · {actorWords(c.actor, view === "customer", hostName)}</span>
        </li>)}
      </ul>
    </details>}

    {open?.kind === "create" && <NewMailboxDialog email={email} busy={change.busy === "create"} problem={change.failed("create")} onClose={close}
      onSave={(name, password, quotaMb) => void apply("create", "The mailbox was not made.", () => createMailbox(email, name, password, quotaMb), "Made the mailbox.")} />}
    {open?.kind === "password" && <PasswordDialog email={email} mailbox={open.mailbox} busy={change.busy === "password"} problem={change.failed("password")} onClose={close}
      onSave={(password) => void apply("password", "The password was not changed.", () => setMailboxPassword(email, open.mailbox.name, password), `Set a new password for ${address(open.mailbox.name, email.domain)}.`)} />}
    {open?.kind === "quota" && <SizeDialog email={email} mailbox={open.mailbox} busy={change.busy === "quota"} problem={change.failed("quota")} onClose={close}
      onSave={(quotaMb) => void apply("quota", "The size was not changed.", () => setMailboxQuota(email, open.mailbox.name, quotaMb), `Changed the size of ${address(open.mailbox.name, email.domain)}.`)} />}
    {open?.kind === "delete" && <DeleteMailboxDialog email={email} mailbox={email.mailboxes.find((m) => m.name === open.mailbox.name) ?? open.mailbox} busy={change.busy === "delete"} problem={change.failed("delete")} onClose={close}
      onDelete={() => void apply("delete", "The mailbox was not deleted.", () => deleteMailbox({ ...email, version: seen }, open.mailbox.name), `Deleted ${address(open.mailbox.name, email.domain)}.`)} />}
    {open?.kind === "forward" && <ForwarderDialog email={email} busy={change.busy === "forward"} problem={change.failed("forward")} onClose={close}
      onSave={(name, to) => void apply("forward", "The forwarder was not made.", () => createForwarder(email, name, to), `Made the forwarder ${address(name, email.domain)}.`)} />}
    {open?.kind === "forward-change" && <ForwarderDialog email={email} forwarder={open.forwarder} busy={change.busy === "forward-change"} problem={change.failed("forward-change")} onClose={close}
      onSave={(name, to) => void apply("forward-change", "The forwarder was not changed.", () => changeForwarder({ ...email, version: seen }, name, to), `Changed where ${address(name, email.domain)} passes mail on to.`)} />}
    {open?.kind === "forward-delete" && <DeleteForwarderDialog email={email} forwarder={open.forwarder} busy={change.busy === "forward-delete"} problem={change.failed("forward-delete")} onClose={close}
      onDelete={() => void apply("forward-delete", "The forwarder was not deleted.", () => deleteForwarder({ ...email, version: seen }, open.forwarder.name), `Deleted the forwarder ${address(open.forwarder.name, email.domain)}.`)} />}
    {open?.kind === "catch-all" && <CatchAllDialog email={email} busy={change.busy === "catch-all"} problem={change.failed("catch-all")} onClose={close}
      onSave={(name) => void apply("catch-all", "The catch-all was not changed.", () => setCatchAll({ ...email, version: seen }, name), name ? `Mail for addresses that do not exist now goes to ${address(name, email.domain)}.` : "Mail for addresses that do not exist is now refused.")} />}
    {open?.kind === "allowance" && <AllowanceDialog email={email} busy={change.busy === "allowance" || change.busy === "enable"} problem={change.failed("allowance") ?? change.failed("enable")} onClose={close}
      onSave={(mb) => void (email.hosted
        ? apply("allowance", "The allowance was not changed.", () => setAllowance(email, mb), "Changed the allowance.")
        : apply("enable", "Email was not turned on.", () => enableEmail(email, mb), "Email is on. Make a mailbox next."))} />}
    {open?.kind === "disable" && <DisableDialog email={email} busy={change.busy === "disable"} problem={change.failed("disable")} onClose={close}
      onDisable={(domain) => void apply("disable", "Email was not turned off.", () => disableEmail(email, domain), "Email is off. Its mailboxes and mail were deleted.")} />}
  </div>;
}
